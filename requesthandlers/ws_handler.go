package requesthandlers

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"sieve/logger"
	"sieve/sieve"
	"sieve/sieve/block"
	"sieve/sieve/command"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/ink"
	"sieve/sieve/ink/link"
	"sieve/sieve/protocol"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
)

// WsHandler serves both WebSocket wires: one document channel per open document,
// and the workspace channel the app window holds. Every inbound frame is
// dispatched through protocol.Registry, so a type word the contract does not
// carry ON THE ARRIVING CHANNEL cannot reach a handler at all.
type WsHandler struct {
	ServiceProvider *sieve.ServiceProvider
	upgrader        websocket.Upgrader
	registry        *protocol.Registry
	broadcast       *WorkspaceBroadcast
	token           string // the run's upgrade credential; empty refuses every dial
	documentFrames  map[string]frameHandler
	workspaceFrames map[string]frameHandler
	channelsMu      sync.RWMutex
	channels        map[string]*wsConn // uuid (or the workspace sentinel) -> the LATEST connection's channel
	inkMu           sync.Mutex
	ink             *inkStream // bound to the ServiceProvider's current InkService by inkStream()
}

// wsConn identifies one live connection's write channel. The uuid's channel —
// and shadow-teardown responsibility — belongs to the LATEST registrant: a
// stale connection dying after its successor registered must not evict the
// successor's channel or close its shadow (that race silently dropped
// render-backs and lost updates on reconnect overlap; ws_takeover_test.go).
type wsConn struct {
	write func(interface{})
	// closed marks the conn's reader as torn down. Command emits check it to
	// stay requester-affine (reply to the socket the command arrived on) while
	// still falling back to the current workspace owner once the requester dies —
	// without it, a co-claimant workspace socket (dev-server tab + app window)
	// that re-registers the sentinel mid-job silently swallows the reply.
	closed atomic.Bool
}

// inboundFrame is one frame as it arrived: the bytes to decode, the connection
// that sent it, and — on a document channel — the document that channel is bound
// to. Handlers take nothing else, so one dispatch table serves both wires.
type inboundFrame struct {
	conn *wsConn
	uuid string // empty on the workspace channel, which is bound to no document
	raw  []byte
}

// reply writes a frame back on the connection this one arrived on.
func (f inboundFrame) reply(frame interface{}) {
	f.conn.write(frame)
}

// frameHandler serves one inbound frame type.
type frameHandler func(inboundFrame)

// NewWsHandler builds the handler for both wires. The broadcast comes from
// outside because it outlives any one socket: the app holds it from startup and
// pushes through it, while this handler is only what fills and empties it. token
// is the run's upgrade credential, minted before the loopback listener binds —
// see authorizeUpgrade.
func NewWsHandler(sp *sieve.ServiceProvider, broadcast *WorkspaceBroadcast, token string) *WsHandler {
	h := &WsHandler{
		ServiceProvider: sp,
		registry:        protocol.NewRegistry(),
		broadcast:       broadcast,
		token:           token,
		channels:        make(map[string]*wsConn),
	}
	// Assigned rather than set in the literal because the gate is a method on the
	// handler it guards. gorilla's zero-value CheckOrigin is same-origin-only,
	// which would refuse the app's own custom-scheme window — see allowOrigin.
	h.upgrader.CheckOrigin = h.allowOrigin
	// Selecting the version word is what keeps the credential out of the
	// handshake response: gorilla echoes only a protocol it was offered AND is
	// listed here, so the token entry beside it can never come back.
	h.upgrader.Subprotocols = []string{protocol.WSSubprotocol}
	h.documentFrames = map[string]frameHandler{
		protocol.TypePing:                  h.handlePing,
		protocol.TypeDocUpdate:             h.handleDocUpdate,
		protocol.TypeFlush:                 h.handleFlush,
		protocol.TypeEnterMarkdown:         h.handleEnterMarkdown,
		protocol.TypeEnterWysiwyg:          h.handleEnterWysiwyg,
		protocol.TypeRetryBlockJob:         h.handleRetryBlockJob,
		protocol.TypeExtract:               h.handleExtract,
		protocol.TypeBlockOp:               h.handleBlockOp,
		protocol.TypeLoad:                  h.handleLoad,
		protocol.TypePaste:                 h.handlePaste,
		protocol.TypeDetectExtractions:     h.handleDetectExtractions,
		protocol.TypeExport:                h.handleExport,
		protocol.TypeFocus:                 h.handleFocus,
		protocol.TypeTextReplace:           h.handleTextReplace,
		protocol.TypeFeatureControl:        h.handleDocumentFeatureControl,
		protocol.TypeSetPresenting:         h.handleSetPresenting,
		protocol.TypeInkPage:               h.handleInkPage,
		protocol.TypeInkKeepDrawing:        h.handleInkKeepDrawing,
		protocol.TypeInkPageViewed:         h.handleInkPageViewed,
		protocol.TypeInkOpenOnTablet:       h.handleInkOpenOnTablet,
		protocol.TypeInkTranscript:         h.handleInkTranscript,
		protocol.TypeInkTranscribePage:     h.handleInkTranscribePage,
		protocol.TypeInkTranscriptDocument: h.handleInkTranscriptDocument,
		protocol.TypeInkDescribe:           h.handleInkDescribe,
		protocol.TypeChatAppendExchange:    h.handleChatAppendExchange,
	}
	h.workspaceFrames = map[string]frameHandler{
		protocol.TypePing:           h.handlePing,
		protocol.TypeCommand:        h.handleCommand,
		protocol.TypeCommandCancel:  h.handleCommandCancel,
		protocol.TypeMentionQuery:   h.handleMentionQuery,
		protocol.TypeMentionResolve: h.handleMentionResolve,
		protocol.TypeSessionScroll:  h.handleSessionScroll,
		protocol.TypeSpellIgnore:    h.handleSpellIgnore,
		protocol.TypeSpellLearn:     h.handleSpellLearn,
		protocol.TypeFeatureControl: h.handleWorkspaceFeatureControl,
		protocol.TypeInkPageDrawn:   h.handleInkPageDrawn,
		protocol.TypeDraftPaste:     h.handleDraftPaste,
	}
	return h
}

