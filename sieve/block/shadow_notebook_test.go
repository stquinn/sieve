package block

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"sieve/sieve/domain"
	"sieve/store"
	"sieve/store/filestore"
)

const (
	shadowNotebookUUID = "019a0000-0000-7000-8000-0000000000f0"
	shadowPage1        = "019a0000-0000-7000-8000-000000000011"
	shadowPage2        = "019a0000-0000-7000-8000-000000000012"
	shadowPage3        = "019a0000-0000-7000-8000-000000000013"
	shadowWords        = "019a0000-0000-7000-8000-000000000100"
)

// notebookRig is a notebook's storable in a temporary store, and what a test
// builds notebooks over it from: fresh maps for every notebook, so a change to
// one never reaches another.
type notebookRig struct {
	ms store.MetaStorable
	// registry holds the fake page kind, its text kind and the dated kind.
	registry *Registry
}

// newNotebookRig stores a notebook named by its tablet's title alone, about
// kitchens.
func newNotebookRig(t *testing.T) notebookRig {
	t.Helper()
	st, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PrepareCategory(domain.DigitalInk); err != nil {
		t.Fatal(err)
	}
	ms, err := st.CreateTyped(domain.DigitalInk, shadowNotebookUUID, store.TypeBlock,
		map[string]string{"uuid": shadowNotebookUUID, store.MetaKeyKind: string(domain.NotebookKind), "summary": "About kitchens."},
		[]byte("kind: digital-note\n"))
	if err != nil {
		t.Fatal(err)
	}
	return notebookRig{ms: ms, registry: newTestRegistry(append(pageProcs(), datedProc())...)}
}

// page is a page entry: page 1 transcribed, its transcript one text element,
// and failed since; any other bare.
func (r notebookRig) page(id string) domain.SieveBlock {
	attrs := map[string]interface{}{"id": id, "bounds": "fixed"}
	if id == shadowPage1 {
		attrs["status"], attrs["error"] = string(domain.BlockStatusError), "once"
		attrs[fakePageTranscript] = []interface{}{
			map[string]interface{}{"kind": fakePageText, "attrs": map[string]interface{}{"id": shadowWords, "content": "tiles"}},
		}
	}
	return domain.SieveBlock{ID: id, Kind: domain.PageKind, Attrs: attrs}
}

// notebook is the notebook titled Ideas holding pages 1 and 2, its .meta the
// storable's with its facts laid over it, as edit leaves it.
func (r notebookRig) notebook(edit notebookEdit) *domain.Notebook {
	facts := map[string]string{"note_title": "Ideas", "note_created": "2023-11-14T22:13:20Z"}
	pages := []domain.SieveBlock{r.page(shadowPage1), r.page(shadowPage2)}
	if edit != nil {
		pages = edit(r, facts, pages)
	}
	meta := maps.Clone(r.ms.Meta())
	maps.Copy(meta, facts)
	return domain.NewNotebook(r.ms, meta, pages)
}

// notebookEdit changes a notebook's facts in place and returns its pages as
// they then stand.
type notebookEdit = func(r notebookRig, facts map[string]string, pages []domain.SieveBlock) []domain.SieveBlock

// told is change as one line.
func (r notebookRig) told(change NotebookChange) string {
	switch change.Kind {
	case NotebookPageRemoved:
		return "removed " + change.PageID
	case NotebookPageCreated:
		return fmt.Sprint("created ", change.Page.ID, " ", change.Index)
	case NotebookPagesReordered:
		return fmt.Sprint("order ", change.Order)
	case NotebookPageUpdated:
		return fmt.Sprint("updated ", change.Page.ID, " ", change.Page.Attrs["status"])
	}
	return "unknown " + string(change.Kind)
}

