package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The bug this pins: readLicenseFile walks a whole tree and takes the shallowest
// LICENSE. GOROOT contains ~20 of them belonging to vendored dependencies, and on
// a toolchain that omits the top-level LICENSE (the nix Go package does) the
// shallowest is src/crypto/internal/boring/LICENSE — BoringSSL's, which is
// largely OpenSSL's. The shipped credits dialog therefore told users the Go
// standard library was under OpenSSL terms.
func TestGoStdlibLicense_NeverPicksAVendoredLicense(t *testing.T) {
	goroot := t.TempDir() // no top-level LICENSE, like the nix layout
	boring := filepath.Join(goroot, "src", "crypto", "internal", "boring")
	if err := os.MkdirAll(boring, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(boring, "LICENSE"),
		[]byte("Copyright (c) 1998-2011 The OpenSSL Project.  All rights reserved."), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := goStdlibLicense(goroot)
	if err != nil {
		t.Fatalf("goStdlibLicense: %v", err)
	}
	if strings.Contains(got, "OpenSSL") {
		t.Fatalf("picked a vendored license from inside GOROOT:\n%s", got)
	}
	if !strings.Contains(got, "The Go Authors") {
		t.Fatalf("want the Go license, got:\n%s", got)
	}
}

// When the toolchain DOES ship $GOROOT/LICENSE, that file is the answer.
func TestGoStdlibLicense_PrefersTheRealFile(t *testing.T) {
	goroot := t.TempDir()
	if err := os.WriteFile(filepath.Join(goroot, "LICENSE"), []byte(vendoredGoLicense), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := goStdlibLicense(goroot)
	if err != nil {
		t.Fatalf("goStdlibLicense: %v", err)
	}
	if got != vendoredGoLicense {
		t.Error("returned text differs from $GOROOT/LICENSE")
	}
}

// A real $GOROOT/LICENSE that disagrees with the vendored copy means Go
// relicensed or the copy drifted. Silently preferring either would ship a
// license text nobody reviewed, so it must fail loudly instead.
func TestGoStdlibLicense_FailsOnDrift(t *testing.T) {
	goroot := t.TempDir()
	if err := os.WriteFile(filepath.Join(goroot, "LICENSE"),
		[]byte("Copyright 2031 The Go Authors. Now under different terms."), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := goStdlibLicense(goroot); err == nil {
		t.Fatal("drift between $GOROOT/LICENSE and the vendored copy must be an error")
	}
}

// The vendored copy is what nix builds ship, so it must be the real thing.
func TestVendoredGoLicense_IsTheGoLicense(t *testing.T) {
	if !strings.Contains(vendoredGoLicense, "Copyright 2009 The Go Authors.") {
		t.Error("vendored copy is missing the Go copyright line")
	}
	if strings.Contains(vendoredGoLicense, "OpenSSL") || strings.Contains(vendoredGoLicense, "BoringSSL") {
		t.Error("vendored copy is contaminated with BoringSSL/OpenSSL text")
	}
}

// grammarRepo lays out the two files javaGrammarEntry reads: the plugin manifest
// that pins the grammar, and the license committed beside the .wasm.
func grammarRepo(t *testing.T, pin, license string) *Generator {
	t.Helper()
	root := t.TempDir()
	plugin := filepath.Join(root, "frontend", "node_modules", "prettier-plugin-java")
	vendor := filepath.Join(root, "frontend", "src", "static", "vendor")
	for _, dir := range []string{plugin, vendor} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	manifest := `{"name":"prettier-plugin-java","version":"2.11.0","devDependencies":{"mocha":"^12.0.0"}}`
	if pin != "" {
		manifest = `{"name":"prettier-plugin-java","version":"2.11.0","devDependencies":{"mocha":"^12.0.0","tree-sitter-java-orchard":"` + pin + `"}}`
	}
	if err := os.WriteFile(filepath.Join(plugin, "package.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if license != "" {
		if err := os.WriteFile(filepath.Join(vendor, "tree-sitter-java_orchard-MIT.txt"), []byte(license), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &Generator{repoRoot: root, frontendDir: filepath.Join(root, "frontend")}
}

// The grammar ships as a .wasm no metafile can see, so its entry is built from
// the plugin's pin and the license committed beside it.
func TestJavaGrammarEntry_CreditsTheShippedGrammar(t *testing.T) {
	g := grammarRepo(t, "0.5.22", "MIT License\n\nCopyright (c) 2017 Ayman Nadeem\n\nPermission is hereby granted...")

	entry, err := g.javaGrammarEntry()
	if err != nil {
		t.Fatalf("javaGrammarEntry: %v", err)
	}
	if entry.Version != "0.5.22" {
		t.Errorf("version = %q, want the plugin's pin 0.5.22", entry.Version)
	}
	if entry.License != "MIT" || entry.Source != "bundled" {
		t.Errorf("license/source = %q/%q, want MIT/bundled", entry.License, entry.Source)
	}
	if entry.Copyright != "Copyright (c) 2017 Ayman Nadeem" {
		t.Errorf("copyright = %q", entry.Copyright)
	}
	if !strings.Contains(entry.Text, "Permission is hereby granted") {
		t.Error("license text is not the committed copy")
	}
}

// Anything that leaves the shipped grammar unidentifiable fails the regen rather
// than crediting a version we cannot prove we shipped.
func TestJavaGrammarEntry_FailsWhenTheGrammarCannotBeIdentified(t *testing.T) {
	cases := []struct {
		name    string
		pin     string
		license string
	}{
		{"plugin no longer pins the grammar", "", "MIT License"},
		{"pin is a range, not a version", "^0.6.0", "MIT License"},
		{"license is not committed beside the wasm", "0.5.22", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := grammarRepo(t, c.pin, c.license).javaGrammarEntry(); err == nil {
				t.Fatal("want an error, got none")
			}
		})
	}
}

// The word lists ship inside the binary with no package behind them, so each is
// credited from the licence committed beside it: whole, and by every holder.
func TestWordListEntries_CreditTheShippedLists(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	entries, err := (&Generator{repoRoot: repoRoot}).wordListEntries()
	if err != nil {
		t.Fatalf("wordListEntries: %v", err)
	}
	want := []struct {
		name, license string
		holders       []string
	}{
		{"en-80k-LICENSE.txt", "MIT", []string{"Wolf Garbe"}},
		{"en-variants-LICENSE.txt", "SCOWL (permissive)", []string{"Kevin Atkinson", "Benjamin Titze", "Geoff Kuenning"}},
	}
	if len(entries) != len(want) {
		t.Fatalf("got %d entries, want %d", len(entries), len(want))
	}
	for i, w := range want {
		t.Run(w.name, func(t *testing.T) {
			committed, err := os.ReadFile(filepath.Join(repoRoot, "sieve", "services", "spelldata", w.name))
			if err != nil {
				t.Fatal(err)
			}
			e := entries[i]
			if e.Text != string(committed) {
				t.Error("text is not the committed licence, whole")
			}
			if e.License != w.license || e.Source != "bundled" {
				t.Errorf("license/source = %q/%q, want %q/bundled", e.License, e.Source, w.license)
			}
			for _, holder := range w.holders {
				if !strings.Contains(e.Copyright, holder) {
					t.Errorf("copyright %q does not name %s", e.Copyright, holder)
				}
			}
		})
	}
}

func TestWordListEntries_FailWithoutTheLicence(t *testing.T) {
	if _, err := (&Generator{repoRoot: t.TempDir()}).wordListEntries(); err == nil {
		t.Fatal("want an error, got none")
	}
}

// go-licenses reports libraries, the build list names modules, and the match is
// the longest module path that prefixes the library — on a path separator, so a
// module is never credited with a sibling's version.
func TestModuleVersions_Of(t *testing.T) {
	versions := ModuleVersions{
		"golang.org/x/net":      "v0.38.0",
		"golang.org/x/net/http": "v0.1.0",
	}
	cases := []struct {
		name    string
		library string
		want    string
	}{
		{"library under a module", "golang.org/x/net/html", "v0.38.0"},
		{"the module itself", "golang.org/x/net", "v0.38.0"},
		{"nested modules: the longer wins", "golang.org/x/net/http/httpguts", "v0.1.0"},
		{"a sibling sharing a string prefix is not a match", "golang.org/x/netfoo/bar", ""},
		{"unknown path", "example.com/nope", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := versions.of(c.library); got != c.want {
				t.Errorf("of(%q) = %q, want %q", c.library, got, c.want)
			}
		})
	}
}

// A target's environment replaces GOFLAGS outright, so the package set is
// resolved from the target's own tags and nothing ambient.
func TestBuildTarget_Env(t *testing.T) {
	cases := []struct {
		name   string
		target BuildTarget
		want   []string
	}{
		{"darwin with cgo", BuildTarget{GOOS: "darwin", GOARCH: "arm64", Cgo: true, Tags: []string{"production", "server"}},
			[]string{"GOOS=darwin", "GOARCH=arm64", "CGO_ENABLED=1", "GOFLAGS=-tags=production,server"}},
		{"linux without cgo", BuildTarget{GOOS: "linux", GOARCH: "amd64", Tags: []string{"purego"}},
			[]string{"GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0", "GOFLAGS=-tags=purego"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := strings.Join(c.target.Env(), " "); got != strings.Join(c.want, " ") {
				t.Errorf("Env() = %q, want %q", got, strings.Join(c.want, " "))
			}
		})
	}
}

// Every shipped target must resolve under its own name, or two targets would
// share a license-text directory and one would overwrite the other.
func TestShippedTargets_NamesAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, target := range shippedTargets {
		if seen[target.Name()] {
			t.Errorf("duplicate target %q", target.Name())
		}
		seen[target.Name()] = true
	}
}

// The library set is the union of the targets' reports: a row seen first keeps
// its text directory, malformed rows and Sieve's own packages are dropped, and
// the result is name-ordered.
func TestLibrarySet_AddUnionsReports(t *testing.T) {
	linux := "golang.org/x/net/html,https://x,BSD-3-Clause\nsieve,Unknown,Unknown\ngithub.com/a/b,https://x,MIT\n"
	darwin := "github.com/a/b,https://x,MIT\ngithub.com/tinygo-org/cbgo,https://x,Apache-2.0\nmalformed row\n"

	set := LibrarySet{}
	set.Add(linux, "linux-dir")
	set.Add(darwin, "darwin-dir")

	var got []string
	for _, l := range set.Sorted() {
		got = append(got, l.Name+"|"+l.License+"|"+l.TextDir)
	}
	want := []string{
		"github.com/a/b|MIT|linux-dir",
		"github.com/tinygo-org/cbgo|Apache-2.0|darwin-dir",
		"golang.org/x/net/html|BSD-3-Clause|linux-dir",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The gate sees every platform's set because it runs over the unioned entries.
func TestCopyleftGate_FailsOnAnyEntry(t *testing.T) {
	g := &Generator{}
	if err := g.copyleftGate([]Entry{{Name: "m", License: "MIT"}, {Name: "darwin-only", License: "GPL-3.0", Source: "go"}}); err == nil {
		t.Error("a copyleft entry must fail the gate")
	}
	if err := g.copyleftGate([]Entry{{Name: "WebKitGTK", License: "LGPL-2.1", Source: "system"}}); err != nil {
		t.Errorf("system mentions are exempt: %v", err)
	}
}
