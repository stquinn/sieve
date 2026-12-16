package block

import (
	"slices"
	"testing"

	"sieve/ident"
	"sieve/sieve/domain"
)

func TestMigrate_UpgradesLegacyIDs(t *testing.T) {
	in := []domain.SieveBlock{
		{ID: "pr-aaaa", Kind: KindProse, Attrs: map[string]interface{}{"id": "pr-aaaa", "content": "one"}},
		{ID: "pr-bbbb", Kind: KindProse, Attrs: map[string]interface{}{"id": "pr-bbbb", "content": "two"}},
	}
	out, changed := NewBlockIdentityMigrator(NewRegistry(), false).Migrate(in)
	if !changed {
		t.Fatal("changed = false for a legacy tree")
	}
	for i, b := range out {
		if !ident.Valid(b.ID) {
			t.Fatalf("block %d id %q not upgraded", i, b.ID)
		}
		if b.Attrs["id"] != b.ID {
			t.Fatalf("block %d two-sided invariant broken: ID=%q Attrs[id]=%v", i, b.ID, b.Attrs["id"])
		}
	}
	if out[0].ID == out[1].ID {
		t.Fatal("both blocks got the same uuid")
	}
	if in[0].ID != "pr-aaaa" || in[0].Attrs["id"] != "pr-aaaa" {
		t.Fatal("Migrate mutated its input — undo and the caller's snapshot depend on it not doing that")
	}
	if out[0].Content() != "one" || out[1].Content() != "two" {
		t.Fatal("payload lost during re-identification")
	}
}

func TestMigrate_CreatesNoAliases(t *testing.T) {
	out, _ := NewBlockIdentityMigrator(NewRegistry(), false).Migrate([]domain.SieveBlock{
		{ID: "pr-aaaa", Kind: KindProse, Attrs: map[string]interface{}{"id": "pr-aaaa"}},
	})
	if len(out[0].Aliases) != 0 {
		t.Fatalf("migration invented aliases: %v", out[0].Aliases)
	}
}

func TestMigrate_PreservesExistingAliases(t *testing.T) {
	out, _ := NewBlockIdentityMigrator(NewRegistry(), false).Migrate([]domain.SieveBlock{
		{ID: "pr-aaaa", Kind: KindProse, Attrs: map[string]interface{}{"id": "pr-aaaa"},
			Aliases: []string{"the-opening-para"}},
	})
	if len(out[0].Aliases) != 1 || out[0].Aliases[0] != "the-opening-para" {
		t.Fatalf("declared alias lost: %v", out[0].Aliases)
	}
}

func TestMigrate_RewritesRefs(t *testing.T) {
	in := []domain.SieveBlock{
		{ID: "pr-aaaa", Kind: KindProse, Attrs: map[string]interface{}{"id": "pr-aaaa", "content": "target"}},
		{ID: "ai-bbbb", Kind: "ai-block", Attrs: map[string]interface{}{"id": "ai-bbbb", "ref": "pr-aaaa"}},
	}
	out, _ := NewBlockIdentityMigrator(NewRegistry(), false).Migrate(in)
	if got := out[1].Ref(); got != out[0].ID {
		t.Fatalf("ref = %q, want the target's new id %q", got, out[0].ID)
	}
}

func TestMigrate_RewritesMultiRefsAndLeavesUnknownAlone(t *testing.T) {
	in := []domain.SieveBlock{
		{ID: "pr-aaaa", Kind: KindProse, Attrs: map[string]interface{}{"id": "pr-aaaa"}},
		{ID: "ai-bbbb", Kind: "ai-block", Attrs: map[string]interface{}{"id": "ai-bbbb", "ref": "pr-aaaa, pr-gone"}},
	}
	out, _ := NewBlockIdentityMigrator(NewRegistry(), false).Migrate(in)
	want := out[0].ID + ",pr-gone"
	if got := out[1].Ref(); got != want {
		t.Fatalf("ref = %q, want %q (unresolved token preserved verbatim)", got, want)
	}
}

func TestMigrate_IsIdempotent(t *testing.T) {
	in := []domain.SieveBlock{
		{ID: "pr-aaaa", Kind: KindProse, Attrs: map[string]interface{}{"id": "pr-aaaa"}},
		{ID: "ai-bbbb", Kind: "ai-block", Attrs: map[string]interface{}{"id": "ai-bbbb", "ref": "pr-aaaa"}},
	}
	once, _ := NewBlockIdentityMigrator(NewRegistry(), false).Migrate(in)
	twice, changed := NewBlockIdentityMigrator(NewRegistry(), false).Migrate(once)
	if changed {
		t.Fatal("second pass reported changed = true")
	}
	for i := range once {
		if once[i].ID != twice[i].ID || once[i].Ref() != twice[i].Ref() {
			t.Fatalf("block %d not stable across passes: %+v vs %+v", i, once[i], twice[i])
		}
	}
}

