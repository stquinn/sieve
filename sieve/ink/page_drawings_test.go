package ink

import (
	"bytes"
	"slices"
	"testing"

	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
)

// drawingSVG is a drawing of a page stamped as made at key by renderer.
func drawingSVG(key, renderer string) []byte {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg" data-ink-key="` + key + `" data-ink-renderer="` + renderer + `"><g/></svg>`)
}

// drawingName is the asset a drawing of page p made at key is kept as.
func drawingName(p link.ID, key string) string { return "drawing-" + p.String() + "-" + key + ".svg" }

// Keeping a page's drawing saves it as drawing-{page}-{key}.svg and names it in the page's drawing
// attr, which an open notebook hears as that page updated; the drawing it supersedes, a drawing of
// another key or one kept as notebook-{page}.svg, is deleted, and another page's is kept. Keeping
// again the drawing the page names writes nothing; the same key drawn by another renderer replaces
// the asset under the address the page already names. Kept reads the drawing the attr names, only
// for the renderer that made it, and never a notebook-{page}.svg.
func TestPageDrawings_KeepNamesTheDrawingInItsPage(t *testing.T) {
	rig := newImagesRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed),
		pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(1), stroke(1)))
	uuid, drawings := rig.uuid(), NewPageDrawings(rig.svc)
	unnamed := "notebook-" + page(1).String() + ".svg"
	if _, err := rig.notebooks.SaveAsset(rig.notebook(), unnamed, drawingSVG("00ff-1-1", "2")); err != nil {
		t.Fatal(err)
	}
	if svg, key := drawings.Kept(uuid, page(1), "2"); svg != nil || key != "" {
		t.Errorf("a notebook-{page}.svg was read: %q at %q", svg, key)
	}
	if err := drawings.Keep(uuid, page(2), "00ff-2-1", drawingSVG("00ff-2-1", "2")); err != nil {
		t.Fatal(err)
	}
	_, heard := openInEditor(t, rig.store, rig.notebooks, uuid)
	updated := "updated " + page(1).String() + " status=COMPLETE origin=true strokes=true image=false drawing=true name="

	for _, step := range []struct {
		name, key, renderer string
		heard               []string
		// gone are the assets the keep deleted.
		gone []string
	}{
		{"the first drawing", "00ff-1-1", "2", []string{updated}, []string{unnamed}},
		{"the same drawing again", "00ff-1-1", "2", nil, nil},
		{"the same key by another renderer", "00ff-1-1", "3", nil, nil},
		{"a drawing of a new key", "00ff-1-2", "3", []string{updated}, []string{drawingName(page(1), "00ff-1-1")}},
	} {
		version := rig.notebook().Version()
		if err := drawings.Keep(uuid, page(1), step.key, drawingSVG(step.key, step.renderer)); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if got := heard.take(); !slices.Equal(got, step.heard) {
			t.Errorf("%s: heard %q, want %q", step.name, got, step.heard)
		}
		nb := rig.notebook()
		if wrote := nb.Version() != version; wrote != (step.heard != nil) {
			t.Errorf("%s: version %d → %d", step.name, version, nb.Version())
		}
		want := domain.NewLeafAddress(uuid, drawingName(page(1), step.key)).String()
		if pg, _ := nb.Page(page(1).String()); pg.StringAttr(AttrPageDrawing) != want {
			t.Errorf("%s: the page names %q, want %q", step.name, pg.StringAttr(AttrPageDrawing), want)
		}
		if got := rig.asset(nb, drawingName(page(1), step.key)); !bytes.Equal(got, drawingSVG(step.key, step.renderer)) {
			t.Errorf("%s: kept %q", step.name, got)
		}
		for _, asset := range step.gone {
			if rig.assetOrNil(nb, asset) != nil {
				t.Errorf("%s: %s was not deleted", step.name, asset)
			}
		}
		if rig.assetOrNil(nb, drawingName(page(2), "00ff-2-1")) == nil {
			t.Errorf("%s: page 2's drawing was deleted", step.name)
		}
		if svg, key := drawings.Kept(uuid, page(1), step.renderer); !bytes.Equal(svg, drawingSVG(step.key, step.renderer)) || key != step.key {
			t.Errorf("%s: Kept = %q at %q", step.name, svg, key)
		}
		if svg, _ := drawings.Kept(uuid, page(1), "9"); svg != nil {
			t.Errorf("%s: another renderer was handed %q", step.name, svg)
		}
	}
}

// A drawing that does not say it was made at the key it is kept at, and a drawing of a page the
// notebook does not hold, are refused, and keep nothing.
func TestPageDrawings_RefusesADrawingItCannotName(t *testing.T) {
	rig := newImagesRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed))
	uuid, drawings := rig.uuid(), NewPageDrawings(rig.svc)
	for _, tc := range []struct {
		name string
		page link.ID
		key  string
		svg  []byte
	}{
		{"made at another key", page(1), "00ff-1-1", drawingSVG("00ff-1-2", "2")},
		{"saying no key", page(1), "00ff-1-1", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><g/></svg>`)},
		{"of a page not held", page(2), "00ff-1-1", drawingSVG("00ff-1-1", "2")},
	} {
		if err := drawings.Keep(uuid, tc.page, tc.key, tc.svg); err == nil {
			t.Errorf("%s: kept", tc.name)
		}
		nb := rig.notebook()
		if pg, _ := nb.Page(page(1).String()); pg.StringAttr(AttrPageDrawing) != "" || rig.assetOrNil(nb, drawingName(tc.page, tc.key)) != nil {
			t.Errorf("%s: something was kept", tc.name)
		}
	}
}
