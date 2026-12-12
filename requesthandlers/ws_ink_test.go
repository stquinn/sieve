package requesthandlers

import (
	"context"
	"encoding/binary"
	"encoding/json"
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
	"github.com/gorilla/websocket"

	"sieve/ident"
	"sieve/sieve"
	"sieve/sieve/block"
	"sieve/sieve/block/processors"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/ink"
	"sieve/sieve/ink/link"
	"sieve/sieve/ink/radio"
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

// newInkSieve enables Ink on sp and gives it a service, stopped with the test, whose radio reaches
// a companion serving records, every link reporting identity; the editor resolves the notes and
// the Live view through it, as the composition root wires them.
func newInkSieve(t *testing.T, sp *sieve.ServiceProvider, records []link.Record, identity string) *inkSieve {
	t.Helper()
	block.RegisterProcessor(ink.NewInkPageKind())
	s := &inkSieve{t: t, sp: sp, companion: link.NewScriptedCompanion(inkKey, inkNoteID, inkPage1, records)}
	if _, err := sp.State.UpdateSettings(func(settings *domain.Settings) {
		settings.Ink = domain.InkSettings{Enabled: true, Key: inkKey.Text()}
	}); err != nil {
		t.Fatal(err)
	}
	sp.Ink = ink.NewInkService(sp.State, sp.Notebooks, ink.NewNoteStaging(t.TempDir()), ink.NewPageLogs(sp.Notebooks), nil,
		radio.NewMemory(identity, s.companion.Serve), nil)
	t.Cleanup(sp.Ink.Stop)
	sp.Nodes = editor.NewRouter(ink.NewNotebooks(sp.Ink), sp.Ink.LiveView())
	sp.Editor.SetNodes(sp.Nodes)
	sp.Ink.SetChangeListener(sp.Editor)
	return s
}

func (s *inkSieve) start() {
	s.t.Helper()
	if err := s.sp.Ink.Start(); err != nil {
		s.t.Fatal(err)
	}
}

// container is the uuid of the container holding the note; it fails unless one note is held.
func (s *inkSieve) container() string {
	s.t.Helper()
	notes := s.sp.Ink.Status().Notes
	if len(notes) != 1 {
		s.t.Fatalf("notes %+v", notes)
	}
	return notes[0].UUID
}

// view is the uuid of the Live view.
func (s *inkSieve) view() string { return s.sp.Ink.LiveView().UUID() }

// transcribeWith makes transcriber the transcriber of the notes' pages, their images drawn by
// pngDrawer, wired as the composition root wires the page transcripts.
func (s *inkSieve) transcribeWith(transcriber ink.PageTranscriber) {
	block.RegisterProcessor(&processors.ProseProcessor{})
	block.RegisterProcessor(processors.NewDiagramProcessor(block.BlockServices{}))
	s.sp.InkTranscripts = ink.NewPageTranscripts(s.sp.Ink, ink.NewPageImages(s.sp.Ink, pngDrawer{}), transcriber, nil,
		block.NewDocumentCodec(block.GlobalRegistry()), s.sp.Editor)
	block.RegisterProcessor(ink.NewInkPageKind().TranscribedBy(s.sp.InkTranscripts))
}

// pageStatus is the status of the job of page of the note in container note, as its kind reads it.
func (s *inkSieve) pageStatus(note string, page link.ID) string {
	s.t.Helper()
	nb, err := s.sp.Notebooks.Load(note)
	if err != nil {
		s.t.Fatal(err)
	}
	pg, _ := nb.Page(page.String())
	return ink.NewInkPageKind().Status(&pg)
}

// inkStreamRig is an inkStream over an inkSieve with no socket, built inside a synctest bubble.
// The stream's listener methods run on the service's goroutines as they do under the handler; a
// socket's requests are made by calling the stream's methods with the socket's uuid; and every
// frame the stream sends is recorded, in one line each, under the uuid it is sent to.
type inkStreamRig struct {
	*inkSieve
	stream *inkStream

	mu   sync.Mutex
	sent map[string][]string
}

func newInkStreamRig(t *testing.T, records []link.Record) *inkStreamRig {
	t.Helper()
	return newInkStreamRigOver(t, records, newTestFileStore(t), "companion")
}

// newInkStreamRigOver is newInkStreamRig over the store st, whose radio reports identity for the
// tablet it reaches.
func newInkStreamRigOver(t *testing.T, records []link.Record, st store.Store, identity string) *inkStreamRig {
	t.Helper()
	rig := &inkStreamRig{inkSieve: newInkSieve(t, newTestProvider(t, st, 0), records, identity), sent: map[string][]string{}}
	rig.subscribe()
	return rig
}

// subscribe makes the rig's stream one over the service and the page transcripts the services
// hold now, closing the one before.
func (rig *inkStreamRig) subscribe() {
	if rig.stream != nil {
		rig.stream.close()
	}
	stream := newInkStream(rig.sp.Ink, rig.sp.InkTranscripts, rig.record)
	rig.t.Cleanup(stream.close)
	rig.stream = stream
}

func (rig *inkStreamRig) record(uuid string, frame interface{}) {
	line := rig.line(frame)
	rig.mu.Lock()
	defer rig.mu.Unlock()
	rig.sent[uuid] = append(rig.sent[uuid], line)
}

// frames is every frame sent to uuid, in order, once the bubble has settled.
func (rig *inkStreamRig) frames(uuid string) []string {
	synctest.Wait()
	rig.mu.Lock()
	defer rig.mu.Unlock()
	return slices.Clone(rig.sent[uuid])
}

// settled is the service's status once the bubble has settled; it fails the test unless ok holds
// of it.
func (rig *inkStreamRig) settled(what string, ok func(ink.Status) bool) ink.Status {
	rig.t.Helper()
	synctest.Wait()
	st := rig.sp.Ink.Status()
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
	rig.settled("caught up", func(st ink.Status) bool {
		for _, n := range st.Notes {
			if n.Title == records[0].Title {
				return st.Link.Phase == ink.LinkConnected && n.Seq == head
			}
		}
		return false
	})
	rig.sp.Ink.Stop()
}

// replies asks the stream, as socket, for page, as a view of renderer asks ("" for none), and
// answers every frame the answer was made of.
func (rig *inkStreamRig) replies(socket string, page, renderer string) []interface{} {
	var got []interface{}
	rig.stream.answerPage(socket, protocol.InkPageFrame{Type: protocol.TypeInkPage, OpID: "op-page", PageID: page, Renderer: renderer},
		func(frame interface{}) { got = append(got, frame) })
	return got
}

// ask is replies in one line each.
func (rig *inkStreamRig) ask(socket string, page link.ID) []string {
	var lines []string
	for _, frame := range rig.replies(socket, page.String(), "") {
		lines = append(lines, rig.line(frame))
	}
	return lines
}

// answer is the page answer to socket's ask of page as a view of renderer.
func (rig *inkStreamRig) answer(socket string, page link.ID, renderer string) protocol.InkPageContentFrame {
	rig.t.Helper()
	got := rig.replies(socket, page.String(), renderer)
	if len(got) == 0 {
		rig.t.Fatal("the page was not answered")
	}
	answer, ok := got[0].(protocol.InkPageContentFrame)
	if !ok {
		rig.t.Fatalf("answered first with %T", got[0])
	}
	return answer
}

// newDocument is the uuid of a new document: a container that holds no note.
func (rig *inkStreamRig) newDocument() string {
	rig.t.Helper()
	doc, err := rig.sp.Documents.New()
	if err == nil {
		doc, err = rig.sp.Documents.Save(doc)
	}
	if err != nil {
		rig.t.Fatal(err)
	}
	return doc.UUID()
}

// transcribed has transcriber transcribe page 1 of the note in container, asked for as a page's
// retry asks, with the rig's stream holding the page transcripts; it fails unless the page's
// transcript is then complete.
func (rig *inkStreamRig) transcribed(container string, transcriber ink.PageTranscriber) {
	rig.t.Helper()
	rig.transcribeWith(transcriber)
	rig.subscribe()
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

// line is a frame the stream sends or answers with, in one line: a word for what it is and what
// it carries that the tests assert.
func (*inkStreamRig) line(frame interface{}) string {
	switch f := frame.(type) {
	case protocol.InkLivePageFrame:
		if !f.Live {
			return "not live"
		}
		return "live " + f.PageID + " in " + f.View
	case protocol.InkLiveFrame:
		records := make([]string, len(f.Records))
		for i, r := range f.Records {
			records[i] = fmt.Sprintf("%s %d %s %d (%g, %g) %g %d", r.Record, r.Stroke, r.Tool, r.WidthClass, r.X, r.Y, r.Pressure, r.TMillis)
		}
		return "ink " + strings.Join(records, "; ")
	case protocol.InkStrokeAddedFrame:
		return fmt.Sprintf("added %d %s %s", f.Seq, f.PageID, f.Stroke.ID)
	case protocol.InkStrokeRemovedFrame:
		return fmt.Sprintf("removed %d %s %s", f.Seq, f.PageID, f.StrokeID)
	case protocol.InkLogRestartedFrame:
		return "restarted"
	case protocol.InkPageContentFrame:
		switch {
		case f.Reason != "":
			return f.Reason + " " + f.PageID
		case f.Error != "":
			return "refused " + f.PageID
		case f.Drawing != "":
			return fmt.Sprintf("drawing %s @%d", f.PageID, f.Seq)
		}
		var page protocol.InkPageExport
		_ = json.Unmarshal(f.Page, &page)
		strokes := make([]string, len(page.Strokes))
		for i, s := range page.Strokes {
			strokes[i] = s.ID
		}
		return fmt.Sprintf("page %s @%d %s %v", f.PageID, f.Seq, page.Note.Title, strokes)
	}
	return fmt.Sprintf("%T", frame)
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
		if refused := rig.answer(doc, inkPage1, ""); !strings.Contains(refused.Error, "names no notebook") {
			t.Errorf("a document is refused with %q", refused.Error)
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
		if err := rig.sp.Notebooks.DeleteAsset(held, ink.StrokesKey); err != nil {
			t.Fatal(err)
		}

		for _, page := range []string{inkPage1.String(), ""} {
			if got := rig.replies(uuid, page, ""); len(got) != 1 || rig.line(got[0]) != protocol.InkPageSyncing+" "+page {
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

// A socket that releases its note holds it no more, and is told nothing of the strokes a later
// session commits.
func TestInkStream_ASocketThatReleasesItsNoteIsToldNoMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		rig := newInkStreamRig(t, first)
		rig.session(first)
		uuid := rig.container()
		rig.answer(uuid, inkPage1, "")
		before := rig.frames(uuid)

		rig.stream.release(uuid)
		rig.session(inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(3))))
		if got := rig.frames(uuid); !slices.Equal(got, before) || rig.stream.notes.Holds(uuid) {
			t.Errorf("after the release: told %q, held %t", got[len(before):], rig.stream.notes.Holds(uuid))
		}
	})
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
		rig.settled("live", func(ink.Status) bool { return rig.sp.Ink.Live().Container == uuid })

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
		rig.settled("mirrored", func(ink.Status) bool { mirrored, _ := rig.sp.Ink.LiveView().Mirrors(); return mirrored == uuid })
		for _, socket := range []string{uuid, view} {
			if answer := rig.answer(socket, inkPage1, ""); answer.Seq != uint32(len(first)) || answer.Error != "" {
				t.Fatalf("%s answered %+v", socket, answer)
			}
		}
		rig.sp.Ink.Stop()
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

// A note held by its own socket and by the Live view's is held until both have released it.
func TestInkStream_ANoteIsHeldUntilEverySocketHoldingItReleasesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		rig := newInkStreamRig(t, records)
		rig.session(records)
		uuid, view := rig.container(), rig.view()
		rig.companion.Live = true
		rig.start()
		rig.settled("mirrored", func(ink.Status) bool { mirrored, _ := rig.sp.Ink.LiveView().Mirrors(); return mirrored == uuid })
		rig.answer(uuid, inkPage1, "")
		rig.answer(view, inkPage1, "")

		rig.stream.release(uuid)
		if !rig.stream.notes.Holds(uuid) {
			t.Error("the note was let go while the Live view's socket still held it")
		}
		rig.stream.release(view)
		if rig.stream.notes.Holds(uuid) {
			t.Error("the note is still held with both sockets released")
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
		for _, n := range rig.sp.Ink.Status().Notes {
			if n.Title == "Ideas" {
				ideas = n.UUID
			}
		}
		view := rig.view()
		rig.companion.Live = true
		rig.start()
		rig.settled("mirroring Ideas", func(ink.Status) bool { mirrored, _ := rig.sp.Ink.LiveView().Mirrors(); return mirrored == ideas })
		if answer := rig.answer(view, inkPage1, ""); answer.Error != "" {
			t.Fatalf("answer %+v", answer)
		}
		rig.sp.Ink.Stop()
		before := len(rig.frames(view))

		rig.companion.LiveOf, rig.companion.Page = board, boardPage
		rig.session(inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(5))))
		if got, want := rig.frames(view)[before:], []string{"live " + boardPage.String() + " in " + view, "not live"}; !slices.Equal(got, want) {
			t.Errorf("the Live view's socket was told %q, want %q", got, want)
		}
		if rig.stream.notes.Holds(ideas) {
			t.Error("the note no longer live is still held for the Live view")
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
	rig.settled("live", func(ink.Status) bool { return rig.sp.Ink.Live().Container == uuid })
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
					rig.sp.Ink.Stop()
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
		for _, n := range rig.sp.Ink.Status().Notes {
			if n.Title == "Board" {
				board = n.UUID
			} else {
				elsewhere = n.UUID
			}
		}
		rig.answer(board, inkPage1, "")
		rig.companion.Live, rig.companion.Ink = true, liveView(-3, -1.75)
		rig.start()
		rig.settled("live", func(ink.Status) bool { return rig.sp.Ink.Live().Container == board })
		if got := rig.ask(rig.view(), inkPage1); len(got) != 3 {
			t.Fatalf("the window was not replayed: %q", got)
		}

		for _, uuid := range []string{elsewhere, board} {
			if result, err := rig.sp.Ink.OpenOnTablet(uuid, ""); err != nil || result.Outcome != ink.OpenOpened {
				t.Fatalf("open %s on the tablet: %v %v", uuid, result, err)
			}
			rig.settled("live", func(ink.Status) bool { return rig.sp.Ink.Live().Container == uuid })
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
			rig.stream.keepDrawing(uuid, protocol.InkKeepDrawingFrame{Type: protocol.TypeInkKeepDrawing, PageID: inkPage1.String(), Key: key, Drawing: svg})
		}
		named := func(key string) {
			t.Helper()
			nb, err := rig.sp.Notebooks.Load(uuid)
			if err != nil {
				t.Fatal(err)
			}
			want := domain.NewLeafAddress(uuid, "drawing-"+inkPage1.String()+"-"+key+".svg").String()
			if pg, _ := nb.Page(inkPage1.String()); pg.StringAttr(ink.AttrPageDrawing) != want {
				t.Errorf("the page names the drawing %q, want %q", pg.StringAttr(ink.AttrPageDrawing), want)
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
		rig.stream.release(uuid)
		if again := rig.answer(uuid, inkPage1, "2"); again.Key != moved.Key || again.Drawing != drawing(moved.Key, "2") || again.Seq != uint32(len(all)) {
			t.Errorf("opened afresh: %+v, want key %v", again, moved.Key)
		}
		if full := rig.answer(uuid, inkPage1, ""); full.Key != moved.Key || full.Page == nil || full.Seq != uint32(len(all)) {
			t.Errorf("the page asked in full of a note answered from its drawing: %+v", full)
		}

		// The log grows by a stroke while nobody holds the note: the drawing kept before it is still
		// the answer, at its own seq, and the stroke follows as a change.
		grown := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(2)), inkStrokeAdd(inkPage1, inkStroke(3)))
		rig.stream.release(uuid)
		rig.session(grown)
		got := rig.replies(uuid, inkPage1.String(), "2")
		if a, _ := got[0].(protocol.InkPageContentFrame); a.Key != moved.Key || a.Drawing != drawing(moved.Key, "2") {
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
		rig.stream.release(uuid)
		rig.session(paged)
		if a := rig.answer(uuid, inkPage1, "2"); a.Drawing != "" || a.Page == nil || a.Seq != uint32(len(paged)) {
			t.Errorf("after a page was added: %+v", a)
		}
	})
}

