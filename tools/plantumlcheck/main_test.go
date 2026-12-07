package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestChecker(t *testing.T) *Checker {
	t.Helper()
	// tools/plantumlcheck -> repo root is two levels up
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("abs root: %v", err)
	}
	return NewChecker(root, "https://www.plantuml.com/plantuml", "tokyonight", "", false, "", &bytes.Buffer{}, &bytes.Buffer{})
}

func TestChecker_DiscoverFixtures(t *testing.T) {
	c := newTestChecker(t)
	fixtures, err := c.discoverFixtures()
	if err != nil {
		t.Fatalf("discoverFixtures: %v", err)
	}
	if len(fixtures) != 20 {
		t.Errorf("fixture count: got %d, want 20 (%v)", len(fixtures), fixtures)
	}
}

func TestChecker_AuditSVG(t *testing.T) {
	c := newTestChecker(t)
	palette := map[string]bool{
		"#1a1b26": true,
		"#1e2030": true,
		"#c0caf5": true,
		"#a9b1d6": true,
		"#7aa2f7": true,
	}

	cases := []struct {
		name    string
		svg     string
		rule    fixtureRule
		wantErr string
	}{
		{
			name: "clean themed SVG passes",
			svg:  `<?plantuml-src ABC?><!-- #ffffff comment --><svg><rect fill="#1E2030" stroke="#7AA2F7"/><text fill="#C0CAF5">Hi</text></svg>`,
		},
		{
			name: "invisible click-target fill-opacity 0 is ignored",
			svg:  `<svg><rect fill="#000000" fill-opacity="0.00000" stroke="#7AA2F7"/><rect fill="#1E2030" opacity="0"/></svg>`,
		},
		{
			name:    "partial fill-opacity 0.5 is NOT treated as invisible",
			svg:     `<svg><rect fill="#F1F1F1" fill-opacity="0.5" stroke="#7AA2F7"/></svg>`,
			wantErr: "leaked non-theme colours: #f1f1f1",
		},
		{
			name:    "partial stroke-opacity 0.05 is NOT treated as invisible",
			svg:     `<svg><rect fill="#1E2030" stroke="#181818" stroke-opacity="0.05"/></svg>`,
			wantErr: "leaked non-theme colours: #181818",
		},
		{
			name:    "partial CSS opacity:0.5 is NOT treated as invisible",
			svg:     `<svg><rect style="opacity:0.5;fill:#F1F1F1"/></svg>`,
			wantErr: "leaked non-theme colours: #f1f1f1",
		},
		{
			name: "transparent 8-digit hex #00000000 is ignored",
			svg:  `<svg><rect fill="#00000000" stroke="#7AA2F7"/></svg>`,
		},
		{
			name: "fragment url(#abc) and XML entities are ignored",
			svg:  `<svg><g clip-path="url(#abc)"><text fill="#C0CAF5">&#123;ok&#x7d;</text></g></svg>`,
		},
		{
			name:    "leaked stock colour fails",
			svg:     `<svg><rect fill="#F1F1F1" stroke="#181818"/></svg>`,
			wantErr: "leaked non-theme colours: #181818, #f1f1f1",
		},
		{
			name:    "3-digit hex leak is normalised and caught",
			svg:     `<svg><text fill="#000">dark</text></svg>`,
			wantErr: "leaked non-theme colours: #000000",
		},
		{
			name:    "non-SVG response fails",
			svg:     `<html>502 Bad Gateway</html>`,
			wantErr: "not an SVG",
		},
		{
			name:    "PlantUML syntax error SVG fails",
			svg:     `<svg><text fill="#C0CAF5">Syntax Error?</text></svg>`,
			wantErr: "Syntax Error?",
		},
		{
			name: "passthrough fixture allows stock colours",
			svg:  `<svg><rect fill="#FFFFFF" stroke="#000000"/></svg>`,
			rule: fixtureRule{passthrough: true},
		},
		{
			name: "override fixture allows and requires user hexes",
			svg:  `<svg><rect fill="#FF0000" stroke="#7AA2F7"/><rect fill="#00FF00" stroke="#7AA2F7"/></svg>`,
			rule: fixtureRule{allowHex: []string{"#ff0000", "#00ff00"}, requireHex: []string{"#ff0000", "#00ff00"}},
		},
		{
			name:    "override fixture fails when user hex is missing",
			svg:     `<svg><rect fill="#FF0000" stroke="#7AA2F7"/></svg>`,
			rule:    fixtureRule{allowHex: []string{"#ff0000", "#00ff00"}, requireHex: []string{"#ff0000", "#00ff00"}},
			wantErr: "expected override colours absent from SVG: #00ff00",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := c.AuditSVG(tc.svg, palette, tc.rule)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestChecker_EmitURLsAndAuditDirOffline(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("abs root: %v", err)
	}
	var out, errBuf bytes.Buffer
	c := NewChecker(root, "https://www.plantuml.com/plantuml", "tokyonight", "", true, "", &out, &errBuf)
	if err := c.Run(); err != nil {
		t.Fatalf("emit-urls Run: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 20 {
		t.Fatalf("emitted %d URLs, want 20", len(lines))
	}
	for _, line := range lines {
		parts := strings.Split(line, "\t")
		if len(parts) != 2 || !strings.HasPrefix(parts[1], "https://www.plantuml.com/plantuml/svg/") {
			t.Errorf("unexpected emit-urls line: %q", line)
		}
	}

	// Verify -audit-dir reads <stem>.svg offline for every fixture.
	tmp := t.TempDir()
	for _, line := range lines {
		name := strings.Split(line, "\t")[0]
		stem := strings.TrimSuffix(name, ".puml")
		svg := `<svg><rect fill="#1E2030" stroke="#7AA2F7"/></svg>`
		if name == "inline-color-override.puml" {
			svg = `<svg><rect fill="#FF0000"/><rect fill="#00FF00"/></svg>`
		}
		if err := os.WriteFile(filepath.Join(tmp, stem+".svg"), []byte(svg), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out.Reset()
	errBuf.Reset()
	auditor := NewChecker(root, "https://www.plantuml.com/plantuml", "tokyonight", "", false, tmp, &out, &errBuf)
	if err := auditor.Run(); err != nil {
		t.Fatalf("audit-dir Run: %v (stderr: %s)", err, errBuf.String())
	}
}
