package domain

import (
	"errors"
	"fmt"
	"maps"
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
	// marked is the note_properties of a notebook whose tablet says a person typed its title.
	const marked = `{"named-by":["user"]}`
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
		{"a blank tablet title marked as a person's", map[string]string{"note_title": "  ", "note_properties": marked}, "  ", UntitledNotebook, NamedByNamer, "", 0, false, false, ""},
		{"a tablet title with no mark and no name", map[string]string{"display_name": "null", "note_title": "Ideas"}, "Ideas", "Ideas", NamedByNamer, "", 0, false, false, ""},
		{"a tablet title marked as a person's and no name", map[string]string{"display_name": "null", "note_title": "Ideas", "note_properties": marked}, "Ideas", "Ideas", NamedByTablet, "", 0, false, false, ""},
		{"named by the namer and never sent", described(nil),
			"Kitchen extension", "Kitchen extension", NamedByNamer, "Kitchen extension", 7, true, true, "Tiles and grout."},
		{"sent as described", described(map[string]string{MetaKeySentSeq: "7"}),
			"Kitchen extension", "Kitchen extension", NamedByNamer, "Kitchen extension", 7, true, false, "Tiles and grout."},
		{"described past what was sent", described(map[string]string{MetaKeySentSeq: "5"}),
			"Kitchen extension", "Kitchen extension", NamedByNamer, "Kitchen extension", 7, true, true, "Tiles and grout."},
		{"named by hand and undescribed", map[string]string{"display_name": "Mine", MetaKeyNamedBy: "hand"},
			"Mine", "Mine", NamedByHand, "Mine", 0, true, true, ""},
		{"named by hand over a tablet title", map[string]string{"display_name": "Mine", MetaKeyNamedBy: "hand", "note_title": "Ideas"},
			"Mine", "Mine", NamedByHand, "Mine", 0, true, true, ""},
		{"a tablet title with no mark under a name the namer gave", described(map[string]string{"note_title": "November"}),
			"Kitchen extension", "Kitchen extension", NamedByNamer, "Kitchen extension", 7, true, true, "Tiles and grout."},
		{"a tablet title marked by something else", described(map[string]string{"note_title": "November", "note_properties": `{"named-by":["typed"]}`}),
			"Kitchen extension", "Kitchen extension", NamedByNamer, "Kitchen extension", 7, true, true, "Tiles and grout."},
		{"a tablet title marked among other values", described(map[string]string{"note_title": "November", "note_properties": `{"named-by":["user","typed"]}`}),
			"Kitchen extension", "Kitchen extension", NamedByNamer, "Kitchen extension", 7, true, true, "Tiles and grout."},
		{"a tablet title marked as a person's over a name the namer gave", described(map[string]string{"note_title": "November", "note_properties": marked}),
			"November", "November", NamedByTablet, "", 7, true, true, "Tiles and grout."},
		{"a tablet title and a name by hand, described", described(map[string]string{MetaKeyNamedBy: "hand", "display_name": "Mine", "note_title": "November", "note_properties": marked}),
			"Mine", "Mine", NamedByHand, "Mine", 7, true, true, "Tiles and grout."},
		{"a diary with no title", described(map[string]string{"note_type": "diary"}),
			"", UntitledNotebook, NamedByTablet, "", 7, true, false, "Tiles and grout."},
		{"a diary with a title", described(map[string]string{"note_type": "diary", "note_title": "November"}),
			"November", "November", NamedByTablet, "", 7, true, false, "Tiles and grout."},
		{"a diary cleared after being sent", map[string]string{"note_type": "diary", "note_title": "November", MetaKeyDescribed: "7"},
			"November", "November", NamedByTablet, "", 7, true, true, ""},
		{"a diary whose empty clearing was sent", map[string]string{"note_type": "diary", "note_title": "November", MetaKeyDescribed: "7", MetaKeySentSeq: "7"},
			"November", "November", NamedByTablet, "", 7, true, false, ""},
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
			if tc.summary != "" && fmt.Sprint(m.Tags()) != "[tiles home]" {
				t.Errorf("tags %v", m.Tags())
			}
		})
	}
	for _, tc := range []struct {
		by   NamedBy
		kept bool
	}{
		{NamedByNamer, false},
		{NamedByHand, true},
		{NamedByTablet, true},
	} {
		if tc.by.Kept() != tc.kept {
			t.Errorf("%q: kept %t", tc.by, tc.by.Kept())
		}
	}
}

