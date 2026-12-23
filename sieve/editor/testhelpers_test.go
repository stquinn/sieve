package editor

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"sieve/ident"
	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// newTestRegistry is a registry of the prose kind, then extra in order: the
// production baseline an editor test starts from.
func newTestRegistry(extra ...block.BlockProcessor) *block.Registry {
	r := block.NewRegistry()
	r.Register(processors.NewProseProcessor(r))
	for _, p := range extra {
		r.Register(p)
	}
	return r
}

// newTestStore is a FileStore over a temporary directory.
func newTestStore(t *testing.T) *filestore.FileStore {
	t.Helper()
	fs, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	return fs
}

// newTestDocumentService creates a DocumentService backed by a temporary FileStore, reading
// blocks through registry.
func newTestDocumentService(t *testing.T, registry *block.Registry) (*services.DocumentService, *filestore.FileStore) {
	t.Helper()
	fs := newTestStore(t)
	ds, err := services.NewDocumentService(fs, block.NewDocumentCodec(registry), storeEvents.of(fs))
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	return ds, fs
}

// newTestServices builds the document and chat services over st and registry, as the composition
// root builds them, and a fakeNotebooks over st.
func newTestServices(t *testing.T, registry *block.Registry, st store.Store) (*services.DocumentService, *services.ChatService, *fakeNotebooks) {
	t.Helper()
	ds, err := services.NewDocumentService(st, block.NewDocumentCodec(registry), storeEvents.of(st))
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	chats, err := services.NewChatService(st, block.NewChatCodec(registry), storeEvents.of(st))
	if err != nil {
		t.Fatalf("NewChatService: %v", err)
	}
	return ds, chats, newFakeNotebooks(t, st)
}

// newTestEditor is an editor over the store st, its document service ds and registry, wired as
// the composition root wires it to open every kind of container st holds (newTestEditorOver), over
// a chat service and a fakeNotebooks of its own. debounce is the autosave's; 0 is the default.
func newTestEditor(t *testing.T, registry *block.Registry, ds *services.DocumentService, st *filestore.FileStore, debounce time.Duration) *editorService {
	t.Helper()
	chats, err := services.NewChatService(st, block.NewChatCodec(registry), storeEvents.of(st))
	if err != nil {
		t.Fatalf("NewChatService: %v", err)
	}
	return newTestEditorOver(st, registry, ds, chats, newFakeNotebooks(t, st), debounce)
}

// newTestEditorOver is an editor over the services of one store st, wired as the composition root
// wires it: documents, chats and notebooks are written through their own services, which publish
// on the event bus of st the editor hears, and which container a uuid names is
// services.Containers' answer. It keeps no session's tabs. debounce is the autosave's; 0 is the
// default. Each of wire wires it further before it is made.
func newTestEditorOver(st store.Store, registry *block.Registry, ds *services.DocumentService, chats *services.ChatService, notebooks notebook.NotebookService, debounce time.Duration, wire ...func(*EditorWiring)) *editorService {
	w := EditorWiring{Documents: ds, Registry: registry, Debounce: debounce, Chats: chats, Notebooks: notebooks, Events: storeEvents.of(st),
		Containers: services.NewContainers(st, map[string]services.ContainerService{store.TypeDocument: ds, store.TypeChat: chats, store.TypeNotebook: notebooks})}
	for _, wired := range wire {
		wired(&w)
	}
	return NewEditorService(w).(*editorService)
}

// workspaceOver is a workspace over es and the services es is made with, as the composition root
// wires one, wired further as each of wire leaves it.
func workspaceOver(es *editorService, wire ...func(*WorkspaceWiring)) *workspaceService {
	w := WorkspaceWiring{Editor: es, Documents: es.documents, State: es.state, Notebooks: es.notebooks,
		Containers: es.containers, Nodes: es.nodes, Events: es.events}
	if es.forChat != nil {
		w.Chats = es.forChat.chats
	}
	for _, wired := range wire {
		wired(&w)
	}
	return NewWorkspaceService(w).(*workspaceService)
}

