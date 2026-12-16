package notebook

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"sieve/logger"
	"sieve/sieve/ink/link"
)

// InkChange is what one InkEvent tells.
type InkChange string

const (
	// InkStrokeAdded is Stroke added to page PageID by the record at Seq.
	InkStrokeAdded InkChange = "stroke-added"
	// InkStrokeRemoved is the stroke StrokeID removed from page PageID by the
	// record at Seq.
	InkStrokeRemoved InkChange = "stroke-removed"
	// InkLive is Records, the tablet's pen as it writes, in page units.
	InkLive InkChange = "live"
	// InkLivePage is page PageID being the page written on now when Live, and
	// no page of the notebook being live otherwise. View is the Live view's uuid.
	InkLivePage InkChange = "live-page"
	// InkLogRestarted is the notebook's log started again from an earlier
	// record: a view drops what it holds and asks for its page again.
	InkLogRestarted InkChange = "log-restarted"
)

// InkEvent is one change to the ink a view of a notebook, or of the Live view,
// shows. UUID is the notebook, or the Live view, the change is for; a view
// takes the stroke changes above the Seq of the page it was answered and drops
// the rest.
type InkEvent struct {
	UUID   string    `json:"uuid"`
	Change InkChange `json:"change"`
	PageID string    `json:"pageId,omitempty"`
	Seq    uint32    `json:"seq,omitempty"`
	// Stroke is the stroke an InkStrokeAdded added.
	Stroke *ExportStroke `json:"stroke,omitempty"`
	// StrokeID is the stroke an InkStrokeRemoved removed.
	StrokeID string          `json:"strokeId,omitempty"`
	Records  []InkLiveRecord `json:"records,omitempty"`
	Live     bool            `json:"live,omitempty"`
	View     string          `json:"view,omitempty"`
}

// InkLiveRecord is one mark of the tablet's pen as it writes, in page units.
type InkLiveRecord struct {
	// Record is begin, point, end, remove or view.
	Record string `json:"record"`
	// Stroke numbers the stroke within one connection to the tablet, not its
	// id; 0 on a view.
	Stroke uint32 `json:"stroke"`
	// Tool is pen or pencil on a begin, and nil on every other record.
	Tool *string `json:"tool"`
	// WidthClass is 1, 2 or 3 on a begin, and 0 on every other record.
	WidthClass uint8 `json:"widthClass"`
	// X and Y are a begin's origin, a point's place or a view's top-left.
	X float64 `json:"x"`
	Y float64 `json:"y"`
	// Pressure is 0 to 1, on a point only.
	Pressure float64 `json:"pressure"`
	// TMillis is milliseconds since its stroke's begin, on a point only.
	TMillis uint32 `json:"tMillis"`
	TiltX   int8   `json:"tiltX"`
	TiltY   int8   `json:"tiltY"`
}

// InkEvents hears each InkEvent, for every notebook and the Live view.
type InkEvents interface {
	Ink(e InkEvent)
}

// InkPageAnswer is a page of a notebook as a view shows it, standing at Seq.
// Exactly one of Page and Drawing is set.
type InkPageAnswer struct {
	PageID string `json:"pageId"`
	Seq    uint32 `json:"seq"`
	// Key names the note's whole log as it stood at Seq: two answers share a
	// key exactly when nothing in the note changed between them.
	Key string `json:"key"`
	// Page is the page in the §4.2 export shape.
	Page json.RawMessage `json:"page,omitempty"`
	// Drawing is the page's kept drawing, an SVG document, in place of Page.
	Drawing string `json:"drawing,omitempty"`
	// After is what follows the answer, in order: the strokes committed after a
	// kept drawing, the live page while the note is live, and, for the Live
	// view, the tablet's window on it while that is known.
	After []InkEvent `json:"after"`
}

// RefusalSyncing is the PageRefused.Reason of a page of a note with no
// published log yet, which the view waits out: an InkLogRestarted follows once
// it is published.
const RefusalSyncing = "syncing"

// PageRefused refuses a page asked of a notebook. It marshals as the page
// reads a refusal's cause.
type PageRefused struct {
	// Reason is RefusalSyncing, or "" for any other refusal.
	Reason string `json:"reason"`
	PageID string `json:"pageId"`
	err    error
}

func (e *PageRefused) Error() string { return e.err.Error() }

// Unwrap is why the page was refused.
func (e *PageRefused) Unwrap() error { return e.err }

// inkStream carries one NotebookService's ink to its InkEvents, and answers
// the pages of the notes it holds open for the views asking. A view is named by
// its uuid, a notebook's or the Live view's, and holds the notes it asked pages
// of until it is released; a page asked of the Live view is answered from the
// note it mirrors. A note's events are told once for each view holding it.
//
// It is the service's Listener, so its listener methods run one at a time on
// the service's goroutine for it.
type inkStream struct {
	svc    NotebookService
	events InkEvents
	// notes are held by view.
	notes    *OpenNotes
	drawings *PageDrawings
	// view is the Live view's uuid.
	view string

	// pen and live are the listener's own, touched only by its methods.
	pen LivePen
	// live is the container the service last named live, "" when none.
	live string

	// mirrorMu guards mirrored, the container whose note the Live view holds; ""
	// when it holds none.
	mirrorMu sync.Mutex
	mirrored string

	// window is the tablet's window on the live page, told to the Live view.
	window tabletWindow
}

