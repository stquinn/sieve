package requesthandlers

import (
	"context"
	"maps"
	"sync"
	"testing"
	"time"

	"sieve/sieve"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/ink"
	"sieve/sieve/ink/radio"
	"sieve/sieve/notebook"
	"sieve/sieve/notebook/notebooktest"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// newTestFileStore is a FileStore over a temp dir.
func newTestFileStore(t *testing.T) *filestore.FileStore {
	t.Helper()
	fs, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	return fs
}

// containerRig is the services of every kind of container over one store, the state, and an editor
// and a workspace over them, wired as the composition root wires them: the editor opens what
// services.Containers says a uuid names, writes each container through its own service and hears
// every notebook write.
// Its sessions are closed, and its notebooks stop syncing, when the test ends.
type containerRig struct {
	state      services.StateService
	ds         *services.DocumentService
	chats      *services.ChatService
	notebooks  notebook.NotebookService
	containers *services.Containers
	es         editor.EditorService
	ws         editor.WorkspaceService
	registry   *block.Registry
	nodes      *editor.Router
	events     domain.EventBus
}

// newTestRegistry is a registry of the prose kind: the production baseline a
// test registers the kinds it reads in beside.
func newTestRegistry() *block.Registry {
	r := block.NewRegistry()
	r.Register(processors.NewProseProcessor(r))
	return r
}

// newContainerRig is the containerRig over fs, whose notebooks sync from the tablets tablets
// reaches, or from none when it is nil, and are wired as each of wire leaves them; debounce is the
// editor's autosave, 0 the default. The editor is wired as editorWire leaves it, when it is not nil.
// Every service publishes on one event bus, whose page is the recorder hearEvents answers for the
// editor.
func newContainerRig(t *testing.T, fs store.Store, debounce time.Duration, tablets radio.Radio, editorWire func(*editor.EditorWiring), wire ...func(*notebook.Wiring)) containerRig {
	t.Helper()
	registry := newTestRegistry()
	heard := &heardEvents{}
	events := services.NewEventBus(heard)
	ds, err := services.NewDocumentService(fs, block.NewDocumentCodec(registry), events)
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	state, err := services.NewStateService(fs, "", nil, nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	notebooks := notebooksOver(t, fs, registry, state, tablets, append([]func(*notebook.Wiring){func(w *notebook.Wiring) { w.Events = events }}, wire...)...)
	chats, err := services.NewChatService(fs, block.NewChatCodec(registry), events)
	if err != nil {
		t.Fatalf("NewChatService: %v", err)
	}
	containers := services.NewContainers(fs, map[string]services.ContainerService{store.TypeDocument: ds, store.TypeChat: chats, store.TypeNotebook: notebooks})
	w := editor.EditorWiring{Documents: ds, State: state, Registry: registry, Debounce: debounce, Chats: chats, Notebooks: notebooks,
		Containers: containers, Events: events,
		Nodes: editor.NewRouter(editor.NewNotesSource(ds, registry), editor.NewChatSource(chats, registry), notebooks.Source(), notebooks.LiveView())}
	if editorWire != nil {
		editorWire(&w)
	}
	es := editor.NewEditorService(w)
	heardBy.Store(es, heard)
	notebooks.SetNodeListener(es)
	notebooks.SetPageJobs(es)
	t.Cleanup(es.Stop)
	ws := editor.NewWorkspaceService(editor.WorkspaceWiring{Editor: es, Documents: ds, State: state, Chats: chats, Notebooks: notebooks,
		Containers: containers, Nodes: w.Nodes, Events: events})
	nodes, _ := w.Nodes.(*editor.Router)
	return containerRig{state: state, ds: ds, chats: chats, notebooks: notebooks, containers: containers, es: es, ws: ws, registry: registry, nodes: nodes,
		events: events}
}

// notebooksOver is the notebook service over fs, registry and state, syncing from the tablets
// tablets reaches, or from none when it is nil, wired as each of wire leaves it, and stopped when
// the test ends.
func notebooksOver(t *testing.T, fs store.Store, registry *block.Registry, state services.StateService, tablets radio.Radio, wire ...func(*notebook.Wiring)) notebook.NotebookService {
	t.Helper()
	w := notebook.Wiring{Format: block.NewNotebookCodec(), Registry: registry, Ink: ink.NewInkService(tablets, nil), Settings: state,
		Staging: notebook.NewNoteStaging(t.TempDir())}
	for _, wired := range wire {
		wired(&w)
	}
	notebooks, err := notebook.NewNotebookService(fs, w)
	if err != nil {
		t.Fatalf("NewNotebookService: %v", err)
	}
	t.Cleanup(notebooks.Stop)
	return notebooks
}

// newTestProvider is the services of a Sieve over fs as the composition root wires them, without
// the inspection engine: every kind of container, its notebooks synced from the tablets tablets
// reaches (nil for none) and wired as each of wire leaves them, an editor over them whose autosave
// is debounce (0 the default), and the state. It starts nothing, so it can be built inside a
// synctest bubble.
func newTestProvider(t *testing.T, fs store.Store, debounce time.Duration, tablets radio.Radio, wire ...func(*notebook.Wiring)) *sieve.ServiceProvider {
	t.Helper()
	rig := newContainerRig(t, fs, debounce, tablets, nil, wire...)
	return &sieve.ServiceProvider{Registry: rig.registry, Store: fs, Documents: rig.ds, Notebooks: rig.notebooks, Chats: rig.chats, Containers: rig.containers,
		Editor: rig.es, Workspace: rig.ws, State: rig.state, Nodes: rig.nodes, Events: rig.events}
}

// frameWait is the least a test waits for what it expects to happen on another
// goroutine: long enough that a loaded machine, or the race detector, does not
// fail a test whose event is on its way. One that never comes still fails the
// test, after this long.
const frameWait = 15 * time.Second

// waitFor polls until settled, failing with why after frameWait.
func waitFor(t *testing.T, settled func() bool, why string) {
	t.Helper()
	deadline := time.Now().Add(frameWait)
	for !settled() {
		if time.Now().After(deadline) {
			t.Fatal(why)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// heardEvents is a page that records, in the order published, each
// editor.ContainerUpdated and editor.ContainerDeleted, and each topic of a
// domain.Invalidation as a viewEvent. A call that publishes one has published it
// by the time it returns; one published from a job is waited for.
type heardEvents struct {
	mu   sync.Mutex
	told []any
	read int
}

// viewEvent is a domain.Invalidation published, by its topic.
type viewEvent string

// heardBy is the page of the event bus of each editor a containerRig made.
var heardBy sync.Map // editor.EditorService → *heardEvents

// hearEvents is the page of the event bus of es, a containerRig's editor, read up to now: what it
// drains is what is published from now on.
func hearEvents(es editor.EditorService) *heardEvents {
	h, _ := heardBy.Load(es)
	heard := h.(*heardEvents)
	heard.mu.Lock()
	defer heard.mu.Unlock()
	heard.read = len(heard.told)
	return heard
}

func (h *heardEvents) hear(e any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.told = append(h.told, e)
}

func (h *heardEvents) Publish(e domain.Event) {
	switch e := e.(type) {
	case editor.ContainerUpdated, editor.ContainerDeleted:
		h.hear(e)
	case domain.Invalidation:
		h.hear(viewEvent(e.Topic))
	}
}

// drain is every event published since the last read, and reads them.
func (h *heardEvents) drain() []any {
	h.mu.Lock()
	defer h.mu.Unlock()
	unread := h.told[h.read:]
	h.read = len(h.told)
	return append([]any(nil), unread...)
}

// next reads events until one for which want holds, waiting up to frameWait
// for it, and answers it; what names the event wanted, for the failure.
func (h *heardEvents) next(t *testing.T, what string, want func(any) bool) any {
	t.Helper()
	var found any
	waitFor(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		for h.read < len(h.told) {
			e := h.told[h.read]
			h.read++
			if want(e) {
				found = e
				return true
			}
		}
		return false
	}, "never told "+what)
	return found
}

// updated is the next update told of container uuid.
func (h *heardEvents) updated(t *testing.T, uuid string) editor.ContainerUpdated {
	t.Helper()
	return h.next(t, "an update of "+uuid, func(e any) bool {
		u, ok := e.(editor.ContainerUpdated)
		return ok && u.UUID == uuid
	}).(editor.ContainerUpdated)
}

// newBuffer is a new, empty buffer made through ds.
func newBuffer(t testing.TB, ds *services.DocumentService) domain.Document {
	t.Helper()
	made, err := ds.New(domain.KindBuffer)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return made.(domain.Document)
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

// seedStoredMeta writes value under key in the .meta stored for container uuid,
// as an edit of the file by hand would: through the store, past every service,
// then reads it back so the store's index holds it whole.
func seedStoredMeta(t *testing.T, sp *sieve.ServiceProvider, uuid, key, value string) {
	t.Helper()
	cached, err := sp.Store.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("LoadByUUID: %v", err)
	}
	loaded, err := sp.Store.Load(cached.Category(), uuid)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	ms, ok := loaded.(store.MetaStorable)
	if !ok {
		t.Fatalf("%s holds no .meta", uuid)
	}
	meta := maps.Clone(ms.Meta())
	meta[key] = value
	ms.SetMeta(meta)
	if _, err := sp.Store.SaveMeta(ms); err != nil {
		t.Fatalf("SaveMeta: %v", err)
	}
	if _, err := sp.Store.Load(ms.Category(), uuid); err != nil {
		t.Fatalf("Load: %v", err)
	}
}

// newStateProvider is a provider of a real FileStore in a temp dir and a StateService over it.
func newStateProvider(t *testing.T) *sieve.ServiceProvider {
	t.Helper()
	fs := newTestFileStore(t)
	state, err := services.NewStateService(fs, "", nil, nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	return &sieve.ServiceProvider{Store: fs, State: state}
}

// holdingRadio is a radio whose every scan finds nothing until it is cancelled.
type holdingRadio struct{}

func (holdingRadio) Dial(ctx context.Context) (radio.Link, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// newStoredNotebook stores in st, read through notebooks, a notebook as an empty log of no
// companion's note gives one, its source its log, its facts as edit, when not nil, leaves them, and
// pages, in order, its page entries.
func newStoredNotebook(t *testing.T, st store.Store, notebooks notebook.NotebookService, edit func(*domain.NotebookFacts), pages ...domain.SieveBlock) *domain.Notebook {
	t.Helper()
	nb, err := notebooktest.Create(st, notebooks, func(uuid string) map[string]string {
		facts := domain.NotebookFacts{Source: domain.NewLeafAddress(uuid, notebook.StrokesKey).String()}
		if edit != nil {
			edit(&facts)
		}
		return facts.Meta()
	})
	if err != nil {
		t.Fatalf("Create notebook: %v", err)
	}
	if len(pages) == 0 {
		return nb
	}
	if nb, err = notebooks.Update(nb.UUID(), func(n *domain.Notebook) { n.Rebuild(pages) }); err != nil {
		t.Fatalf("Update notebook: %v", err)
	}
	return nb
}

// newInkProvider is a provider over a real store with Ink built over a radio that never finds a
// companion, and the search the composition root builds.
func newInkProvider(t *testing.T) *sieve.ServiceProvider {
	t.Helper()
	sp := newStateProvider(t)
	sp.Registry = newTestRegistry()
	sp.Registry.Register(notebook.NewInkPageKind(sp.Registry))
	var err error
	sp.Events = services.NewEventBus(nil)
	sp.Notebooks = notebooksOver(t, sp.Store, sp.Registry, sp.State, holdingRadio{}, func(w *notebook.Wiring) { w.Events = sp.Events })
	if sp.Documents, err = services.NewDocumentService(sp.Store, block.NewDocumentCodec(sp.Registry), sp.Events); err != nil {
		t.Fatal(err)
	}
	if sp.Chats, err = services.NewChatService(sp.Store, block.NewChatCodec(sp.Registry), sp.Events); err != nil {
		t.Fatal(err)
	}
	sp.Containers = services.NewContainers(sp.Store, map[string]services.ContainerService{store.TypeDocument: sp.Documents, store.TypeChat: sp.Chats, store.TypeNotebook: sp.Notebooks})
	sp.Editor = editor.NewEditorService(editor.EditorWiring{Documents: sp.Documents, State: sp.State, Registry: sp.Registry,
		Chats: sp.Chats, Notebooks: sp.Notebooks, Containers: sp.Containers, Events: sp.Events})
	t.Cleanup(sp.Editor.Stop)
	sp.Nodes = editor.NewRouter()
	sp.RegisterNodeSources()
	sp.Search = sp.Nodes
	sp.Workspace = editor.NewWorkspaceService(editor.WorkspaceWiring{Editor: sp.Editor, Documents: sp.Documents, State: sp.State,
		Chats: sp.Chats, Notebooks: sp.Notebooks, Containers: sp.Containers, Nodes: sp.Nodes, Router: sp.Nodes, Events: sp.Events})
	return sp
}
