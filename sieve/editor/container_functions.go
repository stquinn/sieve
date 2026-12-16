package editor

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"sieve/logger"
	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
)

// ContainerFunctions is what differs by kind about a container held open: how
// its kind's business service is used to save it, close it, reload it, take up
// a write the service told, remove it, read it as stored, and the rules its
// blocks' jobs follow. EditorService chooses one by kind when a container opens
// and holds it on the instance (ContainerInstance); there is one per kind, made
// once with what that kind needs.
//
// Every method is handed the instance it acts on, which the functions opened.
// None publishes what EditorService tells, and none ends an instance: what an
// instance must be told or ended for is returned as a fact (reloaded) for
// EditorService to act on.
type ContainerFunctions interface {
	// kind is the kind of the container as stored now (domain.Container.Kind),
	// or a node's kind; "" for a document that no longer loads.
	kind(i *ContainerInstance) string

	// container is the container as stored now; nil with no error for a node,
	// which is no container.
	container(i *ContainerInstance) (domain.Container, error)

	// traits is what the container is. It is the same answer for as long as
	// the instance is open.
	traits(i *ContainerInstance) domain.ContainerTraits

	// save writes what the instance holds through its kind's service; reason
	// names the write in the log. A container whose blocks have no jobs writes
	// nothing; a notebook writes only what its pages' jobs changed.
	save(i *ContainerInstance, reason string) error

	// close is the instance ending; reason names its save in the log.
	close(i *ContainerInstance, reason string)

	// remove makes remove, the removal of the container, while no save of the
	// instance runs, and returns what it returns. Once it has succeeded the
	// instance writes nothing more; when it fails the instance is as it was.
	remove(i *ContainerInstance, remove func() error) error

	// reload adopts what the container's source now holds for it.
	reload(i *ContainerInstance) (reloaded, error)

	// adopt brings the instance up to date with a write the container's service
	// told. A container whose content is its own to tell, a document's and a
	// chat's, takes nothing from it.
	adopt(i *ContainerInstance) reloaded

	// admitRetry reports why the job of block id may not be run again, or nil.
	admitRetry(i *ContainerInstance, id string) error

	// claimed is the ids of the top-level blocks a claim of the run of block id
	// changed: id alone, but for what a chat folded into the run.
	claimed(i *ContainerInstance, id string) []string

	// settled follows a run in the container settling, its settle saved, and
	// returns the blocks whose jobs are to be dispatched after it.
	settled(i *ContainerInstance) []string

	// stuckAfter is how long a block must have been DISPATCHED, with no run of
	// this process behind it, before it is taken as stuck and run again.
	stuckAfter() time.Duration
}

// dispatchedStuckThreshold is how old a DISPATCHED block of a document must be
// before it is assumed stuck (server crash, OOM) and reset to PENDING.
const dispatchedStuckThreshold = 10 * time.Minute

// documentFunctions are a document's: a ShadowDocument over its body, written
// through DocumentService, flushed by its autosave and on close. A document is
// the one container that can be dirty, and says so (DocumentSaveState) each time
// that changes.
type documentFunctions struct {
	documents *services.DocumentService
	codec     *block.DocumentCodec
	debounce  time.Duration
	tier      aiTier
	// events is where DocumentSaveState is published; nil publishes nothing.
	events domain.EventPublisher
}

// open is the instance doc opens as under uuid for editing. A shadow that would
// write other bytes than the store holds, because an identity migration
// upgraded its block ids on load or because the body does not read back as it
// was written, is written at once.
func (f *documentFunctions) open(uuid string, doc domain.Document) *ContainerInstance {
	var shadow *block.ShadowDocument
	shadow = block.NewShadow(uuid, string(doc.Body()), f.codec, f.debounce, func() {
		_ = f.flush(shadow, "debounce")
	})
	shadow.StoredAs(doc.Meta().ContentHash())
	shadow.SetOnOwedChanged(func() { f.tellDirty(shadow) })

	// A document whose block ids were just upgraded owes disk a rewrite NOW, not
	// whenever the autosave next fires: until it lands, a reopen would mint
	// different ids, so any address taken from this document, a block id
	// captured by a dispatched job included, would stop resolving. Any other
	// difference from the stored bytes is written with it, so that a document
	// nobody has edited opens clean.
	if shadow.MigratedOnLoad() || shadow.Dirty() {
		if err := f.flush(shadow, "open"); err != nil {
			logger.Warn("editor: a document read differently from how it is stored failed to persist", "uuid", uuid, "err", err)
		}
	}
	logger.Info("editor: open", "uuid", uuid, "body_bytes", len(doc.Body()))
	return &ContainerInstance{uuid: uuid, shadow: shadow, jobHolder: shadow, functions: f,
		abilities: f.tier.abilities(doc.AIAbilities())}
}

