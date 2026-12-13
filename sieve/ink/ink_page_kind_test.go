package ink

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/block/processors"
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

// A page held anywhere but its notebook that names its origin there is a copy, and has no job where it
// is held, whatever can transcribe; a page naming no origin, or one in its own notebook, is no copy, and
// its job is refused only while nothing can transcribe it.
func TestInkPageKind_ACopyHasNoJobWhereItIsHeld(t *testing.T) {
	const notebook, document = "0198c1a0-0001-7000-8000-0000000000a1", "0198c1a0-0001-7000-8000-0000000000b1"
	origin := domain.NewLeafAddress(notebook, page(1).String()).String()
	for _, tc := range []struct {
		name      string
		container string
		origin    string
		copied    bool
		want      error
	}{
		{"in its notebook", notebook, origin, false, ErrNoTranscriber},
		{"in a document, naming its origin", document, origin, true, ErrCopiedPage},
		{"in a document, naming no origin", document, "", false, ErrNoTranscriber},
		{"in a document, naming no address", document, "not an address", false, ErrNoTranscriber},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kind := NewInkPageKind()
			pg := domain.SieveBlock{ID: page(1).String(), Kind: KindInkPage, Attrs: map[string]interface{}{"status": block.BlockStatusPending}}
			if tc.origin != "" {
				pg.Attrs[AttrPageOrigin] = tc.origin
			}
			if got := kind.Copied(tc.container, pg); got != tc.copied {
				t.Errorf("Copied = %t, want %t", got, tc.copied)
			}
			if err := kind.AdmitJob(tc.container, pg); !errors.Is(err, tc.want) {
				t.Errorf("AdmitJob = %v, want %v", err, tc.want)
			}
		})
	}
}

// A page is pasted only from its own view, as the page it is: every attr it holds is kept, its id
// and its transcript's element ids minted afresh. Nothing else makes a page.
func TestInkPageKind_APageIsPastedAsItself(t *testing.T) {
	kind := NewInkPageKind()
	attrs := map[string]interface{}{
		"id": page(1).String(), "name": "Plans", "status": block.BlockStatusPending, "error": "",
		AttrPageOrigin:    "sieve://0198c1a0-0001-7000-8000-0000000000a1/" + page(1).String(),
		AttrPageStrokes:   "sieve://0198c1a0-0001-7000-8000-0000000000a1/strokes-" + page(1).String() + ".jsonl",
		AttrPageImage:     "sieve://0198c1a0-0001-7000-8000-0000000000a1/page-1.png",
		AttrPageDrawing:   "sieve://0198c1a0-0001-7000-8000-0000000000a1/page-1.svg",
		AttrTranscriptKey: "k", "bounds": domain.PageBoundsUnbounded, "template": "blank",
		"view":         map[string]interface{}{"mode": "ink"},
		AttrTranscript: []interface{}{map[string]interface{}{"kind": "prose", "attrs": map[string]interface{}{"id": "0198c1a0-0001-7000-8000-0000000000d2", "content": "Order the oak worktop"}}},
	}
	raw, err := json.Marshal(attrs)
	if err != nil {
		t.Fatal(err)
	}
	view := block.ContentEntry{MIMEType: "sieve/" + KindInkPage, Content: string(raw)}
	text := block.ContentEntry{MIMEType: "text/plain", Content: "Order the oak worktop"}
	if offer := kind.IsSupportedContent([]block.ContentEntry{text, view}); !offer.Has(block.ActionPaste) || offer.Has(block.ActionExtract) || offer.Has(block.ActionTransform) {
		t.Errorf("a page's view is offered %v", offer.Actions)
	}
	if offer := kind.IsSupportedContent([]block.ContentEntry{text}); len(offer.Actions) != 0 || kind.Transform([]block.ContentEntry{text}, "", "", block.ActionPaste) != nil {
		t.Errorf("text is offered %v", offer.Actions)
	}
	got := kind.Transform([]block.ContentEntry{text, view}, "", "", block.ActionPaste)
	if _, kept := got["id"]; kept {
		t.Errorf("the id was kept: %v", got["id"])
	}
	pasted := domain.NewSieveBlock(KindInkPage, page(2).String(), got)
	children := kind.Children(&pasted)
	if len(children) != 1 || children[0].ID == "0198c1a0-0001-7000-8000-0000000000d2" || children[0].Content() != "Order the oak worktop" {
		t.Errorf("the transcript is %v", got[AttrTranscript])
	}
	for key, want := range attrs {
		if key == "id" || key == AttrTranscript {
			continue
		}
		if !reflect.DeepEqual(got[key], want) {
			t.Errorf("%s = %v, want %v", key, got[key], want)
		}
	}
}

