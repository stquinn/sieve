package services

import (
	"testing"
	"testing/synctest"

	"sieve/sieve/domain"
)

func TestCancel_QueuedJobNeverRunsAndLeavesTracker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := NewJobTracker(nil)
		e := newTestEngine(t, map[string]int{"t": 1}, 1, tr)
		gate := make(chan struct{})
		e.Submit(JobDescriptor{Category: "t", Meta: domain.JobInfo{JobID: "j1", Label: "hold"},
			Work: func() (any, error) { <-gate; return nil, nil }})
		ran := false
		e.Submit(JobDescriptor{Category: "t", Meta: domain.JobInfo{JobID: "j2", Label: "victim"},
			Work:       func() (any, error) { ran = true; return nil, nil },
			OnFinished: func(any) { ran = true }})
		e.Cancel("j2")
		close(gate)
		synctest.Wait()
		if ran {
			t.Fatal("cancelled queued job ran or fired callbacks")
		}
		if len(tr.Queued())+len(tr.Active()) != 0 {
			t.Fatalf("cancelled job stuck in tracker: q=%v a=%v", tr.Queued(), tr.Active())
		}
	})
}

func TestCancel_ActiveJobCallbacksSuppressed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := NewJobTracker(nil)
		e := newTestEngine(t, map[string]int{"t": 1}, 1, tr)
		release := make(chan struct{})
		fired := false
		e.Submit(JobDescriptor{Category: "t", Meta: domain.JobInfo{JobID: "j1", Label: "x"},
			Work:       func() (any, error) { <-release; return "r", nil },
			OnFinished: func(any) { fired = true }})
		synctest.Wait()
		e.Cancel("j1")
		close(release)
		synctest.Wait()
		if fired {
			t.Fatal("cancelled active job's OnFinished fired")
		}
	})
}
