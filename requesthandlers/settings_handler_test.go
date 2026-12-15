package requesthandlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"sieve/ident"
	"sieve/sieve"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/ink/radio"
	"sieve/sieve/notebook"
	"sieve/sieve/protocol"
	"sieve/sieve/services"
	"sieve/store"
	"sieve/store/filestore"
)

// newTestSettingsHandler builds a SettingsHandler backed by a real FileStore in
// a temp dir (so we can inspect the persisted settings.json on disk afterwards)
// and the real embedded templates, parsed from the repo tree via os.DirFS — the
// same *.html files the app serves, so this proves the actual save round-trip,
// not a stand-in.
func newTestSettingsHandler(t *testing.T) (*SettingsHandler, string) {
	t.Helper()
	dir := t.TempDir()
	fs, err := filestore.NewFileStore(dir, "testhost")
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	state, err := services.NewStateService(fs, "", nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	tmpl, err := NewTemplates(os.DirFS(".."))
	if err != nil {
		t.Fatalf("NewTemplates: %v", err)
	}
	sp := &sieve.ServiceProvider{Store: fs, State: state}
	return &SettingsHandler{ServiceProvider: sp, Tmpl: tmpl}, dir
}

// parseHeaders (settings_handler.go) is the inverse of the settings-panel
// template's joinHeaders func: "Key=Value,Key2=Value2" -> map[string]string.
func TestParseHeaders(t *testing.T) {
	h := &SettingsHandler{}
	cases := []struct {
		name string
		in   string
		want map[string]string
	}{
		{"empty", "", nil},
		{"single", "X-Api-Key=abc123", map[string]string{"X-Api-Key": "abc123"}},
		{"multiple", "A=1,B=2", map[string]string{"A": "1", "B": "2"}},
		{"trims whitespace", " A = 1 , B = 2 ", map[string]string{"A": "1", "B": "2"}},
		{"value may contain equals", "Authorization=Bearer tok=en", map[string]string{"Authorization": "Bearer tok=en"}},
		{"skips malformed entries", "noequalshere,A=1", map[string]string{"A": "1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := h.parseHeaders(c.in)
			if len(got) != len(c.want) {
				t.Fatalf("parseHeaders(%q) = %+v, want %+v", c.in, got, c.want)
			}
			for k, v := range c.want {
				if got[k] != v {
					t.Errorf("parseHeaders(%q)[%q] = %q, want %q", c.in, k, got[k], v)
				}
			}
		})
	}
}

// End-to-end over the REAL /api/settings save route: saving one user stdio MCP
// server and one user http MCP server persists both — url+headers on the http
// server survive to disk, and the builtin "sieve" server (always Baseline) is
// never written to settings.json.
func TestSettingsSaveRoute_PersistsStdioAndHTTPMcpServers(t *testing.T) {
	h, dir := newTestSettingsHandler(t)
	r := chi.NewRouter()
	h.RegisterPaths(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	form := url.Values{
		"cli":                       {"claude"},
		"cli_timeout_long":          {"20"},
		"containment_mcp_name":      {"forgejo", "docs"},
		"containment_mcp_transport": {"stdio", "http"},
		"containment_mcp_command":   {"forgejo-mcp", ""},
		"containment_mcp_args":      {"serve --stdio", ""},
		"containment_mcp_url":       {"", "https://docs.example.com/mcp"},
		"containment_mcp_headers":   {"", "X-Api-Key=secret1,X-Team=eng"},
		"last_settings_panel":       {"aiaccess"},
	}

	resp, err := http.PostForm(srv.URL+"/api/settings", form)
	if err != nil {
		t.Fatalf("POST /api/settings: %v", err)
	}
	// Drain the body before closing: the handler streams a template + trailing
	// <script> tag, and an early Close on an undrained body races the server's
	// write with a client-side RST (a "broken pipe" false alarm, not a real bug).
	_, _ = io.Copy(io.Discard, resp.Body)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	// Verify via the in-memory reload path first.
	saved := h.ServiceProvider.State.LoadSettings()
	var forgejo, docs domain.McpGrant
	var foundForgejo, foundDocs bool
	for _, m := range saved.AI.Containment.McpServers {
		switch m.Name {
		case "forgejo":
			forgejo, foundForgejo = m, true
		case "docs":
			docs, foundDocs = m, true
		}
	}
	if !foundForgejo || !foundDocs {
		t.Fatalf("McpServers = %+v, want forgejo+docs present", saved.AI.Containment.McpServers)
	}
	if forgejo.EffectiveTransport() != "stdio" || forgejo.Command != "forgejo-mcp" {
		t.Errorf("forgejo = %+v, want stdio/forgejo-mcp", forgejo)
	}
	if len(forgejo.Args) != 2 || forgejo.Args[0] != "serve" || forgejo.Args[1] != "--stdio" {
		t.Errorf("forgejo.Args = %v, want [serve --stdio]", forgejo.Args)
	}
	if docs.EffectiveTransport() != "http" || docs.URL != "https://docs.example.com/mcp" {
		t.Errorf("docs = %+v, want http/https://docs.example.com/mcp", docs)
	}
	if docs.Headers["X-Api-Key"] != "secret1" || docs.Headers["X-Team"] != "eng" {
		t.Errorf("docs.Headers = %+v, want X-Api-Key=secret1,X-Team=eng", docs.Headers)
	}

	// Now inspect settings.json ON DISK directly — proves the persisted form,
	// not just what LoadSettings reconstructs, and proves the builtin sieve
	// server (Baseline:true, WithoutBaseline-stripped) never lands in the file.
	raw := readSettingsJSON(t, dir)
	if strings.Contains(raw, `"sieve"`) {
		t.Errorf("settings.json must never contain the builtin sieve MCP server: %s", raw)
	}
	if !strings.Contains(raw, "forgejo-mcp") || !strings.Contains(raw, "docs.example.com") {
		t.Errorf("settings.json missing persisted MCP servers: %s", raw)
	}
	if !strings.Contains(raw, "secret1") {
		t.Errorf("settings.json missing persisted header value: %s", raw)
	}

	var onDisk struct {
		AI struct {
			Containment struct {
				McpServers []domain.McpGrant `json:"mcpServers"`
			} `json:"containment"`
		} `json:"ai"`
	}
	if err := json.Unmarshal([]byte(raw), &onDisk); err != nil {
		t.Fatalf("settings.json not valid JSON: %v\n%s", err, raw)
	}
	if len(onDisk.AI.Containment.McpServers) != 2 {
		t.Fatalf("on-disk mcpServers = %+v, want exactly 2 (user additions only)", onDisk.AI.Containment.McpServers)
	}
}

// End-to-end over the REAL /api/settings save route: a typed tool grant (#41)
// parses verb + type + constraint into a ToolGrant whose Names table is keyed on
// the ACTIVE CLI, and renders through to the claude allow list. A file-type write
// grant becomes a scoped Edit rule; a network grant carries its domain constraint.
func TestSettingsSaveRoute_ParsesTypedToolGrants(t *testing.T) {
	h, dir := newTestSettingsHandler(t)
	r := chi.NewRouter()
	h.RegisterPaths(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	form := url.Values{
		"cli":              {"claude"},
		"cli_timeout_long": {"20"},
		// Two typed tool rows: a file write (claude verb Edit) and a network fetch
		// scoped to a domain. The file row's constraint is empty (auto-scoped).
		"containment_tool_name":       {"Edit", "Curl"},
		"containment_tool_type":       {"file", "network"},
		"containment_tool_constraint": {"", "api.example.com, docs.rs"},
		"last_settings_panel":         {"aiaccess"},
	}

	resp, err := http.PostForm(srv.URL+"/api/settings", form)
	if err != nil {
		t.Fatalf("POST /api/settings: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	saved := h.ServiceProvider.State.LoadSettings()
	var edit, curl domain.ToolGrant
	var foundEdit, foundCurl bool
	for _, g := range saved.AI.Containment.Tools {
		switch g.Label {
		case "Edit":
			edit, foundEdit = g, true
		case "Curl":
			curl, foundCurl = g, true
		}
	}
	if !foundEdit || !foundCurl {
		t.Fatalf("Tools = %+v, want Edit+Curl user grants", saved.AI.Containment.Tools)
	}
	if edit.Type != "file" || edit.Names["claude"] != "Edit" {
		t.Errorf("edit grant = %+v, want type=file names[claude]=Edit", edit)
	}
	if edit.Constraint != "" {
		t.Errorf("file grant constraint = %q, want empty (auto-scoped)", edit.Constraint)
	}
	if curl.Type != "network" || curl.Names["claude"] != "Curl" {
		t.Errorf("curl grant = %+v, want type=network names[claude]=Curl", curl)
	}
	if !strings.Contains(curl.Constraint, "api.example.com") {
		t.Errorf("network grant constraint = %q, want the domains", curl.Constraint)
	}

	// The persisted form holds only the user additions (baselines stripped).
	raw := readSettingsJSON(t, dir)
	if !strings.Contains(raw, `"Edit"`) || !strings.Contains(raw, "api.example.com") {
		t.Errorf("settings.json missing typed tool grants: %s", raw)
	}
}

// End-to-end over the REAL /api/settings save route: the diagram settings
// family (PlantUML server URL + default diagram language) persists like any
// other flat field — no containment-style overlay/rebuild needed.
func TestSettingsSaveRoute_PersistsDiagramSettings(t *testing.T) {
	h, dir := newTestSettingsHandler(t)
	r := chi.NewRouter()
	h.RegisterPaths(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	form := url.Values{
		"cli":                     {"claude"},
		"cli_timeout_long":        {"20"},
		"diagram_plantuml_server": {"https://plantuml.example.com"},
		"diagram_default_type":    {"plantuml"},
		"last_settings_panel":     {"diagrams"},
	}

	resp, err := http.PostForm(srv.URL+"/api/settings", form)
	if err != nil {
		t.Fatalf("POST /api/settings: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	saved := h.ServiceProvider.State.LoadSettings()
	if saved.Diagram.PlantumlServer != "https://plantuml.example.com" {
		t.Errorf("Diagram.PlantumlServer = %q, want https://plantuml.example.com", saved.Diagram.PlantumlServer)
	}
	if saved.Diagram.DefaultType != "plantuml" {
		t.Errorf("Diagram.DefaultType = %q, want plantuml", saved.Diagram.DefaultType)
	}

	raw := readSettingsJSON(t, dir)
	if !strings.Contains(raw, "plantuml.example.com") {
		t.Errorf("settings.json missing persisted diagram server: %s", raw)
	}
}

// End-to-end over the REAL /api/settings save route: cli_path persists (trimmed)
// as a flat field alongside the provider enum, so a custom wrapper path survives
// to disk while the cli dropdown keeps driving the dialect.
func TestSettingsSaveRoute_PersistsCLIPath(t *testing.T) {
	h, dir := newTestSettingsHandler(t)
	r := chi.NewRouter()
	h.RegisterPaths(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	form := url.Values{
		"cli":                 {"claude"},
		"cli_path":            {"  /opt/bin/claude-query.sh  "},
		"cli_timeout_long":    {"20"},
		"last_settings_panel": {"ai"},
	}

	resp, err := http.PostForm(srv.URL+"/api/settings", form)
	if err != nil {
		t.Fatalf("POST /api/settings: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	saved := h.ServiceProvider.State.LoadSettings()
	if saved.CLIPath != "/opt/bin/claude-query.sh" {
		t.Errorf("CLIPath = %q, want trimmed /opt/bin/claude-query.sh", saved.CLIPath)
	}
	if saved.CLI != "claude" {
		t.Errorf("CLI = %q, want claude (dropdown still drives the dialect)", saved.CLI)
	}
	// The resolved pair proves the wrapper is the executable while claude stays the dialect.
	binary, dialect := saved.ResolveCLI()
	if binary != "/opt/bin/claude-query.sh" || dialect != "claude" {
		t.Errorf("ResolveCLI = %q/%q, want /opt/bin/claude-query.sh/claude", binary, dialect)
	}

	raw := readSettingsJSON(t, dir)
	if !strings.Contains(raw, "claude-query.sh") {
		t.Errorf("settings.json missing persisted cli_path: %s", raw)
	}
}

// End-to-end over the REAL /api/settings save route and the settings view: each
// width in Appearance is saved in characters with its unit, a blank one is saved
// as unset, and the view shows the saved number back in its field.
func TestSettingsSaveRoute_PersistsEachWidthAndShowsItBack(t *testing.T) {
	fields := []struct {
		name  string
		saved func(domain.LookAndFeel) string
	}{
		{"look_and_feel_editor_measure", func(l domain.LookAndFeel) string { return l.EditorMeasure }},
		{"look_and_feel_presentation_measure", func(l domain.LookAndFeel) string { return l.PresentationMeasure }},
		{"look_and_feel_chat_measure", func(l domain.LookAndFeel) string { return l.ChatMeasure }},
	}
	values := []struct{ label, posted, stored string }{{"88", "88", "88ch"}, {"120 padded", " 120 ", "120ch"}, {"blank", "", ""}}
	for _, f := range fields {
		for _, v := range values {
			t.Run(f.name+"/"+v.label, func(t *testing.T) {
				h, _ := newTestSettingsHandler(t)
				r := chi.NewRouter()
				h.RegisterPaths(r)
				srv := httptest.NewServer(r)
				t.Cleanup(srv.Close)

				form := url.Values{"cli": {"claude"}, "cli_timeout_long": {"20"}, "last_settings_panel": {"appearance"}, f.name: {v.posted}}
				resp, err := http.PostForm(srv.URL+"/api/settings", form)
				if err != nil {
					t.Fatalf("POST /api/settings: %v", err)
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("status = %d, want 200", resp.StatusCode)
				}
				if got := f.saved(h.ServiceProvider.State.LoadSettings().LookAndFeel); got != v.stored {
					t.Errorf("%s saved as %q, want %q", f.name, got, v.stored)
				}

				view, err := http.Get(srv.URL + "/ui/views/settings")
				if err != nil {
					t.Fatalf("GET /ui/views/settings: %v", err)
				}
				defer view.Body.Close()
				doc, err := html.Parse(view.Body)
				if err != nil {
					t.Fatal(err)
				}
				var input *html.Node
				for n := range doc.Descendants() {
					if n.Type != html.ElementNode || n.Data != "input" {
						continue
					}
					for _, a := range n.Attr {
						if a.Key == "name" && a.Val == f.name {
							input = n
						}
					}
				}
				if input == nil {
					t.Fatalf("the settings view has no %s field", f.name)
				}
				attrs := map[string]string{}
				for _, a := range input.Attr {
					attrs[a.Key] = a.Val
				}
				if attrs["value"] != strings.TrimSpace(v.posted) || attrs["min"] != "48" || attrs["max"] != "140" {
					t.Errorf("%s field = value %q min %q max %q, want %q, 48, 140", f.name, attrs["value"], attrs["min"], attrs["max"], strings.TrimSpace(v.posted))
				}
			})
		}
	}
}

// postSettings posts form, over the defaults every save carries, to the REAL /api/settings save
// route of h and answers the settings view it renders.
func postSettings(t *testing.T, h *SettingsHandler, form url.Values) string {
	t.Helper()
	r := chi.NewRouter()
	h.RegisterPaths(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	posted := url.Values{"cli": {"claude"}, "cli_timeout_long": {"20"}}
	for k, v := range form {
		posted[k] = v
	}
	resp, err := http.PostForm(srv.URL+"/api/settings", posted)
	if err != nil {
		t.Fatalf("POST /api/settings: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	return string(body)
}

// The settings Save sets only the fields the panel owns: what another writer sets meanwhile, the
// spellcheck toggle, the worker pools and Ink's flag, key and dial address, survives every save.
func TestSettingsSaveRoute_LeavesFieldsThePanelDoesNotOwn(t *testing.T) {
	h, _ := newTestSettingsHandler(t)
	r := chi.NewRouter()
	h.RegisterPaths(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	const rounds = 10

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range rounds {
			resp, err := http.PostForm(srv.URL+"/api/settings", url.Values{"cli": {"claude"}, "theme": {"nord"}})
			if err != nil {
				t.Errorf("POST /api/settings: %v", err)
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()
	go func() {
		defer wg.Done()
		for round := 1; round <= rounds; round++ {
			if _, err := h.ServiceProvider.State.UpdateSettings(func(s *domain.Settings) {
				*s = s.WithSpellcheck(round%2 == 0)
				s.WorkerPools = map[string]int{"ai": round}
				s.Ink.Enabled, s.Ink.Key, s.Ink.TCP = true, fmt.Sprintf("key-%d", round), "localhost:1"
			}); err != nil {
				t.Errorf("UpdateSettings: %v", err)
				return
			}
		}
	}()
	wg.Wait()

	got := h.ServiceProvider.State.LoadSettings()
	if got.SpellcheckEnabled() != (rounds%2 == 0) || got.WorkerPools["ai"] != rounds ||
		!got.Ink.Enabled || got.Ink.Key != fmt.Sprintf("key-%d", rounds) || got.Ink.TCP != "localhost:1" {
		t.Errorf("a settings save undid another writer's change: spellcheck %v, pools %v, ink %+v",
			got.SpellcheckEnabled(), got.WorkerPools, got.Ink)
	}
	if got.Theme != "nord" {
		t.Errorf("theme = %q, want the panel's", got.Theme)
	}
}

// End-to-end over the REAL /api/settings save route and the settings view: the settle times of the
// Chats and Notebooks tabs are saved in seconds, a blank one as the default, one that is not a
// positive number leaves the setting as it was, a form without the field leaves it alone, the view
// shows the time in force back in its field, and the other tab's time is untouched.
func TestSettingsSaveRoute_PersistsTheSettleTimesAndShowsThemBack(t *testing.T) {
	type settle = func(*domain.Settings) *int
	for _, tab := range []struct {
		field, panel, button string
		this, other          settle
	}{
		{"chat_settle_seconds", "chats", "Chats", func(s *domain.Settings) *int { return &s.Chat.SettleSeconds }, func(s *domain.Settings) *int { return &s.Ink.SettleSeconds }},
		{"ink_settle_seconds", "ink", "Notebooks", func(s *domain.Settings) *int { return &s.Ink.SettleSeconds }, func(s *domain.Settings) *int { return &s.Chat.SettleSeconds }},
	} {
		for _, tc := range []struct {
			name   string
			value  []string
			stored int
			shown  string
		}{
			{"a number of seconds", []string{"90"}, 90, "90"},
			{"padded", []string{" 600 "}, 600, "600"},
			{"blank is the default", []string{""}, 0, "300"},
			{"not a positive number", []string{"-5"}, 45, "45"},
			{"absent", nil, 45, "45"},
		} {
			t.Run(tab.panel+"/"+tc.name, func(t *testing.T) {
				h, _ := newTestSettingsHandler(t)
				if _, err := h.ServiceProvider.State.UpdateSettings(func(settings *domain.Settings) {
					*tab.this(settings) = 45
				}); err != nil {
					t.Fatal(err)
				}
				form := url.Values{"last_settings_panel": {tab.panel}}
				if tc.value != nil {
					form[tab.field] = tc.value
				}
				body := postSettings(t, h, form)
				saved := h.ServiceProvider.State.LoadSettings()
				if *tab.this(&saved) != tc.stored || *tab.other(&saved) != 0 {
					t.Errorf("%s saved as %d (the other %d), want %d and the other untouched", tab.field, *tab.this(&saved), *tab.other(&saved), tc.stored)
				}
				for _, want := range []string{`name="` + tab.field + `" value="` + tc.shown + `"`, `id="settings-tab-` + tab.panel + `" style="display: block;"`, `transition: all 0.2s;">` + tab.button + `</button>`} {
					if !strings.Contains(body, want) {
						t.Errorf("the settings view lacks %s", want)
					}
				}
			})
		}
	}
}

// settingsReader is a kind whose result is made for a reading of the settings in force
// (block.OutOfDate): a block is out of date when its madeFor attr is not the reading, and its job
// makes it for the reading.
type settingsReader struct {
	block.FencedSerializer
	block.FencedDeserializer
	state *services.StateService
}

// reading is what a settingsReader block's result is made for under settings.
func (settingsReader) reading(settings domain.Settings) string {
	return settings.Theme + " at " + settings.LookAndFeel.EditorScale
}

func (k settingsReader) OutOfDate(b domain.SieveBlock) bool {
	return b.StringAttr("madeFor") != k.reading(k.state.LoadSettings())
}

func (k settingsReader) DescribeJob(block.JobContext) *block.ProcessorJob {
	made := k.reading(k.state.LoadSettings())
	return &block.ProcessorJob{Label: "Reading the settings…", Apply: func(_ any, b *domain.SieveBlock) {
		b.Attrs["madeFor"], b.Attrs["status"] = made, block.BlockStatusComplete
	}}
}

func (k settingsReader) Kind() string { return k.FencedDeserializer.Kind }
func (settingsReader) InitAttrs(id string, o map[string]interface{}) map[string]interface{} {
	o["id"] = id
	return o
}
func (settingsReader) IsSupportedContent([]block.ContentEntry) block.SupportedActions {
	return block.SupportedActions{}
}
func (settingsReader) Transform([]block.ContentEntry, string, string, block.Action) map[string]any {
	return nil
}
func (settingsReader) OnChange(*domain.SieveBlock) {}
func (settingsReader) Mode() block.BlockMode       { return block.BlockModeBlock }
func (settingsReader) BuildContext(domain.SieveBlock, block.ContainerView, map[string]bool) block.AIContext {
	return block.AIContext{}
}
func (settingsReader) MarkdownRepresentation(domain.SieveBlock, string) string { return "" }

// Each route that saves settings brings the jobs of every open container up to date, so a block
// whose result the save put out of date is run again under the settings saved.
func TestSettingsSaveRoutes_BringOpenJobsUpToDate(t *testing.T) {
	for _, tc := range []struct {
		name string
		save func(t *testing.T, h *SettingsHandler)
	}{
		{"the settings panel", func(t *testing.T, h *SettingsHandler) {
			postSettings(t, h, url.Values{"theme": {"another-theme"}})
		}},
		{"the editor font step", func(t *testing.T, h *SettingsHandler) {
			r := chi.NewRouter()
			h.RegisterPaths(r)
			srv := httptest.NewServer(r)
			t.Cleanup(srv.Close)
			resp, err := http.Post(srv.URL+"/api/settings/editor-scale/step?dir=up", "", nil)
			if err != nil {
				t.Fatalf("POST editor-scale/step: %v", err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent {
				t.Fatalf("status = %d, want 204", resp.StatusCode)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newTestSettingsHandler(t)
			sp := h.ServiceProvider
			reader := settingsReader{FencedDeserializer: block.FencedDeserializer{Kind: "settings-reader"}, state: sp.State}
			block.RegisterProcessor(reader)
			t.Cleanup(func() { block.UnregisterProcessor(reader.Kind()) })
			rig := newContainerRig(t, sp.Store, time.Hour)
			sp.Editor = rig.es
			doc, err := rig.ds.Save(newBuffer(t, rig.ds))
			if err != nil {
				t.Fatalf("storing a document: %v", err)
			}
			if err := sp.Editor.Open(doc.UUID()); err != nil {
				t.Fatalf("Open: %v", err)
			}
			before := reader.reading(sp.State.LoadSettings())
			id, _, err := sp.Editor.CreateBlock(doc.UUID(), reader.Kind(), map[string]interface{}{"status": block.BlockStatusComplete, "madeFor": before}, block.AppendIndex)
			if err != nil {
				t.Fatalf("CreateBlock: %v", err)
			}

			tc.save(t, h)
			sp.Editor.WaitForJobs()

			after := reader.reading(sp.State.LoadSettings())
			if after == before {
				t.Fatalf("the save left the reading %q as it was", after)
			}
			blocks, err := sp.Editor.Blocks(doc.UUID())
			if err != nil {
				t.Fatalf("Blocks: %v", err)
			}
			if blk, _ := block.GlobalRegistry().Find(blocks, id); blk == nil || blk.StringAttr("madeFor") != after {
				t.Errorf("the block holds %v, want it made for %q", blk, after)
			}
		})
	}
}

// The Notebooks tab's auto-transcribe checkbox: its hidden "off" alone turns the setting off, with
// the checkbox's "on" after it turns it on, a form without the field leaves it as it was, and the
// view shows the checkbox ticked exactly when the setting is on. A settings file without the key
// shows it ticked.
func TestSettingsSaveRoute_PersistsAutoTranscribe(t *testing.T) {
	const ticked = `name="ink_auto_transcribe" value="on" checked`
	for _, tc := range []struct {
		name   string
		before *bool
		value  []string
		want   bool
	}{
		{"unticked", nil, []string{"off"}, false},
		{"ticked", new(bool), []string{"off", "on"}, true},
		{"absent from a file without the key", nil, nil, true},
		{"absent leaves off as off", new(bool), nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newTestSettingsHandler(t)
			if _, err := h.ServiceProvider.State.UpdateSettings(func(settings *domain.Settings) {
				settings.Ink.AutoTranscribe = tc.before
			}); err != nil {
				t.Fatal(err)
			}
			form := url.Values{"last_settings_panel": {"ink"}}
			if tc.value != nil {
				form["ink_auto_transcribe"] = tc.value
			}
			body := postSettings(t, h, form)
			if got := h.ServiceProvider.State.LoadSettings().Ink.AutoTranscribes(); got != tc.want {
				t.Errorf("auto-transcribe saved as %v, want %v", got, tc.want)
			}
			if strings.Contains(body, ticked) != tc.want {
				t.Errorf("the checkbox ticked = %v, want %v", strings.Contains(body, ticked), tc.want)
			}
		})
	}
}

// withLearnedWords wires a spell inspector into h whose dictionary persists
// through h's own StateService, and teaches it words.
func withLearnedWords(t *testing.T, h *SettingsHandler, words ...string) {
	t.Helper()
	sp := h.ServiceProvider
	sp.Editor = newContainerRig(t, sp.Store, time.Hour).es
	sp.Inspection = editor.NewInspectionEngine(sp.Editor)
	sp.RegisterInspectors(services.NewSpellService(sp.State))
	for _, word := range words {
		sp.Spell.Learn(word)
	}
}

// The Spelling tab lists the learned words as form rows, and Save unlearns the
// rows the user removed — only when the tab was rendered, and never learning a
// posted word.
func TestSettingsSaveRoute_UnlearnsRemovedSpellingRows(t *testing.T) {
	cases := []struct {
		name string
		form url.Values
		want []string
	}{
		{name: "an omitted row is unlearned", form: url.Values{"spell_learned_listed": {"1"}, "spell_learned": {"zzquux"}}, want: []string{"zzquux"}},
		{name: "removing every row unlearns all", form: url.Values{"spell_learned_listed": {"1"}}, want: []string{}},
		{name: "no sentinel leaves the dictionary alone", form: url.Values{}, want: []string{"zzblorp", "zzquux"}},
		{name: "a posted unknown word is not learned", form: url.Values{"spell_learned_listed": {"1"}, "spell_learned": {"zzblorp", "zzquux", "zznew"}}, want: []string{"zzblorp", "zzquux"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := newTestSettingsHandler(t)
			withLearnedWords(t, h, "zzblorp", "zzquux")
			r := chi.NewRouter()
			h.RegisterPaths(r)
			srv := httptest.NewServer(r)
			t.Cleanup(srv.Close)

			before, err := http.Get(srv.URL + "/ui/views/settings")
			if err != nil {
				t.Fatalf("GET settings: %v", err)
			}
			page, _ := io.ReadAll(before.Body)
			before.Body.Close()
			for _, word := range []string{"zzblorp", "zzquux"} {
				if !strings.Contains(string(page), `name="spell_learned" value="`+word+`"`) {
					t.Errorf("dialog does not list learned word %q", word)
				}
			}

			form := tc.form
			form.Set("cli", "claude")
			form.Set("cli_timeout_long", "20")
			resp, err := http.PostForm(srv.URL+"/api/settings", form)
			if err != nil {
				t.Fatalf("POST /api/settings: %v", err)
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", resp.StatusCode)
			}

			if got := h.ServiceProvider.Spell.Learned(); !slices.Equal(got, tc.want) {
				t.Errorf("Learned() = %v, want %v", got, tc.want)
			}
			if got := services.NewSpellService(h.ServiceProvider.State).Learned(); !slices.Equal(got, tc.want) {
				t.Errorf("persisted dictionary = %v, want %v", got, tc.want)
			}
		})
	}
}

// readSettingsJSON locates and reads the state category's settings.json under
// the FileStore root created by newTestSettingsHandler.
func readSettingsJSON(t *testing.T, root string) string {
	t.Helper()
	var found string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && d.Name() == "settings.json" {
			found = path
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	if found == "" {
		t.Fatalf("settings.json not found under %s", root)
	}
	b, err := os.ReadFile(found)
	if err != nil {
		t.Fatalf("read %s: %v", found, err)
	}
	return string(b)
}

// holdingRadio is a radio whose every scan finds nothing until it is cancelled.
type holdingRadio struct{}

func (holdingRadio) Dial(ctx context.Context) (radio.Link, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// newStoredNotebook creates through notebooks a notebook as an empty log of no companion's note
// gives one, its source its log, its facts as edit, when not nil, leaves them, and pages, in order,
// its page entries.
func newStoredNotebook(t *testing.T, notebooks notebook.NotebookService, edit func(*domain.NotebookFacts), pages ...domain.SieveBlock) *domain.Notebook {
	t.Helper()
	nb, err := notebooks.Create(func(uuid string) map[string]string {
		facts := domain.NotebookFacts{Source: domain.NewLeafAddress(uuid, notebook.StrokesKey).String()}
		if edit != nil {
			edit(&facts)
		}
		return facts.Meta()
	})
	if err != nil {
		t.Fatalf("Create notebook: %v", err)
	}
	if len(pages) == 0 {
		return nb
	}
	if nb, err = notebooks.Update(nb.UUID(), func(n *domain.Notebook) { n.Rebuild(pages) }); err != nil {
		t.Fatalf("Update notebook: %v", err)
	}
	return nb
}

// inkServerToday is the time now by the clock of newInkServer's Ink handler.
var inkServerToday = time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)

// newInkServer serves the settings and Ink handlers over one store, with Ink built over a radio
// that never finds a companion, the search the composition root builds, and a fixed clock.
func newInkServer(t *testing.T) (*httptest.Server, *sieve.ServiceProvider) {
	t.Helper()
	h, _ := newTestSettingsHandler(t)
	sp := h.ServiceProvider
	block.RegisterProcessor(notebook.NewInkPageKind())
	var err error
	if sp.Notebooks, err = notebook.NewNotebookService(sp.Store, block.NewNotebookCodec()); err != nil {
		t.Fatal(err)
	}
	if sp.Documents, err = services.NewDocumentService(sp.Store, block.NewDocumentCodec(block.GlobalRegistry())); err != nil {
		t.Fatal(err)
	}
	if sp.Chats, err = services.NewChatService(sp.Store, block.NewChatCodec(block.GlobalRegistry())); err != nil {
		t.Fatal(err)
	}
	sp.Ink = notebook.NewInkService(sp.State, sp.Notebooks, notebook.NewNoteStaging(t.TempDir()), notebook.NewPageLogs(sp.Notebooks), nil, holdingRadio{}, nil)
	t.Cleanup(sp.Ink.Stop)
	sp.Notebooks.SetSessions(sp.Ink)
	sp.Containers = services.NewContainers(sp.Store, map[string]services.ContainerService{store.TypeDocument: sp.Documents, store.TypeChat: sp.Chats, store.TypeNotebook: sp.Notebooks})
	sp.Editor = editor.NewEditorService(sp.Documents, sp.State, block.NewDocumentCodec(block.GlobalRegistry()), 0)
	sp.Editor.SetChats(sp.Chats)
	sp.Editor.SetNotebooks(sp.Notebooks)
	sp.Editor.SetContainers(sp.Containers)
	t.Cleanup(sp.Editor.CloseAll)
	sp.Nodes = editor.NewRouter()
	sp.RegisterNodeSources()
	sp.Search = sp.Nodes
	r := chi.NewRouter()
	h.RegisterPaths(r)
	(&InkHandler{ServiceProvider: sp, Tmpl: h.Tmpl, now: func() time.Time { return inkServerToday }}).RegisterPaths(r)
	(&SideBarHandler{ServiceProvider: sp, Tmpl: h.Tmpl}).RegisterPaths(r)
	(&SearchHandler{ServiceProvider: sp, Tmpl: h.Tmpl}).RegisterPaths(r)
	(&ContextMenuHandler{ServiceProvider: sp, Tmpl: h.Tmpl}).RegisterPaths(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv, sp
}

// postInk posts form to an Ink action and returns the fragment it answers with.
func postInk(t *testing.T, srv *httptest.Server, path string, form url.Values) string {
	t.Helper()
	resp, err := http.PostForm(srv.URL+path, form)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("POST %s: %d %s", path, resp.StatusCode, body)
	}
	return string(body)
}

// Each state of the link reads as words, and an unsupported platform says so instead.
func TestInkFragment_RendersEachState(t *testing.T) {
	h, _ := newTestSettingsHandler(t)
	ih := &InkHandler{ServiceProvider: h.ServiceProvider, Tmpl: h.Tmpl}
	key := "MFRG GZDF MZTW Q2LK"
	notes := []notebook.SyncedNote{{UUID: "u", Name: "Ideas", Title: "Untitled 05/11", Pages: 2, Seq: 9, Companion: "c"}}
	companions := []notebook.Companion{{Identity: "c", Device: "Note Air 2", Notes: 1}}
	for _, tc := range []struct {
		name   string
		status notebook.Status
		want   []string
		absent []string
	}{
		{"off", notebook.Status{Supported: true, Link: notebook.LinkState{Phase: notebook.LinkOff}, Notes: notes, Companions: companions},
			[]string{`id="ink-enabled"`, "Sync notebooks from SieveInk", "Note Air 2", "1 notebook"},
			[]string{"checked", key, "New key", `id="ink-link"`, `id="ink-session"`, "Untitled 05/11", "Ideas", "seq 9", "Synced Notebooks", `id="ink-unreadable"`}},
		{"looking", notebook.Status{Enabled: true, Supported: true, Key: key, SieveID: "0123abcd",
			Link: notebook.LinkState{Phase: notebook.LinkLooking}},
			[]string{"checked", key, "Type this key into SieveInk under Pair new", "0123abcd", "New key",
				"every tablet", "Looking for a companion", "No session yet"},
			[]string{`id="ink-problem"`, "No synced notebooks"}},
		{"connected", notebook.Status{Enabled: true, Supported: true, Key: key,
			Link: notebook.LinkState{Phase: notebook.LinkConnected, Companion: "boox-1"}, HasSession: true, Companions: companions,
			Session: notebook.SessionNumbers{Companion: "c", Connect: 1500 * time.Millisecond, Records: 300, Bytes: 64000, CatchUp: time.Second}},
			[]string{"Connected to boox-1", `Companion</span><span>Note Air 2</span>`, "1.5 s", "300", "64.0 kB", "64.0 kB/s"},
			[]string{"No session yet"}},
		{"a session with a companion that has no device name", notebook.Status{Enabled: true, Supported: true, Key: key,
			Link: notebook.LinkState{Phase: notebook.LinkLooking}, HasSession: true, Companions: []notebook.Companion{{Identity: "c", Notes: 1}},
			Session: notebook.SessionNumbers{Companion: "c"}},
			[]string{`Companion</span><span>c</span>`}, nil},
		{"key rejected", notebook.Status{Enabled: true, Supported: true, Key: key,
			Link: notebook.LinkState{Phase: notebook.LinkLooking, Problem: notebook.ProblemKeyRejected}},
			[]string{"Looking for a companion", `id="ink-problem"`, "re-enter the key on the Boox"}, nil},
		{"unsupported", notebook.Status{Enabled: true, Key: key, Link: notebook.LinkState{Phase: notebook.LinkLooking}},
			[]string{"Bluetooth ink is not supported on this computer"},
			[]string{"Looking for a companion"}},
		{"a note this Sieve cannot read", notebook.Status{Supported: true, Link: notebook.LinkState{Phase: notebook.LinkOff},
			Notes: []notebook.SyncedNote{{UUID: "u", Name: "Ideas", Pages: 2, Seq: 9, Unreadable: true}, {UUID: "v", Name: "Board", Pages: 1, Seq: 2}}},
			[]string{`id="ink-unreadable"`, "1 notebook holds records this Sieve does not understand: a newer Sieve is needed to sync it. It is marked in the sidebar."},
			[]string{"Ideas", "Board"}},
		{"several notes this Sieve cannot read, a diary chunk among them", notebook.Status{Supported: true, Link: notebook.LinkState{Phase: notebook.LinkOff},
			Notes: []notebook.SyncedNote{{UUID: "u", Name: "Ideas", Unreadable: true}, {UUID: "d", Name: "November", Type: "diary", Period: "2026-11", Unreadable: true}}},
			[]string{"2 notebooks hold records this Sieve does not understand: a newer Sieve is needed to sync them. They are marked in the sidebar."}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			if err := h.Tmpl.ExecuteTemplate(&out, "ink_status.html", ih.view(tc.status)); err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("no %q in\n%s", want, out.String())
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(out.String(), absent) {
					t.Errorf("%q in\n%s", absent, out.String())
				}
			}
		})
	}
}

// The tree's Notebooks item is nothing while Ink is disabled. Enabled, it is a row that expands
// and collapses as a folder's does, through the folder patch under its own id, and offers no menu;
// collapsed it shows a live dot while the tablet writes, and expanded it holds the Live view while
// it exists and the synced notebooks by name, or says there are none, indented as a folder's
// children, each named in full in its tooltip, never by its kind, the active tab's row marked,
// every row opening its container through the workspace's open and carrying the menu of its own
// context type. A diary chunk is not among its notebooks, but the facts a tab's menu reads of
// every synced note, diary chunks too, are there however the item is shown.
func TestInkSidebar_RendersEachState(t *testing.T) {
	h, _ := newTestSettingsHandler(t)
	diaryChunk := notebook.SyncedNote{UUID: "n-diary", Name: "November", Pages: 2, Deletion: notebook.DeleteReturns, NamedBy: notebook.NamedByTablet, NameFixed: true, Type: "diary", Period: "2026-11"}
	notes := []notebook.SyncedNote{{UUID: "n-ideas", Name: "Ideas", Title: "Untitled 05/11", Pages: 2, Deletion: notebook.DeleteReturns}, {UUID: "n-board", Pages: 1, Whiteboard: true, Absent: true, Deletion: notebook.DeleteLast}}
	live := notebook.LiveStatus{Present: true, UUID: "v-live", Device: "Note Air 2", Note: "n-ideas", NoteTitle: "Ideas"}
	waiting := notebook.LiveStatus{Present: true, UUID: "v-live", Waiting: true}
	collapsed := domain.Session{Tabs: []domain.Tab{{ID: "n-board", Kind: string(notebook.KindDigitalNote)}}}
	expanded := collapsed
	expanded.OpenFolders = []string{"a-folder", inkTreeID}
	row := []string{">Notebooks<", `hx-patch="/api/folder/ink"`, `hx-target="#htmx-sidebar"`}
	for _, tc := range []struct {
		name    string
		status  notebook.Status
		session domain.Session
		want    []string
		absent  []string
	}{
		{"disabled", notebook.Status{Notes: notes, Live: live}, expanded, nil, nil},
		{"collapsed", notebook.Status{Enabled: true, Notes: notes}, collapsed,
			append([]string{`aria-expanded="false"`, `{"open": true}`}, row...),
			[]string{"data-ink-note", "data-ink-live", "data-ink-live-dot", "No synced notebooks yet", "data-ctx-id"}},
		{"collapsed with a delete refused", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{{UUID: "n-ideas", Name: "Ideas", Pages: 2, Deletion: notebook.DeleteRefused}}}, collapsed,
			append([]string{`<span hidden data-ink-facts="n-ideas" data-ctx-delete-refused="` + inkDeleteRefused + `">`}, row...),
			[]string{"data-ink-note", "data-ctx-id", "data-ctx-name-fixed"}},
		{"collapsed with a diary chunk", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{diaryChunk}}, collapsed,
			append([]string{`<span hidden data-ink-facts="n-diary" data-ctx-name-fixed="true">`}, row...),
			[]string{"data-ink-note", "data-ctx-delete-refused"}},
		{"a diary chunk", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{diaryChunk, {UUID: "n-ideas", Name: "Ideas", Pages: 2, Deletion: notebook.DeleteRefused}}}, expanded,
			[]string{`<span hidden data-ink-facts="n-diary" data-ctx-name-fixed="true">`, `<span hidden data-ink-facts="n-ideas" data-ctx-delete-refused="`, `data-ink-note="n-ideas"`},
			[]string{`data-ink-note="n-diary"`, "November", "No synced notebooks yet"}},
		{"a name its tablet gives", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{{UUID: "n-named", Name: "Named", Pages: 2, Deletion: notebook.DeleteReturns, NamedBy: notebook.NamedByTablet}}}, expanded,
			[]string{`data-ink-note="n-named"
  data-ctx-id="n-named"`}, []string{"data-ctx-name-fixed"}},
		{"collapsed while live", notebook.Status{Enabled: true, Notes: notes, Live: live}, collapsed,
			append([]string{"data-ink-live-dot"}, row...), []string{`data-ink-live="live"`, "data-ink-note"}},
		{"collapsed while waiting", notebook.Status{Enabled: true, Notes: notes, Live: waiting}, collapsed,
			row, []string{"data-ink-live-dot", "data-ink-live"}},
		{"no notes", notebook.Status{Enabled: true}, expanded,
			append([]string{`aria-expanded="true"`, `{"open": false}`, "No synced notebooks yet"}, row...),
			[]string{"data-ink-live", "data-ink-note"}},
		{"notes", notebook.Status{Enabled: true, Notes: notes}, expanded, []string{
			`data-ink-note="n-ideas"`, `title="Ideas"`, "2 pages", `data-ink-note="n-board"`, "1 page",
			`window.sieveWorkspace.open('n-ideas')`, `data-ctx-name="Untitled notebook"
  data-active`, `padding-left:2.50rem;`,
			`data-ink-note="n-ideas"
  data-ctx-id="n-ideas"
  data-ctx-type="notebook"
  data-ctx-name="Ideas"`,
			`data-ink-note="n-board"
  data-ink-whiteboard
  data-ink-absent`, "ink-icon--whiteboard", `title="Whiteboard: Untitled notebook (not on the tablet: deleted there or no longer shared)"`, ">not on tablet<",
		}, []string{"data-ink-live", "No synced notebooks yet", "Untitled 05/11", "digital-note", `data-ink-note="n-ideas"
  data-ink-whiteboard`, `data-ink-note="n-ideas"
  data-ink-absent`}},
		{"live", notebook.Status{Enabled: true, Notes: notes, Live: live}, expanded, []string{
			`data-ink-live="live"`, `ink-tree__label">Live · Note Air 2<`, `ink-tree__meta">Ideas<`,
			`window.sieveWorkspace.open('v-live')`, "ink-icon--live",
			`data-ctx-id="v-live"
  data-ctx-type="inkLive"
  data-ctx-name="Live · Note Air 2"`,
		}, []string{"waiting", "data-ink-live-dot"}},
		{"waiting", notebook.Status{Enabled: true, Notes: notes, Live: waiting}, expanded,
			[]string{`data-ink-live="waiting"`, ">Live<", "Waiting for the tablet"}, []string{"data-ink-live-dot"}},
		{"a note this Sieve cannot read", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{{UUID: "n-new", Name: "Newer", Pages: 1, Unreadable: true}, notes[0]}}, expanded,
			[]string{`data-ink-note="n-new"
  data-ink-unreadable`, `title="Newer (holds records this Sieve does not understand: a newer Sieve is needed to sync it)"`,
				`<span class="ink-tree__unreadable">needs a newer Sieve</span>`},
			[]string{`data-ink-note="n-ideas"
  data-ink-unreadable`, `title="Ideas (holds`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v inkSidebarView
			v.show(tc.status, tc.session)
			var out strings.Builder
			if err := h.Tmpl.ExecuteTemplate(&out, "ink_sidebar.html", v); err != nil {
				t.Fatal(err)
			}
			if tc.want == nil && out.String() != "" {
				t.Errorf("disabled Ink renders %q, want nothing", out.String())
			}
			for _, want := range tc.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("no %q in\n%s", want, out.String())
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(out.String(), absent) {
					t.Errorf("%q in\n%s", absent, out.String())
				}
			}
		})
	}
}

// The tree's Diary item is nothing while Ink is disabled or no diary chunk is held. Otherwise it is
// a row whose chevron expands and collapses it as a folder's does, through the folder patch under
// its own id, and whose name opens today through the workspace's openAddress. Expanded, it holds
// the chunks newest first, each named by its month or else as a notebook is, a notebook row to the
// menu that opens its chunk; with chunks of several devices, a row per device that opens that
// device's today, its chunks beneath it.
func TestDiarySidebar_RendersEachState(t *testing.T) {
	h, _ := newTestSettingsHandler(t)
	chunk := func(uuid, device, period string) notebook.SyncedNote {
		return notebook.SyncedNote{UUID: uuid, Name: "Diary " + uuid, Pages: 3, Type: "diary", Period: period, DeviceID: device,
			Device: "Device " + device, NamedBy: notebook.NamedByTablet, NameFixed: true, Deletion: notebook.DeleteRefused}
	}
	nov, oct, nameless := chunk("d-nov", "air", "2026-11"), chunk("d-oct", "air", "2026-10"), chunk("d-bad", "air", "")
	sep := chunk("d-sep", "tab", "2026-09")
	unreadable := nov
	unreadable.Unreadable = true
	ideas := notebook.SyncedNote{UUID: "n-ideas", Name: "Ideas"}
	collapsed := domain.Session{Tabs: []domain.Tab{{ID: "d-oct", Kind: string(notebook.KindDigitalNote)}}}
	expanded := collapsed
	expanded.OpenFolders = []string{inkTreeID, diaryTreeID}
	row := []string{">Diary<", `hx-patch="/api/folder/diary"`, `hx-target="#htmx-sidebar"`, `class="diary-tree__open" onclick="fetch('/api/ink/diary/today?device=' + encodeURIComponent(&#34;`}
	for _, tc := range []struct {
		name    string
		status  notebook.Status
		session domain.Session
		want    []string
		absent  []string
	}{
		{"disabled", notebook.Status{Notes: []notebook.SyncedNote{nov}}, expanded, nil, nil},
		{"no diary", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{ideas}}, expanded, nil, nil},
		{"collapsed", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{nov, ideas}}, collapsed,
			append([]string{`aria-expanded="false"`, `{"open": true}`, `encodeURIComponent(&#34;air&#34;)`}, row...),
			[]string{"data-ink-note", "data-ink-facts", "data-diary-device"}},
		{"one device", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{oct, ideas, nameless, nov}}, expanded,
			append([]string{`aria-expanded="true"`, `{"open": false}`, `encodeURIComponent(&#34;air&#34;)`,
				`data-ink-note="d-nov"
  data-ctx-delete-refused="` + inkDeleteRefused + `"
  data-ctx-name-fixed="true"
  data-ctx-id="d-nov"
  data-ctx-type="notebook"
  data-ctx-name="November 2026"
  style="padding-left:2.50rem;"
  onmousedown="window.sieveWorkspace.open('d-nov')"`,
				`data-ctx-name="October 2026"
  data-active`, `ink-tree__label">Diary d-bad<`, "3 pages"}, row...),
			[]string{"n-ideas", "data-ink-facts", "data-diary-device", "Device air"}},
		{"a chunk this Sieve cannot read", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{oct, nameless, unreadable}}, expanded,
			[]string{`data-ink-note="d-nov"
  data-ink-unreadable`, `title="November 2026 (holds records this Sieve does not understand: a newer Sieve is needed to sync it)"`,
				`<span class="ink-tree__unreadable">needs a newer Sieve</span>`},
			[]string{`data-ink-note="d-oct"
  data-ink-unreadable`}},
		{"two devices", notebook.Status{Enabled: true, Notes: []notebook.SyncedNote{sep, oct, nov}}, expanded,
			append([]string{`encodeURIComponent(&#34;&#34;)`,
				`data-diary-device="air"
  style="padding-left:2.50rem;"
  onclick="fetch('/api/ink/diary/today?device=' + encodeURIComponent(&#34;air&#34;))`,
				`ink-tree__label">Device air<`, `data-diary-device="tab"`, `ink-tree__label">Device tab<`,
				`data-ctx-name="September 2026"
  style="padding-left:3.50rem;"`}, row...),
			nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v diarySidebarView
			v.show(tc.status, tc.session)
			var out strings.Builder
			if err := h.Tmpl.ExecuteTemplate(&out, "diary_sidebar.html", v); err != nil {
				t.Fatal(err)
			}
			got := out.String()
			if tc.want == nil && got != "" {
				t.Errorf("renders %q, want nothing", got)
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("no %q in\n%s", want, got)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(got, absent) {
					t.Errorf("%q in\n%s", absent, got)
				}
			}
			order := []string{"November 2026", "October 2026", "Diary d-bad"}
			if tc.name == "two devices" {
				order = []string{`data-diary-device="air"`, "November 2026", "October 2026", `data-diary-device="tab"`, "September 2026"}
			}
			if tc.want != nil && tc.session.OpenFolders != nil {
				at := -1
				for _, name := range order {
					next := strings.Index(got, name)
					if next < at {
						t.Errorf("%q is out of order in\n%s", name, got)
					}
					at = next
				}
			}
		})
	}
}

// The tree's Buffers item is always a row that expands and collapses as a folder's does, through
// the folder patch under its own id, and counts what it holds. Expanded it lists every buffer the
// search answers, in the search's order, or says there are none; each row is named by the hit's
// title, opens its buffer through the workspace's open, carries a note's menu context with the
// intent its open tab knows, is not draggable, and the active tab's row is marked.
func TestBuffersSidebar_RendersEachState(t *testing.T) {
	h, _ := newTestSettingsHandler(t)
	scratch, later := ident.New(), ident.New()
	hits := []listedBuffer{{UUID: scratch, Title: "Untitled 3"}, {UUID: later, Title: "Auth sketch"}}
	collapsed := domain.Session{Tabs: []domain.Tab{{ID: later, UserIntent: "trash"}, {ID: "other"}}, ActiveIdx: 0}
	expanded := collapsed
	expanded.OpenFolders = []string{"a-folder", buffersTreeID}
	row := []string{">Buffers<", `hx-patch="/api/folder/buffers"`, `hx-target="#htmx-sidebar"`}
	for _, tc := range []struct {
		name    string
		hits    []listedBuffer
		session domain.Session
		want    []string
		absent  []string
	}{
		{"collapsed", hits, collapsed,
			append([]string{`aria-expanded="false"`, `{"open": true}`, `buffers-tree__count">2<`}, row...),
			[]string{"data-ctx-id", "No buffers"}},
		{"none", nil, expanded,
			append([]string{`aria-expanded="true"`, `{"open": false}`, "No buffers", `buffers-tree__count">0<`}, row...),
			[]string{"data-ctx-id"}},
		{"buffers", hits, expanded, []string{
			`window.sieveWorkspace.open('` + scratch + `')`, `title="Untitled 3"`, `title="Auth sketch"`, `padding-left:2.50rem;`,
			`data-ctx-id="` + scratch + `"
  data-ctx-type="note"
  data-ctx-name="Untitled 3"
  data-ctx-intent=""
  data-ctx-is-dir="false"
  style=`,
			`data-ctx-id="` + later + `"
  data-ctx-type="note"
  data-ctx-name="Auth sketch"
  data-ctx-intent="trash"
  data-ctx-is-dir="false"
  data-active`,
			"buffers-tree__trash",
		}, []string{"No buffers", "draggable"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v buffersSidebarView
			v.show(tc.hits, tc.session)
			var out strings.Builder
			if err := h.Tmpl.ExecuteTemplate(&out, "buffers_sidebar.html", v); err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("no %q in\n%s", want, out.String())
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(out.String(), absent) {
					t.Errorf("%q in\n%s", absent, out.String())
				}
			}
			if tc.name == "buffers" && strings.Index(out.String(), scratch) > strings.Index(out.String(), later) {
				t.Error("the rows are not in the order they were given")
			}
		})
	}
}

// The Notebooks item is the tree's first, above the library's folders and above an empty
// library's line, and only while Ink is enabled; the tree holds it in a mount of its own that
// refreshes on the ink invalidation, which is also where the item is served. Expanding it is
// remembered as a folder's expansion is. The sidebar's search view does not show it. Settings
// names the feature Notebooks too.
func TestInkSidebar_IsTheFirstItemOfTheTreeWhileInkIsEnabled(t *testing.T) {
	srv, sp := newInkServer(t)
	get := func(path string) string {
		t.Helper()
		status, body := do(t, http.MethodGet, srv.URL+path, "", "")
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, status, body)
		}
		return body
	}
	mount := `<div id="sidebar-ink" class="ink-tree" hx-get="/ui/views/sidebar/ink" hx-trigger="` + notebooksRefresh + `" hx-swap="innerHTML">`
	tree := get("/ui/views/sidebar")
	if !strings.Contains(tree, mount+"</div>") || !strings.Contains(tree, "No filed documents yet") || get("/ui/views/sidebar/ink") != "" {
		t.Errorf("Ink off: the tree is\n%s", tree)
	}

	if _, err := sp.State.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink.Enabled = true
	}); err != nil {
		t.Fatal(err)
	}
	tree = get("/ui/views/sidebar")
	if at, empty := strings.Index(tree, "ink-tree__row"), strings.Index(tree, "No filed documents yet"); at < 0 || empty < at || !strings.Contains(tree, mount) {
		t.Errorf("an empty library's tree is\n%s", tree)
	}
	if err := sp.Documents.NewFolder("Work"); err != nil {
		t.Fatal(err)
	}
	tree = get("/ui/views/sidebar")
	if at, folder := strings.Index(tree, "ink-tree__row"), strings.Index(tree, ">Work<"); at < 0 || folder < at {
		t.Errorf("the Ink item is not above the folders:\n%s", tree)
	}
	if strings.Contains(get("/ui/views/sidebar/ink"), "No synced notebooks yet") {
		t.Error("the Ink item starts expanded")
	}

	if status, body := do(t, http.MethodPatch, srv.URL+"/api/folder/ink", "application/x-www-form-urlencoded", "open=true"); status != http.StatusOK ||
		!strings.Contains(body, "No synced notebooks yet") || !strings.Contains(body, ">Work<") {
		t.Fatalf("expanding Ink: %d\n%s", status, body)
	}
	if !strings.Contains(get("/ui/views/sidebar/ink"), "No synced notebooks yet") || !strings.Contains(get("/ui/views/sidebar"), "No synced notebooks yet") {
		t.Error("Ink's expansion is not remembered")
	}
	if search := get("/ui/views/sidebar/search?q="); strings.Contains(search, "ink-tree") || strings.Contains(search, "sidebar-ink") {
		t.Errorf("the search view shows Ink:\n%s", search)
	}
	if page := get("/ui/views/settings"); !strings.Contains(page, `transition: all 0.2s;">Notebooks</button>`) ||
		!strings.Contains(page, `margin-bottom: 1.5rem;">Notebooks</h3>`) || strings.Contains(page, ">Ink<") {
		t.Error("Settings does not name the feature Notebooks")
	}
}

// The Diary item follows Notebooks in the tree, in a mount of its own that refreshes on the ink
// invalidation and is also where the item is served, and is empty until a diary chunk is held.
// Expanding it is remembered as a folder's expansion is; the chunk is no longer among the
// notebooks. Today, by the handler's clock, is answered as the address of the chunk's page named
// today's date, and with no diary held is 404. The search view does not show the item, and draws a chunk it finds with the Diary's icon.
func TestDiarySidebar_FollowsNotebooksWhileADiaryIsHeld(t *testing.T) {
	srv, sp := newInkServer(t)
	get := func(path string) string {
		t.Helper()
		status, body := do(t, http.MethodGet, srv.URL+path, "", "")
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, status, body)
		}
		return body
	}
	if _, err := sp.State.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink.Enabled = true
	}); err != nil {
		t.Fatal(err)
	}
	mount := `<div id="sidebar-diary" class="ink-tree" hx-get="/ui/views/sidebar/diary" hx-trigger="` + notebooksRefresh + `" hx-swap="innerHTML">`
	if tree := get("/ui/views/sidebar"); !strings.Contains(tree, mount+"</div>") || get("/ui/views/sidebar/diary") != "" {
		t.Errorf("no diary held: the tree is\n%s", tree)
	}
	if status, _ := do(t, http.MethodGet, srv.URL+"/api/ink/diary/today", "", ""); status != http.StatusNotFound {
		t.Errorf("today with no diary: %d, want 404", status)
	}

	chunk := newStoredNotebook(t, sp.Notebooks, func(f *domain.NotebookFacts) {
		f.Title, f.Device = "November", domain.NotebookDevice{ID: "air", Name: "Note Air"}
		f.Properties = map[string][]string{"type": {"diary"}, "period": {"2026-11"}}
	}, domain.SieveBlock{ID: "p1", Kind: domain.PageKind, Attrs: map[string]interface{}{"id": "p1", "name": "2026-11-20"}},
		domain.SieveBlock{ID: "p2", Kind: domain.PageKind, Attrs: map[string]interface{}{"id": "p2", "name": "2026-11-21"}})
	if err := sp.Documents.NewFolder("Work"); err != nil {
		t.Fatal(err)
	}
	tree := get("/ui/views/sidebar")
	notebooks, diary, folder := strings.Index(tree, "ink-tree__row"), strings.Index(tree, mount+`<div class="ink-tree__row"`), strings.Index(tree, ">Work<")
	if notebooks < 0 || diary < notebooks || folder < diary {
		t.Errorf("the Diary item is not between Notebooks and the folders:\n%s", tree)
	}
	if chats := strings.Index(tree, `<div id="sidebar-chats"`); chats < diary || folder < chats {
		t.Errorf("the Chats item is not between the Diary and the folders:\n%s", tree)
	}
	if strings.Contains(get("/ui/views/sidebar/diary"), "November 2026") {
		t.Error("the Diary item starts expanded")
	}
	if status, body := do(t, http.MethodPatch, srv.URL+"/api/folder/diary", "application/x-www-form-urlencoded", "open=true"); status != http.StatusOK ||
		!strings.Contains(body, "November 2026") || !strings.Contains(body, ">Work<") {
		t.Fatalf("expanding the Diary: %d\n%s", status, body)
	}
	if !strings.Contains(get("/ui/views/sidebar/diary"), "November 2026") {
		t.Error("the Diary's expansion is not remembered")
	}
	if status, _ := do(t, http.MethodPatch, srv.URL+"/api/folder/ink", "application/x-www-form-urlencoded", "open=true"); status != http.StatusOK {
		t.Fatalf("expanding Notebooks: %d", status)
	}
	if notebooks := get("/ui/views/sidebar/ink"); strings.Contains(notebooks, `data-ink-note="`+chunk.UUID()+`"`) ||
		!strings.Contains(notebooks, `data-ink-facts="`+chunk.UUID()+`"`) {
		t.Errorf("Notebooks with a diary chunk held:\n%s", notebooks)
	}

	var today protocol.InkDiaryTodayResponse
	status, body := do(t, http.MethodGet, srv.URL+"/api/ink/diary/today?device=air", "", "")
	if err := json.Unmarshal([]byte(body), &today); status != http.StatusOK || err != nil || today.Address != "sieve://"+chunk.UUID()+"/p1" {
		t.Errorf("today: %d %s", status, body)
	}
	if status, _ := do(t, http.MethodGet, srv.URL+"/api/ink/diary/today?device=elsewhere", "", ""); status != http.StatusNotFound {
		t.Errorf("today of a device with no diary: %d, want 404", status)
	}
	search := get("/ui/views/sidebar/search?q=November")
	if strings.Contains(search, "sidebar-diary") || strings.Contains(search, "diary-tree") ||
		!strings.Contains(search, `<span style="display: flex; margin-right: 6px;"><svg class="store-search__item-icon" viewBox="0 0 24 24" width="14" height="14" stroke="currentColor" stroke-width="2" fill="none" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4"`) {
		t.Errorf("the search view:\n%s", search)
	}
}

