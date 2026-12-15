package requesthandlers

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-chi/chi/v5"

	"sieve/sieve"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/ink"
	"sieve/sieve/ink/link"
	"sieve/sieve/ink/radio"
	"sieve/sieve/notebook"
	"sieve/sieve/notebook/notebooktest"
	"sieve/sieve/protocol"
	"sieve/sieve/services"
	"sieve/store"
)

// The companion's ids in these tests.
var (
	inkKey    = link.Key{'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j'}
	inkNoteID = inkID(0xa0)
	inkPage1  = inkID(0x11)
	inkPage2  = inkID(0x12)
)

func inkID(n byte) link.ID     { return link.ID{0x01, 0x9a, 6: 0x70, 8: 0x80, 15: n} }
func inkStroke(n byte) link.ID { return inkID(0x40 + n) }

// inkLog is a note's log: a header, page 1, and then ops, numbered from seq 1.
func inkLog(ops ...link.Record) []link.Record {
	records := append([]link.Record{
		{Op: link.OpNoteHeader, Note: inkNoteID, CreatedMillis: 1_700_000_000_000, Title: "Ideas", PageAspect: 0.75,
			Device: link.Device{ID: "d", Name: "Note Air 2", Model: "ONYX"}},
		{Op: link.OpPageAdd, Page: inkPage1, Bounds: link.BoundsFixed},
	}, ops...)
	for i := range records {
		records[i].Seq = uint32(i + 1)
	}
	return records
}

func inkStrokeAdd(page, stroke link.ID) link.Record {
	return link.Record{Op: link.OpStrokeAdd, Page: page, Stroke: stroke, Tool: link.ToolPen, WidthClass: 2, StartMillis: 5,
		Points: []link.Point{{X: 0.25, Y: 0.5, Pressure: 0.75}}}
}

// inkWhiteboardLog is a note whose one page, inkPage1, is a whiteboard.
func inkWhiteboardLog() []link.Record {
	return []link.Record{
		{Seq: 1, Op: link.OpNoteHeader, Note: inkNoteID, CreatedMillis: 1_700_000_000_000, Title: "Board", PageAspect: 0.75,
			Device: link.Device{ID: "d", Name: "Note Air 2", Model: "ONYX"}},
		{Seq: 2, Op: link.OpPageAdd, Page: inkPage1, Bounds: link.BoundsUnbounded},
	}
}

// inkOtherNote is a second note, of id note, titled title, whose one page is page.
func inkOtherNote(note link.ID, title string, page link.ID, bounds link.Bounds) []link.Record {
	return []link.Record{
		{Seq: 1, Op: link.OpNoteHeader, Note: note, CreatedMillis: 1_700_000_000_000, Title: title, PageAspect: 0.75,
			Device: link.Device{ID: "d", Name: "Note Air 2", Model: "ONYX"}},
		{Seq: 2, Op: link.OpPageAdd, Page: page, Bounds: bounds},
	}
}

// liveBegin is a live BEGIN of stroke n with the pen whose origin is (x, y) in page units.
func liveBegin(n uint32, x, y float64) []byte {
	le := binary.LittleEndian
	b := le.AppendUint32([]byte{byte(link.LiveBegin)}, n)
	b = append(b, byte(link.ToolPen), 2)
	b = le.AppendUint32(b, 100)
	b = le.AppendUint32(b, uint32(int32(x*32768)))
	return le.AppendUint32(b, uint32(int32(y*32768)))
}

// liveView is a live VIEW whose top-left is (x, y) in page units.
func liveView(x, y float64) []byte {
	le := binary.LittleEndian
	b := le.AppendUint32([]byte{byte(link.LiveView)}, uint32(int32(x*32768)))
	return le.AppendUint32(b, uint32(int32(y*32768)))
}

// inkSieve is a Sieve's services with Ink enabled under inkKey, its tablet a scripted companion
// reached through a radio in memory.
type inkSieve struct {
	t         *testing.T
	sp        *sieve.ServiceProvider
	companion *link.ScriptedCompanion
}

// newInkSieve is the services provide builds over a radio reaching a companion serving records,
// every link reporting identity, with Ink enabled under inkKey; the ink-page kind is the service's,
// as the composition root wires it. A service wired to transcribe has the kinds a transcript holds
// registered beside it.
func newInkSieve(t *testing.T, records []link.Record, identity string, provide func(tablets radio.Radio) *sieve.ServiceProvider) *inkSieve {
	t.Helper()
	s := &inkSieve{t: t, companion: link.NewScriptedCompanion(inkKey, inkNoteID, inkPage1, records)}
	sp := provide(radio.NewMemory(identity, s.companion.Serve))
	s.sp = sp
	if _, err := sp.State.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink = domain.InkSettings{Enabled: true, Key: inkKey.Text()}
	}); err != nil {
		t.Fatal(err)
	}
	if sp.Notebooks.Transcripts() != nil {
		sp.Registry.Register(processors.NewDiagramProcessor(block.BlockServices{}))
	}
	sp.Registry.Register(sp.Notebooks.PageKind())
	return s
}

func (s *inkSieve) start() {
	s.t.Helper()
	if err := s.sp.Notebooks.Start(); err != nil {
		s.t.Fatal(err)
	}
}

// container is the uuid of the container holding the note; it fails unless one note is held.
func (s *inkSieve) container() string {
	s.t.Helper()
	notes := s.sp.Notebooks.Status().Notes
	if len(notes) != 1 {
		s.t.Fatalf("notes %+v", notes)
	}
	return notes[0].UUID
}

// view is the uuid of the Live view.
func (s *inkSieve) view() string { return s.sp.Notebooks.LiveView().UUID() }

// transcribing wires transcriber as the transcriber of the notes' pages, their images drawn by
// pngDrawer, as the composition root wires the page transcripts.
func transcribing(transcriber notebook.PageTranscriber) func(*notebook.Wiring) {
	return func(w *notebook.Wiring) {
		w.Transcriber, w.Drawer = transcriber, pngDrawer{}
	}
}

// naming wires describer as the describer of the notes, their naming jobs run on engine and their
// pages drawn by drawer.
func naming(describer notebook.NoteDescriber, engine *services.JobEngine, drawer notebook.PageDrawer) func(*notebook.Wiring) {
	return func(w *notebook.Wiring) {
		w.Describer, w.Engine, w.Drawer = describer, engine, drawer
	}
}

// pageStatus is the status of the job of page of the note in container note, as its kind reads it.
func (s *inkSieve) pageStatus(note string, page link.ID) string {
	s.t.Helper()
	nb, err := s.sp.Notebooks.Load(note)
	if err != nil {
		s.t.Fatal(err)
	}
	pg, _ := nb.Page(page.String())
	return notebook.NewInkPageKind(s.sp.Registry).Status(&pg)
}

// inkStreamRig is an inkSieve built inside a synctest bubble whose notebook service tells it every
// InkEvent, recorded in one line each under the uuid it is for. A view's requests are made by
// calling the service's ink verbs with the view's uuid.
type inkStreamRig struct {
	*inkSieve

	mu   sync.Mutex
	sent map[string][]string
}

// newInkStreamRig is the rig over a store of its own, its notebook service wired as each of wire
// leaves it.
func newInkStreamRig(t *testing.T, records []link.Record, wire ...func(*notebook.Wiring)) *inkStreamRig {
	t.Helper()
	return newInkStreamRigOver(t, records, newTestFileStore(t), "companion", wire...)
}

// newInkStreamRigOver is newInkStreamRig over the store st, whose radio reports identity for the
// tablet it reaches.
func newInkStreamRigOver(t *testing.T, records []link.Record, st store.Store, identity string, wire ...func(*notebook.Wiring)) *inkStreamRig {
	t.Helper()
	rig := &inkStreamRig{sent: map[string][]string{}}
	heard := append(slices.Clone(wire), func(w *notebook.Wiring) { w.InkEvents = rig })
	provide := func(tablets radio.Radio) *sieve.ServiceProvider { return newTestProvider(t, st, 0, tablets, heard...) }
	rig.inkSieve = newInkSieve(t, records, identity, provide)
	return rig
}

