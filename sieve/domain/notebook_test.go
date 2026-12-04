package domain

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"sieve/store"
	"sieve/store/filestore"
)

const (
	notebookTestUUID  = "019a0000-0000-7000-8000-0000000000f0"
	notebookTestPage1 = "019a0000-0000-7000-8000-000000000011"
	notebookTestPage2 = "019a0000-0000-7000-8000-000000000012"
)

// storedNotebook is a notebook holding facts and pages over a storable whose
// .meta is meta, in a temporary store.
func storedNotebook(t *testing.T, meta map[string]string, facts map[string]interface{}, pages ...SieveBlock) *Notebook {
	t.Helper()
	st, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PrepareCategory(DigitalInk); err != nil {
		t.Fatal(err)
	}
	stored := map[string]string{"uuid": notebookTestUUID, store.MetaKeyKind: NotebookKind}
	for k, v := range meta {
		stored[k] = v
	}
	ms, err := st.CreateTyped(DigitalInk, notebookTestUUID, store.TypeBlock, stored, []byte("kind: digital-note\n"))
	if err != nil {
		t.Fatal(err)
	}
	return NewNotebook(ms, facts, pages)
}

// notebookPage is a page entry of id holding attrs beside its id.
func notebookPage(id string, attrs map[string]interface{}) SieveBlock {
	entry := map[string]interface{}{"id": id}
	for k, v := range attrs {
		entry[k] = v
	}
	return SieveBlock{ID: id, Kind: PageKind, Attrs: entry}
}

// A notebook is called by the name Sieve gave it, otherwise by its tablet's
// title, otherwise UntitledNotebook; a description reads back from .meta as it
// was written, its title the name Sieve gave, and is unsent until the seq it is
// of has been sent.
func TestNotebookMeta_NamingAndDescription(t *testing.T) {
	described := func(meta map[string]string) map[string]string {
		out := map[string]string{}
		NoteMetadata{Title: "Kitchen extension", Summary: " Tiles and grout. ", Keywords: []string{"tiles"}, Categories: []string{"home"}}.
			WriteTo(NewDocumentMeta(out, func(map[string]string) {}), meta[MetaKeyNamedBy] != "", 7)
		for k, v := range meta {
			out[k] = v
		}
		return out
	}
	for _, tc := range []struct {
		name       string
		meta       map[string]string
		wantName   string
		wantCalled string
		wantBy     NamedBy
		// wantTitle, wantSeq and wantOK are what Description answers.
		wantTitle string
		wantSeq   uint32
		wantOK    bool
		unsent    bool
		summary   string
	}{
		{"no .meta", nil, "", UntitledNotebook, NamedByNamer, "", 0, false, false, ""},
		{"a blank tablet title", map[string]string{"note_title": "  "}, "  ", UntitledNotebook, NamedByNamer, "", 0, false, false, ""},
		{"never named", map[string]string{"display_name": "null", "note_title": "Ideas"}, "Ideas", "Ideas", NamedByNamer, "", 0, false, false, ""},
		{"named by the namer and never sent", described(map[string]string{"note_title": "Ideas"}),
			"Kitchen extension", "Kitchen extension", NamedByNamer, "Kitchen extension", 7, true, true, "Tiles and grout."},
		{"sent as described", described(map[string]string{"note_title": "Ideas", MetaKeySentSeq: "7"}),
			"Kitchen extension", "Kitchen extension", NamedByNamer, "Kitchen extension", 7, true, false, "Tiles and grout."},
		{"described past what was sent", described(map[string]string{"note_title": "Ideas", MetaKeySentSeq: "5"}),
			"Kitchen extension", "Kitchen extension", NamedByNamer, "Kitchen extension", 7, true, true, "Tiles and grout."},
		{"named by hand and undescribed", map[string]string{"display_name": "Mine", MetaKeyNamedBy: "hand", "note_title": "Ideas"},
			"Mine", "Mine", NamedByHand, "Mine", 0, true, true, ""},
		{"named by its tablet", map[string]string{"display_name": "Kitchen extension", MetaKeyNamedBy: "tablet", "note_title": "November"},
			"November", "November", NamedByTablet, "", 0, false, false, ""},
		{"named by its tablet and described", described(map[string]string{MetaKeyNamedBy: "tablet", "note_title": "November"}),
			"November", "November", NamedByTablet, "", 7, true, true, "Tiles and grout."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NotebookMeta(tc.meta)
			if m.Name() != tc.wantName || m.Called() != tc.wantCalled || m.NamedBy() != tc.wantBy {
				t.Errorf("Name %q, Called %q, NamedBy %q", m.Name(), m.Called(), m.NamedBy())
			}
			d, seq, ok := m.Description()
			if d.Title != tc.wantTitle || seq != tc.wantSeq || ok != tc.wantOK || m.DescribedSeq() != tc.wantSeq {
				t.Errorf("Description = %+v at %d, %t", d, seq, ok)
			}
			if m.Unsent() != tc.unsent || m.Summary() != tc.summary {
				t.Errorf("unsent %t, summary %q", m.Unsent(), m.Summary())
			}
			if tc.wantSeq > 0 && fmt.Sprint(m.Tags()) != "[tiles home]" {
				t.Errorf("tags %v", m.Tags())
			}
		})
	}
	for _, tc := range []struct {
		by              NamedBy
		kept, renamable bool
	}{
		{NamedByNamer, false, true},
		{NamedByHand, true, true},
		{NamedByTablet, true, false},
	} {
		if tc.by.Kept() != tc.kept || tc.by.Renamable() != tc.renamable {
			t.Errorf("%q: kept %t, renamable %t", tc.by, tc.by.Kept(), tc.by.Renamable())
		}
	}
}

