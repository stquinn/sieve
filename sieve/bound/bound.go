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

// ChatsPort is what the page may do to a chat. services.ChatService satisfies
// it. A chat it returns is written as domain.Chat.MarshalJSON writes it, and every
// write is announced as the service announces its writes.
type ChatsPort interface {
	// Create makes a new chat with no exchanges and returns it. A title, trimmed,
	// is a name given by hand; "" leaves the chat to be called by its first
	// question until it is described.
	Create(title string) (*domain.Chat, error)
	// Rename gives chat uuid name, trimmed, by hand, and returns the chat renamed.
	// A blank name hands naming back: the chat is called by its first question
	// until it is next described. A uuid naming no chat is refused.
	Rename(uuid, name string) (*domain.Chat, error)
	// Delete removes chat uuid, every question and answer in it and the files it
	// keeps, once the chat's open session has written what it owes. A uuid naming
	// no chat is refused.
	Delete(uuid string) error
}

// Chats is the chats as the page calls them.
type Chats struct{ ChatsPort }

// ChatNamingPort is what the page may ask of whoever names the chats.
// editor.ChatNamer satisfies it.
type ChatNamingPort interface {
	// NameNow asks for chat uuid to be named now: its name, unless a person named
	// it, and its summary, keywords and categories described again from its
	// answered exchanges. It returns once the naming is under way, and refuses
	// in words a person can be shown when nothing can name the chat now.
	NameNow(ctx context.Context, uuid string) error
}

// ChatNaming is the chats' naming as the page asks for it.
type ChatNaming struct{ ChatNamingPort }

// Services is every service the page calls, one field each. Its ports are
// pointed by the composition root at the services of the library open now;
// a call while a port is nil, before a library is open, is refused by the Wails
// runtime as a panic it recovers.
type Services struct {
	Chats      *Chats
	ChatNaming *ChatNaming
}

// All is every service in s as Wails binds it.
func (s *Services) All() []application.Service {
	return []application.Service{
		application.NewService(s.Chats),
		application.NewService(s.ChatNaming),
	}
}
