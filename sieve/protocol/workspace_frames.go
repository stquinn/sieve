package protocol

import (
	"encoding/json"
	"maps"

	"sieve/sieve/block"
	"sieve/sieve/domain"
)

// CommandArgs is the message after the verb, as the caller's raw text/plain.
// It is one of the frame's TWO PROJECTIONS of that message — Body is the other
// — both authored by the caller, neither ever derived from the other. A caller
// with no block form (a filing verb, a menu) sends text alone.
//
// It is an object rather than a bare string so a command can grow named
// arguments without a wire break.
type CommandArgs struct {
	Text string `json:"text" doc:"the message after the verb as raw text; the string projection of what body carries as blocks"`
}

// CommandFrame dispatches one slash command.
type CommandFrame struct {
	Type string `json:"type"`
	// Family is an INTEGRITY expectation, not a policy gate: the dispatcher checks
	// it against the registered command's declared family and errors on mismatch.
	// Empty skips the check.
	Family        string      `json:"family,omitempty" doc:"the family the caller believes this command belongs to; empty skips the check"`
	Cmd           string      `json:"cmd" doc:"the verb, without its slash"`
	Args          CommandArgs `json:"args"`
	CorrelationID string      `json:"correlationId" doc:"required — a command with no correlation id is dropped, because its result could not be routed"`
	// Context is lens-authored: whatever the invoking surface knows about the
	// selection. It stays raw here because each command decodes the parts it cares
	// about and tolerates the rest.
	Context json.RawMessage `json:"context,omitempty" doc:"whatever the invoking surface knows about the selection, shaped by that surface"`
	// Attachments is composer-authored and a SIBLING of Context, never part of it:
	// `@` is a composer affordance and the composer is the same textarea that
	// dispatches `/`, so every command carries them and what a command does with
	// them is its own business. Keeping them out of Context is what stops a lens
	// forging one.
	Attachments []domain.Attachment `json:"attachments,omitempty" doc:"coordinates the composer attached with @; what a command does with them is its own business"`
	// Body is the message after the verb as the blocks it was authored as, in
	// order — the structured projection of the same message Args.Text carries as
	// raw text. The verb itself appears in neither: the rest of its line is the
	// head element here, or absent when the line was the verb alone. A command
	// consumes whichever projection makes sense for it.
	//
	// It is composer-authored and a SIBLING of Context for the same reason
	// Attachments is: a lens cannot forge one through the context bag.
	Body []CommandBlock `json:"body,omitempty" doc:"the message after the verb as ordered blocks; the structured projection of args.text — a command consumes whichever fits"`
}

// CommandCancelFrame cancels an in-flight command by its correlation id.
type CommandCancelFrame struct {
	Type          string `json:"type"`
	CorrelationID string `json:"correlationId"`
}

// MentionQueryFrame is the `@`-picker's typeahead question. It is a frame type
// of its own rather than a command: it is answered directly, with no job and no
// PENDING/COMPLETE lifecycle.
type MentionQueryFrame struct {
	Type          string `json:"type"`
	Q             string `json:"q" doc:"the partial the user has typed; every durable thing whose name holds it is answered, ranked"`
	CorrelationID string `json:"correlationId"`
}

// MentionResolveFrame asks where a coordinate opens. It exists so the frontend
// holds coordinates as OPAQUE STRINGS and never decodes the address grammar
// itself.
type MentionResolveFrame struct {
	Type          string `json:"type"`
	URI           string `json:"uri" doc:"a domain.Address coordinate: sieve://{container}[?version={n}], sieve://{container}/{leaf}[?version={n}]"`
	CorrelationID string `json:"correlationId"`
}

// SessionScrollFrame persists one tab's scroll offset, debounced up while the
// user scrolls and pulled again at tab deactivation.
//
// It is fire-and-forget and unanswered. It names its tab because the workspace
// channel is not bound to a document; a tab closed mid-flight is a no-op.
type SessionScrollFrame struct {
	Type   string `json:"type"`
	ID     string `json:"id" doc:"the tab whose position this is"`
	Scroll int    `json:"scroll" doc:"the scroll position in its surface's own pixels: from the top of a document, up from the newest message of a chat"`
}

// SpellIgnoreFrame stops a word being flagged for the rest of this run.
//
// Both spelling verbs ride the WORKSPACE channel rather than the document one
// because neither is about a document: a word accepted while reading one note is
// accepted in every note open beside it. Each is fire-and-forget and unanswered
// — the visible effect is the marks that follow, pushed per document on the
// channel that owns it.
//
// They are the FEATURE'S OWN verbs and not its lifecycle: a judgement about one
// word does not switch spelling on or off, which is what the feature-control
// frame is for.
type SpellIgnoreFrame struct {
	Type string `json:"type"`
	Word string `json:"word" doc:"the word as it was written; the server folds it to the form the dictionary is keyed by"`
}

