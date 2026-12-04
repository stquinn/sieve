package services

import (
	"strconv"

	"sieve/sieve/domain"
	"sieve/store"
)

// ContainerEvents hears every write to a stored container (a document, a chat,
// a notebook), from the service that is that container's one writer, after the
// write has reached disk. A write that changes nothing is told nothing. The
// workspace broadcast implements it; it is registered on DocumentService,
// ChatService, NotebookService and Containers at the composition root.
type ContainerEvents interface {
	// ContainerSaved is the content of container uuid, of kind, written at
	// version: 0 for a container that keeps no version. A write of the .meta
	// alone is never a save.
	ContainerSaved(uuid, kind string, version int)
	// ContainerUpdated is what container uuid is having changed: its .meta was
	// written, or it was filed or moved. created is true on the write that made
	// it. It is told the uuid alone and reads what the container now is from
	// the store.
	ContainerUpdated(uuid string, created bool)
	// ContainerDeleted is container uuid, of kind, gone.
	ContainerDeleted(uuid, kind string)
}

// silentEvents is the ContainerEvents a service tells until one is registered,
// and after nil is: it hears nothing.
type silentEvents struct{}

func (silentEvents) ContainerSaved(string, string, int) {}
func (silentEvents) ContainerUpdated(string, bool)      {}
func (silentEvents) ContainerDeleted(string, string)    {}

// storedContainer reads what an event says of a stored container off its
// storable, without parsing its body.
type storedContainer struct{}

// kind is the kind of the container ms is: a document's DocumentKind by the
// category it is in, domain.ChatKind, or a block storable's .meta kind; "" for
// a storable that is no container.
func (storedContainer) kind(ms store.MetaStorable) string {
	switch ms.Type() {
	case store.TypeDocument:
		switch ms.Category().Key {
		case domain.LibraryCategory.Key:
			return string(domain.KindNote)
		case domain.WorkingCopy.Key:
			return string(domain.KindBuffer)
		}
	case store.TypeChat:
		return domain.ChatKind
	case store.TypeBlock:
		return ms.Meta()[store.MetaKeyKind]
	}
	return ""
}

// version is the version ms is stored at; 0 when its .meta holds none.
func (storedContainer) version(ms store.MetaStorable) int {
	v, _ := strconv.Atoi(ms.Meta()["version"])
	return v
}
