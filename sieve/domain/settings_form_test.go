package domain

import (
	"reflect"
	"slices"
	"testing"
)

// formOf is the form of the default settings, as the dialog reads it.
func formOf(s Settings) SettingsForm {
	return s.Form([]PromptTimeout{{Name: "file", DisplayName: "Smart Filing"}, {Name: "ask", DisplayName: "Ask"}})
}

// Each field the dialog owns is stored by its rule, and the stored setting reads back into the form
// as its input holds it.
func TestSettingsForm_AppliesEachFieldByItsRule(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(*SettingsForm)
		check func(t *testing.T, s Settings, back SettingsForm)
	}{
		{"the CLI path is trimmed beside the provider", func(f *SettingsForm) {
			f.CLI, f.CLIPath = "claude", "  /opt/bin/claude-query.sh  "
		}, func(t *testing.T, s Settings, back SettingsForm) {
			if s.CLIPath != "/opt/bin/claude-query.sh" || s.CLI != "claude" {
				t.Errorf("cli %q path %q", s.CLI, s.CLIPath)
			}
		}},
		{"the diagram settings are stored as given", func(f *SettingsForm) {
			f.Diagram = DiagramSettings{PlantumlServer: "https://plantuml.example.com", DefaultType: "plantuml"}
		}, func(t *testing.T, s Settings, back SettingsForm) {
			if s.Diagram.PlantumlServer != "https://plantuml.example.com" || s.Diagram.DefaultType != "plantuml" {
				t.Errorf("diagram %+v", s.Diagram)
			}
		}},
		{"a width is stored in characters and shown back bare", func(f *SettingsForm) {
			f.LookAndFeel.EditorMeasure, f.LookAndFeel.PresentationMeasure, f.LookAndFeel.ChatMeasure = " 64 ", "120", ""
		}, func(t *testing.T, s Settings, back SettingsForm) {
			got := []string{s.LookAndFeel.EditorMeasure, s.LookAndFeel.PresentationMeasure, s.LookAndFeel.ChatMeasure}
			if !slices.Equal(got, []string{"64ch", "120ch", ""}) {
				t.Errorf("stored %v", got)
			}
			shown := []string{back.LookAndFeel.EditorMeasure, back.LookAndFeel.PresentationMeasure, back.LookAndFeel.ChatMeasure}
			if !slices.Equal(shown, []string{"64", "120", ""}) {
				t.Errorf("shown %v", shown)
			}
		}},
		{"the attachment ceiling is entered in megabytes and stored in bytes", func(f *SettingsForm) {
			f.MaxAttachmentMB = 25
		}, func(t *testing.T, s Settings, back SettingsForm) {
			if s.MaxAttachmentBytes != 25*1024*1024 || back.MaxAttachmentMB != 25 {
				t.Errorf("stored %d shown %d", s.MaxAttachmentBytes, back.MaxAttachmentMB)
			}
		}},
		{"a settle time of 0 is the default", func(f *SettingsForm) {
			f.ChatSettleSeconds, f.InkSettleSeconds = 0, 9
		}, func(t *testing.T, s Settings, back SettingsForm) {
			if s.Chat.SettleSeconds != 0 || s.Ink.SettleSeconds != 9 {
				t.Errorf("chat %d ink %d", s.Chat.SettleSeconds, s.Ink.SettleSeconds)
			}
			if back.ChatSettleSeconds != int(ChatSettings{}.Settle().Seconds()) || back.InkSettleSeconds != 9 {
				t.Errorf("shown chat %d ink %d", back.ChatSettleSeconds, back.InkSettleSeconds)
			}
		}},
		{"auto-transcribe off is stored off", func(f *SettingsForm) {
			f.InkAutoTranscribe = false
		}, func(t *testing.T, s Settings, back SettingsForm) {
			if s.Ink.AutoTranscribes() || back.InkAutoTranscribe {
				t.Errorf("auto-transcribe still on")
			}
		}},
		{"a prompt timeout below 1 is no override", func(f *SettingsForm) {
			f.PromptTimeouts[0].Seconds, f.PromptTimeouts[1].Seconds = 120, 0
		}, func(t *testing.T, s Settings, back SettingsForm) {
			if !reflect.DeepEqual(s.PromptTimeouts, map[string]int{"file": 120}) {
				t.Errorf("timeouts %v", s.PromptTimeouts)
			}
			if back.PromptTimeouts[0] != (PromptTimeout{Name: "file", DisplayName: "Smart Filing", Seconds: 120}) {
				t.Errorf("shown %+v", back.PromptTimeouts[0])
			}
		}},
		{"a log parser missing its name or pattern is dropped", func(f *SettingsForm) {
			f.CustomLogParsers = []CustomLogParser{{Name: "nginx", Pattern: "^x"}, {Name: "half"}}
		}, func(t *testing.T, s Settings, back SettingsForm) {
			if !reflect.DeepEqual(s.CustomLogParsers, []CustomLogParser{{Name: "nginx", Pattern: "^x"}}) {
				t.Errorf("parsers %+v", s.CustomLogParsers)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var s Settings
			s.AI.Containment = DefaultContainmentProfile()
			f := formOf(s)
			tc.edit(&f)
			f.Apply(&s)
			tc.check(t, s, formOf(s))
		})
	}
}