// pngDrawer draws every page as the PNG signature and its key.
type pngDrawer struct{}

func (pngDrawer) DrawPage(_ context.Context, page ink.PageDrawing) ([]byte, error) {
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

// A page transcribed and written on since is transcribed again once a socket says it was looked at.
func TestInkStream_APageWrittenOnSinceIsTranscribedAgainWhenViewed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		rig := newInkStreamRig(t, records)
		rig.session(records)
		note := rig.container()
		transcriber := &cannedTranscriber{}
		rig.transcribed(note, transcriber)
		rig.writtenOn(note, records)

		rig.stream.pageViewed(note, protocol.InkPageViewedFrame{Type: protocol.TypeInkPageViewed, PageID: inkPage1.String()})
		synctest.Wait()
		if transcriber.count() != 2 || rig.pageStatus(note, inkPage1) != block.BlockStatusComplete {
			t.Errorf("the page looked at: %d transcripts, %s", transcriber.count(), rig.pageStatus(note, inkPage1))
		}
	})
}

// An ink-open-on-tablet carries the page to the tablet, and the open-on-tablet route the note
// alone, and each is answered with what came of it: the tablet going live on the note, its refusal
// and reason, a tablet connected that the note did not come from, or none connected. Each case's
// service is over the store the note was synced into, its radio reaching the tablet as the case's
// identity.
func TestInkStream_OpenOnTabletAnswersWithWhatCameOfIt(t *testing.T) {
	for _, c := range []struct {
		name     string
		answer   link.OpenNoteAnswer
		identity string
		started  bool
		outcome  string
		reason   string
		message  string
	}{
		{"live", link.OpenNoteAnswer{}, "companion", true, protocol.InkOpenOpened, "", "Opened on "},
		{"not in front", link.OpenNoteAnswer{Refuse: link.RefuseNotForeground}, "companion", true, protocol.InkOpenRefused, link.RefuseNotForeground, "SieveInk is not open on the tablet"},
		{"not offered", link.OpenNoteAnswer{Refuse: link.RefuseNotOffered}, "companion", true, protocol.InkOpenRefused, link.RefuseNotOffered, "not shared with this Sieve"},
		{"another tablet", link.OpenNoteAnswer{}, "another-companion", true, protocol.InkOpenOtherTablet, "", "Connected to another tablet"},
		{"no tablet", link.OpenNoteAnswer{}, "companion", false, protocol.InkOpenNoTablet, "", "No tablet connected"},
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
					rig.settled("connected", func(st ink.Status) bool { return st.Link.Phase == ink.LinkConnected })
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
				var asks []link.OpenNoteRequest
				if c.identity == "companion" && c.started {
					asks = []link.OpenNoteRequest{{Note: inkNoteID, Page: inkPage2}}
				}

				engine := services.NewJobEngine(nil, 1, nil)
				t.Cleanup(engine.Stop)
				var got []interface{}
				rig.stream.openOnTablet(engine, uuid, protocol.InkOpenOnTabletFrame{Type: protocol.TypeInkOpenOnTablet, OpID: "op-open", PageID: inkPage2.String()},
					func(frame interface{}) { got = append(got, frame) })
				synctest.Wait()
				if want := protocol.NewInkOpenOnTabletResultFrame("op-open", c.outcome, c.reason); len(got) != 1 || got[0] != want {
					t.Errorf("answered %v, want %+v", got, want)
				}
				if got := asked(); !slices.Equal(got, asks) {
					t.Errorf("the tablet was asked for %+v, want %+v", got, asks)
				}

				status, body := newInkRoutes(t, rig.sp).serve(http.MethodPost, "/api/ink/notes/"+uuid+"/open-on-tablet")
				var answer protocol.InkOpenOnTabletResponse
				if err := json.Unmarshal([]byte(body), &answer); status != http.StatusOK || err != nil || answer.Outcome != c.outcome ||
					answer.Reason != c.reason || !strings.Contains(answer.Message, c.message) {
					t.Errorf("the route answered %d %s, want %s %q saying %q", status, body, c.outcome, c.reason, c.message)
				}
				for i := range asks {
					asks[i].Page = link.ID{}
				}
				if got := asked(); !slices.Equal(got, asks) {
					t.Errorf("the route asked the tablet for %+v, want %+v", got, asks)
				}
			})
		})
	}
}

