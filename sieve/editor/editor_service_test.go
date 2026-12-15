package editor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sieve/ident"
	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// Concurrent flushes of the SAME document must not race on the shared store buffer.
// flushShadow does Load -> SetBody -> Save; the store hands back a shared storable
// per uuid, so two overlapping flushes (background job / debounce / close) collide.
// Serialized by ShadowDocument.WithFlushLock. The assertion is the -race detector:
// red under `go test -race` before the fix, clean after.
func TestEditorService_ConcurrentFlush_NoRace(t *testing.T) {
	reg := newTestRegistry(processors.NewCodeBlockProcessor(block.BlockServices{}))
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("# Doc\n\n```code\nid: co-1\nsource: x = 1\nstatus: COMPLETE\n```"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer es.Close(uuid)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				_ = es.Flush(uuid)
			}
		}()
	}
	wg.Wait()
}

// A create-block op states its position as an ANCHOR — the block the new one
// follows — and this document resolves it. Every create rides this one path
// (toolbar, AI, paste, the lens's own observer), so these are the only five
// statements a position can make.
func TestHandleBlockOp_createResolvesTheAnchor(t *testing.T) {
	reg := newTestRegistry()
	// Real uuids (#75): the seeds are named after a load, and NewShadow upgrades
	// any non-uuid handle it parses.
	const (
		firstID = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a21"
		lastID  = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a22"
		goneID  = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a99"
	)
	for _, tc := range []struct {
		name   string
		anchor block.Anchor
		want   int // the position the created block takes among the three
	}{
		{"after the first block", block.Anchor{AfterBlockID: firstID}, 1},
		{"after the last block", block.Anchor{AfterBlockID: lastID}, 2},
		{"after a block the document no longer holds — appends", block.Anchor{AfterBlockID: goneID}, 2},
		{"at the front", block.Anchor{AtFront: true}, 0},
		{"no anchor at all — appends", block.Anchor{}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg.Register(processors.NewCodeBlockProcessor(block.BlockServices{}))
			ds, st := newTestDocumentService(t, reg)
			es := newTestEditor(t, reg, ds, st, 0)

			doc := newBuffer(t, ds)
			doc.SetBody([]byte("```code\nid: " + firstID + "\nsource: a\nstatus: COMPLETE\n```\n\n```code\nid: " + lastID + "\nsource: b\nstatus: COMPLETE\n```"))
			doc, _ = ds.Save(doc)
			uuid := doc.UUID()
			if err := es.Open(uuid); err != nil {
				t.Fatalf("Open: %v", err)
			}
			// The code-block create dispatches an async job; wait for it to finish before
			// the test returns, else its buffer write races t.TempDir's RemoveAll cleanup
			// ("directory not empty"). Matches the sibling CreateBlock/HandlePaste tests.
			defer waitJobs(t, es, uuid)

			changes, err := es.ApplyOp(uuid, block.BlockOp{
				Type:   "create-block",
				Kind:   "code",
				Attrs:  map[string]interface{}{"source": "new"},
				Anchor: tc.anchor,
			})
			if err != nil || len(changes) != 1 {
				t.Fatalf("HandleBlockOp create: %+v, %v", changes, err)
			}

			blocks, ok := es.FrontendBlocks(uuid)
			if !ok || len(blocks) != 3 {
				t.Fatalf("expected 3 blocks, got %d (ok=%v)", len(blocks), ok)
			}
			var order []string
			for _, b := range blocks {
				order = append(order, b.ID)
			}
			created := order[tc.want]
			if created == firstID || created == lastID {
				t.Fatalf("new block did not land at %d: %v", tc.want, order)
			}
			// The seeds keep their relative order whatever the new block did.
			var kept []string
			for _, id := range order {
				if id != created {
					kept = append(kept, id)
				}
			}
			if kept[0] != firstID || kept[1] != lastID {
				t.Fatalf("the blocks already here moved: %v", order)
			}
			// The client places the server's node at the index the change names, so it
			// must be where the block actually is — an append included.
			if got := changes[0]; got.Block.ID != created || got.Index != tc.want {
				t.Fatalf("the change said (%s, %d), block landed at (%s, %d)", got.Block.ID, got.Index, created, tc.want)
			}
		})
	}
}

func TestEditorService_FlushWritesToDisk(t *testing.T) {
	reg := newTestRegistry(&testRunJobProcessor{FencedDeserializer: block.FencedDeserializer{Kind: "ai-block"}})
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, time.Second)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("# Hello\n\n```ai-block\nid: ab-1234\nresponse: original\nstatus: COMPLETE\n```"))
	doc, err := ds.Save(doc)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	uuid := doc.UUID()

	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	es.UpdateMarkdown(uuid, "# Hello\n\n```ai-block\nid: ab-1234\nresponse: original\nstatus: COMPLETE\n```")
	es.UpdateBlock(uuid, domain.SieveBlock{
		Kind: "ai-block",
		ID:   "ab-1234",
		Attrs: map[string]interface{}{
			"id":       "ab-1234",
			"response": "updated by user",
			"status":   "COMPLETE",
		},
	})

	if err := es.Flush(uuid); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	reloaded, err := ds.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("LoadByUUID: %v", err)
	}
	if !strings.Contains(string(reloaded.Body()), "updated by user") {
		t.Errorf("expected flushed content to contain updated response, got:\n%s", reloaded.Body())
	}
}

func TestEditorService_EnterMarkdownEmbedsBlocks(t *testing.T) {
	reg := newTestRegistry(processors.NewCodeBlockProcessor(block.BlockServices{}))
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, time.Second)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("# Doc\n\n```code\nid: cb-0001\nsource: old\nstatus: COMPLETE\n```"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()

	_ = es.Open(uuid)
	es.UpdateMarkdown(uuid, "# Doc\n\n```code\nid: cb-0001\nsource: old\nstatus: COMPLETE\n```")
	es.UpdateBlock(uuid, domain.SieveBlock{
		Kind: "code",
		ID:   "cb-0001",
		Attrs: map[string]interface{}{
			"id":     "cb-0001",
			"source": "updated source",
			"status": "COMPLETE",
		},
	})

	seed, _ := es.EnterMarkdown(uuid)
	if !strings.Contains(seed, "updated source") {
		t.Errorf("expected EnterMarkdown seed to include updated block, got:\n%s", seed)
	}

	// After entering markdown mode, Flush should save verbatim — not re-apply stale Blocks
	es.UpdateMarkdown(uuid, seed)
	if err := es.Flush(uuid); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	reloaded, _ := ds.LoadByUUID(uuid)
	if !strings.Contains(string(reloaded.Body()), "updated source") {
		t.Errorf("expected disk to contain updated source after markdown-mode flush")
	}
}

func TestEditorService_CloseFlushesAndRemovesShadow(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, time.Second)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("# Hello\n\nSome prose."))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()

	_ = es.Open(uuid)
	es.UpdateMarkdown(uuid, "# Hello\n\nEdited prose.")

	es.Close(uuid)

	// Shadow must be gone after Close.
	stillOpen := es.sessionFor(uuid) != nil
	if stillOpen {
		t.Error("expected shadow to be removed after Close")
	}

	// Content must be on disk.
	reloaded, err := ds.LoadByUUID(uuid)
	if err != nil {
		t.Fatalf("LoadByUUID: %v", err)
	}
	if !strings.Contains(string(reloaded.Body()), "Edited prose.") {
		t.Errorf("expected Close to flush content, got:\n%s", reloaded.Body())
	}
}

// NewContainer makes, through the service that owns the kind, a buffer or a chat, untitled, and
// opens neither; a note its service refuses to make (services.ErrNotMadeHere), a kind no service
// owns is ErrNoService, and nothing is made.
func TestEditorService_NewContainerMakesWhatThePageCanMake(t *testing.T) {
	reg := newTestRegistry()
	chats, notebooks, ds, st := newTestChats(t, reg)
	es := newTestEditorOver(st, reg, ds, chats, notebooks, 0)
	for _, tc := range []struct {
		kind   domain.ContainerKind
		called string
		err    error
	}{
		{domain.KindBuffer, "Untitled 1", nil},
		{domain.ChatKind, "Untitled chat", nil},
		{domain.KindNote, "", services.ErrNotMadeHere},
		{domain.TabKindPrompt, "", ErrNoService},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			made, err := es.NewContainer(tc.kind)
			if tc.err != nil {
				if !errors.Is(err, tc.err) || made != nil {
					t.Fatalf("NewContainer = %v, %v; want nothing and %v", made, err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("NewContainer: %v", err)
			}
			if made.Kind() != tc.kind || made.Name() != tc.called {
				t.Errorf("made a %s called %q, want a %s called %q", made.Kind(), made.Name(), tc.kind, tc.called)
			}
			if stored, err := es.stored(made.UUID()); err != nil || stored.Kind() != tc.kind {
				t.Errorf("stored as %v, %v", stored, err)
			}
			if es.sessionFor(made.UUID()) != nil {
				t.Error("the new container was opened")
			}
		})
	}
	listed, err := chats.List()
	if err != nil || len(listed) != 1 {
		t.Errorf("%d chats stored (%v), want the one made", len(listed), err)
	}
}

// namerAsked is a ContainerNamer that records each container it is asked to name, refusing each
// with err.
type namerAsked struct {
	named []string
	err   error
}

func (n *namerAsked) NameNow(_ context.Context, uuid string) error {
	n.named = append(n.named, uuid)
	return n.err
}

func (n *namerAsked) Refusal(err error) string { return "Refused: " + err.Error() }

// Rename renames a container of each kind through the service that owns its kind and gives its tab
// the name it is called by now. What the service refuses (a blank document name, a diary's name)
// and a uuid naming no container rename no tab.
func TestEditorService_RenameRenamesTheContainerAndItsTab(t *testing.T) {
	reg := newTestRegistry()
	chats, notebooks, ds, st := newTestChats(t, reg)
	es := newTestEditorOver(st, reg, ds, chats, notebooks, 0)
	state, err := services.NewStateService(st, "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	es.state = state
	chat := newChat(t, chats)
	chat.SetExchanges([]domain.SieveBlock{answeredExchange("What errors can a parser raise?", "Three kinds.")})
	if _, err := chats.Save(chat); err != nil {
		t.Fatal(err)
	}
	buffer := newBuffer(t, ds)
	nb := notebooks.add(t, func(string) map[string]string { return domain.NotebookFacts{Title: "Ideas"}.Meta() })
	for _, tc := range []struct {
		name, uuid, to string
		err            error
		called         string
	}{
		{"a chat named by hand", chat.UUID(), "  Mine  ", nil, "Mine"},
		{"a chat named blank", chat.UUID(), "", nil, "What errors can a parser raise?"},
		{"a buffer named by hand", buffer.UUID(), "Plans", nil, "Plans"},
		{"a buffer named blank", buffer.UUID(), " ", services.ErrBlankDocumentName, ""},
		{"a notebook named by hand", nb, "Mine", nil, "Mine"},
		{"nothing", ident.New(), "x", domain.ErrNotContainer, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := state.UpdateSession(func(session *domain.Session) {
				session.Tabs = []domain.Tab{{ID: tc.uuid, DisplayName: "Before"}}
			}); err != nil {
				t.Fatal(err)
			}
			renamed, err := es.Rename(tc.uuid, tc.to)
			if !errors.Is(err, tc.err) || (tc.err == nil && err != nil) {
				t.Fatalf("Rename: %v, want %v", err, tc.err)
			}
			wantTab := "Before"
			if tc.err == nil {
				wantTab = tc.called
				if renamed.UUID() != tc.uuid || renamed.Name() != tc.called {
					t.Errorf("renamed %s to %q, want %s called %q", renamed.UUID(), renamed.Name(), tc.uuid, tc.called)
				}
			}
			if tab := state.LoadSession().Tabs[0]; tab.DisplayName != wantTab {
				t.Errorf("the tab is called %q, want %q", tab.DisplayName, wantTab)
			}
		})
	}
}

// SetUserIntent declares an intent for a document through its service, and clears it with "";
// a container that is not a document and a uuid naming no container are refused, storing nothing.
func TestEditorService_SetUserIntentIsADocumentsAlone(t *testing.T) {
	reg := newTestRegistry()
	chats, notebooks, ds, st := newTestChats(t, reg)
	es := newTestEditorOver(st, reg, ds, chats, notebooks, 0)
	chat := newChat(t, chats)
	buffer := newBuffer(t, ds)
	for _, tc := range []struct {
		name, uuid, intent string
		err                error
	}{
		{"a document kept", buffer.UUID(), "keep", nil},
		{"a document cleared", buffer.UUID(), "", nil},
		{"a chat", chat.UUID(), "trash", domain.ErrNotADocument},
		{"nothing", ident.New(), "keep", domain.ErrNotContainer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			marked, err := es.SetUserIntent(tc.uuid, tc.intent)
			if !errors.Is(err, tc.err) || (tc.err == nil && err != nil) {
				t.Fatalf("SetUserIntent: %v, want %v", err, tc.err)
			}
			if tc.err != nil {
				return
			}
			stored, err := ds.LoadByUUID(tc.uuid)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			if intent := stored.Meta().UserIntent(); intent != nil {
				got = *intent
			}
			if marked.UUID() != tc.uuid || got != tc.intent {
				t.Errorf("marked %s, stored intent %q; want %s with %q", marked.UUID(), got, tc.uuid, tc.intent)
			}
		})
	}
}

// containerWrites is the ContainerEvents a test hears container writes on, as "state" for content
// saved and "deleted" for a container deleted, in order.
type containerWrites struct {
	mu    sync.Mutex
	lines []string
}

func (w *containerWrites) ContainerUpdated(u ContainerUpdated) {
	if u.Change == domain.ChangeState {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.lines = append(w.lines, "state")
	}
}

func (w *containerWrites) ContainerDeleted(string, domain.ContainerKind) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lines = append(w.lines, "deleted")
}

// toldUpdates is the ContainerEvents a test hears every update and deletion on, one line each in
// order: the change, with " created" on the update that made the container and, when peek is set,
// what peek read of the editor as the update was told; "deleted {kind}".
type toldUpdates struct {
	peek  func(uuid string) string
	mu    sync.Mutex
	lines []string
}

func (u *toldUpdates) add(line string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.lines = append(u.lines, line)
}

func (u *toldUpdates) ContainerUpdated(update ContainerUpdated) {
	line := string(update.Change)
	if update.Created {
		line += " created"
	}
	if u.peek != nil {
		line += " " + u.peek(update.Container.UUID)
	}
	u.add(line)
}

func (u *toldUpdates) ContainerDeleted(_ string, kind domain.ContainerKind) {
	u.add("deleted " + string(kind))
}

