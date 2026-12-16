package notebook

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"sieve/ident"
	"sieve/sieve/domain"
	"sieve/sieve/ink"
	"sieve/sieve/ink/link"
)

// streamLog is the note Ideas whose one page, page 1, is fixed, and then ops, numbered from seq 1.
func streamLog(ops ...link.Record) []link.Record {
	return logOf(append([]link.Record{header("Ideas"), pageAdd(page(1), 0, nil, link.BoundsFixed)}, ops...)...)
}

// boardLog is the note Board whose one page, page 1, is a whiteboard.
func boardLog() []link.Record {
	return logOf(header("Board"), pageAdd(page(1), 0, nil, link.BoundsUnbounded))
}

// otherNote is a second note, of id note, titled title, whose one page is p.
func otherNote(note link.ID, title string, p link.ID, bounds link.Bounds) []link.Record {
	h := header(title)
	h.Note = note
	return logOf(h, pageAdd(p, 0, nil, bounds))
}

// unit is n page units as a live record carries them.
func unit(n float64) int32 { return int32(n * 32768) }

// streamRig is an inkRig, Ink enabled under linkKey, whose service tells it every InkEvent,
// recorded in one line each under the uuid it is for. A view's requests are made by calling the
// service's ink verbs with the view's uuid. It is built inside a synctest bubble.
type streamRig struct {
	*inkRig

	mu   sync.Mutex
	sent map[string][]string
}

func newStreamRig(t *testing.T, records []link.Record) *streamRig {
	t.Helper()
	rig := &streamRig{inkRig: newInkRig(t, records), sent: map[string][]string{}}
	rig.ink = rig
	rig.svc = rig.newService()
	rig.enable(linkKey)
	return rig
}

// Ink records e under the uuid it is for.
func (rig *streamRig) Ink(e InkEvent) {
	line := rig.line(e)
	rig.mu.Lock()
	defer rig.mu.Unlock()
	rig.sent[e.UUID] = append(rig.sent[e.UUID], line)
}

// frames is every event told for uuid, in order, once the bubble has settled.
func (rig *streamRig) frames(uuid string) []string {
	synctest.Wait()
	rig.mu.Lock()
	defer rig.mu.Unlock()
	return slices.Clone(rig.sent[uuid])
}

// container is the uuid of the notebook holding the note; it fails unless one note is held.
func (rig *streamRig) container() string {
	rig.t.Helper()
	notes := rig.svc.Status().Notes
	if len(notes) != 1 {
		rig.t.Fatalf("notes %+v", notes)
	}
	return notes[0].UUID
}

// titled is the uuid of the notebook holding the note titled title.
func (rig *streamRig) titled(title string) string {
	rig.t.Helper()
	for _, n := range rig.svc.Status().Notes {
		if n.Title == title {
			return n.UUID
		}
	}
	rig.t.Fatalf("no note %q", title)
	return ""
}

// view is the uuid of the Live view.
func (rig *streamRig) view() string { return rig.svc.LiveView().UUID() }

// session runs one session that serves records as the note's log, until it has done all it can,
// then stops the service. It fails unless the note records' header names was caught up to their
// last seq.
func (rig *streamRig) session(records []link.Record) {
	rig.t.Helper()
	rig.companion.SetRecords(records)
	rig.start()
	head := records[len(records)-1].Seq
	rig.settled("caught up", func(st Status) bool {
		for _, n := range st.Notes {
			if n.Title == records[0].Title {
				return connected(st) && n.Seq == head
			}
		}
		return false
	})
	rig.svc.Stop()
}

// live starts the service and fails unless the tablet is then live on the notebook uuid.
func (rig *streamRig) live(uuid string) {
	rig.t.Helper()
	rig.start()
	rig.settled("live", func(Status) bool { return rig.svc.Live().Container == uuid })
}

