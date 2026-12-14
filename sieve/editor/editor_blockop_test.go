package editor

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/services"
)

// onChangeProbeProcessor isolates the uniform update pipeline: OnChange stamps a
// marker (proving the pipeline invoked it) and InitAttrs seeds COMPLETE (never
// PENDING) so an update dispatches no background job — keeping the test
// deterministic (no goroutine racing temp-dir cleanup).
type onChangeProbeProcessor struct {
	testRunJobProcessor
}

func (p *onChangeProbeProcessor) InitAttrs(id string, overrides map[string]interface{}) map[string]interface{} {
	attrs := map[string]interface{}{"id": id, "status": block.BlockStatusComplete}
	for k, v := range overrides {
		attrs[k] = v
	}
	return attrs
}

func (p *onChangeProbeProcessor) OnChange(blk *domain.SieveBlock) {
	if blk.Attrs == nil {
		blk.Attrs = map[string]interface{}{}
	}
	blk.Attrs["onChangeRan"] = "yes"
}

func frontendBlockByID(t *testing.T, es *EditorService, uuid, id string) block.FrontendBlock {
	t.Helper()
	blocks, ok := es.FrontendBlocks(uuid)
	if !ok {
		t.Fatalf("FrontendBlocks: no shadow for %q", uuid)
	}
	for _, b := range blocks {
		if b.ID == id {
			return b
		}
	}
	t.Fatalf("block %q not found among %d", id, len(blocks))
	return block.FrontendBlock{}
}

// blockIDOfKind returns the id of the first block of kind in the open document.
// Fixture bodies are written with readable legacy handles ("pb-1", "co-1"), which
// NewShadow upgrades to UUIDs on load (#75), so a test that needs to address a
// fixture block asks for its real id instead of naming one.
func blockIDOfKind(t *testing.T, es *EditorService, uuid, kind string) string {
	t.Helper()
	blocks, ok := es.FrontendBlocks(uuid)
	if !ok {
		t.Fatalf("FrontendBlocks: no shadow for %q", uuid)
	}
	for _, b := range blocks {
		if b.Kind == kind {
			return b.ID
		}
	}
	t.Fatalf("no %q block among %d", kind, len(blocks))
	return ""
}

// The converged update-block op runs the FULL uniform pipeline for a structured
// block: MERGE the partial patch (keep existing keys, not replace), run
// processor.OnChange, and notify the client with the merged result — the behaviour
// the retired block-update message had, now reached through the single block-op path.
// A map-valued attr (a reference's cache) merges like any other.
func TestHandleBlockOp_structuredUpdateMergesRunsOnChangeAndNotifies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		resetRegistry()
		block.RegisterProcessor(&onChangeProbeProcessor{
			testRunJobProcessor: testRunJobProcessor{FencedDeserializer: block.FencedDeserializer{Kind: "probe"}},
		})

		ds, st := newTestDocumentService(t)
		es := newTestEditor(t, ds, st, 0)

		var notified map[string]interface{}
		notifyCalled := make(chan struct{}, 1)
		es.SetLifecycleListener(&mockLifecycleListener{
			onUpdated: func(_, _ string, attrs map[string]interface{}) {
				notified = attrs
				select {
				case notifyCalled <- struct{}{}:
				default:
				}
			},
		})

		doc := newBuffer(t, ds)
		doc.SetBody([]byte("```probe\nid: pb-1\nkeep: original\nstatus: COMPLETE\n```"))
		doc, _ = ds.Save(doc)
		uuid := doc.UUID()
		if err := es.Open(uuid); err != nil {
			t.Fatalf("Open: %v", err)
		}

		probeID := blockIDOfKind(t, es, uuid, "probe")

		// Partial patch — only `add` and `face`. `keep` must survive (merge, not replace).
		if err := es.HandleBlockOp(uuid, block.BlockOp{
			Type: "update-block", BlockID: probeID, Kind: "probe",
			Attrs: map[string]interface{}{"add": "new", "face": map[string]interface{}{"summary": "x"}},
		}); err != nil {
			t.Fatalf("HandleBlockOp update: %v", err)
		}

		select {
		case <-notifyCalled:
		case <-time.After(2 * time.Second):
			t.Fatal("update-block did not notify the client")
		}

		blk := frontendBlockByID(t, es, uuid, probeID)
		if got, _ := blk.Attrs["keep"].(string); got != "original" {
			t.Errorf("merge dropped existing attr: keep=%q (want \"original\")", got)
		}
		if got, _ := blk.Attrs["add"].(string); got != "new" {
			t.Errorf("patch not applied: add=%q (want \"new\")", got)
		}
		if face, _ := blk.Attrs["face"].(map[string]interface{}); face["summary"] != "x" {
			t.Errorf("map attr not merged: face=%v", blk.Attrs["face"])
		}
		if got, _ := blk.Attrs["onChangeRan"].(string); got != "yes" {
			t.Errorf("processor.OnChange did not run: onChangeRan=%q", got)
		}
		if notified["add"] != "new" || notified["onChangeRan"] != "yes" {
			t.Errorf("notify did not carry merged+OnChanged attrs: %v", notified)
		}
	})
}

