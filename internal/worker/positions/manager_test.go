package positions

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Kate-Mars/go_labs/internal/infra/telemetry"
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
		100,
		time.Second,
	)

	ticker := newFakeTicker()

	m.scanner.newTicker = func(time.Duration) Ticker {
		return ticker
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	m.Start(ctx)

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

	if err := m.Stop(stopCtx); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
}

func TestManager_DrainsQueueOnStop(t *testing.T) {
	const n = 10

	repo := &fakeRepo{}
	gw := &fakeGateway{}

	m := NewManager(
		newTestLogger(),
		repo,
		gw,
		nil,
		time.Hour,
		time.Minute,
		2,
		n,
		100,
		time.Second,
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	for i := 0; i < n; i++ {
		if got := m.queue.TryEnqueue(model.StaleTrip{
			TripID:   uuid.New(),
			DriverID: uuid.New(),
		}); got != resultQueued {
			t.Fatalf("enqueue = %q, want queued", got)
		}
	}

	m.Start(ctx)

	stopCtx, stopCancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer stopCancel()

	if err := m.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	if gw.callCount() != n {
		t.Errorf("gateway calls = %d, want %d", gw.callCount(), n)
	}

	if m.queue.Len() != 0 {
		t.Errorf("queue len = %d, want 0", m.queue.Len())
	}

	waitDone(t, m.stopDone)
}

type blockingGateway struct {
	entered chan struct{}
	exited  chan struct{}
}

func (g *blockingGateway) RequestPosition(
	ctx context.Context,
	_, _ uuid.UUID,
) error {
	close(g.entered)

	<-ctx.Done()

	close(g.exited)

	return ctx.Err()
}

func TestManager_CancelsWorkersOnShutdownTimeout(t *testing.T) {
	repo := &fakeRepo{}

	gw := &blockingGateway{
		entered: make(chan struct{}),
		exited:  make(chan struct{}),
	}

	m := NewManager(
		newTestLogger(),
		repo,
		gw,
		nil,
		time.Hour,
		time.Minute,
		1,
		10,
		100,
		time.Hour,
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if got := m.queue.TryEnqueue(model.StaleTrip{
		TripID:   uuid.New(),
		DriverID: uuid.New(),
	}); got != resultQueued {
		t.Fatalf("enqueue = %q, want queued", got)
	}

	m.Start(ctx)

	waitDone(t, gw.entered)

	stopCtx, stopCancel := context.WithDeadline(
		context.Background(),
		time.Now().Add(-time.Second),
	)
	defer stopCancel()

	err := m.Stop(stopCtx)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop = %v, want DeadlineExceeded", err)
	}

	waitDone(t, gw.exited)
	waitDone(t, m.stopDone)
}

func TestManager_CancelCountsOnce(t *testing.T) {
	counts := &staleCounter{values: make(map[string]int64)}
	gw := &fakeGateway{}
	m := NewManager(newTestLogger(), &fakeRepo{}, gw, &telemetry.BusinessMetrics{PositionRequests: counts}, time.Hour, time.Minute, 1, 1, 100, time.Second)
	id := uuid.New()
	m.queue.TryEnqueue(model.StaleTrip{TripID: id})
	if !m.Cancel(id) || m.Cancel(id) {
		t.Fatal("unexpected cancellation")
	}
	m.queue.Close()
	m.worker.Run(context.Background())
	if counts.values["cancelled"] != 1 || gw.callCount() != 0 {
		t.Fatalf("metrics=%v pushes=%d", counts.values, gw.callCount())
	}
}
