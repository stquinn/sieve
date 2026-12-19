package block

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"sieve/ident"
	"sieve/sieve/domain"
)

type mockProcessor struct {
	FencedSerializer
	FencedDeserializer
	actionsFn   func([]ContentEntry) SupportedActions
	transformFn func([]ContentEntry) map[string]interface{}
}

func (p *mockProcessor) Kind() string { return p.FencedDeserializer.Kind }

func (p *mockProcessor) Mode() BlockMode {
	return BlockModeBlock
}

func (p *mockProcessor) InitAttrs(id string, overrides map[string]interface{}) map[string]interface{} {
	attrs := map[string]interface{}{"id": id, "status": string(domain.BlockStatusPending)}
	for k, v := range overrides {
		attrs[k] = v
	}
	return attrs
}
func (p *mockProcessor) IsSupportedContent(entries []ContentEntry) SupportedActions {
	if p.actionsFn != nil {
		return p.actionsFn(entries)
	}
	return SupportedActions{}
}
func (p *mockProcessor) Transform(entries []ContentEntry, _ string, _ string, action Action) map[string]interface{} {
	if p.transformFn != nil {
		return p.transformFn(entries)
	}
	return nil
}
func (p *mockProcessor) BuildContext(_ domain.SieveBlock, _ ContainerView, _ map[string]bool) AIContext {
	return AIContext{}
}
func (p *mockProcessor) MarkdownRepresentation(_ domain.SieveBlock, _ string) string { return "" }
func (p *mockProcessor) DescribeJob(_ JobContext) *ProcessorJob                      { return nil }
func (p *mockProcessor) OnChange(_ *domain.SieveBlock)                               {}

func TestRegisterProcessor_storesInRegistry(t *testing.T) {
	mock := &mockProcessor{FencedDeserializer: FencedDeserializer{Kind: "test-kind"}}
	reg := newTestRegistry(mock)
	if reg.Get("test-kind") == nil {
		t.Fatal("expected processor to be registered, got nil")
	}
}

func TestRegisterProcessor_unknownKindReturnsNil(t *testing.T) {
	if NewRegistry().Get("no-such-kind") != nil {
		t.Fatal("expected nil for unregistered kind")
	}
}

func TestPasteMatchers_firstMatchWins(t *testing.T) {
	specific := &mockProcessor{
		FencedDeserializer: FencedDeserializer{Kind: "specific"},
		actionsFn: func(entries []ContentEntry) SupportedActions {
			for _, e := range entries {
				if e.MIMEType == "text/plain" && e.Content == "target" {
					return SupportedActions{Kind: "specific", Actions: []Action{ActionPaste}}
				}
			}
			return SupportedActions{Kind: "specific"}
		},
		transformFn: func(entries []ContentEntry) map[string]interface{} {
			return map[string]interface{}{"winner": "specific"}
		},
	}
	general := &mockProcessor{
		FencedDeserializer: FencedDeserializer{Kind: "general"},
		actionsFn: func(_ []ContentEntry) SupportedActions {
			return SupportedActions{Kind: "general", Actions: []Action{ActionPaste}}
		},
		transformFn: func(_ []ContentEntry) map[string]interface{} {
			return map[string]interface{}{"winner": "general"}
		},
	}
	reg := newTestRegistry(specific, general)

	for _, p := range reg.Ordered() {
		if p.IsSupportedContent([]ContentEntry{{MIMEType: "text/plain", Content: "target"}}).Has(ActionPaste) {
			overrides := p.Transform([]ContentEntry{{MIMEType: "text/plain", Content: "target"}}, "", "", ActionPaste)
			if overrides["winner"] != "specific" {
				t.Errorf("expected specific to win, got %v", overrides["winner"])
			}
			break
		}
	}
}

// A copied block round-trips as its own kind: an upgrading processor (diagram,
// which greedily claims mermaid source) is registered FIRST, yet a pasted
// sieve/code view still comes back as code — the self-kind pass wins. The same
// raw mermaid TEXT (no sieve view) still upgrades to diagram in the general pass.
func TestFirstPasteMatch_selfKindBeatsUpgrade(t *testing.T) {
	// diagram: registered first, claims anything mermaid (sieve/code w/ mermaid OR raw text).
	diagram := &mockProcessor{
		FencedDeserializer: FencedDeserializer{Kind: "diagram"},
		actionsFn: func(entries []ContentEntry) SupportedActions {
			for _, e := range entries {
				if e.MIMEType == "sieve/diagram" {
					return SupportedActions{Kind: "diagram", Actions: []Action{ActionPaste}}
				}
				if k, attrs, ok := e.SieveAttrs(); ok && k == "code" && attrs["language"] == "mermaid" {
					return SupportedActions{Kind: "diagram", Actions: []Action{ActionPaste}} // "upgrade" a mermaid code block to a diagram
				}
				if e.MIMEType == "text/plain" && e.Content == "graph TD; A-->B" {
					return SupportedActions{Kind: "diagram", Actions: []Action{ActionPaste}} // raw mermaid text → diagram
				}
			}
			return SupportedActions{Kind: "diagram"}
		},
	}
	// code: claims its own sieve/code view.
	code := &mockProcessor{
		FencedDeserializer: FencedDeserializer{Kind: "code"},
		actionsFn: func(entries []ContentEntry) SupportedActions {
			for _, e := range entries {
				if k, _, ok := e.SieveAttrs(); ok && k == "code" {
					return SupportedActions{Kind: "code", Actions: []Action{ActionPaste}}
				}
			}
			return SupportedActions{Kind: "code"}
		},
	}
	reg := newTestRegistry(diagram, code)

	// Copied mermaid code block, in the order the clipboard carries it: the text
	// view first, the block's own sieve/code (lang=mermaid) view last.
	copied := []ContentEntry{
		{MIMEType: "text/plain", Content: "graph TD; A-->B"},
		{MIMEType: "sieve/code", Content: `{"id":"co-1","language":"mermaid","source":"graph TD; A-->B"}`},
	}
	if kind, _, _, ok := reg.FirstPasteMatch(copied, ActionPaste); !ok || kind != "code" {
		t.Fatalf("copied sieve/code (mermaid) should round-trip as code, got kind=%q ok=%v", kind, ok)
	}

	// Raw mermaid text only (no sieve view): general pass → diagram upgrade.
	raw := []ContentEntry{{MIMEType: "text/plain", Content: "graph TD; A-->B"}}
	if kind, _, _, ok := reg.FirstPasteMatch(raw, ActionPaste); !ok || kind != "diagram" {
		t.Fatalf("raw mermaid text should upgrade to diagram, got kind=%q ok=%v", kind, ok)
	}
}