// register installs c as uuid's channel, taking over from any predecessor.
func (h *WsHandler) register(uuid string, c *wsConn) {
	h.channelsMu.Lock()
	h.channels[uuid] = c
	h.channelsMu.Unlock()
}

// isMutating reports whether an incoming frame type changes the open document
// (or its mode) and therefore fires a synchronous render-back that MUST reach
// the acting connection. Such a frame re-claims listener ownership before it is
// processed (claim-on-write). enter-markdown/enter-wysiwyg count as mutating:
// they flip doc mode and expect follow-up render traffic on the acting socket.
// Reads (ping heartbeats, flush persistence) are excluded — a backgrounded
// stale tab proving liveness or syncing to disk is not evidence a human edits
// there, so it must not steal ownership from the real editor. transform rides
// inside extract (via its Operation/Action), so it needs no separate case.
//
// feature-control counts even though most of them change nothing: a feature's
// parameters can carry an imperative the feature obeys against the document
// (find's replace-all), whose render-backs are synchronous and must reach the
// socket that asked. Which frames carry one is not readable here — the parameters
// are the feature's alone — and the frame only ever comes from a socket with a
// live UI on it, so claiming on every one is both necessary and harmless.
func (h *WsHandler) isMutating(frameType string) bool {
	switch frameType {
	case protocol.TypeDocUpdate, protocol.TypeBlockOp, protocol.TypeExtract,
		protocol.TypeRetryBlockJob, protocol.TypeEnterMarkdown, protocol.TypeEnterWysiwyg,
		protocol.TypePaste, protocol.TypeTextReplace, protocol.TypeFeatureControl,
		protocol.TypeChatAppendExchange:
		return true
	default:
		return false
	}
}

// claimOnWrite makes c the registered listener for uuid before a mutating op is
// processed, so the op's synchronous render-back (fired inside the handler,
// before the ack) flows to the acting connection rather than to a co-claimant
// (dev-server tab + app window, reconnect/re-init races). It reuses register()'s
// single map + lock — no second registry. It composes with the ownership-guarded
// unregister: once c is installed here, a deposed connection's later death sees
// h.channels[uuid] != itself and touches neither the channel nor the shadow.
// No-op — and silent — when c already owns uuid.
func (h *WsHandler) claimOnWrite(uuid string, c *wsConn) {
	h.channelsMu.Lock()
	deposed := h.channels[uuid] != nil && h.channels[uuid] != c
	h.channels[uuid] = c
	h.channelsMu.Unlock()
	if deposed {
		logger.Info("ws: claim-on-write takeover — mutating frame from non-registered conn", "uuid", uuid, "conn", fmt.Sprintf("%p", c))
	}
}

// unregister removes uuid's channel ONLY if c still owns it. Returns true when
// c was the owner — the caller then also owns shadow teardown. A stale
// connection (owner == a successor) must touch nothing.
func (h *WsHandler) unregister(uuid string, c *wsConn) bool {
	h.channelsMu.Lock()
	defer h.channelsMu.Unlock()
	if h.channels[uuid] != c {
		return false
	}
	delete(h.channels, uuid)
	return true
}

// sendTo writes v to uuid's CURRENT channel, if any (render-back path).
func (h *WsHandler) sendTo(uuid string, v interface{}) {
	h.channelsMu.RLock()
	c := h.channels[uuid]
	h.channelsMu.RUnlock()
	if c != nil {
		c.write(v)
	}
}

// workspaceChannelKey is the reserved workspace channel's key. It lives in the
// SAME channels map as the per-uuid document channels so sendTo() is the one
// render-back path; the sentinel can never collide with a real uuid. No shadow,
// no claim-on-write: workspace traffic is not a document mutation.
const workspaceChannelKey = "__workspace__"

// RegisterPaths mounts the two wires. Each has its own path, so which wire a
// dial asks for is decided by chi before the upgrade rather than by inspecting
// the query string afterwards.
func (h *WsHandler) RegisterPaths(r chi.Router) {
	r.Get("/api/ws/document/{uuid}", h.handleDocumentWS)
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
func (h *WsHandler) readLoop(conn *websocket.Conn, channel protocol.Channel, handlers map[string]frameHandler, c *wsConn, uuid string) {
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

		// Claim-on-write: a mutating frame is evidence THIS connection is the one a
		// human is editing through, so it re-registers as uuid's listener BEFORE the
		// op runs — the op's synchronous render-back then lands here, not on a
		// co-claimant that happened to register last. Reads/heartbeats never claim,
		// and the workspace channel owns no document to claim.
		if channel == protocol.ChannelDocument && h.isMutating(msg.Type) {
			h.claimOnWrite(uuid, c)
		}

		h.dispatch(channel, handlers, msg.Type, inboundFrame{conn: c, uuid: uuid, raw: raw})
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
		logger.Warn("ws: unknown inbound frame type", "channel", channel, "type", frameType, "uuid", f.uuid)
		f.reply(protocol.NewErrorFrame(fmt.Sprintf("unknown %s frame type %q", channel, frameType)))
		return
	}
	handler, served := handlers[frameType]
	if !served {
		logger.Warn("ws: registered frame type has no handler", "channel", channel, "type", frameType, "uuid", f.uuid)
		f.reply(protocol.NewErrorFrame(fmt.Sprintf("%s frame %q is not handled yet", channel, frameType)))
		return
	}
	handler(f)
}

// errCorrelationless is why a well-formed correlated frame is still unservable:
// its answer would have nowhere to go, and the client is waiting for one.
var errCorrelationless = errors.New("no correlation id")

// refuse answers a frame the handler could not read. It is dispatch's third
// refusal — "I know the word and serve it, but THIS payload is not one" — and it
// replies on the arriving connection for the same reason the other two do:
// silence leaves a client waiting forever on an answer that is never coming, and
// a dropped mutation looks exactly like a slow one. It goes back on f.conn
// rather than through replyTo because a refusal is immediate, so the requester
// is by definition still there.
func (h *WsHandler) refuse(f inboundFrame, frameType string, err error) {
	logger.Warn("ws: unreadable frame payload", "type", frameType, "uuid", f.uuid, "err", err)
	f.reply(protocol.NewErrorFrame(fmt.Sprintf("%s frame is unreadable: %v", frameType, err)))
}