// An update naming a child runs the same pipeline on the child, and is told to
// the client as the top-level block holding it, whole, as every change to a child
// is told: the client holds blocks by their top-level id.
func TestHandleBlockOp_childUpdateIsToldAsItsHolder(t *testing.T) {
	resetRegistry()
	block.RegisterProcessor(&onChangeProbeProcessor{
		testRunJobProcessor: testRunJobProcessor{FencedDeserializer: block.FencedDeserializer{Kind: "probe"}},
	})
	block.RegisterProcessor(answeringHost{&testRunJobProcessor{FencedDeserializer: block.FencedDeserializer{Kind: "mock-ask"}}})
	t.Cleanup(resetRegistry)
	ds, st := newTestDocumentService(t)
	es := newTestEditor(t, ds, st, 0)
	uuid := openNewDocument(t, es, ds)
	child := domain.NewSieveBlock("probe", "", map[string]interface{}{"status": block.BlockStatusComplete, "keep": "original"})
	host := domain.NewSieveBlock("mock-ask", "", map[string]interface{}{"status": block.BlockStatusComplete})
	host.SetElements(block.AnswerAttr, domain.Elements{child})
	hostID, _, err := es.CreateBlock(uuid, host.Kind, host.Attrs, block.AppendIndex)
	if err != nil {
		t.Fatalf("CreateBlock: %v", err)
	}

	var told []string
	var toldAttrs map[string]interface{}
	es.SetLifecycleListener(&mockLifecycleListener{onUpdated: func(_, id string, attrs map[string]interface{}) {
		told, toldAttrs = append(told, id), attrs
	}})
	if err := es.HandleBlockOp(uuid, block.BlockOp{
		Type: "update-block", BlockID: child.ID, Kind: "probe", Attrs: map[string]interface{}{"add": "new"},
	}); err != nil {
		t.Fatalf("HandleBlockOp update: %v", err)
	}

	if len(told) != 1 || told[0] != hostID {
		t.Fatalf("told %v, want the holder %s once", told, hostID)
	}
	held := (domain.SieveBlock{Attrs: toldAttrs}).Elements(block.AnswerAttr)
	if len(held) != 1 || held[0].ID != child.ID || held[0].Attrs["keep"] != "original" ||
		held[0].Attrs["add"] != "new" || held[0].Attrs["onChangeRan"] != "yes" {
		t.Errorf("the holder was told holding %+v, want the child merged and reacted", held)
	}
}