// EditorService tells its ContainerEvents each call a container's service tells it, once the
// session holding the container open has taken the write in: a notebook's session adopts the
// notebook as stored before its content or its .meta is told. A content write is told as content
// only when no session holds the container or its session took something from it, so a write an
// open session already holds, an open document's or chat's included, is told by its save alone.
func TestEditorService_TellsEachLifecycleCallOnceTheSessionHasTheWrite(t *testing.T) {
	type rig struct {
		es       *editorService
		notebook string
		notes    *fakeNotebooks
	}
	buffer := func(t *testing.T, r rig) string { return newBuffer(t, r.es.documents).UUID() }
	ideas := func(t *testing.T, r rig) string { return r.notebook }
	opened := func(made func(*testing.T, rig) string) func(*testing.T, rig) string {
		return func(t *testing.T, r rig) string {
			t.Helper()
			uuid := made(t, r)
			if err := r.es.Open(uuid); err != nil {
				t.Fatal(err)
			}
			return uuid
		}
	}
	diskWrite := func(t *testing.T, r rig, uuid string) {
		t.Helper()
		doc, err := r.es.documents.LoadByUUID(uuid)
		if err != nil {
			t.Fatal(err)
		}
		r.es.documents.StoreChanged(store.Change{UUID: uuid, Part: store.ChangedContent}, doc)
	}
	pageAdded := func(t *testing.T, r rig, uuid string) {
		t.Helper()
		editNotebook(t, r.notes, uuid, func(_ map[string]string, pages []domain.SieveBlock) []domain.SieveBlock {
			return append(pages, notebookPage(ident.New(), nil))
		})
	}
	pagesHeld := func(r rig) func(uuid string) string {
		return func(uuid string) string {
			held, err := r.es.Blocks(uuid)
			if err != nil {
				return err.Error()
			}
			return fmt.Sprint(len(held), " pages")
		}
	}
	for _, tc := range []struct {
		name  string
		made  func(*testing.T, rig) string
		write func(*testing.T, rig, string)
		peek  func(rig) func(uuid string) string
		want  []string
	}{
		{"a buffer made", nil, func(t *testing.T, r rig, _ string) { newBuffer(t, r.es.documents) }, nil, []string{"meta created"}},
		{"a buffer renamed", buffer, func(t *testing.T, r rig, uuid string) {
			if _, err := r.es.documents.Rename(uuid, "Plans"); err != nil {
				t.Fatal(err)
			}
		}, nil, []string{"meta"}},
		{"a buffer filed", buffer, func(t *testing.T, r rig, uuid string) {
			if _, err := r.es.documents.File(uuid); err != nil {
				t.Fatal(err)
			}
		}, nil, []string{"location"}},
		{"a buffer deleted", buffer, func(t *testing.T, r rig, uuid string) {
			if err := r.es.documents.Delete(uuid); err != nil {
				t.Fatal(err)
			}
		}, nil, []string{"deleted buffer"}},
		{"a chat made", nil, func(t *testing.T, r rig, _ string) {
			if _, err := r.es.chats.New(domain.ChatKind); err != nil {
				t.Fatal(err)
			}
		}, nil, []string{"meta created"}},
		{"a closed document written on disk", buffer, diskWrite, nil, []string{"content", "state"}},
		{"an open document written on disk", opened(buffer), diskWrite, nil, []string{"state"}},
		{"a closed notebook's pages written", ideas, pageAdded, nil, []string{"content", "state"}},
		{"an open notebook's pages written", opened(ideas), pageAdded, pagesHeld, []string{"content 3 pages", "state 3 pages"}},
		{"an open notebook's write told again", opened(ideas), func(t *testing.T, r rig, uuid string) {
			pageAdded(t, r, uuid)
			r.es.ContentChanged(loadNotebook(t, r.notes, uuid))
		}, nil, []string{"content", "state"}},
		{"an open notebook's facts written", opened(ideas), func(t *testing.T, r rig, uuid string) {
			if _, err := r.notes.Update(uuid, func(nb *domain.Notebook) { nb.SetSyncedSeq(2) }); err != nil {
				t.Fatal(err)
			}
		}, func(r rig) func(uuid string) string {
			return func(uuid string) string {
				return fmt.Sprint("seq=", domain.NotebookMeta(r.es.ContainerMeta(uuid)).SyncedSeq())
			}
		}, []string{"meta seq=2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es, notes, uuid, _ := newNotebookEditor(t)
			r := rig{es: es, notebook: uuid, notes: notes}
			made := ""
			if tc.made != nil {
				made = tc.made(t, r)
			}
			told := &toldUpdates{}
			if tc.peek != nil {
				told.peek = tc.peek(r)
			}
			es.SetContainerEvents(told)
			tc.write(t, r, made)
			if !slices.Equal(told.lines, tc.want) {
				t.Errorf("told %q, want %q", told.lines, tc.want)
			}
		})
	}
}

// Delete removes a container through the service that owns its kind and then ends the session
// holding it open, writing nothing: a debounced save that was owed never writes the container back.
// A delete the service refuses, and a uuid naming no container, end nothing.
func TestEditorService_DeleteEndsTheSessionOnlyOnceTheContainerIsGone(t *testing.T) {
	reg := newTestRegistry()
	synctest.Test(t, func(t *testing.T) {
		chats, notebooks, ds, st := newTestChats(t, reg)
		es := newTestEditorOver(st, reg, ds, chats, notebooks, time.Second)
		writes := &containerWrites{}
		es.SetContainerEvents(writes)
		uuid := newBuffer(t, ds).UUID()
		if err := es.Open(uuid); err != nil {
			t.Fatal(err)
		}
		if err := es.UpdateMarkdown(uuid, "# Edited\n"); err != nil {
			t.Fatal(err)
		}
		if err := es.Delete(ident.New()); !errors.Is(err, domain.ErrNotContainer) || es.sessionFor(uuid) == nil {
			t.Fatalf("Delete of nothing: %v, and the open session ended: %v", err, es.sessionFor(uuid) == nil)
		}
		nb := notebooks.add(t, func(string) map[string]string { return domain.NotebookFacts{Title: "Ideas"}.Meta() })
		if err := es.Open(nb); err != nil {
			t.Fatal(err)
		}
		stillOffered := errors.New("still offered")
		notebooks.refuse = stillOffered
		if err := es.Delete(nb); !errors.Is(err, stillOffered) || es.sessionFor(nb) == nil {
			t.Fatalf("a refused Delete: %v, and its open session ended: %v", err, es.sessionFor(nb) == nil)
		}
		notebooks.refuse = nil
		for _, gone := range []string{nb, uuid} {
			if err := es.Delete(gone); err != nil {
				t.Fatalf("Delete: %v", err)
			}
			if es.sessionFor(gone) != nil {
				t.Error("the session outlived its container")
			}
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if _, err := ds.LoadByUUID(uuid); !errors.Is(err, domain.ErrNotContainer) {
			t.Errorf("after Delete the document loads: %v", err)
		}
		if !slices.Equal(writes.lines, []string{"deleted"}) {
			t.Errorf("heard %v, want the deletion alone", writes.lines)
		}
	})
}

// NameNow names a container of any kind on demand: a document by the editor's own metadata job,
// any other kind by the namer registered for it. Each refusal says itself in words, Refusal's, and
// wraps why: no container, a kind nothing names, or what the kind's namer refused with.
func TestEditorService_NameNowAsksWhoeverNamesTheKind(t *testing.T) {
	reg := newTestRegistry()
	synctest.Test(t, func(t *testing.T) {
		chats, notebooks, ds, st := newTestChats(t, reg)
		es := newTestEditorOver(st, reg, ds, chats, notebooks, 0)
		es.SetEngine(newTestEngine(t, nil, 1, services.NewJobTracker(nil)))
		filer := &recordingFiler{seen: map[string]int{}, release: make(chan struct{})}
		close(filer.release)
		es.ai = filer
		namer := &namerAsked{}
		es.SetNamer(domain.ChatKind, namer)
		chat, err := chats.New(domain.ChatKind)
		if err != nil {
			t.Fatal(err)
		}
		buffer, err := ds.New(domain.KindBuffer)
		if err != nil {
			t.Fatal(err)
		}
		nb := notebooks.add(t, func(string) map[string]string { return domain.NotebookFacts{Title: "Ideas"}.Meta() })
		refusedByNamer := errors.New("no answer yet")
		for _, tc := range []struct {
			name, uuid string
			namerErr   error
			err        error
			says       string
		}{
			{"a chat", chat.UUID(), nil, nil, ""},
			{"a chat its namer refuses", chat.UUID(), refusedByNamer, refusedByNamer, "Refused: no answer yet"},
			{"a buffer", buffer.UUID(), nil, nil, ""},
			{"a notebook nothing names", nb, nil, ErrNoNamer, "Nothing names a digital-note now."},
			{"nothing", ident.New(), nil, domain.ErrNotContainer, "This is not something Sieve can name."},
		} {
			namer.err = tc.namerErr
			err := es.NameNow(context.Background(), tc.uuid)
			if !errors.Is(err, tc.err) || (tc.err == nil && err != nil) {
				t.Errorf("%s: NameNow = %v, want %v", tc.name, err, tc.err)
				continue
			}
			if err != nil && (err.Error() != tc.says || es.Refusal(err) != tc.says) {
				t.Errorf("%s: says %q and Refusal %q, want %q", tc.name, err.Error(), es.Refusal(err), tc.says)
			}
		}
		synctest.Wait()
		if !slices.Equal(namer.named, []string{chat.UUID(), chat.UUID()}) {
			t.Errorf("the chats' namer was asked of %v", namer.named)
		}
		filer.mu.Lock()
		defer filer.mu.Unlock()
		if len(filer.seen) != 1 || filer.seen[buffer.UUID()] != 1 {
			t.Errorf("the metadata job ran for %v, want the buffer once", filer.seen)
		}
	})
}

// As a domain.Lifecycle the editor starts nothing, and Stop writes every open document's shadow
// before it returns, with its autosave not yet due.
func TestEditorService_StopWritesEveryOpenShadow(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, time.Hour)
	if err := es.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}

	var uuids []string
	for _, body := range []string{"doc one body", "doc two body"} {
		doc := newBuffer(t, ds)
		doc.SetBody([]byte("original"))
		doc, _ = ds.Save(doc)
		uuids = append(uuids, doc.UUID())
		_ = es.Open(doc.UUID())
		es.UpdateMarkdown(doc.UUID(), body)
	}

	es.Stop()

	for i, uuid := range uuids {
		reloaded, err := ds.LoadByUUID(uuid)
		if err != nil {
			t.Fatalf("doc %d LoadByUUID: %v", i, err)
		}
		if strings.Contains(string(reloaded.Body()), "original") {
			t.Errorf("doc %d: expected Stop to overwrite original, got:\n%s", i, reloaded.Body())
		}
	}
}

func TestEditorService_UpdateMarkdown_NoShadowIsNoop(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, time.Second)
	// No Open — shadow doesn't exist; should not panic.
	es.UpdateMarkdown("nonexistent-uuid", "some content")
}

func TestEditorService_UpdateBlock_NoShadowIsNoop(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, time.Second)
	es.UpdateBlock("nonexistent-uuid", domain.SieveBlock{Kind: "ai-block", ID: "ab-0001", Attrs: map[string]interface{}{"id": "ab-0001"}})
}

func TestEditorService_EnterMarkdown_NoShadowReturnsEmpty(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, time.Second)
	result, _ := es.EnterMarkdown("nonexistent-uuid")
	if result != "" {
		t.Errorf("expected empty string for missing shadow, got %q", result)
	}
}

func TestEditorService_EnterWysiwyg_NoShadowIsNoop(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, time.Second)
	es.EnterWysiwyg("nonexistent-uuid") // must not panic
}

// savedFact is one container told as saved: its saved state changed.
type savedFact struct {
	uuid string
}

// recordingSaves is the ContainerEvents a test registers on the editor: it
// hands each save (domain.ChangeState)
// to whoever is waiting, keeps every container heard changed in its .meta or its
// location in order, and keeps, for each container heard edited
// (domain.ChangeContent), what owesSave answered of it each time. Its channel is
// buffered and a save past what it holds is dropped, because a save fires from
// the debounce timer's own goroutine and must never block on a reader. It is
// also a ChatAnsweredListener. nameOf, when set, is what a container is called
// as stored when it is heard of; owesSave, when set, is asked whether a
// container heard edited owes a save, and false is kept when it is not set.
type recordingSaves struct {
	facts chan savedFact
	// naming is whether an update of a change other than content or state is
	// recorded with the container's name.
	naming   bool
	mu       sync.Mutex
	named    []string
	edited   map[string][]bool
	answered []string
}

func newRecordingSaves() *recordingSaves {
	return &recordingSaves{facts: make(chan savedFact, 32), edited: map[string][]bool{}}
}

// withNames is r, recording each update it hears of another change with the
// container's name.
func (r *recordingSaves) withNames() *recordingSaves {
	r.naming = true
	return r
}

// ContainerUpdated hands on a save, records whether an edit said a save was
// owed, and records any other change as "uuid", or "uuid name" when naming.
func (r *recordingSaves) ContainerUpdated(u ContainerUpdated) {
	uuid := u.Container.UUID
	switch u.Change {
	case domain.ChangeState:
		select {
		case r.facts <- savedFact{uuid: uuid}:
		default:
		}
		return
	case domain.ChangeContent:
		r.mu.Lock()
		defer r.mu.Unlock()
		r.edited[uuid] = append(r.edited[uuid], u.Edited)
		return
	}
	line := uuid
	if r.naming {
		line += " " + u.Container.Name
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.named = append(r.named, line)
}

// edits is whether a save was owed uuid each time it has been heard edited,
// in order.
func (r *recordingSaves) edits(uuid string) []bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.edited[uuid])
}

func (r *recordingSaves) ContainerDeleted(string, domain.ContainerKind) {}

func (r *recordingSaves) ChatAnswered(uuid string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answered = append(r.answered, uuid)
}

// answers is what ChatAnswered has heard so far, in order.
func (r *recordingSaves) answers() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.answered...)
}

// namings is every container heard updated so far, as "uuid name" in order.
func (r *recordingSaves) namings() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.named...)
}

// await returns the next announcement, or fails the test.
func (r *recordingSaves) await(t *testing.T, within time.Duration) savedFact {
	t.Helper()
	select {
	case fact := <-r.facts:
		return fact
	case <-time.After(within):
		t.Fatalf("no save announced within %s", within)
		return savedFact{}
	}
}

func TestEditorService_AnnouncesTheSaveAfterDebounce(t *testing.T) {
	reg := newTestRegistry()
	synctest.Test(t, func(t *testing.T) {
		ds, st := newTestDocumentService(t, reg)
		es := newTestEditor(t, reg, ds, st, block.DefaultAutosaveDebounce)

		doc := newBuffer(t, ds)
		doc.SetBody([]byte("original"))
		doc, _ = ds.Save(doc)
		uuid := doc.UUID()
		// Opening writes the document as the shadow serialises it: what is heard
		// from here is what follows the open.
		_ = es.Open(uuid)
		saves := newRecordingSaves()
		es.SetContainerEvents(saves)

		es.UpdateMarkdown(uuid, "updated content")

		got := saves.await(t, 2*block.DefaultAutosaveDebounce)
		if got.uuid != uuid {
			t.Errorf("announced uuid = %q, want %q", got.uuid, uuid)
		}

		reloaded, _ := ds.LoadByUUID(uuid)
		if !strings.Contains(string(reloaded.Body()), "updated content") {
			t.Errorf("expected debounce to save content, got:\n%s", reloaded.Body())
		}
	})
}

// A save that never reached disk announces NOTHING: the absence is the signal,
// because a client told "saved" over a refused write would clear a dirty flag
// for content that is not there. The data-loss guard (empty content over a
// non-empty document) is the refusal that is easiest to provoke.
func TestEditorService_ARefusedSaveAnnouncesNothing(t *testing.T) {
	reg := newTestRegistry()
	synctest.Test(t, func(t *testing.T) {
		ds, st := newTestDocumentService(t, reg)
		es := newTestEditor(t, reg, ds, st, time.Hour)

		doc := newBuffer(t, ds)
		doc.SetBody([]byte("content worth keeping"))
		doc, _ = ds.Save(doc)
		uuid := doc.UUID()
		// Opening writes the document as the shadow serialises it: what is heard
		// from here is what follows the open.
		_ = es.Open(uuid)
		saves := newRecordingSaves()
		es.SetContainerEvents(saves)

		es.UpdateMarkdown(uuid, "   ")
		if err := es.Flush(uuid); err != nil {
			t.Fatalf("Flush: %v", err)
		}

		select {
		case got := <-saves.facts:
			t.Fatalf("a refused save announced %q; the document must stay dirty", got.uuid)
		case <-time.After(200 * time.Millisecond):
		}
		reloaded, _ := ds.LoadByUUID(uuid)
		if !strings.Contains(string(reloaded.Body()), "content worth keeping") {
			t.Errorf("the guard let the empty overwrite through: %q", reloaded.Body())
		}
	})
}

