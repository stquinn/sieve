package editor

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"sync"
	"time"

	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
)

// inspectionDebounce is how long a document's pending-check queue waits after
// its most recent enqueue before draining. A burst of edits — several ops
// against the same or different blocks in quick succession — collapses into
// one recompute pass per touched block instead of one per op.
const inspectionDebounce = 600 * time.Millisecond

// stopFunc cancels a scheduled drain if it has not already run. Calling it
// after the drain ran, or calling a nil stopFunc, is a no-op — the same
// contract as time.Timer.Stop.
type stopFunc func()

// afterFunc schedules f to run once, after d elapses, and returns a stopFunc
// that cancels it. Constructor-injected so a test can replace real time with a
// controllable fake clock instead of sleeping.
type afterFunc func(d time.Duration, f func()) stopFunc

// realAfter is the production afterFunc: an uncontrollable real timer.
func realAfter(d time.Duration, f func()) stopFunc {
	t := time.AfterFunc(d, f)
	return func() { t.Stop() }
}

// Inspector is the whole producer contract: a word naming the feature, what the
// feature's abilities need of a container, how its marks are delivered, and a
// reading of one block's text.
//
// Abilities is every ability the producer offers, each with what it requires of
// a container. The one named after Feature governs the producer's own run: the
// engine runs it only in a container that offers that ability, and, when that
// ability NeedsWritable, only on blocks whose text can be written.
//
// Inspect is handed every segment a block's kind hands out and returns the marks
// it has something to say about — reading only the classes it applies to, and
// leaving the rest walked and skipped. The marks it returns carry NO block id:
// the engine stamps that, because a producer is shown text and not a document.
// Each mark copies its segment's Locator VERBATIM — a locator is the minting
// kind's own opaque payload, and a producer that spelled one would be inventing
// an anchor into bytes it has never seen.
//
// parameters is whatever the feature was enabled with, interpreted by the
// inspector alone. The engine carries it and reads none of it.
type Inspector interface {
	Feature() string
	Abilities() []domain.Ability
	Delivery() MarkDelivery
	Inspect(segments []domain.TextSegment, parameters map[string]any) []domain.TextMark
}

// MarkDelivery is how a feature's marks reach the client.
type MarkDelivery int

const (
	// DeliverPerBlock pushes one block's marks when that block is re-inspected.
	DeliverPerBlock MarkDelivery = iota
	// DeliverWhole pushes the feature's whole result for the container, in
	// reading order and with its count, whenever that result changes.
	DeliverWhole
)

// FeatureController is the optional second half of a producer: an inspector
// that acts on its parameters WHEN THEY ARRIVE, rather than only when a drain
// asks what it can see. Registration is unchanged — a producer that implements
// this is a producer with an imperative in its vocabulary, not a second kind of
// registration.
//
// Control is called on the goroutine the control frame arrived on, before the
// enablement is recorded, and it returns the parameters the engine is to
// REMEMBER. That return is how an imperative parameter is CONSUMED: a feature
// acts on it and hands back the state it wants to be left in, so the same frame
// arriving twice acts twice instead of being deduplicated as a repeat of what is
// already true.
//
// The engine reads none of it. What Control does with a parameter, and which
// parameters survive it, is the feature's business alone.
type FeatureController interface {
	Control(uuid string, enabled bool, parameters map[string]any) map[string]any
}

// FeatureScope says where a feature's enablement lives, and so which channel
// controls it: a workspace-scoped feature is one answer for the whole app
// (spelling, bound to a persisted setting), while a document-scoped feature is
// per open document and dies with its channel.
type FeatureScope string

const (
	ScopeWorkspace FeatureScope = "workspace"
	ScopeDocument  FeatureScope = "document"
)

// ErrUnknownFeature refuses a control frame naming a feature nothing registered:
// enabling it would be enabling nothing, silently, forever.
var ErrUnknownFeature = errors.New("no inspector is registered for that feature")

// ErrFeatureScope refuses a control frame that arrived on the wrong channel for
// the feature it names. The channel IS the scope, so a global feature toggled
// from one document would be one document deciding for every other.
var ErrFeatureScope = errors.New("that feature is not controlled from this channel")

