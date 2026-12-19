package editor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"sieve/ident"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/eventtest"
	"sieve/sieve/notebook"
	"sieve/sieve/services"
)

// Notebook pages in these tests.
const (
	notebookPage1 = "019a0000-0000-7000-8000-000000000011"
	notebookPage2 = "019a0000-0000-7000-8000-000000000012"
	notebookPage3 = "019a0000-0000-7000-8000-000000000013"
	transcribed   = "019a0000-0000-7000-8000-0000000000a1"
)

// pageImage is the asset key of the image page 2 of a newNotebookEditor notebook names.
const pageImage = "page-2.png"

// notebookPage is a page of a notebook, with attrs over its id.
func notebookPage(id string, attrs map[string]interface{}) domain.SieveBlock {
	entry := map[string]interface{}{"id": id, "bounds": "fixed"}
	for k, v := range attrs {
		entry[k] = v
	}
	return domain.SieveBlock{ID: id, Kind: domain.PageKind, Attrs: entry}
}

// newNotebookEditor builds an editor that opens notebooks, wired the way the composition root wires
// it, over the notebook storeIdeas stores. The ink-page kind is registered as the composition root
// registers it. Filing goes to a counting filer on a real engine.
func newNotebookEditor(t *testing.T, wire ...func(*EditorWiring)) (*editorService, *fakeNotebooks, string, *countingFiler) {
	t.Helper()
	reg := newTestRegistry()
	chats, notebooks, ds, st := newTestChats(t, reg)
	reg.Register(notebook.NewInkPageKind(reg))
	es := newTestEditorOver(st, reg, ds, chats, notebooks, 0, wire...)
	es.engine = newTestEngine(t, map[string]int{"ai": 1}, 1, services.NewJobTracker(nil))
	filer := &countingFiler{seen: map[string]int{}}
	es.ai = filer
	t.Cleanup(es.Stop)
	return es, notebooks, storeIdeas(t, notebooks), filer
}

// storeIdeas holds in notebooks a notebook titled Ideas whose source is its strokes log, of two
// pages: the first transcribed and failed since, the second naming the image pageImage. It answers
// the notebook's uuid.
func storeIdeas(t *testing.T, notebooks *fakeNotebooks) string {
	t.Helper()
	uuid := notebooks.add(t, func(uuid string) map[string]string {
		return domain.NotebookFacts{Title: "Ideas", PageAspect: 0.75, Source: domain.NewLeafAddress(uuid, notebook.StrokesKey).String()}.Meta()
	})
	transcript := []interface{}{map[string]interface{}{"kind": "prose", "attrs": map[string]interface{}{"id": transcribed, "content": "a line read"}}}
	editNotebook(t, notebooks, uuid, func(_ map[string]string, _ []domain.SieveBlock) []domain.SieveBlock {
		return []domain.SieveBlock{
			notebookPage(notebookPage1, map[string]interface{}{notebook.AttrTranscript: transcript, notebook.AttrTranscriptKey: "k1",
				"status": string(domain.BlockStatusError), "error": "once"}),
			notebookPage(notebookPage2, map[string]interface{}{notebook.AttrPageImage: domain.NewLeafAddress(uuid, pageImage).String()}),
		}
	})
	return uuid
}

// loadNotebook is notebook uuid as stored now.
func loadNotebook(t *testing.T, notebooks *fakeNotebooks, uuid string) *domain.Notebook {
	t.Helper()
	nb, err := notebooks.Load(uuid)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return nb
}

// editNotebook writes notebook uuid through notebooks as edit leaves it: edit sets facts, .meta
// values, in the map it is given, and returns the pages, in order, the notebook then holds.
func editNotebook(t *testing.T, notebooks *fakeNotebooks, uuid string, edit func(facts map[string]string, pages []domain.SieveBlock) []domain.SieveBlock) {
	t.Helper()
	if _, err := notebooks.Update(uuid, func(nb *domain.Notebook) {
		facts := map[string]string{}
		pages := edit(facts, nb.Pages())
		nb.SetFacts(facts)
		nb.Rebuild(pages)
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
}

// A notebook opens as its pages, without a document shadow: each page carries every steady attr,
// empty where it has none and with no job COMPLETE; it answers its kind, its version and its .meta, its facts among it; a
// transcript's block is held by its page, which is the top-level block of its text. Open or closed,
// its blocks are its pages, an asset a page names is held by that page and its strokes log, which
// its .meta names, by the notebook itself.
func TestOpenNotebook_ANotebookIsItsPages(t *testing.T) {
	es, notebooks, uuid, _ := newNotebookEditor(t)
	if err := es.Open(uuid); err != nil {
		t.Fatal(err)
	}
	if es.instanceFor(uuid) == nil || es.shadowFor(uuid) != nil {
		t.Fatalf("want an instance that is no document")
	}
	blocks := openBlocks(t, es, uuid)
	if len(blocks) != 2 || blocks[0].ID != notebookPage1 || blocks[1].ID != notebookPage2 || blocks[1].Kind != notebook.KindInkPage {
		t.Fatalf("blocks = %+v; want the two pages", blocks)
	}
	for key, want := range map[string]string{"name": "", notebook.AttrPageOrigin: "", notebook.AttrPageStrokes: "", notebook.AttrPageDrawing: "", notebook.AttrTranscriptKey: "", "status": string(domain.BlockStatusComplete), "error": ""} {
		if v, has := blocks[1].Attrs[key]; !has || v != want {
			t.Errorf("an untranscribed page's %s = %v, %v; want %q", key, v, has, want)
		}
	}
	if inst := es.instanceFor(uuid); inst == nil || inst.functions.kind(inst) != string(domain.NotebookKind) {
		t.Errorf("the instance open on it is %+v", inst)
	}
	stored, err := notebooks.Load(uuid)
	if err != nil {
		t.Fatal(err)
	}
	if version := openNotebook(es, uuid).Version(); version != stored.Version() {
		t.Errorf("version = %d; want %d", version, stored.Version())
	}
	meta := domain.NotebookMeta(openNotebook(es, uuid).Meta())
	if meta.Title() != "Ideas" || meta["uuid"] != uuid || meta.PageAspect() != 0.75 || meta.PageCount() != 2 {
		t.Errorf(".meta = %v; want the notebook's .meta", meta)
	}
	inst := es.instanceFor(uuid)
	if page, held := inst.shadow.SnapshotHolder(transcribed); !held || page.ID != notebookPage1 {
		t.Errorf("holder of a transcript block = %v, %v; want page 1", page.ID, held)
	}
	if places := inst.shadow.TextPlaces(); len(places) != 1 || places[0].ID != transcribed || places[0].Root != notebookPage1 {
		t.Errorf("textPlaces = %+v", places)
	}
	for _, state := range []string{"open", "closed"} {
		if state == "closed" {
			es.Close(uuid)
		}
		if pages, err := es.Blocks(uuid); err != nil || len(pages) != 2 || pages[0].ID != notebookPage1 || pages[1].ID != notebookPage2 {
			t.Errorf("Blocks of the %s notebook = %+v, %v; want its pages", state, pages, err)
		}
		for _, tc := range []struct {
			key, holder string
			held        bool
		}{
			{notebook.StrokesKey, uuid, true},
			{pageImage, notebookPage2, true},
			{"no-such-asset.png", "", false},
		} {
			if holding, held, err := es.AssetHolder(uuid, tc.key); err != nil || held != tc.held || holding != tc.holder {
				t.Errorf("AssetHolder of the %s notebook's %s = %q, %v, %v; want %q, %v", state, tc.key, holding, held, err, tc.holder, tc.held)
			}
		}
	}
	if openNotebook(es, uuid) != nil {
		t.Error("a closed notebook is held open")
	}
	if err := es.Open(testMissingUUID); err == nil {
		t.Error("Open of a uuid naming nothing succeeded")
	}
}

// A write to an open notebook is adopted by its instance, which then holds the pages as written,
// and raises no block event: the service that wrote it announces the notebook, and the page reads
// it again.
func TestOpenNotebook_AReloadIsAdoptedAndRaisesNoBlockEvent(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(facts map[string]string, pages []domain.SieveBlock) []domain.SieveBlock
		want []string
	}{
		{"nothing", func(_ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock { return pages },
			[]string{notebookPage1, notebookPage2}},
		{"a page's status", func(_ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			pages[1].Attrs["status"] = string(domain.BlockStatusDispatched)
			return pages
		}, []string{notebookPage1, notebookPage2}},
		{"the notebook's title", func(facts map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			facts["note_title"] = "Renamed"
			return pages
		}, []string{notebookPage1, notebookPage2}},
		{"a page added", func(_ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			return []domain.SieveBlock{pages[0], notebookPage(notebookPage3, nil), pages[1]}
		}, []string{notebookPage1, notebookPage3, notebookPage2}},
		{"a page removed", func(_ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock { return pages[1:] },
			[]string{notebookPage2}},
		{"the pages moved", func(_ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			return []domain.SieveBlock{pages[1], pages[0]}
		}, []string{notebookPage2, notebookPage1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es, notebooks, uuid, _ := newNotebookEditor(t)
			heard := eventtest.Of[BlockChanged]{Recorder: &eventtest.Recorder{}}
			hearJobs(es, uuid, heard.Recorder)
			if err := es.Open(uuid); err != nil {
				t.Fatal(err)
			}
			editNotebook(t, notebooks, uuid, tc.edit)
			if got := heard.All(); len(got) != 0 {
				t.Errorf("a reload raised %+v", got)
			}
			pages, err := es.Blocks(uuid)
			if err != nil {
				t.Fatalf("Blocks: %v", err)
			}
			var ids []string
			for _, page := range pages {
				ids = append(ids, page.ID)
			}
			if !slices.Equal(ids, tc.want) {
				t.Errorf("the instance holds %v, want %v", ids, tc.want)
			}
		})
	}
}

// A write of an open notebook reaches its instance, which then holds what was written.
func TestOpenNotebook_AWriteReachesTheOpenNotebook(t *testing.T) {
	es, notebooks, uuid, _ := newNotebookEditor(t)
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := notebooks.Update(uuid, func(nb *domain.Notebook) { nb.SetSyncedSeq(2) }); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if meta := domain.NotebookMeta(openNotebook(es, uuid).Meta()); meta.SyncedSeq() != 2 {
		t.Errorf("the instance still holds %v", meta.SyncedSeq())
	}
}

// fakeTranscription is the ink-page kind with its transcription stood in for: the job of a page
// reads "a line read" as its transcript at key k2, first handing the page's id to hold while it is
// set, or fails with err; while refuse is set the kind refuses the job. It counts the jobs it ran and
// the settles that followed them.
type fakeTranscription struct {
	notebook.InkPageKind
	mu   sync.Mutex
	hold func(page string)
	// stoppable makes the transcription's job one a stop ends (newStoppableJob).
	stoppable bool
	err       error
	refuse    error
	runs      atomic.Int32
	settled   atomic.Int32
}

// transcribing registers in reg a fakeTranscription as the ink-page kind.
func transcribing(t *testing.T, reg *block.Registry) *fakeTranscription {
	t.Helper()
	kind := &fakeTranscription{InkPageKind: notebook.NewInkPageKind(reg)}
	reg.Register(kind)
	return kind
}

func (f *fakeTranscription) set(change func(*fakeTranscription)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *fakeTranscription) AdmitJob(string, domain.SieveBlock) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refuse
}

func (f *fakeTranscription) DescribeJob(jctx block.JobContext) *block.ProcessorJob {
	page := jctx.Block.ID
	work := func() (any, error) {
		f.runs.Add(1)
		f.mu.Lock()
		hold, err := f.hold, f.err
		f.mu.Unlock()
		if hold != nil {
			hold(page)
		}
		return "a line read", err
	}
	f.mu.Lock()
	var job services.Job = services.NewJob(jctx.JobID, work)
	if f.stoppable {
		job = newStoppableJob(jctx.JobID, work)
	}
	f.mu.Unlock()
	return &block.ProcessorJob{
		Category: block.CategoryAI,
		Label:    "Transcribing",
		Job:      job,
		Apply: func(result any, blk *domain.SieveBlock) {
			blk.SetElements(notebook.AttrTranscript, domain.Elements{domain.NewSieveBlock(block.KindProse, ident.New(),
				map[string]interface{}{"content": result})})
			blk.Attrs[notebook.AttrTranscriptKey] = "k2"
			blk.Attrs["status"] = string(domain.BlockStatusComplete)
			delete(blk.Attrs, "error")
		},
		Settled: func() { f.settled.Add(1) },
	}
}

// storedPage is page id of notebook uuid as stored now.
func storedPage(t *testing.T, notebooks *fakeNotebooks, uuid, id string) domain.SieveBlock {
	t.Helper()
	page, ok := loadNotebook(t, notebooks, uuid).Page(id)
	if !ok {
		t.Fatalf("the notebook holds no page %s", id)
	}
	return page
}

// A page's job is its kind's, run through the job framework whether its notebook is open or not:
// asked for, it is claimed, run once and applied, its result written through the notebook's service
// onto the notebook as stored, so a page written meanwhile, as replication writes, keeps what was
// written; and then its Settled runs. An open notebook tells the client the page DISPATCHED and then
// COMPLETE, and stays open; a closed one is held open by the job's run from its claim until its write
// has landed, and closed then.
func TestOpenNotebook_APagesJobRunsOpenOrClosed(t *testing.T) {
	for _, open := range []bool{true, false} {
		t.Run(fmt.Sprint("open=", open), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				es, notebooks, uuid, _ := newNotebookEditor(t)
				kind := transcribing(t, es.registry)
				hold := make(chan struct{})
				kind.set(func(f *fakeTranscription) { f.hold = func(string) { <-hold } })
				var mu sync.Mutex
				var heard []string
				hearJobs(es, uuid, domain.Hears[BlockChanged](func(e BlockChanged) {
					mu.Lock()
					defer mu.Unlock()
					heard = append(heard, fmt.Sprint(e.Block.ID, " ", e.Block.Attrs["status"], " name=", e.Block.Attrs["name"]))
				}))
				if open {
					if err := es.Open(uuid); err != nil {
						t.Fatal(err)
					}
				}
				if err := es.RetryBlockJob(uuid, notebookPage2); err != nil {
					t.Fatalf("RetryBlockJob: %v", err)
				}
				synctest.Wait()
				if runs := kind.runs.Load(); runs != 1 {
					t.Fatalf("the page's job ran %d times, want once and held", runs)
				}
				if page := storedPage(t, notebooks, uuid, notebookPage2); page.Status() != domain.BlockStatusDispatched {
					t.Errorf("the page is stored %v while its job runs", page.Attrs)
				}
				editNotebook(t, notebooks, uuid, func(_ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
					pages[1].Attrs["name"] = "Tiles"
					return pages
				})
				close(hold)
				es.WaitForJobs()

				page := storedPage(t, notebooks, uuid, notebookPage2)
				if words := page.Elements(notebook.AttrTranscript); page.Status() != domain.BlockStatusComplete || page.StringAttr(notebook.AttrTranscriptKey) != "k2" ||
					len(words) != 1 || words[0].Content() != "a line read" || page.Attrs["name"] != "Tiles" || page.Attrs["error"] != nil {
					t.Errorf("the page is stored %v", page.Attrs)
				}
				if runs, settled := kind.runs.Load(), kind.settled.Load(); runs != 1 || settled != 1 {
					t.Errorf("%d runs, %d settles; want one of each", runs, settled)
				}
				if held := es.instanceFor(uuid) != nil; held != open {
					t.Errorf("the notebook is open: %v, want %v", held, open)
				}
				if open {
					mu.Lock()
					defer mu.Unlock()
					want := []string{notebookPage2 + " DISPATCHED name=", notebookPage2 + " COMPLETE name=Tiles"}
					if !slices.Equal(heard, want) {
						t.Errorf("heard %q, want %q", heard, want)
					}
				}
			})
		})
	}
}

