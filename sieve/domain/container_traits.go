package domain

// AbilityWord is what a load answer's abilities may say can be done with a
// container's text; an absent word is false. The feature words are ability
// words too (AbilityFind, AbilitySpellCheck): an inspector's own run is governed
// by the ability named after its feature.
type AbilityWord string

const (
	// AbilityFind is the find feature's own run (FeatureFind).
	AbilityFind AbilityWord = "find"
	// AbilitySpellCheck is the spelling feature's own run (FeatureSpellCheck).
	AbilitySpellCheck AbilityWord = "spell-check"
	// AbilityReplace is the ability to rewrite matches of a search in a
	// container's text.
	AbilityReplace AbilityWord = "replace"
	// AbilityTranscribe and AbilityDescribe are what an AI can do with a
	// container that offers them (Notebook.AIAbilities, Document.AIAbilities):
	// transcribe its pages, and name and summarise it. They are offered only
	// while an AI is configured.
	AbilityTranscribe AbilityWord = "transcribe"
	AbilityDescribe   AbilityWord = "describe"
)

// ContainerTraits is what a container is, as far as a text service and the page
// showing it need to know. A container's traits are declared by its kind
// (editor.ContainerFunctions) and do not change while it is open.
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
	Name          AbilityWord // the word the wire carries
	NeedsWritable bool        // it is meaningful only where the text can be written
}

// Offers reports whether a container with these traits can offer a.
func (t ContainerTraits) Offers(a Ability) bool {
	return t.HoldsText && !(a.NeedsWritable && t.ReadOnly)
}

// BlockMarks is one feature's whole mark set for one block: a top-level block,
// or a child of one. An empty Marks clears what was held for that block.
type BlockMarks struct {
	BlockID string     `json:"blockId"`
	Marks   []TextMark `json:"marks"`
}
