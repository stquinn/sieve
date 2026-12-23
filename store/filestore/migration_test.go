package filestore_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"sieve/ident"
	"sieve/store"
	"sieve/store/filestore"
)

var (
	testBlocks = store.Category{Key: "blocks", DisplayName: "Blocks", MetaEnabled: true, Isolation: store.Shared}
	testInk    = store.Category{Key: "digitalink", DisplayName: "Digital Ink", MetaEnabled: true, Isolation: store.Shared, NoHistory: true}
)

// storedContainer is a block container as a migration finds it: {parent}/{uuid}/
// with its .meta, content file, a strokes log, a page image, a transcript and a
// snapshot.
type storedContainer struct {
	uuid, dir string
}

// containerFiles are the names writeContainer writes for the container uuid.
func containerFiles(uuid string) []string {
	return []string{".meta", uuid + ".block", "strokes.jsonl", "page-1-k.png", "transcript-1-k.json", ".history/" + uuid + ".1.block"}
}

// containerAssets are the asset keys writeContainer writes.
var containerAssets = []string{"strokes.jsonl", "page-1-k.png", "transcript-1-k.json"}

// writeContainer writes a container of kind into parent. metaJSON, when not
// empty, is written as the .meta in place of a valid one.
func writeContainer(t *testing.T, parent, kind, metaJSON string) storedContainer {
	t.Helper()
	uuid := ident.New()
	dir := filepath.Join(parent, uuid)
	if err := os.MkdirAll(filepath.Join(dir, ".history"), 0o755); err != nil {
		t.Fatal(err)
	}
	if metaJSON == "" {
		raw, err := json.Marshal(map[string]any{"uuid": uuid, "type": store.TypeBlock, "kind": kind, "version": 1})
		if err != nil {
			t.Fatal(err)
		}
		metaJSON = string(raw)
	}
	for _, name := range containerFiles(uuid) {
		body := "kind: " + kind + "\n"
		if name == ".meta" {
			body = metaJSON
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return storedContainer{uuid: uuid, dir: dir}
}

// writeLegacyContainer writes a container of kind into host's machine folder of
// Blocks, where an Isolated Blocks category held it.
func writeLegacyContainer(t *testing.T, root, host, kind, metaJSON string) storedContainer {
	t.Helper()
	return writeContainer(t, filepath.Join(root, host, testBlocks.Key), kind, metaJSON)
}

// assertWhole reports whether dir holds the files writeContainer wrote for c.
func assertWhole(t *testing.T, dir string, c storedContainer) {
	t.Helper()
	for _, name := range containerFiles(c.uuid) {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// assertTargetUntouched reports whether target still holds only the file
// plantTarget put there.
func assertTargetUntouched(t *testing.T, target string) {
	t.Helper()
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 1 || entries[0].Name() != "already-here" {
		t.Errorf("the existing target was changed: %v, %v", entries, err)
	}
}

// plantTarget makes target a directory that already holds a file.
func plantTarget(t *testing.T, target string) {
	t.Helper()
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "already-here"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeStoreFile writes body at the slash path rel under root.
func writeStoreFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// storeFiles is every file under root by its slash path, with its content.
func storeFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		rel, _ := filepath.Rel(root, path)
		files[filepath.ToSlash(rel)] = string(body)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// marker is the content of a library's .sieve file.
type marker struct {
	Version   int    `json:"version"`
	Migration string `json:"migration"`
	Name      string `json:"name"`
}

// assertMarker reports whether root's marker is want.
func assertMarker(t *testing.T, root string, want marker) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, ".sieve"))
	if err != nil {
		t.Errorf("the marker: %v", err)
		return
	}
	var got marker
	if err := json.Unmarshal(raw, &got); err != nil || got != want {
		t.Errorf("the marker is %+v, %v; want %+v", got, err, want)
	}
}

// migrateStore opens the library at root and runs its migrations over the
// library and the working copy.
func migrateStore(t *testing.T, root string) (*filestore.FileStore, error) {
	t.Helper()
	fs, err := filestore.NewFileStore(root, "testhost")
	if err != nil {
		t.Fatal(err)
	}
	return fs, fs.RunMigrationIfNeeded([]store.Category{testLibrary, testWorkingCopy})
}

// A library runs the migration steps above the version its marker records, and
// no others whatever files lie in it.
func TestRunMigrationIfNeeded(t *testing.T) {
	const (
		current     = `{"version": 2, "migration": "complete", "name": "Mine"}`
		interrupted = `{"version": 1, "migration": "partial", "name": "Mine"}`
		topID       = "11111111-1111-4111-8111-111111111111"
		subID       = "22222222-2222-4222-8222-222222222222"
	)
	writeOldLayout := func(t *testing.T, root string) {
		writeStoreFile(t, root, "store/Top.md", "---\nuuid: "+topID+"\n---\n![](store/.assets/Top-pic.png)\n")
		writeStoreFile(t, root, "store/.assets/Top-pic.png", "png")
		writeStoreFile(t, root, "store/.history/"+topID+".1.md", "earlier\n")
		writeStoreFile(t, root, "store/Folder/Sub.md", "---\nuuid: "+subID+"\n---\nsub\n")
	}
	assertMigrated := func(t *testing.T, fs *filestore.FileStore) {
		t.Helper()
		files := storeFiles(t, fs.Root())
		for rel, body := range map[string]string{
			"documents/Top/" + topID + ".md":            "![](store/Top/" + topID + "-pic.png)\n",
			"documents/Top/" + topID + "-pic.png":       "png",
			"documents/Top/.history/" + topID + ".1.md": "earlier\n",
			"documents/Folder/Sub/" + subID + ".md":     "sub\n",
		} {
			if got, ok := files[rel]; !ok || got != body {
				t.Errorf("%s holds %q (there: %v), want %q", rel, got, ok, body)
			}
		}
		for _, id := range []string{topID, subID} {
			if _, err := fs.LoadByUUID(id); err != nil {
				t.Errorf("LoadByUUID(%s): %v", id, err)
			}
		}
		listed, err := fs.List(testLibrary, "")
		if err != nil || len(listed) != 2 {
			t.Errorf("the library lists %d, %v; want the note and the folder", len(listed), err)
		}
	}

	t.Run("a stray .md in a current library migrates nothing", func(t *testing.T) {
		root := t.TempDir()
		writeStoreFile(t, root, ".sieve", current)
		buffer := mustCreate(t, openTestStore(t, root), testWorkingCopy, "buf-1", []byte("draft\n"))
		writeStoreFile(t, root, "documents/Mention Target.md", "by hand\n")
		before := storeFiles(t, root)

		fs, err := migrateStore(t, root)
		if err != nil {
			t.Fatal(err)
		}
		if after := storeFiles(t, root); !maps.Equal(before, after) {
			t.Errorf("the library changed:\n%v\nwas\n%v", after, before)
		}
		if _, err := fs.LoadByUUID(buffer.Key()); err != nil {
			t.Errorf("the buffer lost its uuid: %v", err)
		}
	})

	t.Run("an old-layout library with no marker reaches the last version", func(t *testing.T) {
		root := t.TempDir()
		writeOldLayout(t, root)
		fs, err := migrateStore(t, root)
		if err != nil {
			t.Fatal(err)
		}
		assertMigrated(t, fs)
		assertMarker(t, root, marker{Version: 2, Migration: "complete"})
	})

	t.Run("a new library is given its marker and nothing else", func(t *testing.T) {
		root := t.TempDir()
		if _, err := filestore.NewFileStore(root, "testhost"); err != nil {
			t.Fatal(err)
		}
		if files := storeFiles(t, root); len(files) != 0 {
			t.Errorf("opened but not migrated, it holds %v", files)
		}
		if _, err := migrateStore(t, root); err != nil {
			t.Fatal(err)
		}
		assertMarker(t, root, marker{Version: 2, Migration: "complete"})
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 {
			t.Errorf("the library holds %v, %v; want the marker alone", entries, err)
		}
	})

	t.Run("an interrupted step runs again over what it had done", func(t *testing.T) {
		root := t.TempDir()
		writeOldLayout(t, root)
		if _, err := migrateStore(t, root); err != nil {
			t.Fatal(err)
		}
		buffer := mustCreate(t, openTestStore(t, root), testWorkingCopy, "buf-1", []byte("draft\n"))
		writeStoreFile(t, root, "documents/Folder/Left.md", "left\n")
		writeStoreFile(t, root, ".sieve", interrupted)

		fs, err := migrateStore(t, root)
		if err != nil {
			t.Fatal(err)
		}
		assertMigrated(t, fs)
		assertMarker(t, root, marker{Version: 2, Migration: "complete", Name: "Mine"})
		if _, err := os.Stat(filepath.Join(root, "documents", "Folder", "Left", ".meta")); err != nil {
			t.Errorf("what was left of the step was not done: %v", err)
		}
		if _, err := fs.LoadByUUID(buffer.Key()); err != nil {
			t.Errorf("the buffer lost its uuid: %v", err)
		}
	})

	t.Run("a note that cannot be migrated holds back neither the library nor the rename", func(t *testing.T) {
		root := t.TempDir()
		writeOldLayout(t, root)
		// A file where the note's directory goes.
		writeStoreFile(t, root, "store/Top", "in the way")
		for _, open := range []string{"first", "second"} {
			fs, err := migrateStore(t, root)
			if err != nil {
				t.Fatalf("the %s open is refused: %v", open, err)
			}
			if _, err := fs.LoadByUUID(subID); err != nil {
				t.Errorf("the %s open does not read the other note: %v", open, err)
			}
			assertMarker(t, root, marker{Version: 1, Migration: "partial"})
			if files := storeFiles(t, root); files["documents/Top.md"] == "" {
				t.Errorf("after the %s open the note is not where it can be put right: %v", open, files)
			}
		}
		if err := os.Remove(filepath.Join(root, "documents", "Top")); err != nil {
			t.Fatal(err)
		}
		fs, err := migrateStore(t, root)
		if err != nil {
			t.Fatal(err)
		}
		assertMarker(t, root, marker{Version: 2, Migration: "complete"})
		if s, err := fs.LoadByUUID(topID); err != nil || len(s.Versions()) != 1 {
			t.Errorf("the note put right: %v, %v; want it with its snapshot", s, err)
		}
	})
}

// The library's notes are in documents or, when they cannot be put there, the
// library is refused and they are left where they were.
func TestRunMigrationIfNeeded_RenamesTheLibraryFolder(t *testing.T) {
	const note = "/Folder/Note/note.md"
	for _, tc := range []struct {
		name    string
		marker  string
		files   []string
		empty   string // a folder made with nothing in it
		refused bool
		held    string // the folder the note is in afterwards
	}{
		{"a version 1 library", `{"version":1,"migration":"complete"}`, []string{"store" + note}, "", false, "documents"},
		{"an empty documents gives way", `{"version":1,"migration":"complete"}`, []string{"store" + note}, "documents", false, "documents"},
		{"cut short before the rename", `{"version":2,"migration":"partial"}`, []string{"store" + note}, "", false, "documents"},
		{"cut short after the rename", `{"version":2,"migration":"partial"}`, []string{"documents" + note}, "", false, "documents"},
		{"an empty store left behind", `{"version":2,"migration":"complete"}`, []string{"documents" + note}, "store", false, "documents"},
		{"both hold something", `{"version":1,"migration":"complete"}`, []string{"store" + note, "documents/other"}, "", true, "store"},
		{"store filled again afterwards", `{"version":2,"migration":"complete"}`, []string{"store" + note, "documents/other"}, "", true, "store"},
		{"store put back by hand", `{"version":2,"migration":"complete"}`, []string{"store" + note}, "", true, "store"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeStoreFile(t, root, ".sieve", tc.marker)
			for _, rel := range tc.files {
				writeStoreFile(t, root, rel, rel)
			}
			if tc.empty != "" {
				if err := os.MkdirAll(filepath.Join(root, tc.empty), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			before := storeFiles(t, root)
			for _, open := range []string{"first", "second"} {
				_, err := migrateStore(t, root)
				if (err != nil) != tc.refused {
					t.Fatalf("the %s open: %v; want refused %v", open, err, tc.refused)
				}
				after := storeFiles(t, root)
				if after[tc.held+note] == "" || len(after) != len(before) {
					t.Errorf("after the %s open the library holds %v, want the note in %s and nothing lost", open, after, tc.held)
				}
				if tc.refused {
					continue
				}
				assertMarker(t, root, marker{Version: 2, Migration: "complete"})
			}
		})
	}

	t.Run("a rename that fails is refused, and done at the next open", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root may write anywhere")
		}
		root := t.TempDir()
		writeStoreFile(t, root, ".sieve", `{"version":2,"migration":"partial"}`)
		writeStoreFile(t, root, "store"+note, "note")
		// Nothing in a root that cannot be written can be renamed.
		if err := os.Chmod(root, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
		if _, err := migrateStore(t, root); err == nil {
			t.Error("the library is not refused")
		}
		if files := storeFiles(t, root); files["store"+note] != "note" {
			t.Errorf("the notes moved: %v", files)
		}
		if err := os.Chmod(root, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := migrateStore(t, root); err != nil {
			t.Fatal(err)
		}
		if files := storeFiles(t, root); files["documents"+note] != "note" {
			t.Errorf("the next open did not finish it: %v", files)
		}
	})
}

func TestMoveFromMachineFolder(t *testing.T) {
	t.Run("a fresh store moves nothing", func(t *testing.T) {
		fs := newTestStore(t)
		if moved := fs.MoveFromMachineFolder(testBlocks); moved != 0 {
			t.Errorf("moved %d", moved)
		}
		if _, err := os.Stat(filepath.Join(fs.Root(), "blocks")); !os.IsNotExist(err) {
			t.Errorf("the move created the category directory: %v", err)
		}
	})

	t.Run("containers move whole onto their kind's shelf, once", func(t *testing.T) {
		fs := newTestStore(t)
		notes := []storedContainer{
			writeLegacyContainer(t, fs.Root(), "testhost", "digital-note", ""),
			writeLegacyContainer(t, fs.Root(), "testhost", "digital-note", ""),
		}
		other := writeLegacyContainer(t, fs.Root(), "testhost", "other-kind", "")

		if moved := fs.MoveFromMachineFolder(testBlocks); moved != 3 {
			t.Fatalf("moved %d, want 3", moved)
		}
		for _, c := range notes {
			assertWhole(t, filepath.Join(fs.Root(), "blocks", "digital-note", c.uuid), c)
		}
		assertWhole(t, filepath.Join(fs.Root(), "blocks", "other-kind", other.uuid), other)
		if _, err := os.Stat(filepath.Join(fs.Root(), "testhost", "blocks")); !os.IsNotExist(err) {
			t.Errorf("the emptied machine folder is still there: %v", err)
		}

		fresh, err := filestore.NewFileStore(fs.Root(), "testhost")
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range append(notes, other) {
			s, err := fresh.LoadByUUID(c.uuid)
			if err != nil || len(s.Versions()) != 1 {
				t.Errorf("LoadByUUID(%s) = %v, %v; want it with its snapshot", c.uuid, s, err)
				continue
			}
			if _, err := fresh.LoadAsset(s.Category(), c.uuid, "strokes.jsonl"); err != nil {
				t.Errorf("LoadAsset(%s): %v", c.uuid, err)
			}
		}
		if listed, err := fresh.List(testBlocks, ""); err != nil || len(listed) != 3 {
			t.Errorf("List = %d, %v; want 3", len(listed), err)
		}

		if moved := fresh.MoveFromMachineFolder(testBlocks); moved != 0 {
			t.Errorf("a second run moved %d", moved)
		}
		for _, c := range notes {
			assertWhole(t, filepath.Join(fs.Root(), "blocks", "digital-note", c.uuid), c)
		}
	})

	t.Run("what cannot move stays where it is", func(t *testing.T) {
		fs := newTestStore(t)
		noKind := writeLegacyContainer(t, fs.Root(), "testhost", "", "")
		badKind := writeLegacyContainer(t, fs.Root(), "testhost", "../escape", "")
		unreadable := writeLegacyContainer(t, fs.Root(), "testhost", "digital-note", "{not json")
		clash := writeLegacyContainer(t, fs.Root(), "testhost", "digital-note", "")
		target := filepath.Join(fs.Root(), "blocks", "digital-note", clash.uuid)
		plantTarget(t, target)
		movable := writeLegacyContainer(t, fs.Root(), "testhost", "digital-note", "")

		if moved := fs.MoveFromMachineFolder(testBlocks); moved != 1 {
			t.Fatalf("moved %d, want only the movable one", moved)
		}
		for _, c := range []storedContainer{noKind, badKind, unreadable, clash} {
			assertWhole(t, c.dir, c)
		}
		assertTargetUntouched(t, target)
		assertWhole(t, filepath.Join(fs.Root(), "blocks", "digital-note", movable.uuid), movable)
		if _, err := os.Stat(filepath.Join(fs.Root(), "escape")); !os.IsNotExist(err) {
			t.Errorf("a kind climbed out of the category: %v", err)
		}
	})

	t.Run("another host's machine folder is left alone", func(t *testing.T) {
		fs := newTestStore(t)
		theirs := writeLegacyContainer(t, fs.Root(), "otherhost", "digital-note", "")
		if moved := fs.MoveFromMachineFolder(testBlocks); moved != 0 {
			t.Errorf("moved %d", moved)
		}
		assertWhole(t, theirs.dir, theirs)
	})

	t.Run("an Isolated category is its machine folder", func(t *testing.T) {
		fs := newTestStore(t)
		ours := writeLegacyContainer(t, fs.Root(), "testhost", "digital-note", "")
		isolated := testBlocks
		isolated.Isolation = store.Isolated
		if moved := fs.MoveFromMachineFolder(isolated); moved != 0 {
			t.Errorf("moved %d", moved)
		}
		assertWhole(t, ours.dir, ours)
	})
}

func TestMoveFolder(t *testing.T) {
	const kind = "digital-note"
	shelf := func(fs *filestore.FileStore, cat store.Category, kind string) string {
		return filepath.Join(fs.Root(), cat.Key, kind)
	}
	// inked is where testInk holds the block uuid.
	inked := func(fs *filestore.FileStore, uuid string) string {
		return filepath.Join(fs.Root(), testInk.Key, uuid)
	}

	t.Run("a fresh store moves nothing", func(t *testing.T) {
		fs := newTestStore(t)
		if moved := fs.MoveFolder(testBlocks, kind, testInk); moved != 0 {
			t.Errorf("moved %d", moved)
		}
		for _, cat := range []store.Category{testBlocks, testInk} {
			if _, err := os.Stat(filepath.Join(fs.Root(), cat.Key)); !os.IsNotExist(err) {
				t.Errorf("the move created %s: %v", cat.Key, err)
			}
		}
	})

	t.Run("a notebook moves whole and loads with every asset, once", func(t *testing.T) {
		fs := newTestStore(t)
		notes := []storedContainer{
			writeContainer(t, shelf(fs, testBlocks, kind), kind, ""),
			writeContainer(t, shelf(fs, testBlocks, kind), kind, ""),
		}
		other := writeContainer(t, shelf(fs, testBlocks, "other-kind"), "other-kind", "")

		if moved := fs.MoveFolder(testBlocks, kind, testInk); moved != 2 {
			t.Fatalf("moved %d, want 2", moved)
		}
		for _, c := range notes {
			assertWhole(t, inked(fs, c.uuid), c)
		}
		assertWhole(t, other.dir, other)
		if _, err := os.Stat(shelf(fs, testBlocks, kind)); !os.IsNotExist(err) {
			t.Errorf("the emptied shelf is still there: %v", err)
		}

		fresh := openTestStore(t, fs.Root())
		for _, cat := range []store.Category{testBlocks, testInk} {
			if err := fresh.PrepareCategory(cat); err != nil {
				t.Fatal(err)
			}
		}
		for _, c := range notes {
			s, err := fresh.LoadByUUID(c.uuid)
			if err != nil {
				t.Errorf("LoadByUUID(%s): %v", c.uuid, err)
				continue
			}
			if s.Category().Key != testInk.Key || len(s.Versions()) != 0 {
				t.Errorf("LoadByUUID(%s) is in %s with %d versions, want %s with none", c.uuid, s.Category().Key, len(s.Versions()), testInk.Key)
			}
			for _, asset := range containerAssets {
				if _, err := fresh.LoadAsset(s.Category(), c.uuid, asset); err != nil {
					t.Errorf("LoadAsset(%s, %s): %v", c.uuid, asset, err)
				}
			}
		}
		if s, err := fresh.LoadByUUID(other.uuid); err != nil || s.Category().Key != testBlocks.Key || len(s.Versions()) != 1 {
			t.Errorf("LoadByUUID(%s) = %v, %v; want it in blocks with its snapshot", other.uuid, s, err)
		}
		if listed, err := fresh.List(testInk, ""); err != nil || len(listed) != len(notes) {
			t.Errorf("List(%s) = %d, %v; want %d", testInk.Key, len(listed), err, len(notes))
		}

		if moved := fresh.MoveFolder(testBlocks, kind, testInk); moved != 0 {
			t.Errorf("a second run moved %d", moved)
		}
		for _, c := range notes {
			assertWhole(t, inked(fs, c.uuid), c)
		}
	})

	for _, tc := range []struct {
		name, kind, metaJSON string
		targetExists         bool
		moves                bool
	}{
		{"a notebook", kind, "", false, true},
		{"an unreadable .meta", kind, "{not json", false, false},
		{"a target that exists", kind, "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := newTestStore(t)
			c := writeContainer(t, shelf(fs, testBlocks, kind), tc.kind, tc.metaJSON)
			target := inked(fs, c.uuid)
			if tc.targetExists {
				plantTarget(t, target)
			}
			movable := writeContainer(t, shelf(fs, testBlocks, kind), kind, "")

			want := 1
			if tc.moves {
				want = 2
			}
			if moved := fs.MoveFolder(testBlocks, kind, testInk); moved != want {
				t.Fatalf("moved %d, want %d", moved, want)
			}
			assertWhole(t, inked(fs, movable.uuid), movable)
			switch {
			case tc.moves:
				assertWhole(t, target, c)
			case tc.targetExists:
				assertWhole(t, c.dir, c)
				assertTargetUntouched(t, target)
			default:
				assertWhole(t, c.dir, c)
			}
		})
	}

	t.Run("a category moves nothing into itself", func(t *testing.T) {
		fs := newTestStore(t)
		c := writeContainer(t, shelf(fs, testBlocks, kind), kind, "")
		if moved := fs.MoveFolder(testBlocks, kind, testBlocks); moved != 0 {
			t.Errorf("moved %d", moved)
		}
		assertWhole(t, c.dir, c)
	})
}

// Retype makes each block of a kind a storable of a type of its own where it lies: its content file
// and snapshot renamed, its .meta's type rewritten and the rest of it kept, once. One a retype cut
// short is finished; one already of the type, a block of another kind and one holding content
// under both names are left as they are, and the last does not stop the rest.
func TestRetype(t *testing.T) {
	const kind, from, to = "digital-note", store.TypeBlock, store.TypeNotebook
	fs := newTestStore(t)
	if err := fs.PrepareCategory(testInk); err != nil {
		t.Fatal(err)
	}
	inked := filepath.Join(fs.Root(), testInk.Key)
	notes := []storedContainer{writeContainer(t, inked, kind, ""), writeContainer(t, inked, kind, "")}
	cutShort := writeContainer(t, inked, kind, "")
	if err := os.Rename(filepath.Join(cutShort.dir, cutShort.uuid+".block"), filepath.Join(cutShort.dir, cutShort.uuid+".notebook")); err != nil {
		t.Fatal(err)
	}
	notes = append(notes, cutShort)
	twice := writeContainer(t, inked, kind, "")
	if err := os.WriteFile(filepath.Join(twice.dir, twice.uuid+".notebook"), []byte("kind: "+kind+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := writeContainer(t, inked, "other-kind", "")
	already, err := fs.CreateTyped(testInk, ident.New(), to, map[string]string{store.MetaKeyKind: kind}, []byte("kind: "+kind+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	alreadyMeta, _ := os.ReadFile(filepath.Join(inked, already.Key(), ".meta"))

	if retyped := fs.Retype([]store.Category{testInk}, from, kind, to); retyped != len(notes) {
		t.Fatalf("retyped %d, want %d", retyped, len(notes))
	}
	if again := fs.Retype([]store.Category{testInk}, from, kind, to); again != 0 {
		t.Errorf("a second run retyped %d", again)
	}

	fresh := openTestStore(t, fs.Root())
	if err := fresh.PrepareCategory(testInk); err != nil {
		t.Fatal(err)
	}
	for _, c := range notes {
		for _, name := range []string{c.uuid + ".block", ".history/" + c.uuid + ".1.block"} {
			if _, err := os.Stat(filepath.Join(c.dir, filepath.FromSlash(name))); !os.IsNotExist(err) {
				t.Errorf("%s is still there: %v", name, err)
			}
		}
		if _, err := os.Stat(filepath.Join(c.dir, ".history", c.uuid+".1.notebook")); err != nil {
			t.Errorf("its snapshot: %v", err)
		}
		s, err := fresh.LoadByUUID(c.uuid)
		if err != nil {
			t.Errorf("LoadByUUID(%s): %v", c.uuid, err)
			continue
		}
		ms := s.(store.MetaStorable)
		if ms.Type() != to || ms.Meta()[store.MetaKeyKind] != kind || ms.Meta()["version"] != "1" || string(ms.Body()) != "kind: "+kind+"\n" {
			t.Errorf("%s is a %s %s at version %s holding %q", c.uuid, ms.Type(), ms.Meta()[store.MetaKeyKind], ms.Meta()["version"], ms.Body())
		}
		for _, asset := range containerAssets {
			if _, err := fresh.LoadAsset(s.Category(), c.uuid, asset); err != nil {
				t.Errorf("LoadAsset(%s, %s): %v", c.uuid, asset, err)
			}
		}
	}
	for _, c := range []storedContainer{twice, other} {
		assertWhole(t, c.dir, c)
		if s, err := fresh.LoadByUUID(c.uuid); err != nil || s.(store.MetaStorable).Type() != from {
			t.Errorf("%s was retyped: %v", c.uuid, err)
		}
	}
	if meta, _ := os.ReadFile(filepath.Join(inked, already.Key(), ".meta")); string(meta) != string(alreadyMeta) {
		t.Errorf("a storable already of its type was rewritten:\n%s\nwas\n%s", meta, alreadyMeta)
	}
}