// The 50%-collision case this issue exists for: two blocks minted the same short
// handle. Each must end up distinct, and refs must bind to the FIRST in document
// order — the pre-migration resolution order.
func TestMigrate_LegacyDuplicateHandleBindsFirstWins(t *testing.T) {
	in := []domain.SieveBlock{
		{ID: "pr-dup", Kind: KindProse, Attrs: map[string]interface{}{"id": "pr-dup", "content": "first"}},
		{ID: "pr-dup", Kind: KindProse, Attrs: map[string]interface{}{"id": "pr-dup", "content": "second"}},
		{ID: "ai-cccc", Kind: "ai-block", Attrs: map[string]interface{}{"id": "ai-cccc", "ref": "pr-dup"}},
	}
	out, _ := NewBlockIdentityMigrator(NewRegistry(), false).Migrate(in)
	if out[0].ID == out[1].ID {
		t.Fatal("duplicate handles collapsed to one uuid")
	}
	if got := out[2].Ref(); got != out[0].ID {
		t.Fatalf("ref = %q, want first holder %q", got, out[0].ID)
	}
}

// A duplicate UUID means corruption or a hand-edit. Repair and log — never refuse
// to load. Refs naming it belong to the first, legitimate holder.
func TestMigrate_RepairsDuplicateUUIDAndKeepsRefsWithFirstHolder(t *testing.T) {
	const dup = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	const other = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a99"
	in := []domain.SieveBlock{
		{ID: dup, Kind: KindProse, Attrs: map[string]interface{}{"id": dup, "content": "first"}},
		{ID: dup, Kind: KindProse, Attrs: map[string]interface{}{"id": dup, "content": "second"}},
		{ID: other, Kind: "ai-block", Attrs: map[string]interface{}{"id": other, "ref": dup}},
	}
	out, changed := NewBlockIdentityMigrator(NewRegistry(), false).Migrate(in)
	if !changed {
		t.Fatal("duplicate uuid not repaired")
	}
	if out[0].ID != dup {
		t.Fatalf("first holder lost its id: %q", out[0].ID)
	}
	if out[1].ID == dup || !ident.Valid(out[1].ID) {
		t.Fatalf("duplicate not re-minted: %q", out[1].ID)
	}
	if got := out[2].Ref(); got != dup {
		t.Fatalf("ref = %q, want the untouched first holder %q", got, dup)
	}
}

func TestMigrate_CleanTreeIsUnchanged(t *testing.T) {
	const a = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	const b = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a99"
	out, changed := NewBlockIdentityMigrator(NewRegistry(), false).Migrate([]domain.SieveBlock{
		{ID: a, Kind: KindProse, Attrs: map[string]interface{}{"id": a}},
		{ID: b, Kind: "ai-block", Attrs: map[string]interface{}{"id": b, "ref": a}},
	})
	if changed {
		t.Fatal("an already-migrated tree reported changed = true")
	}
	if out[0].ID != a || out[1].Ref() != a {
		t.Fatalf("clean tree disturbed: %+v", out)
	}
}

func TestMigrate_EmptyAndNil(t *testing.T) {
	m := NewBlockIdentityMigrator(NewRegistry(), false)
	if out, changed := m.Migrate(nil); out != nil || changed {
		t.Fatalf("nil input: got %v, %v", out, changed)
	}
	if out, changed := m.Migrate([]domain.SieveBlock{}); len(out) != 0 || changed {
		t.Fatalf("empty input: got %v, %v", out, changed)
	}
}

