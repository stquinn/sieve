package ai

import (
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"sieve/sieve/domain"
)

// A Job's work makes its calls through a run of the AI layer, and Stop ends it: a CLI under way is
// ended and the work's call fails, a Job stopped before it runs runs no CLI, and Stop is always
// accepted. A Job made with no AIService fails with no work done.
func TestJob_StopEndsItsRun(t *testing.T) {
	ex := domain.Exchange{Container: "0197b1f4-5a5a-7000-8000-00000000f201", Block: "0197b1f4-5a5a-7000-8000-00000000f202"}
	ask := func(ai *AIService) (any, error) { return ai.RunAsk("c", "", "q", ex) }
	for _, tc := range []struct {
		name string
		// stopFirst stops the job before it runs; otherwise it is stopped while its CLI runs.
		stopFirst bool
		wantRuns  int32
	}{
		{"stopped while its CLI runs", false, 1},
		{"stopped before it runs", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				svc := newSmartTestService(t, &captureRunner{})
				release, ran := make(chan struct{}), &atomic.Int32{}
				svc.SetRunner(heldRunner{release: release, ran: ran})
				job := NewJob(svc, "job-1", ask)
				if job.ID() != "job-1" {
					t.Errorf("ID = %q, want job-1", job.ID())
				}
				if tc.stopFirst {
					if err := job.Stop(); err != nil {
						t.Fatalf("Stop = %v", err)
					}
				}
				failed := make(chan error, 1)
				go func() {
					_, err := job.Run()
					failed <- err
				}()
				synctest.Wait()
				if !tc.stopFirst {
					if err := job.Stop(); err != nil {
						t.Fatalf("Stop = %v", err)
					}
				}
				close(release)
				if err := <-failed; !errors.Is(err, errStopped) || ran.Load() != tc.wantRuns {
					t.Errorf("Run = %v after %d CLI runs; want errStopped after %d", err, ran.Load(), tc.wantRuns)
				}
			})
		})
	}
	if _, err := NewJob(nil, "job-2", ask).Run(); !errors.Is(err, errUnavailable) {
		t.Errorf("a Job with no AIService ran = %v, want errUnavailable", err)
	}
}
