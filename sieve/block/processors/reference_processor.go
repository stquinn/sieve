package processors

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/services"
)

// referenceSummaryChars caps a held file's excerpt: a summary is one line under
// a chip's title, not a preview pane.
const referenceSummaryChars = 200

// referenceExcerptBytes bounds how far into an asset the excerpt looks, so a
// 100MB log is not split line-by-line. A file whose first line is longer than
// this gets no excerpt at all.
const referenceExcerptBytes = 4096

// maxHeldBytes is the largest file this kind will hold — the server-side
// backstop for a ceiling the frontend also enforces before reading a file. It
// comes from the max_attachment_bytes setting; a processor built without a state
// port falls back to domain.DefaultMaxAttachmentBytes, never to no ceiling.
func (p *ReferenceProcessor) maxHeldBytes() int {
	if p.svc.State == nil {
		return domain.DefaultMaxAttachmentBytes
	}
	return p.svc.State.LoadSettings().AttachmentCeilingBytes()
}

// ReferenceDisplayQuote is the one value of a reference's `displayAs` attr: the
// reference is drawn as a blockquote of its cached quote text in place of its
// chip. displayAs says how a reference is DRAWN and nothing about what it is;
// an absent or other value draws the chip.
const ReferenceDisplayQuote = "quote"

// ReferenceQuoteKey is the cache key holding the text a reader quoted from the
// target: written by whoever mints the quote, never by a resolve, because it is
// what the reader quoted and not what the target says now.
const ReferenceQuoteKey = "quote"

// maxMaterialisedTextBytes caps the held file this kind will hand over as
// content for another block to be built from. It sits far below the hold ceiling
// because extracted content becomes editable document content; past this the
// file stays a chip.
const maxMaterialisedTextBytes = 256 * 1024

// ReferenceProcessor handles the 'reference' Kind — a chip that either HOLDS a
// file the document is about, or POINTS at something else Sieve can name.
//
// TWO NAMESPACES. Root attrs are facts about the POINTING — `uri`, `rel`,
// `displayAs`, `status`, `error`, the timestamps. The `cache` attr is a map of
// facts about the POINTED-AT — `title`, `summary`, `mime`, `bytes`, stamped
// `cachedAt` — whatever the last resolve (or the mint that had the bytes in
// hand) returned. A quote's cache also holds `quote` (ReferenceQuoteKey), the
// text the reader quoted, which its minter writes and no resolve touches.
// Without the split, caching a target's attrs would make a reference
// indistinguishable from the thing it points at. Legacy blocks carrying face
// attrs at root fold under `cache` via block.ReferenceMigrator.FoldFace — the
// load-path migrator on disk shapes (flushed on open), InitAttrs on the wire.
//
// ONE ADDRESS, ONE DISCRIMINATOR. Every reference carries a `uri` and nothing
// else locates it — a held file's bytes live at
// sieve://{own-container}/{asset-key}. What separates the two halves is the
// FACE, not the address: `cache.mime` is always stamped, and held ⇔ that mime
// is not a sieve/* type. An address is parsed once, in the resolve job;
// everything else reads the face.
//
// `rel` is a fence, not a feature: it records the relationship an author
// declared ("cites", "supersedes"). Nothing branches on it and no query filters
// on it — growing behaviour on it needs a design, not an if.
type ReferenceProcessor struct {
	svc                      block.BlockServices
	migrator                 block.ReferenceMigrator // folds the legacy face on the wire, as on the load path
	assets                   documentAssets          // where a dropped file's bytes land
	block.FencedSerializer                           // one shared YAML serialization — free
	block.FencedDeserializer                         // its mirror — recognise+parse the fenced form
}

// NewReferenceProcessor builds the kind. The "attachment" alias keeps older
// documents readable; such a fence canonicalises to "reference" on the next
// save.
func NewReferenceProcessor(svc block.BlockServices, registry *block.Registry) *ReferenceProcessor {
	return &ReferenceProcessor{
		svc:                svc,
		migrator:           block.NewReferenceMigrator(registry),
		assets:             documentAssets{svc: svc, kind: "reference"},
		FencedDeserializer: block.FencedDeserializer{Kind: "reference", Aliases: []string{"attachment"}},
	}
}

func (p *ReferenceProcessor) Kind() string { return p.FencedDeserializer.Kind }

func (p *ReferenceProcessor) Mode() block.BlockMode { return block.BlockModeBlock }

// PlacesHeldAssets implements block.HeldAssetPlacer.
func (p *ReferenceProcessor) PlacesHeldAssets() bool { return true }

