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
}

// Editor is the workspace's service side as the page calls it.
type Editor struct{ EditorPort }

// Services is every service the page calls, one field each. Its ports are
// pointed by the composition root at the services of the library open now;
// a call while a port is nil, before a library is open, is refused by the Wails
// runtime as a panic it recovers.
type Services struct {
	Editor *Editor
}

// All is every service in s as Wails binds it.
func (s *Services) All() []application.Service {
	return []application.Service{
		application.NewService(s.Editor),
	}
}