// mirrored starts the service and fails unless the Live view then mirrors the notebook uuid.
func (rig *streamRig) mirrored(uuid string) {
	rig.t.Helper()
	rig.start()
	rig.settled("mirrored", func(Status) bool {
		mirrored, _ := rig.svc.LiveView().Mirrors()
		return mirrored == uuid
	})
}

// replies asks the service, as view, for page, as a view of renderer asks ("" for none): the
// answer and every event after it, or the refusal alone.
func (rig *streamRig) replies(view, page, renderer string) []interface{} {
	answer, err := rig.svc.InkPage(view, page, renderer)
	if err != nil {
		return []interface{}{err}
	}
	got := []interface{}{answer}
	for _, e := range answer.After {
		got = append(got, e)
	}
	return got
}

// ask is replies in one line each.
func (rig *streamRig) ask(view string, p link.ID) []string {
	var lines []string
	for _, item := range rig.replies(view, p.String(), "") {
		lines = append(lines, rig.line(item))
	}
	return lines
}

// answer is the answer to view's ask of p as a view of renderer; it fails the test on a refusal.
func (rig *streamRig) answer(view string, p link.ID, renderer string) InkPageAnswer {
	rig.t.Helper()
	answer, err := rig.svc.InkPage(view, p.String(), renderer)
	if err != nil {
		rig.t.Fatalf("the page was refused: %v", err)
	}
	return answer
}

// line is an event, a page answer or a refusal in one line.
func (*streamRig) line(item interface{}) string {
	switch f := item.(type) {
	case InkEvent:
		switch f.Change {
		case InkLivePage:
			if !f.Live {
				return "not live"
			}
			return "live " + f.PageID + " in " + f.View
		case InkLive:
			records := make([]string, len(f.Records))
			for i, r := range f.Records {
				tool := ""
				if r.Tool != nil {
					tool = *r.Tool
				}
				records[i] = fmt.Sprintf("%s %d %s %d (%g, %g) %g %d", r.Record, r.Stroke, tool, r.WidthClass, r.X, r.Y, r.Pressure, r.TMillis)
			}
			return "ink " + strings.Join(records, "; ")
		case InkStrokeAdded:
			return fmt.Sprintf("added %d %s %s", f.Seq, f.PageID, f.Stroke.ID)
		case InkStrokeRemoved:
			return fmt.Sprintf("removed %d %s %s", f.Seq, f.PageID, f.StrokeID)
		case InkLogRestarted:
			return "restarted"
		}
	case InkPageAnswer:
		if f.Drawing != "" {
			return fmt.Sprintf("drawing %s @%d", f.PageID, f.Seq)
		}
		var exported InkPageExport
		_ = json.Unmarshal(f.Page, &exported)
		strokes := make([]string, len(exported.Strokes))
		for i, s := range exported.Strokes {
			strokes[i] = s.ID
		}
		return fmt.Sprintf("page %s @%d %s %v", f.PageID, f.Seq, exported.Note.Title, strokes)
	case error:
		var refused *PageRefused
		if errors.As(f, &refused) && refused.Reason != "" {
			return string(refused.Reason) + " " + refused.PageID
		}
		if errors.As(f, &refused) {
			return "refused " + refused.PageID
		}
		return "error " + f.Error()
	}
	return fmt.Sprintf("%T", item)
}

// The page asked for is answered in the export shape at the seq its log reaches; a page the note
// does not have, a page that is no id, and a uuid that names no notebook are refused with no page.
func TestInkStream_AnswersAPageAndRefusesWhatIsNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := streamLog(strokeAdd(page(1), stroke(1)), strokeAdd(page(1), stroke(2)))
		rig := newStreamRig(t, records)
		rig.session(records)
		uuid, nothing := rig.container(), ident.New()
		for _, c := range []struct {
			view, page, want string
		}{
			{uuid, page(1).String(), fmt.Sprintf("page %s @%d Ideas [%s %s]", page(1), len(records), stroke(1), stroke(2))},
			{uuid, page(2).String(), "refused " + page(2).String()},
			{uuid, "first", "refused first"},
			{nothing, page(1).String(), "refused " + page(1).String()},
		} {
			got := rig.replies(c.view, c.page, "")
			if len(got) != 1 || rig.line(got[0]) != c.want {
				t.Errorf("page %q asked of %s answered %v, want %q", c.page, c.view, got, c.want)
			}
		}
	})
}

