package domain

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"sieve/store"
	"sieve/store/filestore"
)

// containerTestStore is a temporary store with every category a container is
// born in prepared.
func containerTestStore(t *testing.T) *filestore.FileStore {
	t.Helper()
	st, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatal(err)
	}
	for _, cat := range []store.Category{WorkingCopy, LibraryCategory, Chats} {
		if err := st.PrepareCategory(cat); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// paragraphs parses a document's body as one block per paragraph, each block's
// id its paragraph; a body holding "unparseable" will not parse.
func paragraphs(body string) ([]SieveBlock, error) {
	if strings.Contains(body, "unparseable") {
		return nil, errors.New("paragraphs: unparseable")
	}
	var out []SieveBlock
	for _, p := range strings.Split(strings.TrimSpace(body), "\n\n") {
		out = append(out, SieveBlock{ID: p, Kind: "test-paragraph"})
	}
	return out, nil
}

// storedDocument is a document in cat over a body of front matter, then
// content, at version 3, with a file kept beside it.
func storedDocument(t *testing.T, st *filestore.FileStore, cat store.Category, content string) store.MetaStorable {
	t.Helper()
	ms, err := st.CreateMetaText(cat, "", []byte("---\ndisplay_name: Groceries\nsummary: Milk and eggs.\nversion: 3\n---\n"+content))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (store.OwnedAssets{Store: st}).Save(ms, "list.txt", []byte("milk")); err != nil {
		t.Fatal(err)
	}
	return ms
}

// Every container answers the contract from what it holds: its kind, what it
// is called and about, its .meta, its blocks in order, the files kept beside it
// and its version. Every container's .meta is a copy, so what is set on it
// reaches nothing: it is written by the container's service alone. A document reads its blocks out of its body on every call, and a body
// that will not parse holds none.
func TestContainer_Contract(t *testing.T) {
	st := containerTestStore(t)
	question := NewSieveBlock("ai-block", "", nil)
	question.Reidentify("q1")

	chatMS, err := st.CreateTyped(Chats, "019a0000-0000-7000-8000-0000000000c0", store.TypeChat,
		map[string]string{"display_name": "Planning", "summary": " Where to go. ", "version": "3"}, []byte("kind: chat\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (store.OwnedAssets{Store: st}).Save(chatMS, "list.txt", []byte("milk")); err != nil {
		t.Fatal(err)
	}
	nb := storedNotebook(t, map[string]string{"summary": "About kitchens.", "version": "3", "note_title": "Ideas"},
		notebookPage(notebookTestPage1, nil), notebookPage(notebookTestPage2, nil))

	for _, tc := range []struct {
		name      string
		container Container
		kind      ContainerKind
		called    string
		about     string
		blocks    []string
		assets    []string
		// metaKey is a key of its .meta beside the store's own, and metaValue its value.
		metaKey, metaValue string
	}{
		{"a buffer", NewBuffer(storedDocument(t, st, WorkingCopy, "first\n\nsecond\n"), paragraphs),
			KindBuffer, "Groceries", "Milk and eggs.", []string{"first", "second"}, []string{"list.txt"}, "display_name", "Groceries"},
		{"a note", NewNote(storedDocument(t, st, LibraryCategory, "only\n"), paragraphs),
			KindNote, "Groceries", "Milk and eggs.", []string{"only"}, []string{"list.txt"}, "display_name", "Groceries"},
		{"a document whose body will not parse", NewBuffer(storedDocument(t, st, WorkingCopy, "unparseable\n"), paragraphs),
			KindBuffer, "Groceries", "Milk and eggs.", nil, []string{"list.txt"}, "display_name", "Groceries"},
		{"a chat", NewChat(chatMS, []SieveBlock{question}),
			ChatKind, "Planning", "Where to go.", []string{"q1"}, []string{"list.txt"}, "display_name", "Planning"},
		{"a notebook", nb,
			NotebookKind, "Ideas", "About kitchens.", []string{notebookTestPage1, notebookTestPage2}, nil, "note_title", "Ideas"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.container
			var blocks, assets []string
			for _, b := range c.Blocks() {
				blocks = append(blocks, b.ID)
			}
			for _, a := range c.Assets() {
				assets = append(assets, a.Key())
			}
			if c.Kind() != tc.kind || c.Name() != tc.called || c.Summary() != tc.about {
				t.Errorf("a %s called %q about %q; want a %s called %q about %q", c.Kind(), c.Name(), c.Summary(), tc.kind, tc.called, tc.about)
			}
			if !slices.Equal(blocks, tc.blocks) || !slices.Equal(assets, tc.assets) {
				t.Errorf("holds %v beside %v; want %v beside %v", blocks, assets, tc.blocks, tc.assets)
			}
			if c.Version() != 3 {
				t.Errorf("version %d, want 3", c.Version())
			}
			meta := c.Meta()
			if meta.Version() != 3 || meta.All()[tc.metaKey] != tc.metaValue || meta.All()["uuid"] != c.UUID() {
				t.Errorf("meta %v; want version 3, %s %q and its uuid", meta.All(), tc.metaKey, tc.metaValue)
			}
			meta.SetDisplayName("Renamed")
			if c.Name() == "Renamed" || c.Meta().DisplayName() == "Renamed" {
				t.Error("a name set on its .meta reached it")
			}
		})
	}
}

// A chat is written as JSON as a container is reported whole: its uuid, kind, name and whole
// .meta, and none of its exchanges.
func TestChat_MarshalJSONIsTheChatAsAContainerIsReported(t *testing.T) {
	st := containerTestStore(t)
	ms, err := st.CreateTyped(Chats, "019a0000-0000-7000-8000-0000000000c1", store.TypeChat,
		map[string]string{"display_name": "Planning", "version": "2"}, []byte("kind: chat\n"))
	if err != nil {
		t.Fatal(err)
	}
	question := NewSieveBlock("ai-block", "", nil)
	question.Reidentify("q1")
	got, err := json.Marshal(NewChat(ms, []SieveBlock{question}))
	if err != nil {
		t.Fatal(err)
	}
	var read map[string]any
	if err := json.Unmarshal(got, &read); err != nil {
		t.Fatal(err)
	}
	meta, _ := read["meta"].(map[string]any)
	if len(read) != 4 || read["uuid"] != ms.Key() || read["kind"] != string(ChatKind) || read["name"] != "Planning" ||
		meta["display_name"] != "Planning" || meta["version"] != "2" || meta["uuid"] != ms.Key() {
		t.Errorf("the chat is written as %s", got)
	}
}

// A document tells one with no blocks from one whose body cannot be read: Parse
// is the body's blocks, or why it will not parse, where Blocks is then empty.
func TestDocument_ParseSaysWhyABodyWillNotParse(t *testing.T) {
	st := containerTestStore(t)
	for _, tc := range []struct {
		name    string
		content string
		blocks  int
		fails   bool
	}{
		{"a body that parses", "one\n\ntwo\n", 2, false},
		{"a body that will not parse", "unparseable\n", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := NewBuffer(storedDocument(t, st, WorkingCopy, tc.content), paragraphs)
			blocks, err := doc.Parse()
			if len(blocks) != tc.blocks || (err != nil) != tc.fails {
				t.Errorf("Parse = %d blocks, %v", len(blocks), err)
			}
			if got := doc.Blocks(); len(got) != tc.blocks {
				t.Errorf("Blocks = %d, want %d", len(got), tc.blocks)
			}
		})
	}
}
