package ink

import (
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/domain"
)

// A page's children are its transcript's elements, sharing the stored attrs; it has none without a
// transcript; it neither bears nor updates text; its markdown is its transcript's, and a note's is its
// pages' in order.
func TestInkPageKind_ChildrenAreTheTranscript(t *testing.T) {
	newTestContainers(t)
	kind := NewInkPageKind()
	first := domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": "The worktop is 2400"})
	second := domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": "by 600"})
	pg := domain.SieveBlock{ID: page(1).String(), Kind: KindInkPage, Attrs: map[string]interface{}{
		"id": page(1).String(), AttrTranscript: domain.Elements{first, second}}}
	children := kind.Children(&pg)
	if len(children) != 2 || children[0].ID != first.ID || children[1].ID != second.ID {
		t.Fatalf("children = %v", children)
	}
	children[0].Attrs["content"] = "changed"
	if again := kind.Children(&pg); again[0].Attrs["content"] != "changed" {
		t.Errorf("a child does not share the stored attrs: %v", again[0].Attrs)
	}
	if md := kind.MarkdownRepresentation(pg, ""); md != "changed\n\nby 600" {
		t.Errorf("markdown = %q", md)
	}
	bare := domain.SieveBlock{ID: page(2).String(), Kind: KindInkPage, Attrs: map[string]interface{}{"id": page(2).String()}}
	if len(kind.Children(&bare)) != 0 || kind.MarkdownRepresentation(bare, "") != "" {
		t.Errorf("a page with no transcript has children or markdown")
	}
	var processor block.BlockProcessor = kind
	if _, ok := processor.(block.TextBearer); ok {
		t.Error("ink-page bears text")
	}
	if _, ok := processor.(block.TextUpdater); ok {
		t.Error("ink-page updates text")
	}

	note := domain.SieveBlock{Kind: KindDigitalNote, Attrs: map[string]interface{}{"note": map[string]interface{}{
		"pages": []interface{}{bare.Attrs, pg.Attrs}}}}
	if md := NewDigitalNoteKind().MarkdownRepresentation(note, ""); md != "changed\n\nby 600" {
		t.Errorf("note markdown = %q", md)
	}
}
