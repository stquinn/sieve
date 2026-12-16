package domain

import (
	"errors"

	"sieve/store"
)

// ErrNotADocument reports a storable whose .meta type is not store.TypeDocument,
// whatever category holds it.
var ErrNotADocument = errors.New("document: storable is not a document")

// Document is a container of markdown the person writes: a buffer, or a note
// filed in the Library.
type Document interface {
	Container
	Slug() string
	Body() []byte
	SetBody(v []byte)
	// Parse is the body's blocks, in order, or why the body will not parse. A
	// document differs from a chat and a notebook here because it loads whatever
	// its body holds, a body that will not parse being opened and mended as
	// markdown, so its parse is asked for apart from its load.
	Parse() ([]SieveBlock, error)
	Meta() DocumentMeta
	Versions() []store.VersionRef
	Storable() store.MetaStorable
	// AIAbilities are the ability words of what an AI can do with the document:
	// transcribe the pages made from an image it holds.
	AIAbilities() []AbilityWord
}

// documentAIAbilities are the AI ability words of every document.
var documentAIAbilities = [...]AbilityWord{AbilityTranscribe}