// An id is unique across the container at every depth. A child whose id is a
// legacy handle, or is held by any block before it, is re-identified on both
// sides of the id invariant, in its holder's payload; a `ref` attr naming a
// legacy child follows it; a valid unique child is left alone. The top-level
// blocks claim their ids first, so a child never takes one from a top-level
// block; with KeepTopLevel no top-level id is changed, whatever it is.
func TestMigrate_IdentifiesChildrenAcrossTheContainer(t *testing.T) {
	const (
		top   = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4c01"
		other = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4c02"
		child = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4c03"
	)
	reg := newTestRegistry(newFakeParentProc("fk-parent"))
	held := func(id, content string) map[string]interface{} {
		return element(KindProse, map[string]interface{}{"id": id, "content": content})
	}
	parent := func(id string, children ...interface{}) domain.SieveBlock {
		b := parentBlock("fk-parent", children...)
		b.Reidentify(id)
		return b
	}
	prose := func(id string) domain.SieveBlock {
		return domain.SieveBlock{ID: id, Kind: KindProse, Attrs: map[string]interface{}{"id": id, "content": "top"}}
	}

	for _, tc := range []struct {
		name     string
		migrator BlockIdentityMigrator
		in       []domain.SieveBlock
		renewed  []string // contents of the children whose id must change
		kept     []string // contents of the children whose id must not
		topLevel []string // the top-level ids after
	}{
		{"a valid unique child is left alone", NewBlockIdentityMigrator(reg, false),
			[]domain.SieveBlock{prose(top), parent(other, held(child, "unique"))},
			nil, []string{"unique"}, []string{top, other}},
		{"a child duplicating a top-level block's id", NewBlockIdentityMigrator(reg, false),
			[]domain.SieveBlock{parent(other, held(top, "dup")), prose(top)},
			[]string{"dup"}, nil, []string{other, top}},
		{"a child duplicating another child's id", NewBlockIdentityMigrator(reg, false),
			[]domain.SieveBlock{parent(top, held(child, "first")), parent(other, held(child, "second"))},
			[]string{"second"}, []string{"first"}, []string{top, other}},
		{"a child with a legacy handle", NewBlockIdentityMigrator(reg, false),
			[]domain.SieveBlock{parent(top, held("pr-old", "legacy"), held(child, "unique"))},
			[]string{"legacy"}, []string{"unique"}, []string{top}},
		{"top-level ids kept: a child duplicating a page's", NewBlockIdentityMigrator(reg, true),
			[]domain.SieveBlock{parent("page-1", held("page-2", "dup")), prose("page-2"), prose("page-2")},
			[]string{"dup"}, nil, []string{"page-1", "page-2", "page-2"}},
		{"top-level ids kept: a valid unique child", NewBlockIdentityMigrator(reg, true),
			[]domain.SieveBlock{parent("page-1", held(child, "unique"))},
			nil, []string{"unique"}, []string{"page-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := map[string]string{}
			for b, holders := range reg.Walk(tc.in) {
				if len(holders) > 0 {
					before[b.Content()] = b.ID
				}
			}
			out, changed := tc.migrator.Migrate(tc.in)
			if changed != (len(tc.renewed) > 0) {
				t.Errorf("changed = %v", changed)
			}
			for i, b := range out {
				if b.ID != tc.topLevel[i] || b.Attrs["id"] != tc.topLevel[i] {
					t.Errorf("top-level block %d is %q (attrs %v), want %q", i, b.ID, b.Attrs["id"], tc.topLevel[i])
				}
			}
			seen := map[string]bool{}
			after := map[string]domain.SieveBlock{}
			for b, holders := range reg.Walk(out) {
				if len(holders) == 0 {
					continue
				}
				if seen[b.ID] || slices.Contains(tc.topLevel, b.ID) {
					t.Errorf("child %q holds an id held elsewhere: %q", b.Content(), b.ID)
				}
				seen[b.ID] = true
				after[b.Content()] = *b
			}
			for _, content := range tc.renewed {
				b := after[content]
				if b.ID == before[content] || !ident.Valid(b.ID) || b.Attrs["id"] != b.ID || len(b.Aliases) != 0 {
					t.Errorf("child %q is %q (attrs %v, aliases %v), want a new uuid on both sides and no alias", content, b.ID, b.Attrs["id"], b.Aliases)
				}
			}
			for _, content := range tc.kept {
				if b := after[content]; b.ID != before[content] {
					t.Errorf("child %q moved from %q to %q", content, before[content], b.ID)
				}
			}
			for b, holders := range reg.Walk(tc.in) {
				if len(holders) > 0 && b.ID != before[b.Content()] {
					t.Errorf("Migrate wrote its input: child %q is now %q", b.Content(), b.ID)
				}
			}
		})
	}
}

// A `ref` attr naming a child's legacy handle follows the child to its uuid.
func TestMigrate_RefToALegacyChildFollowsIt(t *testing.T) {
	reg := newTestRegistry(newFakeParentProc("fk-parent"))
	const top = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4c01"
	parent := parentBlock("fk-parent", element(KindProse, map[string]interface{}{"id": "pr-old", "content": "legacy"}))
	parent.Reidentify(top)
	referrer := domain.SieveBlock{ID: "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4c02", Kind: "code",
		Attrs: map[string]interface{}{"id": "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4c02", "ref": "pr-old"}}

	out, _ := NewBlockIdentityMigrator(reg, false).Migrate([]domain.SieveBlock{parent, referrer})

	renewed := out[0].Elements(QuestionAttr)[0].ID
	if got := out[1].Ref(); got != renewed || !ident.Valid(renewed) {
		t.Fatalf("ref = %q, want the child's new id %q", got, renewed)
	}
}
