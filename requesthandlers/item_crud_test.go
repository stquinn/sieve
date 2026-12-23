package requesthandlers

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"sieve/ident"
	"sieve/sieve"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// newItemServer boots the sidebar's item handlers over a real store and the
// real templates, so a CRUD round trip is proved against the bytes the app
// serves rather than a stand-in. A test that watches what the page is told
// hears the editor's container events (hearEvents).
func newItemServer(t *testing.T) (*httptest.Server, *sieve.ServiceProvider) {
	t.Helper()
	srv, sp, _ := newItemServerCountingJobs(t)
	return srv, sp
}

// drainAIJobs returns once every ai job submitted to engine before it has run to its end. engine
// runs its ai jobs on one worker, in turn, so a job submitted now runs after them.
func drainAIJobs(t *testing.T, engine services.JobEngine) {
	t.Helper()
	done := make(chan struct{})
	engine.Submit(services.JobDescriptor{Category: block.CategoryAI, Meta: domain.JobInfo{JobID: "drain"}, Job: services.NewJob("job", func() (any, error) {
		close(done)
		return nil, nil
	})})
	select {
	case <-done:
	case <-time.After(frameWait):
		t.Fatal("the jobs before the drain never ran out")
	}
}

// newItemServerCountingJobs is newItemServer that also counts the
// job tracker's transitions — what a close that files would move. Chats and
// notebooks open beside documents, the tab strip and the asset route are
// mounted, and the AI brain is absent, so a filing job that does run fails in
// its worker without a CLI.
func newItemServerCountingJobs(t *testing.T) (*httptest.Server, *sieve.ServiceProvider, *atomic.Int32) {
	t.Helper()
	fs, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	transitions := &countedJobs{}
	jobs := services.NewJobTracker(transitions)
	engine := services.NewJobEngine(map[string]int{block.CategoryAI: 1}, 1, jobs)
	t.Cleanup(engine.Stop)
	rig := newContainerRig(t, fs, 0, nil, func(w *editor.EditorWiring) {
		w.Jobs, w.Engine = jobs, engine
		w.Nodes = editor.NewRouter(editor.NewNotesSource(w.Documents, w.Registry), editor.NewChatSource(w.Chats, w.Registry), w.Notebooks.Source())
	})
	ds, notebooks, chats, containers, state, nodes := rig.ds, rig.notebooks, rig.chats, rig.containers, rig.state, rig.nodes
	tmpl, err := NewTemplates(os.DirFS(".."))
	if err != nil {
		t.Fatalf("NewTemplates: %v", err)
	}
	sp := &sieve.ServiceProvider{
		Registry: rig.registry, Store: fs, Documents: ds, State: state, Notebooks: notebooks, Chats: chats, Containers: containers, Events: rig.events,
		Editor: rig.es, Workspace: rig.ws, Jobs: jobs, Engine: engine,
		Nodes: nodes, Search: nodes,
		Assets: services.NewAssetService(fs, ""),
	}
	r := chi.NewRouter()
	(&SideBarHandler{ServiceProvider: sp, Tmpl: tmpl}).RegisterPaths(r)
	(&MetaHandler{ServiceProvider: sp, Tmpl: tmpl}).RegisterPaths(r)
	NewAssetHandler(sp, nil).RegisterPaths(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv, sp, &transitions.Int32
}

// countedJobs counts the snapshots a job tracker publishes: one per transition.
type countedJobs struct{ atomic.Int32 }

func (c *countedJobs) Publish(e domain.Event) {
	if _, ok := e.(services.JobsSnapshot); ok {
		c.Add(1)
	}
}

// openTab opens a tab of id, as the page's bound workspace does, and answers the tab, active now,
// as the page paints it.
func openTab(t *testing.T, sp *sieve.ServiceProvider, id string) editor.PageTab {
	t.Helper()
	session, err := sp.Workspace.OpenTab(id)
	if err != nil {
		t.Fatalf("OpenTab(%s): %v", id, err)
	}
	for _, tab := range session.Tabs {
		if tab.ID == session.Active {
			return tab
		}
	}
	t.Fatalf("OpenTab(%s) answered %+v, with no active tab", id, session)
	return editor.PageTab{}
}

// closeTabs closes the tabs of ids, as the page's bound workspace does.
func closeTabs(t *testing.T, sp *sieve.ServiceProvider, ids ...string) {
	t.Helper()
	if _, err := sp.Workspace.CloseTabs(ids); err != nil {
		t.Fatalf("CloseTabs(%v): %v", ids, err)
	}
}

// do sends one request and returns its status and body.
func do(t *testing.T, method, url, contentType, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	got, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(got)
}

// folderID finds a folder by display name in the listed tree.
func folderID(t *testing.T, sp *sieve.ServiceProvider, name string) string {
	t.Helper()
	entries, err := sp.Documents.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, e := range entries {
		if e.IsDir && e.Name == name {
			return e.ID
		}
	}
	return ""
}

// seedNotesInFolder creates the named folder, files a note per title under it,
// and returns the folder's id with the set of uuids it now holds.
func seedNotesInFolder(t *testing.T, sp *sieve.ServiceProvider, folderName string, titles ...string) (string, map[string]bool) {
	t.Helper()
	if err := sp.Documents.NewFolder(folderName); err != nil {
		t.Fatalf("NewFolder: %v", err)
	}
	folder := folderID(t, sp, folderName)
	if folder == "" {
		t.Fatal("created folder is not in the tree")
	}

	held := map[string]bool{}
	for _, name := range titles {
		doc := newBuffer(t, sp.Documents)
		var err error
		if doc, err = sp.Documents.Save(doc); err != nil {
			t.Fatalf("Save: %v", err)
		}
		// A buffer lives outside the library and folders are a library-side
		// notion, so file it before moving it under the folder. Rename comes
		// after: a document's directory is named for its display name, and two
		// same-minute notes would otherwise collide on the move.
		if doc, err = sp.Documents.File(doc.UUID()); err != nil {
			t.Fatalf("File: %v", err)
		}
		if _, err = sp.Documents.Rename(doc.UUID(), name); err != nil {
			t.Fatalf("Rename: %v", err)
		}
		if _, err := sp.Documents.Move(doc.UUID(), folderName); err != nil {
			t.Fatalf("Move: %v", err)
		}
		held[doc.UUID()] = true
	}
	return folder, held
}

// newSavedNote mints a buffer and persists it, returning its uuid.
func newSavedNote(t *testing.T, sp *sieve.ServiceProvider) string {
	t.Helper()
	doc := newBuffer(t, sp.Documents)
	doc, err := sp.Documents.Save(doc)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	return doc.UUID()
}

// Whether a row of the tree is expanded is set, not toggled, and answered with the tree; what says
// neither is refused and changes nothing.
func TestFolderPatch_SetsWhetherARowIsExpanded(t *testing.T) {
	srv, sp := newItemServer(t)
	folder, _ := seedNotesInFolder(t, sp, "Ideas", "First")
	for _, tc := range []struct {
		body   string
		status int
		open   []string
	}{
		{"open=true", http.StatusOK, []string{folder}},
		{"open=true", http.StatusOK, []string{folder}},
		{"name=Later", http.StatusBadRequest, []string{folder}},
		{"open=false", http.StatusOK, nil},
	} {
		status, body := do(t, http.MethodPatch, srv.URL+"/api/folder/"+folder, "application/x-www-form-urlencoded", tc.body)
		if status != tc.status || (status == http.StatusOK && !strings.Contains(body, ">Ideas<")) {
			t.Fatalf("%s: %d\n%s", tc.body, status, body)
		}
		if open := sp.State.LoadSession().OpenFolders; !slices.Equal(open, tc.open) {
			t.Errorf("after %s the expanded rows are %v, want %v", tc.body, open, tc.open)
		}
	}
}

// The Buffers item is the tree's last, below the library's folders and below an empty library's
// line, and there also when no buffer is. The tree holds it in a mount of its own that refreshes
// on the session and notes invalidations, which is also where the item is served. It lists every
// buffer by its display name, oldest made first, open in a tab or not, and nothing filed; expanding it is remembered
// as a folder's expansion is.
func TestBuffersSidebar_IsTheLastItemOfTheTreeAndListsEveryBuffer(t *testing.T) {
	srv, sp := newItemServer(t)
	get := func(path string) string {
		t.Helper()
		status, body := do(t, http.MethodGet, srv.URL+path, "", "")
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, status, body)
		}
		return body
	}
	mount := `<div id="sidebar-buffers" class="buffers-tree">`
	tree := get("/ui/views/sidebar")
	if at, empty := strings.Index(tree, mount), strings.Index(tree, "No filed documents yet"); empty < 0 || at < empty ||
		!strings.Contains(tree, `buffers-tree__count">0<`) || !strings.Contains(get("/ui/views/sidebar/buffers"), ">Buffers<") {
		t.Fatalf("an empty library's tree is\n%s", tree)
	}

	_, filed := seedNotesInFolder(t, sp, "Work", "Filed plan")
	buffer, err := sp.Workspace.NewContainer(domain.KindBuffer)
	if err != nil {
		t.Fatal(err)
	}
	open := openTab(t, sp, buffer.UUID()).ID
	closed := newSavedNote(t, sp)
	var names []string
	for _, id := range []string{open, closed} {
		doc, err := sp.Documents.LoadByUUID(id)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, doc.Meta().DisplayName())
	}

	status, body := do(t, http.MethodPatch, srv.URL+"/api/folder/"+buffersTreeID, "application/x-www-form-urlencoded", "open=true")
	if status != http.StatusOK {
		t.Fatalf("expanding Buffers: %d\n%s", status, body)
	}
	if at, folder := strings.Index(body, "buffers-tree__row"), strings.Index(body, ">Work<"); folder < 0 || at < folder {
		t.Errorf("the Buffers item is not below the folders:\n%s", body)
	}
	item := get("/ui/views/sidebar/buffers")
	for _, want := range []string{
		`title="` + names[0] + `"`, `title="` + names[1] + `"`, `buffers-tree__count">2<`,
		`data-ctx-id="` + open + `"`, `data-ctx-id="` + closed + `"`, "data-active",
	} {
		if !strings.Contains(item, want) {
			t.Errorf("no %q in\n%s", want, item)
		}
	}
	if at, later := strings.Index(item, `data-ctx-id="`+open+`"`), strings.Index(item, `data-ctx-id="`+closed+`"`); at < 0 || later < at {
		t.Errorf("the buffers are not oldest made first, though the later one was saved last:\n%s", item)
	}
	if strings.Contains(item, "Filed plan") || !strings.HasPrefix(names[0], "Untitled ") {
		t.Errorf("the item lists %v as\n%s", names, item)
	}
	for _, intent := range []domain.UserIntent{domain.IntentTrash, ""} {
		if _, err := sp.Documents.SetUserIntent(open, intent); err != nil {
			t.Fatalf("intent %q: %v", intent, err)
		}
		if marked := strings.Contains(get("/ui/views/sidebar/buffers"), `data-ctx-intent="trash"`); marked != (intent == "trash") {
			t.Errorf("after the intent %q the open buffer's row is marked trash: %v", intent, marked)
		}
	}

	for id := range filed {
		openTab(t, sp, id)
	}
	for _, id := range []string{open, closed} {
		if err := sp.Workspace.Delete(id); err != nil {
			t.Fatalf("delete %s: %v", id, err)
		}
	}
	if !strings.Contains(get("/ui/views/sidebar/buffers"), "No buffers") || !strings.Contains(get("/ui/views/sidebar"), "No buffers") {
		t.Error("the item went with the last buffer, or forgot it was expanded")
	}
}

