package ai

import (
	"fmt"
	"sync"

	"sieve/sieve/services"
)

// Job is the AI base job, the one kind of job that can be stopped: its work
// calls ai for exchanges naming the job's id (domain.Exchange.Job), so a stop
// reaches the run of a call under way (AIService.StopRun).
type Job struct {
	services.JobBase
	ai   *AIService
	work func() (any, error)
	// mu orders a stop against the job's beginning and its end, so that the
	// runs a stop marks stopped (marked) are forgotten after it.
	mu      sync.Mutex
	stopped bool
	running bool
	marked  bool
}

// NewJob is the job id whose work is work, which calls ai for exchanges naming
// id. A nil ai is a job a stop only keeps from running.
func NewJob(ai *AIService, id string, work func() (any, error)) *Job {
	return &Job{JobBase: services.JobBase{JobID: id}, ai: ai, work: work}
}

// Run runs the job's work, unless the job was stopped first, which runs nothing.
// A job stopped before its work returned fails with services.ErrJobStopped
// whatever the work answered. Once the work has returned, runs a stop marked
// stopped are forgotten (AIService.ForgetRun).
func (j *Job) Run() (any, error) {
	j.mu.Lock()
	if j.stopped {
		j.mu.Unlock()
		return nil, fmt.Errorf("job %s: %w", j.ID(), services.ErrJobStopped)
	}
	j.running = true
	j.mu.Unlock()
	defer j.end()
	result, err := j.work()
	j.mu.Lock()
	stopped := j.stopped
	j.mu.Unlock()
	if stopped {
		return nil, fmt.Errorf("job %s: %w", j.ID(), services.ErrJobStopped)
	}
	return result, err
}

// end ends the job's running and forgets the runs a stop marked.
func (j *Job) end() {
	j.mu.Lock()
	j.running = false
	marked := j.marked
	j.mu.Unlock()
	if marked {
		j.ai.ForgetRun(j.ID())
	}
}

// Stop stops the job: a job not yet run never runs its work, and the runs of a
// job running are stopped, a call under way ended and every call after it
// refused (AIService.StopRun). It always succeeds.
func (j *Job) Stop() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.stopped = true
	if j.running && j.ai != nil {
		_ = j.ai.StopRun(j.ID())
		j.marked = true
	}
	return nil
}
