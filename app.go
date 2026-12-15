package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"sieve/nativedrop"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"sieve/config"
	"sieve/logger"
	"sieve/requesthandlers"
	"sieve/sieve"
	"sieve/sieve/ai"
	"sieve/sieve/domain"
	"sieve/sieve/protocol"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
	"sieve/watcher"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// The events the App tells the page. Each is registered with its data type, so
// the generated bindings export its name to the page (events/index.js).
const (
	// appClosingEvent is the main window's close request. It carries no data.
	// The page answers it with ClosingAck, then owns the shutdown and ends it
	// with Quit.
	appClosingEvent = "app:closing"
	// filesDroppedEvent is a file drop on the main window, carrying the
	// FileDrop it landed at. The dropped files are in nativedrop.Default by the
	// time the page hears it.
	filesDroppedEvent = "app:files-dropped"
)

func init() {
	application.RegisterEvent[application.Void](appClosingEvent)
	application.RegisterEvent[FileDrop](filesDroppedEvent)
}

// FileDrop is where on the page a file drop landed: the point under the
// pointer, in CSS pixels relative to the webview.
type FileDrop struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// App is the Wails application backend: the one service bound to the page,
// whose exported methods the page calls. It holds the Wails application and
// its main window, which it creates once its first startup has run.
type App struct {
	// app and window are read from Wails' own goroutines (the single-instance
	// listener among them, which runs before the window exists), so both are
	// held atomically.
	app           atomic.Pointer[application.App]
	window        atomic.Pointer[application.WebviewWindow]
	windowOptions application.WebviewWindowOptions
	// menu is the application menu buildMenu made; recentMenu is its
	// File › Open Recent submenu, which refreshRecent rebuilds in place.
	menu       *application.Menu
	recentMenu *application.Menu
	// chords is the accelerator of each menu item, as buildMenu declared it
	// through bindChord.
	chords map[*application.MenuItem]string

	storePath string // current library root; internal file-path detail
	hostname  string

	ServiceProvider *sieve.ServiceProvider
	Documents       *services.DocumentService
	Assets          *services.AssetService
	State           *services.StateService
	Prompts         *ai.PromptService

	library   services.LibraryService // owns library discovery, recents, naming
	themesFS  fs.FS
	broadcast *requesthandlers.WorkspaceBroadcast
	watcher   *watcher.NotesWatcher
	exit      *appExit // how Quit leaves the process; NewApp sets it
	mu        sync.Mutex

	// started is closed when the first startup has returned, whatever it
	// decided. See awaitStartup.
	started     chan struct{}
	startedOnce sync.Once

	DevServerPort int
	// WSToken authenticates an upgrade on either WebSocket wire (#83). It is
	// minted per run, handed to the page in the app shell, and presented back as
	// the second Sec-WebSocket-Protocol entry. In production it never transits
	// TCP: the shell is served by Wails' in-process asset server, and the
	// loopback bridge 404s `/`.
	WSToken string
}

// mintWSToken gives this run the secret its two WebSocket wires are guarded by.
// It must be called before the loopback listener binds — that listener is the
// wires' only transport and any local process can reach it, so a wire that
// starts serving before the token exists refuses every upgrade including the
// app's own.
//
// UNEXPORTED deliberately: every exported method on App is bound into the
// page, and a re-mint reachable from there would refuse every upgrade that
// followed it.
func (a *App) mintWSToken() error {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Errorf("mint websocket token: %w", err)
	}
	a.WSToken = hex.EncodeToString(buf)
	return nil
}

// NewApp builds the Wails app backend. broadcast MUST be non-nil: startup and
// the notes watcher both reach a.broadcast unconditionally (startup
// synchronously, the watcher from its own goroutine on every debounced fs
// change), and WorkspaceBroadcast.Send dereferences its receiver — a nil
// broadcast panics the watcher goroutine on the first notes edit, not at
// construction time where it would be easy to see.
func NewApp(storePath string, themesFS fs.FS, broadcast *requesthandlers.WorkspaceBroadcast, serviceProvider *sieve.ServiceProvider, library services.LibraryService) *App {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "localhost"
	}

	a := &App{
		storePath:       storePath,
		hostname:        hostname,
		themesFS:        themesFS,
		broadcast:       broadcast,
		ServiceProvider: serviceProvider,
		library:         library,
		started:         make(chan struct{}),
	}
	a.exit = &appExit{
		settle: a.settle,
		quit: func() {
			if app := a.app.Load(); app != nil {
				app.Quit()
			}
		},
		kill: func() { os.Exit(0) },
	}
	return a
}

// awaitStartup blocks until the first startup has returned, or ctx ends.
// Whatever reads storePath or the services to answer a request waits here:
// read earlier, an open library looks like no library.
func (a *App) awaitStartup(ctx context.Context) {
	select {
	case <-a.started:
	case <-ctx.Done():
	}
}

// hasStarted reports whether the first startup has returned.
func (a *App) hasStarted() bool {
	select {
	case <-a.started:
		return true
	default:
		return false
	}
}

// markStarted releases every awaitStartup. Only the first call does anything.
func (a *App) markStarted() {
	a.startedOnce.Do(func() { close(a.started) })
}

// ── Path helpers ──────────────────────────────────────────────────────────────

// configDir returns the absolute path to the per-host config directory
// ({storePath}/{hostname}/config/). Used for state migration only.
func (a *App) configDir() string {
	return filepath.Join(a.storePath, a.hostname, "config")
}

func (a *App) notesDir() string {
	return filepath.Join(a.storePath, "store")
}

func (a *App) promptsDir() string {
	return filepath.Join(a.storePath, a.hostname, "prompts")
}

// getThemesFS returns the embedded themes filesystem.
func (a *App) getThemesFS() fs.FS { return a.themesFS }

// getStorePath returns the active store root path.
func (a *App) getStorePath() string { return a.storePath }

// ── Lifecycle ─────────────────────────────────────────────────────────────────

// attach gives the App the Wails application it is a service of, and the
// options its main window is created with. It must be called before the
// application runs.
func (a *App) attach(app *application.App, window application.WebviewWindowOptions) {
	a.app.Store(app)
	a.windowOptions = window
}

