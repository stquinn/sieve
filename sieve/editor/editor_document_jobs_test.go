package editor

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"

	"sieve/sieve/ai"
	"sieve/sieve/services"
)

// recordingFiler is a fake docFiler: it records how many times each id is filed
// and how many filings ran at once, each holding its slot until release is
// closed. It stands in for the CLI so no real AI runs.
type recordingFiler struct {
	mu      sync.Mutex
	seen    map[string]int
	active  int
	peak    int
	release chan struct{}
}

func (r *recordingFiler) EvaluateAndFileDoc(_ context.Context, id string, fileAfter, allowDiscard bool) (ai.FilingOutcome, error) {
	r.mu.Lock()
	r.seen[id]++
	r.active++
	if r.active > r.peak {
		r.peak = r.active
	}
	r.mu.Unlock()

	<-r.release

	r.mu.Lock()
	r.active--
	r.mu.Unlock()
	return ai.FilingOutcome{}, nil
}

// Closing documents files each exactly once, as many at once as the engine's ai pool runs and no
// more.
func TestEditorService_CloseDocument_filesEveryDocOnceBoundedByPool(t *testing.T) {
	reg := newTestRegistry()
	synctest.Test(t, func(t *testing.T) {
		const poolSize = 2

		ds, st := newTestDocumentService(t, reg)
		es := newTestEditor(t, reg, ds, st, 0)
		es.engine = newTestEngine(t, map[string]int{"ai": poolSize}, poolSize, services.NewJobTracker(nil))

		ids := []string{"a", "b", "c", "d", "e"}
		filer := &recordingFiler{seen: map[string]int{}, release: make(chan struct{})}
		// White-box injection: SetAI takes the concrete *ai.AIService, but the field is
		// the docFiler seam, so a same-package test substitutes the fake directly.
		es.ai = filer

		for _, id := range ids {
			es.CloseDocument(id)
		}
		synctest.Wait()
		close(filer.release)
		synctest.Wait()

		filer.mu.Lock()
		defer filer.mu.Unlock()

		if len(filer.seen) != len(ids) {
			t.Fatalf("expected every closing doc filed, got %d of %d: %v", len(filer.seen), len(ids), filer.seen)
		}
		for _, id := range ids {
			if filer.seen[id] != 1 {
				t.Fatalf("doc %q filed %d times, want exactly 1", id, filer.seen[id])
			}
		}
		if filer.peak != poolSize {
			t.Fatalf("peak %d filings at once, want the ai pool's %d", filer.peak, poolSize)
		}
	})
}
