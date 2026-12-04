package services_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"sieve/ident"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// newTestNotebooks builds the notebook service over a temporary store and the
// real codec.
func newTestNotebooks(t *testing.T) (*services.NotebookService, *filestore.FileStore) {
	t.Helper()
	st := newTestStore(t)
	return notebooksOver(t, st), st
}

// notebooksOver is the notebook service over st and the real codec.
func notebooksOver(t *testing.T, st *filestore.FileStore) *services.NotebookService {
	t.Helper()
	notebooks, err := services.NewNotebookService(st, block.NewNotebookCodec())
	if err != nil {
		t.Fatalf("NewNotebookService: %v", err)
	}
	return notebooks
}

// notebookFacts are the facts of a notebook titled title, from companion's note,
// with the note properties props (none when nil), as its tablet's header gives them.
func notebookFacts(title, companion string, props map[string]interface{}) func(uuid string) map[string]interface{} {
	return func(uuid string) map[string]interface{} {
		note := map[string]interface{}{"created": "2023-11-14T22:13:20Z", "pageAspect": 0.75, "template": nil}
		if props != nil {
			note["properties"] = props
		}
		return map[string]interface{}{
			"title": title, "note": note, "note_companion": companion, "note_source_id": "019a0000-0000-7000-8000-0000000000a0",
			"note_synced_seq": 0, "note_device": map[string]interface{}{"id": "device-id", "name": "Note Air 2"},
			"source": domain.NewLeafAddress(uuid, "strokes.jsonl").String(),
		}
	}
}

// notebookPage is a page entry with a fresh id and bounds.
func notebookPage(bounds string) domain.SieveBlock {
	id := ident.New()
	return domain.SieveBlock{ID: id, Kind: domain.PageKind, Attrs: map[string]interface{}{"id": id, "bounds": bounds, "template": nil}}
}

