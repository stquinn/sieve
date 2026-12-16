package services

import (
	"slices"
	"testing"

	"sieve/sieve/domain"
	"sieve/sieve/eventtest"
)

// goOnly is an event only Go hears.
type goOnly struct{}

func (goOnly) EventName() domain.EventName { return "" }

// pageEvent is an event the page hears that no typed subscriber here takes.
type pageEvent struct{}

func (pageEvent) EventName() domain.EventName { return "test:page" }

// orderedPage is a page that writes "page {event}" into the lines it shares with the subscribers.
type orderedPage struct{ lines *[]string }

func (p orderedPage) Publish(e domain.Event) {
	*p.lines = append(*p.lines, "page "+string(e.EventName()))
}

// Each event published is heard by every subscriber in the order they subscribed, a subscriber
// made with domain.Hears hearing only its type, and only then sent to the page; an event only Go
// hears is never sent to the page, and a bus with no page sends nothing.
func TestEventBus_SubscribersHearEachEventInOrderBeforeThePage(t *testing.T) {
	stale := domain.Invalidation{Topic: domain.TopicInk}
	for _, tc := range []struct {
		name  string
		event domain.Event
		want  []string
	}{
		{"an event the page hears", stale, []string{"first", "stale ink", "page workspace:invalidate"}},
		{"an event of another type", pageEvent{}, []string{"first", "page test:page"}},
		{"an event only Go hears", goOnly{}, []string{"first"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lines []string
			bus := NewEventBus(orderedPage{&lines})
			bus.Subscribe(domain.Hears[domain.Event](func(domain.Event) { lines = append(lines, "first") }))
			bus.Subscribe(domain.Hears[domain.Invalidation](func(e domain.Invalidation) { lines = append(lines, "stale "+string(e.Topic)) }))
			bus.Subscribe(nil)
			bus.Publish(tc.event)
			if !slices.Equal(lines, tc.want) {
				t.Errorf("heard %q, want %q", lines, tc.want)
			}

			heard := &eventtest.Recorder{}
			pageless := NewEventBus(nil)
			pageless.Subscribe(heard)
			pageless.Publish(tc.event)
			if got := heard.All(); len(got) != 1 || got[0] != tc.event {
				t.Errorf("a bus with no page: its subscriber heard %v", got)
			}
		})
	}
}
