package editor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/fencedblock"
	"sieve/sieve/services"
)

// docFiler is the synchronous filing surface EditorService's document-lifecycle
// jobs call. The concrete *ai.AIService satisfies it (SetAI stores one); a test
// injects a fake to observe the engine-bounded fan-out without a real CLI. This
// mirrors the seam the retired AIService.fileOnClose field used to provide —
// relocated onto the type that now owns the job lifecycle.
type docFiler interface {
	EvaluateAndFileDoc(id string, fileAfter, allowDiscard bool) (ai.FilingOutcome, error)
}

// ContainerSavedNotifier hears that a container's content reached disk. It is an
// interface here because the publisher is the workspace broadcast, which lives
// in requesthandlers — far above this package in the DAG — and because a save is
// a fact about a container rather than a message to one client: whoever tells
// the world is the composition root's choice, not this service's.
type ContainerSavedNotifier interface {
	ContainerSaved(uuid string, version int)
}

// ChatListener is the optional interface a ContainerSavedNotifier implements to
// hear what changes how a chat is listed: that a chat, as it was just saved, is
// called something else than it was before the save, and that a question was
// asked of it, which makes it the most recently active chat. An answer being
// written is neither.
type ChatListener interface {
	ChatNamed(uuid, name string)
	ChatAsked(uuid string)
}

// ChatAnsweredListener hears that the job of an exchange of chat uuid, or of a
// block in its answer, has ended, in success or not, and that the chat as it then
// stood has been saved. It is told once per job, after the save.
type ChatAnsweredListener interface {
	ChatAnswered(uuid string)
}

// FocusListener hears which open document the user is reading. The empty uuid
// means the focused document has gone away and nothing has taken its place.
//
// It is a lifecycle cue for whoever derives something FROM the open document a
// reader is actually looking at — the inspection engine re-checks it — and
// never a request to change the document.
type FocusListener interface {
	OnFocusChanged(uuid string)
}

// EditorService is the Go-side editor model. It holds one session per open
// container — a ShadowDocument for a document, a ShadowChat for a chat, a
// ShadowNotebook for a notebook — and coordinates all save operations.
// DocumentService, ChatService and NotebookService own disk.
type EditorService struct {
	documents  *services.DocumentService
	chats      *services.ChatService     // nil leaves chats unopenable
	notebooks  *services.NotebookService // nil leaves notebooks unopenable
	nodes      domain.NodeResolver       // nil leaves every other node unopenable
	codec      *block.DocumentCodec
	services   block.BlockServices
	jobs       *services.JobTracker // not a processor concern; EditorService tracks job spinners directly
	engine     *services.JobEngine
	ai         docFiler // synchronous AI brain; document-lifecycle jobs call it inside their Work
	tier       func() domain.Tier
	debounce   time.Duration
	mu         sync.RWMutex
	sessions   map[string]session
	listener   block.BlockLifecycleListener
	saved      ContainerSavedNotifier
	inspection *InspectionEngine // observed after every op lands on a shadow; nil is a no-op (most tests never wire inspection)
	// focused is the document the user is reading right now, and focusListener
	// hears it change. Both are volatile run state, guarded by mu like the rest.
	focused       string
	focusListener FocusListener
	answered      ChatAnsweredListener
	clipboard     NativeClipboardPort // reads the OS clipboard the webview cannot (#87)
	pendingDrops  PendingDropSource   // the native drop bucket the webview cannot see (#86)
	// jobsWG tracks every dispatched block-job goroutine (DispatchJobIfNeeded's
	// `go RunJob`). It is the drain a retiring service (CloseAll) and callers that
	// must settle dispatched work (WaitForJobs) wait on — a job's completion writes
	// a flush to disk, so "the goroutine returned" is the only safe "the write
	// finished" signal.
	jobsWG sync.WaitGroup
	// runs is the blocks whose runs this process claimed and has not seen settle.
	runs runningJobs
}

// runningJobs is the ids of the blocks whose runs this process claimed
// (claimJob) and has not seen settle (applyJobUpdate). A block persisted
// DISPATCHED that is not among them has no run behind it: a quit or a crash
// stranded it, or its session closed before its job was described.
type runningJobs struct {
	mu  sync.Mutex
	ids map[string]bool
}

// start records that the run of block id is claimed.
func (r *runningJobs) start(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ids == nil {
		r.ids = map[string]bool{}
	}
	r.ids[id] = true
}

// end records that the run of block id has settled, or will never run.
func (r *runningJobs) end(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.ids, id)
}

// has reports whether the run of block id is claimed and not yet settled.
func (r *runningJobs) has(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ids[id]
}

// NewEditorService creates an EditorService backed by the given DocumentService.
// codec owns document serialization/deserialization; debounce controls the
// autosave delay (pass 0 to use the default 30s).
func NewEditorService(documents *services.DocumentService, codec *block.DocumentCodec, debounce time.Duration) *EditorService {
	d := debounce
	if d <= 0 {
		d = block.DefaultAutosaveDebounce
	}
	logger.Info("editor: initialized", "autosave_debounce", d)
	return &EditorService{
		documents: documents,
		codec:     codec,
		debounce:  d,
		sessions:  make(map[string]session),
	}
}

// SetChats registers the service chats open and are saved through. Without one,
// a uuid that names no document is not opened as a chat.
func (es *EditorService) SetChats(c *services.ChatService) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.chats = c
}

// SetNotebooks registers the service notebooks open through. Without one, a
// uuid that names a notebook opens only as the node the resolver gives.
func (es *EditorService) SetNotebooks(n *services.NotebookService) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.notebooks = n
}

// SetNodes registers the resolver a uuid that names no document, chat or
// notebook opens through: the node it resolves to opens as a read-only
// session holding the node's one block.
func (es *EditorService) SetNodes(n domain.NodeResolver) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.nodes = n
}

// SetLifecycleListener registers the block lifecycle event listener.
func (es *EditorService) SetLifecycleListener(l block.BlockLifecycleListener) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.listener = l
}

// SetSavedNotifier registers who publishes the container-saved fact. Nil leaves
// saves unannounced, which is what a test that does not care about the fact gets.
func (es *EditorService) SetSavedNotifier(n ContainerSavedNotifier) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.saved = n
}

// SetChatAnsweredListener registers who hears that a job in a chat ended. Nil
// leaves it unheard.
func (es *EditorService) SetChatAnsweredListener(l ChatAnsweredListener) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.answered = l
}

// SetInspectionEngine registers the engine observed after every op lands on a
// shadow (notifyBlockCreated/Updated/Replaced) and closed alongside a document
// (Close). Nil leaves those hooks a no-op, which is what a test that never
// wires inspection gets.
func (es *EditorService) SetInspectionEngine(e *InspectionEngine) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.inspection = e
}

// SetFocusListener registers who hears which document the user is looking at.
func (es *EditorService) SetFocusListener(l FocusListener) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.focusListener = l
}

// SetFocusedDocument records that the user is now reading uuid, and tells
// whoever is listening. Re-stating the document already focused says nothing.
//
// This is VOLATILE: it is where the eyes are in THIS run, not domain.Session's
// persisted last-active tab, which survives a restart and answers a different
// question ("what should open"). A document whose channel goes away is no longer
// focused — Close clears it — so nothing here outlives the socket it came from.
func (es *EditorService) SetFocusedDocument(uuid string) {
	es.mu.Lock()
	if es.focused == uuid {
		es.mu.Unlock()
		return
	}
	es.focused = uuid
	listener := es.focusListener
	es.mu.Unlock()
	if listener != nil {
		listener.OnFocusChanged(uuid)
	}
}

// clearFocus forgets uuid if it is the focused document, and tells whoever is
// listening that nothing is focused now.
func (es *EditorService) clearFocus(uuid string) {
	es.mu.Lock()
	if es.focused != uuid {
		es.mu.Unlock()
		return
	}
	es.focused = ""
	listener := es.focusListener
	es.mu.Unlock()
	if listener != nil {
		listener.OnFocusChanged("")
	}
}

// FocusedDocument returns the document the user is reading, or empty when the
// last focused one has closed.
func (es *EditorService) FocusedDocument() string {
	es.mu.RLock()
	defer es.mu.RUnlock()
	return es.focused
}

// notifySaved publishes the one fact a successful save produces. It is called
// from flushShadow — the single chokepoint every document write funnels through
// — so explicit flush, debounce autosave, a finished job's write and close-time
// flush all announce the same thing in the same words. version is the one the
// store stamped on THIS write, which is what makes the fact orderable against
// the state a waiting client already knew.
func (es *EditorService) notifySaved(uuid string, version int) {
	es.mu.RLock()
	n := es.saved
	es.mu.RUnlock()
	if n != nil {
		n.ContainerSaved(uuid, version)
	}
}

func (es *EditorService) notifyBlockCreated(uuid string, blk domain.SieveBlock, index int) {
	es.mu.RLock()
	l := es.listener
	inspection := es.inspection
	es.mu.RUnlock()
	if l != nil {
		// markdown is the block's serialized fence — used ONLY by the breakglass
		// markdown-mode editor (a verbatim buffer); the WYSIWYG client renders from
		// attrs. Empty for a kind with no processor. index is the block's document
		// position so the render-back lands in the right place (a slice creates many).
		markdown := ""
		if processor := block.GetProcessor(blk.Kind); processor != nil {
			markdown, _ = processor.Serialize(blk)
		}
		l.OnBlockCreated(uuid, blk.Kind, blk.ID, blk.Attrs, markdown, index)
	}
	if inspection != nil {
		inspection.enqueue(uuid, blk.ID)
	}
}

func (es *EditorService) notifyBlockUpdated(uuid string, blk domain.SieveBlock) {
	es.pushBlockAttrs(uuid, blk)
	es.mu.RLock()
	inspection := es.inspection
	es.mu.RUnlock()
	if inspection != nil {
		inspection.enqueue(uuid, blk.ID)
	}
}

// pushBlockAttrs tells the client blk's attrs as they now stand.
func (es *EditorService) pushBlockAttrs(uuid string, blk domain.SieveBlock) {
	es.mu.RLock()
	l := es.listener
	es.mu.RUnlock()
	if l != nil {
		l.OnBlockUpdated(uuid, blk.ID, blk.Attrs)
	}
}

func (es *EditorService) notifyBlockReplaced(uuid, oldID string, blk domain.SieveBlock) {
	es.mu.RLock()
	l := es.listener
	inspection := es.inspection
	es.mu.RUnlock()
	if l != nil {
		markdown := ""
		if processor := block.GetProcessor(blk.Kind); processor != nil {
			markdown, _ = processor.Serialize(blk)
		}
		l.OnBlockReplaced(uuid, oldID, blk.Kind, blk.ID, blk.Attrs, markdown)
	}
	if inspection != nil {
		inspection.enqueue(uuid, blk.ID)
	}
}

func (es *EditorService) notifyBlockRemoved(uuid, blockID string) {
	es.mu.RLock()
	l := es.listener
	inspection := es.inspection
	es.mu.RUnlock()
	if l != nil {
		l.OnBlockRemoved(uuid, blockID)
	}
	// A removed block is queued too: the drain forgets it, and a feature that
	// delivers its whole result sends one without it.
	if inspection != nil {
		inspection.enqueue(uuid, blockID)
	}
}