// allowOrigin is the upgrade gate on both wires: default-deny, admitting only
// the app's own window and local non-browser clients.
//
// It is load-bearing rather than hygiene. The wires ride the loopback listener
// (WebKitGTK cannot carry a WebSocket upgrade over the app's custom scheme), and
// a loopback listener is reachable from any page the user happens to open in a
// real browser — the classic cross-site-WebSocket hijack, which the same-origin
// policy does NOT stop. The document wire creates blocks, serves whole documents
// and, since native-drop, READS LOCAL FILES, so an allow-all check hands every
// one of those to any web page the user visits.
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
//     `Origin: wails://wails` (measured, dev and production alike; the Linux and
//     macOS start URL is `wails://wails/`), and the SCHEME is what is matched so
//     a host of `wails.localhost:port` — the spelling Wails uses when it hands
//     the webview an asset-server port — is admitted too. TRAP for a future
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

func (h *WsHandler) handleDocumentWS(w http.ResponseWriter, r *http.Request) {
	uuid := chi.URLParam(r, "uuid")
	if uuid == "" {
		http.Error(w, "uuid required", http.StatusBadRequest)
		return
	}
	if !h.authorizeUpgrade(w, r) {
		return
	}

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		logger.Warn("ws: upgrade failed", "uuid", uuid, "err", err)
		return
	}
	defer conn.Close()

	if h.ServiceProvider.Editor != nil {
		h.ServiceProvider.Editor.SetLifecycleListener(h)
	}
	h.inkStream()

	writeMsg := h.writerFor(conn, protocol.ChannelDocument, uuid)

	logger.Info("ws: connection established", "uuid", uuid)

	ch := &wsConn{write: writeMsg}
	h.register(uuid, ch)

	// ONE teardown path, ownership-guarded: only the connection that still owns
	// the channel closes the shadow. A stale connection whose successor already
	// registered must not evict the successor's channel or close its shadow.
	defer func() {
		ch.closed.Store(true)
		if h.unregister(uuid, ch) {
			h.ServiceProvider.Editor.Close(uuid)
			if stream := h.inkStream(); stream != nil {
				stream.release(uuid)
			}
		} else {
			logger.Info("ws: stale teardown — successor active, skipping close", "uuid", uuid)
		}
		logger.Info("ws: connection closed", "uuid", uuid)
	}()

	if err := h.ServiceProvider.Editor.Open(uuid); err != nil {
		logger.Warn("ws: could not open shadow", "uuid", uuid, "err", err)
	}

	// Marks are a server-initiated render-back, so the engine registers the same
	// way the block lifecycle does and pushes through the same owner path. The
	// seed runs off the read loop: a document opens and paints without waiting on
	// a whole-document inspection, and marks arrive when they arrive.
	if h.ServiceProvider.Inspection != nil {
		h.ServiceProvider.Inspection.SetNotifier(h)
		go h.ServiceProvider.Inspection.CheckAndPush(uuid)
	}

	h.readLoop(conn, protocol.ChannelDocument, h.documentFrames, ch, uuid)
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
	h.register(workspaceChannelKey, ch)
	h.broadcast.join(ch)
	defer func() {
		ch.closed.Store(true)
		h.broadcast.leave(ch)
		h.unregister(workspaceChannelKey, ch)
		logger.Info("ws: workspace channel closed")
	}()

	// The job snapshot is PUSHED and nothing polls for it, so a socket is handed
	// the current one before it reads anything: a client that connected after the
	// last transition would otherwise show an empty status bar until the next.
	ch.write(h.broadcast.jobsFrame())

	h.readLoop(conn, protocol.ChannelWorkspace, h.workspaceFrames, ch, "")
}

// handlePing answers the liveness probe on either wire.
func (h *WsHandler) handlePing(f inboundFrame) {
	f.reply(protocol.NewPongFrame())
}

func (h *WsHandler) handleBlockOp(f inboundFrame) {
	var msg protocol.BlockOpFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeBlockOp, err)
		return
	}
	err := h.ServiceProvider.Editor.HandleBlockOp(f.uuid, msg.Op)
	if err != nil {
		logger.Warn("ws: block-op failed", "uuid", f.uuid, "op", msg.Op.Type, "block", msg.Op.BlockID, "err", err)
		f.reply(protocol.NewErrorFrame(fmt.Sprintf("block-op %s failed: %v", msg.Op.Type, err)))
	}
	if msg.OpID != "" {
		f.reply(protocol.NewBlockOpAckFrame(msg.OpID, err))
	}
}

// handleTextReplace applies one anchored text edit. The edited block reaches
// the client as the authoritative block through the replace-by-id render-back
// the editor fires — nothing about the block travels in the ack, which reports
// only the outcome.
//
// A stale anchor is answered with the ack alone: the run the client pointed at
// is gone, which is news about the client's own view rather than a fault, so it
// draws no error frame.
func (h *WsHandler) handleTextReplace(f inboundFrame) {
	var msg protocol.TextReplaceFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeTextReplace, err)
		return
	}
	err := h.ServiceProvider.Editor.ReplaceText(f.uuid, msg.Edit())
	if err != nil && !errors.Is(err, block.ErrTextStale) {
		logger.Warn("ws: text-replace failed", "uuid", f.uuid, "block", msg.BlockID, "err", err)
		f.reply(protocol.NewErrorFrame(fmt.Sprintf("text-replace failed: %v", err)))
	}
	if msg.OpID != "" {
		f.reply(protocol.NewTextReplaceAckFrame(msg.OpID, err))
	}
}

func (h *WsHandler) handleDocUpdate(f inboundFrame) {
	var msg protocol.DocUpdateFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeDocUpdate, err)
		return
	}
	if err := h.ServiceProvider.Editor.UpdateMarkdown(f.uuid, msg.Markdown); err != nil {
		logger.Warn("ws: doc-update dropped", "uuid", f.uuid, "err", err)
	}
}

// handleFlush persists and answers nothing. The envelope is never decoded —
// there is nothing under the type word to read, so a malformed one still
// flushes, which is the whole point: persistence must not depend on the shape of
// the request asking for it. A successful write announces itself to the whole
// workspace as container-saved (EditorService's save chokepoint), so the
// requester hears the news the same way every other client does.
func (h *WsHandler) handleFlush(f inboundFrame) {
	_ = h.ServiceProvider.Editor.Flush(f.uuid)
}

