package notebook

import (
	"context"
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
	"time"

	"sieve/ident"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
	"sieve/sieve/services"
)

// fakeTranscriber answers every page with transcript, or err. While during is set it runs inside each
// transcript before it answers.
type fakeTranscriber struct {
	mu         sync.Mutex
	tier       domain.Tier
	transcript domain.PageTranscript
	err        error
	during     func()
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
	during, transcript, err := f.during, f.transcript, f.err
	f.mu.Unlock()
	if during != nil {
		during()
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

// fakePageJobs is the job framework as the transcripts see it (PageJobs). It records the page of each
// job asked for and each container whose jobs are recovered. RetryBlockJob answers err, and while that
// is nil makes the notebook's page PENDING as the framework does, its createdAt now and its error
// cleared. Blocks answers what held holds of a container. A job runs only when a test runs it (run,
// runHeld, runAsked), as kind describes it, a notebook's page landing through notes.
type fakePageJobs struct {
	t     *testing.T
	notes *notebookService
	kind  InkPageKind

	mu        sync.Mutex
	err       error
	asked     []string
	recovered []string
	held      map[string][]domain.SieveBlock
}

func (f *fakePageJobs) RetryBlockJob(uuid, id string) error {
	f.mu.Lock()
	f.asked = append(f.asked, id)
	err := f.err
	f.mu.Unlock()
	if err != nil {
		return err
	}
	p, err := link.ParseID(id)
	if err != nil {
		return err
	}
	return f.notes.updatePage(uuid, p, func(pg *domain.SieveBlock) {
		pg.Attrs["status"] = string(domain.BlockStatusPending)
		pg.Attrs["createdAt"] = time.Now().UTC().Format(time.RFC3339)
		pg.Attrs["error"] = ""
	})
}

func (f *fakePageJobs) RecoverJobs(uuid string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recovered = append(f.recovered, uuid)
}

func (f *fakePageJobs) Blocks(uuid string) ([]domain.SieveBlock, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	blocks, ok := f.held[uuid]
	if !ok {
		return nil, fmt.Errorf("no container %s", uuid)
	}
	return slices.Clone(blocks), nil
}

// take is the page of every job asked for since it was last asked.
func (f *fakePageJobs) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.asked
	f.asked = nil
	return out
}

// hold makes blocks what container uuid holds.
func (f *fakePageJobs) hold(uuid string, blocks ...domain.SieveBlock) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.held == nil {
		f.held = map[string][]domain.SieveBlock{}
	}
	f.held[uuid] = blocks
}

// runJob runs job, the job of a page, as the job framework runs it: its Work; when that succeeds, its
// Apply landed by land; and then its Settled. It answers what Work failed with.
func (f *fakePageJobs) runJob(job *block.ProcessorJob, land func(apply func(*domain.SieveBlock))) error {
	result, err := job.Job.Run()
	if err == nil {
		land(func(blk *domain.SieveBlock) { job.Apply(result, blk) })
	}
	if job.Settled != nil {
		job.Settled()
	}
	return err
}

// run runs the job of page p of notebook uuid, as stored now, its Apply landing on the page as stored
// then. It may be called from any goroutine, so it reports a failure to land without stopping the test.
func (f *fakePageJobs) run(uuid string, p link.ID) error {
	pg, ok := f.notes.storedPage(uuid, p)
	if !ok {
		return fmt.Errorf("no page %s", p)
	}
	job := f.kind.DescribeJob(block.JobContext{UUID: uuid, Block: &pg})
	return f.runJob(job, func(apply func(*domain.SieveBlock)) {
		if err := f.notes.updatePage(uuid, p, apply); err != nil {
			f.t.Errorf("landing the job of page %s: %v", p, err)
		}
	})
}

// runHeld runs the job of pg, a page held in container uuid, which is no notebook: its Apply lands on
// pg, which is then all uuid holds.
func (f *fakePageJobs) runHeld(uuid string, pg *domain.SieveBlock) error {
	job := f.kind.DescribeJob(block.JobContext{UUID: uuid, Block: pg})
	return f.runJob(job, func(apply func(*domain.SieveBlock)) {
		apply(pg)
		f.hold(uuid, *pg)
	})
}

// runAsked runs the job of every page of notebook uuid asked for since take was last asked, failing on
// an error.
func (f *fakePageJobs) runAsked(uuid string) {
	f.t.Helper()
	for _, id := range f.take() {
		p, err := link.ParseID(id)
		if err != nil {
			f.t.Fatal(err)
		}
		if err := f.run(uuid, p); err != nil {
			f.t.Fatalf("the job of page %s: %v", id, err)
		}
	}
}