// Prose is NOT special on the op path: its body rides in attrs.content like every
// other kind, and an update MERGES it. Aliases (a real block field, optional on the
// op) are preserved when the patch omits them and replaced when it carries them.
// Guards the removal of op.Content + the KindProse branch in applyOpTo.
func TestHandleBlockOp_proseUpdateUsesAttrsContentAndKeepsAliases(t *testing.T) {
	resetRegistry() // registers the prose terminal

	ds, st := newTestDocumentService(t)
	es := newTestEditor(t, ds, st, 0)
	doc := newBuffer(t, ds)
	doc.SetBody([]byte("seed"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Seed a prose block with its body in attrs.content and an alias.
	if err := es.HandleBlockOp(uuid, block.BlockOp{
		Type: "create-block", Kind: "prose", BlockID: fixtureID("pr-1"),
		Attrs: map[string]interface{}{"content": "hello"}, Aliases: []string{"old-alias"}, Index: 0,
	}); err != nil {
		t.Fatalf("seed create: %v", err)
	}

	// Update with NO aliases: content updates via attrs.content, alias preserved.
	if err := es.HandleBlockOp(uuid, block.BlockOp{
		Type: "update-block", Kind: "prose", BlockID: fixtureID("pr-1"),
		Attrs: map[string]interface{}{"content": "hello world"},
	}); err != nil {
		t.Fatalf("update (no aliases): %v", err)
	}
	blk := frontendBlockByID(t, es, uuid, fixtureID("pr-1"))
	if got, _ := blk.Attrs["content"].(string); got != "hello world" {
		t.Errorf("prose content not updated via attrs.content: %q", got)
	}
	if len(blk.Aliases) != 1 || blk.Aliases[0] != "old-alias" {
		t.Errorf("alias not preserved on attr-only update: %v", blk.Aliases)
	}

	// Update WITH aliases: replaced.
	if err := es.HandleBlockOp(uuid, block.BlockOp{
		Type: "update-block", Kind: "prose", BlockID: fixtureID("pr-1"),
		Attrs: map[string]interface{}{"content": "hello world"}, Aliases: []string{"new-alias"},
	}); err != nil {
		t.Fatalf("update (with aliases): %v", err)
	}
	blk = frontendBlockByID(t, es, uuid, fixtureID("pr-1"))
	if len(blk.Aliases) != 1 || blk.Aliases[0] != "new-alias" {
		t.Errorf("alias not replaced: %v", blk.Aliases)
	}
}

// Create is uniform for EVERY kind, prose included: a create-block runs the one
// create lifecycle and notifies the client (render-back). The backend does not
// branch on kind — "the editor already holds this node" is the client's concern
// (it suppresses the redundant insert: insert-if-absent), not the backend's.
// Guards the removal of the KindProse fork in HandleBlockOp.
func TestHandleBlockOp_proseCreateNotifiesLikeEveryKind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		resetRegistry() // registers the prose terminal

		ds, st := newTestDocumentService(t)
		es := newTestEditor(t, ds, st, 0)

		created := make(chan string, 1)
		es.SetLifecycleListener(&mockLifecycleListener{
			onCreated: func(_, _, blockID, _ string) {
				select {
				case created <- blockID:
				default:
				}
			},
		})

		doc := newBuffer(t, ds)
		doc.SetBody([]byte("seed"))
		doc, _ = ds.Save(doc)
		uuid := doc.UUID()
		if err := es.Open(uuid); err != nil {
			t.Fatalf("Open: %v", err)
		}

		if err := es.HandleBlockOp(uuid, block.BlockOp{
			Type: "create-block", Kind: "prose", BlockID: fixtureID("pr-1"),
			Attrs: map[string]interface{}{"content": "hello"}, Index: 0,
		}); err != nil {
			t.Fatalf("create-block: %v", err)
		}

		select {
		case id := <-created:
			if id != fixtureID("pr-1") {
				t.Errorf("notified for wrong block: %q (want pr-1)", id)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("prose create-block did not notify the client — still on the forked path")
		}

		// The block still lands in the tree with its content (existing behavior preserved).
		blk := frontendBlockByID(t, es, uuid, fixtureID("pr-1"))
		if got, _ := blk.Attrs["content"].(string); got != "hello" {
			t.Errorf("prose content missing after create: %q (want \"hello\")", got)
		}
	})
}

// seedProse opens an EMPTY document and creates one prose block per id, in
// order, so the ids under test are the document's whole order (any body text
// would parse into a prose block of its own).
// fixtureID turns a readable test label ("pr-1") into a REAL uuid, because the
// server now VALIDATES the ids a client supplies (issue #96) and a short handle
// is not one. Deterministic, so a test can name the same block twice and mean it.
func fixtureID(label string) string {
	sum := sha1.Sum([]byte(label))
	return fmt.Sprintf("00000000-0000-7000-8000-%x", sum[:6])
}

func seedProse(t *testing.T, es *EditorService, ds *services.DocumentService, ids ...string) string {
	t.Helper()
	doc := newBuffer(t, ds)
	doc.SetBody(nil)
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	for i, id := range ids {
		if err := es.HandleBlockOp(uuid, block.BlockOp{
			Type: "create-block", Kind: "prose", BlockID: id,
			Attrs: map[string]interface{}{"content": id}, Index: i,
		}); err != nil {
			t.Fatalf("seed create %s: %v", id, err)
		}
	}
	if got := frontendIDs(t, es, uuid); !reflect.DeepEqual(got, ids) {
		t.Fatalf("seeded document holds %v, want %v", got, ids)
	}
	return uuid
}

