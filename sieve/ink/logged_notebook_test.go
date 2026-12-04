package ink

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
)

// A log of each shape gives the notebook its facts, pages and face: created from an empty log, then
// rebuilt from the whole log through the notebook service, its facts are the contract's and
// nothing more, its pages its log's in order with their names, its source its log's address, and a
// rebuild that changes nothing writes no version.
func TestLoggedNotebook_FactsPagesAndFaceThroughTheService(t *testing.T) {
	for _, tc := range []struct {
		name      string
		log       []link.Record
		wantFace  map[string]string
		wantPages int
		// wantNames are the names the notebook's pages carry, "" for a page with none.
		wantNames []string
		// wantProperties is the note fact's properties, nil when it has none.
		wantProperties map[string]interface{}
	}{
		{"an empty note", nil,
			map[string]string{"note_title": "", "note_created": "", "note_pages": "0", "note_device": "", "note_device_id": "", "note_source": "strokes", "note_synced_seq": "0",
				"note_whiteboard": "false", "note_type": "", "note_period": "", "note_properties": "{}"}, 0, nil, nil},
		{"a note of two pages",
			logOf(header("Ideas"), pageAdd(page(1), 0, ruled, link.BoundsFixed), pageAdd(page(2), 1, dots, link.BoundsFixed),
				strokeAdd(page(1), stroke(1))),
			map[string]string{"note_title": "Ideas", "note_created": "2023-11-14T22:13:20Z", "note_pages": "2", "note_device": aDevice.Name, "note_device_id": aDevice.ID, "note_source": "strokes",
				"note_synced_seq": "4", "note_whiteboard": "false", "note_type": "", "note_period": "", "note_properties": "{}"}, 2, []string{"", ""}, nil},
		{"a whiteboard", logOf(header("Board"), pageAdd(page(1), 0, nil, link.BoundsUnbounded)),
			map[string]string{"note_title": "Board", "note_pages": "1", "note_device": aDevice.Name, "note_source": "strokes", "note_synced_seq": "2",
				"note_whiteboard": "true", "note_type": "", "note_properties": "{}"}, 1, []string{""}, nil},
		{"a diary chunk of named pages",
			logOf(header("November"), noteProperty("type", "diary"), noteProperty("period", "2026-11"), noteProperty("x.later", "a", "b"),
				pageAdd(page(1), 0, nil, link.BoundsFixed), pageProperty(page(1), "name", "2026-11-20"), pageAdd(page(2), 1, nil, link.BoundsFixed)),
			map[string]string{"note_title": "November", "note_created": "2023-11-14T22:13:20Z", "note_pages": "2", "note_whiteboard": "false", "note_device_id": aDevice.ID, "note_synced_seq": "7", "note_type": "diary",
				"note_period": "2026-11", "note_named_by": "tablet", "note_properties": `{"period":["2026-11"],"type":["diary"],"x.later":["a","b"]}`}, 2, []string{"2026-11-20", ""},
			map[string]interface{}{"type": []interface{}{"diary"}, "period": []interface{}{"2026-11"}, "x.later": []interface{}{"a", "b"}}},
		{"a period that is not a month", logOf(header("Q4"), noteProperty("period", "2026-Q4")),
			map[string]string{"note_title": "Q4", "note_whiteboard": "false", "note_type": "", "note_period": "", "note_properties": `{"period":["2026-Q4"]}`}, 0, nil,
			map[string]interface{}{"period": []interface{}{"2026-Q4"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			notebooks, st := newTestNotebooks(t)
			note := NewHeaderFold("")
			for _, r := range tc.log {
				note.Apply(r)
			}
			nb, err := notebooks.Create(NewLoggedNotebook(NewHeaderFold(""), Provenance{Companion: companionID, SourceID: noteID}).Born)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			created := metaOf(t, st, nb.UUID())["extra"].(map[string]interface{})
			if created["note_synced_seq"] != "0" || created["note_source_id"] != noteID.String() || created["note_companion"] != companionID {
				t.Errorf("face on create = %v", created)
			}

			logged := NewLoggedNotebook(note, Provenance{Companion: companionID, SourceID: noteID, SyncedSeq: uint32(len(tc.log))})
			saved, err := notebooks.Update(nb.UUID(), logged.Rebuild)
			if err != nil {
				t.Fatalf("Update: %v", err)
			}
			loaded, err := reopen(t, st).Load(nb.UUID())
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			held, err := notebooks.Load(nb.UUID())
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !reflect.DeepEqual(loaded.Facts(), held.Facts()) || !reflect.DeepEqual(loaded.Pages(), held.Pages()) {
				t.Errorf("changed across reload:\n%#v\n%#v", loaded.Facts(), held.Facts())
			}
			facts := loaded.Facts()
			for _, key := range []string{"id", "title", "note", "note_device", "note_companion", "note_source_id", "note_synced_seq", "source"} {
				if _, ok := facts[key]; !ok {
					t.Errorf("no %s in %v", key, facts)
				}
			}
			if len(facts) != 8 {
				t.Errorf("facts beyond the contract's: %v", facts)
			}
			pages := loaded.Pages()
			if len(pages) != tc.wantPages {
				t.Errorf("pages %v", pages)
			}
			for i, p := range pages {
				name, named := p.Attrs["name"]
				if want := tc.wantNames[i]; named != (want != "") || (named && name != want) {
					t.Errorf("page %d is named %v, want %q", i, name, want)
				}
			}
			header := facts["note"].(map[string]interface{})
			if got, held := header["properties"]; held != (tc.wantProperties != nil) || (held && !reflect.DeepEqual(got, tc.wantProperties)) {
				t.Errorf("note properties %#v, want %#v", got, tc.wantProperties)
			}

			source, err := domain.ParseAddress(facts["source"].(string))
			if err != nil || source.Container != nb.UUID() || source.Leaf != StrokesKey {
				t.Errorf("source %v: %+v %v", facts["source"], source, err)
			}

			face := metaOf(t, st, nb.UUID())["extra"].(map[string]interface{})
			tc.wantFace["note_companion"], tc.wantFace["note_source_id"] = companionID, noteID.String()
			for k, v := range tc.wantFace {
				if face[k] != v {
					t.Errorf("face %s = %v, want %q", k, face[k], v)
				}
			}
			if _, named := face[domain.MetaKeyNamedBy]; named != (tc.wantFace[domain.MetaKeyNamedBy] != "") {
				t.Errorf("face note_named_by = %v, want %q", face[domain.MetaKeyNamedBy], tc.wantFace[domain.MetaKeyNamedBy])
			}
			if version := saved.Version(); version != min(len(tc.log), 1) {
				t.Errorf("at version %d; a rebuild that changes nothing makes none, any other one", version)
			}
		})
	}
}

// A rebuild keeps what Sieve derived for a page that stays, wherever it now stands, drops it for
// one removed, and gives none of it to another page; a page added back is the log's.
func TestLoggedNotebook_ARebuildKeepsWhatSieveDerived(t *testing.T) {
	note := NewHeaderFold("")
	for _, r := range logOf(header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageAdd(page(2), 1, nil, link.BoundsFixed)) {
		note.Apply(r)
	}
	nb := NewLoggedNotebook(note, Provenance{}).Notebook()
	nb.EditPage(page(2).String(), func(pg *domain.SieveBlock) {
		pg.Attrs[AttrTranscriptStatus] = string(TranscriptReady)
		pg.Attrs[AttrPageImage] = "sieve://n/page.png"
	})
	stored := domain.NewNotebook(nil, nb.Facts(), nb.Pages())

	note.Apply(pageRemove(page(2)))
	note.Apply(pageAdd(page(3), 1, nil, link.BoundsFixed))
	NewLoggedNotebook(note, Provenance{}).Rebuild(nb)
	if pages := nb.Pages(); len(pages) != 2 || pages[1].Attrs[AttrTranscriptStatus] != nil {
		t.Errorf("a removed page's derived attrs outlived it: %v", pages)
	}

	nb = domain.NewNotebook(nil, stored.Facts(), stored.Pages())
	note.Apply(pageAdd(page(2), 2, nil, link.BoundsFixed))
	logged := NewLoggedNotebook(note, Provenance{})
	logged.Rebuild(nb)
	pages := nb.Pages()
	if len(pages) != 3 || pages[2].ID != page(2).String() || pages[2].Attrs[AttrTranscriptStatus] != "ready" || pages[2].Attrs[AttrPageImage] != "sieve://n/page.png" {
		t.Errorf("a kept page lost its derived attrs: %v", pages)
	}
	if pages[0].Attrs[AttrTranscriptStatus] != nil || pages[1].Attrs[AttrTranscriptStatus] != nil {
		t.Errorf("another page took them: %v", pages)
	}
	if fresh := logged.Pages(nil); fresh[2].Attrs[AttrTranscriptStatus] != nil {
		t.Errorf("a rebuild wrote into the log's own pages: %v", fresh[2].Attrs)
	}
}

var updateGoldens = flag.Bool("update", false, "rewrite the notebook goldens from what is stored now")

// goldenNotebookUUID is the uuid a notebook golden names its notebook by.
const goldenNotebookUUID = "019a0000-0000-7000-8000-0000000000f0"

var (
	// goldenMintedID is an id in a content file; one of the tests' own begins 019a0000-0000-7000-8000-.
	goldenMintedID = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	// goldenStamp is a time a content file holds of when Sieve wrote it.
	goldenStamp = regexp.MustCompile(`(createdAt: )"[^"]*"`)
)

// notebookGolden is one shape of notebook, replicated from log with the pages of transcribe
// transcribed in turn, and the file under sieve/block/testdata/notebooks holding its content file.
// face, when set, is every note_ field its .meta holds.
type notebookGolden struct {
	name       string
	log        []link.Record
	transcribe []link.ID
	face       map[string]string
}

// path is where the golden is kept.
func (g notebookGolden) path() string {
	return filepath.Join("..", "block", "testdata", "notebooks", g.name+".block")
}

// normalised is the content file body of notebook uuid as the golden holds it: the notebook named
// goldenNotebookUUID, every other id Sieve minted renumbered 019a0000-0000-7000-8000-0000000001NN
// in the order it first appears, and every time Sieve stamped the start of 2026.
func (g notebookGolden) normalised(body []byte, uuid string) []byte {
	out := bytes.ReplaceAll(body, []byte(uuid), []byte(goldenNotebookUUID))
	minted := map[string]string{}
	out = goldenMintedID.ReplaceAllFunc(out, func(id []byte) []byte {
		if bytes.HasPrefix(id, []byte("019a0000-0000-7000-8000-")) {
			return id
		}
		if _, seen := minted[string(id)]; !seen {
			minted[string(id)] = fmt.Sprintf("019a0000-0000-7000-8000-0000000001%02x", len(minted))
		}
		return []byte(minted[string(id)])
	})
	return goldenStamp.ReplaceAll(out, []byte(`${1}"2026-01-01T00:00:00Z"`))
}

// A notebook of each shape, replicated from its log and transcribed through the notebook service,
// is stored as its golden, byte for byte, and its golden read and saved again is stored as the same
// bytes. A diary's .meta carries its face. Run with -update to rewrite
// the goldens.
func TestLoggedNotebook_StoredAsItsGolden(t *testing.T) {
	for _, g := range []notebookGolden{
		{name: "empty", log: logOf(header("Ideas"))},
		{name: "pages", log: logOf(header("Ideas"), pageAdd(page(1), 0, ruled, link.BoundsFixed), pageAdd(page(2), 1, dots, link.BoundsFixed),
			pageAdd(page(3), 2, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)), strokeAdd(page(3), stroke(2), offSheet))},
		{name: "transcribed", log: logOf(header("Kitchen"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)),
			pageAdd(page(2), 1, nil, link.BoundsFixed)), transcribe: []link.ID{page(1)}},
		{name: "diary", log: logOf(header("November"), noteProperty("type", "diary"), noteProperty("period", "2026-11"),
			pageAdd(page(1), 0, nil, link.BoundsFixed), pageProperty(page(1), "name", "2026-11-20"), pageAdd(page(2), 1, nil, link.BoundsFixed),
			pageProperty(page(2), "name", "2026-11-21")),
			face: map[string]string{
				"note_title":      "November",
				"note_created":    "2023-11-14T22:13:20Z",
				"note_pages":      "2",
				"note_device":     aDevice.Name,
				"note_device_id":  aDevice.ID,
				"note_source":     "strokes",
				"note_source_id":  noteID.String(),
				"note_companion":  companionID,
				"note_synced_seq": "7",
				"note_whiteboard": "false",
				"note_type":       "diary",
				"note_period":     "2026-11",
				"note_properties": `{"period":["2026-11"],"type":["diary"]}`,
				"note_named_by":   "tablet",
			}},
		{name: "whiteboard", log: logOf(header("Board"), pageAdd(page(1), 0, nil, link.BoundsUnbounded), strokeAdd(page(1), stroke(1), offSheet))},
		{name: "named-page", log: logOf(header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageProperty(page(1), "name", "Measurements"),
			pageAdd(page(2), 1, nil, link.BoundsFixed))},
	} {
		t.Run(g.name, func(t *testing.T) {
			rig := newTranscriptsRig(t, g.log...)
			for _, p := range g.transcribe {
				rig.transcribeAndWait(p)
			}
			stored := g.normalised(rig.contentFile(rig.uuid()), rig.uuid())
			if *updateGoldens {
				if err := os.WriteFile(g.path(), stored, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			golden, err := os.ReadFile(g.path())
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(stored, golden) {
				t.Errorf("stored\n%s\nwant\n%s", stored, golden)
			}

			blank := createNotebook(t, rig.notebooks, "", nil)
			rig.writeContentFile(blank.UUID(), bytes.ReplaceAll(golden, []byte(goldenNotebookUUID), []byte(blank.UUID())))
			fresh := reopen(t, rig.st)
			read, err := fresh.Load(blank.UUID())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fresh.Save(read); err != nil {
				t.Fatal(err)
			}
			if again := bytes.ReplaceAll(rig.contentFile(blank.UUID()), []byte(blank.UUID()), []byte(goldenNotebookUUID)); !bytes.Equal(again, golden) {
				t.Errorf("read and saved again\n%s\nwant\n%s", again, golden)
			}

			if g.face == nil {
				return
			}
			face := map[string]string{}
			for k, v := range metaOf(t, rig.st, rig.uuid())["extra"].(map[string]interface{}) {
				if strings.HasPrefix(k, "note_") {
					face[k], _ = v.(string)
				}
			}
			if !reflect.DeepEqual(face, g.face) {
				t.Errorf("face %v\nwant %v", face, g.face)
			}
		})
	}
}