// However many ask for a page's job at once, it is claimed and run once.
func TestOpenNotebook_APagesJobIsClaimedOnce(t *testing.T) {
	es, notebooks, uuid, _ := newNotebookEditor(t)
	kind := transcribing(t, es.registry)
	hold := make(chan struct{})
	kind.set(func(f *fakeTranscription) { f.hold = func(string) { <-hold } })
	if err := es.Open(uuid); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = es.RetryBlockJob(uuid, notebookPage2)
		}()
	}
	wg.Wait()
	close(hold)
	es.WaitForJobs()
	if runs := kind.runs.Load(); runs != 1 {
		t.Errorf("the page's job ran %d times", runs)
	}
	if page := storedPage(t, notebooks, uuid, notebookPage2); page.Status() != domain.BlockStatusComplete {
		t.Errorf("the page is stored %v", page.Attrs)
	}
}

// A page's job that fails says why in the standard error, keeping the transcript the page had; asked
// again it runs again and lands. A page whose kind refuses its job now is refused with the kind's
// answer and nothing is stored; a page being transcribed, a transcript's block and a block the
// notebook does not hold are refused.
func TestOpenNotebook_APagesJobFailsSaysWhyAndRunsAgain(t *testing.T) {
	es, notebooks, uuid, _ := newNotebookEditor(t)
	kind := transcribing(t, es.registry)
	if err := es.Open(uuid); err != nil {
		t.Fatal(err)
	}
	kind.set(func(f *fakeTranscription) { f.err = errors.New("the model failed") })
	if err := es.RetryBlockJob(uuid, notebookPage1); err != nil {
		t.Fatal(err)
	}
	es.WaitForJobs()
	page := storedPage(t, notebooks, uuid, notebookPage1)
	if page.Status() != domain.BlockStatusError || page.Attrs["error"] != "the model failed" ||
		page.StringAttr(notebook.AttrTranscriptKey) != "k1" || len(page.Elements(notebook.AttrTranscript)) != 1 {
		t.Errorf("a failed page is stored %v", page.Attrs)
	}

	kind.set(func(f *fakeTranscription) { f.err = nil })
	if err := es.RetryBlockJob(uuid, notebookPage1); err != nil {
		t.Fatal(err)
	}
	es.WaitForJobs()
	if page := storedPage(t, notebooks, uuid, notebookPage1); page.Status() != domain.BlockStatusComplete || page.StringAttr(notebook.AttrTranscriptKey) != "k2" {
		t.Errorf("a page run again is stored %v", page.Attrs)
	}

	kind.set(func(f *fakeTranscription) { f.refuse = notebook.ErrNoTranscriber })
	before := loadNotebook(t, notebooks, uuid).Version()
	if err := es.RetryBlockJob(uuid, notebookPage2); !errors.Is(err, notebook.ErrNoTranscriber) {
		t.Errorf("a page its kind refuses = %v, want the kind's answer", err)
	}
	kind.set(func(f *fakeTranscription) { f.refuse = nil })
	if err := es.RetryBlockJob(uuid, transcribed); err == nil {
		t.Error("a transcript's block was asked to run a job")
	}
	if err := es.RetryBlockJob(uuid, testMissingUUID); err == nil || !strings.Contains(err.Error(), "no such block") {
		t.Errorf("a block the notebook does not hold = %v", err)
	}
	if after := loadNotebook(t, notebooks, uuid).Version(); after != before {
		t.Errorf("a refused job wrote the notebook: version %d → %d", before, after)
	}
	hold := make(chan struct{})
	kind.set(func(f *fakeTranscription) { f.hold = func(string) { <-hold } })
	if err := es.RetryBlockJob(uuid, notebookPage2); err != nil {
		t.Fatal(err)
	}
	if err := es.RetryBlockJob(uuid, notebookPage2); err == nil {
		t.Error("a page being transcribed was asked again")
	}
	close(hold)
	es.WaitForJobs()
}

// A page left DISPATCHED by a run that is gone is recovered: when a person opens its notebook, and
// when its jobs are recovered with the notebook closed, which is closed again after.
func TestOpenNotebook_AStuckPageIsRecovered(t *testing.T) {
	for _, how := range []string{"opened", "recovered closed"} {
		t.Run(how, func(t *testing.T) {
			es, notebooks, uuid, _ := newNotebookEditor(t)
			kind := transcribing(t, es.registry)
			editNotebook(t, notebooks, uuid, func(_ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
				pages[1].Attrs["status"] = string(domain.BlockStatusDispatched)
				return pages
			})
			if how == "opened" {
				if err := es.Open(uuid); err != nil {
					t.Fatal(err)
				}
			} else {
				es.RecoverJobs(uuid)
			}
			es.WaitForJobs()
			if page := storedPage(t, notebooks, uuid, notebookPage2); page.Status() != domain.BlockStatusComplete || kind.runs.Load() != 1 {
				t.Errorf("a stuck page after %d runs is stored %v", kind.runs.Load(), page.Attrs)
			}
			if held := es.instanceFor(uuid) != nil; held != (how == "opened") {
				t.Errorf("the notebook is open: %v", held)
			}
		})
	}
}

// What an AI can do with a notebook, or with a document open beside it, is its AI ability words while
// an AI is configured when it opens, and nothing otherwise: a diary chunk's is to transcribe its pages
// only, and a document's is to transcribe its pages made from an image.
func TestOpenNotebook_OffersItsAIAbilitiesWhileAnAIIsConfigured(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tier    domain.Tier
		diary   bool
		want    map[domain.AbilityWord]bool
		wantDoc map[domain.AbilityWord]bool
	}{
		{"with an AI", domain.TierSmart, false, map[domain.AbilityWord]bool{domain.AbilityTranscribe: true, domain.AbilityDescribe: true},
			map[domain.AbilityWord]bool{domain.AbilityTranscribe: true}},
		{"a diary chunk with an AI", domain.TierSmart, true, map[domain.AbilityWord]bool{domain.AbilityTranscribe: true},
			map[domain.AbilityWord]bool{domain.AbilityTranscribe: true}},
		{"without one", domain.TierDumb, false, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es, notebooks, uuid, _ := newNotebookEditor(t, func(w *EditorWiring) { w.Tier = func() domain.Tier { return tc.tier } })
			if tc.diary {
				uuid = notebooks.add(t, func(string) map[string]string {
					return domain.NotebookFacts{Title: "November", Properties: map[string][]string{"type": {"diary"}, "period": {"2026-11"}}}.Meta()
				})
			}
			doc := newBuffer(t, es.documents)
			var err error
			if doc, err = es.documents.Save(doc); err != nil {
				t.Fatal(err)
			}
			for _, open := range []string{uuid, doc.UUID()} {
				if err := es.Open(open); err != nil {
					t.Fatal(err)
				}
			}
			if got := es.AIAbilities(uuid); fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("a notebook's AI abilities = %v, want %v", got, tc.want)
			}
			if got := es.AIAbilities(doc.UUID()); fmt.Sprint(got) != fmt.Sprint(tc.wantDoc) {
				t.Errorf("a document's AI abilities = %v, want %v", got, tc.wantDoc)
			}
		})
	}
}

