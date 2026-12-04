package block

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sieve/sieve/domain"
)

// Every notebook on disk reads as its facts and its page entries, and is written
// back byte for byte: its facts hold neither the kind line nor the pages, a
// notebook with no pages keeps its empty list, and a page's transcript stays in
// its attrs as elements.
func TestNotebookCodec_EveryGoldenReadsAndIsWrittenBackUnchanged(t *testing.T) {
	codec := NewNotebookCodec()
	for _, tc := range []struct {
		golden string
		pages  int
		// transcript is the kinds of the first page's transcript, in order.
		transcript []string
	}{
		{"empty", 0, nil},
		{"pages", 3, nil},
		{"named-page", 2, nil},
		{"transcribed", 2, []string{"prose", "diagram", "diagram"}},
		{"diary", 2, nil},
		{"whiteboard", 1, nil},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join("testdata", "notebooks", tc.golden+".block"))
			if err != nil {
				t.Fatal(err)
			}
			facts, pages, err := codec.Decode(body)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if _, kind := facts["kind"]; kind || facts["title"] == nil {
				t.Errorf("facts = %v", facts)
			}
			if _, held := facts["note"].(map[string]interface{})["pages"]; held {
				t.Errorf("the facts hold the pages: %v", facts["note"])
			}
			if len(pages) != tc.pages {
				t.Fatalf("%d pages, want %d", len(pages), tc.pages)
			}
			for _, page := range pages {
				if page.Kind != domain.PageKind || page.ID == "" || page.StringAttr("id") != page.ID {
					t.Errorf("page = %+v", page)
				}
			}
			var transcript []string
			if len(pages) > 0 {
				for _, el := range pages[0].Elements("transcript") {
					transcript = append(transcript, el.Kind)
				}
			}
			if strings.Join(transcript, " ") != strings.Join(tc.transcript, " ") {
				t.Errorf("the first page's transcript is %v, want %v", transcript, tc.transcript)
			}
			again, err := codec.Encode(facts, pages)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if !bytes.Equal(again, body) {
				t.Errorf("written back\n%s\nwant\n%s", again, body)
			}
		})
	}
}

// An entry whose id is not a valid UUID, is the nil UUID or repeats an earlier
// one's is read and written back with the rest, and is not one of the notebook's
// pages.
func TestNotebookCodec_AnEntryWithABadIdIsKeptAndIsNoPage(t *testing.T) {
	const good = "019a0000-0000-7000-8000-000000000011"
	body := []byte("kind: digital-note\nid: 019a0000-0000-7000-8000-0000000000f0\nnote:\n    pages:\n" +
		"        - id: not-a-uuid\n" +
		"        - id: 00000000-0000-0000-0000-000000000000\n" +
		"        - id: " + good + "\n" +
		"        - id: " + good + "\n" +
		"        - bounds: fixed\n" +
		"title: Odd\n")
	codec := NewNotebookCodec()
	facts, entries, err := codec.Decode(body)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if len(entries) != 5 {
		t.Fatalf("%d entries read, want 5", len(entries))
	}
	nb := domain.NewNotebook(nil, facts, entries)
	if pages := nb.Pages(); len(pages) != 1 || pages[0].ID != good {
		t.Errorf("pages = %v, want %s alone", pages, good)
	}
	again, err := codec.Encode(nb.Facts(), nb.Entries())
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(again, body) {
		t.Errorf("written back\n%s\nwant\n%s", again, body)
	}
}

func TestNotebookCodec_Refuses(t *testing.T) {
	codec := NewNotebookCodec()
	for name, body := range map[string]string{
		"a body that will not parse": "a: [unclosed\n",
		"another kind":               "kind: chat\nexchanges: []\n",
		"no kind":                    "note:\n    pages: []\n",
		"markdown":                   "# A heading\n\nSome prose.\n",
		"pages that are a map":       "kind: digital-note\nnote:\n    pages:\n        id: x\n",
		"an entry that is a word":    "kind: digital-note\nnote:\n    pages:\n        - x\n",
	} {
		if _, _, err := codec.Decode([]byte(body)); err == nil {
			t.Errorf("%s: Decode accepted %q", name, body)
		}
	}
	page := domain.SieveBlock{ID: "p", Kind: domain.PageKind, Attrs: map[string]interface{}{"id": "p"}}
	for name, tc := range map[string]struct {
		facts map[string]interface{}
		pages []domain.SieveBlock
	}{
		"a fact named kind":                       {map[string]interface{}{"kind": "x"}, nil},
		"a page of another kind":                  {map[string]interface{}{"note": map[string]interface{}{}}, []domain.SieveBlock{{ID: "q", Kind: KindProse}}},
		"pages beside a note fact that is no map": {map[string]interface{}{"note": "x"}, []domain.SieveBlock{page}},
	} {
		if _, err := codec.Encode(tc.facts, tc.pages); err == nil {
			t.Errorf("%s: Encode accepted it", name)
		}
	}
}
