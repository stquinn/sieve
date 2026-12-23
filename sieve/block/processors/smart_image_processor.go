package processors

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/services"
)

// errEntryNotImage marks a content entry this processor does not ingest, so the
// Transform loop moves on to the next entry. Any OTHER error means the entry WAS
// claimed and its ingest failed — that aborts the whole transform.
var errEntryNotImage = errors.New("entry is not an image this processor ingests")

// SmartImageProcessor handles the 'smart-image' Kind.
// PasteMatch saves the image file synchronously so the block is created with
// src already set. RunJob is AI-only: it calls DescribeImage on the saved file.
type SmartImageProcessor struct {
	svc                      block.BlockServices
	assets                   documentAssets // where ingested bytes land
	block.FencedSerializer                  // one shared YAML serialization — free
	block.FencedDeserializer                // its mirror — recognise+parse the fenced form
}

func NewSmartImageProcessor(svc block.BlockServices) *SmartImageProcessor {
	return &SmartImageProcessor{
		svc:                svc,
		assets:             documentAssets{svc: svc, kind: "smart-image"},
		FencedDeserializer: block.FencedDeserializer{Kind: "smart-image"},
	}
}

func (p *SmartImageProcessor) Kind() string { return p.FencedDeserializer.Kind }

func (p *SmartImageProcessor) Mode() block.BlockMode { return block.BlockModeBlock }

// PlacesHeldAssets implements block.HeldAssetPlacer.
func (p *SmartImageProcessor) PlacesHeldAssets() bool { return true }

func (p *SmartImageProcessor) InitAttrs(id string, overrides map[string]interface{}) map[string]interface{} {
	attrs := map[string]interface{}{
		"id":      id,
		"src":     "",
		"alt":     "",
		"summary": "",
		"detect":  "",
		"width":   "",
		"height":  "",
		// showSummary is a persisted RENDERING attribute (same family as a block's
		// mode), not derived data: some images earn their AI description a place
		// under them and most do not, so the choice is per-block and remembered.
		// Default off — an auto-generated line is never shown unasked (#73).
		"showSummary":       false,
		"status":            string(domain.BlockStatusComplete),
		"supportsEmbedding": true,
	}
	for k, v := range overrides {
		if k == "id" {
			continue
		}
		attrs[k] = v
	}
	// A src that arrives without a summary needs AI to describe it; one that
	// arrives with its description (a copy) is already complete.
	if src, _ := attrs["src"].(string); src != "" {
		if summary, _ := attrs["summary"].(string); summary == "" {
			attrs["status"] = string(domain.BlockStatusPending)
		}
		attrs["createdAt"] = time.Now().UTC().Format(time.RFC3339)
	}
	return attrs
}

func (p *SmartImageProcessor) IsSupportedContent(entries []block.ContentEntry) block.SupportedActions {
	if !block.ContentEntries(entries).Convertible() {
		return block.SupportedActions{Kind: p.Kind()}
	}
	native := []block.Action{block.ActionPaste, block.ActionTransform}
	sieve := []block.Action{block.ActionPaste, block.ActionExtract}
	for _, e := range entries {
		if _, ok := p.pageImage(e); ok {
			return block.SupportedActions{Kind: p.Kind(), Actions: []block.Action{block.ActionTransform}}
		}
	}
	for _, e := range entries {
		if strings.HasPrefix(e.MIMEType, "image/") && strings.HasPrefix(e.Content, "data:image/") {
			return block.SupportedActions{Kind: p.Kind(), Actions: native}
		}
		if e.MIMEType == "image/svg+xml" {
			return block.SupportedActions{Kind: p.Kind(), Actions: native}
		}
		if e.IsSieveType(p) {
			return block.SupportedActions{Kind: p.Kind(), Actions: sieve}
		}
		if p.entryImageURL(e) != "" {
			return block.SupportedActions{Kind: p.Kind(), Actions: native}
		}
		if block.MermaidFenceRe.MatchString(e.Content) {
			return block.SupportedActions{Kind: p.Kind(), Actions: native}
		}
		if kind, attrs, ok := e.SieveAttrs(); ok && kind == "diagram" {
			if dt, _ := attrs["diagramType"].(string); dt == "mermaid" {
				if src, _ := attrs["source"].(string); strings.TrimSpace(src) != "" {
					return block.SupportedActions{Kind: p.Kind(), Actions: sieve}
				}
			}
			// plantuml has no client-side renderer: the frontend's acquisition path
			// (renderDiagramSvgEntry) fetches the already-persisted svgAsset, so
			// offering extract before a render job has produced one would be a lie.
			if dt, _ := attrs["diagramType"].(string); dt == "plantuml" {
				if svg, _ := attrs["svgAsset"].(string); strings.TrimSpace(svg) != "" {
					return block.SupportedActions{Kind: p.Kind(), Actions: sieve}
				}
			}
		}
	}
	return block.SupportedActions{Kind: p.Kind()}
}

