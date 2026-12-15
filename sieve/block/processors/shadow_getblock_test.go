package processors

import (
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"testing"
)

// Stopgap for the AI-prompt ref-chain regression + first brick of the ShadowDoc
// refactor: a prose block is resolvable by id from the authoritative block tree
// (everything is a block — no structured-vs-prose discrimination at lookup time;
// kind only matters when turning the block into context text). Block(id) on the lock-free DocView snapshot is
// the single accessor; BuildContextForID returns a prose block's markdown content.

func TestShadowDocument_getBlock_resolvesProse(t *testing.T) {
	doc := block.NewDocView("", []domain.SieveBlock{
		{ID: "pr-1", Kind: block.KindProse, Attrs: map[string]interface{}{"content": "the quick brown fox"}},
		{ID: "co-1", Kind: "code", Attrs: map[string]interface{}{"id": "co-1", "source": "x=1"}},
	}, newTestRegistry())
	b, ok := doc.Block("pr-1")
	if !ok {
		t.Fatalf("Block(pr-1): want found, got ok=%v", ok)
	}
	if b.Kind != block.KindProse || b.Content() != "the quick brown fox" {
		t.Fatalf("Block(pr-1): got %+v", b)
	}
	if _, ok := doc.Block("nope"); ok {
		t.Fatalf("Block(nope): want not found")
	}
}

func TestBuildContextForID_resolvesProseContentFromDoc(t *testing.T) {
	doc := block.NewDocView("", []domain.SieveBlock{
		{ID: "pr-1", Kind: block.KindProse, Attrs: map[string]interface{}{"content": "the quick brown fox"}},
		{ID: "pr-2", Kind: block.KindProse, Attrs: map[string]interface{}{"content": "second paragraph"}},
	}, newTestRegistry())
	if got := newTestRegistry().BuildContextForID("pr-1", doc, map[string]bool{}, nil); got.Content != "the quick brown fox" {
		t.Fatalf("prose context: got %q", got.Content)
	}
}

func TestBuildContextForID_gathersProseRefChain(t *testing.T) {
	// A selection-derived ref chain "pr-1,pr-2,pr-3" must gather every block's
	// content — the regression the user hit (chain resolved to nothing for prose).
	doc := block.NewDocView("", []domain.SieveBlock{
		{ID: "pr-1", Kind: block.KindProse, Attrs: map[string]interface{}{"content": "alpha"}},
		{ID: "pr-2", Kind: block.KindProse, Attrs: map[string]interface{}{"content": "beta"}},
		{ID: "pr-3", Kind: block.KindProse, Attrs: map[string]interface{}{"content": "gamma"}},
	}, newTestRegistry())
	seen := map[string]bool{}
	var got []string
	for _, id := range []string{"pr-1", "pr-2", "pr-3"} {
		if c := newTestRegistry().BuildContextForID(id, doc, seen, nil); !c.IsEmpty() {
			got = append(got, c.Content)
		}
	}
	if len(got) != 3 || got[0] != "alpha" || got[1] != "beta" || got[2] != "gamma" {
		t.Fatalf("ref chain gather: got %v", got)
	}
}
