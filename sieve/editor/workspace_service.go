package editor

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"sieve/logger"
	"sieve/sieve/command"
	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
)

// PageWorkspace is what the page may call of WorkspaceService: the session's
// tabs and panels, the sidebar's folders, chats and buffers, containers by uuid or by kind, the slash commands, the @
// picker, the spelling words and the features switched for the whole app.
type PageWorkspace interface {
	// Session is the session as it stands, as the page paints it.
	Session() PageSession
	// OpenTab opens a session tab of id and makes it the session's active one, or
	// makes the tab already open of id the session's active one, and answers the
	// session. It leaves the active container as it is: that is the page's to
	// state (Activate) once it shows the tab. id is a container's uuid, which is
	// resolved through the node resolver: a document's tab carries its filed status, the intent the
	// user declared for it and the mode it was last shown in, any other node's its
	// kind and title. An id that resolves to nothing is refused, opening nothing.
	//
	// The tab is the person's hold: a tab it opens for a container takes the hold
	// (EditorService.Open), and one already open takes none. A container that
	// will not open is refused, opening no tab.
	OpenTab(id string) (PageSession, error)
	// Activate is the page stating that it shows the tab of uuid: that tab
	// becomes the session's active one, stamped viewed when it was not active
	// already, and its container the one the editor tells of
	// (EditorService.Show), even when it already was, so its marks are told
	// again. It answers the session. A uuid no tab shows is ErrNoTab, changing
	// nothing and telling the editor nothing.
	Activate(uuid string) (PageSession, error)
	// CloseTabs closes every session tab whose id is in ids (domain.Session.CloseTabs)
	// and answers the session afterwards; an active container whose tab closed is
	// active no longer (EditorService.Hide). Each document whose tab closed is
	// flushed and filed on close (EditorService.CloseDocument), and the person's
	// hold each closed tab kept is released (EditorService.Close). A session left
	// with no tab is given a new buffer as its one tab, held as every tab is.
	CloseTabs(ids []string) (PageSession, error)
	// MoveTab moves the session tab at index from to the insertion position to
	// (domain.Session.MoveTab) and answers the session. An index that names no
	// tab or position is refused, changing nothing.
	MoveTab(from, to int) (PageSession, error)
	// SetPresenting records on container uuid's tab whether it was left in
	// Presentation Mode, and answers the session. A uuid with no tab changes
	// nothing.
	SetPresenting(uuid string, presenting bool) PageSession
	// SetScroll records on tab uuid's the scroll position offset, in its surface's
	// own pixels, and answers the session. A uuid with no tab changes nothing.
	SetScroll(uuid string, offset int) PageSession
	// Focus records that the person is dwelling on container uuid: as the run's
	// focused container (EditorService.SetFocusedDocument), and, when it is a
	// document, as one more focus in its own count
	// (services.DocumentService.IncrementFocusCount). A uuid naming no document
	// counts nothing.
	Focus(uuid string)
	// SetUserIntent declares intent for container uuid; the zero intent
	// clears it. Only a document carries an intent, so the document's service
	// writes it (services.DocumentService.SetUserIntent) and announces the change;
	// any other container is domain.ErrNotADocument and a uuid naming no container
	// domain.ErrNotContainer, either writing nothing. It returns the container as
	// stored afterwards.
	SetUserIntent(uuid string, intent domain.UserIntent) (domain.Container, error)
	// NewContainer makes a new, empty container of kind through the service that
	// owns the kind and returns it, opening nothing. What the service does not make
	// on request it refuses (services.ErrNotMadeHere); a kind no service owns is
	// ErrNoService.
	NewContainer(kind domain.ContainerKind) (domain.Container, error)
	// Rename gives container uuid name, by hand, through the service that owns its
	// kind, which says what a blank name means and refuses what its rules refuse,
	// and returns the container as stored after the write. Every session tab of the
	// container then shows what it is called now. A uuid naming no container is
	// domain.ErrNotContainer, and a kind no service owns ErrNoService.
	Rename(uuid, name string) (domain.Container, error)
	// Delete removes container uuid through the service that owns its kind, which
	// may refuse it, as EditorService.Remove runs a removal: no instance of uuid
	// opens or ends meanwhile, one that succeeds ends the instance holding it open,
	// whoever holds it, writing nothing, and one that is refused leaves it as it
	// was. A uuid naming no container is domain.ErrNotContainer, and a kind no
	// service owns ErrNoService; either ends nothing.
	Delete(uuid string) error
	// NameNow names container uuid whatever its kind, a document by the editor's
	// own metadata job (EditorService.UpdateMetadata), any other kind by the namer
	// the workspace is made with for it, and returns once the naming is under way.
	// A refusal says itself in words a person can be shown, as Refusal says it,
	// and wraps why: domain.ErrNotContainer for a uuid naming no container,
	// ErrNoNamer for a kind nothing names, or what the kind's namer refused with.
	NameNow(ctx context.Context, uuid string) error
	// NewDocumentFromTranscript makes a new document from the transcript of the
	// page pageID names of notebook uuid, named for the notebook and the page
	// (notebook.PageTranscripts.Copy, EditorService.NewDocument), and answers its
	// uuid. A page id that does not parse is notebook.ErrNoSuchPage; a notebook
	// service that transcribes nothing refuses it.
	NewDocumentFromTranscript(uuid, pageID string) (string, error)
	// RunCommand runs the slash command inv under an id it mints, which is also
	// the id of the command's job and of its block. It returns the command's
	// PENDING step, carrying that id and the block that stands for its answer
	// while it runs; every later step is published under the id (CommandResult),
	// and may be told before this returns. A command refused at once (unknown,
	// of another family than inv names, refusing what it was given, or with
	// nothing to run it) is an error, and nothing is told.
	RunCommand(inv command.Invocation) (CommandResult, error)
	// CancelCommand cancels the command running under id: no step of it is told
	// from then on. An id running nothing changes nothing.
	CancelCommand(id string)
	// Mentions is what the @ picker offers for q: everything durable whose name
	// holds it, best first and with no limit, since a reference outlives the
	// moment it is made. A blank q offers nothing. It is never nil.
	Mentions(q string) []domain.Candidate
	// Search finds containers for a finding view: SearchQuickSwitcher asks for
	// everything by name, summary and tags (and everything when q is empty)
	// with open tabs first; SearchSidebar asks for what the sidebar shows
	// across name, summary, tags and content, asking nothing when q is empty.
	// An unknown scope or an unwired router asks nothing. It is never nil.
	Search(scope SearchScope, q string) []SearchHit
	// Resolve is where the address uri opens: the container to bring up and the
	// block to reveal in it (Router.Target). An address that is malformed or
	// resolves to nothing is refused, saying why.
	Resolve(uri string) (domain.OpenTarget, error)
	// IgnoreWord stops word, as it was written, being flagged for the rest of
	// this run, in every open container.
	IgnoreWord(word string)
	// LearnWord adds word, as it was written, to the person's dictionary, which
	// outlives the run.
	LearnWord(word string)
	// SetWorkspaceFeature switches feature for the whole app (ScopeWorkspace),
	// with parameters, and every open container agrees at once; their marks
	// arrive as editor:marks events. Spelling's switch is kept in the settings
	// first, and one that cannot be kept is refused, switching nothing. A feature
	// nothing registers for the workspace is refused.
	SetWorkspaceFeature(feature domain.Feature, enabled bool, parameters map[string]any) error
	// PageSettings is what the page reads at boot of the settings and of the
	// commands it may run.
	PageSettings() PageSettings
	// TogglePanel shows panel when the session hides it and hides it when it
	// shows it (services.StateService.TogglePanel), and answers the session; a
	// panel that is none of domain.Panel's changes nothing.
	TogglePanel(panel domain.Panel) (PageSession, error)
	// Resize gives the panels the sizes given (services.StateService.Resize), and
	// answers the session; a size of 0 leaves its panel as it is.
	Resize(sizes domain.PanelSizes) (PageSession, error)
	// ShowSettingsPanel records tab as the settings panel last shown, which the
	// settings dialog opens on (services.StateService.ShowSettingsPanel), and
	// answers the session.
	ShowSettingsPanel(tab string) (PageSession, error)
	// FolderTree is the library's folders and filed notes as the sidebar's tree
	// lists them, in the library's order.
	FolderTree() ([]TreeEntry, error)
	// ChatList is the sidebar's Chats item, its days and times in this
	// computer's zone as they stand now.
	ChatList() (ChatList, error)
	// BufferList is the sidebar's Buffers item.
	BufferList() (BufferList, error)
	// SetFolderOpen expands or collapses the sidebar tree's row id, a folder or a
	// domain.TreeItem (services.StateService.SetFolderOpen), and answers the
	// session.
	SetFolderOpen(id string, open bool) (PageSession, error)
}

