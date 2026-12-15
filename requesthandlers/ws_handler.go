package requesthandlers

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"sieve/logger"
	"sieve/sieve/protocol"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
)

// WsHandler serves the workspace WebSocket wire the app window holds. Every
// inbound frame is dispatched through protocol.Registry, so a type word the
// contract does not carry on the workspace channel cannot reach a handler at
// all.
type WsHandler struct {
	upgrader        websocket.Upgrader
	registry        *protocol.Registry
	broadcast       *WorkspaceBroadcast
	token           string // the run's upgrade credential; empty refuses every dial
	workspaceFrames map[string]frameHandler
	originLogged    sync.Once // the first upgrade's Origin is logged once per run
}

// wsConn identifies one live connection's write channel.
type wsConn struct {
	write func(interface{})
	// reading is set once the connection's handler has finished connecting it
	// and reads its frames: whatever the handler sends a socket as it connects
	// has been sent.
	reading atomic.Bool
}

// inboundFrame is one frame as it arrived: the connection that sent it.
type inboundFrame struct {
	conn *wsConn
}

// reply writes a frame back on the connection this one arrived on.
func (f inboundFrame) reply(frame interface{}) {
	f.conn.write(frame)
}

// frameHandler serves one inbound frame type.
type frameHandler func(inboundFrame)

// NewWsHandler builds the handler for the workspace wire. The broadcast comes from
// outside because it outlives any one socket: the app holds it from startup and
// pushes through it, while this handler is only what fills and empties it. token
// is the run's upgrade credential, minted before the loopback listener binds —
// see authorizeUpgrade.
func NewWsHandler(broadcast *WorkspaceBroadcast, token string) *WsHandler {
	h := &WsHandler{
		registry:  protocol.NewRegistry(),
		broadcast: broadcast,
		token:     token,
	}
	// Assigned rather than set in the literal because the gate is a method on the
	// handler it guards. gorilla's zero-value CheckOrigin is same-origin-only,
	// which would refuse the app's own custom-scheme window — see allowOrigin.
	h.upgrader.CheckOrigin = h.allowOrigin
	// Selecting the version word is what keeps the credential out of the
	// handshake response: gorilla echoes only a protocol it was offered AND is
	// listed here, so the token entry beside it can never come back.
	h.upgrader.Subprotocols = []string{protocol.WSSubprotocol}
	h.workspaceFrames = map[string]frameHandler{
		protocol.TypePing: h.handlePing,
	}
	return h
}

// RegisterPaths mounts the workspace wire.
func (h *WsHandler) RegisterPaths(r chi.Router) {
	r.Get("/api/ws/workspace", h.handleWorkspaceWS)
}

// wsWriteTimeout bounds every socket write. WorkspaceBroadcast.Send walks its
// connection set and writes to each SEQUENTIALLY, from a JobEngine pool worker
// or the fs-watcher goroutine (job transitions, notes/library invalidation) —
// and /api/ws/workspace is reachable through the loopback bridge. With no
// deadline, one peer that stops reading (a full TCP send buffer) blocks that
// write forever, which blocks the rest of the fan-out AND parks the caller. A
// peer that cannot take a frame within wsWriteTimeout is gone: failing its
// connection beats parking a job worker or the watcher indefinitely. A var,
// not a const, so a test can shrink it to force the timeout deterministically.
var wsWriteTimeout = 5 * time.Second

// writerFor returns conn's write func. gorilla/websocket allows one concurrent
// writer, so every writer — the debounce goroutine, the read loop, a job
// finishing — goes through this one mutex.
func (h *WsHandler) writerFor(conn *websocket.Conn, channel protocol.Channel, uuid string) func(interface{}) {
	var mu sync.Mutex
	return func(v interface{}) {
		data, err := json.Marshal(v)
		if err != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
		if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
			logger.Debug("ws: write failed", "channel", channel, "uuid", uuid, "err", err)
		}
	}
}

// readLoop pumps one connection until it dies, dispatching every frame it reads.
func (h *WsHandler) readLoop(conn *websocket.Conn, channel protocol.Channel, handlers map[string]frameHandler, c *wsConn) {
	c.reading.Store(true)
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}

		h.dispatch(channel, handlers, msg.Type, inboundFrame{conn: c})
	}
}

// dispatch routes one frame to its handler. The registry is the gate: a type
// word it does not carry on THIS channel never reaches a handler, which refuses
// a workspace frame arriving on a document socket for free.
//
// A refusal is an ANSWER, because a client given silence waits forever on a
// reply that is never coming. The two refusals are worded apart on purpose:
// "I don't know that word" and "I know it but serve nothing for it yet" are
// different problems for whoever reads the log.
func (h *WsHandler) dispatch(channel protocol.Channel, handlers map[string]frameHandler, frameType string, f inboundFrame) {
	if entry, known := h.registry.Frame(channel, frameType); !known || entry.Direction != protocol.Inbound {
		logger.Warn("ws: unknown inbound frame type", "channel", channel, "type", frameType)
		f.reply(protocol.NewErrorFrame(fmt.Sprintf("unknown %s frame type %q", channel, frameType)))
		return
	}
	handler, served := handlers[frameType]
	if !served {
		logger.Warn("ws: registered frame type has no handler", "channel", channel, "type", frameType)
		f.reply(protocol.NewErrorFrame(fmt.Sprintf("%s frame %q is not handled yet", channel, frameType)))
		return
	}
	handler(f)
}

