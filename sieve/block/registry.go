package block

import (
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"
	"sync"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/domain"
)

// Registry is the processor of each block kind of one library, and the owner of
// every reading of a block that depends on what its kind's processor can do. It
// is made empty (NewRegistry) and filled by the composition root, which
// registers every processor before the registry is handed to anything that
// reads blocks.
type Registry struct {
	mu sync.RWMutex
	// byKind is each registered processor under its kind.
	byKind map[string]BlockProcessor
	// ordered is the registered processors in registration order, which is
	// paste-match priority.
	ordered []BlockProcessor
}

// NewRegistry makes a registry with no processor registered.
func NewRegistry() *Registry {
	return &Registry{byKind: map[string]BlockProcessor{}}
}

// Register registers processor under its kind. Registration order sets
// paste-match priority, so a more specific kind is registered first; a kind
// registered again keeps its place and takes the new processor.
//
// It panics when a fence tag processor answers to (its Shapes: its kind and
// every declared alias) is already claimed by a processor registered under
// another kind: two kinds owning one on-disk head would mangle a document on its
// next load.
func (r *Registry) Register(processor BlockProcessor) {
	r.mu.Lock()
	defer r.mu.Unlock()
	kind := processor.Kind()
	r.assertNoFenceTagCollision(kind, processor)
	r.byKind[kind] = processor
	for i, p := range r.ordered {
		if p.Kind() == kind {
			r.ordered[i] = processor
			return
		}
	}
	r.ordered = append(r.ordered, processor)
}

// assertNoFenceTagCollision panics when any shape processor declares shares
// its Kind (the on-disk head) with a shape declared by a processor registered
// under another kind. Caller holds r.mu.
func (r *Registry) assertNoFenceTagCollision(kind string, processor BlockProcessor) {
	for _, s := range processor.Shapes() {
		if s.Kind == "" {
			continue
		}
		for _, p := range r.ordered {
			if p.Kind() == kind {
				continue
			}
			for _, existing := range p.Shapes() {
				if existing.Kind == s.Kind {
					panic(fmt.Sprintf("block: Register(%q): fence tag %q already claimed by processor %q",
						kind, s.Kind, p.Kind()))
				}
			}
		}
	}
}

// Get returns the registered processor for kind, or nil.
func (r *Registry) Get(kind string) BlockProcessor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.byKind[kind]
}

// Ordered returns the registered processors in registration order, which is
// paste-match priority, as a list the caller owns.
func (r *Registry) Ordered() []BlockProcessor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.ordered)
}

// Walk visits every block of blocks, each top-level block and the children it
// holds at any depth (BlockParent), in document order: a block, then its
// children, before its next sibling. Each visit is the block and its holders,
// the blocks that hold it, outermost first; a top-level block has none. Breaking
// out of the loop stops the walk.
//
// A top-level block is the element of blocks itself, and a child carries the
// attrs map stored in its holder's payload, so a write through a visited block
// lands in blocks. holders is valid until the next visit; a caller keeping it
// copies it.
//
// It takes no lock: the caller holds whatever guards blocks, for the whole
// loop.
func (r *Registry) Walk(blocks []domain.SieveBlock) iter.Seq2[*domain.SieveBlock, []*domain.SieveBlock] {
	return func(yield func(*domain.SieveBlock, []*domain.SieveBlock) bool) {
		for i := range blocks {
			if !r.walk(&blocks[i], nil, yield) {
				return
			}
		}
	}
}

// walk visits b, held by holders, and then its children, and reports whether the
// walk goes on.
func (r *Registry) walk(b *domain.SieveBlock, holders []*domain.SieveBlock, yield func(*domain.SieveBlock, []*domain.SieveBlock) bool) bool {
	if !yield(b, slices.Clip(holders)) {
		return false
	}
	parent, ok := r.Get(b.Kind).(BlockParent)
	if !ok {
		return true
	}
	holders = append(holders, b)
	for _, child := range parent.Children(b) {
		if !r.walk(child, holders, yield) {
			return false
		}
	}
	return true
}