// fakeDocumentAssets keeps the assets of containers that are no notebook in memory.
type fakeDocumentAssets struct {
	mu   sync.Mutex
	kept map[string]map[string][]byte
}

func (f *fakeDocumentAssets) Save(owner, key string, data []byte) (*domain.ImageAsset, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.kept == nil {
		f.kept = map[string]map[string][]byte{}
	}
	if f.kept[owner] == nil {
		f.kept[owner] = map[string][]byte{}
	}
	f.kept[owner][key] = data
	return &domain.ImageAsset{}, nil
}

func (f *fakeDocumentAssets) Delete(owner, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.kept[owner], key)
	return nil
}

// keys are the keys of the assets owner keeps, sorted.
func (f *fakeDocumentAssets) keys(owner string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for k := range f.kept[owner] {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// transcriptsRig is an imagesRig whose pages are transcribed by a fake transcriber, their PlantUML drawn by a
// fake drawer, with the diagram kind registered. The job framework is a fakePageJobs, and the SVGs of a
// page held in a document are kept by a fakeDocumentAssets.
type transcriptsRig struct {
	*imagesRig
	transcriber *fakeTranscriber
	plantuml    *fakePlantuml
	jobs        *fakePageJobs
	assets      *fakeDocumentAssets
	transcripts *PageTranscripts
}

// theTranscript is what the fake transcriber reads off every page.
var theTranscript = domain.PageTranscript{Parts: []domain.TranscriptPart{
	{Type: domain.TranscriptPartText, Markdown: "# Kitchen\n\nTiles [?] by Friday.\n\n- grout\n- sealant"},
	{Type: domain.TranscriptPartDiagram, Language: "mermaid", Source: "flowchart TD\n  A --> B"},
	{Type: domain.TranscriptPartDiagram, Language: "plantuml", Source: "Alice -> Bob: hi"},
}, Tags: []string{" Kitchen ", "renovation", "kitchen"}}

func newTranscriptsRig(t *testing.T, records ...link.Record) *transcriptsRig {
	t.Helper()
	rig := &transcriptsRig{imagesRig: newImagesRig(t, records...), transcriber: &fakeTranscriber{tier: domain.TierSmart, transcript: theTranscript},
		plantuml: &fakePlantuml{}, assets: &fakeDocumentAssets{}}
	rig.jobs = &fakePageJobs{t: t, notes: rig.svc}
	reg := newTestRegistry()
	rig.transcripts = newPageTranscripts(rig.svc, rig.images, rig.transcriber, rig.plantuml, block.NewDocumentCodec(reg), rig.jobs,
		rig.assets)
	rig.jobs.kind = NewInkPageKind(reg).transcribedBy(rig.transcripts)
	return rig
}

// ask asks for p to be transcribed, failing on an error.
func (rig *transcriptsRig) ask(p link.ID) {
	rig.t.Helper()
	if err := rig.transcripts.ask(rig.uuid(), p); err != nil {
		rig.t.Fatalf("ask(%s): %v", p, err)
	}
}

// run runs the job of p, failing on an error.
func (rig *transcriptsRig) run(p link.ID) {
	rig.t.Helper()
	if err := rig.jobs.run(rig.uuid(), p); err != nil {
		rig.t.Fatalf("the job of page %s: %v", p, err)
	}
}

// transcribe asks for p to be transcribed, runs every job that asked for, and answers the page as
// stored then.
func (rig *transcriptsRig) transcribe(p link.ID) domain.SieveBlock {
	rig.t.Helper()
	rig.ask(p)
	rig.jobs.runAsked(rig.uuid())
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
func (rig *transcriptsRig) status(p link.ID) domain.BlockStatus {
	pg := rig.page(p)
	return newTestPageKind().Status(&pg)
}

// blocksOf are the blocks of pg's transcript, in order.
func (rig *transcriptsRig) blocksOf(pg domain.SieveBlock) []domain.SieveBlock {
	var out []domain.SieveBlock
	for _, b := range newTestPageKind().Children(&pg) {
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
			out = append(out, fmt.Sprintf("diagram %s %q %s", b.StringAttr("diagramType"), b.StringAttr("source"), b.Status()))
		default:
			out = append(out, fmt.Sprintf("%s %q", b.Kind, b.Content()))
		}
	}
	return out
}

// sorted is names in order.
func (rig *transcriptsRig) sorted(names ...string) []string {
	sort.Strings(names)
	return names
}

// A page is transcribed on demand as its job: asked for, the page, COMPLETE with no transcript, has its
// job asked for; run, the job shows the transcriber the page's image and keeps the transcript in its
// page with its key, COMPLETE, its PlantUML SVG beside the log. Asking for a page already transcribed
// at its key, even of a Sieve started again, asks for no job; the job run again transcribes it again.
// Another page has no transcript of its own, and a page the note does not have is ErrNoSuchPage.
func TestPageTranscripts_TranscribesAPageOnDemandAndKeepsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed),
			pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
		if pg := rig.page(page(1)); rig.status(page(1)) != domain.BlockStatusComplete || newTestPageKind().Transcribed(&pg) {
			t.Fatalf("before transcript: %v", pg.Attrs)
		}
		key := rig.key(page(1))
		rig.ask(page(1))
		if asked := rig.jobs.take(); !slices.Equal(asked, []string{page(1).String()}) || len(rig.transcriber.calls()) != 0 {
			t.Fatalf("asked for %v, %d transcripts", asked, len(rig.transcriber.calls()))
		}
		rig.run(page(1))
		ready := rig.page(page(1))
		blocks := rig.blocksOf(ready)
		if rig.status(page(1)) != domain.BlockStatusComplete || ready.StringAttr(AttrTranscriptKey) != key || ready.Attrs["error"] != nil {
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
		if tags := newTestPageKind().SearchTags(&ready); !slices.Equal(tags, []string{"kitchen", "renovation"}) {
			t.Errorf("the page is tagged %q", tags)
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

		rig.ask(page(1))
		if again := rig.page(page(1)); len(rig.jobs.take()) != 0 || rig.status(page(1)) != domain.BlockStatusComplete ||
			again.Attrs["createdAt"] != ready.Attrs["createdAt"] {
			t.Errorf("asked again: %v", again.Attrs)
		}
		reopened := reopen(t, rig.st)
		if pg, ok := reopened.storedPage(rig.uuid(), page(1)); !ok || !slices.Equal(newTestPageKind().SearchTags(&pg), []string{"kitchen", "renovation"}) {
			t.Errorf("read again from its file the page is tagged %q", newTestPageKind().SearchTags(&pg))
		}
		restarted := newPageTranscripts(reopened, rig.images, rig.transcriber, rig.plantuml,
			block.NewDocumentCodec(reopened.registry), rig.jobs, nil)
		if err := restarted.ask(rig.uuid(), page(1)); err != nil || len(rig.jobs.take()) != 0 {
			t.Errorf("after a restart: %v", err)
		}
		if pg := rig.page(page(2)); newTestPageKind().Transcribed(&pg) {
			t.Errorf("page 2: %v", pg.Attrs)
		}
		if err := rig.transcripts.ask(rig.uuid(), page(9)); !errors.Is(err, ErrNoSuchPage) {
			t.Errorf("a page the note does not have: %v", err)
		}
		rig.transcriber.set(func(f *fakeTranscriber) { f.transcript.Tags = nil })
		rig.run(page(1))
		replayed := rig.page(page(1))
		if rig.status(page(1)) != domain.BlockStatusComplete || len(rig.transcriber.calls()) != 2 ||
			replayed.StringAttr(AttrTranscriptKey) != key || len(rig.blocksOf(replayed)) != len(want) {
			t.Errorf("run again: %v, %d transcripts", replayed.Attrs, len(rig.transcriber.calls()))
		}
		if _, tagged := replayed.Attrs[AttrPageTags]; tagged {
			t.Errorf("a transcript that answered no tags left the page tagged %v", replayed.Attrs[AttrPageTags])
		}
	})
}

