package domain

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// EditorMode is the shape a tab shows its container in.
type EditorMode string

const (
	// ModeWysiwyg shows the container as blocks.
	ModeWysiwyg EditorMode = "wysiwyg"
	// ModeMarkdown shows a document as its serialized text.
	ModeMarkdown EditorMode = "markdown"
)

// Tab represents one open tab in a session.
type Tab struct {
	ID string `json:"id"` // UUID
	// Kind is the shown container's own noun: a ContainerKind or a block kind. A
	// session written before tabs carried one leaves it empty, so read it through
	// ContainerKind.
	Kind   ContainerKind `json:"kind,omitempty"`
	Scroll int           `json:"scroll"`
	// Active is stored as it was read and written by nothing: which tab is
	// active is Session.ActiveIdx.
	Active      bool         `json:"active"`
	Mode        EditorMode   `json:"mode"`
	DisplayName string       `json:"displayName,omitempty"` // cached display name — avoids blank label on startup
	Status      FilingStatus `json:"status,omitempty"`
	UserIntent  UserIntent   `json:"userIntent,omitempty"`
	Presenting  bool         `json:"presenting,omitempty"` // left in Presentation Mode
	// LastViewed is when the tab last became the active one, in Unix milliseconds; 0 for a tab
	// never made active since tabs carried it. Session.Activate stamps it.
	LastViewed int64 `json:"lastViewed,omitempty"`
}

// ContainerKind is the kind of what the tab shows: Kind as it is stored. A tab
// saved without a kind shows a document: a filed one is a note, anything else a
// buffer.
func (t Tab) ContainerKind() ContainerKind {
	switch {
	case t.Kind != "":
		return t.Kind
	case t.Status == KindNote.FiledStatus():
		return KindNote
	default:
		return KindBuffer
	}
}

// IsDocument reports whether the tab shows a document, which is what a close
// files.
func (t Tab) IsDocument() bool {
	return t.ContainerKind().IsDocument()
}

// ShowsContainer reports whether the tab shows a stored container: a document,
// a chat or a notebook, rather than a node no store holds.
func (t Tab) ShowsContainer() bool {
	switch kind := t.ContainerKind(); kind {
	case ChatKind, NotebookKind:
		return true
	default:
		return kind.IsDocument()
	}
}

// Follow makes the tab show c as it now stands: c's kind, and c's name unless
// that is "". A document also gives the tab its filed status and the intent the
// user declared for it, none clearing the tab's.
func (t *Tab) Follow(c Container) {
	t.Kind = c.Kind()
	if name := c.Name(); name != "" {
		t.DisplayName = name
	}
	if !c.Kind().IsDocument() {
		return
	}
	t.Status = c.Kind().FiledStatus()
	t.UserIntent = ""
	if intent := c.Meta().UserIntent(); intent != nil {
		t.UserIntent = UserIntent(*intent)
	}
}

// Window holds the saved window position and size.
type Window struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Session is the full contents of store/{hostname}/session.json.
type Session struct {
	ActiveIdx         int      `json:"activeIdx"`
	Tabs              []Tab    `json:"tabs"`
	Window            Window   `json:"window,omitempty"`
	SidebarWidth      int      `json:"sidebarWidth,omitempty"`
	MetaWidth         int      `json:"metaWidth,omitempty"`
	ShowSidebar       bool     `json:"showSidebar"`
	ShowMeta          bool     `json:"showMeta"`
	AskPanelHeight    int      `json:"askPanelHeight,omitempty"`
	OpenFolders       []string `json:"openFolders,omitempty"`
	LastSettingsPanel string   `json:"lastSettingsPanel,omitempty"`
	ShowToolbar       bool     `json:"showToolbar,omitempty"`
	ShowAskPanel      bool     `json:"showAskPanel"`
	// No omitempty: false must serialise so an explicit "off" survives reload.
	// Defaults to true in ParseSession; sessions predating the field keep numbers on.
	ShowLineNumbers bool `json:"showLineNumbers"`
}

