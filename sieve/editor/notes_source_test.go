package editor

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/services"
)

// seedFiledNote creates a buffer, records an AI recommendation of its metadata,
// and files it into the library.
// It is a deliberate second copy of the services-package fixture: an unexported
// test helper cannot cross a package boundary.
func seedFiledNote(t *testing.T, ds *services.DocumentService, title, folder string, tags []string, summary, body string) domain.Document {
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

// reviseNote writes a new body over an existing document. Every Save writes a
// snapshot, so this is how a test grows the history a pin can name.
func reviseNote(t *testing.T, ds *services.DocumentService, doc domain.Document, body string) domain.Document {
	t.Helper()
	doc.SetBody([]byte(body))
	saved, err := ds.Save(doc)
	if err != nil {
		t.Fatalf("Save revision: %v", err)
	}
	return saved
}

// latestVersion reads the newest ordinal out of a document's history. Tests ask
// the store what the version numbers are rather than assuming them, because the
// ordinal a given seeding path lands on is the store's business, not theirs.
func latestVersion(t *testing.T, doc domain.Document) int {
	t.Helper()
	versions := doc.Versions()
	if len(versions) == 0 {
		t.Fatal("document has no history")
	}
	n, err := strconv.Atoi(versions[0].ID)
	if err != nil {
		t.Fatalf("version ref %q is not a decimal ordinal: %v", versions[0].ID, err)
	}
	return n
}

// pinnedURI spells sieve://{uuid}?version={n}.
func pinnedURI(uuid string, version int) string {
	return domain.NewContainerAddress(uuid).String() + "?version=" + strconv.Itoa(version)
}

func newTestNotesSource(t *testing.T, reg *block.Registry) (*NotesSource, *services.DocumentService) {
	t.Helper()
	ds, _ := newTestDocumentService(t, reg)
	return NewNotesSource(ds, reg), ds
}

func TestNotesSource_ResolvesALiveAddress(t *testing.T) {
	src, ds := newTestNotesSource(t, newTestRegistry())
	note := seedFiledNote(t, ds, "Auth Design", "design", []string{"auth"},
		"Token exchange and refresh rules.", "# Auth Design\n\nBearer tokens.")

	uri := domain.NewContainerAddress(note.UUID()).String()
	node, err := src.Resolve(mustAddress(t, uri))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if node.URI != uri {
		t.Errorf("uri = %q, want %q", node.URI, uri)
	}
	if node.ID != note.UUID() {
		t.Errorf("uuid = %q, want %q", node.ID, note.UUID())
	}
	if node.Kind != "note" {
		t.Errorf("kind = %q, want note", node.Kind)
	}
	if node.Title != "Auth Design" {
		t.Errorf("title = %q, want Auth Design", node.Title)
	}
	if node.Summary != "Token exchange and refresh rules." {
		t.Errorf("summary = %q", node.Summary)
	}
	if !strings.Contains(node.Body, "Bearer tokens.") {
		t.Errorf("body not resolved: %q", node.Body)
	}
	if want := note.Storable().Root(); node.Root != want || want == "" {
		t.Errorf("root = %q, want the note's own %q", node.Root, want)
	}
}

// THE point of a pin: it answers with the snapshot it names, not with whatever
// the document says today.
func TestNotesSource_PinnedAddressResolvesTheSnapshotNotLiveContent(t *testing.T) {
	src, ds := newTestNotesSource(t, newTestRegistry())
	note := seedFiledNote(t, ds, "Auth Design", "design", []string{"auth"},
		"Token exchange and refresh rules.", "Bearer tokens only.")
	pinned := latestVersion(t, note)
	revised := reviseNote(t, ds, note, "Bearer tokens and mTLS.")
	if latestVersion(t, revised) == pinned {
		t.Fatalf("precondition: the revision did not write a new version (still %d)", pinned)
	}

	node, err := src.Resolve(mustAddress(t, pinnedURI(note.UUID(), pinned)))
	if err != nil {
		t.Fatalf("Resolve pinned: %v", err)
	}
	if node.Body != "Bearer tokens only." {
		t.Errorf("body = %q, want the version-%d snapshot", node.Body, pinned)
	}
	if node.ID != note.UUID() || node.Kind != "note" {
		t.Errorf("node = %+v, want the container's own identity", node)
	}
	// The descriptor is not uniformly historical: the body is the snapshot, the
	// title and summary are current.
	if node.Title != "Auth Design" || node.Summary != "Token exchange and refresh rules." {
		t.Errorf("node = %+v, want current meta beside the frozen body", node)
	}

	// The unpinned address is unaffected by any of it.
	live, err := src.Resolve(mustAddress(t, domain.NewContainerAddress(note.UUID()).String()))
	if err != nil {
		t.Fatalf("Resolve live: %v", err)
	}
	if live.Body != "Bearer tokens and mTLS." {
		t.Errorf("live body = %q, want the revision", live.Body)
	}
}

// A version nobody wrote dangles exactly like a document nobody kept: dangling
// is a normal state, and a pin outliving its snapshot is the ordinary way a
// reference goes stale.
func TestNotesSource_PinToAVersionThatWasNeverWrittenDangles(t *testing.T) {
	src, ds := newTestNotesSource(t, newTestRegistry())
	note := seedFiledNote(t, ds, "Auth Design", "design", nil, "", "Bearer tokens only.")

	beyond := latestVersion(t, note) + 99
	if _, err := src.Resolve(mustAddress(t, pinnedURI(note.UUID(), beyond))); !errors.Is(err, domain.ErrNodeNotFound) {
		t.Fatalf("err = %v, want ErrNodeNotFound", err)
	}
}

// A deleted target is dangling — a typed error the caller can render as a stale
// chip, never a panic.
func TestNotesSource_DeletedAddressDangles(t *testing.T) {
	src, ds := newTestNotesSource(t, newTestRegistry())
	note := seedFiledNote(t, ds, "Doomed", "", nil, "", "gone soon")
	uri := domain.NewContainerAddress(note.UUID()).String()

	if err := ds.Delete(note.UUID()); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	if _, err := src.Resolve(mustAddress(t, uri)); !errors.Is(err, domain.ErrNodeNotFound) {
		t.Fatalf("err = %v, want ErrNodeNotFound", err)
	}
}

// Only a uuid that names no document dangles — nothing at all, or a container of
// another kind; a document that fails to load for any other reason is that
// failure, never a dangling address.
func TestNotesSource_OnlyAUuidNamingNoDocumentDangles(t *testing.T) {
	reg := newTestRegistry()
	chats, _, ds, st := newTestChats(t, reg)
	src := NewNotesSource(ds, reg)
	chat, err := chats.New(domain.ChatKind)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PrepareCategory(domain.DigitalInk); err != nil {
		t.Fatal(err)
	}
	stray, err := st.CreateMetaText(domain.DigitalInk, "", []byte("---\ndisplay_name: Stray\n---\nbody\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		uuid     string
		dangling bool
	}{
		{"nothing", testMissingUUID, true},
		{"a chat", chat.UUID(), true},
		{"a document outside the Library and the WorkingCopy", stray.Meta()["uuid"], false},
	} {
		_, err := src.Resolve(domain.NewContainerAddress(tc.uuid))
		if err == nil || errors.Is(err, domain.ErrNodeNotFound) != tc.dangling {
			t.Errorf("%s: err = %v, want dangling %v", tc.name, err, tc.dangling)
		}
	}
}

// The source offers filed notes and buffers, a buffer only to a search that does
// not ask for durable things, and every offer resolves to the kind it was
// offered as.
func TestNotesSource_OffersWhatItResolves(t *testing.T) {
	src, ds := newTestNotesSource(t, newTestRegistry())
	note := seedFiledNote(t, ds, "Auth Design", "design", []string{"security"},
		"Token exchange rules.", "# Auth Design")
	buf, err := ds.New(domain.KindBuffer)
	if err != nil {
		t.Fatalf("New buffer: %v", err)
	}
	if _, err = ds.Rename(buf.UUID(), "Scratch Auth Notes"); err != nil {
		t.Fatalf("Rename: %v", err)
	}

	names := domain.SearchFields{domain.SearchName}
	for _, tc := range []struct {
		name     string
		criteria domain.SearchCriteria
		want     []string
	}{
		{"everything", domain.SearchCriteria{Terms: "auth", Fields: names}, []string{note.UUID(), buf.UUID()}},
		{"durable only", domain.SearchCriteria{Terms: "auth", Fields: names, DurableOnly: true}, []string{note.UUID()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, c := range src.Search(tc.criteria) {
				got = append(got, c.Container())
				node, err := src.Resolve(mustAddress(t, c.URI))
				if err != nil {
					t.Fatalf("Resolve(%s): %v", c.URI, err)
				}
				if node.Kind != c.Kind || node.Title != c.Title {
					t.Errorf("offered %+v, resolved %+v", c, node)
				}
			}
			if strings.Join(got, " ") != strings.Join(tc.want, " ") {
				t.Errorf("Search = %v, want %v", got, tc.want)
			}
		})
	}
}

// A note is found by the text its blocks bear, a reference chip's summary
// among them, and never by the YAML its file stores them in; the hit names the
// block that holds the terms when the file holds that block's id.
func TestNotesSource_SearchesWhatTheBlocksSay(t *testing.T) {
	reg := newTestRegistry(processors.NewReferenceProcessor(block.BlockServices{}, block.NewRegistry()))
	src, ds := newTestNotesSource(t, reg)
	prose := domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": "Notes on the trip."})
	ref := domain.NewSieveBlock(block.KindReference, "", map[string]interface{}{
		"uri":   domain.NewLeafAddress(testContainerUUID, "plan.pdf").String(),
		"cache": map[string]interface{}{"summary": "Itinerary for the alpine crossing."},
	})
	body, err := block.NewDocumentCodec(reg).Serialize([]domain.SieveBlock{prose, ref})
	if err != nil {
		t.Fatalf("Serialize: %v", err)
	}
	note := seedFiledNote(t, ds, "Trip", "", nil, "", body+"\n\nJust some plain prose about zebras.\n")

	content := domain.SearchFields{domain.SearchContent}
	for _, tc := range []struct {
		terms, wantAt, wantDetail string
		hit                       bool
	}{
		{"alpine", domain.NewLeafAddress(note.UUID(), ref.ID).String(), "Itinerary for the alpine crossing.", true},
		{"trip", domain.NewLeafAddress(note.UUID(), prose.ID).String(), "Notes on the trip.", true},
		{"zebras", "", "plain prose about zebras", true},
		{"cache", "", "", false},
		{"uri", "", "", false},
	} {
		t.Run(tc.terms, func(t *testing.T) {
			hits := src.Search(domain.SearchCriteria{Terms: tc.terms, Fields: content})
			if !tc.hit {
				if len(hits) != 0 {
					t.Errorf("Search(%q) = %+v, want no hit", tc.terms, hits)
				}
				return
			}
			if len(hits) != 1 || hits[0].Container() != note.UUID() || hits[0].At != tc.wantAt || !strings.Contains(hits[0].Detail, tc.wantDetail) {
				t.Errorf("Search(%q) = %+v, want the note at %s", tc.terms, hits, tc.wantAt)
			}
		})
	}
}

// A leaf inside a container this source does not hold is dangling, which the
// Router reads as "ask the next source" rather than as a failure.
func TestNotesSource_LeafOfAnUnheldContainerDangles(t *testing.T) {
	src, _ := newTestNotesSource(t, newTestRegistry())
	if _, err := src.Resolve(mustAddress(t, leafURI(testContainerUUID, testBlockUUID))); !errors.Is(err, domain.ErrNodeNotFound) {
		t.Fatalf("err = %v, want ErrNodeNotFound", err)
	}
}
