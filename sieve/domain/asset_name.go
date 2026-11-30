package domain

import (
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

// AssetName is a name an asset's bytes arrived under, before it becomes a key.
// Its methods are the name-only half of key minting: what survives of the name
// and which suffix counts as an extension. Uniqueness within a container is
// AssetService.Mint's half, since it needs the container's keys.
type AssetName string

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
