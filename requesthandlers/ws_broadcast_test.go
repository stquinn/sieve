package requesthandlers

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"sieve/sieve"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/ink"
	"sieve/sieve/protocol"
	"sieve/sieve/services"
)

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

	h.broadcast.Invalidate(protocol.TopicNotes)

	for i, c := range workspaces {
		got := readUntil(t, c, protocol.TypeInvalidate, 2*time.Second)
		if got["topic"] != string(protocol.TopicNotes) {
			t.Errorf("workspace socket %d got topic %v, want notes", i, got["topic"])
		}
	}
	expectNoMessage(t, doc, protocol.TypeInvalidate, 300*time.Millisecond)
}

// What a container is reaches every workspace socket as container-updated, whole and read from
// the store, whatever changed it: a chat named, a notebook renamed while open and while closed, a
// notebook's own facts changing while open, a document renamed, a buffer filed. A socket holding
// the container open is not told it on its document channel. A chat's name is also on the Chats
// item and the Meta panel, so the chats and session topics follow it.
func TestWorkspaceBroadcast_AContainerChangedIsToldWhole(t *testing.T) {
	type rig struct {
		t   *testing.T
		srv *httptest.Server
		sp  *sieve.ServiceProvider
		h   *WsHandler
	}
	notebook := func(r rig) string { return newNotebookOnWire(r.t, r.sp).UUID() }
	buffer := func(r rig) string {
		doc, err := r.sp.Documents.New()
		if err != nil {
			r.t.Fatal(err)
		}
		return doc.UUID()
	}
	for _, tc := range []struct {
		name string
		make func(r rig) string
		open bool
		// change changes container uuid as the app does.
		change func(r rig, uuid string)
		want   map[string]interface{}
		attrs  map[string]interface{}
		topics []protocol.Topic
	}{
		{
			name: "a chat named",
			make: func(r rig) string {
				chat, err := r.sp.Chats.Create("")
				if err != nil {
					r.t.Fatal(err)
				}
				return chat.UUID()
			},
			change: func(r rig, uuid string) {
				namer := editor.NewChatNamer(r.sp.Chats, &stubChatDescriber{tier: domain.TierSmart}, services.NewJobEngine(nil, 1, nil), nil, r.sp.State, r.sp.Editor)
				if err := namer.Rename(uuid, "Parser errors"); err != nil {
					r.t.Fatal(err)
				}
			},
			want:   map[string]interface{}{"kind": domain.ChatKind, "name": "Parser errors"},
			topics: []protocol.Topic{protocol.TopicChats, protocol.TopicSession},
		},
		{
			name: "a notebook renamed while open", make: notebook, open: true,
			change: func(r rig, uuid string) {
				if _, err := r.sp.Notebooks.Rename(uuid, "Kitchen"); err != nil {
					r.t.Fatal(err)
				}
			},
			want:  map[string]interface{}{"kind": domain.NotebookKind, "name": "Kitchen"},
			attrs: map[string]interface{}{"title": "Ideas"},
		},
		{
			name: "a notebook renamed while closed", make: notebook,
			change: func(r rig, uuid string) {
				svc := ink.NewInkService(r.sp.State, r.sp.Notebooks, ink.NewNoteStaging(r.t.TempDir()), nil, holdingRadio{}, r.h.broadcast)
				r.t.Cleanup(svc.Stop)
				if err := svc.Rename(uuid, "Kitchen"); err != nil {
					r.t.Fatal(err)
				}
			},
			want:  map[string]interface{}{"kind": domain.NotebookKind, "name": "Kitchen"},
			attrs: map[string]interface{}{"title": "Ideas"},
		},
		{
			name: "a notebook's own facts changing while open", make: notebook, open: true,
			change: func(r rig, uuid string) {
				if _, err := r.sp.Notebooks.Update(uuid, func(nb *domain.Notebook) {
					facts := nb.Facts()
					facts["note_synced_seq"] = 5
					nb.Rebuild(facts, nb.Entries())
				}); err != nil {
					r.t.Fatal(err)
				}
			},
			want:  map[string]interface{}{"kind": domain.NotebookKind, "name": "Ideas"},
			attrs: map[string]interface{}{"title": "Ideas", "note_synced_seq": float64(5)},
		},
		{
			name: "a document renamed", make: buffer, open: true,
			change: func(r rig, uuid string) {
				tmpl, err := NewTemplates(os.DirFS(".."))
				if err != nil {
					r.t.Fatal(err)
				}
				router := chi.NewRouter()
				(&NoteHandler{ServiceProvider: r.sp, Tmpl: tmpl, EmitContainerUpdated: r.h.broadcast.ContainerUpdated}).RegisterPaths(router)
				views := httptest.NewServer(router)
				defer views.Close()
				if status, body := do(r.t, http.MethodPatch, views.URL+"/api/note/"+uuid, "application/json", `{"name":"Plans"}`); status != http.StatusOK {
					r.t.Fatalf("rename: %d %s", status, body)
				}
			},
			want: map[string]interface{}{"kind": string(domain.KindBuffer), "name": "Plans"},
		},
		{
			name: "a buffer filed", make: buffer,
			change: func(r rig, uuid string) {
				doc, err := r.sp.Documents.LoadByUUID(uuid)
				if err != nil {
					r.t.Fatal(err)
				}
				summary := "Where the units go."
				doc.Meta().SetDisplayName("Kitchen")
				doc.Meta().SetSummary(&summary)
				if doc, err = r.sp.Documents.SaveMeta(doc); err != nil {
					r.t.Fatal(err)
				}
				if _, err := r.sp.Documents.File(doc); err != nil {
					r.t.Fatal(err)
				}
				r.h.broadcast.ContainerUpdated(uuid)
			},
			want: map[string]interface{}{"kind": string(domain.KindNote), "name": "Kitchen", "summary": "Where the units go."},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, sp, h, _ := newWsTestServer(t)
			r := rig{t: t, srv: srv, sp: sp, h: h}
			uuid := tc.make(r)
			var doc *websocket.Conn
			if tc.open {
				doc = dialWS(t, srv, uuid)
				defer closeAndSettle(doc)
				send(t, doc, `{"type":"load","opId":"op-load"}`)
				readUntil(t, doc, protocol.TypeLoadContent, 2*time.Second)
			}
			workspace := dialWorkspaceWS(t, srv)
			defer workspace.Close()

			tc.change(r, uuid)
			frame := readUntil(t, workspace, protocol.TypeContainerUpdated, 2*time.Second)
			attrs, _ := frame["attrs"].(map[string]interface{})
			delete(frame, "attrs")
			want := map[string]interface{}{"type": protocol.TypeContainerUpdated, "uuid": uuid}
			maps.Copy(want, tc.want)
			if !reflect.DeepEqual(frame, want) {
				t.Errorf("container-updated = %v, want %v", frame, want)
			}
			for key, value := range tc.attrs {
				if attrs[key] != value {
					t.Errorf("attrs[%s] = %v, want %v", key, attrs[key], value)
				}
			}
			if tc.attrs == nil && attrs != nil {
				t.Errorf("attrs = %v, want none", attrs)
			}
			if len(tc.topics) > 0 {
				readInvalidations(t, workspace, tc.topics...)
			}
			if doc != nil {
				expectNoMessage(t, doc, `"`+protocol.TypeContainerUpdated+`"`, 300*time.Millisecond)
			}
		})
	}
}

