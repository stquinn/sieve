package block

import (
	"fmt"
	"maps"
	"reflect"
	"slices"

	"sieve/sieve/domain"
)

// ShadowNotebook holds the live state of one open notebook: its pages, in order,
// as the client is told them, each with its kind's SteadyAttrs filled where it
// lacks them (Registry.Steady), held as a document's and a chat's blocks are
// (the embedded LiveBlocks); and, under the same lock, the notebook's uuid,
// name, summary, own facts, own assets and version. A notebook is written by its service alone:
// the shadow never saves, and takes what the service holds through Adopt.
type ShadowNotebook struct {
	LiveBlocks
	uuid    string
	name    string
	summary string
	facts   map[string]interface{}
	held    []string
	version int
}

var (
	_ JobHolder     = (*ShadowNotebook)(nil)
	_ ContainerView = NotebookView{}
)

// NewShadowNotebook holds nb as the live state of the notebook it is.
func NewShadowNotebook(nb *domain.Notebook) *ShadowNotebook {
	s := &ShadowNotebook{uuid: nb.UUID()}
	s.hold(nb)
	return s
}

// UUID is the notebook's identity.
func (s *ShadowNotebook) UUID() string { return s.uuid }

// Name is what the notebook is called, as last held, without a fallback: ""
// when it has neither a given name nor a title (domain.Notebook.PlainName).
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

// Facts are the notebook's own facts, as last held, as a copy of the top level.
func (s *ShadowNotebook) Facts() map[string]interface{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.facts)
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
	// NotebookFactsChanged is the notebook's own facts, which changed: Facts.
	NotebookFactsChanged NotebookChangeKind = "facts-changed"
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
	// NotebookRenamed is what the notebook is now called, which changed: Name,
	// as ShadowNotebook.Name answers it.
	NotebookRenamed NotebookChangeKind = "renamed"
)

// NotebookChange is one thing that changed when a ShadowNotebook adopted a
// notebook. Kind says which fields it carries.
type NotebookChange struct {
	Kind   NotebookChangeKind
	Facts  map[string]interface{}
	PageID string
	Page   domain.SieveBlock
	Index  int
	Order  []string
	Name   string
}

// Adopt makes nb, the same notebook loaded afresh, what the shadow holds, and
// returns what changed, computed under the lock, in the order it is to be told:
// the own facts when they changed; then each page removed, in the old order;
// then each page created, in the new order, with its index; then the new order
// when the pages held before and after stand in another order; then each page
// held before and after whose attrs changed, in the new order; then the name
// when it changed. Nothing is told of what did not change. A page's attrs are
// compared as the client is told them, its SteadyAttrs filled. A notebook of
// another uuid is refused and nothing is changed.
func (s *ShadowNotebook) Adopt(nb *domain.Notebook) ([]NotebookChange, error) {
	if nb.UUID() != s.uuid {
		return nil, fmt.Errorf("notebook %s: cannot adopt notebook %s", s.uuid, nb.UUID())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	wasFacts, wasName, was := s.facts, s.name, s.Blocks
	s.hold(nb)
	var changes []NotebookChange
	if !reflect.DeepEqual(wasFacts, s.facts) {
		changes = append(changes, NotebookChange{Kind: NotebookFactsChanged, Facts: maps.Clone(s.facts)})
	}
	changes = append(changes, s.pageChanges(was, s.Blocks)...)
	if s.name != wasName {
		changes = append(changes, NotebookChange{Kind: NotebookRenamed, Name: s.name})
	}
	return changes, nil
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

// hold makes nb what the shadow holds. Caller holds s.mu, or is the constructor.
func (s *ShadowNotebook) hold(nb *domain.Notebook) {
	registry := GlobalRegistry()
	pages := nb.Pages()
	s.Blocks = make([]domain.SieveBlock, len(pages))
	for i, page := range pages {
		s.Blocks[i] = registry.Steady(page)
	}
	s.name, s.summary, s.facts, s.version = nb.PlainName(), nb.Summary(), nb.Facts(), nb.Version()
	s.held = nb.HeldAssets()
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
	return target.Clone(), NewNotebookView(s.uuid, s.name, s.summary, pages), true
}

// NewNotebookView is the view of the notebook uuid, called name and about
// summary, holding pages in order.
func NewNotebookView(uuid, name, summary string, pages []domain.SieveBlock) NotebookView {
	return NotebookView{ContainerAddressing: ContainerAddressing{UUID: uuid}, Name: name, Summary: summary, Pages: pages}
}

// NotebookView is an immutable snapshot of a notebook, taken when a job is
// described: what it is called, what it is about, and its pages in order.
type NotebookView struct {
	ContainerAddressing
	Name    string
	Summary string
	Pages   []domain.SieveBlock
}

// Block returns the page the notebook holds under id. An empty id is never
// found.
func (v NotebookView) Block(id string) (domain.SieveBlock, bool) {
	if id == "" {
		return domain.SieveBlock{}, false
	}
	for _, page := range v.Pages {
		if page.ID == id {
			return page, true
		}
	}
	return domain.SieveBlock{}, false
}

// WholeContext is the empty context, as a chat's: a notebook is given to an AI
// by its address, not as one context.
func (v NotebookView) WholeContext(BlockFilter) AIContext { return AIContext{} }

// ConversationBefore answers, as a document's view does, that a notebook orders
// no conversation: no ids, and false.
func (v NotebookView) ConversationBefore(string) ([]string, bool) { return nil, false }

// Batch is id alone, as in a document's view: a notebook folds no block into
// another's run.
func (v NotebookView) Batch(id string) []string { return []string{id} }
