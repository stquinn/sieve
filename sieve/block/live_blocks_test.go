package block

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"sieve/sieve/domain"
)

// LiveBlocks unit tests (white-box: same package). They exercise list mechanics
// that serialize nothing; a test that needs a block holding children registers a
// parent kind.

func TestLiveBlocks_mergeBlockCreatesEntry(t *testing.T) {
	live := &LiveBlocks{registry: NewRegistry()}

	live.MergeBlock(domain.SieveBlock{
		Kind:  "code",
		ID:    "cb-0001",
		Attrs: map[string]interface{}{"id": "cb-0001", "source": "fmt.Println()"},
	})

	blk := live.findBlock("cb-0001")
	if blk == nil {
		t.Fatal("expected block cb-0001 to exist")
	}
	if blk.Kind != "code" {
		t.Errorf("expected Kind=code, got %q", blk.Kind)
	}
}

func TestLiveBlocks_mergeBlockMergesAttrs(t *testing.T) {
	live := &LiveBlocks{Blocks: []domain.SieveBlock{
		{ID: "cb-0001", Kind: "code", Attrs: map[string]interface{}{
			"id": "cb-0001", "source": "old", "language": "unknown",
		}},
	}, registry: NewRegistry()}

	live.MergeBlock(domain.SieveBlock{
		Kind:  "code",
		ID:    "cb-0001",
		Attrs: map[string]interface{}{"language": "python", "status": "COMPLETE"},
	})

	blk := live.findBlock("cb-0001")
	if blk.Attrs["source"] != "old" {
		t.Errorf("expected source to be preserved, got %v", blk.Attrs["source"])
	}
	if blk.Attrs["language"] != "python" {
		t.Errorf("expected language=python, got %v", blk.Attrs["language"])
	}
	if blk.Status() != domain.BlockStatusComplete {
		t.Errorf("expected status merged, got %v", blk.Attrs["status"])
	}
}

// The owner hears a change through its hook from PatchBlock and MergeBlock, the
// mutations a document arms its autosave for, and from nothing else: claiming,
// writing an answer element and bringing jobs up to date leave
// the hook alone.
func TestLiveBlocks_hookFiresOnlyForPatchAndMerge(t *testing.T) {
	for _, tc := range []struct {
		name string
		op   func(l *LiveBlocks)
		want int
	}{
		{"MergeBlock into a held block", func(l *LiveBlocks) {
			l.MergeBlock(domain.SieveBlock{ID: "plain", Attrs: map[string]interface{}{"k": "v"}})
		}, 1},
		{"MergeBlock creating a block", func(l *LiveBlocks) {
			l.MergeBlock(domain.SieveBlock{ID: "new", Kind: "code"})
		}, 1},
		{"PatchBlock on a held block", func(l *LiveBlocks) {
			l.PatchBlock(domain.SieveBlock{ID: "plain", Attrs: map[string]interface{}{"k": "v"}})
		}, 1},
		{"PatchBlock on a block that is gone", func(l *LiveBlocks) {
			l.PatchBlock(domain.SieveBlock{ID: "gone", Attrs: map[string]interface{}{"k": "v"}})
		}, 0},
		{"TryDispatch", func(l *LiveBlocks) { l.TryDispatch("pending", "job", time.Now()) }, 0},
		{"AppendElement", func(l *LiveBlocks) {
			if _, err := l.AppendElement("dispatched", AnswerAttr, domain.SieveBlock{ID: "el", Kind: KindProse}, false); err != nil {
				t.Fatalf("AppendElement: %v", err)
			}
		}, 0},
		{"PatchBlock dropping an attr", func(l *LiveBlocks) { l.PatchBlock(domain.SieveBlock{ID: "plain"}, "k") }, 1},
		{"UpdateJobs", func(l *LiveBlocks) {
			if due := l.UpdateJobs(time.Hour, nil); len(due) != 2 {
				t.Fatalf("UpdateJobs = %v, want the pending block and the stuck one", due)
			}
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fired := 0
			live := &LiveBlocks{
				Blocks: []domain.SieveBlock{
					{ID: "plain", Kind: "code", Attrs: map[string]interface{}{"k": "v"}},
					{ID: "pending", Kind: "code", Attrs: map[string]interface{}{"status": string(domain.BlockStatusPending)}},
					{ID: "dispatched", Kind: "code", Attrs: map[string]interface{}{"status": string(domain.BlockStatusDispatched)}},
				},
				changed:  func() { fired++ },
				registry: NewRegistry()}
			tc.op(live)
			if fired != tc.want {
				t.Errorf("hook fired %d times, want %d", fired, tc.want)
			}
		})
	}
}