// A copied block's own view rides LAST on a real clipboard, behind the text and
// link views other applications read, and every processor reads its entries in
// order and answers on the first it can read. The registry hands each processor
// its own view first, so a kind that would take a leading link as a mere
// transform still claims its own copy; with no view (a partial-range copy) the
// order is the clipboard's and the link stays a link.
func TestFirstPasteMatch_ownViewFirstInRealClipboardOrder(t *testing.T) {
	const view = `{"kind":"card","id":"card-src-1","href":"https://example.com/a"}`
	slice := ContentEntry{MIMEType: "sieve/slice", Content: `[[{"mimeType":"sieve/card","content":"{}"}]]`}
	for _, tc := range []struct {
		name    string
		entries []ContentEntry
		wantOK  bool
	}{
		{"C1-smart-card: own view last, behind a link", []ContentEntry{
			{MIMEType: "text/plain", Content: ""},
			{MIMEType: "text/html", Content: `<div data-type="sieve-card"></div>`},
			slice,
			{MIMEType: "text/uri-list", Content: "https://example.com/a"},
			{MIMEType: "sieve/card", Content: view},
		}, true},
		{"partial range: no view, the link is not claimed", []ContentEntry{
			{MIMEType: "text/plain", Content: "https://example.com/a"},
			{MIMEType: "text/uri-list", Content: "https://example.com/a"},
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen []ContentEntry
			reg := newTestRegistry(&mockProcessor{
				FencedDeserializer: FencedDeserializer{Kind: "card"},
				actionsFn: func(entries []ContentEntry) SupportedActions {
					seen = entries
					for _, e := range entries {
						if k, _, ok := e.SieveAttrs(); ok && k == "card" {
							return SupportedActions{Kind: "card", Actions: []Action{ActionPaste}}
						}
						if e.MIMEType == "text/uri-list" {
							return SupportedActions{Kind: "card", Actions: []Action{ActionTransform}}
						}
					}
					return SupportedActions{Kind: "card"}
				},
			})
			kind, _, fromDetection, ok := reg.FirstPasteMatch(tc.entries, ActionPaste)
			if ok != tc.wantOK {
				t.Fatalf("FirstPasteMatch ok = %v (kind %q), want %v", ok, kind, tc.wantOK)
			}
			if !ok {
				if len(seen) != len(tc.entries) || seen[0].MIMEType != tc.entries[0].MIMEType {
					t.Errorf("with no view the processor must see the clipboard's order, saw %v", seen)
				}
				return
			}
			if kind != "card" || fromDetection {
				t.Errorf("claimed by %q (detection %v), want the self-kind card", kind, fromDetection)
			}
			if seen[0].MIMEType != "sieve/card" {
				t.Errorf("the processor must see its own view first, saw %s first", seen[0].MIMEType)
			}
		})
	}
}

// ViewFirst moves only the named kind's views, keeps everything else in its
// carried order, never moves sieve/slice, and is the identity without a view.
func TestContentEntries_ViewFirst(t *testing.T) {
	plain := ContentEntry{MIMEType: "text/plain", Content: "x"}
	slice := ContentEntry{MIMEType: "sieve/slice", Content: `[[]]`}
	code := ContentEntry{MIMEType: "sieve/code", Content: `{"source":"x"}`}
	diagram := ContentEntry{MIMEType: "sieve/diagram", Content: `{"source":"x"}`}
	in := ContentEntries{plain, slice, diagram, code}

	got := in.ViewFirst("code")
	want := ContentEntries{code, plain, slice, diagram}
	if len(got) != len(want) {
		t.Fatalf("ViewFirst(code) = %v, want %v", got, want)
	}
	for i := range want {
		if got[i].MIMEType != want[i].MIMEType {
			t.Fatalf("ViewFirst(code) = %v, want %v", got, want)
		}
	}
	for _, kind := range []string{"slice", "log"} {
		if same := in.ViewFirst(kind); &same[0] != &in[0] {
			t.Errorf("ViewFirst(%s) must return the entries as they are", kind)
		}
	}
}

