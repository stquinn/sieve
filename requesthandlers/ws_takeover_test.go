package requesthandlers

import (
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"net/http/httptest"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"sieve/sieve"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/editor"
	"sieve/sieve/ink"
	"sieve/sieve/ink/radio"
	"sieve/sieve/notebook"
	"sieve/sieve/protocol"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// newWsTestServer boots the REAL WS handler + EditorService over a temp store
// and returns the server plus a seeded document uuid. No wails devserver in
// the middle (its nil wsHandler panics on external WS upgrades — see
// TECH-DEBT), so this exercises exactly what the app's webview exercises.
func newWsTestServer(t *testing.T) (*httptest.Server, *sieve.ServiceProvider, *WsHandler, string) {
	t.Helper()
	return newWsTestServerWithDebounce(t, 0)
}

// newWsTestServerWithDebounce is newWsTestServer with the autosave delay chosen
// by the caller (0 = the 30s production default). A test that must observe the
// BACKGROUND flush — not one it asked for — needs the timer to fire inside its
// own patience.
func newWsTestServerWithDebounce(t *testing.T, debounce time.Duration) (*httptest.Server, *sieve.ServiceProvider, *WsHandler, string) {
	t.Helper()
	return newWsTestServerWithJobs(t, debounce, nil)
}

// testSpellService parses the 80,000-word dictionary ONCE per test binary. Every
// harness server shares it, so wiring spelling into the harness costs one parse
// rather than one per test.
var testSpellService = sync.OnceValue(func() *services.SpellService {
	// No user dictionary: the harness has no state store to persist one into, and
	// nothing here teaches the checker a word.
	return services.NewSpellService(nil)
})

// newWsTestServerWithJobs is newWsTestServerWithDebounce for a test that needs
// the workspace broadcast wired to a real JobsSource (jobs-changed frames) —
// jobs is now a constructor argument on WorkspaceBroadcast, not a settable
// field, so a caller who needs one must supply it here rather than poking
// h.broadcast after the fact.
func newWsTestServerWithJobs(t *testing.T, debounce time.Duration, jobs JobsSource) (*httptest.Server, *sieve.ServiceProvider, *WsHandler, string) {
	t.Helper()
	return newWsTestServerOver(t, debounce, jobs, newTestFileStore(t), nil, testSpellService())
}

// newTestFileStore is a FileStore over a temp dir.
func newTestFileStore(t *testing.T) *filestore.FileStore {
	t.Helper()
	fs, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	return fs
}

// containerRig is the services of every kind of container over one store, the state, and an editor
// over them, wired as the composition root wires them: the editor opens what services.Containers
// says a uuid names, writes each container through its own service and hears every notebook write.
// Its sessions are closed, and its notebooks stop syncing, when the test ends.
type containerRig struct {
	state      services.StateService
	ds         *services.DocumentService
	chats      *services.ChatService
	notebooks  notebook.NotebookService
	containers *services.Containers
	es         *editor.EditorService
	registry   *block.Registry
}

// newTestRegistry is a registry of the prose kind: the production baseline a
// test registers the kinds it reads in beside.
func newTestRegistry() *block.Registry {
	r := block.NewRegistry()
	r.Register(processors.NewProseProcessor(r))
	return r
}

// newContainerRig is the containerRig over fs, whose notebooks sync from the tablets tablets
// reaches, or from none when it is nil, and are wired as each of wire leaves them; debounce is the
// editor's autosave, 0 the default.
func newContainerRig(t *testing.T, fs store.Store, debounce time.Duration, tablets radio.Radio, wire ...func(*notebook.Wiring)) containerRig {
	t.Helper()
	registry := newTestRegistry()
	ds, err := services.NewDocumentService(fs, block.NewDocumentCodec(registry))
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	state, err := services.NewStateService(fs, "", nil, nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	notebooks := notebooksOver(t, fs, registry, state, tablets, wire...)
	chats, err := services.NewChatService(fs, block.NewChatCodec(registry))
	if err != nil {
		t.Fatalf("NewChatService: %v", err)
	}
	containers := services.NewContainers(fs, map[string]services.ContainerService{store.TypeDocument: ds, store.TypeChat: chats, store.TypeNotebook: notebooks})
	es := editor.NewEditorService(ds, state, registry, debounce)
	es.SetChats(chats)
	es.SetNotebooks(notebooks)
	es.SetContainers(containers)
	notebooks.SetChangeListener(es)
	notebooks.SetPageJobs(es)
	t.Cleanup(es.Stop)
	return containerRig{state: state, ds: ds, chats: chats, notebooks: notebooks, containers: containers, es: es, registry: registry}
}

// notebooksOver is the notebook service over fs, registry and state, syncing from the tablets
// tablets reaches, or from none when it is nil, wired as each of wire leaves it, and stopped when
// the test ends.
func notebooksOver(t *testing.T, fs store.Store, registry *block.Registry, state services.StateService, tablets radio.Radio, wire ...func(*notebook.Wiring)) notebook.NotebookService {
	t.Helper()
	w := notebook.Wiring{Format: block.NewNotebookCodec(), Registry: registry, Ink: ink.NewInkService(tablets, nil), Settings: state,
		Staging: notebook.NewNoteStaging(t.TempDir())}
	for _, wired := range wire {
		wired(&w)
	}
	notebooks, err := notebook.NewNotebookService(fs, w)
	if err != nil {
		t.Fatalf("NewNotebookService: %v", err)
	}
	t.Cleanup(notebooks.Stop)
	return notebooks
}

// newTestProvider is the services of a Sieve over fs as the composition root wires them, without
// the inspection engine: every kind of container, its notebooks synced from the tablets tablets
// reaches (nil for none) and wired as each of wire leaves them, an editor over them whose autosave
// is debounce (0 the default), and the state. It starts nothing, so it can be built inside a
// synctest bubble.
func newTestProvider(t *testing.T, fs store.Store, debounce time.Duration, tablets radio.Radio, wire ...func(*notebook.Wiring)) *sieve.ServiceProvider {
	t.Helper()
	rig := newContainerRig(t, fs, debounce, tablets, wire...)
	return &sieve.ServiceProvider{Registry: rig.registry, Store: fs, Documents: rig.ds, Notebooks: rig.notebooks, Chats: rig.chats, Containers: rig.containers, Editor: rig.es, State: rig.state}
}

// newWsTestServerOver is newWsTestServerWithJobs over the store fs, its notebooks synced from the
// tablets tablets reaches (nil for none) and wired as each of wire leaves them, checking spelling
// with spell: testSpellService, or a service of its own for a test that changes what the checker
// accepts.
func newWsTestServerOver(t *testing.T, debounce time.Duration, jobs JobsSource, fs store.Store, tablets radio.Radio, spell *services.SpellService, wire ...func(*notebook.Wiring)) (*httptest.Server, *sieve.ServiceProvider, *WsHandler, string) {
	t.Helper()
	sp := newTestProvider(t, fs, debounce, tablets, wire...)
	es, ds := sp.Editor, sp.Documents
	// The composition root's own wiring, minus the settings read: every producer
	// the app registers, spelling switched on, and the editor observing the engine
	// back. Registration goes through the root's own method so a producer added
	// there is a producer this harness serves.
	sp.Inspection = editor.NewInspectionEngine(es)
	sp.RegisterInspectors(spell)
	if err := sp.Inspection.SetWorkspaceFeature(sp.Spell.Feature(), true, nil); err != nil {
		t.Fatalf("enable spelling: %v", err)
	}
	es.SetInspectionEngine(sp.Inspection)
	es.SetFocusListener(sp.Inspection)
	h := NewWsHandler(sp, NewWorkspaceBroadcast(jobs, sp), testWSToken)
	h.broadcast.hearContainers(sp)
	r := chi.NewRouter()
	h.RegisterPaths(r)
	srv := httptest.NewServer(r)
	serveSockets(srv, h)
	t.Cleanup(srv.Close)
	// LIFO: runs BEFORE srv.Close — flush every shadow while the store dir is
	// alive, so no handler-teardown write races the TempDir removal.
	t.Cleanup(es.Stop)

	doc := newBuffer(t, ds)
	doc, err := ds.Save(doc)
	if err != nil {
		t.Fatalf("Save doc: %v", err)
	}
	return srv, sp, h, doc.UUID()
}

// closeAndSettle closes a conn and waits for its server-side teardown (owner
// flush) to finish, so later store reads/removals don't race it. The handler
// closes its end of the connection only after that teardown, so the wait is for
// the connection to end, however long the flush takes, up to frameWait.
func closeAndSettle(c *websocket.Conn) {
	_ = c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
	raw := c.NetConn()
	_ = raw.SetReadDeadline(time.Now().Add(frameWait))
	_, _ = io.Copy(io.Discard, raw)
	_ = c.Close()
}

// servedSockets is the socket handler behind each test server, by server.
var servedSockets sync.Map

// serveSockets records h as the socket handler behind srv, for dialWS.
func serveSockets(srv *httptest.Server, h *WsHandler) { servedSockets.Store(srv, h) }

// socketsOf is the socket handler recorded behind srv (serveSockets).
func socketsOf(t *testing.T, srv *httptest.Server) *WsHandler {
	t.Helper()
	served, ok := servedSockets.Load(srv)
	if !ok {
		t.Fatal("dial: no socket handler is recorded for this server (serveSockets)")
	}
	return served.(*WsHandler)
}

// awaitReading waits until latest answers a connection other than before whose
// handler is reading: the socket just dialled, connected. It reads nothing from
// the socket, so whatever the server sent it as it connected is still to read.
func awaitReading(t *testing.T, before *wsConn, latest func() *wsConn) {
	t.Helper()
	for deadline := time.Now().Add(frameWait); ; time.Sleep(time.Millisecond) {
		if c := latest(); c != nil && c != before && c.reading.Load() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("dial: the server did not finish connecting the socket")
		}
	}
}

// dialWS is a document socket for uuid that the server has finished connecting:
// its channel is registered, its container is open, and a frame pushed to uuid
// from here on reaches it.
func dialWS(t *testing.T, srv *httptest.Server, uuid string) *websocket.Conn {
	t.Helper()
	h := socketsOf(t, srv)
	channel := func() *wsConn {
		h.channelsMu.RLock()
		defer h.channelsMu.RUnlock()
		return h.channels[uuid]
	}
	before := channel()
	c, _, err := wsDialer().Dial(wsAddr(srv, "/api/ws/document/"+uuid), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	awaitReading(t, before, channel)
	return c
}

func createProseOp(uuid, token string) string {
	return `{"type":"block-op","uuid":"` + uuid + `","op":{"type":"create-block","kind":"prose","attrs":{"content":"probe"},"token":"` + token + `"}}`
}

func expectMessage(t *testing.T, c *websocket.Conn, needle string, timeout time.Duration) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(timeout))
	for {
		_, raw, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("expected %q render-back, got read error: %v", needle, err)
		}
		if strings.Contains(string(raw), needle) {
			return
		}
	}
}

