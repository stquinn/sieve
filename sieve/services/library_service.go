package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"sieve/logger"
	"sieve/sieve/domain"
	"sieve/store"
	"sieve/store/filestore"
)

// Library identifies a knowledge base by an opaque reference and a human-readable name.
// The Ref is treated as opaque by all callers above the service layer — the current
// file-backed implementation uses a filesystem path, but a future backend may use
// a connection string, UUID, or URL.
//
// A Library LibraryService.Open returned is open: it holds the library's store
// until Close. One read from the recents holds none.
type Library struct {
	Ref  string `json:"ref"`
	Name string `json:"name"`

	store *filestore.FileStore
}

// Store is the open library's store; nil for a Library that is not open.
func (l Library) Store() *filestore.FileStore { return l.store }

// Close closes the library's store (filestore.FileStore.Close), so every call
// on it from now on fails. It does nothing for a Library that is not open.
func (l Library) Close() {
	if l.store != nil {
		l.store.Close()
	}
}

// LibraryService is the single abstraction for all library-level operations.
// It owns discovery (which library to open on startup), recents, validation,
// opening, and naming. Swapping the backing store means a new implementation,
// not rewired callers.
type LibraryService interface {
	// BestOnStartup returns the ID of the best library to open given optional
	// CLI arg and environment variable overrides. It checks those, then recents,
	// then falls back to cwd. Returns "" if no valid library is found. The CLI
	// arg is taken unvalidated, so an empty folder becomes a library, but only
	// when the folder is there: a mistyped one is passed over.
	BestOnStartup(cliArg, envVar string) string

	// Open opens the library at path and returns it open. path may begin with
	// "~" for the home directory and is made absolute; a folder that does not
	// exist is made. A folder that is neither a library nor empty is refused,
	// and an empty one becomes a library. Opening runs the store's migrations
	// and records the library among the recents, as the last used. It touches
	// no service built over a library.
	Open(path string) (Library, error)

	// Recent returns the machine-level recents list, newest first.
	Recent() []Library

	// Validate reports whether id is a valid library that can be opened.
	Validate(id string) error

	// DisplayName derives a human-readable name from an opaque library ID.
	DisplayName(id string) string
}

// LibraryNamer is the narrow store-layer contract required by LibraryService.
// filestore.FileStore satisfies it by reading the .sieve marker.
type LibraryNamer interface {
	LibraryName() string
}

// LibraryRecorder persists the machine-level recents list.
// The concrete implementation (config.Recorder) reads and writes
// GlobalConfig on every call — no state is held in memory.
type LibraryRecorder interface {
	Recent() []Library
	AddRecent(lib Library)
	LastUsed() string      // last-used library ID, for startup fallback
	SetLastUsed(id string) // persisted alongside recents
}

// LibraryDisplayName converts an opaque library ID to a human-readable name.
// For file-based stores the ID is a path: the basename is split on hyphens,
// underscores, and camelCase word boundaries, then title-cased.
// Exported so the config package can call it for the recents recorder.
func LibraryDisplayName(id string) string {
	base := filepath.Base(id)
	var runes []rune
	prev := rune(0)
	for _, r := range base {
		if unicode.IsUpper(r) && unicode.IsLower(prev) {
			runes = append(runes, ' ')
		}
		runes = append(runes, r)
		prev = r
	}
	s := strings.NewReplacer("-", " ", "_", " ").Replace(string(runes))
	words := strings.Fields(s)
	for i, w := range words {
		if len(w) > 0 {
			words[i] = strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
		}
	}
	return strings.Join(words, " ")
}

// NewLibraryService constructs the LibraryService.
//   - recorder: persists the machine-level recents list (config.GlobalConfig)
//   - validate:  reports whether an ID can be opened (config.Recorder.ValidateStore)
func NewLibraryService(recorder LibraryRecorder, validate func(string) error) LibraryService {
	return &fileLibraryService{
		recorder: recorder,
		validate: validate,
	}
}

type fileLibraryService struct {
	recorder LibraryRecorder
	validate func(string) error
}

func (s *fileLibraryService) BestOnStartup(cliArg, envVar string) string {
	if cliArg != "" {
		if _, err := os.Stat(cliArg); err == nil {
			return cliArg
		}
	}
	if envVar != "" {
		if s.validate == nil || s.validate(envVar) == nil {
			return envVar
		}
	}
	// Walk recents — return first one that still validates.
	for _, lib := range s.recorder.Recent() {
		if s.validate == nil || s.validate(lib.Ref) == nil {
			return lib.Ref
		}
	}
	// Legacy fallback: last-used path from older config format.
	if last := s.recorder.LastUsed(); last != "" {
		if s.validate == nil || s.validate(last) == nil {
			return last
		}
	}
	// Final fallback: current working directory.
	if cwd, err := os.Getwd(); err == nil {
		if s.validate == nil || s.validate(cwd) == nil {
			return cwd
		}
	}
	return ""
}

