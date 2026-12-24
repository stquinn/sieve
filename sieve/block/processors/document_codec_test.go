package processors

import (
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"strings"
	"testing"
)

// codeRegistry is prose and code: the codec's dispatch over a controlled
// processor set.
func codeRegistry() *block.Registry {
	return newTestRegistry(NewCodeBlockProcessor(block.BlockServices{}))
}

func TestDocumentCodec_DeserializeStructuredAndProse(t *testing.T) {
	c := block.NewDocumentCodec(codeRegistry())
	md := "intro prose\n\n```code\nid: 0190a1b2-c3d4-7e5f-8a9b-00000000000d\nsource: x\n```\n\ntrailing prose"
	blocks, err := c.Deserialize(md)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 3 {
		t.Fatalf("want prose, code, prose = 3 blocks, got %d: %#v", len(blocks), blocks)
	}
	if blocks[0].Kind != block.KindProse || blocks[1].Kind != "code" || blocks[2].Kind != block.KindProse {
		t.Errorf("kinds = %q/%q/%q", blocks[0].Kind, blocks[1].Kind, blocks[2].Kind)
	}
	if blocks[1].ID != "0190a1b2-c3d4-7e5f-8a9b-00000000000d" {
		t.Errorf("code id = %q, want 0190a1b2-c3d4-7e5f-8a9b-00000000000d", blocks[1].ID)
	}
}

// TestDocumentCodec_LegacyBlockAnchorUpgradesToProse verifies the retired
// [!block] id="X" … [!block-end] anchor format silently upgrades on read: the
// region becomes a prose block CARRYING the anchor's id (so AI ref chains that
// pointed at "X" still resolve), wrapper delimiters stripped. Anchors were
// prose's id-carrier before native prose ids (D-r.7); prose now carries the id
// directly, so the anchor is redundant and reads as plain id-bearing prose.
func TestDocumentCodec_LegacyBlockAnchorUpgradesToProse(t *testing.T) {
	c := block.NewDocumentCodec(codeRegistry())
	md := "[!block] id=\"blk-1\"\n\nHello world.\n\n[!block-end]"
	blocks, err := c.Deserialize(md)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 1 {
		t.Fatalf("want 1 prose block, got %d: %#v", len(blocks), blocks)
	}
	if blocks[0].Kind != block.KindProse {
		t.Errorf("kind = %q, want prose", blocks[0].Kind)
	}
	if blocks[0].ID != "blk-1" {
		t.Errorf("id = %q, want blk-1 (anchor id preserved)", blocks[0].ID)
	}
	if blocks[0].Content() != "Hello world." {
		t.Errorf("content = %q, want %q (delimiters stripped)", blocks[0].Content(), "Hello world.")
	}
}

// TestDocumentCodec_LegacyAnchorWrappingStructuredBlockStrips: when a retired
// anchor wrapped a STRUCTURED block, the fence splits the open/close into
// separate prose regions that cannot pair. The inner block survives as itself;
// the orphaned delimiter lines are stripped, never leaking as literal prose.
func TestDocumentCodec_LegacyAnchorWrappingStructuredBlockStrips(t *testing.T) {
	c := block.NewDocumentCodec(codeRegistry())
	md := "[!block] id=\"blk-1\"\n\n```code\nid: 0190a1b2-c3d4-7e5f-8a9b-00000000000d\nsource: x\n```\n\n[!block-end]"
	blocks, err := c.Deserialize(md)
	if err != nil {
		t.Fatal(err)
	}
	var codeCount int
	for _, b := range blocks {
		if b.Kind == block.KindProse && strings.Contains(b.Content(), "[!block") {
			t.Errorf("anchor delimiter leaked into prose: %q", b.Content())
		}
		if b.Kind == "code" {
			codeCount++
			if b.ID != "0190a1b2-c3d4-7e5f-8a9b-00000000000d" {
				t.Errorf("code id = %q, want 0190a1b2-c3d4-7e5f-8a9b-00000000000d", b.ID)
			}
		}
	}
	if codeCount != 1 {
		t.Fatalf("want exactly 1 code block, got %d: %#v", codeCount, blocks)
	}
}

