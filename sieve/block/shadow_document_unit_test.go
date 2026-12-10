package block

import (
	"slices"
	"strings"
	"testing"
	"time"

	"sieve/sieve/domain"
)

// ShadowDocument unit tests (white-box: same package as ShadowDocument). These
// exercise data mechanics that do NOT serialize prose, so they need no processor
// registry — construction via the struct + internal accessors is legitimate here.

func TestContentForSave_markdownModeIsVerbatim(t *testing.T) {
	md := "# Hello\n\n```ai-block\nid: ab-1234\nresponse: original\n```"
	shadow := &ShadowDocument{
		UUID:             "test-uuid",
		mdModeBuffer:     md,
		rawAuthoritative: true,
	}

	result := shadow.ContentForSave()

	if result != md {
		t.Errorf("expected ContentForSave to return markdown verbatim, got:\n%s", result)
	}
}

// Editor mechanic: a SetBlock update must win in ContentForSave, and sibling
// blocks are preserved. Kind-agnostic — uses a fake block, not prose/ai (this is
// not a prose test).
func TestContentForSave_replacesBlockInWysiwyg(t *testing.T) {
	ResetRegistry()
	RegisterProcessor(newFakeProc("fk"))
	t.Cleanup(ResetRegistry)

	shadow := &ShadowDocument{
		UUID:  "test-uuid",
		codec: NewDocumentCodec(GlobalRegistry()),
		LiveBlocks: LiveBlocks{Blocks: []domain.SieveBlock{
			{ID: "fk-1", Kind: "fk", Attrs: map[string]interface{}{"id": "fk-1", "response": "Old answer"}},
			{ID: "fk-2", Kind: "fk", Attrs: map[string]interface{}{"id": "fk-2", "keep": "me"}},
		}},
	}

	shadow.MergeBlock(domain.SieveBlock{ID: "fk-1", Kind: "fk", Attrs: map[string]interface{}{"response": "New answer"}})

	result := shadow.ContentForSave()
	if !strings.Contains(result, "response: New answer") {
		t.Errorf("expected updated response in save, got:\n%s", result)
	}
	if strings.Contains(result, "Old answer") {
		t.Errorf("expected old response gone, got:\n%s", result)
	}
	if !strings.Contains(result, "keep: me") {
		t.Errorf("expected sibling block preserved, got:\n%s", result)
	}
}

// ResolveAnchor is the whole translation between how the wire names a position
// (the block it follows) and the index every insertion path takes. These five
// statements are all an anchor can make.
func TestShadowDocument_ResolveAnchor(t *testing.T) {
	shadow := &ShadowDocument{
		UUID:       "test-uuid",
		LiveBlocks: LiveBlocks{Blocks: []domain.SieveBlock{{ID: "b1", Kind: "code"}, {ID: "b2", Kind: "code"}, {ID: "b3", Kind: "code"}}},
	}
	for _, tc := range []struct {
		name   string
		anchor Anchor
		want   int
	}{
		{"after the first block", Anchor{AfterBlockID: "b1"}, 1},
		{"after the last block", Anchor{AfterBlockID: "b3"}, 3},
		{"after a block this document does not hold", Anchor{AfterBlockID: "gone"}, AppendIndex},
		{"the front", Anchor{AtFront: true}, 0},
		{"no anchor at all", Anchor{}, AppendIndex},
		{"an id wins over the front", Anchor{AfterBlockID: "b1", AtFront: true}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shadow.ResolveAnchor(tc.anchor); got != tc.want {
				t.Errorf("ResolveAnchor(%+v) = %d, want %d", tc.anchor, got, tc.want)
			}
		})
	}
}

// A resolved AppendIndex must reach the end of the document, never the front —
// the direction a naive negative clamp gets wrong.
func TestShadowDocument_insertBlockAtAppendsOnAppendIndex(t *testing.T) {
	shadow := &ShadowDocument{UUID: "test-uuid", LiveBlocks: LiveBlocks{Blocks: []domain.SieveBlock{{ID: "b1"}, {ID: "b2"}}}}
	shadow.insertBlockAt(AppendIndex, domain.SieveBlock{ID: "new"})
	if got := shadow.Blocks[len(shadow.Blocks)-1].ID; got != "new" {
		t.Errorf("AppendIndex must land at the end; document is %v", shadow.Blocks)
	}
}

