package editor

import (
	"encoding/base64"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
)

// PendingDropSource is the native drop BUCKET: the paths of the most recent OS
// file drop, caught at the GTK layer (Wails OnFileDrop). TakeDrop takes them,
// waiting at most maxWait for a drop to land.
type PendingDropSource interface {
	TakeDrop(maxWait time.Duration) []string
}

// SetPendingDrops registers the native drop bucket. Nil means no drop takes
// files from it, which is what tests and non-desktop builds get.
func (es *EditorService) SetPendingDrops(s PendingDropSource) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.pendingDrops = s
}

// Drop pastes an OS drop on the open document uuid where anchor names, and
// returns what it did. views is what the page could read of the drop. Go picks
// what is dropped: the files of the native drop bucket, which the drop filled
// before the page heard of it (PendingDropSource), else the local files views
// names (droppedViews), else views, pasted as Paste pastes them. A drop of
// nothing does nothing.
func (es *EditorService) Drop(uuid string, anchor block.Anchor, views []block.ContentEntry) Pasted {
	index := es.ResolveAnchor(uuid, anchor)
	files := es.takeDrop()
	if len(files) == 0 {
		files = droppedViews(views).files()
	}
	if len(files) > 0 {
		return es.ingestFiles(uuid, files, index)
	}
	if len(views) == 0 {
		return Pasted{Result: block.PasteNothing()}
	}
	return es.pasteViews(uuid, views, index)
}

// takeDrop is the files of the OS drop that has just landed, taken from the
// bucket so no later drop takes them again; none when no drop is waiting.
func (es *EditorService) takeDrop() []droppedFile {
	es.mu.RLock()
	bucket := es.pendingDrops
	es.mu.RUnlock()
	if bucket == nil {
		return nil
	}
	var files []droppedFile
	for _, p := range bucket.TakeDrop(0) {
		files = append(files, droppedFile(p))
	}
	return files
}

// droppedViews is what the page could read of a drop: a text/uri-list, or
// plain text carrying bare absolute paths, as a source the native drop does
// not see (VSCode) writes it.
type droppedViews []block.ContentEntry

// files is the local files the views name, in order: each `file:` URI and
// each line that is an absolute path, kept only when os.Stat says it is a
// regular file.
func (v droppedViews) files() []droppedFile {
	var out []droppedFile
	for _, e := range v {
		for _, line := range strings.Split(e.Content, "\n") {
			line = strings.TrimSpace(line)
			var named []droppedFile
			if filepath.IsAbs(line) {
				named = []droppedFile{droppedFile(line)}
			} else {
				named = uriList(line).files()
			}
			for _, f := range named {
				if info, err := os.Stat(string(f)); err == nil && info.Mode().IsRegular() {
					out = append(out, f)
				}
			}
		}
	}
	return out
}

// ingestFiles is the shared spine under both native gestures — a drop's bucket
// and a copied file's clipboard uri-list: one block per file, in order, from
// index, each through the ordinary paste route so the registry decides its kind.
//
// A file that cannot be read is skipped rather than failing the whole batch.
// Everything skipped leaves the outcome as PasteNothing.
func (es *EditorService) ingestFiles(uuid string, files []droppedFile, index int) Pasted {
	nothing := Pasted{Result: block.PasteNothing()}
	shadow, err := es.documentOf(uuid)
	if err != nil {
		logger.Warn("native files: refused", "uuid", uuid, "err", err)
		return nothing
	}
	if index < 0 {
		index = len(shadow.SnapshotBlocks())
	}

	ceiling := es.attachmentCeiling()
	var changes Changes
	for _, f := range files {
		entry, ok := f.entry(ceiling)
		if !ok {
			continue
		}
		pasted := es.pasteViews(uuid, []block.ContentEntry{entry}, index+len(changes))
		if !pasted.Result.IsBlock() {
			logger.Warn("native files: file produced no block", "uuid", uuid, "outcome", pasted.Result.Outcome)
			continue
		}
		changes = append(changes, pasted.Changes...)
	}
	if len(changes) == 0 {
		return nothing
	}
	// Several blocks mean no single one for the caret's empty-paragraph anchor to
	// be consumed against, so none is named.
	return Pasted{Result: block.PasteBlock("", "", ""), Changes: changes}
}

// attachmentCeiling is the live ceiling for files a native gesture may read —
// the user's setting when the editor is wired with a state port, the default in
// constructions (tests) that have none.
func (es *EditorService) attachmentCeiling() int {
	if es.services.State == nil {
		return domain.DefaultMaxAttachmentBytes
	}
	return es.services.State.LoadSettings().AttachmentCeilingBytes()
}

// uriList is a `text/uri-list` payload as a desktop file drag delivers it: one
// URI per line, with blank lines and `#` comment lines allowed (RFC 2483 §5).
type uriList string

// files reports the local paths this list names, in drag order.
//
// ONLY `file:` URIs are returned — a link dragged out of a browser rides this
// same flavour — so a caller must not read "the list is empty" as "the drop was
// malformed".
func (l uriList) files() []droppedFile {
	var out []droppedFile
	for _, line := range strings.Split(string(l), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || !strings.EqualFold(u.Scheme, "file") || u.Path == "" {
			continue
		}
		// A host names a remote share (file://server/share/x) that is not a path on
		// this machine. "localhost" is the one spelling that means this machine.
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			continue
		}
		// u.Path is the percent-DECODED path: reading u.RawPath (or the line
		// itself) would look for a filename containing a literal percent sign.
		out = append(out, droppedFile(u.Path))
	}
	return out
}

// droppedFile is one local path a native drop named.
type droppedFile string

// entry reads the file into the single content view the paste registry matches
// on: a data URI carrying the bytes, with the original filename in Context. Both
// halves are load-bearing — a data URI carries the bytes and not the name, and a
// consumer that cannot name a file refuses the entry.
//
// The size is asked BEFORE the bytes are, so a file over the ceiling never
// enters memory. The ceiling is the user's setting, normalised in one place
// (Settings.AttachmentCeilingBytes).
func (f droppedFile) entry(ceiling int) (block.ContentEntry, bool) {
	path := string(f)
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		logger.Warn("native files: not a readable file", "path", path, "err", err)
		return block.ContentEntry{}, false
	}
	if info.Size() > int64(ceiling) {
		logger.Warn("native files: file over the attachment ceiling — not read",
			"path", path, "bytes", info.Size(), "limit", ceiling)
		return block.ContentEntry{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		logger.Warn("native files: read failed", "path", path, "err", err)
		return block.ContentEntry{}, false
	}
	mimeType := f.mimeType(data)
	return block.ContentEntry{
		MIMEType: mimeType,
		Content:  "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data),
		Context:  map[string]interface{}{"filename": filepath.Base(path)},
	}, true
}

// mimeType is what this file is by Sieve's one rule: its extension first, then
// its bytes. The extension goes first because sniffing answers "text/plain" for
// YAML, JSON and every other structured text, and the type reaches a paste
// matcher that compares it.
func (f droppedFile) mimeType(data []byte) string {
	return string(domain.AssetName(filepath.Base(string(f))).MediaType(data))
}
