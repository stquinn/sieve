package block

import (
	"testing"

	"sieve/sieve/domain"
)

// fakeProc is a minimal block-mode processor for tests that only need a kind
// registered for the parse gate (the parser/codec treats a fenced kind as a
// structured block only if a block-mode processor is registered for it). It
// serializes through the shared fenced machinery, so round-trips are real.
type fakeProc struct {
	FencedSerializer
	FencedDeserializer
}

func newFakeProc(kind string) *fakeProc {
	return &fakeProc{FencedDeserializer: FencedDeserializer{Kind: kind}}
}

func (p fakeProc) Kind() string { return p.FencedDeserializer.Kind }
func (fakeProc) InitAttrs(id string, o map[string]interface{}) map[string]interface{} {
	if o == nil {
		o = map[string]interface{}{}
	}
	o["id"] = id
	return o
}
func (fakeProc) IsSupportedContent([]ContentEntry) SupportedActions              { return SupportedActions{} }
func (fakeProc) Transform([]ContentEntry, string, string, Action) map[string]any { return nil }
func (fakeProc) DescribeJob(JobContext) *ProcessorJob                            { return nil }
func (fakeProc) OnChange(*domain.SieveBlock)                                     {}
func (fakeProc) Mode() BlockMode                                                 { return BlockModeBlock }
func (fakeProc) BuildContext(domain.SieveBlock, ContainerView, map[string]bool) AIContext {
	return AIContext{}
}
func (fakeProc) MarkdownRepresentation(domain.SieveBlock, string) string { return "" }

// fakePageProc is a fake of the page kind a notebook holds, registered under
// domain.PageKind: a parent of the elements under its transcript, which the
// client is always told its name, transcript and transcript status and error of.
type fakePageProc struct{ fakeProc }

func (fakePageProc) Children(blk *domain.SieveBlock) []*domain.SieveBlock {
	return blk.Elements(fakePageTranscript)
}

func (fakePageProc) SteadyAttrs() map[string]interface{} {
	return map[string]interface{}{"name": "", fakePageTranscript: []interface{}{}, "transcript_status": "", "transcript_error": ""}
}

// fakePageTranscript is the attr a fakePageProc page holds its elements under.
const fakePageTranscript = "transcript"

// registerPageKind installs fakePageProc under domain.PageKind, and a fakeTextProc
// under fakePageText for what a transcript holds, for one test.
func registerPageKind(t *testing.T) {
	t.Helper()
	RegisterProcessor(&fakePageProc{fakeProc{FencedDeserializer: FencedDeserializer{Kind: domain.PageKind}}})
	RegisterProcessor(&fakeTextProc{fakeProc{FencedDeserializer: FencedDeserializer{Kind: fakePageText}}})
	t.Cleanup(func() {
		UnregisterProcessor(domain.PageKind)
		UnregisterProcessor(fakePageText)
	})
}

// fakePageText is the kind of a text element a fakePageProc page's transcript holds.
const fakePageText = "fk-page-text"
