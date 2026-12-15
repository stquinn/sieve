package requesthandlers

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"reflect"
	"sieve/ident"
	"sieve/sieve"
	"sieve/sieve/domain"
	"sieve/sieve/protocol"
	"sieve/sieve/services"
	"sieve/store"
)

// recordedConn is a workspace connection with no socket behind it: every frame written to it is
// kept as the wire would carry it, decoded from its JSON.
type recordedConn struct {
	*wsConn
	mu     sync.Mutex
	frames []map[string]interface{}
}

func newRecordedConn() *recordedConn {
	r := &recordedConn{}
	r.wsConn = &wsConn{write: r.record}
	return r
}

func (r *recordedConn) record(frame interface{}) {
	encoded, _ := json.Marshal(frame)
	var decoded map[string]interface{}
	_ = json.Unmarshal(encoded, &decoded)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.frames = append(r.frames, decoded)
}

// heard is every frame written to r, in order.
func (r *recordedConn) heard() []map[string]interface{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.frames)
}

// containerSource is a ContainerSource over fixed containers, of which the ones in owing are owed
// a save.
type containerSource struct {
	containers map[string]domain.Container
	owing      []string
}

func (s containerSource) Container(uuid string) (domain.Container, error) {
	if c, ok := s.containers[uuid]; ok {
		return c, nil
	}
	return nil, domain.ErrNotContainer
}

func (s containerSource) OwesSave(uuid string) bool { return slices.Contains(s.owing, uuid) }

func (s containerSource) Owing() []string { return s.owing }

// twoBuffers is a containerSource over two stored buffers, the first of them owed a save, and
// their uuids: edited, then clean.
func twoBuffers(t *testing.T) (containerSource, string, string) {
	t.Helper()
	rig := newContainerRig(t, newTestFileStore(t), 0, nil)
	source := containerSource{containers: map[string]domain.Container{}}
	var uuids []string
	for range 2 {
		doc, err := rig.ds.New(domain.KindBuffer)
		if err != nil {
			t.Fatal(err)
		}
		source.containers[doc.UUID()] = doc
		uuids = append(uuids, doc.UUID())
	}
	source.owing = uuids[:1]
	return source, uuids[0], uuids[1]
}

// A frame sent reaches every connection that joined and has not left, once each.
func TestWorkspaceBroadcast_SendsToEveryConnectionThatJoinedAndHasNotLeft(t *testing.T) {
	b := NewWorkspaceBroadcast(nil, nil)
	stays, leaves, joinsLast := newRecordedConn(), newRecordedConn(), newRecordedConn()
	b.join(stays.wsConn)
	b.join(leaves.wsConn)
	b.join(joinsLast.wsConn)
	b.leave(leaves.wsConn)

	b.Invalidate(protocol.TopicFolders)

	for name, c := range map[string]*recordedConn{"stays": stays, "joinsLast": joinsLast} {
		if heard := c.heard(); len(heard) != 1 || heard[0]["type"] != protocol.TypeInvalidate || heard[0]["topic"] != string(protocol.TopicFolders) {
			t.Errorf("%s heard %v, want the one folders invalidate", name, heard)
		}
	}
	if heard := leaves.heard(); len(heard) != 0 {
		t.Errorf("a connection that left heard %v", heard)
	}
	if got := b.size(); got != 2 {
		t.Errorf("membership = %d, want 2", got)
	}
	if b.newest() != joinsLast.wsConn {
		t.Error("the newest connection is not the one that joined last")
	}
}

