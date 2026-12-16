package domain

// EventName is the name an event is heard by on the page. The empty name is an
// event only Go hears: it is never sent to the page.
type EventName string

// Event is something that happened, as the service it happened to tells it:
// the typed payload, naming itself. Every hearer, in Go and on the page, is
// given the same value.
type Event interface {
	EventName() EventName
}

// EventPublisher is where a service tells what happened. A service that tells
// holds one and publishes each event as the last act of the method it happened
// in, so that the event tells the state the method left.
type EventPublisher interface {
	Publish(e Event)
}

// EventSubscriber hears events published to an EventBus. Hear is called with
// every event; a subscriber takes the types it hears and ignores the rest
// (Hears).
type EventSubscriber interface {
	Hear(e Event)
}

// EventBus is the EventPublisher Go code also hears through. Each event
// published is heard by every subscriber, synchronously on the publishing
// goroutine and in the order they subscribed, and only then sent to the page,
// so that what a Go subscriber does with an event is done before the page can
// ask about it.
type EventBus interface {
	EventPublisher
	// Subscribe adds s to the subscribers; a nil s is not added.
	Subscribe(s EventSubscriber)
}

// Hears is the EventSubscriber that hears the events of type E alone: each is
// handed to the function.
type Hears[E Event] func(E)

// Hear hands e to h when e is an E.
func (h Hears[E]) Hear(e Event) {
	if typed, ok := e.(E); ok {
		h(typed)
	}
}

// EventInvalidate is the event of an Invalidation.
const EventInvalidate EventName = "workspace:invalidate"

// Topic is a subject an Invalidation names stale: what the views show that no
// container's update says. A view showing it refetches when told.
type Topic string

const (
	// TopicPrompts is the prompt library changed, or the prompts panel shown or
	// hidden.
	TopicPrompts Topic = "prompts"
	// TopicSettings is the settings written.
	TopicSettings Topic = "settings"
	// TopicLibrary is the open library changed.
	TopicLibrary Topic = "library"
	// TopicFolders is a folder of the Library made, renamed or deleted.
	TopicFolders Topic = "folders"
	// TopicAssets is a file a container keeps beside it added, changed or
	// deleted.
	TopicAssets Topic = "assets"
	// TopicInk is the ink link, its session's numbers, what a tablet offers, a
	// sync's progress or the Live view changed.
	TopicInk Topic = "ink"
)

// Invalidation is Topic gone stale. It carries none of what the views show:
// they refetch it.
type Invalidation struct {
	Topic Topic `json:"topic"`
}

func (Invalidation) EventName() EventName { return EventInvalidate }
