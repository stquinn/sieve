package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/store"
)

// The `legacy` values below are the maps requesthandlers/ws_handler.go builds at
// its emission sites, copied verbatim. They are the fidelity ORACLE: a protocol
// frame must marshal to the same JSON object, so acquiring types moves no wire.
// Key ORDER differs (a map marshals sorted, a struct in field order) and is not
// part of the contract, so the oracle is compared as decoded objects while
// `golden` pins the exact bytes a typed frame now produces.
type wireCase struct {
	name    string
	channel Channel
	frame   interface{}
	golden  string
	// legacy is nil for a frame the target introduces, which has nothing to be
	// faithful to.
	legacy interface{}
}

// wireContainer is a container as the contract shows it, holding no block and
// nothing but meta in its .meta.
type wireContainer struct {
	uuid          string
	kind          domain.ContainerKind
	name, summary string
	meta          map[string]string
}

func (c wireContainer) UUID() string                { return c.uuid }
func (c wireContainer) Kind() domain.ContainerKind  { return c.kind }
func (c wireContainer) Name() string                { return c.name }
func (c wireContainer) Summary() string             { return c.summary }
func (c wireContainer) Blocks() []domain.SieveBlock { return nil }
func (c wireContainer) Assets() []store.Storable    { return nil }
func (c wireContainer) Version() int                { return 0 }
func (c wireContainer) Meta() domain.DocumentMeta {
	return domain.NewDocumentMeta(c.meta, func(map[string]string) {})
}

