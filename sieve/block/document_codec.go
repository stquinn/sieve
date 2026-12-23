package block

import (
	"fmt"
	"strings"

	"sieve/sieve/domain"
)

// DocumentCodec owns BOTH directions of document SerDes. It sees only the
// registry + the BlockProcessor interface, so it CANNOT switch on kind — the
// structural guarantee inherited from the serialization half.
type DocumentCodec struct {
	registry *Registry
}

// NewDocumentCodec makes the codec that reads and writes each block through its
// kind's processor in registry.
func NewDocumentCodec(registry *Registry) *DocumentCodec {
	return &DocumentCodec{registry: registry}
}

// scanner builds a RegionScanner from the registry's CURRENT shapes. Shapes are
// collected per call, NOT cached at construction: in production the codec is wired
// BEFORE the fenced processors register (service_provider builds the codec, then
// registers diagram/code/ai-block/…), so a construction-time snapshot would know
// only prose and every fence would fall through to the prose mop-up. Reading the
// live registry here keeps segmentation correct regardless of wiring order.
func (c *DocumentCodec) scanner() *RegionScanner {
	var shapes []RegionShape
	for _, p := range c.registry.Ordered() {
		for _, s := range p.Shapes() {
			if !s.IsZero() {
				shapes = append(shapes, s)
			}
		}
	}
	return NewRegionScanner(shapes)
}

// Deserialize parses markdown into an ordered block slice. The scanner (driven by
// the registered shapes) yields gapless regions, each already a whole unit: a
// prose <!--s:--> span arrives intact, opaque interior and all. Each region goes to
// the first processor whose Accepts claims it, which for text is prose, sorted
// LAST (orderedProseLast).
//
// A region that opens as a kind's block and is not one (structured) is text. It is
// joined to the text on either side of it, so a fence nobody can read stays inside
// its surrounding prose, byte for byte, as a fence of an unknown kind does.
func (c *DocumentCodec) Deserialize(markdown string) ([]domain.SieveBlock, error) {
	ordered := c.orderedProseLast()
	var out []domain.SieveBlock
	var text strings.Builder
	flushText := func() error {
		if text.Len() == 0 {
			return nil
		}
		region := Region{Body: text.String(), Raw: text.String()}
		text.Reset()
		p := c.firstAccepting(ordered, region)
		if p == nil {
			return fmt.Errorf("DocumentCodec: no processor accepted text (prose terminal missing?)")
		}
		blocks, err := p.Deserialize(region)
		out = append(out, blocks...)
		return err
	}
	for _, region := range c.scanner().Scan(markdown) {
		blocks, ok := c.structured(ordered, region)
		if !ok {
			text.WriteString(region.Raw)
			continue
		}
		if err := flushText(); err != nil {
			return nil, err
		}
		out = append(out, blocks...)
	}
	if err := flushText(); err != nil {
		return nil, err
	}
	return out, nil
}

// structured is the blocks region holds, and false when it is text: a region of no
// kind, one its kind's processor cannot read, or one holding a block with neither
// an id nor any attribute a new block of its kind has.
func (c *DocumentCodec) structured(ordered []BlockProcessor, region Region) ([]domain.SieveBlock, bool) {
	if region.Kind == "" {
		return nil, false
	}
	p := c.firstAccepting(ordered, region)
	if p == nil {
		return nil, false
	}
	blocks, err := p.Deserialize(region)
	if err != nil {
		return nil, false
	}
	if p.Mode() == BlockModeProse {
		return blocks, true
	}
	for _, b := range blocks {
		if !strings.Contains(region.Raw, b.ID) && !c.hasOwnAttr(p, b) {
			return nil, false
		}
	}
	return blocks, true
}

// hasOwnAttr reports whether b holds an attribute, its id aside, that p gives a
// new block of its kind.
func (c *DocumentCodec) hasOwnAttr(p BlockProcessor, b domain.SieveBlock) bool {
	own := p.InitAttrs(b.ID, nil)
	for name := range b.Attrs {
		if _, ok := own[name]; ok && name != "id" {
			return true
		}
	}
	return false
}

// Texts is the searchable text of each of blocks, as the codec's registry
// reads it (Registry.SearchTexts).
func (c *DocumentCodec) Texts(blocks []domain.SieveBlock) []domain.BlockText {
	return c.registry.SearchTexts(blocks)
}

// Serialize renders the block slice to markdown by asking each block's flavour to
// serialize ITSELF — the mirror of Deserialize. The spine never decides format by
// kind. A block must carry an id (persistence-boundary invariant).
func (c *DocumentCodec) Serialize(blocks []domain.SieveBlock) (string, error) {
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		if b.ID == "" {
			return "", fmt.Errorf("refusing to persist id-less %s block (construct via NewSieveBlock)", b.Kind)
		}
		s, err := c.serializeBlock(b)
		if err != nil {
			return "", err
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "\n\n"), nil
}

// orderedProseLast returns the registry's processors with the terminal prose
// (BlockModeProse) flavour moved to the end, so first-acceptor dispatch lets
// structured recognisers win and prose mops up gap text and unsupported fences.
// This ordering rule is the ONLY place prose is special.
func (c *DocumentCodec) orderedProseLast() []BlockProcessor {
	all := c.registry.Ordered()
	out := make([]BlockProcessor, 0, len(all))
	var prose []BlockProcessor
	for _, p := range all {
		if p.Mode() == BlockModeProse {
			prose = append(prose, p)
			continue
		}
		out = append(out, p)
	}
	return append(out, prose...)
}

// firstAccepting returns the first processor (in the given order) that claims the
// region, or nil.
func (c *DocumentCodec) firstAccepting(ordered []BlockProcessor, region Region) BlockProcessor {
	for _, p := range ordered {
		if p.Accepts(region) {
			return p
		}
	}
	return nil
}

// serializeBlock dispatches one block to its flavour's Serialize via the INJECTED
// registry (not the package global) — the codec is the serialization authority.
// The fence fallback covers any block-mode kind with no registered processor.
func (c *DocumentCodec) serializeBlock(b domain.SieveBlock) (string, error) {
	if p := c.registry.Get(b.Kind); p != nil {
		return p.Serialize(b)
	}
	return FencedSerializer{}.Serialize(b)
}

// findBlockByID parses markdown and returns the SieveBlock whose ID matches id,
// at any depth (Registry.Find), or (SieveBlock{}, false) if not found. Used as a
// fallback in BuildContextForID when the document is in markdown mode and its
// blocks tree is not populated.
func (c *DocumentCodec) findBlockByID(markdown string, id string) (domain.SieveBlock, bool) {
	blocks, err := c.Deserialize(markdown)
	if err != nil {
		return domain.SieveBlock{}, false
	}
	if found, _ := c.registry.Find(blocks, id); found != nil {
		return *found, true
	}
	return domain.SieveBlock{}, false
}
