package command

import (
	"strings"
	"testing"

	"sieve/sieve/domain"
)

type stubNodeResolver struct {
	nodes        map[string]domain.NodeDescriptor
	resolveCalls int
}

func (s *stubNodeResolver) Resolve(addr domain.Address) (domain.NodeDescriptor, error) {
	s.resolveCalls++
	if s.nodes == nil {
		return domain.NodeDescriptor{}, domain.ErrNodeNotFound
	}
	desc, ok := s.nodes[addr.String()]
	if !ok {
		desc, ok = s.nodes[addr.Container]
	}
	if !ok {
		return domain.NodeDescriptor{}, domain.ErrNodeNotFound
	}
	return desc, nil
}

func TestInvocationContext_Order(t *testing.T) {
	resolver := &stubNodeResolver{
		nodes: map[string]domain.NodeDescriptor{
			"sieve://c1": {
				URI:   "sieve://c1",
				ID:    "c1",
				Title: "Container 1",
				Body:  "container body",
			},
		},
	}

	tests := []struct {
		name        string
		text        string
		ctx         Context
		wantContent string
		wantScope   Scope
	}{
		{
			name:        "inline text wins over selection and body",
			text:        "inline query",
			ctx:         Context{DocUUID: "c1", SelectedText: "selected text"},
			wantContent: "inline query",
			wantScope:   ScopeInlineText,
		},
		{
			name:        "selection wins over body when no inline text",
			text:        "",
			ctx:         Context{DocUUID: "c1", SelectedText: "selected text"},
			wantContent: "selected text",
			wantScope:   ScopeSelectedText,
		},
		{
			name:        "body used when neither inline text nor selection present",
			text:        "",
			ctx:         Context{DocUUID: "c1"},
			wantContent: "container body",
			wantScope:   ScopeContainer,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inv := NewInvocationContext(tc.text, tc.ctx, resolver)
			content, scope, err := inv.Operand("testcmd")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if content != tc.wantContent {
				t.Errorf("content = %q, want %q", content, tc.wantContent)
			}
			if scope != tc.wantScope {
				t.Errorf("scope = %q, want %q", scope, tc.wantScope)
			}
		})
	}
}

func TestInvocationContext_AddressOverOpenContainer(t *testing.T) {
	c1 := "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	c2 := "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a99"
	resolver := &stubNodeResolver{
		nodes: map[string]domain.NodeDescriptor{
			"sieve://" + c1: {
				URI:  "sieve://" + c1,
				ID:   c1,
				Body: "open container body",
			},
			"sieve://" + c2 + "/page-3": {
				URI:  "sieve://" + c2 + "/page-3",
				ID:   "page-3",
				Body: "specific page body",
			},
		},
	}

	ctx := Context{
		DocUUID: c1,
		Address: "sieve://" + c2 + "/page-3",
	}

	inv := NewInvocationContext("", ctx, resolver)
	content, scope, err := inv.Operand("testcmd")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if content != "specific page body" {
		t.Errorf("got content %q, want %q (Address should win over DocUUID)", content, "specific page body")
	}
	if scope != ScopeContainer {
		t.Errorf("got scope %q, want %q", scope, ScopeContainer)
	}
}

func TestInvocationContext_NoTabOpen(t *testing.T) {
	resolver := &stubNodeResolver{}
	ctx := Context{} // no DocUUID, no Address

	inv := NewInvocationContext("", ctx, resolver)
	_, _, err := inv.Operand("stats")
	if err == nil {
		t.Fatal("expected error for no tab open, got nil")
	}
	if !strings.Contains(err.Error(), "/stats: this has nothing to read yet") {
		t.Errorf("got error %q, want refusal saying '/stats: this has nothing to read yet'", err.Error())
	}

	_, promptErr := inv.PromptContent("summary")
	if promptErr == nil {
		t.Fatal("expected error for PromptContent with no tab open, got nil")
	}
	if !strings.Contains(promptErr.Error(), "/summary: this has nothing to read yet") {
		t.Errorf("got prompt error %q, want refusal saying '/summary: this has nothing to read yet'", promptErr.Error())
	}
}

