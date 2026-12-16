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

// Pasted is what a paste or a placement did: its outcome, and the changes it
// made to the container's blocks, none unless the outcome is a block.
type Pasted struct {
	Result  block.PasteResult `json:"result"`
	Changes Changes           `json:"changes"`
}

// TextReplaced is what a text replace did: the block it corrected, or the
// refusal of an anchor that no longer names the text it was read against, which
// leaves the block as it was.
type TextReplaced struct {
	// Refused is domain.RefusalStale for an edit refused as stale; the zero
	// Refusal when the edit was made.
	Refused domain.Refusal `json:"refused,omitempty"`
	// Changes is the block corrected, as a replacement of itself; none when the
	// edit was refused.
	Changes Changes `json:"changes"`
}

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

// BlockEvents hears each BlockChanged. The editor tells it only of the active
// container (EditorService.ActiveContainer).
type BlockEvents interface {
	BlockChanged(e BlockChanged)
}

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

// MarksEvents hears each Marks the inspection engine finds.
type MarksEvents interface {
	Marks(m Marks)
}

// ContainerUpdated is what a stored container is now, as EditorService tells
// every view of it: the container whole, what changed about it, and whether a
// save is owed it. A holder replaces what it has with it, so a .meta key it
// leaves out is one the container no longer holds.
type ContainerUpdated struct {
	domain.ContainerReport
	// Change is what changed about the container, and is how a listener
	// decides whether the update concerns it; it is never where the container's
	// state is read from.
	Change domain.ContainerChange `json:"change"`
	// Edited is whether the session holding the container open has content no
	// save has written, whatever the update was told for.
	Edited bool `json:"edited"`
	// Created is true on the write that made the container.
	Created bool `json:"created,omitempty"`
}

// ContainerDeleted is a container gone: its uuid and the kind it was.
type ContainerDeleted struct {
	UUID string               `json:"uuid"`
	Kind domain.ContainerKind `json:"kind"`
}

// ContainerEvents hears what EditorService tells every view of a stored
// container: each change its service told, once the session holding it open
// has taken the change in, and each change of an open container's save state.
type ContainerEvents interface {
	ContainerUpdated(u ContainerUpdated)
	// ContainerDeleted is told as a ContainerDeleted of uuid and kind.
	ContainerDeleted(uuid string, kind domain.ContainerKind)
}
