package editor

import (
	"errors"
	"fmt"
	"maps"
	"sync"

	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
)

// ErrNotOpen reports a uuid EditorService holds no session for.
var ErrNotOpen = errors.New("no open document")

// ErrNotDocument reports a verb that edits a document, or reads one as text, asked
// of a session open on a chat, a notebook or another node. Such a session is
// read-only from the client: its block changes only through the service that owns
// it, and reaches an open session through adopt, or, for a node, Refresh.
var ErrNotDocument = errors.New("not a document")

// session is one container EditorService holds open. Its implementations are the
// only place the service tells a document from a chat, a notebook or another node.
type session interface {
	// document is the shadow a document verb works on; any other container
	// answers ErrNotDocument.
	document() (*block.ShadowDocument, error)

	// jobs is what the jobs of the session's blocks run against. A session that
	// holds no jobs answers the error a document verb asked of it answers.
	jobs() (block.JobHolder, error)

	// admitRetry reports why the job of block id may not be run again, or nil.
	admitRetry(id string) error

	// claimed is the ids of the top-level blocks a claim of the run of block id
	// changed: id alone, but for what a chat folded into the run.
	claimed(id string) []string

	// settled follows a run in the session settling, its settle saved.
	settled(es *editorService)

	// updateJobs brings the jobs of the session's blocks up to date
	// (editorService.updateJobs), taking a block as stuck by the session's own
	// rule.
	updateJobs(es *editorService)

	// save writes what the session holds to its store; reason names the write in
	// the log. A session that holds no jobs writes nothing; a notebook's writes
	// only what its pages' jobs changed.
	save(es *editorService, reason string) error

	// owesSave reports whether the session holds content of its container that
	// no save has written.
	owesSave() bool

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

	// containerKind is the kind of the session's container
	// (domain.Container.Kind), or a node's kind.
	containerKind(es *editorService) string

	// name is what the session's container is called (domain.Container.Name);
	// "" for a node, which is no container.
	name(es *editorService) string

	// version is the store's version of the session's container's last save,
	// and false when the session keeps none.
	version(es *editorService) (int, bool)

	// container is the session's container, uuid, as stored now; nil with no
	// error for a node, which is no container.
	container(es *editorService, uuid string) (domain.Container, error)

	// meta is the session's container's .meta (domain.Container.Meta), as a
	// copy; nil for a node, which is no container, and for a container that no
	// longer loads.
	meta(es *editorService) map[string]string

	// close ends the session. reason names the flush in the log.
	close(es *editorService, reason string)

	// remove makes remove, the removal of the session's container, while no
	// save of the session runs, and returns what it returns. Once it has
	// succeeded the session writes nothing more; when it fails the session is
	// as it was.
	remove(remove func() error) error

	// reload adopts what the session's owner now holds for it.
	reload(es *editorService) error

	// adopt brings the session up to date with a write its container's service
	// told, and reports whether the session took anything from it. A session
	// whose content is its own to tell, a document's and a chat's, takes
	// nothing.
	adopt(es *editorService) bool
}

// documentSession is a document open for editing: a ShadowDocument, flushed on
// close.
type documentSession struct {
	shadow *block.ShadowDocument
	// abilities are what an AI can do with the document, fixed when it opened (editorService.AIAbilities).
	abilities map[string]bool
}

func (d documentSession) document() (*block.ShadowDocument, error) { return d.shadow, nil }

func (d documentSession) jobs() (block.JobHolder, error) { return d.shadow, nil }

func (d documentSession) admitRetry(string) error { return nil }

func (d documentSession) claimed(id string) []string { return []string{id} }

func (d documentSession) settled(*editorService) {}

// updateJobs takes a block as stuck once it has been DISPATCHED for
// dispatchedStuckThreshold.
func (d documentSession) updateJobs(es *editorService) {
	es.updateJobs(d.shadow.UUID, d.shadow, dispatchedStuckThreshold)
}

func (d documentSession) save(es *editorService, reason string) error {
	return es.flushShadow(d.shadow, reason)
}

func (d documentSession) owesSave() bool { return d.shadow.OwesSave() }

func (d documentSession) blocks() []domain.SieveBlock { return d.shadow.SnapshotBlocks() }

func (d documentSession) holder(id string) (domain.SieveBlock, bool) {
	return d.shadow.SnapshotHolder(id)
}

func (d documentSession) textPlaces() []block.TextPlace { return d.shadow.TextPlaces() }

func (d documentSession) traits() domain.ContainerTraits {
	return domain.ContainerTraits{HoldsText: true}
}

