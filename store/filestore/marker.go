package filestore

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// storeMeta is the content of the {root}/.sieve marker file.
// It is a general-purpose library-level state file: version/migration tracking
// today, extensible for any future per-library metadata.
//
// Version numbers the last migration step begun on the library, and Migration
// says whether that step finished. A library with no marker has begun none.
type storeMeta struct {
	Version   int    `json:"version"`
	Created   string `json:"created"`
	Migration string `json:"migration"` // migrationComplete | migrationPartial
	Name      string `json:"name,omitempty"`
}

const (
	migrationComplete = "complete"
	migrationPartial  = "partial"
)

// reached is the version the library has reached: every step up to it has
// finished.
func (m storeMeta) reached() int {
	if m.Migration == migrationPartial {
		return m.Version - 1
	}
	return m.Version
}

// HasMarker reports whether the root holds a marker, which is what makes a
// folder a library, whatever else lies in it.
func (fs *FileStore) HasMarker() bool {
	info, err := os.Stat(fs.sieveMarkerPath())
	return err == nil && info.Mode().IsRegular()
}

// LibraryName returns the human-readable library name stored in the .sieve
// marker. Returns "" if absent or unreadable.
func (fs *FileStore) LibraryName() string {
	m, err := fs.readStoreMarker()
	if err != nil {
		return ""
	}
	return m.Name
}

func (fs *FileStore) sieveMarkerPath() string {
	return filepath.Join(fs.root, ".sieve")
}

// readStoreMarker reads the marker. A library with none is at version 0.
func (fs *FileStore) readStoreMarker() (storeMeta, error) {
	data, err := os.ReadFile(fs.sieveMarkerPath())
	if os.IsNotExist(err) {
		return storeMeta{}, nil
	}
	if err != nil {
		return storeMeta{}, fmt.Errorf("filestore: read .sieve marker: %w", err)
	}
	var m storeMeta
	if err := json.Unmarshal(data, &m); err != nil {
		return storeMeta{}, fmt.Errorf("filestore: parse .sieve marker: %w", err)
	}
	return m, nil
}

// writeStoreMarker replaces the marker whole: one that cannot be written leaves
// the last one as it was.
func (fs *FileStore) writeStoreMarker(m storeMeta) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(fs.sieveMarkerPath(), data)
}