func (p *ReferenceProcessor) InitAttrs(id string, overrides map[string]interface{}) map[string]interface{} {
	attrs := map[string]interface{}{
		"id":                id,
		"uri":               "", // the one address, whether this block holds or points
		"rel":               "", // the authored role a consumer classifies on (block.RelTarget/RelAttach); empty falls through to the address rule
		"displayAs":         "", // how the reference is drawn: ReferenceDisplayQuote, or empty for the chip
		"status":            string(domain.BlockStatusPending),
		"createdAt":         time.Now().UTC().Format(time.RFC3339),
		"completedAt":       "",
		"error":             "",
		"supportsEmbedding": true,
	}
	for k, v := range overrides {
		if k == "id" {
			continue
		}
		attrs[k] = v
	}
	// The wire gate of the legacy-face fold; the disk gate is the load-path
	// migrator (which is also what flushes the rewrite on open).
	p.migrator.FoldFace(attrs)
	// A face seeded at mint (a drop, an accepted @ mention) is dated at mint; a
	// caller-supplied stamp is kept.
	if face := p.face(attrs); len(face) > 0 {
		if ts, _ := face["cachedAt"].(string); ts == "" {
			p.stampFace(face)
		}
	}
	// Decided after the overrides: whether there is work to do is a fact about the
	// seeded block, not about the defaults.
	if p.resolvable(attrs) {
		attrs["status"] = string(domain.BlockStatusPending)
	} else {
		p.complete(attrs)
	}
	return attrs
}

// face reads the cache map — the facts taken from the target. Nil when the
// block has no face yet.
func (p *ReferenceProcessor) face(attrs map[string]interface{}) map[string]interface{} {
	m, _ := attrs["cache"].(map[string]interface{})
	return m
}

// faceStr reads one string off the cache; "" when the face or the key is absent.
func (p *ReferenceProcessor) faceStr(attrs map[string]interface{}, key string) string {
	s, _ := p.face(attrs)[key].(string)
	return s
}

// ensureFace returns the cache map, creating it on first write. An empty face
// stays an ABSENT attr — only a writer with something to say mints the map.
func (p *ReferenceProcessor) ensureFace(attrs map[string]interface{}) map[string]interface{} {
	if m := p.face(attrs); m != nil {
		return m
	}
	m := map[string]interface{}{}
	attrs["cache"] = m
	return m
}

// stampFace dates the cache's contents: what was taken from the target says
// when it was taken.
func (p *ReferenceProcessor) stampFace(face map[string]interface{}) {
	face["cachedAt"] = time.Now().UTC().Format(time.RFC3339)
}

// uri reads the block's one address attr.
func (p *ReferenceProcessor) uri(attrs map[string]interface{}) string {
	u, _ := attrs["uri"].(string)
	return strings.TrimSpace(u)
}

// resolvable reports that this block has an address whose face nobody has filled
// in yet. It is both the complete-vs-pending and the describes-a-job predicate,
// which BlockProcessor requires to agree.
//
// A reference always ends up carrying a cache.mime, so an empty one is exactly
// the window between a coordinate arriving and its resolve landing. A block
// seeded with a face (a drop, an accepted @ mention) is born complete and is
// never re-armed.
func (p *ReferenceProcessor) resolvable(attrs map[string]interface{}) bool {
	return p.uri(attrs) != "" && strings.TrimSpace(p.faceStr(attrs, "mime")) == ""
}

// complete seals the face. status and completedAt must be stamped together — a
// block claiming COMPLETE with no time on it is self-contradictory on disk.
func (p *ReferenceProcessor) complete(attrs map[string]interface{}) {
	attrs["status"] = string(domain.BlockStatusComplete)
	attrs["completedAt"] = time.Now().UTC().Format(time.RFC3339)
}

// held reports that this block holds the bytes its address names, rather than
// pointing at something else. THE FACE DECIDES: a pointer's cache.mime is
// sieve/{kind} and a held file's is a real format. Never inspect the address to
// answer this — a block pointing at another document's asset looks exactly like
// one holding its own.
func (p *ReferenceProcessor) held(attrs map[string]interface{}) bool {
	mimeType := strings.TrimSpace(p.faceStr(attrs, "mime"))
	return mimeType != "" && !strings.HasPrefix(mimeType, "sieve/")
}

// heldAddress parses the block's uri into the container and asset key the bytes
// live under. It decides nothing about held-ness; `held` does that, from the
// face. The container comes from the address, never from the document being
// rendered.
func (p *ReferenceProcessor) heldAddress(attrs map[string]interface{}) (domain.Address, bool) {
	addr, err := domain.ParseAddress(p.uri(attrs))
	if err != nil || addr.Leaf == "" {
		return domain.Address{}, false
	}
	return addr, true
}