// A face saved before note_whiteboard was written is lifted from the notebook;
// one that has it, and one whose notebook will not load, is as found.
func TestNotebookMeta_Lifted(t *testing.T) {
	board := NewNotebook(nil, nil, []SieveBlock{notebookPage(notebookTestPage1, map[string]interface{}{"bounds": PageBoundsUnbounded})})
	for _, tc := range []struct {
		name string
		meta NotebookMeta
		load func() (*Notebook, error)
		want string
	}{
		{"an old face", NotebookMeta{"note_title": "Board"}, func() (*Notebook, error) { return board, nil }, "true"},
		{"a face that has it", NotebookMeta{"note_whiteboard": "false"}, func() (*Notebook, error) { return board, nil }, "false"},
		{"a notebook that will not load", NotebookMeta{}, func() (*Notebook, error) { return nil, errors.New("broken") }, ""},
	} {
		if got := tc.meta.Lifted(tc.load); got["note_whiteboard"] != tc.want {
			t.Errorf("%s: lifted %v", tc.name, got)
		}
	}
}

// A face read under another tablet title is called by that title unless Sieve
// gave the notebook a name; its created time and synced seq read as its face
// writes them, zero when it writes nothing readable.
func TestNotebookMeta_TitledCreatedAndSynced(t *testing.T) {
	for _, tc := range []struct {
		name        string
		meta        NotebookMeta
		wantName    string
		wantCreated time.Time
		wantSynced  uint32
	}{
		{"no .meta", nil, "Board", time.Time{}, 0},
		{"never named", NotebookMeta{"note_title": "Ideas", "note_created": "2023-11-14T22:13:20Z", "note_synced_seq": "4"},
			"Board", time.Date(2023, 11, 14, 22, 13, 20, 0, time.UTC), 4},
		{"named", NotebookMeta{"display_name": "Mine", "note_title": "Ideas", "note_created": "", "note_synced_seq": "x"}, "Mine", time.Time{}, 0},
	} {
		titled := tc.meta.Titled("Board")
		if titled.Name() != tc.wantName || titled.Created() != tc.wantCreated || titled.SyncedSeq() != tc.wantSynced {
			t.Errorf("%s: named %q, created %v, synced %d", tc.name, titled.Name(), titled.Created(), titled.SyncedSeq())
		}
		if tc.meta["note_title"] == "Board" {
			t.Errorf("%s: Titled wrote into the face it was given", tc.name)
		}
	}
}