// Deleting a notebook whose tablet is away asks, saying it comes back if the tablet still has it,
// then removes Sieve's copy and answers with the workspace, its tab gone; what is
// no Digital Note is 404.
func TestInkDelete_RemovesSievesCopyAndItsTab(t *testing.T) {
	srv, sp := newInkServer(t)
	c := newStoredNotebook(t, sp.Notebooks, nil)
	if _, err := sp.State.UpdateSession(func(session *domain.Session) {
		session.Tabs = append(session.Tabs, domain.Tab{ID: c.UUID(), Kind: string(notebook.KindDigitalNote)})
		session.ActiveIdx = len(session.Tabs) - 1
	}); err != nil {
		t.Fatal(err)
	}
	status, body := do(t, http.MethodGet, srv.URL+"/ui/views/sidebar/dialog/delete?id="+c.UUID()+"&name=Ideas&type=notebook", "", "")
	if status != http.StatusOK || !strings.Contains(body, "comes back at the next") || !strings.Contains(body, `type="submit"`) {
		t.Errorf("the dialog with the tablet away: %d\n%s", status, body)
	}
	status, body = do(t, http.MethodDelete, srv.URL+"/api/ink/notes/"+c.UUID(), "", "")
	if status != http.StatusOK || strings.Contains(body, c.UUID()) {
		t.Fatalf("delete: %d\n%s", status, body)
	}
	if _, err := sp.Notebooks.Load(c.UUID()); err == nil {
		t.Error("the notebook is still held")
	}
	for _, tab := range sp.State.LoadSession().Tabs {
		if tab.ID == c.UUID() {
			t.Error("its tab is still open")
		}
	}
	if status, _ := do(t, http.MethodDelete, srv.URL+"/api/ink/notes/"+c.UUID(), "", ""); status != http.StatusNotFound {
		t.Errorf("deleting it again: %d, want 404", status)
	}
}

