package services

import (
	"sync"

	"sieve/sieve/domain"
)

// eventBus is the domain.EventBus of one open library: it hands each event to
// its subscribers and then to the page.
type eventBus struct {
	// page is told every event with a name once the subscribers have heard it;
	// nil is told nothing.
	page domain.EventPublisher

	mu          sync.RWMutex
	subscribers []domain.EventSubscriber
}

// NewEventBus is an EventBus with no subscribers that sends every event with a
// name to page; a nil page is sent nothing. It is safe for concurrent use.
func NewEventBus(page domain.EventPublisher) domain.EventBus {
	return &eventBus{page: page}
}

func (b *eventBus) Subscribe(s domain.EventSubscriber) {
	if s == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subscribers = append(b.subscribers, s)
}

func (b *eventBus) Publish(e domain.Event) {
	b.mu.RLock()
	subscribers := b.subscribers
	b.mu.RUnlock()
	for _, s := range subscribers {
		s.Hear(e)
	}
	if b.page != nil && e.EventName() != "" {
		b.page.Publish(e)
	}
}
