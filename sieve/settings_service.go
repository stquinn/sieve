package sieve

import (
	"sieve/logger"
	"sieve/sieve/bound"
	"sieve/sieve/domain"
)

// SettingsService is the settings dialog's service: the settings as the
// dialog edits them, and their save.
type SettingsService interface {
	bound.PageSettings
}

// settingsWiring is what a settings service reads and writes through.
type settingsWiring struct {
	// load is the settings stored now.
	load func() domain.Settings
	// update changes the settings and puts them in force
	// (ServiceProvider.UpdateSettings).
	update func(edit func(*domain.Settings)) (domain.Settings, error)
	// prompts is the AI tasks the dialog lists timeouts for.
	prompts func() []domain.PromptTimeout
	// learned is the words spelling has learned; unlearn forgets words.
	learned func() []string
	unlearn func(words ...string)
	// panel is the settings panel last shown; showPanel records one.
	panel     func() string
	showPanel func(tab string) error
}

type settingsService struct {
	w settingsWiring
}

// newSettingsService is the settings service over w.
func newSettingsService(w settingsWiring) SettingsService {
	return &settingsService{w: w}
}

func (s *settingsService) Settings() domain.SettingsPanel {
	return domain.SettingsPanel{
		Form:         s.w.load().Form(s.w.prompts()),
		LearnedWords: s.learnedWords(),
		Panel:        s.w.panel(),
	}
}

func (s *settingsService) SaveSettings(save domain.SettingsSave) error {
	settings, err := s.w.update(save.Form.Apply)
	if err != nil {
		logger.Error("settings: save failed", "err", err)
		return err
	}
	logger.SetDebug(settings.Debug)
	s.unlearnRemoved(save.LearnedWords)
	if save.Panel != "" {
		if err := s.w.showPanel(save.Panel); err != nil {
			logger.Error("settings: could not remember the panel", "panel", save.Panel, "err", err)
		}
	}
	return nil
}

// learnedWords is the words spelling has learned, never nil.
func (s *settingsService) learnedWords() []string {
	words := s.w.learned()
	if words == nil {
		return []string{}
	}
	return words
}

// unlearnRemoved unlearns, in one call, every learned word kept does not hold.
// It never learns a word.
func (s *settingsService) unlearnRemoved(kept []string) {
	keep := make(map[string]struct{}, len(kept))
	for _, word := range kept {
		keep[word] = struct{}{}
	}
	var removed []string
	for _, word := range s.w.learned() {
		if _, ok := keep[word]; !ok {
			removed = append(removed, word)
		}
	}
	if len(removed) > 0 {
		s.w.unlearn(removed...)
	}
}
