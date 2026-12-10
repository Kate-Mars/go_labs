package container

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"

	"github.com/Kate-Mars/go_labs/internal/config"
	"github.com/Kate-Mars/go_labs/internal/consumer/tripcommands"
	"github.com/Kate-Mars/go_labs/internal/gateway/push"
	grpcserver "github.com/Kate-Mars/go_labs/internal/grpc/server"
	grpctrip "github.com/Kate-Mars/go_labs/internal/grpc/trip"
	grpcadd "github.com/Kate-Mars/go_labs/internal/grpc/trip/addposition"
	grpccreate "github.com/Kate-Mars/go_labs/internal/grpc/trip/create"
	grpcfinish "github.com/Kate-Mars/go_labs/internal/grpc/trip/finish"
	grpcget "github.com/Kate-Mars/go_labs/internal/grpc/trip/get"
	grpclist "github.com/Kate-Mars/go_labs/internal/grpc/trip/listpositions"
	"github.com/Kate-Mars/go_labs/internal/grpc/trip/watchpositions"
	apphttp "github.com/Kate-Mars/go_labs/internal/http"
	"github.com/Kate-Mars/go_labs/internal/http/middleware"
	createh "github.com/Kate-Mars/go_labs/internal/http/trip/create"
	finishh "github.com/Kate-Mars/go_labs/internal/http/trip/finish"
	geth "github.com/Kate-Mars/go_labs/internal/http/trip/get"
	positionsh "github.com/Kate-Mars/go_labs/internal/http/trip/positions"
	"github.com/Kate-Mars/go_labs/internal/infra/kafka"
	"github.com/Kate-Mars/go_labs/internal/infra/positionstream"
	"github.com/Kate-Mars/go_labs/internal/infra/postgres"
	"github.com/Kate-Mars/go_labs/internal/infra/postgres/transaction"
	"github.com/Kate-Mars/go_labs/internal/infra/telemetry"
	idemrepo "github.com/Kate-Mars/go_labs/internal/repository/idempotency"
	"github.com/Kate-Mars/go_labs/internal/repository/processedcommands"
	triprepo "github.com/Kate-Mars/go_labs/internal/repository/trip"
	createuc "github.com/Kate-Mars/go_labs/internal/usecase/trip/create"
	finishuc "github.com/Kate-Mars/go_labs/internal/usecase/trip/finish"
	getuc "github.com/Kate-Mars/go_labs/internal/usecase/trip/get"
	listposuc "github.com/Kate-Mars/go_labs/internal/usecase/trip/positions/list"
	saveposuc "github.com/Kate-Mars/go_labs/internal/usecase/trip/positions/save"
	positionsworker "github.com/Kate-Mars/go_labs/internal/worker/positions"
)

type Container struct {
	Pool            *pgxpool.Pool
	GRPCServer      *grpc.Server
	GRPCHealth      *health.Server
	Router          *apphttp.Server
	Metrics         *middleware.Metrics
	Positions       *positionsworker.Manager
	PushGateway     *push.GRPCGateway
	KafkaProducer   *kgo.Client
	Commands        *tripcommands.Consumer
	KafkaLag        metric.Registration
	PositionStreams *positionstream.Hub
}

