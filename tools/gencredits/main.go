// Command gencredits regenerates third-party-licenses.json at the repo root:
// the full inventory of third-party components Sieve redistributes, with
// license ids, copyright lines, and license texts. The artifact is go:embed'ed
// (embeds.go) and rendered in the help dialog's "Open source licenses"
// section — it is generated, never hand-edited.
//
// Run from the repo root (network needed on first run to fetch go-licenses):
//
//	nix develop -c go run ./tools/gencredits
//
// Sources merged:
//   - Go modules statically compiled into any shipped binary — the union over
//     every BuildTarget (go-licenses report/save)
//   - npm packages bundled into frontend/src/static/vendor/ — enumerated from
//     esbuild --metafile output for each bundle entry, plus the dist-copied
//     libraries (mermaid, panzoom) and build-time-shipped CSS (tailwind)
//   - bundled binaries no bundler enumerates: the webfonts under static/fonts
//     and the compiled Java tree-sitter grammar under static/vendor, each
//     credited from the license text committed beside it
//   - the spelling word lists embedded from sieve/services/spelldata, credited
//     the same way
//   - fixed entries: the Go standard library/runtime, and system-runtime
//     courtesy mentions (WebKitGTK) that carry no bundling obligation
package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Entry is one credited component in the generated artifact.
type Entry struct {
	Name      string `json:"name"`
	Version   string `json:"version,omitempty"`
	License   string `json:"license"`
	Copyright string `json:"copyright,omitempty"`
	Source    string `json:"source"` // "go" | "npm" | "runtime" | "system"
	Note      string `json:"note,omitempty"`
	Text      string `json:"text,omitempty"`
}

// Artifact is the top-level shape of third-party-licenses.json.
type Artifact struct {
	Generated string  `json:"generated"`
	Entries   []Entry `json:"entries"`
}

// copyleft license ids that must fail the run if they appear in a bundled
// (non-system) entry — the sanity gate from issue #58.
var copyleftPattern = regexp.MustCompile(`(?i)\b(GPL|AGPL|SSPL|EUPL|OSL)\b`)

// Generator owns the repo paths and the collection passes.
type Generator struct {
	repoRoot    string
	frontendDir string
	scratchDir  string
}

func main() {
	root, err := os.Getwd()
	if err != nil {
		fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		fatal(fmt.Errorf("run from the repo root (go.mod not found in %s)", root))
	}
	scratch, err := os.MkdirTemp("", "gencredits-*")
	if err != nil {
		fatal(err)
	}
	defer os.RemoveAll(scratch)

	g := &Generator{
		repoRoot:    root,
		frontendDir: filepath.Join(root, "frontend"),
		scratchDir:  scratch,
	}
	if err := g.Run(); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "gencredits:", err)
	os.Exit(1)
}

