package processors

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
)

// citedNote is the one note the vocabulary's resolver answers for: the address a
// reference card's example cites.
const citedNote = "sieve://0198c1a0-0001-7000-8000-000000000001"

// citedNodes resolves citedNote to a note and an asset of a container its
// assets hold to an asset, and nothing else.
type citedNodes struct{ assets *services.AssetService }

func (n citedNodes) Resolve(addr domain.Address) (domain.NodeDescriptor, error) {
	if addr.String() == citedNote {
		return domain.NodeDescriptor{URI: citedNote, Kind: "note", Title: "Auth design", Summary: "How tokens rotate."}, nil
	}
	if addr.Leaf != "" {
		if _, err := n.assets.ServeAssetData(addr.Container, addr.Leaf); err == nil {
			return domain.NodeDescriptor{URI: addr.String(), ID: addr.Leaf, Kind: domain.NodeKindAsset}, nil
		}
	}
	return domain.NodeDescriptor{}, domain.ErrNodeNotFound
}

// everyKind is a registry of every kind the composition root registers, so the
// vocabulary is read over the registry the app runs with, addresses resolving
// through citedNodes and assets kept in a real store; and a document of that
// store an answer can be held in. pending, when not nil, is registered after
// them in place of their code kind.
func everyKind(t *testing.T, pending block.BlockProcessor) (string, *services.AssetService, *block.Registry) {
	t.Helper()
	reg := newTestRegistry()
	ds, fs := newTestDocumentService(t, reg)
	doc, err := ds.New(domain.KindBuffer)
	if err != nil {
		t.Fatalf("new document: %v", err)
	}
	assets := services.NewAssetService(fs, "")
	svc := block.BlockServices{Nodes: citedNodes{assets: assets}, State: darkState(), Documents: ds, Assets: assets, Holders: fakeHolders{}}
	reg.Register(NewDiagramProcessor(svc))
	reg.Register(NewSmartImageProcessor(svc))
	reg.Register(NewSmartCardProcessor(svc))
	reg.Register(NewReferenceProcessor(svc, reg))
	reg.Register(NewWebClipBlockProcessor(svc))
	reg.Register(NewLogProcessor(svc))
	reg.Register(NewCodeBlockProcessor(svc))
	reg.Register(notebook.NewInkPageKind(reg))
	reg.Register(NewAIBlockProcessor(svc, reg))
	if pending != nil {
		reg.Register(pending)
	}
	return doc.UUID(), assets, reg
}

// Prose, diagram, image, link card, reference, web clip, log and code are
// offered and nothing else. Every card's own example builds an element that is
// settled or that its kind declares a job for, which the engine runs once it
// lands; an example built from content is content its kind takes as a paste,
// and is not acquired here.
func TestAnswerVocabulary_EveryCardBuildsASettledElement(t *testing.T) {
	doc, _, reg := everyKind(t, nil)

	var offered []string
	for _, card := range reg.AnswerCards() {
		offered = append(offered, card.ContentType)
		if card.Use == "" || len(card.Attrs) == 0 || len(card.Example) == 0 {
			t.Errorf("%s: a card must say when to use it, its attrs and an example: %+v", card.ContentType, card)
		}
		p := reg.Get(strings.TrimPrefix(card.ContentType, "sieve/"))
		if source, err := p.(block.AnswerKind).AnswerSource(card.Example); err != nil || source.Entries != nil {
			if err != nil || !p.IsSupportedContent(source.Entries).Has(block.ActionPaste) {
				t.Errorf("%s: its example is not content its kind pastes: %+v, %v", card.ContentType, source.Entries, err)
			}
			continue
		}
		el, err := reg.BuildAnswerElement(doc, card.ContentType, card.Example)
		if err != nil {
			t.Errorf("%s: its own example is refused: %v", card.ContentType, err)
			continue
		}
		if el.Status() == domain.BlockStatusPending && reg.Get(el.Kind).DescribeJob(block.JobContext{Block: &el}) == nil {
			t.Errorf("%s: its example builds a PENDING element no job settles: %+v", card.ContentType, el.Attrs)
		}
	}
	if got := strings.Join(offered, ","); got != "sieve/prose,sieve/diagram,sieve/smart-image,sieve/smart-card,sieve/reference,sieve/web-clip,sieve/log,sieve/code" {
		t.Errorf("offered content types = %s, want prose, diagram, image, link card, reference, web clip, log and code", got)
	}
}

// pendingCode is a code kind whose fresh block is PENDING and that declares no
// job to settle it.
type pendingCode struct{ *CodeBlockProcessor }

func (pendingCode) DescribeJob(block.JobContext) *block.ProcessorJob { return nil }

