package requesthandlers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-chi/chi/v5"

	"sieve/sieve"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/ink"
	"sieve/sieve/ink/link"
	"sieve/sieve/ink/radio"
	"sieve/sieve/notebook"
	"sieve/sieve/notebook/notebooktest"
	"sieve/sieve/protocol"
	"sieve/sieve/services"
	"sieve/store"
)

// The companion's ids in these tests.
var (
	inkKey    = link.Key{'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j'}
	inkNoteID = inkID(0xa0)
	inkPage1  = inkID(0x11)
	inkPage2  = inkID(0x12)
)

func inkID(n byte) link.ID     { return link.ID{0x01, 0x9a, 6: 0x70, 8: 0x80, 15: n} }
func inkStroke(n byte) link.ID { return inkID(0x40 + n) }

// inkLog is a note's log: a header, page 1, and then ops, numbered from seq 1.
func inkLog(ops ...link.Record) []link.Record {
	records := append([]link.Record{
		{Op: link.OpNoteHeader, Note: inkNoteID, CreatedMillis: 1_700_000_000_000, Title: "Ideas", PageAspect: 0.75,
			Device: link.Device{ID: "d", Name: "Note Air 2", Model: "ONYX"}},
		{Op: link.OpPageAdd, Page: inkPage1, Bounds: link.BoundsFixed},
	}, ops...)
	for i := range records {
		records[i].Seq = uint32(i + 1)
	}
	return records
}

func inkStrokeAdd(page, stroke link.ID) link.Record {
	return link.Record{Op: link.OpStrokeAdd, Page: page, Stroke: stroke, Tool: link.ToolPen, WidthClass: 2, StartMillis: 5,
		Points: []link.Point{{X: 0.25, Y: 0.5, Pressure: 0.75}}}
}

// inkSieve is a Sieve's services with Ink enabled under inkKey, its tablet a scripted companion
// reached through a radio in memory.
type inkSieve struct {
	t         *testing.T
	sp        *sieve.ServiceProvider
	companion *link.ScriptedCompanion
}

// newInkSieve is the services provide builds over a radio reaching a companion serving records,
// every link reporting identity, with Ink enabled under inkKey; the ink-page kind is the service's,
// as the composition root wires it. A service wired to transcribe has the kinds a transcript holds
// registered beside it.
func newInkSieve(t *testing.T, records []link.Record, identity string, provide func(tablets radio.Radio) *sieve.ServiceProvider) *inkSieve {
	t.Helper()
	s := &inkSieve{t: t, companion: link.NewScriptedCompanion(inkKey, inkNoteID, inkPage1, records)}
	sp := provide(radio.NewMemory(identity, s.companion.Serve))
	s.sp = sp
	if _, err := sp.State.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink = domain.InkSettings{Enabled: true, Key: inkKey.Text()}
	}); err != nil {
		t.Fatal(err)
	}
	if sp.Notebooks.Transcripts() != nil {
		sp.Registry.Register(processors.NewDiagramProcessor(block.BlockServices{}))
	}
	sp.Registry.Register(sp.Notebooks.PageKind())
	return s
}

func (s *inkSieve) start() {
	s.t.Helper()
	if err := s.sp.Notebooks.Start(); err != nil {
		s.t.Fatal(err)
	}
}

// container is the uuid of the container holding the note; it fails unless one note is held.
func (s *inkSieve) container() string {
	s.t.Helper()
	notes := s.sp.Notebooks.Status().Notes
	if len(notes) != 1 {
		s.t.Fatalf("notes %+v", notes)
	}
	return notes[0].UUID
}

// view is the uuid of the Live view.
func (s *inkSieve) view() string { return s.sp.Notebooks.LiveView().UUID() }

// transcribing wires transcriber as the transcriber of the notes' pages, their images drawn by
// pngDrawer, as the composition root wires the page transcripts.
func transcribing(transcriber notebook.PageTranscriber) func(*notebook.Wiring) {
	return func(w *notebook.Wiring) {
		w.Transcriber, w.Drawer = transcriber, pngDrawer{}
	}
}

