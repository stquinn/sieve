package sieve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/bound"
	"sieve/sieve/command"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/eventtest"
	"sieve/sieve/ink/link"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// The feature words domain.Feature declares, which the page names a feature
// with through the bindings, and the producers the composition root registers
// are two halves of one fact: the engine answers a switch only for a word
// something registered. A word declared and not registered is a switch that
// refuses every call; a producer registered and not declared leaves the page
// naming it with a string literal.
func TestServiceProvider_PublishesEveryFeatureItRegisters(t *testing.T) {
	s := registrationReady(t)
	s.RegisterInspectors(services.NewSpellService(nil))

	published := []domain.Feature{domain.FeatureFind, domain.FeatureSpellCheck}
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
	registry := block.NewRegistry()
	registry.Register(processors.NewProseProcessor(registry))
	documents, err := services.NewDocumentService(fs, block.NewDocumentCodec(registry), nil)
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	s := &ServiceProvider{Store: fs, Registry: registry, Documents: documents}
	s.Editor = editor.NewEditorService(editor.EditorWiring{Documents: documents, Registry: registry})
	t.Cleanup(s.Editor.Stop)
	s.Inspection = editor.NewInspectionEngine(s.Editor, nil)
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
				Job: services.NewJob("job", func() (any, error) {
					now := running.Add(1)
					if now > most.Load() {
						most.Store(now)
					}
					<-release
					running.Add(-1)
					return nil, nil
				})})
		}
		synctest.Wait()
		close(release)
		synctest.Wait()
		if got := most.Load(); got != 1 {
			t.Errorf("%d reconciles ran at once, want 1", got)
		}
	})
}

