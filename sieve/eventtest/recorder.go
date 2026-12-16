// Package eventtest is what the suites share to hear what a service publishes.
package eventtest

import (
	"slices"
	"sync"

	"sieve/sieve/domain"
)

// Recorder is a domain.EventPublisher, and a domain.EventSubscriber, that keeps
// every event published to it or heard, in order. Its zero value keeps none yet.
// It is safe for concurrent use.
type Recorder struct {
	mu     sync.Mutex
	events []domain.Event
}

var (
	_ domain.EventPublisher  = (*Recorder)(nil)
	_ domain.EventSubscriber = (*Recorder)(nil)
)

func (r *Recorder) Publish(e domain.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

// Hear keeps e, as Publish does.
func (r *Recorder) Hear(e domain.Event) { r.Publish(e) }

// All is every event kept, in the order published.
func (r *Recorder) All() []domain.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

// Take is every event kept, in the order published, and keeps none afterwards.
func (r *Recorder) Take() []domain.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	taken := r.events
	r.events = nil
	return taken
}

// Of is the events of type E a Recorder keeps.
type Of[E domain.Event] struct {
	*Recorder
}

// All is every event of type E kept, in the order published.
func (o Of[E]) All() []E {
	var typed []E
	for _, e := range o.Recorder.All() {
		if e, ok := e.(E); ok {
			typed = append(typed, e)
		}
	}
	return typed
}

// Take is every event of type E kept, in the order published, and keeps none of
// them afterwards; events of any other type are kept as they were.
func (o Of[E]) Take() []E {
	o.mu.Lock()
	defer o.mu.Unlock()
	var typed []E
	kept := o.events[:0:0]
	for _, e := range o.events {
		if e, ok := e.(E); ok {
			typed = append(typed, e)
			continue
		}
		kept = append(kept, e)
	}
	o.events = kept
	return typed
}