// Renaming a notebook offers the rename dialog posting its own route, which answers 204 and gives
// the name the tab, the sidebar's Notebooks item and the search read; an empty name gives back the
// tablet's title; a name too long for the tablet is 400, a diary its tablet names 409 and what is no
// Digital Note 404.
func TestInkRename_NamesTheNotebookEverywhereItIsShown(t *testing.T) {
	srv, sp := newInkServer(t)
	if _, err := sp.State.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink.Enabled = true
	}); err != nil {
		t.Fatal(err)
	}
	c := newStoredNotebook(t, sp.Notebooks, func(f *domain.NotebookFacts) { f.Title = "Ideas" })
	if _, err := sp.State.UpdateSession(func(session *domain.Session) {
		session.Tabs, session.OpenFolders = []domain.Tab{{ID: c.UUID(), Kind: string(notebook.KindDigitalNote), DisplayName: "Ideas"}}, []string{inkTreeID}
	}); err != nil {
		t.Fatal(err)
	}
	status, body := do(t, http.MethodGet, srv.URL+"/ui/views/sidebar/dialog/rename?id="+c.UUID()+"&name=Ideas&type=notebook", "", "")
	if status != http.StatusOK || !strings.Contains(body, `hx-post="/api/ink/notes/`+c.UUID()+`/rename"`) || !strings.Contains(body, "Rename Notebook") {
		t.Errorf("the dialog: %d\n%s", status, body)
	}
	rename := func(name string) int {
		t.Helper()
		status, _ := do(t, http.MethodPost, srv.URL+"/api/ink/notes/"+c.UUID()+"/rename", "application/x-www-form-urlencoded", url.Values{"name": {name}}.Encode())
		return status
	}
	shown := func(name string) {
		t.Helper()
		if tab := sp.State.LoadSession().Tabs[0]; tab.DisplayName != name {
			t.Errorf("the tab reads %q, want %q", tab.DisplayName, name)
		}
		if _, body := do(t, http.MethodGet, srv.URL+"/ui/views/sidebar/ink", "", ""); !strings.Contains(body, name) {
			t.Errorf("the Notebooks item lacks %q:\n%s", name, body)
		}
		if _, body := do(t, http.MethodGet, srv.URL+"/ui/views/search?q="+url.QueryEscape(name), "", ""); !strings.Contains(body, "open('"+c.UUID()+"')") {
			t.Errorf("the quick switcher does not find %q:\n%s", name, body)
		}
	}
	if status := rename("Kitchen plans"); status != http.StatusNoContent {
		t.Fatalf("rename: %d", status)
	}
	shown("Kitchen plans")
	if status := rename(""); status != http.StatusNoContent {
		t.Fatalf("clearing the name: %d", status)
	}
	shown("Ideas")
	if status := rename(strings.Repeat("x", notebook.MaxNotebookNameBytes+1)); status != http.StatusBadRequest {
		t.Errorf("a name too long: %d, want 400", status)
	}
	if status, _ := do(t, http.MethodPost, srv.URL+"/api/ink/notes/"+ident.New()+"/rename", "application/x-www-form-urlencoded", "name=x"); status != http.StatusNotFound {
		t.Errorf("renaming what is no notebook: %d, want 404", status)
	}
	diary := newStoredNotebook(t, sp.Notebooks, func(f *domain.NotebookFacts) {
		f.Title, f.Properties = "November", map[string][]string{"type": {"diary"}}
	})
	if status, body := do(t, http.MethodPost, srv.URL+"/api/ink/notes/"+diary.UUID()+"/rename", "application/x-www-form-urlencoded", "name=x"); status != http.StatusConflict || !strings.Contains(body, inkNameFixed) {
		t.Errorf("renaming a diary: %d %q, want 409", status, body)
	}
}

