package editor

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"

	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
)

// ErrNotOpen reports a uuid EditorService holds no session for.
var ErrNotOpen = errors.New("no open document")

// ErrNotDocument reports a verb that edits a document, or reads one as text, asked
// of a session open on a block container or another node. Such a session is
// read-only from the client: its block changes only through the service that owns
// it, and reaches an open session through Refresh.
var ErrNotDocument = errors.New("not a document")

// session is one container EditorService holds open. Its implementations are the
// only place the service tells a document from a block container or another node.
type session interface {
	// document is the shadow a document verb works on; a block container answers
	// ErrNotDocument.
	document() (*block.ShadowDocument, error)

	// jobs is what the jobs of the session's blocks run against. A session that
	// holds no jobs answers the error a document verb asked of it answers.
	jobs() (block.JobHolder, error)

	// admitRetry reports why the job of block id may not be run again, or nil.
	admitRetry(id string) error

	// save writes what the session holds to its store; reason names the write in
	// the log. A session that holds no jobs writes nothing.
	save(es *EditorService, reason string) error

	// blocks is what the session holds, as copies.
	blocks() []domain.SieveBlock

	// holder is a copy of the top-level block that is id or holds it, at any
	// depth, or false when the session holds neither.
	holder(id string) (domain.SieveBlock, bool)

	// textPlaces is where every block of the session that bears text sits
	// (block.Registry.TextPlaces), read without copying the session's blocks.
	textPlaces() []block.TextPlace

	// traits is what the session's container is. It is the same answer for as
	// long as the session is open.
	traits() domain.ContainerTraits

	// close ends the session. reason names the flush in the log.
	close(es *EditorService, reason string)

	// reload adopts what the session's owner now holds for it.
	reload(es *EditorService) error
}

// documentSession is a document open for editing: a ShadowDocument, flushed on
// close.
type documentSession struct {
	shadow *block.ShadowDocument
}

func (d documentSession) document() (*block.ShadowDocument, error) { return d.shadow, nil }

func (d documentSession) jobs() (block.JobHolder, error) { return d.shadow, nil }

func (d documentSession) admitRetry(string) error { return nil }

func (d documentSession) save(es *EditorService, reason string) error {
	return es.flushShadow(d.shadow, reason)
}

func (d documentSession) blocks() []domain.SieveBlock { return d.shadow.SnapshotBlocks() }

func (d documentSession) holder(id string) (domain.SieveBlock, bool) {
	return d.shadow.SnapshotHolder(id)
}

func (d documentSession) textPlaces() []block.TextPlace { return d.shadow.TextPlaces() }

func (d documentSession) traits() domain.ContainerTraits {
	return domain.ContainerTraits{HoldsText: true}
}

func (d documentSession) close(es *EditorService, reason string) {
	d.shadow.StopDebounce()
	_ = es.flushShadow(d.shadow, reason)
}

// reload replaces the shadow's content with the stored body, reparsed through the
// codec so marker ids survive. It does not flush and tells no client: the disk
// is already authoritative, and the caller decides how the client reloads.
func (d documentSession) reload(es *EditorService) error {
	doc, err := es.documents.LoadByUUID(d.shadow.UUID)
	if err != nil {
		logger.Warn("editor: reload load failed", "uuid", d.shadow.UUID, "err", err)
		return err
	}
	d.shadow.SetMarkdown(string(doc.Body()))
	logger.Info("editor: reloaded shadow from disk", "uuid", d.shadow.UUID, "bytes", len(doc.Body()))
	return nil
}

// chatSession is a chat open for asking: a ShadowChat, saved through
// ChatService when an exchange is asked, when a job is claimed or settles, and
// on close. It has no autosave.
type chatSession struct {
	shadow *block.ShadowChat
}

func (c chatSession) document() (*block.ShadowDocument, error) {
	return nil, fmt.Errorf("uuid %q is a chat, %w", c.shadow.UUID, ErrNotDocument)
}

func (c chatSession) jobs() (block.JobHolder, error) { return c.shadow, nil }

func (c chatSession) admitRetry(id string) error { return c.shadow.AdmitRetry(id) }