// Clearing a description removes its summary, tags, keywords, categories and AI run
// provenance while leaving the notebook's name untouched: a notebook previously sent
// keeps note_meta_seq at least as high as what was sent with note_meta_sent_seq removed
// so one empty META replaces it; one never sent loses note_meta_seq as well.
func TestNotebookMeta_ClearDescription(t *testing.T) {
	described := func(seq uint64, extra map[string]string) NotebookMeta {
		out := NotebookMeta{}
		NoteMetadata{Title: "Kitchen extension", Summary: "Tiles and grout.", Keywords: []string{"tiles"}, Categories: []string{"Home"}, CLI: "claude"}.
			WriteTo(NewDocumentMeta(out, func(map[string]string) {}), extra[MetaKeyNamedBy] != "" || extra["note_type"] == "diary", seq)
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	for _, tc := range []struct {
		name      string
		meta      NotebookMeta
		wantName  string
		wantTitle string
		wantSeq   uint32
		wantOK    bool
		unsent    bool
	}{
		{"no .meta", nil, "", "", 0, false, false},
		{"diary described, never sent", described(7, map[string]string{"note_type": "diary", "note_title": "November"}),
			"November", "", 0, false, false},
		{"diary described and sent at same seq", described(7, map[string]string{"note_type": "diary", "note_title": "November", MetaKeySentSeq: "7"}),
			"November", "", 7, true, true},
		{"diary described past what was sent", described(9, map[string]string{"note_type": "diary", "note_title": "November", MetaKeySentSeq: "5"}),
			"November", "", 9, true, true},
		{"diary sent past described seq", described(5, map[string]string{"note_type": "diary", "note_title": "November", MetaKeySentSeq: "7"}),
			"November", "", 7, true, true},
		{"named by hand, never sent", described(7, map[string]string{"display_name": "Mine", MetaKeyNamedBy: "hand"}),
			"Mine", "Mine", 0, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.meta.ClearDescription()
			d, seq, ok := tc.meta.Description()
			if tc.meta.Name() != tc.wantName || d.Title != tc.wantTitle || !d.Empty() || seq != tc.wantSeq || ok != tc.wantOK || tc.meta.Unsent() != tc.unsent {
				t.Errorf("got name %q, desc %+v at %d (%t, unsent %t); want name %q, title %q at %d (%t, unsent %t)",
					tc.meta.Name(), d, seq, ok, tc.meta.Unsent(), tc.wantName, tc.wantTitle, tc.wantSeq, tc.wantOK, tc.unsent)
			}
			if tc.meta != nil {
				if cli, at := NewDocumentMeta(tc.meta, func(map[string]string) {}).AiRun(); cli != "" || at != "" {
					t.Errorf("kept AiRun %q %q", cli, at)
				}
				if _, sent := tc.meta[MetaKeySentSeq]; sent {
					t.Errorf("kept %s = %q", MetaKeySentSeq, tc.meta[MetaKeySentSeq])
				}
			}
		})
	}
}

// Only a diary refuses a person's name.
func TestNotebookMeta_Renamable(t *testing.T) {
	for _, tc := range []struct {
		name string
		meta NotebookMeta
		want bool
	}{
		{"no .meta", nil, true},
		{"named by the namer", NotebookMeta{"display_name": "Kitchen"}, true},
		{"a tablet title", NotebookMeta{"note_title": "November"}, true},
		{"named by hand", NotebookMeta{MetaKeyNamedBy: "hand"}, true},
		{"a diary", NotebookMeta{"note_type": "diary"}, false},
		{"a diary with a title", NotebookMeta{"note_type": "diary", "note_title": "November"}, false},
	} {
		if got := tc.meta.Renamable(); got != tc.want || NewNotebook(nil, tc.meta, nil).Renamable() != tc.want {
			t.Errorf("%s: renamable %t, want %t", tc.name, got, tc.want)
		}
	}
}

// An AI can transcribe and describe an ordinary notebook, and only transcribe a diary chunk.
func TestNotebook_AIAbilities(t *testing.T) {
	for _, tc := range []struct {
		name string
		meta NotebookMeta
		want []AbilityWord
	}{
		{"no .meta", nil, []AbilityWord{AbilityTranscribe, AbilityDescribe}},
		{"a tablet title", NotebookMeta{"note_title": "Ideas"}, []AbilityWord{AbilityTranscribe, AbilityDescribe}},
		{"a diary chunk", NotebookMeta{"note_type": "diary"}, []AbilityWord{AbilityTranscribe}},
		{"a diary chunk with a title", NotebookMeta{"note_type": "diary", "note_title": "November"}, []AbilityWord{AbilityTranscribe}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NewNotebook(nil, tc.meta, nil).AIAbilities(); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("AIAbilities = %v, want %v", got, tc.want)
			}
		})
	}
}