// Every mutation echoes (#96): a delete-block the server applied must reach the
// client as its own render-back, or a follower model can only learn of the
// deletion by reloading the document.
func TestHandleBlockOp_deleteEchoesTheRemovedBlock(t *testing.T) {
	resetRegistry() // registers the prose terminal

	ds, st := newTestDocumentService(t)
	es := newTestEditor(t, ds, st, 0)
	uuid := seedProse(t, es, ds, fixtureID("pr-1"), fixtureID("pr-2"), fixtureID("pr-3"))

	var removed []string
	var orders [][]string
	es.SetLifecycleListener(&mockLifecycleListener{
		onRemoved: func(_, blockID string) { removed = append(removed, blockID) },
		onOrder:   func(_ string, order []string) { orders = append(orders, order) },
	})

	if err := es.HandleBlockOp(uuid, block.BlockOp{Type: "delete-block", BlockID: fixtureID("pr-2")}); err != nil {
		t.Fatalf("delete-block: %v", err)
	}

	if want := []string{fixtureID("pr-2")}; !reflect.DeepEqual(removed, want) {
		t.Errorf("removed echoes: %v, want %v", removed, want)
	}
	// Losing the id IS the order change: a second event for one mutation would be
	// a second repaint.
	if len(orders) != 0 {
		t.Errorf("a delete also echoed an order change: %v", orders)
	}
	if got := frontendIDs(t, es, uuid); !reflect.DeepEqual(got, []string{fixtureID("pr-1"), fixtureID("pr-3")}) {
		t.Errorf("tree after delete: %v", got)
	}
}

// A set-order echoes the container's COMPLETE new order, read back from the
// document rather than repeated off the request.
func TestHandleBlockOp_setOrderEchoesTheWholeNewOrder(t *testing.T) {
	resetRegistry()

	ds, st := newTestDocumentService(t)
	es := newTestEditor(t, ds, st, 0)
	uuid := seedProse(t, es, ds, fixtureID("pr-1"), fixtureID("pr-2"), fixtureID("pr-3"))

	var orders [][]string
	var removed []string
	es.SetLifecycleListener(&mockLifecycleListener{
		onOrder:   func(_ string, order []string) { orders = append(orders, order) },
		onRemoved: func(_, blockID string) { removed = append(removed, blockID) },
	})

	if err := es.HandleBlockOp(uuid, block.BlockOp{
		Type: "set-order", Order: []string{fixtureID("pr-3"), fixtureID("pr-1"), fixtureID("pr-2")},
	}); err != nil {
		t.Fatalf("set-order: %v", err)
	}

	want := [][]string{{fixtureID("pr-3"), fixtureID("pr-1"), fixtureID("pr-2")}}
	if !reflect.DeepEqual(orders, want) {
		t.Errorf("order echoes: %v, want %v", orders, want)
	}
	if len(removed) != 0 {
		t.Errorf("a reorder echoed a removal: %v", removed)
	}
	if got := frontendIDs(t, es, uuid); !reflect.DeepEqual(got, []string{fixtureID("pr-3"), fixtureID("pr-1"), fixtureID("pr-2")}) {
		t.Errorf("tree after set-order: %v", got)
	}
}

// A move is a reorder by another name, and echoes the order it produced — the
// op names an index, so only the document knows the result.
func TestHandleBlockOp_moveEchoesTheResultingOrder(t *testing.T) {
	resetRegistry()

	ds, st := newTestDocumentService(t)
	es := newTestEditor(t, ds, st, 0)
	uuid := seedProse(t, es, ds, fixtureID("pr-1"), fixtureID("pr-2"), fixtureID("pr-3"))

	var orders [][]string
	es.SetLifecycleListener(&mockLifecycleListener{
		onOrder: func(_ string, order []string) { orders = append(orders, order) },
	})

	if err := es.HandleBlockOp(uuid, block.BlockOp{Type: "move", BlockID: fixtureID("pr-3"), Index: 0}); err != nil {
		t.Fatalf("move: %v", err)
	}

	want := [][]string{{fixtureID("pr-3"), fixtureID("pr-1"), fixtureID("pr-2")}}
	if !reflect.DeepEqual(orders, want) {
		t.Errorf("order echoes: %v, want %v", orders, want)
	}
}

