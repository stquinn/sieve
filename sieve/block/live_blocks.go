package block

import (
	"fmt"
	"sync"
	"time"

	"sieve/sieve/domain"
)

// LiveBlocks is the live, ordered block list of one open container, the lock
// that guards it, and the job protocol run against it: a block's job is claimed,
// patched, written into and recovered through these methods and no others.
//
// It is the sole owner of its data and its mutex: every read or write that
// needs the lock is a method here, taken under mu internally. A container type
// that embeds it guards its own state with the same mu, so one open container
// has one lock. Nothing outside package block takes it.
type LiveBlocks struct {
	// Blocks is the authoritative ordered block list, held directly.
	Blocks []domain.SieveBlock
	// registry is the processors of the container's library, by which a block's
	// children are found. Set by the container's constructor.
	registry *Registry
	mu       tellingMutex
	// changed is the owner's hook, set at construction, called under mu after
	// PatchBlock and MergeBlock change the list and after no other method. Nil
	// is a no-op. What it leaves with mu.tellOnUnlock is told once mu is
	// released.
	changed func()
}

// tellingMutex is a mutex whose holder can leave something to be told once it is
// released. Every release goes through Unlock, so nothing left to tell is told
// late or by another holder.
type tellingMutex struct {
	mu sync.Mutex
	// toTell is what Unlock calls once the mutex is released, nil when there is
	// nothing to tell. Guarded by mu.
	toTell func()
}

// Lock takes the mutex.
func (m *tellingMutex) Lock() { m.mu.Lock() }

// tellOnUnlock has Unlock call tell once it has released the mutex, in place of
// whatever was to be told before. The caller holds the mutex.
func (m *tellingMutex) tellOnUnlock(tell func()) { m.toTell = tell }

// Unlock releases the mutex, then calls what tellOnUnlock left while it was
// held, on the calling goroutine, before it returns: what is told may take the
// mutex again.
func (m *tellingMutex) Unlock() {
	tell := m.toTell
	m.toTell = nil
	m.mu.Unlock()
	if tell != nil {
		tell()
	}
}

// notifyChanged calls the owner's hook. Caller holds l.mu.
func (l *LiveBlocks) notifyChanged() {
	if l.changed != nil {
		l.changed()
	}
}

// MergeBlock creates or patches the named block — a top-level block or an
// element of one — applying the merge semantic
// (SieveBlock.Merge: attrs additive, aliases replaced when present). For a new id
// it appends a fresh block. kind is only used when creating the entry; subsequent
// merges preserve the existing Kind.
func (l *LiveBlocks) MergeBlock(patch domain.SieveBlock) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b := l.findBlock(patch.ID); b != nil {
		b.Merge(patch)
	} else {
		nb := domain.SieveBlock{ID: patch.ID, Kind: patch.Kind}
		nb.Merge(patch)
		l.Blocks = append(l.Blocks, nb)
	}
	l.notifyChanged()
}

// PatchBlock merges patch into the block it names — a top-level block or an
// element of one — and drops from it the attrs named in deletes, when the list
// still holds it and, when patch names a kind, the block is still of that kind,
// and reports whether it did; the check and both writes are one taking of the
// lock. Unlike MergeBlock it never creates one: a job's result for a block that
// has since gone, or has since been turned into a block of another kind, has
// nowhere to land.
func (l *LiveBlocks) PatchBlock(patch domain.SieveBlock, deletes ...string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.patch(patch, deletes...) {
		return false
	}
	l.notifyChanged()
	return true
}

// patch is PatchBlock without the owner's hook. Caller holds l.mu.
func (l *LiveBlocks) patch(patch domain.SieveBlock, deletes ...string) bool {
	b := l.findBlock(patch.ID)
	if b == nil || (patch.Kind != "" && patch.Kind != b.Kind) {
		return false
	}
	b.Merge(patch)
	for _, k := range deletes {
		delete(b.Attrs, k)
	}
	return true
}

// Requeue makes the block id — a top-level block or an element of one —
// PENDING again, its createdAt now and its error cleared, so that its job runs
// again once claimed. A block the list does not hold is refused.
func (l *LiveBlocks) Requeue(id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.patch(l.requeued(id)) {
		return fmt.Errorf("holds no such block %q", id)
	}
	return nil
}

// requeued is the patch Requeue merges into the block id.
func (l *LiveBlocks) requeued(id string) domain.SieveBlock {
	return domain.SieveBlock{ID: id, Attrs: map[string]interface{}{
		"status":    string(domain.BlockStatusPending),
		"createdAt": time.Now().UTC().Format(time.RFC3339),
		"error":     "",
	}}
}

// IndexOfBlock returns the top-level position of id, or -1 if the list does not
// hold it. Caller must NOT hold l.mu.
func (l *LiveBlocks) IndexOfBlock(id string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.Blocks {
		if l.Blocks[i].ID == id {
			return i
		}
	}
	return -1
}

// BlockIDs returns the top-level child ids in order — the container's order as
// a value, without the blocks hanging off it.
func (l *LiveBlocks) BlockIDs() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, len(l.Blocks))
	for i, b := range l.Blocks {
		ids[i] = b.ID
	}
	return ids
}

