package protocol

import (
	"encoding/json"
	"errors"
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
	candidates := []domain.Candidate{{URI: "sieve://9f2b", Title: "Auth Design", Kind: "note", Detail: "design/"}}
	target := domain.OpenTarget{URI: "sieve://9f2b", UUID: "9f2b", BlockID: "b1", Kind: "note", Title: "Auth Design"}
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

	return []wireCase{
		{
			name:    "pong",
			channel: ChannelWorkspace,
			frame:   NewPongFrame(),
			golden:  `{"type":"pong"}`,
			legacy:  map[string]string{"type": "pong"},
		},
		{
			name:    "error",
			channel: ChannelWorkspace,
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
	cases := []struct {
		name string
		raw  string
		into interface{}
		want interface{}
	}{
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
			name: "session-scroll",
			raw:  `{"type":"session-scroll","id":"doc-1","scroll":240}`,
			into: &SessionScrollFrame{},
			want: &SessionScrollFrame{Type: TypeSessionScroll, ID: "doc-1", Scroll: 240},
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