// Run executes all collection passes and writes the artifact.
func (g *Generator) Run() error {
	var entries []Entry

	goEntries, err := g.collectGoModules()
	if err != nil {
		return fmt.Errorf("go modules: %w", err)
	}
	entries = append(entries, goEntries...)

	npmEntries, err := g.collectNpmPackages()
	if err != nil {
		return fmt.Errorf("npm packages: %w", err)
	}
	entries = append(entries, npmEntries...)

	fixed, err := g.fixedEntries()
	if err != nil {
		return fmt.Errorf("fixed entries: %w", err)
	}
	entries = append(entries, fixed...)

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Source != entries[j].Source {
			return entries[i].Source < entries[j].Source
		}
		return entries[i].Name < entries[j].Name
	})

	if err := g.copyleftGate(entries); err != nil {
		return err
	}

	artifact := Artifact{
		Generated: "by tools/gencredits — do not edit; regenerate with: nix develop -c go run ./tools/gencredits",
		Entries:   entries,
	}
	out, err := json.MarshalIndent(artifact, "", "  ")
	if err != nil {
		return err
	}
	outPath := filepath.Join(g.repoRoot, "third-party-licenses.json")
	if err := os.WriteFile(outPath, append(out, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("gencredits: wrote %s (%d entries)\n", outPath, len(entries))
	return nil
}

// copyleftGate fails the run if any bundled entry carries a copyleft license.
// System-runtime mentions (dynamically linked, not redistributed) are exempt.
func (g *Generator) copyleftGate(entries []Entry) error {
	for _, e := range entries {
		if e.Source == "system" {
			continue
		}
		if copyleftPattern.MatchString(e.License) && !strings.Contains(e.License, "LGPL-exception") {
			return fmt.Errorf("copyleft license %q on bundled component %q — needs a licensing decision before shipping", e.License, e.Name)
		}
	}
	return nil
}

// ---- Go modules ----

// BuildTarget is one shipped binary's package-resolution environment. go-licenses
// loads packages with go/packages, which honours GOOS, GOARCH, CGO_ENABLED and
// the -tags in GOFLAGS, so a target's package set is resolved by build
// constraints alone: nothing is compiled and no foreign toolchain is needed.
type BuildTarget struct {
	GOOS   string
	GOARCH string
	Cgo    bool
	Tags   []string
}

// shippedTargets is every binary Sieve releases, with the tags its build passes:
// `wails3 build` and the nix package both build with production. A module
// imported from only one target's files is still redistributed.
var shippedTargets = []BuildTarget{
	{GOOS: "linux", GOARCH: "amd64", Cgo: true, Tags: []string{"production"}},
	{GOOS: "darwin", GOARCH: "arm64", Cgo: true, Tags: []string{"production"}},
	{GOOS: "darwin", GOARCH: "amd64", Cgo: true, Tags: []string{"production"}},
}

// Name identifies the target in scratch paths and error messages.
func (t BuildTarget) Name() string {
	return t.GOOS + "-" + t.GOARCH + "-" + strings.Join(t.Tags, "+")
}

// Env returns the environment overrides that make the go tool resolve this
// target's package set. GOFLAGS is replaced outright so an ambient value cannot
// leak host tags into the resolution.
func (t BuildTarget) Env() []string {
	cgo := "0"
	if t.Cgo {
		cgo = "1"
	}
	return []string{
		"GOOS=" + t.GOOS,
		"GOARCH=" + t.GOARCH,
		"CGO_ENABLED=" + cgo,
		"GOFLAGS=-tags=" + strings.Join(t.Tags, ","),
	}
}

// Library is one go-licenses report row: a package path, its license id, and the
// directory of the target run whose `save` holds its license text.
type Library struct {
	Name    string
	License string
	TextDir string
}

// LibrarySet is the union of the libraries reported across targets, keyed by
// package path.
type LibrarySet map[string]Library

// Add merges one target's go-licenses report. Rows are `library,url,license`;
// malformed rows and Sieve's own packages are skipped, and a library already in
// the set keeps its first row, so the result is the same whatever order targets
// are visited in as long as that order is fixed.
func (s LibrarySet) Add(report, textDir string) {
	for _, line := range strings.Split(strings.TrimSpace(report), "\n") {
		parts := strings.Split(line, ",")
		if len(parts) != 3 || parts[0] == "sieve" {
			continue
		}
		if _, ok := s[parts[0]]; !ok {
			s[parts[0]] = Library{Name: parts[0], License: parts[2], TextDir: textDir}
		}
	}
}

// Sorted returns the libraries in name order.
func (s LibrarySet) Sorted() []Library {
	out := make([]Library, 0, len(s))
	for _, l := range s {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// GoLicenses is a pinned go-licenses binary, built once for the host.
type GoLicenses struct {
	binary string
	dir    string
}

// NewGoLicenses installs the pinned go-licenses into scratchDir. It is built for
// the host with CGO disabled so it links statically — the nix dev shell's glibc
// paths make dynamically linked artifacts unexecutable (same root cause as the
// CGO_ENABLED=0 rule for go test). Running the binary afterwards lets a target's
// environment apply to package loading without applying to building the tool.
func NewGoLicenses(repoRoot, scratchDir string) (*GoLicenses, error) {
	cmd := exec.Command("go", "install", "github.com/google/go-licenses@v1.6.0")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOBIN="+scratchDir)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("building go-licenses: %w", err)
	}
	return &GoLicenses{binary: filepath.Join(scratchDir, "go-licenses"), dir: repoRoot}, nil
}

// Run invokes go-licenses against `./...` as resolved for the target.
func (l *GoLicenses) Run(target BuildTarget, args ...string) (string, error) {
	cmd := exec.Command(l.binary, args...)
	cmd.Dir = l.dir
	cmd.Env = append(os.Environ(), target.Env()...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go-licenses %s (%s): %w", strings.Join(args, " "), target.Name(), err)
	}
	return string(out), nil
}

// collectGoModules runs go-licenses report (library/license id) and save
// (license texts) for every shipped target, unions the libraries, and joins them
// with the build list's versions.
func (g *Generator) collectGoModules() ([]Entry, error) {
	tool, err := NewGoLicenses(g.repoRoot, g.scratchDir)
	if err != nil {
		return nil, err
	}

	libraries := LibrarySet{}
	for _, target := range shippedTargets {
		report, err := tool.Run(target, "report", "./...")
		if err != nil {
			return nil, err
		}
		savePath := filepath.Join(g.scratchDir, "go-license-texts", target.Name())
		if _, err := tool.Run(target, "save", "./...", "--save_path="+savePath, "--force"); err != nil {
			return nil, err
		}
		libraries.Add(report, savePath)
	}

	versions, err := g.moduleVersions()
	if err != nil {
		return nil, err
	}

	var entries []Entry
	for _, lib := range libraries.Sorted() {
		text := readLicenseFile(filepath.Join(lib.TextDir, lib.Name))
		entries = append(entries, Entry{
			Name:      lib.Name,
			Version:   versions.of(lib.Name),
			License:   lib.License,
			Copyright: copyrightLine(text),
			Source:    "go",
			Text:      text,
		})
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("go-licenses report produced no modules")
	}
	return entries, nil
}

// ModuleVersions answers what version of a module a LIBRARY belongs to.
// go-licenses reports libraries — `golang.org/x/net/html` — and the version is a
// property of the module above them, so the answer is the longest module path
// that prefixes the library's.
//
// The versions come from `go list -m`, which reads the build list, NOT from the
// license URL in go-licenses' own report: resolving a vanity import path to a
// repository needs the network, and the build list is the same answer on every
// machine, with or without one.
type ModuleVersions map[string]string

// of returns the version of the module `library` belongs to, or "" when the build
// list names none.
func (m ModuleVersions) of(library string) string {
	best := ""
	for path := range m {
		if len(path) <= len(best) {
			continue
		}
		if library == path || strings.HasPrefix(library, path+"/") {
			best = path
		}
	}
	return m[best]
}

// moduleVersions reads the build list. `-e` so a module the list cannot load
// does not fail the whole run; its version is simply absent.
func (g *Generator) moduleVersions() (ModuleVersions, error) {
	cmd := exec.Command("go", "list", "-m", "-e", "-f", "{{.Path}} {{.Version}}", "all")
	cmd.Dir = g.repoRoot
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list -m all: %w", err)
	}
	versions := ModuleVersions{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		path, version, ok := strings.Cut(line, " ")
		if !ok || version == "" {
			continue
		}
		versions[path] = version
	}
	if len(versions) == 0 {
		return nil, fmt.Errorf("go list -m all produced no versioned modules")
	}
	return versions, nil
}

// ---- npm packages ----

// bundleEntry mirrors the esbuild invocations in frontend/package.json's
// bundle:* scripts; the metafile of each tells us exactly which packages ship.
type bundleEntry struct {
	entry string
	args  []string
}

func (g *Generator) collectNpmPackages() ([]Entry, error) {
	bundles := []bundleEntry{
		{entry: "tiptap-bundle-entry.js", args: []string{"--format=iife", "--global-name=TipTap"}},
		{entry: "htmx-bundle-entry.js", args: nil},
		{entry: "node_modules/js-yaml/dist/js-yaml.mjs", args: []string{"--format=iife", "--global-name=jsyaml"}},
		{entry: "prettier-bundle-entry.js", args: []string{"--format=esm"}},
	}

	pkgs := map[string]string{} // name -> note
	for _, b := range bundles {
		names, err := g.metafilePackages(b)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			pkgs[n] = ""
		}
	}
	// Dist-copied vendor files (bundle:mermaid / bundle:panzoom cp commands).
	pkgs["mermaid"] = "prebuilt distribution (mermaid.min.js); bundles its own dependencies under their respective permissive licenses"
	pkgs["@panzoom/panzoom"] = "prebuilt distribution (panzoom.min.js)"
	// Build-time CSS whose generated output ships.
	pkgs["tailwindcss"] = "build-time: generated utility CSS ships (tailwind.css); preflight is based on modern-normalize (MIT)"

	var entries []Entry
	for name, note := range pkgs {
		e, err := g.npmEntry(name, note)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// metafilePackages runs the bundle's esbuild invocation with --metafile and
// returns the node_modules package names that were pulled into the output.
func (g *Generator) metafilePackages(b bundleEntry) ([]string, error) {
	metaPath := filepath.Join(g.scratchDir, "meta-"+filepath.Base(b.entry)+".json")
	args := append([]string{"esbuild", b.entry, "--bundle", "--minify",
		"--metafile=" + metaPath, "--outfile=" + os.DevNull}, b.args...)
	cmd := exec.Command("npx", args...)
	cmd.Dir = g.frontendDir
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("esbuild metafile for %s: %w", b.entry, err)
	}

	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, err
	}
	var meta struct {
		Inputs map[string]json.RawMessage `json:"inputs"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, err
	}
	pkgRe := regexp.MustCompile(`node_modules/((?:@[^/]+/)?[^/]+)/`)
	seen := map[string]bool{}
	var names []string
	for input := range meta.Inputs {
		if m := pkgRe.FindStringSubmatch(input); m != nil && !seen[m[1]] {
			seen[m[1]] = true
			names = append(names, m[1])
		}
	}
	return names, nil
}

// licenseOverrides fills in packages whose npm manifest omits the license
// field but whose upstream license is documented.
var licenseOverrides = map[string]struct{ id, note string }{
	"htmx-ext-sse": {"0BSD", "license field absent from the npm package; licensed 0BSD upstream (bigskysoftware/htmx-extensions)"},
}

// npmEntry reads a package's manifest and license file from node_modules.
func (g *Generator) npmEntry(name, note string) (Entry, error) {
	dir := filepath.Join(g.frontendDir, "node_modules", filepath.FromSlash(name))
	raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return Entry{}, fmt.Errorf("%s: %w", name, err)
	}
	var manifest struct {
		Version string `json:"version"`
		License string `json:"license"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return Entry{}, fmt.Errorf("%s: %w", name, err)
	}
	if manifest.License == "" {
		if known, ok := licenseOverrides[name]; ok {
			manifest.License = known.id
			if note == "" {
				note = known.note
			}
		} else {
			manifest.License = "see package"
		}
	}
	text := readLicenseFile(dir)
	if text == "" && note == "" {
		note = "license text not shipped inside the npm package"
	}
	return Entry{
		Name:      name,
		Version:   manifest.Version,
		License:   manifest.License,
		Copyright: copyrightLine(text),
		Source:    "npm",
		Note:      note,
		Text:      text,
	}, nil
}

