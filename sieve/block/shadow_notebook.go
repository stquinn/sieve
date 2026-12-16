package block

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sync"
	"time"

	"sieve/sieve/domain"
)

// ErrJobRunning is a block asked to run its job again while it runs.
var ErrJobRunning = errors.New("its job is running")

// ShadowNotebook holds the live state of one open notebook: its pages, in order,
// as the client is told them, each with its kind's SteadyAttrs filled where it
// lacks them (Registry.Steady), held as a document's and a chat's blocks are
// (the embedded LiveBlocks); and, under the same lock, the notebook's uuid,
// name, summary, .meta, own assets and version.
//
// A notebook is written by its service alone, and the shadow is never saved
// whole. The jobs of its pages run against it through the job protocol, and
// each write the protocol makes to a page is kept, in order, until it is stored:
// Unstored is those writes as an edit of the notebook as stored, which its
// service applies, and Stored forgets them once it has. What the service holds
// is taken through Adopt, with every write not yet stored laid over it, so the
// shadow never goes back on a claim.
type ShadowNotebook struct {
	LiveBlocks
	uuid    string
	name    string
	summary string
	meta    domain.NotebookMeta
	held    []string
	version int
	// unstored are the job protocol's writes to the pages not yet stored, in the
	// order made.
	unstored []pageWrite
	// saveMu serializes the storing of unstored (WithSaveLock). It is separate
	// from mu so the store I/O never blocks a job writing into a page.
	saveMu sync.Mutex
}

// pageWrite is one write the job protocol made to block, the page or an element
// of page: attrs set, then keys deleted.
type pageWrite struct {
	page, block string
	set         map[string]interface{}
	del         []string
}

var (
	_ JobHolder     = (*ShadowNotebook)(nil)
	_ ContainerView = NotebookView{}
)

// NewShadowNotebook holds nb as the live state of the notebook it is, each page
// read through its kind's processor in registry.
func NewShadowNotebook(nb *domain.Notebook, registry *Registry) *ShadowNotebook {
	s := &ShadowNotebook{LiveBlocks: LiveBlocks{registry: registry}, uuid: nb.UUID()}
	s.hold(nb)
	return s
}

// UUID is the notebook's identity.
func (s *ShadowNotebook) UUID() string { return s.uuid }

// Name is what the notebook is called, as last held (domain.Notebook.Name).
func (s *ShadowNotebook) Name() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.name
}

// Summary is what the notebook is about, as last held (domain.Notebook.Summary).
func (s *ShadowNotebook) Summary() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.summary
}

// Meta is the notebook's .meta, as last held (domain.Notebook.NotebookMeta), as
// a copy.
func (s *ShadowNotebook) Meta() domain.NotebookMeta {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.meta)
}

// HeldAssets are the keys of the assets the notebook holds itself, as last held
// (domain.Notebook.HeldAssets), as a copy.
func (s *ShadowNotebook) HeldAssets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.held)
}

// Version is the store's version of the notebook as last held.
func (s *ShadowNotebook) Version() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// NotebookChangeKind is what one NotebookChange tells.
type NotebookChangeKind string

const (
	// NotebookPageRemoved is a page the notebook no longer holds: PageID.
	NotebookPageRemoved NotebookChangeKind = "page-removed"
	// NotebookPageCreated is a page the notebook now holds and did not: Page,
	// at Index in the new order.
	NotebookPageCreated NotebookChangeKind = "page-created"
	// NotebookPagesReordered is the new order, every page's id: Order. It is
	// told when the pages held both before and after stand in another order.
	NotebookPagesReordered NotebookChangeKind = "pages-reordered"
	// NotebookPageUpdated is a page held before and after whose attrs changed:
	// Page, as it is now.
	NotebookPageUpdated NotebookChangeKind = "page-updated"
)

// NotebookChange is one thing that changed when a ShadowNotebook adopted a
// notebook. Kind says which fields it carries.
type NotebookChange struct {
	Kind   NotebookChangeKind
	PageID string
	Page   domain.SieveBlock
	Index  int
	Order  []string
}