// nodeResolver resolves one uuid, until it is gone, to a node of kind nodeKind with the attrs it
// holds; every other address is domain.ErrNodeNotFound.
type nodeResolver struct {
	uuid string

	mu    sync.Mutex
	attrs map[string]interface{}
	gone  bool
}

const nodeKind = "test-node"

func (r *nodeResolver) Resolve(addr domain.Address) (domain.NodeDescriptor, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if addr.Container != r.uuid || r.gone {
		return domain.NodeDescriptor{}, domain.ErrNodeNotFound
	}
	return domain.NodeDescriptor{ID: r.uuid, Kind: nodeKind, Attrs: r.attrs}, nil
}

func (r *nodeResolver) set(attrs map[string]interface{}, gone bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.attrs, r.gone = attrs, gone
}

// newNodeEditor builds an editor that opens notebooks and the one node a nodeResolver resolves,
// wired as the composition root wires it, and the uuid of the notebook it opens (storeIdeas).
func newNodeEditor(t *testing.T) (*editorService, *nodeResolver, string) {
	t.Helper()
	nodes := &nodeResolver{uuid: "019a0000-0000-7000-8000-00000000beef", attrs: map[string]interface{}{"page": "p1"}}
	es, _, ideas, _ := newNotebookEditor(t, func(w *EditorWiring) { w.Nodes = nodes })
	return es, nodes, ideas
}

// open asks services.Containers which container a uuid names and opens it as its kind: a buffer
// and a note as documents, a chat and a notebook as theirs. A uuid naming no container opens as
// the node the resolver gives, and one naming nothing opens nothing.
func TestEditorService_OpensWhatAUuidNames(t *testing.T) {
	es, nodes, ideas := newNodeEditor(t)
	buffer := newBuffer(t, es.documents)
	var err error
	if buffer, err = es.documents.Save(buffer); err != nil {
		t.Fatal(err)
	}
	note := seedNoteWithBlocks(t, es.documents, "A note.\n")
	chat, err := es.forChat.chats.New(domain.ChatKind)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		uuid     string
		kind     string
		document bool
	}{
		{"a buffer", buffer.UUID(), string(domain.KindBuffer), true},
		{"a note", note.UUID(), string(domain.KindNote), true},
		{"a chat", chat.UUID(), string(domain.ChatKind), false},
		{"a notebook", ideas, string(domain.NotebookKind), false},
		{"a node", nodes.uuid, nodeKind, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := es.Open(tc.uuid); err != nil {
				t.Fatalf("Open: %v", err)
			}
			if inst := es.instanceFor(tc.uuid); inst == nil || inst.functions.kind(inst) != tc.kind {
				t.Errorf("the instance open on it is %+v; want one of kind %q", inst, tc.kind)
			}
			if document := es.shadowFor(tc.uuid) != nil; document != tc.document {
				t.Errorf("opened as a document: %v, want %v", document, tc.document)
			}
		})
	}
	const nothing = "019a0000-0000-7000-8000-00000000dead"
	if err := es.Open(nothing); err == nil || es.instanceFor(nothing) != nil {
		t.Errorf("Open of a uuid naming nothing = %v, instance %v", err, es.instanceFor(nothing))
	}
}

// Load reads what a uuid names whether or not anyone holds it open, with the traits of the kind
// it opens as, and a read of one nobody holds leaves no instance behind; a read of one a tab holds
// leaves the tab's hold as it was. A uuid naming nothing is refused, opening nothing.
func TestEditorService_LoadsWhatAUuidNamesWithoutAHold(t *testing.T) {
	es, nodes, ideas := newNodeEditor(t)
	buffer, err := es.documents.Save(newBuffer(t, es.documents))
	if err != nil {
		t.Fatal(err)
	}
	chat, err := es.forChat.chats.New(domain.ChatKind)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		uuid      string
		container bool
		reloads   bool
	}{
		{"a document", buffer.UUID(), true, false},
		{"a chat", chat.UUID(), true, false},
		{"a notebook", ideas, true, true},
		{"a node", nodes.uuid, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, held := range []bool{false, true} {
				if held {
					if err := es.Open(tc.uuid); err != nil {
						t.Fatalf("Open: %v", err)
					}
				}
				content, err := es.Load(tc.uuid)
				if err != nil {
					t.Fatalf("Load (held %t): %v", held, err)
				}
				if got := content.Container != nil && content.Container.UUID() == tc.uuid; got != tc.container {
					t.Errorf("Load (held %t) served the container %v, want one: %t", held, content.Container, tc.container)
				}
				if content.Traits.ReloadOnContentChange != tc.reloads {
					t.Errorf("Load (held %t) traits = %+v, want reloading on a content change: %t", held, content.Traits, tc.reloads)
				}
				if open := es.instanceFor(tc.uuid) != nil; open != held || es.held(tc.uuid) != held {
					t.Errorf("after Load (held %t): an instance open %t, held %t", held, open, es.held(tc.uuid))
				}
			}
		})
	}
	const nothing = "019a0000-0000-7000-8000-00000000dead"
	if _, err := es.Load(nothing); err == nil || es.instanceFor(nothing) != nil {
		t.Errorf("Load of a uuid naming nothing = %v, instance %v", err, es.instanceFor(nothing))
	}
}

func TestOpenNode_OpensTheNodesOneBlockAndClosesWhenItNoLongerResolves(t *testing.T) {
	es, nodes, _ := newNodeEditor(t)
	heard := eventtest.Of[BlockChanged]{Recorder: &eventtest.Recorder{}}
	hearJobs(es, nodes.uuid, heard.Recorder)
	if err := es.Open(nodes.uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	blocks := openBlocks(t, es, nodes.uuid)
	if len(blocks) != 1 || blocks[0].ID != nodes.uuid || blocks[0].Kind != nodeKind || blocks[0].Attrs["page"] != "p1" {
		t.Fatalf("blocks = %+v; want the node's one block", blocks)
	}
	if es.shadowFor(nodes.uuid) != nil || openNotebook(es, nodes.uuid) != nil {
		t.Error("a node opened as a document or a stored container")
	}

	nodes.set(map[string]interface{}{"page": "p2"}, false)
	if err := es.Refresh(nodes.uuid); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if got := heard.All(); len(got) != 1 || got[0].UUID != nodes.uuid || got[0].Block.ID != nodes.uuid || got[0].Block.Attrs["page"] != "p2" {
		t.Fatalf("told %+v, want the node's block once, carrying its new attrs", got)
	}
	if blocks := openBlocks(t, es, nodes.uuid); blocks[0].Attrs["page"] != "p2" {
		t.Errorf("the instance still holds %v", blocks[0].Attrs["page"])
	}

	nodes.set(nil, true)
	if err := es.Refresh(nodes.uuid); err != nil {
		t.Fatalf("Refresh of a node gone: %v", err)
	}
	if got := heard.All(); es.instanceFor(nodes.uuid) != nil || len(got) != 1 {
		t.Errorf("a node that no longer resolves: instance %v, told %+v", es.instanceFor(nodes.uuid), got)
	}
	if err := es.Open(nodes.uuid); err == nil {
		t.Error("Open of a node that no longer resolves succeeded")
	}
}

// A notebook and a node are read-only containers: every document verb refuses them, naming
// what they are, and leaves what they hold as it was. A node holds no jobs: an answer is refused, and
// a dispatch or a run of a job does nothing; a notebook's jobs are its pages' alone.
func TestReadOnlyContainers_RefuseEveryDocumentVerb(t *testing.T) {
	for _, ro := range []struct {
		name, says string
		holdsJobs  bool
		open       func(t *testing.T) (es *editorService, uuid, kind string)
	}{
		{"notebook", "is a " + string(domain.NotebookKind), true, func(t *testing.T) (*editorService, string, string) {
			es, _, uuid, _ := newNotebookEditor(t)
			return es, uuid, domain.PageKind
		}},
		{"node", "is a " + nodeKind, false, func(t *testing.T) (*editorService, string, string) {
			es, nodes, _ := newNodeEditor(t)
			return es, nodes.uuid, nodeKind
		}},
	} {
		t.Run(ro.name, func(t *testing.T) {
			es, uuid, kind := ro.open(t)
			if err := es.Open(uuid); err != nil {
				t.Fatalf("Open: %v", err)
			}
			before := openBlocks(t, es, uuid)
			entries := []block.ContentEntry{{MIMEType: "text/plain", Content: "SELECT 1"}}

			for _, tc := range []struct {
				name string
				jobs bool
				verb func() error
			}{
				{"create-block", false, func() error {
					return errOf(es.ApplyOp(uuid, block.BlockOp{Type: "create-block", Kind: kind}))
				}},
				{"update-block", false, func() error {
					return errOf(es.ApplyOp(uuid, block.BlockOp{Type: "update-block", BlockID: uuid, Kind: kind, Attrs: map[string]interface{}{"source": "y"}}))
				}},
				{"delete-block", false, func() error { return errOf(es.ApplyOp(uuid, block.BlockOp{Type: "delete-block", BlockID: uuid})) }},
				{"doc-update", false, func() error { return es.UpdateMarkdown(uuid, "# replaced") }},
				{"retry-block-job", true, func() error { return es.RetryBlockJob(uuid, uuid) }},
				{"text-replace", false, func() error {
					return errOf(es.ReplaceText(uuid, domain.TextEdit{BlockID: uuid, Quote: "x", Grain: domain.GrainLiteral}))
				}},
				{"export", false, func() error { _, err := es.ExportAs(uuid, ""); return err }},
				{"enter-markdown", false, func() error { _, err := es.EnterMarkdown(uuid); return err }},
				{"enter-wysiwyg", false, func() error { _, err := es.EnterWysiwyg(uuid); return err }},
				{"flush", false, func() error { return es.Flush(uuid) }},
				{"create", false, func() error { _, _, err := created(es, uuid, kind, nil); return err }},
				{"paste-slice", false, func() error { _, err := es.PasteSlice(uuid, atFront, [][]block.ContentEntry{entries}); return err }},
				{"extract", false, func() error {
					_, err := es.Extract(uuid, kind, entries, block.ActionExtract, uuid)
					return err
				}},
				{"transform", false, func() error {
					_, err := es.Extract(uuid, kind, entries, block.ActionTransform, uuid)
					return err
				}},
				{"jobs", true, func() error { _, err := es.instanceFor(uuid).jobs(); return err }},
				{"append-to-answer", true, func() error {
					return es.AppendToAnswer(domain.Exchange{Container: uuid, Block: uuid}, domain.NewSieveBlock(block.KindProse, "", nil), false)
				}},
			} {
				if tc.jobs && ro.holdsJobs {
					continue
				}
				t.Run(tc.name, func(t *testing.T) {
					err := tc.verb()
					if !errors.Is(err, ErrNotDocument) {
						t.Errorf("err = %v, want ErrNotDocument", err)
					}
					if err != nil && !strings.Contains(err.Error(), ro.says) {
						t.Errorf("err = %v, want it to say it %s", err, ro.says)
					}
				})
			}
			for name, paste := range map[string]func() block.PasteResult{
				"paste":     func() block.PasteResult { return es.Paste(uuid, atFront, entries).Result },
				"placement": func() block.PasteResult { return es.Place(uuid, atFront, entries).Result },
			} {
				if res := paste(); res.Outcome != block.OutcomeNothing {
					t.Errorf("%s = %+v, want nothing", name, res)
				}
			}
			es.DispatchJobIfNeeded(uuid, uuid)
			es.RunJob(context.Background(), uuid, uuid, nil)
			es.WaitForJobs()
			if after := openBlocks(t, es, uuid); fmt.Sprint(after) != fmt.Sprint(before) {
				t.Errorf("a refused verb changed the container: %+v → %+v", before, after)
			}
		})
	}
}

// A verb aimed at one of a notebook's pages, or at a block of a page's transcript, is refused and
// writes nothing: a patch and a replace as ErrNotDocument; a page's retry is its kind's to answer,
// which refuses it with nothing to transcribe with; a transcript block runs no job of its own.
func TestOpenNotebook_RefusesEditsAtAPageOrATranscriptBlock(t *testing.T) {
	es, notebooks, uuid, _ := newNotebookEditor(t)
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	version := loadNotebook(t, notebooks, uuid).Version()
	for _, target := range []struct{ name, id string }{{"a page", notebookPage1}, {"a transcript block", transcribed}} {
		for _, verb := range []struct {
			name string
			do   func(id string) error
			want error
		}{
			{"patch", func(id string) error {
				return errOf(es.ApplyOp(uuid, block.BlockOp{Type: "update-block", BlockID: id, Kind: notebook.KindInkPage, Attrs: map[string]interface{}{"content": "x"}}))
			}, ErrNotDocument},
			{"replace", func(id string) error {
				return errOf(es.ReplaceText(uuid, domain.TextEdit{BlockID: id, Quote: "line", Replacement: "word", Grain: domain.GrainLiteral}))
			}, ErrNotDocument},
			{"retry", func(id string) error { return es.RetryBlockJob(uuid, id) }, notebook.ErrNoTranscriber},
		} {
			err := verb.do(target.id)
			if verb.name == "retry" && target.id == transcribed {
				if err == nil || errors.Is(err, notebook.ErrNoTranscriber) {
					t.Errorf("retry at a transcript block: %v, want it refused as no page", err)
				}
			} else if !errors.Is(err, verb.want) {
				t.Errorf("%s at %s: %v, want %v", verb.name, target.name, err, verb.want)
			}
		}
	}
	if v := loadNotebook(t, notebooks, uuid).Version(); v != version {
		t.Errorf("a refused edit wrote the notebook: version %d → %d", version, v)
	}
}

// Closing a notebook, and every filing verb asked of it, files nothing and writes nothing, and its
// view lets go of the note it held.
func TestOpenNotebook_CloseFilesNothingAndLetsGoOfItsInk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		es, notebooks, uuid, filer := newNotebookEditor(t)
		before, err := notebooks.Load(uuid)
		if err != nil {
			t.Fatal(err)
		}
		if err := es.Open(uuid); err != nil {
			t.Fatalf("Open: %v", err)
		}

		es.CloseDocument(uuid)
		es.Close(uuid)
		if got := notebooks.releases(); !slices.Equal(got, []string{uuid}) {
			t.Errorf("closing let go of the ink of %q, want %s", got, uuid)
		}
		es.CloseDocument(uuid)
		es.FileDocument(uuid)
		es.WaitForJobs()
		synctest.Wait()

		if got := filer.count(uuid); got != 0 {
			t.Errorf("a notebook was filed %d time(s)", got)
		}
		if stored, err := notebooks.Load(uuid); err != nil || stored.Version() != before.Version() {
			t.Errorf("closing wrote the notebook: version %d → %v (%v)", before.Version(), stored, err)
		}
	})
}