// Ink records e under the uuid it is for.
func (rig *inkStreamRig) Ink(e notebook.InkEvent) {
	line := rig.line(e)
	rig.mu.Lock()
	defer rig.mu.Unlock()
	rig.sent[e.UUID] = append(rig.sent[e.UUID], line)
}

// frames is every event told for uuid, in order, once the bubble has settled.
func (rig *inkStreamRig) frames(uuid string) []string {
	synctest.Wait()
	rig.mu.Lock()
	defer rig.mu.Unlock()
	return slices.Clone(rig.sent[uuid])
}

// settled is the service's status once the bubble has settled; it fails the test unless ok holds
// of it.
func (rig *inkStreamRig) settled(what string, ok func(notebook.Status) bool) notebook.Status {
	rig.t.Helper()
	synctest.Wait()
	st := rig.sp.Notebooks.Status()
	if !ok(st) {
		rig.t.Fatalf("not %s: %+v", what, st)
	}
	return st
}

// session runs one session that serves records as the note's log, until it has done all it can,
// then stops the service. It fails unless the note records' header names was caught up to their
// last seq.
func (rig *inkStreamRig) session(records []link.Record) {
	rig.t.Helper()
	rig.companion.SetRecords(records)
	rig.start()
	head := records[len(records)-1].Seq
	rig.settled("caught up", func(st notebook.Status) bool {
		for _, n := range st.Notes {
			if n.Title == records[0].Title {
				return st.Link.Phase == ink.LinkConnected && n.Seq == head
			}
		}
		return false
	})
	rig.sp.Notebooks.Stop()
}

// replies asks the service, as view, for page, as a view of renderer asks ("" for none): the
// answer and every event after it, or the refusal alone.
func (rig *inkStreamRig) replies(view, page, renderer string) []interface{} {
	answer, err := rig.sp.Notebooks.InkPage(view, page, renderer)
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
func (rig *inkStreamRig) ask(view string, page link.ID) []string {
	var lines []string
	for _, item := range rig.replies(view, page.String(), "") {
		lines = append(lines, rig.line(item))
	}
	return lines
}

// answer is the answer to view's ask of page as a view of renderer; it fails the test on a refusal.
func (rig *inkStreamRig) answer(view string, page link.ID, renderer string) notebook.InkPageAnswer {
	rig.t.Helper()
	answer, err := rig.sp.Notebooks.InkPage(view, page.String(), renderer)
	if err != nil {
		rig.t.Fatalf("the page was refused: %v", err)
	}
	return answer
}

// newDocument is the uuid of a new document: a container that holds no note.
func (rig *inkStreamRig) newDocument() string {
	rig.t.Helper()
	doc, err := rig.sp.Documents.Save(newBuffer(rig.t, rig.sp.Documents))
	if err != nil {
		rig.t.Fatal(err)
	}
	return doc.UUID()
}

// transcribed has the transcriber the rig is wired with transcribe page 1 of the note in container,
// asked for as a page's retry asks; it fails unless the page's transcript is then complete.
func (rig *inkStreamRig) transcribed(container string) {
	rig.t.Helper()
	if err := rig.sp.Editor.RetryBlockJob(container, inkPage1.String()); err != nil {
		rig.t.Fatal(err)
	}
	synctest.Wait()
	if got := rig.pageStatus(container, inkPage1); got != block.BlockStatusComplete {
		rig.t.Fatalf("the page asked for is %s", got)
	}
}

// writtenOn runs a session that serves records and a stroke after them on page 1 of the note in
// container; it fails unless the page is then due a transcript.
func (rig *inkStreamRig) writtenOn(container string, records []link.Record) {
	rig.t.Helper()
	rig.session(append(slices.Clone(records), link.Record{Seq: uint32(len(records) + 1), Op: link.OpStrokeAdd, Page: inkPage1,
		Stroke: inkStroke(9), Tool: link.ToolPen, WidthClass: 2, Points: []link.Point{{X: 0.25, Y: 0.5}}}))
	if got := rig.pageStatus(container, inkPage1); got != block.BlockStatusPending {
		rig.t.Fatalf("the page written on is %s, want it due", got)
	}
}

// line is an event, a page answer or a refusal in one line.
func (*inkStreamRig) line(item interface{}) string {
	switch f := item.(type) {
	case notebook.InkEvent:
		switch f.Change {
		case notebook.InkLivePage:
			if !f.Live {
				return "not live"
			}
			return "live " + f.PageID + " in " + f.View
		case notebook.InkLive:
			records := make([]string, len(f.Records))
			for i, r := range f.Records {
				records[i] = fmt.Sprintf("%s %d %s %d (%g, %g) %g %d", r.Record, r.Stroke, r.Tool, r.WidthClass, r.X, r.Y, r.Pressure, r.TMillis)
			}
			return "ink " + strings.Join(records, "; ")
		case notebook.InkStrokeAdded:
			return fmt.Sprintf("added %d %s %s", f.Seq, f.PageID, f.Stroke.ID)
		case notebook.InkStrokeRemoved:
			return fmt.Sprintf("removed %d %s %s", f.Seq, f.PageID, f.StrokeID)
		case notebook.InkLogRestarted:
			return "restarted"
		}
	case notebook.InkPageAnswer:
		if f.Drawing != "" {
			return fmt.Sprintf("drawing %s @%d", f.PageID, f.Seq)
		}
		var page protocol.InkPageExport
		_ = json.Unmarshal(f.Page, &page)
		strokes := make([]string, len(page.Strokes))
		for i, s := range page.Strokes {
			strokes[i] = s.ID
		}
		return fmt.Sprintf("page %s @%d %s %v", f.PageID, f.Seq, page.Note.Title, strokes)
	case error:
		var refused *notebook.PageRefused
		if errors.As(f, &refused) && refused.Reason != "" {
			return refused.Reason + " " + refused.PageID
		}
		if errors.As(f, &refused) {
			return "refused " + refused.PageID
		}
		return "error " + f.Error()
	}
	return fmt.Sprintf("%T", item)
}

// inkRoutes serves, with no socket, the Ink handler's routes over sp and the views beside them a
// notebook's tests read: its Meta panel and its context menu's dialogs.
type inkRoutes struct {
	t *testing.T
	r chi.Router
}

func newInkRoutes(t *testing.T, sp *sieve.ServiceProvider) inkRoutes {
	t.Helper()
	tmpl, err := NewTemplates(os.DirFS(".."))
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	(&InkHandler{ServiceProvider: sp, Tmpl: tmpl}).RegisterPaths(r)
	(&MetaHandler{ServiceProvider: sp, Tmpl: tmpl}).RegisterPaths(r)
	(&ContextMenuHandler{ServiceProvider: sp, Tmpl: tmpl}).RegisterPaths(r)
	return inkRoutes{t: t, r: r}
}

// serve answers a request of method on path, which has no body, with its status and body.
func (rt inkRoutes) serve(method, path string) (int, string) {
	rec := httptest.NewRecorder()
	rt.r.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec.Code, rec.Body.String()
}

// The page asked for is answered in the export shape at the seq its log reaches; a page the note
// does not have, a page that is no id, and a container that is no Digital Note are refused with an
// error and no page.
func TestInkStream_AnswersAPageAndRefusesWhatIsNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(2)))
		rig := newInkStreamRig(t, records)
		rig.session(records)
		uuid, doc := rig.container(), rig.newDocument()
		for _, c := range []struct {
			socket, page, want string
		}{
			{uuid, inkPage1.String(), fmt.Sprintf("page %s @%d Ideas [%s %s]", inkPage1, len(records), inkStroke(1), inkStroke(2))},
			{uuid, inkPage2.String(), "refused " + inkPage2.String()},
			{uuid, "first", "refused first"},
			{doc, inkPage1.String(), "refused " + inkPage1.String()},
		} {
			got := rig.replies(c.socket, c.page, "")
			if len(got) != 1 || rig.line(got[0]) != c.want {
				t.Errorf("page %q asked of %s answered %v, want %q", c.page, c.socket, got, c.want)
			}
		}
		if _, err := rig.sp.Notebooks.InkPage(doc, inkPage1.String(), ""); err == nil || !strings.Contains(err.Error(), "names no notebook") {
			t.Errorf("a document is refused with %v", err)
		}
	})
}