// expectNoMessage asserts needle does NOT arrive on c within the window. Other
// traffic (e.g. a correlated pong) is drained and ignored; only needle fails it.
func expectNoMessage(t *testing.T, c *websocket.Conn, needle string, within time.Duration) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(within))
	for {
		_, raw, err := c.ReadMessage()
		if err != nil {
			return // read deadline / close: needle never arrived — good
		}
		if strings.Contains(string(raw), needle) {
			t.Fatalf("expected NO %q on this conn, but it arrived: %s", needle, string(raw))
		}
	}
}

// Control: a single connection creating a block MUST receive the insert-block
// render-back. Validates the harness before the race assertion means anything.
func TestWS_SingleConnReceivesInsertBlock(t *testing.T) {
	srv, _, _, uuid := newWsTestServer(t)
	c := dialWS(t, srv, uuid)

	if err := c.WriteMessage(websocket.TextMessage, []byte(createProseOp(uuid, "tok-ctl"))); err != nil {
		t.Fatalf("write: %v", err)
	}
	expectMessage(t, c, `"insert-block"`, 2*time.Second)
}

// THE RACE (user-reported, wails dev): a stale connection's teardown runs
// AFTER its successor registered. The stale defer must NOT evict the
// successor's channel — render-backs must keep flowing to the live conn.
func TestWS_StaleTeardownMustNotEvictSuccessorChannel(t *testing.T) {
	srv, _, _, uuid := newWsTestServer(t)

	a := dialWS(t, srv, uuid) // will become stale
	if err := a.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","uuid":"`+uuid+`"}`)); err != nil {
		t.Fatalf("write barrier A: %v", err)
	}
	expectMessage(t, a, `"pong"`, 5*time.Second)

	b := dialWS(t, srv, uuid) // takeover: the live connection
	if err := b.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","uuid":"`+uuid+`"}`)); err != nil {
		t.Fatalf("write barrier B: %v", err)
	}
	expectMessage(t, b, `"pong"`, 5*time.Second)

	closeAndSettle(a) // let A's server goroutine run its (stale) defers

	if err := b.WriteMessage(websocket.TextMessage, []byte(createProseOp(uuid, "tok-race"))); err != nil {
		t.Fatalf("write: %v", err)
	}
	expectMessage(t, b, `"insert-block"`, 2*time.Second)
}

