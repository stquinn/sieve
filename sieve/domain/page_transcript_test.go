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
