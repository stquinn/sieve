package services

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"sieve/sieve/domain"
	"sieve/store"
	"sieve/store/filestore"
)

// newTestDocumentService builds a service over a fresh store whose documents
// parse into nothing (givenTexts with none given).
func newTestDocumentService(t *testing.T) (*DocumentService, *filestore.FileStore) {
	t.Helper()
	ds, fs, _ := newSearchedDocumentService(t, nil)
	return ds, fs
}

// newSearchedDocumentService builds a service over a fresh store whose format
// answers given, counted.
func newSearchedDocumentService(t *testing.T, given givenTexts) (*DocumentService, *filestore.FileStore, *countingFormat) {
	t.Helper()
	fs, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	format := &countingFormat{DocumentFormat: given}
	ds, err := NewDocumentService(fs, format, nil)
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	return ds, fs, format
}

// givenTexts is the document format of a test: for each body it holds, the
// texts the test gives that body's blocks, one block per text. A body it does
// not hold does not parse.
type givenTexts map[string][]domain.BlockText

func (g givenTexts) Deserialize(body string) ([]domain.SieveBlock, error) {
	texts, ok := g[body]
	if !ok {
		return nil, errors.New("givenTexts: no texts given for this body")
	}
	blocks := make([]domain.SieveBlock, len(texts))
	for i, text := range texts {
		blocks[i] = domain.SieveBlock{ID: text.Block, Kind: "given", Attrs: map[string]interface{}{"text": text.Text}}
	}
	return blocks, nil
}

func (givenTexts) Texts(blocks []domain.SieveBlock) []domain.BlockText {
	out := make([]domain.BlockText, len(blocks))
	for i, b := range blocks {
		out[i] = domain.BlockText{Block: b.ID, Text: b.StringAttr("text")}
	}
	return out
}

// countingFormat counts the bodies its DocumentFormat is asked to parse.
type countingFormat struct {
	DocumentFormat
	mu     sync.Mutex
	parses int
}

func (c *countingFormat) Deserialize(body string) ([]domain.SieveBlock, error) {
	c.mu.Lock()
	c.parses++
	c.mu.Unlock()
	return c.DocumentFormat.Deserialize(body)
}

// parsesDuring is how many bodies act parsed.
func (c *countingFormat) parsesDuring(act func()) int {
	c.mu.Lock()
	before := c.parses
	c.mu.Unlock()
	act()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.parses - before
}

// seedBlockIn creates a type: block storable whose name and body carry the word
// the search assertions look for.
func seedBlockIn(t *testing.T, fs *filestore.FileStore, cat store.Category, key string) store.MetaStorable {
	t.Helper()
	ms, err := fs.CreateTyped(cat, key, store.TypeBlock,
		map[string]string{store.MetaKeyKind: "test-kind", "display_name": "Untitled 41 quarantined"},
		[]byte("title: quarantined\n"))
	if err != nil {
		t.Fatalf("CreateTyped: %v", err)
	}
	return ms
}

// seedFiledNote creates a buffer, records an AI recommendation of its metadata,
// and files it into the library.
func seedFiledNote(t *testing.T, ds *DocumentService, title, folder string, tags []string, summary, body string) domain.Document {
	t.Helper()
	doc := newBuffer(t, ds)
	var err error
	doc.SetBody([]byte(body))
	if doc, err = ds.Save(doc); err != nil {
		t.Fatalf("Save buffer: %v", err)
	}
	// distinct filenames; the fallback is a shared timestamp
	rec := &domain.FilingRecommendation{Keep: true, Title: title, Filename: domain.ToKebab(title), Folder: folder, Summary: summary, Tags: tags}
	if _, err := ds.UpdateAiMetadata(doc.UUID(), rec, ""); err != nil {
		t.Fatalf("UpdateAiMetadata: %v", err)
	}
	filed, err := ds.File(doc.UUID())
	if err != nil {
		t.Fatalf("File note %q: %v", title, err)
	}
	return filed
}

