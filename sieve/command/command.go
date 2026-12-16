package command

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"sieve/sieve/domain"
	"sieve/sieve/services"
)

const Category = "commands" // opaque to the engine; own worker pool

// Status is which step of a command's lifecycle an Outcome is.
type Status string

const (
	// StatusPending is a command accepted, or its running block grown.
	StatusPending Status = "PENDING"
	// StatusComplete is a command finished; it is the last step.
	StatusComplete Status = "COMPLETE"
	// StatusError is a command failed; it is the last step.
	StatusError Status = "ERROR"
)

// Family is a command family: the NAMESPACE/DISCOVERY axis of the command
// plane — which verbs exist and how they are grouped — NEVER a policy axis.
// Per-command preconditions live in Build; the dispatcher only integrity-checks
// that the invoked verb's family matches what the caller thought it invoked.
type Family string

const (
	FamilyAI   Family = "ai"   // AI-CLI-backed commands producing ai-block results
	FamilyUtil Family = "util" // deterministic local utilities producing command-result blocks
)

// Word is a registered command's verb, spelled as the page invokes it, without
// its slash.
type Word string

const (
	WordBtw         Word = "btw"           // a quick answer in a popup; nothing is added to the document
	WordFile        Word = "file"          // file this document where the AI's evaluation says it belongs
	WordKeepAndFile Word = "keep-and-file" // mark this document as kept, then file it
	WordMetadata    Word = "metadata"      // re-evaluate the open note or chat's title, summary and tags
	WordSummary     Word = "summary"       // a three-bullet summary of the open note, chat or selection
	WordTodo        Word = "todo"          // the open action items, TODOs and decisions, as a checklist
	WordBase64      Word = "base64"        // base64 encode or decode
	WordEnv         Word = "env"           // the Go runtime's facts
	WordHash        Word = "hash"          // the SHA-256 hash
	WordJWT         Word = "jwt"           // a JWT's header and payload, decoded
	WordMigrateIDs  Word = "migrate-ids"   // upgrade every document's block ids to UUIDs
	WordNow         Word = "now"           // the current timestamp in every standard format
	WordStats       Word = "stats"         // word count, character count and reading time
	WordUUID        Word = "uuid"          // a new random UUID
)

// Context is everything a command knows about its invocation site. Commands read
// fields OPPORTUNISTICALLY and never require them; a bad or absent context
// decodes to the empty floor.
//
// It has TWO AUTHORS, and the distinction is load-bearing:
//
//   - The lens authors the SelectionContext half (DocUUID, SelectedText,
//     BlockID(s), Raw) — a typed core plus the full tolerant bag, decoded from
//     the envelope's `context` JSON.
//   - The COMPOSER authors Attachments and Body. They arrive as their own
//     envelope fields (`attachments`, `body`) because `@` and the message itself
//     are composer affordances, not properties of the selection — and they are
//     NEVER read out of the context JSON, so a lens cannot forge either.
//
// They land here rather than on new Build parameters precisely because Context
// is already "what the command knows about its invocation site" and every
// command takes it — so every command can have them without a single existing
// Build signature changing.
type Context struct {
	DocUUID      string                 `json:"docUuid"`
	SelectedText string                 `json:"selectedText"`
	BlockID      string                 `json:"blockId"`
	BlockIDs     []string               `json:"blockIds"`
	Address      string                 `json:"address"`
	Raw          map[string]interface{} // everything the lens sent, untyped
	// Attachments and Body are composer-authored and json:"-" ON PURPOSE: both
	// are filled from the envelope, never from the context JSON.
	Attachments domain.Attachments `json:"-"`
	// Body is everything the composer wrote after the verb line, in order. A
	// command consumes it or ignores it; an empty body is the ordinary case.
	Body Blocks `json:"-"`
	// Exchange is the command's own block as an answer a run may write: held by
	// the running command, its id the correlation id, over DocUUID. Dispatch
	// sets it, never the wire.
	Exchange domain.Exchange `json:"-"`
}

// NewContext decodes the lens-authored context JSON and attaches what the
// composer authored — the attachment list and the message body. Attachments go
// through domain.Attachment.Normalised — the same door the block attr path uses
// — so an address-less entry never reaches a command.
func NewContext(raw json.RawMessage, attachments []domain.Attachment, body Blocks) Context {
	ctx := Context{Raw: make(map[string]interface{})}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &ctx.Raw)
		_ = json.Unmarshal(raw, &ctx)
		if ctx.Raw == nil {
			ctx.Raw = make(map[string]interface{})
		}
	}
	for _, a := range attachments {
		if normalised, ok := a.Normalised(); ok {
			ctx.Attachments = append(ctx.Attachments, normalised)
		}
	}
	ctx.Body = body
	return ctx
}

