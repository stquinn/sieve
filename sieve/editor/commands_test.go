package editor

import (
	"reflect"
	"testing"
	"testing/synctest"

	"sieve/sieve/command"
	"sieve/sieve/domain"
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

// heardCommands records each command step published, in order.
type heardCommands struct{ steps []CommandResult }

func (h *heardCommands) Hear(e domain.Event) {
	if r, ok := e.(CommandResult); ok {
		h.steps = append(h.steps, r)
	}
}

// newCommandWorkspace is a workspace running the command "gated", of family ai, on a job engine of
// its own, its later steps told to the heardCommands returned. It must be built inside a synctest
// bubble.
func newCommandWorkspace(t *testing.T) (*workspaceService, *heardCommands, chan struct{}) {
	t.Helper()
	reg := newTestRegistry()
	ds, st := newTestDocumentService(t, reg)
	es := newTestEditor(t, reg, ds, st, 0)
	commands := command.NewRegistry()
	commands.SetEngine(newTestEngine(t, map[string]int{command.Category: 1}, 1, services.NewJobTracker(nil)))
	gate := make(chan struct{})
	commands.Register(&gatedCommand{family: command.FamilyAI, gate: gate})
	heard := &heardCommands{}
	es.events.Subscribe(heard)
	ws := workspaceOver(es, func(w *WorkspaceWiring) { w.Commands = commands })
	return ws, heard, gate
}

// A command's call returns its PENDING step, the block standing for its answer under the id the
// page gave it, and every later step is told under that id: the command settled, or nothing once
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

				pending, err := ws.RunCommand("c-1", command.Invocation{Family: command.FamilyAI, Cmd: "gated", Text: "hi"})
				if err != nil {
					t.Fatalf("RunCommand: %v", err)
				}
				if pending.ID != "c-1" || pending.Cmd != "gated" || pending.Status != command.StatusPending ||
					pending.Block == nil || pending.Block.Attrs["id"] != "c-1" || pending.Block.Attrs["question"] != "hi" {
					t.Fatalf("pending = %+v, want the PENDING block under c-1", pending)
				}

				if tc.cancel {
					ws.CancelCommand("c-1")
				}
				close(gate)
				synctest.Wait()

				var got []command.Status
				for _, step := range heard.steps {
					if step.ID != "c-1" {
						t.Errorf("a step was told under %q, want c-1", step.ID)
					}
					got = append(got, step.Status)
				}
				if len(got) != len(tc.want) || (len(got) > 0 && got[0] != tc.want[0]) {
					t.Fatalf("told %v, want %v", got, tc.want)
				}
				if len(got) > 0 && heard.steps[0].Block.Attrs["response"] != "answer:hi" {
					t.Errorf("the settled step = %+v, want the command's answer", heard.steps[0])
				}
			})
		})
	}
}

// A command refused at once is an error of the call, and nothing is told of it.
func TestWorkspaceService_RunCommandRefusedAtOnceIsAnError(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   string
		inv  command.Invocation
		none bool // no registry
	}{
		{name: "an unknown command", id: "c-1", inv: command.Invocation{Cmd: "nope"}},
		{name: "another family", id: "c-1", inv: command.Invocation{Family: command.FamilyUtil, Cmd: "gated"}},
		{name: "no id", inv: command.Invocation{Cmd: "gated"}},
		{name: "no commands", id: "c-1", inv: command.Invocation{Cmd: "gated"}, none: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ws, heard, _ := newCommandWorkspace(t)
				if tc.none {
					ws.commands = nil
				}
				if _, err := ws.RunCommand(tc.id, tc.inv); err == nil {
					t.Error("RunCommand answered no error")
				}
				synctest.Wait()
				if len(heard.steps) != 0 {
					t.Errorf("told %+v of a refused command", heard.steps)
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := newTestRegistry()
			ds, _ := newTestDocumentService(t, reg)
			es := NewEditorService(EditorWiring{Documents: ds, Registry: reg}).(*editorService)
			t.Cleanup(es.Stop)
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