func TestInvocationContext_EmptyBodyRefused(t *testing.T) {
	resolver := &stubNodeResolver{
		nodes: map[string]domain.NodeDescriptor{
			"sieve://c1": {
				URI:  "sieve://c1",
				ID:   "c1",
				Body: "   \n  \t  ",
			},
		},
	}

	ctx := Context{DocUUID: "c1"}
	inv := NewInvocationContext("", ctx, resolver)
	_, _, err := inv.Operand("summary")
	if err == nil {
		t.Fatal("expected error for empty body, got nil")
	}
	if !strings.Contains(err.Error(), "/summary: this has nothing to read yet") {
		t.Errorf("got error %q, want '/summary: this has nothing to read yet'", err.Error())
	}
}

func TestInvocationContext_MalformedAddressDoesNotFallback(t *testing.T) {
	c1 := "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	resolver := &stubNodeResolver{
		nodes: map[string]domain.NodeDescriptor{
			"sieve://" + c1: {
				URI:  "sieve://" + c1,
				ID:   c1,
				Body: "valid open container body",
			},
		},
	}

	ctx := Context{
		DocUUID: c1,
		Address: "invalid-address-scheme://not-an-address",
	}

	inv := NewInvocationContext("", ctx, resolver)
	_, _, err := inv.Operand("stats")
	if err == nil {
		t.Fatal("expected error for malformed address, got nil")
	}
	if !strings.Contains(err.Error(), "invalid address") {
		t.Errorf("expected error mentioning invalid address, got %v", err)
	}

	_, promptErr := inv.PromptContent("summary")
	if promptErr == nil {
		t.Fatal("expected error for malformed address in PromptContent, got nil")
	}
	if !strings.Contains(promptErr.Error(), "invalid address") {
		t.Errorf("expected error mentioning invalid address, got %v", promptErr)
	}
}

func TestInvocationContext_LargeContentReturnedVerbatim(t *testing.T) {
	largeBody := strings.Repeat("x", 300*1024) // 300 KB
	resolver := &stubNodeResolver{
		nodes: map[string]domain.NodeDescriptor{
			"sieve://large": {
				URI:  "sieve://large",
				ID:   "large",
				Body: largeBody,
			},
		},
	}

	inv := NewInvocationContext("", Context{DocUUID: "large"}, resolver)
	content, scope, err := inv.Operand("hash")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if content != largeBody {
		t.Errorf("expected full large content verbatim, got len %d", len(content))
	}
	if scope != ScopeContainer {
		t.Errorf("expected scope %v, got %v", ScopeContainer, scope)
	}

	promptContent, err := inv.PromptContent("summary")
	if err != nil {
		t.Fatalf("unexpected PromptContent error: %v", err)
	}
	if promptContent != largeBody {
		t.Errorf("expected prompt content to carry full large body, got len %d", len(promptContent))
	}
}

func TestInvocationContext_BodyNotResolvedWhenNoCommandAsks(t *testing.T) {
	resolver := &stubNodeResolver{
		nodes: map[string]domain.NodeDescriptor{
			"sieve://c1": {
				URI:  "sieve://c1",
				ID:   "c1",
				Body: "body content",
			},
		},
	}

	// 1. When inline text is provided, Operand should not call resolver
	invWithInline := NewInvocationContext("inline text", Context{DocUUID: "c1"}, resolver)
	content, scope, err := invWithInline.Operand("stats")
	if err != nil || content != "inline text" || scope != ScopeInlineText {
		t.Fatalf("Operand() = (%q, %q, %v)", content, scope, err)
	}
	if resolver.resolveCalls != 0 {
		t.Errorf("resolver called %d times when inline text was present, want 0", resolver.resolveCalls)
	}

	// 2. When selection is provided, Operand should not call resolver
	invWithSel := NewInvocationContext("", Context{DocUUID: "c1", SelectedText: "selected text"}, resolver)
	content, scope, err = invWithSel.Operand("stats")
	if err != nil || content != "selected text" || scope != ScopeSelectedText {
		t.Fatalf("Operand() = (%q, %q, %v)", content, scope, err)
	}
	if resolver.resolveCalls != 0 {
		t.Errorf("resolver called %d times when selection was present, want 0", resolver.resolveCalls)
	}

	// 3. When selection is provided, PromptContent should not call resolver
	invPromptSel := NewInvocationContext("", Context{DocUUID: "c1", SelectedText: "selected text"}, resolver)
	content, err = invPromptSel.PromptContent("summary")
	if err != nil || content != "selected text" {
		t.Fatalf("PromptContent() = (%q, %v)", content, err)
	}
	if resolver.resolveCalls != 0 {
		t.Errorf("resolver called %d times when selection was present, want 0", resolver.resolveCalls)
	}
}
