package editor

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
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
	Feature() domain.Feature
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
// Control is called on the goroutine of the call that sets the feature, before the
// enablement is recorded, and it returns the parameters the engine is to
// REMEMBER. That return is how an imperative parameter is CONSUMED: a feature
// acts on it and hands back the state it wants to be left in, so the same call
// made twice acts twice instead of being deduplicated as a repeat of what is
// already true. It returns too every change its imperative made to the
// container's blocks, in order.
//
// The engine reads none of it. What Control does with a parameter, and which
// parameters survive it, is the feature's business alone.
type FeatureController interface {
	Control(uuid string, enabled bool, parameters map[string]any) (map[string]any, Changes)
}

// FeatureScope says where a feature's enablement lives, and so which call
// sets it (SetWorkspaceFeature or SetFeature): a workspace-scoped feature is one answer for the whole app
// (spelling, bound to a persisted setting), while a document-scoped feature is
// per open document and dies with its closing.
type FeatureScope string

const (
	ScopeWorkspace FeatureScope = "workspace"
	ScopeDocument  FeatureScope = "document"
)

// ErrUnknownFeature refuses setting a feature nothing registered:
// enabling it would be enabling nothing, silently, forever.
var ErrUnknownFeature = errors.New("no inspector is registered for that feature")

// ErrFeatureScope refuses setting a feature through the call of the other
// scope. The call IS the scope, so a global feature toggled from one document
// would be one document deciding for every other.
var ErrFeatureScope = errors.New("that feature is not controlled from this channel")

// markKey names one feature's findings about one block — the grain suppression
// is decided at. Two features flagging the same block are two independent
// answers, and one of them going quiet must not silence the other.
type markKey struct {
	feature domain.Feature
	blockID string
}

// featureKey names one enablement. A workspace-scoped feature is enabled once,
// under the empty uuid; a document-scoped one is enabled per open document.
type featureKey struct {
	uuid    string
	feature domain.Feature
}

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
	held     map[domain.Feature]map[string][]domain.TextMark
	sent     map[domain.Feature][]domain.BlockMarks
	stop     stopFunc
}

