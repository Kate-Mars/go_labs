package positions

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"

	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

const resultQueued = enqueueQueued

func TestQueue_Deduplication(t *testing.T) {
	q := NewQueue(10)
	id := uuid.New()
	task := model.StaleTrip{TripID: id}

	if got := q.TryEnqueue(task); got != resultQueued {
		t.Errorf("first enqueue = %q, want queued", got)
	}
	if got := q.TryEnqueue(task); got != enqueueDuplicate {
		t.Errorf("second enqueue = %q, want duplicate", got)
	}
}

func TestQueue_DroppedWhenFull(t *testing.T) {
	q := NewQueue(1)

	if got := q.TryEnqueue(model.StaleTrip{TripID: uuid.New()}); got != resultQueued {
		t.Fatalf("first enqueue = %q, want queued", got)
	}
	if got := q.TryEnqueue(model.StaleTrip{TripID: uuid.New()}); got != enqueueDropped {
		t.Errorf("second enqueue = %q, want dropped", got)
	}
}

func TestQueue_Cancel(t *testing.T) {
	q := NewQueue(10)
	id := uuid.New()

	if got := q.TryEnqueue(model.StaleTrip{TripID: id}); got != resultQueued {
		t.Fatalf("enqueue = %q, want queued", got)
	}

	task, ok := q.Take(context.Background())
	if !ok {
		t.Fatal("expected task")
	}

	if !q.IsInflight(task) {
		t.Fatal("expected inflight")
	}

	if !q.Cancel(id) {
		t.Error("Cancel = false, want true")
	}

	if q.IsInflight(task) {
		t.Error("still inflight after Cancel")
	}

	if q.Cancel(id) {
		t.Error("second Cancel = true, want false")
	}
}

