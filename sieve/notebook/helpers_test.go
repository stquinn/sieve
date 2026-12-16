package notebook

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/eventtest"
	"sieve/sieve/ink"
	"sieve/sieve/ink/link"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// linkKey is the pairing key every test companion holds.
var linkKey = link.Key{'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j'}

const companionID = "companion-identity"

// newTestRegistry is a registry of the kinds a notebook's pages hold: ink-page, and the prose and
// diagram a transcript is made of.
func newTestRegistry() *block.Registry {
	r := block.NewRegistry()
	r.Register(processors.NewProseProcessor(r))
	r.Register(processors.NewDiagramProcessor(block.BlockServices{}))
	r.Register(NewInkPageKind(r))
	return r
}

// newTestPageKind is the ink-page kind over newTestRegistry, transcribing nothing.
func newTestPageKind() InkPageKind { return NewInkPageKind(newTestRegistry()) }

// newTestNotebooks builds the notebook service over a temporary store and newTestRegistry.
func newTestNotebooks(t testing.TB) (*notebookService, *filestore.FileStore) {
	t.Helper()
	st, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	return notebooksWired(t, st, syncWiring{}), st
}

// reopen is a service over a fresh store at st's root, resolving everything from disk.
func reopen(t testing.TB, st *filestore.FileStore) *notebookService {
	t.Helper()
	return notebooksOver(t, reopenStore(t, st))
}

// reopenStore is a fresh store at st's root, resolving everything from disk.
func reopenStore(t testing.TB, st *filestore.FileStore) *filestore.FileStore {
	t.Helper()
	fresh, err := filestore.NewFileStore(st.Root(), "testhost")
	if err != nil {
		t.Fatal(err)
	}
	return fresh
}

// notebooksOver is the notebook service over st, syncing through an ink service never started.
func notebooksOver(t testing.TB, st *filestore.FileStore) *notebookService {
	t.Helper()
	return notebooksWired(t, st, syncWiring{})
}

// syncWiring is what a test's notebook service syncs through. A nil tablets is an ink service never
// started, a nil staging a temporary directory, and a nil registry newTestRegistry; any other nil
// field is none.
type syncWiring struct {
	registry *block.Registry
	tablets  ink.InkService
	state    services.StateService
	staging  *NoteStaging
	jobs     *services.JobTracker
	events   domain.EventPublisher
}

// notebooksWired is the notebook service over st, syncing through w.
func notebooksWired(t testing.TB, st store.Store, w syncWiring) *notebookService {
	t.Helper()
	if w.tablets == nil {
		w.tablets = ink.NewInkService(nil, nil)
	}
	if w.staging == nil {
		w.staging = NewNoteStaging(t.TempDir())
	}
	if w.registry == nil {
		w.registry = newTestRegistry()
	}
	notebooks, err := NewNotebookService(st, Wiring{Format: block.NewNotebookCodec(), Registry: w.registry, Ink: w.tablets, Settings: w.state, Jobs: w.jobs,
		Staging: w.staging, Events: w.events})
	if err != nil {
		t.Fatalf("NewNotebookService: %v", err)
	}
	return notebooks.(*notebookService)
}

