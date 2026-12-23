package editor

import (
	"encoding/json"
	"errors"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"strings"
	"sync/atomic"
	"testing"
)

// testMarkdownProcessor returns a fixed MarkdownRepresentation so we can
// assert the promote-to-prose transform without depending on any real processor.
type testMarkdownProcessor struct {
	md string
	block.FencedSerializer
	block.FencedDeserializer
}

func (p *testMarkdownProcessor) Kind() string { return p.FencedDeserializer.Kind }
func (p *testMarkdownProcessor) InitAttrs(id string, _ map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"id": id}
}
func (p *testMarkdownProcessor) IsSupportedContent(_ []block.ContentEntry) block.SupportedActions {
	return block.SupportedActions{}
}
func (p *testMarkdownProcessor) Transform(_ []block.ContentEntry, _, _ string, action block.Action) map[string]interface{} {
	return nil
}
func (p *testMarkdownProcessor) DescribeJob(_ block.JobContext) *block.ProcessorJob {
	return nil
}
func (p *testMarkdownProcessor) OnChange(_ *domain.SieveBlock) {}
func (p *testMarkdownProcessor) Mode() block.BlockMode         { return block.BlockModeBlock }
func (p *testMarkdownProcessor) BuildContext(_ domain.SieveBlock, _ block.ContainerView, _ map[string]bool) block.AIContext {
	return block.AIContext{}
}
func (p *testMarkdownProcessor) MarkdownRepresentation(_ domain.SieveBlock, _ string) string {
	return p.md
}

// TestEditorService_TransformToProse verifies that transforming a block to prose via the
// affordance path (CreateBlockFromEntries + ActionTransform) is equivalent to the
// retired PromoteBlock bespoke path: the block's MarkdownRepresentation is inserted
// as a PROSE block carrying the block's id (via the canonical <!--s:ID-->…<!--/s:ID-->
// prose markers), so AI ref chains keep resolving.
func TestEditorService_TransformToProse(t *testing.T) {
	reg := newTestRegistry(&testMarkdownProcessor{md: "promoted content", FencedDeserializer: block.FencedDeserializer{Kind: "test-md"}})

	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("Before\n\n```test-md\nid: 0190a1b2-c3d4-7e5f-8a9b-00000000001b\n```\n\nAfter"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	_ = es.Open(uuid)
	es.UpdateMarkdown(uuid, "Before\n\n```test-md\nid: 0190a1b2-c3d4-7e5f-8a9b-00000000001b\n```\n\nAfter")

	// Replicate the retired PromoteBlock body: snapshot the block, build the
	// sieve/<kind> content entry, and ask CreateBlockFromEntries to transform it.
	src, found := es.shadowFor(uuid).SnapshotBlock("0190a1b2-c3d4-7e5f-8a9b-00000000001b")
	if !found {
		t.Fatalf("block 0190a1b2-c3d4-7e5f-8a9b-00000000001b not found in shadow")
	}
	attrsJSON, err := json.Marshal(src.Attrs)
	if err != nil {
		t.Fatalf("marshal attrs: %v", err)
	}
	entries := []block.ContentEntry{{MIMEType: "sieve/" + src.Kind, Content: string(attrsJSON)}}
	if _, err := es.Extract(uuid, "prose", entries, block.ActionTransform, "0190a1b2-c3d4-7e5f-8a9b-00000000001b"); err != nil {
		t.Fatalf("transform-to-prose: %v", err)
	}
	_ = es.Flush(uuid)

	saved, err := ds.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("LoadByUUID: %v", err)
	}
	body := string(saved.Body())

	if strings.Contains(body, "[!block") {
		t.Errorf("retired anchor must not appear in saved markdown, got:\n%s", body)
	}
	// Promoted content is a prose block carrying the original id via prose markers.
	if !strings.Contains(body, `<!--s:0190a1b2-c3d4-7e5f-8a9b-00000000001b-->`) || !strings.Contains(body, `<!--/s:0190a1b2-c3d4-7e5f-8a9b-00000000001b-->`) {
		t.Errorf("expected prose markers carrying id 0190a1b2-c3d4-7e5f-8a9b-00000000001b, got:\n%s", body)
	}
	if !strings.Contains(body, "promoted content") {
		t.Errorf("expected promoted content in saved markdown, got:\n%s", body)
	}
	if strings.Contains(body, "```test-md") {
		t.Errorf("expected original fence to be gone, got:\n%s", body)
	}
	if !strings.Contains(body, "Before") || !strings.Contains(body, "After") {
		t.Errorf("expected surrounding prose to be preserved, got:\n%s", body)
	}

	// End-to-end: reopening parses the promoted region back as an id-bearing prose
	// block, so AI ref chains pointing at 0190a1b2-c3d4-7e5f-8a9b-00000000001b still resolve.
	blocks, err := block.NewDocumentCodec(reg).Deserialize(body)
	if err != nil {
		t.Fatalf("Deserialize saved body: %v", err)
	}
	var found2 bool
	for _, b := range blocks {
		if b.ID == "0190a1b2-c3d4-7e5f-8a9b-00000000001b" {
			found2 = true
			if b.Kind != block.KindProse {
				t.Errorf("promoted block kind = %q, want prose", b.Kind)
			}
			if !strings.Contains(b.Content(), "promoted content") {
				t.Errorf("promoted prose content = %q, want to contain 'promoted content'", b.Content())
			}
		}
	}
	if !found2 {
		t.Errorf("no block with preserved id 0190a1b2-c3d4-7e5f-8a9b-00000000001b after reopen:\n%#v", blocks)
	}
}