// allowOrigin is the upgrade gate on the wire: default-deny, admitting only
// the app's own window and local non-browser clients.
//
// It is load-bearing rather than hygiene. The wires ride the loopback listener
// (WebKitGTK cannot carry a WebSocket upgrade over the app's custom scheme), and
// a loopback listener is reachable from any page the user happens to open in a
// real browser — the classic cross-site-WebSocket hijack, which the same-origin
// policy does NOT stop. The workspace wire tells what changes in the library and
// asks for its notes' pages drawn, so an allow-all check hands those to any web
// page the user visits.
//
// The three admitted shapes:
//
//   - NO Origin header. Not a browser: the contained AI CLI's MCP client, a test
//     dialling with a bare client. A browser always sends one on a WS upgrade,
//     so this cannot be a drive-by page. It does leave a local process able to
//     dial in, because one can omit the header as easily as forge it — that is
//     authorizeUpgrade's job, not this gate's.
//   - The `wails://` scheme. The app's own window: Wails serves the app from a
//     custom scheme, and no web page can claim one. The WebKitGTK window sends
//     `Origin: wails://localhost` (measured; the Linux and macOS start URL is
//     `wails://localhost/`), and the SCHEME is what is matched so any host
//     Wails gives the scheme is admitted too. TRAP for a future
//     Windows build: WebView2 serves the app from `http://wails.localhost`
//     instead, which this refuses as written.
//   - A LOOPBACK http(s) origin. `wails dev` serves the same app over
//     127.0.0.1/localhost for a real browser, which is how the UI is driven under
//     test. A page must already be served from this machine to hold one.
//
// Everything else is refused and logged with the origin that asked, because a
// wrong entry here kills every wire in the app and the log line is the only way
// to tell that apart from a dead socket.
func (h *WsHandler) allowOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	h.originLogged.Do(func() {
		logger.Info("ws: first upgrade", "origin", origin, "path", r.URL.Path)
	})
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		logger.Warn("ws: refused upgrade (unparseable origin)", "origin", origin, "err", err)
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "wails":
		return true
	case "http", "https":
		if h.isLoopback(u.Hostname()) {
			return true
		}
	}
	logger.Warn("ws: refused upgrade (foreign origin)", "origin", origin, "path", r.URL.Path)
	return false
}

// authorizeUpgrade is the SECOND upgrade gate, and the one that identifies the
// peer. It composes with allowOrigin rather than replacing it: origin refuses a
// drive-by browser page, which cannot forge an Origin header, while this refuses
// every local process that is not the shell this run served — and a non-browser
// process forges an Origin freely, so origin alone leaves the wires open to
// anything else running as the user.
//
// The credential rides Sec-WebSocket-Protocol because the browser WebSocket API
// cannot set a request header, and that list is the only thing it can put on the
// handshake. A dial offers protocol.WSSubprotocol and the run's token; this
// accepts the upgrade only if some offered entry IS the token.
//
// It answers 401 itself, BEFORE any upgrade, so a refusal is an HTTP response a
// client can read rather than a socket that opens and dies.
func (h *WsHandler) authorizeUpgrade(w http.ResponseWriter, r *http.Request) bool {
	if h.offersToken(r) {
		return true
	}
	// Security-relevant by definition: only the app's own page holds the token, so
	// anything else reaching here is another local process trying the wires.
	logger.Warn("ws: refused upgrade (no valid token)", "remote", r.RemoteAddr, "path", r.URL.Path)
	http.Error(w, "unauthorized", http.StatusUnauthorized)
	return false
}

// offersToken reports whether the handshake presents this run's token. The
// header is a comma-separated list and may arrive as several header lines, so
// both spellings are walked.
//
// An empty expected token refuses everything: a server that had none would
// otherwise admit a dial offering the empty string, which is every dial that
// sends a trailing comma.
func (h *WsHandler) offersToken(r *http.Request) bool {
	expected := []byte(h.token)
	if len(expected) == 0 {
		return false
	}
	for _, header := range r.Header.Values("Sec-WebSocket-Protocol") {
		for _, offered := range strings.Split(header, ",") {
			if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(offered)), expected) == 1 {
				return true
			}
		}
	}
	return false
}

// isLoopback reports whether host names this machine. The literal addresses are
// matched as ADDRESSES, not strings, so every spelling of them ("127.1",
// "[::1]") answers the same; "localhost" is matched by name because it is not an
// address and resolving it here would make the gate depend on DNS.
func (h *WsHandler) isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (h *WsHandler) handleWorkspaceWS(w http.ResponseWriter, r *http.Request) {
	if !h.authorizeUpgrade(w, r) {
		return
	}

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		logger.Warn("ws: workspace upgrade failed", "err", err)
		return
	}
	defer conn.Close()

	logger.Info("ws: workspace channel connected")

	ch := &wsConn{write: h.writerFor(conn, protocol.ChannelWorkspace, "")}
	h.broadcast.join(ch)
	defer func() {
		h.broadcast.leave(ch)
		logger.Info("ws: workspace channel closed")
	}()

	// The job snapshot is PUSHED and nothing polls for it, so a socket is handed
	// the current one before it reads anything: a client that connected after the
	// last transition would otherwise show an empty status bar until the next.
	ch.write(h.broadcast.jobsFrame())
	// Which containers are edited is pushed the same way, for the same reason.
	h.broadcast.tellEdited(ch.write)

	h.readLoop(conn, protocol.ChannelWorkspace, h.workspaceFrames, ch)
}

// handlePing answers the liveness probe.
func (h *WsHandler) handlePing(f inboundFrame) {
	f.reply(protocol.NewPongFrame())
}