// shadowOf is the document shadow of i, which open made.
func (f *documentFunctions) shadowOf(i *ContainerInstance) *block.ShadowDocument {
	return i.shadow.(*block.ShadowDocument)
}

// tellDirty publishes whether the document of shadow is dirty (DocumentSaveState).
func (f *documentFunctions) tellDirty(shadow *block.ShadowDocument) {
	if f.events != nil {
		f.events.Publish(DocumentSaveState{UUID: shadow.UUID, Dirty: shadow.Dirty()})
	}
}

func (f *documentFunctions) kind(i *ContainerInstance) string {
	if doc, err := f.container(i); err == nil {
		return string(doc.Kind())
	}
	return ""
}

func (f *documentFunctions) container(i *ContainerInstance) (domain.Container, error) {
	doc, err := f.documents.LoadByUUID(i.uuid)
	if err != nil {
		return nil, err
	}
	return doc, nil
}

func (f *documentFunctions) traits(*ContainerInstance) domain.ContainerTraits {
	return domain.ContainerTraits{HoldsText: true}
}

func (f *documentFunctions) save(i *ContainerInstance, reason string) error {
	return f.flush(f.shadowOf(i), reason)
}

// flush writes shadow's ContentForSave through DocumentService. Whole-document
// writes of one shadow never interleave (WithFlushLock), and the slow write
// runs under that lock alone, so editing is not blocked by a save. A save
// that ends the document's dirtiness, or one not written that leaves it dirty
// after it was told clean, is told (DocumentSaveState).
func (f *documentFunctions) flush(shadow *block.ShadowDocument, source string) error {
	return shadow.WithFlushLock(func() error {
		ticket := shadow.BeginSave()
		merged := ticket.Content
		unwritten := func() {
			if shadow.SaveNotWritten(ticket) {
				f.tellDirty(shadow)
			}
		}
		doc, err := f.documents.LoadByUUID(shadow.UUID)
		if err != nil {
			unwritten()
			logger.Warn("editor: flush load failed", "uuid", shadow.UUID, "source", source, "err", err)
			return err
		}
		// DATA-LOSS GUARD: never overwrite a non-empty document with empty content.
		// Empty `merged` here means a failed serialize (deriveMarkdown returns "" on a
		// codec error) or a transient empty markdown-mode buffer, NOT a user genuinely
		// clearing the doc through the tree. Refuse the save so the on-disk content
		// survives; the next good flush persists normally.
		if strings.TrimSpace(merged) == "" && strings.TrimSpace(string(doc.Body())) != "" {
			unwritten()
			logger.Warn("editor: REFUSED empty overwrite of non-empty doc (failed serialize/roundtrip)", "uuid", shadow.UUID, "source", source)
			return nil
		}
		doc.SetBody([]byte(merged))
		saved, err := f.documents.Save(doc)
		if err != nil {
			unwritten()
			logger.Warn("editor: flush save failed", "uuid", shadow.UUID, "source", source, "err", err)
			return err
		}
		if shadow.SaveWritten(ticket, saved.Meta().ContentHash()) {
			f.tellDirty(shadow)
		}
		logger.Info("editor: saved", "uuid", shadow.UUID, "source", source, "bytes", len(merged), "version", saved.Meta().Version())
		return nil
	})
}

func (f *documentFunctions) close(i *ContainerInstance, reason string) {
	shadow := f.shadowOf(i)
	shadow.StopDebounce()
	_ = f.flush(shadow, reason)
}

// remove runs remove under the shadow's flush lock, and on success stops its
// autosave.
func (f *documentFunctions) remove(i *ContainerInstance, remove func() error) error {
	shadow := f.shadowOf(i)
	return shadow.WithFlushLock(func() error {
		if err := remove(); err != nil {
			return err
		}
		shadow.StopDebounce()
		return nil
	})
}

