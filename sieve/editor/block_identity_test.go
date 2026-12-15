package editor

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"sieve/ident"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
	"sieve/store"
)

// Open mints handles for handle-less prose into the shadow's Doc, so the shadow
// is the single source of identity (load-through-shadow then returns real ids).
func TestOpen_MintsHandlelessProseIntoShadow(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("Just some prose with no handle."))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()

	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	shadow := es.shadowFor(uuid)
	if shadow == nil || len(shadow.Blocks) != 1 {
		t.Fatalf("unexpected shadow doc: %+v", shadow)
	}
	if !ident.Valid(shadow.Blocks[0].ID) {
		t.Fatalf("Open did not mint a durable handle: %q", shadow.Blocks[0].ID)
	}
}

// Re-opening a doc whose prose handle was already persisted keeps the SAME id —
// minting only fills empty handles, so identity is stable across reopen.
func TestOpen_PersistedHandleSurvivesReopen(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("Stable prose."))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()

	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open 1: %v", err)
	}
	first := es.shadowFor(uuid).Blocks[0].ID
	if err := es.Flush(uuid); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	es.Close(uuid)

	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open 2: %v", err)
	}
	second := es.shadowFor(uuid).Blocks[0].ID
	if second != first {
		t.Fatalf("handle not stable across reopen: %q -> %q", first, second)
	}
}

