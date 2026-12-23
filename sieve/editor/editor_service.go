package editor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/command"
	"sieve/sieve/domain"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
)

// docFiler files a document: EditorService's document-lifecycle jobs call it,
// synchronously, inside their Work. *ai.AIService is one (SetAI).
type docFiler interface {
	EvaluateAndFileDoc(id string, fileAfter, allowDiscard bool) (ai.FilingOutcome, error)
}

// ErrNoNamer is a container whose kind nothing names on demand.
var ErrNoNamer = errors.New("nothing names this kind of container")

// ErrNoService is a container kind no service the editor holds owns.
var ErrNoService = errors.New("no service owns this kind of container")

// ErrAssetInUse is why an asset its container holds is not deleted, and what to
// do instead, in words a person is shown.
var ErrAssetInUse = errors.New("Used in this document — delete the block that holds it first")

// PageEditor is what the page may call of EditorService: the content of one
// container, open or opened for the call, by its uuid. A container it returns is
// written as its domain.ContainerReport, and every write is announced as the
// service that owns the container announces its writes. Every verb is declared in
// exactly one of OrderedVerbs and ImmediateVerbs, which say how the page's calls
// of it are served.
type PageEditor interface {
	OrderedVerbs
	ImmediateVerbs
}

// OrderedVerbs are the verbs served one at a time per container, in the order
// the page made them: a call waits until every call the page made before it on
// the same container has settled, so an edit, a save and a read of one
// container are served as the page made them. Each takes the container's uuid
// first, which is what its calls are queued on.
type OrderedVerbs interface {
	// Load is container uuid as the editor holds it, whether or not a tab holds
	// it: read through the instance open on it, or through one opened for the read
	// alone and ended once read, so that a read leaves no instance and no hold
	// behind. A uuid that names no container or node is refused.
	Load(uuid string) (Content, error)
	// Restore makes version of document uuid its content again, written through
	// DocumentService.ReplaceWithVersion, and returns the document as Load serves
	// it. The instance open on the document adopts what
	// was restored, its unsaved edits dropped, and no save of the instance runs
	// between the write and the adoption. Any container but a document is refused
	// (ErrNotDocument), and so is a version its history does not hold.
	Restore(uuid string, version int) (Content, error)
	// ApplyOp applies one block op (create, update, replace, delete, move) to the
	// open document uuid's block tree and returns the changes it made. Create is
	// uniform for every kind, prose included: the one create lifecycle (InitAttrs,
	// positioned insert, job dispatch). A create carrying no kind is a plain tree
	// insert. Delete and move are pure tree mutations.
	ApplyOp(uuid string, op block.BlockOp) (Changed, error)
	// Extract applies a recognised action in the open document uuid and returns
	// the change it made. ActionPaste and ActionExtract, the action "" names,
	// create a new block directly after sourceID, appended when sourceID is "" or
	// unknown; ActionTransform and ActionUndoSmartPaste replace sourceID in place,
	// keeping its id and position. The action is the page's: it is not derived
	// again here.
	Extract(uuid, kind string, entries []block.ContentEntry, action block.Action, sourceID string) (Changed, error)
	// PasteSlice reconstructs a copied multi-block selection in the open document
	// uuid, from where anchor names. The slice is an ordered list of per-block
	// views, each pasted as an ordinary paste is (prose claims its sieve/prose
	// terminally) and created in order with a fresh id. It returns every block it
	// made, inserted where it landed; an item that makes no block is skipped.
	PasteSlice(uuid string, anchor block.Anchor, slice [][]block.ContentEntry) (Changed, error)
	// Paste pastes into the open document uuid, where anchor names, and returns
	// what it did. When the page sent no views it pastes whatever the OS clipboard
	// holds (NativeClipboardPort), and otherwise the views, matched against the
	// registry. It never takes a drop, and never reads a file a pasted text names.
	// The result says what the paste did: a block was created, content was
	// composed for the caret, or Sieve did nothing and the page pastes natively. A
	// matched kind whose Transform declines did nothing.
	Paste(uuid string, anchor block.Anchor, views []block.ContentEntry) Pasted
	// Drop pastes an OS drop on the open document uuid where anchor names, and
	// returns what it did. views is what the page could read of the drop. Go picks
	// what is dropped: the files of the native drop bucket, which the drop filled
	// before the page heard of it (PendingDropSource), else the local files views
	// names (droppedViews), else views, pasted as Paste pastes them. A drop of
	// nothing does nothing.
	Drop(uuid string, anchor block.Anchor, views []block.ContentEntry) Pasted
	// Place places views the page chose to place rather than a clipboard, where
	// anchor names in the open document uuid: the registry is matched and the
	// processor builds the block under ActionPlace, and the block is never marked a
	// smart paste, because a deliberate placement has no guess to undo.
	Place(uuid string, anchor block.Anchor, views []block.ContentEntry) Pasted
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
	// It returns the corrected block as a replacement of itself: the edit is
	// executed here, so the block the editor now holds is the one the page places,
	// whole, rather than merging attrs into its own copy.
	//
	// A stale anchor is an answer, not an error: it is refused as
	// domain.RefusalStale in the TextReplaced, and nothing was changed.
	//
	// The processor takes a BATCH, and this is the batch of one.
	ReplaceText(uuid string, edit domain.TextEdit) (TextReplaced, error)
	// UpdateMarkdown stores the whole markdown the page holds as the open document
	// uuid's content and resets its autosave debounce. A uuid no document is open
	// under is refused.
	UpdateMarkdown(uuid, markdown string) error
	// Flush writes the shadow's ContentForSave to disk via DocumentService. Nothing
	// open is a no-op; any container but a document is refused.
	Flush(uuid string) error
	// EnterMarkdown switches the open document uuid to markdown mode and publishes
	// it (ModeChanged). It derives whole-doc markdown from the tree, seeds the
	// markdown-mode raw buffer with it, then flips mode so subsequent Flush calls
	// save the raw buffer verbatim. It returns the seed, the body the markdown
	// surface shows. A uuid no document is open under is refused.
	EnterMarkdown(uuid string) (string, error)
	// EnterWysiwyg switches the open document uuid back to WYSIWYG mode, publishes
	// it (ModeChanged) and returns the document as Load serves it. It re-parses
	// the authoritative Doc from the markdown-mode raw buffer so any block YAML the
	// user edited directly in markdown mode is picked up for save. A uuid no
	// document is open under is refused.
	EnterWysiwyg(uuid string) (Content, error)
	// ExportAs renders the open document uuid as it is held now in format
	// (block.ExportGenerators; "" is markdown), every block from its
	// MarkdownRepresentation rather than its on-disk Serialize. An ai-block is left
	// out: a question asked and its answer are conversation, not the document's
	// content. An unknown format, and a uuid no document is open under, are
	// refused.
	ExportAs(uuid string, format domain.ExportFormat) (string, error)
	// DeleteAsset removes asset key of container uuid, irreversibly, and publishes
	// the assets topic gone stale (domain.TopicAssets). An asset something in the
	// container holds (AssetHolder) is ErrAssetInUse and stays.
	DeleteAsset(uuid, key string) error
	// SetFeature switches a feature of container uuid's alone (ScopeDocument), as
	// find is switched for the dialog asking, and returns the changes an imperative
	// its parameters carried made to the container's blocks (find's replace-all).
	// A feature nothing registers, or one switched for the workspace, is refused.
	SetFeature(uuid string, feature domain.Feature, enabled bool, parameters map[string]any) (Changed, error)
	// AppendExchange asks question in the open chat uuid and answers the new
	// exchange, inserted, as the change it made. The question blocks become,
	// verbatim and in order, the question elements of a new ai-block, made by the
	// ai-block processor's InitAttrs and so born PENDING; an element with no id
	// keeps the one its attrs carry, and one carrying none is given one. The exchange is appended after the last and the chat saved. Its
	// job is dispatched now when the chat is idle; while another exchange is being
	// answered it waits PENDING, and goes, folded with whatever else was asked
	// meanwhile, as the next run (ShadowChat.TryDispatch). A question element born
	// PENDING, at any depth, has its job dispatched then too (dispatchHeld). A chat
	// that is not open, and a question with no blocks, are refused.
	AppendExchange(uuid string, question []domain.SieveBlock) (Changed, error)
}

// ImmediateVerbs are the verbs served as they arrive, waiting on no other call
// the page made, so a stop or a retry of a block's job is never held behind a
// save.
type ImmediateVerbs interface {
	// DetectExtractions composes the offer set for a source in this document. It is the
	// document-scoped half of block.Registry.DetectExtractions: content a source merely HOLDS
	// lives in the document directory, so only a caller that knows the uuid can put it
	// in front of the recognisers.
	DetectExtractions(uuid, sourceKind string, entries []block.ContentEntry) []block.SupportedActions
	// RetryBlockJob runs the job of block id in container uuid again, as
	// notebook.PageJobs says; its progress arrives as editor:block-changed events.
	RetryBlockJob(uuid, id string) error
	// StopBlockJob stops the job of block id in container uuid, queued or
	// running, by asking the engine to stop the job the block carries
	// (block.JobAttr). The job's outcome, services.ErrJobStopped, settles the
	// block STOPPED as every outcome settles it, keeping whatever the job
	// wrote before the stop, told as its change; a queued job's before the call
	// returns, a running one's once its run has ended. In a chat the exchange
	// next in line then runs. A block carrying no job the engine holds is
	// refused with ErrNoJobRunning, and a job that cannot be stopped with
	// services.ErrJobNotStoppable, changing nothing; a stop asked again while
	// the job is ending is accepted and changes nothing. It answers the
	// block's status as it stands when the call returns, which may still be
	// DISPATCHED.
	StopBlockJob(uuid, id string) (domain.BlockStatus, error)
	// DraftPaste builds the blocks a paste into a draft makes, without placing them
	// in any document: the draft is the client's, and the client places them. Each
	// item (the views of one clipboard thing) is matched by the registry and built
	// by its kind's processor, exactly as a note's paste builds it, any bytes it
	// keeps landing as assets of container. An item is taken only when its kind is
	// one a draft takes (draftKinds); any other answers nothing, so a paste that
	// makes no block answers none and the client then pastes natively.
	//
	// A block answered here is COMPLETE: it will be an element of a question, which
	// no job ever reaches, so it is never left PENDING.
	//
	// With native set the items are ignored and the OS clipboard is read instead,
	// as a paste with no views reads it: a copied file list is
	// one item per file, each read under the attachment ceiling, and anything else
	// is one item.
	DraftPaste(container string, items [][]block.ContentEntry, native bool) []block.FrontendBlock
	// Ordered names the verbs of OrderedVerbs, read from that interface itself,
	// so the page queues exactly the calls Go declares ordered.
	Ordered() []string
}

