package domain

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"sieve/logger"
)

// Tier represents the capability level of the app based on CLI availability.
type Tier int

const (
	TierDumb  Tier = 1 // no CLI configured or not on PATH
	TierSmart Tier = 2 // CLI configured and available
)

// CustomLogParser defines a user-provided regex for log parsing.
type CustomLogParser struct {
	Name    string `json:"name"`
	Pattern string `json:"pattern"`
}

// Settings mirrors store/{hostname}/settings.json.
// All fields are optional — missing keys fall back to defaults.
type Settings struct {
	CLI                string `json:"cli,omitempty"`
	CLIPath            string `json:"cli_path,omitempty"`
	Model              string `json:"model,omitempty"`
	CLITimeoutLong     int    `json:"cli_timeout_long,omitempty"`
	AutosaveDebounce   int    `json:"autosave_debounce,omitempty"`
	Debug              bool   `json:"debug,omitempty"`
	Theme              string `json:"theme,omitempty"`
	MaxHistoryVersions int    `json:"max_history_versions,omitempty"`
	// MaxAttachmentBytes is the largest file an attachment block will hold. It is
	// a judgement about the user's machine and the user's content, not a property
	// of the code — someone attaching 40MB PDFs on a workstation and someone on a
	// small laptop want different answers. Zero or absent means the default.
	MaxAttachmentBytes int `json:"max_attachment_bytes,omitempty"`
	// Spellcheck is three-state on purpose: absent means "never said", which is
	// ON. A plain bool could not tell an unwritten key from a deliberate false,
	// and the default is ON — read it through SpellcheckEnabled, never directly.
	Spellcheck       *bool             `json:"spellcheck_enabled,omitempty"`
	CustomLogParsers []CustomLogParser `json:"custom_log_parsers,omitempty"`
	WorkerPools      map[string]int    `json:"worker_pools,omitempty"`
	// PromptTimeouts overrides the CLI timeout (seconds) per prompt name. A
	// zero or absent entry falls back to CLITimeoutLong.
	PromptTimeouts map[string]int  `json:"prompt_timeouts,omitempty"`
	AI             AISettings      `json:"ai,omitempty"`
	Diagram        DiagramSettings `json:"diagram,omitempty"`
	LookAndFeel    LookAndFeel     `json:"look_and_feel"`
	Ink            InkSettings     `json:"ink"`
	Chat           ChatSettings    `json:"chat"`
}

// InkSettings are this machine's SieveInk settings, under a nested "ink" object.
type InkSettings struct {
	// Enabled is whether Sieve looks for a companion at all; off, the radio is never touched.
	Enabled bool `json:"enabled,omitempty"`
	// Key is this Sieve's pairing key as it is shown: 16 base32 characters in groups of four.
	// It is held here, beside the notes it guards on the radio, and is minted on first enable.
	Key string `json:"key,omitempty"`
	// TCP, when set, is a host:port the companion is dialled at instead of over Bluetooth.
	TCP string `json:"tcp,omitempty"`
	// SettleSeconds, when above 0, is how long a note must go without a new record to be named;
	// otherwise it is DefaultInkSettle.
	SettleSeconds int `json:"settle_seconds,omitempty"`
	// AutoTranscribe is whether a page due a transcript is transcribed without being asked, when
	// its note settles or when it is looked at. Absent is on: read it through AutoTranscribes.
	AutoTranscribe *bool `json:"auto_transcribe,omitempty"`
}

// AutoTranscribes is whether pages are transcribed without being asked; on unless set off.
func (s InkSettings) AutoTranscribes() bool {
	return s.AutoTranscribe == nil || *s.AutoTranscribe
}

// WithAutoTranscribe is s with AutoTranscribe set to on, so that the key is written either way.
func (s InkSettings) WithAutoTranscribe(on bool) InkSettings {
	s.AutoTranscribe = &on
	return s
}