// An open notebook answers what it is called, and a write that changes its name, a new title among
// its facts or a rename, reaches the open notebook.
func TestOpenNotebook_ANewNameReachesTheOpenNotebook(t *testing.T) {
	es, notebooks, uuid, _ := newNotebookEditor(t)
	if openNotebook(es, uuid) != nil {
		t.Error("a notebook nobody holds is open")
	}
	if err := es.Open(uuid); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		name  string
		write func()
		want  string
	}{
		{"opened", func() {}, "Ideas"},
		{"a key of its .meta", func() {
			if _, err := notebooks.Update(uuid, func(nb *domain.Notebook) { nb.SetSyncedSeq(1) }); err != nil {
				t.Fatal(err)
			}
		}, "Ideas"},
		{"its title gone", func() {
			editNotebook(t, notebooks, uuid, func(facts map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
				facts["note_title"] = ""
				return pages
			})
		}, domain.UntitledNotebook},
		{"renamed", func() {
			if _, err := notebooks.Rename(uuid, "Kitchen"); err != nil {
				t.Fatal(err)
			}
		}, "Kitchen"},
	} {
		step.write()
		if name := openNotebook(es, uuid).Name(); name != step.want {
			t.Errorf("%s: name = %q; want %q", step.name, name, step.want)
		}
	}
}

// answerTexts are the contents of the blocks of exchange's answer, in order.
func answerTexts(exchange domain.SieveBlock) []string {
	var out []string
	for _, el := range exchange.Elements(block.AnswerAttr) {
		out = append(out, el.Content())
	}
	return out
}

// An exchange asked in a chat becomes an ai-block whose question is the asked
// blocks verbatim, is saved, announced as a created block and answered: with
// blocks written through add_to_answer, its final message discarded, or with its
// final message. It is answered alike when the chat is closed before the answer
// settles, before or after the model writes: the run holds the chat open from its
// claim until its settle has landed, and the chat ends then. The saves that follow the first
// question name the untitled chat once, by that question's opening words: the
// workspace is told the chat as it is then called, and that the views of chats
// are stale. The end of the exchange's job is heard once, after the save that
// holds its answer.
func TestOpenChat_AnExchangeIsAnsweredOpenOrClosed(t *testing.T) {
	for _, tc := range []struct {
		name    string
		written []string // blocks the model writes with add_to_answer
		closes  string   // when, if at all, the chat is closed: "before writing" or "after writing"
		want    []string
	}{
		{"written with add_to_answer, in an open chat", []string{"First block.", "Second block."}, "", []string{"First block.", "Second block."}},
		{"written with add_to_answer, in a chat closed before it settles", []string{"First block.", "Second block."}, "after writing", []string{"First block.", "Second block."}},
		{"written with add_to_answer, in a chat closed before it is written", []string{"First block.", "Second block."}, "before writing", []string{"First block.", "Second block."}},
		{"a final message, in an open chat", nil, "", []string{"the final message"}},
		{"a final message, in a chat closed before it settles", nil, "after writing", []string{"the final message"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wrote, release := make(chan struct{}), make(chan struct{})
				var es *editorService
				var endpoint *answerEndpoint
				closing := func(when string) {
					if tc.closes == when {
						close(wrote)
						<-release
					}
				}
				es, chats, endpoint, uuid := newChatEditor(t, func(domain.Exchange, string) (string, error) {
					closing("before writing")
					for _, text := range tc.written {
						if err := endpoint.write(es, text); err != nil {
							return "", err
						}
					}
					closing("after writing")
					return "the final message", nil
				})
				saves := newHeardContainers().withNames()
				es.events.Subscribe(saves)
				if err := es.Open(uuid); err != nil {
					t.Fatalf("Open: %v", err)
				}

				changes, err := es.AppendExchange(uuid, []domain.SieveBlock{prose("What is a chat?"), prose("And a turn?")})
				if err != nil {
					t.Fatalf("AppendExchange: %v", err)
				}
				if fact := saves.await(t, time.Second); fact.uuid != uuid {
					t.Errorf("the save announced %q, want the chat %q", fact.uuid, uuid)
				}
				if len(changes.Changes) != 1 || changes.Changes[0].Kind != ChangeInserted || changes.Changes[0].Block.Kind != block.KindAIBlock || changes.Changes[0].Index != 0 {
					t.Fatalf("AppendExchange returned %+v, want the exchange inserted first", changes)
				}
				closes := tc.closes != ""
				if closes {
					<-wrote
					es.Close(uuid)
					close(release)
				}
				es.WaitForJobs()

				if open := es.instanceFor(uuid) != nil; open == closes {
					t.Errorf("the chat is open: %v, want %v", open, !closes)
				}
				if got, want := saves.namings(), []string{uuid + " What is a chat? And a turn?"}; fmt.Sprint(got) != fmt.Sprint(want) {
					t.Errorf("the chat was told as %v, want %v", got, want)
				}
				if got, want := saves.answers(), []string{uuid}; fmt.Sprint(got) != fmt.Sprint(want) {
					t.Errorf("the end of the exchange's job was heard %v, want %v", got, want)
				}
				stored, err := chats.Load(uuid)
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
				exchanges := stored.Exchanges()
				if len(exchanges) != 1 || exchanges[0].ID != changes.Changes[0].Block.ID || exchanges[0].Kind != block.KindAIBlock {
					t.Fatalf("the chat holds %+v, want the one exchange", exchanges)
				}
				var question []string
				for _, el := range exchanges[0].Elements(block.QuestionAttr) {
					if el.ID == "" {
						t.Errorf("a question element has no id: %+v", el)
					}
					question = append(question, el.Kind+": "+el.Content())
				}
				if fmt.Sprint(question) != fmt.Sprint([]string{"prose: What is a chat?", "prose: And a turn?"}) {
					t.Errorf("question = %v, want the asked blocks in order", question)
				}
				if got := answerTexts(exchanges[0]); exchanges[0].Status() != domain.BlockStatusComplete || fmt.Sprint(got) != fmt.Sprint(tc.want) {
					t.Errorf("answer = %v (status %s), want %v, COMPLETE", got, exchanges[0].Status(), tc.want)
				}
			})
		})
	}
}

