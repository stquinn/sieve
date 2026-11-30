package services

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sieve/ident"
	"sieve/sieve/domain"
)

func newStoreFileService(t *testing.T) (*AssetService, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "images", "shot.png"), []byte("PNGBYTES"), 0o644); err != nil {
		t.Fatal(err)
	}
	return NewAssetService(nil, root), root
}

func TestServeStoreFile_ReadsRootRelativePath(t *testing.T) {
	as, _ := newStoreFileService(t)

	data, err := as.ServeStoreFile("images/shot.png")
	if err != nil {
		t.Fatalf("ServeStoreFile: %v", err)
	}
	if string(data) != "PNGBYTES" {
		t.Fatalf("got %q", data)
	}
}

// The path arrives from a URL, so escapes must be refused rather than cleaned
// into something that reads outside the library.
func TestServeStoreFile_RefusesTraversal(t *testing.T) {
	as, root := newStoreFileService(t)
	outside := filepath.Join(filepath.Dir(root), "secret.txt")
	if err := os.WriteFile(outside, []byte("SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(outside) })

	for _, rel := range []string{"../secret.txt", "images/../../secret.txt", "/../secret.txt"} {
		if _, err := as.ServeStoreFile(rel); err == nil {
			t.Errorf("%q: expected refusal, got a read", rel)
		}
	}
}

func TestServeStoreFile_RefusesDirectoriesAndUnsetRoot(t *testing.T) {
	as, _ := newStoreFileService(t)
	if _, err := as.ServeStoreFile("images"); err == nil {
		t.Error("expected a directory to be refused")
	}
	if _, err := NewAssetService(nil, "").ServeStoreFile("images/shot.png"); err == nil {
		t.Error("expected an unset store root to be refused")
	}
}

// An SVG sniffs as text/xml or text/plain, and a browser renders neither as an
// image — the correction is the whole reason this method exists.
func TestDetectContentType_CorrectsSVG(t *testing.T) {
	as, _ := newStoreFileService(t)
	svg := []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	if got := as.DetectContentType(svg); got != "image/svg+xml" {
		t.Fatalf("svg: got %q", got)
	}
	png := []byte("\x89PNG\r\n\x1a\n" + string(make([]byte, 200)))
	if got := as.DetectContentType(png); got != "image/png" {
		t.Fatalf("png: got %q", got)
	}
}

// Mint's naming policy, end to end through a real store: each case mints its
// owned names into a fresh document, then mints name and checks the key the
// store reports. Text bytes sniff to .txt, which is what an extensionless key
// gains. "{doc}" stands for the document's uuid and "{uuid}" for any fresh one.
func TestAssetService_Mint_keyPolicy(t *testing.T) {
	cases := []struct {
		name  string
		owned []string
		mint  string
		want  string
	}{
		{name: "a plain name is kept", mint: "holiday.png", want: "holiday.png"},
		{name: "a taken name is uniquified", owned: []string{"holiday.png"}, mint: "holiday.png", want: "holiday-2.png"},
		{name: "uniquifying ignores case and the extension is lowercased",
			owned: []string{"holiday.png", "holiday-2.png"}, mint: "Holiday.PNG", want: "Holiday-3.png"},
		{name: "path components are dropped", mint: "../../etc/passwd", want: "passwd.txt"},
		{name: "a Windows path is dropped too", mint: `C:\Users\me\My Report (final).pdf`, want: "My-Report-final.pdf"},
		{name: "leading dots are dropped", mint: ".bashrc", want: "bashrc.txt"},
		{name: "a trailing dot is no extension", mint: "notes.", want: "notes.txt"},
		{name: "a non-alphanumeric suffix stays in the stem", mint: "report.v2-final", want: "report.v2-final"},
		{name: "the stem is capped", mint: strings.Repeat("a", 100) + ".png", want: strings.Repeat("a", domain.AssetStemMax) + ".png"},
		{name: "an extensionless name collides with an owned stem", owned: []string{"README"}, mint: "README", want: "README-2.txt"},
		{name: "the content file is reserved", mint: "{doc}.md", want: "{doc}-2.md"},
		{name: "the content file is reserved whatever its extension", mint: "{doc}.yaml", want: "{doc}-2.yaml"},
		{name: "the content file's temporary is reserved", mint: "{doc}.md.tmp", want: "{doc}.md-2.tmp"},
		{name: "letters of any script are kept", mint: "日本語.pdf", want: "日本語.pdf"},
		{name: "accented letters are kept and spaces collapse", mint: "café résumé.PNG", want: "café-résumé.png"},
		{name: "a decomposed accent stays with its letter", mint: "cafe\u0301.png", want: "cafe\u0301.png"},
		{name: "a leading combining mark is dropped", mint: "\u0301x.png", want: "x.png"},
		{name: "the stem cap never splits a rune", mint: "a" + strings.Repeat("é", domain.AssetStemMax) + ".png", want: "a" + strings.Repeat("é", domain.AssetStemMax/2-1) + ".png"},
		{name: "nothing usable falls back to a uuid", mint: "???.pdf", want: "{uuid}.pdf"},
		{name: "no name falls back to a uuid", mint: "", want: "{uuid}.txt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ds, fs := newTestDocumentService(t)
			doc, err := ds.New()
			if err != nil {
				t.Fatalf("new document: %v", err)
			}
			as := NewAssetService(fs, "")
			for _, o := range tc.owned {
				if _, err := as.Mint(doc.UUID(), o, []byte("hello")); err != nil {
					t.Fatalf("seed %s: %v", o, err)
				}
			}
			got, err := as.Mint(doc.UUID(), strings.ReplaceAll(tc.mint, "{doc}", doc.UUID()), []byte("hello"))
			if err != nil {
				t.Fatalf("mint: %v", err)
			}
			if stem, ok := strings.CutPrefix(tc.want, "{uuid}"); ok {
				if !strings.HasSuffix(got, stem) || !ident.Valid(strings.TrimSuffix(got, stem)) {
					t.Errorf("key = %q, want a uuid followed by %q", got, stem)
				}
				return
			}
			if want := strings.ReplaceAll(tc.want, "{doc}", doc.UUID()); got != want {
				t.Errorf("key = %q, want %q", got, want)
			}
		})
	}
}
