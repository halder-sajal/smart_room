// Package live fans events out to connected browsers (Server-Sent Events).
// Each event is encoded once, whatever the number of subscribers. A
// subscriber that falls behind is disconnected instead of slowing everyone
// down; its EventSource reconnects and the frontend refetches.
package live

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
)

type Event struct {
	ID   uint64
	Type string
	Data []byte // JSON
}

type Sub struct {
	C    <-chan Event
	c    chan Event
	hub  *Hub
	once sync.Once
}

// Close unsubscribes. Safe to call more than once.
func (s *Sub) Close() { s.hub.remove(s) }

type Hub struct {
	mu      sync.Mutex
	subs    map[*Sub]struct{}
	max     int
	buffer  int
	seq     atomic.Uint64
	dropped atomic.Int64
}

var ErrFull = errors.New("Too many live connections")

// New allows at most max subscribers, each with a queue of buffer events.
func New(max, buffer int) *Hub {
	return &Hub{subs: map[*Sub]struct{}{}, max: max, buffer: buffer}
}

func (h *Hub) Subscribe() (*Sub, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) >= h.max {
		return nil, ErrFull
	}
	c := make(chan Event, h.buffer)
	s := &Sub{C: c, c: c, hub: h}
	h.subs[s] = struct{}{}
	return s, nil
}

func (h *Hub) remove(s *Sub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subs[s]; ok {
		delete(h.subs, s)
		s.once.Do(func() { close(s.c) })
	}
}

// Subscribers is the number of connected subscribers.
func (h *Hub) Subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// Dropped counts subscribers disconnected for falling behind.
func (h *Hub) Dropped() int64 { return h.dropped.Load() }

// Publish sends v (encoded as JSON) to every subscriber. It never blocks.
func (h *Hub) Publish(typ string, v any) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) == 0 {
		return
	}
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	ev := Event{ID: h.seq.Add(1), Type: typ, Data: data}
	for s := range h.subs {
		select {
		case s.c <- ev:
		default: // too slow: disconnect so it resyncs
			delete(h.subs, s)
			s.once.Do(func() { close(s.c) })
			h.dropped.Add(1)
		}
	}
}

// CloseAll disconnects every subscriber (on shutdown).
func (h *Hub) CloseAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		delete(h.subs, s)
		s.once.Do(func() { close(s.c) })
	}
}
