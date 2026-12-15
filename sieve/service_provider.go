package sieve

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sieve/clipboard"
	"sieve/logger"
	"sieve/nativedrop"
	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/bound"
	"sieve/sieve/command"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/ink"
	"sieve/sieve/ink/radio"
	"sieve/sieve/mcp"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/watcher"
	"sync"
	"time"
)

// ServiceProvider is the services of one open library, wired: it is built over the library
// (Wiring.NewServiceProvider), started once (Start) and closed once (Close), and never built
// again over another. Its Lifecycle services run between Start and Close.
type ServiceProvider struct {
	// Library is the open library the provider is built over.
	Library     services.Library
	Store       store.Store
	Documents   *services.DocumentService
	Notebooks   notebook.NotebookService
	Chats       *services.ChatService
	Containers  *services.Containers // which container a uuid names, whatever its kind
	Nodes       *editor.Router
	Search      domain.SearchService // what every consumer that finds things is handed: the Router, as the port
	Assets      *services.AssetService
	State       services.StateService
	Prompts     *ai.PromptService
	AI          *ai.AIService
	Editor      *editor.EditorService
	Inspection  *editor.InspectionEngine
	Spell       *editor.SpellInspector
	Find        *editor.FindInspector
	Jobs        *services.JobTracker
	Engine      *services.JobEngine
	Commands    *command.Registry
	LinkPreview *services.LinkPreviewService
	Plantuml    *services.PlantumlService
	MCP         *mcp.Server
	// ChatNamer names the chats.
	ChatNamer *editor.ChatNamer
	// Watcher tells what changes on the library's disk.
	Watcher *watcher.NotesWatcher

	// processors are the block processors over the provider's services, RegisterProcessors registers.
	processors []block.BlockProcessor
	// lifecycles are the services Start starts, in order; started counts those started.
	lifecycles []domain.Lifecycle
	started    int
	closeOnce  sync.Once
}

// Wiring is what a ServiceProvider is built with from outside its library: the collaborators that
// outlive every library a run opens. Its fields are set before the first provider is built.
type Wiring struct {
	// Jobs is the run's job tracker.
	Jobs *services.JobTracker
	// Events hears every write to a stored container, from the service that writes it; nil hears
	// nothing.
	Events services.ContainerEvents
	// State hears every write of the session and the settings, from the StateService that writes
	// it; nil hears nothing.
	State services.StateEvents
	// Ink hears every change Settings → Ink shows that no notebook's write says; nil hears nothing.
	Ink notebook.Invalidator
	// Drawer draws a note's page as a PNG; nil is nothing that can draw.
	Drawer notebook.PageDrawer
	// Disk hears what changed on the library's disk that is no container's write; nil hears
	// nothing.
	Disk DiskListener
	// Themes is the built-in themes.
	Themes fs.FS
	// MCPOrigin is the origin the AI CLI reaches Sieve's MCP on, its loopback listener; "" when
	// there is none.
	MCPOrigin string
}

// DiskListener hears what changed on an open library's disk, as its store reads the change.
type DiskListener interface {
	LibraryChanged(changes []store.Change)
}

// ProviderFactory builds the provider of an open library. Wiring is the one implementation.
type ProviderFactory interface {
	// NewServiceProvider builds the services of lib, which must be open, wired and not started.
	// lib stays open whether or not it succeeds.
	NewServiceProvider(lib services.Library) (*ServiceProvider, error)
}

// Container is the container uuid names in the library open now
// (services.Containers.Load); domain.ErrNotContainer while no library is open.
func (s *ServiceProvider) Container(uuid string) (domain.Container, error) {
	containers := s.Containers
	if containers == nil {
		return nil, fmt.Errorf("%w: %s: no library is open", domain.ErrNotContainer, uuid)
	}
	return containers.Load(uuid)
}

// OwesSave reports whether the session holding container uuid open has content
// no save has written (editor.EditorService.OwesSave); false while no library
// is open.
func (s *ServiceProvider) OwesSave(uuid string) bool {
	return s.Editor != nil && s.Editor.OwesSave(uuid)
}

