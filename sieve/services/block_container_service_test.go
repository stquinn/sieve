package services_test

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"sieve/ident"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

const (
	stickyKind  = "test-sticky"
	facedKind   = "test-faced"
	inkedKind   = "test-inked"
	strayKind   = "test-stray"
	missingUUID = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a77"
)

// stickyProc is the small test kind: a block-mode kind through the shared fenced
// machinery, as any existing processor is, with no container-specific method.
type stickyProc struct {
	block.FencedSerializer
	block.FencedDeserializer
}

func (p stickyProc) Kind() string { return p.FencedDeserializer.Kind }
func (stickyProc) InitAttrs(id string, overrides map[string]interface{}) map[string]interface{} {
	attrs := map[string]interface{}{"color": "yellow"}
	for k, v := range overrides {
		attrs[k] = v
	}
	attrs["id"] = id
	return attrs
}
func (stickyProc) IsSupportedContent([]block.ContentEntry) block.SupportedActions {
	return block.SupportedActions{}
}
func (stickyProc) Transform([]block.ContentEntry, string, string, block.Action) map[string]interface{} {
	return nil
}
func (stickyProc) DescribeJob(block.JobContext) *block.ProcessorJob { return nil }
func (stickyProc) OnChange(*domain.SieveBlock)                      {}
func (stickyProc) Mode() block.BlockMode                            { return block.BlockModeBlock }
func (stickyProc) BuildContext(domain.SieveBlock, block.ContainerView, map[string]bool) block.AIContext {
	return block.AIContext{}
}
func (stickyProc) MarkdownRepresentation(b domain.SieveBlock, _ string) string {
	return "> " + b.StringAttr("title")
}

// facedProc is the test kind that shows a face: its title, as sticky_title.
type facedProc struct{ stickyProc }

func (facedProc) Face(b domain.SieveBlock) map[string]string {
	return map[string]string{"sticky_title": b.StringAttr("title")}
}

// categorizedProc is the test kind whose containers are born in cat.
type categorizedProc struct {
	stickyProc
	cat store.Category
}

func (p categorizedProc) ContainerCategory() store.Category { return p.cat }

// newTestContainers builds the service over a temporary store, with the test kinds
// registered on top of the prose terminal the document codec needs: inkedKind is
// born in domain.DigitalInk, strayKind in a category that holds no containers.
func newTestContainers(t *testing.T) (*services.BlockContainerService, *filestore.FileStore) {
	t.Helper()
	st, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	block.ResetRegistry()
	block.RegisterProcessor(&processors.ProseProcessor{})
	block.RegisterProcessor(stickyProc{FencedDeserializer: block.FencedDeserializer{Kind: stickyKind}})
	block.RegisterProcessor(facedProc{stickyProc{FencedDeserializer: block.FencedDeserializer{Kind: facedKind}}})
	block.RegisterProcessor(categorizedProc{stickyProc{FencedDeserializer: block.FencedDeserializer{Kind: inkedKind}}, domain.DigitalInk})
	block.RegisterProcessor(categorizedProc{stickyProc{FencedDeserializer: block.FencedDeserializer{Kind: strayKind}}, domain.Chats})
	t.Cleanup(block.ResetRegistry)
	containers, err := services.NewBlockContainerService(st, block.GlobalRegistry())
	if err != nil {
		t.Fatalf("NewBlockContainerService: %v", err)
	}
	return containers, st
}