// A notebook opens in a tab of its own kind through the one open route, named
// for the notebook; its asset is served; and closing the tab removes it and
// nothing else — no write, no filing job — while closing a buffer files it.
func TestContainerTab_OpensServesItsAssetAndClosesWithoutFiling(t *testing.T) {
	srv, sp, transitions := newItemServerCountingJobs(t)
	sp.Registry.Register(notebook.NewInkPageKind(sp.Registry))
	c := newStoredNotebook(t, sp.Store, sp.Notebooks, func(f *domain.NotebookFacts) { f.Title = "Ideas" })
	uuid := c.UUID()
	if _, err := (store.OwnedAssets{Store: sp.Store}).Save(c.Storable(), notebook.StrokesKey, []byte("12345")); err != nil {
		t.Fatalf("SaveAsset: %v", err)
	}

	if tab := openTab(t, sp, uuid); tab.Kind != domain.NotebookKind || tab.Name != "Ideas" {
		t.Errorf("the notebook's tab is %+v", tab)
	}
	tabs := sp.State.LoadSession().Tabs
	if len(tabs) != 1 || tabs[0].ID != uuid || tabs[0].Kind != domain.NotebookKind || tabs[0].IsDocument() {
		t.Fatalf("session tabs = %+v, want the container's tab, saved with its kind", tabs)
	}
	if page := sp.Workspace.Session(); len(page.Tabs) != 1 || page.Tabs[0].Kind != domain.NotebookKind {
		t.Errorf("the session given the page refreshed the container's tab away: %+v", page)
	}
	if status, body := do(t, http.MethodGet, srv.URL+"/ui/assets/"+uuid+"/strokes.jsonl", "", ""); status != http.StatusOK || body != "12345" {
		t.Errorf("asset = %d %q, want the container's bytes", status, body)
	}
	if resp, err := http.Get(srv.URL + "/ui/assets/" + uuid + "/strokes.jsonl"); err != nil {
		t.Errorf("asset: %v", err)
	} else {
		resp.Body.Close()
		if csp, sniff := resp.Header.Get("Content-Security-Policy"), resp.Header.Get("X-Content-Type-Options"); csp != "sandbox" || sniff != "nosniff" {
			t.Errorf("asset served with CSP %q and X-Content-Type-Options %q, want a sandboxed nosniff response", csp, sniff)
		}
	}

	before := transitions.Load()
	closeTabs(t, sp, uuid)
	sp.Editor.WaitForJobs()
	if got := transitions.Load(); got != before {
		t.Errorf("closing a notebook moved the job tracker %d time(s)", got-before)
	}
	if stored, err := sp.Notebooks.Load(uuid); err != nil || stored.Version() != c.Version() {
		t.Errorf("closing wrote the notebook: %v, %v", stored, err)
	}
	for _, tab := range sp.State.LoadSession().Tabs {
		if tab.ID == uuid {
			t.Fatalf("the container's tab survived its close")
		}
	}

	buffer := sp.State.LoadSession().Tabs[0].ID // the fresh buffer an emptied strip mints
	closeTabs(t, sp, buffer)
	waitFor(t, func() bool { return transitions.Load() > before }, "closing a buffer files it")
}

