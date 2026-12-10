// Package positionstream distributes committed positions to local subscribers.
package positionstream

import (
	"errors"
	"sync"

	"github.com/google/uuid"

	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

var (
	ErrSlowSubscriber = errors.New("position subscriber buffer is full")
	ErrClosed         = errors.New("position subscriptions are shutting down")
)

const bufferSize = 32

type Subscription struct {
	positions chan model.Position
	done      chan struct{}
	err       error // written before done is closed; read only after Done
}

func (s *Subscription) Positions() <-chan model.Position { return s.positions }
func (s *Subscription) Done() <-chan struct{}            { return s.done }
func (s *Subscription) Err() error                       { <-s.done; return s.err }

type Hub struct {
	mu     sync.Mutex
	byTrip map[uuid.UUID]map[*Subscription]struct{}
	closed bool
}

func New() *Hub { return &Hub{byTrip: make(map[uuid.UUID]map[*Subscription]struct{})} }

func (h *Hub) Subscribe(id uuid.UUID) (*Subscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, ErrClosed
	}
	s := &Subscription{positions: make(chan model.Position, bufferSize), done: make(chan struct{})}
	if h.byTrip[id] == nil {
		h.byTrip[id] = make(map[*Subscription]struct{})
	}
	h.byTrip[id][s] = struct{}{}
	return s, nil
}

func (h *Hub) Unsubscribe(id uuid.UUID, s *Subscription) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.remove(id, s, nil)
}

// remove must be called with mu held. Only done is closed; no sender can
// panic by sending to a closed positions channel.
func (h *Hub) remove(id uuid.UUID, s *Subscription, err error) {
	if _, ok := h.byTrip[id][s]; !ok {
		return
	}
	delete(h.byTrip[id], s)
	if len(h.byTrip[id]) == 0 {
		delete(h.byTrip, id)
	}
	s.err = err
	close(s.done)
}

func (h *Hub) Publish(p model.Position) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.byTrip[p.TripID] {
		select {
		case s.positions <- p:
		default:
			h.remove(p.TripID, s, ErrSlowSubscriber)
		}
	}
}

func (h *Hub) Finish(id uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.byTrip[id] {
		h.remove(id, s, nil)
	}
}

func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for id, subs := range h.byTrip {
		for s := range subs {
			h.remove(id, s, ErrClosed)
		}
	}
}