// Owing is the uuid of every open container a save is owed
// (editor.EditorService.Owing).
func (s *ServiceProvider) Owing() []string {
	if s.Editor == nil {
		return nil
	}
	return s.Editor.Owing()
}

// InkRadio is the radio Ink dials: the TCP companion at settings.TCP when one is set, otherwise
// this platform's Bluetooth.
func (s *ServiceProvider) InkRadio(settings domain.InkSettings) radio.Radio {
	if settings.TCP != "" {
		return radio.NewTCP(settings.TCP, "tcp:"+settings.TCP)
	}
	return radio.NewBluetooth()
}

// RegisterNodeSources registers with the Router, in offer order, every source it federates: the
// documents, the chats, the notebooks and the Live view. Registering a source is the one line that
// makes a container kind addressable and found. The documents come first so that a document's
// address is read from the store once.
func (s *ServiceProvider) RegisterNodeSources() {
	s.Nodes.Register(editor.NewNotesSource(s.Documents))
	s.Nodes.Register(editor.NewChatSource(s.Chats))
	s.Nodes.Register(s.Notebooks.Source())
	s.Nodes.Register(s.Notebooks.LiveView())
}

// RegisterInspectors admits every text-service producer to the inspection
// engine, under the channel that controls it: spelling has one answer for the
// whole app and is switched from the workspace wire, find belongs to the dialog
// that is asking and is switched from that document's own channel.
//
// It is the ONE registration site, so a harness that stands the engine up
// without NewServiceProvider still gets exactly the producers the app has — and the wire's
// published feature vocabulary is checkable against the producers that exist,
// since a word nothing here registers is a switch that refuses every frame.
//
// Requires Inspection and Editor; the dictionary comes in because parsing one
// is expensive enough that a caller decides when it happens.
func (s *ServiceProvider) RegisterInspectors(spell *services.SpellService) {
	s.Spell = editor.NewSpellInspector(spell, s.Inspection)
	s.Inspection.Register(s.Spell, editor.ScopeWorkspace)
	s.Find = editor.NewFindInspector(s.Editor)
	s.Inspection.Register(s.Find, editor.ScopeDocument)
}

// BlockServices returns the scoped dependency bag for block processors.
// Add a field here when a new service should be available inside RunJob / OnChange.
func (s *ServiceProvider) BlockServices() block.BlockServices {
	return block.BlockServices{
		AI:          s.AI,
		Documents:   s.Documents,
		Assets:      s.Assets,
		LinkPreview: s.LinkPreview,
		State:       s.State,
		Plantuml:    s.Plantuml,
		// The Router, as the one-method interface block/ declares for itself, so a
		// processor dereferences an address through the same registry the @
		// picker and MCP get_by_uri read through.
		Nodes: s.Nodes,
	}
}

// CommandSet returns every slash command the app registers, in registration
// order. It is the ONE list: NewServiceProvider registers what this returns, and the protocol
// generator enumerates the same call to publish the verbs — so a command added
// here reaches the app and the generated artifacts together, or neither. A
// command registered anywhere else exists on the wire and in no document.
//
// It is safe to call on a zero ServiceProvider, which is how the generator reads
// the verbs without standing an app up: every constructor below only stores its
// dependencies, so the commands answer Name(), Description() and Family()
// honestly and would fail their own preconditions in Build — which the generator
// never calls.
func (s *ServiceProvider) CommandSet() []command.Command {
	var nodes domain.NodeResolver
	var namer domain.ContainerNamer
	if s != nil {
		nodes = s.Nodes
		if s.Editor != nil {
			namer = s.Editor
		}
	}
	return []command.Command{
		ai.NewBtwCommand(s.AI, nodes),
		command.NewNowCommand(),
		command.NewStatsCommand(nodes),
		command.NewUUIDCommand(),
		// The sweeper lives in editor/ because only that package sees both the block
		// codec and the document service; command/ cannot import block/ at all.
		command.NewMigrateIDsCommand(
			editor.NewIdentitySweeper(s.Documents, block.NewDocumentCodec(block.GlobalRegistry()))),
		command.NewHashCommand(nodes),
		command.NewBase64Command(nodes),
		command.NewEnvCommand(),
		command.NewJWTCommand(),
		ai.NewSummaryCommand(s.AI, nodes),
		ai.NewTodoCommand(s.AI, nodes),
		// The filing family. The EditorService goes in as command.DocumentFiler for
		// the reason the sweeper goes in as IdentitySweeper: command/ cannot import
		// editor/, so the port is declared where it is driven and satisfied here.
		command.NewFileCommand(s.Editor, s.Documents),
		command.NewMetadataCommand(namer, nodes),
		command.NewKeepAndFileCommand(s.Editor, s.Documents),
	}
}

