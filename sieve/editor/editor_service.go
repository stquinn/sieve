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
	"time"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/command"
	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
	"sieve/sieve/notebook"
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

// ErrNoNamer is a container whose kind nothing names on demand.
var ErrNoNamer = errors.New("nothing names this kind of container")

// ErrNoService is a container kind no service the editor holds owns.
var ErrNoService = errors.New("no service owns this kind of container")

// EditorService is the Go-side editor model, and the service side of the
// workspace: the page's entry point (bound.EditorPort is the part of it the page
// may call). It holds one session per open container — a ShadowDocument for a
// document, a ShadowChat for a chat, a ShadowNotebook for a notebook — and
// coordinates all save operations. DocumentService, ChatService and
// NotebookService own disk.
//
// The page asks it, by uuid or by kind, to make, rename, delete or name a
// container (NewContainer, Rename, Delete, NameNow), and it adds only what is
// about the container being open or shown in a tab: the kind's
// services.ContainerService applies the kind's rules.
//
// A session is held open, and lives while anyone holds it: a person from Open
// to Close, and work for as long as it runs (a holding call, and a claimed run
// from its claim until its settle has landed). Every holder of a uuid shares the
// one session; the last to let go ends it.
//
// As a domain.Lifecycle: Start takes a person's hold (Open) on the container of
// every tab the session restores, a prompt's tab taking none; a tab whose
// container will not open is logged and left unheld. Stop ends every session,
// whoever holds it — a document's autosave timer is stopped and its shadow
// flushed — and then waits for every job goroutine to finish. A hold let go
// after it ends nothing, and once Stop returns nothing the service began writes
// the store.
//
// As a domain.ContainerNamer: NameNow names container uuid whatever its kind, a
// document by the editor's own metadata job (UpdateMetadata), any other kind by
// the namer registered for it (SetNamer), and returns once the naming is under
// way. A refusal says itself in words a person can be shown, as Refusal says it,
// and wraps why: domain.ErrNotContainer for a uuid naming no container,
// ErrNoNamer for a kind nothing names, or what the kind's namer refused with.
//
// As a services.ContainerLifecycleListener it is registered with each container
// service it is given (NewEditorService, SetChats, SetNotebooks), and tells its
// ContainerEvents of each change a service tells it, once the session holding
// the container open has taken the change in: ContentChanged and MetaChanged
// have a notebook's session adopt the notebook as stored, and ContentChanged is
// told on only when no session holds the container or its session took
// something from the write, since what an open document or chat holds, and a
// write of what a session already held, is the session's own to tell. Every
// other call is told on as it is. An open container's save state is its own to
// tell: its content coming to differ from what is stored, or being taken back
// to it, is told as domain.ChangeContent, and a save it was owed that wrote
// nothing as domain.ChangeState. Every update carries whether a save is owed
// the container then (OwesSave).
//
// As a notebook.NodeListener: Refresh is node uuid having changed, and the
// session open on it resolves it again, its block told as a change no page call
// made (BlockChanged); one that no longer resolves ends its session. Nothing
// open is a no-op, and it writes nothing.
//
// As notebook.PageJobs: Blocks is container uuid's current blocks, as copies,
// the open session's when it is open and else the stored container's; a uuid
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
//
// The setters are wiring: each must be called before the service is shared.
type EditorService interface {
	domain.Lifecycle
	domain.ContainerNamer
	services.ContainerLifecycleListener
	notebook.NodeListener
	notebook.PageJobs
	command.DocumentFiler

	// AnswerHolding is what an answer held in an open container takes (the
	// mcp.AnswerWriter contract): any block, a job a block lands waiting on run by
	// the engine, and what it makes kept by the container.
	AnswerHolding() domain.AnswerHolding
	// AppendToAnswer adds el to the answer of the exchange being answered, in its
	// container, which the exchange's run holds open whether or not a person has
	// it open, and tells of it as a job's change (BlockChanged); startOver makes el
	// the whole answer, replacing whatever an earlier run left there. An element
	// born PENDING, and any block it holds born PENDING, has its kind's job
	// dispatched as any block's is, its result merged into that block; otherwise
	// nothing is saved, and the exchange's job's end saves the answer. An exchange
	// whose container is not open or holds no jobs, that is gone, or whose job is
	// not running is refused.
	AppendToAnswer(ex domain.Exchange, el domain.SieveBlock, startOver bool) error

	// SetServices registers the block ports the service reads through itself: the
	// settings (State), which gate close-time filing and the attachment ceiling, and
	// the link previews (LinkPreview) a pasted link is built from.
	SetServices(svc block.BlockServices)
	// SetChats registers the service that owns chats, which an open chat is saved
	// and read through. Without one, a chat does not open.
	SetChats(c *services.ChatService)
	// SetNotebooks registers the service that owns notebooks, which an open
	// notebook's pages are saved and read through. Without one, a notebook does not
	// open.
	SetNotebooks(n notebook.NotebookService)
	// SetContainers registers what says which container a uuid names, whatever its
	// kind: what opens it, and what reads it when it is not open. Without it, a
	// uuid opens only as the node the resolver gives, and a container that is not
	// open answers as one that is not there.
	SetContainers(c *services.Containers)
	// SetNodes registers the resolver a uuid that names no document, chat or
	// notebook opens through: the node it resolves to opens as a read-only
	// session holding the node's one block.
	SetNodes(n domain.NodeResolver)
	// SetRouter registers the Router the @ picker searches (Mentions) and an
	// address is opened through (Resolve). Nil finds nothing and opens nothing.
	SetRouter(r *Router)
	// SetPrompts registers the prompts a prompt tab is named from. Without them a
	// prompt tab is named for its task.
	SetPrompts(prompts PromptList)
	// SetSpell registers the spelling IgnoreWord and LearnWord accept words into.
	// Nil accepts none.
	SetSpell(spell *SpellInspector)
	// SetCommands registers the slash commands the page runs. Nil refuses every
	// command.
	SetCommands(commands *command.Registry, events CommandEvents)
	// SetNamer registers namer as what names a container of kind on demand
	// (NameNow); nil leaves kind named by nothing. A document kind is the editor's
	// own to name and is not registered.
	SetNamer(kind domain.ContainerKind, namer domain.ContainerNamer)
	// SetJobs registers the job tracker.
	SetJobs(j *services.JobTracker)
	// SetEngine registers the job engine every block job and document-lifecycle
	// job runs in.
	SetEngine(e *services.JobEngine)
	// SetAI registers the AI the document-lifecycle jobs (filing, metadata) call,
	// synchronously, inside the engine's jobs.
	SetAI(a *ai.AIService)
	// SetTier gives the service what tells it which AI is configured, read when a
	// container opens; with none set, no AI is.
	SetTier(tier func() domain.Tier)
	// SetNativeClipboard registers who reads the OS clipboard. Nil leaves a paste
	// with no views doing nothing, which is what a build with no desktop (tests,
	// cgo off) gets.
	SetNativeClipboard(c NativeClipboardPort)
	// SetPendingDrops registers the native drop bucket. Nil means no drop takes
	// files from it, which is what tests and non-desktop builds get.
	SetPendingDrops(s PendingDropSource)
	// SetContainerEvents registers who hears what the service tells of a stored
	// container. Nil leaves it unheard.
	SetContainerEvents(events ContainerEvents)
	// SetBlockEvents registers who hears a job's change to a block of the active
	// container (BlockChanged). Nil leaves it unheard.
	SetBlockEvents(events BlockEvents)
	// SetChatAnsweredListener registers who hears that a job in a chat ended. Nil
	// leaves it unheard.
	SetChatAnsweredListener(l ChatAnsweredListener)
	// SetInspectionEngine registers the engine every changed block is queued for,
	// the active container's checked when it becomes active, and closed alongside
	// a container (Close). Nil leaves those hooks a no-op, which is what a test
	// that never wires inspection gets.
	SetInspectionEngine(e *InspectionEngine)
	// SetFocusListener registers who hears which document the user is looking at.
	SetFocusListener(l FocusListener)

	// NewContainer makes a new, empty container of kind through the service that
	// owns the kind and returns it, opening nothing. What the service does not make
	// on request it refuses (services.ErrNotMadeHere); a kind no service owns is
	// ErrNoService.
	NewContainer(kind domain.ContainerKind) (domain.Container, error)
	// Rename gives container uuid name, by hand, through the service that owns its
	// kind, which says what a blank name means and refuses what its rules refuse,
	// and returns the container as stored after the write. Every session tab of the
	// container then shows what it is called now, and a chat given a blank name is
	// handed back to the chats' namer (ChatNamer). A uuid naming no container is
	// domain.ErrNotContainer, and a kind no service owns ErrNoService.
	Rename(uuid, name string) (domain.Container, error)
	// Delete removes container uuid through the service that owns its kind, which
	// may refuse it. While it runs no session of uuid loads or ends, and no save of
	// the session holding it open runs (session.remove). A delete that succeeds
	// ends that session, whoever holds it, writing nothing; one that is refused
	// leaves it as it was. A uuid naming no container is domain.ErrNotContainer,
	// and a kind no service owns ErrNoService; either ends nothing.
	Delete(uuid string) error
	// ActiveContainer is the uuid of the container the page last declared it
	// shows (SetActiveTab); "" until the page declares one. It is run state: the
	// session's persisted active tab is the page's hint for which tab to show on
	// restore, never the active container.
	ActiveContainer() string
	// SetActiveTab declares uuid the container the page shows, the one whose
	// block changes and marks are told, and checks it again with the inspection
	// engine (InspectionEngine.CheckAndPush), even when it was already the active
	// one, so its marks always follow a declaration. The focus on any other
	// container clears. "" declares nothing shown.
	SetActiveTab(uuid string)
	// OpenTab opens a session tab of id and makes it the session's active one, or
	// makes the tab already open of id the session's active one, and answers that
	// tab. It leaves the active container as it is: that is the page's to declare
	// (SetActiveTab) once it shows the tab. id is a prompt's id
	// (ai.PromptEntry.ID) or a container's uuid, which is resolved through the
	// node resolver: a document's tab carries its filed status, the intent the
	// user declared for it and the mode it was last shown in, any other node's its
	// kind and title. An id that resolves to nothing is refused, opening nothing.
	//
	// The tab is the person's hold: a tab it opens for a container takes the hold
	// (Open), and one already open takes none, a prompt's never. A container that
	// will not open is refused, opening no tab.
	OpenTab(id string) (domain.Tab, error)
	// CloseTabs closes every session tab whose id is in ids (domain.Session.CloseTabs)
	// and answers the session's tab active afterwards; an active container whose
	// tab closed is active no longer. Each document whose tab closed is
	// flushed and filed on close (CloseDocument), and the person's hold each closed
	// tab kept is released (Close). A session left with no tab is given a new
	// buffer as its one tab (FillEmptySession), held as every tab is.
	CloseTabs(ids []string) (domain.Tab, error)
	// MoveTab moves the session tab at index from to the insertion position to
	// (domain.Session.MoveTab). An index that names no tab or position is refused,
	// changing nothing.
	MoveTab(from, to int) error
	// SetUserIntent declares intent, "keep" or "trash", for container uuid; ""
	// clears it. Only a document carries an intent, so the document's service
	// writes it (services.DocumentService.SetUserIntent) and announces the change;
	// any other container is domain.ErrNotADocument and a uuid naming no container
	// domain.ErrNotContainer, either writing nothing. It returns the container as
	// stored afterwards.
	SetUserIntent(uuid, intent string) (domain.Container, error)
	// Load is container uuid as the editor holds it, whether or not a tab holds
	// it: read through the session open on it, or through one opened for the read
	// alone and ended once read, so that a read leaves no session and no hold
	// behind. A uuid that names no container or node is refused.
	Load(uuid string) (Content, error)
	// Restore makes version of document uuid its content again, written through
	// DocumentService.ReplaceWithVersion, and returns the document as Load serves
	// it. The session open on the document adopts what
	// was restored, its unsaved edits dropped, and no save of the session runs
	// between the write and the adoption. Any container but a document is refused
	// (ErrNotDocument), and so is a version its history does not hold.
	Restore(uuid string, version int) (Content, error)
	// ApplyOp applies one block op (create, update, replace, delete, move) to the
	// open document uuid's block tree and returns the changes it made. Create is
	// uniform for every kind, prose included: the one create lifecycle (InitAttrs,
	// positioned insert, job dispatch). A create carrying no kind is a plain tree
	// insert. Delete and move are pure tree mutations.
	ApplyOp(uuid string, op block.BlockOp) (Changes, error)
	// Extract applies a recognised action in the open document uuid and returns
	// the change it made. ActionPaste and ActionExtract, the action "" names,
	// create a new block directly after sourceID, appended when sourceID is "" or
	// unknown; ActionTransform and ActionUndoSmartPaste replace sourceID in place,
	// keeping its id and position. The action is the page's: it is not derived
	// again here.
	Extract(uuid, kind string, entries []block.ContentEntry, action block.Action, sourceID string) (Changes, error)
	// PasteSlice reconstructs a copied multi-block selection in the open document
	// uuid, from where anchor names. The slice is an ordered list of per-block
	// views, each pasted as an ordinary paste is (prose claims its sieve/prose
	// terminally) and created in order with a fresh id. It returns every block it
	// made, inserted where it landed; an item that makes no block is skipped.
	PasteSlice(uuid string, anchor block.Anchor, slice [][]block.ContentEntry) (Changes, error)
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
	// DetectExtractions composes the offer set for a source in this document. It is the
	// document-scoped half of block.Registry.DetectExtractions: content a source merely HOLDS
	// lives in the document directory, so only a caller that knows the uuid can put it
	// in front of the recognisers.
	DetectExtractions(uuid, sourceKind string, entries []block.ContentEntry) []block.SupportedActions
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
	// A stale anchor is refused with a *StaleText, which wraps block.ErrTextStale,
	// and nothing was changed.
	//
	// The processor takes a BATCH, and this is the batch of one.
	ReplaceText(uuid string, edit domain.TextEdit) (Change, error)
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
	ReplaceTextBatch(uuid, blockID string, edits []domain.TextEdit) (Change, error)
	// UpdateMarkdown stores the whole markdown the page holds as the open document
	// uuid's content and resets its autosave debounce. A uuid no document is open
	// under is refused.
	UpdateMarkdown(uuid, markdown string) error
	// Flush writes the shadow's ContentForSave to disk via DocumentService. Nothing
	// open is a no-op; any container but a document is refused.
	Flush(uuid string) error
	// EnterMarkdown switches the open document uuid to markdown mode and records
	// the mode on its tab. It derives whole-doc markdown from the tree, seeds the
	// markdown-mode raw buffer with it, then flips mode so subsequent Flush calls
	// save the raw buffer verbatim. It returns the seed, the body the markdown
	// surface shows. A uuid no document is open under is refused.
	EnterMarkdown(uuid string) (string, error)
	// EnterWysiwyg switches the open document uuid back to WYSIWYG mode, records
	// the mode on its tab and returns the document as Load serves it. It re-parses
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
	ExportAs(uuid, format string) (string, error)
	// Focus records that the person is dwelling on container uuid: as the run's
	// focused container (SetFocusedDocument), and, when it is a document, as one
	// more focus in its own count (services.DocumentService.IncrementFocusCount).
	// A uuid naming no document counts nothing.
	Focus(uuid string)
	// SetPresenting records on container uuid's tab whether it was left in
	// Presentation Mode. A uuid with no tab changes nothing.
	SetPresenting(uuid string, presenting bool)
	// SetFeature switches a feature of container uuid's alone (ScopeDocument), as
	// find is switched for the dialog asking, and returns the changes an imperative
	// its parameters carried made to the container's blocks (find's replace-all).
	// A feature nothing registers, or one switched for the workspace, is refused.
	SetFeature(uuid, feature string, enabled bool, parameters map[string]any) (Changes, error)
	// AppendExchange asks question in the open chat uuid and answers the new
	// exchange, inserted, as the change it made. The question blocks become,
	// verbatim and in order, the question elements of a new ai-block, made by the
	// ai-block processor's InitAttrs and so born PENDING; an element with no id is
	// given one. The exchange is appended after the last and the chat saved. Its
	// job is dispatched now when the chat is idle; while another exchange is being
	// answered it waits PENDING, and goes, folded with whatever else was asked
	// meanwhile, as the next run (ShadowChat.TryDispatch). A question element born
	// PENDING, at any depth, has its job dispatched then too (dispatchHeld). A chat
	// that is not open, and a question with no blocks, are refused.
	AppendExchange(uuid string, question []domain.SieveBlock) (Changes, error)
	// NewDocumentFromTranscript makes a new document from the transcript of the
	// page pageID names of notebook uuid, named for the notebook and the page
	// (notebook.PageTranscripts.Copy), and answers its uuid. A page id that does
	// not parse is notebook.ErrNoSuchPage; a notebook service that transcribes
	// nothing refuses it.
	NewDocumentFromTranscript(uuid, pageID string) (string, error)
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
	// Mentions is what the @ picker offers for q: everything durable whose name
	// holds it, best first and with no limit, since a reference outlives the
	// moment it is made. A blank q offers nothing. It is never nil.
	Mentions(q string) []domain.Candidate
	// Resolve is where the address uri opens: the container to bring up and the
	// block to reveal in it (Router.Target). An address that is malformed or
	// resolves to nothing is refused, saying why.
	Resolve(uri string) (domain.OpenTarget, error)
	// SetScroll records on tab uuid's the scroll position offset, in its surface's
	// own pixels. A uuid with no tab changes nothing.
	SetScroll(uuid string, offset int)
	// IgnoreWord stops word, as it was written, being flagged for the rest of
	// this run, in every open container.
	IgnoreWord(word string)
	// LearnWord adds word, as it was written, to the person's dictionary, which
	// outlives the run.
	LearnWord(word string)
	// SetWorkspaceFeature switches feature for the whole app (ScopeWorkspace),
	// with parameters, and every open container agrees at once. Spelling's switch
	// is kept in the settings first, and one that cannot be kept is refused,
	// switching nothing. A feature nothing registers for the workspace is refused.
	SetWorkspaceFeature(feature string, enabled bool, parameters map[string]any) error
	// RunCommand runs the slash command inv under id, which the page mints and
	// which is also the id of the command's job and of its block. It returns the
	// command's PENDING step, the block that stands for its answer while it runs;
	// every later step is told to the CommandEvents under id. A command refused
	// at once (unknown, of another family than inv names, refusing what it was
	// given, or with nothing to run it) is an error, and nothing is told.
	RunCommand(id string, inv command.Invocation) (CommandResult, error)
	// CancelCommand cancels the command running under id: no step of it is told
	// from then on. An id running nothing changes nothing.
	CancelCommand(id string)

	// Open takes a person's hold on the session of uuid (hold), loading it when
	// nobody holds it: a shadow for a document, a session for a chat, a notebook or
	// another node, and brings the session's jobs up to date (session.updateJobs).
	// It does nothing else. A uuid a person holds already is refused with ErrHeld,
	// taking no second hold.
	Open(uuid string) error
	// FillEmptySession gives a session with no tab a new buffer as its one tab,
	// active and held (Open), and answers the session; a session that has a tab is
	// left as it is.
	FillEmptySession() (domain.Session, error)
	// ContainerKind is the kind of the container open under uuid
	// (domain.Container.ContainerKind), or of the node open there; false when
	// nothing is open there.
	ContainerKind(uuid string) (string, bool)
	// Traits returns what the session holding container uuid open declares it is;
	// ok is false when nothing holds it open.
	Traits(uuid string) (traits domain.ContainerTraits, ok bool)
	// AssetHolder returns the id of what in container uuid holds asset key, and
	// whether anything does: a block of it (Blocks), holding it itself or through
	// its elements, else the container itself, answered as uuid, for an asset
	// it holds itself (OwnHeldAssets). An open container is judged by what the
	// editor holds now rather than by its last save.
	AssetHolder(uuid, key string) (string, bool, error)
	// OwnHeldAssets are the keys of the assets container uuid holds itself rather
	// than through one of its blocks: a notebook's own (domain.Notebook.HeldAssets),
	// as the open session holds them when it is open and else as stored; none for
	// any other container.
	OwnHeldAssets(uuid string) []string
	// CreateBlock is the canonical block creation path for UI-triggered creation
	// (keyboard shortcut, toolbar button). Generates a fresh block ID.
	CreateBlock(uuid, kind string, overrides map[string]interface{}, index int) (id string, rawYaml string, err error)
	// OwesSave reports whether the session open on uuid holds content of its
	// container that no save has written; false when nothing is open there.
	OwesSave(uuid string) bool
	// TellEdited tells the container events, of every open container whose
	// session holds content no save has written, an update saying so
	// (domain.ChangeContent): what a view that has only now begun to listen
	// missed.
	TellEdited()
	// UpdateOpenJobs brings the jobs of every container open now up to date
	// (session.updateJobs), for a change outside any block that a kind's result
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

var _ EditorService = (*editorService)(nil)

// editorService is the EditorService over the containers' services.
type editorService struct {
	documents  *services.DocumentService
	state      services.StateService    // the session's tabs; nil leaves them as they are
	chats      *services.ChatService    // nil leaves chats unopenable
	notebooks  notebook.NotebookService // nil leaves notebooks unopenable
	containers *services.Containers     // nil leaves every container unopenable and, when not open, unread
	nodes      domain.NodeResolver      // nil leaves every other node unopenable
	prompts    PromptList               // what a prompt tab is named from; nil names it for its task
	codec      *block.DocumentCodec
	registry   *block.Registry // the processors of the library, through which every block is read
	services   block.BlockServices
	jobs       *services.JobTracker // not a processor concern; EditorService tracks job spinners directly
	engine     *services.JobEngine
	ai         docFiler // synchronous AI brain; document-lifecycle jobs call it inside their Work
	tier       func() domain.Tier
	debounce   time.Duration
	mu         sync.RWMutex
	sessions   map[string]*heldSession
	// lifecycles takes one step at a time of a uuid's session: its load, its
	// end, the claim of one of its blocks' runs and a survey of its stuck jobs.
	lifecycles uuidLocks
	// blockEvents hears a job's change to a block of the active container; nil
	// hears nothing.
	blockEvents BlockEvents
	events      ContainerEvents   // hears what is told of a stored container; nil hears nothing
	inspection  *InspectionEngine // observed after every op lands on a shadow; nil is a no-op (most tests never wire inspection)
	// active is the container the page declared it shows (SetActiveTab).
	// focused is the document the user is reading right now, and focusListener
	// hears it change. All are volatile run state, guarded by mu like the rest.
	active        string
	focused       string
	focusListener FocusListener
	answered      ChatAnsweredListener
	clipboard     NativeClipboardPort // reads the OS clipboard the webview cannot (#87)
	pendingDrops  PendingDropSource   // the native drop bucket the webview cannot see (#86)
	router        *Router             // what the @ picker searches and where an address opens; nil finds and opens nothing
	spell         *SpellInspector     // the spelling a word is accepted into; nil accepts nothing
	commands      *command.Registry   // the slash commands; nil refuses every command
	commandEvents CommandEvents       // hears a command's steps after its first; nil hears nothing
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
	// namers names each container kind other than a document on demand
	// (SetNamer); a document is named by the editor's own metadata job.
	namers map[domain.ContainerKind]domain.ContainerNamer
	// kinds is the service that owns each container kind: documents for a
	// buffer and a note, chats and notebooks once set.
	kinds map[domain.ContainerKind]services.ContainerService
}

// heldSession is a container's open session and who holds it open: a person,
// from Open to Close, and work, once for each holding call and each claimed run
// that has not settled. The session ends when the last holder lets go
// (editorService.release). Its holders are guarded by editorService.mu.
type heldSession struct {
	uuid   string
	s      session
	person bool
	work   int
}

// take adds a holder, the person or one more piece of work, and reports whether
// it is a new hold: false for a person who holds it already.
func (h *heldSession) take(person bool) bool {
	if !person {
		h.work++
		return true
	}
	if h.person {
		return false
	}
	h.person = true
	return true
}

// let gives up a hold, the person's or one piece of work's, and reports whether
// that leaves the session held by nobody. A person who holds none gives up
// nothing, and ends nothing.
func (h *heldSession) let(person bool) bool {
	switch {
	case !person:
		h.work--
	case h.person:
		h.person = false
	default:
		return false
	}
	return !h.person && h.work == 0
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
// settle (RunJob). A block persisted DISPATCHED that is not among them has no
// run behind it: a quit or a crash stranded it, or its kind described no job.
type runningJobs struct {
	mu   sync.Mutex
	runs map[string]*jobRun
}

// jobRun is one claimed run of the job of block id, and the hold on its
// container it keeps from its claim until its settle has landed.
type jobRun struct {
	id   string
	hold *heldSession
}

// start records that run is claimed.
func (r *runningJobs) start(run *jobRun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.runs == nil {
		r.runs = map[string]*jobRun{}
	}
	r.runs[run.id] = run
}

// of is the claimed run of block id, or nil when none is.
func (r *runningJobs) of(id string) *jobRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.runs[id]
}

// end records that run has settled, or will never run. A later claim of the
// same block is not ended by it.
func (r *runningJobs) end(run *jobRun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.runs[run.id] == run {
		delete(r.runs, run.id)
	}
}

// has reports whether the run of block id is claimed and not yet settled.
func (r *runningJobs) has(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.runs[id] != nil
}

// NewEditorService creates an EditorService backed by the given DocumentService,
// which owns buffers and notes, and keeping the tabs of state's session named as
// their containers are (nil keeps none). Every block is read through its kind's
// processor in registry, and a document is parsed and written by a
// block.DocumentCodec over it; debounce controls the autosave delay (pass 0 to
// use the default 30s).
func NewEditorService(documents *services.DocumentService, state services.StateService, registry *block.Registry, debounce time.Duration) EditorService {
	d := debounce
	if d <= 0 {
		d = block.DefaultAutosaveDebounce
	}
	logger.Info("editor: initialized", "autosave_debounce", d)
	es := &editorService{
		documents: documents,
		state:     state,
		codec:     block.NewDocumentCodec(registry),
		registry:  registry,
		debounce:  d,
		sessions:  make(map[string]*heldSession),
		namers:    make(map[domain.ContainerKind]domain.ContainerNamer),
		kinds: map[domain.ContainerKind]services.ContainerService{
			domain.KindBuffer: documents,
			domain.KindNote:   documents,
		},
	}
	if documents != nil {
		documents.AddLifecycleListener(es)
	}
	return es
}

func (es *editorService) SetChats(c *services.ChatService) {
	es.mu.Lock()
	es.chats = c
	if c == nil {
		delete(es.kinds, domain.ChatKind)
		es.mu.Unlock()
		return
	}
	es.kinds[domain.ChatKind] = c
	es.mu.Unlock()
	c.AddLifecycleListener(es)
}

func (es *editorService) SetNotebooks(n notebook.NotebookService) {
	es.mu.Lock()
	es.notebooks = n
	if n == nil {
		delete(es.kinds, domain.NotebookKind)
		es.mu.Unlock()
		return
	}
	es.kinds[domain.NotebookKind] = n
	es.mu.Unlock()
	n.AddLifecycleListener(es)
}

func (es *editorService) SetContainers(c *services.Containers) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.containers = c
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

func (es *editorService) SetNodes(n domain.NodeResolver) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.nodes = n
}

