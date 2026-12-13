package ink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"sieve/ident"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/ink/link"
	"sieve/sieve/services"
)

// fakeTranscriber answers every page with transcript, or err. While hold is set each transcript waits for it
// to close.
type fakeTranscriber struct {
	mu         sync.Mutex
	tier       domain.Tier
	transcript domain.PageTranscript
	err        error
	hold       chan struct{}
	read       []domain.Address
}

func (f *fakeTranscriber) Tier() domain.Tier {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tier
}

func (f *fakeTranscriber) TranscribePage(_ string, page domain.Address) (domain.PageTranscript, error) {
	f.mu.Lock()
	f.read = append(f.read, page)
	hold, transcript, err := f.hold, f.transcript, f.err
	f.mu.Unlock()
	if hold != nil {
		<-hold
	}
	return transcript, err
}

func (f *fakeTranscriber) set(change func(*fakeTranscriber)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *fakeTranscriber) calls() []domain.Address {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.Address(nil), f.read...)
}

// fakePlantuml draws every source as an SVG naming it, or fails with err.
type fakePlantuml struct {
	mu      sync.Mutex
	err     error
	sources []string
}

func (f *fakePlantuml) Render(source string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sources = append(f.sources, source)
	if f.err != nil {
		return nil, f.err
	}
	return []byte("<svg>drawn</svg>"), nil
}

// transcriptsRig is an imagesRig whose pages are transcribed by a fake transcriber, their PlantUML drawn by a
// fake drawer, each as its page's job run by an editor over the rig's store on the real job engine, with the
// diagram kind registered. Its notebook is closed until a test opens it in the editor.
type transcriptsRig struct {
	*imagesRig
	transcriber *fakeTranscriber
	plantuml    *fakePlantuml
	tracker     *services.JobTracker
	transcripts *PageTranscripts
	editor      *editor.EditorService
	heard       *heardLifecycle
}

// theTranscript is what the fake transcriber reads off every page.
var theTranscript = domain.PageTranscript{Parts: []domain.TranscriptPart{
	{Type: domain.TranscriptPartText, Markdown: "# Kitchen\n\nTiles [?] by Friday.\n\n- grout\n- sealant"},
	{Type: domain.TranscriptPartDiagram, Language: "mermaid", Source: "flowchart TD\n  A --> B"},
	{Type: domain.TranscriptPartDiagram, Language: "plantuml", Source: "Alice -> Bob: hi"},
}}

func newTranscriptsRig(t *testing.T, records ...link.Record) *transcriptsRig {
	t.Helper()
	rig := &transcriptsRig{imagesRig: newImagesRig(t, records...), transcriber: &fakeTranscriber{tier: domain.TierSmart, transcript: theTranscript},
		plantuml: &fakePlantuml{}, tracker: services.NewJobTracker()}
	block.RegisterProcessor(processors.NewDiagramProcessor(block.BlockServices{}))
	rig.transcripts = NewPageTranscripts(rig.svc, rig.images, rig.transcriber, rig.plantuml, block.NewDocumentCodec(block.GlobalRegistry()), nil,
		services.NewAssetService(rig.store, ""))
	rig.editor, rig.heard = runTranscripts(t, rig.store, rig.notebooks, newTestEngine(t, rig.tracker), rig.transcripts)
	return rig
}

// drained waits until every page's job has settled, its write and what follows it done.
func (rig *transcriptsRig) drained() {
	rig.editor.WaitForJobs()
}

// ask asks for p to be transcribed, failing on an error.
func (rig *transcriptsRig) ask(p link.ID) {
	rig.t.Helper()
	if err := rig.transcripts.ask(rig.uuid(), p); err != nil {
		rig.t.Fatalf("ask(%s): %v", p, err)
	}
}

// transcribeAndWait asks for p to be transcribed, waits for its job to settle and answers the page as
// stored then.
func (rig *transcriptsRig) transcribeAndWait(p link.ID) domain.SieveBlock {
	rig.t.Helper()
	rig.ask(p)
	rig.drained()
	return rig.page(p)
}

// page is page p as its notebook stores it now.
func (rig *transcriptsRig) page(p link.ID) domain.SieveBlock {
	rig.t.Helper()
	pg, ok := rig.svc.storedPage(rig.uuid(), p)
	if !ok {
		rig.t.Fatalf("the notebook holds no page %s", p)
	}
	return pg
}

// status is the status of p's job as its kind reads it.
func (rig *transcriptsRig) status(p link.ID) string {
	pg := rig.page(p)
	return NewInkPageKind().Status(&pg)
}

// blocksOf are the blocks of pg's transcript, in order.
func (rig *transcriptsRig) blocksOf(pg domain.SieveBlock) []domain.SieveBlock {
	var out []domain.SieveBlock
	for _, b := range NewInkPageKind().Children(&pg) {
		out = append(out, *b)
	}
	return out
}

// key is the key page p has now.
func (rig *transcriptsRig) key(p link.ID) string {
	rig.t.Helper()
	_, key, err := rig.transcripts.page(rig.uuid(), p)
	if err != nil {
		rig.t.Fatal(err)
	}
	return key
}

// transcriptAssets are the transcript assets the container owns, sorted.
func (rig *transcriptsRig) transcriptAssets() []string {
	rig.t.Helper()
	var out []string
	for _, a := range rig.notebook().Assets() {
		if strings.HasPrefix(a.Key(), "transcript-") {
			out = append(out, a.Key())
		}
	}
	sort.Strings(out)
	return out
}

// shape is blocks in one line each: the kind, and what it holds.
func (rig *transcriptsRig) shape(blocks []domain.SieveBlock) []string {
	var out []string
	for _, b := range blocks {
		switch b.Kind {
		case block.KindDiagram:
			out = append(out, fmt.Sprintf("diagram %s %q %s", b.StringAttr("diagramType"), b.StringAttr("source"), b.StringAttr("status")))
		default:
			out = append(out, fmt.Sprintf("%s %q", b.Kind, b.Content()))
		}
	}
	return out
}