// Clone is s with tabs and open folders of its own, so a change to either is
// not a change to s.
func (s Session) Clone() Session {
	s.Tabs = slices.Clone(s.Tabs)
	s.OpenFolders = slices.Clone(s.OpenFolders)
	return s
}

// ParseSession decodes session JSON bytes into a Session.
// Nil/empty data or a corrupt file returns a sensible default — caller is
// responsible for opening a default tab. A tab stored showing a prompt
// (showsPrompt) is closed as CloseTabs closes it, so the active tab becomes the
// one closing it would have made active.
func ParseSession(data []byte) Session {
	s := Session{
		ShowSidebar:     true,
		ShowLineNumbers: true,
		AskPanelHeight:  220,
		SidebarWidth:    250,
		MetaWidth:       300,
	}
	if len(data) == 0 {
		return s
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s
	}
	if s.SidebarWidth <= 0 {
		s.SidebarWidth = 250
	}
	if s.MetaWidth <= 0 {
		s.MetaWidth = 300
	}
	if s.AskPanelHeight <= 0 {
		s.AskPanelHeight = 220
	}
	var prompts []string
	for _, t := range s.Tabs {
		if t.showsPrompt() {
			prompts = append(prompts, t.ID)
		}
	}
	if prompts != nil {
		s.CloseTabs(prompts)
	}
	return s
}

// promptTabKind is the kind a stored tab showing an AI task's prompt carries.
// No such tab is shown: ParseSession closes it.
const promptTabKind = "prompt"

// showsPrompt reports whether the tab was stored showing an AI task's prompt:
// stored with promptTabKind, or with no kind and a "prompt:" id.
func (t Tab) showsPrompt() bool {
	return t.Kind == promptTabKind || t.Kind == "" && strings.HasPrefix(t.ID, "prompt:")
}

// Marshal serialises the session to indented JSON.
func (s Session) Marshal() ([]byte, error) {
	return json.MarshalIndent(s, "", "  ")
}

// SessionPart is a part of the session that a write can change. Every field of
// Session belongs to exactly one part, so a listener names the parts it shows
// and refreshes on no others.
type SessionPart string

const (
	// SessionTabs is the open tabs: which there are, in what order, which is
	// active, and what each one is (its container, mode, name, status, intent
	// and when it was last viewed).
	SessionTabs SessionPart = "tabs"
	// SessionPanels is which panels are shown: the Show flags.
	SessionPanels SessionPart = "panels"
	// SessionLayout is how big the panels are: the sidebar and meta widths and
	// the ask panel height.
	SessionLayout SessionPart = "layout"
	// SessionTree is which rows of the sidebar's tree are expanded.
	SessionTree SessionPart = "tree"
	// SessionView is what no view shows: each tab's scroll position and whether
	// it is presenting, the window's place and size and the last settings panel.
	SessionView SessionPart = "view"
)

// withoutView is t with what SessionView holds of a tab cleared, so two tabs
// equal in the result are the same tab as the tab strip shows it.
func (t Tab) withoutView() Tab {
	t.Scroll = 0
	t.Presenting = false
	return t
}