// ServiceStartup opens the library and then the main window, so the window
// opens with the geometry that library's session saved.
func (a *App) ServiceStartup(context.Context, application.ServiceOptions) error {
	a.startup()
	a.openWindow()
	return nil
}

// openWindow creates the main window and hooks its close request and file
// drops.
func (a *App) openWindow() {
	window := a.app.Load().Window.NewWithOptions(a.windowOptions)
	window.RegisterHook(events.Common.WindowClosing, a.windowClosing)
	window.OnWindowEvent(events.Common.WindowFilesDropped, a.filesDropped)
	a.window.Store(window)
}

// filesDropped puts the files the OS dropped on the window in the bucket a
// native-drop paste redeems (#86), then tells the page filesDroppedEvent with
// the point they landed at, where the page places them.
func (a *App) filesDropped(e *application.WindowEvent) {
	paths := e.Context().DroppedFiles()
	nativedrop.Default.Put(paths)
	at := e.Context().DropTargetDetails()
	if at == nil {
		logger.Warn("native drop caught with no drop point: nothing placed", "files", len(paths))
		return
	}
	logger.Info("native drop caught", "files", len(paths), "x", at.X, "y", at.Y)
	a.app.Load().Event.Emit(filesDroppedEvent, FileDrop{X: at.X, Y: at.Y})
}

// secondInstanceLaunched asks for the main window to come to the front when a
// second launch hands over to this one. On Wayland the compositor grants that
// only to a request carrying an activation token, which this one does not, so
// there the window is marked as wanting attention and stays where it is.
func (a *App) secondInstanceLaunched(application.SecondInstanceData) {
	window := a.window.Load()
	if window == nil {
		return
	}
	logger.Info("second instance launched: presenting the main window")
	window.UnMinimise()
	window.Show()
	window.Focus()
}

// startup opens the library at storePath, or enters bootstrap mode when there
// is none. It runs once at service startup and again on every library switch.
func (a *App) startup() {
	a.mu.Lock()
	defer a.mu.Unlock()
	defer a.markStarted()

	isFirstStartup := !a.hasStarted()

	abs, _ := filepath.Abs(a.storePath)
	logger.Info("startup", "vault_raw", a.storePath, "vault_abs", abs)

	if a.storePath == "" {
		logger.Info("startup: no store path specified — entering bootstrap mode")
		return
	}

	if a.library == nil {
		logger.Error("startup: library service is nil — cannot proceed")
		return
	}

	logger.Info("startup: beginning validation", "isFirstStartup", isFirstStartup, "storePath", abs)

	if err := a.library.Validate(abs); err != nil {
		logger.Warn("startup: validation failed", "path", abs, "err", err)
		entries, readErr := os.ReadDir(abs)
		isEmpty := readErr == nil && len(entries) == 0
		logger.Debug("startup: empty directory check", "isEmpty", isEmpty, "entriesCount", len(entries))

		if !isEmpty {
			// Not a valid store and not empty — fall back to best available library.
			if isFirstStartup {
				fallback := a.library.BestOnStartup("", "")
				if fallback != "" && fallback != abs {
					abs = fallback
					logger.Info("startup: falling back to best available library", "path", abs)
				} else {
					a.storePath = ""
					logger.Info("startup: entering bootstrap mode — no valid library found")
					return
				}
			} else {
				a.storePath = ""
				logger.Warn("startup: explicit path is invalid, re-entering bootstrap mode")
				return
			}
		} else {
			logger.Info("startup: path is empty, proceeding with initialisation", "path", abs)
		}
	} else {
		logger.Info("startup: path is a valid store", "path", abs)
	}

	a.storePath = abs

	// Resolve hostname (may differ from the one set in NewApp if called again).
	if hn, err := os.Hostname(); err == nil && hn != "" {
		a.hostname = hn
	}

	// Close old watcher if any.
	if a.watcher != nil {
		a.watcher.Close()
		a.watcher = nil
	}
	if a.ServiceProvider.Notebooks != nil {
		a.ServiceProvider.Notebooks.StopSync()
	}
	if a.ServiceProvider.ChatNamer != nil {
		a.ServiceProvider.ChatNamer.Stop()
	}

	// ── One-time state migration: move settings/session to config/ ────────────
	migrateStateFiles(
		filepath.Join(a.storePath, a.hostname),
		a.configDir(),
	)

	// ── FileStore-backed services ─────────────────────────────────────────────
	fs, err := filestore.NewFileStore(a.storePath, a.hostname)
	if err != nil {
		logger.Error("filestore init failed", "err", err)
		return
	}
	fs.MoveFromMachineFolder(domain.Blocks)
	fs.MoveFolder(domain.Blocks, string(domain.NotebookKind), domain.DigitalInk)
	fs.Retype(domain.NotebookCategories, store.TypeBlock, string(domain.NotebookKind), store.TypeNotebook)
	a.ServiceProvider.Init(fs, a.storePath, a.themesFS)
	a.Documents = a.ServiceProvider.Documents
	a.Assets = a.ServiceProvider.Assets
	a.State = a.ServiceProvider.State
	a.Prompts = a.ServiceProvider.Prompts

	// Tell the internal Sieve MCP the origin the CLI subprocess reaches the app
	// on (the localhost listener bound in main, before this startup runs). The
	// URL feeds the containment profile the AI service injects into CLI calls.
	if a.ServiceProvider.MCP != nil {
		a.ServiceProvider.MCP.SetBaseURL(fmt.Sprintf("http://127.0.0.1:%d", a.DevServerPort))
	}

	if err := fs.RunMigrationIfNeeded([]store.Category{domain.LibraryCategory, domain.WorkingCopy}); err != nil {
		logger.Error("store migration failed", "err", err)
	}

	settings := a.State.LoadSettings()

	// Apply the persisted debug flag to the logger so it actually gates Debug
	// output (the level otherwise stays at its Info default). Re-applied on
	// settings-save so a toggle takes effect live.
	logger.SetDebug(settings.Debug)

	// Attach the library service to the live store and record this switch.
	a.library.Attach(a.storePath, fs)
	a.library.RecordSwitch(a.storePath)
	a.ServiceProvider.Library = a.library
	a.broadcast.Invalidate(protocol.TopicLibrary)

	logger.Info("store ready",
		"root", a.storePath,
		"hostname", a.hostname,
		"tier", settings.Tier(),
		"autosave_debounce", settings.AutosaveDebounce,
		"debug", settings.Debug,
	)

	// Startup probe.
	probe := filepath.Join(a.storePath, ".startup-probe")
	_ = os.WriteFile(probe, []byte(fmt.Sprintf("started at %s\nvault: %s\nhost:  %s\n",
		time.Now().Format(time.RFC3339), a.storePath, a.hostname)), 0o644)

	a.restoreWindow(a.ServiceProvider.State.LoadSession().Window)

	// File-system watcher for notes: what changed on disk, read by the store, is
	// told as each container's service tells its own writes, and the rest as
	// the topics it is.
	w, err := watcher.New(a.notesDir(), func(paths []string) {
		changes := fs.Changes(paths)
		logger.Debug("notes changed on disk", "paths", len(paths), "changes", len(changes))
		if a.ServiceProvider.Containers != nil {
			a.ServiceProvider.Containers.Changed(changes)
		}
		a.broadcast.LibraryChanged(changes)
	})
	if err != nil {
		logger.Warn("could not start notes watcher", "err", err)
	} else {
		a.watcher = w
	}
	if a.ServiceProvider.Notebooks != nil {
		if err := a.ServiceProvider.Notebooks.StartSync(); err != nil {
			logger.Warn("could not start ink", "err", err)
		}
	}
	a.ServiceProvider.ReconcileNotebooks()
	if a.ServiceProvider.ChatNamer != nil {
		a.ServiceProvider.ChatNamer.Start()
	}
}

