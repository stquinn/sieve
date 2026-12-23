// Package bound is every Go service the page calls through the Wails bindings,
// and nothing else: what is not reachable from Services is not callable from the
// page. Each bound service is a struct embedding the page interface its service
// declares beside itself (editor.PageEditor and the rest), the methods the page
// may call of it with their contracts: Wails binds the struct's method set,
// which is the page interface's, so a method the service does not put in it is
// neither bound nor generated. The two whose implementation lies above this
// package, the library's and the desktop's, declare their page interface here.
//
// The bindings are generated into frontend/src/static/generated/bindings, one
// module per bound struct and one index.js for the package
// (`go generate .` at the module root).
package bound

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
)

// Editor is the editor as the page calls it, of the library open now: the
// content of one container.
type Editor struct{ editor.PageEditor }

// Workspace is the workspace as the page calls it, of the library open now: the
// session's tabs and panels, containers by uuid or kind, commands, the @ picker,
// spelling's words and the app-wide features.
type Workspace struct{ editor.PageWorkspace }

// PageLibrary is what the page may ask of the library open now: what it is
// called, and to open another. sieve.LifecycleOrchestrator satisfies it. A library opened is
// announced once it is open (the invalidate topic library); one that fails to
// open leaves the library open now as it was, and the error says why.
type PageLibrary interface {
	// LibraryName is what the library open now is called; "Library" when it
	// is called nothing, or none is open.
	LibraryName() string
	// OpenLibrary opens the existing library at path; a folder that is not one
	// is refused.
	OpenLibrary(path string) error
	// CreateLibrary opens the library at path, made in it when the folder is
	// empty or not there.
	CreateLibrary(path string) error
}

// Library is the open library as the page calls it: its name, opening
// another, and its folders.
type Library struct {
	PageLibrary
	services.PageFolders
}

// Notebooks is the notebooks as the page calls them, of the library open
// now.
type Notebooks struct{ notebook.PageNotebooks }

// PageDesktop is what the page may ask of the desktop the app runs on. The
// app's Wails shell satisfies it.
type PageDesktop interface {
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
	// ShowInFiles reveals in the file manager the file of container id, or the
	// folder id names.
	ShowInFiles(id string) error
	// About is the app itself: its release version and the open-source
	// components it bundles, as the licences dialog lists them.
	About() domain.About
	// Open opens what address names, deciding from the address alone what that
	// is: an http or https URL in the system's browser; a sieve:// address
	// whose leaf is an asset of its container with the desktop's own handler
	// for the file when its name is viewable (domain.AssetName.Viewable), else
	// revealed in the file manager; any other sieve:// address in its
	// container's tab, opened as the workspace's OpenTab opens one and answered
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

// PageSettings is what the page may ask of the settings of the library open
// now, as the settings dialog edits them. sieve.SettingsService satisfies it.
type PageSettings interface {
	// Settings is what the settings dialog draws.
	Settings() domain.SettingsPanel
	// SaveSettings stores the fields the dialog owns, by SettingsForm's rules,
	// leaving every other setting as it was, and puts them in force; it
	// unlearns the learned words save does not keep and remembers its panel.
	// A save that is refused changes nothing, and the error says why.
	SaveSettings(save domain.SettingsSave) error
}

// Settings is the settings as the page calls them.
type Settings struct{ PageSettings }

// Desktop is the desktop as the page calls it.
type Desktop struct{ PageDesktop }

// Services is every service the page calls, one field each. Desktop and the
// Library's PageLibrary answer from the start of the run. Every other page
// interface is set by the composition root to the service of the library open
// now; a call while it is nil, before a library is open, is refused by the
// Wails runtime as a panic it recovers.
type Services struct {
	Editor    *Editor
	Workspace *Workspace
	Library   *Library
	Notebooks *Notebooks
	Settings  *Settings
	Desktop   *Desktop
}

// All is every service in s as Wails binds it.
func (s *Services) All() []application.Service {
	return []application.Service{
		application.NewService(s.Editor),
		application.NewService(s.Workspace),
		application.NewService(s.Library),
		application.NewService(s.Notebooks),
		application.NewService(s.Settings),
		application.NewService(s.Desktop),
	}
}
