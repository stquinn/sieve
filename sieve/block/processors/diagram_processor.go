package processors

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
)

// mermaidFenceRe / plantumlFenceRe alias the shared patterns so this file reads
// naturally.
var (
	mermaidFenceRe  = block.MermaidFenceRe
	plantumlFenceRe = block.PlantumlFenceRe
)

// DiagramProcessor handles the 'diagram' block kind. One kind, two engines: the
// engine is the `diagramType` attr ("mermaid" | "plantuml").
//
// Mermaid renders entirely client-side (no async work, born COMPLETE). PlantUML
// has no browser renderer, so it renders via a processor job: DescribeJob fetches
// SVG from the configured PlantUML server (through PlantumlPort) and persists it as
// a document asset — the frontend stays passive, displaying job status then the
// asset, exactly like the other job-backed kinds.
type DiagramProcessor struct {
	svc                      block.BlockServices
	block.FencedSerializer   // one shared YAML serialization — free
	block.FencedDeserializer // its mirror — recognise+parse the fenced form
}

func NewDiagramProcessor(svc block.BlockServices) *DiagramProcessor {
	return &DiagramProcessor{svc: svc, FencedDeserializer: block.FencedDeserializer{Kind: block.KindDiagram}}
}

func (p *DiagramProcessor) Kind() string { return p.FencedDeserializer.Kind }

func (p *DiagramProcessor) Mode() block.BlockMode { return block.BlockModeBlock }

// AnswerCard offers a diagram to a model writing an answer (block.AnswerKind):
// Mermaid, which the reader draws, or PlantUML, which lands PENDING and its own
// render job draws.
func (p *DiagramProcessor) AnswerCard() domain.AnswerCard {
	return domain.AnswerCard{
		Use: "a diagram — flow, sequence, state, class, entity-relationship — drawn from Mermaid or PlantUML source",
		Attrs: map[string]string{
			"source":      "the diagram source, without markdown fences",
			"diagramType": "optional: mermaid (the default) or plantuml",
			"title":       "optional: a short name for the diagram, shown above it",
		},
		Example: map[string]any{"title": "Request routing", "source": "graph TD\n    A[request] --> B{cached?}\n    B -->|yes| C[serve]\n    B -->|no| D[fetch]"},
		Waits:   "a PlantUML diagram, which is drawn on the server",
	}
}

// AnswerSource takes a diagram element's source, engine and optional title,
// drawn in render mode (block.AnswerKind).
func (p *DiagramProcessor) AnswerSource(attrs block.AnswerAttrs) (block.AnswerSource, error) {
	s, err := attrs.StringsWith([]string{"source"}, "diagramType", "title")
	if err != nil {
		return block.AnswerSource{}, err
	}
	engine := strings.ToLower(strings.TrimSpace(s["diagramType"]))
	switch engine {
	case "":
		engine = "mermaid"
	case "mermaid", "plantuml":
	default:
		return block.AnswerSource{}, fmt.Errorf("diagramType must be mermaid or plantuml, not %q", s["diagramType"])
	}
	overrides := map[string]any{"source": s["source"], "diagramType": engine, "mode": "render"}
	if title := strings.TrimSpace(s["title"]); title != "" {
		overrides["title"] = title
	}
	return block.AnswerSource{Overrides: overrides}, nil
}

func (p *DiagramProcessor) InitAttrs(id string, overrides map[string]interface{}) map[string]interface{} {
	attrs := map[string]interface{}{
		"id":                id,
		"status":            block.BlockStatusComplete,
		"source":            "",
		"diagramType":       p.defaultDiagramType(),
		"mode":              "render",
		"title":             "",
		"svgAsset":          "",
		"renderedHash":      "",
		"error":             "",
		"supportsEmbedding": true,
		"createdAt":         time.Now().UTC().Format(time.RFC3339),
	}
	// Explicit override (paste/transform detection) wins over the settings default.
	for k, v := range overrides {
		if k == "id" {
			continue
		}
		attrs[k] = v
	}
	// Empty source → open in edit mode so the user can type immediately.
	source, _ := attrs["source"].(string)
	if strings.TrimSpace(source) == "" {
		attrs["mode"] = "edit"
	}
	// PlantUML with a non-empty source starts PENDING so the render job dispatches
	// on creation. Mermaid (and empty-source plantuml) stay COMPLETE — mermaid
	// renders client-side, empty plantuml has nothing to render yet.
	if dt, _ := attrs["diagramType"].(string); dt == "plantuml" && strings.TrimSpace(source) != "" {
		attrs["status"] = block.BlockStatusPending
	}
	return attrs
}