func TestDocumentService_FilePromotesBufferAndAssets(t *testing.T) {
	ds, fs := newTestDocumentService(t)

	// 1. Create a new buffer
	doc := newBuffer(t, ds)

	// 2. Attach an asset to the buffer via the FileStore
	// We need to simulate what AssetService does
	asset, err := fs.CreateAsset(domain.WorkingCopy, doc.Storable().Meta()["uuid"], "img1", []byte("fake-png"))
	if err != nil {
		t.Fatalf("Failed to create asset: %v", err)
	}

	// 3. Attach it to the document
	doc.Storable().AttachAsset(asset)

	oldExtRef := asset.ExternalRef()

	// Add markdown containing the external ref to the body
	doc.Storable().SetBody([]byte("Image: ![](" + oldExtRef + ")"))

	// Save document to persist it
	doc, err = ds.Save(doc)
	if err != nil {
		t.Fatalf("Failed to save document: %v", err)
	}

	// Set display name and folder so that filing moves, reparents and renames it.
	uuid := doc.UUID()
	if _, err := ds.UpdateAiMetadata(uuid, &domain.FilingRecommendation{Title: "My Test Note", Folder: "projects"}, ""); err != nil {
		t.Fatalf("UpdateAiMetadata: %v", err)
	}

	// 4. File the document (promotes to Library)
	filedDoc, err := ds.File(uuid)
	if err != nil {
		t.Fatalf("Failed to file document: %v", err)
	}

	// 5. Verify the filed document
	if filedDoc.Kind() != domain.KindNote {
		t.Errorf("Expected filed document to be a Note, got %v", filedDoc.Kind())
	}

	// Read the new body
	newBody := string(filedDoc.Body())
	newOwns := filedDoc.Storable().Owns()

	if len(newOwns) == 0 {
		t.Fatal("Owned assets lost during File operation")
	}

	// A block stores its asset as sieve://{uuid}/{key}, so filing must keep the
	// uuid and leave the asset reachable under it.
	if filedDoc.UUID() != uuid {
		t.Fatalf("filing changed the uuid: %q -> %q", uuid, filedDoc.UUID())
	}
	reloaded, err := ds.LoadByUUID(uuid)
	if err != nil || reloaded.Kind() != domain.KindNote {
		t.Fatalf("LoadByUUID(%s) after filing = %v, %v; want the filed note", uuid, reloaded, err)
	}
	key := newOwns[0].Key()
	if data, err := NewAssetService(fs, "").ServeAssetData(uuid, key); err != nil || string(data) != "fake-png" {
		t.Errorf("asset %s/%s after filing = %q, %v; want the original bytes", uuid, key, data, err)
	}
	if !strings.Contains(newBody, oldExtRef) {
		t.Errorf("Expected body to still contain the stable asset ref %q, got: %s", oldExtRef, newBody)
	}
}

// Concurrent .meta verbs on one document, and a content Save of the document as
// loaded before them, each keep what they wrote: none starts from a .meta another
// is about to replace.
func TestDocumentService_ConcurrentWritesKeepEachField(t *testing.T) {
	ds, _ := newTestDocumentService(t)
	for i := range 50 {
		doc := newBuffer(t, ds)
		uuid, name, body := doc.UUID(), fmt.Sprintf("Named %d", i), fmt.Sprintf("body %d", i)
		loaded, err := ds.LoadByUUID(uuid)
		if err != nil {
			t.Fatalf("LoadByUUID: %v", err)
		}
		loaded.SetBody([]byte(body))
		var wg sync.WaitGroup
		for verb, write := range map[string]func() error{
			"IncrementFocusCount": func() error { _, err := ds.IncrementFocusCount(uuid); return err },
			"SetUserIntent":       func() error { _, err := ds.SetUserIntent(uuid, "keep"); return err },
			"Rename":              func() error { _, err := ds.Rename(uuid, name); return err },
			"UpdateAiMetadata": func() error {
				_, err := ds.UpdateAiMetadata(uuid, &domain.FilingRecommendation{Keep: true, Summary: "kept"}, "")
				return err
			},
			"Save": func() error { _, err := ds.Save(loaded); return err },
		} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := write(); err != nil {
					t.Errorf("%s: %v", verb, err)
				}
			}()
		}
		wg.Wait()
		got, err := ds.LoadByUUID(uuid)
		if err != nil {
			t.Fatalf("LoadByUUID: %v", err)
		}
		m := got.Meta()
		if intent := m.UserIntent(); m.FocusCount() != 1 || intent == nil || *intent != "keep" || m.DisplayName() != name ||
			m.Summary() == nil || *m.Summary() != "kept" || string(got.Body()) != body {
			t.Fatalf("run %d lost a write: meta %v, body %q", i, m.All(), got.Body())
		}
	}
}

