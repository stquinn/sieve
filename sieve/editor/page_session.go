package editor

import "sieve/sieve/domain"

// EventSessionUpdated is the event of a SessionUpdated.
const EventSessionUpdated domain.EventName = "session:updated"

// SessionUpdated is a write of the session: the parts of it the write changed
// (domain.Session.Changes), empty, never nil, for a write that changed none, and
// the session written, as the page paints it, whole. A view that refetches what
// it shows does so when Parts names a part it shows.
type SessionUpdated struct {
	Parts   []domain.SessionPart `json:"parts"`
	Session PageSession          `json:"session"`
}

func (SessionUpdated) EventName() domain.EventName { return EventSessionUpdated }

// PageSession is the session as the page paints it: its tabs in the order the
// strip shows them, the one active, and the panels shown with their sizes. Each
// tab that shows a stored container carries that container's kind, name, filed
// status and intent as the store holds them when the session is read.
type PageSession struct {
	// Tabs is every open tab in order; empty, never nil, when none is.
	Tabs []PageTab `json:"tabs"`
	// Active is the id of the active tab; "" when there is no tab.
	Active string `json:"active"`
	// Panels is which panels are shown.
	Panels PagePanels `json:"panels"`
	// Sizes is how big the resizable panels are.
	Sizes domain.PanelSizes `json:"sizes"`
}

// PageTab is one tab of a PageSession.
type PageTab struct {
	// ID is the tab's id: a container's uuid, or a prompt's id.
	ID string `json:"id"`
	// Kind is what the tab shows (domain.Tab.ContainerKind).
	Kind domain.ContainerKind `json:"kind"`
	// Name is what the tab is called; "" when nothing names it.
	Name string `json:"name"`
	// Status is whether what the tab shows is filed.
	Status domain.FilingStatus `json:"status"`
	// Intent is what the person declared the document the tab shows is for.
	Intent domain.UserIntent `json:"intent"`
	// Mode is the shape the tab was last shown in; "" for a tab never given one.
	Mode domain.EditorMode `json:"mode"`
	// Presenting is whether the tab was left in Presentation Mode.
	Presenting bool `json:"presenting"`
	// Scroll is where the tab was left scrolled to, in its surface's own pixels.
	Scroll int `json:"scroll"`
	// LastViewed is when the tab last became the active one, in Unix
	// milliseconds; 0 when that is not known.
	LastViewed int64 `json:"lastViewed"`
}

// PagePanels is which panels of the workspace a session shows.
type PagePanels struct {
	Sidebar     bool `json:"sidebar"`
	Meta        bool `json:"meta"`
	Prompts     bool `json:"prompts"`
	Toolbar     bool `json:"toolbar"`
	AskPanel    bool `json:"askPanel"`
	LineNumbers bool `json:"lineNumbers"`
}

func (ws *workspaceService) Session() PageSession {
	if ws.state == nil {
		return ws.PageSessionOf(domain.Session{})
	}
	return ws.PageSessionOf(ws.state.LoadSession())
}

func (ws *workspaceService) PageSessionOf(session domain.Session) PageSession {
	tabs := session.Tabs
	if ws.containers != nil {
		tabs = ws.containers.RefreshTabs(tabs)
	}
	page := PageSession{
		Tabs:   make([]PageTab, 0, len(tabs)),
		Active: session.ActiveID(),
		Panels: PagePanels{
			Sidebar: session.ShowSidebar, Meta: session.ShowMeta, Prompts: session.ShowPrompts,
			Toolbar: session.ShowToolbar, AskPanel: session.ShowAskPanel, LineNumbers: session.ShowLineNumbers,
		},
		Sizes: domain.PanelSizes{
			SidebarWidth: session.SidebarWidth, MetaWidth: session.MetaWidth,
			PromptsHeight: session.PromptsHeight, AskPanelHeight: session.AskPanelHeight,
		},
	}
	for _, t := range tabs {
		page.Tabs = append(page.Tabs, PageTab{
			ID: t.ID, Kind: t.ContainerKind(), Name: t.DisplayName, Status: t.Status, Intent: t.UserIntent,
			Mode: t.Mode, Presenting: t.Presenting, Scroll: t.Scroll, LastViewed: t.LastViewed,
		})
	}
	return page
}
