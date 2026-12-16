// Package bound is every Go service the page calls through the Wails bindings,
// and nothing else: what is not reachable from Services is not callable from the
// page. Each bound service is a struct whose methods are its ports', the
// interfaces that list the methods the page may call, and a method that is not
// in a port is neither bound nor generated. A port is satisfied by the service
// that owns the data.
//
// Wails binds each struct once for the run, and the library open changes under
// it. So the ports of the library open now are one Current, which Services
// points every bound struct at in one atomic store (Point), and every method of
// Editor, Session, Prompts, Notebooks and Library's folders reads the Current
// once and calls its port: a call made while the library changes reaches one
// library's service whole. Desktop and Library's LibraryPort do not change, and
// are embedded.
//
// The bindings are generated into frontend/src/static/generated/bindings, one
// module per bound struct and one index.js for the package
// (`go generate .` at the module root).
package bound

import (
	"context"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"

	"sieve/sieve/block"
	"sieve/sieve/command"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/notebook"
)

// EditorPort is what the page may ask of the workspace's service side, whatever
// the kind of the container it names: Editor's methods, which say what each
// does. editor.EditorService satisfies it. A container it returns is written as
// its domain.ContainerReport, and every write is announced as the service that
// owns the container announces its writes.
type EditorPort interface {
	NewContainer(kind domain.ContainerKind) (domain.Container, error)
	Rename(uuid, name string) (domain.Container, error)
	Delete(uuid string) error
	NameNow(ctx context.Context, uuid string) error
	SetActiveTab(uuid string)
	OpenTab(id string) (domain.Tab, error)
	CloseTabs(ids []string) (domain.Tab, error)
	MoveTab(from, to int) error
	SetUserIntent(uuid string, intent domain.UserIntent) (domain.Container, error)

	Load(uuid string) (editor.Content, error)
	Restore(uuid string, version int) (editor.Content, error)
	ApplyOp(uuid string, op block.BlockOp) (editor.Changes, error)
	Extract(uuid, kind string, entries []block.ContentEntry, action block.Action, sourceID string) (editor.Changes, error)
	PasteSlice(uuid string, anchor block.Anchor, slice [][]block.ContentEntry) (editor.Changes, error)
	Paste(uuid string, anchor block.Anchor, views []block.ContentEntry) editor.Pasted
	Drop(uuid string, anchor block.Anchor, views []block.ContentEntry) editor.Pasted
	Place(uuid string, anchor block.Anchor, views []block.ContentEntry) editor.Pasted
	DetectExtractions(uuid, sourceKind string, entries []block.ContentEntry) []block.SupportedActions
	ReplaceText(uuid string, edit domain.TextEdit) (editor.Change, error)
	ReplaceTextBatch(uuid, blockID string, edits []domain.TextEdit) (editor.Change, error)
	UpdateMarkdown(uuid, markdown string) error
	Flush(uuid string) error
	EnterMarkdown(uuid string) (string, error)
	EnterWysiwyg(uuid string) (editor.Content, error)
	ExportAs(uuid, format string) (string, error)
	Focus(uuid string)
	SetPresenting(uuid string, presenting bool)
	SetFeature(uuid string, feature domain.Feature, enabled bool, parameters map[string]any) (editor.Changes, error)
	RetryBlockJob(uuid, id string) error
	AppendExchange(uuid string, question []domain.SieveBlock) (editor.Changes, error)
	NewDocumentFromTranscript(uuid, pageID string) (string, error)
	DraftPaste(container string, items [][]block.ContentEntry, native bool) []block.FrontendBlock

	Mentions(q string) []domain.Candidate
	Resolve(uri string) (domain.OpenTarget, error)
	SetScroll(uuid string, offset int)
	IgnoreWord(word string)
	LearnWord(word string)
	SetWorkspaceFeature(feature domain.Feature, enabled bool, parameters map[string]any) error

	RunCommand(id string, inv command.Invocation) (editor.CommandResult, error)
	CancelCommand(id string)

	PageSettings() editor.PageSettings
}

// Editor is the workspace's service side as the page calls it, on the
// library open now.
type Editor struct{ current *atomic.Pointer[Current] }

// NewContainer makes a new, empty container of kind and returns it, opening
// nothing. A kind the page cannot make, as a notebook, is refused in words.
func (e *Editor) NewContainer(kind domain.ContainerKind) (domain.Container, error) {
	return e.current.Load().Editor.NewContainer(kind)
}

