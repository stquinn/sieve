package notebook

import (
	"errors"
	"fmt"
	"strings"

	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
)

// KindInkPage is the block kind of a page: an entry of a Digital Note's content file's pages, or a page
// held in a document.
const KindInkPage = domain.PageKind

// The attrs of a page that Sieve works out from the page rather than reads from the log. The
// replica carries them, and the page's job status (pageDerivedAttrs), across every rebuild of the
// note's attrs for a page it still holds.
const (
	// AttrPageImage is the absolute address of the page's image.
	AttrPageImage = "image"
	// AttrPageDrawing is the absolute address of the page's drawing, the SVG a view drew of it
	// (PageDrawings).
	AttrPageDrawing = "drawing"
	// AttrTranscript is the page's transcript, its elements in the page's order.
	AttrTranscript = "transcript"
	// AttrTranscriptKey is the page key the transcript is of. A page that has it has been transcribed,
	// whether or not anything was found on it (InkPageKind.Transcribed).
	AttrTranscriptKey = "transcript_key"
	// AttrPageTags are the tags the page is found by, as its transcript's answer gave them
	// (domain.PageTranscript.SearchTags): a list of strings, absent while the page has none.
	AttrPageTags = "tags"
)

// The attrs that place a page of a notebook (InkPageKind.Place). Each is written from the page's
// id and its notebook's uuid alone, so it never changes for the life of the page.
const (
	// AttrPageOrigin is the page's own address in its notebook, sieve://{notebook}/{page id}: the
	// address of a block, never of an asset.
	AttrPageOrigin = "origin"
	// AttrPageStrokes is the absolute address of the page's log (PageLogs), an asset of its notebook.
	AttrPageStrokes = "strokes"
)

// pageDerivedAttrs are the attrs a rebuild of a page keeps from the page as stored: what Sieve
// worked out, and the status of the page's job with its error and stamp.
var pageDerivedAttrs = [...]string{AttrPageImage, AttrPageDrawing, AttrTranscript, AttrTranscriptKey, AttrPageTags, "status", "error", "createdAt"}

// InkPageKind is the BlockProcessor of kind ink-page: a page, whose children are the elements of its
// transcript. A page is held in its notebook, or in a document as a copy of a notebook's page or as a
// page made from an image. It reads nothing from disk, is built from pasted content only when that is
// a page's own view or a smart image's (which makes a page made from that image), and neither bears
// nor updates text of its own: its text is its transcript's, which nobody edits.
//
// A page held anywhere but its notebook that names its origin is a copy of that page (Copied): its
// job is its notebook's, and it has none where it is held (AdmitJob). A page held in a document that
// names an image and no origin is a page made from an image: it is transcribed from its image where
// it is held (PageTranscripts).
//
// Its one job is its transcription (DescribeJob), and the page's job status is the state of it: a
// page with no job, never transcribed or transcribed at the key it has, is COMPLETE, which a page
// with no status is too (SteadyAttrs); one waiting to be transcribed, never or again, PENDING,
// keeping any transcript it has until the new one lands; one being transcribed DISPATCHED; and one
// whose transcription failed ERROR or TIMEOUT, with the framework's error saying why.
type InkPageKind struct {
	block.FencedSerializer
	block.FencedDeserializer
	// transcripts transcribes a page; nil in a kind that transcribes none.
	transcripts *PageTranscripts
	// registry is the processors of the library, by which a transcript's elements are read and
	// copied.
	registry *block.Registry
}

var (
	_ block.BlockProcessor = InkPageKind{}
	_ block.BlockParent    = InkPageKind{}
	_ block.SteadyAttrs    = InkPageKind{}
	_ block.JobAdmitter    = InkPageKind{}
)

// ErrNoTranscriber is a page asked to be transcribed while nothing can transcribe it: no AI is
// configured, or the kind was given no transcripts.
var ErrNoTranscriber = errors.New("ink: nothing is configured to transcribe a page")

// NewInkPageKind is the processor of kind ink-page, reading each element of a transcript through
// its kind's processor in registry.
func NewInkPageKind(registry *block.Registry) InkPageKind {
	return InkPageKind{FencedDeserializer: block.FencedDeserializer{Kind: KindInkPage}, registry: registry}
}

func (k InkPageKind) Kind() string { return KindInkPage }

