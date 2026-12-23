package processors

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sieve/ident"
	"sieve/sieve/ai"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/services"
	"strings"
	"testing"
)

// ── InitAttrs ────────────────────────────────────────────────────────────────

func TestCodeBlockProcessor_InitAttrs_zeroState(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	attrs := p.InitAttrs("co-0001", nil)
	if attrs["id"] != "co-0001" {
		t.Errorf("expected id=co-0001, got %v", attrs["id"])
	}
	// Empty source ⇒ no async refine job ⇒ born COMPLETE (mirrors DescribeJob==nil).
	if attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("expected status=COMPLETE for empty source, got %v", attrs["status"])
	}
	if attrs["source"] != "" {
		t.Errorf("expected empty source, got %v", attrs["source"])
	}
	// No source → heuristics return nothing → language empty
	if attrs["language"] != "" {
		t.Errorf("expected empty language with no source, got %v", attrs["language"])
	}
	if attrs["detectionMethod"] != "" {
		t.Errorf("expected empty detectionMethod, got %v", attrs["detectionMethod"])
	}
	if title, present := attrs["title"]; !present || title != "" {
		t.Errorf("expected title=\"\" default, got %v (present=%v)", title, present)
	}
}

func TestCodeBlockProcessor_InitAttrs_heuristicsApplied(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	// InitAttrs must run heuristics synchronously so the user sees a language
	// badge immediately, before RunJob (AI) completes.
	attrs := p.InitAttrs("co-0002", map[string]interface{}{
		"source": "package main\n\nfunc main() {}",
	})
	if attrs["language"] != "go" {
		t.Errorf("expected heuristics to detect 'go', got %v", attrs["language"])
	}
	if attrs["detectionMethod"] != "heuristic" {
		t.Errorf("expected detectionMethod=heuristic, got %v", attrs["detectionMethod"])
	}
	// Status stays PENDING — AI enrichment still runs in RunJob
	if attrs["status"] != string(domain.BlockStatusPending) {
		t.Errorf("expected PENDING (AI enrichment not done yet), got %v", attrs["status"])
	}
}

// A language the block arrives with is kept: Go source carrying "rust" (a copied
// block whose language was picked) is not re-detected as go, and a language
// picked by hand leaves nothing to refine, so the block is born COMPLETE.
func TestCodeBlockProcessor_InitAttrs_suppliedLanguageIsKept(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	attrs := p.InitAttrs("co-0005", map[string]interface{}{
		"source": "package main\n\nfunc main() {}", "language": "rust", "detectionMethod": "manual",
	})
	if attrs["language"] != "rust" || attrs["detectionMethod"] != "manual" {
		t.Errorf("language = %v (%v), want the supplied rust (manual)", attrs["language"], attrs["detectionMethod"])
	}
	if attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("status = %v, want COMPLETE for a hand-picked language", attrs["status"])
	}
}

func TestCodeBlockProcessor_InitAttrs_withOverrides(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	attrs := p.InitAttrs("co-0003", map[string]interface{}{
		"source": "print('hello')",
		"hint":   "python",
	})
	if attrs["source"] != "print('hello')" {
		t.Errorf("expected source from override, got %v", attrs["source"])
	}
	// hint "python" is a known language — heuristics trust it immediately
	if attrs["language"] != "python" {
		t.Errorf("expected language=python from hint, got %v", attrs["language"])
	}
	if attrs["id"] != "co-0003" {
		t.Errorf("expected id=co-0003, got %v", attrs["id"])
	}
	// id must not be overrideable via overrides
	attrs2 := p.InitAttrs("co-0004", map[string]interface{}{"id": "injected"})
	if attrs2["id"] != "co-0004" {
		t.Errorf("id must come from parameter, not overrides; got %v", attrs2["id"])
	}
}

// ── IsSupportedContent + Transform ───────────────────────────────────────────

func TestCodeBlockProcessor_IsBlock_withLanguage(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	if !p.IsSupportedContent([]block.ContentEntry{{MIMEType: "text/plain", Content: "```python\nprint('hello')\nprint('world')\n```"}}).Has(block.ActionPaste) {
		t.Fatal("IsSupportedContent must offer paste for a fenced code block")
	}
}

func TestCodeBlockProcessor_Transform_withLanguage(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	overrides := p.Transform([]block.ContentEntry{{MIMEType: "text/plain", Content: "```python\nprint('hello')\nprint('world')\n```"}}, "", "", block.ActionPaste)
	if overrides == nil {
		t.Fatal("Transform must return non-nil for a fenced code block")
	}
	if overrides["source"] != "print('hello')\nprint('world')" {
		t.Errorf("unexpected source: %v", overrides["source"])
	}
	if overrides["language"] != "python" {
		t.Errorf("expected language=python, got %v", overrides["language"])
	}
	// Transform must NOT set status or id — those belong to InitAttrs
	if _, ok := overrides["status"]; ok {
		t.Error("Transform must not set status")
	}
	if _, ok := overrides["id"]; ok {
		t.Error("Transform must not set id")
	}
}

