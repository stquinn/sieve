package main

import (
	"context"
	"errors"
	"fmt"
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

	"sieve/logger"
	"sieve/requesthandlers"
	"sieve/sieve"
	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/bound"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
	"sieve/store"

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
	// menuCommandEvent is a click of a menu item the page acts on, carrying the
	// MenuCommand it asks for.
	menuCommandEvent = "menu:command"
	// blockChangedEvent is a block a job changed in the active container,
	// carrying the editor.BlockChanged.
	blockChangedEvent = "editor:block-changed"
	// marksEvent is the inspection marks of the active container, carrying the
	// editor.Marks.
	marksEvent = "editor:marks"
	// inkEvent is a change to the ink of a note a view holds open, carrying the
	// notebook.InkEvent.
	inkEvent = "notebook:ink"
	// commandResultEvent is a step of a slash command after the one its call
	// returned, carrying the editor.CommandResult.
	commandResultEvent = "editor:command-result"
	// containerUpdatedEvent is what a stored container is now, carrying the
	// editor.ContainerUpdated.
	containerUpdatedEvent = "container:updated"
	// containerDeletedEvent is a container gone, carrying the
	// editor.ContainerDeleted.
	containerDeletedEvent = "container:deleted"
	// sessionUpdatedEvent is a write of the session, carrying the
	// SessionUpdated.
	sessionUpdatedEvent = "session:updated"
	// jobsChangedEvent is the whole job snapshot after a transition, carrying
	// the services.JobsSnapshot.
	jobsChangedEvent = "jobs:changed"
	// invalidateEvent is a subject the views show gone stale, carrying the
	// Invalidation.
	invalidateEvent = "workspace:invalidate"
	// drawPageEvent is a page of a note asked of the page to draw, carrying the
	// notebook.PageDrawRequest.
	drawPageEvent = "notebook:draw-page"
)

func init() {
	application.RegisterEvent[application.Void](appClosingEvent)
	application.RegisterEvent[FileDrop](filesDroppedEvent)
	application.RegisterEvent[MenuCommand](menuCommandEvent)
	application.RegisterEvent[editor.BlockChanged](blockChangedEvent)
	application.RegisterEvent[editor.Marks](marksEvent)
	application.RegisterEvent[notebook.InkEvent](inkEvent)
	application.RegisterEvent[editor.CommandResult](commandResultEvent)
	application.RegisterEvent[editor.ContainerUpdated](containerUpdatedEvent)
	application.RegisterEvent[editor.ContainerDeleted](containerDeletedEvent)
	application.RegisterEvent[SessionUpdated](sessionUpdatedEvent)
	application.RegisterEvent[services.JobsSnapshot](jobsChangedEvent)
	application.RegisterEvent[Invalidation](invalidateEvent)
	application.RegisterEvent[notebook.PageDrawRequest](drawPageEvent)
}

// The events the App tells the page for the services that raise them.
var (
	_ editor.ContainerEvents     = (*App)(nil)
	_ notebook.Invalidator       = (*App)(nil)
	_ notebook.PageDrawEvents    = (*App)(nil)
	_ services.StateEvents       = (*App)(nil)
	_ services.JobEvents         = (*App)(nil)
	_ ai.PromptEvents            = (*App)(nil)
	_ sieve.DiskListener         = (*App)(nil)
	_ requesthandlers.ViewEvents = (*App)(nil)
)

// Topic is a subject an Invalidation names stale: what the views show that no
// container's update says. A view showing it refetches when told.
type Topic string

const (
	// TopicPrompts is the prompt library changed, or the prompts panel shown or
	// hidden.
	TopicPrompts Topic = "prompts"
	// TopicSettings is the settings written.
	TopicSettings Topic = "settings"
	// TopicLibrary is the open library changed.
	TopicLibrary Topic = "library"
	// TopicFolders is a folder of the Library made, renamed or deleted.
	TopicFolders Topic = "folders"
	// TopicAssets is a file a container keeps beside it added, changed or
	// deleted.
	TopicAssets Topic = "assets"
	// TopicInk is the ink link, its session's numbers, what a tablet offers, a
	// sync's progress or the Live view changed.
	TopicInk Topic = "ink"
)