// Same race, second blast radius: the stale defer must NOT close the shadow
// the successor is using — a doc-update + flush through the live conn must
// reach disk ("lost updates" in the user report).
func TestWS_StaleTeardownMustNotCloseSuccessorShadow(t *testing.T) {
	srv, sp, _, uuid := newWsTestServer(t)

	// The save barrier: a flush answers nothing on the document wire, so the
	// workspace fact is how this test knows the write finished before it reads
	// the store.
	workspace := dialWorkspaceWS(t, srv)
	defer workspace.Close()

	a := dialWS(t, srv, uuid)
	if err := a.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","uuid":"`+uuid+`"}`)); err != nil {
		t.Fatalf("write barrier A: %v", err)
	}
	expectMessage(t, a, `"pong"`, 5*time.Second)

	b := dialWS(t, srv, uuid)
	if err := b.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","uuid":"`+uuid+`"}`)); err != nil {
		t.Fatalf("write barrier B: %v", err)
	}
	expectMessage(t, b, `"pong"`, 5*time.Second)

	closeAndSettle(a)

	update := `{"type":"doc-update","uuid":"` + uuid + `","markdown":"survived-the-race"}`
	if err := b.WriteMessage(websocket.TextMessage, []byte(update)); err != nil {
		t.Fatalf("write doc-update: %v", err)
	}
	flush := `{"type":"flush","uuid":"` + uuid + `"}`
	if err := b.WriteMessage(websocket.TextMessage, []byte(flush)); err != nil {
		t.Fatalf("write flush: %v", err)
	}
	readUntilSaved(t, workspace, uuid, 2*time.Second)

	// Sequence teardown BEFORE reading the store: close the shadow explicitly
	// so the disk flush finishes synchronously and the read below doesn't race it.
	sp.Editor.Close(uuid)

	doc, err := sp.Documents.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("load after flush: %v", err)
	}
	if !strings.Contains(string(doc.Body()), "survived-the-race") {
		t.Fatalf("update lost — stale teardown closed the successor's shadow; body: %q", string(doc.Body()))
	}
}

