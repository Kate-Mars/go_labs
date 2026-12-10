//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package addposition

import (
	"context"

	"github.com/google/uuid"

	tripv1 "github.com/Kate-Mars/go_labs/internal/generated/trip/v1"
	"github.com/Kate-Mars/go_labs/internal/grpc/common"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
	uc "github.com/Kate-Mars/go_labs/internal/usecase/trip/positions/save"
)

type usecase interface {
	Do(ctx context.Context, in uc.Input) (model.Position, error)
}
type positionCanceller interface{ Cancel(tripID uuid.UUID) bool }

type Handler struct {
	uc     usecase
	cancel positionCanceller
}

func NewHandler(u usecase, cancel positionCanceller) *Handler { return &Handler{uc: u, cancel: cancel} }

func (h *Handler) AddPosition(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	in, err := toInput(req)
	if err != nil {
		return nil, common.ToStatus(err)
	}
	p, err := h.uc.Do(ctx, in)
	if err != nil {
		return nil, common.ToStatus(err)
	}
	if h.cancel != nil {
		h.cancel.Cancel(in.TripID)
	}
	return common.ToPosition(p), nil
}

func toInput(req *tripv1.AddPositionRequest) (uc.Input, error) {
	id, err := common.ParseID(req.GetTripId(), "trip_id")
	if err != nil {
		return uc.Input{}, err
	}
	lat, lng, err := common.ParseCoordinates(req.GetCoordinates(), "coordinates")
	if err != nil {
		return uc.Input{}, err
	}
	at, err := common.ParseTime(req.GetRecordedAt(), "recorded_at")
	if err != nil {
		return uc.Input{}, err
	}
	return uc.Input{TripID: id, Latitude: lat, Longitude: lng, RecordedAt: at}, nil
}
