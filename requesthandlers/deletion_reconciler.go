package requesthandlers

import (
	"fmt"
	"html/template"
	"net/http"
	"sieve/logger"
	"sieve/sieve"
	"sieve/sieve/domain"
	"time"
)

// deletionReconciler is the half of a deletion that is the same whichever
// handler performed it: the server-side session sweep, and the sidebar the
// client shows afterwards.
//
// Several handlers can destroy an open container — a note's own delete, a
// notebook's, and a folder delete that takes every document beneath it — and
// past the store call the requests are one event. The session must stop naming
// containers that no longer exist; the page hears the session written and mounts
// the tab it now makes active.
type deletionReconciler struct {
	sp   *sieve.ServiceProvider
	tmpl *template.Template
}

// reconcile finishes a deletion whose containers are already gone from the
// store: it prunes the session of every deleted uuid and writes the sidebar as
// an out-of-band swap, which is the whole of the response. The deletion itself
// was announced by the service that deleted.
//
// It is terminal: the response is written here, so a failure is reported and
// nothing follows.
func (d deletionReconciler) reconcile(w http.ResponseWriter, deleted ...string) {
	if _, err := d.pruneSession(deleted); err != nil {
		logger.Error("deletion: could not prune the session", "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("HX-Trigger", "notes:changed")

	// The sidebar rides back as an INNERHTML out-of-band swap, never outerHTML:
	// #htmx-sidebar is declared once in index.html carrying its layout style and
	// its whole refresh-trigger set, and replacing that host with a div spelled
	// here would strip both for the rest of the session. The wrapper below is
	// discarded by htmx — only its children land — so the host survives and the
	// tree is already fresh, with no follow-up request.
	fmt.Fprint(w, `<div hx-swap-oob="innerHTML:#htmx-sidebar">`)
	SideBarHandler{d.sp, d.tmpl}.Render(w)
	fmt.Fprint(w, `</div>`)
}

// pruneSession drops every deleted uuid from the session's tabs, saves, and
// returns the session. Unless it answers an error, the session has at least one
// tab: a workspace with none has no editor to mount, so an emptied strip is
// given a fresh note (editor.WorkspaceService.FillEmptySession) rather than a
// blank window.
//
// The active tab is re-pointed by counting the survivors BEFORE it rather than
// by clamping its index. A deletion can take any number of tabs from anywhere
// in the strip, so an index left untouched names whichever note slid into the
// slot: the count is what keeps the tab the user was reading active, and when
// that tab is itself one of the dead the same count lands on the one the strip
// closes up onto.
func (d deletionReconciler) pruneSession(deleted []string) (domain.Session, error) {
	gone := make(map[string]bool, len(deleted))
	for _, uuid := range deleted {
		gone[uuid] = true
	}
	now := time.Now()
	session, err := d.sp.State.UpdateSession(func(session *domain.Session) {
		wasActive := session.ActiveID()
		kept := []domain.Tab{}
		slot := 0
		for i, t := range session.Tabs {
			if gone[t.ID] {
				continue
			}
			if i < session.ActiveIdx {
				slot++
			}
			kept = append(kept, t)
		}
		session.Tabs = kept

		session.ActiveIdx = slot
		if session.ActiveIdx > len(kept)-1 {
			session.ActiveIdx = len(kept) - 1
		}
		if session.ActiveIdx < 0 {
			session.ActiveIdx = 0
		}
		if len(kept) > 0 && session.ActiveID() != wasActive {
			session.Activate(session.ActiveIdx, now)
		}
	})
	if err != nil {
		return session, err
	}
	if len(session.Tabs) == 0 {
		return d.sp.Workspace.FillEmptySession()
	}
	return session, nil
}