// A session written before tabs carried a kind is given the page as it was always read: every tab
// a document of its filed status.
func TestSession_ASessionWithoutKindsIsReadAsBefore(t *testing.T) {
	_, sp, _ := newItemServerCountingJobs(t)
	buf, err := sp.Documents.New(domain.KindBuffer)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := sp.State.UpdateSession(func(s *domain.Session) {
		*s = domain.Session{Tabs: []domain.Tab{
			{ID: buf.UUID(), Mode: "wysiwyg", Status: "unfiled"},
			{ID: "01a1adb4-6ba7-752e-888e-a38846df8200", Mode: "wysiwyg", Status: "filed"},
		}}
	}); err != nil {
		t.Fatalf("UpdateSession: %v", err)
	}
	var kinds []domain.ContainerKind
	for _, tab := range sp.Workspace.Session().Tabs {
		kinds = append(kinds, tab.Kind)
	}
	if want := []domain.ContainerKind{domain.KindBuffer, domain.KindNote}; !slices.Equal(kinds, want) {
		t.Errorf("the tabs are given the page as %v, want %v", kinds, want)
	}
}

// A tab is stamped as viewed when it becomes the active one — opened, opened again, made new, or
// made active by the close of the tab before it — and at no other time: a reorder, the session
// read and a close that leaves the active tab active stamp nothing. The stamp is saved in the
// session and given the page on the tab.
func TestSession_ATabIsStampedViewedWhenItBecomesActive(t *testing.T) {
	_, sp, _ := newItemServerCountingJobs(t)
	var docs []string
	for i := 0; i < 3; i++ {
		d, err := sp.Documents.New(domain.KindBuffer)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		docs = append(docs, d.UUID())
	}
	viewed := func() map[string]int64 {
		out := map[string]int64{}
		for _, tab := range sp.State.LoadSession().Tabs {
			out[tab.ID] = tab.LastViewed
		}
		return out
	}
	tick := func() { time.Sleep(2 * time.Millisecond) }

	for _, id := range docs {
		openTab(t, sp, id)
		tick()
	}
	first := viewed()
	if !(first[docs[0]] > 0 && first[docs[0]] < first[docs[1]] && first[docs[1]] < first[docs[2]]) {
		t.Fatalf("opening stamped %v", first)
	}
	openTab(t, sp, docs[0])
	tick()
	if again := viewed(); again[docs[0]] <= first[docs[2]] || again[docs[1]] != first[docs[1]] {
		t.Errorf("opening a tab again stamped %v", again)
	}

	before := viewed()
	if _, err := sp.Workspace.MoveTab(2, 0); err != nil {
		t.Fatalf("MoveTab: %v", err)
	}
	sp.Workspace.Session()
	closeTabs(t, sp, docs[1])
	if after := viewed(); !reflect.DeepEqual(after, map[string]int64{docs[0]: before[docs[0]], docs[2]: before[docs[2]]}) {
		t.Errorf("a reorder, a render and a close of another tab stamped %v, want %v", after, before)
	}

	session := sp.State.LoadSession()
	if session.ActiveID() != docs[0] || session.Tabs[1].ID != docs[0] {
		t.Fatalf("the session is %+v", session)
	}
	tick()
	closeTabs(t, sp, docs[0])
	if after := viewed(); sp.State.LoadSession().ActiveID() != docs[2] || after[docs[2]] <= before[docs[0]] {
		t.Errorf("the tab made active by a close is stamped %d, the closed one was %d", after[docs[2]], before[docs[0]])
	}

	tick()
	fresh, err := sp.Workspace.NewContainer(domain.KindBuffer)
	if err != nil {
		t.Fatalf("NewContainer: %v", err)
	}
	openTab(t, sp, fresh.UUID())
	session = sp.State.LoadSession()
	if fresh := session.Tabs[session.ActiveIdx]; fresh.LastViewed <= viewed()[docs[2]] {
		t.Errorf("a new note's tab is stamped %d", fresh.LastViewed)
	}
	for _, tab := range sp.Workspace.Session().Tabs {
		if tab.ID == docs[2] && tab.LastViewed != viewed()[docs[2]] {
			t.Errorf("the page is given the tab viewed at %d, want %d", tab.LastViewed, viewed()[docs[2]])
		}
	}
}