// restoreWindow gives the main window the geometry a session saved: into the
// options it is created with while it does not exist yet, onto the window once
// it does. A size under the minimum or a position off any screen is ignored.
func (a *App) restoreWindow(saved domain.Window) {
	sized := saved.Width >= 800 && saved.Height >= 500
	placed := saved.X > -4000 && saved.Y > -4000
	window := a.window.Load()
	if window == nil {
		if sized {
			a.windowOptions.Width, a.windowOptions.Height = saved.Width, saved.Height
		}
		if placed {
			a.windowOptions.InitialPosition = application.WindowXY
			a.windowOptions.X, a.windowOptions.Y = saved.X, saved.Y
		}
		return
	}
	if sized {
		window.SetSize(saved.Width, saved.Height)
	}
	if placed {
		window.SetRelativePosition(saved.X, saved.Y)
	}
}

// windowClosing is the main window's close hook. Once Quit has settled it lets
// the window close, and while Quit is settling it refuses the close: Quit
// closes the window itself once it has settled. Otherwise it saves the
// window's geometry, cancels the close and tells the page appClosingEvent; the
// page answers with ClosingAck and ends the shutdown with Quit.
func (a *App) windowClosing(e *application.WindowEvent) {
	if a.exit.settled.Load() {
		return
	}
	if a.exit.begun.Load() {
		logger.Info("windowClosing: refused, the shutdown is still flushing")
		e.Cancel()
		return
	}
	window := a.window.Load()
	if a.State != nil {
		x, y := window.RelativePosition()
		w, h := window.Size()
		geometry := domain.Window{X: x, Y: y, Width: w, Height: h}
		if _, err := a.State.UpdateSession(func(session *domain.Session) { session.Window = geometry }); err != nil {
			logger.Error("windowClosing: could not save the window", "err", err)
		}
	}
	logger.Info("windowClosing: vetoing and requesting flush")
	e.Cancel()
	a.app.Load().Event.Emit(appClosingEvent)
	// The veto needs a LIVENESS answer, not a completion one: an alive page acks
	// immediately (ClosingAck) and may then legitimately wait on active jobs as
	// long as it likes — but a webview that navigated away from the app page has
	// no bindings and can never ack, and an unanswered veto is an unkillable
	// window. Only the silent case is forced; Quit's own path still runs
	// FlushAll, so nothing Go holds is lost on that route.
	go func() {
		time.Sleep(3 * time.Second)
		if !a.exit.begun.Load() && !a.exit.acked.Load() {
			logger.Warn("windowClosing: page never acknowledged app:closing — forcing quit")
			a.Quit()
		}
	}()
}

// quitRequested answers a request to quit the application, which is asked of
// it both for a request that did not come through Quit, such as the macOS Quit
// item, and for Quit's own. Once Quit has settled, or before the window
// exists, it lets the quit proceed. While Quit is settling it refuses: Quit
// asks again once it has settled. Otherwise it turns the request into a close
// of the main window, which windowClosing vetoes until the page has flushed.
func (a *App) quitRequested() bool {
	if a.exit.settled.Load() {
		return true
	}
	if a.exit.begun.Load() {
		logger.Info("quitRequested: refused, the shutdown is still flushing")
		return false
	}
	window := a.window.Load()
	if window == nil {
		return true
	}
	window.Close()
	return false
}

// ClosingAck is the page's "I heard the close request and own the shutdown from
// here" — called from the app:closing handler BEFORE any waiting it chooses to
// do, so the windowClosing watchdog stands down.
func (a *App) ClosingAck() {
	a.exit.acked.Store(true)
}

// Quit ends the application, once, whoever asks first: it writes every edit
// the editors hold, then quits.
func (a *App) Quit() {
	a.exit.run()
}

// settle stops the App's background work and writes every edit the editors
// hold.
func (a *App) settle() {
	if a.watcher != nil {
		a.watcher.Close()
	}
	if a.ServiceProvider.Notebooks != nil {
		a.ServiceProvider.Notebooks.StopSync()
	}
	if a.ServiceProvider.ChatNamer != nil {
		a.ServiceProvider.ChatNamer.Stop()
	}
	if a.ServiceProvider.Editor != nil {
		a.ServiceProvider.Editor.FlushAll()
	}
}

// exitGrace is how long appExit waits for the application to end the process
// after asking it to quit, before ending it itself.
const exitGrace = 500 * time.Millisecond