func (es *editorService) SetBlockEvents(events BlockEvents) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.blockEvents = events
}

func (es *editorService) SetContainerEvents(events ContainerEvents) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.events = events
}

// containerEvents is who hears what is told of a stored container; nil when
// nobody does.
func (es *editorService) containerEvents() ContainerEvents {
	es.mu.RLock()
	defer es.mu.RUnlock()
	return es.events
}

func (es *editorService) ContainerCreated(c domain.Container) { es.tell(c, domain.ChangeMeta, true) }

func (es *editorService) ContentChanged(c domain.Container) {
	if s := es.sessionFor(c.UUID()); s != nil && !s.adopt(es) {
		return
	}
	es.tell(c, domain.ChangeContent, false)
}

func (es *editorService) Saved(c domain.Container) { es.tell(c, domain.ChangeState, false) }

func (es *editorService) MetaChanged(c domain.Container) {
	if s := es.sessionFor(c.UUID()); s != nil {
		s.adopt(es)
	}
	es.tell(c, domain.ChangeMeta, false)
}

func (es *editorService) ContainerMoved(c domain.Container) {
	es.tell(c, domain.ChangeLocation, false)
}

func (es *editorService) ContainerDeleted(uuid string, kind domain.ContainerKind) {
	if events := es.containerEvents(); events != nil {
		events.ContainerDeleted(uuid, kind)
	}
}