// Each library's provider reads blocks through a registry of its own, whose processors read and
// write through that library's services: an image one library holds is one its own registry's
// image kind places in an answer, and one the other library's refuses. A switch makes current the
// provider of the library opened, every kind already registered in its registry, and leaves the
// registry of the library closed as it was.
func TestServiceProvider_EachLibraryReadsBlocksThroughARegistryOfItsOwn(t *testing.T) {
	wiring := &Wiring{Jobs: services.NewJobTracker(nil)}
	first, second := newProvider(t, newLibrary(t, nil), wiring), newProvider(t, newLibrary(t, nil), wiring)
	if first.Registry == second.Registry {
		t.Fatal("two libraries' providers share one registry")
	}
	made, err := first.Documents.New(domain.KindBuffer)
	if err != nil {
		t.Fatal(err)
	}
	var chart bytes.Buffer
	if err := png.Encode(&chart, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Assets.Save(made.UUID(), "chart.png", chart.Bytes()); err != nil {
		t.Fatal(err)
	}
	held := map[string]any{"url": domain.NewLeafAddress(made.UUID(), "chart.png").String()}
	if _, err := first.Registry.BuildAnswerElement(made.UUID(), "sieve/smart-image", held); err != nil {
		t.Errorf("the library holding the image refuses to place it: %v", err)
	}
	if el, err := second.Registry.BuildAnswerElement(made.UUID(), "sieve/smart-image", held); err == nil || !strings.Contains(err.Error(), "names no file") {
		t.Errorf("the other library placed an image it does not hold: %+v, %v", el.Attrs, err)
	}

	orch := NewLifecycleOrchestrator(testLibraries(), wiring, func(*ServiceProvider) {}, nil, newLibrary(t, nil), "")
	if err := orch.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(orch.Close)
	old := orch.Current()
	kinds := func(s *ServiceProvider) (kinds []string) {
		for _, p := range s.Registry.Ordered() {
			kinds = append(kinds, p.Kind())
		}
		return kinds
	}
	registered := kinds(old)
	if err := orch.Bound().Library.OpenLibrary(newLibrary(t, nil)); err != nil {
		t.Fatal(err)
	}
	current := orch.Current()
	if current == old || current.Registry == old.Registry {
		t.Fatal("the switch kept the closed library's registry")
	}
	if got := kinds(current); !slices.Equal(got, registered) {
		t.Errorf("the opened library's registry holds %q, want every kind %q", got, registered)
	}
	if got := kinds(old); !slices.Equal(got, registered) {
		t.Errorf("the closed library's registry holds %q after the switch, want it as it was: %q", got, registered)
	}
}

// A Live view lasts one run, so a tab of one saved by an earlier run is gone once a provider is
// built over the library again, and every other tab stays as it was.
func TestServiceProvider_ANewProviderClosesAnEarlierRunsLiveTabs(t *testing.T) {
	dir := newLibrary(t, func(state services.StateService) {
		if _, err := state.UpdateSession(func(session *domain.Session) {
			session.Tabs = []domain.Tab{{ID: "a-note", Kind: "note"}, {ID: "an-old-live-view", Kind: domain.KindLive}, {ID: "code", Kind: "code"}}
			session.ActiveIdx = 1
		}); err != nil {
			t.Fatal(err)
		}
	})

	s := newProvider(t, dir, &Wiring{Jobs: services.NewJobTracker(nil)})
	tabs := s.State.LoadSession().Tabs
	if len(tabs) != 2 || tabs[0].ID != "a-note" || tabs[1].ID != "code" {
		t.Errorf("tabs %+v, want the Live tab gone and the rest kept", tabs)
	}
	if node, err := s.Nodes.Resolve(domain.NewContainerAddress(s.Notebooks.LiveView().UUID())); !errors.Is(err, domain.ErrNodeNotFound) {
		t.Errorf("a Live view nothing is live in resolved: %+v, %v", node, err)
	}
}

// The bound workspace, pointed by the orchestrator at the open library's workspace, renames and deletes a
// container of every kind made in Sieve through the service that owns the kind, which applies its
// rules: a rename takes each tab of the container with it, and what the service refuses (a blank
// document name) renames neither the container nor its tab. A chat is named now by the chats' namer,
// which with no AI configured refuses in its own words.
func TestServiceProvider_TheBoundWorkspaceActsThroughTheServiceOfEachKind(t *testing.T) {
	orch := NewLifecycleOrchestrator(testLibraries(), &Wiring{Jobs: services.NewJobTracker(nil)}, func(*ServiceProvider) {}, nil, newLibrary(t, nil), "")
	bound := orch.Bound()
	if err := orch.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(orch.Close)
	s := orch.Current()

	made := func(kind domain.ContainerKind) func(t *testing.T) string {
		return func(t *testing.T) string {
			c, err := bound.Workspace.NewContainer(kind)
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
	for _, tc := range []struct {
		name    string
		make    func(t *testing.T) string
		to      string
		refused error
	}{
		{"a buffer", made(domain.KindBuffer), "Trips", nil},
		{"a buffer named blank", made(domain.KindBuffer), " ", services.ErrBlankDocumentName},
		{"a note", filed, "Trips", nil},
		{"a chat", made(domain.ChatKind), "Trips", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uuid := tc.make(t)
			c, err := s.Containers.Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.State.UpdateSession(func(session *domain.Session) {
				session.Tabs = []domain.Tab{{ID: uuid, Kind: c.Kind(), DisplayName: "Before"}}
			}); err != nil {
				t.Fatal(err)
			}
			renamed, err := bound.Workspace.Rename(uuid, tc.to)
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
			if err := bound.Workspace.Delete(uuid); err != nil {
				t.Fatalf("Delete: %v", err)
			}
			if _, err := s.Containers.Load(uuid); !errors.Is(err, domain.ErrNotContainer) {
				t.Errorf("the container after Delete: %v", err)
			}
		})
	}

	chat, err := bound.Workspace.NewContainer(domain.ChatKind)
	if err != nil {
		t.Fatalf("NewContainer: %v", err)
	}
	if err := bound.Workspace.NameNow(context.Background(), chat.UUID()); !errors.Is(err, editor.ErrChatNamingUnavailable) ||
		err.Error() != "No AI is configured in Settings, so nothing can name this chat." {
		t.Errorf("NameNow = %v, want the chats' namer's refusal in its words", err)
	}
}

// Start starts the provider's Lifecycle services in order, and Close stops those started in
// reverse, once however often it is called, then closes the library's store. One that fails to
// start has those started before it stopped again, and Close stops nothing more.
func TestServiceProvider_StartsItsServicesInOrderAndStopsThemInReverse(t *testing.T) {
	refused := errors.New("refused")
	for _, tc := range []struct {
		name      string
		failing   string
		wantStart error
		afterOpen []string
		afterEnd  []string
	}{
		{"every service starts", "", nil,
			[]string{"start engine", "start editor", "start watcher"},
			[]string{"start engine", "start editor", "start watcher", "stop watcher", "stop editor", "stop engine"}},
		{"a service fails to start", "watcher", refused,
			[]string{"start engine", "start editor", "start watcher", "stop editor", "stop engine"},
			[]string{"start engine", "start editor", "start watcher", "stop editor", "stop engine"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var told []string
			lifecycles := []domain.Lifecycle{}
			for _, name := range []string{"engine", "editor", "watcher"} {
				var err error
				if name == tc.failing {
					err = refused
				}
				lifecycles = append(lifecycles, &recordedLifecycle{name: name, told: &told, startErr: err})
			}
			lib, err := testLibraries().Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			s := &ServiceProvider{Library: lib, lifecycles: lifecycles}

			if err := s.Start(); !errors.Is(err, tc.wantStart) {
				t.Errorf("Start = %v, want %v", err, tc.wantStart)
			}
			if !slices.Equal(told, tc.afterOpen) {
				t.Errorf("after Start: %q, want %q", told, tc.afterOpen)
			}
			s.Close()
			s.Close()
			if !slices.Equal(told, tc.afterEnd) {
				t.Errorf("after Close: %q, want %q", told, tc.afterEnd)
			}
			if _, err := lib.Store().List(domain.LibraryCategory, ""); !errors.Is(err, filestore.ErrClosed) {
				t.Errorf("the library's store after Close: %v, want filestore.ErrClosed", err)
			}
		})
	}
}

// recordedLifecycle is a Lifecycle that records each Start and Stop it is told in told, and
// answers Start with startErr.
type recordedLifecycle struct {
	name     string
	told     *[]string
	startErr error
}

func (l *recordedLifecycle) Start() error {
	*l.told = append(*l.told, "start "+l.name)
	return l.startErr
}

func (l *recordedLifecycle) Stop() { *l.told = append(*l.told, "stop "+l.name) }

// A folder changed on the open library's disk, read by the library's store from Start until Close,
// is published to the page as the folders gone stale.
func TestServiceProvider_TellsWhatChangesOnTheLibrarysDisk(t *testing.T) {
	heard := make(pageEvents, 64)
	s := newProvider(t, newLibrary(t, nil), &Wiring{Jobs: services.NewJobTracker(nil), Page: heard})
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(s.Library.Ref, domain.LibraryCategory.Key, "a-folder")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, ".meta"), []byte(`{"type":"folder"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case e := <-heard:
			if e == (domain.Invalidation{Topic: domain.TopicFolders}) {
				return
			}
		case <-deadline:
			t.Fatal("the folder made on disk was never told")
		}
	}
}

// What changes on the library's disk is published as the topics it makes stale, each once however
// often the disk changed it; a container's write is its own service's to publish, and is none.
func TestServiceProvider_LibraryChangedPublishesEachTopicOnce(t *testing.T) {
	heard := &eventtest.Recorder{}
	s := &ServiceProvider{Events: services.NewEventBus(heard)}
	s.LibraryChanged([]store.Change{
		{Part: store.ChangedFolder}, {UUID: "c1", Part: store.ChangedAsset},
		{Part: store.ChangedFolder}, {UUID: "c1", Part: store.ChangedContent},
	})
	want := []domain.Event{domain.Invalidation{Topic: domain.TopicFolders}, domain.Invalidation{Topic: domain.TopicAssets}}
	if got := heard.All(); !reflect.DeepEqual(got, want) {
		t.Errorf("published %v, want %v", got, want)
	}
}

// pageEvents is a page that sends what is published to it on its channel, dropping what the
// channel has no room for.
type pageEvents chan domain.Event

func (p pageEvents) Publish(e domain.Event) {
	select {
	case p <- e:
	default:
	}
}

// The Router the composition root builds finds documents and a synced notebook ranked together,
// newest first, offers the notebook to a durable-only search and never a buffer, and opens the
// notebook as a container of its own kind with its name.
func TestServiceProvider_TheSearchFindsDocumentsAndNotebooksNewestFirst(t *testing.T) {
	s, _, _, synced := syncedSieve(t, tabletLog(tabletStroke))
	buffer, err := s.Documents.New(domain.KindBuffer)
	if err != nil {
		t.Fatal(err)
	}
	name := domain.SearchFields{domain.SearchName}
	var found []string
	for _, hit := range s.Search.Search(domain.SearchCriteria{Fields: name}) {
		found = append(found, hit.Kind+" "+hit.Container())
	}
	if want := []string{"buffer " + buffer.UUID(), string(notebook.KindDigitalNote) + " " + synced}; !reflect.DeepEqual(found, want) {
		t.Errorf("everything by name: %v, want %v", found, want)
	}
	durable := s.Search.Search(domain.SearchCriteria{Fields: name, DurableOnly: true})
	if len(durable) != 1 || durable[0].Container() != synced || durable[0].Title != "Ideas" {
		t.Errorf("durable only: %+v", durable)
	}
	target, err := s.Nodes.Target("sieve://" + synced)
	if err != nil || target.UUID != synced || target.Kind != string(notebook.KindDigitalNote) || target.Title != "Ideas" {
		t.Errorf("Target = %+v, %v", target, err)
	}
}

// Every command the composition root registers, dispatched from a chat with the
// chat as its context, either works or refuses in its own words, and none loads
// the chat as a document. A refusal is a Build or Work error, which is what the
// command's badge shows. The AI tier is a stub CLI, so nothing here execs one:
// an AI command's Work is not run.
func TestServiceProvider_EveryCommandFromAChatWorksOrRefusesInItsOwnWords(t *testing.T) {
	s, _, _, digitalNote := syncedSieve(t, tabletLog(tabletStroke))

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
		"status": string(domain.BlockStatusComplete),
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

	liveViewUUID := s.Notebooks.LiveView().UUID()

	const works = ""

	cases := []struct {
		name string
		uuid string
		want map[command.Word]string
	}{
		{
			name: "an empty chat",
			uuid: emptyChat.UUID(),
			want: map[command.Word]string{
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
			want: map[command.Word]string{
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
			want: map[command.Word]string{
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
			uuid: digitalNote,
			want: map[command.Word]string{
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
			want: map[command.Word]string{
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
				t.Run(string(c.Name()), func(t *testing.T) {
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

// The tablet in the end-to-end tests: a note, Ideas, of its first page and whatever ops a test adds.
var (
	tabletKey   = link.Key{'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j'}
	tabletNote  = tabletID(0xa0)
	tabletPage  = tabletID(0x11)
	tabletPage2 = tabletID(0x12)
)

// tabletLog is the note's log: its header, its first page, and then ops, numbered from seq 1.
func tabletLog(ops ...link.Record) []link.Record {
	records := append([]link.Record{
		{Op: link.OpNoteHeader, Note: tabletNote, CreatedMillis: 1_700_000_000_000, Title: "Ideas", PageAspect: 0.75,
			Device: link.Device{ID: "d", Name: "Note Air 2", Model: "ONYX"}},
		{Op: link.OpPageAdd, Page: tabletPage, Bounds: link.BoundsFixed},
	}, ops...)
	for i := range records {
		records[i].Seq = uint32(i + 1)
	}
	return records
}

// tabletStroke is a stroke on the note's first page.
var tabletStroke = link.Record{Op: link.OpStrokeAdd, Page: tabletPage, Stroke: tabletID(0x41), Tool: link.ToolPen, WidthClass: 2,
	StartMillis: 5, Points: []link.Point{{X: 0.25, Y: 0.5, Pressure: 0.75}}}

func tabletID(n byte) link.ID { return link.ID{0x01, 0x9a, 6: 0x70, 8: 0x80, 15: n} }

// pngDrawer draws a page as the PNG signature followed by its key, and records each page it drew.
type pngDrawer struct {
	mu    sync.Mutex
	drawn []link.ID
}

func (d *pngDrawer) Drawn(string, notebook.DrawnPage) error { return nil }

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
	ai.CLIRunner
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

// syncedSieve is a Sieve built and started over a fresh library, its AI's CLI a transcribingCLI and
// its pages drawn by a pngDrawer, with Ink enabled and its tablet a scripted companion listening on
// a TCP socket, as a companion that listens instead of advertising does. Ink has synced the tablet's
// note, of records, once and stopped. It answers the uuid of the notebook the note is stored as.
func syncedSieve(t *testing.T, records []link.Record) (*ServiceProvider, *transcribingCLI, *pngDrawer, string) {
	t.Helper()
	companion := link.NewScriptedCompanion(tabletKey, tabletNote, tabletPage, records)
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

	cli := filepath.Join(t.TempDir(), "stub-ai-cli")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := newLibrary(t, func(state services.StateService) {
		if _, err := state.UpdateSettings(func(settings *domain.Settings) {
			settings.CLI, settings.CLIPath = "claude", cli
			settings.Ink = domain.InkSettings{Enabled: true, Key: tabletKey.Text(), TCP: listener.Addr().String()}
		}); err != nil {
			t.Fatal(err)
		}
	})

	drawer := &pngDrawer{}
	s := newProvider(t, dir, &Wiring{Jobs: services.NewJobTracker(nil), Drawer: drawer})
	transcriber := &transcribingCLI{}
	s.AI.SetRunner(transcriber)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	for seq := range companion.Acks {
		if seq == records[len(records)-1].Seq {
			break
		}
	}
	s.Notebooks.Stop()

	notes := s.Notebooks.Status().Notes
	if len(notes) != 1 {
		t.Fatalf("the tablet's note is stored as %+v", notes)
	}
	return s, transcriber, drawer, notes[0].UUID
}

// A tablet's note synced over the link is stored as a notebook of its pages, called by the note's
// title, and is opened by the editor as a notebook. The workspace, as the page calls it, renames it, taking its tab with
// it, and deletes it, through the notebook service.
func TestServiceProvider_ATabletsNoteIsStoredAsANotebook(t *testing.T) {
	s, _, _, uuid := syncedSieve(t, tabletLog(tabletStroke))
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
	if loaded, err := s.Editor.Load(uuid); err != nil || loaded.Container == nil || loaded.Container.Kind() != notebook.KindDigitalNote {
		t.Errorf("the editor opened it as %+v, %v", loaded.Container, err)
	}

	if _, err := s.State.UpdateSession(func(session *domain.Session) {
		session.Tabs = []domain.Tab{{ID: uuid, Kind: domain.NotebookKind, DisplayName: "Ideas"}}
	}); err != nil {
		t.Fatal(err)
	}
	page := bound.Workspace{PageWorkspace: s.Workspace}
	if renamed, err := page.Rename(uuid, "Trips"); err != nil || renamed.Name() != "Trips" {
		t.Errorf("Rename = %v, %v; want it called Trips", renamed, err)
	}
	if tabs := s.State.LoadSession().Tabs; len(tabs) != 1 || tabs[0].DisplayName != "Trips" {
		t.Errorf("tabs %+v, want its tab called Trips", tabs)
	}
	if err := page.Delete(uuid); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Containers.Load(uuid); !errors.Is(err, domain.ErrNotContainer) {
		t.Errorf("the notebook after Delete: %v", err)
	}
}

// A synced page asked for its transcript is drawn, its image shown to the AI, and the transcript the
// AI reads is kept in the page, at the key it was drawn at, COMPLETE.
func TestServiceProvider_ASyncedPageAskedForIsTranscribed(t *testing.T) {
	s, transcriber, drawer, uuid := syncedSieve(t, tabletLog(tabletStroke))
	if err := s.Editor.RetryBlockJob(uuid, tabletPage.String()); err != nil {
		t.Fatal(err)
	}
	s.Editor.WaitForJobs()
	nb, err := s.Notebooks.Load(uuid)
	if err != nil {
		t.Fatal(err)
	}
	pg, _ := nb.Page(tabletPage.String())
	transcript := notebook.NewInkPageKind(s.Registry).Children(&pg)
	if len(transcript) != 1 || transcript[0].Content() != "Order the oak worktop" || pg.Status() != domain.BlockStatusComplete ||
		!strings.Contains(pg.StringAttr(notebook.AttrPageImage), pg.StringAttr(notebook.AttrTranscriptKey)) {
		t.Errorf("the page is %v", pg.Attrs)
	}
	if !slices.Equal(drawer.pages(), []link.ID{tabletPage}) || !slices.Equal(transcriber.ran(), []string{"page-transcript"}) {
		t.Errorf("drew %v, ran %v", drawer.pages(), transcriber.ran())
	}
}

// A page's transcript is copied by NewDocumentFromTranscript into a document of its own, named for
// the note and the page, holding the transcript's blocks, leaving the note's transcript as it was.
// A container holding no note is refused.
func TestServiceProvider_APagesTranscriptIsCopiedIntoADocumentOfItsOwn(t *testing.T) {
	s, transcriber, _, note := syncedSieve(t, tabletLog(tabletStroke))
	if err := s.Editor.RetryBlockJob(note, tabletPage.String()); err != nil {
		t.Fatal(err)
	}
	s.Editor.WaitForJobs()

	uuid, err := s.Workspace.NewDocumentFromTranscript(note, tabletPage.String())
	if err != nil || uuid == "" || uuid == note {
		t.Fatalf("new document: %q, %v", uuid, err)
	}
	if _, err := s.Workspace.OpenTab(uuid); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.Editor.Load(uuid)
	if err != nil || loaded.Container.Name() != "Ideas — page 1" || len(loaded.Blocks) != 1 ||
		loaded.Blocks[0].Attrs["content"] != "Order the oak worktop" {
		t.Errorf("the new document loads as %+v, %v", loaded, err)
	}
	nb, err := s.Notebooks.Load(note)
	if err != nil {
		t.Fatal(err)
	}
	if pg, _ := nb.Page(tabletPage.String()); pg.Status() != domain.BlockStatusComplete || len(transcriber.ran()) != 1 {
		t.Errorf("the note's transcript after New document: %q, runs %v", pg.Status(), transcriber.ran())
	}

	if made, err := s.Workspace.NewDocumentFromTranscript(uuid, tabletPage.String()); err == nil {
		t.Errorf("a document's transcript made %q", made)
	}
}

// A notebook loads as its pages in its order, any number of them, none included, under the
// notebook's own kind; each page names its origin in the notebook and its own log, which the
// session kept.
func TestServiceProvider_ANotebookLoadsAsItsPages(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ops   []link.Record
		pages []string
	}{
		{"of no pages", []link.Record{{Op: link.OpPageRemove, Page: tabletPage}}, nil},
		{"of several pages", []link.Record{{Op: link.OpPageAdd, Page: tabletPage2, Index: 1, Bounds: link.BoundsFixed}},
			[]string{tabletPage.String(), tabletPage2.String()}},
		{"of a page placed before another", []link.Record{{Op: link.OpPageAdd, Page: tabletPage2, Index: 0, Bounds: link.BoundsFixed}},
			[]string{tabletPage2.String(), tabletPage.String()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, uuid := syncedSieve(t, tabletLog(tc.ops...))
			if _, err := s.Workspace.OpenTab(uuid); err != nil {
				t.Fatal(err)
			}
			loaded, err := s.Editor.Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			nb, err := s.Notebooks.Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			var pages []string
			for _, blk := range loaded.Blocks {
				if blk.Kind != notebook.KindInkPage {
					t.Errorf("a block of kind %v", blk.Kind)
				}
				pages = append(pages, blk.ID)
				log := "strokes-" + blk.ID + ".jsonl"
				if blk.Attrs[notebook.AttrPageOrigin] != domain.NewLeafAddress(uuid, blk.ID).String() ||
					blk.Attrs[notebook.AttrPageStrokes] != domain.NewLeafAddress(uuid, log).String() {
					t.Errorf("page %v names origin %v and log %v", blk.ID, blk.Attrs[notebook.AttrPageOrigin], blk.Attrs[notebook.AttrPageStrokes])
				}
				if _, err := s.Store.LoadAsset(nb.Storable().Category(), uuid, log); err != nil {
					t.Errorf("page %v has no log: %v", blk.ID, err)
				}
			}
			if c := loaded.Container; c == nil || c.Kind() != notebook.KindDigitalNote || c.UUID() != uuid || !slices.Equal(pages, tc.pages) {
				t.Errorf("loaded %+v, pages %v", c, pages)
			}
		})
	}
}

// testLibraries is the LibraryService the end-to-end tests open their libraries with: every folder
// is valid, and nothing is recorded among the recents.
func testLibraries() services.LibraryService { return services.NewLibraryService(noRecents{}, nil) }

// noRecents is a LibraryRecorder that keeps nothing.
type noRecents struct{}

func (noRecents) Recent() []services.Library { return nil }
func (noRecents) AddRecent(services.Library) {}
func (noRecents) LastUsed() string           { return "" }
func (noRecents) SetLastUsed(string)         {}

// newLibrary makes a library in a fresh folder, its settings and session as prepare leaves them
// (nil leaves them as they are made), closes it, and returns its folder.
func newLibrary(t *testing.T, prepare func(state services.StateService)) string {
	t.Helper()
	dir := t.TempDir()
	lib, err := testLibraries().Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	if prepare != nil {
		state, err := services.NewStateService(lib.Store(), dir, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		prepare(state)
	}
	return dir
}

// newProvider is the provider wiring builds over the library at dir, not started, and closed when
// the test ends.
func newProvider(t *testing.T, dir string, wiring *Wiring) *ServiceProvider {
	t.Helper()
	lib, err := testLibraries().Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := wiring.NewServiceProvider(lib)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}
