package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"sieve/sieve"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// The desktop's dialogs, browser and clipboard can't run headless, so the one
// unit-testable contract of the verbs that use them is their guard: before the
// App is attached to the Wails application they error rather than call into a
// nil application. ExportAsset opens its dialog only for an asset it has found,
// so it is asked for one the store holds.
func TestDesktopVerbs_RequireAttachedApp(t *testing.T) {
	const held = "sieve://0198c1a0-0001-7000-8000-000000000001/report.pdf"
	verbs := []struct {
		name string
		call func(*App) error
	}{
		{"ChooseDirectory", func(a *App) error { _, err := a.ChooseDirectory("Pick"); return err }},
		{"PickFile", func(a *App) error { _, err := a.PickFile(); return err }},
		{"OpenURL", func(a *App) error { return a.OpenURL("https://example.com") }},
		{"CopyText", func(a *App) error { return a.CopyText("text") }},
		{"ExportAsset", func(a *App) error { return a.ExportAsset(held) }},
	}
	for _, v := range verbs {
		t.Run(v.name, func(t *testing.T) {
			app := &App{orch: stubOrchestrator{current: &sieve.ServiceProvider{Assets: services.NewAssetService(anyAsset{}, "")}}}
			if err := v.call(app); !errors.Is(err, errNotAttached) {
				t.Errorf("%s on an unattached App = %v, want errNotAttached", v.name, err)
			}
		})
	}
}

// stubOrchestrator is a LifecycleOrchestrator whose current provider is current and whose Start
// failed with startErr; anything but Current and StartError panics.
type stubOrchestrator struct {
	sieve.LifecycleOrchestrator
	current  *sieve.ServiceProvider
	startErr error
}

func (o stubOrchestrator) Current() *sieve.ServiceProvider { return o.current }
func (o stubOrchestrator) StartError() error               { return o.startErr }

// anyAsset is a store that holds every asset asked of it, and nothing else.
type anyAsset struct{ store.Store }

func (anyAsset) LoadByUUID(string) (store.Storable, error) { return heldAsset{}, nil }
func (anyAsset) LoadAsset(store.Category, string, string) (store.AssetStorable, error) {
	return heldAsset{}, nil
}

// heldAsset is the asset anyAsset holds, and the container it holds it in.
type heldAsset struct{ store.AssetStorable }

func (heldAsset) Category() store.Category { return store.Category{} }

// RevealAsset and ExportAsset hand a file to the file manager or save dialog
// only once they have found it as an asset; every address that cannot name one
// is refused before anything is run.
func TestOpenAsset_RefusesWhatIsNotAnAsset(t *testing.T) {
	const container = "0198c1a0-0001-7000-8000-000000000001"
	cases := []struct{ name, address, want string }{
		{"not an address", "report.pdf", "malformed address"},
		{"a relative address", "/report.pdf", "malformed address"},
		{"a container", "sieve://" + container, "names a container"},
		{"no store open", "sieve://" + container + "/report.pdf", "no store is open"},
	}
	verbs := []struct {
		name string
		call func(*App, string) error
	}{
		{"RevealAsset", (*App).RevealAsset},
		{"ExportAsset", (*App).ExportAsset},
	}
	for _, tc := range cases {
		for _, v := range verbs {
			t.Run(v.name+"/"+tc.name, func(t *testing.T) {
				app := &App{orch: stubOrchestrator{}}
				if err := v.call(app, tc.address); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("%s(%q) = %v, want an error carrying %q", v.name, tc.address, err, tc.want)
				}
			})
		}
	}
}

