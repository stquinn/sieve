package block

import (
	"sieve/logger"
	"sieve/sieve/domain"
)

// BuildContextForID is the single recursive primitive for context assembly.
// It finds the block with id and calls its kind's processor's BuildContext.
// The dispatch is entirely by block kind — a ref to "img-1234" routes to
// SmartImageProcessor, a prose ref routes to ProseProcessor, etc.
// seen prevents cycles; always pass the same map through a recursion chain.
// Returns an empty AIContext if id is already seen, block not found, or no
// provider registered.
//
// filter applies ONLY to the id=="doc" branch (whole-doc markdown derivation): it
// lets a caller exclude kinds from the document-truth slot — TARGET assembly passes
// a closure dropping the ai-block kind so prior answers never leak into TARGET.
// Nil = accept all (existing behaviour). Targeting a SPECIFIC block by id is
// unaffected: a block resolved by id is returned as itself, filter untouched.
func (r *Registry) BuildContextForID(id string, doc ContainerView, seen map[string]bool, filter BlockFilter) AIContext {
	if id == "" || seen[id] {
		return AIContext{}
	}
	seen[id] = true
	if id == WholeDocumentRef {
		return doc.WholeContext(filter).OfKind(WholeDocumentKind)
	}
	// Uniform dispatch: every block — prose included — resolves by id (Block) and
	// routes to its kind's registered processor. Prose is NOT special-cased
	// here; ProseProcessor.BuildContext returns its content, exactly as the code
	// provider returns its source. Kind matters only inside the provider.
	b, ok := doc.Block(id)
	if !ok {
		logger.Warn("ContextProvider: block ID %q not found in doc or blocks map", id)
		return AIContext{}
	}
	cp := r.Get(b.Kind)
	if cp == nil {
		logger.Warn("ContextProvider: no provider registered for block kind %q", b.Kind)
		return AIContext{}
	}
	return cp.BuildContext(domain.SieveBlock{ID: b.ID, Kind: b.Kind, Attrs: b.Attrs}, doc, seen).OfKind(b.Kind)
}