// ---- fixed entries ----

func (g *Generator) fixedEntries() ([]Entry, error) {
	gorootOut, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return nil, err
	}
	goLicense, err := goStdlibLicense(strings.TrimSpace(string(gorootOut)))
	if err != nil {
		return nil, err
	}
	// Version from go.mod's `go` directive, NOT the local toolchain
	// (go env GOVERSION): the artifact must be byte-identical wherever it is
	// regenerated — the CI staleness gate diffs a fresh regen against the
	// committed file, and toolchains differ between the nix flake and CI.
	goDirective, err := g.goModDirective()
	if err != nil {
		return nil, err
	}

	bundled, err := g.bundledFontEntries()
	if err != nil {
		return nil, err
	}
	grammar, err := g.javaGrammarEntry()
	if err != nil {
		return nil, err
	}
	bundled = append(bundled, grammar)
	wordLists, err := g.wordListEntries()
	if err != nil {
		return nil, err
	}
	bundled = append(bundled, wordLists...)

	return append([]Entry{
		{
			Name:      "Go standard library & runtime",
			Version:   goDirective,
			License:   "BSD-3-Clause",
			Copyright: copyrightLine(goLicense),
			Source:    "runtime",
			Note:      "statically compiled into the Sieve binary",
			Text:      goLicense,
		},
		{
			Name:    "WebKitGTK",
			License: "LGPL-2.1 / BSD-2-Clause",
			Source:  "system",
			Note:    "dynamically linked system library (webkit2gtk-4.1); not distributed with Sieve — credited as the rendering runtime",
		},
		{
			Name:    "Theme palettes",
			License: "n/a (colour values)",
			Source:  "system",
			Note:    "bundled themes are original palettes inspired by Catppuccin, Gruvbox, Monokai, Darcula, and Tokyo Night; no third-party code is included",
		},
	}, bundled...), nil
}