// Adopt makes nb, the same notebook loaded afresh, what the shadow holds, and
// returns what of its pages changed, computed under the lock, in the order it is
// to be told: each page removed, in the old order; then each page created, in the new order,
// with its index; then the new order when the pages held before and after stand
// in another order; then each page held before and after whose attrs changed,
// in the new order. Nothing is told of what did not change. A page's attrs are
// compared as the client is told them, its SteadyAttrs filled. A notebook of
// another uuid is refused and nothing is changed.
func (s *ShadowNotebook) Adopt(nb *domain.Notebook) ([]NotebookChange, error) {
	if nb.UUID() != s.uuid {
		return nil, fmt.Errorf("notebook %s: cannot adopt notebook %s", s.uuid, nb.UUID())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	was := s.Blocks
	s.hold(nb)
	for _, w := range s.unstored {
		s.lay(w)
	}
	return s.pageChanges(was, s.Blocks), nil
}

// TryDispatch claims the run of the block id as LiveBlocks.TryDispatch does,
// the claim kept to be stored.
func (s *ShadowNotebook) TryDispatch(id, job string, deadline time.Time) (domain.SieveBlock, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	claimed, ok := s.claim(id, job, deadline)
	if ok {
		s.record(pageWrite{block: id, set: map[string]interface{}{
			"status": string(domain.BlockStatusDispatched), JobAttr: job, JobDeadlineAttr: claimed.Attrs[JobDeadlineAttr]}})
	}
	return claimed, ok
}

// Requeue makes the block id PENDING again as LiveBlocks.Requeue does, kept to
// be stored. A block whose job is running (DISPATCHED) is refused, so that a
// page's job is claimed once however many ask for it.
func (s *ShadowNotebook) Requeue(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.findBlock(id)
	if b == nil {
		return fmt.Errorf("holds no such block %q", id)
	}
	if b.Status() == domain.BlockStatusDispatched {
		return fmt.Errorf("notebook %s: %q: %w", s.uuid, id, ErrJobRunning)
	}
	patch := s.requeued(id)
	s.patch(patch)
	s.record(pageWrite{block: id, set: patch.Attrs})
	return nil
}

// PatchBlock merges patch into the block it names and drops the attrs named in
// deletes as LiveBlocks.PatchBlock does, kept to be stored, and reports whether
// it did.
func (s *ShadowNotebook) PatchBlock(patch domain.SieveBlock, deletes ...string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.patch(patch, deletes...) {
		return false
	}
	s.record(pageWrite{block: patch.ID, set: maps.Clone(patch.Attrs), del: slices.Clone(deletes)})
	return true
}

// AppendElement writes el into the block id as LiveBlocks.AppendElement does,
// the element list it then holds kept to be stored.
func (s *ShadowNotebook) AppendElement(id, key string, el domain.SieveBlock, startOver bool) (domain.SieveBlock, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	blk, err := s.appendElement(id, key, el, startOver)
	if err != nil {
		return domain.SieveBlock{}, err
	}
	s.record(pageWrite{block: id, set: map[string]interface{}{key: s.findBlock(id).Attrs[key]}})
	return blk, nil
}

// UpdateJobs makes every stuck block PENDING again (LiveBlocks.stuck), each
// reset kept to be stored, and returns their ids. It does no more than that:
// only a page's job runs in a notebook, never an element's, and a page's
// transcription is run when PageTranscripts asks for it, so neither an
// out-of-date element nor a page left PENDING is due here.
func (s *ShadowNotebook) UpdateJobs(threshold time.Duration, running func(id string) bool) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	stuck := s.resetStuck(threshold, running)
	for _, id := range stuck {
		s.record(pageWrite{block: id, set: map[string]interface{}{"status": string(domain.BlockStatusPending)}})
	}
	return stuck
}

