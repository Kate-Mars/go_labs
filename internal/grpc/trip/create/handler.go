//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package create

import (
	"context"

	tripv1 "github.com/Kate-Mars/go_labs/internal/generated/trip/v1"
	"github.com/Kate-Mars/go_labs/internal/grpc/common"
	uc "github.com/Kate-Mars/go_labs/internal/usecase/trip/create"
)

type usecase interface {
	Do(ctx context.Context, in uc.Input) (uc.Output, error)
}

type Handler struct{ uc usecase }

func NewHandler(u usecase) *Handler { return &Handler{uc: u} }

func (h *Handler) CreateTrip(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	in, err := toInput(req)
	if err != nil {
		return nil, common.ToStatus(err)
	}
	out, err := h.uc.Do(ctx, in)
	if err != nil {
		return nil, common.ToStatus(err)
	}
	return common.ToTrip(out.Trip), nil
}

func toInput(req *tripv1.CreateTripRequest) (uc.Input, error) {
	userID, err := common.ParseID(req.GetUserId(), "user_id")
	if err != nil {
		return uc.Input{}, err
	}
	driverID, err := common.ParseID(req.GetDriverId(), "driver_id")
	if err != nil {
		return uc.Input{}, err
	}
	startLat, startLng, err := common.ParseCoordinates(req.GetStartPoint(), "start_point")
	if err != nil {
		return uc.Input{}, err
	}
	endLat, endLng, err := common.ParseCoordinates(req.GetEndPoint(), "end_point")
	if err != nil {
		return uc.Input{}, err
	}
	return uc.Input{
		UserID: userID, DriverID: driverID, StartLatitude: startLat,
		StartLongitude: startLng, EndLatitude: endLat, EndLongitude: endLng, Price: req.GetPrice(),
	}, nil
}