// javaGrammarPackage is the npm package the shipped Java grammar is built from.
const javaGrammarPackage = "tree-sitter-java-orchard"

// javaGrammarEntry credits the compiled Java grammar Sieve ships as
// frontend/src/static/vendor/tree-sitter-java_orchard.wasm.
//
// The grammar is a devDependency of prettier-plugin-java, so npm never installs
// it; the plugin copies the built .wasm into its own dist/ and bundle:prettier
// copies it from there. esbuild never reads it either — the plugin locates it at
// runtime with new URL(…, import.meta.url) — so no metafile can name it and the
// npm pass cannot see it. Both halves are therefore read from what is on disk:
// the version from the plugin's pin, so a plugin upgrade that changes grammars
// changes this entry and CI's staleness gate catches it, and the license text
// from the copy committed beside the wasm.
func (g *Generator) javaGrammarEntry() (Entry, error) {
	version, err := g.pinnedJavaGrammarVersion()
	if err != nil {
		return Entry{}, err
	}
	licensePath := filepath.Join(g.frontendDir, "src", "static", "vendor", "tree-sitter-java_orchard-MIT.txt")
	raw, err := os.ReadFile(licensePath)
	if err != nil {
		return Entry{}, fmt.Errorf("reading bundled Java grammar license: %w", err)
	}
	return Entry{
		Name:      javaGrammarPackage,
		Version:   version,
		License:   "MIT",
		Copyright: copyrightLine(string(raw)),
		Source:    "bundled",
		Note: "compiled tree-sitter grammar (tree-sitter-java_orchard.wasm), embedded in the binary and " +
			"served from /static/vendor; instantiated by prettier-plugin-java to format Java. " +
			"License shipped alongside at static/vendor/tree-sitter-java_orchard-MIT.txt",
		Text: string(raw),
	}, nil
}