// fakeNotebooks stands in for the notebook service. It holds the notebooks it is given (add) in
// memory, each beside a storable of store.TypeNotebook in its store, so that services.Containers
// finds it, and answers Load, OpenStored, Update, Rename and Delete over them as
// notebook.NotebookService says: a write that changes a notebook moves its version and is told
// on its store's event bus as the service publishes it; one that changes nothing writes nothing. A write of a notebook armed in
// gates waits at its gate. Any other call panics on the nil interface.
type fakeNotebooks struct {
	notebook.NotebookService
	st    store.Store
	gates saveGates
	// refuse, while set, is what each Delete is refused with.
	refuse error
	// writes is held across each write, its wait at a gate included.
	writes sync.Mutex
	mu     sync.Mutex
	held   map[string]fakeNotebook
	events services.ContainerEvents
	// released is each uuid whose view let go of the note it held, in order.
	released []string
}

// fakeNotebook is a notebook a fakeNotebooks holds: its storable, its .meta and its page entries.
type fakeNotebook struct {
	ms      store.MetaStorable
	meta    map[string]string
	entries []domain.SieveBlock
}

// newFakeNotebooks is a fakeNotebooks holding no notebook, over st.
func newFakeNotebooks(t testing.TB, st store.Store) *fakeNotebooks {
	t.Helper()
	if err := st.PrepareCategory(domain.DigitalInk); err != nil {
		t.Fatalf("PrepareCategory: %v", err)
	}
	return &fakeNotebooks{st: st, held: map[string]fakeNotebook{}, events: services.NewContainerEvents(storeEvents.of(st))}
}

// add holds a new notebook of no pages, at version 1, whose .meta is its uuid, the facts facts
// returns for that uuid (domain.NotebookFacts.Meta) and the counts of its pages, and answers its
// uuid.
func (f *fakeNotebooks) add(t testing.TB, facts func(uuid string) map[string]string) string {
	t.Helper()
	uuid := ident.New()
	ms, err := f.st.CreateTyped(domain.DigitalInk, uuid, store.TypeNotebook, map[string]string{"uuid": uuid}, nil)
	if err != nil {
		t.Fatalf("CreateTyped: %v", err)
	}
	meta := map[string]string{}
	maps.Copy(meta, facts(uuid))
	maps.Copy(meta, domain.NewNotebook(nil, nil, nil).PageCounts())
	meta["uuid"], meta["version"] = uuid, "1"
	f.mu.Lock()
	defer f.mu.Unlock()
	f.held[uuid] = fakeNotebook{ms: ms, meta: meta}
	return uuid
}

func (f *fakeNotebooks) Load(uuid string) (*domain.Notebook, error) {
	f.gates.loading(uuid)
	f.mu.Lock()
	held, ok := f.held[uuid]
	f.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", domain.ErrNotNotebook, uuid)
	}
	return domain.NewNotebook(held.ms, held.meta, clonedPages(held.entries)), nil
}

// Notebook is notebook uuid's facts as its .meta holds them.
func (f *fakeNotebooks) Notebook(uuid string) (notebook.NotebookMeta, error) {
	nb, err := f.Load(uuid)
	if err != nil {
		return notebook.NotebookMeta{}, err
	}
	meta := nb.NotebookMeta()
	return notebook.NotebookMeta{SyncedNote: notebook.SyncedNote{UUID: uuid, Name: meta.Name(), Title: meta.Title()}, Abilities: nb.AIAbilities()}, nil
}

func (f *fakeNotebooks) OpenStored(ms store.MetaStorable) (domain.Container, error) {
	nb, err := f.Load(ms.Key())
	if err != nil {
		return nil, err
	}
	return nb, nil
}

func (f *fakeNotebooks) Update(uuid string, edit func(*domain.Notebook)) (*domain.Notebook, error) {
	f.writes.Lock()
	nb, err := f.Load(uuid)
	if err != nil {
		f.writes.Unlock()
		return nil, err
	}
	edit(nb)
	f.mu.Lock()
	was := f.held[uuid]
	f.mu.Unlock()
	meta := map[string]string(domain.NotebookMeta(was.meta).Laid(nb.FactsSet()))
	maps.Copy(meta, nb.PageCounts())
	entries := clonedPages(nb.Entries())
	content := !reflect.DeepEqual(entries, was.entries)
	changed := content || !maps.Equal(meta, was.meta)
	if changed {
		meta["version"] = strconv.Itoa(nb.Version() + 1)
		f.gates.hold(uuid, func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.held[uuid] = fakeNotebook{ms: was.ms, meta: meta, entries: entries}
		})
	}
	f.writes.Unlock()
	written, err := f.Load(uuid)
	if err != nil || !changed {
		return written, err
	}
	if content {
		f.events.ContentWritten(written)
	} else {
		f.events.MetaChanged(written)
	}
	return written, nil
}

