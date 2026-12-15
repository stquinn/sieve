package sieve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/command"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/ink/link"
	"sieve/sieve/notebook"
	"sieve/sieve/protocol"
	"sieve/sieve/services"
	"sieve/store/filestore"
)

// The wire's published feature vocabulary and the producers the composition
// root registers are two halves of one fact, written in two places: the client
// names a feature with a generated constant, and the engine answers a control
// frame only for a word something registered. Neither half can see the other, so
// this is what makes drift between them loud.
//
// A word published and not registered is a switch that refuses every frame it is
// given. A producer registered and not published leaves the client naming it
// with a string literal, which is exactly how a wire stops matching its registry.
func TestServiceProvider_PublishesEveryFeatureItRegisters(t *testing.T) {
	s := registrationReady(t)
	s.RegisterInspectors(services.NewSpellService(nil))

	published := append([]string(nil), protocol.NewRegistry().Features()...)
	sort.Strings(published)
	registered := s.Inspection.Features()

	if !reflect.DeepEqual(registered, published) {
		t.Errorf("features\n registered: %v\n  published: %v", registered, published)
	}
}

// registrationReady is a provider carrying exactly what RegisterInspectors
// requires: the engine to register into, and the editor whose open documents a
// document-scoped producer reads and writes.
func registrationReady(t *testing.T) *ServiceProvider {
	t.Helper()
	fs, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	documents, err := services.NewDocumentService(fs, block.NewDocumentCodec(block.GlobalRegistry()))
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	s := &ServiceProvider{Store: fs, Documents: documents}
	s.Editor = editor.NewEditorService(documents, nil, block.NewDocumentCodec(block.GlobalRegistry()), 0)
	t.Cleanup(s.Editor.CloseAll)
	s.Inspection = editor.NewInspectionEngine(s.Editor)
	return s
}

// The notebooks' two reconciles never run at the same time: the engine the provider sizes runs one
// job of their category at a time.
func TestServiceProvider_TheReconcilesNeverRunAtTheSameTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &ServiceProvider{}
		engine := services.NewJobEngine(s.workerPools(domain.Settings{}), defaultWorkers, nil)
		t.Cleanup(engine.Stop)
		release := make(chan struct{})
		var running, most atomic.Int32
		for _, label := range []string{"page logs", "transcripts"} {
			engine.Submit(services.JobDescriptor{Category: notebook.ReconcileJobCategory, Meta: domain.JobInfo{JobID: label, Label: label},
				Work: func() (any, error) {
					now := running.Add(1)
					if now > most.Load() {
						most.Store(now)
					}
					<-release
					running.Add(-1)
					return nil, nil
				}})
		}
		synctest.Wait()
		close(release)
		synctest.Wait()
		if got := most.Load(); got != 1 {
			t.Errorf("%d reconciles ran at once, want 1", got)
		}
	})
}