// Changes is the parts of the session that differ between s and after, in the
// order SessionTabs, SessionPanels, SessionLayout, SessionTree, SessionView;
// none when the two are the same.
func (s Session) Changes(after Session) []SessionPart {
	var parts []SessionPart
	tabsDiffer := s.ActiveIdx != after.ActiveIdx || len(s.Tabs) != len(after.Tabs)
	for i := 0; !tabsDiffer && i < len(s.Tabs); i++ {
		tabsDiffer = s.Tabs[i].withoutView() != after.Tabs[i].withoutView()
	}
	if tabsDiffer {
		parts = append(parts, SessionTabs)
	}
	if s.ShowSidebar != after.ShowSidebar || s.ShowMeta != after.ShowMeta ||
		s.ShowToolbar != after.ShowToolbar || s.ShowAskPanel != after.ShowAskPanel || s.ShowLineNumbers != after.ShowLineNumbers {
		parts = append(parts, SessionPanels)
	}
	if s.SidebarWidth != after.SidebarWidth || s.MetaWidth != after.MetaWidth ||
		s.AskPanelHeight != after.AskPanelHeight {
		parts = append(parts, SessionLayout)
	}
	if !slices.Equal(s.OpenFolders, after.OpenFolders) {
		parts = append(parts, SessionTree)
	}
	viewDiffers := s.Window != after.Window || s.LastSettingsPanel != after.LastSettingsPanel
	for i := 0; !viewDiffers && i < len(s.Tabs) && i < len(after.Tabs); i++ {
		viewDiffers = s.Tabs[i].Scroll != after.Tabs[i].Scroll || s.Tabs[i].Presenting != after.Tabs[i].Presenting
	}
	if viewDiffers {
		parts = append(parts, SessionView)
	}
	return parts
}

// Tab is the tab of id, and whether the session has one.
func (s Session) Tab(id string) (Tab, bool) {
	for _, t := range s.Tabs {
		if t.ID == id {
			return t, true
		}
	}
	return Tab{}, false
}

// ActiveID is the id of the active tab, "" when there is none.
func (s Session) ActiveID() string {
	if s.ActiveIdx < 0 || s.ActiveIdx >= len(s.Tabs) {
		return ""
	}
	return s.Tabs[s.ActiveIdx].ID
}

// Activate makes the tab at idx the active one, viewed at at. An idx with no tab changes nothing.
func (s *Session) Activate(idx int, at time.Time) {
	if idx < 0 || idx >= len(s.Tabs) {
		return
	}
	s.ActiveIdx = idx
	s.Tabs[idx].LastViewed = at.UnixMilli()
}

// OpenTab makes the tab of tab.ID the active one, viewed at at, appending tab when the session has
// none of it; a tab already open keeps what it holds.
func (s *Session) OpenTab(tab Tab, at time.Time) {
	for i, t := range s.Tabs {
		if t.ID == tab.ID {
			s.Activate(i, at)
			return
		}
	}
	s.Tabs = append(s.Tabs, tab)
	s.Activate(len(s.Tabs)-1, at)
}

// MoveTab moves the tab at from to the insertion position to, an index from 0 to len(Tabs), and
// keeps ActiveIdx on the same tab. It reports false, changing nothing, when from names no tab or
// to is no position.
func (s *Session) MoveTab(from, to int) bool {
	if from < 0 || from >= len(s.Tabs) || to < 0 || to > len(s.Tabs) {
		return false
	}
	active := s.ActiveID()
	moved := s.Tabs[from]
	s.Tabs = slices.Delete(s.Tabs, from, from+1)
	if to > from {
		to--
	}
	s.Tabs = slices.Insert(s.Tabs, to, moved)
	for i, t := range s.Tabs {
		if t.ID == active {
			s.ActiveIdx = i
		}
	}
	return true
}

// ShowsNonDocument reports whether the session's tab of id shows something other
// than a document: false when it shows a document or there is no such tab.
func (s Session) ShowsNonDocument(id string) bool {
	tab, open := s.Tab(id)
	return open && !tab.IsDocument()
}