var _ Listener = (*inkStream)(nil)

// newInkStream is the stream of svc, telling events; nil events hears nothing.
func newInkStream(svc NotebookService, events InkEvents, notes *OpenNotes, drawings *PageDrawings, view string) *inkStream {
	return &inkStream{svc: svc, events: events, notes: notes, drawings: drawings, view: view}
}

// tell hands e to the events.
func (s *inkStream) tell(e InkEvent) {
	if s.events != nil {
		s.events.Ink(e)
	}
}

// tabletWindow is where the tablet's window lies on the live page while it is
// known: the top-left of the last VIEW, or before any VIEW the origin of the
// last BEGIN, which is the window's top-left when the pen landed. It is
// forgotten when another page, or none, becomes live. Its lock also orders the
// events that carry it, so a replay never overtakes a newer window. It is safe
// for concurrent use.
type tabletWindow struct {
	mu sync.Mutex
	// on is the live container and page the window is on; the zero LiveNote when none is live.
	on     LiveNote
	known  bool
	viewed bool
	x, y   float64
}

// follow is live becoming the live note and page: a window on another page is forgotten.
func (w *tabletWindow) follow(live LiveNote) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if live.Container != w.on.Container || live.Page != w.on.Page {
		w.on, w.known, w.viewed = live, false, false
	}
}

// hear takes the window marks tell of, then sends while still holding the lock.
func (w *tabletWindow) hear(marks []LiveMark, send func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, m := range marks {
		switch {
		case m.Type == link.LiveView:
			w.known, w.viewed, w.x, w.y = true, true, m.X, m.Y
		case m.Type == link.LiveBegin && !w.viewed:
			w.known, w.x, w.y = true, m.X, m.Y
		}
	}
	send()
}

// at is the window on page of container, as a view record for the view uuid,
// while one is known.
func (w *tabletWindow) at(uuid, container string, page link.ID) (InkEvent, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.known || w.on.Container != container || w.on.Page != page {
		return InkEvent{}, false
	}
	return InkEvent{UUID: uuid, Change: InkLive, Records: []InkLiveRecord{{Record: "view", X: w.x, Y: w.y}}}, true
}

// answerPage answers page pageID asked by view uuid: from the note of
// container uuid or, for the Live view, of the note it mirrors. The view holds
// that note open from now until it is released, refused or not; a note with no
// published log is refused as syncing. An asker that names its renderer is
// answered with the drawing that renderer kept of the page as the note stands,
// when there is one.
func (s *inkStream) answerPage(uuid, pageID, renderer string) (InkPageAnswer, error) {
	refuse := func(err error) (InkPageAnswer, error) {
		reason := ""
		if errors.Is(err, ErrSyncing) {
			reason = RefusalSyncing
		}
		return InkPageAnswer{}, &PageRefused{Reason: reason, PageID: pageID, err: err}
	}
	var page link.ID
	if pageID != "" {
		parsed, err := link.ParseID(pageID)
		if err != nil {
			return refuse(fmt.Errorf("%w: page %q: %v", ErrNoSuchPage, pageID, err))
		}
		page = parsed
	}
	container := uuid
	if uuid == s.view {
		s.mirrorMu.Lock()
		defer s.mirrorMu.Unlock()
		mirrored, present := s.svc.LiveView().Mirrors()
		if !present || mirrored == "" {
			return refuse(fmt.Errorf("%w: the Live view mirrors no note", ErrNoSuchPage))
		}
		if s.mirrored != "" && s.mirrored != mirrored {
			s.notes.Release(s.mirrored, uuid)
		}
		s.mirrored, container = mirrored, mirrored
	}
	note, err := s.notes.Open(container, uuid)
	if err != nil {
		return refuse(err)
	}
	var kept func() ([]byte, string)
	if renderer != "" {
		kept = func() ([]byte, string) { return s.drawings.Kept(container, page, renderer) }
	}
	answer := InkPageAnswer{PageID: pageID, After: []InkEvent{}}
	err = note.AnswerPage(page, kept, func(a PageAnswer) error {
		answer.Seq, answer.Key = a.Seq, a.Key
		if a.Drawing != nil {
			answer.Drawing = string(a.Drawing)
			return nil
		}
		answer.Page = a.Export
		return nil
	}, func(c StrokeChange) {
		e, err := s.strokeEvent(uuid, c)
		if err != nil {
			logger.Error("ink: exporting a stroke after a kept drawing", "container", container, "seq", c.Seq, "err", err.Error())
			return
		}
		answer.After = append(answer.After, e)
	})
	if err != nil {
		return refuse(err)
	}
	if live := s.svc.Live(); live.Container == container {
		answer.After = append(answer.After, InkEvent{UUID: uuid, Change: InkLivePage, Live: true, PageID: live.Page.String(), View: s.view})
		if uuid == s.view && live.Page == page {
			if e, ok := s.window.at(uuid, container, page); ok {
				answer.After = append(answer.After, e)
			}
		}
	}
	return answer, nil
}