// Restore makes a version of a document its content again and serves it as Load does. The
// session open on it adopts what was restored, through the codec so marker ids survive, and its
// unsaved edits do not overwrite the restore on its next flush; restoring a document no tab
// holds leaves no session behind. A version its history does not hold, and a container that is no
// document, are refused.
func TestEditorService_RestoreServesTheRestoredVersion(t *testing.T) {
	for _, held := range []bool{true, false} {
		t.Run(fmt.Sprintf("held %t", held), func(t *testing.T) {
			reg := newTestRegistry()
			ds, st := newTestDocumentService(t, reg)
			es := newTestEditor(t, reg, ds, st, time.Hour)
			t.Cleanup(es.Stop)

			doc := newBuffer(t, ds)
			doc.SetBody([]byte("<!--s:co-1-->\nalpha\n<!--/s:co-1-->"))
			doc, _ = ds.Save(doc)
			uuid := doc.UUID()
			doc.SetBody([]byte("<!--s:co-1-->\nbeta\n<!--/s:co-1-->"))
			doc, _ = ds.Save(doc)
			alpha := -1
			for _, ref := range doc.Versions() {
				if v, err := ds.RetrieveVersion(doc, ref); err == nil && strings.Contains(string(v.Body), "alpha") {
					alpha, _ = strconv.Atoi(ref.ID)
				}
			}
			if alpha < 0 {
				t.Fatalf("no version holds alpha in %+v", doc.Versions())
			}
			if held {
				if err := es.Open(uuid); err != nil {
					t.Fatal(err)
				}
				_ = es.UpdateMarkdown(uuid, "<!--s:co-1-->\nMANGLED\n<!--/s:co-1-->")
			}

			content, err := es.Restore(uuid, alpha)
			if err != nil {
				t.Fatalf("Restore: %v", err)
			}
			if len(content.Blocks) != 1 || content.Blocks[0].ID != "co-1" || !strings.Contains(content.Body, "alpha") {
				t.Fatalf("Restore served blocks %+v, body %q; want co-1 holding alpha", content.Blocks, content.Body)
			}
			if content.Container == nil || content.Container.Version() <= doc.Version() {
				t.Errorf("Restore served the container %+v, want it stored after the restore", content.Container)
			}
			_ = es.Flush(uuid)
			if stored, _ := ds.LoadByUUID(uuid); !strings.Contains(string(stored.Body()), "alpha") {
				t.Errorf("the restore was overwritten: %q", stored.Body())
			}
			if open := es.sessionFor(uuid) != nil; open != held || es.held(uuid) != held {
				t.Errorf("after Restore: a session open %t, held %t; want both %t", open, es.held(uuid), held)
			}

			if _, err := es.Restore(uuid, alpha+99); err == nil {
				t.Error("Restore of a version never written succeeded")
			}
			if stored, _ := ds.LoadByUUID(uuid); !strings.Contains(string(stored.Body()), "alpha") {
				t.Errorf("a refused restore wrote %q", stored.Body())
			}
			chat := newChat(t, es.chats)
			if _, err := es.Restore(chat.UUID(), 1); !errors.Is(err, ErrNotDocument) {
				t.Errorf("Restore of a chat = %v, want ErrNotDocument", err)
			}
		})
	}
}

// A DIRECT save (es.Flush — the path applyJobUpdate/FlushAll use) announces the
// same fact, so the frontend clears its dirty indicator after an AI-job save, not
// only after a debounce flush. The announcement is a property of the save
// (flushShadow), not of the debounce timer.
func TestEditorService_AnnouncesTheSaveAfterDirectFlush(t *testing.T) {
	reg := newTestRegistry()
	synctest.Test(t, func(t *testing.T) {
		ds, st := newTestDocumentService(t, reg)
		// A long debounce so ONLY the direct Flush can fire the announcement here.
		es := newTestEditor(t, reg, ds, st, time.Hour)

		doc := newBuffer(t, ds)
		doc.SetBody([]byte("original"))
		doc, _ = ds.Save(doc)
		uuid := doc.UUID()
		// Opening writes the document as the shadow serialises it: what is heard
		// from here is what follows the open.
		_ = es.Open(uuid)
		saves := newRecordingSaves()
		es.SetContainerEvents(saves)

		es.UpdateMarkdown(uuid, "updated content")

		if err := es.Flush(uuid); err != nil {
			t.Fatalf("Flush failed: %v", err)
		}

		got := saves.await(t, time.Second)
		if got.uuid != uuid {
			t.Errorf("announced uuid = %q, want %q", got.uuid, uuid)
		}
	})
}

// A document owes a save exactly while it holds content the store does not,
// and says so each time that changes: when an edit makes it so, however many
// edits follow, when edits are taken back, and when a save lands. It has said
// so by the time the edit returns, and whoever hears it, asking the editor
// whether a save is owed, is answered with the edit in it. A save that is not
// written leaves it owing, and a flush of a document that owes nothing tells
// nobody.
func TestEditorService_ADocumentSaysWhenItOwesASave(t *testing.T) {
	reg := newTestRegistry()
	// stored stands in an edit for the document's body as the store holds it.
	const stored = "\x00stored"
	for _, tc := range []struct {
		name  string
		edits []string
		// wantEdited is whether the edits leave a save owed, and wantTold what
		// the editor answered of whether a save is owed each time the document
		// said that changed.
		wantEdited bool
		wantTold   []bool
		wantOwing  bool
		wantSaved  bool
	}{
		{"edits that are written", []string{"first", "second"}, true, []bool{true}, false, true},
		{"an edit taken back", []string{"first", stored}, false, []bool{true, false}, false, false},
		{"an edit whose save is refused", []string{"   "}, true, []bool{true}, true, false},
		{"no edit at all", nil, false, nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds, st := newTestDocumentService(t, reg)
			es := newTestEditor(t, reg, ds, st, time.Hour)
			doc := newBuffer(t, ds)
			doc.SetBody([]byte("original"))
			doc, _ = ds.Save(doc)
			uuid := doc.UUID()
			// Opening writes the document as the shadow serialises it, its blocks'
			// ids with it: what follows starts from what the store then holds.
			_ = es.Open(uuid)
			doc, _ = ds.LoadByUUID(uuid)
			saves := newRecordingSaves()
			es.SetContainerEvents(saves)
			if es.OwesSave(uuid) {
				t.Fatal("a document just opened owes a save")
			}

			for _, edit := range tc.edits {
				if edit == stored {
					edit = string(doc.Body())
				}
				es.UpdateMarkdown(uuid, edit)
			}
			if got := es.OwesSave(uuid); got != tc.wantEdited {
				t.Errorf("after its edits the document owes a save: %v, want %v", got, tc.wantEdited)
			}
			retold := newRecordingSaves()
			es.SetContainerEvents(retold)
			es.TellEdited()
			es.SetContainerEvents(saves)
			if got := retold.edits(uuid); slices.Equal(got, []bool{true}) != tc.wantEdited || len(got) > 1 {
				t.Errorf("TellEdited told the document edited %v, want it told so: %v", got, tc.wantEdited)
			}
			if got := saves.edits(uuid); !slices.Equal(got, tc.wantTold) {
				t.Errorf("when the edits returned, whoever heard the document change was answered %v, want %v", got, tc.wantTold)
			}

			if err := es.Flush(uuid); err != nil {
				t.Fatalf("Flush: %v", err)
			}
			if got := es.OwesSave(uuid); got != tc.wantOwing {
				t.Errorf("after the flush the document owes a save: %v, want %v", got, tc.wantOwing)
			}
			// The hash the store stamped is of the very bytes it holds: the ones
			// the shadow handed it, which is what the shadow's own hash is of.
			if flushed, err := ds.LoadByUUID(uuid); err != nil {
				t.Fatal(err)
			} else if got, want := flushed.Meta().ContentHash(), domain.HashContent(flushed.Body()); got != want {
				t.Errorf("the stored content hash is %q, the hash of the stored body %q", got, want)
			}
			wantSaves := 0
			if tc.wantSaved {
				wantSaves = 1
			}
			if got := len(saves.facts); got != wantSaves {
				t.Errorf("the flush announced %d saves, want %d", got, wantSaves)
			}
		})
	}
}

func TestEditorService_EnterWysiwygReparsesBlocks(t *testing.T) {
	reg := newTestRegistry(processors.NewCodeBlockProcessor(block.BlockServices{}))
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, time.Second)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("# Doc\n\n```code\nid: cb-0001\nsource: original\nstatus: COMPLETE\n```"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()

	_ = es.Open(uuid)
	_, _ = es.EnterMarkdown(uuid)

	// User edits block YAML directly in markdown mode
	es.UpdateMarkdown(uuid, "# Doc\n\n```code\nid: cb-0001\nsource: hand-edited\nstatus: COMPLETE\n```")

	es.EnterWysiwyg(uuid)

	es.UpdateBlock(uuid, domain.SieveBlock{
		Kind: "code",
		ID:   "cb-0001",
		Attrs: map[string]interface{}{
			"language": "go",
		},
	})

	if err := es.Flush(uuid); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	reloaded, _ := ds.LoadByUUID(uuid)
	body := string(reloaded.Body())
	if !strings.Contains(body, "hand-edited") {
		t.Errorf("expected hand-edited source to be preserved, got:\n%s", body)
	}
	if !strings.Contains(body, "language: go") {
		t.Errorf("expected UpdateBlock to have applied language, got:\n%s", body)
	}
}

