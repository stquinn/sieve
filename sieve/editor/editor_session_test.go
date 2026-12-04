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
	"time"

	"sieve/ident"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/ink"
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
// it, over a notebook titled Ideas whose source is its strokes log, of two pages: the first
// transcribed, the second naming the image pageImage. The ink-page kind is registered as the
// composition root registers it. Filing goes to a counting filer on a real engine.
func newNotebookEditor(t *testing.T) (*EditorService, *services.NotebookService, string, *countingFiler) {
	t.Helper()
	chats, notebooks, ds, st := newTestChats(t)
	block.RegisterProcessor(ink.NewInkPageKind())
	es := NewEditorService(ds, block.NewDocumentCodec(block.GlobalRegistry()), 0)
	es.SetNotebooks(notebooks)
	es.SetContainers(services.NewContainers(st, ds, chats, notebooks))
	notebooks.SetChangeListener(es)
	es.SetEngine(services.NewJobEngine(map[string]int{"ai": 1}, 1, services.NewJobTracker()))
	filer := &countingFiler{seen: map[string]int{}}
	es.ai = filer
	t.Cleanup(es.CloseAll)

	nb, err := notebooks.Create(func(uuid string) map[string]interface{} {
		return map[string]interface{}{"title": "Ideas", "source": domain.NewLeafAddress(uuid, ink.StrokesKey).String(),
			"note": map[string]interface{}{"pageAspect": 0.75}}
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	transcript := []interface{}{map[string]interface{}{"kind": "prose", "attrs": map[string]interface{}{"id": transcribed, "content": "a line read"}}}
	editNotebook(t, notebooks, nb.UUID(), func(_ map[string]interface{}, _ []domain.SieveBlock) []domain.SieveBlock {
		return []domain.SieveBlock{
			notebookPage(notebookPage1, map[string]interface{}{ink.AttrTranscript: transcript, ink.AttrTranscriptKey: "k1", ink.AttrTranscriptStatus: "ready"}),
			notebookPage(notebookPage2, map[string]interface{}{ink.AttrPageImage: domain.NewLeafAddress(nb.UUID(), pageImage).String()}),
		}
	})
	return es, notebooks, nb.UUID(), filer
}

// editNotebook writes notebook uuid through notebooks as edit leaves it: edit changes the facts in
// place and returns the pages, in order, the notebook then holds.
// loadNotebook is notebook uuid as stored now.
func loadNotebook(t *testing.T, notebooks *services.NotebookService, uuid string) *domain.Notebook {
	t.Helper()
	nb, err := notebooks.Load(uuid)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return nb
}

func editNotebook(t *testing.T, notebooks *services.NotebookService, uuid string, edit func(facts map[string]interface{}, pages []domain.SieveBlock) []domain.SieveBlock) {
	t.Helper()
	if _, err := notebooks.Update(uuid, func(nb *domain.Notebook) {
		facts := nb.Facts()
		pages := edit(facts, nb.Pages())
		nb.Rebuild(facts, pages)
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
}

// A notebook opens as its pages, without a document shadow: each page carries every steady attr,
// empty where it has none; it answers its kind, its version and its own facts, without its pages; a
// transcript's block is held by its page, which is the top-level block of its text. Open or closed,
// its blocks are its pages, an asset a page names is held by that page and its strokes log, which
// its facts name, by the notebook itself.
func TestNotebookSession_ANotebookIsItsPages(t *testing.T) {
	es, notebooks, uuid, _ := newNotebookEditor(t)
	if err := es.Open(uuid); err != nil {
		t.Fatal(err)
	}
	if es.sessionFor(uuid) == nil || es.shadowFor(uuid) != nil || len(es.openUUIDs()) != 0 {
		t.Fatalf("want a session that is no document")
	}
	blocks, ok := es.FrontendBlocks(uuid)
	if !ok || len(blocks) != 2 || blocks[0].ID != notebookPage1 || blocks[1].ID != notebookPage2 || blocks[1].Kind != ink.KindInkPage {
		t.Fatalf("FrontendBlocks = %+v, %v; want the two pages", blocks, ok)
	}
	for _, key := range []string{"name", ink.AttrTranscriptKey, ink.AttrTranscriptStatus, ink.AttrTranscriptError} {
		if v, has := blocks[1].Attrs[key]; !has || v != "" {
			t.Errorf("an untranscribed page's %s = %v, %v; want it empty", key, v, has)
		}
	}
	if kind, open := es.ContainerKind(uuid); !open || kind != domain.NotebookKind {
		t.Errorf("ContainerKind = %q, %v", kind, open)
	}
	stored, err := notebooks.Load(uuid)
	if err != nil {
		t.Fatal(err)
	}
	if version, open := es.ContainerVersion(uuid); !open || version != stored.Version() {
		t.Errorf("ContainerVersion = %d, %v; want %d", version, open, stored.Version())
	}
	own := es.ContainerAttrs(uuid)
	if note, _ := own["note"].(map[string]interface{}); own["title"] != "Ideas" || own["id"] != uuid || note == nil || note["pages"] != nil || note["pageAspect"] != 0.75 {
		t.Errorf("ContainerAttrs = %v; want the notebook's facts, the note without its pages", own)
	}
	s := es.sessionFor(uuid)
	if page, held := s.holder(transcribed); !held || page.ID != notebookPage1 {
		t.Errorf("holder of a transcript block = %v, %v; want page 1", page.ID, held)
	}
	if places := s.textPlaces(); len(places) != 1 || places[0].ID != transcribed || places[0].Root != notebookPage1 {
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
			{ink.StrokesKey, uuid, true},
			{pageImage, notebookPage2, true},
			{"no-such-asset.png", "", false},
		} {
			if holding, held, err := es.AssetHolder(uuid, tc.key); err != nil || held != tc.held || holding != tc.holder {
				t.Errorf("AssetHolder of the %s notebook's %s = %q, %v, %v; want %q, %v", state, tc.key, holding, held, err, tc.holder, tc.held)
			}
		}
	}
	if attrs := es.ContainerAttrs(uuid); attrs != nil {
		t.Errorf("ContainerAttrs of a closed notebook = %v", attrs)
	}
	if err := es.Open(testMissingUUID); err == nil {
		t.Error("Open of a uuid naming nothing succeeded")
	}
}

// A write to an open notebook raises the container updated, first and once, when its own facts or
// its name changed, then one standard event for each page it removed, added, moved or changed;
// nothing for a page that did not change. A status and error cleared reach the client as empty. A
// write to a notebook no session holds raises nothing.
func TestNotebookSession_AReloadRaisesAnEventPerPageChanged(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(facts map[string]interface{}, pages []domain.SieveBlock) []domain.SieveBlock
		want []string
	}{
		{"nothing", func(_ map[string]interface{}, pages []domain.SieveBlock) []domain.SieveBlock { return pages }, nil},
		{"a page's status", func(_ map[string]interface{}, pages []domain.SieveBlock) []domain.SieveBlock {
			pages[1].Attrs[ink.AttrTranscriptStatus] = "running"
			return pages
		}, []string{"updated " + notebookPage2 + " running"}},
		{"a status and error cleared", func(_ map[string]interface{}, pages []domain.SieveBlock) []domain.SieveBlock {
			delete(pages[0].Attrs, ink.AttrTranscriptStatus)
			delete(pages[0].Attrs, ink.AttrTranscriptError)
			return pages
		}, []string{"updated " + notebookPage1 + " "}},
		{"the notebook's title", func(facts map[string]interface{}, pages []domain.SieveBlock) []domain.SieveBlock {
			facts["title"] = "Renamed"
			return pages
		}, []string{"itself Renamed titled Renamed"}},
		{"its title and a page", func(facts map[string]interface{}, pages []domain.SieveBlock) []domain.SieveBlock {
			facts["title"] = "Renamed"
			pages[1].Attrs[ink.AttrTranscriptStatus] = "running"
			return pages
		}, []string{"itself Renamed titled Renamed", "updated " + notebookPage2 + " running"}},
		{"a page added", func(_ map[string]interface{}, pages []domain.SieveBlock) []domain.SieveBlock {
			return []domain.SieveBlock{pages[0], notebookPage(notebookPage3, nil), pages[1]}
		}, []string{"created " + notebookPage3 + " 1"}},
		{"a page removed", func(_ map[string]interface{}, pages []domain.SieveBlock) []domain.SieveBlock { return pages[1:] },
			[]string{"removed " + notebookPage1}},
		{"the pages moved", func(_ map[string]interface{}, pages []domain.SieveBlock) []domain.SieveBlock {
			return []domain.SieveBlock{pages[1], pages[0]}
		}, []string{"order " + notebookPage2 + "," + notebookPage1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es, notebooks, uuid, _ := newNotebookEditor(t)
			var heard []string
			(&mockLifecycleListener{
				onContainer: func(uuid string) {
					nb := loadNotebook(t, notebooks, uuid)
					heard = append(heard, fmt.Sprint("itself ", nb.Name(), " titled ", nb.Facts()["title"]))
				},
				onUpdated: func(_, blockID string, attrs map[string]interface{}) {
					heard = append(heard, fmt.Sprint("updated ", blockID, " ", attrs[ink.AttrTranscriptStatus]))
				},
				onCreatedAt: func(_, blockID string, index int) { heard = append(heard, fmt.Sprint("created ", blockID, " ", index)) },
				onRemoved:   func(_, blockID string) { heard = append(heard, "removed "+blockID) },
				onOrder:     func(_ string, order []string) { heard = append(heard, "order "+strings.Join(order, ",")) },
			}).hear(es)
			if err := es.Open(uuid); err != nil {
				t.Fatal(err)
			}
			editNotebook(t, notebooks, uuid, tc.edit)
			if !slices.Equal(heard, tc.want) {
				t.Errorf("heard %q, want %q", heard, tc.want)
			}
		})
	}
}

// A save of a notebook no session holds reaches nothing; one of an open notebook is told as the
// container updated, once the session holds what was saved.
func TestNotebookSession_ASaveReachesOnlyTheOpenSession(t *testing.T) {
	es, notebooks, uuid, _ := newNotebookEditor(t)
	type pushed struct {
		uuid, name string
		attrs      map[string]interface{}
	}
	var got []pushed
	(&mockLifecycleListener{onContainer: func(uuid string) {
		name, _ := es.ContainerName(uuid)
		got = append(got, pushed{uuid, name, es.ContainerAttrs(uuid)})
	}}).hear(es)
	save := func(seq int) {
		t.Helper()
		nb, err := notebooks.Load(uuid)
		if err != nil {
			t.Fatal(err)
		}
		facts := nb.Facts()
		facts["note_synced_seq"] = seq
		nb.Rebuild(facts, nb.Entries())
		if _, err := notebooks.Save(nb); err != nil {
			t.Fatalf("Save: %v", err)
		}
	}
	save(1)
	if len(got) != 0 {
		t.Fatalf("a save with no session open pushed %+v", got)
	}
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	save(2)
	if len(got) != 1 || got[0].uuid != uuid || got[0].name != "Ideas" || got[0].attrs["note_synced_seq"] != 2 {
		t.Fatalf("pushed %+v, want the container updated once, carrying its name and the saved facts", got)
	}
	if attrs := es.ContainerAttrs(uuid); attrs["note_synced_seq"] != 2 {
		t.Errorf("the session still holds %v", attrs["note_synced_seq"])
	}
}

// A notebook's page runs its own job: a retry of it reaches the page's kind, which refuses it here
// since it was given nothing to transcribe with, and a retry of a transcript's block is refused as
// any block's in a session that holds no jobs.
func TestNotebookSession_APagesRetryReachesItsKind(t *testing.T) {
	es, _, uuid, _ := newNotebookEditor(t)
	if err := es.Open(uuid); err != nil {
		t.Fatal(err)
	}
	if err := es.RetryBlockJob(uuid, notebookPage2); !errors.Is(err, ink.ErrNoTranscriber) {
		t.Errorf("a page's retry = %v, want its kind's answer", err)
	}
	if err := es.RetryBlockJob(uuid, transcribed); !errors.Is(err, ErrNotDocument) {
		t.Errorf("a transcript block's retry = %v, want ErrNotDocument", err)
	}
}

// What an AI can do with a notebook is the notebook's AI ability words while an AI is configured
// when it opens, and nothing otherwise; a document open beside it has none either way.
func TestNotebookSession_OffersItsAIAbilitiesWhileAnAIIsConfigured(t *testing.T) {
	for _, tc := range []struct {
		name string
		tier domain.Tier
		want map[string]bool
	}{
		{"with an AI", domain.TierSmart, map[string]bool{domain.AbilityTranscribe: true, domain.AbilityDescribe: true}},
		{"without one", domain.TierDumb, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es, _, uuid, _ := newNotebookEditor(t)
			es.SetTier(func() domain.Tier { return tc.tier })
			doc, err := es.documents.New()
			if err != nil {
				t.Fatal(err)
			}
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
			if got := es.AIAbilities(doc.UUID()); got != nil {
				t.Errorf("a document's AI abilities = %v", got)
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
// wired as the composition root wires it.
func newNodeEditor(t *testing.T) (*EditorService, *nodeResolver) {
	t.Helper()
	es, _, _, _ := newNotebookEditor(t)
	nodes := &nodeResolver{uuid: "019a0000-0000-7000-8000-00000000beef", attrs: map[string]interface{}{"page": "p1"}}
	es.SetNodes(nodes)
	return es, nodes
}

func TestNodeSession_OpensTheNodesOneBlockAndClosesWhenItNoLongerResolves(t *testing.T) {
	es, nodes := newNodeEditor(t)
	type pushed struct {
		blockID string
		attrs   map[string]interface{}
	}
	var got []pushed
	es.SetLifecycleListener(&mockLifecycleListener{onUpdated: func(_, blockID string, attrs map[string]interface{}) {
		got = append(got, pushed{blockID, attrs})
	}})
	if err := es.Open(nodes.uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	blocks, ok := es.FrontendBlocks(nodes.uuid)
	if !ok || len(blocks) != 1 || blocks[0].ID != nodes.uuid || blocks[0].Kind != nodeKind || blocks[0].Attrs["page"] != "p1" {
		t.Fatalf("FrontendBlocks = %+v, %v; want the node's one block", blocks, ok)
	}
	if _, stored := es.ContainerVersion(nodes.uuid); es.shadowFor(nodes.uuid) != nil || len(es.openUUIDs()) != 0 || stored {
		t.Error("a node opened as a document or a stored container")
	}

	nodes.set(map[string]interface{}{"page": "p2"}, false)
	if err := es.Refresh(nodes.uuid); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if len(got) != 1 || got[0].blockID != nodes.uuid || got[0].attrs["page"] != "p2" {
		t.Fatalf("pushed %+v, want one attrs update carrying the node's new attrs", got)
	}
	if blocks, _ := es.FrontendBlocks(nodes.uuid); blocks[0].Attrs["page"] != "p2" {
		t.Errorf("the session still holds %v", blocks[0].Attrs["page"])
	}

	nodes.set(nil, true)
	if err := es.Refresh(nodes.uuid); err != nil {
		t.Fatalf("Refresh of a node gone: %v", err)
	}
	if es.sessionFor(nodes.uuid) != nil || len(got) != 1 {
		t.Errorf("a node that no longer resolves: session %v, pushed %+v", es.sessionFor(nodes.uuid), got)
	}
	if err := es.Open(nodes.uuid); err == nil {
		t.Error("Open of a node that no longer resolves succeeded")
	}
}

// A notebook and a node are read-only sessions: every document verb refuses them, naming
// what they are, and leaves what they hold as it was. They hold no jobs: an answer is refused, and
// a dispatch or a run of a job does nothing.
func TestReadOnlySessions_RefuseEveryDocumentVerb(t *testing.T) {
	for _, session := range []struct {
		name, says string
		open       func(t *testing.T) (es *EditorService, uuid, kind string)
	}{
		{"notebook", "is a notebook", func(t *testing.T) (*EditorService, string, string) {
			es, _, uuid, _ := newNotebookEditor(t)
			return es, uuid, domain.PageKind
		}},
		{"node", "is a " + nodeKind + " node", func(t *testing.T) (*EditorService, string, string) {
			es, nodes := newNodeEditor(t)
			return es, nodes.uuid, nodeKind
		}},
	} {
		t.Run(session.name, func(t *testing.T) {
			es, uuid, kind := session.open(t)
			if err := es.Open(uuid); err != nil {
				t.Fatalf("Open: %v", err)
			}
			before, _ := es.FrontendBlocks(uuid)
			entries := []block.ContentEntry{{MIMEType: "text/plain", Content: "SELECT 1"}}

			for _, tc := range []struct {
				name string
				verb func() error
			}{
				{"create-block", func() error {
					return es.HandleBlockOp(uuid, block.BlockOp{Type: "create-block", Kind: kind})
				}},
				{"update-block", func() error {
					return es.HandleBlockOp(uuid, block.BlockOp{Type: "update-block", BlockID: uuid, Kind: kind, Attrs: map[string]interface{}{"source": "y"}})
				}},
				{"delete-block", func() error { return es.HandleBlockOp(uuid, block.BlockOp{Type: "delete-block", BlockID: uuid}) }},
				{"doc-update", func() error { return es.UpdateMarkdown(uuid, "# replaced") }},
				{"retry-block-job", func() error { return es.RetryBlockJob(uuid, uuid) }},
				{"update-block merge", func() error {
					return es.UpdateBlock(uuid, domain.SieveBlock{ID: uuid, Attrs: map[string]interface{}{"status": "PENDING"}})
				}},
				{"text-replace", func() error {
					return es.ReplaceText(uuid, domain.TextEdit{BlockID: uuid, Quote: "x", Grain: domain.GrainLiteral})
				}},
				{"export", func() error { _, err := es.Export(uuid, nil, block.MarkdownGenerator{}); return err }},
				{"enter-markdown", func() error { _, err := es.EnterMarkdown(uuid); return err }},
				{"enter-wysiwyg", func() error { return es.EnterWysiwyg(uuid) }},
				{"flush", func() error { return es.Flush(uuid) }},
				{"create", func() error { _, _, err := es.CreateBlock(uuid, kind, nil, block.AppendIndex); return err }},
				{"paste-slice", func() error { _, err := es.HandlePasteSlice(uuid, [][]block.ContentEntry{entries}, 0); return err }},
				{"extract", func() error {
					_, _, err := es.CreateBlockFromEntries(uuid, kind, entries, block.ActionExtract, uuid)
					return err
				}},
				{"transform", func() error {
					_, _, err := es.CreateBlockFromEntries(uuid, kind, entries, block.ActionTransform, uuid)
					return err
				}},
				{"jobs", func() error { _, err := es.sessionFor(uuid).jobs(); return err }},
				{"append-to-answer", func() error {
					return es.AppendToAnswer(domain.Exchange{Container: uuid, Block: uuid}, domain.NewSieveBlock(block.KindProse, "", nil), false)
				}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					err := tc.verb()
					if !errors.Is(err, ErrNotDocument) {
						t.Errorf("err = %v, want ErrNotDocument", err)
					}
					if err != nil && !strings.Contains(err.Error(), session.says) {
						t.Errorf("err = %v, want it to say it %s", err, session.says)
					}
				})
			}
			for name, paste := range map[string]func() block.PasteResult{
				"paste":     func() block.PasteResult { return es.HandlePaste(uuid, entries, 0) },
				"placement": func() block.PasteResult { return es.HandlePlacement(uuid, entries, 0) },
			} {
				if res := paste(); res.Outcome != block.OutcomeNothing {
					t.Errorf("%s = %+v, want nothing", name, res)
				}
			}
			es.DispatchJobIfNeeded(uuid, uuid)
			es.RunJob(context.Background(), uuid, uuid)
			es.WaitForJobs()
			if after, _ := es.FrontendBlocks(uuid); fmt.Sprint(after) != fmt.Sprint(before) {
				t.Errorf("a refused verb changed the session: %+v → %+v", before, after)
			}
		})
	}
}

// Closing a notebook, and every filing verb asked of it, files nothing and writes nothing.
func TestNotebookSession_CloseFilesNothing(t *testing.T) {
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
	es.CloseDocument(uuid)
	es.CloseAllAndFile([]string{uuid})
	es.FileDocument(uuid)
	es.WaitForJobs()
	waitFiling(t, func() bool { return filer.count(uuid) > 0 })

	if got := filer.count(uuid); got != 0 {
		t.Errorf("a notebook was filed %d time(s)", got)
	}
	if stored, err := notebooks.Load(uuid); err != nil || stored.Version() != before.Version() {
		t.Errorf("closing wrote the notebook: version %d → %v (%v)", before.Version(), stored, err)
	}
}

// An open notebook answers what it is called: the name it was given, else its tablet's title, else
// domain.UntitledNotebook. A write that changes the name, a rename in its .meta or a new title in its facts alike,
// reaches the open session as the container updated with its new name, and one that leaves it
// alone does not.
func TestNotebookSession_ANewNameReachesTheOpenSession(t *testing.T) {
	es, notebooks, uuid, _ := newNotebookEditor(t)
	var named []string
	(&mockLifecycleListener{onContainer: func(uuid string) {
		named = append(named, uuid+" "+loadNotebook(t, notebooks, uuid).Name())
	}}).hear(es)
	if _, open := es.ContainerName(uuid); open {
		t.Error("a notebook no session holds has a name")
	}
	if err := es.Open(uuid); err != nil {
		t.Fatal(err)
	}
	if name, open := es.ContainerName(uuid); !open || name != "Ideas" {
		t.Errorf("ContainerName = %q, %v", name, open)
	}
	if _, err := notebooks.SaveMeta(uuid, func(m domain.DocumentMeta) { m.All()["foreign"] = "x" }); err != nil {
		t.Fatal(err)
	}
	if _, err := notebooks.Rename(uuid, "Kitchen"); err != nil {
		t.Fatal(err)
	}
	if _, err := notebooks.Rename(uuid, ""); err != nil {
		t.Fatal(err)
	}
	editNotebook(t, notebooks, uuid, func(facts map[string]interface{}, pages []domain.SieveBlock) []domain.SieveBlock {
		facts["title"] = ""
		return pages
	})
	if name, _ := es.ContainerName(uuid); name != domain.UntitledNotebook || strings.Join(named, ",") != uuid+" Kitchen,"+uuid+" Ideas,"+uuid+" "+domain.UntitledNotebook {
		t.Errorf("ContainerName = %q, heard %q", name, named)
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
// settles: what was written while it was open is kept, and the settle opens the
// chat for the write and closes it again. The saves that follow the first
// question name the untitled chat once, by that question's opening words: the
// workspace is told the chat as it is then called, and that the views of chats
// are stale. The end of the exchange's job is heard once, after the save that
// holds its answer.
func TestChatSession_AnExchangeIsAnsweredOpenOrClosed(t *testing.T) {
	for _, tc := range []struct {
		name    string
		written []string // blocks the model writes with add_to_answer
		closes  bool     // the chat is closed before the answer settles
		want    []string
	}{
		{"written with add_to_answer, in an open chat", []string{"First block.", "Second block."}, false, []string{"First block.", "Second block."}},
		{"written with add_to_answer, in a chat closed before it settles", []string{"First block.", "Second block."}, true, []string{"First block.", "Second block."}},
		{"a final message, in an open chat", nil, false, []string{"the final message"}},
		{"a final message, in a chat closed before it settles", nil, true, []string{"the final message"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrote, release := make(chan struct{}), make(chan struct{})
			var es *EditorService
			var endpoint *answerEndpoint
			es, chats, endpoint, uuid := newChatEditor(t, func(domain.Exchange, string) (string, error) {
				for _, text := range tc.written {
					if err := endpoint.write(es, text); err != nil {
						return "", err
					}
				}
				if tc.closes {
					close(wrote)
					<-release
				}
				return "the final message", nil
			})
			saves := newRecordingSaves().namingChats(chats)
			es.SetSavedNotifier(saves)
			es.SetChatAnsweredListener(saves)
			var created []string
			es.SetLifecycleListener(&mockLifecycleListener{
				onCreated: func(_, kind, id, _ string) { created = append(created, kind+" "+id) },
			})
			if err := es.Open(uuid); err != nil {
				t.Fatalf("Open: %v", err)
			}

			id, err := es.AppendExchange(uuid, []domain.SieveBlock{prose("What is a chat?"), prose("And a turn?")})
			if err != nil {
				t.Fatalf("AppendExchange: %v", err)
			}
			if fact := saves.await(t, time.Second); fact.uuid != uuid {
				t.Errorf("the save announced %q, want the chat %q", fact.uuid, uuid)
			}
			if fmt.Sprint(created) != fmt.Sprint([]string{block.KindAIBlock + " " + id}) {
				t.Errorf("created = %v, want the exchange", created)
			}
			if tc.closes {
				<-wrote
				es.Close(uuid)
				close(release)
			}
			es.WaitForJobs()

			if open := es.sessionFor(uuid) != nil; open == tc.closes {
				t.Errorf("the chat is open: %v, want %v", open, !tc.closes)
			}
			if got, want := saves.namings(), []string{uuid + " What is a chat? And a turn?"}; fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("the chat was told as %v, want %v", got, want)
			}
			if listed := saves.listings(); listed != 1 {
				t.Errorf("the views of chats were made stale %d times, want once", listed)
			}
			// The ask is heard once; the saves that write its answer are not asks.
			if got, want := saves.asks(), []string{uuid}; fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("the chat was asked %v, want %v", got, want)
			}
			if got, want := saves.answers(), []string{uuid}; fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("the end of the exchange's job was heard %v, want %v", got, want)
			}
			stored, err := chats.Load(uuid)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			exchanges := stored.Exchanges()
			if len(exchanges) != 1 || exchanges[0].ID != id || exchanges[0].Kind != block.KindAIBlock {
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
			if got := answerTexts(exchanges[0]); exchanges[0].Status() != block.BlockStatusComplete || fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("answer = %v (status %s), want %v, COMPLETE", got, exchanges[0].Status(), tc.want)
			}
		})
	}
}

// A chat only grows. An exchange with no answer is kept across a close and a
// reopen, and may be asked again: its job runs and answers it. An answered
// exchange, or one being answered, is not asked again, and nothing that is not
// an exchange of an open chat is retried or asked. A job a restart stranded is
// run again when the chat is opened, however lately it was claimed, and what
// was asked after it goes in the same run.
func TestChatSession_TheListOnlyGrows(t *testing.T) {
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
	id, err := es.AppendExchange(uuid, []domain.SieveBlock{prose("Will this fail?")})
	if err != nil {
		t.Fatalf("AppendExchange: %v", err)
	}
	es.WaitForJobs()
	es.Close(uuid)
	if err := es.RetryBlockJob(uuid, id); !errors.Is(err, ErrNotOpen) {
		t.Errorf("a retry in a closed chat: %v, want ErrNotOpen", err)
	}
	if _, err := es.AppendExchange(uuid, []domain.SieveBlock{prose("Closed?")}); !errors.Is(err, ErrNotOpen) {
		t.Errorf("an ask in a closed chat: %v, want ErrNotOpen", err)
	}

	if err := es.Open(uuid); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	blocks, _ := es.Blocks(uuid)
	if len(blocks) != 1 || blocks[0].ID != id || blocks[0].Status() != block.BlockStatusError || len(answerTexts(blocks[0])) != 0 {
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
	if err := es.sessionFor(uuid).admitRetry(blocks[0].Elements(block.AnswerAttr)[0].ID); err != nil {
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
	stranded.Attrs["status"] = block.BlockStatusDispatched
	stranded.Attrs[block.DispatchedAtAttr] = time.Now().UTC().Format(time.RFC3339)
	after := answeredExchange("Asked after?", "")
	after.SetElements(block.AnswerAttr, nil)
	after.Attrs["status"] = block.BlockStatusPending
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
	if got := stored.Exchanges(); len(got) != 3 || got[1].Status() != block.BlockStatusFolded || got[2].Status() != block.BlockStatusComplete || fmt.Sprint(answerTexts(got[2])) != fmt.Sprint([]string{"An answer."}) {
		t.Errorf("the stranded exchange and the one after it were not run again on open as one: %+v", got)
	}
}

// A chat answers one run at a time. What is asked while an answer runs waits,
// and when it settles everything waiting goes as one run, answered under the
// last question: the earlier ones settle FOLDED, pointing at it, and the client
// is told so; the run's QUESTION holds them all with the settled turn in its
// THREAD. It is the same when the chat is closed before the answer settles: the
// settle opens the chat, runs the batch and closes it again. A chat reopened
// before the answer settles does not run that answer again: it is still running.
// Exchanges left waiting on disk go the same way when the chat is next opened.
func TestChatSession_AsksWhileAnsweringGoAsOneRun(t *testing.T) {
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
			es.SetLifecycleListener(&mockLifecycleListener{onUpdated: func(_, id string, attrs map[string]interface{}) {
				mu.Lock()
				defer mu.Unlock()
				told = append(told, id+" "+fmt.Sprint(attrs["status"]))
			}})
			if err := es.Open(uuid); err != nil {
				t.Fatalf("Open: %v", err)
			}
			var ids []string
			for _, q := range []string{"Name three rivers.", "Which is longest?", "And which is shortest?"} {
				id, err := es.AppendExchange(uuid, []domain.SieveBlock{prose(q)})
				if err != nil {
					t.Fatalf("AppendExchange: %v", err)
				}
				ids = append(ids, id)
			}
			if blocks, _ := es.Blocks(uuid); blocks[1].Status() != block.BlockStatusPending || blocks[2].Status() != block.BlockStatusPending {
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
			if open := es.sessionFor(uuid) != nil; open == closes {
				t.Errorf("the chat is open: %v, want %v", open, !closes)
			}
			if !closes {
				mu.Lock()
				if !slices.Contains(told, ids[1]+" "+block.BlockStatusFolded) {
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
			if s := blocks[1].Status(); s != block.BlockStatusFolded || blocks[1].StringAttr(block.AnsweredByAttr) != domain.NewLeafAddress(uuid, ids[2]).String() || len(answerTexts(blocks[1])) != 0 {
				t.Errorf("the folded exchange is %s answeredBy %q, want FOLDED under %s with no answer", s, blocks[1].StringAttr(block.AnsweredByAttr), ids[2])
			}
			if blocks[2].Status() != block.BlockStatusComplete || fmt.Sprint(answerTexts(blocks[2])) != fmt.Sprint([]string{"The Shannon, and the Boyne."}) {
				t.Errorf("the last exchange is %+v, want the one answer", blocks[2].Attrs)
			}

			waiting := []domain.SieveBlock{answeredExchange("Name three mountains.", ""), answeredExchange("Which is highest?", "")}
			for _, w := range waiting {
				w.SetElements(block.AnswerAttr, nil)
				w.Attrs["status"] = block.BlockStatusPending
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
			if got[3].Status() != block.BlockStatusFolded || got[4].Status() != block.BlockStatusComplete {
				t.Errorf("after the reopen the waiting exchanges are %s, %s, want FOLDED, COMPLETE", got[3].Status(), got[4].Status())
			}
		})
	}
}

// Each session kind states what its container is; a session holding one block
// holds text when its kind bears text or holds children, asked of the kind.
func TestSessions_StateTheirTraits(t *testing.T) {
	resetRegistry()
	block.RegisterProcessor(processors.NewAIBlockProcessor(block.BlockServices{}))
	t.Cleanup(resetRegistry)
	readOnly := func(holds bool) domain.ContainerTraits {
		return domain.ContainerTraits{HoldsText: holds, ReadOnly: true}
	}
	for _, tc := range []struct {
		name    string
		session session
		want    domain.ContainerTraits
	}{
		{"a document", documentSession{}, domain.ContainerTraits{HoldsText: true}},
		{"a chat", chatSession{}, readOnly(true)},
		{"a block of a text-bearing kind", &nodeSession{blk: domain.SieveBlock{Kind: block.KindProse}}, readOnly(true)},
		{"a block of a parent kind", &nodeSession{blk: domain.SieveBlock{Kind: block.KindAIBlock}}, readOnly(true)},
		{"a block of any other kind", &nodeSession{blk: domain.SieveBlock{Kind: "no-such-kind"}}, readOnly(false)},
		{"a notebook", notebookSession{}, readOnly(true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.session.traits(); got != tc.want {
				t.Errorf("traits = %+v, want %+v", got, tc.want)
			}
		})
	}
}
