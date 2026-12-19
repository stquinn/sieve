package domain

import (
	"slices"
	"strconv"
	"testing"
)

// A page keeps a transcript's tags trimmed and in lower case, without the empty ones and the
// repeats, and no more than MaxPageTags of them, in the order they were answered.
func TestPageTranscript_SearchTags(t *testing.T) {
	var many, kept []string
	for i := range MaxPageTags + 3 {
		many = append(many, "tag "+strconv.Itoa(i))
		if i < MaxPageTags {
			kept = append(kept, "tag "+strconv.Itoa(i))
		}
	}
	for _, tc := range []struct {
		name string
		tags []string
		want []string
	}{
		{"none", nil, nil},
		{"as answered", []string{"kubernetes", "infrastructure"}, []string{"kubernetes", "infrastructure"}},
		{"trimmed and lowered", []string{" K8S ", "Node Pools"}, []string{"k8s", "node pools"}},
		{"empty ones and repeats left out", []string{"k8s", "", "  ", "K8S", "upgrade"}, []string{"k8s", "upgrade"}},
		{"no more than the most", many, kept},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (PageTranscript{Tags: tc.tags}).SearchTags(); !slices.Equal(got, tc.want) {
				t.Errorf("SearchTags = %q, want %q", got, tc.want)
			}
		})
	}
}

// A text part is kept without the underline tags a model writes, the underlined words left.
func TestTranscriptPart_Written(t *testing.T) {
	for _, tc := range []struct{ markdown, want string }{
		{"# Kitchen\n\n- grout", "# Kitchen\n\n- grout"},
		{"<u>Testing</u>\n\n- ↳ <U>DIRECTION</U>", "Testing\n\n- ↳ DIRECTION"},
		{"a < b and b > u", "a < b and b > u"},
	} {
		if got := (TranscriptPart{Markdown: tc.markdown}).Written(); got != tc.want {
			t.Errorf("Written(%q) = %q, want %q", tc.markdown, got, tc.want)
		}
	}
}
