package editor

import (
	"errors"
	"sync"

	"sieve/sieve/command"
)

// CommandResult is one step of a command's lifecycle, under the id the page
// gave the command. A command answers PENDING when it is accepted, PENDING
// again each time its running block changes (the block as it now stands, its
// answer grown), then COMPLETE or ERROR. An ERROR after any of the answer was
// written carries the block, cut short, with what was written.
type CommandResult struct {
	ID     string         `json:"id"`
	Cmd    command.Word   `json:"cmd"`
	Status command.Status `json:"status"`
	// Block is the block this step produced, replacing the one before; nil
	// when the step produced none.
	Block *command.Block `json:"block,omitempty"`
	// Error says why the command failed; "" unless Status is ERROR.
	Error string `json:"error,omitempty"`
}

// CommandEvents hears every step of a command after the one RunCommand
// returns.
type CommandEvents interface {
	CommandResult(r CommandResult)
}

func (es *editorService) SetCommands(commands *command.Registry, events CommandEvents) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.commands = commands
	es.commandEvents = events
}

func (es *editorService) RunCommand(id string, inv command.Invocation) (CommandResult, error) {
	es.mu.RLock()
	commands, events := es.commands, es.commandEvents
	es.mu.RUnlock()
	if id == "" {
		return CommandResult{}, errors.New("a command needs an id")
	}
	if commands == nil {
		return CommandResult{}, errors.New("commands are unavailable")
	}
	run := &commandRun{id: id, cmd: inv.Cmd, events: events}
	commands.Dispatch(inv.Cmd, inv.Family, inv.Text, inv.Invoked(), id, run.step)
	first := run.first()
	if first.Status == command.StatusError {
		return CommandResult{}, errors.New(first.Error)
	}
	return first, nil
}

func (es *editorService) CancelCommand(id string) {
	es.mu.RLock()
	commands := es.commands
	es.mu.RUnlock()
	if commands != nil {
		commands.Cancel(id)
	}
}

// commandRun is one dispatched command's steps: the first, which
// command.Registry.Dispatch takes before it returns, is kept for RunCommand to
// return, and every later one is told to events.
type commandRun struct {
	id     string
	cmd    command.Word
	events CommandEvents

	mu      sync.Mutex
	pending *CommandResult
}

// step takes one step of the command.
func (r *commandRun) step(o command.Outcome) {
	result := CommandResult{ID: r.id, Cmd: r.cmd, Status: o.Status, Block: o.Block, Error: o.Err}
	r.mu.Lock()
	if r.pending == nil {
		r.pending = &result
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	if r.events != nil {
		r.events.CommandResult(result)
	}
}

// first is the command's first step; Dispatch takes one before it returns.
func (r *commandRun) first() CommandResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pending == nil {
		return CommandResult{ID: r.id, Cmd: r.cmd, Status: command.StatusError, Error: "the command answered nothing"}
	}
	return *r.pending
}
