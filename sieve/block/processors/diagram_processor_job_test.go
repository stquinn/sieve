package processors

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"testing"
	"time"

	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/store"
)

// ── Fakes ───────────────────────────────────────────────────────────────────

type fakeState struct {
	settings domain.Settings
	theme    domain.ThemeVars
}

func (f fakeState) LoadSettings() domain.Settings     { return f.settings }
func (f fakeState) ActiveThemeVars() domain.ThemeVars { return f.theme }

type fakePlantuml struct {
	svg        []byte
	err        error
	calls      int
	lastSource string
}

func (f *fakePlantuml) Render(source string) ([]byte, error) {
	f.calls++
	f.lastSource = source
	if f.err != nil {
		return nil, f.err
	}
	return f.svg, nil
}

// recordingAssets records Save calls so a test can prove the asset write happens
// (in Work) before the COMPLETE flip (in Apply). Returns a stub asset keyed by
// the assetID it was given.
type recordingAssets struct {
	saves    int
	lastData []byte
	lastID   string
}

func (r *recordingAssets) Save(_, assetID string, data []byte) (*domain.ImageAsset, error) {
	r.saves++
	r.lastData = data
	r.lastID = assetID
	return &domain.ImageAsset{S: fakeAssetStorable{ref: assetID}}, nil
}

func (r *recordingAssets) Mint(owner, name string, data []byte) (string, error) {
	a, err := r.Save(owner, name, data)
	return a.Storable().Key(), err
}

func (r *recordingAssets) OwnedKeys(string) ([]string, error) { return nil, nil }

func (r *recordingAssets) Delete(string, string) error { return nil }

func (r *recordingAssets) PageAssetAddress(string, string) string { return "" }

// ServeAssetData satisfies the read half of AssetsPort. The diagram job only ever
// writes, so a read here means the job did something it should not.
func (r *recordingAssets) ServeAssetData(docUUID, filename string) ([]byte, error) {
	return nil, fmt.Errorf("recordingAssets: unexpected read of %s/%s", docUUID, filename)
}

type fakeAssetStorable struct{ ref string }

func (f fakeAssetStorable) Key() string                  { return f.ref }
func (f fakeAssetStorable) Category() store.Category     { return store.Category{} }
func (f fakeAssetStorable) Body() []byte                 { return nil }
func (f fakeAssetStorable) ExternalRef() string          { return f.ref }
func (f fakeAssetStorable) Root() string                 { return path.Dir(f.ref) }
func (f fakeAssetStorable) Versions() []store.VersionRef { return nil }
func (f fakeAssetStorable) IsModified() bool             { return false }
func (f fakeAssetStorable) Encoding() store.Encoding     { return store.Raw }
func (f fakeAssetStorable) BlkID() string                { return f.ref }
func (f fakeAssetStorable) Size() int64                  { return 0 }

// darkState/lightState build a processor whose backend theme is dark/light.
func darkState() fakeState {
	return fakeState{settings: domain.DefaultSettings(), theme: domain.ThemeVars{"bg": "#1a1b26"}}
}
func lightState() fakeState {
	return fakeState{settings: domain.DefaultSettings(), theme: domain.ThemeVars{"bg": "#ffffff"}}
}

func plantumlBlock(source, mode, renderedHash string) *domain.SieveBlock {
	return &domain.SieveBlock{
		ID:   "di-0001",
		Kind: "diagram",
		Attrs: map[string]interface{}{
			"diagramType":  "plantuml",
			"source":       source,
			"mode":         mode,
			"status":       string(domain.BlockStatusPending),
			"renderedHash": renderedHash,
		},
	}
}

// describeDocUUID is the document every describe()d job renders into.
const describeDocUUID = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a00"

func describe(p *DiagramProcessor, blk *domain.SieveBlock) *block.ProcessorJob {
	return p.DescribeJob(block.JobContext{Ctx: context.Background(), UUID: describeDocUUID, Block: blk})
}

// ── Theme preamble (PlantUML <style> block) ─────────────────────────────────

// fullDarkThemeVars/fullLightThemeVars carry all 11 keys themePreamble reads
// (mirrors Tokyo Night for the dark case; a synthetic light palette for the
// light case — no shipped theme is light, see themes/*.json), so the golden
// tests below pin real values rather than the fallback constants.
func fullDarkThemeVars() domain.ThemeVars {
	return domain.ThemeVars{
		"bg":            "#1a1b26",
		"bgAlt":         "#1e2030",
		"text":          "#c0caf5",
		"textDim":       "#a9b1d6",
		"monoFont":      `"JetBrains Mono", "Fira Code", monospace`,
		"accentPrimary": "#7aa2f7",
		"accentCyan":    "#7dcfff",
		"accentGreen":   "#9ece6a",
		"accentYellow":  "#e0af68",
		"accentRed":     "#f7768e",
		"accentPurple":  "#bb9af7",
	}
}

func fullLightThemeVars() domain.ThemeVars {
	return domain.ThemeVars{
		"bg":            "#ffffff",
		"bgAlt":         "#f0f0f2",
		"text":          "#1a1b26",
		"textDim":       "#4c566a",
		"monoFont":      `"JetBrains Mono", "Fira Code", monospace`,
		"accentPrimary": "#2563eb",
		"accentCyan":    "#0891b2",
		"accentGreen":   "#16a34a",
		"accentYellow":  "#ca8a04",
		"accentRed":     "#dc2626",
		"accentPurple":  "#7c3aed",
	}
}

type wantPalette struct {
	bg, bgAlt, text, textDim, mono                                                string
	accentPrimary, accentCyan, accentGreen, accentYellow, accentRed, accentPurple string
}

