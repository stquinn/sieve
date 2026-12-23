package filestore

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"sieve/store"
)

// TestNewUUID_IsVersion7 pins the minted form to UUIDv7 (time-ordered), which is
// what makes document keys sort chronologically.
func TestNewUUID_IsVersion7(t *testing.T) {
	id := newUUID()
	if len(id) != 36 || id[14] != '7' {
		t.Fatalf("newUUID() = %q, want canonical UUIDv7", id)
	}
}

// TestLooksLikeUUID_RejectsShortHandles guards the predicate that decides whether
// an id has already been migrated: a legacy block handle must answer no.
func TestLooksLikeUUID_RejectsShortHandles(t *testing.T) {
	if looksLikeUUID("pr-3f2a") {
		t.Fatal("looksLikeUUID accepted a legacy block handle")
	}
	if !looksLikeUUID(newUUID()) {
		t.Fatal("looksLikeUUID rejected a freshly minted id")
	}
}

// TestParseFrontmatterBasic verifies that parseFrontmatter correctly splits a
// YAML frontmatter seed body (used by createMeta and the migration tool).
func TestParseFrontmatterBasic(t *testing.T) {
	data := []byte("---\nuuid: abc123\nstatus: unfiled\n---\nhello world\n")
	meta, body, err := parseFrontmatter(data)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}
	if meta["uuid"] != "abc123" {
		t.Errorf("uuid = %q, want abc123", meta["uuid"])
	}
	if meta["status"] != "unfiled" {
		t.Errorf("status = %q, want unfiled", meta["status"])
	}
	if string(body) != "hello world\n" {
		t.Errorf("body = %q, want 'hello world\\n'", body)
	}
}

func TestParseFrontmatterNoFrontmatter(t *testing.T) {
	data := []byte("plain body")
	meta, body, err := parseFrontmatter(data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(meta) != 0 {
		t.Errorf("expected empty meta, got %v", meta)
	}
	if string(body) != "plain body" {
		t.Errorf("body = %q, want 'plain body'", body)
	}
}

func TestParseFrontmatterNullValue(t *testing.T) {
	data := []byte("---\nuser_intent: null\n---\n")
	meta, _, err := parseFrontmatter(data)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}
	if meta["user_intent"] != "null" {
		t.Errorf("user_intent = %q, want null", meta["user_intent"])
	}
}

func TestParseFrontmatterTags(t *testing.T) {
	data := []byte("---\ntags: []\n---\n")
	meta, _, err := parseFrontmatter(data)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}
	if meta["tags"] != "[]" {
		t.Errorf("tags = %q, want []", meta["tags"])
	}
}

// TestDocMetaRoundTrip verifies that docMetaToMap / mapToDocMeta round-trips
// all standard fields correctly.
func TestDocMetaRoundTrip(t *testing.T) {
	original := &docMeta{
		UUID:        "test-uuid",
		Type:        "document",
		Status:      "filed",
		Version:     5,
		FocusCount:  3,
		DisplayName: "My Note",
		Tags:        []string{"go", "testing"},
		Created:     "2026-01-01T00:00:00",
		Modified:    "2026-01-02T00:00:00",
	}

	m := docMetaToMap(original)
	if m["uuid"] != "test-uuid" {
		t.Errorf("uuid = %q, want test-uuid", m["uuid"])
	}
	if m["version"] != "5" {
		t.Errorf("version = %q, want 5", m["version"])
	}
	if m["tags"] != "[go, testing]" {
		t.Errorf("tags = %q, want [go, testing]", m["tags"])
	}

	restored := mapToDocMeta(m)
	if restored.UUID != original.UUID {
		t.Errorf("UUID mismatch: %q vs %q", restored.UUID, original.UUID)
	}
	if restored.Version != original.Version {
		t.Errorf("Version mismatch: %d vs %d", restored.Version, original.Version)
	}
	if restored.FocusCount != original.FocusCount {
		t.Errorf("FocusCount mismatch: %d vs %d", restored.FocusCount, original.FocusCount)
	}
}