// appExit is how the App leaves the process, once. run settles (settle: the
// App's background work stopped and its edits written), then asks the
// application to quit (quit), and ends the process (kill) if it is still
// running exitGrace later. begun is set when run starts and settled once
// settle has returned; until settled is set the App refuses every other
// request to close the main window or quit, so nothing ends the process while
// an edit is being written. acked is the page's answer to appClosingEvent.
type appExit struct {
	settle func()
	quit   func()
	kill   func()

	begun   atomic.Bool
	settled atomic.Bool
	acked   atomic.Bool
}

// run leaves the process. Only the first call does anything; it returns once
// it has asked the application to quit.
func (x *appExit) run() {
	if x.begun.Swap(true) {
		return
	}
	logger.Info("App.Quit: exiting")
	x.settle()
	x.settled.Store(true)
	logger.Info("App.Quit: settled, quitting")
	go func() {
		time.Sleep(exitGrace)
		logger.Warn("App.Quit: the application did not exit, forcing os.Exit")
		x.kill()
	}()
	x.quit()
}

// ── Menu ──────────────────────────────────────────────────────────────────────

// buildMenu builds the application menu and holds it, with its File › Open
// Recent submenu, as the menu refreshRecent updates. Every item runs JS in the
// main window or calls the App; the menu is the single owner of the app-level
// accelerators (docs/editor-interaction-contract.md → App-Level Chords).
func (a *App) buildMenu() *application.Menu {
	js := a.menuJS
	a.chords = map[*application.MenuItem]string{}

	isMac := goruntime.GOOS == "darwin"
	openSettings := js("htmx.ajax('GET','/ui/views/settings',{target:'#settings-dialog-content',swap:'innerHTML'}).then(function(){document.getElementById('settings-dialog').showModal()})")

	appMenu := application.NewMenu()

	if isMac {
		// macOS: the AppMenu role provides "Sieve > About, Services, Hide, Quit".
		appMenu.AddRole(application.AppMenu)
	}

	file := appMenu.AddSubmenu("File")
	a.bindChord(file.Add("New Note"), "Mod+N").OnClick(js("window.sieveWorkspace?.newNote()"))
	a.bindChord(file.Add("New Chat"), "Mod+Shift+N").OnClick(js("window.sieveWorkspace?.newChat()"))
	a.bindChord(file.Add("Save"), "Mod+S").OnClick(js("window.sieveWorkspace?.activeTab?.editor?.flushSave()"))
	a.bindChord(file.Add("Close Tab"), "Mod+W").OnClick(js("window.sieveWorkspace?.closeActiveTab()"))
	// Export submenu — a home for future export targets (file, PDF, …); only the
	// clipboard target ships today. No accelerator; calls the workspace component
	// API, which fetches the clean export and copies it to the clipboard.
	exportMenu := file.AddSubmenu("Export")
	exportMenu.Add("Clipboard (Markdown)").OnClick(js("window.sieveWorkspace?.copyDocumentAs('markdown')"))
	exportMenu.Add("Clipboard (Confluence Data Center storage)").OnClick(js("window.sieveWorkspace?.copyDocumentAs('confluence')"))
	exportMenu.Add("Clipboard (Confluence Cloud storage, experimental)").OnClick(js("window.sieveWorkspace?.copyDocumentAs('confluence-cloud')"))
	file.AddSeparator()
	a.bindChord(file.Add("Open Library…"), "Mod+Shift+O").OnClick(js("window.sieveSelectLibrary()"))
	a.recentMenu = file.AddSubmenu("Open Recent")
	a.fillRecent()
	file.Add("Create New Library…").OnClick(js("window.sieveCreateLibrary()"))
	//this shuld be Preferences in App menu
	file.AddSeparator()
	settingsLabel := "Settings"
	if isMac {
		settingsLabel = "Preferences"
	}
	a.bindChord(file.Add(settingsLabel), "Mod+,").OnClick(openSettings)
	file.AddSeparator()
	if !isMac {
		// On macOS: Settings lives in Sieve > Preferences (injected by AppMenu role),
		a.bindChord(file.Add("Quit"), "Mod+Q").OnClick(func(*application.Context) {
			a.window.Load().Close()
		})
	}

	// Find/Replace belongs with the editing verbs, not with View (View is for what
	// you look at, not what you operate on). On macOS the Edit menu is the native
	// role menu and Find is its own top-level menu — a normal idiom for Mac text
	// editors (Sublime Text, BBEdit). Linux/Windows get the conventional
	// Edit ▸ Find.
	var find *application.Menu
	if isMac {
		appMenu.AddRole(application.EditMenu)
		find = appMenu.AddSubmenu("Find")
	} else {
		find = appMenu.AddSubmenu("Edit").AddSubmenu("Find")
	}
	// One accelerator per row, chosen by platform, rather than parallel rows for
	// both conventions: F3/Shift+F3 is the Windows/Linux idiom, Mod+G/Mod+Shift+G
	// the macOS one, and on Windows/Linux Ctrl+G conventionally means "go to line".
	// A MenuItem carries exactly one accelerator.
	a.bindChord(find.Add("Find and Replace…"), "Mod+F").OnClick(js("window.sieveWorkspace?.toggleFind()"))
	if isMac {
		a.bindChord(find.Add("Find Next"), "Mod+G").OnClick(js("window.sieveWorkspace?.findNext()"))
		a.bindChord(find.Add("Find Previous"), "Mod+Shift+G").OnClick(js("window.sieveWorkspace?.findPrev()"))
	} else {
		a.bindChord(find.Add("Find Next"), "F3").OnClick(js("window.sieveWorkspace?.findNext()"))
		a.bindChord(find.Add("Find Previous"), "Shift+F3").OnClick(js("window.sieveWorkspace?.findPrev()"))
	}
	find.AddSeparator()
	a.bindChord(find.Add("Find in Notes…"), "Mod+Shift+F").OnClick(js("window.sieveSidebarSearch?.()"))

	view := appMenu.AddSubmenu("View")
	// View rows are the appearance tier: Mod+Alt, per the keyboard shortcut
	// taxonomy in docs/editor-interaction-contract.md, pinned by
	// TestBuildMenu_ChordTaxonomy. Toggle Line Numbers stays chord-less because
	// the letter its name asks for, Ctrl+Alt+L, is the GNOME screen lock.
	a.bindChord(view.Add("Toggle Sidebar"), "Mod+Alt+S").OnClick(js("htmx.ajax('POST','/api/session/toggle/sidebar',{swap:'none'})"))
	a.bindChord(view.Add("Toggle Meta Panel"), "Mod+Alt+I").OnClick(js("htmx.ajax('POST','/api/session/toggle/meta',{swap:'none'})"))
	view.Add("Toggle Ask Panel").OnClick(js("htmx.ajax('POST','/api/session/toggle/askpanel',{swap:'none'})"))
	view.Add("Toggle Prompts").OnClick(js("htmx.ajax('POST','/api/session/toggle/prompts',{swap:'none'})"))
	view.Add("Toggle Line Numbers").OnClick(js("htmx.ajax('POST','/api/session/toggle/linenumbers',{swap:'none'})"))
	a.bindChord(view.Add("Toggle Editor Mode"), "Mod+Alt+M").OnClick(js("window.sieveWorkspace?.activeTab?.editor?.toggleMode()"))
	view.AddSeparator()
	a.bindChord(view.Add("Toggle AI Blocks"), "Mod+Alt+J").OnClick(js("window.sieveWorkspace?.activeTab?.editor?.toggleAiBlocks()"))
	a.bindChord(view.Add("Toggle Presentation Mode"), "Mod+Alt+P").OnClick(js("window.sieveWorkspace?.togglePresentation()"))
	a.bindChord(view.Add("Quick Switcher"), "Mod+P").OnClick(js("htmx.ajax('GET','/ui/views/search/dialog',{target:'#quickswitcher-dialog-content',swap:'innerHTML'}).then(function(){document.getElementById('quickswitcher-dialog').showModal()})"))
	view.AddSeparator()
	// The letter is b, for bar: Ctrl+Alt+T is the Linux terminal grab.
	a.bindChord(view.Add("Show Toolbar"), "Mod+Alt+B").OnClick(
		js("htmx.ajax('POST','/api/session/toggle/toolbar',{swap:'none'})"))
	view.AddSeparator()
	// Editor-scale stepping (LookAndFeel.EditorScaleSteps). This is a settings
	// mutation, not a transient zoom: the endpoint persists via UpdateSettings so
	// the size survives a restart, then fires the same HX-Trigger:settings:changed
	// the settings-panel save uses, which busts the /ui/theme.css cache-buster link
	// (see index.html's settings:changed listener) so the change is visible
	// immediately. A MenuItem carries exactly one accelerator (see the Find
	// comment above), so "Mod+=" is the sole chord for increase — the same key
	// browsers use for zoom-in, chosen so Shift isn't required on a US layout.
	a.bindChord(view.Add("Increase Editor Font"), "Mod+=").OnClick(
		js("htmx.ajax('POST','/api/settings/editor-scale/step?dir=up',{swap:'none'})"))
	a.bindChord(view.Add("Decrease Editor Font"), "Mod+-").OnClick(
		js("htmx.ajax('POST','/api/settings/editor-scale/step?dir=down',{swap:'none'})"))
	a.bindChord(view.Add("Reset Editor Font"), "Mod+0").OnClick(
		js("htmx.ajax('POST','/api/settings/editor-scale/step?dir=reset',{swap:'none'})"))

	// Tools rows are the generate tier: Mod+Shift, for anything that changes what
	// the document says (AI and insertion alike).
	tools := appMenu.AddSubmenu("Tools")
	a.bindChord(tools.Add("Smart Metadata"), "Mod+Shift+M").OnClick(
		js("window.SieveAI?.smartMetadata()"))
	tools.AddSeparator()
	a.bindChord(tools.Add("Smart File"), "Mod+Shift+E").OnClick(js("window.SieveAI?.smartFile()"))
	a.bindChord(tools.Add("Keep & Smart File"), "Mod+Shift+Return").OnClick(js("window.SieveAI?.keepAndSmartFile()"))
	tools.AddSeparator()
	// Block-insertion chords. The native menu is the single owner of these
	// app-level accelerators (see docs/editor-interaction-contract.md → App-Level
	// Chords); each calls the component API directly — workspace chrome methods
	// for the insert dialogs, editor.createBlock for the direct insert.
	a.bindChord(tools.Add("Insert WebClip"), "Mod+Shift+W").OnClick(
		js("window.sieveWorkspace?.openWebClipDialog()"))
	a.bindChord(tools.Add("Insert URL Card"), "Mod+Shift+L").OnClick(
		js("window.sieveWorkspace?.openUrlCardDialog()"))
	a.bindChord(tools.Add("Insert Diagram"), "Mod+Shift+D").OnClick(
		js("window.sieveWorkspace?.activeTab?.editor?.createBlock('diagram', {})"))

	help := appMenu.AddSubmenu("Help")
	a.bindChord(help.Add("Shortcuts"), "Mod+/").OnClick(js("htmx.ajax('GET','/ui/views/help',{target:'#help-dialog-content',swap:'innerHTML'}).then(function(){document.getElementById('help-dialog').showModal()})"))
	// Dedicated licenses dialog (licenses.html into the shared #help-dialog
	// container) — the native About box is plain text and cannot hold the
	// license list, so this is the discoverable route to it.
	help.Add("Open Source Licenses").OnClick(js("htmx.ajax('GET','/ui/views/licenses',{target:'#help-dialog-content',swap:'innerHTML'}).then(function(){document.getElementById('help-dialog').showModal()})"))
	if !isMac {
		// On Linux/Windows: About belongs in Help
		help.Add("About").OnClick(func(*application.Context) {
			a.app.Load().Dialog.Info().
				SetTitle("About Sieve").
				SetMessage("Sieve " + version + "\n\n" + aboutMessage).
				AttachToWindow(a.window.Load()).
				Show()
		})
	}

	a.menu = appMenu
	return appMenu
}

