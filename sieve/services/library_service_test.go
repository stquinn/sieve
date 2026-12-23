package services

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"sieve/ident"
	"sieve/sieve/domain"
	"sieve/store"
	"sieve/store/filestore"
)

func TestLibraryDisplayName(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"/home/user/notes", "Notes"},
		{"/home/user/production-notes", "Production Notes"},
		{"/home/user/devTesting", "Dev Testing"},
		{"/home/user/work_notes", "Work Notes"},
		{"/home/user/myKnowledgeBase", "My Knowledge Base"},
		{"/home/user/my-dev_notes", "My Dev Notes"},
	}
	for _, tt := range tests {
		got := LibraryDisplayName(tt.path)
		if got != tt.want {
			t.Errorf("LibraryDisplayName(%q) = %q, want %q", tt.path, got, tt.want)
		}
	}
}

// recordedRecents is a LibraryRecorder that keeps what it is told in memory.
type recordedRecents struct {
	recent   []Library
	lastUsed string
}

func (r *recordedRecents) Recent() []Library     { return r.recent }
func (r *recordedRecents) AddRecent(lib Library) { r.recent = append([]Library{lib}, r.recent...) }
func (r *recordedRecents) LastUsed() string      { return r.lastUsed }
func (r *recordedRecents) SetLastUsed(id string) { r.lastUsed = id }

// hasMarker validates a library as config.Recorder.ValidateStore does: by its store's marker.
func hasMarker(path string) error {
	fs, err := filestore.NewFileStore(path, "")
	if err != nil {
		return err
	}
	if !fs.HasMarker() {
		return errors.New("not a library")
	}
	return nil
}

// Open opens a library, an empty folder or one not there yet as a new library, and refuses a
// folder that is neither. What it opens is returned open, its store usable until Close, and is
// recorded as the last used and the newest recent; what it refuses is recorded nowhere.
func TestLibraryService_Open(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, dir string) string
		refused bool
	}{
		{"an empty folder", func(t *testing.T, dir string) string { return dir }, false},
		{"a folder not there yet", func(t *testing.T, dir string) string { return filepath.Join(dir, "new-library") }, false},
		{"a library", func(t *testing.T, dir string) string {
			if _, err := NewLibraryService(&recordedRecents{}, hasMarker).Open(dir); err != nil {
				t.Fatal(err)
			}
			return dir
		}, false},
		{"a folder of something else", func(t *testing.T, dir string) string {
			if err := os.WriteFile(filepath.Join(dir, "main.go"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			return dir
		}, true},
		{"no path", func(t *testing.T, dir string) string { return "" }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.prepare(t, t.TempDir())
			recents := &recordedRecents{}
			lib, err := NewLibraryService(recents, hasMarker).Open(path)
			if tc.refused {
				if err == nil || lib.Store() != nil || len(recents.recent) != 0 || recents.lastUsed != "" {
					t.Errorf("Open = %+v, %v; recorded %+v, %q; want it refused and recorded nowhere", lib, err, recents.recent, recents.lastUsed)
				}
				return
			}
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if lib.Ref != path || lib.Store() == nil || hasMarker(path) != nil {
				t.Errorf("Open = %+v; want the library at %s, open", lib, path)
			}
			if want := (Library{Ref: path, Name: LibraryDisplayName(path)}); len(recents.recent) != 1 || recents.recent[0] != want || recents.lastUsed != path {
				t.Errorf("recorded %+v, last used %q; want %+v first and last used", recents.recent, recents.lastUsed, want)
			}
			made, err := lib.Store().CreateMetaText(domain.WorkingCopy, "", []byte("body"))
			if err != nil {
				t.Fatalf("the open library's store: %v", err)
			}
			lib.Close()
			if _, err := lib.Store().LoadByUUID(made.Key()); !errors.Is(err, filestore.ErrClosed) {
				t.Errorf("the store after Close: %v, want filestore.ErrClosed", err)
			}
		})
	}
}