func TestCodeBlockProcessor_Transform_wideFenceWithNestedFences(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	// A native ````markdown block whose content itself contains a ```http fence.
	// The editor sizes the outer fence to 4 backticks; detection/extraction must
	// recognise it and capture the inner content verbatim (inner fences intact).
	content := "````markdown\n### Get User Profile\n```http\nGET /\n```\n````"
	if !p.IsSupportedContent([]block.ContentEntry{{MIMEType: "text/plain", Content: content}}).Has(block.ActionPaste) {
		t.Fatal("IsSupportedContent must offer paste for a 4-backtick fence")
	}
	overrides := p.Transform([]block.ContentEntry{{MIMEType: "text/plain", Content: content}}, "", "", block.ActionPaste)
	if overrides == nil {
		t.Fatal("Transform must return non-nil for a 4-backtick fence")
	}
	if overrides["language"] != "markdown" {
		t.Errorf("expected language=markdown, got %v", overrides["language"])
	}
	if overrides["source"] != "### Get User Profile\n```http\nGET /\n```" {
		t.Errorf("unexpected source: %q", overrides["source"])
	}
}

// Raw, unfenced source is claimed as code, verbatim, and the block is born with
// the language heuristics identify (E4).
func TestCodeBlockProcessor_IsBlock_unfencedCode(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	cases := []struct{ name, src, wantLang string }{
		{"go", "func main() {\n\tfmt.Println(\"hi\")\n\treturn\n}", "go"},
		{"E4 javascript", "function total(items) {\n  let sum = 0;\n  for (const item of items) {\n    if (item.price === undefined) continue;\n    sum += item.price * item.qty;\n  }\n  const rounded = Math.round(sum * 100) / 100;\n  console.log(rounded);\n  return rounded;\n}", "javascript"},
		{"E4 python", "class Greeter:\n    def __init__(self, name):\n        self.name = name\n\n    def greet(self):\n        return f\"hi {self.name}\"", "python"},
		{"JSDoc typedef", "/**\n * @typedef {Object} User\n * @property {string} id\n * @property {string} name\n */", "javascript"},
		{"YAML indented sequence", "fruits:\n  - apple\n  - banana\n  - cherry", "yaml"},
		{"YAML compose", "services:\n  web:\n    image: nginx\n    ports:\n      - \"80:80\"\n      - \"443:443\"", "yaml"},
		{"YAML flat mapping", "name: sieve\nversion: 1\nauthor: stephen", "yaml"},
		{"plain C-style block comment", "/*\n * Computes the checksum.\n * Returns zero on empty input.\n */", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entries := []block.ContentEntry{{MIMEType: "text/plain", Content: tc.src}}
			if !p.IsSupportedContent(entries).Has(block.ActionPaste) {
				t.Fatal("IsSupportedContent must offer paste for unfenced code that heuristics recognise")
			}
			overrides := p.Transform(entries, "", "", block.ActionPaste)
			if overrides == nil {
				t.Fatal("Transform must return non-nil for unfenced code")
			}
			if overrides["source"] != tc.src {
				t.Errorf("unfenced source must be verbatim, got %q", overrides["source"])
			}
			if lang := p.InitAttrs(ident.New(), overrides)["language"]; lang != tc.wantLang {
				t.Errorf("language = %v, want %s", lang, tc.wantLang)
			}
		})
	}
}

// Smart paste must be MORE certain than language guessing: prose shaped like
// markdown, and anything under the length OnChange needs to guess a language,
// stays prose.
func TestCodeBlockProcessor_IsBlock_unfencedProseIsNotCode(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	cases := []struct{ name, input string }{
		{"plain", "This is a normal paragraph of prose.\nIt spans a couple of lines.\nNothing here resembles source code at all."},
		{"a quote line", "Some thoughts on the plan.\n> the part I disagree with\nAnd my reply to it."},
		{"a bold word", "First line of the notes.\nThis is **important** to remember.\nLast line."},
		{"an arrow", "go here -> there\nthen back -> home\nand rest a while"},
		{"a type-like colon in a sentence", "Questions for the team.\nnote: any ideas are welcome\nThanks all."},
		{"E5 braces wrapping words", "The config uses {name} for the user.\nEach {key} maps to a {value} -> see below.\nThe {docs} page has {more}."},
		{"under the length floor", "x := 1\ny := 2\nz"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if p.IsSupportedContent([]block.ContentEntry{{MIMEType: "text/plain", Content: tc.input}}).Has(block.ActionPaste) {
				t.Errorf("IsSupportedContent must not offer paste for prose: %q", tc.input)
			}
		})
	}
}

func TestCodeBlockProcessor_IsBlock_unfencedMarkdownIsNotCode(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	// Markdown is a detectable "language" (explicit ```markdown fences work), but
	// a smart-paste of raw markdown is document content — code must decline it so
	// it enters the document as markdown, not a code block.
	cases := []struct{ name, input string }{
		{"release notes", "# Release Notes\n\n- fixed the parser\n- improved paste handling\n\nSee [the docs](https://example.com/docs) for **details**."},
		{"prose todo list", "Things to do:\n- buy milk from the shop\n- call Dave about the build"},
		{"capitalised key over indented list", "Groceries:\n  - milk and bread\n  - coffee beans\n  - fresh fruit"},
		{"frontmatter-led markdown", "---\ntitle: Note\ndate: 2026-12-23\n---\n\n# Note\n\n- item one\n- item two"},
		{"note with heading, js fence holding JSDoc, and list", "# Docs\n\n```js\n/**\n * @param {string} name\n */\nfunction greet(name) { return name; }\n```\n\n- keep it short\n- include types"},
		{"note with java fence holding JavaDoc and list without heading", "```java\n/**\n * @param name the user\n */\nString greet(String name) { return name; }\n```\n\n- keep it short\n- include types"},
		{"prose heading over star bullets with JSDoc tags", "Rules for docs:\n* @param comes first\n* @returns comes last"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if p.IsSupportedContent([]block.ContentEntry{{MIMEType: "text/plain", Content: tc.input}}).Has(block.ActionPaste) {
				t.Errorf("IsSupportedContent must not claim unfenced markdown as code: %q", tc.input)
			}
		})
	}
}

