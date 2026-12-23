package requesthandlers

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"time"

	"sieve/logger"
	"sieve/sieve"
	"sieve/sieve/domain"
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

// inkView is the payload of ink_status.html: the sync as the Notebooks tab
// shows it, and Error, an action that failed, in words.
type inkView struct {
	notebook.SyncView
	Error string
}

// inkTreeID is the Ink item's id among the tree's expanded folders (domain.Session.OpenFolders).
// A folder's id is a uuid, so it is never this.
const inkTreeID = "ink"

// inkSidebarView is the payload of ink_sidebar.html, the Ink item at the top of the sidebar's
// tree, which shows nothing while Ink is disabled.
type inkSidebarView struct {
	Enabled bool
	// ID is the item's id among the expanded folders; Open is its being expanded.
	ID   string
	Open bool
	// Live is the Live view while it exists, otherwise nil.
	Live *inkLiveItem
	// Notes are the synced notes that are not diary chunks; Facts every synced note, diary chunks
	// too, whose menu a tab's must be told of: one whose delete is refused or whose name is fixed.
	Notes []inkNoteItem
	Facts []inkNoteItem
}

// inkLiveItem is the Live view as the sidebar lists it.
type inkLiveItem struct {
	UUID   string
	Device string
	// Note is the title of the note being written.
	Note    string
	Waiting bool
	// Active is the Live view being the active tab.
	Active bool
}

// inkNoteItem is a synced note as the sidebar lists it.
type inkNoteItem struct {
	UUID       string
	Title      string
	Pages      int
	Active     bool
	Whiteboard bool
	// Absent is the note not on its tablet now (notebook.SyncedNote.Absent).
	Absent bool
	// Unreadable is the note holding records this Sieve does not understand (notebook.SyncedNote.Unreadable).
	Unreadable bool
	// DeleteRefused is why Delete is refused now, "" when it is allowed.
	DeleteRefused string
	// NameFixed is the note a person may not rename (notebook.SyncedNote.NameFixed).
	NameFixed bool
	// Diary is the note being a diary chunk.
	Diary bool
	// Depth is the row's depth in the tree.
	Depth int
}

// diaryTreeID is the Diary item's id among the tree's expanded folders (domain.Session.OpenFolders).
// A folder's id is a uuid, so it is never this.
const diaryTreeID = "diary"

// diarySidebarView is the payload of diary_sidebar.html, the Diary item after Notebooks, which
// shows nothing while Ink is disabled or no diary chunk is held.
type diarySidebarView struct {
	Shown bool
	// ID is the item's id among the expanded folders; Open is its being expanded.
	ID   string
	Open bool
	// Device is the id of the device whose today the item's row opens, "" for the diary newest
	// written in when there are several.
	Device string
	// Devices are the diaries, one row each, while there are several; Chunks the only diary's
	// chunks otherwise. Both are newest first.
	Devices []diaryDeviceItem
	Chunks  []inkNoteItem
}

// diaryDeviceItem is one device's diary as the sidebar lists it.
type diaryDeviceItem struct {
	ID     string
	Name   string
	Chunks []inkNoteItem
}

// inkDeleteRefused is why Sieve's copy of a notebook its tablet still offers is not deleted.
const inkDeleteRefused = "The tablet still has this notebook. Delete it there, or stop sharing it, first."

// inkNameFixed is why a notebook its tablet names is not renamed.
const inkNameFixed = "This notebook is named on its tablet."


func (h *InkHandler) RegisterPaths(r chi.Router) {
	r.Get("/ui/views/settings/ink", h.handleStatus)
	r.Get("/ui/views/sidebar/ink", h.handleSidebar)
	r.Get("/ui/views/sidebar/diary", h.handleDiarySidebar)
	r.Post("/api/ink/enabled", h.handleEnabled)
	r.Post("/api/ink/key", h.handleNewKey)
	r.Post("/api/ink/notes/{uuid}/rename", h.handleRename)
	r.Delete("/api/ink/notes/{uuid}", h.handleDelete)
}