// assertPreambleInvariants verifies the emitted <style> block without
// duplicating the 119-line template: no unreplaced placeholders, load-bearing
// ordering invariants (document vs root, arrow after element, title borderless,
// group transparent + dashed), and all 11 resolved palette tokens present in
// their expected rules.
func assertPreambleInvariants(t *testing.T, got string, p wantPalette) {
	t.Helper()
	if !strings.HasPrefix(got, "<style>\n") || !strings.HasSuffix(got, "\n</style>") {
		t.Fatalf("preamble must be wrapped in <style>...</style>, got:\n%s", got)
	}
	for _, placeholder := range []string{
		"<bg>", "<bgAlt>", "<text>", "<textDim>", "<mono>",
		"<accentPrimary>", "<accentCyan>", "<accentGreen>", "<accentYellow>", "<accentRed>", "<accentPurple>",
	} {
		if strings.Contains(got, placeholder) {
			t.Errorf("unreplaced placeholder %s in preamble", placeholder)
		}
	}

	// Ordering and structural invariants.
	if !strings.Contains(got, "document {\n  BackgroundColor transparent\n}") {
		t.Error("document block must set BackgroundColor transparent")
	}
	rootIdx := strings.Index(got, "root {")
	if rootIdx < 0 {
		t.Error("preamble missing root block")
	} else if rootEnd := strings.Index(got[rootIdx:], "}"); rootEnd < 0 || strings.Contains(got[rootIdx:rootIdx+rootEnd], "BackgroundColor transparent") {
		t.Error("root block must not set BackgroundColor transparent (clears entity fills)")
	}
	elemIdx := strings.Index(got, "\nelement {")
	arrowIdx := strings.Index(got, "\narrow {")
	if elemIdx < 0 || arrowIdx < 0 || arrowIdx < elemIdx {
		t.Errorf("arrow must appear after element (element=%d, arrow=%d)", elemIdx, arrowIdx)
	}
	titleIdx := strings.Index(got, "title, header, footer, caption {")
	if titleIdx < 0 {
		t.Error("preamble missing title, header, footer, caption block")
	} else if titleEnd := strings.Index(got[titleIdx:], "}"); titleEnd < 0 || !strings.Contains(got[titleIdx:titleIdx+titleEnd], "LineColor transparent") {
		t.Error("title, header, footer, caption must set LineColor transparent")
	}
	groupIdx := strings.Index(got, "\ngroup {")
	if groupIdx < 0 {
		t.Error("preamble missing group block")
	} else if groupEnd := strings.Index(got[groupIdx:], "}"); groupEnd < 0 ||
		!strings.Contains(got[groupIdx:groupIdx+groupEnd], "BackgroundColor transparent") ||
		!strings.Contains(got[groupIdx:groupIdx+groupEnd], "LineStyle 4") {
		t.Error("group must set BackgroundColor transparent and LineStyle 4")
	}

	// All 11 resolved tokens wired into their rules.
	wantSnippets := []string{
		`FontName "` + p.mono + `"`,
		"FontColor " + p.text,
		"LineColor " + p.textDim,
		"HyperLinkColor " + p.accentCyan,
		"BackgroundColor " + p.bgAlt,
		"LineColor " + p.accentPrimary,
		"LineColor " + p.accentYellow,
		"start { BackgroundColor " + p.accentGreen + "; LineColor " + p.accentGreen + " }",
		"stop { BackgroundColor " + p.accentRed + "; LineColor " + p.accentRed + " }",
		":depth(0) { LineColor " + p.accentPurple + " }",
		"closed { BackgroundColor " + p.bg + "; LineColor " + p.textDim + " }",
	}
	for _, s := range wantSnippets {
		if !strings.Contains(got, s) {
			t.Errorf("preamble missing expected rule fragment %q", s)
		}
	}
}

// TestDiagramProcessor_effectiveSource_themePreamble pins the <style> preamble
// invariants and token resolution across dark, light, empty, and partial-light
// themes.
func TestDiagramProcessor_effectiveSource_themePreamble(t *testing.T) {
	darkDefaults := wantPalette{
		bg: "#1a1b26", bgAlt: "#1e2030", text: "#c0caf5", textDim: "#a9b1d6", mono: "monospace",
		accentPrimary: "#7aa2f7", accentCyan: "#7dcfff", accentGreen: "#9ece6a",
		accentYellow: "#e0af68", accentRed: "#f7768e", accentPurple: "#bb9af7",
	}
	lightDefaults := wantPalette{
		bg: "#ffffff", bgAlt: "#f0f0f2", text: "#1a1b26", textDim: "#4c566a", mono: "monospace",
		accentPrimary: "#2563eb", accentCyan: "#0891b2", accentGreen: "#16a34a",
		accentYellow: "#ca8a04", accentRed: "#dc2626", accentPurple: "#7c3aed",
	}

	fullDark := darkDefaults
	fullDark.mono = "JetBrains Mono"
	fullLight := lightDefaults
	fullLight.mono = "JetBrains Mono"

	partialLight := lightDefaults
	partialLight.bg = "#fafafa"
	partialLight.text = "#111111"

	cases := []struct {
		name   string
		vars   domain.ThemeVars
		source string
		want   wantPalette
	}{
		{
			name:   "dark theme vars",
			vars:   fullDarkThemeVars(),
			source: "A -> B",
			want:   fullDark,
		},
		{
			name:   "light theme vars",
			vars:   fullLightThemeVars(),
			source: "A -> B",
			want:   fullLight,
		},
		{
			name:   "missing vars fall back to dark constants",
			vars:   domain.ThemeVars{},
			source: "X",
			want:   darkDefaults,
		},
		{
			name:   "partial light theme falls back to light constants",
			vars:   domain.ThemeVars{"bg": "#fafafa", "text": "#111111"},
			source: "X",
			want:   partialLight,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := NewDiagramProcessor(block.BlockServices{State: fakeState{theme: c.vars}})
			got := p.effectiveSource(c.source)
			suffix := "\n" + c.source
			if !strings.HasSuffix(got, suffix) {
				t.Fatalf("effective source must end with %q, got %q", suffix, got)
			}
			assertPreambleInvariants(t, strings.TrimSuffix(got, suffix), c.want)
		})
	}

	t.Run("embedded style stays byte-identical to transcribed golden hash", func(t *testing.T) {
		p := NewDiagramProcessor(block.BlockServices{State: fakeState{theme: domain.ThemeVars{}}})
		const wantHash = "7eba0aef4ff515fb06a701f088dfd59fadb3a81568dd1da1a8eecc4ea964dc09"
		if got := p.renderHash(p.effectiveSource("Alice -> Bob: hi")); got != wantHash {
			t.Errorf("effectiveSource hash drifted: got %s, want %s", got, wantHash)
		}
	})
}

