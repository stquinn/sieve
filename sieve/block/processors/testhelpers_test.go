package processors

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store/filestore"
)

// newTestRegistry is the registry a test reads blocks through: prose, the
// terminal kind every document parses into, and then processors, registered in
// order.
func newTestRegistry(processors ...block.BlockProcessor) *block.Registry {
	r := block.NewRegistry()
	r.Register(NewProseProcessor(r))
	for _, p := range processors {
		r.Register(p)
	}
	return r
}

// shadowHolding is a document with no uuid holding blocks, read through
// registry.
func shadowHolding(registry *block.Registry, blocks []domain.SieveBlock) *block.ShadowDocument {
	s, err := block.NewShadow("", "", block.NewDocumentCodec(registry), 0, nil)
	if err != nil {
		panic(err)
	}
	s.Blocks = blocks
	return s
}

// openShadow is the document uuid holding body, which must be readable.
func openShadow(t *testing.T, uuid, body string, codec *block.DocumentCodec, debounce time.Duration, onFlush func()) *block.ShadowDocument {
	t.Helper()
	s, err := block.NewShadow(uuid, body, codec, debounce, onFlush)
	if err != nil {
		t.Fatalf("NewShadow: %v", err)
	}
	return s
}

func newTestDocumentService(t *testing.T, registry *block.Registry) (*services.DocumentService, *filestore.FileStore) {
	t.Helper()
	fs, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	ds, err := services.NewDocumentService(fs, block.NewDocumentCodec(registry), nil)
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	return ds, fs
}

// blockIDOfKind returns the id of the first block of the given kind in the open
// shadow. Fixtures are written with readable legacy handles ("co-1", "pr-aaaa")
// but NewShadow upgrades those to UUIDs on load (#75), so a test that needs to
// address a fixture block asks the shadow for its id rather than naming one.
func blockIDOfKind(t *testing.T, shadow *block.ShadowDocument, kind string) string {
	t.Helper()
	for _, b := range shadow.SnapshotBlocks() {
		if b.Kind == kind {
			return b.ID
		}
	}
	t.Fatalf("no %q block in shadow", kind)
	return ""
}

// leafAddress is the absolute address of block id in the document doc: what a
// model is shown for that block.
func leafAddress(doc, id string) string {
	return domain.NewLeafAddress(doc, id).String()
}

// blockMarker is the line opening TARGET entry n of m of the given kind,
// newline-terminated.
func blockMarker(n, m int, kind string) string {
	return "===== BLOCK " + strconv.Itoa(n) + " of " + strconv.Itoa(m) + " \u00b7 " + kind + " =====\n"
}

// targetEntries is a TARGET of the given entries, each already opened by its
// blockMarker: entries are separated by a blank line.
func targetEntries(entries ...string) string {
	return strings.Join(entries, "\n\n")
}

// addressHeader is the ADDRESS header line a context headed by the blocks ids of
// the document doc renders, newline-terminated.
func addressHeader(doc string, ids ...string) string {
	addrs := make([]string, len(ids))
	for i, id := range ids {
		addrs[i] = leafAddress(doc, id)
	}
	return "ADDRESS: " + strings.Join(addrs, ",") + "\n"
}

// documentHeader is the ADDRESS header line of the whole document doc,
// newline-terminated.
func documentHeader(doc string) string {
	return "ADDRESS: " + domain.NewContainerAddress(doc).String() + "\n"
}

// recordingRunner is a CLI runner that runs nothing: it keeps the last run it is
// handed and answers it with a fixed final message.
type recordingRunner struct {
	ai.CLIRunner
	mu   sync.Mutex
	last ai.Run
}

func (r *recordingRunner) Run(run ai.Run, _ ai.ResponseNote) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last = run
	return "the final message", nil
}

// lastRun is the run the runner was last handed.
func (r *recordingRunner) lastRun() ai.Run {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

// newRecordedAI is an AIService over a temporary store, in the smart tier,
// whose CLI runs are kept by the runner it returns and never executed.
func newRecordedAI(t *testing.T) (*ai.AIService, *recordingRunner) {
	t.Helper()
	ds, fs := newTestDocumentService(t, newTestRegistry())
	state, err := services.NewStateService(fs, "", nil, nil)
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
	prompts, err := ai.NewPromptService(fs)
	if err != nil {
		t.Fatalf("NewPromptService: %v", err)
	}
	svc := ai.NewAIService(state, prompts, ds, nil, "")
	runner := &recordingRunner{}
	svc.SetRunner(runner)
	return svc, runner
}
