package positionstream_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Kate-Mars/go_labs/internal/infra/positionstream"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

func TestSlowSubscriberDoesNotBlockOthers(t *testing.T) {
	t.Parallel()
	hub := positionstream.New()
	defer hub.Close()
	id := uuid.New()
	slow, err := hub.Subscribe(id)
	require.NoError(t, err)
	fast, err := hub.Subscribe(id)
	require.NoError(t, err)
	other, err := hub.Subscribe(uuid.New())
	require.NoError(t, err)
	for i := int64(1); i <= 100; i++ {
		p := model.Position{ID: i, TripID: id}
		hub.Publish(p)
		select {
		case got := <-fast.Positions():
			require.Equal(t, p, got)
		default:
			t.Fatal("fast subscriber missed position")
		}
	}
	select {
	case <-slow.Done():
		require.ErrorIs(t, slow.Err(), positionstream.ErrSlowSubscriber)
	default:
		t.Fatal("slow subscriber was not closed")
	}
	select {
	case <-other.Positions():
		t.Fatal("position leaked to another trip")
	default:
	}
	hub.Finish(id)
	require.NoError(t, fast.Err())
	select {
	case <-other.Done():
		t.Fatal("unrelated trip closed")
	default:
	}
	hub.Close()
	require.ErrorIs(t, other.Err(), positionstream.ErrClosed)
	_, err = hub.Subscribe(id)
	require.ErrorIs(t, err, positionstream.ErrClosed)
}
