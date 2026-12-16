package watcher

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// A burst of changes is one call carrying every path it touched, each once, in the order first
// seen; a directory made in the tree is watched too.
func TestNotesWatcher_ABurstIsOneCallWithItsPaths(t *testing.T) {
	root := t.TempDir()
	calls := make(chan []string, 4)
	w := New(root, func(paths []string) { calls <- paths })
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Stop)

	a, b := filepath.Join(root, "a.md"), filepath.Join(root, "b.md")
	for _, path := range []string{a, b, a} {
		if err := os.WriteFile(path, []byte(path), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := await(t, calls)
	if !slices.Equal(got, []string{a, b}) {
		t.Errorf("paths = %q, want %q", got, []string{a, b})
	}

	dir := filepath.Join(root, "folder")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	await(t, calls)
	inside := filepath.Join(dir, ".meta")
	if err := os.WriteFile(inside, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := await(t, calls); !slices.Contains(got, inside) {
		t.Errorf("paths = %q, want the file in the new directory", got)
	}
}

// A change not yet told when the watcher stops is never told.
func TestNotesWatcher_StopDropsWhatIsNotYetTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var told [][]string
		w := New(t.TempDir(), func(paths []string) { told = append(told, paths) })
		w.schedule("a.md")
		w.Stop()
		w.schedule("b.md")
		time.Sleep(time.Second)
		synctest.Wait()
		if len(told) != 0 {
			t.Errorf("told %q after Stop", told)
		}
	})
}

// await is the next call's paths, or fails the test.
func await(t *testing.T, calls chan []string) []string {
	t.Helper()
	select {
	case paths := <-calls:
		return paths
	case <-time.After(3 * time.Second):
		t.Fatal("the watcher never called")
		return nil
	}
}