// AnswerCard offers an image from the web to a model writing an answer
// (block.AnswerKind): it is built as a paste of its URL builds one, downloaded
// into the note, and lands PENDING for its own job to describe it.
func (p *SmartImageProcessor) AnswerCard() domain.AnswerCard {
	return domain.AnswerCard{
		Use:         "an image — a diagram, chart, photo or screenshot — on the web, downloaded into the note, or one add_asset returned, and shown in the answer",
		Attrs:       map[string]string{"url": "either the image's absolute http or https URL, its path ending in .png, .jpg, .jpeg, .gif, .webp or .svg, or the sieve:// uri add_asset returned for a PNG, JPEG, GIF, WebP or SVG"},
		Example:     map[string]any{"url": "https://go.dev/images/gophers/ladder.svg"},
		Waits:       "every image, which is downloaded into the note and described",
		WaitsAlways: true,
	}
}

// AnswerSource takes an image's URL as the content a paste of it is
// (block.AnswerKind). The URL is an absolute http or https URL, or the absolute
// sieve://{container}/{key} address of an asset Sieve holds whose bytes are a
// PNG, JPEG, GIF, WebP or SVG image; any other sieve:// address is refused.
func (p *SmartImageProcessor) AnswerSource(attrs block.AnswerAttrs) (block.AnswerSource, error) {
	s, err := attrs.Strings("url")
	if err != nil {
		return block.AnswerSource{}, err
	}
	raw := strings.TrimSpace(s["url"])
	if strings.HasPrefix(raw, domain.Scheme+"://") {
		if err := p.heldImage(raw); err != nil {
			return block.AnswerSource{}, err
		}
		return block.AnswerSource{Entries: []block.ContentEntry{{MIMEType: "text/uri-list", Content: raw}}}, nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return block.AnswerSource{}, fmt.Errorf("url must be an absolute http or https URL")
	}
	return block.AnswerSource{Entries: []block.ContentEntry{{MIMEType: "text/uri-list", Content: raw}}}, nil
}

// heldImage is nil when raw is the absolute address of an asset whose bytes are
// a PNG, JPEG, GIF, WebP or SVG image, and otherwise says why it is not.
func (p *SmartImageProcessor) heldImage(raw string) error {
	addr, err := domain.ParseAddress(raw)
	if err != nil || addr.Leaf == "" {
		return fmt.Errorf("url %q is not the sieve://{container}/{key} address of a file", raw)
	}
	data, err := p.assets.read(addr)
	if err != nil {
		return fmt.Errorf("url %q names no file Sieve holds", raw)
	}
	if _, _, ok := p.measure(data); !ok && domain.UnnamedAsset.MediaType(data) != domain.MediaTypeWebP {
		return fmt.Errorf("url %q is not an image (PNG, JPEG, GIF, WebP or SVG); place it as a sieve/reference instead", raw)
	}
	return nil
}

