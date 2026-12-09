package requesthandlers

import (
	"net/http/httptest"
	"testing"
	"time"

	"sieve/sieve"
	"sieve/sieve/command"
	"sieve/sieve/protocol"
	"sieve/sieve/services"
)

type fakeCmd struct {
	name  string
	build func(text string, ctx command.Context) (command.Job, error)
}

func (f *fakeCmd) Name() string        { return f.name }
func (f *fakeCmd) Description() string { return "fake command for ws test" }
func (f *fakeCmd) Family() string      { return command.FamilyAI }
func (f *fakeCmd) ResultKind() string  { return "ai-block" }
func (f *fakeCmd) Build(text string, ctx command.Context) (command.Job, error) {
	if f.build != nil {
		return f.build(text, ctx)
	}
	return command.Job{}, nil
}

// newWsTestServerWithCommands is newWsTestServer with a command registry holding the command
// "fake", whose work answers once gate is closed, running its jobs on sp.Engine. The engine is
// stopped when the test ends, the gate closed first if the test left it open.
func newWsTestServerWithCommands(t *testing.T) (*httptest.Server, *sieve.ServiceProvider, *WsHandler, string, chan struct{}) {
	t.Helper()
	srv, sp, h, uuid := newWsTestServer(t)

	reg := command.NewRegistry()
	tr := services.NewJobTracker()
	eng := services.NewJobEngine(map[string]int{command.Category: 2}, 1, tr)
	t.Cleanup(eng.Stop)
	reg.SetEngine(eng)
	sp.Engine = eng

	gate := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	})
	reg.Register(&fakeCmd{
		name: "fake",
		build: func(text string, ctx command.Context) (command.Job, error) {
			pend := &command.Block{Kind: "ai-block", Attrs: map[string]interface{}{"status": "PENDING", "question": text}}
			return command.Job{
				Label:   "/fake " + text,
				Pending: pend,
				Work: func() (command.Block, error) {
					<-gate
					return command.Block{Kind: "ai-block", Attrs: map[string]interface{}{"status": "COMPLETE", "response": "answer:" + text}}, nil
				},
			}, nil
		},
	})
	sp.Commands = reg
	return srv, sp, h, uuid, gate
}

func TestWS_Command_PendingThenCompleteCorrelated(t *testing.T) {
	srv, _, _, _, gate := newWsTestServerWithCommands(t)
	conn := dialWorkspaceWS(t, srv)
	defer conn.Close()

	cmdMsg := map[string]interface{}{
		"type":          "command",
		"family":        "ai",
		"cmd":           "fake",
		"args":          map[string]string{"text": "hi"},
		"correlationId": "c-1",
		"context":       map[string]interface{}{},
	}
	if err := conn.WriteJSON(cmdMsg); err != nil {
		t.Fatal(err)
	}

	pending := readFrame(t, conn, 2*time.Second)
	if pending["type"] != "command-result" || pending["correlationId"] != "c-1" || pending["status"] != "PENDING" {
		t.Fatalf("expected PENDING frame, got %+v", pending)
	}
	blk, _ := pending["block"].(map[string]interface{})
	if blk == nil || blk["kind"] != "ai-block" {
		t.Fatalf("expected block envelope in PENDING, got %+v", pending)
	}

	close(gate)

	complete := readFrame(t, conn, 2*time.Second)
	if complete["type"] != "command-result" || complete["correlationId"] != "c-1" || complete["status"] != "COMPLETE" {
		t.Fatalf("expected COMPLETE frame, got %+v", complete)
	}
	cBlk, _ := complete["block"].(map[string]interface{})
	attrs, _ := cBlk["attrs"].(map[string]interface{})
	if attrs["response"] != "answer:hi" {
		t.Fatalf("expected response answer:hi, got %+v", attrs)
	}
}

func TestWS_Command_ConcurrentCommandsRouteDisjointly(t *testing.T) {
	srv, _, _, _, gate := newWsTestServerWithCommands(t)
	conn := dialWorkspaceWS(t, srv)
	defer conn.Close()

	cmd1 := map[string]interface{}{"type": "command", "family": "ai", "cmd": "fake", "args": map[string]string{"text": "first"}, "correlationId": "c-1"}
	cmd2 := map[string]interface{}{"type": "command", "family": "ai", "cmd": "fake", "args": map[string]string{"text": "second"}, "correlationId": "c-2"}

	if err := conn.WriteJSON(cmd1); err != nil {
		t.Fatal(err)
	}
	p1 := readFrame(t, conn, 2*time.Second)

	if err := conn.WriteJSON(cmd2); err != nil {
		t.Fatal(err)
	}
	p2 := readFrame(t, conn, 2*time.Second)

	if p1["correlationId"] != "c-1" || p2["correlationId"] != "c-2" {
		t.Fatalf("pending correlation mismatch: p1=%v p2=%v", p1, p2)
	}

	close(gate)

	// Collect two COMPLETE frames
	c1 := readFrame(t, conn, 2*time.Second)
	c2 := readFrame(t, conn, 2*time.Second)

	ids := map[string]bool{c1["correlationId"].(string): true, c2["correlationId"].(string): true}
	if !ids["c-1"] || !ids["c-2"] {
		t.Fatalf("expected c-1 and c-2 complete frames, got %v and %v", c1, c2)
	}
}

