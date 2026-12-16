package services

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"sieve/sieve/domain"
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

// hasStoreFolder validates a library as config.Recorder.ValidateStore does: by its store folder.
func hasStoreFolder(path string) error {
	if info, err := os.Stat(filepath.Join(path, "store")); err != nil || !info.IsDir() {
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
			if _, err := NewLibraryService(&recordedRecents{}, hasStoreFolder).Open(dir); err != nil {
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
			lib, err := NewLibraryService(recents, hasStoreFolder).Open(path)
			if tc.refused {
				if err == nil || lib.Store() != nil || len(recents.recent) != 0 || recents.lastUsed != "" {
					t.Errorf("Open = %+v, %v; recorded %+v, %q; want it refused and recorded nowhere", lib, err, recents.recent, recents.lastUsed)
				}
				return
			}
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if lib.Ref != path || lib.Store() == nil || hasStoreFolder(path) != nil {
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
	if err := os.MkdirAll(filepath.Join(library, "store"), 0o755); err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	recents := &recordedRecents{recent: []Library{{Ref: library}}}
	libraries := NewLibraryService(recents, hasStoreFolder)
	if got := libraries.BestOnStartup(empty, ""); got != empty {
		t.Errorf("an empty folder: BestOnStartup = %q, want it", got)
	}
	if got := libraries.BestOnStartup(filepath.Join(empty, "mistyped"), ""); got != library {
		t.Errorf("a missing folder: BestOnStartup = %q, want the recent library %q", got, library)
	}
}
