package requesthandlers

import (
	"errors"
	"html/template"
	"net/http"
	"sieve/logger"
	"sieve/sieve"
	"sieve/sieve/domain"

	"github.com/go-chi/chi/v5"
)

// editorSwap is what editor.html mounts: the container, its kind and the mode
// it was last in.
type editorSwap struct {
	UUID string
	Mode string
	Kind string
}

type NoteHandler struct {
	ServiceProvider *sieve.ServiceProvider
	Tmpl            *template.Template
}

// RegisterPaths mounts a note's rename and delete. A note is a RESOURCE here:
// the method says what happens to it, so there is one path per note rather
// than one path per verb.
func (h *NoteHandler) RegisterPaths(r chi.Router) {
	r.Patch("/api/note/{id}", h.handleNotePatch)
	r.Delete("/api/note/{id}", h.handleNoteDelete)
}

// handleNotePatch changes a note's properties — today its display name, which
// is a rename on disk. It answers with the refreshed sidebar, because that is
// the view the rename dialog swapped from.
func (h *NoteHandler) handleNotePatch(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	req, err := requestBody{r}.notePatch()
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if req.Name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}

	renamed, err := h.ServiceProvider.Documents.Rename(id, req.Name)
	if errors.Is(err, domain.ErrNotContainer) || errors.Is(err, domain.ErrNotADocument) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if _, err := h.ServiceProvider.State.RenameTabs(id, renamed.Meta().DisplayName()); err != nil {
		logger.Error("note: could not rename the note's tab", "id", id, "err", err)
	}

	w.Header().Set("HX-Trigger", "notes:changed")
	SideBarHandler{h.ServiceProvider, h.Tmpl}.Render(w)
}

func (h *NoteHandler) handleNoteDelete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := h.ServiceProvider.Documents.Delete(id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	h.deletionReconciler().reconcile(w, id)
}

// deletionReconciler builds the shared second half of a deletion from this
// handler's own dependencies — the folder delete assembles the same seam from
// its own, so neither owns it and the two answer identically.
func (h *NoteHandler) deletionReconciler() deletionReconciler {
	return deletionReconciler{sp: h.ServiceProvider, tmpl: h.Tmpl}
}