// transcribedBy is the kind whose pages are transcribed by transcripts.
func (k InkPageKind) transcribedBy(transcripts *PageTranscripts) InkPageKind {
	k.transcripts = transcripts
	return k
}

// ErrCopiedPage is the job of a copy of a notebook's page asked of the container holding the copy: the
// page is transcribed in its notebook, and only there.
var ErrCopiedPage = errors.New("ink: a copy of a notebook's page is transcribed in its notebook")

// AdmitJob refuses the job of page, held in container: a copy of a notebook's page (Copied) has
// none there, ErrCopiedPage; any other page is refused while nothing can transcribe it,
// ErrNoTranscriber.
func (k InkPageKind) AdmitJob(container string, page domain.SieveBlock) error {
	if k.Copied(container, page) {
		return ErrCopiedPage
	}
	if k.transcripts == nil {
		return ErrNoTranscriber
	}
	return k.transcripts.admit()
}

// transcribes reports whether the kind's pages can be transcribed now: it was given transcripts and
// an AI is configured.
func (k InkPageKind) transcribes() bool {
	return k.transcripts != nil && k.transcripts.admit() == nil
}

// Copied reports whether page, held in container, is a copy of a notebook's page: its origin
// (AttrPageOrigin) names a container other than container. A page naming no origin, or one that does
// not read as an address, is no copy.
func (k InkPageKind) Copied(container string, page domain.SieveBlock) bool {
	origin := strings.TrimSpace(page.StringAttr(AttrPageOrigin))
	if origin == "" {
		return false
	}
	addr, err := domain.ParseAddress(origin)
	return err == nil && addr.Container != container
}

// DescribeJob is the transcription of the page (PageTranscripts.job); none in a kind given no
// transcripts.
func (k InkPageKind) DescribeJob(ctx block.JobContext) *block.ProcessorJob {
	if k.transcripts == nil {
		return nil
	}
	return k.transcripts.job(ctx.JobID, ctx.UUID, *ctx.Block)
}

// InitAttrs is overrides with id pinned.
func (k InkPageKind) InitAttrs(id string, overrides map[string]interface{}) map[string]interface{} {
	attrs := make(map[string]interface{}, len(overrides)+1)
	for key, v := range overrides {
		attrs[key] = v
	}
	attrs["id"] = id
	return attrs
}

// SteadyAttrs are the page's name, origin, strokes, image, drawing, transcript and tags attrs, each empty
// for a page without it, so an error, a transcript or tags a page no longer has are cleared on the client,
// and its status, COMPLETE for a page with none: a page with no status has no job.
func (k InkPageKind) SteadyAttrs() map[string]interface{} {
	return map[string]interface{}{
		"name": "", AttrPageOrigin: "", AttrPageStrokes: "", AttrPageImage: "", AttrPageDrawing: "",
		AttrTranscript: []interface{}{}, AttrTranscriptKey: "", AttrPageTags: []interface{}{}, "status": string(domain.BlockStatusComplete), "error": "",
	}
}

// Place writes on page, a page of notebook, its origin (AttrPageOrigin) and the address of its log
// (AttrPageStrokes).
func (k InkPageKind) Place(page *domain.SieveBlock, notebook string) {
	page.Attrs[AttrPageOrigin] = domain.NewLeafAddress(notebook, page.ID).String()
	page.Attrs[AttrPageStrokes] = domain.NewLeafAddress(notebook, k.LogKey(page.ID)).String()
}

// LogKey is the asset key of the log of the page whose id is page: strokes-{page}.jsonl.
func (k InkPageKind) LogKey(page string) string {
	return pageLogPrefix + page + pageLogSuffix
}

// LogOf is the page whose log is the asset key; false for a key that names no page's log.
func (k InkPageKind) LogOf(key string) (link.ID, bool) {
	if !strings.HasPrefix(key, pageLogPrefix) || !strings.HasSuffix(key, pageLogSuffix) {
		return link.ID{}, false
	}
	page, err := link.ParseID(strings.TrimSuffix(strings.TrimPrefix(key, pageLogPrefix), pageLogSuffix))
	return page, err == nil
}

// The asset key of a page's log is pageLogPrefix, the page's id, then pageLogSuffix.
const (
	pageLogPrefix = "strokes-"
	pageLogSuffix = ".jsonl"
)