// Compile-time proof the concrete services satisfy the ports their consumers
// declare. Lives at the composition root — the only place that knows both the
// ports and the concretes.
var (
	_ block.DocumentsPort              = (*services.DocumentService)(nil)
	_ block.AssetsPort                 = (*services.AssetService)(nil)
	_ block.StatePort                  = services.StateService(nil)
	_ block.LinkPreviewPort            = (*services.LinkPreviewService)(nil)
	_ block.PlantumlPort               = (*services.PlantumlService)(nil)
	_ services.DocumentFormat          = (*block.DocumentCodec)(nil)
	_ services.ChatFormat              = (*block.ChatCodec)(nil)
	_ notebook.ContainerChangeListener = (*editor.EditorService)(nil)
	_ bound.EditorPort                 = (*editor.EditorService)(nil)
	_ editor.NodeSource                = (*notebook.LiveView)(nil)
	_ editor.NodeSource                = (*notebook.Notebooks)(nil)
	_ domain.NodeResolver              = (*editor.Router)(nil)
	_ domain.SearchService             = (*editor.Router)(nil)
	_ domain.ContainerNamer            = (*editor.ChatNamer)(nil)
	_ domain.ContainerNamer            = (*notebook.NoteNamer)(nil)
	_ domain.ContainerNamer            = (*editor.EditorService)(nil)
	_ command.DocumentFiler            = (*editor.EditorService)(nil)
	_ ai.MCPEndpoint                   = (*mcp.Server)(nil)
	_ mcp.AnswerVocabulary             = block.Registry{}
	_ mcp.AnswerWriter                 = (*editor.EditorService)(nil)
	_ mcp.AnswerWriter                 = (*command.Registry)(nil)
	_ notebook.NoteDescriber           = (*ai.AIService)(nil)
	_ editor.ChatDescriber             = (*ai.AIService)(nil)
	_ notebook.PageTranscriber         = (*ai.AIService)(nil)
	_ notebook.DiagramDrawer           = (*services.PlantumlService)(nil)
	_ domain.Lifecycle                 = (*services.JobEngine)(nil)
	_ domain.Lifecycle                 = (*editor.EditorService)(nil)
	_ domain.Lifecycle                 = (*editor.ChatNamer)(nil)
	_ domain.Lifecycle                 = (*watcher.NotesWatcher)(nil)
	_ ProviderFactory                  = (*Wiring)(nil)
)