// Rename names notebook uuid name by hand.
func (f *fakeNotebooks) Rename(uuid, name string) (domain.Container, error) {
	nb, err := f.Update(uuid, func(nb *domain.Notebook) {
		nb.SetFacts(map[string]string{"display_name": name, domain.MetaKeyNamedBy: domain.MetaNamedByHand})
	})
	if err != nil {
		return nil, err
	}
	return nb, nil
}

func (f *fakeNotebooks) Delete(uuid string) error {
	f.writes.Lock()
	defer f.writes.Unlock()
	if f.refuse != nil {
		return f.refuse
	}
	f.mu.Lock()
	held, ok := f.held[uuid]
	delete(f.held, uuid)
	f.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %s", domain.ErrNotNotebook, uuid)
	}
	return f.st.Delete(held.ms)
}

// ReleaseInk records that the view of uuid let go of its note.
func (f *fakeNotebooks) ReleaseInk(uuid string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.released = append(f.released, uuid)
}

// releases is each uuid whose view let go of its note, in order.
func (f *fakeNotebooks) releases() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.released)
}

// eventBuses is the event bus of each store a test builds services over: what the services over
// a store publish, the editor over it hears.
type eventBuses struct {
	mu    sync.Mutex
	buses map[store.Store]domain.EventBus
}

// storeEvents is the event bus of every store of the suite.
var storeEvents = &eventBuses{buses: map[store.Store]domain.EventBus{}}

// of is st's event bus, made on first asking; it sends nothing to a page.
func (b *eventBuses) of(st store.Store) domain.EventBus {
	b.mu.Lock()
	defer b.mu.Unlock()
	bus, ok := b.buses[st]
	if !ok {
		bus = services.NewEventBus(nil)
		b.buses[st] = bus
	}
	return bus
}

// clonedPages is a deep copy of pages.
func clonedPages(pages []domain.SieveBlock) []domain.SieveBlock {
	out := make([]domain.SieveBlock, len(pages))
	for i, page := range pages {
		out[i] = page.Clone()
	}
	return out
}

// newTestEngine is a job engine reporting to tracker, its pools sized as NewJobEngine sizes them,
// stopped when the test ends.
func newTestEngine(t *testing.T, sizes map[string]int, defaultN int, tracker *services.JobTracker) services.JobEngine {
	t.Helper()
	engine := services.NewJobEngine(sizes, defaultN, tracker)
	t.Cleanup(engine.Stop)
	return engine
}

// newTestNotebooks builds a fakeNotebooks beside the document service over one temporary store, on
// the production registry baseline.
func newTestNotebooks(t *testing.T, reg *block.Registry) (*fakeNotebooks, *services.DocumentService, *filestore.FileStore) {
	t.Helper()
	ds, st := newTestDocumentService(t, reg)
	return newFakeNotebooks(t, st), ds, st
}

// newTestChats builds the chat and document services and a fakeNotebooks over one temporary
// store, on the production registry baseline.
func newTestChats(t *testing.T, reg *block.Registry) (*services.ChatService, *fakeNotebooks, *services.DocumentService, *filestore.FileStore) {
	t.Helper()
	fs := newTestStore(t)
	ds, chats, notebooks := newTestServices(t, reg, fs)
	return chats, notebooks, ds, fs
}