// EditorService is the Go-side editor model: it holds each open container as a
// ContainerInstance, uuid to instance (a ShadowDocument for a document, a
// ShadowChat for a chat, a ShadowNotebook for a notebook, the one block of a
// node), and coordinates all save operations. What differs by kind is the
// instance's ContainerFunctions; DocumentService, ChatService and
// NotebookService own disk. PageEditor is the part of it the page may call; the
// rest only Go calls.
//
// A container is held open, and stays open while anyone holds it: the person
// from Open to Close, and work for as long as it runs (a holding call, and a
// claimed run from its claim until its settle has landed), each by name. Every
// holder of a uuid shares the one instance; the last to let go ends it.
//
// As a domain.Lifecycle: Start does nothing. Stop refuses every hold from then
// on (ErrStopped), waits for every call that took one before to finish, ends
// every instance, whoever holds it (a document's autosave timer is stopped and
// its shadow flushed), and then waits for every job goroutine to finish. A hold
// let go after it ends nothing, a job settling after it lands nowhere, and once
// Stop returns nothing the service began writes the store.
//
// It is the one author of what the page hears of a stored container. It hears
// each write its containers' services tell Go (services.ContainerWritten,
// services.ContainerRemoved): a content or .meta write has the instance holding
// the container open adopt the container as stored (a notebook's does; a
// document's and a chat's content is their own), and then the page is told
// (ContainerUpdated, ContainerDeleted). Whether an open document is dirty is
// the document's own to publish: each time the answer of ShadowDocument.Dirty
// changes, its functions publish a DocumentSaveState.
//
// As a notebook.NodeListener: Refresh is node uuid having changed, and the
// instance open on it reloads it (ContainerFunctions.reload): a node's block is
// told as a change no page call made (BlockChanged), and one that no longer
// resolves ends its instance. Nothing open is a no-op, and it writes nothing.
//
// As notebook.PageJobs: Blocks is container uuid's current blocks, as copies,
// the open instance's when it is open and else the stored container's; a uuid
// naming no container is domain.ErrNotContainer, and a stored document whose
// body will not parse is that parse's error, never no blocks. RetryBlockJob
// makes block id, a top-level block or an element of one, PENDING, stamped now
// with its error cleared (JobHolder.Requeue), and dispatches its job; the
// container is held while the job is claimed, and its run holds it until its
// settle has landed. A container that holds no jobs, an id it does not hold, a
// block the container's own rule refuses (a chat's exchange that has an answer,
// is being answered or was folded into a later run; a notebook's page being
// transcribed) and a block whose kind refuses its job now
// (block.Registry.AdmitJob) are refused, changing nothing. RecoverJobs runs
// again, open or not, every block of container uuid left DISPATCHED with no run
// behind it; a container that holds no jobs has none.
//
// As a command.DocumentFiler: FileDocument and KeepAndFile evaluate and file a
// note (never discarding it), and UpdateMetadata evaluates its metadata alone;
// each is the person's explicit request, so none is gated on the AI tier, and
// each runs as a job in the engine's AI pool. The user_intent "keep" is not
// written here.
type EditorService interface {
	PageEditor
	domain.Lifecycle
	openContainers
	notebook.NodeListener
	notebook.PageJobs
	command.DocumentFiler

	// AnswerHolding is what an answer held in an open container takes (the
	// mcp.AnswerWriter contract): any block, a job a block lands waiting on run by
	// the engine, and what it makes kept by the container.
	AnswerHolding() domain.AnswerHolding
	// AppendToAnswer adds el to the answer of the exchange being answered, in its
	// container, which the exchange's run holds open whether or not a person has
	// it open, and publishes it as a job's change (BlockChanged); startOver makes el
	// the whole answer, replacing whatever an earlier run left there. An element
	// born PENDING, and any block it holds born PENDING, has its kind's job
	// dispatched as any block's is, its result merged into that block; otherwise
	// nothing is saved, and the exchange's job's end saves the answer. An exchange
	// whose container is not open or holds no jobs, that is gone, or whose job is
	// not running is refused.
	AppendToAnswer(ex domain.Exchange, el domain.SieveBlock, startOver bool) error

	// SetInspectionEngine registers the engine every changed block is queued for,
	// the active container's checked when it becomes active, and closed alongside
	// a container (Close). Nil leaves those hooks a no-op, which is what a test
	// that never wires inspection gets. The engine is made over the service, so
	// it is registered once both exist, before the service is shared.
	SetInspectionEngine(e *InspectionEngine)

	// Open takes a person's hold on container uuid (hold), opening it as its kind
	// when nobody holds it, and brings its blocks' jobs up to date (updateJobs).
	// It does nothing else. A uuid a person holds already is refused with ErrHeld,
	// taking no second hold.
	Open(uuid string) error
	// Close gives up the person's hold on container uuid (release), and with it
	// the client's view: its inspection queue is dropped and it is no longer the
	// focused document. The container's instance ends when no work holds it
	// either, closed as its kind closes (ContainerFunctions.close).
	Close(uuid string)
	// CloseDocument flushes the open shadow (so the latest content is on disk) then
	// submits one close-time filing job, when the settings allow filing on close.
	// Flush no-ops when the doc is not open. An already-filed note is flushed but
	// NOT re-filed — smart filing on close is only for unfiled buffers. A notebook
	// is neither flushed nor filed.
	CloseDocument(id string)
	// Remove runs remove, the deletion of container uuid by the service that owns
	// it, while no instance of uuid opens or ends and no save of the instance
	// holding it open runs (ContainerFunctions.remove). While remove runs the
	// instance is not open to any call (ErrNotOpen), so a hearer of the removal
	// may Close uuid. When remove succeeds that instance ends, whoever holds it,
	// writing nothing, and the client's view of uuid is forgotten as Close forgets
	// it; when it fails, the instance is open again as it was and its error
	// returned.
	Remove(uuid string, remove func() error) error
	// NewDocument creates an untitled note, as a new note is created, called name
	// when name is not empty, holding a copy of blocks in their order, and answers
	// its uuid. Each block is placed as a paste of it copied out of container
	// source is: its kind's processor builds the copy from the block's own view, so
	// every block and element id is minted afresh and whatever the block holds of
	// source is the new document's own — an asset copied, or drawn again by the
	// copy's own job. A block no kind builds is left out. The new document is
	// written to disk while it is held as work; no tab is opened for it, and a job
	// a copy dispatched holds it until it settles. Nothing in source is changed and
	// nothing links the two.
	NewDocument(name, source string, blocks []domain.SieveBlock) (string, error)
	// ActiveContainer is the uuid of the container the page last stated it
	// shows (Show); "" until the page states one. It is run state: the session's
	// persisted active tab is which tab the page is to show, never the active
	// container.
	ActiveContainer() string
	// Show makes uuid the container the page shows, the one whose block changes
	// and marks are told, and checks it again with the inspection engine
	// (InspectionEngine.CheckAndPush), even when it was already the active one,
	// so its marks always follow. The focus on any other container clears. ""
	// makes nothing shown. Until it is told one, no editor:block-changed or
	// editor:marks event is sent. WorkspaceService.Activate is how the page tells
	// it.
	Show(uuid string)
	// Hide declares that the page no longer shows container uuid: when uuid is the
	// active container, no container is active afterwards. Anything else changes
	// nothing.
	Hide(uuid string)
	// SetFocusedDocument records that the user is now reading uuid, and publishes
	// it (FocusChanged). Re-stating the document already focused says nothing.
	//
	// This is VOLATILE: it is where the eyes are in THIS run, not domain.Session's
	// persisted last-active tab, which survives a restart and answers a different
	// question ("what should open"). A tab activated in place of the focused one,
	// and the focused one's tab closing, clear it.
	SetFocusedDocument(uuid string)
	// Traits returns what container uuid, held open, is
	// (ContainerFunctions.traits); ok is false when nothing holds it open.
	Traits(uuid string) (traits domain.ContainerTraits, ok bool)
	// AssetHolder returns the id of what in container uuid holds asset key, and
	// whether anything does: a block of it (Blocks), holding it itself or through
	// its elements, else the container itself, answered as uuid, for an asset
	// it holds itself (OwnHeldAssets). An open container is judged by what the
	// editor holds now rather than by its last save.
	AssetHolder(uuid, key string) (string, bool, error)
	// AssetHolders are the blocks of container uuid, at any depth and in
	// document order, whose own attrs hold asset key
	// (domain.SieveBlock.OwnHeldAssets), each itself rather than the top-level
	// block holding it (block.HoldersPort). None when no block holds it or uuid
	// names nothing. An open container is read as the editor holds it now.
	AssetHolders(uuid, key string) []domain.SieveBlock
	// OwnHeldAssets are the keys of the assets container uuid holds itself rather
	// than through one of its blocks, as its kind says (ContainerFunctions): a
	// notebook's own (domain.Notebook.HeldAssets), as the open instance holds them
	// when it is open and else as stored; none for any other container.
	OwnHeldAssets(uuid string) []string
	// ReplaceTextBatch applies several anchored edits to ONE block as a single
	// write: the processor resolves every anchor against one reading before any of
	// them is written, and the result reaches the document as one merge, one echo
	// and one undo step.
	//
	// It is ALL-OR-NOTHING. One anchor that no longer resolves refuses the batch as
	// domain.RefusalStale and leaves the block exactly as it was, because the
	// alternative — writing the edits that did resolve — would hand back a block
	// half-way through an act the caller asked for whole.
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
	ReplaceTextBatch(uuid, blockID string, edits []domain.TextEdit) (TextReplaced, error)
	// TellDirty has every open document that is dirty publish a DocumentSaveState
	// saying so: what a view that has only now begun to listen missed.
	TellDirty()
	// UpdateOpenJobs brings the jobs of every container open now up to date
	// (updateJobs), for a change outside any block that a kind's result
	// depends on, such as the theme: a block whose result it has put out of date
	// is run again. A container not open now is brought up to date when it is next
	// opened.
	UpdateOpenJobs()
	// WaitForJobs blocks until every dispatched block job has settled — its result
	// or its error written to its container, and its Settled run — and every job a
	// settle dispatched has too. It is the settle seam: a caller (or a test before
	// TempDir cleanup) that needs dispatched work to be durably on disk waits here.
	// It does NOT stop the autosave debounce timer — that is Close/Stop's
	// concern.
	WaitForJobs()
}

// openContainers is what the inspection engine and find read of the editor:
// the instance open on a uuid, the container the page shows, the text bearers
// of blocks as the editor's registry reads them, and the batch text edit.
type openContainers interface {
	// instanceFor is uuid's open instance, or nil.
	instanceFor(uuid string) *ContainerInstance
	// ActiveContainer is EditorService.ActiveContainer.
	ActiveContainer() string
	// textBearers is every block of blocks that bears text, at any depth
	// (block.Registry.TextBearers).
	textBearers(blocks []domain.SieveBlock) []block.TextBearing
	// ReplaceTextBatch is EditorService.ReplaceTextBatch.
	ReplaceTextBatch(uuid, blockID string, edits []domain.TextEdit) (TextReplaced, error)
}

// ErrStopped is a hold asked of an EditorService once it has stopped.
var ErrStopped = errors.New("the editor has stopped")

var _ EditorService = (*editorService)(nil)

// editorService is the EditorService over the containers' services.
type editorService struct {
	documents  *services.DocumentService
	state      services.StateService    // the session's tabs; nil leaves them as they are
	notebooks  notebook.NotebookService // nil leaves notebooks unopenable
	containers *services.Containers     // nil leaves every container unopenable and, when not open, unread
	nodes      domain.NodeResolver      // nil leaves every other node unopenable
	registry   *block.Registry          // the processors of the library, through which every block is read
	services   block.BlockServices
	jobs       *services.JobTracker // not a processor concern; EditorService tracks job spinners directly
	engine     services.JobEngine
	ai         docFiler // synchronous AI brain; document-lifecycle jobs call it inside their Work
	// forDocument, forChat, forNotebook and forNode are the functions of each
	// kind (ContainerFunctions), made once with the service. forChat and
	// forNotebook are nil while no service owns their kind.
	forDocument *documentFunctions
	forChat     *chatFunctions
	forNotebook *notebookFunctions
	forNode     *nodeFunctions
	mu          sync.RWMutex
	instances   map[string]*ContainerInstance
	// works numbers each piece of work that holds a container open, so that no
	// two holds share a name (work).
	works atomic.Uint64
	// lifecycles takes one step at a time of a uuid's instance: its opening,
	// its end, the claim of one of its blocks' runs and a survey of its stuck
	// jobs.
	lifecycles uuidLocks
	// events is where the service publishes and hears; nil publishes and hears
	// nothing. It is set when the service is made and never written again.
	events     domain.EventBus
	inspection *InspectionEngine // observed after every op lands on a shadow; nil is a no-op (most tests never wire inspection)
	// active is the container the page stated it shows (Show).
	// focused is the document the user is reading right now. Both are volatile
	// run state, guarded by mu like the rest.
	active       string
	focused      string
	clipboard    NativeClipboardPort // reads the OS clipboard the webview cannot
	pendingDrops PendingDropSource   // the native drop bucket the webview cannot see
	// jobsWG tracks every dispatched block-job goroutine (DispatchJobIfNeeded's
	// `go RunJob`). It is the drain a retiring service (Stop) and callers that
	// must settle dispatched work (WaitForJobs) wait on — a job's completion writes
	// a flush to disk, so "the goroutine returned" is the only safe "the write
	// finished" signal.
	jobsWG sync.WaitGroup
	// outstanding tracks every block job from its dispatch until its settle is
	// written and its Settled has run: the drain WaitForJobs waits on.
	outstanding sync.WaitGroup
	// runs is the blocks whose runs this process claimed and has not seen settle.
	runs runningJobs
	// stopped is set by Stop, guarded by mu: no hold is taken after it.
	stopped bool
	// working counts the calls that may take a hold and write, from their start
	// (enter) to their end: what Stop waits for before it ends the instances.
	working sync.WaitGroup
}