// reload replaces the shadow's content with the stored body, reparsed through
// the codec so marker ids survive. It does not flush and tells no client: the
// disk is already authoritative, and the caller decides how the client reloads.
func (f *documentFunctions) reload(i *ContainerInstance) (reloaded, error) {
	shadow := f.shadowOf(i)
	doc, err := f.documents.LoadByUUID(i.uuid)
	if err != nil {
		logger.Warn("editor: reload load failed", "uuid", i.uuid, "err", err)
		return reloaded{}, err
	}
	shadow.StoredAs(doc.Meta().ContentHash())
	shadow.SetMarkdown(string(doc.Body()))
	logger.Info("editor: reloaded shadow from disk", "uuid", i.uuid, "bytes", len(doc.Body()))
	return reloaded{}, nil
}

func (f *documentFunctions) adopt(*ContainerInstance) reloaded { return reloaded{} }

func (f *documentFunctions) admitRetry(*ContainerInstance, string) error { return nil }

func (f *documentFunctions) claimed(_ *ContainerInstance, id string) []string { return []string{id} }

func (f *documentFunctions) settled(*ContainerInstance) []string { return nil }

func (f *documentFunctions) stuckAfter() time.Duration { return dispatchedStuckThreshold }

// chatFunctions are a chat's: a ShadowChat over its exchanges, saved through
// ChatService when an exchange is asked, when a job is claimed or settles, and
// on close. It has no autosave. A chat runs one answer at a time, so a block
// left DISPATCHED with no run behind it is stuck whatever its age: it would
// hold every later question.
type chatFunctions struct {
	chats    *services.ChatService
	registry *block.Registry
	// events is where ChatAnswered is published; nil publishes nothing.
	events domain.EventPublisher
}

// open is the instance chat opens as under uuid for asking: a shadow over its
// exchanges, which a load-time migration that changed them saves at once.
func (f *chatFunctions) open(uuid string, chat *domain.Chat) *ContainerInstance {
	shadow := block.NewShadowChat(uuid, chat.Exchanges(), f.registry)
	i := &ContainerInstance{uuid: uuid, shadow: shadow, jobHolder: shadow, functions: f}
	if shadow.MigratedOnLoad() {
		if err := f.save(i, "load-migration"); err != nil {
			logger.Warn("editor: chat migration failed to persist", "uuid", uuid, "err", err)
		}
	}
	logger.Info("editor: open chat", "uuid", uuid, "exchanges", len(chat.Exchanges()))
	return i
}

// shadowOf is the chat shadow of i, which open made.
func (f *chatFunctions) shadowOf(i *ContainerInstance) *block.ShadowChat {
	return i.shadow.(*block.ShadowChat)
}

func (f *chatFunctions) kind(*ContainerInstance) string { return string(domain.ChatKind) }

func (f *chatFunctions) container(i *ContainerInstance) (domain.Container, error) {
	chat, err := f.chats.Load(i.uuid)
	if err != nil {
		return nil, err
	}
	return chat, nil
}

func (f *chatFunctions) traits(*ContainerInstance) domain.ContainerTraits {
	return domain.ContainerTraits{HoldsText: true, ReadOnly: true}
}

// save writes the shadow's exchanges as the chat's whole list, starting from
// the chat as the store holds it now; ChatService tells the save. Saves of one
// chat never interleave. A list holding fewer exchanges than the store is
// refused: a chat only grows, so writing it would lose exchanges.
func (f *chatFunctions) save(i *ContainerInstance, reason string) error {
	shadow := f.shadowOf(i)
	return shadow.WithSaveLock(func() error {
		chat, err := f.chats.Load(i.uuid)
		if err != nil {
			logger.Warn("editor: chat save load failed", "uuid", i.uuid, "source", reason, "err", err)
			return err
		}
		exchanges := shadow.SnapshotBlocks()
		if len(exchanges) < len(chat.Exchanges()) {
			logger.Warn("editor: REFUSED a chat save that would drop exchanges", "uuid", i.uuid, "source", reason,
				"held", len(exchanges), "stored", len(chat.Exchanges()))
			return fmt.Errorf("chat %s: holds %d exchanges, the store %d", i.uuid, len(exchanges), len(chat.Exchanges()))
		}
		chat.SetExchanges(exchanges)
		saved, err := f.chats.Save(chat)
		if err != nil {
			logger.Warn("editor: chat save failed", "uuid", i.uuid, "source", reason, "err", err)
			return err
		}
		logger.Info("editor: saved chat", "uuid", i.uuid, "source", reason, "exchanges", len(exchanges), "version", saved.Version())
		return nil
	})
}

