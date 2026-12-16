package services

import (
	"errors"
	"fmt"
)

// Job is a unit of work the engine runs (JobEngine.Submit). Its id is its own,
// given when the job is made, and is how the engine finds it to stop it
// (JobEngine.StopJob) and how the tracker reports it.
type Job interface {
	// ID is the job's id.
	ID() string
	// Run does the job's work and returns its result. It is called at most
	// once, on a worker of the job's category, and must return.
	Run() (any, error)
	// Stop ends the job, queued or running: a job that can be stopped returns
	// nil, and a Run under way returns an error wrapping ErrJobStopped soon
	// after, a Run not yet begun returning it at once; one that cannot returns
	// an error wrapping ErrJobNotStoppable and goes on as it was. Asked again,
	// a stop that was accepted is accepted again and changes nothing.
	Stop() error
}

// ErrJobNotStoppable is a stop asked of a job that cannot be stopped.
var ErrJobNotStoppable = errors.New("this job cannot be stopped")

// ErrJobStopped is the outcome of a job that was stopped (Job.Stop): the error
// its Run returns once a stop has ended it, and the error the engine gives a
// job it stopped while queued. Whoever settles a job's outcome recognises it
// with errors.Is.
var ErrJobStopped = errors.New("the job was stopped")

// JobBase is what every job embeds: its id, and a Stop that refuses
// (ErrJobNotStoppable). A job that can be stopped overrides Stop.
type JobBase struct {
	JobID string
}

// ID is the job's id.
func (b JobBase) ID() string { return b.JobID }

// Stop refuses: a job is not stoppable unless it says otherwise.
func (b JobBase) Stop() error { return fmt.Errorf("job %s: %w", b.JobID, ErrJobNotStoppable) }

// WorkJob is a job whose work is a function. It cannot be stopped.
type WorkJob struct {
	JobBase
	// Work is the job's work; nil is work that succeeds at once with no result.
	Work func() (any, error)
}

// NewJob is the job id whose work is work.
func NewJob(id string, work func() (any, error)) WorkJob {
	return WorkJob{JobBase: JobBase{JobID: id}, Work: work}
}

// Run runs Work.
func (j WorkJob) Run() (any, error) {
	if j.Work == nil {
		return nil, nil
	}
	return j.Work()
}
