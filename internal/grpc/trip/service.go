package trip

import (
	"context"

	tripv1 "github.com/Kate-Mars/go_labs/internal/generated/trip/v1"
	"github.com/Kate-Mars/go_labs/internal/grpc/trip/addposition"
	"github.com/Kate-Mars/go_labs/internal/grpc/trip/create"
	"github.com/Kate-Mars/go_labs/internal/grpc/trip/finish"
	"github.com/Kate-Mars/go_labs/internal/grpc/trip/get"
	"github.com/Kate-Mars/go_labs/internal/grpc/trip/listpositions"
)

// Service delegates each RPC to its transport handler.
type Service struct {
	tripv1.UnimplementedTripServiceServer
	create *create.Handler
	get    *get.Handler
	finish *finish.Handler
	add    *addposition.Handler
	list   *listpositions.Handler
}

var _ tripv1.TripServiceServer = (*Service)(nil)

func NewService(c *create.Handler, g *get.Handler, f *finish.Handler, a *addposition.Handler, l *listpositions.Handler) *Service {
	return &Service{create: c, get: g, finish: f, add: a, list: l}
}

func (s *Service) CreateTrip(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	return s.create.CreateTrip(ctx, req)
}

func (s *Service) GetTrip(ctx context.Context, req *tripv1.GetTripRequest) (*tripv1.Trip, error) {
	return s.get.GetTrip(ctx, req)
}

func (s *Service) FinishTrip(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	return s.finish.FinishTrip(ctx, req)
}

func (s *Service) AddPosition(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	return s.add.AddPosition(ctx, req)
}

func (s *Service) ListPositions(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	return s.list.ListPositions(ctx, req)
}