// Open decides from the address alone what opening it is: a web page goes to
// the browser, an asset's file to the desktop, and any other sieve:// address to
// its container's tab, answered with the leaf to reveal there. The browser and
// the desktop's handler can't run headless, so those two are told apart by the
// error each reaches first: the browser's guard on an unattached App, and the
// file manager's failure to find the (absent) file of an asset whose name is not
// viewable.
func TestOpen_DecidesWhatAnAddressOpens(t *testing.T) {
	const container = "0198c1a0-0001-7000-8000-000000000001"
	const block = "0198c1a0-0002-7000-8000-000000000002"
	cases := []struct {
		name       string
		address    string
		noStore    bool
		resolveErr error
		wantErr    string
		wantTab    string
		wantLeaf   string
	}{
		{name: "a web page", address: "https://example.com/a", wantErr: errNotAttached.Error()},
		{name: "a container", address: "sieve://" + container, wantTab: container},
		{name: "a block", address: "sieve://" + container + "/" + block, wantTab: container, wantLeaf: block},
		{name: "an alias", address: "sieve://" + container + "/intro", wantTab: container, wantLeaf: "intro"},
		{name: "an asset", address: "sieve://" + container + "/install.sh", wantErr: "install.sh"},
		{name: "nothing it resolves to", address: "sieve://" + container + "/gone", resolveErr: domain.ErrNodeNotFound, wantErr: "resolves to nothing"},
		{name: "not an address", address: "install.sh", wantErr: "malformed address"},
		{name: "another scheme", address: "file:///etc/passwd", wantErr: "malformed address"},
		{name: "no store open", address: "sieve://" + container, noStore: true, wantErr: "no store is open"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ws := &openingWorkspace{resolveErr: tc.resolveErr}
			current := &sieve.ServiceProvider{
				Assets:    services.NewAssetService(oneAsset{key: "install.sh"}, ""),
				Workspace: ws,
			}
			if tc.noStore {
				current = nil
			}
			app := &App{orch: stubOrchestrator{current: current}}
			opened, err := app.Open(tc.address)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Open(%q) = %v, want an error carrying %q", tc.address, err, tc.wantErr)
				}
				if len(ws.opened) != 0 {
					t.Errorf("Open(%q) opened tabs %v, want none", tc.address, ws.opened)
				}
				return
			}
			if err != nil {
				t.Fatalf("Open(%q) = %v", tc.address, err)
			}
			if opened.Tab != tc.wantTab || opened.Leaf != tc.wantLeaf {
				t.Errorf("Open(%q) = %+v, want the tab of %s revealing %q", tc.address, opened, tc.wantTab, tc.wantLeaf)
			}
			if !slices.Equal(ws.opened, []string{tc.wantTab}) {
				t.Errorf("Open(%q) opened tabs %v, want [%s]", tc.address, ws.opened, tc.wantTab)
			}
		})
	}
}

// openingWorkspace is a WorkspaceService that resolves an address to its
// container and leaf, or refuses it with resolveErr, and records each tab OpenTab
// opens.
type openingWorkspace struct {
	editor.WorkspaceService
	resolveErr error
	opened     []string
}

func (e *openingWorkspace) Resolve(uri string) (domain.OpenTarget, error) {
	if e.resolveErr != nil {
		return domain.OpenTarget{}, e.resolveErr
	}
	addr, err := domain.ParseAddress(uri)
	if err != nil {
		return domain.OpenTarget{}, err
	}
	return domain.OpenTarget{URI: uri, UUID: addr.Container, BlockID: addr.Leaf}, nil
}

func (e *openingWorkspace) OpenTab(id string) (editor.PageSession, error) {
	e.opened = append(e.opened, id)
	return editor.PageSession{Tabs: []editor.PageTab{{ID: id}}, Active: id}, nil
}

// oneAsset is a store holding every container and, in each, the one asset key,
// whose file is nowhere on disk.
type oneAsset struct {
	store.Store
	key string
}

func (oneAsset) LoadByUUID(string) (store.Storable, error) { return heldAsset{}, nil }
func (oneAsset) Load(store.Category, string) (store.Storable, error) {
	return nil, errors.New("not held")
}
func (s oneAsset) LoadAsset(_ store.Category, _ string, key string) (store.AssetStorable, error) {
	if key != s.key {
		return nil, errors.New("not held")
	}
	return absentAsset{key: key}, nil
}

