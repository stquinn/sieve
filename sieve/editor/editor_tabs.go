package editor

import (
	"errors"
	"fmt"
	"strings"
	"time"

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
func (es *EditorService) OpenTab(id string) (domain.Tab, error) {
	tab, err := es.tabFor(id)
	if err != nil {
		return domain.Tab{}, err
	}
	session, err := es.updateSession(func(session *domain.Session) { session.OpenTab(tab, time.Now()) })
	if err != nil {
		return domain.Tab{}, err
	}
	return session.Tabs[session.ActiveIdx], nil
}

// CloseTabs closes every session tab whose id is in ids (domain.Session.CloseTabs)
// and answers the tab active afterwards. Each document whose tab closed is
// flushed and filed on close (CloseDocument). A session left with no tab is
// given a new buffer as its one tab (FillEmptySession).
func (es *EditorService) CloseTabs(ids []string) (domain.Tab, error) {
	var closed []string
	now := time.Now()
	session, err := es.updateSession(func(session *domain.Session) {
		wasActive := session.ActiveID()
		closed = session.CloseTabs(ids)
		if len(session.Tabs) > 0 && session.ActiveID() != wasActive {
			session.Activate(session.ActiveIdx, now)
		}
	})
	if err != nil {
		return domain.Tab{}, err
	}
	for _, id := range closed {
		es.CloseDocument(id)
	}
	if len(session.Tabs) == 0 {
		if session, err = es.FillEmptySession(); err != nil {
			return domain.Tab{}, err
		}
	}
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
// active, and answers the session; a session that has a tab is left as it is.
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
	return es.updateSession(func(session *domain.Session) {
		if len(session.Tabs) == 0 {
			session.OpenTab(tab, now)
		}
	})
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