// fillRecent adds one File › Open Recent row per recent library, each
// switching the page to it.
func (a *App) fillRecent() {
	var recents []services.Library
	if a.ServiceProvider != nil && a.ServiceProvider.Library != nil {
		recents = a.ServiceProvider.Library.Recent()
	} else {
		recents = a.library.Recent()
	}
	for _, entry := range recents {
		a.recentMenu.Add(entry.Name).OnClick(a.menuJS(fmt.Sprintf(`window.sieveSwitchLibrary(%q)`, entry.Ref)))
	}
}

// refreshRecent rebuilds File › Open Recent from the recent libraries as they
// are now, in the menu on screen. It does nothing before buildMenu has run.
func (a *App) refreshRecent() {
	if a.menu == nil {
		return
	}
	application.InvokeSync(func() {
		a.recentMenu.Clear()
		a.fillRecent()
		a.menu.Update()
	})
}

// menuJS is the click handler of a menu item that runs script in the main
// window.
func (a *App) menuJS(script string) func(*application.Context) {
	return func(*application.Context) {
		logger.Debug("Menu Action: executing JS", "script", script)
		a.window.Load().ExecJS(script)
	}
}

// bindChord gives item the accelerator chord, written in the notation of the
// keyboard shortcut taxonomy (docs/editor-interaction-contract.md): the
// modifiers Mod (the platform command key), Shift and Alt, then the key, as in
// "Mod+Shift+N" or "Shift+F3". buildMenu declares every accelerator through it.
func (a *App) bindChord(item *application.MenuItem, chord string) *application.MenuItem {
	a.chords[item] = chord
	return item.SetAccelerator(strings.Replace(chord, "Mod+", "CmdOrCtrl+", 1))
}