// A page asked of a note with no published log, the empty page among them, is refused as syncing,
// and the view holds the note: it is told the log restarted as the service sets the note's replica
// aside and again as the tablet's records are published, and the page is then answered as the log
// stands.
func TestInkStream_ANoteWithNoPublishedLogIsSyncing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := streamLog(strokeAdd(page(1), stroke(1)))
		rig := newStreamRig(t, records)
		rig.session(records)
		uuid := rig.container()
		held, err := rig.svc.Load(uuid)
		if err != nil {
			t.Fatal(err)
		}
		if err := rig.svcStore.DeleteAsset(held.Storable().Category(), held.UUID(), StrokesKey); err != nil {
			t.Fatal(err)
		}

		for _, p := range []string{page(1).String(), ""} {
			if got := rig.replies(uuid, p, ""); len(got) != 1 || rig.line(got[0]) != string(domain.RefusalSyncing)+" "+p {
				t.Errorf("page %q answered %v", p, got)
			}
		}
		rig.session(records)
		if got := rig.frames(uuid); !slices.Equal(got, []string{"restarted", "restarted"}) {
			t.Errorf("the view refused as syncing was told %q", got)
		}
		if got, want := rig.ask(uuid, page(1)), []string{fmt.Sprintf("page %s @%d Ideas [%s]", page(1), len(records), stroke(1))}; !slices.Equal(got, want) {
			t.Errorf("after the restart, answered %q, want %q", got, want)
		}
	})
}

// While a view holds a note's page, a session tells it, in the tablet's order, the live page, the
// live records with a view among them, the strokes committed above the seq it was answered at and
// nothing for a page added, and that the page is no longer live when the session ends. A uuid
// holding no note is told none of it.
func TestInkStream_ASessionReachesTheViewHoldingTheNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := streamLog(strokeAdd(page(1), stroke(1)))
		all := streamLog(strokeAdd(page(1), stroke(1)), strokeAdd(page(1), stroke(2)), strokeRemove(page(1), stroke(1)),
			strokeAdd(page(1), stroke(2)), pageAdd(page(2), 1, nil, link.BoundsFixed))
		rig := newStreamRig(t, first)
		rig.session(first)
		uuid, nothing := rig.container(), ident.New()
		if answer := rig.answer(uuid, page(1), ""); answer.Seq != uint32(len(first)) {
			t.Fatalf("answered at seq %d", answer.Seq)
		}

		rig.companion.Live = true
		rig.companion.Ink = liveFrame{}.begin(7, link.ToolPencil, 1, 100, unit(0.5), unit(0.25)).
			point(7, 8192, 16384, 65535, 0, 0, 125).view(unit(-1), unit(2))
		rig.session(all)

		p1 := page(1).String()
		want := []string{
			"live " + p1 + " in " + rig.view(),
			"ink begin 7 pencil 1 (0.5, 0.25) 0 0; point 7  0 (0.75, 0.75) 1 25; view 0  0 (-1, 2) 0 0",
			"added 4 " + p1 + " " + stroke(2).String(),
			"removed 5 " + p1 + " " + stroke(1).String(),
			"not live",
		}
		if got := rig.frames(uuid); !slices.Equal(got, want) {
			t.Errorf("the note's view was told\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		if got := rig.frames(nothing); len(got) != 0 {
			t.Errorf("a uuid holding no note was told %q", got)
		}
	})
}