func TestDetectExtractions_returnsActionsPerKind(t *testing.T) {
	// Register a mock that offers extract for a specific sieve/diagram entry.
	extractable := &mockProcessor{
		FencedDeserializer: FencedDeserializer{Kind: "diagram"},
		actionsFn: func(entries []ContentEntry) SupportedActions {
			for _, e := range entries {
				if e.MIMEType == "sieve/diagram" {
					return SupportedActions{Kind: "diagram", Actions: []Action{ActionExtract}}
				}
			}
			return SupportedActions{Kind: "diagram"}
		},
	}
	reg := newTestRegistry(extractable)

	entries := []ContentEntry{{MIMEType: "sieve/diagram", Content: `{"diagramType":"mermaid","source":"graph TD;A-->B"}`}}
	offers := reg.DetectExtractions("prose", entries)
	if len(offers) == 0 {
		t.Fatal("expected at least one offer, got none")
	}
	for _, o := range offers {
		if len(o.Actions) == 0 {
			t.Fatalf("offer for kind %q has no actions", o.Kind)
		}
	}
}

// A source nested inside a composite (its entries carry Context["parentId"]) must
// never be offered an in-place action: TRANSFORM and UNDO-SMART-PASTE replace the
// source block by id, and the only id available is the parent composite's —
// replacing it would clobber the whole composite. DetectExtractions maps any
// Transform -> Extract for nested sources and drops the rest, so the extracted copy
// lands after a surviving parent.
func TestDetectExtractions_nestedSourceNeverOffersTransform(t *testing.T) {
	mock := &mockProcessor{
		FencedDeserializer: FencedDeserializer{Kind: "diagram"},
		actionsFn: func(entries []ContentEntry) SupportedActions {
			return SupportedActions{Kind: "diagram", Actions: []Action{ActionExtract, ActionTransform, ActionUndoSmartPaste}}
		},
	}
	reg := newTestRegistry(mock)

	entries := []ContentEntry{{
		MIMEType: "text/plain",
		Content:  "graph TD;A-->B",
		Context:  map[string]interface{}{"parentId": "ai-b42a"},
	}}
	offers := reg.DetectExtractions("prose", entries)
	if len(offers) == 0 {
		t.Fatal("expected at least one offer, got none")
	}
	for _, o := range offers {
		if o.Has(ActionTransform) || o.Has(ActionUndoSmartPaste) {
			t.Errorf("nested source (parentId set) must not be offered an in-place action; got %v for kind %q", o.Actions, o.Kind)
		}
		if !o.Has(ActionExtract) {
			t.Errorf("nested source must still be offered EXTRACT (additive); got %v for kind %q", o.Actions, o.Kind)
		}
	}
}

// Convertible: a whole ai-block, recognised by its own view, and a whole block
// that says it is read-only cannot be converted; content nested in either can.
func TestContentEntries_Convertible(t *testing.T) {
	exchange := ContentEntry{MIMEType: "sieve/" + KindAIBlock, Content: `{"answer":[]}`}
	readOnly := map[string]interface{}{"readOnly": true}
	nested := map[string]interface{}{"parentId": "host"}
	for _, tc := range []struct {
		name    string
		entries ContentEntries
		want    bool
	}{
		{name: "a whole ai-block", entries: ContentEntries{{MIMEType: "text/plain", Content: "x"}, exchange}, want: false},
		{name: "a whole block that says it is read-only", entries: ContentEntries{
			{MIMEType: "text/plain", Content: "x", Context: readOnly},
			{MIMEType: "sieve/exhibit", Content: `{}`, Context: readOnly},
		}, want: false},
		{name: "a whole block that does not", entries: ContentEntries{{MIMEType: "sieve/exhibit", Content: `{}`}}, want: true},
		{name: "a block nested in an ai-block", entries: ContentEntries{{MIMEType: "sieve/code", Content: `{}`, Context: nested}}, want: true},
		{name: "a fence in an ai-block's prose", entries: ContentEntries{{MIMEType: "text/plain", Content: "x", Context: nested}, exchange}, want: true},
		{name: "nested content stamped read-only", entries: ContentEntries{{MIMEType: "sieve/code", Content: `{}`, Context: map[string]interface{}{"parentId": "host", "readOnly": true}}}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.entries.Convertible(); got != tc.want {
				t.Errorf("Convertible() = %v, want %v", got, tc.want)
			}
		})
	}
}

// Ids are opaque UUIDs and carry no kind. NewSieveBlock mints on BOTH sides of the
// id invariant.
func TestNewSieveBlock_MintsUUID(t *testing.T) {
	b := domain.NewSieveBlock(KindProse, "", map[string]interface{}{"content": "hi"})
	if !ident.Valid(b.ID) {
		t.Fatalf("minted id %q is not a uuid", b.ID)
	}
	if b.Attrs["id"] != b.ID {
		t.Fatalf("two-sided invariant broken: ID=%q Attrs[id]=%v", b.ID, b.Attrs["id"])
	}
	if other := domain.NewSieveBlock(KindProse, "", nil); other.ID == b.ID {
		t.Fatalf("expected unique ids, got %q twice", b.ID)
	}
}