// answeredExchange is a completed ai-block whose question and answer are each one
// prose element.
func answeredExchange(question, answer string) domain.SieveBlock {
	b := domain.NewSieveBlock(block.KindAIBlock, "", map[string]interface{}{"status": string(domain.BlockStatusComplete)})
	b.SetElements(block.QuestionAttr, domain.Elements{domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": question})})
	b.SetElements(block.AnswerAttr, domain.Elements{domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": answer})})
	return b
}

// answerEndpoint stands in for the Sieve MCP a run is handed: it binds the run to
// the exchange it answers and counts the answer blocks written for it, as the
// MCP's add_to_answer does.
type answerEndpoint struct {
	mu      sync.Mutex
	ex      domain.Exchange
	written int
	ended   bool
}

func (e *answerEndpoint) EndpointFor(ex domain.Exchange, _ bool) (string, string, []string, string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ex, e.written, e.ended = ex, 0, false
	return "http://127.0.0.1:1/mcp", "run-token", []string{"add_to_answer"}, ""
}

// EndJob ends the current run's token when its exchange names job: write is refused from then on.
func (e *answerEndpoint) EndJob(job string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ex.Job == job {
		e.ended = true
	}
}

func (e *answerEndpoint) EndRun(string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.written
}

// exchange is the exchange the current run answers.
func (e *answerEndpoint) exchange() domain.Exchange {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ex
}

// write adds a prose block holding text to the answer of the exchange the run
// answers, through es, as add_to_answer does: the run's first block replaces
// any earlier answer. Once the run's token is ended (EndJob) it is refused.
func (e *answerEndpoint) write(es *editorService, text string) error {
	e.mu.Lock()
	ex, first, ended := e.ex, e.written == 0, e.ended
	e.mu.Unlock()
	if ended {
		return errors.New("the run's token was ended")
	}
	if err := es.AppendToAnswer(ex, domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": text}), first); err != nil {
		return err
	}
	e.mu.Lock()
	e.written++
	e.mu.Unlock()
	return nil
}

// modelCLI is a CLI runner standing in for a model: each run is the function,
// handed the exchange it answers, and its result the run's final message. A run
// for a job stopped (Stop) fails with services.ErrJobStopped once the function
// has returned, as a CLI process ends some time after its stop, and a run for
// it after is refused, until the job is forgotten.
type modelCLI struct {
	endpoint *answerEndpoint
	answer   func(ex domain.Exchange, input string) (string, error)
	mu       sync.Mutex
	stopped  map[string]bool
}

func (m *modelCLI) Stop(job string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped == nil {
		m.stopped = map[string]bool{}
	}
	m.stopped[job] = true
	return nil
}

func (m *modelCLI) Forget(job string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.stopped, job)
}

func (m *modelCLI) isStopped(job string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return job != "" && m.stopped[job]
}

func (m *modelCLI) Run(run ai.Run, _ ai.ResponseNote) (string, error) {
	if m.isStopped(run.Job) {
		return "", services.ErrJobStopped
	}
	text, err := m.answer(m.endpoint.exchange(), run.Prompt.Input())
	if m.isStopped(run.Job) {
		return "", services.ErrJobStopped
	}
	return text, err
}

// newChatEditor builds an editor that opens chats, wired as the composition root
// wires it, over one new chat it answers the uuid of. An exchange's job runs the
// real ai-block processor and AIService in the smart tier, its CLI run being
// answer, handed the exchange and the prompt's input; with no engine wired, WaitForJobs waits for the run.
func newChatEditor(t *testing.T, answer func(ex domain.Exchange, input string) (string, error)) (*editorService, *services.ChatService, *answerEndpoint, string) {
	t.Helper()
	reg := newTestRegistry()
	chats, notebooks, ds, fs := newTestChats(t, reg)
	es := newTestEditorOver(fs, reg, ds, chats, notebooks, 0)
	t.Cleanup(es.Stop)
	endpoint := answeredBy(t, reg, fs, ds, answer)

	c, err := chats.New(domain.ChatKind)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return es, chats, endpoint, c.UUID()
}

// answeredBy registers the real ai-block processor and AIService, in the smart tier over st and
// ds, as the composition root wires them: an exchange's CLI run is answer, handed the exchange and
// the prompt's input. It returns the stand-in for the Sieve MCP each run is handed.
func answeredBy(t *testing.T, reg *block.Registry, st store.Store, ds *services.DocumentService, answer func(ex domain.Exchange, input string) (string, error)) *answerEndpoint {
	t.Helper()
	state, err := services.NewStateService(st, "", nil, nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	// The tier probes the CLI binary on disk, so a stub that is never run stands
	// in for one.
	stub := filepath.Join(t.TempDir(), "stub-ai-cli")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write stub CLI: %v", err)
	}
	if _, err := state.UpdateSettings(func(settings *domain.Settings) {
		settings.CLI, settings.CLIPath = "claude", stub
	}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	prompts, err := ai.NewPromptService(st)
	if err != nil {
		t.Fatalf("NewPromptService: %v", err)
	}
	endpoint := &answerEndpoint{}
	aiSvc := ai.NewAIService(state, prompts, ds, nil, "")
	aiSvc.SetMCPEndpoint(endpoint)
	aiSvc.SetRunner(&modelCLI{endpoint: endpoint, answer: answer})
	reg.Register(processors.NewAIBlockProcessor(block.BlockServices{AI: aiSvc, State: state}, reg))
	return endpoint
}

// hearJobs has hearer hear what es publishes, and makes uuid the active container, so its blocks'
// changes are told (BlockChanged).
func hearJobs(es *editorService, uuid string, hearer domain.EventSubscriber) {
	activate(es, uuid)
	es.events.Subscribe(hearer)
}

// activate makes uuid the active container, the one the inspection engine checks and whose job
// changes are told, as Show does, without the check Show asks for.
func activate(es *editorService, uuid string) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.active = uuid
}

// openBlocks is the blocks of the container open under uuid, as the page is served them. Nothing
// open there fails the test.
func openBlocks(t testing.TB, es *editorService, uuid string) []block.FrontendBlock {
	t.Helper()
	inst := es.instanceFor(uuid)
	if inst == nil {
		t.Fatalf("nothing is open under %q", uuid)
	}
	blocks, err := block.BlockDocToFrontendBlocks(inst.shadow.SnapshotBlocks())
	if err != nil {
		t.Fatalf("blocks of %q: %v", uuid, err)
	}
	return blocks
}

// openNotebook is the shadow of the notebook open under uuid; nil when no notebook is open there.
func openNotebook(es *editorService, uuid string) *block.ShadowNotebook {
	inst := es.instanceFor(uuid)
	if inst == nil {
		return nil
	}
	shadow, _ := inst.shadow.(*block.ShadowNotebook)
	return shadow
}

// idOf is the id of the first block changes holds, with err; "" when none holds a block.
func idOf(changed Changed, err error) (string, error) {
	for _, c := range changed.Changes {
		if c.Block != nil {
			return c.Block.ID, err
		}
	}
	return "", err
}

// errOf is the error of a verb's result, for a table that compares only what verbs refuse.
func errOf[T any](_ T, err error) error { return err }

// prose is a question block holding text, as a composer sends it: with no id.
func prose(text string) domain.SieveBlock {
	return domain.SieveBlock{Kind: block.KindProse, Attrs: map[string]interface{}{"content": text}}
}

// saveGates holds the next write of an armed uuid, before it writes, until the test lets it go,
// and counts the loads of that uuid made while it waits.
type saveGates struct {
	mu         sync.Mutex
	armed      string
	gate       saveGate
	saving     string
	overlapped int
}

// saveGate is one held save: reached is closed once the save waits, and closing proceed lets it
// write.
type saveGate struct {
	reached chan struct{}
	proceed chan struct{}
}

// arm holds the next write of uuid.
func (g *saveGates) arm(uuid string) saveGate {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.armed = uuid
	g.gate = saveGate{reached: make(chan struct{}), proceed: make(chan struct{})}
	return g.gate
}

// hold runs write, a write of uuid, first waiting at the gate when uuid is armed.
func (g *saveGates) hold(uuid string, write func()) {
	g.mu.Lock()
	held, gate := g.armed != "" && uuid == g.armed, g.gate
	if held {
		g.armed, g.saving = "", uuid
	}
	g.mu.Unlock()
	if !held {
		write()
		return
	}
	close(gate.reached)
	<-gate.proceed
	write()
	g.mu.Lock()
	g.saving = ""
	g.mu.Unlock()
}

// loading counts a load of uuid made while its held write waits.
func (g *saveGates) loading(uuid string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if uuid == g.saving {
		g.overlapped++
	}
}

// loadsOverlapped is how many loads of a held write's uuid were made before it had written.
func (g *saveGates) loadsOverlapped() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.overlapped
}

// gatedSaves is a store whose Saves are held by its gates.
type gatedSaves struct {
	*filestore.FileStore
	gates saveGates
}

func (g *gatedSaves) Save(s store.Storable) (saved store.Storable, err error) {
	g.gates.hold(s.Key(), func() { saved, err = g.FileStore.Save(s) })
	return saved, err
}

func (g *gatedSaves) LoadByUUID(uuid string) (store.Storable, error) {
	g.gates.loading(uuid)
	return g.FileStore.LoadByUUID(uuid)
}

// waitingOrDone yields until another goroutine waits on the turns of uuid (editorService.lifecycles)
// beside the one taking its turn, or until done is closed.
func waitingOrDone(es *editorService, uuid string, done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		default:
		}
		es.lifecycles.mu.Lock()
		users := 0
		if l := es.lifecycles.locks[uuid]; l != nil {
			users = l.users
		}
		es.lifecycles.mu.Unlock()
		if users >= 2 {
			return
		}
		runtime.Gosched()
	}
}