// Rename gives container uuid name by hand and returns it renamed; every
// session tab of it takes the name. What a blank name means is the kind's
// to say: a chat or a notebook hands its naming back, a document refuses it.
func (e *Editor) Rename(uuid, name string) (domain.Container, error) {
	return e.current.Load().Editor.Rename(uuid, name)
}

// Delete removes container uuid with everything kept beside it, and then
// ends the session holding it open, writing nothing. A delete the kind
// refuses, as of a notebook its tablet still offers, ends nothing.
func (e *Editor) Delete(uuid string) error {
	return e.current.Load().Editor.Delete(uuid)
}

// NameNow asks for container uuid to be named now. It returns once the
// naming is under way, and refuses in words a person can be shown when
// nothing can name it now.
func (e *Editor) NameNow(ctx context.Context, uuid string) error {
	return e.current.Load().Editor.NameNow(ctx, uuid)
}

// SetActiveTab declares container uuid the one the page shows: until the
// page declares one, no editor:block-changed or editor:marks event is sent.
// Each declaration, of the same container again too, sends its marks anew.
func (e *Editor) SetActiveTab(uuid string) {
	e.current.Load().Editor.SetActiveTab(uuid)
}

// OpenTab opens a tab of id, a container's uuid or a prompt's id, or takes
// the tab already open of it, makes it the session's active tab and returns
// it; the page declares it shown (SetActiveTab) once it shows it. An id that
// names nothing is refused, opening nothing.
func (e *Editor) OpenTab(id string) (domain.Tab, error) {
	return e.current.Load().Editor.OpenTab(id)
}

// CloseTabs closes the tab of each id in ids and returns the tab active
// afterwards. A document whose tab closes is filed as closing files it, and
// closing the last tab leaves a new buffer open in its place.
func (e *Editor) CloseTabs(ids []string) (domain.Tab, error) {
	return e.current.Load().Editor.CloseTabs(ids)
}

// MoveTab moves the tab at index from to the insertion position to, from 0
// to the number of tabs; an index that is neither is refused.
func (e *Editor) MoveTab(from, to int) error {
	return e.current.Load().Editor.MoveTab(from, to)
}

// SetUserIntent declares intent for container uuid; the zero intent
// clears it. Only a document carries an intent: any other container is
// refused, writing nothing. It returns the container as stored afterwards.
func (e *Editor) SetUserIntent(uuid string, intent domain.UserIntent) (domain.Container, error) {
	return e.current.Load().Editor.SetUserIntent(uuid, intent)
}

// Load is container uuid as the page shows it: the container, the mode it
// is shown in, its body or blocks, its tab, what can be switched on for it
// and its traits. It reads a container whether or not a tab holds it, and
// holds nothing; a uuid that names nothing is refused.
func (e *Editor) Load(uuid string) (editor.Content, error) {
	return e.current.Load().Editor.Load(uuid)
}

// Restore makes version of document uuid its content again and returns it
// as Load does, for the page to show as a load; edits not yet saved are
// dropped. Any container but a document is refused.
func (e *Editor) Restore(uuid string, version int) (editor.Content, error) {
	return e.current.Load().Editor.Restore(uuid, version)
}

// ApplyOp applies one granular block op to the open container uuid and
// returns the changes it made, to fold into the page's model.
func (e *Editor) ApplyOp(uuid string, op block.BlockOp) (editor.Changes, error) {
	return e.current.Load().Editor.ApplyOp(uuid, op)
}

// Extract applies a recognised action of kind to entries, beside or in
// place of block sourceID, and returns the changes it made.
func (e *Editor) Extract(uuid, kind string, entries []block.ContentEntry, action block.Action, sourceID string) (editor.Changes, error) {
	return e.current.Load().Editor.Extract(uuid, kind, entries, action, sourceID)
}

// PasteSlice pastes a copied multi-block selection where anchor names and
// returns the blocks it made.
func (e *Editor) PasteSlice(uuid string, anchor block.Anchor, slice [][]block.ContentEntry) (editor.Changes, error) {
	return e.current.Load().Editor.PasteSlice(uuid, anchor, slice)
}

// Paste pastes where anchor names: the OS clipboard when views is empty,
// else views. It returns what the paste did and the blocks it made.
func (e *Editor) Paste(uuid string, anchor block.Anchor, views []block.ContentEntry) editor.Pasted {
	return e.current.Load().Editor.Paste(uuid, anchor, views)
}

