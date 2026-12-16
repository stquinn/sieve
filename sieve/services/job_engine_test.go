package services

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"sieve/sieve/domain"
)

// newTestEngine is an engine reporting to tracker, stopped when the test ends.
func newTestEngine(t *testing.T, sizes map[string]int, defaultN int, tracker *JobTracker) *JobEngine {
	t.Helper()
	e := NewJobEngine(sizes, defaultN, tracker)
	t.Cleanup(e.Stop)
	return e
}

// concurrencyProbe is a Work that holds its slot until release is closed,
// recording in peak the most probes running at once.
func concurrencyProbe(active *int32, peak *int32, release <-chan struct{}) func() (any, error) {
	return func() (any, error) {
		cur := atomic.AddInt32(active, 1)
		for {
			p := atomic.LoadInt32(peak)
			if cur <= p || atomic.CompareAndSwapInt32(peak, p, cur) {
				break
			}
		}
		<-release
		atomic.AddInt32(active, -1)
		return "ok", nil
	}
}

// A category's pool runs as many jobs at once as it is sized for, and no more; a category with no
// size runs the default.
func TestJobEngine_RunsAsManyJobsAtOnceAsItsPoolIsSized(t *testing.T) {
	for _, tc := range []struct {
		name     string
		category string
		jobs     int
		want     int32
	}{
		{"a sized category", "ai", 12, 3},
		{"an unsized category takes the default", "exec", 6, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				eng := newTestEngine(t, map[string]int{"ai": 3}, 2, NewJobTracker(nil))
				var active, peak int32
				release := make(chan struct{})
				var wg sync.WaitGroup
				wg.Add(tc.jobs)
				for i := 0; i < tc.jobs; i++ {
					eng.Submit(JobDescriptor{
						Category:   tc.category,
						Meta:       domain.JobInfo{JobID: string(rune('a' + i))},
						Work:       concurrencyProbe(&active, &peak, release),
						OnFinished: func(any) { wg.Done() },
						OnError:    func(error) { wg.Done() },
					})
				}
				synctest.Wait()
				close(release)
				wg.Wait()
				if peak != tc.want {
					t.Fatalf("peak %d jobs at once, want %d", peak, tc.want)
				}
			})
		})
	}
}

func TestJobEngine_RunsEachJobOnceAndDrivesTracker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		heard := &heardJobs{}
		tr := NewJobTracker(heard)
		eng := newTestEngine(t, map[string]int{"ai": 2}, 2, tr)

		var ran int32
		var wg sync.WaitGroup
		wg.Add(5)
		for i := 0; i < 5; i++ {
			eng.Submit(JobDescriptor{
				Category:   "ai",
				Meta:       domain.JobInfo{JobID: string(rune('a' + i))},
				Work:       func() (any, error) { atomic.AddInt32(&ran, 1); return nil, nil },
				OnFinished: func(any) { wg.Done() },
			})
		}
		wg.Wait()
		if ran != 5 {
			t.Fatalf("expected 5 runs, got %d", ran)
		}
		// each job notifies at least on enqueue + activate + finish
		if notifications := heard.count(); notifications < 5*3 {
			t.Fatalf("expected >=15 notifications, got %d", notifications)
		}
	})
}