// heldJobs is a container of one kind, stored and closed, holding two blocks whose jobs each wait,
// once run, until the test opens the block's gate. Its editor runs every job in the goroutine that
// dispatched it.
type heldJobs struct {
	es    *editorService
	saves *gatedSaves
	// writes holds a write of the container when armed.
	writes *saveGates
	uuid   string
	ids    [2]string
	// landed reports whether blk holds what its job writes.
	landed func(blk domain.SieveBlock) bool

	mu    sync.Mutex
	gates map[string]chan struct{}
	runs  map[string]int
}

// stoppableJob is a job whose work is work and which can be stopped, as the AI base job is: stopped
// before it runs it runs nothing, and stopped while it runs it fails with services.ErrJobStopped once
// its work has returned, as a CLI process ends some time after its stop, what the work returned
// dropped. A stop asked again is accepted.
type stoppableJob struct {
	services.JobBase
	work    func() (any, error)
	stopped atomic.Bool
}

func newStoppableJob(id string, work func() (any, error)) *stoppableJob {
	return &stoppableJob{JobBase: services.JobBase{JobID: id}, work: work}
}

func (j *stoppableJob) Run() (any, error) {
	if j.stopped.Load() {
		return nil, fmt.Errorf("job %s: %w", j.ID(), services.ErrJobStopped)
	}
	result, err := j.work()
	if j.stopped.Load() {
		return nil, fmt.Errorf("job %s: %w", j.ID(), services.ErrJobStopped)
	}
	return result, err
}

