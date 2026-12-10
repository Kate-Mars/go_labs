package interceptor

import (
	"context"
	"log/slog"
	"runtime/debug"

	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func Recover(log *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
		defer func() {
			if recover() != nil {
				sc := trace.SpanContextFromContext(ctx)
				log.ErrorContext(ctx, "grpc panic recovered",
					"service", serviceName,
					"method", info.FullMethod,
					"stack", string(debug.Stack()),
					traceIDField, sc.TraceID().String(),
					spanIDField, sc.SpanID().String(),
				)
				resp = nil
				err = status.Error(codes.Internal, "internal error")
			}
		}()

		return handler(ctx, req)
	}
}
