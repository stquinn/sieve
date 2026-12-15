package domain

// AbilityReplace is the ability to rewrite matches of a search in a container's
// text. The other ability words are the feature words (FeatureFind,
// FeatureSpellCheck): an inspector's own run is governed by the ability named
// after its feature.
const AbilityReplace = "replace"

// AbilityTranscribe and AbilityDescribe are what an AI can do with a container
// that offers them (Notebook.AIAbilities, Document.AIAbilities): transcribe its pages, and
// name and summarise it. They are offered only while an AI is configured.
const (
	AbilityTranscribe = "transcribe"
	AbilityDescribe   = "describe"
)

// ContainerTraits is what a container is, as far as a text service and the page
// showing it need to know. A container's traits are declared by the type of
// session holding it open and do not change while it is open.
type ContainerTraits struct {
	HoldsText bool `json:"holdsText"` // it can hold blocks whose text can be read
	ReadOnly  bool `json:"readOnly"`  // nothing a client sends can change that text
	// ReloadOnContentChange is that the page's open view of the container is
	// read again whenever the container's content changes: the page holds
	// nothing of its own in it to lose.
	ReloadOnContentChange bool `json:"reloadOnContentChange"`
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