func (h *WsHandler) handleEnterMarkdown(f inboundFrame) {
	var msg protocol.EnterMarkdownFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeEnterMarkdown, err)
		return
	}
	merged, err := h.ServiceProvider.Editor.EnterMarkdown(f.uuid)
	if err != nil {
		logger.Warn("ws: enter-markdown refused", "uuid", f.uuid, "err", err)
		f.reply(protocol.NewErrorFrame(fmt.Sprintf("enter-markdown refused: %v", err)))
		return
	}
	h.persistTabMode(f.uuid, "markdown")
	reply := protocol.NewMarkdownContentFrame(f.uuid, merged)
	if msg.OpID != "" {
		reply = reply.WithOpID(msg.OpID)
	}
	f.reply(reply)
}

// handleEnterWysiwyg re-parses the shadow from the markdown the client holds,
// sets mode = wysiwyg, and returns the reparsed blocks so JS can render
// immediately — symmetric to handleEnterMarkdown returning markdown-content.
func (h *WsHandler) handleEnterWysiwyg(f inboundFrame) {
	var msg protocol.EnterWysiwygFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeEnterWysiwyg, err)
		return
	}
	if msg.Markdown != nil {
		_ = h.ServiceProvider.Editor.UpdateMarkdown(f.uuid, *msg.Markdown)
	}
	if err := h.ServiceProvider.Editor.EnterWysiwyg(f.uuid); err != nil {
		logger.Warn("ws: enter-wysiwyg refused", "uuid", f.uuid, "err", err)
		if errors.Is(err, editor.ErrNotDocument) {
			f.reply(protocol.NewErrorFrame(fmt.Sprintf("enter-wysiwyg refused: %v", err)))
			return
		}
	}
	h.persistTabMode(f.uuid, "wysiwyg")
	if blocks, ok := h.ServiceProvider.Editor.FrontendBlocks(f.uuid); ok {
		reply := protocol.NewWysiwygContentFrame(f.uuid, blocks)
		if msg.OpID != "" {
			reply = reply.WithOpID(msg.OpID)
		}
		f.reply(reply)
	}
}

// inkStream is the stream over the ServiceProvider's current InkService, subscribed on first use
// and replaced when the service is; nil while there is none.
func (h *WsHandler) inkStream() *inkStream {
	h.inkMu.Lock()
	defer h.inkMu.Unlock()
	var svc *ink.InkService
	var transcripts *ink.PageTranscripts
	if h.ServiceProvider != nil {
		svc, transcripts = h.ServiceProvider.Ink, h.ServiceProvider.InkTranscripts
	}
	if h.ink != nil && (h.ink.svc != svc || h.ink.transcripts != transcripts) {
		h.ink.close()
		h.ink = nil
	}
	if h.ink == nil && svc != nil {
		h.ink = newInkStream(svc, transcripts, h.sendTo)
	}
	return h.ink
}

// handleInkPage answers with a page of this channel's Digital Note. It is the ink side's alone:
// the editor holds the note's block and nothing drawn on it.
func (h *WsHandler) handleInkPage(f inboundFrame) {
	var msg protocol.InkPageFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeInkPage, err)
		return
	}
	stream := h.inkStream()
	if stream == nil {
		f.reply(protocol.NewInkPageRefusedFrame(msg.OpID, msg.PageID, errors.New("ink is unavailable")))
		return
	}
	stream.answerPage(f.uuid, msg, f.reply)
}

// handleInkKeepDrawing keeps the drawing a view made of a page of this channel's Digital Note.
func (h *WsHandler) handleInkKeepDrawing(f inboundFrame) {
	var msg protocol.InkKeepDrawingFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeInkKeepDrawing, err)
		return
	}
	if stream := h.inkStream(); stream != nil {
		stream.keepDrawing(f.uuid, msg)
	}
}

// handleInkPageViewed tells the page transcripts that the reader has stayed on a page of this
// channel's Digital Note; it is not answered.
func (h *WsHandler) handleInkPageViewed(f inboundFrame) {
	var msg protocol.InkPageViewedFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeInkPageViewed, err)
		return
	}
	if stream := h.inkStream(); stream != nil {
		stream.pageViewed(f.uuid, msg)
	}
}

// handleInkOpenOnTablet asks the tablet this channel's Digital Note came from to open it, and
// answers with what came of that once the tablet has answered or the wait has run out; the
// channel goes on reading meanwhile.
func (h *WsHandler) handleInkOpenOnTablet(f inboundFrame) {
	var msg protocol.InkOpenOnTabletFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeInkOpenOnTablet, err)
		return
	}
	stream := h.inkStream()
	if stream == nil {
		f.reply(protocol.NewInkOpenOnTabletFailedFrame(msg.OpID, errors.New("ink is unavailable")))
		return
	}
	go stream.openOnTablet(f.uuid, msg, f.reply)
}

// handleInkDescribe names this channel's Digital Note now, and answers once its job is submitted
// or with why not; the channel goes on reading meanwhile.
func (h *WsHandler) handleInkDescribe(f inboundFrame) {
	var msg protocol.InkDescribeFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeInkDescribe, err)
		return
	}
	stream := h.inkStream()
	if stream == nil || h.ServiceProvider.InkNamer == nil {
		f.reply(protocol.NewInkDescribeRefusedFrame(msg.OpID, "Notebooks are unavailable."))
		return
	}
	go stream.describe(h.ServiceProvider.InkNamer, f.uuid, msg, f.reply)
}

// handleInkTranscript answers with what is known of the transcript of a page of this channel's Digital
// Note.
func (h *WsHandler) handleInkTranscript(f inboundFrame) {
	var msg protocol.InkTranscriptFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeInkTranscript, err)
		return
	}
	h.answerTranscript(f, msg.OpID, msg.PageID, func(s *inkStream, page link.ID) (ink.Transcript, error) {
		return s.transcripts.Transcript(f.uuid, page)
	})
}

// handleInkTranscribePage starts transcribing a page of this channel's Digital Note and answers with what is
// then known of its transcript.
func (h *WsHandler) handleInkTranscribePage(f inboundFrame) {
	var msg protocol.InkTranscribePageFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeInkTranscribePage, err)
		return
	}
	h.answerTranscript(f, msg.OpID, msg.PageID, func(s *inkStream, page link.ID) (ink.Transcript, error) {
		return s.transcripts.Transcribe(f.uuid, page)
	})
}