func TestDiagramProcessor_effectiveSource_injectionPlacement(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{State: fakeState{theme: fullDarkThemeVars()}})
	pre := p.themePreamble()

	cases := []struct {
		name   string
		source string
		want   string
	}{
		{
			name:   "bare UML prepends preamble",
			source: "rectangle Outer {\n  component Inner\n}",
			want:   pre + "\nrectangle Outer {\n  component Inner\n}",
		},
		{
			name:   "@startuml injects after @startuml line",
			source: "@startuml\nA -> B\n@enduml",
			want:   "@startuml\n" + pre + "\nA -> B\n@enduml",
		},
		{
			name:   "@startuml with diagram name",
			source: "@startuml my_diagram\nA -> B\n@enduml",
			want:   "@startuml my_diagram\n" + pre + "\nA -> B\n@enduml",
		},
		{
			name:   "leading blank lines and comments before @startmindmap",
			source: "\n' header comment\n  ' indented comment\n@startmindmap\n* Root\n@endmindmap",
			want:   "\n' header comment\n  ' indented comment\n@startmindmap\n" + pre + "\n* Root\n@endmindmap",
		},
		{
			name:   "leading multiline block comment before @startmindmap",
			source: "/'\nheader\nblock comment\n'/\n@startmindmap\n* Root\n@endmindmap",
			want:   "/'\nheader\nblock comment\n'/\n@startmindmap\n" + pre + "\n* Root\n@endmindmap",
		},
		{
			name:   "leading inline block comment on @startmindmap line",
			source: "/' header '/ @startmindmap\n* Root\n@endmindmap",
			want:   "/' header '/ @startmindmap\n" + pre + "\n* Root\n@endmindmap",
		},
		{
			name:   "CRLF line endings preserved",
			source: "@startuml\r\nA -> B\r\n@enduml",
			want:   "@startuml\r\n" + pre + "\r\nA -> B\r\n@enduml",
		},
		{
			name:   "case-insensitive @STARTUML",
			source: "@STARTUML\nA -> B\n@ENDUML",
			want:   "@STARTUML\n" + pre + "\nA -> B\n@ENDUML",
		},
		{
			name:   "@startuml with no trailing newline",
			source: "@startuml",
			want:   "@startuml\n" + pre,
		},
	}

	for _, tag := range []string{"uml", "mindmap", "wbs", "gantt", "json", "yaml", "nwdiag", "chen", "ebnf", "regex"} {
		cases = append(cases, struct {
			name   string
			source string
			want   string
		}{
			name:   "allowlisted @start" + tag,
			source: "@start" + tag + "\nbody\n@end" + tag,
			want:   "@start" + tag + "\n" + pre + "\nbody\n@end" + tag,
		})
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := p.effectiveSource(c.source); got != c.want {
				t.Errorf("effectiveSource:\n got %q\nwant %q", got, c.want)
			}
		})
	}
}

func TestDiagramProcessor_effectiveSource_passthroughNonAllowlistedTags(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{State: fakeState{theme: fullDarkThemeVars()}})
	for _, tag := range []string{"salt", "ditaa", "dot", "math", "latex", "chronology", "board"} {
		t.Run("@start"+tag, func(t *testing.T) {
			src := "@start" + tag + "\nbody\n@end" + tag
			if got := p.effectiveSource(src); got != src {
				t.Errorf("@start%s must pass through untouched:\n got %q\nwant %q", tag, got, src)
			}
		})
	}
	for _, tc := range []struct {
		name, src string
	}{
		{"leading block comment before @startsalt", "/'\nwireframe\n'/\n@startsalt\n{+ ok }\n@endsalt"},
		{"leading single-line block comment before @startditaa", "/' ascii '/\n@startditaa\n+--+\n@endditaa"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := p.effectiveSource(tc.src); got != tc.src {
				t.Errorf("%s must pass through untouched:\n got %q\nwant %q", tc.name, got, tc.src)
			}
		})
	}
}

