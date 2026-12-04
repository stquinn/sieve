package block

import (
	"strings"

	"sieve/logger"
	"sieve/sieve/domain"
)

// Registry is the package-global processor registry as a value: the
// ProcessorRegistry GlobalRegistry returns, and the owner of every reading of a
// block that depends on what its kind's processor can do.
type Registry struct{}

// Get returns the registered processor for kind, or nil.
func (Registry) Get(kind string) BlockProcessor { return GetProcessor(kind) }

// Ordered returns the registered processors in registry priority order, for the
// Accepts loop.
func (Registry) Ordered() []BlockProcessor {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]BlockProcessor, 0, len(pasteMatchers))
	for _, pm := range pasteMatchers {
		out = append(out, pm.Processor)
	}
	return out
}

// GlobalRegistry returns the package-global registry.
func GlobalRegistry() Registry { return Registry{} }

// HeldAssets returns the keys of the assets of document self that b holds:
// b's own (domain.SieveBlock.OwnHeldAssets), plus whatever its elements hold
// when its kind is a BlockParent. An asset of another document is not held.
func (r Registry) HeldAssets(b domain.SieveBlock, self domain.Address) []string {
	out := b.OwnHeldAssets(self)
	if parent, ok := r.Get(b.Kind).(BlockParent); ok {
		for _, el := range parent.Children(&b) {
			out = append(out, r.HeldAssets(*el, self)...)
		}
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
func (r Registry) Markdown(container string, blocks []domain.SieveBlock, filter BlockFilter, export ExportGenerator) string {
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

// ElementContexts is each of els as its kind's ContextProvider reads it to a
// model, in order, against doc, with its address dropped: an element is not in
// doc's tree, so nothing resolves an address inside it, and doc is only the
// snapshot a provider reads against. An element whose kind has no provider is
// left out.
func (r Registry) ElementContexts(els []*domain.SieveBlock, doc ContainerView) []AIContext {
	out := make([]AIContext, 0, len(els))
	for _, el := range els {
		cp := GetContextProvider(el.Kind)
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
func (r Registry) AdmitJob(container string, b domain.SieveBlock) error {
	if admitter, ok := r.Get(b.Kind).(JobAdmitter); ok {
		return admitter.AdmitJob(container, b)
	}
	return nil
}

// PlacesHeldAssets reports whether a placement of an asset b holds is built
// from b's own sieve view (see HeldAssetPlacer).
func (r Registry) PlacesHeldAssets(b domain.SieveBlock) bool {
	placer, ok := r.Get(b.Kind).(HeldAssetPlacer)
	return ok && placer.PlacesHeldAssets()
}

// outgoingRefs returns every in-document handle b points at, in order: the
// tokens of its `ref` attr, then the handles its elements address. container is
// the document the block lives in — the naming authority an element address is
// recognised as local against; "" claims no element edge.
func (r Registry) outgoingRefs(b domain.SieveBlock, container string) []string {
	return append(b.RefTokens(), r.elementRefs(b, container)...)
}

// elementRefs returns the handles b's elements point at. A kind whose processor
// is not a BlockParent holds no elements and answers nothing, so every other
// kind's edges are exactly its `ref` attr.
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
func (r Registry) elementRefs(b domain.SieveBlock, container string) []string {
	parent, ok := r.Get(b.Kind).(BlockParent)
	if !ok || container == "" {
		return nil
	}
	own := domain.NewContainerAddress(container)
	var out []string
	for _, el := range parent.Children(&b) {
		if el.Kind != KindReference {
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
func (r Registry) InitialAttrs(kind, id string, overrides map[string]interface{}) (map[string]interface{}, bool) {
	processor := r.Get(kind)
	if processor == nil {
		return nil, false
	}
	return processor.InitAttrs(id, overrides), true
}

// WriteMap renders blk as the YAML map a fenced block holds.
func (Registry) WriteMap(blk domain.SieveBlock) (string, error) {
	return FencedSerializer{}.SerializeAttrs(blk)
}

// ReadMap parses a YAML map into a block of kind.
func (Registry) ReadMap(kind, yaml string) (domain.SieveBlock, error) {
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
func (r Registry) TextBearers(blocks []domain.SieveBlock) []TextBearing {
	var out []TextBearing
	for _, b := range blocks {
		out = r.appendTextBearers(out, b, b.ID, true)
	}
	return out
}

// appendTextBearers appends b and its children to out. writable is whether every
// parent above b accepts text edits.
func (r Registry) appendTextBearers(out []TextBearing, b domain.SieveBlock, root string, writable bool) []TextBearing {
	processor := r.Get(b.Kind)
	_, updates := processor.(TextUpdater)
	writable = writable && updates
	if bearer, ok := processor.(TextBearer); ok {
		out = append(out, TextBearing{Block: b, Segments: r.readingOf(bearer, b), Writable: writable, Root: root})
	}
	if parent, ok := processor.(BlockParent); ok {
		for _, child := range parent.Children(&b) {
			out = r.appendTextBearers(out, *child, root, writable)
		}
	}
	return out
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
func (r Registry) TextPlaces(blocks []domain.SieveBlock) []TextPlace {
	var out []TextPlace
	for i := range blocks {
		out = r.appendTextPlaces(out, &blocks[i], blocks[i].ID, true)
	}
	return out
}

// appendTextPlaces appends b's place and its children's to out. writable is
// whether every parent above b accepts text edits.
func (r Registry) appendTextPlaces(out []TextPlace, b *domain.SieveBlock, root string, writable bool) []TextPlace {
	processor := r.Get(b.Kind)
	_, updates := processor.(TextUpdater)
	writable = writable && updates
	if _, ok := processor.(TextBearer); ok {
		out = append(out, TextPlace{ID: b.ID, Root: root, Writable: writable})
	}
	if parent, ok := processor.(BlockParent); ok {
		for _, child := range parent.Children(b) {
			out = r.appendTextPlaces(out, child, root, writable)
		}
	}
	return out
}

// readingOf is bearer's reading of b. A processor that panics costs b its
// reading and nothing else: a text service reads from timer goroutines, where an
// unrecovered panic takes down the process.
func (Registry) readingOf(bearer TextBearer, b domain.SieveBlock) (segments []domain.TextSegment) {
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
func (r Registry) KindHoldsText(kind string) bool {
	processor := r.Get(kind)
	_, bears := processor.(TextBearer)
	_, parent := processor.(BlockParent)
	return bears || parent
}

// Steady is a copy of b with each of its kind's SteadyAttrs it lacks set to
// the value the kind gives.
func (r Registry) Steady(b domain.SieveBlock) domain.SieveBlock {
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
func (r Registry) Holds(top domain.SieveBlock, id string) bool {
	if top.ID == id {
		return true
	}
	if parent, ok := r.Get(top.Kind).(BlockParent); ok {
		for _, child := range parent.Children(&top) {
			if r.Holds(*child, id) {
				return true
			}
		}
	}
	return false
}
