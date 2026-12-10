package interceptor

import (
	"context"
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

// StreamChain reuses the same tracing, metrics, logging and recovery around a stream.
func StreamChain(chain []grpc.UnaryServerInterceptor) []grpc.StreamServerInterceptor {
	result := make([]grpc.StreamServerInterceptor, 0, len(chain))
	for _, unary := range chain {
		result = append(result, func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
			_, err := unary(stream.Context(), nil, &grpc.UnaryServerInfo{Server: srv, FullMethod: info.FullMethod}, func(ctx context.Context, _ any) (any, error) {
				return nil, next(srv, &contextStream{ServerStream: stream, ctx: ctx})
			})
			return err
		})
	}
	return result
}

type contextStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *contextStream) Context() context.Context { return s.ctx }
