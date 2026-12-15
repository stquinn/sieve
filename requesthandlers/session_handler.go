package requesthandlers

import (
	"html/template"
	"net/http"
	"sieve/logger"
	"sieve/sieve"
	"sieve/sieve/domain"
	"strconv"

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
	r.Post("/api/session/toggle/{panel}", h.handlePanelToggle)
	r.Post("/api/session/layout", h.handleSessionLayout)
	r.Get("/ui/views/session/layout", h.handleLayoutView)
}

// handlePanelToggle shows the session's {panel} (a domain.Panel) when it is
// hidden and hides it when it is shown, and answers 204. A panel that is none
// of domain.Panel's changes nothing.
func (h *SessionHandler) handlePanelToggle(w http.ResponseWriter, r *http.Request) {
	panel := domain.Panel(chi.URLParam(r, "panel"))
	if _, err := h.ServiceProvider.State.UpdateSession(func(s *domain.Session) { s.TogglePanel(panel) }); err != nil {
		logger.Error("session: could not toggle a panel", "panel", panel, "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *SessionHandler) handleSessionLayout(w http.ResponseWriter, r *http.Request) {
	var sizes []func(*domain.Session)
	if v, err := strconv.Atoi(r.FormValue("sidebarWidth")); err == nil {
		sizes = append(sizes, func(s *domain.Session) { s.SidebarWidth = v })
	}
	if v, err := strconv.Atoi(r.FormValue("metaWidth")); err == nil {
		sizes = append(sizes, func(s *domain.Session) { s.MetaWidth = v })
	}
	if v, err := strconv.Atoi(r.FormValue("promptsHeight")); err == nil {
		sizes = append(sizes, func(s *domain.Session) { s.PromptsHeight = v })
	}
	if v, err := strconv.Atoi(r.FormValue("askPanelHeight")); err == nil {
		sizes = append(sizes, func(s *domain.Session) { s.AskPanelHeight = v })
	}
	if _, err := h.ServiceProvider.State.UpdateSession(func(session *domain.Session) {
		for _, size := range sizes {
			size(session)
		}
	}); err != nil {
		logger.Error("session: could not save the layout", "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