// ── Store info ────────────────────────────────────────────────────────────────

type StoreInfo struct {
	Root               string           `json:"root"`
	Hostname           string           `json:"hostname"`
	BuffersPath        string           `json:"buffersPath"`
	NotesPath          string           `json:"notesPath"`
	IsNew              bool             `json:"isNew"`
	Tier               domain.Tier      `json:"tier"`
	Cli                string           `json:"cli"`
	Debug              bool             `json:"debug"`
	AutosaveDebounce   int              `json:"autosaveDebounce"`
	ThemeName          string           `json:"themeName"`
	ThemeVars          domain.ThemeVars `json:"themeVars"`
	MaxHistoryVersions int              `json:"maxHistoryVersions"`
	CLITimeoutLong     int              `json:"cliTimeoutLong"`
	MaxAttachmentBytes int              `json:"maxAttachmentBytes"`
	SpellcheckEnabled  bool             `json:"spellcheckEnabled"`
	ShowPrompts        bool             `json:"showPrompts"`
}

func (a *App) getStoreInfo() StoreInfo {
	if a.storePath == "" || a.State == nil {
		logger.Warn("getStoreInfo: store not open")
		return StoreInfo{
			ThemeVars: domain.ThemeVars{},
		}
	}

	logger.Info("getStoreInfo", "root", a.storePath)
	liveSettings := a.State.LoadSettings()

	return StoreInfo{
		Root:               a.storePath,
		Hostname:           a.hostname,
		BuffersPath:        filepath.Join(a.storePath, a.hostname, "buffers"),
		NotesPath:          a.notesDir(),
		IsNew:              a.Documents.Count() == 0,
		Tier:               liveSettings.Tier(),
		Cli:                liveSettings.CLI,
		Debug:              liveSettings.Debug,
		AutosaveDebounce:   liveSettings.AutosaveDebounce,
		ThemeName:          liveSettings.Theme,
		ThemeVars:          domain.LoadTheme(liveSettings.Theme, a.loadThemeOverride(liveSettings.Theme), a.themesFS),
		MaxHistoryVersions: liveSettings.MaxHistoryVersions,
		CLITimeoutLong:     liveSettings.CLITimeoutLong,
		MaxAttachmentBytes: liveSettings.MaxAttachmentBytes,
		SpellcheckEnabled:  liveSettings.SpellcheckEnabled(),
		ShowPrompts:        a.State.LoadSession().ShowPrompts,
	}
}

// ── Bootstrapping ─────────────────────────────────────────────────────────────

// PickDirectory opens the native directory chooser and returns the selected
// absolute path ("" if cancelled). Unlike SelectVault it has NO side effects —
// no validation, no store switch — so it is a reusable path picker for form
// fields (e.g. a containment directory grant). The frontend awaits it and drops
// the result straight into the field.
func (a *App) PickDirectory() (string, error) {
	return a.chooseDirectory("Select a directory to grant")
}

// chooseDirectory asks for a directory with the native chooser, over the main
// window, and returns its absolute path ("" if cancelled). It errors when the
// App is not yet attached to a running application.
func (a *App) chooseDirectory(title string) (string, error) {
	app := a.app.Load()
	if app == nil {
		return "", errNotAttached
	}
	return app.Dialog.OpenFileWithOptions(&application.OpenFileDialogOptions{
		Title:                title,
		CanChooseDirectories: true,
		CanCreateDirectories: true,
		Window:               a.window.Load(),
	}).PromptForSingleSelection()
}

// errNotAttached is the error of a native dialog asked for before the App is
// attached to the Wails application.
var errNotAttached = errors.New("app is not attached to the application")

func (a *App) SelectVault() (string, error) {
	logger.Info("SelectVault: triggered")
	path, err := a.chooseDirectory("Select Sieve Store")
	logger.Debug("SelectVault: dialog returned", "path", path, "err", err)
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil
	}
	if err := a.library.Validate(path); err != nil {
		logger.Warn("SelectVault: validation failed", "path", path, "err", err)
		return "", fmt.Errorf("this directory does not look like a Sieve store: %w", err)
	}

	logger.Debug("SelectVault: setting storePath and calling startup", "path", path)
	a.storePath = path
	a.startup()

	logger.Debug("SelectVault: startup completed", "resulting_storePath", a.storePath)
	if a.storePath == "" {
		logger.Warn("SelectVault: startup rejected the folder")
		return "", fmt.Errorf("failed to load the selected store")
	}
	logger.Info("store selected", "path", path)
	return path, nil
}

