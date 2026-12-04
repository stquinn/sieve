package services

import (
	"fmt"

	"sieve/sieve/domain"
	"sieve/store"
)

// Containers answers which container a uuid names, whatever its kind: it reads
// the storable once and opens it through the service that owns its type. It
// holds no state and writes nothing; each container is written by its own
// service.
type Containers struct {
	store     store.Store
	documents *DocumentService
	chats     *ChatService
	notebooks *NotebookService
}

// NewContainers builds the answer over st and the services that own each kind
// of container st holds.
func NewContainers(st store.Store, documents *DocumentService, chats *ChatService, notebooks *NotebookService) *Containers {
	return &Containers{store: st, documents: documents, chats: chats, notebooks: notebooks}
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
	case c.notebooks.owns(ms):
		nb, err := c.notebooks.open(ms)
		if err != nil {
			return nil, err
		}
		return nb, nil
	}
	return nil, fmt.Errorf("%w: %s is a %s %s", domain.ErrNotContainer, uuid, ms.Type(), ms.Meta()[store.MetaKeyKind])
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