// ContainerUpdateListener is the optional interface a lifecycle listener
// implements to hear that what an open container is itself changed.
// OnContainerUpdated carries the container whole as it now stands: name is what
// it is called, empty when it has none, and attrs are its own attrs, without its
// blocks, nil for a container that has none. Each call replaces what the last
// one said.
type ContainerUpdateListener interface {
	OnContainerUpdated(uuid, name string, attrs map[string]interface{})
}

// notifyContainerUpdated tells the lifecycle listener, when it hears containers,
// that container uuid is now called name and its own attrs are attrs.
func (es *EditorService) notifyContainerUpdated(uuid, name string, attrs map[string]interface{}) {
	es.mu.RLock()
	l, ok := es.listener.(ContainerUpdateListener)
	es.mu.RUnlock()
	if ok {
		l.OnContainerUpdated(uuid, name, attrs)
	}
}

// ContainerName is what the notebook open under uuid is called
// (block.ShadowNotebook.Name), and false when what is open there is no notebook,
// or nothing is.
func (es *EditorService) ContainerName(uuid string) (string, bool) {
	n, ok := es.sessionFor(uuid).(notebookSession)
	if !ok {
		return "", false
	}
	return n.shadow.Name(), true
}

// notifyOrderChanged announces a reorder. order is read back from the shadow
// AFTER the op applied rather than taken from the op: the op is a request, and
// what the client has to follow is what the document now holds.
func (es *EditorService) notifyOrderChanged(uuid string, order []string) {
	es.mu.RLock()
	l := es.listener
	es.mu.RUnlock()
	if l != nil {
		l.OnOrderChanged(uuid, order)
	}
}

// dispatchedStuckThreshold is how old a DISPATCHED block must be before it is
// assumed stuck (server crash, OOM) and reset to PENDING on reconnect.
const dispatchedStuckThreshold = 10 * time.Minute

// Open ensures a session for uuid (idempotent): a shadow for a document, whose
// stuck DISPATCHED blocks it recovers, or a session for a chat, a notebook or
// another node — the user-open path. Background callers that must not trigger recovery
// (a transient open to apply a job result) use open() with recoverStuck=false.
func (es *EditorService) Open(uuid string) error {
	return es.open(uuid, true)
}

// open ensures a shadow for uuid. recoverStuck gates stuck-job recovery: a
// transient background open passes false so it does NOT spawn recovery jobs —
// that would both churn (the doc would reopen ~10s later) and RACE the immediate
// Close. Recovery is a user-open concern.
func (es *EditorService) open(uuid string, recoverStuck bool) error {
	// Idempotent: reuse an already-open session, so every caller for a uuid shares
	// ONE identity and minted ids stay stable.
	if es.sessionFor(uuid) != nil {
		return nil
	}
	if es.claimed(uuid) {
		return es.openNode(uuid, fmt.Errorf("%w: %s", domain.ErrNodeNotFound, uuid))
	}

	doc, err := es.documents.LoadByUUID(uuid)
	if err != nil {
		return es.openChat(uuid, err, recoverStuck)
	}
	// Declare shadow before the closure so the closure can capture the variable.
	var shadow *block.ShadowDocument
	shadow = block.NewShadow(uuid, string(doc.Body()), es.codec, es.debounce, func() {
		_ = es.flushShadow(shadow, "debounce")
	})
	// Handle minting now happens in NewShadow (the constructor invariant: no block
	// without an id) and on every reparse — no separate mint pass needed here.

	es.mu.Lock()
	// Another goroutine may have opened the same uuid between the check above and
	// here; if so, discard ours and reuse theirs.
	if _, ok := es.sessions[uuid]; ok {
		es.mu.Unlock()
		shadow.StopDebounce()
		return nil
	}
	es.sessions[uuid] = documentSession{shadow: shadow}
	es.mu.Unlock()

	// A document whose block ids were just upgraded (#75) owes disk a rewrite NOW,
	// not whenever the autosave next fires: until it lands, a reopen would mint
	// different ids, so any address taken from this document — including a block id
	// captured by a dispatched job — would stop resolving.
	if shadow.MigratedOnLoad() {
		if err := es.flushShadow(shadow, "identity-migration"); err != nil {
			logger.Warn("editor: identity migration failed to persist", "uuid", uuid, "err", err)
		}
	}

	// Reset any DISPATCHED blocks that pre-date this session — they are stuck
	// (server crash or restart). Re-queue them so they run again on reconnect.
	// Skipped for transient background opens (recoverStuck=false): they must not
	// spawn jobs that race the immediate Close.
	if recoverStuck {
		es.resetStuckDispatched(uuid, shadow, dispatchedStuckThreshold)
	}

	logger.Info("editor: open", "uuid", uuid, "body_bytes", len(doc.Body()))
	return nil
}

// openChat opens uuid as a chat, and failing that as a notebook or a node. recoverStuck is open's: a user open recovers the chat's stuck jobs.
// notDocument is why uuid did not open as a document.
func (es *EditorService) openChat(uuid string, notDocument error, recoverStuck bool) error {
	es.mu.RLock()
	chats := es.chats
	es.mu.RUnlock()
	if chats == nil {
		return es.openNotebook(uuid, notDocument)
	}
	chat, err := chats.Load(uuid)
	if errors.Is(err, domain.ErrNotChat) {
		return es.openNotebook(uuid, notDocument)
	}
	if err != nil {
		return err
	}
	shadow := block.NewShadowChat(uuid, chat.Exchanges())
	es.mu.Lock()
	if _, ok := es.sessions[uuid]; ok {
		es.mu.Unlock()
		return nil
	}
	es.sessions[uuid] = chatSession{shadow: shadow}
	es.mu.Unlock()
	if recoverStuck {
		// A chat runs one answer at a time, so an exchange left DISPATCHED with no
		// run behind it would hold every later question: it is reset whatever its age.
		es.resetStuckDispatched(uuid, shadow, 0)
		if next, ok := shadow.NextQueued(); ok {
			es.DispatchJobIfNeeded(uuid, next)
		}
	}
	logger.Info("editor: open chat", "uuid", uuid, "exchanges", len(chat.Exchanges()))
	return nil
}

// openNotebook opens uuid as a notebook, and failing that as a node: no
// identity migration, no job recovery. notDocument is why uuid did not open as
// a document, and is what a uuid naming neither answers.
func (es *EditorService) openNotebook(uuid string, notDocument error) error {
	es.mu.RLock()
	notebooks := es.notebooks
	es.mu.RUnlock()
	if notebooks == nil {
		return es.openNode(uuid, notDocument)
	}
	nb, err := notebooks.Load(uuid)
	if errors.Is(err, domain.ErrNotNotebook) {
		return es.openNode(uuid, notDocument)
	}
	if err != nil {
		return err
	}
	es.mu.Lock()
	if _, ok := es.sessions[uuid]; !ok {
		es.sessions[uuid] = notebookSession{shadow: block.NewShadowNotebook(nb), abilities: es.aiAbilities(nb.AIAbilities()), reloading: &sync.Mutex{}}
	}
	es.mu.Unlock()
	logger.Info("editor: open notebook", "uuid", uuid, "pages", len(nb.Pages()))
	return nil
}

// openNode opens uuid as the node the resolver resolves it to. notDocument is
// what a uuid that resolves to nothing answers.
func (es *EditorService) openNode(uuid string, notDocument error) error {
	node, err := es.resolveNode(uuid)
	if errors.Is(err, domain.ErrNodeNotFound) {
		return notDocument
	}
	if err != nil {
		return err
	}
	es.mu.Lock()
	if _, ok := es.sessions[uuid]; !ok {
		es.sessions[uuid] = &nodeSession{blk: node.Block()}
	}
	es.mu.Unlock()
	logger.Info("editor: open node", "uuid", uuid, "kind", node.Kind)
	return nil
}

// claimed reports whether the resolver claims uuid (domain.NodeClaimer): a node no
// store holds, which opens as a node without a store being asked for it.
func (es *EditorService) claimed(uuid string) bool {
	es.mu.RLock()
	claimer, ok := es.nodes.(domain.NodeClaimer)
	es.mu.RUnlock()
	return ok && claimer.Claims(domain.NewContainerAddress(uuid))
}

// resolveNode is the node uuid names at container grain; domain.ErrNodeNotFound
// when there is no resolver or it holds nothing there.
func (es *EditorService) resolveNode(uuid string) (domain.NodeDescriptor, error) {
	es.mu.RLock()
	nodes := es.nodes
	es.mu.RUnlock()
	if nodes == nil {
		return domain.NodeDescriptor{}, fmt.Errorf("%w: %s", domain.ErrNodeNotFound, uuid)
	}
	return nodes.Resolve(domain.NewContainerAddress(uuid))
}

// sessionFor returns uuid's open session, or nil.
func (es *EditorService) sessionFor(uuid string) session {
	es.mu.RLock()
	defer es.mu.RUnlock()
	return es.sessions[uuid]
}

// documentOf returns uuid's open document. Nothing open is ErrNotOpen; any
// other container is ErrNotDocument.
func (es *EditorService) documentOf(uuid string) (*block.ShadowDocument, error) {
	s := es.sessionFor(uuid)
	if s == nil {
		return nil, fmt.Errorf("%w for uuid %q", ErrNotOpen, uuid)
	}
	return s.document()
}

// jobsOf returns uuid's open session and what its blocks' jobs run against.
// Nothing open is ErrNotOpen; a session that holds no jobs answers its own error.
func (es *EditorService) jobsOf(uuid string) (session, block.JobHolder, error) {
	s := es.sessionFor(uuid)
	if s == nil {
		return nil, nil, fmt.Errorf("%w for uuid %q", ErrNotOpen, uuid)
	}
	jobs, err := s.jobs()
	if err != nil {
		return nil, nil, err
	}
	return s, jobs, nil
}

// shadowFor returns uuid's open document's shadow, or nil — also for any other
// container. It is the read a same-package collaborator (the spell checker)
// takes instead of touching es.sessions, so the map and its lock stay this
// type's alone.
func (es *EditorService) shadowFor(uuid string) *block.ShadowDocument {
	shadow, _ := es.documentOf(uuid)
	return shadow
}

// openUUIDs returns the documents currently open, in no order; an open chat,
// notebook or node is not one. It is the same same-package read as shadowFor, for a
// collaborator that must act on ALL of them — the spell checker answering a
// workspace-wide change of mind about a word. A uuid closed between this read
// and the act on it is a no-op there.
func (es *EditorService) openUUIDs() []string {
	es.mu.RLock()
	defer es.mu.RUnlock()
	uuids := make([]string, 0, len(es.sessions))
	for uuid, s := range es.sessions {
		if _, err := s.document(); err == nil {
			uuids = append(uuids, uuid)
		}
	}
	return uuids
}

// FrontendBlocks projects the OPEN session's blocks into the wire shape the
// WYSIWYG load renders from — the load-through-shadow path, so the client sees
// the shadow's minted handles (real data-id) and identity is shared. A
// notebook's are its pages. Returns false when the uuid has no open session.
func (es *EditorService) FrontendBlocks(uuid string) ([]block.FrontendBlock, bool) {
	s := es.sessionFor(uuid)
	if s == nil {
		return nil, false
	}
	blocks, err := block.BlockDocToFrontendBlocks(s.blocks())
	if err != nil {
		return nil, false
	}
	return blocks, true
}

