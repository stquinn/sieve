package ink

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"sieve/ident"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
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

// transcriptEars records every change it is told of, as "{page} {status} running={bool}" read back
// at the moment it is told.
type transcriptEars struct {
	mu          sync.Mutex
	transcripts *PageTranscripts
	heard       []string
}

func (e *transcriptEars) TranscriptChanged(container string, page link.ID) {
	st, err := e.transcripts.Transcript(container, page)
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.heard = append(e.heard, err.Error())
		return
	}
	e.heard = append(e.heard, fmt.Sprintf("%s %s running=%t", page, st.Status, st.Running))
}

// heardEnd reports whether the last thing heard of page p is that no transcript of it is running.
func (e *transcriptEars) heardEnd(p link.ID) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := len(e.heard) - 1; i >= 0; i-- {
		if strings.HasPrefix(e.heard[i], p.String()+" ") {
			return strings.HasSuffix(e.heard[i], " running=false")
		}
	}
	return false
}

func (e *transcriptEars) told() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.heard...)
}

// transcriptsRig is an imagesRig whose pages are transcribed by a fake transcriber, their PlantUML drawn by a
// fake drawer, on the real job engine, with the diagram kind registered and a listener told.
type transcriptsRig struct {
	*imagesRig
	transcriber *fakeTranscriber
	plantuml    *fakePlantuml
	tracker     *services.JobTracker
	transcripts *PageTranscripts
	ears        *transcriptEars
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
	rig.transcripts = NewPageTranscripts(rig.svc, rig.images, rig.transcriber, rig.plantuml, block.NewDocumentCodec(block.GlobalRegistry()),
		services.NewJobEngine(nil, 2, rig.tracker))
	rig.ears = &transcriptEars{transcripts: rig.transcripts}
	rig.transcripts.Subscribe(rig.ears)
	return rig
}

// transcript is what is known of the transcript of p, failing on an error.
func (rig *transcriptsRig) transcript(p link.ID) Transcript {
	rig.t.Helper()
	st, err := rig.transcripts.Transcript(rig.uuid(), p)
	if err != nil {
		rig.t.Fatalf("Transcript(%s): %v", p, err)
	}
	return st
}