// A synced notebook's tab and the Live view's are given the page with their own kinds, and a
// notebook with no name and no title from its tablet reads as an untitled notebook, never as its
// kind.
func TestSession_NotebookTabsCarryTheirOwnKinds(t *testing.T) {
	_, sp, _ := newItemServerCountingJobs(t)
	sp.Registry.Register(notebook.NewInkPageKind(sp.Registry))
	c := newStoredNotebook(t, sp.Store, sp.Notebooks, func(f *domain.NotebookFacts) { f.Title = "" })
	if tab := openTab(t, sp, c.UUID()); tab.Name != "Untitled notebook" {
		t.Errorf("an untitled notebook's tab reads %q", tab.Name)
	}
	if _, err := sp.State.UpdateSession(func(session *domain.Session) {
		session.Tabs = append(session.Tabs, domain.Tab{ID: "v-live", Kind: domain.KindLive, DisplayName: "Live"})
	}); err != nil {
		t.Fatal(err)
	}
	tabs := sp.Workspace.Session().Tabs
	if len(tabs) != 2 || tabs[0].Kind != domain.NotebookKind || tabs[0].Name != "Untitled notebook" ||
		tabs[1].Kind != domain.KindLive || tabs[1].Name != "Live" {
		t.Errorf("the tabs are given the page as %+v", tabs)
	}
}

