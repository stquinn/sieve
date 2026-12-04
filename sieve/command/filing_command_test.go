package command

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store/filestore"
)

// recordingFiler records which filing verb ran, for which document.
type recordingFiler struct {
	calls chan string
}

func newRecordingFiler() *recordingFiler { return &recordingFiler{calls: make(chan string, 4)} }

func (f *recordingFiler) FileDocument(id string)   { f.calls <- "file:" + id }
func (f *recordingFiler) UpdateMetadata(id string) { f.calls <- "metadata:" + id }
func (f *recordingFiler) KeepAndFile(uuid string)  { f.calls <- "keep:" + uuid }

func (f *recordingFiler) awaited(t *testing.T) string {
	t.Helper()
	select {
	case call := <-f.calls:
		return call
	case <-time.After(2 * time.Second):
		t.Fatal("the filer was never asked to do anything")
		return ""
	}
}

// filingDocs builds a real document service over a temp store.
func filingDocs(t *testing.T) *services.DocumentService {
	t.Helper()
	fs, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	docs, err := services.NewDocumentService(fs, unparsedFormat{})
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	return docs
}

// keepAndFileWithoutInvalidator adapts /keep-and-file to the shape the other two
// verbs have. Filing is what this case is about; the invalidation has its own.
func keepAndFileWithoutInvalidator(filer DocumentFiler, docs *services.DocumentService) *FilingCommand {
	return NewKeepAndFileCommand(filer, docs, nil)
}

// recordingInvalidator records that the note tree was declared stale.
type recordingInvalidator struct{ calls chan struct{} }

func newRecordingInvalidator() *recordingInvalidator {
	return &recordingInvalidator{calls: make(chan struct{}, 4)}
}

func (r *recordingInvalidator) NotesChanged() { r.calls <- struct{}{} }

// contextFor builds the invocation context a lens authors for an open document.
func contextFor(uuid string) Context {
	raw, _ := json.Marshal(map[string]string{"docUuid": uuid})
	return NewContext(raw, nil, nil)
}

// Each filing verb dispatches to its own EditorService call, naming the
// document the invocation came from — the id the retired endpoints took in
// their path.
func TestFilingCommands_EachVerbAsksItsOwnFilingCall(t *testing.T) {
	docs := filingDocs(t)
	doc, err := docs.New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	doc, _ = docs.Save(doc)

	for _, verb := range []struct {
		build func(DocumentFiler, *services.DocumentService) *FilingCommand
		want  string
	}{
		{NewFileCommand, "file:"},
		{keepAndFileWithoutInvalidator, "keep:"},
	} {
		filer := newRecordingFiler()
		cmd := verb.build(filer, docs)
		t.Run(cmd.Name(), func(t *testing.T) {
			r := testRegistry(t)
			r.Register(cmd)

			emit, ch := collector()
			r.Dispatch(cmd.Name(), FamilyAI, "", contextFor(doc.UUID()), "c-"+cmd.Name(), emit)

			if first := <-ch; first.Status != StatusPending {
				t.Fatalf("first outcome = %v, want PENDING", first)
			}
			if got := filer.awaited(t); got != verb.want+doc.UUID() {
				t.Errorf("filer call = %q, want %q", got, verb.want+doc.UUID())
			}
			// No result block: filing shows up as the moved document and the job,
			// never as something inserted where the user is reading.
			last := <-ch
			if last.Status != StatusComplete || last.Block != nil {
				t.Errorf("terminal outcome = %+v, want COMPLETE with no block", last)
			}
		})
	}
}