func outboundWireCases() []wireCase {
	attrs := map[string]interface{}{"status": "done", "source": "x = 1"}
	blocks := []block.FrontendBlock{{ID: "b1", Kind: "prose", Attrs: map[string]interface{}{"content": "hello"}}}
	candidates := []domain.Candidate{{URI: "sieve://9f2b", Title: "Auth Design", Kind: "note", Detail: "design/"}}
	target := domain.OpenTarget{URI: "sieve://9f2b", UUID: "9f2b", BlockID: "b1", Kind: "note", Title: "Auth Design"}
	marks := []domain.TextMark{{
		BlockID: "b1", Locator: "content", Quote: "teh", Occurrence: 1,
		Grain: domain.GrainWord, Start: 15, End: 18, Class: domain.TextClassProse,
	}}
	boom := errors.New("boom")
	inkStroke := InkExportStroke{ID: "s1", Tool: "pen", WidthClass: 2, StartMillis: 5,
		Points: []InkExportPoint{{X: 0.25, Y: 0.5, Pressure: 0.75, TiltX: 30, TiltY: -30}}}
	inkStrokeJSON := `{"id":"s1","tool":"pen","widthClass":2,"startMillis":5,"points":[{"x":0.25,"y":0.5,"pressure":0.75,"tMillis":0,"tiltX":30,"tiltY":-30,"size":0}]}`
	inkPage := InkPageExport{
		Note: InkExportNote{ID: "n1", Created: "2023-11-14T22:13:20Z", Title: "Ideas", PageAspect: 0.75,
			Template:   &InkExportTemplate{ID: "ruled", Params: map[string]float64{"spacing": 0.05}},
			Device:     InkExportDevice{ID: "d", Name: "Note Air 2", Model: "ONYX"},
			Properties: map[string][]string{"type": {"diary"}}},
		Page:    InkExportPage{ID: "p1", Properties: map[string][]string{}},
		Strokes: []InkExportStroke{inkStroke},
	}
	inkPageJSON, err := json.Marshal(inkPage)
	if err != nil {
		panic(err)
	}

	return []wireCase{
		{
			name:    "pong",
			channel: ChannelDocument,
			frame:   NewPongFrame(),
			golden:  `{"type":"pong"}`,
			legacy:  map[string]string{"type": "pong"},
		},
		{
			name:    "markdown-content",
			channel: ChannelDocument,
			frame:   NewMarkdownContentFrame("doc-1", "# hi").WithOpID("op-2"),
			golden:  `{"type":"markdown-content","uuid":"doc-1","markdown":"# hi","opId":"op-2"}`,
			legacy:  map[string]string{"type": "markdown-content", "uuid": "doc-1", "markdown": "# hi", "opId": "op-2"},
		},
		{
			name:    "wysiwyg-content",
			channel: ChannelDocument,
			frame:   NewWysiwygContentFrame("doc-1", blocks),
			golden:  `{"type":"wysiwyg-content","uuid":"doc-1","blocks":[{"id":"b1","kind":"prose","attrs":{"content":"hello"}}]}`,
			legacy:  map[string]interface{}{"type": "wysiwyg-content", "uuid": "doc-1", "blocks": blocks},
		},
		{
			name:    "block-op-ack success",
			channel: ChannelDocument,
			frame:   NewBlockOpAckFrame("op-7", nil),
			golden:  `{"type":"block-op-ack","opId":"op-7","ok":true}`,
			legacy:  map[string]interface{}{"type": "block-op-ack", "opId": "op-7", "ok": true},
		},
		{
			name:    "block-op-ack failure",
			channel: ChannelDocument,
			frame:   NewBlockOpAckFrame("op-7", boom),
			golden:  `{"type":"block-op-ack","opId":"op-7","ok":false,"error":"boom"}`,
			legacy:  map[string]interface{}{"type": "block-op-ack", "opId": "op-7", "ok": false, "error": "boom"},
		},
		{
			name:    "extract-ack success",
			channel: ChannelDocument,
			frame:   NewExtractAckFrame("op-4", nil),
			golden:  `{"type":"extract-ack","opId":"op-4","ok":true}`,
			legacy:  map[string]interface{}{"type": "extract-ack", "opId": "op-4", "ok": true},
		},
		{
			name:    "insert-block",
			channel: ChannelDocument,
			frame:   NewInsertBlockFrame("code", "b1", attrs, 3, "```go\nx := 1\n```"),
			golden:  `{"type":"insert-block","kind":"code","id":"b1","attrs":{"source":"x = 1","status":"done"},"index":3,"markdown":"` + "```go\\nx := 1\\n```" + `"}`,
			legacy: map[string]interface{}{
				"type": "insert-block", "kind": "code", "id": "b1", "attrs": attrs,
				"index": 3, "markdown": "```go\nx := 1\n```",
			},
		},
		{
			name:    "insert-block with no attrs",
			channel: ChannelDocument,
			frame:   NewInsertBlockFrame("prose", "b2", nil, 0, ""),
			golden:  `{"type":"insert-block","kind":"prose","id":"b2","attrs":null,"index":0,"markdown":""}`,
			legacy: map[string]interface{}{
				"type": "insert-block", "kind": "prose", "id": "b2", "attrs": map[string]interface{}(nil),
				"index": 0, "markdown": "",
			},
		},
		{
			name:    "block-attrs-updated",
			channel: ChannelDocument,
			frame:   NewBlockAttrsUpdatedFrame("b1", attrs),
			golden:  `{"type":"block-attrs-updated","id":"b1","attrs":{"source":"x = 1","status":"done"}}`,
			legacy:  map[string]interface{}{"type": "block-attrs-updated", "id": "b1", "attrs": attrs},
		},
		{
			name:    "replace-block",
			channel: ChannelDocument,
			frame:   NewReplaceBlockFrame("b1", "diagram", "b2", attrs, "kind: diagram\n"),
			golden:  `{"type":"replace-block","oldId":"b1","newKind":"diagram","newId":"b2","attrs":{"source":"x = 1","status":"done"},"newYaml":"kind: diagram\n"}`,
			legacy: map[string]interface{}{
				"type": "replace-block", "oldId": "b1", "newId": "b2", "newKind": "diagram",
				"attrs": attrs, "newYaml": "kind: diagram\n",
			},
		},
		{
			// A bare id is the whole payload: a block that left the container has
			// nothing else to say about itself.
			name:    "remove-block",
			channel: ChannelDocument,
			frame:   NewRemoveBlockFrame("b1"),
			golden:  `{"type":"remove-block","id":"b1"}`,
		},
		{
			name:    "order-changed",
			channel: ChannelDocument,
			frame:   NewOrderChangedFrame([]string{"b2", "b1", "b3"}),
			golden:  `{"type":"order-changed","order":["b2","b1","b3"]}`,
		},
		{
			// An emptied container still reorders to a LIST: the client installs
			// what it is given, and a null would be a crash rather than "nothing".
			name:    "order-changed for an emptied container",
			channel: ChannelDocument,
			frame:   NewOrderChangedFrame(nil),
			golden:  `{"type":"order-changed","order":[]}`,
		},
		{
			name:    "load-content",
			channel: ChannelDocument,
			frame: NewLoadContentFrame(DocumentContent{
				Body: "# hi", Mode: "wysiwyg", UUID: "doc-1", Scroll: 240, Version: 12, Blocks: blocks,
			}).WithOpID("op-8"),
			golden: `{"type":"load-content","body":"# hi","mode":"wysiwyg","uuid":"doc-1","scroll":240,"version":12,"blocks":[{"id":"b1","kind":"prose","attrs":{"content":"hello"}}],"opId":"op-8"}`,
			// The payload half is the body GET /api/editor/load answered with; only
			// the type/opId envelope around it is new.
			legacy: map[string]interface{}{
				"type": "load-content", "body": "# hi", "mode": "wysiwyg", "uuid": "doc-1",
				"scroll": 240, "version": 12, "blocks": blocks, "opId": "op-8",
			},
		},
		{
			// Markdown mode serves the body only, and a document nobody found is an
			// empty uuid — both of which must stay expressible. The version is 0
			// here for the reason a prompt's always is: it keeps no version history.
			name:    "load-content in markdown mode",
			channel: ChannelDocument,
			frame:   NewLoadContentFrame(DocumentContent{Body: "raw", Mode: "markdown", UUID: "prompt:default"}),
			golden:  `{"type":"load-content","body":"raw","mode":"markdown","uuid":"prompt:default","scroll":0,"version":0}`,
		},
		{
			// A node is served as its one block, whose id is the node's, and says
			// what kind it is so the host mounts it with that kind's lens, and what
			// it is called.
			name:    "load-content of a node",
			channel: ChannelDocument,
			frame: NewLoadContentFrame(DocumentContent{
				Mode: "wysiwyg", UUID: "c-1", Kind: "code", Name: "a snippet", Version: 3,
				Blocks: []block.FrontendBlock{{ID: "c-1", Kind: "code", Attrs: map[string]interface{}{"source": "x"}}},
			}),
			golden: `{"type":"load-content","body":"","mode":"wysiwyg","uuid":"c-1","kind":"code","name":"a snippet","scroll":0,"version":3,"blocks":[{"id":"c-1","kind":"code","attrs":{"source":"x"}}]}`,
		},
		{
			// A chat says what can be done with its text: found in, never rewritten.
			name:    "load-content with abilities",
			channel: ChannelDocument,
			frame:   NewLoadContentFrame(DocumentContent{Mode: "wysiwyg", UUID: "chat-1", Kind: "chat", Abilities: map[string]bool{domain.FeatureFind: true, domain.AbilityReplace: false, domain.FeatureSpellCheck: false}}),
			golden:  `{"type":"load-content","body":"","mode":"wysiwyg","uuid":"chat-1","kind":"chat","scroll":0,"version":0,"abilities":{"find":true,"replace":false,"spell-check":false}}`,
		},
		{
			name:    "load-content of a tab left presenting",
			channel: ChannelDocument,
			frame:   NewLoadContentFrame(DocumentContent{Body: "---", Mode: "wysiwyg", UUID: "doc-1", Presenting: true}),
			golden:  `{"type":"load-content","body":"---","mode":"wysiwyg","uuid":"doc-1","scroll":0,"version":0,"presenting":true}`,
		},
		{
			name:    "paste-ack for a created block",
			channel: ChannelDocument,
			frame:   NewPasteAckFrame("op-9", block.PasteBlock("web-clip", "b7", "kind: web-clip\n")),
			golden:  `{"type":"paste-ack","opId":"op-9","outcome":"block","kind":"web-clip","id":"b7","rawYaml":"kind: web-clip\n"}`,
			legacy: map[string]interface{}{
				"type": "paste-ack", "opId": "op-9",
				"outcome": "block", "kind": "web-clip", "id": "b7", "rawYaml": "kind: web-clip\n",
			},
		},
		{
			name:    "paste-ack for a fragment",
			channel: ChannelDocument,
			frame:   NewPasteAckFrame("op-9", block.PasteContent(`<a href="x">T</a>`)),
			// encoding/json escapes <, > and & — the fragment crosses the wire
			// escaped and the client's JSON.parse gives the markup back intact.
			golden: `{"type":"paste-ack","opId":"op-9","outcome":"content","html":"\u003ca href=\"x\"\u003eT\u003c/a\u003e"}`,
		},
		{
			// A failed paste answers "none" so the client replays the clipboard
			// locally — the graceful fallback — and the message says why.
			name:    "paste-ack for a failure",
			channel: ChannelDocument,
			frame:   NewPasteFailedFrame("op-9", boom),
			golden:  `{"type":"paste-ack","opId":"op-9","outcome":"none","error":"boom"}`,
		},
		{
			name:    "detect-extractions-result",
			channel: ChannelDocument,
			frame: NewDetectExtractionsResultFrame("op-10", []block.SupportedActions{
				{Kind: "code", Actions: []block.Action{block.ActionExtract, block.ActionTransform}},
			}),
			golden: `{"type":"detect-extractions-result","opId":"op-10","offers":[{"kind":"code","actions":["extract","transform"]}]}`,
		},
		{
			name:    "detect-extractions-result with no offers",
			channel: ChannelDocument,
			frame:   NewDetectExtractionsResultFrame("op-10", nil),
			golden:  `{"type":"detect-extractions-result","opId":"op-10","offers":[]}`,
		},
		{
			name:    "export-content",
			channel: ChannelDocument,
			frame:   NewExportContentFrame("op-11", "markdown", "# Auth Design\n"),
			golden:  `{"type":"export-content","opId":"op-11","format":"markdown","content":"# Auth Design\n"}`,
		},
		{
			name:    "text-marks for one block",
			channel: ChannelDocument,
			frame:   NewTextMarksFrame(domain.FeatureSpellCheck, false, []domain.BlockMarks{{BlockID: "b1", Marks: marks}}),
			golden:  `{"type":"text-marks","feature":"spell-check","complete":false,"count":1,"blocks":[{"blockId":"b1","marks":[{"locator":"content","quote":"teh","occurrence":1,"grain":"word","start":15,"end":18,"class":"prose","suggestions":[]}]}]}`,
		},
		{
			// The clear. An empty set must marshal as [] and never as null — the
			// client reads a length off it to decide what to drop, and it names the
			// feature being cleared so no other feature's marks go with it.
			name:    "text-marks cleared on one block",
			channel: ChannelDocument,
			frame:   NewTextMarksFrame(domain.FeatureSpellCheck, false, []domain.BlockMarks{{BlockID: "b1"}}),
			golden:  `{"type":"text-marks","feature":"spell-check","complete":false,"count":0,"blocks":[{"blockId":"b1","marks":[]}]}`,
		},
		{
			// A whole result: its blocks in reading order, one of them a child, and
			// the count across them.
			name:    "text-marks complete",
			channel: ChannelDocument,
			frame:   NewTextMarksFrame(domain.FeatureFind, true, []domain.BlockMarks{{BlockID: "b1", Marks: marks}, {BlockID: "answer-1", Marks: append(marks, marks...)}}),
			golden:  `{"type":"text-marks","feature":"find","complete":true,"count":3,"blocks":[{"blockId":"b1","marks":[{"locator":"content","quote":"teh","occurrence":1,"grain":"word","start":15,"end":18,"class":"prose","suggestions":[]}]},{"blockId":"answer-1","marks":[{"locator":"content","quote":"teh","occurrence":1,"grain":"word","start":15,"end":18,"class":"prose","suggestions":[]},{"locator":"content","quote":"teh","occurrence":1,"grain":"word","start":15,"end":18,"class":"prose","suggestions":[]}]}]}`,
		},
		{
			name:    "text-marks complete and empty clears the feature",
			channel: ChannelDocument,
			frame:   NewTextMarksFrame(domain.FeatureFind, true, nil),
			golden:  `{"type":"text-marks","feature":"find","complete":true,"count":0,"blocks":[]}`,
		},
		{
			name:    "text-replace-ack applied",
			channel: ChannelDocument,
			frame:   NewTextReplaceAckFrame("op-1", nil),
			golden:  `{"type":"text-replace-ack","opId":"op-1","outcome":"ok"}`,
		},
		{
			// A stale anchor is an outcome, not an error: the wire says so by
			// carrying the word and no error string.
			name:    "text-replace-ack stale",
			channel: ChannelDocument,
			frame:   NewTextReplaceAckFrame("op-1", fmt.Errorf("%w: %q at occurrence %d", block.ErrTextStale, "teh", 1)),
			golden:  `{"type":"text-replace-ack","opId":"op-1","outcome":"stale"}`,
		},
		{
			name:    "text-replace-ack failed",
			channel: ChannelDocument,
			frame:   NewTextReplaceAckFrame("op-1", boom),
			golden:  `{"type":"text-replace-ack","opId":"op-1","outcome":"error","error":"boom"}`,
		},
		{
			name:    "ink-page-content",
			channel: ChannelDocument,
			frame:   NewInkPageContentFrame("op-1", "p1", 7, "ab12", inkPageJSON),
			golden: `{"type":"ink-page-content","opId":"op-1","pageId":"p1","seq":7,"key":"ab12","page":{"note":{"id":"n1","created":"2023-11-14T22:13:20Z",` +
				`"title":"Ideas","pageAspect":0.75,"template":{"id":"ruled","params":{"spacing":0.05}},"device":{"id":"d","name":"Note Air 2","model":"ONYX"},` +
				`"properties":{"type":["diary"]}},"page":{"id":"p1","properties":{}},"strokes":[` + inkStrokeJSON + `]}}`,
		},
		{
			// A kept drawing is told apart from a page by its drawing and its null page.
			name:    "ink-page-content as a kept drawing",
			channel: ChannelDocument,
			frame:   NewInkPageDrawingFrame("op-1", "p1", 7, "ab12", `<svg data-ink-key="ab12"/>`),
			golden:  `{"type":"ink-page-content","opId":"op-1","pageId":"p1","seq":7,"key":"ab12","page":null,"drawing":"\u003csvg data-ink-key=\"ab12\"/\u003e"}`,
		},
		{
			// A refusal is told apart from a page by its error and its null page.
			name:    "ink-page-content refused",
			channel: ChannelDocument,
			frame:   NewInkPageRefusedFrame("op-1", "p9", errors.New("no such page")),
			golden:  `{"type":"ink-page-content","opId":"op-1","pageId":"p9","seq":0,"page":null,"error":"no such page"}`,
		},
		{
			name:    "ink-open-on-tablet-result",
			channel: ChannelDocument,
			frame:   NewInkOpenOnTabletResultFrame("op-1", InkOpenRefused, "not-foreground"),
			golden:  `{"type":"ink-open-on-tablet-result","opId":"op-1","outcome":"refused","reason":"not-foreground"}`,
		},
		{
			name:    "ink-open-on-tablet-result failed",
			channel: ChannelDocument,
			frame:   NewInkOpenOnTabletFailedFrame("op-1", errors.New("no note")),
			golden:  `{"type":"ink-open-on-tablet-result","opId":"op-1","error":"no note"}`,
		},
		{
			name:    "ink-transcript-document-result",
			channel: ChannelDocument,
			frame:   NewInkTranscriptDocumentResultFrame("op-1", "doc-2"),
			golden:  `{"type":"ink-transcript-document-result","opId":"op-1","uuid":"doc-2"}`,
		},
		{
			name:    "ink-transcript-document-result failed",
			channel: ChannelDocument,
			frame:   NewInkTranscriptDocumentFailedFrame("op-1", errors.New("not read")),
			golden:  `{"type":"ink-transcript-document-result","opId":"op-1","error":"not read"}`,
		},
		{
			name:    "ink-describe-result",
			channel: ChannelDocument,
			frame:   NewInkDescribeResultFrame("op-1"),
			golden:  `{"type":"ink-describe-result","opId":"op-1"}`,
		},
		{
			name:    "ink-describe-result refused",
			channel: ChannelDocument,
			frame:   NewInkDescribeRefusedFrame("op-1", "No AI is configured."),
			golden:  `{"type":"ink-describe-result","opId":"op-1","error":"No AI is configured."}`,
		},
		{
			name:    "ink-stroke-added",
			channel: ChannelDocument,
			frame:   NewInkStrokeAddedFrame("p1", 8, inkStroke),
			golden:  `{"type":"ink-stroke-added","pageId":"p1","seq":8,"stroke":` + inkStrokeJSON + `}`,
		},
		{
			name:    "ink-stroke-removed",
			channel: ChannelDocument,
			frame:   NewInkStrokeRemovedFrame("p1", 9, "s1"),
			golden:  `{"type":"ink-stroke-removed","pageId":"p1","seq":9,"strokeId":"s1"}`,
		},
		{
			name:    "ink-live",
			channel: ChannelDocument,
			frame: NewInkLiveFrame([]InkLiveRecord{
				{Record: InkLiveBegin, Stroke: 3, Tool: "pencil", WidthClass: 2, X: -0.5, Y: 1.25},
				{Record: InkLivePoint, Stroke: 3, X: -0.25, Y: 1.5, Pressure: 0.5, TMillis: 16, TiltX: 10, TiltY: -10},
				{Record: InkLiveView, X: -1, Y: 2},
			}),
			golden: `{"type":"ink-live","records":[` +
				`{"record":"begin","stroke":3,"tool":"pencil","widthClass":2,"x":-0.5,"y":1.25,"pressure":0,"tMillis":0,"tiltX":0,"tiltY":0},` +
				`{"record":"point","stroke":3,"x":-0.25,"y":1.5,"pressure":0.5,"tMillis":16,"tiltX":10,"tiltY":-10},` +
				`{"record":"view","stroke":0,"x":-1,"y":2,"pressure":0,"tMillis":0,"tiltX":0,"tiltY":0}]}`,
		},
		{
			name:    "ink-live-page",
			channel: ChannelDocument,
			frame:   NewInkLivePageFrame("p1", "v1"),
			golden:  `{"type":"ink-live-page","live":true,"pageId":"p1","view":"v1"}`,
		},
		{
			name:    "ink-live-page off",
			channel: ChannelDocument,
			frame:   NewInkLivePageFrame("", "v1"),
			golden:  `{"type":"ink-live-page","live":false}`,
		},
		{
			name:    "ink-log-restarted",
			channel: ChannelDocument,
			frame:   NewInkLogRestartedFrame(),
			golden:  `{"type":"ink-log-restarted"}`,
		},
		{
			name:    "error",
			channel: ChannelDocument,
			frame:   NewErrorFrame("block-op create-block failed: nope"),
			golden:  `{"type":"error","message":"block-op create-block failed: nope"}`,
			legacy:  map[string]interface{}{"type": "error", "message": "block-op create-block failed: nope"},
		},
		{
			name:    "command-result pending",
			channel: ChannelWorkspace,
			frame:   NewCommandResultFrame("c-1", "btw", "PENDING"),
			golden:  `{"type":"command-result","correlationId":"c-1","cmd":"btw","status":"PENDING"}`,
			legacy:  map[string]interface{}{"type": "command-result", "correlationId": "c-1", "cmd": "btw", "status": "PENDING"},
		},
		{
			name:    "command-result with block",
			channel: ChannelWorkspace,
			frame:   NewCommandResultFrame("c-1", "btw", "COMPLETE").WithBlock("ai-block", attrs),
			golden:  `{"type":"command-result","correlationId":"c-1","cmd":"btw","status":"COMPLETE","block":{"kind":"ai-block","attrs":{"source":"x = 1","status":"done"}}}`,
			legacy: map[string]interface{}{
				"type": "command-result", "correlationId": "c-1", "cmd": "btw", "status": "COMPLETE",
				"block": map[string]interface{}{"kind": "ai-block", "attrs": attrs},
			},
		},
		{
			name:    "command-result error",
			channel: ChannelWorkspace,
			frame:   NewCommandResultFrame("c-1", "btw", "ERROR").WithError("commands unavailable"),
			golden:  `{"type":"command-result","correlationId":"c-1","cmd":"btw","status":"ERROR","error":"commands unavailable"}`,
			legacy: map[string]interface{}{
				"type": "command-result", "correlationId": "c-1", "cmd": "btw",
				"status": "ERROR", "error": "commands unavailable",
			},
		},
		{
			name:    "mention-result",
			channel: ChannelWorkspace,
			frame:   NewMentionResultFrame("c-2", candidates),
			golden:  `{"type":"mention-result","correlationId":"c-2","candidates":[{"uri":"sieve://9f2b","title":"Auth Design","kind":"note","detail":"design/","summary":""}]}`,
			legacy:  map[string]interface{}{"type": "mention-result", "correlationId": "c-2", "candidates": candidates},
		},
		{
			name:    "draft-pasted",
			channel: ChannelWorkspace,
			frame: NewDraftPastedFrame("c-4", []block.FrontendBlock{{ID: "0190c9a4-0000-7000-8000-000000000001", Kind: "smart-image",
				Attrs: map[string]interface{}{"id": "0190c9a4-0000-7000-8000-000000000001", "src": "sieve://9f2b/image.png"}}}),
			golden: `{"type":"draft-pasted","correlationId":"c-4","blocks":[{"id":"0190c9a4-0000-7000-8000-000000000001","kind":"smart-image","attrs":{"id":"0190c9a4-0000-7000-8000-000000000001","src":"sieve://9f2b/image.png"}}]}`,
			legacy: map[string]interface{}{"type": "draft-pasted", "correlationId": "c-4", "blocks": []map[string]interface{}{
				{"id": "0190c9a4-0000-7000-8000-000000000001", "kind": "smart-image",
					"attrs": map[string]interface{}{"id": "0190c9a4-0000-7000-8000-000000000001", "src": "sieve://9f2b/image.png"}},
			}},
		},
		{
			name:    "draft-pasted with no block",
			channel: ChannelWorkspace,
			frame:   NewDraftPastedFrame("c-4", nil),
			golden:  `{"type":"draft-pasted","correlationId":"c-4","blocks":[]}`,
			legacy:  map[string]interface{}{"type": "draft-pasted", "correlationId": "c-4", "blocks": []block.FrontendBlock{}},
		},
		{
			name:    "mention-result with no matches",
			channel: ChannelWorkspace,
			frame:   NewMentionResultFrame("c-2", nil),
			golden:  `{"type":"mention-result","correlationId":"c-2","candidates":[]}`,
			legacy:  map[string]interface{}{"type": "mention-result", "correlationId": "c-2", "candidates": []domain.Candidate{}},
		},
		{
			name:    "mention-resolved found",
			channel: ChannelWorkspace,
			frame:   NewMentionResolvedFrame("c-3", "sieve://9f2b", target),
			golden:  `{"type":"mention-resolved","correlationId":"c-3","uri":"sieve://9f2b","found":true,"uuid":"9f2b","blockId":"b1","kind":"note","title":"Auth Design"}`,
			legacy: map[string]interface{}{
				"type": "mention-resolved", "correlationId": "c-3", "uri": "sieve://9f2b",
				"found": true, "uuid": "9f2b", "blockId": "b1", "kind": "note", "title": "Auth Design",
			},
		},
		{
			name:    "mention-resolved unresolvable",
			channel: ChannelWorkspace,
			frame:   NewMentionUnresolvedFrame("c-3", "sieve://gone", errors.New("node: address resolves to nothing")),
			golden:  `{"type":"mention-resolved","correlationId":"c-3","uri":"sieve://gone","found":false,"uuid":"","blockId":"","kind":"","title":"","error":"node: address resolves to nothing"}`,
			legacy: map[string]interface{}{
				"type": "mention-resolved", "correlationId": "c-3", "uri": "sieve://gone",
				"found": false, "uuid": "", "blockId": "", "kind": "", "title": "",
				"error": "node: address resolves to nothing",
			},
		},
		{
			name:    "invalidate",
			channel: ChannelWorkspace,
			frame:   NewInvalidateFrame(TopicFolders),
			golden:  `{"type":"invalidate","topic":"folders"}`,
		},
		{
			name:    "jobs-changed",
			channel: ChannelWorkspace,
			frame: NewJobsChangedFrame(JobsSnapshot{
				Active: []domain.JobInfo{{JobID: "j1", Label: "Refining…", SpinTab: true, State: "active", Category: "ai"}},
				Queued: []domain.JobInfo{},
			}),
			golden: `{"type":"jobs-changed","active":[{"jobId":"j1","label":"Refining…","spinTab":true,"state":"active","category":"ai"}],"queued":[]}`,
			// The payload half is JobTracker.broadcastJobs' snapshot verbatim; only
			// the type envelope around it is new.
			legacy: map[string]interface{}{
				"type":   "jobs-changed",
				"active": []domain.JobInfo{{JobID: "j1", Label: "Refining…", SpinTab: true, State: "active", Category: "ai"}},
				"queued": []domain.JobInfo{},
			},
		},
		{
			// An empty snapshot is still two lists: the status bar reads their
			// lengths, so a null would be a crash rather than "no jobs".
			name:    "jobs-changed with nothing running",
			channel: ChannelWorkspace,
			frame:   NewJobsChangedFrame(JobsSnapshot{}),
			golden:  `{"type":"jobs-changed","active":[],"queued":[]}`,
		},
		{
			// A uuid and the kind it was are the whole payload: the client reconciles
			// by identity, and a view listing that kind refetches.
			name:    "container-deleted",
			channel: ChannelWorkspace,
			frame:   NewContainerDeletedFrame("0198f3c1-1b2a-7000-8000-000000000001", "note"),
			golden:  `{"type":"container-deleted","uuid":"0198f3c1-1b2a-7000-8000-000000000001","kind":"note"}`,
		},
		{
			// A container is told whole, by its uuid: its kind, its name and its whole .meta, as strings,
			// what changed about it, and whether a save is owed it. edited is sent when false: a
			// holder replaces what it has, so a missing word would leave it as it was.
			name:    "container-updated",
			channel: ChannelWorkspace,
			frame: NewContainerUpdatedFrame(wireContainer{"0198f3c1-1b2a-7000-8000-000000000001", domain.NotebookKind, "Kitchen extension planning", "Where the units go.",
				map[string]string{"uuid": "0198f3c1-1b2a-7000-8000-000000000001", "summary": "Where the units go.", "note_title": "Kitchen", "note_synced_seq": "5"}}, domain.ChangeMeta, false, false),
			golden: `{"type":"container-updated","uuid":"0198f3c1-1b2a-7000-8000-000000000001","kind":"digital-note",` +
				`"name":"Kitchen extension planning","meta":{"note_synced_seq":"5","note_title":"Kitchen","summary":"Where the units go.",` +
				`"uuid":"0198f3c1-1b2a-7000-8000-000000000001"},"change":"meta","edited":false}`,
		},
		{
			// A container edited and not yet saved says so, and why the frame was sent.
			name:    "container-updated of a container edited",
			channel: ChannelWorkspace,
			frame: NewContainerUpdatedFrame(wireContainer{"0198f3c1-1b2a-7000-8000-000000000003", domain.KindNote, "Plans", "",
				map[string]string{"uuid": "0198f3c1-1b2a-7000-8000-000000000003", "version": "7"}}, domain.ChangeContent, true, false),
			golden: `{"type":"container-updated","uuid":"0198f3c1-1b2a-7000-8000-000000000003","kind":"note","name":"Plans",` +
				`"meta":{"uuid":"0198f3c1-1b2a-7000-8000-000000000003","version":"7"},"change":"content","edited":true}`,
		},
		{
			// A container just made, with no name, is told with an empty name and created.
			name:    "container-updated of a container just made",
			channel: ChannelWorkspace,
			frame: NewContainerUpdatedFrame(wireContainer{"0198f3c1-1b2a-7000-8000-000000000002", domain.ChatKind, "", "",
				map[string]string{"uuid": "0198f3c1-1b2a-7000-8000-000000000002"}}, domain.ChangeMeta, false, true),
			golden: `{"type":"container-updated","uuid":"0198f3c1-1b2a-7000-8000-000000000002","kind":"chat","name":"","meta":{"uuid":"0198f3c1-1b2a-7000-8000-000000000002"},"change":"meta","edited":false,"created":true}`,
		},
		{
			// A session write names the parts it changed; one that changed none says so with an empty list.
			name:    "session-updated",
			channel: ChannelWorkspace,
			frame:   NewSessionUpdatedFrame([]domain.SessionPart{domain.SessionTabs, domain.SessionView}),
			golden:  `{"type":"session-updated","parts":["tabs","view"]}`,
		},
		{
			name:    "session-updated of a write that changed nothing",
			channel: ChannelWorkspace,
			frame:   NewSessionUpdatedFrame(nil),
			golden:  `{"type":"session-updated","parts":[]}`,
		},
		{
			name:    "ink-draw-page",
			channel: ChannelWorkspace,
			frame:   NewInkDrawPageFrame("c-1", "0198f3c1-1b2a-7000-8000-000000000001", "p1", "2ce2e9cf31ae0dfe", "fixed", inkPage),
			golden: `{"type":"ink-draw-page","correlationId":"c-1","container":"0198f3c1-1b2a-7000-8000-000000000001",` +
				`"pageId":"p1","pageKey":"2ce2e9cf31ae0dfe","bounds":"fixed","page":{"note":{"id":"n1","created":"2023-11-14T22:13:20Z",` +
				`"title":"Ideas","pageAspect":0.75,"template":{"id":"ruled","params":{"spacing":0.05}},` +
				`"device":{"id":"d","name":"Note Air 2","model":"ONYX"},"properties":{"type":["diary"]}},"page":{"id":"p1","properties":{}},` +
				`"strokes":[` + inkStrokeJSON + `]}}`,
		},
	}
}

