package block

import (
	"strings"

	"sieve/sieve/domain"
)

// AssetURIMigrator rewrites every asset spelling in smart-image (src),
// diagram (svgAsset) and web-clip (page) blocks, at every depth
// (Registry.Rewrite) — a served route, a legacy route, a bare or `.assets/`
// filename, a relative `/{key}` — to the absolute sieve address
// `sieve://{container}/{key}` it names, resolving container-less spellings
// against the document. An attr already in that form is left untouched.
//
// It MUST stay gated to Kind == "smart-image", Kind == "diagram" and
// Kind == "web-clip" so it never collides with ReferenceMigrator or alters
// kinds whose payload does not denote a Sieve asset.
type AssetURIMigrator struct {
	registry *Registry
}

// NewAssetURIMigrator makes the migrator over the blocks registry walks.
func NewAssetURIMigrator(registry *Registry) AssetURIMigrator {
	return AssetURIMigrator{registry: registry}
}

// Migrate returns the tree with smart-image, diagram and web-clip asset references
// rewritten to absolute sieve addresses, plus whether anything changed. The input is never
// mutated.
func (m AssetURIMigrator) Migrate(blocks []domain.SieveBlock, documentUUID string) ([]domain.SieveBlock, bool) {
	return m.registry.Rewrite(blocks, func(b *domain.SieveBlock, _ []*domain.SieveBlock) bool {
		switch b.Kind {
		case "smart-image":
			return m.migrateAttr(b.Attrs, "src", documentUUID)
		case "diagram":
			return m.migrateAttr(b.Attrs, "svgAsset", documentUUID)
		case "web-clip":
			return m.migrateAttr(b.Attrs, "page", documentUUID)
		}
		return false
	})
}

// migrateAttr rewrites attrs[attrKey] in place when it is not yet the absolute
// address it names, and reports whether it did.
func (m AssetURIMigrator) migrateAttr(attrs map[string]interface{}, attrKey, documentUUID string) bool {
	raw, ok := attrs[attrKey].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return false
	}
	newRef, dirty := m.rewriteRef(strings.TrimSpace(raw), documentUUID)
	if !dirty || newRef == raw {
		return false
	}
	attrs[attrKey] = newRef
	return true
}

// rewriteRef answers the absolute sieve address ref names, resolved against
// documentUUID, and whether it differs from the input. A ref that is not an
// asset reference (an http(s) URL, a data: URL) is returned unchanged.
func (m AssetURIMigrator) rewriteRef(ref, documentUUID string) (string, bool) {
	addr, err := domain.ResolveAssetReference(ref, domain.NewContainerAddress(documentUUID))
	if err != nil {
		return ref, false
	}
	canonical := addr.String()
	return canonical, ref != canonical
}