// transcribeAndWait starts transcribing p and waits for the transcript to end and for the listener to have
// heard it end, which it is told after the transcript is no longer running.
func (rig *transcriptsRig) transcribeAndWait(p link.ID) Transcript {
	rig.t.Helper()
	if _, err := rig.transcripts.Transcribe(rig.uuid(), p); err != nil {
		rig.t.Fatalf("Transcribe(%s): %v", p, err)
	}
	waitFor(rig.t, func() bool { return !rig.transcript(p).Running && rig.ears.heardEnd(p) })
	return rig.transcript(p)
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
	for _, a := range rig.container().Assets() {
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

// A page is transcribed once, on demand, in a job: what is known of it runs none → running → ready, the
// listener hears the transcript begin and end, the transcriber is shown the page's image, and the transcript
// is kept in its page with its key and status, its PlantUML SVG beside the log. Asking to transcribe
// a page already transcribed at its key, even of a Sieve started again, transcribes nothing; another page has
// no transcript of its own.
func TestPageTranscripts_TranscribesAPageOnDemandAndKeepsIt(t *testing.T) {
	rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed),
		pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
	if st := rig.transcript(page(1)); st.Status != TranscriptNone || st.Running || !st.Available || st.Blocks != nil || st.Failed != "" {
		t.Fatalf("before transcript: %+v", st)
	}
	key := rig.key(page(1))
	ready := rig.transcribeAndWait(page(1))
	if ready.Status != TranscriptReady || ready.Key != key || ready.Running || ready.Failed != "" {
		t.Fatalf("after transcribing: %+v", ready)
	}
	want := []string{
		`prose "# Kitchen\n\nTiles [?] by Friday.\n\n- grout\n- sealant"`,
		`diagram mermaid "flowchart TD\n  A --> B" COMPLETE`,
		`diagram plantuml "Alice -> Bob: hi" COMPLETE`,
	}
	if got := rig.shape(ready.Blocks); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("blocks\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if calls := rig.transcriber.calls(); len(calls) != 1 || calls[0].String() != "sieve://"+rig.uuid()+"/"+imageName(page(1), key) {
		t.Errorf("the transcriber was shown %v", calls)
	}
	if heard := rig.ears.told(); len(heard) != 2 || heard[0] != page(1).String()+" none running=true" ||
		heard[1] != page(1).String()+" ready running=false" {
		t.Errorf("the listener heard %v", heard)
	}
	svg := "transcript-" + page(1).String() + "-" + key + "-" + ready.Blocks[2].ID + ".svg"
	if assets := rig.transcriptAssets(); strings.Join(assets, " ") != svg {
		t.Errorf("assets %v", assets)
	}
	if ready.Blocks[2].StringAttr("svgAsset") != "sieve://"+rig.uuid()+"/"+svg || string(rig.asset(rig.container(), svg)) != "<svg>drawn</svg>" {
		t.Errorf("the PlantUML diagram's SVG is at %q", ready.Blocks[2].StringAttr("svgAsset"))
	}

	again, err := rig.transcripts.Transcribe(rig.uuid(), page(1))
	if err != nil || again.Status != TranscriptReady || again.Running || len(rig.transcriber.calls()) != 1 {
		t.Errorf("transcribe again: %+v, %v, %d transcripts", again, err, len(rig.transcriber.calls()))
	}
	restarted := NewPageTranscripts(NewInkService(nil, reopen(t, rig.st), rig.staging, nil, nil, nil), rig.images, rig.transcriber, rig.plantuml,
		block.NewDocumentCodec(block.GlobalRegistry()), services.NewJobEngine(nil, 1, nil))
	if st, err := restarted.Transcribe(rig.uuid(), page(1)); err != nil || st.Status != TranscriptReady || rig.shape(st.Blocks)[2] != want[2] {
		t.Errorf("after a restart: %+v, %v", st, err)
	}
	if st := rig.transcript(page(2)); st.Status != TranscriptNone {
		t.Errorf("page 2: %+v", st)
	}
	if _, err := rig.transcripts.Transcript(rig.uuid(), page(9)); !errors.Is(err, ErrNoSuchPage) {
		t.Errorf("a page the note does not have: %v", err)
	}
}

// sorted is names in order.
func (rig *transcriptsRig) sorted(names ...string) []string {
	sort.Strings(names)
	return names
}

// A page that changes after it was transcribed has a stale transcript, the old blocks still answered; read
// again, the earlier transcript's SVG is deleted while another page's is kept.
func TestPageTranscripts_APageThatChangedIsStaleUntilTranscribedAgain(t *testing.T) {
	rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed),
		pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)), strokeAdd(page(2), stroke(2)))
	old := rig.transcribeAndWait(page(1))
	other := rig.transcribeAndWait(page(2))

	rig.append(strokeAdd(page(1), stroke(3)))
	stale := rig.transcript(page(1))
	if stale.Status != TranscriptStale || stale.Key != old.Key || stale.Key == rig.key(page(1)) ||
		strings.Join(rig.shape(stale.Blocks), "\n") != strings.Join(rig.shape(old.Blocks), "\n") || stale.Blocks[0].ID != old.Blocks[0].ID {
		t.Fatalf("stale: %+v", stale)
	}

	fresh := rig.transcribeAndWait(page(1))
	if fresh.Status != TranscriptReady || fresh.Key != rig.key(page(1)) || len(rig.transcriber.calls()) != 3 {
		t.Fatalf("transcribe again: %+v, %d transcripts", fresh, len(rig.transcriber.calls()))
	}
	want := rig.sorted(
		"transcript-"+page(1).String()+"-"+fresh.Key+"-"+fresh.Blocks[2].ID+".svg",
		"transcript-"+page(2).String()+"-"+other.Key+"-"+other.Blocks[2].ID+".svg")
	if got := rig.transcriptAssets(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("assets\n%v\nwant\n%v", got, want)
	}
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
			rig.plantuml.mu.Lock()
			rig.plantuml.err = tc.drawFail
			rig.plantuml.mu.Unlock()
			blocks, err := rig.transcripts.blocks(rig.uuid(), page(1), key, domain.PageTranscript{Parts: tc.parts})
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
	}
}