// Drop pastes an OS drop where anchor names: the files the drop left in
// the native drop bucket, else the local files views names, else views.
// It returns what the drop did and the blocks it made.
func (e *Editor) Drop(uuid string, anchor block.Anchor, views []block.ContentEntry) editor.Pasted {
	return e.current.Load().Editor.Drop(uuid, anchor, views)
}

// Place places views the page chose where anchor names, as no smart paste.
func (e *Editor) Place(uuid string, anchor block.Anchor, views []block.ContentEntry) editor.Pasted {
	return e.current.Load().Editor.Place(uuid, anchor, views)
}

// DetectExtractions is the offers for entries of a block of sourceKind in
// container uuid.
func (e *Editor) DetectExtractions(uuid, sourceKind string, entries []block.ContentEntry) []block.SupportedActions {
	return e.current.Load().Editor.DetectExtractions(uuid, sourceKind, entries)
}

// ReplaceText applies one text edit and returns the block it corrected. An
// anchor the block no longer holds is an *editor.StaleText.
func (e *Editor) ReplaceText(uuid string, edit domain.TextEdit) (editor.Change, error) {
	return e.current.Load().Editor.ReplaceText(uuid, edit)
}

// ReplaceTextBatch applies edits to block blockID at once and returns the
// block corrected. An anchor the block no longer holds is an
// *editor.StaleText.
func (e *Editor) ReplaceTextBatch(uuid, blockID string, edits []domain.TextEdit) (editor.Change, error) {
	return e.current.Load().Editor.ReplaceTextBatch(uuid, blockID, edits)
}

// UpdateMarkdown stores markdown as the whole content of document uuid
// shown as markdown.
func (e *Editor) UpdateMarkdown(uuid, markdown string) error {
	return e.current.Load().Editor.UpdateMarkdown(uuid, markdown)
}

// Flush writes container uuid now if a write is owed it.
func (e *Editor) Flush(uuid string) error {
	return e.current.Load().Editor.Flush(uuid)
}

// EnterMarkdown shows document uuid as markdown and returns its body.
func (e *Editor) EnterMarkdown(uuid string) (string, error) {
	return e.current.Load().Editor.EnterMarkdown(uuid)
}

// EnterWysiwyg shows document uuid as blocks and returns it as Load does.
func (e *Editor) EnterWysiwyg(uuid string) (editor.Content, error) {
	return e.current.Load().Editor.EnterWysiwyg(uuid)
}

// ExportAs renders document uuid in format ("" is markdown), its
// ai-blocks left out.
func (e *Editor) ExportAs(uuid, format string) (string, error) {
	return e.current.Load().Editor.ExportAs(uuid, format)
}

// Focus records that the person is dwelling on container uuid.
func (e *Editor) Focus(uuid string) {
	e.current.Load().Editor.Focus(uuid)
}

// SetPresenting records whether container uuid's tab is in Presentation
// Mode.
func (e *Editor) SetPresenting(uuid string, presenting bool) {
	e.current.Load().Editor.SetPresenting(uuid, presenting)
}

// SetFeature switches feature for container uuid alone, with parameters,
// and returns the changes an imperative among them made.
func (e *Editor) SetFeature(uuid string, feature domain.Feature, enabled bool, parameters map[string]any) (editor.Changes, error) {
	return e.current.Load().Editor.SetFeature(uuid, feature, enabled, parameters)
}

// RetryBlockJob runs the job of block id in container uuid again; its
// progress arrives as editor:block-changed events.
func (e *Editor) RetryBlockJob(uuid, id string) error {
	return e.current.Load().Editor.RetryBlockJob(uuid, id)
}

// AppendExchange asks question in chat uuid and returns the exchange
// inserted. A block that names no id keeps the one its attrs carry, and one
// carrying none is given one.
func (e *Editor) AppendExchange(uuid string, question []domain.SieveBlock) (editor.Changes, error) {
	return e.current.Load().Editor.AppendExchange(uuid, question)
}

// NewDocumentFromTranscript makes a document of the transcript of page
// pageID of notebook uuid and returns its uuid.
func (e *Editor) NewDocumentFromTranscript(uuid, pageID string) (string, error) {
	return e.current.Load().Editor.NewDocumentFromTranscript(uuid, pageID)
}

// DraftPaste is the blocks a paste into a draft for container makes, any
// bytes kept as assets of container, placed nowhere: each item's views, or
// the OS clipboard when native. None means the page pastes natively.
func (e *Editor) DraftPaste(container string, items [][]block.ContentEntry, native bool) []block.FrontendBlock {
	return e.current.Load().Editor.DraftPaste(container, items, native)
}