// seedBuffer creates an unfiled buffer with a name, a body, and the summary and
// tags Smart Metadata gives it.
func seedBuffer(t *testing.T, ds *DocumentService, title, summary string, tags []string, body string) domain.Document {
	t.Helper()
	doc := newBuffer(t, ds)
	var err error
	doc.SetBody([]byte(body))
	if doc, err = ds.Save(doc); err != nil {
		t.Fatalf("Save buffer: %v", err)
	}
	rec := &domain.FilingRecommendation{Keep: true, Title: title, Summary: summary, Tags: tags}
	if doc, err = ds.UpdateAiMetadata(doc.UUID(), rec, ""); err != nil {
		t.Fatalf("UpdateAiMetadata: %v", err)
	}
	return doc
}

// A user intent for a uuid that names no document is refused, and stores nothing.
func TestDocumentService_SetUserIntentRefusesAnUnknownDocument(t *testing.T) {
	ds, _ := newTestDocumentService(t)
	ghost := "019ff000-0000-7000-8000-00000000dead"
	if doc, err := ds.SetUserIntent(ghost, "keep"); err == nil || doc != nil {
		t.Errorf("SetUserIntent(ghost) = %v, %v; want an error", doc, err)
	}
	if _, err := ds.LoadByUUID(ghost); err == nil {
		t.Error("the refused intent stored a document")
	}
}

// Search answers every document, note or buffer, on all four fields, under the
// criteria's kinds, durable-only and folder, in no order of its own; the limit
// is the Router's to apply, so a source offers every hit.
func TestDocumentService_SearchAnswersTheCriteria(t *testing.T) {
	authBody := "# Heading\n\nA sentence about goroutines.\n\n```ai-block\nstatus: COMPLETE\n```"
	ds, _, _ := newSearchedDocumentService(t, givenTexts{
		authBody:             {{Block: "h", Text: "Heading"}, {Block: "p", Text: "A sentence about goroutines."}, {Block: "ai", Text: "An answer."}},
		"milk, eggs":         {{Block: "g", Text: "milk, eggs"}},
		"scratch goroutines": {{Block: "s", Text: "scratch goroutines"}},
	})
	seedFiledNote(t, ds, "Auth Design", "design/api", []string{"security"}, "Token exchange rules.", authBody)
	seedFiledNote(t, ds, "Grocery List", "", []string{"personal"}, "weekly shop", "milk, eggs")
	seedBuffer(t, ds, "Scratch Auth", "buffer summary words", []string{"buffertag"}, "scratch goroutines")

	all := domain.SearchFields{domain.SearchName, domain.SearchSummary, domain.SearchTags, domain.SearchContent}
	for _, tc := range []struct {
		name     string
		criteria domain.SearchCriteria
		want     []string
	}{
		{"name", domain.SearchCriteria{Terms: "AUTH", Fields: domain.SearchFields{domain.SearchName}}, []string{"Auth Design", "Scratch Auth"}},
		{"summary", domain.SearchCriteria{Terms: "token exchange", Fields: domain.SearchFields{domain.SearchSummary}}, []string{"Auth Design"}},
		{"tags", domain.SearchCriteria{Terms: "personal", Fields: domain.SearchFields{domain.SearchTags}}, []string{"Grocery List"}},
		{"content", domain.SearchCriteria{Terms: "goroutines", Fields: domain.SearchFields{domain.SearchContent}}, []string{"Auth Design", "Scratch Auth"}},
		{"content is the blocks' text, not the file", domain.SearchCriteria{Terms: "complete", Fields: domain.SearchFields{domain.SearchContent}}, nil},
		{"name is not content", domain.SearchCriteria{Terms: "milk", Fields: domain.SearchFields{domain.SearchName}}, nil},
		{"name and content", domain.SearchCriteria{Terms: "milk", Fields: domain.SearchFields{domain.SearchName, domain.SearchContent}}, []string{"Grocery List"}},
		{"terms with no field", domain.SearchCriteria{Terms: "auth"}, nil},
		{"a buffer is matched on its summary", domain.SearchCriteria{Terms: "buffer summary", Fields: all}, []string{"Scratch Auth"}},
		{"a buffer is matched on its tags", domain.SearchCriteria{Terms: "buffertag", Fields: all}, []string{"Scratch Auth"}},
		{"no terms is everything", domain.SearchCriteria{Fields: all}, []string{"Auth Design", "Grocery List", "Scratch Auth"}},
		{"kinds: notes", domain.SearchCriteria{Kinds: []string{"note"}}, []string{"Auth Design", "Grocery List"}},
		{"kinds: buffers", domain.SearchCriteria{Kinds: []string{"buffer"}}, []string{"Scratch Auth"}},
		{"kinds: none held here", domain.SearchCriteria{Kinds: []string{"digital-note"}}, nil},
		{"durable only", domain.SearchCriteria{Terms: "auth", Fields: all, DurableOnly: true}, []string{"Auth Design"}},
		{"folder", domain.SearchCriteria{Folder: "design"}, []string{"Auth Design"}},
		{"folder nested and cased", domain.SearchCriteria{Folder: "/Design/API/"}, []string{"Auth Design"}},
		{"folder is not a name prefix", domain.SearchCriteria{Folder: "des"}, nil},
		{"folder leaves out buffers", domain.SearchCriteria{Terms: "scratch", Fields: all, Folder: "design"}, nil},
		{"a source ignores the limit", domain.SearchCriteria{Limit: 2}, []string{"Auth Design", "Grocery List", "Scratch Auth"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hits, err := ds.Search(tc.criteria)
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			var got []string
			for _, h := range hits {
				got = append(got, h.Title)
			}
			slices.Sort(got)
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Errorf("Search = %q, want %q", got, tc.want)
			}
		})
	}
}