// ContainerKind is the kind of the notebook or other node open under uuid:
// domain.NotebookKind, or the node's kind; false when what is open there is
// neither, or nothing is.
func (es *EditorService) ContainerKind(uuid string) (string, bool) {
	switch s := es.sessionFor(uuid).(type) {
	case notebookSession:
		return domain.NotebookKind, true
	case *nodeSession:
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.blk.Kind, true
	}
	return "", false
}

// ContainerAttrs are the own facts of the notebook open under uuid
// (block.ShadowNotebook.Facts); nil when what is open there is no notebook.
func (es *EditorService) ContainerAttrs(uuid string) map[string]interface{} {
	if n, ok := es.sessionFor(uuid).(notebookSession); ok {
		return n.shadow.Facts()
	}
	return nil
}

// ContainerVersion is the version of the notebook open under uuid, and false
// when what is open there is no notebook, or nothing is.
func (es *EditorService) ContainerVersion(uuid string) (int, bool) {
	n, ok := es.sessionFor(uuid).(notebookSession)
	if !ok {
		return 0, false
	}
	return n.shadow.Version(), true
}

// Traits returns what the session holding container uuid open declares it is;
// ok is false when nothing holds it open.
func (es *EditorService) Traits(uuid string) (traits domain.ContainerTraits, ok bool) {
	if s := es.sessionFor(uuid); s != nil {
		return s.traits(), true
	}
	return domain.ContainerTraits{}, false
}

// Blocks returns container uuid's current blocks: the open session's when it is
// open, else a document's stored body parsed, a chat's stored exchanges or a
// notebook's stored pages. The blocks are copies; a uuid naming none of them
// answers why it is not a document.
func (es *EditorService) Blocks(uuid string) ([]domain.SieveBlock, error) {
	if s := es.sessionFor(uuid); s != nil {
		return s.blocks(), nil
	}
	doc, err := es.documents.LoadByUUID(uuid)
	if err == nil {
		return es.codec.Deserialize(string(doc.Body()))
	}
	es.mu.RLock()
	chats, notebooks := es.chats, es.notebooks
	es.mu.RUnlock()
	if chats != nil {
		if chat, cerr := chats.Load(uuid); cerr == nil {
			return chat.Exchanges(), nil
		}
	}
	if notebooks != nil {
		if nb, nerr := notebooks.Load(uuid); nerr == nil {
			return nb.Pages(), nil
		}
	}
	return nil, err
}

// OwnHeldAssets are the keys of the assets container uuid holds itself rather
// than through one of its blocks: a notebook's own (domain.Notebook.HeldAssets),
// as the open session holds them when it is open and else as stored; none for
// any other container.
func (es *EditorService) OwnHeldAssets(uuid string) []string {
	if n, ok := es.sessionFor(uuid).(notebookSession); ok {
		return n.shadow.HeldAssets()
	}
	es.mu.RLock()
	notebooks := es.notebooks
	es.mu.RUnlock()
	if notebooks == nil {
		return nil
	}
	nb, err := notebooks.Load(uuid)
	if err != nil {
		return nil
	}
	return nb.HeldAssets()
}

// AssetHolder returns the id of what in container uuid holds asset key, and
// whether anything does: a block of it (Blocks), holding it itself or through
// its elements, else the container itself, answered as uuid, for an asset
// it holds itself (OwnHeldAssets). An open container is judged by what the
// editor holds now rather than by its last save.
func (es *EditorService) AssetHolder(uuid, key string) (string, bool, error) {
	blocks, err := es.Blocks(uuid)
	if err != nil {
		return "", false, err
	}
	self := domain.NewContainerAddress(uuid)
	registry := block.GlobalRegistry()
	for _, blk := range blocks {
		for _, held := range registry.HeldAssets(blk, self) {
			if held == key {
				return blk.ID, true, nil
			}
		}
	}
	if slices.Contains(es.OwnHeldAssets(uuid), key) {
		return uuid, true, nil
	}
	return "", false, nil
}

// resetStuckDispatched resets to PENDING every DISPATCHED block dispatched longer
// ago than threshold whose run this process is not running, and re-runs their
// jobs (DispatchJobIfNeeded).
func (es *EditorService) resetStuckDispatched(uuid string, jobs block.JobHolder, threshold time.Duration) {
	stuck := jobs.ResetStuckDispatched(threshold, es.runs.has)
	for _, id := range stuck {
		logger.Info("editor: resetting stuck DISPATCHED block", "uuid", uuid, "block", id)
		es.DispatchJobIfNeeded(uuid, id)
	}
}

// Close atomically removes the session and ends it: a document's shadow is
// flushed, a chat is saved, a notebook or node writes nothing. Capturing the session before
// deleting prevents a concurrent Open() from being deleted by mistake.
func (es *EditorService) Close(uuid string) {
	es.mu.Lock()
	s, ok := es.sessions[uuid]
	delete(es.sessions, uuid)
	inspection := es.inspection
	es.mu.Unlock()

	// Dropping the inspection queue is unconditional: a seed runs off the WS
	// read loop in its own goroutine and can still be mid-walk when a fast
	// open+close races it — this must not leave a queue behind for a shadow
	// that no longer exists.
	if inspection != nil {
		inspection.closeDocument(uuid)
	}
	// A document nobody can see is not the one being read. Clearing here rather
	// than on a frame is what makes the teardown the single truth: the channel
	// going away IS the focus ending.
	es.clearFocus(uuid)

	if !ok {
		return
	}
	logger.Info("editor: close", "uuid", uuid)
	s.close(es, "close")
}

// UpdateMarkdown stores the latest full markdown from TipTap and resets the debounce.
func (es *EditorService) UpdateMarkdown(uuid, markdown string) error {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return fmt.Errorf("doc-update: %w", err)
	}
	shadow.SetMarkdown(markdown)
	return nil
}

// HandleBlockOp applies a granular wire op (create/update/delete/move) to the
// open document's authoritative block tree. It is THE single mutation path —
// create/update/delete are not separate messages. Create is uniform for EVERY
// kind (prose included): the one create lifecycle (InitAttrs → positioned insert →
// job dispatch → render-back). The backend does NOT branch on kind — "the editor
// already holds this node" is the client's concern (it suppresses the redundant
// insert: insert-if-absent), not the backend's. delete/move/update are pure tree
// mutations.
func (es *EditorService) HandleBlockOp(uuid string, op block.BlockOp) error {
	switch op.Type {
	case "create-block":
		// The wire states a create's position as an Anchor; this is the boundary that
		// resolves it against the authoritative tree, so everything below works in
		// resolved indices.
		op.Index = es.ResolveAnchor(uuid, op.Anchor)
		// Every kind-bearing create runs the one lifecycle (InitAttrs → positioned
		// insert → job dispatch → render-back insert-block). The client ignores a
		// render-back for a node it already has, so prose needs no special path. A
		// kind-less op can't run the lifecycle (no processor) — it falls through to
		// the plain tree insert below.
		if op.Kind != "" {
			id := op.BlockID
			if id == "" {
				id = ident.New()
			}
			_, _, err := es.createBlock(uuid, op.Kind, id, op.Attrs, op.Aliases, op.Index, true)
			return err
		}
		// A kind-less create falls through to the plain tree insert below, which
		// cannot run the lifecycle. It still carries an id from somewhere, so it
		// gets the same scrutiny every named id gets.
		if err := es.validateClientID(uuid, op.BlockID); err != nil {
			return err
		}
	case "update-block":
		// Update is uniform for EVERY kind (prose included): merge the patch, run the
		// processor's OnChange, notify, dispatch any job. The per-kind behaviour lives
		// in the processor — this path does not branch on kind.
		return es.applyBlockUpdate(uuid, op)
	case "replace-block":
		return es.replaceBlock(uuid, op)
	}

	shadow, err := es.documentOf(uuid)
	if err != nil {
		return fmt.Errorf("block-op: %w", err)
	}
	if err := shadow.ApplyOp(op); err != nil {
		return err
	}
	// Every mutation echoes, so a client that follows this document rather than
	// leading it can be told (#96). These ops are applied here and nowhere else in
	// Go, so this is their only emission point — a transform keeps the slot and
	// says so with a replace-block instead. A removal needs no accompanying
	// order-changed: losing the id IS the order change, and two events for one
	// mutation is two repaints.
	switch op.Type {
	case "delete-block":
		es.notifyBlockRemoved(uuid, op.BlockID)
	case "set-order", "move", "reorder":
		es.notifyOrderChanged(uuid, shadow.BlockIDs())
	}
	return nil
}

// UpdateBlock merges attrs into the named block, creating it if needed.
// kind is only used when creating a new block entry.
func (es *EditorService) UpdateBlock(uuid string, blk domain.SieveBlock) error {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return fmt.Errorf("block-update %s: %w", blk.ID, err)
	}
	shadow.MergeBlock(blk)
	return nil
}

// ReplaceText applies one anchored text edit to a block and returns what
// happened. It is the write half of the text substrate: the client points at a
// run it saw — a spelling mark, later anything else that names text — and asks
// for it to be replaced.
//
// The processor that owns the payload resolves the anchor and rewrites its own
// text; the result then goes through mergeAndReact, the SAME merge every other
// granular mutation takes, so this edit marks the document dirty, runs the
// processor's OnChange and re-queues the block for spelling exactly as a
// client-sent update-block would.
//
// IT RENDERS BACK BY REPLACEMENT, not as an attrs merge. The edit is
// client-INSTIGATED but server-EXECUTED — the species a paste and a transform
// belong to — so the block Go now holds is the authoritative one and the client
// PLACES it. An attrs merge would say the opposite: that the client's copy of
// the text is still the current one and only some attrs moved. The identity is
// unchanged, so both ids on the render-back are this block's.
//
// A stale anchor comes back as block.ErrTextStale, and nothing was changed.
//
// The processor takes a BATCH, and this is the batch of one.
func (es *EditorService) ReplaceText(uuid string, edit domain.TextEdit) error {
	return es.ReplaceTextBatch(uuid, edit.BlockID, []domain.TextEdit{edit})
}

