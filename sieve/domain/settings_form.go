package domain

import (
	"sort"
	"strings"
)

// SettingsForm is the settings as the settings dialog edits them, in the
// dialog's own units: what Settings.Form reads out for the dialog to draw, and
// what SettingsForm.Apply writes back. It carries only the fields the dialog
// owns; Apply leaves every other field of Settings as it was.
//
// Each number field is what its input holds, a blank input 0. AutosaveDebounce,
// MaxHistoryVersions, MaxAttachmentMB and CLITimeoutLong below 1 leave the
// stored value alone; a PromptTimeout's Seconds below 1 is no override. A settle time of 0 is the default and one below 0
// leaves the stored value alone. The three measures of LookAndFeel are bare
// numbers of characters ("72"), stored with their unit.
type SettingsForm struct {
	CLI                string            `json:"cli"`
	CLIPath            string            `json:"cliPath"`
	Model              string            `json:"model"`
	Theme              string            `json:"theme"`
	Debug              bool              `json:"debug"`
	Diagram            DiagramSettings   `json:"diagram"`
	LookAndFeel        LookAndFeel       `json:"lookAndFeel"`
	AutosaveDebounce   int               `json:"autosaveDebounce"`
	MaxHistoryVersions int               `json:"maxHistoryVersions"`
	MaxAttachmentMB    int               `json:"maxAttachmentMB"`
	CLITimeoutLong     int               `json:"cliTimeoutLong"`
	ChatSettleSeconds  int               `json:"chatSettleSeconds"`
	InkSettleSeconds   int               `json:"inkSettleSeconds"`
	InkAutoTranscribe  bool              `json:"inkAutoTranscribe"`
	PromptTimeouts     []PromptTimeout   `json:"promptTimeouts"`
	CustomLogParsers   []CustomLogParser `json:"customLogParsers"`
	Access             AccessForm        `json:"access"`
}

// PromptTimeout is one AI task's row on the dialog's timeout table: the task's
// Name, the DisplayName it is shown by, and its override in Seconds, 0 for
// none.
type PromptTimeout struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Seconds     int    `json:"seconds"`
}

// BaselineServer is a baseline MCP server as the AI Access tab shows it: its
// Name, and Builtin when Sieve itself serves it.
type BaselineServer struct {
	Name    string `json:"name"`
	Builtin bool   `json:"builtin"`
}

// AccessForm is the AI Access tab: the baseline grants Sieve owns, which the
// dialog shows locked and Apply ignores, and the person's own grants, which
// Apply stores in place of those stored before.
type AccessForm struct {
	BaselineTools       []ToolRow        `json:"baselineTools"`
	BaselineDirectories []string         `json:"baselineDirectories"`
	BaselineServers     []BaselineServer `json:"baselineServers"`
	Tools               []ToolRow        `json:"tools"`
	Directories         []string         `json:"directories"`
	Servers             []ServerRow      `json:"servers"`
}

// ToolRow is one tool grant as the dialog shows it: its Label, the name the
// CLI open now calls it ("" when that CLI cannot resolve it), its Type (file,
// network or other) and its Constraint, which a file grant has none of.
type ToolRow struct {
	Label      string `json:"label"`
	CLIName    string `json:"cliName"`
	Type       string `json:"type"`
	Constraint string `json:"constraint"`
}

// ServerRow is one MCP server grant as the dialog edits it. Transport is
// stdio, http or sse; Command and Args (space-separated) are read for stdio,
// URL and Headers ("Key=Value,Key2=Value2") for the others.
type ServerRow struct {
	Name      string `json:"name"`
	Transport string `json:"transport"`
	Command   string `json:"command"`
	Args      string `json:"args"`
	URL       string `json:"url"`
	Headers   string `json:"headers"`
}

