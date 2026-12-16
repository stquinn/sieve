// Package bound is every Go service the page calls through the Wails bindings,
// and nothing else: what is not reachable from Services is not callable from the
// page. Each bound service is a struct embedding a port, the interface that lists
// the methods the page may call, and a method that is not in the port is neither
// bound nor generated. A port is satisfied by the service that owns the data as
// it stands, so no method here forwards to one.
//
// The bindings are generated into frontend/src/static/generated/bindings, one
// module per bound struct and one index.js for the package
// (`go generate .` at the module root).
package bound

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"sieve/sieve/block"
	"sieve/sieve/command"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/notebook"
)

// EditorPort is what the page may ask of the workspace's service side, whatever
// the kind of the container it names. editor.EditorService satisfies it. A
// container it returns is written as its domain.ContainerReport, and every write
// is announced as the service that owns the container announces its writes.
type EditorPort interface {
	// NewContainer makes a new, empty container of kind and returns it, opening
	// nothing. A kind the page cannot make, as a notebook, is refused in words.
	NewContainer(kind domain.ContainerKind) (domain.Container, error)
	// Rename gives container uuid name by hand and returns it renamed; every
	// session tab of it takes the name. What a blank name means is the kind's
	// to say: a chat or a notebook hands its naming back, a document refuses it.
	Rename(uuid, name string) (domain.Container, error)
	// Delete removes container uuid with everything kept beside it, and then
	// ends the session holding it open, writing nothing. A delete the kind
	// refuses, as of a notebook its tablet still offers, ends nothing.
	Delete(uuid string) error
	// NameNow asks for container uuid to be named now. It returns once the
	// naming is under way, and refuses in words a person can be shown when
	// nothing can name it now.
	NameNow(ctx context.Context, uuid string) error
	// SetActiveTab declares container uuid the one the page shows: until the
	// page declares one, no editor:block-changed or editor:marks event is sent.
	// Each declaration, of the same container again too, sends its marks anew.
	SetActiveTab(uuid string)
	// OpenTab opens a tab of id, a container's uuid or a prompt's id, or takes
	// the tab already open of it, makes it the session's active tab and returns
	// it; the page declares it shown (SetActiveTab) once it shows it. An id that
	// names nothing is refused, opening nothing.
	OpenTab(id string) (domain.Tab, error)
	// CloseTabs closes the tab of each id in ids and returns the tab active
	// afterwards. A document whose tab closes is filed as closing files it, and
	// closing the last tab leaves a new buffer open in its place.
	CloseTabs(ids []string) (domain.Tab, error)
	// MoveTab moves the tab at index from to the insertion position to, from 0
	// to the number of tabs; an index that is neither is refused.
	MoveTab(from, to int) error
	// SetUserIntent declares intent for container uuid; the zero intent
	// clears it. Only a document carries an intent: any other container is
	// refused, writing nothing. It returns the container as stored afterwards.
	SetUserIntent(uuid string, intent domain.UserIntent) (domain.Container, error)

	// Load is container uuid as the page shows it: the container, the mode it
	// is shown in, its body or blocks, its tab, what can be switched on for it
	// and its traits. It reads a container whether or not a tab holds it, and
	// holds nothing; a uuid that names nothing is refused.
	Load(uuid string) (editor.Content, error)
	// Restore makes version of document uuid its content again and returns it
	// as Load does, for the page to show as a load; edits not yet saved are
	// dropped. Any container but a document is refused.
	Restore(uuid string, version int) (editor.Content, error)
	// ApplyOp applies one granular block op to the open container uuid and
	// returns the changes it made, to fold into the page's model.
	ApplyOp(uuid string, op block.BlockOp) (editor.Changes, error)
	// Extract applies a recognised action of kind to entries, beside or in
	// place of block sourceID, and returns the changes it made.
	Extract(uuid, kind string, entries []block.ContentEntry, action block.Action, sourceID string) (editor.Changes, error)
	// PasteSlice pastes a copied multi-block selection where anchor names and
	// returns the blocks it made.
	PasteSlice(uuid string, anchor block.Anchor, slice [][]block.ContentEntry) (editor.Changes, error)
	// Paste pastes where anchor names: the OS clipboard when views is empty,
	// else views. It returns what the paste did and the blocks it made.
	Paste(uuid string, anchor block.Anchor, views []block.ContentEntry) editor.Pasted
	// Drop pastes an OS drop where anchor names: the files the drop left in
	// the native drop bucket, else the local files views names, else views.
	// It returns what the drop did and the blocks it made.
	Drop(uuid string, anchor block.Anchor, views []block.ContentEntry) editor.Pasted
	// Place places views the page chose where anchor names, as no smart paste.
	Place(uuid string, anchor block.Anchor, views []block.ContentEntry) editor.Pasted
	// DetectExtractions is the offers for entries of a block of sourceKind in
	// container uuid.
	DetectExtractions(uuid, sourceKind string, entries []block.ContentEntry) []block.SupportedActions
	// ReplaceText applies one text edit and returns the block it corrected. An
	// anchor the block no longer holds is answered refused as
	// domain.RefusalStale, changing nothing.
	ReplaceText(uuid string, edit domain.TextEdit) (editor.TextReplaced, error)
	// ReplaceTextBatch applies edits to block blockID at once and returns the
	// block corrected. An anchor the block no longer holds is answered refused
	// as domain.RefusalStale, changing nothing.
	ReplaceTextBatch(uuid, blockID string, edits []domain.TextEdit) (editor.TextReplaced, error)
	// UpdateMarkdown stores markdown as the whole content of document uuid
	// shown as markdown.
	UpdateMarkdown(uuid, markdown string) error
	// Flush writes container uuid now if a write is owed it.
	Flush(uuid string) error
	// EnterMarkdown shows document uuid as markdown and returns its body.
	EnterMarkdown(uuid string) (string, error)
	// EnterWysiwyg shows document uuid as blocks and returns it as Load does.
	EnterWysiwyg(uuid string) (editor.Content, error)
	// ExportAs renders document uuid in format ("" is markdown), its
	// ai-blocks left out.
	ExportAs(uuid, format string) (string, error)
	// Focus records that the person is dwelling on container uuid.
	Focus(uuid string)
	// SetPresenting records whether container uuid's tab is in Presentation
	// Mode.
	SetPresenting(uuid string, presenting bool)
	// SetFeature switches feature for container uuid alone, with parameters,
	// and returns the changes an imperative among them made.
	SetFeature(uuid string, feature domain.Feature, enabled bool, parameters map[string]any) (editor.Changes, error)
	// RetryBlockJob runs the job of block id in container uuid again; its
	// progress arrives as editor:block-changed events.
	RetryBlockJob(uuid, id string) error
	// AppendExchange asks question in chat uuid and returns the exchange
	// inserted. A block that names no id keeps the one its attrs carry, and one
	// carrying none is given one.
	AppendExchange(uuid string, question []domain.SieveBlock) (editor.Changes, error)
	// NewDocumentFromTranscript makes a document of the transcript of page
	// pageID of notebook uuid and returns its uuid.
	NewDocumentFromTranscript(uuid, pageID string) (string, error)
	// DraftPaste is the blocks a paste into a draft for container makes, any
	// bytes kept as assets of container, placed nowhere: each item's views, or
	// the OS clipboard when native. None means the page pastes natively.
	DraftPaste(container string, items [][]block.ContentEntry, native bool) []block.FrontendBlock

	// Mentions is what the @ picker offers for q, best first; never nil.
	Mentions(q string) []domain.Candidate
	// Resolve is where the address uri opens. An address that resolves to
	// nothing is refused, saying why.
	Resolve(uri string) (domain.OpenTarget, error)
	// SetScroll records offset as the scroll position of tab uuid.
	SetScroll(uuid string, offset int)
	// IgnoreWord stops word being flagged as misspelt for the rest of the run.
	IgnoreWord(word string)
	// LearnWord adds word to the person's dictionary.
	LearnWord(word string)
	// SetWorkspaceFeature switches feature for the whole app, with
	// parameters; spelling's switch is kept in the settings. Their marks
	// arrive as editor:marks events.
	SetWorkspaceFeature(feature domain.Feature, enabled bool, parameters map[string]any) error

	// RunCommand runs the slash command inv under id, which the page mints,
	// and returns its PENDING step. Every later step arrives as an
	// editor:command-result event under id. A command refused at once is an
	// error.
	RunCommand(id string, inv command.Invocation) (editor.CommandResult, error)
	// CancelCommand cancels the command running under id.
	CancelCommand(id string)

	// PageSettings is what the page reads once, at boot, of the settings and
	// of the commands it may run.
	PageSettings() editor.PageSettings
}

