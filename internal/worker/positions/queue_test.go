package positions

import (
	"context"
	"testing"

	"github.com/google/uuid"

	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

const resultQueued = "queued"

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
	if got := q.TryEnqueue(model.StaleTrip{TripID: uuid.New()}); got != "dropped" {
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

	if !q.Cancel(id) {
		t.Fatal("expected successful cancellation")
	}

	if got := q.TryEnqueue(trip); got != resultQueued {
		t.Fatalf("second enqueue = %q, want queued", got)
	}

	oldTask, ok := q.Take(context.Background())
	if !ok {
		t.Fatal("expected old task")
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