// naming wires describer as the describer of the notes, their naming jobs run on engine and their
// pages drawn by drawer.
func naming(describer notebook.NoteDescriber, engine *services.JobEngine, drawer notebook.PageDrawer) func(*notebook.Wiring) {
	return func(w *notebook.Wiring) {
		w.Describer, w.Engine, w.Drawer = describer, engine, drawer
	}
}

// pageStatus is the status of the job of page of the note in container note, as its kind reads it.
func (s *inkSieve) pageStatus(note string, page link.ID) string {
	s.t.Helper()
	nb, err := s.sp.Notebooks.Load(note)
	if err != nil {
		s.t.Fatal(err)
	}
	pg, _ := nb.Page(page.String())
	return notebook.NewInkPageKind(s.sp.Registry).Status(&pg)
}

// inkSyncRig is an inkSieve built inside a synctest bubble, whose sessions sync the note.
type inkSyncRig struct{ *inkSieve }

// newInkSyncRig is the rig over a store of its own, its notebook service wired as each of wire
// leaves it.
func newInkSyncRig(t *testing.T, records []link.Record, wire ...func(*notebook.Wiring)) *inkSyncRig {
	t.Helper()
	return newInkSyncRigOver(t, records, newTestFileStore(t), "companion", wire...)
}

// newInkSyncRigOver is newInkSyncRig over the store st, whose radio reports identity for the
// tablet it reaches.
func newInkSyncRigOver(t *testing.T, records []link.Record, st store.Store, identity string, wire ...func(*notebook.Wiring)) *inkSyncRig {
	t.Helper()
	provide := func(tablets radio.Radio) *sieve.ServiceProvider { return newTestProvider(t, st, 0, tablets, wire...) }
	return &inkSyncRig{inkSieve: newInkSieve(t, records, identity, provide)}
}

// settled is the service's status once the bubble has settled; it fails the test unless ok holds
// of it.
func (rig *inkSyncRig) settled(what string, ok func(notebook.Status) bool) notebook.Status {
	rig.t.Helper()
	synctest.Wait()
	st := rig.sp.Notebooks.Status()
	if !ok(st) {
		rig.t.Fatalf("not %s: %+v", what, st)
	}
	return st
}

// session runs one session that serves records as the note's log, until it has done all it can,
// then stops the service. It fails unless the note records' header names was caught up to their
// last seq.
func (rig *inkSyncRig) session(records []link.Record) {
	rig.t.Helper()
	rig.companion.SetRecords(records)
	rig.start()
	head := records[len(records)-1].Seq
	rig.settled("caught up", func(st notebook.Status) bool {
		for _, n := range st.Notes {
			if n.Title == records[0].Title {
				return st.Link.Phase == ink.LinkConnected && n.Seq == head
			}
		}
		return false
	})
	rig.sp.Notebooks.Stop()
}

// transcribed has the transcriber the rig is wired with transcribe page 1 of the note in container,
// asked for as a page's retry asks; it fails unless the page's transcript is then complete.
func (rig *inkSyncRig) transcribed(container string) {
	rig.t.Helper()
	if err := rig.sp.Editor.RetryBlockJob(container, inkPage1.String()); err != nil {
		rig.t.Fatal(err)
	}
	synctest.Wait()
	if got := rig.pageStatus(container, inkPage1); got != block.BlockStatusComplete {
		rig.t.Fatalf("the page asked for is %s", got)
	}
}

// inkRoutes serves, with no socket, the Ink handler's routes over sp and the views beside them a
// notebook's tests read: its Meta panel and its context menu's dialogs.
type inkRoutes struct {
	t *testing.T
	r chi.Router
}

func newInkRoutes(t *testing.T, sp *sieve.ServiceProvider) inkRoutes {
	t.Helper()
	tmpl, err := NewTemplates(os.DirFS(".."))
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	(&InkHandler{ServiceProvider: sp, Tmpl: tmpl}).RegisterPaths(r)
	(&MetaHandler{ServiceProvider: sp, Tmpl: tmpl}).RegisterPaths(r)
	(&ContextMenuHandler{ServiceProvider: sp, Tmpl: tmpl}).RegisterPaths(r)
	return inkRoutes{t: t, r: r}
}

// serve answers a request of method on path, which has no body, with its status and body.
func (rt inkRoutes) serve(method, path string) (int, string) {
	rec := httptest.NewRecorder()
	rt.r.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec.Code, rec.Body.String()
}