func (p pendingCode) AnswerSource(attrs block.AnswerAttrs) (block.AnswerSource, error) {
	s, err := attrs.Strings("source", "language")
	if err != nil {
		return block.AnswerSource{}, err
	}
	return block.AnswerSource{Overrides: map[string]any{"source": s["source"]}}, nil
}

// A map is built through the kind's own processor, with a fresh identity and
// every key the server owns; a type that is not offered answers with the
// catalogue, and a map the kind refuses, content it cannot acquire, or a map
// that would build a PENDING block no job settles, answers with the kind's card.
// An image is acquired as a paste of its URL is, from a server standing in for
// the web, into the document the answer is in.
func TestAnswerVocabulary_BuildsThroughTheKindsProcessor(t *testing.T) {
	chart := testPNG(t, 4, 3)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chart.png":
			_, _ = w.Write(chart)
		case "/page.png":
			_, _ = w.Write([]byte("<html>not an image</html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer web.Close()
	for _, tc := range []struct {
		name        string
		pending     bool
		noDocument  bool
		contentType string
		attrs       map[string]any
		wantErr     []string
		wantAttrs   map[string]any
		wantFace    map[string]any
		wantAsset   string            // the key of the asset the element's src names in the document
		held        map[string][]byte // assets the document holds before the build; "{doc}" in an attr or a wanted attr is its uuid
	}{
		{name: "prose", contentType: "sieve/prose", attrs: map[string]any{"content": "**Go** compiles."},
			wantAttrs: map[string]any{"content": "**Go** compiles.", "status": string(domain.BlockStatusComplete)}},
		{name: "code: the language is the author's word", contentType: "sieve/code", attrs: map[string]any{"source": "func main() {}", "language": "go"},
			wantAttrs: map[string]any{"source": "func main() {}", "language": "go", "title": "", "detectionMethod": "manual", "status": string(domain.BlockStatusComplete)}},
		{name: "code: a title rides beside the source", contentType: "sieve/code", attrs: map[string]any{"source": "func main() {}", "language": "go", "title": " main.go "},
			wantAttrs: map[string]any{"source": "func main() {}", "language": "go", "title": "main.go", "detectionMethod": "manual", "status": string(domain.BlockStatusComplete)}},
		{name: "diagram: Mermaid, drawn", contentType: "sieve/diagram", attrs: map[string]any{"source": "graph TD\n  A --> B"},
			wantAttrs: map[string]any{"diagramType": "mermaid", "mode": "render", "status": string(domain.BlockStatusComplete)}},
		{name: "diagram: a title rides beside the source", contentType: "sieve/diagram", attrs: map[string]any{"source": "graph TD\n  A --> B", "title": " Request flow "},
			wantAttrs: map[string]any{"title": "Request flow", "diagramType": "mermaid", "mode": "render"}},
		{name: "diagram: PlantUML lands waiting on its render job", contentType: "sieve/diagram", attrs: map[string]any{"source": "A -> B", "diagramType": "plantuml"},
			wantAttrs: map[string]any{"diagramType": "plantuml", "mode": "render", "status": string(domain.BlockStatusPending)}},
		{name: "diagram: an engine there is none of", contentType: "sieve/diagram", attrs: map[string]any{"source": "A -> B", "diagramType": "graphviz"},
			wantErr: []string{"sieve/diagram refused", "mermaid or plantuml"}},
		{name: "log: lands waiting on its parse job", contentType: "sieve/log", attrs: map[string]any{"source": "2026-11-26T10:00:02Z ERROR pool exhausted"},
			wantAttrs: map[string]any{"source": "2026-11-26T10:00:02Z ERROR pool exhausted", "status": string(domain.BlockStatusPending)}},
		{name: "link card: lands waiting on its fetch job", contentType: "sieve/smart-card", attrs: map[string]any{"href": "https://go.dev/doc/effective_go"},
			wantAttrs: map[string]any{"href": "https://go.dev/doc/effective_go", "status": string(domain.BlockStatusPending)}},
		{name: "link card: not a web address", contentType: "sieve/smart-card", attrs: map[string]any{"href": "go.dev"},
			wantErr: []string{"sieve/smart-card refused", "http or https"}},
		{name: "web clip: summarised by default, landing waiting on its job", contentType: "sieve/web-clip", attrs: map[string]any{"source": "https://go.dev/blog/go1.22"},
			wantAttrs: map[string]any{"source": "https://go.dev/blog/go1.22", "mode": "summarise", "status": string(domain.BlockStatusPending)}},
		{name: "web clip: fetched whole", contentType: "sieve/web-clip", attrs: map[string]any{"source": "https://go.dev/blog/go1.22", "mode": "fetch"},
			wantAttrs: map[string]any{"mode": "fetch", "status": string(domain.BlockStatusPending)}},
		{name: "web clip: not a web address", contentType: "sieve/web-clip", attrs: map[string]any{"source": "go.dev"},
			wantErr: []string{"sieve/web-clip refused", "http or https"}},
		{name: "web clip: a mode there is none of", contentType: "sieve/web-clip", attrs: map[string]any{"source": "https://go.dev", "mode": "archive"},
			wantErr: []string{"sieve/web-clip refused", "summarise or fetch"}},
		{name: "image: downloaded into the note, landing waiting on its describe job", contentType: "sieve/smart-image", attrs: map[string]any{"url": web.URL + "/chart.png"},
			wantAttrs: map[string]any{"width": "4", "height": "3", "status": string(domain.BlockStatusPending)}, wantAsset: "chart.png"},
		{name: "image: a URL that does not fetch", contentType: "sieve/smart-image", attrs: map[string]any{"url": web.URL + "/gone.png"},
			wantErr: []string{"sieve/smart-image refused", "download", "404"}},
		{name: "image: what is there is not an image", contentType: "sieve/smart-image", attrs: map[string]any{"url": web.URL + "/page.png"},
			wantErr: []string{"sieve/smart-image refused", "not an image"}},
		{name: "image: a URL that names no image", contentType: "sieve/smart-image", attrs: map[string]any{"url": web.URL + "/chart"},
			wantErr: []string{"sieve/smart-image refused", "not an image"}},
		{name: "image: not a web address", contentType: "sieve/smart-image", attrs: map[string]any{"url": "chart.png"},
			wantErr: []string{"sieve/smart-image refused", "http or https"}},
		{name: "image: an asset the note holds is placed, not copied", contentType: "sieve/smart-image", attrs: map[string]any{"url": "sieve://{doc}/chart.png"},
			held: map[string][]byte{"chart.png": chart}, wantAttrs: map[string]any{"status": string(domain.BlockStatusPending)}, wantAsset: "chart.png"},
		{name: "image: an asset that is no image", contentType: "sieve/smart-image", attrs: map[string]any{"url": "sieve://{doc}/report.pdf"},
			held: map[string][]byte{"report.pdf": []byte("%PDF-1.7\n")}, wantErr: []string{"sieve/smart-image refused", "not an image", "sieve/reference"}},
		{name: "image: an asset the note does not hold", contentType: "sieve/smart-image", attrs: map[string]any{"url": "sieve://{doc}/missing.png"},
			wantErr: []string{"sieve/smart-image refused", "names no file"}},
		{name: "image: a malformed sieve address", contentType: "sieve/smart-image", attrs: map[string]any{"url": "sieve:///chart.png"},
			wantErr: []string{"sieve/smart-image refused", "not the sieve://{container}/{key} address"}},
		{name: "image: an answer no document holds", noDocument: true, contentType: "sieve/smart-image", attrs: map[string]any{"url": web.URL + "/chart.png"},
			wantErr: []string{"sieve/smart-image refused", "no document"}},
		{name: "reference: born wearing its target's face", contentType: "sieve/reference", attrs: map[string]any{"uri": citedNote},
			wantAttrs: map[string]any{"uri": citedNote}, wantFace: map[string]any{"title": "Auth design", "mime": "sieve/note", "summary": "How tokens rotate."}},
		{name: "reference: an asset the note holds is held, not pointed at", contentType: "sieve/reference", attrs: map[string]any{"uri": "sieve://{doc}/plan.md"},
			held:      map[string][]byte{"plan.md": []byte("# Ship it\n\nOn Friday.\n")},
			wantAttrs: map[string]any{"uri": "sieve://{doc}/plan.md"}, wantFace: map[string]any{"title": "plan.md", "mime": "text/markdown", "summary": "# Ship it", "bytes": "22"}},
		{name: "reference: a held file cited with a summary wears it in place of the excerpt", contentType: "sieve/reference",
			attrs: map[string]any{"uri": "sieve://{doc}/plan.md", "cache": map[string]any{"summary": " Friday's release plan "}},
			held:  map[string][]byte{"plan.md": []byte("# Ship it\n")}, wantFace: map[string]any{"title": "plan.md", "summary": "Friday's release plan"}},
		{name: "reference: a summary over 200 characters", contentType: "sieve/reference",
			attrs: map[string]any{"uri": "sieve://{doc}/plan.md", "cache": map[string]any{"summary": strings.Repeat("x", 201)}},
			held:  map[string][]byte{"plan.md": []byte("# Ship it\n")}, wantErr: []string{"sieve/reference refused", "at most 200 characters"}},
		{name: "reference: a summary of two lines", contentType: "sieve/reference",
			attrs: map[string]any{"uri": "sieve://{doc}/plan.md", "cache": map[string]any{"summary": "one\ntwo"}},
			held:  map[string][]byte{"plan.md": []byte("# Ship it\n")}, wantErr: []string{"sieve/reference refused", "one line"}},
		{name: "reference: a cache key not yet taken", contentType: "sieve/reference",
			attrs: map[string]any{"uri": "sieve://{doc}/plan.md", "cache": map[string]any{"title": "Plan"}},
			held:  map[string][]byte{"plan.md": []byte("# Ship it\n")}, wantErr: []string{"sieve/reference refused", `"title"`, "only summary"}},
		{name: "reference: a cache on a note it points at", contentType: "sieve/reference",
			attrs:   map[string]any{"uri": citedNote, "cache": map[string]any{"summary": "Mine"}},
			wantErr: []string{"sieve/reference refused", "only for a file"}},
		{name: "reference: an asset that is an image", contentType: "sieve/reference", attrs: map[string]any{"uri": "sieve://{doc}/chart.png"},
			held: map[string][]byte{"chart.png": chart}, wantErr: []string{"sieve/reference refused", "is an image", "sieve/smart-image"}},
		{name: "reference: an address nothing answers for", contentType: "sieve/reference", attrs: map[string]any{"uri": "sieve://0198c1a0-0001-7000-8000-000000000999"},
			wantErr: []string{"sieve/reference refused", "nothing answers", `"example"`}},
		{name: "reference: a relative address", contentType: "sieve/reference", attrs: map[string]any{"uri": "/0198c1a0-0001-7000-8000-000000000002"},
			wantErr: []string{"sieve/reference refused", "absolute"}},
		{name: "a registered kind that is not offered", contentType: "sieve/ai-block", attrs: map[string]any{"question": "why?"},
			wantErr: []string{`"sieve/ai-block"`, "sieve/prose", "sieve/code", "sieve/diagram", `"example"`}},
		{name: "not a sieve content type", contentType: "text/plain", attrs: map[string]any{"content": "x"},
			wantErr: []string{`"text/plain"`, "sieve/prose"}},
		{name: "a required attr missing", contentType: "sieve/code", attrs: map[string]any{"source": "x := 1"},
			wantErr: []string{"sieve/code refused", `"language"`, `"example"`}},
		{name: "a blank attr", contentType: "sieve/prose", attrs: map[string]any{"content": "  "},
			wantErr: []string{"sieve/prose refused", `"content"`}},
		{name: "a key the server owns", contentType: "sieve/prose", attrs: map[string]any{"content": "x", "id": "mine"},
			wantErr: []string{"sieve/prose refused", `"id"`}},
		{name: "a block that would wait on a job no kind runs", pending: true, contentType: "sieve/code", attrs: map[string]any{"source": "x := 1", "language": "go"},
			wantErr: []string{"sieve/code refused", "no job"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pending block.BlockProcessor
			if tc.pending {
				pending = pendingCode{NewCodeBlockProcessor(block.BlockServices{})}
			}
			doc, assets, reg := everyKind(t, pending)
			for key, data := range tc.held {
				if _, err := assets.Save(doc, key, data); err != nil {
					t.Fatalf("hold %s: %v", key, err)
				}
			}
			for _, m := range []map[string]any{tc.attrs, tc.wantAttrs} {
				for k, v := range m {
					if s, ok := v.(string); ok {
						m[k] = strings.ReplaceAll(s, "{doc}", doc)
					}
				}
			}
			container := doc
			if tc.noDocument {
				container = ""
			}
			el, err := reg.BuildAnswerElement(container, tc.contentType, tc.attrs)
			if tc.wantErr != nil {
				if err == nil {
					t.Fatalf("built %+v, want a refusal", el.Attrs)
				}
				for _, want := range tc.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("refusal %q does not carry %s", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if el.Kind != strings.TrimPrefix(tc.contentType, "sieve/") || el.ID == "" || el.Attrs["id"] != el.ID {
				t.Errorf("element kind %q id %q / %v: want the content type's kind, identified on both sides", el.Kind, el.ID, el.Attrs["id"])
			}
			for k, want := range tc.wantAttrs {
				if el.Attrs[k] != want {
					t.Errorf("attr %s = %v, want %v", k, el.Attrs[k], want)
				}
			}
			if tc.wantAsset != "" && el.Attrs["src"] != "sieve://"+doc+"/"+tc.wantAsset {
				t.Errorf("src = %v, want the asset %s of the answer's document", el.Attrs["src"], tc.wantAsset)
			}
			for k, want := range tc.wantFace {
				if got := el.FaceString(k); got != want {
					t.Errorf("face %s = %q, want %v", k, got, want)
				}
			}
		})
	}
}