// tell tells the container events that change is what changed about c, and
// created whether the write that made c is what was told.
func (es *editorService) tell(c domain.Container, change domain.ContainerChange, created bool) {
	events := es.containerEvents()
	if events == nil {
		return
	}
	events.ContainerUpdated(ContainerUpdated{Container: domain.NewContainerReport(c), Change: change,
		Edited: es.OwesSave(c.UUID()), Created: created})
}

// tellChanged tells the container events that change is what changed about the
// open container uuid, as the store holds it now. A uuid naming no stored
// container tells nothing.
func (es *editorService) tellChanged(uuid string, change domain.ContainerChange) {
	if es.containerEvents() == nil {
		return
	}
	c, err := es.stored(uuid)
	if err != nil {
		if !errors.Is(err, domain.ErrNotContainer) {
			logger.Warn("editor: an open container's save state not told", "uuid", uuid, "err", err.Error())
		}
		return
	}
	es.tell(c, change, false)
}

func (es *editorService) OwesSave(uuid string) bool {
	s := es.sessionFor(uuid)
	return s != nil && s.owesSave()
}

func (es *editorService) TellEdited() {
	es.mu.RLock()
	var owing []string
	for uuid, h := range es.sessions {
		if h.s.owesSave() {
			owing = append(owing, uuid)
		}
	}
	es.mu.RUnlock()
	for _, uuid := range owing {
		es.tellChanged(uuid, domain.ChangeContent)
	}
}

