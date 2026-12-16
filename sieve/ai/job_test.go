package ai

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"

	"sieve/sieve/services"
)

// A Job runs its work unless it was stopped first. Stopped before it runs, it runs nothing, stops no
// run and fails with services.ErrJobStopped. Stopped while it runs, it stops the runs of its id
// through the AIService, and once its work has returned it forgets them, after the stop. Stopping
// again is accepted. A Job with no AIService can still be kept from running.
func TestJob_Stop(t *testing.T) {
	for _, tc := range []struct {
		name      string
		stopFirst bool
		wantWork  bool
		wantStops []string
	}{
		{"stopped before it runs", true, false, nil},
		{"stopped while it runs", false, true, []string{"job-1", "job-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				svc := newSmartTestService(t, &captureRunner{})
				runner := &heldRunner{release: make(chan struct{})}
				svc.SetRunner(runner)
				working, release := make(chan struct{}), make(chan struct{})
				worked := false
				job := NewJob(svc, "job-1", func() (any, error) {
					worked = true
					close(working)
					<-release
					return "done", nil
				})
				if job.ID() != "job-1" {
					t.Errorf("ID = %q, want job-1", job.ID())
				}
				stop := func() {
					for range 2 {
						if err := job.Stop(); err != nil {
							t.Errorf("Stop = %v", err)
						}
					}
				}
				if tc.stopFirst {
					stop()
				}
				done := make(chan error, 1)
				go func() {
					_, err := job.Run()
					done <- err
				}()
				if !tc.stopFirst {
					<-working
					stop()
					if _, _, forgotten := runner.seen(); len(forgotten) != 0 {
						t.Errorf("forgotten %q while the work runs", forgotten)
					}
				}
				close(release)
				err := <-done
				if !errors.Is(err, services.ErrJobStopped) {
					t.Errorf("Run = %v, want ErrJobStopped: a job stopped before its work returned is stopped, whatever the work answered", err)
				}
				_, stops, forgotten := runner.seen()
				if worked != tc.wantWork || !slices.Equal(stops, tc.wantStops) {
					t.Errorf("the work ran %v and the runs stopped were %q; want %v and %q", worked, stops, tc.wantWork, tc.wantStops)
				}
				if want := map[bool][]string{true: {"job-1"}, false: nil}[tc.wantWork]; !slices.Equal(forgotten, want) {
					t.Errorf("forgotten %q, want %q", forgotten, want)
				}
			})
		})
	}
	job := NewJob(nil, "job-2", func() (any, error) { return nil, nil })
	_ = job.Stop()
	if _, err := job.Run(); !errors.Is(err, services.ErrJobStopped) {
		t.Errorf("a stopped Job with no AIService ran = %v, want ErrJobStopped", err)
	}
}