// A container is born in the category its kind names, on its kind's shelf in
// domain.Blocks and directly in any other, and keeps a snapshot per save
// unless that category keeps no history; a fresh store finds it by
// uuid and by Find, with its assets, wherever it was born.
func TestBlockContainer_CreateSaveReloadKeepsVersionsAndAssets(t *testing.T) {
	for _, tc := range []struct {
		kind         string
		bornIn       store.Category
		keepsHistory bool
	}{
		{stickyKind, domain.Blocks, true},
		{inkedKind, domain.DigitalInk, false},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			kind, bornIn, keepsHistory := tc.kind, tc.bornIn, tc.keepsHistory
			containers, st := newTestContainers(t)

			c, err := containers.Create(kind, map[string]interface{}{"title": "first"})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			uuid := c.UUID()
			if !ident.Valid(uuid) || c.Block().ID != uuid || c.Block().StringAttr("id") != uuid {
				t.Fatalf("identity: uuid %q block id %q attr %q", uuid, c.Block().ID, c.Block().StringAttr("id"))
			}
			if c.Kind() != kind || c.Block().Kind != kind || c.Block().StringAttr("color") != "yellow" {
				t.Fatalf("created = %+v", c.Block())
			}
			if got := c.Storable().Category().Key; got != bornIn.Key {
				t.Errorf("born in %s, want %s", got, bornIn.Key)
			}

			if _, err := containers.SaveAsset(c, "strokes.jsonl", []byte(`{"seq":1}`)); err != nil {
				t.Fatalf("SaveAsset: %v", err)
			}
			if _, err := containers.AppendAsset(c, "strokes.jsonl", []byte("\n{\"seq\":2}")); err != nil {
				t.Fatalf("AppendAsset: %v", err)
			}
			c.Merge(map[string]interface{}{"title": "second", "id": "not-this"})
			saved, err := containers.Save(c)
			if err != nil {
				t.Fatalf("Save: %v", err)
			}
			saved.Merge(map[string]interface{}{"title": "third"})
			saved, err = containers.Save(saved)
			if err != nil {
				t.Fatalf("Save: %v", err)
			}

			held := filepath.Join(bornIn.Key, kind, uuid)
			if bornIn.Key != domain.Blocks.Key {
				held = filepath.Join(bornIn.Key, uuid)
			}
			dir, _ := st.DocDirByUUID(uuid)
			if rel, _ := filepath.Rel(st.Root(), dir); rel != held {
				t.Errorf("held at %s, want %s", rel, held)
			}
			written := []string{uuid + ".block", "strokes.jsonl"}
			snapshots := []string{".history/" + uuid + ".1.block", ".history/" + uuid + ".2.block"}
			if keepsHistory {
				written = append(written, snapshots...)
			} else if _, err := os.Stat(filepath.Join(dir, ".history")); !os.IsNotExist(err) {
				t.Errorf("a category that keeps no history has a .history directory: %v", err)
			}
			for _, name := range written {
				if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
					t.Errorf("expected %s on disk: %v", name, err)
				}
			}

			for _, name := range written[:1] {
				raw, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				if first, _, _ := strings.Cut(string(raw), "\n"); first != "kind: "+kind {
					t.Errorf("%s opens with %q, want the kind line", name, first)
				}
			}
			if _, present := saved.Block().Attrs["kind"]; present {
				t.Errorf("attrs hold the kind: %v", saved.Block().Attrs)
			}

			// A fresh store resolves everything from disk.
			fresh, err := filestore.NewFileStore(st.Root(), "testhost")
			if err != nil {
				t.Fatalf("NewFileStore: %v", err)
			}
			reopened, err := services.NewBlockContainerService(fresh, block.GlobalRegistry())
			if err != nil {
				t.Fatalf("NewBlockContainerService: %v", err)
			}
			loaded, err := reopened.Load(uuid)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if loaded.Kind() != kind || loaded.Block().StringAttr("title") != "third" || loaded.Block().ID != uuid {
				t.Errorf("loaded = %+v (kind %q)", loaded.Block(), loaded.Kind())
			}
			if !reflect.DeepEqual(loaded.Block().Attrs, saved.Block().Attrs) {
				t.Errorf("attrs changed across reload:\n%v\n%v", loaded.Block().Attrs, saved.Block().Attrs)
			}

			if found, err := reopened.Find(kind, nil); err != nil || len(found) != 1 || found[uuid] == nil {
				t.Errorf("Find(%s) = %v, %v; want it alone", kind, found, err)
			}

			if loaded.Version() != 2 {
				t.Errorf("loaded at version %d, want 2", loaded.Version())
			}
			versions := loaded.Versions()
			if keepsHistory {
				if len(versions) != 2 {
					t.Fatalf("versions = %+v, want 2", versions)
				}
				old, err := reopened.Version(loaded, versions[1])
				if err != nil {
					t.Fatalf("Version: %v", err)
				}
				if old.StringAttr("title") != "second" || old.ID != uuid || old.Kind != kind {
					t.Errorf("version 1 = %+v", old)
				}
				if _, present := old.Attrs["kind"]; present {
					t.Errorf("a version's attrs hold the kind: %v", old.Attrs)
				}
			} else if len(versions) != 0 {
				t.Errorf("versions = %+v, want none", versions)
			}
			for _, id := range []string{"1", "99"} {
				_, err := reopened.Version(loaded, store.VersionRef{ID: id})
				if wantErr := id == "99" || !keepsHistory; wantErr != errors.Is(err, fs.ErrNotExist) {
					t.Errorf("version %s: err = %v, want fs.ErrNotExist %v", id, err, wantErr)
				}
			}

			if assets := loaded.Assets(); len(assets) != 1 || assets[0].Key() != "strokes.jsonl" {
				t.Fatalf("assets = %v, want only strokes.jsonl", assets)
			}
			asset, err := reopened.LoadAsset(loaded, "strokes.jsonl")
			if err != nil || string(asset.Body()) != "{\"seq\":1}\n{\"seq\":2}" {
				t.Fatalf("LoadAsset = %v, %v", asset, err)
			}
			if err := reopened.DeleteAsset(loaded, "strokes.jsonl"); err != nil {
				t.Fatalf("DeleteAsset: %v", err)
			}
			if _, err := reopened.LoadAsset(loaded, "strokes.jsonl"); err == nil {
				t.Error("asset still loads after DeleteAsset")
			}

			if err := reopened.Delete(loaded); err != nil {
				t.Fatalf("Delete: %v", err)
			}
			if _, err := reopened.Load(uuid); !errors.Is(err, domain.ErrNotBlockContainer) {
				t.Errorf("Load after Delete: %v, want ErrNotBlockContainer", err)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Errorf("directory survives Delete: %v", err)
			}
		})
	}
}

