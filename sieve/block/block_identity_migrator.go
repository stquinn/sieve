package block

import (
	"strings"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/domain"
)

// BlockIdentityMigrator upgrades a parsed block tree from the legacy short-handle
// scheme — 2 random bytes behind a 2-3 char kind prefix, 65,536 values with no
// collision check anywhere — to global UUIDs, repairing duplicate ids on the way.
// At 300 prose blocks in one document that scheme had a ~50% chance of a
// duplicate id (#75).
//
// It is deliberately NOT part of DocumentCodec.Deserialize. Deserialize is a pure
// parse, and minting identity as a side effect of READING would have the
// read-only parse paths — findBlockByID's markdown fallback, AI context building,
// the snapshot re-parse — mint ids that nothing persists and nothing can look up.
// Migration runs only where a save can follow: each container's load path and
// the /migrate-ids sweep.
//
// EVERY BLOCK AT EVERY DEPTH IS IDENTIFIED. A child is a block, addressed by its
// id as a top-level block is, so an id is unique across the whole container: a
// child whose id is not a uuid, or is already taken by any block before it, is
// re-identified (domain.SieveBlock.Reidentify, in its holder's payload). The
// top-level blocks claim their ids first, so a child never takes an id from a
// top-level block.
//
// Migration creates NO aliases. A referrer to a block id is persisted in two
// places and nowhere else: the `ref` attr, and the uri of a reference element
// inside another block's payload. Nothing outside a document persists one at all
// (domain/, StateService, JobTracker and JobEngine carry no block-id field, and
// content links are https-only), so an in-document rewrite is exhaustive and
// verifiable.
//
// This step rewrites the ATTR, on every block that carries one. Element uris
// need no rewrite and get none: an element address is minted from an id that is
// already a uuid, because this step runs FIRST in DocumentMigrator and the step
// that mints element addresses runs LAST — so no element uri can name a handle
// being renamed here.
//
// It is one step of DocumentMigrator, the load-time pipeline callers run.
type BlockIdentityMigrator struct {
	registry *Registry
	// keepTopLevel says the top-level ids are given by another source of truth
	// — a notebook's pages are the tablet's — and are never changed: each is
	// taken as it stands, and only the children are identified around them.
	keepTopLevel bool
}

// NewBlockIdentityMigrator makes the migrator over the blocks registry walks.
// keepTopLevel says the top-level ids are given by another source of truth — a
// notebook's pages are the tablet's — and are never changed: each is taken as it
// stands, and only the children are identified around them.
func NewBlockIdentityMigrator(registry *Registry, keepTopLevel bool) BlockIdentityMigrator {
	return BlockIdentityMigrator{registry: registry, keepTopLevel: keepTopLevel}
}

// Migrate returns the tree with every id a unique UUID and every `ref` attr
// pointed at the new ids, plus whether anything changed. The input is never
// mutated: undo and the caller's snapshot both depend on that.
func (m BlockIdentityMigrator) Migrate(blocks []domain.SieveBlock) ([]domain.SieveBlock, bool) {
	if len(blocks) == 0 {
		return blocks, false
	}
	taken := make(map[string]bool, len(blocks))
	rename := make(map[string]string)
	out, changed := m.assignTopLevel(blocks, taken, rename)
	out, childrenChanged := m.registry.Rewrite(out, func(b *domain.SieveBlock, holders []*domain.SieveBlock) bool {
		return len(holders) > 0 && m.assign(b, taken, rename)
	})
	if len(rename) == 0 {
		return out, changed || childrenChanged
	}
	out, refsChanged := m.registry.Rewrite(out, func(b *domain.SieveBlock, _ []*domain.SieveBlock) bool {
		return m.rewriteRefs(b, rename)
	})
	return out, changed || childrenChanged || refsChanged
}

// assignTopLevel gives every top-level block a unique UUID, recording each id it
// keeps or gives in taken and the old→new map for legacy handles in rename, and
// returns the rewritten list and whether any id moved. With keepTopLevel it only
// records the ids.
func (m BlockIdentityMigrator) assignTopLevel(blocks []domain.SieveBlock, taken map[string]bool, rename map[string]string) ([]domain.SieveBlock, bool) {
	out := make([]domain.SieveBlock, len(blocks))
	changed := false
	for i, b := range blocks {
		if m.keepTopLevel || !m.needsID(b.ID, taken) {
			taken[b.ID] = true
			out[i] = b
			continue
		}
		b = b.Clone()
		m.assign(&b, taken, rename)
		out[i] = b
		changed = true
	}
	return out, changed
}

// needsID reports whether a block holding id must be re-identified: id is a
// legacy handle, or a block before it already holds it.
func (m BlockIdentityMigrator) needsID(id string, taken map[string]bool) bool {
	return !ident.Valid(id) || taken[id]
}

// assign re-identifies b in place when its id is a legacy handle or taken,
// records the id b then holds in taken, and reports whether it moved.
func (m BlockIdentityMigrator) assign(b *domain.SieveBlock, taken map[string]bool, rename map[string]string) bool {
	switch {
	case !ident.Valid(b.ID):
		// Legacy handle. Record old→new FIRST-WINS, so a document carrying the
		// same short handle twice binds every ref to the first block in document
		// order — the pre-migration resolution order.
		newID := ident.New()
		if _, seen := rename[b.ID]; !seen {
			rename[b.ID] = newID
		}
		logger.Info("migrate: block id upgraded", "old", b.ID, "new", newID, "kind", b.Kind)
		b.Reidentify(newID)
	case taken[b.ID]:
		// Already a UUID but duplicated — corruption or a hand-edit, since the
		// odds of a genuine v7 collision are nil. Repair and log rather than
		// refusing to load: a thinking tool must not make a note unopenable over
		// one bad id. Records NO rename entry — refs naming this uuid belong to
		// the first, legitimate holder.
		newID := ident.New()
		logger.Warn("migrate: duplicate block id repaired", "duplicate", b.ID, "new", newID, "kind", b.Kind)
		b.Reidentify(newID)
	default:
		taken[b.ID] = true
		return false
	}
	taken[b.ID] = true
	return true
}

// rewriteRefs points b's `ref` attr at its targets' new ids, in place, and
// reports whether it changed. Tokens absent from rename are left VERBATIM — they
// name a block this document does not contain, and guessing is worse than
// preserving.
//
// It reads and writes the ATTR — RefTokens and the comma-separated form WithRefs
// writes — never the wider edge set outgoingRefs harvests: an edge carried as an
// element is rewritten where it is stored, and rebuilding one into a `ref` attr
// would leave the block holding both forms at once.
func (m BlockIdentityMigrator) rewriteRefs(b *domain.SieveBlock, rename map[string]string) bool {
	refs := b.RefTokens()
	dirty := false
	for j, r := range refs {
		if nr, ok := rename[r]; ok {
			refs[j], dirty = nr, true
		}
	}
	if dirty {
		b.Attrs["ref"] = strings.Join(refs, ",")
	}
	return dirty
}