// A page written on after it was transcribed waits to be transcribed again, PENDING, its transcript
// kept, the old blocks still answered; transcribed again, the earlier transcript's SVG is deleted while
// another page's is kept.
func TestPageTranscripts_APageThatChangedWaitsUntilTranscribedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed),
			pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)), strokeAdd(page(2), stroke(2)))
		old := rig.transcribe(page(1))
		other := rig.transcribe(page(2))

		rig.append(strokeAdd(page(1), stroke(3)))
		if err := rig.replica.Settle(); err != nil {
			t.Fatal(err)
		}
		stale := rig.page(page(1))
		if rig.status(page(1)) != domain.BlockStatusPending || stale.StringAttr(AttrTranscriptKey) != old.StringAttr(AttrTranscriptKey) ||
			stale.StringAttr(AttrTranscriptKey) == rig.key(page(1)) ||
			strings.Join(rig.shape(rig.blocksOf(stale)), "\n") != strings.Join(rig.shape(rig.blocksOf(old)), "\n") ||
			rig.blocksOf(stale)[0].ID != rig.blocksOf(old)[0].ID {
			t.Fatalf("written on since: %v", stale.Attrs)
		}

		fresh := rig.transcribe(page(1))
		if rig.status(page(1)) != domain.BlockStatusComplete || fresh.StringAttr(AttrTranscriptKey) != rig.key(page(1)) || len(rig.transcriber.calls()) != 3 {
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

// A job that fails keeps nothing: its Work fails in words the transcriber can act on, nothing lands on
// the page and no SVG is kept. Nothing connected that can draw is said as TranscriptNoDrawer.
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
					rig.transcripts.images = newPageImages(rig.svc, nil)
				}
				rig.transcriber.set(func(f *fakeTranscriber) { f.err = tc.transcribeErr })
				if err := rig.jobs.run(rig.uuid(), page(1)); err == nil || err.Error() != tc.want {
					t.Errorf("the job failed with %v, want %q", err, tc.want)
				}
				if failed := rig.page(page(1)); newTestPageKind().Transcribed(&failed) {
					t.Errorf("failed: %v", failed.Attrs)
				}
				if assets := rig.transcriptAssets(); len(assets) != 0 {
					t.Errorf("kept %v", assets)
				}
			})
		})
	}
}

