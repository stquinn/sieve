package requesthandlers

import (
	"fmt"
	"html/template"
	"net/http"
	"time"

	"sieve/logger"
	"sieve/sieve"
	"sieve/sieve/ink"
	"sieve/sieve/notebook"

	"github.com/go-chi/chi/v5"
)

// InkHandler serves Settings → Ink: the status fragment and its two actions, which take effect at
// once and answer with the fragment; the Ink and Diary items of the sidebar's tree; and a synced
// note's rename and delete.
type InkHandler struct {
	ServiceProvider *sieve.ServiceProvider
	Tmpl            *template.Template
}

// inkView is the payload of ink_status.html.
type inkView struct {
	Enabled    bool
	Supported  bool
	Key        string
	SieveID    string
	Link       string
	Problem    string
	Session    *inkSessionView
	Companions []notebook.Companion
	// Unreadable is how many synced notes hold records this Sieve does not understand.
	Unreadable int
	// Error is an action that failed, in words.
	Error string
}

// inkSessionView is a session's numbers as they are shown.
type inkSessionView struct {
	// Companion is the tablet the session was with: its device name, or its identity when it has none.
	Companion string
	Connect   string
	Records   int
	Received  string
	CatchUp   string
	// Throughput is "" when the catch-up was too short for a rate to mean anything.
	Throughput string
}

// inkRateFloor is the shortest catch-up a throughput is shown for.
const inkRateFloor = 50 * time.Millisecond

func (h *InkHandler) RegisterPaths(r chi.Router) {
	r.Get("/ui/views/settings/ink", h.handleStatus)
	r.Get("/ui/views/sidebar/ink", h.handleSidebar)
	r.Get("/ui/views/sidebar/diary", h.handleDiarySidebar)
	r.Post("/api/ink/enabled", h.handleEnabled)
	r.Post("/api/ink/key", h.handleNewKey)
}

func (h *InkHandler) handleStatus(w http.ResponseWriter, r *http.Request) {
	h.render(w, "")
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

// handleEnabled turns Ink on when the form carries ink_enabled, and off when it does not.
func (h *InkHandler) handleEnabled(w http.ResponseWriter, r *http.Request) {
	if h.ServiceProvider.Notebooks == nil {
		http.Error(w, "ink unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	failure := ""
	if err := h.ServiceProvider.Notebooks.SetSyncEnabled(r.PostForm.Get("ink_enabled") != ""); err != nil {
		logger.Error("ink: switching failed", "err", err.Error())
		failure = "Could not switch Notebooks: " + err.Error()
	}
	h.render(w, failure)
}

func (h *InkHandler) handleNewKey(w http.ResponseWriter, r *http.Request) {
	if h.ServiceProvider.Notebooks == nil {
		http.Error(w, "ink unavailable", http.StatusServiceUnavailable)
		return
	}
	failure := ""
	if err := h.ServiceProvider.Notebooks.NewKey(); err != nil {
		logger.Error("ink: minting a key failed", "err", err.Error())
		failure = "Could not make a new key: " + err.Error()
	}
	h.render(w, failure)
}

// render writes the status fragment, with failure shown when an action failed.
func (h *InkHandler) render(w http.ResponseWriter, failure string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if h.ServiceProvider.Notebooks == nil {
		return
	}
	view := h.view(h.ServiceProvider.Notebooks.Status())
	view.Error = failure
	if err := h.Tmpl.ExecuteTemplate(w, "ink_status.html", view); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// view is st as the fragment shows it.
func (h *InkHandler) view(st notebook.Status) inkView {
	v := inkView{
		Enabled: st.Enabled, Supported: st.Supported, Key: st.Key, SieveID: st.SieveID,
		Link: h.linkText(st.Link), Problem: st.Link.Problem, Companions: st.Companions,
	}
	for _, n := range st.Notes {
		if n.Unreadable {
			v.Unreadable++
		}
	}
	if st.HasSession {
		v.Session = &inkSessionView{}
		v.Session.show(st.Session, st.Companions)
	}
	return v
}

// show fills the view with n, its companion named as companions name it.
func (v *inkSessionView) show(n ink.SessionNumbers, companions []notebook.Companion) {
	v.Companion = n.Companion
	for _, c := range companions {
		if c.Identity == n.Companion && c.Device != "" {
			v.Companion = c.Device
		}
	}
	v.Connect, v.Records, v.CatchUp = v.duration(n.Connect), n.Records, v.duration(n.CatchUp)
	v.Received = fmt.Sprintf("%.1f kB", float64(n.Bytes)/1000)
	v.Throughput = ""
	if n.CatchUp >= inkRateFloor {
		v.Throughput = fmt.Sprintf("%.1f kB/s", n.KBps())
	}
}

// duration is d in whole milliseconds under a second, and in seconds to a tenth from one up.
func (v *inkSessionView) duration(d time.Duration) string {
	ms := d.Round(time.Millisecond)
	switch {
	case d <= 0:
		return "0 ms"
	case ms == 0:
		return "under 1 ms"
	case ms < time.Second:
		return fmt.Sprintf("%d ms", ms.Milliseconds())
	default:
		return fmt.Sprintf("%.1f s", d.Seconds())
	}
}

// linkText is the link's state in words.
func (h *InkHandler) linkText(state ink.LinkState) string {
	switch state.Phase {
	case ink.LinkConnected:
		return "Connected to " + state.Companion
	case ink.LinkLooking:
		return "Looking for a companion"
	default:
		return "Off"
	}
}