// A view that releases its note is told nothing of the strokes a later session commits.
func TestInkStream_AViewThatReleasesItsNoteIsToldNoMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := streamLog(strokeAdd(page(1), stroke(1)))
		rig := newStreamRig(t, first)
		rig.session(first)
		uuid := rig.container()
		rig.answer(uuid, page(1), "")
		before := rig.frames(uuid)

		rig.svc.ReleaseInk(uuid)
		rig.session(streamLog(strokeAdd(page(1), stroke(1)), strokeAdd(page(1), stroke(3))))
		if got := rig.frames(uuid); !slices.Equal(got, before) {
			t.Errorf("after the release: told %q", got[len(before):])
		}
	})
}

// A view that opens a note while the tablet is writing in it is told the live page, and the Live
// view mirroring it, after every page answer.
func TestInkStream_ANoteOpenedWhileLiveIsToldItsLivePage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := streamLog(strokeAdd(page(1), stroke(1)))
		rig := newStreamRig(t, records)
		rig.session(records)
		uuid := rig.container()
		rig.companion.Live = true
		rig.live(uuid)

		want := []string{fmt.Sprintf("page %s @%d Ideas [%s]", page(1), len(records), stroke(1)), "live " + page(1).String() + " in " + rig.view()}
		for _, answer := range []string{"the first answer", "a later answer"} {
			if got := rig.ask(uuid, page(1)); !slices.Equal(got, want) {
				t.Errorf("%s: %q, want %q", answer, got, want)
			}
		}
	})
}

// A note whose replica is set aside while a view holds its page restarts from the new log: the view
// is told the log restarted as the replica is set aside and again as the new log is published, and
// nothing else, and a page asked for again is answered from the new log at its head.
func TestInkStream_ARestartedLogReachesTheViewHoldingTheNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := streamLog(strokeAdd(page(1), stroke(1)))
		all := streamLog(strokeAdd(page(1), stroke(1)), strokeAdd(page(1), stroke(2)), strokeAdd(page(1), stroke(3)))
		rig := newStreamRig(t, first)
		rig.session(first)
		uuid := rig.container()
		rig.answer(uuid, page(1), "")

		rig.companion.CorruptHead = true
		rig.session(all)
		if got := rig.frames(uuid); !slices.Equal(got, []string{"restarted", "restarted"}) {
			t.Errorf("the view was told %q, want the two restarts alone", got)
		}
		want := []string{fmt.Sprintf("page %s @%d Ideas [%s %s %s]", page(1), len(all), stroke(1), stroke(2), stroke(3))}
		if got := rig.ask(uuid, page(1)); !slices.Equal(got, want) {
			t.Errorf("asked again: %q, want %q", got, want)
		}
	})
}

// While a note is live, the Live view is answered its pages from the note's own replay, and is told
// exactly what the note's own view is told, each once and in the tablet's order: the live page, the
// live records with a view among them, the strokes committed above the seq each was answered at,
// and the page no longer live.
func TestInkStream_TheLiveViewMirrorsTheLiveNoteBesideItsOwnView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := streamLog(strokeAdd(page(1), stroke(1)))
		all := streamLog(strokeAdd(page(1), stroke(1)), strokeAdd(page(1), stroke(2)), strokeRemove(page(1), stroke(1)),
			pageAdd(page(2), 1, nil, link.BoundsFixed))
		rig := newStreamRig(t, first)
		rig.session(first)
		uuid, view := rig.container(), rig.view()
		rig.companion.Live = true
		rig.mirrored(uuid)
		for _, asker := range []string{uuid, view} {
			if answer := rig.answer(asker, page(1), ""); answer.Seq != uint32(len(first)) {
				t.Fatalf("%s answered %+v", asker, answer)
			}
		}
		rig.svc.Stop()
		ownBefore, viewBefore := len(rig.frames(uuid)), len(rig.frames(view))

		rig.companion.Ink = liveFrame{}.begin(7, link.ToolPen, 2, 100, unit(0.5), unit(0.25)).view(unit(2), unit(2))
		rig.session(all)
		p1 := page(1).String()
		want := []string{
			"live " + p1 + " in " + view,
			"ink begin 7 pen 2 (0.5, 0.25) 0 0; view 0  0 (2, 2) 0 0",
			"added 4 " + p1 + " " + stroke(2).String(),
			"removed 5 " + p1 + " " + stroke(1).String(),
			"not live",
		}
		for _, told := range []struct {
			name, uuid string
			before     int
		}{{"the note's view", uuid, ownBefore}, {"the Live view", view, viewBefore}} {
			if got := rig.frames(told.uuid)[told.before:]; !slices.Equal(got, want) {
				t.Errorf("%s was told\n%s\nwant\n%s", told.name, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		}
	})
}

