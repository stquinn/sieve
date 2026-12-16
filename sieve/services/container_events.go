package services

import (
	"sieve/sieve/domain"
	"sieve/store"
)

// ContainerWritten is a stored container (a document, a chat, a notebook)
// written, as the service that owns it tells Go once the write has reached
// disk, and as it tells what the store read off the disk behind the app's back
// (ContainerEvents.StoreChanged). Container is the container as it stands after
// the write, so a hearer reads nothing back. Only Go hears it: what the page is
// told of a container is the editor's to say (domain.ContainerUpdated).
//
// A hearer is called on the writing goroutine, inside the write: it returns
// promptly and writes nothing to the container it is told of.
type ContainerWritten struct {
	Container domain.Container
	// Change is what the write changed.
	Change domain.ContainerChange
	// Created is true on the write that made the container.
	Created bool
}

func (ContainerWritten) EventName() domain.EventName { return "" }

// ContainerRemoved is a stored container gone: its uuid and the kind it was.
// Only Go hears it, as ContainerWritten is heard.
type ContainerRemoved struct {
	UUID string
	Kind domain.ContainerKind
}

func (ContainerRemoved) EventName() domain.EventName { return "" }

// ContainerEvents is how one container service tells Go what happens to its
// containers once it has happened: a ContainerWritten for each write, and a
// ContainerRemoved for each delete. A write that changes nothing is told
// nothing.
//
// Its zero value, and one over a nil publisher, publishes nothing.
type ContainerEvents struct {
	events domain.EventPublisher
}

// NewContainerEvents publishes to events.
func NewContainerEvents(events domain.EventPublisher) ContainerEvents {
	return ContainerEvents{events: events}
}

// Created is c made.
func (e ContainerEvents) Created(c domain.Container) { e.written(c, domain.ChangeMeta, true) }

// ContentWritten is c's content written to the store.
func (e ContainerEvents) ContentWritten(c domain.Container) {
	e.written(c, domain.ChangeContent, false)
}

// MetaChanged is c's .meta alone written: it was renamed, or what it is about
// or its facts changed.
func (e ContainerEvents) MetaChanged(c domain.Container) { e.written(c, domain.ChangeMeta, false) }

// Moved is c filed or moved.
func (e ContainerEvents) Moved(c domain.Container) { e.written(c, domain.ChangeLocation, false) }

// Deleted is container uuid, of kind, gone.
func (e ContainerEvents) Deleted(uuid string, kind domain.ContainerKind) {
	if e.events != nil {
		e.events.Publish(ContainerRemoved{UUID: uuid, Kind: kind})
	}
}

// written publishes c as it is now, change being what the write changed and
// created whether it is the write that made c.
func (e ContainerEvents) written(c domain.Container, change domain.ContainerChange, created bool) {
	if e.events != nil {
		e.events.Publish(ContainerWritten{Container: c, Change: change, Created: created})
	}
}

// StoreChanged tells what change, read off the disk by the store, is to the
// container it names: its content written is ContentWritten; its .meta
// written, or its directory moved, MetaChanged; a container the store did not
// hold Created; one gone Deleted, by the kind change.Was is. c is the container
// as the store holds it now, nil for one gone. Any other change is told
// nothing.
func (e ContainerEvents) StoreChanged(change store.Change, c domain.Container) {
	switch change.Part {
	case store.ChangedContent:
		e.ContentWritten(c)
	case store.ChangedMeta:
		e.MetaChanged(c)
	case store.ChangedCreated:
		e.Created(c)
	case store.ChangedRemoved:
		if change.Was != nil {
			if kind := (domain.StoredContainer{Storable: change.Was}).Kind(); kind != "" {
				e.Deleted(change.UUID, kind)
			}
		}
	}
}
