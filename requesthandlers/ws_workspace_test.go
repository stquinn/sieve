package requesthandlers

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"sieve/sieve"
	"sieve/sieve/protocol"
)

// dialWorkspaceWS is a workspace socket the server has finished connecting,
// with the jobs snapshot it was sent first read from it. What the server told it
// of containers owing a save is still to read, and a frame told from here on is
// told once.
func dialWorkspaceWS(t *testing.T, srv *httptest.Server) *websocket.Conn {
	t.Helper()
	h := socketsOf(t, srv)
	before := h.broadcast.newest()
	c := dialWorkspaceWSRaw(t, srv)
	awaitReading(t, before, h.broadcast.newest)
	if first := readFrame(t, c, frameWait); first["type"] != protocol.TypeJobsChanged {
		t.Fatalf("first frame on a workspace socket = %v, want the jobs snapshot", first["type"])
	}
	return c
}

// waitFor polls until settled, failing with why after two seconds. An
// unanswered frame is written and returns; the write it causes lands on the
// server's own schedule, so a test that asserts the effect has to wait for it.
func waitFor(t *testing.T, settled func() bool, why string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !settled() {
		if time.Now().After(deadline) {
			t.Fatal(why)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// dialWorkspaceWSRaw dials without consuming anything — for the test that reads
// the connect-time push itself.
func dialWorkspaceWSRaw(t *testing.T, srv *httptest.Server) *websocket.Conn {
	t.Helper()
	c, _, err := wsDialer().Dial(wsAddr(srv, "/api/ws/workspace"), nil)
	if err != nil {
		t.Fatalf("dial workspace ws: %v", err)
	}
	return c
}

// The workspace socket answers ping with pong.
func TestWS_WorkspaceChannel_PingPong(t *testing.T) {
	srv, _, _, _ := newWsTestServer(t)
	conn := dialWorkspaceWS(t, srv)
	defer conn.Close()

	if err := conn.WriteJSON(map[string]string{"type": "ping"}); err != nil {
		t.Fatal(err)
	}
	msg := readFrame(t, conn, 2*time.Second)
	if msg["type"] != "pong" {
		t.Fatalf("want pong, got %v", msg)
	}
}

// A dial naming neither wire reaches no upgrade at all: each wire owns a path,
// so the bare prefix is simply not a route.
func TestWS_DialAtBarePrefixIsNotAWire(t *testing.T) {
	srv, _, _, _ := newWsTestServer(t)
	_, resp, err := websocket.DefaultDialer.Dial(wsAddr(srv, "/api/ws"), nil)
	if err == nil {
		t.Fatal("expected error for dial at the bare /api/ws prefix, got nil")
	}
	if resp != nil && resp.StatusCode != 404 {
		t.Fatalf("expected 404 Not Found, got %d", resp.StatusCode)
	}
}

// hearContainers registers b on every container service of sp, as the
// composition root does, so a write to a stored container reaches the
// workspace sockets.
func (b *WorkspaceBroadcast) hearContainers(sp *sieve.ServiceProvider) {
	sp.Documents.SetEvents(b)
	sp.Chats.SetEvents(b)
	sp.Notebooks.SetEvents(b)
	sp.Containers.SetEvents(b)
	sp.Editor.SetContainerEvents(b)
}