// The Chats item is the tree's, in a mount of its own that refreshes on the chats invalidation,
// which is also where the item is served, and is there while no chat is. It is a row that expands
// as a folder does, remembered; expanded it lists every chat by its name, newest first, through
// ChatService.Recent, marks the open tab's, and says at each row's right when its chat last changed.
func TestChatsSidebar_IsAnItemOfTheTreeAndListsEveryChatNewestFirst(t *testing.T) {
	srv, sp := newItemServer(t)
	get := func(path string) string {
		t.Helper()
		status, body := do(t, http.MethodGet, srv.URL+path, "", "")
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, status, body)
		}
		return body
	}
	mount := `<div id="sidebar-chats" class="ink-tree" hx-get="/ui/views/sidebar/chats" hx-trigger="` + chatsRefresh + `" hx-swap="innerHTML">`
	tree := get("/ui/views/sidebar")
	if at, empty := strings.Index(tree, mount), strings.Index(tree, "No filed documents yet"); at < 0 || empty < at {
		t.Fatalf("an empty library's tree is\n%s", tree)
	}
	if item := get("/ui/views/sidebar/chats"); !strings.Contains(item, ">Chats<") || strings.Contains(item, "<html") {
		t.Errorf("the item alone is\n%s", item)
	}

	var ids []string
	for _, title := range []string{"Alpha", "Beta"} {
		chat, err := sp.Chats.Rename(newChat(t, sp.Chats).UUID(), title)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, chat.UUID())
	}
	if strings.Contains(get("/ui/views/sidebar/chats"), "Alpha") {
		t.Error("the Chats item starts expanded")
	}
	if status, body := do(t, http.MethodPatch, srv.URL+"/api/folder/chats", "application/x-www-form-urlencoded", "open=true"); status != http.StatusOK ||
		!strings.Contains(body, "Alpha") || !strings.Contains(body, "No filed documents yet") {
		t.Fatalf("expanding Chats: %d\n%s", status, body)
	}
	openTab(t, sp, ids[0])
	item := get("/ui/views/sidebar/chats")
	beta, alpha := strings.Index(item, ">Beta<"), strings.Index(item, ">Alpha<")
	if beta < 0 || alpha < beta {
		t.Errorf("the chats are not newest first:\n%s", item)
	}
	for _, want := range []string{
		`data-ctx-id="` + ids[0] + `"
  data-ctx-type="chat"
  data-ctx-name="Alpha"
  data-active`,
		`window.sieveWorkspace.open('` + ids[1] + `')`,
		`<span class="ink-tree__label">Alpha</span>
  <span class="chats-tree__when">`,
	} {
		if !strings.Contains(item, want) {
			t.Errorf("no %q in\n%s", want, item)
		}
	}
}

// A chat's row says when the chat last changed, in the reader's zone: the time on the day it is
// read, the weekday on the six days before, and the day and month before those, or after the day
// it is read. A row whose chat does not say when it changed says nothing there.
func TestChatsSidebar_SaysWhenEachChatLastChanged(t *testing.T) {
	zone := time.FixedZone("reader", 2*60*60)
	now := time.Date(2026, time.November, 27, 9, 30, 0, 0, zone)
	for _, tc := range []struct {
		name     string
		modified string
		want     string
	}{
		{"earlier today", "2026-11-27T07:05:00Z", "09:05"},
		{"today in the reader's zone though yesterday in UTC", "2026-11-26T22:30:00Z", "00:30"},
		{"yesterday", "2026-11-26T12:00:00+02:00", "Thu"},
		{"six days before", "2026-11-21T23:59:00+02:00", "Sat"},
		{"a week before", "2026-11-20T10:00:00+02:00", "20 Nov"},
		{"a year before", "2025-08-21T10:00:00+02:00", "21 Aug"},
		{"after the day it is read", "2026-11-28T10:00:00+02:00", "28 Nov"},
		{"unknown", "", ""},
		{"unreadable", "yesterday", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (chatsSidebarView{}).changedAt(tc.modified, now); got != tc.want {
				t.Errorf("changedAt(%q) = %q, want %q", tc.modified, got, tc.want)
			}
		})
	}

	h, _ := newTestSettingsHandler(t)
	id := ident.New()
	var v chatsSidebarView
	v.show([]listedChat{
		{UUID: id, Title: "Parser error taxonomy", Modified: "2026-11-24T08:00:00+02:00"},
		{UUID: ident.New(), Title: "Undated"},
	}, domain.Session{OpenFolders: []string{chatsTreeID}}, now)
	var out strings.Builder
	if err := h.Tmpl.ExecuteTemplate(&out, "chats_sidebar.html", v); err != nil {
		t.Fatal(err)
	}
	if want := `<span class="ink-tree__label">Parser error taxonomy</span>
  <span class="chats-tree__when">Tue</span>`; !strings.Contains(out.String(), want) {
		t.Errorf("no %q in\n%s", want, out.String())
	}
	if n := strings.Count(out.String(), "chats-tree__when"); n != 1 {
		t.Errorf("%d rows say when they changed, want only the dated one:\n%s", n, out.String())
	}
}