// WorkspaceService is the service side of the workspace: the session (its tabs
// and panels, kept by services.StateService), the containers by uuid or by kind,
// whose own services apply each kind's rules, the slash commands, the @ picker,
// the spelling words and the app-wide features. It holds the EditorService, which
// holds each container open, and adds what is about the session around them:
// a tab holds its container open, and closing it lets go. PageWorkspace is the
// part of it the page may call; the rest only Go calls.
//
// As a domain.ContainerNamer it names a container on demand as NameNow says.
//
// As a domain.Lifecycle, Start takes a person's hold (EditorService.Open) on the
// container of every tab the session restores; a tab whose container will not
// open is logged and left unheld. Stop does nothing: the editor ends what is
// held.
//
// It is the one author of what the page hears of the session and the settings,
// and the session's one keeper of what its tabs show. It hears:
//   - every write of the session (services.SessionWritten), published as the
//     page paints it (SessionUpdated);
//   - every write of a container a tab shows (services.ContainerWritten), published
//     as SessionUpdated, its part SessionTabs, when it changes what the page
//     session shows;
//   - every container removed (services.ContainerRemoved): each tab showing it is
//     closed as CloseTabs closes it, but for filing, which a container gone does
//     not take;
//   - every write of the settings (services.SettingsWritten), published as the
//     settings topic gone stale (domain.TopicSettings);
//   - each mode a document is shown in (ModeChanged), recorded on its tab.
//
// Every PageSession it hands out, answered or published, carries a Revision
// greater than every one handed out before it, read no earlier.
type WorkspaceService interface {
	PageWorkspace
	domain.ContainerNamer
	domain.Lifecycle
}

