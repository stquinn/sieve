package protocol

import (
	"encoding/json"
	"reflect"
	"testing"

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