// Transform is a smart image of the image of a page made from an image (pageImage), its src the image as
// an absolute address read against uuid, and otherwise
// Acquire with its failure logged (block.EntryAcquirer).
func (p *SmartImageProcessor) Transform(entries []block.ContentEntry, uuid string, blockID string, action block.Action) map[string]interface{} {
	for _, e := range entries {
		if image, ok := p.pageImage(e); ok {
			addr, err := domain.ResolveAssetReference(image, domain.NewContainerAddress(uuid))
			if err != nil || addr.Container == "" {
				return nil
			}
			return map[string]interface{}{"src": addr.String()}
		}
	}
	attrs, err := p.Acquire(entries, uuid, blockID, action)
	if err != nil {
		if !errors.Is(err, errEntryNotImage) {
			logger.Warn("smart-image: transform failed", "block", blockID, "err", err)
		}
		return nil
	}
	return attrs
}

// pageImage is the image of a page made from an image (sieve/ink-page naming an image and no origin),
// which turns back into a smart image of that image, its transcript dropped. A copy of a notebook's
// page names its origin, and its image is its notebook's, so it is not offered.
func (p *SmartImageProcessor) pageImage(e block.ContentEntry) (string, bool) {
	kind, attrs, ok := e.SieveAttrs()
	if !ok || kind != domain.PageKind {
		return "", false
	}
	if origin, _ := attrs["origin"].(string); strings.TrimSpace(origin) != "" {
		return "", false
	}
	image, _ := attrs["image"].(string)
	image = strings.TrimSpace(image)
	return image, image != ""
}

// Acquire is ONE shape for every ingest path — clipboard paste (raster or SVG
// data URI), locally-rendered SVG (the diagram→image convert), URL download, HTML
// <img>, and an already-stored sieve asset. Each path only ACQUIRES the image;
// persistence and sizing happen in a SINGLE place afterwards
// (block.EntryAcquirer).
func (p *SmartImageProcessor) Acquire(entries []block.ContentEntry, uuid string, blockID string, action block.Action) (map[string]interface{}, error) {
	for _, e := range entries {
		if !e.IsSieveType(p) {
			continue
		}
		var attrs map[string]interface{}
		if action == block.ActionPlace {
			attrs = p.placeStored(e, uuid, blockID)
		} else {
			attrs = p.copyStored(e, uuid, blockID)
		}
		if attrs == nil {
			return nil, fmt.Errorf("the image it copies could not be read")
		}
		return attrs, nil
	}
	for _, e := range entries {
		got, err := p.acquire(e, uuid, blockID, action)
		if errors.Is(err, errEntryNotImage) {
			continue
		}
		if err != nil {
			return nil, err
		}

		// A pre-stored asset is a pure REFERENCE: there are no bytes to persist and
		// none to measure, so it is the one path that stamps no size (the renderer
		// lays an unsized image out responsively).
		name, _ := e.Context["filename"].(string)
		name = strings.TrimSpace(name)

		src, width, height := got.ref, 0, 0
		if src == "" {
			var ok bool
			if width, height, ok = p.measure(got.data); !ok {
				return nil, fmt.Errorf("its %d bytes are not an image this note can show", len(got.data))
			}
			if src, err = p.assets.mint(uuid, p.preferredName(e), got.data); err != nil {
				return nil, fmt.Errorf("the image could not be saved: %w", err)
			}
		}

		attrs := map[string]interface{}{"src": src}
		if name != "" {
			attrs["title"] = name
		}
		if width > 0 {
			attrs["width"] = strconv.Itoa(width)
		}
		if height > 0 {
			attrs["height"] = strconv.Itoa(height)
		}
		for k, v := range got.described {
			attrs[k] = v
		}
		return attrs, nil
	}
	return nil, errEntryNotImage
}

// defaultImageName is the key stem of an ingested image that arrived under no name.
const defaultImageName = "image"