// /keep-and-file writes user_intent BEFORE it files: the intent is user-owned,
// and this command is the explicit user action that means "keep".
func TestKeepAndFile_WritesTheUserOwnedIntent(t *testing.T) {
	docs := filingDocs(t)
	doc, _ := docs.New()
	doc, _ = docs.Save(doc)

	filer := newRecordingFiler()
	r := testRegistry(t)
	r.Register(NewKeepAndFileCommand(filer, docs, nil))

	emit, ch := collector()
	r.Dispatch("keep-and-file", FamilyAI, "", contextFor(doc.UUID()), "c-keep", emit)
	<-ch // PENDING
	filer.awaited(t)
	<-ch // COMPLETE

	kept, err := docs.LoadByUUID(doc.UUID())
	if err != nil {
		t.Fatalf("LoadByUUID: %v", err)
	}
	intent := kept.Meta().UserIntent()
	if intent == nil || *intent != "keep" {
		t.Errorf("user_intent = %v, want keep", intent)
	}
}

// The intent write is synchronous and visible in the sidebar, so /keep-and-file
// declares the note tree stale at that moment rather than leaving it to the file
// watcher's debounce.
func TestKeepAndFile_InvalidatesTheNotesImmediately(t *testing.T) {
	docs := filingDocs(t)
	doc, _ := docs.New()
	doc, _ = docs.Save(doc)

	notes := newRecordingInvalidator()
	filer := newRecordingFiler()
	r := testRegistry(t)
	r.Register(NewKeepAndFileCommand(filer, docs, notes))

	emit, ch := collector()
	r.Dispatch("keep-and-file", FamilyAI, "", contextFor(doc.UUID()), "c-keep", emit)
	<-ch // PENDING
	filer.awaited(t)
	<-ch // COMPLETE

	select {
	case <-notes.calls:
	case <-time.After(2 * time.Second):
		t.Fatal("the note tree was never declared stale")
	}
}

// Build refuses what the retired endpoints refused with a 404: an invocation
// with no document, and one naming a document that is gone. The refusal is the
// command's own ERROR outcome — no job is ever submitted.
func TestFilingCommands_RefuseAnInvocationWithNoLivingDocument(t *testing.T) {
	docs := filingDocs(t)
	filer := newRecordingFiler()

	for _, refusal := range []struct {
		name string
		ctx  Context
		want string
	}{
		{"no document", NewContext(nil, nil, nil), "carried none"},
		{"unknown document", contextFor("not-a-uuid"), "not found"},
	} {
		t.Run(refusal.name, func(t *testing.T) {
			r := testRegistry(t)
			r.Register(NewFileCommand(filer, docs))

			emit, ch := collector()
			r.Dispatch("file", FamilyAI, "", refusal.ctx, "c-x", emit)

			out := <-ch
			if out.Status != StatusError || !strings.Contains(out.Err, refusal.want) {
				t.Fatalf("outcome = %+v, want ERROR mentioning %q", out, refusal.want)
			}
			select {
			case call := <-filer.calls:
				t.Errorf("a refused invocation still filed: %q", call)
			case <-time.After(200 * time.Millisecond):
			}
		})
	}
}

type recordingNamer struct {
	named []string
}

func (r *recordingNamer) NameNow(ctx context.Context, uuid string) error {
	r.named = append(r.named, uuid)
	return nil
}

func (r *recordingNamer) Refusal(err error) string {
	return "refusal"
}

