package interceptor

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	serviceName  = "trip-service"
	traceIDField = "trace_id"
	spanIDField  = "span_id"
)

func Logging(log *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()
		resp, err := handler(ctx, req)
		code := status.Code(err)
		sc := trace.SpanContextFromContext(ctx)
		level := slog.LevelInfo
		if code == codes.Internal || code == codes.Unknown || code == codes.DataLoss {
			level = slog.LevelError
		}

		log.Log(ctx, level, "grpc request handled",
			"service", serviceName,
			"method", info.FullMethod,
			"status", code.String(),
			"duration_ms", time.Since(start).Milliseconds(),
			traceIDField, sc.TraceID().String(),
			spanIDField, sc.SpanID().String(),
		)

		return resp, err
	}
}
