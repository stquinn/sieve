package ink

import (
	"errors"
	"fmt"
	"strings"

	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
)

// KindInkPage is the block kind of one page of a Digital Note: an entry of its note.pages.
const KindInkPage = "ink-page"

// The attrs of a page that Sieve works out from the page rather than reads from the log. The
// replica carries them across every rebuild of the note's attrs for a page it still holds.
const (
	// AttrPageImage is the absolute address of the page's image.
	AttrPageImage = "image"
	// AttrTranscript is the page's transcript, its elements in the page's order.
	AttrTranscript = "transcript"
	// AttrTranscriptKey is the page key the transcript is of. A page that has it has been transcribed,
	// whether or not anything was found on it (InkPageKind.Transcribed).
	AttrTranscriptKey = "transcript_key"
	// AttrTranscriptStatus is a TranscriptStatus: ready, stale, running or failed; absent for a page
	// never transcribed.
	AttrTranscriptStatus = "transcript_status"
	// AttrTranscriptError is what went wrong the last time the page was transcribed.
	AttrTranscriptError = "transcript_error"
)

// pageDerivedAttrs are the attrs a rebuild of a page keeps from the page as stored.
var pageDerivedAttrs = [...]string{AttrPageImage, AttrTranscript, AttrTranscriptKey, AttrTranscriptStatus, AttrTranscriptError}

// InkPageKind is the BlockProcessor of kind ink-page: a page of a Digital Note, held only inside
// one, whose children are the elements of its transcript. It reads nothing from disk, is never
// built from pasted content, runs no job, and neither bears nor updates text of its own: its text
// is its transcript's, which nobody edits.
type InkPageKind struct {
	block.FencedSerializer
	block.FencedDeserializer
	// transcripts runs a page's transcript again; nil in a kind that runs none.
	transcripts *PageTranscripts
}

var (
	_ block.BlockProcessor = InkPageKind{}
	_ block.BlockParent    = InkPageKind{}
	_ block.SteadyAttrs    = InkPageKind{}
	_ block.OwnJobRunner   = InkPageKind{}
)

// ErrNoTranscriber is a page asked to be transcribed while nothing can transcribe it: no AI is
// configured, or the kind was given no transcripts.
var ErrNoTranscriber = errors.New("ink: nothing is configured to transcribe a page")

// NewInkPageKind is the processor of kind ink-page.
func NewInkPageKind() InkPageKind {
	return InkPageKind{FencedDeserializer: block.FencedDeserializer{Kind: KindInkPage}}
}

func (k InkPageKind) Kind() string { return KindInkPage }

// TranscribedBy is the kind whose pages are transcribed again by transcripts when asked.
func (k InkPageKind) TranscribedBy(transcripts *PageTranscripts) InkPageKind {
	k.transcripts = transcripts
	return k
}

// RetryOwnJob transcribes page blk of the Digital Note in container uuid again
// (PageTranscripts.Transcribe). While nothing can transcribe it, it is ErrNoTranscriber and
// nothing is stored on the page.
func (k InkPageKind) RetryOwnJob(uuid string, blk domain.SieveBlock) error {
	if k.transcripts == nil {
		return ErrNoTranscriber
	}
	page, err := link.ParseID(blk.ID)
	if err != nil {
		return fmt.Errorf("%w: %s is no page id", ErrNoSuchPage, blk.ID)
	}
	st, err := k.transcripts.Transcribe(uuid, page)
	if err != nil {
		return err
	}
	if !st.Available {
		return ErrNoTranscriber
	}
	return nil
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
// a status, error or transcript a page no longer has is cleared on the client.
func (k InkPageKind) SteadyAttrs() map[string]interface{} {
	return map[string]interface{}{
		"name": "", AttrPageImage: "", AttrTranscript: []interface{}{}, AttrTranscriptKey: "",
		AttrTranscriptStatus: "", AttrTranscriptError: "",
	}
}

// Children are the elements of the page's transcript, in order, each sharing its attrs with the
// page; none when it has no transcript.
func (k InkPageKind) Children(blk *domain.SieveBlock) []*domain.SieveBlock {
	return blk.Elements(AttrTranscript)
}

// MarkdownRepresentation is the markdown of the page's transcript blocks, in order; "" when it
// has none.
func (k InkPageKind) MarkdownRepresentation(b domain.SieveBlock, uuid string) string {
	return k.markdownOf(k.Children(&b), uuid)
}

// markdownOf is the markdown of blocks, each as its kind renders it, blank ones left out.
func (k InkPageKind) markdownOf(blocks []*domain.SieveBlock, uuid string) string {
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		processor := block.GetProcessor(b.Kind)
		if processor == nil {
			continue
		}
		if md := strings.TrimSpace(processor.MarkdownRepresentation(*b, uuid)); md != "" {
			parts = append(parts, md)
		}
	}
	return strings.Join(parts, "\n\n")
}

func (k InkPageKind) IsSupportedContent([]block.ContentEntry) block.SupportedActions {
	return block.SupportedActions{Kind: KindInkPage}
}

func (k InkPageKind) Transform([]block.ContentEntry, string, string, block.Action) map[string]interface{} {
	return nil
}

func (k InkPageKind) DescribeJob(block.JobContext) *block.ProcessorJob { return nil }
func (k InkPageKind) OnChange(*domain.SieveBlock)                      {}
func (k InkPageKind) Mode() block.BlockMode                            { return block.BlockModeBlock }

func (k InkPageKind) BuildContext(domain.SieveBlock, block.ContainerView, map[string]bool) block.AIContext {
	return block.AIContext{}
}

// Transcribed reports whether page has a transcript, one with nothing in it included: a page
// nothing could be read from is transcribed, and is not asked about again until it changes.
func (k InkPageKind) Transcribed(page *domain.SieveBlock) bool {
	return page.StringAttr(AttrTranscriptKey) != ""
}

// MarkDue sets page due to be transcribed again when its transcript is ready or failed: stale when
// it has a transcript, otherwise with no status, and with no error either way. A page that is stale,
// running or has no status is left as it is.
func (k InkPageKind) MarkDue(page *domain.SieveBlock) {
	switch TranscriptStatus(page.StringAttr(AttrTranscriptStatus)) {
	case TranscriptReady, TranscriptFailed:
	default:
		return
	}
	delete(page.Attrs, AttrTranscriptError)
	if !k.Transcribed(page) {
		delete(page.Attrs, AttrTranscriptStatus)
		return
	}
	page.Attrs[AttrTranscriptStatus] = string(TranscriptStale)
}