// close saves the chat, so an answer a running job has written so far is kept.
func (f *chatFunctions) close(i *ContainerInstance, reason string) { _ = f.save(i, reason) }

// remove runs remove under the shadow's save lock.
func (f *chatFunctions) remove(i *ContainerInstance, remove func() error) error {
	return f.shadowOf(i).WithSaveLock(remove)
}

// reload adopts nothing: a chat changes only through its open instance.
func (f *chatFunctions) reload(*ContainerInstance) (reloaded, error) { return reloaded{}, nil }

func (f *chatFunctions) adopt(*ContainerInstance) reloaded { return reloaded{} }

func (f *chatFunctions) admitRetry(i *ContainerInstance, id string) error {
	return f.shadowOf(i).AdmitRetry(id)
}

// claimed is the exchanges the run of id answers (ShadowChat.Batch).
func (f *chatFunctions) claimed(i *ContainerInstance, id string) []string {
	if batch := f.shadowOf(i).Batch(id); len(batch) > 0 {
		return batch
	}
	return []string{id}
}

// settled publishes the chat answered (ChatAnswered), and returns the exchange
// next in line (ShadowChat.NextQueued), which runs with whatever was asked
// while the settled run went: that run has freed the chat.
func (f *chatFunctions) settled(i *ContainerInstance) []string {
	if f.events != nil {
		f.events.Publish(ChatAnswered{UUID: i.uuid})
	}
	if next, ok := f.shadowOf(i).NextQueued(); ok {
		return []string{next}
	}
	return nil
}

func (f *chatFunctions) stuckAfter() time.Duration { return 0 }

// notebookFunctions are a notebook's: a ShadowNotebook, whose blocks are the
// notebook's pages and whose jobs are its pages' jobs. A notebook is written by
// its service alone: it is never saved whole, and its save, made when a job is
// claimed or settles and on close, stores only what the job protocol wrote to
// the pages (ShadowNotebook.Unstored) through NotebookService.Update, onto the
// notebook as stored. What the service writes reaches the instance through
// adopt. A page left DISPATCHED with no run behind it is stuck whatever its age.
type notebookFunctions struct {
	notebooks notebook.NotebookService
	registry  *block.Registry
	tier      aiTier
}

// open is the instance nb opens as under uuid for reading: a shadow over its
// pages, which stores at once what a load-time migration changed in them.
func (f *notebookFunctions) open(uuid string, nb *domain.Notebook) *ContainerInstance {
	shadow := block.NewShadowNotebook(nb, f.registry)
	i := &ContainerInstance{uuid: uuid, shadow: shadow, jobHolder: shadow, functions: f,
		abilities: f.tier.abilities(nb.AIAbilities())}
	if err := f.save(i, "load-migration"); err != nil {
		logger.Warn("editor: notebook migration failed to persist", "uuid", uuid, "err", err)
	}
	logger.Info("editor: open notebook", "uuid", uuid, "pages", len(nb.Pages()))
	return i
}

// shadowOf is the notebook shadow of i, which open made.
func (f *notebookFunctions) shadowOf(i *ContainerInstance) *block.ShadowNotebook {
	return i.shadow.(*block.ShadowNotebook)
}

func (f *notebookFunctions) kind(*ContainerInstance) string { return string(domain.NotebookKind) }

func (f *notebookFunctions) container(i *ContainerInstance) (domain.Container, error) {
	nb, err := f.notebooks.Load(i.uuid)
	if err != nil {
		return nil, err
	}
	return nb, nil
}

func (f *notebookFunctions) traits(*ContainerInstance) domain.ContainerTraits {
	return domain.ContainerTraits{HoldsText: true, ReadOnly: true, ReloadOnContentChange: true}
}

