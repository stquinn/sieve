package services

import (
	"errors"

	"sieve/sieve/domain"
	"sieve/store"
)

// ContainerService is the service that owns the containers of a kind, and the
// one writer of them: DocumentService for buffers and notes, ChatService for
// chats and notebook.NotebookService for notebooks. Each applies its kind's
// rules to every verb and refuses what they refuse, and tells its
// ContainerEvents of each write it makes.
type ContainerService interface {
	// New makes a new, empty container of kind and returns it as stored. A kind
	// the service does not make on request is ErrNotMadeHere.
	New(kind domain.ContainerKind) (domain.Container, error)
	// Rename gives container uuid name by hand and returns it as stored after
	// the write. What a blank name means is the service's to say.
	Rename(uuid, name string) (domain.Container, error)
	// Delete removes container uuid with everything kept beside it.
	Delete(uuid string) error
	// OpenStored reads ms, a storable of the store type the service owns, as
	// its container. A body that will not parse is an error, never a nil
	// container.
	OpenStored(ms store.MetaStorable) (domain.Container, error)
}

var (
	_ ContainerService = (*DocumentService)(nil)
	_ ContainerService = (*ChatService)(nil)
)

// ErrNotMadeHere is a container kind its service does not make on request
// (ContainerService.New).
var ErrNotMadeHere = errors.New("this kind of container is not made here")
