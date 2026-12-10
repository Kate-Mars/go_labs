package positions

import (
	"context"
	"slices"
	"sort"
	"sync"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"

	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

const (
	enqueueDropped   = "dropped"
	enqueueDuplicate = "duplicate"
	enqueueQueued    = "queued"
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
	items          []Task
	capacity       int
	inflight       map[uuid.UUID]taskState
	nextGeneration uint64
	closed         bool
	changed        chan struct{}
}

func NewQueue(size int) *Queue {
	return &Queue{items: make([]Task, 0, size), capacity: size, inflight: make(map[uuid.UUID]taskState, size), changed: make(chan struct{})}
}

func (q *Queue) TryEnqueue(t model.StaleTrip) string {
	result, _ := q.tryEnqueue(t, trace.SpanContext{})
	return result
}

// tryEnqueue returns an evicted task separately: the new task is queued,
// but the evicted task must also be counted as dropped by the scanner.
func (q *Queue) tryEnqueue(t model.StaleTrip, scanSpan trace.SpanContext) (string, *Task) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return enqueueDropped, nil
	}
	if _, ok := q.inflight[t.TripID]; ok {
		return enqueueDuplicate, nil
	}
	var evicted *Task
	if len(q.items) == q.capacity {
		if len(q.items) == 0 || !t.StaleSince.Before(q.items[len(q.items)-1].StaleSince) {
			return enqueueDropped, nil
		}
		last := len(q.items) - 1
		removed := q.items[last]
		evicted = &removed
		delete(q.inflight, removed.TripID)
		q.items = slices.Delete(q.items, last, last+1)
	}
	q.nextGeneration++
	task := Task{StaleTrip: t, generation: q.nextGeneration, scanSpan: scanSpan}
	// First strictly newer item: ties retain FIFO order.
	index := sort.Search(len(q.items), func(i int) bool { return q.items[i].StaleSince.After(task.StaleSince) })
	q.items = slices.Insert(q.items, index, task)
	q.inflight[t.TripID] = taskState{generation: task.generation}
	q.notifyLocked()
	return enqueueQueued, evicted
}

func (q *Queue) notifyLocked() {
	close(q.changed)
	q.changed = make(chan struct{})
}

func (q *Queue) Cancel(tripID uuid.UUID) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	state, ok := q.inflight[tripID]
	if !ok || state.processing {
		return false
	}
	for i, task := range q.items {
		if task.TripID == tripID {
			q.items = slices.Delete(q.items, i, i+1)
			break
		}
	}
	delete(q.inflight, tripID)
	return true
}

func (q *Queue) Take(ctx context.Context) (Task, bool) {
	for {
		q.mu.Lock()
		if ctx.Err() != nil {
			q.mu.Unlock()
			return Task{}, false
		}
		if len(q.items) > 0 {
			task := q.items[0]
			q.items = slices.Delete(q.items, 0, 1)
			q.mu.Unlock()
			return task, true
		}
		if q.closed {
			q.mu.Unlock()
			return Task{}, false
		}
		changed := q.changed
		q.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return Task{}, false
		}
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
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

func (q *Queue) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.closed = true
	q.notifyLocked()
}