// pinnedJavaGrammarVersion reads the grammar version out of
// prettier-plugin-java's devDependencies. Only an exact version is accepted: a
// range names no single grammar, and crediting one we cannot prove we shipped
// is worse than failing the regen.
func (g *Generator) pinnedJavaGrammarVersion() (string, error) {
	path := filepath.Join(g.frontendDir, "node_modules", "prettier-plugin-java", "package.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading prettier-plugin-java manifest: %w", err)
	}
	var manifest struct {
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return "", fmt.Errorf("parsing prettier-plugin-java manifest: %w", err)
	}
	pin, ok := manifest.DevDependencies[javaGrammarPackage]
	if !ok {
		return "", fmt.Errorf("prettier-plugin-java no longer pins %s: find where its shipped grammar comes from and credit that", javaGrammarPackage)
	}
	if !regexp.MustCompile(`^\d+\.\d+\.\d+`).MatchString(pin) {
		return "", fmt.Errorf("prettier-plugin-java pins %s as %q, not an exact version: the shipped grammar cannot be identified", javaGrammarPackage, pin)
	}
	return pin, nil
}

// bundledFontEntries credits the self-hosted webfaces in frontend/src/static/fonts.
// Each license text is read from the copy that SHIPS with the font rather than
// embedded here, so the credited text and the distributed text cannot drift —
// the OFL requires the license to travel with the font, so that copy has to
// exist regardless.
//
// Versions track the nixpkgs packages the woff2 files were converted from
// (woff2_compress); bump them here when the committed files are refreshed.
func (g *Generator) bundledFontEntries() ([]Entry, error) {
	fonts := []struct{ name, version, copyright, note, license string }{
		{
			name: "JetBrains Mono", version: "2.304",
			copyright: "Copyright 2020 The JetBrains Mono Project Authors (https://github.com/JetBrains/JetBrainsMono)",
			note:      "variable webfont (roman + italic); editor and mono face for 12 of the 13 bundled themes",
			license:   "JetBrainsMono-OFL.txt",
		},
		{
			name: "Cascadia Code", version: "2407.24",
			copyright: "Copyright (c) 2019 - Present, Microsoft Corporation",
			note:      "four static faces (regular/bold/italic/bold-italic; upstream publishes no variable build); first choice of the default theme",
			license:   "CascadiaCode-OFL.txt",
		},
		{
			name: "Fira Code", version: "6.2",
			copyright: "Copyright (c) 2014, The Fira Code Project Authors (https://github.com/tonsky/FiraCode)",
			note:      "variable webfont; the second mono fallback every bundled theme names",
			license:   "FiraCode-OFL.txt",
		},
		{
			name: "Inter", version: "4.1",
			copyright: "Copyright (c) 2016 The Inter Project Authors (https://github.com/rsms/inter)",
			note:      "variable webfont (roman + italic); self-hosted in place of the former Google Fonts fetch",
			license:   "Inter-OFL.txt",
		},
		{
			name: "Source Code Pro", version: "2.042",
			copyright: "© 2023 Adobe (http://www.adobe.com/), with Reserved Font Name 'Source'. All Rights Reserved. Source is a trademark of Adobe in the United States and/or other countries.",
			note:      "four static faces (regular/bold/italic/bold-italic; upstream publishes no variable build); monospace option in the font settings",
			license:   "SourceCodePro-OFL.txt",
		},
		{
			name: "IBM Plex Mono", version: "2.005",
			copyright: `Copyright © 2017 IBM Corp. with Reserved Font Name "Plex"`,
			note:      "four static faces (regular/bold/italic/bold-italic; upstream publishes no variable build); monospace option in the font settings",
			license:   "IBMPlexMono-OFL.txt",
		},
		{
			name: "Inconsolata", version: "3.001",
			copyright: "Copyright 2006 The Inconsolata Project Authors (https://github.com/cyrealtype/Inconsolata)",
			note:      "variable webfont, normal style only (upstream ships no italic); monospace option in the font settings",
			license:   "Inconsolata-OFL.txt",
		},
		{
			name: "IBM Plex Sans", version: "3.000",
			copyright: `Copyright © 2017 IBM Corp. with Reserved Font Name "Plex"`,
			note:      "variable webfont (roman + italic); sans option in the font settings",
			license:   "IBMPlexSans-OFL.txt",
		},
		{
			name: "Source Sans 3", version: "3.052",
			copyright: "Copyright 2010-2024 Adobe (http://www.adobe.com/), with Reserved Font Name 'Source'. All Rights Reserved. Source is a trademark of Adobe in the United States and/or other countries.",
			note:      "variable webfont (roman + italic); sans option in the font settings",
			license:   "SourceSans3-OFL.txt",
		},
		{
			name: "IBM Plex Serif", version: "1.000",
			copyright: `Copyright © 2017 IBM Corp. with Reserved Font Name "Plex"`,
			note:      "variable webfont (roman + italic); serif option in the font settings",
			license:   "IBMPlexSerif-OFL.txt",
		},
		{
			name: "Source Serif Pro", version: "3.001",
			copyright: "Copyright 2014 - 2023 Adobe (http://www.adobe.com/), with Reserved Font Name ‘Source’. All Rights Reserved. Source is a trademark of Adobe in the United States and/or other countries.",
			note:      "variable webfont (roman + italic); serif option in the font settings. nixpkgs's source-serif-pro tops out at 3.001, the last release before the project's 4.x rebrand to \"Source Serif 4\"",
			license:   "SourceSerifPro-OFL.txt",
		},
		{
			name: "Merriweather", version: "2.200",
			copyright: `Copyright 2016 The Merriweather Project Authors (https://github.com/EbenSorkin/Merriweather), with Reserved Font Name "Merriweather".`,
			note:      "variable webfont (roman + italic; 3-axis build: optical size + width + weight); serif option in the font settings",
			license:   "Merriweather-OFL.txt",
		},
	}

	entries := make([]Entry, 0, len(fonts))
	for _, f := range fonts {
		raw, err := os.ReadFile(filepath.Join(g.repoRoot, "frontend", "src", "static", "fonts", f.license))
		if err != nil {
			return nil, fmt.Errorf("reading bundled font license %s: %w", f.license, err)
		}
		entries = append(entries, Entry{
			Name:      f.name,
			Version:   f.version,
			License:   "OFL-1.1",
			Copyright: f.copyright,
			Source:    "bundled",
			Note:      f.note + "; embedded in the binary and served from /static/fonts, license shipped alongside at static/fonts/" + f.license,
			Text:      string(raw),
		})
	}
	return entries, nil
}