// A chat only grows. An exchange with no answer is kept across a close and a
// reopen, and may be asked again, open or closed: its job runs and answers it,
// a closed chat held open by the run until it settles and closed again. An answered exchange, or one
// being answered, is not asked again, nothing that is not an exchange is
// retried, and nothing is asked of a closed chat. A job a restart stranded is
// run again when the chat is opened, however lately it was claimed, and what
// was asked after it goes in the same run.
func TestOpenChat_TheListOnlyGrows(t *testing.T) {
	var fails atomic.Bool
	fails.Store(true)
	es, chats, _, uuid := newChatEditor(t, func(domain.Exchange, string) (string, error) {
		if fails.Load() {
			return "", errors.New("cli exited with status 1")
		}
		return "An answer.", nil
	})
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	id, err := idOf(es.AppendExchange(uuid, []domain.SieveBlock{prose("Will this fail?")}))
	if err != nil {
		t.Fatalf("AppendExchange: %v", err)
	}
	es.WaitForJobs()
	es.Close(uuid)
	if err := es.RetryBlockJob(uuid, id); err != nil {
		t.Errorf("a retry in a closed chat: %v", err)
	}
	es.WaitForJobs()
	if es.instanceFor(uuid) != nil {
		t.Error("a retry left a closed chat open")
	}
	if _, err := es.AppendExchange(uuid, []domain.SieveBlock{prose("Closed?")}); !errors.Is(err, ErrNotOpen) {
		t.Errorf("an ask in a closed chat: %v, want ErrNotOpen", err)
	}

	if err := es.Open(uuid); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	blocks, _ := es.Blocks(uuid)
	if len(blocks) != 1 || blocks[0].ID != id || blocks[0].Status() != domain.BlockStatusError || len(answerTexts(blocks[0])) != 0 {
		t.Fatalf("after a reopen the chat holds %+v, want the unanswered exchange", blocks)
	}

	fails.Store(false)
	if err := es.RetryBlockJob(uuid, id); err != nil {
		t.Fatalf("a retry of an unanswered exchange: %v", err)
	}
	es.WaitForJobs()
	blocks, _ = es.Blocks(uuid)
	if fmt.Sprint(answerTexts(blocks[0])) != fmt.Sprint([]string{"An answer."}) || blocks[0].StringAttr("error") != "" {
		t.Fatalf("the retry left %+v, want the exchange answered", blocks[0].Attrs)
	}

	for name, retry := range map[string]func() error{
		"an answered exchange": func() error { return es.RetryBlockJob(uuid, id) },
		"an id the chat lacks": func() error { return es.RetryBlockJob(uuid, ident.New()) },
	} {
		if err := retry(); err == nil {
			t.Errorf("a retry of %s was taken", name)
		}
	}
	inst := es.instanceFor(uuid)
	if err := inst.functions.admitRetry(inst, blocks[0].Elements(block.AnswerAttr)[0].ID); err != nil {
		t.Errorf("a block nested in an answer is refused by the chat's own rule: %v", err)
	}
	if _, err := es.AppendExchange(uuid, nil); err == nil {
		t.Error("an ask with no question was taken")
	}
	if after, _ := es.Blocks(uuid); len(after) != 1 || fmt.Sprint(answerTexts(after[0])) != fmt.Sprint([]string{"An answer."}) {
		t.Errorf("a refused verb changed the chat: %+v", after)
	}
	if err := es.Flush(uuid); !errors.Is(err, ErrNotDocument) || !strings.Contains(err.Error(), "is a chat") {
		t.Errorf("a document verb in a chat: %v, want ErrNotDocument naming a chat", err)
	}
	es.Close(uuid)

	stranded := answeredExchange("Stranded?", "")
	stranded.SetElements(block.AnswerAttr, nil)
	stranded.Attrs["status"] = string(domain.BlockStatusDispatched)
	stranded.Attrs[block.DispatchedAtAttr] = time.Now().UTC().Format(time.RFC3339)
	after := answeredExchange("Asked after?", "")
	after.SetElements(block.AnswerAttr, nil)
	after.Attrs["status"] = string(domain.BlockStatusPending)
	c, err := chats.Load(uuid)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	c.SetExchanges(append(c.Exchanges(), stranded, after))
	if _, err := chats.Save(c); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	es.WaitForJobs()
	stored, _ := chats.Load(uuid)
	if got := stored.Exchanges(); len(got) != 3 || got[1].Status() != domain.BlockStatusFolded || got[2].Status() != domain.BlockStatusComplete || fmt.Sprint(answerTexts(got[2])) != fmt.Sprint([]string{"An answer."}) {
		t.Errorf("the stranded exchange and the one after it were not run again on open as one: %+v", got)
	}
}

// A chat answers one run at a time. What is asked while an answer runs waits,
// and when it settles everything waiting goes as one run, answered under the
// last question: the earlier ones settle FOLDED, pointing at it, and the client
// is told so; the run's QUESTION holds them all with the settled turn in its
// THREAD. It is the same when the chat is closed before the answer settles: the
// runs hold the chat open, the settle runs the batch, and the chat closes once
// the batch settles. A chat reopened before the answer settles joins the instance
// the run holds and does not run that answer again: it is still running.
// Exchanges left waiting on disk go the same way when the chat is next opened.
func TestOpenChat_AsksWhileAnsweringGoAsOneRun(t *testing.T) {
	for _, before := range []string{"stays open", "closes", "closes and reopens"} {
		closes := before == "closes"
		t.Run("before it settles the chat "+before, func(t *testing.T) {
			type run struct{ block, input string }
			var mu sync.Mutex
			var runs []run
			release := make(chan struct{})
			es, chats, _, uuid := newChatEditor(t, func(ex domain.Exchange, input string) (string, error) {
				mu.Lock()
				first := len(runs) == 0
				runs = append(runs, run{ex.Block, input})
				mu.Unlock()
				if first {
					<-release
					return "Shannon, Liffey, Boyne.", nil
				}
				return "The Shannon, and the Boyne.", nil
			})
			var told []string
			hearJobs(es, uuid, domain.Hears[BlockChanged](func(e BlockChanged) {
				mu.Lock()
				defer mu.Unlock()
				told = append(told, e.Block.ID+" "+fmt.Sprint(e.Block.Attrs["status"]))
			}))
			if err := es.Open(uuid); err != nil {
				t.Fatalf("Open: %v", err)
			}
			var ids []string
			for _, q := range []string{"Name three rivers.", "Which is longest?", "And which is shortest?"} {
				id, err := idOf(es.AppendExchange(uuid, []domain.SieveBlock{prose(q)}))
				if err != nil {
					t.Fatalf("AppendExchange: %v", err)
				}
				ids = append(ids, id)
			}
			if blocks, _ := es.Blocks(uuid); blocks[1].Status() != domain.BlockStatusPending || blocks[2].Status() != domain.BlockStatusPending {
				t.Errorf("asked while answering: %s, %s, want both PENDING", blocks[1].Status(), blocks[2].Status())
			}
			if before != "stays open" {
				es.Close(uuid)
			}
			if before == "closes and reopens" {
				if err := es.Open(uuid); err != nil {
					t.Fatalf("reopen while answering: %v", err)
				}
			}
			close(release)
			es.WaitForJobs()

			if len(runs) != 2 || runs[0].block != ids[0] || runs[1].block != ids[2] {
				t.Fatalf("runs = %+v, want the first, then one for the last", runs)
			}
			for _, says := range []string{"Which is longest?", "And which is shortest?", "Shannon, Liffey, Boyne."} {
				if !strings.Contains(runs[1].input, says) {
					t.Errorf("the batch's prompt does not hold %q:\n%s", says, runs[1].input)
				}
			}
			if open := es.instanceFor(uuid) != nil; open == closes {
				t.Errorf("the chat is open: %v, want %v", open, !closes)
			}
			if !closes {
				mu.Lock()
				if !slices.Contains(told, ids[1]+" "+string(domain.BlockStatusFolded)) {
					t.Errorf("the client was told %v, want the folded exchange FOLDED", told)
				}
				mu.Unlock()
				es.Close(uuid)
			}
			stored, err := chats.Load(uuid)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			blocks := stored.Exchanges()
			if s := blocks[1].Status(); s != domain.BlockStatusFolded || blocks[1].StringAttr(block.AnsweredByAttr) != domain.NewLeafAddress(uuid, ids[2]).String() || len(answerTexts(blocks[1])) != 0 {
				t.Errorf("the folded exchange is %s answeredBy %q, want FOLDED under %s with no answer", s, blocks[1].StringAttr(block.AnsweredByAttr), ids[2])
			}
			if blocks[2].Status() != domain.BlockStatusComplete || fmt.Sprint(answerTexts(blocks[2])) != fmt.Sprint([]string{"The Shannon, and the Boyne."}) {
				t.Errorf("the last exchange is %+v, want the one answer", blocks[2].Attrs)
			}

			waiting := []domain.SieveBlock{answeredExchange("Name three mountains.", ""), answeredExchange("Which is highest?", "")}
			for _, w := range waiting {
				w.SetElements(block.AnswerAttr, nil)
				w.Attrs["status"] = string(domain.BlockStatusPending)
			}
			stored.SetExchanges(append(stored.Exchanges(), waiting...))
			if _, err := chats.Save(stored); err != nil {
				t.Fatalf("Save: %v", err)
			}
			if err := es.Open(uuid); err != nil {
				t.Fatalf("reopen: %v", err)
			}
			es.WaitForJobs()
			if len(runs) != 3 || runs[2].block != waiting[1].ID {
				t.Fatalf("runs on reopen = %+v, want one for the last waiting exchange", runs[2:])
			}
			stored, _ = chats.Load(uuid)
			got := stored.Exchanges()
			if got[3].Status() != domain.BlockStatusFolded || got[4].Status() != domain.BlockStatusComplete {
				t.Errorf("after the reopen the waiting exchanges are %s, %s, want FOLDED, COMPLETE", got[3].Status(), got[4].Status())
			}
		})
	}
}