func TestDiagramProcessor_effectiveSource_themeDirectivePassthrough(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{State: fakeState{theme: fullDarkThemeVars()}})
	pre := p.themePreamble()

	cases := []struct {
		name        string
		source      string
		wantSkipped bool
	}{
		{
			name:        "plain !theme cerulean",
			source:      "@startuml\n!theme cerulean\nA -> B\n@enduml",
			wantSkipped: true,
		},
		{
			name:        "case-insensitive !THEME plain",
			source:      "@startuml\n!THEME plain\nA -> B\n@enduml",
			wantSkipped: true,
		},
		{
			name:        "indented !theme with tab",
			source:      "@startuml\n  \t!theme\tsketchy\nA -> B\n@enduml",
			wantSkipped: true,
		},
		{
			name:        "single-line commented !theme still injects",
			source:      "@startuml\n'!theme cerulean\nA -> B\n@enduml",
			wantSkipped: false,
		},
		{
			name:        "inline block-commented !theme still injects",
			source:      "@startuml\n/' !theme cerulean '/\nA -> B\n@enduml",
			wantSkipped: false,
		},
		{
			name:        "multiline block-commented !theme still injects",
			source:      "@startuml\n/'\n!theme cerulean\n'/\nA -> B\n@enduml",
			wantSkipped: false,
		},
		{
			name:        "prefix collision !theme_var still injects",
			source:      "@startuml\n!theme_var = 1\nA -> B\n@enduml",
			wantSkipped: false,
		},
		{
			name:        "mid-line /' in label does not swallow later !theme",
			source:      "@startuml\nnote right: read/'write' access\n!theme plain\nA -> B\n@enduml",
			wantSkipped: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := p.effectiveSource(c.source)
			if c.wantSkipped {
				if got != c.source {
					t.Errorf("expected pass-through untouched, got %q", got)
				}
				return
			}
			if !strings.Contains(got, pre) {
				t.Errorf("expected preamble injected, got %q", got)
			}
		})
	}
}

func TestDiagramProcessor_hash_participatesInMonoFont(t *testing.T) {
	v1 := fullDarkThemeVars()
	v2 := fullDarkThemeVars()
	v2["monoFont"] = `"Cascadia Code", monospace`

	p1 := NewDiagramProcessor(block.BlockServices{State: fakeState{theme: v1}})
	p2 := NewDiagramProcessor(block.BlockServices{State: fakeState{theme: v2}})
	if p1.renderHash(p1.effectiveSource("A -> B")) == p2.renderHash(p2.effectiveSource("A -> B")) {
		t.Error("changing monoFont must change renderHash so diagrams re-render")
	}
}

// TestDiagramProcessor_singleFontName pins the CSS-stack-to-single-name
// reduction: PlantUML's DefaultFontName takes exactly one font, so every
// shipped theme's quoted, comma-separated monoFont stack must collapse to
// its first usable entry.
func TestDiagramProcessor_singleFontName(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{})
	cases := []struct {
		name, stack, want string
	}{
		{"double-quoted stack", `"Cascadia Code", "JetBrains Mono", monospace`, "Cascadia Code"},
		{"single-quoted stack", `'Fira Code', monospace`, "Fira Code"},
		{"bare name, no quotes", `monospace`, "monospace"},
		{"leading/trailing whitespace", `  "JetBrains Mono" , monospace`, "JetBrains Mono"},
		{"empty stack falls back", ``, "monospace"},
		{"quotes-only entry falls back", `""`, "monospace"},
		{"embedded double quote stripped", `Fira"Code, monospace`, "FiraCode"},
		{"embedded single quote and style delimiters stripped", `Fira'Code; } <evil>, monospace`, "FiraCode  evil"},
		{"newline stripped", "Fira\nCode, monospace", "FiraCode"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := p.singleFontName(c.stack); got != c.want {
				t.Errorf("singleFontName(%q) = %q, want %q", c.stack, got, c.want)
			}
		})
	}
}

func TestDiagramProcessor_hash_participatesInTheme(t *testing.T) {
	pd := NewDiagramProcessor(block.BlockServices{State: darkState()})
	pl := NewDiagramProcessor(block.BlockServices{State: lightState()})
	if pd.renderHash(pd.effectiveSource("A -> B")) == pl.renderHash(pl.effectiveSource("A -> B")) {
		t.Error("same source under different themes must hash differently (preamble is in the hash)")
	}
}

// ── Dispatch gating ─────────────────────────────────────────────────────────

func TestDiagramProcessor_DescribeJob_editModeNoDispatch(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{State: darkState()})
	if job := describe(p, plantumlBlock("A -> B", "edit", "")); job != nil {
		t.Error("edit-mode source change must not dispatch a job")
	}
}

func TestDiagramProcessor_DescribeJob_renderNewSourceDispatches(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{State: darkState()})
	if job := describe(p, plantumlBlock("A -> B", "render", "")); job == nil {
		t.Error("flip to render with unrendered source must dispatch a job")
	}
}

// DescribeJob only ever runs on a block that has already been CLAIMED (PENDING ->
// DISPATCHED by DispatchJobIfNeeded), and a claim only happens for one of two
// reasons: OnChange armed a genuinely stale block, or the user hit replay — which
// means "re-render regardless of the cache". So DescribeJob must NOT re-check the
// renderedHash itself: a claimed hash-matching block (the replay case) must still
// dispatch a job, or RunJob's nil-job early-return leaves the block wedged in
// DISPATCHED forever (no Apply ever flips it back to COMPLETE). The no-redundant-
// render guarantee lives entirely in OnChange (TestDiagramProcessor_OnChange_
// unchangedHashNoOp proves it never arms PENDING for an unchanged hash).
func TestDiagramProcessor_DescribeJob_claimedHashMatchStillDispatches(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{State: darkState()})
	hash := p.renderHash(p.effectiveSource("A -> B"))
	if job := describe(p, plantumlBlock("A -> B", "render", hash)); job == nil {
		t.Error("a claimed (PENDING->DISPATCHED) block must always dispatch a job, even with a matching renderedHash — replay means re-render regardless")
	}
}

func TestDiagramProcessor_DescribeJob_emptySourceNoDispatch(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{State: darkState()})
	if job := describe(p, plantumlBlock("", "render", "")); job != nil {
		t.Error("empty plantuml source must not dispatch")
	}
}