// findBlock returns a pointer to the block with the given ID within the live
// list — a top-level block or an element of one — or nil. ASSUMES l.mu is held
// by the caller. A top-level pointer aliases the live slice; an element's
// carries the attrs map stored in its parent's payload, so an attr written
// through it lands in what the parent persists, and nothing else of it does.
func (l *LiveBlocks) findBlock(id string) *domain.SieveBlock {
	b, _ := l.locate(l.Blocks, id)
	return b
}

// locate finds the block id among blocks — at the top level, or as an element
// of one, at any depth — and returns it with the top-level block that is it or
// holds it, or nil. A top-level block is preferred to an element of the same id,
// and is found without reading any block's elements. Caller holds l.mu when
// blocks is the live list.
func (l *LiveBlocks) locate(blocks []domain.SieveBlock, id string) (found, top *domain.SieveBlock) {
	for i := range blocks {
		if blocks[i].ID == id {
			return &blocks[i], &blocks[i]
		}
	}
	found, holders := l.registry.Find(blocks, id)
	if found == nil {
		return nil, nil
	}
	return found, holders[0]
}

// SnapshotHolder returns a deep copy of the top-level block that is id or holds
// it as an element, or false if the list holds neither. It is the block a
// change to an element is told to the client as.
func (l *LiveBlocks) SnapshotHolder(id string) (domain.SieveBlock, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, top := l.locate(l.Blocks, id); top != nil {
		return top.Clone(), true
	}
	return domain.SieveBlock{}, false
}

// SnapshotBlock returns a deep copy of the block with id — a top-level block or
// an element of one — sharing no map or slice with the live list
// (domain.SieveBlock.Clone), or false if absent. The copy is safe to read and
// mutate outside the lock.
func (l *LiveBlocks) SnapshotBlock(id string) (domain.SieveBlock, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.findBlock(id)
	if b == nil {
		return domain.SieveBlock{}, false
	}
	return b.Clone(), true
}

// SnapshotBlocks returns a DEEP copy of the live list, sharing no map or slice
// with it (domain.SieveBlock.Clone). The copy is therefore safe to read after
// the lock is released, even while a concurrent job mutates the live list —
// callers (FrontendBlocks, status polls) must not race the live Attrs maps,
// which an aliased copy would.
func (l *LiveBlocks) SnapshotBlocks() []domain.SieveBlock {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]domain.SieveBlock, len(l.Blocks))
	for i := range l.Blocks {
		out[i] = l.Blocks[i].Clone()
	}
	return out
}

// PendingHeld returns the ids of the block id — a top-level block or an element
// of one — and of every block it holds at any depth, each that is PENDING, in
// Walk's order: the block before its children. It is read under the lock, so a
// job patching any of them meanwhile is not raced; none if the list does not
// hold id.
func (l *LiveBlocks) PendingHeld(id string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.findBlock(id)
	if b == nil {
		return nil
	}
	var pending []string
	for held := range l.registry.Walk([]domain.SieveBlock{*b}) {
		if held.Status() == domain.BlockStatusPending {
			pending = append(pending, held.ID)
		}
	}
	return pending
}

// JobDeadlineAttr is the attr stamping, RFC 3339, when a DISPATCHED block's job
// is given up for lost if the jobs Go reports (services.JobsSnapshot) do not
// hold it, active or queued: the block is then stale, and its job is offered to
// be run again. A DISPATCHED block without it is stale whenever its job is not
// reported. It is written by the claim (TryDispatch) and read by the page only.
const JobDeadlineAttr = "jobDeadline"

// JobAttr is the attr carrying the id of a block's job (services.Job) from its
// claim (TryDispatch) until the job settles: how the job of a block is found
// to stop it, and how the page finds the block's job among those Go reports.
const JobAttr = "jobId"

// TryDispatch atomically transitions the block from PENDING to DISPATCHED,
// carrying job (JobAttr), stamped JobDeadlineAttr with deadline, and returns a deep copy of the
// now-DISPATCHED block. Returns false (no change) if the block is absent or not
// PENDING — so the caller dispatches a job exactly once even under concurrent
// calls.
func (l *LiveBlocks) TryDispatch(id, job string, deadline time.Time) (domain.SieveBlock, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.claim(id, job, deadline)
}

// claim is TryDispatch with l.mu held by the caller.
func (l *LiveBlocks) claim(id, job string, deadline time.Time) (domain.SieveBlock, bool) {
	b := l.findBlock(id)
	if b == nil || b.Status() != domain.BlockStatusPending {
		return domain.SieveBlock{}, false
	}
	b.Attrs["status"] = string(domain.BlockStatusDispatched)
	b.Attrs[JobAttr] = job
	b.Attrs[JobDeadlineAttr] = deadline.UTC().Format(time.RFC3339)
	return b.Clone(), true
}

// AppendElement adds el to the end of the element list the block with id holds
// under key, or makes it the whole list when startOver is set, and returns a deep
// copy of the block as it now stands. It refuses a block that is absent or whose
// job is not running: elements are written into a slot only while its block is
// being answered. It does not call the owner's hook; the job's end saves.
func (l *LiveBlocks) AppendElement(id, key string, el domain.SieveBlock, startOver bool) (domain.SieveBlock, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.appendElement(id, key, el, startOver)
}