// CLAIM-ON-WRITE (user-reported, dev-server tab + app window on one uuid): the
// LATER registrant (A) owns the channel, but a mutating frame arrives on the
// OTHER live socket (B). B must re-claim ownership so the frame's synchronous
// render-back lands on B — the acting window — not on the co-claimant A. B is
// dialled FIRST so A is the registered owner at the moment B writes; that is the
// exact race.
//
// A feature-control frame is one of them. Most change nothing, but a feature's
// parameters can carry an imperative it obeys against the document, and the
// render-backs that follow are as synchronous as any op's — so the frame claims
// like an op rather than being read as the switch it usually is.
func TestWS_MutatingFrameClaimsListener(t *testing.T) {
	const replaceAll = `{"type":"feature-control","feature":"find","enabled":true,` +
		`"parameters":{"term":"the","replacement":"a","replaceAll":true}}`

	cases := []struct {
		name, body, echo string
		frame            func(uuid string) string
	}{
		{
			name:  "a granular op",
			frame: func(uuid string) string { return createProseOp(uuid, "tok-claim") },
			echo:  protocol.TypeInsertBlock,
		},
		{
			name:  "a feature-control carrying an imperative",
			body:  "the cat sat on the mat",
			frame: func(string) string { return replaceAll },
			echo:  protocol.TypeReplaceBlock,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, sp, h, uuid := newWsTestServer(t)
			if tc.body != "" {
				seedBody(t, sp, uuid, tc.body)
			}

			b := dialWS(t, srv, uuid) // acting window (registers first)
			if err := b.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","uuid":"`+uuid+`"}`)); err != nil {
				t.Fatalf("write barrier B: %v", err)
			}
			expectMessage(t, b, `"pong"`, 5*time.Second)

			a := dialWS(t, srv, uuid) // co-claimant, ends up the registered owner
			if err := a.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","uuid":"`+uuid+`"}`)); err != nil {
				t.Fatalf("write barrier A: %v", err)
			}
			expectMessage(t, a, `"pong"`, 5*time.Second)

			// Sanity: A is the registered owner before B writes.
			if err := b.WriteMessage(websocket.TextMessage, []byte(tc.frame(uuid))); err != nil {
				t.Fatalf("write %s: %v", tc.name, err)
			}
			// B must receive its own render-back (proves the claim); A must not.
			expectMessage(t, b, `"`+tc.echo+`"`, 2*time.Second)

			// And subsequent unsolicited sendTo(uuid) render-backs now route to B.
			h.sendTo(uuid, map[string]string{"type": "probe-owner-b"})
			expectMessage(t, b, "probe-owner-b", 2*time.Second)
			pingBarrier(t, b) // B's frame has been handled whole
			ahead := pingBarrier(t, a)
			if heard := append(ofType(ahead, tc.echo), ofType(ahead, "probe-owner-b")...); len(heard) != 0 {
				t.Errorf("the deposed socket heard %v", heard)
			}

			closeAndSettle(a)
		})
	}
}