// preferredName is the name an ingested image's asset is keyed from: the
// entry's Context["filename"] when set; else the last path segment of the
// image URL the entry denotes (query and fragment dropped) when that segment
// carries a file extension; else defaultImageName. It is only a key request:
// the title attr is stamped from Context["filename"] alone.
func (p *SmartImageProcessor) preferredName(e block.ContentEntry) string {
	if name, _ := e.Context["filename"].(string); strings.TrimSpace(name) != "" {
		return strings.TrimSpace(name)
	}
	if raw := p.entryImageURL(e); raw != "" {
		if u, err := url.Parse(raw); err == nil {
			base := path.Base(u.Path)
			if _, ext := domain.AssetName(base).Split(); ext != "" {
				return base
			}
		}
	}
	return defaultImageName
}

// entryImageURL is the image URL e denotes: its trimmed content when that is
// one, else the src of the one <img> an html entry consists of; "" otherwise.
func (p *SmartImageProcessor) entryImageURL(e block.ContentEntry) string {
	if s := strings.TrimSpace(e.Content); isImageURL(s) {
		return s
	}
	if src := p.soleHTMLImageSrc(e); isImageURL(src) {
		return src
	}
	return ""
}

// copiedAttrs are the attrs a copied smart-image carries over: they describe the
// bytes, and the copy holds the same bytes.
var copiedAttrs = [...]string{"width", "height", "title", "alt", "summary", "detect", "showSummary"}

// describedAttrs are the attrs a paste of an asset that another smart-image of
// the document already holds takes from that block: they describe the bytes.
// Its size is measured afresh and its presentation is not taken.
var describedAttrs = [...]string{"alt", "summary", "detect"}

// storedSource reads a smart-image's own sieve view: its attrs, and the address
// of the asset its src names, resolved against the document it came from.
func (p *SmartImageProcessor) storedSource(e block.ContentEntry, uuid, blockID string) (map[string]interface{}, domain.Address, bool) {
	source := e.AsAttrsForNewBlock(p)
	from, ok := e.SourceContainer()
	if !ok {
		from = uuid
	}
	src, _ := source["src"].(string)
	addr, err := domain.ResolveAssetReference(src, domain.NewContainerAddress(from))
	if err != nil {
		logger.Warn("smart-image: copied block names no asset", "block", blockID, "src", src, "err", err)
		return nil, domain.Address{}, false
	}
	return source, addr, true
}

// carried returns attrs with every copiedAttrs key source holds set on it.
func (p *SmartImageProcessor) carried(attrs, source map[string]interface{}) map[string]interface{} {
	for _, k := range copiedAttrs {
		if v, present := source[k]; present {
			attrs[k] = v
		}
	}
	return attrs
}

// placeStored builds a new block from a placed smart-image's own sieve view. An
// asset of document uuid is shared: the new block names the same file and no
// bytes are written. An asset of another document is copied in, as copyStored
// does, because a document's assets live in its own folder. nil when the source
// has no src or its bytes cannot be read.
func (p *SmartImageProcessor) placeStored(e block.ContentEntry, uuid, blockID string) map[string]interface{} {
	source, addr, ok := p.storedSource(e, uuid, blockID)
	if !ok {
		return nil
	}
	if addr.Container != domain.NewContainerAddress(uuid).Container {
		return p.copyStored(e, uuid, blockID)
	}
	if _, err := p.assets.read(addr); err != nil {
		logger.Warn("smart-image: placed asset unreadable", "block", blockID, "src", addr.String(), "err", err)
		return nil
	}
	return p.carried(map[string]interface{}{"src": addr.String()}, source)
}

