package positions

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/Kate-Mars/go_labs/internal/infra/telemetry"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

type fakeTicker struct {
	ch      chan time.Time
	stopped chan struct{}
}

func newFakeTicker() *fakeTicker {
	return &fakeTicker{
		ch:      make(chan time.Time),
		stopped: make(chan struct{}),
	}
}

func (f *fakeTicker) C() <-chan time.Time {
	return f.ch
}

func (f *fakeTicker) Stop() {
	close(f.stopped)
}

func (f *fakeTicker) Tick(t *testing.T) {
	t.Helper()

	select {
	case f.ch <- time.Now():
	case <-time.After(5 * time.Second):
		t.Fatal("scanner did not receive tick")
	}
}

type fakeRepo struct {
	mu    sync.Mutex
	trips []model.StaleTrip
	err   error
	calls int
}

func (f *fakeRepo) FindStale(ctx context.Context, staleAfter time.Duration, limit int, after *model.StaleTrip) ([]model.StaleTrip, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls++

	if f.err != nil {
		return nil, f.err
	}

	start := 0
	if after != nil {
		for start < len(f.trips) && f.trips[start].TripID != after.TripID {
			start++
		}
		if start < len(f.trips) {
			start++
		}
	}
	end := min(start+limit, len(f.trips))
	out := make([]model.StaleTrip, end-start)
	copy(out, f.trips[start:end])

	return out, nil
}

func (f *fakeRepo) setTrips(trips []model.StaleTrip) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.trips = trips
}

func (f *fakeRepo) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.calls
}

func newTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("operation did not complete")
	}
}

func TestScanner_ManualTicker(t *testing.T) {
	repo := &fakeRepo{}
	repo.setTrips([]model.StaleTrip{
		{TripID: uuid.New(), DriverID: uuid.New()},
	})

	q := NewQueue(10)
	sc := NewScanner(
		newTestLogger(),
		repo,
		q,
		nil,
		time.Hour,
		time.Minute,
		100,
	)

	ticker := newFakeTicker()
	sc.newTicker = func(time.Duration) Ticker {
		return ticker
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})

	go func() {
		defer close(done)
		sc.Run(ctx)
	}()

	ticker.Tick(t)
	ticker.Tick(t)

	cancel()
	waitDone(t, done)
	waitDone(t, ticker.stopped)

	if repo.callCount() == 0 {
		t.Error("scanner did not call FindStale")
	}

	if q.Len() != 1 {
		t.Errorf("queue len = %d, want 1", q.Len())
	}
}

func TestScanner_EnqueuesStaleTrips(t *testing.T) {
	repo := &fakeRepo{}
	repo.setTrips([]model.StaleTrip{
		{TripID: uuid.New(), DriverID: uuid.New()},
		{TripID: uuid.New(), DriverID: uuid.New()},
	})

	q := NewQueue(10)
	sc := NewScanner(
		newTestLogger(),
		repo,
		q,
		nil,
		time.Hour,
		time.Minute,
		100,
	)

	sc.scan(context.Background())

	if q.Len() != 2 {
		t.Errorf("queue len = %d, want 2", q.Len())
	}
}

func TestScanner_DuplicateOnNextTick(t *testing.T) {
	repo := &fakeRepo{}
	repo.setTrips([]model.StaleTrip{
		{TripID: uuid.New(), DriverID: uuid.New()},
	})

	q := NewQueue(10)
	sc := NewScanner(
		newTestLogger(),
		repo,
		q,
		nil,
		time.Hour,
		time.Minute,
		100,
	)

	ctx := context.Background()

	sc.scan(ctx)
	sc.scan(ctx)

	if repo.callCount() != 2 {
		t.Errorf("repo calls = %d, want 2", repo.callCount())
	}

	if q.Len() != 1 {
		t.Errorf("queue len = %d, want 1", q.Len())
	}
}

