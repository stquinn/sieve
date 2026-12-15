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
	ID     string `json:"id"`
	Cmd    string `json:"cmd"`
	Status string `json:"status"`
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

// SetCommands registers the slash commands the page runs. Nil refuses every
// command.
func (es *EditorService) SetCommands(commands *command.Registry, events CommandEvents) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.commands = commands
	es.commandEvents = events
}

// RunCommand runs the slash command inv under id, which the page mints and
// which is also the id of the command's job and of its block. It returns the
// command's PENDING step, the block that stands for its answer while it runs;
// every later step is told to the CommandEvents under id. A command refused
// at once (unknown, of another family than inv names, refusing what it was
// given, or with nothing to run it) is an error, and nothing is told.
func (es *EditorService) RunCommand(id string, inv command.Invocation) (CommandResult, error) {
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

// CancelCommand cancels the command running under id: no step of it is told
// from then on. An id running nothing changes nothing.
func (es *EditorService) CancelCommand(id string) {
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
	id, cmd string
	events  CommandEvents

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
