package command

import (
	"fmt"
	"strings"

	"sieve/sieve/domain"
)

// ContentCap is the maximum content size inlined into an AI prompt or operand (200 KB).
// Content over this size is left out and replaced with an instruction to read it via get_by_uri.
const ContentCap = 200 * 1024

// Scope describes the source of the content resolved by an InvocationContext.
type Scope string

const (
	ScopeInlineText   Scope = "Inline Text"
	ScopeSelectedText Scope = "Selected Text"
	ScopeContainer    Scope = "Container"
)

// InvocationContext carries what an invocation knows about its invocation site,
// lazily resolving Title, Summary, and Body through the Router.
type InvocationContext struct {
	text     string
	ctx      Context
	resolver domain.NodeResolver

	resolved   bool
	descriptor *domain.NodeDescriptor
	resolveErr error
}

// NewInvocationContext creates an InvocationContext for a command invocation.
// If resolver is nil, it falls back to ctx.Resolver.
func NewInvocationContext(text string, ctx Context, resolver domain.NodeResolver) *InvocationContext {
	if resolver == nil {
		resolver = ctx.Resolver
	}
	return &InvocationContext{
		text:     text,
		ctx:      ctx,
		resolver: resolver,
	}
}

// TargetAddress returns the address this invocation reads:
// the Address the lens named, or the open container from DocUUID.
func (inv *InvocationContext) TargetAddress() (domain.Address, bool) {
	if a := strings.TrimSpace(inv.ctx.Address); a != "" {
		if addr, err := domain.ParseAddress(a); err == nil {
			return addr, true
		}
	}
	if u := strings.TrimSpace(inv.ctx.DocUUID); u != "" {
		return domain.NewContainerAddress(u), true
	}
	return domain.Address{}, false
}

// Resolve resolves the target address lazily through the Router.
func (inv *InvocationContext) Resolve() (*domain.NodeDescriptor, error) {
	if inv.resolved {
		return inv.descriptor, inv.resolveErr
	}
	inv.resolved = true
	addr, ok := inv.TargetAddress()
	if !ok {
		inv.resolveErr = domain.ErrNodeNotFound
		return nil, inv.resolveErr
	}
	if inv.resolver == nil {
		inv.resolveErr = domain.ErrNodeNotFound
		return nil, inv.resolveErr
	}
	desc, err := inv.resolver.Resolve(addr)
	if err != nil {
		inv.resolveErr = err
		return nil, err
	}
	inv.descriptor = &desc
	return inv.descriptor, nil
}

// Title returns the title of what the invocation reads, or empty string.
func (inv *InvocationContext) Title() string {
	desc, err := inv.Resolve()
	if err != nil || desc == nil {
		return ""
	}
	return desc.Title
}

// Summary returns the summary of what the invocation reads, or empty string.
func (inv *InvocationContext) Summary() string {
	desc, err := inv.Resolve()
	if err != nil || desc == nil {
		return ""
	}
	return desc.Summary
}

// Body returns the resolved body of what the invocation reads.
func (inv *InvocationContext) Body() (string, error) {
	desc, err := inv.Resolve()
	if err != nil || desc == nil {
		return "", err
	}
	return desc.Body, nil
}

// Operand resolves content following the unified priority:
// inline text > selection > container Body.
// Used by /stats, /hash, /base64.
func (inv *InvocationContext) Operand(cmd string) (content string, scope Scope, err error) {
	if t := strings.TrimSpace(inv.text); t != "" {
		return inv.text, ScopeInlineText, nil
	}
	if s := strings.TrimSpace(inv.ctx.SelectedText); s != "" {
		return inv.ctx.SelectedText, ScopeSelectedText, nil
	}
	addr, ok := inv.TargetAddress()
	if !ok {
		return "", "", fmt.Errorf("/%s: this has nothing to read yet", cmd)
	}
	desc, err := inv.Resolve()
	if err != nil || desc == nil || strings.TrimSpace(desc.Body) == "" {
		return "", "", fmt.Errorf("/%s: this has nothing to read yet", cmd)
	}
	body := desc.Body
	if len([]byte(body)) > ContentCap {
		notice := fmt.Sprintf("Content is too large to include in prompt (>200 KB). Read it with get_by_uri at %s.", addr.String())
		return notice, ScopeContainer, nil
	}
	return body, ScopeContainer, nil
}

// PromptContent resolves the content to work on for AI commands (/summary, /todo):
// selection > container Body. It refuses when neither provides content.
// Attachments carry their own content, so when attachments are present and
// selection/body are empty, PromptContent returns empty without error.
func (inv *InvocationContext) PromptContent(cmd string) (string, error) {
	if s := strings.TrimSpace(inv.ctx.SelectedText); s != "" {
		return inv.ctx.SelectedText, nil
	}
	if len(inv.ctx.Attachments) > 0 {
		return "", nil
	}
	addr, ok := inv.TargetAddress()
	if !ok {
		return "", fmt.Errorf("/%s: this has nothing to read yet", cmd)
	}
	desc, err := inv.Resolve()
	if err != nil || desc == nil || strings.TrimSpace(desc.Body) == "" {
		return "", fmt.Errorf("/%s: this has nothing to read yet", cmd)
	}
	body := desc.Body
	if len([]byte(body)) > ContentCap {
		return fmt.Sprintf("Content is too large to include in prompt (>200 KB). Read it with get_by_uri at %s.", addr.String()), nil
	}
	return body, nil
}

// ScopeNote returns a parenthetical byte and word count for scope formatting.
func (inv *InvocationContext) ScopeNote(content string, scope Scope) string {
	n := len([]byte(content))
	if scope == ScopeContainer {
		words := len(strings.Fields(content))
		return fmt.Sprintf("(%d bytes, %d words)", n, words)
	}
	return fmt.Sprintf("(%d bytes)", n)
}