// ReplaceTextBatch applies several anchored edits to ONE block as a single
// write: the processor resolves every anchor against one reading before any of
// them is written, and the result reaches the document as one merge, one echo
// and one undo step.
//
// It is ALL-OR-NOTHING. One anchor that no longer resolves fails the batch and
// leaves the block exactly as it was, because the alternative — writing the
// edits that did resolve — would hand back a block half-way through an act the
// caller asked for whole.
//
// The batch is why a caller replacing many runs must not loop the single-edit
// form: the first write moves the text every later anchor was read against, so
// a loop stales itself after its first success.
//
// It is as marks-blind as its batch-of-one sibling: a domain.TextEdit names a
// run, and nothing here can tell which producer — or whether any producer — put
// a mark on it.
//
// A block whose text cannot be written is refused: its kind, or the kind of a
// parent above it, accepts no text edits (block.Registry.TextBearers).
func (es *EditorService) ReplaceTextBatch(uuid, blockID string, edits []domain.TextEdit) error {
	if len(edits) == 0 {
		return nil
	}
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return fmt.Errorf("text-replace: %w", err)
	}
	var target *block.TextPlace
	for _, place := range shadow.TextPlaces() {
		if place.ID == blockID {
			target = &place
			break
		}
	}
	if target == nil {
		return fmt.Errorf("text-replace: no block %q bearing text in document %q", blockID, uuid)
	}
	if !target.Writable {
		return fmt.Errorf("text-replace: the text of block %q cannot be written", blockID)
	}
	// A child is written through the top-level block holding it, whose kind's
	// UpdateText hands each edit down to the child it names.
	blk, found := shadow.SnapshotBlock(target.Root)
	if !found {
		return fmt.Errorf("text-replace: no block %q in document %q", target.Root, uuid)
	}
	updater, _ := block.TextUpdaterFor(blk.Kind)
	if err := es.updateText(updater, &blk, edits); err != nil {
		return err
	}
	// blk is a deep snapshot, so the processor wrote into a copy: the merge below
	// is what puts the edit in the document. Passing the whole payload is safe —
	// a merge is additive, and every key not rewritten merges back as itself.
	merged, present, err := es.mergeAndReact(uuid, block.BlockOp{
		Type:    "update-block",
		BlockID: blk.ID,
		Kind:    blk.Kind,
		Attrs:   blk.Attrs,
	})
	if err != nil || !present {
		return err
	}
	es.notifyBlockReplaced(uuid, merged.ID, merged)
	es.DispatchJobIfNeeded(uuid, merged.ID)
	return nil
}

// updateText calls the processor, recovering any panic so a bad processor costs
// the caller an error rather than the process. Same containment as the spell
// checker's read of NormalisedText: this runs on the WS read loop, where an
// unrecovered panic takes down more than the request that caused it.
func (es *EditorService) updateText(updater block.TextUpdater, blk *domain.SieveBlock, edits []domain.TextEdit) (err error) {
	defer func() {
		if r := recover(); r != nil {
			logger.Error("editor: UpdateText panicked", "kind", blk.Kind, "block", blk.ID, "err", r)
			err = fmt.Errorf("text-replace: processor %q panicked", blk.Kind)
		}
	}()
	return updater.UpdateText(blk, edits)
}

// Export renders the LIVE shadow through generator: every block surviving the
// CALLER's filter, from its MarkdownRepresentation (NOT the on-disk Serialize).
// The exclusion policy belongs to the call site, which passes a closure (nil
// exports everything); this service only resolves the shadow and delegates.
// Returns an error when the document is not open.
func (es *EditorService) Export(uuid string, filter block.BlockFilter, generator block.ExportGenerator) (string, error) {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return "", fmt.Errorf("export: %w", err)
	}
	return shadow.Export(filter, generator), nil
}

// EnterMarkdown switches the shadow to markdown mode. It derives whole-doc
// markdown from the tree, seeds the markdown-mode raw buffer with it, then flips
// mode so subsequent Flush calls save the raw buffer verbatim. Returns the seed;
// nothing open seeds the empty buffer.
func (es *EditorService) EnterMarkdown(uuid string) (string, error) {
	shadow, err := es.documentOf(uuid)
	if errors.Is(err, ErrNotOpen) {
		logger.Warn("editor: enter-markdown — no shadow", "uuid", uuid)
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("enter-markdown: %w", err)
	}
	merged := shadow.ContentForSave() // derives from the tree before the mode switch
	shadow.EnterMarkdownMode(merged)
	logger.Info("editor: enter-markdown", "uuid", uuid, "bytes", len(merged))
	return merged, nil
}

// EnterWysiwyg switches the shadow back to WYSIWYG mode. It re-parses the
// authoritative Doc from the markdown-mode raw buffer so any block YAML the user
// edited directly in markdown mode is picked up for save.
func (es *EditorService) EnterWysiwyg(uuid string) error {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return fmt.Errorf("enter-wysiwyg: %w", err)
	}
	prior := len(shadow.BlockIDs())
	n := shadow.EnterWysiwygMode()
	// A tree that held blocks and re-parses into none came from a buffer that no
	// longer states the document. The tree is replaced regardless — the buffer is
	// this mode's truth — and only the flush guard then keeps the emptiness off
	// disk, so nothing else in the log says the document was lost.
	if n == 0 && prior > 0 {
		logger.Warn("editor: enter-wysiwyg re-parsed nothing over a document that held blocks",
			"uuid", uuid, "prior_blocks", prior)
	}
	logger.Info("editor: enter-wysiwyg", "uuid", uuid, "blocks_reparsed", n)
	return nil
}

// Flush writes the shadow's ContentForSave to disk via DocumentService. Nothing
// open is a no-op; any container but a document is refused.
func (es *EditorService) Flush(uuid string) error {
	shadow, err := es.documentOf(uuid)
	if errors.Is(err, ErrNotOpen) {
		logger.Warn("editor: flush called but no shadow", "uuid", uuid)
		return nil
	}
	if err != nil {
		return fmt.Errorf("flush: %w", err)
	}
	return es.flushShadow(shadow, "explicit")
}

func (es *EditorService) flushShadow(shadow *block.ShadowDocument, source string) error {
	// Serialize whole-document writes per shadow: concurrent flushes (a background
	// job / the debounce timer / Close) otherwise race the store's shared buffer.
	// The slow disk I/O runs under flushMu only — the brief tree snapshot
	// (ContentForSave) takes the shadow's mu, so editing is not blocked by saves.
	return shadow.WithFlushLock(func() error {
		merged := shadow.ContentForSave()
		doc, err := es.documents.LoadByUUID(shadow.UUID)
		if err != nil {
			logger.Warn("editor: flush load failed", "uuid", shadow.UUID, "source", source, "err", err)
			return err
		}
		// DATA-LOSS GUARD: never overwrite a non-empty document with empty content.
		// Empty `merged` here means a failed serialize (deriveMarkdown returns "" on a
		// codec error) or a transient empty markdown-mode buffer — NOT a user genuinely
		// clearing the doc through the tree. Refuse the save so the on-disk content
		// survives; the next good flush persists normally.
		if strings.TrimSpace(merged) == "" && strings.TrimSpace(string(doc.Body())) != "" {
			logger.Warn("editor: REFUSED empty overwrite of non-empty doc (failed serialize/roundtrip)", "uuid", shadow.UUID, "source", source)
			return nil
		}
		doc.SetBody([]byte(merged))
		saved, err := es.documents.Save(doc)
		if err != nil {
			logger.Warn("editor: flush save failed", "uuid", shadow.UUID, "source", source, "err", err)
			return err
		}
		logger.Info("editor: saved", "uuid", shadow.UUID, "source", source, "bytes", len(merged), "version", saved.Meta().Version())
		// Publish the fact on EVERY successful save — not just the debounce path.
		// flushShadow is the single chokepoint every saver funnels through (Flush,
		// the debounce closure, FlushAll, applyJobUpdate), so announcing here makes
		// "the world hears about the save" a property of the save itself. Neither
		// early return above reaches this line, so a failed write and a refused
		// (data-loss-guard) one both announce nothing — the document stays dirty.
		es.notifySaved(shadow.UUID, saved.Meta().Version())
		return nil
	})
}

// saveChat writes shadow's exchanges as the chat's whole list, starting from the
// chat as the store holds it now, and announces the save as flushShadow does.
// Saves of one chat never interleave. A list holding fewer exchanges than the
// store is refused: a chat only grows, so writing it would lose exchanges.
func (es *EditorService) saveChat(shadow *block.ShadowChat, reason string) error {
	es.mu.RLock()
	chats := es.chats
	es.mu.RUnlock()
	if chats == nil {
		return fmt.Errorf("chat %s: no chat service", shadow.UUID)
	}
	return shadow.WithSaveLock(func() error {
		chat, err := chats.Load(shadow.UUID)
		if err != nil {
			logger.Warn("editor: chat save load failed", "uuid", shadow.UUID, "source", reason, "err", err)
			return err
		}
		exchanges := shadow.SnapshotBlocks()
		if len(exchanges) < len(chat.Exchanges()) {
			logger.Warn("editor: REFUSED a chat save that would drop exchanges", "uuid", shadow.UUID, "source", reason,
				"held", len(exchanges), "stored", len(chat.Exchanges()))
			return fmt.Errorf("chat %s: holds %d exchanges, the store %d", shadow.UUID, len(exchanges), len(chat.Exchanges()))
		}
		before := chat.Name()
		chat.SetExchanges(exchanges)
		saved, err := chats.Save(chat)
		if err != nil {
			logger.Warn("editor: chat save failed", "uuid", shadow.UUID, "source", reason, "err", err)
			return err
		}
		logger.Info("editor: saved chat", "uuid", shadow.UUID, "source", reason, "exchanges", len(exchanges), "version", saved.Version())
		es.notifySaved(shadow.UUID, saved.Version())
		if name := saved.Name(); name != before {
			es.notifyChatNamed(shadow.UUID, name)
		}
		return nil
	})
}

// ChatNamed is "chat uuid is now called name", from whatever named it: a client
// holding the chat open is told the chat as it now is, a chat having no own
// attrs, and the saved notifier, when it hears chats, is told too.
func (es *EditorService) ChatNamed(uuid, name string) {
	es.notifyContainerUpdated(uuid, name, nil)
	if n, ok := es.chatListener(); ok {
		n.ChatNamed(uuid, name)
	}
}

// ChatAsked is "a question was asked of chat uuid", passed to the saved
// notifier when it hears chats.
func (es *EditorService) ChatAsked(uuid string) { es.notifyChatAsked(uuid) }

// notifyChatNamed is ChatNamed for this service's own saves.
func (es *EditorService) notifyChatNamed(uuid, name string) { es.ChatNamed(uuid, name) }

// notifyChatAsked tells the saved notifier, when it hears chats, that a question
// was asked of chat uuid.
func (es *EditorService) notifyChatAsked(uuid string) {
	if n, ok := es.chatListener(); ok {
		n.ChatAsked(uuid)
	}
}

// notifyChatAnswered tells the answered listener, when one is registered, that a
// job in chat uuid ended.
func (es *EditorService) notifyChatAnswered(uuid string) {
	es.mu.RLock()
	l := es.answered
	es.mu.RUnlock()
	if l != nil {
		l.ChatAnswered(uuid)
	}
}

// chatListener is the saved notifier as a ChatListener, when it is one.
func (es *EditorService) chatListener() (ChatListener, bool) {
	es.mu.RLock()
	defer es.mu.RUnlock()
	n, ok := es.saved.(ChatListener)
	return n, ok
}

// Refresh is "this container changed behind its open session": the session adopts
// what the container's owner now holds. Used after an OUT-OF-BAND change such as a
// version restore, a notebook's own service saving it, or a node's owner
// changing it.
//
// A document's shadow is reparsed from disk through the codec (so marker ids
// survive — the frontend can't recover them); without this the stale shadow is
// both served to the editor AND overwrites the restored file on the next flush.
// The client is not told: whoever wrote decides how it reloads. A notebook's
// session adopts the stored notebook and tells the client what changed. A node
// is resolved again and its attrs pushed to the client as a block attr update;
// one that no longer resolves closes its session.
//
// No-op when nothing is open. It does NOT flush — the owner is already
// authoritative.
func (es *EditorService) Refresh(uuid string) error {
	s := es.sessionFor(uuid)
	if s == nil {
		return nil
	}
	return s.reload(es)
}