// SpellLearnFrame adds a word to the user's durable dictionary, which survives
// a restart.
type SpellLearnFrame struct {
	Type string `json:"type"`
	Word string `json:"word" doc:"the word as it was written; the server folds it to the form the dictionary is keyed by"`
}

// CommandBlock is a block as the command wire carries it, in either direction:
// the kind, and everything that kind owns. It is deliberately narrower than the
// block itself — no position, no identity beyond what the attrs bag holds —
// because neither direction mutates a document. Inbound it is a block the
// composer authored; outbound it is a rendering instruction.
type CommandBlock struct {
	Kind  string                 `json:"kind"`
	Attrs map[string]interface{} `json:"attrs"`
}

// CommandResultFrame reports one step of a command's lifecycle. A command emits
// several: PENDING when the work is accepted, PENDING again each time its
// running block changes — the block as it now stands, its answer grown by a
// block the model wrote — then COMPLETE or ERROR. An ERROR after any of the
// answer was written carries the block, cut short, with what was written.
//
// It is correlated and therefore ack-shaped: it goes back on the socket the
// request arrived on, never to whichever socket currently owns the workspace
// channel.
type CommandResultFrame struct {
	Type          string        `json:"type"`
	CorrelationID string        `json:"correlationId"`
	Cmd           string        `json:"cmd"`
	Status        string        `json:"status" doc:"PENDING (accepted, and again with the block each time it changes while running) | COMPLETE | ERROR"`
	Block         *CommandBlock `json:"block,omitempty" doc:"present when this step produced a block to render; each step's block replaces the one before"`
	Error         string        `json:"error,omitempty" doc:"present on ERROR"`
}

// NewCommandResultFrame builds one lifecycle step.
func NewCommandResultFrame(correlationID, cmd, status string) CommandResultFrame {
	return CommandResultFrame{
		Type:          TypeCommandResult,
		CorrelationID: correlationID,
		Cmd:           cmd,
		Status:        status,
	}
}

// WithBlock returns the step carrying the block it produced.
func (f CommandResultFrame) WithBlock(kind string, attrs map[string]interface{}) CommandResultFrame {
	f.Block = &CommandBlock{Kind: kind, Attrs: attrs}
	return f
}

// WithError returns the step carrying its failure message.
func (f CommandResultFrame) WithError(message string) CommandResultFrame {
	f.Error = message
	return f
}

// MentionResultFrame answers a typeahead.
type MentionResultFrame struct {
	Type          string             `json:"type"`
	CorrelationID string             `json:"correlationId"`
	Candidates    []domain.Candidate `json:"candidates" doc:"never null — the picker renders a list, and an empty one means no matches"`
}

// NewMentionResultFrame builds the typeahead answer. A nil slice is normalised
// to empty: a null would crash the picker rather than read as "no matches".
func NewMentionResultFrame(correlationID string, candidates []domain.Candidate) MentionResultFrame {
	if candidates == nil {
		candidates = []domain.Candidate{}
	}
	return MentionResultFrame{Type: TypeMentionResult, CorrelationID: correlationID, Candidates: candidates}
}

// MentionResolvedFrame answers "where does this coordinate open" with something
// the client can ACT on — a document to open, a block to reveal — and never
// anything it would have to parse.
//
// An unresolvable address is an ANSWER (found:false plus a reason), never a
// dropped frame. Every key is present in every reply, so a consumer reading uuid
// never has to tell "absent" from "empty".
type MentionResolvedFrame struct {
	Type          string `json:"type"`
	CorrelationID string `json:"correlationId"`
	URI           string `json:"uri" doc:"the coordinate that was asked about, echoed"`
	Found         bool   `json:"found"`
	UUID          string `json:"uuid" doc:"the container to open"`
	BlockID       string `json:"blockId" doc:"the block to reveal inside it; empty for a whole container"`
	Kind          string `json:"kind" doc:"the target's own noun, e.g. note"`
	Title         string `json:"title"`
	Error         string `json:"error,omitempty" doc:"why it did not resolve"`
}

// NewMentionResolvedFrame builds the found answer.
func NewMentionResolvedFrame(correlationID, uri string, target domain.OpenTarget) MentionResolvedFrame {
	return MentionResolvedFrame{
		Type:          TypeMentionResolved,
		CorrelationID: correlationID,
		URI:           uri,
		Found:         true,
		UUID:          target.UUID,
		BlockID:       target.BlockID,
		Kind:          target.Kind,
		Title:         target.Title,
	}
}

