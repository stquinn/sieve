package services

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/fstest"

	"sieve/sieve/domain"
	"sieve/sieve/eventtest"
	"sieve/store"
	"sieve/store/filestore"
)

func newTestStateService(t *testing.T, storePath string, themes any) (StateService, string) {
	t.Helper()
	if storePath == "" {
		storePath = t.TempDir()
	}
	fs, err := filestore.NewFileStore(storePath, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	var themeFS fstest.MapFS
	if m, ok := themes.(fstest.MapFS); ok {
		themeFS = m
	}
	ss, err := NewStateService(fs, storePath, themeFS, nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	return ss, storePath
}

// A store-local theme override file wins over the embedded builtins, and
// metadata keys (leading underscore) are stripped from the resolved vars.
func TestStateService_ActiveThemeVars_storeOverrideWins(t *testing.T) {
	ss, storePath := newTestStateService(t, "", fstest.MapFS{
		"themes/custom.json": {Data: []byte(`{"bg":"#ffffff"}`)}, // builtin, should lose
	})

	themesDir := filepath.Join(storePath, "themes")
	if err := os.MkdirAll(themesDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(themesDir, "custom.json"),
		[]byte(`{"bg":"#101010","fg":"#eeeeee","_name":"Custom"}`), 0o644); err != nil {
		t.Fatalf("write override: %v", err)
	}

	if _, err := ss.UpdateSettings(func(settings *domain.Settings) { settings.Theme = "custom" }); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}

	vars := ss.ActiveThemeVars()
	if vars["bg"] != "#101010" {
		t.Errorf("bg: got %q, want store-local override #101010", vars["bg"])
	}
	if vars["fg"] != "#eeeeee" {
		t.Errorf("fg: got %q, want #eeeeee", vars["fg"])
	}
	if _, ok := vars["_name"]; ok {
		t.Error("metadata key _name must be stripped")
	}
}

// With no store-local override, resolution falls through to the embedded builtins.
func TestStateService_ActiveThemeVars_embeddedFallback(t *testing.T) {
	ss, _ := newTestStateService(t, "", fstest.MapFS{
		"themes/tokyonight.json": {Data: []byte(`{"bg":"#1a1b26"}`)},
	})

	if _, err := ss.UpdateSettings(func(settings *domain.Settings) { settings.Theme = "tokyonight" }); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}

	if got := ss.ActiveThemeVars()["bg"]; got != "#1a1b26" {
		t.Errorf("bg: got %q, want embedded #1a1b26", got)
	}
}

// Valid LookAndFeel overrides win over the theme's own values, invalid ones are
// ignored so the theme value survives, and un-overridden keys stay intact.
func TestStateService_ActiveThemeVars_lookAndFeelOverrides(t *testing.T) {
	ss, _ := newTestStateService(t, "", fstest.MapFS{
		"themes/tokyonight.json": {Data: []byte(`{"bg":"#1a1b26","monoFont":"JetBrains Mono","editorFont":"Inter"}`)},
	})

	if _, err := ss.UpdateSettings(func(settings *domain.Settings) {
		settings.Theme = "tokyonight"
		settings.LookAndFeel.MonoFont = `"Cascadia Code", monospace`
		settings.LookAndFeel.EditorFont = `bad; font: injection`
	}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}

	vars := ss.ActiveThemeVars()
	if vars["monoFont"] != `"Cascadia Code", monospace` {
		t.Errorf("monoFont: got %q, want LookAndFeel override", vars["monoFont"])
	}
	if vars["editorFont"] != "Inter" {
		t.Errorf("editorFont: got %q, want theme value Inter (invalid override dropped)", vars["editorFont"])
	}
	if vars["bg"] != "#1a1b26" {
		t.Errorf("bg: got %q, want #1a1b26", vars["bg"])
	}
}

