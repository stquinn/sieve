package services_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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

// notebookFacts are the facts, as .meta values, of a notebook titled title, from
// companion's note, with the note properties props, as its tablet's header gives
// them.
func notebookFacts(title, companion string, props map[string][]string) func(uuid string) map[string]string {
	return func(uuid string) map[string]string {
		return domain.NotebookFacts{Title: title, Created: "2023-11-14T22:13:20Z", PageAspect: 0.75, Properties: props,
			Device: domain.NotebookDevice{ID: "device-id", Name: "Note Air 2"}, Companion: companion,
			SourceID: "019a0000-0000-7000-8000-0000000000a0", Source: domain.NewLeafAddress(uuid, "strokes.jsonl").String()}.Meta()
	}
}

// legacyNotebook stores, in domain.DigitalInk, a notebook as one was stored before
// it had a type of its own: a store.TypeBlock storable whose content file is the
// legacy golden of that name, its facts beside its pages, and whose .meta is meta
// beside its uuid and kind. It is then retyped as start-up retypes it
// (filestore.FileStore.Retype), leaving its content in the older shape for the
// service to migrate; it returns its uuid.
func legacyNotebook(t *testing.T, st *filestore.FileStore, golden string, meta map[string]string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "block", "testdata", "notebooks", "legacy", golden+".block"))
	if err != nil {
		t.Fatal(err)
	}
	uuid := ident.New()
	stored := map[string]string{"uuid": uuid, store.MetaKeyKind: string(domain.NotebookKind)}
	for k, v := range meta {
		stored[k] = v
	}
	if err := st.PrepareCategory(domain.DigitalInk); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTyped(domain.DigitalInk, uuid, store.TypeBlock, stored,
		[]byte(strings.ReplaceAll(string(body), "019a0000-0000-7000-8000-0000000000f0", uuid))); err != nil {
		t.Fatal(err)
	}
	if st.Retype(domain.NotebookCategories, store.TypeBlock, string(domain.NotebookKind), store.TypeNotebook) != 1 {
		t.Fatalf("the notebook %s was not retyped", uuid)
	}
	return uuid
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
	raw, err := os.ReadFile(filepath.Join(dir, uuid+".notebook"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// A notebook is born in domain.DigitalInk with no pages and its facts in its
// .meta, its content file holding its empty list of pages alone; it is saved with
// its pages and keeps no history; a
// fresh store reads it, its pages in order and its assets; and Delete takes all
// of it.
func TestNotebookService_CreateSaveLoadDelete(t *testing.T) {
	notebooks, st := newTestNotebooks(t)

	nb, err := notebooks.Create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	uuid := nb.UUID()
	if !ident.Valid(uuid) || len(nb.Pages()) != 0 || nb.Name() != "Ideas" || nb.NotebookMeta().SourceAsset() != "sieve://"+uuid+"/strokes.jsonl" {
		t.Fatalf("created %s: meta %v, pages %v, called %q", uuid, nb.NotebookMeta(), nb.Pages(), nb.Name())
	}
	meta := nb.Storable().Meta()
	if _, kind := meta[store.MetaKeyKind]; kind || meta["type"] != store.TypeNotebook || meta["note_title"] != "Ideas" || meta["note_pages"] != "0" || meta["note_synced_seq"] != "0" ||
		meta["note_page_aspect"] != "0.75" || meta["note_device"] != "Note Air 2" {
		t.Errorf("created with .meta %v", meta)
	}
	if body := contentFile(t, st, uuid); body != "kind: digital-note\npages: []\n" {
		t.Errorf("created as\n%s", body)
	}
	dir, _ := st.DocDirByUUID(uuid)
	if rel, _ := filepath.Rel(st.Root(), dir); !strings.HasPrefix(rel, domain.DigitalInk.Key+string(filepath.Separator)) {
		t.Errorf("notebook lives at %s, want under %s", rel, domain.DigitalInk.Key)
	}

	first, board := notebookPage("fixed"), notebookPage(domain.PageBoundsUnbounded)
	nb.Rebuild([]domain.SieveBlock{first, board})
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

	if err := reopened.Delete(loaded.UUID()); err != nil {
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
	chat, err := chatsOver(t, st).New(domain.ChatKind)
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
	nb.Rebuild([]domain.SieveBlock{{ID: ident.New(), Kind: block.KindProse}})
	if _, err := notebooks.Save(nb); err == nil {
		t.Error("Save of a page that is not of the page kind succeeded")
	}
	if contentFile(t, st, nb.UUID()) != before {
		t.Error("a refused save wrote")
	}

	dir, _ := st.DocDirByUUID(nb.UUID())
	if err := os.WriteFile(filepath.Join(dir, nb.UUID()+".notebook"), []byte("a: [unclosed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := notebooksOver(t, reopenedStore(t, st)).Load(nb.UUID()); err == nil || errors.Is(err, domain.ErrNotNotebook) {
		t.Errorf("a broken body: err = %v, want a parse error and not ErrNotNotebook", err)
	}
}

// A .meta verb writes .meta alone: the version, the body and the files kept
// beside the notebook stay as they were, and the facts and keys it was not asked
// to change are kept; a Save of a notebook loaded before it keeps what it wrote
// while laying the facts it set over. The listener hears each Save and each
// .meta verb, and a .meta verb that fails tells it nothing.
func TestNotebookService_MetaVerbsWriteTheMetaAloneAndSaveKeepsIt(t *testing.T) {
	notebooks, st := newTestNotebooks(t)
	heard := &refreshes{}
	notebooks.SetChangeListener(heard)
	nb, err := notebooks.Create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatal(err)
	}
	nb.SetSyncedSeq(1)
	if nb, err = notebooks.Save(nb); err != nil {
		t.Fatal(err)
	}
	if _, err := notebooks.SaveAsset(nb, "strokes.jsonl", []byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	before := contentFile(t, st, nb.UUID())
	if _, err := notebooks.Rename(nb.UUID(), "Kitchen extension"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	named, err := notebooks.MarkSent(nb.UUID(), 7)
	if err != nil {
		t.Fatalf("MarkSent: %v", err)
	}
	if strings.Join(heard.uuids, " ") != strings.Repeat(nb.UUID()+" ", 2)+nb.UUID() {
		t.Errorf("the listener heard %v after a Save, a Rename and a MarkSent", heard.uuids)
	}
	if named.Version() != nb.Version() || contentFile(t, st, nb.UUID()) != before || named.Name() != "Kitchen extension" {
		t.Errorf("the .meta verbs moved the version %d → %d or the body, or named it %q", nb.Version(), named.Version(), named.Name())
	}
	if _, err := notebooks.LoadAsset(named, "strokes.jsonl"); err != nil || len(named.Assets()) != 1 {
		t.Errorf("after the .meta verbs the notebook keeps %d files, and its log reads %v", len(named.Assets()), err)
	}

	stale := nb
	stale.SetFacts(map[string]string{"note_title": "Retitled"})
	saved, err := notebooks.Save(stale)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	found, err := notebooksOver(t, reopenedStore(t, st)).Find(map[string]string{"note_title": "Retitled"})
	if err != nil {
		t.Fatal(err)
	}
	kept := found[saved.UUID()]
	if kept["display_name"] != "Kitchen extension" || kept[domain.MetaKeySentSeq] != "7" || kept["note_title"] != "Retitled" {
		t.Errorf("after a Save of a notebook loaded before the .meta verbs, .meta is %v", kept)
	}

	heard.uuids = nil
	if _, err := notebooks.MarkSent(missingUUID, 1); !errors.Is(err, domain.ErrNotNotebook) || len(heard.uuids) != 0 {
		t.Errorf("MarkSent of no notebook: %v, told %v", err, heard.uuids)
	}
}

// Update starts from what is stored, so concurrent Updates and .meta verbs lose
// nothing: every Update's fact is kept, and so is the last of the MarkSents run
// one after another beside them.
func TestNotebookService_UpdateStartsFromWhatIsStored(t *testing.T) {
	notebooks, st := newTestNotebooks(t)
	nb, err := notebooks.Create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatal(err)
	}
	const n = 8
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range n {
			if _, err := notebooks.MarkSent(nb.UUID(), uint32(i+1)); err != nil {
				t.Errorf("MarkSent %d: %v", i, err)
			}
		}
	}()
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := notebooks.Update(nb.UUID(), func(nb *domain.Notebook) {
				nb.Rebuild(append(nb.Entries(), notebookPage("fixed")))
				nb.SetFacts(map[string]string{fmt.Sprintf("u%d", i): "set"})
			}); err != nil {
				t.Errorf("Update %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
	reloaded, err := notebooksOver(t, reopenedStore(t, st)).Load(nb.UUID())
	if err != nil {
		t.Fatal(err)
	}
	meta := reloaded.Storable().Meta()
	for i := range n {
		if meta[fmt.Sprintf("u%d", i)] != "set" {
			t.Fatalf("Update %d was lost: meta %v", i, meta)
		}
	}
	if meta[domain.MetaKeySentSeq] != strconv.Itoa(n) {
		t.Errorf("the last MarkSent was lost: meta %v", meta)
	}
	if reloaded.Version() != nb.Version()+n || len(reloaded.Pages()) != n || reloaded.NotebookMeta().PageCount() != n {
		t.Errorf("%d Updates moved the version %d → %d and left %d pages", n, nb.Version(), reloaded.Version(), len(reloaded.Pages()))
	}
}

// An Update writes what its edit changed: nothing for an edit that changes
// nothing, telling nobody; the .meta alone for a fact, the content file and its
// version untouched; the content file with the .meta for a page, the version
// moved and the counts of its pages written with it; and for a notebook whose
// content file still holds its facts beside its pages, a fact writes the content
// file in the shape that holds its pages alone. Each write is heard.
func TestNotebookService_UpdateWritesWhatChanged(t *testing.T) {
	page := notebookPage(domain.PageBoundsUnbounded)
	for _, tc := range []struct {
		name string
		// legacy is the legacy golden the notebook is stored as; "" for one created.
		legacy string
		edit   func(*domain.Notebook)
		// content and moved are whether the content file is written and the version moves.
		content, moved bool
		// meta are keys the .meta then holds.
		meta map[string]string
	}{
		{"nothing", "", func(nb *domain.Notebook) { nb.EditPage(page.ID, func(p *domain.SieveBlock) { p.Attrs["x"] = 1 }) }, false, false, nil},
		{"a fact set to what it is", "", func(nb *domain.Notebook) { nb.SetFacts(map[string]string{"note_title": "Ideas"}) }, false, false, nil},
		{"a fact", "", func(nb *domain.Notebook) { nb.SetSyncedSeq(9) }, false, false, map[string]string{"note_synced_seq": "9", "note_pages": "0"}},
		{"a page", "", func(nb *domain.Notebook) { nb.Rebuild([]domain.SieveBlock{page}) }, true, true,
			map[string]string{"note_pages": "1", "note_whiteboard": "true", "note_synced_seq": "0"}},
		{"a fact of a notebook stored with its facts beside its pages", "named-page", func(nb *domain.Notebook) { nb.SetSyncedSeq(9) }, true, true,
			map[string]string{"note_synced_seq": "9", "note_title": "Ideas", "note_page_aspect": "0.75", "note_pages": "2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			notebooks, st := newTestNotebooks(t)
			uuid := ""
			if tc.legacy != "" {
				uuid = legacyNotebook(t, st, tc.legacy, nil)
				notebooks = notebooksOver(t, reopenedStore(t, st))
			} else {
				nb, err := notebooks.Create(notebookFacts("Ideas", "companion-identity", nil))
				if err != nil {
					t.Fatal(err)
				}
				uuid = nb.UUID()
			}
			before, err := notebooks.Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			body := contentFile(t, st, uuid)
			heard := &refreshes{}
			notebooks.SetChangeListener(heard)
			updated, err := notebooks.Update(uuid, tc.edit)
			if err != nil {
				t.Fatal(err)
			}
			written := tc.content || tc.meta != nil
			if (contentFile(t, st, uuid) != body) != tc.content || (updated.Version() != before.Version()) != tc.moved || (len(heard.uuids) == 1) != written {
				t.Errorf("content file written: %t, version %d → %d, told %v", contentFile(t, st, uuid) != body, before.Version(), updated.Version(), heard.uuids)
			}
			if tc.content && !strings.HasPrefix(contentFile(t, st, uuid), "kind: digital-note\npages:") {
				t.Errorf("written as\n%s", contentFile(t, st, uuid))
			}
			stored, err := notebooksOver(t, reopenedStore(t, st)).Find(nil)
			if err != nil {
				t.Fatal(err)
			}
			for k, v := range tc.meta {
				if stored[uuid][k] != v {
					t.Errorf(".meta %s = %q, want %q", k, stored[uuid][k], v)
				}
			}
		})
	}

}

// A description is kept in .meta of the seq it is of, and is unsent until marked
// sent; a name given by hand is kept by a later description and unsent again,
// and a blank one hands naming back, to the tablet's title when it marks it a
// person's; a notebook its tablet names, by a marked title or as a diary, is
// never given a display_name by a description, and a person may name it but a
// diary's. A title with no mark does not name the notebook.
func TestNotebookService_DescribeRenameAndMarkSent(t *testing.T) {
	notebooks, _ := newTestNotebooks(t)
	kitchen := domain.NoteMetadata{Title: "Kitchen extension planning", Summary: "Tiles.", Keywords: []string{"tiles"}}
	// outcome is what the notebook then answers: its name, the description's title,
	// seq, whether there is one, whether it is unsent and who names it.
	type outcome struct {
		called, title string
		seq           uint32
		ok, unsent    bool
		by            domain.NamedBy
	}
	// step is a write and what the notebook then answers.
	type step struct {
		name  string
		write func(notebooks *services.NotebookService, uuid string) (domain.Container, error)
		want  outcome
	}
	for _, tc := range []struct {
		name  string
		title string
		props map[string][]string
		steps []step
	}{
		{"named by the namer over a title with no mark", "Ideas", nil, []step{
			{"described", func(n *services.NotebookService, u string) (domain.Container, error) {
				return n.Describe(u, kitchen, 7)
			},
				outcome{kitchen.Title, kitchen.Title, 7, true, true, domain.NamedByNamer}},
			{"sent", func(n *services.NotebookService, u string) (domain.Container, error) { return n.MarkSent(u, 7) },
				outcome{kitchen.Title, kitchen.Title, 7, true, false, domain.NamedByNamer}},
			{"named by hand", func(n *services.NotebookService, u string) (domain.Container, error) { return n.Rename(u, " Mine ") },
				outcome{"Mine", "Mine", 7, true, true, domain.NamedByHand}},
			{"described over the name", func(n *services.NotebookService, u string) (domain.Container, error) {
				return n.Describe(u, domain.NoteMetadata{Title: "The AI's", Summary: "Revised."}, 9)
			}, outcome{"Mine", "Mine", 9, true, true, domain.NamedByHand}},
			{"naming handed back", func(n *services.NotebookService, u string) (domain.Container, error) { return n.Rename(u, "") },
				outcome{"Ideas", "", 0, false, false, domain.NamedByNamer}},
			{"described again", func(n *services.NotebookService, u string) (domain.Container, error) {
				return n.Describe(u, kitchen, 9)
			},
				outcome{kitchen.Title, kitchen.Title, 9, true, true, domain.NamedByNamer}},
		}},
		{"named by its tablet's title", "Ideas", map[string][]string{"named-by": {"user"}}, []step{
			{"described", func(n *services.NotebookService, u string) (domain.Container, error) {
				return n.Describe(u, kitchen, 7)
			},
				outcome{"Ideas", "", 7, true, true, domain.NamedByTablet}},
			{"sent", func(n *services.NotebookService, u string) (domain.Container, error) { return n.MarkSent(u, 7) },
				outcome{"Ideas", "", 7, true, false, domain.NamedByTablet}},
			{"named by hand", func(n *services.NotebookService, u string) (domain.Container, error) { return n.Rename(u, " Mine ") },
				outcome{"Mine", "Mine", 7, true, true, domain.NamedByHand}},
			{"naming handed back", func(n *services.NotebookService, u string) (domain.Container, error) { return n.Rename(u, "") },
				outcome{"Ideas", "", 0, false, false, domain.NamedByTablet}},
			{"described again", func(n *services.NotebookService, u string) (domain.Container, error) {
				return n.Describe(u, kitchen, 9)
			},
				outcome{"Ideas", "", 9, true, true, domain.NamedByTablet}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nb, err := notebooks.Create(notebookFacts(tc.title, "companion-identity", tc.props))
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range tc.steps {
				written, err := s.write(notebooks, nb.UUID())
				if err != nil {
					t.Fatalf("%s: %v", s.name, err)
				}
				got := written.(*domain.Notebook)
				d, seq, ok := got.Description()
				if have := (outcome{got.Name(), d.Title, seq, ok, got.Unsent(), got.NamedBy()}); have != s.want {
					t.Errorf("%s: %+v, want %+v", s.name, have, s.want)
				}
			}
		})
	}

	diary, err := notebooks.Create(notebookFacts("November", "companion-identity", map[string][]string{"type": {"diary"}}))
	if err != nil {
		t.Fatal(err)
	}
	if diary.NamedBy() != domain.NamedByTablet || diary.Renamable() {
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
	if _, err := notebooks.Rename(diary.UUID(), "Mine"); !errors.Is(err, services.ErrNotebookNamedByTablet) {
		t.Errorf("renaming a diary: %v, want ErrNotebookNamedByTablet", err)
	}
	if _, err := notebooks.Rename(diary.UUID(), strings.Repeat("é", services.MaxNotebookNameBytes/2+1)); !errors.Is(err, services.ErrNotebookNameTooLong) {
		t.Errorf("a name past the tablet's limit: %v, want ErrNotebookNameTooLong", err)
	}
}

// sessionsHeld is a services.NotebookSessions that records each write made through it as "rename
// uuid" or "delete uuid", and refuses every delete with refuse when it is set.
type sessionsHeld struct {
	made   []string
	refuse error
}

func (h *sessionsHeld) Rename(uuid string, write func() (*domain.Notebook, error)) (*domain.Notebook, error) {
	h.made = append(h.made, "rename "+uuid)
	return write()
}

func (h *sessionsHeld) Delete(uuid string, remove func() error) error {
	h.made = append(h.made, "delete "+uuid)
	if h.refuse != nil {
		return h.refuse
	}
	return remove()
}

// A rename and a delete are made through the sessions registered on the service, and a delete they
// refuse removes nothing. The service makes no notebook on request: a notebook is made on its
// tablet.
func TestNotebookService_RenamesAndDeletesThroughItsSessions(t *testing.T) {
	notebooks, _ := newTestNotebooks(t)
	sessions := &sessionsHeld{}
	notebooks.SetSessions(sessions)
	nb, err := notebooks.Create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatal(err)
	}
	uuid := nb.UUID()
	if renamed, err := notebooks.Rename(uuid, "Mine"); err != nil || renamed.Name() != "Mine" {
		t.Fatalf("Rename = %v, %v", renamed, err)
	}
	stillOffered := errors.New("still offered")
	sessions.refuse = stillOffered
	if err := notebooks.Delete(uuid); !errors.Is(err, stillOffered) {
		t.Fatalf("a refused Delete: %v", err)
	}
	if _, err := notebooks.Load(uuid); err != nil {
		t.Fatalf("after a refused Delete: %v", err)
	}
	sessions.refuse = nil
	if err := notebooks.Delete(uuid); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := notebooks.Load(uuid); !errors.Is(err, domain.ErrNotNotebook) {
		t.Errorf("after Delete: %v, want ErrNotNotebook", err)
	}
	if want := []string{"rename " + uuid, "delete " + uuid, "delete " + uuid}; !slices.Equal(sessions.made, want) {
		t.Errorf("made through the sessions %v, want %v", sessions.made, want)
	}
	if made, err := notebooks.New(domain.NotebookKind); !errors.Is(err, services.ErrNotMadeHere) || made != nil {
		t.Errorf("New = %v, %v; want nothing and ErrNotMadeHere", made, err)
	}
}

// A title from the tablet that is not blank, differs from the one stored and is
// marked a person's takes the name back from a person, whether the facts arrive
// through Save or Update; the same title again, a blank one, a cleared one and a
// title with no mark leave the name by hand.
func TestNotebookService_AChangedTabletTitleTakesTheNameBack(t *testing.T) {
	notebooks, _ := newTestNotebooks(t)
	for _, tc := range []struct {
		name     string
		was      bool // the stored title is marked a person's
		title    string
		marked   bool
		wantBy   domain.NamedBy
		wantName string
	}{
		{"a changed marked title", false, "Garden", true, domain.NamedByTablet, "Garden"},
		{"a changed title with no mark", false, "Garden", false, domain.NamedByHand, "Mine"},
		{"the mark of a title that came before it", false, "Ideas", true, domain.NamedByTablet, "Ideas"},
		{"the same marked title", true, "Ideas", true, domain.NamedByHand, "Mine"},
		{"a cleared title", false, "", true, domain.NamedByHand, "Mine"},
		{"a blank marked title", false, "  ", true, domain.NamedByHand, "Mine"},
	} {
		for _, route := range []string{"Save", "Update"} {
			t.Run(tc.name+" through "+route, func(t *testing.T) {
				titled := map[string][]string{"named-by": {"user"}}
				var held map[string][]string
				if tc.was {
					held = titled
				}
				nb, err := notebooks.Create(notebookFacts("Ideas", "companion-identity", held))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := notebooks.Rename(nb.UUID(), "Mine"); err != nil {
					t.Fatal(err)
				}
				var props map[string][]string
				if tc.marked {
					props = titled
				}
				facts := domain.NotebookFacts{Title: tc.title, Properties: props}.Meta()
				if route == "Save" {
					loaded, err := notebooks.Load(nb.UUID())
					if err != nil {
						t.Fatal(err)
					}
					loaded.SetFacts(facts)
					_, err = notebooks.Save(loaded)
					if err != nil {
						t.Fatal(err)
					}
				} else if _, err := notebooks.Update(nb.UUID(), func(n *domain.Notebook) { n.SetFacts(facts) }); err != nil {
					t.Fatal(err)
				}
				got, err := notebooks.Load(nb.UUID())
				if err != nil {
					t.Fatal(err)
				}
				if got.NamedBy() != tc.wantBy || got.Name() != tc.wantName || got.Title() != tc.title {
					t.Errorf("named by %q as %q, title %q; want %q as %q, title %q", got.NamedBy(), got.Name(), got.Title(), tc.wantBy, tc.wantName, tc.title)
				}
				if tc.wantBy == domain.NamedByTablet {
					if meta := got.Storable().Meta(); meta[domain.MetaKeyNamedBy] != "" || (meta["display_name"] != "" && meta["display_name"] != "null") {
						t.Errorf("the name by hand was left in .meta: %v", meta)
					}
				}
			})
		}
	}
}

// Find answers from .meta alone, matching every field asked: a notebook whose
// body no longer parses is still found, one moved to the Library is found and
// still loads, one whose content file holds its facts beside its pages is found
// by its .meta as stored, and nothing that is not a notebook is.
func TestNotebookService_FindReadsTheMetaAlone(t *testing.T) {
	notebooks, st := newTestNotebooks(t)
	ours, err := notebooks.Create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := notebooks.Create(notebookFacts("Board", "another", nil))
	if err != nil {
		t.Fatal(err)
	}
	diary, err := notebooks.Create(notebookFacts("November", "companion-identity", map[string][]string{"type": {"diary"}}))
	if err != nil {
		t.Fatal(err)
	}
	legacy := legacyNotebook(t, st, "pages", map[string]string{"note_companion": "companion-identity"})
	if _, err := chatsOver(t, st).New(domain.ChatKind); err != nil {
		t.Fatal(err)
	}
	dir, _ := st.DocDirByUUID(ours.UUID())
	if err := os.WriteFile(filepath.Join(dir, ours.UUID()+".notebook"), []byte("a: [unclosed\n"), 0o644); err != nil {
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
		{"every notebook", nil, []string{ours.UUID(), theirs.UUID(), diary.UUID(), legacy}},
		{"this companion's", map[string]string{"note_companion": "companion-identity"}, []string{ours.UUID(), diary.UUID(), legacy}},
		{"by a fact its content file holds", map[string]string{"note_title": "Ideas", "note_companion": "companion-identity"}, []string{ours.UUID()}},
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

// A notebook whose content file holds its facts beside its pages is read with
// them in its .meta, and one whose page holds its transcription's state in attrs
// of its own is read with it in the page's job status, the files on disk
// untouched; its next write stores it with its facts in its .meta and its pages
// alone in its content file; and MigrateStored writes each notebook still stored
// an old way once, content file and .meta together, never one already migrated,
// and goes past one it cannot read.
func TestNotebookService_MigratesANotebookStoredWithItsFactsBesideItsPages(t *testing.T) {
	notebooks, st := newTestNotebooks(t)
	written, err := notebooks.Create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatal(err)
	}
	transcribed, err := notebooks.Create(notebookFacts("Kitchen", "companion-identity", nil))
	if err != nil {
		t.Fatal(err)
	}
	failed := notebookPage("0 0 1 1")
	failed.Attrs["transcript_status"], failed.Attrs["transcript_error"] = "failed", "The model timed out."
	if _, err := notebooks.Update(transcribed.UUID(), func(nb *domain.Notebook) { nb.Rebuild([]domain.SieveBlock{failed}) }); err != nil {
		t.Fatal(err)
	}
	legacyPage := contentFile(t, st, transcribed.UUID())
	reread, err := notebooks.Load(transcribed.UUID())
	if err != nil {
		t.Fatal(err)
	}
	if page, ok := reread.Page(failed.ID); !ok || page.Attrs["status"] != "ERROR" ||
		page.Attrs["error"] != "The model timed out." || page.Attrs["transcript_status"] != nil || page.Attrs["transcript_error"] != nil {
		t.Errorf("a page holding its transcription's state is read as %v", page.Attrs)
	}
	if contentFile(t, st, transcribed.UUID()) != legacyPage {
		t.Error("a read wrote the page")
	}
	read := legacyNotebook(t, st, "diary", map[string]string{"display_name": "Mine", domain.MetaKeyNamedBy: "hand"})
	swept := legacyNotebook(t, st, "whiteboard", nil)
	broken := legacyNotebook(t, st, "empty", nil)
	dir, _ := st.DocDirByUUID(broken)
	if err := os.WriteFile(filepath.Join(dir, broken+".notebook"), []byte("a: [unclosed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	notebooks = notebooksOver(t, reopenedStore(t, st))

	body := contentFile(t, st, read)
	nb, err := notebooks.Load(read)
	if err != nil {
		t.Fatal(err)
	}
	meta := nb.NotebookMeta()
	if nb.Title() != "November" || nb.Name() != "Mine" || meta.PageAspect() != 0.75 || meta.Device().Model != "ONYX NoteAir2" ||
		meta.SourceAsset() != "sieve://"+read+"/strokes.jsonl" || meta.Template().ID != "ruled" || meta.Type() != "diary" || len(nb.Pages()) != 2 {
		t.Errorf("read as %v with %d pages", meta, len(nb.Pages()))
	}
	if found, _ := notebooks.Find(nil); contentFile(t, st, read) != body || found[read]["note_title"] != "" {
		t.Errorf("a read wrote: .meta %v", found[read])
	}

	if _, err := notebooks.Update(read, func(nb *domain.Notebook) {
		nb.EditPage(nb.Pages()[0].ID, func(p *domain.SieveBlock) { p.Attrs["status"] = "COMPLETE" })
	}); err != nil {
		t.Fatal(err)
	}
	found, err := notebooks.Find(nil)
	if err != nil {
		t.Fatal(err)
	}
	if after := contentFile(t, st, read); !strings.HasPrefix(after, "kind: digital-note\npages:") || strings.Contains(after, "title:") ||
		found[read]["note_title"] != "November" || found[read]["display_name"] != "Mine" || found[read]["note_page_aspect"] != "0.75" {
		t.Errorf("its next write stored\n%s\nwith .meta %v", after, found[read])
	}

	versions := map[string]int{}
	for _, uuid := range []string{written.UUID(), transcribed.UUID(), read, swept} {
		nb, err := notebooks.Load(uuid)
		if err != nil {
			t.Fatal(err)
		}
		versions[uuid] = nb.Version()
	}
	if migrated := notebooks.MigrateStored(); migrated != 2 {
		t.Errorf("MigrateStored migrated %d notebooks, want the two", migrated)
	}
	if migrated := notebooks.MigrateStored(); migrated != 0 {
		t.Errorf("MigrateStored again migrated %d notebooks", migrated)
	}
	fresh := notebooksOver(t, reopenedStore(t, st))
	found, err = fresh.Find(nil)
	if err != nil {
		t.Fatal(err)
	}
	for uuid, moved := range map[string]int{written.UUID(): 0, transcribed.UUID(): 1, read: 0, swept: 1} {
		nb, err := fresh.Load(uuid)
		if err != nil {
			t.Fatal(err)
		}
		if nb.Version() != versions[uuid]+moved {
			t.Errorf("%s: version %d → %d, want moved by %d", uuid, versions[uuid], nb.Version(), moved)
		}
	}
	if body := contentFile(t, st, transcribed.UUID()); strings.Contains(body, "transcript_") || !strings.Contains(body, "status: ERROR") {
		t.Errorf("a page holding its transcription's state swept as\n%s", body)
	}
	if body := contentFile(t, st, swept); !strings.HasPrefix(body, "kind: digital-note\npages:") || found[swept]["note_title"] != "Board" ||
		found[swept]["note_whiteboard"] != "true" || found[swept]["note_pages"] != "1" {
		t.Errorf("swept as\n%s\nwith .meta %v", body, found[swept])
	}
}