func TestDiagramProcessor_DescribeJob_mermaidNeverDispatches(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{State: darkState()})
	blk := &domain.SieveBlock{
		ID:    "di-m",
		Kind:  "diagram",
		Attrs: map[string]interface{}{"diagramType": "mermaid", "source": "graph TD\nA-->B", "mode": "render"},
	}
	if job := describe(p, blk); job != nil {
		t.Error("mermaid must never dispatch a job (renders client-side)")
	}
}

// ── Job body order ──────────────────────────────────────────────────────────

func TestDiagramProcessor_job_savesAssetBeforeComplete(t *testing.T) {
	assets := &recordingAssets{}
	pl := &fakePlantuml{svg: []byte("<svg>ok</svg>")}
	p := NewDiagramProcessor(block.BlockServices{
		State:    darkState(),
		Plantuml: pl,
		Assets:   assets,
	})
	blk := plantumlBlock("A -> B", "render", "")
	job := describe(p, blk)
	if job == nil {
		t.Fatal("expected a render job")
	}
	if job.Category != block.CategoryDefault {
		t.Errorf("category: got %q, want %q", job.Category, block.CategoryDefault)
	}

	// Work performs the render + asset save; it must NOT flip status to COMPLETE.
	result, err := job.Job.Run()
	if err != nil {
		t.Fatalf("Work: %v", err)
	}
	if pl.calls != 1 {
		t.Errorf("Render calls: got %d, want 1", pl.calls)
	}
	if assets.saves != 1 {
		t.Errorf("asset saves in Work: got %d, want 1", assets.saves)
	}
	if !bytes.Equal(assets.lastData, []byte("<svg>ok</svg>")) {
		t.Errorf("saved bytes mismatch: %q", assets.lastData)
	}
	if blk.Attrs["status"] == string(domain.BlockStatusComplete) {
		t.Error("Work must not set COMPLETE — the asset-before-COMPLETE order requires Apply to flip it")
	}

	// Apply flips the attrs — the asset already exists (saved in Work).
	job.Apply(result, blk)
	if blk.Attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("status after Apply: got %v, want COMPLETE", blk.Attrs["status"])
	}
	svgAsset, _ := blk.Attrs["svgAsset"].(string)
	if !strings.HasPrefix(svgAsset, "sieve://"+describeDocUUID+"/") || !strings.HasSuffix(svgAsset, ".svg") {
		t.Errorf("svgAsset: got %v, want the absolute address sieve://{doc}/{key}.svg", blk.Attrs["svgAsset"])
	}
	if strings.Contains(svgAsset, "di-0001") {
		t.Errorf("svgAsset must not contain block ID: %v", svgAsset)
	}
	if blk.Attrs["renderedHash"] != p.renderHash(p.effectiveSource("A -> B")) {
		t.Errorf("renderedHash not set to the effective-source hash: got %v", blk.Attrs["renderedHash"])
	}
}

func TestDiagramProcessor_job_renderErrorNoAssetNoHash(t *testing.T) {
	assets := &recordingAssets{}
	pl := &fakePlantuml{err: errors.New("boom")}
	p := NewDiagramProcessor(block.BlockServices{
		State:    darkState(),
		Plantuml: pl,
		Assets:   assets,
	})
	blk := plantumlBlock("A -> B", "render", "")
	job := describe(p, blk)
	if job == nil {
		t.Fatal("expected a render job")
	}
	if _, err := job.Job.Run(); err == nil {
		t.Fatal("Work must surface the Render error")
	}
	if assets.saves != 0 {
		t.Errorf("no asset must be written on render failure; saves=%d", assets.saves)
	}
	if blk.Attrs["renderedHash"] != "" {
		t.Errorf("renderedHash must not update on failure; got %v", blk.Attrs["renderedHash"])
	}
}

// A re-render overwrites the asset the block already holds, under its exact key,
// so theme switches never accumulate files; a key another document holds is
// never written to, and the render mints a key of its own instead.
func TestDiagramProcessor_job_svgAssetKey(t *testing.T) {
	const ownKey = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b.svg"
	const foreignDoc = "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4b77"
	cases := []struct {
		name     string
		svgAsset string
		wantKey  string // "" = a freshly minted key
	}{
		{"an own absolute key is reused verbatim", "sieve://" + describeDocUUID + "/" + ownKey, ownKey},
		{"an own legacy relative key is reused verbatim", "/" + ownKey, ownKey},
		{"an own key without the svg extension is reused verbatim", "sieve://" + describeDocUUID + "/opaque-key", "opaque-key"},
		{"a key held by another document is not written to", "sieve://" + foreignDoc + "/" + ownKey, ""},
		{"no asset yet mints a key", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assets := &recordingAssets{}
			p := NewDiagramProcessor(block.BlockServices{
				State:    darkState(),
				Plantuml: &fakePlantuml{svg: []byte("<svg>rerender</svg>")},
				Assets:   assets,
			})
			blk := plantumlBlock("A -> B", "render", "")
			blk.Attrs["svgAsset"] = tc.svgAsset
			job := describe(p, blk)
			if job == nil {
				t.Fatal("expected a render job")
			}
			result, err := job.Job.Run()
			if err != nil {
				t.Fatalf("Work: %v", err)
			}
			if tc.wantKey != "" {
				if assets.lastID != tc.wantKey {
					t.Errorf("saved assetID: got %q, want %q", assets.lastID, tc.wantKey)
				}
			} else if assets.lastID == ownKey || !strings.HasSuffix(assets.lastID, ".svg") {
				t.Errorf("saved assetID: got %q, want a freshly minted {uuid}.svg", assets.lastID)
			}
			job.Apply(result, blk)
			if want := "sieve://" + describeDocUUID + "/" + assets.lastID; blk.Attrs["svgAsset"] != want {
				t.Errorf("svgAsset after Apply: got %v, want the absolute address %q", blk.Attrs["svgAsset"], want)
			}
		})
	}
}