// A session write is a session-updated frame naming the parts it changed, and one that showed
// or hid the prompts panel is the prompts topic too.
func TestWorkspaceBroadcast_ASessionWriteNamesTheParts(t *testing.T) {
	for _, tc := range []struct {
		name        string
		change      func(*domain.Session)
		wantParts   []any
		wantPrompts bool
	}{
		{"a scroll position", func(s *domain.Session) { s.Tabs[0].Scroll = 9 }, []any{"view"}, false},
		{"a tab's mode", func(s *domain.Session) { s.Tabs[0].Mode = "markdown" }, []any{"tabs"}, false},
		{"the prompts panel", func(s *domain.Session) { s.ShowPrompts = false }, []any{"panels"}, true},
		{"nothing", func(*domain.Session) {}, []any{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := NewWorkspaceBroadcast(nil, nil)
			c := newRecordedConn()
			b.join(c.wsConn)
			before := domain.Session{ShowPrompts: true, Tabs: []domain.Tab{{ID: "a", Mode: "wysiwyg"}}}
			after := before.Clone()
			tc.change(&after)

			b.SessionChanged(before, after)

			heard := c.heard()
			if len(heard) == 0 || heard[0]["type"] != protocol.TypeSessionUpdated || !reflect.DeepEqual(heard[0]["parts"], tc.wantParts) {
				t.Fatalf("heard %v, want a session-updated frame of parts %v", heard, tc.wantParts)
			}
			if prompts := len(heard) == 2 && heard[1]["topic"] == string(protocol.TopicPrompts); prompts != tc.wantPrompts || len(heard) > 2 {
				t.Errorf("heard %v, want the prompts topic: %v", heard, tc.wantPrompts)
			}
		})
	}
}

// A container-updated frame says what the container is now: its whole .meta, what changed,
// whether a save is owed it and whether the write made it. A uuid naming no container, or a
// broadcast reading none, sends nothing.
func TestWorkspaceBroadcast_AContainerFrameSaysWhatTheContainerIsNow(t *testing.T) {
	source, edited, clean := twoBuffers(t)
	for _, tc := range []struct {
		name        string
		source      ContainerSource
		uuid        string
		change      domain.ContainerChange
		created     bool
		want        bool
		wantEdited  bool
		wantCreated bool
	}{
		{name: "a container owed a save", source: source, uuid: edited, change: domain.ChangeContent, want: true, wantEdited: true},
		{name: "a container just made", source: source, uuid: clean, change: domain.ChangeMeta, created: true, want: true, wantCreated: true},
		{name: "a uuid naming no container", source: source, uuid: ident.New(), change: domain.ChangeMeta},
		{name: "no containers read", uuid: edited, change: domain.ChangeContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := NewWorkspaceBroadcast(nil, tc.source)
			c := newRecordedConn()
			b.join(c.wsConn)

			b.ContainerUpdated(tc.uuid, tc.change, tc.created)

			heard := c.heard()
			if !tc.want {
				if len(heard) != 0 {
					t.Errorf("heard %v, want nothing", heard)
				}
				return
			}
			if len(heard) != 1 {
				t.Fatalf("heard %v, want one frame", heard)
			}
			frame := heard[0]
			meta, _ := frame["meta"].(map[string]interface{})
			if frame["type"] != protocol.TypeContainerUpdated || frame["uuid"] != tc.uuid || frame["change"] != string(tc.change) || meta["uuid"] != tc.uuid {
				t.Errorf("heard %v, want %s's %s with its whole .meta", frame, tc.uuid, tc.change)
			}
			if frame["edited"] != tc.wantEdited {
				t.Errorf("edited = %v, want %v", frame["edited"], tc.wantEdited)
			}
			if created := frame["created"] == true; created != tc.wantCreated {
				t.Errorf("created = %v, want %v", frame["created"], tc.wantCreated)
			}
		})
	}
}

// A connection told what is edited hears one content frame, edited, for each container a save is
// owed, and nothing of the rest.
func TestWorkspaceBroadcast_TellsAConnectionWhatIsEdited(t *testing.T) {
	source, edited, _ := twoBuffers(t)
	c := newRecordedConn()

	NewWorkspaceBroadcast(nil, source).tellEdited(c.write)

	heard := c.heard()
	if len(heard) != 1 || heard[0]["uuid"] != edited || heard[0]["change"] != string(domain.ChangeContent) || heard[0]["edited"] != true {
		t.Errorf("heard %v, want the one edited container told as edited content", heard)
	}
}