// containerKind, name and version answer the document as stored now; "", ""
// and false when it no longer loads.
func (d documentSession) containerKind(es *editorService) string {
	if doc, ok := d.stored(es); ok {
		return string(doc.Kind())
	}
	return ""
}

func (d documentSession) name(es *editorService) string {
	if doc, ok := d.stored(es); ok {
		return doc.Name()
	}
	return ""
}

func (d documentSession) version(es *editorService) (int, bool) {
	if doc, ok := d.stored(es); ok {
		return doc.Version(), true
	}
	return 0, false
}

func (d documentSession) container(es *editorService, uuid string) (domain.Container, error) {
	return es.stored(uuid)
}

func (d documentSession) meta(es *editorService) map[string]string {
	if doc, ok := d.stored(es); ok {
		return maps.Clone(doc.Meta().All())
	}
	return nil
}

// stored is the document as stored now, and false when it does not load.
func (d documentSession) stored(es *editorService) (domain.Document, bool) {
	doc, err := es.documents.LoadByUUID(d.shadow.UUID)
	return doc, err == nil
}

func (d documentSession) close(es *editorService, reason string) {
	d.shadow.StopDebounce()
	_ = es.flushShadow(d.shadow, reason)
}

// remove runs remove under the shadow's flush lock, and on success stops its
// autosave.
func (d documentSession) remove(remove func() error) error {
	return d.shadow.WithFlushLock(func() error {
		if err := remove(); err != nil {
			return err
		}
		d.shadow.StopDebounce()
		return nil
	})
}

// reload replaces the shadow's content with the stored body, reparsed through the
// codec so marker ids survive. It does not flush and tells no client: the disk
// is already authoritative, and the caller decides how the client reloads.
func (d documentSession) reload(es *editorService) error {
	doc, err := es.documents.LoadByUUID(d.shadow.UUID)
	if err != nil {
		logger.Warn("editor: reload load failed", "uuid", d.shadow.UUID, "err", err)
		return err
	}
	d.shadow.StoredAs(doc.Meta().ContentHash())
	d.shadow.SetMarkdown(string(doc.Body()))
	logger.Info("editor: reloaded shadow from disk", "uuid", d.shadow.UUID, "bytes", len(doc.Body()))
	return nil
}

func (d documentSession) adopt(*editorService) bool { return false }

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

// claimed is the exchanges the run of id answers (ShadowChat.Batch).
func (c chatSession) claimed(id string) []string {
	if batch := c.shadow.Batch(id); len(batch) > 0 {
		return batch
	}
	return []string{id}
}

// settled tells who hears a chat answered, and dispatches what was asked while
// the run went, as one run: the settled run has freed the chat.
func (c chatSession) settled(es *editorService) {
	es.notifyChatAnswered(c.shadow.UUID)
	c.dispatchNext(es)
}

// updateJobs takes a block left DISPATCHED with no run behind it as stuck,
// whatever its age: a chat runs one answer at a time, so a stuck exchange would
// hold every later question. Of the exchanges then PENDING, the first is
// dispatched with those queued after it (ShadowChat.TryDispatch).
func (c chatSession) updateJobs(es *editorService) {
	es.updateJobs(c.shadow.UUID, c.shadow, 0)
}

// dispatchNext dispatches the exchange next in line (ShadowChat.NextQueued).
func (c chatSession) dispatchNext(es *editorService) {
	if next, ok := c.shadow.NextQueued(); ok {
		es.DispatchJobIfNeeded(c.shadow.UUID, next)
	}
}

func (c chatSession) save(es *editorService, reason string) error {
	return es.saveChat(c.shadow, reason)
}

// owesSave is false: the session writes each change as it is made.
func (c chatSession) owesSave() bool { return false }

func (c chatSession) blocks() []domain.SieveBlock { return c.shadow.SnapshotBlocks() }

func (c chatSession) holder(id string) (domain.SieveBlock, bool) { return c.shadow.SnapshotHolder(id) }

func (c chatSession) textPlaces() []block.TextPlace { return c.shadow.TextPlaces() }

func (c chatSession) traits() domain.ContainerTraits {
	return domain.ContainerTraits{HoldsText: true, ReadOnly: true}
}

func (c chatSession) containerKind(*editorService) string { return string(domain.ChatKind) }

// name is the chat's name as stored now; "" when it no longer loads.
func (c chatSession) name(es *editorService) string {
	if chat, ok := c.stored(es); ok {
		return chat.Name()
	}
	return ""
}

func (c chatSession) container(es *editorService, uuid string) (domain.Container, error) {
	return es.stored(uuid)
}

func (c chatSession) meta(es *editorService) map[string]string {
	if chat, ok := c.stored(es); ok {
		return chat.Meta().All()
	}
	return nil
}

