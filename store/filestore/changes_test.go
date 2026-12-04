package filestore_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"sieve/ident"
	"sieve/store"
)

// A path the watcher saw change is read as what it is to the storable it belongs to: a
// container's content file, its .meta or its directory, a file kept beside it, a folder; a
// container written behind the store's back is created, and indexed; one gone is removed, and
// forgotten. A path inside a directory the store keeps for itself, a file being written beside its
// target, a path outside the root, and the store's own create and delete are no change.
func TestChanges_ReadsWhatAPathIs(t *testing.T) {
	fs := newTestStore(t)
	note := mustCreate(t, fs, testLibrary, "draft", []byte("hello")).(store.MetaStorable)
	if _, err := fs.CreateAsset(testLibrary, note.Key(), "a.png", []byte{0x89, 0x50, 0x4E, 0x47}); err != nil {
		t.Fatal(err)
	}
	notebook, err := fs.CreateTyped(testLibrary, ident.New(), store.TypeNotebook, nil, []byte("kind: digital-note\n"))
	if err != nil {
		t.Fatal(err)
	}
	folder, err := fs.CreateOrLoadFolder(testLibrary, "work")
	if err != nil {
		t.Fatal(err)
	}
	at := func(s store.Storable, name string) string {
		return filepath.Join(fs.Root(), filepath.FromSlash(s.Root()), name)
	}

	other := openTestStore(t, fs.Root())
	behind := mustCreate(t, other, testLibrary, "behind", []byte("written elsewhere")).(store.MetaStorable)
	gone := mustCreate(t, fs, testLibrary, "gone", []byte("removed elsewhere")).(store.MetaStorable)
	if err := os.RemoveAll(at(gone, "")); err != nil {
		t.Fatal(err)
	}
	deleted := mustCreate(t, fs, testLibrary, "deleted", nil)
	deletedDir := at(deleted, "")
	if err := fs.Delete(deleted); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		path string
		want []store.Change
	}{
		{"its content file", at(note, note.Key()+".md"), []store.Change{{UUID: note.Key(), Part: store.ChangedContent}}},
		{"its .meta", at(note, ".meta"), []store.Change{{UUID: note.Key(), Part: store.ChangedMeta}}},
		{"its directory", at(note, ""), []store.Change{{UUID: note.Key(), Part: store.ChangedMeta}}},
		{"a file kept beside it", at(note, "a.png"), []store.Change{{UUID: note.Key(), Part: store.ChangedAsset}}},
		{"a notebook's content file", at(notebook, notebook.Key()+".notebook"), []store.Change{{UUID: notebook.Key(), Part: store.ChangedContent}}},
		{"its versions", at(note, filepath.Join(".versions", "x")), nil},
		{"a file written beside its target", at(note, ".meta.tmp"), nil},
		{"a folder's .meta", at(folder, ".meta"), []store.Change{{Part: store.ChangedFolder}}},
		{"a folder's directory", at(folder, ""), []store.Change{{Part: store.ChangedFolder}}},
		{"a container written behind its back", at(behind, ".meta"), []store.Change{{UUID: behind.Key(), Part: store.ChangedCreated}}},
		{"the store's own delete", deletedDir, nil},
		{"outside the root", filepath.Join(t.TempDir(), "x"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fs.Changes([]string{tc.path}); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Changes(%s) = %+v, want %+v", tc.path, got, tc.want)
			}
		})
	}

	if _, err := fs.LoadByUUID(behind.Key()); err != nil {
		t.Errorf("a container written behind the store's back is not indexed: %v", err)
	}
	removed := fs.Changes([]string{at(gone, ""), at(gone, ".meta")})
	if len(removed) != 1 || removed[0].UUID != gone.Key() || removed[0].Part != store.ChangedRemoved || removed[0].Was == nil || removed[0].Was.Key() != gone.Key() {
		t.Errorf("a container gone is %+v, want it removed once, as it was", removed)
	}
	if again := fs.Changes([]string{at(gone, "")}); len(again) != 0 {
		t.Errorf("a container already forgotten is %+v", again)
	}
	if got := fs.Changes([]string{at(note, ".meta"), at(note, "")}); len(got) != 1 {
		t.Errorf("one container's .meta and directory are %+v, want one change", got)
	}
}
