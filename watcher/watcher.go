// Package watcher watches the store's notes directory tree for filesystem
// changes (e.g. external edits or sync) and fires a debounced callback with the
// paths that changed.
package watcher

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"sieve/logger"

	"github.com/fsnotify/fsnotify"
)

// NotesWatcher watches a directory tree for filesystem changes and calls
// notify (debounced) whenever a relevant change occurs, with every path that
// changed since the last call, each once, in the order first seen. It is a
// domain.Lifecycle: it watches from Start until Stop.
type NotesWatcher struct {
	root   string
	notify func(paths []string)
	fw     *fsnotify.Watcher
	done   chan struct{}

	mu      sync.Mutex
	timer   *time.Timer
	paths   []string
	seen    map[string]bool
	stopped bool
	// telling counts the calls of notify under way.
	telling sync.WaitGroup
}

// New is a NotesWatcher of the tree at root, invoking notify (debounced) on
// every relevant filesystem change with the paths that changed. It watches
// nothing until Start.
func New(root string, notify func(paths []string)) *NotesWatcher {
	return &NotesWatcher{root: root, notify: notify, seen: map[string]bool{}}
}

// Start watches the tree at root, and every directory made in it from now on.
func (w *NotesWatcher) Start() error {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	w.fw, w.done = fw, make(chan struct{})
	if err := w.addRecursive(w.root); err != nil {
		fw.Close()
		return err
	}
	go w.run()
	logger.Info("notes watcher started", "root", w.root)
	return nil
}

// Stop ends the watching and returns once no call of notify is under way; a
// change not yet told is never told.
func (w *NotesWatcher) Stop() {
	w.mu.Lock()
	w.stopped = true
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	w.mu.Unlock()
	if w.fw != nil {
		w.fw.Close()
		<-w.done
	}
	w.telling.Wait()
}

func (w *NotesWatcher) addRecursive(root string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable entries, keep walking
		}
		if d.IsDir() {
			if path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			if addErr := w.fw.Add(path); addErr != nil {
				logger.Warn("notes watcher: could not watch dir", "path", path, "err", addErr)
			}
		}
		return nil
	})
}

func (w *NotesWatcher) run() {
	defer close(w.done)
	for {
		select {
		case event, ok := <-w.fw.Events:
			if !ok {
				return
			}
			// If a new directory was created, start watching it too
			if event.Has(fsnotify.Create) {
				if info, err := os.Stat(event.Name); err == nil && info.IsDir() {
					_ = w.addRecursive(event.Name)
				}
			}
			w.schedule(event.Name)

		case err, ok := <-w.fw.Errors:
			if !ok {
				return
			}
			logger.Warn("notes watcher error", "err", err)
		}
	}
}

// schedule records path and debounces the notify call — coalesces rapid bursts
// of events (e.g. an editor writing multiple temp files) into a single callback
// carrying every path the burst touched.
func (w *NotesWatcher) schedule(path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return
	}
	if !w.seen[path] {
		w.seen[path] = true
		w.paths = append(w.paths, path)
	}
	if w.timer != nil {
		w.timer.Reset(350 * time.Millisecond)
		return
	}
	w.timer = time.AfterFunc(350*time.Millisecond, func() {
		w.mu.Lock()
		if w.stopped {
			w.mu.Unlock()
			return
		}
		w.timer = nil
		paths := w.paths
		w.paths, w.seen = nil, map[string]bool{}
		w.telling.Add(1)
		w.mu.Unlock()
		defer w.telling.Done()
		w.notify(paths)
	})
}