// defaultDiagramType is the settings-configured engine new blocks are born with,
// falling back to mermaid when settings are unavailable or unset.
func (p *DiagramProcessor) defaultDiagramType() string {
	if p.svc.State != nil {
		if dt := strings.TrimSpace(p.svc.State.LoadSettings().Diagram.DefaultType); dt != "" {
			return dt
		}
	}
	return "mermaid"
}

func (p *DiagramProcessor) IsSupportedContent(entries []block.ContentEntry) block.SupportedActions {
	if !block.ContentEntries(entries).Convertible() {
		return block.SupportedActions{Kind: p.Kind()}
	}
	for _, e := range entries {
		if mermaidFenceRe.MatchString(e.Content) || plantumlFenceRe.MatchString(e.Content) {
			return block.SupportedActions{Kind: p.Kind(), Actions: []block.Action{block.ActionPaste, block.ActionTransform}}
		}
		if e.IsSieveType(p) {
			return block.SupportedActions{Kind: p.Kind(), Actions: []block.Action{block.ActionPaste, block.ActionExtract}}
		}
		if kind, attrs, ok := e.SieveAttrs(); ok && kind == "code" {
			if lang, _ := attrs["language"].(string); lang == "mermaid" || lang == "plantuml" {
				if src, _ := attrs["source"].(string); strings.TrimSpace(src) != "" {
					return block.SupportedActions{Kind: p.Kind(), Actions: []block.Action{block.ActionPaste,
						block.ActionExtract, block.ActionTransform}}
				}
			}
		}
	}
	return block.SupportedActions{Kind: p.Kind()}
}

func (p *DiagramProcessor) Transform(entries []block.ContentEntry, _ string, _ string, action block.Action) map[string]interface{} {
	for _, e := range entries {
		if e.IsSieveType(p) {
			return p.stripRenderState(e.AsAttrsForNewBlock(p))
		}
		if m := mermaidFenceRe.FindStringSubmatch(e.Content); m != nil {
			return map[string]interface{}{"source": strings.TrimSpace(m[1]), "diagramType": "mermaid"}
		}
		if m := plantumlFenceRe.FindStringSubmatch(e.Content); m != nil {
			return map[string]interface{}{"source": strings.TrimSpace(m[1]), "diagramType": "plantuml"}
		}
		if kind, attrs, ok := e.SieveAttrs(); ok && kind == "code" {
			if lang, _ := attrs["language"].(string); lang == "mermaid" || lang == "plantuml" {
				if src, _ := attrs["source"].(string); strings.TrimSpace(src) != "" {
					return map[string]interface{}{"source": src, "diagramType": lang}
				}
			}
		}
	}
	return nil
}

// stripRenderState removes the render-job's OUTPUT attrs (svgAsset,
// renderedHash, error, status) from a copied block's overrides. A pasted or
// duplicated plantuml diagram (e.IsSieveType path in Transform) otherwise
// inherits the ORIGINAL block's asset reference and a matching renderedHash —
// DescribeJob's cache-hit check would then never re-render the copy, leaving
// it permanently dependent on the original's asset file (dangling if that
// document is later trashed) and violating the one-asset-per-block invariant.
// Stripping these attrs makes InitAttrs treat the copy exactly as newborn:
// plantuml + non-empty source → PENDING → its own render job → its own asset.
// Mermaid is unaffected (it carries no render-job attrs to strip).
func (p *DiagramProcessor) stripRenderState(attrs map[string]interface{}) map[string]interface{} {
	for _, k := range []string{"svgAsset", "renderedHash", "error", "status"} {
		delete(attrs, k)
	}
	return attrs
}

