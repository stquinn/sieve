package services_test

import (
	"sync"
	"testing"

	"sieve/sieve/domain"
	"sieve/store/filestore"
)

// missingUUID names nothing in any store.
const missingUUID = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a77"

// newTestStore is a store over a fresh temporary directory.
func newTestStore(t *testing.T) *filestore.FileStore {
	t.Helper()
	st, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	return st
}

// reopenedStore is a fresh store at st's root, resolving everything from disk.
func reopenedStore(t *testing.T, st *filestore.FileStore) *filestore.FileStore {
	t.Helper()
	fresh, err := filestore.NewFileStore(st.Root(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	return fresh
}

// refreshes records every uuid the change listener is told of.
type refreshes struct{ uuids []string }

func (r *refreshes) Refresh(uuid string) error {
	r.uuids = append(r.uuids, uuid)
	return nil
}

// heardEvents records what a container's service tells its ContainerEvents, one line each, in
// order: "saved {kind}", "updated" or "updated created", "deleted {kind}"; and the version of
// every save.
type heardEvents struct {
	mu       sync.Mutex
	lines    []string
	versions []int
}

func (h *heardEvents) add(line string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lines = append(h.lines, line)
}

func (h *heardEvents) ContainerSaved(_ string, kind domain.ContainerKind, version int) {
	h.mu.Lock()
	h.versions = append(h.versions, version)
	h.mu.Unlock()
	h.add("saved " + string(kind))
}

func (h *heardEvents) ContainerUpdated(_ string, created bool) {
	if created {
		h.add("updated created")
		return
	}
	h.add("updated")
}

func (h *heardEvents) ContainerDeleted(_ string, kind domain.ContainerKind) {
	h.add("deleted " + string(kind))
}

// take is every line heard since it was last asked.
func (h *heardEvents) take() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.lines
	h.lines = nil
	return out
}