// A panic in a job's Work, OnFinished or OnError is contained to that job: its owner hears of the
// job what it heard before the panic, Work's panic as the job's error and nothing after a callback's,
// the tracker no longer shows it, and the next job on its pool runs.
func TestJobEngine_APanicIsContainedToItsJob(t *testing.T) {
	failed := errors.New("failed")
	for _, tc := range []struct {
		name string
		// job is the panicking job, telling what it hears through heard.
		job  func(heard func(string)) JobDescriptor
		want []string
	}{
		{"in Work", func(heard func(string)) JobDescriptor {
			return JobDescriptor{Work: func() (any, error) { panic("kaboom") },
				OnFinished: func(any) { heard("finished") }, OnError: func(err error) { heard(err.Error()) }}
		}, []string{"job panicked: kaboom"}},
		{"in OnFinished", func(heard func(string)) JobDescriptor {
			return JobDescriptor{Work: func() (any, error) { return nil, nil },
				OnFinished: func(any) { heard("finished"); panic("kaboom") }, OnError: func(err error) { heard(err.Error()) }}
		}, []string{"finished"}},
		{"in OnError", func(heard func(string)) JobDescriptor {
			return JobDescriptor{Work: func() (any, error) { return nil, failed },
				OnFinished: func(any) { heard("finished") }, OnError: func(err error) { heard(err.Error()); panic("kaboom") }}
		}, []string{"failed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tr := NewJobTracker(nil)
				eng := newTestEngine(t, map[string]int{"ai": 1}, 1, tr)
				var heard []string
				boom := tc.job(func(what string) { heard = append(heard, what) })
				boom.Category, boom.Meta = "ai", domain.JobInfo{JobID: "boom", Label: "Panicking"}
				eng.Submit(boom)
				next := false
				eng.Submit(JobDescriptor{Category: "ai", Meta: domain.JobInfo{JobID: "next", Label: "Next"},
					OnFinished: func(any) { next = true }})
				synctest.Wait()
				if !slices.Equal(heard, tc.want) || !next {
					t.Errorf("the job's owner heard %q, want %q; the next job finished: %v", heard, tc.want, next)
				}
				if q, a := tr.Queued(), tr.Active(); len(q)+len(a) != 0 {
					t.Errorf("left in the tracker: queued %v, active %v", q, a)
				}
			})
		})
	}
}

// A job that holds its pool's only worker delays no job of another category.
func TestJobEngine_AJobHeldInOneCategoryDelaysNoOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		eng := newTestEngine(t, map[string]int{"held": 1, "free": 1}, 1, NewJobTracker(nil))
		release := make(chan struct{})
		defer close(release)
		eng.Submit(JobDescriptor{Category: "held", Meta: domain.JobInfo{JobID: "held", Label: "Held"},
			Work: func() (any, error) { <-release; return nil, nil }})
		finished := false
		eng.Submit(JobDescriptor{Category: "free", Meta: domain.JobInfo{JobID: "free", Label: "Free"},
			OnFinished: func(any) { finished = true }})
		synctest.Wait()
		if !finished {
			t.Error("a job of another category did not finish while one was held")
		}
	})
}

// A job whose run ends while it waits for a worker never runs: its OnError is given the run's
// error and the tracker no longer shows it. A job whose run ends while it runs is not interrupted by
// the engine: it ends as its Work returns.
func TestJobEngine_AJobWhoseRunEndsWhileQueuedNeverRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tracker := NewJobTracker(nil)
		eng := newTestEngine(t, nil, 1, tracker)
		release := make(chan struct{})
		running, runningEnds := context.WithCancel(context.Background())
		queued, queuedEnds := context.WithCancel(context.Background())
		var ahead, behind stopOutcome
		job := func(id string, ctx context.Context, o *stopOutcome) JobDescriptor {
			d := o.record(id, func() { <-release })
			d.Ctx = ctx
			return d
		}
		eng.Submit(job("ahead", running, &ahead))
		eng.Submit(job("behind", queued, &behind))
		synctest.Wait()
		runningEnds()
		queuedEnds()
		close(release)
		synctest.Wait()

		if !ahead.ran || !ahead.finished || ahead.err != nil {
			t.Errorf("the running job: %+v, want it run and finished", ahead)
		}
		if behind.ran || behind.finished || !errors.Is(behind.err, context.Canceled) {
			t.Errorf("the queued job: %+v, want never run and its OnError given context.Canceled", behind)
		}
		if snap := tracker.Snapshot(); len(snap.Active)+len(snap.Queued) != 0 {
			t.Errorf("the tracker still shows %+v", snap)
		}
	})
}

// stopOutcome is what became of one job across a Stop.
type stopOutcome struct {
	ran      bool
	finished bool
	err      error
}

