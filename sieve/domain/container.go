package domain

import (
	"encoding/json"
	"errors"
	"maps"

	"sieve/store"
)

// ErrNotContainer reports a uuid that names no container: nothing at all, or a
// storable that is neither a document, a chat nor a notebook.
var ErrNotContainer = errors.New("container: uuid names no container")

// ContainerKind is a container's noun, as a search hit, a resolved node, a
// session tab and the wire report it: KindNote, KindBuffer, ChatKind or
// NotebookKind for a stored container, and the kind of anything else a tab
// shows (TabKindPrompt, KindLive). Its string is the value stored and
// sent wherever a kind is a plain string.
type ContainerKind string

const (
	// KindBuffer is a document in the WorkingCopy category.
	KindBuffer ContainerKind = "buffer"
	// KindNote is a document filed in the Library category.
	KindNote ContainerKind = "note"
	// ChatKind is a chat's kind.
	ChatKind ContainerKind = "chat"
	// NotebookKind is a notebook's kind, which its content file's kind line also
	// names.
	NotebookKind ContainerKind = "digital-note"
	// TabKindPrompt is the kind of a tab showing a prompt.
	TabKindPrompt ContainerKind = "prompt"
	// KindLive is the kind of the Live view, which mirrors the page a tablet
	// is writing.
	KindLive ContainerKind = "ink-live"
)

// StoredContainer is a storable read as the container it stores, off its
// type and category alone: its body is not parsed.
type StoredContainer struct {
	Storable store.MetaStorable
}

// Kind is the kind of the container stored: a document's by the category it
// is in, ChatKind or NotebookKind; "" for a storable that is no container.
func (s StoredContainer) Kind() ContainerKind {
	switch s.Storable.Type() {
	case store.TypeDocument:
		switch s.Storable.Category().Key {
		case LibraryCategory.Key:
			return KindNote
		case WorkingCopy.Key:
			return KindBuffer
		}
	case store.TypeChat:
		return ChatKind
	case store.TypeNotebook:
		return NotebookKind
	}
	return ""
}

// ContainerChange is what changed about a container that a change to it is
// announced for. It is how a listener decides whether the announcement concerns
// it; what the container now is, is read from the container, never from this.
type ContainerChange string

const (
	// ChangeContent is the container's content having changed. For a container
	// the page edits, it is an edit changing whether a save is owed it: one comes
	// to be owed, or the edits are taken back to what is stored. For one the page
	// only shows, it is its content being written, told before the ChangeState of
	// that write.
	ChangeContent ContainerChange = "content"
	// ChangeState is the container's saved state: its content was written, or a
	// save it was owed found nothing to write.
	ChangeState ContainerChange = "state"
	// ChangeMeta is the container's .meta alone: it was made or renamed, or what
	// it is about or its facts were written.
	ChangeMeta ContainerChange = "meta"
	// ChangeLocation is where the container is kept: it was filed or moved.
	ChangeLocation ContainerChange = "location"
)

// IsDocument reports whether k names a document kind.
func (k ContainerKind) IsDocument() bool { return k == KindNote || k == KindBuffer }

// FilingStatus is whether a container is shown as filed in the Library.
type FilingStatus string

const (
	// StatusFiled is a note, which lives in the Library.
	StatusFiled FilingStatus = "filed"
	// StatusUnfiled is anything else.
	StatusUnfiled FilingStatus = "unfiled"
)

// FiledStatus maps the kind to the tab/meta presentation status: a Note lives in
// the Library (filed), everything else is an unfiled working copy. This is the
// single owner of the filed/unfiled mapping — tab and note handlers derive their
// display status from it rather than each re-deriving the string inline.
func (k ContainerKind) FiledStatus() FilingStatus {
	if k == KindNote {
		return StatusFiled
	}
	return StatusUnfiled
}

// Container is what every container answers, whatever it holds and however it is
// stored: its identity, its kind, what it is called and what it is about, its
// .meta, the blocks it holds in order, the files kept beside it, and the store's
// version of its last save.
type Container interface {
	// UUID is the container's identity, the container of every address into it.
	UUID() string

	// Kind is the container's noun.
	Kind() ContainerKind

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

// ContainerReport is a container as it is reported whole wherever one is: its
// uuid, its kind, what it is called and its whole .meta, the store's own keys
// included, as strings. It carries none of the container's content. Every
// container marshals to JSON as its report.
type ContainerReport struct {
	UUID string            `json:"uuid"`
	Kind ContainerKind     `json:"kind"`
	Name string            `json:"name"`
	Meta map[string]string `json:"meta"`
}

// NewContainerReport is c's report, its .meta a copy.
func NewContainerReport(c Container) ContainerReport {
	return ContainerReport{UUID: c.UUID(), Kind: c.Kind(), Name: c.Name(), Meta: maps.Clone(c.Meta().All())}
}

// MarshalJSON writes the note as its ContainerReport.
func (n *Note) MarshalJSON() ([]byte, error) { return json.Marshal(NewContainerReport(n)) }

// MarshalJSON writes the buffer as its ContainerReport.
func (b *Buffer) MarshalJSON() ([]byte, error) { return json.Marshal(NewContainerReport(b)) }

// MarshalJSON writes the chat as its ContainerReport.
func (c *Chat) MarshalJSON() ([]byte, error) { return json.Marshal(NewContainerReport(c)) }

// MarshalJSON writes the notebook as its ContainerReport.
func (n *Notebook) MarshalJSON() ([]byte, error) { return json.Marshal(NewContainerReport(n)) }