// FlushAll writes all open shadows to disk. Called on application shutdown.
func (es *EditorService) FlushAll() {
	uuids := es.openUUIDs()
	logger.Info("editor: flush-all", "count", len(uuids))
	for _, uuid := range uuids {
		_ = es.Flush(uuid)
	}
}

// CloseAll ends every session — a document's autosave timer is stopped and its
// shadow flushed to disk — and drops them all. Use this (not FlushAll) when the EditorService itself is being
// retired — e.g. a library switch replaces it via ServiceProvider.Init. FlushAll
// leaves the armed time.AfterFunc timers running; they capture the old
// DocumentService/FileStore and would fire a delayed write against the previous
// library after the switch, leaking the old store handle until they do.
func (es *EditorService) CloseAll() {
	es.mu.Lock()
	sessions := es.sessions
	es.sessions = make(map[string]session)
	inspection := es.inspection
	es.mu.Unlock()
	logger.Info("editor: close-all", "count", len(sessions))
	for uuid, s := range sessions {
		// Dropping the inspection queue is unconditional for the same reason
		// Close's is: nil only when the field is unwired (tests).
		if inspection != nil {
			inspection.closeDocument(uuid)
		}
		es.clearFocus(uuid)
		s.close(es, "close-all")
	}
	// Drain in-flight job goroutines. Retiring the service (e.g. a library switch)
	// must not leave a completing job writing a flush against the store we are
	// abandoning — that would leak the old handle and race the successor. Closing
	// a document session above already set closed=true on its shadow, so a late job
	// flush cannot re-arm a timer; here we simply wait for the flush itself to finish.
	es.jobsWG.Wait()
}

// SetJobs wires the JobTracker EditorService uses for job-spinner lifecycle.
// Separate from BlockServices (a processor bundle) because no processor needs it.
func (es *EditorService) SetJobs(j *services.JobTracker) {
	es.jobs = j
}

// SetEngine injects the communal job engine. Post-construction (like SetJobs) so
// the root can build it after the JobTracker (which main() wires up) exists, and
// so the ~25 test constructors need no change.
func (es *EditorService) SetEngine(e *services.JobEngine) { es.engine = e }

// SetAI injects the synchronous AI brain. Post-construction (like SetEngine) so
// the root can wire it after Init. The document-lifecycle entries below call its
// sync methods inside a JobDescriptor.Work — the engine (not AIService) owns all
// concurrency now.
func (es *EditorService) SetAI(a *ai.AIService) { es.ai = a }

// SetTier gives the service what tells it which AI is configured, read when a
// container opens; with none set, no AI is.
func (es *EditorService) SetTier(tier func() domain.Tier) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.tier = tier
}

// aiAbilities are words, ability words, each true, while an AI is configured;
// nil otherwise. es.mu is held.
func (es *EditorService) aiAbilities(words []string) map[string]bool {
	if es.tier == nil || es.tier() == domain.TierDumb {
		return nil
	}
	out := map[string]bool{}
	for _, word := range words {
		out[word] = true
	}
	return out
}

// AIAbilities are what an AI can do with the notebook open under uuid, fixed
// when it opened: the notebook's ability words (domain.Notebook.AIAbilities)
// while an AI was configured then; nil otherwise, and for anything else open
// there.
func (es *EditorService) AIAbilities(uuid string) map[string]bool {
	if n, ok := es.sessionFor(uuid).(notebookSession); ok {
		return n.abilities
	}
	return nil
}

// ── Document-lifecycle jobs ─────────────────────────────────────────────────
//
// These submit document (not block) filing work to the communal engine's ai
// pool. They are the new home of what AIService.EvaluateOnClose used to do: the
// pool's worker count now bounds close-time filing concurrency (the retired
// local semaphore). Every JobDescriptor sets a non-empty Meta.Label — the status
// bar keys off it. Document jobs go through es.engine.Submit directly (not
// submitBlockJob, which is block-shaped).

// closeFilingAllowed gates automatic close-time filing to the Smart tier,
// exactly as AIService.EvaluateOnClose did (dumb mode = no CLI, so a close must
// not auto-file/discard). State is nil only in tests that bypass wiring; there we
// proceed so the fan-out is exercised.
func (es *EditorService) closeFilingAllowed() bool {
	if es.services.State == nil {
		return true
	}
	return es.services.State.LoadSettings().Tier() == domain.TierSmart
}

// submitDocFiling builds and submits one document filing JobDescriptor. label
// must be non-empty. Filing failure is non-fatal — it is logged, never surfaced.
//
// A container that is never filed (neverFiled) is refused here, so every filing
// verb refuses it.
func (es *EditorService) submitDocFiling(id, jobPrefix, label string, fileAfter, allowDiscard, spinTab bool) {
	if es.neverFiled(id) {
		logger.Info("editor: filing refused for a container that is not a document", "uuid", id, "job", jobPrefix+id)
		return
	}
	es.engine.Submit(services.JobDescriptor{
		Category: block.CategoryAI,
		Meta:     domain.JobInfo{JobID: jobPrefix + id, Label: label, DocID: id, SpinTab: spinTab},
		Work:     func() (any, error) { return es.ai.EvaluateAndFileDoc(id, fileAfter, allowDiscard) },
		OnError: func(err error) {
			logger.Warn("editor: document filing failed", "job", jobPrefix+id, "uuid", id, "err", err)
		},
	})
}

// neverFiled reports whether id names a container that is never filed: one open as
// anything but a document, or a notebook, open or not.
func (es *EditorService) neverFiled(id string) bool {
	if s := es.sessionFor(id); s != nil {
		_, err := s.document()
		return errors.Is(err, ErrNotDocument)
	}
	es.mu.RLock()
	notebooks := es.notebooks
	es.mu.RUnlock()
	if notebooks == nil {
		return false
	}
	_, err := notebooks.Load(id)
	return err == nil
}

// alreadyFiled reports whether id names a document that has already been promoted
// to the Library (a Note). Close-time smart filing skips these: re-running the AI
// evaluation on an already-filed note wastes a CLI call and never changes its
// filed state. A load error (unknown/deleted uuid, or a test with a synthetic id)
// returns false so a legitimate unfiled buffer is never silently skipped. Only the
// CLOSE paths consult this — explicit user file actions (FileDocument/KeepAndFile/
// UpdateMetadata) deliberately re-evaluate filed notes.
func (es *EditorService) alreadyFiled(id string) bool {
	if es.documents == nil {
		return false
	}
	doc, err := es.documents.LoadByUUID(id)
	if err != nil {
		return false
	}
	return doc.Kind() == domain.KindNote
}

// CloseAllAndFile evaluates + files every closing document on the ai worker pool.
// Replaces AIService.EvaluateOnClose/runCloseFiling for the "Close All Tabs" path:
// the local semaphore folds into the engine's ai pool. Every UNFILED closing doc
// is still evaluated on close (the close-files-nothing regression stays fixed);
// already-filed notes are skipped — re-filing a Note on close is wasted AI work.
func (es *EditorService) CloseAllAndFile(ids []string) {
	if !es.closeFilingAllowed() {
		return
	}
	for _, id := range ids {
		if es.alreadyFiled(id) {
			continue
		}
		es.submitDocFiling(id, "file:", "Filing…", true, true, false)
	}
}

// CloseDocument flushes the open shadow (so the latest content is on disk) then
// submits one close-time filing job. Replaces AIService.EvaluateOnClose(id) for
// the single-tab HTTP close path. Flush no-ops when the doc is not open. An
// already-filed note is flushed but NOT re-filed — smart filing on close is only
// for unfiled buffers. A notebook is neither flushed nor filed.
func (es *EditorService) CloseDocument(id string) {
	if !es.closeFilingAllowed() {
		return
	}
	_ = es.Flush(id)
	if es.alreadyFiled(id) {
		return
	}
	es.submitDocFiling(id, "file:", "Filing…", true, true, false)
}

// FileDocument submits an explicit "file this note" user action (evaluate + file,
// no discard). Unlike CloseDocument this is NOT tier-gated: the user explicitly
// asked for it. Routed through the engine's ai pool like every other filing job.
func (es *EditorService) FileDocument(id string) {
	es.submitDocFiling(id, "file:", "Filing note…", true, false, true)
}

// UpdateMetadata submits an explicit metadata-only evaluation (no file, no
// discard). Not tier-gated — the user asked for it directly.
func (es *EditorService) UpdateMetadata(id string) {
	es.submitDocFiling(id, "meta:", "Updating metadata…", false, false, true)
}

// KeepAndFile files a note the user explicitly kept (evaluate + file, no discard).
// Not tier-gated. The user_intent="keep" write stays in the handler (user-owned).
func (es *EditorService) KeepAndFile(uuid string) {
	es.submitDocFiling(uuid, "file:", "Filing note…", true, false, true)
}

// NameNow satisfies domain.ContainerNamer for documents.
func (es *EditorService) NameNow(_ context.Context, uuid string) error {
	es.UpdateMetadata(uuid)
	return nil
}

// Refusal satisfies domain.ContainerNamer for documents.
func (es *EditorService) Refusal(err error) string {
	return "document not found"
}

// submitBlockJob turns a block ProcessorJob into a JobDescriptor and submits it
// to the communal engine, guaranteeing Apply-before-finish and finish-once. The
// wrap lives here because Apply and onDone (the attr-diff/shadow merge) operate
// on EditorService-owned data. onDone is the caller's finish closure.
//
// INVARIANT: every submitted job has a non-empty Label — a nil DescribeJob is
// never submitted, and a non-nil ProcessorJob is real async work that MUST label
// itself for the status bar. An empty Label is a processor programming error.
func (es *EditorService) submitBlockJob(job block.ProcessorJob, meta domain.JobInfo, blk *domain.SieveBlock, onDone func(err error)) {
	if meta.Label == "" {
		panic(fmt.Sprintf("submitBlockJob: block %q (kind via meta) has an empty Label — a submitted ProcessorJob must declare a non-empty Label", meta.JobID))
	}
	es.engine.Submit(services.JobDescriptor{
		Category: job.Category,
		Meta:     meta,
		Work:     job.Work,
		OnFinished: func(result any) {
			if job.Apply != nil {
				job.Apply(result, blk)
			}
			onDone(nil)
		},
		OnError: func(err error) { onDone(err) },
	})
}

func (es *EditorService) SetServices(svc block.BlockServices) {
	es.services = svc
}

// CreateBlock is the canonical block creation path for UI-triggered creation
// (keyboard shortcut, toolbar button). Generates a fresh block ID.
func (es *EditorService) CreateBlock(uuid, kind string, overrides map[string]interface{}, index int) (id string, rawYaml string, err error) {
	return es.createBlockWithID(uuid, kind, ident.New(), overrides, nil, index)
}