// An ink-open-on-tablet is a job on ink's sync pool: asked of a tablet that never answers, it is
// answered no-answer once the wait for the tablet has passed, and only then does the pool run the
// job after it.
func TestInkStream_OpenOnTabletOfASilentTabletEndsAsNoAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		rig := newInkStreamRig(t, records)
		rig.session(records)
		rig.companion.SetOpenNoteAnswer(link.OpenNoteAnswer{Silent: true})
		rig.start()
		rig.settled("connected", func(st ink.Status) bool { return st.Link.Phase == ink.LinkConnected })
		engine := services.NewJobEngine(map[string]int{ink.SyncJobCategory: 1}, 1, nil)
		t.Cleanup(engine.Stop)
		// mu guards got and next, written by the pool's worker once virtual time has passed.
		var mu sync.Mutex
		var got []interface{}
		next := false
		seen := func() ([]interface{}, bool) {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(got), next
		}
		rig.stream.openOnTablet(engine, rig.container(), protocol.InkOpenOnTabletFrame{Type: protocol.TypeInkOpenOnTablet, OpID: "op-open"},
			func(frame interface{}) { mu.Lock(); got = append(got, frame); mu.Unlock() })
		engine.Submit(services.JobDescriptor{Category: ink.SyncJobCategory, Meta: domain.JobInfo{JobID: "next", Label: "Next"},
			OnFinished: func(any) { mu.Lock(); next = true; mu.Unlock() }})
		synctest.Wait()
		if answered, ran := seen(); len(answered) != 0 || ran {
			t.Fatalf("before the tablet's time was up: answered %v, the next job finished %v", answered, ran)
		}

		time.Sleep(time.Minute)
		synctest.Wait()
		answered, ran := seen()
		if want := protocol.NewInkOpenOnTabletResultFrame("op-open", protocol.InkOpenNoAnswer, ""); len(answered) != 1 || answered[0] != want || !ran {
			t.Errorf("once the tablet's time was up: answered %v, the next job finished %v; want %+v and the next job run", answered, ran, want)
		}
	})
}