// DefaultInkSettle is how long a note goes without a new record before it is named, unless
// InkSettings.SettleSeconds says otherwise.
const DefaultInkSettle = 5 * time.Minute

// Settle is how long a note must go without a new record to be named.
func (s InkSettings) Settle() time.Duration {
	if s.SettleSeconds > 0 {
		return time.Duration(s.SettleSeconds) * time.Second
	}
	return DefaultInkSettle
}

// ChatSettings are this machine's settings for chats, under a nested "chat" object.
type ChatSettings struct {
	// SettleSeconds, when above 0, is how long a chat must go with no question asked and no job
	// of it running to be named again; otherwise it is DefaultChatSettle.
	SettleSeconds int `json:"settle_seconds,omitempty"`
}

// DefaultChatSettle is how long a chat goes with no question asked and no job of it running before
// it is named again, unless ChatSettings.SettleSeconds says otherwise.
const DefaultChatSettle = 5 * time.Minute

// Settle is how long a chat must go with no question asked and no job of it running to be named
// again.
func (s ChatSettings) Settle() time.Duration {
	if s.SettleSeconds > 0 {
		return time.Duration(s.SettleSeconds) * time.Second
	}
	return DefaultChatSettle
}

// DefaultMaxAttachmentBytes is the out-of-the-box attachment ceiling.
//
// The number is chosen against the path a held file actually takes — file →
// base64 (x1.33) → JSON body → decode → disk — which holds roughly three copies
// of it at once. 5MB (smart-image's remote-fetch cap) would reject an ordinary
// PDF spec, which is exactly the material attachments exist for; past about 25MB
// base64-in-a-JSON-body is the wrong mechanism, and raising this setting far
// beyond it wants a streaming upload rather than a larger number.
//
// Model context is NOT the constraint: the bytes never reach a prompt. The CLI's
// cwd is the document directory, so the model opens the file itself.
const DefaultMaxAttachmentBytes = 25 * 1024 * 1024

// LongestCLITimeout is the longest any CLI run may take under these settings:
// the greatest of CLITimeoutLong and every PromptTimeouts entry.
func (s Settings) LongestCLITimeout() time.Duration {
	longest := s.CLITimeoutLong
	for _, t := range s.PromptTimeouts {
		longest = max(longest, t)
	}
	return time.Duration(longest) * time.Second
}

// MaxAttachmentMB is the attachment ceiling in the unit a person thinks in. The
// setting is stored in bytes so nothing downstream has to convert, and the
// settings panel is the one place that has to speak megabytes.
func (s Settings) MaxAttachmentMB() int {
	return s.AttachmentCeilingBytes() / (1024 * 1024)
}

// AttachmentCeilingBytes is the attachment ceiling with the default applied —
// the ONE normalisation point, so every consumer refuses at the same number.
func (s Settings) AttachmentCeilingBytes() int {
	if s.MaxAttachmentBytes <= 0 {
		return DefaultMaxAttachmentBytes
	}
	return s.MaxAttachmentBytes
}

// SpellcheckEnabled reports whether spelling is checked at all — the ONE
// normalisation point for the three-state field, so nothing downstream reads an
// absent setting as "off".
func (s Settings) SpellcheckEnabled() bool {
	return s.Spellcheck == nil || *s.Spellcheck
}

// Clone is s sharing no map, slice or pointer with s, so a change to either is
// not a change to the other.
func (s Settings) Clone() Settings {
	if s.Spellcheck != nil {
		on := *s.Spellcheck
		s.Spellcheck = &on
	}
	if s.Ink.AutoTranscribe != nil {
		on := *s.Ink.AutoTranscribe
		s.Ink.AutoTranscribe = &on
	}
	s.CustomLogParsers = slices.Clone(s.CustomLogParsers)
	s.WorkerPools = maps.Clone(s.WorkerPools)
	s.PromptTimeouts = maps.Clone(s.PromptTimeouts)
	s.AI.Containment = s.AI.Containment.Clone()
	return s
}