// validateClientID is the server's whole job on the identity of a block it did
// not name (issue #96). A UUIDv7 is unique without coordination, so a block born
// in a lens can carry the durable id it will keep — Go stops being the sole MINTER
// and becomes the sole VALIDATOR. There are exactly two ways a given name is not
// acceptable, and both are refusals rather than corrections: a silently-substituted
// id would leave the client addressing a block that no longer answers to it.
//
//	MALFORMED  — anything that is not the canonical UUID form. ident.Valid is the
//	             one predicate, shared with the client, so both ends agree about
//	             what an id even is.
//	TAKEN      — this document already holds it. Adopting it would merge two
//	             blocks the client believes are distinct.
//
// An empty id is not a client id at all (Go is about to mint one) and passes.
func (es *EditorService) validateClientID(uuid, blockID string) error {
	if blockID == "" {
		return nil
	}
	if !ident.Valid(blockID) {
		return fmt.Errorf("create-block: refusing malformed block id %q", blockID)
	}
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return fmt.Errorf("create-block: %w", err)
	}
	if _, taken := shadow.SnapshotBlock(blockID); taken {
		return fmt.Errorf("create-block: block id %q is already in document %q", blockID, uuid)
	}
	return nil
}

// ResolveAnchor turns a wire anchor into the top-level index a new block takes in
// uuid's tree — the one translation between how the wire names a position (by the
// block it follows) and how every creation path here takes one (an int). A
// document nobody has open resolves to block.AppendIndex, as does an anchor
// naming a block the document does not hold; block.Anchor says why.
func (es *EditorService) ResolveAnchor(uuid string, anchor block.Anchor) int {
	shadow := es.shadowFor(uuid)
	if shadow == nil {
		return block.AppendIndex
	}
	return shadow.ResolveAnchor(anchor)
}

// createBlockWithID creates a block using a caller-supplied ID at a caller-supplied
// document index. Used by HandlePaste so the pre-generated ID (passed to PasteMatch)
// is reused. index is the position among top-level blocks; block.AppendIndex — any
// negative index — appends, and one past the end clamps there. The block is inserted through the SAME
// create-block op as every other create — no separate append path.
func (es *EditorService) createBlockWithID(uuid, kind, blockID string, overrides map[string]interface{}, aliases []string, index int) (id string, rawYaml string, err error) {
	return es.createBlock(uuid, kind, blockID, overrides, aliases, index, true)
}

// createBlock is the one creation primitive. notify controls the WS render-back
// (insert-block): true for all create paths (the frontend inserts the new block
// positionally as a tracked PM transaction, preserving undo). aliases carries the
// block's lineage when a create op brings it (usually nil — lineage normally accrues
// via gc/merge). A block the document kept under blockID and kind is put back as
// Go stored it instead of one built from overrides (see ShadowDocument's kept),
// and its job dispatches only if it was left PENDING.
func (es *EditorService) createBlock(uuid, kind, blockID string, overrides map[string]interface{}, aliases []string, index int, notify bool) (id string, rawYaml string, err error) {
	defer func() {
		if err == nil {
			es.DispatchJobIfNeeded(uuid, id)
		}
	}()

	shadow, err := es.documentOf(uuid)
	if err != nil {
		return "", "", fmt.Errorf("create-block: %w", err)
	}
	if err = es.validateClientID(uuid, blockID); err != nil {
		return "", "", err
	}
	processor := block.GetProcessor(kind)
	if processor == nil {
		return "", "", fmt.Errorf("no processor registered for kind %q", kind)
	}
	id = blockID
	attrs := processor.InitAttrs(id, overrides)
	if err = shadow.ApplyOp(block.BlockOp{Type: "create-block", BlockID: id, Kind: kind, Attrs: attrs, Aliases: aliases, Index: index}); err != nil {
		return "", "", err
	}
	sieveBlock, _ := shadow.SnapshotBlock(id)
	rawYaml, err = fencedblock.SerializeYaml[map[string]interface{}](sieveBlock.Attrs)
	if err != nil {
		return "", "", err
	}

	if notify {
		// The render-back states where the block ACTUALLY landed, which an append does
		// not know going in: the client places the server's node at the index coming
		// back, so it must be a real position and never a sentinel.
		es.notifyBlockCreated(uuid, sieveBlock, shadow.IndexOfBlock(id))
	}

	return id, rawYaml, nil
}

// HandlePasteSlice reconstructs a copied multi-block selection server-side. The
// slice is an ordered list of per-block ContentEntry sets (a sequence of "normal
// pastes"). Each item is paste-matched (prose claims its sieve/prose terminally),
// Transformed, and created at cursorIndex+i with a fresh backend id — so the whole
// selection round-trips into Go's tree, positioned, ids and all. Returns the created
// blocks in order for the frontend to render in one batch (no per-block WS push).
func (es *EditorService) HandlePasteSlice(uuid string, slice [][]block.ContentEntry, index int) ([]block.FrontendBlock, error) {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return nil, fmt.Errorf("paste-slice: %w", err)
	}
	if index < 0 {
		index = len(shadow.SnapshotBlocks())
	}
	var created []block.FrontendBlock
	for i, entries := range slice {
		// Each created block renders back via insert-block (tracked insert at its index),
		// so the frontend renders the whole batch positionally without a full reload.
		// Only a block outcome has something to render back. An item that claims no
		// kind (or that is nothing but a link, which paste turns into inline content
		// with nowhere to go in a block batch) is skipped, as the no-match case
		// always was.
		res := es.HandlePaste(uuid, entries, index+i)
		if !res.IsBlock() {
			logger.Warn("paste-slice: item produced no block", "uuid", uuid, "outcome", res.Outcome)
			continue
		}
		if blk, found := shadow.SnapshotBlock(res.ID); found {
			created = append(created, block.FrontendBlock{ID: blk.ID, Kind: blk.Kind, Attrs: blk.Attrs, Aliases: blk.Aliases})
		}
	}
	return created, nil
}

// NewDocument creates an untitled note, as a new note is created, called name
// when name is not empty, holding a copy of blocks in their order, and answers
// its uuid. Each block is placed as a paste of it copied out of container source
// is: its kind's processor builds the copy from the block's own view, so every
// block and element id is minted afresh and whatever the block holds of source is
// the new document's own — an asset copied, or drawn again by the copy's own job.
// A block no kind builds is left out. The new document is written to disk and
// left open, so a job a copy dispatched finishes on it; nothing in source is
// changed and nothing links the two.
func (es *EditorService) NewDocument(name, source string, blocks []domain.SieveBlock) (string, error) {
	doc, err := es.documents.New()
	if err != nil {
		return "", fmt.Errorf("new document: %w", err)
	}
	if strings.TrimSpace(name) != "" {
		if doc, err = es.documents.Rename(doc, strings.TrimSpace(name)); err != nil {
			return "", fmt.Errorf("new document: %w", err)
		}
	}
	uuid := doc.UUID()
	if err := es.Open(uuid); err != nil {
		return "", fmt.Errorf("new document %s: %w", uuid, err)
	}
	slice := make([][]block.ContentEntry, 0, len(blocks))
	for _, blk := range blocks {
		view, err := json.Marshal(blk.Attrs)
		if err != nil {
			return "", fmt.Errorf("new document %s: block %s: %w", uuid, blk.ID, err)
		}
		slice = append(slice, []block.ContentEntry{{MIMEType: "sieve/" + blk.Kind, Content: string(view),
			Context: map[string]interface{}{"container": source}}})
	}
	if _, err := es.HandlePasteSlice(uuid, slice, block.AppendIndex); err != nil {
		return "", fmt.Errorf("new document %s: %w", uuid, err)
	}
	if err := es.Flush(uuid); err != nil {
		return "", fmt.Errorf("new document %s: %w", uuid, err)
	}
	return uuid, nil
}

// HandlePaste runs paste matchers and delegates to CreateBlock on the first match.
// The created block renders back via insert-block (tracked insert at its index) —
// no separate softReloadContent needed. It is the secondary creation path; prefer
// CreateBlock directly for UI-triggered creation.
//
// The result says what the paste DID, not merely whether a matcher fired: a block
// was created, Go composed content for the caret, or Sieve did nothing and the
// frontend replays the clipboard itself. A matched kind whose Transform declines
// (returns nil) did nothing: no block is created and the result is PasteNothing.
func (es *EditorService) HandlePaste(uuid string, entries []block.ContentEntry, index int) block.PasteResult {
	return es.paste(uuid, entries, index, block.ActionPaste)
}

// HandlePlacement is HandlePaste for views the host chose to place rather than a
// clipboard: the registry is matched and the processor builds the block under
// ActionPlace, and the block is never marked a smart paste, because a deliberate
// placement has no guess to undo.
func (es *EditorService) HandlePlacement(uuid string, entries []block.ContentEntry, index int) block.PasteResult {
	return es.paste(uuid, entries, index, block.ActionPlace)
}

// paste creates the block entries match under action at index. Only an
// ActionPaste detection match is recorded on the block as a smart paste.
//
// Any container but a document is refused before anything is matched: it takes no paste,
// and a matcher's Transform may do real work.
func (es *EditorService) paste(uuid string, entries []block.ContentEntry, index int, action block.Action) block.PasteResult {
	if _, err := es.documentOf(uuid); errors.Is(err, ErrNotDocument) {
		logger.Warn("paste: refused", "uuid", uuid, "err", err)
		return block.PasteNothing()
	}
	matchKind, processor, fromDetection, ok := block.FirstPasteMatch(entries, action)
	if !ok {
		// No kind claims it. Views that are nothing but a hyperlink still get the one
		// smart a link keeps — its title — as ordinary content (#67); everything else
		// is not a Sieve concern.
		return block.NewLinkPaste(es.services.LinkPreview).Result(entries)
	}
	blockID := ident.New()
	overrides := processor.Transform(block.ContentEntries(entries).ViewFirst(matchKind), uuid, blockID, action)
	if overrides == nil {
		logger.Warn("paste: processor declined the entries", "uuid", uuid, "kind", matchKind)
		return block.PasteNothing()
	}
	if fromDetection && action == block.ActionPaste {
		overrides["smartPaste"] = true
	}
	id, raw, err := es.createBlockWithID(uuid, matchKind, blockID, overrides, nil, index)
	if err != nil {
		logger.Warn("paste: create failed", "uuid", uuid, "kind", matchKind, "error", err)
		return block.PasteNothing()
	}
	return block.PasteBlock(matchKind, id, raw)
}

// DetectExtractions composes the offer set for a source in this document. It is the
// document-scoped half of block.DetectExtractions: content a source merely HOLDS
// lives in the document directory, so only a caller that knows the uuid can put it
// in front of the recognisers.
func (es *EditorService) DetectExtractions(uuid, sourceKind string, entries []block.ContentEntry) []block.SupportedActions {
	return block.DetectExtractions(sourceKind, block.MaterialiseEntries(uuid, entries))
}