func (c chatSession) save(es *EditorService, reason string) error {
	return es.saveChat(c.shadow, reason)
}

func (c chatSession) blocks() []domain.SieveBlock { return c.shadow.SnapshotBlocks() }

func (c chatSession) holder(id string) (domain.SieveBlock, bool) { return c.shadow.SnapshotHolder(id) }

func (c chatSession) textPlaces() []block.TextPlace { return c.shadow.TextPlaces() }

func (c chatSession) traits() domain.ContainerTraits {
	return domain.ContainerTraits{HoldsText: true, ReadOnly: true}
}

// close saves the chat, so an answer a running job has written so far is kept.
func (c chatSession) close(es *EditorService, reason string) {
	_ = es.saveChat(c.shadow, reason)
}

// reload adopts nothing: a chat changes only through its open session.
func (c chatSession) reload(*EditorService) error { return nil }

// containerSession is a block container open for reading. A container whose
// root kind is a block.BlockParent holds that root's children as its blocks
// (block.Registry.ContainerBlocks); any other holds its root, whose id is the
// container's uuid. Closing it writes nothing.
type containerSession struct {
	mu        sync.Mutex
	container *domain.BlockContainer
	// abilities are what an AI can do with the container, fixed when it opened.
	abilities map[string]bool
}

func (c *containerSession) document() (*block.ShadowDocument, error) {
	return nil, fmt.Errorf("uuid %q is a block container, %w", c.uuid(), ErrNotDocument)
}

func (c *containerSession) jobs() (block.JobHolder, error) {
	_, err := c.document()
	return nil, err
}

func (c *containerSession) admitRetry(string) error {
	_, err := c.document()
	return err
}

func (c *containerSession) save(*EditorService, string) error { return nil }

func (c *containerSession) blocks() []domain.SieveBlock {
	c.mu.Lock()
	defer c.mu.Unlock()
	return block.GlobalRegistry().ContainerBlocks(c.container.Block())
}

func (c *containerSession) holder(id string) (domain.SieveBlock, bool) {
	registry := block.GlobalRegistry()
	for _, blk := range c.blocks() {
		if registry.Holds(blk, id) {
			return blk, true
		}
	}
	return domain.SieveBlock{}, false
}

func (c *containerSession) textPlaces() []block.TextPlace {
	return block.GlobalRegistry().TextPlaces(c.blocks())
}

// root is a copy of the container's root block.
func (c *containerSession) root() domain.SieveBlock {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.container.Block().Clone()
}

func (c *containerSession) traits() domain.ContainerTraits {
	c.mu.Lock()
	defer c.mu.Unlock()
	return domain.ContainerTraits{HoldsText: block.GlobalRegistry().KindHoldsText(c.container.Block().Kind), ReadOnly: true}
}

func (c *containerSession) close(*EditorService, string) {}

// reload reads the container again and tells the client what changed, through
// the lifecycle events a document's blocks take. A container held as its root
// raises an attrs update of that block. One held as its root's children raises
// one event for each child removed, added, moved or changed, and an attrs update
// under the container's uuid when its own attrs changed; nothing for what did
// not change. Its name is told when that changed.
func (c *containerSession) reload(es *EditorService) error {
	loaded, err := es.containers.Load(c.uuid())
	if err != nil {
		logger.Warn("editor: block container reload failed", "uuid", c.uuid(), "err", err)
		return err
	}
	registry := block.GlobalRegistry()
	was, wasRoot, wasBlocks := c.name(), c.root(), c.blocks()
	c.mu.Lock()
	c.container = loaded
	c.mu.Unlock()
	uuid, root := loaded.UUID(), loaded.Block()
	if !registry.IsContainerOfChildren(root.Kind) {
		es.pushBlockAttrs(uuid, root)
	} else {
		if own := registry.ContainerAttrs(root); own != nil && !reflect.DeepEqual(own, registry.ContainerAttrs(wasRoot)) {
			es.pushBlockAttrs(uuid, domain.SieveBlock{ID: uuid, Attrs: own})
		}
		c.raiseChanges(es, wasBlocks, c.blocks())
	}
	if now := c.name(); now != was {
		es.notifyNamed(uuid, now)
	}
	return nil
}

