package sieve

import (
	"sieve/logger"
	"sieve/sieve/ai"
	"sieve/sieve/bound"
	"sieve/sieve/domain"
	"sieve/sieve/services"
)

// SettingsService is the settings dialog's service: the settings as the
// dialog edits them, and their save.
type SettingsService interface {
	bound.PageSettings
}

// LearnedWords is the words spelling has learned, as the settings dialog
// shows and forgets them.
type LearnedWords interface {
	Learned() []string
	Unlearn(words ...string)
}

// SettingsUpdater changes the settings and puts them in force
// (ServiceProvider.UpdateSettings).
type SettingsUpdater interface {
	UpdateSettings(edit func(*domain.Settings)) (domain.Settings, error)
}

type settingsService struct {
	state   services.StateService
	prompts *ai.PromptService
	spell   LearnedWords
	updater SettingsUpdater
}

// newSettingsService is the settings service reading the settings and the
// panel last shown from state, the AI tasks it lists timeouts for from
// prompts, and the learned words from spell, saving through updater.
func newSettingsService(state services.StateService, prompts *ai.PromptService, spell LearnedWords, updater SettingsUpdater) SettingsService {
	return &settingsService{state: state, prompts: prompts, spell: spell, updater: updater}
}

func (s *settingsService) Settings() domain.SettingsPanel {
	return domain.SettingsPanel{
		Form:         s.state.LoadSettings().Form(s.promptTimeouts()),
		LearnedWords: s.learnedWords(),
		Panel:        s.state.LoadSession().LastSettingsPanel,
	}
}

func (s *settingsService) SaveSettings(save domain.SettingsSave) error {
	settings, err := s.updater.UpdateSettings(save.Form.Apply)
	if err != nil {
		logger.Error("settings: save failed", "err", err)
		return err
	}
	logger.SetDebug(settings.Debug)
	s.unlearnRemoved(save.LearnedWords)
	if save.Panel != "" {
		if err := s.state.ShowSettingsPanel(save.Panel); err != nil {
			logger.Error("settings: could not remember the panel", "panel", save.Panel, "err", err)
		}
	}
	return nil
}

// promptTimeouts is the AI tasks the dialog lists timeouts for, by name and
// display name.
func (s *settingsService) promptTimeouts() []domain.PromptTimeout {
	var rows []domain.PromptTimeout
	for _, p := range s.prompts.ListPrompts() {
		rows = append(rows, domain.PromptTimeout{Name: p.Name, DisplayName: p.DisplayName})
	}
	return rows
}

// learnedWords is the words spelling has learned, never nil.
func (s *settingsService) learnedWords() []string {
	words := s.spell.Learned()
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
	for _, word := range s.spell.Learned() {
		if _, ok := keep[word]; !ok {
			removed = append(removed, word)
		}
	}
	if len(removed) > 0 {
		s.spell.Unlearn(removed...)
	}
}