// A document's LiveBlocks hook is its autosave: a job's patch arms the
// debounce, and a job's claim does not.
func TestShadowDocument_liveBlocksHookArmsTheDebounce(t *testing.T) {
	for _, tc := range []struct {
		name  string
		op    func(s *ShadowDocument)
		armed bool
	}{
		{"PatchBlock", func(s *ShadowDocument) {
			s.PatchBlock(domain.SieveBlock{ID: "b", Attrs: map[string]interface{}{"k": "v"}})
		}, true},
		{"TryDispatch", func(s *ShadowDocument) { s.TryDispatch("b") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shadow := NewShadow("test-uuid", "", NewDocumentCodec(GlobalRegistry()), time.Hour, func() {})
			t.Cleanup(shadow.StopDebounce)
			shadow.Blocks = []domain.SieveBlock{{ID: "b", Kind: "code", Attrs: map[string]interface{}{"status": BlockStatusPending}}}
			tc.op(shadow)
			shadow.mu.Lock()
			armed := shadow.timer != nil
			shadow.mu.Unlock()
			if armed != tc.armed {
				t.Errorf("debounce armed = %v, want %v", armed, tc.armed)
			}
		})
	}
}

// A document owes a save from a change until a save that took the change is
// written. A save being written counts as written unless the document changes
// under it or it fails; SaveWritten and SaveNotWritten say what their caller
// has to tell, and onOwedChanged is heard each time a change to the document
// changes whether a save is owed.
func TestShadowDocument_OwesASaveUntilOneIsWritten(t *testing.T) {
	for _, tc := range []struct {
		name string
		// during is what happens between BeginSave and the save ending.
		during       func(s *ShadowDocument)
		written      bool
		wantSettled  bool
		wantReopened bool
		wantOwing    bool
		wantHeard    int
	}{
		{"the save is written", nil, true, true, false, false, 1},
		{"the document changes while the save is written", func(s *ShadowDocument) { s.SetMarkdown("later") }, true, false, false, true, 2},
		{"the save is not written", nil, false, false, true, true, 1},
		{"the document changes while a save that fails is written", func(s *ShadowDocument) { s.SetMarkdown("later") }, false, false, false, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shadow := NewShadow("test-uuid", "", NewDocumentCodec(GlobalRegistry()), time.Hour, func() {})
			t.Cleanup(shadow.StopDebounce)
			// Markdown mode: what the document holds is the text it was last given.
			shadow.rawAuthoritative = true
			heard := 0
			shadow.SetOnOwedChanged(func() { heard++ })
			if shadow.OwesSave() {
				t.Fatal("a document nobody changed owes a save")
			}
			shadow.SetMarkdown("first")
			shadow.SetMarkdown("second")
			if !shadow.OwesSave() || heard != 1 {
				t.Fatalf("after two changes the document owes a save: %v, heard %d times; want true, once", shadow.OwesSave(), heard)
			}

			ticket := shadow.BeginSave()
			if shadow.OwesSave() {
				t.Error("the document owes a save while the one that took its changes is being written")
			}
			if shadow.SetMarkdown(ticket.Content); shadow.OwesSave() || heard != 1 {
				t.Errorf("stating what the document holds: owes %v, heard %d; want false, 1", shadow.OwesSave(), heard)
			}
			if tc.during != nil {
				tc.during(shadow)
			}
			var settled, reopened bool
			if tc.written {
				settled = shadow.SaveWritten(ticket, domain.HashContent([]byte(ticket.Content)))
			} else {
				reopened = shadow.SaveNotWritten(ticket)
			}
			if settled != tc.wantSettled || reopened != tc.wantReopened {
				t.Errorf("the save ended settled %v, reopened %v; want %v, %v", settled, reopened, tc.wantSettled, tc.wantReopened)
			}
			if got := shadow.OwesSave(); got != tc.wantOwing {
				t.Errorf("after the save the document owes one: %v, want %v", got, tc.wantOwing)
			}
			if heard != tc.wantHeard {
				t.Errorf("heard whether the document owes a save change %d times, want %d", heard, tc.wantHeard)
			}
		})
	}
}