func (a *App) CreateVault() (string, error) {
	logger.Info("CreateVault: triggered")
	path, err := a.chooseDirectory("Select Folder to Initialize Store")
	logger.Debug("CreateVault: dialog returned", "path", path, "err", err)
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil
	}

	logger.Debug("CreateVault: setting storePath and calling startup", "path", path)
	a.storePath = path
	a.startup()

	logger.Debug("CreateVault: startup completed", "resulting_storePath", a.storePath)
	if a.storePath == "" {
		logger.Warn("CreateVault: startup rejected the folder")
		return "", fmt.Errorf("selected folder must be empty or an existing Sieve store")
	}
	logger.Info("store creation initialized", "path", path)
	return path, nil
}

// GetActiveUUID returns the UUID of the currently active tab in the session.
// Used by the no-reload library switch to reinitialize the editor in place.
func (a *App) GetActiveUUID() string {
	if a.ServiceProvider == nil || a.ServiceProvider.State == nil {
		return ""
	}
	session := a.ServiceProvider.State.LoadSession()
	if session.ActiveIdx >= 0 && session.ActiveIdx < len(session.Tabs) {
		return session.Tabs[session.ActiveIdx].ID
	}
	return ""
}

//TODO  - WHY IS ALL THIS HERE - its hsuld be part of the Library Service
//ITS MAKIGN ASSUMPTIONS ABOUT FILE FORMATS?PATHS and all of the was supposed
//to be encapsualetd within the Library - service.  Listeners or call back hooks should be
//registered if the APP code really needs to do things with vcariables oin its scope
//but once we have Fucntions using Services injected and the Library Service is responsible
// for managing the store and its lifecycle - then the App should not be doing any of this work - its a violation of encapsulation and separation of concerns.  The Library Service should be able to manage all of this without the App needing to know about it.  The App should just call LibraryService.SwitchLibrary(path) and the Library Service should handle all of the validation, state management, and event broadcasting related to switching libraries.  This would make the code cleaner, more modular, and easier to maintain.  The App should not be directly interacting with the file system or managing the store path - that should all be handled by the Library Service.  The App's role should be to provide a user interface and delegate library management tasks to the Library Service.

// SwitchLibrary switches to an existing library at path without opening a file
// dialog. Used by the File > Open Recent submenu.
func (a *App) SwitchLibrary(path string) (string, error) {
	if err := a.library.Validate(path); err != nil {
		return "", fmt.Errorf("invalid library: %w", err)
	}
	if a.ServiceProvider != nil && a.ServiceProvider.Editor != nil {
		// CloseAll (not FlushAll): startup() below replaces this EditorService, so
		// we must stop its armed autosave timers too, or they fire a delayed write
		// against the old library after the switch. See EditorService.CloseAll.
		a.ServiceProvider.Editor.CloseAll()
	}
	a.storePath = path
	a.startup()
	if a.storePath == "" {
		return "", fmt.Errorf("failed to load the selected library")
	}
	a.refreshRecent()
	return path, nil
}