// answerTranscript answers an ink-transcript or ink-transcribe-page for pageID with what ask says of its
// transcript, or refuses it.
func (h *WsHandler) answerTranscript(f inboundFrame, opID, pageID string, ask func(*inkStream, link.ID) (ink.Transcript, error)) {
	stream := h.inkStream()
	if stream == nil || stream.transcripts == nil {
		f.reply(protocol.NewInkTranscriptRefusedFrame(opID, pageID, errors.New("ink is unavailable")))
		return
	}
	page, err := link.ParseID(pageID)
	if err != nil {
		f.reply(protocol.NewInkTranscriptRefusedFrame(opID, pageID, fmt.Errorf("%w: page %q: %v", ink.ErrNoSuchPage, pageID, err)))
		return
	}
	transcript, err := ask(stream, page)
	if err != nil {
		f.reply(protocol.NewInkTranscriptRefusedFrame(opID, pageID, err))
		return
	}
	f.reply(protocol.NewInkTranscriptContentFrame(opID, pageID, stream.transcriptOf(transcript)))
}

// handleInkTranscriptDocument makes a new document from the transcript of a page of this channel's
// Digital Note, named for the note and the page, and answers with its uuid.
func (h *WsHandler) handleInkTranscriptDocument(f inboundFrame) {
	var msg protocol.InkTranscriptDocumentFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeInkTranscriptDocument, err)
		return
	}
	fail := func(err error) { f.reply(protocol.NewInkTranscriptDocumentFailedFrame(msg.OpID, err)) }
	stream := h.inkStream()
	if stream == nil || stream.transcripts == nil {
		fail(errors.New("ink is unavailable"))
		return
	}
	page, err := link.ParseID(msg.PageID)
	if err != nil {
		fail(fmt.Errorf("%w: page %q: %v", ink.ErrNoSuchPage, msg.PageID, err))
		return
	}
	name, blocks, err := stream.transcripts.Copy(f.uuid, page)
	if err != nil {
		fail(err)
		return
	}
	uuid, err := h.ServiceProvider.Editor.NewDocument(name, f.uuid, blocks)
	if err != nil {
		logger.Error("ink: making a document from a page's transcript", "container", f.uuid, "page", msg.PageID, "err", err.Error())
		fail(err)
		return
	}
	f.reply(protocol.NewInkTranscriptDocumentResultFrame(msg.OpID, uuid))
}

// handleSetPresenting records Presentation Mode on the session tab and answers
// nothing. It touches no shadow, so it is not mutating and claims no ownership.
func (h *WsHandler) handleSetPresenting(f inboundFrame) {
	var msg protocol.SetPresentingFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeSetPresenting, err)
		return
	}
	h.persistTabPresenting(f.uuid, msg.Presenting)
}

// persistTabMode updates the session tab's mode field so the tab bar renders correctly.
func (h *WsHandler) persistTabMode(uuid, mode string) {
	h.updateSessionTab(uuid, func(t *domain.Tab) { t.Mode = mode })
}

// persistTabPresenting records whether uuid's tab was left in Presentation Mode.
func (h *WsHandler) persistTabPresenting(uuid string, presenting bool) {
	h.updateSessionTab(uuid, func(t *domain.Tab) { t.Presenting = presenting })
}

// updateSessionTab applies change to uuid's session tab and saves the session.
// A uuid with no tab changes nothing.
func (h *WsHandler) updateSessionTab(uuid string, change func(*domain.Tab)) {
	if h.ServiceProvider.State == nil {
		return
	}
	session := h.ServiceProvider.State.LoadSession()
	for i := range session.Tabs {
		if session.Tabs[i].ID == uuid {
			change(&session.Tabs[i])
			break
		}
	}
	_ = h.ServiceProvider.State.SaveSession(session)
}

// handleRetryBlockJob runs one block's job again, in whatever container this channel is bound to.
// A retry the container refuses is answered with an error frame.
func (h *WsHandler) handleRetryBlockJob(f inboundFrame) {
	var msg protocol.RetryBlockJobFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeRetryBlockJob, err)
		return
	}
	if msg.ID == "" {
		h.refuse(f, protocol.TypeRetryBlockJob, errors.New("no block id"))
		return
	}
	if err := h.ServiceProvider.Editor.RetryBlockJob(f.uuid, msg.ID); err != nil {
		logger.Warn("ws: retry-block-job refused", "uuid", f.uuid, "block", msg.ID, "err", err)
		f.reply(protocol.NewErrorFrame(fmt.Sprintf("%s refused: %v", protocol.TypeRetryBlockJob, err)))
	}
}

// handleChatAppendExchange asks a question in this channel's chat. The exchange reaches the client
// as the created block the editor announces, so the handler answers only a refusal.
func (h *WsHandler) handleChatAppendExchange(f inboundFrame) {
	var msg protocol.ChatAppendExchangeFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeChatAppendExchange, err)
		return
	}
	question := make([]domain.SieveBlock, len(msg.Question))
	for i, b := range msg.Question {
		question[i] = b.SieveBlock()
	}
	if _, err := h.ServiceProvider.Editor.AppendExchange(f.uuid, question); err != nil {
		logger.Warn("ws: chat-append-exchange refused", "uuid", f.uuid, "err", err)
		f.reply(protocol.NewErrorFrame(fmt.Sprintf("%s refused: %v", protocol.TypeChatAppendExchange, err)))
	}
}

// OnBlockCreated implements sieve.BlockLifecycleListener.
func (h *WsHandler) OnBlockCreated(uuid, kind, blockID string, attrs map[string]interface{}, markdown string, index int) {
	h.sendTo(uuid, protocol.NewInsertBlockFrame(kind, blockID, attrs, index, markdown))
}

// OnBlockUpdated implements sieve.BlockLifecycleListener.
func (h *WsHandler) OnBlockUpdated(uuid, blockID string, attrs map[string]interface{}) {
	h.sendTo(uuid, protocol.NewBlockAttrsUpdatedFrame(blockID, attrs))
}