// A Live view lasts one run, so a tab of one saved by an earlier run is gone once a provider is
// built over the store again, and every other tab stays as it was.
func TestServiceProvider_InitClosesAnEarlierRunsLiveTabs(t *testing.T) {
	dir := t.TempDir()
	fs, err := filestore.NewFileStore(dir, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	state, err := services.NewStateService(fs, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.UpdateSession(func(session *domain.Session) {
		session.Tabs = []domain.Tab{{ID: "a-note", Kind: "note"}, {ID: "an-old-live-view", Kind: string(notebook.KindLive)}, {ID: "code", Kind: "code"}}
		session.ActiveIdx = 1
	}); err != nil {
		t.Fatal(err)
	}

	s := &ServiceProvider{Jobs: services.NewJobTracker()}
	s.Init(fs, dir, nil)
	t.Cleanup(s.Editor.CloseAll)
	resetRegistryWithProse(t)
	tabs := s.State.LoadSession().Tabs
	if len(tabs) != 2 || tabs[0].ID != "a-note" || tabs[1].ID != "code" {
		t.Errorf("tabs %+v, want the Live tab gone and the rest kept", tabs)
	}
	if node, err := s.Nodes.Resolve(domain.NewContainerAddress(s.Ink.LiveView().UUID())); !errors.Is(err, domain.ErrNodeNotFound) {
		t.Errorf("a Live view nothing is live in resolved: %+v, %v", node, err)
	}
}

// stillOffered is the notebook.NotebookSessions of a tablet that offers every notebook: it refuses
// each delete as notebook.InkService refuses one its tablet still offers.
type stillOffered struct{}

func (stillOffered) Rename(_ string, write func() (*domain.Notebook, error)) (*domain.Notebook, error) {
	return write()
}

func (stillOffered) Delete(uuid string, _ func() error) error {
	return fmt.Errorf("%w: %s", notebook.ErrStillOffered, uuid)
}

// The bound editor Init wires renames and deletes a container of every kind through the service
// that owns the kind, which applies its rules: a rename takes each tab of the container with it, and
// what the service refuses (a blank document name, a notebook's name too long for its tablet, a
// diary's name) renames neither the container nor its tab; a delete the notebook's sessions refuse
// (a notebook its tablet still offers) removes nothing. A chat is named now by the chats' namer,
// which with no AI configured refuses in its own words.
func TestServiceProvider_TheBoundEditorActsThroughTheServiceOfEachKind(t *testing.T) {
	dir := t.TempDir()
	fs, err := filestore.NewFileStore(dir, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	s := &ServiceProvider{Jobs: services.NewJobTracker()}
	bound := s.Bound()
	s.Init(fs, dir, nil)
	t.Cleanup(s.Editor.CloseAll)
	resetRegistryWithProse(t)

	made := func(kind domain.ContainerKind) func(t *testing.T) string {
		return func(t *testing.T) string {
			c, err := bound.Editor.NewContainer(kind)
			if err != nil {
				t.Fatalf("NewContainer: %v", err)
			}
			return c.UUID()
		}
	}
	filed := func(t *testing.T) string {
		note, err := s.Documents.File(made(domain.KindBuffer)(t))
		if err != nil {
			t.Fatalf("File: %v", err)
		}
		return note.UUID()
	}
	synced := func(props map[string][]string) func(t *testing.T) string {
		return func(t *testing.T) string {
			nb, err := s.Notebooks.Create(func(string) map[string]string {
				return domain.NotebookFacts{Title: "November", Properties: props}.Meta()
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			return nb.UUID()
		}
	}
	for _, tc := range []struct {
		name     string
		make     func(t *testing.T) string
		to       string
		refused  error
		sessions notebook.NotebookSessions
		kept     error
	}{
		{"a buffer", made(domain.KindBuffer), "Trips", nil, nil, nil},
		{"a buffer named blank", made(domain.KindBuffer), " ", services.ErrBlankDocumentName, nil, nil},
		{"a note", filed, "Trips", nil, nil, nil},
		{"a chat", made(domain.ChatKind), "Trips", nil, nil, nil},
		{"a notebook", synced(nil), "Trips", nil, nil, nil},
		{"a notebook named past its tablet's limit", synced(nil), strings.Repeat("n", notebook.MaxNotebookNameBytes+1), notebook.ErrNotebookNameTooLong, nil, nil},
		{"a diary", synced(map[string][]string{"type": {"diary"}}), "Trips", notebook.ErrNotebookNamedByTablet, nil, nil},
		{"a notebook its tablet still offers", synced(nil), "Trips", nil, stillOffered{}, notebook.ErrStillOffered},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.sessions != nil {
				s.Notebooks.SetSessions(tc.sessions)
				t.Cleanup(func() { s.Notebooks.SetSessions(s.Ink) })
			}
			uuid := tc.make(t)
			c, err := s.Containers.Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.State.UpdateSession(func(session *domain.Session) {
				session.Tabs = []domain.Tab{{ID: uuid, Kind: string(c.Kind()), DisplayName: "Before"}}
			}); err != nil {
				t.Fatal(err)
			}
			renamed, err := bound.Editor.Rename(uuid, tc.to)
			wantTab := tc.to
			if tc.refused != nil {
				if !errors.Is(err, tc.refused) {
					t.Errorf("Rename: %v, want %v", err, tc.refused)
				}
				wantTab = "Before"
			} else if err != nil || renamed.UUID() != uuid || renamed.Name() != tc.to {
				t.Errorf("Rename = %v, %v; want %s called %q", renamed, err, uuid, tc.to)
			}
			if tabs := s.State.LoadSession().Tabs; len(tabs) != 1 || tabs[0].DisplayName != wantTab {
				t.Errorf("tabs %+v, want its tab called %q", tabs, wantTab)
			}
			if err := bound.Editor.Delete(uuid); !errors.Is(err, tc.kept) {
				t.Fatalf("Delete: %v, want %v", err, tc.kept)
			}
			if _, err := s.Containers.Load(uuid); tc.kept == nil && !errors.Is(err, domain.ErrNotContainer) {
				t.Errorf("the container after Delete: %v", err)
			} else if tc.kept != nil && err != nil {
				t.Errorf("the container after a refused Delete: %v", err)
			}
		})
	}

	chat, err := bound.Editor.NewContainer(domain.ChatKind)
	if err != nil {
		t.Fatalf("NewContainer: %v", err)
	}
	if err := bound.Editor.NameNow(context.Background(), chat.UUID()); !errors.Is(err, editor.ErrChatNamingUnavailable) ||
		err.Error() != "No AI is configured in Settings, so nothing can name this chat." {
		t.Errorf("NameNow = %v, want the chats' namer's refusal in its words", err)
	}
}

// A provider built over another store ends the engine it had: that engine runs nothing more, and
// the provider's engine is a new one.
func TestServiceProvider_InitEndsTheEngineItHad(t *testing.T) {
	open := func(s *ServiceProvider) {
		dir := t.TempDir()
		fs, err := filestore.NewFileStore(dir, "testhost")
		if err != nil {
			t.Fatalf("NewFileStore: %v", err)
		}
		s.Init(fs, dir, nil)
	}
	s := &ServiceProvider{Jobs: services.NewJobTracker()}
	open(s)
	had := s.Engine
	open(s)
	t.Cleanup(s.Engine.Stop)
	t.Cleanup(s.Editor.CloseAll)
	resetRegistryWithProse(t)
	if s.Engine == had {
		t.Fatal("the provider kept the engine it had")
	}

	ran, settled := false, error(nil)
	had.Submit(services.JobDescriptor{
		Category: notebook.ReconcileJobCategory,
		Meta:     domain.JobInfo{JobID: "after-the-switch", Label: "A job for the engine left behind"},
		Work:     func() (any, error) { ran = true; return nil, nil },
		OnError:  func(err error) { settled = err },
	})
	if ran || !errors.Is(settled, services.ErrJobEngineStopped) {
		t.Errorf("the engine left behind: ran %v, settled with %v; want it stopped", ran, settled)
	}
}

// The Router the composition root builds finds documents and notebooks ranked together, offers a
// notebook to a durable-only search and never a buffer, and opens a notebook as a container of its
// own kind with its name.
func TestServiceProvider_TheSearchFindsDocumentsAndNotebooksNewestFirst(t *testing.T) {
	dir := t.TempDir()
	fs, err := filestore.NewFileStore(dir, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	s := &ServiceProvider{Jobs: services.NewJobTracker()}
	s.Init(fs, dir, nil)
	t.Cleanup(s.Editor.CloseAll)
	resetRegistryWithProse(t)
	buffer, err := s.Documents.New(domain.KindBuffer)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Notebooks.Create(func(string) map[string]string { return domain.NotebookFacts{Title: "Untitled 05/11"}.Meta() })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Notebooks.Describe(c.UUID(), domain.NoteMetadata{Title: "Kitchen plans", Summary: "A rough budget."}, 3); err != nil {
		t.Fatal(err)
	}
	name := domain.SearchFields{domain.SearchName}
	var found []string
	for _, hit := range s.Search.Search(domain.SearchCriteria{Fields: name}) {
		found = append(found, hit.Kind+" "+hit.Container())
	}
	if want := []string{string(notebook.KindDigitalNote) + " " + c.UUID(), "buffer " + buffer.UUID()}; !reflect.DeepEqual(found, want) {
		t.Errorf("everything by name: %v, want %v", found, want)
	}
	durable := s.Search.Search(domain.SearchCriteria{Terms: "budget", Fields: domain.SearchFields{domain.SearchSummary}, DurableOnly: true})
	if len(durable) != 1 || durable[0].Title != "Kitchen plans" || durable[0].Summary != "A rough budget." {
		t.Errorf("durable only: %+v", durable)
	}
	target, err := s.Nodes.Target("sieve://" + c.UUID())
	if err != nil || target.UUID != c.UUID() || target.Kind != string(notebook.KindDigitalNote) || target.Title != "Kitchen plans" {
		t.Errorf("Target = %+v, %v", target, err)
	}
}

// Every command the composition root registers, dispatched from a chat with the
// chat as its context, either works or refuses in its own words, and none loads
// the chat as a document. A refusal is a Build or Work error, which is what the
// command's badge shows. The AI tier is a stub CLI, so nothing here execs one:
// an AI command's Work is not run.
func TestServiceProvider_EveryCommandFromAChatWorksOrRefusesInItsOwnWords(t *testing.T) {
	dir := t.TempDir()
	fs, err := filestore.NewFileStore(dir, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	s := &ServiceProvider{Jobs: services.NewJobTracker()}
	s.Init(fs, dir, nil)
	t.Cleanup(s.Editor.CloseAll)
	resetRegistryWithProse(t)
	stub := filepath.Join(t.TempDir(), "stub-ai-cli")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.State.UpdateSettings(func(settings *domain.Settings) {
		settings.CLI, settings.CLIPath = "claude", stub
	}); err != nil {
		t.Fatal(err)
	}

	emptyChat, err := s.Chats.New(domain.ChatKind)
	if err != nil {
		t.Fatal(err)
	}
	madeChat, err := s.Chats.New(domain.ChatKind)
	if err != nil {
		t.Fatal(err)
	}
	answeredChat := madeChat.(*domain.Chat)
	answeredBlock := domain.NewSieveBlock(block.KindAIBlock, "", map[string]interface{}{
		"status": block.BlockStatusComplete,
	})
	answeredBlock.SetElements(block.QuestionAttr, domain.Elements{domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": "What is Sieve?"})})
	answeredBlock.SetElements(block.AnswerAttr, domain.Elements{domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": "A local-first editor."})})
	answeredChat.SetExchanges([]domain.SieveBlock{answeredBlock})
	if answeredChat, err = s.Chats.Save(answeredChat); err != nil {
		t.Fatal(err)
	}

	made, err := s.Documents.New(domain.KindBuffer)
	if err != nil {
		t.Fatal(err)
	}
	doc := made.(domain.Document)
	doc.SetBody([]byte("This is a document with body content."))
	doc, err = s.Documents.Save(doc)
	if err != nil {
		t.Fatal(err)
	}

	digitalNote, err := s.Notebooks.Create(func(string) map[string]string { return domain.NotebookFacts{Title: "Kitchen Plans"}.Meta() })
	if err != nil {
		t.Fatal(err)
	}

	liveViewUUID := s.Ink.LiveView().UUID()

	const works = ""

	cases := []struct {
		name string
		uuid string
		want map[string]string
	}{
		{
			name: "an empty chat",
			uuid: emptyChat.UUID(),
			want: map[string]string{
				"btw":           works,
				"now":           works,
				"stats":         "/stats: this has nothing to read yet",
				"uuid":          works,
				"migrate-ids":   works,
				"hash":          "/hash: this has nothing to read yet",
				"base64":        "/base64: this has nothing to read yet",
				"env":           works,
				"jwt":           "/jwt: provide a token",
				"summary":       "/summary: this has nothing to read yet",
				"todo":          "/todo: this has nothing to read yet",
				"file":          "/file files a document, and this is not one",
				"metadata":      works,
				"keep-and-file": "/keep-and-file files a document, and this is not one",
			},
		},
		{
			name: "an answered chat",
			uuid: answeredChat.UUID(),
			want: map[string]string{
				"btw":           works,
				"now":           works,
				"stats":         works,
				"uuid":          works,
				"migrate-ids":   works,
				"hash":          works,
				"base64":        works,
				"env":           works,
				"jwt":           "/jwt: provide a token",
				"summary":       works,
				"todo":          works,
				"file":          "/file files a document, and this is not one",
				"metadata":      works,
				"keep-and-file": "/keep-and-file files a document, and this is not one",
			},
		},
		{
			name: "a document",
			uuid: doc.UUID(),
			want: map[string]string{
				"btw":           works,
				"now":           works,
				"stats":         works,
				"uuid":          works,
				"migrate-ids":   works,
				"hash":          works,
				"base64":        works,
				"env":           works,
				"jwt":           "/jwt: provide a token",
				"summary":       works,
				"todo":          works,
				"file":          works,
				"metadata":      works,
				"keep-and-file": works,
			},
		},
		{
			name: "a digital note",
			uuid: digitalNote.UUID(),
			want: map[string]string{
				"btw":           works,
				"now":           works,
				"stats":         "/stats: this has nothing to read yet",
				"uuid":          works,
				"migrate-ids":   works,
				"hash":          "/hash: this has nothing to read yet",
				"base64":        "/base64: this has nothing to read yet",
				"env":           works,
				"jwt":           "/jwt: provide a token",
				"summary":       "/summary: this has nothing to read yet",
				"todo":          "/todo: this has nothing to read yet",
				"file":          "/file files a document, and this is not one",
				"metadata":      works,
				"keep-and-file": "/keep-and-file files a document, and this is not one",
			},
		},
		{
			name: "the Live view",
			uuid: liveViewUUID,
			want: map[string]string{
				"btw":           works,
				"now":           works,
				"stats":         "/stats: this has nothing to read yet",
				"uuid":          works,
				"migrate-ids":   works,
				"hash":          "/hash: this has nothing to read yet",
				"base64":        "/base64: this has nothing to read yet",
				"env":           works,
				"jwt":           "/jwt: provide a token",
				"summary":       "/summary: this has nothing to read yet",
				"todo":          "/todo: this has nothing to read yet",
				"file":          "/file: document not found: " + liveViewUUID,
				"metadata":      "/metadata: this has nothing to name",
				"keep-and-file": "/keep-and-file: document not found: " + liveViewUUID,
			},
		},
	}

	cmds := s.CommandSet()

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]interface{}{
				"docUuid": tc.uuid, "selectionType": "none", "blockIds": []string{},
			})

			for _, c := range cmds {
				t.Run(c.Name(), func(t *testing.T) {
					refusal, ok := tc.want[c.Name()]
					if !ok {
						t.Fatalf("no row for /%s in %s", c.Name(), tc.name)
					}
					text := ""
					if c.Name() == "btw" {
						text = "what is this?"
					}
					got := ""
					job, err := c.Build(text, command.NewContext(raw, nil, nil))
					if err != nil {
						got = err.Error()
					} else if c.Family() == command.FamilyUtil {
						if _, err := job.Work(); err != nil {
							got = err.Error()
						}
					}
					if refusal == works && got != "" {
						t.Errorf("/%s refused: %q, want it to work", c.Name(), got)
					}
					if refusal != works && !strings.HasPrefix(got, refusal) {
						t.Errorf("/%s said %q, want its refusal %q", c.Name(), got, refusal)
					}
				})
			}
		})
	}
	if _, err := s.Chats.Load(emptyChat.UUID()); err != nil {
		t.Errorf("the chat no longer loads as a chat: %v", err)
	}
}

// The tablet in the end-to-end tests: a note, Ideas, of one page with one stroke on it.
var (
	tabletKey    = link.Key{'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j'}
	tabletNote   = tabletID(0xa0)
	tabletPage   = tabletID(0x11)
	tabletRecord = []link.Record{
		{Seq: 1, Op: link.OpNoteHeader, Note: tabletNote, CreatedMillis: 1_700_000_000_000, Title: "Ideas", PageAspect: 0.75,
			Device: link.Device{ID: "d", Name: "Note Air 2", Model: "ONYX"}},
		{Seq: 2, Op: link.OpPageAdd, Page: tabletPage, Bounds: link.BoundsFixed},
		{Seq: 3, Op: link.OpStrokeAdd, Page: tabletPage, Stroke: tabletID(0x41), Tool: link.ToolPen, WidthClass: 2, StartMillis: 5,
			Points: []link.Point{{X: 0.25, Y: 0.5, Pressure: 0.75}}},
	}
)

func tabletID(n byte) link.ID { return link.ID{0x01, 0x9a, 6: 0x70, 8: 0x80, 15: n} }

// pngDrawer draws a page as the PNG signature followed by its key, and records each page it drew.
type pngDrawer struct {
	mu    sync.Mutex
	drawn []link.ID
}

func (d *pngDrawer) DrawPage(_ context.Context, page notebook.PageDrawing) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.drawn = append(d.drawn, page.Page)
	return append([]byte("\x89PNG\r\n\x1a\n"), page.Key...), nil
}

// pages are the pages drawn so far, in order.
func (d *pngDrawer) pages() []link.ID {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.drawn)
}

// transcribingCLI is the AI's CLI runner, answering each run with a transcript of one line of text
// and recording the task of each run.
type transcribingCLI struct {
	mu    sync.Mutex
	tasks []string
}

func (c *transcribingCLI) Run(run ai.Run, _ ai.ResponseNote) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tasks = append(c.tasks, run.Task.Name)
	return `{"parts":[{"type":"text","markdown":"Order the oak worktop"}]}`, nil
}

// ran is the task of each run so far, in order.
func (c *transcribingCLI) ran() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.tasks)
}

