package domain

import (
	"slices"
	"testing"
	"time"
)

func TestParseSession_ShowToolbar(t *testing.T) {
	data := []byte(`{"showToolbar": true, "activeIdx": 0}`)
	s := ParseSession(data)
	if !s.ShowToolbar {
		t.Fatal("expected ShowToolbar=true")
	}

	empty := ParseSession(nil)
	if empty.ShowToolbar {
		t.Fatal("expected ShowToolbar=false by default")
	}
}

func TestParseSession_ShowLineNumbers(t *testing.T) {
	// Defaults on, both for a fresh session and one predating the field.
	if !ParseSession(nil).ShowLineNumbers {
		t.Fatal("expected ShowLineNumbers=true by default")
	}
	legacy := ParseSession([]byte(`{"activeIdx": 0, "showSidebar": true}`))
	if !legacy.ShowLineNumbers {
		t.Fatal("expected ShowLineNumbers=true for a session without the field")
	}
	// An explicit false survives a round-trip (no omitempty).
	off := ParseSession([]byte(`{"showLineNumbers": false}`))
	if off.ShowLineNumbers {
		t.Fatal("expected ShowLineNumbers=false when explicitly set")
	}
}

func TestTab_ScrollRoundTrip(t *testing.T) {
	// A saved scroll offset survives Marshal → ParseSession (store/{hostname}/
	// session.json persistence — issue #51).
	s := Session{Tabs: []Tab{{ID: "doc-1", Scroll: 842}}}
	data, err := s.Marshal()
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	round := ParseSession(data)
	if len(round.Tabs) != 1 || round.Tabs[0].Scroll != 842 {
		t.Fatalf("expected Scroll=842 to round-trip, got %+v", round.Tabs)
	}

	// A session.json predating the field (no "scroll" key) yields 0 — backwards
	// compatible, and indistinguishable from "never scrolled" by design.
	legacy := ParseSession([]byte(`{"activeIdx": 0, "tabs": [{"id": "doc-2"}]}`))
	if len(legacy.Tabs) != 1 || legacy.Tabs[0].Scroll != 0 {
		t.Fatalf("expected Scroll=0 for a tab without the field, got %+v", legacy.Tabs)
	}
}

func TestParseSession_AskPanelHeight(t *testing.T) {
	// Defaults to 220 for a fresh session and one predating the field.
	if h := ParseSession(nil).AskPanelHeight; h != 220 {
		t.Fatalf("expected default AskPanelHeight=220, got %d", h)
	}
	legacy := ParseSession([]byte(`{"activeIdx": 0, "showSidebar": true}`))
	if legacy.AskPanelHeight != 220 {
		t.Fatalf("expected AskPanelHeight=220 for a session without the field, got %d", legacy.AskPanelHeight)
	}
	// A non-zero stored value is preserved.
	set := ParseSession([]byte(`{"askPanelHeight": 360}`))
	if set.AskPanelHeight != 360 {
		t.Fatalf("expected AskPanelHeight=360, got %d", set.AskPanelHeight)
	}
}

// A stored tab that shows a prompt, by its kind or, stored with none, by its
// "prompt:" id, is closed as it is read, and the active tab is the one closing
// it chooses. The rest of the session, and the prompts panel's stored fields,
// read without error.
func TestParseSession_ClosesPromptTabs(t *testing.T) {
	for _, c := range []struct {
		name   string
		stored string
		tabs   []string
		active string
	}{
		{"a prompt tab before the active one", `{"activeIdx": 2, "tabs": [{"id": "a"}, {"id": "prompt:file", "kind": "prompt"}, {"id": "b"}]}`,
			[]string{"a", "b"}, "b"},
		{"the active prompt tab", `{"activeIdx": 1, "tabs": [{"id": "a"}, {"id": "prompt:file", "kind": "prompt"}, {"id": "b"}]}`,
			[]string{"a", "b"}, "b"},
		{"the active prompt tab, last", `{"activeIdx": 1, "tabs": [{"id": "a"}, {"id": "prompt:file", "kind": "prompt"}]}`,
			[]string{"a"}, "a"},
		{"a prompt tab stored with no kind", `{"activeIdx": 0, "tabs": [{"id": "prompt:file", "mode": "markdown", "status": "filed"}, {"id": "doc-1"}]}`,
			[]string{"doc-1"}, "doc-1"},
		{"the only tab a prompt's", `{"activeIdx": 0, "tabs": [{"id": "prompt:file", "kind": "prompt"}]}`,
			[]string{}, ""},
		{"a tab of another kind whose id reads as a prompt's", `{"activeIdx": 0, "tabs": [{"id": "prompt:x", "kind": "note"}]}`,
			[]string{"prompt:x"}, "prompt:x"},
		{"the prompts panel's fields", `{"activeIdx": 0, "showPrompts": true, "promptsHeight": 240, "tabs": [{"id": "a"}]}`,
			[]string{"a"}, "a"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := ParseSession([]byte(c.stored))
			ids := []string{}
			for _, tab := range s.Tabs {
				ids = append(ids, tab.ID)
			}
			if !slices.Equal(ids, c.tabs) || s.ActiveID() != c.active {
				t.Errorf("tabs %v active %q, want %v active %q", ids, s.ActiveID(), c.tabs, c.active)
			}
		})
	}
}