// An ink-open-on-tablet of a container holding no Digital Note is answered with an error and no
// outcome, and the route answers it 404.
func TestInkStream_OpenOnTabletRefusesWhatIsNoNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newInkStreamRig(t, inkLog())
		doc := rig.newDocument()
		engine := services.NewJobEngine(nil, 1, nil)
		t.Cleanup(engine.Stop)
		var got []interface{}
		rig.stream.openOnTablet(engine, doc, protocol.InkOpenOnTabletFrame{Type: protocol.TypeInkOpenOnTablet, OpID: "op-open"},
			func(frame interface{}) { got = append(got, frame) })
		synctest.Wait()
		if answer, _ := got[0].(protocol.InkOpenOnTabletResultFrame); len(got) != 1 || answer.Error == "" || answer.Outcome != "" || answer.OpID != "op-open" {
			t.Errorf("a document answered %v", got)
		}
		if status, body := newInkRoutes(t, rig.sp).serve(http.MethodPost, "/api/ink/notes/"+doc+"/open-on-tablet"); status != http.StatusNotFound {
			t.Errorf("the route answered a document %d %s", status, body)
		}
	})
}

// namingImages answers every page of a note with an image address beside its log.
type namingImages struct{}

func (namingImages) Image(_ context.Context, uuid string, page int) (ink.PageImage, error) {
	return ink.PageImage{Address: domain.NewLeafAddress(uuid, fmt.Sprintf("page-%d.png", page))}, nil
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
	w := newInkWire(t, records)
	note := w.container()
	tmpl, err := NewTemplates(os.DirFS(".."))
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	(&NoteHandler{ServiceProvider: w.sp, Tmpl: tmpl}).RegisterPaths(r)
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
	open := func() domain.Tab {
		t.Helper()
		if status, body := do(t, http.MethodPost, views.URL+"/api/container/open/"+note, "", ""); status != http.StatusOK {
			t.Fatalf("open: %d %s", status, body)
		}
		for _, tab := range w.sp.State.LoadSession().Tabs {
			if tab.ID == note {
				return tab
			}
		}
		t.Fatal("no tab of the note")
		return domain.Tab{}
	}
	if tab := open(); tab.DisplayName != "Ideas" {
		t.Errorf("an unnamed note's tab is %q", tab.DisplayName)
	}
	if _, err := w.sp.State.UpdateSession(func(expanded *domain.Session) {
		expanded.SetFolderOpen(inkTreeID, true)
	}); err != nil {
		t.Fatal(err)
	}
	c := dialWS(t, w.srv, note)
	defer closeAndSettle(c)
	send(t, c, `{"type":"load","opId":"op-load"}`)
	if loaded := readUntil(t, c, protocol.TypeLoadContent, frameWait); loaded["name"] != "Ideas" {
		t.Errorf("an unnamed note loads as %v", loaded["name"])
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
	engine := services.NewJobEngine(nil, 1, nil)
	t.Cleanup(engine.Stop)
	ink.NewNoteNamer(w.sp.Ink, namingImages{}, namingDescriber{}, engine)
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

// countingDescriber names every note as namingDescriber does at its tier, counting the notes it
// describes.
type countingDescriber struct {
	mu    sync.Mutex
	tier  domain.Tier
	calls int
}

func (d *countingDescriber) Tier() domain.Tier {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tier
}

func (d *countingDescriber) DescribeNote(uuid string, pages []domain.Address) (domain.NoteMetadata, error) {
	d.mu.Lock()
	d.calls++
	d.mu.Unlock()
	return namingDescriber{}.DescribeNote(uuid, pages)
}

func (d *countingDescriber) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls
}

// A note is named on demand through its socket's ink-describe and through its describe route:
// each answers once the naming is submitted, and with why not, in words, when it cannot be named,
// submitting nothing. A container that is not a note is refused by both. Which refusal names which
// cause is the namer's.
func TestInkStream_DescribeNamesANoteOnDemandThroughItsSocketAndItsRoute(t *testing.T) {
	for _, door := range []string{"socket", "route"} {
		for _, tc := range []struct {
			name     string
			tier     domain.Tier
			document bool
			diary    bool
			// says is what the refusal says through each door, the route's status first; nil when the
			// naming is submitted.
			says map[string]string
		}{
			{"no AI", domain.TierDumb, false, false, map[string]string{"socket": "No AI is configured", "route": "409 No AI is configured"}},
			{"named", domain.TierSmart, false, false, nil},
			{"a diary", domain.TierSmart, false, true, map[string]string{"socket": "diary", "route": "409 A diary"}},
			{"not a note", domain.TierSmart, true, false, map[string]string{"socket": "not a notebook", "route": "404 "}},
		} {
			t.Run(door+"/"+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var extra []link.Record
					if tc.diary {
						extra = append(extra, link.Record{Op: link.OpNoteProperty, Key: "type", Values: []string{"diary"}})
					}
					extra = append(extra, inkStrokeAdd(inkPage1, inkStroke(1)))
					records := inkLog(extra...)
					rig := newInkStreamRig(t, records)
					rig.session(records)
					uuid := rig.container()
					if tc.document {
						uuid = rig.newDocument()
					}
					describer := &countingDescriber{tier: tc.tier}
					engine := services.NewJobEngine(nil, 1, nil)
					t.Cleanup(engine.Stop)
					namer := ink.NewNoteNamer(rig.sp.Ink, namingImages{}, describer, engine)
					rig.sp.InkNamer = namer

					refusal := ""
					if door == "socket" {
						var got []interface{}
						rig.stream.describe(namer, uuid, protocol.InkDescribeFrame{Type: protocol.TypeInkDescribe, OpID: "op-describe"},
							func(frame interface{}) { got = append(got, frame) })
						synctest.Wait()
						answer, _ := got[0].(protocol.InkDescribeResultFrame)
						if len(got) != 1 || answer.OpID != "op-describe" {
							t.Errorf("answered %v", got)
						}
						refusal = answer.Error
					} else if status, body := newInkRoutes(t, rig.sp).serve(http.MethodPost, "/api/ink/notes/"+uuid+"/describe"); status != http.StatusNoContent {
						refusal = fmt.Sprintf("%d %s", status, strings.TrimSpace(body))
					}
					synctest.Wait()

					if says := tc.says[door]; says != "" {
						if door == "route" && !strings.HasPrefix(refusal, says) || door == "socket" && !strings.Contains(refusal, says) {
							t.Errorf("refused %q, want it to say %q", refusal, says)
						}
						if got := describer.count(); got != 0 {
							t.Errorf("described %d times", got)
						}
						return
					}
					if refusal != "" {
						t.Fatalf("refused: %s", refusal)
					}
					if got := describer.count(); got != 1 {
						t.Errorf("described %d times, want once", got)
					}
					if notes := rig.sp.Ink.Status().Notes; len(notes) != 1 || notes[0].Name != "Kitchen extension planning" {
						t.Errorf("notes %+v, want the note named", notes)
					}
				})
			})
		}
	}
}