func TestCodeBlockProcessor_Transform_untaggedFenceYAML(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	entries := []block.ContentEntry{{MIMEType: "text/plain", Content: "```\nfruits:\n  - apple\n  - banana\n```"}}
	overrides := p.Transform(entries, "", "", block.ActionPaste)
	if overrides == nil {
		t.Fatal("Transform must return non-nil for an untagged YAML fence")
	}
	attrs := p.InitAttrs(ident.New(), overrides)
	if attrs["language"] != "yaml" {
		t.Errorf("language = %v, want yaml", attrs["language"])
	}
	if attrs["detectionMethod"] != "heuristic" {
		t.Errorf("detectionMethod = %v, want heuristic", attrs["detectionMethod"])
	}
}

func TestCodeBlockProcessor_IsBlock_noLanguage(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	if !p.IsSupportedContent([]block.ContentEntry{{MIMEType: "text/plain", Content: "```\nsome code\n```"}}).Has(block.ActionPaste) {
		t.Fatal("IsSupportedContent must offer paste for a fence without language")
	}
}

func TestCodeBlockProcessor_Transform_noLanguage(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	overrides := p.Transform([]block.ContentEntry{{MIMEType: "text/plain", Content: "```\nsome code\n```"}}, "", "", block.ActionPaste)
	if overrides == nil {
		t.Fatal("Transform must return non-nil for a fence without language")
	}
	if overrides["source"] != "some code" {
		t.Errorf("unexpected source: %v", overrides["source"])
	}
	if _, ok := overrides["hint"]; ok {
		t.Errorf("expected no hint when fence has no language")
	}
}

func TestCodeBlockProcessor_IsBlock_noMatch(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	if p.IsSupportedContent([]block.ContentEntry{{MIMEType: "text/plain", Content: "just plain text"}}).Has(block.ActionPaste) {
		t.Fatal("IsSupportedContent must not offer paste for plain text")
	}
	if p.IsSupportedContent([]block.ContentEntry{{MIMEType: "text/plain", Content: "`inline code`"}}).Has(block.ActionPaste) {
		t.Fatal("IsSupportedContent must not offer paste for inline code")
	}
}

func TestCodeBlockProcessor_IsBlock_multiline(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	if !p.IsSupportedContent([]block.ContentEntry{{MIMEType: "text/plain", Content: "```go\npackage main\n\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n```"}}).Has(block.ActionPaste) {
		t.Fatal("IsSupportedContent must offer paste for a multiline fence")
	}
}

func TestCodeBlockProcessor_Transform_multiline(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	overrides := p.Transform([]block.ContentEntry{{MIMEType: "text/plain", Content: "```go\npackage main\n\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n```"}}, "", "", block.ActionPaste)
	if overrides == nil {
		t.Fatal("Transform must return non-nil for a multiline fence")
	}
	if src, _ := overrides["source"].(string); src == "" {
		t.Error("expected non-empty source")
	}
}

func TestCodeBlockProcessor_IsBlock_htmlEntry(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	if p.IsSupportedContent([]block.ContentEntry{{MIMEType: "text/html", Content: "<b>hello</b>"}}).Has(block.ActionPaste) {
		t.Fatal("IsSupportedContent must not offer paste for HTML-only entry with no code content")
	}
}

func TestCodeBlockProcessor_RunJob_ai(t *testing.T) {
	ds, fs := newTestDocumentService(t, newTestRegistry())
	assets := services.NewAssetService(fs, "")
	state, err := services.NewStateService(fs, "", nil, nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	prompts, err := ai.NewPromptService(fs)
	if err != nil {
		t.Fatalf("NewPromptService: %v", err)
	}

	// Write mock CLI script
	tmpDir := t.TempDir()
	cliPath := filepath.Join(tmpDir, "mock_cli.sh")
	err = os.WriteFile(cliPath, []byte("#!/bin/sh\necho \"go\"\n"), 0755)
	if err != nil {
		t.Fatalf("WriteFile mock CLI: %v", err)
	}

	// Set CLI path in settings
	if _, err := state.UpdateSettings(func(settings *domain.Settings) {
		settings.CLI = cliPath
	}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}

	// Write the "refine" prompt content (needed by RefineLanguage)
	_, _ = fs.CreateText(domain.Prompts, "refine.txt", []byte("Refine this: {content}"))

	ai := ai.NewAIService(state, prompts, ds, nil, tmpDir)
	svc := block.BlockServices{
		AI:        ai,
		Documents: ds,
		Assets:    assets,
	}

	p := NewCodeBlockProcessor(svc)
	blk := &domain.SieveBlock{
		ID:   "co-1234",
		Kind: "code",
		Attrs: map[string]interface{}{
			"id":              "co-1234",
			"status":          string(domain.BlockStatusPending),
			"source":          "package main",
			"language":        "",
			"detectionMethod": "",
		},
	}

	ctx := context.Background()
	job := p.DescribeJob(block.JobContext{Ctx: ctx, UUID: "", Block: blk})
	if job.Category != block.CategoryAI {
		t.Fatalf("expected CategoryAI, got %q", job.Category)
	}
	res, werr := job.Job.Run()
	if werr != nil {
		t.Fatalf("Work failed: %v", werr)
	}
	job.Apply(res, blk)

	if blk.Attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("expected status COMPLETE, got %v", blk.Attrs["status"])
	}
	if blk.Attrs["language"] != "go" {
		t.Errorf("expected language refined to 'go', got %v", blk.Attrs["language"])
	}
	if blk.Attrs["detectionMethod"] != string(domain.BlockStatusPending) && blk.Attrs["detectionMethod"] != "ai" {
		t.Errorf("expected detectionMethod refined to 'ai', got %v", blk.Attrs["detectionMethod"])
	}
}