// pngDrawer draws every page as the PNG signature and its key.
type pngDrawer struct{}

func (pngDrawer) Drawn(string, notebook.DrawnPage) error { return nil }

func (pngDrawer) DrawPage(_ context.Context, page notebook.PageDrawing) ([]byte, error) {
	return append([]byte("\x89PNG\r\n\x1a\n"), page.Key...), nil
}

// cannedTranscriber transcribes every page as the same heading and Mermaid diagram, and counts its transcripts.
type cannedTranscriber struct {
	mu    sync.Mutex
	calls int
}

func (r *cannedTranscriber) Tier() domain.Tier { return domain.TierSmart }
func (r *cannedTranscriber) TranscribePage(string, domain.Address) (domain.PageTranscript, error) {
	r.mu.Lock()
	r.calls++
	r.mu.Unlock()
	return domain.PageTranscript{Parts: []domain.TranscriptPart{
		{Type: domain.TranscriptPartText, Markdown: "# Kitchen\n\nTiles [?] by Friday."},
		{Type: domain.TranscriptPartDiagram, Language: "mermaid", Source: "flowchart TD\n  A --> B"},
	}}, nil
}

func (r *cannedTranscriber) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

// namingDescriber names every note the same.
type namingDescriber struct{}

func (namingDescriber) Tier() domain.Tier { return domain.TierSmart }
func (namingDescriber) DescribeNote(string, []domain.Address) (domain.NoteMetadata, error) {
	return domain.NoteMetadata{Title: "Kitchen extension planning", Keywords: []string{"budget, rough"}}, nil
}

// A note is shown by its tablet's title until Sieve names it, and by that name after: in the
// sidebar's Ink section, in the tab strip, where a tab already open takes the name, in a tab opened afresh, on the note's own socket, which loads it under its
// tablet's title, and on the workspace socket, which is told the name once it is given.
func TestWS_Ink_ANoteIsShownByTheNameSieveGaveIt(t *testing.T) {
	records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
	engine := services.NewJobEngine(nil, 1, nil)
	t.Cleanup(engine.Stop)
	w := newInkWireOver(t, newTestFileStore(t), records, nil, naming(namingDescriber{}, engine, pngDrawer{}))
	note := w.container()
	tmpl, err := NewTemplates(os.DirFS(".."))
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	(&TabHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
	(&InkHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
	views := httptest.NewServer(r)
	defer views.Close()
	shown := func(path string) string {
		t.Helper()
		status, body := do(t, http.MethodGet, views.URL+path, "", "")
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, status, body)
		}
		return body
	}
	open := func() domain.Tab { return openTab(t, w.sp, note) }
	if tab := open(); tab.DisplayName != "Ideas" {
		t.Errorf("an unnamed note's tab is %q", tab.DisplayName)
	}
	if _, err := w.sp.State.UpdateSession(func(expanded *domain.Session) {
		expanded.SetFolderOpen(inkTreeID, true)
	}); err != nil {
		t.Fatal(err)
	}
	if loaded, err := w.sp.Editor.Load(note); err != nil || loaded.Container.Name() != "Ideas" {
		t.Errorf("an unnamed note loads as %+v, %v", loaded.Container, err)
	}
	workspace := dialWorkspaceWS(t, w.srv)
	defer workspace.Close()
	for _, path := range []string{"/ui/views/sidebar/ink", "/ui/views/tabs"} {
		if body := shown(path); !strings.Contains(body, "Ideas") {
			t.Errorf("%s does not show the tablet's title:\n%s", path, body)
		}
	}

	if _, err := w.sp.State.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink.SettleSeconds = 1
	}); err != nil {
		t.Fatal(err)
	}
	w.start()
	for named := ""; named != "Kitchen extension planning"; {
		updated := readUntil(t, workspace, protocol.TypeContainerUpdated, frameWait)
		if updated["uuid"] != note {
			t.Errorf("container-updated of %v, want %s", updated["uuid"], note)
		}
		named, _ = updated["name"].(string)
	}
	// The workspace is told the name when the notebook is written, inside the naming job; the
	// job goes on to give the name to the note's open tabs, and has done so once it has ended.
	drainAIJobs(t, engine)
	for _, path := range []string{"/ui/views/sidebar/ink", "/ui/views/tabs"} {
		if body := shown(path); !strings.Contains(body, "Kitchen extension planning") || strings.Contains(body, ">Ideas<") {
			t.Errorf("%s does not show the note's name:\n%s", path, body)
		}
	}
	if tab := open(); tab.DisplayName != "Kitchen extension planning" {
		t.Errorf("a named note's tab is %q", tab.DisplayName)
	}
	if _, err := w.sp.State.UpdateSession(func(s *domain.Session) {
		*s = domain.Session{}
	}); err != nil {
		t.Fatal(err)
	}
	if tab := open(); tab.DisplayName != "Kitchen extension planning" {
		t.Errorf("a named note's tab opened afresh is %q", tab.DisplayName)
	}
}