// A note held by its own view and by the Live view is held until both have released it: the
// strokes a session commits reach each view that still holds it.
func TestInkStream_ANoteIsHeldUntilEveryViewHoldingItReleasesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := streamLog(strokeAdd(page(1), stroke(1)))
		rig := newStreamRig(t, records)
		rig.session(records)
		uuid, view := rig.container(), rig.view()
		rig.companion.Live = true
		rig.mirrored(uuid)
		rig.answer(uuid, page(1), "")
		rig.answer(view, page(1), "")

		rig.svc.Stop()
		added := func(uuid string, before int) bool {
			return slices.ContainsFunc(rig.frames(uuid)[before:], func(l string) bool { return strings.HasPrefix(l, "added ") })
		}

		rig.svc.ReleaseInk(uuid)
		own, mirror := len(rig.frames(uuid)), len(rig.frames(view))
		rig.session(streamLog(strokeAdd(page(1), stroke(1)), strokeAdd(page(1), stroke(2))))
		if added(uuid, own) || !added(view, mirror) {
			t.Errorf("with the note's own view released: it was told %q, the Live view %q", rig.frames(uuid)[own:], rig.frames(view)[mirror:])
		}
		rig.svc.ReleaseInk(view)
		own, mirror = len(rig.frames(uuid)), len(rig.frames(view))
		rig.session(streamLog(strokeAdd(page(1), stroke(1)), strokeAdd(page(1), stroke(2)), strokeAdd(page(1), stroke(3))))
		if added(uuid, own) || added(view, mirror) {
			t.Errorf("with both views released: the note's was told %q, the Live view %q", rig.frames(uuid)[own:], rig.frames(view)[mirror:])
		}
	})
}

// When the tablet moves from one note to another, the old note is let go for the Live view, which
// is told the new live page and none of the old note's strokes, and is answered its pages from the
// new note alone.
func TestInkStream_TheLiveViewFollowsTheTabletFromNoteToNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		board, boardPage := testID(0xb0), testID(0x21)
		first := streamLog(strokeAdd(page(1), stroke(1)))
		rig := newStreamRig(t, first)
		rig.companion.SetNote(board, otherNote(board, "Board", boardPage, link.BoundsUnbounded))
		rig.session(first)
		ideas, view := rig.titled("Ideas"), rig.view()
		rig.companion.Live = true
		rig.mirrored(ideas)
		rig.answer(view, page(1), "")
		rig.svc.Stop()
		before := len(rig.frames(view))

		rig.companion.LiveOf, rig.companion.Page = board, boardPage
		rig.session(streamLog(strokeAdd(page(1), stroke(1)), strokeAdd(page(1), stroke(5))))
		if got, want := rig.frames(view)[before:], []string{"live " + boardPage.String() + " in " + view, "not live"}; !slices.Equal(got, want) {
			t.Errorf("the Live view was told %q, want %q", got, want)
		}
		if got, want := rig.ask(view, boardPage), []string{fmt.Sprintf("page %s @2 Board []", boardPage)}; !slices.Equal(got, want) {
			t.Errorf("the Board's page: %q, want %q", got, want)
		}
		if got, want := rig.ask(view, page(1)), []string{"refused " + page(1).String()}; !slices.Equal(got, want) {
			t.Errorf("a page of the note no longer live: %q, want %q", got, want)
		}
	})
}