// uuidLocks is one mutex per uuid, made when first asked for and dropped once
// nobody holds it or waits on it.
type uuidLocks struct {
	mu    sync.Mutex
	locks map[string]*uuidLock
}

// uuidLock is the mutex of one uuid, and how many goroutines hold it or wait on it.
type uuidLock struct {
	sync.Mutex
	users int
}

// lock locks uuid's mutex, waiting while another goroutine holds it, and
// returns what unlocks it.
func (l *uuidLocks) lock(uuid string) (unlock func()) {
	l.mu.Lock()
	if l.locks == nil {
		l.locks = map[string]*uuidLock{}
	}
	m := l.locks[uuid]
	if m == nil {
		m = &uuidLock{}
		l.locks[uuid] = m
	}
	m.users++
	l.mu.Unlock()

	m.Lock()
	return func() {
		m.Unlock()
		l.mu.Lock()
		defer l.mu.Unlock()
		if m.users--; m.users == 0 {
			delete(l.locks, uuid)
		}
	}
}

// runningJobs is the runs this process claimed (claimJob) and has not seen
// settle (RunJob), by the id of each run's job. A block persisted DISPATCHED
// whose job is not among them has no run behind it: a quit or a crash
// stranded it, or its kind described no job.
type runningJobs struct {
	mu   sync.Mutex
	runs map[string]*jobRun
}

// jobRun is one claimed run, job, of the job of block block, and the hold on
// its container it keeps, under the name holder, from its claim until its
// settle has landed.
type jobRun struct {
	job    string
	block  string
	inst   *ContainerInstance
	holder string
}

// start records that run is claimed.
func (r *runningJobs) start(run *jobRun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.runs == nil {
		r.runs = map[string]*jobRun{}
	}
	r.runs[run.job] = run
}

// end records that run has settled, or will never run.
func (r *runningJobs) end(run *jobRun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.runs, run.job)
}

// has reports whether the run of job id is claimed and not yet settled.
func (r *runningJobs) has(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.runs[id] != nil
}

// EditorWiring is what an EditorService is made with. A nil collaborator
// leaves what it does undone, as each field says.
type EditorWiring struct {
	// Documents owns buffers and notes.
	Documents *services.DocumentService
	// State keeps the session whose tabs the editor reads (Content.Tab); nil keeps
	// none.
	State services.StateService
	// Registry is every block kind's processor, through which every block is read;
	// a document is parsed and written by a block.DocumentCodec over it.
	Registry *block.Registry
	// Debounce is the autosave delay; 0 is block.DefaultAutosaveDebounce.
	Debounce time.Duration
	// Chats owns chats, which an open chat is saved and read through. Without
	// it, a chat does not open.
	Chats *services.ChatService
	// Notebooks owns notebooks, which an open notebook's pages are saved and read
	// through. Without it, a notebook does not open.
	Notebooks notebook.NotebookService
	// Containers says which container a uuid names, whatever its kind: what opens
	// it, and what reads it when it is not open. Without it, a uuid opens only as
	// the node Nodes gives, and a container that is not open answers as one that
	// is not there.
	Containers *services.Containers
	// Nodes resolves a uuid that names no document, chat or notebook: the node it
	// resolves to opens read-only, holding the node's one block.
	Nodes domain.NodeResolver
	// Services are the block ports the service reads through itself: the
	// settings (State), which gate close-time filing and the attachment ceiling,
	// the link previews (LinkPreview) a pasted link is built from, and the assets
	// (Assets) DeleteAsset removes one of.
	Services block.BlockServices
	// Jobs is the job tracker.
	Jobs *services.JobTracker
	// Engine runs every block job and document-lifecycle job.
	Engine services.JobEngine
	// AI is what the document-lifecycle jobs (filing, metadata) call,
	// synchronously, inside the engine's jobs.
	AI *ai.AIService
	// Tier tells which AI is configured, read when a container opens; with none,
	// no AI is.
	Tier func() domain.Tier
	// Clipboard reads the OS clipboard. Nil leaves a paste with no views doing
	// nothing, which is what a build with no desktop (tests, cgo off) gets.
	Clipboard NativeClipboardPort
	// PendingDrops is the native drop bucket. Nil means no drop takes files from
	// it, which is what tests and non-desktop builds get.
	PendingDrops PendingDropSource
	// Events is where the service publishes what it tells (ContainerUpdated,
	// ContainerDeleted, BlockChanged, DocumentSaveState, ChatAnswered, FocusChanged) and
	// hears its containers' services tell their writes
	// (services.ContainerWritten, services.ContainerRemoved). Nil publishes and
	// hears nothing.
	Events domain.EventBus
}

// NewEditorService creates an EditorService made with w, subscribed to w.Events.
func NewEditorService(w EditorWiring) EditorService {
	d := w.Debounce
	if d <= 0 {
		d = block.DefaultAutosaveDebounce
	}
	logger.Info("editor: initialized", "autosave_debounce", d)
	codec := block.NewDocumentCodec(w.Registry)
	es := &editorService{
		documents:    w.Documents,
		state:        w.State,
		notebooks:    w.Notebooks,
		containers:   w.Containers,
		nodes:        w.Nodes,
		registry:     w.Registry,
		services:     w.Services,
		jobs:         w.Jobs,
		engine:       w.Engine,
		instances:    make(map[string]*ContainerInstance),
		events:       w.Events,
		clipboard:    w.Clipboard,
		pendingDrops: w.PendingDrops,
		forDocument: &documentFunctions{documents: w.Documents, codec: codec, debounce: d,
			tier: aiTier(w.Tier), events: w.Events},
		forNode: &nodeFunctions{nodes: w.Nodes, registry: w.Registry},
	}
	if w.Chats != nil {
		es.forChat = &chatFunctions{chats: w.Chats, registry: w.Registry, events: w.Events}
	}
	if w.Notebooks != nil {
		es.forNotebook = &notebookFunctions{notebooks: w.Notebooks, registry: w.Registry, tier: aiTier(w.Tier)}
	}
	if w.AI != nil {
		es.ai = w.AI
	}
	if w.Events != nil {
		w.Events.Subscribe(domain.Hears[services.ContainerWritten](es.containerWritten))
		w.Events.Subscribe(domain.Hears[services.ContainerRemoved](es.containerRemoved))
	}
	return es
}

// publish publishes e, when the service has anywhere to.
func (es *editorService) publish(e domain.Event) {
	if es.events != nil {
		es.events.Publish(e)
	}
}

// stored is container uuid as the store holds it now; domain.ErrNotContainer
// when uuid names none, or nothing reads containers.
func (es *editorService) stored(uuid string) (domain.Container, error) {
	es.mu.RLock()
	containers := es.containers
	es.mu.RUnlock()
	if containers == nil {
		return nil, fmt.Errorf("%w: %s", domain.ErrNotContainer, uuid)
	}
	return containers.Load(uuid)
}

// containerWritten has the instance holding the written container open, when
// one does, adopt it as stored after a write of its content or its .meta
// (ContainerFunctions.adopt), and then tells the page what the container now
// is.
func (es *editorService) containerWritten(w services.ContainerWritten) {
	if w.Change == domain.ChangeContent || w.Change == domain.ChangeMeta {
		if inst := es.instanceFor(w.Container.UUID()); inst != nil {
			es.takeUp(inst, inst.functions.adopt(inst))
		}
	}
	es.publish(ContainerUpdated{ContainerReport: domain.NewContainerReport(w.Container), Change: w.Change, Created: w.Created})
}

// takeUp acts on what bringing inst up to date with its source changed: each
// block it names is queued for inspection, a changed block is told as a job's
// change is (tellJob), and a container gone ends its instance, whoever holds
// it, and the client's view of it.
func (es *editorService) takeUp(inst *ContainerInstance, r reloaded) {
	es.inspect(inst.uuid, r.inspect...)
	if r.changed != nil {
		es.tellJob(inst.uuid, *r.changed)
	}
	if r.gone {
		es.end(inst.uuid, "close")
		es.forget(inst.uuid)
	}
}

// containerRemoved tells the page a stored container is gone.
func (es *editorService) containerRemoved(r services.ContainerRemoved) {
	es.publish(ContainerDeleted{UUID: r.UUID, Kind: r.Kind})
}

func (es *editorService) TellDirty() {
	es.mu.RLock()
	var dirty []*block.ShadowDocument
	for _, inst := range es.instances {
		if shadow, err := inst.document(); err == nil && shadow.Dirty() {
			dirty = append(dirty, shadow)
		}
	}
	es.mu.RUnlock()
	for _, shadow := range dirty {
		es.forDocument.tellDirty(shadow)
	}
}

func (es *editorService) SetInspectionEngine(e *InspectionEngine) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.inspection = e
}

func (es *editorService) SetFocusedDocument(uuid string) {
	es.mu.Lock()
	if es.focused == uuid {
		es.mu.Unlock()
		return
	}
	es.focused = uuid
	es.mu.Unlock()
	es.publish(FocusChanged{UUID: uuid})
}

// clearFocus forgets uuid if it is the focused document, and publishes that
// nothing is focused now.
func (es *editorService) clearFocus(uuid string) {
	es.mu.Lock()
	if es.focused != uuid {
		es.mu.Unlock()
		return
	}
	es.focused = ""
	es.mu.Unlock()
	es.publish(FocusChanged{})
}

// FocusedDocument returns the document the user is reading, or empty when the
// last focused one has closed.
func (es *editorService) FocusedDocument() string {
	es.mu.RLock()
	defer es.mu.RUnlock()
	return es.focused
}

func (es *editorService) ActiveContainer() string {
	es.mu.RLock()
	defer es.mu.RUnlock()
	return es.active
}

func (es *editorService) Show(uuid string) {
	es.mu.Lock()
	es.active = uuid
	inspection := es.inspection
	es.mu.Unlock()
	if focused := es.FocusedDocument(); focused != "" && focused != uuid {
		es.clearFocus(focused)
	}
	if inspection != nil && uuid != "" {
		inspection.CheckAndPush(uuid)
	}
}

func (es *editorService) Hide(uuid string) {
	es.mu.Lock()
	defer es.mu.Unlock()
	if es.active == uuid {
		es.active = ""
	}
}

// inspect queues the blocks ids of container uuid for the inspection engine to
// check again; a removed block is queued too, so the drain forgets it.
func (es *editorService) inspect(uuid string, ids ...string) {
	es.mu.RLock()
	inspection := es.inspection
	es.mu.RUnlock()
	if inspection == nil {
		return
	}
	for _, id := range ids {
		inspection.enqueue(uuid, id)
	}
}

// tellJob tells of holder, a top-level block of container uuid that a job, or
// a change from outside the page, changed: it is queued for inspection, and
// published as BlockChanged when uuid is the active container.
func (es *editorService) tellJob(uuid string, holder domain.SieveBlock) {
	es.inspect(uuid, holder.ID)
	if uuid != es.ActiveContainer() {
		return
	}
	es.publish(BlockChanged{UUID: uuid, Block: block.FrontendBlock{ID: holder.ID, Kind: holder.Kind, Attrs: holder.Attrs, Aliases: holder.Aliases}})
}

