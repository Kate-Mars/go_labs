package interceptor_test

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/Kate-Mars/go_labs/internal/grpc/interceptor"
)

const method = "/tripgo.trip.v1.TripService/GetTrip"

func TestRecover(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	info := &grpc.UnaryServerInfo{FullMethod: method}

	resp, err := interceptor.Recover(log)(context.Background(), nil, info, func(context.Context, any) (any, error) {
		panic("test panic")
	})

	require.Nil(t, resp)
	require.Equal(t, codes.Internal, status.Code(err))
	require.Equal(t, "internal error", status.Convert(err).Message())
	require.Contains(t, logs.String(), "grpc panic recovered")
}

func TestTracingContinuesIncomingContext(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.Background())) })
	const traceID = "0af7651916cd43dd8448eb211c80319c"
	const parentID = "b7ad6b7169203331"
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("traceparent", "00-"+traceID+"-"+parentID+"-01"))
	info := &grpc.UnaryServerInfo{FullMethod: method}

	_, err := interceptor.Tracing(provider, propagation.TraceContext{})(ctx, nil, info, func(ctx context.Context, _ any) (any, error) {
		sc := trace.SpanContextFromContext(ctx)
		require.Equal(t, traceID, sc.TraceID().String())
		require.NotEqual(t, parentID, sc.SpanID().String())
		return nil, status.Error(codes.NotFound, "trip not found")
	})
	require.Equal(t, codes.NotFound, status.Code(err))
	spans := recorder.Ended()
	require.Len(t, spans, 1)
	require.Equal(t, parentID, spans[0].Parent().SpanID().String())
	require.Equal(t, trace.SpanKindServer, spans[0].SpanKind())
}

func TestMetricsAndLoggingObserveRecoveredPanic(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.Background())) })
	metrics, err := interceptor.NewMetrics(provider.Meter("test"))
	require.NoError(t, err)
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	info := &grpc.UnaryServerInfo{FullMethod: method}

	_, err = metrics.Unary()(context.Background(), nil, info, func(ctx context.Context, req any) (any, error) {
		return interceptor.Logging(log)(ctx, req, info, func(ctx context.Context, req any) (any, error) {
			return interceptor.Recover(log)(ctx, req, info, func(context.Context, any) (any, error) {
				panic("test panic")
			})
		})
	})
	require.Equal(t, codes.Internal, status.Code(err))
	require.Contains(t, logs.String(), "grpc request handled")
	require.Contains(t, logs.String(), `"status":"Internal"`)

	var data metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &data))
	found := make(map[string]bool)
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			found[m.Name] = true
			switch m.Name {
			case "grpc.server.requests":
				sum, ok := m.Data.(metricdata.Sum[int64])
				require.True(t, ok)
				require.Len(t, sum.DataPoints, 1)
				require.EqualValues(t, 1, sum.DataPoints[0].Value)
			case "grpc.server.active_requests":
				sum, ok := m.Data.(metricdata.Sum[int64])
				require.True(t, ok)
				require.Len(t, sum.DataPoints, 1)
				require.Zero(t, sum.DataPoints[0].Value)
			case "grpc.server.request.duration":
				histogram, ok := m.Data.(metricdata.Histogram[float64])
				require.True(t, ok)
				require.Len(t, histogram.DataPoints, 1)
				require.EqualValues(t, 1, histogram.DataPoints[0].Count)
			}
		}
	}
	require.Len(t, found, 3)
}
