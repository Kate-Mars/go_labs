package interceptor

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
)

type Metrics struct {
	requests metric.Int64Counter
	duration metric.Float64Histogram
	active   metric.Int64UpDownCounter
}

func NewMetrics(meter metric.Meter) (*Metrics, error) {
	requests, err := meter.Int64Counter("grpc.server.requests", metric.WithDescription("Number of gRPC requests"), metric.WithUnit("{request}"))
	if err != nil {
		return nil, fmt.Errorf("create grpc requests counter: %w", err)
	}
	duration, err := meter.Float64Histogram("grpc.server.request.duration", metric.WithDescription("gRPC request duration in seconds"), metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create grpc duration histogram: %w", err)
	}
	active, err := meter.Int64UpDownCounter("grpc.server.active_requests", metric.WithDescription("Number of active gRPC requests"), metric.WithUnit("{request}"))
	if err != nil {
		return nil, fmt.Errorf("create grpc active requests counter: %w", err)
	}

	return &Metrics{requests: requests, duration: duration, active: active}, nil
}

func (m *Metrics) Unary() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()
		method := attribute.String(rpcMethodAttribute, info.FullMethod)
		m.active.Add(ctx, 1, metric.WithAttributes(method))
		defer m.active.Add(ctx, -1, metric.WithAttributes(method))

		resp, err := handler(ctx, req)
		attrs := metric.WithAttributes(method, attribute.Int(rpcStatusAttribute, int(status.Code(err))))
		m.requests.Add(ctx, 1, attrs)
		m.duration.Record(ctx, time.Since(start).Seconds(), attrs)

		return resp, err
	}
}
