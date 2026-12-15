package requesthandlers

import (
	"html/template"
	"net/http"
	"sieve/sieve"
	"sieve/sieve/domain"

	"github.com/go-chi/chi/v5"
)

type SessionHandler struct {
	ServiceProvider *sieve.ServiceProvider
	Tmpl            *template.Template
}

// SessionLayoutView is what session_layout.html renders: the session's panel
// flags and the AI tier. The stylesheets key on the element it produces.
type SessionLayoutView struct {
	ShowSidebar     bool
	ShowMeta        bool
	ShowPrompts     bool
	ShowToolbar     bool
	ShowLineNumbers bool
	ShowAskPanel    bool
	Smart           bool
}

// NewSessionLayoutView reads the view state out of a session and a tier.
func NewSessionLayoutView(session domain.Session, tier domain.Tier) SessionLayoutView {
	return SessionLayoutView{
		ShowSidebar:     session.ShowSidebar,
		ShowMeta:        session.ShowMeta,
		ShowPrompts:     session.ShowPrompts,
		ShowToolbar:     session.ShowToolbar,
		ShowLineNumbers: session.ShowLineNumbers,
		ShowAskPanel:    session.ShowAskPanel,
		Smart:           tier == domain.TierSmart,
	}
}

func (h *SessionHandler) RegisterPaths(r chi.Router) {
	r.Get("/ui/views/session/layout", h.handleLayoutView)
}

// handleLayoutView renders the session layout state element from the current
// session and tier.
func (h *SessionHandler) handleLayoutView(w http.ResponseWriter, r *http.Request) {
	view := NewSessionLayoutView(h.ServiceProvider.State.LoadSession(), h.ServiceProvider.State.LoadSettings().Tier())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := h.Tmpl.ExecuteTemplate(w, "session_layout.html", view); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