// A hit carries what every consumer shows: its address, kind, the fields that
// matched, the folder and snippet that disambiguate it, its own summary, tags
// and when it changed.
func TestDocumentService_SearchHitsCarryWhatConsumersShow(t *testing.T) {
	const authFlow, scribbles, minted = "01a25dc5-0000-7000-8000-000000000001", "01a25dc5-0000-7000-8000-000000000002", "01a25dc5-0000-7000-8000-000000000003"
	noteBody := "# Heading\n\n<!--s:{id: " + authFlow + ", uri: x}-->The auth flow is here.\n\nUnmarked zebras."
	bufBody := "<!--s:{id: " + scribbles + "}-->auth scribbles"
	ds, _, _ := newSearchedDocumentService(t, givenTexts{
		noteBody: {{Block: "h", Text: "Heading"}, {Block: authFlow, Text: "The auth flow is here."}, {Block: minted, Text: "Unmarked zebras."}},
		bufBody:  {{Block: scribbles, Text: "auth scribbles"}},
	})
	note := seedFiledNote(t, ds, "Auth Design", "design", []string{"security"}, "Token exchange rules.", noteBody)
	buf := seedBuffer(t, ds, "Scratch", "", nil, bufBody)

	hits, err := ds.Search(domain.SearchCriteria{Terms: "auth", Fields: domain.SearchFields{
		domain.SearchContent, domain.SearchName, domain.SearchSummary, domain.SearchTags}})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("hits = %+v, want the note and the buffer", hits)
	}
	n, b := hits[0], hits[1]
	if n.URI != domain.NewContainerAddress(note.UUID()).String() || n.Container() != note.UUID() || n.Kind != "note" {
		t.Errorf("note hit = %+v", n)
	}
	if fmt.Sprint(n.Matched) != "[NAME CONTENT]" {
		t.Errorf("note matched %v, want NAME then CONTENT", n.Matched)
	}
	if n.Folder != "design" || n.Detail != "design · The auth flow is here." {
		t.Errorf("folder %q detail %q, want the folder then the matching block's text", n.Folder, n.Detail)
	}
	if want := domain.NewLeafAddress(note.UUID(), authFlow).String(); n.At != want {
		t.Errorf("note At = %q, want the matching block %q", n.At, want)
	}
	if n.Summary != "Token exchange rules." || fmt.Sprint(n.Tags) != "[security]" || n.Modified == "" {
		t.Errorf("note hit = %+v, want its summary, tags and modified time", n)
	}
	if b.Container() != buf.UUID() || b.At != domain.NewLeafAddress(buf.UUID(), scribbles).String() || b.Kind != "buffer" || b.Folder != "" || len(b.Tags) != 0 || fmt.Sprint(b.Matched) != "[CONTENT]" {
		t.Errorf("buffer hit = %+v", b)
	}

	// A block still holding a legacy handle is not addressed: the handle names
	// nothing once the document opens.
	legacy, err := ds.Search(domain.SearchCriteria{Terms: "heading", Fields: domain.SearchFields{domain.SearchContent}})
	if err != nil || len(legacy) != 1 || legacy[0].At != "" || !strings.Contains(legacy[0].Detail, "Heading") {
		t.Errorf("legacy-handle hit = %+v, %v; want the note with its snippet and no At", legacy, err)
	}

	// A block the file gives no id is not addressed: the id the parse minted for
	// it is in no file.
	unmarked, err := ds.Search(domain.SearchCriteria{Terms: "zebras", Fields: domain.SearchFields{domain.SearchContent}})
	if err != nil || len(unmarked) != 1 || unmarked[0].At != "" || !strings.Contains(unmarked[0].Detail, "zebras") {
		t.Errorf("unmarked-block hit = %+v, %v; want the note with its snippet and no At", unmarked, err)
	}
}