// When the AI declines ("text") but the heuristic already found a confident
// language while the user was typing, RunJob must KEEP the heuristic's language
// rather than overwrite it with the AI's non-answer.
func TestCodeBlockProcessor_RunJob_aiNonAnswerKeepsHeuristic(t *testing.T) {
	ds, fs := newTestDocumentService(t, newTestRegistry())
	assets := services.NewAssetService(fs, "")
	state, err := services.NewStateService(fs, "", nil, nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	prompts, err := ai.NewPromptService(fs)
	if err != nil {
		t.Fatalf("NewPromptService: %v", err)
	}

	// Mock CLI that declines to identify the language.
	tmpDir := t.TempDir()
	cliPath := filepath.Join(tmpDir, "mock_cli.sh")
	if err := os.WriteFile(cliPath, []byte("#!/bin/sh\necho \"text\"\n"), 0755); err != nil {
		t.Fatalf("WriteFile mock CLI: %v", err)
	}

	if _, err := state.UpdateSettings(func(settings *domain.Settings) {
		settings.CLI = cliPath
	}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	_, _ = fs.CreateText(domain.Prompts, "refine.txt", []byte("Refine this: {content}"))

	aiSvc := ai.NewAIService(state, prompts, ds, nil, tmpDir)
	p := NewCodeBlockProcessor(block.BlockServices{AI: aiSvc, Documents: ds, Assets: assets})

	blk := &domain.SieveBlock{
		ID:   "cod-9999",
		Kind: "code",
		Attrs: map[string]interface{}{
			"id":              "cod-9999",
			"status":          string(domain.BlockStatusPending),
			"source":          "def greet(self):\n    return self.name",
			"language":        "python", // confident heuristic, found while typing
			"detectionMethod": "heuristic",
		},
	}

	job := p.DescribeJob(block.JobContext{Ctx: context.Background(), UUID: "", Block: blk})
	res, werr := job.Job.Run()
	if werr != nil {
		t.Fatalf("Work failed: %v", werr)
	}
	job.Apply(res, blk)

	if blk.Attrs["language"] != "python" {
		t.Errorf("AI non-answer clobbered the heuristic: expected python, got %v", blk.Attrs["language"])
	}
	if blk.Attrs["detectionMethod"] != "heuristic" {
		t.Errorf("expected detectionMethod=heuristic (untouched), got %v", blk.Attrs["detectionMethod"])
	}
	if blk.Attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("expected status COMPLETE, got %v", blk.Attrs["status"])
	}
}

func TestCodeBlockProcessor_RunJob_aiFallback(t *testing.T) {
	ds, fs := newTestDocumentService(t, newTestRegistry())
	assets := services.NewAssetService(fs, "")
	state, err := services.NewStateService(fs, "", nil, nil)
	if err != nil {
		t.Fatalf("NewStateService: %v", err)
	}
	prompts, err := ai.NewPromptService(fs)
	if err != nil {
		t.Fatalf("NewPromptService: %v", err)
	}

	// Write mock CLI script that exits with non-zero
	tmpDir := t.TempDir()
	cliPath := filepath.Join(tmpDir, "mock_cli.sh")
	err = os.WriteFile(cliPath, []byte("#!/bin/sh\nexit 1\n"), 0755)
	if err != nil {
		t.Fatalf("WriteFile mock CLI: %v", err)
	}

	if _, err := state.UpdateSettings(func(settings *domain.Settings) {
		settings.CLI = cliPath
	}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}

	ai := ai.NewAIService(state, prompts, ds, nil, tmpDir)
	svc := block.BlockServices{
		AI:        ai,
		Documents: ds,
		Assets:    assets,
	}

	p := NewCodeBlockProcessor(svc)
	blk := &domain.SieveBlock{
		ID:   "co-1234",
		Kind: "code",
		Attrs: map[string]interface{}{
			"id":              "co-1234",
			"status":          string(domain.BlockStatusPending),
			"source":          "package main",
			"language":        "heuristic-detected-lang",
			"detectionMethod": "heuristic",
		},
	}

	ctx := context.Background()
	job := p.DescribeJob(block.JobContext{Ctx: ctx, UUID: "", Block: blk})

	// AI failure must surface from Work as an error so the framework (EditorService
	// finish closure) can set status=ERROR — the error path is no longer the
	// processor's job (Apply is success-only).
	if _, werr := job.Job.Run(); werr == nil {
		t.Fatal("expected Work to return an error when the AI CLI fails")
	}
}

func TestCodeBlockProcessor_RunJob_returnsErrorOnAIFailure(t *testing.T) {
	proc := NewCodeBlockProcessor(block.BlockServices{})
	blk := &domain.SieveBlock{
		ID:   "co-test",
		Kind: "code",
		Attrs: map[string]interface{}{
			"id":     "co-test",
			"source": "fmt.Println(\"hello\")",
			"status": string(domain.BlockStatusPending),
		},
	}
	// nil AI service — the job must return an error rather than silently succeeding.
	job := proc.DescribeJob(block.JobContext{Ctx: context.Background(), UUID: "test-uuid", Block: blk})
	if job == nil || job.Job == nil {
		t.Fatal("expected an AI job for a non-empty source")
	}
	if _, werr := job.Job.Run(); werr == nil {
		t.Error("expected the job to return an error when AI service is unavailable")
	}
}

// ── OnChange ─────────────────────────────────────────────────────────────────

func TestOnChange_alwaysRunsHeuristicsWhenLanguageAlreadySet(t *testing.T) {
	proc := NewCodeBlockProcessor(block.BlockServices{})

	blk := &domain.SieveBlock{
		ID:   "co-0001",
		Kind: "code",
		Attrs: map[string]interface{}{
			"id":       "co-0001",
			"language": "python",
			"status":   string(domain.BlockStatusComplete),
			"source":   strings.Repeat("fmt.Println(\"hello\")\nif err != nil { return err }\n", 5),
		},
	}

	proc.OnChange(blk)

	if blk.Status() == domain.BlockStatusPending {
		t.Error("expected status not to be PENDING: heuristics should identify Go without AI")
	}
	if lang, _ := blk.Attrs["language"].(string); lang != "go" {
		t.Errorf("expected language=go after heuristics, got %q", lang)
	}
}

func TestOnChange_manualLanguageSurvivesHeuristicRedetection(t *testing.T) {
	proc := NewCodeBlockProcessor(block.BlockServices{})

	// The same Go-looking source the test above proves heuristics rewrite —
	// with the language picked by hand, nothing may touch it.
	blk := &domain.SieveBlock{
		ID:   "co-0002",
		Kind: "code",
		Attrs: map[string]interface{}{
			"id":              "co-0002",
			"language":        "python",
			"detectionMethod": "manual",
			"status":          string(domain.BlockStatusComplete),
			"source":          strings.Repeat("fmt.Println(\"hello\")\nif err != nil { return err }\n", 5),
		},
	}

	proc.OnChange(blk)

	if lang, _ := blk.Attrs["language"].(string); lang != "python" {
		t.Errorf("expected manual language=python to survive, got %q", lang)
	}
	if method, _ := blk.Attrs["detectionMethod"].(string); method != "manual" {
		t.Errorf("expected detectionMethod=manual to survive, got %q", method)
	}
}

func TestOnChange_manualPlainDoesNotDispatchDetection(t *testing.T) {
	proc := NewCodeBlockProcessor(block.BlockServices{})

	// "Plain" by hand is an empty language with a manual method: the empty
	// language must not re-enter the detection pipeline as a PENDING dispatch.
	blk := &domain.SieveBlock{
		ID:   "co-0003",
		Kind: "code",
		Attrs: map[string]interface{}{
			"id":              "co-0003",
			"language":        "",
			"detectionMethod": "manual",
			"status":          string(domain.BlockStatusComplete),
			"source":          "some short opaque text that heuristics cannot place",
		},
	}

	proc.OnChange(blk)

	if status := blk.Status(); status != domain.BlockStatusComplete {
		t.Errorf("expected status to stay COMPLETE for a manual Plain, got %q", status)
	}
	if lang, _ := blk.Attrs["language"].(string); lang != "" {
		t.Errorf("expected manual Plain to keep an empty language, got %q", lang)
	}
}

// An AI-authored language must survive a later source update even when the
// heuristic disagrees. The AI refine step exists precisely because the heuristic
// is unreliable (it reads a Java `package` line as Go). When the AI corrects the
// language to java/ai, a spurious source `block-update` (fired by the syntax-
// highlight re-render) must NOT let OnChange revert it to the heuristic's go.
func TestOnChange_doesNotClobberAIAuthoredLanguage(t *testing.T) {
	proc := NewCodeBlockProcessor(block.BlockServices{})

	// Java source the Go heuristic mis-detects as "go" (the `package` line).
	java := "package com.example.demo;\n\nimport java.util.List;\n\npublic class Greeter {\n\tprivate final String name;\n}"
	blk := &domain.SieveBlock{
		ID:   "cod-0007",
		Kind: "code",
		Attrs: map[string]interface{}{
			"id":              "cod-0007",
			"language":        "java",
			"detectionMethod": "ai",
			"status":          string(domain.BlockStatusComplete),
			"source":          java,
		},
	}

	proc.OnChange(blk)

	if lang, _ := blk.Attrs["language"].(string); lang != "java" {
		t.Errorf("AI-authored language clobbered by heuristic: expected java, got %q", lang)
	}
	if method, _ := blk.Attrs["detectionMethod"].(string); method != "ai" {
		t.Errorf("detectionMethod clobbered: expected ai, got %q", method)
	}
}

// A NON-ANSWER AI verdict ("text") is not sticky: when the user adds content and
// the heuristic now finds a real language, OnChange must take it. This is the
// mirror of the clobber guard — the guard protects a CONFIDENT AI language only.
func TestOnChange_replacesNonAnswerAIWithConfidentHeuristic(t *testing.T) {
	proc := NewCodeBlockProcessor(block.BlockServices{})

	blk := &domain.SieveBlock{
		ID:   "cod-0008",
		Kind: "code",
		Attrs: map[string]interface{}{
			"id":              "cod-0008",
			"language":        "text", // AI previously declined to identify
			"detectionMethod": "ai",
			"status":          string(domain.BlockStatusComplete),
			// user has now pasted enough Go for the heuristic to be confident
			"source": strings.Repeat("fmt.Println(\"hello\")\nif err != nil { return err }\n", 5),
		},
	}

	proc.OnChange(blk)

	if lang, _ := blk.Attrs["language"].(string); lang != "go" {
		t.Errorf("non-answer AI verdict should yield to a confident heuristic: expected go, got %q", lang)
	}
	if method, _ := blk.Attrs["detectionMethod"].(string); method != "heuristic" {
		t.Errorf("expected detectionMethod=heuristic, got %q", method)
	}
}

func TestOnChange_doesNotScheduleAIWhenLanguageSetAndHeuristicsBlind(t *testing.T) {
	proc := NewCodeBlockProcessor(block.BlockServices{})

	blk := &domain.SieveBlock{
		ID:   "co-0002",
		Kind: "code",
		Attrs: map[string]interface{}{
			"id":       "co-0002",
			"language": "rust",
			"status":   string(domain.BlockStatusComplete),
			"source":   "x = 1\ny = 2\nz = x + y",
		},
	}

	proc.OnChange(blk)

	if blk.Status() == domain.BlockStatusPending {
		t.Error("expected status not to be PENDING: AI result should be trusted when heuristics are silent")
	}
	if lang, _ := blk.Attrs["language"].(string); lang != "rust" {
		t.Errorf("expected language=rust (untouched), got %q", lang)
	}
}

func TestOnChange_schedulesAIWhenNoLanguageAndHeuristicsBlind(t *testing.T) {
	proc := NewCodeBlockProcessor(block.BlockServices{})

	blk := &domain.SieveBlock{
		ID:   "co-0003",
		Kind: "code",
		Attrs: map[string]interface{}{
			"id":       "co-0003",
			"language": "unknown",
			"status":   string(domain.BlockStatusComplete),
			"source":   strings.Repeat("x = 1\ny = 2\n", 10),
		},
	}

	proc.OnChange(blk)

	if status := blk.Status(); status != domain.BlockStatusPending {
		t.Errorf("expected status to transition to PENDING, got %q", status)
	}
}

func TestOnChange_markdownHeuristicSchedulesAIRefineOnce(t *testing.T) {
	proc := NewCodeBlockProcessor(block.BlockServices{})
	mdSource := "- first item in a manual code block\n- second item in a manual code block"

	blk := &domain.SieveBlock{
		ID:   "co-md-1",
		Kind: "code",
		Attrs: map[string]interface{}{
			"id":              "co-md-1",
			"language":        "",
			"detectionMethod": "",
			"status":          string(domain.BlockStatusComplete),
			"source":          mdSource,
		},
	}

	proc.OnChange(blk)

	if lang, _ := blk.Attrs["language"].(string); lang != "markdown" {
		t.Errorf("expected language=markdown, got %q", lang)
	}
	if method, _ := blk.Attrs["detectionMethod"].(string); method != "heuristic" {
		t.Errorf("expected detectionMethod=heuristic, got %q", method)
	}
	if status := blk.Status(); status != domain.BlockStatusPending {
		t.Errorf("expected status=PENDING so AI refines low-confidence markdown verdict, got %q", status)
	}

	// Simulate AI completing without changing the language; a subsequent OnChange
	// with language already "markdown" must not re-schedule PENDING.
	blk.Attrs["status"] = string(domain.BlockStatusComplete)
	proc.OnChange(blk)
	if status := blk.Status(); status != domain.BlockStatusComplete {
		t.Errorf("expected status to stay COMPLETE on repeat OnChange, got %q", status)
	}
}

func TestOnChange_markdownHeuristicDoesNotOverwriteAIVerdict(t *testing.T) {
	proc := NewCodeBlockProcessor(block.BlockServices{})
	mdSource := "- first item in a manual code block\n- second item in a manual code block"

	for _, aiLang := range []string{"text", "markdown"} {
		t.Run("ai_"+aiLang, func(t *testing.T) {
			blk := &domain.SieveBlock{
				ID:   "co-md-ai",
				Kind: "code",
				Attrs: map[string]interface{}{
					"id":              "co-md-ai",
					"language":        aiLang,
					"detectionMethod": "ai",
					"status":          string(domain.BlockStatusComplete),
					"source":          mdSource,
				},
			}

			proc.OnChange(blk)

			if lang, _ := blk.Attrs["language"].(string); lang != aiLang {
				t.Errorf("low-confidence markdown overwrote AI verdict %q with %q", aiLang, lang)
			}
			if method, _ := blk.Attrs["detectionMethod"].(string); method != "ai" {
				t.Errorf("detectionMethod = %q, want ai", method)
			}
			if status := blk.Status(); status != domain.BlockStatusComplete {
				t.Errorf("status = %q, want COMPLETE (must not loop after AI verdict)", status)
			}
		})
	}
}

func TestCodeBlockProcessor_RawContent_returnsSource(t *testing.T) {
	var p CodeBlockProcessor
	blk := domain.NewSieveBlock("code", "co-1", map[string]interface{}{"source": "x = 1\ny = 2"})
	if got := p.RawContent(blk); got != "x = 1\ny = 2" {
		t.Errorf("RawContent = %q, want the source verbatim", got)
	}
	empty := domain.NewSieveBlock("code", "co-2", map[string]interface{}{})
	if got := p.RawContent(empty); got != "" {
		t.Errorf("RawContent of source-less block = %q, want empty", got)
	}
}

// What a code block projects into the text substrate. Its source is CODE — a
// spell checker reads prose and nothing else, which is how an identifier
// escapes a dictionary it was never in — and a filename it carries is a
// label. The locator is minted (mintLocator), not the bare slot name — see
// TestCodeBlockProcessor_NormalisedTextLocatorIsMintedNotBare — so this table
// asserts Text and Class only.
func TestCodeBlockProcessor_NormalisedText(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	const source = "func recieve() { retrn nil }"

	cases := []struct {
		name  string
		attrs map[string]interface{}
		want  []domain.TextSegment
	}{
		{
			name:  "the source alone",
			attrs: map[string]interface{}{"source": source, "language": "go"},
			want:  []domain.TextSegment{{Text: source, Class: domain.TextClassCode}},
		},
		{
			name:  "a filename is not text: no renderer shows it",
			attrs: map[string]interface{}{"source": source, "filename": "reciever.go"},
			want:  []domain.TextSegment{{Text: source, Class: domain.TextClassCode}},
		},
		{
			name:  "a sourceless block still bears its one segment",
			attrs: map[string]interface{}{},
			want:  []domain.TextSegment{{Text: "", Class: domain.TextClassCode}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			blk := domain.SieveBlock{Kind: "code", Attrs: tc.attrs}
			got := p.NormalisedText(&blk)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d segments, want %d: %#v", len(got), len(tc.want), got)
			}
			for i := range got {
				if got[i].Text != tc.want[i].Text || got[i].Class != tc.want[i].Class {
					t.Errorf("segment %d = %#v, want text %q class %q", i, got[i], tc.want[i].Text, tc.want[i].Class)
				}
				if got[i].Locator == "" {
					t.Errorf("segment %d has no locator", i)
				}
			}
		})
	}
}