// Invocation is one slash command as the page invokes it: the verb, the
// message after it in its two projections (Text and Body, both authored by the
// caller, neither derived from the other), and what the invoking surface and
// the composer know of where it was invoked.
type Invocation struct {
	// Family is the family the caller believes Cmd belongs to; "" skips the
	// check (Registry.Dispatch).
	Family Family `json:"family,omitempty"`
	// Cmd is the verb, without its slash.
	Cmd Word `json:"cmd"`
	// Text is the message after the verb as raw text.
	Text string `json:"text"`
	// Context is whatever the invoking surface knows about the selection,
	// shaped by that surface; it is decoded by NewContext.
	Context json.RawMessage `json:"context,omitempty"`
	// Attachments are the addresses the composer attached with @.
	Attachments []domain.Attachment `json:"attachments,omitempty"`
	// Body is the message after the verb as the blocks it was written as, in
	// order. A block naming no kind is dropped: nothing can render it.
	Body Blocks `json:"body,omitempty"`
}

// Invoked is the Context the invocation gives its command: the surface's
// context decoded, with the composer's attachments and the body's blocks that
// name a kind.
func (inv Invocation) Invoked() Context {
	var body Blocks
	for _, b := range inv.Body {
		if b.Kind != "" {
			body = append(body, b)
		}
	}
	return NewContext(inv.Context, inv.Attachments, body)
}

type Block struct {
	Kind  string                 `json:"kind"`
	Attrs map[string]interface{} `json:"attrs"`
}

// Blocks is an ordered list of blocks: the shape a composed message takes on the
// command plane, whether a composer authored it or a command built it.
//
// THE KIND VOCABULARY IS SPELLED HERE AS LITERALS. `command` sits BELOW `block`
// in the package DAG — block reaches ai, ai reaches command — so the kind names
// and attr keys read below cannot be imported. They must equal what the block
// package and its processors declare.
type Blocks []Block

// AttrValue renders the list into the canonical element-payload form a block's
// attrs bag holds: a list of {kind, attrs} maps. It must stay this form and not
// []Block — a struct marshals its fields in declaration order and a map in
// sorted-key order, so mixing the two rewrites the YAML on the second save.
//
// An empty list renders as nil: absent is the empty case for an element slot.
func (b Blocks) AttrValue() []interface{} {
	if len(b) == 0 {
		return nil
	}
	out := make([]interface{}, 0, len(b))
	for _, el := range b {
		attrs := el.Attrs
		if attrs == nil {
			attrs = map[string]interface{}{}
		}
		out = append(out, map[string]interface{}{"kind": el.Kind, "attrs": attrs})
	}
	return out
}

// Markdown flattens the list to the one text a prompt is composed from, blocks
// separated by a blank line. A block contributing nothing is dropped, so the
// result of an empty or text-less list is the empty string.
func (b Blocks) Markdown() string {
	spans := make([]string, 0, len(b))
	for _, el := range b {
		if span := el.markdown(); span != "" {
			spans = append(spans, span)
		}
	}
	return strings.Join(spans, "\n\n")
}

// The two kinds whose text is not simply their content. Every other kind is
// read as prose, so a new kind reads as what it says rather than as nothing.
const (
	kindCode      = "code"
	kindReference = "reference"
)

// markdown renders one block as the text a prompt reads it as: code fenced and
// tagged with its language, a reference contributing nothing (an address reaches
// a prompt as an attachment, not as text), anything else as its content.
func (b Block) markdown() string {
	switch b.Kind {
	case kindReference:
		return ""
	case kindCode:
		source, _ := b.Attrs["source"].(string)
		if strings.TrimSpace(source) == "" {
			return ""
		}
		language, _ := b.Attrs["language"].(string)
		return "```" + language + "\n" + strings.TrimRight(source, "\n") + "\n```"
	default:
		content, _ := b.Attrs["content"].(string)
		return strings.TrimSpace(content)
	}
}

// stampIdentity sets the block's "id" attr to the job's correlationID, giving
// the frontend's stale-detection a stable key that matches the JobEngine's
// JobID. Commands never invent their own id — identity is a dispatcher concern.
// No-op on a nil block or empty id.
func (b *Block) stampIdentity(id string) {
	if b == nil || id == "" {
		return
	}
	if b.Attrs == nil {
		b.Attrs = make(map[string]interface{}, 1)
	}
	b.Attrs["id"] = id
}

type Outcome struct {
	Status Status
	Block  *Block
	Err    string
}

type Info struct {
	Name        Word   `json:"name"`
	Description string `json:"description"`
	Family      Family `json:"family"`
	ResultKind  string `json:"resultKind"`
}

