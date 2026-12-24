package block

import (
	"fmt"
	"sync"
	"time"

	"sieve/logger"
	"sieve/sieve/domain"
)

// DefaultAutosaveDebounce is the fallback autosave delay when none is configured.
const DefaultAutosaveDebounce = 30 * time.Second

// ShadowDocument holds the in-memory editor state for one open document.
// Whether the markdown-mode raw buffer is authoritative (rawAuthoritative)
// controls how Flush and Remux behave — see rawAuthoritative below.
//
// Its block tree and the job protocol are the embedded LiveBlocks. In WYSIWYG
// mode that tree is the single source of truth for what gets saved
// (ContentForSave just serializes it); markdown is derived on demand, never
// stored. The document's own state below is guarded by the embedded mu, the
// document's one lock; LiveBlocks' hook is resetDebounce.
type ShadowDocument struct {
	LiveBlocks
	UUID string
	// mdModeBuffer holds the raw text the user edits in MARKDOWN MODE ONLY. In
	// WYSIWYG mode the tree (Doc) is authoritative and whole-doc markdown is
	// derived on demand (deriveMarkdown) — there is no stored markdown to drift
	// (the old Markdown field drifted: a prose-only session left it stale).
	mdModeBuffer string
	// rawAuthoritative reports whether the mdModeBuffer is the document's truth
	// (the old Mode == "markdown"). It IS the format-blind in-flight signal: set
	// when the user enters markdown mode (EnterMarkdownMode seeds the buffer and
	// raises it), cleared when they commit back to WYSIWYG (EnterWysiwygMode
	// reparses the tree from the buffer, then clears BOTH the flag and the buffer
	// so a stale buffer can never be mistaken for authoritative after a round-trip).
	// Default false = WYSIWYG, the tree is authoritative. Derived, never persisted:
	// Mode as a stored string retired in issue #49 Phase 2.
	rawAuthoritative bool
	// migratedOnLoad records that a DocumentMigrator step rewrote something while
	// parsing this document — an id (#75) or an asset URL (#19) — so the opener
	// knows the tree owes disk a rewrite.
	migratedOnLoad bool
	codec          *DocumentCodec
	debounce       time.Duration
	closed         bool // set by StopDebounce; prevents re-arming after Close
	// flushMu serializes whole-document writes (WithFlushLock). It is SEPARATE from
	// mu so a flush's disk I/O does not block tree mutations (which take mu): the
	// slow part runs under flushMu only, the brief tree snapshot under mu. Scoped to
	// the shadow's lifetime, so per-document serialization needs no external map.
	flushMu sync.Mutex
	timer   *time.Timer
	onFlush func()
	// debt is whether the document holds content the store does not.
	debt saveDebt
	// onOwedChanged hears whether a save is owed change because the document
	// did (SetOnOwedChanged).
	onOwedChanged func()
	// kept holds every block that has left Blocks — deleted, or replaced under
	// its id by a transform (ReplaceBlock) or a replace-block op — by its id and
	// kind, the last one to leave under each. A create-block or replace-block
	// naming a kept id and kind puts that block back whole, as Go stored it, and
	// the op's attrs are not read. In memory only, for the shadow's lifetime;
	// guarded by mu.
	kept map[keptKey]domain.SieveBlock
}

// keptKey names a kept block: a client states a block by its id and kind, so a
// slot that held blocks of several kinds keeps one of each.
type keptKey struct{ id, kind string }