func TestNewSieveBlock_KeepsGivenID(t *testing.T) {
	b := domain.NewSieveBlock(KindProse, "pr-3f2a", nil)
	if b.ID != "pr-3f2a" || b.Attrs["id"] != "pr-3f2a" {
		t.Fatalf("given id not preserved on both sides: ID=%q Attrs[id]=%v", b.ID, b.Attrs["id"])
	}
}

// A block's own FENCED form is the same self-declaration its sieve/<kind> view
// is, so it must take the round-trip pass too. Without this a general text
// matcher — registered earlier and clever about raw content — claims the bytes on
// the way past and the block comes back as something else entirely.
func TestFirstPasteMatch_fencedFormIsSelfKind(t *testing.T) {
	// A greedy earlier claimant: anything with a newline in it reads as code.
	code := &mockProcessor{
		FencedDeserializer: FencedDeserializer{Kind: "code"},
		actionsFn: func(entries []ContentEntry) SupportedActions {
			for _, e := range entries {
				if e.MIMEType == "text/plain" && e.Content != "" {
					return SupportedActions{Kind: "code", Actions: []Action{ActionPaste}}
				}
			}
			return SupportedActions{Kind: "code"}
		},
	}
	// ai-block claims only its own fence.
	aiBlock := &mockProcessor{
		FencedDeserializer: FencedDeserializer{Kind: "ai-block"},
		actionsFn: func(entries []ContentEntry) SupportedActions {
			for _, e := range entries {
				if (FencedDeserializer{Kind: "ai-block"}).Shapes()[0].Wraps(e.Content) {
					return SupportedActions{Kind: "ai-block", Actions: []Action{ActionPaste}}
				}
			}
			return SupportedActions{Kind: "ai-block"}
		},
	}
	reg := newTestRegistry(code, aiBlock)

	fence := []ContentEntry{{MIMEType: "text/plain", Content: "```ai-block\nid: ab-1\nstatus: COMPLETE\n```"}}
	kind, _, fromDetection, ok := reg.FirstPasteMatch(fence, ActionPaste)
	if !ok || kind != "ai-block" {
		t.Fatalf("a pasted ai-block fence should come back as ai-block, got kind=%q ok=%v", kind, ok)
	}
	if fromDetection {
		t.Error("a round-trip is not detection — it must not be stamped smartPaste")
	}

	// The promotion is narrow: text that is NOT a registered kind's fence still
	// goes to whoever claims it in the general pass.
	plain := []ContentEntry{{MIMEType: "text/plain", Content: "```go\nx := 1\n```"}}
	if kind, _, _, ok := reg.FirstPasteMatch(plain, ActionPaste); !ok || kind != "code" {
		t.Fatalf("a ```go fence is not a kind's own form, got kind=%q ok=%v", kind, ok)
	}
}

// An aliased fence is the same self-declaration as a canonical one: pass 1b must
// walk EVERY shape a processor declares, not just its canonical one, so a fence
// tagged with an old kind name still round-trips through the processor that now
// answers to it.
func TestFirstPasteMatch_aliasedFenceIsSelfKind(t *testing.T) {
	renamed := &mockProcessor{
		FencedDeserializer: FencedDeserializer{Kind: "canon-kind", Aliases: []string{"legacy-kind"}},
		actionsFn: func(entries []ContentEntry) SupportedActions {
			return SupportedActions{Kind: "canon-kind", Actions: []Action{ActionPaste}}
		},
	}
	reg := newTestRegistry(renamed)

	fence := []ContentEntry{{MIMEType: "text/plain", Content: "```legacy-kind\nid: x\n```"}}
	kind, _, fromDetection, ok := reg.FirstPasteMatch(fence, ActionPaste)
	if !ok || kind != "canon-kind" {
		t.Fatalf("a pasted alias fence should come back as the canonical kind, got kind=%q ok=%v", kind, ok)
	}
	if fromDetection {
		t.Error("a round-trip is not detection — it must not be stamped smartPaste")
	}
}

// Pass 1b must gate the (potentially expensive) IsSupportedContent call behind
// the cheap shape check, not the other way round: a processor whose shape does
// NOT wrap the content must never have its IsSupportedContent invoked at all.
// The spy panics if called, so this test fails loudly if the check order
// regresses.
func TestFirstPasteMatch_pass1b_shapeGatesIsSupportedContent(t *testing.T) {
	spy := &mockProcessor{
		FencedDeserializer: FencedDeserializer{Kind: "spy-kind"},
		actionsFn: func([]ContentEntry) SupportedActions {
			panic("IsSupportedContent must not run before the shape check rules this processor out")
		},
	}
	real := &mockProcessor{
		FencedDeserializer: FencedDeserializer{Kind: "real-kind"},
		actionsFn: func([]ContentEntry) SupportedActions {
			return SupportedActions{Kind: "real-kind", Actions: []Action{ActionPaste}}
		},
	}
	reg := newTestRegistry(spy, real)

	fence := []ContentEntry{{MIMEType: "text/plain", Content: "```real-kind\nid: x\n```"}}
	kind, _, _, ok := reg.FirstPasteMatch(fence, ActionPaste)
	if !ok || kind != "real-kind" {
		t.Fatalf("want real-kind, got kind=%q ok=%v", kind, ok)
	}
}