// The user dictionary is a line-per-word file the StateService owns. It reads
// back what it wrote, an unwritten one is empty rather than an error, and blank
// lines a hand edit leaves behind are skipped.
func TestStateService_UserDictionaryRoundTrip(t *testing.T) {
	ss, _ := newTestStateService(t, "", nil)

	if words := ss.LoadUserDictionary(); len(words) != 0 {
		t.Errorf("a store with no dictionary returned %v, want none", words)
	}
	if err := ss.SaveUserDictionary([]string{"zzblorp", "zzquux"}); err != nil {
		t.Fatalf("SaveUserDictionary: %v", err)
	}
	if got := ss.LoadUserDictionary(); !slices.Equal(got, []string{"zzblorp", "zzquux"}) {
		t.Errorf("LoadUserDictionary = %v, want the two words written", got)
	}

	if err := ss.SaveUserDictionary([]string{"", "  zzblorp  ", ""}); err != nil {
		t.Fatalf("SaveUserDictionary: %v", err)
	}
	if got := ss.LoadUserDictionary(); !slices.Equal(got, []string{"zzblorp"}) {
		t.Errorf("LoadUserDictionary = %v, want blank lines skipped and the word trimmed", got)
	}

	if err := ss.SaveUserDictionary(nil); err != nil {
		t.Fatalf("SaveUserDictionary(nil): %v", err)
	}
	if got := ss.LoadUserDictionary(); len(got) != 0 {
		t.Errorf("LoadUserDictionary = %v, want an emptied dictionary", got)
	}
}

// countedStore is a store whose writes to the State category are counted and,
// while failing is set, refused.
type countedStore struct {
	store.Store
	mu      sync.Mutex
	writes  int
	failing bool
}

func (c *countedStore) CreateText(cat store.Category, key string, body []byte) (store.Storable, error) {
	if cat == domain.State {
		c.mu.Lock()
		failing := c.failing
		if !failing {
			c.writes++
		}
		c.mu.Unlock()
		if failing {
			return nil, errors.New("disk full")
		}
	}
	return c.Store.CreateText(cat, key, body)
}

func (c *countedStore) written() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writes
}

func (c *countedStore) fail(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failing = on
}

// newCountedStateService is a StateService over a fresh store whose state
// writes are counted and published to told, and a second StateService over the
// same files.
func newCountedStateService(t *testing.T, told domain.EventPublisher) (StateService, *countedStore, func() StateService) {
	t.Helper()
	ss, root := newTestStateService(t, "", nil)
	counted := &countedStore{Store: ss.Store()}
	ss, err := NewStateService(counted, root, nil, told)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	reopened := func() StateService {
		fresh, _ := newTestStateService(t, root, nil)
		return fresh
	}
	return ss, counted, reopened
}

// stateRounds is how many times each writer changes its field in the
// concurrency tests.
func stateRounds() int {
	if raceDetector {
		return 20
	}
	return 50
}

