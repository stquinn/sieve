package block

import (
	"testing"

	"sieve/sieve/domain"
)

// testDocumentUUID stands in for the container ReferenceURIMigrator mints
// against; these fixtures carry no reference blocks, so its value is inert.
const testDocumentUUID = "0197b1f4-1111-7222-8333-444455556666"

// DocumentCodec.Deserialize stays a PURE parse: the migration is a side effect
// only a load-that-can-save path (DocumentMigrator's callers) may take, so a
// read-only re-parse — findBlockByID's markdown fallback, AI context building, a
// snapshot — must hand back exactly what is on disk.
func TestDeserialize_DoesNotMigrateAssetURLs(t *testing.T) {
	reg := newTestRegistry(newFakeProc("smart-image"))
	legacy := "/sieve/" + testAssetUUID + "/im.png"

	blocks, err := NewDocumentCodec(reg).Deserialize(
		"```smart-image\nid: 0190a1b2-c3d4-7e5f-8a9b-000000000002\nsrc: " + legacy + "\n```")
	if err != nil {
		t.Fatalf("Deserialize: %v", err)
	}
	if got := blocks[0].Attrs["src"]; got != legacy {
		t.Errorf("Deserialize rewrote src to %v; it must stay %q", got, legacy)
	}
}

// The pipeline runs BOTH steps in one pass, which is the point of it existing:
// every call site (NewShadow, the /migrate-ids sweep) gets every migration, and a
// document carrying a legacy handle AND a legacy asset route converges on one load.
func TestDocumentMigrator_RunsIdentityAndAssetURLSteps(t *testing.T) {
	in := []domain.SieveBlock{
		{ID: "pr-aaaa", Kind: KindProse, Attrs: map[string]interface{}{
			"id":  "pr-aaaa",
			"src": "/sieve/" + testAssetUUID + "/im.png",
		}},
	}
	out, changed := NewDocumentMigrator(NewRegistry(), false).Migrate(in, testDocumentUUID)
	if !changed {
		t.Fatal("changed = false for a tree needing both migrations")
	}
	if out[0].ID == "pr-aaaa" {
		t.Error("identity step did not run: legacy handle survived")
	}
	if got, want := out[0].Attrs["src"], "/ui/assets/"+testAssetUUID+"/im.png"; got != want {
		t.Errorf("asset-url step did not run: src = %v, want %q", got, want)
	}
}

// Each step reports independently: a URL-only document must still come back
// changed, or the opener would never flush the rewrite to disk.
func TestDocumentMigrator_AssetURLOnlyStillReportsChanged(t *testing.T) {
	const id = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	in := []domain.SieveBlock{
		{ID: id, Kind: "smart-image", Attrs: map[string]interface{}{
			"id":  id,
			"src": "/sieve/" + testAssetUUID + "/im.png",
		}},
	}
	out, changed := NewDocumentMigrator(NewRegistry(), false).Migrate(in, testDocumentUUID)
	if !changed {
		t.Fatal("changed = false for a document whose only debt is a legacy asset route")
	}
	if out[0].ID != id {
		t.Errorf("canonical id disturbed: %q", out[0].ID)
	}
}

// The reference step runs as part of the same pipeline, keyed off the document
// uuid DocumentMigrator now carries.
func TestDocumentMigrator_RunsReferenceURIStep(t *testing.T) {
	in := []domain.SieveBlock{
		{ID: "rf-1", Kind: "reference", Attrs: map[string]interface{}{
			"id":  "rf-1",
			"uri": "container:" + testAssetUUID,
		}},
	}
	out, changed := NewDocumentMigrator(NewRegistry(), false).Migrate(in, testDocumentUUID)
	if !changed {
		t.Fatal("changed = false for a document whose only debt is a legacy reference uri")
	}
	if got, want := out[0].Attrs["uri"], "sieve://"+testAssetUUID; got != want {
		t.Errorf("reference-uri step did not run: uri = %v, want %q", got, want)
	}
}