// A library of version 1 opens with every note, notebook and buffer it held, and one whose notes
// cannot be put where this build reads them is refused, recorded nowhere and left as it was.
func TestLibraryService_OpenMovesTheNotesToDocuments(t *testing.T) {
	// oldLibrary is a library as version 1 lays it out: a filed note with an asset and a
	// snapshot, and a notebook of the type notebooks had, both in a folder of store.
	oldLibrary := func(t *testing.T) (root string, note, notebook string) {
		t.Helper()
		root, note, notebook = t.TempDir(), ident.New(), ident.New()
		for rel, body := range map[string]string{
			".sieve":                                               `{"version":1,"migration":"complete","name":"Mine"}`,
			"store/Folder/.meta":                                   `{"type":"folder"}`,
			"store/Folder/A Note/.meta":                            `{"uuid":"` + note + `","type":"document","version":1}`,
			"store/Folder/A Note/" + note + ".md":                  "words\n",
			"store/Folder/A Note/pic.png":                          "png",
			"store/Folder/A Note/.history/" + note + ".1.md":       "earlier\n",
			"store/Folder/" + notebook + "/.meta":                  `{"uuid":"` + notebook + `","type":"block","kind":"` + string(domain.NotebookKind) + `","version":1}`,
			"store/Folder/" + notebook + "/" + notebook + ".block": "kind: " + string(domain.NotebookKind) + "\n",
		} {
			path := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return root, note, notebook
	}

	t.Run("it opens whole", func(t *testing.T) {
		root, note, notebook := oldLibrary(t)
		recents := &recordedRecents{}
		lib, err := NewLibraryService(recents, hasMarker).Open(root)
		if err != nil {
			t.Fatal(err)
		}
		defer lib.Close()
		if lib.Name != "Mine" || recents.lastUsed != root {
			t.Errorf("opened %+v, last used %q", lib, recents.lastUsed)
		}
		s, err := lib.Store().LoadByUUID(note)
		if err != nil || s.ExternalRef() != "documents/Folder/A Note" || len(s.Versions()) != 1 {
			t.Errorf("the note is %v, %v; want it in documents/Folder with its snapshot", s, err)
		}
		if _, err := lib.Store().LoadAsset(domain.LibraryCategory, note, "pic.png"); err != nil {
			t.Errorf("the note's asset: %v", err)
		}
		if s, err := lib.Store().LoadByUUID(notebook); err != nil {
			t.Errorf("the notebook: %v", err)
		} else if ms, ok := s.(store.MetaStorable); !ok || ms.Type() != store.TypeNotebook {
			t.Errorf("the notebook is %v; want it retyped at this open", s)
		}
		if _, err := os.Stat(filepath.Join(root, "store")); !os.IsNotExist(err) {
			t.Errorf("store is still there: %v", err)
		}
	})

	t.Run("it is refused when both folders hold something", func(t *testing.T) {
		root, note, _ := oldLibrary(t)
		if err := os.MkdirAll(filepath.Join(root, "documents", "Other"), 0o755); err != nil {
			t.Fatal(err)
		}
		recents := &recordedRecents{}
		if lib, err := NewLibraryService(recents, hasMarker).Open(root); err == nil || lib.Store() != nil || len(recents.recent) != 0 || recents.lastUsed != "" {
			t.Errorf("Open = %+v, %v; recorded %+v; want it refused and recorded nowhere", lib, err, recents)
		}
		if _, err := os.Stat(filepath.Join(root, "store", "Folder", "A Note", note+".md")); err != nil {
			t.Errorf("the note is not where it was: %v", err)
		}
	})
}

// Open moves the state files an older Sieve kept in the machine folder into its config folder:
// settings carrying a CLI win over a defaults-only copy there, and a session already there is kept.
func TestLibraryService_OpenMovesTheMachineFoldersStateFiles(t *testing.T) {
	dir := t.TempDir()
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "localhost"
	}
	machine := filepath.Join(dir, hostname)
	config := filepath.Join(machine, "config")
	if err := os.MkdirAll(config, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		filepath.Join(machine, "settings.json"): `{"cli":"claude"}`,
		filepath.Join(config, "settings.json"):  `{}`,
		filepath.Join(machine, "session.json"):  `{"activeIdx":1}`,
		filepath.Join(config, "session.json"):   `{"activeIdx":0}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := NewLibraryService(&recordedRecents{}, nil).Open(dir); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		filepath.Join(config, "settings.json"): `{"cli":"claude"}`,
		filepath.Join(config, "session.json"):  `{"activeIdx":0}`,
	} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", path, got, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(machine, "settings.json")); !os.IsNotExist(err) {
		t.Errorf("the machine folder's settings are still there: %v", err)
	}
}

// The command line's choice is taken when its folder is there, even when it is not yet a library,
// and passed over for the recents when it is not.
func TestLibraryService_BestOnStartupPassesOverAMissingCommandLineFolder(t *testing.T) {
	library := t.TempDir()
	if _, err := NewLibraryService(&recordedRecents{}, nil).Open(library); err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	recents := &recordedRecents{recent: []Library{{Ref: library}}}
	libraries := NewLibraryService(recents, hasMarker)
	if got := libraries.BestOnStartup(empty, ""); got != empty {
		t.Errorf("an empty folder: BestOnStartup = %q, want it", got)
	}
	if got := libraries.BestOnStartup(filepath.Join(empty, "mistyped"), ""); got != library {
		t.Errorf("a missing folder: BestOnStartup = %q, want the recent library %q", got, library)
	}
}
