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
	ServiceProvider    *sieve.ServiceProvider
	Tmpl               *template.Template
	EmitPromptsChanged func()
	EmitSessionChanged func()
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

// handlePanelToggle flips one panel's visibility flag in the session, saves,
// broadcasts the session invalidation and answers 204. The page learns the new
// state by refetching the layout view on that broadcast.
func (h *SessionHandler) handlePanelToggle(w http.ResponseWriter, r *http.Request) {
	panel := chi.URLParam(r, "panel")
	var flag func(*domain.Session) *bool
	switch panel {
	case "sidebar":
		flag = func(s *domain.Session) *bool { return &s.ShowSidebar }
	case "meta":
		flag = func(s *domain.Session) *bool { return &s.ShowMeta }
	case "prompts":
		flag = func(s *domain.Session) *bool { return &s.ShowPrompts }
	case "toolbar":
		flag = func(s *domain.Session) *bool { return &s.ShowToolbar }
	case "linenumbers":
		flag = func(s *domain.Session) *bool { return &s.ShowLineNumbers }
	case "askpanel":
		flag = func(s *domain.Session) *bool { return &s.ShowAskPanel }
	default:
		http.Error(w, "unknown panel: "+panel, http.StatusNotFound)
		return
	}
	if _, err := h.ServiceProvider.State.UpdateSession(func(session *domain.Session) {
		shown := flag(session)
		*shown = !*shown
	}); err != nil {
		logger.Error("session: could not toggle a panel", "panel", panel, "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if panel == "prompts" && h.EmitPromptsChanged != nil {
		h.EmitPromptsChanged()
	}
	h.emitSessionChanged()
	w.WriteHeader(http.StatusNoContent)
}

func (h *SessionHandler) emitSessionChanged() {
	if h.EmitSessionChanged != nil {
		h.EmitSessionChanged()
	}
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
	h.emitSessionChanged()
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