// wordListEntries credits the spelling word lists SpellService embeds from
// sieve/services/spelldata, each from the license text committed beside it.
func (g *Generator) wordListEntries() ([]Entry, error) {
	lists := []struct{ name, version, license, copyright, note, text string }{
		{
			name: "SymSpell English frequency word list", license: "MIT",
			copyright: "Copyright (c) 2022 Wolf Garbe",
			note:      "spelling word list (en-80k.txt), embedded in the binary",
			text:      "en-80k-LICENSE.txt",
		},
		{
			name: "VarCon spelling variants", version: "2020.12.07", license: "SCOWL (permissive)",
			copyright: "Copyright 2000-2019 by Kevin Atkinson; Copyright 2016 by Benjamin Titze; Copyright 1993, Geoff Kuenning",
			note:      "British, Canadian and Australian spellings generated from VarCon (en-variants.txt), embedded in the binary",
			text:      "en-variants-LICENSE.txt",
		},
	}
	entries := make([]Entry, 0, len(lists))
	for _, l := range lists {
		raw, err := os.ReadFile(filepath.Join(g.repoRoot, "sieve", "services", "spelldata", l.text))
		if err != nil {
			return nil, fmt.Errorf("reading word list license %s: %w", l.text, err)
		}
		entries = append(entries, Entry{
			Name:      l.name,
			Version:   l.version,
			License:   l.license,
			Copyright: l.copyright,
			Source:    "bundled",
			Note:      l.note,
			Text:      string(raw),
		})
	}
	return entries, nil
}