// The Chats item lists its chats most recently changed first under quiet headings, Today,
// Yesterday and Earlier as the reader's day falls, a heading shown only over chats, each row keeping
// its time at its right; a chat that does not say when it changed is listed under Earlier.
func TestChatsSidebar_GroupsTheChatsByTheDayTheyLastChanged(t *testing.T) {
	zone := time.FixedZone("reader", 2*60*60)
	now := time.Date(2026, time.November, 27, 9, 30, 0, 0, zone)
	hit := func(title, modified string) listedChat {
		return listedChat{UUID: ident.New(), Title: title, Modified: modified}
	}
	today, todayEarlier := hit("This morning", "2026-11-27T07:05:00Z"), hit("Just after midnight", "2026-11-26T22:30:00Z")
	yesterday := hit("From yesterday", "2026-11-26T12:00:00+02:00")
	lastWeek, undated := hit("Last week", "2026-11-20T10:00:00+02:00"), hit("Undated", "")
	for _, tc := range []struct {
		name string
		hits []listedChat
		want map[string][]string
	}{
		{"every group", []listedChat{today, todayEarlier, yesterday, lastWeek, undated}, map[string][]string{
			"Today": {"This morning", "Just after midnight"}, "Yesterday": {"From yesterday"}, "Earlier": {"Last week", "Undated"}}},
		{"no chat today", []listedChat{yesterday, lastWeek}, map[string][]string{"Yesterday": {"From yesterday"}, "Earlier": {"Last week"}}},
		{"only today", []listedChat{today}, map[string][]string{"Today": {"This morning"}}},
		{"no chats", nil, map[string][]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v chatsSidebarView
			v.show(tc.hits, domain.Session{OpenFolders: []string{chatsTreeID}}, now)
			got := map[string][]string{}
			var order []string
			for _, g := range v.Groups {
				order = append(order, g.Heading)
				for _, c := range g.Chats {
					got[g.Heading] = append(got[g.Heading], c.Title)
				}
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("groups = %v, want %v", got, tc.want)
			}
			if !slices.IsSortedFunc(order, func(a, b string) int {
				rank := map[string]int{"Today": 0, "Yesterday": 1, "Earlier": 2}
				return rank[a] - rank[b]
			}) {
				t.Errorf("headings in the order %v", order)
			}
		})
	}

	h, _ := newTestSettingsHandler(t)
	var v chatsSidebarView
	v.show([]listedChat{today, lastWeek}, domain.Session{OpenFolders: []string{chatsTreeID}}, now)
	var out strings.Builder
	if err := h.Tmpl.ExecuteTemplate(&out, "chats_sidebar.html", v); err != nil {
		t.Fatal(err)
	}
	item := out.String()
	todayAt, morning, earlierAt, week := strings.Index(item, ">Today<"), strings.Index(item, ">This morning<"), strings.Index(item, ">Earlier<"), strings.Index(item, ">Last week<")
	if todayAt < 0 || morning < todayAt || earlierAt < morning || week < earlierAt || strings.Contains(item, ">Yesterday<") {
		t.Errorf("the item is not grouped under its headings:\n%s", item)
	}
	if want := `<span class="ink-tree__label">This morning</span>
  <span class="chats-tree__when">09:05</span>`; !strings.Contains(item, want) {
		t.Errorf("a row lost its time: no %q in\n%s", want, item)
	}
}