// NewMentionUnresolvedFrame builds the not-found answer. It is a separate
// constructor so found:true can never be emitted alongside an error.
func NewMentionUnresolvedFrame(correlationID, uri string, err error) MentionResolvedFrame {
	f := MentionResolvedFrame{Type: TypeMentionResolved, CorrelationID: correlationID, URI: uri}
	if err != nil {
		f.Error = err.Error()
	}
	return f
}

// InvalidateFrame tells every connected workspace socket that a subject changed
// and the views showing it are stale. It is a NUDGE, not a payload: the client
// refetches the affected view over HTTP.
type InvalidateFrame struct {
	Type  string `json:"type"`
	Topic Topic  `json:"topic"`
}

// NewInvalidateFrame builds the invalidation broadcast for one topic.
func NewInvalidateFrame(topic Topic) InvalidateFrame {
	return InvalidateFrame{Type: TypeInvalidate, Topic: topic}
}

// ContainerDeletedFrame is NEWS, not an instruction: the container it names is
// already gone from the store, and every workspace socket hears so. A client
// RECONCILES against it — drops whatever it still holds for that uuid (its tab
// bookkeeping, its editor, that editor's document socket) and refetches the
// views that list containers of its kind — rather than being asked to perform a
// deletion of its own.
//
// Acting on it is IDEMPOTENT: a client that never held the container does
// nothing, and one that hears the same news twice does nothing the second time.
//
// It is emitted BEFORE the deleting request renders its response, so on loopback
// a client normally tears its editor down first and the response's out-of-band
// swap then mounts the new active tab.
type ContainerDeletedFrame struct {
	Type string `json:"type"`
	UUID string `json:"uuid" doc:"the container that no longer exists"`
	Kind string `json:"kind" doc:"the kind the container was: note | buffer | chat | digital-note | ink-live"`
}

// NewContainerDeletedFrame builds the reconciliation broadcast for one container.
func NewContainerDeletedFrame(uuid string, kind domain.ContainerKind) ContainerDeletedFrame {
	return ContainerDeletedFrame{Type: TypeContainerDeleted, UUID: uuid, Kind: string(kind)}
}

// ContainerUpdatedFrame is NEWS: what the container it names is, whole, as it
// now stands — its kind, what it is called, its .meta, which holds what it is
// about, the version its content is stored at and, for a notebook, its facts,
// and whether the session holding it open has content no save has written. It
// names no block and carries none of the container's content. Every workspace
// socket hears it whenever any of those changes, and when the container is
// made.
//
// A holder REPLACES what it has with it, so a key this frame leaves out is a
// key the container's .meta no longer holds, and Edited is the container's
// save state whatever the frame was sent for. A client that shows nothing of
// the uuid does nothing. It is not ordered with any document channel's frames.
//
// Change is what changed about the container, and is how a listener decides
// whether the frame concerns it: a view listing containers refetches on the
// changes it shows. It is never where the container's state is read from.
//
//   - content: an edit in the session holding the container open changed
//     whether a save is owed it. Sent when one comes to be owed and when edits
//     are taken back to what is stored, not for every edit between.
//   - state: the container's content was written, at the version its .meta now
//     carries, or a save it was owed found nothing to write.
//   - meta: its .meta alone was written — it was made or renamed, or what it is
//     about or its facts changed.
//   - location: it was filed or moved.
//
// A save that FAILS sends nothing: the container stays edited, and the server
// logs the reason.
type ContainerUpdatedFrame struct {
	Type    string            `json:"type"`
	UUID    string            `json:"uuid" doc:"the container"`
	Kind    string            `json:"kind" doc:"the container's own noun: note | buffer | chat | digital-note"`
	Name    string            `json:"name" doc:"what the container is called now; empty when it has no name"`
	Meta    map[string]string `json:"meta" doc:"the container's whole .meta, the store's own keys (uuid, version, modified, type) included, as strings"`
	Change  string            `json:"change" doc:"what changed about the container: content | state | meta | location"`
	Edited  bool              `json:"edited" doc:"true while the session holding the container open has content no save has written"`
	Created bool              `json:"created,omitempty" doc:"true on the write that made the container; omitted otherwise"`
}

