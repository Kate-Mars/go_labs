package common

import (
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Kate-Mars/go_labs/internal/domain/trip"
)

func ToStatus(err error) error {
	if err == nil {
		return nil
	}
	var validation *trip.ValidationError
	switch {
	case errors.As(err, &validation):
		return status.Error(codes.InvalidArgument, validation.Error())
	case errors.Is(err, trip.ErrNotFound):
		return status.Error(codes.NotFound, "trip not found")
	case errors.Is(err, trip.ErrAlreadyDone):
		return status.Error(codes.FailedPrecondition, "trip already completed")
	case errors.Is(err, trip.ErrDriverBusy):
		return status.Error(codes.AlreadyExists, "driver already has an active trip")
	case errors.Is(err, trip.ErrIdempotencyConflict):
		return status.Error(codes.AlreadyExists, "idempotency conflict")
	default:
		return status.Error(codes.Internal, "internal error")
	}
}
