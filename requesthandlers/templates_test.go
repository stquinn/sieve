package requesthandlers

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// notebooksRefresh is the hx-trigger of every view of the notebooks: the Notebooks and Diary items
// and Settings → Ink. It shows what the ink link knows and each notebook's name and pages.
const notebooksRefresh = "sieve:invalidate-ink from:document, " +
	"sieve:container-saved[detail.kind=='digital-note'] from:document, " +
	"sieve:container-updated[detail.kind=='digital-note'] from:document, " +
	"sieve:container-deleted[detail.kind=='digital-note'] from:document"

// chatsRefresh is the hx-trigger of the Chats item, which lists chats by name, newest saved first.
const chatsRefresh = "sieve:containers-resync from:document, " +
	"sieve:container-saved[detail.kind=='chat'] from:document, " +
	"sieve:container-updated[detail.kind=='chat'] from:document, " +
	"sieve:container-deleted[detail.kind=='chat'] from:document"

// treeRefresh is the hx-trigger of the sidebar's tree: the folders and the documents in them.
const treeRefresh = "load, sieve:invalidate-folders from:document, " +
	"sieve:container-updated[detail.kind=='note'||detail.kind=='buffer'] from:document, " +
	"sieve:container-deleted[detail.kind=='note'||detail.kind=='buffer'] from:document, notes:changed from:body"

// metaRefresh is the Meta panel's refetch of the container uuid it shows, on the Meta tab: on its
// .meta changing and, when saved, on its content being saved.
func metaRefresh(uuid string, saved bool) string {
	trigger := "sieve:container-updated[detail.uuid=='" + uuid + "'] from:document"
	if saved {
		trigger += ", sieve:container-saved[detail.uuid=='" + uuid + "'] from:document"
	}
	return `hx-get="/ui/views/meta?uuid=` + uuid + `&tab=meta" hx-trigger="` + trigger + `" hx-target="#htmx-meta-panel"`
}

// Each server-rendered view refetches on the events that are its reason, and no template or the
// app shell names a topic a container's write once raised: notes, chats or intent.
func TestTemplates_EachViewRefetchesOnItsEvents(t *testing.T) {
	read := func(path string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join("..", "frontend", "src", path))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for _, tc := range []struct {
		view, file, trigger string
	}{
		{"the tree", "index.html", `id="htmx-sidebar" class="sidebar" hx-get="/ui/views/sidebar" hx-trigger="` + treeRefresh + `"`},
		{"the prompts", "index.html", `hx-get="/ui/views/prompts" hx-trigger="load, sieve:invalidate-prompts from:document, prompts:changed from:body, notes:changed from:body"`},
		{"the Meta panel", "index.html", `hx-trigger="load, sieve:invalidate-session from:document, sieve:invalidate-assets from:document, sieve:container-membership-changed from:document, session:changed from:body, notes:changed from:body"`},
		{"the Meta panel's container", "templates/meta_panel.html", `hx-trigger="sieve:container-updated[detail.uuid=='{{.UUID}}'] from:document{{if .Container}}, sieve:container-saved[detail.uuid=='{{.UUID}}'] from:document{{end}}"`},
		{"the Notebooks item", "templates/sidebar.html", `hx-get="/ui/views/sidebar/ink" hx-trigger="` + notebooksRefresh + `"`},
		{"the Diary item", "templates/sidebar.html", `hx-get="/ui/views/sidebar/diary" hx-trigger="` + notebooksRefresh + `"`},
		{"the Chats item", "templates/sidebar.html", `hx-get="/ui/views/sidebar/chats" hx-trigger="` + chatsRefresh + `"`},
		{"Settings → Ink", "templates/settings.html", `hx-get="/ui/views/settings/ink" hx-trigger="load, ` + notebooksRefresh + `"`},
	} {
		if !strings.Contains(read(tc.file), tc.trigger) {
			t.Errorf("%s in %s does not carry %s", tc.view, tc.file, tc.trigger)
		}
	}

	retired := regexp.MustCompile(`sieve:invalidate-(notes|chats|intent)\b`)
	files, err := filepath.Glob(filepath.Join("..", "frontend", "src", "templates", "*.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range append(files, filepath.Join("..", "frontend", "src", "index.html")) {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if found := retired.FindString(string(raw)); found != "" {
			t.Errorf("%s still names %s", path, found)
		}
	}
}
