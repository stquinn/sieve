package domain

import (
	"maps"
	"path/filepath"
	"strings"
	"unicode"

	"sieve/logger"
	"sieve/store"
)

// ── Buffer type (Phase 3) — wraps store.MetaStorable ─────────────────────────

// Buffer is a working-copy document in the WorkingCopy category.
// It wraps a MetaStorable returned by the Store — never constructed directly.
// Use BufferService to create, load, save, and discard buffers.
type Buffer struct {
	s     store.MetaStorable
	parse func(body string) ([]SieveBlock, error)
	slug  string // key-derived short identifier, e.g. "buf-20240102-1504"
	kind  ContainerKind
}

// NewBuffer constructs a Buffer over s and derives the slug once from the Store key.
// parse reads a document's body into its blocks, in order, as a pure parse that
// mints and migrates nothing; Blocks answers through it.
func NewBuffer(s store.MetaStorable, parse func(body string) ([]SieveBlock, error)) *Buffer {
	return &Buffer{
		s:     s,
		parse: parse,
		slug:  NewDocumentMeta(s.Meta(), s.SetMeta).DisplayName(),
		kind:  KindBuffer,
	}
}

// Slug returns the key-derived short identifier without extension, e.g. "buf-20240102-1504".
// Derived once at construction — use for tab labels and sidebar display.
func (b *Buffer) Slug() string { return b.slug }

// AIAbilities are a document's (Document.AIAbilities).
func (b *Buffer) AIAbilities() []AbilityWord { return documentAIAbilities[:] }

// UUID returns the frontmatter uuid field, which is the stable identity of
// this document across renames and history. Falls back to the Store key if the
// uuid field is absent (should not happen in practice).
func (b *Buffer) UUID() string {
	if u := b.s.Meta()["uuid"]; u != "" {
		return u
	}
	return b.s.Key()
}

// Body returns the pure markdown content with frontmatter stripped.
func (b *Buffer) Body() []byte { return b.s.Body() }

// SetBody replaces the body content. The change is local until
// BufferService.Save is called.
func (b *Buffer) SetBody(v []byte) { b.s.SetBody(v) }

// Meta is the document's .meta, over a copy: setting it changes nothing the
// document holds. A document's .meta is written only by DocumentService's verbs.
func (b *Buffer) Meta() DocumentMeta {
	return NewDocumentMeta(maps.Clone(b.s.Meta()), func(map[string]string) {})
}

// Versions returns lightweight history refs ordered newest-first. Fetch a
// snapshot with BufferService.RetrieveVersion.
func (b *Buffer) Versions() []store.VersionRef { return b.s.Versions() }

// Storable returns the underlying MetaStorable for direct Store operations.
func (b *Buffer) Storable() store.MetaStorable { return b.s }

// Kind is the document's kind, KindBuffer.
func (b *Buffer) Kind() ContainerKind { return b.kind }

// Name is the display name its .meta holds; "" when it holds none.
func (b *Buffer) Name() string { return b.Meta().DisplayName() }

// Summary is the summary its .meta holds; "" when it holds none.
func (b *Buffer) Summary() string {
	if summary := b.Meta().Summary(); summary != nil {
		return *summary
	}
	return ""
}

// Parse is its body's blocks, in order, parsed afresh on every call, or why the
// body will not parse.
func (b *Buffer) Parse() ([]SieveBlock, error) { return b.parse(string(b.Body())) }

// Blocks are Parse's blocks. A body that will not parse holds no blocks: the
// failure is logged and Blocks is empty. A caller that must tell a document with
// no blocks from one that cannot be read asks Parse.
func (b *Buffer) Blocks() []SieveBlock {
	blocks, err := b.Parse()
	if err != nil {
		logger.Warn("document: a body that will not parse holds no blocks", "uuid", b.UUID(), "err", err)
		return nil
	}
	return blocks
}

// Assets lists the files kept beside the document.
func (b *Buffer) Assets() []store.Storable { return b.s.Owns() }

// Version is the store's version of the document's last save.
func (b *Buffer) Version() int { return b.Meta().Version() }

// ── Shared string helpers used by BufferService and NoteService ───────────────

func ToKebab(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	result := strings.TrimRight(b.String(), "-")
	if result == "" {
		return "untitled"
	}
	if len(result) > 60 {
		result = result[:60]
	}
	return result
}

func CleanFolderPath(folder string) string {
	segments := strings.Split(filepath.ToSlash(folder), "/")
	var valid []string
	for _, seg := range segments {
		clean := cleanFolderSegment(seg)
		if clean != "" {
			valid = append(valid, clean)
		}
	}
	if len(valid) > 0 {
		return filepath.Join(valid...)
	}
	return ""
}

func cleanFolderSegment(s string) string {
	s = strings.TrimSpace(s)

	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
			prevSpace = false
		} else if r == ' ' {
			if !prevSpace {
				b.WriteRune(r)
				prevSpace = true
			}
		}
	}

	result := strings.TrimSpace(b.String())
	if result == "." || result == ".." {
		return ""
	}
	return result
}
