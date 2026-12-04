package editor

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store/filestore"
)

// resetRegistry clears the global processor registry and restores the built-in
// prose terminal — the production baseline an editor/codec test starts from.
func resetRegistry() {
	block.ResetRegistry()
	block.RegisterProcessor(&processors.ProseProcessor{})
}

// newTestDocumentService creates a DocumentService backed by a temporary FileStore.
func newTestDocumentService(t *testing.T) (*services.DocumentService, *filestore.FileStore) {
	t.Helper()
	dir := t.TempDir()
	fs, err := filestore.NewFileStore(dir, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}

	ds, err := services.NewDocumentService(fs, block.NewDocumentCodec(block.GlobalRegistry()))
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}

	return ds, fs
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
	notebooks, err := services.NewNotebookService(st, block.NewNotebookCodec())
	if err != nil {
		t.Fatalf("NewNotebookService: %v", err)
	}
	return newTestEditorOver(st, ds, chats, notebooks, debounce)
}

// newTestEditorOver is an editor over the services of one store st, wired as the composition root
// wires it: documents, chats and notebooks are written through their own services, and which
// container a uuid names is services.Containers' answer. debounce is the autosave's; 0 is the
// default.
func newTestEditorOver(st *filestore.FileStore, ds *services.DocumentService, chats *services.ChatService, notebooks *services.NotebookService, debounce time.Duration) *EditorService {
	es := NewEditorService(ds, block.NewDocumentCodec(block.GlobalRegistry()), debounce)
	es.SetChats(chats)
	es.SetNotebooks(notebooks)
	es.SetContainers(services.NewContainers(st, ds, chats, notebooks))
	return es
}

// newTestNotebooks builds the notebook service beside the document service over
// one temporary store, on the production registry baseline.
func newTestNotebooks(t *testing.T) (*services.NotebookService, *services.DocumentService, *filestore.FileStore) {
	t.Helper()
	resetRegistry()
	t.Cleanup(resetRegistry)
	ds, st := newTestDocumentService(t)
	notebooks, err := services.NewNotebookService(st, block.NewNotebookCodec())
	if err != nil {
		t.Fatalf("NewNotebookService: %v", err)
	}
	return notebooks, ds, st
}

// newTestChats builds the chat service over the store the notebook and document
// services share.
func newTestChats(t *testing.T) (*services.ChatService, *services.NotebookService, *services.DocumentService, *filestore.FileStore) {
	t.Helper()
	notebooks, ds, st := newTestNotebooks(t)
	chats, err := services.NewChatService(st, block.NewChatCodec(block.GlobalRegistry()))
	if err != nil {
		t.Fatalf("NewChatService: %v", err)
	}
	return chats, notebooks, ds, st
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
	resetRegistry()
	t.Cleanup(resetRegistry)
	chats, notebooks, ds, fs := newTestChats(t)
	es := newTestEditorOver(fs, ds, chats, notebooks, 0)
	t.Cleanup(es.CloseAll)

	state, err := services.NewStateService(fs, "", nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	// The tier probes the CLI binary on disk, so a stub that is never run stands
	// in for one.
	stub := filepath.Join(t.TempDir(), "stub-ai-cli")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write stub CLI: %v", err)
	}
	settings := domain.DefaultSettings()
	settings.CLI, settings.CLIPath = "claude", stub
	if err := state.SaveSettings(settings); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	prompts, err := ai.NewPromptService(fs)
	if err != nil {
		t.Fatalf("NewPromptService: %v", err)
	}
	endpoint := &answerEndpoint{}
	aiSvc := ai.NewAIService(state, prompts, ds, nil, "")
	aiSvc.SetMCPEndpoint(endpoint)
	aiSvc.SetRunner(modelCLI{endpoint: endpoint, answer: answer})
	block.RegisterProcessor(processors.NewAIBlockProcessor(block.BlockServices{AI: aiSvc, State: state}))

	c, err := chats.Create("")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return es, chats, endpoint, c.UUID()
}

// prose is a question block holding text, as a composer sends it: with no id.
func prose(text string) domain.SieveBlock {
	return domain.SieveBlock{Kind: block.KindProse, Attrs: map[string]interface{}{"content": text}}
}