// IsSupportedContent claims the four ways content becomes a reference: a copied
// reference (paste + extract), a pasted Sieve coordinate (transform), a placed
// asset address (place only), and a dropped file (paste) — a drop runs the same
// paste-match pipeline a paste does, and this kind takes the files nobody else
// claims.
func (p *ReferenceProcessor) IsSupportedContent(entries []block.ContentEntry) block.SupportedActions {
	if !block.ContentEntries(entries).Convertible() {
		return block.SupportedActions{Kind: p.Kind()}
	}
	for _, e := range entries {
		if e.IsSieveType(p) {
			return block.SupportedActions{Kind: p.Kind(), Actions: []block.Action{block.ActionPaste, block.ActionExtract}}
		}
		if _, ok := p.pastedCoordinate(e); ok {
			return block.SupportedActions{Kind: p.Kind(), Actions: []block.Action{block.ActionTransform}}
		}
		if _, ok := p.placedAsset(e); ok {
			return block.SupportedActions{Kind: p.Kind(), Actions: []block.Action{block.ActionPlace}}
		}
		// Paste alone: a dropped file is a creation, so it must not appear in the
		// extract menu.
		if _, ok := p.droppedFile(e); ok {
			return block.SupportedActions{Kind: p.Kind(), Actions: []block.Action{block.ActionPaste}}
		}
	}
	return block.SupportedActions{Kind: p.Kind()}
}

// droppedFile reports the ORIGINAL FILENAME an entry carries when it is a dropped
// file this kind will hold.
//
// A drop arrives as a data URI with the filename in Context, and both halves are
// required: a data URI carries the bytes and not the name, a name alone carries
// no bytes.
//
// Images are REFUSED so that smart-image, which claims image/*, wins without the
// answer depending on registration order.
func (p *ReferenceProcessor) droppedFile(e block.ContentEntry) (string, bool) {
	if !e.IsDataURI() || p.declaresImage(e) {
		return "", false
	}
	name, _ := e.Context["filename"].(string)
	// A filename is a label here, never a path: the stored asset is named after
	// the block.
	name = filepath.Base(strings.TrimSpace(name))
	if name == "." || name == string(filepath.Separator) {
		return "", false
	}
	return name, true
}

// declaresImage reads both statements an entry makes about its format — the OS's
// type and the data URI's own media type. An image dropped from a filesystem
// that has no type for it would otherwise arrive untyped and be claimed here.
func (p *ReferenceProcessor) declaresImage(e block.ContentEntry) bool {
	return strings.HasPrefix(e.MIMEType, "image/") ||
		strings.HasPrefix(strings.TrimSpace(e.Content), "data:image/")
}

// pastedCoordinate reports the canonical address a content entry carries, if
// any. Recognition is domain.ParseAddress, never a string-prefix test: a lenient
// match would mint a coordinate the resolver refuses forever.
//
// Whole-container Sieve coordinates only — an https link belongs to web-clip,
// and a pasted leaf address is left as the text it is.
func (p *ReferenceProcessor) pastedCoordinate(e block.ContentEntry) (string, bool) {
	addr, err := domain.ParseAddress(strings.TrimSpace(e.Content))
	if err != nil || !addr.IsContainer() {
		return "", false
	}
	return addr.String(), true
}

// placedAsset reports the leaf address an entry carries when it may name a
// non-image asset this kind would hold. It is offered for ActionPlace only, so a
// pasted leaf address stays the text it is. Images are refused by the type the
// key names — the extension an asset's key always carries — so that smart-image,
// which claims image addresses, wins without the answer depending on
// registration order. Whether the asset exists is Transform's to find out.
func (p *ReferenceProcessor) placedAsset(e block.ContentEntry) (domain.Address, bool) {
	addr, err := domain.ParseAddress(strings.TrimSpace(e.Content))
	if err != nil || addr.IsContainer() || addr.Leaf == "" {
		return domain.Address{}, false
	}
	if domain.AssetName(addr.Leaf).MediaType(nil).IsImage() {
		return domain.Address{}, false
	}
	return addr, true
}

func (p *ReferenceProcessor) Transform(entries []block.ContentEntry, uuid, blockID string, action block.Action) map[string]interface{} {
	for _, e := range entries {
		if e.IsSieveType(p) {
			attrs := e.AsAttrsForNewBlock(p)
			if attrs == nil || !p.held(attrs) {
				return attrs
			}
			if action == block.ActionPlace {
				return p.shareHeld(attrs, uuid, blockID)
			}
			return p.copyHeld(attrs, uuid, blockID)
		}
		if uri, ok := p.pastedCoordinate(e); ok {
			// The parse's canonical spelling, not the pasted bytes, so no stray
			// whitespace is frozen into an attr that only fails at resolve time.
			return map[string]interface{}{"uri": uri}
		}
		if addr, ok := p.placedAsset(e); ok && action == block.ActionPlace {
			return p.adoptStored(addr, uuid, blockID)
		}
		if name, ok := p.droppedFile(e); ok {
			return p.holdDroppedFile(e, name, uuid, blockID)
		}
	}
	return nil
}