func TestEditorService_CreateBlock_code(t *testing.T) {
	reg := newTestRegistry(processors.NewCodeBlockProcessor(block.BlockServices{}))

	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)

	doc := newBuffer(t, ds)
	doc.SetBody([]byte("# Hello"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	_ = es.Open(uuid)
	defer waitJobs(t, es, uuid)

	id, rawYaml, err := es.CreateBlock(uuid, "code", nil, -1)
	if err != nil {
		t.Fatalf("CreateBlock: %v", err)
	}
	if len(id) < 5 {
		t.Errorf("expected valid id, got %q", id)
	}
	// Empty-source code block has no async refine job, so it is born COMPLETE
	// (mirrors DescribeJob==nil) and is never dispatched.
	if !strings.Contains(rawYaml, "status: COMPLETE") {
		t.Errorf("expected COMPLETE in rawYaml, got:\n%s", rawYaml)
	}

	// Block must be in shadow with complete attrs
	shadow := es.shadowFor(uuid)
	blkSnap, _ := shadow.SnapshotBlock(id)
	blk := &blkSnap
	if blk == nil {
		t.Fatal("expected block in shadow")
	}
	if blk.Attrs["id"] != id {
		t.Errorf("expected id in attrs, got %v", blk.Attrs["id"])
	}
	if _, ok := blk.Attrs["source"]; !ok {
		t.Error("expected source field in attrs (zero value)")
	}
	if _, ok := blk.Attrs["language"]; !ok {
		t.Error("expected language field in attrs (zero value)")
	}
}

func TestEditorService_CreateBlock_withOverrides(t *testing.T) {
	reg := newTestRegistry(processors.NewCodeBlockProcessor(block.BlockServices{}))

	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)
	doc := newBuffer(t, ds)
	doc.SetBody([]byte("# Hello"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	_ = es.Open(uuid)
	defer waitJobs(t, es, uuid)

	id, rawYaml, err := es.CreateBlock(doc.UUID(), "code", map[string]interface{}{
		"source": "print('hello')",
		"hint":   "python",
	}, -1)
	if err != nil {
		t.Fatalf("CreateBlock: %v", err)
	}
	if !strings.Contains(rawYaml, "print") {
		t.Errorf("expected source in rawYaml, got:\n%s", rawYaml)
	}
	_ = id
}

func TestEditorService_HandlePaste_delegatesToCreateBlock(t *testing.T) {
	reg := newTestRegistry(processors.NewCodeBlockProcessor(block.BlockServices{}))

	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)
	doc := newBuffer(t, ds)
	doc.SetBody([]byte("# Hello"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	_ = es.Open(uuid)
	defer waitJobs(t, es, uuid)

	res := es.Paste(uuid, block.Anchor{}, []block.ContentEntry{{MIMEType: "text/plain", Content: "```python\nprint('hello')\n```"}}).Result
	if !res.IsBlock() {
		t.Fatalf("expected a block outcome, got %q", res.Outcome)
	}
	if res.Kind != "code" {
		t.Errorf("expected kind=code, got %q", res.Kind)
	}
	if len(res.ID) < 5 {
		t.Errorf("expected valid id, got %q", res.ID)
	}
	// rawYaml must contain the block's whole state as it stands, its job's status
	// included, not just paste-extracted values
	if !strings.Contains(res.RawYaml, "status: ") {
		t.Errorf("expected complete state in rawYaml, got:\n%s", res.RawYaml)
	}
	if !strings.Contains(res.RawYaml, "print") {
		t.Errorf("expected source in rawYaml, got:\n%s", res.RawYaml)
	}
}

// A slice is a sequence of normal pastes, one item per copied block, each claimed
// by its own kind. It is what a multi-block copy puts on the clipboard — including
// a range copied from inside an AI block's answer, where the elements ARE blocks
// (#160): the answer's prose must come back as prose and its code as code, rather
// than the whole selection reading as one code block.
func TestEditorService_HandlePasteSlice_oneBlockPerItemInOrder(t *testing.T) {
	reg := newTestRegistry(processors.NewCodeBlockProcessor(block.BlockServices{}))

	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)
	doc := newBuffer(t, ds)
	doc.SetBody([]byte(""))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer waitJobs(t, es, uuid)

	changes, err := es.PasteSlice(uuid, atFront, [][]block.ContentEntry{
		{{MIMEType: "sieve/prose", Content: `{"content":"the pool was exhausted"}`}},
		{{MIMEType: "sieve/code", Content: `{"source":"db.SetMaxOpenConns(4)","language":"go"}`}},
	})
	if err != nil {
		t.Fatalf("PasteSlice: %v", err)
	}
	if len(changes) != 2 {
		t.Fatalf("expected one block per item, got %d: %+v", len(changes), changes)
	}
	for i, c := range changes {
		if c.Kind != ChangeInserted || c.Index != i {
			t.Errorf("change %d = %s at %d, want inserted at %d", i, c.Kind, c.Index, i)
		}
	}
	created := []block.FrontendBlock{*changes[0].Block, *changes[1].Block}
	if created[0].Kind != "prose" || created[1].Kind != "code" {
		t.Errorf("expected [prose code] in the copied order, got [%s %s]", created[0].Kind, created[1].Kind)
	}
	if created[0].ID == created[1].ID {
		t.Error("each pasted item must be its own block with its own id")
	}
	if created[1].Attrs["language"] != "go" {
		t.Errorf("the code item must round-trip its own view; attrs=%v", created[1].Attrs)
	}
}

// realClipboard is a whole-block copy of a kind's block as ClipboardSlice writes
// it, in its order: text/plain, text/html, sieve/slice, the kind's link view when
// it has one, and the block's own sieve/<kind> view LAST, stamped with the
// document it was copied from.
func realClipboard(kind, container, plain, uriList string, attrs map[string]interface{}) []block.ContentEntry {
	attrs["kind"] = kind
	payload, _ := json.Marshal(attrs)
	own := block.ContentEntry{MIMEType: "sieve/" + kind, Content: string(payload), Context: map[string]interface{}{"container": container}}
	item := []block.ContentEntry{{MIMEType: "text/plain", Content: plain}}
	if uriList != "" {
		item = []block.ContentEntry{{MIMEType: "text/uri-list", Content: uriList}}
	}
	slice, _ := json.Marshal([][]block.ContentEntry{append(item, own)})
	entries := []block.ContentEntry{
		{MIMEType: "text/plain", Content: plain},
		{MIMEType: "text/html", Content: `<div data-type="sieve-` + kind + `" data-id="` + attrs["id"].(string) + `"></div>`},
		{MIMEType: "sieve/slice", Content: string(slice)},
	}
	if uriList != "" {
		entries = append(entries, block.ContentEntry{MIMEType: "text/uri-list", Content: uriList})
	}
	return append(entries, own)
}

// A whole-block copy pasted back — into its own document (C1) or another (C2) —
// is the same kind under a new id, built from its own view however far behind
// the text and link views that view rides. Each row is one kind's real clipboard.
func TestEditorService_HandlePaste_wholeBlockCopyPerKind(t *testing.T) {
	reg := newTestRegistry()
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 4, 3)))
	const (
		codeSrc = "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello\")\n}"
		logSrc  = "2026-08-27 11:04:06 WARN pool exhausted\n2026-08-27 11:04:10 ERROR giving up"
	)
	type row struct {
		name, kind, origID, plain, uriList string
		attrs                              func(src string) map[string]interface{}
		check                              func(t *testing.T, got map[string]interface{}, b domain.SieveBlock)
	}
	keeps := func(want map[string]interface{}) func(*testing.T, map[string]interface{}, domain.SieveBlock) {
		return func(t *testing.T, got map[string]interface{}, _ domain.SieveBlock) {
			for k, v := range want {
				if !reflect.DeepEqual(got[k], v) {
					t.Errorf("%s = %v, want %v", k, got[k], v)
				}
			}
		}
	}
	rows := []row{
		{name: "C1-code", kind: "code", origID: "code-src-1", plain: codeSrc,
			// A language the source does not read as, so a re-detection would show.
			attrs: func(string) map[string]interface{} {
				return map[string]interface{}{"id": "code-src-1", "status": "COMPLETE", "source": codeSrc, "language": "rust", "detectionMethod": "manual"}
			},
			check: keeps(map[string]interface{}{"source": codeSrc, "language": "rust", "detectionMethod": "manual", "status": block.BlockStatusComplete})},
		{name: "C1-diagram", kind: "diagram", origID: "diag-src-1", plain: "graph TD\n    A[start] --> B{ok?}",
			attrs: func(src string) map[string]interface{} {
				return map[string]interface{}{"id": "diag-src-1", "status": "COMPLETE", "source": "graph TD\n    A[start] --> B{ok?}",
					"diagramType": "mermaid", "mode": "render", "svgAsset": "sieve://" + src + "/diagram-diag-src-1.svg"}
			},
			check: func(t *testing.T, got map[string]interface{}, _ domain.SieveBlock) {
				if got["source"] != "graph TD\n    A[start] --> B{ok?}" || got["diagramType"] != "mermaid" || got["mode"] != "render" {
					t.Errorf("diagram content lost: %v", got)
				}
				if svg, _ := got["svgAsset"].(string); strings.Contains(svg, "diag-src-1") {
					t.Errorf("the copy must not carry the source's render, svgAsset = %q", svg)
				}
			}},
		{name: "C1-log", kind: "log", origID: "log-src-1", plain: logSrc,
			attrs: func(string) map[string]interface{} {
				return map[string]interface{}{"id": "log-src-1", "status": "COMPLETE", "source": logSrc, "language": "log", "filter": "ERROR", "hideNoise": true}
			},
			check: keeps(map[string]interface{}{"source": logSrc, "filter": "ERROR", "hideNoise": true})},
		{name: "C1-smart-image/C13", kind: "smart-image", origID: "img-src-1",
			attrs: func(src string) map[string]interface{} {
				return map[string]interface{}{"id": "img-src-1", "status": "COMPLETE", "src": "sieve://" + src + "/holiday.png",
					"title": "Holiday", "alt": "holiday.png", "summary": "A beach", "width": "4", "height": "3"}
			},
			check: keeps(map[string]interface{}{"title": "Holiday", "alt": "holiday.png", "summary": "A beach", "status": block.BlockStatusComplete})},
		{name: "C1-smart-card", kind: "smart-card", origID: "card-src-1", uriList: "https://example.com/a",
			attrs: func(string) map[string]interface{} {
				return map[string]interface{}{"id": "card-src-1", "status": "COMPLETE", "href": "https://example.com/a",
					"title": "Example", "description": "An example", "siteName": "example.com"}
			},
			// A copy re-fetches its preview, which the stub answers with no description.
			check: keeps(map[string]interface{}{"href": "https://example.com/a", "title": "Example", "status": block.BlockStatusComplete})},
		{name: "C1-reference", kind: "reference", origID: "ref-src-1", plain: "sieve://SRCDOC/plan.txt",
			attrs: func(src string) map[string]interface{} {
				return map[string]interface{}{"id": "ref-src-1", "status": "COMPLETE", "uri": "sieve://" + src + "/plan.txt",
					"cache": map[string]interface{}{"title": "plan.txt", "mime": "text/plain", "bytes": "27", "summary": "Quarterly plan"}}
			},
			check: func(t *testing.T, got map[string]interface{}, _ domain.SieveBlock) {
				face, _ := got["cache"].(map[string]interface{})
				if uri, _ := got["uri"].(string); !strings.HasSuffix(uri, ".txt") || face["summary"] != "Quarterly plan" {
					t.Errorf("reference lost its file or face: uri=%v cache=%v", got["uri"], got["cache"])
				}
			}},
		{name: "C1-web-clip", kind: "web-clip", origID: "clip-src-1", plain: "Clipped body text.", uriList: "https://example.com/article",
			attrs: func(string) map[string]interface{} {
				return map[string]interface{}{"id": "clip-src-1", "status": "COMPLETE", "source": "https://example.com/article",
					"title": "Article", "mode": "fetch", "content": "Clipped body text."}
			},
			check: keeps(map[string]interface{}{"source": "https://example.com/article", "title": "Article", "content": "Clipped body text.", "status": block.BlockStatusComplete})},
		{name: "C1-ai-block/C12", kind: "ai-block", origID: "ai-src-1",
			plain: "The pool was exhausted.\n\n```go\ndb.SetMaxOpenConns(4)\n```\n\nRaise the ceiling.",
			attrs: func(string) map[string]interface{} {
				el := func(kind, id string, attrs map[string]interface{}) map[string]interface{} {
					attrs["id"] = id
					return map[string]interface{}{"kind": kind, "attrs": attrs}
				}
				return map[string]interface{}{"id": "ai-src-1", "status": "COMPLETE", "type": "ASK", "ref": "doc",
					"question": []interface{}{el("prose", "q-1", map[string]interface{}{"content": "why does it fail?"})},
					"answer": []interface{}{
						el("prose", "a-1", map[string]interface{}{"content": "The pool was exhausted."}),
						el("code", "a-2", map[string]interface{}{"language": "go", "source": "db.SetMaxOpenConns(4)"}),
					}}
			},
			check: func(t *testing.T, got map[string]interface{}, b domain.SieveBlock) {
				if got["status"] != block.BlockStatusComplete {
					t.Errorf("the pasted answer must stay answered, status = %v", got["status"])
				}
				var kinds []string
				for _, slot := range []string{block.QuestionAttr, block.AnswerAttr} {
					for _, el := range b.Elements(slot) {
						kinds = append(kinds, el.Kind)
						if el.ID == "q-1" || el.ID == "a-1" || el.ID == "a-2" || !ident.Valid(el.ID) || el.Attrs["id"] != el.ID {
							t.Errorf("%s element kept or broke its id: ID=%q attrs[id]=%v", slot, el.ID, el.Attrs["id"])
						}
					}
				}
				if want := []string{"prose", "prose", "code"}; !reflect.DeepEqual(kinds, want) {
					t.Errorf("elements = %v, want %v", kinds, want)
				}
			}},
	}
	for _, target := range []string{"same-doc", "other-doc"} {
		for _, tc := range rows {
			t.Run(target+"/"+tc.name, func(t *testing.T) {
				es, src := newDropEditor(t, reg)
				svc := es.services
				svc.LinkPreview = fakeLinkPreview{title: "Example Domain"}
				svc.State = pasteState{}
				es.SetServices(svc)
				for _, p := range []block.BlockProcessor{
					processors.NewDiagramProcessor(svc), processors.NewSmartImageProcessor(svc),
					processors.NewSmartCardProcessor(svc), processors.NewReferenceProcessor(svc, block.NewRegistry()),
					processors.NewWebClipBlockProcessor(svc), processors.NewLogProcessor(svc),
					processors.NewCodeBlockProcessor(svc), processors.NewAIBlockProcessor(svc, reg),
				} {
					reg.Register(p)
				}
				for key, body := range map[string][]byte{
					"holiday.png": pngBuf.Bytes(), "plan.txt": []byte("Quarterly plan\nsecond line\n"),
					"diagram-diag-src-1.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`),
				} {
					if _, err := svc.Assets.Save(src, key, body); err != nil {
						t.Fatalf("seed %s: %v", key, err)
					}
				}
				into := src
				if target == "other-doc" {
					doc := newBuffer(t, es.documents)
					doc, _ = es.documents.Save(doc)
					if err := es.Open(doc.UUID()); err != nil {
						t.Fatalf("Open: %v", err)
					}
					into = doc.UUID()
					t.Cleanup(func() { waitJobs(t, es, into) })
				}

				plain := strings.ReplaceAll(tc.plain, "SRCDOC", src)
				res := es.Paste(into, atFront, realClipboard(tc.kind, src, plain, tc.uriList, tc.attrs(src))).Result
				if !res.IsBlock() || res.Kind != tc.kind {
					t.Fatalf("result = %+v, want a %s block", res, tc.kind)
				}
				es.WaitForJobs()
				b, ok := es.shadowFor(into).SnapshotBlock(res.ID)
				if !ok {
					t.Fatalf("pasted block %s not in the document", res.ID)
				}
				if b.ID == tc.origID || !ident.Valid(b.ID) || b.Attrs["id"] != b.ID {
					t.Errorf("identity: ID=%q attrs[id]=%v, want a new id on both sides", b.ID, b.Attrs["id"])
				}
				if b.Attrs["smartPaste"] == true {
					t.Error("a copied block is no smart-paste guess")
				}
				tc.check(t, b.Attrs, b)
			})
		}
	}
}

// pasteState is the settings port a paste reads: a log reads its custom parsers.
type pasteState struct{}

func (pasteState) LoadSettings() domain.Settings     { return domain.Settings{} }
func (pasteState) ActiveThemeVars() domain.ThemeVars { return domain.ThemeVars{} }

// drawnPlantuml draws every source as the same SVG.
type drawnPlantuml struct{}

func (drawnPlantuml) Render(string) ([]byte, error) {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), nil
}

// A new document made from blocks is an ordinary untitled note, named as asked, holding a copy of
// each block in order under fresh ids, element ids included, as a paste of it copied out of the
// source would: an image it holds of the source is the new document's own copy, and a PlantUML
// diagram drawn for the source is drawn again by the copy's own job, whether it is a block or an
// element of one. The source is untouched, and the new document opens, takes an edit and saves
// like any other.
func TestEditorService_NewDocument_HoldsACopyOfTheBlocks(t *testing.T) {
	reg := newTestRegistry()
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 4, 3)))
	es, src := newDropEditor(t, reg)
	svc := es.services
	svc.State, svc.Plantuml = pasteState{}, drawnPlantuml{}
	es.SetServices(svc)
	for _, p := range []block.BlockProcessor{processors.NewDiagramProcessor(svc), processors.NewSmartImageProcessor(svc), processors.NewAIBlockProcessor(svc, reg)} {
		reg.Register(p)
	}
	for key, body := range map[string][]byte{"holiday.png": pngBuf.Bytes(), "drawn.svg": []byte("<svg/>")} {
		if _, err := svc.Assets.Save(src, key, body); err != nil {
			t.Fatal(err)
		}
	}
	srcDoc, _ := es.documents.LoadByUUID(src)
	before := string(srcDoc.Body())
	el := func(kind, id string, attrs map[string]interface{}) map[string]interface{} {
		attrs["id"] = id
		return map[string]interface{}{"kind": kind, "attrs": attrs}
	}
	blocks := []domain.SieveBlock{
		domain.NewSieveBlock("prose", "p-1", map[string]interface{}{"content": "# Kitchen\n\n- tiles [?]"}),
		domain.NewSieveBlock("diagram", "d-1", map[string]interface{}{"source": "flowchart TD\n  A --> B", "diagramType": "mermaid", "mode": "render", "status": "COMPLETE"}),
		domain.NewSieveBlock("diagram", "d-2", map[string]interface{}{"source": "Alice -> Bob: hi", "diagramType": "plantuml", "mode": "render",
			"status": "COMPLETE", "svgAsset": "sieve://" + src + "/drawn.svg", "renderedHash": "x"}),
		domain.NewSieveBlock("smart-image", "i-1", map[string]interface{}{"src": "sieve://" + src + "/holiday.png", "status": "COMPLETE",
			"title": "Holiday", "alt": "holiday.png", "summary": "A beach", "width": "4", "height": "3"}),
		domain.NewSieveBlock("ai-block", "a-1", map[string]interface{}{"status": "COMPLETE", "type": "ASK",
			"question": []interface{}{el("prose", "q-1", map[string]interface{}{"content": "why?"})},
			"answer": []interface{}{
				el("prose", "an-1", map[string]interface{}{"content": "because."}),
				el("smart-image", "an-2", map[string]interface{}{"src": "sieve://" + src + "/holiday.png", "status": "COMPLETE",
					"title": "Holiday", "alt": "holiday.png", "summary": "A beach", "width": "4", "height": "3"}),
				el("diagram", "an-3", map[string]interface{}{"source": "Alice -> Bob: hi", "diagramType": "plantuml", "mode": "render",
					"status": "COMPLETE", "svgAsset": "sieve://" + src + "/drawn.svg", "renderedHash": "x"}),
			}}),
	}

	uuid, err := es.NewDocument("Ideas — page 1", src, blocks)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	es.WaitForJobs()
	doc, err := es.documents.LoadByUUID(uuid)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Meta().DisplayName() != "Ideas — page 1" || doc.Kind() != domain.KindBuffer || doc.Kind().FiledStatus() != "unfiled" ||
		doc.Meta().UserIntent() != nil {
		t.Errorf("the new document is %q, a %s, %s, intent %v", doc.Meta().DisplayName(), doc.Kind(), doc.Kind().FiledStatus(), doc.Meta().UserIntent())
	}
	got, err := es.Blocks(uuid)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, b := range got {
		kinds = append(kinds, b.Kind)
		if !ident.Valid(b.ID) || b.Attrs["id"] != b.ID {
			t.Errorf("%s: ID %q, attrs id %v", b.Kind, b.ID, b.Attrs["id"])
		}
	}
	if want := []string{"prose", "diagram", "diagram", "smart-image", "ai-block"}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds %v, want %v", kinds, want)
	}
	if got[0].Content() != "# Kitchen\n\n- tiles [?]" || got[1].StringAttr("source") != "flowchart TD\n  A --> B" {
		t.Errorf("content: %q, %q", got[0].Content(), got[1].StringAttr("source"))
	}
	own := "sieve://" + uuid + "/"
	if svg := got[2].StringAttr("svgAsset"); !strings.HasPrefix(svg, own) || got[2].StringAttr("status") != block.BlockStatusComplete {
		t.Errorf("the PlantUML copy is %v", got[2].Attrs)
	}
	if img := got[3].StringAttr("src"); !strings.HasPrefix(img, own) {
		t.Errorf("the image copy names %q", img)
	}
	for _, slot := range []string{block.QuestionAttr, block.AnswerAttr} {
		for _, e := range got[4].Elements(slot) {
			if slices.Contains([]string{"q-1", "an-1", "an-2", "an-3"}, e.ID) || !ident.Valid(e.ID) || e.Attrs["id"] != e.ID {
				t.Errorf("%s element ID %q, attrs id %v", slot, e.ID, e.Attrs["id"])
			}
		}
	}
	if answer := got[4].Elements(block.AnswerAttr); len(answer) != 3 {
		t.Errorf("the answer copy holds %d elements, want 3", len(answer))
	} else {
		if img := answer[1].StringAttr("src"); !strings.HasPrefix(img, own) {
			t.Errorf("the image element's copy names %q", img)
		}
		if svg := answer[2].StringAttr("svgAsset"); !strings.HasPrefix(svg, own) || answer[2].Status() != block.BlockStatusComplete {
			t.Errorf("the PlantUML element's copy is %v", answer[2].Attrs)
		}
	}
	if srcDoc, _ := es.documents.LoadByUUID(src); string(srcDoc.Body()) != before {
		t.Errorf("the source changed")
	}

	if err := es.Open(uuid); err != nil {
		t.Fatal(err)
	}
	if _, _, err := es.CreateBlock(uuid, "prose", map[string]interface{}{"content": "Typed afterwards."}, block.AppendIndex); err != nil {
		t.Fatal(err)
	}
	if err := es.Flush(uuid); err != nil {
		t.Fatal(err)
	}
	if saved, _ := es.documents.LoadByUUID(uuid); !strings.Contains(string(saved.Body()), "Typed afterwards.") {
		t.Errorf("the edit was not saved:\n%s", saved.Body())
	}
}

