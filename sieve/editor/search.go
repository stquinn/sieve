package editor

import (
	"slices"

	"sieve/sieve/domain"
	"sieve/sieve/notebook"
)

// SearchScope names which finding view is asking for hits: each scope asks the
// router for its own fields, kinds and ordering.
type SearchScope string

const (
	// SearchQuickSwitcher finds everything whose name, summary or tags hold the
	// query (and everything when the query is empty), with open tabs first.
	SearchQuickSwitcher SearchScope = "quick-switcher"
	// SearchSidebar finds what the sidebar shows — filed notes, notebooks,
	// buffers and chats — whose name, summary, tags or content hold the query;
	// an empty query asks nothing.
	SearchSidebar SearchScope = "sidebar"
)

// SearchHit is one row of a workspace search: the container it names, what the
// search found about it, and whether it is open in a tab of the session.
type SearchHit struct {
	// Container is the uuid of the container the hit names.
	Container string `json:"container"`
	// Title is what the hit is called.
	Title string `json:"title"`
	// Kind is the source's own noun: "note", "buffer", "chat", "digital-note", "ink-live".
	Kind string `json:"kind"`
	// Type is what the hit is within its kind when its source says (e.g. "diary").
	Type string `json:"type,omitempty"`
	// Folder is the folder the hit is filed in; empty at the library root and
	// for anything not filed.
	Folder string `json:"folder,omitempty"`
	// Detail disambiguates hits (folder / match snippet).
	Detail string `json:"detail,omitempty"`
	// Matched is the fields the search's terms were found in; empty when the
	// search had no terms.
	Matched domain.SearchFields `json:"matched,omitempty"`
	// At is the address of the place inside the target where the search's terms
	// were found, such as a notebook's page; empty when the hit is the target
	// as a whole.
	At string `json:"at,omitempty"`
	// IsOpen is whether Container is open in a tab of the session.
	IsOpen bool `json:"isOpen"`
}

func (ws *workspaceService) Search(scope SearchScope, q string) []SearchHit {
	hits := []SearchHit{}
	if ws.router == nil {
		return hits
	}
	var criteria domain.SearchCriteria
	switch scope {
	case SearchQuickSwitcher:
		criteria = domain.SearchCriteria{
			Terms:  q,
			Fields: domain.SearchFields{domain.SearchName, domain.SearchSummary, domain.SearchTags},
		}
	case SearchSidebar:
		if q == "" {
			return hits
		}
		criteria = domain.SearchCriteria{
			Terms:  q,
			Fields: domain.SearchFields{domain.SearchName, domain.SearchSummary, domain.SearchTags, domain.SearchContent},
			Kinds:  []string{string(domain.KindNote), string(notebook.KindDigitalNote), string(domain.KindBuffer), string(domain.ChatKind)},
		}
	default:
		return hits
	}

	var open map[string]bool
	if scope == SearchQuickSwitcher && ws.state != nil {
		open = make(map[string]bool)
		for _, t := range ws.state.LoadSession().Tabs {
			open[t.ID] = true
		}
	}

	for _, c := range ws.router.Search(criteria) {
		container := c.Container()
		hits = append(hits, SearchHit{
			Container: container,
			Title:     c.Title,
			Kind:      c.Kind,
			Type:      c.Type,
			Folder:    c.Folder,
			Detail:    c.Detail,
			Matched:   c.Matched,
			At:        c.At,
			IsOpen:    open[container],
		})
	}
	if scope == SearchQuickSwitcher {
		slices.SortStableFunc(hits, func(a, b SearchHit) int {
			switch {
			case a.IsOpen == b.IsOpen:
				return 0
			case a.IsOpen:
				return -1
			default:
				return 1
			}
		})
	}
	return hits
}
