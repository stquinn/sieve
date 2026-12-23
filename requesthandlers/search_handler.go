package requesthandlers

import (
	"html/template"
	"net/http"

	"sieve/sieve"
	"sieve/sieve/domain"
	"sieve/sieve/notebook"

	"github.com/go-chi/chi/v5"
)

type SearchHandler struct {
	ServiceProvider *sieve.ServiceProvider
	Tmpl            *template.Template
}

func (h *SearchHandler) RegisterPaths(r chi.Router) {
	r.Get("/ui/views/sidebar/search", h.handleSidebarSearch)
}

// sidebarCriteria is what the sidebar search asks for: what the sidebar shows —
// filed notes, notebooks, buffers and chats — whose name, summary, tags or content hold q.
func (h *SearchHandler) sidebarCriteria(q string) domain.SearchCriteria {
	return domain.SearchCriteria{
		Terms:  q,
		Fields: domain.SearchFields{domain.SearchName, domain.SearchSummary, domain.SearchTags, domain.SearchContent},
		Kinds:  []string{string(domain.KindNote), string(notebook.KindDigitalNote), string(domain.KindBuffer), string(domain.ChatKind)},
	}
}

// search asks the search service, finding nothing when none is wired.
func (h *SearchHandler) search(criteria domain.SearchCriteria) []domain.Candidate {
	if h.ServiceProvider.Search == nil {
		return nil
	}
	return h.ServiceProvider.Search.Search(criteria)
}

func (h *SearchHandler) handleSidebarSearch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	query := r.URL.Query().Get("q")
	var results []domain.Candidate
	if query != "" {
		results = h.search(h.sidebarCriteria(query))
	}

	data := struct {
		Query   string
		Results []domain.Candidate
	}{
		Query:   query,
		Results: results,
	}

	templateName := "sidebar_search_results.html"
	if r.URL.Query().Get("list_only") == "true" {
		templateName = "sidebar_search_results_list.html"
	}

	if err := h.Tmpl.ExecuteTemplate(w, templateName, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
