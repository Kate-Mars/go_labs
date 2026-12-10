package common

import (
	"math"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Kate-Mars/go_labs/internal/domain/trip"
	tripv1 "github.com/Kate-Mars/go_labs/internal/generated/trip/v1"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

func ParseID(value, field string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return uuid.Nil, &trip.ValidationError{Field: field, Message: "must be a UUID"}
	}
	return id, nil
}

func ParseCoordinates(p *tripv1.Coordinates, field string) (float64, float64, error) {
	if p == nil {
		return 0, 0, &trip.ValidationError{Field: field, Message: "is required"}
	}
	lat, lng := p.GetLatitude(), p.GetLongitude()
	if math.IsNaN(lat) || math.IsNaN(lng) {
		return 0, 0, &trip.ValidationError{Field: field, Message: "coordinates must be numbers"}
	}
	return lat, lng, nil
}

func ParseTime(ts *timestamppb.Timestamp, field string) (time.Time, error) {
	if ts == nil {
		return time.Time{}, nil
	}
	if err := ts.CheckValid(); err != nil {
		return time.Time{}, &trip.ValidationError{Field: field, Message: "invalid timestamp"}
	}
	return ts.AsTime(), nil
}

func ToTimestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func optionalTimestamp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return ToTimestamp(*t)
}

func ToTrip(t model.Trip) *tripv1.Trip {
	var state tripv1.TripStatus
	switch t.Status {
	case model.StatusActive:
		state = tripv1.TripStatus_TRIP_STATUS_ACTIVE
	case model.StatusCompleted:
		state = tripv1.TripStatus_TRIP_STATUS_COMPLETED
	default:
		state = tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED
	}
	return &tripv1.Trip{
		Id: t.ID.String(), UserId: t.UserID.String(), DriverId: t.DriverID.String(),
		StartPoint: &tripv1.Coordinates{Latitude: t.StartLatitude, Longitude: t.StartLongitude},
		EndPoint:   &tripv1.Coordinates{Latitude: t.EndLatitude, Longitude: t.EndLongitude},
		Price:      t.Price, Status: state, StartedAt: ToTimestamp(t.StartedAt),
		FinishedAt: optionalTimestamp(t.FinishedAt), LastPositionAt: optionalTimestamp(t.LastPositionAt),
	}
}

func ToPosition(p model.Position) *tripv1.Position {
	return &tripv1.Position{
		Id: p.ID, TripId: p.TripID.String(),
		Coordinates: &tripv1.Coordinates{Latitude: p.Latitude, Longitude: p.Longitude},
		RecordedAt:  ToTimestamp(p.RecordedAt),
	}
}