// Editor is the workspace's service side as the page calls it, of the library
// open now.
type Editor struct{ EditorPort }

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
// a document into one. services.DocumentService satisfies it, and announces
// the move as the document's (container-updated, location).
type FoldersPort interface {
	// Move moves document uuid into the folder at the path folder, made when it
	// is not there; "" is the library's top. It returns the document moved.
	Move(uuid, folder string) (domain.Document, error)
}

// Library is the open library as the page calls it: opening another, and its
// folders.
type Library struct {
	LibraryPort
	FoldersPort
}

// SessionPort is what the page may change of the session's panels.
// services.StateService satisfies it, and announces each change as every write
// of the session (session-updated).
type SessionPort interface {
	// TogglePanel shows panel when the session hides it and hides it when it
	// shows it; a panel that is none of domain.Panel's changes nothing.
	TogglePanel(panel domain.Panel) error
	// Resize gives the panels the sizes given; a size of 0 leaves its panel as
	// it is.
	Resize(sizes domain.PanelSizes) error
	// ShowSettingsPanel records tab as the settings panel last shown, which the
	// settings dialog opens on.
	ShowSettingsPanel(tab string) error
}

// PromptsPort is what the page may change of the prompts. ai.PromptService
// satisfies it, and announces each change (the invalidate topic prompts).
type PromptsPort interface {
	// Addendum is the addendum of the prompt whose id is id; "" when it has
	// none. An id that names no prompt is refused.
	Addendum(id string) (string, error)
	// SaveAddendum keeps body as the addendum of the prompt whose id is id. An
	// id that names no prompt is refused.
	SaveAddendum(id, body string) error
	// RemoveAddendum removes the addendum of the prompt whose id is id; a
	// prompt with none is left as it is.
	RemoveAddendum(id string) error
}

