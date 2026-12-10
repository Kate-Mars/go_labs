package trip_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/Kate-Mars/go_labs/internal/domain/trip"
	pb "github.com/Kate-Mars/go_labs/internal/generated/trip/v1"
	grpcTrip "github.com/Kate-Mars/go_labs/internal/grpc/trip"
	"github.com/Kate-Mars/go_labs/internal/grpc/trip/addposition"
	"github.com/Kate-Mars/go_labs/internal/grpc/trip/create"
	"github.com/Kate-Mars/go_labs/internal/grpc/trip/finish"
	"github.com/Kate-Mars/go_labs/internal/grpc/trip/get"
	"github.com/Kate-Mars/go_labs/internal/grpc/trip/listpositions"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
	createuc "github.com/Kate-Mars/go_labs/internal/usecase/trip/create"
	saveuc "github.com/Kate-Mars/go_labs/internal/usecase/trip/positions/save"
)

type createStub func(context.Context, createuc.Input) (createuc.Output, error)

func (f createStub) Do(ctx context.Context, in createuc.Input) (createuc.Output, error) {
	return f(ctx, in)
}

type tripStub func(context.Context, uuid.UUID) (model.Trip, error)

func (f tripStub) Do(ctx context.Context, id uuid.UUID) (model.Trip, error) { return f(ctx, id) }

type saveStub func(context.Context, saveuc.Input) (model.Position, error)

func (f saveStub) Do(ctx context.Context, in saveuc.Input) (model.Position, error) { return f(ctx, in) }

type listStub func(context.Context, uuid.UUID) ([]model.Position, error)

func (f listStub) Do(ctx context.Context, id uuid.UUID) ([]model.Position, error) { return f(ctx, id) }

type fixture struct {
	trip     model.Trip
	position model.Position
	err      error
}

func (f fixture) service(t *testing.T) *grpcTrip.Service {
	t.Helper()
	return grpcTrip.NewService(create.NewHandler(createStub(func(_ context.Context, in createuc.Input) (createuc.Output, error) {
		require.Equal(t, f.trip.UserID, in.UserID)
		require.Equal(t, f.trip.DriverID, in.DriverID)
		require.Equal(t, f.trip.Price, in.Price)
		require.Equal(t, f.trip.StartLatitude, in.StartLatitude)
		require.Equal(t, f.trip.EndLongitude, in.EndLongitude)
		return createuc.Output{Trip: f.trip, Created: true}, f.err
	})), get.NewHandler(tripStub(func(_ context.Context, id uuid.UUID) (model.Trip, error) {
		require.Equal(t, f.trip.ID, id)
		return f.trip, f.err
	})), finish.NewHandler(tripStub(func(_ context.Context, id uuid.UUID) (model.Trip, error) {
		require.Equal(t, f.trip.ID, id)
		out := f.trip
		out.Status = model.StatusCompleted
		at := f.position.RecordedAt
		out.FinishedAt = &at
		return out, f.err
	})), addposition.NewHandler(saveStub(func(_ context.Context, in saveuc.Input) (model.Position, error) {
		require.Equal(t, f.trip.ID, in.TripID)
		require.Equal(t, f.position.Latitude, in.Latitude)
		require.True(t, f.position.RecordedAt.Equal(in.RecordedAt))
		return f.position, f.err
	}), nil), listpositions.NewHandler(listStub(func(_ context.Context, id uuid.UUID) ([]model.Position, error) {
		require.Equal(t, f.trip.ID, id)
		return []model.Position{f.position}, f.err
	})))
}

func TestTripRPCs(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	tr := model.Trip{ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(), Price: 1450, Status: model.StatusActive, StartedAt: now, StartLatitude: 59.9, EndLongitude: 30.3}
	f := fixture{trip: tr, position: model.Position{ID: 1, TripID: tr.ID, Latitude: 59.9, Longitude: 30.3, RecordedAt: now}}
	ctx := context.Background()
	id := tr.ID.String()
	cr := &pb.CreateTripRequest{UserId: tr.UserID.String(), DriverId: tr.DriverID.String(), StartPoint: &pb.Coordinates{Latitude: tr.StartLatitude}, EndPoint: &pb.Coordinates{Longitude: tr.EndLongitude}, Price: tr.Price}
	gr := &pb.GetTripRequest{TripId: id}
	fr := &pb.FinishTripRequest{TripId: id}
	ar := &pb.AddPositionRequest{TripId: id, Coordinates: &pb.Coordinates{Latitude: f.position.Latitude, Longitude: f.position.Longitude}, RecordedAt: timestamppb.New(now)}
	lr := &pb.ListPositionsRequest{TripId: id}
	s := f.service(t)
	created, err := s.CreateTrip(ctx, cr)
	require.NoError(t, err)
	require.Equal(t, id, created.GetId())
	require.Equal(t, tr.Price, created.GetPrice())
	got, err := s.GetTrip(ctx, gr)
	require.NoError(t, err)
	require.Equal(t, created, got)
	finished, err := s.FinishTrip(ctx, fr)
	require.NoError(t, err)
	require.Equal(t, pb.TripStatus_TRIP_STATUS_COMPLETED, finished.GetStatus())
	require.NotNil(t, finished.GetFinishedAt())
	position, err := s.AddPosition(ctx, ar)
	require.NoError(t, err)
	require.Equal(t, id, position.GetTripId())
	require.Equal(t, f.position.Latitude, position.GetCoordinates().GetLatitude())
	list, err := s.ListPositions(ctx, lr)
	require.NoError(t, err)
	require.Len(t, list.GetPositions(), 1)
	require.Equal(t, position, list.GetPositions()[0])
	cases := []struct {
		name string
		err  error
		code codes.Code
	}{
		{"validation", &domain.ValidationError{Field: "price", Message: "invalid"}, codes.InvalidArgument},
		{"not_found", domain.ErrNotFound, codes.NotFound},
		{"completed", domain.ErrAlreadyDone, codes.FailedPrecondition},
		{"driver_busy", domain.ErrDriverBusy, codes.AlreadyExists},
		{"internal", errors.New("database failure"), codes.Internal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			failure := f
			failure.err = tc.err
			s := failure.service(t)
			_, err := s.CreateTrip(ctx, cr)
			require.Equal(t, tc.code, status.Code(err))
			_, err = s.GetTrip(ctx, gr)
			require.Equal(t, tc.code, status.Code(err))
			_, err = s.FinishTrip(ctx, fr)
			require.Equal(t, tc.code, status.Code(err))
			_, err = s.AddPosition(ctx, ar)
			require.Equal(t, tc.code, status.Code(err))
			_, err = s.ListPositions(ctx, lr)
			require.Equal(t, tc.code, status.Code(err))
		})
	}
	t.Run("nil_requests", func(t *testing.T) {
		_, err := s.CreateTrip(ctx, nil)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = s.GetTrip(ctx, nil)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = s.FinishTrip(ctx, nil)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = s.AddPosition(ctx, nil)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = s.ListPositions(ctx, nil)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	})
}