// record keeps w, a write just made to the live pages, to be stored, naming the
// page that is or holds its block, and fills that page's SteadyAttrs again.
// Caller holds s.mu.
func (s *ShadowNotebook) record(w pageWrite) {
	_, top := s.locate(s.Blocks, w.block)
	if top == nil {
		return
	}
	w.page = top.ID
	s.unstored = append(s.unstored, w)
	*top = s.registry.Steady(*top)
}

// lay makes w, a write not yet stored, again on the live pages. Caller holds
// s.mu.
func (s *ShadowNotebook) lay(w pageWrite) {
	for i := range s.Blocks {
		if s.Blocks[i].ID == w.page {
			s.write(&s.Blocks[i], w)
			s.Blocks[i] = s.registry.Steady(s.Blocks[i])
			return
		}
	}
}

// write makes w on page, the page it names.
func (s *ShadowNotebook) write(page *domain.SieveBlock, w pageWrite) {
	target := page
	if w.block != page.ID {
		if target, _ = s.registry.Find([]domain.SieveBlock{*page}, w.block); target == nil {
			return
		}
	}
	target.Merge(domain.SieveBlock{Attrs: w.set})
	for _, key := range w.del {
		delete(target.Attrs, key)
	}
}

// Unstored is an edit that makes every write the job protocol has made to the
// pages and not yet stored, in the order made, on the notebook it is given —
// the notebook as stored, inside its service's Update — and how many writes it
// makes. A write to a page that notebook does not hold is dropped.
func (s *ShadowNotebook) Unstored() (func(*domain.Notebook), int) {
	s.mu.Lock()
	writes := slices.Clone(s.unstored)
	s.mu.Unlock()
	return func(nb *domain.Notebook) {
		for _, w := range writes {
			nb.EditPage(w.page, func(page *domain.SieveBlock) { s.write(page, w) })
		}
	}, len(writes)
}

// Stored forgets the first n writes Unstored answered, which are stored.
func (s *ShadowNotebook) Stored(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unstored = slices.Clone(s.unstored[min(n, len(s.unstored)):])
}

// WithSaveLock runs fn holding the notebook's save lock, so two stores of its
// unstored writes never interleave. fn may take the notebook's block lock
// itself.
func (s *ShadowNotebook) WithSaveLock(fn func() error) error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	return fn()
}

// pageChanges are how the pages was became now, in the order Adopt tells them.
// Caller holds s.mu.
func (s *ShadowNotebook) pageChanges(was, now []domain.SieveBlock) []NotebookChange {
	var changes []NotebookChange
	before := make(map[string]domain.SieveBlock, len(was))
	for _, page := range was {
		before[page.ID] = page
	}
	after := make(map[string]bool, len(now))
	for _, page := range now {
		after[page.ID] = true
	}
	var kept []string
	for _, page := range was {
		if after[page.ID] {
			kept = append(kept, page.ID)
		} else {
			changes = append(changes, NotebookChange{Kind: NotebookPageRemoved, PageID: page.ID})
		}
	}
	var keptNow []string
	for i, page := range now {
		if _, held := before[page.ID]; held {
			keptNow = append(keptNow, page.ID)
		} else {
			changes = append(changes, NotebookChange{Kind: NotebookPageCreated, Page: page.Clone(), Index: i})
		}
	}
	if !slices.Equal(kept, keptNow) {
		order := make([]string, len(now))
		for i, page := range now {
			order[i] = page.ID
		}
		changes = append(changes, NotebookChange{Kind: NotebookPagesReordered, Order: order})
	}
	for _, page := range now {
		if old, held := before[page.ID]; held && !reflect.DeepEqual(old.Attrs, page.Attrs) {
			changes = append(changes, NotebookChange{Kind: NotebookPageUpdated, Page: page.Clone()})
		}
	}
	return changes
}

