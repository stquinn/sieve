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
	h := NewWsHandler(NewWorkspaceBroadcast(nil, nil), testWSToken)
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

// A refusal as "unknown" is what makes the registry gate OBSERVABLE: a word
// refused so never reached the handler map at all.
func assertRefusedAsUnknown(t *testing.T, c *websocket.Conn, frameType string) {
	t.Helper()
	assertErrorFrame(t, c, frameType, "unknown")
}

func assertErrorFrame(t *testing.T, c *websocket.Conn, frameType, reason string) {
	t.Helper()
	frame := readUntil(t, c, protocol.TypeError, 2*time.Second)
	msg, _ := frame["message"].(string)
	if !strings.Contains(msg, frameType) || !strings.Contains(msg, reason) {
		t.Fatalf("error message = %q, want it to name %q and read as %q", msg, frameType, reason)
	}
}