func New(ctx context.Context, cfg *config.Config, log *slog.Logger) (*Container, error) {
	pool, err := postgres.NewPool(ctx, cfg)
	if err != nil {
		return nil, err
	}

	bizMetrics, err := telemetry.NewBusinessMetrics(pool)
	if err != nil {
		pool.Close()
		return nil, err
	}

	txManager := transaction.NewManager(pool)
	tripRepo := triprepo.New(pool)
	idemRepo := idemrepo.New(pool)

	pushGateway, err := push.NewGRPCGateway(cfg.PushGRPCAddr, cfg.PushRequestTimeout, log)
	if err != nil {
		pool.Close()
		return nil, err
	}

	posManager := positionsworker.NewManager(
		log,
		tripRepo,
		pushGateway,
		bizMetrics,
		cfg.PositionCheckInterval,
		cfg.PositionStaleAfter,
		cfg.PositionWorkers,
		cfg.PositionQueueSize,
		cfg.PositionScanBatchSize,
		cfg.PushRequestTimeout,
	)

	kafkaProducer, err := kafka.NewProducer(cfg.BrokerBrokers)
	if err != nil {
		pushGateway.Close()
		pool.Close()
		return nil, err
	}

	completedPublisher, err := kafka.NewCompletedPublisher(kafkaProducer, cfg.TripEventsTopic, log)
	if err != nil {
		kafkaProducer.Close()
		pushGateway.Close()
		pool.Close()
		return nil, err
	}

	createUC := createuc.New(tripRepo, idemRepo, txManager, bizMetrics)
	getUC := getuc.New(tripRepo)
	finishUC := finishuc.New(tripRepo, txManager, bizMetrics, completedPublisher)
	savePosUC := saveposuc.New(tripRepo, txManager, bizMetrics, nil)
	listPosUC := listposuc.New(tripRepo)
	positionStreams := positionstream.New()
	savePosUC.SetPositionObserver(positionStreams.Publish)
	finishUC.SetCompletionObserver(positionStreams.Finish)

	createH := createh.NewHandler(log, createUC)
	getH := geth.NewHandler(log, getUC)
	finishH := finishh.NewHandler(log, finishUC)
	savePosH := positionsh.NewSaveHandler(log, savePosUC, posManager)
	listPosH := positionsh.NewListHandler(log, listPosUC)

	server := apphttp.NewServer(
		log,
		pool,
		createH,
		getH,
		finishH,
		savePosH,
		listPosH,
	)

	metrics, err := middleware.NewMetrics()
	if err != nil {
		kafkaProducer.Close()
		pushGateway.Close()
		pool.Close()
		return nil, err
	}

	grpcService := grpctrip.NewService(
		grpccreate.NewHandler(createUC),
		grpcget.NewHandler(getUC),
		grpcfinish.NewHandler(finishUC),
		grpcadd.NewHandler(savePosUC, posManager),
		grpclist.NewHandler(listPosUC),
	)
	grpcService.SetWatchHandler(watchpositions.NewHandler(getUC, positionStreams))
	grpcSrv, grpcHealth, err := grpcserver.New(log, grpcService)
	if err != nil {
		kafkaProducer.Close()
		pushGateway.Close()
		pool.Close()
		return nil, err
	}

	commandUC := createuc.NewCommandUsecase(createUC, processedcommands.New())
	commandHandler, err := tripcommands.NewHandler(commandUC, kafkaProducer, cfg.TripCommandsDLQTopic, log)
	if err != nil {
		kafkaProducer.Close()
		pushGateway.Close()
		pool.Close()
		return nil, err
	}
	consumerClient, err := kafka.NewConsumer(cfg.BrokerBrokers, cfg.TripCommandsTopic, cfg.ConsumerGroup)
	if err != nil {
		kafkaProducer.Close()
		pushGateway.Close()
		pool.Close()
		return nil, err
	}

	lag, err := kafka.RegisterLag(kafkaProducer, cfg.ConsumerGroup, cfg.TripCommandsTopic, log)
	if err != nil {
		consumerClient.Close()
		kafkaProducer.Close()
		pushGateway.Close()
		pool.Close()
		return nil, err
	}

	return &Container{
		Pool:            pool,
		GRPCServer:      grpcSrv,
		GRPCHealth:      grpcHealth,
		Router:          server,
		Metrics:         metrics,
		Positions:       posManager,
		PushGateway:     pushGateway,
		KafkaProducer:   kafkaProducer,
		KafkaLag:        lag,
		PositionStreams: positionStreams,
		Commands:        tripcommands.NewConsumer(consumerClient, commandHandler, log),
	}, nil
}