// TextMarksNotifier hears one feature's marks for a container. It is an
// interface here for the reason ContainerSavedNotifier is: the thing that pushes
// lives in requesthandlers, far above this package in the DAG, so this package
// may only name the port.
//
// complete says the blocks are the feature's whole result for the container, in
// reading order, replacing everything the listener holds for the feature. When
// it is false, each block's marks replace what the listener holds for that
// (feature, block) pair and nothing else: an empty marks slice is the clear, and
// is how a corrected block loses its squiggles without any feature disturbing
// another's.
type TextMarksNotifier interface {
	TextMarks(uuid, feature string, complete bool, blocks []domain.BlockMarks)
}

// markKey names one feature's findings about one block — the grain suppression
// is decided at. Two features flagging the same block are two independent
// answers, and one of them going quiet must not silence the other.
type markKey struct{ feature, blockID string }

// featureKey names one enablement. A workspace-scoped feature is enabled once,
// under the empty uuid; a document-scoped one is enabled per open document.
type featureKey struct{ uuid, feature string }

// inspectionQueue is one open container's liveness state. pending is the set of
// top-level block ids due a recompute at the next drain. stop cancels the timer
// currently armed to drain this queue.
//
// hadMarks is, for a per-block feature, the set of (feature, block) pairs the
// LAST drain pushed a NON-EMPTY mark set for, each with the id of the top-level
// block holding it — it is what lets a later drain tell "clean, and already known
// clean" (nothing to push) apart from "clean, but was flagged" (an empty push is
// the only thing that clears the client's marks).
//
// held is, for a whole feature, each block's last marks by feature then block
// id; sent is the result last pushed for each whole feature.
type inspectionQueue struct {
	pending  map[string]struct{}
	hadMarks map[markKey]string
	held     map[string]map[string][]domain.TextMark
	sent     map[string][]domain.BlockMarks
	stop     stopFunc
}

// newInspectionQueue is an empty queue.
func newInspectionQueue() *inspectionQueue {
	return &inspectionQueue{
		pending:  map[string]struct{}{},
		hadMarks: map[markKey]string{},
		held:     map[string]map[string][]domain.TextMark{},
		sent:     map[string][]domain.BlockMarks{},
	}
}

// activeFeature is one enabled inspector as a drain runs it: the producer, the
// parameters its enablement carried, and the ability that governs its run.
type activeFeature struct {
	inspector  Inspector
	parameters map[string]any
	own        domain.Ability
}

// registration is one registered producer and where its enablement lives.
type registration struct {
	inspector Inspector
	scope     FeatureScope
}

// InspectionEngine turns an open document's text into marks, for every feature
// that is switched on. It sits beside EditorService rather than inside it
// because inspection is a READER of the block-text substrate and not part of the
// document model: it only ever reads an open session's blocks, and mutates nothing there — the
// registry, the enablement and the liveness queues below are the only state it
// owns.
//
// Registration is participation: a feature exists because an inspector
// registered it, so a control frame naming anything else is refused rather than
// remembered. One reading of the queued blocks per drain feeds every enabled inspector, which is
// why a second feature costs a document nothing but its own inspect.
type InspectionEngine struct {
	documents *EditorService

	// mu guards the wiring — the notifier and the registry — both written at
	// composition and read on every drain. It is a LEAF: it is never held while
	// another lock is taken, so it may be taken while holding queueMu.
	mu         sync.RWMutex
	notifier   TextMarksNotifier
	inspectors map[string]registration

	after    afterFunc
	debounce time.Duration

	queueMu sync.Mutex
	queues  map[string]*inspectionQueue // uuid -> that document's pending-check state
	enabled map[featureKey]map[string]any

	// sendMu serialises WHOLE pushes — the enabled re-check, the hadMarks
	// update and the notifier call as one indivisible act. Both producers take
	// it, and they must: a drain that decided to push while a disable was between
	// emptying hadMarks and sending its clears would land its marks after the
	// clear, on a client that is no longer being checked and so will never hear
	// the frame that removes them again.
	//
	// It is a SECOND lock rather than a longer hold of queueMu because a
	// notifier call reaches the WS layer, and an enqueue off the op-apply path
	// must never wait on the network.
	//
	// Lock order is sendMu THEN queueMu, never the reverse.
	sendMu sync.Mutex
}