// Mentions is what the @ picker offers for q, best first; never nil.
func (e *Editor) Mentions(q string) []domain.Candidate {
	return e.current.Load().Editor.Mentions(q)
}

// Resolve is where the address uri opens. An address that resolves to
// nothing is refused, saying why.
func (e *Editor) Resolve(uri string) (domain.OpenTarget, error) {
	return e.current.Load().Editor.Resolve(uri)
}

// SetScroll records offset as the scroll position of tab uuid.
func (e *Editor) SetScroll(uuid string, offset int) {
	e.current.Load().Editor.SetScroll(uuid, offset)
}

// IgnoreWord stops word being flagged as misspelt for the rest of the run.
func (e *Editor) IgnoreWord(word string) {
	e.current.Load().Editor.IgnoreWord(word)
}

// LearnWord adds word to the person's dictionary.
func (e *Editor) LearnWord(word string) {
	e.current.Load().Editor.LearnWord(word)
}

// SetWorkspaceFeature switches feature for the whole app, with
// parameters; spelling's switch is kept in the settings. Their marks
// arrive as editor:marks events.
func (e *Editor) SetWorkspaceFeature(feature domain.Feature, enabled bool, parameters map[string]any) error {
	return e.current.Load().Editor.SetWorkspaceFeature(feature, enabled, parameters)
}

// RunCommand runs the slash command inv under id, which the page mints,
// and returns its PENDING step. Every later step arrives as an
// editor:command-result event under id. A command refused at once is an
// error.
func (e *Editor) RunCommand(id string, inv command.Invocation) (editor.CommandResult, error) {
	return e.current.Load().Editor.RunCommand(id, inv)
}

// CancelCommand cancels the command running under id.
func (e *Editor) CancelCommand(id string) {
	e.current.Load().Editor.CancelCommand(id)
}

// PageSettings is what the page reads once, at boot, of the settings and
// of the commands it may run.
func (e *Editor) PageSettings() editor.PageSettings {
	return e.current.Load().Editor.PageSettings()
}

// LibraryPort is what the page may ask of the library open now: to open
// another. sieve.LifecycleOrchestrator satisfies it. A library opened is
// announced once it is open (the invalidate topic library); one that fails to
// open leaves the library open now as it was, and the error says why.
type LibraryPort interface {
	// OpenLibrary opens the existing library at path; a folder that is not one
	// is refused.
	OpenLibrary(path string) error
	// CreateLibrary opens the library at path, made in it when the folder is
	// empty or not there.
	CreateLibrary(path string) error
}

// FoldersPort is what the page may ask of the open library's folders: to move
// a document into one (Library.Move). services.DocumentService satisfies it,
// and announces the move as the document's (container-updated, location).
type FoldersPort interface {
	Move(uuid, folder string) (domain.Document, error)
}

// Library is the open library as the page calls it: opening another, and its
// folders.
type Library struct {
	LibraryPort
	current *atomic.Pointer[Current]
}

// Move moves document uuid into the folder at the path folder, made when it
// is not there; "" is the library's top. It returns the document moved.
func (l *Library) Move(uuid, folder string) (domain.Document, error) {
	return l.current.Load().Folders.Move(uuid, folder)
}

// SessionPort is what the page may change of the session's panels: Session's
// methods, which say what each does.
// services.StateService satisfies it, and announces each change as every
// write of the session (session-updated).
type SessionPort interface {
	TogglePanel(panel domain.Panel) error
	Resize(sizes domain.PanelSizes) error
	ShowSettingsPanel(tab string) error
}

// PromptsPort is what the page may change of the prompts: Prompts' methods,
// which say what each does. ai.PromptService satisfies it, and announces each
// change (the invalidate topic prompts).
type PromptsPort interface {
	Addendum(id string) (string, error)
	SaveAddendum(id, body string) error
	RemoveAddendum(id string) error
}

// Session is the session as the page calls it, of the library open now: its
// panels.
type Session struct{ current *atomic.Pointer[Current] }

// TogglePanel shows panel when the session hides it and hides it when it
// shows it; a panel that is none of domain.Panel's changes nothing.
func (s *Session) TogglePanel(panel domain.Panel) error {
	return s.current.Load().Session.TogglePanel(panel)
}

// Resize gives the panels the sizes given; a size of 0 leaves its panel as
// it is.
func (s *Session) Resize(sizes domain.PanelSizes) error {
	return s.current.Load().Session.Resize(sizes)
}