// newWindowRig is a rig whose note is the whiteboard of boardLog, its own view holding its page,
// and live on the tablet, which has sent feed. It answers the note's notebook.
func newWindowRig(t *testing.T, feed []byte) (*streamRig, string) {
	t.Helper()
	records := boardLog()
	rig := newStreamRig(t, records)
	rig.session(records)
	uuid := rig.container()
	rig.answer(uuid, page(1), "")
	rig.companion.Live, rig.companion.Ink = true, feed
	rig.live(uuid)
	return rig, uuid
}

// In the Live view an answer for the live page is followed by its live page and then by the
// tablet's window, the last VIEW's top-left or before any VIEW the last BEGIN's origin, every time
// it is asked, so a mirror mounted after the tablet last moved is put where the tablet is.
func TestInkStream_TheLiveViewIsToldTheTabletsWindowAfterAnAnswer(t *testing.T) {
	for _, c := range []struct {
		name   string
		feed   liveFrame
		window string
	}{
		{"a view", liveFrame{}.view(unit(-3), unit(-1.75)), "(-3, -1.75)"},
		{"a begin's origin, before any view", liveFrame{}.begin(7, link.ToolPen, 2, 100, unit(2), unit(1.5)), "(2, 1.5)"},
		{"the view, over a later begin", liveFrame{}.view(unit(-3), unit(-1.75)).begin(7, link.ToolPen, 2, 100, unit(2), unit(1.5)), "(-3, -1.75)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, _ := newWindowRig(t, c.feed)
				want := []string{"page " + page(1).String() + " @2 Board []", "live " + page(1).String() + " in " + rig.view(),
					"ink view 0  0 " + c.window + " 0 0"}
				for _, answer := range []string{"the first answer", "a later answer"} {
					if got := rig.ask(rig.view(), page(1)); !slices.Equal(got, want) {
						t.Errorf("after %s: %q, want %q", answer, got, want)
					}
				}
			})
		})
	}
}

// The tablet's window is told to the Live view alone, and only while the page is live.
func TestInkStream_TheTabletsWindowIsToldOnlyToTheLiveViewWhileThePageIsLive(t *testing.T) {
	for _, c := range []struct {
		name    string
		stopped bool
		asker   func(rig *streamRig, uuid string) string
		want    func(rig *streamRig) []string
	}{
		{"the note's own view", false, func(_ *streamRig, uuid string) string { return uuid },
			func(rig *streamRig) []string {
				return []string{"page " + page(1).String() + " @2 Board []", "live " + page(1).String() + " in " + rig.view()}
			}},
		{"the Live view, once the page is no longer live", true, func(rig *streamRig, _ string) string { return rig.view() },
			func(*streamRig) []string { return []string{"page " + page(1).String() + " @2 Board []"} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, uuid := newWindowRig(t, liveFrame{}.view(unit(-3), unit(-1.75)))
				if c.stopped {
					rig.svc.Stop()
				}
				if got, want := rig.ask(c.asker(rig, uuid), page(1)), c.want(rig); !slices.Equal(got, want) {
					t.Errorf("answered %q, want %q", got, want)
				}
			})
		})
	}
}