// NewInspectionEngine binds an engine to the service that owns the open
// documents. Every feature starts OFF: enablement arrives only through
// SetWorkspaceFeature/SetDocumentFeature, so the composition root's persisted
// settings and a live control frame take the same path.
func NewInspectionEngine(documents *EditorService) *InspectionEngine {
	return &InspectionEngine{
		documents:  documents,
		inspectors: make(map[string]registration),
		after:      realAfter,
		debounce:   inspectionDebounce,
		queues:     make(map[string]*inspectionQueue),
		enabled:    make(map[featureKey]map[string]any),
	}
}

// Register admits a producer under the feature word it answers to, scoped to the
// channel that controls it. Registering the same word twice replaces the
// registration, which is what a library switch rebuilding the world wants.
func (e *InspectionEngine) Register(inspector Inspector, scope FeatureScope) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.inspectors[inspector.Feature()] = registration{inspector: inspector, scope: scope}
}

// Features returns the word of every registered producer, sorted. Registration
// is participation, so this IS the set of features that exist: a word the wire
// vocabulary publishes and this does not answer for is a switch nothing serves.
func (e *InspectionEngine) Features() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	words := make([]string, 0, len(e.inspectors))
	for feature := range e.inspectors {
		words = append(words, feature)
	}
	sort.Strings(words)
	return words
}

// SetNotifier registers who receives pushed mark sets. Nil leaves the drains
// with nowhere to send.
func (e *InspectionEngine) SetNotifier(n TextMarksNotifier) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.notifier = n
}

// SetWorkspaceFeature turns a workspace-scoped feature on or off for the whole
// app and makes every open document agree at once. Turning one OFF pushes the
// empty set for every block that currently carries its marks — the ordinary
// clear, so what was drawn vanishes everywhere without the client learning a
// second way to forget it. Turning one ON re-seeds each open document through
// the same path an open takes. Re-stating what is already true, parameters
// included, does nothing.
func (e *InspectionEngine) SetWorkspaceFeature(feature string, enabled bool, parameters map[string]any) error {
	return e.setFeature(featureKey{feature: feature}, ScopeWorkspace, enabled, parameters)
}

// SetDocumentFeature turns a document-scoped feature on or off for ONE open
// document. The state is per open channel — a closing document disables its
// features implicitly, and a reconnecting client re-arms by asking again.
func (e *InspectionEngine) SetDocumentFeature(uuid, feature string, enabled bool, parameters map[string]any) error {
	if uuid == "" {
		return fmt.Errorf("feature %q: %w", feature, ErrFeatureScope)
	}
	return e.setFeature(featureKey{uuid: uuid, feature: feature}, ScopeDocument, enabled, parameters)
}

// setFeature is the one enablement path both scopes take: refuse what nothing
// serves, record the new state, then either seed or clear.
func (e *InspectionEngine) setFeature(key featureKey, scope FeatureScope, enabled bool, parameters map[string]any) error {
	reg, known := e.registrationFor(key.feature)
	if !known {
		return fmt.Errorf("feature %q: %w", key.feature, ErrUnknownFeature)
	}
	if reg.scope != scope {
		return fmt.Errorf("feature %q is %s-scoped: %w", key.feature, reg.scope, ErrFeatureScope)
	}
	parameters = e.control(key.uuid, reg.inspector, enabled, parameters)

	e.queueMu.Lock()
	held, was := e.enabled[key]
	if was == enabled && (!enabled || reflect.DeepEqual(held, parameters)) {
		e.queueMu.Unlock()
		return nil
	}
	if enabled {
		e.enabled[key] = parameters
	} else {
		delete(e.enabled, key)
	}
	e.queueMu.Unlock()

	// A feature switching on seeds what it now applies to: one document when the
	// enablement names one, every open document when it speaks for the workspace.
	if enabled {
		if key.uuid != "" {
			e.CheckAndPush(key.uuid)
		} else {
			e.RecheckAll()
		}
		return nil
	}
	e.clear(key.uuid, key.feature)
	return nil
}

// control offers an enablement to a producer that acts on its parameters, and
// returns what the engine is to remember: whatever the producer handed back, or
// the parameters unchanged when it takes no part in this.
//
// A panic leaves the parameters as they arrived and the enablement otherwise
// unaffected — a producer that fails to interpret its own imperative must not
// take the switch that turns it on down with it.
func (e *InspectionEngine) control(uuid string, inspector Inspector, enabled bool, parameters map[string]any) (kept map[string]any) {
	controller, acts := inspector.(FeatureController)
	if !acts {
		return parameters
	}
	defer func() {
		if r := recover(); r != nil {
			logger.Error("inspection: Control panicked", "feature", inspector.Feature(), "uuid", uuid, "err", r)
			kept = parameters
		}
	}()
	return controller.Control(uuid, enabled, parameters)
}

