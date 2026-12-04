package domain

import "sieve/store"

// Container is what every container answers, whatever it holds and however it is
// stored: its identity, its kind, what it is called and what it is about, the
// blocks it holds in order, the files kept beside it, and the store's version of
// its last save.
type Container interface {
	// UUID is the container's identity, the container of every address into it.
	UUID() string

	// Kind is the container's noun, as a search hit and a resolved node report it.
	Kind() string

	// Name is what the container is called wherever it is shown; never "".
	Name() string

	// Summary is what the container is about, in a sentence or two; "" when
	// nothing has said.
	Summary() string

	// Blocks are the blocks the container holds, in its order. The slice is a
	// copy; whether the blocks share their attrs with the container is the
	// container's to say.
	Blocks() []SieveBlock

	// Assets are the files kept beside the container.
	Assets() []store.Storable

	// Version is the store's version of the container's last save.
	Version() int
}

var _ Container = (*Notebook)(nil)