// A patch lands on the block it names only while that block is of the kind the
// patch names, when it names one: a job's result for a block since turned into
// another kind is refused and leaves the block as it is. The attrs it drops are
// dropped with it or not at all, a result that only drops included.
func TestLiveBlocks_PatchBlockLandsOnlyOnTheKindItWasMadeFor(t *testing.T) {
	reg := newTestRegistry(newFakeParentProc("fk-parent"))
	for _, tc := range []struct {
		name  string
		patch domain.SieveBlock
		lands bool
		// drops says the result only drops attrs and sets none.
		drops bool
	}{
		{"naming no kind", domain.SieveBlock{ID: "plain"}, true, false},
		{"naming the block's kind", domain.SieveBlock{ID: "plain", Kind: "code"}, true, false},
		{"naming another kind", domain.SieveBlock{ID: "plain", Kind: "smart-image"}, false, false},
		{"naming an element's kind", domain.SieveBlock{ID: "child-1", Kind: "fk-child"}, true, false},
		{"naming another kind for an element", domain.SieveBlock{ID: "child-1", Kind: "code"}, false, false},
		{"only dropping, naming the block's kind", domain.SieveBlock{ID: "plain", Kind: "code"}, true, true},
		{"only dropping, naming another kind", domain.SieveBlock{ID: "plain", Kind: "smart-image"}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live := &LiveBlocks{Blocks: []domain.SieveBlock{
				{ID: "plain", Kind: "code", Attrs: map[string]interface{}{"status": string(domain.BlockStatusDispatched), "hint": "a hint"}},
				parentBlock("fk-parent", element("fk-child", map[string]interface{}{"id": "child-1", "status": string(domain.BlockStatusDispatched), "hint": "a hint"})),
			}, registry: reg}
			if !tc.drops {
				tc.patch.Attrs = map[string]interface{}{"status": string(domain.BlockStatusComplete), "summary": "a result"}
			}
			if landed := live.PatchBlock(tc.patch, "hint"); landed != tc.lands {
				t.Errorf("PatchBlock = %v, want %v", landed, tc.lands)
			}
			got, _ := live.SnapshotBlock(tc.patch.ID)
			_, hinted := got.Attrs["hint"]
			if (!tc.drops && (got.StringAttr("summary") == "a result") != tc.lands) || hinted == tc.lands {
				t.Errorf("the block is %v", got.Attrs)
			}
		})
	}
}