// Command is one registered verb. Implementations are STATELESS SINGLETONS:
// immutable dependencies injected at the composition root; ALL per-request
// state flows through Build's args and the returned Job's closures. Build
// validates the command's OWN preconditions and fails fast — a Build error
// becomes an immediate ERROR result. The dispatcher enforces nothing per-command.
type Command interface {
	Name() Word
	Description() string
	// Family is the command's namespace/discovery bucket (FamilyAI / FamilyUtil).
	// It is descriptive metadata for grouping + an envelope integrity check —
	// never a policy gate (policy lives in Build).
	Family() Family
	// ResultKind advises the block kind the command expects to return (e.g.
	// "ai-block", "command-result"). The result block's own Kind remains the
	// runtime truth; this is a hint for discovery/UI, not a contract.
	ResultKind() string
	Build(text string, ctx Context) (Job, error)
}

type Job struct {
	Label   string
	Pending *Block
	Work    func() (Block, error)
}

type Registry struct {
	engine  services.JobEngine
	mu      sync.RWMutex
	cmds    map[Word]Command
	order   []Word
	running map[string]*runningCommand // correlation id → the command whose Work has not ended
}

func NewRegistry() *Registry {
	return &Registry{
		cmds:    make(map[Word]Command),
		running: make(map[string]*runningCommand),
	}
}

// answerAttr is the attrs key an ai-block's answer lives under: block.AnswerAttr,
// spelled here for the reason Blocks spells its kinds.
const answerAttr = "answer"

// runningCommand is a dispatched command whose Work has not ended: the block it
// was announced with, the answer written to that block so far, and where its
// lifecycle steps go. Its mutex orders answer writes with the terminal step,
// after which none is taken.
type runningCommand struct {
	mu      sync.Mutex
	pending Block
	answer  domain.Elements
	ended   bool
	emit    func(Outcome)
}

// block is the running command's block as it now stands: the pending block with
// the answer written to it, in a bag of its own so a step already emitted never
// changes under its reader.
func (rc *runningCommand) block() *Block {
	b := domain.SieveBlock{Kind: rc.pending.Kind, Attrs: make(map[string]interface{}, len(rc.pending.Attrs)+1)}
	for k, v := range rc.pending.Attrs {
		b.Attrs[k] = v
	}
	b.SetElements(answerAttr, rc.answer)
	return &Block{Kind: b.Kind, Attrs: b.Attrs}
}

// settle returns the terminal step out as the client is to see it: a block's
// written answer is its answer, replacing whatever the result carried under
// that key, and a failure after any of it was written carries the block with
// that answer and the failure on it.
func (rc *runningCommand) settle(out Outcome) Outcome {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.ended = true
	if len(rc.answer) == 0 {
		return out
	}
	switch {
	case out.Status == StatusComplete && out.Block != nil:
		b := domain.SieveBlock{Kind: out.Block.Kind, Attrs: out.Block.Attrs}
		b.SetElements(answerAttr, rc.answer)
		out.Block = &Block{Kind: b.Kind, Attrs: b.Attrs}
	case out.Status == StatusError:
		out.Block = rc.block()
		out.Block.Attrs["status"] = string(StatusError)
		out.Block.Attrs["error"] = out.Err
	}
	return out
}

// AnswerHolding is what a running command's answer takes: its block enters no
// document, so it runs no block's job and keeps no file one makes.
func (r *Registry) AnswerHolding() domain.AnswerHolding {
	return domain.AnswerHolding{NoJobs: "this answer is shown in a popup and kept in no note, so nothing runs that work or keeps the files it makes"}
}

// AppendToAnswer adds el to the answer of the running command whose block
// ex names, and emits that block as it now stands as a PENDING step;
// startOver makes el the whole answer. A command that is not running — never
// dispatched, finished, failed or cancelled — is refused. When the command
// completes, the answer written here is its block's answer. Implements the
// MCP's AnswerWriter for domain.HeldByCommand.
func (r *Registry) AppendToAnswer(ex domain.Exchange, el domain.SieveBlock, startOver bool) error {
	r.mu.RLock()
	rc := r.running[ex.Block]
	r.mu.RUnlock()
	if rc == nil {
		return fmt.Errorf("command %q is not being answered", ex.Block)
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.ended {
		return fmt.Errorf("command %q is not being answered", ex.Block)
	}
	if startOver {
		rc.answer = nil
	}
	rc.answer = append(rc.answer, el)
	rc.emit(Outcome{Status: StatusPending, Block: rc.block()})
	return nil
}

// track registers a dispatched command as running and returns the function
// that ends it, emitting its terminal step.
func (r *Registry) track(correlationID string, pending *Block, emit func(Outcome)) func(Outcome) {
	if pending == nil {
		return emit
	}
	rc := &runningCommand{pending: *pending, emit: emit}
	r.mu.Lock()
	r.running[correlationID] = rc
	r.mu.Unlock()
	return func(out Outcome) {
		r.untrack(correlationID)
		emit(rc.settle(out))
	}
}

// untrack forgets the running command correlationID, so no answer is written
// to it from then on.
func (r *Registry) untrack(correlationID string) {
	r.mu.Lock()
	delete(r.running, correlationID)
	r.mu.Unlock()
}

func (r *Registry) SetEngine(e services.JobEngine) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.engine = e
}