// WithSpellcheck returns a copy of s with the toggle set explicitly, which is
// how a flip persists: the key is written either way, so the file states what
// the user chose rather than falling back to the default.
func (s Settings) WithSpellcheck(on bool) Settings {
	s.Spellcheck = &on
	return s
}

// AISettings groups AI-subsystem settings under a nested "ai" object.
type AISettings struct {
	// Containment is always the FULL profile in memory (defaults + user
	// additions overlaid — see LoadContainmentProfile); ContainmentProfile.
	// WithoutBaseline is applied only at serialisation time (Settings.Marshal),
	// so settings.json holds just the user's additions on top of code defaults.
	Containment ContainmentProfile `json:"containment"`
}

// DiagramSettings groups diagram-subsystem settings under a nested "diagram" object.
type DiagramSettings struct {
	PlantumlServer string `json:"plantuml_server,omitempty"`
	DefaultType    string `json:"default_type,omitempty"`
}

// LookAndFeel overrides theme-supplied presentation values. Every field is
// three-state: empty means follow the theme. Field names deliberately match
// the theme-JSON/--theme-<key> variable names they override — Overrides()
// is a map overlay, not a per-field mapping, so a future key needs only a
// struct field plus one line in Overrides(), nothing else in the pipeline.
type LookAndFeel struct {
	EditorFont       string `json:"editor_font,omitempty"`        // prose
	MonoFont         string `json:"mono_font,omitempty"`          // code
	UIFont           string `json:"ui_font,omitempty"`            // chrome
	EditorScale      string `json:"editor_scale,omitempty"`       // "1.25" — unitless multiplier
	EditorLineHeight string `json:"editor_line_height,omitempty"` // "1.75"
	EditorMeasure    string `json:"editor_measure,omitempty"`     // "72ch"
	// PresentationMeasure is the slide width in Presentation Mode, independent of
	// EditorMeasure; unset presents at 72ch.
	PresentationMeasure string `json:"presentation_measure,omitempty"` // "100ch"
	// ChatMeasure is the width of a chat's thread and of the Ask panel docked
	// under it, independent of EditorMeasure; unset is 100ch.
	ChatMeasure string `json:"chat_measure,omitempty"` // "100ch"
}

// EditorScaleSteps is the closed set of allowed editor-scale multipliers, in
// ascending order. Users think in steps ("a bit bigger"), not px — this
// mirrors macOS Display settings / browser zoom / VS Code. A closed set
// (rather than a range) also means a hand-edited settings.json cannot
// persist an illegal intermediate value. 1.0 is the implicit default when
// EditorScale is unset (follow theme).
var EditorScaleSteps = []string{"0.85", "0.9", "1.0", "1.1", "1.25", "1.5", "1.75", "2.0"}

// Validation patterns for LookAndFeel fields. These values are written
// verbatim into a served stylesheet (main.go serveThemeCSS), and settings.json
// is hand-editable, so Overrides() (not just the settings-save path) must
// reject anything that could break out of a CSS custom-property value.
var (
	lookAndFeelFontPattern       = regexp.MustCompile(`^[A-Za-z0-9 ,"'\-]+$`)
	lookAndFeelLineHeightPattern = regexp.MustCompile(`^[12](\.[0-9]{1,2})?$`)
	lookAndFeelMeasurePattern    = regexp.MustCompile(`^(4[89]|[5-9][0-9]|1[0-3][0-9]|140)ch$`)
)

const lookAndFeelFontMaxLen = 120

// validFont reports whether a font-stack value is safe to emit verbatim into
// CSS and within the length budget.
func (l LookAndFeel) validFont(v string) bool {
	return v != "" && len(v) <= lookAndFeelFontMaxLen && lookAndFeelFontPattern.MatchString(v)
}