// A page made from an image, held in a container that is no notebook and naming no origin, is
// transcribed where it is held, from that image, whatever transcript it holds: the job, "Transcribing
// an image", shows the transcriber the image and lands the transcript at the image's address as the
// page's key, its diagrams' SVGs kept in the container's assets. A page with no image has a job that
// fails with TranscriptNothingToRead and lands nothing.
func TestPageTranscripts_APageMadeFromAnImageIsTranscribedWhereItIsHeld(t *testing.T) {
	const id = "0198c1a0-0001-7000-8000-0000000000d1"
	for _, tc := range []struct {
		name    string
		key     string
		noImage bool
		wantErr string
	}{
		{"with its image", "", false, ""},
		{"with its image, its transcript current", "{image}", false, ""},
		{"with no image", "", true, TranscriptNothingToRead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
				doc := ident.New()
				image := "sieve://" + doc + "/photo.png"
				pg := domain.SieveBlock{ID: id, Kind: KindInkPage, Attrs: map[string]interface{}{"id": id, "status": string(domain.BlockStatusComplete)}}
				if !tc.noImage {
					pg.Attrs[AttrPageImage] = image
				}
				if tc.key != "" {
					pg.Attrs[AttrTranscriptKey] = strings.ReplaceAll(tc.key, "{image}", image)
				}
				if job := rig.transcripts.job("job", doc, pg); job == nil || job.Label != "Transcribing an image" {
					t.Fatalf("the job is %+v", job)
				}
				err := rig.jobs.runHeld(doc, &pg)
				calls := rig.transcriber.calls()
				if tc.wantErr != "" {
					if err == nil || err.Error() != tc.wantErr || len(calls) != 0 || newTestPageKind().Transcribed(&pg) {
						t.Errorf("the job failed with %v, transcribed %v: %v", err, calls, pg.Attrs)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if pg.StringAttr(AttrTranscriptKey) != image || len(rig.blocksOf(pg)) != len(theTranscript.Parts) || pg.Status() != domain.BlockStatusComplete {
					t.Errorf("the page is %v", pg.Attrs)
				}
				if len(calls) != 1 || calls[0].String() != image {
					t.Errorf("transcribed %v, want %s", calls, image)
				}
				keys := rig.assets.keys(doc)
				if len(keys) != 1 || !strings.HasPrefix(keys[0], "transcript-"+id+"-") || !strings.HasSuffix(keys[0], ".svg") {
					t.Errorf("the container's assets are %v, want the transcript's SVG", keys)
				}
			})
		})
	}
}

// A page made from an image, transcribed again, drops from its container's assets the SVGs of the
// transcript it held before, once the new one has landed on it, and keeps the new one's.
func TestPageTranscripts_AnImagePageTranscribedAgainDropsTheSVGsNothingHolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const id = "0198c1a0-0001-7000-8000-0000000000d4"
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
		doc := ident.New()
		pg := domain.SieveBlock{ID: id, Kind: KindInkPage, Attrs: map[string]interface{}{"id": id, AttrPageImage: "sieve://" + doc + "/whiteboard.jpg",
			"status": string(domain.BlockStatusComplete)}}
		if err := rig.jobs.runHeld(doc, &pg); err != nil {
			t.Fatal(err)
		}
		first := rig.assets.keys(doc)
		if len(first) == 0 {
			t.Fatal("the first transcript kept no SVG")
		}
		if err := rig.jobs.runHeld(doc, &pg); err != nil {
			t.Fatal(err)
		}
		now := rig.assets.keys(doc)
		for _, k := range first {
			if slices.Contains(now, k) {
				t.Errorf("%s was kept; the container's SVGs are %v", k, now)
			}
		}
		held := rig.svc.registry.HeldAssets(pg, domain.NewContainerAddress(doc))
		if len(now) != 1 || !slices.Contains(held, now[0]) {
			t.Errorf("the container's SVGs are %v, the page holds %v", now, held)
		}
	})
}