// raiseChanges tells the client how the blocks was became now: each removed,
// then each added at its index in now, then the order when the blocks both hold
// stand in another order, then each that both hold whose attrs changed.
func (c *containerSession) raiseChanges(es *EditorService, was, now []domain.SieveBlock) {
	uuid := c.uuid()
	before := make(map[string]domain.SieveBlock, len(was))
	for _, blk := range was {
		before[blk.ID] = blk
	}
	after := make(map[string]bool, len(now))
	for _, blk := range now {
		after[blk.ID] = true
	}
	var kept []string
	for _, blk := range was {
		if after[blk.ID] {
			kept = append(kept, blk.ID)
		} else {
			es.notifyBlockRemoved(uuid, blk.ID)
		}
	}
	var keptNow []string
	for i, blk := range now {
		if _, held := before[blk.ID]; held {
			keptNow = append(keptNow, blk.ID)
		} else {
			es.notifyBlockCreated(uuid, blk, i)
		}
	}
	if !slices.Equal(kept, keptNow) {
		order := make([]string, len(now))
		for i, blk := range now {
			order[i] = blk.ID
		}
		es.notifyOrderChanged(uuid, order)
	}
	for _, blk := range now {
		if old, held := before[blk.ID]; held && !reflect.DeepEqual(old.Attrs, blk.Attrs) {
			es.notifyBlockUpdated(uuid, blk)
		}
	}
}

// name is what the container is called (block.Registry.ContainerName).
func (c *containerSession) name() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return block.GlobalRegistry().ContainerName(c.container.Block(), c.container.Storable().Meta())
}

func (c *containerSession) version() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.container.Version()
}

func (c *containerSession) uuid() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.container.UUID()
}

// nodeSession is a node the Router resolves that is neither a document nor a
// stored block container, open for reading: its one block, built from the node's
// descriptor, whose id is the node's. Closing it writes nothing.
type nodeSession struct {
	mu  sync.Mutex
	blk domain.SieveBlock
}

func (n *nodeSession) document() (*block.ShadowDocument, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return nil, fmt.Errorf("uuid %q is a %s node, %w", n.blk.ID, n.blk.Kind, ErrNotDocument)
}

func (n *nodeSession) jobs() (block.JobHolder, error) {
	_, err := n.document()
	return nil, err
}

func (n *nodeSession) admitRetry(string) error {
	_, err := n.document()
	return err
}

func (n *nodeSession) save(*EditorService, string) error { return nil }

func (n *nodeSession) blocks() []domain.SieveBlock {
	n.mu.Lock()
	defer n.mu.Unlock()
	return []domain.SieveBlock{n.blk.Clone()}
}

func (n *nodeSession) holder(id string) (domain.SieveBlock, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	blk := n.blk
	if !block.GlobalRegistry().Holds(blk, id) {
		return domain.SieveBlock{}, false
	}
	return blk.Clone(), true
}

func (n *nodeSession) textPlaces() []block.TextPlace {
	n.mu.Lock()
	defer n.mu.Unlock()
	return block.GlobalRegistry().TextPlaces([]domain.SieveBlock{n.blk})
}

func (n *nodeSession) traits() domain.ContainerTraits {
	n.mu.Lock()
	defer n.mu.Unlock()
	return domain.ContainerTraits{HoldsText: block.GlobalRegistry().KindHoldsText(n.blk.Kind), ReadOnly: true}
}

func (n *nodeSession) close(*EditorService, string) {}

// reload resolves the node again and pushes its block's attrs to the client as a
// block attr update. A node that no longer resolves closes the session.
func (n *nodeSession) reload(es *EditorService) error {
	n.mu.Lock()
	uuid := n.blk.ID
	n.mu.Unlock()
	node, err := es.resolveNode(uuid)
	if errors.Is(err, domain.ErrNodeNotFound) {
		logger.Info("editor: an open node no longer resolves", "uuid", uuid)
		es.Close(uuid)
		return nil
	}
	if err != nil {
		return err
	}
	blk := node.Block()
	n.mu.Lock()
	n.blk = blk
	n.mu.Unlock()
	es.pushBlockAttrs(uuid, blk)
	return nil
}
