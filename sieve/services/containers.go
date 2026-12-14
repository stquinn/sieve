package services

import (
	"fmt"

	"sieve/sieve/domain"
	"sieve/store"
)

// Containers answers which container a uuid names, whatever its kind: it reads
// the storable once and opens it through the service that owns its type. What
// every kind is asked alike, to be renamed or deleted, it asks of that service;
// it writes nothing itself, and each write is told by the service that makes
// it. It knows nothing of whether a container is open. It tells its
// ContainerEvents what a write made behind the app's back is (Changed).
type Containers struct {
	store     store.Store
	documents *DocumentService
	chats     *ChatService
	notebooks *NotebookService
	events    ContainerEvents
}

// NewContainers builds the answer over st and the services that own each kind
// of container st holds.
func NewContainers(st store.Store, documents *DocumentService, chats *ChatService, notebooks *NotebookService) *Containers {
	return &Containers{store: st, documents: documents, chats: chats, notebooks: notebooks, events: silentEvents{}}
}

// SetEvents registers who hears what Changed reads; nil hears nothing. It must
// be called before the service is shared: the field is read without a lock.
func (c *Containers) SetEvents(events ContainerEvents) {
	if events == nil {
		events = silentEvents{}
	}
	c.events = events
}

// Changed tells the events what each of changes, read off the disk by the
// store, is to the container it names: content written is its saved state
// changed; .meta written, or the container moved, is its .meta changed; a
// container the store did not hold is its .meta changed, created; one gone is
// deleted. A change to a folder or to a container's assets, or naming no
// container, is not a container's write and is told nothing.
func (c *Containers) Changed(changes []store.Change) {
	for _, change := range changes {
		switch change.Part {
		case store.ChangedContent, store.ChangedMeta, store.ChangedCreated:
			if _, kind := c.stored(change.UUID); kind != "" {
				what := domain.ChangeMeta
				if change.Part == store.ChangedContent {
					what = domain.ChangeState
				}
				c.events.ContainerUpdated(change.UUID, what, change.Part == store.ChangedCreated)
			}
		case store.ChangedRemoved:
			if change.Was != nil {
				if kind := (storedContainer{}).kind(change.Was); kind != "" {
					c.events.ContainerDeleted(change.UUID, kind)
				}
			}
		}
	}
}

// stored is the storable uuid names and its kind; "" when it names no container.
func (c *Containers) stored(uuid string) (store.MetaStorable, domain.ContainerKind) {
	storable, err := c.store.LoadByUUID(uuid)
	if err != nil {
		return nil, ""
	}
	ms, ok := storable.(store.MetaStorable)
	if !ok {
		return nil, ""
	}
	return ms, storedContainer{}.kind(ms)
}

// Load returns the container uuid names: a document (domain.Document), a chat
// or a notebook. A uuid naming none of them is domain.ErrNotContainer. A chat or
// a notebook whose body will not parse is a different error, so a broken file
// never reads as a missing one; a document's body is parsed only when its Blocks
// are asked for.
func (c *Containers) Load(uuid string) (domain.Container, error) {
	storable, err := c.store.LoadByUUID(uuid)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", domain.ErrNotContainer, uuid, err)
	}
	ms, ok := storable.(store.MetaStorable)
	switch {
	case !ok:
		return nil, fmt.Errorf("%w: %s", domain.ErrNotContainer, uuid)
	case ms.Type() == store.TypeDocument:
		return c.documents.open(ms)
	case ms.Type() == store.TypeChat:
		chat, err := c.chats.open(ms)
		if err != nil {
			return nil, err
		}
		return chat, nil
	case ms.Type() == store.TypeNotebook:
		nb, err := c.notebooks.open(ms)
		if err != nil {
			return nil, err
		}
		return nb, nil
	}
	return nil, fmt.Errorf("%w: %s is a %s", domain.ErrNotContainer, uuid, ms.Type())
}

// Rename gives the container uuid names name, by hand, through the service that
// owns its kind, which says what a blank name means for that kind and tells the
// write, and returns the container as stored after it. A uuid naming no
// container is domain.ErrNotContainer.
func (c *Containers) Rename(uuid, name string) (domain.Container, error) {
	var renamed domain.Container
	var err error
	switch _, kind := c.stored(uuid); {
	case kind.IsDocument():
		renamed, err = c.documents.Rename(uuid, name)
	case kind == domain.ChatKind:
		renamed, err = c.chats.Rename(uuid, name)
	case kind == domain.NotebookKind:
		renamed, err = c.notebooks.Rename(uuid, name)
	default:
		return nil, fmt.Errorf("%w: %s", domain.ErrNotContainer, uuid)
	}
	if err != nil {
		return nil, err
	}
	return renamed, nil
}

// Delete removes the container uuid names, with everything kept beside it,
// through the service that owns its kind, which tells the deletion. A uuid
// naming no container is domain.ErrNotContainer.
func (c *Containers) Delete(uuid string) error {
	switch _, kind := c.stored(uuid); {
	case kind.IsDocument():
		return c.documents.Delete(uuid)
	case kind == domain.ChatKind:
		return c.chats.Delete(uuid)
	case kind == domain.NotebookKind:
		return c.notebooks.Delete(uuid)
	}
	return fmt.Errorf("%w: %s", domain.ErrNotContainer, uuid)
}

// RefreshTabs is tabs, each tab that shows a stored container
// (domain.Tab.ShowsContainer) following it as the store holds it now
// (domain.Tab.Follow). Any other tab is not looked up, and a tab whose container
// does not load keeps what it had. tabs is not mutated: a refreshed copy is
// returned.
func (c *Containers) RefreshTabs(tabs []domain.Tab) []domain.Tab {
	out := append([]domain.Tab(nil), tabs...)
	for i := range out {
		if !out[i].ShowsContainer() {
			continue
		}
		if container, err := c.Load(out[i].ID); err == nil {
			out[i].Follow(container)
		}
	}
	return out
}
