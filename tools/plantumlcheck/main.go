// Command plantumlcheck verifies the committed PlantUML fixture matrix under
// sieve/block/processors/testdata/plantuml/ through production
// DiagramProcessor.DrawingSource and services.PlantumlService.
//
// Run from the repo root:
//
//	nix develop -c env CGO_ENABLED=0 go run ./tools/plantumlcheck [-server URL] [-theme tokyonight] [-out DIR]
//
// For walled environments where outbound HTTP is unavailable, use -emit-urls to
// print tab-separated "<fixture>\t<url>" lines encoded by production
// PlantumlService, fetch the SVGs externally into a directory as <stem>.svg,
// and audit them offline with -audit-dir DIR.
package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/services"
)

const fixtureDirRel = "sieve/block/processors/testdata/plantuml"

// staticState satisfies block.StatePort and services.PlantumlService's settings
// reader for offline or CLI rendering.
type staticState struct {
	settings domain.Settings
	theme    domain.ThemeVars
}

func (s staticState) LoadSettings() domain.Settings     { return s.settings }
func (s staticState) ActiveThemeVars() domain.ThemeVars { return s.theme }

// fixtureRule declares per-fixture expectations beyond the default styled check.
type fixtureRule struct {
	passthrough bool     // expect effectiveSource == raw source; skip palette leak check
	allowHex    []string // extra #rrggbb colours permitted in SVG (e.g. inline overrides)
	requireHex  []string // #rrggbb colours that must appear in SVG
}

// Checker loads the committed .puml matrix, transforms each fixture through
// DiagramProcessor.DrawingSource, and either emits production URLs, renders
// against a PlantUML server, or audits pre-fetched SVGs offline.
type Checker struct {
	repoRoot string
	server   string
	theme    string
	outDir   string
	emitURLs bool
	auditDir string
	stdout   io.Writer
	stderr   io.Writer

	commentRe  *regexp.Regexp
	piRe       *regexp.Regexp
	tagRe      *regexp.Regexp
	fillOpRe   *regexp.Regexp
	strokeOpRe *regexp.Regexp
	opZeroRe   *regexp.Regexp
	fillAttrRe *regexp.Regexp
	strkAttrRe *regexp.Regexp
	hexTokenRe *regexp.Regexp
}

// NewChecker constructs a Checker with compiled SVG audit patterns.
func NewChecker(repoRoot, server, theme, outDir string, emitURLs bool, auditDir string, stdout, stderr io.Writer) *Checker {
	return &Checker{
		repoRoot:   repoRoot,
		server:     server,
		theme:      theme,
		outDir:     outDir,
		emitURLs:   emitURLs,
		auditDir:   auditDir,
		stdout:     stdout,
		stderr:     stderr,
		commentRe:  regexp.MustCompile(`(?s)<!--.*?-->`),
		piRe:       regexp.MustCompile(`(?s)<\?.*?\?>`),
		tagRe:      regexp.MustCompile(`<[^>]+>`),
		fillOpRe:   regexp.MustCompile(`(?i)\bfill-opacity\s*[:=]\s*["']?0+(?:\.0+)?(?:["';\s/>]|$)`),
		strokeOpRe: regexp.MustCompile(`(?i)\bstroke-opacity\s*[:=]\s*["']?0+(?:\.0+)?(?:["';\s/>]|$)`),
		opZeroRe:   regexp.MustCompile(`(?i)(?:^|[\s;"])opacity\s*[:=]\s*["']?0+(?:\.0+)?(?:["';\s/>]|$)`),
		fillAttrRe: regexp.MustCompile(`(?i)\bfill\s*[:=]\s*["']?#[0-9a-f]{3,8}["']?`),
		strkAttrRe: regexp.MustCompile(`(?i)\bstroke\s*[:=]\s*["']?#[0-9a-f]{3,8}["']?`),
		hexTokenRe: regexp.MustCompile(`(?i)(#[0-9a-f]{3,8})\b`),
	}
}