// copyStored builds a new block from a copied smart-image's own sieve view. A
// paste is additive: the source's bytes are copied into document uuid under a
// new key minted from the source's title, so the new block never points at the
// source's asset. nil when the source has no src or its bytes cannot be read.
func (p *SmartImageProcessor) copyStored(e block.ContentEntry, uuid, blockID string) map[string]interface{} {
	source, addr, ok := p.storedSource(e, uuid, blockID)
	if !ok {
		return nil
	}
	title, _ := source["title"].(string)
	preferred := strings.TrimSpace(title)
	if preferred == "" {
		preferred = addr.Leaf
	}
	if preferred == "" {
		preferred = defaultImageName
	}
	ref, err := p.assets.copy(addr, uuid, preferred)
	if err != nil {
		logger.Warn("smart-image: copy failed", "block", blockID, "src", addr.String(), "err", err)
		return nil
	}
	return p.carried(map[string]interface{}{"src": ref}, source)
}

// acquired is one content entry resolved to the image it denotes (acquire).
// Exactly one of data and ref is set: data is bytes the caller must persist as
// a new asset, ref the absolute address of an asset of the target the new block
// adopts. described is the describedAttrs of the smart-image that already holds
// the bytes in data; nil when no smart-image does.
type acquired struct {
	data      []byte
	ref       string
	described map[string]interface{}
}

// acquire resolves ONE content entry, pasted under action as block blockID, to
// the image it denotes. errEntryNotImage means the entry is not this
// processor's to take (try the next one); any other error aborts the transform.
func (p *SmartImageProcessor) acquire(e block.ContentEntry, targetUUID, blockID string, action block.Action) (acquired, error) {
	// Data URI (paste from clipboard) — raster OR svg; naturalSize sniffs which.
	if strings.HasPrefix(e.MIMEType, "image/") && strings.HasPrefix(e.Content, "data:image/") {
		raw, err := e.DecodeDataURI()
		if err != nil {
			return acquired{}, fmt.Errorf("data URI decode: %w", err)
		}
		return acquired{data: raw}, nil
	}
	// Raw SVG rendered locally by the JS frontend via resolveEntries
	if e.MIMEType == "image/svg+xml" {
		return acquired{data: []byte(e.Content)}, nil
	}
	// An image URL, pasted alone or as the html of one <img>
	if s := p.entryImageURL(e); s != "" {
		if addr, err := domain.ResolveAssetReference(s, domain.NewContainerAddress(targetUUID)); err == nil {
			return p.storedAsset(addr, targetUUID, blockID, action)
		}
		raw, err := p.downloadImage(s, blockID)
		if err != nil {
			return acquired{}, fmt.Errorf("download %s: %w", s, err)
		}
		return acquired{data: raw}, nil
	}
	// Mermaid source arriving without JS pre-processing — cannot render server-side.
	// resolveEntries in SmartImageRenderer must convert mermaid to SVG before this is called.
	if block.MermaidFenceRe.MatchString(e.Content) {
		return acquired{}, errors.New("mermaid source reached Transform unresolved; resolveEntries must render SVG locally")
	}
	return acquired{}, errEntryNotImage
}

// storedAsset resolves an asset Sieve already holds, for block blockID pasted
// under action. An asset of another document comes back as its bytes, which the
// caller saves into targetUUID, so a smart-image src always names an asset of
// its own document. An asset of targetUUID that another block already holds
// (heldBy) comes back as its bytes too, so two blocks never share one file,
// with that holder's description when it is a smart-image. An asset of
// targetUUID no other block holds, or any asset of targetUUID under
// ActionPlace, is adopted by its canonical absolute address.
func (p *SmartImageProcessor) storedAsset(addr domain.Address, targetUUID, blockID string, action block.Action) (acquired, error) {
	if addr.Container != domain.NewContainerAddress(targetUUID).Container {
		data, err := p.assets.read(addr)
		return acquired{data: data}, err
	}
	if action == block.ActionPlace {
		return acquired{ref: addr.String()}, nil
	}
	holder, held := p.heldBy(addr, blockID)
	if !held {
		return acquired{ref: addr.String()}, nil
	}
	data, err := p.assets.read(addr)
	if err != nil {
		return acquired{}, err
	}
	got := acquired{data: data}
	if holder.Kind == p.Kind() {
		got.described = map[string]interface{}{}
		for _, k := range describedAttrs {
			if v, present := holder.Attrs[k]; present {
				got.described[k] = v
			}
		}
	}
	return got, nil
}