// A replace-block is how a client states a change of KIND it made itself — the
// undo or redo of a transform. With no block of that kind kept under its id,
// the block keeps its id, slot and aliases, takes the op's kind and attrs
// whole, persists, and echoes as the create a client already holds rather than as
// a host rewrite it would place again.
func TestHandleBlockOp_replaceBlockTakesTheStatedKindInItsSlot(t *testing.T) {
	resetRegistry()
	for _, kind := range []string{"probe", "probe-b"} {
		block.RegisterProcessor(&onChangeProbeProcessor{
			testRunJobProcessor: testRunJobProcessor{FencedDeserializer: block.FencedDeserializer{Kind: kind}},
		})
	}

	ds, st := newTestDocumentService(t)
	es := newTestEditor(t, ds, st, 0)
	uuid := seedProse(t, es, ds, fixtureID("pr-1"), fixtureID("pr-2"), fixtureID("pr-3"))
	if err := es.HandleBlockOp(uuid, block.BlockOp{
		Type: "update-block", Kind: "prose", BlockID: fixtureID("pr-2"),
		Attrs: map[string]interface{}{"content": "pr-2"}, Aliases: []string{"named"},
	}); err != nil {
		t.Fatalf("alias the block: %v", err)
	}

	type echo struct{ kind, id string }
	var created []echo
	var replaced, removed int
	es.SetLifecycleListener(&mockLifecycleListener{
		onCreated:  func(_, kind, id, _ string) { created = append(created, echo{kind: kind, id: id}) },
		onReplaced: func(string, string, string, string, map[string]interface{}, string) { replaced++ },
		onRemoved:  func(string, string) { removed++ },
	})

	for _, step := range []struct {
		kind  string
		attrs map[string]interface{}
		key   string
	}{
		{kind: "probe", attrs: map[string]interface{}{"keep": "probe body"}, key: "keep"},
		{kind: "probe-b", attrs: map[string]interface{}{"keep": "second body"}, key: "keep"},
	} {
		if err := es.HandleBlockOp(uuid, block.BlockOp{
			Type: "replace-block", BlockID: fixtureID("pr-2"), Kind: step.kind, Attrs: step.attrs,
		}); err != nil {
			t.Fatalf("replace-block → %s: %v", step.kind, err)
		}
		blk := frontendBlockByID(t, es, uuid, fixtureID("pr-2"))
		if blk.Kind != step.kind || blk.Attrs[step.key] != step.attrs[step.key] {
			t.Errorf("after replace → %s the block is %s %v", step.kind, blk.Kind, blk.Attrs)
		}
		if len(blk.Aliases) != 1 || blk.Aliases[0] != "named" {
			t.Errorf("replace → %s lost the block's aliases: %v", step.kind, blk.Aliases)
		}
		if got := frontendIDs(t, es, uuid); !reflect.DeepEqual(got, []string{fixtureID("pr-1"), fixtureID("pr-2"), fixtureID("pr-3")}) {
			t.Errorf("replace → %s moved the block: %v", step.kind, got)
		}
		if err := es.Flush(uuid); err != nil {
			t.Fatalf("Flush: %v", err)
		}
		saved, _ := ds.LoadByUUID(uuid)
		if body := string(saved.Body()); !strings.Contains(body, step.attrs[step.key].(string)) {
			t.Errorf("replace → %s did not reach disk:\n%s", step.kind, body)
		}
	}

	want := []echo{{kind: "probe", id: fixtureID("pr-2")}, {kind: "probe-b", id: fixtureID("pr-2")}}
	if !reflect.DeepEqual(created, want) {
		t.Errorf("echoes: %v, want %v", created, want)
	}
	if replaced != 0 || removed != 0 {
		t.Errorf("a client-led replace echoed %d host replacement(s) and %d removal(s)", replaced, removed)
	}
}