// validScale reports whether v is one of EditorScaleSteps exactly — a closed
// set, not a range: no intermediate value is legal.
func (l LookAndFeel) validScale(v string) bool {
	for _, step := range EditorScaleSteps {
		if v == step {
			return true
		}
	}
	return false
}

// validLineHeight reports whether a unitless line-height is well-formed AND
// numerically within the sane 1.2-2.4 range (the regex alone admits values
// like "1.0" or "2.9" that are syntactically fine but outside the range).
func (l LookAndFeel) validLineHeight(v string) bool {
	if !lookAndFeelLineHeightPattern.MatchString(v) {
		return false
	}
	n, err := strconv.ParseFloat(v, 64)
	return err == nil && n >= 1.2 && n <= 2.4
}

// validMeasure reports whether a measure value ("48ch"-"140ch") is well-formed.
func (l LookAndFeel) validMeasure(v string) bool {
	return lookAndFeelMeasurePattern.MatchString(v)
}

// Overrides returns theme-var name -> value for every field that is set and
// passes validation. Invalid or unset fields are omitted so the caller's map
// overlay leaves the theme's own value in place. Validating here (not only on
// save) means a hand-edited settings.json can never inject arbitrary CSS via
// the served stylesheet.
func (l LookAndFeel) Overrides() map[string]string {
	overrides := make(map[string]string, 8)
	if l.EditorFont != "" && l.validFont(l.EditorFont) {
		overrides["editorFont"] = l.EditorFont
	}
	if l.MonoFont != "" && l.validFont(l.MonoFont) {
		overrides["monoFont"] = l.MonoFont
	}
	if l.UIFont != "" && l.validFont(l.UIFont) {
		overrides["uiFont"] = l.UIFont
	}
	if l.EditorScale != "" && l.validScale(l.EditorScale) {
		overrides["editorScale"] = l.EditorScale
	}
	if l.EditorLineHeight != "" && l.validLineHeight(l.EditorLineHeight) {
		overrides["editorLineHeight"] = l.EditorLineHeight
	}
	if l.EditorMeasure != "" && l.validMeasure(l.EditorMeasure) {
		overrides["editorMeasure"] = l.EditorMeasure
	}
	if l.PresentationMeasure != "" && l.validMeasure(l.PresentationMeasure) {
		overrides["presentationMeasure"] = l.PresentationMeasure
	}
	if l.ChatMeasure != "" && l.validMeasure(l.ChatMeasure) {
		overrides["chatMeasure"] = l.ChatMeasure
	}
	return overrides
}

// StepEditorScale returns a copy of l with EditorScale moved one step through
// EditorScaleSteps in the given direction, for the "Increase/Decrease/Reset
// Editor Font" menu accelerators. An unset or invalid EditorScale is treated
// as sitting at the "1.0" step (the implicit default) before stepping.
// Stepping clamps at the ends of the set rather than wrapping. dir "reset"
// (or anything other than "up"/"down") clears the override back to empty
// (follow theme), regardless of the current value.
func (l LookAndFeel) StepEditorScale(dir string) LookAndFeel {
	if dir != "up" && dir != "down" {
		l.EditorScale = ""
		return l
	}

	idx := -1
	for i, step := range EditorScaleSteps {
		if l.EditorScale == step {
			idx = i
			break
		}
	}
	if idx == -1 {
		// Unset/invalid: anchor at "1.0".
		for i, step := range EditorScaleSteps {
			if step == "1.0" {
				idx = i
				break
			}
		}
	}

	if dir == "up" && idx < len(EditorScaleSteps)-1 {
		idx++
	} else if dir == "down" && idx > 0 {
		idx--
	}
	l.EditorScale = EditorScaleSteps[idx]
	return l
}