func (j *stoppableJob) Stop() error {
	j.stopped.Store(true)
	return nil
}

// heldJobKinds are the kinds of container whose blocks have jobs, each built as a heldJobs. In a
// kind that runs each job alone both blocks' jobs may be run again, each by itself; a chat runs again
// only its last exchange, ids[0], and never queues a second run behind it.
var heldJobKinds = []struct {
	name        string
	build       func(t *testing.T) *heldJobs
	runsEachJob bool
}{
	{"a document", heldDocumentJobs, true},
	{"a chat", heldChatJobs, false},
	{"a notebook", heldNotebookJobs, true},
}

// newHeldJobs is an editor wired as the composition root wires it over a gatedSaves store, and the
// services it writes through; the caller stores the container and names its blocks (gated).
func newHeldJobs(t *testing.T) (*heldJobs, *services.DocumentService, *services.ChatService, *fakeNotebooks) {
	t.Helper()
	reg := newTestRegistry()
	saves := &gatedSaves{FileStore: newTestStore(t)}
	ds, chats, notebooks := newTestServices(t, reg, saves)
	es := newTestEditorOver(saves, reg, ds, chats, notebooks, 0)
	t.Cleanup(es.Stop)
	hj := &heldJobs{es: es, saves: saves, writes: &saves.gates, gates: map[string]chan struct{}{}, runs: map[string]int{}}
	t.Cleanup(func() {
		for _, id := range hj.ids {
			hj.open(id)
		}
	})
	return hj, ds, chats, notebooks
}

// gated gives uuid's blocks ids the gates their jobs wait on.
func (hj *heldJobs) gated(uuid string, ids [2]string) {
	hj.uuid, hj.ids = uuid, ids
	for _, id := range ids {
		hj.gates[id] = make(chan struct{})
	}
}

// wait is a run of block id's job: it is counted, then waits for the block's gate.
func (hj *heldJobs) wait(id string) {
	hj.mu.Lock()
	hj.runs[id]++
	gate := hj.gates[id]
	hj.mu.Unlock()
	<-gate
}

// open lets every run of block id's job, now and later, go on.
func (hj *heldJobs) open(id string) {
	hj.mu.Lock()
	defer hj.mu.Unlock()
	gate := hj.gates[id]
	if gate == nil {
		return
	}
	select {
	case <-gate:
	default:
		close(gate)
	}
}

// ran is how many times block id's job has run.
func (hj *heldJobs) ran(id string) int {
	hj.mu.Lock()
	defer hj.mu.Unlock()
	return hj.runs[id]
}