// An undo or a redo is an in-place edit the editor states as block ops: a block
// it shows again is created, one it no longer shows is deleted, and one whose kind
// changed is replaced. Those ops carry what the editor's node holds — the stored
// attrs it models, less those it does not, plus its own defaults — so Go puts back
// the block it kept when that block left the document, and the stored form after
// the undo is the one before the gesture, byte for byte, and after the redo the
// one the gesture made.
func TestHandleBlockOp_undoAndRedoRestoreTheStoredForm(t *testing.T) {
	resetRegistry()
	block.RegisterProcessor(processors.NewCodeBlockProcessor(block.BlockServices{}))
	block.RegisterProcessor(processors.NewDiagramProcessor(block.BlockServices{}))
	block.RegisterProcessor(processors.NewReferenceProcessor(block.BlockServices{}))
	block.RegisterProcessor(processors.NewLogProcessor(block.BlockServices{}))
	block.RegisterProcessor(processors.NewSmartCardProcessor(block.BlockServices{LinkPreview: fakeLinkPreview{}}))
	block.RegisterProcessor(processors.NewWebClipBlockProcessor(block.BlockServices{}))
	block.RegisterProcessor(processors.NewSmartImageProcessor(block.BlockServices{}))
	block.RegisterProcessor(processors.NewAIBlockProcessor(block.BlockServices{}))
	t.Cleanup(resetRegistry)

	asEditorHoldsIt := func(blk domain.SieveBlock) map[string]interface{} {
		if blk.Kind == block.KindProse {
			return map[string]interface{}{"content": blk.Content()}
		}
		attrs := map[string]interface{}{"attachments": []interface{}{}, "ref": "doc", "smartPaste": false}
		for k, v := range blk.Attrs {
			if k != "completedAt" && k != "createdAt" {
				attrs[k] = v
			}
		}
		return attrs
	}
	sieveEntry := func(blk domain.SieveBlock) []block.ContentEntry {
		attrs, _ := json.Marshal(blk.Attrs)
		return []block.ContentEntry{{MIMEType: "sieve/" + blk.Kind, Content: string(attrs)}}
	}
	after := fixtureID("pr-1")
	stateCreate := func(blk domain.SieveBlock) block.BlockOp {
		return block.BlockOp{Type: "create-block", BlockID: blk.ID, Kind: blk.Kind, Attrs: asEditorHoldsIt(blk),
			Anchor: block.Anchor{AfterBlockID: after}}
	}
	stateDelete := func(blk domain.SieveBlock) block.BlockOp {
		return block.BlockOp{Type: "delete-block", BlockID: blk.ID}
	}
	stateReplace := func(blk domain.SieveBlock) block.BlockOp {
		return block.BlockOp{Type: "replace-block", BlockID: blk.ID, Kind: blk.Kind, Attrs: asEditorHoldsIt(blk)}
	}

	// A gesture changes the block at id, which is present beforehand unless the
	// gesture creates it, and answers the ops an undo and a redo of it send.
	type gesture struct {
		present bool
		act     func(t *testing.T, es *EditorService, uuid, id string, held func() domain.SieveBlock) (undo, redo block.BlockOp)
	}
	createdByGo := func(kind string, attrs map[string]interface{}) gesture {
		return gesture{act: func(t *testing.T, es *EditorService, uuid, id string, held func() domain.SieveBlock) (block.BlockOp, block.BlockOp) {
			if _, _, err := es.createBlockWithID(uuid, kind, id, attrs, nil, es.ResolveAnchor(uuid, block.Anchor{AfterBlockID: after})); err != nil {
				t.Fatalf("create: %v", err)
			}
			created := held()
			return stateDelete(created), stateCreate(created)
		}}
	}
	deletedInTheEditor := gesture{present: true, act: func(t *testing.T, es *EditorService, uuid, id string, held func() domain.SieveBlock) (block.BlockOp, block.BlockOp) {
		source := held()
		if err := es.HandleBlockOp(uuid, stateDelete(source)); err != nil {
			t.Fatalf("delete: %v", err)
		}
		return stateCreate(source), stateDelete(source)
	}}
	transformedInto := func(into string, entries func(domain.SieveBlock) []block.ContentEntry) gesture {
		return gesture{present: true, act: func(t *testing.T, es *EditorService, uuid, id string, held func() domain.SieveBlock) (block.BlockOp, block.BlockOp) {
			source := held()
			if _, _, err := es.CreateBlockFromEntries(uuid, into, entries(source), block.ActionTransform, id); err != nil {
				t.Fatalf("transform: %v", err)
			}
			result := held()
			if result.Kind != into {
				t.Fatalf("the transform made a %s, want %s", result.Kind, into)
			}
			return stateReplace(source), stateReplace(result)
		}}
	}

	kinds := []struct {
		kind  string
		attrs map[string]interface{}
	}{
		{kind: block.KindProse, attrs: map[string]interface{}{"content": "```go\nx := 1\n```"}},
		{kind: "code", attrs: map[string]interface{}{"language": "mermaid", "source": "graph TD\n  A --> B", "status": block.BlockStatusComplete, "completedAt": "2026-11-26T10:00:00Z"}},
		{kind: "diagram", attrs: map[string]interface{}{"language": "mermaid", "source": "graph TD\n  A --> B", "status": block.BlockStatusComplete, "completedAt": "2026-11-26T10:00:00Z"}},
		{kind: "reference", attrs: map[string]interface{}{
			"uri": "sieve://0198c1a0-0001-7000-8000-000000000001", "status": block.BlockStatusComplete, "completedAt": "2026-11-26T10:00:00Z",
			"cache": map[string]interface{}{"title": "Auth design", "mime": "sieve/note", "cachedAt": "2026-11-26T10:00:00Z"},
		}},
		{kind: "ai-block", attrs: map[string]interface{}{
			"status": block.BlockStatusComplete, "completedAt": "2026-11-26T10:00:00Z",
			block.QuestionAttr: []interface{}{map[string]interface{}{"kind": block.KindProse, "attrs": map[string]interface{}{"content": "What is it?"}}},
			block.AnswerAttr:   []interface{}{map[string]interface{}{"kind": block.KindProse, "attrs": map[string]interface{}{"content": "It is **this**."}}},
		}},
		{kind: "log", attrs: map[string]interface{}{"source": "2026-11-26T10:00:02Z ERROR pool exhausted", "parsedAssetRef": "sieve://0198c1a0-0001-7000-8000-0000000000aa/log-parsed", "logFormatName": "ISO", "status": block.BlockStatusComplete, "completedAt": "2026-11-26T10:00:00Z"}},
		{kind: "smart-card", attrs: map[string]interface{}{"href": "https://go.dev/doc/effective_go", "title": "Effective Go", "siteName": "go.dev", "status": block.BlockStatusComplete, "completedAt": "2026-11-26T10:00:00Z"}},
		{kind: "web-clip", attrs: map[string]interface{}{"source": "https://go.dev/blog/go1.22", "mode": "summarise", "title": "Go 1.22 is released", "content": "## Go 1.22\n\nLoop variables are per-iteration.", "status": block.BlockStatusComplete, "completedAt": "2026-11-26T10:00:00Z"}},
		{kind: "smart-image", attrs: map[string]interface{}{"src": "sieve://0198c1a0-0001-7000-8000-0000000000aa/chart.png", "width": "4", "height": "3", "summary": "A bar chart of pool use.", "alt": "bar chart", "status": block.BlockStatusComplete}},
	}
	type row struct {
		name    string
		kind    string
		attrs   map[string]interface{}
		gesture gesture
	}
	var rows []row
	for _, k := range kinds {
		rows = append(rows,
			row{name: k.kind + " created by Go", kind: k.kind, attrs: k.attrs, gesture: createdByGo(k.kind, k.attrs)},
			row{name: k.kind + " deleted", kind: k.kind, attrs: k.attrs, gesture: deletedInTheEditor},
		)
	}
	rows = append(rows,
		row{name: "prose → code", kind: kinds[0].kind, attrs: kinds[0].attrs, gesture: transformedInto("code",
			func(blk domain.SieveBlock) []block.ContentEntry {
				return []block.ContentEntry{{MIMEType: "text/plain", Content: blk.Content()}}
			})},
		row{name: "code → diagram", kind: kinds[1].kind, attrs: kinds[1].attrs, gesture: transformedInto("diagram", sieveEntry)},
		row{name: "ai-block → prose", kind: kinds[4].kind, attrs: kinds[4].attrs, gesture: transformedInto(block.KindProse, sieveEntry)},
	)

	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			ds, st := newTestDocumentService(t)
			es := newTestEditor(t, ds, st, 0)
			es.SetLifecycleListener(&mockLifecycleListener{})
			uuid := seedProse(t, es, ds, after, fixtureID("pr-3"))
			id := fixtureID("src")
			if tc.gesture.present {
				if err := es.HandleBlockOp(uuid, block.BlockOp{
					Type: "create-block", Kind: tc.kind, BlockID: id, Attrs: tc.attrs, Aliases: []string{"named"},
					Anchor: block.Anchor{AfterBlockID: after},
				}); err != nil {
					t.Fatalf("create the source: %v", err)
				}
			}
			stored := func() string {
				t.Helper()
				waitJobs(t, es, uuid)
				if err := es.Flush(uuid); err != nil {
					t.Fatalf("Flush: %v", err)
				}
				saved, _ := ds.LoadByUUID(uuid)
				return string(saved.Body())
			}
			held := func() domain.SieveBlock {
				t.Helper()
				blk, ok := es.shadowFor(uuid).SnapshotBlock(id)
				if !ok {
					t.Fatalf("block %q is gone", id)
				}
				return blk
			}

			before := stored()
			undo, redo := tc.gesture.act(t, es, uuid, id, held)
			made := stored()
			if made == before {
				t.Fatalf("the gesture changed nothing:\n%s", made)
			}
			for _, step := range []struct {
				name string
				op   block.BlockOp
				want string
			}{
				{name: "undo", op: undo, want: before},
				{name: "redo", op: redo, want: made},
				{name: "second undo", op: undo, want: before},
			} {
				if err := es.HandleBlockOp(uuid, step.op); err != nil {
					t.Fatalf("%s: %v", step.name, err)
				}
				if got := stored(); got != step.want {
					t.Errorf("after the %s the document is\n%s\nwant\n%s", step.name, got, step.want)
				}
			}
		})
	}
}