// A registration-time wiring error — two flavours declaring the same on-disk
// fence tag (whether both as Kind, or one as Kind and the other as an alias) —
// must be LOUD, never resolved silently by registration order. Re-registering
// the SAME kind (a routine test-teardown pattern) must NOT trigger it.
func TestRegisterProcessor_collidingFenceTagPanics(t *testing.T) {
	reg := newTestRegistry(&mockProcessor{FencedDeserializer: FencedDeserializer{Kind: "collide-a"}})

	// Re-registering the SAME kind must not panic: it replaces the processor.
	reg.Register(&mockProcessor{FencedDeserializer: FencedDeserializer{Kind: "collide-a"}})

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected a panic on a colliding fence tag, got none")
		}
		msg, _ := r.(string)
		if !strings.Contains(msg, "collide-a") || !strings.Contains(msg, "collide-b") {
			t.Errorf("panic message should name both processors, got %q", msg)
		}
	}()
	// A DIFFERENT kind declaring "collide-a" as an ALIAS collides with the
	// already-registered "collide-a" processor above.
	reg.Register(&mockProcessor{FencedDeserializer: FencedDeserializer{Kind: "collide-b", Aliases: []string{"collide-a"}}})
}

func TestRegionShape_Wraps(t *testing.T) {
	shape := FencedDeserializer{Kind: "ai-block"}.Shapes()[0]
	cases := []struct {
		name    string
		content string
		want    bool
	}{
		{"the whole entry is the fence", "```ai-block\nid: x\n```", true},
		{"surrounding whitespace is not content", "\n  ```ai-block\nid: x\n```\n ", true},
		{"a longer kind is a different kind", "```ai-blockish\nid: x\n```", false},
		{"prose around it means the entry is a document, not a block", "hello\n```ai-block\nid: x\n```", false},
		{"an unterminated fence is not a region", "```ai-block\nid: x\n", false},
		{"a bare head is not a region", "```ai-block", false},
		{"another kind's fence", "```diagram\nsource: x\n```", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shape.Wraps(tc.content); got != tc.want {
				t.Errorf("Wraps(%q) = %v, want %v", tc.content, got, tc.want)
			}
		})
	}
	if (RegionShape{}).Wraps("```\nx\n```") {
		t.Error("a processor that declares no region must claim nothing")
	}
}

// HeldAssets reads every asset attr, in every spelling an asset reference takes,
// from the attrs or the face, and from a parent's elements; an asset of another
// document and a remote URL are not held.
func TestRegistry_HeldAssets(t *testing.T) {
	reg := newTestRegistry(newFakeParentProc("fk-parent"))
	self := domain.NewContainerAddress(elemDocUUID)
	own := "sieve://" + elemDocUUID + "/"
	cases := []struct {
		name  string
		block domain.SieveBlock
		want  []string
	}{
		{"smart-image src, absolute", domain.SieveBlock{Kind: "smart-image", Attrs: map[string]interface{}{"src": own + "holiday.png"}}, []string{"holiday.png"}},
		{"diagram svgAsset, relative", domain.SieveBlock{Kind: "diagram", Attrs: map[string]interface{}{"svgAsset": "/flow.svg"}}, []string{"flow.svg"}},
		{"served route", domain.SieveBlock{Kind: "smart-image", Attrs: map[string]interface{}{"src": "/ui/assets/" + elemDocUUID + "/a.png"}}, []string{"a.png"}},
		{"legacy bare filename", domain.SieveBlock{Kind: "smart-image", Attrs: map[string]interface{}{"src": ".assets/b.png"}}, []string{"b.png"}},
		{"reference uri on the face", domain.SieveBlock{Kind: "reference", Attrs: map[string]interface{}{domain.FaceAttr: map[string]interface{}{"uri": own + "plan.pdf"}}}, []string{"plan.pdf"}},
		{"held attachment asset", domain.SieveBlock{Kind: "reference", Attrs: map[string]interface{}{"asset": own + "spec.json"}}, []string{"spec.json"}},
		{"smart-card image", domain.SieveBlock{Kind: "smart-card", Attrs: map[string]interface{}{"image": "/ui/assets/" + elemDocUUID + "/card-img.png"}}, []string{"card-img.png"}},
		{"log parsed asset", domain.SieveBlock{Kind: "log", Attrs: map[string]interface{}{"parsedAssetRef": "/ui/assets/" + elemDocUUID + "/l-parsed.json"}}, []string{"l-parsed.json"}},
		{"another document's asset", domain.SieveBlock{Kind: "smart-image", Attrs: map[string]interface{}{"src": "sieve://" + elemOtherUUID + "/x.png"}}, nil},
		{"remote URL", domain.SieveBlock{Kind: "smart-card", Attrs: map[string]interface{}{"image": "https://example.com/x.png"}}, nil},
		{"a notebook's source, absolute", domain.SieveBlock{Kind: "digital-note", Attrs: map[string]interface{}{"source": own + "strokes.jsonl"}}, []string{"strokes.jsonl"}},
		{"a code block's source, a bare word", domain.SieveBlock{Kind: "code", Attrs: map[string]interface{}{"source": "strokes.jsonl"}}, nil},
		{"an ink page's drawing, absolute", domain.SieveBlock{Kind: "ink-page", Attrs: map[string]interface{}{"drawing": own + "drawing-p-k.svg"}}, []string{"drawing-p-k.svg"}},
		{"a drawing that is no address", domain.SieveBlock{Kind: "ink-page", Attrs: map[string]interface{}{"drawing": "/drawing-p-k.svg"}}, nil},
		{"an ink page's log, absolute", domain.SieveBlock{Kind: "ink-page", Attrs: map[string]interface{}{"strokes": own + "strokes-p.jsonl"}}, []string{"strokes-p.jsonl"}},
		{"an ink page's origin, a block's address", domain.SieveBlock{Kind: "ink-page", Attrs: map[string]interface{}{"origin": own + "019a0000-0000-7000-8000-000000000011"}}, nil},
		{"a code block's source, a relative path", domain.SieveBlock{Kind: "code", Attrs: map[string]interface{}{"source": "/etc/hosts"}}, nil},
		{"an element's image", parentBlock("fk-parent", element("smart-image", map[string]interface{}{"src": own + "answer.png"})), []string{"answer.png"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := reg.HeldAssets(tc.block, self); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("HeldAssets = %v, want %v", got, tc.want)
			}
		})
	}
}