// Form is s as the settings dialog edits it, with prompts the AI tasks whose
// timeouts it lists, by name and display name (their Seconds are ignored).
func (s Settings) Form(prompts []PromptTimeout) SettingsForm {
	f := SettingsForm{
		CLI: s.CLI, CLIPath: s.CLIPath, Model: s.Model, Theme: s.Theme, Debug: s.Debug,
		Diagram:            s.Diagram,
		LookAndFeel:        s.LookAndFeel,
		AutosaveDebounce:   s.AutosaveDebounce,
		MaxHistoryVersions: s.MaxHistoryVersions,
		MaxAttachmentMB:    s.MaxAttachmentBytes / (1024 * 1024),
		CLITimeoutLong:     s.CLITimeoutLong,
		ChatSettleSeconds:  int(s.Chat.Settle().Seconds()),
		InkSettleSeconds:   int(s.Ink.Settle().Seconds()),
		InkAutoTranscribe:  s.Ink.AutoTranscribes(),
		PromptTimeouts:     make([]PromptTimeout, 0, len(prompts)),
		CustomLogParsers:   append([]CustomLogParser{}, s.CustomLogParsers...),
		Access:             s.accessForm(),
	}
	f.LookAndFeel.EditorMeasure = f.trimUnit(s.LookAndFeel.EditorMeasure)
	f.LookAndFeel.PresentationMeasure = f.trimUnit(s.LookAndFeel.PresentationMeasure)
	f.LookAndFeel.ChatMeasure = f.trimUnit(s.LookAndFeel.ChatMeasure)
	for _, p := range prompts {
		f.PromptTimeouts = append(f.PromptTimeouts, PromptTimeout{Name: p.Name, DisplayName: p.DisplayName, Seconds: s.PromptTimeouts[p.Name]})
	}
	return f
}

// accessForm is s's containment profile as the AI Access tab shows it.
func (s Settings) accessForm() AccessForm {
	a := AccessForm{
		BaselineTools: []ToolRow{}, BaselineDirectories: []string{}, BaselineServers: []BaselineServer{},
		Tools: []ToolRow{}, Directories: []string{}, Servers: []ServerRow{},
	}
	profile := s.AI.Containment
	for _, t := range profile.Tools {
		row := ToolRow{Label: t.Label, CLIName: t.Names[s.CLI], Type: t.Type, Constraint: t.Constraint}
		if row.Type == "" {
			row.Type = "file"
		}
		if t.Baseline {
			a.BaselineTools = append(a.BaselineTools, row)
		} else {
			a.Tools = append(a.Tools, row)
		}
	}
	for _, d := range profile.Directories {
		if d.Baseline {
			a.BaselineDirectories = append(a.BaselineDirectories, d.Label)
		} else {
			a.Directories = append(a.Directories, d.Path)
		}
	}
	for _, m := range profile.McpServers {
		if m.Baseline {
			a.BaselineServers = append(a.BaselineServers, BaselineServer{Name: m.Name, Builtin: m.Builtin})
			continue
		}
		a.Servers = append(a.Servers, ServerRow{
			Name: m.Name, Transport: m.EffectiveTransport(), Command: m.Command,
			Args: strings.Join(m.Args, " "), URL: m.URL, Headers: a.joinHeaders(m.Headers),
		})
	}
	return a
}

// Apply sets the fields f owns onto s, by the rules SettingsForm states, and
// leaves every other field of s as it was.
func (f SettingsForm) Apply(s *Settings) {
	s.CLI = f.CLI
	s.CLIPath = strings.TrimSpace(f.CLIPath)
	s.Model = f.Model
	s.Theme = f.Theme
	s.Debug = f.Debug
	s.Diagram = f.Diagram
	s.LookAndFeel = f.LookAndFeel
	s.LookAndFeel.EditorLineHeight = strings.TrimSpace(f.LookAndFeel.EditorLineHeight)
	s.LookAndFeel.EditorMeasure = f.withUnit(f.LookAndFeel.EditorMeasure)
	s.LookAndFeel.PresentationMeasure = f.withUnit(f.LookAndFeel.PresentationMeasure)
	s.LookAndFeel.ChatMeasure = f.withUnit(f.LookAndFeel.ChatMeasure)
	if f.AutosaveDebounce > 0 {
		s.AutosaveDebounce = f.AutosaveDebounce
	}
	if f.MaxHistoryVersions > 0 {
		s.MaxHistoryVersions = f.MaxHistoryVersions
	}
	if f.MaxAttachmentMB > 0 {
		s.MaxAttachmentBytes = f.MaxAttachmentMB * 1024 * 1024
	}
	if f.CLITimeoutLong > 0 {
		s.CLITimeoutLong = f.CLITimeoutLong
	}
	if f.ChatSettleSeconds >= 0 {
		s.Chat.SettleSeconds = f.ChatSettleSeconds
	}
	if f.InkSettleSeconds >= 0 {
		s.Ink.SettleSeconds = f.InkSettleSeconds
	}
	s.Ink = s.Ink.WithAutoTranscribe(f.InkAutoTranscribe)
	s.PromptTimeouts = map[string]int{}
	for _, p := range f.PromptTimeouts {
		if p.Seconds > 0 {
			s.PromptTimeouts[p.Name] = p.Seconds
		}
	}
	s.CustomLogParsers = nil
	for _, p := range f.CustomLogParsers {
		if p.Name != "" && p.Pattern != "" {
			s.CustomLogParsers = append(s.CustomLogParsers, p)
		}
	}
	s.AI.Containment = f.Access.profile(f.CLI)
}

