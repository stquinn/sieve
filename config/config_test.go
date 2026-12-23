package config

import (
	"os"
	"path/filepath"
	"testing"
)

// A folder is a library by its marker, whatever its folders are called.
func TestRecorder_ValidateStore(t *testing.T) {
	const marker = `{"version":2,"migration":"complete"}`
	for _, tc := range []struct {
		name  string
		files map[string]string
		valid bool
	}{
		{"a marker alone", map[string]string{".sieve": marker}, true},
		{"a library of version 1", map[string]string{".sieve": `{"version":1}`, "store/note.md": ""}, true},
		{"a store folder and no marker", map[string]string{"store/note.md": ""}, false},
		{"a documents folder and no marker", map[string]string{"documents/note.md": ""}, false},
		{"a marker that cannot be read", map[string]string{".sieve": "{"}, false},
		{"Sieve's own source folder", map[string]string{".sieve": marker, "main.go": ""}, false},
		{"an empty folder", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for rel, body := range tc.files {
				path := filepath.Join(root, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := (Recorder{}).ValidateStore(root); (err == nil) != tc.valid {
				t.Errorf("ValidateStore = %v, want valid %v", err, tc.valid)
			}
		})
	}
}
