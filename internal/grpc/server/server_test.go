package server_test

import (
	"context"
	"log/slog"
	"testing"

	healthv1 "google.golang.org/grpc/health/grpc_health_v1"

	tripv1 "github.com/Kate-Mars/go_labs/internal/generated/trip/v1"
	"github.com/Kate-Mars/go_labs/internal/grpc/server"
)

type stubService struct {
	tripv1.UnimplementedTripServiceServer
}

func TestNew(t *testing.T) {
	srv, healthServer, err := server.New(slog.Default(), &stubService{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.GracefulStop)

	services := srv.GetServiceInfo()
	for _, name := range []string{
		tripv1.TripService_ServiceDesc.ServiceName,
		"grpc.health.v1.Health",
		"grpc.reflection.v1.ServerReflection",
		"grpc.reflection.v1alpha.ServerReflection",
	} {
		if _, ok := services[name]; !ok {
			t.Errorf("service %s not registered", name)
		}
	}
	for _, name := range []string{"", tripv1.TripService_ServiceDesc.ServiceName} {
		response, err := healthServer.Check(context.Background(), &healthv1.HealthCheckRequest{Service: name})
		if err != nil || response.GetStatus() != healthv1.HealthCheckResponse_SERVING {
			t.Fatalf("health %q: response=%v err=%v", name, response, err)
		}
	}
	healthServer.Shutdown()
	response, err := healthServer.Check(context.Background(), &healthv1.HealthCheckRequest{})
	if err != nil || response.GetStatus() != healthv1.HealthCheckResponse_NOT_SERVING {
		t.Fatalf("shutdown health: response=%v err=%v", response, err)
	}
}
