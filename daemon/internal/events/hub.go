// Package events is the in-process publish/subscribe hub behind the dashboard's
// server-sent event streams.
package events

import (
	"encoding/json"
	"sync"
)

// Event is one server-sent event: a name and a JSON payload.
type Event struct {
	Name string
	Data json.RawMessage
}

// Hub fans events out to subscribers. A subscriber that falls behind is dropped rather
// than allowed to block publishers; the dashboard refetches state when it reconnects.
type Hub struct {
	mu   sync.RWMutex
	subs map[*Sub]struct{}
}

type Sub struct {
	C    chan Event
	hub  *Hub
	once sync.Once
	// Dropped is closed when the hub drops the subscriber for being too slow.
	Dropped chan struct{}
}

func NewHub() *Hub { return &Hub{subs: map[*Sub]struct{}{}} }

// Subscribe registers a subscriber with the given buffer.
func (h *Hub) Subscribe(buffer int) *Sub {
	s := &Sub{C: make(chan Event, buffer), hub: h, Dropped: make(chan struct{})}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

// Close unregisters the subscriber.
func (s *Sub) Close() {
	s.hub.mu.Lock()
	delete(s.hub.subs, s)
	s.hub.mu.Unlock()
}

// Publish marshals v and sends it to every subscriber.
func (h *Hub) Publish(name string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	ev := Event{Name: name, Data: data}
	h.mu.RLock()
	var slow []*Sub
	for s := range h.subs {
		select {
		case s.C <- ev:
		default:
			slow = append(slow, s)
		}
	}
	h.mu.RUnlock()
	for _, s := range slow {
		s.Close()
		s.once.Do(func() { close(s.Dropped) })
	}
}

// Subscribers reports how many subscribers are connected.
func (h *Hub) Subscribers() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs)
}