// Adopting the notebook loaded afresh tells one change for each thing that
// changed, in the order the client is told them, and nothing for what did not;
// what is held afterwards is what was adopted.
func TestShadowNotebook_AdoptTellsWhatChanged(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit notebookEdit
		meta map[string]string
		want []string
	}{
		{"nothing", nil, nil, nil},
		{"a page's status", func(_ notebookRig, _ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			pages[1].Attrs["status"] = string(domain.BlockStatusDispatched)
			return pages
		}, nil, []string{"updated " + shadowPage2 + " DISPATCHED"}},
		{"a status and error cleared", func(_ notebookRig, _ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			delete(pages[0].Attrs, "status")
			delete(pages[0].Attrs, "error")
			return pages
		}, nil, []string{"updated " + shadowPage1 + " COMPLETE"}},
		{"the notebook's title", func(_ notebookRig, facts map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			facts["note_title"] = "Renamed"
			return pages
		}, nil, nil},
		{"a fact of its own", func(_ notebookRig, facts map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			facts["note_synced_seq"] = "5"
			return pages
		}, nil, nil},
		{"a name given", nil, map[string]string{"display_name": "Kitchen"}, nil},
		{"a key of its .meta beside its facts", nil, map[string]string{"note_meta_sent_seq": "3"}, nil},
		{"what a write of its content file moves", nil,
			map[string]string{"version": "5", "modified": "2026-01-01T00:00:00", "note_pages": "9", "note_whiteboard": "true"}, nil},
		{"a page added", func(r notebookRig, _ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			return []domain.SieveBlock{pages[0], r.page(shadowPage3), pages[1]}
		}, nil, []string{"created " + shadowPage3 + " 1"}},
		{"a page removed", func(_ notebookRig, _ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			return pages[1:]
		}, nil, []string{"removed " + shadowPage1}},
		{"the pages moved", func(_ notebookRig, _ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			return []domain.SieveBlock{pages[1], pages[0]}
		}, nil, []string{"order [" + shadowPage2 + " " + shadowPage1 + "]"}},
		{"everything at once", func(r notebookRig, facts map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			facts["note_title"] = "Renamed"
			pages[1].Attrs["status"] = string(domain.BlockStatusDispatched)
			return []domain.SieveBlock{r.page(shadowPage3), pages[1]}
		}, nil, []string{"removed " + shadowPage1, "created " + shadowPage3 + " 0",
			"updated " + shadowPage2 + " DISPATCHED"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newNotebookRig(t)
			shadow := NewShadowNotebook(rig.notebook(nil), rig.registry)
			if tc.meta != nil {
				meta := rig.ms.Meta()
				for k, v := range tc.meta {
					meta[k] = v
				}
				rig.ms.SetMeta(meta)
			}
			adopted := rig.notebook(tc.edit)
			changes, err := shadow.Adopt(adopted)
			if err != nil {
				t.Fatal(err)
			}
			var heard []string
			for _, change := range changes {
				heard = append(heard, rig.told(change))
			}
			if !slices.Equal(heard, tc.want) {
				t.Errorf("told %q, want %q", heard, tc.want)
			}
			var ids []string
			for _, page := range adopted.Pages() {
				ids = append(ids, page.ID)
			}
			if !slices.Equal(shadow.BlockIDs(), ids) || shadow.Name() != adopted.Name() || !maps.Equal(shadow.Meta(), adopted.NotebookMeta()) {
				t.Errorf("holds %v called %q, want %v called %q", shadow.BlockIDs(), shadow.Name(), ids, adopted.Name())
			}
		})
	}
}

// A shadow adopts only the notebook it holds.
func TestShadowNotebook_AdoptRefusesAnotherNotebook(t *testing.T) {
	rig := newNotebookRig(t)
	shadow := NewShadowNotebook(rig.notebook(nil), rig.registry)
	if _, err := shadow.Adopt(domain.NewNotebook(nil, nil, nil)); err == nil {
		t.Error("adopted a notebook of another uuid")
	}
	if len(shadow.BlockIDs()) != 2 {
		t.Errorf("a refused adoption changed what is held: %v", shadow.BlockIDs())
	}
}