// hold makes nb what the shadow holds, its pages migrated as every container's
// blocks are on load (DocumentMigrator), each page keeping the id the tablet
// gave it (NewDocumentMigrator, keeping the top-level ids). What the migration changed in a
// page is kept to be stored, as a write the job protocol made is. Caller holds
// s.mu, or is the constructor.
func (s *ShadowNotebook) hold(nb *domain.Notebook) {
	stored := nb.Pages()
	pages, _ := NewDocumentMigrator(s.registry, true).Migrate(stored, nb.UUID())
	s.Blocks = make([]domain.SieveBlock, len(pages))
	for i, page := range pages {
		if w, changed := s.migrationOf(stored[i], page); changed {
			s.unstored = append(s.unstored, w)
		}
		s.Blocks[i] = s.registry.Steady(page)
	}
	s.name, s.summary, s.meta, s.version = nb.Name(), nb.Summary(), nb.NotebookMeta(), nb.Version()
	s.held = nb.HeldAssets()
}

// migrationOf is the write that makes stored, a page as its notebook stores it,
// into migrated, the same page migrated: every attr migrated holds that stored
// does not hold alike, and every key stored holds that migrated does not; false
// when the migration left the page as it was. The values set share nothing with
// migrated.
func (s *ShadowNotebook) migrationOf(stored, migrated domain.SieveBlock) (pageWrite, bool) {
	w := pageWrite{page: migrated.ID, block: migrated.ID, set: map[string]interface{}{}}
	for k, v := range migrated.Clone().Attrs {
		if was, held := stored.Attrs[k]; !held || !reflect.DeepEqual(was, v) {
			w.set[k] = v
		}
	}
	for k := range stored.Attrs {
		if _, held := migrated.Attrs[k]; !held {
			w.del = append(w.del, k)
		}
	}
	return w, len(w.set) > 0 || len(w.del) > 0
}

// SnapshotForJob returns, under one lock, a deep copy of the block blockID (a
// page, or an element of one) and a NotebookView of every page, or false if the
// notebook holds no such block.
func (s *ShadowNotebook) SnapshotForJob(blockID string) (domain.SieveBlock, ContainerView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	target, _ := s.locate(s.Blocks, blockID)
	if target == nil {
		return domain.SieveBlock{}, nil, false
	}
	pages := make([]domain.SieveBlock, len(s.Blocks))
	for i := range s.Blocks {
		pages[i] = s.Blocks[i].Clone()
	}
	return target.Clone(), NewNotebookView(s.uuid, s.name, s.summary, pages, s.registry), true
}

// NewNotebookView is the view of the notebook uuid, called name and about
// summary, holding pages in order, each read through its kind's processor in
// registry.
func NewNotebookView(uuid, name, summary string, pages []domain.SieveBlock, registry *Registry) NotebookView {
	return NotebookView{ContainerAddressing: ContainerAddressing{UUID: uuid}, Name: name, Summary: summary, Pages: pages, registry: registry}
}

// NotebookView is an immutable snapshot of a notebook, taken when a job is
// described: what it is called, what it is about, and its pages in order.
type NotebookView struct {
	ContainerAddressing
	Name     string
	Summary  string
	Pages    []domain.SieveBlock
	registry *Registry
}

// Block returns the block the notebook holds under id: a page, or a block a page
// holds, at any depth. An empty id is never found.
func (v NotebookView) Block(id string) (domain.SieveBlock, bool) {
	if id == "" {
		return domain.SieveBlock{}, false
	}
	if found, _ := v.registry.Find(v.Pages, id); found != nil {
		return *found, true
	}
	return domain.SieveBlock{}, false
}

// WholeContext is the empty context: no job asks about a whole notebook, which
// is read whole by its address, through the Router, as its node's body.
func (v NotebookView) WholeContext(BlockFilter) AIContext { return AIContext{} }

// ConversationBefore answers, as a document's view does, that a notebook orders
// no conversation: no ids, and false.
func (v NotebookView) ConversationBefore(string) ([]string, bool) { return nil, false }

// Batch is id alone, as in a document's view: a notebook folds no block into
// another's run.
func (v NotebookView) Batch(id string) []string { return []string{id} }
