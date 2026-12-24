package editor

import (
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
)

// ExportAs renders the open document in the format named, "" being markdown,
// with every block but an ai-block: a question and its answer are conversation,
// not the document. An unknown format, and a document that is not open, are
// refused.
func TestEditorService_ExportAs_LeavesOutAIBlocks(t *testing.T) {
	reg := newTestRegistry(processors.NewCodeBlockProcessor(block.BlockServices{}))
	reg.Register(processors.NewAIBlockProcessor(block.BlockServices{}, reg))
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("prose stays\n\n```code\nid: 0190a1b2-c3d4-7e5f-8a9b-000000000019\nlanguage: go\nsource: x := 1\nstatus: COMPLETE\n```"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer es.Close(uuid)
	if _, err := es.ApplyOp(uuid, block.BlockOp{Type: "create-block", Kind: block.KindAIBlock, BlockID: fixtureID("ai-1"),
		Attrs: map[string]interface{}{"status": string(domain.BlockStatusComplete),
			block.QuestionAttr: []interface{}{map[string]interface{}{"kind": block.KindProse, "attrs": map[string]interface{}{"content": "What is asked?"}}},
			block.AnswerAttr:   []interface{}{map[string]interface{}{"kind": block.KindProse, "attrs": map[string]interface{}{"content": "What is answered."}}},
		}}); err != nil {
		t.Fatalf("create the ai-block: %v", err)
	}

	for _, format := range []domain.ExportFormat{"", domain.ExportFormatMarkdown, domain.ExportFormatConfluence} {
		got, err := es.ExportAs(uuid, format)
		if err != nil {
			t.Fatalf("ExportAs(%q): %v", format, err)
		}
		for _, want := range []string{"prose stays", "x := 1"} {
			if !strings.Contains(got, want) {
				t.Errorf("ExportAs(%q) lacks %q:\n%s", format, want, got)
			}
		}
		for _, absent := range []string{"What is asked?", "What is answered."} {
			if strings.Contains(got, absent) {
				t.Errorf("ExportAs(%q) carries the ai-block's %q:\n%s", format, absent, got)
			}
		}
	}

	if _, err := es.ExportAs(uuid, "no-such-format"); err == nil {
		t.Error("an unknown format was exported")
	}
	if _, err := es.ExportAs("no-such-doc", ""); err == nil {
		t.Error("a document that is not open was exported")
	}
}

// An export writes an image's stored address, never the app URL the editor
// renders it through: Markdown as `sieve://` addresses — a smart-image's and one
// embedded in prose alike — and each Confluence edition as a `[image: name]`
// placeholder, since an attachment cannot travel on the clipboard.
func TestEditorService_Export_ImagesLeaveAsAddresses(t *testing.T) {
	reg := newTestRegistry(processors.NewSmartImageProcessor(block.BlockServices{}))
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)

	doc := newBuffer(t, ds)
	uuid := doc.UUID()
	doc.SetBody([]byte("see ![](/ui/assets/" + uuid + "/inline.png)\n\n" +
		"```smart-image\nid: 0190a1b2-c3d4-7e5f-8a9b-00000000001a\nsrc: sieve://" + uuid + "/chart.png\nalt: A chart\nstatus: COMPLETE\n```"))
	doc, _ = ds.Save(doc)
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer es.Close(uuid)

	for _, tc := range []struct {
		name   string
		format domain.ExportFormat
		want   []string
	}{
		{"markdown", domain.ExportFormatMarkdown, []string{
			"see ![](sieve://" + uuid + "/inline.png)", "![A chart](sieve://" + uuid + "/chart.png)"}},
		{"confluence", domain.ExportFormatConfluence, []string{"<p>see [image: inline.png]</p>", "<p>[image: A chart]</p>"}},
		{"confluence cloud", domain.ExportFormatConfluenceCloud, []string{"<p>see [image: inline.png]</p>", "<p>[image: A chart]</p>"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := es.ExportAs(uuid, tc.format)
			if err != nil {
				t.Fatalf("Export: %v", err)
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("export lacks %q:\n%s", want, got)
				}
			}
			for _, absent := range []string{"/ui/assets", "ac:image"} {
				if strings.Contains(got, absent) {
					t.Errorf("export carries %q:\n%s", absent, got)
				}
			}
		})
	}
}

var updateGolden = flag.Bool("update", false, "rewrite golden files from the current output")

// cloudLocalID matches a local id the Cloud generator minted, in either slot.
var cloudLocalID = regexp.MustCompile(`(key="local-id">)([0-9a-f-]{36})(<)`)

// numberLocalIDs replaces each distinct minted local id with local-1, local-2, …
// in the order they first appear, so a Cloud export compares against a golden.
func numberLocalIDs(storage string) string {
	seen := map[string]string{}
	return cloudLocalID.ReplaceAllStringFunc(storage, func(m string) string {
		parts := cloudLocalID.FindStringSubmatch(m)
		if _, ok := seen[parts[2]]; !ok {
			seen[parts[2]] = fmt.Sprintf("local-%d", len(seen)+1)
		}
		return parts[1] + seen[parts[2]] + parts[3]
	})
}

// The Confluence UAT document is the corpus: loaded through the real codec (its
// section 9 becomes code, log and diagram blocks; the rest is prose), exported
// through each edition's ConfluenceGenerator, it must match that edition's
// golden storage format exactly — so the text pasted at work is what the suite
// pins. Run with -update to rewrite the goldens.
func TestEditorService_Export_ConfluenceUATCorpus(t *testing.T) {
	reg := newTestRegistry()
	for _, p := range []block.BlockProcessor{
		processors.NewCodeBlockProcessor(block.BlockServices{}),
		processors.NewLogProcessor(block.BlockServices{}),
		processors.NewDiagramProcessor(block.BlockServices{}),
	} {
		reg.Register(p)
	}
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)

	const corpus = "../block/testdata/confluence-uat.md"
	raw, err := os.ReadFile(corpus)
	if err != nil {
		t.Fatalf("read corpus: %v", err)
	}
	doc := newBuffer(t, ds)
	doc.SetBody(raw)
	doc, _ = ds.Save(doc)
	if err := es.Open(doc.UUID()); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer es.Close(doc.UUID())

	var kinds []string
	for _, b := range es.shadowFor(doc.UUID()).SnapshotBlocks() {
		kinds = append(kinds, b.Kind)
	}
	if want := "prose code log diagram diagram prose"; strings.Join(kinds, " ") != want {
		t.Fatalf("corpus deserialized as %v, want %s", kinds, want)
	}

	for _, edition := range []struct {
		format domain.ExportFormat
		golden string
	}{
		{domain.ExportFormatConfluence, "../block/testdata/confluence-uat.storage"},
		{domain.ExportFormatConfluenceCloud, "../block/testdata/confluence-uat.cloud.storage"},
	} {
		got, err := es.ExportAs(doc.UUID(), edition.format)
		if err != nil {
			t.Fatalf("Export: %v", err)
		}
		got = numberLocalIDs(got)
		if *updateGolden {
			if err := os.WriteFile(edition.golden, []byte(got), 0o644); err != nil {
				t.Fatalf("write golden: %v", err)
			}
		}
		want, err := os.ReadFile(edition.golden)
		if err != nil {
			t.Fatalf("read golden: %v", err)
		}
		if got != string(want) {
			t.Errorf("Confluence export drifted from %s:\n%s", edition.golden, got)
		}
	}
}