// A session's numbers read in units that fit them, and a rate is shown only over a catch-up long
// enough for one to mean anything.
func TestInkSessionView_ShowsDurationsInFittingUnitsAndRatesOnlyWhenMeaningful(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		numbers                      notebook.SessionNumbers
		connect, catchUp, throughput string
	}{
		{"nothing to catch up", notebook.SessionNumbers{Connect: 1500 * time.Millisecond}, "1.5 s", "0 ms", ""},
		{"under a millisecond", notebook.SessionNumbers{Connect: 400 * time.Microsecond, Bytes: 1800, CatchUp: 400 * time.Microsecond},
			"under 1 ms", "under 1 ms", ""},
		{"under the rate floor", notebook.SessionNumbers{Connect: 820 * time.Millisecond, Bytes: 9000, CatchUp: 49 * time.Millisecond},
			"820 ms", "49 ms", ""},
		{"at the rate floor", notebook.SessionNumbers{Bytes: 5000, CatchUp: 50 * time.Millisecond}, "0 ms", "50 ms", "100.0 kB/s"},
		{"just under a second", notebook.SessionNumbers{Bytes: 1000, CatchUp: 999*time.Millisecond + 600*time.Microsecond},
			"0 ms", "1.0 s", "1.0 kB/s"},
		{"seconds", notebook.SessionNumbers{Bytes: 64000, CatchUp: 12340 * time.Millisecond}, "0 ms", "12.3 s", "5.2 kB/s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v inkSessionView
			v.show(tc.numbers, nil)
			if v.Connect != tc.connect || v.CatchUp != tc.catchUp || v.Throughput != tc.throughput {
				t.Errorf("connect %q catch-up %q throughput %q, want %q %q %q",
					v.Connect, v.CatchUp, v.Throughput, tc.connect, tc.catchUp, tc.throughput)
			}
		})
	}
}