// newInspectionQueue is an empty queue.
func newInspectionQueue() *inspectionQueue {
	return &inspectionQueue{
		pending:  map[string]struct{}{},
		hadMarks: map[markKey]string{},
		held:     map[domain.Feature]map[string][]domain.TextMark{},
		sent:     map[domain.Feature][]domain.BlockMarks{},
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
// document model: it only ever reads an open container's blocks, and mutates nothing there — the
// registry, the enablement and the liveness queues below are the only state it
// owns.
//
// Registration is participation: a feature exists because an inspector
// registered it, so setting anything else is refused rather than
// remembered. One reading of the queued blocks per drain feeds every enabled inspector, which is
// why a second feature costs a document nothing but its own inspect.
type InspectionEngine struct {
	documents *editorService

	// events is where the marks the drains find are published; nil publishes
	// none. It is set when the engine is made and never written again.
	events domain.EventBus

	// mu guards the registry, written at composition and read on every drain.
	// It is a LEAF: it is never held while another lock is taken, so it may be
	// taken while holding queueMu.
	mu         sync.RWMutex
	inspectors map[domain.Feature]registration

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
	// the event that removes them again.
	//
	// It is a SECOND lock rather than a longer hold of queueMu because a
	// notifier call reaches the page's events, and an enqueue off the op-apply path
	// must never wait on them.
	//
	// Lock order is sendMu THEN queueMu, never the reverse.
	sendMu sync.Mutex
}

// NewInspectionEngine binds an engine to the service that owns the open
// documents. Every feature starts OFF: enablement arrives only through
// SetWorkspaceFeature/SetDocumentFeature, so the composition root's persisted
// settings and the page's own setting of a feature take the same path. documents must be an
// EditorService NewEditorService returned, or nil; any other EditorService panics.
//
// The marks the drains find are published to events, and the document a reader
// focuses (FocusChanged) is checked again, so a feature switched on while it sat
// in the background catches up the moment it is read again. A nil events
// publishes and hears nothing.
func NewInspectionEngine(documents EditorService, events domain.EventBus) *InspectionEngine {
	es, ok := documents.(*editorService)
	if documents != nil && !ok {
		panic("editor: NewInspectionEngine needs the EditorService NewEditorService returned")
	}
	e := &InspectionEngine{
		documents:  es,
		inspectors: make(map[domain.Feature]registration),
		after:      realAfter,
		debounce:   inspectionDebounce,
		queues:     make(map[string]*inspectionQueue),
		enabled:    make(map[featureKey]map[string]any),
	}
	if events != nil {
		e.events = events
		events.Subscribe(domain.Hears[FocusChanged](e.focusChanged))
	}
	return e
}

// Register admits a producer under the feature word it answers to, scoped to the
// call that sets it. Registering the same word twice replaces the
// registration, which is what a library switch rebuilding the world wants.
func (e *InspectionEngine) Register(inspector Inspector, scope FeatureScope) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.inspectors[inspector.Feature()] = registration{inspector: inspector, scope: scope}
}

// Features returns the word of every registered producer, sorted. Registration
// is participation, so this IS the set of features that exist: a word the wire
// vocabulary publishes and this does not answer for is a switch nothing serves.
func (e *InspectionEngine) Features() []domain.Feature {
	e.mu.RLock()
	defer e.mu.RUnlock()
	words := make([]domain.Feature, 0, len(e.inspectors))
	for feature := range e.inspectors {
		words = append(words, feature)
	}
	slices.Sort(words)
	return words
}

// SetWorkspaceFeature turns a workspace-scoped feature on or off for the whole
// app and makes every open document agree at once. Turning one OFF pushes the
// empty set for every block that currently carries its marks — the ordinary
// clear, so what was drawn vanishes everywhere without the client learning a
// second way to forget it. Turning one ON re-seeds each open document through
// the same path an open takes. Re-stating what is already true, parameters
// included, does nothing.
func (e *InspectionEngine) SetWorkspaceFeature(feature domain.Feature, enabled bool, parameters map[string]any) error {
	_, err := e.setFeature(featureKey{feature: feature}, ScopeWorkspace, enabled, parameters)
	return err
}

// SetDocumentFeature turns a document-scoped feature on or off for ONE open
// container, and returns the changes an imperative its parameters carried made
// to the container's blocks. A container whose instance ends disables its
// features implicitly.
func (e *InspectionEngine) SetDocumentFeature(uuid string, feature domain.Feature, enabled bool, parameters map[string]any) (Changes, error) {
	if uuid == "" {
		return nil, fmt.Errorf("feature %q: %w", feature, ErrFeatureScope)
	}
	return e.setFeature(featureKey{uuid: uuid, feature: feature}, ScopeDocument, enabled, parameters)
}

// setFeature is the one enablement path both scopes take: refuse what nothing
// serves, record the new state, then either seed or clear.
func (e *InspectionEngine) setFeature(key featureKey, scope FeatureScope, enabled bool, parameters map[string]any) (Changes, error) {
	reg, known := e.registrationFor(key.feature)
	if !known {
		return nil, fmt.Errorf("feature %q: %w", key.feature, ErrUnknownFeature)
	}
	if reg.scope != scope {
		return nil, fmt.Errorf("feature %q is %s-scoped: %w", key.feature, reg.scope, ErrFeatureScope)
	}
	parameters, changes := e.control(key.uuid, reg.inspector, enabled, parameters)

	e.queueMu.Lock()
	held, was := e.enabled[key]
	if was == enabled && (!enabled || reflect.DeepEqual(held, parameters)) {
		e.queueMu.Unlock()
		return changes, nil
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
		return changes, nil
	}
	e.clear(key.uuid, key.feature)
	return changes, nil
}

// control offers an enablement to a producer that acts on its parameters, and
// returns what the engine is to remember: whatever the producer handed back, or
// the parameters unchanged when it takes no part in this.
//
// A panic leaves the parameters as they arrived and the enablement otherwise
// unaffected — a producer that fails to interpret its own imperative must not
// take the switch that turns it on down with it.
func (e *InspectionEngine) control(uuid string, inspector Inspector, enabled bool, parameters map[string]any) (kept map[string]any, changes Changes) {
	controller, acts := inspector.(FeatureController)
	if !acts {
		return parameters, nil
	}
	defer func() {
		if r := recover(); r != nil {
			logger.Error("inspection: Control panicked", "feature", inspector.Feature(), "uuid", uuid, "err", r)
			kept, changes = parameters, nil
		}
	}()
	return controller.Control(uuid, enabled, parameters)
}

// registrationFor returns what is registered under feature, if anything.
func (e *InspectionEngine) registrationFor(feature domain.Feature) (registration, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	reg, known := e.inspectors[feature]
	return reg, known
}

// AbilitiesOf is what can be done with uuid's text: every registered
// inspector's abilities, offered or not by the traits of the container held
// open under uuid. It is nil when nothing is open there.
func (e *InspectionEngine) AbilitiesOf(uuid string) map[domain.AbilityWord]bool {
	inst := e.documents.instanceFor(uuid)
	if inst == nil {
		return nil
	}
	traits := inst.functions.traits(inst)
	e.mu.RLock()
	defer e.mu.RUnlock()
	abilities := map[domain.AbilityWord]bool{}
	for _, reg := range e.inspectors {
		for _, a := range reg.inspector.Abilities() {
			abilities[a.Name] = abilities[a.Name] || traits.Offers(a)
		}
	}
	return abilities
}

// CheckAndPush seeds uuid's pending-check queue with every block the open
// container holds — the trigger when uuid becomes the active container — through
// the same enqueue path a live op takes. It does not push synchronously: the debounced drain that follows is
// the sole place a marks frame is sent, so an open and a burst of typing produce
// marks the same way, and a container that opens clean produces no traffic at
// all. It only queues, so it is cheap enough to call on the goroutine that opens
// the container. A uuid with nothing open is a no-op.
func (e *InspectionEngine) CheckAndPush(uuid string) {
	inst := e.documents.instanceFor(uuid)
	if inst == nil {
		return
	}
	traits := inst.functions.traits(inst)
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
	for _, place := range inst.shadow.TextPlaces() {
		if !queued[place.Root] {
			queued[place.Root] = true
			e.enqueueWith(uuid, traits, place.Root)
		}
	}
}

// RecheckAll queues every block of the active container, exactly as its
// activation does. It is what a feature-owned verb calls when the answer it
// changed is not local to one container — a word accepted, which must stop
// being flagged everywhere; any other container is checked when it becomes
// active.
func (e *InspectionEngine) RecheckAll() {
	if uuid := e.documents.ActiveContainer(); uuid != "" {
		e.CheckAndPush(uuid)
	}
}

// focusChanged checks the focused document again; focus leaving the last
// document asks for nothing.
func (e *InspectionEngine) focusChanged(f FocusChanged) {
	if f.UUID == "" {
		return
	}
	e.CheckAndPush(f.UUID)
}

// enqueue marks top-level block blockID as due a recompute for uuid and
// (re)arms the container's debounce timer. It is the sole intake to the
// pending-check queue: CheckAndPush's seed and EditorService's changes both
// reach it, and nothing else does. A uuid with nothing open, or that is not
// the active container, queues nothing.
func (e *InspectionEngine) enqueue(uuid, blockID string) {
	inst := e.documents.instanceFor(uuid)
	if inst == nil {
		return
	}
	e.enqueueWith(uuid, inst.functions.traits(inst), blockID)
}

// enqueueWith is enqueue for a container whose traits the caller has read. Repeat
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
	if uuid != e.documents.ActiveContainer() {
		return
	}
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
		if a.Name == domain.AbilityWord(inspector.Feature()) {
			return a
		}
	}
	return domain.Ability{Name: domain.AbilityWord(inspector.Feature())}
}

