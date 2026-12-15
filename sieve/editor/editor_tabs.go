package editor

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"sieve/logger"
	"sieve/sieve/ai"
	"sieve/sieve/domain"
)

// PromptList is the prompts a tab can show, as ai.PromptService lists them.
type PromptList interface {
	ListPrompts() []ai.PromptEntry
}

// SetPrompts registers the prompts a prompt tab is named from. Without them a
// prompt tab is named for its task.
func (es *EditorService) SetPrompts(prompts PromptList) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.prompts = prompts
}

// OpenTab opens a session tab of id and makes it the active one, or makes the
// tab already open of id active, and answers that tab. id is a prompt's id
// (ai.PromptEntry.ID) or a container's uuid, which is resolved through the
// node resolver: a document's tab carries its filed status, the intent the
// user declared for it and the mode it was last shown in, any other node's its
// kind and title. An id that resolves to nothing is refused, opening nothing.
//
// The tab is the person's hold: a tab it opens for a container takes the hold
// (Open), and one already open takes none, a prompt's never. A container that
// will not open is refused, opening no tab. The tab activated is told as an
// activation (activated).
func (es *EditorService) OpenTab(id string) (domain.Tab, error) {
	tab, err := es.tabFor(id)
	if err != nil {
		return domain.Tab{}, err
	}
	holds := tab.ContainerKind() != domain.TabKindPrompt && !es.held(id)
	if holds {
		if err := es.Open(id); err != nil {
			return domain.Tab{}, err
		}
	}
	was := es.ActiveContainer()
	session, err := es.updateSession(func(session *domain.Session) { session.OpenTab(tab, time.Now()) })
	if err != nil {
		if holds {
			es.Close(id)
		}
		return domain.Tab{}, err
	}
	es.activated(was, session.ActiveID())
	return session.Tabs[session.ActiveIdx], nil
}

// activated follows the active tab moving from the container was to now: the
// focus on another container clears, and now is checked by the inspection
// engine. Staying on the same tab does nothing.
func (es *EditorService) activated(was, now string) {
	if was == now {
		return
	}
	if focused := es.FocusedDocument(); focused != "" && focused != now {
		es.clearFocus(focused)
	}
	es.mu.RLock()
	inspection := es.inspection
	es.mu.RUnlock()
	if inspection != nil && now != "" {
		inspection.CheckAndPush(now)
	}
}

// CloseTabs closes every session tab whose id is in ids (domain.Session.CloseTabs)
// and answers the tab active afterwards. Each document whose tab closed is
// flushed and filed on close (CloseDocument), and the person's hold each closed
// tab kept is released (Close). A session left with no tab is given a new
// buffer as its one tab (FillEmptySession), held as every tab is.
func (es *EditorService) CloseTabs(ids []string) (domain.Tab, error) {
	var closed []string
	var was string
	now := time.Now()
	session, err := es.updateSession(func(session *domain.Session) {
		was = session.ActiveID()
		closed = session.CloseTabs(ids)
		if len(session.Tabs) > 0 && session.ActiveID() != was {
			session.Activate(session.ActiveIdx, now)
		}
	})
	if err != nil {
		return domain.Tab{}, err
	}
	for _, id := range closed {
		es.CloseDocument(id)
		es.Close(id)
	}
	if len(session.Tabs) == 0 {
		if session, err = es.FillEmptySession(); err != nil {
			return domain.Tab{}, err
		}
	}
	es.activated(was, session.ActiveID())
	return session.Tabs[session.ActiveIdx], nil
}

// MoveTab moves the session tab at index from to the insertion position to
// (domain.Session.MoveTab). An index that names no tab or position is refused,
// changing nothing.
func (es *EditorService) MoveTab(from, to int) error {
	moved := false
	if _, err := es.updateSession(func(session *domain.Session) { moved = session.MoveTab(from, to) }); err != nil {
		return err
	}
	if !moved {
		return fmt.Errorf("editor: no tab moves from %d to %d", from, to)
	}
	return nil
}