// A page's job is named for its note and the page, in the AI pool. Asking for a page whose job is
// running already is no failure; any other refusal of the job is the ask's.
func TestPageTranscripts_APagesJobIsNamedForItsNoteAndPage(t *testing.T) {
	rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
	if job := rig.transcripts.job("job", rig.uuid(), rig.page(page(1))); job.Label != "Transcribing Ideas, page 1" || job.Category != block.CategoryAI {
		t.Errorf("the job is %q in %q", job.Label, job.Category)
	}
	refused := errors.New("refused")
	for _, tc := range []struct {
		refusal, want error
	}{
		{block.ErrJobRunning, nil},
		{refused, refused},
	} {
		rig.jobs.mu.Lock()
		rig.jobs.err = tc.refusal
		rig.jobs.mu.Unlock()
		if err := rig.transcripts.ask(rig.uuid(), page(1)); !errors.Is(err, tc.want) {
			t.Errorf("asked while the job is refused with %v: %v, want %v", tc.refusal, err, tc.want)
		}
	}
}

// A page is transcribed while an AI is configured: asked for, its job is asked for; admitted
// (InkPageKind.AdmitJob), its job may run; run, it lands a transcript. While the AI's tier is dumb
// nothing can transcribe it: the ask and the admission are ErrNoTranscriber, no job is asked for,
// nothing is stored, and a job run all the same fails saying so.
func TestPageTranscripts_APageIsTranscribedWhileAnAIIsConfigured(t *testing.T) {
	for _, tc := range []struct {
		name string
		tier domain.Tier
		err  error
	}{
		{"with an AI", domain.TierSmart, nil},
		{"without one", domain.TierDumb, ErrNoTranscriber},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
				rig.transcriber.set(func(f *fakeTranscriber) { f.tier = tc.tier })
				version := rig.notebook().Version()
				if err := rig.transcripts.ask(rig.uuid(), page(1)); !errors.Is(err, tc.err) {
					t.Errorf("ask = %v, want %v", err, tc.err)
				}
				if asked := rig.jobs.take(); (len(asked) == 1) != (tc.err == nil) {
					t.Errorf("asked for %v", asked)
				}
				if err := rig.jobs.kind.AdmitJob(rig.uuid(), rig.page(page(1))); !errors.Is(err, tc.err) {
					t.Errorf("AdmitJob = %v, want %v", err, tc.err)
				}
				if tc.err != nil && rig.notebook().Version() != version {
					t.Errorf("version %d → %d", version, rig.notebook().Version())
				}
				if err := rig.jobs.run(rig.uuid(), page(1)); (err == nil) != (tc.err == nil) ||
					(err != nil && err.Error() != "The page could not be transcribed: "+tc.err.Error()) {
					t.Errorf("the job = %v, want %v", err, tc.err)
				}
				pg := rig.page(page(1))
				calls := 0
				if tc.err == nil {
					calls = 1
				}
				if transcribed := newTestPageKind().Transcribed(&pg); transcribed != (tc.err == nil) || len(rig.transcriber.calls()) != calls {
					t.Errorf("the page is %v, %d transcripts", pg.Attrs, len(rig.transcriber.calls()))
				}
			})
		})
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
		ready := rig.transcribe(page(2))
		rig.append(strokeAdd(page(2), stroke(2)))
		name, blocks, err := rig.transcripts.Copy(rig.uuid(), page(2))
		if err != nil || name != "Ideas — page 2" || strings.Join(rig.shape(blocks), "\n") != strings.Join(rig.shape(rig.blocksOf(ready)), "\n") {
			t.Errorf("copy: %q, %v, %v", name, rig.shape(blocks), err)
		}
	})
}