// The toggle and the new key take effect at once and answer with the fragment, and the big
// settings Save leaves what they wrote alone.
func TestInkActions_TakeEffectAndSurviveTheSettingsSave(t *testing.T) {
	srv, sp := newInkServer(t)
	on := postInk(t, srv, "/api/ink/enabled", url.Values{"ink_enabled": {"on"}})
	first := sp.Ink.Status()
	if !first.Enabled || first.Key == "" || !strings.Contains(on, first.Key) || !strings.Contains(on, "checked") {
		t.Fatalf("enabling: %+v\n%s", first, on)
	}
	renewed := postInk(t, srv, "/api/ink/key", nil)
	second := sp.Ink.Status()
	if second.Key == first.Key || !strings.Contains(renewed, second.Key) {
		t.Errorf("new key %q after %q", second.Key, first.Key)
	}

	resp, err := http.PostForm(srv.URL+"/api/settings", url.Values{"cli": {"claude"}, "theme": {"nord"}})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if got := sp.State.LoadSettings().Ink; !got.Enabled || got.Key != second.Key {
		t.Errorf("the settings save left ink as %+v", got)
	}

	off := postInk(t, srv, "/api/ink/enabled", url.Values{})
	if st := sp.Ink.Status(); st.Enabled || st.Link.Phase != notebook.LinkOff || strings.Contains(off, "checked") {
		t.Errorf("disabling: %+v", st)
	}
	if got := sp.State.LoadSettings().Ink.Key; got != second.Key {
		t.Errorf("disabling dropped the key: %q", got)
	}
}