// stored is the chat as stored now, and false when it does not load.
func (c chatSession) stored(es *editorService) (*domain.Chat, bool) {
	es.mu.RLock()
	chats := es.chats
	es.mu.RUnlock()
	if chats == nil {
		return nil, false
	}
	chat, err := chats.Load(c.shadow.UUID)
	return chat, err == nil
}

// version is false: the session holds the chat's exchanges, not its version.
func (c chatSession) version(*editorService) (int, bool) { return 0, false }

// close saves the chat, so an answer a running job has written so far is kept.
func (c chatSession) close(es *editorService, reason string) {
	_ = es.saveChat(c.shadow, reason)
}

// remove runs remove under the shadow's save lock.
func (c chatSession) remove(remove func() error) error { return c.shadow.WithSaveLock(remove) }

// reload adopts nothing: a chat changes only through its open session.
func (c chatSession) reload(*editorService) error { return nil }

func (c chatSession) adopt(*editorService) bool { return false }

// notebookSession is a notebook open for reading: a ShadowNotebook, whose
// blocks are the notebook's pages and whose jobs are its pages' jobs. A
// notebook is written by its service alone: the session is never saved whole,
// and its save, made when a job is claimed or settles and on close, stores
// only what the job protocol wrote to the pages (ShadowNotebook.Unstored)
// through NotebookService.Update, onto the notebook as stored. What the service
// writes reaches the session through reload.
type notebookSession struct {
	shadow *block.ShadowNotebook
	// abilities are what an AI can do with the notebook, fixed when it opened.
	abilities map[string]bool
	// reloading is held across one reload, so that two writes told at once are
	// adopted one after the other and the later load is never the older one.
	reloading *sync.Mutex
}

func (n notebookSession) document() (*block.ShadowDocument, error) {
	return nil, fmt.Errorf("uuid %q is a notebook, %w", n.shadow.UUID(), ErrNotDocument)
}

func (n notebookSession) jobs() (block.JobHolder, error) { return n.shadow, nil }

// admitRetry refuses a block a page holds: only a page's job runs again. A
// page being transcribed is refused by the shadow's Requeue, under the lock
// that claims it.
func (n notebookSession) admitRetry(id string) error {
	if n.shadow.IndexOfBlock(id) >= 0 {
		return nil
	}
	if page, held := n.shadow.SnapshotHolder(id); held {
		return fmt.Errorf("notebook %s: %q is held by page %s, and only a page's job runs", n.shadow.UUID(), id, page.ID)
	}
	return nil
}

func (n notebookSession) claimed(id string) []string { return []string{id} }

func (n notebookSession) settled(*editorService) {}

// updateJobs takes a page left DISPATCHED with no run behind it as stuck,
// whatever its age (ShadowNotebook.UpdateJobs).
func (n notebookSession) updateJobs(es *editorService) {
	es.updateJobs(n.shadow.UUID(), n.shadow, 0)
}

// save stores the job protocol's writes to the pages not yet stored, in one
// NotebookService.Update; saves of one notebook never interleave.
func (n notebookSession) save(es *editorService, reason string) error {
	return n.shadow.WithSaveLock(func() error {
		edit, writes := n.shadow.Unstored()
		if writes == 0 {
			return nil
		}
		uuid := n.shadow.UUID()
		if _, err := es.notebooks.Update(uuid, edit); err != nil {
			logger.Warn("editor: notebook save failed", "uuid", uuid, "source", reason, "err", err)
			return err
		}
		n.shadow.Stored(writes)
		logger.Info("editor: saved notebook pages", "uuid", uuid, "source", reason, "writes", writes)
		return nil
	})
}

// owesSave is false: the session writes each change as it is made.
func (n notebookSession) owesSave() bool { return false }

func (n notebookSession) blocks() []domain.SieveBlock { return n.shadow.SnapshotBlocks() }

func (n notebookSession) holder(id string) (domain.SieveBlock, bool) {
	return n.shadow.SnapshotHolder(id)
}

func (n notebookSession) textPlaces() []block.TextPlace { return n.shadow.TextPlaces() }

func (n notebookSession) traits() domain.ContainerTraits {
	return domain.ContainerTraits{HoldsText: true, ReadOnly: true, ReloadOnContentChange: true}
}

func (n notebookSession) containerKind(*editorService) string {
	return string(domain.NotebookKind)
}

func (n notebookSession) name(*editorService) string { return n.shadow.Name() }

func (n notebookSession) version(*editorService) (int, bool) { return n.shadow.Version(), true }

func (n notebookSession) container(es *editorService, uuid string) (domain.Container, error) {
	return es.stored(uuid)
}

func (n notebookSession) meta(*editorService) map[string]string { return n.shadow.Meta() }