// A page asked of a note with no published log, the empty page among them, is refused as syncing,
// and the socket holds the note: it is told the log restarted as the service sets the note's replica
// aside and again as the tablet's records are published, and the page is then answered as the log
// stands.
func TestInkStream_ANoteWithNoPublishedLogIsSyncing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		rig := newInkStreamRig(t, records)
		rig.session(records)
		uuid := rig.container()
		held, err := rig.sp.Notebooks.Load(uuid)
		if err != nil {
			t.Fatal(err)
		}
		if err := rig.sp.Store.DeleteAsset(held.Storable().Category(), held.UUID(), notebook.StrokesKey); err != nil {
			t.Fatal(err)
		}

		for _, page := range []string{inkPage1.String(), ""} {
			if got := rig.replies(uuid, page, ""); len(got) != 1 || rig.line(got[0]) != "syncing "+page {
				t.Errorf("page %q answered %v", page, got)
			}
		}
		rig.session(records)
		if got := rig.frames(uuid); !slices.Equal(got, []string{"restarted", "restarted"}) {
			t.Errorf("the socket refused as syncing was told %q", got)
		}
		if got, want := rig.ask(uuid, inkPage1), []string{fmt.Sprintf("page %s @%d Ideas [%s]", inkPage1, len(records), inkStroke(1))}; !slices.Equal(got, want) {
			t.Errorf("after the restart, answered %q, want %q", got, want)
		}
	})
}

// While a socket holds a note's page, a session tells it, in the tablet's order, the live page,
// the live records with a view among them, the strokes committed above the seq it was answered at
// and nothing for a page added, and that the page is no longer live when the session ends. A
// container holding no note is told none of it.
func TestInkStream_ASessionReachesTheSocketHoldingTheNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		all := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(2)),
			link.Record{Op: link.OpStrokeRemove, Page: inkPage1, Stroke: inkStroke(1)},
			inkStrokeAdd(inkPage1, inkStroke(2)),
			link.Record{Op: link.OpPageAdd, Page: inkPage2, Index: 1, Bounds: link.BoundsFixed})
		rig := newInkStreamRig(t, first)
		rig.session(first)
		uuid, doc := rig.container(), rig.newDocument()
		if answer := rig.answer(uuid, inkPage1, ""); answer.Seq != uint32(len(first)) {
			t.Fatalf("answered at seq %d", answer.Seq)
		}

		le := binary.LittleEndian
		feed := []byte{byte(link.LiveBegin)}
		feed = le.AppendUint32(feed, 7)
		feed = append(feed, byte(link.ToolPencil), 1)
		feed = le.AppendUint32(feed, 100)
		feed = le.AppendUint32(feed, uint32(16384))
		feed = le.AppendUint32(feed, uint32(8192))
		feed = append(feed, byte(link.LivePoint))
		feed = le.AppendUint32(feed, 7)
		feed = le.AppendUint16(feed, 8192)
		feed = le.AppendUint16(feed, 16384)
		feed = le.AppendUint16(feed, 65535)
		feed = append(feed, 0, 0)
		feed = le.AppendUint32(feed, 125)
		rig.companion.Live, rig.companion.Ink = true, append(feed, liveView(-1, 2)...)
		rig.session(all)

		p1 := inkPage1.String()
		want := []string{
			"live " + p1 + " in " + rig.view(),
			"ink begin 7 pencil 1 (0.5, 0.25) 0 0; point 7  0 (0.75, 0.75) 1 25; view 0  0 (-1, 2) 0 0",
			"added 4 " + p1 + " " + inkStroke(2).String(),
			"removed 5 " + p1 + " " + inkStroke(1).String(),
			"not live",
		}
		if got := rig.frames(uuid); !slices.Equal(got, want) {
			t.Errorf("the note's socket was told\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		if got := rig.frames(doc); len(got) != 0 {
			t.Errorf("a document was told %q", got)
		}
	})
}

// A view that releases its note, by ReleaseInk or by its tab's editor closing it, is told nothing
// of the strokes a later session commits.
func TestInkStream_AViewThatReleasesItsNoteIsToldNoMore(t *testing.T) {
	for _, c := range []struct {
		name    string
		release func(rig *inkStreamRig, uuid string)
	}{
		{"released", func(rig *inkStreamRig, uuid string) { rig.sp.Notebooks.ReleaseInk(uuid) }},
		{"closed", func(rig *inkStreamRig, uuid string) { rig.sp.Editor.Close(uuid) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				first := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
				rig := newInkStreamRig(t, first)
				rig.session(first)
				uuid := rig.container()
				rig.answer(uuid, inkPage1, "")
				before := rig.frames(uuid)

				c.release(rig, uuid)
				rig.session(inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(3))))
				if got := rig.frames(uuid); !slices.Equal(got, before) {
					t.Errorf("after the release: told %q", got[len(before):])
				}
			})
		})
	}
}

// A socket that opens a note while the tablet is writing in it is told the live page, and the
// Live view mirroring it, after every page answer.
func TestInkStream_ANoteOpenedWhileLiveIsToldItsLivePage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		rig := newInkStreamRig(t, records)
		rig.session(records)
		uuid := rig.container()
		rig.companion.Live = true
		rig.start()
		rig.settled("live", func(notebook.Status) bool { return rig.sp.Notebooks.Live().Container == uuid })

		want := []string{fmt.Sprintf("page %s @%d Ideas [%s]", inkPage1, len(records), inkStroke(1)), "live " + inkPage1.String() + " in " + rig.view()}
		for _, answer := range []string{"the first answer", "a later answer"} {
			if got := rig.ask(uuid, inkPage1); !slices.Equal(got, want) {
				t.Errorf("%s: %q, want %q", answer, got, want)
			}
		}
	})
}

// A note whose replica is set aside while a socket holds its page restarts from the new log: the
// socket is told the log restarted as the replica is set aside and again as the new log is
// published, and nothing else, and a page asked for again is answered from the new log at its head.
func TestInkStream_ARestartedLogReachesTheSocketHoldingTheNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		all := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(2)), inkStrokeAdd(inkPage1, inkStroke(3)))
		rig := newInkStreamRig(t, first)
		rig.session(first)
		uuid := rig.container()
		rig.answer(uuid, inkPage1, "")

		rig.companion.CorruptHead = true
		rig.session(all)
		if got := rig.frames(uuid); !slices.Equal(got, []string{"restarted", "restarted"}) {
			t.Errorf("the socket was told %q, want the two restarts alone", got)
		}
		want := []string{fmt.Sprintf("page %s @%d Ideas [%s %s %s]", inkPage1, len(all), inkStroke(1), inkStroke(2), inkStroke(3))}
		if got := rig.ask(uuid, inkPage1); !slices.Equal(got, want) {
			t.Errorf("asked again: %q, want %q", got, want)
		}
	})
}

// While a note is live, the Live view's socket is answered its pages from the note's own replay,
// and is told exactly what the note's own socket is told, each once and in the tablet's order: the
// live page, the live records with a view among them, the strokes committed above the seq each was
// answered at, and the page no longer live.
func TestInkStream_TheLiveViewMirrorsTheLiveNoteBesideItsOwnSocket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		all := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(2)),
			link.Record{Op: link.OpStrokeRemove, Page: inkPage1, Stroke: inkStroke(1)},
			link.Record{Op: link.OpPageAdd, Page: inkPage2, Index: 1, Bounds: link.BoundsFixed})
		rig := newInkStreamRig(t, first)
		rig.session(first)
		uuid, view := rig.container(), rig.view()
		rig.companion.Live = true
		rig.start()
		rig.settled("mirrored", func(notebook.Status) bool {
			mirrored, _ := rig.sp.Notebooks.LiveView().Mirrors()
			return mirrored == uuid
		})
		for _, socket := range []string{uuid, view} {
			if answer := rig.answer(socket, inkPage1, ""); answer.Seq != uint32(len(first)) {
				t.Fatalf("%s answered %+v", socket, answer)
			}
		}
		rig.sp.Notebooks.Stop()
		ownBefore, viewBefore := len(rig.frames(uuid)), len(rig.frames(view))

		rig.companion.Ink = append(liveBegin(7, 0.5, 0.25), liveView(2, 2)...)
		rig.session(all)
		p1 := inkPage1.String()
		want := []string{
			"live " + p1 + " in " + view,
			"ink begin 7 pen 2 (0.5, 0.25) 0 0; view 0  0 (2, 2) 0 0",
			"added 4 " + p1 + " " + inkStroke(2).String(),
			"removed 5 " + p1 + " " + inkStroke(1).String(),
			"not live",
		}
		for _, socket := range []struct {
			name, uuid string
			before     int
		}{{"the note's socket", uuid, ownBefore}, {"the Live view's socket", view, viewBefore}} {
			if got := rig.frames(socket.uuid)[socket.before:]; !slices.Equal(got, want) {
				t.Errorf("%s was told\n%s\nwant\n%s", socket.name, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		}
	})
}

