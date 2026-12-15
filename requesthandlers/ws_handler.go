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
	"sieve/sieve/protocol"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
)

// WsHandler serves the workspace WebSocket wire the app window holds. Every
// inbound frame is dispatched through protocol.Registry, so a type word the
// contract does not carry on the workspace channel cannot reach a handler at
// all.
type WsHandler struct {
	ServiceProvider *sieve.ServiceProvider
	upgrader        websocket.Upgrader
	registry        *protocol.Registry
	broadcast       *WorkspaceBroadcast
	token           string // the run's upgrade credential; empty refuses every dial
	workspaceFrames map[string]frameHandler
	channelsMu      sync.RWMutex
	channels        map[string]*wsConn // the workspace sentinel -> the LATEST connection's channel
	originLogged    sync.Once          // the first upgrade's Origin is logged once per run
}

// wsConn identifies one live connection's write channel. The workspace channel
// belongs to the LATEST registrant: a stale connection dying after its
// successor registered must not evict the successor's channel.
type wsConn struct {
	write func(interface{})
	// closed marks the conn's reader as torn down. Command emits check it to
	// stay requester-affine (reply to the socket the command arrived on) while
	// still falling back to the current workspace owner once the requester dies —
	// without it, a co-claimant workspace socket (dev-server tab + app window)
	// that re-registers the sentinel mid-job silently swallows the reply.
	closed atomic.Bool
	// reading is set once the connection's handler has finished connecting it
	// and reads its frames: whatever the handler sends a socket as it connects
	// has been sent.
	reading atomic.Bool
}

// inboundFrame is one frame as it arrived: the bytes to decode and the
// connection that sent it.
type inboundFrame struct {
	conn *wsConn
	raw  []byte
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

// unregister removes uuid's channel ONLY if c still owns it, and reports
// whether it did. A stale connection (owner == a successor) touches nothing.
func (h *WsHandler) unregister(uuid string, c *wsConn) bool {
	h.channelsMu.Lock()
	defer h.channelsMu.Unlock()
	if h.channels[uuid] != c {
		return false
	}
	delete(h.channels, uuid)
	return true
}

// sendTo writes v to uuid's CURRENT channel, if any.
func (h *WsHandler) sendTo(uuid string, v interface{}) {
	h.channelsMu.RLock()
	c := h.channels[uuid]
	h.channelsMu.RUnlock()
	if c != nil {
		c.write(v)
	}
}

// workspaceChannelKey is the workspace channel's key in the channels map.
const workspaceChannelKey = "__workspace__"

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

		h.dispatch(channel, handlers, msg.Type, inboundFrame{conn: c, raw: raw})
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
	logger.Warn("ws: unreadable frame payload", "type", frameType, "err", err)
	f.reply(protocol.NewErrorFrame(fmt.Sprintf("%s frame is unreadable: %v", frameType, err)))
}

// allowOrigin is the upgrade gate on the wire: default-deny, admitting only
// the app's own window and local non-browser clients.
//
// It is load-bearing rather than hygiene. The wires ride the loopback listener
// (WebKitGTK cannot carry a WebSocket upgrade over the app's custom scheme), and
// a loopback listener is reachable from any page the user happens to open in a
// real browser — the classic cross-site-WebSocket hijack, which the same-origin
// policy does NOT stop. The workspace wire runs commands and answers searches,
// so an allow-all check hands those to any web page the user visits.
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
	// Which containers are edited is pushed the same way, for the same reason.
	h.broadcast.tellEdited(ch.write)

	h.readLoop(conn, protocol.ChannelWorkspace, h.workspaceFrames, ch)
}

// handlePing answers the liveness probe on either wire.
func (h *WsHandler) handlePing(f inboundFrame) {
	f.reply(protocol.NewPongFrame())
}

// updateSessionTab applies change to uuid's session tab and saves the session.
// A uuid with no tab changes nothing. change runs inside StateService.UpdateSession's
// edit and is bound as edit is.
func (h *WsHandler) updateSessionTab(uuid string, change func(*domain.Tab)) {
	if h.ServiceProvider.State == nil {
		return
	}
	if _, err := h.ServiceProvider.State.UpdateSession(func(session *domain.Session) {
		for i := range session.Tabs {
			if session.Tabs[i].ID == uuid {
				change(&session.Tabs[i])
				return
			}
		}
	}); err != nil {
		logger.Error("ws: could not update the session tab", "uuid", uuid, "err", err)
	}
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
	h.updateSessionTab(msg.ID, func(t *domain.Tab) { t.Scroll = msg.Scroll })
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
			if _, err := state.UpdateSettings(func(settings *domain.Settings) {
				*settings = settings.WithSpellcheck(msg.Enabled)
			}); err != nil {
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
	var candidates []domain.Candidate
	if h.ServiceProvider.Search != nil && strings.TrimSpace(msg.Q) != "" {
		candidates = h.ServiceProvider.Search.Search(h.mentionCriteria(msg.Q))
	}
	h.replyTo(f.conn, protocol.NewMentionResultFrame(msg.CorrelationID, candidates))
}

// mentionCriteria is what the `@` picker asks for: everything durable whose
// name holds the query, with no limit, so every row holds what was typed and
// the picker offers every match, ranked. A reference outlives the moment it was
// made, so it is never offered what has not proven durable.
func (h *WsHandler) mentionCriteria(q string) domain.SearchCriteria {
	return domain.SearchCriteria{
		Terms:       q,
		Fields:      domain.SearchFields{domain.SearchName},
		DurableOnly: true,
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
