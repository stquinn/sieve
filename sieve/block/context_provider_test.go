package block

import (
	"fmt"
	"testing"

	"sieve/sieve/domain"
)

type mockContextProcessor struct {
	FencedSerializer
	FencedDeserializer
	returnVal string
	buildFn   func(domain.SieveBlock) string
}

func (m *mockContextProcessor) Kind() string { return m.FencedDeserializer.Kind }

func (m *mockContextProcessor) BuildContext(block domain.SieveBlock, doc ContainerView, seen map[string]bool) AIContext {
	if m.buildFn != nil {
		return AIContext{Content: m.buildFn(block)}
	}
	return AIContext{Content: m.returnVal}
}
func (m *mockContextProcessor) MarkdownRepresentation(_ domain.SieveBlock, _ string) string {
	return ""
}
func (m *mockContextProcessor) InitAttrs(id string, overrides map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"id": id}
}
func (m *mockContextProcessor) IsSupportedContent(entries []ContentEntry) SupportedActions {
	return SupportedActions{}
}
func (m *mockContextProcessor) Transform(entries []ContentEntry, uuid, blockID string, action Action) map[string]interface{} {
	return nil
}
func (m *mockContextProcessor) DescribeJob(_ JobContext) *ProcessorJob { return nil }
func (m *mockContextProcessor) OnChange(_ *domain.SieveBlock)          {}
func (m *mockContextProcessor) Mode() BlockMode                        { return BlockModeBlock }

// A whole-document reference resolved in a container with no whole to give, a
// chat or a notebook, contributes nothing: merged with what a block of the same
// container contributes, it leaves that context as it was.
func TestBuildContextForID_WholeOfAChatOrNotebookAddsNothing(t *testing.T) {
	reg := newTestRegistry(&mockContextProcessor{FencedDeserializer: FencedDeserializer{Kind: "test-whole-kind"}, returnVal: "from-block"})
	const container = "0195f3a0-0000-7000-8000-000000000002"
	held := []domain.SieveBlock{{ID: "b1", Kind: "test-whole-kind", Attrs: map[string]interface{}{}}}

	for _, view := range []ContainerView{
		ChatView{ContainerAddressing: ContainerAddressing{UUID: container}, Exchanges: held, registry: reg},
		NotebookView{ContainerAddressing: ContainerAddressing{UUID: container}, Pages: held, registry: reg},
	} {
		whole := reg.BuildContextForID(WholeDocumentRef, view, map[string]bool{}, nil)
		if !whole.IsEmpty() || whole.Speaks() {
			t.Errorf("%T: the whole contributed %q", view, whole.String())
		}
		own := reg.BuildContextForID("b1", view, map[string]bool{}, nil)
		if got, want := MergeContexts([]AIContext{whole, own}).String(), own.String(); got != want {
			t.Errorf("%T: merged %q, want the block's own %q", view, got, want)
		}
	}
}

// A child is found by its id in every container's view, as a top-level block
// is, and its context is the child's own. An id the
// container holds nowhere is not found and gives no context. A chat's batch is
// of exchanges alone: a child is no exchange.
func TestBuildContextForID_AChildIsFoundInEveryView(t *testing.T) {
	reg := newTestRegistry(newFakeParentProc("fk-parent"), &mockContextProcessor{FencedDeserializer: FencedDeserializer{Kind: "test-child-kind"},
		buildFn: func(b domain.SieveBlock) string { return "child says " + b.StringAttr("words") }})
	const (
		container = "0195f3a0-0000-7000-8000-000000000003"
		childID   = "0195f3a0-0000-7000-8000-0000000000c1"
		nowhere   = "0195f3a0-0000-7000-8000-0000000000c2"
	)
	held := func() []domain.SieveBlock {
		return []domain.SieveBlock{parentBlock("fk-parent",
			element("test-child-kind", map[string]interface{}{"id": childID, "words": "hello"}))}
	}

	for _, view := range []ContainerView{
		DocView{ContainerAddressing: ContainerAddressing{UUID: container}, Blocks: held(), registry: reg},
		NewChatView(container, held(), reg),
		NewNotebookView(container, "", "", held(), reg),
	} {
		t.Run(fmt.Sprintf("%T", view), func(t *testing.T) {
			if b, ok := view.Block(childID); !ok || b.ID != childID || b.StringAttr("words") != "hello" {
				t.Errorf("Block(child) = %+v, %v", b, ok)
			}
			ctx := reg.BuildContextForID(childID, view, map[string]bool{}, nil)
			if ctx.Content != "child says hello" || ctx.Kind != "test-child-kind" {
				t.Errorf("context = %+v, want the child's own", ctx)
			}
			if _, ok := view.Block(nowhere); ok {
				t.Error("an id held nowhere was found")
			}
			if ctx := reg.BuildContextForID(nowhere, view, map[string]bool{}, nil); !ctx.IsEmpty() {
				t.Errorf("an id held nowhere gave %+v", ctx)
			}
			if batch := view.Batch(childID); len(batch) > 1 {
				t.Errorf("Batch(child) = %v", batch)
			}
		})
	}
	if batch := NewChatView(container, held(), reg).Batch(childID); batch != nil {
		t.Errorf("a chat batched a child: %v", batch)
	}
}
