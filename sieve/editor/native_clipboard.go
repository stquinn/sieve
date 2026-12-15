package editor

import (
	"mime"
	"slices"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/block"
)

// NativeClipboardPort reads the OS clipboard in the UI process, outside the
// webview. It is an interface here because the concrete reader is cgo over GTK
// (`clipboard/`) and this package must stay buildable — and testable — with cgo
// off; the composition root supplies the real one.
//
// Entries answers AT MOST ONE content view, probed in priority order: a raster
// image, else a file-copy's uri-list, else nothing. An empty clipboard, an
// unreadable offer and a read that never came back all answer no entries and no
// error, because a paste treats all three the same way.
type NativeClipboardPort interface {
	Entries() ([]block.ContentEntry, error)
}

// SetNativeClipboard registers who reads the OS clipboard. Nil leaves a paste
// with no views doing nothing, which is what a build with no desktop (tests,
// cgo off) gets.
func (es *EditorService) SetNativeClipboard(c NativeClipboardPort) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.clipboard = c
}

// pasteClipboard makes a block out of whatever the OS clipboard is holding, at
// index.
//
// It exists because WebKitGTK hands the page a paste event whose DataTransfer is
// COMPLETELY EMPTY for a screenshot copied by an ordinary desktop tool — no
// types, no items, no files (#87). The page cannot salvage that, so the EMPTINESS
// is the signal: the page sends no views, and Go reads the clipboard for itself.
//
// What the clipboard turns out to hold decides nothing beyond which ingestion it
// takes — both of them already exist. A copied FILE is the same ingestion a
// dropped file takes (paths, the stat ceiling, one block per file); an IMAGE is
// an ordinary paste, so the registry claims it for smart-image exactly as a
// browser's copy-image does.
func (es *EditorService) pasteClipboard(uuid string, index int) Pasted {
	files, entries := es.readClipboard(uuid)
	switch {
	case len(files) > 0:
		return es.ingestFiles(uuid, files, index)
	case len(entries) > 0:
		return es.pasteViews(uuid, entries, index)
	}
	return Pasted{Result: block.PasteNothing()}
}

// readClipboard reads the OS clipboard as what it holds: the files a copied file
// list names, or else the views of the one thing copied. Both are empty when no
// clipboard is wired, it cannot be read, or it holds nothing usable.
func (es *EditorService) readClipboard(container string) (files []droppedFile, entries []block.ContentEntry) {
	es.mu.RLock()
	clip := es.clipboard
	es.mu.RUnlock()
	if clip == nil {
		return nil, nil
	}
	entries, err := clip.Entries()
	if err != nil {
		logger.Warn("native-clipboard: read failed", "container", container, "err", err)
		return nil, nil
	}
	if len(entries) == 0 {
		return nil, nil
	}
	if base, _, err := mime.ParseMediaType(entries[0].MIMEType); err == nil && base == "text/uri-list" {
		for _, e := range entries {
			files = append(files, uriList(e.Content).files()...)
		}
		return files, nil
	}
	return nil, entries
}

// DraftPaste builds the blocks a paste into a draft makes, without placing them
// in any document: the draft is the client's, and the client places them. Each
// item (the views of one clipboard thing) is matched by the registry and built
// by its kind's processor, exactly as a note's paste builds it, any bytes it
// keeps landing as assets of container. An item is taken only when its kind is
// one a draft takes (draftKinds); any other answers nothing, so a paste that
// makes no block answers none and the client then pastes natively.
//
// A block answered here is COMPLETE: it will be an element of a question, which
// no job ever reaches, so it is never left PENDING.
//
// With native set the items are ignored and the OS clipboard is read instead,
// as a paste with no views reads it: a copied file list is
// one item per file, each read under the attachment ceiling, and anything else
// is one item.
func (es *EditorService) DraftPaste(container string, items [][]block.ContentEntry, native bool) []block.FrontendBlock {
	if native {
		items = es.nativeItems(container)
	}
	var built []block.FrontendBlock
	for _, entries := range items {
		kind, processor, _, ok := es.registry.FirstPasteMatch(entries, block.ActionPaste)
		if !ok || !slices.Contains(draftKinds[:], kind) {
			continue
		}
		id := ident.New()
		overrides := processor.Transform(block.ContentEntries(entries).ViewFirst(kind), container, id, block.ActionPaste)
		if overrides == nil {
			continue
		}
		attrs := processor.InitAttrs(id, overrides)
		attrs["status"] = block.BlockStatusComplete
		built = append(built, block.FrontendBlock{ID: id, Kind: kind, Attrs: attrs})
	}
	return built
}

// draftKinds are the kinds a paste into a draft may build. A kind joins only when
// a block of it is whole as its processor builds it, since no job runs on a
// draft's blocks.
var draftKinds = [...]string{"smart-image"}

// nativeItems reads the OS clipboard for DraftPaste as the items it holds: a
// copied file list as one item per file, each read under the attachment
// ceiling, and anything else as the one item its views describe. Which kind any
// of it makes is DraftPaste's call.
func (es *EditorService) nativeItems(container string) [][]block.ContentEntry {
	files, entries := es.readClipboard(container)
	if len(entries) > 0 {
		return [][]block.ContentEntry{entries}
	}
	ceiling := es.attachmentCeiling()
	var items [][]block.ContentEntry
	for _, f := range files {
		if entry, ok := f.entry(ceiling); ok {
			items = append(items, []block.ContentEntry{entry})
		}
	}
	return items
}
