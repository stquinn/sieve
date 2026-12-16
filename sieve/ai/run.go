package ai

import (
	"context"
	"errors"
)

// errStopped is a call refused or ended because its run was ended.
var errStopped = errors.New("the AI run was ended")

// AIRun is one run of the AI layer: the calls made through its Service go
// through it, and End ends it. Once ended, a CLI process under way is killed,
// its MCP token is refused at once, and every call after is refused.
type AIRun struct {
	service AIService
	end     context.CancelFunc
}

// NewRun is a run of s.
func (s *AIService) NewRun() *AIRun {
	stop, end := context.WithCancel(context.Background())
	r := &AIRun{service: *s, end: end}
	r.service.stop = stop
	return r
}

// Service is the AIService the run's calls are made through.
func (r *AIRun) Service() *AIService { return &r.service }

// End ends the run; ending it again does nothing.
func (r *AIRun) End() { r.end() }