func TestDocumentCodec_UnclaimedFenceCoalescesIntoProse(t *testing.T) {
	c := block.NewDocumentCodec(codeRegistry())
	// ```python is unclaimed → it must stay as ONE prose block with its neighbours.
	md := "before\n```python\nprint(1)\n```\nafter"
	blocks, err := c.Deserialize(md)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 1 || blocks[0].Kind != block.KindProse {
		t.Fatalf("want a single prose block, got %#v", blocks)
	}
	if blocks[0].Content() != md {
		t.Errorf("prose content = %q, want verbatim %q", blocks[0].Content(), md)
	}
}

// TestDocumentCodec_ComplexHTMLTableStaysOneProseBlock pins the Go half of the
// content-chosen table file form (#162): a table whose cells hold block content is
// written as an HTML skeleton with MARKDOWN cell content, which means a prose
// region now routinely carries HTML tags, blank lines and a fence interleaved. All
// of that is one prose block, byte for byte — the editor's markdown parse is what
// splits a region into nodes, and Go must not anticipate it.
func TestDocumentCodec_ComplexHTMLTableStaysOneProseBlock(t *testing.T) {
	c := block.NewDocumentCodec(codeRegistry())
	body := "<table>\n<tr><th>\n\nRequest\n\n</th></tr>\n<tr><td>\n\n```json\n{\"id\": 1}\n```\n\n</td></tr>\n</table>"
	md := "<!--s:pr-1-->\n" + body + "\n<!--/s:pr-1-->"
	blocks, err := c.Deserialize(md)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 1 || blocks[0].Kind != block.KindProse {
		t.Fatalf("want a single prose block, got %#v", blocks)
	}
	if blocks[0].ID != "pr-1" {
		t.Errorf("prose id = %q, want pr-1", blocks[0].ID)
	}
	if blocks[0].Content() != body {
		t.Errorf("prose content = %q, want verbatim %q", blocks[0].Content(), body)
	}
}

func TestFencedDeserializer_AcceptsOnlyMatchingKind(t *testing.T) {
	d := block.FencedDeserializer{Kind: "code"}
	if !d.Accepts(block.Region{Kind: "code", Body: "id: 0190a1b2-c3d4-7e5f-8a9b-00000000000d\n"}) {
		t.Error("must accept a region whose Kind matches")
	}
	if d.Accepts(block.Region{Kind: "diagram", Body: "id: 0190a1b2-c3d4-7e5f-8a9b-00000000000e\n"}) {
		t.Error("must reject a region of a different kind")
	}
	if d.Accepts(block.Region{Kind: "", Body: "plain text"}) {
		t.Error("must reject a text region (empty Kind)")
	}
}

func TestFencedDeserializer_DeserializeBuildsOneBlock(t *testing.T) {
	// In the shape-driven scanner, Body == Raw (verbatim span including delimiters).
	// The FencedDeserializer.fencedBody strips the opening/closing fence lines to
	// recover the YAML interior.
	raw := "```code\nid: 0190a1b2-c3d4-7e5f-8a9b-00000000000d\nsource: hi\n```\n"
	d := block.FencedDeserializer{Kind: "code"}
	blocks, err := d.Deserialize(block.Region{Kind: "code", Body: raw, Raw: raw})
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 1 {
		t.Fatalf("want 1 block, got %d", len(blocks))
	}
	if blocks[0].ID != "0190a1b2-c3d4-7e5f-8a9b-00000000000d" || blocks[0].Kind != "code" {
		t.Errorf("got id=%q kind=%q, want 0190a1b2-c3d4-7e5f-8a9b-00000000000d/code", blocks[0].ID, blocks[0].Kind)
	}
	if blocks[0].Source() != "hi" {
		t.Errorf("source = %q, want hi", blocks[0].Source())
	}
}

func TestDocumentCodec_AllProse(t *testing.T) {
	c := block.NewDocumentCodec(codeRegistry())
	md := "just a paragraph\n\nand another"
	blocks, err := c.Deserialize(md)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) < 1 {
		t.Fatalf("want at least 1 prose block, got 0")
	}
	for i, b := range blocks {
		if b.Kind != block.KindProse {
			t.Errorf("block[%d] kind = %q, want %q", i, b.Kind, block.KindProse)
		}
	}
}

