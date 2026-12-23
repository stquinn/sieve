package requesthandlers

import (
	"context"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"sieve/ident"
	"sieve/sieve"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/ink/radio"
	"sieve/sieve/notebook"
	"sieve/sieve/notebook/notebooktest"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// testDeps is what a handler under test is built over: a provider holding a real
// FileStore and StateService, and the templates the app serves.
type testDeps struct {
	ServiceProvider *sieve.ServiceProvider
	Tmpl            *template.Template
}

// newTestDeps is a provider over a real FileStore in a temp dir, whose path it
// also answers, and the real templates parsed from the repo tree.
func newTestDeps(t *testing.T) (*testDeps, string) {
	t.Helper()
	dir := t.TempDir()
	fs, err := filestore.NewFileStore(dir, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	state, err := services.NewStateService(fs, "", nil, nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	tmpl, err := NewTemplates(os.DirFS(".."))
	if err != nil {
		t.Fatalf("NewTemplates: %v", err)
	}
	sp := &sieve.ServiceProvider{Store: fs, State: state}
	return &testDeps{ServiceProvider: sp, Tmpl: tmpl}, dir
}

// holdingRadio is a radio whose every scan finds nothing until it is cancelled.
type holdingRadio struct{}

func (holdingRadio) Dial(ctx context.Context) (radio.Link, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// newStoredNotebook stores in st, read through notebooks, a notebook as an empty log of no
// companion's note gives one, its source its log, its facts as edit, when not nil, leaves them, and
// pages, in order, its page entries.
func newStoredNotebook(t *testing.T, st store.Store, notebooks notebook.NotebookService, edit func(*domain.NotebookFacts), pages ...domain.SieveBlock) *domain.Notebook {
	t.Helper()
	nb, err := notebooktest.Create(st, notebooks, func(uuid string) map[string]string {
		facts := domain.NotebookFacts{Source: domain.NewLeafAddress(uuid, notebook.StrokesKey).String()}
		if edit != nil {
			edit(&facts)
		}
		return facts.Meta()
	})
	if err != nil {
		t.Fatalf("Create notebook: %v", err)
	}
	if len(pages) == 0 {
		return nb
	}
	if nb, err = notebooks.Update(nb.UUID(), func(n *domain.Notebook) { n.Rebuild(pages) }); err != nil {
		t.Fatalf("Update notebook: %v", err)
	}
	return nb
}

// newInkServer serves the settings and Ink handlers over one store, with Ink built over a radio
// that never finds a companion, and the search the composition root builds.
func newInkServer(t *testing.T) (*httptest.Server, *sieve.ServiceProvider) {
	t.Helper()
	h, _ := newTestDeps(t)
	sp := h.ServiceProvider
	sp.Registry = newTestRegistry()
	sp.Registry.Register(notebook.NewInkPageKind(sp.Registry))
	var err error
	sp.Events = services.NewEventBus(nil)
	sp.Notebooks = notebooksOver(t, sp.Store, sp.Registry, sp.State, holdingRadio{}, func(w *notebook.Wiring) { w.Events = sp.Events })
	if sp.Documents, err = services.NewDocumentService(sp.Store, block.NewDocumentCodec(sp.Registry), sp.Events); err != nil {
		t.Fatal(err)
	}
	if sp.Chats, err = services.NewChatService(sp.Store, block.NewChatCodec(sp.Registry), sp.Events); err != nil {
		t.Fatal(err)
	}
	sp.Containers = services.NewContainers(sp.Store, map[string]services.ContainerService{store.TypeDocument: sp.Documents, store.TypeChat: sp.Chats, store.TypeNotebook: sp.Notebooks})
	sp.Editor = editor.NewEditorService(editor.EditorWiring{Documents: sp.Documents, State: sp.State, Registry: sp.Registry,
		Chats: sp.Chats, Notebooks: sp.Notebooks, Containers: sp.Containers, Events: sp.Events})
	t.Cleanup(sp.Editor.Stop)
	sp.Nodes = editor.NewRouter()
	sp.RegisterNodeSources()
	sp.Search = sp.Nodes
	sp.Workspace = editor.NewWorkspaceService(editor.WorkspaceWiring{Editor: sp.Editor, Documents: sp.Documents, State: sp.State,
		Chats: sp.Chats, Notebooks: sp.Notebooks, Containers: sp.Containers, Nodes: sp.Nodes, Events: sp.Events})
	r := chi.NewRouter()
	(&InkHandler{ServiceProvider: sp, Tmpl: h.Tmpl}).RegisterPaths(r)
	(&SideBarHandler{ServiceProvider: sp, Tmpl: h.Tmpl}).RegisterPaths(r)
	(&SearchHandler{ServiceProvider: sp, Tmpl: h.Tmpl}).RegisterPaths(r)
	(&ContextMenuHandler{ServiceProvider: sp, Tmpl: h.Tmpl}).RegisterPaths(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv, sp
}

// The tree's Notebooks item is nothing while Ink is disabled. Enabled, it is a row that expands
// and collapses as a folder's does, through the folder patch under its own id, and offers no menu;
// collapsed it shows a live dot while the tablet writes, and expanded it holds the Live view while
// it exists and the synced notebooks by name, or says there are none, indented as a folder's
// children, each named in full in its tooltip, never by its kind, the active tab's row marked,
// every row opening its container through the workspace's open and carrying the menu of its own
// context type. A diary chunk is not among its notebooks, but the facts a tab's menu reads of
// every synced note, diary chunks too, are there however the item is shown.
func TestInkSidebar_RendersEachState(t *testing.T) {
	h, _ := newTestDeps(t)
	diaryChunk := notebook.SyncedNote{UUID: "n-diary", Name: "November", Pages: 2, Deletion: notebook.DeleteReturns, NamedBy: notebook.NamedByTablet, NameFixed: true, Type: "diary", Period: "2026-11"}
	notes := []notebook.SyncedNote{{UUID: "n-ideas", Name: "Ideas", Title: "Untitled 05/11", Pages: 2, Deletion: notebook.DeleteReturns}, {UUID: "n-board", Pages: 1, Whiteboard: true, Absent: true, Deletion: notebook.DeleteLast}}
	live := notebook.LiveStatus{Present: true, UUID: "v-live", Device: "Note Air 2", Note: "n-ideas", NoteTitle: "Ideas"}
	waiting := notebook.LiveStatus{Present: true, UUID: "v-live", Waiting: true}
	collapsed := domain.Session{Tabs: []domain.Tab{{ID: "n-board", Kind: notebook.KindDigitalNote}}}
	expanded := collapsed
	expanded.OpenFolders = []string{"a-folder", inkTreeID}
	row := []string{">Notebooks<", `hx-patch="/api/folder/ink"`, `hx-target="#htmx-sidebar"`}
	for _, tc := range []struct {
		name    string
		status  notebook.Status
		session domain.Session
		want    []string
		absent  []string
	}{
		{"disabled", notebook.Status{Notes: notes, Live: live}, expanded, nil, nil},
		{"collapsed", notebook.Status{Enabled: true, Notes: notes}, collapsed,
			append([]string{`aria-expanded="false"`, `{"open": true}`}, row...),
			[]string{"data-ink-note", "data-ink-live", "data-ink-live-dot", "No synced notebooks yet", "data-ctx-id"}},
		{"collapsed with a delete refused", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{{UUID: "n-ideas", Name: "Ideas", Pages: 2, Deletion: notebook.DeleteRefused}}}, collapsed,
			append([]string{`<span hidden data-ink-facts="n-ideas" data-ctx-delete-refused="` + inkDeleteRefused + `">`}, row...),
			[]string{"data-ink-note", "data-ctx-id", "data-ctx-name-fixed"}},
		{"collapsed with a diary chunk", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{diaryChunk}}, collapsed,
			append([]string{`<span hidden data-ink-facts="n-diary" data-ctx-name-fixed="true">`}, row...),
			[]string{"data-ink-note", "data-ctx-delete-refused"}},
		{"a diary chunk", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{diaryChunk, {UUID: "n-ideas", Name: "Ideas", Pages: 2, Deletion: notebook.DeleteRefused}}}, expanded,
			[]string{`<span hidden data-ink-facts="n-diary" data-ctx-name-fixed="true">`, `<span hidden data-ink-facts="n-ideas" data-ctx-delete-refused="`, `data-ink-note="n-ideas"`},
			[]string{`data-ink-note="n-diary"`, "November", "No synced notebooks yet"}},
		{"a name its tablet gives", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{{UUID: "n-named", Name: "Named", Pages: 2, Deletion: notebook.DeleteReturns, NamedBy: notebook.NamedByTablet}}}, expanded,
			[]string{`data-ink-note="n-named"
  data-ctx-id="n-named"`}, []string{"data-ctx-name-fixed"}},
		{"collapsed while live", notebook.Status{Enabled: true, Notes: notes, Live: live}, collapsed,
			append([]string{"data-ink-live-dot"}, row...), []string{`data-ink-live="live"`, "data-ink-note"}},
		{"collapsed while waiting", notebook.Status{Enabled: true, Notes: notes, Live: waiting}, collapsed,
			row, []string{"data-ink-live-dot", "data-ink-live"}},
		{"no notes", notebook.Status{Enabled: true}, expanded,
			append([]string{`aria-expanded="true"`, `{"open": false}`, "No synced notebooks yet"}, row...),
			[]string{"data-ink-live", "data-ink-note"}},
		{"notes", notebook.Status{Enabled: true, Notes: notes}, expanded, []string{
			`data-ink-note="n-ideas"`, `title="Ideas"`, "2 pages", `data-ink-note="n-board"`, "1 page",
			`window.sieveWorkspace.open('n-ideas')`, `data-ctx-name="Untitled notebook"
  data-active`, `padding-left:2.50rem;`,
			`data-ink-note="n-ideas"
  data-ctx-id="n-ideas"
  data-ctx-type="notebook"
  data-ctx-name="Ideas"`,
			`data-ink-note="n-board"
  data-ink-whiteboard
  data-ink-absent`, "ink-icon--whiteboard", `title="Whiteboard: Untitled notebook (not on the tablet: deleted there or no longer shared)"`, ">not on tablet<",
		}, []string{"data-ink-live", "No synced notebooks yet", "Untitled 05/11", "digital-note", `data-ink-note="n-ideas"
  data-ink-whiteboard`, `data-ink-note="n-ideas"
  data-ink-absent`}},
		{"live", notebook.Status{Enabled: true, Notes: notes, Live: live}, expanded, []string{
			`data-ink-live="live"`, `ink-tree__label">Live · Note Air 2<`, `ink-tree__meta">Ideas<`,
			`window.sieveWorkspace.open('v-live')`, "ink-icon--live",
			`data-ctx-id="v-live"
  data-ctx-type="inkLive"
  data-ctx-name="Live · Note Air 2"`,
		}, []string{"waiting", "data-ink-live-dot"}},
		{"waiting", notebook.Status{Enabled: true, Notes: notes, Live: waiting}, expanded,
			[]string{`data-ink-live="waiting"`, ">Live<", "Waiting for the tablet"}, []string{"data-ink-live-dot"}},
		{"a note this Sieve cannot read", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{{UUID: "n-new", Name: "Newer", Pages: 1, Unreadable: true}, notes[0]}}, expanded,
			[]string{`data-ink-note="n-new"
  data-ink-unreadable`, `title="Newer (holds records this Sieve does not understand: a newer Sieve is needed to sync it)"`,
				`<span class="ink-tree__unreadable">needs a newer Sieve</span>`},
			[]string{`data-ink-note="n-ideas"
  data-ink-unreadable`, `title="Ideas (holds`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v inkSidebarView
			v.show(tc.status, tc.session)
			var out strings.Builder
			if err := h.Tmpl.ExecuteTemplate(&out, "ink_sidebar.html", v); err != nil {
				t.Fatal(err)
			}
			if tc.want == nil && out.String() != "" {
				t.Errorf("disabled Ink renders %q, want nothing", out.String())
			}
			for _, want := range tc.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("no %q in\n%s", want, out.String())
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(out.String(), absent) {
					t.Errorf("%q in\n%s", absent, out.String())
				}
			}
		})
	}
}