// A page says to a model, under its own address, its name, its image, the state of its transcript
// and its transcript, each element as its kind reads it with its tags kept. Its image's path, the
// asset's key, is given only when the page is read in the image's own container, as from its own
// notebook; read from another container, the image is its address alone. A page with nothing to say
// says nothing.
func TestInkPageKind_BuildContext(t *testing.T) {
	newTestNotebooks(t)
	block.RegisterProcessor(processors.NewDiagramProcessor(block.BlockServices{}))
	const (
		notebook = "0198c1a0-0001-7000-8000-0000000000a1"
		other    = "0198c1a0-0001-7000-8000-0000000000b2"
	)
	image := domain.NewLeafAddress(notebook, "page-1.png").String()
	transcript := func() domain.Elements {
		return domain.Elements{
			domain.NewSieveBlock(block.KindProse, "", map[string]interface{}{"content": "Order the ==oak== worktop"}),
			domain.NewSieveBlock("diagram", "", map[string]interface{}{"source": "A -> B", "diagramType": "plantuml"}),
		}
	}
	id := page(1).String()
	read := "\n\nOrder the ==oak== worktop\n\n```plantuml\nA -> B\n```\n\nSpecifically regarding: \"oak\""
	inNotebook := "image: {\n  path: page-1.png\n  uri: " + image + "\n}"
	elsewhere := "image: {\n  uri: " + image + "\n}"
	for _, tc := range []struct {
		name  string
		attrs map[string]interface{}
		in    string
		want  string
	}{
		{"read from its own notebook", map[string]interface{}{AttrPageImage: image, AttrTranscript: transcript(), AttrTranscriptKey: "k"}, notebook,
			inNotebook + read},
		{"read from another container", map[string]interface{}{AttrPageImage: image, AttrTranscript: transcript(), AttrTranscriptKey: "k"}, other,
			elsewhere + read},
		{"named", map[string]interface{}{"name": " Plans ", AttrPageImage: image, AttrTranscript: transcript(), AttrTranscriptKey: "k"}, notebook,
			"name: Plans\n" + inNotebook + read},
		{"written on since its transcript", map[string]interface{}{AttrPageImage: image, AttrTranscript: transcript(), AttrTranscriptKey: "k",
			"status": block.BlockStatusPending}, notebook,
			inNotebook + "\nIts transcript is out of date: the page as written is the image in its assets." + read},
		{"only an image", map[string]interface{}{AttrPageImage: image}, other,
			elsewhere + "\nNot transcribed yet: the page as written is the image in its assets."},
		{"only a transcript", map[string]interface{}{AttrTranscript: transcript()}, other,
			strings.TrimPrefix(read, "\n\n")},
		{"written on since its transcript, with no image", map[string]interface{}{AttrTranscript: transcript(), AttrTranscriptKey: "k",
			"status": block.BlockStatusPending}, other,
			"Its transcript is out of date." + read},
		{"nothing", map[string]interface{}{}, notebook, "Not transcribed yet."},
		{"a copy names its origin and its notebook", map[string]interface{}{AttrPageOrigin: domain.NewLeafAddress(notebook, id).String(),
			AttrPageImage: image, AttrTranscript: transcript(), AttrTranscriptKey: "k"}, other,
			"origin: " + domain.NewLeafAddress(notebook, id).String() + "\nnotebook: " + domain.NewContainerAddress(notebook).String() + "\n" + elsewhere + read},
		{"in its own notebook its origin is its own address, said once", map[string]interface{}{AttrPageOrigin: domain.NewLeafAddress(notebook, id).String(),
			AttrPageImage: image, AttrTranscript: transcript(), AttrTranscriptKey: "k"}, notebook,
			inNotebook + read},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attrs := map[string]interface{}{"id": id}
			for k, v := range tc.attrs {
				attrs[k] = v
			}
			pg := domain.SieveBlock{ID: id, Kind: KindInkPage, Attrs: attrs}
			var view block.ContainerView = block.DocView{ContainerAddressing: block.ContainerAddressing{UUID: tc.in}}
			if tc.in == notebook {
				view = block.NotebookView{ContainerAddressing: block.ContainerAddressing{UUID: notebook}, Pages: []domain.SieveBlock{pg}}
			}
			ctx := NewInkPageKind().BuildContext(pg, view, map[string]bool{})
			if tc.want == "" {
				if !ctx.IsEmpty() {
					t.Errorf("a page with nothing to say says %q", ctx.String())
				}
				return
			}
			if want := "ADDRESS: " + domain.NewLeafAddress(tc.in, id).String() + "\n" + tc.want; ctx.String() != want {
				t.Errorf("context =\n%s\nwant\n%s", ctx.String(), want)
			}
		})
	}
}