// Children are the elements of the page's transcript, in order, each sharing its attrs with the
// page; none when it has no transcript.
func (k InkPageKind) Children(blk *domain.SieveBlock) []*domain.SieveBlock {
	return blk.Elements(AttrTranscript)
}

// MarkdownRepresentation is the page's transcript blocks read as one markdown text
// (block.Registry.Markdown); "" when it has none.
func (k InkPageKind) MarkdownRepresentation(b domain.SieveBlock, uuid string) string {
	children := k.Children(&b)
	transcript := make([]domain.SieveBlock, len(children))
	for i, child := range children {
		transcript[i] = *child
	}
	return k.registry.Markdown(uuid, transcript, nil, nil)
}

// IsSupportedContent offers a paste of a page's own view (sieve/ink-page), and, while something can
// transcribe a page (transcribes), a transform of a smart image's view that names its image (imageOf)
// and may be converted (block.ContentEntries.Convertible), which turns the image into a page made from
// it. Nothing else is offered: a notebook's page is made by its notebook.
func (k InkPageKind) IsSupportedContent(entries []block.ContentEntry) block.SupportedActions {
	for _, e := range entries {
		if e.IsSieveType(k) {
			return block.SupportedActions{Kind: KindInkPage, Actions: []block.Action{block.ActionPaste}}
		}
	}
	if !k.transcribes() || !block.ContentEntries(entries).Convertible() {
		return block.SupportedActions{Kind: KindInkPage}
	}
	for _, e := range entries {
		if _, ok := k.imageOf(e); ok {
			return block.SupportedActions{Kind: KindInkPage, Actions: []block.Action{block.ActionTransform}}
		}
	}
	return block.SupportedActions{Kind: KindInkPage}
}

// Transform is the page a page's own view holds, every attr of it kept but its id, its
// transcript's elements each built as a copy of itself in container uuid
// (block.Registry.CopyChildrenOf); or, for a smart image's view, a page made from its image, its
// image the smart image's src as an absolute address read against uuid, with no transcript and no
// transcript key, PENDING so that its job transcribes it, when the view may be converted. Nil for entries
// holding neither.
func (k InkPageKind) Transform(entries []block.ContentEntry, uuid string, _ string, _ block.Action) map[string]interface{} {
	for _, e := range entries {
		if attrs := e.AsAttrsForNewBlock(k); attrs != nil {
			k.registry.CopyChildrenOf(e, k, attrs, uuid)
			return attrs
		}
	}
	if !block.ContentEntries(entries).Convertible() {
		return nil
	}
	for _, e := range entries {
		src, ok := k.imageOf(e)
		if !ok {
			continue
		}
		addr, err := domain.ResolveAssetReference(src, domain.NewContainerAddress(uuid))
		if err != nil || addr.Container == "" {
			continue
		}
		return map[string]interface{}{AttrPageImage: addr.String(), "status": string(domain.BlockStatusPending)}
	}
	return nil
}

// imageOf is the src of e when e is the view of a smart image (sieve/smart-image) naming one.
func (k InkPageKind) imageOf(e block.ContentEntry) (string, bool) {
	kind, attrs, ok := e.SieveAttrs()
	if !ok || kind != block.KindSmartImage {
		return "", false
	}
	src, _ := attrs["src"].(string)
	src = strings.TrimSpace(src)
	return src, src != ""
}

func (k InkPageKind) OnChange(*domain.SieveBlock) {}
func (k InkPageKind) Mode() block.BlockMode       { return block.BlockModeBlock }