// Every outbound frame must marshal to exactly the bytes pinned here.
func TestOutboundFrames_MarshalToGoldenJSON(t *testing.T) {
	for _, tc := range outboundWireCases() {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.Marshal(tc.frame)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(got) != tc.golden {
				t.Errorf("frame JSON drifted\n got: %s\nwant: %s", got, tc.golden)
			}
		})
	}
}

// Every outbound frame that exists today must carry the same keys and values as
// the map ws_handler.go builds for it.
func TestOutboundFrames_MatchCurrentEmission(t *testing.T) {
	for _, tc := range outboundWireCases() {
		if tc.legacy == nil {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			if got, want := asObject(t, tc.frame), asObject(t, tc.legacy); !reflect.DeepEqual(got, want) {
				t.Errorf("frame is not what the handler emits today\n got: %#v\nwant: %#v", got, want)
			}
		})
	}
}

// A frame that no registry entry claims cannot be routed by the dispatcher, so
// every constructor's output must be registered — on the right channel, with the
// payload type the registry names.
func TestOutboundFrames_AreRegistered(t *testing.T) {
	r := NewRegistry()
	for _, tc := range outboundWireCases() {
		t.Run(tc.name, func(t *testing.T) {
			frameType, _ := asObject(t, tc.frame)["type"].(string)
			if frameType == "" {
				t.Fatalf("frame carries no type word")
			}
			entry, ok := r.Frame(tc.channel, frameType)
			if !ok {
				t.Fatalf("frame %q is not registered on the %s channel", frameType, tc.channel)
			}
			if entry.Direction != Outbound {
				t.Errorf("frame %q is registered as %s", frameType, entry.Direction)
			}
			if got := reflect.TypeOf(tc.frame); entry.Payload != got {
				t.Errorf("registry names payload %v, constructor builds %v", entry.Payload, got)
			}
		})
	}
}