// registrationFor returns what is registered under feature, if anything.
func (e *InspectionEngine) registrationFor(feature string) (registration, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	reg, known := e.inspectors[feature]
	return reg, known
}

// AbilitiesOf is what can be done with uuid's text: every registered
// inspector's abilities, offered or not by the traits of the session holding
// uuid open. It is nil when no session is open.
func (e *InspectionEngine) AbilitiesOf(uuid string) map[string]bool {
	s := e.documents.sessionFor(uuid)
	if s == nil {
		return nil
	}
	traits := s.traits()
	e.mu.RLock()
	defer e.mu.RUnlock()
	abilities := map[string]bool{}
	for _, reg := range e.inspectors {
		for _, a := range reg.inspector.Abilities() {
			abilities[a.Name] = abilities[a.Name] || traits.Offers(a)
		}
	}
	return abilities
}

// CheckAndPush seeds uuid's pending-check queue with every block the open
// session holds — the open-time trigger — through the same enqueue path a live
// op takes. It does not push synchronously: the debounced drain that follows is
// the sole place a marks frame is sent, so an open and a burst of typing produce
// marks the same way, and a container that opens clean produces no traffic at
// all. A uuid with no open session is a no-op: this runs off the WS read loop in
// its own goroutine, so it routinely arrives after the container closed.
func (e *InspectionEngine) CheckAndPush(uuid string) {
	s := e.documents.sessionFor(uuid)
	if s == nil {
		return
	}
	traits := s.traits()
	// A seed delivers every whole feature's result again, as it stands, even
	// one the client was last sent.
	e.queueMu.Lock()
	if q, ok := e.queues[uuid]; ok {
		for feature := range q.sent {
			q.sent[feature] = nil
		}
	}
	e.queueMu.Unlock()
	queued := map[string]bool{}
	for _, place := range s.textPlaces() {
		if !queued[place.Root] {
			queued[place.Root] = true
			e.enqueueWith(uuid, traits, place.Root)
		}
	}
}

// RecheckAll queues every block of every open document, exactly as an open does.
// It is what a feature-owned verb calls when the answer it changed is not local
// to one document — a word accepted, which must stop being flagged everywhere at
// once.
func (e *InspectionEngine) RecheckAll() {
	for _, uuid := range e.documents.openUUIDs() {
		e.CheckAndPush(uuid)
	}
}

// OnFocusChanged implements FocusListener: the document the user is now looking
// at is re-checked, so a feature switched on while it sat in the background
// catches up the moment it is read again. An empty uuid — focus left the last
// document — asks for nothing.
func (e *InspectionEngine) OnFocusChanged(uuid string) {
	if uuid == "" {
		return
	}
	e.CheckAndPush(uuid)
}

// enqueue marks top-level block blockID as due a recompute for uuid and
// (re)arms the container's debounce timer. It is the sole intake to the
// pending-check queue: CheckAndPush's seed and EditorService's post-apply notify
// hooks both reach it, and nothing else does. A uuid with no open session queues
// nothing.
func (e *InspectionEngine) enqueue(uuid, blockID string) {
	s := e.documents.sessionFor(uuid)
	if s == nil {
		return
	}
	e.enqueueWith(uuid, s.traits(), blockID)
}

// enqueueWith is enqueue for a session whose traits the caller has read. Repeat
// calls collapse — the queue is a set, and each call cancels and reschedules the
// one pending timer — so a typing burst against the same or different blocks
// drains once, one debounce after the last enqueue. It is also THE GATE: a
// container with no feature it offers switched on queues nothing, so a
// switched-off workspace does no work rather than doing it and discarding it.
// The cancel-then-rearm runs under one lock hold: two enqueues racing from
// different goroutines must not each arm their own timer — an afterFunc MUST NOT
// invoke its callback synchronously, or this self-deadlocks against drain's own
// lock.
func (e *InspectionEngine) enqueueWith(uuid string, traits domain.ContainerTraits, blockID string) {
	e.queueMu.Lock()
	defer e.queueMu.Unlock()
	if len(e.offered(e.enabledForLocked(uuid), traits)) == 0 {
		return
	}
	q, ok := e.queues[uuid]
	if !ok {
		q = newInspectionQueue()
		e.queues[uuid] = q
	}
	q.pending[blockID] = struct{}{}
	if q.stop != nil {
		q.stop()
	}
	q.stop = e.after(e.debounce, func() { e.drain(uuid) })
}

