package editor

import (
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/fencedblock"
)

// ChangeKind is what one Change did to a container's blocks.
type ChangeKind string

const (
	// ChangeInserted is a block placed at Index, or, for an id the container
	// already holds, that block taking the kind and attrs Block carries.
	ChangeInserted ChangeKind = "inserted"
	// ChangeUpdated is a top-level block whose attrs changed, carried whole.
	ChangeUpdated ChangeKind = "updated"
	// ChangeReplaced is Block put in the slot of the block Replaces names, which
	// is Block's own id when the block keeps its identity.
	ChangeReplaced ChangeKind = "replaced"
	// ChangeRemoved is the block ID names gone from the container.
	ChangeRemoved ChangeKind = "removed"
	// ChangeOrder is the container's top-level blocks now in Order.
	ChangeOrder ChangeKind = "order"
)

// Change is one change a page call made to a container's blocks, in the shape
// the page's model of the container folds. Block is always the top-level block
// as it stands after the call, whole: a change to a block held inside another
// is told as the block holding it.
type Change struct {
	Kind ChangeKind `json:"kind"`
	// Block is the block inserted, updated or replaced; nil for a removal and a
	// reorder.
	Block *block.FrontendBlock `json:"block,omitempty"`
	// Markdown is Block in its serialized form, as the markdown surface shows
	// it; "" when its kind has none.
	Markdown string `json:"markdown,omitempty"`
	// Index is where an inserted block stands among the top-level blocks.
	Index int `json:"index"`
	// Replaces is the id of the block a replaced Block took the slot of.
	Replaces string `json:"replaces,omitempty"`
	// ID is the id of the block removed.
	ID string `json:"id,omitempty"`
	// Order is every top-level block's id in the order the container now holds
	// them.
	Order []string `json:"order,omitempty"`
}

// rawYaml is the attrs of the block c carries as fenced YAML.
func (c Change) rawYaml() (string, error) {
	return fencedblock.SerializeYaml[map[string]interface{}](c.Block.Attrs)
}

// Changes are the changes one page call made, in the order it made them.
type Changes []Change

// Changed is what a page call did to a container's blocks: the changes it
// made, in order. Every answer of a PageEditor verb that changes blocks is or
// embeds it, and the page applies its Changes to its model of the container
// the call named.
type Changed struct {
	Changes Changes `json:"changes"`
}

// Pasted is what a paste or a placement did: its outcome, and the changes it
// made to the container's blocks, none unless the outcome is a block.
type Pasted struct {
	Result block.PasteResult `json:"result"`
	Changed
}

// TextReplaced is what a text replace did: the block it corrected, or the
// refusal of an anchor that no longer names the text it was read against, which
// leaves the block as it was.
type TextReplaced struct {
	// Refused is domain.RefusalStale for an edit refused as stale; the zero
	// Refusal when the edit was made.
	Refused domain.Refusal `json:"refused,omitempty"`
	// Changed is the block corrected, as a replacement of itself; no change
	// when the edit was refused.
	Changed
}

// The events the editor publishes.
const (
	EventBlockChanged domain.EventName = "editor:block-changed"
	EventMarks        domain.EventName = "editor:marks"
	// EventDocumentSaveState is what the page hears of whether an open document is
	// dirty.
	EventDocumentSaveState domain.EventName = "document:save-state"
	// EventContainerUpdated and EventContainerDeleted are what the page hears
	// of a stored container.
	EventContainerUpdated domain.EventName = "container:updated"
	EventContainerDeleted domain.EventName = "container:deleted"
)

// ContainerUpdated is what a stored container now is, as EditorService tells
// the page each write its service made (services.ContainerWritten): the
// container whole and what changed about it. A holder replaces what it has
// with it, so a .meta key it leaves out is one the container no longer holds.
type ContainerUpdated struct {
	domain.ContainerReport
	// Change is what changed about the container, and is how a hearer decides
	// whether the update concerns it; it is never where the container's state is
	// read from.
	Change domain.ContainerChange `json:"change"`
	// Created is true on the write that made the container.
	Created bool `json:"created,omitempty"`
}

func (ContainerUpdated) EventName() domain.EventName { return EventContainerUpdated }

// ContainerDeleted is a stored container gone: its uuid and the kind it was.
type ContainerDeleted struct {
	UUID string               `json:"uuid"`
	Kind domain.ContainerKind `json:"kind"`
}

func (ContainerDeleted) EventName() domain.EventName { return EventContainerDeleted }

// BlockChanged is a change to a block of the active container that no page
// call made: a job updating its block, replacing it with its result, or an
// answer growing inside it. Block is the top-level block whole, so a change the
// page misses is made good by the next.
type BlockChanged struct {
	UUID  string              `json:"uuid"`
	Block block.FrontendBlock `json:"block"`
	// Replaces is the id of the block Block took the slot of; "" when Block
	// keeps its own.
	Replaces string `json:"replaces,omitempty"`
}

func (BlockChanged) EventName() domain.EventName { return EventBlockChanged }

// Marks is one feature's marks for the active container. When Complete, Blocks
// is the feature's whole result for the container, in reading order, replacing
// everything held for the feature; otherwise each block's marks replace what
// is held for that feature and block alone, and an empty list clears them.
type Marks struct {
	UUID     string              `json:"uuid"`
	Feature  domain.Feature      `json:"feature"`
	Complete bool                `json:"complete"`
	Blocks   []domain.BlockMarks `json:"blocks"`
}

func (Marks) EventName() domain.EventName { return EventMarks }

// DocumentSaveState is whether the document open under UUID is dirty: whether it
// holds content no save has written (block.ShadowDocument.Dirty). A document's
// functions publish it each time that answer changes, and for every dirty
// document when the page begins to listen (EditorService.TellDirty). No other
// container is ever dirty.
type DocumentSaveState struct {
	UUID  string `json:"uuid"`
	Dirty bool   `json:"dirty"`
}

func (DocumentSaveState) EventName() domain.EventName { return EventDocumentSaveState }

// ChatAnswered is the job of an exchange of chat UUID, or of a block in its
// answer, having ended, in success or not, and the chat as it then stood saved.
// It is published once per job whose settle was saved, after the save; a job
// whose settle could not be saved publishes none. Only Go hears it.
type ChatAnswered struct {
	UUID string
}

func (ChatAnswered) EventName() domain.EventName { return "" }

// ModeChanged is the open document UUID switched to be shown in Mode
// (EditorService.EnterMarkdown, EditorService.EnterWysiwyg). Only Go hears it.
type ModeChanged struct {
	UUID string
	Mode domain.EditorMode
}

func (ModeChanged) EventName() domain.EventName { return "" }

// FocusChanged is the open document the user is reading: UUID, or "" when the
// focused document has gone away and nothing has taken its place. It is a cue
// for whoever derives something from the document a reader is looking at, and
// never a request to change it. Only Go hears it.
type FocusChanged struct {
	UUID string
}

func (FocusChanged) EventName() domain.EventName { return "" }