// A chat's run settling is told as the chat answered (ChatAnswered) when its settle was saved,
// and not when it could not be.
func TestOpenChat_IsToldAnsweredOnlyWhenItsSettleWasSaved(t *testing.T) {
	reg := newTestRegistry()
	chats, notebooks, ds, st := newTestChats(t, reg)
	es := newTestEditorOver(st, reg, ds, chats, notebooks, 0)
	t.Cleanup(es.Stop)
	uuid := newChat(t, chats).UUID()
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	answered := eventtest.Of[ChatAnswered]{Recorder: &eventtest.Recorder{}}
	es.events.Subscribe(answered.Recorder)
	inst := es.instanceFor(uuid)
	for _, tc := range []struct {
		name  string
		saved bool
		want  []ChatAnswered
	}{
		{"its settle not saved", false, nil},
		{"its settle saved", true, []ChatAnswered{{UUID: uuid}}},
	} {
		inst.functions.settled(inst, tc.saved)
		if got := answered.Take(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: told %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// Each kind's functions state what its container is; a node holding one block
// holds text when its kind bears text or holds children, asked of the kind.
func TestContainerFunctions_StateTheirTraits(t *testing.T) {
	reg := newTestRegistry()
	reg.Register(processors.NewAIBlockProcessor(block.BlockServices{}, reg))
	readOnly := func(holds bool) domain.ContainerTraits {
		return domain.ContainerTraits{HoldsText: holds, ReadOnly: true, ReloadOnContentChange: true}
	}
	node := func(kind string) *ContainerInstance {
		return &ContainerInstance{shadow: &oneBlock{blk: domain.SieveBlock{Kind: kind}, registry: reg}}
	}
	for _, tc := range []struct {
		name      string
		functions ContainerFunctions
		inst      *ContainerInstance
		want      domain.ContainerTraits
	}{
		{"a document", &documentFunctions{}, &ContainerInstance{}, domain.ContainerTraits{HoldsText: true}},
		{"a chat", &chatFunctions{}, &ContainerInstance{}, domain.ContainerTraits{HoldsText: true, ReadOnly: true}},
		{"a notebook", &notebookFunctions{}, &ContainerInstance{}, readOnly(true)},
		{"a node of a text-bearing kind", &nodeFunctions{registry: reg}, node(block.KindProse), readOnly(true)},
		{"a node of a parent kind", &nodeFunctions{registry: reg}, node(block.KindAIBlock), readOnly(true)},
		{"a node of any other kind", &nodeFunctions{registry: reg}, node("no-such-kind"), readOnly(false)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.functions.traits(tc.inst); got != tc.want {
				t.Errorf("traits = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// A person who opens a container while a job's settle is being saved in it, the container closed
// when the job was asked for, joins the instance the job's run holds: the job runs once and lands,
// and when the run lets go the person's instance stays open, and the next job's update lands in it.
func TestContainerInstance_APersonJoinsTheInstanceAJobHolds(t *testing.T) {
	for _, kind := range heldJobKinds {
		t.Run(kind.name, func(t *testing.T) {
			hj := kind.build(t)
			es, uuid, first, second := hj.es, hj.uuid, hj.ids[0], hj.ids[1]
			if err := es.RetryBlockJob(uuid, first); err != nil {
				t.Fatalf("RetryBlockJob: %v", err)
			}
			gate := hj.writes.arm(uuid)
			hj.open(first)
			<-gate.reached
			if err := es.Open(uuid); err != nil {
				t.Fatalf("Open: %v", err)
			}
			close(gate.proceed)
			es.WaitForJobs()

			if runs := hj.ran(first); runs != 1 || !hj.landed(hj.stored(t, first)) {
				t.Errorf("the job ran %d times and is stored %v; want once, landed", runs, hj.stored(t, first).Attrs)
			}
			es.mu.RLock()
			held := es.instances[uuid]
			es.mu.RUnlock()
			if held == nil {
				t.Fatal("the job's end closed the instance the person opened")
			}
			if !kind.runsEachJob {
				return
			}

			hj.open(second)
			if err := es.RetryBlockJob(uuid, second); err != nil {
				t.Fatalf("RetryBlockJob: %v", err)
			}
			es.WaitForJobs()
			es.mu.RLock()
			still := es.instances[uuid]
			es.mu.RUnlock()
			if still != held || !hj.landed(hj.block(t, second)) {
				t.Errorf("the later job's update did not land in the person's instance: same instance %v, block %v", still == held, hj.block(t, second).Attrs)
			}
		})
	}
}

// A running job is stopped: the stop answers the block as it stands, still DISPATCHED while the job
// ends, and a stop asked again then is accepted. Once the job has ended the block is STOPPED, so
// stored, carrying no job and nothing the job returned, and the container closes; a stop after is
// refused, and the job can be run again, landing. A block with no job running is refused, changing
// nothing.
func TestContainerInstance_ARunningJobIsStopped(t *testing.T) {
	for _, kind := range heldJobKinds {
		t.Run(kind.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hj := kind.build(t)
				es, uuid, first, second := hj.es, hj.uuid, hj.ids[0], hj.ids[1]
				es.engine = newTestEngine(t, nil, 2, services.NewJobTracker(nil))
				unstopped := hj.stored(t, second).Status()
				if err := es.Open(uuid); err != nil {
					t.Fatalf("Open: %v", err)
				}
				if _, err := es.StopBlockJob(uuid, second); !errors.Is(err, ErrNoJobRunning) {
					t.Errorf("stopping a block with no job = %v, want ErrNoJobRunning", err)
				}
				es.Close(uuid)
				if err := es.RetryBlockJob(uuid, first); err != nil {
					t.Fatalf("RetryBlockJob: %v", err)
				}
				synctest.Wait()
				for _, stop := range []string{"the stop", "a stop asked again"} {
					if status, err := es.StopBlockJob(uuid, first); err != nil || status != domain.BlockStatusDispatched {
						t.Fatalf("%s while the job ends = %s, %v; want DISPATCHED", stop, status, err)
					}
				}
				synctest.Wait()
				if blk := hj.stored(t, first); blk.Status() != domain.BlockStatusDispatched || blk.StringAttr(block.JobAttr) == "" {
					t.Errorf("while the job ends the block is stored %v, want DISPATCHED carrying its job", blk.Attrs)
				}

				hj.open(first)
				es.WaitForJobs()
				synctest.Wait()
				if blk := hj.stored(t, first); blk.Status() != domain.BlockStatusStopped || hj.landed(blk) || blk.StringAttr(block.JobAttr) != "" {
					t.Errorf("once the job ended the block is stored %v, want STOPPED carrying no job and nothing of it", blk.Attrs)
				}
				if es.instanceFor(uuid) != nil {
					t.Error("the stopped job holds the container open")
				}
				if err := es.Open(uuid); err != nil {
					t.Fatalf("Open: %v", err)
				}
				if _, err := es.StopBlockJob(uuid, first); !errors.Is(err, ErrNoJobRunning) {
					t.Errorf("a stop after the job ended = %v, want ErrNoJobRunning", err)
				}
				es.Close(uuid)
				if got := hj.stored(t, second).Status(); got != unstopped {
					t.Errorf("the block whose stop was refused is %q, want %q as it was", got, unstopped)
				}

				if err := es.RetryBlockJob(uuid, first); err != nil {
					t.Fatalf("RetryBlockJob after the stop: %v", err)
				}
				es.WaitForJobs()
				if runs, blk := hj.ran(first), hj.stored(t, first); runs != 2 || !hj.landed(blk) {
					t.Errorf("run again, the job ran %d times and is stored %v; want twice, landed", runs, blk.Attrs)
				}
			})
		})
	}
}

// A job stopped while it waits for a worker never runs: its block is STOPPED before the stop returns,
// and the job ahead of it lands. A chat never queues a second run behind its first.
func TestContainerInstance_AQueuedJobStoppedNeverRuns(t *testing.T) {
	for _, kind := range heldJobKinds {
		if !kind.runsEachJob {
			continue
		}
		t.Run(kind.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hj := kind.build(t)
				hj.es.engine = newTestEngine(t, nil, 1, services.NewJobTracker(nil))
				es, uuid, first, second := hj.es, hj.uuid, hj.ids[0], hj.ids[1]
				for _, id := range hj.ids {
					if err := es.RetryBlockJob(uuid, id); err != nil {
						t.Fatalf("RetryBlockJob %s: %v", id, err)
					}
					synctest.Wait()
				}
				if status, err := es.StopBlockJob(uuid, second); err != nil || status != domain.BlockStatusStopped {
					t.Fatalf("StopBlockJob = %s, %v; want STOPPED", status, err)
				}
				hj.open(first)
				es.WaitForJobs()
				if runs, blk := hj.ran(second), hj.stored(t, second); runs != 0 || blk.Status() != domain.BlockStatusStopped {
					t.Errorf("the stopped job ran %d times and is stored %v; want never, STOPPED", runs, blk.Attrs)
				}
				if blk := hj.stored(t, first); !hj.landed(blk) {
					t.Errorf("the job ahead of it is stored %v, want landed", blk.Attrs)
				}
			})
		})
	}
}

// A block whose job cannot be stopped is refused, and its job goes on to land.
func TestContainerInstance_AJobThatCannotBeStoppedRunsOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hj := heldDocumentJobs(t)
		es, uuid, id := hj.es, hj.uuid, hj.ids[0]
		es.engine = newTestEngine(t, nil, 2, services.NewJobTracker(nil))
		es.registry.Register(&testRunJobProcessor{
			FencedDeserializer: block.FencedDeserializer{Kind: "gated"},
			describe: func(jctx block.JobContext) *block.ProcessorJob {
				return &block.ProcessorJob{Label: "Waiting…",
					Job: services.NewJob(jctx.JobID, func() (any, error) { hj.wait(id); return nil, nil }),
					Apply: func(_ any, b *domain.SieveBlock) {
						b.Attrs["status"], b.Attrs["result"] = string(domain.BlockStatusComplete), "landed"
					}}
			},
		})
		if err := es.RetryBlockJob(uuid, id); err != nil {
			t.Fatalf("RetryBlockJob: %v", err)
		}
		synctest.Wait()
		if status, err := es.StopBlockJob(uuid, id); !errors.Is(err, services.ErrJobNotStoppable) || status != domain.BlockStatusDispatched {
			t.Errorf("StopBlockJob = %s, %v; want DISPATCHED, ErrJobNotStoppable", status, err)
		}
		hj.open(id)
		es.WaitForJobs()
		if blk := hj.stored(t, id); !hj.landed(blk) {
			t.Errorf("the job is stored %v, want landed", blk.Attrs)
		}
	})
}

// An exchange stopped while it is answered stays its own exchange, STOPPED with what the model had
// written of its answer, and is told so; once the stop is asked the run's token is ended, so nothing
// it writes after lands, and its final message is not its answer. The question asked meanwhile runs
// next, once the stopped exchange has settled, on its own, and its prompt holds the stopped exchange.
// Run again, the stopped exchange, now the last but one, is refused.
func TestOpenChat_AStoppedExchangeKeepsItsAnswerAndTheNextRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var inputs []string
		var es *editorService
		var endpoint *answerEndpoint
		stopped := make(chan struct{})
		es, chats, endpoint, uuid := newChatEditor(t, func(ex domain.Exchange, input string) (string, error) {
			mu.Lock()
			first := len(inputs) == 0
			inputs = append(inputs, input)
			mu.Unlock()
			if !first {
				return "The Shannon.", nil
			}
			if err := endpoint.write(es, "Shannon, Liffey"); err != nil {
				return "", err
			}
			<-stopped
			if err := endpoint.write(es, "and the Boyne."); err == nil {
				t.Error("an answer block was written after the stop")
			}
			return "and the Boyne.", nil
		})
		es.engine = newTestEngine(t, nil, 2, services.NewJobTracker(nil))
		var told []string
		hearJobs(es, uuid, domain.Hears[BlockChanged](func(e BlockChanged) {
			mu.Lock()
			defer mu.Unlock()
			told = append(told, e.Block.ID+" "+fmt.Sprint(e.Block.Attrs["status"]))
		}))
		if err := es.Open(uuid); err != nil {
			t.Fatalf("Open: %v", err)
		}
		var ids []string
		for _, q := range []string{"Name three rivers.", "Which is longest?"} {
			id, err := idOf(es.AppendExchange(uuid, []domain.SieveBlock{prose(q)}))
			if err != nil {
				t.Fatalf("AppendExchange: %v", err)
			}
			ids = append(ids, id)
			synctest.Wait()
		}
		if _, err := es.StopBlockJob(uuid, ids[0]); err != nil {
			t.Fatalf("StopBlockJob: %v", err)
		}
		close(stopped)
		es.WaitForJobs()
		synctest.Wait()

		stored, err := chats.Load(uuid)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		got := stored.Exchanges()
		if got[0].Status() != domain.BlockStatusStopped || fmt.Sprint(answerTexts(got[0])) != fmt.Sprint([]string{"Shannon, Liffey"}) {
			t.Errorf("the stopped exchange is %s answering %v, want STOPPED with what was written", got[0].Status(), answerTexts(got[0]))
		}
		if got[1].Status() != domain.BlockStatusComplete || got[1].StringAttr(block.AnsweredByAttr) != "" {
			t.Errorf("the next exchange is %v, want COMPLETE, answered on its own", got[1].Attrs)
		}
		mu.Lock()
		if len(inputs) != 2 || !strings.Contains(inputs[1], "Shannon, Liffey") || !strings.Contains(inputs[1], "Which is longest?") {
			t.Errorf("the next run's prompt does not hold the stopped exchange and its own question:\n%v", inputs)
		}
		if !slices.Contains(told, ids[0]+" "+string(domain.BlockStatusStopped)) {
			t.Errorf("the client was told %v, want the exchange STOPPED", told)
		}
		mu.Unlock()
		if err := es.RetryBlockJob(uuid, ids[0]); !errors.Is(err, block.ErrNotLastExchange) {
			t.Errorf("running again the stopped exchange before the last = %v, want ErrNotLastExchange", err)
		}
	})
}

