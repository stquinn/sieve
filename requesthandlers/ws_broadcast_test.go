package requesthandlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"sieve/ident"
	"sieve/sieve"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/ink"
	"sieve/sieve/protocol"
	"sieve/sieve/services"
	"sieve/store"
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

	h.broadcast.Invalidate(protocol.TopicFolders)

	for i, c := range workspaces {
		got := readUntil(t, c, protocol.TypeInvalidate, 2*time.Second)
		if got["topic"] != string(protocol.TopicFolders) {
			t.Errorf("workspace socket %d got topic %v, want folders", i, got["topic"])
		}
	}
	expectNoMessage(t, doc, protocol.TypeInvalidate, 300*time.Millisecond)
}

// wsWriteRig is what a case of the container-write table works over: the item server, which mounts
// the app's handlers, and its services, told to the workspace as the composition root tells it.
type wsWriteRig struct {
	t   *testing.T
	srv *httptest.Server
	sp  *sieve.ServiceProvider
}

// do sends one request to the item server and fails the case unless it answers want.
func (r wsWriteRig) do(method, path, contentType, body string, want int) {
	r.t.Helper()
	if status, answer := do(r.t, method, r.srv.URL+path, contentType, body); status != want {
		r.t.Fatalf("%s %s: %d %s", method, path, status, answer)
	}
}

// edit opens document uuid and sets its content to each of bodies in turn, as a person's
// edits do, saving none.
func (r wsWriteRig) edit(uuid string, bodies ...string) {
	r.t.Helper()
	if err := r.sp.Editor.Open(uuid); err != nil {
		r.t.Fatal(err)
	}
	for _, body := range bodies {
		r.sp.Editor.UpdateMarkdown(uuid, body)
	}
}

// dial is one more workspace socket, closed with the test.
func (r wsWriteRig) dial() *websocket.Conn {
	r.t.Helper()
	c := dialWorkspaceWS(r.t, r.srv)
	r.t.Cleanup(func() { c.Close() })
	return c
}

// connecting is one more workspace socket as its dial leaves it, closed with the test: what the
// server tells a socket as it connects is still to be read from it.
func (r wsWriteRig) connecting() *websocket.Conn {
	r.t.Helper()
	c := dialWorkspaceWSRaw(r.t, r.srv)
	r.t.Cleanup(func() { c.Close() })
	return c
}

// buffer is a new buffer, saved once.
func (r wsWriteRig) buffer() []string { return []string{newSavedNote(r.t, r.sp)} }

// note is a new buffer, saved once and filed into a note.
func (r wsWriteRig) note() []string {
	r.t.Helper()
	doc, err := r.sp.Documents.File(newSavedNote(r.t, r.sp))
	if err != nil {
		r.t.Fatal(err)
	}
	return []string{doc.UUID()}
}

// chat is a new chat holding exchanges.
func (r wsWriteRig) chat(exchanges ...domain.SieveBlock) []string {
	r.t.Helper()
	chat, err := r.sp.Chats.Create("")
	if err != nil {
		r.t.Fatal(err)
	}
	if len(exchanges) > 0 {
		chat.SetExchanges(exchanges)
		if chat, err = r.sp.Chats.Save(chat); err != nil {
			r.t.Fatal(err)
		}
	}
	return []string{chat.UUID()}
}

// notebook is a new notebook titled Ideas holding no page, as a replica makes one.
func (r wsWriteRig) notebook() []string {
	r.t.Helper()
	nb, err := r.sp.Notebooks.Create(func(string) map[string]string { return domain.NotebookFacts{Title: "Ideas"}.Meta() })
	if err != nil {
		r.t.Fatal(err)
	}
	return []string{nb.UUID()}
}

// updateNotebook applies edit to notebook uuid as a replica's save does.
func (r wsWriteRig) updateNotebook(uuid string, edit func(*domain.Notebook)) {
	r.t.Helper()
	if _, err := r.sp.Notebooks.Update(uuid, edit); err != nil {
		r.t.Fatal(err)
	}
}