// A notebook's Meta tab shows, read-only, its name and its tablet's title where they differ, its
// summary, keywords and categories, the AI's CLI and when it described the note, device, pages,
// when it was created and last written, by its newest stroke, erased or not, the seq it is synced to
// and the seq it is described as of, or that it is not yet named, and its uuid, with a button that names it now
// through its describe route and says what came of that beside itself; it refreshes on the ink
// invalidation, and History and Assets are not offered. The Live view's tab shows no meta.
func TestMetaPanel_ShowsANotebooksMetadata(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		later := inkStrokeAdd(inkPage1, inkStroke(2))
		later.StartMillis = 3 * 24 * 3600 * 1000
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), later, inkStrokeAdd(inkPage1, inkStroke(3)),
			link.Record{Op: link.OpStrokeRemove, Page: inkPage1, Stroke: inkStroke(2)})
		rig := newInkSyncRig(t, records)
		rig.session(records)
		note, view := rig.container(), rig.view()
		created := time.UnixMilli(1_700_000_000_000)
		routes := newInkRoutes(t, rig.sp)
		if _, err := rig.sp.State.UpdateSession(func(s *domain.Session) {
			*s = domain.Session{Tabs: []domain.Tab{
				{ID: note, Kind: string(notebook.KindDigitalNote), DisplayName: "Ideas"}, {ID: view, Kind: string(notebook.KindLive), DisplayName: "Live"},
			}}
		}); err != nil {
			t.Fatal(err)
		}
		panel := func(uuid, tab string) string {
			t.Helper()
			status, body := routes.serve(http.MethodGet, "/ui/views/meta?uuid="+uuid+"&tab="+tab)
			if status != http.StatusOK {
				t.Fatalf("GET meta: %d %s", status, body)
			}
			return body
		}
		row := func(label, value string) string {
			return label + `</span>
  <span class="text-tn-text text-base break-words flex-1">` + value + `</span>`
		}
		button := `data-action="name-now" data-uuid="` + note + `" data-failure="Could not name this notebook"`
		refresh := metaRefresh(note)
		unnamed := panel(note, "history")
		for _, want := range []string{row("Name", "Ideas"), row("Keywords", "—"), row("Categories", "—"), row("Pages", "1"),
			row("Synced to", fmt.Sprintf("seq %d", len(records))), row("Described as of", "not yet named"), note, button,
			row("CLI", "—"), row("AI described", "—"), row("Created", metaFmtTime(created)), row("Last written", metaFmtTime(created.AddDate(0, 0, 3))),
			">Refresh name and summary<", "data-meta-name-now-status", refresh, `data-active-tab="meta"`} {
			if !strings.Contains(unnamed, want) {
				t.Errorf("an unnamed notebook's panel lacks %q:\n%s", want, unnamed)
			}
		}
		for _, absent := range []string{"Tablet title", ">History<", ">Assets<", "Focus count"} {
			if strings.Contains(unnamed, absent) {
				t.Errorf("an unnamed notebook's panel shows %q", absent)
			}
		}

		if _, err := notebooktest.Describe(rig.sp.Store, rig.sp.Notebooks, note, domain.NoteMetadata{Title: "Kitchen extension planning", Summary: "Plans.",
			Keywords: []string{"extension", "budget"}, Categories: []string{"Home"}, CLI: "claude"}, 1); err != nil {
			t.Fatal(err)
		}
		seedStoredMeta(t, rig.sp, note, "ai_last_evaluated", time.Date(2026, 12, 3, 9, 42, 0, 0, time.Local).Format(domain.MetaAiTimeLayout))
		named := panel(note, "meta")
		for _, want := range []string{row("Name", "Kitchen extension planning"), row("Tablet title", "Ideas"), "Plans.",
			">extension<", ">budget<", "data-meta-categories", ">Home<", row("Described as of", "seq 1"),
			row("CLI", "claude"), row("AI described", "Dec 3, 2026, 9:42 AM")} {
			if !strings.Contains(named, want) {
				t.Errorf("a named notebook's panel lacks %q:\n%s", want, named)
			}
		}
		if live := panel(view, "meta"); !strings.Contains(live, "No meta") || strings.Contains(live, "Refresh name and summary") {
			t.Errorf("the Live view's panel is\n%s", live)
		}
	})
}