func TestMetadataCommand_NamesEachRegisteredKindAndRefusesKindWithNone(t *testing.T) {
	baseNodes := map[string]domain.NodeDescriptor{
		"sieve://doc-1": {
			URI:  "sieve://doc-1",
			ID:   "doc-1",
			Kind: string(domain.KindNote),
		},
		"sieve://chat-1": {
			URI:  "sieve://chat-1",
			ID:   "chat-1",
			Kind: domain.ChatKind,
		},
		"sieve://note-1": {
			URI:  "sieve://note-1",
			ID:   "note-1",
			Kind: "digital-note",
		},
		"sieve://019a0000-0000-7000-8000-0000000000aa": {
			URI:  "sieve://019a0000-0000-7000-8000-0000000000aa",
			ID:   "019a0000-0000-7000-8000-0000000000aa",
			Kind: "digital-note",
		},
		"sieve://019a0000-0000-7000-8000-0000000000aa/019a0000-0000-7000-8000-000000000011": {
			URI:  "sieve://019a0000-0000-7000-8000-0000000000aa/019a0000-0000-7000-8000-000000000011",
			ID:   "019a0000-0000-7000-8000-000000000011",
			Kind: "ink-page",
		},
		"sieve://block-1": {
			URI:  "sieve://block-1",
			ID:   "block-1",
			Kind: "code",
		},
	}

	tests := []struct {
		name        string
		ctx         Context
		resolverErr error
		wantNamer   string
		wantNamed   string
		wantErr     string
	}{
		{
			name:      "note",
			ctx:       Context{DocUUID: "doc-1"},
			wantNamer: string(domain.KindNote),
			wantNamed: "doc-1",
		},
		{
			name:      "chat",
			ctx:       Context{DocUUID: "chat-1"},
			wantNamer: domain.ChatKind,
			wantNamed: "chat-1",
		},
		{
			name:      "digital-note",
			ctx:       Context{DocUUID: "note-1"},
			wantNamer: "digital-note",
			wantNamed: "note-1",
		},
		{
			name:      "a digital-note's page names the note",
			ctx:       Context{DocUUID: "019a0000-0000-7000-8000-0000000000aa", Address: "sieve://019a0000-0000-7000-8000-0000000000aa/019a0000-0000-7000-8000-000000000011"},
			wantNamer: "digital-note",
			wantNamed: "019a0000-0000-7000-8000-0000000000aa",
		},
		{
			name:    "a kind with no namer",
			ctx:     Context{DocUUID: "block-1"},
			wantErr: "/metadata: this has nothing to name",
		},
		{
			name:    "no container carried",
			ctx:     Context{},
			wantErr: "carried none",
		},
		{
			name:    "unknown or deleted container",
			ctx:     Context{DocUUID: "deleted-doc"},
			wantErr: "/metadata: this has nothing to name",
		},
		{
			name:    "malformed address",
			ctx:     Context{Address: "invalid://bad-address"},
			wantErr: "invalid address",
		},
		{
			name:        "resolver error other than ErrNodeNotFound is passed through",
			ctx:         Context{DocUUID: "doc-1"},
			resolverErr: errors.New("disk I/O failure"),
			wantErr:     "disk I/O failure",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			docNamer := &recordingNamer{}
			chatNamer := &recordingNamer{}
			digitalNoteNamer := &recordingNamer{}

			namers := map[string]domain.ContainerNamer{
				string(domain.KindNote): docNamer,
				domain.ChatKind:         chatNamer,
				"digital-note":          digitalNoteNamer,
			}

			resolver := &stubNodeResolver{
				nodes: baseNodes,
				err:   tc.resolverErr,
			}

			cmd := NewMetadataCommand(namers, resolver)
			job, err := cmd.Build("", tc.ctx)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("Build() succeeded, want error containing %q", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Build() error = %q, want error containing %q", err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Build() unexpected error: %v", err)
			}
			if _, err := job.Work(); err != nil {
				t.Fatalf("Work() unexpected error: %v", err)
			}

			var recorded []string
			switch tc.wantNamer {
			case string(domain.KindNote):
				recorded = docNamer.named
			case domain.ChatKind:
				recorded = chatNamer.named
			case "digital-note":
				recorded = digitalNoteNamer.named
			default:
				t.Fatalf("unexpected wantNamer %q", tc.wantNamer)
			}

			if len(recorded) != 1 || recorded[0] != tc.wantNamed {
				t.Errorf("namer %q got %v, want [%q]", tc.wantNamer, recorded, tc.wantNamed)
			}
		})
	}
}

// unparsedFormat is the document format of a test that reads no document's
// blocks: it parses nothing, so a document read for its blocks holds none.
type unparsedFormat struct{}

func (unparsedFormat) Deserialize(string) ([]domain.SieveBlock, error) {
	return nil, errors.New("unparsedFormat: this test reads no document's blocks")
}
