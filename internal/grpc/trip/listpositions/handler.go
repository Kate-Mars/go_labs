//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package listpositions

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Kate-Mars/go_labs/internal/domain/trip"
	tripv1 "github.com/Kate-Mars/go_labs/internal/generated/trip/v1"
	"github.com/Kate-Mars/go_labs/internal/grpc/common"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

type usecase interface {
	Do(ctx context.Context, tripID uuid.UUID) ([]model.Position, error)
}

type Handler struct{ uc usecase }

func NewHandler(u usecase) *Handler { return &Handler{uc: u} }

func (h *Handler) ListPositions(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	id, err := common.ParseID(req.GetTripId(), "trip_id")
	if err != nil {
		return nil, common.ToStatus(err)
	}
	f, err := parseFilter(req)
	if err != nil {
		return nil, common.ToStatus(err)
	}
	positions, err := h.uc.Do(ctx, id)
	if err != nil {
		return nil, common.ToStatus(err)
	}
	return &tripv1.ListPositionsResponse{Positions: f.apply(positions)}, nil
}

type filter struct {
	from, to time.Time
	limit    int
}

func parseFilter(req *tripv1.ListPositionsRequest) (filter, error) {
	from, err := common.ParseTime(req.GetFrom(), "from")
	if err != nil {
		return filter{}, err
	}
	to, err := common.ParseTime(req.GetTo(), "to")
	if err != nil {
		return filter{}, err
	}
	if !from.IsZero() && !to.IsZero() && from.After(to) {
		return filter{}, &trip.ValidationError{Field: "from", Message: "must not be after to"}
	}
	if req.GetLimit() < 0 {
		return filter{}, &trip.ValidationError{Field: "limit", Message: "must not be negative"}
	}
	return filter{from: from, to: to, limit: int(req.GetLimit())}, nil
}

// The existing list usecase returns all positions. Apply optional proto response filters here.
func (f filter) apply(positions []model.Position) []*tripv1.Position {
	result := make([]*tripv1.Position, 0, len(positions))
	for _, p := range positions {
		if !f.from.IsZero() && p.RecordedAt.Before(f.from) {
			continue
		}
		if !f.to.IsZero() && p.RecordedAt.After(f.to) {
			continue
		}
		result = append(result, common.ToPosition(p))
		if f.limit > 0 && len(result) >= f.limit {
			break
		}
	}
	return result
}
