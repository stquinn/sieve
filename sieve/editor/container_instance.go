package editor

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"sieve/sieve/block"
	"sieve/sieve/domain"
)

// ErrNotOpen reports a uuid EditorService holds no container open under.
var ErrNotOpen = errors.New("no open document")

// ErrNotDocument reports a verb that edits a document, or reads one as text,
// asked of a container open as a chat, a notebook or a node. Such a container is
// read-only from the client: its blocks change only through the service that
// owns it, and reach the open container through its functions' adopt or reload.
var ErrNotDocument = errors.New("not a document")

// personHolder is the name the person holds a container open under, from Open
// to Close.
const personHolder = "person"

// ContainerInstance is one container EditorService holds open: its shadow, who
// holds it open, what else is fixed while it is open, and the functions of its
// kind (ContainerFunctions), chosen when it opened.
//
// It is open while anyone holds it: the person, from Open to Close, and each
// piece of running work, by what it is, for as long as it runs (a verb's call;
// a block's run from its claim until its settle has landed). Every holder of a
// uuid shares the one instance; the last to let go ends it. Its holders are
// guarded by editorService.mu.
type ContainerInstance struct {
	uuid string
	// shadow is what the instance holds of the container's blocks.
	shadow containerShadow
	// jobHolder is what the jobs of its blocks run against: the shadow itself,
	// or nil for a container whose blocks have no jobs.
	jobHolder block.JobHolder
	functions ContainerFunctions
	// abilities are what an AI can do with the container, fixed when it opened;
	// nil when nothing is offered.
	abilities map[domain.AbilityWord]bool
	// reloading is held across one adoption of a notebook as stored, so that two
	// writes told at once are adopted one after the other and the later load is
	// never the older one.
	reloading sync.Mutex
	// holders is the name of each holder holding the instance open.
	holders map[string]struct{}
}

// containerShadow is what every open container's shadow answers: its blocks,
// the block holding a given one, and where its text sits.
type containerShadow interface {
	// SnapshotBlocks is the shadow's top-level blocks, as copies.
	SnapshotBlocks() []domain.SieveBlock
	// SnapshotHolder is a copy of the top-level block that is id or holds it, at
	// any depth, or false when the shadow holds neither.
	SnapshotHolder(id string) (domain.SieveBlock, bool)
	// TextPlaces is where every block of the shadow that bears text sits
	// (block.Registry.TextPlaces), read without copying its blocks.
	TextPlaces() []block.TextPlace
}

// document is the shadow a document verb works on. Any container but a
// document answers ErrNotDocument, naming its kind.
func (i *ContainerInstance) document() (*block.ShadowDocument, error) {
	if shadow, ok := i.shadow.(*block.ShadowDocument); ok {
		return shadow, nil
	}
	return nil, fmt.Errorf("uuid %q is a %s, %w", i.uuid, i.functions.kind(i), ErrNotDocument)
}

// jobs is what the jobs of the instance's blocks run against. An instance
// whose blocks have no jobs answers the error a document verb asked of it
// answers.
func (i *ContainerInstance) jobs() (block.JobHolder, error) {
	if i.jobHolder != nil {
		return i.jobHolder, nil
	}
	_, err := i.document()
	return nil, err
}

// take adds the holder name and reports whether it is a new hold: false for a
// name that holds the instance already.
func (i *ContainerInstance) take(name string) bool {
	if _, held := i.holders[name]; held {
		return false
	}
	if i.holders == nil {
		i.holders = map[string]struct{}{}
	}
	i.holders[name] = struct{}{}
	return true
}

// let gives up the hold of name and reports whether that leaves the instance
// held by nobody. A name that holds none gives up nothing, and ends nothing.
func (i *ContainerInstance) let(name string) bool {
	if _, held := i.holders[name]; !held {
		return false
	}
	delete(i.holders, name)
	return len(i.holders) == 0
}

// heldBy is the name of each holder holding the instance open, sorted.
func (i *ContainerInstance) heldBy() []string {
	return slices.Sorted(maps.Keys(i.holders))
}

// heldByPerson reports whether the person holds the instance open.
func (i *ContainerInstance) heldByPerson() bool {
	_, held := i.holders[personHolder]
	return held
}

// oneBlock is the shadow of a node open in the editor: the node's one block,
// read-only, read through the registry of the library.
type oneBlock struct {
	mu       sync.Mutex
	blk      domain.SieveBlock
	registry *block.Registry
}

func (o *oneBlock) SnapshotBlocks() []domain.SieveBlock {
	o.mu.Lock()
	defer o.mu.Unlock()
	return []domain.SieveBlock{o.blk.Clone()}
}

func (o *oneBlock) SnapshotHolder(id string) (domain.SieveBlock, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.registry.Holds(o.blk, id) {
		return domain.SieveBlock{}, false
	}
	return o.blk.Clone(), true
}

func (o *oneBlock) TextPlaces() []block.TextPlace {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.registry.TextPlaces([]domain.SieveBlock{o.blk})
}

// kind is the kind of the block held.
func (o *oneBlock) kind() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.blk.Kind
}

// set makes blk the block held.
func (o *oneBlock) set(blk domain.SieveBlock) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.blk = blk
}

// reloaded is what bringing an open container up to date with its source
// changed, for EditorService to act on.
type reloaded struct {
	// inspect is the ids of the blocks to queue for inspection again, a block
	// removed among them.
	inspect []string
	// changed is a block to tell as a change no page call made; nil when none.
	changed *domain.SieveBlock
	// gone is the container no longer there: its instance ends, whoever holds
	// it.
	gone bool
}

// aiTier tells which AI is configured; nil is none.
type aiTier func() domain.Tier

// abilities are words, each true, while an AI is configured; nil otherwise.
func (t aiTier) abilities(words []domain.AbilityWord) map[domain.AbilityWord]bool {
	if t == nil || t() == domain.TierDumb {
		return nil
	}
	out := map[domain.AbilityWord]bool{}
	for _, word := range words {
		out[word] = true
	}
	return out
}