func (w *Wiring) NewServiceProvider(lib services.Library) (*ServiceProvider, error) {
	st := lib.Store()
	if st == nil {
		return nil, fmt.Errorf("sieve: the library %s is not open", lib.Ref)
	}
	storePath := lib.Ref
	s := &ServiceProvider{Library: lib, Store: st, Jobs: w.Jobs}
	var err error

	s.Documents, err = services.NewDocumentService(st, block.NewDocumentCodec(block.GlobalRegistry()))
	if err != nil {
		return nil, fmt.Errorf("sieve: documents: %w", err)
	}
	s.State, err = services.NewStateService(st, storePath, w.Themes, w.State)
	if err != nil {
		return nil, fmt.Errorf("sieve: state: %w", err)
	}
	settings := s.State.LoadSettings()
	logger.SetDebug(settings.Debug)
	s.Chats, err = services.NewChatService(st, block.NewChatCodec(block.GlobalRegistry()))
	if err != nil {
		return nil, fmt.Errorf("sieve: chats: %w", err)
	}
	// The Router: address → NodeDescriptor, and the one search. MCP get_by_uri
	// reaches through this same Router. Its sources are registered once the
	// notebook service exists (RegisterNodeSources).
	s.Nodes = editor.NewRouter()
	s.Search = s.Nodes
	s.Assets = services.NewAssetService(st, storePath)
	s.Prompts, err = ai.NewPromptService(st)
	if err != nil {
		return nil, fmt.Errorf("sieve: prompts: %w", err)
	}
	s.AI = ai.NewAIService(s.State, s.Prompts, s.Documents, s.Nodes, storePath)
	s.LinkPreview = services.NewLinkPreviewService()
	// Internal Sieve MCP: the knowledge-base surface mounted at /mcp,
	// injected into contained CLI calls at the loopback listener's origin; the
	// AI service pulls the URL + a per-call bearer token from it at
	// profile-render time.
	//
	// The Router goes in as mcp.NodeResolver and mcp.SearchService — the
	// interfaces the MCP package declares for itself — so get_by_uri dereferences
	// addresses through the same registry the @ picker offers them from, and
	// search finds through the same search.
	s.MCP = mcp.NewServer(s.Documents, s.Assets, s.Nodes, s.Search, s.LinkPreview)
	if w.MCPOrigin != "" {
		s.MCP.SetBaseURL(w.MCPOrigin)
	}
	s.AI.SetMCPEndpoint(s.MCP)
	s.Commands = command.NewRegistry()
	s.Plantuml = services.NewPlantumlService(s.State)
	s.MCP.SweepScratch(settings.LongestCLITimeout())
	s.Engine = services.NewJobEngine(s.workerPools(settings), defaultWorkers, s.Jobs)
	s.Notebooks, err = notebook.NewNotebookService(st, notebook.Wiring{
		Format:      block.NewNotebookCodec(),
		Ink:         ink.NewInkService(s.InkRadio(settings.Ink), w.Ink),
		Settings:    s.State,
		Jobs:        s.Jobs,
		Staging:     notebook.NewNoteStaging(filepath.Join(os.TempDir(), "sieve-ink")),
		Invalidator: w.Ink,
		Drawer:      w.Drawer,
		Describer:   s.AI,
		Engine:      s.Engine,
		Transcriber: s.AI,
		Diagrams:    s.Plantuml,
		Documents:   block.NewDocumentCodec(block.GlobalRegistry()),
		Assets:      s.Assets,
	})
	if err != nil {
		return nil, fmt.Errorf("sieve: notebooks: %w", err)
	}
	if migrated := s.Notebooks.MigrateStored(); migrated > 0 {
		logger.Info("notebooks: migrated to the shape they are read in", "notebooks", migrated)
	}
	s.Containers = services.NewContainers(st, map[string]services.ContainerService{
		store.TypeDocument: s.Documents, store.TypeChat: s.Chats, store.TypeNotebook: s.Notebooks,
	})
	s.Documents.SetEvents(w.Events)
	s.Chats.SetEvents(w.Events)
	s.Notebooks.SetEvents(w.Events)
	s.Containers.SetEvents(w.Events)
	s.RegisterNodeSources()
	// A Live view's uuid is minted per run, so a tab of one saved by an earlier run names nothing.
	if _, err := s.State.CloseTabs(func(t domain.Tab) bool { return t.ContainerKind() == notebook.KindLive }); err != nil {
		logger.Error("sieve: could not close an earlier run's Live tabs", "err", err)
	}
	s.ApplyRetention(settings.MaxHistoryVersions)
	autosave := time.Duration(settings.AutosaveDebounce) * time.Second
	s.Editor = editor.NewEditorService(s.Documents, s.State, block.NewDocumentCodec(block.GlobalRegistry()), autosave)
	s.Editor.SetServices(s.BlockServices())
	s.Editor.SetChats(s.Chats)
	s.Editor.SetNotebooks(s.Notebooks)
	s.Editor.SetContainers(s.Containers)
	s.Editor.SetNodes(s.Nodes)
	s.Notebooks.SetChangeListener(s.Editor)
	s.Notebooks.SetPageJobs(s.Editor)
	// The OS clipboard, read outside the webview. On a cgo-off build this is the
	// package's no-op half, so a native-clipboard paste answers "nothing" rather
	// than failing.
	s.Editor.SetNativeClipboard(clipboard.New())
	s.Editor.SetPendingDrops(nativedrop.Default)
	s.Editor.SetContainerEvents(w.Events)
	s.Editor.SetJobs(s.Jobs)
	// Inspection reads the open documents the Editor owns, so it is built with it
	// and after it. The dictionary parse happens here, once.
	s.Inspection = editor.NewInspectionEngine(s.Editor)
	s.RegisterInspectors(services.NewSpellService(s.State))
	// The persisted setting is applied through the SAME path a control frame
	// takes, so a run that starts checking and a run that is switched on midway
	// arrive at their state one way.
	if err := s.Inspection.SetWorkspaceFeature(s.Spell.Feature(), settings.SpellcheckEnabled(), nil); err != nil {
		logger.Error("sieve: could not apply the spellcheck setting", "err", err)
	}
	// The Editor observes the engine back so a live op enqueues a recheck the
	// same way the open-time seed does — one drain path for both — and a focus
	// change re-checks what the reader is now looking at.
	s.Editor.SetInspectionEngine(s.Inspection)
	s.Editor.SetFocusListener(s.Inspection)
	s.Editor.SetEngine(s.Engine)
	s.Editor.SetAI(s.AI)
	s.Editor.SetTier(s.AI.Tier)
	s.Commands.SetEngine(s.Engine)
	// The chat namer hears a chat's jobs end from the Editor. The Editor names every container on
	// demand: a document itself, a chat and a notebook through their namers.
	s.ChatNamer = editor.NewChatNamer(s.Chats, s.AI, s.Engine, s.Jobs, s.State)
	s.Editor.SetChatAnsweredListener(s.ChatNamer)
	s.Editor.SetNamer(domain.ChatKind, s.ChatNamer)
	s.Editor.SetNamer(domain.NotebookKind, s.Notebooks.Namer())
	for _, cmd := range s.CommandSet() {
		s.Commands.Register(cmd)
	}
	svc := s.BlockServices()
	s.processors = []block.BlockProcessor{
		processors.NewDiagramProcessor(svc),
		processors.NewSmartImageProcessor(svc),
		processors.NewSmartCardProcessor(svc),
		processors.NewReferenceProcessor(svc),
		processors.NewWebClipBlockProcessor(svc),
		processors.NewLogProcessor(svc),
		processors.NewCodeBlockProcessor(svc),
		s.Notebooks.PageKind(),
		processors.NewAIBlockProcessor(svc),
	}
	s.MCP.OpenAnswers(block.GlobalRegistry(), map[domain.AnswerHolder]mcp.AnswerWriter{
		domain.HeldInContainer: s.Editor,
		domain.HeldByCommand:   s.Commands,
	})
	// What changed on disk, read by the store, is told as each container's
	// service tells its own writes, and the rest to the Disk listener.
	s.Watcher = watcher.New(filepath.Join(storePath, "store"), func(paths []string) {
		changes := st.Changes(paths)
		logger.Debug("notes changed on disk", "paths", len(paths), "changes", len(changes))
		s.Containers.Changed(changes)
		if w.Disk != nil {
			w.Disk.LibraryChanged(changes)
		}
	})
	s.lifecycles = []domain.Lifecycle{s.Engine, s.Editor, s.Notebooks, s.ChatNamer, s.Watcher}
	return s, nil
}