// The locator is minted from the slot AND the bytes read out of it, exactly
// as prose's is (prose_processor_test.go's
// TestProseProcessor_NormalisedTextBearsOneSegmentOfProsesOwnReading): it is
// never the bare slot name, and different content mints a different one.
func TestCodeBlockProcessor_NormalisedTextLocatorIsMintedNotBare(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	blk := domain.SieveBlock{Kind: "code", Attrs: map[string]interface{}{"source": "a"}}
	segs := p.NormalisedText(&blk)
	if segs[0].Locator == CodeSourceLocator {
		t.Errorf("locator must not be the bare slot name: %q", segs[0].Locator)
	}
	other := domain.SieveBlock{Kind: "code", Attrs: map[string]interface{}{"source": "b"}}
	if p.NormalisedText(&other)[0].Locator == segs[0].Locator {
		t.Error("different source content minted the same locator")
	}
}

// codeBlockFrom builds a code block over its source and, when non-empty, a
// filename, which UpdateText never writes.
func codeBlockFrom(source, filename string) domain.SieveBlock {
	attrs := map[string]interface{}{"source": source}
	if filename != "" {
		attrs["filename"] = filename
	}
	return domain.SieveBlock{Kind: "code", ID: "co-1", Attrs: attrs}
}

// codeAnchoredEdit mints an anchor the way the substrate does — read slot's
// current text, mint its locator, name a quote at an occurrence in that
// reading.
func codeAnchoredEdit(t *testing.T, source, filename, slot, quote string, occurrence int, grain domain.TextGrain, replacement string) domain.TextEdit {
	t.Helper()
	p := NewCodeBlockProcessor(block.BlockServices{})
	text := source
	if slot != CodeSourceLocator {
		text = filename
	}
	return domain.TextEdit{
		BlockID: "co-1", Locator: p.mintLocator(slot, text), Quote: quote, Occurrence: occurrence,
		Grain: grain, Replacement: replacement,
	}
}