// Every change to a document that changes whether a save is owed has told the
// listener by the time the call making it returns, and has told it with the
// document's lock released: a listener asking the document whether a save is
// owed is answered with the change in it.
func TestShadowDocument_TellsWhetherASaveIsOwedBeforeAChangeReturns(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(s *ShadowDocument)
	}{
		{"SetMarkdown", func(s *ShadowDocument) { s.SetMarkdown("```fk\nid: fk-2\nkeep: me\n```") }},
		{"ApplyOp", func(s *ShadowDocument) {
			_ = s.ApplyOp(BlockOp{Type: "update-block", BlockID: "fk-1", Attrs: map[string]interface{}{"response": "changed"}})
		}},
		{"ReplaceBlock", func(s *ShadowDocument) {
			s.ReplaceBlock("fk-1", domain.SieveBlock{ID: "fk-1", Kind: "fk", Attrs: map[string]interface{}{"id": "fk-1", "response": "replaced"}})
		}},
		{"MergeBlock", func(s *ShadowDocument) {
			s.MergeBlock(domain.SieveBlock{ID: "fk-2", Kind: "fk", Attrs: map[string]interface{}{"id": "fk-2"}})
		}},
		{"PatchBlock", func(s *ShadowDocument) {
			s.PatchBlock(domain.SieveBlock{ID: "fk-1", Attrs: map[string]interface{}{"response": "patched"}})
		}},
		{"StoredAs", func(s *ShadowDocument) { s.StoredAs(domain.HashContent([]byte("other"))) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ResetRegistry()
			RegisterProcessor(newFakeProc("fk"))
			t.Cleanup(ResetRegistry)
			shadow := NewShadow("test-uuid", "", NewDocumentCodec(GlobalRegistry()), time.Hour, func() {})
			t.Cleanup(shadow.StopDebounce)
			shadow.Blocks = []domain.SieveBlock{{ID: "fk-1", Kind: "fk", Attrs: map[string]interface{}{"id": "fk-1", "response": "first"}}}
			var heard []bool
			shadow.SetOnOwedChanged(func() { heard = append(heard, shadow.OwesSave()) })

			tc.change(shadow)

			if !slices.Equal(heard, []bool{true}) {
				t.Errorf("when the change returned the listener had read %v, want [true]", heard)
			}
		})
	}
}

// Whether a save is owed is the hash of what the document would write against
// the hash of what is stored, and nothing of how the document came to hold it.
func TestShadowDocument_OwesASaveExactlyWhileItsContentIsNotWhatIsStored(t *testing.T) {
	shadow := NewShadow("test-uuid", "", NewDocumentCodec(GlobalRegistry()), time.Hour, func() {})
	t.Cleanup(shadow.StopDebounce)
	shadow.rawAuthoritative = true
	heard := 0
	shadow.SetOnOwedChanged(func() { heard++ })

	for _, step := range []struct {
		name      string
		act       func()
		wantOwing bool
		wantHeard int
	}{
		{"the store is said to hold other content", func() { shadow.StoredAs(domain.HashContent([]byte("stored"))) }, true, 1},
		{"the document is given what is stored", func() { shadow.SetMarkdown("stored") }, false, 2},
		{"it is given what it holds again", func() { shadow.SetMarkdown("stored") }, false, 2},
		{"it is edited", func() { shadow.SetMarkdown("stored, and more") }, true, 3},
		{"it is edited again", func() { shadow.SetMarkdown("stored, and more still") }, true, 3},
		{"the edits are taken back", func() { shadow.SetMarkdown("stored") }, false, 4},
	} {
		step.act()
		if got := shadow.OwesSave(); got != step.wantOwing || heard != step.wantHeard {
			t.Errorf("%s: owes a save %v, heard %d times; want %v, %d", step.name, got, heard, step.wantOwing, step.wantHeard)
		}
	}
}
