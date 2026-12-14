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
	"sieve/sieve/services"
	"sieve/store"
	"time"
)

type ServiceProvider struct {
	Store       store.Store
	Library     services.LibraryService
	Documents   *services.DocumentService
	Notebooks   *services.NotebookService
	Chats       *services.ChatService
	Containers  *services.Containers // which container a uuid names, whatever its kind
	Nodes       *editor.Router
	Search      domain.SearchService // what every consumer that finds things is handed: the Router, as the port
	Assets      *services.AssetService
	State       *services.StateService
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
	Ink         *ink.InkService
	// ContainerEvents hears every write to a stored container, from the service
	// that writes it. It is set by the composition root before Init, because the
	// push side lives above this package; Init registers it on every container's
	// service.
	ContainerEvents services.ContainerEvents
	// InkInvalidator hears every change Settings → Ink shows that no notebook's write says. Set by
	// the composition root before Init, for the reason ContainerEvents is.
	InkInvalidator ink.Invalidator
	// InkDrawer draws a note's page as a PNG. Set by the composition root before Init, for the
	// reason ContainerEvents is; nil is nothing that can draw.
	InkDrawer ink.PageDrawer
	// InkLogs keeps the log of each synced note's page.
	InkLogs *ink.PageLogs
	// InkImages keeps the images of synced notes' pages.
	InkImages *ink.PageImages
	// InkTranscripts keeps the transcripts of synced notes' pages.
	InkTranscripts *ink.PageTranscripts
	// InkNamer names the synced notes.
	InkNamer *ink.NoteNamer
	// ChatNamer names the chats.
	ChatNamer *editor.ChatNamer
	// bound is every service the page calls (Bound).
	bound *bound.Services
}

// Bound is every service the page calls, built on its first call and the same
// value after it: Wails binds it once, before any library is open, and Init
// points each of its ports at the services of the library it opens. A port is
// nil until then.
func (s *ServiceProvider) Bound() *bound.Services {
	if s.bound == nil {
		s.bound = &bound.Services{Chats: &bound.Chats{}, ChatNaming: &bound.ChatNaming{}}
	}
	return s.bound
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
	s.Nodes.Register(ink.NewNotebooks(s.Ink))
	s.Nodes.Register(s.Ink.LiveView())
}

// RegisterInspectors admits every text-service producer to the inspection
// engine, under the channel that controls it: spelling has one answer for the
// whole app and is switched from the workspace wire, find belongs to the dialog
// that is asking and is switched from that document's own channel.
//
// It is the ONE registration site, so a harness that stands the engine up
// without Init still gets exactly the producers the app has — and the wire's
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

// ContainerNamers returns the namer registered for each container node kind.
func (s *ServiceProvider) ContainerNamers() map[domain.ContainerKind]domain.ContainerNamer {
	if s == nil {
		return nil
	}
	namers := map[domain.ContainerKind]domain.ContainerNamer{}
	if s.Editor != nil {
		namers[domain.KindNote] = s.Editor
		namers[domain.KindBuffer] = s.Editor
	}
	if s.ChatNamer != nil {
		namers[domain.ChatKind] = s.ChatNamer
	}
	if s.InkNamer != nil {
		namers[ink.KindDigitalNote] = s.InkNamer
	}
	return namers
}

// CommandSet returns every slash command the app registers, in registration
// order. It is the ONE list: Init registers what this returns, and the protocol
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
	if s != nil {
		nodes = s.Nodes
	}
	namers := s.ContainerNamers()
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
		command.NewMetadataCommand(namers, nodes),
		command.NewKeepAndFileCommand(s.Editor, s.Documents),
	}
}

// Compile-time proof the concrete services satisfy the ports their consumers
// declare. Lives at the composition root — the only place that knows both the
// ports and the concretes.
var (
	_ block.DocumentsPort              = (*services.DocumentService)(nil)
	_ block.AssetsPort                 = (*services.AssetService)(nil)
	_ block.StatePort                  = (*services.StateService)(nil)
	_ block.LinkPreviewPort            = (*services.LinkPreviewService)(nil)
	_ block.PlantumlPort               = (*services.PlantumlService)(nil)
	_ services.DocumentFormat          = (*block.DocumentCodec)(nil)
	_ services.ChatFormat              = (*block.ChatCodec)(nil)
	_ services.NotebookFormat          = (*block.NotebookCodec)(nil)
	_ services.ContainerChangeListener = (*editor.EditorService)(nil)
	_ services.ChatHolder              = (*editor.EditorService)(nil)
	_ services.ChatNamingListener      = (*editor.ChatNamer)(nil)
	_ bound.ChatsPort                  = (*services.ChatService)(nil)
	_ bound.ChatNamingPort             = (*editor.ChatNamer)(nil)
	_ editor.NodeSource                = (*ink.LiveView)(nil)
	_ editor.NodeSource                = (*ink.Notebooks)(nil)
	_ domain.NodeResolver              = (*editor.Router)(nil)
	_ domain.SearchService             = (*editor.Router)(nil)
	_ domain.ContainerNamer            = (*editor.ChatNamer)(nil)
	_ domain.ContainerNamer            = (*ink.NoteNamer)(nil)
	_ domain.ContainerNamer            = (*editor.EditorService)(nil)
	_ command.DocumentFiler            = (*editor.EditorService)(nil)
	_ ai.MCPEndpoint                   = (*mcp.Server)(nil)
	_ mcp.AnswerVocabulary             = block.Registry{}
	_ mcp.AnswerWriter                 = (*editor.EditorService)(nil)
	_ mcp.AnswerWriter                 = (*command.Registry)(nil)
	_ ink.NoteDescriber                = (*ai.AIService)(nil)
	_ editor.ChatDescriber             = (*ai.AIService)(nil)
	_ ink.PageTranscriber              = (*ai.AIService)(nil)
	_ ink.DiagramDrawer                = (*services.PlantumlService)(nil)
)

