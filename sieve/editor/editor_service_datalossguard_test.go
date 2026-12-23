package editor

import (
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"strings"
	"testing"
)

// DATA-LOSS GUARD: a failed markdown roundtrip (or a serialize error) yields empty
// content; flushing that must NOT wipe a non-empty file. The user lost data when an
// empty derive was saved over their document.
func TestEditorService_FlushDoesNotWipeNonEmptyDocWithEmptyContent(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("Important content the user wrote\n\nmore"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Markdown roundtrip fails → buffer ends up empty.
	es.EnterMarkdown(uuid)
	es.UpdateMarkdown(uuid, "")
	_ = es.Flush(uuid)

	saved, err := ds.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("LoadByUUID: %v", err)
	}
	if !strings.Contains(string(saved.Body()), "Important content") {
		t.Fatalf("DATA LOSS: empty flush wiped a non-empty doc; on-disk body = %q", string(saved.Body()))
	}
}

// A client that hands back a buffer emptier than the one it was given takes the
// document's whole tree with it: the buffer IS the mode's truth, so enter-wysiwyg
// re-parses it into nothing. Only the flush guard keeps that off disk — the
// condition the enter-wysiwyg WARN reports.
func TestEditorService_EnterWysiwygOverEmptyBufferKeepsTheFileIntact(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("alpha alpha alpha\n\nbravo bravo"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}

	es.EnterWysiwyg(uuid) // no markdown was ever handed over: the buffer is empty
	if blocks := openBlocks(t, es, uuid); len(blocks) != 0 {
		t.Fatalf("expected the empty buffer to re-parse into no blocks, got %d", len(blocks))
	}
	_ = es.Flush(uuid)

	saved, err := ds.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("LoadByUUID: %v", err)
	}
	if !strings.Contains(string(saved.Body()), "alpha alpha alpha") {
		t.Fatalf("DATA LOSS: an empty re-parse reached disk; on-disk body = %q", string(saved.Body()))
	}
}

// A fence written in markdown mode under a block kind's name, outside any prose
// block's markers, is still in the document in WYSIWYG mode and in the file.
func TestEditorService_FenceWrittenInMarkdownModeIsKept(t *testing.T) {
	reg := newTestRegistry(processors.NewLogProcessor(block.BlockServices{}))
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)
	doc := newBuffer(t, ds)
	doc.SetBody([]byte("Start."))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	if err := es.Open(uuid); err != nil {
		t.Fatal(err)
	}

	const fence = "```log\n2026-01-01 INFO hello\n```"
	shown, err := es.EnterMarkdown(uuid)
	if err != nil {
		t.Fatal(err)
	}
	if err := es.UpdateMarkdown(uuid, shown+"\n\n"+fence+"\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := es.EnterWysiwyg(uuid); err != nil {
		t.Fatal(err)
	}
	blocks := es.shadowFor(uuid).SnapshotBlocks()
	if len(blocks) != 2 || blocks[1].Kind != block.KindProse || blocks[1].Content() != fence {
		t.Errorf("want the prose and the fence as text, got %#v", blocks)
	}
	if err := es.Flush(uuid); err != nil {
		t.Fatal(err)
	}
	saved, err := ds.LoadByUUID(uuid)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved.Body()), fence) {
		t.Errorf("the file lost the fence:\n%s", saved.Body())
	}
}
