package requesthandlers

import (
	"html/template"
	"net/http"

	"sieve/sieve"

	"github.com/go-chi/chi/v5"
)

// InkHandler serves the Ink and Diary items of the sidebar's tree.
type InkHandler struct {
	ServiceProvider *sieve.ServiceProvider
	Tmpl            *template.Template
}

func (h *InkHandler) RegisterPaths(r chi.Router) {
	r.Get("/ui/views/sidebar/ink", h.handleSidebar)
	r.Get("/ui/views/sidebar/diary", h.handleDiarySidebar)
}

// handleSidebar writes the Ink item of the sidebar's tree, which the tree also renders in place.
func (h *InkHandler) handleSidebar(w http.ResponseWriter, r *http.Request) {
	if h.ServiceProvider.Notebooks != nil {
		h.item(w, "ink_sidebar.html", h.ServiceProvider.Notebooks.NotebookList())
	}
}

// handleDiarySidebar writes the Diary item of the sidebar's tree, which the tree also renders in
// place.
func (h *InkHandler) handleDiarySidebar(w http.ResponseWriter, r *http.Request) {
	if h.ServiceProvider.Notebooks != nil {
		h.item(w, "diary_sidebar.html", h.ServiceProvider.Notebooks.DiaryList())
	}
}

// item writes list, an item of the sidebar's tree, drawn by the template name.
func (h *InkHandler) item(w http.ResponseWriter, name string, list any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := h.Tmpl.ExecuteTemplate(w, name, sidebarPart{Data: list, Active: h.ServiceProvider.State.LoadSession().ActiveID()}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