// A legacy document — short handles minted by the pre-#75 scheme — is upgraded to
// UUIDs the first time it is opened, and in-document refs follow.
func TestOpen_MigratesLegacyBlockIDs(t *testing.T) {
	reg := newTestRegistry(processors.NewCodeBlockProcessor(block.BlockServices{}))

	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("<!--s:pr-aaaa-->\nProse.\n<!--/s:pr-aaaa-->\n\n" +
		"```code\nid: co-1\nref: pr-aaaa\nsource: x\n```"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()

	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer waitJobs(t, es, uuid)

	blocks := es.shadowFor(uuid).SnapshotBlocks()
	if len(blocks) != 2 {
		t.Fatalf("want 2 blocks, got %d", len(blocks))
	}
	for i, b := range blocks {
		if !ident.Valid(b.ID) {
			t.Fatalf("block %d id %q not migrated", i, b.ID)
		}
	}
	if got := blocks[1].Ref(); got != blocks[0].ID {
		t.Fatalf("ref not rewritten: %q, want %q", got, blocks[0].ID)
	}
}

// The upgrade must reach DISK at open, not merely sit in memory behind the
// autosave debounce: until it lands, a reopen would mint different ids and any
// address taken from this document — including a block id a dispatched job is
// holding — would stop resolving.
func TestOpen_MigrationPersistsImmediately(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	// A long debounce: if the migration only armed the timer, nothing would be on
	// disk yet and this test would catch it.
	es := newTestEditor(t, reg, ds, st, time.Hour)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("<!--s:pr-aaaa-->\nProse.\n<!--/s:pr-aaaa-->"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()

	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	inMemory := es.shadowFor(uuid).Blocks[0].ID

	reloaded, err := ds.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("LoadByUUID: %v", err)
	}
	body := string(reloaded.Body())
	if strings.Contains(body, "pr-aaaa") {
		t.Fatalf("legacy handle still on disk after open:\n%s", body)
	}
	if !strings.Contains(body, inMemory) {
		t.Fatalf("migrated id %q not persisted; disk body:\n%s", inMemory, body)
	}
}

// Opening any container migrates every block it holds, children included, and
// stores the migration at once: a child whose id another block of the container
// holds is re-identified, a child with a valid unique id keeps it, and no
// top-level id moves, a notebook page's least of all. Each case stores a
// container whose top-level blocks are tops, one of which holds a child "dup",
// whose id is tops[0], and a child "unique".
func TestOpen_MigratesTheChildrenOfEveryContainer(t *testing.T) {
	reg := newTestRegistry()
	const (
		topA   = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4e01"
		topB   = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4e02"
		unique = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4e03"
	)
	children := func(dup string) domain.Elements {
		return domain.Elements{
			domain.NewSieveBlock(block.KindProse, dup, map[string]interface{}{"content": "dup"}),
			domain.NewSieveBlock(block.KindProse, unique, map[string]interface{}{"content": "unique"}),
		}
	}
	answering := func(id string, answer domain.Elements) domain.SieveBlock {
		b := domain.NewSieveBlock(block.KindAIBlock, id, map[string]interface{}{"status": block.BlockStatusComplete})
		b.SetElements(block.AnswerAttr, answer)
		return b
	}
	// walked is the top-level ids of blocks, in order, and the id of every child
	// by its content.
	walked := func(blocks []domain.SieveBlock) ([]string, map[string]string) {
		var tops []string
		ids := map[string]string{}
		for b, holders := range reg.Walk(blocks) {
			if len(holders) == 0 {
				tops = append(tops, b.ID)
			} else {
				ids[b.Content()] = b.ID
			}
		}
		return tops, ids
	}
	for _, tc := range []struct {
		name  string
		store func(t *testing.T, st store.Store, ds *services.DocumentService, chats *services.ChatService, notebooks *fakeNotebooks) (uuid string, tops []string)
	}{
		{"a document", func(t *testing.T, _ store.Store, ds *services.DocumentService, _ *services.ChatService, _ *fakeNotebooks) (string, []string) {
			body, err := block.NewDocumentCodec(reg).Serialize([]domain.SieveBlock{
				domain.NewSieveBlock(block.KindProse, topA, map[string]interface{}{"content": "top"}),
				answering(topB, children(topA)),
			})
			if err != nil {
				t.Fatalf("Serialize: %v", err)
			}
			doc := newBuffer(t, ds)
			doc.SetBody([]byte(body))
			if doc, err = ds.Save(doc); err != nil {
				t.Fatalf("Save: %v", err)
			}
			return doc.UUID(), []string{topA, topB}
		}},
		{"a chat", func(t *testing.T, _ store.Store, _ *services.DocumentService, chats *services.ChatService, _ *fakeNotebooks) (string, []string) {
			c := newChat(t, chats)
			c.SetExchanges([]domain.SieveBlock{answering(topA, nil), answering(topB, children(topA))})
			if _, err := chats.Save(c); err != nil {
				t.Fatalf("Save: %v", err)
			}
			return c.UUID(), []string{topA, topB}
		}},
		{"a notebook", func(t *testing.T, _ store.Store, _ *services.DocumentService, _ *services.ChatService, notebooks *fakeNotebooks) (string, []string) {
			uuid := storeIdeas(t, notebooks)
			editNotebook(t, notebooks, uuid, func(_ map[string]string, _ []domain.SieveBlock) []domain.SieveBlock {
				return []domain.SieveBlock{
					notebookPage(notebookPage1, nil),
					notebookPage(notebookPage2, map[string]interface{}{notebook.AttrTranscript: children(notebookPage1), notebook.AttrTranscriptKey: "k1",
						"status": block.BlockStatusComplete}),
				}
			})
			return uuid, []string{notebookPage1, notebookPage2}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chats, notebooks, ds, st := newTestChats(t, reg)
			reg.Register(processors.NewAIBlockProcessor(block.BlockServices{}, reg))
			reg.Register(notebook.NewInkPageKind(reg))
			es := newTestEditorOver(st, reg, ds, chats, notebooks, time.Hour)
			notebooks.SetChangeListener(es)
			t.Cleanup(es.Stop)
			uuid, tops := tc.store(t, st, ds, chats, notebooks)

			if err := es.Open(uuid); err != nil {
				t.Fatalf("Open: %v", err)
			}
			held, err := es.Blocks(uuid)
			if err != nil {
				t.Fatalf("Blocks: %v", err)
			}
			stored, err := es.stored(uuid)
			if err != nil {
				t.Fatalf("stored: %v", err)
			}
			heldTops, heldIDs := walked(held)
			storedTops, storedIDs := walked(stored.Blocks())
			if !slices.Equal(heldTops, tops) || !slices.Equal(storedTops, tops) {
				t.Errorf("top-level ids held %v, stored %v; want %v", heldTops, storedTops, tops)
			}
			if dup := heldIDs["dup"]; !ident.Valid(dup) || dup == tops[0] {
				t.Errorf("the duplicate child holds %q, want a new uuid", dup)
			}
			if heldIDs["unique"] != unique {
				t.Errorf("the unique child holds %q, want %q", heldIDs["unique"], unique)
			}
			if !maps.Equal(heldIDs, storedIDs) {
				t.Errorf("the children are held as %v and stored as %v", heldIDs, storedIDs)
			}
		})
	}
}

// Open is idempotent: a second Open on an already-open uuid reuses the existing
// shadow (same minted ids, no reload), so load-through-shadow and the WS share
// one identity. (The HTTP load ensures-open before the WS connection does.)
func TestOpen_Idempotent_ReusesShadow(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("Some prose."))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()

	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open 1: %v", err)
	}
	shadow1 := es.shadowFor(uuid)
	id1 := shadow1.Blocks[0].ID

	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open 2: %v", err)
	}
	shadow2 := es.shadowFor(uuid)
	if shadow2 != shadow1 {
		t.Fatal("second Open replaced the shadow instead of reusing it")
	}
	if shadow2.Blocks[0].ID != id1 {
		t.Fatalf("second Open re-minted: %q -> %q", id1, shadow2.Blocks[0].ID)
	}
}

// Load-through-shadow: FrontendBlocks returns the OPEN shadow's blocks, so the
// minted prose handle reaches the client as a real data-id (sync cache seeded).
func TestFrontendBlocks_ReturnsShadowMintedIDs(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("Prose needing a handle."))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()

	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	blocks, ok := es.FrontendBlocks(uuid)
	if !ok || len(blocks) != 1 {
		t.Fatalf("FrontendBlocks: ok=%v blocks=%+v", ok, blocks)
	}
	if blocks[0].Kind != block.KindProse || !ident.Valid(blocks[0].ID) {
		t.Fatalf("expected minted prose block, got %+v", blocks[0])
	}
	if blocks[0].Attrs["content"] != "Prose needing a handle." {
		t.Fatalf("content not preserved: %v", blocks[0].Attrs["content"])
	}
}

func TestFrontendBlocks_ClosedDocReturnsFalse(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)
	if _, ok := es.FrontendBlocks("not-open"); ok {
		t.Fatal("expected ok=false for an unopened uuid")
	}
}
