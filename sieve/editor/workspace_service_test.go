package editor

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"sieve/ident"
	"sieve/sieve/ai"
	"sieve/sieve/domain"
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
		{domain.TabKindPrompt, "", ErrNoService},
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
		rewire(es, func(es *editorService) { es.events = writes })
		uuid := newBuffer(t, ds).UUID()
		if err := es.Open(uuid); err != nil {
			t.Fatal(err)
		}
		if err := es.UpdateMarkdown(uuid, "# Edited\n"); err != nil {
			t.Fatal(err)
		}
		if err := ws.Delete(ident.New()); !errors.Is(err, domain.ErrNotContainer) || es.sessionFor(uuid) == nil {
			t.Fatalf("Delete of nothing: %v, and the open session ended: %v", err, es.sessionFor(uuid) == nil)
		}
		nb := notebooks.add(t, func(string) map[string]string { return domain.NotebookFacts{Title: "Ideas"}.Meta() })
		if err := es.Open(nb); err != nil {
			t.Fatal(err)
		}
		stillOffered := errors.New("still offered")
		notebooks.refuse = stillOffered
		if err := ws.Delete(nb); !errors.Is(err, stillOffered) || es.sessionFor(nb) == nil {
			t.Fatalf("a refused Delete: %v, and its open session ended: %v", err, es.sessionFor(nb) == nil)
		}
		notebooks.refuse = nil
		for _, gone := range []string{nb, uuid} {
			if err := ws.Delete(gone); err != nil {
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
		written := slices.DeleteFunc(writes.lines(), func(line string) bool {
			return line != string(domain.ChangeState) && !strings.HasPrefix(line, "deleted ")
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

// promptsListed is a PromptList of entries.
type promptsListed []ai.PromptEntry

func (p promptsListed) ListPrompts() []ai.PromptEntry { return p }

// newTabWorkspace is a workspace keeping its tabs in a sessionHeld, and its editor, opening
// documents as containers and resolving them through NotesSource, and the one node
// "sieve://"+testContainerUUID, a chat named Plans.
func newTabWorkspace(t *testing.T) (*editorService, *workspaceService, *sessionHeld) {
	t.Helper()
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	held := &sessionHeld{}
	uri := "sieve://" + testContainerUUID
	es := NewEditorService(EditorWiring{Documents: ds, State: held, Registry: reg,
		Containers: services.NewContainers(st, map[string]services.ContainerService{store.TypeDocument: ds}),
		Nodes: NewRouter(NewNotesSource(ds, reg), &fakeSource{name: "chats", nodes: map[string]domain.NodeDescriptor{
			uri: {URI: uri, ID: testContainerUUID, Kind: string(domain.ChatKind), Title: "Plans"},
		}})}).(*editorService)
	t.Cleanup(es.Stop)
	return es, workspaceOver(es), held
}

// A tab opened is named from what it shows: a document from the document, in the mode it was
// last shown in; a prompt from the prompts listed, or for its task when none are; any other
// container from its node. Opening it again makes the tab open active and adds none, and an id
// that resolves to nothing opens nothing.
func TestWorkspaceService_OpenTabNamesTheTabFromWhatItShows(t *testing.T) {
	es, ws, held := newTabWorkspace(t)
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
			ws.prompts = tc.prompts
			for range 2 {
				tab, err := ws.OpenTab(tc.id)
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
	if tab, err := ws.OpenTab("019ff000-0000-7000-8000-00000000dead"); err == nil {
		t.Errorf("an id naming nothing opened %+v", tab)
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
	held.session = domain.Session{Tabs: []domain.Tab{{ID: "prompt:a"}, {ID: "prompt:b"}, {ID: "prompt:c"}}, ActiveIdx: 1}

	if active, err := ws.CloseTabs([]string{"prompt:a"}); err != nil || active.ID != "prompt:b" {
		t.Errorf("closing a tab before the active one: %+v, %v", active, err)
	}
	if active, err := ws.CloseTabs([]string{"prompt:b"}); err != nil || active.ID != "prompt:c" || active.LastViewed == 0 {
		t.Errorf("closing the active tab: %+v, %v; want the next tab, stamped viewed", active, err)
	}
	told := newHeardContainers()
	told.peek = func(uuid string) string { return uuid }
	rewire(es, func(es *editorService) { es.events = told })
	active, err := ws.CloseTabs([]string{"prompt:c"})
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
	if !slices.ContainsFunc(told.lines(), func(line string) bool { return strings.HasSuffix(line, " created "+active.ID) }) {
		t.Errorf("told %q, want the new buffer told as made", told.lines())
	}
}

// A tab is the hold: opening a tab holds what it shows, which then loads and refuses a second
// person's Open, and closing the tab lets it go, after which a load holds nothing. A prompt's tab
// holds nothing.
func TestWorkspaceService_ATabHoldsWhatItShowsUntilItCloses(t *testing.T) {
	es, ws, held := newTabWorkspace(t)
	es.engine = newTestEngine(t, map[string]int{"ai": 1}, 1, services.NewJobTracker(nil))
	es.ai = &countingFiler{seen: map[string]int{}}
	held.session = domain.Session{Tabs: []domain.Tab{{ID: "prompt:a"}}}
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
	if _, err := es.Load(uuid); err != nil || es.sessionFor(uuid) != nil {
		t.Errorf("Load with the tab closed = %v, leaving a session %v", err, es.sessionFor(uuid))
	}

	if _, err := ws.OpenTab("prompt:a"); err != nil || es.held("prompt:a") {
		t.Errorf("a prompt's tab: %v, held %t", err, es.held("prompt:a"))
	}
}

// What the page records of a tab is the tab's: SetPresenting and SetScroll are kept on it and load
// with it, and Focus makes it the focused container until the page declares another tab active.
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
	ws.SetScroll(second, 420)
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
	es.SetActiveTab(first)
	if got := es.FocusedDocument(); got != "" {
		t.Errorf("FocusedDocument after another tab was declared active = %q, want none", got)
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
		{"to the front", 2, 0, []string{"prompt:c", "prompt:a", "prompt:b"}, false},
		{"no such tab", 3, 0, []string{"prompt:a", "prompt:b", "prompt:c"}, true},
		{"no such position", 0, 4, []string{"prompt:a", "prompt:b", "prompt:c"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held.session = domain.Session{Tabs: []domain.Tab{{ID: "prompt:a"}, {ID: "prompt:b"}, {ID: "prompt:c"}}}
			err := ws.MoveTab(tc.from, tc.to)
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

// The active container is the page's to declare: a session's active tab, restored or opened,
// makes nothing active, SetActiveTab makes its container active, and closing that container's tab
// leaves nothing active.
func TestWorkspaceService_TheActiveContainerIsThePagesToDeclare(t *testing.T) {
	es, ws, held := newTabWorkspace(t)
	held.session = domain.Session{Tabs: []domain.Tab{{ID: "prompt:a"}, {ID: "prompt:b"}}, ActiveIdx: 1}
	for _, step := range []struct {
		name string
		do   func()
		want string
	}{
		{"a restored session", func() {}, ""},
		{"a tab opened", func() { _, _ = ws.OpenTab("prompt:a") }, ""},
		{"a tab declared", func() { es.SetActiveTab("prompt:a") }, "prompt:a"},
		{"another tab closed", func() { _, _ = ws.CloseTabs([]string{"prompt:b"}) }, "prompt:a"},
		{"its tab closed", func() { _, _ = ws.CloseTabs([]string{"prompt:a"}) }, ""},
	} {
		step.do()
		if got := es.ActiveContainer(); got != step.want {
			t.Errorf("after %s, ActiveContainer = %q, want %q", step.name, got, step.want)
		}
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
	ws := workspaceOver(NewEditorService(EditorWiring{Documents: ds, Registry: reg}).(*editorService))
	kept := workspaceOver(NewEditorService(EditorWiring{Documents: ds, State: state, Registry: reg}).(*editorService))
	for _, tc := range []struct {
		name   string
		change func(ws *workspaceService) error
		shown  func(domain.Session) bool
	}{
		{"a panel toggled", func(ws *workspaceService) error { return ws.TogglePanel(domain.PanelAskPanel) },
			func(s domain.Session) bool { return s.ShowAskPanel }},
		{"the panels resized", func(ws *workspaceService) error { return ws.Resize(domain.PanelSizes{MetaWidth: 321}) },
			func(s domain.Session) bool { return s.MetaWidth == 321 }},
		{"a settings panel shown", func(ws *workspaceService) error { return ws.ShowSettingsPanel("ink") },
			func(s domain.Session) bool { return s.LastSettingsPanel == "ink" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.change(ws); !errors.Is(err, errNoSession) {
				t.Errorf("with no session kept: %v, want errNoSession", err)
			}
			if tc.shown(state.LoadSession()) {
				t.Fatal("the session shows the change before it is made")
			}
			if err := tc.change(kept); err != nil {
				t.Fatal(err)
			}
			if !tc.shown(state.LoadSession()) {
				t.Errorf("the session kept is %+v", state.LoadSession())
			}
		})
	}
}