// While its tablet is connected and offers it, a notebook's Delete is refused everywhere: its row
// says why, the dialog says why and offers no Delete, and the route answers 409 with the same
// words, leaving the container held.
func TestInkDelete_IsRefusedWhileTheTabletOffersTheNotebook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		rig := newInkSyncRig(t, records)
		routes := newInkRoutes(t, rig.sp)
		rig.start()
		rig.settled("caught up", func(st notebook.Status) bool {
			return st.Link.Phase == ink.LinkConnected && len(st.Notes) == 1 && st.Notes[0].Seq == uint32(len(records))
		})
		uuid := rig.container()
		if _, err := rig.sp.State.UpdateSession(func(session *domain.Session) {
			session.OpenFolders = append(session.OpenFolders, inkTreeID)
		}); err != nil {
			t.Fatal(err)
		}

		refused := strings.ReplaceAll(inkDeleteRefused, "'", "&#39;")
		if _, row := routes.serve(http.MethodGet, "/ui/views/sidebar/ink"); !strings.Contains(row, `data-ctx-delete-refused="`+refused+`"`) {
			t.Errorf("the row does not say Delete is refused:\n%s", row)
		}
		status, body := routes.serve(http.MethodGet, "/ui/views/sidebar/dialog/delete?id="+uuid+"&name=Strokes&type=notebook")
		if status != http.StatusOK || !strings.Contains(body, refused) || strings.Contains(body, `type="submit"`) {
			t.Errorf("the dialog: %d\n%s", status, body)
		}
		status, body = routes.serve(http.MethodDelete, "/api/ink/notes/"+uuid)
		if status != http.StatusConflict || strings.TrimSpace(body) != inkDeleteRefused {
			t.Errorf("the route answered %d %q", status, body)
		}
		if _, err := rig.sp.Notebooks.Load(uuid); err != nil {
			t.Errorf("a refused delete removed the notebook: %v", err)
		}
	})
}

// inkWire is the document wire's harness with Ink enabled over a store into which a session in a
// synctest bubble has already synced the note: its service, built afresh over that store, has not
// been started.
type inkWire struct {
	*inkSieve
	srv *httptest.Server
	// doc is the uuid of the harness's buffer: a container that holds no note.
	doc string
}

// newInkWire is the wire over a store into which a session has synced records, each of prepare
// having then run on the rig that synced them, inside its bubble.
func newInkWire(t *testing.T, records []link.Record, prepare ...func(*inkSyncRig)) *inkWire {
	t.Helper()
	return newInkWireOver(t, newTestFileStore(t), records, nil, nil, prepare...)
}

// newInkWireOver is newInkWire over the store st, the notebook service of the rig that synced the
// records wired as prepared leaves it and the wire's as served leaves it; nil leaves either as it is.
func newInkWireOver(t *testing.T, st store.Store, records []link.Record, prepared, served func(*notebook.Wiring),
	prepare ...func(*inkSyncRig)) *inkWire {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		rig := newInkSyncRigOver(t, records, st, "companion", wiring(prepared)...)
		rig.session(records)
		for _, p := range prepare {
			p(rig)
		}
	})
	w := &inkWire{}
	w.inkSieve = newInkSieve(t, records, "companion", func(tablets radio.Radio) *sieve.ServiceProvider {
		var sp *sieve.ServiceProvider
		w.srv, sp, _, w.doc = newWsTestServerOver(t, 0, nil, st, tablets, testSpellService(), wiring(served)...)
		return sp
	})
	return w
}

