package requesthandlers

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"sieve/sieve"
	"sieve/sieve/ai"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store/filestore"
)

// newDocumentEndpointServer boots the CHANNEL-LESS document pair over a real
// store, and returns a real note's uuid alongside it — the pair's contract is
// that a note is refused, so a test needs a genuine one to be refused with.
// told receives each time the prompts say an addendum changed, which is the one
// thing a prompt's save tells the workspace.
func newDocumentEndpointServer(t *testing.T) (*httptest.Server, *sieve.ServiceProvider, string, chan struct{}) {
	t.Helper()
	fs, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	rig := newContainerRig(t, fs, 0, nil)
	ds, es := rig.ds, rig.es
	state, err := services.NewStateService(fs, "", nil, nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	prompts, err := ai.NewPromptService(fs)
	if err != nil {
		t.Fatalf("NewPromptService: %v", err)
	}
	sp := &sieve.ServiceProvider{Store: fs, Documents: ds, State: state, Prompts: prompts, Editor: es}

	told := make(chan struct{}, 4)
	prompts.SetEvents(promptsTold(told))
	r := chi.NewRouter()
	(&EditorHandler{ServiceProvider: sp}).RegisterPaths(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	t.Cleanup(es.Stop)

	doc := newBuffer(t, ds)
	doc, err = ds.Save(doc)
	if err != nil {
		t.Fatalf("Save doc: %v", err)
	}
	return srv, sp, doc.UUID(), told
}

// A prompt loads over HTTP because it opens no document channel to load along.
// The answer is the SAME DocumentContent shape the load frame carries, so the
// two transports cannot drift.
func TestDocumentLoad_ServesAPromptsContent(t *testing.T) {
	srv, sp, _, _ := newDocumentEndpointServer(t)
	if err := sp.Prompts.SaveAddendum("ask", "answer the question"); err != nil {
		t.Fatalf("SaveAddendum: %v", err)
	}

	status, body := do(t, "GET", srv.URL+"/api/document/load?uuid=prompt:ask", "", "")
	if status != 200 {
		t.Fatalf("status = %d (%s), want 200", status, body)
	}
	var got struct {
		Body string `json:"body"`
		Mode string `json:"mode"`
		UUID string `json:"uuid"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	if got.Body != "answer the question" {
		t.Errorf("body = %q, want the saved prompt", got.Body)
	}
	// A prompt is fixed markdown: it has no block tree to mount.
	if got.Mode != "markdown" {
		t.Errorf("mode = %q, want markdown", got.Mode)
	}
	if got.UUID != "prompt:ask" {
		t.Errorf("uuid = %q, want prompt:ask", got.UUID)
	}
}

// A NOTE is refused: its document channel is its one way in, and a second door
// would let the editor mount content the live shadow never saw.
func TestDocumentLoad_RefusesANote(t *testing.T) {
	srv, _, uuid, _ := newDocumentEndpointServer(t)

	status, body := do(t, "GET", srv.URL+"/api/document/load?uuid="+uuid, "", "")
	if status != 400 {
		t.Fatalf("status = %d (%s), want 400", status, body)
	}
	if !strings.Contains(body, "channel") {
		t.Errorf("refusal = %q, want it to name the channel that serves notes", body)
	}
}

// A prompt id nothing is stored under — and that no task declares —
// is a 404, not an empty document: the tab has nothing to show and should say so.
func TestDocumentLoad_UnknownPromptIsNotFound(t *testing.T) {
	srv, _, _, _ := newDocumentEndpointServer(t)

	status, body := do(t, "GET", srv.URL+"/api/document/load?uuid=prompt:no-such-prompt", "", "")
	if status != 404 {
		t.Fatalf("status = %d (%s), want 404", status, body)
	}
}

// The write half refuses a note for the sharper reason: the note's live shadow
// is the authority on its content, so this write would land behind the shadow's
// back and be reverted by its next flush. The bytes on disk must be untouched.
func TestDocumentSave_RefusesANoteAndLeavesItAlone(t *testing.T) {
	srv, sp, uuid, _ := newDocumentEndpointServer(t)

	doc, err := sp.Documents.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("LoadByUUID: %v", err)
	}
	doc.SetBody([]byte("what the shadow holds"))
	if _, err := sp.Documents.Save(doc); err != nil {
		t.Fatalf("Save: %v", err)
	}

	status, body := do(t, "POST", srv.URL+"/api/document/save?uuid="+uuid,
		"application/json", `{"body":"written behind the shadow's back","mode":"markdown"}`)
	if status != 400 {
		t.Fatalf("status = %d (%s), want 400", status, body)
	}

	after, err := sp.Documents.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("LoadByUUID after: %v", err)
	}
	if string(after.Body()) != "what the shadow holds" {
		t.Errorf("the refused save still reached disk: %q", string(after.Body()))
	}
}

// The pair round-trips: what save writes, load reads back.
func TestDocumentSave_WritesAPromptTheLoadHalfReadsBack(t *testing.T) {
	srv, _, _, _ := newDocumentEndpointServer(t)

	status, body := do(t, "POST", srv.URL+"/api/document/save?uuid=prompt:ask",
		"application/json", `{"body":"a new instruction","mode":"markdown"}`)
	if status != 200 {
		t.Fatalf("save status = %d (%s), want 200", status, body)
	}

	status, body = do(t, "GET", srv.URL+"/api/document/load?uuid=prompt:ask", "", "")
	if status != 200 {
		t.Fatalf("load status = %d (%s), want 200", status, body)
	}
	if !strings.Contains(body, "a new instruction") {
		t.Errorf("load did not read back the saved prompt: %q", body)
	}

	// Saving empty text removes the addendum, so the task opens empty: its
	// brief is not what the dialog edits.
	if status, body = do(t, "POST", srv.URL+"/api/document/save?uuid=prompt:ask",
		"application/json", `{"body":"  \n","mode":"markdown"}`); status != 200 {
		t.Fatalf("empty save status = %d (%s), want 200", status, body)
	}
	status, body = do(t, "GET", srv.URL+"/api/document/load?uuid=prompt:ask", "", "")
	if status != 200 || !strings.Contains(body, `"body":""`) {
		t.Errorf("load after an empty save = %d %q, want 200 and an empty body", status, body)
	}
}

// A PROMPT's save is answered to the client that asked and tells the workspace
// the prompt library changed. No container frame follows it: a prompt is no
// stored container. The version it answers is 0, which is what a container that
// keeps no version history has.
func TestDocumentSave_APromptSaveIsAnsweredAndTellsThePromptLibrary(t *testing.T) {
	srv, _, _, told := newDocumentEndpointServer(t)

	status, body := do(t, "POST", srv.URL+"/api/document/save?uuid=prompt:ask",
		"application/json", `{"body":"a new instruction","mode":"markdown"}`)
	if status != 200 {
		t.Fatalf("save status = %d (%s), want 200", status, body)
	}
	if !strings.Contains(body, `"version":0`) {
		t.Errorf("answered %q, want version 0", body)
	}
	select {
	case <-told:
	default:
		t.Fatal("a successful prompt save told nobody the prompt library changed")
	}
}

// A REFUSED save tells nothing, for the reason every failed write does: nothing
// is on disk that was not there before.
func TestDocumentSave_ARefusedNoteTellsNothing(t *testing.T) {
	srv, _, uuid, told := newDocumentEndpointServer(t)

	if status, _ := do(t, "POST", srv.URL+"/api/document/save?uuid="+uuid,
		"application/json", `{"body":"nope","mode":"markdown"}`); status == 200 {
		t.Fatalf("a note must not save here, got 200")
	}
	select {
	case <-told:
		t.Fatal("a refused save told the workspace something changed")
	default:
	}
}

// promptsTold is an ai.PromptEvents that sends on itself each change it hears.
type promptsTold chan struct{}

func (p promptsTold) PromptsChanged() { p <- struct{}{} }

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