// A transcript that fails keeps nothing, says why, and the listener hears it begin and end; read
// again, the failure is forgotten while the page is transcribed. Nothing connected that can draw is said
// in words the transcriber can act on.
func TestPageTranscripts_AFailedTranscriptKeepsNothingAndSaysWhy(t *testing.T) {
	for _, tc := range []struct {
		name          string
		noDraw        bool
		transcribeErr error
		want          string
	}{
		{"nothing can draw the page", true, nil, TranscriptNoDrawer},
		{"the transcriber fails", false, errors.New("the model timed out"), "The page could not be transcribed: the model timed out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
			if tc.noDraw {
				rig.transcripts.images = NewPageImages(rig.svc, nil)
			}
			rig.transcriber.set(func(f *fakeTranscriber) { f.err = tc.transcribeErr })
			failed := rig.transcribeAndWait(page(1))
			if failed.Status != TranscriptNone || failed.Failed != tc.want || failed.Running {
				t.Errorf("failed: %+v", failed)
			}
			if assets := rig.transcriptAssets(); len(assets) != 0 {
				t.Errorf("kept %v", assets)
			}
			if heard := rig.ears.told(); len(heard) != 2 || !strings.HasSuffix(heard[1], "none running=false") {
				t.Errorf("the listener heard %v", heard)
			}
			hold := make(chan struct{})
			rig.transcriber.set(func(f *fakeTranscriber) { f.err, f.hold = nil, hold })
			rig.transcripts.images = rig.images
			if st, _ := rig.transcripts.Transcribe(rig.uuid(), page(1)); !st.Running || st.Failed != "" {
				t.Errorf("transcript again: %+v", st)
			}
			close(hold)
			waitFor(t, func() bool { return rig.transcript(page(1)).Status == TranscriptReady })
		})
	}
}

// One transcript of a page runs at a time: asking again while it runs starts nothing. The job is
// named for the note and the page, in the AI pool.
func TestPageTranscripts_OneTranscriptOfAPageAtATime(t *testing.T) {
	rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
	hold := make(chan struct{})
	rig.transcriber.set(func(f *fakeTranscriber) { f.hold = hold })
	for i := 0; i < 3; i++ {
		if st, err := rig.transcripts.Transcribe(rig.uuid(), page(1)); err != nil || !st.Running {
			t.Fatalf("Transcribe %d: %+v, %v", i, st, err)
		}
	}
	waitFor(t, func() bool { return len(rig.tracker.Active()) == 1 })
	job := rig.tracker.Active()[0]
	if job.JobID != "transcribe-page:"+rig.uuid()+"/"+page(1).String() || job.Label != "Transcribing Ideas, page 1" || job.DocID != rig.uuid() || job.Category != "ai" {
		t.Errorf("the job is %+v", job)
	}
	close(hold)
	waitFor(t, func() bool { return !rig.transcript(page(1)).Running })
	if calls := rig.transcriber.calls(); len(calls) != 1 {
		t.Errorf("%d transcripts", len(calls))
	}
}

// While the AI's tier is dumb nothing can transcribe a page: what is known says so and why, and asking to
// transcribe starts nothing.
func TestPageTranscripts_NothingIsTranscribedWhileTheTierIsDumb(t *testing.T) {
	rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
	rig.transcriber.set(func(f *fakeTranscriber) { f.tier = domain.TierDumb })
	st, err := rig.transcripts.Transcribe(rig.uuid(), page(1))
	if err != nil || st.Available || st.Unavailable != TranscriptUnavailable || st.Running || st.Status != TranscriptNone {
		t.Errorf("transcribe while dumb: %+v, %v", st, err)
	}
	if len(rig.transcriber.calls()) != 0 || len(rig.ears.told()) != 0 {
		t.Errorf("%d transcripts, heard %v", len(rig.transcriber.calls()), rig.ears.told())
	}
}

// A document made from a page's transcript holds its blocks, ready or stale, and is called for the
// note and the page; a page with no transcript has none.
func TestPageTranscripts_ACopyIsTheTranscriptNamedForThePage(t *testing.T) {
	rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed),
		pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(2), stroke(1)))
	if _, _, err := rig.transcripts.Copy(rig.uuid(), page(2)); err == nil {
		t.Error("a page with no transcript was copied")
	}
	ready := rig.transcribeAndWait(page(2))
	rig.append(strokeAdd(page(2), stroke(2)))
	name, blocks, err := rig.transcripts.Copy(rig.uuid(), page(2))
	if err != nil || name != "Ideas — page 2" || strings.Join(rig.shape(blocks), "\n") != strings.Join(rig.shape(ready.Blocks), "\n") {
		t.Errorf("copy: %q, %v, %v", name, rig.shape(blocks), err)
	}
}