func TestWS_Command_DocChannelCloseDoesNotOrphan(t *testing.T) {
	srv, _, _, docUUID, gate := newWsTestServerWithCommands(t)
	docConn := dialWS(t, srv, docUUID)
	workspaceConn := dialWorkspaceWS(t, srv)
	defer workspaceConn.Close()

	cmdMsg := map[string]interface{}{"type": "command", "family": "ai", "cmd": "fake", "args": map[string]string{"text": "orphan-test"}, "correlationId": "c-99"}
	if err := workspaceConn.WriteJSON(cmdMsg); err != nil {
		t.Fatal(err)
	}
	_ = readFrame(t, workspaceConn, 2*time.Second) // PENDING

	// Close the doc socket
	closeAndSettle(docConn)

	// Release the job
	close(gate)

	// Complete should still arrive on workspace socket. readUntil, not readFrame:
	// the doc socket's close flushed its shadow, and that save is a
	// container-updated broadcast this very socket also hears.
	complete := readUntil(t, workspaceConn, protocol.TypeCommandResult, 2*time.Second)
	if complete["correlationId"] != "c-99" || complete["status"] != "COMPLETE" {
		t.Fatalf("workspace socket failed to receive complete after doc socket close: %+v", complete)
	}
}

// A command-cancel frame reaches the registry: the command it names never answers COMPLETE.
func TestWS_CommandCancel_SuppressesResult(t *testing.T) {
	srv, sp, _, _, gate := newWsTestServerWithCommands(t)
	conn := dialWorkspaceWS(t, srv)
	defer conn.Close()

	cmdMsg := map[string]interface{}{"type": "command", "family": "ai", "cmd": "fake", "args": map[string]string{"text": "cancel-me"}, "correlationId": "c-cancel"}
	if err := conn.WriteJSON(cmdMsg); err != nil {
		t.Fatal(err)
	}
	_ = readFrame(t, conn, 2*time.Second) // PENDING

	cancelMsg := map[string]interface{}{"type": "command-cancel", "correlationId": "c-cancel"}
	if err := conn.WriteJSON(cancelMsg); err != nil {
		t.Fatal(err)
	}

	pingBarrier(t, conn) // the cancel has been handled
	close(gate)
	sp.Engine.Stop() // the job has run to its end

	for _, frame := range pingBarrier(t, conn) {
		if frame["correlationId"] == "c-cancel" && frame["status"] == "COMPLETE" {
			t.Fatalf("expected cancelled result to be suppressed, but got %v", frame)
		}
	}
}

// TestWS_Command_ResultRoutesToRequester_NotChannelOwner pins the 2026-07-26
// stolen-/btw incident: a second workspace socket (dev-server tab beside the app
// window) registers __workspace__ mid-job and deposes the requester as owner.
// Command results are requester-affine — the answer must reach the socket the
// command arrived on, not the current key owner; the thief hears nothing.
func TestWS_Command_ResultRoutesToRequester_NotChannelOwner(t *testing.T) {
	srv, sp, _, _, gate := newWsTestServerWithCommands(t)
	requester := dialWorkspaceWS(t, srv)
	defer requester.Close()

	cmdMsg := map[string]interface{}{"type": "command", "family": "ai", "cmd": "fake", "args": map[string]string{"text": "mine"}, "correlationId": "c-steal"}
	if err := requester.WriteJSON(cmdMsg); err != nil {
		t.Fatal(err)
	}
	pending := readFrame(t, requester, 2*time.Second)
	if pending["status"] != "PENDING" {
		t.Fatalf("expected PENDING on requester, got %+v", pending)
	}

	// A second workspace socket connects mid-job and takes over __workspace__.
	thief := dialWorkspaceWS(t, srv)
	defer thief.Close()
	close(gate)

	complete := readFrame(t, requester, 2*time.Second)
	if complete["correlationId"] != "c-steal" || complete["status"] != "COMPLETE" {
		t.Fatalf("expected COMPLETE on the requesting socket, got %+v", complete)
	}

	// The deposing socket must NOT receive the correlated result.
	sp.Engine.Stop() // the job has run to its end
	for _, frame := range pingBarrier(t, thief) {
		if frame["correlationId"] == "c-steal" {
			t.Fatalf("result leaked to the deposing socket: %v", frame)
		}
	}
}

// A correlated reply goes back on the connection the request arrived on while that connection is
// open, and to the workspace channel's owner only once it has closed or when no requester is known.
func TestWsHandler_ReplyToAnswersTheRequesterWhileItIsOpen(t *testing.T) {
	for _, tc := range []struct {
		name          string
		requester     bool
		closed        bool
		wantRequester bool
	}{
		{name: "an open requester", requester: true, wantRequester: true},
		{name: "a requester that has closed", requester: true, closed: true},
		{name: "no requester"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewWsHandler(nil, NewWorkspaceBroadcast(nil, nil), testWSToken)
			owner, requester := newRecordedConn(), newRecordedConn()
			h.register(workspaceChannelKey, owner.wsConn)
			requester.closed.Store(tc.closed)
			var from *wsConn
			if tc.requester {
				from = requester.wsConn
			}

			h.replyTo(from, protocol.NewPongFrame())

			heardByRequester, heardByOwner := len(requester.heard()), len(owner.heard())
			if tc.wantRequester && (heardByRequester != 1 || heardByOwner != 0) {
				t.Errorf("the requester heard %d and the owner %d, want the requester alone", heardByRequester, heardByOwner)
			}
			if !tc.wantRequester && (heardByRequester != 0 || heardByOwner != 1) {
				t.Errorf("the requester heard %d and the owner %d, want the owner alone", heardByRequester, heardByOwner)
			}
		})
	}
}