// Start registers the provider's block processors (RegisterProcessors), starts its Lifecycle
// services in order, then submits the notebooks' reconciles (ReconcileNotebooks). When one fails to
// start, those started before it are stopped again, in reverse, and its error is returned; Close
// still closes the library.
func (s *ServiceProvider) Start() error {
	s.RegisterProcessors()
	for _, l := range s.lifecycles {
		if err := l.Start(); err != nil {
			s.stopStarted()
			return fmt.Errorf("sieve: start %T: %w", l, err)
		}
		s.started++
	}
	s.ReconcileNotebooks()
	return nil
}

// Close stops the provider's started Lifecycle services in reverse order, then closes its
// library's store, so every call that reaches a service of the provider afterwards and would read
// or write the library fails with filestore.ErrClosed. Only the first call does anything.
func (s *ServiceProvider) Close() {
	s.closeOnce.Do(func() {
		s.stopStarted()
		s.Library.Close()
		logger.Info("library closed", "root", s.Library.Ref)
	})
}

// RegisterProcessors registers the processor of each block kind with the services of the provider's
// library. The block registry is the run's one registry, so the processors registered last are
// the ones every block is processed by.
func (s *ServiceProvider) RegisterProcessors() {
	for _, p := range s.processors {
		block.RegisterProcessor(p)
	}
}