func (s *fileLibraryService) Recent() []Library {
	return s.recorder.Recent()
}

func (s *fileLibraryService) Validate(id string) error {
	if s.validate != nil {
		return s.validate(id)
	}
	return nil
}

func (s *fileLibraryService) DisplayName(id string) string {
	return LibraryDisplayName(id)
}

func (s *fileLibraryService) Open(path string) (Library, error) {
	if path == "" {
		return Library{}, errors.New("open library: no path given")
	}
	if strings.HasPrefix(path, "~") {
		home, err := os.UserHomeDir()
		if err != nil {
			return Library{}, fmt.Errorf("open library: %w", err)
		}
		path = filepath.Join(home, path[1:])
	}
	root, err := filepath.Abs(path)
	if err != nil {
		return Library{}, fmt.Errorf("open library: %w", err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return Library{}, fmt.Errorf("open library: %w", err)
	}
	if err := s.Validate(root); err != nil {
		entries, readErr := os.ReadDir(root)
		if readErr != nil || len(entries) > 0 {
			return Library{}, fmt.Errorf("open library: %s is neither a Sieve library nor empty: %w", root, err)
		}
	}
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "localhost"
	}
	s.migrateStateFiles(filepath.Join(root, hostname), filepath.Join(root, hostname, "config"))
	fs, err := filestore.NewFileStore(root, hostname)
	if err != nil {
		return Library{}, fmt.Errorf("open library: %w", err)
	}
	fs.MoveFromMachineFolder(domain.Blocks)
	fs.MoveFolder(domain.Blocks, string(domain.NotebookKind), domain.DigitalInk)
	fs.Retype(domain.NotebookCategories, store.TypeBlock, string(domain.NotebookKind), store.TypeNotebook)
	if err := fs.RunMigrationIfNeeded([]store.Category{domain.LibraryCategory, domain.WorkingCopy}); err != nil {
		logger.Error("open library: store migration failed", "root", root, "err", err)
	}
	if err := fs.PrepareCategory(domain.LibraryCategory); err != nil {
		return Library{}, fmt.Errorf("open library: %w", err)
	}
	name := fs.LibraryName()
	if name == "" {
		name = LibraryDisplayName(root)
	}
	lib := Library{Ref: root, Name: name, store: fs}
	s.recorder.SetLastUsed(root)
	s.recorder.AddRecent(Library{Ref: root, Name: name})
	logger.Info("library opened", "root", root, "hostname", hostname)
	return lib, nil
}

// migrateStateFiles moves settings.json and session.json from hostDir to
// configDir. For settings.json it uses a smart merge: if the old file has a
// "cli" field and the new file does not, the old file wins (it carries real
// user configuration; the new file was likely written with defaults on the
// first startup before migration ran). session.json is only moved if absent
// in the new location.
func (s *fileLibraryService) migrateStateFiles(hostDir, configDir string) {
	s.migrateSettings(
		filepath.Join(hostDir, "settings.json"),
		filepath.Join(configDir, "settings.json"),
	)

	oldSession := filepath.Join(hostDir, "session.json")
	nwSession := filepath.Join(configDir, "session.json")
	if _, err := os.Stat(oldSession); err != nil {
		return
	}
	if _, err := os.Stat(nwSession); err == nil {
		return
	}
	if err := os.Rename(oldSession, nwSession); err != nil {
		logger.Warn("state migration failed", "file", "session.json", "err", err)
	} else {
		logger.Info("migrated state file", "from", oldSession, "to", nwSession)
	}
}

// migrateSettings handles the settings.json migration. If the old file has a
// "cli" field and the new file is absent or has no "cli", the old file is
// copied to the new location (overwriting defaults-only stubs).
func (s *fileLibraryService) migrateSettings(oldPath, newPath string) {
	oldData, err := os.ReadFile(oldPath)
	if err != nil {
		return
	}

	var oldSettings domain.Settings
	if err := json.Unmarshal(oldData, &oldSettings); err != nil || oldSettings.CLI == "" {
		if _, err := os.Stat(newPath); os.IsNotExist(err) {
			if err := os.Rename(oldPath, newPath); err != nil {
				logger.Warn("migrateSettings: rename failed", "err", err)
			} else {
				logger.Info("migrated settings.json", "from", oldPath, "to", newPath)
			}
		}
		return
	}

	if newData, err := os.ReadFile(newPath); err == nil {
		var newSettings domain.Settings
		if json.Unmarshal(newData, &newSettings) == nil && newSettings.CLI != "" {
			return
		}
	}

	if err := os.WriteFile(newPath, oldData, 0o644); err != nil {
		logger.Warn("migrateSettings: write failed", "err", err)
		return
	}
	os.Remove(oldPath)
	logger.Info("migrated settings.json (cli merge)", "from", oldPath, "to", newPath)
}
