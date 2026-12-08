package positions

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric"

	"github.com/Kate-Mars/go_labs/internal/infra/telemetry"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

type fakeGateway struct {
	mu     sync.Mutex
	calls  []uuid.UUID
	err    error
	called chan struct{}
}

func (f *fakeGateway) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	f.mu.Lock()
	f.calls = append(f.calls, tripID)
	f.mu.Unlock()

	if f.called != nil {
		select {
		case f.called <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	return f.err
}

func (f *fakeGateway) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.calls)
}

func TestWorker_ProcessesTasks(t *testing.T) {
	const n = 3

	q := NewQueue(10)
	gw := &fakeGateway{}
	w := NewWorker(newTestLogger(), q, gw, nil, time.Second)

	for i := 0; i < n; i++ {
		q.TryEnqueue(model.StaleTrip{
			TripID:   uuid.New(),
			DriverID: uuid.New(),
		})
	}

	q.Close()
	w.Run(context.Background())

	if gw.callCount() != n {
		t.Errorf("gateway calls = %d, want %d", gw.callCount(), n)
	}
}

func TestWorker_ErrorDoesNotStop(t *testing.T) {
	q := NewQueue(10)
	gw := &fakeGateway{err: errors.New("push down")}
	w := NewWorker(newTestLogger(), q, gw, nil, time.Second)

	q.TryEnqueue(model.StaleTrip{
		TripID:   uuid.New(),
		DriverID: uuid.New(),
	})

	q.TryEnqueue(model.StaleTrip{
		TripID:   uuid.New(),
		DriverID: uuid.New(),
	})

	q.Close()
	w.Run(context.Background())

	if gw.callCount() != 2 {
		t.Errorf("gateway calls = %d, want 2", gw.callCount())
	}
}

func TestWorker_CancelSkipsPush(t *testing.T) {
	q := NewQueue(10)
	gw := &fakeGateway{}
	w := NewWorker(newTestLogger(), q, gw, nil, time.Second)

	id := uuid.New()

	q.TryEnqueue(model.StaleTrip{
		TripID:   id,
		DriverID: uuid.New(),
	})

	q.Cancel(id)
	q.Close()

	w.Run(context.Background())

	if gw.callCount() != 0 {
		t.Errorf("gateway calls = %d, want 0", gw.callCount())
	}
}

type countingGateway struct {
	inner     *fakeGateway
	active    atomic.Int32
	maxActive atomic.Int32
	entered   chan struct{}
	release   chan struct{}
}

func (c *countingGateway) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	cur := c.active.Add(1)
	defer c.active.Add(-1)

	for {
		old := c.maxActive.Load()

		if cur <= old || c.maxActive.CompareAndSwap(old, cur) {
			break
		}
	}

	select {
	case c.entered <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}

	select {
	case <-c.release:
	case <-ctx.Done():
		return ctx.Err()
	}

	return c.inner.RequestPosition(ctx, driverID, tripID)
}

type recordingWorkersGauge struct {
	metric.Int64Gauge
	mu     sync.Mutex
	values []int64
}

func (g *recordingWorkersGauge) Record(_ context.Context, value int64, _ ...metric.RecordOption) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.values = append(g.values, value)
}

func TestWorker_PoolProcessesN(t *testing.T) {
	const (
		n       = 20
		workers = 4
	)

	q := NewQueue(n)
	gw := &fakeGateway{}

	counting := &countingGateway{
		inner:   gw,
		entered: make(chan struct{}, n),
		release: make(chan struct{}),
	}

	metrics := telemetry.NewNoopBusinessMetrics()
	gauge := &recordingWorkersGauge{Int64Gauge: metrics.WorkersActive}
	metrics.WorkersActive = gauge

	w := NewWorker(
		newTestLogger(),
		q,
		counting,
		metrics,
		10*time.Second,
	)

	for i := 0; i < n; i++ {
		q.TryEnqueue(model.StaleTrip{
			TripID:   uuid.New(),
			DriverID: uuid.New(),
		})
	}

	q.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	wgDone := Start(ctx, workers, w)

	defer func() {
		cancel()
		wgDone()
	}()

	for i := 0; i < workers; i++ {
		select {
		case <-counting.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("worker did not start processing")
		}
	}

	close(counting.release)
	wgDone()

	if gw.callCount() != n {
		t.Errorf("gateway calls = %d, want %d", gw.callCount(), n)
	}

	if got := counting.maxActive.Load(); got != workers {
		t.Errorf("max active = %d, want %d", got, workers)
	}

	if len(gauge.values) != 2*n {
		t.Fatalf("gauge updates = %d, want %d", len(gauge.values), 2*n)
	}

	var previous int64
	for _, value := range gauge.values {
		if value < 0 || value > workers {
			t.Fatalf("active workers outside pool bounds: %d", value)
		}
		if delta := value - previous; delta != 1 && delta != -1 {
			t.Fatalf("out-of-order gauge update: %d -> %d", previous, value)
		}
		previous = value
	}
	if previous != 0 {
		t.Errorf("final active workers gauge = %d, want 0", previous)
	}
	if got := w.active.Load(); got != 0 {
		t.Errorf("active workers = %d, want 0", got)
	}
}