// The tree's Diary item is nothing while Ink is disabled or no diary chunk is held. Otherwise it is
// a row whose chevron expands and collapses it as a folder's does, through the folder patch under
// its own id, and whose name opens today through the workspace's openAddress. Expanded, it holds
// the chunks newest first, each named by its month or else as a notebook is, a notebook row to the
// menu that opens its chunk; with chunks of several devices, a row per device that opens that
// device's today, its chunks beneath it.
func TestDiarySidebar_RendersEachState(t *testing.T) {
	h, _ := newTestDeps(t)
	chunk := func(uuid, device, period string) notebook.SyncedNote {
		return notebook.SyncedNote{UUID: uuid, Name: "Diary " + uuid, Pages: 3, Type: "diary", Period: period, DeviceID: device,
			Device: "Device " + device, NamedBy: notebook.NamedByTablet, NameFixed: true, Deletion: notebook.DeleteRefused}
	}
	nov, oct, nameless := chunk("d-nov", "air", "2026-11"), chunk("d-oct", "air", "2026-10"), chunk("d-bad", "air", "")
	sep := chunk("d-sep", "tab", "2026-09")
	unreadable := nov
	unreadable.Unreadable = true
	ideas := notebook.SyncedNote{UUID: "n-ideas", Name: "Ideas"}
	collapsed := domain.Session{Tabs: []domain.Tab{{ID: "d-oct", Kind: notebook.KindDigitalNote}}}
	expanded := collapsed
	expanded.OpenFolders = []string{inkTreeID, diaryTreeID}
	row := []string{">Diary<", `hx-patch="/api/folder/diary"`, `hx-target="#htmx-sidebar"`, `class="diary-tree__open" onclick="window.sieveWorkspace.notebooks.DiaryToday(&#34;`}
	for _, tc := range []struct {
		name    string
		status  notebook.Status
		session domain.Session
		want    []string
		absent  []string
	}{
		{"disabled", notebook.Status{Notes: []notebook.SyncedNote{nov}}, expanded, nil, nil},
		{"no diary", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{ideas}}, expanded, nil, nil},
		{"collapsed", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{nov, ideas}}, collapsed,
			append([]string{`aria-expanded="false"`, `{"open": true}`, `DiaryToday(&#34;air&#34;)`}, row...),
			[]string{"data-ink-note", "data-ink-facts", "data-diary-device"}},
		{"one device", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{oct, ideas, nameless, nov}}, expanded,
			append([]string{`aria-expanded="true"`, `{"open": false}`, `DiaryToday(&#34;air&#34;)`,
				`data-ink-note="d-nov"
  data-ctx-delete-refused="` + inkDeleteRefused + `"
  data-ctx-name-fixed="true"
  data-ctx-id="d-nov"
  data-ctx-type="notebook"
  data-ctx-name="November 2026"
  style="padding-left:2.50rem;"
  onmousedown="window.sieveWorkspace.open('d-nov')"`,
				`data-ctx-name="October 2026"
  data-active`, `ink-tree__label">Diary d-bad<`, "3 pages"}, row...),
			[]string{"n-ideas", "data-ink-facts", "data-diary-device", "Device air"}},
		{"a chunk this Sieve cannot read", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{oct, nameless, unreadable}}, expanded,
			[]string{`data-ink-note="d-nov"
  data-ink-unreadable`, `title="November 2026 (holds records this Sieve does not understand: a newer Sieve is needed to sync it)"`,
				`<span class="ink-tree__unreadable">needs a newer Sieve</span>`},
			[]string{`data-ink-note="d-oct"
  data-ink-unreadable`}},
		{"two devices", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{sep, oct, nov}}, expanded,
			append([]string{`DiaryToday(&#34;&#34;)`,
				`data-diary-device="air"
  style="padding-left:2.50rem;"
  onclick="window.sieveWorkspace.notebooks.DiaryToday(&#34;air&#34;)`,
				`ink-tree__label">Device air<`, `data-diary-device="tab"`, `ink-tree__label">Device tab<`,
				`data-ctx-name="September 2026"
  style="padding-left:3.50rem;"`}, row...),
			nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v diarySidebarView
			v.show(tc.status, tc.session)
			var out strings.Builder
			if err := h.Tmpl.ExecuteTemplate(&out, "diary_sidebar.html", v); err != nil {
				t.Fatal(err)
			}
			got := out.String()
			if tc.want == nil && got != "" {
				t.Errorf("renders %q, want nothing", got)
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("no %q in\n%s", want, got)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(got, absent) {
					t.Errorf("%q in\n%s", absent, got)
				}
			}
			order := []string{"November 2026", "October 2026", "Diary d-bad"}
			if tc.name == "two devices" {
				order = []string{`data-diary-device="air"`, "November 2026", "October 2026", `data-diary-device="tab"`, "September 2026"}
			}
			if tc.want != nil && tc.session.OpenFolders != nil {
				at := -1
				for _, name := range order {
					next := strings.Index(got, name)
					if next < at {
						t.Errorf("%q is out of order in\n%s", name, got)
					}
					at = next
				}
			}
		})
	}
}