// save stores the job protocol's writes to the pages not yet stored, in one
// NotebookService.Update; saves of one notebook never interleave.
func (f *notebookFunctions) save(i *ContainerInstance, reason string) error {
	shadow := f.shadowOf(i)
	return shadow.WithSaveLock(func() error {
		edit, writes := shadow.Unstored()
		if writes == 0 {
			return nil
		}
		if _, err := f.notebooks.Update(i.uuid, edit); err != nil {
			logger.Warn("editor: notebook save failed", "uuid", i.uuid, "source", reason, "err", err)
			return err
		}
		shadow.Stored(writes)
		logger.Info("editor: saved notebook pages", "uuid", i.uuid, "source", reason, "writes", writes)
		return nil
	})
}

// close stores what a job wrote to the pages and is not yet stored.
func (f *notebookFunctions) close(i *ContainerInstance, reason string) { _ = f.save(i, reason) }

// remove runs remove as it is: the notebook's saves are NotebookService.Update,
// which runs apart from the removal and finds no notebook after it.
func (f *notebookFunctions) remove(_ *ContainerInstance, remove func() error) error { return remove() }

func (f *notebookFunctions) reload(i *ContainerInstance) (reloaded, error) {
	return f.adoptStored(i)
}

// adopt adopts the notebook as stored; one that will not load is left as the
// instance holds it.
func (f *notebookFunctions) adopt(i *ContainerInstance) reloaded {
	r, _ := f.adoptStored(i)
	return r
}

// adoptStored loads the notebook through its service and has the shadow adopt
// it, and returns each page Adopt says changed, to be inspected again.
// Adoptions of one instance run one at a time (ContainerInstance.reloading), so
// the later load is never the older one.
func (f *notebookFunctions) adoptStored(i *ContainerInstance) (reloaded, error) {
	i.reloading.Lock()
	defer i.reloading.Unlock()
	loaded, err := f.notebooks.Load(i.uuid)
	if err != nil {
		logger.Warn("editor: notebook reload failed", "uuid", i.uuid, "err", err)
		return reloaded{}, err
	}
	changes, err := f.shadowOf(i).Adopt(loaded)
	if err != nil {
		return reloaded{}, err
	}
	var r reloaded
	for _, change := range changes {
		switch change.Kind {
		case block.NotebookPageRemoved:
			r.inspect = append(r.inspect, change.PageID)
		case block.NotebookPageCreated, block.NotebookPageUpdated:
			r.inspect = append(r.inspect, change.Page.ID)
		}
	}
	return r, nil
}

// admitRetry refuses a block a page holds: only a page's job runs again. A
// page being transcribed is refused by the shadow's Requeue, under the lock
// that claims it.
func (f *notebookFunctions) admitRetry(i *ContainerInstance, id string) error {
	shadow := f.shadowOf(i)
	if shadow.IndexOfBlock(id) >= 0 {
		return nil
	}
	if page, held := shadow.SnapshotHolder(id); held {
		return fmt.Errorf("notebook %s: %q is held by page %s, and only a page's job runs", i.uuid, id, page.ID)
	}
	return nil
}

func (f *notebookFunctions) claimed(_ *ContainerInstance, id string) []string { return []string{id} }

func (f *notebookFunctions) settled(*ContainerInstance) []string { return nil }

func (f *notebookFunctions) stuckAfter() time.Duration { return 0 }

// nodeFunctions are a node's: a node the resolver resolves that no store
// holds, which in the library is the Live view, served by NotebookService. It
// is open for reading as its one block (oneBlock), built from the node's
// descriptor, whose id is the node's. It holds no jobs; there is nothing to
// save, close or remove, and its reload asks the resolver again.
type nodeFunctions struct {
	// nodes resolves the node; nil resolves nothing.
	nodes    domain.NodeResolver
	registry *block.Registry
}

// open is the instance node uuid opens as; domain.ErrNodeNotFound when it
// resolves to nothing.
func (f *nodeFunctions) open(uuid string) (*ContainerInstance, error) {
	node, err := f.resolve(uuid)
	if err != nil {
		return nil, err
	}
	logger.Info("editor: open node", "uuid", uuid, "kind", node.Kind)
	return &ContainerInstance{uuid: uuid, shadow: &oneBlock{blk: node.Block(), registry: f.registry}, functions: f}, nil
}

