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
	"sieve:container-updated[detail.kind=='digital-note'&&detail.change!='content'] from:document, " +
	"sieve:container-deleted[detail.kind=='digital-note'] from:document"

// chatsRefresh is the hx-trigger of the Chats item, which lists chats by name, newest saved first.
const chatsRefresh = "sieve:containers-resync from:document, " +
	"sieve:container-updated[detail.kind=='chat'&&detail.change!='content'] from:document, " +
	"sieve:container-deleted[detail.kind=='chat'] from:document"

// treeRefresh is the hx-trigger of the sidebar's tree: the folders and the documents in them, by
// name. It shows nothing of a document's content or of whether it is saved.
const treeRefresh = "load, sieve:invalidate-folders from:document, " +
	"sieve:container-updated[(detail.kind=='note'||detail.kind=='buffer')&&(detail.change=='meta'||detail.change=='location')] from:document, " +
	"sieve:container-deleted[detail.kind=='note'||detail.kind=='buffer'] from:document, notes:changed from:body"

// metaRefresh is the Meta panel's refetch of the container uuid it shows, on the Meta tab: on
// every change to it but an edit not yet saved.
func metaRefresh(uuid string) string {
	trigger := "sieve:container-updated[detail.uuid=='" + uuid + "'&&detail.change!='content'] from:document"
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
		{"the settings dialog, closed by its form's own post alone", "templates/settings.html", `hx-on::after-request="if (event.detail.successful && event.detail.elt === this) document.getElementById('settings-dialog').close()"`},
		{"the tree", "index.html", `id="htmx-sidebar" class="sidebar" hx-get="/ui/views/sidebar" hx-trigger="` + treeRefresh + `"`},
		{"the prompts", "index.html", `hx-get="/ui/views/prompts" hx-trigger="load, sieve:invalidate-prompts from:document, notes:changed from:body"`},
		{"the Meta panel", "index.html", `hx-trigger="load, sieve:session-updated[detail.parts.includes('tabs')] from:document, sieve:invalidate-assets from:document, sieve:container-membership-changed from:document, notes:changed from:body"`},
		{"the Meta panel's container", "templates/meta_panel.html", `hx-trigger="sieve:container-updated[detail.uuid=='{{.UUID}}'&&detail.change!='content'] from:document"`},
		{"the Notebooks item", "templates/sidebar.html", `hx-get="/ui/views/sidebar/ink" hx-trigger="` + notebooksRefresh + `"`},
		{"the Diary item", "templates/sidebar.html", `hx-get="/ui/views/sidebar/diary" hx-trigger="` + notebooksRefresh + `"`},
		{"the Chats item", "templates/sidebar.html", `hx-get="/ui/views/sidebar/chats" hx-trigger="` + chatsRefresh + `"`},
		{"Settings → Ink", "templates/settings.html", `hx-get="/ui/views/settings/ink" hx-trigger="load, ` + notebooksRefresh + `"`},
	} {
		if !strings.Contains(read(tc.file), tc.trigger) {
			t.Errorf("%s in %s does not carry %s", tc.view, tc.file, tc.trigger)
		}
	}

	// One frame tells every change to a container, an edit not yet saved among them, so a view
	// that names no change refetches on every burst of typing.
	updated := regexp.MustCompile(`sieve:container-updated(\[[^\]]*\])? from:`)
	retired := regexp.MustCompile(`sieve:invalidate-(notes|chats|intent)\b|sieve:container-saved\b`)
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
		for _, trigger := range updated.FindAllString(string(raw), -1) {
			if !strings.Contains(trigger, "detail.change") {
				t.Errorf("%s refetches on %q, which names no change", path, trigger)
			}
		}
	}
}