// ResolveCLI resolves the two things the CLI setting actually drives, which are
// no longer the same value: the executable to spawn (binary) and the argument
// dialect to render (dialect).
//
//   - dialect: when CLI is exactly one of the provider enum values
//     ("claude"/"agy"/"copilot"), that IS the dialect. Otherwise CLI is a legacy
//     hand-edited path (e.g. "~/x/claude-query.sh") and the dialect is inferred by
//     substring — exactly as the arg renderer (buildBaseArgs) does — so behaviour
//     is unchanged for such configs.
//   - binary: CLIPath wins when set (a wrapper script that stages auth then execs
//     the real CLI); otherwise the CLI value itself is the binary, resolved on
//     PATH as before.
func (s Settings) ResolveCLI() (binary, dialect string) {
	switch s.CLI {
	case "claude", "agy", "copilot":
		dialect = s.CLI
	default:
		switch {
		case strings.Contains(s.CLI, "claude"):
			dialect = "claude"
		case strings.Contains(s.CLI, "agy"):
			dialect = "agy"
		case strings.Contains(s.CLI, "copilot"):
			dialect = "copilot"
		default:
			dialect = s.CLI
		}
	}

	binary = s.CLI
	if p := strings.TrimSpace(s.CLIPath); p != "" {
		binary = p
	}
	return binary, dialect
}

// Tier returns the capability tier based on whether the configured CLI is
// reachable on PATH. Failing to find it degrades silently to Tier 1. The resolved
// binary (CLIPath override, else CLI) is what gets probed — a custom wrapper path
// determines availability just like a bare provider name does.
func (s Settings) Tier() Tier {
	binary, _ := s.ResolveCLI()
	if binary == "" {
		return TierDumb
	}

	// LookPath respects PATH from the environment. When launched from the Dock
	// on macOS the inherited PATH is minimal, so we resolve the login shell PATH
	// first to find tools installed in /usr/local/bin, /opt/homebrew/bin, etc.
	resolved := LoginPath()
	if err := os.Setenv("PATH", resolved); err != nil {
		logger.Error("tier check: failed to set PATH", "err", err)
		return TierDumb
	}

	if _, err := exec.LookPath(binary); err != nil {
		logger.Warn("tier check: CLI not found on resolved PATH",
			"cli", binary, "err", err, "resolved_path", resolved)
		return TierDumb
	}
	return TierSmart
}

// ParseSettings decodes settings JSON bytes and merges with defaults.
// Nil/empty data or a corrupt payload returns defaults without error.
func ParseSettings(data []byte) Settings {
	s := DefaultSettings()
	if len(data) == 0 {
		return s
	}

	var loaded Settings
	if err := json.Unmarshal(data, &loaded); err != nil {
		logger.Warn("ParseSettings: corrupt settings, using defaults", "err", err)
		return s
	}

	// Overlay loaded values, keeping defaults for zero values.
	if loaded.CLI != "" {
		s.CLI = loaded.CLI
	}
	if loaded.CLIPath != "" {
		s.CLIPath = loaded.CLIPath
	}
	if loaded.Model != "" {
		s.Model = loaded.Model
	}
	if loaded.CLITimeoutLong > 0 {
		s.CLITimeoutLong = loaded.CLITimeoutLong
	}
	if loaded.AutosaveDebounce > 0 {
		s.AutosaveDebounce = loaded.AutosaveDebounce
	}
	s.Debug = loaded.Debug
	if loaded.Theme != "" {
		s.Theme = loaded.Theme
	}
	if loaded.MaxHistoryVersions > 0 {
		s.MaxHistoryVersions = loaded.MaxHistoryVersions
	}
	if loaded.MaxAttachmentBytes > 0 {
		s.MaxAttachmentBytes = loaded.MaxAttachmentBytes
	}
	if loaded.Spellcheck != nil {
		s.Spellcheck = loaded.Spellcheck
	}
	if len(loaded.CustomLogParsers) > 0 {
		s.CustomLogParsers = loaded.CustomLogParsers
	}
	if len(loaded.WorkerPools) > 0 {
		s.WorkerPools = loaded.WorkerPools
	}
	if len(loaded.PromptTimeouts) > 0 {
		s.PromptTimeouts = loaded.PromptTimeouts
	}
	if loaded.Diagram.PlantumlServer != "" {
		s.Diagram.PlantumlServer = loaded.Diagram.PlantumlServer
	}
	if loaded.Diagram.DefaultType != "" {
		s.Diagram.DefaultType = loaded.Diagram.DefaultType
	}
	// LookAndFeel has no non-empty defaults (zero value = follow theme), so the
	// loaded struct can be assigned wholesale rather than field-by-field.
	s.LookAndFeel = loaded.LookAndFeel
	s.Ink = loaded.Ink
	s.Chat = loaded.Chat
	// Overlay persisted containment overrides onto the default profile so the
	// in-memory settings always carry the full profile (defaults + additions).
	s.AI.Containment = LoadContainmentProfile(loaded.AI.Containment)

	if pretty, err := json.MarshalIndent(s, "", "  "); err == nil {
		logger.Debug("ParseSettings: loaded", "settings", string(pretty))
	}

	return s
}