// goModDirective returns the `go` directive from the repo's go.mod (e.g.
// "go1.25.0"), the minimum language version the binary is built against.
func (g *Generator) goModDirective() (string, error) {
	raw, err := os.ReadFile(filepath.Join(g.repoRoot, "go.mod"))
	if err != nil {
		return "", err
	}
	m := regexp.MustCompile(`(?m)^go\s+(\S+)`).FindSubmatch(raw)
	if m == nil {
		return "", fmt.Errorf("no go directive in go.mod")
	}
	return "go" + string(m[1]), nil
}

// ---- shared helpers ----

//go:embed go-license.txt
var vendoredGoLicense string

// goStdlibLicense returns the Go standard library's license text.
//
// It reads $GOROOT/LICENSE and NOTHING ELSE. It must never fall back to walking
// GOROOT: the tree contains ~20 other LICENSE files belonging to vendored
// dependencies, and the shallowest of them is
// src/crypto/internal/boring/LICENSE — BoringSSL's, which is largely OpenSSL's.
// That is exactly the bug this replaced: the nix Go package strips the
// top-level $GOROOT/LICENSE, so a walk picked BoringSSL and the shipped credits
// dialog told users the Go runtime was under OpenSSL terms. CI, using the
// official tarball, produced the correct text — so the two disagreed and the
// staleness gate failed, which is the gate working as designed.
//
// When $GOROOT/LICENSE is absent (nix), fall back to the vendored copy so the
// generator still runs in the project's own dev shell. When it IS present, the
// two must agree — a mismatch means Go relicensed or the vendored copy drifted,
// and silently preferring either would be wrong.
func goStdlibLicense(goroot string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(goroot, "LICENSE"))
	if err != nil {
		if os.IsNotExist(err) {
			return vendoredGoLicense, nil // nix and friends: no top-level LICENSE
		}
		return "", fmt.Errorf("read $GOROOT/LICENSE: %w", err)
	}
	if got := string(raw); got != vendoredGoLicense {
		return "", fmt.Errorf("$GOROOT/LICENSE does not match tools/gencredits/go-license.txt — "+
			"Go may have relicensed, or the vendored copy has drifted; reconcile them by hand "+
			"(goroot=%s, %d bytes vs %d)", goroot, len(got), len(vendoredGoLicense))
	}
	return string(raw), nil
}