// enabledForLocked returns the inspectors enabled for uuid — the workspace ones
// plus this container's own — with the parameters each was enabled with and the
// ability that governs its run. Callers hold queueMu.
func (e *InspectionEngine) enabledForLocked(uuid string) []activeFeature {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var active []activeFeature
	for feature, reg := range e.inspectors {
		key := featureKey{feature: feature}
		if reg.scope == ScopeDocument {
			key.uuid = uuid
		}
		if parameters, on := e.enabled[key]; on {
			active = append(active, activeFeature{inspector: reg.inspector, parameters: parameters, own: e.ownAbility(reg.inspector)})
		}
	}
	return active
}

// offered is the features among active whose own ability a container with
// traits offers.
func (e *InspectionEngine) offered(active []activeFeature, traits domain.ContainerTraits) []activeFeature {
	var out []activeFeature
	for _, feature := range active {
		if traits.Offers(feature.own) {
			out = append(out, feature)
		}
	}
	return out
}

// ownAbility is the ability named after inspector's feature, which governs its
// run; an inspector that declares none needs nothing of a container's text.
func (e *InspectionEngine) ownAbility(inspector Inspector) domain.Ability {
	for _, a := range inspector.Abilities() {
		if a.Name == inspector.Feature() {
			return a
		}
	}
	return domain.Ability{Name: inspector.Feature()}
}

// closeDocument drops uuid's queue, cancels its timer and forgets every
// document-scoped feature it had switched on. Called from EditorService.Close: a
// container that closes mid-debounce must not drain after — there is no session
// left to read and no client left to push to — and a channel close is the
// implicit disable for everything scoped to that channel.
func (e *InspectionEngine) closeDocument(uuid string) {
	e.queueMu.Lock()
	defer e.queueMu.Unlock()
	for key := range e.enabled {
		if key.uuid == uuid {
			delete(e.enabled, key)
		}
	}
	q, ok := e.queues[uuid]
	if !ok {
		return
	}
	if q.stop != nil {
		q.stop()
	}
	delete(e.queues, uuid)
}

// clear tells the containers holding feature's marks to forget them and drops
// the pending work. An empty uuid clears every open container, which is what a
// workspace feature switching off means. For a per-block feature it walks
// hadMarks rather than the whole container: a block that was never flagged has
// nothing to clear, so a workspace with one misspelling in it costs one frame to
// disable. A whole feature that has sent a result sends one complete frame with
// no blocks.
func (e *InspectionEngine) clear(uuid, feature string) {
	e.mu.RLock()
	notifier := e.notifier
	e.mu.RUnlock()

	e.sendMu.Lock()
	defer e.sendMu.Unlock()

	e.queueMu.Lock()
	type cleared struct {
		uuid     string
		complete bool
		blocks   []domain.BlockMarks
	}
	var clears []cleared
	for queued, q := range e.queues {
		if uuid != "" && queued != uuid {
			continue
		}
		// The pending work is dropped only when NOTHING is left watching this
		// container: another feature still switched on has recomputes owed to it,
		// and this disable is not its business.
		if len(e.enabledForLocked(queued)) == 0 {
			if q.stop != nil {
				q.stop()
				q.stop = nil
			}
			q.pending = map[string]struct{}{}
		}
		var blocks []domain.BlockMarks
		for key := range q.hadMarks {
			if key.feature != feature {
				continue
			}
			blocks = append(blocks, domain.BlockMarks{BlockID: key.blockID, Marks: []domain.TextMark{}})
			delete(q.hadMarks, key)
		}
		if len(blocks) > 0 {
			sort.Slice(blocks, func(i, j int) bool { return blocks[i].BlockID < blocks[j].BlockID })
			clears = append(clears, cleared{uuid: queued, blocks: blocks})
		}
		if _, sent := q.sent[feature]; sent {
			clears = append(clears, cleared{uuid: queued, complete: true, blocks: []domain.BlockMarks{}})
		}
		delete(q.sent, feature)
		delete(q.held, feature)
	}
	e.queueMu.Unlock()

	if notifier == nil {
		return
	}
	for _, c := range clears {
		if c.complete {
			notifier.TextMarks(c.uuid, feature, true, c.blocks)
			continue
		}
		for _, b := range c.blocks {
			notifier.TextMarks(c.uuid, feature, false, []domain.BlockMarks{b})
		}
	}
}

