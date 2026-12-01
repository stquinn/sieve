package editor

import (
	"errors"
	"strings"
	"testing"

	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/store"
)

// inkedKind is a code block whose containers are born in domain.DigitalInk, which
// keeps no history.
const inkedKind = "test-inked-code"

type inkedCode struct{ *processors.CodeBlockProcessor }

func (inkedCode) ContainerCategory() store.Category { return domain.DigitalInk }

// A container resolves at container grain and at each leaf whatever category it
// is born in; a pinned address resolves to the version it names where the
// category keeps history, and is not found where it keeps none.
func TestBlockSource_Resolve(t *testing.T) {
	for _, tc := range []struct {
		kind         string
		keepsHistory bool
	}{
		{containerKind, true},
		{inkedKind, false},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			kind, keepsHistory := tc.kind, tc.keepsHistory
			containers, ds, _ := newTestContainers(t)
			block.RegisterProcessor(inkedCode{&processors.CodeBlockProcessor{FencedDeserializer: block.FencedDeserializer{Kind: inkedKind}}})
			source := NewBlockSource(containers)

			c, err := containers.Create(kind, map[string]interface{}{
				"title": "old", "summary": "the summary", "source": "old source", "aliases": []string{"sticky-name"},
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			uuid := c.UUID()
			if _, err := containers.SaveAsset(c, "strokes.jsonl", []byte("12345")); err != nil {
				t.Fatalf("SaveAsset: %v", err)
			}
			c.Merge(map[string]interface{}{"mark": "kept"})
			c, err = containers.Save(c)
			if err != nil {
				t.Fatalf("Save: %v", err)
			}
			pinned := "1"
			c.Merge(map[string]interface{}{"title": "new", "source": "new source"})
			if _, err := containers.Save(c); err != nil {
				t.Fatalf("Save: %v", err)
			}

			type row struct {
				name, uri, wantID, wantKind, wantTitle, wantBody string
				wantAttrs                                        bool
			}
			rows := []row{
				{"container", "sieve://" + uuid, uuid, kind, "new", "new source", true},
				{"block leaf", "sieve://" + uuid + "/" + uuid, uuid, kind, "new", "new source", true},
				{"alias leaf", "sieve://" + uuid + "/sticky-name", uuid, kind, "new", "new source", true},
				{"asset leaf", "sieve://" + uuid + "/strokes.jsonl", "strokes.jsonl", domain.NodeKindAsset, "strokes.jsonl", "", false},
			}
			notFound := map[string]string{
				"unwritten version": "sieve://" + uuid + "?version=99",
				"unknown leaf":      "sieve://" + uuid + "/no-such-leaf",
			}
			if keepsHistory {
				rows = append(rows, row{"pinned container", "sieve://" + uuid + "?version=" + pinned, uuid, kind, "old", "old source", true})
			} else {
				notFound["pinned container"] = "sieve://" + uuid + "?version=" + pinned
			}
			for _, tc := range rows {
				t.Run(tc.name, func(t *testing.T) {
					node, err := source.Resolve(mustAddress(t, tc.uri))
					if err != nil {
						t.Fatalf("Resolve: %v", err)
					}
					if node.ID != tc.wantID || node.Kind != tc.wantKind || node.Title != tc.wantTitle || !strings.Contains(node.Body, tc.wantBody) {
						t.Errorf("node = %+v", node)
					}
					if tc.wantAttrs != (node.Attrs != nil) {
						t.Errorf("Attrs = %v, want present=%v", node.Attrs, tc.wantAttrs)
					}
					if want := c.Storable().Root(); node.Root != want || want == "" {
						t.Errorf("root = %q, want the container's own %q, at every grain", node.Root, want)
					}
					if tc.wantAttrs && (node.Attrs["mark"] != "kept" || node.Summary != "the summary") {
						t.Errorf("descriptor lost the map: %+v", node)
					}
				})
			}

			doc, err := ds.New()
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			notFound["a document"] = "sieve://" + doc.UUID()
			notFound["nothing"] = "sieve://" + testMissingUUID
			for name, uri := range notFound {
				if _, err := source.Resolve(mustAddress(t, uri)); !errors.Is(err, domain.ErrNodeNotFound) {
					t.Errorf("%s: err = %v, want ErrNodeNotFound", name, err)
				}
			}
		})
	}
}