// CreateBlockFromEntries applies a recognised action. PASTE/EXTRACT create a new block;
// TRANSFORM replaces sourceID in place (preserving its document position). The frontend
// posted the operation — the backend does not re-derive it. For TRANSFORM, sourceID is
// the id of the top-level block being replaced (native nodes are prose blocks with ids).
//
// sourceID is also the POSITION: an additive extract lands directly after the block
// it came from, so the caller states no index. An empty or unknown sourceID appends.
func (es *EditorService) CreateBlockFromEntries(uuid, kind string, entries []block.ContentEntry, action block.Action, sourceID string) (id, rawYaml string, err error) {
	if _, err := es.documentOf(uuid); errors.Is(err, ErrNotDocument) {
		return "", "", fmt.Errorf("%s: %w", action, err)
	}
	processor := block.GetProcessor(kind)
	if processor == nil {
		return "", "", fmt.Errorf("no processor registered for kind %q", kind)
	}
	// The offer being played back may have stood on content a source is holding, so
	// the playback must see exactly what detection saw.
	entries = block.MaterialiseEntries(uuid, entries)

	if action == block.ActionTransform || action == block.ActionUndoSmartPaste {
		return es.transformInPlace(uuid, kind, processor, entries, sourceID, action)
	}

	blockID := ident.New()
	overrides := processor.Transform(entries, uuid, blockID, action)
	if overrides == nil {
		return "", "", fmt.Errorf("%s: processor %q could not transform entries into a block", action, kind)
	}
	index := es.ResolveAnchor(uuid, block.Anchor{AfterBlockID: sourceID})
	return es.createBlockWithID(uuid, kind, blockID, overrides, nil, index)
}

// transformInPlace replaces sourceID with a new block of kind, preserving the source's
// id and document position (the OpTransform definition).
func (es *EditorService) transformInPlace(uuid, kind string, processor block.BlockProcessor, entries []block.ContentEntry, sourceID string, action block.Action) (id, rawYaml string, err error) {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return "", "", fmt.Errorf("transform: %w", err)
	}
	if sourceID == "" {
		return "", "", fmt.Errorf("transform: no source block id")
	}
	overrides := processor.Transform(entries, uuid, sourceID, action)
	if overrides == nil {
		return "", "", fmt.Errorf("transform: processor %q could not transform entries", kind)
	}
	attrs := processor.InitAttrs(sourceID, overrides)
	newBlock := domain.SieveBlock{ID: sourceID, Kind: kind, Attrs: attrs}
	if !shadow.ReplaceBlock(sourceID, newBlock) {
		return "", "", fmt.Errorf("transform: source block %q not found", sourceID)
	}
	rawYaml, err = fencedblock.SerializeYaml[map[string]interface{}](attrs)
	if err != nil {
		return "", "", err
	}
	es.notifyBlockReplaced(uuid, sourceID, newBlock)
	es.DispatchJobIfNeeded(uuid, sourceID)
	return sourceID, rawYaml, nil
}

// applyBlockUpdate is THE uniform update path, run identically for every kind
// (prose/code/diagram/log): merge the patch into the live tree, let the processor
// react, notify the client with the merged result, and dispatch any job the change
// moved to PENDING. The per-kind behaviour lives entirely in the processor
// (OnChange/RunJob) — this orchestration never branches on kind. Reached only
// through HandleBlockOp's update-block case (block-op is the single granular
// mutation path).
//
// It renders back as an ATTRS MERGE, the render-back for a change the client is
// already holding the result of: it sent the op. A mutation Go itself executed
// renders back by replacement instead — see ReplaceText.
func (es *EditorService) applyBlockUpdate(uuid string, op block.BlockOp) error {
	blk, present, err := es.mergeAndReact(uuid, op)
	if err != nil || !present {
		return err
	}
	es.notifyBlockUpdated(uuid, blk)
	es.DispatchJobIfNeeded(uuid, op.BlockID)
	return nil
}

// replaceBlock installs a block the CLIENT already holds in place of the one Go
// holds under that id. It is how a client states a change of kind it made itself
// — the undo or redo of a transform — which no attrs merge can express. A block
// the document kept under that id and kind is put back as Go stored it and the
// op's attrs are not read (see ShadowDocument's kept); otherwise the block keeps
// its id, slot and aliases and takes the op's kind and the attrs that kind's
// InitAttrs makes of the op's.
//
// It renders back as a CREATE: the client led and is holding the result, so the
// echo only brings followers to the new kind. A host rewrite's replace-block echo
// would have the client place the block again over the one it holds.
func (es *EditorService) replaceBlock(uuid string, op block.BlockOp) error {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return fmt.Errorf("replace-block: %w", err)
	}
	processor := block.GetProcessor(op.Kind)
	if processor == nil {
		return fmt.Errorf("replace-block: no processor registered for kind %q", op.Kind)
	}
	op.Attrs = processor.InitAttrs(op.BlockID, op.Attrs)
	if err := shadow.ApplyOp(op); err != nil {
		return err
	}
	blk, _ := shadow.SnapshotBlock(op.BlockID)
	es.notifyBlockCreated(uuid, blk, shadow.IndexOfBlock(op.BlockID))
	es.DispatchJobIfNeeded(uuid, op.BlockID)
	return nil
}

// mergeAndReact is the half of a granular mutation that every caller shares:
// merge the patch into the live tree (attrs additive, aliases replaced when
// present), let the processor react via OnChange, and merge back only what
// OnChange itself changed. It returns the block as it now stands — what a caller
// renders back, on whichever lane it chooses.
//
// present is false when there is nothing to render back at all: no processor is
// registered for the kind, or the block did not survive the merge.
func (es *EditorService) mergeAndReact(uuid string, op block.BlockOp) (blk domain.SieveBlock, present bool, err error) {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return domain.SieveBlock{}, false, fmt.Errorf("update-block: %w", err)
	}

	// Prose's body is just Attrs["content"], merged like any other key — no
	// kind-special handling.
	shadow.MergeBlock(domain.SieveBlock{ID: op.BlockID, Kind: op.Kind, Attrs: op.Attrs, Aliases: op.Aliases})

	processor := block.GetProcessor(op.Kind)
	if processor == nil {
		return domain.SieveBlock{}, false, nil
	}

	// Snapshot the merged state (patch + existing attrs) for OnChange, then merge
	// back only what OnChange itself changed.
	snap, ok := shadow.SnapshotBlock(op.BlockID)
	if !ok {
		return domain.SieveBlock{}, false, nil
	}
	blkCopy := &domain.SieveBlock{ID: snap.ID, Kind: snap.Kind, Attrs: snap.Attrs}
	attrsBefore := make(map[string]interface{}, len(snap.Attrs))
	for k, v := range snap.Attrs {
		attrsBefore[k] = v
	}

	processor.OnChange(blkCopy)

	attrsChanged := make(map[string]interface{})
	for k, v := range blkCopy.Attrs {
		if attrsBefore[k] != v {
			attrsChanged[k] = v
		}
	}
	if len(attrsChanged) > 0 {
		shadow.MergeBlock(domain.SieveBlock{ID: op.BlockID, Kind: op.Kind, Attrs: attrsChanged})
	}

	blkFinal, okFinal := shadow.SnapshotBlock(op.BlockID)
	if !okFinal {
		return domain.SieveBlock{}, false, nil
	}
	return domain.SieveBlock{ID: op.BlockID, Kind: op.Kind, Attrs: blkFinal.Attrs}, true, nil
}

// DispatchJobIfNeeded checks if the block — a top-level block or an element of one
// — has status PENDING. If so, it claims the block's run (claimJob) and runs the
// job in its own goroutine.
func (es *EditorService) DispatchJobIfNeeded(uuid, blockID string) {
	claimed, ok := es.claimJob(uuid, blockID)
	if !ok {
		return
	}
	// Track the goroutine so a retiring service / a WaitForJobs caller can block
	// until the job (and the flush its completion writes) has fully finished.
	es.jobsWG.Add(1)
	go func() {
		defer es.jobsWG.Done()
		es.RunJob(context.Background(), uuid, claimed)
	}()
}

// claimJob atomically claims the run of the block blockID (JobHolder.TryDispatch),
// notifies the listener of every block the claim changed (as the top-level block
// that is it or holds it), saves, and returns the id of the block whose job is
// to run. That is blockID, except in a chat, where the claim may fold the
// exchanges queued after it into its run and the run is the batch's last. It
// returns false when there is nothing to run: the block is not PENDING, or a
// chat refuses it while another exchange is being answered.
func (es *EditorService) claimJob(uuid, blockID string) (string, bool) {
	s, jobs, err := es.jobsOf(uuid)
	if err != nil {
		return "", false
	}
	claimed, ok := jobs.TryDispatch(blockID)
	if !ok {
		return "", false
	}
	es.runs.start(claimed.ID)
	changed := []string{claimed.ID}
	if c, chat := s.(chatSession); chat {
		if batch := c.shadow.Batch(claimed.ID); len(batch) > 0 {
			changed = batch
		}
	}
	for _, id := range changed {
		if holder, ok := jobs.SnapshotHolder(id); ok {
			es.notifyBlockUpdated(uuid, holder)
		}
	}
	// Save what the session still holds open; a session closed since the claim
	// was saved by its close.
	if s := es.sessionFor(uuid); s != nil {
		_ = s.save(es, "explicit")
	}
	return claimed.ID, true
}

// WaitForJobs blocks until every dispatched block-job goroutine has fully
// returned — INCLUDING the flush a completing job writes to disk. It is the
// settle seam: a caller (or a test before TempDir cleanup) that needs dispatched
// work to be durably on disk waits here. It does NOT stop the autosave debounce
// timer — that is Close/CloseAll's concern.
func (es *EditorService) WaitForJobs() {
	es.jobsWG.Wait()
}

// applyJobUpdate safely applies block updates resulting from a background job.
// ALL mutations flow through the session's JobHolder — the single update path.
// settles says whether the job has ended, rather than reported progress; either
// way the session is saved after the update. If the container is closed, we open
// it transiently, apply through the same path, then close it (Close saves with
// reason "close").
func (es *EditorService) applyJobUpdate(uuid, blockID, kind string, updates map[string]interface{}, deletes []string, settles bool) {
	if settles {
		es.runs.end(blockID)
	}
	s, jobs, err := es.jobsOf(uuid)

	openedTransiently := false
	if err != nil {
		if !errors.Is(err, ErrNotOpen) {
			// Open, and holding no jobs: there is nothing to patch, and the session
			// is its opener's to close.
			logger.Warn("editor: job update for a container that holds no jobs", "uuid", uuid, "err", err)
			return
		}
		// Container is closed: open it transiently so the update flows through
		// its JobHolder. recoverStuck=false — a background open must not spawn
		// recovery jobs that race the Close below. Do NOT hold es.mu across open.
		if err := es.open(uuid, false); err != nil {
			logger.Warn("editor: job update failed to open doc transiently", "uuid", uuid, "err", err)
			return
		}
		openedTransiently = true

		s, jobs, err = es.jobsOf(uuid)
		if err != nil {
			// A notebook or a node opens holding no jobs: no job writes into one.
			logger.Warn("editor: job update shadow missing after transient open", "uuid", uuid)
			es.Close(uuid)
			return
		}
	}

	if len(updates) > 0 {
		jobs.PatchBlock(domain.SieveBlock{ID: blockID, Kind: kind, Attrs: updates})
	}
	for _, k := range deletes {
		jobs.DeleteBlockAttr(blockID, k)
	}
	reason := "job-progress"
	if settles {
		reason = "job-complete"
	}
	_ = s.save(es, reason)

	// An element's change is told as the top-level block holding it.
	if holder, ok := jobs.SnapshotHolder(blockID); ok {
		es.notifyBlockUpdated(uuid, holder)
	}
	if c, chat := s.(chatSession); chat && settles {
		es.notifyChatAnswered(uuid)
		// The settled run frees the chat: what was asked meanwhile goes now, as
		// one run. In a transient session its job is described and submitted
		// synchronously, before the Close below takes the session away.
		if next, ok := c.shadow.NextQueued(); ok {
			if !openedTransiently {
				es.DispatchJobIfNeeded(uuid, next)
			} else if claimed, ok := es.claimJob(uuid, next); ok {
				es.RunJob(context.Background(), uuid, claimed)
			}
		}
	}

	if openedTransiently {
		// Close flushes (reason "close") and removes the shadow from the map.
		es.Close(uuid)
	}
}

