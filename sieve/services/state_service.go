package services

import (
	"io/fs"
	"os"
	"path/filepath"
	"sieve/sieve/domain"
	"sieve/store"
	"strings"
)

// StateService keeps the library's state on this machine: the session (the
// tabs, the panels, the window) and the settings, through the Store, in the
// State category (store/{hostname}/config/). Every write of the session is
// published once written as a SessionWritten, and every write of the settings as
// a SettingsWritten, each inside the write, so writes are heard in the order
// they were made. A hearer of either must not write what it is told of.
type StateService interface {
	// Store is the store the state is kept in.
	Store() store.Store
	// ActiveThemeVars resolves the currently configured theme's effective
	// variables: a store-local override file wins over the embedded builtins,
	// and validated LookAndFeel overrides win over the theme's own values. Both
	// the frontend stylesheet and backend diagram rendering read through it, so
	// they see the same effective palette and font settings.
	ActiveThemeVars() domain.ThemeVars
	// LoadSession is the session as stored, or the defaults when none is. It is
	// the caller's own: changing it changes nothing held here.
	LoadSession() domain.Session
	// UpdateSession changes the session: under the session's lock it runs edit
	// on the session as stored, writes the file when edit changed it, and only
	// then holds what it wrote, so no other change is lost between the read and
	// the write. It answers the session as stored afterwards, the caller's own.
	// An edit that changes nothing writes nothing and tells nothing. A failed
	// write holds nothing new and answers the error.
	//
	// edit runs inside the lock, on the stored session. It must be pure: it
	// reads and writes the session it is given, calls no service, takes no lock
	// and does no I/O. Whatever it needs is worked out before the call; a
	// decision that depends on the session as it is now (which tab is active,
	// where a tab sits) is made inside it, on the session it is given.
	UpdateSession(edit func(*domain.Session)) (domain.Session, error)
	// CloseTabs closes every session tab that close matches, as
	// domain.Session.CloseTabs closes them, and saves the session when any was.
	// It reports whether any was. close runs inside UpdateSession's edit and is
	// bound as edit is.
	CloseTabs(close func(domain.Tab) bool) (bool, error)
	// TogglePanel shows panel when the session hides it and hides it when it shows it
	// (domain.Session.TogglePanel), and saves the session.
	TogglePanel(panel domain.Panel) error
	// Resize gives the session's panels the sizes given (domain.Session.Resize), and saves the
	// session.
	Resize(sizes domain.PanelSizes) error
	// ShowSettingsPanel records tab as the settings panel last shown, which the settings dialog
	// opens on, and saves the session.
	ShowSettingsPanel(tab string) error
	// SetFolderOpen records the sidebar tree's row id, a folder or a domain.TreeItem, as expanded or
	// collapsed (domain.Session.SetFolderOpen), and saves the session.
	SetFolderOpen(id string, open bool) error
	// RenameTabs gives every session tab of id the display name name and saves
	// the session when any tab's name changed. It reports whether any did.
	RenameTabs(id, name string) (bool, error)
	// UpdateTab applies change to the session's tab of id and saves the session;
	// a session with no tab of id changes nothing. change runs inside
	// UpdateSession's edit and is bound as edit is.
	UpdateTab(id string, change func(*domain.Tab)) error
	// LoadSettings is the settings as stored, merged with the defaults. It is
	// the caller's own and shares no map or slice with what is held here or
	// with what another caller holds. The first read with no settings file
	// writes the defaults, once, so the user can inspect and edit them.
	LoadSettings() domain.Settings
	// UpdateSettings changes the settings as UpdateSession changes the session,
	// under the settings' own lock and with the same contract for edit: it runs
	// inside the lock on the settings as stored, must be pure, and is handed
	// everything it needs. What is held afterwards is the written file parsed
	// and merged with the defaults, which is what LoadSettings answers.
	UpdateSettings(edit func(*domain.Settings)) (domain.Settings, error)
	// LoadUserDictionary returns the words the user has taught the spell
	// checker. Blank lines are skipped and a missing file is an empty
	// dictionary, not an error.
	LoadUserDictionary() []string
	// SaveUserDictionary replaces the dictionary with words, one per line. The
	// caller owns the set and its order: this writes what it is given.
	SaveUserDictionary(words []string) error
}

// SessionWritten is a write of the session, once it is written: what was
// stored before the write and what is stored now, each the hearer's own. Only Go
// hears it: what the page is told of the session is the workspace's to say.
type SessionWritten struct {
	Before, After domain.Session
}

func (SessionWritten) EventName() domain.EventName { return "" }