// A document's block texts are parsed once per content and held until its
// content changes or it is deleted: no search evicts what it did not reach.
// Each case seeds, searches once to fill the cache, then counts the bodies
// parsed by its act.
func TestDocumentService_SearchHoldsEachDocumentsTexts(t *testing.T) {
	const body, other = "held words", "other words"
	given := givenTexts{body: {{Block: "b", Text: body}}, other: {{Block: "o", Text: other}}}
	words := domain.SearchCriteria{Terms: "words", Fields: domain.SearchFields{domain.SearchContent}}
	search := func(t *testing.T, ds *DocumentService, c domain.SearchCriteria) {
		t.Helper()
		if _, err := ds.Search(c); err != nil {
			t.Fatalf("Search: %v", err)
		}
	}
	resave := func(t *testing.T, ds *DocumentService, doc domain.Document, content string) {
		t.Helper()
		loaded, err := ds.LoadByUUID(doc.UUID())
		if err != nil {
			t.Fatalf("LoadByUUID: %v", err)
		}
		loaded.SetBody([]byte(content))
		if _, err := ds.Save(loaded); err != nil {
			t.Fatalf("Save: %v", err)
		}
	}
	for _, tc := range []struct {
		name string
		// act runs between the filling search and the counted one.
		act  func(t *testing.T, ds *DocumentService, docs []domain.Document)
		want int
	}{
		{"a durable-only search keeps a buffer's texts", func(t *testing.T, ds *DocumentService, _ []domain.Document) {
			search(t, ds, domain.SearchCriteria{Terms: "words", Fields: words.Fields, DurableOnly: true})
		}, 0},
		{"each of two documents with one body is held under its own uuid", func(*testing.T, *DocumentService, []domain.Document) {}, 0},
		{"a document saved with the same content is not parsed again", func(t *testing.T, ds *DocumentService, docs []domain.Document) {
			resave(t, ds, docs[0], body)
		}, 0},
		{"a document saved with other content is parsed again", func(t *testing.T, ds *DocumentService, docs []domain.Document) {
			resave(t, ds, docs[0], other)
		}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds, _, format := newSearchedDocumentService(t, given)
			docs := []domain.Document{seedBuffer(t, ds, "First", "", nil, body), seedBuffer(t, ds, "Second", "", nil, body)}
			if got := format.parsesDuring(func() { search(t, ds, words) }); got != 2 {
				t.Fatalf("filling search parsed %d bodies, want 2", got)
			}
			tc.act(t, ds, docs)
			if got := format.parsesDuring(func() { search(t, ds, words) }); got != tc.want {
				t.Errorf("search parsed %d bodies, want %d", got, tc.want)
			}
		})
	}
}