// The tree's Buffers item is always a row that expands and collapses as a folder's does, through
// the folder patch under its own id, and counts what it holds. Expanded it lists every buffer the
// search answers, in the search's order, or says there are none; each row is named by the hit's
// title, opens its buffer through the workspace's open, carries a note's menu context with the
// intent declared for it while it is open in a tab, is not draggable, and the active tab's row is
// marked.
func TestBuffersSidebar_RendersEachState(t *testing.T) {
	h, _ := newTestDeps(t)
	scratch, later := ident.New(), ident.New()
	hits := []listedBuffer{{UUID: scratch, Title: "Untitled 3", Intent: "keep"}, {UUID: later, Title: "Auth sketch", Intent: "trash"}}
	collapsed := domain.Session{Tabs: []domain.Tab{{ID: later}, {ID: "other"}}, ActiveIdx: 0}
	expanded := collapsed
	expanded.OpenFolders = []string{"a-folder", buffersTreeID}
	row := []string{">Buffers<", `hx-patch="/api/folder/buffers"`, `hx-target="#htmx-sidebar"`}
	for _, tc := range []struct {
		name    string
		hits    []listedBuffer
		session domain.Session
		want    []string
		absent  []string
	}{
		{"collapsed", hits, collapsed,
			append([]string{`aria-expanded="false"`, `{"open": true}`, `buffers-tree__count">2<`}, row...),
			[]string{"data-ctx-id", "No buffers"}},
		{"none", nil, expanded,
			append([]string{`aria-expanded="true"`, `{"open": false}`, "No buffers", `buffers-tree__count">0<`}, row...),
			[]string{"data-ctx-id"}},
		{"buffers", hits, expanded, []string{
			`window.sieveWorkspace.open('` + scratch + `')`, `title="Untitled 3"`, `title="Auth sketch"`, `padding-left:2.50rem;`,
			`data-ctx-id="` + scratch + `"
  data-ctx-type="note"
  data-ctx-name="Untitled 3"
  data-ctx-intent=""
  data-ctx-is-dir="false"
  style=`,
			`data-ctx-id="` + later + `"
  data-ctx-type="note"
  data-ctx-name="Auth sketch"
  data-ctx-intent="trash"
  data-ctx-is-dir="false"
  data-active`,
			"buffers-tree__trash",
		}, []string{"No buffers", "draggable"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v buffersSidebarView
			v.show(tc.hits, tc.session)
			var out strings.Builder
			if err := h.Tmpl.ExecuteTemplate(&out, "buffers_sidebar.html", v); err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("no %q in\n%s", want, out.String())
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(out.String(), absent) {
					t.Errorf("%q in\n%s", absent, out.String())
				}
			}
			if tc.name == "buffers" && strings.Index(out.String(), scratch) > strings.Index(out.String(), later) {
				t.Error("the rows are not in the order they were given")
			}
		})
	}
}