// A notebook's face is every note_ key for every notebook, read from its facts
// and its page entries; a diary's says its tablet names it.
func TestNotebook_Face(t *testing.T) {
	facts := func(title string, synced int, props map[string]interface{}) map[string]interface{} {
		note := map[string]interface{}{"created": "2023-11-14T22:13:20Z", "pageAspect": 0.75}
		if props != nil {
			note["properties"] = props
		}
		return map[string]interface{}{
			"title": title, "note": note, "note_companion": "companion-identity", "note_source_id": "019a0000-0000-7000-8000-0000000000a0",
			"note_synced_seq": synced, "note_device": map[string]interface{}{"id": "device-id", "model": "ONYX NoteAir2", "name": "Note Air 2"},
		}
	}
	common := func(face map[string]string) map[string]string {
		for k, v := range map[string]string{"note_created": "2023-11-14T22:13:20Z", "note_device": "Note Air 2", "note_device_id": "device-id",
			"note_source": "strokes", "note_source_id": "019a0000-0000-7000-8000-0000000000a0", "note_companion": "companion-identity"} {
			face[k] = v
		}
		return face
	}
	for _, tc := range []struct {
		name  string
		facts map[string]interface{}
		pages []SieveBlock
		want  map[string]string
	}{
		{"the diary golden", facts("November", 7, map[string]interface{}{"period": []interface{}{"2026-11"}, "type": []interface{}{"diary"}}),
			[]SieveBlock{
				notebookPage(notebookTestPage1, map[string]interface{}{"bounds": "fixed", "name": "2026-11-20"}),
				notebookPage(notebookTestPage2, map[string]interface{}{"bounds": "fixed", "name": "2026-11-21"}),
			},
			common(map[string]string{"note_title": "November", "note_pages": "2", "note_synced_seq": "7", "note_whiteboard": "false",
				"note_type": "diary", "note_period": "2026-11", "note_properties": `{"period":["2026-11"],"type":["diary"]}`, "note_named_by": "tablet"})},
		{"the whiteboard golden", facts("Board", 3, nil),
			[]SieveBlock{notebookPage(notebookTestPage1, map[string]interface{}{"bounds": PageBoundsUnbounded})},
			common(map[string]string{"note_title": "Board", "note_pages": "1", "note_synced_seq": "3", "note_whiteboard": "true",
				"note_type": "", "note_period": "", "note_properties": "{}"})},
		{"a period that is not a month, and an entry that is no page", facts("Q4", 2, map[string]interface{}{"period": []interface{}{"2026-Q4"}}),
			[]SieveBlock{notebookPage("not-a-uuid", nil)},
			common(map[string]string{"note_title": "Q4", "note_pages": "1", "note_synced_seq": "2", "note_whiteboard": "false",
				"note_type": "", "note_period": "", "note_properties": `{"period":["2026-Q4"]}`})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NewNotebook(nil, tc.facts, tc.pages).Face(); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("face %v\nwant %v", got, tc.want)
			}
		})
	}
}