// A page's job lands its transcript at the key the page was drawn at: a page written on while its job
// ran ends waiting again, PENDING, with that transcript; a job that fails lands nothing, the earlier
// transcript kept; and a PENDING page whose transcript is of its key now is made COMPLETE when asked
// for, with no job.
func TestPageTranscripts_AJobLandsTheTranscriptOfTheKeyItDrew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
		drawn := rig.key(page(1))
		rig.transcriber.set(func(f *fakeTranscriber) { f.during = func() { rig.append(strokeAdd(page(1), stroke(2))) } })
		rig.run(page(1))
		pg := rig.pageAttrs(page(1))
		if rig.status(page(1)) != domain.BlockStatusPending || pg[AttrTranscriptKey] != drawn || len(newTestPageKind().Children(&domain.SieveBlock{Attrs: pg})) != 3 {
			t.Errorf("a page written on while its job ran: %v", pg)
		}

		rig.transcriber.set(func(f *fakeTranscriber) { f.during, f.err = nil, errors.New("down") })
		if err := rig.jobs.run(rig.uuid(), page(1)); err == nil || err.Error() != "The page could not be transcribed: down" {
			t.Errorf("a failure: %v", err)
		}
		pg = rig.pageAttrs(page(1))
		if pg[AttrTranscriptKey] != drawn || len(newTestPageKind().Children(&domain.SieveBlock{Attrs: pg})) != 3 {
			t.Errorf("a failure: page %v", pg)
		}

		rig.transcriber.set(func(f *fakeTranscriber) { f.err = nil })
		rig.transcribe(page(1))
		if pg := rig.pageAttrs(page(1)); pg["status"] != string(domain.BlockStatusComplete) || pg[AttrTranscriptKey] != rig.key(page(1)) || pg["error"] != nil {
			t.Errorf("transcribed again: %v", pg)
		}
		calls := len(rig.transcriber.calls())
		if err := rig.svc.updatePage(rig.uuid(), page(1), func(p *domain.SieveBlock) { p.Attrs["status"] = string(domain.BlockStatusPending) }); err != nil {
			t.Fatal(err)
		}
		rig.ask(page(1))
		if rig.status(page(1)) != domain.BlockStatusComplete || len(rig.transcriber.calls()) != calls || len(rig.jobs.take()) != 0 {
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
			if pg := rig.transcribe(page(1)); rig.status(page(1)) != domain.BlockStatusComplete || pg.StringAttr(AttrTranscriptKey) != rig.key(page(1)) ||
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
		if stored := rig.status(page(1)); stored != domain.BlockStatusPending {
			t.Errorf("written on since: %s", stored)
		}
	})
}

// A note's title changed on the tablet leaves its pages as they were drawn, so their transcripts are of
// their keys, and transcribing one again asks for nothing.
func TestPageTranscripts_ARenamedNoteKeepsItsTranscripts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
		was := rig.transcribe(page(1))
		rig.append(header("Kitchen"))
		if key := rig.key(page(1)); key != was.StringAttr(AttrTranscriptKey) {
			t.Errorf("after a rename the page's key is %s, its transcript's %s", key, was.StringAttr(AttrTranscriptKey))
		}
		if again := rig.transcribe(page(1)); len(rig.transcriber.calls()) != 1 || rig.status(page(1)) != domain.BlockStatusComplete {
			t.Errorf("transcribed again: %v, %d calls", again.Attrs, len(rig.transcriber.calls()))
		}
	})
}

// The replica's saves, transcripts being asked for and kept, images being named, the opening pass and
// readers run together and all finish, losing nothing either wrote: an edit passed to Update takes no
// lock the replica holds while it calls it. Every page ends transcribed, and none that changed after it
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
			if err := rig.jobs.run(rig.uuid(), at(i)); err != nil {
				t.Errorf("the job of page %s: %v", at(i), err)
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
		if err := rig.replica.Settle(); err != nil {
			t.Fatal(err)
		}
		for _, p := range []link.ID{page(1), page(2)} {
			pg := rig.page(p)
			status := rig.status(p)
			if (status == domain.BlockStatusComplete && pg.StringAttr(AttrTranscriptKey) != rig.key(p)) ||
				pg.Attrs["bounds"] == nil || !newTestPageKind().Transcribed(&pg) {
				t.Errorf("page %s ends %v at key %v, its key now %s", p, status, pg.Attrs[AttrTranscriptKey], rig.key(p))
			}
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
			if _, err := rig.notebooks.saveAsset(c, name, body); err != nil {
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
			p.Attrs["status"] = string(domain.BlockStatusPending)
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
		if blocks := newTestPageKind().Children(&domain.SieveBlock{Attrs: p1}); len(blocks) != 1 || blocks[0].Content() != "at its key" ||
			blocks[0].ID != "019a0000-0000-7000-8000-000000000011" || p1[AttrTranscriptKey] != key1 || p1["status"] != string(domain.BlockStatusComplete) {
			t.Errorf("page 1: %v", p1)
		}
		if p2["status"] != string(domain.BlockStatusPending) || p2[AttrTranscriptKey] != "0000000000000000" || p2[AttrTranscriptKey] == key2 {
			t.Errorf("page 2: %v", p2)
		}
		if _, has := p3["status"]; has {
			t.Errorf("page 3, whose file does not parse: %v", p3)
		}
		if p4["status"] != string(domain.BlockStatusPending) || p4[AttrTranscriptKey] != "4444444444444444" || p4[AttrPageImage] != domain.NewLeafAddress(rig.uuid(), image).String() {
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
				pg.Attrs["status"] = string(domain.BlockStatusPending)
			}); err != nil {
				t.Fatal(err)
			}
		}

		rig.transcripts.Reconcile()

		if status := rig.status(page(1)); status != domain.BlockStatusComplete {
			t.Errorf("a PENDING page at its key: %v", status)
		}
		if status := rig.status(page(2)); status != domain.BlockStatusPending {
			t.Errorf("a PENDING page that changed: %v", status)
		}
	})
}

