package ink

import (
	"bytes"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
	"sieve/store/filestore"
)

// A log of each shape gives the notebook its facts and pages: created from an empty log, then
// rebuilt from the whole log through the notebook service, its .meta holds its facts as the
// contract's keys, its pages are its log's in order with their names, its source its log's address,
// and a rebuild writes its content file and moves its version only when its pages changed.
func TestLoggedNotebook_FactsAndPagesThroughTheService(t *testing.T) {
	for _, tc := range []struct {
		name      string
		log       []link.Record
		wantMeta  map[string]string
		wantPages int
		// wantNames are the names the notebook's pages carry, "" for a page with none.
		wantNames []string
		// wantProperties are the note's properties, nil when it has none.
		wantProperties map[string][]string
	}{
		{"an empty note", nil,
			map[string]string{"note_title": "", "note_created": "", "note_pages": "0", "note_device": "", "note_device_id": "", "note_source": "strokes", "note_synced_seq": "0",
				"note_whiteboard": "false", "note_type": "", "note_period": "", "note_properties": "{}", "note_page_aspect": "0", "note_template": "null", "note_device_model": ""}, 0, nil, nil},
		{"a note of two pages",
			logOf(header("Ideas"), pageAdd(page(1), 0, ruled, link.BoundsFixed), pageAdd(page(2), 1, dots, link.BoundsFixed),
				strokeAdd(page(1), stroke(1))),
			map[string]string{"note_title": "Ideas", "note_created": "2023-11-14T22:13:20Z", "note_pages": "2", "note_device": aDevice.Name, "note_device_id": aDevice.ID, "note_source": "strokes",
				"note_synced_seq": "4", "note_whiteboard": "false", "note_type": "", "note_period": "", "note_properties": "{}", "note_page_aspect": "0.75",
				"note_template": `{"id":"ruled","params":{"margin":0.12,"spacing":0.05}}`, "note_device_model": aDevice.Model}, 2, []string{"", ""}, nil},
		{"a whiteboard", logOf(header("Board"), pageAdd(page(1), 0, nil, link.BoundsUnbounded)),
			map[string]string{"note_title": "Board", "note_pages": "1", "note_device": aDevice.Name, "note_source": "strokes", "note_synced_seq": "2",
				"note_whiteboard": "true", "note_type": "", "note_properties": "{}"}, 1, []string{""}, nil},
		{"a diary chunk of named pages",
			logOf(header("November"), noteProperty("type", "diary"), noteProperty("period", "2026-11"), noteProperty("x.later", "a", "b"),
				pageAdd(page(1), 0, nil, link.BoundsFixed), pageProperty(page(1), "name", "2026-11-20"), pageAdd(page(2), 1, nil, link.BoundsFixed)),
			map[string]string{"note_title": "November", "note_created": "2023-11-14T22:13:20Z", "note_pages": "2", "note_whiteboard": "false", "note_device_id": aDevice.ID, "note_synced_seq": "7", "note_type": "diary",
				"note_period": "2026-11", "note_named_by": "tablet", "note_properties": `{"period":["2026-11"],"type":["diary"],"x.later":["a","b"]}`}, 2, []string{"2026-11-20", ""},
			map[string][]string{"type": {"diary"}, "period": {"2026-11"}, "x.later": {"a", "b"}}},
		{"a period that is not a month", logOf(header("Q4"), noteProperty("period", "2026-Q4")),
			map[string]string{"note_title": "Q4", "note_whiteboard": "false", "note_type": "", "note_period": "", "note_properties": `{"period":["2026-Q4"]}`}, 0, nil,
			map[string][]string{"period": {"2026-Q4"}}},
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
				t.Errorf(".meta on create = %v", created)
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
			if !reflect.DeepEqual(loaded.NotebookMeta(), held.NotebookMeta()) || !reflect.DeepEqual(loaded.Pages(), held.Pages()) {
				t.Errorf("changed across reload:\n%v\n%v", loaded.NotebookMeta(), held.NotebookMeta())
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
			meta := loaded.NotebookMeta()
			wantProperties := tc.wantProperties
			if wantProperties == nil {
				wantProperties = map[string][]string{}
			}
			if got := meta.Properties(); !reflect.DeepEqual(got, wantProperties) {
				t.Errorf("note properties %#v, want %#v", got, wantProperties)
			}
			source, err := domain.ParseAddress(meta.SourceAsset())
			if err != nil || source.Container != nb.UUID() || source.Leaf != StrokesKey || !reflect.DeepEqual(loaded.HeldAssets(), []string{StrokesKey}) {
				t.Errorf("source %v: %+v %v", meta.SourceAsset(), source, err)
			}

			stored := metaOf(t, st, nb.UUID())["extra"].(map[string]interface{})
			tc.wantMeta["note_companion"], tc.wantMeta["note_source_id"] = companionID, noteID.String()
			for k, v := range tc.wantMeta {
				if stored[k] != v {
					t.Errorf(".meta %s = %v, want %q", k, stored[k], v)
				}
			}
			if _, named := stored[domain.MetaKeyNamedBy]; named != (tc.wantMeta[domain.MetaKeyNamedBy] != "") {
				t.Errorf(".meta note_named_by = %v, want %q", stored[domain.MetaKeyNamedBy], tc.wantMeta[domain.MetaKeyNamedBy])
			}
			if version := saved.Version(); version != min(tc.wantPages, 1) {
				t.Errorf("at version %d; a rebuild that changes no page makes none, any other one", version)
			}
		})
	}
}

