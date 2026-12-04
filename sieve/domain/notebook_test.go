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

// storedNotebook is a notebook holding pages over a storable whose .meta is
// meta, in a temporary store.
func storedNotebook(t *testing.T, meta map[string]string, pages ...SieveBlock) *Notebook {
	t.Helper()
	st, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PrepareCategory(DigitalInk); err != nil {
		t.Fatal(err)
	}
	stored := map[string]string{"uuid": notebookTestUUID, store.MetaKeyKind: string(NotebookKind)}
	for k, v := range meta {
		stored[k] = v
	}
	ms, err := st.CreateTyped(DigitalInk, notebookTestUUID, store.TypeNotebook, stored, []byte("kind: digital-note\n"))
	if err != nil {
		t.Fatal(err)
	}
	return NewNotebook(ms, ms.Meta(), pages)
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

// A notebook's facts are written as .meta values, every key for every notebook
// but its source asset, written only when it has one; a diary's say its tablet
// names it; and each reads back from its .meta as it was written.
func TestNotebookFacts_MetaReadsBack(t *testing.T) {
	ruled := &NotebookTemplate{ID: "ruled", Params: map[string]float64{"margin": 0.12, "spacing": 0.05}}
	device := NotebookDevice{ID: "device-id", Name: "Note Air 2", Model: "ONYX NoteAir2"}
	facts := func(title string, synced uint32, props map[string][]string) NotebookFacts {
		return NotebookFacts{Title: title, Created: "2023-11-14T22:13:20Z", PageAspect: 0.75, Template: ruled, Properties: props, Device: device,
			Companion: "companion-identity", SourceID: "019a0000-0000-7000-8000-0000000000a0", SyncedSeq: synced}
	}
	common := func(meta map[string]string) map[string]string {
		for k, v := range map[string]string{"note_created": "2023-11-14T22:13:20Z", "note_page_aspect": "0.75",
			"note_template": `{"id":"ruled","params":{"margin":0.12,"spacing":0.05}}`, "note_device": "Note Air 2", "note_device_id": "device-id",
			"note_device_model": "ONYX NoteAir2", "note_source": "strokes", "note_source_id": "019a0000-0000-7000-8000-0000000000a0",
			"note_companion": "companion-identity"} {
			meta[k] = v
		}
		return meta
	}
	diary := facts("November", 7, map[string][]string{"period": {"2026-11"}, "type": {"diary"}})
	diary.Source = "sieve://" + notebookTestUUID + "/strokes.jsonl"
	for _, tc := range []struct {
		name  string
		facts NotebookFacts
		want  map[string]string
	}{
		{"the diary golden", diary,
			common(map[string]string{"note_title": "November", "note_synced_seq": "7", "note_type": "diary", "note_period": "2026-11",
				"note_properties": `{"period":["2026-11"],"type":["diary"]}`, "note_named_by": "tablet",
				"note_source_asset": "sieve://" + notebookTestUUID + "/strokes.jsonl"})},
		{"a period that is not a month", facts("Q4", 2, map[string][]string{"period": {"2026-Q4"}}),
			common(map[string]string{"note_title": "Q4", "note_synced_seq": "2", "note_type": "", "note_period": "", "note_properties": `{"period":["2026-Q4"]}`})},
		{"no header, template or properties", NotebookFacts{},
			map[string]string{"note_title": "", "note_created": "", "note_page_aspect": "0", "note_template": "null", "note_device": "", "note_device_id": "",
				"note_device_model": "", "note_source": "strokes", "note_source_id": "", "note_companion": "", "note_synced_seq": "0", "note_type": "",
				"note_period": "", "note_properties": "{}"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := tc.facts.Meta()
			if !reflect.DeepEqual(meta, tc.want) {
				t.Errorf("meta %v\nwant %v", meta, tc.want)
			}
			m := NotebookMeta(meta)
			props := tc.facts.Properties
			if props == nil {
				props = map[string][]string{}
			}
			if m.Title() != tc.facts.Title || m.CreatedText() != tc.facts.Created || m.PageAspect() != tc.facts.PageAspect ||
				!reflect.DeepEqual(m.Template(), tc.facts.Template) || !reflect.DeepEqual(m.Properties(), props) || m.Device() != tc.facts.Device ||
				m.Companion() != tc.facts.Companion || m.SourceID() != tc.facts.SourceID || m.SyncedSeq() != tc.facts.SyncedSeq ||
				m.SourceAsset() != tc.facts.Source || m.Type() != meta["note_type"] || m.Period() != meta["note_period"] {
				t.Errorf("read back %v", m)
			}
		})
	}
}

// A page is called by its place among the notebook's pages, then what its tablet
// named it when it did, and its origin says it is that page of the notebook
// called what the notebook is called; what is not one of its pages has neither.
func TestNotebook_PageNameAndOrigin(t *testing.T) {
	nb := storedNotebook(t, map[string]string{"note_title": "Audit log"},
		notebookPage(notebookTestPage1, nil),
		notebookPage(notebookTestPage2, map[string]interface{}{"name": " 2026-11-20 "}))
	for _, tc := range []struct {
		id, name, origin string
		held             bool
	}{
		{notebookTestPage1, "Page 1", `Handwritten page 1 of the notebook "Audit log".`, true},
		{notebookTestPage2, "Page 2 - 2026-11-20", `Handwritten page 2 of the notebook "Audit log".`, true},
		{"list.txt", "", "", false},
	} {
		if name, held := nb.PageName(tc.id); name != tc.name || held != tc.held {
			t.Errorf("PageName(%s) = %q, %t; want %q, %t", tc.id, name, held, tc.name, tc.held)
		}
		if origin, held := nb.PageOrigin(tc.id); origin != tc.origin || held != tc.held {
			t.Errorf("PageOrigin(%s) = %q, %t; want %q, %t", tc.id, origin, held, tc.origin, tc.held)
		}
	}
}

// A notebook's page counts are read off every page entry it holds, those that
// are not its pages included.
func TestNotebook_PageCounts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		pages []SieveBlock
		want  map[string]string
	}{
		{"no pages", nil, map[string]string{"note_pages": "0", "note_whiteboard": "false"}},
		{"a whiteboard", []SieveBlock{notebookPage(notebookTestPage1, map[string]interface{}{"bounds": PageBoundsUnbounded})},
			map[string]string{"note_pages": "1", "note_whiteboard": "true"}},
		{"an entry that is no page", []SieveBlock{notebookPage("not-a-uuid", nil), notebookPage(notebookTestPage1, map[string]interface{}{"bounds": "fixed"})},
			map[string]string{"note_pages": "2", "note_whiteboard": "false"}},
	} {
		if got := NewNotebook(nil, nil, tc.pages).PageCounts(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A notebook holds every page entry as given and answers as its pages only those
// with a valid id not held before; a page is edited in place, keeping its id, and
// a rebuild replaces the entries; a fact set is read back at once and recorded
// for the next write, and reaches neither a copy of its .meta handed out before
// nor its storable.
func TestNotebook_PagesAndFacts(t *testing.T) {
	entries := []SieveBlock{
		notebookPage("not-a-uuid", nil),
		notebookPage(notebookNilPage, nil),
		notebookPage(notebookTestPage1, map[string]interface{}{"bounds": "fixed"}),
		notebookPage(notebookTestPage1, map[string]interface{}{"bounds": "fixed"}),
		notebookPage(notebookTestPage2, map[string]interface{}{"bounds": "fixed"}),
	}
	nb := storedNotebook(t, map[string]string{"note_title": "Ideas"}, entries...)
	var ids []string
	for _, page := range nb.Pages() {
		ids = append(ids, page.ID)
	}
	if fmt.Sprint(ids) != fmt.Sprint([]string{notebookTestPage1, notebookTestPage2}) || len(nb.Blocks()) != 2 || len(nb.Entries()) != 5 {
		t.Errorf("pages %v, %d blocks, %d entries", ids, len(nb.Blocks()), len(nb.Entries()))
	}
	if nb.UUID() != notebookTestUUID || nb.Kind() != NotebookKind || nb.Title() != "Ideas" || nb.Name() != "Ideas" || len(nb.FactsSet()) != 0 {
		t.Errorf("uuid %s, kind %s, called %q, set %v", nb.UUID(), nb.Kind(), nb.Name(), nb.FactsSet())
	}
	read := nb.NotebookMeta()
	nb.Meta().All()["note_title"] = "changed"
	if nb.Title() != "Ideas" {
		t.Error("a change to a copy of the .meta reached the notebook")
	}

	if !nb.EditPage(notebookTestPage2, func(page *SieveBlock) {
		page.Attrs["status"] = "COMPLETE"
		page.Reidentify("moved")
	}) {
		t.Fatal("EditPage did not find page 2")
	}
	if page, ok := nb.Page(notebookTestPage2); !ok || page.Attrs["status"] != "COMPLETE" || page.StringAttr("id") != notebookTestPage2 {
		t.Errorf("page 2 after an edit: %v, %v", page.Attrs, ok)
	}
	if nb.EditPage("not-a-uuid", func(*SieveBlock) {}) || nb.EditPage(notebookTestPage1+"x", func(*SieveBlock) {}) {
		t.Error("EditPage edited a page the notebook does not hold")
	}
	if _, ok := nb.Page("not-a-uuid"); ok {
		t.Error("an entry with a bad id was answered as a page")
	}

	nb.Rebuild([]SieveBlock{notebookPage(notebookTestPage2, nil)})
	nb.SetFacts(map[string]string{"note_title": "Board"})
	nb.SetSyncedSeq(4)
	if pages := nb.Pages(); len(pages) != 1 || pages[0].ID != notebookTestPage2 || nb.Title() != "Board" || nb.NotebookMeta().SyncedSeq() != 4 {
		t.Errorf("rebuilt: pages %v, meta %v", pages, nb.NotebookMeta())
	}
	if set := nb.FactsSet(); !reflect.DeepEqual(set, map[string]string{"note_title": "Board", "note_synced_seq": "4"}) {
		t.Errorf("facts set %v", set)
	}
	if read.Title() != "Ideas" || nb.Storable().Meta()["note_title"] != "Ideas" {
		t.Error("a fact set reached a copy handed out before, or the storable")
	}
}

// A notebook's name is the one Sieve gave it over its tablet's title, a title
// set since it was read included, and its summary is its description's.
func TestNotebook_NameAndSummaryFromItsMeta(t *testing.T) {
	for _, tc := range []struct {
		name  string
		meta  map[string]string
		title string
		want  string
	}{
		{"titled by its tablet", nil, "Ideas", "Ideas"},
		{"untitled", nil, "", UntitledNotebook},
		{"named", map[string]string{"display_name": "Kitchen"}, "Ideas", "Kitchen"},
		{"its tablet's title as set over the one read", map[string]string{"note_title": "Old"}, "New", "New"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := map[string]string{"summary": "About kitchens."}
			for k, v := range tc.meta {
				meta[k] = v
			}
			nb := storedNotebook(t, meta)
			nb.SetFacts(map[string]string{"note_title": tc.title})
			if nb.Name() != tc.want || nb.Summary() != "About kitchens." {
				t.Errorf("called %q about %q", nb.Name(), nb.Summary())
			}
		})
	}
}

// A notebook holds the asset its .meta's note_source_asset addresses when that
// is one of its own, in either spelling, and none otherwise.
func TestNotebook_HeldAssets(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source string
		want   []string
	}{
		{"an absolute address of its own", "sieve://" + notebookTestUUID + "/strokes.jsonl", []string{"strokes.jsonl"}},
		{"a relative address", "/strokes.jsonl", []string{"strokes.jsonl"}},
		{"another container's asset", "sieve://019a0000-0000-7000-8000-0000000000f1/strokes.jsonl", nil},
		{"no source", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := map[string]string{"note_title": "Ideas"}
			if tc.source != "" {
				meta["note_source_asset"] = tc.source
			}
			if got := storedNotebook(t, meta).HeldAssets(); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("HeldAssets = %v, want %v", got, tc.want)
			}
		})
	}
}
