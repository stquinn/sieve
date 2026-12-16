package editor

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"

	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/services"
)

func newEngineEditor(t *testing.T) *editorService {
	t.Helper()
	es, _ := newTestEditorServiceWithProseBlock(t)
	es.engine = newTestEngine(t, map[string]int{"ai": 2}, 2, services.NewJobTracker(nil))
	return es
}

// settledWith is the error onDone was given, failing t when onDone was never called.
func settledWith(t *testing.T, done chan error) error {
	t.Helper()
	synctest.Wait()
	select {
	case err := <-done:
		return err
	default:
		t.Fatal("onDone never called")
		return nil
	}
}

func TestSubmitBlockJob_AppliesThenFinishesOnSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		es := newEngineEditor(t)
		blk := &domain.SieveBlock{ID: "b1", Kind: "code", Attrs: map[string]interface{}{}}
		var order []string
		var mu sync.Mutex
		done := make(chan error, 1)
		job := block.ProcessorJob{
			Category: block.CategoryAI, Label: "Refining…",
			Work: func() (any, error) { mu.Lock(); order = append(order, "work"); mu.Unlock(); return "go", nil },
			Apply: func(result any, b *domain.SieveBlock) {
				mu.Lock()
				order = append(order, "apply")
				mu.Unlock()
				b.Attrs["language"] = result.(string)
			},
		}
		es.submitBlockJob(context.Background(), job, domain.JobInfo{JobID: "b1", Label: "Refining…"}, blk, func(err error) {
			mu.Lock()
			order = append(order, "finish")
			mu.Unlock()
			done <- err
		})
		if err := settledWith(t, done); err != nil {
			t.Errorf("unexpected err: %v", err)
		}
		if blk.Attrs["language"] != "go" {
			t.Fatalf("Apply did not mutate blk: %+v", blk.Attrs)
		}
		if len(order) != 3 || order[0] != "work" || order[1] != "apply" || order[2] != "finish" {
			t.Fatalf("order wrong: %v (want work,apply,finish)", order)
		}
	})
}

func TestSubmitBlockJob_ErrorSkipsApply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		es := newEngineEditor(t)
		blk := &domain.SieveBlock{ID: "b1", Attrs: map[string]interface{}{}}
		applied := false
		done := make(chan error, 1)
		job := block.ProcessorJob{
			Category: block.CategoryAI,
			Work:     func() (any, error) { return nil, errors.New("boom") },
			Apply:    func(any, *domain.SieveBlock) { applied = true },
		}
		es.submitBlockJob(context.Background(), job, domain.JobInfo{JobID: "b1", Label: "Boom…"}, blk, func(err error) { done <- err })
		if err := settledWith(t, done); err == nil {
			t.Fatal("expected error to reach onDone")
		}
		if applied {
			t.Fatal("Apply must NOT run on error")
		}
	})
}

func TestSubmitBlockJob_panicsOnEmptyLabel(t *testing.T) {
	es, _ := newTestEditorServiceWithProseBlock(t)
	blk := &domain.SieveBlock{ID: "b1", Attrs: map[string]interface{}{}}
	job := block.ProcessorJob{Category: block.CategoryAI, Label: "Refining…", Work: func() (any, error) { return nil, nil }}
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("submitBlockJob must panic when meta.Label is empty")
		}
	}()
	// meta.Label is empty — a submitted ProcessorJob must declare a non-empty Label.
	es.submitBlockJob(context.Background(), job, domain.JobInfo{JobID: "b1", Label: ""}, blk, func(error) {})
}

func TestSubmitBlockJob_NilWorkStillApplies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		es := newEngineEditor(t)
		blk := &domain.SieveBlock{ID: "b1", Attrs: map[string]interface{}{}}
		done := make(chan error, 1)
		job := block.ProcessorJob{Category: block.CategoryAI, Label: "Settling…", Apply: func(_ any, b *domain.SieveBlock) { b.Attrs["applied"] = true }}
		es.submitBlockJob(context.Background(), job, domain.JobInfo{JobID: "b1", Label: "Settling…"}, blk, func(err error) { done <- err })
		if err := settledWith(t, done); err != nil {
			t.Errorf("nil Work should be success, got %v", err)
		}
		if blk.Attrs["applied"] != true {
			t.Fatalf("Apply should run for nil Work")
		}
	})
}