// heldBy is the block, other than blockID, of the document addr names that
// already holds the asset addr names (block.HoldersPort): the first smart-image
// with a summary, else the first holder of any kind. False when no other block
// holds it, or no HoldersPort is wired.
func (p *SmartImageProcessor) heldBy(addr domain.Address, blockID string) (domain.SieveBlock, bool) {
	if p.svc.Holders == nil {
		return domain.SieveBlock{}, false
	}
	var others []domain.SieveBlock
	for _, b := range p.svc.Holders.AssetHolders(addr.Container, addr.Leaf) {
		if b.ID == blockID {
			continue
		}
		if b.Kind == p.Kind() && strings.TrimSpace(b.StringAttr("summary")) != "" {
			return b, true
		}
		others = append(others, b)
	}
	if len(others) == 0 {
		return domain.SieveBlock{}, false
	}
	return others[0], true
}

// measure is THE sizing rule, and it reports the image's OWN dimensions — never a
// layout decision. Raster reads the decoded config bounds; SVG reads the root
// element's absolute width/height, else its viewBox extent (mermaid emits one).
// `ok` reports whether the bytes are an image this processor can store at all — the
// only validity check ingest needs.
//
// A recognised image whose size is genuinely undeclarable (an SVG with neither a
// size nor a viewBox) measures (0, 0, true): stored unsized, DELIBERATELY. No
// default is invented here, because a stored number is frozen into the document
// while the renderer's unsized case fills the available width and re-adapts on every
// resize. #53 was caused by inventing sizes per-branch; the fix is to stop.
func (p *SmartImageProcessor) measure(data []byte) (width, height int, ok bool) {
	if p.looksLikeSVG(data) {
		w, h := p.svgDeclaredSize(data)
		if w <= 0 || h <= 0 {
			return 0, 0, true
		}
		return int(math.Round(w)), int(math.Round(h)), true
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, false
	}
	return cfg.Width, cfg.Height, true
}

// looksLikeSVG recognises an SVG document, optionally behind an XML prolog or a
// doctype. image.DecodeConfig only knows raster formats, so SVG has to be spotted
// by its markup.
func (p *SmartImageProcessor) looksLikeSVG(data []byte) bool {
	head := bytes.TrimSpace(data)
	if len(head) > 1024 {
		head = head[:1024]
	}
	if bytes.HasPrefix(head, []byte("<svg")) {
		return true
	}
	return (bytes.HasPrefix(head, []byte("<?xml")) || bytes.HasPrefix(head, []byte("<!"))) &&
		bytes.Contains(head, []byte("<svg"))
}

// svgDeclaredSize reads the size an SVG document declares on its root element:
// absolute width/height attributes when BOTH are present and unitless/px, else the
// viewBox extent. (0, 0) when it declares neither, or when the markup will not parse
// far enough to tell.
func (p *SmartImageProcessor) svgDeclaredSize(data []byte) (width, height float64) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	var root xml.StartElement
	for {
		tok, err := dec.Token()
		if err != nil {
			return 0, 0
		}
		if se, ok := tok.(xml.StartElement); ok {
			root = se
			break
		}
	}
	if root.Name.Local != "svg" {
		return 0, 0
	}

	var viewBox string
	for _, a := range root.Attr {
		switch a.Name.Local {
		case "width":
			width = p.parseCSSLength(a.Value)
		case "height":
			height = p.parseCSSLength(a.Value)
		case "viewBox":
			viewBox = a.Value
		}
	}
	if width > 0 && height > 0 {
		return width, height
	}
	// viewBox is "min-x min-y width height" — its extent IS the natural size when
	// the root declares no absolute one (mermaid emits exactly this shape).
	fields := strings.FieldsFunc(viewBox, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
	if len(fields) != 4 {
		return 0, 0
	}
	w, errW := strconv.ParseFloat(fields[2], 64)
	h, errH := strconv.ParseFloat(fields[3], 64)
	if errW != nil || errH != nil || w <= 0 || h <= 0 {
		return 0, 0
	}
	return w, h
}