// ShowSettingsPanel records tab as the settings panel last shown, which the
// settings dialog opens on.
func (s *Session) ShowSettingsPanel(tab string) error {
	return s.current.Load().Session.ShowSettingsPanel(tab)
}

// Prompts is the prompts as the page calls them, of the library open now.
type Prompts struct{ current *atomic.Pointer[Current] }

// Addendum is the addendum of the prompt whose id is id; "" when it has
// none. An id that names no prompt is refused.
func (p *Prompts) Addendum(id string) (string, error) {
	return p.current.Load().Prompts.Addendum(id)
}

// SaveAddendum keeps body as the addendum of the prompt whose id is id. An
// id that names no prompt is refused.
func (p *Prompts) SaveAddendum(id, body string) error {
	return p.current.Load().Prompts.SaveAddendum(id, body)
}

// RemoveAddendum removes the addendum of the prompt whose id is id; a
// prompt with none is left as it is.
func (p *Prompts) RemoveAddendum(id string) error {
	return p.current.Load().Prompts.RemoveAddendum(id)
}

// NotebooksPort is what the page may ask of the notebooks: Notebooks'
// methods, which say what each does. notebook.NotebookService satisfies it.
type NotebooksPort interface {
	LiveNote() string
	OpenOnTablet(uuid, pageID string) (notebook.Opening, error)
	DiaryToday(deviceID string) (string, error)
	Resync(uuid string) error
	InkPage(uuid, pageID, renderer string) (notebook.InkPageAnswer, error)
	KeepDrawing(uuid, pageID, key, drawing string)
	PageViewed(uuid, pageID string)
	PageDrawn(request string, drawing notebook.DrawnPage) error
}

// Notebooks is the notebooks as the page calls them, of the library open
// now.
type Notebooks struct{ current *atomic.Pointer[Current] }

// LiveNote is the uuid of the notebook the Live view mirrors; "" when it
// mirrors none.
func (n *Notebooks) LiveNote() string {
	return n.current.Load().Notebooks.LiveNote()
}

// OpenOnTablet asks the tablet notebook uuid came from to open it at the
// page pageID names, "" leaving the page to the tablet, and returns what
// came of it. A uuid that names no notebook from a tablet is refused.
func (n *Notebooks) OpenOnTablet(uuid, pageID string) (notebook.Opening, error) {
	return n.current.Load().Notebooks.OpenOnTablet(uuid, pageID)
}

// DiaryToday is the address where the diary of the device deviceID opens
// today, or for "" the diary newest written in; no such diary is refused.
func (n *Notebooks) DiaryToday(deviceID string) (string, error) {
	return n.current.Load().Notebooks.DiaryToday(deviceID)
}

// Resync sets the log of notebook uuid aside and syncs it again from its
// first record. The tablet it came from must be connected and list it now;
// otherwise, and for a uuid that names no notebook from a tablet, it is
// refused, changing nothing.
func (n *Notebooks) Resync(uuid string) error {
	return n.current.Load().Notebooks.Resync(uuid)
}

// InkPage answers page pageID of notebook uuid, or of the notebook the
// Live view mirrors for its uuid, drawn by renderer when it kept a drawing,
// and holds the note open for uuid's view: its ink arrives as notebook:ink
// events. A page refused is a *notebook.PageRefused.
func (n *Notebooks) InkPage(uuid, pageID, renderer string) (notebook.InkPageAnswer, error) {
	return n.current.Load().Notebooks.InkPage(uuid, pageID, renderer)
}

// KeepDrawing keeps drawing, made at key of page pageID of notebook uuid,
// while the note still stands at key.
func (n *Notebooks) KeepDrawing(uuid, pageID, key, drawing string) {
	n.current.Load().Notebooks.KeepDrawing(uuid, pageID, key, drawing)
}

// PageViewed tells the transcripts page pageID of notebook uuid was looked
// at.
func (n *Notebooks) PageViewed(uuid, pageID string) {
	n.current.Load().Notebooks.PageViewed(uuid, pageID)
}

// PageDrawn answers the drawing of a page asked of the page under request
// (the notebook:draw-page event) with drawing. An answer nothing waits for is
// refused.
func (n *Notebooks) PageDrawn(request string, drawing notebook.DrawnPage) error {
	return n.current.Load().Notebooks.PageDrawn(request, drawing)
}

