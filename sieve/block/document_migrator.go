package block

import "sieve/sieve/domain"

// DocumentMigrator is the one load-time migration pipeline, run over the blocks
// of every container kind: a document's load path (NewShadow), a chat's
// (NewShadowChat), a notebook's (NewShadowNotebook) and the /migrate-ids sweep
// all run it, and a new migration is added here rather than at each caller.
// Every step reaches every block at every depth.
//
// It runs on the parsed tree, never inside a codec's Deserialize, which is a
// pure parse: rewriting persisted content is a side effect only a
// load-that-can-save path may take.
type DocumentMigrator struct {
	identity   BlockIdentityMigrator
	urls       AssetURLMigrator
	assetURIs  AssetURIMigrator
	references ReferenceMigrator
	questions  AIBlockMigrator
}

// NewDocumentMigrator makes the pipeline over the blocks registry walks, its
// identity step keeping the top-level ids when keepTopLevel says so
// (NewBlockIdentityMigrator): a notebook keeps its pages' ids.
func NewDocumentMigrator(registry *Registry, keepTopLevel bool) DocumentMigrator {
	return DocumentMigrator{
		identity:   NewBlockIdentityMigrator(registry, keepTopLevel),
		urls:       NewAssetURLMigrator(registry),
		assetURIs:  NewAssetURIMigrator(registry),
		references: NewReferenceMigrator(registry),
		questions:  NewAIBlockMigrator(registry),
	}
}

// Migrate runs every load-time migration in order and reports whether any of
// them changed the tree. documentUUID is the container ReferenceMigrator mints
// against when folding a relative or src-only reference to its absolute form. The
// input is never mutated.
//
// ORDER IS LOAD-BEARING at both ends: identity runs first so every later step
// sees canonical ids, and AIBlockMigrator runs last so the addresses it copies
// into question elements have already been rewritten to their current spelling.
func (m DocumentMigrator) Migrate(blocks []domain.SieveBlock, documentUUID string) ([]domain.SieveBlock, bool) {
	blocks, idsChanged := m.identity.Migrate(blocks)
	blocks, urlsChanged := m.urls.Migrate(blocks)
	blocks, assetURIsChanged := m.assetURIs.Migrate(blocks, documentUUID)
	blocks, urisChanged := m.references.Migrate(blocks, documentUUID)
	blocks, questionsChanged := m.questions.Migrate(blocks, documentUUID)
	return blocks, idsChanged || urlsChanged || assetURIsChanged || urisChanged || questionsChanged
}
