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

// Library is the open library as the page calls it.
type Library struct{ LibraryPort }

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

// Services is every service the page calls, one field each. Library and
// Desktop answer from the start of the run. Editor's port is pointed by the
// composition root at the editor of the library open now; a call while it is
// nil, before a library is open, is refused by the Wails runtime as a panic it
// recovers.
type Services struct {
	Editor  *Editor
	Library *Library
	Desktop *Desktop
}

// All is every service in s as Wails binds it.
func (s *Services) All() []application.Service {
	return []application.Service{
		application.NewService(s.Editor),
		application.NewService(s.Library),
		application.NewService(s.Desktop),
	}
}