// handleDelete deletes Sieve's copy of a synced note through the editor and answers with the
// workspace, as a note's delete does; a notebook its tablet still offers is 409, a uuid that names
// no container is 404.
func (h *InkHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	if h.ServiceProvider.Editor == nil {
		http.Error(w, "Notebooks are unavailable.", http.StatusServiceUnavailable)
		return
	}
	uuid := chi.URLParam(r, "uuid")
	if err := h.ServiceProvider.Workspace.Delete(uuid); err != nil {
		if errors.Is(err, domain.ErrNotContainer) {
			http.Error(w, "No such notebook.", http.StatusNotFound)
			return
		}
		if errors.Is(err, notebook.ErrStillOffered) {
			http.Error(w, inkDeleteRefused, http.StatusConflict)
			return
		}
		logger.Error("ink: deleting a note", "err", err.Error())
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	deletionReconciler{sp: h.ServiceProvider, tmpl: h.Tmpl}.reconcile(w)
}

// handleRename gives a synced note the form's name by hand through the editor, a blank one handing
// naming back to the AI, and answers 204, or with why not in words: a name too long for the tablet
// is 400, a uuid that names no container 404.
func (h *InkHandler) handleRename(w http.ResponseWriter, r *http.Request) {
	if h.ServiceProvider.Editor == nil {
		http.Error(w, "Notebooks are unavailable.", http.StatusServiceUnavailable)
		return
	}
	_, err := h.ServiceProvider.Workspace.Rename(chi.URLParam(r, "uuid"), r.FormValue("name"))
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, notebook.ErrNotebookNameTooLong):
		http.Error(w, fmt.Sprintf("A notebook's name can be at most %d bytes long.", notebook.MaxNotebookNameBytes), http.StatusBadRequest)
	case errors.Is(err, notebook.ErrNotebookNamedByTablet):
		http.Error(w, inkNameFixed, http.StatusConflict)
	case errors.Is(err, domain.ErrNotContainer):
		http.Error(w, "No such notebook.", http.StatusNotFound)
	default:
		logger.Error("ink: renaming a note", "err", err.Error())
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (h *InkHandler) handleStatus(w http.ResponseWriter, r *http.Request) {
	h.render(w, "")
}

// handleSidebar writes the Ink item of the sidebar's tree, which the tree also renders in place.
func (h *InkHandler) handleSidebar(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if h.ServiceProvider.Notebooks == nil || h.ServiceProvider.State == nil {
		return
	}
	var v inkSidebarView
	v.show(h.ServiceProvider.Notebooks.Status(), h.ServiceProvider.State.LoadSession())
	if err := h.Tmpl.ExecuteTemplate(w, "ink_sidebar.html", v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// show fills the view with st as the tree's Ink item shows it in session: expanded as session
// remembers it, the active tab's row marked; nothing while Ink is disabled.
func (v *inkSidebarView) show(st notebook.Status, session domain.Session) {
	*v = inkSidebarView{}
	if !st.Enabled {
		return
	}
	active := ""
	if session.ActiveIdx >= 0 && session.ActiveIdx < len(session.Tabs) {
		active = session.Tabs[session.ActiveIdx].ID
	}
	v.Enabled, v.ID, v.Open = true, inkTreeID, slices.Contains(session.OpenFolders, inkTreeID)
	v.Notes = make([]inkNoteItem, 0, len(st.Notes))
	if live := st.Live; live.Present {
		v.Live = &inkLiveItem{UUID: live.UUID, Device: live.Device, Note: live.NoteTitle, Waiting: live.Waiting, Active: live.UUID == active}
	}
	for _, n := range st.Notes {
		var item inkNoteItem
		item.show(n, active, 1)
		if item.DeleteRefused != "" || item.NameFixed {
			v.Facts = append(v.Facts, item)
		}
		if !n.DiaryChunk() {
			v.Notes = append(v.Notes, item)
		}
	}
}

// show fills the item with n as a row at depth shows it, marked when active is its uuid.
func (it *inkNoteItem) show(n notebook.SyncedNote, active string, depth int) {
	title := n.Name
	if title == "" {
		title = notebook.UntitledNotebook
	}
	refused := ""
	if n.Deletion == notebook.DeleteRefused {
		refused = inkDeleteRefused
	}
	*it = inkNoteItem{UUID: n.UUID, Title: title, Pages: n.Pages, Active: n.UUID == active, Whiteboard: n.Whiteboard,
		Absent: n.Absent, Unreadable: n.Unreadable, DeleteRefused: refused, NameFixed: n.NameFixed, Diary: n.DiaryChunk(), Depth: depth}
}

// showChunk fills the item with the diary chunk n as a row at depth shows it: named by its period
// as a month in English (November 2026), or as a note is when it has no period.
func (it *inkNoteItem) showChunk(n notebook.SyncedNote, active string, depth int) {
	it.show(n, active, depth)
	if month, err := time.Parse("2006-01", n.Period); err == nil {
		it.Title = month.Format("January 2006")
	}
}

// handleDiarySidebar writes the Diary item of the sidebar's tree, which the tree also renders in
// place.
func (h *InkHandler) handleDiarySidebar(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if h.ServiceProvider.Notebooks == nil || h.ServiceProvider.State == nil {
		return
	}
	var v diarySidebarView
	v.show(h.ServiceProvider.Notebooks.Status(), h.ServiceProvider.State.LoadSession())
	if err := h.Tmpl.ExecuteTemplate(w, "diary_sidebar.html", v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// show fills the view with the diaries of st as the tree's Diary item shows them in session:
// expanded as session remembers it, the active tab's row marked, the chunks newest first, under a
// row per device when there are several; nothing while Ink is disabled or no chunk is held.
func (v *diarySidebarView) show(st notebook.Status, session domain.Session) {
	*v = diarySidebarView{}
	diaries := st.Diaries()
	if !st.Enabled || len(diaries) == 0 {
		return
	}
	active := session.ActiveID()
	v.Shown, v.ID, v.Open = true, diaryTreeID, slices.Contains(session.OpenFolders, diaryTreeID)
	chunks := func(d notebook.Diary, depth int) []inkNoteItem {
		items := make([]inkNoteItem, len(d.Chunks))
		for i, n := range d.Chunks {
			items[len(items)-1-i].showChunk(n, active, depth)
		}
		return items
	}
	if len(diaries) == 1 {
		v.Device, v.Chunks = diaries[0].DeviceID, chunks(diaries[0], 1)
		return
	}
	for _, d := range diaries {
		name := d.Device
		if name == "" {
			name = "Unnamed device"
		}
		v.Devices = append(v.Devices, diaryDeviceItem{ID: d.DeviceID, Name: name, Chunks: chunks(d, 2)})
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
	view := inkView{SyncView: h.ServiceProvider.Notebooks.Status().View()}
	view.Error = failure
	if err := h.Tmpl.ExecuteTemplate(w, "ink_status.html", view); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