// syncedSieve is a Sieve built by Init over a fresh store, its AI's CLI a transcribingCLI and its
// pages drawn by a pngDrawer, with Ink enabled and its tablet a scripted companion listening on a
// TCP socket, as a companion that listens instead of advertising does. Ink has synced the tablet's
// note once and stopped. It answers the uuid of the notebook the note is stored as.
func syncedSieve(t *testing.T) (*ServiceProvider, *transcribingCLI, *pngDrawer, string) {
	t.Helper()
	companion := link.NewScriptedCompanion(tabletKey, tabletNote, tabletPage, tabletRecord)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = companion.Serve(conn)
			}()
		}
	}()

	dir := t.TempDir()
	fs, err := filestore.NewFileStore(dir, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	state, err := services.NewStateService(fs, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(t.TempDir(), "stub-ai-cli")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := state.UpdateSettings(func(settings *domain.Settings) {
		settings.CLI, settings.CLIPath = "claude", cli
		settings.Ink = domain.InkSettings{Enabled: true, Key: tabletKey.Text(), TCP: listener.Addr().String()}
	}); err != nil {
		t.Fatal(err)
	}

	drawer := &pngDrawer{}
	s := &ServiceProvider{Jobs: services.NewJobTracker(), InkDrawer: drawer}
	s.Init(fs, dir, nil)
	t.Cleanup(s.Editor.CloseAll)
	resetRegistryWithProse(t)
	transcriber := &transcribingCLI{}
	s.AI.SetRunner(transcriber)
	if err := s.Ink.Start(); err != nil {
		t.Fatal(err)
	}
	for seq := range companion.Acks {
		if seq == tabletRecord[len(tabletRecord)-1].Seq {
			break
		}
	}
	s.Ink.Stop()

	found, err := s.Notebooks.Find(map[string]string{"note_source_id": tabletNote.String()})
	if err != nil || len(found) != 1 {
		t.Fatalf("the tablet's note is stored as %v, %v", found, err)
	}
	for uuid := range found {
		return s, transcriber, drawer, uuid
	}
	return nil, nil, nil, ""
}

// A tablet's note synced over the link is stored as a notebook of its pages, called by the note's
// title, and is opened by the editor as a notebook.
func TestServiceProvider_ATabletsNoteIsStoredAsANotebook(t *testing.T) {
	s, _, _, uuid := syncedSieve(t)
	nb, err := s.Notebooks.Load(uuid)
	if err != nil {
		t.Fatal(err)
	}
	if pages := nb.Pages(); nb.Name() != "Ideas" || len(pages) != 1 || pages[0].ID != tabletPage.String() {
		t.Errorf("the notebook is called %q, of pages %+v", nb.Name(), pages)
	}
	if err := s.Editor.Open(uuid); err != nil {
		t.Fatal(err)
	}
	if kind, ok := s.Editor.ContainerKind(uuid); !ok || kind != string(notebook.KindDigitalNote) {
		t.Errorf("the editor opened it as %q, %t", kind, ok)
	}
}

// A synced page asked for its transcript is drawn, its image shown to the AI, and the transcript the
// AI reads is kept in the page, at the key it was drawn at, COMPLETE.
func TestServiceProvider_ASyncedPageAskedForIsTranscribed(t *testing.T) {
	s, transcriber, drawer, uuid := syncedSieve(t)
	if err := s.Editor.RetryBlockJob(uuid, tabletPage.String()); err != nil {
		t.Fatal(err)
	}
	s.Editor.WaitForJobs()
	nb, err := s.Notebooks.Load(uuid)
	if err != nil {
		t.Fatal(err)
	}
	pg, _ := nb.Page(tabletPage.String())
	transcript := notebook.NewInkPageKind().Children(&pg)
	if len(transcript) != 1 || transcript[0].Content() != "Order the oak worktop" || pg.Status() != block.BlockStatusComplete ||
		!strings.Contains(pg.StringAttr(notebook.AttrPageImage), pg.StringAttr(notebook.AttrTranscriptKey)) {
		t.Errorf("the page is %v", pg.Attrs)
	}
	if !slices.Equal(drawer.pages(), []link.ID{tabletPage}) || !slices.Equal(transcriber.ran(), []string{"page-transcript"}) {
		t.Errorf("drew %v, ran %v", drawer.pages(), transcriber.ran())
	}
}

func resetRegistryWithProse(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		block.ResetRegistry()
		block.RegisterProcessor(&processors.ProseProcessor{})
	})
}