// AnswerHolding is what an answer held in an open container takes: any block, a
// job a block lands waiting on run by the engine and what it makes kept by the
// container.
func (es *EditorService) AnswerHolding() domain.AnswerHolding {
	return domain.AnswerHolding{RunsJobs: true}
}

// AppendToAnswer adds el to the answer of the exchange being answered, in its
// open container, and tells the client; startOver makes el the whole answer,
// replacing whatever an earlier run left there. An element born PENDING has its
// kind's job dispatched as any block's is, its result merged into the element;
// otherwise nothing is saved, and the exchange's job's end saves the answer. An
// exchange whose container is not open or holds no jobs, that is gone, or whose
// job is not running is refused.
func (es *EditorService) AppendToAnswer(ex domain.Exchange, el domain.SieveBlock, startOver bool) error {
	_, jobs, err := es.jobsOf(ex.Container)
	if err != nil {
		return fmt.Errorf("the container holding this exchange: %w", err)
	}
	blk, err := jobs.AppendElement(ex.Block, block.AnswerAttr, el, startOver)
	if err != nil {
		return err
	}
	es.notifyBlockUpdated(ex.Container, blk)
	es.DispatchJobIfNeeded(ex.Container, el.ID)
	return nil
}

// chatOf returns uuid's open chat. Nothing open is ErrNotOpen; anything else
// open there is ErrNotChat.
func (es *EditorService) chatOf(uuid string) (*block.ShadowChat, error) {
	s := es.sessionFor(uuid)
	if s == nil {
		return nil, fmt.Errorf("%w for uuid %q", ErrNotOpen, uuid)
	}
	c, ok := s.(chatSession)
	if !ok {
		return nil, fmt.Errorf("%w: %s", domain.ErrNotChat, uuid)
	}
	return c.shadow, nil
}

// AppendExchange asks question in the open chat uuid and answers the new
// exchange's id. The question blocks become, verbatim and in order, the
// question elements of a new ai-block, made by the ai-block processor's
// InitAttrs and so born PENDING; an element with no id is given one. The
// exchange is appended after the last, the chat saved, the saved notifier told
// the chat was asked (ChatListener) and the client told of a created block. Its
// job is dispatched now when the chat is idle; while another exchange is being
// answered it waits PENDING, and goes, folded with whatever else was asked
// meanwhile, as the next run (ShadowChat.TryDispatch). A chat that is not open, and a question
// with no blocks, are refused.
func (es *EditorService) AppendExchange(uuid string, question []domain.SieveBlock) (string, error) {
	shadow, err := es.chatOf(uuid)
	if err != nil {
		return "", fmt.Errorf("append-exchange: %w", err)
	}
	if len(question) == 0 {
		return "", fmt.Errorf("append-exchange: chat %s: a question holds at least one block", uuid)
	}
	processor := block.GetProcessor(block.KindAIBlock)
	if processor == nil {
		return "", fmt.Errorf("append-exchange: no processor registered for kind %q", block.KindAIBlock)
	}
	elements := make(domain.Elements, len(question))
	for i, b := range question {
		elements[i] = domain.NewSieveBlock(b.Kind, b.ID, b.Clone().Attrs)
	}
	id := ident.New()
	exchange := domain.SieveBlock{ID: id, Kind: block.KindAIBlock,
		Attrs: processor.InitAttrs(id, map[string]interface{}{block.QuestionAttr: elements})}
	if err := shadow.AppendExchange(exchange); err != nil {
		return "", fmt.Errorf("append-exchange: %w", err)
	}
	if err := es.saveChat(shadow, "exchange-asked"); err != nil {
		return "", fmt.Errorf("append-exchange: %w", err)
	}
	es.notifyChatAsked(uuid)
	if created, ok := shadow.SnapshotBlock(id); ok {
		es.notifyBlockCreated(uuid, created, shadow.IndexOfBlock(id))
	}
	es.DispatchJobIfNeeded(uuid, id)
	return id, nil
}

// RetryBlockJob runs the job of block id in the open container uuid again: the block, a top-level
// block or an element of one, is made PENDING, stamped now with its error cleared, and its job
// dispatched. A container that holds no jobs asks the kind of its top-level block id whether it
// runs its own job (block.OwnJobRunner), and that kind's answer is the retry's. A container that is
// not open, one that holds no jobs whose block's kind runs none, an id it does not hold, and a block
// the container's own rule refuses (a chat's exchange that has an answer, is being answered, or was
// folded into a later one's run) are refused, and nothing changes.
func (es *EditorService) RetryBlockJob(uuid, id string) error {
	s, jobs, err := es.jobsOf(uuid)
	if err != nil {
		if blk, runner, ok := es.ownJobRunner(uuid, id); ok {
			return runner.RetryOwnJob(uuid, blk)
		}
		return fmt.Errorf("retry-block-job %s: %w", id, err)
	}
	if err := s.admitRetry(id); err != nil {
		return fmt.Errorf("retry-block-job %s: %w", id, err)
	}
	// Status and createdAt are both reset: the DISPATCHED update told to the client carries the
	// fresh createdAt, so the client does not take the retried job for a stale one.
	if !jobs.PatchBlock(domain.SieveBlock{ID: id, Attrs: map[string]interface{}{
		"status":    block.BlockStatusPending,
		"createdAt": time.Now().UTC().Format(time.RFC3339),
		"error":     "",
	}}) {
		return fmt.Errorf("retry-block-job %s: container %s holds no such block", id, uuid)
	}
	es.DispatchJobIfNeeded(uuid, id)
	return nil
}

// ownJobRunner is the top-level block id of the session open under uuid, and
// its kind, when that kind runs its own job (block.OwnJobRunner); false
// otherwise, an element of a block included.
func (es *EditorService) ownJobRunner(uuid, id string) (domain.SieveBlock, block.OwnJobRunner, bool) {
	s := es.sessionFor(uuid)
	if s == nil {
		return domain.SieveBlock{}, nil, false
	}
	for _, blk := range s.blocks() {
		if blk.ID != id {
			continue
		}
		runner, ok := block.GlobalRegistry().Get(blk.Kind).(block.OwnJobRunner)
		return blk, runner, ok
	}
	return domain.SieveBlock{}, nil, false
}

// IsChat reports whether the session open under uuid is a chat.
func (es *EditorService) IsChat(uuid string) bool {
	_, ok := es.sessionFor(uuid).(chatSession)
	return ok
}

// RunJob asks the block's processor to DESCRIBE its job (DescribeJob), then routes
// it through the communal engine via submitBlockJob. The framework owns the
// lifecycle: the engine runs Work on a per-Category worker pool and drives the job
// tracker via meta; on success it runs the processor's Apply against blkCopy, then
// the finish closure diffs blkCopy vs the pre-job snapshot and merges the delta into
// the shadow (applyJobUpdate). On error the finish closure sets status=ERROR — the
// framework's uniform error handling, so no processor writes tracking/finish code.
func (es *EditorService) RunJob(ctx context.Context, uuid, blockID string) {
	// A run that ends before its job is handed on never settles: it is not running.
	handedOn := false
	defer func() {
		if !handedOn {
			es.runs.end(blockID)
		}
	}()
	_, jobs, err := es.jobsOf(uuid)
	if err != nil {
		return
	}

	// One lock: a deep copy of the target block (for Apply to mutate) plus an
	// immutable ContainerView the job uses to resolve any block by id.
	snap, doc, ok := jobs.SnapshotForJob(blockID)
	if !ok {
		return
	}
	kind := snap.Kind
	blkCopy := &domain.SieveBlock{ID: snap.ID, Kind: snap.Kind, Attrs: snap.Attrs}
	attrsBefore := make(map[string]interface{}, len(snap.Attrs))
	for k, v := range snap.Attrs {
		attrsBefore[k] = v
	}

	processor := block.GetProcessor(kind)
	if processor == nil {
		return
	}

	// notify lets the processor push intermediate attr updates mid-job
	// (e.g. push src immediately after saving, before slow AI describe).
	notify := func(bID string, partialAttrs map[string]interface{}) {
		es.applyJobUpdate(uuid, bID, kind, partialAttrs, nil, false)
	}

	job := processor.DescribeJob(block.JobContext{
		Ctx:    ctx,
		UUID:   uuid,
		Doc:    doc,
		Block:  blkCopy,
		Notify: notify,
	})
	// A nil *ProcessorJob means "no async work for this block". Such blocks are
	// created COMPLETE by their processor's InitAttrs (the settle-at-creation rule),
	// so there is nothing to do here — never submit, never settle at runtime.
	if job == nil {
		return
	}

	// finish runs after Work (+Apply on success). It merges the attr delta the
	// job produced into the shadow through the single update path, or on error sets
	// the UNIFORM framework error state ({status, error}) — TIMEOUT vs ERROR — so no
	// processor writes error-rendering code.
	finish := func(err error) {
		if err != nil {
			es.applyJobUpdate(uuid, blockID, kind, map[string]interface{}{
				"status": es.classifyJobError(err),
				"error":  err.Error(),
			}, nil, true)
			return
		}
		updates := make(map[string]interface{})
		var deletes []string
		for k, vAfter := range blkCopy.Attrs {
			vBefore, exists := attrsBefore[k]
			if !exists || !reflect.DeepEqual(vBefore, vAfter) {
				updates[k] = vAfter
			}
		}
		for k := range attrsBefore {
			if _, exists := blkCopy.Attrs[k]; !exists {
				deletes = append(deletes, k)
			}
		}
		es.applyJobUpdate(uuid, blockID, kind, updates, deletes, true)
	}

	meta := domain.JobInfo{JobID: blockID, Label: job.Label, DocID: uuid, SpinTab: false}
	handedOn = true

	if es.engine != nil {
		es.submitBlockJob(*job, meta, blkCopy, finish)
		return
	}

	// Fallback for tests where no engine is wired: run the job inline, preserving
	// Apply-before-finish and finish-once. A submitted job always has non-nil Work.
	if job.Work != nil {
		r, e := job.Work()
		if e != nil {
			finish(e)
			return
		}
		if job.Apply != nil {
			job.Apply(r, blkCopy)
		}
	} else if job.Apply != nil {
		job.Apply(nil, blkCopy)
	}
	finish(nil)
}

// classifyJobError maps a job's Work error to the uniform terminal status the
// framework writes for every block kind: BlockStatusTimeout when the failure is a
// deadline/timeout (either a wrapped context.DeadlineExceeded or the CLI's
// "cli timeout after N seconds" string, which does not wrap it), else
// BlockStatusError. Processors never classify errors themselves.
func (es *EditorService) classifyJobError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(strings.ToLower(err.Error()), "timeout") {
		return block.BlockStatusTimeout
	}
	return block.BlockStatusError
}