// change is blk as a Change of kind, carrying its serialized form; the caller
// sets where it stands and what it replaces. blk is queued for inspection.
func (es *editorService) change(uuid string, kind ChangeKind, blk domain.SieveBlock) Change {
	es.inspect(uuid, blk.ID)
	c := Change{Kind: kind, Block: &block.FrontendBlock{ID: blk.ID, Kind: blk.Kind, Attrs: blk.Attrs, Aliases: blk.Aliases}}
	if processor := es.registry.Get(blk.Kind); processor != nil {
		c.Markdown, _ = processor.Serialize(blk)
	}
	return c
}

// ErrHeld is a container a person already holds open: a second Open of it is
// refused.
var ErrHeld = errors.New("already held open")

func (es *editorService) Open(uuid string) error {
	done, err := es.enter()
	if err != nil {
		return err
	}
	defer done()
	inst, took, err := es.hold(uuid, personHolder)
	if err != nil {
		return err
	}
	if !took {
		return fmt.Errorf("open %s: %w", uuid, ErrHeld)
	}
	es.updateJobs(inst)
	return nil
}

// enter counts a call that may take a hold and write as working until the done
// it returns is called; once the service has stopped it is ErrStopped, and the
// call takes no hold.
func (es *editorService) enter() (done func(), err error) {
	es.mu.Lock()
	defer es.mu.Unlock()
	if es.stopped {
		return nil, ErrStopped
	}
	es.working.Add(1)
	return es.working.Done, nil
}

// work is the holder name of one piece of work of what kind: what, numbered so
// that no two holds share a name.
func (es *editorService) work(what string) string {
	return fmt.Sprintf("%s %d", what, es.works.Add(1))
}

// hold takes the hold of holder name on container uuid and reports whether it
// is a new one: false only for a name that holds it already. When nobody holds
// the container it is opened as its kind (open). Opening and ending a uuid take
// turns (lifecycles): a hold that arrives while the container opens waits and
// shares its instance, and one that arrives while it ends waits until its save
// has landed and opens what was saved.
func (es *editorService) hold(uuid, name string) (*ContainerInstance, bool, error) {
	if inst, took := es.join(uuid, name); inst != nil {
		return inst, took, nil
	}
	defer es.lifecycles.lock(uuid)()
	if inst, took := es.join(uuid, name); inst != nil {
		return inst, took, nil
	}
	inst, err := es.open(uuid)
	if err != nil {
		return nil, false, err
	}
	es.mu.Lock()
	inst.take(name)
	es.instances[uuid] = inst
	es.mu.Unlock()
	return inst, true, nil
}

// join takes the hold of name on the open instance of uuid, as hold does, and
// is nil when none is open.
func (es *editorService) join(uuid, name string) (*ContainerInstance, bool) {
	es.mu.Lock()
	defer es.mu.Unlock()
	inst := es.instances[uuid]
	if inst == nil {
		return nil, false
	}
	return inst, inst.take(name)
}

// release gives up the hold of name on inst that hold took. The last holder to
// let go ends the instance: it is removed and closed as its kind closes
// (ContainerFunctions.close); a release that leaves holders logs who they are.
// A hold let go on an instance that has ended since, by Stop or end, ends
// nothing, nor an instance opened under its uuid since; nor does a name let go
// twice.
func (es *editorService) release(inst *ContainerInstance, name string) {
	defer es.lifecycles.lock(inst.uuid)()
	es.mu.Lock()
	ends := inst.let(name) && es.instances[inst.uuid] == inst
	if ends {
		delete(es.instances, inst.uuid)
	}
	var holders []string
	if !ends && es.instances[inst.uuid] == inst {
		holders = inst.heldBy()
	}
	es.mu.Unlock()
	if ends {
		logger.Info("editor: close", "uuid", inst.uuid)
		inst.functions.close(inst, "close")
		return
	}
	if len(holders) > 0 {
		logger.Debug("editor: still held open", "uuid", inst.uuid, "released", name, "holders", holders)
	}
}

// end ends the instance of uuid whoever holds it: it is removed and closed,
// reason naming the save in the log. A hold on it let go later ends nothing.
func (es *editorService) end(uuid, reason string) {
	defer es.lifecycles.lock(uuid)()
	es.mu.Lock()
	inst := es.instances[uuid]
	delete(es.instances, uuid)
	es.mu.Unlock()
	if inst != nil {
		logger.Info("editor: close", "uuid", uuid, "source", reason)
		inst.functions.close(inst, reason)
	}
}

// open is the instance uuid opens as: the container services.Containers says
// uuid names, opened by its kind's functions, and failing that the node the
// resolver resolves it to; a uuid the resolver claims opens as its node without
// a store being asked. The caller holds uuid's lifecycles lock.
func (es *editorService) open(uuid string) (*ContainerInstance, error) {
	if es.claimed(uuid) {
		return es.openNode(uuid, fmt.Errorf("%w: %s", domain.ErrNodeNotFound, uuid))
	}
	container, err := es.stored(uuid)
	if errors.Is(err, domain.ErrNotContainer) {
		return es.openNode(uuid, err)
	}
	if err != nil {
		return nil, err
	}
	switch c := container.(type) {
	case domain.Document:
		return es.forDocument.open(uuid, c), nil
	case *domain.Chat:
		if es.forChat == nil {
			return nil, fmt.Errorf("editor: %s is a chat and no chat service is registered", uuid)
		}
		return es.forChat.open(uuid, c), nil
	case *domain.Notebook:
		if es.forNotebook == nil {
			return nil, fmt.Errorf("editor: %s is a notebook and no notebook service is registered", uuid)
		}
		return es.forNotebook.open(uuid, c), nil
	}
	return es.openNode(uuid, fmt.Errorf("%w: %s is a %s", domain.ErrNotContainer, uuid, container.Kind()))
}

// openNode is the instance uuid opens as when it names the node the resolver
// resolves it to. notDocument is what a uuid that resolves to nothing answers.
func (es *editorService) openNode(uuid string, notDocument error) (*ContainerInstance, error) {
	inst, err := es.forNode.open(uuid)
	if errors.Is(err, domain.ErrNodeNotFound) {
		return nil, notDocument
	}
	return inst, err
}

// claimed reports whether the resolver claims uuid (domain.NodeClaimer): a node no
// store holds, which opens as a node without a store being asked for it.
func (es *editorService) claimed(uuid string) bool {
	claimer, ok := es.nodes.(domain.NodeClaimer)
	return ok && claimer.Claims(domain.NewContainerAddress(uuid))
}

// instanceFor returns uuid's open instance, or nil.
func (es *editorService) instanceFor(uuid string) *ContainerInstance {
	es.mu.RLock()
	defer es.mu.RUnlock()
	return es.instances[uuid]
}

// documentOf returns uuid's open document. Nothing open is ErrNotOpen; any
// other container is ErrNotDocument.
func (es *editorService) documentOf(uuid string) (*block.ShadowDocument, error) {
	inst := es.instanceFor(uuid)
	if inst == nil {
		return nil, fmt.Errorf("%w for uuid %q", ErrNotOpen, uuid)
	}
	return inst.document()
}

// jobsOf returns uuid's open instance and what its blocks' jobs run against.
// Nothing open is ErrNotOpen; an instance whose blocks have no jobs answers its
// own error.
func (es *editorService) jobsOf(uuid string) (*ContainerInstance, block.JobHolder, error) {
	inst := es.instanceFor(uuid)
	if inst == nil {
		return nil, nil, fmt.Errorf("%w for uuid %q", ErrNotOpen, uuid)
	}
	jobs, err := inst.jobs()
	if err != nil {
		return nil, nil, err
	}
	return inst, jobs, nil
}

// shadowFor returns uuid's open document's shadow, or nil — also for any other
// container. It is the read a same-package collaborator (the spell checker)
// takes instead of touching es.instances, so the map and its lock stay this
// type's alone.
func (es *editorService) shadowFor(uuid string) *block.ShadowDocument {
	shadow, _ := es.documentOf(uuid)
	return shadow
}

func (es *editorService) Traits(uuid string) (traits domain.ContainerTraits, ok bool) {
	if inst := es.instanceFor(uuid); inst != nil {
		return inst.functions.traits(inst), true
	}
	return domain.ContainerTraits{}, false
}

func (es *editorService) Blocks(uuid string) ([]domain.SieveBlock, error) {
	if inst := es.instanceFor(uuid); inst != nil {
		return inst.shadow.SnapshotBlocks(), nil
	}
	c, err := es.stored(uuid)
	if err != nil {
		return nil, err
	}
	if doc, ok := c.(domain.Document); ok {
		return doc.Parse()
	}
	return c.Blocks(), nil
}

func (es *editorService) OwnHeldAssets(uuid string) []string {
	if inst := es.instanceFor(uuid); inst != nil {
		return inst.functions.heldAssets(inst)
	}
	c, err := es.stored(uuid)
	if err != nil {
		return nil
	}
	if functions := es.functionsOf(c.Kind()); functions != nil {
		return functions.storedHeldAssets(c)
	}
	return nil
}

// functionsOf is the functions of container kind (ContainerFunctions); nil for
// a kind no service the editor holds owns.
func (es *editorService) functionsOf(kind domain.ContainerKind) ContainerFunctions {
	switch {
	case kind.IsDocument():
		return es.forDocument
	case kind == domain.ChatKind && es.forChat != nil:
		return es.forChat
	case kind == domain.NotebookKind && es.forNotebook != nil:
		return es.forNotebook
	}
	return nil
}

// textBearers is every block of blocks that bears text, read through the
// editor's registry.
func (es *editorService) textBearers(blocks []domain.SieveBlock) []block.TextBearing {
	return es.registry.TextBearers(blocks)
}