// heldImages answers as namingImages does once release is closed.
type heldImages struct{ release chan struct{} }

func (h heldImages) Image(ctx context.Context, uuid string, page int) (ink.PageImage, error) {
	<-h.release
	return namingImages{}.Image(ctx, uuid, page)
}

// An ink-describe returns at once: the asking is one job in the AI pool, labelled as the note's
// naming, and its one answer is made when that job ends.
func TestInkStream_DescribeAnswersWhenItsJobEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		rig := newInkStreamRig(t, records)
		rig.session(records)
		tracker := services.NewJobTracker()
		engine := services.NewJobEngine(nil, 1, tracker)
		t.Cleanup(engine.Stop)
		images := heldImages{release: make(chan struct{})}
		namer := ink.NewNoteNamer(rig.sp.Ink, images, &countingDescriber{tier: domain.TierSmart}, engine)

		var got []interface{}
		rig.stream.describe(namer, rig.container(), protocol.InkDescribeFrame{Type: protocol.TypeInkDescribe, OpID: "op-describe"},
			func(frame interface{}) { got = append(got, frame) })
		synctest.Wait()
		if active := tracker.Active(); len(got) != 0 || len(active) != 1 || active[0].Category != ink.SyncJobCategory || active[0].Label != "Naming Ideas" {
			t.Errorf("while the asking runs: answered %v, jobs active %+v; want no answer and one ink job naming Ideas", got, active)
		}
		close(images.release)
		synctest.Wait()
		if want := protocol.NewInkDescribeResultFrame("op-describe"); len(got) != 1 || got[0] != want {
			t.Errorf("once the asking ended: answered %v, want %+v", got, want)
		}
	})
}

// POST /api/ink/notes/{uuid}/resync syncs a note again while its tablet is connected and lists it,
// and otherwise answers why not: no tablet 409, a container that is no Digital Note 404, ink
// unavailable 503.
func TestInkResync_SyncsANoteAgainOrSaysWhyNot(t *testing.T) {
	t.Run("ink unavailable", func(t *testing.T) {
		sp := newTestProvider(t, newTestFileStore(t), 0)
		status, body := newInkRoutes(t, sp).serve(http.MethodPost, "/api/ink/notes/"+ident.New()+"/resync")
		if status != http.StatusServiceUnavailable || strings.TrimSpace(body) == "" {
			t.Fatalf("answered %d %q, want %d", status, body, http.StatusServiceUnavailable)
		}
	})
	for _, c := range []struct {
		name      string
		note      bool
		connected bool
		status    int
	}{
		{"no tablet", true, false, http.StatusConflict},
		{"no such notebook", false, true, http.StatusNotFound},
		{"resynced", true, true, http.StatusNoContent},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
				rig := newInkStreamRig(t, records)
				rig.session(records)
				uuid := ident.New()
				if c.note {
					uuid = rig.container()
				}
				if c.connected {
					rig.start()
					rig.settled("connected", func(st ink.Status) bool { return st.Link.Phase == ink.LinkConnected })
				}
				status, body := newInkRoutes(t, rig.sp).serve(http.MethodPost, "/api/ink/notes/"+uuid+"/resync")
				if status != c.status || (status != http.StatusNoContent && strings.TrimSpace(body) == "") {
					t.Fatalf("answered %d %q, want %d", status, body, c.status)
				}
				if status == http.StatusNoContent {
					rig.settled("synced again", func(st ink.Status) bool {
						return len(st.Notes) == 1 && st.Notes[0].Seq == uint32(len(records))
					})
				}
			})
		})
	}
}