// NewShadow holds body, the stored markdown of the document uuid, as its live
// state: parsed by codec and migrated (DocumentMigrator), each block read
// through its kind's processor in the codec's registry. A body that cannot be
// read is an error and makes no shadow: one holding less than the store does
// would write that over it.
func NewShadow(uuid, body string, codec *DocumentCodec, debounce time.Duration, onFlush func()) (*ShadowDocument, error) {
	// codec.Deserialize constructs every block via NewSieveBlock, which mints
	// an id for any id-less (marker-less) prose at construction — so the shadow's
	// tree is disciplined the moment it exists, with no separate mint sweep.
	blocks, err := codec.Deserialize(body)
	if err != nil {
		return nil, fmt.Errorf("document %s: %w", uuid, err)
	}
	// Lazy load-time migration: a legacy short handle becomes a UUID and
	// in-document refs follow it; a legacy asset URL is rewritten to the current
	// route; a legacy address or src attr on a reference block is rewritten to
	// its sieve:// uri, minted against this document's own uuid, and a root-level
	// reference face folds under its cache attr. This is the load
	// path — the one place minting can be followed by a save — which is why
	// DocumentMigrator is not run inside Deserialize.
	blocks, migrated := NewDocumentMigrator(codec.registry, false).Migrate(blocks, uuid)
	s := &ShadowDocument{
		LiveBlocks: LiveBlocks{Blocks: blocks, registry: codec.registry},
		UUID:       uuid,
		codec:      codec,
		debounce:   debounce,
		onFlush:    onFlush,
	}
	s.changed = s.resetDebounce
	s.debt.stored = domain.HashContent([]byte(body))
	s.debt.told = s.debt.owes(s.contentHash())
	if migrated {
		// The upgrade MUST reach disk, or a legacy document would mint different
		// ids on every open (or keep serving a dead asset route) and any address
		// taken from it would die — including a block id captured by a dispatched
		// job, whose result would then be applied to a block that no longer
		// exists. EditorService.open flushes synchronously on MigratedOnLoad;
		// arming the debounce here is the fallback for callers that construct a
		// shadow directly. Safe unlocked: nothing else holds s yet.
		logger.Info("migrate: document upgraded on load", "uuid", uuid, "blocks", len(blocks))
		s.migratedOnLoad = true
		s.armAutosave()
	}
	return s, nil
}

// MigratedOnLoad reports that a load-time migration changed this document —
// upgraded a block id, repaired a duplicate, or rewrote a legacy asset URL. The
// opener uses it to force the rewrite to disk immediately, so ids and asset
// routes are correct from the first open rather than from whenever the autosave
// next fires.
func (s *ShadowDocument) MigratedOnLoad() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.migratedOnLoad
}

// reparseDoc replaces the block tree from the given markdown (WYSIWYG only).
// Caller holds s.mu. The parser constructs every block via NewSieveBlock, so
// id-less prose arriving on the doc-update fallback is minted at construction —
// it can never reach ContentForSave id-less.
func (s *ShadowDocument) reparseDoc(md string) {
	if blocks, err := s.codec.Deserialize(md); err == nil {
		s.Blocks = blocks
	} else {
		logger.Warn("editor: reparse block doc failed", "uuid", s.UUID, "err", err)
	}
}

// deriveMarkdown derives the whole-doc markdown from the LIVE document. Caller
// holds s.mu; the transient DocView shares the slice read-only under that lock,
// so the single derivation logic lives on DocView.
func (s *ShadowDocument) deriveMarkdown() string {
	return DocView{ContainerAddressing: ContainerAddressing{UUID: s.UUID}, rawAuthoritative: s.rawAuthoritative, mdModeBuffer: s.mdModeBuffer, Blocks: s.Blocks, codec: s.codec, registry: s.registry}.deriveMarkdown()
}

// Export renders the LIVE document through generator: each block surviving the
// CALLER's filter, handed over with its MarkdownRepresentation (see deriveExport).
// Takes s.mu like deriveMarkdown; the transient DocView shares the slice read-only
// under the lock. Nil filter exports everything.
func (s *ShadowDocument) Export(filter BlockFilter, generator ExportGenerator) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return DocView{ContainerAddressing: ContainerAddressing{UUID: s.UUID}, rawAuthoritative: s.rawAuthoritative, mdModeBuffer: s.mdModeBuffer, Blocks: s.Blocks, codec: s.codec, registry: s.registry}.deriveExport(filter, generator)
}

func (s *ShadowDocument) SetMarkdown(md string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rawAuthoritative {
		s.mdModeBuffer = md
	} else {
		s.reparseDoc(md)
	}
	s.resetDebounce()
}

// ReplaceBlock swaps the top-level block with id for newBlock AT THE SAME INDEX,
// preserving its document position; a child is replaced only by the block
// holding it. It is the primitive promote-to-prose needs: update-block
// cannot change a block's Kind, and delete+insert would lose position. Returns
// false if no block with id exists. Caller must NOT hold s.mu.
func (s *ShadowDocument) ReplaceBlock(id string, newBlock domain.SieveBlock) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.Blocks {
		if s.Blocks[i].ID == id {
			s.keep(s.Blocks[i])
			s.Blocks[i] = newBlock
			s.resetDebounce()
			return true
		}
	}
	return false
}