// appendElement is AppendElement. Caller holds l.mu.
func (l *LiveBlocks) appendElement(id, key string, el domain.SieveBlock, startOver bool) (domain.SieveBlock, error) {
	b := l.findBlock(id)
	if b == nil {
		return domain.SieveBlock{}, fmt.Errorf("block %q is not in this document", id)
	}
	if status := b.Status(); status != domain.BlockStatusDispatched {
		return domain.SieveBlock{}, fmt.Errorf("block %q is not being answered (status %s)", id, status)
	}
	var list domain.Elements
	if !startOver {
		list = append(list, domain.DecodeElements(b.Attrs[key])...)
	}
	b.SetElements(key, append(list, el))
	return b.Clone(), nil
}

// UpdateJobs brings the job of every block of the list up to date, top-level
// blocks and their elements at any depth, in one walk under the lock
// (Registry.Walk), and returns the ids of the blocks whose jobs are now due, in
// the walk's order:
//
//   - a stuck block (stuck) is made PENDING again;
//   - a block neither PENDING nor DISPATCHED whose kind reports it out of date
//     (Registry.OutOfDate) is made PENDING as Requeue makes it;
//   - every block PENDING after that is due, whether it was made so here or was
//     left PENDING with no run.
//
// Nothing is claimed: the caller claims each due block's run. Used when a
// container is opened, and when something outside its blocks that a kind's
// result depends on has changed.
func (l *LiveBlocks) UpdateJobs(threshold time.Duration, running func(id string) bool) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var due []string
	for blk := range l.registry.Walk(l.Blocks) {
		switch status := blk.Status(); {
		case l.stuck(blk, threshold, running):
			blk.Attrs["status"] = string(domain.BlockStatusPending)
		case !status.Running() && l.registry.OutOfDate(*blk):
			blk.Merge(l.requeued(blk.ID))
		}
		if blk.Status() == domain.BlockStatusPending {
			due = append(due, blk.ID)
		}
	}
	return due
}

// resetStuck makes every stuck block of the list (stuck), top-level or an
// element at any depth, PENDING again, and returns their ids. Caller holds l.mu.
func (l *LiveBlocks) resetStuck(threshold time.Duration, running func(id string) bool) []string {
	var reset []string
	for blk := range l.registry.Walk(l.Blocks) {
		if l.stuck(blk, threshold, running) {
			blk.Attrs["status"] = string(domain.BlockStatusPending)
			reset = append(reset, blk.ID)
		}
	}
	return reset
}

// stuck reports whether blk is DISPATCHED with no run behind it: dispatched
// longer ago than threshold, and its job (JobAttr) not reported still running
// in this process by running (which may be nil). A block is measured from its dispatchedAt when it
// has one, so time spent queued does not count, otherwise from its createdAt; a
// block with neither is stuck. Caller holds l.mu.
func (l *LiveBlocks) stuck(blk *domain.SieveBlock, threshold time.Duration, running func(id string) bool) bool {
	if blk.Status() != domain.BlockStatusDispatched || (running != nil && running(blk.StringAttr(JobAttr))) {
		return false
	}
	since := blk.StringAttr(DispatchedAtAttr)
	if since == "" {
		since = blk.StringAttr("createdAt")
	}
	if since == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, since)
	return err == nil && time.Since(t) > threshold
}

// JobHolder is what a block's job runs against: the live blocks of one open
// container, through the job protocol, and the snapshot a job is described
// from. Every method takes the holder's lock itself; a caller holds none.
type JobHolder interface {
	TryDispatch(id, job string, deadline time.Time) (domain.SieveBlock, bool)
	Requeue(id string) error
	SnapshotBlock(id string) (domain.SieveBlock, bool)
	SnapshotHolder(id string) (domain.SieveBlock, bool)
	// PendingHeld returns the ids of the PENDING blocks among id and the blocks
	// it holds, read under the holder's lock (LiveBlocks.PendingHeld).
	PendingHeld(id string) []string
	PatchBlock(patch domain.SieveBlock, deletes ...string) bool
	AppendElement(id, key string, el domain.SieveBlock, startOver bool) (domain.SieveBlock, error)
	// UpdateJobs brings the jobs of the holder's blocks up to date, as the
	// holder's container allows, and returns the ids of the blocks whose jobs
	// are now due, for the caller to claim (LiveBlocks.UpdateJobs).
	UpdateJobs(threshold time.Duration, running func(id string) bool) []string
	// SnapshotForJob returns, under one lock, a deep copy of the block blockID —
	// a top-level block or an element of one — and an immutable view of the
	// whole container, or false if the block is absent.
	SnapshotForJob(blockID string) (domain.SieveBlock, ContainerView, bool)
}

// TextPlaces is where every block of the live list that bears text sits
// (Registry.TextPlaces), read under the lock without copying a block.
func (l *LiveBlocks) TextPlaces() []TextPlace {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.registry.TextPlaces(l.Blocks)
}
