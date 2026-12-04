package ink

import (
	"crypto/sha256"
	"slices"
	"testing"

	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
)

// A notebook from before its pages had logs is filled in by the pass at start: every page present
// is given its log and names its origin and its log, which an open notebook hears as that page
// updated, once; the same pass again writes nothing and is heard by nobody.
func TestPageLogs_ReconcileFillsInANotebookFromBefore(t *testing.T) {
	rig := newImagesRig(t, header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed), pageAdd(page(2), 1, nil, link.BoundsUnbounded),
		strokeAdd(page(1), stroke(1)), noteProperty("x.later", "a"), strokeAdd(page(2), stroke(2), offSheet))
	if err := rig.replicas.End(); err != nil {
		t.Fatal(err)
	}
	uuid, pages := rig.uuid(), []link.ID{page(1), page(2)}
	before, err := rig.notebooks.Update(uuid, func(nb *domain.Notebook) {
		for _, p := range pages {
			nb.EditPage(p.String(), func(pg *domain.SieveBlock) {
				delete(pg.Attrs, AttrPageOrigin)
				delete(pg.Attrs, AttrPageStrokes)
			})
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		if err := rig.notebooks.DeleteAsset(before, pageLogName(p)); err != nil {
			t.Fatal(err)
		}
	}
	_, heard := openInEditor(t, rig.store, rig.notebooks, uuid)
	updated := func(p link.ID) string {
		return "updated " + p.String() + " status=COMPLETE origin=true strokes=true image=false drawing=false name="
	}

	for _, pass := range []struct {
		name  string
		heard []string
	}{
		{"filling in", []string{updated(page(1)), updated(page(2))}},
		{"again", nil},
	} {
		version := rig.notebook().Version()
		rig.pageLogsWritten(rig.notebook())
		NewPageLogs(rig.notebooks).Reconcile()
		c := rig.notebook()
		rig.expectPageLogs(c, rig.appended)
		if got := heard.take(); !slices.Equal(got, pass.heard) {
			t.Errorf("%s: heard %q, want %q", pass.name, got, pass.heard)
		}
		if wrote := c.Version() != version; wrote != (pass.heard != nil) {
			t.Errorf("%s: version %d → %d", pass.name, version, c.Version())
		}
		if pass.heard == nil {
			if written := rig.pageLogsWritten(c); written != nil {
				t.Errorf("%s: wrote %q", pass.name, written)
			}
		}
	}
}

// A page is read from its own log followed by what of the records not yet written is about it or
// about no page, at the key of the notebook's whole log with them: the export and key the note read
// gives are the ones a replay of that whole log gives, and so is the key it stands at. A page the
// stored log does not hold present, and records that are not the next of the log, are not read.
func TestPageLogs_ReadAPageAsTheWholeLogWithWhatIsUnwritten(t *testing.T) {
	stored := []link.Record{header("Ideas"), pageAdd(page(1), 0, ruled, link.BoundsFixed), strokeAdd(page(1), stroke(1)),
		pageAdd(page(2), 1, nil, link.BoundsFixed), strokeAdd(page(2), stroke(2), offSheet), noteProperty("x.later", "a")}
	for _, tc := range []struct {
		name string
		page link.ID
		tail []link.Record
		// gap numbers the tail from this many seqs past the next; short cuts its last byte.
		gap   uint32
		short bool
		read  bool
	}{
		{name: "with nothing unwritten", page: page(1), read: true},
		{name: "with a stroke on the page", page: page(1), tail: []link.Record{strokeAdd(page(1), stroke(3))}, read: true},
		{name: "with a stroke on another page", page: page(1), tail: []link.Record{strokeAdd(page(2), stroke(3))}, read: true},
		{name: "with records about no page", page: page(2), read: true,
			tail: []link.Record{noteProperty("x.later", "b"), header("Renamed"), strokeAdd(page(2), stroke(3))}},
		{name: "with the page removed and added back", page: page(2), read: true,
			tail: []link.Record{pageRemove(page(2)), strokeAdd(page(2), stroke(3)), pageAdd(page(2), 0, nil, link.BoundsFixed)}},
		{name: "with another page added", page: page(1), read: true,
			tail: []link.Record{pageAdd(page(3), 2, nil, link.BoundsFixed), strokeAdd(page(3), stroke(3))}},
		{name: "of a page the stored log does not hold", page: page(3), tail: []link.Record{pageAdd(page(3), 2, nil, link.BoundsFixed)}},
		{name: "with a record past a gap", page: page(1), tail: []link.Record{strokeAdd(page(1), stroke(3))}, gap: 1},
		{name: "with a line cut short", page: page(1), tail: []link.Record{strokeAdd(page(1), stroke(3))}, short: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newImagesRig(t, stored...)
			nb := rig.notebook()
			for i := range tc.tail {
				tc.tail[i].Seq = uint32(len(stored)+1+i) + tc.gap
			}
			tail := jsonlOf(t, tc.tail)
			if tc.short {
				tail = tail[:len(tail)-1]
			}
			got, ok := rig.replicas.logs.read(nb, tc.page, tail)
			if ok != tc.read {
				t.Fatalf("read %t, want %t", ok, tc.read)
			}
			if !ok {
				return
			}
			whole := append(rig.asset(nb, StrokesKey), tail...)
			cursor, n := NewStrokeBasedNote(nb.UUID()).Read(whole)
			if want := (logKey{sum: sha256.Sum256(whole), length: n, seq: cursor.Seq}); n != len(whole) || got.at != want {
				t.Errorf("stands at %s, the whole log at %s", got.at, want)
			}
			replay, own := ReadStrokeBasedNote(nb.UUID(), whole), ReadPageLog(nb.UUID(), got.log)
			i, j := replay.present(tc.page), own.present(tc.page)
			if i < 0 || j < 0 {
				t.Fatalf("the page is at %d of the whole log and %d of its own", i, j)
			}
			for _, view := range []func(*StrokeBasedNote, int) (string, error){
				func(n *StrokeBasedNote, i int) (string, error) { raw, err := n.ExportPage(i); return string(raw), err },
				(*StrokeBasedNote).PageKey,
			} {
				want, werr := view(replay, i)
				gave, gerr := view(own, j)
				if werr != nil || gerr != nil || gave != want {
					t.Errorf("its own log gives %s (%v), the whole log %s (%v)", gave, gerr, want, werr)
				}
			}
		})
	}
}