// keep records b, which is leaving Blocks, as the block kept under its id and
// kind. Caller holds s.mu.
func (s *ShadowDocument) keep(b domain.SieveBlock) {
	if s.kept == nil {
		s.kept = map[keptKey]domain.SieveBlock{}
	}
	s.kept[keptKey{b.ID, b.Kind}] = b
}

// stated is the block a create-block or replace-block op puts in the list: the
// block kept under the op's id and kind when there is one, which is taken out of
// kept, and otherwise one built from the op's kind, id and attrs. Caller holds
// s.mu.
func (s *ShadowDocument) stated(op BlockOp) (domain.SieveBlock, bool) {
	key := keptKey{op.BlockID, op.Kind}
	if b, ok := s.kept[key]; ok {
		delete(s.kept, key)
		return b, true
	}
	return domain.NewSieveBlock(op.Kind, op.BlockID, op.Attrs), false
}

// ResolveAnchor returns the top-level index a block anchored at a takes in this
// document: one past the anchor block, 0 for the front, and AppendIndex both for
// an absent anchor and for one naming a block this document does not hold. See
// Anchor for why an unknown anchor appends rather than failing. Caller must NOT
// hold s.mu.
func (s *ShadowDocument) ResolveAnchor(a Anchor) int {
	if a.AfterBlockID == "" {
		if a.AtFront {
			return 0
		}
		return AppendIndex
	}
	if at := s.IndexOfBlock(a.AfterBlockID); at >= 0 {
		return at + 1
	}
	return AppendIndex
}

// saveDebt is what a document's content is compared with to say whether a save
// is owed: the hash of what the store holds. A save is owed exactly while the
// hash of what the document would write now is another, and that hash is taken
// when the question is asked, never kept. It has its own lock, taken last.
type saveDebt struct {
	mu sync.Mutex
	// stored is the store's hash of the content it holds (DocumentMeta's
	// ContentHash).
	stored string
	// writing is the hash of the content a save now being written took, while
	// saving is true.
	writing string
	saving  bool
	// told is what the document's owner was last told of whether a save is owed.
	// It decides only whether there is a change to tell, and answers nothing.
	told bool
}

// SaveTicket is the content a save is to write and what the document owed when
// it was taken.
type SaveTicket struct {
	// Content is what the save writes.
	Content string
	hash    string
	owed    bool
}

// owes reports whether a save is owed a document that would now write content
// of hash held; "" is a document that writes nothing. Content a save is now
// writing counts as stored, until that save fails or the document changes.
func (d *saveDebt) owes(held string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return held != "" && held != d.stored && !(d.saving && held == d.writing)
}

// tell records owed as told, and reports whether that is a change to tell.
func (d *saveDebt) tell(owed bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	changed := d.told != owed
	d.told = owed
	return changed
}

// contentHash is the store's hash of what the document would write now, and ""
// for a document with no codec, which writes nothing. The caller holds s.mu.
func (s *ShadowDocument) contentHash() string {
	if s.codec == nil && !s.rawAuthoritative {
		return ""
	}
	return domain.HashContent([]byte(s.deriveMarkdown()))
}

// Dirty reports whether the document holds content the store does not: it
// serialises the document as a save would and compares its hash with the
// stored one.
func (s *ShadowDocument) Dirty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.debt.owes(s.contentHash())
}

// StoredAs states the hash of the content the store holds for this document:
// its DocumentMeta's ContentHash, as loaded.
func (s *ShadowDocument) StoredAs(hash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.debt.mu.Lock()
	s.debt.stored = hash
	s.debt.mu.Unlock()
	s.tellOwed()
}

// SetOnOwedChanged registers who hears the answer of Dirty change because
// the document did: when it comes to hold content the store does not, and when
// it comes to hold what is stored again. A save ending is told by its caller.
// It is called on the goroutine of the call that changed the document, after
// that call has released the document's lock and before it returns, so it may
// call back into the document. Of two calls changing the document at once, each
// tells after its own release, so what it reads is the document as it then is.
func (s *ShadowDocument) SetOnOwedChanged(onOwedChanged func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onOwedChanged = onOwedChanged
}