func (r *Registry) Register(c Command) {
	r.mu.Lock()
	defer r.mu.Unlock()
	name := c.Name()
	if _, exists := r.cmds[name]; exists {
		panic(fmt.Sprintf("command %q already registered", name))
	}
	r.cmds[name] = c
	r.order = append(r.order, name)
}

func (r *Registry) List() []Info {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Info, 0, len(r.order))
	for _, name := range r.order {
		if c, ok := r.cmds[name]; ok {
			out = append(out, Info{
				Name:        c.Name(),
				Description: c.Description(),
				Family:      c.Family(),
				ResultKind:  c.ResultKind(),
			})
		}
	}
	return out
}

func (r *Registry) lookup(name Word) Command {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cmds[name]
}

// Dispatch is pure MECHANISM — the spec's "mechanism on the wire, policy in
// the tool" applied to the dispatcher itself: lookup → family-integrity check →
// Build → PENDING → submit → terminal emit. It knows nothing of AI, tiers, or
// documents.
//
// While its Work runs, a command with a pending block is running: its block's
// answer may be written (AppendToAnswer), each write emitting the block again
// as a PENDING step, and the terminal step carries the answer written.
//
// expectedFamily is the family the CALLER believes it invoked (off the wire
// envelope). It is an INTEGRITY check — "you invoked the verb you think you
// invoked" — not a policy gate: a non-empty value that disagrees with the
// registered command's Family() short-circuits to ERROR before Build, so the
// job is never submitted. An empty expectedFamily skips the check (tolerant
// floor, consistent with the plane's opportunistic-context principle).
//
// ctx arrives already built (NewContext) rather than as raw JSON: the envelope
// has TWO context-bearing fields — the lens-authored `context` and the
// composer-authored `attachments` — and assembling them at the wire edge keeps
// "where a Context comes from" in one place instead of splitting it across the
// dispatcher's parameter list.
func (r *Registry) Dispatch(cmd Word, expectedFamily Family, text string, ctx Context, correlationID string, emit func(Outcome)) {
	c := r.lookup(cmd)
	if c == nil {
		emit(Outcome{Status: StatusError, Err: "unknown command: /" + string(cmd)})
		return
	}
	if expectedFamily != "" && expectedFamily != c.Family() {
		emit(Outcome{Status: StatusError, Err: fmt.Sprintf(
			"family mismatch for /%s: sent %q, registered %q", cmd, expectedFamily, c.Family())})
		return
	}
	ctx.Exchange = domain.Exchange{Container: ctx.DocUUID, Block: correlationID, Holder: domain.HeldByCommand}
	job, err := c.Build(text, ctx)
	if err != nil {
		emit(Outcome{Status: StatusError, Err: err.Error()})
		return
	}

	r.mu.RLock()
	eng := r.engine
	r.mu.RUnlock()

	if eng == nil {
		emit(Outcome{Status: StatusError, Err: "command engine uninitialized"})
		return
	}

	// Identity is stamped by the MECHANISM, not the command: attrs.id ==
	// correlationID == the JobEngine's JobID, so the frontend's stale-detection
	// can match this block against the server's active/queued job sets.
	job.Pending.stampIdentity(correlationID)
	emit(Outcome{Status: StatusPending, Block: job.Pending})
	end := r.track(correlationID, job.Pending, emit)

	eng.Submit(services.JobDescriptor{
		Category: Category,
		Meta:     domain.JobInfo{Label: job.Label},
		Job:      services.NewJob(correlationID, func() (any, error) { return job.Work() }),
		OnFinished: func(res any) {
			out := Outcome{Status: StatusComplete}
			if b, ok := res.(Block); ok && b.Kind != "" {
				b.stampIdentity(correlationID)
				out.Block = &b
			}
			end(out)
		},
		OnError: func(err error) {
			end(Outcome{Status: StatusError, Err: err.Error()})
		},
	})
}

func (r *Registry) Cancel(correlationID string) {
	r.untrack(correlationID)
	r.mu.RLock()
	eng := r.engine
	r.mu.RUnlock()
	if eng != nil {
		eng.Cancel(correlationID)
	}
}
