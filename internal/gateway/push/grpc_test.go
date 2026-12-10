package push

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pushv1 "github.com/Kate-Mars/go_labs/internal/generated/push/v1"
)

type fakePushClient struct {
	send func(context.Context, *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error)
}

func (f fakePushClient) SendPush(ctx context.Context, req *pushv1.SendPushRequest, _ ...grpc.CallOption) (*pushv1.SendPushResponse, error) {
	return f.send(ctx, req)
}

func testGateway(t *testing.T, client pushv1.PushServiceClient, timeout time.Duration) *GRPCGateway {
	t.Helper()
	counter, err := noop.NewMeterProvider().Meter("test").Int64Counter("test.requests")
	require.NoError(t, err)
	duration, err := noop.NewMeterProvider().Meter("test").Float64Histogram("test.duration")
	require.NoError(t, err)
	return &GRPCGateway{duration: duration, client: client, timeout: timeout, log: slog.New(slog.NewTextHandler(io.Discard, nil)), requests: counter}
}

func TestRequestPosition(t *testing.T) {
	driverID, tripID := uuid.New(), uuid.New()
	calls := 0
	gateway := testGateway(t, fakePushClient{send: func(ctx context.Context, req *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error) {
		calls++
		_, err := uuid.Parse(req.GetRequestId())
		require.NoError(t, err)
		require.Equal(t, driverID.String(), req.GetRecipientId())
		require.Equal(t, tripID.String(), req.GetData()["trip_id"])
		require.Equal(t, pushv1.PushKind_PUSH_KIND_REQUEST_POSITION, req.GetKind())
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.LessOrEqual(t, time.Until(deadline), time.Second)
		return &pushv1.SendPushResponse{}, nil
	}}, time.Second)
	require.NoError(t, gateway.RequestPosition(context.Background(), driverID, tripID))
	require.NoError(t, gateway.RequestPosition(context.Background(), driverID, tripID))
	require.Equal(t, 2, calls)
}

func TestRequestPosition_Status(t *testing.T) {
	for _, code := range []codes.Code{codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted} {
		t.Run(code.String(), func(t *testing.T) {
			gateway := testGateway(t, fakePushClient{send: func(context.Context, *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error) {
				return nil, status.Error(code, "stub failure")
			}}, time.Second)
			err := gateway.RequestPosition(context.Background(), uuid.New(), uuid.New())
			require.Error(t, err)
			require.Equal(t, code, status.Code(err))
		})
	}
}

func TestRequestPosition_Timeout(t *testing.T) {
	gateway := testGateway(t, fakePushClient{send: func(ctx context.Context, _ *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error) {
		<-ctx.Done()
		return nil, status.FromContextError(ctx.Err()).Err()
	}}, 10*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := gateway.RequestPosition(ctx, uuid.New(), uuid.New())
	require.Equal(t, codes.DeadlineExceeded, status.Code(err))
}
