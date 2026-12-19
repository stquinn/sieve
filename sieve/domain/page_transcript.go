package domain

import "strings"

// The types of a TranscriptPart.
const (
	TranscriptPartText    = "text"
	TranscriptPartDiagram = "diagram"
)

// PageTranscript is what a model transcribes from one handwritten page: its parts in the page's
// top-to-bottom order, and the tags the page is found by, which name what it is about in words
// that need not be written on it. It is what AIService.TranscribePage answers; nothing checks it
// beyond its parse.
type PageTranscript struct {
	Parts []TranscriptPart `json:"parts"`
	Tags  []string         `json:"tags,omitempty"`
}

// MaxPageTags is the most tags a page keeps of those a model answers.
const MaxPageTags = 12

// SearchTags are the transcript's tags as a page keeps them: each trimmed and in lower case, an
// empty one and a repeat left out, the first MaxPageTags of them in the order answered.
func (t PageTranscript) SearchTags() []string {
	var out []string
	seen := map[string]bool{}
	for _, tag := range t.Tags {
		tag = strings.ToLower(strings.TrimSpace(tag))
		if tag == "" || seen[tag] {
			continue
		}
		seen[tag] = true
		if out = append(out, tag); len(out) == MaxPageTags {
			break
		}
	}
	return out
}

// Written is the Markdown of a text part as a page keeps it: with the underline tags a model
// writes for an underlined word taken out, the word left, since prose has no underline and would
// show the tags as text.
func (p TranscriptPart) Written() string {
	return strings.NewReplacer("<u>", "", "</u>", "", "<U>", "", "</U>", "").Replace(p.Markdown)
}

// TranscriptPart is one part of a page's transcript. A text part carries Markdown; a diagram part
// carries the Language it is written in (mermaid or plantuml) and its Source.
type TranscriptPart struct {
	Type     string `json:"type"`
	Markdown string `json:"markdown,omitempty"`
	Language string `json:"language,omitempty"`
	Source   string `json:"source,omitempty"`
}