// A deleted document's texts are not held, whether it went alone or with its
// folder.
func TestDocumentService_DeleteDropsHeldTexts(t *testing.T) {
	given := givenTexts{"held words": {{Block: "b", Text: "held words"}}}
	for _, tc := range []struct {
		name   string
		delete func(ds *DocumentService, doc domain.Document) error
	}{
		{"Delete", func(ds *DocumentService, doc domain.Document) error { return ds.Delete(doc.UUID()) }},
		{"DeleteFolder", func(ds *DocumentService, _ domain.Document) error { return ds.DeleteFolder("doomed") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds, _, _ := newSearchedDocumentService(t, given)
			doc := seedFiledNote(t, ds, "Doomed", "doomed", nil, "", "held words")
			if _, err := ds.Search(domain.SearchCriteria{Terms: "words", Fields: domain.SearchFields{domain.SearchContent}}); err != nil {
				t.Fatalf("Search: %v", err)
			}
			if _, held := ds.texts.entries[doc.UUID()]; !held {
				t.Fatalf("texts not held for %s after a search reached it", doc.UUID())
			}
			if err := tc.delete(ds, doc); err != nil {
				t.Fatalf("delete: %v", err)
			}
			if _, held := ds.texts.entries[doc.UUID()]; held {
				t.Errorf("texts still held for %s after %s", doc.UUID(), tc.name)
			}
		})
	}
}

// A folder delete erases every document beneath it in one filesystem call that
// names only the folder, so nothing sweeps those documents out of whatever the
// store uses to resolve uuids. Until DeleteFolder forgets them, LoadByUUID
// keeps handing back a storable for a document whose directory is gone — a
// dangling read that succeeds, which is worse than the honest failure below.
func TestDocumentService_DeleteFolderStopsResolvingTheUUIDsItTook(t *testing.T) {
	ds, fs := newTestDocumentService(t)

	buried := map[string]bool{}
	for _, title := range []string{"First", "Second"} {
		doc := seedFiledNote(t, ds, title, "Doomed", nil, "", "body")
		if _, err := ds.LoadByUUID(doc.UUID()); err != nil {
			t.Fatalf("seeded note %s does not resolve before the delete: %v", title, err)
		}
		buried[doc.UUID()] = true
	}
	// A block beneath the folder goes with it, so its uuid must stop resolving too.
	blk := seedBlockIn(t, fs, domain.LibraryCategory, "doomed-block")
	folderStorable, err := fs.CreateOrLoadFolder(domain.LibraryCategory, domain.CleanFolderPath("Doomed"))
	if err != nil {
		t.Fatalf("CreateOrLoadFolder: %v", err)
	}
	if _, err := fs.Reparent(blk, folderStorable); err != nil {
		t.Fatalf("Reparent: %v", err)
	}
	buried[blk.Key()] = true

	entries, err := ds.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	folder := ""
	for _, e := range entries {
		if e.IsDir && e.Name == "Doomed" {
			folder = e.ID
		}
	}
	if folder == "" {
		t.Fatal("the seeded folder is not in the tree")
	}

	if err := ds.DeleteFolder(folder); err != nil {
		t.Fatalf("DeleteFolder: %v", err)
	}
	for uuid := range buried {
		if _, err := fs.LoadByUUID(uuid); err == nil {
			t.Errorf("uuid %s still resolves after the folder that held it was deleted", uuid)
		}
	}
}

// #89 — the delete dialog promised the folder "must be empty" while the delete
// was os.RemoveAll. Telling the truth means counting what goes BEFORE it goes,
// and the count has to reach through sub-folders: those documents are destroyed
// just as thoroughly as the ones sitting directly in the folder.
func TestDocumentService_FolderContents_CountsEverythingBeneath(t *testing.T) {
	ds, _ := newTestDocumentService(t)

	seedFiledNote(t, ds, "Top One", "Doomed", nil, "", "body")
	seedFiledNote(t, ds, "Top Two", "Doomed", nil, "", "body")
	seedFiledNote(t, ds, "Buried", "Doomed/Deeper", nil, "", "body")

	folderID := func(name string) string {
		entries, err := ds.List()
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		var walk func([]NoteEntry) string
		walk = func(es []NoteEntry) string {
			for _, e := range es {
				if e.IsDir && e.Name == name {
					return e.ID
				}
				if found := walk(e.Children); found != "" {
					return found
				}
			}
			return ""
		}
		id := walk(entries)
		if id == "" {
			t.Fatalf("folder %q is not in the tree", name)
		}
		return id
	}

	got, err := ds.FolderContents(folderID("Doomed"))
	if err != nil {
		t.Fatalf("FolderContents: %v", err)
	}
	if got.Notes != 3 {
		t.Errorf("Notes = %d, want 3 (two here, one a level down)", got.Notes)
	}
	if got.Folders != 1 {
		t.Errorf("Folders = %d, want 1 (Deeper)", got.Folders)
	}

	if err := ds.NewFolder("Vacant"); err != nil {
		t.Fatalf("NewFolder: %v", err)
	}
	empty, err := ds.FolderContents(folderID("Vacant"))
	if err != nil {
		t.Fatalf("FolderContents(empty): %v", err)
	}
	if empty != (FolderContents{}) {
		t.Errorf("empty folder counted as %+v", empty)
	}
	if got, err := ds.FolderContents("nosuchfolder"); err == nil {
		t.Errorf("a folder that is not there counted as %+v, want an error", got)
	}
}