func TestDocumentCodec_OnlyStructuredNoSpuriousProse(t *testing.T) {
	c := block.NewDocumentCodec(codeRegistry())
	md := "```code\nid: 0190a1b2-c3d4-7e5f-8a9b-00000000000d\nsource: x\n```"
	blocks, err := c.Deserialize(md)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 1 {
		t.Fatalf("want exactly 1 block, got %d: %#v", len(blocks), blocks)
	}
	if blocks[0].Kind != "code" {
		t.Errorf("block[0] kind = %q, want \"code\"", blocks[0].Kind)
	}
	if blocks[0].ID != "0190a1b2-c3d4-7e5f-8a9b-00000000000d" {
		t.Errorf("block[0] id = %q, want \"0190a1b2-c3d4-7e5f-8a9b-00000000000d\"", blocks[0].ID)
	}
}

func TestDocumentCodec_BackToBackStructured(t *testing.T) {
	c := block.NewDocumentCodec(codeRegistry())
	md := "```code\nid: 0190a1b2-c3d4-7e5f-8a9b-00000000000d\nsource: a\n```\n\n```code\nid: 0190a1b2-c3d4-7e5f-8a9b-00000000000f\nsource: b\n```"
	blocks, err := c.Deserialize(md)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 2 {
		t.Fatalf("want exactly 2 blocks, got %d: %#v", len(blocks), blocks)
	}
	if blocks[0].Kind != "code" || blocks[0].ID != "0190a1b2-c3d4-7e5f-8a9b-00000000000d" {
		t.Errorf("block[0] kind=%q id=%q, want code/0190a1b2-c3d4-7e5f-8a9b-00000000000d", blocks[0].Kind, blocks[0].ID)
	}
	if blocks[1].Kind != "code" || blocks[1].ID != "0190a1b2-c3d4-7e5f-8a9b-00000000000f" {
		t.Errorf("block[1] kind=%q id=%q, want code/0190a1b2-c3d4-7e5f-8a9b-00000000000f", blocks[1].Kind, blocks[1].ID)
	}
}

func TestDocumentCodec_RoundTrip(t *testing.T) {
	c := block.NewDocumentCodec(codeRegistry())
	original := []domain.SieveBlock{
		(ProseProcessor{}).newProseBlock("pr-1", "An intro paragraph."),
		domain.NewSieveBlock("code", "0190a1b2-c3d4-7e5f-8a9b-00000000000d", map[string]interface{}{"id": "0190a1b2-c3d4-7e5f-8a9b-00000000000d", "source": "x := 1"}),
		(ProseProcessor{}).newProseBlock("pr-2", "A closing paragraph: go -> stop, 1 < 2 & done."),
	}
	md, err := c.Serialize(original)
	if err != nil {
		t.Fatal(err)
	}
	// A17: prose markdown is stored as the editor wrote it, `->` included.
	if !strings.Contains(md, "go -> stop, 1 < 2 & done.") {
		t.Errorf("prose content not stored verbatim:\n%s", md)
	}
	got, err := c.Deserialize(md)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(original) {
		t.Fatalf("round-trip changed block count: %d → %d\n%s", len(original), len(got), md)
	}
	for i := range original {
		if got[i].ID != original[i].ID || got[i].Kind != original[i].Kind {
			t.Errorf("block %d: %q/%q → %q/%q", i, original[i].ID, original[i].Kind, got[i].ID, got[i].Kind)
		}
	}
	// Serialize(Deserialize(md)) is idempotent.
	md2, err := c.Serialize(got)
	if err != nil {
		t.Fatal(err)
	}
	if md2 != md {
		t.Errorf("re-serialize not idempotent:\n--- first ---\n%s\n--- second ---\n%s", md, md2)
	}
}

// TestDocumentCodec_ProcessorlessFenceCoalescesToProse verifies that a fenced
// block whose kind has NO registered processor is NOT treated as structured —
// the registry is the sole authority on supported kinds — so it coalesces into
// the prose mop-up with its fence text preserved verbatim. Any future kind that
// registers a processor is claimed and becomes structured automatically.
func TestDocumentCodec_ProcessorlessFenceCoalescesToProse(t *testing.T) {
	// newFakeRegistry registers only code + prose; "mystery" has no processor.
	c := block.NewDocumentCodec(codeRegistry())
	md := "```mystery\nfoo: bar\nbaz: 1\n```"
	blocks, err := c.Deserialize(md)
	if err != nil {
		t.Fatal(err)
	}
	for i, b := range blocks {
		if b.Kind != block.KindProse {
			t.Errorf("block[%d] kind = %q, want prose (mystery has no processor)", i, b.Kind)
		}
	}
	var combined string
	for _, b := range blocks {
		combined += b.Content()
	}
	if !strings.Contains(combined, "foo: bar") {
		t.Errorf("processor-less fence text not preserved verbatim in prose: %q", combined)
	}
}