func (es *editorService) AssetHolder(uuid, key string) (string, bool, error) {
	blocks, err := es.Blocks(uuid)
	if err != nil {
		return "", false, err
	}
	self := domain.NewContainerAddress(uuid)
	registry := es.registry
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

func (es *editorService) DeleteAsset(uuid, key string) error {
	_, held, err := es.AssetHolder(uuid, key)
	if err != nil {
		return err
	}
	if held {
		return ErrAssetInUse
	}
	if err := es.services.Assets.Delete(uuid, key); err != nil {
		return err
	}
	es.publish(domain.Invalidation{Topic: domain.TopicAssets})
	return nil
}

func (es *editorService) AssetHolders(uuid, key string) []domain.SieveBlock {
	blocks, err := es.Blocks(uuid)
	if err != nil {
		return nil
	}
	self := domain.NewContainerAddress(uuid)
	var holders []domain.SieveBlock
	for b := range es.registry.Walk(blocks) {
		if slices.Contains(b.OwnHeldAssets(self), key) {
			holders = append(holders, *b)
		}
	}
	return holders
}

// updateJobs brings the jobs of inst's blocks up to date (JobHolder.UpdateJobs:
// stuck blocks made PENDING again, blocks out of date armed, each as the
// container allows) and dispatches every block it finds due, in order
// (DispatchJobIfNeeded), which tells the client of each as the top-level block
// that is it or holds it. A block is stuck once DISPATCHED longer ago than its
// kind's rule (ContainerFunctions.stuckAfter) with no run this process is
// running. The survey takes its turn with the claims of the container's runs
// (lifecycles), so a block a claim has marked DISPATCHED is never seen before
// its run is recorded. An instance whose blocks have no jobs has none to bring
// up to date.
func (es *editorService) updateJobs(inst *ContainerInstance) {
	jobs, err := inst.jobs()
	if err != nil {
		return
	}
	unlock := es.lifecycles.lock(inst.uuid)
	due := jobs.UpdateJobs(inst.functions.stuckAfter(), es.runs.has)
	unlock()
	for _, id := range due {
		logger.Info("editor: dispatching a job found due", "uuid", inst.uuid, "block", id)
		es.DispatchJobIfNeeded(inst.uuid, id)
	}
}

func (es *editorService) RecoverJobs(uuid string) {
	if err := es.holding(uuid, "recover", func(inst *ContainerInstance, _ block.JobHolder) {
		es.updateJobs(inst)
	}); err != nil {
		logger.Warn("editor: recovering a container's jobs", "uuid", uuid, "err", err)
	}
}

func (es *editorService) UpdateOpenJobs() {
	done, err := es.enter()
	if err != nil {
		return
	}
	defer done()
	es.mu.RLock()
	uuids := slices.Collect(maps.Keys(es.instances))
	es.mu.RUnlock()
	for _, uuid := range uuids {
		name := es.work("update-jobs")
		inst, _ := es.join(uuid, name)
		if inst == nil {
			continue
		}
		es.updateJobs(inst)
		es.release(inst, name)
	}
}

// holding runs fn with the instance of container uuid and what its jobs run
// against, holding it open as the work what while fn runs (hold): the open
// instance, or one opened for it. A container that will not open, or whose
// blocks have no jobs, is the error, and fn does not run.
func (es *editorService) holding(uuid, what string, fn func(inst *ContainerInstance, jobs block.JobHolder)) error {
	done, err := es.enter()
	if err != nil {
		return err
	}
	defer done()
	name := es.work(what)
	inst, _, err := es.hold(uuid, name)
	if err != nil {
		return err
	}
	defer es.release(inst, name)
	jobs, err := inst.jobs()
	if err != nil {
		return err
	}
	fn(inst, jobs)
	return nil
}

func (es *editorService) Close(uuid string) {
	if inst := es.instanceFor(uuid); inst != nil {
		es.release(inst, personHolder)
	}
	es.forget(uuid)
}

// forget drops what the client's view of uuid left behind: its inspection
// queue, the note its ink view held open, and the focus when uuid is the
// focused document.
func (es *editorService) forget(uuid string) {
	es.mu.RLock()
	inspection, notebooks := es.inspection, es.notebooks
	es.mu.RUnlock()
	// Dropping the inspection queue is unconditional: a recheck from another
	// goroutine may have queued uuid as its instance ended.
	if inspection != nil {
		inspection.closeDocument(uuid)
	}
	if notebooks != nil {
		notebooks.ReleaseInk(uuid)
	}
	es.clearFocus(uuid)
}

func (es *editorService) Remove(uuid string, remove func() error) error {
	unlock := es.lifecycles.lock(uuid)
	es.mu.Lock()
	inst := es.instances[uuid]
	delete(es.instances, uuid)
	es.mu.Unlock()
	var err error
	if inst == nil {
		err = remove()
	} else if err = inst.functions.remove(inst, remove); err != nil {
		es.mu.Lock()
		es.instances[uuid] = inst
		es.mu.Unlock()
	} else {
		logger.Info("editor: close", "uuid", uuid, "source", "delete")
	}
	unlock()
	if err != nil {
		return err
	}
	es.forget(uuid)
	return nil
}

func (es *editorService) UpdateMarkdown(uuid, markdown string) error {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return fmt.Errorf("doc-update: %w", err)
	}
	shadow.SetMarkdown(markdown)
	return nil
}

func (es *editorService) ApplyOp(uuid string, op block.BlockOp) (Changed, error) {
	changes, err := es.applyOp(uuid, op)
	return Changed{Changes: changes}, err
}

// applyOp is ApplyOp's changes.
func (es *editorService) applyOp(uuid string, op block.BlockOp) (Changes, error) {
	switch op.Type {
	case block.OpCreateBlock:
		op.Index = es.ResolveAnchor(uuid, op.Anchor)
		if op.Kind != "" {
			id := op.BlockID
			if id == "" {
				id = ident.New()
			}
			c, err := es.createBlock(uuid, op.Kind, id, op.Attrs, op.Aliases, op.Index)
			if err != nil {
				return nil, err
			}
			return Changes{c}, nil
		}
		if err := es.validateClientID(uuid, op.BlockID); err != nil {
			return nil, err
		}
	case block.OpUpdateBlock:
		return es.applyBlockUpdate(uuid, op)
	case block.OpReplaceBlock:
		return es.replaceBlock(uuid, op)
	}

	shadow, err := es.documentOf(uuid)
	if err != nil {
		return nil, fmt.Errorf("block-op: %w", err)
	}
	if err := shadow.ApplyOp(op); err != nil {
		return nil, err
	}
	switch op.Type {
	case block.OpDeleteBlock:
		es.inspect(uuid, op.BlockID)
		return Changes{{Kind: ChangeRemoved, ID: op.BlockID}}, nil
	case block.OpSetOrder, block.OpMove, block.OpReorder:
		return Changes{{Kind: ChangeOrder, Order: shadow.BlockIDs()}}, nil
	case block.OpCreateBlock:
		if blk, ok := shadow.SnapshotBlock(op.BlockID); ok {
			c := es.change(uuid, ChangeInserted, blk)
			c.Index = shadow.IndexOfBlock(op.BlockID)
			return Changes{c}, nil
		}
	}
	return nil, nil
}

func (es *editorService) ReplaceText(uuid string, edit domain.TextEdit) (TextReplaced, error) {
	return es.ReplaceTextBatch(uuid, edit.BlockID, []domain.TextEdit{edit})
}

func (es *editorService) ReplaceTextBatch(uuid, blockID string, edits []domain.TextEdit) (TextReplaced, error) {
	if len(edits) == 0 {
		return TextReplaced{}, fmt.Errorf("text-replace: no edits for block %q", blockID)
	}
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return TextReplaced{}, fmt.Errorf("text-replace: %w", err)
	}
	var target *block.TextPlace
	for _, place := range shadow.TextPlaces() {
		if place.ID == blockID {
			target = &place
			break
		}
	}
	if target == nil {
		return TextReplaced{}, fmt.Errorf("text-replace: no block %q bearing text in document %q", blockID, uuid)
	}
	if !target.Writable {
		return TextReplaced{}, fmt.Errorf("text-replace: the text of block %q cannot be written", blockID)
	}
	// A child is written through the top-level block holding it, whose kind's
	// UpdateText hands each edit down to the child it names.
	blk, found := shadow.SnapshotBlock(target.Root)
	if !found {
		return TextReplaced{}, fmt.Errorf("text-replace: no block %q in document %q", target.Root, uuid)
	}
	updater, _ := es.registry.TextUpdaterFor(blk.Kind)
	if err := es.updateText(updater, &blk, edits); err != nil {
		if errors.Is(err, block.ErrTextStale) {
			return TextReplaced{Refused: domain.RefusalStale}, nil
		}
		return TextReplaced{}, err
	}
	// blk is a deep snapshot, so the processor wrote into a copy: the merge below
	// is what puts the edit in the document. Passing the whole payload is safe —
	// a merge is additive, and every key not rewritten merges back as itself.
	merged, present, err := es.mergeAndReact(uuid, block.BlockOp{
		Type:    block.OpUpdateBlock,
		BlockID: blk.ID,
		Kind:    blk.Kind,
		Attrs:   blk.Attrs,
	})
	if err != nil {
		return TextReplaced{}, err
	}
	if !present {
		return TextReplaced{}, fmt.Errorf("text-replace: block %q went while it was written", blk.ID)
	}
	defer es.DispatchJobIfNeeded(uuid, merged.ID)
	if now, ok := shadow.SnapshotBlock(merged.ID); ok {
		merged = now
	}
	c := es.change(uuid, ChangeReplaced, merged)
	c.Replaces = merged.ID
	return TextReplaced{Changed: Changed{Changes: Changes{c}}}, nil
}

// updateText calls the processor, recovering any panic so a bad processor costs
// the caller an error rather than the process. Same containment as the spell
// checker's read of NormalisedText: this runs on the WS read loop, where an
// unrecovered panic takes down more than the request that caused it.
func (es *editorService) updateText(updater block.TextUpdater, blk *domain.SieveBlock, edits []domain.TextEdit) (err error) {
	defer func() {
		if r := recover(); r != nil {
			logger.Error("editor: UpdateText panicked", "kind", blk.Kind, "block", blk.ID, "err", r)
			err = fmt.Errorf("text-replace: processor %q panicked", blk.Kind)
		}
	}()
	return updater.UpdateText(blk, edits)
}

func (es *editorService) ExportAs(uuid string, format domain.ExportFormat) (string, error) {
	if format == "" {
		format = domain.ExportFormatMarkdown
	}
	generator, ok := block.ExportGenerators{}.Lookup(format)
	if !ok {
		return "", fmt.Errorf("export: unsupported format %q", format)
	}
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return "", fmt.Errorf("export: %w", err)
	}
	return shadow.Export(func(b domain.SieveBlock) bool { return b.Kind != block.KindAIBlock }, generator), nil
}

func (es *editorService) EnterMarkdown(uuid string) (string, error) {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return "", fmt.Errorf("enter-markdown: %w", err)
	}
	merged := shadow.ContentForSave() // derives from the tree before the mode switch
	shadow.EnterMarkdownMode(merged)
	logger.Info("editor: enter-markdown", "uuid", uuid, "bytes", len(merged))
	es.publish(ModeChanged{UUID: uuid, Mode: domain.ModeMarkdown})
	return merged, nil
}

func (es *editorService) EnterWysiwyg(uuid string) (Content, error) {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return Content{}, fmt.Errorf("enter-wysiwyg: %w", err)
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
	es.publish(ModeChanged{UUID: uuid, Mode: domain.ModeWysiwyg})
	return es.Load(uuid)
}

func (es *editorService) Flush(uuid string) error {
	inst := es.instanceFor(uuid)
	if inst == nil {
		logger.Warn("editor: flush called but no shadow", "uuid", uuid)
		return nil
	}
	if _, err := inst.document(); err != nil {
		return fmt.Errorf("flush: %w", err)
	}
	return inst.functions.save(inst, "explicit")
}

func (es *editorService) Refresh(uuid string) error {
	inst := es.instanceFor(uuid)
	if inst == nil {
		return nil
	}
	r, err := inst.functions.reload(inst)
	if err != nil {
		return err
	}
	es.takeUp(inst, r)
	return nil
}

func (es *editorService) Start() error { return nil }

func (es *editorService) Stop() {
	es.mu.Lock()
	es.stopped = true
	es.mu.Unlock()
	es.working.Wait()
	es.mu.RLock()
	uuids := slices.Collect(maps.Keys(es.instances))
	es.mu.RUnlock()
	logger.Info("editor: stop", "count", len(uuids))
	for _, uuid := range uuids {
		es.end(uuid, "stop")
		es.forget(uuid)
	}
	// An instance ended above has its shadow closed, so a job finishing now cannot
	// re-arm a timer, and a hold it asks for is refused; its goroutine is waited
	// for here.
	es.jobsWG.Wait()
}

// AIAbilities are what an AI can do with the notebook or document open under
// uuid, fixed when it opened: its ability words (domain.Notebook.AIAbilities,
// domain.Document.AIAbilities) while an AI was configured then; nil otherwise,
// and for anything else open there.
func (es *editorService) AIAbilities(uuid string) map[domain.AbilityWord]bool {
	if inst := es.instanceFor(uuid); inst != nil {
		return inst.abilities
	}
	return nil
}

// ── Document-lifecycle jobs ─────────────────────────────────────────────────
//
// These submit document (not block) filing work to the engine's AI pool, whose
// worker count bounds how many filings run at once. Every JobDescriptor sets a
// non-empty Meta.Label, which the status bar keys off. Document jobs go through
// es.engine.Submit directly, not submitBlockJob, which is block-shaped.

