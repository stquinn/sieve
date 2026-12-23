package requesthandlers

import (
	"testing"

	"sieve/sieve"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// fakeAsset is the minimum of store.AssetStorable these views read.
type fakeAsset struct {
	store.AssetStorable
	key   string
	blkID string
	body  []byte
}

func (f fakeAsset) Key() string   { return f.key }
func (f fakeAsset) BlkID() string { return f.blkID }
func (f fakeAsset) Body() []byte  { return f.body }

func TestAssetViews_labelledByTheirOwningBlock(t *testing.T) {
	// An asset is stored as <blockID><ext>, so the tab would otherwise list two
	// uuids and leave a user unable to tell two JSON files apart.
	assets := []store.Storable{
		fakeAsset{key: "01a01bcd-273b.json", blkID: "01a01bcd-273b"},
		fakeAsset{key: "01a01bcd-3ec8.json", blkID: "01a01bcd-3ec8"},
	}
	labels := map[string]assetLabel{
		"01a01bcd-273b": {Name: "swagger.yml"},
		"01a01bcd-3ec8": {Name: "payments-fixture.json"},
	}

	views := toAssetViews(testAssetDoc, assets, labelled(labels))
	if len(views) != 2 {
		t.Fatalf("views: got %d, want 2", len(views))
	}
	if views[0].Name != "swagger.yml" {
		t.Errorf("Name: got %q, want the owning block's title", views[0].Name)
	}
	if views[1].Name != "payments-fixture.json" {
		t.Errorf("Name: got %q, want the owning block's title", views[1].Name)
	}
	// The stored name survives for the tooltip — it is what you need when reading
	// the document directory by hand.
	if views[0].FileName != "01a01bcd-273b.json" {
		t.Errorf("FileName: got %q, want the name on disk", views[0].FileName)
	}
}

func TestAssetViews_unclaimedAssetKeepsItsFilename(t *testing.T) {
	// No block claims it (a smart-card's OG image is stored as <blockID>-img, so
	// it never matches) — the row must still be identifiable, not blank.
	views := toAssetViews(
		testAssetDoc,
		[]store.Storable{fakeAsset{key: "01a01bcd-9f2b-img.png", blkID: "01a01bcd-9f2b-img"}},
		labelled(map[string]assetLabel{"01a01bcd-9f2b": {Name: "Auth Design"}}),
	)
	if len(views) != 1 {
		t.Fatalf("views: got %d, want 1", len(views))
	}
	if views[0].Name != "01a01bcd-9f2b-img.png" {
		t.Errorf("Name: got %q, want the filename fallback", views[0].Name)
	}
}

func TestAssetViews_describedImageKeepsBothNameAndDescription(t *testing.T) {
	// An image that arrived as a file has BOTH: the name it came under and the AI's
	// description of it. The description must not displace the name — a description
	// says what a thing is, never which one it is.
	views := toAssetViews(
		testAssetDoc,
		[]store.Storable{fakeAsset{key: "01a01bcd-273b.png", blkID: "01a01bcd-273b"}},
		labelled(map[string]assetLabel{"01a01bcd-273b": {Name: "diagram.png", Detail: "A dark-themed editor screenshot"}}),
	)
	if views[0].Name != "diagram.png" {
		t.Errorf("Name: got %q, want the filename it arrived under", views[0].Name)
	}
	if views[0].Detail != "A dark-themed editor screenshot" {
		t.Errorf("Detail: got %q, want the description", views[0].Detail)
	}
}

func TestAssetViews_pastedImageFallsBackToItsDescription(t *testing.T) {
	// A clipboard paste has no filename, so there is nothing to name it but the
	// description — which still beats showing a uuid.
	views := toAssetViews(
		testAssetDoc,
		[]store.Storable{fakeAsset{key: "01a01bcd-9f2b.png", blkID: "01a01bcd-9f2b"}},
		labelled(map[string]assetLabel{"01a01bcd-9f2b": {Detail: "A dark-themed editor screenshot"}}),
	)
	if views[0].Name != "A dark-themed editor screenshot" {
		t.Errorf("Name: got %q, want the description as the fallback", views[0].Name)
	}
	if views[0].Detail != "" {
		t.Errorf("Detail: got %q, want it empty rather than repeating the name", views[0].Detail)
	}
}

func TestAssetViews_unreadableBlocksAreSafe(t *testing.T) {
	// A document whose blocks cannot be read yields an empty index. A label is a
	// nicety, so the panel still renders; whether a block holds the asset is not
	// known, so it is never offered as unused.
	views := toAssetViews(
		testAssetDoc,
		[]store.Storable{fakeAsset{key: "01a01bcd-273b.png", blkID: "01a01bcd-273b"}},
		assetIndex{},
	)
	if len(views) != 1 || views[0].Name != "01a01bcd-273b.png" {
		t.Fatalf("got %+v, want the filename fallback", views)
	}
	if !views[0].InUse {
		t.Error("an unread document's asset must not be deletable")
	}
}

func TestAssetViews_labelledByOpaqueAssetKeyOrStem(t *testing.T) {
	assets := []store.Storable{
		fakeAsset{key: "0194820a-81c2-7d34.png", blkID: "0194820a-81c2-7d34"},
		fakeAsset{key: "0194820a-9999-7d34.svg", blkID: "0194820a-9999-7d34"},
	}
	labels := map[string]assetLabel{
		"0194820a-81c2-7d34.png": {Name: "Architecture Diagram"},
		"0194820a-9999-7d34":     {Name: "Flowchart"},
	}

	views := toAssetViews(testAssetDoc, assets, labelled(labels))
	if len(views) != 2 {
		t.Fatalf("views: got %d, want 2", len(views))
	}
	if views[0].Name != "Architecture Diagram" {
		t.Errorf("views[0].Name: got %q, want %q", views[0].Name, "Architecture Diagram")
	}
	if views[1].Name != "Flowchart" {
		t.Errorf("views[1].Name: got %q, want %q", views[1].Name, "Flowchart")
	}
	// The thumbnail is fetched from the served route; the type is the key's.
	if want := "/ui/assets/" + testAssetDoc + "/0194820a-9999-7d34.svg"; views[1].SrcURL != want {
		t.Errorf("views[1].SrcURL: got %q, want %q", views[1].SrcURL, want)
	}
	if views[1].MimeType != "image/svg+xml" || !views[1].IsImage {
		t.Errorf("views[1]: type %q image %v, want an image/svg+xml image", views[1].MimeType, views[1].IsImage)
	}
}

// testAssetDoc is the document the view tests' assets belong to.
const testAssetDoc = "0194820a-0000-7d34-8000-00000000d0c0"

// labelled is an index of a readable document holding no asset, carrying labels.
func labelled(labels map[string]assetLabel) assetIndex {
	return assetIndex{labels: labels, known: true}
}

// One walk of the blocks answers both questions: what each asset is called, and
// which block holds it. Only a holder whose kind places its held assets (a
// smart-image, a reference) is named for a placement to carry its view. An asset
// a child holds is the child's: labelled from it and held by it, not by the
// block holding the child.
func TestIndexBlocks_labelsAndHoldersFromOneWalk(t *testing.T) {
	reg := newTestRegistry()
	reg.Register(processors.NewAIBlockProcessor(block.BlockServices{}, reg))
	reg.Register(processors.NewSmartImageProcessor(block.BlockServices{}))
	reg.Register(processors.NewDiagramProcessor(block.BlockServices{}))
	reg.Register(processors.NewReferenceProcessor(block.BlockServices{}, reg))
	reg.Register(processors.NewWebClipBlockProcessor(block.BlockServices{}))

	const doc = "0194820a-0000-7d34-8000-00000000d0c1"
	const other = "0194820a-0000-7d34-8000-00000000d0c2"
	docBody := "```smart-image\nid: img-blk-1\nsrc: sieve://" + doc + "/0194820a-81c2-7d34.png\ntitle: Architecture\n```\n\n" +
		"```diagram\nid: diag-blk-1\nsvgAsset: /0194820a-9999-7d34.svg\nsummary: Flowchart\n```\n\n" +
		"```web-clip\nid: clip-blk-1\npage: sieve://" + doc + "/page-suzuka.html\ntitle: Suzuka Report\n```\n\n" +
		"```reference\nid: ref-blk-1\nuri: sieve://" + doc + "/日本.pdf\ncache:\n  title: Plan.pdf\n```\n\n" +
		"```reference\nid: ref-blk-3\nuri: sieve://" + doc + "/caf%C3%A9.pdf\ncache:\n  title: Menu.pdf\n```\n\n" +
		"```reference\nid: ref-blk-2\nuri: sieve://" + other + "/foreign.pdf\ncache:\n  title: Foreign\n```\n\n" +
		"```ai-block\nid: ab-blk-1\nstatus: COMPLETE\nsummary: The exchange\nanswer:\n  - kind: smart-image\n    attrs:\n" +
		"      id: img-child-1\n      src: sieve://" + doc + "/child.png\n      title: Child Chart\n```\n"
	blocks, err := block.NewDocumentCodec(reg).Deserialize(docBody)
	if err != nil {
		t.Fatalf("Deserialize: %v", err)
	}
	idx := (&MetaHandler{ServiceProvider: &sieve.ServiceProvider{Registry: reg}}).indexBlocks(doc, blocks)
	for _, tc := range []struct {
		key, name, detail string
	}{
		{"img-blk-1", "Architecture", ""},
		{"0194820a-81c2-7d34.png", "Architecture", ""},
		{"0194820a-81c2-7d34", "Architecture", ""},
		{"0194820a-9999-7d34.svg", "", "Flowchart"},
		{"0194820a-9999-7d34", "", "Flowchart"},
		{"page-suzuka.html", "Suzuka Report", ""},
		{"page-suzuka", "Suzuka Report", ""},
		{"日本.pdf", "Plan.pdf", ""},
		{"café.pdf", "Menu.pdf", ""},
		{"foreign.pdf", "", ""},
		{"img-child-1", "Child Chart", ""},
		{"child.png", "Child Chart", ""},
		{"child", "Child Chart", ""},
	} {
		if got := idx.labels[tc.key]; got.Name != tc.name || got.Detail != tc.detail {
			t.Errorf("labels[%q] = %+v, want Name %q Detail %q", tc.key, got, tc.name, tc.detail)
		}
	}

	file := func(name string) store.Storable { return fakeAsset{key: name, blkID: name} }
	views := toAssetViews(doc, []store.Storable{
		file("0194820a-81c2-7d34.png"), file("0194820a-9999-7d34.svg"), file("page-suzuka.html"), file("café.pdf"), file("foreign.pdf"), file("loose.png"),
		file("child.png"),
	}, idx)
	for i, want := range []struct {
		inUse  bool
		holder string
	}{
		{true, "img-blk-1"},
		{true, ""},
		{true, ""},
		{true, "ref-blk-3"},
		{false, ""},
		{false, ""},
		{true, "img-child-1"},
	} {
		v := views[i]
		if v.InUse != want.inUse || v.HolderID != want.holder {
			t.Errorf("%s: InUse %v HolderID %q; want %v %q", v.FileName, v.InUse, v.HolderID, want.inUse, want.holder)
		}
		if wantAddr := domain.NewLeafAddress(doc, v.FileName).String(); v.Address != wantAddr {
			t.Errorf("%s: Address %q, want %q", v.FileName, v.Address, wantAddr)
		}
	}
	if child := views[6]; child.Name != "Child Chart" {
		t.Errorf("child.png is listed as %q, want its holder's title", child.Name)
	}
}

// A notebook's assets are held by what names them: its strokes log by the notebook itself, its
// facts naming it, and a page's image by that page, open or closed. The Assets tab shows both in
// use with no holder to scroll to.
func TestNotebookAssets_AreHeldByTheNotebookOrItsPage(t *testing.T) {
	fs, err := filestore.NewFileStore(t.TempDir(), "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	rig := newContainerRig(t, fs, 0, nil, nil)
	ds, es, notebooks := rig.ds, rig.es, rig.notebooks
	rig.registry.Register(notebook.NewInkPageKind(rig.registry))
	assets := services.NewAssetService(fs, "")
	h := &MetaHandler{ServiceProvider: &sieve.ServiceProvider{Registry: rig.registry, Documents: ds, Assets: assets, Editor: es, Events: rig.events}}

	const page = "019a0000-0000-7000-8000-000000000011"
	nb := newStoredNotebook(t, fs, notebooks, nil)
	uuid := nb.UUID()
	image := domain.NewLeafAddress(uuid, "page-1.png").String()
	if _, err := notebooks.Update(uuid, func(n *domain.Notebook) {
		n.Rebuild([]domain.SieveBlock{{ID: page, Kind: domain.PageKind, Attrs: map[string]interface{}{"id": page, notebook.AttrPageImage: image}}})
	}); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{notebook.StrokesKey, "page-1.png", "unused.png"} {
		if _, err := assets.Save(uuid, key, []byte{0x89, 0x50, 0x4E, 0x47}); err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
	}

	for _, state := range []string{"closed", "open"} {
		if state == "open" {
			if err := es.Open(uuid); err != nil {
				t.Fatalf("Open: %v", err)
			}
		}
		owned, err := assets.Owned(uuid)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range toAssetViews(uuid, owned, h.indexAssets(uuid)) {
			if want := v.FileName != "unused.png"; v.InUse != want || v.HolderID != "" {
				t.Errorf("the %s notebook's %s in use %v, holder %q; want in use %v and no holder", state, v.FileName, v.InUse, v.HolderID, want)
			}
		}
	}
}