// Find returns the first block of blocks, in Walk's order, whose id is id, and
// its holders outermost first (a copy the caller owns); nil when blocks holds no
// such block at any depth. It takes no lock, as Walk takes none.
func (r *Registry) Find(blocks []domain.SieveBlock, id string) (found *domain.SieveBlock, holders []*domain.SieveBlock) {
	for b, held := range r.Walk(blocks) {
		if b.ID == id {
			return b, slices.Clone(held)
		}
	}
	return nil, nil
}

// Rewrite returns blocks with rewrite run over every block they hold, each
// top-level block and its children at any depth, in Walk's order, and whether
// rewrite changed any. rewrite is handed a block and its holders (as Walk hands
// them), writes any change into the block's own Attrs map in place, and reports
// whether it changed it.
//
// blocks is never written: rewrite runs over a deep copy of each top-level block
// (domain.SieveBlock.Clone), so a write into a child's attrs lands in the copy's
// payload. A top-level block rewrite left alone is returned as it was given.
func (r *Registry) Rewrite(blocks []domain.SieveBlock, rewrite func(b *domain.SieveBlock, holders []*domain.SieveBlock) bool) ([]domain.SieveBlock, bool) {
	if len(blocks) == 0 {
		return blocks, false
	}
	out := make([]domain.SieveBlock, len(blocks))
	changed := false
	for i := range blocks {
		copied := []domain.SieveBlock{blocks[i].Clone()}
		dirty := false
		for b, holders := range r.Walk(copied) {
			if rewrite(b, holders) {
				dirty = true
			}
		}
		if dirty {
			out[i], changed = copied[0], true
		} else {
			out[i] = blocks[i]
		}
	}
	return out, changed
}

// CopyChildren makes each of children, the children of a parent being copied
// out of container source into container target, a copy of itself, written
// over the child in the parent's payload. A child is built as a top-level block
// is pasted from its own view: its kind's processor builds it from a
// sieve/<kind> view of its attrs stamped with source, under ActionPaste
// (Transform, then InitAttrs), under a new id. Whatever the child holds of
// source is therefore its kind's to copy or make afresh. A child that is itself
// a parent copies its own children the same way when its kind's Transform copies
// them (CopyChildrenOf), as every parent kind's does, so every block
// below the parent is a copy at any depth.
//
// A child whose kind has no processor, or whose processor builds nothing from
// its view, keeps its attrs, and it and every block it holds get new ids.
func (r *Registry) CopyChildren(children []*domain.SieveBlock, source, target string) {
	for _, child := range children {
		id := ident.New()
		copied, ok := r.copyOf(*child, source, target, id)
		if !ok {
			held := []domain.SieveBlock{*child}
			for b := range r.Walk(held) {
				b.Reidentify(ident.New())
			}
			*child = held[0]
			continue
		}
		clear(child.Attrs)
		maps.Copy(child.Attrs, copied)
		child.Reidentify(id)
	}
}

// CopyChildrenOf makes each child attrs holds a copy of itself (CopyChildren),
// copied out of e's SourceContainer, or out of container when e does not say.
// attrs are those of a new block of parent's kind, made in container from e
// (ContentEntry.AsAttrsForNewBlock); a parent that is no BlockParent holds no
// child, and attrs are left as they are.
func (r *Registry) CopyChildrenOf(e ContentEntry, parent BlockProcessor, attrs map[string]interface{}, container string) {
	holder, isParent := parent.(BlockParent)
	if !isParent {
		return
	}
	source, stamped := e.SourceContainer()
	if !stamped {
		source = container
	}
	held := domain.SieveBlock{Kind: parent.Kind(), Attrs: attrs}
	r.CopyChildren(holder.Children(&held), source, container)
}