// drain is the pending-check queue's one consumer: for every block id queued
// for uuid, recompute what each enabled feature says about every block
// that bears text in it, at any depth, and decide what to push. A block absent
// from the session (deleted before the timer fired) is forgotten. A block that
// bears no text, itself or below it, is skipped: it was queued because SOME op
// touched it, not because it participates.
//
// ONE READING FEEDS EVERY FEATURE. Each block's segments are minted once and
// handed to each enabled inspector, so a second producer costs the walk nothing.
// An inspector whose own ability needs writable text is not run on a block whose
// text cannot be written.
//
// A per-block feature pushes a block only when its recomputed set is non-empty,
// or the feature had marks on it — a correction, pushed once as the EMPTY set
// that clears them. A whole feature keeps each block's last marks and pushes its
// whole result, assembled in reading order, when that result differs from the
// last one it pushed.
func (e *InspectionEngine) drain(uuid string) {
	s := e.documents.sessionFor(uuid)
	if s == nil {
		return
	}
	traits := s.traits()

	e.queueMu.Lock()
	q, ok := e.queues[uuid]
	if !ok {
		e.queueMu.Unlock()
		return
	}
	pending := q.pending
	q.pending = map[string]struct{}{}
	q.stop = nil
	active := e.offered(e.enabledForLocked(uuid), traits)
	e.queueMu.Unlock()

	if len(pending) == 0 || len(active) == 0 {
		return
	}
	e.mu.RLock()
	notifier := e.notifier
	e.mu.RUnlock()

	// Only the queued blocks are copied and read. A queued id that names a child
	// is inspected through the top-level block holding it.
	var queued []domain.SieveBlock
	seen := map[string]bool{}
	for blockID := range pending {
		blk, present := s.holder(blockID)
		if !present {
			e.forget(q, blockID)
			continue
		}
		if !seen[blk.ID] {
			seen[blk.ID] = true
			queued = append(queued, blk)
		}
	}
	registry := block.GlobalRegistry()
	bearers := registry.TextBearers(queued)

	// A feature switched off mid-drain has already had its clears sent, so the
	// rest of this batch's marks for it would arrive after the clear that was
	// meant to be the client's last word. Every OTHER feature carries on.
	abandoned := map[string]bool{}
	found := map[string]map[string][]domain.TextMark{}
	for _, bearer := range bearers {
		for _, feature := range active {
			word := feature.inspector.Feature()
			if abandoned[word] {
				continue
			}
			// Text nobody can write is not read by a feature that needs it to be,
			// and answers no marks — the clear, if its kind changed under it.
			marks := []domain.TextMark{}
			if !feature.own.NeedsWritable || bearer.Writable {
				marks = e.inspect(feature, bearer.Segments, bearer.Block)
			}
			if feature.inspector.Delivery() == DeliverWhole {
				if found[word] == nil {
					found[word] = map[string][]domain.TextMark{}
				}
				found[word][bearer.Block.ID] = marks
				continue
			}
			if !e.push(uuid, word, bearer.Block.ID, bearer.Root, q, marks, notifier) {
				abandoned[word] = true
			}
		}
	}

	var whole []activeFeature
	for _, feature := range active {
		if feature.inspector.Delivery() == DeliverWhole {
			whole = append(whole, feature)
		}
	}
	if len(whole) == 0 {
		return
	}
	order := s.textPlaces()
	for _, feature := range whole {
		e.pushWhole(uuid, feature.inspector.Feature(), q, found[feature.inspector.Feature()], order, notifier)
	}
}

// forget drops every per-block feature's memory of a top-level block that is no
// longer in the container, and of the blocks it held. Nothing is pushed: the
// block itself is gone, and what was drawn on it went with it.
func (e *InspectionEngine) forget(q *inspectionQueue, rootID string) {
	e.queueMu.Lock()
	defer e.queueMu.Unlock()
	for key, root := range q.hadMarks {
		if root == rootID {
			delete(q.hadMarks, key)
		}
	}
}

