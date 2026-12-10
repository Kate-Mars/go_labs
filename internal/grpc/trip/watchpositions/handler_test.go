package watchpositions_test

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	pb "github.com/Kate-Mars/go_labs/internal/generated/trip/v1"
	"github.com/Kate-Mars/go_labs/internal/grpc/trip/watchpositions"
	"github.com/Kate-Mars/go_labs/internal/infra/positionstream"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

type activeGetter struct{}

func (activeGetter) Do(_ context.Context, id uuid.UUID) (model.Trip, error) {
	return model.Trip{ID: id, Status: model.StatusActive}, nil
}

type testService struct {
	pb.UnimplementedTripServiceServer
	handler *watchpositions.Handler
}

func (s *testService) WatchTripPositions(req *pb.WatchTripPositionsRequest, stream pb.TripService_WatchTripPositionsServer) error {
	return s.handler.WatchTripPositions(req, stream)
}

func startServer(t *testing.T, hub *positionstream.Hub) pb.TripServiceClient {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	pb.RegisterTripServiceServer(srv, &testService{handler: watchpositions.NewHandler(activeGetter{}, hub)})
	stopped := make(chan struct{})
	go func() { defer close(stopped); _ = srv.Serve(listener) }()
	t.Cleanup(func() { srv.Stop(); <-stopped; _ = listener.Close() })
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	return pb.NewTripServiceClient(conn)
}

func subscribe(t *testing.T, ctx context.Context, c pb.TripServiceClient, id uuid.UUID) pb.TripService_WatchTripPositionsClient {
	t.Helper()
	stream, err := c.WatchTripPositions(ctx, &pb.WatchTripPositionsRequest{TripId: id.String()})
	require.NoError(t, err)
	headers, err := stream.Header()
	require.NoError(t, err)
	require.Equal(t, []string{"true"}, headers.Get("watch-ready"))
	return stream
}

func TestWatchLifecycle(t *testing.T) {
	// Cleanup order: server and connection close before the leak check.
	t.Cleanup(func() { goleak.VerifyNone(t) })
	hub := positionstream.New()
	t.Cleanup(hub.Close)
	client := startServer(t, hub)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	id := uuid.New()
	first := subscribe(t, ctx, client, id)
	second := subscribe(t, ctx, client, id)
	hub.Publish(model.Position{ID: 1, TripID: id, Latitude: 59.9, Longitude: 30.3, RecordedAt: time.Now()})
	for _, s := range []pb.TripService_WatchTripPositionsClient{first, second} {
		p, err := s.Recv()
		require.NoError(t, err)
		require.Equal(t, int64(1), p.GetId())
		require.Equal(t, id.String(), p.GetTripId())
	}
	hub.Publish(model.Position{ID: 2, TripID: id, RecordedAt: time.Now()})
	hub.Finish(id)
	for _, s := range []pb.TripService_WatchTripPositionsClient{first, second} {
		p, err := s.Recv()
		require.NoError(t, err)
		require.Equal(t, int64(2), p.GetId())
	}
	_, err := first.Recv()
	require.ErrorIs(t, err, io.EOF)
	_, err = second.Recv()
	require.ErrorIs(t, err, io.EOF)
	disconnectCtx, disconnect := context.WithCancel(ctx)
	defer disconnect()
	third := subscribe(t, disconnectCtx, client, uuid.New())
	disconnect()
	_, err = third.Recv()
	require.Equal(t, codes.Canceled, status.Code(err))
	fourth := subscribe(t, ctx, client, uuid.New())
	hub.Close()
	_, err = fourth.Recv()
	require.Equal(t, codes.Unavailable, status.Code(err))
}

func TestWatchSlowClient(t *testing.T) {
	t.Cleanup(func() { goleak.VerifyNone(t) })
	hub := positionstream.New()
	t.Cleanup(hub.Close)
	client := startServer(t, hub)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	id := uuid.New()
	slow := subscribe(t, ctx, client, id)
	// The client does not read. A burst fills its bounded server-side queue.
	for i := int64(1); i <= 10000; i++ {
		hub.Publish(model.Position{ID: i, TripID: id, RecordedAt: time.Now()})
	}
	for {
		_, err := slow.Recv()
		if err != nil {
			require.Equal(t, codes.ResourceExhausted, status.Code(err))
			break
		}
	}
}