// A note held by its own view and by the Live view is held until both have released it: the
// strokes a session commits reach each view that still holds it.
func TestInkStream_ANoteIsHeldUntilEveryViewHoldingItReleasesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		rig := newInkStreamRig(t, records)
		rig.session(records)
		uuid, view := rig.container(), rig.view()
		rig.companion.Live = true
		rig.start()
		rig.settled("mirrored", func(notebook.Status) bool {
			mirrored, _ := rig.sp.Notebooks.LiveView().Mirrors()
			return mirrored == uuid
		})
		rig.answer(uuid, inkPage1, "")
		rig.answer(view, inkPage1, "")

		rig.sp.Notebooks.Stop()
		added := func(uuid string, before int) bool {
			return slices.ContainsFunc(rig.frames(uuid)[before:], func(l string) bool { return strings.HasPrefix(l, "added ") })
		}

		rig.sp.Notebooks.ReleaseInk(uuid)
		own, mirror := len(rig.frames(uuid)), len(rig.frames(view))
		rig.session(inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(2))))
		if added(uuid, own) || !added(view, mirror) {
			t.Errorf("with the note's own view released: it was told %q, the Live view %q", rig.frames(uuid)[own:], rig.frames(view)[mirror:])
		}
		rig.sp.Notebooks.ReleaseInk(view)
		own, mirror = len(rig.frames(uuid)), len(rig.frames(view))
		rig.session(inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(2)), inkStrokeAdd(inkPage1, inkStroke(3))))
		if added(uuid, own) || added(view, mirror) {
			t.Errorf("with both views released: the note's was told %q, the Live view %q", rig.frames(uuid)[own:], rig.frames(view)[mirror:])
		}
	})
}

// When the tablet moves from one note to another, the old note is let go for the Live view, whose
// socket is told the new live page and none of the old note's strokes, and is answered its pages
// from the new note alone.
func TestInkStream_TheLiveViewFollowsTheTabletFromNoteToNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		board, boardPage := inkID(0xb0), inkID(0x21)
		first := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		rig := newInkStreamRig(t, first)
		rig.companion.SetNote(board, inkOtherNote(board, "Board", boardPage, link.BoundsUnbounded))
		rig.session(first)
		ideas := ""
		for _, n := range rig.sp.Notebooks.Status().Notes {
			if n.Title == "Ideas" {
				ideas = n.UUID
			}
		}
		view := rig.view()
		rig.companion.Live = true
		rig.start()
		rig.settled("mirroring Ideas", func(notebook.Status) bool {
			mirrored, _ := rig.sp.Notebooks.LiveView().Mirrors()
			return mirrored == ideas
		})
		rig.answer(view, inkPage1, "")
		rig.sp.Notebooks.Stop()
		before := len(rig.frames(view))

		rig.companion.LiveOf, rig.companion.Page = board, boardPage
		rig.session(inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(5))))
		if got, want := rig.frames(view)[before:], []string{"live " + boardPage.String() + " in " + view, "not live"}; !slices.Equal(got, want) {
			t.Errorf("the Live view's socket was told %q, want %q", got, want)
		}
		if got, want := rig.ask(view, boardPage), []string{fmt.Sprintf("page %s @2 Board []", boardPage)}; !slices.Equal(got, want) {
			t.Errorf("the Board's page: %q, want %q", got, want)
		}
		if got, want := rig.ask(view, inkPage1), []string{"refused " + inkPage1.String()}; !slices.Equal(got, want) {
			t.Errorf("a page of the note no longer live: %q, want %q", got, want)
		}
	})
}

// newWindowRig is a rig whose note is the whiteboard of inkWhiteboardLog, its own socket holding
// its page, and live on the tablet, which has sent feed. It answers the note's container.
func newWindowRig(t *testing.T, feed []byte) (*inkStreamRig, string) {
	t.Helper()
	records := inkWhiteboardLog()
	rig := newInkStreamRig(t, records)
	rig.session(records)
	uuid := rig.container()
	rig.answer(uuid, inkPage1, "")
	rig.companion.Live, rig.companion.Ink = true, feed
	rig.start()
	rig.settled("live", func(notebook.Status) bool { return rig.sp.Notebooks.Live().Container == uuid })
	return rig, uuid
}

// On the Live view's socket an answer for the live page is followed by its live page and then by
// the tablet's window, the last VIEW's top-left or before any VIEW the last BEGIN's origin, every
// time it is asked, so a mirror mounted after the tablet last moved is put where the tablet is.
func TestInkStream_TheLiveViewIsToldTheTabletsWindowAfterAnAnswer(t *testing.T) {
	for _, c := range []struct {
		name   string
		feed   []byte
		window string
	}{
		{"a view", liveView(-3, -1.75), "(-3, -1.75)"},
		{"a begin's origin, before any view", liveBegin(7, 2, 1.5), "(2, 1.5)"},
		{"the view, over a later begin", append(liveView(-3, -1.75), liveBegin(7, 2, 1.5)...), "(-3, -1.75)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, _ := newWindowRig(t, c.feed)
				want := []string{"page " + inkPage1.String() + " @2 Board []", "live " + inkPage1.String() + " in " + rig.view(),
					"ink view 0  0 " + c.window + " 0 0"}
				for _, answer := range []string{"the first answer", "a later answer"} {
					if got := rig.ask(rig.view(), inkPage1); !slices.Equal(got, want) {
						t.Errorf("after %s: %q, want %q", answer, got, want)
					}
				}
			})
		})
	}
}