func (a *App) InitVault(path string) error {
	logger.Info("InitVault: triggered", "raw_path", path)
	if path == "" {
		return fmt.Errorf("path cannot be empty")
	}
	if strings.HasPrefix(path, "~") {
		home, _ := os.UserHomeDir()
		path = filepath.Join(home, path[1:])
		logger.Debug("InitVault: resolved tilde", "new_path", path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		logger.Error("InitVault: absolute path resolution failed", "err", err)
		return fmt.Errorf("invalid path: %w", err)
	}
	logger.Debug("InitVault: absolute path determined", "abs", abs)

	if err := os.MkdirAll(abs, 0o755); err != nil {
		logger.Error("InitVault: MkdirAll failed", "abs", abs, "err", err)
		return fmt.Errorf("could not create directory: %w", err)
	}
	logger.Debug("InitVault: directory exists/created", "abs", abs)

	logger.Debug("InitVault: setting storePath and calling startup", "abs", abs)
	a.storePath = abs
	a.startup()

	logger.Debug("InitVault: startup completed", "resulting_storePath", a.storePath)
	if a.storePath == "" {
		logger.Warn("InitVault: startup rejected the folder")
		return fmt.Errorf("folder must be empty or an existing Sieve store")
	}

	cfg := config.LoadGlobalConfig()
	cfg.LastStorePath = abs
	if err := cfg.Save(); err != nil {
		logger.Warn("InitVault: failed to save global config", "err", err)
		return fmt.Errorf("could not update global config: %w", err)
	}
	logger.Info("store initialized manually — READY", "path", abs)
	return nil
}

// ── File manager ──────────────────────────────────────────────────────────────

// ShowInFilesByID reveals a container — a document, a chat or a notebook — a
// prompt, or a folder in the OS file manager.
func (a *App) ShowInFilesByID(id string) error {
	if strings.HasPrefix(id, "prompt:") {
		return a.showInFiles(a.promptsDir())
	}
	if a.ServiceProvider != nil && a.ServiceProvider.Containers != nil {
		if c, err := a.ServiceProvider.Containers.Load(id); err == nil {
			if stored, ok := c.(storedContainer); ok {
				return a.showInFiles(stored.Storable().ExternalRef())
			}
		}
	}
	// Folder: id is an ExternalRef (e.g. "store/my-folder") — resolvePath handles it.
	return a.showInFiles(id)
}

// storedContainer is a container as the store holds it, which every container
// Containers loads is.
type storedContainer interface {
	Storable() store.MetaStorable
}

var (
	_ storedContainer = (*domain.Note)(nil)
	_ storedContainer = (*domain.Buffer)(nil)
	_ storedContainer = (*domain.Chat)(nil)
	_ storedContainer = (*domain.Notebook)(nil)
)

func (a *App) assetAt(address string) (store.AssetStorable, error) {
	addr, err := domain.ParseAddress(strings.TrimSpace(address))
	if err != nil {
		return nil, fmt.Errorf("open asset: %w", err)
	}
	if addr.IsContainer() {
		return nil, fmt.Errorf("open asset: %s names a container, not an asset", address)
	}
	if a.Assets == nil {
		return nil, fmt.Errorf("open asset: no store is open")
	}
	asset, err := a.Assets.Asset(addr.Container, addr.Leaf)
	if err != nil {
		return nil, fmt.Errorf("open asset: %w", err)
	}
	return asset, nil
}

// OpenAsset opens the asset address names with the desktop's own handler for
// it when the asset's name is viewable (domain.AssetName.Viewable), and
// otherwise reveals its file in the file manager, as it does on Windows.
// address must be the absolute address of an asset of its container; anything
// else is refused.
func (a *App) OpenAsset(address string) error {
	asset, err := a.assetAt(address)
	if err != nil {
		return err
	}
	if !domain.AssetName(asset.Key()).Viewable() || goruntime.GOOS == "windows" {
		return a.showInFiles(asset.ExternalRef())
	}
	path := a.resolvePath(asset.ExternalRef())
	opener := "xdg-open"
	if goruntime.GOOS == "darwin" {
		opener = "open"
	}
	logger.Debug("OpenAsset", "path", path, "os", goruntime.GOOS)
	return exec.Command(opener, path).Start()
}

// RevealAsset reveals the asset file for address in the desktop's file manager.
func (a *App) RevealAsset(address string) error {
	asset, err := a.assetAt(address)
	if err != nil {
		return err
	}
	return a.showInFiles(asset.ExternalRef())
}

// ExportAsset prompts the user to save the asset file for address to the filesystem
// via a native save file dialog and writes the asset body.
func (a *App) ExportAsset(address string) error {
	asset, err := a.assetAt(address)
	if err != nil {
		return err
	}
	app := a.app.Load()
	if app == nil {
		return errNotAttached
	}
	chosen, err := app.Dialog.SaveFileWithOptions(&application.SaveFileDialogOptions{
		Filename:             asset.Key(),
		Title:                "Export",
		CanCreateDirectories: true,
		Window:               a.window.Load(),
	}).PromptForSingleSelection()
	if err != nil {
		return err
	}
	if chosen == "" {
		return nil
	}
	return os.WriteFile(chosen, asset.Body(), 0o644)
}

func (a *App) showInFiles(path string) error {
	resolved := a.resolvePath(path)
	info, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch goruntime.GOOS {
	case "darwin":
		if info.IsDir() {
			cmd = exec.Command("open", resolved)
		} else {
			cmd = exec.Command("open", "-R", resolved)
		}
	case "windows":
		if info.IsDir() {
			cmd = exec.Command("explorer", resolved)
		} else {
			cmd = exec.Command("explorer", "/select,"+resolved)
		}
	default:
		if info.IsDir() {
			cmd = exec.Command("xdg-open", resolved)
		} else {
			abs, err := filepath.Abs(resolved)
			if err == nil {
				fileURI := "file://" + (&url.URL{Path: abs}).EscapedPath()
				if err := exec.Command("gdbus", "call", "--session", "--dest", "org.freedesktop.FileManager1", "--object-path", "/org/freedesktop/FileManager1", "--method", "org.freedesktop.FileManager1.ShowItems", fmt.Sprintf("['%s']", fileURI), "").Run(); err == nil {
					return nil
				}
			}
			cmd = exec.Command("xdg-open", filepath.Dir(resolved))
		}
	}
	logger.Debug("ShowInFiles", "path", resolved, "os", goruntime.GOOS)
	return cmd.Start()
}

// ── Internal helpers ──────────────────────────────────────────────────────────

// resolvePath converts a store-relative path to an absolute filesystem path.
func (a *App) resolvePath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	if a.storePath != "" {
		return filepath.Join(a.storePath, path)
	}
	return path
}

// loadThemeOverride reads the store-local theme override file for name, if any.
// Returns nil when no override exists or the store is not open.
func (a *App) loadThemeOverride(name string) []byte {
	if a.storePath == "" || name == "" {
		return nil
	}
	data, _ := os.ReadFile(filepath.Join(a.storePath, "themes", name+".json"))
	return data
}

// migrateStateFiles moves settings.json and session.json from hostDir to
// configDir. For settings.json it uses a smart merge: if the old file has a
// "cli" field and the new file does not, the old file wins (it carries real
// user configuration; the new file was likely written with defaults on the
// first startup before migration ran). session.json is only moved if absent
// in the new location.
func migrateStateFiles(hostDir, configDir string) {
	migrateSettings(
		filepath.Join(hostDir, "settings.json"),
		filepath.Join(configDir, "settings.json"),
	)

	oldSession := filepath.Join(hostDir, "session.json")
	nwSession := filepath.Join(configDir, "session.json")
	if _, err := os.Stat(oldSession); err != nil {
		return
	}
	if _, err := os.Stat(nwSession); err == nil {
		return
	}
	if err := os.Rename(oldSession, nwSession); err != nil {
		logger.Warn("state migration failed", "file", "session.json", "err", err)
	} else {
		logger.Info("migrated state file", "from", oldSession, "to", nwSession)
	}
}

// migrateSettings handles the settings.json migration. If the old file has a
// "cli" field and the new file is absent or has no "cli", the old file is
// copied to the new location (overwriting defaults-only stubs).
func migrateSettings(oldPath, newPath string) {
	oldData, err := os.ReadFile(oldPath)
	if err != nil {
		return
	}

	var oldSettings domain.Settings
	if err := json.Unmarshal(oldData, &oldSettings); err != nil || oldSettings.CLI == "" {
		if _, err := os.Stat(newPath); os.IsNotExist(err) {
			if err := os.Rename(oldPath, newPath); err != nil {
				logger.Warn("migrateSettings: rename failed", "err", err)
			} else {
				logger.Info("migrated settings.json", "from", oldPath, "to", newPath)
			}
		}
		return
	}

	if newData, err := os.ReadFile(newPath); err == nil {
		var newSettings domain.Settings
		if json.Unmarshal(newData, &newSettings) == nil && newSettings.CLI != "" {
			return
		}
	}

	if err := os.WriteFile(newPath, oldData, 0o644); err != nil {
		logger.Warn("migrateSettings: write failed", "err", err)
		return
	}
	os.Remove(oldPath)
	logger.Info("migrated settings.json (cli merge)", "from", oldPath, "to", newPath)
}