func (s *ServiceProvider) Init(store store.Store, storePath string, themesFS fs.FS) {
	// The engine built over the store being left ends before its services are
	// replaced: a job it is running finishes against them, one not yet begun is
	// settled unrun, and its workers exit.
	if s.Engine != nil {
		s.Engine.Stop()
	}
	s.Store = store
	var err error

	s.Documents, err = services.NewDocumentService(store, block.NewDocumentCodec(block.GlobalRegistry()))
	if err != nil {
		logger.Error("buffers init failed", "err", err)
		return
	}
	s.Notebooks, err = services.NewNotebookService(store, block.NewNotebookCodec())
	if err != nil {
		logger.Error("notebooks init failed", "err", err)
		return
	}
	if migrated := s.Notebooks.MigrateStored(); migrated > 0 {
		logger.Info("notebooks: migrated to the shape they are read in", "notebooks", migrated)
	}
	s.Chats, err = services.NewChatService(store, block.NewChatCodec(block.GlobalRegistry()))
	if err != nil {
		logger.Error("chats init failed", "err", err)
		return
	}
	s.Containers = services.NewContainers(store, s.Documents, s.Chats, s.Notebooks)
	s.Documents.SetEvents(s.ContainerEvents)
	s.Chats.SetEvents(s.ContainerEvents)
	s.Notebooks.SetEvents(s.ContainerEvents)
	s.Containers.SetEvents(s.ContainerEvents)
	// The Router: address → NodeDescriptor, and the one search. MCP get_by_uri
	// reaches through this same Router. Its sources are registered once the ink
	// service exists (RegisterNodeSources).
	s.Nodes = editor.NewRouter()
	s.Search = s.Nodes
	s.Assets = services.NewAssetService(store, storePath)
	s.State, err = services.NewStateService(store, storePath, themesFS)
	if err != nil {
		logger.Error("state init failed", "err", err)
		return
	}
	s.Prompts, err = ai.NewPromptService(store)
	if err != nil {
		logger.Error("prompts init failed", "err", err)
		return
	}
	s.AI = ai.NewAIService(s.State, s.Prompts, s.Documents, s.Nodes, storePath)
	s.LinkPreview = services.NewLinkPreviewService()
	// Internal Sieve MCP: the knowledge-base surface mounted at /mcp,
	// injected into contained CLI calls. Its runtime URL (the localhost listener
	// port) is set from main once the listener binds; the AI service pulls the
	// URL + a per-call bearer token from it at profile-render time.
	//
	// The Router goes in as mcp.NodeResolver and mcp.SearchService — the
	// interfaces the MCP package declares for itself — so get_by_uri dereferences
	// addresses through the same registry the @ picker offers them from, and
	// search finds through the same search.
	s.MCP = mcp.NewServer(s.Documents, s.Assets, s.Nodes, s.Search, s.LinkPreview)
	s.AI.SetMCPEndpoint(s.MCP)
	s.Commands = command.NewRegistry()
	s.Plantuml = services.NewPlantumlService(s.State)
	settings := s.State.LoadSettings()
	s.MCP.SweepScratch(settings.LongestCLITimeout())
	s.InkLogs = ink.NewPageLogs(s.Notebooks)
	s.Ink = ink.NewInkService(s.State, s.Notebooks, ink.NewNoteStaging(filepath.Join(os.TempDir(), "sieve-ink")), s.InkLogs, s.Jobs, s.InkRadio(settings.Ink), s.InkInvalidator)
	s.RegisterNodeSources()
	s.InkImages = ink.NewPageImages(s.Ink, s.InkDrawer)
	// A Live view's uuid is minted per run, so a tab of one saved by an earlier run names nothing.
	if _, err := s.State.CloseTabs(func(t domain.Tab) bool { return t.ContainerKind() == ink.KindLive }); err != nil {
		logger.Error("sieve: could not close an earlier run's Live tabs", "err", err)
	}
	s.ApplyRetention(settings.MaxHistoryVersions)
	autosave := time.Duration(settings.AutosaveDebounce) * time.Second
	s.Editor = editor.NewEditorService(s.Documents, block.NewDocumentCodec(block.GlobalRegistry()), autosave)
	s.Editor.SetServices(s.BlockServices())
	s.Editor.SetChats(s.Chats)
	s.Editor.SetNotebooks(s.Notebooks)
	s.Editor.SetContainers(s.Containers)
	s.Editor.SetNodes(s.Nodes)
	s.Notebooks.SetChangeListener(s.Editor)
	s.Ink.SetChangeListener(s.Editor)
	// The OS clipboard, read outside the webview. On a cgo-off build this is the
	// package's no-op half, so a native-clipboard paste answers "nothing" rather
	// than failing.
	s.Editor.SetNativeClipboard(clipboard.New())
	s.Editor.SetPendingDrops(nativedrop.Default)
	s.Editor.SetContainerEvents(s.ContainerEvents)
	s.Editor.SetJobs(s.Jobs) // s.Jobs is the tracker main() builds and wires into the broadcast before startup — no hub exists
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
	// Communal JobEngine + Editor wiring. Built HERE (not in newAPIHandler) because
	// it needs settings (State) and the Editor, which only exist after Init.
	s.Engine = services.NewJobEngine(s.workerPools(settings), defaultWorkers, s.Jobs)
	s.Editor.SetEngine(s.Engine)
	s.Editor.SetAI(s.AI)
	s.Editor.SetTier(s.AI.Tier)
	s.Commands.SetEngine(s.Engine)
	s.InkNamer = ink.NewNoteNamer(s.Ink, s.InkImages, s.AI, s.Engine)
	// The chat namer hears a chat's jobs end from the Editor; the chat service tells each name it
	// keeps.
	s.ChatNamer = editor.NewChatNamer(s.Chats, s.AI, s.Engine, s.Jobs, s.State)
	s.Editor.SetChatAnsweredListener(s.ChatNamer)
	s.Chats.SetNamingListener(s.ChatNamer)
	s.Chats.SetHolder(s.Editor)
	s.Bound().Chats.ChatsPort = s.Chats
	s.Bound().ChatNaming.ChatNamingPort = s.ChatNamer
	s.InkTranscripts = ink.NewPageTranscripts(s.Ink, s.InkImages, s.AI, s.Plantuml, block.NewDocumentCodec(block.GlobalRegistry()), s.Editor,
		s.Assets)
	s.InkNamer.OnSettled(s.InkTranscripts)
	for _, cmd := range s.CommandSet() {
		s.Commands.Register(cmd)
	}
	svc := s.BlockServices()
	block.RegisterProcessor(processors.NewDiagramProcessor(svc))
	block.RegisterProcessor(processors.NewSmartImageProcessor(svc))
	block.RegisterProcessor(processors.NewSmartCardProcessor(svc))
	block.RegisterProcessor(processors.NewReferenceProcessor(svc))
	block.RegisterProcessor(processors.NewWebClipBlockProcessor(svc))
	block.RegisterProcessor(processors.NewLogProcessor(svc))
	block.RegisterProcessor(processors.NewCodeBlockProcessor(svc))
	block.RegisterProcessor(ink.NewInkPageKind().TranscribedBy(s.InkTranscripts))

	block.RegisterProcessor(processors.NewAIBlockProcessor(svc))
	s.MCP.OpenAnswers(block.GlobalRegistry(), map[domain.AnswerHolder]mcp.AnswerWriter{
		domain.HeldInContainer: s.Editor,
		domain.HeldByCommand:   s.Commands,
	})
}

// defaultWorkers is the size of the pool of a job category workerPools does not size.
const defaultWorkers = 4

// workerPools is how many workers the pool of each job category has; a category settings'
// WorkerPools names takes the size it gives. The notebooks' reconciles have one, which keeps them
// from running beside each other.
func (s *ServiceProvider) workerPools(settings domain.Settings) map[string]int {
	sizes := map[string]int{
		block.CategoryAI:         3,
		command.Category:         2,
		ink.ReconcileJobCategory: 1,
	}
	for k, v := range settings.WorkerPools {
		sizes[k] = v
	}
	return sizes
}

// ReconcileNotebooks submits the jobs that bring every notebook of the library open now up to what
// is stored: its page logs' (ink.PageLogs.ReconcileJob), then its transcripts'
// (ink.PageTranscripts.ReconcileJob), one after the other.
func (s *ServiceProvider) ReconcileNotebooks() {
	if s.Engine == nil {
		return
	}
	if s.InkLogs != nil {
		s.Engine.Submit(s.InkLogs.ReconcileJob())
	}
	if s.InkTranscripts != nil {
		s.Engine.Submit(s.InkTranscripts.ReconcileJob())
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
	note, err := s.Documents.New()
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
