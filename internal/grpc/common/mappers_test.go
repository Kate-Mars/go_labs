package common_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/Kate-Mars/go_labs/internal/generated/trip/v1"
	"github.com/Kate-Mars/go_labs/internal/grpc/common"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

func TestMapping(t *testing.T) {
	const timeField = "time"
	t.Parallel()
	now := time.Now().UTC()
	id := uuid.New()
	require.Nil(t, common.ToTimestamp(time.Time{}))
	zero, err := common.ParseTime(nil, timeField)
	require.NoError(t, err)
	require.True(t, zero.IsZero())
	_, err = common.ParseTime(&timestamppb.Timestamp{Nanos: -1}, timeField)
	require.Error(t, err)
	at, err := common.ParseTime(common.ToTimestamp(now), timeField)
	require.NoError(t, err)
	require.True(t, at.Equal(now))
	_, _, err = common.ParseCoordinates(nil, "coordinates")
	require.Error(t, err)
	lat, lng, err := common.ParseCoordinates(&pb.Coordinates{Latitude: 0, Longitude: 30}, "coordinates")
	require.NoError(t, err)
	require.Zero(t, lat)
	require.Equal(t, float64(30), lng)
	parsed, err := common.ParseID(id.String(), "id")
	require.NoError(t, err)
	require.Equal(t, id, parsed)
	_, err = common.ParseID("bad", "id")
	require.Error(t, err)
	tr := common.ToTrip(model.Trip{ID: id, Status: model.StatusActive, Price: 100, StartedAt: now})
	require.Equal(t, pb.TripStatus_TRIP_STATUS_ACTIVE, tr.GetStatus())
	require.Equal(t, int64(100), tr.GetPrice())
	require.Nil(t, tr.GetFinishedAt())
	require.Nil(t, tr.GetLastPositionAt())
	require.Nil(t, common.ToTrip(model.Trip{FinishedAt: &zero}).GetFinishedAt())
	require.Equal(t, pb.TripStatus_TRIP_STATUS_UNSPECIFIED, common.ToTrip(model.Trip{}).GetStatus())
	require.Equal(t, pb.TripStatus_TRIP_STATUS_COMPLETED, common.ToTrip(model.Trip{Status: model.StatusCompleted}).GetStatus())
	p := common.ToPosition(model.Position{TripID: id, Latitude: lat, Longitude: lng, RecordedAt: now})
	require.Equal(t, id.String(), p.GetTripId())
	require.True(t, p.GetRecordedAt().AsTime().Equal(now))
	require.Nil(t, common.ToPosition(model.Position{}).GetRecordedAt())
}
