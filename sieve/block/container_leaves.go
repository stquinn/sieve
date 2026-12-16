package block

import (
	"fmt"
	"sort"
	"strings"

	"sieve/ident"
	"sieve/sieve/domain"
	"sieve/store"
)

// ContainerLeaves answers what inside one container is named {leaf}, for every
// leaf the grammar admits: a block uuid, a block's declared alias, or an asset
// key; and it describes the container itself (ContainerNode). A block is any
// block the container holds, at any depth: a child is named by its own id, with
// no segment naming the block that holds it.
//
// The answer is always a LOOKUP, never an inference from the leaf string — the
// three vocabularies are not distinguishable by shape, so each index is offered
// the same string in turn and the first hit wins.
type ContainerLeaves struct {
	addr     domain.Address
	owner    store.MetaStorable
	registry *Registry
	blocks   []domain.SieveBlock
}

// NewContainerLeaves indexes the container addr names for leaf lookup: owner is
// its storable, whose assets are its asset leaves, and blocks are the container's
// top-level blocks, in its order, which with their children at any depth are the
// blocks a leaf may name. blocks must be the content the
// ADDRESS names — live, or the snapshot it pins — so a pinned leaf reads out of
// the frozen content. A block is described through its kind's processor in
// registry.
func NewContainerLeaves(addr domain.Address, owner store.MetaStorable, blocks []domain.SieveBlock, registry *Registry) *ContainerLeaves {
	return &ContainerLeaves{addr: addr, owner: owner, registry: registry, blocks: blocks}
}

// Resolve dereferences the address's leaf against the three indexes, in order:
// block id, block alias, asset key. No match is domain.ErrNodeNotFound —
// dangling is a normal state.
//
// LOOKUP ORDER DOMINATES and exact-beats-folded holds only WITHIN one lookup: a
// folded id hit outranks an exact alias hit, and either outranks an asset key.
// Case-forgiveness rescues a miss; it must never re-rank the vocabularies.
func (c *ContainerLeaves) Resolve() (domain.NodeDescriptor, error) {
	if blk, holder, ok := c.blockNamed(c.addr.Leaf); ok {
		return c.BlockNode(blk, holder), nil
	}
	if asset, ok := c.assetNamed(c.addr.Leaf); ok {
		return c.assetNode(asset), nil
	}
	return domain.NodeDescriptor{}, fmt.Errorf("%w: %s", domain.ErrNodeNotFound, c.addr.String())
}

// blockNamed finds the block a leaf names, among every block the container
// holds at any depth (Registry.Walk) — by primary id first, by declared alias
// second — and the id of the block that holds it, "" for a top-level block. Both
// lookups fold case (ids through ident.Canonical), with an exact match beating a
// folded one within each, and the first in Walk's order winning a tie. The two
// lookups are ordered, not merged: an exact alias hit does not outrank a folded
// id hit.
func (c *ContainerLeaves) blockNamed(leaf string) (blk domain.SieveBlock, holder string, ok bool) {
	type hit struct {
		blk    domain.SieveBlock
		holder string
	}
	var foldedID, exactAlias, foldedAlias *hit
	canonical := ident.Canonical(leaf)
	for b, holders := range c.registry.Walk(c.blocks) {
		heldBy := ""
		if len(holders) > 0 {
			heldBy = holders[len(holders)-1].ID
		}
		if b.ID == leaf {
			return *b, heldBy, true
		}
		if foldedID == nil && ident.Canonical(b.ID) == canonical {
			foldedID = &hit{*b, heldBy}
		}
		for _, alias := range b.Aliases {
			if alias == leaf {
				if exactAlias == nil {
					exactAlias = &hit{*b, heldBy}
				}
			} else if foldedAlias == nil && strings.EqualFold(alias, leaf) {
				foldedAlias = &hit{*b, heldBy}
			}
		}
	}
	for _, h := range []*hit{foldedID, exactAlias, foldedAlias} {
		if h != nil {
			return h.blk, h.holder, true
		}
	}
	return domain.SieveBlock{}, "", false
}

// assetNamed finds the asset a leaf names by its full key — the filename,
// extension included — folding case, exact beating folded.
//
// The pin is IGNORED: assets are immutable, so membership is judged against what
// the container owns now.
//
// The tie-break is UNDEFINED. When two keys differ only in case and the address
// matches neither exactly, the winner is whichever Owns() yields first —
// directory scan order, not a guarantee. Do not build on it; spell the key you
// mean.
func (c *ContainerLeaves) assetNamed(leaf string) (store.AssetStorable, bool) {
	var folded store.AssetStorable
	for _, asset := range c.ownedAssets() {
		if asset.Key() == leaf {
			return asset, true
		}
		if folded == nil && strings.EqualFold(asset.Key(), leaf) {
			folded = asset
		}
	}
	return folded, folded != nil
}