func TestWorker_StopsOnContextCancellation(t *testing.T) {
	q := NewQueue(10)
	gw := &fakeGateway{}
	w := NewWorker(newTestLogger(), q, gw, nil, time.Second)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})

	go func() {
		defer close(done)
		w.Run(ctx)
	}()

	cancel()
	waitDone(t, done)
}

type panicOnceGateway struct {
	inner    *fakeGateway
	panicked bool
}

func (g *panicOnceGateway) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	if !g.panicked {
		g.panicked = true
		panic("simulated push panic")
	}

	return g.inner.RequestPosition(ctx, driverID, tripID)
}

func TestWorker_PanicDoesNotStop(t *testing.T) {
	q := NewQueue(10)
	gw := &fakeGateway{called: make(chan struct{}, 2)}
	w := NewWorker(newTestLogger(), q, &panicOnceGateway{inner: gw}, nil, time.Second)

	first := model.StaleTrip{TripID: uuid.New(), DriverID: uuid.New()}
	second := model.StaleTrip{TripID: uuid.New(), DriverID: uuid.New()}

	if got := q.TryEnqueue(first); got != resultQueued {
		t.Fatalf("first enqueue = %q, want queued", got)
	}
	if got := q.TryEnqueue(second); got != resultQueued {
		t.Fatalf("second enqueue = %q, want queued", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	go func() {
		defer close(done)
		w.Run(ctx)
	}()

	defer func() {
		cancel()
		waitDone(t, done)
	}()

	select {
	case <-gw.called:
	case <-time.After(5 * time.Second):
		t.Fatal("worker stopped after panic")
	}

	if got := q.TryEnqueue(first); got != resultQueued {
		t.Fatalf("reenqueue = %q, want queued", got)
	}

	q.Close()
	waitDone(t, done)

	if gw.callCount() != 2 {
		t.Fatalf("gateway calls = %d, want 2", gw.callCount())
	}
	if gw.calls[0] != second.TripID {
		t.Error("second task was not processed after panic")
	}
	if gw.calls[1] != first.TripID {
		t.Error("first task was not processed after reenqueue")
	}
	if got := w.active.Load(); got != 0 {
		t.Errorf("active workers = %d, want 0", got)
	}
}

func TestWorker_CancelDuringPushDoesNotAllowDuplicate(t *testing.T) {
	q := NewQueue(10)
	gw := &fakeGateway{}
	counting := &countingGateway{
		inner:   gw,
		entered: make(chan struct{}, 2),
		release: make(chan struct{}),
	}
	w := NewWorker(newTestLogger(), q, counting, nil, 10*time.Second)
	first := model.StaleTrip{TripID: uuid.New(), DriverID: uuid.New()}
	second := model.StaleTrip{TripID: uuid.New(), DriverID: uuid.New()}

	if got := q.TryEnqueue(first); got != resultQueued {
		t.Fatalf("first enqueue = %q, want queued", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	wait := Start(ctx, 2, w)
	defer func() {
		cancel()
		wait()
	}()

	select {
	case <-counting.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first worker did not start push")
	}

	if q.Cancel(first.TripID) {
		t.Fatal("must not cancel an ongoing push")
	}
	if got := q.TryEnqueue(first); got != enqueueDuplicate {
		t.Fatalf("enqueue during push = %q, want duplicate", got)
	}
	if got := q.TryEnqueue(second); got != resultQueued {
		t.Fatalf("second enqueue = %q, want queued", got)
	}

	select {
	case <-counting.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("second worker did not start push")
	}

	q.Close()
	close(counting.release)
	wait()

	if gw.callCount() != 2 {
		t.Fatalf("gateway calls = %d, want 2", gw.callCount())
	}
	seen := make(map[uuid.UUID]int, 2)
	for _, id := range gw.calls {
		seen[id]++
	}
	if seen[first.TripID] != 1 || seen[second.TripID] != 1 {
		t.Fatalf("expected one push per trip, got %v", seen)
	}
}