// A folder keeps its id and what is in it when it is renamed, its name taken without the space
// around it. A folder is neither made with a blank name nor renamed to one.
func TestDocumentService_FoldersAreNamedAndNeverBlank(t *testing.T) {
	ds, _ := newTestDocumentService(t)
	named := func() map[string]string {
		t.Helper()
		entries, err := ds.List()
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		names := map[string]string{}
		for _, e := range entries {
			if e.IsDir {
				names[e.Name] = e.ID
			}
		}
		return names
	}
	if err := ds.NewFolder(" Ideas "); err != nil {
		t.Fatalf("NewFolder: %v", err)
	}
	id := named()["Ideas"]
	if id == "" {
		t.Fatalf("the folders are %v, want Ideas", named())
	}
	doc := seedFiledNote(t, ds, "First", "Ideas", nil, "", "body")
	for _, blank := range []string{"", "  "} {
		if err := ds.NewFolder(blank); !errors.Is(err, domain.RefusalBlankName) {
			t.Errorf("NewFolder(%q): %v, want domain.RefusalBlankName", blank, err)
		}
		if err := ds.RenameFolder(id, blank); !errors.Is(err, domain.RefusalBlankName) {
			t.Errorf("RenameFolder(%q): %v, want domain.RefusalBlankName", blank, err)
		}
	}
	if err := ds.RenameFolder(id, " Later "); err != nil {
		t.Fatalf("RenameFolder: %v", err)
	}
	if names := named(); len(names) != 1 || names["Later"] != id {
		t.Errorf("the folders are %v, want Later alone, its id still %s", names, id)
	}
	if held, err := ds.FolderContents(id); err != nil || held.Notes != 1 {
		t.Errorf("the renamed folder holds %+v, %v; want its note", held, err)
	}
	if _, err := ds.LoadByUUID(doc.UUID()); err != nil {
		t.Errorf("the note in the renamed folder: %v", err)
	}
}