// A chat runs again only its last exchange: a failed or stopped exchange with a later question after
// it is refused (block.ErrNotLastExchange), changing nothing, and the same exchange as the last runs
// again. An ai-block of the same shape in a document, with a block after it, runs again.
func TestContainerInstance_OnlyAChatsLastExchangeRunsAgain(t *testing.T) {
	for _, status := range []domain.BlockStatus{domain.BlockStatusError, domain.BlockStatusStopped} {
		t.Run(string(status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				reg := newTestRegistry()
				chats, notebooks, ds, fs := newTestChats(t, reg)
				es := newTestEditorOver(fs, reg, ds, chats, notebooks, 0)
				t.Cleanup(es.Stop)
				answeredBy(t, reg, fs, ds, func(domain.Exchange, string) (string, error) { return "Again.", nil })
				unanswered := func() domain.SieveBlock {
					ex := answeredExchange("Which is longest?", "The Shan")
					ex.Attrs["status"] = string(status)
					return ex
				}

				for _, tc := range []struct {
					name     string
					later    bool
					admitted bool
				}{
					{"with a later question after it", true, false},
					{"as the last exchange", false, true},
				} {
					ex := unanswered()
					exchanges := []domain.SieveBlock{answeredExchange("Name three rivers.", "Shannon, Liffey, Boyne."), ex}
					if tc.later {
						exchanges = []domain.SieveBlock{ex, answeredExchange("And which is shortest?", "The Liffey.")}
					}
					c := newChat(t, chats)
					c.SetExchanges(exchanges)
					if _, err := chats.Save(c); err != nil {
						t.Fatalf("Save: %v", err)
					}
					err := es.RetryBlockJob(c.UUID(), ex.ID)
					es.WaitForJobs()
					if admitted := err == nil; admitted != tc.admitted || !tc.admitted && !errors.Is(err, block.ErrNotLastExchange) {
						t.Errorf("%s: RetryBlockJob = %v, want admitted %v", tc.name, err, tc.admitted)
					}
					stored, err := chats.Load(c.UUID())
					if err != nil {
						t.Fatalf("Load: %v", err)
					}
					got := stored.Exchanges()[slices.IndexFunc(stored.Exchanges(), func(b domain.SieveBlock) bool { return b.ID == ex.ID })]
					if want := map[bool]domain.BlockStatus{true: domain.BlockStatusComplete, false: status}[tc.admitted]; got.Status() != want {
						t.Errorf("%s: the exchange is %s, want %s", tc.name, got.Status(), want)
					}
				}

				doc := newBuffer(t, ds)
				if err := es.Open(doc.UUID()); err != nil {
					t.Fatalf("Open: %v", err)
				}
				ask := unanswered()
				id, _, err := created(es, doc.UUID(), block.KindAIBlock, ask.Attrs)
				if err != nil {
					t.Fatalf("creating the ai-block: %v", err)
				}
				if _, _, err := created(es, doc.UUID(), block.KindProse, map[string]interface{}{"content": "After it."}); err != nil {
					t.Fatalf("creating the block after it: %v", err)
				}
				if err := es.RetryBlockJob(doc.UUID(), id); err != nil {
					t.Errorf("in a document: RetryBlockJob = %v, want admitted", err)
				}
				es.WaitForJobs()
			})
		})
	}
}

// Two jobs asked for in a closed container each run once and both land in what is stored; the
// container closes once both have settled.
func TestContainerInstance_TwoJobsInAClosedContainerBothLand(t *testing.T) {
	for _, kind := range heldJobKinds {
		if !kind.runsEachJob {
			continue
		}
		t.Run(kind.name, func(t *testing.T) {
			hj := kind.build(t)
			for _, id := range hj.ids {
				if err := hj.es.RetryBlockJob(hj.uuid, id); err != nil {
					t.Fatalf("RetryBlockJob %s: %v", id, err)
				}
			}
			for _, id := range hj.ids {
				hj.open(id)
			}
			hj.es.WaitForJobs()
			for _, id := range hj.ids {
				if runs, blk := hj.ran(id), hj.stored(t, id); runs != 1 || !hj.landed(blk) {
					t.Errorf("block %s: its job ran %d times and it is stored %v; want once, landed", id, runs, blk.Attrs)
				}
			}
			if hj.es.instanceFor(hj.uuid) != nil {
				t.Error("the container is still open after both jobs settled")
			}
		})
	}
}

// An open that arrives while an instance is ending, its last holder gone, waits until the end's save
// has written before it loads, and so holds what the end saved.
func TestContainerInstance_AnOpenWhileOneEndsLoadsWhatTheEndSaved(t *testing.T) {
	for _, kind := range heldJobKinds {
		t.Run(kind.name, func(t *testing.T) {
			hj := kind.build(t)
			es, uuid, id := hj.es, hj.uuid, hj.ids[0]
			if err := es.Open(uuid); err != nil {
				t.Fatalf("Open: %v", err)
			}
			_, jobs, err := es.jobsOf(uuid)
			if err != nil {
				t.Fatalf("jobsOf: %v", err)
			}
			jobs.PatchBlock(domain.SieveBlock{ID: id, Attrs: map[string]interface{}{"note": "edited"}})
			gate := hj.writes.arm(uuid)
			closed := make(chan struct{})
			go func() {
				es.Close(uuid)
				close(closed)
			}()
			<-gate.reached

			opened := make(chan struct{})
			go func() {
				err = es.Open(uuid)
				close(opened)
			}()
			waitingOrDone(es, uuid, opened)
			close(gate.proceed)
			<-closed
			<-opened
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if overlapped := hj.writes.loadsOverlapped(); overlapped != 0 {
				t.Errorf("%d loads were made before the end's save had written", overlapped)
			}
			if got := hj.block(t, id).StringAttr("note"); got != "edited" || es.instanceFor(uuid) == nil {
				t.Errorf("the open holds note %q, open %v; want what the end saved", got, es.instanceFor(uuid) != nil)
			}
		})
	}
}

// pausingHolder is what the jobs of an open container run against, whose next claim of a run marks
// the block DISPATCHED (JobHolder.TryDispatch) and then waits, before its run is recorded, until the
// test closes proceed; claimed is closed once it waits.
type pausingHolder struct {
	block.JobHolder
	once    sync.Once
	claimed chan struct{}
	proceed chan struct{}
}

func (p *pausingHolder) TryDispatch(id, job string, deadline time.Time) (domain.SieveBlock, bool) {
	blk, ok := p.JobHolder.TryDispatch(id, job, deadline)
	p.once.Do(func() {
		close(p.claimed)
		<-p.proceed
	})
	return blk, ok
}

// A person's open that joins an instance work holds recovers a block left DISPATCHED with no run
// behind it, and leaves one whose run is live alone, including one a claim has marked DISPATCHED and
// whose run it has yet to record: each job runs once.
func TestContainerInstance_APersonsOpenRecoversOnlyWhatNoRunHolds(t *testing.T) {
	stale := map[string]interface{}{"createdAt": "", block.DispatchedAtAttr: ""}
	for _, kind := range heldJobKinds {
		t.Run(kind.name, func(t *testing.T) {
			hj := kind.build(t)
			es, uuid, claiming, stranded := hj.es, hj.uuid, hj.ids[0], hj.ids[1]
			work, _, err := es.hold(uuid, "test work")
			if err != nil {
				t.Fatalf("hold: %v", err)
			}
			jobs, _ := work.jobs()
			if err := jobs.Requeue(claiming); err != nil {
				t.Fatalf("Requeue: %v", err)
			}
			jobs.PatchBlock(domain.SieveBlock{ID: claiming, Attrs: stale})
			holder := &pausingHolder{JobHolder: jobs, claimed: make(chan struct{}), proceed: make(chan struct{})}
			es.mu.Lock()
			work.jobHolder = holder
			es.mu.Unlock()

			dispatched := make(chan struct{})
			go func() {
				es.DispatchJobIfNeeded(uuid, claiming)
				close(dispatched)
			}()
			<-holder.claimed
			strand := map[string]interface{}{"status": string(domain.BlockStatusDispatched)}
			for k, v := range stale {
				strand[k] = v
			}
			jobs.PatchBlock(domain.SieveBlock{ID: stranded, Attrs: strand})

			opened := make(chan struct{})
			go func() {
				err = es.Open(uuid)
				close(opened)
			}()
			waitingOrDone(es, uuid, opened)
			close(holder.proceed)
			<-dispatched
			<-opened
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			for _, id := range hj.ids {
				hj.open(id)
			}
			es.WaitForJobs()
			es.release(work, "test work")

			for _, id := range hj.ids {
				if runs, blk := hj.ran(id), hj.block(t, id); runs != 1 || !hj.landed(blk) {
					t.Errorf("block %s: its job ran %d times and it holds %v; want once, landed", id, runs, blk.Attrs)
				}
			}
		})
	}
}

// A container is held open by name. A hold is taken and let go by its name, and a name holding it
// already takes no second hold; a release that leaves holders keeps it open, saying who they are,
// and the last release ends it; a name let go twice, or let go after the container opened again,
// ends nothing. No two pieces of work are given one name.
func TestContainerInstance_IsHeldOpenByName(t *testing.T) {
	for _, kind := range heldJobKinds {
		t.Run(kind.name, func(t *testing.T) {
			hj := kind.build(t)
			es, uuid := hj.es, hj.uuid
			if a, b := es.work("load"), es.work("load"); a == b {
				t.Fatalf("two pieces of work are both named %q", a)
			}
			heldBy := func() []string {
				es.mu.RLock()
				defer es.mu.RUnlock()
				if inst := es.instances[uuid]; inst != nil {
					return inst.heldBy()
				}
				return nil
			}
			inst, took, err := es.hold(uuid, "a")
			if err != nil || !took {
				t.Fatalf("hold a: took %v, %v", took, err)
			}
			if again, took, _ := es.hold(uuid, "b"); again != inst || !took {
				t.Fatalf("hold b: the same instance %v, took %v", again == inst, took)
			}
			if _, took, _ := es.hold(uuid, "a"); took {
				t.Error("a name holding the container took a second hold")
			}
			if got := heldBy(); !slices.Equal(got, []string{"a", "b"}) {
				t.Errorf("held by %v, want [a b]", got)
			}
			for range 2 {
				es.release(inst, "a")
				if got := heldBy(); es.instanceFor(uuid) != inst || !slices.Equal(got, []string{"b"}) {
					t.Fatalf("after a let go: open %v, held by %v; want open, held by [b]", es.instanceFor(uuid) == inst, got)
				}
			}
			es.release(inst, "b")
			if es.instanceFor(uuid) != nil {
				t.Fatal("the last release left the container open")
			}
			if err := es.Open(uuid); err != nil {
				t.Fatalf("Open: %v", err)
			}
			es.release(inst, "b")
			if got := heldBy(); !slices.Equal(got, []string{personHolder}) {
				t.Errorf("a late release of the ended instance's holder: held by %v, want the person alone", got)
			}
		})
	}
}