// OnChange re-arms a block that just became stale outside creation — the engine
// switch mermaid→plantuml, an edit-mode source edit followed by a flip back to
// render, or a theme change invalidating the renderedHash — none of which pass
// through InitAttrs. DescribeJob only ever runs once a job is already dispatched
// (BlockStatusPending -> DISPATCHED in DispatchJobIfNeeded), so without this hook
// a post-creation transition into "needs a render" never gets the PENDING status
// that makes DispatchJobIfNeeded claim it, and the block sits COMPLETE with a
// stale asset forever. This is the ONLY place the renderedHash cache gates
// anything — see needsRender and DescribeJob's doc comments. Never clobbers a
// job already PENDING or in flight (DISPATCHED) — this only arms an idle stale
// block.
func (p *DiagramProcessor) OnChange(blk *domain.SieveBlock) {
	if !p.needsRender(*blk) {
		return
	}
	switch blk.Status() {
	case block.BlockStatusPending, block.BlockStatusDispatched:
		return
	}
	blk.Attrs["status"] = block.BlockStatusPending
	blk.Attrs["createdAt"] = time.Now().UTC().Format(time.RFC3339)
	blk.Attrs["error"] = ""
}

// isRenderable is the shared eligibility predicate for a plantuml render: the
// engine is plantuml, there is a non-empty source, and the block is showing the
// render surface (not mid-edit). It says nothing about staleness — that is
// needsRender's job, layered on top for the ARMING decision only.
func (p *DiagramProcessor) isRenderable(blk domain.SieveBlock) bool {
	if dt, _ := blk.Attrs["diagramType"].(string); dt != "plantuml" {
		return false // mermaid renders client-side
	}
	source, _ := blk.Attrs["source"].(string)
	if strings.TrimSpace(source) == "" {
		return false
	}
	mode, _ := blk.Attrs["mode"].(string)
	return mode == "render" // editing syncs source but must not dispatch
}

// needsRender is the ARMING predicate used exclusively by OnChange: true when a
// renderable plantuml block's effective-source hash no longer matches its last
// render. This is where the no-redundant-render guarantee lives — nothing arms
// PENDING for an unchanged hash, so DescribeJob never needs to re-check it (see
// DescribeJob's doc comment).
func (p *DiagramProcessor) needsRender(blk domain.SieveBlock) bool {
	if !p.isRenderable(blk) {
		return false
	}
	source, _ := blk.Attrs["source"].(string)
	prev, _ := blk.Attrs["renderedHash"].(string)
	return prev != p.renderHash(p.effectiveSource(source))
}

func (p *DiagramProcessor) BuildContext(blk domain.SieveBlock, doc block.ContainerView, _ map[string]bool) block.AIContext {
	src, _ := blk.Attrs["source"].(string)
	if strings.TrimSpace(src) == "" {
		return block.AIContext{}
	}
	return doc.NodeContext(blk.ID, p.fence(blk, src))
}

// DescribeJob returns a PlantUML render job, or nil. Mermaid renders client-side
// and is born COMPLETE — always nil. PlantUML dispatches whenever the block is
// renderable (mode == "render" AND non-empty source) — deliberately WITHOUT
// re-checking the renderedHash cache. DescribeJob only ever runs after an
// explicit claim (PENDING -> DISPATCHED in DispatchJobIfNeeded), and a claim is
// always intentional: either OnChange armed a genuinely stale block, or the user
// hit replay, which means "re-render regardless of the cache". The
// no-redundant-render guarantee lives entirely in OnChange (nothing arms PENDING
// when the hash already matches) — if DescribeJob repeated that check here, a
// claimed hash-matching block (the replay case) would return nil and RunJob's
// nil-job early-return would leave the block wedged in DISPATCHED forever, since
// nothing else settles its status.
func (p *DiagramProcessor) DescribeJob(jctx block.JobContext) *block.ProcessorJob {
	blk := jctx.Block
	if !p.isRenderable(*blk) {
		return nil
	}

	source, _ := blk.Attrs["source"].(string)
	effective := p.effectiveSource(source)
	hash := p.renderHash(effective)

	existingAsset, _ := blk.Attrs["svgAsset"].(string)
	uuid, id := jctx.UUID, blk.ID
	return &block.ProcessorJob{
		Category: block.CategoryDefault,
		Label:    "Rendering diagram…",
		Work: func() (any, error) {
			svg, err := p.svc.Plantuml.Render(effective)
			if err != nil {
				logger.Warn("diagram: plantuml render failed", "block", id, "err", err)
				return nil, err
			}
			ref, err := p.saveAsset(uuid, id, existingAsset, svg)
			if err != nil {
				logger.Warn("diagram: asset save failed", "block", id, "err", err)
				return nil, err
			}
			return ref, nil
		},
		// Apply runs only after Work succeeds, so the asset provably exists before
		// COMPLETE reaches the frontend — the status attr is the synchronization,
		// the renderer never polls. The framework writes the ERROR state on failure.
		Apply: func(result any, b *domain.SieveBlock) {
			b.Attrs["svgAsset"] = result.(string)
			b.Attrs["renderedHash"] = hash
			b.Attrs["status"] = block.BlockStatusComplete
		},
	}
}