// ── InitAttrs settings default + precedence ─────────────────────────────────

func TestDiagramProcessor_InitAttrs_settingsDefaultHonored(t *testing.T) {
	s := domain.DefaultSettings()
	s.Diagram.DefaultType = "plantuml"
	p := NewDiagramProcessor(block.BlockServices{State: fakeState{settings: s}})
	attrs := p.InitAttrs("di-1", nil)
	if attrs["diagramType"] != "plantuml" {
		t.Errorf("diagramType: got %v, want plantuml (settings default)", attrs["diagramType"])
	}
	// empty source → edit + COMPLETE
	if attrs["mode"] != "edit" || attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("empty plantuml: got mode=%v status=%v, want edit/COMPLETE", attrs["mode"], attrs["status"])
	}
}

func TestDiagramProcessor_InitAttrs_explicitOverrideWins(t *testing.T) {
	s := domain.DefaultSettings()
	s.Diagram.DefaultType = "plantuml"
	p := NewDiagramProcessor(block.BlockServices{State: fakeState{settings: s}})
	attrs := p.InitAttrs("di-1", map[string]interface{}{"diagramType": "mermaid"})
	if attrs["diagramType"] != "mermaid" {
		t.Errorf("explicit override must win over settings default; got %v", attrs["diagramType"])
	}
}

func TestDiagramProcessor_InitAttrs_plantumlWithSourcePending(t *testing.T) {
	s := domain.DefaultSettings()
	s.Diagram.DefaultType = "plantuml"
	p := NewDiagramProcessor(block.BlockServices{State: fakeState{settings: s}})
	attrs := p.InitAttrs("di-1", map[string]interface{}{"source": "A -> B"})
	if attrs["status"] != string(domain.BlockStatusPending) {
		t.Errorf("plantuml with source must start PENDING; got %v", attrs["status"])
	}
	if attrs["mode"] != "render" {
		t.Errorf("plantuml with source must be render mode; got %v", attrs["mode"])
	}
}

func TestDiagramProcessor_InitAttrs_mermaidWithSourceComplete(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{State: fakeState{settings: domain.DefaultSettings()}})
	attrs := p.InitAttrs("di-1", map[string]interface{}{"source": "graph TD\nA-->B", "diagramType": "mermaid"})
	if attrs["status"] != string(domain.BlockStatusComplete) {
		t.Errorf("mermaid with source must stay COMPLETE; got %v", attrs["status"])
	}
}

// ── Detection / transform / representation for both engines ──────────────────

func TestDiagramProcessor_plantumlFenceDetectionAndTransform(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{})
	src := "@startuml\nA -> B\n@enduml"
	content := "```plantuml\n" + src + "\n```"
	entries := []block.ContentEntry{{MIMEType: "text/plain", Content: content}}
	if !p.IsSupportedContent(entries).Has(block.ActionPaste) {
		t.Fatal("plantuml fence must offer paste")
	}
	overrides := p.Transform(entries, "", "", block.ActionPaste)
	if overrides == nil {
		t.Fatal("Transform must return overrides for a plantuml fence")
	}
	if overrides["source"] != src {
		t.Errorf("source: got %v, want %q", overrides["source"], src)
	}
	if overrides["diagramType"] != "plantuml" {
		t.Errorf("plantuml transform must set diagramType=plantuml; got %v", overrides["diagramType"])
	}
}

func TestDiagramProcessor_mermaidTransformSetsDiagramType(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{})
	content := "```mermaid\ngraph TD\n  A-->B\n```"
	overrides := p.Transform([]block.ContentEntry{{MIMEType: "text/plain", Content: content}}, "", "", block.ActionPaste)
	if overrides["diagramType"] != "mermaid" {
		t.Errorf("mermaid transform must set diagramType=mermaid explicitly; got %v", overrides["diagramType"])
	}
}

func TestDiagramProcessor_codeBlockLanguagePaths(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{})
	for _, lang := range []string{"mermaid", "plantuml"} {
		// A "code" sieve view: mimeType sieve/code, content = JSON of the attrs.
		entry := block.ContentEntry{
			MIMEType: "sieve/code",
			Content:  `{"language":"` + lang + `","source":"A -> B"}`,
		}
		entries := []block.ContentEntry{entry}
		if !p.IsSupportedContent(entries).Has(block.ActionTransform) {
			t.Fatalf("code[%s]: must offer transform", lang)
		}
		got := p.Transform(entries, "", "", block.ActionPaste)
		if got == nil {
			t.Fatalf("code[%s]: Transform returned nil", lang)
		}
		if got["diagramType"] != lang {
			t.Errorf("code[%s]: diagramType got %v, want %s", lang, got["diagramType"], lang)
		}
	}
}

