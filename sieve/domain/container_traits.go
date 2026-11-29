package domain

// AbilityReplace is the ability to rewrite matches of a search in a container's
// text. The other ability words are the feature words (FeatureFind,
// FeatureSpellCheck): an inspector's own run is governed by the ability named
// after its feature.
const AbilityReplace = "replace"

// ContainerTraits is what a container is, as far as a text service needs to
// know. A container's traits are declared by the type of session holding it open
// and do not change while it is open.
type ContainerTraits struct {
	HoldsText bool // it can hold blocks whose text can be read
	ReadOnly  bool // nothing a client sends can change that text
}

// Ability is one thing that can be done with a container's text, and what doing
// it requires of the container.
type Ability struct {
	Name          string // the word the wire carries
	NeedsWritable bool   // it is meaningful only where the text can be written
}

// Offers reports whether a container with these traits can offer a.
func (t ContainerTraits) Offers(a Ability) bool {
	return t.HoldsText && !(a.NeedsWritable && t.ReadOnly)
}

// BlockMarks is one feature's whole mark set for one block: a top-level block,
// or a child of one. An empty Marks clears what was held for that block.
type BlockMarks struct {
	BlockID string
	Marks   []TextMark
}
