package services

import (
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"sync/atomic"

	"sieve/logger"
	"sieve/sieve/domain"
)

// queueBacklog is the per-pool buffer depth — a runaway backstop, not a tuning
// knob. Pools are effectively unbounded for Sieve's workloads; what we configure
// is worker count, not depth.
const queueBacklog = 1024

// JobDescriptor is a job and what its owner hears of it. Category is opaque
// data the engine routes on — it never switches on its meaning. Meta is how the
// tracker shows the job; its JobID is the job's id, whatever Meta says.
//
// A submitter guarantees that the job's Run returns. The engine cannot end a
// Run that does not: it holds its worker for good, and a pool whose workers are
// all held runs nothing more. Work that waits on a device, a network or a
// person carries its own deadline and returns an error once it has passed.
//
// Exactly one of OnFinished and OnError is called for a job, unless it was
// cancelled: when Run returns, or, for a job stopped while queued
// (JobEngine.StopJob), OnError with ErrJobStopped. A panic in Run is the job's
// error, given to OnError. A panic in OnFinished or OnError ends that call and
// is logged; the job's owner hears nothing more of the job. Whatever panics,
// the tracker no longer shows the job and its worker goes on to the next.
type JobDescriptor struct {
	Category   string
	Meta       domain.JobInfo
	Job        Job
	OnFinished func(result any)
	OnError    func(err error)
}

// ErrJobEngineStopped is the error a job's OnError is given when the engine was
// stopped before the job began.
var ErrJobEngineStopped = errors.New("the job engine was stopped before the job began")

// ErrNoSuchJob is a stop asked of a job the engine is neither running nor
// holding queued.
var ErrNoSuchJob = errors.New("no such job is queued or running")

// JobEngine is the one communal producer/consumer engine: a bounded worker pool
// per Category, all pools identical, differing only by configured worker count.
// Its Start and Stop are the engine's own lifecycle (domain.Lifecycle); a job
// is stopped by StopJob.
type JobEngine interface {
	domain.Lifecycle
	// Submit queues d on its Category's pool. On a stopped engine d is not run:
	// it is settled as Stop settles a job it finds queued.
	Submit(d JobDescriptor)
	// StopJob stops the job id, queued or running, by asking the job to stop
	// (Job.Stop). A queued job that stops never runs: the tracker no longer
	// shows it and its OnError is given ErrJobStopped before StopJob returns. A
	// running job's outcome arrives as any outcome does, when its Run returns
	// (ErrJobStopped). A job that refuses is left as it was and its error
	// returned (ErrJobNotStoppable). An id the engine neither runs nor holds
	// queued is ErrNoSuchJob.
	StopJob(id string) error
	// Cancel marks the job id cancelled, best-effort: a still-queued job never
	// runs (skipped at drain, removed from the tracker); a running job's Run
	// goes on to its end, but its OnFinished and OnError are not called and its
	// result is dropped.
	Cancel(id string)
}

// jobEngine is the JobEngine.
type jobEngine struct {
	tracker   *JobTracker
	defaultN  int
	sizes     map[string]int
	mu        sync.Mutex
	pools     map[string]*workerPool
	jobs      map[string]*jobEntry // job id → the job submitted under it and not yet ended
	stopped   bool
	cancelled sync.Map
}

// jobState is where a submitted job is.
type jobState int

const (
	jobQueued jobState = iota
	jobRunning
	jobEnded
)

// jobEntry is one submitted job and where it is; mu orders the job's start,
// its stop and its end.
type jobEntry struct {
	d     JobDescriptor
	mu    sync.Mutex
	state jobState
}

func NewJobEngine(sizes map[string]int, defaultN int, tracker *JobTracker) JobEngine {
	if defaultN < 1 {
		defaultN = 1
	}
	if sizes == nil {
		sizes = map[string]int{}
	}
	return &jobEngine{tracker: tracker, defaultN: defaultN, sizes: sizes, pools: map[string]*workerPool{}, jobs: map[string]*jobEntry{}}
}

func (e *jobEngine) Cancel(jobID string) {
	e.cancelled.Store(jobID, struct{}{})
}

