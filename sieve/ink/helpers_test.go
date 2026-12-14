package ink

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/ink/link"
	"sieve/sieve/services"
	"sieve/store/filestore"
)

// linkKey is the pairing key every test companion holds.
var linkKey = link.Key{'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j'}

const companionID = "companion-identity"

// newTestNotebooks builds the notebook service over a temporary store, with the ink-page kind
// registered for the editor that opens a notebook.
func newTestNotebooks(t testing.TB) (*services.NotebookService, *filestore.FileStore) {
	t.Helper()
	st, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	block.ResetRegistry()
	block.RegisterProcessor(&processors.ProseProcessor{})
	block.RegisterProcessor(NewInkPageKind())
	t.Cleanup(block.ResetRegistry)
	notebooks, err := services.NewNotebookService(st, block.NewNotebookCodec())
	if err != nil {
		t.Fatalf("NewNotebookService: %v", err)
	}
	return notebooks, st
}

// reopen is a service over a fresh store at st's root, resolving everything from disk.
func reopen(t testing.TB, st *filestore.FileStore) *services.NotebookService {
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

// notebooksOver is the notebook service over st.
func notebooksOver(t testing.TB, st *filestore.FileStore) *services.NotebookService {
	t.Helper()
	notebooks, err := services.NewNotebookService(st, block.NewNotebookCodec())
	if err != nil {
		t.Fatal(err)
	}
	return notebooks
}

// createNotebook creates in notebooks a notebook of no pages whose facts are an empty log's from
// companion, with no source note, its source its log, as edit, when not nil, leaves them.
func createNotebook(t testing.TB, notebooks *services.NotebookService, companion string, edit func(*domain.NotebookFacts)) *domain.Notebook {
	t.Helper()
	nb, err := notebooks.Create(func(uuid string) map[string]string {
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
func setPages(t testing.TB, notebooks *services.NotebookService, uuid string, pages ...domain.SieveBlock) {
	t.Helper()
	if _, err := notebooks.Update(uuid, func(nb *domain.Notebook) { nb.Rebuild(pages) }); err != nil {
		t.Fatal(err)
	}
}

// openInEditor opens notebook uuid in an editor over st, the store notebooks is over (editorOver).
func openInEditor(t *testing.T, st *filestore.FileStore, notebooks *services.NotebookService, uuid string) (*editor.EditorService, *heardLifecycle) {
	t.Helper()
	es, heard := editorOver(t, st, notebooks)
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	return es, heard
}

// editorOver is an editor over st, the store notebooks is over, wired as the composition root wires
// it: the editor opens every container st holds through services.Containers, writes notebooks
// through notebooks and hears every write notebooks makes. What the
// editor raises, and the notebook updated as notebooks tells it, is heard by the returned recorder.
// Its jobs are settled and its sessions closed when the test ends.
func editorOver(t *testing.T, st *filestore.FileStore, notebooks *services.NotebookService) (*editor.EditorService, *heardLifecycle) {
	t.Helper()
	ds, err := services.NewDocumentService(st, block.NewDocumentCodec(block.GlobalRegistry()))
	if err != nil {
		t.Fatal(err)
	}
	chats, err := services.NewChatService(st, block.NewChatCodec(block.GlobalRegistry()))
	if err != nil {
		t.Fatal(err)
	}
	es := editor.NewEditorService(ds, nil, block.NewDocumentCodec(block.GlobalRegistry()), 0)
	es.SetChats(chats)
	es.SetNotebooks(notebooks)
	es.SetContainers(services.NewContainers(st, ds, chats, notebooks))
	notebooks.SetChangeListener(es)
	heard := &heardLifecycle{notebooks: notebooks}
	es.SetLifecycleListener(heard)
	notebooks.SetEvents(heard)
	t.Cleanup(func() {
		es.WaitForJobs()
		es.CloseAll()
	})
	return es, heard
}

// newTestEngine is a job engine whose pools have two workers each, reporting to tracker, stopped
// when the test ends.
func newTestEngine(t testing.TB, tracker *services.JobTracker) *services.JobEngine {
	t.Helper()
	engine := services.NewJobEngine(nil, 2, tracker)
	t.Cleanup(engine.Stop)
	return engine
}

// runTranscripts has transcripts' pages transcribed as their jobs, on engine, by an editor over st,
// the store notebooks is over (editorOver), with the page kind registered transcribed by transcripts.
// It answers the editor and what it raises.
func runTranscripts(t *testing.T, st *filestore.FileStore, notebooks *services.NotebookService, engine *services.JobEngine,
	transcripts *PageTranscripts) (*editor.EditorService, *heardLifecycle) {
	t.Helper()
	es, heard := editorOver(t, st, notebooks)
	es.SetEngine(engine)
	transcripts.jobs = es
	block.RegisterProcessor(NewInkPageKind().TranscribedBy(transcripts))
	return es, heard
}

// heardLifecycle records the lifecycle events an editor raises for an open notebook, and the
// notebook updated as its service tells it, in order, one line each: "own name={name}
// title={title} seq={note_synced_seq}" for the notebook itself, as stored when heard; "updated {page}
// status={job status} origin={whether it names its origin} strokes={whether it names its log}
// image={whether it names an image} drawing={whether it names a drawing} name={name}" for a page; "created
// {kind} {id} {index}", "removed {id}", "replaced {old} {new}" and "order {ids}".
type heardLifecycle struct {
	notebooks *services.NotebookService
	mu        sync.Mutex
	lines     []string
}

func (h *heardLifecycle) add(line string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lines = append(h.lines, line)
}

// take is every line heard since it was last asked.
func (h *heardLifecycle) take() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.lines
	h.lines = nil
	return out
}

// count is the number of lines heard since take was last asked.
func (h *heardLifecycle) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.lines)
}

func (h *heardLifecycle) OnBlockCreated(_, kind, blockID string, _ map[string]interface{}, _ string, index int) {
	h.add(fmt.Sprint("created ", kind, " ", blockID, " ", index))
}

func (h *heardLifecycle) ContainerDeleted(string, domain.ContainerKind) {}

func (h *heardLifecycle) ContainerUpdated(uuid string, change domain.ContainerChange, _ bool) {
	if change == domain.ChangeState {
		return
	}
	nb, err := h.notebooks.Load(uuid)
	if err != nil {
		h.add("own " + err.Error())
		return
	}
	meta := nb.NotebookMeta()
	h.add(fmt.Sprint("own name=", nb.Name(), " title=", meta.Title(), " seq=", meta.SyncedSeq()))
}

func (h *heardLifecycle) OnBlockUpdated(_, blockID string, attrs map[string]interface{}) {
	named := func(attr string) bool {
		v, _ := attrs[attr].(string)
		return v != ""
	}
	h.add(fmt.Sprint("updated ", blockID, " status=", attrs["status"], " origin=", named(AttrPageOrigin), " strokes=", named(AttrPageStrokes),
		" image=", named(AttrPageImage), " drawing=", named(AttrPageDrawing), " name=", attrs["name"]))
}

func (h *heardLifecycle) OnBlockReplaced(_, oldID, _, newID string, _ map[string]interface{}, _ string) {
	h.add("replaced " + oldID + " " + newID)
}

func (h *heardLifecycle) OnBlockRemoved(_, blockID string) { h.add("removed " + blockID) }

func (h *heardLifecycle) OnOrderChanged(_ string, order []string) {
	h.add("order " + strings.Join(order, ","))
}