func TestEditorService_HandlePaste_noMatch(t *testing.T) {
	reg := newTestRegistry(processors.NewCodeBlockProcessor(block.BlockServices{}))

	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)
	doc := newBuffer(t, ds)
	doc.SetBody([]byte("# Hello"))
	doc, _ = ds.Save(doc)
	_ = es.Open(doc.UUID())

	res := es.Paste(doc.UUID(), block.Anchor{}, []block.ContentEntry{{MIMEType: "text/plain", Content: "just plain text"}}).Result
	if res.Outcome != block.OutcomeNothing {
		t.Fatalf("plain text must produce the nothing outcome, got %q (%+v)", res.Outcome, res)
	}
}

// A matched kind whose Transform declines makes no block: the outcome is nothing
// (the frontend replays the clipboard) and the document gains no block.
func TestEditorService_HandlePaste_declinedTransformMakesNoBlock(t *testing.T) {
	reg := newTestRegistry()
	es, uuid := newDropEditor(t, reg)
	reg.Register(processors.NewSmartImageProcessor(es.services))
	before := len(es.shadowFor(uuid).SnapshotBlocks())

	res := es.Paste(uuid, block.Anchor{}, []block.ContentEntry{
		{MIMEType: "sieve/smart-image", Content: `{"src":"/missing-asset.png"}`},
	}).Result
	if res.Outcome != block.OutcomeNothing {
		t.Fatalf("a declined transform must produce the nothing outcome, got %q (%+v)", res.Outcome, res)
	}
	if after := len(es.shadowFor(uuid).SnapshotBlocks()); after != before {
		t.Errorf("a declined transform must add no block: %d -> %d", before, after)
	}
}

// Placing an asset a block holds sends that block's sieve view as a placement:
// the new block shares the file and carries the description, COMPLETE at once.
// The same view as a paste is a copy under its own key. An asset no block holds
// is placed by its absolute address: an image's smart-image adopts in place
// (pinned by the processor's own tests), a file's reference adopts it with its
// face read from the bytes, and the same address pasted builds no block. Either
// way a block lands after the anchor block.
func TestEditorService_placementSharesWherePasteCopies(t *testing.T) {
	reg := newTestRegistry()
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	const fileBody = "Quarterly plan\nsecond line\n"
	type asset struct {
		key, copyKey, kind, summary string
		body                        []byte
		view                        map[string]interface{}
		// attr is the attr the block names its file under; describe reads its description.
		attr     string
		describe func(attrs map[string]interface{}) interface{}
	}
	img := asset{
		key: "holiday.png", copyKey: "holiday-2.png", kind: "smart-image", summary: "A beach", body: encoded.Bytes(),
		view: map[string]interface{}{"title": "holiday.png", "summary": "A beach", "width": "4", "height": "3"},
		attr: "src", describe: func(a map[string]interface{}) interface{} { return a["summary"] },
	}
	file := asset{
		key: "plan.txt", copyKey: "plan-2.txt", kind: "reference", summary: "Quarterly plan", body: []byte(fileBody),
		view: map[string]interface{}{"cache": map[string]interface{}{
			"title": "plan.txt", "mime": "text/plain", "bytes": strconv.Itoa(len(fileBody)), "summary": "Quarterly plan",
		}},
		attr: "uri", describe: func(a map[string]interface{}) interface{} {
			face, _ := a["cache"].(map[string]interface{})
			return face["summary"]
		},
	}
	for _, tc := range []struct {
		name  string
		asset asset
		place bool
		// address sends the asset's address instead of its holder's view.
		address bool
		// wantKey is the file the new block names; "" expects no block.
		wantKey string
	}{
		{"placed image shares the file", img, true, false, "holiday.png"},
		{"pasted image copies it", img, false, false, "holiday-2.png"},
		{"placed reference shares the file", file, true, false, "plan.txt"},
		{"pasted reference copies it", file, false, false, "plan-2.txt"},
		{"placed file address is adopted", file, true, true, "plan.txt"},
		{"pasted file address builds nothing", file, false, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es, uuid := newDropEditor(t, reg)
			reg.Register(processors.NewSmartImageProcessor(es.services))
			if _, err := es.services.Assets.Save(uuid, tc.asset.key, tc.asset.body); err != nil {
				t.Fatalf("seed asset: %v", err)
			}
			src := "sieve://" + uuid + "/" + tc.asset.key
			if kind, _, _, ok := reg.FirstPasteMatch([]block.ContentEntry{{MIMEType: "text/uri-list", Content: src}}, block.ActionPlace); !ok || kind != tc.asset.kind {
				t.Errorf("an unused asset's address matched %q (%v), want %s", kind, ok, tc.asset.kind)
			}
			first, _, err := es.CreateBlock(uuid, "prose", map[string]interface{}{"content": "first"}, block.AppendIndex)
			if err != nil {
				t.Fatalf("seed prose: %v", err)
			}
			if _, _, err := es.CreateBlock(uuid, "prose", map[string]interface{}{"content": "last"}, block.AppendIndex); err != nil {
				t.Fatalf("seed prose: %v", err)
			}
			entries := []block.ContentEntry{{MIMEType: "text/uri-list", Content: src}}
			if !tc.address {
				view := map[string]interface{}{"kind": tc.asset.kind, "id": "held", tc.asset.attr: src}
				for k, v := range tc.asset.view {
					view[k] = v
				}
				payload, _ := json.Marshal(view)
				entries = []block.ContentEntry{{MIMEType: "sieve/" + tc.asset.kind, Content: string(payload), Context: map[string]interface{}{"container": uuid}}}
			}
			after := block.Anchor{AfterBlockID: first}

			var res block.PasteResult
			if tc.place {
				res = es.Place(uuid, after, entries).Result
			} else {
				res = es.Paste(uuid, after, entries).Result
			}
			_, copyErr := es.services.Assets.ServeAssetData(uuid, tc.asset.copyKey)
			if copied, want := copyErr == nil, tc.wantKey == tc.asset.copyKey; copied != want {
				t.Errorf("%s written = %v, want %v", tc.asset.copyKey, copied, want)
			}
			if tc.wantKey == "" {
				if res.IsBlock() {
					t.Fatalf("result = %+v, want no block", res)
				}
				return
			}
			if !res.IsBlock() || res.Kind != tc.asset.kind {
				t.Fatalf("result = %+v, want a %s block", res, tc.asset.kind)
			}
			blocks := es.shadowFor(uuid).SnapshotBlocks()
			at := -1
			for i, b := range blocks {
				if b.ID == res.ID {
					at = i
				}
			}
			if at < 1 || blocks[at-1].ID != first {
				t.Fatalf("block landed at %d, want directly after the anchor %s", at, first)
			}
			placed := blocks[at].Attrs
			if want := "sieve://" + uuid + "/" + tc.wantKey; placed[tc.asset.attr] != want {
				t.Errorf("%s = %v, want %s", tc.asset.attr, placed[tc.asset.attr], want)
			}
			if got := tc.asset.describe(placed); placed["status"] != block.BlockStatusComplete || got != tc.asset.summary {
				t.Errorf("status = %v, description = %v; want COMPLETE carrying %q", placed["status"], got, tc.asset.summary)
			}
		})
	}
}

// A pasted URL claims no kind since #67 — it becomes ordinary content, composed in
// Go with the title the preview port supplied. The frontend inserts it at the caret.
func TestEditorService_HandlePaste_urlBecomesContent(t *testing.T) {
	reg := newTestRegistry()

	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)
	es.SetServices(block.BlockServices{LinkPreview: fakeLinkPreview{title: "Example Domain"}})
	doc := newBuffer(t, ds)
	doc, _ = ds.Save(doc)
	_ = es.Open(doc.UUID())

	res := es.Paste(doc.UUID(), block.Anchor{}, []block.ContentEntry{{MIMEType: "text/plain", Content: "https://example.com"}}).Result
	if res.Outcome != block.OutcomeContent {
		t.Fatalf("a pasted URL must produce content, got %q (%+v)", res.Outcome, res)
	}
	if want := `<a href="https://example.com">Example Domain</a>`; res.HTML != want {
		t.Errorf("HTML: got %q, want %q", res.HTML, want)
	}
	if res.ID != "" || res.Kind != "" {
		t.Errorf("content outcome must carry no block identity, got %+v", res)
	}
}

// fakeLinkPreview stands in for the network on the paste path; committed tests never
// reach out.
type fakeLinkPreview struct{ title string }

func (f fakeLinkPreview) FetchTitle(string, time.Duration) string { return f.title }
func (f fakeLinkPreview) FetchFull(string) domain.LinkPreviewResult {
	return domain.LinkPreviewResult{}
}

// A create-block that names no id is minted a durable one by Go, which is the
// sole authority over ids. There is no transient handle to correlate: a lens
// that wants to find its own newborn states the UUIDv7 it minted (ident.New is
// unique without coordination), and one that states nothing gets Go's.
func TestHandleBlockOp_proseCreateMintsDurableID(t *testing.T) {
	reg := newTestRegistry()

	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, time.Hour)
	doc, _ := ds.New(domain.KindBuffer)
	_ = es.Open(doc.UUID())

	id, err := idOf(es.ApplyOp(doc.UUID(), block.BlockOp{
		Type: "create-block", Kind: "prose", BlockID: "",
		Attrs: map[string]interface{}{"content": "hello"},
	}))
	if err != nil {
		t.Fatalf("HandleBlockOp: %v", err)
	}
	if !ident.Valid(id) {
		t.Fatalf("expected a backend-minted UUID from ident.New, got %q", id)
	}
}

func TestHandleBlockOp_updateReturnsTheMergedSnapshot(t *testing.T) {
	reg := newTestRegistry(processors.NewCodeBlockProcessor(block.BlockServices{}))
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, time.Hour)

	// An already-COMPLETE code block, so the update under test is the ONLY mutation
	// and dispatches no job.
	doc := newBuffer(t, ds)
	doc.SetBody([]byte("```code\nid: co-1\nsource: x\nlanguage: go\nstatus: COMPLETE\n```"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	if err := es.Open(uuid); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer es.Close(uuid)

	// The change returned carries the merged snapshot taken under the shadow lock —
	// the new source beside the language it kept — and its serialized form.
	goSource := "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"hello\") }"
	changes, err := es.ApplyOp(uuid, block.BlockOp{
		Type: "update-block", BlockID: "co-1", Kind: "code",
		Attrs: map[string]interface{}{"source": goSource},
	})
	if err != nil {
		t.Fatalf("HandleBlockOp update: %v", err)
	}
	if len(changes) != 1 || changes[0].Block.ID != "co-1" {
		t.Fatalf("update returned %+v, want co-1 updated", changes)
	}
	got := changes[0]
	if got.Block.Attrs["source"] != goSource || got.Block.Attrs["language"] != "go" {
		t.Errorf("the change did not carry the merged block: %v", got.Block.Attrs)
	}
	if !strings.Contains(got.Markdown, "package main") {
		t.Errorf("the change's markdown is not the block serialized: %q", got.Markdown)
	}
}

type testRunJobProcessor struct {
	block.FencedSerializer
	block.FencedDeserializer
	describe func(jctx block.JobContext) *block.ProcessorJob
}

func (p *testRunJobProcessor) Kind() string          { return p.FencedDeserializer.Kind }
func (p *testRunJobProcessor) Mode() block.BlockMode { return block.BlockModeBlock }
func (p *testRunJobProcessor) InitAttrs(id string, overrides map[string]interface{}) map[string]interface{} {
	attrs := map[string]interface{}{"id": id, "status": block.BlockStatusPending}
	for k, v := range overrides {
		attrs[k] = v
	}
	return attrs
}
func (p *testRunJobProcessor) IsSupportedContent(entries []block.ContentEntry) block.SupportedActions {
	return block.SupportedActions{}
}
func (p *testRunJobProcessor) Transform(entries []block.ContentEntry, _ string, _ string, action block.Action) map[string]interface{} {
	return nil
}
func (p *testRunJobProcessor) BuildContext(_ domain.SieveBlock, _ block.ContainerView, _ map[string]bool) block.AIContext {
	return block.AIContext{}
}
func (p *testRunJobProcessor) MarkdownRepresentation(_ domain.SieveBlock, _ string) string {
	return ""
}
func (p *testRunJobProcessor) OnChange(_ *domain.SieveBlock) {}
func (p *testRunJobProcessor) DescribeJob(jctx block.JobContext) *block.ProcessorJob {
	if p.describe != nil {
		return p.describe(jctx)
	}
	return nil
}

func TestEditorService_RunJob_dynamicMerging(t *testing.T) {
	reg := newTestRegistry()

	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)
	doc := newBuffer(t, ds)
	doc.SetBody([]byte("# Test"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	_ = es.Open(uuid)

	// Create a block with initial attributes
	initialAttrs := map[string]interface{}{
		"source":   "original source",
		"language": "python",
		"hint":     "some-hint",
		"status":   block.BlockStatusDispatched,
		"cache":    map[string]interface{}{"title": "old title"},
	}

	var blockID string

	// Register a mock processor
	proc := &testRunJobProcessor{
		FencedDeserializer: block.FencedDeserializer{Kind: "mock-kind"},
		describe: func(jctx block.JobContext) *block.ProcessorJob {
			return &block.ProcessorJob{
				Work: func() (any, error) {
					// Simulate a concurrent user edit to "source" while the job runs.
					shadow := es.shadowFor(uuid)
					shadow.MergeBlock(domain.SieveBlock{ID: blockID, Attrs: map[string]interface{}{"source": "concurrent user edit"}})
					return nil, nil
				},
				Apply: func(_ any, blk *domain.SieveBlock) {
					blk.Attrs["language"] = "go"         // modified
					blk.Attrs["added_key"] = "new value" // added
					blk.Attrs["status"] = block.BlockStatusComplete
					delete(blk.Attrs, "hint")                                          // deleted
					blk.Attrs["cache"].(map[string]interface{})["title"] = "new title" // modified in place
				},
			}
		},
	}
	reg.Register(proc)

	blockID, _, err := es.CreateBlock(uuid, "mock-kind", initialAttrs, -1)
	if err != nil {
		t.Fatalf("CreateBlock failed: %v", err)
	}

	// Call RunJob
	es.RunJob(context.Background(), uuid, blockID)

	// Check final attributes in shadow
	shadow := es.shadowFor(uuid)

	blkSnap, _ := shadow.SnapshotBlock(blockID)
	blk := &blkSnap

	if blk == nil {
		t.Fatal("expected block to exist in shadow")
	}

	// Check updates
	if blk.Attrs["language"] != "go" {
		t.Errorf("expected language to be updated to 'go', got %v", blk.Attrs["language"])
	}
	if blk.Attrs["added_key"] != "new value" {
		t.Errorf("expected added_key to be 'new value', got %v", blk.Attrs["added_key"])
	}
	if blk.Attrs["status"] != block.BlockStatusComplete {
		t.Errorf("expected status to be COMPLETE, got %v", blk.Attrs["status"])
	}

	if title := blk.FaceString("title"); title != "new title" {
		t.Errorf("expected the face written in place to land, got title %q", title)
	}

	// Check deleted keys
	if _, exists := blk.Attrs["hint"]; exists {
		t.Error("expected hint key to be deleted")
	}

	// Check preserved concurrent edit
	if blk.Attrs["source"] != "concurrent user edit" {
		t.Errorf("expected concurrent user edit to be preserved, got %v", blk.Attrs["source"])
	}
}

// An answer written while its exchange's job runs lands in the open document a
// block at a time — the run's first block replacing an earlier run's answer —
// tells the client each time, is saved once when the job ends, and survives the
// job's end: its settle, and a failure or timeout, which marks the exchange
// with its error and keeps the blocks that landed. An exchange that is not
// being answered is refused.
func TestEditorService_AppendToAnswer_WritesWhileTheJobRuns(t *testing.T) {
	reg := newTestRegistry()
	for _, tc := range []struct {
		name       string
		ends       error
		wantStatus string
	}{
		{"the job settles", nil, block.BlockStatusComplete},
		{"the job fails", errors.New("cli exited with status 1"), block.BlockStatusError},
		{"the job times out", errors.New("cli timeout after 60 seconds"), block.BlockStatusTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds, st := newTestDocumentService(t, reg)
			es := newTestEditor(t, reg, ds, st, 0)
			doc := newBuffer(t, ds)
			doc.SetBody([]byte("# Test"))
			doc, _ = ds.Save(doc)
			uuid := doc.UUID()
			_ = es.Open(uuid)

			var drawn []int
			hearJobs(es, uuid, &heardBlocks{on: func(e BlockChanged) {
				drawn = append(drawn, len(domain.DecodeElements(e.Block.Attrs[block.AnswerAttr])))
			}})
			el := func(text string) domain.SieveBlock {
				return domain.NewSieveBlock(block.KindProse, ident.New(), map[string]interface{}{"content": text})
			}
			var blockID, savedMidRun string
			reg.Register(&testRunJobProcessor{
				FencedDeserializer: block.FencedDeserializer{Kind: "mock-ask"},
				describe: func(jctx block.JobContext) *block.ProcessorJob {
					return &block.ProcessorJob{
						Work: func() (any, error) {
							ex := domain.Exchange{Container: uuid, Block: blockID}
							for i, text := range []string{"first block", "second block"} {
								if err := es.AppendToAnswer(ex, el(text), i == 0); err != nil {
									return nil, err
								}
							}
							d, _ := ds.LoadByUUID(uuid)
							savedMidRun = string(d.Body())
							return nil, tc.ends
						},
						Apply: func(_ any, b *domain.SieveBlock) { b.Attrs["status"] = block.BlockStatusComplete },
					}
				},
			})
			blockID, _, err := es.CreateBlock(uuid, "mock-ask", map[string]interface{}{
				"status": block.BlockStatusDispatched, block.AnswerAttr: domain.Elements{el("an earlier run's answer")},
			}, -1)
			if err != nil {
				t.Fatalf("CreateBlock: %v", err)
			}

			es.RunJob(context.Background(), uuid, blockID)

			blk, _ := es.shadowFor(uuid).SnapshotBlock(blockID)
			var got []string
			for _, a := range blk.Elements(block.AnswerAttr) {
				got = append(got, a.Content())
			}
			if strings.Join(got, "|") != "first block|second block" || blk.Attrs["status"] != tc.wantStatus {
				t.Errorf("answer = %q (status %v), want the two written blocks, status %s", got, blk.Attrs["status"], tc.wantStatus)
			}
			if tc.ends != nil && blk.Attrs["error"] != tc.ends.Error() {
				t.Errorf("error = %v, want %q", blk.Attrs["error"], tc.ends.Error())
			}
			if len(drawn) < 2 || drawn[0] != 1 || drawn[1] != 2 {
				t.Errorf("the client was told answers of %v blocks, want 1 then 2", drawn)
			}
			if strings.Contains(savedMidRun, "first block") {
				t.Errorf("a written block was saved before the job ended:\n%s", savedMidRun)
			}
			if saved, _ := ds.LoadByUUID(uuid); !strings.Contains(string(saved.Body()), "second block") || strings.Contains(string(saved.Body()), "earlier run") {
				t.Errorf("the job's end did not save the written answer:\n%s", saved.Body())
			}

			for name, ex := range map[string]domain.Exchange{
				"an exchange no longer answered": {Container: uuid, Block: blockID},
				"a deleted exchange":             {Container: uuid, Block: ident.New()},
				"a note that is shut":            {Container: ident.New(), Block: blockID},
			} {
				if err := es.AppendToAnswer(ex, el("late"), false); err == nil {
					t.Errorf("%s: the append was taken", name)
				}
			}
		})
	}
}

// answeringHost is a kind whose answer holds elements (block.BlockParent).
type answeringHost struct{ *testRunJobProcessor }

func (answeringHost) Children(b *domain.SieveBlock) []*domain.SieveBlock {
	return b.Elements(block.AnswerAttr)
}

// datedKind is a kind whose result is made for the edition in force, a stand-in
// for a setting such as the theme (block.OutOfDate): a block is out of date when
// its madeFor attr is not the edition, and its job makes it for the edition,
// counting each run.
type datedKind struct {
	*testRunJobProcessor
	mu      sync.Mutex
	edition string
	runs    int
}

// registerDatedKind registers a datedKind under kind "dated", its edition "one".
func registerDatedKind(reg *block.Registry) *datedKind {
	k := &datedKind{edition: "one"}
	k.testRunJobProcessor = &testRunJobProcessor{
		FencedDeserializer: block.FencedDeserializer{Kind: "dated"},
		describe: func(block.JobContext) *block.ProcessorJob {
			return &block.ProcessorJob{
				Label: "Making…",
				Work: func() (any, error) {
					k.mu.Lock()
					defer k.mu.Unlock()
					k.runs++
					return k.edition, nil
				},
				Apply: func(made any, b *domain.SieveBlock) {
					b.Attrs["madeFor"], b.Attrs["status"] = made, block.BlockStatusComplete
				},
			}
		},
	}
	reg.Register(k)
	return k
}

func (k *datedKind) OutOfDate(b domain.SieveBlock) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return b.StringAttr("madeFor") != k.edition
}