// GET /api/ink/live/note answers the note the Live view mirrors.
func TestInkLiveNote_AnswersTheNoteTheLiveViewMirrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		rig := newInkStreamRig(t, records)
		rig.session(records)
		uuid := rig.container()
		rig.companion.Live = true
		rig.start()
		rig.settled("mirrored", func(ink.Status) bool { mirrored, _ := rig.sp.Ink.LiveView().Mirrors(); return mirrored == uuid })
		if status, body := newInkRoutes(t, rig.sp).serve(http.MethodGet, "/api/ink/live/note"); status != http.StatusOK || body != `{"note":"`+uuid+`"}`+"\n" {
			t.Errorf("the Live view's note is answered %d %s", status, body)
		}
	})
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
				{ID: note, Kind: string(ink.KindDigitalNote), DisplayName: "Ideas"}, {ID: view, Kind: string(ink.KindLive), DisplayName: "Live"},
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
		button := `hx-post="/api/ink/notes/` + note + `/describe"
      hx-target="this"
      hx-swap="none"`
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

		if _, err := rig.sp.Notebooks.Describe(note, domain.NoteMetadata{Title: "Kitchen extension planning", Summary: "Plans.",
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

		// A diary chunk's Meta tab offers no "Refresh name and summary".
		diaryFacts := domain.NotebookFacts{Title: "November", Properties: map[string][]string{"type": {"diary"}, "period": {"2026-11"}}}
		diary, err := rig.sp.Notebooks.Create(func(string) map[string]string { return diaryFacts.Meta() })
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rig.sp.State.UpdateSession(func(s *domain.Session) {
			s.Tabs = append(s.Tabs, domain.Tab{ID: diary.UUID(), Kind: string(ink.KindDigitalNote), DisplayName: "November"})
		}); err != nil {
			t.Fatal(err)
		}
		diaryPanel := panel(diary.UUID(), "meta")
		if !strings.Contains(diaryPanel, row("Name", "November")) {
			t.Errorf("a diary chunk's panel lacks its name:\n%s", diaryPanel)
		}
		for _, absent := range []string{"Refresh name and summary", "data-meta-name-now", "/describe"} {
			if strings.Contains(diaryPanel, absent) {
				t.Errorf("a diary chunk's panel offers %q:\n%s", absent, diaryPanel)
			}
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
		rig.settled("caught up", func(st ink.Status) bool {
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
	h   *WsHandler
	// doc is the uuid of the harness's buffer: a container that holds no note.
	doc string
}

// newInkWire is the wire over a store into which a session has synced records, each of prepare
// having then run on the rig that synced them, inside its bubble.
func newInkWire(t *testing.T, records []link.Record, prepare ...func(*inkStreamRig)) *inkWire {
	t.Helper()
	return newInkWireOver(t, newTestFileStore(t), records, prepare...)
}

// newInkWireOver is newInkWire over the store st.
func newInkWireOver(t *testing.T, st store.Store, records []link.Record, prepare ...func(*inkStreamRig)) *inkWire {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		rig := newInkStreamRigOver(t, records, st, "companion")
		rig.session(records)
		for _, p := range prepare {
			p(rig)
		}
	})
	srv, sp, h, doc := newWsTestServerOver(t, 0, nil, st, testSpellService())
	return &inkWire{inkSieve: newInkSieve(t, sp, records, "companion"), srv: srv, h: h, doc: doc}
}

// askPage sends an ink-page on c and returns its answer.
func (w *inkWire) askPage(c *websocket.Conn, pageID string) map[string]interface{} {
	w.t.Helper()
	send(w.t, c, `{"type":"ink-page","opId":"op-page","pageId":"`+pageID+`"}`)
	return readUntil(w.t, c, protocol.TypeInkPageContent, frameWait)
}

// Each frame the ink stream pushes reaches, encoded, the socket of the note it concerns: while the
// socket holds the note's page, a session's live page, live records, strokes added and removed, and
// its log restarted.
func TestWS_Ink_APushReachesTheSocketOfItsNote(t *testing.T) {
	p1 := inkPage1.String()
	for _, c := range []struct {
		frame string
		// tablet sets what the next session serves.
		tablet func(*link.ScriptedCompanion)
		want   func(w *inkWire) map[string]interface{}
	}{
		{protocol.TypeInkLivePage, func(c *link.ScriptedCompanion) { c.Live = true },
			func(w *inkWire) map[string]interface{} {
				return map[string]interface{}{"live": true, "pageId": p1, "view": w.view()}
			}},
		{protocol.TypeInkLive, func(c *link.ScriptedCompanion) { c.Live, c.Ink = true, liveBegin(7, 0.5, 0.25) },
			func(*inkWire) map[string]interface{} {
				return map[string]interface{}{"records": []interface{}{map[string]interface{}{"record": protocol.InkLiveBegin, "stroke": float64(7),
					"tool": "pen", "widthClass": float64(2), "x": 0.5, "y": 0.25, "pressure": float64(0), "tMillis": float64(0)}}}
			}},
		{protocol.TypeInkStrokeAdded, func(c *link.ScriptedCompanion) {
			c.SetRecords(inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(2))))
		}, func(*inkWire) map[string]interface{} {
			return map[string]interface{}{"pageId": p1, "seq": float64(4), "stroke": map[string]interface{}{"id": inkStroke(2).String()}}
		}},
		{protocol.TypeInkStrokeRemoved, func(c *link.ScriptedCompanion) {
			c.SetRecords(inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), link.Record{Op: link.OpStrokeRemove, Page: inkPage1, Stroke: inkStroke(1)}))
		}, func(*inkWire) map[string]interface{} {
			return map[string]interface{}{"pageId": p1, "seq": float64(4), "strokeId": inkStroke(1).String()}
		}},
		{protocol.TypeInkLogRestarted, func(c *link.ScriptedCompanion) {
			c.SetRecords(inkLog(inkStrokeAdd(inkPage1, inkStroke(1)), inkStrokeAdd(inkPage1, inkStroke(2))))
			c.CorruptHead = true
		}, func(*inkWire) map[string]interface{} { return map[string]interface{}{} }},
	} {
		t.Run(c.frame, func(t *testing.T) {
			w := newInkWire(t, inkLog(inkStrokeAdd(inkPage1, inkStroke(1))))
			sock := dialWS(t, w.srv, w.container())
			defer closeAndSettle(sock)
			w.askPage(sock, p1)
			c.tablet(w.companion)
			w.start()
			got := readUntil(t, sock, c.frame, frameWait)
			for field, want := range c.want(w) {
				if !jsonHolds(got[field], want) {
					t.Errorf("%s: %s is %v, want %v", c.frame, field, got[field], want)
				}
			}
		})
	}
}

