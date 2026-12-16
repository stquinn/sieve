package ai

import (
	"strings"

	"sieve/sieve/command"
	"sieve/sieve/domain"
)

type TodoCommand struct {
	popupAnswer
}

func NewTodoCommand(aiSvc *AIService, nodes domain.NodeResolver) *TodoCommand {
	return &TodoCommand{popupAnswer: newPopupAnswer(aiSvc, nodes)}
}

func (c *TodoCommand) Name() command.Word { return command.WordTodo }
func (c *TodoCommand) Description() string {
	return "Extract open action items, TODOs, and decisions from the open note, chat or selection as a checklist"
}
func (c *TodoCommand) Family() command.Family { return command.FamilyAI }
func (c *TodoCommand) ResultKind() string     { return "ai-block" }

func (c *TodoCommand) Build(text string, ctx command.Context) (command.Job, error) {
	if err := c.available(); err != nil {
		return command.Job{}, err
	}
	inv := command.NewInvocationContext(text, ctx, c.nodes)
	content, err := inv.PromptContent(string(c.Name()))
	if err != nil {
		return command.Job{}, err
	}
	prompt := "Scan the provided content and extract all open TODOs, action items, tasks, and key decisions. Format as a clean Markdown checklist using '- [ ]'. If no explicit tasks exist, infer 3-5 logical next action steps. Keep it direct with no preamble."
	if strings.TrimSpace(text) != "" {
		prompt += "\n\nUser request filter: " + text
	}
	heading := c.heading("Action Items", "in", "/todo", content, ctx, inv)
	ctx.SelectedText = ""
	return c.job("/todo", "TODO", heading, prompt, content, ctx, inv), nil
}