// A page is transcribed once, on demand, as its job: the page, COMPLETE with no transcript, is
// transcribed and COMPLETE again, the transcriber is shown the page's image, and the transcript is
// kept in its page with its key, its PlantUML SVG beside the log. Asking unasked (ask, as NoteSettled
// and PageViewed do) for a page already transcribed at its key, even of a Sieve started again,
// transcribes nothing; a person's replay of its job transcribes it again. Another page has no
// transcript of its own.
func TestPageTranscripts_TranscribesAPageOnDemandAndKeepsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed),
			pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
		if pg := rig.page(page(1)); rig.status(page(1)) != block.BlockStatusComplete || NewInkPageKind().Transcribed(&pg) {
			t.Fatalf("before transcript: %v", pg.Attrs)
		}
		key := rig.key(page(1))
		ready := rig.transcribeAndWait(page(1))
		blocks := rig.blocksOf(ready)
		if rig.status(page(1)) != block.BlockStatusComplete || ready.StringAttr(AttrTranscriptKey) != key || ready.Attrs["error"] != nil {
			t.Fatalf("after transcribing: %v", ready.Attrs)
		}
		want := []string{
			`prose "# Kitchen\n\nTiles [?] by Friday.\n\n- grout\n- sealant"`,
			`diagram mermaid "flowchart TD\n  A --> B" COMPLETE`,
			`diagram plantuml "Alice -> Bob: hi" COMPLETE`,
		}
		if got := rig.shape(blocks); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("blocks\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		if calls := rig.transcriber.calls(); len(calls) != 1 || calls[0].String() != "sieve://"+rig.uuid()+"/"+imageName(page(1), key) {
			t.Errorf("the transcriber was shown %v", calls)
		}
		svg := "transcript-" + page(1).String() + "-" + key + "-" + blocks[2].ID + ".svg"
		if assets := rig.transcriptAssets(); strings.Join(assets, " ") != svg {
			t.Errorf("assets %v", assets)
		}
		if blocks[2].StringAttr("svgAsset") != "sieve://"+rig.uuid()+"/"+svg || string(rig.asset(rig.notebook(), svg)) != "<svg>drawn</svg>" {
			t.Errorf("the PlantUML diagram's SVG is at %q", blocks[2].StringAttr("svgAsset"))
		}

		if again := rig.transcribeAndWait(page(1)); rig.status(page(1)) != block.BlockStatusComplete || len(rig.transcriber.calls()) != 1 ||
			again.Attrs["createdAt"] != ready.Attrs["createdAt"] {
			t.Errorf("transcribe again: %v, %d transcripts", again.Attrs, len(rig.transcriber.calls()))
		}
		reopened := reopen(t, rig.st)
		restarted := NewPageTranscripts(NewInkService(nil, reopened, rig.staging, NewPageLogs(reopened), nil, nil, nil), rig.images, rig.transcriber, rig.plantuml,
			block.NewDocumentCodec(block.GlobalRegistry()), nil, nil)
		if err := restarted.ask(rig.uuid(), page(1)); err != nil || len(rig.transcriber.calls()) != 1 {
			t.Errorf("after a restart: %v, %d transcripts", err, len(rig.transcriber.calls()))
		}
		if pg := rig.page(page(2)); NewInkPageKind().Transcribed(&pg) {
			t.Errorf("page 2: %v", pg.Attrs)
		}
		if err := rig.transcripts.ask(rig.uuid(), page(9)); !errors.Is(err, ErrNoSuchPage) {
			t.Errorf("a page the note does not have: %v", err)
		}
		if err := rig.editor.RetryBlockJob(rig.uuid(), page(1).String()); err != nil {
			t.Fatal(err)
		}
		rig.drained()
		if replayed := rig.page(page(1)); rig.status(page(1)) != block.BlockStatusComplete || len(rig.transcriber.calls()) != 2 ||
			replayed.StringAttr(AttrTranscriptKey) != key || len(rig.blocksOf(replayed)) != len(want) {
			t.Errorf("replayed: %v, %d transcripts", replayed.Attrs, len(rig.transcriber.calls()))
		}
	})
}

// A transcript kept for a page of an open notebook reaches it as that page updated at each status it
// passes through, and nothing else; asking again for a page transcribed at its key raises nothing.
func TestPageTranscripts_AKeptTranscriptReachesAnOpenNotebookAsItsPageUpdated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed),
			pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
		if err := rig.editor.Open(rig.uuid()); err != nil {
			t.Fatal(err)
		}
		p1 := "updated " + page(1).String()
		for _, step := range []struct {
			name string
			want []string
		}{
			{"page 1 transcribed", []string{p1 + " status=DISPATCHED origin=true strokes=true image=false drawing=false name=", p1 + " status=DISPATCHED origin=true strokes=true image=true drawing=false name=", p1 + " status=COMPLETE origin=true strokes=true image=true drawing=false name="}},
			{"page 1 asked again", nil},
		} {
			rig.transcribeAndWait(page(1))
			synctest.Wait()
			if got := rig.heard.take(); !slices.Equal(got, step.want) {
				t.Errorf("%s: heard %q, want %q", step.name, got, step.want)
			}
		}
	})
}

// sorted is names in order.
func (rig *transcriptsRig) sorted(names ...string) []string {
	sort.Strings(names)
	return names
}

// A page written on after it was transcribed waits to be transcribed again, PENDING, its transcript
// kept, the old blocks still answered; transcribed again, the earlier transcript's SVG is deleted while
// another page's is kept.
func TestPageTranscripts_APageThatChangedWaitsUntilTranscribedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed),
			pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)), strokeAdd(page(2), stroke(2)))
		old := rig.transcribeAndWait(page(1))
		other := rig.transcribeAndWait(page(2))

		rig.append(strokeAdd(page(1), stroke(3)))
		if err := rig.replica.Settle(); err != nil {
			t.Fatal(err)
		}
		stale := rig.page(page(1))
		if rig.status(page(1)) != block.BlockStatusPending || stale.StringAttr(AttrTranscriptKey) != old.StringAttr(AttrTranscriptKey) ||
			stale.StringAttr(AttrTranscriptKey) == rig.key(page(1)) ||
			strings.Join(rig.shape(rig.blocksOf(stale)), "\n") != strings.Join(rig.shape(rig.blocksOf(old)), "\n") ||
			rig.blocksOf(stale)[0].ID != rig.blocksOf(old)[0].ID {
			t.Fatalf("written on since: %v", stale.Attrs)
		}

		fresh := rig.transcribeAndWait(page(1))
		if rig.status(page(1)) != block.BlockStatusComplete || fresh.StringAttr(AttrTranscriptKey) != rig.key(page(1)) || len(rig.transcriber.calls()) != 3 {
			t.Fatalf("transcribe again: %v, %d transcripts", fresh.Attrs, len(rig.transcriber.calls()))
		}
		want := rig.sorted(
			"transcript-"+page(1).String()+"-"+fresh.StringAttr(AttrTranscriptKey)+"-"+rig.blocksOf(fresh)[2].ID+".svg",
			"transcript-"+page(2).String()+"-"+other.StringAttr(AttrTranscriptKey)+"-"+rig.blocksOf(other)[2].ID+".svg")
		if got := rig.transcriptAssets(); strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("assets\n%v\nwant\n%v", got, want)
		}
	})
}

