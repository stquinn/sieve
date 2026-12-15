package editor

import (
	"sync"
	"testing"
	"testing/synctest"

	"sieve/sieve/ai"
	"sieve/sieve/domain"
	"sieve/sieve/services"
)

// countingFiler records every id passed to EvaluateAndFileDoc.
type countingFiler struct {
	mu   sync.Mutex
	seen map[string]int
}

func (c *countingFiler) EvaluateAndFileDoc(id string, fileAfter, allowDiscard bool) (ai.FilingOutcome, error) {
	c.mu.Lock()
	c.seen[id]++
	c.mu.Unlock()
	return ai.FilingOutcome{}, nil
}

func (c *countingFiler) count(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seen[id]
}

// newGuardEditorService builds an EditorService wired to a real DocumentService
// (so alreadyFiled can consult live document kinds) and a job engine, with a
// countingFiler substituted for the AI brain.
func newGuardEditorService(t *testing.T) (*editorService, *services.DocumentService, *countingFiler) {
	t.Helper()
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)
	es.SetEngine(newTestEngine(t, map[string]int{"ai": 2}, 2, services.NewJobTracker(nil)))

	filer := &countingFiler{seen: map[string]int{}}
	es.ai = filer // white-box: the field is the docFiler seam
	return es, ds, filer
}

// TestCloseDocument_skipsAlreadyFiledNote proves an already-filed note (KindNote)
// is NOT re-evaluated on close, while an unfiled buffer still is. This is the
// Bug 2 guard: smart filing on close is only for unfiled buffers.
func TestCloseDocument_skipsAlreadyFiledNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		es, ds, filer := newGuardEditorService(t)

		// A filed note: create a buffer then promote it to the Library. UUID is stable
		// across the move, so the close path resolves the same id to a KindNote.
		buf := newBuffer(t, ds)
		var err error
		buf.SetBody([]byte("some real content"))
		if _, err = ds.Save(buf); err != nil {
			t.Fatalf("Save: %v", err)
		}
		filed, err := ds.File(buf.UUID())
		if err != nil {
			t.Fatalf("File: %v", err)
		}
		filedID := filed.UUID()

		es.CloseDocument(filedID)
		synctest.Wait()
		if got := filer.count(filedID); got != 0 {
			t.Fatalf("already-filed note was re-evaluated on close %d time(s), want 0", got)
		}

		// An unfiled buffer must STILL be filed on close (legitimate case preserved).
		unfiled, err := ds.New(domain.KindBuffer)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		unfiledID := unfiled.UUID()

		es.CloseDocument(unfiledID)
		synctest.Wait()
		if got := filer.count(unfiledID); got != 1 {
			t.Fatalf("unfiled buffer filed %d time(s) on close, want 1", got)
		}
	})
}

// TestCloseAllAndFile_skipsAlreadyFiledNotes proves the batch close path applies
// the same guard: filed notes are skipped, unfiled buffers are filed.
func TestCloseAllAndFile_skipsAlreadyFiledNotes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		es, ds, filer := newGuardEditorService(t)

		buf := newBuffer(t, ds)
		buf.SetBody([]byte("content"))
		_, _ = ds.Save(buf)
		filed, err := ds.File(buf.UUID())
		if err != nil {
			t.Fatalf("File: %v", err)
		}
		filedID := filed.UUID()

		unfiled, _ := ds.New(domain.KindBuffer)
		unfiledID := unfiled.UUID()

		es.CloseAllAndFile([]string{filedID, unfiledID})
		synctest.Wait()

		if got := filer.count(filedID); got != 0 {
			t.Fatalf("already-filed note re-evaluated in close-all %d time(s), want 0", got)
		}
		if got := filer.count(unfiledID); got != 1 {
			t.Fatalf("unfiled buffer filed %d time(s) in close-all, want 1", got)
		}
	})
}