// TestDocumentCodec_PlainLanguageFenceStaysProse verifies that a normal code
// fence (e.g. ```python) whose body is NOT YAML with an "id" field still
// coalesces into prose together with its neighbouring text. The existing
// TestDocumentCodec_UnclaimedFenceCoalescesIntoProse covers a minimal case;
// this test exercises the three-segment (before + fence + after) variant.
func TestDocumentCodec_PlainLanguageFenceStaysProse(t *testing.T) {
	c := block.NewDocumentCodec(codeRegistry())
	md := "text\n\n```python\nprint(1)\n```\n\nmore"
	blocks, err := c.Deserialize(md)
	if err != nil {
		t.Fatal(err)
	}
	// All blocks must be prose.
	for i, b := range blocks {
		if b.Kind != block.KindProse {
			t.Errorf("block[%d] kind = %q, want prose (python fence has no YAML id)", i, b.Kind)
		}
	}
	// The python fence text must survive verbatim in at least one prose block.
	var combined string
	for _, b := range blocks {
		combined += b.Content()
	}
	if !strings.Contains(combined, "print(1)") {
		t.Errorf("python fence body not found in prose content: %q", combined)
	}
}

// TestDocumentCodec_SlideMarkerProseSpan pins that a slide marker is prose: a
// `<!-- SLIDE MARKER -->` span survives the trip byte for byte, keeps its own
// block, and is never read as a `<!--s:` handle — written by the editor as its
// own span, or hand-typed between paragraphs. Wherever it lands, it stays on a
// line of its own with a blank line either side, which is what makes the editor
// parse it as a block (top-level, or a child of a multi-node prose block), and the
// written form is stable from the first save.
func TestDocumentCodec_SlideMarkerProseSpan(t *testing.T) {
	c := block.NewDocumentCodec(codeRegistry())
	const marker = "<!-- SLIDE MARKER -->"
	original := []domain.SieveBlock{
		(ProseProcessor{}).newProseBlock("pr-1", "# Title"),
		(ProseProcessor{}).newProseBlock("pr-2", marker),
		(ProseProcessor{}).newProseBlock("pr-3", "First slide."),
	}
	md, err := c.Serialize(original)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		in    string
		exact bool // its own span, and written back byte for byte
	}{
		{"editor-written span", md, true},
		{"hand-typed", "# Title\n\n" + marker + "\n\nFirst slide.", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := c.Deserialize(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			var combined string
			for _, b := range got {
				if b.Kind != block.KindProse {
					t.Errorf("block %q kind = %q, want prose", b.ID, b.Kind)
				}
				combined += b.Content()
			}
			if !strings.Contains(combined, marker) {
				t.Errorf("slide marker lost:\n%s", combined)
			}
			out, err := c.Serialize(got)
			if err != nil {
				t.Fatal(err)
			}
			if tc.exact {
				if len(got) != len(original) || got[1].ID != "pr-2" || got[1].Content() != marker {
					t.Fatalf("marker span not kept as its own block: %+v", got)
				}
				if out != tc.in {
					t.Errorf("not byte for byte:\n--- in ---\n%s\n--- out ---\n%s", tc.in, out)
				}
			}
			if !strings.Contains(out, marker) {
				t.Errorf("serialised output lost the marker:\n%s", out)
			}
			ownLine := false
			for _, b := range got {
				lines := strings.Split(b.Content(), "\n")
				for i, line := range lines {
					if line != marker {
						continue
					}
					ownLine = true
					if (i > 0 && lines[i-1] != "") || (i < len(lines)-1 && lines[i+1] != "") {
						t.Errorf("block %q: marker not a paragraph of its own:\n%s", b.ID, b.Content())
					}
				}
			}
			if !ownLine {
				t.Errorf("marker not on a line of its own:\n%s", combined)
			}
			again, err := c.Deserialize(out)
			if err != nil {
				t.Fatal(err)
			}
			if out2, err := c.Serialize(again); err != nil || out2 != out {
				t.Errorf("second save differs (err %v):\n--- first ---\n%s\n--- second ---\n%s", err, out, out2)
			}
		})
	}
}