// An op that did not apply changed nothing, so it must echo nothing: a client
// that repainted on a refused delete would drop a block the document still holds.
func TestHandleBlockOp_refusedStructuralOpsEchoNothing(t *testing.T) {
	resetRegistry()

	ds, st := newTestDocumentService(t)
	es := newTestEditor(t, ds, st, 0)
	uuid := seedProse(t, es, ds, fixtureID("pr-1"), fixtureID("pr-2"))

	var echoes int
	es.SetLifecycleListener(&mockLifecycleListener{
		onRemoved: func(string, string) { echoes++ },
		onOrder:   func(string, []string) { echoes++ },
		onCreated: func(string, string, string, string) { echoes++ },
	})

	if err := es.HandleBlockOp(uuid, block.BlockOp{Type: "delete-block", BlockID: "ghost"}); err == nil {
		t.Fatal("deleting an unheld block was accepted")
	}
	if err := es.HandleBlockOp(uuid, block.BlockOp{Type: "replace-block", BlockID: "ghost", Kind: "prose"}); err == nil {
		t.Fatal("replacing an unheld block was accepted")
	}
	if err := es.HandleBlockOp(uuid, block.BlockOp{Type: "replace-block", BlockID: fixtureID("pr-1"), Kind: "no-such-kind"}); err == nil {
		t.Fatal("replacing a block with a kind no processor owns was accepted")
	}
	// set-order refuses anything but a permutation — this one drops pr-2.
	if err := es.HandleBlockOp(uuid, block.BlockOp{Type: "set-order", Order: []string{fixtureID("pr-1")}}); err == nil {
		t.Fatal("a set-order that is not a permutation was accepted")
	}
	if echoes != 0 {
		t.Errorf("%d echo(es) fired for ops that did not apply", echoes)
	}
}