// jsonHolds reports whether got, decoded JSON, holds every field want names with the value it
// gives, recursively, and every element of a list want gives.
func jsonHolds(got, want interface{}) bool {
	switch want := want.(type) {
	case map[string]interface{}:
		obj, ok := got.(map[string]interface{})
		if !ok {
			return false
		}
		for k, v := range want {
			if !jsonHolds(obj[k], v) {
				return false
			}
		}
		return true
	case []interface{}:
		list, ok := got.([]interface{})
		if !ok || len(list) != len(want) {
			return false
		}
		for i := range want {
			if !jsonHolds(list[i], want[i]) {
				return false
			}
		}
		return true
	}
	return got == want
}

// Each ink request sent on a note's socket reaches the ink stream for that note and is answered,
// by opId, on that socket: a page, which the socket then holds until it closes, a page after a
// drawing kept of it, a page looked at, an open-on-tablet with no tablet connected, and a describe
// with no AI.
func TestWS_Ink_ARequestIsAnsweredOnTheSocketOfItsNote(t *testing.T) {
	p1 := inkPage1.String()
	t.Run(protocol.TypeInkPage, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		w := newInkWire(t, records)
		uuid := w.container()
		sock := dialWS(t, w.srv, uuid)
		got := w.askPage(sock, p1)
		held := w.h.inkStream().notes.HeldBy(uuid, uuid)
		closeAndSettle(sock)
		if released := !w.h.inkStream().notes.Holds(uuid); !held || !released {
			t.Errorf("the socket held the note %t while open, released it %t once closed", held, released)
		}
		raw, _ := json.Marshal(got["page"])
		var page protocol.InkPageExport
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		if key, _ := got["key"].(string); got["opId"] != "op-page" || got["pageId"] != p1 || got["seq"] != float64(len(records)) || key == "" ||
			page.Note.Title != "Ideas" || len(page.Strokes) != 1 || page.Strokes[0].ID != inkStroke(1).String() {
			t.Errorf("answered %v", got)
		}
	})
	t.Run(protocol.TypeInkKeepDrawing, func(t *testing.T) {
		w := newInkWire(t, inkLog(inkStrokeAdd(inkPage1, inkStroke(1))))
		sock := dialWS(t, w.srv, w.container())
		defer closeAndSettle(sock)
		ask := `{"type":"ink-page","opId":"op-page","pageId":"` + p1 + `","renderer":"2"}`
		send(t, sock, ask)
		key, _ := readUntil(t, sock, protocol.TypeInkPageContent, frameWait)["key"].(string)
		svg := `<svg xmlns="http://www.w3.org/2000/svg" data-ink-key="` + key + `" data-ink-renderer="2"><g/></svg>`
		frame, _ := json.Marshal(map[string]string{"type": protocol.TypeInkKeepDrawing, "pageId": p1, "key": key, "drawing": svg})
		send(t, sock, string(frame))
		send(t, sock, ask)
		if got := readUntil(t, sock, protocol.TypeInkPageContent, frameWait); got["drawing"] != svg {
			t.Errorf("after the drawing was kept, answered %v", got)
		}
	})
	t.Run(protocol.TypeInkPageViewed, func(t *testing.T) {
		records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
		w := newInkWire(t, records, func(rig *inkStreamRig) {
			rig.transcribed(rig.container(), &cannedTranscriber{})
			rig.writtenOn(rig.container(), records)
		})
		transcriber := &cannedTranscriber{}
		w.transcribeWith(transcriber)
		sock := dialWS(t, w.srv, w.container())
		defer closeAndSettle(sock)
		send(t, sock, `{"type":"ink-page-viewed","pageId":"`+p1+`"}`)
		pingBarrier(t, sock)
		w.sp.Editor.WaitForJobs()
		if got := transcriber.count(); got != 1 {
			t.Errorf("the page looked at was transcribed %d times, want once", got)
		}
	})
	t.Run(protocol.TypeInkOpenOnTablet, func(t *testing.T) {
		w := newInkWire(t, inkLog(inkStrokeAdd(inkPage1, inkStroke(1))))
		w.sp.Engine = services.NewJobEngine(nil, 1, nil)
		t.Cleanup(w.sp.Engine.Stop)
		sock := dialWS(t, w.srv, w.container())
		defer closeAndSettle(sock)
		send(t, sock, `{"type":"ink-open-on-tablet","opId":"op-open","pageId":"`+p1+`"}`)
		if got := readUntil(t, sock, protocol.TypeInkOpenOnTabletResult, frameWait); got["opId"] != "op-open" || got["outcome"] != protocol.InkOpenNoTablet {
			t.Errorf("answered %v", got)
		}
	})
	t.Run(protocol.TypeInkDescribe, func(t *testing.T) {
		w := newInkWire(t, inkLog(inkStrokeAdd(inkPage1, inkStroke(1))))
		engine := services.NewJobEngine(nil, 1, nil)
		t.Cleanup(engine.Stop)
		w.sp.InkNamer = ink.NewNoteNamer(w.sp.Ink, namingImages{}, &countingDescriber{tier: domain.TierDumb}, engine)
		sock := dialWS(t, w.srv, w.container())
		defer closeAndSettle(sock)
		send(t, sock, `{"type":"ink-describe","opId":"op-describe"}`)
		if got := readUntil(t, sock, protocol.TypeInkDescribeResult, frameWait); got["opId"] != "op-describe" ||
			!strings.Contains(fmt.Sprint(got["error"]), "No AI is configured") {
			t.Errorf("answered %v", got)
		}
	})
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
// it, its channel's open and load, switching to another tab and back, its meta panel by uuid and
// as the active tab, the tab strip's status refresh, the dwell ping, the Ink and Library sidebars
// and the view's own refresh each decide by what the tab or node is first.
func TestWS_Ink_NoPathOfALiveTabAsksTheStoreForIt(t *testing.T) {
	guard := &uuidGuardStore{Store: newTestFileStore(t)}
	records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
	w := newInkWireOver(t, guard, records)
	note, view := w.container(), w.view()
	guard.guard(view)
	own := dialWS(t, w.srv, note)
	w.companion.Live = true
	w.start()
	if live := readUntil(t, own, protocol.TypeInkLivePage, frameWait); live["view"] != view {
		t.Fatalf("the note's socket was told %v", live)
	}
	closeAndSettle(own)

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
	open := func(uuid string) {
		t.Helper()
		if status, body := do(t, http.MethodPost, views.URL+"/api/container/open/"+uuid, "", ""); status != http.StatusOK {
			t.Fatalf("open %s: %d %s", uuid, status, body)
		}
	}

	for i := 0; i < 3; i++ {
		open(view)
		c := dialWS(t, w.srv, view)
		send(t, c, `{"type":"load","opId":"op-load"}`)
		if loaded := readUntil(t, c, protocol.TypeLoadContent, frameWait); loaded["kind"] != string(ink.KindLive) {
			t.Fatalf("the Live view loads %v", loaded)
		}
		w.askPage(c, inkPage1.String())
		send(t, c, `{"type":"focus"}`)
		get("/ui/views/meta?uuid=" + view)
		get("/ui/views/meta")
		get("/ui/views/tabs")
		get("/ui/views/sidebar/ink")
		get("/ui/views/sidebar")
		if err := w.sp.Editor.Refresh(view); err != nil {
			t.Fatal(err)
		}
		closeAndSettle(c)
		open(note)
	}
	if asked := guard.calls(); len(asked) != 0 {
		t.Errorf("the store was asked for the Live view's uuid by %v", asked)
	}
}

