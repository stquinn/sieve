package editor

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"

	"sieve/ident"
	"sieve/sieve/command"
	"sieve/sieve/domain"
	"sieve/sieve/eventtest"
	"sieve/sieve/services"
)

// gatedCommand is a slash command whose work answers once its gate is closed.
type gatedCommand struct {
	family command.Family
	gate   chan struct{}
}

func (c *gatedCommand) Name() command.Word     { return "gated" }
func (c *gatedCommand) Description() string    { return "a command that waits for its gate" }
func (c *gatedCommand) Family() command.Family { return c.family }
func (c *gatedCommand) ResultKind() string     { return "ai-block" }
func (c *gatedCommand) Build(text string, _ command.Context) (command.Job, error) {
	return command.Job{
		Label:   "/gated " + text,
		Pending: &command.Block{Kind: "ai-block", Attrs: map[string]interface{}{"question": text}},
		Work: func() (command.Block, error) {
			<-c.gate
			return command.Block{Kind: "ai-block", Attrs: map[string]interface{}{"response": "answer:" + text}}, nil
		},
	}, nil
}

// newCommandWorkspace is a workspace running the command "gated", of family ai, on a job engine of
// its own, its later steps told to the steps returned. It must be built inside a synctest
// bubble.
func newCommandWorkspace(t *testing.T) (*workspaceService, eventtest.Of[CommandResult], chan struct{}) {
	t.Helper()
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)
	commands := command.NewRegistry()
	commands.SetEngine(newTestEngine(t, map[string]int{command.Category: 1}, 1, services.NewJobTracker(nil)))
	gate := make(chan struct{})
	commands.Register(&gatedCommand{family: command.FamilyAI, gate: gate})
	heard := eventtest.Of[CommandResult]{Recorder: &eventtest.Recorder{}}
	es.events.Subscribe(heard.Recorder)
	ws := workspaceOver(es, func(w *WorkspaceWiring) { w.Commands = commands })
	return ws, heard, gate
}

// A command's call returns its PENDING step, the block standing for its answer under the id Go
// gave the run, and every later step is told under that id: the command settled, or nothing once
// it is cancelled.
func TestWorkspaceService_RunCommandReturnsThePendingStepAndTellsTheRest(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel bool
		want   []command.Status
	}{
		{name: "settled", want: []command.Status{command.StatusComplete}},
		{name: "cancelled", cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ws, heard, gate := newCommandWorkspace(t)

				pending, err := ws.RunCommand(command.Invocation{Family: command.FamilyAI, Cmd: "gated", Text: "hi"})
				if err != nil {
					t.Fatalf("RunCommand: %v", err)
				}
				id := pending.ID
				if !ident.Valid(id) || pending.Cmd != "gated" || pending.Status != command.StatusPending ||
					pending.Block == nil || pending.Block.Attrs["id"] != id || pending.Block.Attrs["question"] != "hi" {
					t.Fatalf("pending = %+v, want the PENDING block under a uuid Go minted", pending)
				}

				if tc.cancel {
					ws.CancelCommand(id)
				}
				close(gate)
				synctest.Wait()

				steps := heard.All()
				var got []command.Status
				for _, step := range steps {
					if step.ID != id {
						t.Errorf("a step was told under %q, want %q", step.ID, id)
					}
					got = append(got, step.Status)
				}
				if len(got) != len(tc.want) || (len(got) > 0 && got[0] != tc.want[0]) {
					t.Fatalf("told %v, want %v", got, tc.want)
				}
				if len(got) > 0 && steps[0].Block.Attrs["response"] != "answer:hi" {
					t.Errorf("the settled step = %+v, want the command's answer", steps[0])
				}
			})
		})
	}
}

// A command refused at once is an error of the call, and nothing is told of it.
func TestWorkspaceService_RunCommandRefusedAtOnceIsAnError(t *testing.T) {
	for _, tc := range []struct {
		name string
		inv  command.Invocation
		none bool // no registry
	}{
		{name: "an unknown command", inv: command.Invocation{Cmd: "nope"}},
		{name: "another family", inv: command.Invocation{Family: command.FamilyUtil, Cmd: "gated"}},
		{name: "no commands", inv: command.Invocation{Cmd: "gated"}, none: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ws, heard, _ := newCommandWorkspace(t)
				if tc.none {
					ws.commands = nil
				}
				if _, err := ws.RunCommand(tc.inv); err == nil {
					t.Error("RunCommand answered no error")
				}
				synctest.Wait()
				if steps := heard.All(); len(steps) != 0 {
					t.Errorf("told %+v of a refused command", steps)
				}
			})
		})
	}
}

// settingsHeld is a StateService answering settings; anything but LoadSettings panics.
type settingsHeld struct {
	services.StateService
	settings domain.Settings
}

func (s settingsHeld) LoadSettings() domain.Settings { return s.settings }

// The page's settings are the persisted ones, each absent one its default, and the commands
// registered; a workspace with neither state nor commands answers every default.
func TestWorkspaceService_PageSettingsAreThePersistedSettingsAndTheCommands(t *testing.T) {
	off := false
	for _, tc := range []struct {
		name     string
		state    services.StateService
		commands bool
		cli      string // a stub executable written to a temp dir and named as the settings CLI path
		want     PageSettings
	}{
		{name: "no state and no commands",
			want: PageSettings{SpellcheckEnabled: true, Commands: []command.Info{}, AssetURLPrefix: domain.AssetURLPrefix}},
		{name: "settings never said", state: settingsHeld{}, commands: true,
			want: PageSettings{SpellcheckEnabled: true,
				Commands:       []command.Info{{Name: "gated", Description: "a command that waits for its gate", Family: command.FamilyAI, ResultKind: "ai-block"}},
				AssetURLPrefix: domain.AssetURLPrefix}},
		{name: "settings said", state: settingsHeld{settings: domain.Settings{Spellcheck: &off}},
			want: PageSettings{SpellcheckEnabled: false, Commands: []command.Info{}, AssetURLPrefix: domain.AssetURLPrefix}},
		{name: "an AI CLI found", cli: "claude",
			want: PageSettings{SpellcheckEnabled: true, Commands: []command.Info{}, AssetURLPrefix: domain.AssetURLPrefix, Smart: true}},
		{name: "an AI CLI named but missing", state: settingsHeld{settings: domain.Settings{CLI: "claude", CLIPath: "/nonexistent/claude"}},
			want: PageSettings{SpellcheckEnabled: true, Commands: []command.Info{}, AssetURLPrefix: domain.AssetURLPrefix}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := newTestRegistry()
			ds, _ := newTestDocumentService(t, reg)
			es := NewEditorService(EditorWiring{Documents: ds, Registry: reg}).(*editorService)
			t.Cleanup(es.Stop)
			if tc.cli != "" {
				stub := filepath.Join(t.TempDir(), tc.cli)
				if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
					t.Fatal(err)
				}
				tc.state = settingsHeld{settings: domain.Settings{CLI: tc.cli, CLIPath: stub}}
			}
			wiring := WorkspaceWiring{Editor: es, State: tc.state}
			if tc.commands {
				wiring.Commands = command.NewRegistry()
				wiring.Commands.Register(&gatedCommand{family: command.FamilyAI})
			}
			if got := NewWorkspaceService(wiring).PageSettings(); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("PageSettings = %+v, want %+v", got, tc.want)
			}
		})
	}
}