// A block is refused and unseen in every category it can reach, directly or by a
// move: the category alone must never make a YAML body read as a Note.
func TestDocumentService_RefusesABlockInEveryCategory(t *testing.T) {
	placements := []struct {
		name string
		seed func(t *testing.T, fs *filestore.FileStore) string
	}{
		{"working copy", func(t *testing.T, fs *filestore.FileStore) string {
			return seedBlockIn(t, fs, domain.WorkingCopy, "b").Key()
		}},
		{"library", func(t *testing.T, fs *filestore.FileStore) string {
			return seedBlockIn(t, fs, domain.LibraryCategory, "b").Key()
		}},
		{"blocks", func(t *testing.T, fs *filestore.FileStore) string {
			return seedBlockIn(t, fs, domain.Blocks, "b").Key()
		}},
		{"moved to the library", func(t *testing.T, fs *filestore.FileStore) string {
			moved, err := fs.Move(seedBlockIn(t, fs, domain.Blocks, "b"), domain.LibraryCategory)
			if err != nil {
				t.Fatalf("Move: %v", err)
			}
			return moved.Key()
		}},
		{"in a library folder", func(t *testing.T, fs *filestore.FileStore) string {
			folder, err := fs.CreateOrLoadFolder(domain.LibraryCategory, "folder")
			if err != nil {
				t.Fatalf("CreateOrLoadFolder: %v", err)
			}
			moved, err := fs.Reparent(seedBlockIn(t, fs, domain.LibraryCategory, "b"), folder)
			if err != nil {
				t.Fatalf("Reparent: %v", err)
			}
			return moved.Key()
		}},
	}
	for _, tc := range placements {
		t.Run(tc.name, func(t *testing.T) {
			ds, fs, _ := newSearchedDocumentService(t, givenTexts{"body mentioning quarantined": {{Block: "b", Text: "body mentioning quarantined"}}})
			note := seedFiledNote(t, ds, "Real Note", "", nil, "", "body mentioning quarantined")
			uuid := tc.seed(t, fs)

			if doc, err := ds.LoadByUUID(uuid); !errors.Is(err, domain.ErrNotADocument) {
				t.Errorf("LoadByUUID = %v, %v; want ErrNotADocument", doc, err)
			}

			uuids, err := ds.AllUUIDs()
			if err != nil {
				t.Fatalf("AllUUIDs: %v", err)
			}
			if len(uuids) != 1 || uuids[0] != note.UUID() {
				t.Errorf("AllUUIDs = %v, want only the note", uuids)
			}

			results, err := ds.Search(domain.SearchCriteria{Terms: "quarantined", Fields: domain.SearchFields{domain.SearchName, domain.SearchContent}})
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			if len(results) != 1 || results[0].Container() != note.UUID() {
				t.Errorf("Search = %+v, want only the note", results)
			}

			if got := ds.Count(); got != 1 {
				t.Errorf("Count = %d, want 1", got)
			}

			entries, err := ds.List()
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			var walk func(es []NoteEntry)
			walk = func(es []NoteEntry) {
				for _, e := range es {
					if e.ID == uuid {
						t.Errorf("the sidebar tree holds the block: %+v", e)
					}
					walk(e.Children)
				}
			}
			walk(entries)

			buffer, err := ds.New(domain.KindBuffer)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if got := buffer.Meta().DisplayName(); got != "Untitled 1" {
				t.Errorf("new buffer named %q; a block's name must not advance the counter", got)
			}
		})
	}
}

// Buffers lists every buffer oldest created first, whatever order their uuids
// were minted in: a tie on the created time falls to the lesser uuid, a buffer
// with no created time is last, and one with no uuid is left out.
func TestDocumentService_BuffersAreOldestCreatedFirst(t *testing.T) {
	const early, mid, late = "2026-01-01T09:00:00", "2026-01-01T10:00:00", "2026-01-01T11:00:00"
	for _, tc := range []struct {
		name    string
		created []string // the created time given to each buffer, in the order their uuids were minted
		noUUID  int      // the buffer whose uuid is taken from its .meta; -1 for none
		want    []int
	}{
		{"created disagrees with minted", []string{late, mid, early}, -1, []int{2, 1, 0}},
		{"a tie falls to the lesser uuid", []string{mid, early, mid}, -1, []int{1, 0, 2}},
		{"no created time is last", []string{"", late, early}, -1, []int{2, 1, 0}},
		{"no uuid is left out", []string{late, mid, early}, 1, []int{2, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds, fs := newTestDocumentService(t)
			var uuids []string
			for i, created := range tc.created {
				doc, err := ds.New(domain.KindBuffer)
				if err != nil {
					t.Fatalf("New: %v", err)
				}
				uuids = append(uuids, doc.UUID())
				s, err := fs.Load(domain.WorkingCopy, doc.UUID())
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
				ms := s.(store.MetaStorable)
				meta := maps.Clone(ms.Meta())
				meta["created"] = created
				if i == tc.noUUID {
					delete(meta, "uuid")
				}
				ms.SetMeta(meta)
				if _, err := fs.SaveMeta(ms); err != nil {
					t.Fatalf("SaveMeta: %v", err)
				}
			}
			if !slices.IsSorted(uuids) {
				t.Fatalf("uuids minted out of order: %v", uuids)
			}
			buffers, err := ds.Buffers()
			if err != nil {
				t.Fatalf("Buffers: %v", err)
			}
			var got, want []string
			for _, b := range buffers {
				got = append(got, b.UUID())
			}
			for _, i := range tc.want {
				want = append(want, uuids[i])
			}
			if !slices.Equal(got, want) {
				t.Errorf("Buffers = %v, want %v", got, want)
			}
		})
	}
}

// newBuffer is a new, empty buffer made through ds.
func newBuffer(t testing.TB, ds *DocumentService) domain.Document {
	t.Helper()
	made, err := ds.New(domain.KindBuffer)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return made.(domain.Document)
}
