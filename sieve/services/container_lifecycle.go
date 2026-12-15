package services

import (
	"strconv"
	"sync"

	"sieve/sieve/domain"
	"sieve/store"
)

// ContainerLifecycleListener hears what happens to a stored container (a
// document, a chat, a notebook), from the service that owns it, once it has
// happened: a write once it has reached disk, and what the store read off the
// disk behind the app's back (ContainerService.StoreChanged). Each call is one
// change word (domain.ContainerChange) and carries the container as it stands
// after the change, so a listener reads nothing back; a deleted container is
// its uuid and kind. A write that changes nothing is told nothing.
//
// A container's content can change without being written: ContentChanged and
// Saved are separate facts. A container the service writes on its own account
// (a notebook synced from its tablet, a file changed on disk) is ContentChanged
// and then Saved; content an open session changed first, and the service then
// writes, is Saved alone.
type ContainerLifecycleListener interface {
	// ContainerCreated is c made.
	ContainerCreated(c domain.Container)
	// ContentChanged is what c holds differing from what it held: the
	// domain.ChangeContent word.
	ContentChanged(c domain.Container)
	// Saved is c's content written to the store, at the version c carries: the
	// domain.ChangeState word.
	Saved(c domain.Container)
	// MetaChanged is c's .meta alone written: it was renamed, or what it is
	// about or its facts changed.
	MetaChanged(c domain.Container)
	// ContainerMoved is c filed or moved.
	ContainerMoved(c domain.Container)
	// ContainerDeleted is container uuid, of kind, gone.
	ContainerDeleted(uuid string, kind domain.ContainerKind)
}

// ContainerLifecycle is the lifecycle listeners of one container service, and
// is itself a ContainerLifecycleListener: each call is told to every listener
// added, in the order they were added. Its zero value has none. It is safe for
// concurrent use.
type ContainerLifecycle struct {
	mu        sync.RWMutex
	listeners []ContainerLifecycleListener
}

// Add adds l to the listeners; a nil l is not added.
func (l *ContainerLifecycle) Add(listener ContainerLifecycleListener) {
	if listener == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.listeners = append(l.listeners, listener)
}

// each tells tell to every listener, outside the lock.
func (l *ContainerLifecycle) each(tell func(ContainerLifecycleListener)) {
	l.mu.RLock()
	listeners := l.listeners
	l.mu.RUnlock()
	for _, listener := range listeners {
		tell(listener)
	}
}

func (l *ContainerLifecycle) ContainerCreated(c domain.Container) {
	l.each(func(listener ContainerLifecycleListener) { listener.ContainerCreated(c) })
}

func (l *ContainerLifecycle) ContentChanged(c domain.Container) {
	l.each(func(listener ContainerLifecycleListener) { listener.ContentChanged(c) })
}

func (l *ContainerLifecycle) Saved(c domain.Container) {
	l.each(func(listener ContainerLifecycleListener) { listener.Saved(c) })
}

func (l *ContainerLifecycle) MetaChanged(c domain.Container) {
	l.each(func(listener ContainerLifecycleListener) { listener.MetaChanged(c) })
}

func (l *ContainerLifecycle) ContainerMoved(c domain.Container) {
	l.each(func(listener ContainerLifecycleListener) { listener.ContainerMoved(c) })
}

func (l *ContainerLifecycle) ContainerDeleted(uuid string, kind domain.ContainerKind) {
	l.each(func(listener ContainerLifecycleListener) { listener.ContainerDeleted(uuid, kind) })
}

// StoreChanged tells what change, read off the disk by the store, is to the
// container it names: its content written is ContentChanged then Saved; its
// .meta written, or its directory moved, MetaChanged; a container the store did
// not hold ContainerCreated; one gone ContainerDeleted, by the kind change.Was
// is. c is the container as the store holds it now, nil for one gone. Any
// other change is told nothing.
func (l *ContainerLifecycle) StoreChanged(change store.Change, c domain.Container) {
	switch change.Part {
	case store.ChangedContent:
		l.ContentChanged(c)
		l.Saved(c)
	case store.ChangedMeta:
		l.MetaChanged(c)
	case store.ChangedCreated:
		l.ContainerCreated(c)
	case store.ChangedRemoved:
		if change.Was != nil {
			if kind := (storedContainer{}).kind(change.Was); kind != "" {
				l.ContainerDeleted(change.UUID, kind)
			}
		}
	}
}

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