// copyHeld gives a pasted held reference its own bytes: it reads the source's
// asset and mints it in document uuid under the face's title (else the source
// key), then points attrs["uri"] at that copy. The face is
// unchanged, since the bytes are identical, and the copy is made even when the
// source is in uuid itself, so no two blocks share an asset.
//
// A failure (unparseable uri, unreadable source, file over the size limit, save
// failure) returns nil, which means NO BLOCK: the block must never be left
// pointing at the source document's bytes.
func (p *ReferenceProcessor) copyHeld(attrs map[string]interface{}, uuid, blockID string) map[string]interface{} {
	src, ok := p.heldAddress(attrs)
	if !ok {
		logger.Warn("reference: copied file has no readable address", "block", blockID, "uri", p.uri(attrs))
		return nil
	}
	data, ok := p.readHeld(src, blockID)
	if !ok {
		return nil
	}
	name := p.faceStr(attrs, "title")
	if name == "" {
		name = src.Leaf
	}
	ref, err := p.assets.mint(uuid, name, data)
	if err != nil {
		logger.Warn("reference: copied file save failed", "block", blockID, "err", err)
		return nil
	}
	key := p.assets.filename(ref)
	if key == "" {
		logger.Warn("reference: saved asset has no key", "block", blockID, "ref", ref)
		return nil
	}
	attrs["uri"] = ref
	return attrs
}

// shareHeld builds a placed held reference: an asset of document uuid is shared —
// the new block names the same file, its face carried, and no bytes are written.
// An asset of another document is copied in, as copyHeld does, because a
// document's assets live in its own folder. nil when the asset cannot be read or
// is over the size limit.
func (p *ReferenceProcessor) shareHeld(attrs map[string]interface{}, uuid, blockID string) map[string]interface{} {
	src, ok := p.heldAddress(attrs)
	if !ok {
		logger.Warn("reference: placed file has no readable address", "block", blockID, "uri", p.uri(attrs))
		return nil
	}
	if src.Container != domain.NewContainerAddress(uuid).Container {
		return p.copyHeld(attrs, uuid, blockID)
	}
	if _, ok := p.readHeld(src, blockID); !ok {
		return nil
	}
	attrs["uri"] = src.String()
	return attrs
}

// adoptStored builds a held reference to asset addr of document uuid, which no
// block need hold: the block names that file, and its face is built from the
// stored bytes as a dropped file's is, titled by the key. nil when the asset is
// another document's, cannot be read, is over the size limit or is an image.
func (p *ReferenceProcessor) adoptStored(addr domain.Address, uuid, blockID string) map[string]interface{} {
	if addr.Container != domain.NewContainerAddress(uuid).Container {
		logger.Warn("reference: placed asset is another document's", "block", blockID, "uri", addr.String())
		return nil
	}
	data, ok := p.readHeld(addr, blockID)
	if !ok {
		return nil
	}
	if domain.AssetName(addr.Leaf).MediaType(data).IsImage() {
		logger.Warn("reference: placed asset is an image", "block", blockID, "uri", addr.String())
		return nil
	}
	return p.heldAttrs(addr.String(), addr.Leaf, addr.Leaf, data, "")
}

// readHeld reads the bytes a held file's address names, refusing a file over the
// size limit.
func (p *ReferenceProcessor) readHeld(addr domain.Address, blockID string) ([]byte, bool) {
	data, err := p.assets.read(addr)
	if err != nil {
		logger.Warn("reference: held file unreadable", "block", blockID, "uri", addr.String(), "err", err)
		return nil, false
	}
	if limit := p.maxHeldBytes(); len(data) > limit {
		logger.Warn("reference: held file over the size limit",
			"block", blockID, "uri", addr.String(), "bytes", len(data), "limit", limit)
		return nil, false
	}
	return data, true
}

// holdDroppedFile stores a dropped file and returns the attrs the block is born
// with — the whole face, not a stub, since the bytes are in memory here.
//
// A failure returns nil, which means NO BLOCK: an addressless reference is born
// complete, so a half-made one would sit in the document as a blank chip nothing
// ever fills in.
func (p *ReferenceProcessor) holdDroppedFile(e block.ContentEntry, filename, uuid, blockID string) map[string]interface{} {
	data, err := e.DecodeDataURI()
	if err != nil {
		logger.Warn("reference: dropped file decode failed", "block", blockID, "file", filename, "err", err)
		return nil
	}
	if limit := p.maxHeldBytes(); len(data) > limit {
		logger.Warn("reference: dropped file over the size limit",
			"block", blockID, "file", filename, "bytes", len(data), "limit", limit)
		return nil
	}
	ref, err := p.assets.mint(uuid, filename, data)
	if err != nil {
		logger.Warn("reference: dropped file save failed", "block", blockID, "file", filename, "err", err)
		return nil
	}
	key := p.assets.filename(ref)
	if key == "" {
		logger.Warn("reference: saved asset has no key", "block", blockID, "file", filename, "ref", ref)
		return nil
	}
	// title is the file the user dropped; the address names the key it was
	// minted under, which may differ (sanitised, uniquified).
	return p.heldAttrs(ref, key, filename, data, "")
}

