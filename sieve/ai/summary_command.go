package ai

import (
	"strings"

	"sieve/sieve/command"
	"sieve/sieve/domain"
)

type SummaryCommand struct {
	popupAnswer
}

func NewSummaryCommand(aiSvc *AIService, nodes domain.NodeResolver) *SummaryCommand {
	return &SummaryCommand{popupAnswer: newPopupAnswer(aiSvc, nodes)}
}

func (c *SummaryCommand) Name() command.Word { return command.WordSummary }
func (c *SummaryCommand) Description() string {
	return "3-bullet summary of the open note, chat or selection"
}
func (c *SummaryCommand) Family() command.Family { return command.FamilyAI }
func (c *SummaryCommand) ResultKind() string     { return "ai-block" }

func (c *SummaryCommand) Build(text string, ctx command.Context) (command.Job, error) {
	if err := c.available(); err != nil {
		return command.Job{}, err
	}
	inv := command.NewInvocationContext(text, ctx, c.nodes)
	content, err := inv.PromptContent(string(c.Name()))
	if err != nil {
		return command.Job{}, err
	}
	prompt := "Summarize the provided content in 3 concise, impactful Markdown bullet points. Keep it clear, direct, and factual. No intro preamble or concluding questions."
	if strings.TrimSpace(text) != "" {
		prompt += "\n\nSpecific focus from user: " + text
	}
	heading := c.heading("Summary", "of", "/summary", content, ctx, inv)
	ctx.SelectedText = ""
	return c.job("/summary", "SUMMARY", heading, prompt, content, ctx, inv), nil
}