// Inbound frames are pinned by the JSON clients send today: decoding must land
// every field, and must ignore what the server does not read.
func TestInboundFrames_DecodeFromCurrentClientJSON(t *testing.T) {
	markdown := "# edited"
	cases := []struct {
		name string
		raw  string
		into interface{}
		want interface{}
	}{
		{
			name: "doc-update",
			raw:  `{"type":"doc-update","uuid":"doc-1","markdown":"# hi"}`,
			into: &DocUpdateFrame{},
			want: &DocUpdateFrame{Type: TypeDocUpdate, Markdown: "# hi"},
		},
		{
			// A flush is answered by nobody, so an opId a client still sends is
			// simply not read — the frame carries its type word and nothing else.
			name: "flush",
			raw:  `{"type":"flush","uuid":"doc-1","opId":"op-1"}`,
			into: &FlushFrame{},
			want: &FlushFrame{Type: TypeFlush},
		},
		{
			name: "enter-markdown",
			raw:  `{"type":"enter-markdown","uuid":"doc-1","opId":"op-2"}`,
			into: &EnterMarkdownFrame{},
			want: &EnterMarkdownFrame{Type: TypeEnterMarkdown, OpID: "op-2"},
		},
		{
			name: "enter-wysiwyg carrying the buffer",
			raw:  `{"type":"enter-wysiwyg","uuid":"doc-1","markdown":"# edited","opId":"op-3"}`,
			into: &EnterWysiwygFrame{},
			want: &EnterWysiwygFrame{Type: TypeEnterWysiwyg, Markdown: &markdown, OpID: "op-3"},
		},
		{
			// No markdown field at all must stay distinguishable from an empty
			// document — the pointer is the whole point.
			name: "enter-wysiwyg without a buffer",
			raw:  `{"type":"enter-wysiwyg","uuid":"doc-1"}`,
			into: &EnterWysiwygFrame{},
			want: &EnterWysiwygFrame{Type: TypeEnterWysiwyg},
		},
		{
			name: "ink-page",
			raw:  `{"type":"ink-page","opId":"op-7","pageId":"019a0000-0000-7000-8000-000000000011"}`,
			into: &InkPageFrame{},
			want: &InkPageFrame{Type: TypeInkPage, OpID: "op-7", PageID: "019a0000-0000-7000-8000-000000000011"},
		},
		{
			name: "ink-page that takes a kept drawing",
			raw:  `{"type":"ink-page","opId":"op-7","pageId":"019a0000-0000-7000-8000-000000000011","renderer":"2"}`,
			into: &InkPageFrame{},
			want: &InkPageFrame{Type: TypeInkPage, OpID: "op-7", PageID: "019a0000-0000-7000-8000-000000000011", Renderer: "2"},
		},
		{
			name: "ink-keep-drawing",
			raw:  `{"type":"ink-keep-drawing","pageId":"019a0000-0000-7000-8000-000000000011","key":"ab12","drawing":"<svg data-ink-key=\"ab12\" data-ink-renderer=\"2\"></svg>"}`,
			into: &InkKeepDrawingFrame{},
			want: &InkKeepDrawingFrame{Type: TypeInkKeepDrawing, PageID: "019a0000-0000-7000-8000-000000000011", Key: "ab12", Drawing: `<svg data-ink-key="ab12" data-ink-renderer="2"></svg>`},
		},
		{
			name: "ink-page-viewed",
			raw:  `{"type":"ink-page-viewed","pageId":"019a0000-0000-7000-8000-000000000011"}`,
			into: &InkPageViewedFrame{},
			want: &InkPageViewedFrame{Type: TypeInkPageViewed, PageID: "019a0000-0000-7000-8000-000000000011"},
		},
		{
			name: "ink-page-drawn",
			raw:  `{"type":"ink-page-drawn","correlationId":"c-1","png":"iVBORw0KGgo="}`,
			into: &InkPageDrawnFrame{},
			want: &InkPageDrawnFrame{Type: TypeInkPageDrawn, CorrelationID: "c-1", PNG: "iVBORw0KGgo="},
		},
		{
			name: "ink-page-drawn that could not draw",
			raw:  `{"type":"ink-page-drawn","correlationId":"c-1","error":"no 2d canvas context"}`,
			into: &InkPageDrawnFrame{},
			want: &InkPageDrawnFrame{Type: TypeInkPageDrawn, CorrelationID: "c-1", Error: "no 2d canvas context"},
		},
		{
			name: "ink-open-on-tablet",
			raw:  `{"type":"ink-open-on-tablet","opId":"op-7","pageId":"019a0000-0000-7000-8000-000000000002"}`,
			into: &InkOpenOnTabletFrame{},
			want: &InkOpenOnTabletFrame{Type: TypeInkOpenOnTablet, OpID: "op-7", PageID: "019a0000-0000-7000-8000-000000000002"},
		},
		{
			name: "ink-open-on-tablet naming no page",
			raw:  `{"type":"ink-open-on-tablet","opId":"op-7"}`,
			into: &InkOpenOnTabletFrame{},
			want: &InkOpenOnTabletFrame{Type: TypeInkOpenOnTablet, OpID: "op-7"},
		},
		{
			name: "ink-describe",
			raw:  `{"type":"ink-describe","opId":"op-7"}`,
			into: &InkDescribeFrame{},
			want: &InkDescribeFrame{Type: TypeInkDescribe, OpID: "op-7"},
		},
		{
			name: "set-presenting",
			raw:  `{"type":"set-presenting","presenting":true}`,
			into: &SetPresentingFrame{},
			want: &SetPresentingFrame{Type: TypeSetPresenting, Presenting: true},
		},
		{
			name: "retry-block-job",
			raw:  `{"type":"retry-block-job","uuid":"doc-1","id":"b1"}`,
			into: &RetryBlockJobFrame{},
			want: &RetryBlockJobFrame{Type: TypeRetryBlockJob, ID: "b1"},
		},
		{
			// An extract states no position: blockId is both the source and the
			// anchor, and Go resolves where the result lands.
			name: "extract",
			raw:  `{"type":"extract","opId":"op-4","blockId":"b1","targetKind":"code","operation":"transform","entries":[{"mimeType":"text/plain","content":"x = 1"}]}`,
			into: &ExtractFrame{},
			want: &ExtractFrame{
				Type: TypeExtract, OpID: "op-4", BlockID: "b1", TargetKind: "code",
				Operation: block.ActionTransform,
				Entries:   []block.ContentEntry{{MIMEType: "text/plain", Content: "x = 1"}},
			},
		},
		{
			name: "load",
			raw:  `{"type":"load","opId":"op-8"}`,
			into: &LoadFrame{},
			want: &LoadFrame{Type: TypeLoad, OpID: "op-8"},
		},
		{
			name: "smart paste anchored after a block",
			raw:  `{"type":"paste","opId":"op-9","kind":"smart","entries":[{"mimeType":"text/plain","content":"https://x"}],"afterBlockId":"b1"}`,
			into: &PasteFrame{},
			want: &PasteFrame{
				Type: TypePaste, OpID: "op-9", Kind: PasteKindSmart,
				Entries: []block.ContentEntry{{MIMEType: "text/plain", Content: "https://x"}},
				Anchor:  block.Anchor{AfterBlockID: "b1"},
			},
		},
		{
			// No anchor keys at all is the append statement, and it must not decode
			// as the front of the document.
			name: "smart paste with no anchor",
			raw:  `{"type":"paste","opId":"op-9","kind":"smart","entries":[]}`,
			into: &PasteFrame{},
			want: &PasteFrame{
				Type: TypePaste, OpID: "op-9", Kind: PasteKindSmart,
				Entries: []block.ContentEntry{},
			},
		},
		{
			name: "slice paste at the front",
			raw:  `{"type":"paste","opId":"op-9","kind":"slice","slice":[[{"mimeType":"text/plain","content":"a"}]],"atFront":true}`,
			into: &PasteFrame{},
			want: &PasteFrame{
				Type: TypePaste, OpID: "op-9", Kind: PasteKindSlice,
				Slice:  [][]block.ContentEntry{{{MIMEType: "text/plain", Content: "a"}}},
				Anchor: block.Anchor{AtFront: true},
			},
		},
		{
			name: "detect-extractions",
			raw:  `{"type":"detect-extractions","opId":"op-10","sourceKind":"prose","entries":[{"mimeType":"text/plain","content":"x = 1"}]}`,
			into: &DetectExtractionsFrame{},
			want: &DetectExtractionsFrame{
				Type: TypeDetectExtractions, OpID: "op-10", SourceKind: "prose",
				Entries: []block.ContentEntry{{MIMEType: "text/plain", Content: "x = 1"}},
			},
		},
		{
			name: "export",
			raw:  `{"type":"export","opId":"op-11","format":"markdown"}`,
			into: &ExportFrame{},
			want: &ExportFrame{Type: TypeExport, OpID: "op-11", Format: "markdown"},
		},
		{
			name: "export as confluence",
			raw:  `{"type":"export","opId":"op-12","format":"confluence"}`,
			into: &ExportFrame{},
			want: &ExportFrame{Type: TypeExport, OpID: "op-12", Format: "confluence"},
		},
		{
			name: "focus",
			raw:  `{"type":"focus"}`,
			into: &FocusFrame{},
			want: &FocusFrame{Type: TypeFocus},
		},
		{
			name: "session-scroll",
			raw:  `{"type":"session-scroll","id":"doc-1","scroll":240}`,
			into: &SessionScrollFrame{},
			want: &SessionScrollFrame{Type: TypeSessionScroll, ID: "doc-1", Scroll: 240},
		},
		{
			name: "block-op",
			raw:  `{"type":"block-op","opId":"op-5","uuid":"doc-1","op":{"type":"create-block","kind":"prose","attrs":{"content":"probe"},"afterBlockId":"b1"}}`,
			into: &BlockOpFrame{},
			want: &BlockOpFrame{
				Type: TypeBlockOp, OpID: "op-5",
				Op: block.BlockOp{
					Type: "create-block", Kind: "prose",
					Attrs:  map[string]interface{}{"content": "probe"},
					Anchor: block.Anchor{AfterBlockID: "b1"},
				},
			},
		},
		{
			name: "command",
			raw:  `{"type":"command","family":"ai","cmd":"btw","args":{"text":"why?"},"context":{"docUuid":"doc-1"},"attachments":[{"uri":"sieve://9f2b","title":"Auth Design"}],"body":[{"kind":"prose","attrs":{"id":"el-1","content":"the rest of it"}}],"correlationId":"c-1"}`,
			into: &CommandFrame{},
			want: &CommandFrame{
				Type: TypeCommand, Family: "ai", Cmd: "btw",
				Args:          CommandArgs{Text: "why?"},
				CorrelationID: "c-1",
				Context:       json.RawMessage(`{"docUuid":"doc-1"}`),
				Attachments:   []domain.Attachment{{URI: "sieve://9f2b", Title: "Auth Design"}},
				Body: []CommandBlock{{Kind: "prose", Attrs: map[string]interface{}{
					"id": "el-1", "content": "the rest of it",
				}}},
			},
		},
		{
			// A composed message is a LIST OF BLOCKS of any kind, in the order it
			// was written, each carrying whatever its kind owns.
			name: "command with a multi-kind body",
			raw:  `{"type":"command","cmd":"btw","args":{"text":""},"body":[{"kind":"prose","attrs":{"content":"why does this fail?"}},{"kind":"code","attrs":{"language":"go","source":"x := 1"}},{"kind":"reference","attrs":{"uri":"sieve://9f2b","rel":"attach"}}],"correlationId":"c-2"}`,
			into: &CommandFrame{},
			want: &CommandFrame{
				Type: TypeCommand, Cmd: "btw",
				Args:          CommandArgs{Text: ""},
				CorrelationID: "c-2",
				Body: []CommandBlock{
					{Kind: "prose", Attrs: map[string]interface{}{"content": "why does this fail?"}},
					{Kind: "code", Attrs: map[string]interface{}{"language": "go", "source": "x := 1"}},
					{Kind: "reference", Attrs: map[string]interface{}{"uri": "sieve://9f2b", "rel": "attach"}},
				},
			},
		},
		{
			name: "command-cancel",
			raw:  `{"type":"command-cancel","correlationId":"c-1"}`,
			into: &CommandCancelFrame{},
			want: &CommandCancelFrame{Type: TypeCommandCancel, CorrelationID: "c-1"},
		},
		{
			name: "mention-query",
			raw:  `{"type":"mention-query","q":"auth","correlationId":"c-2"}`,
			into: &MentionQueryFrame{},
			want: &MentionQueryFrame{Type: TypeMentionQuery, Q: "auth", CorrelationID: "c-2"},
		},
		{
			name: "draft-paste",
			raw:  `{"type":"draft-paste","correlationId":"c-4","container":"9f2b","native":true}`,
			into: &DraftPasteFrame{},
			want: &DraftPasteFrame{Type: TypeDraftPaste, CorrelationID: "c-4", Container: "9f2b", Native: true},
		},
		{
			name: "mention-resolve",
			raw:  `{"type":"mention-resolve","uri":"sieve://9f2b","correlationId":"c-3"}`,
			into: &MentionResolveFrame{},
			want: &MentionResolveFrame{Type: TypeMentionResolve, URI: "sieve://9f2b", CorrelationID: "c-3"},
		},
		{
			name: "text-replace",
			raw:  `{"type":"text-replace","opId":"op-12","blockId":"b1","locator":"content","quote":"teh","occurrence":1,"grain":"word","start":15,"end":18,"replacement":"the"}`,
			into: &TextReplaceFrame{},
			want: &TextReplaceFrame{
				Type: TypeTextReplace, OpID: "op-12", BlockID: "b1", Locator: "content",
				Quote: "teh", Occurrence: 1, Grain: domain.GrainWord,
				Start: 15, End: 18, Replacement: "the",
			},
		},
		{
			// The framework reads Feature and Enabled and carries the rest. An
			// imperative like replaceAll therefore costs the wire nothing — it is a
			// parameter its own feature interprets, not a verb this contract knows.
			name: "feature-control carries a feature's whole parameter bag, imperatives included",
			raw:  `{"type":"feature-control","feature":"find","enabled":true,"parameters":{"term":"et alon","caseSensitive":true,"replacement":"oin","replaceAll":true}}`,
			into: &FeatureControlFrame{},
			want: &FeatureControlFrame{
				Type: TypeFeatureControl, Feature: domain.FeatureFind, Enabled: true,
				Parameters: map[string]any{
					"term": "et alon", "caseSensitive": true, "replacement": "oin", "replaceAll": true,
				},
			},
		},
		{
			name: "feature-control with nothing to work with omits the bag entirely",
			raw:  `{"type":"feature-control","feature":"spell-check","enabled":false}`,
			into: &FeatureControlFrame{},
			want: &FeatureControlFrame{
				Type: TypeFeatureControl, Feature: domain.FeatureSpellCheck, Enabled: false,
			},
		},
		{
			name: "text-replace at literal grain",
			raw:  `{"type":"text-replace","opId":"op-13","blockId":"b1","locator":"content","quote":"et alon","occurrence":0,"grain":"literal","start":1,"end":8,"replacement":"oin"}`,
			into: &TextReplaceFrame{},
			want: &TextReplaceFrame{
				Type: TypeTextReplace, OpID: "op-13", BlockID: "b1", Locator: "content",
				Quote: "et alon", Occurrence: 0, Grain: domain.GrainLiteral,
				Start: 1, End: 8, Replacement: "oin",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := json.Unmarshal([]byte(tc.raw), tc.into); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if !reflect.DeepEqual(tc.into, tc.want) {
				t.Errorf("decoded frame\n got: %#v\nwant: %#v", tc.into, tc.want)
			}
		})
	}
}

