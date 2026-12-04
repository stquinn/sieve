package filestore_test

import (
	"encoding/json"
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