// A page left being transcribed by a Sieve that stopped, as a page stored running before its state was its
// job status reads, has its notebook's jobs recovered by the opening pass; a notebook with no such page
// has none recovered, and no page is transcribed by the pass itself.
func TestPageTranscripts_ReconcileRecoversAPageLeftBeingTranscribed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newTranscriptsRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageAdd(page(2), 1, nil, link.BoundsFixed),
			strokeAdd(page(1), stroke(1)), strokeAdd(page(2), stroke(2)))
		rig.transcripts.Reconcile()
		if len(rig.jobs.recovered) != 0 {
			t.Errorf("a notebook with no page left being transcribed was recovered: %v", rig.jobs.recovered)
		}
		if err := rig.svc.updatePage(rig.uuid(), page(1), func(pg *domain.SieveBlock) { pg.Attrs["transcript_status"] = "running" }); err != nil {
			t.Fatal(err)
		}
		if status := rig.status(page(1)); status != domain.BlockStatusDispatched {
			t.Fatalf("a page stored running reads %v", status)
		}

		rig.transcripts.Reconcile()

		if !slices.Equal(rig.jobs.recovered, []string{rig.uuid()}) || len(rig.transcriber.calls()) != 0 {
			t.Errorf("recovered %v, %d transcripts", rig.jobs.recovered, len(rig.transcriber.calls()))
		}
	})
}

// autoRig is a transcriptsRig whose service reads its settings from a state service, with pages
// transcribed without being asked when auto is true, and whose transcriber is at tier.
func newAutoRig(t *testing.T, auto bool, tier domain.Tier, records ...link.Record) *transcriptsRig {
	t.Helper()
	rig := newTranscriptsRig(t, records...)
	state, err := services.NewStateService(rig.st, "", nil, nil)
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
// or one with no ink, is not. A PENDING page whose transcript is of the key it has now has no job asked
// for either, and is COMPLETE. A settled note whose page written on is being transcribed stays due. The
// note's other page is transcribed, so a settled note asks only for the page under test.
func TestPageTranscripts_TranscribesADuePageWithoutBeingAsked(t *testing.T) {
	for _, tc := range []struct {
		name   string
		page   link.ID
		status domain.BlockStatus
		asked  bool
		// current is that the page's transcript is of the key it has now; after is its status then, when
		// it is not tc.status.
		current bool
		after   domain.BlockStatus
	}{
		{"never transcribed, with ink", page(1), "", true, false, ""},
		{"waiting again, with ink", page(1), domain.BlockStatusPending, true, false, ""},
		{"waiting again, its transcript current", page(1), domain.BlockStatusPending, false, true, domain.BlockStatusComplete},
		{"transcribed", page(1), domain.BlockStatusComplete, false, false, ""},
		{"being transcribed", page(1), domain.BlockStatusDispatched, false, false, ""},
		{"failed", page(1), domain.BlockStatusError, false, false, ""},
		{"no ink", page(2), "", false, false, ""},
	} {
		for _, tr := range autoTriggers {
			t.Run(tr.name+"/"+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					rig := newAutoRig(t, true, domain.TierSmart, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed),
						pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
					set := map[link.ID]domain.BlockStatus{tc.page: tc.status}
					if tc.page != page(1) {
						set[page(1)] = domain.BlockStatusComplete
					}
					key := "earlier"
					if tc.current {
						key = rig.key(tc.page)
					}
					for p, status := range set {
						if status == "" {
							continue
						}
						if err := rig.svc.updatePage(rig.uuid(), p, func(pg *domain.SieveBlock) {
							pg.Attrs["status"] = string(status)
							pg.Attrs[AttrTranscriptKey] = key
						}); err != nil {
							t.Fatal(err)
						}
					}
					if dealt := tr.fire(rig, tc.page); dealt != (tc.status != domain.BlockStatusDispatched || tr.name != "settled") {
						t.Errorf("a settled note dealt with = %t", dealt)
					}
					if asked := rig.jobs.take(); slices.Equal(asked, []string{tc.page.String()}) != tc.asked || len(asked) > 1 {
						t.Errorf("asked for %v, want asked=%t", asked, tc.asked)
					}
					if !tc.asked {
						want := tc.status
						if tc.after != "" {
							want = tc.after
						}
						if got := rig.pageAttrs(tc.page)["status"]; got != nil && got != string(want) {
							t.Errorf("status became %v, want %q", got, want)
						}
					}
				})
			})
		}
	}
}