// heldAttrs is the attrs of a block holding data at address ref under key: the
// whole face — title, the mime the key and bytes name, size and summary. The
// summary is the one given, or the file's excerpt when none is.
func (p *ReferenceProcessor) heldAttrs(ref, key, title string, data []byte, summary string) map[string]interface{} {
	mimeType := domain.AssetName(key).MediaType(data)
	face := map[string]interface{}{
		"title": title,
		"mime":  string(mimeType),
		// bytes is stored as a STRING: attrs round-trip through JSON on a paste,
		// which returns every number as a float64, and yaml.v3 writes a large
		// float64 in exponent form — so a numeric attr becomes "1e+08" on the
		// second save.
		"bytes": strconv.Itoa(len(data)),
	}
	if summary == "" {
		summary = p.excerpt(mimeType, data)
	}
	if summary != "" {
		face["summary"] = summary
	}
	p.stampFace(face)
	return map[string]interface{}{
		"uri":   ref,
		"cache": face,
	}
}

// OnChange keeps a held file's summary one line: a summary written over the wire
// is cut to its first line and clipped, and an empty or missing one is refilled
// with the file's excerpt, which a binary file has none of. The block is given a
// NEW cache map, never the one it was handed mutated in place, because the merge
// that calls this finds a change by comparing against a copy of the attrs taken
// before it. A pointer's face is its resolve's to write, so it is left alone.
func (p *ReferenceProcessor) OnChange(b *domain.SieveBlock) {
	if b == nil || !p.held(b.Attrs) {
		return
	}
	face := make(map[string]interface{}, len(p.face(b.Attrs))+1)
	for k, v := range p.face(b.Attrs) {
		face[k] = v
	}
	summary := strings.TrimSpace(strings.SplitN(p.faceStr(b.Attrs, "summary"), "\n", 2)[0])
	if summary == "" {
		summary = p.heldExcerpt(b.Attrs, b.ID)
	}
	if summary == "" {
		delete(face, "summary")
	} else {
		face["summary"] = p.clip(summary, referenceSummaryChars)
	}
	b.Attrs["cache"] = face
}

// heldExcerpt is the excerpt of the bytes a held block's address names; "" when
// they cannot be read or carry none.
func (p *ReferenceProcessor) heldExcerpt(attrs map[string]interface{}, blockID string) string {
	addr, ok := p.heldAddress(attrs)
	if !ok {
		return ""
	}
	data, ok := p.readHeld(addr, blockID)
	if !ok {
		return ""
	}
	return p.excerpt(domain.MediaType(p.faceStr(attrs, "mime")), data)
}

// DescribeJob describes the one piece of work this kind has: dereferencing an
// address it has no face for. What the address names is not asked here — the
// Router federates that, so every target is one resolve.
func (p *ReferenceProcessor) DescribeJob(jctx block.JobContext) *block.ProcessorJob {
	if !p.resolvable(jctx.Block.Attrs) {
		return nil
	}
	return p.resolveJob(jctx.JobID, p.uri(jctx.Block.Attrs))
}

// referenceFace is the resolve job's result: what the coordinate names, or why
// nothing does.
type referenceFace struct {
	node domain.NodeDescriptor
	// dangling is non-empty when nothing answers for the address, and carries the
	// reason a chip shows: a target that went away, or a uri that was never a
	// coordinate.
	dangling string
}

// resolveJob dereferences a coordinate to the face the chip wears. It runs on
// the default pool: a resolve is a registry lookup, not AI work. Past the parse
// this kind does nothing with addresses — one Resolve, no scheme test, no
// fallback. id is the job's id.
func (p *ReferenceProcessor) resolveJob(id, uri string) *block.ProcessorJob {
	return &block.ProcessorJob{
		Category: block.CategoryDefault,
		Label:    "Resolving reference…",
		Job: services.NewJob(id, func() (any, error) {
			addr, err := domain.ParseAddress(uri)
			if err != nil {
				// A malformed uri is not a broken job: no retry makes it parse, so
				// the block says so on its own face rather than sitting in ERROR.
				return referenceFace{dangling: uri + " is not a Sieve coordinate"}, nil
			}
			if p.svc.Nodes == nil {
				return nil, fmt.Errorf("reference: no resolver wired for %s", uri)
			}
			node, err := p.svc.Nodes.Resolve(addr)
			// Dangling is a normal state, not a job failure: the resolve completed
			// and found nothing. Any other failure may succeed on a retry, so it
			// stays a real error on the framework's ERROR path.
			if errors.Is(err, domain.ErrNodeNotFound) {
				return referenceFace{dangling: "nothing answers for " + uri + " any more"}, nil
			}
			if err != nil {
				return nil, err
			}
			return referenceFace{node: node}, nil
		}),
		Apply: func(result any, b *domain.SieveBlock) {
			f := result.(referenceFace)
			if f.dangling != "" {
				// The cached face survives, so a reference whose target is gone
				// still says what it pointed at. COMPLETE plus a non-empty error is
				// the pair the chip's --missing modifier reads; ERROR keeps meaning
				// "the job broke".
				b.Attrs["error"] = f.dangling
			} else {
				face := p.ensureFace(b.Attrs)
				p.pointAt(face, f.node)
				p.stampFace(face)
				b.Attrs["error"] = ""
			}
			p.complete(b.Attrs)
		},
	}
}

