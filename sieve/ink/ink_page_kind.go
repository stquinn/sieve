package ink

import (
	"errors"

	"sieve/sieve/block"
	"sieve/sieve/domain"
)

// KindInkPage is the block kind of one page of a Digital Note: an entry of its content file's pages.
const KindInkPage = domain.PageKind

// The attrs of a page that Sieve works out from the page rather than reads from the log. The
// replica carries them, and the page's job status (pageDerivedAttrs), across every rebuild of the
// note's attrs for a page it still holds.
const (
	// AttrPageImage is the absolute address of the page's image.
	AttrPageImage = "image"
	// AttrTranscript is the page's transcript, its elements in the page's order.
	AttrTranscript = "transcript"
	// AttrTranscriptKey is the page key the transcript is of. A page that has it has been transcribed,
	// whether or not anything was found on it (InkPageKind.Transcribed).
	AttrTranscriptKey = "transcript_key"
)

// pageDerivedAttrs are the attrs a rebuild of a page keeps from the page as stored: what Sieve
// worked out, and the status of the page's job with its error and stamp.
var pageDerivedAttrs = [...]string{AttrPageImage, AttrTranscript, AttrTranscriptKey, "status", "error", "createdAt"}

// InkPageKind is the BlockProcessor of kind ink-page: a page of a Digital Note, held only inside
// one, whose children are the elements of its transcript. It reads nothing from disk, is never
// built from pasted content, and neither bears nor updates text of its own: its text is its
// transcript's, which nobody edits.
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

// NewInkPageKind is the processor of kind ink-page.
func NewInkPageKind() InkPageKind {
	return InkPageKind{FencedDeserializer: block.FencedDeserializer{Kind: KindInkPage}}
}

func (k InkPageKind) Kind() string { return KindInkPage }

// TranscribedBy is the kind whose pages are transcribed by transcripts.
func (k InkPageKind) TranscribedBy(transcripts *PageTranscripts) InkPageKind {
	k.transcripts = transcripts
	return k
}

// AdmitJob refuses to transcribe a page while nothing can: it is ErrNoTranscriber.
func (k InkPageKind) AdmitJob(domain.SieveBlock) error {
	if k.transcripts == nil {
		return ErrNoTranscriber
	}
	return k.transcripts.admit()
}

// DescribeJob is the transcription of the page (PageTranscripts.job); none in a kind given no
// transcripts.
func (k InkPageKind) DescribeJob(ctx block.JobContext) *block.ProcessorJob {
	if k.transcripts == nil {
		return nil
	}
	return k.transcripts.job(ctx.UUID, *ctx.Block)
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

// SteadyAttrs are the page's name, image and transcript attrs, each empty for a page without it, so
// an error or transcript a page no longer has is cleared on the client, and its status, COMPLETE for
// a page with none: a page with no status has no job.
func (k InkPageKind) SteadyAttrs() map[string]interface{} {
	return map[string]interface{}{
		"name": "", AttrPageImage: "", AttrTranscript: []interface{}{}, AttrTranscriptKey: "",
		"status": block.BlockStatusComplete, "error": "",
	}
}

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
	return block.GlobalRegistry().Markdown(uuid, transcript, nil, nil)
}

func (k InkPageKind) IsSupportedContent([]block.ContentEntry) block.SupportedActions {
	return block.SupportedActions{Kind: KindInkPage}
}

func (k InkPageKind) Transform([]block.ContentEntry, string, string, block.Action) map[string]interface{} {
	return nil
}

func (k InkPageKind) OnChange(*domain.SieveBlock) {}
func (k InkPageKind) Mode() block.BlockMode       { return block.BlockModeBlock }

func (k InkPageKind) BuildContext(domain.SieveBlock, block.ContainerView, map[string]bool) block.AIContext {
	return block.AIContext{}
}

// Transcribed reports whether page has a transcript, one with nothing in it included: a page
// nothing could be read from is transcribed, and is not asked about again until it changes.
func (k InkPageKind) Transcribed(page *domain.SieveBlock) bool {
	return page.StringAttr(AttrTranscriptKey) != ""
}

// Status is the status of page's job; COMPLETE for a page with none.
func (k InkPageKind) Status(page *domain.SieveBlock) string {
	if status := page.Status(); status != "" {
		return status
	}
	return block.BlockStatusComplete
}

// Due reports whether page waits to be transcribed: PENDING, or never transcribed and with no job.
func (k InkPageKind) Due(page *domain.SieveBlock) bool {
	switch k.Status(page) {
	case block.BlockStatusPending:
		return true
	case block.BlockStatusComplete:
		return !k.Transcribed(page)
	}
	return false
}

// MarkDue sets page, written on, due to be transcribed again when its job has ended: PENDING when
// it has a transcript, which it keeps, and otherwise with no job; with no error either way. A page
// waiting or being transcribed is left as it is.
func (k InkPageKind) MarkDue(page *domain.SieveBlock) {
	switch k.Status(page) {
	case block.BlockStatusComplete, block.BlockStatusError, block.BlockStatusTimeout:
	default:
		return
	}
	delete(page.Attrs, "error")
	if !k.Transcribed(page) {
		delete(page.Attrs, "status")
		return
	}
	page.Attrs["status"] = block.BlockStatusPending
}