// The Notebooks item is the tree's first, above the library's folders and above an empty
// library's line, and only while Ink is enabled; the tree holds it in a mount of its own that
// refreshes on the ink invalidation, which is also where the item is served. Expanding it is
// remembered as a folder's expansion is. The sidebar's search view does not show it.
func TestInkSidebar_IsTheFirstItemOfTheTreeWhileInkIsEnabled(t *testing.T) {
	srv, sp := newInkServer(t)
	get := func(path string) string {
		t.Helper()
		status, body := do(t, http.MethodGet, srv.URL+path, "", "")
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, status, body)
		}
		return body
	}
	mount := `<div id="sidebar-ink" class="ink-tree" hx-get="/ui/views/sidebar/ink" hx-trigger="` + notebooksRefresh + `" hx-swap="innerHTML">`
	tree := get("/ui/views/sidebar")
	if !strings.Contains(tree, mount+"</div>") || !strings.Contains(tree, "No filed documents yet") || get("/ui/views/sidebar/ink") != "" {
		t.Errorf("Ink off: the tree is\n%s", tree)
	}

	if _, err := sp.State.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink.Enabled = true
	}); err != nil {
		t.Fatal(err)
	}
	tree = get("/ui/views/sidebar")
	if at, empty := strings.Index(tree, "ink-tree__row"), strings.Index(tree, "No filed documents yet"); at < 0 || empty < at || !strings.Contains(tree, mount) {
		t.Errorf("an empty library's tree is\n%s", tree)
	}
	if err := sp.Documents.NewFolder("Work"); err != nil {
		t.Fatal(err)
	}
	tree = get("/ui/views/sidebar")
	if at, folder := strings.Index(tree, "ink-tree__row"), strings.Index(tree, ">Work<"); at < 0 || folder < at {
		t.Errorf("the Ink item is not above the folders:\n%s", tree)
	}
	if strings.Contains(get("/ui/views/sidebar/ink"), "No synced notebooks yet") {
		t.Error("the Ink item starts expanded")
	}

	if status, body := do(t, http.MethodPatch, srv.URL+"/api/folder/ink", "application/x-www-form-urlencoded", "open=true"); status != http.StatusOK ||
		!strings.Contains(body, "No synced notebooks yet") || !strings.Contains(body, ">Work<") {
		t.Fatalf("expanding Ink: %d\n%s", status, body)
	}
	if !strings.Contains(get("/ui/views/sidebar/ink"), "No synced notebooks yet") || !strings.Contains(get("/ui/views/sidebar"), "No synced notebooks yet") {
		t.Error("Ink's expansion is not remembered")
	}
	if search := get("/ui/views/sidebar/search?q="); strings.Contains(search, "ink-tree") || strings.Contains(search, "sidebar-ink") {
		t.Errorf("the search view shows Ink:\n%s", search)
	}
}