// What the store read off the disk that is no container's write is told as its topic, once a
// burst: a folder's change as folders, an asset's as assets; a container's part is told by
// Containers, not here.
func TestWorkspaceBroadcast_ALibraryChangeIsToldAsItsTopic(t *testing.T) {
	b := NewWorkspaceBroadcast(nil, nil)
	c := newRecordedConn()
	b.join(c.wsConn)

	b.LibraryChanged([]store.Change{{Part: store.ChangedFolder}, {UUID: ident.New(), Part: store.ChangedAsset},
		{Part: store.ChangedFolder}, {UUID: ident.New(), Part: store.ChangedMeta}})

	var topics []string
	for _, frame := range c.heard() {
		topics = append(topics, fmt.Sprint(frame["type"], " ", frame["topic"]))
	}
	if want := []string{"invalidate folders", "invalidate assets"}; !slices.Equal(topics, want) {
		t.Errorf("heard %q, want %q", topics, want)
	}
}

// A broadcast reaches EVERY connected workspace socket — the app window and any
// dev-server tab beside it — and no document socket, which speaks a different
// vocabulary and would refuse the word anyway.
func TestWorkspaceBroadcast_ReachesEveryWorkspaceSocketOnly(t *testing.T) {
	srv, _, h, uuid := newWsTestServer(t)

	workspaces := []*websocket.Conn{}
	for i := 0; i < 3; i++ {
		c := dialWorkspaceWS(t, srv)
		defer c.Close()
		workspaces = append(workspaces, c)
	}
	doc := dialWS(t, srv, uuid)
	defer doc.Close()

	h.broadcast.Invalidate(protocol.TopicFolders)

	for i, c := range workspaces {
		got := readUntil(t, c, protocol.TypeInvalidate, 2*time.Second)
		if got["topic"] != string(protocol.TopicFolders) {
			t.Errorf("workspace socket %d got topic %v, want folders", i, got["topic"])
		}
	}
	if heard := ofType(pingBarrier(t, doc), protocol.TypeInvalidate); len(heard) != 0 {
		t.Errorf("a document socket heard %v", heard)
	}
}

// A write to a stored container reaches a workspace socket as the frame its service tells.
func TestWorkspaceBroadcast_AContainerWriteReachesTheWorkspace(t *testing.T) {
	srv, sp := newItemServer(t)
	uuid := newSavedNote(t, sp)
	workspace := dialWorkspaceWS(t, srv)
	defer workspace.Close()

	editBuffer(t, sp, uuid, "kitchen units")

	frame := readUntilContainer(t, workspace, uuid)
	if frame["change"] != string(domain.ChangeContent) || frame["kind"] != string(domain.KindBuffer) || frame["edited"] != true {
		t.Errorf("heard %v, want the buffer's content, edited", frame)
	}
}

// readUntilContainer reads c until a container-updated frame of container uuid arrives, and
// answers it.
func readUntilContainer(t *testing.T, c *websocket.Conn, uuid string) map[string]interface{} {
	t.Helper()
	for {
		if frame := readUntil(t, c, protocol.TypeContainerUpdated, frameWait); frame["uuid"] == uuid {
			return frame
		}
	}
}

// editBuffer opens document uuid and sets its content to body, as a person's edit does, saving
// nothing.
func editBuffer(t *testing.T, sp *sieve.ServiceProvider, uuid, body string) {
	t.Helper()
	if err := sp.Editor.Open(uuid); err != nil {
		t.Fatal(err)
	}
	sp.Editor.UpdateMarkdown(uuid, body)
}

