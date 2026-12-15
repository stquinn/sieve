package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/ink"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// resetRegistry clears the global processor registry and restores the built-in
// prose terminal — the production baseline an editor/codec test starts from.
func resetRegistry() {
	block.ResetRegistry()
	block.RegisterProcessor(&processors.ProseProcessor{})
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

// newTestDocumentService creates a DocumentService backed by a temporary FileStore.
func newTestDocumentService(t *testing.T) (*services.DocumentService, *filestore.FileStore) {
	t.Helper()
	fs := newTestStore(t)
	ds, err := services.NewDocumentService(fs, block.NewDocumentCodec(block.GlobalRegistry()))
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	return ds, fs
}

// newTestServices builds the document, chat and notebook services over st, as the composition
// root builds them.
func newTestServices(t *testing.T, st store.Store) (*services.DocumentService, *services.ChatService, notebook.NotebookService) {
	t.Helper()
	ds, err := services.NewDocumentService(st, block.NewDocumentCodec(block.GlobalRegistry()))
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	chats, err := services.NewChatService(st, block.NewChatCodec(block.GlobalRegistry()))
	if err != nil {
		t.Fatalf("NewChatService: %v", err)
	}
	notebooks := notebooksOver(t, st)
	return ds, chats, notebooks
}

// newTestEditor is an editor over the store st and its document service ds, wired as the
// composition root wires it to open every kind of container st holds (newTestEditorOver), over a
// chat and a notebook service of its own. debounce is the autosave's; 0 is the default.
func newTestEditor(t *testing.T, ds *services.DocumentService, st *filestore.FileStore, debounce time.Duration) *EditorService {
	t.Helper()
	chats, err := services.NewChatService(st, block.NewChatCodec(block.GlobalRegistry()))
	if err != nil {
		t.Fatalf("NewChatService: %v", err)
	}
	notebooks := notebooksOver(t, st)
	return newTestEditorOver(st, ds, chats, notebooks, debounce)
}

// newTestEditorOver is an editor over the services of one store st, wired as the composition root
// wires it: documents, chats and notebooks are written through their own services, and which
// container a uuid names is services.Containers' answer. It keeps no session's tabs. debounce is
// the autosave's; 0 is the default.
func newTestEditorOver(st store.Store, ds *services.DocumentService, chats *services.ChatService, notebooks notebook.NotebookService, debounce time.Duration) *EditorService {
	es := NewEditorService(ds, nil, block.NewDocumentCodec(block.GlobalRegistry()), debounce)
	es.SetChats(chats)
	es.SetNotebooks(notebooks)
	es.SetContainers(services.NewContainers(st, map[string]services.ContainerService{store.TypeDocument: ds, store.TypeChat: chats, store.TypeNotebook: notebooks}))
	return es
}

// notebooksOver is the notebook service over st, syncing through an ink service never started.
func notebooksOver(t testing.TB, st store.Store) notebook.NotebookService {
	t.Helper()
	notebooks, err := notebook.NewNotebookService(st, block.NewNotebookCodec(), ink.NewInkService(nil, nil), nil, nil,
		notebook.NewNoteStaging(t.TempDir()), nil)
	if err != nil {
		t.Fatalf("NewNotebookService: %v", err)
	}
	return notebooks
}

// newTestEngine is a job engine reporting to tracker, its pools sized as NewJobEngine sizes them,
// stopped when the test ends.
func newTestEngine(t *testing.T, sizes map[string]int, defaultN int, tracker *services.JobTracker) *services.JobEngine {
	t.Helper()
	engine := services.NewJobEngine(sizes, defaultN, tracker)
	t.Cleanup(engine.Stop)
	return engine
}

// newTestNotebooks builds the notebook service beside the document service over
// one temporary store, on the production registry baseline.
func newTestNotebooks(t *testing.T) (notebook.NotebookService, *services.DocumentService, *filestore.FileStore) {
	t.Helper()
	resetRegistry()
	t.Cleanup(resetRegistry)
	ds, st := newTestDocumentService(t)
	notebooks := notebooksOver(t, st)
	return notebooks, ds, st
}

// newTestChats builds the chat, notebook and document services over one temporary store, on the
// production registry baseline.
func newTestChats(t *testing.T) (*services.ChatService, notebook.NotebookService, *services.DocumentService, *filestore.FileStore) {
	t.Helper()
	resetRegistry()
	t.Cleanup(resetRegistry)
	fs := newTestStore(t)
	ds, chats, notebooks := newTestServices(t, fs)
	return chats, notebooks, ds, fs
}

// answeredExchange is a completed ai-block whose question and answer are each one
// prose element.
func answeredExchange(question, answer string) domain.SieveBlock {
	b := domain.NewSieveBlock(block.KindAIBlock, "", map[string]interface{}{"status": block.BlockStatusComplete})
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
}

func (e *answerEndpoint) EndpointFor(ex domain.Exchange, _ bool) (string, string, []string, string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ex, e.written = ex, 0
	return "http://127.0.0.1:1/mcp", "run-token", []string{"add_to_answer"}, ""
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
// any earlier answer.
func (e *answerEndpoint) write(es *EditorService, text string) error {
	e.mu.Lock()
	ex, first := e.ex, e.written == 0
	e.mu.Unlock()
	if err := es.AppendToAnswer(ex, domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": text}), first); err != nil {
		return err
	}
	e.mu.Lock()
	e.written++
	e.mu.Unlock()
	return nil
}

// modelCLI is a CLI runner standing in for a model: each run is the function,
// handed the exchange it answers, and its result the run's final message.
type modelCLI struct {
	endpoint *answerEndpoint
	answer   func(ex domain.Exchange, input string) (string, error)
}

func (m modelCLI) Run(run ai.Run, _ ai.ResponseNote) (string, error) {
	return m.answer(m.endpoint.exchange(), run.Prompt.Input())
}

// newChatEditor builds an editor that opens chats, wired as the composition root
// wires it, over one new chat it answers the uuid of. An exchange's job runs the
// real ai-block processor and AIService in the smart tier, its CLI run being
// answer, handed the exchange and the prompt's input; with no engine wired, WaitForJobs waits for the run.
func newChatEditor(t *testing.T, answer func(ex domain.Exchange, input string) (string, error)) (*EditorService, *services.ChatService, *answerEndpoint, string) {
	t.Helper()
	chats, notebooks, ds, fs := newTestChats(t)
	es := newTestEditorOver(fs, ds, chats, notebooks, 0)
	t.Cleanup(es.CloseAll)
	endpoint := answeredBy(t, fs, ds, answer)

	c, err := chats.New(domain.ChatKind)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return es, chats, endpoint, c.UUID()
}

// answeredBy registers the real ai-block processor and AIService, in the smart tier over st and
// ds, as the composition root wires them: an exchange's CLI run is answer, handed the exchange and
// the prompt's input. It returns the stand-in for the Sieve MCP each run is handed.
func answeredBy(t *testing.T, st store.Store, ds *services.DocumentService, answer func(ex domain.Exchange, input string) (string, error)) *answerEndpoint {
	t.Helper()
	state, err := services.NewStateService(st, "", nil)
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
	aiSvc.SetRunner(modelCLI{endpoint: endpoint, answer: answer})
	block.RegisterProcessor(processors.NewAIBlockProcessor(block.BlockServices{AI: aiSvc, State: state}))
	return endpoint
}

// prose is a question block holding text, as a composer sends it: with no id.
func prose(text string) domain.SieveBlock {
	return domain.SieveBlock{Kind: block.KindProse, Attrs: map[string]interface{}{"content": text}}
}

// gatedSaves is a store whose next Save of the storable keyed by an armed uuid waits, before it
// writes, until the test lets it go on (saveGate). It counts the loads of that uuid made while the
// save waits or writes.
type gatedSaves struct {
	*filestore.FileStore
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

// arm holds the next Save of the storable keyed uuid.
func (g *gatedSaves) arm(uuid string) saveGate {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.armed = uuid
	g.gate = saveGate{reached: make(chan struct{}), proceed: make(chan struct{})}
	return g.gate
}

func (g *gatedSaves) Save(s store.Storable) (store.Storable, error) {
	g.mu.Lock()
	held, gate := g.armed != "" && s.Key() == g.armed, g.gate
	if held {
		g.armed, g.saving = "", s.Key()
	}
	g.mu.Unlock()
	if !held {
		return g.FileStore.Save(s)
	}
	close(gate.reached)
	<-gate.proceed
	saved, err := g.FileStore.Save(s)
	g.mu.Lock()
	g.saving = ""
	g.mu.Unlock()
	return saved, err
}

func (g *gatedSaves) LoadByUUID(uuid string) (store.Storable, error) {
	g.mu.Lock()
	if uuid == g.saving {
		g.overlapped++
	}
	g.mu.Unlock()
	return g.FileStore.LoadByUUID(uuid)
}

// loadsOverlapped is how many loads of a held save's uuid were made before it had written.
func (g *gatedSaves) loadsOverlapped() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.overlapped
}

// waitingOrDone yields until another goroutine waits on the turns of uuid (EditorService.lifecycles)
// beside the one taking its turn, or until done is closed.
func waitingOrDone(es *EditorService, uuid string, done <-chan struct{}) {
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
// dispatched it, and its store holds a save when armed (gatedSaves).
type heldJobs struct {
	es    *EditorService
	saves *gatedSaves
	uuid  string
	ids   [2]string
	// landed reports whether blk holds what its job writes.
	landed func(blk domain.SieveBlock) bool

	mu    sync.Mutex
	gates map[string]chan struct{}
	runs  map[string]int
}

// heldJobKinds are the kinds of container whose blocks have jobs, each built as a heldJobs.
var heldJobKinds = []struct {
	name  string
	build func(t *testing.T) *heldJobs
}{
	{"a document", heldDocumentJobs},
	{"a chat", heldChatJobs},
	{"a notebook", heldNotebookJobs},
}

// newHeldJobs is an editor wired as the composition root wires it over a gatedSaves store, and the
// services it writes through; the caller stores the container and names its blocks (gated).
func newHeldJobs(t *testing.T) (*heldJobs, *services.DocumentService, *services.ChatService, notebook.NotebookService) {
	t.Helper()
	resetRegistry()
	t.Cleanup(resetRegistry)
	saves := &gatedSaves{FileStore: newTestStore(t)}
	ds, chats, notebooks := newTestServices(t, saves)
	es := newTestEditorOver(saves, ds, chats, notebooks, 0)
	notebooks.SetChangeListener(es)
	t.Cleanup(es.CloseAll)
	hj := &heldJobs{es: es, saves: saves, gates: map[string]chan struct{}{}, runs: map[string]int{}}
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

// block is block id of the container as the open session holds it, or as stored when none is open.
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
// failed and waiting to be run again.
func heldDocumentJobs(t *testing.T) *heldJobs {
	t.Helper()
	hj, ds, _, _ := newHeldJobs(t)
	block.RegisterProcessor(&testRunJobProcessor{
		FencedDeserializer: block.FencedDeserializer{Kind: "gated"},
		describe: func(jctx block.JobContext) *block.ProcessorJob {
			id := jctx.Block.ID
			return &block.ProcessorJob{
				Label: "Waiting…",
				Work:  func() (any, error) { hj.wait(id); return nil, nil },
				Apply: func(_ any, b *domain.SieveBlock) {
					b.Attrs["status"], b.Attrs["result"] = block.BlockStatusComplete, "landed"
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
		if ids[i], _, err = hj.es.CreateBlock(doc.UUID(), "gated", map[string]interface{}{"status": block.BlockStatusError}, block.AppendIndex); err != nil {
			t.Fatalf("CreateBlock: %v", err)
		}
	}
	hj.es.Close(doc.UUID())
	hj.gated(doc.UUID(), ids)
	hj.landed = func(b domain.SieveBlock) bool { return b.StringAttr("result") == "landed" }
	return hj
}

// heldChatJobs is a chat of two exchanges, each unanswered and failed, whose model answers
// "landed".
func heldChatJobs(t *testing.T) *heldJobs {
	t.Helper()
	hj, ds, chats, _ := newHeldJobs(t)
	answeredBy(t, hj.saves, ds, func(ex domain.Exchange, _ string) (string, error) {
		hj.wait(ex.Block)
		return "landed", nil
	})
	c := newChat(t, chats)
	var exchanges []domain.SieveBlock
	for _, q := range []string{"First?", "Second?"} {
		ex := answeredExchange(q, "")
		ex.SetElements(block.AnswerAttr, nil)
		ex.Attrs["status"] = block.BlockStatusError
		exchanges = append(exchanges, ex)
	}
	c.SetExchanges(exchanges)
	if _, err := chats.Save(c); err != nil {
		t.Fatalf("Save: %v", err)
	}
	hj.gated(c.UUID(), [2]string{exchanges[0].ID, exchanges[1].ID})
	hj.landed = func(b domain.SieveBlock) bool {
		return b.Status() == block.BlockStatusComplete && fmt.Sprint(answerTexts(b)) == "[landed]"
	}
	return hj
}

// heldNotebookJobs is the notebook storeIdeas stores, whose pages' jobs transcribe them at key k2.
func heldNotebookJobs(t *testing.T) *heldJobs {
	t.Helper()
	hj, _, _, notebooks := newHeldJobs(t)
	transcribing(t).set(func(f *fakeTranscription) { f.hold = hj.wait })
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