// record is a job of category t whose outcome is kept in o.
func (o *stopOutcome) record(id string, work func()) JobDescriptor {
	return JobDescriptor{Category: "t", Meta: domain.JobInfo{JobID: id},
		Work:       func() (any, error) { work(); o.ran = true; return nil, nil },
		OnFinished: func(any) { o.finished = true },
		OnError:    func(err error) { o.err = err }}
}

// Stop waits for the job running when it is called, which ends as usual, and settles with
// ErrJobEngineStopped, never running it, a job not yet begun or submitted after, of any category,
// however many times it is called; nothing is left in the tracker. The bubble ending is the proof
// that every worker has exited, the engine having no other stop.
func TestJobEngine_Stop(t *testing.T) {
	for _, tc := range []struct {
		name string
		// act submits job and stops the engine, by stop, in the case's order.
		act func(e *JobEngine, stop func(), job JobDescriptor)
	}{
		{"a job queued when the engine stops", func(e *JobEngine, stop func(), job JobDescriptor) {
			e.Submit(job)
			stop()
		}},
		{"a job submitted after the engine stopped", func(e *JobEngine, stop func(), job JobDescriptor) {
			stop()
			e.Submit(job)
		}},
		{"a job of a category first used after the engine stopped", func(e *JobEngine, stop func(), job JobDescriptor) {
			stop()
			job.Category = "fresh"
			e.Submit(job)
		}},
		{"an engine stopped twice", func(e *JobEngine, stop func(), job JobDescriptor) {
			e.Submit(job)
			stop()
			stop()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tr := NewJobTracker(nil)
				e := NewJobEngine(map[string]int{"t": 1}, 1, tr)
				release := make(chan struct{})
				var running, other stopOutcome
				e.Submit(running.record("running", func() { <-release }))
				synctest.Wait()

				stopped := false
				stop := func() {
					if stopped {
						e.Stop()
						return
					}
					stopped = true
					done := make(chan struct{})
					go func() { e.Stop(); close(done) }()
					synctest.Wait()
					select {
					case <-done:
						t.Fatal("Stop returned while a job was running")
					default:
					}
					close(release)
					<-done
				}
				tc.act(e, stop, other.record("job", func() {}))

				if !running.ran || !running.finished || running.err != nil {
					t.Errorf("the running job: ran %v, finished %v, error %v; want it to end as usual", running.ran, running.finished, running.err)
				}
				if other.ran || other.finished || !errors.Is(other.err, ErrJobEngineStopped) {
					t.Errorf("the job: ran %v, finished %v, error %v; want it settled with ErrJobEngineStopped", other.ran, other.finished, other.err)
				}
				if q, a := tr.Queued(), tr.Active(); len(q)+len(a) != 0 {
					t.Errorf("left in the tracker: queued %v, active %v", q, a)
				}
			})
		})
	}
}

// Jobs submitted while the engine stops each either run and finish or are settled with
// ErrJobEngineStopped, exactly once, and none is left in the tracker.
func TestJobEngine_StopDuringSubmits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := NewJobTracker(nil)
		e := NewJobEngine(map[string]int{"a": 2}, 1, tr)
		const n = 50
		var finished, refused, other atomic.Int32
		var submitters sync.WaitGroup
		for i := range n {
			submitters.Add(1)
			go func() {
				defer submitters.Done()
				e.Submit(JobDescriptor{Category: []string{"a", "b"}[i%2], Meta: domain.JobInfo{JobID: string(rune('A' + i))},
					OnFinished: func(any) { finished.Add(1) },
					OnError: func(err error) {
						if errors.Is(err, ErrJobEngineStopped) {
							refused.Add(1)
						} else {
							other.Add(1)
						}
					}})
			}()
		}
		e.Stop()
		submitters.Wait()
		if f, r := finished.Load(), refused.Load(); f+r != n || other.Load() != 0 {
			t.Errorf("%d finished, %d refused, %d failed otherwise, of %d", f, r, other.Load(), n)
		}
		if q, a := tr.Queued(), tr.Active(); len(q)+len(a) != 0 {
			t.Errorf("left in the tracker: queued %v, active %v", q, a)
		}
	})
}
