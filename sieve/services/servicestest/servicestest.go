// Package servicestest is what the suites share to read what the container services publish.
package servicestest

import (
	"sieve/sieve/domain"
	"sieve/sieve/services"
)

// Events are events a container service published, in order.
type Events []domain.Event

// Lines is each container write or removal and each domain.Invalidation among the events, one line
// each, in order: "created", "content", "meta", "moved", "deleted {kind}", "stale {topic}". Any
// other event is left out.
func (events Events) Lines() []string {
	var lines []string
	for _, e := range events {
		switch e := e.(type) {
		case services.ContainerWritten:
			line := map[domain.ContainerChange]string{
				domain.ChangeContent: "content", domain.ChangeMeta: "meta", domain.ChangeLocation: "moved",
			}[e.Change]
			if e.Created {
				line = "created"
			}
			lines = append(lines, line)
		case services.ContainerRemoved:
			lines = append(lines, "deleted "+string(e.Kind))
		case domain.Invalidation:
			lines = append(lines, "stale "+string(e.Topic))
		}
	}
	return lines
}