// readLicenseFile finds the first LICENSE/LICENCE/COPYING file under dir
// (walking subdirectories, shallowest match first) and returns its contents.
// Used for MODULE directories, where a nested license is the module's own.
// Deliberately NOT used for GOROOT — see goStdlibLicense.
func readLicenseFile(dir string) string {
	nameRe := regexp.MustCompile(`(?i)^([a-z-]*licen[cs]e[a-z._-]*|copying([._-].*)?)$`)
	var candidates []string
	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		if nameRe.MatchString(info.Name()) {
			candidates = append(candidates, path)
		}
		return nil
	})
	if len(candidates) == 0 {
		return ""
	}
	sort.Slice(candidates, func(i, j int) bool {
		di := strings.Count(candidates[i], string(os.PathSeparator))
		dj := strings.Count(candidates[j], string(os.PathSeparator))
		if di != dj {
			return di < dj
		}
		return candidates[i] < candidates[j]
	})
	raw, err := os.ReadFile(candidates[0])
	if err != nil {
		return ""
	}
	return string(raw)
}

// copyrightLine pulls the first "Copyright ..." line out of a license text.
func copyrightLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(strings.TrimLeft(line, "/#*- \t"))
		if strings.HasPrefix(trimmed, "Copyright") {
			return trimmed
		}
	}
	return ""
}