// TestDiagramProcessor_TransformSieveCopyStripsRenderState proves the paste/
// duplicate path (e.IsSieveType) never lets a copy inherit the original
// block's render-job output. Without the strip, a pasted/duplicated plantuml
// diagram carries the ORIGINAL block's svgAsset + a matching renderedHash —
// DescribeJob's cache-hit check (prev == hash) then permanently skips
// rendering the copy, leaving it dependent on the original's asset file
// forever (dangles if the original document is trashed) and violating the
// one-asset-per-block invariant.
func TestDiagramProcessor_TransformSieveCopyStripsRenderState(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{})
	original := map[string]interface{}{
		"id":           "di-orig",
		"diagramType":  "plantuml",
		"source":       "A -> B",
		"mode":         "render",
		"status":       string(domain.BlockStatusComplete),
		"svgAsset":     "di-orig.svg",
		"renderedHash": "deadbeefcafe",
		"error":        "",
	}
	raw, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	entries := []block.ContentEntry{{MIMEType: "sieve/diagram", Content: string(raw)}}

	overrides := p.Transform(entries, "u1", "di-new", block.ActionTransform)
	if overrides == nil {
		t.Fatal("Transform must return overrides for a sieve/diagram copy")
	}
	for _, k := range []string{"svgAsset", "renderedHash", "status", "error"} {
		if v, present := overrides[k]; present {
			t.Errorf("copied overrides must not carry %q; got %v", k, v)
		}
	}
	if overrides["source"] != "A -> B" {
		t.Errorf("copy must keep the diagram source; got %v", overrides["source"])
	}

	// Feeding these overrides through InitAttrs must behave exactly like a
	// newborn plantuml block with a source: PENDING, so DescribeJob dispatches
	// a fresh render job that gives the copy its own asset.
	attrs := p.InitAttrs("di-new", overrides)
	if attrs["status"] != string(domain.BlockStatusPending) {
		t.Fatalf("copy must start PENDING so it renders its own asset; got %v", attrs["status"])
	}

	assets := &recordingAssets{}
	pl := &fakePlantuml{svg: []byte("<svg>ok</svg>")}
	p2 := NewDiagramProcessor(block.BlockServices{
		State:    darkState(),
		Plantuml: pl,
		Assets:   assets,
	})
	blk := &domain.SieveBlock{ID: "di-new", Kind: "diagram", Attrs: attrs}
	job := describe(p2, blk)
	if job == nil {
		t.Fatal("copy must dispatch its own render job, not reuse the original's cached hash/asset")
	}
}

func TestDiagramProcessor_MarkdownRepresentation_plantuml(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{})
	blk := domain.SieveBlock{Attrs: map[string]interface{}{"source": "A -> B", "diagramType": "plantuml"}}
	if got := p.MarkdownRepresentation(blk, ""); got != "```plantuml\nA -> B\n```" {
		t.Errorf("MarkdownRepresentation plantuml: got %q", got)
	}
}

func TestDiagramProcessor_MarkdownRepresentation_emptyTypeDefaultsMermaid(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{})
	blk := domain.SieveBlock{Attrs: map[string]interface{}{"source": "graph TD\nA-->B"}}
	if got := p.MarkdownRepresentation(blk, ""); got != "```mermaid\ngraph TD\nA-->B\n```" {
		t.Errorf("empty diagramType must default to mermaid fence; got %q", got)
	}
}

func TestDiagramProcessor_BuildContext_plantumlFence(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{})
	blk := domain.SieveBlock{ID: "di-1", Attrs: map[string]interface{}{"source": "A -> B", "diagramType": "plantuml"}}
	if got := p.BuildContext(blk, block.NewDocView("", nil, newTestRegistry()), map[string]bool{}).String(); !strings.Contains(got, "```plantuml") {
		t.Errorf("BuildContext must use the plantuml fence; got %q", got)
	}
}

// ── Out of date: re-arming a stale render outside creation ──────────────────
//
// InitAttrs only sets PENDING at birth, and DispatchJobIfNeeded only claims
// PENDING blocks. A render put out of date after creation — by an engine switch
// mermaid→plantuml or an edit-mode source change flipped back to render, both
// through OnChange, or by a theme change, through the editor's job sweep — is
// armed PENDING by OutOfDate's answer, or the block sits COMPLETE with a stale
// asset.

func TestDiagramProcessor_OnChange_engineSwitchToPlantumlArmsPending(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{State: darkState()})
	blk := &domain.SieveBlock{
		ID:   "di-0001",
		Kind: "diagram",
		Attrs: map[string]interface{}{
			"diagramType":  "plantuml",
			"source":       "A -> B",
			"mode":         "render",
			"status":       string(domain.BlockStatusComplete),
			"renderedHash": "",
			"error":        "",
		},
	}
	p.OnChange(blk)
	if blk.Status() != domain.BlockStatusPending {
		t.Fatalf("engine switch to plantuml must re-arm PENDING; got %v", blk.Attrs["status"])
	}
	if blk.Attrs["error"] != "" {
		t.Errorf("error must be cleared; got %v", blk.Attrs["error"])
	}
	if ts, _ := blk.Attrs["createdAt"].(string); ts == "" {
		t.Error("createdAt must be stamped fresh so StatusBadge doesn't treat the spinner as stale")
	} else if _, err := time.Parse(time.RFC3339, ts); err != nil {
		t.Errorf("createdAt must be RFC3339: %v", err)
	}
}

func TestDiagramProcessor_OnChange_dispatchedNotClobbered(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{State: darkState()})
	blk := &domain.SieveBlock{
		ID:   "di-0001",
		Kind: "diagram",
		Attrs: map[string]interface{}{
			"diagramType":  "plantuml",
			"source":       "A -> B",
			"mode":         "render",
			"status":       string(domain.BlockStatusDispatched),
			"renderedHash": "",
			"createdAt":    "2020-01-01T00:00:00Z",
		},
	}
	p.OnChange(blk)
	if blk.Status() != domain.BlockStatusDispatched {
		t.Errorf("an in-flight job must not be clobbered; got status=%v", blk.Attrs["status"])
	}
	if blk.Attrs["createdAt"] != "2020-01-01T00:00:00Z" {
		t.Errorf("createdAt of an in-flight job must not be touched; got %v", blk.Attrs["createdAt"])
	}
}