// createNotebook creates in notebooks a notebook of no pages whose facts are an empty log's from
// companion, with no source note, its source its log, as edit, when not nil, leaves them.
func createNotebook(t testing.TB, notebooks *notebookService, companion string, edit func(*domain.NotebookFacts)) *domain.Notebook {
	t.Helper()
	nb, err := notebooks.create(func(uuid string) map[string]string {
		facts := domain.NotebookFacts{Companion: companion, Source: domain.NewLeafAddress(uuid, StrokesKey).String()}
		if edit != nil {
			edit(&facts)
		}
		return facts.Meta()
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return nb
}

// metaOf reads a container's .meta from disk.
func metaOf(t *testing.T, st *filestore.FileStore, uuid string) map[string]interface{} {
	t.Helper()
	dir, _ := st.DocDirByUUID(uuid)
	raw, err := os.ReadFile(filepath.Join(dir, ".meta"))
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]interface{}
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	return meta
}

// dropWhiteboard rewrites container uuid's .meta without note_whiteboard, as one written before
// that key was.
func dropWhiteboard(t *testing.T, st *filestore.FileStore, uuid string) {
	t.Helper()
	meta := metaOf(t, st, uuid)
	delete(meta["extra"].(map[string]interface{}), "note_whiteboard")
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := st.DocDirByUUID(uuid)
	if err := os.WriteFile(filepath.Join(dir, ".meta"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// pageLogName is the asset a page's log is kept as.
func pageLogName(p link.ID) string { return "strokes-" + p.String() + ".jsonl" }

// pageEntry is a page of id holding attrs beside its id.
func pageEntry(id string, attrs map[string]interface{}) domain.SieveBlock {
	entry := map[string]interface{}{"id": id}
	maps.Copy(entry, attrs)
	return domain.SieveBlock{ID: id, Kind: domain.PageKind, Attrs: entry}
}

// setPages makes pages, in order, every page of notebook uuid as stored, through notebooks.
func setPages(t testing.TB, notebooks *notebookService, uuid string, pages ...domain.SieveBlock) {
	t.Helper()
	if _, err := notebooks.Update(uuid, func(nb *domain.Notebook) { nb.Rebuild(pages) }); err != nil {
		t.Fatal(err)
	}
}

// chatsOver is the chat service over st and the real codec.
func chatsOver(t testing.TB, st *filestore.FileStore) *services.ChatService {
	t.Helper()
	chats, err := services.NewChatService(st, block.NewChatCodec(newTestRegistry()), nil)
	if err != nil {
		t.Fatal(err)
	}
	return chats
}

// publishTo has s publish everything it publishes to events from now on, in place of what it was
// built with.
func (s *notebookService) publishTo(events domain.EventPublisher) {
	s.publisher, s.events, s.stream.events = events, services.NewContainerEvents(events), events
}

// newTestEngine is a job engine whose pools have two workers each, reporting to tracker, stopped
// when the test ends.
func newTestEngine(t testing.TB, tracker *services.JobTracker) *services.JobEngine {
	t.Helper()
	engine := services.NewJobEngine(nil, 2, tracker)
	t.Cleanup(engine.Stop)
	return engine
}

// heardWrites records, in order, each notebook a write updated beyond its content file as its
// service publishes it (made, its .meta changed or moved), as stored when published:
// "own name={name} title={title} seq={note_synced_seq}".
type heardWrites struct {
	notebooks *notebookService
	mu        sync.Mutex
	lines     []string
}

func (h *heardWrites) Publish(e domain.Event) {
	if w, ok := e.(services.ContainerWritten); ok && (w.Change == domain.ChangeMeta || w.Change == domain.ChangeLocation) {
		h.heard(w.Container.UUID())
	}
}

func (h *heardWrites) heard(uuid string) {
	line := ""
	if nb, err := h.notebooks.Load(uuid); err != nil {
		line = "own " + err.Error()
	} else {
		meta := nb.NotebookMeta()
		line = fmt.Sprint("own name=", nb.Name(), " title=", meta.Title(), " seq=", meta.SyncedSeq())
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lines = append(h.lines, line)
}

// take is every line heard since it was last asked.
func (h *heardWrites) take() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.lines
	h.lines = nil
	return out
}

// redialBase is ink's base pause between dials, and inkAnswerWait how long it waits for a tablet
// to answer OPEN-NOTE.
const (
	redialBase    = time.Second
	inkAnswerWait = 5 * time.Second
)

// holdOpen has s hold replicas open as the session with their companion does, from now until the
// test ends.
func (s *notebookService) holdOpen(t testing.TB, replicas *NoteReplicas) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	held, run := s.replicas, s.run
	s.replicas, s.run = replicas, &noteRun{companion: companionID}
	t.Cleanup(func() {
		s.syncMu.Lock()
		defer s.syncMu.Unlock()
		s.replicas, s.run = held, run
	})
}

// toldEvents records what the service publishes.
type toldEvents struct {
	eventtest.Recorder
	mu sync.Mutex
	// taken is how many of the events published take has read.
	taken int
}

// lines is every write published, one line each, in order: "created", "content", "meta", "moved",
// "deleted {kind}".
func (e *toldEvents) lines() []string {
	var lines []string
	for _, event := range e.All() {
		switch event := event.(type) {
		case services.ContainerWritten:
			line := map[domain.ContainerChange]string{domain.ChangeContent: "content",
				domain.ChangeMeta: "meta", domain.ChangeLocation: "moved"}[event.Change]
			if event.Created {
				line = "created"
			}
			lines = append(lines, line)
		case services.ContainerRemoved:
			lines = append(lines, "deleted "+string(event.Kind))
		}
	}
	return lines
}

// take is the uuid of every write a session holding the notebook open adopts (a change of its
// content or its .meta, not its making) published since it was last asked.
func (e *toldEvents) take() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	all := e.All()
	var adopted []string
	for _, event := range all[e.taken:] {
		if w, ok := event.(services.ContainerWritten); ok && !w.Created && (w.Change == domain.ChangeContent || w.Change == domain.ChangeMeta) {
			adopted = append(adopted, w.Container.UUID())
		}
	}
	e.taken = len(all)
	return adopted
}