// absentAsset is an asset named key whose file is not on disk.
type absentAsset struct {
	store.AssetStorable
	key string
}

func (a absentAsset) Key() string { return a.key }
func (a absentAsset) ExternalRef() string {
	return filepath.Join(os.TempDir(), "sieve-absent-asset", a.key)
}

// While Quit is writing what the editors hold, every other request to close the
// main window or quit is refused, so nothing ends the process mid-write. Once
// the write has finished each goes through, Quit has asked the application to
// quit once, and the process is ended exitGrace later if the application has
// not ended it.
func TestQuit_RefusesEveryCloseUntilTheFlushHasFinished(t *testing.T) {
	requests := []struct {
		name    string
		through func(*App) bool
	}{
		{"a close of the window", func(a *App) bool {
			e := application.NewWindowEvent()
			a.windowClosing(e)
			return !e.IsCancelled()
		}},
		{"a quit", (*App).quitRequested},
	}
	synctest.Test(t, func(t *testing.T) {
		flushing := make(chan struct{})
		var quits, kills atomic.Int32
		a := &App{exit: &appExit{
			settle: func() { <-flushing },
			quit:   func() { quits.Add(1) },
			kill:   func() { kills.Add(1) },
		}}

		go a.Quit()
		synctest.Wait()
		a.Quit()
		for _, r := range requests {
			if r.through(a) {
				t.Errorf("%s went through while the flush was running", r.name)
			}
		}
		if quits.Load() != 0 {
			t.Fatalf("the application was asked to quit %d times before the flush finished", quits.Load())
		}

		close(flushing)
		synctest.Wait()
		for _, r := range requests {
			if !r.through(a) {
				t.Errorf("%s was refused after the flush finished", r.name)
			}
		}
		if quits.Load() != 1 {
			t.Errorf("the application was asked to quit %d times, want once", quits.Load())
		}

		time.Sleep(exitGrace)
		synctest.Wait()
		if kills.Load() != 1 {
			t.Errorf("the process was ended %d times after exitGrace, want once", kills.Load())
		}
	})
}

// panelsToggled is a StateService that records each panel toggled; anything but TogglePanel
// panics.
type panelsToggled struct {
	services.StateService
	toggled []domain.Panel
}

func (s *panelsToggled) TogglePanel(panel domain.Panel) error {
	s.toggled = append(s.toggled, panel)
	return nil
}

// A menu item that acts on the library does nothing before one is open, and acts on the one open
// once there is: a panel toggle is asked of the open library's session.
func TestMenu_ActsOnlyOnTheOpenLibrary(t *testing.T) {
	toggleMeta := func(a *App) { a.togglePanel(domain.PanelMeta)(nil) }
	toggleMeta(&App{orch: stubOrchestrator{}})

	state := &panelsToggled{}
	toggleMeta(&App{orch: stubOrchestrator{current: &sieve.ServiceProvider{State: state}}})
	if !slices.Equal(state.toggled, []domain.Panel{domain.PanelMeta}) {
		t.Errorf("the open library's session was asked to toggle %v, want the meta panel", state.toggled)
	}
}

// tier is where the keyboard-shortcut taxonomy puts a chord. See
// docs/editor-interaction-contract.md § Keyboard shortcut taxonomy, which this
// table is the executable half of.
type tier int

const (
	// inherited — the chord arrives with the platform (file/OS verbs) or with
	// ProseMirror/TipTap (editor verbs). Sieve conforms to it and mints no new
	// command in this tier, so every row carries the convention it conforms to.
	inherited tier = iota
	// generate — a Sieve verb that changes what the document says. Mod+Shift.
	generate
	// appearance — a Sieve verb that changes how things look or what is shown.
	// Mod+Alt.
	appearance
)