// push settles one per-block feature's recomputed marks for one block: whether
// the frame is warranted, what hadMarks now says, and the send itself — all
// under sendMu, so no clear can interleave between the decision and the frame it
// produces. root is the top-level block holding blockID. It reports whether that
// feature is still on; false means the marks it was called with are obsolete,
// since a disable has already emptied hadMarks and sent the clears they would
// undo.
func (e *InspectionEngine) push(uuid, feature, blockID, root string, q *inspectionQueue, marks []domain.TextMark, notifier TextMarksNotifier) bool {
	e.sendMu.Lock()
	defer e.sendMu.Unlock()

	key := markKey{feature: feature, blockID: blockID}
	e.queueMu.Lock()
	if !e.enabledLocked(uuid, feature) {
		e.queueMu.Unlock()
		return false
	}
	_, wasFlagged := q.hadMarks[key]
	if len(marks) == 0 {
		delete(q.hadMarks, key)
	} else {
		q.hadMarks[key] = root
	}
	e.queueMu.Unlock()

	if len(marks) == 0 && !wasFlagged {
		return true
	}
	if notifier != nil {
		notifier.TextMarks(uuid, feature, false, []domain.BlockMarks{{BlockID: blockID, Marks: marks}})
	}
	return true
}

// pushWhole settles one whole feature's result: it folds found (the marks of the
// blocks this drain re-inspected) into what the feature holds, assembles the
// result in the reading order of order (where every block that bears text in
// the container sits), and sends it as one complete frame when it differs from the last
// one sent. A block order no longer holds is dropped from what is held, so an
// answer started over leaves nothing behind. All of it is under sendMu, for the
// reason push is.
func (e *InspectionEngine) pushWhole(uuid, feature string, q *inspectionQueue, found map[string][]domain.TextMark, order []block.TextPlace, notifier TextMarksNotifier) {
	e.sendMu.Lock()
	defer e.sendMu.Unlock()

	e.queueMu.Lock()
	if !e.enabledLocked(uuid, feature) {
		e.queueMu.Unlock()
		return
	}
	held := q.held[feature]
	if held == nil {
		held = map[string][]domain.TextMark{}
	}
	for blockID, marks := range found {
		held[blockID] = marks
	}
	kept := map[string][]domain.TextMark{}
	result := []domain.BlockMarks{}
	for _, place := range order {
		marks, ok := held[place.ID]
		if !ok {
			continue
		}
		kept[place.ID] = marks
		if len(marks) > 0 {
			result = append(result, domain.BlockMarks{BlockID: place.ID, Marks: marks})
		}
	}
	q.held[feature] = kept
	last, wasSent := q.sent[feature]
	if reflect.DeepEqual(last, result) || (!wasSent && len(result) == 0) {
		e.queueMu.Unlock()
		return
	}
	q.sent[feature] = result
	e.queueMu.Unlock()

	if notifier != nil {
		notifier.TextMarks(uuid, feature, true, result)
	}
}

// enabledLocked reports whether feature is on for uuid, under either scope.
// Callers hold queueMu.
func (e *InspectionEngine) enabledLocked(uuid, feature string) bool {
	if _, on := e.enabled[featureKey{feature: feature}]; on {
		return true
	}
	_, on := e.enabled[featureKey{uuid: uuid, feature: feature}]
	return on
}

// inspect runs one producer over a block's reading and stamps the block id onto
// what it found — the one thing a producer cannot say for itself, since it is
// shown text rather than a container.
//
// A panic is recovered so a bad producer costs that block its marks and nothing
// else: this runs unsupervised in a timer goroutine, where an unwind would take
// the process rather than the request.
func (e *InspectionEngine) inspect(feature activeFeature, segments []domain.TextSegment, blk domain.SieveBlock) (marks []domain.TextMark) {
	defer func() {
		if r := recover(); r != nil {
			logger.Error("inspection: Inspect panicked", "feature", feature.inspector.Feature(), "block", blk.ID, "err", r)
			marks = []domain.TextMark{}
		}
	}()
	found := feature.inspector.Inspect(segments, feature.parameters)
	marks = make([]domain.TextMark, 0, len(found))
	for _, m := range found {
		m.BlockID = blk.ID
		marks = append(marks, m)
	}
	return marks
}
