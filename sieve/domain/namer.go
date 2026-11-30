package domain

import "context"

// ContainerNamer describes a container at once on demand.
type ContainerNamer interface {
	NameNow(ctx context.Context, uuid string) error
	Refusal(err error) string
}
