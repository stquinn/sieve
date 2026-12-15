package editor

import (
	"errors"
	"fmt"
	"maps"

	"sieve/sieve/block"
	"sieve/sieve/domain"
)

// ErrNotHeld is a container a person holds no tab of: the editor serves only
// what a tab shows.
var ErrNotHeld = errors.New("no tab holds this container open")

// Content is a held container as the editor serves it to be shown.
type Content struct {
	// Container is the container itself: uuid, kind, name and its .meta, the
	// version included. It is nil for a node that is no container.
	Container domain.Container `json:"container"`
	// Mode is wysiwyg or markdown: the container's .meta's, else its tab's.
	Mode string `json:"mode"`
	// Body is a document's serialized form as the editor holds it now, the
	// markdown surface's seed; "" for any other container.
	Body string `json:"body"`
	// Blocks are the held blocks, ids as the editor holds them; empty in
	// markdown mode.
	Blocks []block.FrontendBlock `json:"blocks"`
	// Tab is the tab's view state: its scroll and whether it is presenting.
	Tab domain.Tab `json:"tab"`
	// Abilities is what can be done with the container: inspection's and the
	// AI's, merged.
	Abilities map[string]bool `json:"abilities"`
}

// Load is container uuid as a person's tab holds it open, read and holding
// nothing more. A uuid no tab holds (ErrNotHeld), and one that names no
// container or node, are refused.
func (es *EditorService) Load(uuid string) (Content, error) {
	es.mu.RLock()
	h := es.sessions[uuid]
	es.mu.RUnlock()
	if h == nil || !h.person {
		return Content{}, fmt.Errorf("load %s: %w", uuid, ErrNotHeld)
	}
	container, err := h.s.container(es, uuid)
	if err != nil {
		return Content{}, fmt.Errorf("load %s: %w", uuid, err)
	}
	content := Content{Mode: "wysiwyg", Container: container}
	if es.state != nil {
		content.Tab, _ = es.state.LoadSession().Tab(uuid)
	}
	switch {
	case container != nil && container.Meta().Mode() != "":
		content.Mode = container.Meta().Mode()
	case content.Tab.Mode != "":
		content.Mode = content.Tab.Mode
	}
	if shadow, err := h.s.document(); err == nil {
		content.Body = shadow.ContentForSave()
	}
	if content.Mode != "markdown" {
		content.Blocks, _ = block.BlockDocToFrontendBlocks(h.s.blocks())
	}
	content.Abilities = es.abilities(uuid)
	return content, nil
}

// abilities is what can be done with uuid while it is open: with its text, and
// what an AI can do with it; nil when nothing is offered.
func (es *EditorService) abilities(uuid string) map[string]bool {
	es.mu.RLock()
	inspection := es.inspection
	es.mu.RUnlock()
	var abilities map[string]bool
	if inspection != nil {
		abilities = maps.Clone(inspection.AbilitiesOf(uuid))
	}
	for word, on := range es.AIAbilities(uuid) {
		if abilities == nil {
			abilities = map[string]bool{}
		}
		abilities[word] = on
	}
	return abilities
}
