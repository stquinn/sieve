package services

import (
	"errors"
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
				eng := newTestEngine(t, map[string]int{"ai": 3}, 2, NewJobTracker())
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
		var mu sync.Mutex
		notifications := 0
		tr := NewJobTracker()
		tr.Notify = func() { mu.Lock(); notifications++; mu.Unlock() }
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
		mu.Lock()
		defer mu.Unlock()
		if notifications < 5*3 {
			t.Fatalf("expected >=15 notifications, got %d", notifications)
		}
	})
}

func TestJobEngine_PanicInWorkIsIsolated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		eng := newTestEngine(t, map[string]int{"ai": 1}, 1, NewJobTracker())
		var failed, finished bool
		eng.Submit(JobDescriptor{
			Category: "ai", Meta: domain.JobInfo{JobID: "boom"},
			Work:    func() (any, error) { panic("kaboom") },
			OnError: func(error) { failed = true },
		})
		eng.Submit(JobDescriptor{
			Category: "ai", Meta: domain.JobInfo{JobID: "after"},
			Work:       func() (any, error) { return nil, nil },
			OnFinished: func(any) { finished = true },
		})
		synctest.Wait()
		if !failed || !finished {
			t.Fatalf("the panicking job failed: %v; the job after it finished: %v", failed, finished)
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
				tr := NewJobTracker()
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
		tr := NewJobTracker()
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