// The tablet's window is told to the Live view's socket alone, and only while the page is live.
func TestInkStream_TheTabletsWindowIsToldOnlyToTheLiveViewWhileThePageIsLive(t *testing.T) {
	for _, c := range []struct {
		name    string
		stopped bool
		asker   func(rig *inkStreamRig, uuid string) string
		want    func(rig *inkStreamRig) []string
	}{
		{"the note's own socket", false, func(_ *inkStreamRig, uuid string) string { return uuid },
			func(rig *inkStreamRig) []string {
				return []string{"page " + inkPage1.String() + " @2 Board []", "live " + inkPage1.String() + " in " + rig.view()}
			}},
		{"the Live view, once the page is no longer live", true, func(rig *inkStreamRig, _ string) string { return rig.view() },
			func(*inkStreamRig) []string { return []string{"page " + inkPage1.String() + " @2 Board []"} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, uuid := newWindowRig(t, liveView(-3, -1.75))
				if c.stopped {
					rig.sp.Notebooks.Stop()
				}
				if got, want := rig.ask(c.asker(rig, uuid), inkPage1), c.want(rig); !slices.Equal(got, want) {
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
		other := inkID(0xb0)
		records := inkWhiteboardLog()
		rig := newInkStreamRig(t, records)
		rig.companion.SetNote(other, inkOtherNote(other, "Other", inkPage2, link.BoundsFixed))
		rig.session(records)
		var board, elsewhere string
		for _, n := range rig.sp.Notebooks.Status().Notes {
			if n.Title == "Board" {
				board = n.UUID
			} else {
				elsewhere = n.UUID
			}
		}
		rig.answer(board, inkPage1, "")
		rig.companion.Live, rig.companion.Ink = true, liveView(-3, -1.75)
		rig.start()
		rig.settled("live", func(notebook.Status) bool { return rig.sp.Notebooks.Live().Container == board })
		if got := rig.ask(rig.view(), inkPage1); len(got) != 3 {
			t.Fatalf("the window was not replayed: %q", got)
		}

		for _, uuid := range []string{elsewhere, board} {
			if result, err := rig.sp.Notebooks.OpenOnTablet(uuid, ""); err != nil || result.Outcome != ink.OpenOpened {
				t.Fatalf("open %s on the tablet: %v %v", uuid, result, err)
			}
			rig.settled("live", func(notebook.Status) bool { return rig.sp.Notebooks.Live().Container == uuid })
		}
		want := []string{"page " + inkPage1.String() + " @2 Board []", "live " + inkPage1.String() + " in " + rig.view()}
		if got := rig.ask(rig.view(), inkPage1); !slices.Equal(got, want) {
			t.Errorf("after the tablet came back: %q, want %q", got, want)
		}
	})
}

// A page asked by a view that names its renderer is answered with the drawing that renderer kept
// of it while the note stands as it did when the drawing was made, and with the page otherwise. A
// drawing kept is named in its page as drawing-{page}-{key}.svg.
func TestInkStream_AnswersWithTheDrawingKeptWhileTheNoteStands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		rig := newInkStreamRig(t, records)
		rig.session(records)
		uuid := rig.container()

		drawing := func(key, renderer string) string {
			return `<svg xmlns="http://www.w3.org/2000/svg" data-ink-key="` + key + `" data-ink-renderer="` + renderer + `"><g/></svg>`
		}
		keep := func(key, svg string) {
			rig.sp.Notebooks.KeepDrawing(uuid, inkPage1.String(), key, svg)
		}
		named := func(key string) {
			t.Helper()
			nb, err := rig.sp.Notebooks.Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			want := domain.NewLeafAddress(uuid, "drawing-"+inkPage1.String()+"-"+key+".svg").String()
			if pg, _ := nb.Page(inkPage1.String()); pg.StringAttr(notebook.AttrPageDrawing) != want {
				t.Errorf("the page names the drawing %q, want %q", pg.StringAttr(notebook.AttrPageDrawing), want)
			}
		}

		first := rig.answer(uuid, inkPage1, "2")
		key := first.Key
		if key == "" || first.Page == nil || first.Drawing != "" {
			t.Fatalf("with nothing kept: %+v", first)
		}

		keep("00ff-1-1", drawing("00ff-1-1", "2"))
		keep(key, drawing("00ff-1-1", "2"))
		keep(key, `<svg xmlns="http://www.w3.org/2000/svg"><g/></svg>`)
		if a := rig.answer(uuid, inkPage1, "2"); a.Drawing != "" || a.Page == nil {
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
			a := rig.answer(uuid, inkPage1, tc.renderer)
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

		all := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(2)))
		rig.session(all)
		moved := rig.answer(uuid, inkPage1, "2")
		if moved.Key == key || moved.Key == "" || moved.Drawing != "" || moved.Page == nil || moved.Seq != uint32(len(all)) {
			t.Errorf("after the note changed: %+v (key was %v)", moved, key)
		}

		// A note nobody holds is opened afresh: it has the key its records gave it one at a time, and
		// is answered with the drawing kept at that key.
		keep(moved.Key, drawing(moved.Key, "2"))
		if a := rig.answer(uuid, inkPage1, "2"); a.Drawing != drawing(moved.Key, "2") {
			t.Fatalf("the drawing kept after the note changed: %q", a.Drawing)
		}
		named(moved.Key)
		rig.sp.Notebooks.ReleaseInk(uuid)
		if again := rig.answer(uuid, inkPage1, "2"); again.Key != moved.Key || again.Drawing != drawing(moved.Key, "2") || again.Seq != uint32(len(all)) {
			t.Errorf("opened afresh: %+v, want key %v", again, moved.Key)
		}
		if full := rig.answer(uuid, inkPage1, ""); full.Key != moved.Key || full.Page == nil || full.Seq != uint32(len(all)) {
			t.Errorf("the page asked in full of a note answered from its drawing: %+v", full)
		}

		// The log grows by a stroke while nobody holds the note: the drawing kept before it is still
		// the answer, at its own seq, and the stroke follows as a change.
		grown := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(2)), inkStrokeAdd(inkPage1, inkStroke(3)))
		rig.sp.Notebooks.ReleaseInk(uuid)
		rig.session(grown)
		got := rig.replies(uuid, inkPage1.String(), "2")
		if a, _ := got[0].(notebook.InkPageAnswer); a.Key != moved.Key || a.Drawing != drawing(moved.Key, "2") {
			t.Fatalf("after the log grew by a stroke: %+v", got[0])
		}
		want := []string{fmt.Sprintf("drawing %s @%d", inkPage1, len(all)), fmt.Sprintf("added %d %s %s", len(grown), inkPage1, inkStroke(3))}
		if lines := []string{rig.line(got[0]), rig.line(got[len(got)-1])}; len(got) != 2 || !slices.Equal(lines, want) {
			t.Errorf("the answer after the log grew: %q, want %q", lines, want)
		}
		if now := rig.answer(uuid, inkPage1, "2"); now.Key == moved.Key || now.Page == nil || now.Seq != uint32(len(grown)) {
			t.Errorf("asked again once the stroke was taken: %+v", now)
		}

		// Anything but strokes after the drawing, and the page is answered in full.
		paged := append(grown[:len(grown):len(grown)], link.Record{Seq: uint32(len(grown) + 1), Op: link.OpPageAdd, Page: inkPage2, Index: 1, Bounds: link.BoundsFixed})
		rig.sp.Notebooks.ReleaseInk(uuid)
		rig.session(paged)
		if a := rig.answer(uuid, inkPage1, "2"); a.Drawing != "" || a.Page == nil || a.Seq != uint32(len(paged)) {
			t.Errorf("after a page was added: %+v", a)
		}
	})
}

// pngDrawer draws every page as the PNG signature and its key.
type pngDrawer struct{}

func (pngDrawer) DrawPage(_ context.Context, page notebook.PageDrawing) ([]byte, error) {
	return append([]byte("\x89PNG\r\n\x1a\n"), page.Key...), nil
}

// cannedTranscriber transcribes every page as the same heading and Mermaid diagram, and counts its transcripts.
type cannedTranscriber struct {
	mu    sync.Mutex
	calls int
}

func (r *cannedTranscriber) Tier() domain.Tier { return domain.TierSmart }
func (r *cannedTranscriber) TranscribePage(string, domain.Address) (domain.PageTranscript, error) {
	r.mu.Lock()
	r.calls++
	r.mu.Unlock()
	return domain.PageTranscript{Parts: []domain.TranscriptPart{
		{Type: domain.TranscriptPartText, Markdown: "# Kitchen\n\nTiles [?] by Friday."},
		{Type: domain.TranscriptPartDiagram, Language: "mermaid", Source: "flowchart TD\n  A --> B"},
	}}, nil
}

func (r *cannedTranscriber) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

// A page transcribed and written on since is transcribed again once it is said to be looked at.
func TestInkStream_APageWrittenOnSinceIsTranscribedAgainWhenViewed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		transcriber := &cannedTranscriber{}
		rig := newInkStreamRig(t, records, transcribing(transcriber))
		rig.session(records)
		note := rig.container()
		rig.transcribed(note)
		rig.writtenOn(note, records)

		rig.sp.Notebooks.PageViewed(note, inkPage1.String())
		synctest.Wait()
		if transcriber.count() != 2 || rig.pageStatus(note, inkPage1) != block.BlockStatusComplete {
			t.Errorf("the page looked at: %d transcripts, %s", transcriber.count(), rig.pageStatus(note, inkPage1))
		}
	})
}