// contentFile is the content file of notebook uuid as it is on disk.
func contentFile(t *testing.T, st *filestore.FileStore, uuid string) string {
	t.Helper()
	dir, _ := st.DocDirByUUID(uuid)
	raw, err := os.ReadFile(filepath.Join(dir, uuid+".block"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// A notebook is born in domain.DigitalInk with no pages, its facts' id its uuid
// and its face in its .meta; it is saved with its pages and keeps no history; a
// fresh store reads it, its pages in order and its assets; and Delete takes all
// of it.
func TestNotebookService_CreateSaveLoadDelete(t *testing.T) {
	notebooks, st := newTestNotebooks(t)

	nb, err := notebooks.Create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	uuid := nb.UUID()
	if !ident.Valid(uuid) || nb.Facts()["id"] != uuid || len(nb.Pages()) != 0 || nb.Name() != "Ideas" {
		t.Fatalf("created %s: facts %v, pages %v, called %q", uuid, nb.Facts(), nb.Pages(), nb.Name())
	}
	meta := nb.Storable().Meta()
	if meta[store.MetaKeyKind] != domain.NotebookKind || meta["note_title"] != "Ideas" || meta["note_pages"] != "0" || meta["note_synced_seq"] != "0" {
		t.Errorf("created with .meta %v", meta)
	}
	if body := contentFile(t, st, uuid); !strings.HasPrefix(body, "kind: digital-note\nid: "+uuid+"\n") || !strings.Contains(body, "pages: []") {
		t.Errorf("created as\n%s", body)
	}
	dir, _ := st.DocDirByUUID(uuid)
	if rel, _ := filepath.Rel(st.Root(), dir); !strings.HasPrefix(rel, domain.DigitalInk.Key+string(filepath.Separator)) {
		t.Errorf("notebook lives at %s, want under %s", rel, domain.DigitalInk.Key)
	}

	first, board := notebookPage("fixed"), notebookPage(domain.PageBoundsUnbounded)
	nb.Rebuild(nb.Facts(), []domain.SieveBlock{first, board})
	saved, err := notebooks.Save(nb)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.Version() != nb.Version()+1 || saved.Storable().Meta()["note_pages"] != "2" || saved.Storable().Meta()["note_whiteboard"] != "true" {
		t.Errorf("saved at version %d with .meta %v", saved.Version(), saved.Storable().Meta())
	}
	if _, err := notebooks.Save(nb); !errors.Is(err, store.ErrStaleStorable) {
		t.Errorf("Save of the stale notebook: %v, want ErrStaleStorable", err)
	}
	if _, err := notebooks.SaveAsset(saved, "page.png", []byte("png")); err != nil {
		t.Fatalf("SaveAsset: %v", err)
	}
	for range 2 {
		if _, err := notebooks.AppendAsset(saved, "strokes.jsonl", []byte("{}\n")); err != nil {
			t.Fatalf("AppendAsset: %v", err)
		}
	}

	reopened := notebooksOver(t, reopenedStore(t, st))
	loaded, err := reopened.Load(uuid)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if pages := loaded.Pages(); len(pages) != 2 || pages[0].ID != first.ID || pages[1].ID != board.ID {
		t.Fatalf("pages = %v, want the two in order", pages)
	}
	if len(loaded.Assets()) != 2 {
		t.Errorf("assets = %v", loaded.Assets())
	}
	if log, err := reopened.LoadAsset(loaded, "strokes.jsonl"); err != nil || string(log.Body()) != "{}\n{}\n" {
		t.Errorf("LoadAsset = %v, %v", log, err)
	}
	if err := reopened.DeleteAsset(loaded, "page.png"); err != nil {
		t.Fatalf("DeleteAsset: %v", err)
	}
	if again, _ := reopened.Load(uuid); len(again.Assets()) != 1 || again.Version() != saved.Version() {
		t.Errorf("after DeleteAsset: assets %v at version %d", again.Assets(), again.Version())
	}
	if _, err := os.Stat(filepath.Join(dir, ".history")); !os.IsNotExist(err) {
		t.Errorf("a notebook has a .history directory: %v", err)
	}

	if err := reopened.Delete(loaded); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := reopened.Load(uuid); !errors.Is(err, domain.ErrNotNotebook) {
		t.Errorf("Load after Delete: %v, want ErrNotNotebook", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("directory survives Delete: %v", err)
	}
}

// Anything that is not a notebook is domain.ErrNotNotebook to every door that
// names one by uuid; a notebook whose body will not parse is another error; and
// a save the format refuses writes nothing.
func TestNotebookService_RefusesWhatItDoesNotOwn(t *testing.T) {
	notebooks, st := newTestNotebooks(t)
	chat, err := chatsOver(t, st).Create("")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PrepareCategory(domain.Blocks); err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateTyped(domain.Blocks, ident.New(), store.TypeBlock, map[string]string{store.MetaKeyKind: "test-sticky"}, []byte("kind: test-sticky\n"))
	if err != nil {
		t.Fatal(err)
	}
	for name, uuid := range map[string]string{"nothing": missingUUID, "a chat": chat.UUID(), "a block of another kind": other.Key()} {
		for door, call := range map[string]func() error{
			"Load":     func() error { _, err := notebooks.Load(uuid); return err },
			"Update":   func() error { _, err := notebooks.Update(uuid, func(*domain.Notebook) {}); return err },
			"SaveMeta": func() error { _, err := notebooks.SaveMeta(uuid, func(domain.DocumentMeta) {}); return err },
			"Describe": func() error { _, err := notebooks.Describe(uuid, domain.NoteMetadata{}, 1); return err },
			"Rename":   func() error { _, err := notebooks.Rename(uuid, "x"); return err },
			"MarkSent": func() error { _, err := notebooks.MarkSent(uuid, 1); return err },
		} {
			if err := call(); !errors.Is(err, domain.ErrNotNotebook) {
				t.Errorf("%s of %s: %v, want ErrNotNotebook", door, name, err)
			}
		}
	}

	nb, err := notebooks.Create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatal(err)
	}
	before := contentFile(t, st, nb.UUID())
	nb.Rebuild(nb.Facts(), []domain.SieveBlock{{ID: ident.New(), Kind: block.KindProse}})
	if _, err := notebooks.Save(nb); err == nil {
		t.Error("Save of a page that is not of the page kind succeeded")
	}
	if contentFile(t, st, nb.UUID()) != before {
		t.Error("a refused save wrote")
	}

	dir, _ := st.DocDirByUUID(nb.UUID())
	if err := os.WriteFile(filepath.Join(dir, nb.UUID()+".block"), []byte("a: [unclosed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := notebooksOver(t, reopenedStore(t, st)).Load(nb.UUID()); err == nil || errors.Is(err, domain.ErrNotNotebook) {
		t.Errorf("a broken body: err = %v, want a parse error and not ErrNotNotebook", err)
	}
}

// SaveMeta writes .meta alone: the version, the body and the files kept beside
// the notebook stay as they were, and the face and keys it was not asked to
// change are kept; a Save of a notebook
// loaded before it keeps what it wrote while laying its own face over. The
// listener hears each Save and SaveMeta, and a SaveMeta that fails tells it
// nothing.
func TestNotebookService_SaveMetaWritesTheMetaAloneAndSaveKeepsIt(t *testing.T) {
	notebooks, st := newTestNotebooks(t)
	heard := &refreshes{}
	notebooks.SetChangeListener(heard)
	nb, err := notebooks.Create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatal(err)
	}
	if nb, err = notebooks.Save(nb); err != nil {
		t.Fatal(err)
	}
	if _, err := notebooks.SaveAsset(nb, "strokes.jsonl", []byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	before := contentFile(t, st, nb.UUID())
	named, err := notebooks.SaveMeta(nb.UUID(), func(m domain.DocumentMeta) {
		m.SetDisplayName("Kitchen extension")
		m.All()["foreign"] = "kept"
	})
	if err != nil {
		t.Fatalf("SaveMeta: %v", err)
	}
	if strings.Join(heard.uuids, " ") != nb.UUID()+" "+nb.UUID() {
		t.Errorf("the listener heard %v after a Save and a SaveMeta", heard.uuids)
	}
	if named.Version() != nb.Version() || contentFile(t, st, nb.UUID()) != before || named.Name() != "Kitchen extension" {
		t.Errorf("SaveMeta moved the version %d → %d or the body, or named it %q", nb.Version(), named.Version(), named.Name())
	}
	if _, err := notebooks.LoadAsset(named, "strokes.jsonl"); err != nil || len(named.Assets()) != 1 {
		t.Errorf("after SaveMeta the notebook keeps %d files, and its log reads %v", len(named.Assets()), err)
	}

	stale := nb
	stale.Rebuild(map[string]interface{}{"title": "Retitled", "note": map[string]interface{}{}}, stale.Pages())
	saved, err := notebooks.Save(stale)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	found, err := notebooksOver(t, reopenedStore(t, st)).Find(map[string]string{"note_title": "Retitled"})
	if err != nil {
		t.Fatal(err)
	}
	kept := found[saved.UUID()]
	if kept["display_name"] != "Kitchen extension" || kept["foreign"] != "kept" || kept["note_title"] != "Retitled" || kept[store.MetaKeyKind] != domain.NotebookKind {
		t.Errorf("after a Save of a notebook loaded before SaveMeta, .meta is %v", kept)
	}

	heard.uuids = nil
	if _, err := notebooks.SaveMeta(missingUUID, func(domain.DocumentMeta) {}); !errors.Is(err, domain.ErrNotNotebook) || len(heard.uuids) != 0 {
		t.Errorf("SaveMeta of no notebook: %v, told %v", err, heard.uuids)
	}
}

// Update starts from what is stored, so concurrent Updates and SaveMetas lose
// nothing; an Update that changes no byte writes nothing and tells nobody, and
// one that does moves the version, lays its face and is heard.
func TestNotebookService_UpdateStartsFromWhatIsStored(t *testing.T) {
	notebooks, st := newTestNotebooks(t)
	nb, err := notebooks.Create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatal(err)
	}
	const n = 8
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := notebooks.Update(nb.UUID(), func(nb *domain.Notebook) {
				facts := nb.Facts()
				facts[fmt.Sprintf("u%d", i)] = "set"
				nb.Rebuild(facts, nb.Entries())
			}); err != nil {
				t.Errorf("Update %d: %v", i, err)
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := notebooks.SaveMeta(nb.UUID(), func(m domain.DocumentMeta) { m.All()[fmt.Sprintf("m%d", i)] = "set" }); err != nil {
				t.Errorf("SaveMeta %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
	reloaded, err := notebooksOver(t, reopenedStore(t, st)).Load(nb.UUID())
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		if reloaded.Facts()[fmt.Sprintf("u%d", i)] != "set" || reloaded.Storable().Meta()[fmt.Sprintf("m%d", i)] != "set" {
			t.Fatalf("Update or SaveMeta %d was lost: facts %v, meta %v", i, reloaded.Facts(), reloaded.Storable().Meta())
		}
	}
	if reloaded.Version() != nb.Version()+n {
		t.Errorf("%d Updates moved the version %d → %d", n, nb.Version(), reloaded.Version())
	}

	heard := &refreshes{}
	notebooks.SetChangeListener(heard)
	page := notebookPage("fixed")
	same, err := notebooks.Update(nb.UUID(), func(nb *domain.Notebook) { nb.EditPage(page.ID, func(p *domain.SieveBlock) { p.Attrs["x"] = 1 }) })
	if err != nil {
		t.Fatal(err)
	}
	if same.Version() != reloaded.Version() || len(heard.uuids) != 0 {
		t.Errorf("an Update that changed nothing moved the version %d → %d or told %v", reloaded.Version(), same.Version(), heard.uuids)
	}
	changed, err := notebooks.Update(nb.UUID(), func(nb *domain.Notebook) { nb.Rebuild(nb.Facts(), []domain.SieveBlock{page}) })
	if err != nil {
		t.Fatal(err)
	}
	if changed.Version() != reloaded.Version()+1 || changed.Storable().Meta()["note_pages"] != "1" || len(heard.uuids) != 1 {
		t.Errorf("an Update gave version %d, .meta %v, told %v", changed.Version(), changed.Storable().Meta(), heard.uuids)
	}
	if _, err := notebooks.Update(nb.UUID(), func(nb *domain.Notebook) {
		nb.EditPage(page.ID, func(p *domain.SieveBlock) { p.Attrs["transcript_status"] = "ready" })
	}); err != nil {
		t.Fatal(err)
	}
	if again, _ := notebooks.Load(nb.UUID()); again.Pages()[0].Attrs["transcript_status"] != "ready" {
		t.Errorf("an edit of a page was not kept: %v", again.Pages()[0].Attrs)
	}
}

// A description is kept in .meta of the seq it is of, and is unsent until marked
// sent; a name given by hand is kept by a later description and unsent again,
// and a blank one hands naming back; a notebook its tablet names is never given
// a display_name by a description.
func TestNotebookService_DescribeRenameAndMarkSent(t *testing.T) {
	notebooks, _ := newTestNotebooks(t)
	kitchen := domain.NoteMetadata{Title: "Kitchen extension planning", Summary: "Tiles.", Keywords: []string{"tiles"}}
	nb, err := notebooks.Create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatal(err)
	}
	uuid := nb.UUID()
	type step struct {
		name  string
		write func() (*domain.Notebook, error)
		// called, title, seq, ok and unsent are what the notebook then answers.
		called, title string
		seq           uint32
		ok, unsent    bool
		by            domain.NamedBy
	}
	for _, s := range []step{
		{"described", func() (*domain.Notebook, error) { return notebooks.Describe(uuid, kitchen, 7) },
			kitchen.Title, kitchen.Title, 7, true, true, domain.NamedByNamer},
		{"sent", func() (*domain.Notebook, error) { return notebooks.MarkSent(uuid, 7) },
			kitchen.Title, kitchen.Title, 7, true, false, domain.NamedByNamer},
		{"named by hand", func() (*domain.Notebook, error) { return notebooks.Rename(uuid, " Mine ") },
			"Mine", "Mine", 7, true, true, domain.NamedByHand},
		{"described over the name", func() (*domain.Notebook, error) {
			return notebooks.Describe(uuid, domain.NoteMetadata{Title: "The AI's", Summary: "Revised."}, 9)
		}, "Mine", "Mine", 9, true, true, domain.NamedByHand},
		{"naming handed back", func() (*domain.Notebook, error) { return notebooks.Rename(uuid, "") },
			"Ideas", "", 0, false, false, domain.NamedByNamer},
		{"described again", func() (*domain.Notebook, error) { return notebooks.Describe(uuid, kitchen, 9) },
			kitchen.Title, kitchen.Title, 9, true, true, domain.NamedByNamer},
	} {
		got, err := s.write()
		if err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		d, seq, ok := got.Description()
		if got.Name() != s.called || d.Title != s.title || seq != s.seq || ok != s.ok || got.Unsent() != s.unsent || got.NamedBy() != s.by {
			t.Errorf("%s: called %q, %+v at %d (%t), unsent %t, by %q", s.name, got.Name(), d, seq, ok, got.Unsent(), got.NamedBy())
		}
	}

	diary, err := notebooks.Create(notebookFacts("November", "companion-identity", map[string]interface{}{"type": []interface{}{"diary"}}))
	if err != nil {
		t.Fatal(err)
	}
	if diary.NamedBy() != domain.NamedByTablet || diary.NamedBy().Renamable() {
		t.Errorf("a diary is named by %q", diary.NamedBy())
	}
	described, err := notebooks.Describe(diary.UUID(), kitchen, 7)
	if err != nil {
		t.Fatal(err)
	}
	if d, seq, ok := described.Description(); described.Name() != "November" || d.Title != "" || d.Summary != "Tiles." || seq != 7 || !ok || !described.Unsent() {
		t.Errorf("a described diary: called %q, %+v at %d (%t)", described.Name(), d, seq, ok)
	}
	if given := described.Storable().Meta()["display_name"]; given != "" && given != "null" {
		t.Errorf("a description gave a diary a display_name: %v", described.Storable().Meta())
	}
}

// Find answers from .meta alone, matching every field asked: a notebook whose
// body no longer parses is still found, one moved to the Library is found and
// still loads, and nothing that is not a notebook is.
func TestNotebookService_FindReadsTheFaceAlone(t *testing.T) {
	notebooks, st := newTestNotebooks(t)
	ours, err := notebooks.Create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := notebooks.Create(notebookFacts("Board", "another", nil))
	if err != nil {
		t.Fatal(err)
	}
	diary, err := notebooks.Create(notebookFacts("November", "companion-identity", map[string]interface{}{"type": []interface{}{"diary"}}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chatsOver(t, st).Create("Ideas"); err != nil {
		t.Fatal(err)
	}
	dir, _ := st.DocDirByUUID(ours.UUID())
	if err := os.WriteFile(filepath.Join(dir, ours.UUID()+".block"), []byte("a: [unclosed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Move(theirs.Storable(), domain.LibraryCategory); err != nil {
		t.Fatalf("Move: %v", err)
	}
	fresh := notebooksOver(t, reopenedStore(t, st))
	for _, tc := range []struct {
		name string
		face map[string]string
		want []string
	}{
		{"every notebook", nil, []string{ours.UUID(), theirs.UUID(), diary.UUID()}},
		{"this companion's", map[string]string{"note_companion": "companion-identity"}, []string{ours.UUID(), diary.UUID()}},
		{"a diary chunk", map[string]string{"note_type": "diary"}, []string{diary.UUID()}},
		{"by its tablet's title", map[string]string{"note_title": "Board"}, []string{theirs.UUID()}},
		{"nothing", map[string]string{"note_title": "Nowhere"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			found, err := fresh.Find(tc.face)
			if err != nil || len(found) != len(tc.want) {
				t.Fatalf("found %v, %v; want %v", found, err, tc.want)
			}
			for _, uuid := range tc.want {
				if found[uuid] == nil {
					t.Errorf("%s not found: %v", uuid, found)
				}
			}
		})
	}
	if found, _ := fresh.Find(nil); found[diary.UUID()].Called() != "November" {
		t.Errorf("a diary found as %v", found[diary.UUID()])
	}
	if moved, err := fresh.Load(theirs.UUID()); err != nil || moved.Title() != "Board" {
		t.Errorf("a notebook moved to the Library loads as %v, %v", moved, err)
	}
}