// Invalidation is Topic gone stale. It carries none of what the views show:
// they refetch it.
type Invalidation struct {
	Topic Topic `json:"topic"`
}

// SessionUpdated is a write of the session: the parts of it the write changed
// (domain.Session.Changes), empty, never nil, for a write that changed none, and
// the session written, as the page paints it, whole. Session is nil while no
// library is open to read it in. A view that refetches what it shows does so
// when Parts names a part it shows.
type SessionUpdated struct {
	Parts   []domain.SessionPart `json:"parts"`
	Session *editor.PageSession  `json:"session"`
}

// ContainerUpdated tells the page u (containerUpdatedEvent).
func (a *App) ContainerUpdated(u editor.ContainerUpdated) { a.emit(containerUpdatedEvent, u) }

// ContainerDeleted tells the page container uuid, of kind, gone
// (containerDeletedEvent).
func (a *App) ContainerDeleted(uuid string, kind domain.ContainerKind) {
	a.emit(containerDeletedEvent, editor.ContainerDeleted{UUID: uuid, Kind: kind})
}

// JobsChanged tells the page s (jobsChangedEvent).
func (a *App) JobsChanged(s services.JobsSnapshot) { a.emit(jobsChangedEvent, s) }

// SessionChanged tells the page the parts of the session a write changed and
// the session written, as the open library's workspace shapes it
// (sessionUpdatedEvent), and the prompts topic when it showed or hid the prompts
// panel, so the panel refetches what it shows.
func (a *App) SessionChanged(before, after domain.Session) {
	parts := before.Changes(after)
	if parts == nil {
		parts = []domain.SessionPart{}
	}
	updated := SessionUpdated{Parts: parts}
	if current := a.orch.Current(); current != nil && current.Workspace != nil {
		page := current.Workspace.PageSessionOf(after)
		updated.Session = &page
	}
	a.emit(sessionUpdatedEvent, updated)
	if before.ShowPrompts != after.ShowPrompts {
		a.invalidate(TopicPrompts)
	}
}

// SettingsChanged tells the page the settings topic.
func (a *App) SettingsChanged(_, _ domain.Settings) { a.invalidate(TopicSettings) }

// PromptsChanged tells the page the prompts topic.
func (a *App) PromptsChanged() { a.invalidate(TopicPrompts) }

// InkChanged tells the page the ink topic.
func (a *App) InkChanged() { a.invalidate(TopicInk) }

// FoldersChanged tells the page the folders topic.
func (a *App) FoldersChanged() { a.invalidate(TopicFolders) }

// AssetsChanged tells the page the assets topic.
func (a *App) AssetsChanged() { a.invalidate(TopicAssets) }

// LibraryChanged tells the page what of changes, read off the disk by the
// store, is no container's write: a folder changed is the folders topic, a
// container's assets changed the assets topic, each told once.
func (a *App) LibraryChanged(changes []store.Change) {
	topics := map[store.ChangedPart]Topic{store.ChangedFolder: TopicFolders, store.ChangedAsset: TopicAssets}
	told := map[Topic]bool{}
	for _, change := range changes {
		if topic, ok := topics[change.Part]; ok && !told[topic] {
			told[topic] = true
			a.invalidate(topic)
		}
	}
}

// PageDrawRequested tells the page r (drawPageEvent). Before the main window
// exists there is no page to ask, which wraps notebook.ErrNoDrawer.
func (a *App) PageDrawRequested(r notebook.PageDrawRequest) error {
	if a.window.Load() == nil {
		return fmt.Errorf("%w: no window is open", notebook.ErrNoDrawer)
	}
	a.emit(drawPageEvent, r)
	return nil
}

// Listening tells the page, which has only now begun to listen, what it would
// have missed and cannot ask for: the job snapshot, and an update of every open
// container a save is owed. Before a library is open there is neither.
func (a *App) Listening() {
	current := a.orch.Current()
	if current == nil {
		return
	}
	if current.Jobs != nil {
		a.JobsChanged(current.Jobs.Snapshot())
	}
	if current.Editor != nil {
		current.Editor.TellEdited()
	}
}

// invalidate tells the page topic (invalidateEvent).
func (a *App) invalidate(topic Topic) { a.emit(invalidateEvent, Invalidation{Topic: topic}) }