// Stop ends every instance whoever holds it and refuses every hold after it: a hold let go after it
// ends nothing, an Open is ErrStopped, and a job whose run was claimed before it and settles after
// it writes nothing and opens nothing.
func TestContainerInstance_StopEndsEveryHoldAndRefusesNew(t *testing.T) {
	for _, kind := range heldJobKinds {
		t.Run(kind.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hj := kind.build(t)
				es, uuid, id := hj.es, hj.uuid, hj.ids[0]
				es.engine = newTestEngine(t, nil, 2, services.NewJobTracker(nil))
				if err := es.RetryBlockJob(uuid, id); err != nil {
					t.Fatalf("RetryBlockJob: %v", err)
				}
				synctest.Wait()
				if hj.ran(id) != 1 {
					t.Fatalf("the job ran %d times before Stop, want once", hj.ran(id))
				}
				work, _, err := es.hold(uuid, "test work")
				if err != nil {
					t.Fatalf("hold: %v", err)
				}
				es.Stop()
				if es.instanceFor(uuid) != nil {
					t.Fatal("Stop left a container work holds open")
				}
				before, err := es.stored(uuid)
				if err != nil {
					t.Fatalf("stored: %v", err)
				}
				es.release(work, "test work")
				hj.open(id)
				synctest.Wait()
				if err := es.Open(uuid); !errors.Is(err, ErrStopped) {
					t.Errorf("Open after Stop = %v, want ErrStopped", err)
				}
				after, err := es.stored(uuid)
				if err != nil {
					t.Fatalf("stored: %v", err)
				}
				if es.instanceFor(uuid) != nil || after.Version() != before.Version() || hj.landed(hj.stored(t, id)) {
					t.Errorf("after Stop: open %v, version %d → %d, the job's result landed %v; want nothing opened or written",
						es.instanceFor(uuid) != nil, before.Version(), after.Version(), hj.landed(hj.stored(t, id)))
				}
			})
		})
	}
}

// datedHolders are the places a block whose result can fall out of date is held: at the top of a
// document, in the answer of a document's ai-block, and in the answer of a chat's exchange. Each
// stores, closed, a container holding el there, and answers the container's uuid and the id of the
// top-level block el's changes are told to the client as.
var datedHolders = []struct {
	name  string
	store func(t *testing.T, es *editorService, ds *services.DocumentService, chats *services.ChatService, el domain.SieveBlock) (uuid, holder string)
}{
	{"at the top of a document", func(t *testing.T, es *editorService, ds *services.DocumentService, _ *services.ChatService, el domain.SieveBlock) (string, string) {
		uuid := openNewDocument(t, es, ds)
		if _, err := es.createBlock(uuid, el.Kind, el.ID, map[string]interface{}{"status": string(domain.BlockStatusComplete)}, nil, block.AppendIndex); err != nil {
			t.Fatalf("createBlock: %v", err)
		}
		closeWith(t, es, uuid, el)
		return uuid, el.ID
	}},
	{"in the answer of a document's ai-block", func(t *testing.T, es *editorService, ds *services.DocumentService, _ *services.ChatService, el domain.SieveBlock) (string, string) {
		es.registry.Register(answeringHost{&testRunJobProcessor{FencedDeserializer: block.FencedDeserializer{Kind: "mock-ask"}}})
		uuid := openNewDocument(t, es, ds)
		host := domain.NewSieveBlock("mock-ask", "", map[string]interface{}{"status": string(domain.BlockStatusComplete)})
		// Created COMPLETE, as the block at the top of a document is: a block created PENDING has its
		// job dispatched, and that run would race the state closeWith leaves.
		settled := el.Clone()
		settled.Attrs["status"] = string(domain.BlockStatusComplete)
		host.SetElements(block.AnswerAttr, domain.Elements{settled})
		id, _, err := created(es, uuid, host.Kind, host.Attrs)
		if err != nil {
			t.Fatalf("creating a block: %v", err)
		}
		closeWith(t, es, uuid, el)
		return uuid, id
	}},
	{"in the answer of a chat's exchange", func(t *testing.T, es *editorService, _ *services.DocumentService, chats *services.ChatService, el domain.SieveBlock) (string, string) {
		es.registry.Register(processors.NewAIBlockProcessor(block.BlockServices{}, es.registry))
		exchange := answeredExchange("Draw it.", "")
		exchange.SetElements(block.AnswerAttr, domain.Elements{el})
		c := newChat(t, chats)
		c.SetExchanges([]domain.SieveBlock{exchange})
		if _, err := chats.Save(c); err != nil {
			t.Fatalf("Save: %v", err)
		}
		return c.UUID(), exchange.ID
	}},
}

// openNewDocument stores a new document and opens it.
func openNewDocument(t *testing.T, es *editorService, ds *services.DocumentService) string {
	t.Helper()
	doc, err := ds.Save(newBuffer(t, ds))
	if err != nil {
		t.Fatalf("storing a document: %v", err)
	}
	if err := es.Open(doc.UUID()); err != nil {
		t.Fatalf("Open: %v", err)
	}
	return doc.UUID()
}

// closeWith writes el's attrs over the block of open document uuid it names, with no job
// dispatched, and closes the document.
func closeWith(t *testing.T, es *editorService, uuid string, el domain.SieveBlock) {
	t.Helper()
	_, jobs, err := es.jobsOf(uuid)
	if err != nil {
		t.Fatalf("jobsOf: %v", err)
	}
	if !jobs.PatchBlock(el) {
		t.Fatalf("the document holds no block %s", el.ID)
	}
	es.Close(uuid)
}

// A container's jobs are brought up to date when it is opened and, while it is open, when settings
// are saved, wherever the block is held: a block whose kind reports it out of date is run again,
// and one left PENDING is run, once; one up to date is not. Its run is told to the client as the
// top-level block that is it or holds it. A container closed when settings are saved is brought up
// to date when it is next opened.
func TestContainerInstance_BringTheirJobsUpToDate(t *testing.T) {
	reg := newTestRegistry()
	open := func(t *testing.T, es *editorService, _ *datedKind, uuid string) {
		if err := es.Open(uuid); err != nil {
			t.Fatalf("Open: %v", err)
		}
	}
	for _, holder := range datedHolders {
		for _, tc := range []struct {
			name    string
			status  domain.BlockStatus // the block's status as stored
			madeFor string             // what its result was made for, as stored
			then    func(t *testing.T, es *editorService, k *datedKind, uuid string)
			runs    int
			madeNow string // what its result is made for at the end
		}{
			{"up to date, opened", domain.BlockStatusComplete, "one", open, 0, "one"},
			{"out of date, opened", domain.BlockStatusComplete, "old", open, 1, "one"},
			{"left PENDING, opened", domain.BlockStatusPending, "one", open, 1, "one"},
			{"out of date and PENDING, opened", domain.BlockStatusPending, "old", open, 1, "one"},
			{"put out of date while open, settings saved", domain.BlockStatusComplete, "one",
				func(t *testing.T, es *editorService, k *datedKind, uuid string) {
					open(t, es, k, uuid)
					es.WaitForJobs()
					k.publish("two")
					es.UpdateOpenJobs()
				}, 1, "two"},
			{"put out of date while closed, settings saved, then opened", domain.BlockStatusComplete, "one",
				func(t *testing.T, es *editorService, k *datedKind, uuid string) {
					k.publish("two")
					es.UpdateOpenJobs()
					es.WaitForJobs()
					if runs := k.ran(); runs != 0 {
						t.Errorf("a closed container's job ran %d times when settings were saved", runs)
					}
					open(t, es, k, uuid)
				}, 1, "two"},
		} {
			t.Run(holder.name+", "+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					chats, notebooks, ds, fs := newTestChats(t, reg)
					es := newTestEditorOver(fs, reg, ds, chats, notebooks, 0)
					t.Cleanup(es.Stop)
					k := registerDatedKind(reg)
					el := domain.NewSieveBlock("dated", "", map[string]interface{}{
						"status": string(tc.status), "madeFor": tc.madeFor, "createdAt": time.Now().UTC().Format(time.RFC3339)})
					uuid, holderID := holder.store(t, es, ds, chats, el)

					var toldMu sync.Mutex
					var told []string
					hearJobs(es, uuid, domain.Hears[BlockChanged](func(e BlockChanged) {
						toldMu.Lock()
						defer toldMu.Unlock()
						told = append(told, e.Block.ID)
					}))
					tc.then(t, es, k, uuid)
					es.WaitForJobs()

					if runs := k.ran(); runs != tc.runs {
						t.Errorf("its job ran %d times, want %d", runs, tc.runs)
					}
					blocks, err := es.Blocks(uuid)
					if err != nil {
						t.Fatalf("Blocks: %v", err)
					}
					blk, _ := reg.Find(blocks, el.ID)
					if blk == nil {
						t.Fatalf("the container holds no block %s", el.ID)
					}
					if blk.StringAttr("madeFor") != tc.madeNow || blk.Status() != domain.BlockStatusComplete {
						t.Errorf("the block holds %v, want made for %q, COMPLETE", blk.Attrs, tc.madeNow)
					}
					toldMu.Lock()
					defer toldMu.Unlock()
					if (len(told) > 0) != (tc.runs > 0) {
						t.Errorf("the client was told %v; want told of a run, and only of one", told)
					}
					for _, id := range told {
						if id != holderID {
							t.Errorf("the client was told of %s, want only %s", id, holderID)
						}
					}
				})
			})
		}
	}
}

// A block whose job has finished is run again when asked, wherever it is held: at the top of a
// document, and in the answer of a document's ai-block or a chat's exchange. Its job runs once and
// it is COMPLETE again, and its run is told to the client as the top-level block that is it or
// holds it.
func TestContainerInstance_AFinishedBlockIsRunAgainWhereverItIsHeld(t *testing.T) {
	reg := newTestRegistry()
	for _, holder := range datedHolders {
		t.Run(holder.name, func(t *testing.T) {
			chats, notebooks, ds, fs := newTestChats(t, reg)
			es := newTestEditorOver(fs, reg, ds, chats, notebooks, 0)
			t.Cleanup(es.Stop)
			k := registerDatedKind(reg)
			el := domain.NewSieveBlock("dated", "", map[string]interface{}{
				"status": string(domain.BlockStatusComplete), "madeFor": "one", "createdAt": time.Now().UTC().Format(time.RFC3339)})
			uuid, holderID := holder.store(t, es, ds, chats, el)
			if err := es.Open(uuid); err != nil {
				t.Fatalf("Open: %v", err)
			}
			es.WaitForJobs()

			var toldMu sync.Mutex
			var told []string
			hearJobs(es, uuid, domain.Hears[BlockChanged](func(e BlockChanged) {
				toldMu.Lock()
				defer toldMu.Unlock()
				told = append(told, e.Block.ID)
			}))
			if err := es.RetryBlockJob(uuid, el.ID); err != nil {
				t.Fatalf("RetryBlockJob of a finished block: %v", err)
			}
			es.WaitForJobs()

			if runs := k.ran(); runs != 1 {
				t.Errorf("its job ran %d times, want 1", runs)
			}
			blocks, err := es.Blocks(uuid)
			if err != nil {
				t.Fatalf("Blocks: %v", err)
			}
			if blk, _ := reg.Find(blocks, el.ID); blk == nil || blk.Status() != domain.BlockStatusComplete {
				t.Errorf("the block after its run is %v, want COMPLETE", blk)
			}
			toldMu.Lock()
			defer toldMu.Unlock()
			if len(told) == 0 {
				t.Error("the client was told nothing of the run")
			}
			for _, id := range told {
				if id != holderID {
					t.Errorf("the client was told of %s, want only %s", id, holderID)
				}
			}
		})
	}
}
