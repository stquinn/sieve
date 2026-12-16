package services

import (
	"fmt"

	"sieve/sieve/domain"
	"sieve/store"
)

// Containers answers which container a uuid names, whatever its kind: it reads
// the storable once and opens it through the ContainerService that owns its
// store type (ContainerService.OpenStored). It
// writes nothing, and knows nothing of whether a container is open. A change
// the store reads off the disk it hands to the service that owns the container
// (Changed).
type Containers struct {
	store  store.Store
	owners map[string]ContainerService
}

// NewContainers builds the answer over st and owners, the service that owns
// each kind of container st holds keyed by its store type (store.TypeDocument,
// store.TypeChat, store.TypeNotebook). A storable of a type owners does not
// name is no container.
func NewContainers(st store.Store, owners map[string]ContainerService) *Containers {
	return &Containers{store: st, owners: owners}
}

// Changed hands each of changes, read off the disk by the store, to the service
// that owns the container it names (ContainerService.StoreChanged), with that
// container as the store holds it now; one gone is handed over by the type it
// was. A change to a folder or to a container's assets, one naming no container,
// and one whose container does not open are handed to nobody.
func (c *Containers) Changed(changes []store.Change) {
	for _, change := range changes {
		switch change.Part {
		case store.ChangedContent, store.ChangedMeta, store.ChangedCreated:
			ms, err := c.stored(change.UUID)
			if err != nil {
				continue
			}
			owner, ok := c.owners[ms.Type()]
			if !ok {
				continue
			}
			container, err := owner.OpenStored(ms)
			if err != nil {
				continue
			}
			owner.StoreChanged(change, container)
		case store.ChangedRemoved:
			if change.Was == nil {
				continue
			}
			if owner, ok := c.owners[change.Was.Type()]; ok {
				owner.StoreChanged(change, nil)
			}
		}
	}
}

// stored is the storable uuid names, when it is one with a .meta.
func (c *Containers) stored(uuid string) (store.MetaStorable, error) {
	storable, err := c.store.LoadByUUID(uuid)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", domain.ErrNotContainer, uuid, err)
	}
	ms, ok := storable.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("%w: %s", domain.ErrNotContainer, uuid)
	}
	return ms, nil
}

// Load returns the container uuid names: a document (domain.Document), a chat
// or a notebook. A uuid naming none of them is domain.ErrNotContainer. A chat or
// a notebook whose body will not parse is a different error, so a broken file
// never reads as a missing one; a document's body is parsed only when its Blocks
// are asked for.
func (c *Containers) Load(uuid string) (domain.Container, error) {
	ms, err := c.stored(uuid)
	if err != nil {
		return nil, err
	}
	owner, ok := c.owners[ms.Type()]
	if !ok {
		return nil, fmt.Errorf("%w: %s is a %s", domain.ErrNotContainer, uuid, ms.Type())
	}
	return owner.OpenStored(ms)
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