// heard reads workspace until want frames naming one of uuids have arrived and it has then been
// quiet a while, and answers each such frame as one line: "deleted {kind}", or for an update
// what changed and the kind, "content|state|meta|location {kind}", with " edited" while a save
// is owed the container and " created" after an update that made it; and the topic of every
// invalidate heard.
func (r wsWriteRig) heard(workspace *websocket.Conn, uuids []string, want int) (frames, topics []string) {
	r.t.Helper()
	of := map[string]bool{}
	for _, uuid := range uuids {
		of[uuid] = true
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if len(frames) >= want {
			deadline = time.Now().Add(300 * time.Millisecond)
		}
		_ = workspace.SetReadDeadline(deadline)
		_, raw, err := workspace.ReadMessage()
		if err != nil {
			return frames, topics
		}
		var frame map[string]interface{}
		if json.Unmarshal(raw, &frame) != nil {
			continue
		}
		if frame["type"] == protocol.TypeInvalidate {
			topics = append(topics, fmt.Sprint(frame["topic"]))
			continue
		}
		if !of[fmt.Sprint(frame["uuid"])] {
			continue
		}
		switch frame["type"] {
		case protocol.TypeContainerDeleted:
			frames = append(frames, "deleted "+fmt.Sprint(frame["kind"]))
		case protocol.TypeContainerUpdated:
			line := fmt.Sprint(frame["change"], " ", frame["kind"])
			edited, told := frame["edited"].(bool)
			if !told {
				r.t.Errorf("container-updated %v does not say whether the container is edited", frame)
			}
			if edited {
				line += " edited"
			}
			if frame["created"] == true {
				line += " created"
			}
			if meta, _ := frame["meta"].(map[string]interface{}); meta["uuid"] != frame["uuid"] {
				r.t.Errorf("container-updated carries meta %v, want the container's whole .meta", meta)
			}
			frames = append(frames, line)
		}
	}
}

