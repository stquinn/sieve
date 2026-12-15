package main

import (
	"encoding/json"
	"html/template"
	"io/fs"
	"net/http"
	"sync"

	"sieve/logger"
	"sieve/requesthandlers"
	"sieve/sieve"
	"sieve/sieve/domain"

	"github.com/go-chi/chi/v5"
)

// apiHandler owns the templates, the static files and the route table, which
// it mounts over the provider of the library open now: on the first request
// after the library changes, it mounts the route table again over the new
// provider. It stays in package main because handleIndex reads the App.
type apiHandler struct {
	app       *App
	broadcast *requesthandlers.WorkspaceBroadcast
	tmpl      *template.Template
	index     *template.Template
	static    http.Handler

	mu sync.Mutex
	// routes is the route table mounted over mountedFor.
	routes     *chi.Mux
	mountedFor *sieve.ServiceProvider
	// noLibrary is the provider the route table is mounted over while no
	// library is open: one of no services.
	noLibrary *sieve.ServiceProvider
}

func newAPIHandler(app *App, broadcast *requesthandlers.WorkspaceBroadcast) (*apiHandler, error) {
	tmpl, err := requesthandlers.NewTemplates(uiTemplates)
	if err != nil {
		return nil, err
	}

	// The shell is parsed beside the fragment templates, before any of them
	// executes, so it can render session_layout.html inline.
	index, err := tmpl.Clone()
	if err != nil {
		return nil, err
	}
	if index, err = index.New("index").Parse(uiIndexHTML); err != nil {
		return nil, err
	}

	staticFS, err := fs.Sub(uiStatic, "frontend/src/static")
	if err != nil {
		return nil, err
	}

	h := &apiHandler{
		app:       app,
		broadcast: broadcast,
		tmpl:      tmpl,
		index:     index,
		static:    http.FileServer(http.FS(staticFS)),
		noLibrary: &sieve.ServiceProvider{},
	}
	h.routesFor(app.orch.Current())
	return h, nil
}

// routesFor is the route table mounted over sp, the provider of the library
// open now (nil for none), mounted now when the table was mounted over another.
func (h *apiHandler) routesFor(sp *sieve.ServiceProvider) *chi.Mux {
	if sp == nil {
		sp = h.noLibrary
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.routes != nil && h.mountedFor == sp {
		return h.routes
	}
	r := chi.NewRouter()
	requesthandlers.Registry{
		ServiceProvider: sp,
		Tmpl:            h.tmpl,
		Broadcast:       h.broadcast,
		Version:         version,
		Credits:         thirdPartyLicenses,
		Themes:          themes,
		WSToken:         h.app.WSToken,
		MCP:             mcpRoute{sp: sp},
		Static:          http.StripPrefix("/ui/static", h.static),
		Index:           http.HandlerFunc(h.handleIndex),
	}.Mount(r)
	r.NotFound(h.handleIndex)
	h.routes, h.mountedFor = r, sp
	return r
}

// mcpRoute serves the internal Sieve MCP (read-only knowledge base) of sp's
// library. The MCP server itself authenticates the per-run bearer token before
// answering.
type mcpRoute struct{ sp *sieve.ServiceProvider }

func (m mcpRoute) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if m.sp.MCP == nil {
		http.Error(w, "sieve mcp unavailable", http.StatusServiceUnavailable)
		return
	}
	m.sp.MCP.ServeHTTP(w, r)
}

func (h *apiHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.routesFor(h.app.orch.Current()).ServeHTTP(w, r)
}

func (h *apiHandler) handleIndex(w http.ResponseWriter, r *http.Request) {
	h.app.awaitStartup(r.Context())
	current := h.app.orch.Current()

	// Sensible defaults for the bootstrap screen, which no library's session
	// or settings say.
	session := domain.Session{
		SidebarWidth:  260,
		MetaWidth:     280,
		PromptsHeight: 180,
		ShowSidebar:   true,
	}
	var settings domain.Settings
	var tier domain.Tier
	storeRoot, startError := "", ""
	if err := h.app.orch.StartError(); current == nil && err != nil {
		startError = err.Error()
	}
	if current != nil {
		session = current.State.LoadSession()
		settings = current.State.LoadSettings()
		tier = settings.Tier()
		storeRoot = current.Library.Ref
	}

	// Which shape a reader left a container in is session state, so the shell
	// mounts the active tab in its own mode — the same field editor.html carries
	// on every other mount.
	activeUUID := ""
	activeMode := "wysiwyg"
	activeKind := ""
	if session.ActiveIdx >= 0 && session.ActiveIdx < len(session.Tabs) {
		activeUUID = session.Tabs[session.ActiveIdx].ID
		activeKind = string(session.Tabs[session.ActiveIdx].ContainerKind())
		if m := session.Tabs[session.ActiveIdx].Mode; m != "" {
			activeMode = m
		}
	}

	commandsJSON := []byte("[]")
	if current != nil {
		if b, err := json.Marshal(current.Commands.List()); err == nil {
			commandsJSON = b
		}
	}

	data := struct {
		StoreRoot string
		// StartError is why no library is open, when one failed to open at startup.
		StartError string
		ThemeName  string
		requesthandlers.SessionLayoutView
		SidebarWidth     int
		MetaWidth        int
		PromptsHeight    int
		AskPanelHeight   int
		ActiveUUID       string
		ActiveMode       string
		ActiveKind       string
		AutosaveDebounce int
		CLITimeoutLong   int
		// MaxAttachmentBytes is the user's attachment ceiling (#84). The client
		// enforces it before it reads a file at all, so it has to know the number
		// Go would enforce — not a constant of its own that can drift from it.
		MaxAttachmentBytes int
		// SpellcheckEnabled seeds the toolbar toggle's pressed state. It is a
		// persisted global, so the page has to be told it at boot — the wire only
		// carries a CHANGE.
		SpellcheckEnabled bool
		DevServerPort     int
		// WSToken is this run's WebSocket upgrade credential (#83). The shell is
		// where the page learns it, because the shell is the one thing only the app
		// is served — a local process that dials the wires cannot ask for it.
		WSToken  string
		Commands template.JS
	}{
		StoreRoot:          storeRoot,
		StartError:         startError,
		ThemeName:          settings.Theme,
		SessionLayoutView:  requesthandlers.NewSessionLayoutView(session, tier),
		SidebarWidth:       session.SidebarWidth,
		MetaWidth:          session.MetaWidth,
		PromptsHeight:      session.PromptsHeight,
		AskPanelHeight:     session.AskPanelHeight,
		ActiveUUID:         activeUUID,
		ActiveMode:         activeMode,
		ActiveKind:         activeKind,
		AutosaveDebounce:   settings.AutosaveDebounce,
		CLITimeoutLong:     settings.CLITimeoutLong,
		MaxAttachmentBytes: settings.MaxAttachmentBytes,
		SpellcheckEnabled:  current != nil && settings.SpellcheckEnabled(),
		DevServerPort:      h.app.DevServerPort,
		WSToken:            h.app.WSToken,
		Commands:           template.JS(commandsJSON),
	}

	if data.ThemeName == "" {
		data.ThemeName = "tokyo-night"
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := h.index.ExecuteTemplate(w, "index", data); err != nil {
		logger.Error("failed to execute index template", "err", err)
	}
}
