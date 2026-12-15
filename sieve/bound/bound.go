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

	"sieve/sieve/domain"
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
	// ActiveContainer is the uuid of the container the session's active tab
	// shows; "" when it has no tab.
	ActiveContainer() string
	// OpenTab opens a tab of id, a container's uuid or a prompt's id, or takes
	// the tab already open of it, makes it the active tab and returns it. An id
	// that names nothing is refused, opening nothing.
	OpenTab(id string) (domain.Tab, error)
	// CloseTabs closes the tab of each id in ids and returns the tab active
	// afterwards. A document whose tab closes is filed as closing files it, and
	// closing the last tab leaves a new buffer open in its place.
	CloseTabs(ids []string) (domain.Tab, error)
	// MoveTab moves the tab at index from to the insertion position to, from 0
	// to the number of tabs; an index that is neither is refused.
	MoveTab(from, to int) error
	// SetUserIntent declares intent, "keep" or "trash", for container uuid; ""
	// clears it. Only a document carries an intent: any other container is
	// refused, writing nothing. It returns the container as stored afterwards.
	SetUserIntent(uuid, intent string) (domain.Container, error)
}

// Editor is the workspace's service side as the page calls it.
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
// services.StateService satisfies it, and announces each change as every
// write of the session (session-updated).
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
	// RemoveAddendum removes the addendum of the prompt whose id is id; a
	// prompt with none is left as it is.
	RemoveAddendum(id string) error
}

// Session is the session as the page calls it: its panels.
type Session struct{ SessionPort }

// Prompts is the prompts as the page calls them.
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
}

// Notebooks is the notebooks as the page calls them.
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
	// ShowInFiles reveals in the file manager the file of container id, the
	// prompts folder for a prompt id ("prompt:…"), or the folder id names.
	ShowInFiles(id string) error
	// OpenAsset opens the asset address names with the desktop's own handler
	// for it when its name is viewable (domain.AssetName.Viewable), and
	// otherwise reveals its file in the file manager. address must be the
	// absolute address of an asset of its container; anything else is refused.
	OpenAsset(address string) error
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
}

// Desktop is the desktop as the page calls it.
type Desktop struct{ DesktopPort }

// Services is every service the page calls, one field each. Desktop and the
// Library's LibraryPort answer from the start of the run. Every other port is
// pointed by the composition root at the service of the library open now; a
// call while it is nil, before a library is open, is refused by the Wails
// runtime as a panic it recovers.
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