// The wire form and the domain form of one request must name the SAME run. Edit
// is the only mapping between them, so a field it forgets is a field the editor
// resolves the anchor without — and the grain is the one that decides which
// resolution runs at all.
func TestTextReplaceFrame_EditCarriesTheWholeAnchor(t *testing.T) {
	frame := TextReplaceFrame{
		Type: TypeTextReplace, OpID: "op-1", BlockID: "b1", Locator: "content",
		Quote: "V", Occurrence: 0, Grain: domain.GrainLiteral,
		Start: 2, End: 3, Replacement: "R",
	}
	want := domain.TextEdit{
		BlockID: "b1", Locator: "content", Quote: "V", Occurrence: 0,
		Grain: domain.GrainLiteral, Start: 2, End: 3, Replacement: "R",
	}
	if got := frame.Edit(); got != want {
		t.Errorf("Edit() = %+v, want %+v", got, want)
	}
}

// A composed message survives the wire in the order and the shape it was
// written in: one {kind, attrs} entry per block, no entry rewritten, and no
// `body` key at all on a turn that composed none.
func TestCommandFrame_BodyRoundTrips(t *testing.T) {
	golden := `{"type":"command","cmd":"btw","args":{"text":"why?"},"correlationId":"c-1","body":[{"kind":"prose","attrs":{"content":"first"}},{"kind":"code","attrs":{"language":"go","source":"x := 1"}}]}`

	frame := CommandFrame{
		Type: TypeCommand, Cmd: "btw",
		Args:          CommandArgs{Text: "why?"},
		CorrelationID: "c-1",
		Body: []CommandBlock{
			{Kind: "prose", Attrs: map[string]interface{}{"content": "first"}},
			{Kind: "code", Attrs: map[string]interface{}{"language": "go", "source": "x := 1"}},
		},
	}
	encoded, err := json.Marshal(frame)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(encoded) != golden {
		t.Errorf("encoded frame\n got: %s\nwant: %s", encoded, golden)
	}

	var back CommandFrame
	if err := json.Unmarshal(encoded, &back); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !reflect.DeepEqual(back, frame) {
		t.Errorf("round-tripped frame\n got: %#v\nwant: %#v", back, frame)
	}

	bodiless, err := json.Marshal(CommandFrame{Type: TypeCommand, Cmd: "btw", CorrelationID: "c-2"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(bodiless), "body") {
		t.Errorf("a turn that composed no body still sent the key: %s", bodiless)
	}
}

// asObject marshals v and decodes it back, so two frames are compared as JSON
// objects rather than as Go values — key order is not part of the contract.
func asObject(t *testing.T, v interface{}) map[string]interface{} {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var obj map[string]interface{}
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return obj
}