// DesktopPort is what the page may ask of the desktop the app runs on. The
// app's Wails shell satisfies it.
type DesktopPort interface {
	// OpenURL opens url in the system's browser.
	OpenURL(url string) error
	// CopyText puts text on the system clipboard, which a menu click outside
	// the page may write and the page's own clipboard refuses.
	CopyText(text string) error
	// ChooseDirectory asks for a directory with the native chooser, titled
	// title, and answers its absolute path; "" when it was cancelled. It
	// chooses only: nothing is opened or made.
	ChooseDirectory(title string) (string, error)
	// PickFile asks for one file with the native chooser and answers it read
	// as the one content view a paste matches on: its bytes as a data URI,
	// its media type and, in the context, its filename. Nil when the chooser
	// was cancelled. A file that cannot be read, or is larger than the
	// person's attachment ceiling, is refused, with an error saying which;
	// the bytes of a file over the ceiling are never read.
	PickFile() (*block.ContentEntry, error)
	// ShowInFiles reveals in the file manager the file of container id, the
	// prompts folder for a prompt id ("prompt:…"), or the folder id names.
	ShowInFiles(id string) error
	// Open opens what address names, deciding from the address alone what that
	// is: an http or https URL in the system's browser; a sieve:// address
	// whose leaf is an asset of its container with the desktop's own handler
	// for the file when its name is viewable (domain.AssetName.Viewable), else
	// revealed in the file manager; any other sieve:// address in its
	// container's tab, opened as the editor's OpenTab opens one and answered
	// with the leaf, a block uuid or alias, to reveal there. Anything else, and
	// an address that resolves to nothing, is refused, opening nothing.
	Open(address string) (domain.Opened, error)
	// RevealAsset reveals the file of the asset address names in the file
	// manager.
	RevealAsset(address string) error
	// ExportAsset asks where to save the asset address names, with the native
	// save dialog, and writes it there; a cancelled dialog writes nothing.
	ExportAsset(address string) error
	// ClosingAck is the page's answer to the window's close request (the
	// app:closing event): it owns the shutdown from here, and ends it with
	// Quit. It is called before any waiting the page chooses to do.
	ClosingAck()
	// Quit ends the application, once, whoever asks first: every edit the
	// editors hold is written, then it quits.
	Quit()
	// Listening is the page's listeners for the app's events in place: it is
	// told again what a page that was not listening missed and cannot ask for,
	// the job snapshot (jobs:changed) and an update of every open container a
	// save is owed (container:updated).
	Listening()
}

// Desktop is the desktop as the page calls it.
type Desktop struct{ DesktopPort }

// Current is the ports of the library open now, which Services points the
// bound services at as one.
type Current struct {
	Editor    EditorPort
	Session   SessionPort
	Prompts   PromptsPort
	Folders   FoldersPort
	Notebooks NotebooksPort
}

// Services is every service the page calls, one field each. Desktop and the
// Library's LibraryPort answer from the start of the run; every other port is
// the Current that Point last stored. A call to a port that is nil, before a
// library is open, is refused by the Wails runtime as a panic it recovers.
// Make one with NewServices.
type Services struct {
	Editor    *Editor
	Session   *Session
	Prompts   *Prompts
	Library   *Library
	Notebooks *Notebooks
	Desktop   *Desktop

	current *atomic.Pointer[Current]
}

// NewServices is the bound services over library and desktop, whose every
// other port is nil until Point names one.
func NewServices(library LibraryPort, desktop DesktopPort) *Services {
	current := new(atomic.Pointer[Current])
	current.Store(&Current{})
	return &Services{
		Editor:    &Editor{current: current},
		Session:   &Session{current: current},
		Prompts:   &Prompts{current: current},
		Library:   &Library{LibraryPort: library, current: current},
		Notebooks: &Notebooks{current: current},
		Desktop:   &Desktop{DesktopPort: desktop},
		current:   current,
	}
}

var (
	_ EditorPort    = (*Editor)(nil)
	_ SessionPort   = (*Session)(nil)
	_ PromptsPort   = (*Prompts)(nil)
	_ FoldersPort   = (*Library)(nil)
	_ NotebooksPort = (*Notebooks)(nil)
)

// Point makes c the ports every call from now on reaches. A call already
// running keeps the ports it began with.
func (s *Services) Point(c Current) {
	s.current.Store(&c)
}

// All is every service in s as Wails binds it.
func (s *Services) All() []application.Service {
	return []application.Service{
		application.NewService(s.Editor),
		application.NewService(s.Session),
		application.NewService(s.Prompts),
		application.NewService(s.Library),
		application.NewService(s.Notebooks),
		application.NewService(s.Desktop),
	}
}