// The tablet's window is the live page's: once the tablet has gone to another note and back, the
// window it had is not replayed until it says again where it is.
func TestInkStream_TheTabletsWindowIsForgottenWhenAnotherNoteIsLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		other := testID(0xb0)
		records := boardLog()
		rig := newStreamRig(t, records)
		rig.companion.SetNote(other, otherNote(other, "Other", page(2), link.BoundsFixed))
		rig.session(records)
		board, elsewhere := rig.titled("Board"), rig.titled("Other")
		rig.answer(board, page(1), "")
		rig.companion.Live, rig.companion.Ink = true, liveFrame{}.view(unit(-3), unit(-1.75))
		rig.live(board)
		if got := rig.ask(rig.view(), page(1)); len(got) != 3 {
			t.Fatalf("the window was not replayed: %q", got)
		}

		for _, uuid := range []string{elsewhere, board} {
			if result, err := rig.svc.OpenOnTablet(uuid, ""); err != nil || result.Outcome != ink.OpenOpened {
				t.Fatalf("open %s on the tablet: %v %v", uuid, result, err)
			}
			rig.settled("live", func(Status) bool { return rig.svc.Live().Container == uuid })
		}
		want := []string{"page " + page(1).String() + " @2 Board []", "live " + page(1).String() + " in " + rig.view()}
		if got := rig.ask(rig.view(), page(1)); !slices.Equal(got, want) {
			t.Errorf("after the tablet came back: %q, want %q", got, want)
		}
	})
}