// A notebook held open holds its pages as the client is told them, each with
// its kind's steady attrs filled where it lacks them and the rest as stored, and
// answers its uuid, name, summary, .meta and version.
func TestShadowNotebook_HoldsItsPagesSteady(t *testing.T) {
	rig := newNotebookRig(t)
	nb := rig.notebook(nil)
	shadow := NewShadowNotebook(nb, rig.registry)
	bare, _ := shadow.SnapshotBlock(shadowPage2)
	if bare.Attrs["name"] != "" || fmt.Sprint(bare.Attrs[fakePageTranscript]) != "[]" || bare.Attrs["bounds"] != "fixed" {
		t.Errorf("a bare page is held as %v", bare.Attrs)
	}
	transcribed, _ := shadow.SnapshotBlock(shadowPage1)
	if transcribed.Attrs["status"] != string(domain.BlockStatusError) || len(transcribed.Elements(fakePageTranscript)) != 1 || bare.Attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("a transcribed page is held as %v", transcribed.Attrs)
	}
	if page, _ := nb.Page(shadowPage2); page.Attrs["name"] != nil {
		t.Errorf("filling the steady attrs reached the notebook: %v", page.Attrs)
	}
	if shadow.UUID() != shadowNotebookUUID || shadow.Name() != "Ideas" || shadow.Summary() != "About kitchens." ||
		shadow.Meta().Title() != "Ideas" || shadow.Meta()["uuid"] != shadowNotebookUUID || shadow.Version() != nb.Version() {
		t.Errorf("holds %s called %q about %q, meta %v, version %d", shadow.UUID(), shadow.Name(), shadow.Summary(), shadow.Meta(), shadow.Version())
	}
}

// A transcript's block is found in the page that holds it, as text a client
// cannot write, and a job on it is shown the notebook as a NotebookView: its
// pages, and every block they hold by id, its name and summary, nothing as a
// whole, no conversation and no batch but itself, as a copy a later change does
// not reach.
func TestShadowNotebook_ATranscriptsBlockAndItsJob(t *testing.T) {
	rig := newNotebookRig(t)
	shadow := NewShadowNotebook(rig.notebook(nil), rig.registry)
	if holder, ok := shadow.SnapshotHolder(shadowWords); !ok || holder.ID != shadowPage1 {
		t.Errorf("the holder of a transcript's block is %v, %v", holder.ID, ok)
	}
	if places := shadow.TextPlaces(); len(places) != 1 || places[0] != (TextPlace{ID: shadowWords, Root: shadowPage1}) {
		t.Errorf("text places = %+v", places)
	}

	if _, _, ok := shadow.SnapshotForJob("not-held"); ok {
		t.Error("a block the notebook does not hold was snapshotted")
	}
	snap, view, ok := shadow.SnapshotForJob(shadowWords)
	if !ok || snap.ID != shadowWords || snap.Content() != "tiles" {
		t.Fatalf("SnapshotForJob = %+v, %v", snap, ok)
	}
	shadow.PatchBlock(domain.SieveBlock{ID: shadowPage2, Attrs: map[string]interface{}{"status": string(domain.BlockStatusDispatched)}})
	nv, ok := view.(NotebookView)
	if !ok || nv.Name != "Ideas" || nv.Summary != "About kitchens." || view.Container() != shadowNotebookUUID {
		t.Fatalf("view = %+v", view)
	}
	if page, ok := view.Block(shadowPage2); !ok || page.Attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("the view's page 2 is %v, %v: it saw a later change", page.Attrs, ok)
	}
	if words, ok := view.Block(shadowWords); !ok || words.Content() != "tiles" {
		t.Errorf("Block(%q) = %+v, %v; want the transcript's block", shadowWords, words, ok)
	}
	if _, ok := view.Block(""); ok {
		t.Error(`Block("") was found`)
	}
	if earlier, conversation := view.ConversationBefore(shadowPage2); earlier != nil || conversation {
		t.Errorf("ConversationBefore = %v, %v", earlier, conversation)
	}
	if batch := view.Batch(shadowPage2); !slices.Equal(batch, []string{shadowPage2}) {
		t.Errorf("Batch = %v", batch)
	}
	if ctx := view.WholeContext(nil); !ctx.IsEmpty() {
		t.Errorf("the whole notebook says %+v", ctx)
	}
	if got, want := view.AddressOf(shadowPage1), domain.NewLeafAddress(shadowNotebookUUID, shadowPage1); !got.Equal(want) {
		t.Errorf("AddressOf = %v", got)
	}
}