// menuChord is one row of the native menu's accelerator inventory.
type menuChord struct {
	item string // menu path, so a failure names the row to go and look at
	tier tier
	why  string // the convention an inherited chord conforms to; inherited rows only
	// only pins a row to one branch of buildMenu's goruntime.GOOS split
	// ("darwin" or "!darwin"); empty means the row is bound on every platform.
	only string
}

// menuTaxonomy is the complete set of accelerators buildMenu is allowed to bind.
// A chord in the menu but not here fails; a row here whose platform matches the
// host but which the menu no longer binds fails too.
var menuTaxonomy = map[string]menuChord{
	"Mod+N":            {item: "File › New Note", tier: inherited, why: "new document, universal"},
	"Mod+Shift+N":      {item: "File › New Chat", tier: inherited, why: "Shift-variant of Mod+N new"},
	"Mod+S":            {item: "File › Save", tier: inherited, why: "save, universal"},
	"Mod+W":            {item: "File › Close Tab", tier: inherited, why: "close tab/window, universal"},
	"Mod+Shift+O":      {item: "File › Open Library…", tier: inherited, why: "Shift-variant of Mod+O open"},
	"Mod+,":            {item: "File › Settings/Preferences", tier: inherited, why: "preferences, universal"},
	"Mod+Q":            {item: "File › Quit", tier: inherited, why: "quit, universal", only: "!darwin"},
	"Mod+F":            {item: "Find › Find and Replace…", tier: inherited, why: "find, universal"},
	"Mod+Shift+F":      {item: "Find › Find in Notes…", tier: inherited, why: "Shift-variant of Mod+F, project-wide find"},
	"Mod+G":            {item: "Find › Find Next", tier: inherited, why: "macOS find-next", only: "darwin"},
	"Mod+Shift+G":      {item: "Find › Find Previous", tier: inherited, why: "Shift-variant of Mod+G", only: "darwin"},
	"f3":               {item: "Edit › Find › Find Next", tier: inherited, why: "Windows/Linux find-next", only: "!darwin"},
	"Shift+f3":         {item: "Edit › Find › Find Previous", tier: inherited, why: "Shift-variant of F3", only: "!darwin"},
	"Mod+P":            {item: "View › Quick Switcher", tier: inherited, why: "go-to-file, the editor-world convention"},
	"Mod+=":            {item: "View › Increase Editor Font", tier: inherited, why: "text size, universal"},
	"Mod+-":            {item: "View › Decrease Editor Font", tier: inherited, why: "text size, universal"},
	"Mod+0":            {item: "View › Reset Editor Font", tier: inherited, why: "text size, universal"},
	"Mod+/":            {item: "Help › Shortcuts", tier: inherited, why: "shortcut sheet, universal"},
	"Mod+Alt+S":        {item: "View › Toggle Sidebar", tier: appearance},
	"Mod+Alt+I":        {item: "View › Toggle Meta Panel", tier: appearance},
	"Mod+Alt+P":        {item: "View › Toggle Presentation Mode", tier: appearance},
	"Mod+Alt+M":        {item: "View › Toggle Editor Mode", tier: appearance},
	"Mod+Alt+J":        {item: "View › Toggle AI Blocks", tier: appearance},
	"Mod+Alt+B":        {item: "View › Show Toolbar", tier: appearance},
	"Mod+Shift+M":      {item: "Tools › Smart Metadata", tier: generate},
	"Mod+Shift+E":      {item: "Tools › Smart File", tier: generate},
	"Mod+Shift+W":      {item: "Tools › Insert WebClip", tier: generate},
	"Mod+Shift+L":      {item: "Tools › Insert URL Card", tier: generate},
	"Mod+Shift+D":      {item: "Tools › Insert Diagram", tier: generate},
	"Mod+Shift+return": {item: "Tools › Keep & Smart File", tier: generate},
}

// noRecents is a LibraryRecorder with nothing in it: buildMenu reads the recents
// list to build File › Open Recent, and those rows carry no accelerator.
type noRecents struct{}