// A fence that opens with a block kind's name and is not one of its blocks is
// text: it is joined to the text around it, byte for byte, and the blocks on
// either side of it are read as usual.
func TestDocumentCodec_FenceThatIsNotItsKindsBlockIsText(t *testing.T) {
	svc := block.BlockServices{}
	reg := newTestRegistry(NewCodeBlockProcessor(svc), NewDiagramProcessor(svc), NewLogProcessor(svc),
		NewSmartCardProcessor(svc), NewSmartImageProcessor(svc), NewWebClipBlockProcessor(svc), NewReferenceProcessor(svc, nil))
	reg.Register(NewAIBlockProcessor(svc, reg))
	c := block.NewDocumentCodec(reg)

	bodies := map[string]string{
		"not YAML":                      "2026-01-01 INFO hello\n[main] started: ok",
		"damaged YAML":                  "id: 0190a1b2-c3d4-7e5f-8a9b-000000000010\nsource: \"unclosed",
		"a list":                        "- one\n- two",
		"only comments":                 "# starting\n# stopping",
		"a map of nothing the kind has": "ERROR: disk full",
		"the kind's fields, no id":      "source: x\ntitle: y",
		"an id that is not a uuid":      "id: web\nsource: x",
	}
	const code = "```code\nid: 0190a1b2-c3d4-7e5f-8a9b-00000000000d\nsource: x\n```"
	for _, p := range reg.Ordered() {
		if p.Mode() == block.BlockModeProse {
			continue
		}
		for name, body := range bodies {
			t.Run(p.Kind()+"/"+name, func(t *testing.T) {
				text := "Before.\n\n```" + p.Kind() + "\n" + body + "\n```\n\nAfter."
				blocks, err := c.Deserialize(code + "\n\n" + text + "\n\n" + code)
				if err != nil {
					t.Fatal(err)
				}
				if len(blocks) != 3 || blocks[0].Kind != "code" || blocks[1].Kind != block.KindProse || blocks[2].Kind != "code" {
					t.Fatalf("want code, prose, code, got %#v", blocks)
				}
				if got := blocks[1].Content(); got != text {
					t.Errorf("text = %q, want %q", got, text)
				}
			})
		}
		for _, head := range []string{p.Kind() + "s", p.Kind() + " go"} {
			t.Run(p.Kind()+"/opened as "+head, func(t *testing.T) {
				text := "```" + head + "\nid: 0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b\nsource: x\n```"
				blocks, err := c.Deserialize(text)
				if err != nil {
					t.Fatal(err)
				}
				if len(blocks) != 1 || blocks[0].Kind != block.KindProse || blocks[0].Content() != text {
					t.Errorf("want one prose block of %q, got %#v", text, blocks)
				}
			})
		}
		t.Run(p.Kind()+"/never closed", func(t *testing.T) {
			text := "Before.\n\n```" + p.Kind() + "\nid: 0190a1b2-c3d4-7e5f-8a9b-000000000010\nlast: line"
			blocks, err := c.Deserialize(text)
			if err != nil {
				t.Fatal(err)
			}
			if len(blocks) != 1 || blocks[0].Kind != block.KindProse || blocks[0].Content() != text {
				t.Errorf("want one prose block of %q, got %#v", text, blocks)
			}
		})
	}
}

// Text that was read as prose stays the same text through a save and a reopen.
func TestDocumentCodec_FenceReadAsTextRoundTrips(t *testing.T) {
	c := block.NewDocumentCodec(newTestRegistry(NewLogProcessor(block.BlockServices{})))
	text := "Before.\n\n```log\n2026-01-01 INFO hello\n```\n\nAfter."
	stored := text
	for range 3 {
		blocks, err := c.Deserialize(stored)
		if err != nil {
			t.Fatal(err)
		}
		if len(blocks) != 1 || blocks[0].Content() != text {
			t.Fatalf("want one prose block of %q, got %#v", text, blocks)
		}
		if stored, err = c.Serialize(blocks); err != nil {
			t.Fatal(err)
		}
	}
}