// parseCSSLength reads an SVG length that maps directly to CSS pixels — a bare
// number or a px value. Anything relative (%, em, …) is NOT a pixel size, so it
// yields 0 and the caller falls through to the viewBox.
func (p *SmartImageProcessor) parseCSSLength(s string) float64 {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "px"))
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 {
		return 0
	}
	return v
}

func (p *SmartImageProcessor) OnChange(_ *domain.SieveBlock) {}

// BuildContext gives the image as the file a model reads and the address it
// resolves: its path is its asset key, relative to its container's root, which
// is where every AI run executes; its uri is its absolute address. Only an image
// of the container being asked is ever built here: one in another container
// reaches a prompt as a reference, by its address alone.
func (p *SmartImageProcessor) BuildContext(blk domain.SieveBlock, doc block.ContainerView, seen map[string]bool) block.AIContext {
	src, _ := blk.Attrs["src"].(string)
	alt, _ := blk.Attrs["alt"].(string)
	summary, _ := blk.Attrs["summary"].(string)
	if src == "" {
		return block.AIContext{}
	}
	var sb strings.Builder
	sb.WriteString("image: {\n  path: " + p.assets.filename(src) + "\n")
	if addr, err := domain.ResolveAssetReference(src, domain.NewContainerAddress(doc.Container())); err == nil && addr.Container != "" {
		sb.WriteString("  uri: " + addr.String() + "\n")
	}
	sb.WriteString("}\n")
	ctx := doc.NodeContext(blk.ID, sb.String())
	ctx.Tags = []block.Tag{
		{Label: "ALT", Values: []string{alt}},
		{Label: "Summary", Values: []string{summary}},
	}
	return ctx
}

// DescribeJob is AI-only, or nil when there is no src to describe. The predicate
// mirrors InitAttrs (PENDING iff src != ""): an src-less image is born COMPLETE and
// never dispatched. The image file is already saved; its Job calls DescribeImage and
// Apply writes the description attrs. The error path (status ERROR/TIMEOUT) is the
// framework's job, so Apply is success-only.
func (p *SmartImageProcessor) DescribeJob(jctx block.JobContext) *block.ProcessorJob {
	uuid, blk := jctx.UUID, jctx.Block
	src, _ := blk.Attrs["src"].(string)
	id := blk.ID
	if src == "" {
		return nil // no src: no describe job (created COMPLETE)
	}
	return &block.ProcessorJob{
		Category: block.CategoryAI,
		Label:    "Describing image…",
		Job: services.NewJob(jctx.JobID, func() (any, error) {
			logger.Info("smart-image: calling DescribeImage", "block", id, "src", src)
			desc, err := p.svc.AI.DescribeImage(uuid, src, id)
			if err != nil {
				logger.Warn("smart-image: DescribeImage failed", "block", id, "err", err)
				return nil, err
			}
			logger.Info("smart-image: DescribeImage complete", "block", id, "summary_len", len(desc.Summary))
			return desc, nil
		}),
		Apply: func(result any, b *domain.SieveBlock) {
			desc := result.(domain.ImageDesc)
			b.Attrs["summary"] = desc.Summary
			b.Attrs["alt"] = desc.Alt
			b.Attrs["detect"] = desc.Detect
			b.Attrs["status"] = string(domain.BlockStatusComplete)
		},
	}
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func isImageURL(s string) bool {
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") &&
		!strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "sieve://") && !(domain.AssetRoutes{}).Contains(s) {
		return false
	}
	if strings.ContainsAny(s, " \t\n\r") {
		return false
	}

	path := s
	if idx := strings.Index(path, "?"); idx != -1 {
		path = path[:idx]
	}
	if idx := strings.Index(path, "#"); idx != -1 {
		path = path[:idx]
	}

	lower := strings.ToLower(path)
	return strings.HasSuffix(lower, ".png") || strings.HasSuffix(lower, ".jpg") ||
		strings.HasSuffix(lower, ".jpeg") || strings.HasSuffix(lower, ".gif") ||
		strings.HasSuffix(lower, ".webp") || strings.HasSuffix(lower, ".svg")
}

