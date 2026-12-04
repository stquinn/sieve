package domain

import (
	"errors"

	"sieve/store"
)

// ErrNotContainer reports a uuid that names no container: nothing at all, or a
// storable that is neither a document, a chat nor a notebook.
var ErrNotContainer = errors.New("container: uuid names no container")

// Container is what every container answers, whatever it holds and however it is
// stored: its identity, its kind, what it is called and what it is about, its
// .meta, the blocks it holds in order, the files kept beside it, and the store's
// version of its last save.
type Container interface {
	// UUID is the container's identity, the container of every address into it.
	UUID() string

	// ContainerKind is the container's noun, as a search hit, a resolved node
	// and a session tab report it: a DocumentKind, ChatKind or NotebookKind.
	ContainerKind() string

	// Name is what the container is called wherever it is shown.
	Name() string

	// Summary is what the container is about, in a sentence or two; "" when
	// nothing has said.
	Summary() string

	// Meta is the container's .meta: what it is, the store's own keys (uuid,
	// version, modified, type) included. Whether setting it reaches the
	// container is the container's to say.
	Meta() DocumentMeta

	// Blocks are the blocks the container holds, in its order. The slice is a
	// copy; whether the blocks share their attrs with the container is the
	// container's to say.
	Blocks() []SieveBlock

	// Assets are the files kept beside the container.
	Assets() []store.Storable

	// Version is the store's version of the container's last save.
	Version() int
}

var (
	_ Container = (*Note)(nil)
	_ Container = (*Buffer)(nil)
	_ Container = (*Chat)(nil)
	_ Container = (*Notebook)(nil)
)