// pointAt fills face with what node, the target a pointer resolved to, is called
// and is. A pointer's mime names Sieve's own space, not a media type: the block
// points at a note, it does not hold one.
func (p *ReferenceProcessor) pointAt(face map[string]interface{}, node domain.NodeDescriptor) {
	if node.Title != "" {
		face["title"] = node.Title
	}
	face["mime"] = "sieve/" + node.Kind
	if node.Summary != "" {
		face["summary"] = node.Summary
	} else {
		delete(face, "summary")
	}
}

// AnswerCard offers a reference to a model writing an answer (block.AnswerKind).
func (p *ReferenceProcessor) AnswerCard() domain.AnswerCard {
	return domain.AnswerCard{
		Use: "a citation of something you actually read in Sieve — a note, a block or an asset — by the sieve:// address you read it at; " +
			"the reader sees its title and opens it",
		Attrs: map[string]string{
			"uri": "the absolute sieve:// address you read it at, exactly as a tool gave it",
			"cache": "optional, for a file only (an asset address): {\"summary\": \"one line of at most " +
				strconv.Itoa(referenceSummaryChars) + " characters saying what the file is\"}",
		},
		Example: map[string]any{"uri": "sieve://0198c1a0-0001-7000-8000-000000000001"},
	}
}

// AnswerSource takes a reference element's address and resolves it now, so
// the element is born wearing its target's face and never waits on a resolve
// job; an address that is malformed, relative or answered by nothing is
// refused (block.AnswerKind).
func (p *ReferenceProcessor) AnswerSource(attrs block.AnswerAttrs) (block.AnswerSource, error) {
	cache, given := attrs["cache"]
	rest := block.AnswerAttrs{}
	for k, v := range attrs {
		if k != "cache" {
			rest[k] = v
		}
	}
	s, err := rest.Strings("uri")
	if err != nil {
		return block.AnswerSource{}, err
	}
	summary, err := p.answerSummary(cache, given)
	if err != nil {
		return block.AnswerSource{}, err
	}
	addr, err := domain.ParseAddress(strings.TrimSpace(s["uri"]))
	if err != nil {
		return block.AnswerSource{}, fmt.Errorf("uri must be an absolute sieve:// address: %v", err)
	}
	if p.svc.Nodes == nil {
		return block.AnswerSource{}, fmt.Errorf("no address can be resolved here")
	}
	node, err := p.svc.Nodes.Resolve(addr)
	if errors.Is(err, domain.ErrNodeNotFound) {
		return block.AnswerSource{}, fmt.Errorf("nothing answers for %s; cite only an address you read", addr)
	}
	if err != nil {
		return block.AnswerSource{}, err
	}
	if node.Kind == domain.NodeKindAsset {
		return p.answerHeld(addr, summary)
	}
	if given {
		return block.AnswerSource{}, fmt.Errorf("attr \"cache\" is taken only for a file; %s is not one, and its resolve writes its face", addr)
	}
	face := map[string]interface{}{}
	p.pointAt(face, node)
	return block.AnswerSource{Overrides: map[string]any{"uri": addr.String(), "cache": face}}, nil
}

// answerSummary reads the optional cache an answer's reference carries: a map
// whose only key is summary, one line as userSummary takes it. "" when no cache
// is given.
func (p *ReferenceProcessor) answerSummary(cache any, given bool) (string, error) {
	if !given {
		return "", nil
	}
	m, ok := cache.(map[string]any)
	if !ok {
		return "", fmt.Errorf("attr \"cache\" must be a map such as {\"summary\": \"…\"}")
	}
	for k := range m {
		if k != "summary" {
			return "", fmt.Errorf("cache key %q is not one this content type takes; only summary is", k)
		}
	}
	s, _ := m["summary"].(string)
	return p.userSummary(s)
}

// userSummary checks a summary a user or a model gives a held file: trimmed, it
// must be one line of at most referenceSummaryChars characters. "" is allowed
// and means none.
func (p *ReferenceProcessor) userSummary(s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.ContainsAny(s, "\r\n") {
		return "", fmt.Errorf("a summary must be one line")
	}
	if n := utf8.RuneCountInString(s); n > referenceSummaryChars {
		return "", fmt.Errorf("a summary is at most %d characters; this one is %d", referenceSummaryChars, n)
	}
	return s, nil
}