// Many writers each changing a different field of the session, while others
// read it, all keep their change: every field ends at its writer's last value,
// and the file holds what the service answers. The writes are told in the order
// they were made: each told write starts from the one told before it, and the
// last told is what is held.
func TestStateService_ConcurrentSessionChangesAllKeepTheirField(t *testing.T) {
	fields := []struct {
		name string
		set  func(*domain.Session, int)
		get  func(domain.Session) int
	}{
		{"sidebar width", func(s *domain.Session, v int) { s.SidebarWidth = v }, func(s domain.Session) int { return s.SidebarWidth }},
		{"meta width", func(s *domain.Session, v int) { s.MetaWidth = v }, func(s domain.Session) int { return s.MetaWidth }},
		{"ask panel height", func(s *domain.Session, v int) { s.AskPanelHeight = v }, func(s domain.Session) int { return s.AskPanelHeight }},
		{"window x", func(s *domain.Session, v int) { s.Window.X = v }, func(s domain.Session) int { return s.Window.X }},
		{"window y", func(s *domain.Session, v int) { s.Window.Y = v }, func(s domain.Session) int { return s.Window.Y }},
		{"window width", func(s *domain.Session, v int) { s.Window.Width = v }, func(s domain.Session) int { return s.Window.Width }},
		{"window height", func(s *domain.Session, v int) { s.Window.Height = v }, func(s domain.Session) int { return s.Window.Height }},
	}
	told := &eventtest.Recorder{}
	ss, _, reopened := newCountedStateService(t, told)
	rounds := stateRounds()

	var wg sync.WaitGroup
	for _, field := range fields {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for round := 1; round <= rounds; round++ {
				if _, err := ss.UpdateSession(func(s *domain.Session) { field.set(s, round) }); err != nil {
					t.Errorf("%s: %v", field.name, err)
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			for range rounds {
				ss.LoadSession()
			}
		}()
	}
	wg.Wait()

	held := ss.LoadSession()
	for _, field := range fields {
		if got := field.get(held); got != rounds {
			t.Errorf("%s = %d, want %d: a change was lost", field.name, got, rounds)
		}
	}
	if stored := reopened().LoadSession(); !reflect.DeepEqual(stored, held) {
		t.Errorf("the file holds %+v, the service answers %+v", stored, held)
	}
	written := (eventtest.Of[SessionWritten]{Recorder: told}).All()
	for i := 1; i < len(written); i++ {
		if !reflect.DeepEqual(written[i].Before, written[i-1].After) {
			t.Fatalf("write %d was told starting from %+v, but the write told before it left %+v", i, written[i].Before, written[i-1].After)
		}
	}
	if len(written) == 0 || !reflect.DeepEqual(written[len(written)-1].After, held) {
		t.Errorf("the last write told is not what is held")
	}
}

// The same for the settings: no writer's field is lost, and the file holds
// what the service answers.
func TestStateService_ConcurrentSettingsChangesAllKeepTheirField(t *testing.T) {
	fields := []struct {
		name string
		set  func(*domain.Settings, int)
		get  func(domain.Settings) int
	}{
		{"cli timeout", func(s *domain.Settings, v int) { s.CLITimeoutLong = v }, func(s domain.Settings) int { return s.CLITimeoutLong }},
		{"autosave debounce", func(s *domain.Settings, v int) { s.AutosaveDebounce = v }, func(s domain.Settings) int { return s.AutosaveDebounce }},
		{"history versions", func(s *domain.Settings, v int) { s.MaxHistoryVersions = v }, func(s domain.Settings) int { return s.MaxHistoryVersions }},
		{"attachment bytes", func(s *domain.Settings, v int) { s.MaxAttachmentBytes = v }, func(s domain.Settings) int { return s.MaxAttachmentBytes }},
		{"ink settle", func(s *domain.Settings, v int) { s.Ink.SettleSeconds = v }, func(s domain.Settings) int { return s.Ink.SettleSeconds }},
		{"chat settle", func(s *domain.Settings, v int) { s.Chat.SettleSeconds = v }, func(s domain.Settings) int { return s.Chat.SettleSeconds }},
		{"worker pool", func(s *domain.Settings, v int) {
			s.WorkerPools = maps.Clone(s.WorkerPools)
			if s.WorkerPools == nil {
				s.WorkerPools = map[string]int{}
			}
			s.WorkerPools["ai"] = v
		}, func(s domain.Settings) int { return s.WorkerPools["ai"] }},
		{"prompt timeout", func(s *domain.Settings, v int) {
			s.PromptTimeouts = map[string]int{"note-meta": v}
		}, func(s domain.Settings) int { return s.PromptTimeouts["note-meta"] }},
	}
	ss, _, reopened := newCountedStateService(t, nil)
	rounds := stateRounds()

	var wg sync.WaitGroup
	for _, field := range fields {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for round := 1; round <= rounds; round++ {
				if _, err := ss.UpdateSettings(func(s *domain.Settings) { field.set(s, round) }); err != nil {
					t.Errorf("%s: %v", field.name, err)
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			for range rounds {
				ss.ActiveThemeVars()
			}
		}()
	}
	wg.Wait()

	held := ss.LoadSettings()
	for _, field := range fields {
		if got := field.get(held); got != rounds {
			t.Errorf("%s = %d, want %d: a change was lost", field.name, got, rounds)
		}
	}
	if stored := reopened().LoadSettings(); !reflect.DeepEqual(stored, held) {
		t.Errorf("the file holds %+v, the service answers %+v", stored, held)
	}
}

// A change whose write fails answers the error and leaves what the service
// holds as it was; an edit that changes nothing writes nothing. Only a write is
// published, once.
func TestStateService_UpdateWritesAndTellsOnlyAChangeAndHoldsOnlyWhatWasWritten(t *testing.T) {
	told := &eventtest.Recorder{}
	ss, counted, _ := newCountedStateService(t, told)
	for _, tc := range []struct {
		name      string
		set       func(v int) error
		get       func() int
		unchanged func() error
		// told is how many writes were published so far.
		told func() int
	}{
		{
			"session",
			func(v int) error {
				_, err := ss.UpdateSession(func(s *domain.Session) { s.SidebarWidth = v })
				return err
			},
			func() int { return ss.LoadSession().SidebarWidth },
			func() error {
				_, err := ss.UpdateSession(func(s *domain.Session) { s.Tabs = slices.Clone(s.Tabs) })
				return err
			},
			func() int { return len((eventtest.Of[SessionWritten]{Recorder: told}).All()) },
		},
		{
			"settings",
			func(v int) error {
				_, err := ss.UpdateSettings(func(s *domain.Settings) { s.CLITimeoutLong = v })
				return err
			},
			func() int { return ss.LoadSettings().CLITimeoutLong },
			func() error {
				_, err := ss.UpdateSettings(func(s *domain.Settings) { s.WorkerPools = maps.Clone(s.WorkerPools) })
				return err
			},
			func() int { return len((eventtest.Of[SettingsWritten]{Recorder: told}).All()) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.set(400); err != nil {
				t.Fatal(err)
			}
			before := counted.written()
			if err := tc.unchanged(); err != nil {
				t.Fatal(err)
			}
			if got := counted.written(); got != before {
				t.Errorf("an edit that changed nothing wrote %d times", got-before)
			}

			counted.fail(true)
			err := tc.set(500)
			counted.fail(false)
			if err == nil {
				t.Fatal("a failed write answered no error")
			}
			if got := tc.get(); got != 400 {
				t.Errorf("after a failed write the service holds %d, want 400 as stored", got)
			}
			if got := tc.told(); got != 1 {
				t.Errorf("%d writes were published, want the one that wrote 400 alone", got)
			}
		})
	}
}

// A session loaded is the caller's own: changing its tabs or its open folders
// changes nothing the service holds, and the session an update answers is the
// caller's own too.
func TestStateService_ALoadedSessionIsTheCallersOwn(t *testing.T) {
	ss, _ := newTestStateService(t, "", nil)
	answered, err := ss.UpdateSession(func(s *domain.Session) {
		s.Tabs, s.OpenFolders = []domain.Tab{{ID: "a", Scroll: 1}}, []string{"one"}
	})
	if err != nil {
		t.Fatal(err)
	}
	answered.Tabs[0].Scroll, answered.OpenFolders[0] = 7, "seven"
	loaded := ss.LoadSession()
	loaded.Tabs[0].Scroll, loaded.OpenFolders[0] = 420, "other"
	if held := ss.LoadSession(); held.Tabs[0].Scroll != 1 || held.OpenFolders[0] != "one" {
		t.Errorf("a change to a session handed out reached the one held: %+v", held)
	}
}

// Loaded settings are the caller's own: changing any map or slice in them
// changes nothing the service holds, and the settings an update answers are
// the caller's own too.
func TestStateService_LoadedSettingsShareNothingWithTheService(t *testing.T) {
	ss, _ := newTestStateService(t, "", nil)
	answered, err := ss.UpdateSettings(func(s *domain.Settings) {
		s.WorkerPools = map[string]int{"ai": 2}
		s.PromptTimeouts = map[string]int{"note-meta": 120}
		s.CustomLogParsers = []domain.CustomLogParser{{Name: "app", Pattern: "x"}}
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, settings := range []domain.Settings{answered, ss.LoadSettings()} {
		settings.WorkerPools["ai"] = 9
		settings.PromptTimeouts["note-meta"] = 9
		settings.CustomLogParsers[0].Pattern = "changed"
		settings.AI.Containment.Tools[0].Names["claude"] = "changed"
		*settings.Spellcheck = false
	}
	held := ss.LoadSettings()
	if held.WorkerPools["ai"] != 2 || held.PromptTimeouts["note-meta"] != 120 || held.CustomLogParsers[0].Pattern != "x" ||
		held.AI.Containment.Tools[0].Names["claude"] != "Read" || !held.SpellcheckEnabled() {
		t.Errorf("a change to settings handed out reached the ones held: %+v", held)
	}
}

// The first reads of a store with no settings file, however many at once,
// write the defaults once.
func TestStateService_FirstRunWritesTheDefaultSettingsOnce(t *testing.T) {
	ss, counted, reopened := newCountedStateService(t, nil)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ss.LoadSettings()
		}()
	}
	wg.Wait()
	if got := counted.written(); got != 1 {
		t.Errorf("the defaults were written %d times, want once", got)
	}
	if stored := reopened().LoadSettings(); !reflect.DeepEqual(stored, ss.LoadSettings()) {
		t.Errorf("the file holds %+v, the service answers %+v", stored, ss.LoadSettings())
	}
}

// The session verbs the page calls each change their own part of the session, save it so another
// service over the same files reads it, and tell the write.
func TestStateService_SessionVerbsSaveAndTellTheirChange(t *testing.T) {
	for _, c := range []struct {
		name string
		verb func(StateService) error
		want func(domain.Session) bool
	}{
		{"a panel toggled", func(ss StateService) error { return ss.TogglePanel(domain.PanelAskPanel) },
			func(s domain.Session) bool { return s.ShowAskPanel }},
		{"panels resized", func(ss StateService) error { return ss.Resize(domain.PanelSizes{SidebarWidth: 321}) },
			func(s domain.Session) bool { return s.SidebarWidth == 321 && s.MetaWidth == 300 }},
		{"a settings panel shown", func(ss StateService) error { return ss.ShowSettingsPanel("ink") },
			func(s domain.Session) bool { return s.LastSettingsPanel == "ink" }},
		{"a folder expanded", func(ss StateService) error { return ss.SetFolderOpen("work", true) },
			func(s domain.Session) bool { return s.FolderOpen("work") && !s.FolderOpen("play") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			told := &eventtest.Recorder{}
			ss, _, reopened := newCountedStateService(t, told)
			if err := c.verb(ss); err != nil {
				t.Fatal(err)
			}
			if !c.want(reopened().LoadSession()) {
				t.Errorf("the session stored is %+v", reopened().LoadSession())
			}
			if written := (eventtest.Of[SessionWritten]{Recorder: told}).All(); len(written) != 1 {
				t.Errorf("told %d writes, want 1", len(written))
			}
		})
	}
}

// UpdateTab changes the session's tab of its id alone, and saves it so another service over the
// same files reads it; an id no tab has changes nothing.
func TestStateService_UpdateTabChangesThatTabAlone(t *testing.T) {
	ss, _, reopened := newCountedStateService(t, &eventtest.Recorder{})
	if _, err := ss.UpdateSession(func(s *domain.Session) { s.Tabs = []domain.Tab{{ID: "a"}, {ID: "b"}} }); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"b", "none"} {
		if err := ss.UpdateTab(id, func(tab *domain.Tab) { tab.Scroll += 42 }); err != nil {
			t.Fatalf("UpdateTab(%s): %v", id, err)
		}
	}
	if tabs := reopened().LoadSession().Tabs; len(tabs) != 2 || tabs[0].Scroll != 0 || tabs[1].Scroll != 42 {
		t.Errorf("the tabs stored are %+v, want b's alone scrolled", tabs)
	}
}
