package requesthandlers

import (
	"encoding/json"
	"io"
	"maps"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"sieve/sieve"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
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
	nodes      *editor.Router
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
	nodes := editor.NewRouter(editor.NewNotesSource(ds, registry), editor.NewChatSource(chats, registry), notebooks.Source(), notebooks.LiveView())
	es.SetNodes(nodes)
	notebooks.SetChangeListener(es)
	notebooks.SetPageJobs(es)
	t.Cleanup(es.Stop)
	return containerRig{state: state, ds: ds, chats: chats, notebooks: notebooks, containers: containers, es: es, registry: registry, nodes: nodes}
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
	return &sieve.ServiceProvider{Registry: rig.registry, Store: fs, Documents: rig.ds, Notebooks: rig.notebooks, Chats: rig.chats, Containers: rig.containers, Editor: rig.es, State: rig.state, Nodes: rig.nodes}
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

// readFrame reads one WS frame as a decoded map within timeout, or fails.
func readFrame(t *testing.T, c *websocket.Conn, timeout time.Duration) map[string]interface{} {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(timeout))
	_, raw, err := c.ReadMessage()
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decode frame %q: %v", string(raw), err)
	}
	return m
}

// frameWait is the least a test waits for a frame it expects: long enough that a
// loaded machine, or the race detector, does not fail a test whose frame is on
// its way. A frame that never comes still fails the test, after this long.
const frameWait = 15 * time.Second

// readUntil reads frames until one of type wantType arrives (draining unrelated
// frames), or fails after timeout, or after frameWait when that is longer.
// Returns the matching frame.
func readUntil(t *testing.T, c *websocket.Conn, wantType string, timeout time.Duration) map[string]interface{} {
	t.Helper()
	deadline := time.Now().Add(max(timeout, frameWait))
	for {
		_ = c.SetReadDeadline(deadline)
		_, raw, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("read until %q: %v", wantType, err)
		}
		var m map[string]interface{}
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		if m["type"] == wantType {
			return m
		}
	}
}

// readThrough reads frames until one of type wantType arrives, as readUntil does, and returns
// every frame read, the match last.
func readThrough(t *testing.T, c *websocket.Conn, wantType string) []map[string]interface{} {
	t.Helper()
	var read []map[string]interface{}
	_ = c.SetReadDeadline(time.Now().Add(frameWait))
	for {
		_, raw, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("read through %q: %v", wantType, err)
		}
		var frame map[string]interface{}
		if err := json.Unmarshal(raw, &frame); err != nil {
			t.Fatalf("decode frame %q: %v", string(raw), err)
		}
		read = append(read, frame)
		if frame["type"] == wantType {
			return read
		}
	}
}

// pingBarrier sends a ping on c and reads c until the pong that answers it, and answers the
// frames read ahead of the pong. The server handles a connection's frames one at a time, in
// order, so every frame a server goroutine wrote to c before it wrote the pong is among them:
// whatever an earlier frame on c caused synchronously, and whatever a test wrote to c before
// sending the ping. What another goroutine writes on its own schedule (a job, a timer, an ink
// feed) is not ordered by the pong.
func pingBarrier(t *testing.T, c *websocket.Conn) []map[string]interface{} {
	t.Helper()
	send(t, c, `{"type":"`+protocol.TypePing+`"}`)
	var ahead []map[string]interface{}
	_ = c.SetReadDeadline(time.Now().Add(frameWait))
	for {
		_, raw, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("read until pong: %v", err)
		}
		var frame map[string]interface{}
		if err := json.Unmarshal(raw, &frame); err != nil {
			t.Fatalf("decode frame %q: %v", string(raw), err)
		}
		if frame["type"] == protocol.TypePong {
			return ahead
		}
		ahead = append(ahead, frame)
	}
}

// ofType is the frames of frames whose type is frameType.
func ofType(frames []map[string]interface{}, frameType string) []map[string]interface{} {
	var out []map[string]interface{}
	for _, frame := range frames {
		if frame["type"] == frameType {
			out = append(out, frame)
		}
	}
	return out
}

// readUntilSaved reads c until a container-updated frame says the saved state
// of container uuid changed, and answers it.
func readUntilSaved(t *testing.T, c *websocket.Conn, uuid string, timeout time.Duration) map[string]interface{} {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		frame := readUntil(t, c, protocol.TypeContainerUpdated, time.Until(deadline))
		if frame["uuid"] == uuid && frame["change"] == string(domain.ChangeState) {
			return frame
		}
	}
}

// spellProseBlockID is the seeded prose block the text-replace cases write to.
// A real uuid: the loader upgrades any other handle it parses, and a test that
// names its target must seed one it will leave alone.
const spellProseBlockID = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4c01"

// firstBlockMarks is the block id and marks of a text-marks frame's first block
// entry: every frame these tests read is about one block.
func firstBlockMarks(frame map[string]interface{}) (string, []interface{}) {
	blocks, _ := frame["blocks"].([]interface{})
	if len(blocks) == 0 {
		return "", nil
	}
	entry, _ := blocks[0].(map[string]interface{})
	blockID, _ := entry["blockId"].(string)
	marks, _ := entry["marks"].([]interface{})
	return blockID, marks
}

// newBuffer is a new, empty buffer made through ds.
func newBuffer(t testing.TB, ds *services.DocumentService) domain.Document {
	t.Helper()
	made, err := ds.New(domain.KindBuffer)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return made.(domain.Document)
}

// newChat is a new chat with no exchanges, made through chats.
func newChat(t testing.TB, chats *services.ChatService) *domain.Chat {
	t.Helper()
	made, err := chats.New(domain.ChatKind)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return made.(*domain.Chat)
}

// seedBody replaces the test document's buffer before the editor opens it.
func seedBody(t *testing.T, sp *sieve.ServiceProvider, uuid, body string) {
	t.Helper()
	doc, err := sp.Documents.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("LoadByUUID: %v", err)
	}
	doc.SetBody([]byte(body))
	if _, err := sp.Documents.Save(doc); err != nil {
		t.Fatalf("Save: %v", err)
	}
}

// seedStoredMeta writes value under key in the .meta stored for container uuid,
// as an edit of the file by hand would: through the store, past every service,
// then reads it back so the store's index holds it whole.
func seedStoredMeta(t *testing.T, sp *sieve.ServiceProvider, uuid, key, value string) {
	t.Helper()
	cached, err := sp.Store.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("LoadByUUID: %v", err)
	}
	loaded, err := sp.Store.Load(cached.Category(), uuid)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	ms, ok := loaded.(store.MetaStorable)
	if !ok {
		t.Fatalf("%s holds no .meta", uuid)
	}
	meta := maps.Clone(ms.Meta())
	meta[key] = value
	ms.SetMeta(meta)
	if _, err := sp.Store.SaveMeta(ms); err != nil {
		t.Fatalf("SaveMeta: %v", err)
	}
	if _, err := sp.Store.Load(ms.Category(), uuid); err != nil {
		t.Fatalf("Load: %v", err)
	}
}

// send writes one frame, failing the test rather than the connection.
func send(t *testing.T, c *websocket.Conn, frame string) {
	t.Helper()
	if err := c.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
		t.Fatalf("write %s: %v", frame, err)
	}
}