// Every change to a stored container, of every kind, reaches every workspace socket as the
// frames told at the change and as nothing else: an edit not yet saved is its content, edited;
// content reaching disk, or a save owed that found nothing to write, is its state; a .meta
// written or a container made is its meta; one filed or moved is its location; a container gone
// is deleted; and a write that changes nothing of a container that owed none is nothing. No
// write raises an invalidate of a topic but the ones it names; no container's write raises
// notes, chats, ink or intent.
func TestWorkspaceBroadcast_EveryContainerWriteIsToldByItsFrames(t *testing.T) {
	block.RegisterProcessor(processors.NewAIBlockProcessor(block.BlockServices{}))
	block.RegisterProcessor(ink.NewInkPageKind())
	page := domain.SieveBlock{ID: notebookPageOnWire, Kind: domain.PageKind, Attrs: map[string]interface{}{"id": notebookPageOnWire, "bounds": "fixed"}}
	for _, tc := range []struct {
		name string
		// made is what exists before the socket dials, the containers the case watches.
		made func(r wsWriteRig) []string
		// write writes as the app does and answers the containers to watch, made's when nil.
		write  func(r wsWriteRig, uuids []string) []string
		want   []string
		topics []string
	}{
		{name: "a document created", write: func(r wsWriteRig, _ []string) []string {
			r.do(http.MethodPost, "/api/note", "", "", http.StatusOK)
			tabs := r.sp.State.LoadSession().Tabs
			return []string{tabs[len(tabs)-1].ID}
		}, want: []string{"meta buffer created"}},
		{name: "a document edited", made: wsWriteRig.buffer, write: func(r wsWriteRig, uuids []string) []string {
			r.edit(uuids[0], "kitchen units", "kitchen units and worktops")
			return nil
		}, want: []string{"content buffer edited"}},
		{name: "a document saved", made: wsWriteRig.buffer, write: func(r wsWriteRig, uuids []string) []string {
			r.edit(uuids[0], "kitchen units")
			r.heard(r.connecting(), uuids, 1)
			if err := r.sp.Editor.Flush(uuids[0]); err != nil {
				r.t.Fatal(err)
			}
			return nil
		}, want: []string{"content buffer edited", "state buffer"}},
		{name: "a document edited back to what is stored, and saved", made: wsWriteRig.buffer, write: func(r wsWriteRig, uuids []string) []string {
			r.edit(uuids[0])
			doc, err := r.sp.Documents.LoadByUUID(uuids[0])
			if err != nil {
				r.t.Fatal(err)
			}
			r.edit(uuids[0], "kitchen units")
			r.heard(r.connecting(), uuids, 1)
			// The frame says what holds when it is sent: let the edit be told
			// before it is taken back.
			time.Sleep(100 * time.Millisecond)
			r.edit(uuids[0], string(doc.Body()))
			if err := r.sp.Editor.Flush(uuids[0]); err != nil {
				r.t.Fatal(err)
			}
			return nil
		}, want: []string{"content buffer edited", "content buffer"}},
		{name: "a document flushed that owes no save", made: wsWriteRig.buffer, write: func(r wsWriteRig, uuids []string) []string {
			if err := r.sp.Editor.Open(uuids[0]); err != nil {
				r.t.Fatal(err)
			}
			if err := r.sp.Editor.Flush(uuids[0]); err != nil {
				r.t.Fatal(err)
			}
			return nil
		}},
		{name: "a document saved that changed nothing", made: wsWriteRig.buffer, write: func(r wsWriteRig, uuids []string) []string {
			doc, err := r.sp.Documents.LoadByUUID(uuids[0])
			if err != nil {
				r.t.Fatal(err)
			}
			if _, err := r.sp.Documents.Save(doc); err != nil {
				r.t.Fatal(err)
			}
			return nil
		}},
		{name: "a document renamed", made: wsWriteRig.buffer, write: func(r wsWriteRig, uuids []string) []string {
			r.do(http.MethodPatch, "/api/note/"+uuids[0], "application/json", `{"name":"Plans"}`, http.StatusOK)
			return nil
		}, want: []string{"meta buffer"}},
		{name: "its intent set", made: wsWriteRig.buffer, write: func(r wsWriteRig, uuids []string) []string {
			r.do(http.MethodPost, "/api/sidebar/intent?id="+uuids[0]+"&value=keep", "", "", http.StatusOK)
			return nil
		}, want: []string{"meta buffer"}},
		{name: "a document filed", made: wsWriteRig.buffer, write: func(r wsWriteRig, uuids []string) []string {
			if _, err := r.sp.Documents.File(uuids[0]); err != nil {
				r.t.Fatal(err)
			}
			return nil
		}, want: []string{"location note"}},
		{name: "a note moved", made: wsWriteRig.note, write: func(r wsWriteRig, uuids []string) []string {
			r.do(http.MethodPost, "/api/sidebar/move?id="+uuids[0]+"&target=Projects", "", "", http.StatusOK)
			return nil
		}, want: []string{"location note"}},
		{name: "a document deleted", made: wsWriteRig.buffer, write: func(r wsWriteRig, uuids []string) []string {
			r.do(http.MethodDelete, "/api/note/"+uuids[0], "", "", http.StatusOK)
			return nil
		}, want: []string{"deleted buffer"}, topics: []string{"session"}},
		{name: "a folder deleted with the notes in it", made: func(r wsWriteRig) []string {
			folder, held := seedNotesInFolder(r.t, r.srv, r.sp, "Doomed", "First", "Second")
			uuids := []string{folder}
			for uuid := range held {
				uuids = append(uuids, uuid)
			}
			return uuids
		}, write: func(r wsWriteRig, uuids []string) []string {
			r.do(http.MethodDelete, "/api/folder/"+uuids[0], "", "", http.StatusOK)
			return uuids[1:]
		}, want: []string{"deleted note", "deleted note"}, topics: []string{"folders", "session"}},
		{name: "a chat created", write: func(r wsWriteRig, _ []string) []string {
			r.do(http.MethodPost, "/api/chat", "", "", http.StatusOK)
			tabs := r.sp.State.LoadSession().Tabs
			return []string{tabs[len(tabs)-1].ID}
		}, want: []string{"meta chat created"}, topics: []string{"session"}},
		{name: "a chat asked first", made: func(r wsWriteRig) []string { return r.chat() }, write: func(r wsWriteRig, uuids []string) []string {
			r.chatAsked(uuids[0])
			return nil
		}, want: []string{"state chat", "meta chat"}},
		{name: "a chat asked again", made: func(r wsWriteRig) []string {
			return r.chat(answeredChatExchange("What errors can a parser raise?", "Three kinds."))
		}, write: func(r wsWriteRig, uuids []string) []string {
			r.chatAsked(uuids[0])
			return nil
		}, want: []string{"state chat"}},
		{name: "a chat named", made: func(r wsWriteRig) []string { return r.chat() }, write: func(r wsWriteRig, uuids []string) []string {
			r.do(http.MethodPost, "/api/chat/"+uuids[0]+"/rename", "application/x-www-form-urlencoded", "name=Mine", http.StatusNoContent)
			return nil
		}, want: []string{"meta chat"}},
		{name: "a chat deleted", made: func(r wsWriteRig) []string { return r.chat() }, write: func(r wsWriteRig, uuids []string) []string {
			r.do(http.MethodDelete, "/api/chat/"+uuids[0], "", "", http.StatusOK)
			return nil
		}, want: []string{"deleted chat"}, topics: []string{"session"}},
		{name: "a notebook created by replication", write: func(r wsWriteRig, _ []string) []string { return r.notebook() },
			want: []string{"meta digital-note created"}},
		{name: "a page synced in", made: wsWriteRig.notebook, write: func(r wsWriteRig, uuids []string) []string {
			r.updateNotebook(uuids[0], func(nb *domain.Notebook) { nb.Rebuild([]domain.SieveBlock{page}) })
			return nil
		}, want: []string{"state digital-note", "meta digital-note"}},
		{name: "a notebook's facts alone", made: wsWriteRig.notebook, write: func(r wsWriteRig, uuids []string) []string {
			r.updateNotebook(uuids[0], func(nb *domain.Notebook) { nb.SetSyncedSeq(5) })
			return nil
		}, want: []string{"meta digital-note"}},
		{name: "a notebook update that changes nothing", made: wsWriteRig.notebook, write: func(r wsWriteRig, uuids []string) []string {
			r.updateNotebook(uuids[0], func(*domain.Notebook) {})
			return nil
		}},
		{name: "a notebook renamed", made: wsWriteRig.notebook, write: func(r wsWriteRig, uuids []string) []string {
			if _, err := r.sp.Notebooks.Rename(uuids[0], "Kitchen"); err != nil {
				r.t.Fatal(err)
			}
			return nil
		}, want: []string{"meta digital-note"}},
		{name: "a notebook described", made: wsWriteRig.notebook, write: func(r wsWriteRig, uuids []string) []string {
			if _, err := r.sp.Notebooks.Describe(uuids[0], domain.NoteMetadata{Title: "Kitchen", Summary: "Where the units go."}, 3); err != nil {
				r.t.Fatal(err)
			}
			return nil
		}, want: []string{"meta digital-note"}},
		{name: "a notebook deleted", made: wsWriteRig.notebook, write: func(r wsWriteRig, uuids []string) []string {
			nb, err := r.sp.Notebooks.Load(uuids[0])
			if err != nil {
				r.t.Fatal(err)
			}
			if err := r.sp.Notebooks.Delete(nb); err != nil {
				r.t.Fatal(err)
			}
			return nil
		}, want: []string{"deleted digital-note"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, sp := newItemServer(t)
			r := wsWriteRig{t: t, srv: srv, sp: sp}
			var uuids []string
			if tc.made != nil {
				uuids = tc.made(r)
			}
			workspace := dialWorkspaceWS(t, srv)
			defer workspace.Close()

			if watched := tc.write(r, uuids); watched != nil {
				uuids = watched
			}
			frames, topics := r.heard(workspace, uuids, len(tc.want))
			if !slices.Equal(frames, tc.want) {
				t.Errorf("heard %q, want %q", frames, tc.want)
			}
			for _, topic := range topics {
				if !slices.Contains(tc.topics, topic) {
					t.Errorf("heard the %q topic, want only %q", topic, tc.topics)
				}
			}
		})
	}
}