// OpenOnTablet carries the page it names to the tablet, or with no page the note alone, and is
// answered with what came of it: the tablet going live on the note, its refusal and reason, a
// tablet connected that the note did not come from, or none connected. Each case's service is over
// the store the note was synced into, its radio reaching the tablet as the case's identity.
func TestInkStream_OpenOnTabletAnswersWithWhatCameOfIt(t *testing.T) {
	for _, c := range []struct {
		name     string
		answer   link.OpenNoteAnswer
		identity string
		started  bool
		outcome  ink.OpenOutcome
		reason   string
		message  string
	}{
		{"live", link.OpenNoteAnswer{}, "companion", true, ink.OpenOpened, "", "Opened on "},
		{"not in front", link.OpenNoteAnswer{Refuse: link.RefuseNotForeground}, "companion", true, ink.OpenRefused, link.RefuseNotForeground, "SieveInk is not open on the tablet"},
		{"not offered", link.OpenNoteAnswer{Refuse: link.RefuseNotOffered}, "companion", true, ink.OpenRefused, link.RefuseNotOffered, "not shared with this Sieve"},
		{"another tablet", link.OpenNoteAnswer{}, "another-companion", true, ink.OpenOtherTablet, "", "Connected to another tablet"},
		{"no tablet", link.OpenNoteAnswer{}, "companion", false, ink.OpenNoTablet, "", "No tablet connected"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), link.Record{Op: link.OpPageAdd, Page: inkPage2, Index: 1, Bounds: link.BoundsFixed})
				synced := newInkStreamRig(t, records)
				synced.session(records)
				uuid := synced.container()
				rig := newInkStreamRigOver(t, records, synced.sp.Store, c.identity)
				rig.companion.SetOpenNoteAnswer(c.answer)
				if c.started {
					rig.start()
					rig.settled("connected", func(st notebook.Status) bool { return st.Link.Phase == ink.LinkConnected })
				}
				// asked is every OPEN-NOTE the tablet has read since asked last ran.
				asked := func() []link.OpenNoteRequest {
					synctest.Wait()
					var got []link.OpenNoteRequest
					for len(rig.companion.OpenNotes) > 0 {
						got = append(got, <-rig.companion.OpenNotes)
					}
					return got
				}
				reaches := c.identity == "companion" && c.started

				for _, page := range []link.ID{inkPage2, {}} {
					pageID := ""
					if page != (link.ID{}) {
						pageID = page.String()
					}
					answer, err := rig.sp.Notebooks.OpenOnTablet(uuid, pageID)
					if err != nil || answer.Outcome != c.outcome || answer.Reason != c.reason || !strings.Contains(answer.Message, c.message) {
						t.Errorf("page %q: answered %+v, %v, want %v %q saying %q", pageID, answer, err, c.outcome, c.reason, c.message)
					}
					var want []link.OpenNoteRequest
					if reaches {
						want = []link.OpenNoteRequest{{Note: inkNoteID, Page: page}}
					}
					if got := asked(); !slices.Equal(got, want) {
						t.Errorf("page %q: the tablet was asked for %+v, want %+v", pageID, got, want)
					}
				}
			})
		})
	}
}

// OpenOnTablet of a tablet that never answers is answered no-answer once the wait for the tablet
// has passed.
func TestInkStream_OpenOnTabletOfASilentTabletEndsAsNoAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		rig := newInkStreamRig(t, records)
		rig.session(records)
		rig.companion.SetOpenNoteAnswer(link.OpenNoteAnswer{Silent: true})
		rig.start()
		rig.settled("connected", func(st notebook.Status) bool { return st.Link.Phase == ink.LinkConnected })
		answered := make(chan notebook.Opening, 1)
		go func() {
			answer, err := rig.sp.Notebooks.OpenOnTablet(rig.container(), "")
			if err != nil {
				t.Errorf("OpenOnTablet: %v", err)
			}
			answered <- answer
		}()
		synctest.Wait()
		select {
		case answer := <-answered:
			t.Fatalf("answered %+v before the tablet's time was up", answer)
		default:
		}

		time.Sleep(time.Minute)
		synctest.Wait()
		select {
		case answer := <-answered:
			if answer.Outcome != ink.OpenNoAnswer {
				t.Errorf("once the tablet's time was up: answered %+v, want no answer", answer)
			}
		default:
			t.Error("not answered once the tablet's time was up")
		}
	})
}

// OpenOnTablet of a container holding no Digital Note is refused.
func TestInkStream_OpenOnTabletRefusesWhatIsNoNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newInkStreamRig(t, inkLog())
		doc := rig.newDocument()
		if answer, err := rig.sp.Notebooks.OpenOnTablet(doc, ""); err == nil {
			t.Errorf("OpenOnTablet answered a document %+v", answer)
		}
	})
}

// namingDescriber names every note the same.
type namingDescriber struct{}

func (namingDescriber) Tier() domain.Tier { return domain.TierSmart }
func (namingDescriber) DescribeNote(string, []domain.Address) (domain.NoteMetadata, error) {
	return domain.NoteMetadata{Title: "Kitchen extension planning", Keywords: []string{"budget, rough"}}, nil
}

// A note is shown by its tablet's title until Sieve names it, and by that name after: in the
// sidebar's Ink section, in the tab strip, where a tab already open takes the name, in a tab opened afresh, on the note's own socket, which loads it under its
// tablet's title, and on the workspace socket, which is told the name once it is given.
func TestWS_Ink_ANoteIsShownByTheNameSieveGaveIt(t *testing.T) {
	records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
	engine := services.NewJobEngine(nil, 1, nil)
	t.Cleanup(engine.Stop)
	w := newInkWireOver(t, newTestFileStore(t), records, nil, naming(namingDescriber{}, engine, pngDrawer{}))
	note := w.container()
	tmpl, err := NewTemplates(os.DirFS(".."))
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	(&TabHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
	(&InkHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
	views := httptest.NewServer(r)
	defer views.Close()
	shown := func(path string) string {
		t.Helper()
		status, body := do(t, http.MethodGet, views.URL+path, "", "")
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, status, body)
		}
		return body
	}
	open := func() domain.Tab { return openTab(t, w.sp, note) }
	if tab := open(); tab.DisplayName != "Ideas" {
		t.Errorf("an unnamed note's tab is %q", tab.DisplayName)
	}
	if _, err := w.sp.State.UpdateSession(func(expanded *domain.Session) {
		expanded.SetFolderOpen(inkTreeID, true)
	}); err != nil {
		t.Fatal(err)
	}
	if loaded, err := w.sp.Editor.Load(note); err != nil || loaded.Container.Name() != "Ideas" {
		t.Errorf("an unnamed note loads as %+v, %v", loaded.Container, err)
	}
	workspace := dialWorkspaceWS(t, w.srv)
	defer workspace.Close()
	for _, path := range []string{"/ui/views/sidebar/ink", "/ui/views/tabs"} {
		if body := shown(path); !strings.Contains(body, "Ideas") {
			t.Errorf("%s does not show the tablet's title:\n%s", path, body)
		}
	}

	if _, err := w.sp.State.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink.SettleSeconds = 1
	}); err != nil {
		t.Fatal(err)
	}
	w.start()
	for named := ""; named != "Kitchen extension planning"; {
		updated := readUntil(t, workspace, protocol.TypeContainerUpdated, frameWait)
		if updated["uuid"] != note {
			t.Errorf("container-updated of %v, want %s", updated["uuid"], note)
		}
		named, _ = updated["name"].(string)
	}
	// The workspace is told the name when the notebook is written, inside the naming job; the
	// job goes on to give the name to the note's open tabs, and has done so once it has ended.
	drainAIJobs(t, engine)
	for _, path := range []string{"/ui/views/sidebar/ink", "/ui/views/tabs"} {
		if body := shown(path); !strings.Contains(body, "Kitchen extension planning") || strings.Contains(body, ">Ideas<") {
			t.Errorf("%s does not show the note's name:\n%s", path, body)
		}
	}
	if tab := open(); tab.DisplayName != "Kitchen extension planning" {
		t.Errorf("a named note's tab is %q", tab.DisplayName)
	}
	if _, err := w.sp.State.UpdateSession(func(s *domain.Session) {
		*s = domain.Session{}
	}); err != nil {
		t.Fatal(err)
	}
	if tab := open(); tab.DisplayName != "Kitchen extension planning" {
		t.Errorf("a named note's tab opened afresh is %q", tab.DisplayName)
	}
}

