package requesthandlers

import (
	"html/template"
	"net/http"
	"sieve/sieve"

	"github.com/go-chi/chi/v5"
)

type TabHandler struct {
	ServiceProvider *sieve.ServiceProvider
	Tmpl            *template.Template
}

func (h *TabHandler) RegisterPaths(r chi.Router) {
	r.Get("/ui/views/tabs", h.handleTabs)
}

func (h *TabHandler) handleTabs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	if h.ServiceProvider.State == nil {
		return
	}

	session := h.ServiceProvider.State.LoadSession()
	// A tab's name, kind and a document's filed status are read from its
	// container as stored now: the session holds only what they were when the
	// tab was last saved.
	if h.ServiceProvider.Containers != nil {
		session.Tabs = h.ServiceProvider.Containers.RefreshTabs(session.Tabs)
	}
	if err := h.Tmpl.ExecuteTemplate(w, "tabbar.html", session); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