// A tab's kind round-trips, and a session.json predating the field reads as
// before: a tab is a document of its filed status.
// A document's, a chat's and a notebook's tab show a stored container; no other
// does.
func TestTab_ContainerKind(t *testing.T) {
	round := ParseSession(mustMarshal(t, Session{Tabs: []Tab{{ID: "c-1", Kind: "code"}}}))
	if got := round.Tabs[0].ContainerKind(); got != "code" {
		t.Fatalf("round-tripped kind = %q, want code", got)
	}

	legacy := ParseSession([]byte(`{"tabs": [
		{"id": "doc-1", "mode": "wysiwyg", "status": "filed"},
		{"id": "doc-2", "mode": "wysiwyg", "status": "unfiled"},
		{"id": "doc-3", "mode": "wysiwyg"}
	]}`))
	for i, want := range []struct {
		kind     ContainerKind
		document bool
	}{
		{KindNote, true},
		{KindBuffer, true},
		{KindBuffer, true},
	} {
		tab := legacy.Tabs[i]
		if tab.ContainerKind() != want.kind || tab.IsDocument() != want.document || tab.ShowsContainer() != want.document || legacy.ShowsNonDocument(tab.ID) == want.document {
			t.Errorf("%s: kind %q document %v, want %q %v", tab.ID, tab.ContainerKind(), tab.IsDocument(), want.kind, want.document)
		}
	}
	if legacy.ShowsNonDocument("no-such-tab") || !round.ShowsNonDocument("c-1") {
		t.Error("ShowsNonDocument: a tab nobody has open is not a non-document; a code tab is one")
	}
	for _, kind := range []ContainerKind{ChatKind, NotebookKind} {
		if !(Tab{ID: "c-2", Kind: kind}).ShowsContainer() {
			t.Errorf("a %s tab does not show a stored container", kind)
		}
	}
	if round.Tabs[0].ShowsContainer() {
		t.Error("a code tab shows a stored container")
	}
}

func mustMarshal(t *testing.T, s Session) []byte {
	t.Helper()
	data, err := s.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return data
}

// A tab follows a container whose name is "" in everything but its name, which
// stays the tab's.
func TestTab_FollowKeepsItsNameOverANamelessContainer(t *testing.T) {
	st := containerTestStore(t)
	ms, err := st.CreateMetaText(WorkingCopy, "", []byte("---\nuser_intent: keep\n---\nbody\n"))
	if err != nil {
		t.Fatal(err)
	}
	meta := ms.Meta()
	delete(meta, "display_name")
	ms.SetMeta(meta)
	tab := Tab{ID: ms.Key(), Kind: KindNote, DisplayName: "Draft", Status: "filed"}
	tab.Follow(NewBuffer(ms, paragraphs))
	if want := (Tab{ID: ms.Key(), Kind: KindBuffer, DisplayName: "Draft", Status: "unfiled", UserIntent: "keep"}); tab != want {
		t.Errorf("followed to %+v, want %+v", tab, want)
	}
}

// Toggling a panel flips its own flag and no other; a panel that is none of
// the five changes nothing.
func TestSession_TogglePanelFlipsItsOwnFlag(t *testing.T) {
	flags := func(s Session) [5]bool {
		return [5]bool{s.ShowSidebar, s.ShowMeta, s.ShowToolbar, s.ShowLineNumbers, s.ShowAskPanel}
	}
	for i, panel := range []Panel{PanelSidebar, PanelMeta, PanelToolbar, PanelLineNumbers, PanelAskPanel} {
		t.Run(string(panel), func(t *testing.T) {
			s := ParseSession(nil)
			want := flags(s)
			want[i] = !want[i]
			s.TogglePanel(panel)
			if got := flags(s); got != want {
				t.Errorf("after toggling %s the flags are %v, want %v", panel, got, want)
			}
		})
	}
	s := ParseSession(nil)
	before := flags(s)
	s.TogglePanel("nonesuch")
	if got := flags(s); got != before {
		t.Errorf("an unknown panel changed the flags to %v from %v", got, before)
	}
}