func TestScanner_DoesNotBlockWhenQueueFull(t *testing.T) {
	repo := &fakeRepo{}
	repo.setTrips([]model.StaleTrip{
		{TripID: uuid.New(), DriverID: uuid.New()},
		{TripID: uuid.New(), DriverID: uuid.New()},
		{TripID: uuid.New(), DriverID: uuid.New()},
	})

	q := NewQueue(1)
	sc := NewScanner(
		newTestLogger(),
		repo,
		q,
		nil,
		time.Hour,
		time.Minute,
		100,
	)

	done := make(chan struct{})

	go func() {
		defer close(done)
		sc.scan(context.Background())
	}()

	waitDone(t, done)

	if q.Len() != 1 {
		t.Errorf("queue len = %d, want 1", q.Len())
	}
}

func TestScanner_FindStaleErrorDoesNotPanic(t *testing.T) {
	repo := &fakeRepo{err: errors.New("db down")}
	q := NewQueue(10)

	sc := NewScanner(
		newTestLogger(),
		repo,
		q,
		nil,
		time.Hour,
		time.Minute,
		100,
	)

	sc.scan(context.Background())

	if q.Len() != 0 {
		t.Errorf("queue len = %d, want 0", q.Len())
	}
}

func TestScanner_Batches(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		capacity, wantCalls, wantQueued int
		wantRows                        int64
	}{
		{"all", 250, 3, 250, 250}, {"full", 50, 1, 50, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trips := make([]model.StaleTrip, 250)
			for i := range trips {
				trips[i] = model.StaleTrip{TripID: uuid.New(), DriverID: uuid.New(), StaleSince: time.Unix(int64(i), 0)}
			}
			repo := &fakeRepo{trips: trips}
			q := NewQueue(tc.capacity)
			histogram := &rowsHistogram{}
			metrics := &telemetry.BusinessMetrics{StaleRowsRead: histogram}
			sc := NewScanner(newTestLogger(), repo, q, metrics, time.Hour, time.Minute, 100)
			sc.scan(context.Background())
			if repo.callCount() != tc.wantCalls {
				t.Fatalf("queries = %d, want %d", repo.callCount(), tc.wantCalls)
			}
			if q.Len() != tc.wantQueued {
				t.Fatalf("queue = %d, want %d", q.Len(), tc.wantQueued)
			}
			if len(histogram.values) != 1 || histogram.values[0] != tc.wantRows {
				t.Fatalf("rows_read = %v, want [%d]", histogram.values, tc.wantRows)
			}
			q.Close()
			for i := 0; i < tc.wantQueued; i++ {
				task, ok := q.Take(context.Background())
				if !ok || task.TripID != trips[i].TripID {
					t.Fatalf("unexpected task at %d", i)
				}
			}
		})
	}
}

type rowsHistogram struct {
	metric.Int64Histogram
	values []int64
}

func (h *rowsHistogram) Record(_ context.Context, value int64, _ ...metric.RecordOption) {
	h.values = append(h.values, value)
}

func TestScanner_PriorityEvictionMetrics(t *testing.T) {
	q := NewQueue(1)
	newer := model.StaleTrip{TripID: uuid.New(), StaleSince: time.Unix(3, 0)}
	older := model.StaleTrip{TripID: uuid.New(), StaleSince: time.Unix(1, 0)}
	q.TryEnqueue(newer)
	repo := &fakeRepo{trips: []model.StaleTrip{older}}
	counts := &staleCounter{values: make(map[string]int64)}
	sc := NewScanner(newTestLogger(), repo, q, &telemetry.BusinessMetrics{StaleChecks: counts}, time.Hour, time.Minute, 100)
	sc.scan(context.Background())
	if counts.values[enqueueQueued] != 1 || counts.values[enqueueDropped] != 1 {
		t.Fatalf("metrics = %v", counts.values)
	}
	q.Close()
	task, ok := q.Take(context.Background())
	if !ok || task.TripID != older.TripID {
		t.Fatal("older trip must replace newer trip")
	}
}

type staleCounter struct {
	metric.Int64Counter
	values map[string]int64
}

func (c *staleCounter) Add(_ context.Context, value int64, opts ...metric.AddOption) {
	cfg := metric.NewAddConfig(opts)
	attrs := cfg.Attributes()
	result, ok := attrs.Value(attribute.Key("result"))
	if ok {
		c.values[result.AsString()] += value
	}
}