// DrawingSource is what PlantUML is given for blk — the source DescribeJob would
// render — and false for a block DescribeJob would not render.
func (p *DiagramProcessor) DrawingSource(blk domain.SieveBlock) (string, bool) {
	if !p.isRenderable(blk) {
		return "", false
	}
	source, _ := blk.Attrs["source"].(string)
	return p.effectiveSource(source), true
}

// Drawn records on blk what DescribeJob's Apply records: the SVG kept at address,
// rendered from blk's current source.
func (p *DiagramProcessor) Drawn(blk *domain.SieveBlock, address string) {
	source, _ := blk.Attrs["source"].(string)
	blk.Attrs["svgAsset"] = address
	blk.Attrs["renderedHash"] = p.renderHash(p.effectiveSource(source))
	blk.Attrs["status"] = block.BlockStatusComplete
	blk.Attrs["error"] = ""
}

// NotDrawn records on blk the error state the framework writes when DescribeJob's
// render fails.
func (p *DiagramProcessor) NotDrawn(blk *domain.SieveBlock, err error) {
	blk.Attrs["status"] = block.BlockStatusError
	blk.Attrs["error"] = err.Error()
}

// isStyleableStartTag reports whether a lowercase @start<tag> diagram type is
// on the allowlist verified to accept the injected <style> preamble cleanly.
// Any other @start<tag> (such as salt, ditaa, dot, math, latex, jcckit, def, or
// unverified diagram families) passes through untouched so stock black-on-white
// beats broken legibility.
func (p *DiagramProcessor) isStyleableStartTag(tag string) bool {
	switch tag {
	case "uml", "mindmap", "wbs", "gantt", "json", "yaml", "nwdiag", "chen", "ebnf", "regex":
		return true
	default:
		return false
	}
}