// OnBlockReplaced implements block.BlockLifecycleListener.
func (h *WsHandler) OnBlockReplaced(uuid, oldID, newKind, newID string, attrs map[string]interface{}, markdown string) {
	h.sendTo(uuid, protocol.NewReplaceBlockFrame(oldID, newKind, newID, attrs, markdown))
}

// OnBlockRemoved implements block.BlockLifecycleListener.
func (h *WsHandler) OnBlockRemoved(uuid, blockID string) {
	h.sendTo(uuid, protocol.NewRemoveBlockFrame(blockID))
}

// OnOrderChanged implements block.BlockLifecycleListener.
func (h *WsHandler) OnOrderChanged(uuid string, order []string) {
	h.sendTo(uuid, protocol.NewOrderChangedFrame(order))
}

// OnContainerNamed implements editor.ContainerNameListener.
func (h *WsHandler) OnContainerNamed(uuid, name string) {
	h.sendTo(uuid, protocol.NewContainerNamedFrame(name))
}

// TextMarks implements editor.TextMarksNotifier. Marks are a render-back, not an
// ack — nobody asked for them — so they go to uuid's registered owner.
func (h *WsHandler) TextMarks(uuid, feature string, complete bool, blocks []domain.BlockMarks) {
	h.sendTo(uuid, protocol.NewTextMarksFrame(feature, complete, blocks))
}

// Either way the created block reaches the client as a render-back
// (insert-block, or replace-block for a transform); the ack only reports the
// outcome.
func (h *WsHandler) handleExtract(f inboundFrame) {
	var p protocol.ExtractFrame
	if err := json.Unmarshal(f.raw, &p); err != nil {
		h.refuse(f, protocol.TypeExtract, err)
		return
	}

	action := p.Operation
	if action == "" {
		action = block.ActionExtract
	}

	_, _, err := h.ServiceProvider.Editor.CreateBlockFromEntries(
		f.uuid, p.TargetKind, p.Entries, action, p.BlockID)
	if err != nil {
		logger.Warn("ws: extract block failed", "err", err)
		f.reply(protocol.NewErrorFrame(fmt.Sprintf("Failed to extract block: %v", err)))
	}
	if p.OpID != "" {
		f.reply(protocol.NewExtractAckFrame(p.OpID, err))
	}
}

// handleLoad answers with the document this channel is bound to. Finding
// nothing is an ANSWER too — empty content, which the client mounts as an empty
// document — because the editor is already on screen waiting for one.
func (h *WsHandler) handleLoad(f inboundFrame) {
	var msg protocol.LoadFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeLoad, err)
		return
	}

	content, found := documentContent{sp: h.ServiceProvider}.read(f.uuid)
	if !found {
		content = protocol.DocumentContent{Mode: "wysiwyg"}
	}
	reply := protocol.NewLoadContentFrame(content)
	if msg.OpID != "" {
		reply = reply.WithOpID(msg.OpID)
	}
	f.reply(reply)
}

// handlePaste hands a clipboard to the block registry to make sense of. Every
// kind's created blocks arrive as insert-block render-backs — the authoritative
// render signal — so the ack reports only what happened.
func (h *WsHandler) handlePaste(f inboundFrame) {
	var msg protocol.PasteFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypePaste, err)
		return
	}

	// The wire states a paste's landing place as an anchor; this is where it
	// becomes the index every paste path below takes.
	index := h.ServiceProvider.Editor.ResolveAnchor(f.uuid, msg.Anchor)

	if msg.Kind == protocol.PasteKindNativeDrop {
		// The entries name files rather than carrying them: the server reads the
		// bytes off disk. See PasteKindNativeDrop for why that capability is on this
		// wire at all, and allowOrigin for what keeps it off a foreign page's.
		f.reply(protocol.NewPasteAckFrame(msg.OpID,
			h.ServiceProvider.Editor.HandleNativeDrop(f.uuid, msg.Entries, index)))
		return
	}

	if msg.Kind == protocol.PasteKindNativeClipboard {
		// The frame carries no clipboard: the page's DataTransfer was empty, which is
		// exactly the signal (#87), so the server reads the OS clipboard itself. See
		// PasteKindNativeClipboard for why that capability is on this wire at all, and
		// allowOrigin for what keeps it off a foreign page's.
		f.reply(protocol.NewPasteAckFrame(msg.OpID,
			h.ServiceProvider.Editor.HandleNativeClipboard(f.uuid, index)))
		return
	}

	if msg.Kind == protocol.PasteKindSlice {
		if _, err := h.ServiceProvider.Editor.HandlePasteSlice(f.uuid, msg.Slice, index); err != nil {
			logger.Warn("ws: paste slice failed", "uuid", f.uuid, "err", err)
			f.reply(protocol.NewPasteFailedFrame(msg.OpID, err))
			return
		}
		// A slice reconstruction creates several blocks and names none of them: the
		// outcome alone says the server took the clipboard, and the empty identity
		// is the point — there is no single block for a caret to be consumed
		// against.
		f.reply(protocol.NewPasteAckFrame(msg.OpID, block.PasteBlock("", "", "")))
		return
	}

	if msg.Kind == protocol.PasteKindPlace {
		f.reply(protocol.NewPasteAckFrame(msg.OpID,
			h.ServiceProvider.Editor.HandlePlacement(f.uuid, msg.Entries, index)))
		return
	}

	f.reply(protocol.NewPasteAckFrame(msg.OpID,
		h.ServiceProvider.Editor.HandlePaste(f.uuid, msg.Entries, index)))
}

// handleDetectExtractions answers which kinds would accept a selection. It
// creates nothing, so it claims no listener ownership.
func (h *WsHandler) handleDetectExtractions(f inboundFrame) {
	var msg protocol.DetectExtractionsFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeDetectExtractions, err)
		return
	}
	f.reply(protocol.NewDetectExtractionsResultFrame(msg.OpID,
		h.ServiceProvider.Editor.DetectExtractions(f.uuid, msg.SourceKind, msg.Entries)))
}