// copyOf is the attrs of block id, b's kind's copy of b in container target,
// built from b's own view copied out of container source as CopyChildren
// states; false when b's kind has no processor or it builds nothing.
func (r *Registry) copyOf(b domain.SieveBlock, source, target, id string) (map[string]interface{}, bool) {
	p := r.Get(b.Kind)
	if p == nil {
		return nil, false
	}
	view, err := json.Marshal(b.Attrs)
	if err != nil {
		logger.Warn("block: a child to copy has no view", "kind", b.Kind, "block", b.ID, "err", err)
		return nil, false
	}
	entries := []ContentEntry{{MIMEType: "sieve/" + b.Kind, Content: string(view),
		Context: map[string]interface{}{"container": source}}}
	overrides := p.Transform(entries, target, id, ActionPaste)
	if overrides == nil {
		return nil, false
	}
	return p.InitAttrs(id, overrides), true
}

// HeldAssets returns the keys of the assets of document self that b holds:
// b's own (domain.SieveBlock.OwnHeldAssets), plus whatever its elements hold
// when its kind is a BlockParent. An asset of another document is not held.
func (r *Registry) HeldAssets(b domain.SieveBlock, self domain.Address) []string {
	var out []string
	for held := range r.Walk([]domain.SieveBlock{b}) {
		out = append(out, held.OwnHeldAssets(self)...)
	}
	return out
}

// Markdown is blocks read as one markdown text, the rule by which a container's
// blocks are its text: each block filter accepts (nil accepts every block), in
// order, as its kind's MarkdownRepresentation in container, the blank ones left
// out, joined by a blank line.
//
// With a nil export, each block's markdown is trimmed of surrounding
// whitespace, and a block whose kind has no processor says nothing. With an
// export, each block's markdown, with every asset route written as the asset's
// sieve:// address (domain.AssetRoutes.ToAddresses), is handed to the
// generator, and its rendering is kept as the generator gives it; a rendering
// of nothing but whitespace is left out.
func (r *Registry) Markdown(container string, blocks []domain.SieveBlock, filter BlockFilter, export ExportGenerator) string {
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		if filter != nil && !filter(b) {
			continue
		}
		md := ""
		if p := r.Get(b.Kind); p != nil {
			md = p.MarkdownRepresentation(b, container)
		}
		if export != nil {
			md = export.RenderBlock(b, domain.AssetRoutes{}.ToAddresses(md))
			if strings.TrimSpace(md) == "" {
				continue
			}
		} else if md = strings.TrimSpace(md); md == "" {
			continue
		}
		parts = append(parts, md)
	}
	return strings.Join(parts, "\n\n")
}

// ElementContexts is each of els as its kind's processor reads it (BuildContext) to a
// model, in order, against doc, with its address dropped: each is read as part
// of the block holding it, whose own address heads what it says. An element
// whose kind has no provider is left out.
func (r *Registry) ElementContexts(els []*domain.SieveBlock, doc ContainerView) []AIContext {
	out := make([]AIContext, 0, len(els))
	for _, el := range els {
		cp := r.Get(el.Kind)
		if cp == nil {
			logger.Warn("block: no context provider registered for element kind", "kind", el.Kind)
			continue
		}
		ctx := cp.BuildContext(*el, doc, map[string]bool{})
		ctx.Addresses = nil
		out = append(out, ctx.OfKind(el.Kind))
	}
	return out
}

// AdmitJob reports why the job of b, held in container, may not be run now
// (JobAdmitter), or nil; a kind that is no JobAdmitter refuses none.
func (r *Registry) AdmitJob(container string, b domain.SieveBlock) error {
	if admitter, ok := r.Get(b.Kind).(JobAdmitter); ok {
		return admitter.AdmitJob(container, b)
	}
	return nil
}

// OutOfDate reports whether b's result is out of date now (OutOfDate); a block
// of a kind that is no OutOfDate never is.
func (r *Registry) OutOfDate(b domain.SieveBlock) bool {
	dated, ok := r.Get(b.Kind).(OutOfDate)
	return ok && dated.OutOfDate(b)
}

// PlacesHeldAssets reports whether a placement of an asset b holds is built
// from b's own sieve view (see HeldAssetPlacer).
func (r *Registry) PlacesHeldAssets(b domain.SieveBlock) bool {
	placer, ok := r.Get(b.Kind).(HeldAssetPlacer)
	return ok && placer.PlacesHeldAssets()
}

