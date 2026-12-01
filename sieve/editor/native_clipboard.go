package editor

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"mime"
	"strings"

	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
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

// SetNativeClipboard registers who reads the OS clipboard. Nil leaves
// HandleNativeClipboard doing nothing, which is what a build with no desktop
// (tests, cgo off) gets.
func (es *EditorService) SetNativeClipboard(c NativeClipboardPort) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.clipboard = c
}

// HandleNativeClipboard makes a block out of whatever the OS clipboard is
// holding, at index.
//
// It exists because WebKitGTK hands the page a paste event whose DataTransfer is
// COMPLETELY EMPTY for a screenshot copied by an ordinary desktop tool — no
// types, no items, no files (#87). The page cannot salvage that, so the EMPTINESS
// is the signal: the client forwards the gesture and the caret, and the server
// reads the clipboard for itself.
//
// SECURITY: this reads the user's clipboard, and a uri-list on it reads local
// files, on the say-so of a wire frame. Two WsHandler gates keep that frame to
// the app's own page: the origin allow-list refuses a foreign browser page, and
// the upgrade token refuses every local process that is not the shell this run
// served.
//
// What the clipboard turns out to hold decides nothing beyond which ingestion it
// takes — both of them already exist. A copied FILE is the same ingestion a
// dropped file takes (paths, the stat ceiling, one block per file); an IMAGE is
// an ordinary paste, so the registry claims it for smart-image exactly as a
// browser's copy-image does.
func (es *EditorService) HandleNativeClipboard(uuid string, index int) block.PasteResult {
	es.mu.RLock()
	clip := es.clipboard
	es.mu.RUnlock()
	if clip == nil {
		return block.PasteNothing()
	}
	entries, err := clip.Entries()
	if err != nil {
		logger.Warn("native-clipboard: read failed", "uuid", uuid, "err", err)
		return block.PasteNothing()
	}
	if len(entries) == 0 {
		return block.PasteNothing()
	}
	if base, _, err := mime.ParseMediaType(entries[0].MIMEType); err == nil && base == "text/uri-list" {
		var files []droppedFile
		for _, e := range entries {
			files = append(files, uriList(e.Content).files()...)
		}
		return es.ingestFiles(uuid, files, index)
	}
	return es.HandlePaste(uuid, entries, index)
}

// AttachPasted keeps every image a paste carries as an asset of container and
// answers each as a HeldAsset, sized when it is a PNG, JPEG or GIF. It places no block in any document: it is the
// composer's paste, whose draft holds attachments rather than blocks.
//
// With native set the entries are ignored and the OS clipboard is read instead,
// under the same security gates as HandleNativeClipboard. A copied file is
// taken only when it is an image, and is read under the attachment ceiling.
// Text views are ignored, so a paste holding no image answers none, and the
// client then pastes natively.
func (es *EditorService) AttachPasted(container string, entries []block.ContentEntry, native bool) []domain.HeldAsset {
	if native {
		entries = es.nativeImages(container)
	}
	assets := es.services.Assets
	if assets == nil {
		return nil
	}
	var held []domain.HeldAsset
	for _, e := range entries {
		base, _, err := mime.ParseMediaType(e.MIMEType)
		if err != nil || !strings.HasPrefix(base, "image/") {
			continue
		}
		data, err := e.DecodeDataURI()
		if err != nil {
			logger.Warn("attach-paste: undecodable image", "container", container, "err", err)
			continue
		}
		name, _ := e.Context["filename"].(string)
		if name == "" {
			name = "pasted"
		}
		key, err := assets.Mint(container, name, data)
		if err != nil {
			logger.Warn("attach-paste: mint failed", "container", container, "err", err)
			continue
		}
		asset := domain.HeldAsset{
			URI:   domain.NewLeafAddress(container, key).String(),
			Title: key,
			MIME:  base,
			Bytes: len(data),
		}
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
			asset.Width, asset.Height = cfg.Width, cfg.Height
		}
		held = append(held, asset)
	}
	return held
}

// nativeImages reads the OS clipboard for AttachPasted: a raster image as it
// comes, a copied file's uri-list as the files it names, each read under the
// attachment ceiling. Whether any of it is an image is AttachPasted's call.
func (es *EditorService) nativeImages(container string) []block.ContentEntry {
	es.mu.RLock()
	clip := es.clipboard
	es.mu.RUnlock()
	if clip == nil {
		return nil
	}
	entries, err := clip.Entries()
	if err != nil {
		logger.Warn("attach-paste: clipboard read failed", "container", container, "err", err)
		return nil
	}
	if len(entries) == 0 {
		return nil
	}
	if base, _, err := mime.ParseMediaType(entries[0].MIMEType); err != nil || base != "text/uri-list" {
		return entries
	}
	ceiling := es.attachmentCeiling()
	var files []block.ContentEntry
	for _, e := range entries {
		for _, f := range uriList(e.Content).files() {
			if entry, ok := f.entry(ceiling); ok {
				files = append(files, entry)
			}
		}
	}
	return files
}