// answeredChatExchange is an exchange of a chat with its answer: a completed ai-block whose
// question and answer are each one prose element.
func answeredChatExchange(question, answer string) domain.SieveBlock {
	b := domain.NewSieveBlock(block.KindAIBlock, "", map[string]interface{}{"status": string(domain.BlockStatusComplete)})
	b.SetElements(block.QuestionAttr, domain.Elements{domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": question})})
	b.SetElements(block.AnswerAttr, domain.Elements{domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": answer})})
	return b
}

// A chat opens in a tab of its own, made active and named by the chat, which the page was told
// made. A chat is never a buffer: closing its tab files nothing and keeps the chat.
func TestChatTab_OpensAsAChatAndIsNeverABuffer(t *testing.T) {
	_, sp, transitions := newItemServerCountingJobs(t)
	heard := hearEvents(sp.Editor)

	chat, err := sp.Chats.New(domain.ChatKind)
	if err != nil {
		t.Fatal(err)
	}
	id := chat.UUID()
	if made := heard.updated(t, id); made.Kind != domain.ChatKind || !made.Created {
		t.Errorf("told %+v, want the chat made", made)
	}
	if tab := openTab(t, sp, id); tab.ID != id || tab.Kind != domain.ChatKind || tab.Name != "Untitled chat" {
		t.Errorf("the chat's tab is given the page as %+v", tab)
	}
	tabs := sp.State.LoadSession().Tabs
	if len(tabs) != 1 || tabs[0].ID != id || tabs[0].Kind != domain.ChatKind || tabs[0].IsDocument() || tabs[0].DisplayName != "Untitled chat" {
		t.Fatalf("session tabs = %+v, want the chat's tab", tabs)
	}

	before := transitions.Load()
	closeTabs(t, sp, id)
	sp.Editor.WaitForJobs()
	if got := transitions.Load(); got != before {
		t.Errorf("closing a chat's tab moved the job tracker %d time(s)", got-before)
	}
	if _, err := sp.Chats.Load(id); err != nil {
		t.Errorf("closing the tab deleted the chat: %v", err)
	}
	for _, tab := range sp.State.LoadSession().Tabs {
		if tab.ID == id {
			t.Error("the chat's tab survived its close")
		}
	}
}

// A chat's tab takes part in the workspace's Meta panel as any container that is not a document
// does: its name, summary, keywords and categories, who named it, what it was described as of
// and when it last changed, with Name now posting to the chat's describe route and Rename…
// opening the rename dialog on the chat's name, and the panel refetching on the chat's events. A
// chat keeps assets, so the panel offers the Assets tab. A chat has no history to open, so the
// panel offers no History tab, and asking for it shows Meta.
func TestMetaPanel_ShowsAChatsMeta(t *testing.T) {
	srv, sp := newItemServer(t)
	sp.Registry.Register(processors.NewAIBlockProcessor(block.BlockServices{}, sp.Registry))
	row := func(label, value string) string {
		return label + `</span>
  <span class="text-tn-text text-base break-words flex-1">` + value + `</span>`
	}
	// The rows a note's Meta panel shows of who named and described a thing, in a note's words and
	// order; a chat shows them as a note not yet evaluated does, with dashes.
	provenance := func(userName, cli string) []string {
		return []string{row("Name you gave", userName), row("CLI", cli)}
	}
	for _, tc := range []struct {
		name   string
		shape  func(t *testing.T, id string)
		wants  []string
		absent []string
	}{
		{"unnamed and undescribed", func(*testing.T, string) {},
			append(provenance("—", "—"), row("AI described", "—"), row("Display name", "What errors can a parser raise?"), row("Tags", "—"), row("Categories", "—")),
			[]string{"data-meta-keywords", "data-meta-categories", "Named by", "Described as of", "not yet"}},
		{"described by the AI", func(t *testing.T, id string) {
			if _, err := sp.Chats.Describe(id, domain.NoteMetadata{Title: "Parser errors", Summary: "Three kinds.",
				Keywords: []string{"parser", "errors"}, Categories: []string{"Code"}, CLI: "agy"}, 1); err != nil {
				t.Fatal(err)
			}
		}, append(provenance("—", "agy"), "AI described", row("Display name", "Parser errors"), "Three kinds.", "data-meta-keywords", ">Tags<", ">parser<", ">errors<", "data-meta-categories", ">Code<"),
			[]string{"Named by", "the AI", "Described as of", row("AI described", "—")}},
		{"named by hand", func(t *testing.T, id string) {
			if _, err := sp.Chats.Rename(id, "Mine"); err != nil {
				t.Fatal(err)
			}
		}, append(provenance("Mine", "—"), row("AI described", "—"), row("Display name", "Mine"), `data-name="Mine" data-kind="chat"`), []string{"Named by"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chat := newChat(t, sp.Chats)
			var err error
			chat.SetExchanges([]domain.SieveBlock{answeredChatExchange("What errors can a parser raise?", "Three kinds.")})
			if chat, err = sp.Chats.Save(chat); err != nil {
				t.Fatal(err)
			}
			id := chat.UUID()
			tc.shape(t, id)
			if _, err := sp.State.UpdateSession(func(s *domain.Session) {
				*s = domain.Session{Tabs: []domain.Tab{{ID: id, Kind: domain.ChatKind, DisplayName: "x"}}}
			}); err != nil {
				t.Fatal(err)
			}
			wants := append([]string{
				id,
				`data-action="name-now" data-uuid="` + id + `"`, ">Name now<", "data-action-status",
				`data-action="rename" data-uuid="` + id + `"`, ">Rename…<",
				metaRefresh(id),
				`data-active-tab="meta"`,
				`hx-get="/ui/views/meta?uuid=` + id + `&tab=assets"`, ">Assets</button>",
			}, tc.wants...)
			absent := append([]string{"No meta", ">History<", "Focus count", "window.sieveWorkspace"}, tc.absent...)
			for _, tab := range []string{"meta", "history"} {
				status, body := do(t, http.MethodGet, srv.URL+"/ui/views/meta?uuid="+id+"&tab="+tab, "", "")
				if status != http.StatusOK {
					t.Fatalf("GET meta: %d %s", status, body)
				}
				for _, want := range wants {
					if !strings.Contains(body, want) {
						t.Errorf("tab=%s: the chat's panel lacks %q:\n%s", tab, want, body)
					}
				}
				for _, no := range absent {
					if strings.Contains(body, no) {
						t.Errorf("tab=%s: the chat's panel shows %q", tab, no)
					}
				}
			}
		})
	}
}

// A chat's Assets tab lists the files it keeps, as a note's does, and it takes no writes
// from a client, so a row offers Export but no Insert, no drag and no Delete.
func TestMetaPanel_ListsAChatsAssetsReadOnly(t *testing.T) {
	srv, sp := newItemServer(t)
	sp.Registry.Register(processors.NewAIBlockProcessor(block.BlockServices{}, sp.Registry))
	chat := newChat(t, sp.Chats)
	var err error
	chat.SetExchanges([]domain.SieveBlock{answeredChatExchange("A file?", "Here.")})
	if chat, err = sp.Chats.Save(chat); err != nil {
		t.Fatal(err)
	}
	id := chat.UUID()
	key, err := sp.Assets.Mint(id, "hello-world.rs", []byte("fn main() {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sp.State.UpdateSession(func(s *domain.Session) {
		*s = domain.Session{Tabs: []domain.Tab{{ID: id, Kind: domain.ChatKind, DisplayName: "x"}}}
	}); err != nil {
		t.Fatal(err)
	}
	if err := sp.Editor.Open(id); err != nil {
		t.Fatal(err)
	}

	status, body := do(t, http.MethodGet, srv.URL+"/ui/views/meta?uuid="+id+"&tab=assets", "", "")
	if status != http.StatusOK {
		t.Fatalf("GET assets: %d %s", status, body)
	}
	for _, want := range []string{`data-active-tab="assets"`, `data-asset-address="` + domain.NewLeafAddress(id, key).String() + `"`, "data-asset-export", key} {
		if !strings.Contains(body, want) {
			t.Errorf("the chat's Assets tab lacks %q:\n%s", want, body)
		}
	}
	for _, no := range []string{"data-asset-insert", "data-asset-delete", `draggable="true"`, "No owned assets"} {
		if strings.Contains(body, no) {
			t.Errorf("the chat's Assets tab shows %q", no)
		}
	}
}

// The History tab is offered when the container has versions to list and not otherwise: a note
// with versions has it, and asking for it where there are none shows Meta.
func TestMetaPanel_OffersHistoryOnlyWhereThereIsSome(t *testing.T) {
	srv, sp := newItemServer(t)
	doc := newBuffer(t, sp.Documents)
	var err error
	for _, body := range []string{"First.", "Second."} {
		doc.SetBody([]byte(body))
		if doc, err = sp.Documents.Save(doc); err != nil {
			t.Fatal(err)
		}
	}
	if doc, err = sp.Documents.LoadByUUID(doc.UUID()); err != nil || len(doc.Versions()) == 0 {
		t.Fatal("a saved note has no versions")
	}
	for _, tc := range []struct {
		name, uuid, tab string
		history         bool
		active          string
	}{
		{"a note with versions, History asked", doc.UUID(), "history", true, "history"},
		{"a note with versions, Meta asked", doc.UUID(), "meta", true, "meta"},
		{"a uuid naming nothing, History asked", "01a1adb4-6ba7-752e-888e-a38846df8201", "history", false, "meta"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := do(t, http.MethodGet, srv.URL+"/ui/views/meta?uuid="+url.QueryEscape(tc.uuid)+"&tab="+tc.tab, "", "")
			if status != http.StatusOK {
				t.Fatalf("GET meta: %d %s", status, body)
			}
			if has := strings.Contains(body, ">History<"); has != tc.history {
				t.Errorf("History tab offered = %v, want %v", has, tc.history)
			}
			if want := `data-active-tab="` + tc.active + `"`; !strings.Contains(body, want) {
				t.Errorf("panel lacks %s", want)
			}
		})
	}
}
