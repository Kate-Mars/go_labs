package positions

import (
	"context"
	"sync"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"

	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

const (
	enqueueDropped   = "dropped"
	enqueueDuplicate = "duplicate"
)

type Task struct {
	model.StaleTrip
	generation uint64
	scanSpan   trace.SpanContext
}

type taskState struct {
	generation uint64
	processing bool
}

type Queue struct {
	mu             sync.Mutex
	items          chan Task
	inflight       map[uuid.UUID]taskState
	nextGeneration uint64
	closed         bool
}

func NewQueue(size int) *Queue {
	return &Queue{
		items:    make(chan Task, size),
		inflight: make(map[uuid.UUID]taskState, size),
	}
}

func (q *Queue) TryEnqueue(t model.StaleTrip) string {
	return q.tryEnqueue(t, trace.SpanContext{})
}

func (q *Queue) tryEnqueue(t model.StaleTrip, scanSpan trace.SpanContext) string {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.closed {
		return enqueueDropped
	}

	if _, ok := q.inflight[t.TripID]; ok {
		return enqueueDuplicate
	}

	q.nextGeneration++

	task := Task{
		StaleTrip:  t,
		generation: q.nextGeneration,
		scanSpan:   scanSpan,
	}

	select {
	case q.items <- task:
		q.inflight[t.TripID] = taskState{generation: task.generation}
		return "queued"
	default:
		return enqueueDropped
	}
}

func (q *Queue) Cancel(tripID uuid.UUID) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	state, ok := q.inflight[tripID]
	if !ok || state.processing {
		return false
	}

	delete(q.inflight, tripID)
	return true
}

func (q *Queue) Take(ctx context.Context) (Task, bool) {
	if ctx.Err() != nil {
		return Task{}, false
	}

	select {
	case t, ok := <-q.items:
		return t, ok
	case <-ctx.Done():
		return Task{}, false
	}
}

func (q *Queue) Begin(task Task) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	state, ok := q.inflight[task.TripID]
	if !ok || state.generation != task.generation || state.processing {
		return false
	}

	state.processing = true
	q.inflight[task.TripID] = state
	return true
}

func (q *Queue) IsInflight(task Task) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	state, ok := q.inflight[task.TripID]
	return ok && state.generation == task.generation
}

func (q *Queue) Done(task Task) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	state, ok := q.inflight[task.TripID]
	if !ok || state.generation != task.generation {
		return false
	}

	delete(q.inflight, task.TripID)
	return true
}

func (q *Queue) Len() int {
	return len(q.items)
}

func (q *Queue) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.closed {
		return
	}

	q.closed = true
	close(q.items)
}
