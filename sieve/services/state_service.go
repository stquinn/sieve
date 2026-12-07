package services

import (
	"io/fs"
	"os"
	"path/filepath"
	"sieve/sieve/domain"
	"sieve/store"
	"strings"
)

// StateService manages application state (session and settings) through the
// Store interface. State items live in the State category (store/{hostname}/config/).
// Create one with NewStateService — do not construct directly.
type StateService struct {
	st        store.Store
	storePath string // library root; where store-local theme overrides live
	themes    fs.FS  // embedded builtin themes (themes/*.json)
	session   *stateFile[domain.Session]
	settings  *stateFile[domain.Settings]
}

// NewStateService creates a StateService backed by st.
// Store returns the underlying Store.
func (ss *StateService) Store() store.Store {
	return ss.st
}

// NewStateService creates a StateService backed by st. storePath locates
// store-local theme overrides ({storePath}/themes/<name>.json) and themes is the
// embedded builtin theme FS — both feed ActiveThemeVars; either may be empty/nil
// (theme resolution then falls through to an empty var set).
func NewStateService(st store.Store, storePath string, themes fs.FS) (*StateService, error) {
	if err := st.PrepareCategory(domain.State); err != nil {
		return nil, err
	}
	return &StateService{
		st:        st,
		storePath: storePath,
		themes:    themes,
		session:   &stateFile[domain.Session]{st: st, key: "session.json", parse: domain.ParseSession},
		settings:  &stateFile[domain.Settings]{st: st, key: "settings.json", parse: domain.ParseSettings, seed: true},
	}, nil
}

// ActiveThemeVars resolves the currently configured theme's effective variables:
// a store-local override file wins over the embedded builtins, and validated
// LookAndFeel overrides win over the theme's own values. Both the frontend
// stylesheet and backend diagram rendering read through this method so they see
// the same effective palette and font settings.
func (ss *StateService) ActiveThemeVars() domain.ThemeVars {
	settings := ss.LoadSettings()
	vars := domain.LoadTheme(settings.Theme, ss.loadThemeOverride(settings.Theme), ss.themes)
	for k, v := range settings.LookAndFeel.Overrides() {
		vars[k] = v
	}
	return vars
}

// loadThemeOverride reads the store-local theme override file for name, if any.
// Returns nil when no override exists or the store path is unset. Mirrors
// App.loadThemeOverride.
func (ss *StateService) loadThemeOverride(name string) []byte {
	if ss.storePath == "" || name == "" {
		return nil
	}
	data, _ := os.ReadFile(filepath.Join(ss.storePath, "themes", name+".json"))
	return data
}

// LoadSession is the session as stored, or the defaults when none is. It is the
// caller's own: changing it changes nothing held here.
func (ss *StateService) LoadSession() domain.Session {
	return ss.session.load()
}

// UpdateSession changes the session: under the session's lock it runs edit on
// the session as stored, writes the file when edit changed it, and only then
// holds what it wrote, so no other change is lost between the read and the
// write. It answers the session as stored afterwards, the caller's own. An edit
// that changes nothing writes nothing. A failed write holds nothing new and
// answers the error.
//
// edit runs inside the lock, on the stored session. It must be pure: it reads
// and writes the session it is given, calls no service, takes no lock and does
// no I/O. Whatever it needs is worked out before the call; a decision that
// depends on the session as it is now (which tab is active, where a tab sits)
// is made inside it, on the session it is given.
func (ss *StateService) UpdateSession(edit func(*domain.Session)) (domain.Session, error) {
	return ss.session.update(edit)
}

// CloseTabs closes every session tab that close matches, as domain.Session.CloseTabs closes them,
// and saves the session when any was. It reports whether any was. close runs inside
// UpdateSession's edit and is bound as edit is.
func (ss *StateService) CloseTabs(close func(domain.Tab) bool) (bool, error) {
	closed := false
	_, err := ss.UpdateSession(func(session *domain.Session) {
		var ids []string
		for _, t := range session.Tabs {
			if close(t) {
				ids = append(ids, t.ID)
			}
		}
		if len(ids) > 0 {
			session.CloseTabs(ids)
			closed = true
		}
	})
	return closed && err == nil, err
}

// RenameTabs gives every session tab of id the display name name and saves the session when any
// tab's name changed. It reports whether any did.
func (ss *StateService) RenameTabs(id, name string) (bool, error) {
	renamed := false
	_, err := ss.UpdateSession(func(session *domain.Session) {
		for i := range session.Tabs {
			if session.Tabs[i].ID == id && session.Tabs[i].DisplayName != name {
				session.Tabs[i].DisplayName, renamed = name, true
			}
		}
	})
	return renamed && err == nil, err
}

// LoadSettings is the settings as stored, merged with the defaults. It is the
// caller's own and shares no map or slice with what is held here or with what
// another caller holds. The first read with no settings file writes the
// defaults, once, so the user can inspect and edit them.
func (ss *StateService) LoadSettings() domain.Settings {
	return ss.settings.load()
}

// UpdateSettings changes the settings as UpdateSession changes the session,
// under the settings' own lock and with the same contract for edit: it runs
// inside the lock on the settings as stored, must be pure, and is handed
// everything it needs. What is held afterwards is the written file parsed
// and merged with the defaults, which is what LoadSettings answers.
func (ss *StateService) UpdateSettings(edit func(*domain.Settings)) (domain.Settings, error) {
	return ss.settings.update(edit)
}

// userDictionaryFile is where the words the user taught the spell checker live.
// A LINE-PER-WORD text file beside settings.json rather than a settings key: it
// is a growing body of data the user may want to paste into, not a knob, and
// settings.json is rewritten wholesale by the settings panel.
const userDictionaryFile = "spell-dictionary.txt"

// LoadUserDictionary returns the words the user has taught the spell checker.
// Blank lines are skipped and a missing file is an empty dictionary, not an
// error: never having taught it anything is the ordinary case.
func (ss *StateService) LoadUserDictionary() []string {
	item, err := ss.st.Load(domain.State, userDictionaryFile)
	if err != nil {
		return nil
	}
	var words []string
	for _, line := range strings.Split(string(item.Body()), "\n") {
		if word := strings.TrimSpace(line); word != "" {
			words = append(words, word)
		}
	}
	return words
}

// SaveUserDictionary replaces the file with words, one per line. The caller
// owns the set and its order — this writes what it is given.
func (ss *StateService) SaveUserDictionary(words []string) error {
	body := ""
	if len(words) > 0 {
		body = strings.Join(words, "\n") + "\n"
	}
	_, err := ss.st.CreateText(domain.State, userDictionaryFile, []byte(body))
	return err
}