// tellOwed has onOwedChanged told, once s.mu is released, when whether a save
// is owed is not what was last told. The caller holds s.mu.
func (s *ShadowDocument) tellOwed() {
	if s.debt.tell(s.debt.owes(s.contentHash())) && s.onOwedChanged != nil {
		s.mu.tellOnUnlock(s.onOwedChanged)
	}
}

// BeginSave is ContentForSave for a save that is about to be written, and the
// ticket that save is ended with. The caller holds the flush lock
// (WithFlushLock) from here to SaveWritten or SaveNotWritten.
func (s *ShadowDocument) BeginSave() SaveTicket {
	s.mu.Lock()
	defer s.mu.Unlock()
	content := s.deriveMarkdown()
	ticket := SaveTicket{Content: content, hash: domain.HashContent([]byte(content))}
	ticket.owed = s.debt.owes(s.contentHash())
	s.debt.mu.Lock()
	s.debt.writing, s.debt.saving = ticket.hash, true
	s.debt.mu.Unlock()
	// The save's caller tells how it ends: until then only a change to the
	// document is one to tell.
	s.debt.tell(false)
	return ticket
}

// SaveWritten ends the save ticket was begun for, whose content the store now
// holds under the hash stored: the saved document's ContentHash, never one
// worked out here. It reports settled: that a save which was owed is owed no
// longer, for the caller to tell.
func (s *ShadowDocument) SaveWritten(ticket SaveTicket, stored string) (settled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.debt.mu.Lock()
	s.debt.saving, s.debt.stored = false, stored
	s.debt.mu.Unlock()
	owed := s.debt.owes(s.contentHash())
	s.debt.tell(owed)
	return ticket.owed && !owed
}

// SaveNotWritten ends the save ticket was begun for, which wrote nothing. It
// reports reopened: that the content the save took is owed a save again, for
// the caller to tell, since whoever asked while it was being written was
// answered that it was not.
func (s *ShadowDocument) SaveNotWritten(ticket SaveTicket) (reopened bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.debt.mu.Lock()
	s.debt.saving = false
	s.debt.mu.Unlock()
	held := s.contentHash()
	owed := s.debt.owes(held)
	s.debt.tell(owed)
	return owed && held == ticket.hash
}

// resetDebounce is a change to the document: it tells onOwedChanged when the
// change is one to whether a save is owed, and arms the autosave. The caller
// holds s.mu.
func (s *ShadowDocument) resetDebounce() {
	s.tellOwed()
	s.armAutosave()
}

// armAutosave starts the debounce over. The caller holds s.mu.
func (s *ShadowDocument) armAutosave() {
	if s.onFlush == nil || s.closed {
		return
	}
	if s.timer != nil {
		s.timer.Stop()
	}
	d := s.debounce
	if d <= 0 {
		d = DefaultAutosaveDebounce
	}
	s.timer = time.AfterFunc(d, s.onFlush)
}

func (s *ShadowDocument) StopDebounce() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

// ContentForSave returns the content that should be written to disk: in markdown
// mode the raw buffer verbatim, in WYSIWYG the tree serialized fresh. Both come
// from deriveMarkdown — the single whole-doc markdown source.
func (s *ShadowDocument) ContentForSave() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deriveMarkdown()
}

// WithFlushLock runs fn holding the document's flush lock, serializing whole-document
// writes for this shadow against each other (the debounce, an explicit Flush, Close,
// and a background job's flush all funnel through here). The shadow owns *serializing*
// a flush — like it owns mu for tree ops — while the caller supplies *what* the flush
// does (the store I/O lives in EditorService; block must not depend on the store). fn
// may take mu itself (e.g. ContentForSave): flushMu is a distinct lock, so no
// reentrancy, and the slow I/O never blocks tree mutations.
func (s *ShadowDocument) WithFlushLock(fn func() error) error {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()
	return fn()
}

// ApplyOp applies a granular block mutation to the live tree, taking s.mu and
// arming the debounce. The wire layer's single entry point for block ops.
func (s *ShadowDocument) ApplyOp(op BlockOp) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.applyOpTo(op); err != nil {
		return err
	}
	s.resetDebounce()
	return nil
}

// AppendIndex is the document position meaning "after everything else".
const AppendIndex = -1

