package requesthandlers

import (
	"html/template"
	"net/http"

	"sieve/sieve"
	"sieve/sieve/editor"

	"github.com/go-chi/chi/v5"
)

type SearchHandler struct {
	ServiceProvider *sieve.ServiceProvider
	Tmpl            *template.Template
}

func (h *SearchHandler) RegisterPaths(r chi.Router) {
	r.Get("/ui/views/sidebar/search", h.handleSidebarSearch)
}

func (h *SearchHandler) handleSidebarSearch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	query := r.URL.Query().Get("q")
	var results []editor.SearchHit
	if h.ServiceProvider.Workspace != nil {
		results = h.ServiceProvider.Workspace.Search(editor.SearchSidebar, query)
	}

	data := struct {
		Query   string
		Results []editor.SearchHit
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