// codeSpend applies edits to a fresh block built from source/filename and
// reports what the block now holds.
func codeSpend(t *testing.T, source, filename string, edits ...domain.TextEdit) (domain.SieveBlock, error) {
	t.Helper()
	p := NewCodeBlockProcessor(block.BlockServices{})
	blk := codeBlockFrom(source, filename)
	err := p.UpdateText(&blk, edits)
	return blk, err
}

// Code has no parse, so a resolved run addresses the stored slot bytes
// directly — a splice, not a map back through markup. Both grains land on
// those same bytes.
func TestCodeBlockProcessor_UpdateTextSplicesTheNamedSlot(t *testing.T) {
	cases := []struct {
		name             string
		slot             string
		source, filename string
		quote            string
		occurrence       int
		grain            domain.TextGrain
		replacement      string
		wantSource       string
	}{
		{
			name: "word grain replaces a whole word run in source",
			slot: CodeSourceLocator, source: "func recieve() {}",
			quote: "recieve", occurrence: 0, grain: domain.GrainWord, replacement: "receive",
			wantSource: "func receive() {}",
		},
		{
			name: "literal grain replaces a non-word-aligned run",
			slot: CodeSourceLocator, source: "aaaa",
			quote: "aa", occurrence: 1, grain: domain.GrainLiteral, replacement: "B",
			wantSource: "aaB",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			edit := codeAnchoredEdit(t, tc.source, tc.filename, tc.slot, tc.quote, tc.occurrence, tc.grain, tc.replacement)
			got, err := codeSpend(t, tc.source, tc.filename, edit)
			if err != nil {
				t.Fatalf("UpdateText: %v", err)
			}
			if s, _ := got.Attrs["source"].(string); s != tc.wantSource {
				t.Errorf("source = %q, want %q", s, tc.wantSource)
			}
		})
	}
}