// A render is out of date when a renderable plantuml block's source, under the
// theme in force now, no longer hashes to its renderedHash: a theme change puts
// one rendered under the old theme out of date. A mermaid block, one in edit
// mode and one with no source never are. OnChange arms exactly these.
func TestDiagramProcessor_OutOfDate(t *testing.T) {
	dark := NewDiagramProcessor(block.BlockServices{State: darkState()})
	light := NewDiagramProcessor(block.BlockServices{State: lightState()})
	var _ block.OutOfDate = dark
	renderedDark := dark.renderHash(dark.effectiveSource("A -> B"))
	for _, tc := range []struct {
		name  string
		p     *DiagramProcessor
		attrs map[string]interface{}
		out   bool
		armed bool
	}{
		{"rendered under the theme in force", dark, map[string]interface{}{"diagramType": "plantuml", "source": "A -> B", "mode": "render", "renderedHash": renderedDark}, false, false},
		{"rendered under another theme", light, map[string]interface{}{"diagramType": "plantuml", "source": "A -> B", "mode": "render", "renderedHash": renderedDark}, true, true},
		{"its source changed", dark, map[string]interface{}{"diagramType": "plantuml", "source": "A -> C", "mode": "render", "renderedHash": renderedDark}, true, true},
		{"never rendered", dark, map[string]interface{}{"diagramType": "plantuml", "source": "A -> B", "mode": "render", "renderedHash": ""}, true, true},
		{"in edit mode", dark, map[string]interface{}{"diagramType": "plantuml", "source": "A -> B", "mode": "edit", "renderedHash": ""}, false, false},
		{"with no source", dark, map[string]interface{}{"diagramType": "plantuml", "source": "  ", "mode": "render", "renderedHash": ""}, false, false},
		{"mermaid", dark, map[string]interface{}{"diagramType": "mermaid", "source": "graph TD\nA-->B", "mode": "render"}, false, false},
		{"its last render failed", dark, map[string]interface{}{"diagramType": "plantuml", "source": "A -> B", "mode": "render", "renderedHash": "", "status": string(domain.BlockStatusError)}, false, true},
		{"its last render timed out", dark, map[string]interface{}{"diagramType": "plantuml", "source": "A -> B", "mode": "render", "renderedHash": "", "status": string(domain.BlockStatusTimeout)}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, given := tc.attrs["status"]; !given {
				tc.attrs["status"] = string(domain.BlockStatusComplete)
			}
			blk := &domain.SieveBlock{ID: "di-0001", Kind: "diagram", Attrs: tc.attrs}
			if got := tc.p.OutOfDate(*blk); got != tc.out {
				t.Errorf("OutOfDate = %v, want %v", got, tc.out)
			}
			tc.p.OnChange(blk)
			if armed := blk.Status() == domain.BlockStatusPending; armed != tc.armed {
				t.Errorf("OnChange armed %v, want %v", armed, tc.armed)
			}
		})
	}
}

// TestDiagramProcessor_OnChange_thenDescribeJob proves OnChange and DescribeJob
// share one staleness predicate: once OnChange flips a stale block to PENDING,
// DescribeJob must dispatch a job for that same block — the engine-switch defect
// was DescribeJob and the dispatch gate (PENDING-only) disagreeing about what
// counts as needing a render.
func TestDiagramProcessor_OnChange_thenDescribeJob(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{State: darkState()})
	blk := &domain.SieveBlock{
		ID:   "di-0001",
		Kind: "diagram",
		Attrs: map[string]interface{}{
			"diagramType":  "plantuml",
			"source":       "A -> B",
			"mode":         "render",
			"status":       string(domain.BlockStatusComplete),
			"renderedHash": "",
		},
	}
	p.OnChange(blk)
	if blk.Status() != domain.BlockStatusPending {
		t.Fatalf("precondition: OnChange must have armed PENDING; got %v", blk.Status())
	}
	if job := describe(p, blk); job == nil {
		t.Error("DescribeJob must dispatch a job for a block OnChange just armed PENDING")
	}
}

// ── Drawn outside the job ───────────────────────────────────────────────────

// A diagram drawn by a service outside its job is given what the job would render, and records
// what the job's Apply records, or the error state the framework writes; a diagram the job would
// not render has nothing to draw.
func TestDiagramProcessor_DrawnElsewhereRecordsWhatTheJobWould(t *testing.T) {
	p := NewDiagramProcessor(block.BlockServices{State: darkState()})
	var _ block.DrawnElsewhere = p
	for _, tc := range []struct {
		name string
		blk  *domain.SieveBlock
	}{
		{"mermaid", &domain.SieveBlock{ID: "di-m", Kind: "diagram", Attrs: map[string]interface{}{"diagramType": "mermaid", "source": "graph TD\nA-->B", "mode": "render"}}},
		{"plantuml in edit mode", plantumlBlock("A -> B", "edit", "")},
		{"plantuml with no source", plantumlBlock("", "render", "")},
	} {
		if src, ok := p.DrawingSource(*tc.blk); ok {
			t.Errorf("%s: drawing source %q", tc.name, src)
		}
	}

	blk := plantumlBlock("A -> B", "render", "")
	src, ok := p.DrawingSource(*blk)
	if !ok || src != p.effectiveSource("A -> B") {
		t.Fatalf("drawing source %q, %v", src, ok)
	}
	p.Drawn(blk, "sieve://c/k.svg")
	if blk.Attrs["svgAsset"] != "sieve://c/k.svg" || blk.Attrs["renderedHash"] != p.renderHash(src) ||
		blk.Attrs["status"] != string(domain.BlockStatusComplete) || blk.Attrs["error"] != "" {
		t.Errorf("drawn: %v", blk.Attrs)
	}
	p.NotDrawn(blk, errors.New("no server"))
	if blk.Attrs["status"] != string(domain.BlockStatusError) || blk.Attrs["error"] != "no server" {
		t.Errorf("not drawn: %v", blk.Attrs)
	}
}