// A rebuild keeps what Sieve derived for a page that stays, wherever it now stands, drops it for
// one removed, and gives none of it to another page; a page added back is the log's. Nothing else a
// stored page holds is kept: a notebook's page has no remembered view.
func TestLoggedNotebook_ARebuildKeepsWhatSieveDerived(t *testing.T) {
	note := NewHeaderFold("")
	for _, r := range logOf(header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageAdd(page(2), 1, nil, link.BoundsFixed)) {
		note.Apply(r)
	}
	nb := NewLoggedNotebook(note, Provenance{}).Notebook()
	nb.EditPage(page(2).String(), func(pg *domain.SieveBlock) {
		pg.Attrs["status"] = block.BlockStatusComplete
		pg.Attrs[AttrPageImage] = "sieve://n/page.png"
		pg.Attrs[AttrPageDrawing] = "sieve://n/drawing.svg"
		pg.Attrs["view"] = map[string]interface{}{"mode": "ink"}
	})
	stored := domain.NewNotebook(nil, nb.NotebookMeta(), nb.Pages())

	note.Apply(pageRemove(page(2)))
	note.Apply(pageAdd(page(3), 1, nil, link.BoundsFixed))
	NewLoggedNotebook(note, Provenance{}).Rebuild(nb)
	if pages := nb.Pages(); len(pages) != 2 || pages[1].Attrs["status"] != nil || pages[1].Attrs[AttrPageDrawing] != nil {
		t.Errorf("a removed page's derived attrs outlived it: %v", pages)
	}

	nb = domain.NewNotebook(nil, stored.NotebookMeta(), stored.Pages())
	note.Apply(pageAdd(page(2), 2, nil, link.BoundsFixed))
	logged := NewLoggedNotebook(note, Provenance{})
	logged.Rebuild(nb)
	pages := nb.Pages()
	if len(pages) != 3 || pages[2].ID != page(2).String() || pages[2].Attrs["status"] != block.BlockStatusComplete || pages[2].Attrs[AttrPageImage] != "sieve://n/page.png" ||
		pages[2].Attrs[AttrPageDrawing] != "sieve://n/drawing.svg" {
		t.Errorf("a kept page lost its derived attrs: %v", pages)
	}
	if _, kept := pages[2].Attrs["view"]; kept {
		t.Errorf("a kept page kept a view: %v", pages[2].Attrs)
	}
	if pages[0].Attrs["status"] != nil || pages[1].Attrs["status"] != nil {
		t.Errorf("another page took them: %v", pages)
	}
	if fresh := logged.Pages(nil); fresh[2].Attrs["status"] != nil {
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

// goldenFaceKeys are the .meta keys a notebook was stored with while its content file held its
// facts beside its pages.
var goldenFaceKeys = []string{"note_title", "note_created", "note_pages", "note_device", "note_device_id", "note_source", "note_source_id",
	"note_companion", "note_synced_seq", "note_whiteboard", "note_type", "note_period", "note_properties", domain.MetaKeyNamedBy}

// notebookGolden is one shape of notebook, replicated from log with the pages of transcribe
// transcribed in turn: the file under sieve/block/testdata/notebooks holding its content file, the
// one under its legacy directory holding the content file it was stored as while that held its
// facts beside its pages, and meta, every note_ key its .meta holds, its notebook named
// goldenNotebookUUID.
type notebookGolden struct {
	name       string
	log        []link.Record
	transcribe []link.ID
	meta       map[string]string
}

// path is where the golden is kept.
func (g notebookGolden) path() string {
	return filepath.Join("..", "block", "testdata", "notebooks", g.name+".notebook")
}

// legacyPath is where the golden of the shape that held its facts beside its pages is kept.
func (g notebookGolden) legacyPath() string {
	return filepath.Join("..", "block", "testdata", "notebooks", "legacy", g.name+".block")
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

// noteMeta is every note_ key of notebook uuid's .meta on disk, its uuid read as goldenNotebookUUID.
func (g notebookGolden) noteMeta(t *testing.T, st *filestore.FileStore, uuid string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for k, v := range metaOf(t, st, uuid)["extra"].(map[string]interface{}) {
		if text, ok := v.(string); ok && strings.HasPrefix(k, "note_") {
			out[k] = strings.ReplaceAll(text, uuid, goldenNotebookUUID)
		}
	}
	return out
}

// goldenMeta is the .meta of a golden notebook of the test log's header and provenance, titled
// title, synced to seq, with pages page entries, whiteboard or not, laid over by more.
func goldenMeta(title, seq, pages, whiteboard string, more map[string]string) map[string]string {
	meta := map[string]string{
		"note_title": title, "note_created": "2023-11-14T22:13:20Z", "note_page_aspect": "0.75",
		"note_template": `{"id":"ruled","params":{"margin":0.12,"spacing":0.05}}`, "note_device": aDevice.Name, "note_device_id": aDevice.ID,
		"note_device_model": aDevice.Model, "note_source": "strokes", "note_source_id": noteID.String(), "note_companion": companionID,
		"note_source_asset": "sieve://" + goldenNotebookUUID + "/strokes.jsonl", "note_synced_seq": seq, "note_pages": pages,
		"note_whiteboard": whiteboard, "note_type": "", "note_period": "", "note_properties": "{}",
	}
	maps.Copy(meta, more)
	return meta
}

// A notebook of each shape, replicated from its log and transcribed through the notebook service,
// is stored as its golden, byte for byte, with its facts in its .meta as pinned; its golden read
// and saved again is stored as the same bytes; and a notebook stored as its legacy golden, with or
// without the keys its .meta held beside that, is migrated to the same content file and the same
// .meta. Run with -update to rewrite the goldens.
func TestLoggedNotebook_StoredAsItsGolden(t *testing.T) {
	for _, g := range []notebookGolden{
		{name: "empty", log: logOf(header("Ideas")), meta: goldenMeta("Ideas", "1", "0", "false", nil)},
		{name: "pages", log: logOf(header("Ideas"), pageAdd(page(1), 0, ruled, link.BoundsFixed), pageAdd(page(2), 1, dots, link.BoundsFixed),
			pageAdd(page(3), 2, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)), strokeAdd(page(3), stroke(2), offSheet)),
			meta: goldenMeta("Ideas", "6", "3", "false", nil)},
		{name: "transcribed", log: logOf(header("Kitchen"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)),
			pageAdd(page(2), 1, nil, link.BoundsFixed)), transcribe: []link.ID{page(1)},
			meta: goldenMeta("Kitchen", "4", "2", "false", nil)},
		{name: "diary", log: logOf(header("November"), noteProperty("type", "diary"), noteProperty("period", "2026-11"),
			pageAdd(page(1), 0, nil, link.BoundsFixed), pageProperty(page(1), "name", "2026-11-20"), pageAdd(page(2), 1, nil, link.BoundsFixed),
			pageProperty(page(2), "name", "2026-11-21")),
			meta: goldenMeta("November", "7", "2", "false", map[string]string{"note_type": "diary", "note_period": "2026-11",
				"note_properties": `{"period":["2026-11"],"type":["diary"]}`, "note_named_by": "tablet"})},
		{name: "whiteboard", log: logOf(header("Board"), pageAdd(page(1), 0, nil, link.BoundsUnbounded), strokeAdd(page(1), stroke(1), offSheet)),
			meta: goldenMeta("Board", "3", "1", "true", nil)},
		{name: "named-page", log: logOf(header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageProperty(page(1), "name", "Measurements"),
			pageAdd(page(2), 1, nil, link.BoundsFixed)),
			meta: goldenMeta("Ideas", "4", "2", "false", nil)},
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
			if meta := g.noteMeta(t, rig.st, rig.uuid()); !reflect.DeepEqual(meta, g.meta) {
				t.Errorf(".meta %v\nwant %v", meta, g.meta)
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

			legacy, err := os.ReadFile(g.legacyPath())
			if err != nil {
				t.Fatal(err)
			}
			face := map[string]string{}
			for _, key := range goldenFaceKeys {
				if v, ok := g.meta[key]; ok {
					face[key] = v
				}
			}
			for name, meta := range map[string]map[string]string{"with the keys its .meta held": face, "with none": nil} {
				uuid := rig.storeLegacy(legacy, meta)
				if migrated := reopen(t, rig.st).MigrateStored(); migrated != 1 {
					t.Fatalf("%s: MigrateStored migrated %d notebooks, want the one", name, migrated)
				}
				if body := g.normalised(rig.contentFile(uuid), uuid); !bytes.Equal(body, golden) {
					t.Errorf("%s: migrated to\n%s\nwant\n%s", name, body, golden)
				}
				if got := g.noteMeta(t, rig.st, uuid); !reflect.DeepEqual(got, g.meta) {
					t.Errorf("%s: migrated to .meta %v\nwant %v", name, got, g.meta)
				}
			}
		})
	}
}
