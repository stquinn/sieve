package processors

import (
	"encoding/json"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"testing"
)

// aiBlockPaster is the processor as the registry builds it — with its fence tag
// set. A zero-valued one declares no region, so it claims no fence, which the
// last case here pins.
func aiBlockPaster(registry *block.Registry) *AIBlockProcessor {
	return NewAIBlockProcessor(block.BlockServices{}, registry)
}

func fencedAIBlock(body string) []block.ContentEntry {
	return []block.ContentEntry{{MIMEType: "text/plain", Content: "```ai-block\n" + body + "\n```"}}
}

// copiedAIBlock is the clipboard as an in-app copy of a whole ai-block leaves it:
// the sieve/ai-block view of the block's attrs, plus the text/plain a foreign
// application would read instead.
func copiedAIBlock(attrs map[string]interface{}, plain string) []block.ContentEntry {
	view, err := json.Marshal(attrs)
	if err != nil {
		panic(err)
	}
	return []block.ContentEntry{
		{MIMEType: "text/plain", Content: plain},
		{MIMEType: "sieve/ai-block", Content: string(view)},
	}
}

// Pasting an ai-block's own fenced form re-creates the block. It is the form a
// copy out of markdown mode (or out of the file on disk) produces, and it used to
// be reconstructed client-side — which made a structural mutation the one thing
// the editor did without asking Go.
func TestAIBlockPaste_fencedFormIsClaimedAndParsed(t *testing.T) {
	p := aiBlockPaster(newTestRegistry())
	entries := fencedAIBlock("id: 0190a1b2-c3d4-7e5f-8a9b-000000000007\nstatus: COMPLETE\ntype: ASK\nquestion: why?\nresponse: because\nref: blk-9")

	if !p.IsSupportedContent(entries).Has(block.ActionPaste) {
		t.Fatal("an ai-block fence should be claimed for paste")
	}

	overrides := p.Transform(entries, "doc-1", "ab-new", block.ActionPaste)
	if overrides == nil {
		t.Fatal("expected the fence to yield attrs")
	}
	for key, want := range map[string]interface{}{
		"status": "COMPLETE", "type": "ASK", "question": "why?", "response": "because", "ref": "blk-9",
	} {
		if overrides[key] != want {
			t.Errorf("attr %q = %v, want %v", key, overrides[key], want)
		}
	}
	// The pasted id is DROPPED — the framework mints one, so a paste can never put
	// a second block with the same identity into the document.
	if _, present := overrides["id"]; present {
		t.Error("the pasted id must not survive into a new block's overrides")
	}

	// InitAttrs is where those overrides land, and a completed answer must stay
	// completed: re-running the job on paste would replace the answer being pasted.
	attrs := p.InitAttrs("ab-new", overrides)
	if attrs["id"] != "ab-new" {
		t.Errorf("expected the minted id, got %v", attrs["id"])
	}
	if attrs["status"] != "COMPLETE" || attrs["response"] != "because" {
		t.Errorf("expected the pasted answer to survive, got status=%v response=%v", attrs["status"], attrs["response"])
	}
}

// An alias is a name inside ONE document, given by a deliberate act. A copy
// inherits neither, so the aliases key must not ride the paste into a new block.
func TestAIBlockPaste_fencedFormDropsAliases(t *testing.T) {
	overrides := aiBlockPaster(newTestRegistry()).Transform(
		fencedAIBlock("id: 0190a1b2-c3d4-7e5f-8a9b-000000000007\nstatus: COMPLETE\naliases:\n  - the-answer"), "doc-1", "ab-new", block.ActionPaste)
	if overrides == nil {
		t.Fatal("expected attrs")
	}
	if _, present := overrides["aliases"]; present {
		t.Error("a pasted copy must not inherit the original's aliases")
	}
}

func TestAIBlockPaste_declinesWhatIsNotItsOwnFence(t *testing.T) {
	p := aiBlockPaster(newTestRegistry())
	for name, entries := range map[string][]block.ContentEntry{
		"another kind's fence":  {{MIMEType: "text/plain", Content: "```diagram\nsource: x\n```"}},
		"a fence inside prose":  {{MIMEType: "text/plain", Content: "see:\n```ai-block\nid: x\n```"}},
		"an unterminated fence": {{MIMEType: "text/plain", Content: "```ai-block\nid: x\n"}},
		"plain text":            {{MIMEType: "text/plain", Content: "just words"}},
	} {
		if p.IsSupportedContent(entries).Has(block.ActionPaste) {
			t.Errorf("%s: should not be claimed", name)
		}
		if p.Transform(entries, "doc-1", "ab-new", block.ActionPaste) != nil {
			t.Errorf("%s: should yield no attrs", name)
		}
	}
}

// A malformed body is a decline, not a panic: the recogniser only proves the
// delimiters, and the YAML between them is still whatever was on the clipboard.
func TestAIBlockPaste_malformedYamlDeclines(t *testing.T) {
	entries := fencedAIBlock("\tnot: [valid, yaml")
	if aiBlockPaster(newTestRegistry()).Transform(entries, "doc-1", "ab-new", block.ActionPaste) != nil {
		t.Error("expected a malformed fence body to yield no attrs")
	}
}

// ── The clipboard view ───────────────────────────────────────────────────────
// The OTHER form IsSupportedContent claims: the sieve/ai-block view an in-app
// copy of a whole block puts on the clipboard. It reaches FirstPasteMatch's
// pass 1, so a copied ai-block comes back as an ai-block rather than as whatever
// its answer text happens to read as.