// closeFilingAllowed reports whether close-time filing may run: only at the
// Smart tier, since a close must not file or discard without an AI. With no
// StateService it is allowed.
func (es *editorService) closeFilingAllowed() bool {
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
func (es *editorService) submitDocFiling(id, jobPrefix, label string, fileAfter, allowDiscard, spinTab bool) {
	if es.neverFiled(id) {
		logger.Info("editor: filing refused for a container that is not a document", "uuid", id, "job", jobPrefix+id)
		return
	}
	es.engine.Submit(services.JobDescriptor{
		Category: block.CategoryAI,
		Meta:     domain.JobInfo{Label: label, DocID: id, SpinTab: spinTab},
		Job: services.NewJob(jobPrefix+id, func() (any, error) {
			return es.ai.EvaluateAndFileDoc(id, fileAfter, allowDiscard)
		}),
		OnError: func(err error) {
			logger.Warn("editor: document filing failed", "job", jobPrefix+id, "uuid", id, "err", err)
		},
	})
}

// neverFiled reports whether id names a container that is never filed: one open as
// anything but a document, or a stored container that is not a document.
func (es *editorService) neverFiled(id string) bool {
	if inst := es.instanceFor(id); inst != nil {
		_, err := inst.document()
		return errors.Is(err, ErrNotDocument)
	}
	c, err := es.stored(id)
	if err != nil {
		return false
	}
	return !c.Kind().IsDocument()
}

// alreadyFiled reports whether id names a document that has already been promoted
// to the Library (a Note). Close-time smart filing skips these: re-running the AI
// evaluation on an already-filed note wastes a CLI call and never changes its
// filed state. A load error (unknown/deleted uuid, or a test with a synthetic id)
// returns false so a legitimate unfiled buffer is never silently skipped. Only the
// CLOSE paths consult this — explicit user file actions (FileDocument/KeepAndFile/
// UpdateMetadata) deliberately re-evaluate filed notes.
func (es *editorService) alreadyFiled(id string) bool {
	if es.documents == nil {
		return false
	}
	doc, err := es.documents.LoadByUUID(id)
	if err != nil {
		return false
	}
	return doc.Kind() == domain.KindNote
}

func (es *editorService) CloseDocument(id string) {
	if !es.closeFilingAllowed() {
		return
	}
	_ = es.Flush(id)
	if es.alreadyFiled(id) {
		return
	}
	es.submitDocFiling(id, "file:", "Filing…", true, true, false)
}

func (es *editorService) FileDocument(id string) {
	es.submitDocFiling(id, "file:", "Filing note…", true, false, true)
}

func (es *editorService) UpdateMetadata(id string) {
	es.submitDocFiling(id, "meta:", "Updating metadata…", false, false, true)
}

func (es *editorService) KeepAndFile(uuid string) {
	es.submitDocFiling(uuid, "file:", "Filing note…", true, false, true)
}

// submitBlockJob turns a block ProcessorJob into a JobDescriptor and submits it
// to the communal engine, guaranteeing Apply-before-finish and finish-once. The
// wrap lives here because Apply and onDone (the attr-diff/shadow merge) operate
// on EditorService-owned data. onDone is the caller's finish closure, given
// the job's error.
//
// INVARIANT: every submitted job has a non-empty Label — a nil DescribeJob is
// never submitted, and a non-nil ProcessorJob is real async work that MUST label
// itself for the status bar. An empty Label is a processor programming error.
func (es *editorService) submitBlockJob(job block.ProcessorJob, meta domain.JobInfo, blk *domain.SieveBlock, onDone func(err error)) {
	if meta.Label == "" {
		panic(fmt.Sprintf("submitBlockJob: block %q (kind via meta) has an empty Label — a submitted ProcessorJob must declare a non-empty Label", meta.JobID))
	}
	es.outstanding.Add(1)
	es.engine.Submit(services.JobDescriptor{
		Category: job.Category,
		Meta:     meta,
		Job:      job.Job,
		OnFinished: func(result any) {
			defer es.outstanding.Done()
			if job.Apply != nil {
				job.Apply(result, blk)
			}
			onDone(nil)
		},
		OnError: func(err error) {
			defer es.outstanding.Done()
			onDone(err)
		},
	})
}

// ErrNoJobRunning is a stop asked of a block carrying no job that is queued or
// running.
var ErrNoJobRunning = errors.New("no job of this block is running")

func (es *editorService) StopBlockJob(uuid, id string) (domain.BlockStatus, error) {
	_, jobs, err := es.jobsOf(uuid)
	if err != nil {
		return "", fmt.Errorf("stop-block-job %s: %w", id, err)
	}
	blk, ok := jobs.SnapshotBlock(id)
	job := blk.StringAttr(block.JobAttr)
	if !ok || job == "" || es.engine == nil {
		return blk.Status(), fmt.Errorf("stop-block-job %s: %w", id, ErrNoJobRunning)
	}
	if err := es.engine.StopJob(job); err != nil {
		if errors.Is(err, services.ErrNoSuchJob) {
			err = ErrNoJobRunning
		}
		return blk.Status(), fmt.Errorf("stop-block-job %s: %w", id, err)
	}
	blk, _ = jobs.SnapshotBlock(id)
	return blk.Status(), nil
}

// validateClientID is the server's whole job on the identity of a block it did
// not name. A UUIDv7 is unique without coordination, so a block born in a lens
// can carry the durable id it will keep: Go validates it rather than minting
// one. There are exactly two ways a given name is not acceptable, and both are
// refusals rather than corrections: a silently-substituted id would leave the
// client addressing a block that no longer answers to it.
//
//	MALFORMED  — anything that is not the canonical UUID form. ident.Valid is the
//	             one predicate, shared with the client, so both ends agree about
//	             what an id even is.
//	TAKEN      — this document already holds it. Adopting it would merge two
//	             blocks the client believes are distinct.
//
// An empty id is not a client id at all (Go is about to mint one) and passes.
func (es *editorService) validateClientID(uuid, blockID string) error {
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
func (es *editorService) ResolveAnchor(uuid string, anchor block.Anchor) int {
	shadow := es.shadowFor(uuid)
	if shadow == nil {
		return block.AppendIndex
	}
	return shadow.ResolveAnchor(anchor)
}

// createBlock is the one creation primitive: it inserts a block of kind under
// blockID at index and returns the block, inserted at the index it landed at,
// as it stands before its last act: dispatching its job and the job of every
// block it holds that is left PENDING (dispatchHeld). aliases carries the block's lineage when
// a create brings it (usually nil). A block the document kept under blockID and
// kind is put back as Go stored it instead of one built from overrides (see
// ShadowDocument's kept).
func (es *editorService) createBlock(uuid, kind, blockID string, overrides map[string]interface{}, aliases []string, index int) (Change, error) {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return Change{}, fmt.Errorf("create-block: %w", err)
	}
	if err = es.validateClientID(uuid, blockID); err != nil {
		return Change{}, err
	}
	processor := es.registry.Get(kind)
	if processor == nil {
		return Change{}, fmt.Errorf("no processor registered for kind %q", kind)
	}
	attrs := processor.InitAttrs(blockID, overrides)
	if err = shadow.ApplyOp(block.BlockOp{Type: block.OpCreateBlock, BlockID: blockID, Kind: kind, Attrs: attrs, Aliases: aliases, Index: index}); err != nil {
		return Change{}, err
	}
	defer es.dispatchHeld(uuid, blockID)
	created, ok := shadow.SnapshotBlock(blockID)
	if !ok {
		return Change{}, fmt.Errorf("create-block: block %q went before it was returned", blockID)
	}
	c := es.change(uuid, ChangeInserted, created)
	c.Index = shadow.IndexOfBlock(blockID)
	return c, nil
}

func (es *editorService) PasteSlice(uuid string, anchor block.Anchor, slice [][]block.ContentEntry) (Changed, error) {
	changes, err := es.pasteSlice(uuid, slice, es.ResolveAnchor(uuid, anchor))
	return Changed{Changes: changes}, err
}

// pasteSlice is PasteSlice from the top-level index index; block.AppendIndex
// appends.
func (es *editorService) pasteSlice(uuid string, slice [][]block.ContentEntry, index int) (Changes, error) {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return nil, fmt.Errorf("paste-slice: %w", err)
	}
	if index < 0 {
		index = len(shadow.SnapshotBlocks())
	}
	var changes Changes
	for i, entries := range slice {
		// An item that claims no kind, or that is nothing but a link, which paste
		// turns into inline content with nowhere to go in a block batch, is skipped.
		pasted := es.pasteViews(uuid, entries, index+i)
		if !pasted.Result.IsBlock() {
			logger.Warn("paste-slice: item produced no block", "uuid", uuid, "outcome", pasted.Result.Outcome)
			continue
		}
		changes = append(changes, pasted.Changes...)
	}
	return changes, nil
}

func (es *editorService) NewDocument(name, source string, blocks []domain.SieveBlock) (string, error) {
	doc, err := es.documents.New(domain.KindBuffer)
	if err != nil {
		return "", fmt.Errorf("new document: %w", err)
	}
	if strings.TrimSpace(name) != "" {
		if _, err = es.documents.Rename(doc.UUID(), strings.TrimSpace(name)); err != nil {
			return "", fmt.Errorf("new document: %w", err)
		}
	}
	uuid := doc.UUID()
	done, err := es.enter()
	if err != nil {
		return "", fmt.Errorf("new document %s: %w", uuid, err)
	}
	defer done()
	holder := es.work("new-document")
	inst, _, err := es.hold(uuid, holder)
	if err != nil {
		return "", fmt.Errorf("new document %s: %w", uuid, err)
	}
	defer es.release(inst, holder)
	slice := make([][]block.ContentEntry, 0, len(blocks))
	for _, blk := range blocks {
		view, err := json.Marshal(blk.Attrs)
		if err != nil {
			return "", fmt.Errorf("new document %s: block %s: %w", uuid, blk.ID, err)
		}
		slice = append(slice, []block.ContentEntry{{MIMEType: "sieve/" + blk.Kind, Content: string(view),
			Context: map[string]interface{}{"container": source}}})
	}
	if _, err := es.pasteSlice(uuid, slice, block.AppendIndex); err != nil {
		return "", fmt.Errorf("new document %s: %w", uuid, err)
	}
	if err := es.Flush(uuid); err != nil {
		return "", fmt.Errorf("new document %s: %w", uuid, err)
	}
	return uuid, nil
}

func (es *editorService) SetFeature(uuid string, feature domain.Feature, enabled bool, parameters map[string]any) (Changed, error) {
	es.mu.RLock()
	inspection := es.inspection
	es.mu.RUnlock()
	if inspection == nil {
		return Changed{}, fmt.Errorf("feature %q: %w", feature, ErrUnknownFeature)
	}
	changes, err := inspection.SetDocumentFeature(uuid, feature, enabled, parameters)
	return Changed{Changes: changes}, err
}

func (es *editorService) Paste(uuid string, anchor block.Anchor, views []block.ContentEntry) Pasted {
	index := es.ResolveAnchor(uuid, anchor)
	if len(views) == 0 {
		return es.pasteClipboard(uuid, index)
	}
	return es.pasteViews(uuid, views, index)
}

// pasteViews pastes views at index, matched as a clipboard is.
func (es *editorService) pasteViews(uuid string, entries []block.ContentEntry, index int) Pasted {
	return es.paste(uuid, entries, index, block.ActionPaste)
}

func (es *editorService) Place(uuid string, anchor block.Anchor, views []block.ContentEntry) Pasted {
	return es.paste(uuid, views, es.ResolveAnchor(uuid, anchor), block.ActionPlace)
}