// The Diary item follows Notebooks in the tree, in a mount of its own that refreshes on the ink
// invalidation and is also where the item is served, and is empty until a diary chunk is held.
// Expanding it is remembered as a folder's expansion is; the chunk is no longer among the
// notebooks. The search view does not show the item, and draws a chunk it finds with the Diary's icon.
func TestDiarySidebar_FollowsNotebooksWhileADiaryIsHeld(t *testing.T) {
	srv, sp := newInkServer(t)
	get := func(path string) string {
		t.Helper()
		status, body := do(t, http.MethodGet, srv.URL+path, "", "")
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, status, body)
		}
		return body
	}
	if _, err := sp.State.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink.Enabled = true
	}); err != nil {
		t.Fatal(err)
	}
	mount := `<div id="sidebar-diary" class="ink-tree" hx-get="/ui/views/sidebar/diary" hx-trigger="` + notebooksRefresh + `" hx-swap="innerHTML">`
	if tree := get("/ui/views/sidebar"); !strings.Contains(tree, mount+"</div>") || get("/ui/views/sidebar/diary") != "" {
		t.Errorf("no diary held: the tree is\n%s", tree)
	}

	chunk := newStoredNotebook(t, sp.Store, sp.Notebooks, func(f *domain.NotebookFacts) {
		f.Title, f.Device = "November", domain.NotebookDevice{ID: "air", Name: "Note Air"}
		f.Properties = map[string][]string{"type": {"diary"}, "period": {"2026-11"}}
	}, domain.SieveBlock{ID: "p1", Kind: domain.PageKind, Attrs: map[string]interface{}{"id": "p1", "name": "2026-11-20"}},
		domain.SieveBlock{ID: "p2", Kind: domain.PageKind, Attrs: map[string]interface{}{"id": "p2", "name": "2026-11-21"}})
	if err := sp.Documents.NewFolder("Work"); err != nil {
		t.Fatal(err)
	}
	tree := get("/ui/views/sidebar")
	notebooks, diary, folder := strings.Index(tree, "ink-tree__row"), strings.Index(tree, mount+`<div class="ink-tree__row"`), strings.Index(tree, ">Work<")
	if notebooks < 0 || diary < notebooks || folder < diary {
		t.Errorf("the Diary item is not between Notebooks and the folders:\n%s", tree)
	}
	if chats := strings.Index(tree, `<div id="sidebar-chats"`); chats < diary || folder < chats {
		t.Errorf("the Chats item is not between the Diary and the folders:\n%s", tree)
	}
	if strings.Contains(get("/ui/views/sidebar/diary"), "November 2026") {
		t.Error("the Diary item starts expanded")
	}
	if status, body := do(t, http.MethodPatch, srv.URL+"/api/folder/diary", "application/x-www-form-urlencoded", "open=true"); status != http.StatusOK ||
		!strings.Contains(body, "November 2026") || !strings.Contains(body, ">Work<") {
		t.Fatalf("expanding the Diary: %d\n%s", status, body)
	}
	if !strings.Contains(get("/ui/views/sidebar/diary"), "November 2026") {
		t.Error("the Diary's expansion is not remembered")
	}
	if status, _ := do(t, http.MethodPatch, srv.URL+"/api/folder/ink", "application/x-www-form-urlencoded", "open=true"); status != http.StatusOK {
		t.Fatalf("expanding Notebooks: %d", status)
	}
	if notebooks := get("/ui/views/sidebar/ink"); strings.Contains(notebooks, `data-ink-note="`+chunk.UUID()+`"`) ||
		!strings.Contains(notebooks, `data-ink-facts="`+chunk.UUID()+`"`) {
		t.Errorf("Notebooks with a diary chunk held:\n%s", notebooks)
	}

	search := get("/ui/views/sidebar/search?q=November")
	if strings.Contains(search, "sidebar-diary") || strings.Contains(search, "diary-tree") ||
		!strings.Contains(search, `<span style="display: flex; margin-right: 6px;"><svg class="store-search__item-icon" viewBox="0 0 24 24" width="14" height="14" stroke="currentColor" stroke-width="2" fill="none" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4"`) {
		t.Errorf("the search view:\n%s", search)
	}
}