// SettingsWritten is a write of the settings, once it is written: what was
// stored before the write and what is stored now, each the hearer's own. Only Go
// hears it: what the page is told of the settings is the workspace's to say.
type SettingsWritten struct {
	Before, After domain.Settings
}

func (SettingsWritten) EventName() domain.EventName { return "" }

type stateService struct {
	st        store.Store
	storePath string // library root; where store-local theme overrides live
	themes    fs.FS  // embedded builtin themes (themes/*.json)
	session   *stateFile[domain.Session]
	settings  *stateFile[domain.Settings]
}

func (ss *stateService) Store() store.Store {
	return ss.st
}

// NewStateService is the StateService of st. storePath locates store-local
// theme overrides ({storePath}/themes/<name>.json) and themes is the embedded
// builtin theme FS; either may be empty or nil, and theme resolution then
// falls through to an empty var set. Every write is published to events; nil
// publishes none.
func NewStateService(st store.Store, storePath string, themes fs.FS, events domain.EventPublisher) (StateService, error) {
	if err := st.PrepareCategory(domain.State); err != nil {
		return nil, err
	}
	ss := &stateService{
		st:        st,
		storePath: storePath,
		themes:    themes,
		session:   &stateFile[domain.Session]{st: st, key: "session.json", parse: domain.ParseSession},
		settings:  &stateFile[domain.Settings]{st: st, key: "settings.json", parse: domain.ParseSettings, seed: true},
	}
	if events != nil {
		ss.session.written = func(before, after domain.Session) {
			events.Publish(SessionWritten{Before: before, After: after})
		}
		ss.settings.written = func(before, after domain.Settings) {
			events.Publish(SettingsWritten{Before: before, After: after})
		}
	}
	return ss, nil
}

func (ss *stateService) ActiveThemeVars() domain.ThemeVars {
	settings := ss.LoadSettings()
	vars := domain.LoadTheme(settings.Theme, ss.loadThemeOverride(settings.Theme), ss.themes)
	for k, v := range settings.LookAndFeel.Overrides() {
		vars[k] = v
	}
	return vars
}

// loadThemeOverride reads the store-local theme override file for name, if any.
// Returns nil when no override exists or the store path is unset.
func (ss *stateService) loadThemeOverride(name string) []byte {
	if ss.storePath == "" || name == "" {
		return nil
	}
	data, _ := os.ReadFile(filepath.Join(ss.storePath, "themes", name+".json"))
	return data
}

func (ss *stateService) LoadSession() domain.Session {
	return ss.session.load()
}

func (ss *stateService) UpdateSession(edit func(*domain.Session)) (domain.Session, error) {
	return ss.session.update(edit)
}

func (ss *stateService) CloseTabs(close func(domain.Tab) bool) (bool, error) {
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

func (ss *stateService) RenameTabs(id, name string) (bool, error) {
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

func (ss *stateService) UpdateTab(id string, change func(*domain.Tab)) error {
	_, err := ss.UpdateSession(func(session *domain.Session) {
		for i := range session.Tabs {
			if session.Tabs[i].ID == id {
				change(&session.Tabs[i])
				return
			}
		}
	})
	return err
}

func (ss *stateService) TogglePanel(panel domain.Panel) error {
	_, err := ss.UpdateSession(func(session *domain.Session) { session.TogglePanel(panel) })
	return err
}

func (ss *stateService) Resize(sizes domain.PanelSizes) error {
	_, err := ss.UpdateSession(func(session *domain.Session) { session.Resize(sizes) })
	return err
}

func (ss *stateService) ShowSettingsPanel(tab string) error {
	_, err := ss.UpdateSession(func(session *domain.Session) { session.LastSettingsPanel = tab })
	return err
}

func (ss *stateService) SetFolderOpen(id string, open bool) error {
	_, err := ss.UpdateSession(func(session *domain.Session) { session.SetFolderOpen(id, open) })
	return err
}

func (ss *stateService) LoadSettings() domain.Settings {
	return ss.settings.load()
}

func (ss *stateService) UpdateSettings(edit func(*domain.Settings)) (domain.Settings, error) {
	return ss.settings.update(edit)
}

// userDictionaryFile is where the words the user taught the spell checker live.
// A LINE-PER-WORD text file beside settings.json rather than a settings key: it
// is a growing body of data the user may want to paste into, not a knob, and
// settings.json is rewritten wholesale by the settings panel.
const userDictionaryFile = "spell-dictionary.txt"

func (ss *stateService) LoadUserDictionary() []string {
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

func (ss *stateService) SaveUserDictionary(words []string) error {
	body := ""
	if len(words) > 0 {
		body = strings.Join(words, "\n") + "\n"
	}
	_, err := ss.st.CreateText(domain.State, userDictionaryFile, []byte(body))
	return err
}
