package services_test

import (
	"sync"
	"testing"

	"sieve/ident"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// missingUUID names nothing in any store.
const missingUUID = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a77"

// newTestRegistry is a registry of the kinds a chat holds: prose and ai-block.
func newTestRegistry() *block.Registry {
	r := block.NewRegistry()
	r.Register(processors.NewProseProcessor(r))
	r.Register(processors.NewAIBlockProcessor(block.BlockServices{}, r))
	return r
}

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

// heardEvents records what a container's service tells its lifecycle listeners, one line each,
// in order: "created", "content", "saved", "meta", "moved", "deleted {kind}".
type heardEvents struct {
	mu    sync.Mutex
	lines []string
}

func (h *heardEvents) add(line string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lines = append(h.lines, line)
}

func (h *heardEvents) ContainerCreated(domain.Container) { h.add("created") }
func (h *heardEvents) ContentChanged(domain.Container)   { h.add("content") }
func (h *heardEvents) Saved(domain.Container)            { h.add("saved") }
func (h *heardEvents) MetaChanged(domain.Container)      { h.add("meta") }
func (h *heardEvents) ContainerMoved(domain.Container)   { h.add("moved") }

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

// fakeNotebooks stands in for the notebook service: it opens each notebook it was given (add) as
// a notebook of no pages called by its title. Any other call panics on the nil interface.
type fakeNotebooks struct {
	notebook.NotebookService
	titles map[string]string
}

// add stores in st a storable of store.TypeNotebook, which the fake opens as a notebook called
// title, and answers its uuid.
func (f *fakeNotebooks) add(t testing.TB, st store.Store, title string) string {
	t.Helper()
	if err := st.PrepareCategory(domain.DigitalInk); err != nil {
		t.Fatal(err)
	}
	uuid := ident.New()
	if _, err := st.CreateTyped(domain.DigitalInk, uuid, store.TypeNotebook, map[string]string{"uuid": uuid}, nil); err != nil {
		t.Fatal(err)
	}
	if f.titles == nil {
		f.titles = map[string]string{}
	}
	f.titles[uuid] = title
	return uuid
}

func (f *fakeNotebooks) OpenStored(ms store.MetaStorable) (domain.Container, error) {
	meta := domain.NotebookFacts{Title: f.titles[ms.Key()]}.Meta()
	meta["uuid"] = ms.Key()
	return domain.NewNotebook(ms, meta, nil), nil
}
