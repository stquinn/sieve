package block

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sieve/sieve/domain"
)

// Every notebook on disk reads as its page entries, in either shape, and is
// written in the shape that holds its pages alone, byte for byte that shape's
// golden: a file of the shape that held the notebook's facts beside its pages
// also hands back those facts, without the kind line and without the pages; a
// notebook with no pages keeps its empty list, and a page's transcript stays in
// its attrs as elements.
func TestNotebookCodec_EveryGoldenReadsAndIsWrittenInItsShape(t *testing.T) {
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
		want, err := os.ReadFile(filepath.Join("testdata", "notebooks", tc.golden+".notebook"))
		if err != nil {
			t.Fatal(err)
		}
		for _, shape := range []struct {
			name   string
			path   string
			legacy bool
		}{
			{"pages alone", filepath.Join("testdata", "notebooks", tc.golden+".notebook"), false},
			{"facts beside its pages", filepath.Join("testdata", "notebooks", "legacy", tc.golden+".block"), true},
		} {
			t.Run(tc.golden+"/"+shape.name, func(t *testing.T) {
				body, err := os.ReadFile(shape.path)
				if err != nil {
					t.Fatal(err)
				}
				pages, legacy, err := codec.Decode(body)
				if err != nil {
					t.Fatalf("Decode: %v", err)
				}
				if (legacy != nil) != shape.legacy {
					t.Errorf("legacy facts %v, want some: %t", legacy, shape.legacy)
				}
				if shape.legacy {
					if _, kind := legacy["kind"]; kind || legacy["title"] == nil {
						t.Errorf("legacy facts = %v", legacy)
					}
					if _, held := legacy["note"].(map[string]interface{})["pages"]; held {
						t.Errorf("the legacy facts hold the pages: %v", legacy["note"])
					}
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
				again, err := codec.Encode(pages)
				if err != nil {
					t.Fatalf("Encode: %v", err)
				}
				if !bytes.Equal(again, want) {
					t.Errorf("written\n%s\nwant\n%s", again, want)
				}
			})
		}
	}
}

// An entry whose id is not a valid UUID, is the nil UUID or repeats an earlier
// one's is read and written back with the rest, in either shape, and is not one
// of the notebook's pages.
func TestNotebookCodec_AnEntryWithABadIdIsKeptAndIsNoPage(t *testing.T) {
	const good = "019a0000-0000-7000-8000-000000000011"
	entries := "    - id: not-a-uuid\n" +
		"    - id: 00000000-0000-0000-0000-000000000000\n" +
		"    - id: " + good + "\n" +
		"    - id: " + good + "\n" +
		"    - bounds: fixed\n"
	body := []byte("kind: digital-note\npages:\n" + entries)
	codec := NewNotebookCodec()
	for name, read := range map[string][]byte{
		"pages alone":            body,
		"facts beside its pages": []byte("kind: digital-note\nid: 019a0000-0000-7000-8000-0000000000f0\nnote:\n    pages:\n" + strings.ReplaceAll(entries, "    -", "        -") + "title: Odd\n"),
	} {
		t.Run(name, func(t *testing.T) {
			pages, _, err := codec.Decode(read)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if len(pages) != 5 {
				t.Fatalf("%d entries read, want 5", len(pages))
			}
			nb := domain.NewNotebook(nil, nil, pages)
			if pages := nb.Pages(); len(pages) != 1 || pages[0].ID != good {
				t.Errorf("pages = %v, want %s alone", pages, good)
			}
			again, err := codec.Encode(nb.Entries())
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if !bytes.Equal(again, body) {
				t.Errorf("written\n%s\nwant\n%s", again, body)
			}
		})
	}
}

func TestNotebookCodec_Refuses(t *testing.T) {
	codec := NewNotebookCodec()
	for name, body := range map[string]string{
		"a body that will not parse":        "a: [unclosed\n",
		"another kind":                      "kind: chat\nexchanges: []\n",
		"no kind":                           "pages: []\n",
		"markdown":                          "# A heading\n\nSome prose.\n",
		"pages that are a map":              "kind: digital-note\npages:\n    id: x\n",
		"an entry that is a word":           "kind: digital-note\npages:\n    - x\n",
		"note.pages that are a map":         "kind: digital-note\nnote:\n    pages:\n        id: x\n",
		"a note.pages entry that is a word": "kind: digital-note\nnote:\n    pages:\n        - x\n",
	} {
		if _, _, err := codec.Decode([]byte(body)); err == nil {
			t.Errorf("%s: Decode accepted %q", name, body)
		}
	}
	if _, err := codec.Encode([]domain.SieveBlock{{ID: "q", Kind: KindProse}}); err == nil {
		t.Error("Encode accepted a page of another kind")
	}
}