// publish makes edition the one in force.
func (k *datedKind) publish(edition string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.edition = edition
}

// ran is how many times a dated block's job has run.
func (k *datedKind) ran() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.runs
}

// describedImage is the smart-image kind with its describe job's AI run
// stubbed: the job, on the AI pool, describes every image alike.
type describedImage struct {
	*processors.SmartImageProcessor
}

func (describedImage) DescribeJob(block.JobContext) *block.ProcessorJob {
	return &block.ProcessorJob{
		Category: block.CategoryAI,
		Label:    "Describing image…",
		Work: func() (any, error) {
			return domain.ImageDesc{Summary: "A bar chart of pool use.", Alt: "bar chart"}, nil
		},
		Apply: func(result any, b *domain.SieveBlock) {
			desc := result.(domain.ImageDesc)
			b.Attrs["summary"], b.Attrs["alt"], b.Attrs["status"] = desc.Summary, desc.Alt, block.BlockStatusComplete
		},
	}
}

// cannedCLI is a CLI runner answering every run with its text.
type cannedCLI string

func (c cannedCLI) Run(_ ai.Run, _ ai.ResponseNote) (string, error) {
	return string(c), nil
}

// drawnSVG is a PlantUML renderer drawing every source as one empty SVG.
type drawnSVG struct{}

func (drawnSVG) Render(string) ([]byte, error) {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), nil
}

// answerHost is a container an answer is written into, holding one exchange
// being answered: a note, and a chat.
type answerHost struct {
	name string
	// open stores the container with its exchange, opens it, and answers both
	// uuids.
	open func(t *testing.T, es *editorService, ds *services.DocumentService, chats *services.ChatService) (uuid, host string)
	// stored is what the store holds for the container: its content file, and
	// the keys of the files it keeps.
	stored func(t *testing.T, ds *services.DocumentService, chats *services.ChatService, uuid string) (string, []string)
	// top is how many top-level blocks the container holds.
	top int
}

// answerHosts are the containers an answer held in an open container lives in.
var answerHosts = []answerHost{
	{
		name: "in a note",
		open: func(t *testing.T, es *editorService, ds *services.DocumentService, _ *services.ChatService) (string, string) {
			doc := newBuffer(t, ds)
			var err error
			doc.SetBody([]byte("# Test"))
			doc, _ = ds.Save(doc)
			if err := es.Open(doc.UUID()); err != nil {
				t.Fatalf("Open: %v", err)
			}
			es.registry.Register(answeringHost{&testRunJobProcessor{FencedDeserializer: block.FencedDeserializer{Kind: "mock-ask"}}})
			host, _, err := es.CreateBlock(doc.UUID(), "mock-ask", map[string]interface{}{"status": block.BlockStatusDispatched}, -1)
			if err != nil {
				t.Fatalf("CreateBlock: %v", err)
			}
			return doc.UUID(), host
		},
		stored: func(t *testing.T, ds *services.DocumentService, _ *services.ChatService, uuid string) (string, []string) {
			doc, err := ds.LoadByUUID(uuid)
			if err != nil {
				t.Fatalf("LoadByUUID: %v", err)
			}
			return string(doc.Body()), ownedKeys(doc.Storable().Owns())
		},
		top: 2,
	},
	{
		name: "in a chat",
		open: func(t *testing.T, es *editorService, _ *services.DocumentService, chats *services.ChatService) (string, string) {
			es.registry.Register(processors.NewAIBlockProcessor(block.BlockServices{}, es.registry))
			exchange := answeredExchange("Draw it.", "")
			exchange.SetElements(block.AnswerAttr, nil)
			exchange.Attrs["status"] = block.BlockStatusError
			c := newChat(t, chats)
			var err error
			c.SetExchanges([]domain.SieveBlock{exchange})
			if c, err = chats.Save(c); err != nil {
				t.Fatalf("Save: %v", err)
			}
			if err := es.Open(c.UUID()); err != nil {
				t.Fatalf("Open: %v", err)
			}
			// Being answered: a DISPATCHED exchange on disk has no run behind it
			// when the chat opens, and opening resets it.
			_, jobs, _ := es.jobsOf(c.UUID())
			jobs.PatchBlock(domain.SieveBlock{ID: exchange.ID, Attrs: map[string]interface{}{"status": block.BlockStatusDispatched}})
			return c.UUID(), exchange.ID
		},
		stored: func(t *testing.T, _ *services.DocumentService, chats *services.ChatService, uuid string) (string, []string) {
			c, err := chats.Load(uuid)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			return string(c.Storable().Body()), ownedKeys(c.Assets())
		},
		top: 1,
	},
}

// ownedKeys are the keys of the files a container keeps.
func ownedKeys(owned []store.Storable) []string {
	keys := make([]string, len(owned))
	for i, o := range owned {
		keys[i] = o.Key()
	}
	return keys
}

// An element born PENDING gets its kind's job from the engine as any block
// does, in a note and in a chat alike: dispatched when it lands, its result
// merged into THAT element inside its parent, the parent told to the client, and
// the result saved; a file its kind keeps is kept in the container's own folder
// and held by the host, open or closed.
// A stale DISPATCHED element is reset for its job to run again, as a block is.
// Each kind an answer offers waiting on a job has a row, its job's backend
// stubbed.
func TestEditorService_AppendToAnswer_AnElementsJobLandsInTheElement(t *testing.T) {
	reg := newTestRegistry()
	for _, tc := range []struct {
		name     string
		register func(t *testing.T, ds *services.DocumentService, fs *filestore.FileStore)
		element  func(t *testing.T, uuid string) domain.SieveBlock
		landed   map[string]string // attr → what the job left in the element
		saved    string
		file     string // the attr naming the file the element keeps, when it keeps one
	}{
		{
			name: "a kind of the test's own",
			register: func(*testing.T, *services.DocumentService, *filestore.FileStore) {
				reg.Register(&testRunJobProcessor{
					FencedDeserializer: block.FencedDeserializer{Kind: "tally"},
					describe: func(jctx block.JobContext) *block.ProcessorJob {
						lines := strings.Count(jctx.Block.StringAttr("source"), "\n") + 1
						return &block.ProcessorJob{
							Category: block.CategoryDefault,
							Label:    "Counting…",
							Work:     func() (any, error) { return lines, nil },
							Apply: func(n any, b *domain.SieveBlock) {
								b.Attrs["lines"] = fmt.Sprint(n)
								b.Attrs["status"] = block.BlockStatusComplete
							},
						}
					},
				})
			},
			element: func(*testing.T, string) domain.SieveBlock {
				return domain.NewSieveBlock("tally", ident.New(), map[string]interface{}{"status": block.BlockStatusPending, "source": "a\nb\nc"})
			},
			landed: map[string]string{"lines": "3"},
			saved:  `lines: "3"`,
		},
		{
			name: "a web clip, its AI run stubbed",
			register: func(t *testing.T, ds *services.DocumentService, fs *filestore.FileStore) {
				state, err := services.NewStateService(fs, "", nil, nil)
				if err != nil {
					t.Fatalf("NewStateService: %v", err)
				}
				prompts, err := ai.NewPromptService(fs)
				if err != nil {
					t.Fatalf("NewPromptService: %v", err)
				}
				aiSvc := ai.NewAIService(state, prompts, ds, nil, t.TempDir())
				aiSvc.SetRunner(cannedCLI("# Go 1.22 is released\n\nLoop variables are per-iteration."))
				reg.Register(processors.NewWebClipBlockProcessor(block.BlockServices{AI: aiSvc, Documents: ds, Assets: services.NewAssetService(fs, ""), State: state}))
			},
			element: func(t *testing.T, uuid string) domain.SieveBlock {
				el, err := reg.BuildAnswerElement(uuid, "sieve/web-clip", map[string]any{"source": "https://go.dev/blog/go1.22"})
				if err != nil {
					t.Fatalf("build: %v", err)
				}
				return el
			},
			landed: map[string]string{"title": "Go 1.22 is released", "mode": "summarise",
				"content": "# Go 1.22 is released\n\nLoop variables are per-iteration."},
			saved: "Loop variables are per-iteration.",
		},
		{
			name: "an image, downloaded from a stand-in for the web and its describe job stubbed",
			register: func(t *testing.T, ds *services.DocumentService, fs *filestore.FileStore) {
				svc := block.BlockServices{Documents: ds, Assets: services.NewAssetService(fs, "")}
				reg.Register(describedImage{processors.NewSmartImageProcessor(svc)})
			},
			element: func(t *testing.T, uuid string) domain.SieveBlock {
				var chart bytes.Buffer
				_ = png.Encode(&chart, image.NewRGBA(image.Rect(0, 0, 4, 3)))
				web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(chart.Bytes()) }))
				t.Cleanup(web.Close)
				el, err := reg.BuildAnswerElement(uuid, "sieve/smart-image", map[string]any{"url": web.URL + "/chart.png"})
				if err != nil {
					t.Fatalf("build: %v", err)
				}
				return el
			},
			landed: map[string]string{"summary": "A bar chart of pool use.", "alt": "bar chart", "width": "4"},
			saved:  "A bar chart of pool use.",
			file:   "src",
		},
		{
			name: "a PlantUML diagram, drawn by a stand-in for PlantUML",
			register: func(t *testing.T, _ *services.DocumentService, fs *filestore.FileStore) {
				reg.Register(processors.NewDiagramProcessor(block.BlockServices{Assets: services.NewAssetService(fs, ""), Plantuml: drawnSVG{}}))
			},
			element: func(t *testing.T, uuid string) domain.SieveBlock {
				el, err := reg.BuildAnswerElement(uuid, "sieve/diagram", map[string]any{"source": "A -> B", "diagramType": "plantuml"})
				if err != nil {
					t.Fatalf("build: %v", err)
				}
				return el
			},
			landed: map[string]string{"source": "A -> B", "error": ""},
			saved:  "svgAsset: sieve://",
			file:   "svgAsset",
		},
	} {
		for _, holder := range answerHosts {
			t.Run(tc.name+" "+holder.name, func(t *testing.T) {
				chats, notebooks, ds, fs := newTestChats(t, reg)
				es := newTestEditorOver(fs, reg, ds, chats, notebooks, 0)
				t.Cleanup(es.Stop)
				uuid, host := holder.open(t, es, ds, chats)

				var told, toldRunning []string
				var toldMu sync.Mutex
				hearJobs(es, uuid, &heardBlocks{on: func(changed BlockChanged) {
					toldMu.Lock()
					defer toldMu.Unlock()
					told = append(told, changed.Block.ID)
					for _, e := range (&domain.SieveBlock{Attrs: changed.Block.Attrs}).Elements(block.AnswerAttr) {
						if e.Status() == block.BlockStatusDispatched {
							toldRunning = append(toldRunning, e.ID)
						}
					}
				}})
				tc.register(t, ds, fs)
				el := tc.element(t, uuid)
				if err := es.AppendToAnswer(domain.Exchange{Container: uuid, Block: host}, el, true); err != nil {
					t.Fatalf("AppendToAnswer: %v", err)
				}
				es.WaitForJobs()

				blocks, err := es.Blocks(uuid)
				if err != nil {
					t.Fatalf("Blocks: %v", err)
				}
				var answer []*domain.SieveBlock
				for _, b := range blocks {
					if b.ID == host {
						answer = b.Elements(block.AnswerAttr)
					}
				}
				if len(answer) != 1 || answer[0].ID != el.ID || answer[0].Status() != block.BlockStatusComplete {
					t.Fatalf("answer = %+v, want the one element, settled by its job", answer)
				}
				for k, want := range tc.landed {
					if got := answer[0].StringAttr(k); got != want {
						t.Errorf("element %s = %q, want %q", k, got, want)
					}
				}
				if len(blocks) != holder.top {
					t.Errorf("the container holds %d blocks, want %d", len(blocks), holder.top)
				}
				toldMu.Lock()
				for _, id := range told {
					if id != host {
						t.Errorf("the client was told of %q, want only the host %q", id, host)
					}
				}
				if len(told) < 3 || !slices.Contains(toldRunning, el.ID) {
					t.Errorf("the client was told %d times, of the element running: %v; want the append, the dispatch and the result", len(told), slices.Contains(toldRunning, el.ID))
				}
				toldMu.Unlock()
				body, kept := holder.stored(t, ds, chats, uuid)
				if !strings.Contains(body, tc.saved) {
					t.Errorf("the element's job result was not saved:\n%s", body)
				}
				if tc.file != "" {
					addr, err := domain.ParseAddress(answer[0].StringAttr(tc.file))
					if err != nil || addr.Container != uuid || !strings.Contains(strings.Join(kept, " "), addr.Leaf) {
						t.Errorf("%s = %q, want a file the container keeps (it keeps %v)", tc.file, answer[0].StringAttr(tc.file), kept)
					}
				}

				_, jobs, err := es.jobsOf(uuid)
				if err != nil {
					t.Fatalf("jobsOf: %v", err)
				}
				jobs.PatchBlock(domain.SieveBlock{ID: host, Attrs: map[string]interface{}{"createdAt": ""}})
				jobs.PatchBlock(domain.SieveBlock{ID: el.ID, Attrs: map[string]interface{}{"status": block.BlockStatusDispatched, "createdAt": ""}})
				if due := jobs.UpdateJobs(time.Minute, nil); fmt.Sprint(due) != fmt.Sprint([]string{host, el.ID}) {
					t.Errorf("due = %v, want the stale host and its stale element", due)
				}

				if tc.file == "" {
					return
				}
				addr, _ := domain.ParseAddress(answer[0].StringAttr(tc.file))
				for _, state := range []string{"open", "closed"} {
					if state == "closed" {
						es.Close(uuid)
					}
					if holding, held, err := es.AssetHolder(uuid, addr.Leaf); err != nil || !held || holding != host {
						t.Errorf("%s: AssetHolder = %q, %v, %v; want the host", state, holding, held, err)
					}
				}
			})
		}
	}
}