// resolve is the node uuid names at container grain; domain.ErrNodeNotFound
// when there is no resolver or it holds nothing there.
func (f *nodeFunctions) resolve(uuid string) (domain.NodeDescriptor, error) {
	if f.nodes == nil {
		return domain.NodeDescriptor{}, fmt.Errorf("%w: %s", domain.ErrNodeNotFound, uuid)
	}
	return f.nodes.Resolve(domain.NewContainerAddress(uuid))
}

// held is the one block of i, which open made.
func (f *nodeFunctions) held(i *ContainerInstance) *oneBlock { return i.shadow.(*oneBlock) }

func (f *nodeFunctions) kind(i *ContainerInstance) string { return f.held(i).kind() }

func (f *nodeFunctions) container(*ContainerInstance) (domain.Container, error) { return nil, nil }

func (f *nodeFunctions) traits(i *ContainerInstance) domain.ContainerTraits {
	return domain.ContainerTraits{HoldsText: f.registry.KindHoldsText(f.held(i).kind()), ReadOnly: true, ReloadOnContentChange: true}
}

func (f *nodeFunctions) save(*ContainerInstance, string) error { return nil }

func (f *nodeFunctions) close(*ContainerInstance, string) {}

func (f *nodeFunctions) remove(_ *ContainerInstance, remove func() error) error { return remove() }

// reload resolves the node again and returns its block as a change no page
// call made: a node is no stored container, so nothing else announces it. A
// node that no longer resolves is gone.
func (f *nodeFunctions) reload(i *ContainerInstance) (reloaded, error) {
	node, err := f.resolve(i.uuid)
	if errors.Is(err, domain.ErrNodeNotFound) {
		logger.Info("editor: an open node no longer resolves", "uuid", i.uuid)
		return reloaded{gone: true}, nil
	}
	if err != nil {
		return reloaded{}, err
	}
	blk := node.Block()
	f.held(i).set(blk)
	return reloaded{changed: &blk}, nil
}

func (f *nodeFunctions) adopt(*ContainerInstance) reloaded { return reloaded{} }

func (f *nodeFunctions) admitRetry(i *ContainerInstance, _ string) error {
	_, err := i.jobs()
	return err
}

func (f *nodeFunctions) claimed(_ *ContainerInstance, id string) []string { return []string{id} }

func (f *nodeFunctions) settled(*ContainerInstance) []string { return nil }

func (f *nodeFunctions) stuckAfter() time.Duration { return 0 }

// textFunctions are the functions of a container the page edits as one whole
// text, in markdown: a document, as its serialized form, and a prompt. A text
// verb (EnterMarkdown, UpdateMarkdown, Flush) asked of a container whose
// functions are not textFunctions answers ErrNotDocument.
type textFunctions interface {
	ContainerFunctions

	// text is the container's whole text as the instance holds it now.
	text(i *ContainerInstance) (string, error)

	// enterText is text, the container edited as text from then on.
	enterText(i *ContainerInstance) (string, error)

	// setText makes text the container's whole text, kept as given until a
	// save writes it.
	setText(i *ContainerInstance, text string)

	// tellIfDirty publishes DocumentSaveState for the instance when it holds
	// text no save has written.
	tellIfDirty(i *ContainerInstance)
}

func (f *documentFunctions) text(i *ContainerInstance) (string, error) {
	return f.shadowOf(i).ContentForSave(), nil
}

// enterText derives the text from the blocks and has the shadow keep it as the
// truth until the blocks are entered again.
func (f *documentFunctions) enterText(i *ContainerInstance) (string, error) {
	shadow := f.shadowOf(i)
	merged := shadow.ContentForSave()
	shadow.EnterMarkdownMode(merged)
	return merged, nil
}

func (f *documentFunctions) setText(i *ContainerInstance, text string) {
	f.shadowOf(i).SetMarkdown(text)
}

func (f *documentFunctions) tellIfDirty(i *ContainerInstance) {
	if shadow := f.shadowOf(i); shadow.Dirty() {
		f.tellDirty(shadow)
	}
}

