//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package finish

import (
	"context"

	"github.com/google/uuid"

	tripv1 "github.com/Kate-Mars/go_labs/internal/generated/trip/v1"
	"github.com/Kate-Mars/go_labs/internal/grpc/common"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

type usecase interface {
	Do(ctx context.Context, id uuid.UUID) (model.Trip, error)
}

type Handler struct{ uc usecase }

func NewHandler(u usecase) *Handler { return &Handler{uc: u} }

func (h *Handler) FinishTrip(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	id, err := common.ParseID(req.GetTripId(), "trip_id")
	if err != nil {
		return nil, common.ToStatus(err)
	}
	t, err := h.uc.Do(ctx, id)
	if err != nil {
		return nil, common.ToStatus(err)
	}
	return common.ToTrip(t), nil
}