// ownedAssets is every asset the container owns now, in the order Owns()
// yields them.
func (c *ContainerLeaves) ownedAssets() []store.AssetStorable {
	var assets []store.AssetStorable
	for _, owned := range c.owner.Owns() {
		if asset, ok := owned.(store.AssetStorable); ok {
			assets = append(assets, asset)
		}
	}
	return assets
}

// ContainerNode describes the container at container grain, from what every
// container answers: its id, kind, name as title and summary, the library root
// its storable sits under, and the files kept beside it (AssetList). Its URI is
// the address, pin and all. Body and Attrs are left empty: what the container
// reads as text, and any attrs of its own, are its kind's to add.
func (c *ContainerLeaves) ContainerNode(container domain.Container) domain.NodeDescriptor {
	return domain.NodeDescriptor{
		URI:     c.addr.String(),
		ID:      container.UUID(),
		Kind:    string(container.Kind()),
		Title:   container.Name(),
		Summary: container.Summary(),
		Root:    c.owner.Root(),
		Assets:  c.AssetList(),
	}
}

// AssetList lists the container's assets for its container-grain node, ordered
// by key. Each URI is the asset's absolute, unpinned address.
func (c *ContainerLeaves) AssetList() []domain.NodeAsset {
	return c.assetList(c.ownedAssets())
}

// heldAssetList lists, as AssetList does, the assets of the container b holds,
// its children's included (Registry.HeldAssets): only those the container owns
// now, each once.
func (c *ContainerLeaves) heldAssetList(b domain.SieveBlock) []domain.NodeAsset {
	held := map[string]bool{}
	for _, key := range c.registry.HeldAssets(b, c.addr.ContainerAddress()) {
		held[key] = true
	}
	var assets []store.AssetStorable
	for _, a := range c.ownedAssets() {
		if held[a.Key()] {
			assets = append(assets, a)
		}
	}
	return c.assetList(assets)
}

// assetList is assets as a node lists them, ordered by key; nil for none.
func (c *ContainerLeaves) assetList(assets []store.AssetStorable) []domain.NodeAsset {
	if len(assets) == 0 {
		return nil
	}
	list := make([]domain.NodeAsset, 0, len(assets))
	for _, a := range assets {
		list = append(list, domain.NodeAsset{
			URI:   domain.NewLeafAddress(c.addr.Container, a.Key()).String(),
			Key:   a.Key(),
			Path:  a.ExternalRef(),
			Bytes: int(a.Size()),
		})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Key < list[j].Key })
	return list
}

// BlockNode projects a block into the kind-agnostic descriptor shape, at the
// leaf of its id. holder is the id of the block that holds b, "" when b is a
// top-level block; a held block's node names its holder by its address, pin and
// all (HeldBy). Body is the block's markdown representation, not its on-disk
// Serialize form, which wraps every kind in fenced YAML. A kind with no
// registered processor contributes an empty body. Assets are the container's
// assets the block holds, its children's included, listed as AssetList lists
// them; what each is for is the kind's to say, not the list's.
func (c *ContainerLeaves) BlockNode(b domain.SieveBlock, holder string) domain.NodeDescriptor {
	body := ""
	if p := c.registry.Get(b.Kind); p != nil {
		body = p.MarkdownRepresentation(b, c.addr.Container)
	}
	heldBy := ""
	if holder != "" {
		heldBy = c.leafURI(holder)
	}
	return domain.NodeDescriptor{
		URI:     c.leafURI(b.ID),
		HeldBy:  heldBy,
		ID:      b.ID,
		Kind:    b.Kind,
		Title:   strings.TrimSpace(b.StringAttr("title")),
		Summary: strings.TrimSpace(b.StringAttr("summary")),
		Body:    body,
		Root:    c.owner.Root(),
		Attrs:   b.Attrs,
		Assets:  c.heldAssetList(b),
	}
}

// assetNode describes an asset leaf. Its key is both its identity and its only
// name. A descriptor is text, so it carries no bytes: Body is empty, and Path
// says where the bytes are, relative to the library root — the directory an AI
// CLI subprocess is granted beside its own cwd.
//
// Summary is cached onto reference chips shown in OTHER documents, so it is
// worded for a person and names no document.
func (c *ContainerLeaves) assetNode(a store.AssetStorable) domain.NodeDescriptor {
	return domain.NodeDescriptor{
		URI:     c.leafURI(a.Key()),
		ID:      a.Key(),
		Kind:    domain.NodeKindAsset,
		Title:   a.Key(),
		Summary: "A file.",
		Path:    a.ExternalRef(),
		Root:    c.owner.Root(),
		Bytes:   int(a.Size()),
	}
}

// leafURI rebuilds the coordinate around the leaf spelling the CONTAINER holds,
// keeping the pin. It must never echo the caller's spelling: an asset key builds
// a served asset URL, which 404s in any spelling the file does not have.
func (c *ContainerLeaves) leafURI(leaf string) string {
	addr := c.addr
	addr.Leaf = leaf
	return addr.String()
}