// A number that is not a positive count leaves its setting as it was.
func TestSettingsForm_LeavesASettingWhoseInputIsNotAPositiveNumber(t *testing.T) {
	s := Settings{MaxAttachmentBytes: 50 * 1024 * 1024, CLITimeoutLong: 90, MaxHistoryVersions: 500, AutosaveDebounce: 45}
	s.Chat.SettleSeconds, s.Ink.SettleSeconds = 7, 8
	f := formOf(s)
	f.MaxAttachmentMB, f.CLITimeoutLong, f.ChatSettleSeconds, f.InkSettleSeconds = 0, 0, -1, -1
	f.MaxHistoryVersions, f.AutosaveDebounce = 0, -1
	f.Apply(&s)
	if s.MaxAttachmentBytes != 50*1024*1024 || s.CLITimeoutLong != 90 || s.Chat.SettleSeconds != 7 || s.Ink.SettleSeconds != 8 ||
		s.MaxHistoryVersions != 500 || s.AutosaveDebounce != 45 {
		t.Errorf("a setting moved: %+v", s)
	}
}

// Apply sets only the fields the dialog owns: the spellcheck toggle, the worker pools and Ink's
// flag, key and dial address survive it.
func TestSettingsForm_LeavesFieldsTheDialogDoesNotOwn(t *testing.T) {
	off := false
	s := Settings{Spellcheck: &off, WorkerPools: map[string]int{"ai": 3}}
	s.Ink.Enabled, s.Ink.Key, s.Ink.TCP = true, "k", "10.0.0.2:9"
	f := formOf(s)
	f.Theme = "nord"
	f.Apply(&s)
	if s.Spellcheck == nil || *s.Spellcheck || s.WorkerPools["ai"] != 3 || !s.Ink.Enabled || s.Ink.Key != "k" || s.Ink.TCP != "10.0.0.2:9" {
		t.Errorf("a field the dialog does not own moved: %+v", s)
	}
	if s.Theme != "nord" {
		t.Errorf("theme = %q", s.Theme)
	}
}

// The AI Access tab's grants: a tool is named for the CLI open now, a file grant has no constraint,
// a server keeps the fields of its transport, a blank row is dropped, the baseline is shown locked
// and is never the person's to save, and every grant reads back as it was entered.
func TestSettingsForm_StoresTheAccessGrants(t *testing.T) {
	var s Settings
	s.AI.Containment = DefaultContainmentProfile()
	f := formOf(s)
	f.CLI = "claude"
	f.Access.Tools = []ToolRow{
		{Label: "Edit", Type: "file", Constraint: "ignored"},
		{Label: "Curl", Type: "network", Constraint: " api.example.com "},
		{Label: "  "},
	}
	f.Access.Directories = []string{"/srv/notes", ""}
	f.Access.Servers = []ServerRow{
		{Name: "forgejo", Transport: "stdio", Command: "forgejo-mcp", Args: "serve  --stdio", URL: "ignored"},
		{Name: "docs", Transport: "http", URL: "https://docs.example.com/mcp", Headers: " X-Team = eng ,X-Api-Key=secret=1,bad", Command: "ignored"},
		{Name: ""},
	}
	f.Apply(&s)

	own := s.AI.Containment.WithoutBaseline()
	wantTools := []ToolGrant{
		{Type: "file", Label: "Edit", Names: map[string]string{"claude": "Edit"}},
		{Type: "network", Label: "Curl", Names: map[string]string{"claude": "Curl"}, Constraint: "api.example.com"},
	}
	if !reflect.DeepEqual(own.Tools, wantTools) {
		t.Errorf("tools %+v", own.Tools)
	}
	if !reflect.DeepEqual(own.Directories, []DirGrant{{Path: "/srv/notes"}}) {
		t.Errorf("directories %+v", own.Directories)
	}
	wantServers := []McpGrant{
		{Name: "forgejo", Transport: "stdio", Command: "forgejo-mcp", Args: []string{"serve", "--stdio"}},
		{Name: "docs", Transport: "http", URL: "https://docs.example.com/mcp", Headers: map[string]string{"X-Team": "eng", "X-Api-Key": "secret=1"}},
	}
	if !reflect.DeepEqual(own.McpServers, wantServers) {
		t.Errorf("servers %+v", own.McpServers)
	}

	back := formOf(s).Access
	if len(back.BaselineTools) == 0 || len(back.BaselineDirectories) == 0 || len(back.BaselineServers) == 0 {
		t.Errorf("the baseline is not shown: %+v", back)
	}
	if back.Tools[0].CLIName != "Edit" || back.Tools[1].Constraint != "api.example.com" {
		t.Errorf("tools read back %+v", back.Tools)
	}
	if back.Servers[0].Args != "serve --stdio" || back.Servers[1].Headers != "X-Api-Key=secret=1,X-Team=eng" {
		t.Errorf("servers read back %+v", back.Servers)
	}
	if len(back.Directories) != 1 || back.Directories[0] != "/srv/notes" {
		t.Errorf("directories read back %v", back.Directories)
	}

	f = formOf(s)
	f.Apply(&s)
	if !reflect.DeepEqual(s.AI.Containment.WithoutBaseline(), own) {
		t.Errorf("a save of the form as read changed the grants")
	}
}