func (noRecents) Recent() []services.Library { return nil }
func (noRecents) AddRecent(services.Library) {}
func (noRecents) LastUsed() string           { return "" }
func (noRecents) SetLastUsed(string)         {}

// chord is an accelerator as buildMenu declared it, in the taxonomy's notation
// ("Mod+Alt+S", "Shift+F3"): which of the taxonomy's modifiers it holds, and its
// key.
type chord struct {
	mod, shift, alt bool
	key             string
}

// readChord parses a declared accelerator. Mod, Shift and Alt are the only
// modifiers the taxonomy has; any other is an error.
func readChord(declared string) (chord, error) {
	parts := strings.Split(declared, "+")
	c := chord{key: parts[len(parts)-1]}
	for _, m := range parts[:len(parts)-1] {
		switch m {
		case "Mod":
			c.mod = true
		case "Shift":
			c.shift = true
		case "Alt":
			c.alt = true
		default:
			return chord{}, fmt.Errorf("%q has the modifier %q, which is not Mod, Shift or Alt", declared, m)
		}
	}
	return c, nil
}

// printable reports whether the chord's key types a character.
func (c chord) printable() bool { return len([]rune(c.key)) == 1 }

// String renders the chord in the taxonomy's notation: the modifiers in Mod,
// Shift, Alt order, then the key — upper-cased when it is a single character,
// and lower-cased ("f3", "return") when it names a key instead of typing one.
func (c chord) String() string {
	var parts []string
	for _, m := range []struct {
		on   bool
		word string
	}{{c.mod, "Mod"}, {c.shift, "Shift"}, {c.alt, "Alt"}} {
		if m.on {
			parts = append(parts, m.word)
		}
	}
	key := strings.ToLower(c.key)
	if c.printable() {
		key = strings.ToUpper(key)
	}
	return strings.Join(append(parts, key), "+")
}

// walkMenu collects every item in the tree that binds an accelerator, in menu
// order.
func walkMenu(m *application.Menu, into *[]*application.MenuItem) {
	if m == nil {
		return
	}
	for i := 0; m.ItemAt(i) != nil; i++ {
		item := m.ItemAt(i)
		if item.GetAccelerator() != "" {
			*into = append(*into, item)
		}
		walkMenu(item.GetSubmenu(), into)
	}
}