// fakeSayingProc is a kind whose context is its `content` attr, headed by its
// address and carrying it again as its focus.
type fakeSayingProc struct{ fakeProc }

func (fakeSayingProc) BuildContext(blk domain.SieveBlock, doc ContainerView, _ map[string]bool) AIContext {
	ctx := doc.NodeContext(blk.ID, blk.StringAttr("content"))
	ctx.Tags = []Tag{{Label: FocusTag, Values: []string{blk.StringAttr("content")}}}
	return ctx
}

// ElementContexts reads each element as its kind reads it, in order, without the
// address its provider heads it with and with its tags, of its own kind; an
// element of a kind with no provider is left out.
func TestRegistry_ElementContexts(t *testing.T) {
	reg := newTestRegistry(&fakeSayingProc{fakeProc{FencedDeserializer: FencedDeserializer{Kind: "fk-saying"}}})
	els := []*domain.SieveBlock{
		{ID: "e1", Kind: "fk-saying", Attrs: map[string]interface{}{"content": "first"}},
		{ID: "e2", Kind: "fk-unregistered", Attrs: map[string]interface{}{"content": "lost"}},
		{ID: "e3", Kind: "fk-saying", Attrs: map[string]interface{}{"content": "second"}},
	}
	got := reg.ElementContexts(els, DocView{ContainerAddressing: ContainerAddressing{UUID: elemDocUUID}, registry: reg})
	want := []AIContext{
		{Kind: "fk-saying", Content: "first", Tags: []Tag{{Label: FocusTag, Values: []string{"first"}}}},
		{Kind: "fk-saying", Content: "second", Tags: []Tag{{Label: FocusTag, Values: []string{"second"}}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ElementContexts = %+v, want %+v", got, want)
	}
}

// fakeTextProc is a kind that bears its `content` attr as text, and accepts text
// edits when updates is set.
type fakeTextProc struct {
	fakeProc
}

func (fakeTextProc) NormalisedText(blk *domain.SieveBlock) []domain.TextSegment {
	return []domain.TextSegment{{Text: blk.StringAttr("content"), Class: domain.TextClassProse}}
}

type fakeWritableTextProc struct{ fakeTextProc }

// fakeTaggedParentProc is a parent that carries tags of its own: its "tags" attr.
type fakeTaggedParentProc struct{ fakeParentProc }

func (fakeTaggedParentProc) SearchTags(blk *domain.SieveBlock) []string {
	tags, _ := blk.Attrs["tags"].([]string)
	return tags
}

func (fakeWritableTextProc) UpdateText(*domain.SieveBlock, []domain.TextEdit) error { return nil }

// fakeWritableParentProc is a parent that hands text edits down to its children.
type fakeWritableParentProc struct{ fakeParentProc }

func (fakeWritableParentProc) UpdateText(*domain.SieveBlock, []domain.TextEdit) error { return nil }

// TextBearers walks every block that bears text, a parent before its children,
// and a block's text can be written only when its kind and every parent above it
// accept text edits. TextPlaces gives the same places in the same order, and
// Holds finds each one in its root. A block's tags are searched after its text
// and are no text of it: they are borne by nothing and have no place.
func TestRegistry_TextBearers(t *testing.T) {
	reg := newTestRegistry(
		&fakeTextProc{fakeProc{FencedDeserializer: FencedDeserializer{Kind: "fk-text"}}},
		&fakeWritableTextProc{fakeTextProc{fakeProc{FencedDeserializer: FencedDeserializer{Kind: "fk-writable"}}}},
		newFakeParentProc("fk-parent"),
		&fakeWritableParentProc{*newFakeParentProc("fk-writable-parent")},
		&fakeTaggedParentProc{*newFakeParentProc("fk-tagged-parent")},
	)
	tagged := func(tags []string, elements ...interface{}) domain.SieveBlock {
		b := parentBlock("fk-tagged-parent", elements...)
		b.Attrs["tags"] = tags
		return b
	}
	text := func(id, kind, content string) domain.SieveBlock {
		return domain.SieveBlock{ID: id, Kind: kind, Attrs: map[string]interface{}{"id": id, "content": content}}
	}
	child := func(id, kind, content string) map[string]interface{} {
		return element(kind, map[string]interface{}{"id": id, "content": content})
	}
	type bearing struct {
		id, root, text string
		writable       bool
	}
	cases := []struct {
		name   string
		blocks []domain.SieveBlock
		want   []bearing
		texts  []domain.BlockText
	}{
		{"a block", []domain.SieveBlock{text("a", "fk-writable", "one"), text("b", "fk-text", "two"), {ID: "c", Kind: "fk-none"}},
			[]bearing{{"a", "a", "one", true}, {"b", "b", "two", false}},
			[]domain.BlockText{{Block: "a", Text: "one"}, {Block: "b", Text: "two"}}},
		{"a parent with children", []domain.SieveBlock{parentBlock("fk-writable-parent", child("q", "fk-writable", "asked"), child("r", "fk-text", "read"))},
			[]bearing{{"q", "parent-1", "asked", true}, {"r", "parent-1", "read", false}},
			[]domain.BlockText{{Block: "parent-1", Text: "asked\nread"}}},
		{"a child whose parent is no TextUpdater", []domain.SieveBlock{parentBlock("fk-parent", child("q", "fk-writable", "asked"))},
			[]bearing{{"q", "parent-1", "asked", false}},
			[]domain.BlockText{{Block: "parent-1", Text: "asked"}}},
		{"a block whose text is empty", []domain.SieveBlock{text("e", "fk-text", ""), text("f", "fk-text", "kept")},
			[]bearing{{"e", "e", "", false}, {"f", "f", "kept", false}},
			[]domain.BlockText{{Block: "f", Text: "kept"}}},
		{"a parent whose children's texts are empty", []domain.SieveBlock{parentBlock("fk-parent", child("q", "fk-text", ""), child("r", "fk-text", ""))},
			[]bearing{{"q", "parent-1", "", false}, {"r", "parent-1", "", false}},
			nil},
		{"a tagged parent with children", []domain.SieveBlock{tagged([]string{"kubernetes", "infrastructure"}, child("q", "fk-text", "K8S upgrade"))},
			[]bearing{{"q", "parent-1", "K8S upgrade", false}},
			[]domain.BlockText{{Block: "parent-1", Text: "K8S upgrade\nkubernetes, infrastructure"}}},
		{"a tagged parent with no text", []domain.SieveBlock{tagged([]string{"sketch"})},
			nil,
			[]domain.BlockText{{Block: "parent-1", Text: "sketch"}}},
		{"a parent with no tags", []domain.SieveBlock{tagged(nil, child("q", "fk-text", "read"))},
			[]bearing{{"q", "parent-1", "read", false}},
			[]domain.BlockText{{Block: "parent-1", Text: "read"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []bearing
			for _, b := range reg.TextBearers(tc.blocks) {
				got = append(got, bearing{b.Block.ID, b.Root, b.Segments[0].Text, b.Writable})
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("TextBearers = %+v, want %+v", got, tc.want)
			}
			if texts := reg.SearchTexts(tc.blocks); !reflect.DeepEqual(texts, tc.texts) {
				t.Errorf("SearchTexts = %+v, want %+v", texts, tc.texts)
			}
			var places []bearing
			for _, p := range reg.TextPlaces(tc.blocks) {
				places = append(places, bearing{p.ID, p.Root, "", p.Writable})
			}
			var want []bearing
			for _, w := range tc.want {
				want = append(want, bearing{w.id, w.root, "", w.writable})
			}
			if !reflect.DeepEqual(places, want) {
				t.Errorf("TextPlaces = %+v, want %+v", places, want)
			}
			for _, w := range tc.want {
				root := tc.blocks[0]
				for _, b := range tc.blocks {
					if b.ID == w.root {
						root = b
					}
				}
				if !reg.Holds(root, w.id) {
					t.Errorf("Holds(%q, %q) = false", w.root, w.id)
				}
			}
			if reg.Holds(tc.blocks[0], "nowhere") {
				t.Error("Holds(nowhere) = true")
			}
		})
	}
}

// walkTree is a list whose second block holds a parent holding two children, and
// then a child of its own: depth two below the top level.
func walkTree() []domain.SieveBlock {
	leaf := func(id string) map[string]interface{} { return element("fk-leaf", map[string]interface{}{"id": id}) }
	inner := element("fk-parent", map[string]interface{}{"id": "c1", QuestionAttr: []interface{}{leaf("g1"), leaf("g2")}})
	outer := parentBlock("fk-parent", inner, leaf("c2"))
	return []domain.SieveBlock{{ID: "a", Kind: "fk-leaf"}, outer, {ID: "b", Kind: "fk-leaf"}}
}

// Walk visits every block in document order, each child after its holder and
// before the holder's next sibling, with the blocks holding it outermost first;
// breaking out stops it.
func TestRegistry_Walk(t *testing.T) {
	reg := newTestRegistry(newFakeParentProc("fk-parent"))
	type visit struct {
		id      string
		holders string
	}
	all := []visit{{"a", ""}, {"parent-1", ""}, {"c1", "parent-1"}, {"g1", "parent-1/c1"}, {"g2", "parent-1/c1"}, {"c2", "parent-1"}, {"b", ""}}
	for _, tc := range []struct {
		name   string
		stopAt string
		want   []visit
	}{
		{"every block, at any depth", "", all},
		{"stopped at a grandchild", "g1", all[:4]},
		{"stopped at the first block", "a", all[:1]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []visit
			for b, holders := range reg.Walk(walkTree()) {
				ids := make([]string, len(holders))
				for i, h := range holders {
					ids[i] = h.ID
				}
				got = append(got, visit{b.ID, strings.Join(ids, "/")})
				if b.ID == tc.stopAt {
					break
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Walk = %v, want %v", got, tc.want)
			}
		})
	}
}

// Find answers the block with an id, at any depth, and the blocks holding it;
// what it answers is the block in the list, so a write through it lands there.
func TestRegistry_Find(t *testing.T) {
	reg := newTestRegistry(newFakeParentProc("fk-parent"))
	for _, tc := range []struct {
		name, id string
		holders  []string
	}{
		{"a top-level block", "b", nil},
		{"a child", "c2", []string{"parent-1"}},
		{"a grandchild", "g2", []string{"parent-1", "c1"}},
		{"an absent id", "nowhere", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			blocks := walkTree()
			found, holders := reg.Find(blocks, tc.id)
			if tc.id == "nowhere" {
				if found != nil || holders != nil {
					t.Fatalf("Find = %v, %v, want nothing", found, holders)
				}
				return
			}
			if found == nil || found.ID != tc.id {
				t.Fatalf("Find = %v, want %s", found, tc.id)
			}
			var ids []string
			for _, h := range holders {
				ids = append(ids, h.ID)
			}
			if !reflect.DeepEqual(ids, tc.holders) {
				t.Errorf("holders = %v, want %v", ids, tc.holders)
			}
			if found.Attrs == nil {
				found.Attrs = map[string]interface{}{}
			}
			found.Attrs["written"] = true
			if again, _ := reg.Find(blocks, tc.id); again.Attrs["written"] != true {
				t.Error("a write through the found block did not land in the list")
			}
		})
	}
}

// fakeCopyingProc is a parent kind whose copy of a block, built from its own
// view with its children copied (Registry.CopyChildrenOf), records the
// containers it was copied out of and into.
type fakeCopyingProc struct {
	fakeParentProc
	registry *Registry
}

func (p *fakeCopyingProc) Transform(entries []ContentEntry, container, _ string, _ Action) map[string]interface{} {
	for _, e := range entries {
		if attrs := e.AsAttrsForNewBlock(p); attrs != nil {
			p.registry.CopyChildrenOf(e, p, attrs, container)
			from, _ := e.SourceContainer()
			attrs["copiedFrom"], attrs["copiedInto"] = from, container
			return attrs
		}
	}
	return nil
}

// A parent copied from its own view is a new block, and so is every block below
// it, at any depth: each child, grandchild included, is built by its own kind's
// copy, from the source into the target, under a new id on both sides; a child
// no kind copies keeps its attrs under a new id.
func TestRegistry_CopyChildrenOfCopiesEveryChild(t *testing.T) {
	reg := NewRegistry()
	reg.Register(&fakeCopyingProc{fakeParentProc: *newFakeParentProc("fk-copying"), registry: reg})
	const source, target = "0197b1f4-5555-7000-8000-00000000eeee", "0197b1f4-6666-7000-8000-00000000ffff"

	el := func(kind, id string, attrs map[string]interface{}) map[string]interface{} {
		attrs["id"] = id
		return element(kind, attrs)
	}
	grandchild := el("fk-copying", "g1", map[string]interface{}{"label": "grandchild"})
	child := el("fk-copying", "c1", map[string]interface{}{"label": "child", QuestionAttr: []interface{}{grandchild, el("fk-leaf", "g2", map[string]interface{}{"label": "uncopied grandchild"})}})
	view, err := json.Marshal(map[string]interface{}{"id": "parent-1", QuestionAttr: []interface{}{child, el("fk-leaf", "c2", map[string]interface{}{"label": "uncopied child"})}})
	if err != nil {
		t.Fatal(err)
	}
	entry := ContentEntry{MIMEType: "sieve/fk-copying", Content: string(view), Context: map[string]interface{}{"container": source}}
	parent := reg.Get("fk-copying")
	attrs := entry.AsAttrsForNewBlock(parent)
	reg.CopyChildrenOf(entry, parent, attrs, target)
	copied := domain.NewSieveBlock("fk-copying", ident.New(), attrs)

	type seen struct{ label, from, into string }
	var got []seen
	for b, holders := range reg.Walk([]domain.SieveBlock{copied}) {
		if len(holders) == 0 {
			continue
		}
		if slices.Contains([]string{"c1", "c2", "g1", "g2"}, b.ID) || !ident.Valid(b.ID) || b.Attrs["id"] != b.ID {
			t.Errorf("%s: ID %q, attrs id %v; want a new id on both sides", b.StringAttr("label"), b.ID, b.Attrs["id"])
		}
		got = append(got, seen{b.StringAttr("label"), b.StringAttr("copiedFrom"), b.StringAttr("copiedInto")})
	}
	want := []seen{{"child", source, target}, {"grandchild", source, target}, {"uncopied grandchild", "", ""}, {"uncopied child", "", ""}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("below the copy: %v, want %v", got, want)
	}
}