func TestDocumentMigrator_RunsAssetURIStep(t *testing.T) {
	in := []domain.SieveBlock{
		{ID: "0190a1b2-c3d4-7e5f-8a9b-000000000002", Kind: "smart-image", Attrs: map[string]interface{}{
			"id":  "0190a1b2-c3d4-7e5f-8a9b-000000000002",
			"src": "/ui/assets/" + testDocumentUUID + "/shot.png",
		}},
		{ID: "di-1", Kind: "diagram", Attrs: map[string]interface{}{
			"id":       "di-1",
			"svgAsset": "/ui/assets/" + testDocumentUUID + "/flow.svg",
		}},
	}
	out, changed := NewDocumentMigrator(NewRegistry(), false).Migrate(in, testDocumentUUID)
	if !changed {
		t.Fatal("changed = false for a document carrying stored asset routes")
	}
	if got, want := out[0].Attrs["src"], "sieve://"+testDocumentUUID+"/shot.png"; got != want {
		t.Errorf("smart-image src = %v, want %q", got, want)
	}
	if got, want := out[1].Attrs["svgAsset"], "sieve://"+testDocumentUUID+"/flow.svg"; got != want {
		t.Errorf("diagram svgAsset = %v, want %q", got, want)
	}
}

func TestDocumentMigrator_CleanTreeIsUnchanged(t *testing.T) {
	const id = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	in := []domain.SieveBlock{
		{ID: id, Kind: "smart-image", Attrs: map[string]interface{}{
			"id":  id,
			"src": "sieve://" + testDocumentUUID + "/im.png",
		}},
	}
	if _, changed := NewDocumentMigrator(NewRegistry(), false).Migrate(in, testDocumentUUID); changed {
		t.Fatal("a fully migrated tree reported changed = true")
	}
}

// Every load-time migrator reaches a child as it reaches a top-level block: each
// rewrites the legacy value a child of a parent holds, in the parent's payload,
// and leaves the input as it was.
func TestMigrators_RewriteInsideAChild(t *testing.T) {
	reg := newTestRegistry(newFakeParentProc("fk-parent"))
	const childID = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4d01"
	for _, tc := range []struct {
		name    string
		kind    string
		attrs   map[string]interface{}
		migrate func([]domain.SieveBlock) ([]domain.SieveBlock, bool)
		key     string
		want    string // the child's value under key after; "" for absent
	}{
		{"asset url", KindProse, map[string]interface{}{"content": "![a](/sieve/" + testAssetUUID + "/im.png)"},
			func(b []domain.SieveBlock) ([]domain.SieveBlock, bool) { return NewAssetURLMigrator(reg).Migrate(b) },
			"content", "![a](/ui/assets/" + testAssetUUID + "/im.png)"},
		{"asset uri", "smart-image", map[string]interface{}{"src": "photo.png"},
			func(b []domain.SieveBlock) ([]domain.SieveBlock, bool) {
				return NewAssetURIMigrator(reg).Migrate(b, testDocumentUUID)
			},
			"src", "sieve://" + testDocumentUUID + "/photo.png"},
		{"reference src", KindReference, map[string]interface{}{"src": "notes.txt"},
			func(b []domain.SieveBlock) ([]domain.SieveBlock, bool) {
				return NewReferenceMigrator(reg).Migrate(b, testDocumentUUID)
			},
			"uri", "sieve://" + testDocumentUUID + "/notes.txt"},
		{"reference legacy scheme", KindReference, map[string]interface{}{"uri": "container:" + testAssetUUID},
			func(b []domain.SieveBlock) ([]domain.SieveBlock, bool) {
				return NewReferenceMigrator(reg).Migrate(b, testDocumentUUID)
			},
			"uri", "sieve://" + testAssetUUID},
		{"ai-block response", "ai-block", map[string]interface{}{"response": "Because."},
			func(b []domain.SieveBlock) ([]domain.SieveBlock, bool) {
				return NewAIBlockMigrator(reg).Migrate(b, testDocumentUUID)
			},
			"response", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attrs := map[string]interface{}{"id": childID}
			for k, v := range tc.attrs {
				attrs[k] = v
			}
			in := []domain.SieveBlock{parentBlock("fk-parent", element(tc.kind, attrs))}

			out, changed := tc.migrate(in)

			if !changed {
				t.Fatal("changed = false for a legacy value inside a child")
			}
			child, _ := reg.Find(out, childID)
			if child == nil {
				t.Fatalf("the child is gone: %+v", out[0].Attrs)
			}
			if got, _ := child.Attrs[tc.key].(string); got != tc.want {
				t.Errorf("child %s = %q, want %q", tc.key, got, tc.want)
			}
			if stored, _ := reg.Find(in, childID); stored.Attrs[tc.key] != tc.attrs[tc.key] {
				t.Errorf("the input's child %s became %v", tc.key, stored.Attrs[tc.key])
			}
		})
	}
}
