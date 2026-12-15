package processors

import (
	"context"
	"reflect"
	"testing"

	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store/filestore"
)

type stubWebClipRunner struct {
	ret string
	err error
}

func (s stubWebClipRunner) Run(_ ai.Run, _ ai.ResponseNote) (string, error) {
	return s.ret, s.err
}

func TestWebClipProcessor_RunJob_stampsPageAttr(t *testing.T) {
	root := t.TempDir()
	fs, err := filestore.NewFileStore(root, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	ds, err := services.NewDocumentService(fs, block.NewDocumentCodec(block.GlobalRegistry()))
	if err != nil {
		t.Fatalf("NewDocumentService: %v", err)
	}
	state, err := services.NewStateService(fs, "", nil, nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	prompts, err := ai.NewPromptService(fs)
	if err != nil {
		t.Fatalf("NewPromptService: %v", err)
	}
	aiSvc := ai.NewAIService(state, prompts, ds, nil, root)

	made, err := ds.New(domain.KindBuffer)
	if err != nil {
		t.Fatal(err)
	}
	doc := made.(domain.Document)
	doc, err = ds.Save(doc)
	if err != nil {
		t.Fatalf("Save doc: %v", err)
	}
	uuid := doc.UUID()
	sourceURL := "https://example.com/suzuka"

	assets := services.NewAssetService(fs, "")
	p := NewWebClipBlockProcessor(block.BlockServices{AI: aiSvc, Documents: ds, Assets: assets, State: state})
	runJob := func(t *testing.T, id, source string) (*domain.SieveBlock, error) {
		t.Helper()
		attrs := p.InitAttrs(id, map[string]interface{}{"source": source, "mode": "summarise"})
		if attrs["page"] != "" {
			t.Errorf("InitAttrs page = %v, want empty string", attrs["page"])
		}
		blk := &domain.SieveBlock{ID: id, Kind: "web-clip", Attrs: attrs}
		job := p.DescribeJob(block.JobContext{Ctx: context.Background(), UUID: uuid, Block: blk})
		res, werr := job.Work()
		if werr != nil {
			return blk, werr
		}
		job.Apply(res, blk)
		return blk, nil
	}
	aiSvc.SetRunner(stubWebClipRunner{ret: "# Suzuka Schedule\n\nGates open at 08:00."})

	t.Run("leaves page empty when no page asset exists", func(t *testing.T) {
		blk, err := runJob(t, "wc-0", sourceURL)
		if err != nil {
			t.Fatalf("Work error: %v", err)
		}
		if blk.Attrs["page"] != "" {
			t.Errorf("page = %v, want empty", blk.Attrs["page"])
		}
	})

	t.Run("stamps page attr when page asset exists", func(t *testing.T) {
		key := assets.PageAssetKey(sourceURL)
		if _, err := assets.Save(uuid, key, []byte("<!doctype html><html><head><title>Suzuka Schedule</title></head><body><p>Gates open at 08:00.</p></body></html>")); err != nil {
			t.Fatalf("SaveAsset: %v", err)
		}
		blk, err := runJob(t, "wc-1", sourceURL)
		if err != nil {
			t.Fatalf("Work error: %v", err)
		}
		if blk.Attrs["status"] != block.BlockStatusComplete {
			t.Errorf("status = %v, want COMPLETE", blk.Attrs["status"])
		}
		wantPage := "sieve://" + uuid + "/" + key
		if blk.Attrs["page"] != wantPage {
			t.Errorf("page = %v, want %q", blk.Attrs["page"], wantPage)
		}
		if blk.Attrs["title"] != "Suzuka Schedule" {
			t.Errorf("title = %v, want Suzuka Schedule", blk.Attrs["title"])
		}
	})
}

// What a clip's reader sees is what it bears: the title, then the content with
// its markdown read past. It accepts no edits.
func TestWebClipProcessor_BearsItsTitleAndContentReadOnly(t *testing.T) {
	resetRegistry()
	t.Cleanup(resetRegistry)
	p := NewWebClipBlockProcessor(block.BlockServices{})
	block.RegisterProcessor(p)

	blk := domain.SieveBlock{Kind: p.Kind(), Attrs: map[string]interface{}{
		"status": block.BlockStatusComplete, "source": "https://example.com/ledger", "title": " *Ledgers* ", "content": "## Posting\n\na **bold** transaction\n",
	}}
	want := []domain.TextSegment{
		{Locator: WebClipSourceLocator, Text: "https://example.com/ledger", Class: domain.TextClassKey},
		{Locator: WebClipTitleLocator, Text: "Ledgers", Class: domain.TextClassLabel},
		{Locator: WebClipContentLocator, Text: "Posting\na bold transaction", Class: domain.TextClassProse},
	}
	if got := p.NormalisedText(&blk); !reflect.DeepEqual(got, want) {
		t.Errorf("segments = %#v, want %#v", got, want)
	}
	blk.Attrs["status"] = block.BlockStatusPending
	if got := p.NormalisedText(&blk); !reflect.DeepEqual(got, want[1:]) {
		t.Errorf("a pending clip shows no address: segments = %#v, want %#v", got, want[1:])
	}
	if _, ok := block.TextUpdaterFor(p.Kind()); ok {
		t.Error("a web clip must not be a TextUpdater: it records what a page said")
	}
}
