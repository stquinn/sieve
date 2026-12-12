package domain

import (
	"slices"
	"testing"
)

func TestSearchCriteria_RankOrdersByBestFieldThenRecency(t *testing.T) {
	hit := func(title, modified string, matched ...SearchField) Candidate {
		return Candidate{Title: title, Modified: modified, Matched: matched}
	}
	cases := []struct {
		name  string
		terms string
		hits  []Candidate
		want  []string
	}{
		{
			name:  "fields rank name, content, summary, tags",
			terms: "plum",
			hits: []Candidate{
				hit("tagged", "", SearchTags),
				hit("summarised", "", SearchSummary),
				hit("Plum", "", SearchName),
				hit("held", "", SearchContent),
			},
			want: []string{"Plum", "held", "summarised", "tagged"},
		},
		{
			name:  "a hit ranks by its best field",
			terms: "plum",
			hits: []Candidate{
				hit("tagged", "", SearchTags),
				hit("both", "", SearchSummary, SearchTags, SearchContent),
			},
			want: []string{"both", "tagged"},
		},
		{
			name:  "a name that is the terms, then starts with them, then holds them",
			terms: "plum",
			hits: []Candidate{
				hit("a plum tree", "2026-12-03T00:00:00Z", SearchName),
				hit("plum jam", "2026-12-02T00:00:00Z", SearchName),
				hit(" PLUM ", "2026-12-01T00:00:00Z", SearchName),
			},
			want: []string{" PLUM ", "plum jam", "a plum tree"},
		},
		{
			name:  "newest first within a rank, across zones",
			terms: "plum",
			hits: []Candidate{
				hit("old", "2026-12-01T10:00:00Z", SearchContent),
				hit("new", "2026-12-01T11:30:00+01:00", SearchContent),
				hit("newest", "2026-12-01T10:45:00Z", SearchContent),
			},
			want: []string{"newest", "new", "old"},
		},
		{
			name:  "a hit with no time is last in its rank, not below a worse rank",
			terms: "plum",
			hits: []Candidate{
				hit("tagged", "2026-12-05T00:00:00Z", SearchTags),
				hit("timeless", "", SearchContent),
				hit("dated", "2026-12-01T00:00:00Z", SearchContent),
			},
			want: []string{"dated", "timeless", "tagged"},
		},
		{
			name:  "the same second keeps the greater address first",
			terms: "plum",
			hits: []Candidate{
				{Title: "minted first", URI: "sieve://01a1", Modified: "2026-12-01T00:00:00Z", Matched: SearchFields{SearchContent}},
				{Title: "minted later", URI: "sieve://01a2", Modified: "2026-12-01T00:00:00Z", Matched: SearchFields{SearchContent}},
			},
			want: []string{"minted later", "minted first"},
		},
		{
			name:  "blank terms order newest first",
			terms: " ",
			hits: []Candidate{
				hit("timeless", ""),
				hit("old", "2026-11-01T00:00:00Z"),
				hit("new", "2026-12-01T00:00:00Z"),
			},
			want: []string{"new", "old", "timeless"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hits := slices.Clone(tc.hits)
			SearchCriteria{Terms: tc.terms}.Rank(hits)
			var got []string
			for _, h := range hits {
				got = append(got, h.Title)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("Rank order = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSearchCriteria_CutKeepsTheFirstLimit(t *testing.T) {
	hits := []Candidate{{Title: "a"}, {Title: "b"}, {Title: "c"}}
	for _, tc := range []struct {
		limit int
		want  int
	}{{0, 3}, {-1, 3}, {2, 2}, {5, 3}} {
		if got := len(SearchCriteria{Limit: tc.limit}.Cut(hits)); got != tc.want {
			t.Errorf("Cut with limit %d kept %d, want %d", tc.limit, got, tc.want)
		}
	}
}
