package services_test

import (
	"sync"
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/ink"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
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

// heardEvents records what a container's service tells its ContainerEvents, one line each, in
// order: what changed ("content", "state", "meta", "location"), with " created" on the write
// that made the container; "deleted {kind}".
type heardEvents struct {
	mu    sync.Mutex
	lines []string
}

func (h *heardEvents) add(line string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lines = append(h.lines, line)
}

func (h *heardEvents) ContainerUpdated(_ string, change domain.ContainerChange, created bool) {
	if created {
		h.add(string(change) + " created")
		return
	}
	h.add(string(change))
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

// newChat is a new chat with no exchanges, made through chats.
func newChat(t testing.TB, chats *services.ChatService) *domain.Chat {
	t.Helper()
	made, err := chats.New(domain.ChatKind)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return made.(*domain.Chat)
}

// notebooksOver is the notebook service over st and the real codec, syncing through an ink service
// never started.
func notebooksOver(t testing.TB, st *filestore.FileStore) notebook.NotebookService {
	t.Helper()
	notebooks, err := notebook.NewNotebookService(st, block.NewNotebookCodec(), ink.NewInkService(nil, nil), nil, nil,
		notebook.NewNoteStaging(t.TempDir()), nil)
	if err != nil {
		t.Fatalf("NewNotebookService: %v", err)
	}
	return notebooks
}

// newNotebook is a new notebook of no pages titled title, made through notebooks.
func newNotebook(t testing.TB, notebooks notebook.NotebookService, title string) *domain.Notebook {
	t.Helper()
	nb, err := notebooks.Create(func(string) map[string]string { return domain.NotebookFacts{Title: title}.Meta() })
	if err != nil {
		t.Fatalf("Create notebook: %v", err)
	}
	return nb
}