// outgoingRefs returns every in-document handle b points at, in order: the
// tokens of its `ref` attr, then the handles its elements address. container is
// the document the block lives in — the naming authority an element address is
// recognised as local against; "" claims no element edge.
func (r *Registry) outgoingRefs(b domain.SieveBlock, container string) []string {
	return append(b.RefTokens(), r.elementRefs(b, container)...)
}

// elementRefs returns the handles the elements b holds point at, at any depth
// (Walk), in Walk's order. A kind whose processor is not a BlockParent holds no
// elements and answers nothing, so every other kind's edges are exactly its
// `ref` attr.
//
// KIND AND ADDRESS DECIDE, never `rel`. A document edge is ROLE-INDEPENDENT —
// what the question was about and what it was handed are equally edges of the
// block holding them — and this is the one place that must stay so: reading a
// role here would hide half a block's edges from the document that resolves
// them. An element is an edge iff it is a reference whose address names a
// LEAF of container's LIVE version: a whole-container address names a document
// rather than a block in one, a leaf elsewhere is not this document's chain, and
// a pinned address names a frozen snapshot instead of the block that is here
// now. None of those is a handle the document resolves, and `ref` is the
// document-local chain and nothing else.
func (r *Registry) elementRefs(b domain.SieveBlock, container string) []string {
	if container == "" {
		return nil
	}
	own := domain.NewContainerAddress(container)
	var out []string
	for el, holders := range r.Walk([]domain.SieveBlock{b}) {
		if len(holders) == 0 || el.Kind != KindReference {
			continue
		}
		addr, err := domain.ParseAddress(el.StringAttr("uri"))
		if err != nil || addr.IsContainer() || !addr.ContainerAddress().Equal(own) {
			continue
		}
		out = append(out, addr.Leaf)
	}
	return out
}

// InitialAttrs returns the attrs of a fresh block of kind with the given id,
// seeded from overrides by the kind's processor. ok is false for an unregistered
// kind.
func (r *Registry) InitialAttrs(kind, id string, overrides map[string]interface{}) (map[string]interface{}, bool) {
	processor := r.Get(kind)
	if processor == nil {
		return nil, false
	}
	return processor.InitAttrs(id, overrides), true
}

// WriteMap renders blk as the YAML map a fenced block holds.
func (*Registry) WriteMap(blk domain.SieveBlock) (string, error) {
	return FencedSerializer{}.SerializeAttrs(blk)
}

// ReadMap parses a YAML map into a block of kind.
func (*Registry) ReadMap(kind, yaml string) (domain.SieveBlock, error) {
	return FencedDeserializer{Kind: kind}.DeserializeAttrs(yaml)
}

// TextBearing is one block that bears text, as a text service reads it: the
// block, its kind's reading of its text, and whether that text can be written.
// Root is the id of the top-level block it is, or is held by.
type TextBearing struct {
	Block    domain.SieveBlock
	Segments []domain.TextSegment
	Writable bool
	Root     string
}

// TextBearers is every block that bears text among blocks and the children they
// hold, at any depth, in order: each with its reading and whether its text can
// be written. A block's text can be written when its kind is a TextUpdater and
// so is the kind of every parent above it. A parent comes before its children.
func (r *Registry) TextBearers(blocks []domain.SieveBlock) []TextBearing {
	var out []TextBearing
	for b, holders := range r.Walk(blocks) {
		if bearer, ok := r.Get(b.Kind).(TextBearer); ok {
			out = append(out, TextBearing{Block: *b, Segments: r.readingOf(bearer, *b), Writable: r.textWritable(b, holders), Root: r.root(b, holders)})
		}
	}
	return out
}