// pageAttrs are page p's attrs as its note's block is stored now.
func (rig *transcriptsRig) pageAttrs(p link.ID) map[string]interface{} {
	rig.t.Helper()
	pg, ok := rig.svc.storedPage(rig.uuid(), p)
	if !ok {
		rig.t.Fatalf("the block holds no page %s", p)
	}
	return pg.Attrs
}

// A transcript's status is kept in its page and moves running → ready, or running → failed keeping the
// earlier transcript; a page written on while its job ran ends due again, stale; a stale page whose key has
// not moved goes ready with no job.
func TestPageTranscripts_TheStatusIsKeptInThePage(t *testing.T) {
	rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
	hold := make(chan struct{})
	rig.transcriber.set(func(f *fakeTranscriber) { f.hold = hold })
	if _, err := rig.transcripts.Transcribe(rig.uuid(), page(1)); err != nil {
		t.Fatal(err)
	}
	if got := rig.pageAttrs(page(1))[AttrTranscriptStatus]; got != "running" {
		t.Errorf("status while the job runs = %v", got)
	}
	drawn := rig.key(page(1))
	waitFor(t, func() bool { return len(rig.transcriber.calls()) == 1 })
	rig.append(strokeAdd(page(1), stroke(2)))
	close(hold)
	waitFor(t, func() bool { return !rig.transcript(page(1)).Running })
	pg := rig.pageAttrs(page(1))
	if pg[AttrTranscriptStatus] != "stale" || pg[AttrTranscriptKey] != drawn || len(NewInkPageKind().Children(&domain.SieveBlock{Attrs: pg})) != 3 {
		t.Errorf("a page written on while its job ran: %v", pg)
	}

	rig.transcriber.set(func(f *fakeTranscriber) { f.hold, f.err = nil, errors.New("down") })
	failed := rig.transcribeAndWait(page(1))
	pg = rig.pageAttrs(page(1))
	if pg[AttrTranscriptStatus] != "failed" || pg[AttrTranscriptError] != "The page could not be transcribed: down" ||
		failed.Status != TranscriptStale || len(failed.Blocks) != 3 {
		t.Errorf("a failure: page %v, transcript %+v", pg, failed)
	}

	rig.transcriber.set(func(f *fakeTranscriber) { f.err = nil })
	rig.transcribeAndWait(page(1))
	if pg := rig.pageAttrs(page(1)); pg[AttrTranscriptStatus] != "ready" || pg[AttrTranscriptKey] != rig.key(page(1)) || pg[AttrTranscriptError] != nil {
		t.Errorf("transcribed again: %v", pg)
	}
	calls := len(rig.transcriber.calls())
	if err := rig.svc.updatePage(rig.uuid(), page(1), func(p *domain.SieveBlock) { p.Attrs[AttrTranscriptStatus] = "stale" }); err != nil {
		t.Fatal(err)
	}
	if st, err := rig.transcripts.Transcribe(rig.uuid(), page(1)); err != nil || st.Status != TranscriptReady || st.Running ||
		rig.pageAttrs(page(1))[AttrTranscriptStatus] != "ready" || len(rig.transcriber.calls()) != calls {
		t.Errorf("a stale page at its key: %+v, %v, %d calls", st, err, len(rig.transcriber.calls()))
	}
}

// A page nothing could be read from is transcribed: it is ready at its key and not asked about again
// until it changes, when it is stale like any other.
func TestPageTranscripts_APageWithNothingToReadIsTranscribedOnce(t *testing.T) {
	rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
	rig.transcriber.set(func(f *fakeTranscriber) { f.transcript = domain.PageTranscript{} })
	for range 2 {
		if st := rig.transcribeAndWait(page(1)); st.Status != TranscriptReady || st.Key != rig.key(page(1)) || len(st.Blocks) != 0 {
			t.Fatalf("a page with nothing on it: %+v", st)
		}
	}
	if calls := rig.transcriber.calls(); len(calls) != 1 {
		t.Errorf("the transcriber was asked %d times of one page", len(calls))
	}
	rig.append(strokeAdd(page(1), stroke(2)))
	if err := rig.replica.Settle(); err != nil {
		t.Fatal(err)
	}
	if st, stored := rig.transcript(page(1)), rig.pageAttrs(page(1))[AttrTranscriptStatus]; st.Status != TranscriptStale || stored != "stale" {
		t.Errorf("written on since: %s, stored %v", st.Status, stored)
	}
}

