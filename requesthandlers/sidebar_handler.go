package requesthandlers

import (
	"fmt"
	"html/template"
	"net/http"
	"strconv"

	"sieve/logger"
	"sieve/sieve"
	"sieve/sieve/editor"

	"github.com/go-chi/chi/v5"
)

type SideBarHandler struct {
	ServiceProvider *sieve.ServiceProvider
	Tmpl            *template.Template
}

func (s *SideBarHandler) RegisterPaths(r chi.Router) {
	r.Get("/ui/views/sidebar", s.handleSidebar)
	r.Get("/ui/views/sidebar/buffers", s.handleBuffers)
	r.Get("/ui/views/sidebar/chats", s.handleChats)
	r.Patch("/api/folder/{id}", s.handleFolderOpen)
}

// handleFolderOpen has the session remember whether the tree's row id, a folder
// or an item, is expanded, as the form's open says, and answers with the tree.
func (s *SideBarHandler) handleFolderOpen(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	open, err := strconv.ParseBool(r.FormValue("open"))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if _, err := s.ServiceProvider.Workspace.SetFolderOpen(id, open); err != nil {
		logger.Error("folder: could not save whether it is open", "id", id, "err", err)
	}
	s.Render(w)
}

// sidebarPart is what a template of the sidebar draws: Data, one of its lists
// or a row of one, with Active the uuid the active tab shows and Depth how many
// rows it is nested under.
type sidebarPart struct {
	Data   any
	Active string
	Depth  int
}

// Under is data as a part nested one row deeper than p.
func (p sidebarPart) Under(data any) sidebarPart {
	return sidebarPart{Data: data, Active: p.Active, Depth: p.Depth + 1}
}

// sidebarTree is the payload of sidebar.html: the Ink, Diary and Chats items above
// the library's tree and the Buffers item below it.
type sidebarTree struct {
	Ink, Diary, Chats, Buffers sidebarPart
	Entries                    []sidebarPart
}

// chats is the Chats item, without its rows when they cannot be listed.
func (s *SideBarHandler) chats() editor.ChatList {
	list, err := s.ServiceProvider.Workspace.ChatList()
	if err != nil {
		logger.Warn("sidebar: chats not listed", "err", err)
	}
	return list
}

// buffers is the Buffers item, without its rows when they cannot be listed.
func (s *SideBarHandler) buffers() editor.BufferList {
	list, err := s.ServiceProvider.Workspace.BufferList()
	if err != nil {
		logger.Warn("sidebar: buffers not listed", "err", err)
	}
	return list
}

// handleChats writes the Chats item of the sidebar's tree, which the tree also
// renders in place.
func (s *SideBarHandler) handleChats(w http.ResponseWriter, r *http.Request) {
	s.write(w, "chats_sidebar.html", sidebarPart{Data: s.chats(), Active: s.ServiceProvider.State.LoadSession().ActiveID()})
}

// handleBuffers writes the Buffers item of the sidebar's tree, which the tree
// also renders in place.
func (s *SideBarHandler) handleBuffers(w http.ResponseWriter, r *http.Request) {
	s.write(w, "buffers_sidebar.html", sidebarPart{Data: s.buffers(), Active: s.ServiceProvider.State.LoadSession().ActiveID()})
}

// write writes the fragment the template name draws of data.
func (s *SideBarHandler) write(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.Tmpl.ExecuteTemplate(w, name, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// Render writes the sidebar's tree.
func (s *SideBarHandler) Render(w http.ResponseWriter) {
	entries, err := s.ServiceProvider.Workspace.FolderTree()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	active := s.ServiceProvider.State.LoadSession().ActiveID()
	tree := sidebarTree{Chats: sidebarPart{Data: s.chats(), Active: active}, Buffers: sidebarPart{Data: s.buffers(), Active: active}}
	for _, entry := range entries {
		tree.Entries = append(tree.Entries, sidebarPart{Data: entry, Active: active})
	}
	if notebooks := s.ServiceProvider.Notebooks; notebooks != nil {
		tree.Ink = sidebarPart{Data: notebooks.NotebookList(), Active: active}
		tree.Diary = sidebarPart{Data: notebooks.DiaryList(), Active: active}
	}
	s.write(w, "sidebar.html", tree)
}

func (s *SideBarHandler) handleSidebar(w http.ResponseWriter, r *http.Request) {
	if s.ServiceProvider.Documents == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<div class="sidebar__empty">No store open</div>`)
		return
	}
	s.Render(w)
}
