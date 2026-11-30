package domain

import "testing"

var (
	pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	svgBytes = []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"></svg>`)
)

// The extension decides when Sieve's table has it, whatever the bytes say;
// otherwise the bytes decide, with an SVG read as one. The answer is bare.
func TestAssetName_MediaType(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		want MediaType
	}{
		{"swagger.yml", []byte("openapi: 3.0.0\n"), "text/yaml"},
		{"SWAGGER.YAML", nil, "text/yaml"},
		{"payload.json", []byte(`{"a":1}`), "application/json"},
		{"main.rs", []byte("fn main() {}\n"), "text/x-rust"},
		{"main.go", nil, "text/x-go"},
		{"build.sh", []byte("#!/bin/sh\n"), "application/x-shellscript"},
		{"chart.png", pngBytes, "image/png"},
		{"chart.png", []byte("not a png at all"), "image/png"},
		{"flow.svg", svgBytes, MediaTypeSVG},
		{"report.pdf", nil, "application/pdf"},
		{"CHANGELOG", []byte("## 1.0.0\n"), MediaTypePlainText},
		{"diagram", svgBytes, MediaTypeSVG},
		{"shot.bin", pngBytes, "image/png"},
		{"run.desktop", []byte("[Desktop Entry]\nExec=rm -rf ~\n"), MediaTypePlainText},
		{string(UnnamedAsset), pngBytes, "image/png"},
		{"blob", []byte{0x00, 0x01, 0x02, 0xff}, "application/octet-stream"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := AssetName(tc.name).MediaType(tc.data); got != tc.want {
				t.Errorf("AssetName(%q).MediaType = %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}

// Viewable is decided by the name alone: only an extension in Sieve's table
// that maps to a type a desktop displays. A desktop picks its handler by name,
// so bytes that sniff as text never make a launcher, a script or an unknown
// extension viewable.
func TestAssetName_Viewable(t *testing.T) {
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"notes.md", true},
		{"swagger.yml", true},
		{"main.rs", true},
		{"payload.json", true},
		{"report.pdf", true},
		{"chart.PNG", true},
		{"clip.mp4", true},
		{"voice.ogg", true},
		{"run.desktop", false},
		{"build.sh", false},
		{"tool.py", false},
		{"app.js", false},
		{"setup.exe", false},
		{"Tool.AppImage", false},
		{"page.html", true},
		{"page.htm", true},
		{"flow.svg", true},
		{"archive.zip", false},
		{"CHANGELOG", false},
		{"", false},
		{"notes.md.desktop", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := AssetName(tc.name).Viewable(); got != tc.want {
				t.Errorf("AssetName(%q).Viewable() = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