// A note's title changed on the tablet leaves its pages as they were drawn, so their transcripts are
// ready, whatever the stored status says, and transcribing one again asks for nothing.
func TestPageTranscripts_ARenamedNoteKeepsItsTranscriptsReady(t *testing.T) {
	rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
	was := rig.transcribeAndWait(page(1))
	rig.append(header("Kitchen"))
	if st := rig.transcript(page(1)); st.Status != TranscriptReady || st.Key != was.Key {
		t.Errorf("after a rename: %+v", st)
	}
	if _, err := rig.transcripts.Transcribe(rig.uuid(), page(1)); err != nil || len(rig.transcriber.calls()) != 1 {
		t.Errorf("transcribed again: %v, %d calls", err, len(rig.transcriber.calls()))
	}
	if stored := rig.pageAttrs(page(1))[AttrTranscriptStatus]; stored != "ready" {
		t.Errorf("stored status %v", stored)
	}
}

// The replica's saves, transcripts being kept, images being named, the opening pass and readers run
// together and all finish: an edit passed to Update takes no lock the replica holds while it calls it.
// No page that changed after it was transcribed is left ready.
func TestPageTranscripts_ReplicaSavesAndTranscriptsRunTogether(t *testing.T) {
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
		if _, err := rig.transcripts.Transcribe(rig.uuid(), at(i)); err != nil {
			t.Errorf("Transcribe: %v", err)
		}
	})
	repeat(40, func(i int) {
		if _, err := rig.images.Image(context.Background(), rig.uuid(), i%2); err != nil {
			t.Errorf("Image: %v", err)
		}
	})
	repeat(10, func(int) { rig.transcripts.Reconcile() })
	repeat(40, func(i int) { rig.svc.noteAttrs(rig.uuid()) })
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Fatal("the replica and the transcripts wait on each other")
	}
	waitFor(t, func() bool { return !rig.transcript(page(1)).Running && !rig.transcript(page(2)).Running })
	if err := rig.replica.Settle(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []link.ID{page(1), page(2)} {
		pg := rig.pageAttrs(p)
		if status := pg[AttrTranscriptStatus]; status == "running" || (status == "ready" && pg[AttrTranscriptKey] != rig.key(p)) {
			t.Errorf("page %s ends %v at key %v, its key now %s", p, status, pg[AttrTranscriptKey], rig.key(p))
		}
	}
}