// A notebook's Meta tab shows, read-only, its name and its tablet's title where they differ, its
// summary, keywords and categories, the AI's CLI and when it described the note, device, pages,
// when it was created and last written, by its newest stroke, erased or not, the seq it is synced to
// and the seq it is described as of, or that it is not yet named, and its uuid, with a button that names it now
// through its describe route and says what came of that beside itself; it refreshes on the ink
// invalidation, and History and Assets are not offered. The Live view's tab shows no meta.
func TestMetaPanel_ShowsANotebooksMetadata(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		later := inkStrokeAdd(inkPage1, inkStroke(2))
		later.StartMillis = 3 * 24 * 3600 * 1000
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), later, inkStrokeAdd(inkPage1, inkStroke(3)),
			link.Record{Op: link.OpStrokeRemove, Page: inkPage1, Stroke: inkStroke(2)})
		rig := newInkStreamRig(t, records)
		rig.session(records)
		note, view := rig.container(), rig.view()
		created := time.UnixMilli(1_700_000_000_000)
		routes := newInkRoutes(t, rig.sp)
		if _, err := rig.sp.State.UpdateSession(func(s *domain.Session) {
			*s = domain.Session{Tabs: []domain.Tab{
				{ID: note, Kind: string(notebook.KindDigitalNote), DisplayName: "Ideas"}, {ID: view, Kind: string(notebook.KindLive), DisplayName: "Live"},
			}}
		}); err != nil {
			t.Fatal(err)
		}
		panel := func(uuid, tab string) string {
			t.Helper()
			status, body := routes.serve(http.MethodGet, "/ui/views/meta?uuid="+uuid+"&tab="+tab)
			if status != http.StatusOK {
				t.Fatalf("GET meta: %d %s", status, body)
			}
			return body
		}
		row := func(label, value string) string {
			return label + `</span>
  <span class="text-tn-text text-base break-words flex-1">` + value + `</span>`
		}
		button := `data-action="name-now" data-uuid="` + note + `" data-failure="Could not name this notebook"`
		refresh := metaRefresh(note)
		unnamed := panel(note, "history")
		for _, want := range []string{row("Name", "Ideas"), row("Keywords", "—"), row("Categories", "—"), row("Pages", "1"),
			row("Synced to", fmt.Sprintf("seq %d", len(records))), row("Described as of", "not yet named"), note, button,
			row("CLI", "—"), row("AI described", "—"), row("Created", metaFmtTime(created)), row("Last written", metaFmtTime(created.AddDate(0, 0, 3))),
			">Refresh name and summary<", "data-meta-name-now-status", refresh, `data-active-tab="meta"`} {
			if !strings.Contains(unnamed, want) {
				t.Errorf("an unnamed notebook's panel lacks %q:\n%s", want, unnamed)
			}
		}
		for _, absent := range []string{"Tablet title", ">History<", ">Assets<", "Focus count"} {
			if strings.Contains(unnamed, absent) {
				t.Errorf("an unnamed notebook's panel shows %q", absent)
			}
		}

		if _, err := notebooktest.Describe(rig.sp.Store, rig.sp.Notebooks, note, domain.NoteMetadata{Title: "Kitchen extension planning", Summary: "Plans.",
			Keywords: []string{"extension", "budget"}, Categories: []string{"Home"}, CLI: "claude"}, 1); err != nil {
			t.Fatal(err)
		}
		seedStoredMeta(t, rig.sp, note, "ai_last_evaluated", time.Date(2026, 12, 3, 9, 42, 0, 0, time.Local).Format(domain.MetaAiTimeLayout))
		named := panel(note, "meta")
		for _, want := range []string{row("Name", "Kitchen extension planning"), row("Tablet title", "Ideas"), "Plans.",
			">extension<", ">budget<", "data-meta-categories", ">Home<", row("Described as of", "seq 1"),
			row("CLI", "claude"), row("AI described", "Dec 3, 2026, 9:42 AM")} {
			if !strings.Contains(named, want) {
				t.Errorf("a named notebook's panel lacks %q:\n%s", want, named)
			}
		}
		if live := panel(view, "meta"); !strings.Contains(live, "No meta") || strings.Contains(live, "Refresh name and summary") {
			t.Errorf("the Live view's panel is\n%s", live)
		}
	})
}

// While its tablet is connected and offers it, a notebook's Delete is refused everywhere: its row
// says why, the dialog says why and offers no Delete, and the route answers 409 with the same
// words, leaving the container held.
func TestInkDelete_IsRefusedWhileTheTabletOffersTheNotebook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		rig := newInkStreamRig(t, records)
		routes := newInkRoutes(t, rig.sp)
		rig.start()
		rig.settled("caught up", func(st notebook.Status) bool {
			return st.Link.Phase == ink.LinkConnected && len(st.Notes) == 1 && st.Notes[0].Seq == uint32(len(records))
		})
		uuid := rig.container()
		if _, err := rig.sp.State.UpdateSession(func(session *domain.Session) {
			session.OpenFolders = append(session.OpenFolders, inkTreeID)
		}); err != nil {
			t.Fatal(err)
		}

		refused := strings.ReplaceAll(inkDeleteRefused, "'", "&#39;")
		if _, row := routes.serve(http.MethodGet, "/ui/views/sidebar/ink"); !strings.Contains(row, `data-ctx-delete-refused="`+refused+`"`) {
			t.Errorf("the row does not say Delete is refused:\n%s", row)
		}
		status, body := routes.serve(http.MethodGet, "/ui/views/sidebar/dialog/delete?id="+uuid+"&name=Strokes&type=notebook")
		if status != http.StatusOK || !strings.Contains(body, refused) || strings.Contains(body, `type="submit"`) {
			t.Errorf("the dialog: %d\n%s", status, body)
		}
		status, body = routes.serve(http.MethodDelete, "/api/ink/notes/"+uuid)
		if status != http.StatusConflict || strings.TrimSpace(body) != inkDeleteRefused {
			t.Errorf("the route answered %d %q", status, body)
		}
		if _, err := rig.sp.Notebooks.Load(uuid); err != nil {
			t.Errorf("a refused delete removed the notebook: %v", err)
		}
	})
}

// inkWire is the document wire's harness with Ink enabled over a store into which a session in a
// synctest bubble has already synced the note: its service, built afresh over that store, has not
// been started.
type inkWire struct {
	*inkSieve
	srv *httptest.Server
	// doc is the uuid of the harness's buffer: a container that holds no note.
	doc string
}

// newInkWire is the wire over a store into which a session has synced records, each of prepare
// having then run on the rig that synced them, inside its bubble.
func newInkWire(t *testing.T, records []link.Record, prepare ...func(*inkStreamRig)) *inkWire {
	t.Helper()
	return newInkWireOver(t, newTestFileStore(t), records, nil, nil, prepare...)
}

// newInkWireOver is newInkWire over the store st, the notebook service of the rig that synced the
// records wired as prepared leaves it and the wire's as served leaves it; nil leaves either as it is.
func newInkWireOver(t *testing.T, st store.Store, records []link.Record, prepared, served func(*notebook.Wiring),
	prepare ...func(*inkStreamRig)) *inkWire {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		rig := newInkStreamRigOver(t, records, st, "companion", wiring(prepared)...)
		rig.session(records)
		for _, p := range prepare {
			p(rig)
		}
	})
	w := &inkWire{}
	w.inkSieve = newInkSieve(t, records, "companion", func(tablets radio.Radio) *sieve.ServiceProvider {
		var sp *sieve.ServiceProvider
		w.srv, sp, _, w.doc = newWsTestServerOver(t, 0, nil, st, tablets, testSpellService(), wiring(served)...)
		return sp
	})
	return w
}

// wiring is wire as the rigs take it: none when it is nil.
func wiring(wire func(*notebook.Wiring)) []func(*notebook.Wiring) {
	if wire == nil {
		return nil
	}
	return []func(*notebook.Wiring){wire}
}

// uuidGuardStore is a store that records every call naming the uuid it guards, which is a uuid no
// store holds: each such call is a lookup a file store answers by scanning the disk.
type uuidGuardStore struct {
	store.Store
	mu      sync.Mutex
	guarded string
	asked   []string
}