// paste creates the block entries match under action at index. Only an
// ActionPaste detection match is recorded on the block as a smart paste.
//
// Any container but a document is refused before anything is matched: it takes no paste,
// and a matcher's Transform may do real work.
func (es *editorService) paste(uuid string, entries []block.ContentEntry, index int, action block.Action) Pasted {
	nothing := Pasted{Result: block.PasteNothing()}
	if _, err := es.documentOf(uuid); errors.Is(err, ErrNotDocument) {
		logger.Warn("paste: refused", "uuid", uuid, "err", err)
		return nothing
	}
	matchKind, processor, fromDetection, ok := es.registry.FirstPasteMatch(entries, action)
	if !ok {
		// No kind claims it. Views that are nothing but a hyperlink still get the one
		// smart a link keeps — its title — as ordinary content; everything else
		// is not a Sieve concern.
		return Pasted{Result: block.NewLinkPaste(es.services.LinkPreview).Result(entries)}
	}
	blockID := ident.New()
	overrides := processor.Transform(block.ContentEntries(entries).ViewFirst(matchKind), uuid, blockID, action)
	if overrides == nil {
		logger.Warn("paste: processor declined the entries", "uuid", uuid, "kind", matchKind)
		return nothing
	}
	if fromDetection && action == block.ActionPaste {
		overrides["smartPaste"] = true
	}
	c, err := es.createBlock(uuid, matchKind, blockID, overrides, nil, index)
	if err != nil {
		logger.Warn("paste: create failed", "uuid", uuid, "kind", matchKind, "error", err)
		return nothing
	}
	raw, err := c.rawYaml()
	if err != nil {
		logger.Warn("paste: the created block does not serialize", "uuid", uuid, "kind", matchKind, "error", err)
	}
	return Pasted{Result: block.PasteBlock(matchKind, blockID, raw), Changed: Changed{Changes: Changes{c}}}
}

func (es *editorService) DetectExtractions(uuid, sourceKind string, entries []block.ContentEntry) []block.SupportedActions {
	return es.registry.DetectExtractions(sourceKind, es.registry.MaterialiseEntries(uuid, entries))
}

func (es *editorService) Extract(uuid, kind string, entries []block.ContentEntry, action block.Action, sourceID string) (Changed, error) {
	changes, err := es.extract(uuid, kind, entries, action, sourceID)
	return Changed{Changes: changes}, err
}

// extract is Extract's changes.
func (es *editorService) extract(uuid, kind string, entries []block.ContentEntry, action block.Action, sourceID string) (Changes, error) {
	if action == "" {
		action = block.ActionExtract
	}
	if _, err := es.documentOf(uuid); errors.Is(err, ErrNotDocument) {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	processor := es.registry.Get(kind)
	if processor == nil {
		return nil, fmt.Errorf("no processor registered for kind %q", kind)
	}
	// The offer being played back may have stood on content a source is holding, so
	// the playback must see exactly what detection saw.
	entries = es.registry.MaterialiseEntries(uuid, entries)

	if action == block.ActionTransform || action == block.ActionUndoSmartPaste {
		c, err := es.transformInPlace(uuid, kind, processor, entries, sourceID, action)
		if err != nil {
			return nil, err
		}
		return Changes{c}, nil
	}

	blockID := ident.New()
	overrides := processor.Transform(entries, uuid, blockID, action)
	if overrides == nil {
		return nil, fmt.Errorf("%s: processor %q could not transform entries into a block", action, kind)
	}
	c, err := es.createBlock(uuid, kind, blockID, overrides, nil, es.ResolveAnchor(uuid, block.Anchor{AfterBlockID: sourceID}))
	if err != nil {
		return nil, err
	}
	return Changes{c}, nil
}

// transformInPlace replaces sourceID with a new block of kind, preserving the source's
// id and document position (the OpTransform definition).
func (es *editorService) transformInPlace(uuid, kind string, processor block.BlockProcessor, entries []block.ContentEntry, sourceID string, action block.Action) (Change, error) {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return Change{}, fmt.Errorf("transform: %w", err)
	}
	if sourceID == "" {
		return Change{}, fmt.Errorf("transform: no source block id")
	}
	overrides := processor.Transform(entries, uuid, sourceID, action)
	if overrides == nil {
		return Change{}, fmt.Errorf("transform: processor %q could not transform entries", kind)
	}
	attrs := processor.InitAttrs(sourceID, overrides)
	newBlock := domain.SieveBlock{ID: sourceID, Kind: kind, Attrs: attrs}
	if !shadow.ReplaceBlock(sourceID, newBlock) {
		return Change{}, fmt.Errorf("transform: source block %q not found", sourceID)
	}
	defer es.dispatchHeld(uuid, sourceID)
	// The list holds newBlock's attrs map from here, open to any other writer: what is
	// returned is the list's snapshot of it.
	blk, ok := shadow.SnapshotBlock(sourceID)
	if !ok {
		return Change{}, fmt.Errorf("transform: block %q went before it was returned", sourceID)
	}
	c := es.change(uuid, ChangeReplaced, blk)
	c.Replaces = sourceID
	return c, nil
}

// applyBlockUpdate is THE uniform update path, run identically for every kind
// (prose/code/diagram/log): merge the patch into the live tree, let the processor
// react, dispatch any job the change moved to PENDING, and return the merged
// result. The per-kind behaviour lives entirely in the processor
// (OnChange/RunJob) — this orchestration never branches on kind. An update
// naming a child returns the top-level block holding it, whole.
func (es *editorService) applyBlockUpdate(uuid string, op block.BlockOp) (Changes, error) {
	_, present, err := es.mergeAndReact(uuid, op)
	if err != nil || !present {
		return nil, err
	}
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return nil, fmt.Errorf("update-block: %w", err)
	}
	defer es.DispatchJobIfNeeded(uuid, op.BlockID)
	holder, ok := shadow.SnapshotHolder(op.BlockID)
	if !ok {
		return nil, nil
	}
	return Changes{es.change(uuid, ChangeUpdated, holder)}, nil
}

// replaceBlock installs a block the page already holds in place of the one Go
// holds under that id. It is how the page states a change of kind it made
// itself — the undo or redo of a transform — which no attrs merge can express.
// A block the document kept under that id and kind is put back as Go stored it
// and the op's attrs are not read (see ShadowDocument's kept); otherwise the
// block keeps its id, slot and aliases and takes the op's kind and the attrs
// that kind's InitAttrs makes of the op's.
//
// It returns the block as an insertion of an id the page holds: the page led
// and holds the result, so the change only brings its model to the new kind.
func (es *editorService) replaceBlock(uuid string, op block.BlockOp) (Changes, error) {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return nil, fmt.Errorf("replace-block: %w", err)
	}
	processor := es.registry.Get(op.Kind)
	if processor == nil {
		return nil, fmt.Errorf("replace-block: no processor registered for kind %q", op.Kind)
	}
	op.Attrs = processor.InitAttrs(op.BlockID, op.Attrs)
	if err := shadow.ApplyOp(op); err != nil {
		return nil, err
	}
	defer es.dispatchHeld(uuid, op.BlockID)
	blk, ok := shadow.SnapshotBlock(op.BlockID)
	if !ok {
		return nil, nil
	}
	c := es.change(uuid, ChangeInserted, blk)
	c.Index = shadow.IndexOfBlock(op.BlockID)
	return Changes{c}, nil
}