// handleExport serves the whole document in the requested export format (absent
// means markdown; an unknown format is refused). THIS handler owns the exclusion
// policy — the closure dropping ai-blocks, because prior Q&A is conversation
// rather than document content; another caller may filter differently.
func (h *WsHandler) handleExport(f inboundFrame) {
	var msg protocol.ExportFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeExport, err)
		return
	}
	format := msg.Format
	if format == "" {
		format = block.ExportFormatMarkdown
	}
	generator, ok := block.ExportGenerators{}.Lookup(format)
	if !ok {
		f.reply(protocol.NewErrorFrame(fmt.Sprintf("unsupported export format %q", format)))
		return
	}
	content, err := h.ServiceProvider.Editor.Export(f.uuid,
		func(b domain.SieveBlock) bool { return b.Kind != "ai-block" }, generator)
	if err != nil {
		f.reply(protocol.NewErrorFrame(fmt.Sprintf("export failed: %v", err)))
		return
	}
	f.reply(protocol.NewExportContentFrame(msg.OpID, format, content))
}

// handleFocus records that the user is dwelling on this document — as the
// document's own durable count, and as the run's volatile "this is what is being
// read", which anything deriving from the open document follows. It answers
// nothing: the count is read from the meta panel, never from this frame.
func (h *WsHandler) handleFocus(f inboundFrame) {
	h.ServiceProvider.Editor.SetFocusedDocument(f.uuid)
	if h.ServiceProvider.State != nil && h.ServiceProvider.State.LoadSession().ShowsNonDocument(f.uuid) {
		return
	}
	doc, err := h.ServiceProvider.Documents.LoadByUUID(f.uuid)
	if err != nil {
		logger.Debug("ws: focus for an unknown document", "uuid", f.uuid, "err", err)
		return
	}
	h.ServiceProvider.Documents.IncrementFocusCount(doc)
}

// handleSessionScroll persists one tab's scroll offset. It lives on the
// workspace wire because the tab it names may be any tab, open document or not,
// and a SERVED frame answers nothing: this is caret-class state, so there is no
// shared UI change to broadcast. A tab closed mid-flight is a harmless no-op —
// but a frame that could not be read at all is refused out loud, like every
// other unservable frame.
func (h *WsHandler) handleSessionScroll(f inboundFrame) {
	var msg protocol.SessionScrollFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeSessionScroll, err)
		return
	}
	if msg.ID == "" {
		h.refuse(f, protocol.TypeSessionScroll, errors.New("no tab id"))
		return
	}
	if h.ServiceProvider.State == nil {
		return
	}
	session := h.ServiceProvider.State.LoadSession()
	for i, t := range session.Tabs {
		if t.ID == msg.ID {
			session.Tabs[i].Scroll = msg.Scroll
			_ = h.ServiceProvider.State.SaveSession(session)
			return
		}
	}
}

// handleSpellIgnore and handleSpellLearn accept one word — for this run, or for
// good. Both answer nothing: the effect a client can see is the marks that
// follow on each document's own channel, pushed for every open document rather
// than only the one the word was ignored in.
func (h *WsHandler) handleSpellIgnore(f inboundFrame) {
	var msg protocol.SpellIgnoreFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeSpellIgnore, err)
		return
	}
	if h.ServiceProvider.Spell != nil {
		h.ServiceProvider.Spell.Ignore(msg.Word)
	}
}

func (h *WsHandler) handleSpellLearn(f inboundFrame) {
	var msg protocol.SpellLearnFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeSpellLearn, err)
		return
	}
	if h.ServiceProvider.Spell != nil {
		h.ServiceProvider.Spell.Learn(msg.Word)
	}
}

// handleWorkspaceFeatureControl switches a workspace-wide text-service feature.
// Spelling's toggle is persisted FIRST: the setting is what a restart reads, and
// applying a state that failed to persist would leave the toolbar and the file
// disagreeing after one.
//
// A refusal is LOGGED rather than replied to. The workspace wire is shared by
// every tenant and answers nothing uncorrelated, so a feature word nothing
// serves is a client bug to read in the log, not a frame to invent.
func (h *WsHandler) handleWorkspaceFeatureControl(f inboundFrame) {
	msg, ok := h.featureControl(f)
	if !ok {
		return
	}
	if msg.Feature == domain.FeatureSpellCheck {
		if state := h.ServiceProvider.State; state != nil {
			if err := state.SaveSettings(state.LoadSettings().WithSpellcheck(msg.Enabled)); err != nil {
				logger.Error("ws: could not persist the spellcheck setting", "err", err)
			}
		}
	}
	if h.ServiceProvider.Inspection == nil {
		return
	}
	if err := h.ServiceProvider.Inspection.SetWorkspaceFeature(msg.Feature, msg.Enabled, msg.Parameters); err != nil {
		logger.Warn("ws: feature-control dropped", "feature", msg.Feature, "err", err)
	}
}

// handleDocumentFeatureControl switches a feature for THIS document alone. The
// refusal is answered here, unlike on the workspace wire: a document channel
// already carries error frames for the frames it could not serve, and a dialog
// that asked for a feature is waiting to be told it cannot have one.
func (h *WsHandler) handleDocumentFeatureControl(f inboundFrame) {
	msg, ok := h.featureControl(f)
	if !ok {
		return
	}
	if h.ServiceProvider.Inspection == nil {
		return
	}
	if err := h.ServiceProvider.Inspection.SetDocumentFeature(f.uuid, msg.Feature, msg.Enabled, msg.Parameters); err != nil {
		logger.Warn("ws: feature-control refused", "uuid", f.uuid, "feature", msg.Feature, "err", err)
		f.reply(protocol.NewErrorFrame(fmt.Sprintf("%s refused: %v", protocol.TypeFeatureControl, err)))
	}
}

// featureControl reads a control frame, refusing an unreadable one the way every
// other unservable payload is refused.
func (h *WsHandler) featureControl(f inboundFrame) (protocol.FeatureControlFrame, bool) {
	var msg protocol.FeatureControlFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeFeatureControl, err)
		return msg, false
	}
	return msg, true
}

// replyTo sends a correlated reply REQUESTER-AFFINELY, per the ownership rule
// (acks→requester, render-backs→registered owner). Every correlated workspace
// reply is ack-shaped, so it goes back on the socket the request arrived on: the
// registered workspace owner may have changed since (a dev-server tab
// registering beside the app window silently deposes it — that stole two live
// /btw answers on 2026-07-26). Only when the requester is gone (reconnect) does
// it fall back to the current workspace owner, so a long-running reply still
// lands somewhere useful.
//
// EVERY workspace-frame handler must reply through here. Reaching for
// sendTo(workspaceChannelKey) directly is precisely the bug.
func (h *WsHandler) replyTo(requester *wsConn, frame interface{}) {
	if requester != nil && !requester.closed.Load() {
		requester.write(frame)
		return
	}
	h.sendTo(workspaceChannelKey, frame)
}