func (es *editorService) SetNamer(kind domain.ContainerKind, namer domain.ContainerNamer) {
	es.mu.Lock()
	defer es.mu.Unlock()
	if namer == nil {
		delete(es.namers, kind)
		return
	}
	es.namers[kind] = namer
}

// serviceOf is the service that owns kind; ErrNoService when the editor holds
// none.
func (es *editorService) serviceOf(kind domain.ContainerKind) (services.ContainerService, error) {
	es.mu.RLock()
	service := es.kinds[kind]
	es.mu.RUnlock()
	if service == nil {
		return nil, fmt.Errorf("%w: %q", ErrNoService, kind)
	}
	return service, nil
}

// serviceOfStored is the service that owns the kind of container uuid as it is
// stored now; a uuid naming no container is domain.ErrNotContainer.
func (es *editorService) serviceOfStored(uuid string) (services.ContainerService, error) {
	container, err := es.stored(uuid)
	if err != nil {
		return nil, err
	}
	return es.serviceOf(container.Kind())
}

func (es *editorService) SetChatAnsweredListener(l ChatAnsweredListener) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.answered = l
}

func (es *editorService) SetInspectionEngine(e *InspectionEngine) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.inspection = e
}

func (es *editorService) SetFocusListener(l FocusListener) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.focusListener = l
}