// Deleting a notebook whose tablet is away asks, saying it comes back if the tablet still has it,
// then removes Sieve's copy and answers with the workspace, its tab gone; what is
// no Digital Note is 404.
func TestInkDelete_RemovesSievesCopyAndItsTab(t *testing.T) {
	srv, sp := newInkServer(t)
	c := newStoredNotebook(t, sp.Store, sp.Notebooks, nil)
	if _, err := sp.State.UpdateSession(func(session *domain.Session) {
		session.Tabs = append(session.Tabs, domain.Tab{ID: c.UUID(), Kind: notebook.KindDigitalNote})
		session.ActiveIdx = len(session.Tabs) - 1
	}); err != nil {
		t.Fatal(err)
	}
	status, body := do(t, http.MethodGet, srv.URL+"/ui/views/sidebar/dialog/delete?id="+c.UUID()+"&name=Ideas&type=notebook", "", "")
	if status != http.StatusOK || !strings.Contains(body, "comes back at the next") || !strings.Contains(body, `type="submit"`) {
		t.Errorf("the dialog with the tablet away: %d\n%s", status, body)
	}
	status, body = do(t, http.MethodDelete, srv.URL+"/api/ink/notes/"+c.UUID(), "", "")
	if status != http.StatusOK || strings.Contains(body, c.UUID()) {
		t.Fatalf("delete: %d\n%s", status, body)
	}
	if _, err := sp.Notebooks.Load(c.UUID()); err == nil {
		t.Error("the notebook is still held")
	}
	for _, tab := range sp.State.LoadSession().Tabs {
		if tab.ID == c.UUID() {
			t.Error("its tab is still open")
		}
	}
	if status, _ := do(t, http.MethodDelete, srv.URL+"/api/ink/notes/"+c.UUID(), "", ""); status != http.StatusNotFound {
		t.Errorf("deleting it again: %d, want 404", status)
	}
}

