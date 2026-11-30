package domain

import "strings"

// MediaType is a bare media type ("text/yaml", "image/png"): a format, never an
// encoding, so it carries no parameters. AssetName.MediaType decides one.
type MediaType string

// The media types callers compare against.
const (
	MediaTypePlainText MediaType = "text/plain"
	MediaTypeSVG       MediaType = "image/svg+xml"
	MediaTypeWebP      MediaType = "image/webp"
)

// extensionMediaTypes is Sieve's own extension table, keyed by lowercased
// extension with its dot. It is the same on every host, which the host's
// mime.types is not. A script a desktop may run when asked to open it carries an
// application/ type, so no script is text/* by this table.
var extensionMediaTypes = map[string]MediaType{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": MediaTypeWebP,
	".svg":  MediaTypeSVG,

	".mp3":  "audio/mpeg",
	".wav":  "audio/wav",
	".ogg":  "audio/ogg",
	".m4a":  "audio/mp4",
	".flac": "audio/flac",
	".mp4":  "video/mp4",
	".webm": "video/webm",
	".mov":  "video/quicktime",

	".txt":      MediaTypePlainText,
	".log":      MediaTypePlainText,
	".ini":      MediaTypePlainText,
	".conf":     MediaTypePlainText,
	".cfg":      MediaTypePlainText,
	".md":       "text/markdown",
	".markdown": "text/markdown",
	".csv":      "text/csv",
	".tsv":      "text/tab-separated-values",
	".yml":      "text/yaml",
	".yaml":     "text/yaml",
	".toml":     "text/toml",
	".xml":      "text/xml",
	".html":     "text/html",
	".htm":      "text/html",
	".css":      "text/css",
	".diff":     "text/x-diff",
	".patch":    "text/x-diff",
	".puml":     "text/x-plantuml",
	".mmd":      "text/x-mermaid",

	".go":    "text/x-go",
	".rs":    "text/x-rust",
	".c":     "text/x-c",
	".h":     "text/x-c",
	".cpp":   "text/x-c++",
	".hpp":   "text/x-c++",
	".java":  "text/x-java",
	".kt":    "text/x-kotlin",
	".swift": "text/x-swift",
	".dart":  "text/x-dart",
	".ts":    "text/x-typescript",
	".proto": "text/x-protobuf",

	".js":   "application/javascript",
	".mjs":  "application/javascript",
	".sh":   "application/x-shellscript",
	".bash": "application/x-shellscript",
	".zsh":  "application/x-shellscript",
	".py":   "application/x-python",
	".rb":   "application/x-ruby",
	".pl":   "application/x-perl",
	".lua":  "application/x-lua",
	".sql":  "application/sql",

	".json": "application/json",
	".pdf":  "application/pdf",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".zip":  "application/zip",
}

// textApplicationTypes are the application/ types whose content is text.
var textApplicationTypes = map[MediaType]bool{
	"application/json":          true,
	"application/xml":           true,
	"application/yaml":          true,
	"application/x-yaml":        true,
	"application/sql":           true,
	"application/javascript":    true,
	"application/x-shellscript": true,
	"application/x-python":      true,
	"application/x-ruby":        true,
	"application/x-perl":        true,
	"application/x-lua":         true,
}

// Bare is t without parameters, trimmed: "text/plain; charset=utf-8" is
// "text/plain".
func (t MediaType) Bare() MediaType {
	head, _, _ := strings.Cut(string(t), ";")
	return MediaType(strings.TrimSpace(head))
}

// IsImage reports whether t is an image/ type.
func (t MediaType) IsImage() bool { return strings.HasPrefix(string(t), "image/") }

// IsText reports whether content of type t is text: every text/ type and the
// application/ types of textApplicationTypes. An image/svg+xml is an image, not
// text.
func (t MediaType) IsText() bool {
	return strings.HasPrefix(string(t), "text/") || textApplicationTypes[t]
}

// Family is the short noun a reference chip wears for t: "yaml", "pdf", "svg",
// "text" for text/plain, the last segment of a dotted vendor subtype ("document"
// for a .docx), and "note" for Sieve's own sieve/note. A type with no subtype is
// returned as it is.
func (t MediaType) Family() string {
	_, sub, ok := strings.Cut(string(t), "/")
	if !ok || sub == "" {
		return string(t)
	}
	if i := strings.Index(sub, "+"); i > 0 {
		sub = sub[:i]
	}
	sub = strings.TrimPrefix(strings.TrimPrefix(sub, "vnd."), "x-")
	if sub == "plain" {
		return "text"
	}
	if i := strings.LastIndex(sub, "."); i >= 0 {
		sub = sub[i+1:]
	}
	return sub
}

// opensPassively reports whether a desktop handler for t displays content
// rather than running it: text/, image/, audio/ and video/ types,
// application/pdf and application/json, less the types that carry active
// content (text/html, image/svg+xml).
func (t MediaType) opensPassively() bool {
	switch t {
	case "text/html", MediaTypeSVG:
		return false
	case "application/pdf", "application/json":
		return true
	}
	for _, family := range [...]string{"text/", "image/", "audio/", "video/"} {
		if strings.HasPrefix(string(t), family) {
			return true
		}
	}
	return false
}
