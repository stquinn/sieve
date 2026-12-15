package services

import (
	"strconv"

	"sieve/sieve/domain"
	"sieve/store"
)

// ContainerEvents hears every change to a stored container (a document, a chat,
// a notebook): a write, from the service that is that container's one writer,
// after it has reached disk; and a change to its save state, from the session
// that holds it open. A write that changes nothing is told nothing. The
// workspace broadcast implements it; it is registered on DocumentService,
// ChatService, notebook.NotebookService, Containers and the editor at the
// composition root.
type ContainerEvents interface {
	// ContainerUpdated is container uuid having changed, and change is what
	// changed about it. created is true on the write that made it. It is told
	// the uuid alone: what the container now is, is read from the store and
	// from the session that holds it open.
	ContainerUpdated(uuid string, change domain.ContainerChange, created bool)
	// ContainerDeleted is container uuid, of kind, gone.
	ContainerDeleted(uuid string, kind domain.ContainerKind)
}

// SilentEvents is the ContainerEvents a service tells until one is registered,
// and after nil is: it hears nothing.
type SilentEvents struct{}

func (SilentEvents) ContainerUpdated(string, domain.ContainerChange, bool) {}
func (SilentEvents) ContainerDeleted(string, domain.ContainerKind)         {}

// storedContainer reads what an event says of a stored container off its
// storable, without parsing its body.
type storedContainer struct{}

// kind is the kind of the container ms is: a document's by the category it is
// in, domain.ChatKind or domain.NotebookKind; "" for a storable that is no
// container.
func (storedContainer) kind(ms store.MetaStorable) domain.ContainerKind {
	switch ms.Type() {
	case store.TypeDocument:
		switch ms.Category().Key {
		case domain.LibraryCategory.Key:
			return domain.KindNote
		case domain.WorkingCopy.Key:
			return domain.KindBuffer
		}
	case store.TypeChat:
		return domain.ChatKind
	case store.TypeNotebook:
		return domain.NotebookKind
	}
	return ""
}

// version is the version ms is stored at; 0 when its .meta holds none.
func (storedContainer) version(ms store.MetaStorable) int {
	v, _ := strconv.Atoi(ms.Meta()["version"])
	return v
}