// The native menu is the single owner of every app-level chord, so its
// accelerator set IS the taxonomy's surface. This walks it and holds what each
// item declared through bindChord to the taxonomy's modifiers (Mod, Shift, Alt;
// Wails spells Mod and Ctrl alike, so the bound accelerator cannot tell them
// apart) and to its four rules: every chord is listed, every listed chord is in the tier its class
// requires, no chord is bound twice, and nothing that types a character is bound
// without Mod — the last is what keeps the bare-Shift, bare-Alt and Shift+Alt
// patterns out of the app, since binding one of those removes that keystroke
// from typing on every platform.
//
// buildMenu branches on goruntime.GOOS, so a run covers the host's branch only;
// rows for the other branch are pinned by menuChord.only and skipped here. The
// editor-owned chords (Mod+Shift+X Explain, Mod+K link) are bound in JS, are
// invisible to this test, and are pinned by the contract doc's editor-chord list.
func TestBuildMenu_ChordTaxonomy(t *testing.T) {
	app := &App{library: services.NewLibraryService(noRecents{}, nil)}

	var bound []*application.MenuItem
	walkMenu(app.buildMenu(), &bound)
	if len(bound) == 0 {
		t.Fatal("buildMenu bound no accelerators at all — the walk is broken, not the menu")
	}

	seen := map[string]string{} // chord → the menu item that took it first
	for _, item := range bound {
		declared, ok := app.chords[item]
		if !ok {
			t.Errorf("%q binds %s without declaring it through bindChord", item.Label(), item.GetAccelerator())
			continue
		}
		c, err := readChord(declared)
		if err != nil {
			t.Errorf("%q: %v", item.Label(), err)
			continue
		}
		name := c.String()

		if first, dup := seen[name]; dup {
			t.Errorf("%s is bound twice: %q and %q", name, first, item.Label())
			continue
		}
		seen[name] = item.Label()

		if c.printable() && !c.mod {
			t.Errorf("%s (%q) binds a printable key without Mod — that keystroke can no longer be typed into a note", name, item.Label())
		}

		row, listed := menuTaxonomy[name]
		if !listed {
			t.Errorf("%s (%q) is not in menuTaxonomy: place it in a tier (or justify it as inherited) before binding it", name, item.Label())
			continue
		}
		if !strings.Contains(row.item, item.Label()) {
			t.Errorf("%s is bound to %q, but menuTaxonomy assigns it to %s", name, item.Label(), row.item)
		}

		switch row.tier {
		case inherited:
			if row.why == "" {
				t.Errorf("%s (%s) is inherited but names no convention it conforms to", name, row.item)
			}
		case generate:
			if !c.mod || !c.shift || c.alt {
				t.Errorf("%s (%s) is a generate verb and must be Mod+Shift", name, row.item)
			}
		case appearance:
			if !c.mod || !c.alt || c.shift {
				t.Errorf("%s (%s) is an appearance verb and must be Mod+Alt", name, row.item)
			}
		}
	}

	var stale []string
	for chord, row := range menuTaxonomy {
		switch row.only {
		case "darwin":
			if goruntime.GOOS != "darwin" {
				continue
			}
		case "!darwin":
			if goruntime.GOOS == "darwin" {
				continue
			}
		}
		if _, bound := seen[chord]; !bound {
			stale = append(stale, chord+" ("+row.item+")")
		}
	}
	sort.Strings(stale)
	for _, s := range stale {
		t.Errorf("menuTaxonomy lists %s, but buildMenu binds no such chord", s)
	}
}

// New Chat is File's item directly under New Note.
func TestBuildMenu_NewChatSitsUnderNewNote(t *testing.T) {
	app := &App{library: services.NewLibraryService(noRecents{}, nil)}
	file := app.buildMenu().FindByLabel("File").GetSubmenu()
	for i := 0; file.ItemAt(i) != nil; i++ {
		if file.ItemAt(i).Label() == "New Note" {
			if next := file.ItemAt(i + 1); next == nil || next.Label() != "New Chat" {
				t.Errorf("File › New Note is not followed by New Chat")
			}
			return
		}
	}
	t.Fatal("no File › New Note in the menu")
}

