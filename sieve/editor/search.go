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

// SearchHit is one row of a workspace search: the candidate found, the
// container it names, and whether it is open in a tab of the session.
type SearchHit struct {
	domain.Candidate
	// Container is the uuid of the container the hit names.
	Container string `json:"container"`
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
	if ws.state != nil {
		open = make(map[string]bool)
		for _, t := range ws.state.LoadSession().Tabs {
			open[t.ID] = true
		}
	}

	for _, c := range ws.router.Search(criteria) {
		container := c.Container()
		hits = append(hits, SearchHit{
			Candidate: c,
			Container: container,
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