// answerHeld is the element an answer's reference to asset addr is born as: it
// holds the file, its face built from the stored bytes and titled by the key, as
// a placed asset's is, and summarised by summary when one is given. An image is refused, since smart-image is the kind that
// shows one, and so is a file that cannot be read or is over the size limit.
func (p *ReferenceProcessor) answerHeld(addr domain.Address, summary string) (block.AnswerSource, error) {
	data, ok := p.readHeld(addr, "answer")
	if !ok {
		return block.AnswerSource{}, fmt.Errorf("uri %q names a file Sieve cannot read or one over the size limit", addr.String())
	}
	if domain.AssetName(addr.Leaf).MediaType(data).IsImage() {
		return block.AnswerSource{}, fmt.Errorf("uri %q is an image; place it as a sieve/smart-image instead", addr.String())
	}
	return block.AnswerSource{Overrides: p.heldAttrs(addr.String(), addr.Leaf, addr.Leaf, data, summary)}, nil
}

// excerpt is the whole of a held file's summary: the first line that carries
// anything, clipped. No CLI call and no AI. Binary formats get nothing — text
// extraction from a PDF or docx is out of scope.
func (p *ReferenceProcessor) excerpt(mimeType domain.MediaType, data []byte) string {
	if !mimeType.IsText() {
		return ""
	}
	head := data
	if len(head) > referenceExcerptBytes {
		head = head[:referenceExcerptBytes]
	}
	for _, line := range strings.Split(string(head), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !utf8.ValidString(line) {
			return "" // the mime type lied; do not write mojibake into an attr
		}
		return p.clip(line, referenceSummaryChars)
	}
	return ""
}

// clip truncates on rune boundaries — a byte slice through a multi-byte
// character would put an invalid rune in a persisted attr.
func (p *ReferenceProcessor) clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n])) + "…"
}

// MaterialiseContent hands a held file's text over as ordinary content
// (block.ContentMaterialiser), so the kinds that recognise content can see what
// this block holds. What the text IS is theirs to say; this kind only decides
// whether the bytes are fit to hand over.
//
// The view is text/plain and NOT the stamped mime: that mime came from the
// dropped filename's extension, and offering it would let a file name decide
// what only its content can.
func (p *ReferenceProcessor) MaterialiseContent(uuid string, attrs map[string]interface{}) []block.ContentEntry {
	if !p.held(attrs) {
		return nil // a pointer holds no bytes of its own
	}
	if !domain.MediaType(p.faceStr(attrs, "mime")).IsText() {
		return nil
	}
	// The stamped size is consulted before the read, so an oversized file is never
	// loaded merely to be refused; the length is checked again after, because the
	// attr is only a claim about what is on disk.
	if n, known := p.storedBytes(attrs); !known || n > maxMaterialisedTextBytes {
		return nil
	}
	addr, ok := p.heldAddress(attrs)
	if !ok || p.svc.Assets == nil {
		return nil
	}
	data, err := p.svc.Assets.ServeAssetData(addr.Container, addr.Leaf)
	if err != nil {
		logger.Warn("reference: held file unreadable", "uuid", uuid, "uri", p.uri(attrs), "err", err)
		return nil
	}
	if len(data) > maxMaterialisedTextBytes || !utf8.Valid(data) {
		return nil // the mime type lied, or the file grew: hand over nothing
	}
	return []block.ContentEntry{{MIMEType: "text/plain", Content: string(data)}}
}

// storedBytes reads the byte count stamped at mint. It is a string attr (see
// holdDroppedFile), so an absent or unparseable one means "nothing is known
// about these bytes" rather than a file of length zero.
func (p *ReferenceProcessor) storedBytes(attrs map[string]interface{}) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(p.faceStr(attrs, "bytes")), 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// BuildContext contributes the same facts for both halves of the kind: what this
// is, where it lives, and what it says. It states facts and never instructs the
// model to fetch anything. A held file carries one fact more — the File tag, the
// path its bytes are at, which is the only name that opens. A reference holding
// quoted text carries it as the block.FocusTag, which unions with the focus
// other kinds state.
func (p *ReferenceProcessor) BuildContext(blk domain.SieveBlock, doc block.ContainerView, _ map[string]bool) block.AIContext {
	uri := p.uri(blk.Attrs)
	if uri == "" {
		return block.AIContext{}
	}
	summary := p.faceStr(blk.Attrs, "summary")
	// AIContext.String drops a tag whose values are all blank, so an unsummarised
	// or untyped reference — or a pointer, which has no file — needs no branch
	// here.
	ctx := doc.NodeContext(blk.ID, "Reference: "+p.label(blk.Attrs, uri)+"\n")
	ctx.Tags = []block.Tag{
		{Label: "File", Values: []string{p.heldFilePath(blk.Attrs, doc.Container())}},
		{Label: "Address", Values: []string{uri}},
		{Label: "Type", Values: []string{p.typeLine(blk.Attrs)}},
		{Label: "Summary", Values: []string{summary}},
		{Label: block.FocusTag, Values: []string{p.quoted(blk.Attrs)}},
	}
	return ctx
}

// quoted is the text a reader quoted from the target, "" when the reference
// holds none.
func (p *ReferenceProcessor) quoted(attrs map[string]interface{}) string {
	return strings.TrimSpace(p.faceStr(attrs, ReferenceQuoteKey))
}