// keepDrawing keeps drawing, made at key, of page pageID of the note in
// container, while the note is held open and still stands at key. The Live
// view keeps none.
func (s *inkStream) keepDrawing(container, pageID, key, drawing string) {
	page, err := link.ParseID(pageID)
	if err != nil || container == s.view {
		return
	}
	s.notes.WhileAt(container, key, page, func() {
		if err := s.drawings.Keep(container, page, key, []byte(drawing)); err != nil {
			logger.Warn("ink: a page's drawing was not kept", "container", container, "page", pageID, "err", err.Error())
		}
	})
}

// release stops view uuid holding any note open.
func (s *inkStream) release(uuid string) {
	if uuid == s.view {
		s.mirrorMu.Lock()
		s.mirrored = ""
		s.mirrorMu.Unlock()
	}
	s.notes.ReleaseAll(uuid)
}

// RecordCommitted tells the stroke change rec made, if any, to every view
// holding the container's note open.
func (s *inkStream) RecordCommitted(container string, _ link.ID, rec link.Record) {
	s.notes.Commit(container, rec, func(holders []string, c StrokeChange) {
		for _, view := range holders {
			e, err := s.strokeEvent(view, c)
			if err != nil {
				logger.Error("ink: exporting a committed stroke", "container", container, "seq", c.Seq, "err", err.Error())
				return
			}
			s.tell(e)
		}
	})
}

// strokeEvent is c as an event for view uuid.
func (s *inkStream) strokeEvent(uuid string, c StrokeChange) (InkEvent, error) {
	if c.Added == nil {
		return InkEvent{UUID: uuid, Change: InkStrokeRemoved, PageID: c.Page.String(), Seq: c.Seq, StrokeID: c.Removed.String()}, nil
	}
	stroke, err := c.ExportStroke()
	if err != nil {
		return InkEvent{}, err
	}
	return InkEvent{UUID: uuid, Change: InkStrokeAdded, PageID: c.Page.String(), Seq: c.Seq, Stroke: &stroke}, nil
}

// LiveInk tells records, as marks in page units, to the live container and the
// Live view, and keeps the tablet's window they tell of.
func (s *inkStream) LiveInk(records []link.LiveRecord) {
	marks := s.pen.Marks(records)
	if s.live == "" || len(marks) == 0 {
		return
	}
	wire := make([]InkLiveRecord, len(marks))
	for i, m := range marks {
		wire[i] = InkLiveRecord{Record: s.recordWord(m.Type), Stroke: m.Stroke, X: m.X, Y: m.Y,
			Pressure: m.Pressure, TMillis: m.TMillis, TiltX: m.TiltX, TiltY: m.TiltY}
		if m.Type == link.LiveBegin {
			tool := m.Tool.String()
			wire[i].Tool, wire[i].WidthClass = &tool, m.WidthClass
		}
	}
	s.window.hear(marks, func() {
		s.tell(InkEvent{UUID: s.live, Change: InkLive, Records: wire})
		s.tell(InkEvent{UUID: s.view, Change: InkLive, Records: wire})
	})
}

// LiveChanged tells the container that stops being live that it has, the live
// one which page, and the Live view both; a Live view that held another note
// stops holding it.
func (s *inkStream) LiveChanged(live LiveNote) {
	was := s.live
	s.live = live.Container
	s.window.follow(live)
	page := ""
	if live.Container != "" {
		page = live.Page.String()
	}
	if was != "" && was != live.Container {
		s.tell(InkEvent{UUID: was, Change: InkLivePage})
	}
	if live.Container != "" {
		s.tell(InkEvent{UUID: live.Container, Change: InkLivePage, Live: true, PageID: page, View: s.view})
	}
	s.mirrorMu.Lock()
	if live.Container != "" && s.mirrored != "" && s.mirrored != live.Container {
		s.notes.Release(s.mirrored, s.view)
		s.mirrored = ""
	}
	s.mirrorMu.Unlock()
	viewed := InkEvent{UUID: s.view, Change: InkLivePage}
	if page != "" {
		viewed.Live, viewed.PageID, viewed.View = true, page, s.view
	}
	s.tell(viewed)
}

// LogRestarted starts the container's open note again from its restarted log
// and tells every view holding it so, before any stroke change of the new log.
func (s *inkStream) LogRestarted(container string, _ link.ID) {
	s.notes.Restart(container, func(holders []string) {
		for _, view := range holders {
			s.tell(InkEvent{UUID: view, Change: InkLogRestarted})
		}
	})
}

// recordWord is a live mark's type as an InkLiveRecord names it.
func (s *inkStream) recordWord(t link.LiveType) string {
	switch t {
	case link.LiveBegin:
		return "begin"
	case link.LivePoint:
		return "point"
	case link.LiveEnd:
		return "end"
	case link.LiveRemove:
		return "remove"
	default:
		return "view"
	}
}