// SearchTags are the tags page is found by (AttrPageTags), which makes a page a block.TagBearer.
func (k InkPageKind) SearchTags(page *domain.SieveBlock) []string {
	switch tags := page.Attrs[AttrPageTags].(type) {
	case []string:
		return tags
	case []interface{}:
		out := make([]string, 0, len(tags))
		for _, tag := range tags {
			if s, ok := tag.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// BuildContext is what the page says of itself to a model, headed by its address in doc: its name
// when it has one; its tags (SearchTags) when it has any; for a copy of a notebook's page (Copied), its origin, the page's address in its
// notebook, and that notebook's address, so a model can read the page where it lives and the pages
// beside it; its image, when it has one, as `image: { path: …, uri: … }`, the path being the
// image's asset key and given only when the image is doc's own, as a run executes in doc's
// container; the state of its transcript in words (TranscriptState); and then its transcript, each
// element as its kind reads it (block.Registry.ElementContexts), their tags kept. Where the page is
// held, and what its place there is, are not the page's to say.
func (k InkPageKind) BuildContext(blk domain.SieveBlock, doc block.ContainerView, _ map[string]bool) block.AIContext {
	var sb strings.Builder
	if name := strings.TrimSpace(blk.StringAttr("name")); name != "" {
		fmt.Fprintf(&sb, "name: %s\n", name)
	}
	if tags := k.SearchTags(&blk); len(tags) > 0 {
		fmt.Fprintf(&sb, "tags: %s\n", strings.Join(tags, ", "))
	}
	if k.Copied(doc.Container(), blk) {
		if origin, err := domain.ParseAddress(strings.TrimSpace(blk.StringAttr(AttrPageOrigin))); err == nil {
			fmt.Fprintf(&sb, "origin: %s\nnotebook: %s\n", origin, domain.NewContainerAddress(origin.Container))
		}
	}
	if image := strings.TrimSpace(blk.StringAttr(AttrPageImage)); image != "" {
		addr, err := domain.ResolveAssetReference(image, domain.NewContainerAddress(doc.Container()))
		if err == nil && addr.Container != "" {
			sb.WriteString("image: {\n")
			if addr.Container == doc.Container() {
				fmt.Fprintf(&sb, "  path: %s\n", addr.Leaf)
			}
			fmt.Fprintf(&sb, "  uri: %s\n}\n", addr)
		}
	}
	if state := k.TranscriptState(&blk); state != "" {
		fmt.Fprintf(&sb, "%s\n", state)
	}
	transcript := block.MergeContexts(k.registry.ElementContexts(k.Children(&blk), doc))
	if transcript.Content != "" {
		if sb.Len() > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(transcript.Content)
	}
	if sb.Len() == 0 && len(transcript.Tags) == 0 {
		return block.AIContext{}
	}
	ctx := doc.NodeContext(blk.ID, strings.TrimRight(sb.String(), "\n"))
	ctx.Tags = transcript.Tags
	return ctx
}

// TranscriptState is what is to be said of page's transcript, in words, from the page alone: that
// it is out of date while the page waits to be transcribed again holding one, or that the page has
// not been transcribed while it holds none, each saying where the page as written is when the page
// has an image; "" for a page whose transcript is current.
func (k InkPageKind) TranscriptState(page *domain.SieveBlock) string {
	held := k.Transcribed(page) || len(k.Children(page)) > 0
	state := ""
	switch {
	case held && k.Status(page) == domain.BlockStatusPending:
		state = "Its transcript is out of date"
	case !held:
		state = "Not transcribed yet"
	default:
		return ""
	}
	if strings.TrimSpace(page.StringAttr(AttrPageImage)) == "" {
		return state + "."
	}
	return state + ": the page as written is the image in its assets."
}

// Transcribed reports whether page has a transcript, one with nothing in it included: a page
// nothing could be read from is transcribed, and is not asked about again until it changes.
func (k InkPageKind) Transcribed(page *domain.SieveBlock) bool {
	return page.StringAttr(AttrTranscriptKey) != ""
}

// Status is the status of page's job; COMPLETE for a page with none.
func (k InkPageKind) Status(page *domain.SieveBlock) domain.BlockStatus {
	if status := page.Status(); status != "" {
		return status
	}
	return domain.BlockStatusComplete
}

// Due reports whether page waits to be transcribed: PENDING, or never transcribed and with no job.
func (k InkPageKind) Due(page *domain.SieveBlock) bool {
	switch k.Status(page) {
	case domain.BlockStatusPending:
		return true
	case domain.BlockStatusComplete:
		return !k.Transcribed(page)
	}
	return false
}

// MarkDue sets page, written on, due to be transcribed again when its job has ended: PENDING when
// it has a transcript, which it keeps, and otherwise with no job; with no error either way. A page
// waiting or being transcribed is left as it is.
func (k InkPageKind) MarkDue(page *domain.SieveBlock) {
	if !k.Status(page).Settled() {
		return
	}
	delete(page.Attrs, "error")
	if !k.Transcribed(page) {
		delete(page.Attrs, "status")
		return
	}
	page.Attrs["status"] = string(domain.BlockStatusPending)
}