// transformTarget is a kind a block of any kind is offered a transform into, made COMPLETE with
// the attr turned, so that it runs no job of its own.
type transformTarget struct {
	testRunJobProcessor
}

func (p *transformTarget) InitAttrs(id string, overrides map[string]interface{}) map[string]interface{} {
	attrs := map[string]interface{}{"id": id, "status": string(domain.BlockStatusComplete)}
	for k, v := range overrides {
		attrs[k] = v
	}
	return attrs
}
func (p *transformTarget) IsSupportedContent([]block.ContentEntry) block.SupportedActions {
	return block.SupportedActions{Kind: p.Kind(), Actions: []block.Action{block.ActionTransform}}
}
func (p *transformTarget) Transform([]block.ContentEntry, string, string, block.Action) map[string]interface{} {
	return map[string]interface{}{"turned": "yes"}
}

// A block turned into another kind in place while its job runs keeps its id and its place, and the
// job's result, success or failure, lands on nothing: the block after the transform keeps what the
// transform made, and the job's Settled is not run.
func TestEditorService_AJobClaimedBeforeATransformLandsOnNothing(t *testing.T) {
	reg := newTestRegistry()
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"the job succeeds", nil},
		{"the job fails", errors.New("the model failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			var settled atomic.Bool
			reg.Register(&testRunJobProcessor{
				FencedDeserializer: block.FencedDeserializer{Kind: "mock-src"},
				describe: func(block.JobContext) *block.ProcessorJob {
					return &block.ProcessorJob{
						Job: services.NewJob("job", func() (any, error) {
							close(started)
							<-release
							return nil, tc.err
						}),
						Apply: func(_ any, blk *domain.SieveBlock) {
							blk.Attrs["summary"], blk.Attrs["status"] = "described", string(domain.BlockStatusComplete)
						},
						Settled: func() { settled.Store(true) },
					}
				},
			})
			reg.Register(&transformTarget{testRunJobProcessor{FencedDeserializer: block.FencedDeserializer{Kind: "mock-dst"}}})

			ds, st := newTestDocumentService(t, reg)
			es := newTestEditor(t, reg, ds, st, 0)
			doc := newBuffer(t, ds)
			doc.SetBody([]byte("Before"))
			doc, _ = ds.Save(doc)
			uuid := doc.UUID()
			if err := es.Open(uuid); err != nil {
				t.Fatal(err)
			}
			id, _, err := created(es, uuid, "mock-src", nil)
			if err != nil {
				t.Fatal(err)
			}
			<-started
			entries := []block.ContentEntry{{MIMEType: "sieve/mock-src", Content: `{}`}}
			if _, err := es.Extract(uuid, "mock-dst", entries, block.ActionTransform, id); err != nil {
				t.Fatal(err)
			}
			close(release)
			es.WaitForJobs()

			got, ok := es.shadowFor(uuid).SnapshotBlock(id)
			if !ok || got.Kind != "mock-dst" || got.StringAttr("turned") != "yes" || got.Status() != domain.BlockStatusComplete ||
				got.StringAttr("summary") != "" || got.StringAttr("error") != "" {
				t.Errorf("the block after the transform is %+v", got)
			}
			if settled.Load() {
				t.Error("the job's Settled ran for a result that landed on nothing")
			}
		})
	}
}