// Anchor names where a created block lands: by the id of the block it follows,
// never by a position. A client's position is derived from a document state that
// is always at least one round trip behind this one, so the wire carries the
// anchor and the authority resolves it — see ShadowDocument.ResolveAnchor.
//
// At most one field is set, and neither set means APPEND. AfterBlockID wins if
// both are.
//
// An AfterBlockID this document does not hold APPENDS, deliberately: the anchor
// named a block that has since been deleted, and the end of the document is
// where a block whose neighbour is gone belongs. Refusing the op would lose the
// content the user just made.
type Anchor struct {
	AfterBlockID string `json:"afterBlockId,omitempty" doc:"insert after this block; an id the document does not hold appends"`
	AtFront      bool   `json:"atFront,omitempty" doc:"insert at position 0; ignored when afterBlockId is set"`
}

// OpType is which change a BlockOp makes.
type OpType string

const (
	// OpCreateBlock puts a new block into the top-level order where the op's
	// Anchor names.
	OpCreateBlock OpType = "create-block"
	// OpUpdateBlock merges the op's Attrs into the block it names, at any depth;
	// its Aliases, when present, replace the block's.
	OpUpdateBlock OpType = "update-block"
	// OpReplaceBlock states the block it names whole, under the op's Kind.
	OpReplaceBlock OpType = "replace-block"
	// OpDeleteBlock removes the block it names from the top-level order.
	OpDeleteBlock OpType = "delete-block"
	// OpSetOrder installs the op's Order as the complete top-level order.
	OpSetOrder OpType = "set-order"
	// OpMove moves the block it names to the op's Index in the top-level order.
	OpMove OpType = "move"
	// OpReorder is OpMove.
	OpReorder OpType = "reorder"
)

// BlockOp is a granular mutation of the BlockDoc tree, carried over the wire
// (Stage C, spec §4). One op == one user-visible block change.
type BlockOp struct {
	Type    OpType `json:"type"`
	BlockID string `json:"blockId"`
	Kind    string `json:"kind,omitempty"`
	// Attrs is the block's payload bag — uniform across kinds. Every kind's body
	// rides here (prose's at Attrs["content"], code's at Attrs["source"]); there is
	// no kind-special-cased Content field. update merges it, create constructs from it.
	Attrs   map[string]interface{} `json:"attrs,omitempty"`
	Aliases []string               `json:"aliases,omitempty"`
	// Index is the RESOLVED top-level position: move/reorder's destination, and
	// create-block's landing place. create-block does not read it off the wire —
	// the wire names an Anchor, which the boundary resolves into this field before
	// the op reaches the tree.
	Index int `json:"index"`
	// Anchor is create-block's position AS THE WIRE STATES IT.
	Anchor
	ParentID string `json:"parentId,omitempty"`
	// Order is the COMPLETE top-level block order a set-order op installs, newest
	// first position to last. It is the whole order rather than a delta because
	// applying it is idempotent: a duplicate or out-of-sequence op lands the
	// document in the same place, so the op is safe to send last in a batch that
	// also created or deleted blocks.
	Order []string `json:"order,omitempty" doc:"set-order only: the complete top-level block id order to install"`
}

