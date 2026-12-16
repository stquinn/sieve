package sieve

import (
	"sieve/sieve/ai"
	"sieve/sieve/domain"
	"sieve/sieve/services"
)

// aiTranscriber is the notebook.PageTranscriber of the AI layer: its jobs are the AI base job
// (ai.NewJob), transcribing through AIService.TranscribePage.
type aiTranscriber struct {
	ai *ai.AIService
}

func (t aiTranscriber) Tier() domain.Tier { return t.ai.Tier() }

func (t aiTranscriber) Job(id string, work func(transcribe func(uuid string, page domain.Address) (domain.PageTranscript, error)) (any, error)) services.Job {
	return ai.NewJob(t.ai, id, func(run *ai.AIService) (any, error) { return work(run.TranscribePage) })
}