// A socket that connects is told which containers are edited, since it heard none of the frames
// that said so: one container-updated for each container a save is owed, and none for the rest.
func TestWorkspaceBroadcast_ASocketThatConnectsIsToldWhatIsEdited(t *testing.T) {
	srv, sp := newItemServer(t)
	r := wsWriteRig{t: t, srv: srv, sp: sp}
	edited, clean := r.buffer(), r.buffer()
	first := r.dial()
	r.edit(edited[0], "kitchen units")
	if err := sp.Editor.Open(clean[0]); err != nil {
		t.Fatal(err)
	}
	r.heard(first, edited, 1)

	frames, _ := r.heard(r.connecting(), append(edited, clean...), 1)
	if want := []string{"content buffer edited"}; !slices.Equal(frames, want) {
		t.Errorf("a socket that connected heard %q, want %q", frames, want)
	}
}

// A save is told at the version it wrote, as owing nothing: what a client waiting for its save to
// land compares with the version it knew.
func TestWorkspaceBroadcast_ASaveIsToldAtTheVersionItWrote(t *testing.T) {
	srv, sp := newItemServer(t)
	r := wsWriteRig{t: t, srv: srv, sp: sp}
	uuid := r.buffer()[0]
	r.edit(uuid)
	before, err := sp.Documents.LoadByUUID(uuid)
	if err != nil {
		t.Fatal(err)
	}
	workspace := r.dial()
	r.edit(uuid, "kitchen units")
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

	_ = workspace.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		var frame protocol.ContainerUpdatedFrame
		if _, raw, err := workspace.ReadMessage(); err != nil {
			t.Fatal("no state frame was heard for the save")
		} else if json.Unmarshal(raw, &frame) != nil || frame.Type != protocol.TypeContainerUpdated || frame.UUID != uuid || frame.Change != string(domain.ChangeState) {
			continue
		}
		if got, want := frame.Meta["version"], strconv.Itoa(after.Version()); got != want || frame.Edited {
			t.Errorf("the save was told at version %q, edited %v; want %q, false", got, frame.Edited, want)
		}
		return
	}
}