// A page stored in a document is an ink-page fence among the document's blocks, its name, image,
// transcript, transcript key, status and the view a reader left it at in it. The document's wire carries the page to the client as
// stored, the same attrs sent back as the client sends them change nothing, and the page is read back
// from the document's file as it was written.
func TestInkPageKind_APageInADocument(t *testing.T) {
	notebooks, st := newTestNotebooks(t)
	block.RegisterProcessor(processors.NewDiagramProcessor(block.BlockServices{}))
	const id = "0198c1a0-0001-7000-8000-0000000000d1"
	fence := "```ink-page\n" +
		"id: " + id + "\n" +
		"image: sieve://0198c1a0-0001-7000-8000-0000000000a1/page-1.png\n" +
		"name: Plans\n" +
		"status: PENDING\n" +
		"transcript:\n" +
		"    - attrs:\n" +
		"        content: Order the oak worktop\n" +
		"        id: 0198c1a0-0001-7000-8000-0000000000d2\n" +
		"      kind: prose\n" +
		"    - attrs:\n" +
		"        diagramType: plantuml\n" +
		"        id: 0198c1a0-0001-7000-8000-0000000000d3\n" +
		"        mode: render\n" +
		"        source: A -> B\n" +
		"        status: COMPLETE\n" +
		"        svgAsset: sieve://0198c1a0-0001-7000-8000-0000000000a1/transcript-d1-k-d3.svg\n" +
		"      kind: diagram\n" +
		"transcript_key: k\n" +
		"view:\n" +
		"    mode: ink\n" +
		"    window:\n" +
		"        fitting: false\n" +
		"        x0: 0.25\n" +
		"        y0: -1.5\n" +
		"        zoom: 2\n" +
		"```"
	// shape is the page among blocks, its attrs as JSON reads them, which is how the wire carries them.
	shape := func(t *testing.T, blocks []domain.SieveBlock) map[string]interface{} {
		t.Helper()
		for _, b := range blocks {
			if b.ID == id && b.Kind == KindInkPage {
				raw, err := json.Marshal(b.Attrs)
				if err != nil {
					t.Fatal(err)
				}
				var attrs map[string]interface{}
				if err := json.Unmarshal(raw, &attrs); err != nil {
					t.Fatal(err)
				}
				return attrs
			}
		}
		t.Fatalf("no page among %v", blocks)
		return nil
	}

	codec := block.NewDocumentCodec(block.GlobalRegistry())
	parsed, err := codec.Deserialize("Before the page\n\n" + fence + "\n\nAfter the page\n")
	if err != nil {
		t.Fatal(err)
	}
	want := shape(t, parsed)
	if len(parsed) != 3 || want["name"] != "Plans" || want[AttrTranscriptKey] != "k" || want["status"] != block.BlockStatusPending ||
		len(want[AttrTranscript].([]interface{})) != 2 || !strings.HasSuffix(want[AttrPageImage].(string), "/page-1.png") ||
		!reflect.DeepEqual(want["view"], map[string]interface{}{"mode": "ink", "window": map[string]interface{}{"fitting": false, "x0": 0.25, "y0": -1.5, "zoom": 2.0}}) {
		t.Fatalf("parsed %d blocks, the page %v", len(parsed), want)
	}
	written, err := codec.Serialize(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(written, fence) {
		t.Errorf("the page is written as\n%s\nwant it to hold\n%s", written, fence)
	}

	es, _ := editorOver(t, st, notebooks)
	uuid, err := es.NewDocument("Kitchen", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := es.UpdateMarkdown(uuid, written); err != nil {
		t.Fatal(err)
	}
	wire, ok := es.FrontendBlocks(uuid)
	if !ok {
		t.Fatal("the document is not open")
	}
	var sent []domain.SieveBlock
	for _, fb := range wire {
		sent = append(sent, fb.SieveBlock())
	}
	if got := shape(t, sent); !reflect.DeepEqual(got, want) {
		t.Errorf("the wire carries the page as %v, want %v", got, want)
	}
	if err := es.HandleBlockOp(uuid, block.BlockOp{Type: "update-block", BlockID: id, Kind: KindInkPage, Attrs: shape(t, sent)}); err != nil {
		t.Fatal(err)
	}
	if err := es.Flush(uuid); err != nil {
		t.Fatal(err)
	}
	es.Close(uuid)
	stored, err := es.Blocks(uuid)
	if err != nil {
		t.Fatal(err)
	}
	if got := shape(t, stored); !reflect.DeepEqual(got, want) {
		t.Errorf("the document's file holds the page as %v, want %v", got, want)
	}
}

// A smart image naming its image is offered a transform into a page made from it, whose image is the
// smart image's src as an absolute address and which is PENDING with no transcript, while an AI is
// configured; nothing else is offered a transform into a page, and nothing is with no AI.
func TestInkPageKind_AnImageIsTurnedIntoAPage(t *testing.T) {
	const doc = "0198c1a0-0001-7000-8000-0000000000b1"
	transcribing := func(tier domain.Tier) InkPageKind {
		return NewInkPageKind().TranscribedBy(NewPageTranscripts(nil, nil, &fakeTranscriber{tier: tier}, nil, nil, nil, nil))
	}
	view := func(kind string, attrs map[string]interface{}) block.ContentEntry {
		raw, err := json.Marshal(attrs)
		if err != nil {
			t.Fatal(err)
		}
		return block.ContentEntry{MIMEType: "sieve/" + kind, Content: string(raw)}
	}
	for _, tc := range []struct {
		name  string
		entry block.ContentEntry
		want  string
		noAI  bool
	}{
		{"an image of the document", view(block.KindSmartImage, map[string]interface{}{"src": "sieve://" + doc + "/whiteboard.jpg"}),
			"sieve://" + doc + "/whiteboard.jpg", false},
		{"an image of another document", view(block.KindSmartImage, map[string]interface{}{"src": "sieve://0198c1a0-0001-7000-8000-0000000000b2/a.png"}),
			"sieve://0198c1a0-0001-7000-8000-0000000000b2/a.png", false},
		{"a legacy relative src", view(block.KindSmartImage, map[string]interface{}{"src": "/whiteboard.jpg"}), "sieve://" + doc + "/whiteboard.jpg", false},
		{"a read-only image", block.ContentEntry{MIMEType: "sieve/" + block.KindSmartImage,
			Content: `{"src":"sieve://` + doc + `/whiteboard.jpg"}`, Context: map[string]interface{}{"readOnly": true}}, "", false},
		{"an image with no src", view(block.KindSmartImage, map[string]interface{}{"src": " "}), "", false},
		{"no AI configured", view(block.KindSmartImage, map[string]interface{}{"src": "sieve://" + doc + "/whiteboard.jpg"}), "", true},
		{"a diagram", view(block.KindDiagram, map[string]interface{}{"src": "sieve://" + doc + "/d.svg"}), "", false},
		{"text", block.ContentEntry{MIMEType: "text/plain", Content: "sieve://" + doc + "/whiteboard.jpg"}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := []block.ContentEntry{tc.entry}
			kind := transcribing(domain.TierSmart)
			if tc.noAI {
				kind = transcribing(domain.TierDumb)
			}
			offer := kind.IsSupportedContent(entries)
			got := kind.Transform(entries, doc, "", block.ActionTransform)
			if tc.noAI {
				if len(offer.Actions) != 0 {
					t.Errorf("offered %v with no AI", offer.Actions)
				}
				return
			}
			if tc.want == "" {
				if len(offer.Actions) != 0 || got != nil {
					t.Errorf("offered %v, transformed to %v", offer.Actions, got)
				}
				return
			}
			want := map[string]interface{}{AttrPageImage: tc.want, "status": block.BlockStatusPending}
			if !offer.Has(block.ActionTransform) || offer.Has(block.ActionPaste) || !reflect.DeepEqual(got, want) {
				t.Errorf("offered %v, transformed to %v, want %v", offer.Actions, got, want)
			}
		})
	}
}