// plantumlStyleTemplate is the verbatim PlantUML <style> preamble populated by
// DiagramProcessor.themePreamble. Ordering invariants:
//   - BackgroundColor transparent lives on document, never root (root clears
//     fills on description entities such as component and database).
//   - arrow appears after element because arrow inherits from element.
//   - title, header, footer, caption set LineColor transparent to suppress boxes.
const plantumlStyleTemplate = `<style>
document {
  BackgroundColor transparent
}
root {
  FontColor <text>
  FontName "<mono>"
  LineColor <textDim>
  HyperLinkColor <accentCyan>
}
title, header, footer, caption {
  BackgroundColor transparent
  LineColor transparent
  FontColor <text>
}
element {
  BackgroundColor <bgAlt>
  LineColor <accentPrimary>
  FontColor <text>
  LineThickness 1.5
}
group {
  BackgroundColor transparent
  LineColor <textDim>
  FontColor <text>
  LineThickness 1
  LineStyle 4
}
arrow {
  LineColor <textDim>
  FontColor <text>
  LineThickness 1
}
note, legend {
  BackgroundColor <bgAlt>
  LineColor <accentYellow>
  FontColor <text>
  LineThickness 1
}
sequenceDiagram {
  lifeline {
    LineColor <textDim>
    BackgroundColor <bgAlt>
  }
  box, group {
    BackgroundColor transparent
    LineColor <textDim>
    FontColor <text>
    LineThickness 1
    LineStyle 4
  }
  groupHeader, separator, reference, referenceHeader {
    BackgroundColor <bgAlt>
    LineColor <textDim>
    FontColor <text>
  }
}
activityDiagram {
  diamond {
    BackgroundColor <bgAlt>
    LineColor <accentCyan>
    FontColor <text>
  }
  circle {
    start { BackgroundColor <accentGreen>; LineColor <accentGreen> }
    stop { BackgroundColor <accentRed>; LineColor <accentRed> }
    end { BackgroundColor <accentRed>; LineColor <accentRed> }
  }
  bar { BackgroundColor <textDim>; LineColor <textDim> }
  swimlane { LineColor <textDim>; FontColor <text> }
  partition { BackgroundColor transparent; LineColor <textDim>; FontColor <text>; LineThickness 1; LineStyle 4 }
}
stateDiagram {
  circle {
    start { BackgroundColor <accentGreen>; LineColor <accentGreen> }
    end { BackgroundColor <accentRed>; LineColor <accentRed> }
  }
  diamond { BackgroundColor <bgAlt>; LineColor <accentCyan> }
}
timingDiagram {
  BackgroundColor transparent
  LineColor <textDim>
  FontColor <text>
  robust, concise, clock, binary, analog {
    BackgroundColor <bgAlt>
    LineColor <accentPrimary>
    FontColor <text>
  }
  highlight { BackgroundColor <bgAlt>; LineColor <accentYellow>; FontColor <text> }
}
mindmapDiagram, wbsDiagram {
  node {
    BackgroundColor <bgAlt>
    LineColor <accentPrimary>
    FontColor <text>
    LineThickness 1.5
  }
  :depth(0) { LineColor <accentPurple> }
  :depth(1) { LineColor <accentPrimary> }
  :depth(2) { LineColor <accentCyan> }
  :depth(3) { LineColor <accentGreen> }
}
ganttDiagram {
  task { BackgroundColor <bgAlt>; LineColor <accentPrimary>; FontColor <text> }
  milestone { BackgroundColor <accentPurple>; LineColor <accentPurple>; FontColor <text> }
  separator { BackgroundColor <bgAlt>; LineColor <textDim>; FontColor <text> }
  timeline { BackgroundColor transparent; LineColor <textDim>; FontColor <text> }
  closed { BackgroundColor <bg>; LineColor <textDim> }
}
jsonDiagram, yamlDiagram {
  node { BackgroundColor <bgAlt>; LineColor <accentPrimary>; FontColor <text> }
  highlight { BackgroundColor <bg>; FontColor <accentYellow> }
}
nwdiagDiagram {
  network { BackgroundColor <bgAlt>; LineColor <accentPrimary>; FontColor <text> }
  server { BackgroundColor <bgAlt>; LineColor <accentPrimary>; FontColor <text> }
  group { BackgroundColor transparent; LineColor <textDim>; FontColor <text>; LineThickness 1; LineStyle 4 }
}
</style>`

// effectiveSource is the actual render input sent to PlantUML: the active
// theme's <style> preamble injected into allowlisted diagram types so user
// directives later in the source override ours. Diagrams that declare !theme or
// use a non-allowlisted @start<tag> pass through untouched. Because the
// preamble is part of this string, it participates in renderHash, so a theme or
// font change invalidates cached renders.
func (p *DiagramProcessor) effectiveSource(source string) string {
	if p.hasThemeDirective(source) {
		return source
	}
	return p.injectPreamble(source, p.themePreamble())
}

type sourceLine struct {
	text    string
	lineEnd int
	nextPos int
	hasNL   bool
	hasCR   bool
}

// scanActiveLines walks source line by line, skipping blank lines, single-line
// ' comments, and /' ... '/ block comments opened at line start (or after a
// closing '/ on the same line), invoking fn for each remaining non-empty line.
// Iteration stops when fn returns false. Mid-line /' sequences (such as labels
// like "read/'write' access") do not enter block-comment state.
func (p *DiagramProcessor) scanActiveLines(source string, fn func(sourceLine) bool) {
	inBlock := false
	pos := 0
	for pos < len(source) {
		nl := strings.IndexByte(source[pos:], '\n')
		var lineEnd, nextPos int
		hasNL := nl >= 0
		if !hasNL {
			lineEnd = len(source)
			nextPos = len(source)
		} else {
			lineEnd = pos + nl
			nextPos = lineEnd + 1
		}
		hasCR := lineEnd > pos && source[lineEnd-1] == '\r'
		raw := source[pos:lineEnd]
		if hasCR {
			raw = raw[:len(raw)-1]
		}
		pos = nextPos

		rest := raw
		for {
			if inBlock {
				end := strings.Index(rest, "'/")
				if end < 0 {
					rest = ""
					break
				}
				rest = rest[end+2:]
				inBlock = false
				continue
			}
			trimmed := strings.TrimLeft(rest, " \t")
			if strings.HasPrefix(trimmed, "/'") {
				rest = trimmed[2:]
				inBlock = true
				continue
			}
			rest = strings.TrimSpace(trimmed)
			break
		}

		if rest == "" || strings.HasPrefix(rest, "'") {
			continue
		}
		if !fn(sourceLine{
			text:    rest,
			lineEnd: lineEnd,
			nextPos: nextPos,
			hasNL:   hasNL,
			hasCR:   hasCR,
		}) {
			return
		}
	}
}