// WorkspaceWiring is what a WorkspaceService is made with. A nil collaborator
// leaves what it does undone, as each field says.
type WorkspaceWiring struct {
	// Editor holds the containers open; it must not be nil.
	Editor EditorService
	// Documents owns buffers and notes: an empty session's new buffer, a
	// document's tab, its focus count and its intent.
	Documents *services.DocumentService
	// State keeps the session; without it, no tab opens, moves or closes and no
	// panel changes.
	State services.StateService
	// Chats owns chats, made, renamed and deleted through it. Without it, no
	// service owns a chat.
	Chats *services.ChatService
	// Notebooks owns notebooks, renamed and deleted through it, and their
	// transcripts. Without it, no service owns a notebook.
	Notebooks notebook.NotebookService
	// Containers says which container a uuid names, whatever its kind. Without
	// it, every uuid names none.
	Containers *services.Containers
	// Nodes resolves the container a tab is opened of. Without it, no container's
	// tab opens.
	Nodes domain.NodeResolver
	// Router is what the @ picker searches (Mentions) and an address is opened
	// through (Resolve). Nil finds nothing and opens nothing.
	Router *Router
	// Spell is the spelling IgnoreWord and LearnWord accept words into. Nil
	// accepts none.
	Spell *SpellInspector
	// Inspection is the engine a workspace feature is switched in. Nil refuses
	// every feature.
	Inspection *InspectionEngine
	// Commands is the slash commands the page runs. Nil refuses every command.
	Commands *command.Registry
	// Events is where a command's steps after its first, the session and the
	// settings are published, and where what the workspace hears is heard. Nil
	// publishes and hears nothing.
	Events domain.EventBus
	// Namers names each container kind other than a document on demand
	// (NameNow); a kind it holds no namer for is named by nothing. A document is
	// named by the editor's own metadata job.
	Namers map[domain.ContainerKind]domain.ContainerNamer
}