// wiring is wire as the rigs take it: none when it is nil.
func wiring(wire func(*notebook.Wiring)) []func(*notebook.Wiring) {
	if wire == nil {
		return nil
	}
	return []func(*notebook.Wiring){wire}
}

// uuidGuardStore is a store that records every call naming the uuid it guards, which is a uuid no
// store holds: each such call is a lookup a file store answers by scanning the disk.
type uuidGuardStore struct {
	store.Store
	mu      sync.Mutex
	guarded string
	asked   []string
}

func (g *uuidGuardStore) guard(uuid string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.guarded = uuid
}

func (g *uuidGuardStore) note(call, uuid string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if uuid != "" && uuid == g.guarded {
		g.asked = append(g.asked, call)
	}
}

func (g *uuidGuardStore) calls() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.asked...)
}

func (g *uuidGuardStore) LoadByUUID(uuid string) (store.Storable, error) {
	g.note("LoadByUUID", uuid)
	return g.Store.LoadByUUID(uuid)
}

func (g *uuidGuardStore) Load(cat store.Category, key string) (store.Storable, error) {
	g.note("Load", key)
	return g.Store.Load(cat, key)
}

func (g *uuidGuardStore) LoadAsset(cat store.Category, uuid, key string) (store.AssetStorable, error) {
	g.note("LoadAsset", uuid)
	return g.Store.LoadAsset(cat, uuid, key)
}

func (g *uuidGuardStore) AppendAsset(cat store.Category, uuid, key string, data []byte) (store.AssetStorable, error) {
	g.note("AppendAsset", uuid)
	return g.Store.AppendAsset(cat, uuid, key, data)
}

func (g *uuidGuardStore) CreateAsset(cat store.Category, parent, id string, body []byte) (store.AssetStorable, error) {
	g.note("CreateAsset", parent)
	return g.Store.CreateAsset(cat, parent, id, body)
}

func (g *uuidGuardStore) DeleteAsset(cat store.Category, uuid, key string) error {
	g.note("DeleteAsset", uuid)
	return g.Store.DeleteAsset(cat, uuid, key)
}

func (g *uuidGuardStore) LoadFolder(cat store.Category, key string) (store.FolderStorable, error) {
	g.note("LoadFolder", key)
	return g.Store.LoadFolder(cat, key)
}