// block is block id of the container as the open instance holds it, or as stored when none is open.
func (hj *heldJobs) block(t *testing.T, id string) domain.SieveBlock {
	t.Helper()
	blocks, err := hj.es.Blocks(hj.uuid)
	if err != nil {
		t.Fatalf("Blocks: %v", err)
	}
	for _, b := range blocks {
		if b.ID == id {
			return b
		}
	}
	t.Fatalf("the container holds no block %s", id)
	return domain.SieveBlock{}
}

// stored is block id as the store holds it.
func (hj *heldJobs) stored(t *testing.T, id string) domain.SieveBlock {
	t.Helper()
	c, err := hj.es.stored(hj.uuid)
	if err != nil {
		t.Fatalf("stored: %v", err)
	}
	blocks := c.Blocks()
	if doc, ok := c.(domain.Document); ok {
		if blocks, err = doc.Parse(); err != nil {
			t.Fatalf("Parse: %v", err)
		}
	}
	for _, b := range blocks {
		if b.ID == id {
			return b
		}
	}
	t.Fatalf("the store holds no block %s", id)
	return domain.SieveBlock{}
}

// heldDocumentJobs is a document of two blocks of a kind whose job writes result: landed, each
// failed and waiting to be run again; their jobs can be stopped.
func heldDocumentJobs(t *testing.T) *heldJobs {
	t.Helper()
	hj, ds, _, _ := newHeldJobs(t)
	hj.es.registry.Register(&testRunJobProcessor{
		FencedDeserializer: block.FencedDeserializer{Kind: "gated"},
		describe: func(jctx block.JobContext) *block.ProcessorJob {
			id := jctx.Block.ID
			return &block.ProcessorJob{
				Label: "Waiting…",
				Job:   newStoppableJob(jctx.JobID, func() (any, error) { hj.wait(id); return nil, nil }),
				Apply: func(_ any, b *domain.SieveBlock) {
					b.Attrs["status"], b.Attrs["result"] = string(domain.BlockStatusComplete), "landed"
				},
			}
		},
	})
	doc := newBuffer(t, ds)
	var err error
	if doc, err = ds.Save(doc); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := hj.es.Open(doc.UUID()); err != nil {
		t.Fatalf("Open: %v", err)
	}
	var ids [2]string
	for i := range ids {
		if ids[i], _, err = created(hj.es, doc.UUID(), "gated", map[string]interface{}{"status": string(domain.BlockStatusError)}); err != nil {
			t.Fatalf("creating a block: %v", err)
		}
	}
	hj.es.Close(doc.UUID())
	hj.gated(doc.UUID(), ids)
	hj.landed = func(b domain.SieveBlock) bool { return b.StringAttr("result") == "landed" }
	return hj
}

// heldChatJobs is a chat of two exchanges, each unanswered and failed, whose model answers
// "landed". ids[0] is the later exchange, the one the chat runs again.
func heldChatJobs(t *testing.T) *heldJobs {
	t.Helper()
	hj, ds, chats, _ := newHeldJobs(t)
	answeredBy(t, hj.es.registry, hj.saves, ds, func(ex domain.Exchange, _ string) (string, error) {
		hj.wait(ex.Block)
		return "landed", nil
	})
	c := newChat(t, chats)
	var exchanges []domain.SieveBlock
	for _, q := range []string{"First?", "Second?"} {
		ex := answeredExchange(q, "")
		ex.SetElements(block.AnswerAttr, nil)
		ex.Attrs["status"] = string(domain.BlockStatusError)
		exchanges = append(exchanges, ex)
	}
	c.SetExchanges(exchanges)
	if _, err := chats.Save(c); err != nil {
		t.Fatalf("Save: %v", err)
	}
	hj.gated(c.UUID(), [2]string{exchanges[1].ID, exchanges[0].ID})
	hj.landed = func(b domain.SieveBlock) bool {
		return b.Status() == domain.BlockStatusComplete && fmt.Sprint(answerTexts(b)) == "[landed]"
	}
	return hj
}