// NewContainerUpdatedFrame builds the broadcast of what c now is: change is
// what changed about it, edited is whether a save is owed it, and created is
// true when the write it follows made c.
func NewContainerUpdatedFrame(c domain.Container, change domain.ContainerChange, edited, created bool) ContainerUpdatedFrame {
	return ContainerUpdatedFrame{Type: TypeContainerUpdated, UUID: c.UUID(), Kind: string(c.Kind()),
		Name: c.Name(), Meta: maps.Clone(c.Meta().All()), Change: string(change), Edited: edited, Created: created}
}

// SessionUpdatedFrame is NEWS: the session was written, and Parts names which
// parts of it the write changed. It carries none of the session: a listener
// refetches the view it owns when Parts names a part that view shows, and does
// nothing otherwise. Every write of the session is announced, so Parts is empty
// (never null) for a write that changed nothing.
//
//   - tabs: the open tabs, which is active, or what a tab is (its container,
//     mode, name, status or intent).
//   - panels: a panel was shown or hidden.
//   - layout: a panel's width or height changed.
//   - view: what no view shows changed: a tab's scroll position or presenting
//     state, the window's place or size, the open folders, the last settings
//     panel.
type SessionUpdatedFrame struct {
	Type  string   `json:"type"`
	Parts []string `json:"parts" doc:"the parts of the session the write changed: tabs | panels | layout | view; empty when it changed none"`
}

// NewSessionUpdatedFrame builds the broadcast of a session write that changed parts.
func NewSessionUpdatedFrame(parts []domain.SessionPart) SessionUpdatedFrame {
	words := make([]string, 0, len(parts))
	for _, part := range parts {
		words = append(words, string(part))
	}
	return SessionUpdatedFrame{Type: TypeSessionUpdated, Parts: words}
}

// JobsSnapshot is every job the UI can see, in insertion order.
type JobsSnapshot struct {
	Active []domain.JobInfo `json:"active" doc:"jobs a worker is running now; never null"`
	Queued []domain.JobInfo `json:"queued" doc:"jobs waiting for a worker; never null"`
}

// JobsChangedFrame broadcasts the whole job snapshot whenever it changes. Unlike
// an invalidate it carries data, and it is the ONLY way the snapshot reaches a
// client — there is no endpoint to poll — so a workspace socket is sent one the
// moment it connects.
type JobsChangedFrame struct {
	Type string `json:"type"`
	// The snapshot is EMBEDDED, so active/queued sit at the top level of the frame
	// rather than nested under a key.
	JobsSnapshot `doc:"the whole snapshot, not a delta"`
}

// NewJobsChangedFrame builds the jobs broadcast. Either nil list is normalised
// to empty: the consumer reads a length, and a null there is a crash rather than
// "no jobs".
func NewJobsChangedFrame(snapshot JobsSnapshot) JobsChangedFrame {
	if snapshot.Active == nil {
		snapshot.Active = []domain.JobInfo{}
	}
	if snapshot.Queued == nil {
		snapshot.Queued = []domain.JobInfo{}
	}
	return JobsChangedFrame{Type: TypeJobsChanged, JobsSnapshot: snapshot}
}

// DraftPasteFrame asks the server for the blocks a paste into a draft makes. A
// draft is the client's own, so the server places nothing: it matches and builds
// each item's block as a note's paste would, keeping any bytes as assets of
// Container, and answers the blocks in draft-pasted. It rides the workspace channel, never HTTP, because Native reads
// the user's clipboard and only the socket's origin allow-list and upgrade token
// keep that to the app's own page.
type DraftPasteFrame struct {
	Type          string                 `json:"type"`
	CorrelationID string                 `json:"correlationId"`
	Container     string                 `json:"container" doc:"the container the draft will be sent to; it owns the assets"`
	Items         [][]block.ContentEntry `json:"items,omitempty" doc:"what the page could read, one list of views per clipboard item: an image file is one view, its data URI with its name in context"`
	Native        bool                   `json:"native,omitempty" doc:"the page could read nothing; the server reads the OS clipboard itself"`
}

// DraftPastedFrame answers a draft-paste. An empty list means the paste made no
// block, and the client pastes natively.
type DraftPastedFrame struct {
	Type          string                `json:"type"`
	CorrelationID string                `json:"correlationId"`
	Blocks        []block.FrontendBlock `json:"blocks" doc:"never null; in paste order, each a whole block of a kind a draft takes"`
}

// NewDraftPastedFrame builds the answer. A nil slice is normalised to empty.
func NewDraftPastedFrame(correlationID string, blocks []block.FrontendBlock) DraftPastedFrame {
	if blocks == nil {
		blocks = []block.FrontendBlock{}
	}
	return DraftPastedFrame{Type: TypeDraftPasted, CorrelationID: correlationID, Blocks: blocks}
}