func main() {
	defaults := domain.DefaultSettings()
	server := flag.String("server", defaults.Diagram.PlantumlServer, "PlantUML server base URL")
	theme := flag.String("theme", "tokyonight", "theme name under themes/<name>.json, 'light' for synthetic light palette, or path to a theme JSON file")
	outDir := flag.String("out", "", "optional directory to write rendered SVGs")
	emitURLs := flag.Bool("emit-urls", false, "print '<fixture>\\t<url>' lines using production encoding without contacting the server")
	auditDir := flag.String("audit-dir", "", "audit pre-fetched <stem>.svg files in DIR offline")
	flag.Parse()

	fail := func(err error) {
		fmt.Fprintln(os.Stderr, "plantumlcheck:", err)
		os.Exit(1)
	}

	root, err := os.Getwd()
	if err != nil {
		fail(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		fail(fmt.Errorf("run from the repo root (go.mod not found in %s)", root))
	}

	c := NewChecker(root, *server, *theme, *outDir, *emitURLs, *auditDir, os.Stdout, os.Stderr)
	if err := c.Run(); err != nil {
		fail(err)
	}
}

// Run executes the configured mode (emit-urls, audit-dir, or live render+audit)
// over every .puml fixture in the committed matrix.
func (c *Checker) Run() error {
	vars, err := c.loadThemeVars()
	if err != nil {
		return err
	}
	fixtures, err := c.discoverFixtures()
	if err != nil {
		return err
	}
	if len(fixtures) == 0 {
		return fmt.Errorf("no .puml fixtures found in %s", filepath.Join(c.repoRoot, fixtureDirRel))
	}

	settings := domain.DefaultSettings()
	settings.Diagram.PlantumlServer = c.server
	state := staticState{settings: settings, theme: vars}
	proc := processors.NewDiagramProcessor(block.BlockServices{State: state})

	if c.emitURLs {
		return c.runEmitURLs(proc, fixtures)
	}

	if c.outDir != "" && c.auditDir == "" {
		if err := os.MkdirAll(c.outDir, 0o755); err != nil {
			return err
		}
	}

	var puml *services.PlantumlService
	if c.auditDir == "" {
		puml = services.NewPlantumlService(state)
	}

	palette := c.allowedPalette(vars)
	failures := 0
	for _, path := range fixtures {
		name := filepath.Base(path)
		stem := strings.TrimSuffix(name, ".puml")
		rule := c.ruleFor(name)

		rawBytes, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		raw := string(rawBytes)

		effective, ok := c.drawingSource(proc, raw)
		if !ok {
			fmt.Fprintf(c.stderr, "FAIL %s: DrawingSource returned ok=false\n", name)
			failures++
			continue
		}
		if rule.passthrough && effective != raw {
			fmt.Fprintf(c.stderr, "FAIL %s: passthrough fixture was modified by DrawingSource\n", name)
			failures++
			continue
		}
		if !rule.passthrough && effective == raw {
			fmt.Fprintf(c.stderr, "FAIL %s: styled fixture did not receive preamble injection\n", name)
			failures++
			continue
		}

		var svgBytes []byte
		if c.auditDir != "" {
			svgPath := filepath.Join(c.auditDir, stem+".svg")
			svgBytes, err = os.ReadFile(svgPath)
			if err != nil {
				fmt.Fprintf(c.stderr, "FAIL %s: read %s: %v\n", name, svgPath, err)
				failures++
				continue
			}
		} else {
			svgBytes, err = puml.Render(effective)
			if err != nil {
				fmt.Fprintf(c.stderr, "FAIL %s: render: %v\n", name, err)
				failures++
				continue
			}
			if c.outDir != "" {
				if err := os.WriteFile(filepath.Join(c.outDir, stem+".svg"), svgBytes, 0o644); err != nil {
					return err
				}
			}
		}

		if err := c.AuditSVG(string(svgBytes), palette, rule); err != nil {
			fmt.Fprintf(c.stderr, "FAIL %s: %v\n", name, err)
			failures++
			continue
		}
		fmt.Fprintf(c.stdout, "PASS %s\n", name)
	}

	if failures > 0 {
		return fmt.Errorf("%d of %d fixtures failed", failures, len(fixtures))
	}
	fmt.Fprintf(c.stdout, "plantumlcheck: %d/%d fixtures passed (theme=%s)\n", len(fixtures), len(fixtures), c.theme)
	return nil
}

// runEmitURLs captures the exact /svg/<encoded> path produced by
// services.PlantumlService through a loopback httptest server and prints
// "<name>\t<server>/svg/<encoded>" for each fixture.
func (c *Checker) runEmitURLs(proc *processors.DiagramProcessor, fixtures []string) error {
	var (
		mu           sync.Mutex
		capturedPath string
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		capturedPath = r.URL.Path
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	settings := domain.DefaultSettings()
	settings.Diagram.PlantumlServer = ts.URL
	puml := services.NewPlantumlService(staticState{settings: settings})
	base := strings.TrimRight(c.server, "/")

	for _, path := range fixtures {
		name := filepath.Base(path)
		rawBytes, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		effective, ok := c.drawingSource(proc, string(rawBytes))
		if !ok {
			return fmt.Errorf("%s: DrawingSource returned ok=false", name)
		}
		mu.Lock()
		capturedPath = ""
		mu.Unlock()
		if _, err := puml.Render(effective); err != nil {
			return fmt.Errorf("%s: encode via PlantumlService: %w", name, err)
		}
		mu.Lock()
		gotPath := capturedPath
		mu.Unlock()
		fmt.Fprintf(c.stdout, "%s\t%s%s\n", name, base, gotPath)
	}
	return nil
}

// drawingSource wraps raw PlantUML source in a render-mode diagram block and
// runs it through DiagramProcessor.DrawingSource.
func (c *Checker) drawingSource(proc *processors.DiagramProcessor, raw string) (string, bool) {
	blk := domain.SieveBlock{
		ID:   "check",
		Kind: block.KindDiagram,
		Attrs: map[string]interface{}{
			"diagramType": "plantuml",
			"source":      raw,
			"mode":        "render",
		},
	}
	return proc.DrawingSource(blk)
}

// loadThemeVars loads the requested theme from themes/<name>.json, a direct
// file path, or the synthetic "light" palette.
func (c *Checker) loadThemeVars() (domain.ThemeVars, error) {
	if c.theme == "light" {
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
		}, nil
	}
	path := c.theme
	if !strings.HasSuffix(path, ".json") {
		path = filepath.Join(c.repoRoot, "themes", c.theme+".json")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("load theme %q (%s): %w", c.theme, path, err)
	}
	vars := domain.LoadTheme(c.theme, data, nil)
	if len(vars) == 0 {
		return nil, fmt.Errorf("theme %q (%s) parsed empty", c.theme, path)
	}
	return vars, nil
}

// discoverFixtures returns sorted absolute paths of all .puml fixtures.
func (c *Checker) discoverFixtures() ([]string, error) {
	dir := filepath.Join(c.repoRoot, fixtureDirRel)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".puml") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(out)
	return out, nil
}

