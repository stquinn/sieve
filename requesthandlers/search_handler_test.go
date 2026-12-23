package requesthandlers

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"sieve/ident"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/notebook"

	"github.com/go-chi/chi/v5"
	"sieve/sieve/notebook/notebooktest"
)

// recordingSearch is an editor.NodeSource double: it records every criteria it
// is asked with and answers a fixed list of hits.
type recordingSearch struct {
	hits  []domain.Candidate
	asked []domain.SearchCriteria
}

func (s *recordingSearch) Name() string { return "recording" }

func (s *recordingSearch) Search(criteria domain.SearchCriteria) []domain.Candidate {
	s.asked = append(s.asked, criteria)
	return s.hits
}

func (s *recordingSearch) Resolve(domain.Address) (domain.NodeDescriptor, error) {
	return domain.NodeDescriptor{}, domain.ErrNodeNotFound
}

// newSearchServer serves the search handler over a workspace backed by a
// recording search, with a session whose tabs are the uuids open.
func newSearchServer(t *testing.T, search *recordingSearch, open ...string) *httptest.Server {
	t.Helper()
	h, _ := newTestSettingsHandler(t)
	sp := h.ServiceProvider
	var tabs []domain.Tab
	for _, id := range open {
		tabs = append(tabs, domain.Tab{ID: id})
	}
	if _, err := sp.State.UpdateSession(func(s *domain.Session) {
		*s = domain.Session{Tabs: tabs}
	}); err != nil {
		t.Fatalf("UpdateSession: %v", err)
	}
	sp.Workspace = editor.NewWorkspaceService(editor.WorkspaceWiring{
		Router: editor.NewRouter(search),
		State:  sp.State,
	})
	r := chi.NewRouter()
	(&SearchHandler{ServiceProvider: sp, Tmpl: h.Tmpl}).RegisterPaths(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv
}

func getBody(t *testing.T, srv *httptest.Server, path string) string {
	t.Helper()
	resp, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
	}
	return string(body)
}

// The sidebar search asks the search service for what it shows, and renders the
// hits it is given.
func TestSearchHandler_EachViewAsksForWhatItShows(t *testing.T) {
	note, buffer, chat := ident.New(), ident.New(), ident.New()
	hits := []domain.Candidate{
		{URI: domain.NewContainerAddress(note).String(), Title: "Auth Design", Kind: "note",
			Detail: "design · the auth flow", Folder: "design", Matched: domain.SearchFields{domain.SearchName, domain.SearchContent}},
		{URI: domain.NewContainerAddress(buffer).String(), Title: "Scratch", Kind: "buffer"},
		{URI: domain.NewContainerAddress(chat).String(), Title: "Auth chat", Kind: "chat", Matched: domain.SearchFields{domain.SearchContent}},
	}
	all := domain.SearchFields{domain.SearchName, domain.SearchSummary, domain.SearchTags, domain.SearchContent}

	for _, tc := range []struct {
		name    string
		path    string
		asked   []domain.SearchCriteria
		renders []string
	}{
		{
			name:  "sidebar search: what the sidebar shows, on every field",
			path:  "/ui/views/sidebar/search?list_only=true&q=auth",
			asked: []domain.SearchCriteria{{Terms: "auth", Fields: all, Kinds: []string{"note", "digital-note", "buffer", "chat"}}},
			renders: []string{`data-container="` + note + `" data-sought="auth">`, "Auth Design", "design · the auth flow",
				`store-search__badge">Title`, "Content</span>", `data-container="` + buffer + `">`, "Scratch",
				`data-container="` + chat + `" data-sought="auth">`, `class="ink-icon"`},
		},
		{
			name:    "sidebar search: no query asks nothing",
			path:    "/ui/views/sidebar/search?q=",
			asked:   nil,
			renders: []string{"Enter a query to search the library"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			search := &recordingSearch{hits: hits}
			body := getBody(t, newSearchServer(t, search, buffer), tc.path)
			if fmt.Sprint(search.asked) != fmt.Sprint(tc.asked) {
				t.Errorf("asked %+v, want %+v", search.asked, tc.asked)
			}
			for _, want := range tc.renders {
				if !strings.Contains(body, want) {
					t.Errorf("body lacks %q:\n%s", want, body)
				}
			}
		})
	}
}

// Through the search the composition root builds, the sidebar search finds a notebook by its name,
// a word of its summary and a keyword, and the quick switcher's bound search lists it. A hit found
// in a page's transcript opens at that page with the query, escaped for the script it is written
// into; a hit found otherwise opens the notebook as a whole.
func TestSearchHandler_FindsANotebook(t *testing.T) {
	srv, sp := newInkServer(t)
	c := newStoredNotebook(t, sp.Store, sp.Notebooks, func(f *domain.NotebookFacts) { f.Title = "Untitled 05/11" })
	if _, err := notebooktest.Describe(sp.Store, sp.Notebooks, c.UUID(), domain.NoteMetadata{Title: "Kitchen plans", Summary: "A rough budget.", Keywords: []string{"extension"}}, 3); err != nil {
		t.Fatal(err)
	}
	opens := `data-container="` + c.UUID() + `">`
	for _, tc := range []struct{ path, opens, badge string }{
		{"/ui/views/sidebar/search?list_only=true&q=kitchen", opens, `store-search__badge">Title`},
		{"/ui/views/sidebar/search?list_only=true&q=budget", opens, `store-search__badge">Summary`},
		{"/ui/views/sidebar/search?list_only=true&q=extension", opens, `store-search__badge">Tag`},
	} {
		body := getBody(t, srv, tc.path)
		if !strings.Contains(body, tc.opens) || !strings.Contains(body, "Kitchen plans") || !strings.Contains(body, tc.badge) {
			t.Errorf("%s lacks the notebook:\n%s", tc.path, body)
		}
	}
	for _, q := range []string{"", "plans"} {
		hits := sp.Workspace.Search(editor.SearchQuickSwitcher, q)
		found := false
		for _, h := range hits {
			if h.Container == c.UUID() && h.Title == "Kitchen plans" {
				found = true
			}
		}
		if !found {
			t.Errorf("Workspace.Search(quick-switcher, %q) lacks the notebook: %+v", q, hits)
		}
	}

	const page = "019a0000-0000-7000-8000-000000000031"
	if _, err := sp.Notebooks.Update(c.UUID(), func(nb *domain.Notebook) {
		nb.Rebuild([]domain.SieveBlock{{ID: page, Kind: domain.PageKind, Attrs: map[string]interface{}{"id": page,
			notebook.AttrTranscript: []interface{}{map[string]interface{}{"kind": "prose", "attrs": map[string]interface{}{"content": "the joiner's a < b rule"}}}}}})
	}); err != nil {
		t.Fatal(err)
	}
	body := getBody(t, srv, "/ui/views/sidebar/search?list_only=true&q="+url.QueryEscape("joiner's a < b"))
	at := domain.NewLeafAddress(c.UUID(), page).String()
	if want := `data-container="` + c.UUID() + `" data-at="` + at + `" data-sought="joiner&#39;s a &lt; b">`; !strings.Contains(body, want) {
		t.Errorf("a hit in a transcript does not name its page and the query, want %s:\n%s", want, body)
	}
}