// CloseTabs removes every tab whose ID is in ids and keeps ActiveIdx pointing at
// the SAME active tab when it survives — otherwise the nearest surviving tab to
// its right (clamped left when the active tab was the last). This is the one
// close mechanism: a single close passes one id, Close All passes every id, Close
// Others passes the complement of the kept tab. It returns every tab it closed,
// in the order they stood. An emptied session is the caller's to handle (mint a
// fresh note): CloseTabs only mutates the tab list + active index.
func (s *Session) CloseTabs(ids []string) []Tab {
	closing := make(map[string]bool, len(ids))
	for _, id := range ids {
		closing[id] = true
	}
	oldIdx := s.ActiveIdx
	removedBefore := 0
	kept := make([]Tab, 0, len(s.Tabs))
	closed := make([]Tab, 0, len(ids))
	for i, t := range s.Tabs {
		if closing[t.ID] {
			if i < oldIdx {
				removedBefore++
			}
			closed = append(closed, t)
			continue
		}
		kept = append(kept, t)
	}
	s.Tabs = kept
	// oldIdx-removedBefore is the active tab's new index if it survived, else the
	// index the tab to its right slid into (nearest right). Clamp for empty / last.
	s.ActiveIdx = oldIdx - removedBefore
	if s.ActiveIdx >= len(s.Tabs) {
		s.ActiveIdx = len(s.Tabs) - 1
	}
	if s.ActiveIdx < 0 {
		s.ActiveIdx = 0
	}
	return closed
}

// Panel is a part of the workspace the session shows or hides.
type Panel string

const (
	PanelSidebar     Panel = "sidebar"
	PanelMeta        Panel = "meta"
	PanelToolbar     Panel = "toolbar"
	PanelLineNumbers Panel = "linenumbers"
	PanelAskPanel    Panel = "askpanel"
)

// TogglePanel shows p when the session hides it and hides it when it shows
// it. A Panel that is none of the five changes nothing.
func (s *Session) TogglePanel(p Panel) {
	shown := map[Panel]*bool{
		PanelSidebar:     &s.ShowSidebar,
		PanelMeta:        &s.ShowMeta,
		PanelToolbar:     &s.ShowToolbar,
		PanelLineNumbers: &s.ShowLineNumbers,
		PanelAskPanel:    &s.ShowAskPanel,
	}[p]
	if shown != nil {
		*shown = !*shown
	}
}

// PanelSizes is how big the resizable panels are, in pixels: the sidebar's and the meta panel's
// widths, the ask panel's height. A size of 0 is one not given.
type PanelSizes struct {
	SidebarWidth   int `json:"sidebarWidth"`
	MetaWidth      int `json:"metaWidth"`
	AskPanelHeight int `json:"askPanelHeight"`
}

// Resize gives each panel the size sizes gives it, and leaves a panel whose size is not given as
// it is.
func (s *Session) Resize(sizes PanelSizes) {
	for _, size := range []struct {
		given int
		field *int
	}{
		{sizes.SidebarWidth, &s.SidebarWidth},
		{sizes.MetaWidth, &s.MetaWidth},
		{sizes.AskPanelHeight, &s.AskPanelHeight},
	} {
		if size.given > 0 {
			*size.field = size.given
		}
	}
}

// TreeItem is an item of the sidebar's tree that is no folder of the library,
// by its id among the expanded rows (Session.OpenFolders). A folder's id is a
// uuid, so it is never one of these.
type TreeItem string

const (
	TreeNotebooks TreeItem = "ink"
	TreeDiary     TreeItem = "diary"
	TreeChats     TreeItem = "chats"
	TreeBuffers   TreeItem = "buffers"
)

// FolderOpen reports whether the tree's row id, a folder or a TreeItem, is
// expanded.
func (s Session) FolderOpen(id string) bool {
	return slices.Contains(s.OpenFolders, id)
}

// SetFolderOpen records a folder as expanded or collapsed in the tree. It
// answers the caller's intent rather than flipping what it finds, so two
// clients disagreeing about a folder converge instead of alternating, and a
// retried request lands where the first one did.
func (s *Session) SetFolderOpen(id string, open bool) {
	for i, f := range s.OpenFolders {
		if f == id {
			if !open {
				s.OpenFolders = append(s.OpenFolders[:i], s.OpenFolders[i+1:]...)
			}
			return
		}
	}
	if open {
		s.OpenFolders = append(s.OpenFolders, id)
	}
}
