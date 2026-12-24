package editor

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
	"sieve/store"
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

func TestPanelAssets_labelledByTheirOwningBlock(t *testing.T) {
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

	views := labelled(labels).assets(testAssetDoc, assets)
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

func TestPanelAssets_unclaimedAssetKeepsItsFilename(t *testing.T) {
	// No block claims it (a smart-card's OG image is stored as <blockID>-img, so
	// it never matches) — the row must still be identifiable, not blank.
	views := labelled(map[string]assetLabel{"01a01bcd-9f2b": {Name: "Auth Design"}}).assets(testAssetDoc, []store.Storable{fakeAsset{key: "01a01bcd-9f2b-img.png", blkID: "01a01bcd-9f2b-img"}})
	if len(views) != 1 {
		t.Fatalf("views: got %d, want 1", len(views))
	}
	if views[0].Name != "01a01bcd-9f2b-img.png" {
		t.Errorf("Name: got %q, want the filename fallback", views[0].Name)
	}
}

func TestPanelAssets_describedImageKeepsBothNameAndDescription(t *testing.T) {
	// An image that arrived as a file has BOTH: the name it came under and the AI's
	// description of it. The description must not displace the name — a description
	// says what a thing is, never which one it is.
	views := labelled(map[string]assetLabel{"01a01bcd-273b": {Name: "diagram.png", Detail: "A dark-themed editor screenshot"}}).assets(testAssetDoc, []store.Storable{fakeAsset{key: "01a01bcd-273b.png", blkID: "01a01bcd-273b"}})
	if views[0].Name != "diagram.png" {
		t.Errorf("Name: got %q, want the filename it arrived under", views[0].Name)
	}
	if views[0].Detail != "A dark-themed editor screenshot" {
		t.Errorf("Detail: got %q, want the description", views[0].Detail)
	}
}

func TestPanelAssets_pastedImageFallsBackToItsDescription(t *testing.T) {
	// A clipboard paste has no filename, so there is nothing to name it but the
	// description — which still beats showing a uuid.
	views := labelled(map[string]assetLabel{"01a01bcd-9f2b": {Detail: "A dark-themed editor screenshot"}}).assets(testAssetDoc, []store.Storable{fakeAsset{key: "01a01bcd-9f2b.png", blkID: "01a01bcd-9f2b"}})
	if views[0].Name != "A dark-themed editor screenshot" {
		t.Errorf("Name: got %q, want the description as the fallback", views[0].Name)
	}
	if views[0].Detail != "" {
		t.Errorf("Detail: got %q, want it empty rather than repeating the name", views[0].Detail)
	}
}

func TestPanelAssets_unreadableBlocksAreSafe(t *testing.T) {
	// A document whose blocks cannot be read yields an empty index. A label is a
	// nicety, so the panel still renders; whether a block holds the asset is not
	// known, so it is never offered as unused.
	views := assetIndex{}.assets(testAssetDoc, []store.Storable{fakeAsset{key: "01a01bcd-273b.png", blkID: "01a01bcd-273b"}})
	if len(views) != 1 || views[0].Name != "01a01bcd-273b.png" {
		t.Fatalf("got %+v, want the filename fallback", views)
	}
	if !views[0].InUse {
		t.Error("an unread document's asset must not be deletable")
	}
}

func TestPanelAssets_labelledByOpaqueAssetKeyOrStem(t *testing.T) {
	assets := []store.Storable{
		fakeAsset{key: "0194820a-81c2-7d34.png", blkID: "0194820a-81c2-7d34"},
		fakeAsset{key: "0194820a-9999-7d34.svg", blkID: "0194820a-9999-7d34"},
	}
	labels := map[string]assetLabel{
		"0194820a-81c2-7d34.png": {Name: "Architecture Diagram"},
		"0194820a-9999-7d34":     {Name: "Flowchart"},
	}

	views := labelled(labels).assets(testAssetDoc, assets)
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
	if want := "/ui/assets/" + testAssetDoc + "/0194820a-9999-7d34.svg"; views[1].URL != want {
		t.Errorf("views[1].URL: got %q, want %q", views[1].URL, want)
	}
	if views[1].MimeType != "image/svg+xml" || !views[1].Image {
		t.Errorf("views[1]: type %q image %v, want an image/svg+xml image", views[1].MimeType, views[1].Image)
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
	docBody := "```smart-image\nid: 0190a1b2-c3d4-7e5f-8a9b-000000000100\nsrc: sieve://" + doc + "/0194820a-81c2-7d34.png\ntitle: Architecture\n```\n\n" +
		"```diagram\nid: 0190a1b2-c3d4-7e5f-8a9b-000000000101\nsvgAsset: /0194820a-9999-7d34.svg\nsummary: Flowchart\n```\n\n" +
		"```web-clip\nid: 0190a1b2-c3d4-7e5f-8a9b-000000000102\npage: sieve://" + doc + "/page-suzuka.html\ntitle: Suzuka Report\n```\n\n" +
		"```reference\nid: 0190a1b2-c3d4-7e5f-8a9b-000000000103\nuri: sieve://" + doc + "/日本.pdf\ncache:\n  title: Plan.pdf\n```\n\n" +
		"```reference\nid: 0190a1b2-c3d4-7e5f-8a9b-000000000105\nuri: sieve://" + doc + "/caf%C3%A9.pdf\ncache:\n  title: Menu.pdf\n```\n\n" +
		"```reference\nid: 0190a1b2-c3d4-7e5f-8a9b-000000000104\nuri: sieve://" + other + "/foreign.pdf\ncache:\n  title: Foreign\n```\n\n" +
		"```ai-block\nid: 0190a1b2-c3d4-7e5f-8a9b-000000000106\nstatus: COMPLETE\nsummary: The exchange\nanswer:\n  - kind: smart-image\n    attrs:\n" +
		"      id: img-child-1\n      src: sieve://" + doc + "/child.png\n      title: Child Chart\n```\n"
	blocks, err := block.NewDocumentCodec(reg).Deserialize(docBody)
	if err != nil {
		t.Fatalf("Deserialize: %v", err)
	}
	idx := (&editorService{registry: reg}).indexBlocks(doc, blocks)
	for _, tc := range []struct {
		key, name, detail string
	}{
		{"0190a1b2-c3d4-7e5f-8a9b-000000000100", "Architecture", ""},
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
	views := idx.assets(doc, []store.Storable{
		file("0194820a-81c2-7d34.png"), file("0194820a-9999-7d34.svg"), file("page-suzuka.html"), file("café.pdf"), file("foreign.pdf"), file("loose.png"),
		file("child.png"),
	})
	for i, want := range []struct {
		inUse  bool
		holder string
	}{
		{true, "0190a1b2-c3d4-7e5f-8a9b-000000000100"},
		{true, ""},
		{true, ""},
		{true, "0190a1b2-c3d4-7e5f-8a9b-000000000105"},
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

// panelRig is an editor over a chat service, a fakeNotebooks and a document service of one store.
type panelRig struct {
	*editorService
	chats *services.ChatService
	books *fakeNotebooks
	st    store.Store
}

func newPanelRig(t *testing.T) panelRig {
	t.Helper()
	reg := newTestRegistry()
	reg.Register(processors.NewAIBlockProcessor(block.BlockServices{}, reg))
	reg.Register(notebook.NewInkPageKind(reg))
	chats, books, ds, st := newTestChats(t, reg)
	return panelRig{newTestEditorOver(st, reg, ds, chats, books, 0), chats, books, st}
}

// keep keeps each of keys beside container uuid.
func (r panelRig) keep(t *testing.T, uuid string, keys ...string) {
	t.Helper()
	assets := services.NewAssetService(r.st, "")
	for _, key := range keys {
		if _, err := assets.Save(uuid, key, []byte{0x89, 0x50, 0x4E, 0x47}); err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
	}
}

// panel is container uuid's panel, which there is.
func (r panelRig) panel(t *testing.T, uuid string) ContainerPanel {
	t.Helper()
	p, err := r.ContainerPanel(uuid)
	if err != nil || p == nil {
		t.Fatalf("ContainerPanel = %v, %v", p, err)
	}
	return *p
}

// A document's panel is what its .meta says, unset as empty, and its versions, the newest first.
func TestContainerPanel_OfADocument(t *testing.T) {
	r := newPanelRig(t)
	doc := newBuffer(t, r.documents)
	uuid := doc.UUID()
	bare := r.panel(t, uuid)
	if bare.Kind != domain.KindBuffer || bare.ReadOnly || bare.Chat != nil || bare.Notebook != nil || bare.Assets == nil || bare.Versions == nil {
		t.Errorf("a new buffer's panel is %+v", bare)
	}
	if d := bare.Document; d.Status != domain.StatusUnfiled || d.Intent != "" || d.AIKeep != nil || d.Summary != "" || d.Created.IsZero() {
		t.Errorf("a new buffer's facts are %+v", d)
	}

	for _, body := range []string{"First.", "Second."} {
		doc.SetBody([]byte(body))
		meta := doc.Storable().Meta()
		maps.Copy(meta, map[string]string{"ai_keep": "false", "summary": "Plans.", "user_suggested_name": "Mine", "tags": "[a, b]"})
		doc.Storable().SetMeta(meta)
		var err error
		if doc, err = r.documents.Save(doc); err != nil {
			t.Fatal(err)
		}
	}
	p := r.panel(t, uuid)
	if d := p.Document; d.AIKeep == nil || *d.AIKeep || d.Summary != "Plans." || d.GivenName != "Mine" || !slices.Equal(d.Tags, []string{"a", "b"}) {
		t.Errorf("the document's facts are %+v", d)
	}
	stored, err := r.documents.LoadByUUID(uuid)
	if err != nil {
		t.Fatal(err)
	}
	var want []PanelVersion
	for _, v := range stored.Versions() {
		want = append(want, PanelVersion{ID: v.ID, Created: v.Created, Size: v.Size})
	}
	if len(want) == 0 || !reflect.DeepEqual(p.Versions, want) {
		t.Errorf("the versions are %+v, want %+v", p.Versions, want)
	}
}

// A chat's panel is its description, who described it, and the name a person gave it. It keeps no
// versions, and held open it takes no writes from the page, which its assets then offer none of.
func TestContainerPanel_OfAChat(t *testing.T) {
	for _, tc := range []struct {
		name  string
		shape func(t *testing.T, chats *services.ChatService, uuid string)
		title string
		given string
		want  Description
	}{
		{"undescribed", func(*testing.T, *services.ChatService, string) {}, "What errors can a parser raise?", "", Description{}},
		{"described by the AI", func(t *testing.T, chats *services.ChatService, uuid string) {
			if _, err := chats.Describe(uuid, domain.NoteMetadata{Title: "Parser errors", Summary: "Three kinds.",
				Keywords: []string{"parser", "errors"}, Categories: []string{"Code"}, CLI: "agy"}, 1); err != nil {
				t.Fatal(err)
			}
		}, "Parser errors", "", Description{Summary: "Three kinds.", Keywords: []string{"parser", "errors"}, Categories: []string{"Code"}, CLI: "agy"}},
		{"named by hand", func(t *testing.T, chats *services.ChatService, uuid string) {
			if _, err := chats.Rename(uuid, "Mine"); err != nil {
				t.Fatal(err)
			}
		}, "Mine", "Mine", Description{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPanelRig(t)
			chat := newChat(t, r.chats)
			chat.SetExchanges([]domain.SieveBlock{answeredExchange("What errors can a parser raise?", "Three kinds.")})
			if _, err := r.chats.Save(chat); err != nil {
				t.Fatal(err)
			}
			tc.shape(t, r.chats, chat.UUID())
			r.keep(t, chat.UUID(), "hello.png")
			if err := r.Open(chat.UUID()); err != nil {
				t.Fatal(err)
			}
			p := r.panel(t, chat.UUID())
			if p.Kind != domain.ChatKind || p.Name != tc.title || !p.ReadOnly || len(p.Versions) != 0 || len(p.Assets) != 1 || p.Assets[0].InUse {
				t.Errorf("the chat's panel is %+v", p)
			}
			if p.Chat.GivenName != tc.given || p.Chat.Modified.IsZero() {
				t.Errorf("the chat's facts are %+v", p.Chat)
			}
			got := p.Chat.Description
			if (got.AIEvaluated != "") != (tc.want.CLI != "") {
				t.Errorf("described at %q by %q", got.AIEvaluated, got.CLI)
			}
			if got.Summary != tc.want.Summary || got.CLI != tc.want.CLI || !slices.Equal(got.Keywords, tc.want.Keywords) || !slices.Equal(got.Categories, tc.want.Categories) {
				t.Errorf("the description is %+v, want %+v", got, tc.want)
			}
		})
	}
}

// A notebook's assets are held by what names them: its strokes log by the notebook itself, its
// facts naming it, and a page's image by that page, open or closed, each in use with no holder to
// place it from.
func TestContainerPanel_ANotebooksAssetsAreHeldByItOrItsPage(t *testing.T) {
	r := newPanelRig(t)
	const page = "019a0000-0000-7000-8000-000000000011"
	uuid := r.books.add(t, func(uuid string) map[string]string {
		return domain.NotebookFacts{Title: "Ideas", Source: domain.NewLeafAddress(uuid, notebook.StrokesKey).String()}.Meta()
	})
	if _, err := r.books.Update(uuid, func(n *domain.Notebook) {
		n.Rebuild([]domain.SieveBlock{{ID: page, Kind: domain.PageKind, Attrs: map[string]interface{}{
			"id": page, notebook.AttrPageImage: domain.NewLeafAddress(uuid, "page-1.png").String()}}})
	}); err != nil {
		t.Fatal(err)
	}
	r.keep(t, uuid, notebook.StrokesKey, "page-1.png", "unused.png")

	for _, state := range []string{"closed", "open"} {
		if state == "open" {
			if err := r.Open(uuid); err != nil {
				t.Fatalf("Open: %v", err)
			}
		}
		p := r.panel(t, uuid)
		if len(p.Assets) != 3 || p.Notebook == nil || p.Name != "Ideas" {
			t.Fatalf("the %s notebook's panel is %+v", state, p)
		}
		for _, a := range p.Assets {
			if want := a.FileName != "unused.png"; a.InUse != want || a.HolderID != "" {
				t.Errorf("the %s notebook's %s in use %v, holder %q; want in use %v and no holder", state, a.FileName, a.InUse, a.HolderID, want)
			}
		}
	}
}

func TestContainerPanel_OfNoContainerIsNone(t *testing.T) {
	if p, err := newPanelRig(t).ContainerPanel("019a0000-0000-7000-8000-00000000dead"); p != nil || err != nil {
		t.Errorf("ContainerPanel = %+v, %v; want none", p, err)
	}
}
