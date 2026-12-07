package requesthandlers

import (
	"html/template"
	"net/http"
	"net/url"
	"sieve/logger"
	"sieve/sieve"
	"sieve/sieve/ai"
	"sieve/sieve/domain"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
)

type SettingsHandler struct {
	ServiceProvider *sieve.ServiceProvider
	Tmpl            *template.Template
}

// settingsView is the template payload for settings.html. Settings is embedded
// so its fields (Theme, CLITimeoutLong, PromptTimeouts, …) are promoted; Prompts
// drives the per-prompt timeout override table; LearnedWords drives the
// Spelling tab.
type settingsView struct {
	domain.Settings
	LastSettingsPanel string
	Prompts           []ai.PromptEntry
	LearnedWords      []string
}

// buildView assembles the template payload, resolving the prompt list from the
// PromptService when available.
func (h *SettingsHandler) buildView(settings domain.Settings, lastPanel string) settingsView {
	var prompts []ai.PromptEntry
	if h.ServiceProvider.Prompts != nil {
		prompts = h.ServiceProvider.Prompts.ListPrompts()
	}
	var learned []string
	if h.ServiceProvider.Spell != nil {
		learned = h.ServiceProvider.Spell.Learned()
	}
	return settingsView{
		Settings:          settings,
		LastSettingsPanel: lastPanel,
		Prompts:           prompts,
		LearnedWords:      learned,
	}
}

// unlearnRemovedWords unlearns every learned word the Spelling tab's rows no
// longer carry, in one call. It acts only when the form carried the tab's
// spell_learned_listed sentinel — without it, a form whose last row was removed
// posts no spell_learned at all — and it never learns a posted word.
func (h *SettingsHandler) unlearnRemovedWords(form url.Values) {
	if h.ServiceProvider.Spell == nil || form.Get("spell_learned_listed") == "" {
		return
	}
	kept := make(map[string]struct{}, len(form["spell_learned"]))
	for _, word := range form["spell_learned"] {
		kept[word] = struct{}{}
	}
	var removed []string
	for _, word := range h.ServiceProvider.Spell.Learned() {
		if _, ok := kept[word]; !ok {
			removed = append(removed, word)
		}
	}
	if len(removed) > 0 {
		h.ServiceProvider.Spell.Unlearn(removed...)
	}
}

// parseHeaders parses the settings panel's compact MCP header line —
// "Key=Value,Key2=Value2" (the joinHeaders template func's inverse, see
// requesthandlers/templates.go) — into a header map. Blank entries and entries
// without an "=" are skipped; a value may itself contain "=" (only the first
// one splits key from value).
func (h *SettingsHandler) parseHeaders(raw string) map[string]string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	headers := map[string]string{}
	for _, pair := range strings.Split(raw, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		k, v, ok := strings.Cut(pair, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			continue
		}
		headers[k] = strings.TrimSpace(v)
	}
	if len(headers) == 0 {
		return nil
	}
	return headers
}

func (h *SettingsHandler) RegisterPaths(r chi.Router) {
	r.Get("/ui/views/settings", h.handleSettings)
	r.Post("/api/settings", h.handleSettingsSave)
	r.Post("/api/settings/panel", h.handleSettingsPanel)
	r.Post("/api/settings/editor-scale/step", h.handleEditorScaleStep)
}