// heldNotebookJobs is the notebook storeIdeas stores, whose pages' jobs transcribe them at key k2
// and can be stopped.
func heldNotebookJobs(t *testing.T) *heldJobs {
	t.Helper()
	hj, _, _, notebooks := newHeldJobs(t)
	transcribing(t, hj.es.registry).set(func(f *fakeTranscription) { f.hold, f.stoppable = hj.wait, true })
	hj.writes = &notebooks.gates
	hj.gated(storeIdeas(t, notebooks), [2]string{notebookPage1, notebookPage2})
	hj.landed = func(b domain.SieveBlock) bool { return b.StringAttr(notebook.AttrTranscriptKey) == "k2" }
	return hj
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

// savedFact is one container told as saved: its saved state changed.
type savedFact struct {
	uuid string
}

// heardContainers is what a test subscribes on the editor's event bus to hear what is published of
// its containers. Every update and deletion is one line, in order (lines): the change, with
// " created" on the update that made the container and, when peek is set, a space and what peek
// read of the editor for the container as the update was heard; "deleted {kind}" for a deletion.
// Besides, a save (domain.ChangeContent) is handed to whoever awaits one, through a buffered channel
// that drops a save past what it holds, because a save is published from the debounce timer's
// goroutine and must never block on a reader; any change but content keeps the
// container's uuid, with its name after it once withNames was asked (namings); each DocumentSaveState
// keeps, per document, whether it was dirty (dirtied); and each ChatAnswered keeps its chat (answers).
// Make one with newHeardContainers.
type heardContainers struct {
	peek  func(uuid string) string
	facts chan savedFact
	// naming is whether namings keeps a container's name after its uuid.
	naming   bool
	mu       sync.Mutex
	told     []string
	named    []string
	dirty    map[string][]bool
	answered []string
}

func newHeardContainers() *heardContainers {
	return &heardContainers{facts: make(chan savedFact, 32), dirty: map[string][]bool{}}
}

// withNames is h, keeping each container's name in namings.
func (h *heardContainers) withNames() *heardContainers {
	h.naming = true
	return h
}

func (h *heardContainers) Hear(e domain.Event) {
	switch e := e.(type) {
	case ContainerUpdated:
		h.updated(e)
	case ContainerDeleted:
		h.mu.Lock()
		defer h.mu.Unlock()
		h.told = append(h.told, "deleted "+string(e.Kind))
	case DocumentSaveState:
		h.mu.Lock()
		defer h.mu.Unlock()
		h.dirty[e.UUID] = append(h.dirty[e.UUID], e.Dirty)
	case ChatAnswered:
		h.mu.Lock()
		defer h.mu.Unlock()
		h.answered = append(h.answered, e.UUID)
	}
}

func (h *heardContainers) updated(u ContainerUpdated) {
	line := string(u.Change)
	if u.Created {
		line += " created"
	}
	if h.peek != nil {
		line += " " + h.peek(u.UUID)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.told = append(h.told, line)
	switch u.Change {
	case domain.ChangeContent:
		select {
		case h.facts <- savedFact{uuid: u.UUID}:
		default:
		}
	default:
		named := u.UUID
		if h.naming {
			named += " " + u.Name
		}
		h.named = append(h.named, named)
	}
}

// lines is every update and deletion heard so far, one line each in order.
func (h *heardContainers) lines() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.told)
}

// dirtied is whether document uuid was dirty each time a DocumentSaveState was heard for it, in order.
func (h *heardContainers) dirtied(uuid string) []bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.dirty[uuid])
}

// answers is each chat heard answered so far, in order.
func (h *heardContainers) answers() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.answered)
}

// namings is every container heard updated in another change than its content or its saved state
// so far, in order.
func (h *heardContainers) namings() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.named)
}

// await returns the next save told, or fails the test once within has passed.
func (h *heardContainers) await(t *testing.T, within time.Duration) savedFact {
	t.Helper()
	select {
	case fact := <-h.facts:
		return fact
	case <-time.After(within):
		t.Fatalf("no save announced within %s", within)
		return savedFact{}
	}
}

// created creates a block of kind from attrs at the end of open document uuid, as the page creates
// one (ApplyOp), and answers its id and its serialized attrs.
func created(es EditorService, uuid, kind string, attrs map[string]interface{}) (string, string, error) {
	changes, err := es.ApplyOp(uuid, block.BlockOp{Type: block.OpCreateBlock, Kind: kind, Attrs: attrs})
	if err != nil {
		return "", "", err
	}
	raw, err := changes.Changes[0].rawYaml()
	return changes.Changes[0].Block.ID, raw, err
}

// held reports whether the person holds container uuid open.
func (es *editorService) held(uuid string) bool {
	es.mu.RLock()
	defer es.mu.RUnlock()
	inst := es.instances[uuid]
	return inst != nil && inst.heldByPerson()
}