// Session is the session as the page calls it, of the library open now: its
// panels.
type Session struct{ SessionPort }

// Prompts is the prompts as the page calls them, of the library open now.
type Prompts struct{ PromptsPort }

// NotebooksPort is what the page may ask of the notebooks.
// notebook.NotebookService satisfies it.
type NotebooksPort interface {
	// LiveNote is the uuid of the notebook the Live view mirrors; "" when it
	// mirrors none.
	LiveNote() string
	// OpenOnTablet asks the tablet notebook uuid came from to open it at the
	// page pageID names, "" leaving the page to the tablet, and returns what
	// came of it. A uuid that names no notebook from a tablet is refused.
	OpenOnTablet(uuid, pageID string) (notebook.Opening, error)
	// DiaryToday is the address where the diary of the device deviceID opens
	// today, or for "" the diary newest written in; no such diary is refused.
	DiaryToday(deviceID string) (string, error)
	// Resync sets the log of notebook uuid aside and syncs it again from its
	// first record. The tablet it came from must be connected and list it now;
	// otherwise, and for a uuid that names no notebook from a tablet, it is
	// refused, changing nothing.
	Resync(uuid string) error
	// InkPage answers page pageID of notebook uuid, or of the notebook the
	// Live view mirrors for its uuid, drawn by renderer when it kept a drawing,
	// and holds the note open for uuid's view: its ink arrives as notebook:ink
	// events. A note with no published log yet is answered refused as
	// domain.RefusalSyncing; any other page refused is an error.
	InkPage(uuid, pageID, renderer string) (notebook.InkPageAnswer, error)
	// KeepDrawing keeps drawing, made at key of page pageID of notebook uuid,
	// while the note still stands at key.
	KeepDrawing(uuid, pageID, key, drawing string)
	// PageViewed tells the transcripts page pageID of notebook uuid was looked
	// at.
	PageViewed(uuid, pageID string)
	// PageDrawn answers the drawing of a page asked of the page under request
	// (the notebook:draw-page event) with drawing. An answer nothing waits for is
	// refused.
	PageDrawn(request string, drawing notebook.DrawnPage) error
}

// Notebooks is the notebooks as the page calls them, of the library open
// now.
type Notebooks struct{ NotebooksPort }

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

// Services is every service the page calls, one field each. Desktop and the
// Library's LibraryPort answer from the start of the run. Every other port is
// set by the composition root to the service of the library open now; a call
// while it is nil, before a library is open, is refused by the Wails runtime as
// a panic it recovers.
type Services struct {
	Editor    *Editor
	Session   *Session
	Prompts   *Prompts
	Library   *Library
	Notebooks *Notebooks
	Desktop   *Desktop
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