// handleEditorScaleStep backs the "Increase/Decrease/Reset Editor Font" native
// menu accelerators (main.go buildMenu, View menu). It persists through the
// normal settings path (LookAndFeel.StepEditorScale + UpdateSettings) so the
// change survives a restart — it is not a transient client-side zoom — and
// reuses the same HX-Trigger:settings:changed the settings-panel save uses to
// bust the /theme.css cache, so the new scale is visible immediately.
func (h *SettingsHandler) handleEditorScaleStep(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("dir")

	if _, err := h.ServiceProvider.UpdateSettings(func(settings *domain.Settings) {
		settings.LookAndFeel = settings.LookAndFeel.StepEditorScale(dir)
	}); err != nil {
		logger.Error("handleEditorScaleStep: save failed", "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("HX-Trigger", "settings:changed")
	w.WriteHeader(http.StatusNoContent)
}

func (h *SettingsHandler) handleSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	if h.ServiceProvider.State == nil {
		return
	}

	settings := h.ServiceProvider.State.LoadSettings()
	session := h.ServiceProvider.State.LoadSession()

	data := h.buildView(settings, session.LastSettingsPanel)

	if err := h.Tmpl.ExecuteTemplate(w, "settings.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (h *SettingsHandler) handleSettingsSave(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	if err := r.ParseForm(); err != nil {
		logger.Error("handleSettingsSave: parse form failed", "err", err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	form := h.readSettingsForm(r)
	logger.Info("handleSettingsSave: saving settings", "cli", form.cli, "theme", form.theme, "debug", form.debug)

	settings, err := h.ServiceProvider.UpdateSettings(form.apply)
	if err != nil {
		logger.Error("handleSettingsSave: save failed", "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// Apply the debug flag to the logger live, so toggling it takes effect without
	// an app restart (mirrors the startup application in app.go).
	logger.SetDebug(settings.Debug)
	h.unlearnRemovedWords(r.PostForm)

	w.Header().Set("HX-Trigger", "settings:changed")

	lastPanel := h.ServiceProvider.State.LoadSession().LastSettingsPanel
	if posted := r.FormValue("last_settings_panel"); posted != "" {
		h.rememberPanel(posted)
		lastPanel = posted
	}

	data := h.buildView(settings, lastPanel)

	if err := h.Tmpl.ExecuteTemplate(w, "settings.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// settingsForm is what a post of the settings panel says, read out of the
// request: the settings fields the panel owns. A pointer left nil is a field
// the post did not carry, or carried as nothing usable, and leaves the setting
// as stored.
type settingsForm struct {
	cli, cliPath, model, theme string
	debug                      bool
	diagram                    domain.DiagramSettings
	lookAndFeel                domain.LookAndFeel
	autosaveDebounce           *int
	maxHistoryVersions         *int
	maxAttachmentBytes         *int
	cliTimeoutLong             *int
	chatSettleSeconds          *int
	inkSettleSeconds           *int
	inkAutoTranscribe          *bool
	promptTimeouts             map[string]int
	customLogParsers           []domain.CustomLogParser
	containment                domain.ContainmentProfile
}

// apply sets the fields the panel owns onto settings and leaves every other
// field as it is: the spellcheck toggle, the worker pools, and Ink's enabled
// flag, key and dial address are written elsewhere. It is pure, so it may run
// as an UpdateSettings edit.
func (f settingsForm) apply(settings *domain.Settings) {
	settings.CLI = f.cli
	settings.CLIPath = f.cliPath
	settings.Model = f.model
	settings.Theme = f.theme
	settings.Debug = f.debug
	settings.Diagram = f.diagram
	settings.LookAndFeel = f.lookAndFeel
	if f.autosaveDebounce != nil {
		settings.AutosaveDebounce = *f.autosaveDebounce
	}
	if f.maxHistoryVersions != nil {
		settings.MaxHistoryVersions = *f.maxHistoryVersions
	}
	if f.maxAttachmentBytes != nil {
		settings.MaxAttachmentBytes = *f.maxAttachmentBytes
	}
	if f.cliTimeoutLong != nil {
		settings.CLITimeoutLong = *f.cliTimeoutLong
	}
	if f.chatSettleSeconds != nil {
		settings.Chat.SettleSeconds = *f.chatSettleSeconds
	}
	if f.inkSettleSeconds != nil {
		settings.Ink.SettleSeconds = *f.inkSettleSeconds
	}
	if f.inkAutoTranscribe != nil {
		settings.Ink = settings.Ink.WithAutoTranscribe(*f.inkAutoTranscribe)
	}
	settings.PromptTimeouts = f.promptTimeouts
	settings.CustomLogParsers = f.customLogParsers
	settings.AI.Containment = f.containment
}

// readSettingsForm reads the settings panel's post out of r, whose form is parsed.
func (h *SettingsHandler) readSettingsForm(r *http.Request) settingsForm {
	f := settingsForm{
		cli:     r.FormValue("cli"),
		cliPath: strings.TrimSpace(r.FormValue("cli_path")),
		model:   r.FormValue("model"),
		theme:   r.FormValue("theme"),
		debug:   r.FormValue("debug") == "on",
		diagram: domain.DiagramSettings{
			PlantumlServer: r.FormValue("diagram_plantuml_server"),
			DefaultType:    r.FormValue("diagram_default_type"),
		},
	}

	if val, err := strconv.Atoi(r.FormValue("autosave_debounce")); err == nil {
		f.autosaveDebounce = &val
	}

	// LookAndFeel: every field is three-state (empty = follow theme), so an
	// empty form value must persist as empty, never a copied theme value.
	// Number inputs arrive bare ("16") and are stored with their CSS unit;
	// line-height is stored unitless. Overrides() (domain/settings.go)
	// re-validates on the way OUT of settings.json, so a value that fails
	// validation here is merely inert rather than a security boundary.
	f.lookAndFeel.EditorFont = r.FormValue("look_and_feel_editor_font")
	f.lookAndFeel.MonoFont = r.FormValue("look_and_feel_mono_font")
	f.lookAndFeel.UIFont = r.FormValue("look_and_feel_ui_font")
	// Select of a closed step set (see LookAndFeel.EditorScaleSteps) — the
	// value is the unitless multiplier itself, stored verbatim.
	f.lookAndFeel.EditorScale = r.FormValue("look_and_feel_editor_scale")
	f.lookAndFeel.EditorLineHeight = strings.TrimSpace(r.FormValue("look_and_feel_editor_line_height"))
	if v := strings.TrimSpace(r.FormValue("look_and_feel_editor_measure")); v != "" {
		f.lookAndFeel.EditorMeasure = v + "ch"
	}
	if v := strings.TrimSpace(r.FormValue("look_and_feel_presentation_measure")); v != "" {
		f.lookAndFeel.PresentationMeasure = v + "ch"
	}
	if v := strings.TrimSpace(r.FormValue("look_and_feel_chat_measure")); v != "" {
		f.lookAndFeel.ChatMeasure = v + "ch"
	}
	if val, err := strconv.Atoi(r.FormValue("max_history_versions")); err == nil {
		f.maxHistoryVersions = &val
	}
	// The panel speaks megabytes; the setting is stored in bytes so nothing
	// downstream has to convert. A blank or nonsense field leaves the ceiling
	// alone — a zero would read as the default, silently undoing a raise.
	if val, err := strconv.Atoi(r.FormValue("max_attachment_mb")); err == nil && val > 0 {
		bytes := val * 1024 * 1024
		f.maxAttachmentBytes = &bytes
	}
	// A blank settle time is the default; one that is not a positive number leaves the setting as
	// it was.
	f.chatSettleSeconds = h.settleSeconds(r, "chat_settle_seconds")
	f.inkSettleSeconds = h.settleSeconds(r, "ink_settle_seconds")
	// The Notebooks tab posts ink_auto_transcribe as "off" from a hidden field and then "on" from
	// the checkbox when it is ticked; a form without the field leaves the setting alone.
	if auto, ok := r.PostForm["ink_auto_transcribe"]; ok {
		on := auto[len(auto)-1] == "on"
		f.inkAutoTranscribe = &on
	}
	if val, err := strconv.Atoi(r.FormValue("cli_timeout_long")); err == nil && val > 0 {
		f.cliTimeoutLong = &val
	}

	// Per-prompt timeout overrides. Blank/0/invalid ⇒ absent from the map, which
	// falls back to CLITimeoutLong. Rebuild the map from the form each save so a
	// cleared field removes its override.
	f.promptTimeouts = map[string]int{}
	if h.ServiceProvider.Prompts != nil {
		for _, p := range h.ServiceProvider.Prompts.ListPrompts() {
			if val, err := strconv.Atoi(r.FormValue("prompt_timeout_" + p.Name)); err == nil && val > 0 {
				f.promptTimeouts[p.Name] = val
			}
		}
	}

	names := r.PostForm["parser_name"]
	patterns := r.PostForm["parser_pattern"]
	for i := 0; i < len(names); i++ {
		if i < len(patterns) && names[i] != "" && patterns[i] != "" {
			f.customLogParsers = append(f.customLogParsers, domain.CustomLogParser{
				Name:    names[i],
				Pattern: patterns[i],
			})
		}
	}

	f.containment = h.containmentForm(r, f.cli)
	return f
}

// settleSeconds is the settle time the form field name carries: 0 when it is
// blank, nil when the form lacks it or it is not a positive number.
func (h *SettingsHandler) settleSeconds(r *http.Request, name string) *int {
	settle, ok := r.PostForm[name]
	if !ok {
		return nil
	}
	v := strings.TrimSpace(settle[0])
	if v == "" {
		zero := 0
		return &zero
	}
	if val, err := strconv.Atoi(v); err == nil && val > 0 {
		return &val
	}
	return nil
}

// containmentForm is the containment profile the settings panel's post grants
// under cli: the baseline with the post's additions laid over it.
func (h *SettingsHandler) containmentForm(r *http.Request, cli string) domain.ContainmentProfile {
	// Containment additions (user-granted tools/dirs/MCP servers on top of the
	// baseline). Rebuild from the form each save — like custom parsers — so a
	// removed row disappears; LoadContainmentProfile overlays these onto the
	// baseline to produce the full in-memory profile, and Marshal drops the
	// baseline back out at persistence time (WithoutBaseline), so settings.json
	// only ever holds the user's additions.
	adds := domain.ContainmentProfile{}
	// Typed tool grants (#41): each row carries a verb (the CLI tool name), a type
	// (file|network|other, drives scoping), and a constraint (network domains /
	// other verbatim specifier; unused for file). The verb goes into Names for the
	// ACTIVE CLI only — a named tool follows the CLI it was added under; a different
	// CLI simply can't resolve it and the grant is omitted (fail closed). The three
	// arrays align by index (every row submits all three, readonly included).
	toolNames := r.PostForm["containment_tool_name"]
	toolTypes := r.PostForm["containment_tool_type"]
	toolConstraints := r.PostForm["containment_tool_constraint"]
	for i, name := range toolNames {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		typ := "file"
		if i < len(toolTypes) && toolTypes[i] != "" {
			typ = toolTypes[i]
		}
		constraint := ""
		if typ != "file" && i < len(toolConstraints) {
			constraint = strings.TrimSpace(toolConstraints[i])
		}
		adds.Tools = append(adds.Tools, domain.ToolGrant{
			Type:       typ,
			Label:      name,
			Names:      map[string]string{cli: name},
			Constraint: constraint,
		})
	}
	for _, p := range r.PostForm["containment_dir_path"] {
		if p != "" {
			adds.Directories = append(adds.Directories, domain.DirGrant{Path: p})
		}
	}
	mcpNames := r.PostForm["containment_mcp_name"]
	mcpTransports := r.PostForm["containment_mcp_transport"]
	mcpCommands := r.PostForm["containment_mcp_command"]
	mcpArgs := r.PostForm["containment_mcp_args"]
	mcpURLs := r.PostForm["containment_mcp_url"]
	mcpHeaders := r.PostForm["containment_mcp_headers"]
	for i, name := range mcpNames {
		if name == "" {
			continue
		}
		transport := "stdio"
		if i < len(mcpTransports) && mcpTransports[i] != "" {
			transport = mcpTransports[i]
		}
		grant := domain.McpGrant{Name: name, Transport: transport}
		switch transport {
		case "http", "sse":
			if i < len(mcpURLs) {
				grant.URL = mcpURLs[i]
			}
			if i < len(mcpHeaders) {
				grant.Headers = h.parseHeaders(mcpHeaders[i])
			}
		default: // stdio
			if i < len(mcpCommands) {
				grant.Command = mcpCommands[i]
			}
			if i < len(mcpArgs) && mcpArgs[i] != "" {
				grant.Args = strings.Fields(mcpArgs[i])
			}
		}
		adds.McpServers = append(adds.McpServers, grant)
	}
	return domain.LoadContainmentProfile(adds)
}

func (h *SettingsHandler) handleSettingsPanel(w http.ResponseWriter, r *http.Request) {
	if tab := r.URL.Query().Get("tab"); tab != "" {
		h.rememberPanel(tab)
	}
	w.WriteHeader(http.StatusNoContent)
}

// rememberPanel records tab as the settings panel last shown; a failure is logged.
func (h *SettingsHandler) rememberPanel(tab string) {
	if _, err := h.ServiceProvider.State.UpdateSession(func(session *domain.Session) {
		session.LastSettingsPanel = tab
	}); err != nil {
		logger.Error("settings: could not remember the panel", "panel", tab, "err", err)
	}
}