func TestAIBlockPaste_clipboardViewIsClaimedAndRebuilt(t *testing.T) {
	p := aiBlockPaster(newTestRegistry())
	// An answer holding code: the text/plain half reads as code, so a paste that
	// fell through to detection would claim it for the code kind.
	entries := copiedAIBlock(map[string]interface{}{
		"id": "0190a1b2-c3d4-7e5f-8a9b-000000000007", "kind": "ai-block", "status": "COMPLETE", "type": "ASK",
		"question": "why?", "answer": "```go\nfmt.Println(1)\n```", "ref": "blk-9",
	}, "```go\nfmt.Println(1)\n```")

	if !p.IsSupportedContent(entries).Has(block.ActionPaste) {
		t.Fatal("the sieve/ai-block clipboard view should be claimed for paste")
	}

	overrides := p.Transform(entries, "doc-1", "ab-new", block.ActionPaste)
	if overrides == nil {
		t.Fatal("expected the clipboard view to yield attrs")
	}
	for key, want := range map[string]interface{}{
		"status": "COMPLETE", "type": "ASK", "question": "why?",
		"answer": "```go\nfmt.Println(1)\n```", "ref": "blk-9",
	} {
		if overrides[key] != want {
			t.Errorf("attr %q = %v, want %v", key, overrides[key], want)
		}
	}
	// The pasted block is a NEW block: the framework mints its id.
	if _, present := overrides["id"]; present {
		t.Error("a pasted copy must not inherit the original's id")
	}
}

func TestAIBlockPaste_declinesAnotherKindsClipboardView(t *testing.T) {
	p := aiBlockPaster(newTestRegistry())
	entries := []block.ContentEntry{{MIMEType: "sieve/code", Content: `{"kind":"code","source":"x"}`}}
	if p.IsSupportedContent(entries).Has(block.ActionPaste) {
		t.Error("another kind's clipboard view should not be claimed")
	}
	if p.Transform(entries, "doc-1", "ab-new", block.ActionPaste) != nil {
		t.Error("another kind's clipboard view should yield no attrs")
	}
}

// C12: a pasted ai-block is a new block, and so is every element inside it.
// Both forms a copy arrives in hand Transform elements carrying the source's
// ids; each comes out under a fresh one, on both sides of the id invariant, and
// built as its own kind builds a copy of itself: a PlantUML diagram drawn for
// the source names no drawing of the source's and waits to be drawn again.
func TestAIBlockPaste_elementsGetFreshIDs(t *testing.T) {
	reg := newTestRegistry(NewDiagramProcessor(block.BlockServices{}))
	const source = "0197b1f4-7777-7000-8000-000000000123"
	drawn := "sieve://" + source + "/drawn.svg"
	question := []interface{}{map[string]interface{}{"kind": "prose", "attrs": map[string]interface{}{"id": "q-1", "content": "why?"}}}
	answer := []interface{}{
		map[string]interface{}{"kind": "prose", "attrs": map[string]interface{}{"id": "a-1", "content": "because"}},
		map[string]interface{}{"kind": "code", "attrs": map[string]interface{}{"id": "a-2", "source": "x := 1", "language": "go"}},
		map[string]interface{}{"kind": "diagram", "attrs": map[string]interface{}{"id": "a-3", "source": "A -> B", "diagramType": "plantuml",
			"mode": "render", "status": "COMPLETE", "svgAsset": drawn, "renderedHash": "x"}},
	}
	for name, entries := range map[string][]block.ContentEntry{
		"clipboard view": copiedAIBlock(map[string]interface{}{
			"id": "0190a1b2-c3d4-7e5f-8a9b-000000000007", "kind": "ai-block", "status": "COMPLETE", "question": question, "answer": answer,
		}, "because"),
		"fenced form": fencedAIBlock("id: 0190a1b2-c3d4-7e5f-8a9b-000000000007\nstatus: COMPLETE\nquestion:\n  - kind: prose\n    attrs:\n      id: q-1\n      content: why?\n" +
			"answer:\n  - kind: prose\n    attrs:\n      id: a-1\n      content: because\n  - kind: code\n    attrs:\n      id: a-2\n      source: x := 1\n      language: go\n" +
			"  - kind: diagram\n    attrs:\n      id: a-3\n      source: A -> B\n      diagramType: plantuml\n      mode: render\n      status: COMPLETE\n" +
			"      svgAsset: " + drawn + "\n      renderedHash: x"),
	} {
		t.Run(name, func(t *testing.T) {
			p := aiBlockPaster(reg)
			blk := domain.NewSieveBlock("ai-block", "ab-new", p.InitAttrs("ab-new", p.Transform(entries, "doc-1", "ab-new", block.ActionPaste)))
			var kinds string
			for _, el := range p.Children(&blk) {
				kinds += el.Kind + " "
				if el.ID == "q-1" || el.ID == "a-1" || el.ID == "a-2" || el.ID == "a-3" || el.ID == "" || el.Attrs["id"] != el.ID {
					t.Errorf("%s element kept or broke its id: ID=%q attrs[id]=%v", el.Kind, el.ID, el.Attrs["id"])
				}
				if el.Kind == block.KindDiagram && (el.StringAttr("svgAsset") != "" || el.StringAttr("renderedHash") != "" || el.Status() != domain.BlockStatusPending) {
					t.Errorf("the diagram copy is %v, want no drawing and PENDING", el.Attrs)
				}
			}
			if kinds != "prose prose code diagram " {
				t.Errorf("elements = %q, want the question's prose then the answer's prose, code and diagram", kinds)
			}
		})
	}
}