// Changes names each part a write changed, one row per part, and nothing for a
// write that changed nothing.
func TestSession_Changes(t *testing.T) {
	base := func() Session {
		return Session{ActiveIdx: 0, Tabs: []Tab{{ID: "a", Mode: "wysiwyg", Active: true}, {ID: "b", Mode: "wysiwyg"}},
			ShowSidebar: true, SidebarWidth: 250, MetaWidth: 300, AskPanelHeight: 220}
	}
	for _, tc := range []struct {
		name   string
		change func(*Session)
		want   []SessionPart
	}{
		{"nothing", func(*Session) {}, nil},
		{"a tab opened", func(s *Session) { s.Tabs = append(s.Tabs, Tab{ID: "c"}) }, []SessionPart{SessionTabs}},
		{"the active tab", func(s *Session) { s.ActiveIdx = 1 }, []SessionPart{SessionTabs}},
		{"a tab's mode", func(s *Session) { s.Tabs[1].Mode = "markdown" }, []SessionPart{SessionTabs}},
		{"a tab's name", func(s *Session) { s.Tabs[0].DisplayName = "Plans" }, []SessionPart{SessionTabs}},
		{"a panel", func(s *Session) { s.ShowMeta = true }, []SessionPart{SessionPanels}},
		{"a size", func(s *Session) { s.SidebarWidth = 300 }, []SessionPart{SessionLayout}},
		{"a scroll position", func(s *Session) { s.Tabs[0].Scroll = 120 }, []SessionPart{SessionView}},
		{"presenting", func(s *Session) { s.Tabs[0].Presenting = true }, []SessionPart{SessionView}},
		{"the window", func(s *Session) { s.Window.Width = 900 }, []SessionPart{SessionView}},
		{"an open folder", func(s *Session) { s.OpenFolders = []string{"x"} }, []SessionPart{SessionTree}},
		{"the last settings panel", func(s *Session) { s.LastSettingsPanel = "ink" }, []SessionPart{SessionView}},
		{"several", func(s *Session) {
			s.ShowToolbar = true
			s.MetaWidth = 1
			s.Tabs[0].Scroll = 1
			s.ActiveIdx = 1
			s.OpenFolders = []string{"x"}
		},
			[]SessionPart{SessionTabs, SessionPanels, SessionLayout, SessionTree, SessionView}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, after := base(), base()
			tc.change(&after)
			if got := before.Changes(after); !slices.Equal(got, tc.want) {
				t.Errorf("Changes = %v, want %v", got, tc.want)
			}
		})
	}
}

// ids is the ids of s's tabs in order, the active one marked with a *.
func ids(s Session) []string {
	out := make([]string, len(s.Tabs))
	for i, t := range s.Tabs {
		out[i] = t.ID
		if i == s.ActiveIdx {
			out[i] += "*"
		}
	}
	return out
}

// Opening a tab activates the tab of its id when one is open, keeping what that tab holds, and
// otherwise appends it; either is stamped viewed.
func TestSession_OpenTab(t *testing.T) {
	at := time.UnixMilli(1000)
	for _, c := range []struct {
		name string
		open Tab
		want []string
	}{
		{"an open tab is activated in place", Tab{ID: "a", Mode: "markdown"}, []string{"a*", "b"}},
		{"a tab not open is appended", Tab{ID: "c"}, []string{"a", "b", "c*"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := Session{ActiveIdx: 1, Tabs: []Tab{{ID: "a", Mode: "wysiwyg"}, {ID: "b"}}}
			s.OpenTab(c.open, at)
			if got := ids(s); !slices.Equal(got, c.want) {
				t.Errorf("tabs %v, want %v", got, c.want)
			}
			active := s.Tabs[s.ActiveIdx]
			if active.LastViewed != at.UnixMilli() {
				t.Errorf("the opened tab was viewed at %d, want %d", active.LastViewed, at.UnixMilli())
			}
			if active.ID == "a" && active.Mode != "wysiwyg" {
				t.Errorf("the open tab's mode became %q", active.Mode)
			}
		})
	}
}

// Moving a tab puts it at its insertion position and keeps the same tab active; an index that
// names no tab or position changes nothing.
func TestSession_MoveTab(t *testing.T) {
	for _, c := range []struct {
		name     string
		from, to int
		moved    bool
		want     []string
	}{
		{"the active tab to the front", 1, 0, true, []string{"b*", "a", "c"}},
		{"the first tab to the end", 0, 3, true, []string{"b*", "c", "a"}},
		{"a tab past the active one", 2, 1, true, []string{"a", "c", "b*"}},
		{"onto itself", 1, 1, true, []string{"a", "b*", "c"}},
		{"from no tab", 3, 0, false, []string{"a", "b*", "c"}},
		{"to no position", 0, 4, false, []string{"a", "b*", "c"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := Session{ActiveIdx: 1, Tabs: []Tab{{ID: "a"}, {ID: "b"}, {ID: "c"}}}
			if moved := s.MoveTab(c.from, c.to); moved != c.moved {
				t.Errorf("moved %v, want %v", moved, c.moved)
			}
			if got := ids(s); !slices.Equal(got, c.want) {
				t.Errorf("tabs %v, want %v", got, c.want)
			}
		})
	}
}

// Resizing sets each size given and leaves each one not given as it was.
func TestSession_Resize(t *testing.T) {
	s := ParseSession(nil)
	s.Resize(PanelSizes{SidebarWidth: 321, AskPanelHeight: 400})
	got := PanelSizes{s.SidebarWidth, s.MetaWidth, s.AskPanelHeight}
	if want := (PanelSizes{321, 300, 400}); got != want {
		t.Errorf("sizes %+v, want %+v", got, want)
	}
}