// applyOpTo mutates the ordered block slice in place according to op. It returns
// an error (never silently no-ops) so callers can surface failures. Pure slice
// logic — no locks, no debounce. Use ShadowDocument.ApplyOp for the live tree.
//
// update-block names any block, a child at any depth included. The structural
// ops — create, replace, delete, move, set-order — act on the top-level order
// alone: a child is placed, replaced or removed only by the block holding it.
func (s *ShadowDocument) applyOpTo(op BlockOp) error {
	switch op.Type {
	case OpUpdateBlock:
		b := s.findBlock(op.BlockID)
		if b == nil {
			return fmt.Errorf("update-block: block %q not found", op.BlockID)
		}
		// One block-patch semantic for every kind: attrs MERGE (a partial patch keeps
		// existing keys), aliases REPLACE when present. Prose's body is just
		// Attrs["content"], carried in the merge like any other key — no kind branch.
		b.Merge(domain.SieveBlock{Attrs: op.Attrs, Aliases: op.Aliases})
		return nil

	case OpReplaceBlock:
		// The slot takes the stated block whole — a change of kind cannot be a
		// merge, because the old kind's payload means nothing to the new one. A
		// block built from the op keeps the slot's aliases.
		b := s.findBlockIn(op.BlockID)
		if b == nil {
			return fmt.Errorf("replace-block: block %q not found", op.BlockID)
		}
		current := *b
		var restored bool
		if *b, restored = s.stated(op); !restored {
			b.Aliases = current.Aliases
		}
		s.keep(current)
		return nil

	case OpCreateBlock:
		// create-block is a construction point: route through the factory so an
		// op with no blockId gets one minted (given an id or generate one) rather
		// than admitting an id-less block. The frontend normally supplies the id.
		// The payload (incl. prose's content) rides in op.Attrs; a kept block is
		// put back instead, with its own aliases.
		if op.ParentID != "" {
			return fmt.Errorf("create-block: a block is created in the top-level order, not into parent %q", op.ParentID)
		}
		nb, restored := s.stated(op)
		if !restored {
			nb.Aliases = op.Aliases
		}
		s.insertBlockAt(op.Index, nb)
		return nil

	case OpDeleteBlock:
		removed, ok := s.removeBlock(op.BlockID)
		if !ok {
			return fmt.Errorf("delete-block: block %q not found", op.BlockID)
		}
		s.keep(removed)
		return nil

	case OpSetOrder:
		return s.setOrder(op.Order)

	case OpMove, OpReorder:
		if op.ParentID != "" {
			return fmt.Errorf("move: a block is moved in the top-level order, not into parent %q", op.ParentID)
		}
		removed, ok := s.removeBlock(op.BlockID)
		if !ok {
			return fmt.Errorf("move: block %q not found", op.BlockID)
		}
		s.insertBlockAt(op.Index, removed)
		return nil

	default:
		return fmt.Errorf("unknown block op type %q", op.Type)
	}
}

// setOrder rearranges the top-level blocks into exactly the given id order. It is
// a PERMUTATION and refuses anything else: the op replaces the whole order, so a
// list that omits a block, names an unknown one, or repeats one would silently
// drop content — the difference between a reorder and a mass delete. Nothing is
// mutated unless the whole order validates. ASSUMES s.mu is held by the caller.
func (s *ShadowDocument) setOrder(order []string) error {
	if len(order) != len(s.Blocks) {
		return fmt.Errorf("set-order: names %d blocks, document has %d", len(order), len(s.Blocks))
	}
	byID := make(map[string]domain.SieveBlock, len(s.Blocks))
	for _, b := range s.Blocks {
		byID[b.ID] = b
	}
	reordered := make([]domain.SieveBlock, 0, len(order))
	seen := make(map[string]bool, len(order))
	for _, id := range order {
		b, ok := byID[id]
		if !ok {
			return fmt.Errorf("set-order: block %q not found", id)
		}
		if seen[id] {
			return fmt.Errorf("set-order: block %q named twice", id)
		}
		seen[id] = true
		reordered = append(reordered, b)
	}
	s.Blocks = reordered
	return nil
}

// removeBlock deletes the top-level block with id, returning the removed block
// and whether it was found.
func (s *ShadowDocument) removeBlock(id string) (domain.SieveBlock, bool) {
	for i := range s.Blocks {
		if (s.Blocks)[i].ID == id {
			removed := (s.Blocks)[i]
			s.Blocks = append((s.Blocks)[:i], (s.Blocks)[i+1:]...)
			return removed, true
		}
	}
	return domain.SieveBlock{}, false
}

// insertBlockAt inserts b at index in the top-level order. AppendIndex — and any other
// negative index — appends, matching what an unresolved Anchor means; an index
// past the end clamps there (a robustness choice — the wire layer may send a
// stale index).
func (s *ShadowDocument) insertBlockAt(index int, b domain.SieveBlock) {
	if index < 0 || index > len(s.Blocks) {
		index = len(s.Blocks)
	}
	s.Blocks = append(s.Blocks, domain.SieveBlock{})
	copy(s.Blocks[index+1:], s.Blocks[index:])
	s.Blocks[index] = b
}

// findBlockIn returns a pointer to the top-level block with the given ID, or
// nil. The pointer aliases the live slice so callers can mutate it.
func (s *ShadowDocument) findBlockIn(id string) *domain.SieveBlock {
	for i := range s.Blocks {
		if s.Blocks[i].ID == id {
			return &s.Blocks[i]
		}
	}
	return nil
}