// htmx hands a form's hx-target down to every element inside it, so an element in the settings
// form that makes its own request and names no target replaces the whole dialog with its answer.
// Every such element — in the settings page and in each fragment swapped into it — names its own.
func TestSettingsForm_EveryRequestInsideItNamesItsOwnTarget(t *testing.T) {
	srv, _ := newInkServer(t)
	postInk(t, srv, "/api/ink/enabled", url.Values{"ink_enabled": {"on"}})
	get := func(path string) string {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
		}
		return string(body)
	}
	attr := func(n *html.Node, key string) (string, bool) {
		for _, a := range n.Attr {
			if a.Key == key {
				return a.Val, true
			}
		}
		return "", false
	}
	doc, err := html.Parse(strings.NewReader(get("/ui/views/settings")))
	if err != nil {
		t.Fatal(err)
	}
	var form *html.Node
	for n := range doc.Descendants() {
		if id, _ := attr(n, "id"); n.Type == html.ElementNode && n.Data == "form" && id == "settings-form" {
			form = n
		}
	}
	if form == nil {
		t.Fatal("no settings form")
	}
	if _, ok := attr(form, "hx-target"); !ok {
		t.Fatal("the settings form names no target, so nothing inherits one")
	}
	checked := 0
	var check func(root *html.Node, where string)
	check = func(root *html.Node, where string) {
		for n := range root.Descendants() {
			if n.Type != html.ElementNode {
				continue
			}
			for _, verb := range []string{"hx-get", "hx-post", "hx-put", "hx-patch", "hx-delete"} {
				path, ok := attr(n, verb)
				if !ok {
					continue
				}
				checked++
				if _, ok := attr(n, "hx-target"); !ok {
					t.Errorf("%s: <%s %s=%q> names no hx-target, so it inherits the form's", where, n.Data, verb, path)
				}
				if verb != "hx-get" {
					continue
				}
				fragment, err := html.ParseFragment(strings.NewReader(get(path)), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range fragment {
					holder := &html.Node{Type: html.ElementNode, Data: "div"}
					holder.AppendChild(f)
					check(holder, path)
				}
			}
		}
	}
	check(form, "settings form")
	if checked < 3 {
		t.Errorf("checked %d requesting elements; the Ink mount, toggle and New key make three", checked)
	}
}