// A socket that connects is told which containers are edited, since it heard none of the frames
// that said so, before it is answered anything.
func TestWorkspaceBroadcast_ASocketThatConnectsIsToldWhatIsEdited(t *testing.T) {
	srv, sp := newItemServer(t)
	edited := newSavedNote(t, sp)
	first := dialWorkspaceWS(t, srv)
	defer first.Close()
	editBuffer(t, sp, edited, "kitchen units")
	readUntilContainer(t, first, edited)

	connected := dialWorkspaceWS(t, srv)
	defer connected.Close()
	told := ofType(pingBarrier(t, connected), protocol.TypeContainerUpdated)
	if len(told) != 1 || told[0]["uuid"] != edited || told[0]["edited"] != true {
		t.Errorf("a socket that connected was told %v, want the one edited buffer", told)
	}
}

// A save is told at the version it wrote, as owing nothing: what a client waiting for its save to
// land compares with the version it knew.
func TestWorkspaceBroadcast_ASaveIsToldAtTheVersionItWrote(t *testing.T) {
	srv, sp := newItemServer(t)
	uuid := newSavedNote(t, sp)
	if err := sp.Editor.Open(uuid); err != nil {
		t.Fatal(err)
	}
	before, err := sp.Documents.LoadByUUID(uuid)
	if err != nil {
		t.Fatal(err)
	}
	workspace := dialWorkspaceWS(t, srv)
	defer workspace.Close()
	editBuffer(t, sp, uuid, "kitchen units")
	if err := sp.Editor.Flush(uuid); err != nil {
		t.Fatal(err)
	}
	after, err := sp.Documents.LoadByUUID(uuid)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version() <= before.Version() {
		t.Fatalf("the save moved the version from %d to %d", before.Version(), after.Version())
	}

	frame := readUntilSaved(t, workspace, uuid, frameWait)
	meta, _ := frame["meta"].(map[string]interface{})
	if got, want := meta["version"], strconv.Itoa(after.Version()); got != want || frame["edited"] != false {
		t.Errorf("the save was told at version %v, edited %v; want %q, false", got, frame["edited"], want)
	}
}

// A socket that dies leaves the fan-out set, and its departure costs the
// survivors nothing: a broadcast after it must still reach them.
func TestWorkspaceBroadcast_ADeadSocketLeavesTheSurvivorsAlone(t *testing.T) {
	srv, _, h, _ := newWsTestServer(t)

	dying := dialWorkspaceWS(t, srv)
	survivor := dialWorkspaceWS(t, srv)
	defer survivor.Close()

	if got, want := h.broadcast.size(), 2; got != want {
		t.Fatalf("fan-out membership before the close = %d, want %d", got, want)
	}

	closeAndSettle(dying)
	// Pin that leave() actually ran and shrank the set — without this, a
	// no-op leave() would still pass the read below on the survivor alone.
	if got, want := h.broadcast.size(), 1; got != want {
		t.Fatalf("fan-out membership after the dead socket settled = %d, want %d (leave() did not remove it)", got, want)
	}
	h.broadcast.Invalidate(protocol.TopicLibrary)

	got := readUntil(t, survivor, protocol.TypeInvalidate, 2*time.Second)
	if got["topic"] != string(protocol.TopicLibrary) {
		t.Errorf("survivor got topic %v, want library", got["topic"])
	}
}

// Nothing polls for the job snapshot, so a workspace socket is handed one the
// moment it connects — otherwise a client that connected after the last job
// event would show an empty status bar until the next one.
func TestWorkspaceConnect_PushesTheCurrentJobsSnapshot(t *testing.T) {
	tracker := services.NewJobTracker()
	tracker.Enqueue(domain.JobInfo{JobID: "j-queued", Label: "Waiting…", Category: "ai"})
	tracker.Enqueue(domain.JobInfo{JobID: "j-active", Label: "Refining…", Category: "ai"})
	tracker.Activate("j-active")
	srv, _, _, _ := newWsTestServerWithJobs(t, 0, tracker)

	c := dialWorkspaceWSRaw(t, srv)
	defer c.Close()

	first := readFrame(t, c, 2*time.Second)
	if first["type"] != protocol.TypeJobsChanged {
		t.Fatalf("first frame on a fresh workspace socket = %v, want jobs-changed", first["type"])
	}
	active, _ := first["active"].([]interface{})
	queued, _ := first["queued"].([]interface{})
	if len(active) != 1 || len(queued) != 1 {
		t.Fatalf("snapshot = %v active, %v queued; want one of each", active, queued)
	}
	if job, _ := active[0].(map[string]interface{}); job["jobId"] != "j-active" {
		t.Errorf("active job = %v, want j-active", active[0])
	}
}