// A job's writes to the pages are held as the client is told them and kept,
// in order, until they are stored: a notebook adopted meanwhile has them laid
// over it, so a claim is never undone and nothing is told of them again; the
// edit Unstored answers makes them on the notebook as stored, a page's own and
// its element's alike, dropping one for a page it no longer holds; and Stored
// forgets those stored. A page whose job runs is not queued again.
func TestShadowNotebook_KeepsItsJobsWritesUntilStored(t *testing.T) {
	rig := newNotebookRig(t)
	shadow := NewShadowNotebook(rig.notebook(nil), rig.registry)
	if err := shadow.Requeue(shadowPage2); err != nil {
		t.Fatal(err)
	}
	if _, ok := shadow.TryDispatch(shadowPage2, "job", time.Now()); !ok {
		t.Fatal("a queued page was not claimed")
	}
	if err := shadow.Requeue(shadowPage2); err == nil {
		t.Error("a page whose job runs was queued again")
	}
	if err := shadow.Requeue(shadowPage3); err == nil {
		t.Error("a page the notebook does not hold was queued")
	}
	shadow.PatchBlock(domain.SieveBlock{ID: shadowWords, Attrs: map[string]interface{}{"content": "grout"}})
	shadow.PatchBlock(domain.SieveBlock{ID: shadowPage1}, "error")
	if page, _ := shadow.SnapshotBlock(shadowPage1); page.Attrs["error"] != "" {
		t.Errorf("a page's error deleted is held as %v", page.Attrs["error"])
	}

	changes, err := shadow.Adopt(rig.notebook(nil))
	if err != nil || len(changes) != 0 {
		t.Errorf("adopting the notebook as stored told %v, %v", changes, err)
	}
	if page, _ := shadow.SnapshotBlock(shadowPage2); page.Status() != domain.BlockStatusDispatched {
		t.Errorf("a claim was undone by an adoption: %v", page.Attrs)
	}

	edit, writes := shadow.Unstored()
	if writes != 4 {
		t.Fatalf("%d writes kept, want 4", writes)
	}
	stored := rig.notebook(func(r notebookRig, _ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
		return append(pages, r.page(shadowPage3))
	})
	edit(stored)
	page1, _ := stored.Page(shadowPage1)
	page2, _ := stored.Page(shadowPage2)
	page3, _ := stored.Page(shadowPage3)
	if words := page1.Elements(fakePageTranscript); len(words) != 1 || words[0].Content() != "grout" || page1.Attrs["error"] != nil {
		t.Errorf("page 1 stored as %v", page1.Attrs)
	}
	if page2.Status() != domain.BlockStatusDispatched || page2.StringAttr("createdAt") == "" || page2.Attrs["error"] != "" {
		t.Errorf("page 2 stored as %v", page2.Attrs)
	}
	if page3.Status() != "" {
		t.Errorf("a page no write named was written: %v", page3.Attrs)
	}

	shadow.UpdateJobs(0, nil)
	shadow.Stored(writes)
	if _, left := shadow.Unstored(); left != 1 {
		t.Errorf("%d writes kept after storing 4 of 5, want 1", left)
	}
	reset := rig.notebook(nil)
	edit, _ = shadow.Unstored()
	edit(reset)
	if page, _ := reset.Page(shadowPage2); page.Status() != domain.BlockStatusPending {
		t.Errorf("a stuck page's reset stored as %v", page.Attrs)
	}
}

