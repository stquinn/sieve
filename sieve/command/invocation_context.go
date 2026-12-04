package command

import (
	"errors"
	"fmt"
	"strings"

	"sieve/sieve/domain"
)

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
func NewInvocationContext(text string, ctx Context, resolver domain.NodeResolver) *InvocationContext {
	return &InvocationContext{
		text:     text,
		ctx:      ctx,
		resolver: resolver,
	}
}

// TargetAddress returns the address this invocation reads:
// the Address the lens named, or the open container from DocUUID.
// If Address is non-empty but malformed, it returns an error rather than falling back.
func (inv *InvocationContext) TargetAddress() (domain.Address, bool, error) {
	if a := strings.TrimSpace(inv.ctx.Address); a != "" {
		addr, err := domain.ParseAddress(a)
		if err != nil {
			return domain.Address{}, false, fmt.Errorf("invalid address %q: %w", a, err)
		}
		return addr, true, nil
	}
	if u := strings.TrimSpace(inv.ctx.DocUUID); u != "" {
		return domain.NewContainerAddress(u), true, nil
	}
	return domain.Address{}, false, nil
}

// Resolve resolves the target address lazily through the Router.
func (inv *InvocationContext) Resolve() (*domain.NodeDescriptor, error) {
	if inv.resolved {
		return inv.descriptor, inv.resolveErr
	}
	inv.resolved = true
	addr, ok, err := inv.TargetAddress()
	if err != nil {
		inv.resolveErr = err
		return nil, inv.resolveErr
	}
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
	desc, err := inv.Resolve()
	if err != nil {
		if errors.Is(err, domain.ErrNodeNotFound) {
			return "", "", inv.nothingToRead(cmd, nil)
		}
		return "", "", fmt.Errorf("/%s: %w", cmd, err)
	}
	if strings.TrimSpace(desc.Body) == "" {
		return "", "", inv.nothingToRead(cmd, desc)
	}
	return desc.Body, ScopeContainer, nil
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
	desc, err := inv.Resolve()
	if err != nil {
		if errors.Is(err, domain.ErrNodeNotFound) {
			return "", inv.nothingToRead(cmd, nil)
		}
		return "", fmt.Errorf("/%s: %w", cmd, err)
	}
	if strings.TrimSpace(desc.Body) == "" {
		return "", inv.nothingToRead(cmd, desc)
	}
	return desc.Body, nil
}

// nothingToRead is cmd's refusal of read, which has nothing to read: "this has
// nothing to read yet", followed by read's summary when it has one, so the
// refusal says what read is; read is nil when nothing was resolved.
func (inv *InvocationContext) nothingToRead(cmd string, read *domain.NodeDescriptor) error {
	if read != nil {
		if summary := strings.TrimSpace(read.Summary); summary != "" {
			return fmt.Errorf("/%s: this has nothing to read yet: %s", cmd, summary)
		}
	}
	return fmt.Errorf("/%s: this has nothing to read yet", cmd)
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