// TestDocMetaExtraFieldsPreserved verifies that unknown fields round-trip via Extra.
func TestDocMetaExtraFieldsPreserved(t *testing.T) {
	m := map[string]string{
		"uuid":         "x",
		"version":      "1",
		"created":      "2026-01-01T00:00:00",
		"modified":     "2026-01-01T00:00:00",
		"custom_field": "hello",
	}
	dm := mapToDocMeta(m)
	if dm.Extra["custom_field"] != "hello" {
		t.Errorf("extra custom_field = %q, want hello", dm.Extra["custom_field"])
	}
	restored := docMetaToMap(dm)
	if restored["custom_field"] != "hello" {
		t.Errorf("custom_field not preserved in round-trip: %q", restored["custom_field"])
	}
}

// Listing a category builds every asset storable from at most sniffLen bytes of
// its file: a large asset's bytes are neither read nor held.
func TestListingReadsNoMoreThanTheHeadOfAnAsset(t *testing.T) {
	cat := store.Category{Key: "documents", DisplayName: "Library", Isolation: store.Shared}
	fs, err := NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatal(err)
	}
	fs.PrepareCategory(cat)
	ms, err := fs.CreateTyped(cat, "my-note", store.TypeBlock, map[string]string{store.MetaKeyKind: "k"}, []byte("body"))
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := fs.DocDirByUUID(ms.Key())
	large := bytes.Repeat([]byte("{\"stroke\":1}\n"), 1<<18)
	if err := os.WriteFile(filepath.Join(dir, "strokes.jsonl"), large, 0o644); err != nil {
		t.Fatal(err)
	}

	fs.sniffedBytes.Store(0)
	listed, err := fs.List(cat, "")
	if err != nil || len(listed) != 1 {
		t.Fatalf("List = %v, %v", listed, err)
	}
	owned := listed[0].(store.MetaStorable).Owns()
	if len(owned) != 1 || owned[0].Key() != "strokes.jsonl" {
		t.Fatalf("listing owns %d assets, want strokes.jsonl", len(owned))
	}
	if got := fs.sniffedBytes.Load(); got != sniffLen {
		t.Errorf("listing read %d bytes of a %d-byte asset, want %d", got, len(large), sniffLen)
	}
}

// An asset's path has one shape however the asset is reached: its file under its
// owner's directory key, whether CreateAsset made it, AppendAsset grew it, or
// the owner's listing found it.
func TestAssetPathIsOneShapeHoweverReached(t *testing.T) {
	cat := store.Category{Key: "documents", DisplayName: "Library", Isolation: store.Shared}
	fs, err := NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatal(err)
	}
	fs.PrepareCategory(cat)
	ms, err := fs.CreateTyped(cat, "my-note", store.TypeBlock, map[string]string{store.MetaKeyKind: "k"}, []byte("body"))
	if err != nil {
		t.Fatal(err)
	}
	owner := ms.(*fileMetaStorable).path
	created, err := fs.CreateAsset(cat, ms.Key(), "shot.png", []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A})
	if err != nil {
		t.Fatal(err)
	}
	appended, err := fs.AppendAsset(cat, ms.Key(), "log.txt", []byte("line"))
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := fs.Load(cat, owner)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]store.Storable{}
	for _, a := range reloaded.(store.MetaStorable).Owns() {
		listed[a.Key()] = a
	}

	for _, tc := range []struct {
		name string
		got  store.Storable
		want string
	}{
		{"created", created, owner + "/shot.png"},
		{"appended", appended, owner + "/log.txt"},
		{"listed", listed["shot.png"], owner + "/shot.png"},
		{"listed after an append", listed["log.txt"], owner + "/log.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, ok := tc.got.(*fileAssetStorable)
			if !ok {
				t.Fatalf("got %T, want an asset", tc.got)
			}
			if a.path != tc.want {
				t.Errorf("path = %q, want %q", a.path, tc.want)
			}
		})
	}
}
