package requesthandlers

import (
	"context"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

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
		Chats: sp.Chats, Notebooks: sp.Notebooks, Containers: sp.Containers, Nodes: sp.Nodes, Router: sp.Nodes, Events: sp.Events})
	r := chi.NewRouter()
	(&InkHandler{ServiceProvider: sp, Tmpl: h.Tmpl}).RegisterPaths(r)
	(&SideBarHandler{ServiceProvider: sp, Tmpl: h.Tmpl}).RegisterPaths(r)
	(&SearchHandler{ServiceProvider: sp, Tmpl: h.Tmpl}).RegisterPaths(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv, sp
}

// The Notebooks item is the tree's first, above the library's folders and above an empty
// library's line, and only while Ink is enabled; the tree holds it in a mount of its own that
// refreshes on the ink invalidation, which is also where the item is served. Expanding it is
// remembered as a folder's expansion is. The sidebar's search view does not show it. Settings
// names the feature Notebooks too.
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
		!strings.Contains(get("/ui/views/sidebar/diary"), `data-ink-facts="`+chunk.UUID()+`"`) {
		t.Errorf("Notebooks with a diary chunk held:\n%s", notebooks)
	}

	search := get("/ui/views/sidebar/search?q=November")
	if strings.Contains(search, "sidebar-diary") || strings.Contains(search, "diary-tree") ||
		!strings.Contains(search, `<span style="display: flex; margin-right: 6px;"><svg class="store-search__item-icon" viewBox="0 0 24 24" width="14" height="14" stroke="currentColor" stroke-width="2" fill="none" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4"`) {
		t.Errorf("the search view:\n%s", search)
	}
}

// A renamed notebook is shown by its name by the tab, the sidebar's Notebooks item and the search,
// and one given an empty name by its tablet's title.
func TestInkRename_NamesTheNotebookEverywhereItIsShown(t *testing.T) {
	srv, sp := newInkServer(t)
	if _, err := sp.State.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink.Enabled = true
	}); err != nil {
		t.Fatal(err)
	}
	c := newStoredNotebook(t, sp.Store, sp.Notebooks, func(f *domain.NotebookFacts) { f.Title = "Ideas" })
	if _, err := sp.State.UpdateSession(func(session *domain.Session) {
		session.Tabs, session.OpenFolders = []domain.Tab{{ID: c.UUID(), Kind: notebook.KindDigitalNote, DisplayName: "Ideas"}}, []string{string(domain.TreeNotebooks)}
	}); err != nil {
		t.Fatal(err)
	}
	shown := func(name string) {
		t.Helper()
		if tab := sp.State.LoadSession().Tabs[0]; tab.DisplayName != name {
			t.Errorf("the tab reads %q, want %q", tab.DisplayName, name)
		}
		if _, body := do(t, http.MethodGet, srv.URL+"/ui/views/sidebar/ink", "", ""); !strings.Contains(body, name) {
			t.Errorf("the Notebooks item lacks %q:\n%s", name, body)
		}
		found := false
		for _, hit := range sp.Workspace.Search(editor.SearchQuickSwitcher, name) {
			if hit.Container == c.UUID() {
				found = true
			}
		}
		if !found {
			t.Errorf("the quick switcher does not find %q", name)
		}
	}
	for _, tc := range []struct{ to, name string }{{"Kitchen plans", "Kitchen plans"}, {"", "Ideas"}} {
		if _, err := sp.Workspace.Rename(c.UUID(), tc.to); err != nil {
			t.Fatalf("Rename to %q: %v", tc.to, err)
		}
		shown(tc.name)
	}
}
