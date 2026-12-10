package push

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pushv1 "github.com/Kate-Mars/go_labs/internal/generated/push/v1"
)

type GRPCGateway struct {
	conn     *grpc.ClientConn
	client   pushv1.PushServiceClient
	timeout  time.Duration
	log      *slog.Logger
	requests metric.Int64Counter
	duration metric.Float64Histogram
}

func NewGRPCGateway(addr string, timeout time.Duration, log *slog.Logger) (*GRPCGateway, error) {
	requests, err := otel.Meter("trip-service/push").Int64Counter("tripgo.push.requests", metric.WithDescription("Push RPC requests by result and gRPC status"))
	if err != nil {
		return nil, fmt.Errorf("create push requests metric: %w", err)
	}
	duration, err := otel.Meter("trip-service/push").Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create push duration metric: %w", err)
	}
	// Учебная заглушка работает без TLS.
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("create push gRPC client: %w", err)
	}
	return &GRPCGateway{conn: conn, client: pushv1.NewPushServiceClient(conn), timeout: timeout, log: log, requests: requests, duration: duration}, nil
}

func (g *GRPCGateway) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	ctx, span := otel.Tracer("trip-service/push").Start(ctx, "push.request_position",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("rpc.system", "grpc"), attribute.String("rpc.service", "tripgo.push.v1.PushService"), attribute.String("rpc.method", "SendPush"), attribute.String("trip.id", tripID.String()), attribute.String("driver.id", driverID.String())))
	defer span.End()
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	for key, value := range carrier {
		ctx = metadata.AppendToOutgoingContext(ctx, key, value)
	}
	started := time.Now()
	_, err := g.client.SendPush(ctx, &pushv1.SendPushRequest{
		RequestId:   uuid.NewString(),
		RecipientId: driverID.String(),
		Kind:        pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data:        map[string]string{"trip_id": tripID.String()},
	})
	code := status.Code(err)
	g.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(attribute.String("rpc.method", "SendPush"), attribute.Int("rpc.grpc.status_code", int(code))))
	result := "success"
	if err != nil {
		result = "error"
	}
	g.requests.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result), attribute.String("grpc.code", code.String())))
	span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(code)))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(otelcodes.Error, err.Error())
		g.log.ErrorContext(ctx, "push gRPC request failed", "grpc_code", code.String(), "trip_id", tripID, "driver_id", driverID, "err", err)
		return fmt.Errorf("send push: %w", err)
	}
	span.SetStatus(otelcodes.Ok, "")
	return nil
}

func (g *GRPCGateway) Close() {
	if err := g.conn.Close(); err != nil {
		g.log.Error("close push gRPC connection", "err", err)
	}
}
