package server

import (
	"log/slog"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	tripv1 "github.com/Kate-Mars/go_labs/internal/generated/trip/v1"
	"github.com/Kate-Mars/go_labs/internal/grpc/interceptor"
)

func New(log *slog.Logger, service tripv1.TripServiceServer) (*grpc.Server, *health.Server, error) {
	chain, err := interceptor.NewChain(log)
	if err != nil {
		return nil, nil, err
	}

	srv := grpc.NewServer(grpc.ChainUnaryInterceptor(chain...), grpc.ChainStreamInterceptor(interceptor.StreamChain(chain)...))
	tripv1.RegisterTripServiceServer(srv, service)

	healthServer := health.NewServer()
	healthServer.SetServingStatus(tripv1.TripService_ServiceDesc.ServiceName, healthv1.HealthCheckResponse_SERVING)
	healthv1.RegisterHealthServer(srv, healthServer)
	reflection.Register(srv)

	return srv, healthServer, nil
}