// The PENDING blocks among a block and those it holds are read in Walk's order,
// the block before its children, under the lock: a job patching a child
// meanwhile races nothing.
func TestLiveBlocks_PendingHeld(t *testing.T) {
	reg := newTestRegistry(newFakeParentProc("fk-parent"))
	fresh := func() *LiveBlocks {
		parent := parentBlock("fk-parent",
			element("fk-child", map[string]interface{}{"id": "child-1", "status": string(domain.BlockStatusPending)}),
			element("fk-child", map[string]interface{}{"id": "child-2", "status": string(domain.BlockStatusComplete)}))
		parent.Attrs["status"] = string(domain.BlockStatusPending)
		return &LiveBlocks{Blocks: []domain.SieveBlock{parent, {ID: "plain", Kind: "code", Attrs: map[string]interface{}{}}}, registry: reg}
	}
	for _, tc := range []struct {
		id   string
		want []string
	}{
		{"parent-1", []string{"parent-1", "child-1"}},
		{"child-1", []string{"child-1"}},
		{"child-2", nil},
		{"plain", nil},
		{"gone", nil},
	} {
		t.Run(tc.id, func(t *testing.T) {
			if got := fresh().PendingHeld(tc.id); !slices.Equal(got, tc.want) {
				t.Errorf("PendingHeld(%s) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
	t.Run("while a job patches a child", func(t *testing.T) {
		live := fresh()
		done := make(chan struct{})
		go func() {
			defer close(done)
			for i := 0; i < 200; i++ {
				live.PatchBlock(domain.SieveBlock{ID: "child-2", Attrs: map[string]interface{}{"progress": i}})
			}
		}()
		for i := 0; i < 200; i++ {
			live.PendingHeld("parent-1")
		}
		<-done
	})
}

// A claim makes the block DISPATCHED and stamps it with the deadline it was
// given; a block that is not PENDING is not claimed and keeps what it had.
func TestLiveBlocks_TryDispatchStampsTheDeadline(t *testing.T) {
	deadline := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		status domain.BlockStatus
		want   bool
	}{
		{domain.BlockStatusPending, true},
		{domain.BlockStatusDispatched, false},
		{domain.BlockStatusComplete, false},
	} {
		t.Run(string(tc.status), func(t *testing.T) {
			live := &LiveBlocks{Blocks: []domain.SieveBlock{{ID: "b", Kind: "code", Attrs: map[string]interface{}{"status": string(tc.status)}}}, registry: NewRegistry()}
			claimed, ok := live.TryDispatch("b", "job", deadline)
			if ok != tc.want {
				t.Fatalf("TryDispatch claimed = %v, want %v", ok, tc.want)
			}
			stamp, _ := live.Blocks[0].Attrs[JobDeadlineAttr].(string)
			if !tc.want {
				if stamp != "" {
					t.Errorf("an unclaimed block was stamped %q", stamp)
				}
				return
			}
			if claimed.Status() != domain.BlockStatusDispatched || stamp != "2026-12-16T10:00:00Z" || claimed.StringAttr(JobDeadlineAttr) != stamp {
				t.Errorf("claimed %v with deadline %q, want DISPATCHED stamped 2026-12-16T10:00:00Z", claimed.Attrs, stamp)
			}
		})
	}
}

func TestLiveBlocks_nilHookIsANoOp(t *testing.T) {
	live := &LiveBlocks{Blocks: []domain.SieveBlock{{ID: "b", Kind: "code", Attrs: map[string]interface{}{}}}, registry: NewRegistry()}
	if !live.PatchBlock(domain.SieveBlock{ID: "b", Attrs: map[string]interface{}{"k": "v"}}) {
		t.Fatal("PatchBlock did not land on a held block")
	}
	live.MergeBlock(domain.SieveBlock{ID: "c", Kind: "code"})
}

// A snapshot shares no map with the live list: a child's job writing the child
// through the list, under its lock, while the parent's snapshot is read outside
// it, reaches neither the snapshot nor the race detector.
func TestLiveBlocks_SnapshotSharesNothingWithTheLiveList(t *testing.T) {
	reg := newTestRegistry(newFakeParentProc("fk-parent"))
	for _, tc := range []struct {
		name string
		take func(l *LiveBlocks) (domain.SieveBlock, bool)
	}{
		{"SnapshotHolder of the child", func(l *LiveBlocks) (domain.SieveBlock, bool) { return l.SnapshotHolder("child-1") }},
		{"SnapshotBlock of the parent", func(l *LiveBlocks) (domain.SieveBlock, bool) { return l.SnapshotBlock("parent-1") }},
		{"SnapshotBlocks", func(l *LiveBlocks) (domain.SieveBlock, bool) { return l.SnapshotBlocks()[0], true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live := &LiveBlocks{Blocks: []domain.SieveBlock{parentBlock("fk-parent",
				element("fk-child", map[string]interface{}{"id": "child-1", "status": string(domain.BlockStatusDispatched)}))}, registry: reg}
			snap, ok := tc.take(live)
			if !ok {
				t.Fatal("no snapshot")
			}

			done := make(chan struct{})
			go func() {
				defer close(done)
				for i := 0; i < 200; i++ {
					live.PatchBlock(domain.SieveBlock{ID: "child-1", Attrs: map[string]interface{}{"progress": i}})
				}
			}()
			for i := 0; i < 200; i++ {
				if _, err := json.Marshal(snap); err != nil {
					t.Fatalf("Marshal: %v", err)
				}
			}
			<-done

			child := snap.Elements(QuestionAttr)[0]
			if _, leaked := child.Attrs["progress"]; leaked {
				t.Errorf("a write to the live child reached the snapshot: %v", child.Attrs)
			}
		})
	}
}

// A dispatched block is measured from when it was claimed, not when it was
// asked: one that waited in a queue is not stuck the moment it starts.
func TestLiveBlocks_UpdateJobsMeasuresStuckFromDispatch(t *testing.T) {
	old := time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)
	fresh := time.Now().UTC().Format(time.RFC3339)
	for _, tc := range []struct {
		name  string
		attrs map[string]interface{}
		stuck bool
	}{
		{"asked long ago, just claimed", map[string]interface{}{"createdAt": old, DispatchedAtAttr: fresh}, false},
		{"claimed long ago", map[string]interface{}{"createdAt": fresh, DispatchedAtAttr: old}, true},
		{"asked long ago, never stamped", map[string]interface{}{"createdAt": old}, true},
		{"neither", map[string]interface{}{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.attrs["status"] = string(domain.BlockStatusDispatched)
			live := &LiveBlocks{Blocks: []domain.SieveBlock{{ID: "b", Kind: "code", Attrs: tc.attrs}}, registry: NewRegistry()}
			if due := live.UpdateJobs(time.Hour, nil); (len(due) == 1) != tc.stuck {
				t.Errorf("UpdateJobs = %v, want stuck %v", due, tc.stuck)
			}
		})
	}
}

// Bringing jobs up to date walks every block, children at any depth: a block
// its kind reports out of date is armed PENDING, stamped now with its error
// cleared, unless it is PENDING or DISPATCHED already; a stuck block is made
// PENDING; and every block then PENDING is due, in the walk's order, including
// one left PENDING with no run. An up-to-date block and one whose run is live
// are left as they are.
func TestLiveBlocks_UpdateJobs(t *testing.T) {
	reg := newTestRegistry(newFakeParentProc("fk-parent"), datedProc())
	const stamp = "2020-01-01T00:00:00Z"
	dated := func(id string, status domain.BlockStatus, madeFor string) map[string]interface{} {
		return map[string]interface{}{"id": id, "status": string(status), JobAttr: "job-" + id, fakeDatedAttr: madeFor, "createdAt": stamp, "error": "it failed"}
	}
	top := func(attrs map[string]interface{}) domain.SieveBlock {
		return domain.SieveBlock{ID: attrs["id"].(string), Kind: fakeDatedKind, Attrs: attrs}
	}
	held := func(kind string, attrs map[string]interface{}) domain.SieveBlock {
		return parentBlock("fk-parent", element(kind, attrs))
	}
	for _, tc := range []struct {
		name    string
		block   domain.SieveBlock
		running bool
		id      string
		status  domain.BlockStatus
		armed   bool // stamped anew, its error cleared
	}{
		{"an out-of-date block that failed", top(dated("b", domain.BlockStatusError, "then")), false, "b", domain.BlockStatusPending, true},
		{"an out-of-date block", top(dated("b", domain.BlockStatusComplete, "then")), false, "b", domain.BlockStatusPending, true},
		{"an up-to-date block", top(dated("b", domain.BlockStatusComplete, fakeDatedNow)), false, "b", domain.BlockStatusComplete, false},
		{"an out-of-date child", held(fakeDatedKind, dated("child-1", domain.BlockStatusComplete, "then")), false, "child-1", domain.BlockStatusPending, true},
		{"an up-to-date child", held(fakeDatedKind, dated("child-1", domain.BlockStatusComplete, fakeDatedNow)), false, "child-1", domain.BlockStatusComplete, false},
		{"an out-of-date block already PENDING", top(dated("b", domain.BlockStatusPending, "then")), false, "b", domain.BlockStatusPending, false},
		{"an out-of-date block whose run is live", top(dated("b", domain.BlockStatusDispatched, "then")), true, "b", domain.BlockStatusDispatched, false},
		{"a child left PENDING", held("fk-child", map[string]interface{}{"id": "child-1", "status": string(domain.BlockStatusPending), "createdAt": stamp}), false, "child-1", domain.BlockStatusPending, false},
		{"a stuck child", held("fk-child", map[string]interface{}{"id": "child-1", "status": string(domain.BlockStatusDispatched), "createdAt": stamp}), false, "child-1", domain.BlockStatusPending, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live := &LiveBlocks{Blocks: []domain.SieveBlock{tc.block}, registry: reg}
			running := func(job string) bool { return tc.running && job == "job-"+tc.id }
			due := live.UpdateJobs(time.Hour, running)

			blk := live.findBlock(tc.id)
			if blk.Status() != tc.status {
				t.Errorf("status = %s, want %s", blk.Status(), tc.status)
			}
			var want []string
			if tc.status == domain.BlockStatusPending {
				want = []string{tc.id}
			}
			if !slices.Equal(due, want) {
				t.Errorf("due = %v, want %v", due, want)
			}
			stamped := blk.StringAttr("createdAt") != stamp
			if cleared := blk.Attrs["error"] == ""; stamped != tc.armed || (tc.armed && !cleared) {
				t.Errorf("createdAt %q, error %q; want armed %v", blk.StringAttr("createdAt"), blk.Attrs["error"], tc.armed)
			}
		})
	}
}