// heldFilePath is where a held file's bytes are on disk, as the CLI can open
// them: its bare key, which is a path relative to the subprocess cwd — the asking
// document's own directory, where the asset sits. A held file in ANY other
// container names nothing, because a bare key there would point into the wrong
// directory.
//
// The key may differ from the filename the user dropped (see
// documentAssets.keyFor): the face's title carries that, and only this key opens. A pointer has no file at all, and
// the face is what says so — never the address, which a pointer at a leaf spells
// identically.
func (p *ReferenceProcessor) heldFilePath(attrs map[string]interface{}, docUUID string) string {
	if !p.held(attrs) {
		return ""
	}
	addr, ok := p.heldAddress(attrs)
	if !ok || addr.Container != docUUID {
		return ""
	}
	return addr.Leaf
}

// label is what a reference is called: its cached title, else the file it holds,
// else the coordinate itself. It is never empty.
func (p *ReferenceProcessor) label(attrs map[string]interface{}, uri string) string {
	if title := strings.TrimSpace(p.faceStr(attrs, "title")); title != "" {
		return title
	}
	if p.held(attrs) {
		if addr, ok := p.heldAddress(attrs); ok {
			return addr.Leaf
		}
	}
	return uri
}

// typeLine is a reference's one-line description of itself: "yaml · 412 KB" for
// a held file, "note" for a pointer. Either half may be missing, and the line
// shortens rather than inventing a placeholder.
func (p *ReferenceProcessor) typeLine(attrs map[string]interface{}) string {
	var parts []string
	if mimeType := strings.TrimSpace(p.faceStr(attrs, "mime")); mimeType != "" {
		parts = append(parts, domain.MediaType(mimeType).Family())
	}
	if size := p.humanSize(attrs); size != "" {
		parts = append(parts, size)
	}
	return strings.Join(parts, " · ")
}

// humanSize renders the stored byte count for a reader. An unstamped size
// renders nothing.
func (p *ReferenceProcessor) humanSize(attrs map[string]interface{}) string {
	n, known := p.storedBytes(attrs)
	if !known {
		return ""
	}
	const unit = 1024
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	suffixes := [...]string{"KB", "MB", "GB", "TB"}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < len(suffixes)-1; m /= unit {
		div *= unit
		exp++
	}
	v := float64(n) / float64(div)
	if v < 10 {
		return strconv.FormatFloat(v, 'f', 1, 64) + " " + suffixes[exp]
	}
	return strconv.FormatFloat(v, 'f', 0, 64) + " " + suffixes[exp]
}

// MarkdownRepresentation renders the block as a link. Export markdown is read
// outside Sieve, so a held file points at its served asset URL; a pointer
// carries its coordinate verbatim, because no URL exists for a Sieve address.
func (p *ReferenceProcessor) MarkdownRepresentation(blk domain.SieveBlock, uuid string) string {
	uri := p.uri(blk.Attrs)
	if uri == "" {
		return ""
	}
	href := uri
	if p.held(blk.Attrs) {
		addr, ok := p.heldAddress(blk.Attrs)
		if !ok {
			return ""
		}
		href = p.assets.url(addr.Container, addr.Leaf)
	}
	return "[" + p.label(blk.Attrs, uri) + "](" + href + ")"
}

// The slots a reference's text lives in, as its segments' locators name them.
const (
	ReferenceLabelLocator   = "label"
	ReferenceSummaryLocator = "summary"
	ReferenceQuoteLocator   = "quote"
)

// NormalisedText makes a reference a TextBearer, READ-ONLY: the quoted text when
// it is drawn as a quote, else what its chip is called and the summary the chip
// reveals, which the renderer opens for a match. A reference that only plays a
// role in a question (RelTarget, RelAttach) and is not drawn as a quote is not
// drawn as a block, and bears nothing.
func (p *ReferenceProcessor) NormalisedText(blk *domain.SieveBlock) []domain.TextSegment {
	if blk == nil {
		return nil
	}
	displayAs, _ := blk.Attrs["displayAs"].(string)
	quote := strings.TrimSpace(p.faceStr(blk.Attrs, ReferenceQuoteKey))
	if displayAs == ReferenceDisplayQuote && quote != "" {
		return []domain.TextSegment{{Locator: ReferenceQuoteLocator, Text: quote, Class: domain.TextClassProse}}
	}
	if rel, _ := blk.Attrs["rel"].(string); displayAs == "" && (rel == block.RelTarget || rel == block.RelAttach) {
		return nil
	}
	return []domain.TextSegment{
		{Locator: ReferenceLabelLocator, Text: p.label(blk.Attrs, p.uri(blk.Attrs)), Class: domain.TextClassLabel},
		{Locator: ReferenceSummaryLocator, Text: strings.TrimSpace(p.faceStr(blk.Attrs, "summary")), Class: domain.TextClassCaption},
	}
}