// close stores what a job wrote to the pages and is not yet stored.
func (n notebookSession) close(es *editorService, reason string) {
	_ = n.save(es, reason)
}

// remove runs remove as it is: the session's saves are NotebookService.Update,
// which runs apart from the removal and finds no notebook after it.
func (n notebookSession) remove(remove func() error) error { return remove() }

func (n notebookSession) reload(es *editorService) error {
	_, err := n.adoptStored(es)
	return err
}

// adopt adopts the notebook as stored, and reports whether a page changed; a
// notebook that will not load is told as changed, so the page reads it again.
func (n notebookSession) adopt(es *editorService) bool {
	changed, err := n.adoptStored(es)
	return changed || err != nil
}

// adoptStored loads the notebook through its service and has the shadow adopt
// it, queueing each page Adopt says changed for inspection, and reports whether
// any did. The page is told nothing here. Adoptions of one session run one at
// a time, so the later load is never the older one.
func (n notebookSession) adoptStored(es *editorService) (bool, error) {
	n.reloading.Lock()
	defer n.reloading.Unlock()
	uuid := n.shadow.UUID()
	loaded, err := es.notebooks.Load(uuid)
	if err != nil {
		logger.Warn("editor: notebook reload failed", "uuid", uuid, "err", err)
		return false, err
	}
	changes, err := n.shadow.Adopt(loaded)
	if err != nil {
		return false, err
	}
	for _, change := range changes {
		switch change.Kind {
		case block.NotebookPageRemoved:
			es.inspect(uuid, change.PageID)
		case block.NotebookPageCreated, block.NotebookPageUpdated:
			es.inspect(uuid, change.Page.ID)
		}
	}
	return len(changes) > 0, nil
}

// nodeSession is a node the Router resolves that is neither a document, a chat
// nor a notebook, open for reading: its one block, built from the node's
// descriptor, whose id is the node's. Closing it writes nothing.
type nodeSession struct {
	mu  sync.Mutex
	blk domain.SieveBlock
	// registry is the processors of the library, through which blk is read.
	registry *block.Registry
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

func (n *nodeSession) claimed(id string) []string { return []string{id} }

func (n *nodeSession) settled(*editorService) {}

func (n *nodeSession) updateJobs(*editorService) {}

func (n *nodeSession) save(*editorService, string) error { return nil }

func (n *nodeSession) owesSave() bool { return false }

func (n *nodeSession) blocks() []domain.SieveBlock {
	n.mu.Lock()
	defer n.mu.Unlock()
	return []domain.SieveBlock{n.blk.Clone()}
}

func (n *nodeSession) holder(id string) (domain.SieveBlock, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	blk := n.blk
	if !n.registry.Holds(blk, id) {
		return domain.SieveBlock{}, false
	}
	return blk.Clone(), true
}

func (n *nodeSession) textPlaces() []block.TextPlace {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.registry.TextPlaces([]domain.SieveBlock{n.blk})
}

func (n *nodeSession) traits() domain.ContainerTraits {
	n.mu.Lock()
	defer n.mu.Unlock()
	return domain.ContainerTraits{HoldsText: n.registry.KindHoldsText(n.blk.Kind), ReadOnly: true, ReloadOnContentChange: true}
}

func (n *nodeSession) containerKind(*editorService) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.blk.Kind
}

func (n *nodeSession) name(*editorService) string { return "" }

func (n *nodeSession) version(*editorService) (int, bool) { return 0, false }

func (n *nodeSession) container(*editorService, string) (domain.Container, error) { return nil, nil }

func (n *nodeSession) meta(*editorService) map[string]string { return nil }

func (n *nodeSession) close(*editorService, string) {}

func (n *nodeSession) remove(remove func() error) error { return remove() }

func (n *nodeSession) adopt(*editorService) bool { return false }

// reload resolves the node again and tells of its block as a change no page
// call made (editorService.tellJob): a node is no stored container, so nothing
// else announces it. A node that no longer resolves ends the session, whoever
// holds it, and the client's view of it.
func (n *nodeSession) reload(es *editorService) error {
	n.mu.Lock()
	uuid := n.blk.ID
	n.mu.Unlock()
	node, err := es.resolveNode(uuid)
	if errors.Is(err, domain.ErrNodeNotFound) {
		logger.Info("editor: an open node no longer resolves", "uuid", uuid)
		es.end(uuid, "close")
		es.forget(uuid)
		return nil
	}
	if err != nil {
		return err
	}
	blk := node.Block()
	n.mu.Lock()
	n.blk = blk
	n.mu.Unlock()
	es.tellJob(uuid, blk)
	return nil
}
