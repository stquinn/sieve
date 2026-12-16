package domain

import (
	"maps"
	"sieve/logger"
	"sieve/store"
)

// Note is a filed document in the Library category.
// It wraps a MetaStorable returned by the Store — never constructed directly.
// The business type (Note vs Buffer) is the authoritative signal for filed
// status; the status frontmatter field is a pass-through for external editors.
type Note struct {
	s     store.MetaStorable
	parse func(body string) ([]SieveBlock, error)
	slug  string // key-derived short identifier, e.g. "my-note"
	kind  ContainerKind
}

// NewNote constructs a Note over s and derives the slug once from the Store key.
// parse reads a document's body into its blocks, in order, as a pure parse that
// mints and migrates nothing; Blocks answers through it.
func NewNote(s store.MetaStorable, parse func(body string) ([]SieveBlock, error)) *Note {
	return &Note{
		s:     s,
		parse: parse,
		slug:  NewDocumentMeta(s.Meta(), s.SetMeta).DisplayName(),
		kind:  KindNote,
	}
}

// Slug returns the key-derived short identifier without extension, e.g. "my-note".
// Derived once at construction — use for tab labels and sidebar display.
func (n *Note) Slug() string { return n.slug }

// AIAbilities are a document's (Document.AIAbilities).
func (n *Note) AIAbilities() []AbilityWord { return documentAIAbilities[:] }

// UUID returns the frontmatter uuid field, which is the stable identity of
// this document across renames, moves, and history. Falls back to the Store
// key if the uuid field is absent (should not happen in practice).
func (n *Note) UUID() string {
	if u := n.s.Meta()["uuid"]; u != "" {
		return u
	}
	return n.s.Key()
}

// Body returns the pure markdown content with frontmatter stripped.
func (n *Note) Body() []byte { return n.s.Body() }

// SetBody replaces the body content. The change is local until NoteService.Save
// is called.
func (n *Note) SetBody(v []byte) { n.s.SetBody(v) }

// Meta is the document's .meta, over a copy: setting it changes nothing the
// document holds. A document's .meta is written only by DocumentService's verbs.
func (n *Note) Meta() DocumentMeta {
	return NewDocumentMeta(maps.Clone(n.s.Meta()), func(map[string]string) {})
}

// Versions returns lightweight history refs ordered newest-first. Fetch a
// snapshot with NoteService.RetrieveVersion.
func (n *Note) Versions() []store.VersionRef { return n.s.Versions() }

// Storable returns the underlying MetaStorable for direct Store operations.
func (n *Note) Storable() store.MetaStorable { return n.s }

// Kind is the document's kind, KindNote.
func (n *Note) Kind() ContainerKind { return n.kind }

// Name is the display name its .meta holds; "" when it holds none.
func (n *Note) Name() string { return n.Meta().DisplayName() }

// Summary is the summary its .meta holds; "" when it holds none.
func (n *Note) Summary() string {
	if summary := n.Meta().Summary(); summary != nil {
		return *summary
	}
	return ""
}

// Parse is its body's blocks, in order, parsed afresh on every call, or why the
// body will not parse.
func (n *Note) Parse() ([]SieveBlock, error) { return n.parse(string(n.Body())) }

// Blocks are Parse's blocks. A body that will not parse holds no blocks: the
// failure is logged and Blocks is empty. A caller that must tell a document with
// no blocks from one that cannot be read asks Parse.
func (n *Note) Blocks() []SieveBlock {
	blocks, err := n.Parse()
	if err != nil {
		logger.Warn("document: a body that will not parse holds no blocks", "uuid", n.UUID(), "err", err)
		return nil
	}
	return blocks
}

// Assets lists the files kept beside the document.
func (n *Note) Assets() []store.Storable { return n.s.Owns() }

// Version is the store's version of the document's last save.
func (n *Note) Version() int { return n.Meta().Version() }