// A child born PENDING has its kind's job dispatched when the block holding it
// is made, in a note and in a chat alike, without the container being opened
// again: its job runs and its result lands in the child.
func TestEditorService_AChildBornPendingIsDispatchedWithItsParent(t *testing.T) {
	reg := newTestRegistry()
	childID := ident.New()
	pending := func() domain.SieveBlock {
		return domain.NewSieveBlock("tally", childID, map[string]interface{}{"status": block.BlockStatusPending, "source": "a\nb"})
	}
	for _, tc := range []struct {
		name   string
		create func(t *testing.T, es *editorService, ds *services.DocumentService, chats *services.ChatService) (string, string)
	}{
		{"in a note", func(t *testing.T, es *editorService, ds *services.DocumentService, _ *services.ChatService) (string, string) {
			doc := newBuffer(t, ds)
			doc, _ = ds.Save(doc)
			if err := es.Open(doc.UUID()); err != nil {
				t.Fatalf("Open: %v", err)
			}
			es.registry.Register(answeringHost{&testRunJobProcessor{FencedDeserializer: block.FencedDeserializer{Kind: "mock-ask"}}})
			host, _, err := es.CreateBlock(doc.UUID(), "mock-ask", map[string]interface{}{
				"status": block.BlockStatusComplete, block.AnswerAttr: domain.Elements{pending()}}, block.AppendIndex)
			if err != nil {
				t.Fatalf("CreateBlock: %v", err)
			}
			return doc.UUID(), host
		}},
		{"in a chat", func(t *testing.T, es *editorService, ds *services.DocumentService, chats *services.ChatService) (string, string) {
			c, err := chats.New(domain.ChatKind)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if err := es.Open(c.UUID()); err != nil {
				t.Fatalf("Open: %v", err)
			}
			exchange, err := idOf(es.AppendExchange(c.UUID(), []domain.SieveBlock{prose("Count these."), pending()}))
			if err != nil {
				t.Fatalf("AppendExchange: %v", err)
			}
			return c.UUID(), exchange
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chats, notebooks, ds, fs := newTestChats(t, reg)
			es := newTestEditorOver(fs, reg, ds, chats, notebooks, 0)
			t.Cleanup(es.Stop)
			answeredBy(t, reg, fs, ds, func(domain.Exchange, string) (string, error) { return "Counted.", nil })
			reg.Register(&testRunJobProcessor{
				FencedDeserializer: block.FencedDeserializer{Kind: "tally"},
				describe: func(jctx block.JobContext) *block.ProcessorJob {
					lines := strings.Count(jctx.Block.StringAttr("source"), "\n") + 1
					return &block.ProcessorJob{Category: block.CategoryDefault, Label: "Counting…",
						Work: func() (any, error) { return lines, nil },
						Apply: func(n any, b *domain.SieveBlock) {
							b.Attrs["lines"], b.Attrs["status"] = fmt.Sprint(n), block.BlockStatusComplete
						}}
				},
			})

			uuid, parent := tc.create(t, es, ds, chats)
			es.WaitForJobs()

			blocks, err := es.Blocks(uuid)
			if err != nil {
				t.Fatalf("Blocks: %v", err)
			}
			child, holders := reg.Find(blocks, childID)
			if child == nil || len(holders) != 1 || holders[0].ID != parent {
				t.Fatalf("the child %s is not held by %s: %v, %v", childID, parent, child, holders)
			}
			if child.Status() != block.BlockStatusComplete || child.StringAttr("lines") != "2" {
				t.Errorf("the child is %v, want its job run at its parent's making", child.Attrs)
			}
		})
	}
}

func TestEditorService_RunJob_shadowRecreatedMidJob(t *testing.T) {
	reg := newTestRegistry()

	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)
	doc := newBuffer(t, ds)
	doc.SetBody([]byte("# Test"))
	doc, _ = ds.Save(doc)
	uuid := doc.UUID()
	_ = es.Open(uuid)

	initialAttrs := map[string]interface{}{
		"status": block.BlockStatusDispatched,
		// A realistic recent createdAt: a freshly-created block is not "stuck", so
		// updateJobs on the mid-job reopen must not re-dispatch it. (Now
		// that created blocks persist through Close, this keeps the test focused on
		// the recreate-mid-job behaviour it is actually exercising.)
		"createdAt": time.Now().Format(time.RFC3339),
	}

	var blockID string

	proc := &testRunJobProcessor{
		FencedDeserializer: block.FencedDeserializer{Kind: "mock-kind2"},
		describe: func(jctx block.JobContext) *block.ProcessorJob {
			return &block.ProcessorJob{
				Work: func() (any, error) {
					// Simulate the user navigating away (Close) and back (Open) while the job runs
					es.Close(uuid)
					if errOpen := es.Open(uuid); errOpen != nil {
						t.Logf("Open error: %v", errOpen)
					}
					return nil, nil
				},
				Apply: func(_ any, blk *domain.SieveBlock) {
					blk.Attrs["status"] = block.BlockStatusComplete
				},
			}
		},
	}
	reg.Register(proc)

	blockID, _, err := es.CreateBlock(uuid, "mock-kind2", initialAttrs, -1)
	if err != nil {
		t.Fatalf("CreateBlock failed: %v", err)
	}

	es.RunJob(context.Background(), uuid, blockID)

	// Ensure the NEW shadow has the COMPLETE state
	shadow := es.shadowFor(uuid)

	if shadow == nil {
		t.Fatal("expected new shadow to exist")
	}

	blkSnap, _ := shadow.SnapshotBlock(blockID)
	blk := &blkSnap

	if blk == nil {
		t.Fatal("expected block to exist in new shadow")
	}

	if blk.Attrs["status"] != block.BlockStatusComplete {
		t.Errorf("expected status to be applied to the NEW shadow, got %v", blk.Attrs["status"])
	}
}

// waitJobs drains every dispatched block-job goroutine before TempDir cleanup.
// It delegates to the real EditorService.WaitForJobs drain seam: blocking on the
// job WaitGroup waits for the goroutine to FULLY return, including the flush a
// completing job writes to disk. The previous status-poll returned as soon as a
// block left PENDING/DISPATCHED — i.e. while applyJobUpdate's flushShadow Save was
// still in flight — so the Save raced t.TempDir's RemoveAll (the T-A flake). uuid
// is retained for call-site clarity; the drain is service-wide.
func waitJobs(t *testing.T, es *editorService, _ string) {
	t.Helper()
	es.WaitForJobs()
}

// ── The anchored write lane ──────────────────────────────────────────────────
// ReplaceText is driven here by marks the READ lane produced: an anchor is the
// block kind's own, so a test that wrote one by hand would be asserting against
// a locator no processor ever minted.

// editFor is the mark handed straight back as the edit that acts on it: the
// anchor travels unread, which is the whole point of the tuple.
func editFor(m domain.TextMark, replacement string) domain.TextEdit {
	return domain.TextEdit{
		BlockID: m.BlockID, Locator: m.Locator, Quote: m.Quote, Occurrence: m.Occurrence,
		Grain: m.Grain, Start: m.Start, End: m.End, Replacement: replacement,
	}
}

// THE WRITE LANE END TO END, driven by nothing but a mark the read lane
// produced: the mark's own anchor is handed straight back as the edit, the
// block is rewritten, the client is told with the authoritative block, and the
// mark clears.
//
// The render-back is a REPLACE-BY-ID, keeping the block's identity. A text
// rewrite is client-instigated but SERVER-EXECUTED, the same species as a
// paste or a transform: the client places the block Go now holds. The attrs
// lane cannot carry it — a client merges attrs onto text it believes it still
// owns, and drops the merge for prose.
//
// The clear is the point that must not be special-cased: nothing here re-inspects
// the block. The edit went through the ordinary update path, whose post-apply
// hook queues the block like any other op, and the next drain finds it corrected.
func TestEditorService_ReplaceTextRewritesTheBlockAndClearsTheMark(t *testing.T) {
	cases := []struct {
		name string
		edit func(domain.TextMark) domain.TextEdit
	}{
		{
			// The edit IS the mark: quote, occurrence, grain and locator travel
			// back unread.
			name: "the mark's own anchor",
			edit: func(m domain.TextMark) domain.TextEdit { return editFor(m, m.Suggestions[0]) },
		},
		{
			// A literal anchor counts runs of the quote wherever they fall, so it
			// writes inside a word that a word grain cannot reach.
			name: "a literal anchor inside a word",
			edit: func(m domain.TextMark) domain.TextEdit {
				m.Quote, m.Grain = "elll", domain.GrainLiteral
				return editFor(m, "ell")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engine, _, es, uuids := openInspectedDocs(t, newTestRegistry(), testSpell, 0, proseRegion(proseA, "a helllo here"))
			uuid := uuids[0]
			clock, notifier := staged(engine)

			engine.CheckAndPush(uuid)
			if ran := clock.fire(); ran != 1 {
				t.Fatalf("seed: fire ran %d drains, want 1", ran)
			}
			marks, pushed := notifier.forBlock(proseA)
			if !pushed || len(marks) != 1 {
				t.Fatalf("seed pushed %+v (pushed=%v), want one mark", marks, pushed)
			}
			mark := marks[0]
			if len(mark.Suggestions) == 0 || mark.Suggestions[0] != "hello" {
				t.Fatalf("mark suggestions = %v, want hello offered first", mark.Suggestions)
			}

			changed, err := es.ReplaceText(uuid, tc.edit(mark))
			if err != nil {
				t.Fatalf("ReplaceText: %v", err)
			}

			blk, found := es.shadowFor(uuid).SnapshotBlock(proseA)
			if !found || blk.Content() != "a hello here" {
				t.Errorf("content = %q (found=%v), want %q", blk.Content(), found, "a hello here")
			}
			// A text rewrite is placed by id, never merged as attrs: the block corrected
			// is returned as replacing itself.
			if changed.Kind != ChangeReplaced || changed.Replaces != proseA || changed.Block.ID != proseA {
				t.Errorf("returned %s of %s replacing %q, want %s replacing itself", changed.Kind, changed.Block.ID, changed.Replaces, proseA)
			}
			if content, _ := changed.Block.Attrs["content"].(string); content != "a hello here" {
				t.Errorf("the change carried content %q, want the authoritative %q", content, "a hello here")
			}

			if ran := clock.fire(); ran != 1 {
				t.Fatalf("after the replace, fire ran %d drains, want 1 — the op-observer must have queued the block", ran)
			}
			pushes := notifier.forBlockAll(proseA)
			if len(pushes) != 2 {
				t.Fatalf("proseA pushed %d times, want 2 (flag, then clear)", len(pushes))
			}
			if len(pushes[1]) != 0 {
				t.Errorf("post-replace push = %+v, want an EMPTY set clearing the mark", pushes[1])
			}
		})
	}
}