// The tracker's notification is the whole seam: it keeps the state, the wire
// composes the frame. Every workspace socket hears the result.
func TestJobsChanged_BroadcastsTheSnapshotOnEveryTransition(t *testing.T) {
	tracker := services.NewJobTracker()
	srv, _, h, _ := newWsTestServerWithJobs(t, 0, tracker)
	tracker.Notify = h.broadcast.PushJobs

	c := dialWorkspaceWS(t, srv)
	defer c.Close()

	tracker.Enqueue(domain.JobInfo{JobID: "j1", Label: "Refining…", Category: "ai"})

	got := readUntil(t, c, protocol.TypeJobsChanged, 2*time.Second)
	queued, _ := got["queued"].([]interface{})
	if len(queued) != 1 {
		t.Fatalf("queued = %v, want the one job just enqueued", got["queued"])
	}
}

// A load answer carries the container's whole .meta, for every kind of container stored, and is
// followed by the container as stored, told to the workspace; an answer for a uuid naming nothing
// stored carries none and is followed by nothing.
func TestWS_Load_AnAnswerCarriesTheMetaAndIsFollowedByTheContainerAsStored(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(t *testing.T, sp *sieve.ServiceProvider) string
		// key is a key of the container's .meta beside its uuid, and value its value; "" for no container.
		key, value string
	}{
		{"a notebook", func(t *testing.T, sp *sieve.ServiceProvider) string { return newNotebookOnWire(t, sp).UUID() }, "note_title", "Ideas"},
		{"a buffer", func(t *testing.T, sp *sieve.ServiceProvider) string {
			doc, err := sp.Documents.New(domain.KindBuffer)
			if err != nil {
				t.Fatal(err)
			}
			return doc.UUID()
		}, "type", "document"},
		{"a chat", func(t *testing.T, sp *sieve.ServiceProvider) string {
			chat, err := sp.Chats.Rename(newChat(t, sp.Chats).UUID(), "Planning")
			if err != nil {
				t.Fatal(err)
			}
			return chat.UUID()
		}, "display_name", "Planning"},
		{"nothing", func(*testing.T, *sieve.ServiceProvider) string { return ident.New() }, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, sp, _, _ := newWsTestServer(t)
			uuid := tc.make(t, sp)
			workspace := dialWorkspaceWS(t, srv)
			defer workspace.Close()
			doc := dialWS(t, srv, uuid)
			defer closeAndSettle(doc)

			send(t, doc, `{"type":"load","opId":"op-load"}`)
			answer := readUntil(t, doc, protocol.TypeLoadContent, 2*time.Second)
			meta, carried := answer["meta"].(map[string]interface{})
			if tc.key == "" {
				if carried {
					t.Errorf("an answer for nothing carries meta %v", meta)
				}
				pingBarrier(t, doc) // the load has been handled whole
				if told := ofType(pingBarrier(t, workspace), protocol.TypeContainerUpdated); len(told) != 0 {
					t.Errorf("an answer for nothing was followed by %v", told)
				}
				return
			}
			if meta["uuid"] != uuid || meta[tc.key] != tc.value {
				t.Errorf("the answer's meta = %v, want its uuid and %s %q", meta, tc.key, tc.value)
			}
			frame := readUntil(t, workspace, protocol.TypeContainerUpdated, 2*time.Second)
			if told, _ := frame["meta"].(map[string]interface{}); frame["uuid"] != uuid || told[tc.key] != tc.value {
				t.Errorf("container-updated = %v, want %s with its meta", frame, uuid)
			}
		})
	}
}
