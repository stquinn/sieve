package requesthandlers

import (
	"strings"
	"testing"
	"time"

	"sieve/sieve/protocol"

	"github.com/gorilla/websocket"
)

// A word the contract does not carry is REFUSED, not ignored: the client that
// sent it learns immediately rather than waiting on a reply that is never coming.
func TestWS_UnknownFrameTypeIsRefused(t *testing.T) {
	srv, _, _, _ := newWsTestServer(t)

	ws := dialWorkspaceWS(t, srv)
	defer ws.Close()
	if err := ws.WriteJSON(map[string]string{"type": "not-a-frame"}); err != nil {
		t.Fatal(err)
	}
	assertRefusedAsUnknown(t, ws, "not-a-frame")
}

// A server-only word landing on the channel it actually belongs to is still
// refused as UNKNOWN, not as "not handled yet": the registry entry exists, but
// its Direction is Outbound, so the gate must not treat presence alone as
// permission to reach the handler map.
func TestWS_OutboundOnlyFrameIsRefusedAsUnknown(t *testing.T) {
	srv, _, _, _ := newWsTestServer(t)

	ws := dialWorkspaceWS(t, srv)
	defer ws.Close()
	if err := ws.WriteJSON(map[string]string{"type": protocol.TypeJobsChanged}); err != nil {
		t.Fatal(err)
	}
	assertRefusedAsUnknown(t, ws, protocol.TypeJobsChanged)
}

// Every frame type the dispatch table serves must be in the registry on the
// workspace channel — a handler the gate cannot open is dead code.
func TestWS_EveryHandledFrameTypeIsRegistered(t *testing.T) {
	h := NewWsHandler(nil, NewWorkspaceBroadcast(nil, nil), testWSToken)
	reg := protocol.NewRegistry()
	for frameType := range h.workspaceFrames {
		entry, ok := reg.Frame(protocol.ChannelWorkspace, frameType)
		if !ok {
			t.Errorf("workspace handler %q is not in the registry", frameType)
			continue
		}
		if entry.Direction != protocol.Inbound {
			t.Errorf("workspace handler %q is registered %s, want inbound", frameType, entry.Direction)
		}
	}
}

// Every served frame refuses a payload it cannot read.
func TestWS_EveryServedFrameRefusesAnUnreadablePayload(t *testing.T) {
	srv, _, _, _ := newWsTestServer(t)

	ws := dialWorkspaceWS(t, srv)
	defer ws.Close()
	for _, malformed := range []struct{ name, frame string }{
		{protocol.TypeCommand, `{"type":"command","correlationId":"c-1","args":"not-an-object"}`},
		{protocol.TypeCommandCancel, `{"type":"command-cancel","correlationId":7}`},
		{protocol.TypeMentionQuery, `{"type":"mention-query","correlationId":"c-1","q":[]}`},
		{protocol.TypeMentionResolve, `{"type":"mention-resolve","correlationId":"c-1","uri":9}`},
		{protocol.TypeFeatureControl, `{"type":"feature-control","feature":"spell-check","enabled":[]}`},
	} {
		t.Run(malformed.name, func(t *testing.T) {
			send(t, ws, malformed.frame)
			assertRefusedAsUnreadable(t, ws, malformed.name)
		})
	}
}

// A FEATURE nothing serves is dropped to the log on the workspace wire — shared
// by every tenant, answering nothing uncorrelated — since inventing a reply
// there would be inventing a second grammar for the same mistake.
//
// The registry gate cannot catch this: the WORD is registered, and what is
// unknown is a value inside it.
func TestWS_FeatureControlNamingNothingIsDroppedOnTheWorkspaceWire(t *testing.T) {
	srv, _, _, _ := newWsTestServer(t)
	const unknown = `{"type":"feature-control","feature":"nonesuch","enabled":true,"parameters":{}}`

	ws := dialWorkspaceWS(t, srv)
	defer ws.Close()
	send(t, ws, unknown)
	if refusals := ofType(pingBarrier(t, ws), protocol.TypeError); len(refusals) != 0 {
		t.Errorf("the workspace wire answered %v", refusals)
	}
}

// A correlated frame carrying no correlation id is refused for the same reason:
// its answer would have nowhere to go, and the caller is waiting for one.
func TestWS_CorrelatedFrameWithNoCorrelationIDIsRefused(t *testing.T) {
	srv, _, _, _ := newWsTestServer(t)
	ws := dialWorkspaceWS(t, srv)
	defer ws.Close()

	for _, frameType := range []string{
		protocol.TypeCommand, protocol.TypeCommandCancel,
		protocol.TypeMentionQuery, protocol.TypeMentionResolve,
	} {
		t.Run(frameType, func(t *testing.T) {
			send(t, ws, `{"type":"`+frameType+`"}`)
			assertErrorFrame(t, ws, frameType, "correlation id")
		})
	}
}

// The two refusals are told apart by their wording, which is what makes the
// registry gate OBSERVABLE: a word refused as "unknown" never reached the
// handler map at all.
func assertRefusedAsUnknown(t *testing.T, c *websocket.Conn, frameType string) {
	t.Helper()
	assertErrorFrame(t, c, frameType, "unknown")
}

// The third refusal: the word is known and served, but this payload is not one.
func assertRefusedAsUnreadable(t *testing.T, c *websocket.Conn, frameType string) {
	t.Helper()
	assertErrorFrame(t, c, frameType, "unreadable")
}

func assertErrorFrame(t *testing.T, c *websocket.Conn, frameType, reason string) {
	t.Helper()
	frame := readUntil(t, c, protocol.TypeError, 2*time.Second)
	msg, _ := frame["message"].(string)
	if !strings.Contains(msg, frameType) || !strings.Contains(msg, reason) {
		t.Fatalf("error message = %q, want it to name %q and read as %q", msg, frameType, reason)
	}
}