// mergeAndReact is the half of a granular mutation that every caller shares:
// merge the patch into the live tree (attrs additive, aliases replaced when
// present), let the processor react via OnChange, and merge back only what
// OnChange itself changed. It returns the block as it now stands — what a caller
// renders back, on whichever lane it chooses.
//
// present is false when there is nothing to render back at all: no processor is
// registered for the kind, or the block did not survive the merge.
func (es *editorService) mergeAndReact(uuid string, op block.BlockOp) (blk domain.SieveBlock, present bool, err error) {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return domain.SieveBlock{}, false, fmt.Errorf("update-block: %w", err)
	}

	// Prose's body is just Attrs["content"], merged like any other key — no
	// kind-special handling.
	shadow.MergeBlock(domain.SieveBlock{ID: op.BlockID, Kind: op.Kind, Attrs: op.Attrs, Aliases: op.Aliases})

	processor := es.registry.Get(op.Kind)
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
	// A deep copy, so a write the processor makes inside a nested value is a change.
	attrsBefore := snap.Clone().Attrs

	processor.OnChange(blkCopy)

	attrsChanged := make(map[string]interface{})
	for k, v := range blkCopy.Attrs {
		if !reflect.DeepEqual(attrsBefore[k], v) {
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
func (es *editorService) DispatchJobIfNeeded(uuid, blockID string) {
	run := es.claimJob(uuid, blockID)
	if run == nil {
		return
	}
	// Track the goroutine so a retiring service / a WaitForJobs caller can block
	// until the job (and the flush its completion writes) has fully finished.
	es.jobsWG.Add(1)
	es.outstanding.Add(1)
	go func() {
		defer es.jobsWG.Done()
		defer es.outstanding.Done()
		es.RunJob(context.Background(), uuid, run.block, run)
	}()
}

// dispatchHeld dispatches the job (DispatchJobIfNeeded) of the block id, just
// put whole into container uuid, and of every block it holds at any depth, each
// that is PENDING, in Walk's order: the block before its children. Which are
// PENDING is read first, under the container's lock (block.JobHolder.PendingHeld),
// so no dispatched job races the reading of the blocks after it.
func (es *editorService) dispatchHeld(uuid, id string) {
	_, jobs, err := es.jobsOf(uuid)
	if err != nil {
		return
	}
	for _, pending := range jobs.PendingHeld(id) {
		es.DispatchJobIfNeeded(uuid, pending)
	}
}

// claimJob atomically claims the run of the block blockID (JobHolder.TryDispatch)
// of container uuid, holding the container from the claim until the run's
// settle has landed (jobRun), loaded for it when nobody holds it. It notifies
// the listener of every block the claim changed (ContainerFunctions.claimed), as the
// top-level block that is it or holds it, saves, and returns the run, whose
// block is the one whose job is to run. That is blockID, except in a chat, where the claim
// may fold the exchanges queued after it into its run and the run is the
// batch's last. It returns nil when there is nothing to run: the container
// holds no jobs, the block is not PENDING, its kind refuses its job now
// (block.Registry.AdmitJob), which leaves it PENDING, or a chat refuses it
// while another exchange is being answered.
func (es *editorService) claimJob(uuid, blockID string) *jobRun {
	done, err := es.enter()
	if err != nil {
		return nil
	}
	defer done()
	holder := es.work("run " + blockID)
	inst, _, err := es.hold(uuid, holder)
	if err != nil {
		return nil
	}
	run := es.claimRun(inst, holder, blockID)
	if run == nil {
		es.release(inst, holder)
		return nil
	}
	jobs, _ := inst.jobs()
	for _, id := range inst.functions.claimed(inst, run.block) {
		if held, ok := jobs.SnapshotHolder(id); ok {
			es.tellJob(uuid, held)
		}
	}
	_ = inst.functions.save(inst, "explicit")
	return run
}

// claimRun marks block blockID of inst DISPATCHED, carrying the id of a job
// minted for the run (block.JobAttr), and records its run, which
// keeps the hold of holder on inst, as one step of the container's turns
// (lifecycles), so no survey of stuck jobs sees the block between the two. It
// is nil when there is nothing to run.
func (es *editorService) claimRun(inst *ContainerInstance, holder, blockID string) *jobRun {
	jobs, err := inst.jobs()
	if err != nil {
		return nil
	}
	if blk, ok := jobs.SnapshotBlock(blockID); ok {
		if err := es.registry.AdmitJob(inst.uuid, blk); err != nil {
			logger.Info("editor: a job its kind will not run now", "uuid", inst.uuid, "block", blockID, "err", err)
			return nil
		}
	}
	deadline := es.jobDeadline()
	defer es.lifecycles.lock(inst.uuid)()
	job := ident.New()
	claimed, ok := jobs.TryDispatch(blockID, job, deadline)
	if !ok {
		return nil
	}
	run := &jobRun{job: job, block: claimed.ID, inst: inst, holder: holder}
	es.runs.start(run)
	return run
}

// jobDeadlineGrace is how long past the longest CLI run a claimed job may go
// unreported before its block is given up for lost.
const jobDeadlineGrace = 30 * time.Second

// jobDeadline is the deadline (block.JobDeadlineAttr) of a job claimed now: the
// longest any CLI run may take under the settings (Settings.LongestCLITimeout),
// and jobDeadlineGrace, from now. With no StateService the default settings are
// read.
func (es *editorService) jobDeadline() time.Time {
	settings := domain.DefaultSettings()
	if es.services.State != nil {
		settings = es.services.State.LoadSettings()
	}
	return time.Now().Add(settings.LongestCLITimeout() + jobDeadlineGrace)
}

// endRun records that run has settled, or will never run, and gives up the hold
// it kept on its container. A nil run, the run of a job nothing claimed, ends
// nothing.
func (es *editorService) endRun(run *jobRun) {
	if run == nil {
		return
	}
	es.runs.end(run)
	es.release(run.inst, run.holder)
}

func (es *editorService) WaitForJobs() {
	es.outstanding.Wait()
}

// applyJobUpdate applies block updates resulting from a background job of a
// block of kind, and reports whether they were written to the container. They
// land only on a block the container still holds and that is still of kind
// (block.JobHolder.PatchBlock): a result for a block deleted, or turned into
// another kind, while its job ran is not written and is reported unwritten,
// so the job's Settled does not run. ALL mutations flow
// through the container's JobHolder — the single update path. settles says
// whether the job has ended, rather than reported progress; either way the
// container is saved after the update, and a settle is then followed as its
// kind follows one (ContainerFunctions.settled), each job it names dispatched.
// The container is held while the update lands (holding).
func (es *editorService) applyJobUpdate(uuid, blockID, kind string, updates map[string]interface{}, deletes []string, settles bool) bool {
	stored := false
	err := es.holding(uuid, "job-update "+blockID, func(inst *ContainerInstance, jobs block.JobHolder) {
		landed := jobs.PatchBlock(domain.SieveBlock{ID: blockID, Kind: kind, Attrs: updates}, deletes...)
		reason := "job-progress"
		if settles {
			reason = "job-complete"
		}
		saved := inst.functions.save(inst, reason) == nil
		stored = saved && landed

		// An element's change is told as the top-level block holding it.
		if holder, ok := jobs.SnapshotHolder(blockID); ok {
			es.tellJob(uuid, holder)
		}
		if settles {
			for _, next := range inst.functions.settled(inst, saved) {
				es.DispatchJobIfNeeded(uuid, next)
			}
		}
	})
	if err != nil {
		logger.Warn("editor: a job update has no container to land in", "uuid", uuid, "block", blockID, "err", err)
	}
	return stored
}

func (es *editorService) AnswerHolding() domain.AnswerHolding {
	return domain.AnswerHolding{RunsJobs: true}
}

func (es *editorService) AppendToAnswer(ex domain.Exchange, el domain.SieveBlock, startOver bool) error {
	_, jobs, err := es.jobsOf(ex.Container)
	if err != nil {
		return fmt.Errorf("the container holding this exchange: %w", err)
	}
	blk, err := jobs.AppendElement(ex.Block, block.AnswerAttr, el, startOver)
	if err != nil {
		return err
	}
	es.tellJob(ex.Container, blk)
	es.dispatchHeld(ex.Container, el.ID)
	return nil
}

// chatOf returns uuid's open chat and its shadow. Nothing open is ErrNotOpen;
// anything else open there is ErrNotChat.
func (es *editorService) chatOf(uuid string) (*ContainerInstance, *block.ShadowChat, error) {
	inst := es.instanceFor(uuid)
	if inst == nil {
		return nil, nil, fmt.Errorf("%w for uuid %q", ErrNotOpen, uuid)
	}
	shadow, ok := inst.shadow.(*block.ShadowChat)
	if !ok {
		return nil, nil, fmt.Errorf("%w: %s", domain.ErrNotChat, uuid)
	}
	return inst, shadow, nil
}

func (es *editorService) AppendExchange(uuid string, question []domain.SieveBlock) (Changed, error) {
	inst, shadow, err := es.chatOf(uuid)
	if err != nil {
		return Changed{}, fmt.Errorf("append-exchange: %w", err)
	}
	if len(question) == 0 {
		return Changed{}, fmt.Errorf("append-exchange: chat %s: a question holds at least one block", uuid)
	}
	processor := es.registry.Get(block.KindAIBlock)
	if processor == nil {
		return Changed{}, fmt.Errorf("append-exchange: no processor registered for kind %q", block.KindAIBlock)
	}
	elements := make(domain.Elements, len(question))
	for i, b := range question {
		id := b.ID
		if id == "" {
			id = b.StringAttr("id")
		}
		elements[i] = domain.NewSieveBlock(b.Kind, id, b.Clone().Attrs)
	}
	id := ident.New()
	exchange := domain.SieveBlock{ID: id, Kind: block.KindAIBlock,
		Attrs: processor.InitAttrs(id, map[string]interface{}{block.QuestionAttr: elements})}
	if err := shadow.AppendExchange(exchange); err != nil {
		return Changed{}, fmt.Errorf("append-exchange: %w", err)
	}
	if err := inst.functions.save(inst, "exchange-asked"); err != nil {
		return Changed{}, fmt.Errorf("append-exchange: %w", err)
	}
	defer es.dispatchHeld(uuid, id)
	created, ok := shadow.SnapshotBlock(id)
	if !ok {
		return Changed{}, fmt.Errorf("append-exchange: chat %s: exchange %s went before it was returned", uuid, id)
	}
	c := es.change(uuid, ChangeInserted, created)
	c.Index = shadow.IndexOfBlock(id)
	return Changed{Changes: Changes{c}}, nil
}

// Ordered names OrderedVerbs' methods, as reflection reads them off the
// interface.
func (es *editorService) Ordered() []string {
	verbs := reflect.TypeFor[OrderedVerbs]()
	names := make([]string, verbs.NumMethod())
	for i := range names {
		names[i] = verbs.Method(i).Name
	}
	return names
}

func (es *editorService) RetryBlockJob(uuid, id string) error {
	var refused error
	err := es.holding(uuid, "retry "+id, func(inst *ContainerInstance, jobs block.JobHolder) {
		if refused = inst.functions.admitRetry(inst, id); refused != nil {
			return
		}
		blk, ok := jobs.SnapshotBlock(id)
		if !ok {
			refused = fmt.Errorf("container %s holds no such block", uuid)
			return
		}
		if refused = es.registry.AdmitJob(uuid, blk); refused != nil {
			return
		}
		if refused = jobs.Requeue(id); refused != nil {
			return
		}
		es.DispatchJobIfNeeded(uuid, id)
	})
	if err == nil {
		err = refused
	}
	if err != nil {
		return fmt.Errorf("retry-block-job %s: %w", id, err)
	}
	return nil
}

// RunJob asks the block's processor to DESCRIBE its job (DescribeJob), then routes
// it through the communal engine via submitBlockJob. The framework owns the
// lifecycle: the engine runs Work on a per-Category worker pool and drives the job
// tracker via meta; on success it runs the processor's Apply against blkCopy, then
// the finish closure diffs blkCopy vs the pre-job snapshot and merges the delta into
// the shadow (applyJobUpdate). On error the finish closure sets status=ERROR — the
// framework's uniform error handling, so no processor writes tracking/finish code.
// Once the settle is written, the block's run ends (endRun), giving up the hold
// on its container that its claim took, and then the job's Settled runs. The
// container is held while the job is described (holding). run is the block's
// claimed run (claimJob), whose job id the job is made with; nil runs a job
// nothing claimed, under an id of its own.
func (es *editorService) RunJob(ctx context.Context, uuid, blockID string, run *jobRun) {
	// A run that ends before its job is handed on never settles: it is not running.
	handedOn := false
	defer func() {
		if !handedOn {
			es.endRun(run)
		}
	}()
	_ = es.holding(uuid, "describe-job "+blockID, func(_ *ContainerInstance, jobs block.JobHolder) {
		handedOn = es.runJob(ctx, uuid, blockID, jobs, run)
	})
}

// runJob is RunJob against jobs for run, the block's claimed run or nil, and
// reports whether the job was handed on to run.
func (es *editorService) runJob(ctx context.Context, uuid, blockID string, jobs block.JobHolder, run *jobRun) bool {
	// One lock: a deep copy of the target block (for Apply to mutate) plus an
	// immutable ContainerView the job uses to resolve any block by id.
	snap, doc, ok := jobs.SnapshotForJob(blockID)
	if !ok {
		return false
	}
	kind := snap.Kind
	blkCopy := &domain.SieveBlock{ID: snap.ID, Kind: snap.Kind, Attrs: snap.Attrs}
	// A deep copy, so a write the processor makes inside a nested value is a change.
	attrsBefore := snap.Clone().Attrs

	processor := es.registry.Get(kind)
	if processor == nil {
		return false
	}

	// notify lets the processor push intermediate attr updates mid-job
	// (e.g. push src immediately after saving, before slow AI describe).
	notify := func(bID string, partialAttrs map[string]interface{}) {
		es.applyJobUpdate(uuid, bID, kind, partialAttrs, nil, false)
	}

	jobID := ident.New()
	if run != nil {
		jobID = run.job
	}
	job := processor.DescribeJob(block.JobContext{
		Ctx:    ctx,
		JobID:  jobID,
		UUID:   uuid,
		Doc:    doc,
		Block:  blkCopy,
		Notify: notify,
	})
	// A nil *ProcessorJob means "no async work for this block". Such blocks are
	// created COMPLETE by their processor's InitAttrs (the settle-at-creation rule),
	// so there is nothing to do here — never submit, never settle at runtime.
	if job == nil {
		return false
	}

	// finish runs after the job (+Apply on success). It merges the attr delta the
	// job produced into the shadow through the single update path, or on error sets
	// the UNIFORM framework state (classifyJobError): STOPPED for a job stopped,
	// keeping what it wrote, or TIMEOUT or ERROR with the error, so no processor
	// writes error-rendering code. Every settle takes the block's job id off it.
	// The run ends once its settle has
	// landed, so stuck-job recovery never takes a block whose result is being
	// written for one left with no run. A settle that is written then runs the
	// job's Settled.
	finish := func(err error) {
		var stored bool
		switch {
		case err != nil && es.classifyJobError(err) == domain.BlockStatusStopped:
			stored = es.applyJobUpdate(uuid, blockID, kind, map[string]interface{}{
				"status": string(domain.BlockStatusStopped),
			}, []string{"error", block.JobAttr}, true)
		case err != nil:
			stored = es.applyJobUpdate(uuid, blockID, kind, map[string]interface{}{
				"status": string(es.classifyJobError(err)),
				"error":  err.Error(),
			}, []string{block.JobAttr}, true)
		default:
			updates := make(map[string]interface{})
			deletes := []string{block.JobAttr}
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
			stored = es.applyJobUpdate(uuid, blockID, kind, updates, deletes, true)
		}
		es.endRun(run)
		if stored && job.Settled != nil {
			job.Settled()
		}
	}

	meta := domain.JobInfo{Label: job.Label, DocID: uuid, SpinTab: false}
	if job.Job == nil {
		job.Job = services.NewJob(jobID, nil)
	}

	if es.engine != nil {
		es.submitBlockJob(*job, meta, blkCopy, finish)
		return true
	}

	// Fallback for tests where no engine is wired: run the job inline, preserving
	// Apply-before-finish and finish-once.
	r, e := job.Job.Run()
	if e != nil {
		finish(e)
		return true
	}
	if job.Apply != nil {
		job.Apply(r, blkCopy)
	}
	finish(nil)
	return true
}

// classifyJobError maps a job's error to the uniform terminal status the
// framework writes for every block kind: BlockStatusStopped for a job stopped
// (services.ErrJobStopped); BlockStatusTimeout when the failure is a
// deadline/timeout (either a wrapped context.DeadlineExceeded or the CLI's
// "cli timeout after N seconds" string, which does not wrap it), else
// BlockStatusError. Processors never classify errors themselves.
func (es *editorService) classifyJobError(err error) domain.BlockStatus {
	if errors.Is(err, services.ErrJobStopped) {
		return domain.BlockStatusStopped
	}
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(strings.ToLower(err.Error()), "timeout") {
		return domain.BlockStatusTimeout
	}
	return domain.BlockStatusError
}
