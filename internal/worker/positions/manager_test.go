package positions

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

func TestManager_StartStop(t *testing.T) {
	repo := &fakeRepo{}

	repo.setTrips([]model.StaleTrip{
		{TripID: uuid.New(), DriverID: uuid.New()},
		{TripID: uuid.New(), DriverID: uuid.New()},
	})

	gw := &fakeGateway{
		called: make(chan struct{}, 2),
	}

	m := NewManager(
		newTestLogger(),
		repo,
		gw,
		nil,
		time.Hour,
		time.Minute,
		2,
		10,
		time.Second,
	)

	ticker := newFakeTicker()

	m.scanner.newTicker = func(time.Duration) Ticker {
		return ticker
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	m.Start(ctx)

	t.Cleanup(func() {
		cancel()
	})

	ticker.Tick(t)

	for i := 0; i < 2; i++ {
		select {
		case <-gw.called:
		case <-time.After(5 * time.Second):
			t.Fatal("gateway did not receive request")
		}
	}

	stopCtx, stopCancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer stopCancel()

	if err := m.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	waitDone(t, ticker.stopped)

	if gw.callCount() != 2 {
		t.Errorf("gateway calls = %d, want 2", gw.callCount())
	}
}