// stopStarted stops every started Lifecycle service, the last started first.
func (s *ServiceProvider) stopStarted() {
	for ; s.started > 0; s.started-- {
		s.lifecycles[s.started-1].Stop()
	}
}

// defaultWorkers is the size of the pool of a job category workerPools does not size.
const defaultWorkers = 4

// workerPools is how many workers the pool of each job category has; a category settings'
// WorkerPools names takes the size it gives. The notebooks' reconciles have one, which keeps them
// from running beside each other.
func (s *ServiceProvider) workerPools(settings domain.Settings) map[string]int {
	sizes := map[string]int{
		block.CategoryAI:              3,
		command.Category:              2,
		notebook.ReconcileJobCategory: 1,
	}
	for k, v := range settings.WorkerPools {
		sizes[k] = v
	}
	return sizes
}

// ReconcileNotebooks submits the jobs that bring every notebook of the library open now up to what
// is stored: its page logs' (notebook.PageLogs.ReconcileJob), then its transcripts'
// (notebook.PageTranscripts.ReconcileJob), one after the other.
func (s *ServiceProvider) ReconcileNotebooks() {
	if s.Engine == nil {
		return
	}
	if s.Notebooks == nil {
		return
	}
	s.Engine.Submit(s.Notebooks.ReconcileJob())
	if transcripts := s.Notebooks.Transcripts(); transcripts != nil {
		s.Engine.Submit(transcripts.ReconcileJob())
	}
}

// UpdateSettings changes the settings as StateService.UpdateSettings does, with
// its contract for edit, and puts what is stored afterwards in force: the
// history-retention limit is applied (ApplyRetention) and the jobs of every
// container open now are brought up to date (EditorService.UpdateOpenJobs), so
// a block whose result depended on a setting that changed, such as the theme,
// is run again. A refused change puts nothing in force.
func (s *ServiceProvider) UpdateSettings(edit func(*domain.Settings)) (domain.Settings, error) {
	settings, err := s.State.UpdateSettings(edit)
	if err != nil {
		return settings, err
	}
	s.ApplyRetention(settings.MaxHistoryVersions)
	if s.Editor != nil {
		s.Editor.UpdateOpenJobs()
	}
	return settings, nil
}

// FillEmptySession gives a session left with no tabs a fresh buffer as its one,
// active tab, and answers the session as stored. The buffer is made before the
// session is changed, so a session that gained a tab meanwhile is left as it is
// and the buffer is not opened.
func (s *ServiceProvider) FillEmptySession() (domain.Session, error) {
	note, err := s.Documents.New(domain.KindBuffer)
	if err != nil {
		return domain.Session{}, err
	}
	tab := domain.Tab{
		ID:          note.UUID(),
		Kind:        string(note.Kind()),
		Mode:        "wysiwyg",
		DisplayName: note.Meta().DisplayName(),
		Status:      "unfiled",
	}
	now := time.Now()
	return s.State.UpdateSession(func(session *domain.Session) {
		if len(session.Tabs) > 0 {
			return
		}
		session.Tabs = []domain.Tab{tab}
		session.Activate(0, now)
	})
}

// ApplyRetention pushes the history-retention limit into the concrete store so
// snapshot pruning honours the user's max_history_versions setting. n <= 0 is
// ignored (keeps the current limit). The type assertion lives here — the
// composition root is the one place that legitimately knows both the
// store.Store interface and its concrete FileStore capability; retention is not
// part of the persistence boundary contract, so it is not on store.Store.
func (s *ServiceProvider) ApplyRetention(n int) {
	if n <= 0 || s.Store == nil {
		return
	}
	if setter, ok := s.Store.(interface{ SetMaxVersions(int) }); ok {
		setter.SetMaxVersions(n)
	}
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else {
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}
