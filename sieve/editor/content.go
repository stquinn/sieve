package editor

import (
	"fmt"
	"maps"
	"strconv"

	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/store"
)

// Content is a container as the editor serves it to be shown.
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
	// Traits is what the session holding the container open declares it is.
	Traits domain.ContainerTraits `json:"traits"`
}

// Load is container uuid as the editor holds it, whether or not a tab holds
// it: read through the session open on it, or through one opened for the read
// alone and ended once read, so that a read leaves no session and no hold
// behind. A uuid that names no container or node is refused.
func (es *EditorService) Load(uuid string) (Content, error) {
	h, _, err := es.hold(uuid, false)
	if err != nil {
		return Content{}, fmt.Errorf("load %s: %w", uuid, err)
	}
	defer es.release(h, false)
	container, err := h.s.container(es, uuid)
	if err != nil {
		return Content{}, fmt.Errorf("load %s: %w", uuid, err)
	}
	content := Content{Mode: "wysiwyg", Container: container, Traits: h.s.traits()}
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

// Restore makes version of document uuid its content again, written through
// DocumentService.ReplaceWithVersion, and returns the document as Load serves
// it. The session open on the document adopts what
// was restored, its unsaved edits dropped, and no save of the session runs
// between the write and the adoption. Any container but a document is refused
// (ErrNotDocument), and so is a version its history does not hold.
func (es *EditorService) Restore(uuid string, version int) (Content, error) {
	h, _, err := es.hold(uuid, false)
	if err != nil {
		return Content{}, fmt.Errorf("restore %s: %w", uuid, err)
	}
	defer es.release(h, false)
	shadow, err := h.s.document()
	if err != nil {
		return Content{}, fmt.Errorf("restore %s: %w", uuid, err)
	}
	err = shadow.WithFlushLock(func() error {
		doc, err := es.documents.LoadByUUID(uuid)
		if err != nil {
			return err
		}
		if _, err := es.documents.ReplaceWithVersion(doc, store.VersionRef{ID: strconv.Itoa(version)}); err != nil {
			return err
		}
		return h.s.reload(es)
	})
	if err != nil {
		return Content{}, fmt.Errorf("restore %s to version %d: %w", uuid, version, err)
	}
	return es.Load(uuid)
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