// A batch is resolved against every named slot's CURRENT text and only then
// spliced, back to front within a slot — so two edits made at the same
// moment both land where they were read, and one edit's failure leaves every
// slot (not just its own) untouched.
func TestCodeBlockProcessor_UpdateTextBatchIsAllOrNothingAndBackToFront(t *testing.T) {
	const source = "teh cat sat on teh mat"
	first := codeAnchoredEdit(t, source, "", CodeSourceLocator, "teh", 0, domain.GrainWord, "the")
	second := codeAnchoredEdit(t, source, "", CodeSourceLocator, "teh", 1, domain.GrainWord, "THE")

	got, err := codeSpend(t, source, "", first, second)
	if err != nil {
		t.Fatalf("UpdateText: %v", err)
	}
	if want := "the cat sat on THE mat"; got.Attrs["source"] != want {
		t.Errorf("source = %q, want %q", got.Attrs["source"], want)
	}

	stale := codeAnchoredEdit(t, source, "", CodeSourceLocator, "wolrd", 0, domain.GrainWord, "world")
	got2, err := codeSpend(t, source, "", first, stale)
	if !errors.Is(err, block.ErrTextStale) {
		t.Fatalf("err = %v, want ErrTextStale", err)
	}
	if s, _ := got2.Attrs["source"].(string); s != source {
		t.Errorf("a failed batch must leave source untouched: %q", s)
	}

	// A filename is no slot: an edit addressed to it is malformed, and the
	// batch it rides in writes nothing, the filename included.
	const filename = "reciever.go"
	sourceEdit := codeAnchoredEdit(t, source, filename, CodeSourceLocator, "teh", 0, domain.GrainWord, "the")
	toFilename := codeAnchoredEdit(t, source, filename, "filename", "reciever", 0, domain.GrainWord, "receiver")
	got3, err := codeSpend(t, source, filename, sourceEdit, toFilename)
	if !errors.Is(err, block.ErrTextMalformed) {
		t.Fatalf("err = %v, want ErrTextMalformed", err)
	}
	if s, _ := got3.Attrs["source"].(string); s != source {
		t.Errorf("a refused batch must leave source untouched: %q", s)
	}
	if f, _ := got3.Attrs["filename"].(string); f != filename {
		t.Errorf("a refused batch must leave filename untouched: %q", f)
	}
}