// A title from the tablet that is not blank, differs from the one held and which the facts mark
// as a person's takes the name back from a person; the same title again, a blank one, one not
// marked in the facts and facts of no title do not. The facts are laid over the .meta in every
// case, and the .meta given is not changed.
func TestNotebookMeta_Laid(t *testing.T) {
	const marked = `{"named-by":["user"]}`
	hand := func() NotebookMeta {
		return NotebookMeta{MetaKeyNamedBy: "hand", "display_name": "Mine", "note_title": "Ideas", "note_pages": "1", "note_properties": marked}
	}
	for _, tc := range []struct {
		name     string
		meta     NotebookMeta
		facts    map[string]string
		wantBy   NamedBy
		wantName string
	}{
		{"a changed marked title", hand(), map[string]string{"note_title": "Garden", "note_properties": marked}, NamedByTablet, "Garden"},
		{"naming handed back", hand(), map[string]string{"note_title": "Untitled 06/12", "note_properties": `{}`}, NamedByNamer, "Untitled 06/12"},
		{"the mark removed after its title changed", NotebookMeta{"note_title": "Untitled 06/12", "note_pages": "1", "note_properties": `{"named-by":["user"]}`},
			map[string]string{"note_title": "Untitled 06/12", "note_properties": `{}`}, NamedByNamer, "Untitled 06/12"},
		{"a changed title with no mark over one never marked", NotebookMeta{MetaKeyNamedBy: "hand", "display_name": "Mine", "note_title": "Ideas", "note_properties": `{}`},
			map[string]string{"note_title": "Garden", "note_properties": `{}`}, NamedByHand, "Mine"},
		{"a changed title with the mark only in the .meta", hand(), map[string]string{"note_title": "Garden"}, NamedByHand, "Mine"},
		{"a changed title marked by something else", hand(), map[string]string{"note_title": "Garden", "note_properties": `{"named-by":["typed"]}`}, NamedByNamer, "Garden"},
		{"the mark of a title that came before it", NotebookMeta{MetaKeyNamedBy: "hand", "display_name": "Mine", "note_title": "Garden", "note_properties": `{}`},
			map[string]string{"note_title": "Garden", "note_properties": marked}, NamedByTablet, "Garden"},
		{"the same marked title", hand(), map[string]string{"note_title": "Ideas", "note_pages": "2", "note_properties": marked}, NamedByHand, "Mine"},
		{"a cleared title", hand(), map[string]string{"note_title": "", "note_properties": marked}, NamedByHand, "Mine"},
		{"a blank marked title", hand(), map[string]string{"note_title": "  ", "note_properties": marked}, NamedByHand, "Mine"},
		{"facts of no title", hand(), map[string]string{"note_pages": "2"}, NamedByHand, "Mine"},
		{"a first marked title over a name by hand", NotebookMeta{MetaKeyNamedBy: "hand", "display_name": "Mine"},
			map[string]string{"note_title": "Garden", "note_properties": marked}, NamedByTablet, "Garden"},
		{"a changed marked title the namer's name was over", NotebookMeta{"display_name": "Kitchen", "note_title": "Ideas"},
			map[string]string{"note_title": "Garden", "note_properties": marked}, NamedByTablet, "Garden"},
		{"a changed title with no mark the namer's name is over", NotebookMeta{"display_name": "Kitchen", "note_title": "Ideas"},
			map[string]string{"note_title": "Garden", "note_properties": `{}`}, NamedByNamer, "Kitchen"},
		{"a cleared title the namer's name was under", NotebookMeta{"display_name": "Kitchen", "note_title": "Ideas", "note_properties": marked},
			map[string]string{"note_title": "", "note_properties": `{}`}, NamedByNamer, "Kitchen"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held := maps.Clone(tc.meta)
			laid := tc.meta.Laid(tc.facts)
			if laid.NamedBy() != tc.wantBy || laid.Name() != tc.wantName {
				t.Errorf("named by %q as %q, want %q as %q", laid.NamedBy(), laid.Name(), tc.wantBy, tc.wantName)
			}
			for k, v := range tc.facts {
				if laid[k] != v {
					t.Errorf("%s = %q, want the fact %q", k, laid[k], v)
				}
			}
			if !maps.Equal(held, tc.meta) {
				t.Error("Laid changed the .meta it was given")
			}
		})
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

// A face read under another tablet title is called by that title unless a person
// named the notebook; its created time and synced seq read as its face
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
		{"named by hand", NotebookMeta{"display_name": "Mine", MetaKeyNamedBy: "hand", "note_title": "Ideas", "note_created": "", "note_synced_seq": "x"}, "Mine", time.Time{}, 0},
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
// but its source asset, written only when it has one, none saying who names
// the notebook; and each reads back from its .meta as it was written.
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
				"note_properties":   `{"period":["2026-11"],"type":["diary"]}`,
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

// A notebook's name is the one a person gave it, otherwise its tablet's title when
// the tablet says a person typed it, otherwise the namer's, a title set since it was read included, and its summary is its description's.
func TestNotebook_NameAndSummaryFromItsMeta(t *testing.T) {
	for _, tc := range []struct {
		name  string
		meta  map[string]string
		title string
		want  string
	}{
		{"titled by its tablet", nil, "Ideas", "Ideas"},
		{"untitled", nil, "", UntitledNotebook},
		{"named by hand over its tablet's title", map[string]string{"display_name": "Kitchen", "note_named_by": "hand", "note_title": "Ideas"}, "Ideas", "Kitchen"},
		{"named by the namer and untitled", map[string]string{"display_name": "Kitchen"}, "", "Kitchen"},
		{"a tablet title with no mark over the namer's name", map[string]string{"display_name": "Kitchen"}, "Ideas", "Kitchen"},
		{"a tablet title marked as a person's over the namer's name", map[string]string{"display_name": "Kitchen", "note_properties": `{"named-by":["user"]}`}, "Ideas", "Ideas"},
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
