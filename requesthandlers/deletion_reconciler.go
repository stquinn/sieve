package requesthandlers

import (
	"fmt"
	"html/template"
	"net/http"
	"sieve/sieve"
)

// deletionReconciler is the half of a deletion that is the same whichever
// handler performed it: the sidebar the client shows afterwards.
//
// Several handlers can destroy an open container — a note's own delete, a
// notebook's, and a folder delete that takes every document beneath it. The
// service that deleted each container tells it, and the workspace closes every
// tab showing it (editor.WorkspaceService); the page hears the session written
// and mounts the tab it now makes active.
type deletionReconciler struct {
	sp   *sieve.ServiceProvider
	tmpl *template.Template
}

// reconcile finishes a deletion whose containers are already gone from the
// store by writing the sidebar as an out-of-band swap, which is the whole of the
// response.
func (d deletionReconciler) reconcile(w http.ResponseWriter) {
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