// frontendIDs returns the open document's top-level block ids in order.
func frontendIDs(t *testing.T, es *EditorService, uuid string) []string {
	t.Helper()
	blocks, ok := es.FrontendBlocks(uuid)
	if !ok {
		t.Fatalf("FrontendBlocks: no shadow for %q", uuid)
	}
	ids := make([]string, len(blocks))
	for i, b := range blocks {
		ids[i] = b.ID
	}
	return ids
}

// C.2b — EditorService.HandleBlockOp applies a wire op to the open shadow's Doc
// and the change persists on flush.
func TestEditorService_HandleBlockOp_UpdatesAndPersists(t *testing.T) {
	resetRegistry()
	block.RegisterProcessor(processors.NewCodeBlockProcessor(block.BlockServices{}))

	ds, st := newTestDocumentService(t)
	es := newTestEditor(t, ds, st, 0)
	doc := newBuffer(t, ds)
	doc.SetBody([]byte("Intro.\n\n```code\nid: co-1\nsource: x = 1\n```"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}

	codeID := blockIDOfKind(t, es, uuid, "code")
	err := es.HandleBlockOp(uuid, block.BlockOp{
		Type: "update-block", BlockID: codeID, Kind: "code",
		Attrs: map[string]interface{}{"id": codeID, "source": "y = 2"},
	})
	if err != nil {
		t.Fatalf("HandleBlockOp: %v", err)
	}
	if err := es.Flush(uuid); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	reloaded, _ := ds.LoadByUUID(uuid)
	body := string(reloaded.Body())
	if !strings.Contains(body, "source: y = 2") || strings.Contains(body, "source: x = 1") {
		t.Fatalf("op not persisted, disk body:\n%s", body)
	}
}

func TestEditorService_HandleBlockOp_NoShadowErrors(t *testing.T) {
	ds, st := newTestDocumentService(t)
	es := newTestEditor(t, ds, st, 0)
	if err := es.HandleBlockOp("missing", block.BlockOp{Type: "update-block", BlockID: "x"}); err == nil {
		t.Fatal("expected error when no document is open")
	}
}
