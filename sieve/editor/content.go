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
	// Body is the container's whole text as the editor holds it now, the
	// markdown surface's seed: a document's serialized form, a prompt's text;
	// "" for any other container.
	Body string `json:"body"`
	// Blocks are the held blocks, ids as the editor holds them; empty in
	// markdown mode.
	Blocks []block.FrontendBlock `json:"blocks"`
	// Tab is the tab's view state: its scroll and whether it is presenting.
	Tab domain.Tab `json:"tab"`
	// Abilities is what can be done with the container: inspection's and the
	// AI's, merged.
	Abilities map[domain.AbilityWord]bool `json:"abilities"`
	// Traits is what the container is (ContainerFunctions.traits).
	Traits domain.ContainerTraits `json:"traits"`
}

func (es *editorService) Load(uuid string) (Content, error) {
	holder := es.work("load")
	inst, _, err := es.hold(uuid, holder)
	if err != nil {
		return Content{}, fmt.Errorf("load %s: %w", uuid, err)
	}
	defer es.release(inst, holder)
	container, err := inst.functions.container(inst)
	if err != nil {
		return Content{}, fmt.Errorf("load %s: %w", uuid, err)
	}
	content := Content{Mode: "wysiwyg", Container: container, Traits: inst.functions.traits(inst)}
	if es.state != nil {
		content.Tab, _ = es.state.LoadSession().Tab(uuid)
	}
	switch {
	case container != nil && container.Meta().Mode() != "":
		content.Mode = container.Meta().Mode()
	case content.Tab.Mode != "":
		content.Mode = string(content.Tab.Mode)
	}
	if text, ok := inst.functions.(textFunctions); ok {
		if content.Body, err = text.text(inst); err != nil {
			return Content{}, fmt.Errorf("load %s: %w", uuid, err)
		}
	}
	if content.Mode != "markdown" {
		content.Blocks, _ = block.BlockDocToFrontendBlocks(inst.shadow.SnapshotBlocks())
	}
	content.Abilities = es.abilities(uuid)
	return content, nil
}

func (es *editorService) Restore(uuid string, version int) (Content, error) {
	holder := es.work("restore")
	inst, _, err := es.hold(uuid, holder)
	if err != nil {
		return Content{}, fmt.Errorf("restore %s: %w", uuid, err)
	}
	defer es.release(inst, holder)
	shadow, err := inst.document()
	if err != nil {
		return Content{}, fmt.Errorf("restore %s: %w", uuid, err)
	}
	var r reloaded
	err = shadow.WithFlushLock(func() error {
		doc, err := es.documents.LoadByUUID(uuid)
		if err != nil {
			return err
		}
		if _, err := es.documents.ReplaceWithVersion(doc, store.VersionRef{ID: strconv.Itoa(version)}); err != nil {
			return err
		}
		r, err = inst.functions.reload(inst)
		return err
	})
	if err != nil {
		return Content{}, fmt.Errorf("restore %s to version %d: %w", uuid, version, err)
	}
	es.takeUp(inst, r)
	return es.Load(uuid)
}

// abilities is what can be done with uuid while it is open: with its text, and
// what an AI can do with it; nil when nothing is offered.
func (es *editorService) abilities(uuid string) map[domain.AbilityWord]bool {
	es.mu.RLock()
	inspection := es.inspection
	es.mu.RUnlock()
	var abilities map[domain.AbilityWord]bool
	if inspection != nil {
		abilities = maps.Clone(inspection.AbilitiesOf(uuid))
	}
	for word, on := range es.AIAbilities(uuid) {
		if abilities == nil {
			abilities = map[domain.AbilityWord]bool{}
		}
		abilities[word] = on
	}
	return abilities
}