// SearchTexts is the searchable text of each of blocks: the segments of every
// block TextBearers finds under it, and then the tags of every TagBearer under
// it as one line, joined by newlines, in the order of blocks. An empty segment
// is skipped, and a block that bears neither text nor tags, itself or through
// its children, is left out.
func (r *Registry) SearchTexts(blocks []domain.SieveBlock) []domain.BlockText {
	byRoot := map[string][]string{}
	for _, bearing := range r.TextBearers(blocks) {
		for _, seg := range bearing.Segments {
			if seg.Text == "" {
				continue
			}
			byRoot[bearing.Root] = append(byRoot[bearing.Root], seg.Text)
		}
	}
	for b, holders := range r.Walk(blocks) {
		tagged, ok := r.Get(b.Kind).(TagBearer)
		if !ok {
			continue
		}
		if tags := tagged.SearchTags(b); len(tags) > 0 {
			root := r.root(b, holders)
			byRoot[root] = append(byRoot[root], strings.Join(tags, ", "))
		}
	}
	var out []domain.BlockText
	for _, b := range blocks {
		if text := strings.Join(byRoot[b.ID], "\n"); text != "" {
			out = append(out, domain.BlockText{Block: b.ID, Text: text})
		}
	}
	return out
}

// textWritable reports whether the text of b, held by holders, can be written:
// its kind and the kind of every one of holders are TextUpdaters.
func (r *Registry) textWritable(b *domain.SieveBlock, holders []*domain.SieveBlock) bool {
	if _, ok := r.Get(b.Kind).(TextUpdater); !ok {
		return false
	}
	for _, h := range holders {
		if _, ok := r.Get(h.Kind).(TextUpdater); !ok {
			return false
		}
	}
	return true
}

// root is the id of the top-level block that is b or holds it.
func (*Registry) root(b *domain.SieveBlock, holders []*domain.SieveBlock) string {
	if len(holders) > 0 {
		return holders[0].ID
	}
	return b.ID
}

// TextPlace is where one block that bears text sits, without its text: its id,
// the id of the top-level block it is or is held by, and whether its text can be
// written by the rule TextBearers states.
type TextPlace struct {
	ID       string
	Root     string
	Writable bool
}

// TextPlaces is every block that bears text among blocks and the children they
// hold, at any depth, in the order TextBearers gives them, read from the kinds
// alone: no kind is asked for its text. It reads blocks in place and copies none.
func (r *Registry) TextPlaces(blocks []domain.SieveBlock) []TextPlace {
	var out []TextPlace
	for b, holders := range r.Walk(blocks) {
		if _, ok := r.Get(b.Kind).(TextBearer); ok {
			out = append(out, TextPlace{ID: b.ID, Root: r.root(b, holders), Writable: r.textWritable(b, holders)})
		}
	}
	return out
}

// readingOf is bearer's reading of b. A processor that panics costs b its
// reading and nothing else: a text service reads from timer goroutines, where an
// unrecovered panic takes down the process.
func (*Registry) readingOf(bearer TextBearer, b domain.SieveBlock) (segments []domain.TextSegment) {
	defer func() {
		if rec := recover(); rec != nil {
			logger.Error("block: NormalisedText panicked", "kind", b.Kind, "block", b.ID, "err", rec)
			segments = nil
		}
	}()
	return bearer.NormalisedText(&b)
}

// KindHoldsText reports whether a block of kind holds text a text service can
// read: its kind bears text, or holds children that may. It is asked of the
// kind, never of a block's present content.
func (r *Registry) KindHoldsText(kind string) bool {
	processor := r.Get(kind)
	_, bears := processor.(TextBearer)
	_, parent := processor.(BlockParent)
	return bears || parent
}

// Steady is a copy of b with each of its kind's SteadyAttrs it lacks set to
// the value the kind gives.
func (r *Registry) Steady(b domain.SieveBlock) domain.SieveBlock {
	cp := b.Clone()
	if steady, ok := r.Get(b.Kind).(SteadyAttrs); ok {
		for key, empty := range steady.SteadyAttrs() {
			if _, has := cp.Attrs[key]; !has {
				cp.Attrs[key] = empty
			}
		}
	}
	return cp
}

// Holds reports whether top is the block id or holds it as a child, at any
// depth.
func (r *Registry) Holds(top domain.SieveBlock, id string) bool {
	found, _ := r.Find([]domain.SieveBlock{top}, id)
	return found != nil
}