// What UpdateText refuses as STALE (the payload moved on) versus MALFORMED
// (no text could ever make the request resolve) — mirroring
// prose_reading_test.go's TestProseReading_AChangedPayloadStalesEveryAnchorIntoIt
// and TestProseReading_MalformedSpends for code's slotted, parse-free shape.
func TestCodeBlockProcessor_UpdateTextStaleAndMalformed(t *testing.T) {
	const source = "teh cat"
	edit := codeAnchoredEdit(t, source, "", CodeSourceLocator, "teh", 0, domain.GrainWord, "the")

	t.Run("the payload moved on since the anchor was read", func(t *testing.T) {
		const changed = "the cat, already fixed"
		got, err := codeSpend(t, changed, "", edit)
		if !errors.Is(err, block.ErrTextStale) {
			t.Errorf("err = %v, want ErrTextStale", err)
		}
		if s, _ := got.Attrs["source"].(string); s != changed {
			t.Errorf("content changed: %q", s)
		}
	})

	cases := []struct {
		name string
		edit domain.TextEdit
	}{
		{
			name: "a locator naming only the slot",
			edit: domain.TextEdit{Locator: CodeSourceLocator, Quote: "teh", Grain: domain.GrainWord, Replacement: "the"},
		},
		{
			name: "no locator at all",
			edit: domain.TextEdit{Quote: "teh", Grain: domain.GrainWord, Replacement: "the"},
		},
		{
			name: "a locator naming a slot code does not bear",
			edit: domain.TextEdit{Locator: `{"slot":"nonsense","hash":"abc"}`, Quote: "teh", Grain: domain.GrainWord, Replacement: "the"},
		},
		{
			name: "code's own locator, but the anchor declares no grain",
			edit: domain.TextEdit{Locator: edit.Locator, Quote: "teh", Replacement: "the"},
		},
		{
			name: "code's own locator, but a grain nothing counts in",
			edit: domain.TextEdit{Locator: edit.Locator, Quote: "teh", Grain: "sentence", Replacement: "the"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := codeSpend(t, source, "", tc.edit)
			if !errors.Is(err, block.ErrTextMalformed) {
				t.Errorf("err = %v, want ErrTextMalformed", err)
			}
			if errors.Is(err, block.ErrTextStale) {
				t.Error("a malformed request reported as stale")
			}
			if s, _ := got.Attrs["source"].(string); s != source {
				t.Errorf("content changed: %q", s)
			}
		})
	}
}

// A block with nothing to write to, and a batch with nothing to write.
func TestCodeBlockProcessor_UpdateTextNoBlockIsMalformedAndAnEmptyBatchIsANoOp(t *testing.T) {
	p := NewCodeBlockProcessor(block.BlockServices{})
	if err := p.UpdateText(nil, []domain.TextEdit{{Grain: domain.GrainWord}}); !errors.Is(err, block.ErrTextMalformed) {
		t.Errorf("err = %v, want ErrTextMalformed", err)
	}
	blk := codeBlockFrom("untouched", "")
	if err := p.UpdateText(&blk, nil); err != nil {
		t.Errorf("an empty batch: %v", err)
	}
	if s, _ := blk.Attrs["source"].(string); s != "untouched" {
		t.Errorf("empty batch changed content: %q", s)
	}
}