// closeDocument drops uuid's queue, cancels its timer and forgets every
// document-scoped feature it had switched on. Called from editorService.Close: a
// container that closes mid-debounce must not drain after — there is no open container
// left to read and no client left to push to — and its closing is the
// implicit disable for everything scoped to it.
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
func (e *InspectionEngine) clear(uuid string, feature domain.Feature) {
	notifier := e.events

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
			notifier.Publish(Marks{UUID: c.uuid, Feature: feature, Complete: true, Blocks: c.blocks})
			continue
		}
		for _, b := range c.blocks {
			notifier.Publish(Marks{UUID: c.uuid, Feature: feature, Complete: false, Blocks: []domain.BlockMarks{b}})
		}
	}
}

// drain is the pending-check queue's one consumer: for every block id queued
// for uuid, recompute what each enabled feature says about every block
// that bears text in it, at any depth, and decide what to push. A block absent
// from the container (deleted before the timer fired) is forgotten. A block that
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
	inst := e.documents.instanceFor(uuid)
	if inst == nil {
		return
	}
	traits := inst.functions.traits(inst)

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
	notifier := e.events

	// Only the queued blocks are copied and read. A queued id that names a child
	// is inspected through the top-level block holding it.
	var queued []domain.SieveBlock
	seen := map[string]bool{}
	for blockID := range pending {
		blk, present := inst.shadow.SnapshotHolder(blockID)
		if !present {
			e.forget(q, blockID)
			continue
		}
		if !seen[blk.ID] {
			seen[blk.ID] = true
			queued = append(queued, blk)
		}
	}
	bearers := e.documents.registry.TextBearers(queued)

	// A feature switched off mid-drain has already had its clears sent, so the
	// rest of this batch's marks for it would arrive after the clear that was
	// meant to be the client's last word. Every OTHER feature carries on.
	abandoned := map[domain.Feature]bool{}
	found := map[domain.Feature]map[string][]domain.TextMark{}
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
	order := inst.shadow.TextPlaces()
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
func (e *InspectionEngine) push(uuid string, feature domain.Feature, blockID, root string, q *inspectionQueue, marks []domain.TextMark, notifier domain.EventPublisher) bool {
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
		notifier.Publish(Marks{UUID: uuid, Feature: feature, Complete: false, Blocks: []domain.BlockMarks{{BlockID: blockID, Marks: marks}}})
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
func (e *InspectionEngine) pushWhole(uuid string, feature domain.Feature, q *inspectionQueue, found map[string][]domain.TextMark, order []block.TextPlace, notifier domain.EventPublisher) {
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
		notifier.Publish(Marks{UUID: uuid, Feature: feature, Complete: true, Blocks: result})
	}
}

// enabledLocked reports whether feature is on for uuid, under either scope.
// Callers hold queueMu.
func (e *InspectionEngine) enabledLocked(uuid string, feature domain.Feature) bool {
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