// What a replace refuses, and what it leaves behind when it does. Every case
// asserts the block is UNCHANGED and no render-back fired: a write that cannot
// be placed must not half-happen, and must not tell the client anything moved.
//
// The two refusals are separated as strictly here as at the processor: STALE
// says the text moved on and invites a re-read, MALFORMED says no text could
// ever make this request resolve. Each case takes the real mark and breaks one
// thing about it, so what is being refused is exactly the one difference.
func TestEditorService_ReplaceTextRefusals(t *testing.T) {
	const content = "a helllo here"
	cases := []struct {
		name          string
		edit          func(domain.TextMark) domain.TextEdit
		wantStale     bool
		wantMalformed bool
	}{
		{
			name: "the quote was typed over between the mark and the edit",
			edit: func(m domain.TextMark) domain.TextEdit {
				m.Quote = "wolrd"
				return editFor(m, "world")
			},
			wantStale: true,
		},
		{
			name: "the occurrence is past what the text holds",
			edit: func(m domain.TextMark) domain.TextEdit {
				m.Occurrence = 1
				return editFor(m, "hello")
			},
			wantStale: true,
		},
		{
			// The quote IS in the text, but not as a word run. The grain the client
			// declared is the whole reason this does not resolve.
			name: "a word grain does not reach inside a word",
			edit: func(m domain.TextMark) domain.TextEdit {
				m.Quote = "elll"
				return editFor(m, "ell")
			},
			wantStale: true,
		},
		{
			name: "no such block",
			edit: func(m domain.TextMark) domain.TextEdit {
				m.BlockID = probeC
				return editFor(m, "hello")
			},
		},
		{
			name: "a locator the processor did not mint",
			edit: func(m domain.TextMark) domain.TextEdit {
				m.Locator = "source"
				return editFor(m, "hello")
			},
			wantMalformed: true,
		},
		{
			// A grain is what says how an occurrence was counted, so an edit carrying
			// none states no anchor at all — malformed, and not text that moved on.
			name: "an anchor declaring no grain",
			edit: func(m domain.TextMark) domain.TextEdit {
				m.Grain = ""
				return editFor(m, "hello")
			},
			wantMalformed: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, inspector, es, uuids := openInspectedDocs(t, newTestRegistry(), testSpell, 0, proseRegion(proseA, content))
			uuid := uuids[0]
			mark := theMarkOn(t, es, inspector, uuid, proseA)

			changed, err := es.ReplaceText(uuid, tc.edit(mark))
			if err == nil {
				t.Fatal("the replace was accepted")
			}
			var stale *StaleText
			if errors.As(err, &stale) != tc.wantStale || (tc.wantStale && (stale.Reason != "stale" || stale.BlockID != proseA)) {
				t.Errorf("err = %#v; want a *StaleText naming %s exactly when stale (%v)", err, proseA, tc.wantStale)
			}
			if errors.Is(err, block.ErrTextStale) != tc.wantStale {
				t.Errorf("err = %v, stale=%v; want stale=%v", err, errors.Is(err, block.ErrTextStale), tc.wantStale)
			}
			if errors.Is(err, block.ErrTextMalformed) != tc.wantMalformed {
				t.Errorf("err = %v, malformed=%v; want malformed=%v", err, errors.Is(err, block.ErrTextMalformed), tc.wantMalformed)
			}
			if blk, found := es.shadowFor(uuid).SnapshotBlock(proseA); !found || blk.Content() != content {
				t.Errorf("content = %q (found=%v), want it untouched: %q", blk.Content(), found, content)
			}
			if changed.Block != nil {
				t.Errorf("a refused replace returned %+v", changed)
			}
		})
	}
}

// A closed document has nothing to write to, and a replace can arrive after the
// tab that asked for it closed.
func TestEditorService_ReplaceTextRefusesAClosedDocument(t *testing.T) {
	_, _, es, uuids := openInspectedDocs(t, newTestRegistry(), testSpell, 0, proseRegion(proseA, "a helllo here"))
	es.Close(uuids[0])

	_, err := es.ReplaceText(uuids[0], domain.TextEdit{BlockID: proseA, Locator: "content", Quote: "helllo", Grain: domain.GrainWord, Replacement: "hello"})
	if err == nil {
		t.Fatal("a replace against a closed document was accepted")
	}
	if errors.Is(err, block.ErrTextStale) {
		t.Error("a closed document reported as stale; staleness is about text that moved on")
	}
}

// A replace is a document mutation like any other, so the autosave it arms is
// the ordinary one: nothing asks for a flush, and the corrected text reaches
// disk on the debounce the merge reset.
func TestEditorService_AReplacementIsAutosavedLikeAnyOtherEdit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, inspector, es, uuids := openInspectedDocs(t, newTestRegistry(), testSpell, block.DefaultAutosaveDebounce, proseRegion(proseA, "a helllo here"))
		uuid := uuids[0]
		saves := newRecordingSaves()
		es.SetContainerEvents(saves)

		if _, err := es.ReplaceText(uuid, editFor(theMarkOn(t, es, inspector, uuid, proseA), "hello")); err != nil {
			t.Fatalf("ReplaceText: %v", err)
		}

		saves.await(t, 2*block.DefaultAutosaveDebounce)
		doc, err := es.documents.LoadByUUID(uuid)
		if err != nil {
			t.Fatalf("LoadByUUID: %v", err)
		}
		if !strings.Contains(string(doc.Body()), "a hello here") {
			t.Errorf("on-disk body = %q, want the corrected text", string(doc.Body()))
		}
	})
}

// Without a notebook service a notebook does not open, and leaves no session
// behind; with nothing to say which container a uuid names, it opens as no
// container, and its blocks are refused as no container's.
func TestEditorService_OpenRefusesANotebookWithoutItsService(t *testing.T) {
	reg := newTestRegistry()
	chats, notebooks, ds, st := newTestChats(t, reg)
	nb := notebooks.add(t, func(string) map[string]string { return nil })

	unwritable := newTestEditorOver(st, reg, ds, chats, notebooks, 0)
	unwritable.SetNotebooks(nil)
	if err := unwritable.Open(nb); err == nil {
		t.Fatal("a notebook opened without its service")
	}
	if unwritable.sessionFor(nb) != nil {
		t.Error("a session was left behind for the notebook")
	}

	es := NewEditorService(ds, nil, reg, 0).(*editorService)
	if err := es.Open(nb); !errors.Is(err, domain.ErrNotContainer) {
		t.Fatalf("Open = %v, want ErrNotContainer", err)
	}
	if _, err := es.Blocks(nb); !errors.Is(err, domain.ErrNotContainer) {
		t.Errorf("Blocks = %v, want ErrNotContainer", err)
	}
}

// sessionOf is a StateService whose session is session; anything but LoadSession panics.
type sessionOf struct {
	services.StateService
	session domain.Session
}

func (s sessionOf) LoadSession() domain.Session { return s.session }

// sessionHeld is a StateService holding its session in memory; anything but LoadSession and
// UpdateSession panics.
type sessionHeld struct {
	services.StateService
	mu      sync.Mutex
	session domain.Session
}

func (s *sessionHeld) LoadSession() domain.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.session
}

func (s *sessionHeld) UpdateSession(edit func(*domain.Session)) (domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	edit(&s.session)
	return s.session, nil
}

// promptsListed is a PromptList of entries.
type promptsListed []ai.PromptEntry

func (p promptsListed) ListPrompts() []ai.PromptEntry { return p }

// newTabEditor is an editor keeping its tabs in a sessionHeld, opening documents as containers and
// resolving them through NotesSource, and the one node "sieve://"+testContainerUUID, a chat named
// Plans.
func newTabEditor(t *testing.T) (*editorService, *sessionHeld) {
	t.Helper()
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	held := &sessionHeld{}
	es := NewEditorService(ds, held, reg, 0).(*editorService)
	es.SetContainers(services.NewContainers(st, map[string]services.ContainerService{store.TypeDocument: ds}))
	t.Cleanup(es.Stop)
	uri := "sieve://" + testContainerUUID
	es.SetNodes(NewRouter(NewNotesSource(ds, reg), &fakeSource{name: "chats", nodes: map[string]domain.NodeDescriptor{
		uri: {URI: uri, ID: testContainerUUID, Kind: string(domain.ChatKind), Title: "Plans"},
	}}))
	return es, held
}

// A tab opened is named from what it shows: a document from the document, in the mode it was
// last shown in; a prompt from the prompts listed, or for its task when none are; any other
// container from its node. Opening it again makes the tab open active and adds none, and an id
// that resolves to nothing opens nothing.
func TestEditorService_OpenTabNamesTheTabFromWhatItShows(t *testing.T) {
	es, held := newTabEditor(t)
	buffer := newBuffer(t, es.documents)
	if _, err := es.documents.Save(buffer); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		prompts PromptList
		id      string
		want    domain.Tab
	}{
		{"a document", nil, buffer.UUID(), domain.Tab{ID: buffer.UUID(), Kind: string(domain.KindBuffer), Mode: "wysiwyg",
			DisplayName: buffer.Meta().DisplayName(), Status: domain.KindBuffer.FiledStatus()}},
		{"a prompt listed", promptsListed{{ID: "prompt:file", DisplayName: "Filing"}}, "prompt:file",
			domain.Tab{ID: "prompt:file", Kind: string(domain.TabKindPrompt), Mode: "markdown", DisplayName: "Filing", Status: "filed"}},
		{"a prompt with no list", nil, "prompt:file",
			domain.Tab{ID: "prompt:file", Kind: string(domain.TabKindPrompt), Mode: "markdown", DisplayName: "file Prompt", Status: "filed"}},
		{"another container", nil, testContainerUUID, domain.Tab{ID: testContainerUUID, Kind: string(domain.ChatKind), DisplayName: "Plans"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held.session = domain.Session{}
			es.SetPrompts(tc.prompts)
			for range 2 {
				tab, err := es.OpenTab(tc.id)
				tab.LastViewed = 0
				if err != nil || !reflect.DeepEqual(tab, tc.want) {
					t.Fatalf("OpenTab = %+v, %v; want %+v", tab, err, tc.want)
				}
			}
			if session := held.LoadSession(); len(session.Tabs) != 1 || session.ActiveID() != tc.id {
				t.Errorf("the session is %+v", session)
			}
		})
	}

	held.session = domain.Session{}
	if tab, err := es.OpenTab("019ff000-0000-7000-8000-00000000dead"); err == nil {
		t.Errorf("an id naming nothing opened %+v", tab)
	}
	if len(held.LoadSession().Tabs) != 0 {
		t.Errorf("an id naming nothing left the session %+v", held.LoadSession())
	}
}

// Closing tabs keeps the reader on the tab they were reading when it survives, and otherwise
// makes the tab after the closed one active; a session left with no tab is given a new buffer,
// active, which is the tab answered.
func TestEditorService_CloseTabsKeepsTheActiveTabOrFillsAnEmptySession(t *testing.T) {
	es, held := newTabEditor(t)
	held.session = domain.Session{Tabs: []domain.Tab{{ID: "prompt:a"}, {ID: "prompt:b"}, {ID: "prompt:c"}}, ActiveIdx: 1}

	if active, err := es.CloseTabs([]string{"prompt:a"}); err != nil || active.ID != "prompt:b" {
		t.Errorf("closing a tab before the active one: %+v, %v", active, err)
	}
	if active, err := es.CloseTabs([]string{"prompt:b"}); err != nil || active.ID != "prompt:c" || active.LastViewed == 0 {
		t.Errorf("closing the active tab: %+v, %v; want the next tab, stamped viewed", active, err)
	}
	active, err := es.CloseTabs([]string{"prompt:c"})
	if err != nil {
		t.Fatal(err)
	}
	buffer, err := es.documents.LoadByUUID(active.ID)
	if err != nil || buffer.Kind() != domain.KindBuffer {
		t.Fatalf("the emptied session's tab is %+v: %v", active, err)
	}
	if session := held.LoadSession(); len(session.Tabs) != 1 || session.ActiveID() != active.ID {
		t.Errorf("the emptied session is %+v", session)
	}
}

// A tab is the hold: opening a tab holds what it shows, which then loads and refuses a second
// person's Open, and closing the tab lets it go, after which a load holds nothing. A prompt's tab
// holds nothing.
func TestEditorService_ATabHoldsWhatItShowsUntilItCloses(t *testing.T) {
	es, held := newTabEditor(t)
	es.SetEngine(newTestEngine(t, map[string]int{"ai": 1}, 1, services.NewJobTracker(nil)))
	es.ai = &countingFiler{seen: map[string]int{}}
	held.session = domain.Session{Tabs: []domain.Tab{{ID: "prompt:a"}}}
	buffer, err := es.documents.Save(newBuffer(t, es.documents))
	if err != nil {
		t.Fatal(err)
	}
	uuid := buffer.UUID()

	if _, err := es.OpenTab(uuid); err != nil {
		t.Fatal(err)
	}
	content, err := es.Load(uuid)
	if err != nil || content.Container == nil || content.Container.UUID() != uuid || content.Tab.ID != uuid || content.Mode != "wysiwyg" {
		t.Fatalf("Load of the tab's document = %+v, %v", content, err)
	}
	if err := es.Open(uuid); !errors.Is(err, ErrHeld) {
		t.Errorf("a second Open of the held document = %v, want ErrHeld", err)
	}

	if _, err := es.CloseTabs([]string{uuid}); err != nil {
		t.Fatal(err)
	}
	if es.held(uuid) {
		t.Error("the document is still held with its tab closed")
	}
	if _, err := es.Load(uuid); err != nil || es.sessionFor(uuid) != nil {
		t.Errorf("Load with the tab closed = %v, leaving a session %v", err, es.sessionFor(uuid))
	}

	if _, err := es.OpenTab("prompt:a"); err != nil || es.held("prompt:a") {
		t.Errorf("a prompt's tab: %v, held %t", err, es.held("prompt:a"))
	}
}

// What the page records of a tab is the tab's: SetPresenting and SetScroll are kept on it and load
// with it, and Focus makes it the focused container until another tab becomes active.
func TestEditorService_PresentingScrollAndFocusFollowTheTab(t *testing.T) {
	es, held := newTabEditor(t)
	held.session = domain.Session{}
	var uuids []string
	for range 2 {
		buffer, err := es.documents.Save(newBuffer(t, es.documents))
		if err != nil {
			t.Fatal(err)
		}
		uuids = append(uuids, buffer.UUID())
		if _, err := es.OpenTab(buffer.UUID()); err != nil {
			t.Fatal(err)
		}
	}
	first, second := uuids[0], uuids[1]

	es.SetPresenting(second, true)
	es.SetScroll(second, 420)
	if content, err := es.Load(second); err != nil || !content.Tab.Presenting || content.Tab.Scroll != 420 {
		t.Errorf("Load after SetPresenting and SetScroll = %+v, %v; want the tab presenting at 420", content.Tab, err)
	}
	es.SetPresenting("019ff000-0000-7000-8000-00000000dead", true)
	es.SetScroll("019ff000-0000-7000-8000-00000000dead", 10)
	if session := held.LoadSession(); len(session.Tabs) != 2 || session.Tabs[0].Scroll != 0 {
		t.Errorf("SetPresenting and SetScroll of no tab changed the session: %+v", session)
	}

	es.Focus(second)
	if got := es.FocusedDocument(); got != second {
		t.Errorf("FocusedDocument = %q, want %q", got, second)
	}
	if _, err := es.OpenTab(first); err != nil {
		t.Fatal(err)
	}
	if got := es.FocusedDocument(); got != "" {
		t.Errorf("FocusedDocument after another tab became active = %q, want none", got)
	}
}

// A tab moves to the position named, and a move naming no tab or position changes nothing.
func TestEditorService_MoveTabMovesOrRefuses(t *testing.T) {
	es, held := newTabEditor(t)
	for _, tc := range []struct {
		name     string
		from, to int
		want     []string
		refused  bool
	}{
		{"to the front", 2, 0, []string{"prompt:c", "prompt:a", "prompt:b"}, false},
		{"no such tab", 3, 0, []string{"prompt:a", "prompt:b", "prompt:c"}, true},
		{"no such position", 0, 4, []string{"prompt:a", "prompt:b", "prompt:c"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held.session = domain.Session{Tabs: []domain.Tab{{ID: "prompt:a"}, {ID: "prompt:b"}, {ID: "prompt:c"}}}
			err := es.MoveTab(tc.from, tc.to)
			if (err != nil) != tc.refused {
				t.Errorf("MoveTab(%d, %d) = %v", tc.from, tc.to, err)
			}
			var got []string
			for _, tab := range held.LoadSession().Tabs {
				got = append(got, tab.ID)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("tabs %v, want %v", got, tc.want)
			}
		})
	}
}

// The active container is the session's active tab's, and nothing when the session has no tab or
// there is no session.
func TestEditorService_ActiveContainerIsTheSessionsActiveTab(t *testing.T) {
	tabs := []domain.Tab{{ID: "first"}, {ID: "second"}}
	for _, tc := range []struct {
		name  string
		state services.StateService
		want  string
	}{
		{"the active tab", sessionOf{session: domain.Session{Tabs: tabs, ActiveIdx: 1}}, "second"},
		{"no tab", sessionOf{session: domain.Session{ActiveIdx: 0}}, ""},
		{"no session", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es := NewEditorService(nil, tc.state, nil, 0).(*editorService)
			if got := es.ActiveContainer(); got != tc.want {
				t.Errorf("ActiveContainer = %q, want %q", got, tc.want)
			}
		})
	}
}