// A NON-mutating frame (ping heartbeat) from the non-registered socket must NOT
// steal ownership — a backgrounded stale tab proving liveness is not a human
// edit. A stays the listener; its render-backs keep flowing to A, not B.
func TestWS_NonMutatingFrameDoesNotClaim(t *testing.T) {
	srv, _, h, uuid := newWsTestServer(t)

	b := dialWS(t, srv, uuid) // registers first
	if err := b.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","uuid":"`+uuid+`"}`)); err != nil {
		t.Fatalf("write barrier B: %v", err)
	}
	expectMessage(t, b, `"pong"`, 5*time.Second)

	a := dialWS(t, srv, uuid) // registered owner
	if err := a.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","uuid":"`+uuid+`"}`)); err != nil {
		t.Fatalf("write barrier A: %v", err)
	}
	expectMessage(t, a, `"pong"`, 5*time.Second)

	if err := b.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","uuid":"`+uuid+`"}`)); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	expectMessage(t, b, `"pong"`, 5*time.Second) // correlated reply, not a claim

	// Ownership unchanged: an unsolicited render-back still routes to A.
	h.sendTo(uuid, map[string]string{"type": "probe-owner-a"})
	expectMessage(t, a, "probe-owner-a", 5*time.Second)
	if heard := ofType(pingBarrier(t, b), "probe-owner-a"); len(heard) != 0 {
		t.Errorf("the socket that only pinged heard %v", heard)
	}

	closeAndSettle(a)
}

// Compose claim-on-write with the 6e2ccfc ownership guard: after B claims via a
// mutating frame, the DEPOSED A dying must NOT unregister B or close B's shadow.
// Mirrors TestWS_StaleTeardownMustNot* but with B taking ownership by WRITE
// rather than by being the later registrant.
func TestWS_ClaimComposesWithStaleTeardownGuard(t *testing.T) {
	srv, sp, h, uuid := newWsTestServer(t)

	// The save barrier — see TestWS_StaleTeardownMustNotCloseSuccessorShadow.
	workspace := dialWorkspaceWS(t, srv)
	defer workspace.Close()

	b := dialWS(t, srv, uuid) // acting window (registers first)
	if err := b.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","uuid":"`+uuid+`"}`)); err != nil {
		t.Fatalf("write barrier B: %v", err)
	}
	expectMessage(t, b, `"pong"`, 5*time.Second)

	a := dialWS(t, srv, uuid) // registered owner, about to be deposed
	if err := a.WriteMessage(websocket.TextMessage, []byte(`{"type":"ping","uuid":"`+uuid+`"}`)); err != nil {
		t.Fatalf("write barrier A: %v", err)
	}
	expectMessage(t, a, `"pong"`, 5*time.Second)

	if err := b.WriteMessage(websocket.TextMessage, []byte(createProseOp(uuid, "tok-compose"))); err != nil {
		t.Fatalf("write block-op: %v", err)
	}
	expectMessage(t, b, `"insert-block"`, 2*time.Second) // B claimed

	closeAndSettle(a) // deposed A's teardown must be a no-op for B's ownership

	// B is still the listener (channel not evicted).
	h.sendTo(uuid, map[string]string{"type": "probe-after-deposed-death"})
	expectMessage(t, b, "probe-after-deposed-death", 2*time.Second)

	// B's shadow is still open — a doc-update + flush through B reaches disk.
	update := `{"type":"doc-update","uuid":"` + uuid + `","markdown":"claimed-and-survived"}`
	if err := b.WriteMessage(websocket.TextMessage, []byte(update)); err != nil {
		t.Fatalf("write doc-update: %v", err)
	}
	if err := b.WriteMessage(websocket.TextMessage, []byte(`{"type":"flush","uuid":"`+uuid+`"}`)); err != nil {
		t.Fatalf("write flush: %v", err)
	}
	readUntilSaved(t, workspace, uuid, 2*time.Second)

	sp.Editor.Close(uuid)

	doc, err := sp.Documents.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("load after flush: %v", err)
	}
	if !strings.Contains(string(doc.Body()), "claimed-and-survived") {
		t.Fatalf("update lost — deposed teardown closed the claimant's shadow; body: %q", string(doc.Body()))
	}
}