// Marshal serialises settings to indented JSON. Baseline containment entries
// are dropped before writing — settings.json holds only user additions, the
// baseline capability floor is reconstructed from code on load.
func (s Settings) Marshal() ([]byte, error) {
	s.AI.Containment = s.AI.Containment.WithoutBaseline()
	return json.MarshalIndent(s, "", "  ")
}

// DefaultSettings returns the out-of-the-box settings with sensible defaults.
func DefaultSettings() Settings {
	spellcheck := true
	return Settings{
		Spellcheck:         &spellcheck,
		CLITimeoutLong:     60,
		AutosaveDebounce:   30,
		Theme:              "sublime",
		MaxHistoryVersions: 200,
		MaxAttachmentBytes: DefaultMaxAttachmentBytes,
		WorkerPools:        map[string]int{}, // empty ⇒ every category uses the engine's defaultN
		AI:                 AISettings{Containment: DefaultContainmentProfile()},
		Diagram: DiagramSettings{
			PlantumlServer: "https://www.plantuml.com/plantuml",
			DefaultType:    "mermaid",
		},
	}
}

// LoginPath returns the PATH as seen by the user's login shell, which includes
// paths like /usr/local/bin and /opt/homebrew/bin that are absent when macOS
// launches an app from the Dock or Finder.
//
// The result is resolved once and cached for the process lifetime: the login
// PATH does not change while the app runs, and resolving it spawns an
// interactive login shell — doing that (and logging the full PATH) on every AI
// CLI call was both slow and drowned the logs. Cached ⇒ one shell spawn, one
// log line.
func LoginPath() string {
	loginPathOnce.Do(func() { loginPathCached = resolveLoginPath() })
	return loginPathCached
}

var (
	loginPathOnce   sync.Once
	loginPathCached string
)

// resolveLoginPath sources the user's login shell to read its PATH. We use
// $SHELL (defaulting to /bin/zsh) rather than /bin/bash so the correct shell
// config is sourced. For zsh we also pass -i (interactive) so .zshrc is read in
// addition to .zprofile — tools installed via npm/nvm typically add themselves
// only to .zshrc.
func resolveLoginPath() string {
	inherited := os.Getenv("PATH")
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh"
	}

	args := []string{"-l", "-c", "echo $PATH"}
	if strings.Contains(shell, "zsh") {
		args = []string{"-l", "-i", "-c", "echo $PATH"}
	}

	cmd := exec.Command(shell, args...)
	out, err := cmd.Output()
	if err != nil {
		logger.Warn("LoginPath: shell invocation failed, falling back to inherited PATH",
			"shell", shell, "err", err)
		return inherited
	}

	resolved := strings.TrimSpace(string(out))
	logger.Debug("LoginPath resolved (cached for process lifetime)", "shell", shell)
	return resolved
}