// hasThemeDirective reports whether source contains an active (uncommented)
// !theme directive on any line, skipping single-line ' comments and /' ... '/
// block comments.
func (p *DiagramProcessor) hasThemeDirective(source string) bool {
	found := false
	p.scanActiveLines(source, func(line sourceLine) bool {
		if len(line.text) >= len("!theme") && strings.EqualFold(line.text[:len("!theme")], "!theme") {
			if len(line.text) == len("!theme") || line.text[len("!theme")] == ' ' || line.text[len("!theme")] == '\t' {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

// injectPreamble inserts preamble immediately after an allowlisted @start<tag>
// line (scanning past leading blank lines, ' comments, and /' ... '/ block
// comments), prepends it to bare UML sources with no @start directive, and
// returns non-allowlisted @start<tag> sources untouched.
func (p *DiagramProcessor) injectPreamble(source, preamble string) string {
	result := preamble + "\n" + source
	p.scanActiveLines(source, func(line sourceLine) bool {
		if len(line.text) >= len("@start") && strings.EqualFold(line.text[:len("@start")], "@start") {
			rest := line.text[len("@start"):]
			tagEnd := 0
			for tagEnd < len(rest) {
				c := rest[tagEnd]
				if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
					tagEnd++
				} else {
					break
				}
			}
			tag := strings.ToLower(rest[:tagEnd])
			if !p.isStyleableStartTag(tag) {
				result = source
				return false
			}
			if !line.hasNL {
				result = source + "\n" + preamble
				return false
			}
			eol := "\n"
			if line.hasCR {
				eol = "\r\n"
			}
			result = source[:line.nextPos] + preamble + eol + source[line.nextPos:]
		}
		return false
	})
	return result
}

// themePreamble maps the active theme's 11 tokens onto plantumlStyleTemplate.
// Every shipped theme populates all 11 keys; absent or blank keys fall back to
// dark or light defaults selected by isDarkTheme.
func (p *DiagramProcessor) themePreamble() string {
	vars := p.activeThemeVars()
	dark := p.isDarkTheme(vars)

	replacer := strings.NewReplacer(
		"<bg>", p.themeVar(vars, "bg", dark, "#1a1b26", "#ffffff"),
		"<bgAlt>", p.themeVar(vars, "bgAlt", dark, "#1e2030", "#f0f0f2"),
		"<text>", p.themeVar(vars, "text", dark, "#c0caf5", "#1a1b26"),
		"<textDim>", p.themeVar(vars, "textDim", dark, "#a9b1d6", "#4c566a"),
		"<mono>", p.singleFontName(p.themeVar(vars, "monoFont", dark, "monospace", "monospace")),
		"<accentPrimary>", p.themeVar(vars, "accentPrimary", dark, "#7aa2f7", "#2563eb"),
		"<accentCyan>", p.themeVar(vars, "accentCyan", dark, "#7dcfff", "#0891b2"),
		"<accentGreen>", p.themeVar(vars, "accentGreen", dark, "#9ece6a", "#16a34a"),
		"<accentYellow>", p.themeVar(vars, "accentYellow", dark, "#e0af68", "#ca8a04"),
		"<accentRed>", p.themeVar(vars, "accentRed", dark, "#f7768e", "#dc2626"),
		"<accentPurple>", p.themeVar(vars, "accentPurple", dark, "#bb9af7", "#7c3aed"),
	)
	return replacer.Replace(plantumlStyleTemplate)
}

// activeThemeVars fetches the current theme map, tolerating a nil State port
// (test doubles that construct DiagramProcessor without one).
func (p *DiagramProcessor) activeThemeVars() domain.ThemeVars {
	if p.svc.State == nil {
		return nil
	}
	return p.svc.State.ActiveThemeVars()
}

// isDarkTheme classifies the app theme from its background colour's relative
// luminance (threshold 0.5). A missing/unparseable bg is treated as dark — this
// app's default themes are dark. Its sole remaining job is choosing which
// generic constants themeVar falls back to when a specific key is absent.
func (p *DiagramProcessor) isDarkTheme(vars domain.ThemeVars) bool {
	lum, ok := p.relativeLuminance(vars["bg"])
	if !ok {
		return true
	}
	return lum < 0.5
}

// themeVar reads key from vars, falling back to darkFallback/lightFallback
// (selected by dark) when the key is absent or blank.
func (p *DiagramProcessor) themeVar(vars domain.ThemeVars, key string, dark bool, darkFallback, lightFallback string) string {
	if v, ok := vars[key]; ok && strings.TrimSpace(v) != "" {
		return v
	}
	if dark {
		return darkFallback
	}
	return lightFallback
}

// singleFontName reduces a CSS font-family stack (e.g. `"Cascadia Code",
// "JetBrains Mono", monospace`) to the one sanitised name PlantUML's FontName
// accepts — it has no fallback-list concept, and embedded quotes or <style>
// delimiters would otherwise break the emitted FontName "<mono>" line. An empty
// result falls back to "monospace".
func (p *DiagramProcessor) singleFontName(stack string) string {
	first := strings.SplitN(stack, ",", 2)[0]
	first = strings.Map(func(r rune) rune {
		switch r {
		case '"', '\'', '\r', '\n', ';', '{', '}', '<', '>':
			return -1
		}
		if r < 0x20 {
			return -1
		}
		return r
	}, first)
	first = strings.TrimSpace(first)
	if first == "" {
		return "monospace"
	}
	return first
}

// relativeLuminance parses a #RGB or #RRGGBB hex colour and returns its
// sRGB-weighted luminance in [0,1]. ok is false when the value is absent or not a
// parseable hex colour.
func (p *DiagramProcessor) relativeLuminance(raw string) (float64, bool) {
	h := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	if len(h) != 6 {
		return 0, false
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return 0, false
	}
	r := float64((v >> 16) & 0xff)
	g := float64((v >> 8) & 0xff)
	b := float64(v & 0xff)
	return (0.2126*r + 0.7152*g + 0.0722*b) / 255.0, true
}

// renderHash is the render cache key: a stable content hash of the effective
// source. Same source under the same theme → same hash → no re-render.
func (p *DiagramProcessor) renderHash(effective string) string {
	sum := sha256.Sum256([]byte(effective))
	return hex.EncodeToString(sum[:])
}

// saveAsset persists the rendered SVG as an asset of the container uuid and returns its absolute sieve address (sieve://{uuid}/{key}). When existingKey names an
// asset of this document, its key is reused verbatim, so repeated renders and
// theme switches overwrite that asset rather than accumulating files; a key held
// by another document is never written to.
func (p *DiagramProcessor) saveAsset(uuid, blockID, existingKey string, data []byte) (string, error) {
	assetID := ident.New() + ".svg"
	self := domain.NewContainerAddress(uuid)
	if addr, err := domain.ResolveAssetReference(existingKey, self); err == nil && addr.Container == self.Container {
		assetID = addr.Leaf
	}

	asset, err := p.svc.Assets.Save(uuid, assetID, data)
	if err != nil {
		return "", err
	}

	return domain.NewLeafAddress(uuid, asset.Key()).String(), nil
}

func (p *DiagramProcessor) MarkdownRepresentation(blk domain.SieveBlock, _ string) string {
	src, _ := blk.Attrs["source"].(string)
	src = strings.TrimSpace(src)
	if src == "" {
		return ""
	}
	return p.fence(blk, src)
}

// fence wraps source in a code fence whose language follows the block's engine
// (empty diagramType → mermaid, the legacy default).
func (p *DiagramProcessor) fence(blk domain.SieveBlock, src string) string {
	lang, _ := blk.Attrs["diagramType"].(string)
	if strings.TrimSpace(lang) == "" {
		lang = "mermaid"
	}
	return "```" + lang + "\n" + src + "\n```"
}

// DiagramSourceLocator names a diagram's one segment, its script. A title the
// diagram carries is not text: no renderer shows it, so nothing finds it.
const DiagramSourceLocator = "source"

// diagramLocator mints and reads a diagram's {slot, hash} locator — the
// shared slottedLocator (slotted_locator.go), which every kind whose reading
// is its stored bytes verbatim uses the same way.
var diagramLocator = slottedLocator{Kind: "diagram"}

// mintLocator builds the locator for slot: the slot name and a digest of the
// bytes currently read out of it.
func (p *DiagramProcessor) mintLocator(slot, text string) string {
	return diagramLocator.Mint(slot, text)
}

// slotText returns blk's current stored text for slot, and whether slot is
// one this processor has ever minted a locator for. source is the only one;
// naming anything else is a locator this processor never made.
func (p *DiagramProcessor) slotText(blk *domain.SieveBlock, slot string) (string, bool) {
	if slot == DiagramSourceLocator {
		return p.RawContent(*blk), true
	}
	return "", false
}

// readLocator answers which slot locator names and whether it still names
// that slot's CURRENT bytes, given blk's live payload.
func (p *DiagramProcessor) readLocator(blk *domain.SieveBlock, locator string) (slot, text string, err error) {
	return diagramLocator.Read(locator, func(slot string) (string, bool) { return p.slotText(blk, slot) })
}

// NormalisedText makes a diagram a TextBearer. Its script is CODE, not prose —
// a spell checker reads neither, and says so by class rather than by naming the
// kind. The segment is the stored bytes verbatim, under a locator minted from
// its slot and bytes (mintLocator).
//
// The script is handed out whichever mode the diagram is in: the renderer of one
// showing its picture shows the script while a match in it is current.
func (p *DiagramProcessor) NormalisedText(blk *domain.SieveBlock) []domain.TextSegment {
	if blk == nil {
		return nil
	}
	source := p.RawContent(*blk)
	return []domain.TextSegment{{
		Locator: p.mintLocator(DiagramSourceLocator, source),
		Text:    source,
		Class:   domain.TextClassCode,
	}}
}

// UpdateText makes a diagram a TextUpdater: its script is writable. THE WRITE LANDS
// ON THE SCRIPT ATTR ITSELF, never on the block's serialized YAML form: the
// splice happens here, in Go memory, before Serialize ever runs, so the
// inner-fence protection Serialize applies (4-space indent + forced literal
// style, fencedblock.SerializeYaml) sees the edited script exactly as it
// would see any other — see TestDiagram_RoundTripKeepsInnerFenceInsideTheBlock
// and this file's own UpdateText round-trip case (diagram_processor_test.go)
// for a replacement that itself contains a ``` fence.
//
// A DIAGRAM HAS NO PARSE: a segment's reading IS the stored bytes of the slot
// its locator names, so a resolved run addresses those bytes directly and a
// write is one splice. The batch mechanics — validate every edit against its
// slot's current text, splice back to front, all-or-nothing — are
// identityTextEditor's (identity_text_editor.go), shared with code, the
// other kind whose reading is its stored bytes.
func (p *DiagramProcessor) UpdateText(blk *domain.SieveBlock, edits []domain.TextEdit) error {
	if blk == nil {
		return fmt.Errorf("%w: diagram: no block to update", block.ErrTextMalformed)
	}
	if len(edits) == 0 {
		return nil
	}
	editor := identityTextEditor{Kind: "diagram", ReadLocator: func(locator string) (string, string, error) {
		return p.readLocator(blk, locator)
	}}
	finalText, err := editor.Apply(edits)
	if err != nil {
		return err
	}
	if blk.Attrs == nil {
		blk.Attrs = map[string]interface{}{}
	}
	for slot, text := range finalText {
		blk.Attrs[slot] = text
	}
	return nil
}

// RawContent returns the source text this block was built from (block.RawContenter).
func (p *DiagramProcessor) RawContent(blk domain.SieveBlock) string {
	src, _ := blk.Attrs["source"].(string)
	return src
}
