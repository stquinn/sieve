package block

import "sieve/sieve/domain"

// AssetURLMigrator rewrites the legacy asset route ("/sieve/{uuid}/{filename}")
// baked into persisted documents to the served one ("/ui/assets/…"). The
// rewrite rule itself is domain.AssetRoutes.RewriteLegacy; this type owns only
// the walk that finds which Attrs values to hand it.
//
// Every block at every depth is visited (Registry.Rewrite), and EVERY string
// attr of a block's own is checked rather than a per-kind key list, because the
// route surfaces under different keys per kind (`src`, `svgAsset`, inline inside
// `content`). A nested value that is not a child block (a map, a slice) is not
// walked.
type AssetURLMigrator struct {
	registry *Registry
}

// NewAssetURLMigrator makes the migrator over the blocks registry walks.
func NewAssetURLMigrator(registry *Registry) AssetURLMigrator {
	return AssetURLMigrator{registry: registry}
}

// Migrate returns the tree with every legacy asset route rewritten to the
// current one, plus whether anything changed. The input is never mutated.
func (m AssetURLMigrator) Migrate(blocks []domain.SieveBlock) ([]domain.SieveBlock, bool) {
	return m.registry.Rewrite(blocks, func(b *domain.SieveBlock, _ []*domain.SieveBlock) bool {
		return m.rewriteAttrs(b.Attrs)
	})
}

// rewriteAttrs rewrites every string value's legacy routes in attrs, in place,
// and reports whether any changed.
func (m AssetURLMigrator) rewriteAttrs(attrs map[string]interface{}) bool {
	changed := false
	for k, v := range attrs {
		s, ok := v.(string)
		if !ok {
			continue
		}
		if rewritten := (domain.AssetRoutes{}).RewriteLegacy(s); rewritten != s {
			attrs[k] = rewritten
			changed = true
		}
	}
	return changed
}