// A page's transcript is copied by the note's own socket: New document (ink-transcript-document)
// answers a document of its own, named for the note and the page, holding the transcript's blocks,
// and leaves the note's transcript as it was. A channel holding no note is refused.
func TestWS_InkTranscript_IsCopiedIntoADocumentOfItsOwn(t *testing.T) {
	records := inkLog(inkStrokeAdd(inkPage1, inkStroke(1)))
	w := newInkWire(t, records, func(rig *inkStreamRig) { rig.transcribed(rig.container(), &cannedTranscriber{}) })
	note := w.container()
	transcriber := &cannedTranscriber{}
	w.transcribeWith(transcriber)

	c := dialWS(t, w.srv, note)
	send(t, c, `{"type":"ink-transcript-document","opId":"op-doc","pageId":"`+inkPage1.String()+`"}`)
	made := readUntil(t, c, protocol.TypeInkTranscriptDocumentResult, frameWait)
	uuid, _ := made["uuid"].(string)
	if made["opId"] != "op-doc" || made["error"] != nil || uuid == "" || uuid == note {
		t.Fatalf("new document: %v", made)
	}
	closeAndSettle(c)
	doc, err := w.sp.Documents.LoadByUUID(uuid)
	if err != nil || doc.Meta().DisplayName() != "Ideas — page 1" {
		t.Fatalf("the new document: %v, %v", doc, err)
	}
	d := dialWS(t, w.srv, uuid)
	send(t, d, `{"type":"load","opId":"op-load"}`)
	loaded := readUntil(t, d, protocol.TypeLoadContent, frameWait)
	blocks, _ := loaded["blocks"].([]interface{})
	if loaded["name"] != "Ideas — page 1" || len(blocks) != 2 ||
		blocks[0].(map[string]interface{})["attrs"].(map[string]interface{})["content"] != "# Kitchen\n\nTiles [?] by Friday." {
		t.Errorf("the new document loads as %v", loaded)
	}
	closeAndSettle(d)
	if got := w.pageStatus(note, inkPage1); got != block.BlockStatusComplete || transcriber.count() != 0 {
		t.Errorf("the note's transcript after New document: %q, %d transcripts", got, transcriber.count())
	}

	o := dialWS(t, w.srv, w.doc)
	send(t, o, `{"type":"ink-transcript-document","opId":"op-o","pageId":"`+inkPage1.String()+`"}`)
	if got := readUntil(t, o, protocol.TypeInkTranscriptDocumentResult, frameWait); got["error"] == nil || got["uuid"] != nil {
		t.Errorf("a document answered %v", got)
	}
	closeAndSettle(o)
}

// A notebook opens as its pages in its order, any number of them, none included: the load answer names the
// notebook's own kind and carries its .meta, its facts among it; each page names its origin in the
// notebook and its own log, which the session kept.
func TestWS_Load_ANotebookOpensAsItsPages(t *testing.T) {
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
			c := dialWS(t, w.srv, w.container())
			send(t, c, `{"type":"load","opId":"op-load"}`)
			reply := readUntil(t, c, "load-content", frameWait)
			closeAndSettle(c)
			var pages []string
			blocks, _ := reply["blocks"].([]interface{})
			for _, b := range blocks {
				blk := b.(map[string]interface{})
				if blk["kind"] != ink.KindInkPage {
					t.Errorf("a block of kind %v", blk["kind"])
				}
				pages = append(pages, fmt.Sprint(blk["id"]))
				attrs, _ := blk["attrs"].(map[string]interface{})
				log := "strokes-" + fmt.Sprint(blk["id"]) + ".jsonl"
				if attrs[ink.AttrPageOrigin] != domain.NewLeafAddress(w.container(), fmt.Sprint(blk["id"])).String() ||
					attrs[ink.AttrPageStrokes] != domain.NewLeafAddress(w.container(), log).String() {
					t.Errorf("page %v names origin %v and log %v", blk["id"], attrs[ink.AttrPageOrigin], attrs[ink.AttrPageStrokes])
				}
				if nb, err := w.sp.Notebooks.Load(w.container()); err != nil {
					t.Fatal(err)
				} else if _, err := w.sp.Notebooks.LoadAsset(nb, log); err != nil {
					t.Errorf("page %v has no log: %v", blk["id"], err)
				}
			}
			meta, _ := reply["meta"].(map[string]interface{})
			if reply["kind"] != string(ink.KindDigitalNote) || reply["uuid"] != w.container() || !slices.Equal(pages, tc.pages) ||
				meta["note_title"] != "Ideas" || meta["note_pages"] != fmt.Sprint(len(tc.pages)) {
				t.Errorf("load answered kind %v, pages %v, meta %v", reply["kind"], pages, meta)
			}
		})
	}
}
