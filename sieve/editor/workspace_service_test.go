package editor

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"sieve/ident"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/eventtest"
	"sieve/sieve/services"
	"sieve/store"
)

// NewContainer makes, through the service that owns the kind, a buffer or a chat, untitled, and
// opens neither; a note its service refuses to make (services.ErrNotMadeHere), a kind no service
// owns is ErrNoService, and nothing is made.
func TestWorkspaceService_NewContainerMakesWhatThePageCanMake(t *testing.T) {
	reg := newTestRegistry()
	chats, notebooks, ds, st := newTestChats(t, reg)
	es := newTestEditorOver(st, reg, ds, chats, notebooks, 0)
	ws := workspaceOver(es)
	for _, tc := range []struct {
		kind   domain.ContainerKind
		called string
		err    error
	}{
		{domain.KindBuffer, "Untitled 1", nil},
		{domain.ChatKind, "Untitled chat", nil},
		{domain.KindNote, "", services.ErrNotMadeHere},
		{domain.KindLive, "", ErrNoService},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			made, err := ws.NewContainer(tc.kind)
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
			if stored, err := ws.stored(made.UUID()); err != nil || stored.Kind() != tc.kind {
				t.Errorf("stored as %v, %v", stored, err)
			}
			if es.instanceFor(made.UUID()) != nil {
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
func TestWorkspaceService_RenameRenamesTheContainerAndItsTab(t *testing.T) {
	reg := newTestRegistry()
	chats, notebooks, ds, st := newTestChats(t, reg)
	es := newTestEditorOver(st, reg, ds, chats, notebooks, 0)
	state, err := services.NewStateService(st, "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ws := workspaceOver(es, func(w *WorkspaceWiring) { w.State = state })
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
		{"a buffer named blank", buffer.UUID(), " ", domain.RefusalBlankName, ""},
		{"a notebook named by hand", nb, "Mine", nil, "Mine"},
		{"nothing", ident.New(), "x", domain.ErrNotContainer, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := state.UpdateSession(func(session *domain.Session) {
				session.Tabs = []domain.Tab{{ID: tc.uuid, DisplayName: "Before"}}
			}); err != nil {
				t.Fatal(err)
			}
			renamed, err := ws.Rename(tc.uuid, tc.to)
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
func TestWorkspaceService_SetUserIntentIsADocumentsAlone(t *testing.T) {
	reg := newTestRegistry()
	chats, notebooks, ds, st := newTestChats(t, reg)
	ws := workspaceOver(newTestEditorOver(st, reg, ds, chats, notebooks, 0))
	chat := newChat(t, chats)
	buffer := newBuffer(t, ds)
	for _, tc := range []struct {
		name, uuid string
		intent     domain.UserIntent
		err        error
	}{
		{"a document kept", buffer.UUID(), "keep", nil},
		{"a document cleared", buffer.UUID(), "", nil},
		{"a chat", chat.UUID(), "trash", domain.ErrNotADocument},
		{"nothing", ident.New(), "keep", domain.ErrNotContainer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			marked, err := ws.SetUserIntent(tc.uuid, tc.intent)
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
			if marked.UUID() != tc.uuid || domain.UserIntent(got) != tc.intent {
				t.Errorf("marked %s, stored intent %q; want %s with %q", marked.UUID(), got, tc.uuid, tc.intent)
			}
		})
	}
}

// Delete removes a container through the service that owns its kind and then ends the session
// holding it open, writing nothing: a debounced save that was owed never writes the container back.
// A delete the service refuses, and a uuid naming no container, end nothing.
func TestWorkspaceService_DeleteEndsTheSessionOnlyOnceTheContainerIsGone(t *testing.T) {
	reg := newTestRegistry()
	synctest.Test(t, func(t *testing.T) {
		chats, notebooks, ds, st := newTestChats(t, reg)
		es := newTestEditorOver(st, reg, ds, chats, notebooks, time.Second)
		ws := workspaceOver(es)
		writes := newHeardContainers()
		es.events.Subscribe(writes)
		uuid := newBuffer(t, ds).UUID()
		if err := es.Open(uuid); err != nil {
			t.Fatal(err)
		}
		if err := es.UpdateMarkdown(uuid, "# Edited\n"); err != nil {
			t.Fatal(err)
		}
		if err := ws.Delete(ident.New()); !errors.Is(err, domain.ErrNotContainer) || es.instanceFor(uuid) == nil {
			t.Fatalf("Delete of nothing: %v, and the open instance ended: %v", err, es.instanceFor(uuid) == nil)
		}
		nb := notebooks.add(t, func(string) map[string]string { return domain.NotebookFacts{Title: "Ideas"}.Meta() })
		if err := es.Open(nb); err != nil {
			t.Fatal(err)
		}
		stillOffered := errors.New("still offered")
		notebooks.refuse = stillOffered
		if err := ws.Delete(nb); !errors.Is(err, stillOffered) || es.instanceFor(nb) == nil {
			t.Fatalf("a refused Delete: %v, and its open instance ended: %v", err, es.instanceFor(nb) == nil)
		}
		notebooks.refuse = nil
		for _, gone := range []string{nb, uuid} {
			if err := ws.Delete(gone); err != nil {
				t.Fatalf("Delete: %v", err)
			}
			if es.instanceFor(gone) != nil {
				t.Error("the session outlived its container")
			}
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if _, err := ds.LoadByUUID(uuid); !errors.Is(err, domain.ErrNotContainer) {
			t.Errorf("after Delete the document loads: %v", err)
		}
		written := slices.DeleteFunc(writes.lines(), func(line string) bool {
			return line != string(domain.ChangeContent) && !strings.HasPrefix(line, "deleted ")
		})
		if !slices.Equal(written, []string{"deleted buffer"}) {
			t.Errorf("heard %v written, want the deletion alone", written)
		}
	})
}

// NameNow names a container of any kind on demand: a document by the editor's own metadata job,
// any other kind by the namer registered for it. Each refusal says itself in words, Refusal's, and
// wraps why: no container, a kind nothing names, or what the kind's namer refused with.
func TestWorkspaceService_NameNowAsksWhoeverNamesTheKind(t *testing.T) {
	reg := newTestRegistry()
	synctest.Test(t, func(t *testing.T) {
		chats, notebooks, ds, st := newTestChats(t, reg)
		es := newTestEditorOver(st, reg, ds, chats, notebooks, 0)
		es.engine = newTestEngine(t, nil, 1, services.NewJobTracker(nil))
		filer := &recordingFiler{seen: map[string]int{}, release: make(chan struct{})}
		close(filer.release)
		es.ai = filer
		namer := &namerAsked{}
		ws := workspaceOver(es, func(w *WorkspaceWiring) {
			w.Namers = map[domain.ContainerKind]domain.ContainerNamer{domain.ChatKind: namer}
		})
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
			err := ws.NameNow(context.Background(), tc.uuid)
			if !errors.Is(err, tc.err) || (tc.err == nil && err != nil) {
				t.Errorf("%s: NameNow = %v, want %v", tc.name, err, tc.err)
				continue
			}
			if err != nil && (err.Error() != tc.says || ws.Refusal(err) != tc.says) {
				t.Errorf("%s: says %q and Refusal %q, want %q", tc.name, err.Error(), ws.Refusal(err), tc.says)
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

// sessionHeld is a StateService holding its session in memory; anything but LoadSession,
// UpdateSession and UpdateTab panics.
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

func (s *sessionHeld) UpdateTab(id string, change func(*domain.Tab)) error {
	_, err := s.UpdateSession(func(session *domain.Session) {
		for i := range session.Tabs {
			if session.Tabs[i].ID == id {
				change(&session.Tabs[i])
			}
		}
	})
	return err
}

// tabA, tabB and tabC are the nodes newTabWorkspace resolves beside the chat Plans: tabs that
// hold what they show and file nothing on close.
const (
	tabA = "019ff000-0000-7000-8000-00000000000a"
	tabB = "019ff000-0000-7000-8000-00000000000b"
	tabC = "019ff000-0000-7000-8000-00000000000c"
)

// nodeTabs is a tab for each of ids, showing the node of newTabWorkspace it names.
func nodeTabs(ids ...string) []domain.Tab {
	tabs := make([]domain.Tab, 0, len(ids))
	for _, id := range ids {
		tabs = append(tabs, domain.Tab{ID: id, Kind: domain.ChatKind})
	}
	return tabs
}

// newTabWorkspace is a workspace keeping its tabs in a sessionHeld, and its editor, opening
// documents as containers and resolving them through NotesSource, and the nodes
// "sieve://"+testContainerUUID, a chat named Plans, and tabA, tabB and tabC, named A, B and C.
func newTabWorkspace(t *testing.T) (*editorService, *workspaceService, *sessionHeld) {
	t.Helper()
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	held := &sessionHeld{}
	nodes := map[string]domain.NodeDescriptor{}
	for id, title := range map[string]string{testContainerUUID: "Plans", tabA: "A", tabB: "B", tabC: "C"} {
		uri := "sieve://" + id
		nodes[uri] = domain.NodeDescriptor{URI: uri, ID: id, Kind: string(domain.ChatKind), Title: title}
	}
	es := NewEditorService(EditorWiring{Events: storeEvents.of(st), Documents: ds, State: held, Registry: reg,
		Containers: services.NewContainers(st, map[string]services.ContainerService{store.TypeDocument: ds}),
		Nodes:      NewRouter(NewNotesSource(ds, reg), &fakeSource{name: "chats", nodes: nodes})}).(*editorService)
	t.Cleanup(es.Stop)
	return es, workspaceOver(es), held
}

// A tab opened is named from what it shows: a document from the document, in the mode it was
// last shown in; any other container from its node. Opening it again makes the tab open active and adds none, and the
// session answered is the one stored. An id that resolves to nothing opens nothing.
func TestWorkspaceService_OpenTabNamesTheTabFromWhatItShows(t *testing.T) {
	es, ws, held := newTabWorkspace(t)
	buffer := newBuffer(t, es.documents)
	if _, err := es.documents.Save(buffer); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		id   string
		want PageTab
	}{
		{"a document", buffer.UUID(), PageTab{ID: buffer.UUID(), Kind: domain.KindBuffer, Mode: domain.ModeWysiwyg,
			Name: buffer.Meta().DisplayName(), Status: domain.StatusUnfiled}},
		{"another container", testContainerUUID, PageTab{ID: testContainerUUID, Kind: domain.ChatKind, Name: "Plans"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held.session = domain.Session{}
			for range 2 {
				session, err := ws.OpenTab(tc.id)
				if err != nil || len(session.Tabs) != 1 || session.Active != tc.id {
					t.Fatalf("OpenTab = %+v, %v; want the one tab of %s, active", session, err, tc.id)
				}
				tab := session.Tabs[0]
				tab.LastViewed = 0
				if !reflect.DeepEqual(tab, tc.want) {
					t.Fatalf("OpenTab's tab = %+v; want %+v", tab, tc.want)
				}
			}
			if session := held.LoadSession(); len(session.Tabs) != 1 || session.ActiveID() != tc.id {
				t.Errorf("the session is %+v", session)
			}
		})
	}

	held.session = domain.Session{}
	if session, err := ws.OpenTab("019ff000-0000-7000-8000-00000000dead"); err == nil {
		t.Errorf("an id naming nothing opened %+v", session)
	}
	if len(held.LoadSession().Tabs) != 0 {
		t.Errorf("an id naming nothing left the session %+v", held.LoadSession())
	}
}

// Closing tabs keeps the reader on the tab they were reading when it survives, and otherwise
// makes the tab after the closed one active; a session left with no tab is given a new buffer,
// active and told as made, which is the tab answered.
func TestWorkspaceService_CloseTabsKeepsTheActiveTabOrFillsAnEmptySession(t *testing.T) {
	es, ws, held := newTabWorkspace(t)
	held.session = domain.Session{Tabs: nodeTabs(tabA, tabB, tabC), ActiveIdx: 1}

	if session, err := ws.CloseTabs([]string{tabA}); err != nil || session.Active != tabB || len(session.Tabs) != 2 {
		t.Errorf("closing a tab before the active one: %+v, %v", session, err)
	}
	if session, err := ws.CloseTabs([]string{tabB}); err != nil || session.Active != tabC || session.Tabs[0].LastViewed == 0 {
		t.Errorf("closing the active tab: %+v, %v; want the next tab, stamped viewed", session, err)
	}
	told := newHeardContainers()
	told.peek = func(uuid string) string { return uuid }
	es.events.Subscribe(told)
	session, err := ws.CloseTabs([]string{tabC})
	if err != nil || len(session.Tabs) != 1 {
		t.Fatalf("closing the last tab answered %+v, %v", session, err)
	}
	buffer, err := es.documents.LoadByUUID(session.Active)
	if err != nil || buffer.Kind() != domain.KindBuffer || session.Tabs[0].Kind != domain.KindBuffer {
		t.Fatalf("the emptied session is %+v: %v", session, err)
	}
	if stored := held.LoadSession(); len(stored.Tabs) != 1 || stored.ActiveID() != session.Active {
		t.Errorf("the emptied session is stored as %+v", stored)
	}
	if !slices.ContainsFunc(told.lines(), func(line string) bool { return strings.HasSuffix(line, " created "+session.Active) }) {
		t.Errorf("told %q, want the new buffer told as made", told.lines())
	}
}

// A tab is the hold: opening a tab holds what it shows, which then loads and refuses a second
// person's Open, and closing the tab lets it go, after which a load holds nothing. A node's tab
// holds its node as any tab does.
func TestWorkspaceService_ATabHoldsWhatItShowsUntilItCloses(t *testing.T) {
	es, ws, held := newTabWorkspace(t)
	es.engine = newTestEngine(t, map[string]int{"ai": 1}, 1, services.NewJobTracker(nil))
	es.ai = &countingFiler{seen: map[string]int{}}
	held.session = domain.Session{Tabs: nodeTabs(tabA)}
	buffer, err := es.documents.Save(newBuffer(t, es.documents))
	if err != nil {
		t.Fatal(err)
	}
	uuid := buffer.UUID()

	if _, err := ws.OpenTab(uuid); err != nil {
		t.Fatal(err)
	}
	content, err := es.Load(uuid)
	if err != nil || content.Container == nil || content.Container.UUID() != uuid || content.Tab.ID != uuid || content.Mode != "wysiwyg" {
		t.Fatalf("Load of the tab's document = %+v, %v", content, err)
	}
	if err := es.Open(uuid); !errors.Is(err, ErrHeld) {
		t.Errorf("a second Open of the held document = %v, want ErrHeld", err)
	}

	if _, err := ws.CloseTabs([]string{uuid}); err != nil {
		t.Fatal(err)
	}
	if es.held(uuid) {
		t.Error("the document is still held with its tab closed")
	}
	if _, err := es.Load(uuid); err != nil || es.instanceFor(uuid) != nil {
		t.Errorf("Load with the tab closed = %v, leaving a session %v", err, es.instanceFor(uuid))
	}

	if _, err := ws.OpenTab(tabA); err != nil || !es.held(tabA) {
		t.Errorf("a node's tab: %v, held %t", err, es.held(tabA))
	}
	if _, err := ws.CloseTabs([]string{tabA}); err != nil || es.held(tabA) {
		t.Errorf("a node's tab closed: %v, held %t", err, es.held(tabA))
	}
}

// What the page records of a tab is the tab's: SetPresenting and SetScroll are kept on it, load
// with it and are in the session they answer, and Focus makes it the focused container until the
// page activates another tab.
func TestWorkspaceService_PresentingScrollAndFocusFollowTheTab(t *testing.T) {
	es, ws, held := newTabWorkspace(t)
	held.session = domain.Session{}
	var uuids []string
	for range 2 {
		buffer, err := es.documents.Save(newBuffer(t, es.documents))
		if err != nil {
			t.Fatal(err)
		}
		uuids = append(uuids, buffer.UUID())
		if _, err := ws.OpenTab(buffer.UUID()); err != nil {
			t.Fatal(err)
		}
	}
	first, second := uuids[0], uuids[1]

	ws.SetPresenting(second, true)
	if answered := ws.SetScroll(second, 420); !answered.Tabs[1].Presenting || answered.Tabs[1].Scroll != 420 {
		t.Errorf("SetScroll answered %+v; want the tab presenting at 420", answered.Tabs[1])
	}
	if content, err := es.Load(second); err != nil || !content.Tab.Presenting || content.Tab.Scroll != 420 {
		t.Errorf("Load after SetPresenting and SetScroll = %+v, %v; want the tab presenting at 420", content.Tab, err)
	}
	ws.SetPresenting("019ff000-0000-7000-8000-00000000dead", true)
	ws.SetScroll("019ff000-0000-7000-8000-00000000dead", 10)
	if session := held.LoadSession(); len(session.Tabs) != 2 || session.Tabs[0].Scroll != 0 {
		t.Errorf("SetPresenting and SetScroll of no tab changed the session: %+v", session)
	}

	ws.Focus(second)
	if got := es.FocusedDocument(); got != second {
		t.Errorf("FocusedDocument = %q, want %q", got, second)
	}
	if _, err := ws.Activate(first); err != nil {
		t.Fatal(err)
	}
	if got := es.FocusedDocument(); got != "" {
		t.Errorf("FocusedDocument after another tab was activated = %q, want none", got)
	}
}

// A tab moves to the position named, and a move naming no tab or position changes nothing.
func TestWorkspaceService_MoveTabMovesOrRefuses(t *testing.T) {
	_, ws, held := newTabWorkspace(t)
	for _, tc := range []struct {
		name     string
		from, to int
		want     []string
		refused  bool
	}{
		{"to the front", 2, 0, []string{tabC, tabA, tabB}, false},
		{"no such tab", 3, 0, []string{tabA, tabB, tabC}, true},
		{"no such position", 0, 4, []string{tabA, tabB, tabC}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held.session = domain.Session{Tabs: nodeTabs(tabA, tabB, tabC)}
			session, err := ws.MoveTab(tc.from, tc.to)
			if (err != nil) != tc.refused {
				t.Errorf("MoveTab(%d, %d) = %v", tc.from, tc.to, err)
			}
			if !tc.refused {
				var answered []string
				for _, tab := range session.Tabs {
					answered = append(answered, tab.ID)
				}
				if !slices.Equal(answered, tc.want) {
					t.Errorf("MoveTab answered tabs %v, want %v", answered, tc.want)
				}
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

// The active container is the page's to state: a session's active tab, restored or opened,
// makes nothing active, and Activate makes its tab the session's active one and its container
// active, telling the editor again when the tab was active already. A tab no session shows is
// refused, telling the editor nothing, and closing the active container's tab leaves nothing
// active.
func TestWorkspaceService_TheActiveContainerIsThePagesToState(t *testing.T) {
	es, ws, held := newTabWorkspace(t)
	held.session = domain.Session{Tabs: nodeTabs(tabA, tabB, tabC), ActiveIdx: 1}
	activate := func(id string) func() error {
		return func() error {
			session, err := ws.Activate(id)
			if err == nil && session.Active != id {
				t.Errorf("Activate(%s) answered %+v", id, session)
			}
			return err
		}
	}
	for _, step := range []struct {
		name    string
		do      func() error
		want    string
		session string
		refused error
	}{
		{"a restored session", func() error { return nil }, "", tabB, nil},
		{"a tab opened", func() error { _, err := ws.OpenTab(tabA); return err }, "", tabA, nil},
		{"a tab activated", activate(tabC), tabC, tabC, nil},
		{"the editor told the tab is hidden", func() error { es.Hide(tabC); return nil }, "", tabC, nil},
		{"the active tab activated again", activate(tabC), tabC, tabC, nil},
		{"a tab no session shows", activate("019ff000-0000-7000-8000-00000000000f"), tabC, tabC, ErrNoTab},
		{"another tab closed", func() error { _, err := ws.CloseTabs([]string{tabB}); return err }, tabC, tabC, nil},
		{"its tab closed", func() error { _, err := ws.CloseTabs([]string{tabC}); return err }, "", tabA, nil},
	} {
		if err := step.do(); !errors.Is(err, step.refused) {
			t.Errorf("%s: %v, want %v", step.name, err, step.refused)
		}
		if got := es.ActiveContainer(); got != step.want {
			t.Errorf("after %s, ActiveContainer = %q, want %q", step.name, got, step.want)
		}
		if got := held.LoadSession().ActiveID(); got != step.session {
			t.Errorf("after %s, the session's active tab is %q, want %q", step.name, got, step.session)
		}
	}
}

// Activate stamps a tab viewed only when it was not the active one already, so stating the tab
// shown again writes nothing.
func TestWorkspaceService_ActivateStampsOnlyATabThatWasNotActive(t *testing.T) {
	_, ws, held := newTabWorkspace(t)
	held.session = domain.Session{Tabs: []domain.Tab{{ID: tabA, Kind: domain.ChatKind, LastViewed: 1}, {ID: tabB, Kind: domain.ChatKind, LastViewed: 2}}, ActiveIdx: 1}
	if _, err := ws.Activate(tabB); err != nil {
		t.Fatal(err)
	}
	if got := held.LoadSession().Tabs[1].LastViewed; got != 2 {
		t.Errorf("the active tab activated again is stamped %d", got)
	}
	if _, err := ws.Activate(tabA); err != nil {
		t.Fatal(err)
	}
	if got := held.LoadSession().Tabs[0].LastViewed; got <= 2 {
		t.Errorf("a tab made active is stamped %d", got)
	}
}

// Session is the session as the page paints it: every tab in order with its kind and mode, a
// document's tab named, filed and intended as its document is stored now, the active tab's id,
// and the panels and their sizes.
func TestWorkspaceService_SessionIsWhatThePagePaints(t *testing.T) {
	es, ws, held := newTabWorkspace(t)
	buffer, err := es.documents.Save(newBuffer(t, es.documents))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := es.documents.Rename(buffer.UUID(), "Plans"); err != nil {
		t.Fatal(err)
	}
	keep := domain.IntentKeep
	if _, err := es.documents.SetUserIntent(buffer.UUID(), keep); err != nil {
		t.Fatal(err)
	}
	held.session = domain.Session{
		Tabs: []domain.Tab{
			{ID: testContainerUUID, Kind: domain.ChatKind, DisplayName: "Plans", Scroll: 7},
			{ID: buffer.UUID(), Kind: domain.KindBuffer, Mode: domain.ModeMarkdown, DisplayName: "Untitled", Presenting: true, LastViewed: 9},
		},
		ActiveIdx:   1,
		ShowSidebar: true, ShowAskPanel: true,
		SidebarWidth: 250, MetaWidth: 300, AskPanelHeight: 220,
	}
	want := PageSession{
		Revision: 1,
		Tabs: []PageTab{
			{ID: testContainerUUID, Kind: domain.ChatKind, Name: "Plans", Scroll: 7},
			{ID: buffer.UUID(), Kind: domain.KindBuffer, Name: "Plans", Status: domain.StatusUnfiled, Intent: domain.IntentKeep,
				Mode: domain.ModeMarkdown, Presenting: true, LastViewed: 9},
		},
		Active: buffer.UUID(),
		Panels: PagePanels{Sidebar: true, AskPanel: true},
		Sizes:  domain.PanelSizes{SidebarWidth: 250, MetaWidth: 300, AskPanelHeight: 220},
	}
	if got := ws.Session(); !reflect.DeepEqual(got, want) {
		t.Errorf("Session = %+v\nwant %+v", got, want)
	}
	held.session = domain.Session{}
	if got := ws.Session(); got.Tabs == nil || len(got.Tabs) != 0 || got.Active != "" {
		t.Errorf("an empty session is %+v, want no tab, never nil", got)
	}
}

// Each write of the session is published as the page paints it, naming the parts it changed (none
// named is an empty list, never none at all), numbered as the first session handed out.
func TestWorkspaceService_PublishesEachSessionWrite(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after domain.Session
		parts []domain.SessionPart
	}{
		{"a write that changed nothing", domain.Session{}, []domain.SessionPart{}},
		{"a panel shown", domain.Session{ShowSidebar: true}, []domain.SessionPart{domain.SessionPanels}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := newTestRegistry()
			ds, st := newTestDocumentService(t, reg)
			ws := workspaceOver(newTestEditor(t, reg, ds, st, 0))
			heard := &eventtest.Recorder{}
			ws.events.Subscribe(heard)
			ws.events.Publish(services.SessionWritten{After: tc.after})
			want := SessionUpdated{Parts: tc.parts, Session: ws.pageSessionOf(tc.after)}
			want.Session.Revision = 1
			if got := (eventtest.Of[SessionUpdated]{Recorder: heard}).All(); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
				t.Errorf("published %+v, want %+v", got, want)
			}
		})
	}
}

// The panels are the session's: TogglePanel, Resize and ShowSettingsPanel change them as the
// StateService keeping the session changes them, and with no session kept each is refused.
func TestWorkspaceService_ThePanelsAreTheSessions(t *testing.T) {
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	state, err := services.NewStateService(st, "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ws := workspaceOver(NewEditorService(EditorWiring{Events: storeEvents.of(st), Documents: ds, Registry: reg}).(*editorService))
	kept := workspaceOver(NewEditorService(EditorWiring{Events: storeEvents.of(st), Documents: ds, State: state, Registry: reg}).(*editorService))
	for _, tc := range []struct {
		name     string
		change   func(ws *workspaceService) (PageSession, error)
		shown    func(domain.Session) bool
		answered func(PageSession) bool
	}{
		{"a panel toggled", func(ws *workspaceService) (PageSession, error) { return ws.TogglePanel(domain.PanelAskPanel) },
			func(s domain.Session) bool { return s.ShowAskPanel }, func(s PageSession) bool { return s.Panels.AskPanel }},
		{"the panels resized", func(ws *workspaceService) (PageSession, error) { return ws.Resize(domain.PanelSizes{MetaWidth: 321}) },
			func(s domain.Session) bool { return s.MetaWidth == 321 }, func(s PageSession) bool { return s.Sizes.MetaWidth == 321 }},
		{"a settings panel shown", func(ws *workspaceService) (PageSession, error) { return ws.ShowSettingsPanel("ink") },
			func(s domain.Session) bool { return s.LastSettingsPanel == "ink" }, func(PageSession) bool { return true }},
		{"a folder expanded", func(ws *workspaceService) (PageSession, error) { return ws.SetFolderOpen("work", true) },
			func(s domain.Session) bool { return s.FolderOpen("work") }, func(PageSession) bool { return true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.change(ws); !errors.Is(err, errNoSession) {
				t.Errorf("with no session kept: %v, want errNoSession", err)
			}
			if tc.shown(state.LoadSession()) {
				t.Fatal("the session shows the change before it is made")
			}
			answered, err := tc.change(kept)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.shown(state.LoadSession()) || !tc.answered(answered) {
				t.Errorf("the session kept is %+v, answered %+v", state.LoadSession(), answered)
			}
		})
	}
}

// newKeptWorkspace is a workspace keeping its session in a StateService over the store its
// editor's documents are kept in, the editor resolving documents and the nodes tabA, tabB and tabC
// (newTabWorkspace), and what the store's event bus carries recorded from the start.
func newKeptWorkspace(t *testing.T) (*editorService, *workspaceService, services.StateService, *eventtest.Recorder) {
	t.Helper()
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	state, err := services.NewStateService(st, "", nil, storeEvents.of(st))
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]domain.NodeDescriptor{}
	for id, title := range map[string]string{tabA: "A", tabB: "B", tabC: "C"} {
		uri := "sieve://" + id
		nodes[uri] = domain.NodeDescriptor{URI: uri, ID: id, Kind: string(domain.ChatKind), Title: title}
	}
	chats, err := services.NewChatService(st, block.NewChatCodec(reg), storeEvents.of(st))
	if err != nil {
		t.Fatal(err)
	}
	es := newTestEditorOver(st, reg, ds, chats, newFakeNotebooks(t, st), 0, func(w *EditorWiring) {
		w.State = state
		w.Nodes = NewRouter(NewNotesSource(ds, reg), &fakeSource{name: "chats", nodes: nodes})
	})
	t.Cleanup(es.Stop)
	heard := &eventtest.Recorder{}
	es.events.Subscribe(heard)
	return es, workspaceOver(es), state, heard
}

// storedBuffer is a new buffer, stored, and its uuid.
func storedBuffer(t *testing.T, ds *services.DocumentService) string {
	t.Helper()
	buffer, err := ds.Save(newBuffer(t, ds))
	if err != nil {
		t.Fatal(err)
	}
	return buffer.UUID()
}

// Every session the workspace hands out, answered or published, is numbered after every one
// handed out before it: a write's publication after the answer read before it, and the answer of
// the call that wrote after its publication.
func TestWorkspaceService_EverySessionHandedOutIsNumberedLater(t *testing.T) {
	_, ws, _, heard := newKeptWorkspace(t)
	published := eventtest.Of[SessionUpdated]{Recorder: heard}
	read := ws.Session()
	answered, err := ws.TogglePanel(domain.PanelAskPanel)
	if err != nil {
		t.Fatal(err)
	}
	told := published.Take()
	if len(told) != 1 {
		t.Fatalf("published %d sessions for one write, want 1", len(told))
	}
	if !(read.Revision < told[0].Session.Revision && told[0].Session.Revision < answered.Revision) {
		t.Errorf("revisions read %d, published %d, answered %d; want each greater than the one before",
			read.Revision, told[0].Session.Revision, answered.Revision)
	}
	if again := ws.Session(); again.Revision <= answered.Revision {
		t.Errorf("a session read again is numbered %d, after %d", again.Revision, answered.Revision)
	}
}

// A write of a container a tab shows is published as the session the page paints, its tabs the
// part changed, when it changes what the tab shows, and not otherwise; a write of a container no
// tab shows is not published.
func TestWorkspaceService_ATabShowsItsContainerAsWritten(t *testing.T) {
	es, ws, state, heard := newKeptWorkspace(t)
	shown, unshown := storedBuffer(t, es.documents), storedBuffer(t, es.documents)
	if _, err := ws.OpenTab(shown); err != nil {
		t.Fatal(err)
	}
	ws.Session()
	published := eventtest.Of[SessionUpdated]{Recorder: heard}
	published.Take()
	for _, step := range []struct {
		name  string
		write func() error
		// want is the tab as the session published shows it; nil when none is published.
		want func(PageTab) bool
	}{
		{"the tab's container renamed", func() error { return errOf(es.documents.Rename(shown, "Plans")) },
			func(tab PageTab) bool { return tab.Name == "Plans" }},
		{"its content saved", func() error {
			doc, err := es.documents.LoadByUUID(shown)
			if err != nil {
				return err
			}
			doc.SetBody([]byte("# Written\n"))
			return errOf(es.documents.Save(doc))
		}, nil},
		{"its intent declared", func() error { return errOf(es.documents.SetUserIntent(shown, domain.IntentKeep)) },
			func(tab PageTab) bool { return tab.Intent == domain.IntentKeep }},
		{"a container no tab shows renamed", func() error { return errOf(es.documents.Rename(unshown, "Elsewhere")) }, nil},
	} {
		if err := step.write(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		told := published.Take()
		if step.want == nil {
			if len(told) != 0 {
				t.Errorf("%s: published %+v, want nothing", step.name, told)
			}
			continue
		}
		if len(told) != 1 || !slices.Equal(told[0].Parts, []domain.SessionPart{domain.SessionTabs}) ||
			len(told[0].Session.Tabs) != 1 || !step.want(told[0].Session.Tabs[0]) {
			t.Errorf("%s: published %+v, want the tab as written, once", step.name, told)
		}
	}
	if tabs := state.LoadSession().Tabs; len(tabs) != 1 || tabs[0].ID != shown {
		t.Errorf("the session stored is %+v", tabs)
	}
}

// A container removed closes every tab showing it, as closing the tab does but filing nothing,
// whether its service removed it alone or the workspace's Delete did: the person's hold is let go,
// the container is shown no longer, and a session left with no tab is given a new buffer.
func TestWorkspaceService_ARemovedContainersTabCloses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		es, ws, state, _ := newKeptWorkspace(t)
		es.engine = newTestEngine(t, map[string]int{"ai": 1}, 1, services.NewJobTracker(nil))
		filer := &countingFiler{seen: map[string]int{}}
		es.ai = filer
		first, second, third := storedBuffer(t, es.documents), storedBuffer(t, es.documents), storedBuffer(t, es.documents)
		for _, uuid := range []string{first, second, third} {
			if _, err := ws.OpenTab(uuid); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := ws.Activate(first); err != nil {
			t.Fatal(err)
		}
		for _, step := range []struct {
			name   string
			uuid   string
			remove func(uuid string) error
			tabs   []string
		}{
			{"removed by its service", first, es.documents.Delete, []string{second, third}},
			{"removed through the workspace", second, ws.Delete, []string{third}},
			{"the last tab's container removed", third, es.documents.Delete, nil},
		} {
			if err := step.remove(step.uuid); err != nil {
				t.Fatalf("%s: %v", step.name, err)
			}
			session := state.LoadSession()
			var tabs []string
			for _, tab := range session.Tabs {
				tabs = append(tabs, tab.ID)
			}
			if step.tabs == nil {
				if len(tabs) != 1 || slices.Contains([]string{first, second, third}, tabs[0]) || !es.held(tabs[0]) {
					t.Errorf("%s: the session is %v, want one new buffer, held", step.name, tabs)
				}
			} else if !slices.Equal(tabs, step.tabs) || session.ActiveID() != step.tabs[0] {
				t.Errorf("%s: the tabs are %v, active %s; want %v, the first active", step.name, tabs, session.ActiveID(), step.tabs)
			}
			if es.held(step.uuid) || es.instanceFor(step.uuid) != nil || es.ActiveContainer() == step.uuid {
				t.Errorf("%s: the editor still holds or shows it", step.name)
			}
		}
		synctest.Wait()
		filer.mu.Lock()
		defer filer.mu.Unlock()
		if len(filer.seen) != 0 {
			t.Errorf("filed %v, want nothing filed", filer.seen)
		}
	})
}

// A folder's delete closes the tab of every note in it, and the person stays on the tab they were on
// when it is none of those, and on one that is left when it is.
func TestWorkspaceService_ADeletedFoldersTabsClose(t *testing.T) {
	for _, tc := range []struct {
		name   string
		strip  []string
		active string
		left   []string
		after  string
	}{
		{"reading a note outside it", []string{"doomed one", "reading", "trailing"}, "reading", []string{"reading", "trailing"}, "reading"},
		{"reading a note in it", []string{"reading", "doomed one", "doomed two"}, "doomed two", []string{"reading"}, "reading"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es, ws, state, _ := newKeptWorkspace(t)
			ids, names := map[string]string{}, map[string]string{}
			for _, name := range tc.strip {
				id := storedBuffer(t, es.documents)
				ids[name], names[id] = id, name
				if strings.HasPrefix(name, "doomed") {
					if _, err := es.documents.File(id); err != nil {
						t.Fatal(err)
					}
					if _, err := es.documents.Rename(id, name); err != nil {
						t.Fatal(err)
					}
					if _, err := es.documents.Move(id, "Doomed"); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := ws.OpenTab(id); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := ws.Activate(ids[tc.active]); err != nil {
				t.Fatal(err)
			}
			if err := es.documents.DeleteFolder("Doomed"); err != nil {
				t.Fatal(err)
			}
			session := state.LoadSession()
			var left []string
			for _, tab := range session.Tabs {
				left = append(left, names[tab.ID])
			}
			if !slices.Equal(left, tc.left) || names[session.ActiveID()] != tc.after {
				t.Errorf("the tabs are %q, active %q; want %q, active %q", left, names[session.ActiveID()], tc.left, tc.after)
			}
		})
	}
}

// An empty session is filled with a buffer made for it, and a session that has a tab is left as
// it is, with no buffer made.
func TestWorkspaceService_FillsOnlyAnEmptySession(t *testing.T) {
	es, ws, state, _ := newKeptWorkspace(t)
	if _, err := state.UpdateSession(func(s *domain.Session) { s.Tabs = nodeTabs(tabA) }); err != nil {
		t.Fatal(err)
	}
	buffers := func() int {
		listed, err := es.documents.Buffers()
		if err != nil {
			t.Fatal(err)
		}
		return len(listed)
	}
	before := buffers()
	if session, err := ws.fillEmptySession(); err != nil || len(session.Tabs) != 1 || session.Tabs[0].ID != tabA {
		t.Errorf("a session with a tab filled as %+v, %v", session, err)
	}
	if got := buffers(); got != before {
		t.Errorf("%d buffers stored, want %d: one was made for a session that has a tab", got, before)
	}
	if _, err := state.UpdateSession(func(s *domain.Session) { s.Tabs = nil }); err != nil {
		t.Fatal(err)
	}
	if session, err := ws.fillEmptySession(); err != nil || len(session.Tabs) != 1 || !es.held(session.Tabs[0].ID) || buffers() != before+1 {
		t.Errorf("an empty session filled as %+v, %v", session, err)
	}
}

// As a Lifecycle the workspace takes the person's hold on what each restored tab shows, and
// leaves a tab whose container will not open unheld.
func TestWorkspaceService_StartHoldsEveryRestoredTab(t *testing.T) {
	es, ws, state, _ := newKeptWorkspace(t)
	buffer := storedBuffer(t, es.documents)
	gone := ident.New()
	if _, err := state.UpdateSession(func(s *domain.Session) {
		s.Tabs = []domain.Tab{{ID: buffer, Kind: domain.KindBuffer}, {ID: tabA, Kind: domain.ChatKind}, {ID: gone, Kind: domain.KindBuffer}}
	}); err != nil {
		t.Fatal(err)
	}
	if err := ws.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !es.held(buffer) || !es.held(tabA) || es.instanceFor(gone) != nil {
		t.Errorf("held: the buffer %v, the node %v; open: the tab of nothing %v", es.held(buffer), es.held(tabA), es.instanceFor(gone) != nil)
	}
}

// The mode a document is switched to is recorded on its tab.
func TestWorkspaceService_ATabKeepsTheModeItsDocumentIsShownIn(t *testing.T) {
	es, ws, state, _ := newKeptWorkspace(t)
	buffer := storedBuffer(t, es.documents)
	if _, err := ws.OpenTab(buffer); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		name   string
		change func() error
		want   domain.EditorMode
	}{
		{"markdown", func() error { return errOf(es.EnterMarkdown(buffer)) }, domain.ModeMarkdown},
		{"wysiwyg", func() error { return errOf(es.EnterWysiwyg(buffer)) }, domain.ModeWysiwyg},
	} {
		if err := step.change(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if tab, _ := state.LoadSession().Tab(buffer); tab.Mode != step.want {
			t.Errorf("switched to %s, the tab keeps %q", step.name, tab.Mode)
		}
	}
}

// Each write of the settings is published as the settings topic gone stale, once.
func TestWorkspaceService_PublishesEachSettingsWrite(t *testing.T) {
	_, _, state, heard := newKeptWorkspace(t)
	stale := eventtest.Of[domain.Invalidation]{Recorder: heard}
	stale.Take()
	if _, err := state.UpdateSettings(func(s *domain.Settings) { s.CLITimeoutLong = 99 }); err != nil {
		t.Fatal(err)
	}
	if got := stale.Take(); !slices.Equal(got, []domain.Invalidation{{Topic: domain.TopicSettings}}) {
		t.Errorf("published %+v, want the settings topic once", got)
	}
}

// Search asks the Router for what each scope shows, marks open tabs in either
// scope, leads with them in the search's order for the quick switcher without
// cutting the list, and answers a non-nil empty slice when nothing is asked.
func TestWorkspaceService_SearchAsksForWhatEachScopeShows(t *testing.T) {
	note, buffer, chat := ident.New(), ident.New(), ident.New()
	page := ident.New()
	at := domain.NewLeafAddress(note, page).String()
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	hits := []domain.Candidate{
		{URI: domain.NewContainerAddress(note).String(), Title: "Auth Design", Kind: "note", Summary: "Auth overview",
			Detail: "design · the auth flow", Folder: "design", Matched: domain.SearchFields{domain.SearchName, domain.SearchContent}, At: at,
			Modified: base.Add(3 * time.Minute).Format(time.RFC3339)},
		{URI: domain.NewContainerAddress(buffer).String(), Title: "Scratch", Kind: "buffer",
			Modified: base.Add(2 * time.Minute).Format(time.RFC3339)},
		{URI: domain.NewContainerAddress(chat).String(), Title: "Auth chat", Kind: "chat",
			Matched:  domain.SearchFields{domain.SearchContent},
			Modified: base.Add(1 * time.Minute).Format(time.RFC3339)},
	}
	all := domain.SearchFields{domain.SearchName, domain.SearchSummary, domain.SearchTags, domain.SearchContent}
	switched := domain.SearchFields{domain.SearchName, domain.SearchSummary, domain.SearchTags}

	// 60 notes + 3 buffers with descending Modified so Router.Search keeps them
	// in creation order, proving open tabs lead in search order and nothing is cut.
	var many []domain.Candidate
	var notes, buffers []string
	for i := range 60 {
		id := ident.New()
		notes = append(notes, id)
		many = append(many, domain.Candidate{
			URI: domain.NewContainerAddress(id).String(), Title: fmt.Sprintf("Note %d", i), Kind: "note",
			Modified: base.Add(time.Duration(100-i) * time.Minute).Format(time.RFC3339),
		})
	}
	for i := range 3 {
		id := ident.New()
		buffers = append(buffers, id)
		many = append(many, domain.Candidate{
			URI: domain.NewContainerAddress(id).String(), Title: fmt.Sprintf("Untitled %d", i+1), Kind: "buffer",
			Modified: base.Add(time.Duration(40-i) * time.Minute).Format(time.RFC3339),
		})
	}

	for _, tc := range []struct {
		name     string
		scope    SearchScope
		q        string
		hits     []domain.Candidate
		open     []string
		noRouter bool
		noState  bool
		asked    []domain.SearchCriteria
		order    []string
		wantOpen map[string]bool
	}{
		{
			name:     "sidebar: what the sidebar shows, on every field, in search order",
			scope:    SearchSidebar,
			q:        "auth",
			hits:     hits,
			open:     []string{buffer},
			asked:    []domain.SearchCriteria{{Terms: "auth", Fields: all, Kinds: []string{"note", "digital-note", "buffer", "chat"}}},
			order:    []string{note, chat, buffer},
			wantOpen: map[string]bool{buffer: true},
		},
		{
			name:  "sidebar: empty query asks nothing",
			scope: SearchSidebar,
			q:     "",
			hits:  hits,
			open:  []string{buffer},
			asked: nil,
			order: []string{},
		},
		{
			name:     "quick switcher: everything by name, summary and tags, open tab first",
			scope:    SearchQuickSwitcher,
			q:        "Aut",
			hits:     hits,
			open:     []string{buffer},
			asked:    []domain.SearchCriteria{{Terms: "Aut", Fields: switched}},
			order:    []string{buffer, note, chat},
			wantOpen: map[string]bool{buffer: true},
		},
		{
			name:     "quick switcher: empty query lists everything",
			scope:    SearchQuickSwitcher,
			q:        "",
			hits:     hits,
			open:     []string{buffer},
			asked:    []domain.SearchCriteria{{Fields: switched}},
			order:    []string{buffer, note, chat},
			wantOpen: map[string]bool{buffer: true},
		},
		{
			name:     "quick switcher: open tabs lead in the search's order, and the list is not cut",
			scope:    SearchQuickSwitcher,
			q:        "",
			hits:     many,
			open:     []string{buffers[1], notes[57], notes[3]},
			asked:    []domain.SearchCriteria{{Fields: switched}},
			order:    slices.Concat([]string{notes[3], notes[57], buffers[1]}, notes[:3], notes[4:57], notes[58:], buffers[:1], buffers[2:]),
			wantOpen: map[string]bool{notes[3]: true, notes[57]: true, buffers[1]: true},
		},
		{
			name:     "quick switcher: no session state marks nothing open",
			scope:    SearchQuickSwitcher,
			q:        "",
			hits:     hits,
			noState:  true,
			asked:    []domain.SearchCriteria{{Fields: switched}},
			order:    []string{note, chat, buffer},
			wantOpen: map[string]bool{},
		},
		{
			name:  "unknown scope asks nothing",
			scope: SearchScope("unknown"),
			q:     "auth",
			hits:  hits,
			asked: nil,
			order: []string{},
		},
		{
			name:     "no router asks nothing",
			scope:    SearchQuickSwitcher,
			q:        "auth",
			hits:     hits,
			noRouter: true,
			asked:    nil,
			order:    []string{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &fakeSource{name: "notes", candidates: tc.hits}
			var wiring WorkspaceWiring
			if !tc.noRouter {
				wiring.Router = NewRouter(source)
			}
			if !tc.noState {
				var tabs []domain.Tab
				for _, id := range tc.open {
					tabs = append(tabs, domain.Tab{ID: id})
				}
				wiring.State = &sessionHeld{session: domain.Session{Tabs: tabs}}
			}

			got := NewWorkspaceService(wiring).Search(tc.scope, tc.q)

			if got == nil {
				t.Fatal("Search returned nil, want non-nil slice")
			}
			if fmt.Sprint(source.searched) != fmt.Sprint(tc.asked) {
				t.Errorf("asked %+v, want %+v", source.searched, tc.asked)
			}
			gotOrder := make([]string, len(got))
			for i, h := range got {
				gotOrder[i] = h.Container
				if h.IsOpen != tc.wantOpen[h.Container] {
					t.Errorf("hit %s IsOpen = %v, want %v", h.Container, h.IsOpen, tc.wantOpen[h.Container])
				}
			}
			if !slices.Equal(gotOrder, tc.order) {
				t.Errorf("order = %v, want %v", gotOrder, tc.order)
			}
			if tc.scope == SearchSidebar && len(got) > 0 {
				if got[0].Title != "Auth Design" || got[0].Summary != "Auth overview" || got[0].Folder != "design" || got[0].Detail != "design · the auth flow" || got[0].At != at || !got[0].Matched.Has(domain.SearchName) || !got[0].Matched.Has(domain.SearchContent) {
					t.Errorf("first sidebar hit = %+v, want embedded candidate fields preserved", got[0])
				}
			}
		})
	}
}