// soleHTMLImageSrc is the src of the one <img> a text/html entry consists of,
// or "" when the entry is not html or holds anything besides that image: text,
// a second image. Wrapping elements without text (a <p>, an <a>, a fragment
// comment, <meta>) do not count, so a browser's "Copy image" html qualifies and
// a page selection holding text and an image does not.
func (p *SmartImageProcessor) soleHTMLImageSrc(e block.ContentEntry) string {
	if e.MIMEType != "text/html" {
		return ""
	}
	root, err := html.Parse(strings.NewReader(e.Content))
	if err != nil {
		return ""
	}
	src, images, texted := "", 0, false
	for n := range root.Descendants() {
		switch {
		case n.Type == html.TextNode && strings.TrimSpace(n.Data) != "":
			texted = true
		case n.Type == html.ElementNode && n.DataAtom == atom.Img:
			images++
			for _, a := range n.Attr {
				if a.Key == "src" {
					src = strings.TrimSpace(a.Val)
				}
			}
		}
	}
	if images != 1 || texted {
		return ""
	}
	return src
}

// downloadImage fetches the bytes at imageURL. Like every other acquisition path it
// only ACQUIRES: it does not decide validity (naturalSize does) and does not persist
// (documentAssets does), so a downloaded image is measured and stored by exactly the same
// rule as a pasted one. The timeout and size limit mirror SmartCardProcessor's fetch.
func (p *SmartImageProcessor) downloadImage(imageURL, blockID string) ([]byte, error) {
	logger.Info("smart-image: downloading", "block", blockID, "url", imageURL)
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Get(imageURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download failed, status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 5*1024*1024))
}

// MarkdownRepresentation is the image as a markdown embed, or "" when its src
// names nothing an embed could load.
func (p *SmartImageProcessor) MarkdownRepresentation(blk domain.SieveBlock, uuid string) string {
	src, _ := blk.Attrs["src"].(string)
	url := p.assets.url(uuid, src)
	if url == "" {
		return ""
	}
	alt, _ := blk.Attrs["alt"].(string)
	if strings.TrimSpace(alt) == "" {
		alt, _ = blk.Attrs["summary"].(string)
	}
	// A working URL, not the stored src: prose-embedded images render as a plain
	// <img>, so the NodeView's resolveSrc never runs on them. An export writes it
	// back as the stored address (block.DocView).
	return "![" + strings.TrimSpace(alt) + "](" + url + ")"
}

// SmartImageSummaryLocator names the slot an image's description lives in.
const SmartImageSummaryLocator = "summary"

// NormalisedText makes an image a TextBearer, READ-ONLY: its description, whether
// or not the block is showing it, since the renderer opens it for a match. Its
// alt text is drawn nowhere and is not borne.
func (p *SmartImageProcessor) NormalisedText(blk *domain.SieveBlock) []domain.TextSegment {
	if blk == nil {
		return nil
	}
	summary, _ := blk.Attrs["summary"].(string)
	return []domain.TextSegment{{Locator: SmartImageSummaryLocator, Text: strings.TrimSpace(summary), Class: domain.TextClassCaption}}
}