// A question asked of a chat raises the chats topic alone: the Chats item orders
// and stamps chats by their last question, and a tab shows neither.
func TestWorkspaceBroadcast_AChatAskedRaisesTheChatsTopic(t *testing.T) {
	srv, _, h, _ := newWsTestServer(t)
	c := dialWorkspaceWS(t, srv)
	defer c.Close()
	h.broadcast.ChatAsked("a-chat")
	readInvalidations(t, c, protocol.TopicChats)
	expectNoMessage(t, c, protocol.TypeInvalidate, 300*time.Millisecond)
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

// A load answer that carries a container's own attrs is followed by the container
// as stored, told to the workspace; one that carries none is followed by nothing.
func TestWS_Load_AnAnswerWithItsOwnAttrsIsFollowedByTheContainerAsStored(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(t *testing.T, sp *sieve.ServiceProvider) string
		told bool
	}{
		{"a notebook", func(t *testing.T, sp *sieve.ServiceProvider) string { return newNotebookOnWire(t, sp).UUID() }, true},
		{"a buffer", func(t *testing.T, sp *sieve.ServiceProvider) string {
			doc, err := sp.Documents.New()
			if err != nil {
				t.Fatal(err)
			}
			return doc.UUID()
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, sp, _, _ := newWsTestServer(t)
			uuid := tc.make(t, sp)
			workspace := dialWorkspaceWS(t, srv)
			defer workspace.Close()
			doc := dialWS(t, srv, uuid)
			defer closeAndSettle(doc)

			send(t, doc, `{"type":"load","opId":"op-load"}`)
			readUntil(t, doc, protocol.TypeLoadContent, 2*time.Second)
			if !tc.told {
				expectNoMessage(t, workspace, `"`+protocol.TypeContainerUpdated+`"`, 300*time.Millisecond)
				return
			}
			if frame := readUntil(t, workspace, protocol.TypeContainerUpdated, 2*time.Second); frame["uuid"] != uuid {
				t.Errorf("container-updated names %v, want %s", frame["uuid"], uuid)
			}
		})
	}
}