func (e *jobEngine) takeCancelled(jobID string) bool {
	_, ok := e.cancelled.LoadAndDelete(jobID)
	return ok
}

func (e *jobEngine) Submit(d JobDescriptor) {
	d.Meta.JobID = d.Job.ID()
	en := &jobEntry{d: d}
	e.mu.Lock()
	e.jobs[d.Meta.JobID] = en
	e.mu.Unlock()
	if e.tracker != nil {
		meta := d.Meta
		meta.Category = d.Category
		e.tracker.Enqueue(meta)
	}
	if p := e.poolFor(d.Category); p == nil || !p.submit(en) {
		e.settleUnrun(en)
	}
}

func (e *jobEngine) StopJob(id string) error {
	e.mu.Lock()
	en := e.jobs[id]
	e.mu.Unlock()
	if en == nil {
		return fmt.Errorf("job %s: %w", id, ErrNoSuchJob)
	}
	en.mu.Lock()
	if en.state == jobEnded {
		en.mu.Unlock()
		return fmt.Errorf("job %s: %w", id, ErrNoSuchJob)
	}
	if err := en.d.Job.Stop(); err != nil {
		en.mu.Unlock()
		return err
	}
	queued := en.state == jobQueued
	if queued {
		en.state = jobEnded
	}
	en.mu.Unlock()
	if queued {
		e.forget(en)
		e.tellStoppedQueued(en)
	}
	return nil
}

// tellStoppedQueued tells the tracker and the owner that en was stopped before
// it ran.
func (e *jobEngine) tellStoppedQueued(en *jobEntry) {
	defer e.contain(en.d, "stopping")
	if e.tracker != nil {
		e.tracker.Finish(en.d.Meta.JobID)
	}
	if en.d.OnError != nil {
		en.d.OnError(fmt.Errorf("job %s: %w", en.d.Meta.JobID, ErrJobStopped))
	}
}

// forget drops en from the jobs the engine can find; a later job submitted
// under the same id is not dropped by it.
func (e *jobEngine) forget(en *jobEntry) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.jobs[en.d.Meta.JobID] == en {
		delete(e.jobs, en.d.Meta.JobID)
	}
}

// begin moves en from queued to running and reports whether it may run: a job
// stopped while queued may not.
func (e *jobEngine) begin(en *jobEntry) bool {
	en.mu.Lock()
	defer en.mu.Unlock()
	if en.state != jobQueued {
		return false
	}
	en.state = jobRunning
	if e.tracker != nil {
		e.tracker.Activate(en.d.Meta.JobID)
	}
	return true
}

// end marks en ended and reports whether it had ended already, stopped while
// queued, in which case its stop has already told its end.
func (e *jobEngine) end(en *jobEntry) (ended bool) {
	en.mu.Lock()
	ended = en.state == jobEnded
	en.state = jobEnded
	en.mu.Unlock()
	if !ended {
		e.forget(en)
	}
	return ended
}

// Start begins nothing: a category's pool starts its workers at the first job
// submitted to it.
func (e *jobEngine) Start() error { return nil }

// Stop ends the engine. A job already running runs to its end and has its
// OnFinished or OnError called as usual; a job queued but not begun, and every
// job submitted after, is never run: it is removed from the tracker and its
// OnError is given ErrJobEngineStopped, or, when it was cancelled, it is only
// removed from the tracker. When Stop returns, every worker of every pool has
// exited. Stop may be called more than once and concurrently with Submit. It
// must not be called from a job's Run or its owner's callbacks, whose worker it
// would wait on.
func (e *jobEngine) Stop() {
	e.mu.Lock()
	e.stopped = true
	pools := make([]*workerPool, 0, len(e.pools))
	for _, p := range e.pools {
		pools = append(pools, p)
	}
	e.mu.Unlock()
	for _, p := range pools {
		p.stop()
	}
}

// poolFor is category's pool, started on first use; nil once the engine is
// stopped and no pool for category was started before.
func (e *jobEngine) poolFor(category string) *workerPool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if p, ok := e.pools[category]; ok {
		return p
	}
	if e.stopped {
		return nil
	}
	n := e.defaultN
	if sz, ok := e.sizes[category]; ok && sz > 0 {
		n = sz
	}
	p := newWorkerPool(n, e.run, e.settleUnrun)
	e.pools[category] = p
	return p
}