// A text part is the prose blocks the document codec parses its markdown into, a diagram part a
// diagram block in its language, Mermaid unless it names PlantUML; a PlantUML diagram is drawn and
// one that will not draw keeps its source, no SVG and why. A part with nothing in it is left out.
// Every id is fresh, valid and written in both places.
func TestPageTranscripts_PartsBecomeBlocks(t *testing.T) {
	rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
	key := rig.key(page(1))
	for _, tc := range []struct {
		name     string
		parts    []domain.TranscriptPart
		drawFail error
		want     []string
	}{
		{"text", []domain.TranscriptPart{{Type: "text", Markdown: "Plain words."}}, nil, []string{`prose "Plain words."`}},
		{"text with a fence stays prose", []domain.TranscriptPart{{Type: "text", Markdown: "Before\n\n```mermaid\nA-->B\n```"}}, nil,
			[]string{"prose \"Before\\n\\n```mermaid\\nA-->B\\n```\""}},
		{"mermaid", []domain.TranscriptPart{{Type: "diagram", Language: "mermaid", Source: "graph LR\n  X --> Y\n"}}, nil,
			[]string{`diagram mermaid "graph LR\n  X --> Y" COMPLETE`}},
		{"a language that is not PlantUML is Mermaid", []domain.TranscriptPart{{Type: "diagram", Language: "flow", Source: "A --> B"}}, nil,
			[]string{`diagram mermaid "A --> B" COMPLETE`}},
		{"plantuml drawn", []domain.TranscriptPart{{Type: "diagram", Language: "PlantUML", Source: "A -> B"}}, nil,
			[]string{`diagram plantuml "A -> B" COMPLETE`}},
		{"plantuml that will not draw", []domain.TranscriptPart{{Type: "diagram", Language: "plantuml", Source: "A -> B"}}, fmt.Errorf("%w: refused", services.ErrPlantumlServerUnavailable),
			[]string{`diagram plantuml "A -> B" ERROR`}},
		{"empty parts", []domain.TranscriptPart{{Type: "text", Markdown: "  "}, {Type: "diagram", Language: "mermaid"}, {Type: "text", Markdown: "Kept"}}, nil,
			[]string{`prose "Kept"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig.plantuml.mu.Lock()
				rig.plantuml.err = tc.drawFail
				rig.plantuml.mu.Unlock()
				blocks, err := rig.transcripts.blocks(rig.uuid(), domain.PageTranscript{Parts: tc.parts}, rig.transcripts.notebookSVGs(rig.uuid(), page(1), key))
				if err != nil {
					t.Fatal(err)
				}
				if got := rig.shape(blocks); strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
					t.Errorf("blocks\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
				}
				for _, b := range blocks {
					if !ident.Valid(b.ID) || b.StringAttr("id") != b.ID {
						t.Errorf("block %q, attrs id %q", b.ID, b.StringAttr("id"))
					}
					if b.Kind != block.KindDiagram || b.StringAttr("diagramType") != "plantuml" {
						continue
					}
					svg := b.StringAttr("svgAsset")
					if tc.drawFail != nil {
						if svg != "" || b.StringAttr("error") != "no PlantUML server could be reached to draw this diagram" {
							t.Errorf("an undrawn diagram: %v", b.Attrs)
						}
					} else if svg != "sieve://"+rig.uuid()+"/transcript-"+page(1).String()+"-"+key+"-"+b.ID+".svg" || b.StringAttr("renderedHash") == "" {
						t.Errorf("a drawn diagram: %v", b.Attrs)
					}
				}
			})
		})
	}
}

// A transcript that fails keeps nothing and says why, in the page's error; asked again, the failure
// is forgotten while the page is transcribed. Nothing connected that can draw is said in words the
// transcriber can act on.
func TestPageTranscripts_AFailedTranscriptKeepsNothingAndSaysWhy(t *testing.T) {
	for _, tc := range []struct {
		name          string
		noDraw        bool
		transcribeErr error
		want          string
	}{
		{"nothing can draw the page", true, nil, TranscriptNoDrawer},
		{"the transcriber fails", false, errors.New("the model failed"), "The page could not be transcribed: the model failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
				if tc.noDraw {
					rig.transcripts.images = NewPageImages(rig.svc, nil)
				}
				rig.transcriber.set(func(f *fakeTranscriber) { f.err = tc.transcribeErr })
				failed := rig.transcribeAndWait(page(1))
				if rig.status(page(1)) != block.BlockStatusError || failed.Attrs["error"] != tc.want || NewInkPageKind().Transcribed(&failed) {
					t.Errorf("failed: %v", failed.Attrs)
				}
				if assets := rig.transcriptAssets(); len(assets) != 0 {
					t.Errorf("kept %v", assets)
				}
				hold := make(chan struct{})
				rig.transcriber.set(func(f *fakeTranscriber) { f.err, f.hold = nil, hold })
				rig.transcripts.images = rig.images
				rig.ask(page(1))
				if again := rig.page(page(1)); rig.status(page(1)) != block.BlockStatusDispatched || again.Attrs["error"] != "" {
					t.Errorf("transcript again: %v", again.Attrs)
				}
				close(hold)
				rig.drained()
				if rig.status(page(1)) != block.BlockStatusComplete {
					t.Errorf("transcribed at last: %v", rig.page(page(1)).Attrs)
				}
			})
		})
	}
}

// A page in a document is transcribed nowhere but its notebook. A copy of a notebook's page, naming its
// origin, has no job in the document: nothing is run for it held PENDING, left DISPATCHED and recovered,
// pasted PENDING or retried, a retry is refused, and nothing is written of a job to it. A page naming no
// origin, asked to be transcribed, fails in words a reader can act on and names no notebook. Either way
// nothing is drawn or transcribed, and the page keeps what it has.
// A page held in a document is transcribed where it is held only when it is made from an image (no
// origin): from that image, its diagrams' SVGs kept in the document's assets. A copy of a notebook's page
// is transcribed only in its notebook.
func TestPageTranscripts_APageInADocument(t *testing.T) {
	const id = "0198c1a0-0001-7000-8000-0000000000d1"
	retried := func(t *testing.T, rig *transcriptsRig, uuid string) string {
		if err := rig.editor.RetryBlockJob(uuid, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	for _, tc := range []struct {
		name   string
		origin bool
		status string
		// extra is more of the page's fence, {uuid} standing for the document's uuid; noImage leaves out its image.
		extra   string
		noImage bool
		// run does to the document uuid what the case is about, and answers the id of the page it holds.
		run       func(t *testing.T, rig *transcriptsRig, uuid string) string
		want      string
		wantError string
		// transcribed is that the page's image was transcribed and its transcript landed.
		transcribed bool
	}{
		{"no origin, retried", false, block.BlockStatusComplete, "", false, retried, block.BlockStatusComplete, "", true},
		{"no origin, current, replayed", false, block.BlockStatusComplete, "transcript_key: sieve://{uuid}/photo.png\n", false, retried,
			block.BlockStatusComplete, "", true},
		{"no origin, no image", false, block.BlockStatusComplete, "", true, retried, block.BlockStatusError, TranscriptNothingToRead, false},
		{"a copy, retried", true, block.BlockStatusComplete, "", false, func(t *testing.T, rig *transcriptsRig, uuid string) string {
			if err := rig.editor.RetryBlockJob(uuid, id); !errors.Is(err, ErrCopiedPage) {
				t.Errorf("retry = %v, want %v", err, ErrCopiedPage)
			}
			return id
		}, block.BlockStatusComplete, "", false},
		{"a copy, held PENDING", true, block.BlockStatusPending, "", false, func(t *testing.T, rig *transcriptsRig, uuid string) string {
			rig.editor.DispatchJobIfNeeded(uuid, id)
			return id
		}, block.BlockStatusPending, "", false},
		{"a copy, left DISPATCHED and recovered", true, block.BlockStatusDispatched, "", false, func(t *testing.T, rig *transcriptsRig, uuid string) string {
			rig.editor.RecoverJobs(uuid)
			return id
		}, block.BlockStatusPending, "", false},
		{"a copy, pasted PENDING", true, block.BlockStatusComplete, "", false, func(t *testing.T, rig *transcriptsRig, uuid string) string {
			view := fmt.Sprintf(`{"id":%q,"origin":%q,"image":"sieve://%s/photo.png","status":"PENDING"}`,
				id, domain.NewLeafAddress(rig.uuid(), page(1).String()).String(), uuid)
			res := rig.editor.HandlePaste(uuid, []block.ContentEntry{{MIMEType: "sieve/" + KindInkPage, Content: view}}, block.AppendIndex)
			if !res.IsBlock() || res.Kind != KindInkPage || res.ID == id {
				t.Fatalf("pasted %+v", res)
			}
			return res.ID
		}, block.BlockStatusPending, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
				uuid, err := rig.editor.NewDocument("Kitchen", "", nil)
				if err != nil {
					t.Fatal(err)
				}
				origin := ""
				if tc.origin {
					origin = "origin: " + domain.NewLeafAddress(rig.uuid(), page(1).String()).String() + "\n"
				}
				image := "sieve://" + uuid + "/photo.png"
				fence := "id: " + id + "\n" + origin + strings.ReplaceAll(tc.extra, "{uuid}", uuid) + "status: " + tc.status + "\n"
				if !tc.noImage {
					fence = "image: " + image + "\n" + fence
				}
				if err := rig.editor.UpdateMarkdown(uuid, "```ink-page\n"+fence+"```"); err != nil {
					t.Fatal(err)
				}
				stored := func(id string) domain.SieveBlock {
					blocks, err := rig.editor.Blocks(uuid)
					if err != nil {
						t.Fatal(err)
					}
					for _, b := range blocks {
						if b.ID == id {
							return b
						}
					}
					t.Fatalf("the document holds no page %s", id)
					return domain.SieveBlock{}
				}
				if !tc.origin {
					if job := rig.transcripts.job(uuid, stored(id)); job == nil || job.Label != "Transcribing an image" {
						t.Errorf("the job is %+v", job)
					}
				}
				held := tc.run(t, rig, uuid)
				rig.drained()
				got := stored(held)
				wantImage := image
				if tc.noImage {
					wantImage = ""
				}
				if got.Status() != tc.want || got.StringAttr("error") != tc.wantError || got.StringAttr(AttrPageImage) != wantImage {
					t.Errorf("the page is %v", got.Attrs)
				}
				transcribed := got.StringAttr(AttrTranscriptKey) == image && len(NewInkPageKind().Children(&got)) == len(theTranscript.Parts)
				if transcribed != tc.transcribed || (tc.extra == "" && !tc.transcribed && NewInkPageKind().Transcribed(&got)) {
					t.Errorf("transcribed = %v, want %v: %v", transcribed, tc.transcribed, got.Attrs)
				}
				calls := rig.transcriber.calls()
				if tc.transcribed {
					if len(calls) != 1 || calls[0].String() != image {
						t.Errorf("transcribed %v, want %s", calls, image)
					}
					keys, err := services.NewAssetService(rig.store, "").OwnedKeys(uuid)
					if err != nil {
						t.Fatal(err)
					}
					svg := slices.IndexFunc(keys, func(k string) bool {
						return strings.HasPrefix(k, "transcript-"+id+"-") && strings.HasSuffix(k, ".svg")
					})
					if svg < 0 {
						t.Errorf("the document's assets are %v, with no transcript SVG", keys)
					}
				} else if len(calls) != 0 {
					t.Errorf("transcribed %v", calls)
				}
				if active := rig.tracker.Active(); len(active) != 0 {
					t.Errorf("jobs running %v", active)
				}
			})
		})
	}
}

// One transcript of a page runs at a time: asking again while it runs starts nothing. The job is the
// page's, named for the note and the page, in the AI pool.
func TestPageTranscripts_OneTranscriptOfAPageAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
		hold := make(chan struct{})
		rig.transcriber.set(func(f *fakeTranscriber) { f.hold = hold })
		for range 3 {
			rig.ask(page(1))
		}
		synctest.Wait()
		active := rig.tracker.Active()
		if len(active) != 1 {
			t.Fatalf("%d jobs running, want the held one", len(active))
		}
		job := active[0]
		if job.JobID != page(1).String() || job.Label != "Transcribing Ideas, page 1" || job.DocID != rig.uuid() || job.Category != "ai" {
			t.Errorf("the job is %+v", job)
		}
		close(hold)
		rig.drained()
		if calls := rig.transcriber.calls(); len(calls) != 1 {
			t.Errorf("%d transcripts", len(calls))
		}
	})
}

// A page is transcribed when it is asked for, by a trigger or by the client's retry of the page's job,
// while an AI is configured, its notebook closed and closed again after. While the AI's tier is dumb
// nothing can transcribe it: either ask is ErrNoTranscriber, starts nothing and stores nothing.
func TestPageTranscripts_APageIsTranscribedWhenAskedWhileAnAIIsConfigured(t *testing.T) {
	for _, tc := range []struct {
		name string
		tier domain.Tier
		err  error
	}{
		{"with an AI", domain.TierSmart, nil},
		{"without one", domain.TierDumb, ErrNoTranscriber},
	} {
		for _, route := range []struct {
			name string
			ask  func(rig *transcriptsRig) error
		}{
			{"asked", func(rig *transcriptsRig) error { return rig.transcripts.ask(rig.uuid(), page(1)) }},
			{"retried", func(rig *transcriptsRig) error { return rig.editor.RetryBlockJob(rig.uuid(), page(1).String()) }},
		} {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
					rig.transcriber.set(func(f *fakeTranscriber) { f.tier = tc.tier })
					version := rig.notebook().Version()
					if err := route.ask(rig); !errors.Is(err, tc.err) {
						t.Fatalf("ask = %v, want %v", err, tc.err)
					}
					rig.drained()
					pg := rig.page(page(1))
					if transcribed := NewInkPageKind().Transcribed(&pg); transcribed != (tc.err == nil) || rig.status(page(1)) != block.BlockStatusComplete {
						t.Errorf("the page is %v", pg.Attrs)
					}
					if tc.err != nil && (len(rig.transcriber.calls()) != 0 || rig.notebook().Version() != version) {
						t.Errorf("%d transcripts, version %d → %d", len(rig.transcriber.calls()), version, rig.notebook().Version())
					}
					if _, open := rig.editor.ContainerKind(rig.uuid()); open {
						t.Error("the notebook was left open")
					}
				})
			})
		}
	}
}

// A document made from a page's transcript holds its blocks, of the page as it is or as it was, and is
// called for the note and the page; a page with no transcript has none.
func TestPageTranscripts_ACopyIsTheTranscriptNamedForThePage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed),
			pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(2), stroke(1)))
		if _, _, err := rig.transcripts.Copy(rig.uuid(), page(2)); err == nil {
			t.Error("a page with no transcript was copied")
		}
		ready := rig.transcribeAndWait(page(2))
		rig.append(strokeAdd(page(2), stroke(2)))
		name, blocks, err := rig.transcripts.Copy(rig.uuid(), page(2))
		if err != nil || name != "Ideas — page 2" || strings.Join(rig.shape(blocks), "\n") != strings.Join(rig.shape(rig.blocksOf(ready)), "\n") {
			t.Errorf("copy: %q, %v, %v", name, rig.shape(blocks), err)
		}
	})
}

// pageAttrs are page p's attrs as its notebook stores it now.
func (rig *transcriptsRig) pageAttrs(p link.ID) map[string]interface{} {
	rig.t.Helper()
	return rig.page(p).Attrs
}

// A page's job status is kept in its page and moves DISPATCHED → COMPLETE, or DISPATCHED → ERROR keeping
// the earlier transcript; a page written on while its job ran ends waiting again, PENDING; a PENDING page
// whose key has not moved goes COMPLETE with no job.
func TestPageTranscripts_TheStatusIsKeptInThePage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
		hold := make(chan struct{})
		rig.transcriber.set(func(f *fakeTranscriber) { f.hold = hold })
		rig.ask(page(1))
		if got := rig.status(page(1)); got != block.BlockStatusDispatched {
			t.Errorf("status while the job runs = %v", got)
		}
		drawn := rig.key(page(1))
		synctest.Wait()
		if calls := rig.transcriber.calls(); len(calls) != 1 {
			t.Fatalf("the transcriber was asked %d times, want the held job's once", len(calls))
		}
		rig.append(strokeAdd(page(1), stroke(2)))
		close(hold)
		rig.drained()
		pg := rig.pageAttrs(page(1))
		if rig.status(page(1)) != block.BlockStatusPending || pg[AttrTranscriptKey] != drawn || len(NewInkPageKind().Children(&domain.SieveBlock{Attrs: pg})) != 3 {
			t.Errorf("a page written on while its job ran: %v", pg)
		}

		rig.transcriber.set(func(f *fakeTranscriber) { f.hold, f.err = nil, errors.New("down") })
		rig.transcribeAndWait(page(1))
		pg = rig.pageAttrs(page(1))
		if pg["status"] != block.BlockStatusError || pg["error"] != "The page could not be transcribed: down" ||
			pg[AttrTranscriptKey] != drawn || len(NewInkPageKind().Children(&domain.SieveBlock{Attrs: pg})) != 3 {
			t.Errorf("a failure: page %v", pg)
		}

		rig.transcriber.set(func(f *fakeTranscriber) { f.err = nil })
		rig.transcribeAndWait(page(1))
		if pg := rig.pageAttrs(page(1)); pg["status"] != block.BlockStatusComplete || pg[AttrTranscriptKey] != rig.key(page(1)) || pg["error"] != nil {
			t.Errorf("transcribed again: %v", pg)
		}
		calls := len(rig.transcriber.calls())
		if err := rig.svc.updatePage(rig.uuid(), page(1), func(p *domain.SieveBlock) { p.Attrs["status"] = block.BlockStatusPending }); err != nil {
			t.Fatal(err)
		}
		rig.ask(page(1))
		if rig.status(page(1)) != block.BlockStatusComplete || len(rig.transcriber.calls()) != calls || len(rig.tracker.Active())+len(rig.tracker.Queued()) != 0 {
			t.Errorf("a PENDING page at its key: %v, %d calls", rig.pageAttrs(page(1)), len(rig.transcriber.calls()))
		}
	})
}

// A page nothing could be read from is transcribed: it is COMPLETE at its key and not asked about again
// until it changes, when it waits like any other.
func TestPageTranscripts_APageWithNothingToReadIsTranscribedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
		rig.transcriber.set(func(f *fakeTranscriber) { f.transcript = domain.PageTranscript{} })
		for range 2 {
			if pg := rig.transcribeAndWait(page(1)); rig.status(page(1)) != block.BlockStatusComplete || pg.StringAttr(AttrTranscriptKey) != rig.key(page(1)) ||
				len(rig.blocksOf(pg)) != 0 {
				t.Fatalf("a page with nothing on it: %v", pg.Attrs)
			}
		}
		if calls := rig.transcriber.calls(); len(calls) != 1 {
			t.Errorf("the transcriber was asked %d times of one page", len(calls))
		}
		rig.append(strokeAdd(page(1), stroke(2)))
		if err := rig.replica.Settle(); err != nil {
			t.Fatal(err)
		}
		if stored := rig.status(page(1)); stored != block.BlockStatusPending {
			t.Errorf("written on since: %s", stored)
		}
	})
}

// A note's title changed on the tablet leaves its pages as they were drawn, so their transcripts are of
// their keys, and transcribing one again asks for nothing.
func TestPageTranscripts_ARenamedNoteKeepsItsTranscripts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
		was := rig.transcribeAndWait(page(1))
		rig.append(header("Kitchen"))
		if key := rig.key(page(1)); key != was.StringAttr(AttrTranscriptKey) {
			t.Errorf("after a rename the page's key is %s, its transcript's %s", key, was.StringAttr(AttrTranscriptKey))
		}
		if again := rig.transcribeAndWait(page(1)); len(rig.transcriber.calls()) != 1 || rig.status(page(1)) != block.BlockStatusComplete {
			t.Errorf("transcribed again: %v, %d calls", again.Attrs, len(rig.transcriber.calls()))
		}
	})
}

// The replica's saves, transcripts being kept, images being named, the opening pass and readers run
// together and all finish, losing nothing either wrote: an edit passed to Update takes no lock the
// replica holds while it calls it. No page is left being transcribed, and none that changed after it
// was transcribed is left COMPLETE.
func TestPageTranscripts_ReplicaSavesAndTranscriptsRunTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageAdd(page(2), 1, nil, link.BoundsFixed),
			strokeAdd(page(1), stroke(1)), strokeAdd(page(2), stroke(2)))
		at := func(i int) link.ID { return page(byte(1 + i%2)) }
		var wg sync.WaitGroup
		repeat := func(n int, f func(i int)) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range n {
					f(i)
				}
			}()
		}
		repeat(40, func(i int) {
			rig.append(strokeAdd(at(i), stroke(byte(10+i))))
			if i%5 == 0 {
				if err := rig.replica.Settle(); err != nil {
					t.Errorf("Settle: %v", err)
				}
			}
		})
		repeat(40, func(i int) {
			if err := rig.transcripts.ask(rig.uuid(), at(i)); err != nil {
				t.Errorf("ask: %v", err)
			}
		})
		repeat(40, func(i int) {
			if _, err := rig.images.Image(context.Background(), rig.uuid(), i%2); err != nil {
				t.Errorf("Image: %v", err)
			}
		})
		repeat(10, func(int) { rig.transcripts.Reconcile() })
		repeat(40, func(i int) { rig.svc.notebookNow(rig.uuid()) })
		wg.Wait()
		rig.drained()
		if err := rig.replica.Settle(); err != nil {
			t.Fatal(err)
		}
		for _, p := range []link.ID{page(1), page(2)} {
			pg := rig.page(p)
			status := rig.status(p)
			if status == block.BlockStatusDispatched || (status == block.BlockStatusComplete && pg.StringAttr(AttrTranscriptKey) != rig.key(p)) ||
				pg.Attrs["bounds"] == nil || !NewInkPageKind().Transcribed(&pg) {
				t.Errorf("page %s ends %v at key %v, its key now %s", p, status, pg.Attrs[AttrTranscriptKey], rig.key(p))
			}
		}
	})
}

// The pass made when a library opens moves an older Sieve's transcript files into their pages, with their
// block ids, COMPLETE at the page's key and PENDING at an older one, preferring the file at the page's key,
// and then deletes them; it deletes a page's leftover files, leaves a file that does not parse or names no
// page of the note, gives a page its image file, and a second pass writes nothing. A pass whose save fails
// deletes no file.
func TestPageTranscripts_ReconcileMovesKeptTranscriptsIntoTheirPages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageAdd(page(2), 1, nil, link.BoundsFixed),
			pageAdd(page(3), 2, nil, link.BoundsFixed), pageAdd(page(4), 3, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
		kept := func(p link.ID, key, text string) (string, []byte) {
			body := fmt.Sprintf(`{"key":%q,"blocks":[{"id":"019a0000-0000-7000-8000-0000000000%s","kind":"prose","attrs":{"content":%q}}]}`,
				key, p.String()[34:], text)
			return "transcript-" + p.String() + "-" + key + ".json", []byte(body)
		}
		c := rig.notebook()
		save := func(name string, body []byte) {
			t.Helper()
			if _, err := rig.notebooks.SaveAsset(c, name, body); err != nil {
				t.Fatal(err)
			}
		}
		key1, key2 := rig.key(page(1)), rig.key(page(2))
		atKey, atKeyBody := kept(page(1), key1, "at its key")
		older, olderBody := kept(page(1), "0000000000000000", "older")
		save(atKey, atKeyBody)
		save(older, olderBody)
		stale, staleBody := kept(page(2), "0000000000000000", "stale")
		save(stale, staleBody)
		broken := "transcript-" + page(3).String() + "-" + "1111111111111111.json"
		save(broken, []byte("{not json"))
		stray, strayBody := kept(page(9), "2222222222222222", "stray")
		save(stray, strayBody)
		image := "page-" + page(4).String() + "-" + rig.key(page(4)) + ".png"
		save(image, append([]byte(nil), pngSignature...))
		transcript := domain.Elements{domain.NewSieveBlock("prose", "", map[string]interface{}{"content": "own"})}
		if err := rig.svc.updatePage(rig.uuid(), page(4), func(p *domain.SieveBlock) {
			p.SetElements(AttrTranscript, transcript)
			p.Attrs[AttrTranscriptKey] = "4444444444444444"
			p.Attrs["status"] = block.BlockStatusPending
		}); err != nil {
			t.Fatal(err)
		}
		leftover, leftoverBody := kept(page(4), "3333333333333333", "leftover")
		save(leftover, leftoverBody)

		dir, _ := rig.st.DocDirByUUID(rig.uuid())
		content, err := filepath.Glob(filepath.Join(dir, rig.uuid()+".*"))
		if err != nil || len(content) != 1 {
			t.Fatalf("the note's content file: %v %v", content, err)
		}
		blocker := content[0] + ".tmp"
		if err := os.MkdirAll(filepath.Join(blocker, "x"), 0o755); err != nil {
			t.Fatal(err)
		}
		rig.transcripts.Reconcile()
		if got, want := rig.transcriptAssets(), rig.sorted(atKey, older, stale, broken, stray, leftover); strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("a pass whose save failed left %v, want every file kept: %v", got, want)
		}
		if err := os.RemoveAll(blocker); err != nil {
			t.Fatal(err)
		}

		rig.transcripts.Reconcile()

		p1, p2, p3, p4 := rig.pageAttrs(page(1)), rig.pageAttrs(page(2)), rig.pageAttrs(page(3)), rig.pageAttrs(page(4))
		if blocks := NewInkPageKind().Children(&domain.SieveBlock{Attrs: p1}); len(blocks) != 1 || blocks[0].Content() != "at its key" ||
			blocks[0].ID != "019a0000-0000-7000-8000-000000000011" || p1[AttrTranscriptKey] != key1 || p1["status"] != block.BlockStatusComplete {
			t.Errorf("page 1: %v", p1)
		}
		if p2["status"] != block.BlockStatusPending || p2[AttrTranscriptKey] != "0000000000000000" || p2[AttrTranscriptKey] == key2 {
			t.Errorf("page 2: %v", p2)
		}
		if _, has := p3["status"]; has {
			t.Errorf("page 3, whose file does not parse: %v", p3)
		}
		if p4["status"] != block.BlockStatusPending || p4[AttrTranscriptKey] != "4444444444444444" || p4[AttrPageImage] != domain.NewLeafAddress(rig.uuid(), image).String() {
			t.Errorf("page 4: %v", p4)
		}
		if got, want := rig.transcriptAssets(), rig.sorted(broken, stray); strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("assets left %v, want %v", got, want)
		}

		version := rig.notebook().Version()
		rig.transcripts.Reconcile()
		if v := rig.notebook().Version(); v != version {
			t.Errorf("a second pass wrote the block: version %d → %d", version, v)
		}
	})
}

// The opening pass puts right a page a record marked PENDING without changing it: a PENDING page whose
// transcript is of its key now is COMPLETE, and one whose page changed since stays PENDING.
func TestPageTranscripts_ReconcileCompletesAPendingPageAtItsKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageAdd(page(2), 1, nil, link.BoundsFixed),
			strokeAdd(page(1), stroke(1)))
		transcript := domain.Elements{domain.NewSieveBlock("prose", "", map[string]interface{}{"content": "own"})}
		for p, key := range map[link.ID]string{page(1): rig.key(page(1)), page(2): "0000000000000000"} {
			if err := rig.svc.updatePage(rig.uuid(), p, func(pg *domain.SieveBlock) {
				pg.SetElements(AttrTranscript, transcript)
				pg.Attrs[AttrTranscriptKey] = key
				pg.Attrs["status"] = block.BlockStatusPending
			}); err != nil {
				t.Fatal(err)
			}
		}

		rig.transcripts.Reconcile()

		if status := rig.status(page(1)); status != block.BlockStatusComplete {
			t.Errorf("a PENDING page at its key: %v", status)
		}
		if status := rig.status(page(2)); status != block.BlockStatusPending {
			t.Errorf("a PENDING page that changed: %v", status)
		}
	})
}

// A page left being transcribed by a Sieve that stopped, as a page stored running before its state was its
// job status reads, is transcribed by the opening pass, its notebook closed again after; a page with no
// job is left as it is.
func TestPageTranscripts_ReconcileRecoversAPageLeftBeingTranscribed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageAdd(page(2), 1, nil, link.BoundsFixed),
			strokeAdd(page(1), stroke(1)), strokeAdd(page(2), stroke(2)))
		if err := rig.svc.updatePage(rig.uuid(), page(1), func(pg *domain.SieveBlock) { pg.Attrs["transcript_status"] = "running" }); err != nil {
			t.Fatal(err)
		}
		if status := rig.status(page(1)); status != block.BlockStatusDispatched {
			t.Fatalf("a page stored running reads %v", status)
		}

		rig.transcripts.Reconcile()
		rig.drained()

		if pg := rig.page(page(1)); rig.status(page(1)) != block.BlockStatusComplete || pg.StringAttr(AttrTranscriptKey) != rig.key(page(1)) {
			t.Errorf("a page left being transcribed: %v", pg.Attrs)
		}
		if pg := rig.page(page(2)); NewInkPageKind().Transcribed(&pg) || len(rig.transcriber.calls()) != 1 {
			t.Errorf("a page with no job: %v, %d transcripts", pg.Attrs, len(rig.transcriber.calls()))
		}
		if _, open := rig.editor.ContainerKind(rig.uuid()); open {
			t.Error("the notebook was left open")
		}
	})
}

// autoRig is a transcriptsRig whose service reads its settings from a state service, with pages
// transcribed without being asked when auto is true, and whose transcriber is at tier.
func newAutoRig(t *testing.T, auto bool, tier domain.Tier, records ...link.Record) *transcriptsRig {
	t.Helper()
	rig := newTranscriptsRig(t, records...)
	state, err := services.NewStateService(rig.st, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink = settings.Ink.WithAutoTranscribe(auto)
	}); err != nil {
		t.Fatal(err)
	}
	rig.svc.settings = state
	rig.transcriber.set(func(f *fakeTranscriber) { f.tier = tier })
	return rig
}

// trigger is one way a page is transcribed without being asked; it answers what NoteSettled
// answered, or true for PageViewed.
type trigger struct {
	name string
	fire func(rig *transcriptsRig, p link.ID) bool
}

var autoTriggers = []trigger{
	{"settled", func(rig *transcriptsRig, _ link.ID) bool { return rig.transcripts.NoteSettled(rig.uuid(), 1) }},
	{"viewed", func(rig *transcriptsRig, p link.ID) bool {
		if err := rig.transcripts.PageViewed(rig.uuid(), p); err != nil {
			rig.t.Errorf("PageViewed: %v", err)
		}
		return true
	}},
}

// A page is due a transcript without being asked, by either trigger, when it has ink and it waits to be
// transcribed: never transcribed with no job, or PENDING; a transcribed, failed or being transcribed page,
// or one with no ink, is not. A PENDING page whose transcript is of the key it has now is not transcribed
// either, and is COMPLETE. A settled note whose page written on is being transcribed stays due. The
// note's other page is transcribed, so a settled note transcribes only the page under test.
func TestPageTranscripts_TranscribesADuePageWithoutBeingAsked(t *testing.T) {
	for _, tc := range []struct {
		name      string
		page      link.ID
		status    string
		submitted bool
		// current is that the page's transcript is of the key it has now; after is its status then, when
		// it is not tc.status.
		current bool
		after   string
	}{
		{"never transcribed, with ink", page(1), "", true, false, ""},
		{"waiting again, with ink", page(1), block.BlockStatusPending, true, false, ""},
		{"waiting again, its transcript current", page(1), block.BlockStatusPending, false, true, block.BlockStatusComplete},
		{"transcribed", page(1), block.BlockStatusComplete, false, false, ""},
		{"being transcribed", page(1), block.BlockStatusDispatched, false, false, ""},
		{"failed", page(1), block.BlockStatusError, false, false, ""},
		{"no ink", page(2), "", false, false, ""},
	} {
		for _, tr := range autoTriggers {
			t.Run(tr.name+"/"+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					rig := newAutoRig(t, true, domain.TierSmart, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed),
						pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
					set := map[link.ID]string{tc.page: tc.status}
					if tc.page != page(1) {
						set[page(1)] = block.BlockStatusComplete
					}
					key := "earlier"
					if tc.current {
						_, now, err := rig.transcripts.page(rig.uuid(), tc.page)
						if err != nil {
							t.Fatal(err)
						}
						key = now
					}
					for p, status := range set {
						if status == "" {
							continue
						}
						if err := rig.svc.updatePage(rig.uuid(), p, func(pg *domain.SieveBlock) {
							pg.Attrs["status"] = status
							pg.Attrs[AttrTranscriptKey] = key
						}); err != nil {
							t.Fatal(err)
						}
					}
					if dealt := tr.fire(rig, tc.page); dealt != (tc.status != block.BlockStatusDispatched || tr.name != "settled") {
						t.Errorf("a settled note dealt with = %t", dealt)
					}
					rig.drained()
					if got := len(rig.transcriber.calls()) == 1; got != tc.submitted {
						t.Errorf("transcribed %d times, want submitted=%t", len(rig.transcriber.calls()), tc.submitted)
					}
					if !tc.submitted {
						want := tc.status
						if tc.after != "" {
							want = tc.after
						}
						if got := rig.pageAttrs(tc.page)["status"]; got != nil && got != want {
							t.Errorf("status became %v, want %q", got, want)
						}
					}
				})
			})
		}
	}
}

// With no AI configured, or the setting off, neither trigger submits anything or changes a page's
// status, and a settled note is dealt with. With nothing connected that can draw, a settled note
// submits nothing, marks no page failed and is not dealt with.
func TestPageTranscripts_NothingIsTranscribedUnaskedWhenItCannotBe(t *testing.T) {
	records := []link.Record{header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1))}
	for _, tc := range []struct {
		name    string
		auto    bool
		tier    domain.Tier
		drawer  bool
		settled bool
	}{
		{"no AI", true, domain.TierDumb, true, true},
		{"the setting off", false, domain.TierSmart, true, true},
		{"no drawer", true, domain.TierSmart, false, false},
	} {
		for _, tr := range autoTriggers {
			if !tc.drawer && tr.name == "viewed" {
				continue
			}
			t.Run(tr.name+"/"+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					rig := newAutoRig(t, tc.auto, tc.tier, records...)
					if !tc.drawer {
						rig.images = NewPageImages(rig.svc, nil)
						rig.transcripts.images = rig.images
					}
					if got := tr.fire(rig, page(1)); got != tc.settled {
						t.Errorf("dealt with = %t, want %t", got, tc.settled)
					}
					rig.drained()
					if calls := rig.transcriber.calls(); len(calls) != 0 {
						t.Errorf("transcribed %d times", len(calls))
					}
					if got, ok := rig.pageAttrs(page(1))["status"]; ok {
						t.Errorf("the page's status became %v", got)
					}
				})
			})
		}
	}
}

// A settled note has transcribed only what was written on since it was last handed on, and what has a
// transcript that is out of date: one stroke in an old notebook does not transcribe the whole of it. A
// new title or ruling writes on no page. A page written on while it is being transcribed leaves the note
// due. A page the block does not hold is not transcribed.
func TestPageTranscripts_ASettledNoteLeavesTheRestOfAnOldNotebook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := []link.Record{header("Old")}
		for i := byte(1); i <= 5; i++ {
			records = append(records, pageAdd(page(i), uint32(i-1), nil, link.BoundsFixed), strokeAdd(page(i), stroke(i)))
		}
		rig := newAutoRig(t, true, domain.TierSmart, records...)
		settled := func(since uint32, want ...link.ID) {
			t.Helper()
			before := len(rig.transcriber.calls())
			if !rig.transcripts.NoteSettled(rig.uuid(), since) {
				t.Error("a settled note was not dealt with")
			}
			rig.drained()
			var got, wanted []string
			for _, call := range rig.transcriber.calls()[before:] {
				got = append(got, strings.TrimPrefix(call.Leaf, "page-")[:36])
			}
			for _, p := range want {
				wanted = append(wanted, p.String())
			}
			if strings.Join(rig.sorted(got...), " ") != strings.Join(wanted, " ") {
				t.Errorf("settled since %d: transcribed %v, want %v", since, got, wanted)
			}
		}
		old := uint32(len(rig.appended))

		rig.append(header("Renamed"), pageTemplate(page(4), dots))
		settled(old)

		rig.append(strokeAdd(page(5), stroke(50)))
		settled(old, page(5))

		stale := uint32(len(rig.appended))
		rig.append(strokeAdd(page(5), stroke(51)))
		if err := rig.replica.Settle(); err != nil {
			t.Fatal(err)
		}
		settled(stale+1, page(5))

		hold, during := make(chan struct{}), uint32(len(rig.appended))
		rig.transcriber.set(func(f *fakeTranscriber) { f.hold = hold })
		calls := len(rig.transcriber.calls())
		rig.append(strokeAdd(page(1), stroke(53)))
		if !rig.transcripts.NoteSettled(rig.uuid(), during) {
			t.Error("a page written on was not dealt with")
		}
		synctest.Wait()
		if got := len(rig.transcriber.calls()); got != calls+1 {
			t.Fatalf("the transcriber was asked %d times, want the held job's %d", got, calls+1)
		}
		rig.append(strokeAdd(page(1), stroke(54)))
		if rig.transcripts.NoteSettled(rig.uuid(), during+1) {
			t.Error("a note settled with its page still being transcribed was dealt with")
		}
		close(hold)
		rig.transcriber.set(func(f *fakeTranscriber) { f.hold = nil })
		rig.drained()
		settled(during+1, page(1))

		last := uint32(len(rig.appended))
		rig.append(strokeAdd(page(2), stroke(52)))
		if _, err := rig.notebooks.Update(rig.uuid(), func(nb *domain.Notebook) {
			pages := nb.Entries()
			nb.Rebuild(append([]domain.SieveBlock{pages[0]}, pages[2:]...))
		}); err != nil {
			t.Fatal(err)
		}
		settled(last)
	})
}

// A page open in Sieve while it is being written on is left until its note settles, and is then
// transcribed once; another page of the same note is transcribed when it is looked at.
func TestPageTranscripts_APageBeingWrittenOnWaitsForItsNoteToSettle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newNamerRig(t, header("Live"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)),
			pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(2), stroke(2)))
		transcriber := &fakeTranscriber{tier: domain.TierSmart, transcript: theTranscript}
		block.RegisterProcessor(processors.NewDiagramProcessor(block.BlockServices{}))
		transcripts := NewPageTranscripts(rig.svc, rig.images, transcriber, &fakePlantuml{}, block.NewDocumentCodec(block.GlobalRegistry()), nil, nil)
		es, _ := runTranscripts(t, rig.store, rig.notebooks, rig.engine, transcripts)
		rig.settled(testSettle)
		rig.namer.stop()
		rig.namer = rig.newNamer()
		rig.namer.OnSettled(transcripts)
		rig.settled(0)
		look := func(p link.ID, want int) {
			t.Helper()
			if err := transcripts.PageViewed(rig.uuid(), p); err != nil {
				t.Fatal(err)
			}
			es.WaitForJobs()
			rig.settled(0)
			if got := len(transcriber.calls()); got != want {
				t.Errorf("after looking at page %s: %d transcribed, want %d", p, got, want)
			}
		}

		rig.commit(strokeAdd(page(1), stroke(10)))
		look(page(1), 0)
		rig.settled(testSettle / 2)
		rig.commit(strokeAdd(page(1), stroke(11)))
		look(page(1), 0)
		look(page(2), 1)

		rig.settled(testSettle)
		synctest.Wait()
		rig.settled(0)
		look(page(1), 2)
	})
}

// A smart image turned into a page keeps its id and its place, and the page is transcribed from the
// image where it is held.
func TestPageTranscripts_AnImageTurnedIntoAPageIsTranscribed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const id = "0198c1a0-0001-7000-8000-0000000000d3"
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
		block.RegisterProcessor(processors.NewSmartImageProcessor(block.BlockServices{}))
		uuid, err := rig.editor.NewDocument("Whiteboard", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		image := "sieve://" + uuid + "/whiteboard.jpg"
		if err := rig.editor.UpdateMarkdown(uuid, "Before\n\n```smart-image\nid: "+id+"\nsrc: "+image+"\nsummary: A whiteboard\n```\n\nAfter"); err != nil {
			t.Fatal(err)
		}
		view, err := json.Marshal(map[string]interface{}{"id": id, "src": image, "summary": "A whiteboard"})
		if err != nil {
			t.Fatal(err)
		}
		entries := []block.ContentEntry{{MIMEType: "sieve/" + block.KindSmartImage, Content: string(view)}}
		if _, _, err := rig.editor.CreateBlockFromEntries(uuid, KindInkPage, entries, block.ActionTransform, id); err != nil {
			t.Fatal(err)
		}
		rig.drained()
		blocks, err := rig.editor.Blocks(uuid)
		if err != nil {
			t.Fatal(err)
		}
		at := slices.IndexFunc(blocks, func(b domain.SieveBlock) bool { return b.ID == id })
		if at != 1 || len(blocks) != 3 || blocks[at].Kind != KindInkPage {
			t.Fatalf("the document holds %+v", blocks)
		}
		got := blocks[at]
		if got.StringAttr(AttrPageImage) != image || got.StringAttr(AttrTranscriptKey) != image || got.Status() != block.BlockStatusComplete ||
			got.StringAttr(AttrPageOrigin) != "" {
			t.Errorf("the page is %v", got.Attrs)
		}
		if calls := rig.transcriber.calls(); len(calls) != 1 || calls[0].String() != image {
			t.Errorf("transcribed %v", calls)
		}
	})
}

// A page made from an image, replayed, drops from the document's assets the SVGs of the transcript it
// held before, once the new one has landed on it. They are kept when the page has gone while it was
// transcribed, which undo may bring back. A pasted copy of the page names none of them: its diagrams are
// copies of themselves, drawn again into their own assets.
func TestPageTranscripts_AReplayedImagePageDropsOnlyTheSVGsNothingHolds(t *testing.T) {
	const id = "0198c1a0-0001-7000-8000-0000000000d4"
	for _, tc := range []struct {
		name string
		// during is done to the document uuid while the replay is being transcribed.
		during func(t *testing.T, rig *transcriptsRig, uuid string)
		kept   bool
	}{
		{"replayed", func(*testing.T, *transcriptsRig, string) {}, false},
		{"deleted while it was transcribed", func(t *testing.T, rig *transcriptsRig, uuid string) {
			if err := rig.editor.UpdateMarkdown(uuid, "Nothing here"); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"pasted as a copy, which draws its own diagrams", func(t *testing.T, rig *transcriptsRig, uuid string) {
			blocks, err := rig.editor.Blocks(uuid)
			if err != nil {
				t.Fatal(err)
			}
			pg, _ := block.GlobalRegistry().Find(blocks, id)
			view, err := json.Marshal(pg.Attrs)
			if err != nil {
				t.Fatal(err)
			}
			res := rig.editor.HandlePaste(uuid, []block.ContentEntry{{MIMEType: "sieve/" + KindInkPage, Content: string(view)}}, block.AppendIndex)
			if !res.IsBlock() || res.ID == id {
				t.Fatalf("pasted %+v", res)
			}
			after, err := rig.editor.Blocks(uuid)
			if err != nil {
				t.Fatal(err)
			}
			cp, _ := block.GlobalRegistry().Find(after, res.ID)
			for _, k := range block.GlobalRegistry().HeldAssets(*cp, domain.NewContainerAddress(uuid)) {
				if strings.HasPrefix(k, "transcript-"+id+"-") {
					t.Errorf("the copy names the page's SVG %s", k)
				}
			}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
				uuid, err := rig.editor.NewDocument("Whiteboard", "", nil)
				if err != nil {
					t.Fatal(err)
				}
				fence := "id: " + id + "\nimage: sieve://" + uuid + "/whiteboard.jpg\nstatus: " + block.BlockStatusComplete + "\n"
				if err := rig.editor.UpdateMarkdown(uuid, "```ink-page\n"+fence+"```"); err != nil {
					t.Fatal(err)
				}
				svgs := func() []string {
					keys, err := services.NewAssetService(rig.store, "").OwnedKeys(uuid)
					if err != nil {
						t.Fatal(err)
					}
					return slices.DeleteFunc(keys, func(k string) bool { return !strings.HasPrefix(k, "transcript-"+id+"-") })
				}
				if err := rig.editor.RetryBlockJob(uuid, id); err != nil {
					t.Fatal(err)
				}
				rig.drained()
				first := svgs()
				if len(first) == 0 {
					t.Fatal("the first transcript kept no SVG")
				}

				hold := make(chan struct{})
				rig.transcriber.set(func(f *fakeTranscriber) { f.hold = hold })
				if err := rig.editor.RetryBlockJob(uuid, id); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				tc.during(t, rig, uuid)
				close(hold)
				rig.drained()

				now := svgs()
				for _, k := range first {
					if slices.Contains(now, k) != tc.kept {
						t.Errorf("%s kept = %v, want %v; the document's SVGs are %v", k, !tc.kept, tc.kept, now)
					}
				}
				if len(rig.transcriber.calls()) != 2 {
					t.Errorf("transcribed %d times, want 2", len(rig.transcriber.calls()))
				}
			})
		})
	}
}