// What the store read off the disk that is no container's write is told as its topic, once a
// burst: a folder's change as folders, an asset's as assets; a container's part is told by
// Containers, not here.
func TestWorkspaceBroadcast_ALibraryChangeIsToldAsItsTopic(t *testing.T) {
	srv, _, h, _ := newWsTestServer(t)
	c := dialWorkspaceWS(t, srv)
	defer c.Close()
	h.broadcast.LibraryChanged([]store.Change{{Part: store.ChangedFolder}, {UUID: ident.New(), Part: store.ChangedAsset},
		{Part: store.ChangedFolder}, {UUID: ident.New(), Part: store.ChangedMeta}})
	if heard := readInvalidations(t, c, protocol.TopicFolders, protocol.TopicAssets); len(heard) != 2 {
		t.Errorf("heard %q, want folders and assets once each", heard)
	}
	expectNoMessage(t, c, protocol.TypeInvalidate, 300*time.Millisecond)
}

// chatAsked appends a question to chat uuid and saves it, as asking a chat does.
func (r wsWriteRig) chatAsked(uuid string) {
	r.t.Helper()
	chat, err := r.sp.Chats.Load(uuid)
	if err != nil {
		r.t.Fatal(err)
	}
	chat.SetExchanges(append(chat.Exchanges(), answeredChatExchange("Which is worst?", "The silent one.")))
	if _, err := r.sp.Chats.Save(chat); err != nil {
		r.t.Fatal(err)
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
			doc, err := sp.Documents.New()
			if err != nil {
				t.Fatal(err)
			}
			return doc.UUID()
		}, "type", "document"},
		{"a chat", func(t *testing.T, sp *sieve.ServiceProvider) string {
			chat, err := sp.Chats.Create("Planning")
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
				expectNoMessage(t, workspace, `"`+protocol.TypeContainerUpdated+`"`, 300*time.Millisecond)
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