// handleCommand dispatches a command frame, replying requester-affinely.
func (h *WsHandler) handleCommand(f inboundFrame) {
	var env protocol.CommandFrame
	if err := json.Unmarshal(f.raw, &env); err != nil {
		h.refuse(f, protocol.TypeCommand, err)
		return
	}
	if env.CorrelationID == "" {
		h.refuse(f, protocol.TypeCommand, errCorrelationless)
		return
	}
	emit := func(o command.Outcome) {
		frame := protocol.NewCommandResultFrame(env.CorrelationID, env.Cmd, o.Status)
		if o.Block != nil {
			frame = frame.WithBlock(o.Block.Kind, o.Block.Attrs)
		}
		if o.Err != "" {
			frame = frame.WithError(o.Err)
		}
		h.replyTo(f.conn, frame)
	}
	reg := h.ServiceProvider.Commands
	if reg == nil {
		emit(command.Outcome{Status: command.StatusError, Err: "commands unavailable"})
		return
	}
	// The Context is assembled HERE, at the wire edge, from ALL of the envelope's
	// context-bearing fields — the lens-authored `context` JSON and the
	// composer-authored `attachments` and `body`.
	reg.Dispatch(env.Cmd, env.Family, env.Args.Text,
		command.NewContext(env.Context, env.Attachments, h.commandBody(env.Body)),
		env.CorrelationID, emit)
}

// commandBody projects the envelope's composed message into the command plane's
// own block vocabulary. It is the ONE crossing between the two, so a command
// never holds a protocol type and stays wire-blind.
func (h *WsHandler) commandBody(blocks []protocol.CommandBlock) command.Blocks {
	if len(blocks) == 0 {
		return nil
	}
	body := make(command.Blocks, 0, len(blocks))
	for _, b := range blocks {
		if b.Kind == "" {
			continue // nothing names what this block is, so nothing can render it
		}
		body = append(body, command.Block{Kind: b.Kind, Attrs: b.Attrs})
	}
	return body
}

// The client-supplied mention limit is floored and capped to these.
const (
	mentionDefaultLimit = 8
	mentionMaxLimit     = 25
)

// handleMentionQuery answers the `@`-picker's typeahead from the Router's
// enumeration face.
func (h *WsHandler) handleMentionQuery(f inboundFrame) {
	var msg protocol.MentionQueryFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeMentionQuery, err)
		return
	}
	if msg.CorrelationID == "" {
		h.refuse(f, protocol.TypeMentionQuery, errCorrelationless)
		return
	}
	limit := msg.Limit
	if limit <= 0 {
		limit = mentionDefaultLimit
	}
	if limit > mentionMaxLimit {
		limit = mentionMaxLimit
	}

	var candidates []domain.Candidate
	if h.ServiceProvider.Search != nil && strings.TrimSpace(msg.Q) != "" {
		candidates = h.ServiceProvider.Search.Search(h.mentionCriteria(msg.Q, limit))
	}
	h.replyTo(f.conn, protocol.NewMentionResultFrame(msg.CorrelationID, candidates))
}

// mentionCriteria is what the `@` picker asks for: anything durable whose name,
// summary, tags or content hold the query. A reference outlives the moment it
// was made, so it is never offered what has not proven durable.
func (h *WsHandler) mentionCriteria(q string, limit int) domain.SearchCriteria {
	return domain.SearchCriteria{
		Terms:       q,
		Fields:      domain.SearchFields{domain.SearchName, domain.SearchSummary, domain.SearchTags, domain.SearchContent},
		DurableOnly: true,
		Limit:       limit,
	}
}

// handleMentionResolve answers "where does this coordinate open?" from the
// Router's navigation face — the sibling of handleMentionQuery's enumeration.
func (h *WsHandler) handleMentionResolve(f inboundFrame) {
	var msg protocol.MentionResolveFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeMentionResolve, err)
		return
	}
	if msg.CorrelationID == "" {
		h.refuse(f, protocol.TypeMentionResolve, errCorrelationless)
		return
	}
	target, err := h.resolveTarget(msg.URI)
	if err != nil {
		h.replyTo(f.conn, protocol.NewMentionUnresolvedFrame(msg.CorrelationID, msg.URI, err))
		return
	}
	h.replyTo(f.conn, protocol.NewMentionResolvedFrame(msg.CorrelationID, msg.URI, target))
}

// handleDraftPaste builds the blocks a paste into a draft makes and answers
// them. A paste that makes none (no image, an unknown container, a failed mint)
// answers an empty list, which the client reads as "paste natively".
func (h *WsHandler) handleDraftPaste(f inboundFrame) {
	var msg protocol.DraftPasteFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeDraftPaste, err)
		return
	}
	if msg.CorrelationID == "" {
		h.refuse(f, protocol.TypeDraftPaste, errCorrelationless)
		return
	}
	var blocks []block.FrontendBlock
	if h.ServiceProvider.Editor != nil && msg.Container != "" {
		blocks = h.ServiceProvider.Editor.DraftPaste(msg.Container, msg.Items, msg.Native)
	}
	h.replyTo(f.conn, protocol.NewDraftPastedFrame(msg.CorrelationID, blocks))
}

// resolveTarget asks the Router where an address opens, treating an unwired
// Router as a refusal rather than a panic — the same unconfigured floor
// handleMentionQuery answers an empty list on.
func (h *WsHandler) resolveTarget(uri string) (domain.OpenTarget, error) {
	if h.ServiceProvider.Nodes == nil {
		return domain.OpenTarget{}, errors.New("address resolution is unavailable")
	}
	return h.ServiceProvider.Nodes.Target(uri)
}

func (h *WsHandler) handleCommandCancel(f inboundFrame) {
	var msg protocol.CommandCancelFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeCommandCancel, err)
		return
	}
	if msg.CorrelationID == "" {
		h.refuse(f, protocol.TypeCommandCancel, errCorrelationless)
		return
	}
	if h.ServiceProvider.Commands != nil {
		h.ServiceProvider.Commands.Cancel(msg.CorrelationID)
	}
}