// BlockChanged tells the page e (blockChangedEvent).
func (a *App) BlockChanged(e editor.BlockChanged) { a.emit(blockChangedEvent, e) }

// Marks tells the page m (marksEvent).
func (a *App) Marks(m editor.Marks) { a.emit(marksEvent, m) }

// Ink tells the page e (inkEvent).
func (a *App) Ink(e notebook.InkEvent) { a.emit(inkEvent, e) }

// CommandResult tells the page r (commandResultEvent).
func (a *App) CommandResult(r editor.CommandResult) { a.emit(commandResultEvent, r) }

// pageEvents is where events for the page are told: what the Wails
// application's event manager is to the App.
type pageEvents struct {
	emitter interface {
		Emit(name string, data ...any) bool
	}
}

// emit tells the page the event name carrying data; before the application
// is attached it tells nothing.
func (a *App) emit(name string, data any) {
	if page := a.page.Load(); page != nil {
		page.emitter.Emit(name, data)
	}
}

// MenuCommand is what a menu item asks of the page: Verb, and for
// MenuOpenRecent the library to open.
type MenuCommand struct {
	Verb MenuVerb `json:"verb"`
	// Path is the root of the library MenuOpenRecent opens; "" for every
	// other verb.
	Path string `json:"path,omitempty"`
}

// MenuVerb is what a menu item the page acts on asks of it, one for each
// such item.
type MenuVerb string

const (
	MenuNewNote               MenuVerb = "new-note"
	MenuNewChat               MenuVerb = "new-chat"
	MenuSave                  MenuVerb = "save"
	MenuCloseTab              MenuVerb = "close-tab"
	MenuExportMarkdown        MenuVerb = "export-markdown"
	MenuExportConfluence      MenuVerb = "export-confluence"
	MenuExportConfluenceCloud MenuVerb = "export-confluence-cloud"
	MenuOpenLibrary           MenuVerb = "open-library"
	MenuOpenRecent            MenuVerb = "open-recent"
	MenuCreateLibrary         MenuVerb = "create-library"
	MenuSettings              MenuVerb = "settings"
	MenuFind                  MenuVerb = "find"
	MenuFindNext              MenuVerb = "find-next"
	MenuFindPrevious          MenuVerb = "find-previous"
	MenuFindInNotes           MenuVerb = "find-in-notes"
	MenuQuickSwitcher         MenuVerb = "quick-switcher"
	MenuToggleEditorMode      MenuVerb = "toggle-editor-mode"
	MenuToggleAIBlocks        MenuVerb = "toggle-ai-blocks"
	MenuPresentation          MenuVerb = "presentation"
	MenuSmartMetadata         MenuVerb = "smart-metadata"
	MenuSmartFile             MenuVerb = "smart-file"
	MenuKeepAndSmartFile      MenuVerb = "keep-and-smart-file"
	MenuInsertWebClip         MenuVerb = "insert-web-clip"
	MenuInsertURLCard         MenuVerb = "insert-url-card"
	MenuInsertDiagram         MenuVerb = "insert-diagram"
	MenuShortcuts             MenuVerb = "shortcuts"
	MenuLicenses              MenuVerb = "licenses"
)

// FileDrop is where on the page a file drop landed: the point under the
// pointer, in CSS pixels relative to the webview.
type FileDrop struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// App is the Wails shell: it holds the Wails application and its main window,
// which it creates once the application has started and the library has been
// opened, builds the application menu, and is the desktop the page asks
// through bound.Desktop, the only way the page reaches it.
type App struct {
	// app and window are read from Wails' own goroutines (the single-instance
	// listener among them, which runs before the window exists), so both are
	// held atomically.
	app           atomic.Pointer[application.App]
	window        atomic.Pointer[application.WebviewWindow]
	windowOptions application.WebviewWindowOptions
	// page is where the App's events for the page are told: the Wails
	// application's event manager once attach has run, and nothing before.
	page atomic.Pointer[pageEvents]
	// menu is the application menu buildMenu made; recentMenu is its
	// File › Open Recent submenu, which refreshRecent rebuilds in place.
	menu       *application.Menu
	recentMenu *application.Menu
	// chords is the accelerator of each menu item, as buildMenu declared it
	// through bindChord.
	chords map[*application.MenuItem]string

	hostname string

	// orch is what opens, switches and closes the library; main sets it before
	// the application runs.
	orch    sieve.LifecycleOrchestrator
	library services.LibraryService // the recents File › Open Recent lists
	exit    *appExit                // how Quit leaves the process; NewApp sets it

	// started is closed when the first startup has returned, whatever it
	// decided. See awaitStartup.
	started     chan struct{}
	startedOnce sync.Once
}

