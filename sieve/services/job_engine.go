package services

import (
	"context"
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

// JobDescriptor is the unit of work the engine runs. Category is opaque data the
// engine routes on — it never switches on its meaning.
//
// A submitter guarantees that Work returns. The engine cannot stop a Work that
// does not: it holds its worker for good, and a pool whose workers are all held
// runs nothing more. Work that waits on a device, a network or a person carries
// its own deadline and returns an error once it has passed.
//
// Ctx, when set, is the job's run: a job whose Ctx is done before it begins is
// never run, and its OnError is given Ctx's error. Work is handed nothing of it;
// a submitter that wants Work to end with Ctx closes over it.
//
// Exactly one of OnFinished and OnError is called when Work returns, unless the
// job was cancelled. A panic in Work is the job's error, given to OnError. A
// panic in OnFinished or OnError ends that call and is logged; the job's owner
// hears nothing more of the job, and OnError is never called after OnFinished.
// Whatever panics, the tracker no longer shows the job and its worker goes on to
// the next.
type JobDescriptor struct {
	Category   string
	Meta       domain.JobInfo
	Ctx        context.Context
	Work       func() (any, error)
	OnFinished func(result any)
	OnError    func(err error)
}

// ErrJobEngineStopped is the error a job's OnError is given when the engine was
// stopped before the job began.
var ErrJobEngineStopped = errors.New("the job engine was stopped before the job began")

// JobEngine is the one communal producer/consumer engine: a bounded worker pool
// per Category, all pools identical, differing only by configured worker count.
type JobEngine struct {
	tracker   *JobTracker
	defaultN  int
	sizes     map[string]int
	mu        sync.Mutex
	pools     map[string]*workerPool
	stopped   bool
	cancelled sync.Map
}

func NewJobEngine(sizes map[string]int, defaultN int, tracker *JobTracker) *JobEngine {
	if defaultN < 1 {
		defaultN = 1
	}
	if sizes == nil {
		sizes = map[string]int{}
	}
	return &JobEngine{tracker: tracker, defaultN: defaultN, sizes: sizes, pools: map[string]*workerPool{}}
}

// Cancel marks jobID cancelled, best-effort: a still-queued job never runs
// (skipped at drain, removed from the tracker); an active job completes its
// Work — an in-flight CLI process is NOT interrupted, it runs to its own
// timeout — but its OnFinished/OnError are suppressed and the result dropped.
func (e *JobEngine) Cancel(jobID string) {
	e.cancelled.Store(jobID, struct{}{})
}

func (e *JobEngine) takeCancelled(jobID string) bool {
	_, ok := e.cancelled.LoadAndDelete(jobID)
	return ok
}

// Submit queues d on its Category's pool. On a stopped engine d is not run: it
// is settled as Stop settles a job it finds queued.
func (e *JobEngine) Submit(d JobDescriptor) {
	if e.tracker != nil {
		meta := d.Meta
		meta.Category = d.Category
		e.tracker.Enqueue(meta)
	}
	if p := e.poolFor(d.Category); p == nil || !p.submit(d) {
		e.settleUnrun(d)
	}
}

// Start begins nothing: a category's pool starts its workers at the first job
// submitted to it. It makes JobEngine a domain.Lifecycle, whose Stop drains it.
func (e *JobEngine) Start() error { return nil }

// Stop ends the engine. A job already running runs to its end and has its
// OnFinished or OnError called as usual; a job queued but not begun, and every
// job submitted after, is never run: it is removed from the tracker and its
// OnError is given ErrJobEngineStopped, or, when it was cancelled, it is only
// removed from the tracker. When Stop returns, every worker of every pool has
// exited. Stop may be called more than once and concurrently with Submit. It
// must not be called from a job's Work, OnFinished or OnError, whose worker it
// would wait on.
func (e *JobEngine) Stop() {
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
func (e *JobEngine) poolFor(category string) *workerPool {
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
// unless it was cancelled, its OnError is given ErrJobEngineStopped.
func (e *JobEngine) settleUnrun(d JobDescriptor) {
	defer e.contain(d, "settling")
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

// run runs d on its worker. A panic in Work is d's error; a panic anywhere else
// in it, OnFinished and OnError included, is contained to d.
func (e *JobEngine) run(d JobDescriptor) {
	defer e.contain(d, "running")
	if e.takeCancelled(d.Meta.JobID) { // cancelled while queued: never run
		if e.tracker != nil {
			e.tracker.Finish(d.Meta.JobID)
		}
		return
	}
	if d.Ctx != nil && d.Ctx.Err() != nil { // its run ended while it was queued: never run
		if e.tracker != nil {
			e.tracker.Finish(d.Meta.JobID)
		}
		if d.OnError != nil {
			d.OnError(d.Ctx.Err())
		}
		return
	}
	if e.tracker != nil {
		e.tracker.Activate(d.Meta.JobID)
	}
	result, err := e.safeWork(d)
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
func (e *JobEngine) contain(d JobDescriptor, during string) {
	r := recover()
	if r == nil {
		return
	}
	e.logPanic(d, during, r)
	if e.tracker != nil {
		e.tracker.Finish(d.Meta.JobID)
	}
}

// safeWork runs d's Work, a panic in it logged and made its error. A nil Work is
// an immediate success.
func (e *JobEngine) safeWork(d JobDescriptor) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			e.logPanic(d, "Work", r)
			err = fmt.Errorf("job panicked: %v", r)
		}
	}()
	if d.Work == nil {
		return nil, nil
	}
	return d.Work()
}

// logPanic logs r, a panic in what d's during names, with d's id, label and
// category and the stack it was raised on.
func (e *JobEngine) logPanic(d JobDescriptor, during string, r any) {
	logger.Error("job engine: a job panicked", "during", during, "job", d.Meta.JobID, "label", d.Meta.Label,
		"category", d.Category, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
}

// workerPool is N goroutines draining one buffered channel. All categories use
// the same implementation; only n differs. Once stopped, a worker hands each job
// it still drains to settle instead of run.
type workerPool struct {
	jobs     chan JobDescriptor
	run      func(JobDescriptor)
	settle   func(JobDescriptor)
	workers  sync.WaitGroup
	stopping atomic.Bool
	// mu is held to send on jobs and to close it: read-held by submit, held by
	// stop.
	mu     sync.RWMutex
	closed bool
}

func newWorkerPool(n int, run, settle func(JobDescriptor)) *workerPool {
	if n < 1 {
		n = 1
	}
	p := &workerPool{jobs: make(chan JobDescriptor, queueBacklog), run: run, settle: settle}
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
func (p *workerPool) submit(d JobDescriptor) bool {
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