var _ WorkspaceService = (*workspaceService)(nil)

// workspaceService is the WorkspaceService over the editor and the containers'
// services. Every field but pages is set when it is made and never written
// again.
type workspaceService struct {
	editor     EditorService
	documents  *services.DocumentService
	state      services.StateService
	chats      *services.ChatService
	notebooks  notebook.NotebookService
	containers *services.Containers
	nodes      domain.NodeResolver
	router     *Router
	spell      *SpellInspector
	inspection *InspectionEngine
	commands   *command.Registry
	events     domain.EventBus
	namers     map[domain.ContainerKind]domain.ContainerNamer
	// kinds is the service that owns each container kind: documents for a
	// buffer and a note, and chats and notebooks when they are wired.
	kinds map[domain.ContainerKind]services.ContainerService
	// pages numbers every session handed out to the page.
	pages pageSessions
}

// NewWorkspaceService creates a WorkspaceService made with w.
func NewWorkspaceService(w WorkspaceWiring) WorkspaceService {
	ws := &workspaceService{
		editor:     w.Editor,
		documents:  w.Documents,
		state:      w.State,
		chats:      w.Chats,
		notebooks:  w.Notebooks,
		containers: w.Containers,
		nodes:      w.Nodes,
		router:     w.Router,
		spell:      w.Spell,
		inspection: w.Inspection,
		commands:   w.Commands,
		events:     w.Events,
		namers:     map[domain.ContainerKind]domain.ContainerNamer{},
		kinds: map[domain.ContainerKind]services.ContainerService{
			domain.KindBuffer: w.Documents,
			domain.KindNote:   w.Documents,
		},
	}
	for kind, namer := range w.Namers {
		if namer != nil {
			ws.namers[kind] = namer
		}
	}
	if w.Chats != nil {
		ws.kinds[domain.ChatKind] = w.Chats
	}
	if w.Notebooks != nil {
		ws.kinds[domain.NotebookKind] = w.Notebooks
	}
	if w.Events != nil {
		w.Events.Subscribe(domain.Hears[services.SessionWritten](ws.sessionWritten))
		w.Events.Subscribe(domain.Hears[services.ContainerWritten](ws.containerWritten))
		w.Events.Subscribe(domain.Hears[services.ContainerRemoved](ws.containerRemoved))
		w.Events.Subscribe(domain.Hears[services.SettingsWritten](ws.settingsWritten))
		w.Events.Subscribe(domain.Hears[ModeChanged](ws.modeChanged))
	}
	return ws
}

func (ws *workspaceService) Start() error {
	for _, tab := range ws.loadSession().Tabs {
		if err := ws.editor.Open(tab.ID); err != nil && !errors.Is(err, ErrHeld) {
			logger.Warn("editor: a restored tab's container did not open", "uuid", tab.ID, "err", err)
		}
	}
	return nil
}

func (ws *workspaceService) Stop() {}

// sessionWritten publishes the write of the session w as the page paints it.
func (ws *workspaceService) sessionWritten(w services.SessionWritten) {
	parts := w.Before.Changes(w.After)
	if parts == nil {
		parts = []domain.SessionPart{}
	}
	ws.pages.mu.Lock()
	page := ws.pages.number(ws.pageSessionOf(w.After))
	ws.pages.mu.Unlock()
	ws.events.Publish(SessionUpdated{Parts: parts, Session: page})
}

// containerWritten publishes the session as the page paints it when a tab shows
// the container w wrote and the session painted now differs from the last one
// handed out.
func (ws *workspaceService) containerWritten(w services.ContainerWritten) {
	ws.pages.mu.Lock()
	session := ws.loadSession()
	_, shown := session.Tab(w.Container.UUID())
	if !shown {
		ws.pages.mu.Unlock()
		return
	}
	page := ws.pageSessionOf(session)
	if !ws.pages.changed(page) {
		ws.pages.mu.Unlock()
		return
	}
	page = ws.pages.number(page)
	ws.pages.mu.Unlock()
	ws.events.Publish(SessionUpdated{Parts: []domain.SessionPart{domain.SessionTabs}, Session: page})
}