// No path a Live tab takes asks the store for the Live view's uuid, which no store holds: opening
// it, its load, its page, switching to another tab and back, its meta panel by uuid and
// as the active tab, the tab strip's status refresh, the dwell ping, the Ink and Library sidebars
// and the view's own refresh each decide by what the tab or node is first.
func TestWS_Ink_NoPathOfALiveTabAsksTheStoreForIt(t *testing.T) {
	guard := &uuidGuardStore{Store: newTestFileStore(t)}
	records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
	w := newInkWireOver(t, guard, records, nil, nil)
	note, view := w.container(), w.view()
	guard.guard(view)
	w.companion.Live = true
	w.start()
	waitFor(t, func() bool { return w.sp.Notebooks.LiveNote() == note }, "the Live view never mirrored the note")

	tmpl, err := NewTemplates(os.DirFS(".."))
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	(&NoteHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
	(&MetaHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
	(&TabHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
	(&SideBarHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
	(&InkHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
	views := httptest.NewServer(r)
	defer views.Close()
	get := func(path string) {
		t.Helper()
		if status, body := do(t, http.MethodGet, views.URL+path, "", ""); status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, status, body)
		}
	}
	open := func(uuid string) { openTab(t, w.sp, uuid) }

	for i := 0; i < 3; i++ {
		open(view)
		if loaded, err := w.sp.Editor.Load(view); err != nil || loaded.Container != nil {
			t.Fatalf("the Live view loads %+v, %v", loaded, err)
		}
		if _, err := w.sp.Notebooks.InkPage(view, inkPage1.String(), ""); err != nil {
			t.Fatalf("the Live view's page: %v", err)
		}
		w.sp.Editor.Focus(view)
		get("/ui/views/meta?uuid=" + view)
		get("/ui/views/meta")
		get("/ui/views/tabs")
		get("/ui/views/sidebar/ink")
		get("/ui/views/sidebar")
		if err := w.sp.Editor.Refresh(view); err != nil {
			t.Fatal(err)
		}
		open(note)
	}
	if asked := guard.calls(); len(asked) != 0 {
		t.Errorf("the store was asked for the Live view's uuid by %v", asked)
	}
}

// A page's transcript is copied by NewDocumentFromTranscript into a document of its own, named for
// the note and the page, holding the transcript's blocks, leaving the note's transcript as it was.
// A container holding no note is refused.
func TestInkTranscript_IsCopiedIntoADocumentOfItsOwn(t *testing.T) {
	records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
	transcriber := &cannedTranscriber{}
	w := newInkWireOver(t, newTestFileStore(t), records, transcribing(&cannedTranscriber{}), transcribing(transcriber),
		func(rig *inkSyncRig) { rig.transcribed(rig.container()) })
	note := w.container()

	uuid, err := w.sp.Editor.NewDocumentFromTranscript(note, inkPage1.String())
	if err != nil || uuid == "" || uuid == note {
		t.Fatalf("new document: %q, %v", uuid, err)
	}
	doc, err := w.sp.Documents.LoadByUUID(uuid)
	if err != nil || doc.Meta().DisplayName() != "Ideas — page 1" {
		t.Fatalf("the new document: %v, %v", doc, err)
	}
	openTab(t, w.sp, uuid)
	loaded, err := w.sp.Editor.Load(uuid)
	if err != nil || loaded.Container.Name() != "Ideas — page 1" || len(loaded.Blocks) != 2 ||
		loaded.Blocks[0].Attrs["content"] != "# Kitchen\n\nTiles [?] by Friday." {
		t.Errorf("the new document loads as %+v, %v", loaded, err)
	}
	if got := w.pageStatus(note, inkPage1); got != block.BlockStatusComplete || transcriber.count() != 0 {
		t.Errorf("the note's transcript after New document: %q, %d transcripts", got, transcriber.count())
	}

	if made, err := w.sp.Editor.NewDocumentFromTranscript(w.doc, inkPage1.String()); err == nil {
		t.Errorf("a document's transcript made %q", made)
	}
}

// A notebook loads as its pages in its order, any number of them, none included, under the
// notebook's own kind; each page names its origin in the notebook and its own log, which the
// session kept.
func TestLoad_ANotebookOpensAsItsPages(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ops   []link.Record
		pages []string
	}{
		{"of no pages", []link.Record{{Op: link.OpPageRemove, Page: inkPage1}}, nil},
		{"of several pages", []link.Record{{Op: link.OpPageAdd, Page: inkPage2, Index: 1, Bounds: link.BoundsFixed}},
			[]string{inkPage1.String(), inkPage2.String()}},
		{"of a page placed before another", []link.Record{{Op: link.OpPageAdd, Page: inkPage2, Index: 0, Bounds: link.BoundsFixed}},
			[]string{inkPage2.String(), inkPage1.String()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newInkWire(t, inkLog(tc.ops...))
			openTab(t, w.sp, w.container())
			loaded, err := w.sp.Editor.Load(w.container())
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
				if blk.Attrs[notebook.AttrPageOrigin] != domain.NewLeafAddress(w.container(), blk.ID).String() ||
					blk.Attrs[notebook.AttrPageStrokes] != domain.NewLeafAddress(w.container(), log).String() {
					t.Errorf("page %v names origin %v and log %v", blk.ID, blk.Attrs[notebook.AttrPageOrigin], blk.Attrs[notebook.AttrPageStrokes])
				}
				if nb, err := w.sp.Notebooks.Load(w.container()); err != nil {
					t.Fatal(err)
				} else if _, err := w.sp.Store.LoadAsset(nb.Storable().Category(), nb.UUID(), log); err != nil {
					t.Errorf("page %v has no log: %v", blk.ID, err)
				}
			}
			if c := loaded.Container; c == nil || c.Kind() != notebook.KindDigitalNote || c.UUID() != w.container() || !slices.Equal(pages, tc.pages) {
				t.Errorf("loaded %+v, pages %v", c, pages)
			}
		})
	}
}