// ruleFor returns the audit contract for a fixture filename.
func (c *Checker) ruleFor(name string) fixtureRule {
	switch name {
	case "salt-passthrough.puml", "theme-passthrough.puml":
		return fixtureRule{passthrough: true}
	case "inline-color-override.puml":
		return fixtureRule{
			allowHex:   []string{"#ff0000", "#00ff00"},
			requireHex: []string{"#ff0000", "#00ff00"},
		}
	default:
		return fixtureRule{}
	}
}

// allowedPalette builds the set of normalised #rrggbb hex colours permitted for
// a styled diagram under vars.
func (c *Checker) allowedPalette(vars domain.ThemeVars) map[string]bool {
	keys := []string{
		"bg", "bgAlt", "text", "textDim",
		"accentPrimary", "accentCyan", "accentGreen", "accentYellow", "accentRed", "accentPurple",
	}
	allowed := make(map[string]bool, len(keys))
	for _, k := range keys {
		if norm, ok := c.normalizeHex(vars[k]); ok {
			allowed[norm] = true
		}
	}
	return allowed
}

// AuditSVG validates that svg is a well-formed PlantUML SVG without syntax
// errors, checks required override hexes, and (for non-passthrough fixtures)
// fails on any visible hex colour outside allowed + rule.allowHex.
func (c *Checker) AuditSVG(svg string, allowed map[string]bool, rule fixtureRule) error {
	if !strings.Contains(svg, "<svg") {
		return fmt.Errorf("response is not an SVG")
	}
	if strings.Contains(svg, "Syntax Error?") {
		return fmt.Errorf("PlantUML reported Syntax Error?")
	}
	if rule.passthrough {
		return nil
	}

	permitted := make(map[string]bool, len(allowed)+len(rule.allowHex))
	for k := range allowed {
		permitted[k] = true
	}
	for _, h := range rule.allowHex {
		if norm, ok := c.normalizeHex(h); ok {
			permitted[norm] = true
		}
	}

	found := c.extractVisibleHexColours(svg)

	var leaked []string
	for hex := range found {
		if !permitted[hex] {
			leaked = append(leaked, hex)
		}
	}
	sort.Strings(leaked)
	if len(leaked) > 0 {
		return fmt.Errorf("leaked non-theme colours: %s", strings.Join(leaked, ", "))
	}

	var missing []string
	for _, req := range rule.requireHex {
		if norm, ok := c.normalizeHex(req); ok && !found[norm] {
			missing = append(missing, norm)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		return fmt.Errorf("expected override colours absent from SVG: %s", strings.Join(missing, ", "))
	}
	return nil
}

// extractVisibleHexColours strips XML comments, processing instructions, and
// zero-opacity paint attributes before collecting normalised #rrggbb colours.
func (c *Checker) extractVisibleHexColours(svg string) map[string]bool {
	cleaned := c.commentRe.ReplaceAllString(svg, "")
	cleaned = c.piRe.ReplaceAllString(cleaned, "")
	cleaned = c.tagRe.ReplaceAllStringFunc(cleaned, func(tag string) string {
		if c.opZeroRe.MatchString(tag) {
			return ""
		}
		if c.fillOpRe.MatchString(tag) {
			tag = c.fillAttrRe.ReplaceAllString(tag, "")
		}
		if c.strokeOpRe.MatchString(tag) {
			tag = c.strkAttrRe.ReplaceAllString(tag, "")
		}
		return tag
	})

	found := map[string]bool{}
	for _, idx := range c.hexTokenRe.FindAllStringIndex(cleaned, -1) {
		start, end := idx[0], idx[1]
		if start > 0 && cleaned[start-1] == '&' {
			continue // XML numeric entity
		}
		prefixStart := start - 12
		if prefixStart < 0 {
			prefixStart = 0
		}
		prefix := strings.ToLower(cleaned[prefixStart:start])
		if strings.HasSuffix(prefix, "url(") || strings.HasSuffix(prefix, `href="`) || strings.HasSuffix(prefix, `href='`) {
			continue // SVG fragment reference
		}
		if norm, ok := c.normalizeHex(cleaned[start:end]); ok {
			found[norm] = true
		}
	}
	return found
}

// normalizeHex converts #RGB, #RRGGBB, or #RRGGBBAA into lowercase #rrggbb.
// Fully transparent #rrggbb00 returns ok=false.
func (c *Checker) normalizeHex(raw string) (string, bool) {
	h := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
	switch len(h) {
	case 3:
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	case 6:
	case 8:
		if h[6:] == "00" {
			return "", false
		}
		h = h[:6]
	default:
		return "", false
	}
	for i := 0; i < len(h); i++ {
		ch := h[i]
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
			return "", false
		}
	}
	return "#" + h, true
}
