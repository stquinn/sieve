package domain

import (
	"bytes"
	"net/http"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// AssetStemMax bounds a minted asset key's stem, in bytes, before any
// uniquifying suffix is added.
const AssetStemMax = 80

// AssetExtMax bounds the suffix a minted key keeps as its extension, dot
// included: long enough for .markdown, short enough that a name ending in a full
// stop contributes no extension.
const AssetExtMax = 12

// AssetName is a name an asset's bytes arrived under, or the key they are kept
// under. Its methods are the name-only half of key minting (what survives of the
// name and which suffix counts as an extension; uniqueness within a container is
// AssetService.Mint's half, since it needs the container's keys) and Sieve's one
// rule for what a file is (MediaType, Viewable).
type AssetName string

// UnnamedAsset is the name of bytes that arrived with none: its MediaType is
// decided by the bytes alone.
const UnnamedAsset AssetName = ""

// KnownMediaType is the media type Sieve's own extension table gives n's
// extension, case folded, and whether the table has it. It never reads the
// host's mime.types, so the answer is the same on every machine.
func (n AssetName) KnownMediaType() (MediaType, bool) {
	t, ok := extensionMediaTypes[strings.ToLower(filepath.Ext(string(n)))]
	return t, ok
}

// MediaType is what a file named n holding data is: KnownMediaType when the
// table has n's extension, else the type data's leading bytes name, with an SVG
// (which sniffs as text/xml or text/plain) read as MediaTypeSVG. The result is
// bare. A caller whose bytes are costly to read asks KnownMediaType first.
func (n AssetName) MediaType(data []byte) MediaType {
	if t, ok := n.KnownMediaType(); ok {
		return t
	}
	t := MediaType(http.DetectContentType(data)).Bare()
	if (t == "text/xml" || t == MediaTypePlainText) && bytes.Contains(data, []byte("<svg")) {
		return MediaTypeSVG
	}
	return t
}

// Viewable reports whether a file named n may be handed to the desktop's own
// handler to open. It is decided by the NAME alone, because the desktop picks
// its handler by name: n's extension must be in Sieve's table and map to a type
// a handler displays rather than runs as a program (text, including HTML,
// image, including SVG, audio, video, PDF or JSON; never a script or an
// executable). Bytes never make a name viewable.
func (n AssetName) Viewable() bool {
	t, ok := n.KnownMediaType()
	return ok && t.opensPassively()
}

// Split reduces n to the stem and extension a key is built from.
//
// n is reduced to its base name (after the last / or \); every run of
// characters other than Unicode letters, Unicode digits, combining marks
// (categories Mn and Mc, so a decomposed accent stays with its letter), "." "_"
// and "-" becomes one "-"; leading dots and leading combining marks are dropped.
// A final suffix that ValidExt accepts is the extension, lowercased; any other
// suffix stays part of the stem. The stem loses leading and trailing "-" and
// ".", and is cut to AssetStemMax bytes on a rune boundary. Either part may be
// empty.
func (n AssetName) Split() (stem, ext string) {
	name := string(n)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	var b strings.Builder
	inRun := false
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
			inRun = false
		} else if !inRun {
			b.WriteByte('-')
			inRun = true
		}
	}
	stem = strings.TrimLeftFunc(b.String(), func(r rune) bool {
		return r == '.' || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r)
	})
	if e := filepath.Ext(stem); AssetName(e).ValidExt() {
		stem, ext = strings.TrimSuffix(stem, e), strings.ToLower(e)
	}
	stem = strings.Trim(stem, "-.")
	if len(stem) > AssetStemMax {
		cut := AssetStemMax
		for !utf8.RuneStart(stem[cut]) {
			cut--
		}
		stem = strings.TrimRight(stem[:cut], "-.")
	}
	return stem, ext
}

// ValidExt reports whether n, read as a suffix with its dot, is short and
// alphanumeric enough to be kept as a key's extension: 2..AssetExtMax bytes,
// ASCII letters and digits after the dot.
func (n AssetName) ValidExt() bool {
	ext := string(n)
	if len(ext) < 2 || len(ext) > AssetExtMax || ext[0] != '.' {
		return false
	}
	for _, r := range ext[1:] {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}