// With no AI configured, or the setting off, neither trigger asks for anything or changes a page's
// status, and a settled note is dealt with. With nothing connected that can draw, a settled note
// asks for nothing, marks no page failed and is not dealt with.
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
						rig.images = newPageImages(rig.svc, nil)
						rig.transcripts.images = rig.images
					}
					if got := tr.fire(rig, page(1)); got != tc.settled {
						t.Errorf("dealt with = %t, want %t", got, tc.settled)
					}
					if asked := rig.jobs.take(); len(asked) != 0 {
						t.Errorf("asked for %v", asked)
					}
					if got, ok := rig.pageAttrs(page(1))["status"]; ok {
						t.Errorf("the page's status became %v", got)
					}
				})
			})
		}
	}
}

// A settled note asks only for what was written on since it was last handed on, and what has a
// transcript that is out of date: one stroke in an old notebook does not transcribe the whole of it. A
// new title or ruling writes on no page. A page written on while it is being transcribed leaves the note
// due. A page the notebook does not hold is not asked for.
func TestPageTranscripts_ASettledNoteLeavesTheRestOfAnOldNotebook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := []link.Record{header("Old")}
		for i := byte(1); i <= 5; i++ {
			records = append(records, pageAdd(page(i), uint32(i-1), nil, link.BoundsFixed), strokeAdd(page(i), stroke(i)))
		}
		rig := newAutoRig(t, true, domain.TierSmart, records...)
		settled := func(since uint32, want ...link.ID) {
			t.Helper()
			if !rig.transcripts.NoteSettled(rig.uuid(), since) {
				t.Error("a settled note was not dealt with")
			}
			asked := rig.jobs.take()
			var wanted []string
			for _, p := range want {
				wanted = append(wanted, p.String())
			}
			if strings.Join(rig.sorted(asked...), " ") != strings.Join(wanted, " ") {
				t.Errorf("settled since %d: asked for %v, want %v", since, asked, wanted)
			}
			for _, id := range asked {
				p, _ := link.ParseID(id)
				rig.run(p)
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

		during := uint32(len(rig.appended))
		rig.append(strokeAdd(page(1), stroke(53)))
		if !rig.transcripts.NoteSettled(rig.uuid(), during) {
			t.Error("a page written on was not dealt with")
		}
		if asked := rig.jobs.take(); !slices.Equal(asked, []string{page(1).String()}) {
			t.Fatalf("asked for %v, want page 1", asked)
		}
		if err := rig.svc.updatePage(rig.uuid(), page(1), func(pg *domain.SieveBlock) { pg.Attrs["status"] = string(domain.BlockStatusDispatched) }); err != nil {
			t.Fatal(err)
		}
		rig.transcriber.set(func(f *fakeTranscriber) {
			f.during = func() {
				rig.append(strokeAdd(page(1), stroke(54)))
				if rig.transcripts.NoteSettled(rig.uuid(), during+1) {
					t.Error("a note settled with its page still being transcribed was dealt with")
				}
			}
		})
		rig.run(page(1))
		rig.transcriber.set(func(f *fakeTranscriber) { f.during = nil })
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
		reg := rig.svc.registry
		jobs := &fakePageJobs{t: t, notes: rig.svc}
		transcripts := newPageTranscripts(rig.svc, rig.images, transcriber, &fakePlantuml{}, block.NewDocumentCodec(reg), jobs, nil)
		jobs.kind = NewInkPageKind(reg).transcribedBy(transcripts)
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
			jobs.runAsked(rig.uuid())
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
		jobs.runAsked(rig.uuid())
		rig.settled(0)
		look(page(1), 2)
	})
}