// profile is the containment profile a grants under cli: the baseline with a's
// own grants laid over it. A tool grant is named for cli alone; a blank row is
// dropped.
func (a AccessForm) profile(cli string) ContainmentProfile {
	adds := ContainmentProfile{}
	for _, t := range a.Tools {
		name := strings.TrimSpace(t.Label)
		if name == "" {
			continue
		}
		typ := t.Type
		if typ == "" {
			typ = "file"
		}
		constraint := ""
		if typ != "file" {
			constraint = strings.TrimSpace(t.Constraint)
		}
		adds.Tools = append(adds.Tools, ToolGrant{Type: typ, Label: name, Names: map[string]string{cli: name}, Constraint: constraint})
	}
	for _, p := range a.Directories {
		if p = strings.TrimSpace(p); p != "" {
			adds.Directories = append(adds.Directories, DirGrant{Path: p})
		}
	}
	for _, m := range a.Servers {
		if m.Name == "" {
			continue
		}
		grant := McpGrant{Name: m.Name, Transport: m.Transport}
		if grant.Transport == "" {
			grant.Transport = "stdio"
		}
		switch grant.Transport {
		case "http", "sse":
			grant.URL = m.URL
			grant.Headers = a.parseHeaders(m.Headers)
		default:
			grant.Command = m.Command
			if fields := strings.Fields(m.Args); len(fields) > 0 {
				grant.Args = fields
			}
		}
		adds.McpServers = append(adds.McpServers, grant)
	}
	return LoadContainmentProfile(adds)
}

// joinHeaders is headers as a ServerRow's Headers line, its keys sorted.
func (a AccessForm) joinHeaders(headers map[string]string) string {
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+headers[k])
	}
	return strings.Join(parts, ",")
}

// parseHeaders is the header map a ServerRow's Headers line names, joinHeaders'
// inverse: a blank entry, or one with no "=" or no key, is skipped, and a value
// may itself hold "=". Nil when it names none.
func (a AccessForm) parseHeaders(raw string) map[string]string {
	headers := map[string]string{}
	for _, pair := range strings.Split(raw, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(pair), "=")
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

// trimUnit is a stored measure as its input holds it, the unit taken off.
func (f SettingsForm) trimUnit(v string) string {
	return strings.TrimRight(v, "abcdefghijklmnopqrstuvwxyz%")
}

// withUnit is a measure's input as it is stored: blank stays blank, a number
// is a count of characters.
func (f SettingsForm) withUnit(v string) string {
	if v = strings.TrimSpace(v); v == "" {
		return ""
	}
	return v + "ch"
}

// SettingsPanel is what the settings dialog draws: the settings as it edits
// them, the words spelling has learned, and the Panel (tab) last shown, "" for
// none.
type SettingsPanel struct {
	Form         SettingsForm `json:"form"`
	LearnedWords []string     `json:"learnedWords"`
	Panel        string       `json:"panel"`
}

// SettingsSave is what the settings dialog saves: the settings as it edited
// them, the learned words it kept (every other learned word is unlearned; no
// word is learned), and the Panel shown, "" to leave the one remembered.
type SettingsSave struct {
	Form         SettingsForm `json:"form"`
	LearnedWords []string     `json:"learnedWords"`
	Panel        string       `json:"panel"`
}