// NewApp builds the Wails app backend, which lists library's recents.
func NewApp(library services.LibraryService) *App {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "localhost"
	}

	a := &App{
		hostname: hostname,
		library:  library,
		started:  make(chan struct{}),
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
// Whatever reads the open library to answer a request waits here: read
// earlier, an open library looks like no library.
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

// root is the open library's root; "" when none is open.
func (a *App) root() string {
	if current := a.orch.Current(); current != nil {
		return current.Library.Ref
	}
	return ""
}

func (a *App) promptsDir() string {
	return filepath.Join(a.root(), a.hostname, "prompts")
}

// ── Lifecycle ─────────────────────────────────────────────────────────────────

// attach gives the App the Wails application it is the shell of, and the
// options its main window is created with, and starts the App once the
// application has started. It must be called before the application runs.
func (a *App) attach(app *application.App, window application.WebviewWindowOptions) {
	a.app.Store(app)
	a.page.Store(&pageEvents{emitter: app.Event})
	a.windowOptions = window
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) { a.start() })
}

// start opens the library and then the main window, so the window opens with
// the geometry that library's session saved. A library that fails to open
// leaves the app in its no-library state.
func (a *App) start() {
	if err := a.orch.Start(); err != nil {
		logger.Error("startup: the library did not open", "err", err)
	}
	a.markStarted()
	a.openWindow()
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

// libraryOpened follows the library the orchestrator made current: the page is
// told the library changed, the main window takes the geometry its session
// saved, and File › Open Recent lists the recents as they now are.
func (a *App) libraryOpened(current *sieve.ServiceProvider) {
	a.invalidate(TopicLibrary)
	a.restoreWindow(current.State.LoadSession().Window)
	if a.hasStarted() {
		a.refreshRecent()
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
	if current := a.orch.Current(); current != nil {
		x, y := window.RelativePosition()
		w, h := window.Size()
		geometry := domain.Window{X: x, Y: y, Width: w, Height: h}
		if _, err := current.State.UpdateSession(func(session *domain.Session) { session.Window = geometry }); err != nil {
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
	// window. Only the silent case is forced; Quit's own path still closes the
	// library, writing what the editors hold, so nothing Go holds is lost on
	// that route.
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

// ClosingAck stands the windowClosing watchdog down.
func (a *App) ClosingAck() {
	a.exit.acked.Store(true)
}

func (a *App) Quit() {
	a.exit.run()
}

// settle closes the open library: its background work stops and every edit
// the editors hold is written.
func (a *App) settle() {
	a.orch.Close()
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
// Recent submenu, as the menu refreshRecent updates. About and Quit act in Go
// alone. Every other item acts on the open library and does nothing before
// one is open (whenOpen): a panel toggle and an editor font step change the
// session or the settings, and the rest tell the page the MenuCommand it acts
// on. The menu is the single owner of the app-level accelerators
// (docs/editor-interaction-contract.md → App-Level Chords).
func (a *App) buildMenu() *application.Menu {
	cmd := a.command
	a.chords = map[*application.MenuItem]string{}

	isMac := goruntime.GOOS == "darwin"

	appMenu := application.NewMenu()

	if isMac {
		// macOS: the AppMenu role provides "Sieve > About, Services, Hide, Quit".
		appMenu.AddRole(application.AppMenu)
	}

	file := appMenu.AddSubmenu("File")
	a.bindChord(file.Add("New Note"), "Mod+N").OnClick(cmd(MenuNewNote))
	a.bindChord(file.Add("New Chat"), "Mod+Shift+N").OnClick(cmd(MenuNewChat))
	a.bindChord(file.Add("Save"), "Mod+S").OnClick(cmd(MenuSave))
	a.bindChord(file.Add("Close Tab"), "Mod+W").OnClick(cmd(MenuCloseTab))
	exportMenu := file.AddSubmenu("Export")
	exportMenu.Add("Clipboard (Markdown)").OnClick(cmd(MenuExportMarkdown))
	exportMenu.Add("Clipboard (Confluence Data Center storage)").OnClick(cmd(MenuExportConfluence))
	exportMenu.Add("Clipboard (Confluence Cloud storage, experimental)").OnClick(cmd(MenuExportConfluenceCloud))
	file.AddSeparator()
	a.bindChord(file.Add("Open Library…"), "Mod+Shift+O").OnClick(cmd(MenuOpenLibrary))
	a.recentMenu = file.AddSubmenu("Open Recent")
	a.fillRecent()
	file.Add("Create New Library…").OnClick(cmd(MenuCreateLibrary))
	file.AddSeparator()
	settingsLabel := "Settings"
	if isMac {
		settingsLabel = "Preferences"
	}
	a.bindChord(file.Add(settingsLabel), "Mod+,").OnClick(cmd(MenuSettings))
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
	a.bindChord(find.Add("Find and Replace…"), "Mod+F").OnClick(cmd(MenuFind))
	if isMac {
		a.bindChord(find.Add("Find Next"), "Mod+G").OnClick(cmd(MenuFindNext))
		a.bindChord(find.Add("Find Previous"), "Mod+Shift+G").OnClick(cmd(MenuFindPrevious))
	} else {
		a.bindChord(find.Add("Find Next"), "F3").OnClick(cmd(MenuFindNext))
		a.bindChord(find.Add("Find Previous"), "Shift+F3").OnClick(cmd(MenuFindPrevious))
	}
	find.AddSeparator()
	a.bindChord(find.Add("Find in Notes…"), "Mod+Shift+F").OnClick(cmd(MenuFindInNotes))

	view := appMenu.AddSubmenu("View")
	// View rows are the appearance tier: Mod+Alt, per the keyboard shortcut
	// taxonomy in docs/editor-interaction-contract.md, pinned by
	// TestBuildMenu_ChordTaxonomy. Toggle Line Numbers stays chord-less because
	// the letter its name asks for, Ctrl+Alt+L, is the GNOME screen lock.
	a.bindChord(view.Add("Toggle Sidebar"), "Mod+Alt+S").OnClick(a.togglePanel(domain.PanelSidebar))
	a.bindChord(view.Add("Toggle Meta Panel"), "Mod+Alt+I").OnClick(a.togglePanel(domain.PanelMeta))
	view.Add("Toggle Ask Panel").OnClick(a.togglePanel(domain.PanelAskPanel))
	view.Add("Toggle Prompts").OnClick(a.togglePanel(domain.PanelPrompts))
	view.Add("Toggle Line Numbers").OnClick(a.togglePanel(domain.PanelLineNumbers))
	a.bindChord(view.Add("Toggle Editor Mode"), "Mod+Alt+M").OnClick(cmd(MenuToggleEditorMode))
	view.AddSeparator()
	a.bindChord(view.Add("Toggle AI Blocks"), "Mod+Alt+J").OnClick(cmd(MenuToggleAIBlocks))
	a.bindChord(view.Add("Toggle Presentation Mode"), "Mod+Alt+P").OnClick(cmd(MenuPresentation))
	a.bindChord(view.Add("Quick Switcher"), "Mod+P").OnClick(cmd(MenuQuickSwitcher))
	view.AddSeparator()
	// The letter is b, for bar: Ctrl+Alt+T is the Linux terminal grab.
	a.bindChord(view.Add("Show Toolbar"), "Mod+Alt+B").OnClick(a.togglePanel(domain.PanelToolbar))
	view.AddSeparator()
	// Editor-scale stepping (LookAndFeel.EditorScaleSteps) is a settings change,
	// not a transient zoom, so the size survives a restart. A MenuItem carries
	// exactly one accelerator, so "Mod+=" is the sole chord for increase: the
	// key browsers zoom in with, which needs no Shift on a US layout.
	a.bindChord(view.Add("Increase Editor Font"), "Mod+=").OnClick(a.stepEditorScale("up"))
	a.bindChord(view.Add("Decrease Editor Font"), "Mod+-").OnClick(a.stepEditorScale("down"))
	a.bindChord(view.Add("Reset Editor Font"), "Mod+0").OnClick(a.stepEditorScale("reset"))

	// Tools rows are the generate tier: Mod+Shift, for anything that changes what
	// the document says (AI and insertion alike).
	tools := appMenu.AddSubmenu("Tools")
	a.bindChord(tools.Add("Smart Metadata"), "Mod+Shift+M").OnClick(cmd(MenuSmartMetadata))
	tools.AddSeparator()
	a.bindChord(tools.Add("Smart File"), "Mod+Shift+E").OnClick(cmd(MenuSmartFile))
	a.bindChord(tools.Add("Keep & Smart File"), "Mod+Shift+Return").OnClick(cmd(MenuKeepAndSmartFile))
	tools.AddSeparator()
	a.bindChord(tools.Add("Insert WebClip"), "Mod+Shift+W").OnClick(cmd(MenuInsertWebClip))
	a.bindChord(tools.Add("Insert URL Card"), "Mod+Shift+L").OnClick(cmd(MenuInsertURLCard))
	a.bindChord(tools.Add("Insert Diagram"), "Mod+Shift+D").OnClick(cmd(MenuInsertDiagram))

	help := appMenu.AddSubmenu("Help")
	a.bindChord(help.Add("Shortcuts"), "Mod+/").OnClick(cmd(MenuShortcuts))
	// The native About box is plain text and cannot hold the license list, so
	// the licenses open in the page.
	help.Add("Open Source Licenses").OnClick(cmd(MenuLicenses))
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
// asking the page to open it.
func (a *App) fillRecent() {
	for _, entry := range a.library.Recent() {
		a.recentMenu.Add(entry.Name).OnClick(a.tell(MenuCommand{Verb: MenuOpenRecent, Path: entry.Ref}))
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

// whenOpen is the click handler of a menu item that acts on the library open
// now: act, given its provider. Before a library is open it does nothing.
func (a *App) whenOpen(act func(current *sieve.ServiceProvider)) func(*application.Context) {
	return func(*application.Context) {
		if current := a.orch.Current(); current != nil {
			act(current)
		}
	}
}

// command is the click handler of a menu item that tells the page verb.
func (a *App) command(verb MenuVerb) func(*application.Context) {
	return a.tell(MenuCommand{Verb: verb})
}

// tell is the click handler of a menu item that tells the page c.
func (a *App) tell(c MenuCommand) func(*application.Context) {
	return a.whenOpen(func(*sieve.ServiceProvider) {
		a.app.Load().Event.Emit(menuCommandEvent, c)
	})
}

// togglePanel is the click handler of a menu item that shows or hides p in the
// session.
func (a *App) togglePanel(p domain.Panel) func(*application.Context) {
	return a.whenOpen(func(current *sieve.ServiceProvider) {
		if err := current.State.TogglePanel(p); err != nil {
			logger.Error("menu: could not toggle a panel", "panel", p, "err", err)
		}
	})
}

// stepEditorScale is the click handler of a menu item that steps the editor
// font one step in dir (domain.LookAndFeel.StepEditorScale).
func (a *App) stepEditorScale(dir string) func(*application.Context) {
	return a.whenOpen(func(current *sieve.ServiceProvider) {
		if _, err := current.UpdateSettings(func(settings *domain.Settings) {
			settings.LookAndFeel = settings.LookAndFeel.StepEditorScale(dir)
		}); err != nil {
			logger.Error("menu: could not step the editor font", "dir", dir, "err", err)
		}
	})
}

// bindChord gives item the accelerator chord, written in the notation of the
// keyboard shortcut taxonomy (docs/editor-interaction-contract.md): the
// modifiers Mod (the platform command key), Shift and Alt, then the key, as in
// "Mod+Shift+N" or "Shift+F3". buildMenu declares every accelerator through it.
func (a *App) bindChord(item *application.MenuItem, chord string) *application.MenuItem {
	a.chords[item] = chord
	return item.SetAccelerator(strings.Replace(chord, "Mod+", "CmdOrCtrl+", 1))
}

// ── Desktop ───────────────────────────────────────────────────────────────────

var _ bound.PageDesktop = (*App)(nil)

// errNotAttached is the error of a desktop verb asked for before the App is
// attached to the Wails application.
var errNotAttached = errors.New("app is not attached to the application")

func (a *App) OpenURL(url string) error {
	app := a.app.Load()
	if app == nil {
		return errNotAttached
	}
	return app.Browser.OpenURL(url)
}

func (a *App) CopyText(text string) error {
	app := a.app.Load()
	if app == nil {
		return errNotAttached
	}
	if !app.Clipboard.SetText(text) {
		return errors.New("the system clipboard refused the text")
	}
	return nil
}

func (a *App) ChooseDirectory(title string) (string, error) {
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

func (a *App) PickFile() (*block.ContentEntry, error) {
	app := a.app.Load()
	if app == nil {
		return nil, errNotAttached
	}
	current := a.orch.Current()
	if current == nil {
		return nil, errors.New("pick file: no store is open")
	}
	path, err := app.Dialog.OpenFileWithOptions(&application.OpenFileDialogOptions{
		Title:          "Attach a file",
		CanChooseFiles: true,
		Window:         a.window.Load(),
	}).PromptForSingleSelection()
	if err != nil || path == "" {
		return nil, err
	}
	entry, err := editor.LocalFile(path).Entry(current.State.LoadSettings().AttachmentCeilingBytes())
	if err != nil {
		return nil, err
	}
	return &entry, nil
}

// ── File manager ──────────────────────────────────────────────────────────────

func (a *App) ShowInFiles(id string) error {
	if strings.HasPrefix(id, "prompt:") {
		return a.showInFiles(a.promptsDir())
	}
	if current := a.orch.Current(); current != nil {
		if c, err := current.Containers.Load(id); err == nil {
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
	current := a.orch.Current()
	if current == nil {
		return nil, fmt.Errorf("open asset: no store is open")
	}
	asset, err := current.Assets.Asset(addr.Container, addr.Leaf)
	if err != nil {
		return nil, fmt.Errorf("open asset: %w", err)
	}
	return asset, nil
}

func (a *App) Open(address string) (domain.Opened, error) {
	address = strings.TrimSpace(address)
	if u, err := url.Parse(address); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		return domain.Opened{}, a.OpenURL(address)
	}
	addr, err := domain.ParseAddress(address)
	if err != nil {
		return domain.Opened{}, fmt.Errorf("open: %w", err)
	}
	current := a.orch.Current()
	if current == nil {
		return domain.Opened{}, errors.New("open: no store is open")
	}
	if !addr.IsContainer() {
		if asset, err := current.Assets.Asset(addr.Container, addr.Leaf); err == nil {
			return domain.Opened{}, a.openAsset(asset)
		}
	}
	target, err := current.Workspace.Resolve(address)
	if err != nil {
		return domain.Opened{}, fmt.Errorf("open: %w", err)
	}
	if _, err := current.Workspace.OpenTab(target.UUID); err != nil {
		return domain.Opened{}, fmt.Errorf("open: %w", err)
	}
	return domain.Opened{Tab: target.UUID, Leaf: target.BlockID}, nil
}

// openAsset opens asset's file with the desktop's own handler for it when its
// name is viewable, and otherwise reveals it in the file manager.
func (a *App) openAsset(asset store.AssetStorable) error {
	if !domain.AssetName(asset.Key()).Viewable() || goruntime.GOOS == "windows" {
		return a.showInFiles(asset.ExternalRef())
	}
	path := a.resolvePath(asset.ExternalRef())
	opener := "xdg-open"
	if goruntime.GOOS == "darwin" {
		opener = "open"
	}
	logger.Debug("openAsset", "path", path, "os", goruntime.GOOS)
	return exec.Command(opener, path).Start()
}

func (a *App) RevealAsset(address string) error {
	asset, err := a.assetAt(address)
	if err != nil {
		return err
	}
	return a.showInFiles(asset.ExternalRef())
}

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
	if root := a.root(); root != "" {
		return filepath.Join(root, path)
	}
	return path
}
