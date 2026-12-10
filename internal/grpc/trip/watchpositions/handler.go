package watchpositions

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	domain "github.com/Kate-Mars/go_labs/internal/domain/trip"
	pb "github.com/Kate-Mars/go_labs/internal/generated/trip/v1"
	"github.com/Kate-Mars/go_labs/internal/grpc/common"
	"github.com/Kate-Mars/go_labs/internal/infra/positionstream"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

const finishDrainTimeout = time.Second

type getter interface {
	Do(context.Context, uuid.UUID) (model.Trip, error)
}

type Handler struct {
	get getter
	hub *positionstream.Hub
}

func NewHandler(get getter, hub *positionstream.Hub) *Handler { return &Handler{get: get, hub: hub} }

func (h *Handler) WatchTripPositions(req *pb.WatchTripPositionsRequest, stream pb.TripService_WatchTripPositionsServer) error {
	id, err := common.ParseID(req.GetTripId(), "trip_id")
	if err != nil {
		return common.ToStatus(err)
	}
	// Subscribe before checking the database: a concurrent Finish cannot be missed.
	sub, err := h.hub.Subscribe(id)
	if err != nil {
		return subscriptionError(err)
	}
	defer h.hub.Unsubscribe(id, sub)
	t, err := h.get.Do(stream.Context(), id)
	if err != nil {
		return common.ToStatus(err)
	}
	if t.Status != model.StatusActive {
		return common.ToStatus(domain.ErrAlreadyDone)
	}
	if err := stream.SendHeader(metadata.Pairs("watch-ready", "true")); err != nil {
		return err
	}
	return forward(stream, sub)
}

func subscriptionError(err error) error {
	switch {
	case errors.Is(err, positionstream.ErrSlowSubscriber):
		return status.Error(codes.ResourceExhausted, err.Error())
	case errors.Is(err, positionstream.ErrClosed):
		return status.Error(codes.Unavailable, err.Error())
	default:
		return nil
	}
}

// A single sender owns Send. If transport flow control blocks it, returning
// from the RPC on overflow/finish/shutdown closes the RPC and releases Send.
func forward(stream pb.TripService_WatchTripPositionsServer, sub *positionstream.Subscription) error {
	ctx, cancel := context.WithCancel(stream.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- sendPositions(ctx, stream, sub) }()
	select {
	case <-sub.Done():
		if err := subscriptionError(sub.Err()); err != nil {
			return err
		}
		// Finish drains already committed points for responsive clients, but
		// cannot wait indefinitely on a client blocked by flow control.
		timer := time.NewTimer(finishDrainTimeout)
		defer timer.Stop()
		select {
		case err := <-result:
			return err
		case <-ctx.Done():
			return status.FromContextError(ctx.Err()).Err()
		case <-timer.C:
			return subscriptionError(positionstream.ErrSlowSubscriber)
		}
	case <-ctx.Done():
		return status.FromContextError(ctx.Err()).Err()
	case err := <-result:
		return err
	}
}

func sendPositions(ctx context.Context, stream pb.TripService_WatchTripPositionsServer, sub *positionstream.Subscription) error {
	for {
		select {
		case <-ctx.Done():
			return status.FromContextError(ctx.Err()).Err()
		case <-sub.Done():
			if err := subscriptionError(sub.Err()); err != nil {
				return err
			}
			return drain(stream, sub)
		case p := <-sub.Positions():
			select {
			case <-sub.Done():
				if err := subscriptionError(sub.Err()); err != nil {
					return err
				}
				// A normal finish still delivers points queued before it.
			default:
			}
			if err := stream.Send(common.ToPosition(p)); err != nil {
				return err
			}
		}
	}
}

func drain(stream pb.TripService_WatchTripPositionsServer, sub *positionstream.Subscription) error {
	for {
		select {
		case <-stream.Context().Done():
			return status.FromContextError(stream.Context().Err()).Err()
		case p := <-sub.Positions():
			if err := stream.Send(common.ToPosition(p)); err != nil {
				return err
			}
		default:
			return nil
		}
	}
}