// A notebook holds every page entry as given and answers as its pages only those
// with a valid id not held before; a page is edited in place, keeping its id, and
// a rebuild replaces facts and entries together; its facts' id is its uuid.
func TestNotebook_PagesAndFacts(t *testing.T) {
	entries := []SieveBlock{
		notebookPage("not-a-uuid", nil),
		notebookPage(notebookNilPage, nil),
		notebookPage(notebookTestPage1, map[string]interface{}{"bounds": "fixed"}),
		notebookPage(notebookTestPage1, map[string]interface{}{"bounds": "fixed"}),
		notebookPage(notebookTestPage2, map[string]interface{}{"bounds": "fixed"}),
	}
	nb := storedNotebook(t, nil, map[string]interface{}{"title": "Ideas", "id": "another"}, entries...)
	var ids []string
	for _, page := range nb.Pages() {
		ids = append(ids, page.ID)
	}
	if fmt.Sprint(ids) != fmt.Sprint([]string{notebookTestPage1, notebookTestPage2}) || len(nb.Blocks()) != 2 || len(nb.Entries()) != 5 {
		t.Errorf("pages %v, %d blocks, %d entries", ids, len(nb.Blocks()), len(nb.Entries()))
	}
	if nb.UUID() != notebookTestUUID || nb.Kind() != NotebookKind || nb.Facts()["id"] != notebookTestUUID || nb.Title() != "Ideas" || nb.Name() != "Ideas" {
		t.Errorf("uuid %s, kind %s, facts %v, called %q", nb.UUID(), nb.Kind(), nb.Facts(), nb.Name())
	}
	nb.Facts()["title"] = "changed"
	if nb.Title() != "Ideas" {
		t.Error("a change to the facts' copy reached the notebook")
	}

	if !nb.EditPage(notebookTestPage2, func(page *SieveBlock) {
		page.Attrs["transcript_status"] = "ready"
		page.Reidentify("moved")
	}) {
		t.Fatal("EditPage did not find page 2")
	}
	if page, ok := nb.Page(notebookTestPage2); !ok || page.Attrs["transcript_status"] != "ready" || page.StringAttr("id") != notebookTestPage2 {
		t.Errorf("page 2 after an edit: %v, %v", page.Attrs, ok)
	}
	if nb.EditPage("not-a-uuid", func(*SieveBlock) {}) || nb.EditPage(notebookTestPage1+"x", func(*SieveBlock) {}) {
		t.Error("EditPage edited a page the notebook does not hold")
	}
	if _, ok := nb.Page("not-a-uuid"); ok {
		t.Error("an entry with a bad id was answered as a page")
	}

	nb.Rebuild(map[string]interface{}{"title": "Board"}, []SieveBlock{notebookPage(notebookTestPage2, nil)})
	if pages := nb.Pages(); len(pages) != 1 || pages[0].ID != notebookTestPage2 || nb.Title() != "Board" || nb.Facts()["id"] != notebookTestUUID {
		t.Errorf("rebuilt: pages %v, facts %v", pages, nb.Facts())
	}
}

// A notebook's name is the one Sieve gave it over its tablet's title as its
// facts hold it, its plain name the same without the untitled fallback, and its
// summary is its description's.
func TestNotebook_NameAndSummaryFromItsMeta(t *testing.T) {
	for _, tc := range []struct {
		name      string
		meta      map[string]string
		title     string
		want      string
		wantPlain string
	}{
		{"titled by its tablet", nil, "Ideas", "Ideas", "Ideas"},
		{"untitled", nil, "", UntitledNotebook, ""},
		{"named", map[string]string{"display_name": "Kitchen"}, "Ideas", "Kitchen", "Kitchen"},
		{"its tablet's title as the facts hold it over a stale face", map[string]string{"note_title": "Old"}, "New", "New", "New"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := map[string]string{"summary": "About kitchens."}
			for k, v := range tc.meta {
				meta[k] = v
			}
			nb := storedNotebook(t, meta, map[string]interface{}{"title": tc.title})
			if nb.Name() != tc.want || nb.PlainName() != tc.wantPlain || nb.Summary() != "About kitchens." {
				t.Errorf("called %q (plainly %q) about %q", nb.Name(), nb.PlainName(), nb.Summary())
			}
		})
	}
}

// A notebook holds the asset its source fact addresses when that is one of its
// own, in either spelling, and none otherwise.
func TestNotebook_HeldAssets(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source interface{}
		want   []string
	}{
		{"an absolute address of its own", "sieve://" + notebookTestUUID + "/strokes.jsonl", []string{"strokes.jsonl"}},
		{"a relative address", "/strokes.jsonl", []string{"strokes.jsonl"}},
		{"another container's asset", "sieve://019a0000-0000-7000-8000-0000000000f1/strokes.jsonl", nil},
		{"no source", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			facts := map[string]interface{}{"title": "Ideas"}
			if tc.source != nil {
				facts["source"] = tc.source
			}
			if got := storedNotebook(t, nil, facts).HeldAssets(); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("HeldAssets = %v, want %v", got, tc.want)
			}
		})
	}
}