func (g *uuidGuardStore) guard(uuid string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.guarded = uuid
}

func (g *uuidGuardStore) note(call, uuid string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if uuid != "" && uuid == g.guarded {
		g.asked = append(g.asked, call)
	}
}

func (g *uuidGuardStore) calls() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.asked...)
}

func (g *uuidGuardStore) LoadByUUID(uuid string) (store.Storable, error) {
	g.note("LoadByUUID", uuid)
	return g.Store.LoadByUUID(uuid)
}

func (g *uuidGuardStore) Load(cat store.Category, key string) (store.Storable, error) {
	g.note("Load", key)
	return g.Store.Load(cat, key)
}

func (g *uuidGuardStore) LoadAsset(cat store.Category, uuid, key string) (store.AssetStorable, error) {
	g.note("LoadAsset", uuid)
	return g.Store.LoadAsset(cat, uuid, key)
}

func (g *uuidGuardStore) AppendAsset(cat store.Category, uuid, key string, data []byte) (store.AssetStorable, error) {
	g.note("AppendAsset", uuid)
	return g.Store.AppendAsset(cat, uuid, key, data)
}

func (g *uuidGuardStore) CreateAsset(cat store.Category, parent, id string, body []byte) (store.AssetStorable, error) {
	g.note("CreateAsset", parent)
	return g.Store.CreateAsset(cat, parent, id, body)
}

func (g *uuidGuardStore) DeleteAsset(cat store.Category, uuid, key string) error {
	g.note("DeleteAsset", uuid)
	return g.Store.DeleteAsset(cat, uuid, key)
}

func (g *uuidGuardStore) LoadFolder(cat store.Category, key string) (store.FolderStorable, error) {
	g.note("LoadFolder", key)
	return g.Store.LoadFolder(cat, key)
}

// No path a Live tab takes asks the store for the Live view's uuid, which no store holds: opening
// it, its load, its page, switching to another tab and back, its meta panel by uuid and
// as the active tab, the tab strip's status refresh, the dwell ping, the Ink and Library sidebars
// and the view's own refresh each decide by what the tab or node is first.
func TestWS_Ink_NoPathOfALiveTabAsksTheStoreForIt(t *testing.T) {
	guard := &uuidGuardStore{Store: newTestFileStore(t)}
	records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
	w := newInkWireOver(t, guard, records, nil, nil)
	note, view := w.container(), w.view()
	guard.guard(view)
	w.companion.Live = true
	w.start()
	waitFor(t, func() bool { return w.sp.Notebooks.LiveNote() == note }, "the Live view never mirrored the note")

	tmpl, err := NewTemplates(os.DirFS(".."))
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	(&NoteHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
	(&MetaHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
	(&TabHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
	(&SideBarHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
	(&InkHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
	views := httptest.NewServer(r)
	defer views.Close()
	get := func(path string) {
		t.Helper()
		if status, body := do(t, http.MethodGet, views.URL+path, "", ""); status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, status, body)
		}
	}
	open := func(uuid string) { openTab(t, w.sp, uuid) }

	for i := 0; i < 3; i++ {
		open(view)
		if loaded, err := w.sp.Editor.Load(view); err != nil || loaded.Container != nil {
			t.Fatalf("the Live view loads %+v, %v", loaded, err)
		}
		if _, err := w.sp.Notebooks.InkPage(view, inkPage1.String(), ""); err != nil {
			t.Fatalf("the Live view's page: %v", err)
		}
		w.sp.Editor.Focus(view)
		get("/ui/views/meta?uuid=" + view)
		get("/ui/views/meta")
		get("/ui/views/tabs")
		get("/ui/views/sidebar/ink")
		get("/ui/views/sidebar")
		if err := w.sp.Editor.Refresh(view); err != nil {
			t.Fatal(err)
		}
		open(note)
	}
	if asked := guard.calls(); len(asked) != 0 {
		t.Errorf("the store was asked for the Live view's uuid by %v", asked)
	}
}

// A page's transcript is copied by NewDocumentFromTranscript into a document of its own, named for
// the note and the page, holding the transcript's blocks, leaving the note's transcript as it was.
// A container holding no note is refused.
func TestInkTranscript_IsCopiedIntoADocumentOfItsOwn(t *testing.T) {
	records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
	transcriber := &cannedTranscriber{}
	w := newInkWireOver(t, newTestFileStore(t), records, transcribing(&cannedTranscriber{}), transcribing(transcriber),
		func(rig *inkStreamRig) { rig.transcribed(rig.container()) })
	note := w.container()

	uuid, err := w.sp.Editor.NewDocumentFromTranscript(note, inkPage1.String())
	if err != nil || uuid == "" || uuid == note {
		t.Fatalf("new document: %q, %v", uuid, err)
	}
	doc, err := w.sp.Documents.LoadByUUID(uuid)
	if err != nil || doc.Meta().DisplayName() != "Ideas — page 1" {
		t.Fatalf("the new document: %v, %v", doc, err)
	}
	openTab(t, w.sp, uuid)
	loaded, err := w.sp.Editor.Load(uuid)
	if err != nil || loaded.Container.Name() != "Ideas — page 1" || len(loaded.Blocks) != 2 ||
		loaded.Blocks[0].Attrs["content"] != "# Kitchen\n\nTiles [?] by Friday." {
		t.Errorf("the new document loads as %+v, %v", loaded, err)
	}
	if got := w.pageStatus(note, inkPage1); got != block.BlockStatusComplete || transcriber.count() != 0 {
		t.Errorf("the note's transcript after New document: %q, %d transcripts", got, transcriber.count())
	}

	if made, err := w.sp.Editor.NewDocumentFromTranscript(w.doc, inkPage1.String()); err == nil {
		t.Errorf("a document's transcript made %q", made)
	}
}

// A notebook loads as its pages in its order, any number of them, none included, under the
// notebook's own kind; each page names its origin in the notebook and its own log, which the
// session kept.
func TestLoad_ANotebookOpensAsItsPages(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ops   []link.Record
		pages []string
	}{
		{"of no pages", []link.Record{{Op: link.OpPageRemove, Page: inkPage1}}, nil},
		{"of several pages", []link.Record{{Op: link.OpPageAdd, Page: inkPage2, Index: 1, Bounds: link.BoundsFixed}},
			[]string{inkPage1.String(), inkPage2.String()}},
		{"of a page placed before another", []link.Record{{Op: link.OpPageAdd, Page: inkPage2, Index: 0, Bounds: link.BoundsFixed}},
			[]string{inkPage2.String(), inkPage1.String()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newInkWire(t, inkLog(tc.ops...))
			openTab(t, w.sp, w.container())
			loaded, err := w.sp.Editor.Load(w.container())
			if err != nil {
				t.Fatal(err)
			}
			var pages []string
			for _, blk := range loaded.Blocks {
				if blk.Kind != notebook.KindInkPage {
					t.Errorf("a block of kind %v", blk.Kind)
				}
				pages = append(pages, blk.ID)
				log := "strokes-" + blk.ID + ".jsonl"
				if blk.Attrs[notebook.AttrPageOrigin] != domain.NewLeafAddress(w.container(), blk.ID).String() ||
					blk.Attrs[notebook.AttrPageStrokes] != domain.NewLeafAddress(w.container(), log).String() {
					t.Errorf("page %v names origin %v and log %v", blk.ID, blk.Attrs[notebook.AttrPageOrigin], blk.Attrs[notebook.AttrPageStrokes])
				}
				if nb, err := w.sp.Notebooks.Load(w.container()); err != nil {
					t.Fatal(err)
				} else if _, err := w.sp.Store.LoadAsset(nb.Storable().Category(), nb.UUID(), log); err != nil {
					t.Errorf("page %v has no log: %v", blk.ID, err)
				}
			}
			if c := loaded.Container; c == nil || c.Kind() != notebook.KindDigitalNote || c.UUID() != w.container() || !slices.Equal(pages, tc.pages) {
				t.Errorf("loaded %+v, pages %v", c, pages)
			}
		})
	}
}
