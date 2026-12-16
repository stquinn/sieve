package editor

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"sieve/logger"
	"sieve/sieve/domain"
)

func (ws *workspaceService) OpenTab(id string) (PageSession, error) {
	tab, err := ws.tabFor(id)
	if err != nil {
		return PageSession{}, err
	}
	holds := false
	if tab.ContainerKind() != domain.TabKindPrompt {
		switch err := ws.editor.Open(id); {
		case err == nil:
			holds = true
		case !errors.Is(err, ErrHeld):
			return PageSession{}, err
		}
	}
	session, err := ws.updateSession(func(session *domain.Session) { session.OpenTab(tab, time.Now()) })
	if err != nil {
		if holds {
			ws.editor.Close(id)
		}
		return PageSession{}, err
	}
	return ws.PageSessionOf(session), nil
}

func (ws *workspaceService) Activate(uuid string) (PageSession, error) {
	now := time.Now()
	shown := false
	session, err := ws.updateSession(func(session *domain.Session) {
		for i, t := range session.Tabs {
			if t.ID == uuid {
				shown = true
				if i != session.ActiveIdx {
					session.Activate(i, now)
				}
				return
			}
		}
	})
	if err != nil {
		return PageSession{}, err
	}
	if !shown {
		return PageSession{}, fmt.Errorf("activate %q: %w", uuid, ErrNoTab)
	}
	ws.editor.Show(uuid)
	return ws.PageSessionOf(session), nil
}

func (ws *workspaceService) CloseTabs(ids []string) (PageSession, error) {
	var closed []string
	now := time.Now()
	session, err := ws.updateSession(func(session *domain.Session) {
		was := session.ActiveID()
		closed = session.CloseTabs(ids)
		if len(session.Tabs) > 0 && session.ActiveID() != was {
			session.Activate(session.ActiveIdx, now)
		}
	})
	if err != nil {
		return PageSession{}, err
	}
	for _, id := range closed {
		ws.editor.CloseDocument(id)
		ws.editor.Close(id)
	}
	if active := ws.editor.ActiveContainer(); active != "" {
		if _, shown := session.Tab(active); !shown {
			ws.editor.Hide(active)
		}
	}
	if len(session.Tabs) == 0 {
		if session, err = ws.FillEmptySession(); err != nil {
			return PageSession{}, err
		}
	}
	return ws.PageSessionOf(session), nil
}

func (ws *workspaceService) MoveTab(from, to int) (PageSession, error) {
	moved := false
	session, err := ws.updateSession(func(session *domain.Session) { moved = session.MoveTab(from, to) })
	if err != nil {
		return PageSession{}, err
	}
	if !moved {
		return PageSession{}, fmt.Errorf("editor: no tab moves from %d to %d", from, to)
	}
	return ws.PageSessionOf(session), nil
}

func (ws *workspaceService) FillEmptySession() (domain.Session, error) {
	buffer, err := ws.documents.New(domain.KindBuffer)
	if err != nil {
		return domain.Session{}, err
	}
	tab := domain.Tab{
		ID:          buffer.UUID(),
		Kind:        buffer.Kind(),
		Mode:        domain.ModeWysiwyg,
		DisplayName: buffer.Meta().DisplayName(),
		Status:      buffer.Kind().FiledStatus(),
	}
	now := time.Now()
	filled := false
	session, err := ws.updateSession(func(session *domain.Session) {
		if filled = len(session.Tabs) == 0; filled {
			session.OpenTab(tab, now)
		}
	})
	if err != nil || !filled {
		return session, err
	}
	if err := ws.editor.Open(tab.ID); err != nil {
		logger.Warn("editor: the buffer filling an empty session did not open", "uuid", tab.ID, "err", err)
	}
	return session, nil
}

// updateTab applies change to uuid's session tab (StateService.UpdateTab). A
// session that cannot be saved, or none kept, is logged.
func (ws *workspaceService) updateTab(uuid string, change func(*domain.Tab)) {
	state, err := ws.sessionKept()
	if err == nil {
		err = state.UpdateTab(uuid, change)
	}
	if err != nil {
		logger.Error("editor: could not update the session tab", "uuid", uuid, "err", err)
	}
}

func (ws *workspaceService) SetPresenting(uuid string, presenting bool) PageSession {
	ws.updateTab(uuid, func(t *domain.Tab) { t.Presenting = presenting })
	return ws.Session()
}

func (ws *workspaceService) SetScroll(uuid string, offset int) PageSession {
	ws.updateTab(uuid, func(t *domain.Tab) { t.Scroll = offset })
	return ws.Session()
}

func (ws *workspaceService) Focus(uuid string) {
	ws.editor.SetFocusedDocument(uuid)
	if ws.state != nil && ws.state.LoadSession().ShowsNonDocument(uuid) {
		return
	}
	if _, err := ws.documents.IncrementFocusCount(uuid); err != nil {
		logger.Debug("editor: focus on something that is no document", "uuid", uuid, "err", err)
	}
}

// updateSession is the session's StateService.UpdateSession; with no session
// to keep, it is refused.
func (ws *workspaceService) updateSession(edit func(*domain.Session)) (domain.Session, error) {
	state, err := ws.sessionKept()
	if err != nil {
		return domain.Session{}, err
	}
	return state.UpdateSession(edit)
}

// tabFor is the tab that shows id.
func (ws *workspaceService) tabFor(id string) (domain.Tab, error) {
	prompts, nodes := ws.prompts, ws.nodes
	if name, isPrompt := strings.CutPrefix(id, "prompt:"); isPrompt {
		tab := domain.Tab{ID: id, Kind: domain.TabKindPrompt, Mode: domain.ModeMarkdown, DisplayName: name + " Prompt", Status: domain.StatusFiled}
		if prompts != nil {
			for _, p := range prompts.ListPrompts() {
				if p.ID == id {
					tab.DisplayName = p.DisplayName
				}
			}
		}
		return tab, nil
	}
	if nodes == nil {
		return domain.Tab{}, fmt.Errorf("%w: %s: nothing resolves it", domain.ErrNotContainer, id)
	}
	node, err := nodes.Resolve(domain.NewContainerAddress(id))
	if err != nil {
		return domain.Tab{}, err
	}
	if !domain.ContainerKind(node.Kind).IsDocument() {
		name := node.Title
		if name == "" {
			name = node.Kind
		}
		return domain.Tab{ID: id, Kind: domain.ContainerKind(node.Kind), DisplayName: name}, nil
	}
	doc, err := ws.documents.LoadByUUID(node.ID)
	if err != nil {
		return domain.Tab{}, err
	}
	tab := domain.Tab{ID: id, Mode: domain.ModeWysiwyg}
	tab.Follow(doc)
	if mode := doc.Meta().All()["mode"]; mode != "" {
		tab.Mode = domain.EditorMode(mode)
	}
	return tab, nil
}