// SetFocusedDocument records that the user is now reading uuid, and tells
// whoever is listening. Re-stating the document already focused says nothing.
//
// This is VOLATILE: it is where the eyes are in THIS run, not domain.Session's
// persisted last-active tab, which survives a restart and answers a different
// question ("what should open"). A tab activated in place of the focused one,
// and the focused one's tab closing, clear it.
func (es *editorService) SetFocusedDocument(uuid string) {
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
func (es *editorService) clearFocus(uuid string) {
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

func (es *editorService) SetActiveTab(uuid string) {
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
// heard as BlockChanged when uuid is the active container.
func (es *editorService) tellJob(uuid string, holder domain.SieveBlock) {
	es.inspect(uuid, holder.ID)
	es.mu.RLock()
	events := es.blockEvents
	es.mu.RUnlock()
	if events == nil || uuid != es.ActiveContainer() {
		return
	}
	events.BlockChanged(BlockChanged{UUID: uuid, Block: block.FrontendBlock{ID: holder.ID, Kind: holder.Kind, Attrs: holder.Attrs, Aliases: holder.Aliases}})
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

// ContainerName is what the container open under uuid is called, "" for a node
// that is no container; false when nothing is open there.
func (es *editorService) ContainerName(uuid string) (string, bool) {
	s := es.sessionFor(uuid)
	if s == nil {
		return "", false
	}
	return s.name(es), true
}

// dispatchedStuckThreshold is how old a DISPATCHED block must be before it is
// assumed stuck (server crash, OOM) and reset to PENDING on reconnect.
const dispatchedStuckThreshold = 10 * time.Minute

// ErrHeld is a container a person already holds open: a second Open of it is
// refused.
var ErrHeld = errors.New("already held open")

func (es *editorService) Open(uuid string) error {
	h, took, err := es.hold(uuid, true)
	if err != nil {
		return err
	}
	if !took {
		return fmt.Errorf("open %s: %w", uuid, ErrHeld)
	}
	h.s.updateJobs(es)
	return nil
}

// held reports whether a person holds the session of uuid.
func (es *editorService) held(uuid string) bool {
	es.mu.RLock()
	defer es.mu.RUnlock()
	h := es.sessions[uuid]
	return h != nil && h.person
}

// hold takes a hold on the session of container uuid, a person's or work's, and
// reports whether it is a new one: false only for a person who holds it
// already. When nobody holds the session it is loaded (load). Loading and
// ending a uuid take turns (lifecycles): a hold that arrives while the session
// loads waits and shares it, and one that arrives while it ends waits until its
// save has landed and loads what was saved.
func (es *editorService) hold(uuid string, person bool) (*heldSession, bool, error) {
	if h, took := es.join(uuid, person); h != nil {
		return h, took, nil
	}
	defer es.lifecycles.lock(uuid)()
	if h, took := es.join(uuid, person); h != nil {
		return h, took, nil
	}
	s, err := es.load(uuid)
	if err != nil {
		return nil, false, err
	}
	h := &heldSession{uuid: uuid, s: s}
	es.mu.Lock()
	h.take(person)
	es.sessions[uuid] = h
	es.mu.Unlock()
	// A session that opens owing a save, its write on opening having failed,
	// says so now that asking finds it.
	if s.owesSave() {
		es.tellChanged(uuid, domain.ChangeContent)
	}
	return h, true, nil
}

// join takes a hold on the open session of uuid, as hold does, and is nil when
// none is open.
func (es *editorService) join(uuid string, person bool) (*heldSession, bool) {
	es.mu.Lock()
	defer es.mu.Unlock()
	h := es.sessions[uuid]
	if h == nil {
		return nil, false
	}
	return h, h.take(person)
}

// release gives up a hold on h that hold took. The last holder to let go ends
// the session: it is removed and closed, saving as its kind saves on close
// (session.close). A hold let go on a session that has ended since, by
// Stop or end, ends nothing, nor a session opened under its uuid since.
func (es *editorService) release(h *heldSession, person bool) {
	defer es.lifecycles.lock(h.uuid)()
	es.mu.Lock()
	ends := h.let(person) && es.sessions[h.uuid] == h
	if ends {
		delete(es.sessions, h.uuid)
	}
	es.mu.Unlock()
	if ends {
		logger.Info("editor: close", "uuid", h.uuid)
		h.s.close(es, "close")
	}
}

// end ends the session of uuid whoever holds it: it is removed and closed,
// reason naming the save in the log. A hold on it let go later ends nothing.
func (es *editorService) end(uuid, reason string) {
	defer es.lifecycles.lock(uuid)()
	es.mu.Lock()
	h := es.sessions[uuid]
	delete(es.sessions, uuid)
	es.mu.Unlock()
	if h != nil {
		logger.Info("editor: close", "uuid", uuid, "source", reason)
		h.s.close(es, reason)
	}
}

// load is the session uuid opens as: the container services.Containers says
// uuid names, opened as its kind, and failing that the node the resolver
// resolves it to; a uuid the resolver claims opens as its node without a store
// being asked. The caller holds uuid's lifecycles lock.
func (es *editorService) load(uuid string) (session, error) {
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
		return es.openDocument(uuid, c)
	case *domain.Chat:
		return es.openChat(uuid, c)
	case *domain.Notebook:
		return es.openNotebook(uuid, c)
	}
	return es.openNode(uuid, fmt.Errorf("%w: %s is a %s", domain.ErrNotContainer, uuid, container.Kind()))
}

// openDocument is the session doc opens as under uuid for editing: a shadow over
// its body. A shadow that would write other bytes than the store holds, because
// an identity migration upgraded its block ids on load or because the body does
// not read back as it was written, is written at once.
func (es *editorService) openDocument(uuid string, doc domain.Document) (session, error) {
	// Declare shadow before the closure so the closure can capture the variable.
	var shadow *block.ShadowDocument
	shadow = block.NewShadow(uuid, string(doc.Body()), es.codec, es.debounce, func() {
		_ = es.flushShadow(shadow, "debounce")
	})
	shadow.StoredAs(doc.Meta().ContentHash())
	shadow.SetOnOwedChanged(func() { es.tellChanged(uuid, domain.ChangeContent) })

	// A document whose block ids were just upgraded owes disk a rewrite NOW, not
	// whenever the autosave next fires: until it lands, a reopen would mint
	// different ids, so any address taken from this document — including a block
	// id captured by a dispatched job — would stop resolving. Any other
	// difference from the stored bytes is written with it, so that a document
	// nobody has edited opens owing nothing.
	if shadow.MigratedOnLoad() || shadow.OwesSave() {
		if err := es.flushShadow(shadow, "open"); err != nil {
			logger.Warn("editor: a document read differently from how it is stored failed to persist", "uuid", uuid, "err", err)
		}
	}

	logger.Info("editor: open", "uuid", uuid, "body_bytes", len(doc.Body()))
	es.mu.RLock()
	abilities := es.aiAbilities(doc.AIAbilities())
	es.mu.RUnlock()
	return documentSession{shadow: shadow, abilities: abilities}, nil
}

// openChat is the session chat opens as under uuid for asking: a shadow over its
// exchanges, which a load-time migration that changed them saves at once.
func (es *editorService) openChat(uuid string, chat *domain.Chat) (session, error) {
	es.mu.RLock()
	chats := es.chats
	es.mu.RUnlock()
	if chats == nil {
		return nil, fmt.Errorf("editor: %s is a chat and no chat service is registered", uuid)
	}
	shadow := block.NewShadowChat(uuid, chat.Exchanges(), es.registry)
	if shadow.MigratedOnLoad() {
		if err := es.saveChat(shadow, "load-migration"); err != nil {
			logger.Warn("editor: chat migration failed to persist", "uuid", uuid, "err", err)
		}
	}
	logger.Info("editor: open chat", "uuid", uuid, "exchanges", len(chat.Exchanges()))
	return chatSession{shadow: shadow}, nil
}

// openNotebook is the session nb opens as under uuid for reading: a shadow over
// its pages, which stores at once what a load-time migration changed in them.
func (es *editorService) openNotebook(uuid string, nb *domain.Notebook) (session, error) {
	es.mu.RLock()
	notebooks := es.notebooks
	abilities := es.aiAbilities(nb.AIAbilities())
	es.mu.RUnlock()
	if notebooks == nil {
		return nil, fmt.Errorf("editor: %s is a notebook and no notebook service is registered", uuid)
	}
	s := notebookSession{shadow: block.NewShadowNotebook(nb, es.registry), abilities: abilities, reloading: &sync.Mutex{}}
	if err := s.save(es, "load-migration"); err != nil {
		logger.Warn("editor: notebook migration failed to persist", "uuid", uuid, "err", err)
	}
	logger.Info("editor: open notebook", "uuid", uuid, "pages", len(nb.Pages()))
	return s, nil
}

// openNode is the session uuid opens as when it names the node the resolver
// resolves it to. notDocument is what a uuid that resolves to nothing answers.
func (es *editorService) openNode(uuid string, notDocument error) (session, error) {
	node, err := es.resolveNode(uuid)
	if errors.Is(err, domain.ErrNodeNotFound) {
		return nil, notDocument
	}
	if err != nil {
		return nil, err
	}
	logger.Info("editor: open node", "uuid", uuid, "kind", node.Kind)
	return &nodeSession{blk: node.Block(), registry: es.registry}, nil
}

// claimed reports whether the resolver claims uuid (domain.NodeClaimer): a node no
// store holds, which opens as a node without a store being asked for it.
func (es *editorService) claimed(uuid string) bool {
	es.mu.RLock()
	claimer, ok := es.nodes.(domain.NodeClaimer)
	es.mu.RUnlock()
	return ok && claimer.Claims(domain.NewContainerAddress(uuid))
}

// resolveNode is the node uuid names at container grain; domain.ErrNodeNotFound
// when there is no resolver or it holds nothing there.
func (es *editorService) resolveNode(uuid string) (domain.NodeDescriptor, error) {
	es.mu.RLock()
	nodes := es.nodes
	es.mu.RUnlock()
	if nodes == nil {
		return domain.NodeDescriptor{}, fmt.Errorf("%w: %s", domain.ErrNodeNotFound, uuid)
	}
	return nodes.Resolve(domain.NewContainerAddress(uuid))
}

// sessionFor returns uuid's open session, or nil.
func (es *editorService) sessionFor(uuid string) session {
	es.mu.RLock()
	defer es.mu.RUnlock()
	if h := es.sessions[uuid]; h != nil {
		return h.s
	}
	return nil
}

// documentOf returns uuid's open document. Nothing open is ErrNotOpen; any
// other container is ErrNotDocument.
func (es *editorService) documentOf(uuid string) (*block.ShadowDocument, error) {
	s := es.sessionFor(uuid)
	if s == nil {
		return nil, fmt.Errorf("%w for uuid %q", ErrNotOpen, uuid)
	}
	return s.document()
}

// jobsOf returns uuid's open session and what its blocks' jobs run against.
// Nothing open is ErrNotOpen; a session that holds no jobs answers its own error.
func (es *editorService) jobsOf(uuid string) (session, block.JobHolder, error) {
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
func (es *editorService) shadowFor(uuid string) *block.ShadowDocument {
	shadow, _ := es.documentOf(uuid)
	return shadow
}

// FrontendBlocks projects the OPEN session's blocks into the wire shape the
// WYSIWYG load renders from — the load-through-shadow path, so the client sees
// the shadow's minted handles (real data-id) and identity is shared. A
// notebook's are its pages. Returns false when the uuid has no open session.
func (es *editorService) FrontendBlocks(uuid string) ([]block.FrontendBlock, bool) {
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

func (es *editorService) ContainerKind(uuid string) (string, bool) {
	s := es.sessionFor(uuid)
	if s == nil {
		return "", false
	}
	return s.containerKind(es), true
}

// ContainerMeta is the .meta of the container open under uuid
// (domain.Container.Meta), the store's own keys included, as a copy: a
// notebook's as its session last adopted it, a document's and a chat's as
// stored now. It is nil when nothing is open there, when what is open is a node
// and no container, and when the container no longer loads.
func (es *editorService) ContainerMeta(uuid string) map[string]string {
	s := es.sessionFor(uuid)
	if s == nil {
		return nil
	}
	return s.meta(es)
}

// ContainerVersion is the store's version of the container open under uuid, and
// false when its session keeps none (a chat's, a node's) or nothing is open
// there.
func (es *editorService) ContainerVersion(uuid string) (int, bool) {
	s := es.sessionFor(uuid)
	if s == nil {
		return 0, false
	}
	return s.version(es)
}

func (es *editorService) Traits(uuid string) (traits domain.ContainerTraits, ok bool) {
	if s := es.sessionFor(uuid); s != nil {
		return s.traits(), true
	}
	return domain.ContainerTraits{}, false
}

func (es *editorService) Blocks(uuid string) ([]domain.SieveBlock, error) {
	if s := es.sessionFor(uuid); s != nil {
		return s.blocks(), nil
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
	if n, ok := es.sessionFor(uuid).(notebookSession); ok {
		return n.shadow.HeldAssets()
	}
	c, err := es.stored(uuid)
	if err != nil {
		return nil
	}
	if nb, ok := c.(*domain.Notebook); ok {
		return nb.HeldAssets()
	}
	return nil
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

// updateJobs brings the jobs of container uuid up to date (JobHolder.UpdateJobs:
// stuck blocks made PENDING again, blocks out of date armed, each as uuid's
// container allows) and dispatches every block it finds due, in order
// (DispatchJobIfNeeded), which tells the client of each as the top-level block
// that is it or holds it. A block is stuck once DISPATCHED longer ago than
// threshold with no run this process is running. The survey takes its turn with
// the claims of uuid's runs (lifecycles), so a block a claim has marked
// DISPATCHED is never seen before its run is recorded.
func (es *editorService) updateJobs(uuid string, jobs block.JobHolder, threshold time.Duration) {
	unlock := es.lifecycles.lock(uuid)
	due := jobs.UpdateJobs(threshold, es.runs.has)
	unlock()
	for _, id := range due {
		logger.Info("editor: dispatching a job found due", "uuid", uuid, "block", id)
		es.DispatchJobIfNeeded(uuid, id)
	}
}

func (es *editorService) RecoverJobs(uuid string) {
	if err := es.holding(uuid, func(s session, _ block.JobHolder) {
		s.updateJobs(es)
	}); err != nil {
		logger.Warn("editor: recovering a container's jobs", "uuid", uuid, "err", err)
	}
}

func (es *editorService) UpdateOpenJobs() {
	es.mu.RLock()
	uuids := slices.Collect(maps.Keys(es.sessions))
	es.mu.RUnlock()
	for _, uuid := range uuids {
		h, _ := es.join(uuid, false)
		if h == nil {
			continue
		}
		h.s.updateJobs(es)
		es.release(h, false)
	}
}

// holding runs fn with the session of container uuid and what its jobs run
// against, holding the session as work while fn runs (hold): the open session,
// or one loaded for it. A container that will not open, or whose session holds
// no jobs, is the error, and fn does not run.
func (es *editorService) holding(uuid string, fn func(s session, jobs block.JobHolder)) error {
	h, _, err := es.hold(uuid, false)
	if err != nil {
		return err
	}
	defer es.release(h, false)
	jobs, err := h.s.jobs()
	if err != nil {
		return err
	}
	fn(h.s, jobs)
	return nil
}

// Close gives up the person's hold on the session of uuid (release), and with
// it the client's view: its inspection queue is dropped and it is no longer the
// focused document. The session ends when no work holds it either: a
// document's shadow is flushed, a chat is saved, a notebook stores what its
// pages' jobs wrote, a node writes nothing.
func (es *editorService) Close(uuid string) {
	es.mu.RLock()
	h := es.sessions[uuid]
	es.mu.RUnlock()
	if h != nil {
		es.release(h, true)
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
	// goroutine may have queued uuid as its session ended.
	if inspection != nil {
		inspection.closeDocument(uuid)
	}
	if notebooks != nil {
		notebooks.ReleaseInk(uuid)
	}
	es.clearFocus(uuid)
}

func (es *editorService) NewContainer(kind domain.ContainerKind) (domain.Container, error) {
	service, err := es.serviceOf(kind)
	if err != nil {
		return nil, err
	}
	return service.New(kind)
}

func (es *editorService) Rename(uuid, name string) (domain.Container, error) {
	service, err := es.serviceOfStored(uuid)
	if err != nil {
		return nil, err
	}
	renamed, err := service.Rename(uuid, name)
	if err != nil {
		return nil, err
	}
	es.mu.RLock()
	namer, state := es.namers[renamed.Kind()], es.state
	es.mu.RUnlock()
	if chats, ok := namer.(*ChatNamer); ok && strings.TrimSpace(name) == "" {
		chats.handedBack(uuid)
	}
	if called := renamed.Name(); state != nil && called != "" {
		if _, err := state.RenameTabs(uuid, called); err != nil {
			logger.Error("editor: could not rename a renamed container's tabs", "uuid", uuid, "err", err)
		}
	}
	return renamed, nil
}

func (es *editorService) Delete(uuid string) error {
	service, err := es.serviceOfStored(uuid)
	if err != nil {
		return err
	}
	unlock := es.lifecycles.lock(uuid)
	es.mu.RLock()
	h := es.sessions[uuid]
	es.mu.RUnlock()
	remove := func() error { return service.Delete(uuid) }
	if h == nil {
		err = remove()
	} else if err = h.s.remove(remove); err == nil {
		es.mu.Lock()
		if es.sessions[uuid] == h {
			delete(es.sessions, uuid)
		}
		es.mu.Unlock()
		logger.Info("editor: close", "uuid", uuid, "source", "delete")
	}
	unlock()
	if err != nil {
		return err
	}
	es.forget(uuid)
	return nil
}

func (es *editorService) SetUserIntent(uuid, intent string) (domain.Container, error) {
	container, err := es.stored(uuid)
	if err != nil {
		return nil, err
	}
	if !container.Kind().IsDocument() {
		return nil, fmt.Errorf("%w: %s is a %s", domain.ErrNotADocument, uuid, container.Kind())
	}
	return es.documents.SetUserIntent(uuid, intent)
}

func (es *editorService) UpdateMarkdown(uuid, markdown string) error {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return fmt.Errorf("doc-update: %w", err)
	}
	shadow.SetMarkdown(markdown)
	return nil
}

func (es *editorService) ApplyOp(uuid string, op block.BlockOp) (Changes, error) {
	switch op.Type {
	case "create-block":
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
	case "update-block":
		return es.applyBlockUpdate(uuid, op)
	case "replace-block":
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
	case "delete-block":
		es.inspect(uuid, op.BlockID)
		return Changes{{Kind: ChangeRemoved, ID: op.BlockID}}, nil
	case "set-order", "move", "reorder":
		return Changes{{Kind: ChangeOrder, Order: shadow.BlockIDs()}}, nil
	case "create-block":
		if blk, ok := shadow.SnapshotBlock(op.BlockID); ok {
			c := es.change(uuid, ChangeInserted, blk)
			c.Index = shadow.IndexOfBlock(op.BlockID)
			return Changes{c}, nil
		}
	}
	return nil, nil
}

// UpdateBlock merges attrs into the named block, creating it if needed.
// kind is only used when creating a new block entry.
func (es *editorService) UpdateBlock(uuid string, blk domain.SieveBlock) error {
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return fmt.Errorf("block-update %s: %w", blk.ID, err)
	}
	shadow.MergeBlock(blk)
	return nil
}

func (es *editorService) ReplaceText(uuid string, edit domain.TextEdit) (Change, error) {
	return es.ReplaceTextBatch(uuid, edit.BlockID, []domain.TextEdit{edit})
}

// StaleText refuses a text edit whose anchor no longer names the text it was
// read against; the block is as it was. It marshals as the page reads a
// refusal's cause.
type StaleText struct {
	// Reason is always "stale".
	Reason string `json:"reason"`
	// BlockID is the block the edit named.
	BlockID string `json:"blockId"`
	err     error
}

func (e *StaleText) Error() string { return e.err.Error() }

// Unwrap is the refusal underneath, which wraps block.ErrTextStale.
func (e *StaleText) Unwrap() error { return e.err }

func (es *editorService) ReplaceTextBatch(uuid, blockID string, edits []domain.TextEdit) (Change, error) {
	if len(edits) == 0 {
		return Change{}, fmt.Errorf("text-replace: no edits for block %q", blockID)
	}
	shadow, err := es.documentOf(uuid)
	if err != nil {
		return Change{}, fmt.Errorf("text-replace: %w", err)
	}
	var target *block.TextPlace
	for _, place := range shadow.TextPlaces() {
		if place.ID == blockID {
			target = &place
			break
		}
	}
	if target == nil {
		return Change{}, fmt.Errorf("text-replace: no block %q bearing text in document %q", blockID, uuid)
	}
	if !target.Writable {
		return Change{}, fmt.Errorf("text-replace: the text of block %q cannot be written", blockID)
	}
	// A child is written through the top-level block holding it, whose kind's
	// UpdateText hands each edit down to the child it names.
	blk, found := shadow.SnapshotBlock(target.Root)
	if !found {
		return Change{}, fmt.Errorf("text-replace: no block %q in document %q", target.Root, uuid)
	}
	updater, _ := es.registry.TextUpdaterFor(blk.Kind)
	if err := es.updateText(updater, &blk, edits); err != nil {
		if errors.Is(err, block.ErrTextStale) {
			return Change{}, &StaleText{Reason: "stale", BlockID: blockID, err: err}
		}
		return Change{}, err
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
	if err != nil {
		return Change{}, err
	}
	if !present {
		return Change{}, fmt.Errorf("text-replace: block %q went while it was written", blk.ID)
	}
	es.DispatchJobIfNeeded(uuid, merged.ID)
	if now, ok := shadow.SnapshotBlock(merged.ID); ok {
		merged = now
	}
	c := es.change(uuid, ChangeReplaced, merged)
	c.Replaces = merged.ID
	return c, nil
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

func (es *editorService) ExportAs(uuid, format string) (string, error) {
	if format == "" {
		format = block.ExportFormatMarkdown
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
	es.updateTab(uuid, func(t *domain.Tab) { t.Mode = "markdown" })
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
	es.updateTab(uuid, func(t *domain.Tab) { t.Mode = "wysiwyg" })
	return es.Load(uuid)
}

func (es *editorService) Flush(uuid string) error {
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

func (es *editorService) flushShadow(shadow *block.ShadowDocument, source string) error {
	// Serialize whole-document writes per shadow: concurrent flushes (a background
	// job / the debounce timer / Close) otherwise race the store's shared buffer.
	// The slow disk I/O runs under flushMu only — the brief tree snapshot
	// (ContentForSave) takes the shadow's mu, so editing is not blocked by saves.
	return shadow.WithFlushLock(func() error {
		ticket := shadow.BeginSave()
		merged := ticket.Content
		// A save that writes nothing leaves the shadow owing what it owed. Nobody
		// was told otherwise unless they asked while it was being written.
		unwritten := func() {
			if shadow.SaveNotWritten(ticket) {
				es.tellChanged(shadow.UUID, domain.ChangeContent)
			}
		}
		doc, err := es.documents.LoadByUUID(shadow.UUID)
		if err != nil {
			unwritten()
			logger.Warn("editor: flush load failed", "uuid", shadow.UUID, "source", source, "err", err)
			return err
		}
		// DATA-LOSS GUARD: never overwrite a non-empty document with empty content.
		// Empty `merged` here means a failed serialize (deriveMarkdown returns "" on a
		// codec error) or a transient empty markdown-mode buffer — NOT a user genuinely
		// clearing the doc through the tree. Refuse the save so the on-disk content
		// survives; the next good flush persists normally.
		if strings.TrimSpace(merged) == "" && strings.TrimSpace(string(doc.Body())) != "" {
			unwritten()
			logger.Warn("editor: REFUSED empty overwrite of non-empty doc (failed serialize/roundtrip)", "uuid", shadow.UUID, "source", source)
			return nil
		}
		was := doc.Meta().Version()
		doc.SetBody([]byte(merged))
		saved, err := es.documents.Save(doc)
		if err != nil {
			unwritten()
			logger.Warn("editor: flush save failed", "uuid", shadow.UUID, "source", source, "err", err)
			return err
		}
		// DocumentService tells a save that moved the version. One the store
		// found nothing to write for is told here, when it settles what was owed.
		if shadow.SaveWritten(ticket, saved.Meta().ContentHash()) && saved.Meta().Version() == was {
			es.tellChanged(shadow.UUID, domain.ChangeState)
		}
		logger.Info("editor: saved", "uuid", shadow.UUID, "source", source, "bytes", len(merged), "version", saved.Meta().Version())
		return nil
	})
}

// saveChat writes shadow's exchanges as the chat's whole list, starting from the
// chat as the store holds it now; ChatService tells the save.
// Saves of one chat never interleave. A list holding fewer exchanges than the
// store is refused: a chat only grows, so writing it would lose exchanges.
func (es *editorService) saveChat(shadow *block.ShadowChat, reason string) error {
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
		chat.SetExchanges(exchanges)
		saved, err := chats.Save(chat)
		if err != nil {
			logger.Warn("editor: chat save failed", "uuid", shadow.UUID, "source", reason, "err", err)
			return err
		}
		logger.Info("editor: saved chat", "uuid", shadow.UUID, "source", reason, "exchanges", len(exchanges), "version", saved.Version())
		return nil
	})
}

// notifyChatAnswered tells the answered listener, when one is registered, that a
// job in chat uuid ended.
func (es *editorService) notifyChatAnswered(uuid string) {
	es.mu.RLock()
	l := es.answered
	es.mu.RUnlock()
	if l != nil {
		l.ChatAnswered(uuid)
	}
}

func (es *editorService) Refresh(uuid string) error {
	s := es.sessionFor(uuid)
	if s == nil {
		return nil
	}
	return s.reload(es)
}

func (es *editorService) Start() error {
	if es.state == nil {
		return nil
	}
	for _, tab := range es.state.LoadSession().Tabs {
		if tab.ContainerKind() == domain.TabKindPrompt || es.held(tab.ID) {
			continue
		}
		if err := es.Open(tab.ID); err != nil {
			logger.Warn("editor: a restored tab's container did not open", "uuid", tab.ID, "err", err)
		}
	}
	return nil
}

func (es *editorService) Stop() {
	es.mu.RLock()
	uuids := make([]string, 0, len(es.sessions))
	for uuid := range es.sessions {
		uuids = append(uuids, uuid)
	}
	es.mu.RUnlock()
	logger.Info("editor: stop", "count", len(uuids))
	for _, uuid := range uuids {
		es.end(uuid, "stop")
		es.forget(uuid)
	}
	// A session ended above has its shadow closed, so a job finishing now cannot
	// re-arm a timer; its flush is waited for here.
	es.jobsWG.Wait()
}

func (es *editorService) SetJobs(j *services.JobTracker) {
	es.jobs = j
}

func (es *editorService) SetEngine(e *services.JobEngine) { es.engine = e }

func (es *editorService) SetAI(a *ai.AIService) { es.ai = a }

func (es *editorService) SetTier(tier func() domain.Tier) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.tier = tier
}

// aiAbilities are words, ability words, each true, while an AI is configured;
// nil otherwise. es.mu is held.
func (es *editorService) aiAbilities(words []string) map[string]bool {
	if es.tier == nil || es.tier() == domain.TierDumb {
		return nil
	}
	out := map[string]bool{}
	for _, word := range words {
		out[word] = true
	}
	return out
}

// AIAbilities are what an AI can do with the notebook or document open under
// uuid, fixed when it opened: its ability words (domain.Notebook.AIAbilities,
// domain.Document.AIAbilities) while an AI was configured then; nil otherwise,
// and for anything else open there.
func (es *editorService) AIAbilities(uuid string) map[string]bool {
	switch s := es.sessionFor(uuid).(type) {
	case notebookSession:
		return s.abilities
	case documentSession:
		return s.abilities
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
		Meta:     domain.JobInfo{JobID: jobPrefix + id, Label: label, DocID: id, SpinTab: spinTab},
		Work:     func() (any, error) { return es.ai.EvaluateAndFileDoc(id, fileAfter, allowDiscard) },
		OnError: func(err error) {
			logger.Warn("editor: document filing failed", "job", jobPrefix+id, "uuid", id, "err", err)
		},
	})
}

// neverFiled reports whether id names a container that is never filed: one open as
// anything but a document, or a stored container that is not a document.
func (es *editorService) neverFiled(id string) bool {
	if s := es.sessionFor(id); s != nil {
		_, err := s.document()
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

// CloseAllAndFile evaluates + files every closing document on the ai worker pool.
// Replaces AIService.EvaluateOnClose/runCloseFiling for the "Close All Tabs" path:
// the local semaphore folds into the engine's ai pool. Every UNFILED closing doc
// is still evaluated on close (the close-files-nothing regression stays fixed);
// already-filed notes are skipped — re-filing a Note on close is wasted AI work.
func (es *editorService) CloseAllAndFile(ids []string) {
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

func (es *editorService) NameNow(ctx context.Context, uuid string) error {
	container, err := es.stored(uuid)
	if err != nil {
		return refusedNaming{err: err, words: "This is not something Sieve can name."}
	}
	kind := container.Kind()
	if kind.IsDocument() {
		es.UpdateMetadata(uuid)
		return nil
	}
	es.mu.RLock()
	namer := es.namers[kind]
	es.mu.RUnlock()
	if namer == nil {
		return refusedNaming{err: fmt.Errorf("%w: %s", ErrNoNamer, kind), words: "Nothing names a " + string(kind) + " now."}
	}
	if err := namer.NameNow(ctx, uuid); err != nil {
		return refusedNaming{err: err, words: namer.Refusal(err)}
	}
	return nil
}

func (es *editorService) Refusal(err error) string {
	var refused refusedNaming
	if errors.As(err, &refused) {
		return refused.words
	}
	return "This could not be named: " + err.Error()
}

// refusedNaming is an error NameNow returns: err, said in words a person can be
// shown.
type refusedNaming struct {
	err   error
	words string
}

func (e refusedNaming) Error() string { return e.words }
func (e refusedNaming) Unwrap() error { return e.err }

// submitBlockJob turns a block ProcessorJob into a JobDescriptor and submits it
// to the communal engine, guaranteeing Apply-before-finish and finish-once. The
// wrap lives here because Apply and onDone (the attr-diff/shadow merge) operate
// on EditorService-owned data. onDone is the caller's finish closure.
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
		Work:     job.Work,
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

func (es *editorService) SetServices(svc block.BlockServices) {
	es.services = svc
}

func (es *editorService) CreateBlock(uuid, kind string, overrides map[string]interface{}, index int) (id string, rawYaml string, err error) {
	c, err := es.createBlock(uuid, kind, ident.New(), overrides, nil, index)
	if err != nil {
		return "", "", err
	}
	rawYaml, err = c.rawYaml()
	return c.Block.ID, rawYaml, err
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
// blockID at index, dispatches its job and the job of every block it holds that
// is left PENDING (dispatchHeld), and returns the block as it then stands,
// inserted at the index it landed at. aliases carries the block's lineage when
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
	if err = shadow.ApplyOp(block.BlockOp{Type: "create-block", BlockID: blockID, Kind: kind, Attrs: attrs, Aliases: aliases, Index: index}); err != nil {
		return Change{}, err
	}
	es.dispatchHeld(uuid, blockID)
	created, ok := shadow.SnapshotBlock(blockID)
	if !ok {
		return Change{}, fmt.Errorf("create-block: block %q went before it was returned", blockID)
	}
	c := es.change(uuid, ChangeInserted, created)
	c.Index = shadow.IndexOfBlock(blockID)
	return c, nil
}

func (es *editorService) PasteSlice(uuid string, anchor block.Anchor, slice [][]block.ContentEntry) (Changes, error) {
	return es.pasteSlice(uuid, slice, es.ResolveAnchor(uuid, anchor))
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

// NewDocument creates an untitled note, as a new note is created, called name
// when name is not empty, holding a copy of blocks in their order, and answers
// its uuid. Each block is placed as a paste of it copied out of container source
// is: its kind's processor builds the copy from the block's own view, so every
// block and element id is minted afresh and whatever the block holds of source is
// the new document's own — an asset copied, or drawn again by the copy's own job.
// A block no kind builds is left out. The new document is written to disk while
// it is held as work; no tab is opened for it, and a job a copy dispatched holds
// it until it settles. Nothing in source is changed and nothing links the two.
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
	h, _, err := es.hold(uuid, false)
	if err != nil {
		return "", fmt.Errorf("new document %s: %w", uuid, err)
	}
	defer es.release(h, false)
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

func (es *editorService) NewDocumentFromTranscript(uuid, pageID string) (string, error) {
	es.mu.RLock()
	notebooks := es.notebooks
	es.mu.RUnlock()
	if notebooks == nil || notebooks.Transcripts() == nil {
		return "", errors.New("transcripts are unavailable")
	}
	page, err := link.ParseID(pageID)
	if err != nil {
		return "", fmt.Errorf("%w: page %q: %v", notebook.ErrNoSuchPage, pageID, err)
	}
	name, blocks, err := notebooks.Transcripts().Copy(uuid, page)
	if err != nil {
		return "", err
	}
	return es.NewDocument(name, uuid, blocks)
}

func (es *editorService) SetFeature(uuid, feature string, enabled bool, parameters map[string]any) (Changes, error) {
	es.mu.RLock()
	inspection := es.inspection
	es.mu.RUnlock()
	if inspection == nil {
		return nil, fmt.Errorf("feature %q: %w", feature, ErrUnknownFeature)
	}
	return inspection.SetDocumentFeature(uuid, feature, enabled, parameters)
}

func (es *editorService) SetWorkspaceFeature(feature string, enabled bool, parameters map[string]any) error {
	es.mu.RLock()
	inspection, state := es.inspection, es.state
	es.mu.RUnlock()
	if feature == domain.FeatureSpellCheck && state != nil {
		if _, err := state.UpdateSettings(func(settings *domain.Settings) {
			*settings = settings.WithSpellcheck(enabled)
		}); err != nil {
			return fmt.Errorf("keeping the spellcheck setting: %w", err)
		}
	}
	if inspection == nil {
		return fmt.Errorf("feature %q: %w", feature, ErrUnknownFeature)
	}
	return inspection.SetWorkspaceFeature(feature, enabled, parameters)
}

func (es *editorService) SetSpell(spell *SpellInspector) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.spell = spell
}

func (es *editorService) IgnoreWord(word string) {
	es.mu.RLock()
	spell := es.spell
	es.mu.RUnlock()
	if spell != nil {
		spell.Ignore(word)
	}
}

func (es *editorService) LearnWord(word string) {
	es.mu.RLock()
	spell := es.spell
	es.mu.RUnlock()
	if spell != nil {
		spell.Learn(word)
	}
}

func (es *editorService) SetRouter(r *Router) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.router = r
}

func (es *editorService) Mentions(q string) []domain.Candidate {
	es.mu.RLock()
	router := es.router
	es.mu.RUnlock()
	candidates := []domain.Candidate{}
	if router == nil || strings.TrimSpace(q) == "" {
		return candidates
	}
	return append(candidates, router.Search(domain.SearchCriteria{
		Terms:       q,
		Fields:      domain.SearchFields{domain.SearchName},
		DurableOnly: true,
	})...)
}

func (es *editorService) Resolve(uri string) (domain.OpenTarget, error) {
	es.mu.RLock()
	router := es.router
	es.mu.RUnlock()
	if router == nil {
		return domain.OpenTarget{}, errors.New("address resolution is unavailable")
	}
	return router.Target(uri)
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
		// smart a link keeps — its title — as ordinary content (#67); everything else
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
	return Pasted{Result: block.PasteBlock(matchKind, blockID, raw), Changes: Changes{c}}
}

func (es *editorService) DetectExtractions(uuid, sourceKind string, entries []block.ContentEntry) []block.SupportedActions {
	return es.registry.DetectExtractions(sourceKind, es.registry.MaterialiseEntries(uuid, entries))
}

func (es *editorService) Extract(uuid, kind string, entries []block.ContentEntry, action block.Action, sourceID string) (Changes, error) {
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
	es.dispatchHeld(uuid, sourceID)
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
	es.DispatchJobIfNeeded(uuid, op.BlockID)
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
	es.dispatchHeld(uuid, op.BlockID)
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
	claimed, ok := es.claimJob(uuid, blockID)
	if !ok {
		return
	}
	// Track the goroutine so a retiring service / a WaitForJobs caller can block
	// until the job (and the flush its completion writes) has fully finished.
	es.jobsWG.Add(1)
	es.outstanding.Add(1)
	go func() {
		defer es.jobsWG.Done()
		defer es.outstanding.Done()
		es.RunJob(context.Background(), uuid, claimed)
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
// the listener of every block the claim changed (session.claimed), as the
// top-level block that is it or holds it, saves, and returns the id of the
// block whose job is to run. That is blockID, except in a chat, where the claim
// may fold the exchanges queued after it into its run and the run is the
// batch's last. It returns false when there is nothing to run: the container
// holds no jobs, the block is not PENDING, its kind refuses its job now
// (block.Registry.AdmitJob), which leaves it PENDING, or a chat refuses it
// while another exchange is being answered.
func (es *editorService) claimJob(uuid, blockID string) (string, bool) {
	h, _, err := es.hold(uuid, false)
	if err != nil {
		return "", false
	}
	run := es.claimRun(h, blockID)
	if run == nil {
		es.release(h, false)
		return "", false
	}
	jobs, _ := h.s.jobs()
	for _, id := range h.s.claimed(run.id) {
		if holder, ok := jobs.SnapshotHolder(id); ok {
			es.tellJob(uuid, holder)
		}
	}
	_ = h.s.save(es, "explicit")
	return run.id, true
}

// claimRun marks block blockID of h's session DISPATCHED and records its run,
// which keeps the hold h, as one step of the container's turns (lifecycles), so
// no survey of stuck jobs sees the block between the two. It is nil when there
// is nothing to run.
func (es *editorService) claimRun(h *heldSession, blockID string) *jobRun {
	jobs, err := h.s.jobs()
	if err != nil {
		return nil
	}
	if blk, ok := jobs.SnapshotBlock(blockID); ok {
		if err := es.registry.AdmitJob(h.uuid, blk); err != nil {
			logger.Info("editor: a job its kind will not run now", "uuid", h.uuid, "block", blockID, "err", err)
			return nil
		}
	}
	defer es.lifecycles.lock(h.uuid)()
	claimed, ok := jobs.TryDispatch(blockID)
	if !ok {
		return nil
	}
	run := &jobRun{id: claimed.ID, hold: h}
	es.runs.start(run)
	return run
}

// endRun records that run has settled, or will never run, and gives up the hold
// it kept on its container. A nil run, the run of a job nothing claimed, ends
// nothing.
func (es *editorService) endRun(run *jobRun) {
	if run == nil {
		return
	}
	es.runs.end(run)
	es.release(run.hold, false)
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
// through the session's JobHolder — the single update path. settles says
// whether the job has ended, rather than reported progress; either way the
// session is saved after the update, and a settle is then followed as its
// session follows one (session.settled). The container is held while the update
// lands (holding).
func (es *editorService) applyJobUpdate(uuid, blockID, kind string, updates map[string]interface{}, deletes []string, settles bool) bool {
	stored := false
	err := es.holding(uuid, func(s session, jobs block.JobHolder) {
		landed := jobs.PatchBlock(domain.SieveBlock{ID: blockID, Kind: kind, Attrs: updates}, deletes...)
		reason := "job-progress"
		if settles {
			reason = "job-complete"
		}
		stored = s.save(es, reason) == nil && landed

		// An element's change is told as the top-level block holding it.
		if holder, ok := jobs.SnapshotHolder(blockID); ok {
			es.tellJob(uuid, holder)
		}
		if settles {
			s.settled(es)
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

// chatOf returns uuid's open chat. Nothing open is ErrNotOpen; anything else
// open there is ErrNotChat.
func (es *editorService) chatOf(uuid string) (*block.ShadowChat, error) {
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

func (es *editorService) AppendExchange(uuid string, question []domain.SieveBlock) (Changes, error) {
	shadow, err := es.chatOf(uuid)
	if err != nil {
		return nil, fmt.Errorf("append-exchange: %w", err)
	}
	if len(question) == 0 {
		return nil, fmt.Errorf("append-exchange: chat %s: a question holds at least one block", uuid)
	}
	processor := es.registry.Get(block.KindAIBlock)
	if processor == nil {
		return nil, fmt.Errorf("append-exchange: no processor registered for kind %q", block.KindAIBlock)
	}
	elements := make(domain.Elements, len(question))
	for i, b := range question {
		elements[i] = domain.NewSieveBlock(b.Kind, b.ID, b.Clone().Attrs)
	}
	id := ident.New()
	exchange := domain.SieveBlock{ID: id, Kind: block.KindAIBlock,
		Attrs: processor.InitAttrs(id, map[string]interface{}{block.QuestionAttr: elements})}
	if err := shadow.AppendExchange(exchange); err != nil {
		return nil, fmt.Errorf("append-exchange: %w", err)
	}
	if err := es.saveChat(shadow, "exchange-asked"); err != nil {
		return nil, fmt.Errorf("append-exchange: %w", err)
	}
	es.dispatchHeld(uuid, id)
	created, ok := shadow.SnapshotBlock(id)
	if !ok {
		return nil, fmt.Errorf("append-exchange: chat %s: exchange %s went before it was returned", uuid, id)
	}
	c := es.change(uuid, ChangeInserted, created)
	c.Index = shadow.IndexOfBlock(id)
	return Changes{c}, nil
}

func (es *editorService) RetryBlockJob(uuid, id string) error {
	var refused error
	err := es.holding(uuid, func(s session, jobs block.JobHolder) {
		if refused = s.admitRetry(id); refused != nil {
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
// container is held while the job is described (holding).
func (es *editorService) RunJob(ctx context.Context, uuid, blockID string) {
	run := es.runs.of(blockID)
	// A run that ends before its job is handed on never settles: it is not running.
	handedOn := false
	defer func() {
		if !handedOn {
			es.endRun(run)
		}
	}()
	_ = es.holding(uuid, func(_ session, jobs block.JobHolder) {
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
		return false
	}

	// finish runs after Work (+Apply on success). It merges the attr delta the
	// job produced into the shadow through the single update path, or on error sets
	// the UNIFORM framework error state ({status, error}) — TIMEOUT vs ERROR — so no
	// processor writes error-rendering code. The run ends once its settle has
	// landed, so stuck-job recovery never takes a block whose result is being
	// written for one left with no run. A settle that is written then runs the
	// job's Settled.
	finish := func(err error) {
		var stored bool
		if err != nil {
			stored = es.applyJobUpdate(uuid, blockID, kind, map[string]interface{}{
				"status": es.classifyJobError(err),
				"error":  err.Error(),
			}, nil, true)
		} else {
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
			stored = es.applyJobUpdate(uuid, blockID, kind, updates, deletes, true)
		}
		es.endRun(run)
		if stored && job.Settled != nil {
			job.Settled()
		}
	}

	meta := domain.JobInfo{JobID: blockID, Label: job.Label, DocID: uuid, SpinTab: false}

	if es.engine != nil {
		es.submitBlockJob(*job, meta, blkCopy, finish)
		return true
	}

	// Fallback for tests where no engine is wired: run the job inline, preserving
	// Apply-before-finish and finish-once. A submitted job always has non-nil Work.
	if job.Work != nil {
		r, e := job.Work()
		if e != nil {
			finish(e)
			return true
		}
		if job.Apply != nil {
			job.Apply(r, blkCopy)
		}
	} else if job.Apply != nil {
		job.Apply(nil, blkCopy)
	}
	finish(nil)
	return true
}

// classifyJobError maps a job's Work error to the uniform terminal status the
// framework writes for every block kind: BlockStatusTimeout when the failure is a
// deadline/timeout (either a wrapped context.DeadlineExceeded or the CLI's
// "cli timeout after N seconds" string, which does not wrap it), else
// BlockStatusError. Processors never classify errors themselves.
func (es *editorService) classifyJobError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(strings.ToLower(err.Error()), "timeout") {
		return block.BlockStatusTimeout
	}
	return block.BlockStatusError
}
