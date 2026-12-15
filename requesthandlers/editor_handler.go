package requesthandlers

import (
	"html/template"
	"net/http"

	"sieve/sieve"

	"github.com/go-chi/chi/v5"
)

type EditorHandler struct {
	ServiceProvider *sieve.ServiceProvider
	Tmpl            *template.Template
}

// RegisterPaths mounts the editor shell fragment.
func (h *EditorHandler) RegisterPaths(r chi.Router) {
	r.Get("/ui/views/editor", h.handleEditorShell)
}

func (h *EditorHandler) handleEditorShell(w http.ResponseWriter, r *http.Request) {
	uuid := r.URL.Query().Get("uuid")
	mode := r.URL.Query().Get("mode")
	if mode == "" {
		mode = "wysiwyg"
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := h.Tmpl.ExecuteTemplate(w, "editor.html", editorSwap{UUID: uuid, Mode: mode, Kind: h.tabKind(uuid)}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// tabKind is the kind of uuid's session tab, or empty when no tab shows it.
func (h *EditorHandler) tabKind(uuid string) string {
	if h.ServiceProvider.State == nil {
		return ""
	}
	for _, t := range h.ServiceProvider.State.LoadSession().Tabs {
		if t.ID == uuid {
			return string(t.ContainerKind())
		}
	}
	return ""
}