// FillEmptySession gives a session with no tab a new buffer as its one tab,
// active and held (Open), and answers the session; a session that has a tab is
// left as it is.
func (es *EditorService) FillEmptySession() (domain.Session, error) {
	buffer, err := es.documents.New(domain.KindBuffer)
	if err != nil {
		return domain.Session{}, err
	}
	tab := domain.Tab{
		ID:          buffer.UUID(),
		Kind:        string(buffer.Kind()),
		Mode:        "wysiwyg",
		DisplayName: buffer.Meta().DisplayName(),
		Status:      buffer.Kind().FiledStatus(),
	}
	now := time.Now()
	filled := false
	session, err := es.updateSession(func(session *domain.Session) {
		if filled = len(session.Tabs) == 0; filled {
			session.OpenTab(tab, now)
		}
	})
	if err != nil || !filled {
		return session, err
	}
	if err := es.Open(tab.ID); err != nil {
		logger.Warn("editor: the buffer filling an empty session did not open", "uuid", tab.ID, "err", err)
	}
	return session, nil
}

// updateTab applies change to uuid's session tab and saves the session; a uuid
// with no tab changes nothing. change runs inside StateService.UpdateSession's
// edit and is bound as edit is. A session that cannot be saved is logged.
func (es *EditorService) updateTab(uuid string, change func(*domain.Tab)) {
	if _, err := es.updateSession(func(session *domain.Session) {
		for i := range session.Tabs {
			if session.Tabs[i].ID == uuid {
				change(&session.Tabs[i])
				return
			}
		}
	}); err != nil {
		logger.Error("editor: could not update the session tab", "uuid", uuid, "err", err)
	}
}

// SetPresenting records on container uuid's tab whether it was left in
// Presentation Mode. A uuid with no tab changes nothing.
func (es *EditorService) SetPresenting(uuid string, presenting bool) {
	es.updateTab(uuid, func(t *domain.Tab) { t.Presenting = presenting })
}

// SetScroll records on tab uuid's the scroll position offset, in its surface's
// own pixels. A uuid with no tab changes nothing.
func (es *EditorService) SetScroll(uuid string, offset int) {
	es.updateTab(uuid, func(t *domain.Tab) { t.Scroll = offset })
}

// Focus records that the person is dwelling on container uuid: as the run's
// focused container (SetFocusedDocument), and, when it is a document, as one
// more focus in its own count (services.DocumentService.IncrementFocusCount).
// A uuid naming no document counts nothing.
func (es *EditorService) Focus(uuid string) {
	es.SetFocusedDocument(uuid)
	es.mu.RLock()
	state := es.state
	es.mu.RUnlock()
	if state != nil && state.LoadSession().ShowsNonDocument(uuid) {
		return
	}
	if _, err := es.documents.IncrementFocusCount(uuid); err != nil {
		logger.Debug("editor: focus on something that is no document", "uuid", uuid, "err", err)
	}
}

// updateSession is the session's StateService.UpdateSession; with no session
// to keep, it is refused.
func (es *EditorService) updateSession(edit func(*domain.Session)) (domain.Session, error) {
	es.mu.RLock()
	state := es.state
	es.mu.RUnlock()
	if state == nil {
		return domain.Session{}, errors.New("editor: there is no session to keep tabs in")
	}
	return state.UpdateSession(edit)
}

// tabFor is the tab that shows id.
func (es *EditorService) tabFor(id string) (domain.Tab, error) {
	es.mu.RLock()
	prompts, nodes := es.prompts, es.nodes
	es.mu.RUnlock()
	if name, isPrompt := strings.CutPrefix(id, "prompt:"); isPrompt {
		tab := domain.Tab{ID: id, Kind: string(domain.TabKindPrompt), Mode: "markdown", DisplayName: name + " Prompt", Status: "filed"}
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
		return domain.Tab{ID: id, Kind: node.Kind, DisplayName: name}, nil
	}
	doc, err := es.documents.LoadByUUID(node.ID)
	if err != nil {
		return domain.Tab{}, err
	}
	tab := domain.Tab{ID: id, Mode: "wysiwyg"}
	tab.Follow(doc)
	if mode := doc.Meta().All()["mode"]; mode != "" {
		tab.Mode = mode
	}
	return tab, nil
}
