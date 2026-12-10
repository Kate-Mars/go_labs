package interceptor

import (
	"log/slog"

	"go.opentelemetry.io/otel"
	"google.golang.org/grpc"
)

func NewChain(log *slog.Logger) ([]grpc.UnaryServerInterceptor, error) {
	metrics, err := NewMetrics(otel.Meter(instrumentationName))
	if err != nil {
		return nil, err
	}

	// Recovery must be innermost so the other interceptors observe INTERNAL.
	return []grpc.UnaryServerInterceptor{
		Tracing(otel.GetTracerProvider(), otel.GetTextMapPropagator()),
		metrics.Unary(),
		Logging(log),
		Recover(log),
	}, nil
}