// The pass made when a library opens moves an older Sieve's transcript files into their pages, with their
// block ids, ready at the page's key and stale at an older one, preferring the file at the page's key, and
// then deletes them; it deletes a page's leftover files, leaves a file that does not parse or names no page
// of the note, gives a page its image file, sets a page left running due again, and a second pass writes
// nothing. A pass whose save fails deletes no file.
func TestPageTranscripts_ReconcileMovesKeptTranscriptsIntoTheirPages(t *testing.T) {
	rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageAdd(page(2), 1, nil, link.BoundsFixed),
		pageAdd(page(3), 2, nil, link.BoundsFixed), pageAdd(page(4), 3, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
	kept := func(p link.ID, key, text string) (string, []byte) {
		body := fmt.Sprintf(`{"key":%q,"blocks":[{"id":"019a0000-0000-7000-8000-0000000000%s","kind":"prose","attrs":{"content":%q}}]}`,
			key, p.String()[34:], text)
		return "transcript-" + p.String() + "-" + key + ".json", []byte(body)
	}
	c := rig.container()
	save := func(name string, body []byte) {
		t.Helper()
		if _, err := rig.containers.SaveAsset(c, name, body); err != nil {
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
	if err := rig.svc.updatePage(rig.uuid(), page(3), func(p *domain.SieveBlock) { p.Attrs[AttrTranscriptStatus] = "running" }); err != nil {
		t.Fatal(err)
	}
	if err := rig.svc.updatePage(rig.uuid(), page(4), func(p *domain.SieveBlock) {
		p.SetElements(AttrTranscript, transcript)
		p.Attrs[AttrTranscriptKey] = "4444444444444444"
		p.Attrs[AttrTranscriptStatus] = "running"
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
		blocks[0].ID != "019a0000-0000-7000-8000-000000000011" || p1[AttrTranscriptKey] != key1 || p1[AttrTranscriptStatus] != "ready" {
		t.Errorf("page 1: %v", p1)
	}
	if p2[AttrTranscriptStatus] != "stale" || p2[AttrTranscriptKey] != "0000000000000000" || p2[AttrTranscriptKey] == key2 {
		t.Errorf("page 2: %v", p2)
	}
	if _, has := p3[AttrTranscriptStatus]; has {
		t.Errorf("page 3, left running with no transcript: %v", p3)
	}
	if p4[AttrTranscriptStatus] != "stale" || p4[AttrPageImage] != domain.NewLeafAddress(rig.uuid(), image).String() {
		t.Errorf("page 4: %v", p4)
	}
	if got, want := rig.transcriptAssets(), rig.sorted(broken, stray); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("assets left %v, want %v", got, want)
	}

	version := rig.container().Version()
	rig.transcripts.Reconcile()
	if v := rig.container().Version(); v != version {
		t.Errorf("a second pass wrote the block: version %d → %d", version, v)
	}
}

// The opening pass puts right a page a record marked stale without changing it: a stale page whose
// transcript is of its key now is ready, and one whose page changed since stays stale.
func TestPageTranscripts_ReconcileReadiesAStalePageAtItsKey(t *testing.T) {
	rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageAdd(page(2), 1, nil, link.BoundsFixed),
		strokeAdd(page(1), stroke(1)))
	transcript := domain.Elements{domain.NewSieveBlock("prose", "", map[string]interface{}{"content": "own"})}
	for p, key := range map[link.ID]string{page(1): rig.key(page(1)), page(2): "0000000000000000"} {
		if err := rig.svc.updatePage(rig.uuid(), p, func(pg *domain.SieveBlock) {
			pg.SetElements(AttrTranscript, transcript)
			pg.Attrs[AttrTranscriptKey] = key
			pg.Attrs[AttrTranscriptStatus] = "stale"
		}); err != nil {
			t.Fatal(err)
		}
	}

	rig.transcripts.Reconcile()

	if p1 := rig.pageAttrs(page(1)); p1[AttrTranscriptStatus] != "ready" {
		t.Errorf("a stale page at its key: %v", p1[AttrTranscriptStatus])
	}
	if p2 := rig.pageAttrs(page(2)); p2[AttrTranscriptStatus] != "stale" {
		t.Errorf("a stale page that changed: %v", p2[AttrTranscriptStatus])
	}
}

// A page's kind, given the transcripts, transcribes the page when its job is asked again; while no AI
// is configured it refuses, and nothing is stored on the page.
func TestInkPageKind_RetryTranscribesThePageWhileAnAIIsConfigured(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tier   domain.Tier
		err    error
		status string
	}{
		{"with an AI", domain.TierSmart, nil, "ready"},
		{"without one", domain.TierDumb, ErrNoTranscriber, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
			rig.transcriber.set(func(f *fakeTranscriber) { f.tier = tc.tier })
			kind := NewInkPageKind().TranscribedBy(rig.transcripts)
			if err := kind.RetryOwnJob(rig.uuid(), domain.SieveBlock{ID: page(1).String(), Kind: KindInkPage}); !errors.Is(err, tc.err) {
				t.Fatalf("RetryOwnJob = %v, want %v", err, tc.err)
			}
			rig.drained()
			if got, _ := rig.pageAttrs(page(1))[AttrTranscriptStatus].(string); got != tc.status {
				t.Errorf("the page is %q, want %q", got, tc.status)
			}
		})
	}
	if err := NewInkPageKind().RetryOwnJob("x", domain.SieveBlock{ID: page(1).String()}); !errors.Is(err, ErrNoTranscriber) {
		t.Errorf("a kind with no transcripts: %v", err)
	}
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
	settings := state.LoadSettings()
	settings.Ink = settings.Ink.WithAutoTranscribe(auto)
	if err := state.SaveSettings(settings); err != nil {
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

// drained waits until no job is queued or running and every transcript has ended, which is after its
// job has left the tracker.
func (rig *transcriptsRig) drained() {
	rig.t.Helper()
	waitFor(rig.t, func() bool {
		rig.transcripts.mu.Lock()
		running := len(rig.transcripts.running)
		rig.transcripts.mu.Unlock()
		return running+len(rig.tracker.Active())+len(rig.tracker.Queued()) == 0
	})
}

// A page is due a transcript without being asked, by either trigger, when it has ink and its stored
// status is absent or stale; a ready, running or failed page, or one with no ink, is not. The
// note's other page is ready, so a settled note transcribes only the page under test.
func TestPageTranscripts_TranscribesADuePageWithoutBeingAsked(t *testing.T) {
	for _, tc := range []struct {
		name      string
		page      link.ID
		status    TranscriptStatus
		submitted bool
	}{
		{"absent, with ink", page(1), "", true},
		{"stale, with ink", page(1), TranscriptStale, true},
		{"ready", page(1), TranscriptReady, false},
		{"running", page(1), TranscriptRunning, false},
		{"failed", page(1), TranscriptFailed, false},
		{"no ink", page(2), "", false},
	} {
		for _, tr := range autoTriggers {
			t.Run(tr.name+"/"+tc.name, func(t *testing.T) {
				rig := newAutoRig(t, true, domain.TierSmart, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed),
					pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
				set := map[link.ID]TranscriptStatus{tc.page: tc.status}
				if tc.page != page(1) {
					set[page(1)] = TranscriptReady
				}
				for p, status := range set {
					if status == "" {
						continue
					}
					if err := rig.svc.updatePage(rig.uuid(), p, func(pg *domain.SieveBlock) {
						pg.Attrs[AttrTranscriptStatus] = string(status)
						pg.Attrs[AttrTranscriptKey] = "earlier"
					}); err != nil {
						t.Fatal(err)
					}
				}
				if !tr.fire(rig, tc.page) {
					t.Error("a settled note was not dealt with")
				}
				rig.drained()
				if got := len(rig.transcriber.calls()) == 1; got != tc.submitted {
					t.Errorf("transcribed %d times, want submitted=%t", len(rig.transcriber.calls()), tc.submitted)
				}
				if !tc.submitted {
					if got := rig.pageAttrs(tc.page)[AttrTranscriptStatus]; got != nil && got != string(tc.status) {
						t.Errorf("status became %v, want %q kept", got, tc.status)
					}
				}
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
				if got, ok := rig.pageAttrs(page(1))[AttrTranscriptStatus]; ok {
					t.Errorf("the page's status became %v", got)
				}
			})
		}
	}
}

// A settled note has transcribed only what was written on since it was last handed on, and what has a
// transcript that is out of date: one stroke in an old notebook does not transcribe the whole of it. A
// new title or ruling writes on no page. A page written on while it is being transcribed leaves the note
// due. A page the block does not hold is not transcribed.
func TestPageTranscripts_ASettledNoteLeavesTheRestOfAnOldNotebook(t *testing.T) {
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
	waitFor(t, func() bool { return len(rig.transcriber.calls()) == calls+1 })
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
	if _, err := rig.containers.Update(rig.uuid(), func(b *domain.SieveBlock) {
		note := b.Attrs["note"].(map[string]interface{})
		pages := note["pages"].([]interface{})
		note["pages"] = append([]interface{}{pages[0]}, pages[2:]...)
	}); err != nil {
		t.Fatal(err)
	}
	settled(last)
}

// A page open in Sieve while it is being written on is left until its note settles, and is then
// transcribed once; another page of the same note is transcribed when it is looked at.
func TestPageTranscripts_APageBeingWrittenOnWaitsForItsNoteToSettle(t *testing.T) {
	rig := newNamerRig(t, header("Live"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)),
		pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(2), stroke(2)))
	transcriber := &fakeTranscriber{tier: domain.TierSmart, transcript: theTranscript}
	block.RegisterProcessor(processors.NewDiagramProcessor(block.BlockServices{}))
	transcripts := NewPageTranscripts(rig.svc, rig.images, transcriber, &fakePlantuml{}, block.NewDocumentCodec(block.GlobalRegistry()), rig.engine)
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
	waitFor(t, func() bool { return len(transcriber.calls()) == 2 })
	rig.settled(0)
	look(page(1), 2)
}