// A page asked by a view that names its renderer is answered with the drawing that renderer kept
// of it while the note stands as it did when the drawing was made, and with the page otherwise. A
// drawing kept is named in its page as drawing-{page}-{key}.svg.
func TestInkStream_AnswersWithTheDrawingKeptWhileTheNoteStands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := streamLog(strokeAdd(page(1), stroke(1)))
		rig := newStreamRig(t, records)
		rig.session(records)
		uuid := rig.container()

		drawing := func(key, renderer string) string {
			return `<svg xmlns="http://www.w3.org/2000/svg" data-ink-key="` + key + `" data-ink-renderer="` + renderer + `"><g/></svg>`
		}
		keep := func(key, svg string) { rig.svc.KeepDrawing(uuid, page(1).String(), key, svg) }
		named := func(key string) {
			t.Helper()
			nb, err := rig.svc.Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			want := domain.NewLeafAddress(uuid, "drawing-"+page(1).String()+"-"+key+".svg").String()
			if pg, _ := nb.Page(page(1).String()); pg.StringAttr(AttrPageDrawing) != want {
				t.Errorf("the page names the drawing %q, want %q", pg.StringAttr(AttrPageDrawing), want)
			}
		}

		first := rig.answer(uuid, page(1), "2")
		key := first.Key
		if key == "" || first.Page == nil || first.Drawing != "" {
			t.Fatalf("with nothing kept: %+v", first)
		}

		keep("00ff-1-1", drawing("00ff-1-1", "2"))
		keep(key, drawing("00ff-1-1", "2"))
		keep(key, `<svg xmlns="http://www.w3.org/2000/svg"><g/></svg>`)
		if a := rig.answer(uuid, page(1), "2"); a.Drawing != "" || a.Page == nil {
			t.Fatalf("a drawing of another key, or one that does not say its key, was kept: %q", a.Drawing)
		}

		keep(key, drawing(key, "2"))
		for _, tc := range []struct {
			name, renderer string
			kept           bool
		}{
			{"the renderer that kept it", "2", true},
			{"another renderer", "3", false},
			{"a view that names no renderer", "", false},
		} {
			a := rig.answer(uuid, page(1), tc.renderer)
			if a.Key != key || a.Seq != first.Seq {
				t.Errorf("%s: key %v seq %v, want %v %v", tc.name, a.Key, a.Seq, key, first.Seq)
			}
			if tc.kept && (a.Drawing != drawing(key, "2") || a.Page != nil) {
				t.Errorf("%s: drawing %q, page %s", tc.name, a.Drawing, a.Page)
			}
			if !tc.kept && (a.Drawing != "" || a.Page == nil) {
				t.Errorf("%s: drawing %q, page %v", tc.name, a.Drawing, a.Page != nil)
			}
		}
		named(key)

		all := streamLog(strokeAdd(page(1), stroke(1)), strokeAdd(page(1), stroke(2)))
		rig.session(all)
		moved := rig.answer(uuid, page(1), "2")
		if moved.Key == key || moved.Key == "" || moved.Drawing != "" || moved.Page == nil || moved.Seq != uint32(len(all)) {
			t.Errorf("after the note changed: %+v (key was %v)", moved, key)
		}

		// A note nobody holds is opened afresh: it has the key its records gave it one at a time, and
		// is answered with the drawing kept at that key.
		keep(moved.Key, drawing(moved.Key, "2"))
		if a := rig.answer(uuid, page(1), "2"); a.Drawing != drawing(moved.Key, "2") {
			t.Fatalf("the drawing kept after the note changed: %q", a.Drawing)
		}
		named(moved.Key)
		rig.svc.ReleaseInk(uuid)
		if again := rig.answer(uuid, page(1), "2"); again.Key != moved.Key || again.Drawing != drawing(moved.Key, "2") || again.Seq != uint32(len(all)) {
			t.Errorf("opened afresh: %+v, want key %v", again, moved.Key)
		}
		if full := rig.answer(uuid, page(1), ""); full.Key != moved.Key || full.Page == nil || full.Seq != uint32(len(all)) {
			t.Errorf("the page asked in full of a note answered from its drawing: %+v", full)
		}

		// The log grows by a stroke while nobody holds the note: the drawing kept before it is still
		// the answer, at its own seq, and the stroke follows as a change.
		grown := streamLog(strokeAdd(page(1), stroke(1)), strokeAdd(page(1), stroke(2)), strokeAdd(page(1), stroke(3)))
		rig.svc.ReleaseInk(uuid)
		rig.session(grown)
		got := rig.replies(uuid, page(1).String(), "2")
		if a, _ := got[0].(InkPageAnswer); a.Key != moved.Key || a.Drawing != drawing(moved.Key, "2") {
			t.Fatalf("after the log grew by a stroke: %+v", got[0])
		}
		want := []string{fmt.Sprintf("drawing %s @%d", page(1), len(all)), fmt.Sprintf("added %d %s %s", len(grown), page(1), stroke(3))}
		if lines := []string{rig.line(got[0]), rig.line(got[len(got)-1])}; len(got) != 2 || !slices.Equal(lines, want) {
			t.Errorf("the answer after the log grew: %q, want %q", lines, want)
		}
		if now := rig.answer(uuid, page(1), "2"); now.Key == moved.Key || now.Page == nil || now.Seq != uint32(len(grown)) {
			t.Errorf("asked again once the stroke was taken: %+v", now)
		}

		// Anything but strokes after the drawing, and the page is answered in full.
		paged := append(grown[:len(grown):len(grown)], link.Record{Seq: uint32(len(grown) + 1), Op: link.OpPageAdd, Page: page(2), Index: 1, Bounds: link.BoundsFixed})
		rig.svc.ReleaseInk(uuid)
		rig.session(paged)
		if a := rig.answer(uuid, page(1), "2"); a.Drawing != "" || a.Page == nil || a.Seq != uint32(len(paged)) {
			t.Errorf("after a page was added: %+v", a)
		}
	})
}

// TestInkLiveRecord_CarriesEveryFieldTheInkContractNames pins the record's JSON
// to the page's InkLiveRecord: tool is null and widthClass 0 on every record but
// a begin, never absent.
func TestInkLiveRecord_CarriesEveryFieldTheInkContractNames(t *testing.T) {
	pen := "pen"
	for _, tc := range []struct {
		name   string
		record InkLiveRecord
		want   []string
	}{
		{"a begin", InkLiveRecord{Record: "begin", Stroke: 1, Tool: &pen, WidthClass: 2}, []string{`"tool":"pen"`, `"widthClass":2`}},
		{"a point", InkLiveRecord{Record: "point", Stroke: 1}, []string{`"tool":null`, `"widthClass":0`}},
		{"a view", InkLiveRecord{Record: "view"}, []string{`"tool":null`, `"widthClass":0`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.record)
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range tc.want {
				if !strings.Contains(string(raw), field) {
					t.Errorf("%s: %s lacks %s", tc.name, raw, field)
				}
			}
		})
	}
}