// promptFunctions are a prompt's: the addendum of one AI task, named by its
// prompt id (ai.PromptEntry.ID), read and written through the prompt service.
// Its instance holds the prompt's text (promptText). A prompt holds no blocks,
// runs no jobs and has no autosave: what the person typed is written by a save
// (Flush) and on close. It is dirty while it holds text no save has written, and
// says so (DocumentSaveState) each time that changes.
type promptFunctions struct {
	prompts ai.PagePrompts
	// events is where DocumentSaveState is published; nil publishes nothing.
	events domain.EventPublisher
}

// open is the instance prompt id opens as, holding the addendum as stored;
// false when id names no prompt.
func (f *promptFunctions) open(id string) (*ContainerInstance, bool) {
	text, err := f.prompts.Addendum(id)
	if err != nil {
		return nil, false
	}
	logger.Info("editor: open prompt", "id", id, "bytes", len(text))
	return &ContainerInstance{uuid: id, shadow: &promptText{text: text, stored: text}, functions: f}, true
}

// heldOf is the prompt text of i, which open made.
func (f *promptFunctions) heldOf(i *ContainerInstance) *promptText { return i.shadow.(*promptText) }

// tell publishes whether the prompt of i is dirty.
func (f *promptFunctions) tell(i *ContainerInstance, dirty bool) {
	if f.events != nil {
		f.events.Publish(DocumentSaveState{UUID: i.uuid, Dirty: dirty})
	}
}

func (f *promptFunctions) kind(*ContainerInstance) string { return string(domain.TabKindPrompt) }

func (f *promptFunctions) container(*ContainerInstance) (domain.Container, error) { return nil, nil }

// traits are a prompt's: its text is the person's to write, and it holds no
// block whose text is inspected.
func (f *promptFunctions) traits(*ContainerInstance) domain.ContainerTraits {
	return domain.ContainerTraits{}
}

// text is the text the instance holds while it is dirty, and otherwise the
// addendum as stored now, which the instance then holds.
func (f *promptFunctions) text(i *ContainerInstance) (string, error) {
	held := f.heldOf(i)
	if text, dirty := held.read(); dirty {
		return text, nil
	}
	stored, err := f.prompts.Addendum(i.uuid)
	if err != nil {
		return "", err
	}
	return held.adopt(stored), nil
}

func (f *promptFunctions) enterText(i *ContainerInstance) (string, error) { return f.text(i) }

func (f *promptFunctions) setText(i *ContainerInstance, text string) {
	if dirty, flipped := f.heldOf(i).set(text); flipped {
		f.tell(i, dirty)
	}
}

func (f *promptFunctions) tellIfDirty(i *ContainerInstance) {
	if _, dirty := f.heldOf(i).read(); dirty {
		f.tell(i, true)
	}
}

// save writes the text the instance holds as the addendum when it is dirty. A
// save that leaves nothing unwritten is told.
func (f *promptFunctions) save(i *ContainerInstance, reason string) error {
	held := f.heldOf(i)
	text, dirty := held.read()
	if !dirty {
		return nil
	}
	if err := f.prompts.SaveAddendum(i.uuid, text); err != nil {
		logger.Warn("editor: prompt save failed", "id", i.uuid, "source", reason, "err", err)
		return err
	}
	logger.Info("editor: saved prompt", "id", i.uuid, "source", reason, "bytes", len(text))
	if held.written(text) {
		f.tell(i, false)
	}
	return nil
}

func (f *promptFunctions) close(i *ContainerInstance, reason string) { _ = f.save(i, reason) }

func (f *promptFunctions) remove(_ *ContainerInstance, remove func() error) error { return remove() }

func (f *promptFunctions) reload(*ContainerInstance) (reloaded, error) { return reloaded{}, nil }

func (f *promptFunctions) adopt(*ContainerInstance) reloaded { return reloaded{} }

func (f *promptFunctions) admitRetry(i *ContainerInstance, _ string) error {
	_, err := i.jobs()
	return err
}

func (f *promptFunctions) claimed(_ *ContainerInstance, id string) []string { return []string{id} }

func (f *promptFunctions) settled(*ContainerInstance) []string { return nil }

func (f *promptFunctions) stuckAfter() time.Duration { return 0 }
