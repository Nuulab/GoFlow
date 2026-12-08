package factory

import (
	"sync"
	"sync/atomic"
)

// EventFilter selects events for a subscriber; empty fields match anything.
type EventFilter struct {
	ProjectID   string
	WorkOrderID string
	MissionID   string
}

func (f EventFilter) match(e Event) bool {
	if f.ProjectID != "" && e.ProjectID != f.ProjectID {
		return false
	}
	if f.WorkOrderID != "" && e.WorkOrderID != f.WorkOrderID {
		return false
	}
	if f.MissionID != "" && e.MissionID != f.MissionID {
		return false
	}
	return true
}

// Bus is an in-process event bus. Publishing never blocks: a subscriber that
// falls behind its buffer loses events (and can re-read state over REST).
type Bus struct {
	mu   sync.RWMutex
	subs map[*subscription]struct{}
	seq  atomic.Uint64
}

type subscription struct {
	ch     chan Event
	filter EventFilter
	once   sync.Once
}

// NewBus returns an empty bus.
func NewBus() *Bus { return &Bus{subs: map[*subscription]struct{}{}} }

// Publish delivers e (with the next sequence number) to every matching subscriber.
func (b *Bus) Publish(e Event) {
	e.Seq = b.seq.Add(1)
	b.mu.RLock()
	defer b.mu.RUnlock()
	for s := range b.subs {
		if !s.filter.match(e) {
			continue
		}
		select {
		case s.ch <- e:
		default: // slow subscriber: drop
		}
	}
}

// Subscribe returns a channel of matching events and a cancel function that
// unsubscribes and closes the channel. buffer <= 0 uses 256.
func (b *Bus) Subscribe(filter EventFilter, buffer int) (<-chan Event, func()) {
	if buffer <= 0 {
		buffer = 256
	}
	s := &subscription{ch: make(chan Event, buffer), filter: filter}
	b.mu.Lock()
	b.subs[s] = struct{}{}
	b.mu.Unlock()
	return s.ch, func() {
		s.once.Do(func() {
			b.mu.Lock()
			delete(b.subs, s)
			b.mu.Unlock()
			close(s.ch)
		})
	}
}

// closeAll unsubscribes everyone.
func (b *Bus) closeAll() {
	b.mu.Lock()
	subs := b.subs
	b.subs = map[*subscription]struct{}{}
	b.mu.Unlock()
	for s := range subs {
		s.once.Do(func() { close(s.ch) })
	}
}
