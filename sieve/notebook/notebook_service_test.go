package notebook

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
	"sieve/sieve/ink"
	"sieve/sieve/ink/link"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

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

// Every write is published as it is: a create as created; a write of its
// pages as content changed, then saved, then its .meta, which holds their counts; a write of its
// facts alone, a description and a rename as its .meta; a delete as deleted; a save or an update
// that changes nothing as nothing.
func TestNotebookService_TellsEachWrite(t *testing.T) {
	update := func(edit func(*domain.Notebook)) func(t *testing.T, notebooks *notebookService, uuid string) {
		return func(t *testing.T, notebooks *notebookService, uuid string) {
			t.Helper()
			if _, err := notebooks.Update(uuid, edit); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name  string
		write func(t *testing.T, notebooks *notebookService, uuid string)
		want  []string
	}{
		{"created", func(t *testing.T, notebooks *notebookService, _ string) {
			createNotebook(t, notebooks, companionID, nil)
		},
			[]string{"created"}},
		{"saved unchanged", func(t *testing.T, notebooks *notebookService, uuid string) {
			nb, err := notebooks.Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := notebooks.save(nb); err != nil {
				t.Fatal(err)
			}
		}, nil},
		{"described", func(t *testing.T, notebooks *notebookService, uuid string) {
			if _, err := notebooks.writeDescription(uuid, domain.NoteMetadata{Title: "Kitchen"}, 3); err != nil {
				t.Fatal(err)
			}
		}, []string{"meta"}},
		{"a page synced in", update(func(nb *domain.Notebook) { nb.Rebuild([]domain.SieveBlock{notebookPage("fixed")}) }),
			[]string{"content", "meta"}},
		{"its facts alone", update(func(nb *domain.Notebook) { nb.SetSyncedSeq(5) }), []string{"meta"}},
		{"updated unchanged", update(func(*domain.Notebook) {}), nil},
		{"renamed", func(t *testing.T, notebooks *notebookService, uuid string) {
			if _, err := notebooks.Rename(uuid, "Kitchen"); err != nil {
				t.Fatal(err)
			}
		}, []string{"meta"}},
		{"deleted", func(t *testing.T, notebooks *notebookService, uuid string) {
			if err := notebooks.Delete(uuid); err != nil {
				t.Fatal(err)
			}
		}, []string{"deleted " + string(domain.NotebookKind)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			notebooks, _ := newTestNotebooks(t)
			uuid := createNotebook(t, notebooks, companionID, nil).UUID()
			told := &toldEvents{}
			notebooks.publishTo(told)
			tc.write(t, notebooks, uuid)
			if !slices.Equal(told.lines(), tc.want) {
				t.Errorf("told %q, want %q", told.lines(), tc.want)
			}
		})
	}
}

// A notebook is born in domain.DigitalInk with no pages and its facts in its
// .meta, its content file holding its empty list of pages alone; it is saved with
// its pages and keeps no history; a
// fresh store reads it, its pages in order and its assets; and Delete takes all
// of it.
func TestNotebookService_CreateSaveLoadDelete(t *testing.T) {
	notebooks, st := newTestNotebooks(t)

	nb, err := notebooks.create(notebookFacts("Ideas", "companion-identity", nil))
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
	saved, err := notebooks.save(nb)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.Version() != nb.Version()+1 || saved.Storable().Meta()["note_pages"] != "2" || saved.Storable().Meta()["note_whiteboard"] != "true" {
		t.Errorf("saved at version %d with .meta %v", saved.Version(), saved.Storable().Meta())
	}
	if _, err := notebooks.save(nb); !errors.Is(err, store.ErrStaleStorable) {
		t.Errorf("Save of the stale notebook: %v, want ErrStaleStorable", err)
	}
	if _, err := notebooks.saveAsset(saved, "page.png", []byte("png")); err != nil {
		t.Fatalf("SaveAsset: %v", err)
	}
	for range 2 {
		if _, err := notebooks.appendAsset(saved, "strokes.jsonl", []byte("{}\n")); err != nil {
			t.Fatalf("AppendAsset: %v", err)
		}
	}

	reopened := notebooksOver(t, reopenStore(t, st))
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
	if log, err := reopened.loadAsset(loaded, "strokes.jsonl"); err != nil || string(log.Body()) != "{}\n{}\n" {
		t.Errorf("LoadAsset = %v, %v", log, err)
	}
	if err := reopened.deleteAsset(loaded, "page.png"); err != nil {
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
	for name, uuid := range map[string]string{"nothing": ident.New(), "a chat": chat.UUID(), "a block of another kind": other.Key()} {
		for door, call := range map[string]func() error{
			"Load":             func() error { _, err := notebooks.Load(uuid); return err },
			"Update":           func() error { _, err := notebooks.Update(uuid, func(*domain.Notebook) {}); return err },
			"Describe":         func() error { _, err := notebooks.writeDescription(uuid, domain.NoteMetadata{}, 1); return err },
			"ClearDescription": func() error { return notebooks.clearDescription(uuid) },
			"Rename":           func() error { _, err := notebooks.Rename(uuid, "x"); return err },
			"MarkSent":         func() error { _, err := notebooks.markSent(uuid, 1); return err },
		} {
			if err := call(); !errors.Is(err, domain.ErrNotNotebook) {
				t.Errorf("%s of %s: %v, want ErrNotNotebook", door, name, err)
			}
		}
	}

	nb, err := notebooks.create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatal(err)
	}
	before := contentFile(t, st, nb.UUID())
	nb.Rebuild([]domain.SieveBlock{{ID: ident.New(), Kind: block.KindProse}})
	if _, err := notebooks.save(nb); err == nil {
		t.Error("Save of a page that is not of the page kind succeeded")
	}
	if contentFile(t, st, nb.UUID()) != before {
		t.Error("a refused save wrote")
	}

	dir, _ := st.DocDirByUUID(nb.UUID())
	if err := os.WriteFile(filepath.Join(dir, nb.UUID()+".notebook"), []byte("a: [unclosed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := notebooksOver(t, reopenStore(t, st)).Load(nb.UUID()); err == nil || errors.Is(err, domain.ErrNotNotebook) {
		t.Errorf("a broken body: err = %v, want a parse error and not ErrNotNotebook", err)
	}
}

// A .meta verb writes .meta alone: the version, the body and the files kept
// beside the notebook stay as they were, and the facts and keys it was not asked
// to change are kept; a Save of a notebook loaded before it keeps what it wrote
// while laying the facts it set over. Each Save is published as its content
// changed and each .meta verb as its .meta changed, and a .meta verb that fails publishes
// nothing.
func TestNotebookService_MetaVerbsWriteTheMetaAloneAndSaveKeepsIt(t *testing.T) {
	notebooks, st := newTestNotebooks(t)
	nb, err := notebooks.create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatal(err)
	}
	heard := &toldEvents{}
	notebooks.publishTo(heard)
	nb.SetSyncedSeq(1)
	if nb, err = notebooks.save(nb); err != nil {
		t.Fatal(err)
	}
	if len(heard.lines()) == 0 || heard.lines()[0] != "content" {
		t.Errorf("a Save told %v, want its content changed first", heard.lines())
	}
	if _, err := notebooks.saveAsset(nb, "strokes.jsonl", []byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	before := contentFile(t, st, nb.UUID())
	if _, err := notebooks.Rename(nb.UUID(), "Kitchen extension"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	named, err := notebooks.markSent(nb.UUID(), 7)
	if err != nil {
		t.Fatalf("MarkSent: %v", err)
	}
	if adopted := heard.take(); strings.Join(adopted, " ") != strings.Join([]string{nb.UUID(), nb.UUID(), nb.UUID(), nb.UUID()}, " ") {
		t.Errorf("the listeners heard %v after a Save, a Rename and a MarkSent", adopted)
	}
	if named.Version() != nb.Version() || contentFile(t, st, nb.UUID()) != before || named.Name() != "Kitchen extension" {
		t.Errorf("the .meta verbs moved the version %d → %d or the body, or named it %q", nb.Version(), named.Version(), named.Name())
	}
	if _, err := notebooks.loadAsset(named, "strokes.jsonl"); err != nil || len(named.Assets()) != 1 {
		t.Errorf("after the .meta verbs the notebook keeps %d files, and its log reads %v", len(named.Assets()), err)
	}

	stale := nb
	stale.SetFacts(map[string]string{"note_title": "Retitled"})
	saved, err := notebooks.save(stale)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	found, err := notebooksOver(t, reopenStore(t, st)).find(map[string]string{"note_title": "Retitled"})
	if err != nil {
		t.Fatal(err)
	}
	kept := found[saved.UUID()]
	if kept["display_name"] != "Kitchen extension" || kept[domain.MetaKeySentSeq] != "7" || kept["note_title"] != "Retitled" {
		t.Errorf("after a Save of a notebook loaded before the .meta verbs, .meta is %v", kept)
	}

	heard.take()
	if _, err := notebooks.markSent(ident.New(), 1); !errors.Is(err, domain.ErrNotNotebook) || len(heard.take()) != 0 {
		t.Errorf("MarkSent of no notebook: %v, told something", err)
	}
}

// Update starts from what is stored, so concurrent Updates and .meta verbs lose
// nothing: every Update's fact is kept, and so is the last of the MarkSents run
// one after another beside them.
func TestNotebookService_UpdateStartsFromWhatIsStored(t *testing.T) {
	notebooks, st := newTestNotebooks(t)
	nb, err := notebooks.create(notebookFacts("Ideas", "companion-identity", nil))
	if err != nil {
		t.Fatal(err)
	}
	const n = 8
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range n {
			if _, err := notebooks.markSent(nb.UUID(), uint32(i+1)); err != nil {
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
	reloaded, err := notebooksOver(t, reopenStore(t, st)).Load(nb.UUID())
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
				notebooks = notebooksOver(t, reopenStore(t, st))
			} else {
				nb, err := notebooks.create(notebookFacts("Ideas", "companion-identity", nil))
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
			heard := &toldEvents{}
			notebooks.publishTo(heard)
			updated, err := notebooks.Update(uuid, tc.edit)
			if err != nil {
				t.Fatal(err)
			}
			written := tc.content || tc.meta != nil
			if (contentFile(t, st, uuid) != body) != tc.content || (updated.Version() != before.Version()) != tc.moved || (len(heard.take()) > 0) != written {
				t.Errorf("content file written: %t, version %d → %d, told %v", contentFile(t, st, uuid) != body, before.Version(), updated.Version(), heard.lines())
			}
			if tc.content && !strings.HasPrefix(contentFile(t, st, uuid), "kind: digital-note\npages:") {
				t.Errorf("written as\n%s", contentFile(t, st, uuid))
			}
			stored, err := notebooksOver(t, reopenStore(t, st)).find(nil)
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
		write func(notebooks *notebookService, uuid string) (domain.Container, error)
		want  outcome
	}
	for _, tc := range []struct {
		name  string
		title string
		props map[string][]string
		steps []step
	}{
		{"named by the namer over a title with no mark", "Ideas", nil, []step{
			{"described", func(n *notebookService, u string) (domain.Container, error) {
				return n.writeDescription(u, kitchen, 7)
			},
				outcome{kitchen.Title, kitchen.Title, 7, true, true, domain.NamedByNamer}},
			{"sent", func(n *notebookService, u string) (domain.Container, error) { return n.markSent(u, 7) },
				outcome{kitchen.Title, kitchen.Title, 7, true, false, domain.NamedByNamer}},
			{"named by hand", func(n *notebookService, u string) (domain.Container, error) { return n.Rename(u, " Mine ") },
				outcome{"Mine", "Mine", 7, true, true, domain.NamedByHand}},
			{"described over the name", func(n *notebookService, u string) (domain.Container, error) {
				return n.writeDescription(u, domain.NoteMetadata{Title: "The AI's", Summary: "Revised."}, 9)
			}, outcome{"Mine", "Mine", 9, true, true, domain.NamedByHand}},
			{"naming handed back", func(n *notebookService, u string) (domain.Container, error) { return n.Rename(u, "") },
				outcome{"Ideas", "", 0, false, false, domain.NamedByNamer}},
			{"described again", func(n *notebookService, u string) (domain.Container, error) {
				return n.writeDescription(u, kitchen, 9)
			},
				outcome{kitchen.Title, kitchen.Title, 9, true, true, domain.NamedByNamer}},
		}},
		{"named by its tablet's title", "Ideas", map[string][]string{"named-by": {"user"}}, []step{
			{"described", func(n *notebookService, u string) (domain.Container, error) {
				return n.writeDescription(u, kitchen, 7)
			},
				outcome{"Ideas", "", 7, true, true, domain.NamedByTablet}},
			{"sent", func(n *notebookService, u string) (domain.Container, error) { return n.markSent(u, 7) },
				outcome{"Ideas", "", 7, true, false, domain.NamedByTablet}},
			{"named by hand", func(n *notebookService, u string) (domain.Container, error) { return n.Rename(u, " Mine ") },
				outcome{"Mine", "Mine", 7, true, true, domain.NamedByHand}},
			{"naming handed back", func(n *notebookService, u string) (domain.Container, error) { return n.Rename(u, "") },
				outcome{"Ideas", "", 0, false, false, domain.NamedByTablet}},
			{"described again", func(n *notebookService, u string) (domain.Container, error) {
				return n.writeDescription(u, kitchen, 9)
			},
				outcome{"Ideas", "", 9, true, true, domain.NamedByTablet}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nb, err := notebooks.create(notebookFacts(tc.title, "companion-identity", tc.props))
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

	diary, err := notebooks.create(notebookFacts("November", "companion-identity", map[string][]string{"type": {"diary"}}))
	if err != nil {
		t.Fatal(err)
	}
	if diary.NamedBy() != domain.NamedByTablet || diary.Renamable() {
		t.Errorf("a diary is named by %q", diary.NamedBy())
	}
	described, err := notebooks.writeDescription(diary.UUID(), kitchen, 7)
	if err != nil {
		t.Fatal(err)
	}
	if d, seq, ok := described.Description(); described.Name() != "November" || d.Title != "" || d.Summary != "Tiles." || seq != 7 || !ok || described.Unsent() {
		t.Errorf("a described diary: called %q, %+v at %d (%t, unsent %t)", described.Name(), d, seq, ok, described.Unsent())
	}
	if given := described.Storable().Meta()["display_name"]; given != "" && given != "null" {
		t.Errorf("a description gave a diary a display_name: %v", described.Storable().Meta())
	}
	if _, err := notebooks.Rename(diary.UUID(), "Mine"); err != ErrNotebookNamedByTablet {
		t.Errorf("renaming a diary: %v, want ErrNotebookNamedByTablet", err)
	}
	if _, err := notebooks.Rename(diary.UUID(), strings.Repeat("é", MaxNotebookNameBytes/2+1)); err != ErrNotebookNameTooLong {
		t.Errorf("a name past the tablet's limit: %v, want ErrNotebookNameTooLong", err)
	}
}

// fakeInk is the ink a notebook service syncs through in a unit test: it says of every note what
// offering and head say, lists every note when listed is set, and records as lines what it is asked.
// Anything else it is asked panics.
type fakeInk struct {
	ink.InkService
	offering ink.Offering
	head     uint32
	listed   bool
	asked    []string
}

func (f *fakeInk) Offering(companion string, _ link.ID) ink.Offering {
	f.asked = append(f.asked, "offering of "+companion)
	return f.offering
}

func (f *fakeInk) KnownHead(companion string, _ link.ID) (uint32, bool) {
	f.asked = append(f.asked, "head of "+companion)
	return f.head, f.offering == ink.Offered
}

func (f *fakeInk) SendMeta(companion string, m link.Meta) error {
	f.asked = append(f.asked, fmt.Sprintf("META to %s: %q %s at %d", companion, m.Title, m.NamedBy, m.AsOfSeq))
	return nil
}

func (f *fakeInk) Listed(companion string, note link.ID) (link.NoteEntry, bool) {
	f.asked = append(f.asked, "listing of "+companion)
	return link.NoteEntry{ID: note}, f.listed
}

// A rename sends the name to the tablet through ink when the tablet has offered the note on the
// link open now, and records it as sent; a delete asks ink what the tablet offers, and is refused,
// removing nothing, while the tablet offers the note or has not yet listed, as Deletion says first; a resync of a note the
// tablet does not list is ErrNotOffered. The service makes no notebook on request: a notebook is
// made on its tablet.
func TestNotebookService_RenamesDeletesAndResyncsThroughInk(t *testing.T) {
	for _, tc := range []struct {
		offering ink.Offering
		sent     bool
		deletion Deletion
	}{
		{ink.NotConnected, false, DeleteReturns},
		{ink.Unlisted, false, DeleteRefused},
		{ink.Offered, true, DeleteRefused},
		{ink.Withdrawn, false, DeleteLast},
	} {
		t.Run(fmt.Sprint(tc.offering), func(t *testing.T) {
			_, st := newTestNotebooks(t)
			tablets := &fakeInk{offering: tc.offering}
			notebooks := notebooksWired(t, st, syncWiring{tablets: tablets})
			nb, err := notebooks.create(notebookFacts("Ideas", companionID, nil))
			if err != nil {
				t.Fatal(err)
			}
			uuid := nb.UUID()
			if renamed, err := notebooks.Rename(uuid, "Mine"); err != nil || renamed.Name() != "Mine" {
				t.Fatalf("Rename = %v, %v", renamed, err)
			}
			want := []string{"head of " + companionID}
			if tc.sent {
				want = append(want, `META to `+companionID+`: "Mine" user at 0`)
			}
			if !slices.Equal(tablets.asked, want) {
				t.Errorf("a rename asked ink %q, want %q", tablets.asked, want)
			}
			if stored, err := notebooks.Load(uuid); err != nil || stored.NotebookMeta().Unsent() == tc.sent {
				t.Errorf("after the rename, unsent %v: %v", stored.NotebookMeta().Unsent(), err)
			}

			deleted := tc.deletion != DeleteRefused
			if means, err := notebooks.Deletion(uuid); means != tc.deletion || deleted != (err == nil) || (!deleted && err != ErrStillOffered) {
				t.Errorf("Deletion = %v, %v; want %v, refused as ErrStillOffered itself", means, err, tc.deletion)
			}
			tablets.asked = nil
			if err := notebooks.Resync(uuid); !errors.Is(err, ErrNotOffered) {
				t.Errorf("Resync of a note the tablet does not list: %v", err)
			}
			err = notebooks.Delete(uuid)
			if deleted != (err == nil) || (!deleted && !errors.Is(err, ErrStillOffered)) {
				t.Errorf("Delete: %v", err)
			}
			if _, err := notebooks.Load(uuid); errors.Is(err, domain.ErrNotNotebook) != deleted {
				t.Errorf("after Delete: %v", err)
			}
			if want := []string{"listing of " + companionID, "offering of " + companionID}; !slices.Equal(tablets.asked, want) {
				t.Errorf("a resync and a delete asked ink %q, want %q", tablets.asked, want)
			}
			if made, err := notebooks.New(domain.NotebookKind); !errors.Is(err, services.ErrNotMadeHere) || made != nil {
				t.Errorf("New = %v, %v; want nothing and ErrNotMadeHere", made, err)
			}
		})
	}
}
