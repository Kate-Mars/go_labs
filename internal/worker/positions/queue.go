package positions

import (
	"context"
	"sync"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"

	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

const enqueueDropped = "dropped"

type Task struct {
	model.StaleTrip
	generation uint64
	scanSpan   trace.SpanContext
}

type Queue struct {
	mu             sync.Mutex
	items          chan Task
	inflight       map[uuid.UUID]uint64
	nextGeneration uint64
	closed         bool
}

func NewQueue(size int) *Queue {
	return &Queue{
		items:    make(chan Task, size),
		inflight: make(map[uuid.UUID]uint64, size),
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
		return "duplicate"
	}

	q.nextGeneration++

	task := Task{
		StaleTrip:  t,
		generation: q.nextGeneration,
		scanSpan:   scanSpan,
	}

	select {
	case q.items <- task:
		q.inflight[t.TripID] = task.generation
		return "queued"
	default:
		return enqueueDropped
	}
}

func (q *Queue) Cancel(tripID uuid.UUID) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	_, existed := q.inflight[tripID]
	delete(q.inflight, tripID)
	return existed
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

func (q *Queue) IsInflight(task Task) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	generation, ok := q.inflight[task.TripID]
	return ok && generation == task.generation
}

func (q *Queue) Done(task Task) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	generation, ok := q.inflight[task.TripID]
	if !ok || generation != task.generation {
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