// A notebook's pages are migrated as it is held, every page keeping the id the
// tablet gave it: a block a page holds whose id a page holds is re-identified, and the change is kept to be stored as a job's write
// is; a notebook with nothing to migrate keeps nothing to store.
func TestShadowNotebook_MigratesItsPagesOnLoad(t *testing.T) {
	for _, tc := range []struct {
		name    string
		edit    notebookEdit
		pages   []string
		renewed bool // whether page 1's transcript block is re-identified
	}{
		{"nothing to migrate", nil, []string{shadowPage1, shadowPage2}, false},
		{"a page's block holds another page's id", func(_ notebookRig, _ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			pages[0].Elements(fakePageTranscript)[0].Reidentify(shadowPage2)
			return pages
		}, []string{shadowPage1, shadowPage2}, true},
		{"a page's block holds its own page's id", func(_ notebookRig, _ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			pages[0].Elements(fakePageTranscript)[0].Reidentify(shadowPage1)
			return pages
		}, []string{shadowPage1, shadowPage2}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newNotebookRig(t)
			shadow := NewShadowNotebook(rig.notebook(tc.edit), rig.registry)

			if got := shadow.BlockIDs(); !slices.Equal(got, tc.pages) {
				t.Errorf("pages = %v, want %v", got, tc.pages)
			}
			page1, _ := shadow.SnapshotBlock(shadowPage1)
			words := page1.Elements(fakePageTranscript)[0]
			if renewed := words.ID != shadowWords && words.ID != shadowPage1 && words.ID != shadowPage2; renewed != tc.renewed || words.Attrs["id"] != words.ID {
				t.Errorf("page 1's transcript block is %q (attrs %v), want renewed %v", words.ID, words.Attrs["id"], tc.renewed)
			}
			edit, writes := shadow.Unstored()
			if (writes > 0) != tc.renewed {
				t.Fatalf("%d writes kept to store", writes)
			}
			stored := rig.notebook(tc.edit)
			edit(stored)
			if page, _ := stored.Page(shadowPage1); page.Elements(fakePageTranscript)[0].ID != words.ID {
				t.Errorf("page 1 stored as %v, want its transcript block %s", page.Attrs, words.ID)
			}
		})
	}
}

// A notebook's jobs are brought up to date by resetting its stuck pages alone:
// an element of a page out of date is not armed, since only a page's job runs,
// and a page left PENDING is not due, since its transcription runs when it is
// asked for.
func TestShadowNotebook_UpdateJobsResetsOnlyItsStuckPages(t *testing.T) {
	rig := newNotebookRig(t)
	const drawn = "0197b1f4-5555-7000-8000-00000000eeee"
	shadow := NewShadowNotebook(rig.notebook(func(_ notebookRig, _ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
		pages[0].Attrs["status"] = string(domain.BlockStatusPending)
		pages[0].Attrs[fakePageTranscript] = []interface{}{map[string]interface{}{"kind": fakeDatedKind,
			"attrs": map[string]interface{}{"id": drawn, "status": string(domain.BlockStatusComplete), fakeDatedAttr: "then"}}}
		pages[1].Attrs["status"] = string(domain.BlockStatusDispatched)
		return pages
	}), rig.registry)
	if due := shadow.UpdateJobs(0, nil); !slices.Equal(due, []string{shadowPage2}) {
		t.Errorf("due = %v, want only the stuck page", due)
	}
	if el, _ := shadow.SnapshotBlock(drawn); el.Status() != domain.BlockStatusComplete {
		t.Errorf("an out-of-date element of a page was armed: %v", el.Attrs)
	}
}