// settleUnrun ends a job the engine will never run: the tracker forgets it and,
// unless it was stopped (already told) or cancelled, its OnError is given
// ErrJobEngineStopped.
func (e *jobEngine) settleUnrun(en *jobEntry) {
	d := en.d
	defer e.contain(d, "settling")
	if e.end(en) {
		return
	}
	if e.tracker != nil {
		e.tracker.Finish(d.Meta.JobID)
	}
	if e.takeCancelled(d.Meta.JobID) {
		return
	}
	if d.OnError != nil {
		d.OnError(ErrJobEngineStopped)
	}
}

// run runs en on its worker. A panic in Run is en's error; a panic anywhere
// else in it, OnFinished and OnError included, is contained to en.
func (e *jobEngine) run(en *jobEntry) {
	d := en.d
	defer e.contain(d, "running")
	if !e.begin(en) {
		return
	}
	if e.takeCancelled(d.Meta.JobID) { // cancelled while queued: never run
		e.end(en)
		if e.tracker != nil {
			e.tracker.Finish(d.Meta.JobID)
		}
		return
	}
	result, err := e.safeRun(d)
	e.end(en)
	if e.tracker != nil {
		e.tracker.Finish(d.Meta.JobID)
	}
	if e.takeCancelled(d.Meta.JobID) { // cancelled while active: drop the result
		return
	}
	if err != nil {
		if d.OnError != nil {
			d.OnError(err)
		}
		return
	}
	if d.OnFinished != nil {
		d.OnFinished(result)
	}
}

// contain is deferred around what the engine does with d, its running or its
// settling: a panic is recovered, logged with d's id, label and category, and d
// is taken off the tracker.
func (e *jobEngine) contain(d JobDescriptor, during string) {
	r := recover()
	if r == nil {
		return
	}
	e.logPanic(d, during, r)
	if e.tracker != nil {
		e.tracker.Finish(d.Meta.JobID)
	}
}

// safeRun runs d's job, a panic in it logged and made its error.
func (e *jobEngine) safeRun(d JobDescriptor) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			e.logPanic(d, "Run", r)
			err = fmt.Errorf("job panicked: %v", r)
		}
	}()
	return d.Job.Run()
}

// logPanic logs r, a panic in what d's during names, with d's id, label and
// category and the stack it was raised on.
func (e *jobEngine) logPanic(d JobDescriptor, during string, r any) {
	logger.Error("job engine: a job panicked", "during", during, "job", d.Meta.JobID, "label", d.Meta.Label,
		"category", d.Category, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
}

// workerPool is N goroutines draining one buffered channel. All categories use
// the same implementation; only n differs. Once stopped, a worker hands each job
// it still drains to settle instead of run.
type workerPool struct {
	jobs     chan *jobEntry
	run      func(*jobEntry)
	settle   func(*jobEntry)
	workers  sync.WaitGroup
	stopping atomic.Bool
	// mu is held to send on jobs and to close it: read-held by submit, held by
	// stop.
	mu     sync.RWMutex
	closed bool
}

func newWorkerPool(n int, run, settle func(*jobEntry)) *workerPool {
	if n < 1 {
		n = 1
	}
	p := &workerPool{jobs: make(chan *jobEntry, queueBacklog), run: run, settle: settle}
	p.workers.Add(n)
	for i := 0; i < n; i++ {
		go p.work()
	}
	return p
}

// work is one worker: it takes jobs until the pool is stopped and drained.
func (p *workerPool) work() {
	defer p.workers.Done()
	for d := range p.jobs {
		if p.stopping.Load() {
			p.settle(d)
		} else {
			p.run(d)
		}
	}
}

// submit queues d and reports whether it did; a stopped pool queues nothing.
func (p *workerPool) submit(d *jobEntry) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closed {
		return false
	}
	p.jobs <- d
	return true
}

// stop has every job not yet begun settled rather than run, and returns once
// every worker has exited.
func (p *workerPool) stop() {
	p.stopping.Store(true)
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.jobs)
	}
	p.mu.Unlock()
	p.workers.Wait()
}