// A kind's face lands in .meta on Create and on every Save, and Find reads it
// there: it matches by kind and face in any category and folder, and never
// parses a body. A kind showing no face writes none.
func TestBlockContainer_FaceIsStampedAndFound(t *testing.T) {
	containers, st := newTestContainers(t)

	plain, err := containers.Create(stickyKind, map[string]interface{}{"title": "a"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, shown := plain.Storable().Meta()["sticky_title"]; shown {
		t.Errorf("a kind with no face shows one: %v", plain.Storable().Meta())
	}
	first, err := containers.Create(facedKind, map[string]interface{}{"title": "a"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	second, err := containers.Create(facedKind, map[string]interface{}{"title": "b"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	second.Merge(map[string]interface{}{"title": "c"})
	if second, err = containers.Save(second); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if v := second.Versions(); len(v) != 1 {
		t.Errorf("one save made %d versions", len(v))
	}
	if _, err := st.Move(first.Storable(), domain.LibraryCategory); err != nil {
		t.Fatalf("Move: %v", err)
	}
	// A body no parser reads: Find must still find it by its .meta.
	unparsable, err := st.CreateTyped(domain.Blocks, "unparsable", store.TypeBlock,
		map[string]string{store.MetaKeyKind: facedKind, "sticky_title": "d"}, []byte("a: [unclosed\n"))
	if err != nil {
		t.Fatalf("CreateTyped: %v", err)
	}

	fresh, err := filestore.NewFileStore(st.Root(), "testhost")
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := services.NewBlockContainerService(fresh, block.GlobalRegistry())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		kind string
		face map[string]string
		want []string
	}{
		{"by kind alone", facedKind, nil, []string{first.UUID(), second.UUID(), unparsable.Key()}},
		{"moved to the library", facedKind, map[string]string{"sticky_title": "a"}, []string{first.UUID()}},
		{"the face of the last save", facedKind, map[string]string{"sticky_title": "c"}, []string{second.UUID()}},
		{"without parsing the body", facedKind, map[string]string{"sticky_title": "d"}, []string{unparsable.Key()}},
		{"an earlier face", facedKind, map[string]string{"sticky_title": "b"}, nil},
		{"another kind", stickyKind, map[string]string{"sticky_title": "a"}, nil},
		{"a field nobody shows", facedKind, map[string]string{"other": ""}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			found, err := reopened.Find(tc.kind, tc.face)
			if err != nil {
				t.Fatalf("Find: %v", err)
			}
			if len(found) != len(tc.want) {
				t.Fatalf("found %v, want %v", found, tc.want)
			}
			for _, uuid := range tc.want {
				if meta, ok := found[uuid]; !ok || meta[store.MetaKeyKind] != tc.kind {
					t.Errorf("%s not found: %v", uuid, found)
				}
			}
		})
	}
}

// refreshes records every uuid the change listener is told of.
type refreshes struct{ uuids []string }

func (r *refreshes) Refresh(uuid string) error {
	r.uuids = append(r.uuids, uuid)
	return nil
}

// SaveMeta writes .meta alone: the version, the snapshots and the body stay as
// they were, the face and keys it was not asked to change are kept, and a Save of
// a container loaded before it keeps what it wrote while laying its own face over.
// The change listener hears each SaveMeta as it hears each Save, and a SaveMeta
// that fails tells it nothing.
func TestBlockContainer_SaveMetaWritesTheMetaAloneAndSaveKeepsIt(t *testing.T) {
	containers, st := newTestContainers(t)
	heard := &refreshes{}
	containers.SetChangeListener(heard)
	c, err := containers.Create(facedKind, map[string]interface{}{"title": "a"})
	if err != nil {
		t.Fatal(err)
	}
	if c, err = containers.Save(c); err != nil {
		t.Fatal(err)
	}
	if _, err := containers.SaveMeta(c.UUID(), func(m domain.DocumentMeta) { m.All()["foreign"] = "kept" }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(heard.uuids, " ") != c.UUID()+" "+c.UUID() {
		t.Errorf("the listener heard %v after a Save and a SaveMeta", heard.uuids)
	}
	stale := c
	body := func() string {
		dir, _ := st.DocDirByUUID(c.UUID())
		raw, err := os.ReadFile(filepath.Join(dir, c.UUID()+".block"))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	before := body()

	named, err := containers.SaveMeta(c.UUID(), func(m domain.DocumentMeta) {
		m.SetDisplayName("Kitchen extension")
		m.SetTags([]string{"extension", "budget"})
	})
	if err != nil {
		t.Fatalf("SaveMeta: %v", err)
	}
	if named.Version() != c.Version() || len(named.Versions()) != len(c.Versions()) || body() != before {
		t.Errorf("SaveMeta moved the version %d → %d, the snapshots %d → %d or the body", c.Version(), named.Version(),
			len(c.Versions()), len(named.Versions()))
	}
	reloaded, err := reopen(t, st).Load(c.UUID())
	if err != nil {
		t.Fatal(err)
	}
	meta := reloaded.Storable().Meta()
	if meta["display_name"] != "Kitchen extension" || meta["tags"] != "[extension, budget]" || meta["foreign"] != "kept" ||
		meta["sticky_title"] != "a" || meta[store.MetaKeyKind] != facedKind {
		t.Errorf("after SaveMeta .meta is %v", meta)
	}
	heard.uuids = nil
	if _, err := containers.SaveMeta(missingUUID, func(domain.DocumentMeta) {}); !errors.Is(err, domain.ErrNotBlockContainer) {
		t.Errorf("SaveMeta of no container: %v", err)
	}
	if len(heard.uuids) != 0 {
		t.Errorf("a failed SaveMeta told the listener of %v", heard.uuids)
	}

	stale.Merge(map[string]interface{}{"title": "b"})
	saved, err := containers.Save(stale)
	if err != nil {
		t.Fatalf("Save of a container loaded before SaveMeta: %v", err)
	}
	meta = saved.Storable().Meta()
	if meta["display_name"] != "Kitchen extension" || meta["foreign"] != "kept" || meta["sticky_title"] != "b" ||
		saved.Version() != c.Version()+1 {
		t.Errorf("after Save .meta is %v", meta)
	}
}

// reopen is a service over a fresh store at st's root, resolving everything from disk.
func reopen(t *testing.T, st *filestore.FileStore) *services.BlockContainerService {
	t.Helper()
	fresh, err := filestore.NewFileStore(st.Root(), "testhost")
	if err != nil {
		t.Fatal(err)
	}
	containers, err := services.NewBlockContainerService(fresh, block.GlobalRegistry())
	if err != nil {
		t.Fatal(err)
	}
	return containers
}

// One map, two forms: what a document's fence holds and what a container's file
// holds parse back to the same block.
func TestBlockContainer_AttrsRoundTripFencedAndAsAContainer(t *testing.T) {
	containers, _ := newTestContainers(t)
	cases := map[string]map[string]interface{}{
		"plain": {"title": "plain", "count": 3, "ratio": 1.5, "on": true},
		"inner fence and multiline": {
			"title":  "tricky",
			"source": "```go\nfunc main() {}\n```\n\n--- not a document marker\n",
		},
		"nested": {
			"pages": []interface{}{
				map[string]interface{}{"n": 1, "name": "one: colon"},
				map[string]interface{}{"n": 2, "name": "two # hash"},
			},
			"header": map[string]interface{}{"aspect": "3:4", "template": nil},
		},
	}
	for name, overrides := range cases {
		t.Run(name, func(t *testing.T) {
			c, err := containers.Create(stickyKind, overrides)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			held := c.Block()
			held.Aliases = []string{"sticky-name"}
			c = domain.NewBlockContainer(c.Storable(), held)
			saved, err := containers.Save(c)
			if err != nil {
				t.Fatalf("Save: %v", err)
			}

			codec := block.NewDocumentCodec(block.GlobalRegistry())
			fence, err := block.GetProcessor(stickyKind).Serialize(held)
			if err != nil {
				t.Fatalf("Serialize: %v", err)
			}
			parsed, err := codec.Deserialize(fence + "\n")
			if err != nil {
				t.Fatalf("Deserialize: %v", err)
			}
			if len(parsed) != 1 {
				t.Fatalf("fence parsed to %d blocks: %+v", len(parsed), parsed)
			}

			got := saved.Block()
			if got.ID != parsed[0].ID || got.Kind != parsed[0].Kind {
				t.Errorf("identity: container %s/%s, fence %s/%s", got.ID, got.Kind, parsed[0].ID, parsed[0].Kind)
			}
			if strings.Contains(fence, "\nkind:") {
				t.Errorf("the fence interior names its kind:\n%s", fence)
			}
			if !reflect.DeepEqual(got.Attrs, parsed[0].Attrs) {
				t.Errorf("attrs differ:\ncontainer %#v\nfenced    %#v", got.Attrs, parsed[0].Attrs)
			}
			if !reflect.DeepEqual(got.Aliases, parsed[0].Aliases) || len(got.Aliases) != 1 {
				t.Errorf("aliases: container %v, fenced %v", got.Aliases, parsed[0].Aliases)
			}
		})
	}
}

func TestBlockContainer_RefusesWhatItDoesNotOwn(t *testing.T) {
	containers, st := newTestContainers(t)

	for _, kind := range []string{"no-such-kind", strayKind} {
		if c, err := containers.Create(kind, nil); err == nil {
			t.Errorf("Create of %s made %s", kind, c.Storable().ExternalRef())
		}
	}
	if _, err := os.Stat(filepath.Join(st.Root(), domain.Chats.Key)); !os.IsNotExist(err) {
		t.Errorf("a kind born in a category holding no containers wrote there: %v", err)
	}

	doc, err := st.CreateMetaText(domain.WorkingCopy, "a-document", []byte("prose"))
	if err != nil {
		t.Fatalf("CreateMetaText: %v", err)
	}
	for _, uuid := range []string{doc.Key(), missingUUID} {
		if _, err := containers.Load(uuid); !errors.Is(err, domain.ErrNotBlockContainer) {
			t.Errorf("Load(%s) = %v, want ErrNotBlockContainer", uuid, err)
		}
	}

	// A body that will not parse is a broken container, not a missing one.
	broken, err := st.CreateTyped(domain.Blocks, "broken", store.TypeBlock,
		map[string]string{store.MetaKeyKind: stickyKind}, []byte("a: [unclosed\n"))
	if err != nil {
		t.Fatalf("CreateTyped: %v", err)
	}
	if _, err := containers.Load(broken.Key()); err == nil || errors.Is(err, domain.ErrNotBlockContainer) {
		t.Errorf("broken body: err = %v, want a parse failure", err)
	}
	for name, tc := range map[string]struct {
		metaKind string
		body     string
	}{
		"no kind in .meta": {"", "kind: " + stickyKind + "\na: b\n"},
		"no kind in body":  {stickyKind, "a: b\n"},
		"kinds disagree":   {stickyKind, "kind: another\na: b\n"},
		"kind not text":    {stickyKind, "kind: [a]\na: b\n"},
	} {
		ms, err := st.CreateTyped(domain.Blocks, strings.ReplaceAll(name, " ", "-"), store.TypeBlock,
			map[string]string{store.MetaKeyKind: stickyKind}, []byte(tc.body))
		if err != nil {
			t.Fatalf("CreateTyped: %v", err)
		}
		if tc.metaKind == "" {
			meta := maps.Clone(ms.Meta())
			delete(meta, store.MetaKeyKind)
			ms.SetMeta(meta)
			if ms, err = st.SaveMeta(ms); err != nil {
				t.Fatalf("SaveMeta: %v", err)
			}
		}
		if _, err := containers.Load(ms.Key()); err == nil || errors.Is(err, domain.ErrNotBlockContainer) {
			t.Errorf("%s: err = %v, want a parse failure", name, err)
		}
	}

	// The kind line's key is reserved: no attr can take it, by either door.
	if _, err := containers.Create(stickyKind, map[string]interface{}{"kind": "x"}); err == nil {
		t.Error("Create with an attr named kind succeeded")
	}
	c, err := containers.Create(stickyKind, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	c.Merge(map[string]interface{}{"kind": "x"})
	if _, err := containers.Save(c); err == nil {
		t.Error("Save with an attr named kind succeeded")
	}
}

// A snapshot is read with the same check as the live file.
func TestBlockContainer_VersionRefusesASnapshotNamingAnotherKind(t *testing.T) {
	containers, st := newTestContainers(t)
	c, err := containers.Create(stickyKind, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	c.Merge(map[string]interface{}{"title": "v1"})
	c, err = containers.Save(c)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	dir, _ := st.DocDirByUUID(c.UUID())
	snapshot := filepath.Join(dir, ".history", c.UUID()+".1.block")
	if err := os.WriteFile(snapshot, []byte("kind: another\ntitle: v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := containers.Version(c, c.Versions()[0]); err == nil {
		t.Error("Version read a snapshot naming another kind")
	}
}

// A container moved out of Blocks stays a container.
func TestBlockContainer_MovedToTheLibraryIsStillABlock(t *testing.T) {
	containers, st := newTestContainers(t)
	c, err := containers.Create(stickyKind, map[string]interface{}{"title": "moved"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := st.Move(c.Storable(), domain.LibraryCategory); err != nil {
		t.Fatalf("Move: %v", err)
	}

	loaded, err := containers.Load(c.UUID())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Block().StringAttr("title") != "moved" {
		t.Errorf("loaded = %+v", loaded.Block())
	}
}

// An asset is kept for its owner named by uuid, in whatever category holds the
// owner, and every reader of the store then sees it owned and addressed, without
// the owner's version moving.
func TestAssetService_KeepsAFileForAnOwnerNamedByUUID(t *testing.T) {
	containers, st := newTestContainers(t)
	documents, err := services.NewDocumentService(st)
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	assets := services.NewAssetService(st, "")

	newBuffer := func(t *testing.T) domain.Document {
		d, err := documents.New()
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if d, err = documents.Save(d); err != nil {
			t.Fatalf("Save: %v", err)
		}
		return d
	}
	documentVersion := func(t *testing.T, uuid string) int {
		d, err := documents.LoadByUUID(uuid)
		if err != nil {
			t.Fatalf("LoadByUUID: %v", err)
		}
		return d.Meta().Version()
	}
	owners := []struct {
		name    string
		make    func(t *testing.T) string
		version func(t *testing.T, uuid string) int
	}{
		{"a buffer", func(t *testing.T) string { return newBuffer(t).UUID() }, documentVersion},
		{"a note", func(t *testing.T) string {
			d, err := documents.File(newBuffer(t))
			if err != nil {
				t.Fatalf("File: %v", err)
			}
			return d.UUID()
		}, documentVersion},
		{"a block container", func(t *testing.T) string {
			c, err := containers.Create(stickyKind, map[string]interface{}{"title": "x"})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			return c.UUID()
		}, func(t *testing.T, uuid string) int {
			c, err := containers.Load(uuid)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			return c.Version()
		}},
	}
	for _, o := range owners {
		t.Run(o.name, func(t *testing.T) {
			uuid := o.make(t)
			before := o.version(t, uuid)
			pageURL := "https://example.com/news/story"
			pageKey := assets.PageAssetKey(pageURL)
			if got := assets.PageAssetAddress(uuid, pageURL); got != "" {
				t.Fatalf("page address before the page is kept = %q, want none", got)
			}

			saved, err := assets.Save(uuid, pageKey, []byte("<html></html>"))
			if err != nil {
				t.Fatalf("Save: %v", err)
			}
			if saved.Storable().Key() != pageKey {
				t.Errorf("saved key = %q, want %q", saved.Storable().Key(), pageKey)
			}
			keys, err := assets.OwnedKeys(uuid)
			if err != nil || !slices.Contains(keys, pageKey) {
				t.Errorf("OwnedKeys = %v, %v, want %q listed", keys, err, pageKey)
			}
			if want := domain.NewLeafAddress(uuid, pageKey).String(); assets.PageAssetAddress(uuid, pageURL) != want {
				t.Errorf("PageAssetAddress = %q, want %q", assets.PageAssetAddress(uuid, pageURL), want)
			}
			if body, err := assets.ServeAssetData(uuid, pageKey); err != nil || string(body) != "<html></html>" {
				t.Errorf("ServeAssetData = %q, %v", body, err)
			}
			if after := o.version(t, uuid); after != before {
				t.Errorf("owner version moved %d -> %d", before, after)
			}
			if err := assets.Delete(uuid, pageKey); err != nil {
				t.Fatalf("Delete: %v", err)
			}
			if body, err := assets.ServeAssetData(uuid, pageKey); err == nil {
				t.Errorf("ServeAssetData after Delete = %q, want an error", body)
			}
		})
	}

	t.Run("an unknown owner keeps nothing", func(t *testing.T) {
		if _, err := assets.Save(missingUUID, "a.png", []byte("x")); err == nil {
			t.Error("Save for an unknown owner succeeded")
		}
		if _, err := assets.OwnedKeys(missingUUID); err == nil {
			t.Error("OwnedKeys for an unknown owner succeeded")
		}
	})
}

// Update edits the block as stored: concurrent Updates and SaveMetas each keep
// what the others wrote, and an Update that changes nothing writes nothing, moves
// no version and tells no listener.
func TestBlockContainer_UpdateStartsFromWhatIsStored(t *testing.T) {
	containers, st := newTestContainers(t)
	c, err := containers.Create(facedKind, map[string]interface{}{"title": "a"})
	if err != nil {
		t.Fatal(err)
	}
	const n = 8
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := containers.Update(c.UUID(), func(b *domain.SieveBlock) { b.Attrs[fmt.Sprintf("u%d", i)] = "set" }); err != nil {
				t.Errorf("Update %d: %v", i, err)
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := containers.SaveMeta(c.UUID(), func(m domain.DocumentMeta) { m.All()[fmt.Sprintf("m%d", i)] = "set" }); err != nil {
				t.Errorf("SaveMeta %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
	reloaded, err := reopen(t, st).Load(c.UUID())
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		if reloaded.Block().Attrs[fmt.Sprintf("u%d", i)] != "set" || reloaded.Storable().Meta()[fmt.Sprintf("m%d", i)] != "set" {
			t.Fatalf("Update or SaveMeta %d was lost: attrs %v, meta %v", i, reloaded.Block().Attrs, reloaded.Storable().Meta())
		}
	}
	if reloaded.Version() != c.Version()+n {
		t.Errorf("%d Updates moved the version %d → %d", n, c.Version(), reloaded.Version())
	}

	heard := &refreshes{}
	containers.SetChangeListener(heard)
	same, err := containers.Update(c.UUID(), func(b *domain.SieveBlock) { b.Attrs["u0"] = "set" })
	if err != nil {
		t.Fatal(err)
	}
	if same.Version() != reloaded.Version() || len(heard.uuids) != 0 {
		t.Errorf("an Update that changed nothing moved the version %d → %d or told %v", reloaded.Version(), same.Version(), heard.uuids)
	}
	changed, err := containers.Update(c.UUID(), func(b *domain.SieveBlock) { b.Attrs["title"] = "b" })
	if err != nil {
		t.Fatal(err)
	}
	if changed.Version() != reloaded.Version()+1 || changed.Storable().Meta()["sticky_title"] != "b" || len(heard.uuids) != 1 {
		t.Errorf("an Update gave version %d, face %v, told %v", changed.Version(), changed.Storable().Meta(), heard.uuids)
	}
	if _, err := containers.Update(missingUUID, func(*domain.SieveBlock) {}); !errors.Is(err, domain.ErrNotBlockContainer) {
		t.Errorf("Update of no container: %v", err)
	}
}