// containerRemoved closes every tab that shows the container r removed.
func (ws *workspaceService) containerRemoved(r services.ContainerRemoved) {
	if _, shown := ws.loadSession().Tab(r.UUID); !shown {
		return
	}
	if _, err := ws.closeTabs([]string{r.UUID}, false); err != nil {
		logger.Error("editor: could not close a removed container's tab", "uuid", r.UUID, "err", err)
	}
}

// settingsWritten publishes the settings topic gone stale.
func (ws *workspaceService) settingsWritten(services.SettingsWritten) {
	ws.events.Publish(domain.Invalidation{Topic: domain.TopicSettings})
}

// modeChanged records the mode a document is now shown in on its tab.
func (ws *workspaceService) modeChanged(m ModeChanged) {
	ws.updateTab(m.UUID, func(t *domain.Tab) { t.Mode = m.Mode })
}

// stored is container uuid as the store holds it now; domain.ErrNotContainer
// when uuid names none, or nothing reads containers.
func (ws *workspaceService) stored(uuid string) (domain.Container, error) {
	if ws.containers == nil {
		return nil, fmt.Errorf("%w: %s", domain.ErrNotContainer, uuid)
	}
	return ws.containers.Load(uuid)
}

// serviceOf is the service that owns kind; ErrNoService when the workspace
// holds none.
func (ws *workspaceService) serviceOf(kind domain.ContainerKind) (services.ContainerService, error) {
	service := ws.kinds[kind]
	if service == nil {
		return nil, fmt.Errorf("%w: %q", ErrNoService, kind)
	}
	return service, nil
}

// serviceOfStored is the service that owns the kind of container uuid as it is
// stored now; a uuid naming no container is domain.ErrNotContainer.
func (ws *workspaceService) serviceOfStored(uuid string) (services.ContainerService, error) {
	container, err := ws.stored(uuid)
	if err != nil {
		return nil, err
	}
	return ws.serviceOf(container.Kind())
}

func (ws *workspaceService) NewContainer(kind domain.ContainerKind) (domain.Container, error) {
	service, err := ws.serviceOf(kind)
	if err != nil {
		return nil, err
	}
	return service.New(kind)
}

func (ws *workspaceService) Rename(uuid, name string) (domain.Container, error) {
	service, err := ws.serviceOfStored(uuid)
	if err != nil {
		return nil, err
	}
	renamed, err := service.Rename(uuid, name)
	if err != nil {
		return nil, err
	}
	if called := renamed.Name(); ws.state != nil && called != "" {
		if _, err := ws.state.RenameTabs(uuid, called); err != nil {
			logger.Error("editor: could not rename a renamed container's tabs", "uuid", uuid, "err", err)
		}
	}
	return renamed, nil
}

func (ws *workspaceService) Delete(uuid string) error {
	service, err := ws.serviceOfStored(uuid)
	if err != nil {
		return err
	}
	return ws.editor.Remove(uuid, func() error { return service.Delete(uuid) })
}

func (ws *workspaceService) SetUserIntent(uuid string, intent domain.UserIntent) (domain.Container, error) {
	container, err := ws.stored(uuid)
	if err != nil {
		return nil, err
	}
	if !container.Kind().IsDocument() {
		return nil, fmt.Errorf("%w: %s is a %s", domain.ErrNotADocument, uuid, container.Kind())
	}
	return ws.documents.SetUserIntent(uuid, intent)
}

func (ws *workspaceService) NameNow(ctx context.Context, uuid string) error {
	container, err := ws.stored(uuid)
	if err != nil {
		return refusedNaming{err: err, words: "This is not something Sieve can name."}
	}
	kind := container.Kind()
	if kind.IsDocument() {
		ws.editor.UpdateMetadata(uuid)
		return nil
	}
	namer := ws.namers[kind]
	if namer == nil {
		return refusedNaming{err: fmt.Errorf("%w: %s", ErrNoNamer, kind), words: "Nothing names a " + string(kind) + " now."}
	}
	if err := namer.NameNow(ctx, uuid); err != nil {
		return refusedNaming{err: err, words: namer.Refusal(err)}
	}
	return nil
}

