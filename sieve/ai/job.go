package ai

import (
	"errors"

	"sieve/sieve/services"
)

// errUnavailable is the error of a Job made with no AIService.
var errUnavailable = errors.New("the AI service is unavailable")

// Job is a job that runs the AI CLI, the one kind of job that can be stopped.
// Its work makes its calls through the AIService of one run of the AI layer
// (AIRun), and Stop ends that run.
type Job struct {
	services.JobBase
	run  *AIRun
	work func(ai *AIService) (any, error)
}

// NewJob is the job id whose work is work, handed the AIService of a run of ai
// to make its calls through. A nil ai makes a job that fails with no work done.
func NewJob(ai *AIService, id string, work func(ai *AIService) (any, error)) *Job {
	j := &Job{JobBase: services.JobBase{JobID: id}, work: work}
	if ai != nil {
		j.run = ai.NewRun()
	}
	return j
}

// Run runs the job's work through its run, and ends the run.
func (j *Job) Run() (any, error) {
	if j.run == nil {
		return nil, errUnavailable
	}
	defer j.run.End()
	return j.work(j.run.Service())
}

// Stop ends the job's run.
func (j *Job) Stop() error {
	if j.run != nil {
		j.run.End()
	}
	return nil
}
