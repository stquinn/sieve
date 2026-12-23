package sieve

import (
	"errors"
	"slices"
	"testing"

	"sieve/sieve/domain"
)

// fakeSettings is a settings wiring over memory, its update refused with refuse when that is set.
type fakeSettings struct {
	stored  domain.Settings
	learned []string
	panel   string
	refuse  error
}

func (f *fakeSettings) service() SettingsService {
	return newSettingsService(settingsWiring{
		load: func() domain.Settings { return f.stored },
		update: func(edit func(*domain.Settings)) (domain.Settings, error) {
			if f.refuse != nil {
				return f.stored, f.refuse
			}
			edit(&f.stored)
			return f.stored, nil
		},
		prompts: func() []domain.PromptTimeout {
			return []domain.PromptTimeout{{Name: "file", DisplayName: "Smart Filing"}}
		},
		learned: func() []string { return slices.Clone(f.learned) },
		unlearn: func(words ...string) {
			f.learned = slices.DeleteFunc(f.learned, func(w string) bool { return slices.Contains(words, w) })
		},
		panel:     func() string { return f.panel },
		showPanel: func(tab string) error { f.panel = tab; return nil },
	})
}

// The read is the form, the learned words and the panel last shown.
func TestSettingsService_ReadsWhatTheDialogDraws(t *testing.T) {
	f := &fakeSettings{stored: domain.Settings{Theme: "nord"}, learned: []string{"zzquux"}, panel: "spelling"}
	got := f.service().Settings()
	if got.Form.Theme != "nord" || got.Panel != "spelling" || !slices.Equal(got.LearnedWords, []string{"zzquux"}) {
		t.Errorf("read %+v", got)
	}
	if got.Form.PromptTimeouts[0].DisplayName != "Smart Filing" {
		t.Errorf("prompts %+v", got.Form.PromptTimeouts)
	}
	if words := (&fakeSettings{}).service().Settings().LearnedWords; words == nil {
		t.Error("no learned words read as nil, want empty")
	}
}

// A save stores the form, unlearns the learned words it does not keep without learning any, and
// remembers its panel; a blank panel leaves the one remembered.
func TestSettingsService_SaveUnlearnsTheWordsItDoesNotKeep(t *testing.T) {
	cases := []struct {
		name  string
		kept  []string
		panel string
		want  []string
		shown string
	}{
		{"an omitted word is unlearned", []string{"zzquux"}, "spelling", []string{"zzquux"}, "spelling"},
		{"keeping none unlearns all", nil, "ai", []string{}, "ai"},
		{"an unknown kept word is not learned", []string{"zzblorp", "zzquux", "zznew"}, "", []string{"zzblorp", "zzquux"}, "ink"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeSettings{learned: []string{"zzblorp", "zzquux"}, panel: "ink"}
			form := f.service().Settings().Form
			form.Theme = "nord"
			if err := f.service().SaveSettings(domain.SettingsSave{Form: form, LearnedWords: tc.kept, Panel: tc.panel}); err != nil {
				t.Fatalf("SaveSettings: %v", err)
			}
			if f.stored.Theme != "nord" {
				t.Errorf("theme %q", f.stored.Theme)
			}
			if !slices.Equal(f.learned, tc.want) {
				t.Errorf("learned %v, want %v", f.learned, tc.want)
			}
			if f.panel != tc.shown {
				t.Errorf("panel %q, want %q", f.panel, tc.shown)
			}
		})
	}
}

// A refused save says why and changes nothing else: no word is unlearned and the panel is not
// remembered.
func TestSettingsService_RefusedSaveChangesNothing(t *testing.T) {
	refusal := errors.New("settings.json is read-only")
	f := &fakeSettings{learned: []string{"zzquux"}, panel: "ink", refuse: refusal}
	err := f.service().SaveSettings(domain.SettingsSave{LearnedWords: nil, Panel: "ai"})
	if !errors.Is(err, refusal) {
		t.Fatalf("SaveSettings = %v, want the refusal", err)
	}
	if !slices.Equal(f.learned, []string{"zzquux"}) || f.panel != "ink" {
		t.Errorf("a refused save changed learned %v panel %q", f.learned, f.panel)
	}
}