// Renaming a notebook offers the rename dialog posting its own route, which answers 204 and gives
// the name the tab, the sidebar's Notebooks item and the search read; an empty name gives back the
// tablet's title; a name too long for the tablet is 400, a diary its tablet names 409 and what is no
// Digital Note 404.
func TestInkRename_NamesTheNotebookEverywhereItIsShown(t *testing.T) {
	srv, sp := newInkServer(t)
	if _, err := sp.State.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink.Enabled = true
	}); err != nil {
		t.Fatal(err)
	}
	c := newStoredNotebook(t, sp.Store, sp.Notebooks, func(f *domain.NotebookFacts) { f.Title = "Ideas" })
	if _, err := sp.State.UpdateSession(func(session *domain.Session) {
		session.Tabs, session.OpenFolders = []domain.Tab{{ID: c.UUID(), Kind: notebook.KindDigitalNote, DisplayName: "Ideas"}}, []string{inkTreeID}
	}); err != nil {
		t.Fatal(err)
	}
	status, body := do(t, http.MethodGet, srv.URL+"/ui/views/sidebar/dialog/rename?id="+c.UUID()+"&name=Ideas&type=notebook", "", "")
	if status != http.StatusOK || !strings.Contains(body, `hx-post="/api/ink/notes/`+c.UUID()+`/rename"`) || !strings.Contains(body, "Rename Notebook") {
		t.Errorf("the dialog: %d\n%s", status, body)
	}
	rename := func(name string) int {
		t.Helper()
		status, _ := do(t, http.MethodPost, srv.URL+"/api/ink/notes/"+c.UUID()+"/rename", "application/x-www-form-urlencoded", url.Values{"name": {name}}.Encode())
		return status
	}
	shown := func(name string) {
		t.Helper()
		if tab := sp.State.LoadSession().Tabs[0]; tab.DisplayName != name {
			t.Errorf("the tab reads %q, want %q", tab.DisplayName, name)
		}
		if _, body := do(t, http.MethodGet, srv.URL+"/ui/views/sidebar/ink", "", ""); !strings.Contains(body, name) {
			t.Errorf("the Notebooks item lacks %q:\n%s", name, body)
		}
		if _, body := do(t, http.MethodGet, srv.URL+"/ui/views/search?q="+url.QueryEscape(name), "", ""); !strings.Contains(body, "open('"+c.UUID()+"')") {
			t.Errorf("the quick switcher does not find %q:\n%s", name, body)
		}
	}
	if status := rename("Kitchen plans"); status != http.StatusNoContent {
		t.Fatalf("rename: %d", status)
	}
	shown("Kitchen plans")
	if status := rename(""); status != http.StatusNoContent {
		t.Fatalf("clearing the name: %d", status)
	}
	shown("Ideas")
	if status := rename(strings.Repeat("x", notebook.MaxNotebookNameBytes+1)); status != http.StatusBadRequest {
		t.Errorf("a name too long: %d, want 400", status)
	}
	if status, _ := do(t, http.MethodPost, srv.URL+"/api/ink/notes/"+ident.New()+"/rename", "application/x-www-form-urlencoded", "name=x"); status != http.StatusNotFound {
		t.Errorf("renaming what is no notebook: %d, want 404", status)
	}
	diary := newStoredNotebook(t, sp.Store, sp.Notebooks, func(f *domain.NotebookFacts) {
		f.Title, f.Properties = "November", map[string][]string{"type": {"diary"}}
	})
	if status, body := do(t, http.MethodPost, srv.URL+"/api/ink/notes/"+diary.UUID()+"/rename", "application/x-www-form-urlencoded", "name=x"); status != http.StatusConflict || !strings.Contains(body, inkNameFixed) {
		t.Errorf("renaming a diary: %d %q, want 409", status, body)
	}
}