// After a library switch, asked of the bound library as the page asks it, every holder of the open
// library reaches the new one: the orchestrator's current provider, the bound editor, the route
// table, the events the page is told of a container and the library's disk, and the jobs snapshot
// the page is told once it listens. The old provider refuses what would reach its library.
func TestLibrarySwitch_EveryHolderReachesTheNewLibrary(t *testing.T) {
	dir := t.TempDir()
	alpha, beta := filepath.Join(dir, "alpha-library"), filepath.Join(dir, "beta-library")
	libraries := services.NewLibraryService(noRecents{}, nil)
	app := NewApp(libraries)
	told := hearEvents(t, app)
	wiring := &sieve.Wiring{Jobs: services.NewJobTracker(app), Containers: app, Ink: app, Disk: app, Themes: themes}
	app.orch = sieve.NewLifecycleOrchestrator(libraries, wiring, app.libraryOpened, app, alpha, "")
	api, err := newAPIHandler(app)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.orch.Start(); err != nil {
		t.Fatal(err)
	}
	app.markStarted()
	t.Cleanup(app.orch.Close)
	old := app.orch.Current()

	seeded, err := libraries.Open(beta)
	if err != nil {
		t.Fatal(err)
	}
	state, err := services.NewStateService(seeded.Store(), beta, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.UpdateSession(func(session *domain.Session) {
		session.Tabs = []domain.Tab{{ID: "beta-tab", Kind: "buffer"}}
		session.ActiveIdx = 0
	}); err != nil {
		t.Fatal(err)
	}
	seeded.Close()

	if err := app.orch.Bound().Library.OpenLibrary(beta); err != nil {
		t.Fatalf("OpenLibrary: %v", err)
	}
	current := app.orch.Current()
	if current == old || current.Library.Ref != beta {
		t.Fatalf("the current library is %+v, want %s", current.Library, beta)
	}

	if _, err := app.orch.Bound().Workspace.Activate("beta-tab"); err != nil {
		t.Fatalf("the bound workspace's Activate: %v", err)
	}
	if got := current.Editor.ActiveContainer(); got != "beta-tab" {
		t.Errorf("the bound workspace stated the active tab %q to the new library's editor, want beta-tab", got)
	}
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/views/library/current", nil))
	if !strings.Contains(rec.Body.String(), "Beta Library") || api.mountedFor != current {
		t.Errorf("the route table answers %q over %p, want the new library's chip over %p", rec.Body.String(), api.mountedFor, current)
	}

	app.Listening()
	told.hears(t, "the jobs snapshot", func(e *application.CustomEvent) bool { return e.Name == jobsChangedEvent })

	made, err := app.orch.Bound().Workspace.NewContainer(domain.KindBuffer)
	if err != nil {
		t.Fatalf("the bound workspace: %v", err)
	}
	if _, err := current.Containers.Load(made.UUID()); err != nil {
		t.Errorf("what the bound workspace made is not in the new library: %v", err)
	}
	told.hears(t, "the new library's container", func(e *application.CustomEvent) bool {
		u, ok := e.Data.(editor.ContainerUpdated)
		return e.Name == containerUpdatedEvent && ok && u.UUID == made.UUID()
	})

	folder := filepath.Join(beta, "store", "a-folder")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, ".meta"), []byte(`{"type":"folder"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	told.hears(t, "the new library's folder made on disk", func(e *application.CustomEvent) bool {
		return e.Name == invalidateEvent && e.Data == Invalidation{Topic: TopicFolders}
	})

	if _, err := old.Documents.New(domain.KindBuffer); !errors.Is(err, filestore.ErrClosed) {
		t.Errorf("the old provider's documents: %v, want filestore.ErrClosed", err)
	}
	if _, err := old.State.UpdateSession(func(session *domain.Session) { session.SidebarWidth++ }); !errors.Is(err, filestore.ErrClosed) {
		t.Errorf("the old provider's session: %v, want filestore.ErrClosed", err)
	}
}

// toldEvents is every event of the page an App told, in the order told.
type toldEvents chan *application.CustomEvent

// Emit hears the event name carrying data, as the Wails application's event
// manager is told it; it never cancels one.
func (told toldEvents) Emit(name string, data ...any) bool {
	e := &application.CustomEvent{Name: name}
	if len(data) == 1 {
		e.Data = data[0]
	}
	select {
	case told <- e:
	default:
	}
	return false
}

// hearEvents hears every event app tells the page from now on.
func hearEvents(t *testing.T, app *App) toldEvents {
	t.Helper()
	told := make(toldEvents, 256)
	app.page.Store(&pageEvents{emitter: told})
	return told
}

// hears waits for an event want accepts, passing over any other, and fails the
// test, naming what, when none comes within five seconds.
func (told toldEvents) hears(t *testing.T, what string, want func(*application.CustomEvent) bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case e := <-told:
			if want(e) {
				return
			}
		case <-deadline:
			t.Fatalf("the page was never told %s", what)
		}
	}
}

// Each thing the App hears that the page must know is told as the event, and
// with the data, the page's InvalidationService re-publishes.
func TestApp_TellsThePageWhatItHears(t *testing.T) {
	invalidated := func(topic Topic) toldEvent { return toldEvent{invalidateEvent, Invalidation{Topic: topic}} }
	sessionUpdated := func(parts ...domain.SessionPart) toldEvent {
		return toldEvent{sessionUpdatedEvent, SessionUpdated{Parts: append([]domain.SessionPart{}, parts...)}}
	}
	for _, c := range []struct {
		name  string
		hear  func(a *App)
		wants []toldEvent
	}{
		{"a session write that changed nothing names no part, never none at all",
			func(a *App) { a.SessionChanged(domain.Session{}, domain.Session{}) },
			[]toldEvent{sessionUpdated()}},
		{"a session write names the parts it changed",
			func(a *App) { a.SessionChanged(domain.Session{}, domain.Session{ShowSidebar: true}) },
			[]toldEvent{sessionUpdated(domain.SessionPanels)}},
		{"the prompts panel shown is the prompts topic as well",
			func(a *App) { a.SessionChanged(domain.Session{}, domain.Session{ShowPrompts: true}) },
			[]toldEvent{sessionUpdated(domain.SessionPanels), invalidated(TopicPrompts)}},
		{"the settings written", func(a *App) { a.SettingsChanged(domain.Settings{}, domain.Settings{}) },
			[]toldEvent{invalidated(TopicSettings)}},
		{"the prompts written", func(a *App) { a.PromptsChanged() }, []toldEvent{invalidated(TopicPrompts)}},
		{"the ink link changed", func(a *App) { a.InkChanged() }, []toldEvent{invalidated(TopicInk)}},
		{"a folder changed through a request", func(a *App) { a.FoldersChanged() }, []toldEvent{invalidated(TopicFolders)}},
		{"an asset changed through a request", func(a *App) { a.AssetsChanged() }, []toldEvent{invalidated(TopicAssets)}},
		{"the disk's folders and assets, each topic once, and no container's write",
			func(a *App) {
				a.LibraryChanged([]store.Change{
					{Part: store.ChangedFolder}, {UUID: "c1", Part: store.ChangedAsset},
					{Part: store.ChangedFolder}, {UUID: "c1", Part: store.ChangedContent},
				})
			},
			[]toldEvent{invalidated(TopicFolders), invalidated(TopicAssets)}},
		{"a container gone",
			func(a *App) { a.ContainerDeleted("c1", domain.KindNote) },
			[]toldEvent{{containerDeletedEvent, editor.ContainerDeleted{UUID: "c1", Kind: domain.KindNote}}}},
		{"the jobs",
			func(a *App) { a.JobsChanged(services.JobsSnapshot{}) },
			[]toldEvent{{jobsChangedEvent, services.JobsSnapshot{}}}},
		{"the page listening before a library is open is told nothing",
			func(a *App) { a.Listening() }, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			app := NewApp(nil)
			app.orch = stubOrchestrator{}
			told := hearEvents(t, app)
			c.hear(app)
			if got := told.drain(); !reflect.DeepEqual(got, c.wants) {
				t.Errorf("told %+v, want %+v", got, c.wants)
			}
		})
	}
}

// A page is asked to draw only once the window that holds it exists.
func TestApp_PageDrawRequested_RefusesBeforeTheWindowOpens(t *testing.T) {
	app := NewApp(nil)
	told := hearEvents(t, app)
	if err := app.PageDrawRequested(notebook.PageDrawRequest{Request: "r1"}); !errors.Is(err, notebook.ErrNoDrawer) {
		t.Errorf("PageDrawRequested: %v, want notebook.ErrNoDrawer", err)
	}
	if got := told.drain(); got != nil {
		t.Errorf("told %+v before a window opened", got)
	}
}

// toldEvent is one event an App told: its name and its data.
type toldEvent struct {
	name string
	data any
}

// drain is every event told and not yet heard, in the order told; nil for none.
func (told toldEvents) drain() []toldEvent {
	var out []toldEvent
	for {
		select {
		case e := <-told:
			out = append(out, toldEvent{e.Name, e.Data})
		default:
			return out
		}
	}
}