func TestQueue_TakeRespectsContext(t *testing.T) {
	q := NewQueue(1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, ok := q.Take(ctx); ok {
		t.Error("Take with cancelled ctx returned task")
	}
}

func TestQueue_CancelAndReenqueue(t *testing.T) {
	q := NewQueue(10)
	id := uuid.New()
	trip := model.StaleTrip{TripID: id}

	if got := q.TryEnqueue(trip); got != resultQueued {
		t.Fatalf("first enqueue = %q, want queued", got)
	}

	// Take before cancellation models the race between Take and Begin.
	oldTask, ok := q.Take(context.Background())
	if !ok {
		t.Fatal("expected old task")
	}
	if !q.Cancel(id) {
		t.Fatal("expected successful cancellation")
	}
	if got := q.TryEnqueue(trip); got != resultQueued {
		t.Fatalf("second enqueue = %q", got)
	}
	if q.Begin(oldTask) {
		t.Fatal("cancelled task must not be active")
	}
	if q.Done(oldTask) {
		t.Fatal("old task must not remove new task")
	}

	newTask, ok := q.Take(context.Background())
	if !ok {
		t.Fatal("expected new task")
	}

	if !q.Begin(newTask) {
		t.Fatal("new task must remain active")
	}

	if !q.Done(newTask) {
		t.Fatal("new task must complete successfully")
	}

	if q.IsInflight(newTask) {
		t.Fatal("completed task must not remain active")
	}
}

func TestQueue_CancelDuringProcessing(t *testing.T) {
	q := NewQueue(10)
	trip := model.StaleTrip{TripID: uuid.New()}

	if got := q.TryEnqueue(trip); got != resultQueued {
		t.Fatalf("enqueue = %q, want queued", got)
	}

	task, ok := q.Take(context.Background())
	if !ok || !q.Begin(task) {
		t.Fatal("expected processing task")
	}

	if q.Begin(task) {
		t.Fatal("task must not begin twice")
	}
	if q.Cancel(trip.TripID) {
		t.Fatal("processing task must not be cancelled")
	}
	if got := q.TryEnqueue(trip); got != enqueueDuplicate {
		t.Fatalf("enqueue during processing = %q, want duplicate", got)
	}
	if !q.Done(task) {
		t.Fatal("processing task must complete")
	}
	if got := q.TryEnqueue(trip); got != resultQueued {
		t.Fatalf("enqueue after Done = %q, want queued", got)
	}
}

func TestQueue_PriorityOrder(t *testing.T) {
	q := NewQueue(3)
	oldest := model.StaleTrip{TripID: uuid.New(), StaleSince: time.Unix(1, 0)}
	middle := model.StaleTrip{TripID: uuid.New(), StaleSince: time.Unix(2, 0)}
	newest := model.StaleTrip{TripID: uuid.New(), StaleSince: time.Unix(3, 0)}
	for _, trip := range []model.StaleTrip{newest, oldest, middle} {
		if q.TryEnqueue(trip) != enqueueQueued {
			t.Fatal("enqueue failed")
		}
	}
	q.Close()
	for _, want := range []model.StaleTrip{oldest, middle, newest} {
		got, ok := q.Take(context.Background())
		if !ok || got.TripID != want.TripID {
			t.Fatalf("got %v, want %v", got.TripID, want.TripID)
		}
		if !q.Begin(got) || !q.Done(got) {
			t.Fatal("task lifecycle failed")
		}
	}
	if _, ok := q.Take(context.Background()); ok {
		t.Fatal("closed queue should be empty")
	}
}

func TestQueue_PriorityEviction(t *testing.T) {
	q := NewQueue(2)
	oldest := model.StaleTrip{TripID: uuid.New(), StaleSince: time.Unix(1, 0)}
	middle := model.StaleTrip{TripID: uuid.New(), StaleSince: time.Unix(2, 0)}
	newest := model.StaleTrip{TripID: uuid.New(), StaleSince: time.Unix(3, 0)}
	q.TryEnqueue(middle)
	q.TryEnqueue(newest)
	result, evicted := q.tryEnqueue(oldest, trace.SpanContext{})
	if result != enqueueQueued || evicted == nil || evicted.TripID != newest.TripID {
		t.Fatalf("result=%s evicted=%v", result, evicted)
	}
	if q.IsInflight(*evicted) {
		t.Fatal("evicted trip still marked inflight")
	}
	if q.TryEnqueue(newest) != enqueueDropped {
		t.Fatal("newer trip should be dropped")
	}
	if q.Len() != 2 {
		t.Fatal("capacity changed")
	}
	q.Close()
	for _, want := range []model.StaleTrip{oldest, middle} {
		got, ok := q.Take(context.Background())
		if !ok || got.TripID != want.TripID {
			t.Fatal("incorrect eviction/order")
		}
	}
}

func TestQueue_CancelRemovesWaitingTask(t *testing.T) {
	q := NewQueue(1)
	trip := model.StaleTrip{TripID: uuid.New()}
	q.TryEnqueue(trip)
	if !q.Cancel(trip.TripID) || q.Len() != 0 {
		t.Fatal("waiting task must be physically removed")
	}
	if q.TryEnqueue(trip) != enqueueQueued {
		t.Fatal("cancelled trip must be accepted again")
	}
	q.Close()
	got, ok := q.Take(context.Background())
	if !ok || got.TripID != trip.TripID || !q.Begin(got) || !q.Done(got) {
		t.Fatal("new generation not processed")
	}
	if _, ok := q.Take(context.Background()); ok {
		t.Fatal("cancelled task remained in queue")
	}
}

func TestQueue_ConcurrentConsumersDrain(t *testing.T) {
	const total = 100
	q := NewQueue(total)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	processed := make(chan uuid.UUID, total)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				task, ok := q.Take(ctx)
				if !ok {
					return
				}
				if q.Begin(task) {
					processed <- task.TripID
					q.Done(task)
				}
			}
		}()
	}
	defer wg.Wait()
	defer q.Close()
	for i := 0; i < total; i++ {
		if q.TryEnqueue(model.StaleTrip{TripID: uuid.New(), StaleSince: time.Unix(int64(total-i), 0)}) != enqueueQueued {
			t.Fatal("unexpected drop")
		}
	}
	q.Close()
	wg.Wait()
	close(processed)
	seen := make(map[uuid.UUID]struct{}, total)
	for id := range processed {
		if _, ok := seen[id]; ok {
			t.Fatal("task processed twice")
		}
		seen[id] = struct{}{}
	}
	if len(seen) != total || q.Len() != 0 {
		t.Fatalf("processed=%d queue=%d", len(seen), q.Len())
	}
}
