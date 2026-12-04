package ink

import (
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
)

// A page's children are its transcript's elements, sharing the stored attrs; it has none without a
// transcript; it neither bears nor updates text; its markdown is its transcript's, and a note's is its
// pages' in order.
func TestInkPageKind_ChildrenAreTheTranscript(t *testing.T) {
	newTestNotebooks(t)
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
	if domain.PageBoundsUnbounded != link.BoundsUnbounded.String() {
		t.Errorf("a whiteboard page's bounds are %q in a notebook and %q on the link", domain.PageBoundsUnbounded, link.BoundsUnbounded)
	}
	var processor block.BlockProcessor = kind
	if _, ok := processor.(block.TextBearer); ok {
		t.Error("ink-page bears text")
	}
	if _, ok := processor.(block.TextUpdater); ok {
		t.Error("ink-page updates text")
	}

}

// A page's job status is its transcription's state: no status is a page with no job, COMPLETE. A page
// waits to be transcribed when it is PENDING, or never transcribed with no job. Written on, a page whose
// job has ended waits again, keeping its transcript, PENDING, or goes back to no job when it has none,
// its error gone either way; a page waiting or being transcribed is left as it is.
func TestInkPageKind_StatusDueAndMarkDue(t *testing.T) {
	transcribed := map[string]interface{}{AttrTranscriptKey: "k"}
	for _, tc := range []struct {
		name   string
		status string
		attrs  map[string]interface{}
		read   string
		due    bool
		marked string
	}{
		{"never transcribed", "", nil, block.BlockStatusComplete, true, ""},
		{"transcribed", block.BlockStatusComplete, transcribed, block.BlockStatusComplete, false, block.BlockStatusPending},
		{"waiting again", block.BlockStatusPending, transcribed, block.BlockStatusPending, true, block.BlockStatusPending},
		{"waiting, never transcribed", block.BlockStatusPending, nil, block.BlockStatusPending, true, block.BlockStatusPending},
		{"being transcribed", block.BlockStatusDispatched, transcribed, block.BlockStatusDispatched, false, block.BlockStatusDispatched},
		{"failed, transcribed before", block.BlockStatusError, transcribed, block.BlockStatusError, false, block.BlockStatusPending},
		{"failed, never transcribed", block.BlockStatusError, nil, block.BlockStatusError, false, ""},
		{"timed out", block.BlockStatusTimeout, transcribed, block.BlockStatusTimeout, false, block.BlockStatusPending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kind := NewInkPageKind()
			pg := domain.SieveBlock{ID: page(1).String(), Kind: KindInkPage, Attrs: map[string]interface{}{"error": "once"}}
			for k, v := range tc.attrs {
				pg.Attrs[k] = v
			}
			if tc.status != "" {
				pg.Attrs["status"] = tc.status
			}
			if got := kind.Status(&pg); got != tc.read {
				t.Errorf("Status = %q, want %q", got, tc.read)
			}
			if got := kind.Due(&pg); got != tc.due {
				t.Errorf("Due = %t, want %t", got, tc.due)
			}
			kind.MarkDue(&pg)
			if got := pg.StringAttr("status"); got != tc.marked {
				t.Errorf("marked due: status %q, want %q", got, tc.marked)
			}
			waiting := tc.read == block.BlockStatusPending || tc.read == block.BlockStatusDispatched
			if _, kept := pg.Attrs["error"]; kept != waiting {
				t.Errorf("marked due: error kept %t", kept)
			}
			if pg.Attrs[AttrTranscriptKey] != tc.attrs[AttrTranscriptKey] {
				t.Errorf("marked due: transcript key %v", pg.Attrs[AttrTranscriptKey])
			}
		})
	}
}