func (ws *workspaceService) Refusal(err error) string {
	var refused refusedNaming
	if errors.As(err, &refused) {
		return refused.words
	}
	return "This could not be named: " + err.Error()
}

// refusedNaming is an error NameNow returns: err, said in words a person can be
// shown.
type refusedNaming struct {
	err   error
	words string
}

func (e refusedNaming) Error() string { return e.words }

func (e refusedNaming) Unwrap() error { return e.err }

func (ws *workspaceService) NewDocumentFromTranscript(uuid, pageID string) (string, error) {
	if ws.notebooks == nil || ws.notebooks.Transcripts() == nil {
		return "", errors.New("transcripts are unavailable")
	}
	page, err := link.ParseID(pageID)
	if err != nil {
		return "", fmt.Errorf("%w: page %q: %v", notebook.ErrNoSuchPage, pageID, err)
	}
	name, blocks, err := ws.notebooks.Transcripts().Copy(uuid, page)
	if err != nil {
		return "", err
	}
	return ws.editor.NewDocument(name, uuid, blocks)
}

func (ws *workspaceService) SetWorkspaceFeature(feature domain.Feature, enabled bool, parameters map[string]any) error {
	if feature == domain.FeatureSpellCheck && ws.state != nil {
		if _, err := ws.state.UpdateSettings(func(settings *domain.Settings) {
			*settings = settings.WithSpellcheck(enabled)
		}); err != nil {
			return fmt.Errorf("keeping the spellcheck setting: %w", err)
		}
	}
	if ws.inspection == nil {
		return fmt.Errorf("feature %q: %w", feature, ErrUnknownFeature)
	}
	return ws.inspection.SetWorkspaceFeature(feature, enabled, parameters)
}

func (ws *workspaceService) IgnoreWord(word string) {
	if ws.spell != nil {
		ws.spell.Ignore(word)
	}
}

func (ws *workspaceService) LearnWord(word string) {
	if ws.spell != nil {
		ws.spell.Learn(word)
	}
}

func (ws *workspaceService) Mentions(q string) []domain.Candidate {
	candidates := []domain.Candidate{}
	if ws.router == nil || strings.TrimSpace(q) == "" {
		return candidates
	}
	return append(candidates, ws.router.Search(domain.SearchCriteria{
		Terms:       q,
		Fields:      domain.SearchFields{domain.SearchName},
		DurableOnly: true,
	})...)
}

func (ws *workspaceService) Resolve(uri string) (domain.OpenTarget, error) {
	if ws.router == nil {
		return domain.OpenTarget{}, errors.New("address resolution is unavailable")
	}
	return ws.router.Target(uri)
}

func (ws *workspaceService) TogglePanel(panel domain.Panel) (PageSession, error) {
	return ws.changePanels(func(state services.StateService) error { return state.TogglePanel(panel) })
}

func (ws *workspaceService) Resize(sizes domain.PanelSizes) (PageSession, error) {
	return ws.changePanels(func(state services.StateService) error { return state.Resize(sizes) })
}

func (ws *workspaceService) ShowSettingsPanel(tab string) (PageSession, error) {
	return ws.changePanels(func(state services.StateService) error { return state.ShowSettingsPanel(tab) })
}

func (ws *workspaceService) SetFolderOpen(id string, open bool) (PageSession, error) {
	return ws.changePanels(func(state services.StateService) error { return state.SetFolderOpen(id, open) })
}

// changePanels makes change through what keeps the session and answers the
// session afterwards.
func (ws *workspaceService) changePanels(change func(services.StateService) error) (PageSession, error) {
	state, err := ws.sessionKept()
	if err != nil {
		return PageSession{}, err
	}
	if err := change(state); err != nil {
		return PageSession{}, err
	}
	return ws.Session(), nil
}

// errNoSession refuses a change to the session when no session is kept.
var errNoSession = errors.New("editor: there is no session to keep tabs in")

// ErrNoTab is an id no session tab shows.
var ErrNoTab = errors.New("no tab shows this")

// sessionKept is what keeps the session; errNoSession when nothing does.
func (ws *workspaceService) sessionKept() (services.StateService, error) {
	if ws.state == nil {
		return nil, errNoSession
	}
	return ws.state, nil
}
