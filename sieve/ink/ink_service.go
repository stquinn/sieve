package ink

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
	"sieve/sieve/ink/radio"
	"sieve/sieve/services"
)

// Invalidator is told what changed that the views of ink show and no notebook's write says: a
// write to a notebook is told by NotebookService.
type Invalidator interface {
	// InkChanged is what Settings → Ink or the sidebar's Notebooks and Diary items show having
	// changed apart from a notebook's write: the link, the last session's numbers, what a tablet
	// offers, a sync's progress or the Live view.
	InkChanged()
	// ContainerDeleted is container uuid, of kind, no longer existing: the Live view, ended.
	ContainerDeleted(uuid string, kind domain.ContainerKind)
	// SessionChanged is the session's tabs having changed.
	SessionChanged()
}

// LinkPhase is where the link to a companion stands.
type LinkPhase string

const (
	LinkOff       LinkPhase = "off"
	LinkLooking   LinkPhase = "looking"
	LinkConnected LinkPhase = "connected"
)

// The problems a session can end on that the user must act on.
const (
	ProblemKeyRejected  = "key rejected — re-enter the key on the Boox"
	ProblemCompanionKey = "the companion could not prove the key"
)

// ErrNoSuchPage is an export of a container that is not a held Digital Note, or of a page it
// does not have.
var ErrNoSuchPage = errors.New("ink: no such note page")

// ErrNoSuchNote is a request about a container that is not a held Digital Note from a companion.
var ErrNoSuchNote = errors.New("ink: no such note")

// openAnswerWait is how long OpenOnTablet waits for the tablet's answer.
const openAnswerWait = 5 * time.Second

// OpenOutcome is what came of asking the tablet to open a note.
type OpenOutcome string

const (
	// OpenOpened is the tablet showing the note, live.
	OpenOpened OpenOutcome = "opened"
	// OpenNoTablet is no tablet connected.
	OpenNoTablet OpenOutcome = "no-tablet"
	// OpenOtherTablet is a tablet connected that is not the one the note came from.
	OpenOtherTablet OpenOutcome = "other-tablet"
	// OpenRefused is the tablet refusing, for OpenResult.Reason.
	OpenRefused OpenOutcome = "refused"
	// OpenNoAnswer is the tablet not answering in time.
	OpenNoAnswer OpenOutcome = "no-answer"
)

// OpenResult is what came of asking the tablet to open a note: the outcome and, when the tablet
// refused, its REFUSE reason (link.RefuseNotForeground, link.RefuseNotOffered or another).
type OpenResult struct {
	Outcome OpenOutcome
	Reason  string
}

// LinkState is the link as the user sees it.
type LinkState struct {
	Phase LinkPhase
	// Companion is the identity of the companion connected to, "" unless Phase is LinkConnected.
	Companion string
	// Problem is the failure the last session ended on, kept until a session next connects; ""
	// when there is none.
	Problem string
}

// LiveNote is the note and page a companion shows as being written. The zero LiveNote is none.
type LiveNote struct {
	// Container is the uuid of the container holding the note, "" when none holds it yet.
	Container string
	Note      link.ID
	Page      link.ID
}

// Listener hears what the service sees. Each listener is called on a goroutine of its own, one
// call at a time, in the order the events happened; the service never waits for a listener and
// holds none of its locks during a call. A slow listener therefore only falls behind, and its
// backlog is held in memory until it catches up, so a listener must return promptly. A listener
// may call any method of the service. Records and slices it is given are shared: it must not
// modify them.
type Listener interface {
	// LinkChanged is the link entering state.
	LinkChanged(state LinkState)
	// RecordCommitted is rec appended to the replica of the companion's note, held in container.
	RecordCommitted(container string, note link.ID, rec link.Record)
	// LiveInk is the live records of one INK frame.
	LiveInk(records []link.LiveRecord)
	// LiveChanged is the companion showing another note or page as live, or none.
	LiveChanged(live LiveNote)
	// LogRestarted is the replica of note, held in container, rewound, or its first log
	// published: the container's log starts again from an earlier record, and every record
	// RecordCommitted reports for it from now on follows the log as it now stands.
	LogRestarted(container string, note link.ID)
}

// SessionNumbers are one session's measurements. The catch-up runs from the first note the
// session opens to bring it up to its head to the last such note done.
type SessionNumbers struct {
	// Companion is the companion's identity.
	Companion string
	// Connect is the time from the companion being seen to the stream being open.
	Connect time.Duration
	// Records is how many records the catch-up committed.
	Records int
	// Bytes is how many bytes the link received during the catch-up.
	Bytes int64
	// CatchUp is how long the catch-up took; zero when there was nothing to catch up.
	CatchUp time.Duration
}

// KBps is the catch-up's throughput in kilobytes a second, 0 when there was no catch-up.
func (n SessionNumbers) KBps() float64 {
	if n.CatchUp <= 0 {
		return 0
	}
	return float64(n.Bytes) / 1000 / n.CatchUp.Seconds()
}

// Companion is a companion this Sieve holds notes from.
type Companion struct {
	Identity string
	// Device is the name of the device its newest note was written on.
	Device string
	Notes  int
}

// SyncedNote is a Digital Note this Sieve holds: read from its replica while a session has it
// open, otherwise from its notebook's .meta.
type SyncedNote struct {
	UUID string
	// Name is what the note is called (domain.NotebookMeta.Name); Title is the title the tablet wrote.
	Name      string
	Title     string
	Pages     int
	Seq       uint32
	Companion string
	// Device is the name of the device the note was written on.
	Device string
	// Whiteboard is a page of the note being unbounded.
	Whiteboard bool
	// Absent is the note missing from the last NOTES its companion sent in this run: deleted on
	// the tablet or no longer shared with this Sieve. False until that companion has listed.
	Absent bool
	// Deletion is whether Sieve's copy may be deleted now, and what that means.
	Deletion Deletion
	// Unreadable is the note holding records this Sieve does not understand: it stopped syncing
	// at the first of them, and a newer Sieve is needed to take the rest.
	Unreadable bool
	// NamedBy is who gives the note its name.
	NamedBy NamedBy
	// NameFixed is the note a person may not rename: a diary chunk, which its tablet names.
	NameFixed bool
	// Type is the note's type property, diary for a chunk of a diary; "" when it has none.
	Type string
	// Period is the note's period property when it is a YYYY-MM month, otherwise "".
	Period string
	// DeviceID is the id of the device the note was written on.
	DeviceID string
	// Created is the note-header's created time; zero before any header.
	Created time.Time
}

// Deletion is whether Sieve's copy of a Digital Note may be deleted now, and what that means.
type Deletion int

const (
	// DeleteRefused is the note's tablet connected and offering it, or not yet having listed what
	// it offers: a deleted copy would come straight back.
	DeleteRefused Deletion = iota
	// DeleteLast is the note's tablet connected and no longer having it: this copy is the last.
	DeleteLast
	// DeleteReturns is the note's tablet not connected: the note comes back at its next sync if
	// the tablet still has it.
	DeleteReturns
)

// MaxNameBytes is the longest name META carries to the tablet (docs/ink-contract.md §7.3).
const MaxNameBytes = 512

// ErrNameTooLong is a name given by hand longer than MaxNameBytes.
var ErrNameTooLong = fmt.Errorf("ink: a notebook's name is at most %d bytes", MaxNameBytes)

// ErrNamedByTablet is a Rename of a note its tablet names.
var ErrNamedByTablet = errors.New("ink: the notebook is named by its tablet")

// ErrStillOffered is a delete of a note whose Deletion is DeleteRefused.
var ErrStillOffered = errors.New("ink: the tablet still offers this note")

// ErrNotOffered is a Resync of a note the tablet it came from does not list on a link open now.
var ErrNotOffered = errors.New("ink: the note's tablet is not connected or does not list it")

// ErrSyncing is a page asked of a Digital Note that has no published log yet: its first records
// are still arriving from the tablet, and the note is heard as its log restarted when they are
// published.
var ErrSyncing = errors.New("ink: the note is syncing from its tablet")

// Status is everything Settings → Ink and the sidebar's Ink section show.
type Status struct {
	Enabled bool
	// Key is this Sieve's pairing key in groups of four, "" before Ink is first enabled.
	Key string
	// SieveID is the name the key gives this Sieve on the link.
	SieveID string
	// Supported is false once the radio has said this platform has no Bluetooth ink.
	Supported bool
	Link      LinkState
	// Session is the current session's numbers, otherwise the last one's; HasSession is false
	// before any session connected.
	Session    SessionNumbers
	HasSession bool
	Companions []Companion
	Notes      []SyncedNote
	Live       LiveStatus
}

// InkService makes this Sieve the central for SieveInk companions. While Ink is enabled it dials
// a companion, replicates every note past this Sieve's cursor into a notebook,
// follows the note shown live, and dials again whenever the link ends. While it is disabled the
// radio is never dialled. It is safe for concurrent use.
type InkService struct {
	settings    *services.StateService
	notebooks   *services.NotebookService
	staging     *NoteStaging
	pageLogs    *PageLogs
	jobs        *services.JobTracker
	radio       radio.Radio
	invalidator Invalidator
	throttle    time.Duration
	// after is the clock the loop waits on between sessions.
	after func(time.Duration) <-chan time.Time
	// answerWait is the clock OpenOnTablet waits on for the tablet's answer.
	answerWait func(time.Duration) <-chan time.Time
	// wake cuts the loop's wait short, to wait the base pause instead.
	wake chan struct{}

	mu          sync.Mutex
	cancel      context.CancelFunc
	done        chan struct{}
	key         link.Key
	run         *sessionRun
	state       LinkState
	unsupported bool
	// radioProblem is the problem the radio itself last reported: Bluetooth off, or Sieve not
	// allowed to use it. It is shown until a Dial fails for another reason or succeeds.
	radioProblem string
	numbers      SessionNumbers
	hasNumbers   bool
	invalidated  time.Time
	// live is the note a session's companion shows as being written now; the zero LiveNote when none.
	live LiveNote
	// view is the Live view, which follows live.
	view   *LiveView
	feeds  []*listenerFeed
	redial redialPause
	// lastFailure is the error the last session ended on before connecting, "" after one connects.
	lastFailure string
	// namer names the notes while the service runs; nil when nothing names them.
	namer *NoteNamer
	// offered is, by companion identity, the notes its last NOTES listed in this run.
	offered map[string]map[link.ID]bool
	// unreadable are the notebooks whose note a session parked, until a later session brings
	// that note to its DONE.
	unreadable map[string]bool
	// sending is held while a note's description is sent to the tablet and recorded as sent.
	sending sync.Mutex
}

// NewInkService is the service over this machine's settings and session, the notebooks and r,
// staging its catch-ups in staging, keeping its notebooks' page logs in pageLogs and showing each
// sync as a job on jobs, which may be nil. inv, which may be nil, hears every change the views of
// ink show. It does nothing until Start.
func NewInkService(settings *services.StateService, notebooks *services.NotebookService, staging *NoteStaging, pageLogs *PageLogs, jobs *services.JobTracker, r radio.Radio, inv Invalidator) *InkService {
	s := &InkService{
		settings: settings, notebooks: notebooks, staging: staging, pageLogs: pageLogs, jobs: jobs, radio: r, invalidator: inv,
		throttle: time.Second, after: time.After, answerWait: time.After, wake: make(chan struct{}, 1), state: LinkState{Phase: LinkOff},
		redial: redialPause{base: time.Second, max: 30 * time.Second}, unreadable: map[string]bool{},
	}
	s.view = newLiveView(s)
	return s
}

// LiveView is the service's Live view.
func (s *InkService) LiveView() *LiveView { return s.view }

// attachNamer makes namer the namer that runs while the service runs, and hears its events.
func (s *InkService) attachNamer(namer *NoteNamer) {
	s.Subscribe(namer)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.namer = namer
	if s.cancel != nil {
		namer.start()
	}
}

// beingWritten is NoteNamer.beingWritten of the note in uuid; false while nothing names the notes.
func (s *InkService) beingWritten(uuid string) (since uint32, writing bool) {
	s.mu.Lock()
	namer := s.namer
	s.mu.Unlock()
	if namer == nil {
		return 0, false
	}
	return namer.beingWritten(uuid)
}

// SetChangeListener registers who is told that the Live view's node changed.
func (s *InkService) SetChangeListener(l services.ContainerChangeListener) { s.view.setListener(l) }

// Start begins looking for a companion when Ink is enabled, minting the key if there is none; it
// does nothing when Ink is disabled or the service is already running.
func (s *InkService) Start() error {
	if !s.settings.LoadSettings().Ink.Enabled {
		return nil
	}
	key, err := s.ensureKey()
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.key, s.cancel, s.done = key, cancel, make(chan struct{})
	s.redial.reset()
	if s.namer != nil {
		s.namer.start()
	}
	go s.loop(ctx, s.done)
	s.mu.Unlock()
	return nil
}

// Stop ends the link and the loop, and returns once the open session's replicas are written. A
// naming job already running finishes and keeps what it finds.
func (s *InkService) Stop() {
	s.mu.Lock()
	cancel, done, namer := s.cancel, s.done, s.namer
	s.cancel, s.done = nil, nil
	s.mu.Unlock()
	if cancel == nil {
		return
	}
	if namer != nil {
		namer.stop()
	}
	cancel()
	<-done
	s.setState(LinkState{Phase: LinkOff})
}

// SetEnabled persists the setting and starts or stops the service to match. Enabling mints the
// key the first time.
func (s *InkService) SetEnabled(on bool) error {
	if _, err := s.settings.UpdateSettings(func(settings *domain.Settings) { settings.Ink.Enabled = on }); err != nil {
		return err
	}
	if !on {
		s.Stop()
		return nil
	}
	return s.Start()
}

// NewKey replaces this Sieve's key, so every paired companion must be paired again, drops the
// open link so the next one proves the new key, and dials again after the base pause.
func (s *InkService) NewKey() error {
	key, err := link.NewKey()
	if err != nil {
		return err
	}
	if _, err := s.settings.UpdateSettings(func(settings *domain.Settings) { settings.Ink.Key = key.Text() }); err != nil {
		return err
	}
	s.mu.Lock()
	s.key = key
	s.redial.reset()
	run := s.run
	if run != nil {
		run.dropped.Store(true)
	}
	s.mu.Unlock()
	if run != nil {
		run.link.Close()
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	s.invalidate()
	return nil
}

// Subscribe adds l, which must be comparable, to the listeners; it hears events from now on, first
// of them LiveChanged for the note live now when one is.
func (s *InkService) Subscribe(l Listener) {
	s.mu.Lock()
	defer s.mu.Unlock()
	feed := &listenerFeed{listener: l}
	s.feeds = append(s.feeds, feed)
	if live := s.live; live != (LiveNote{}) {
		feed.push(func(l Listener) { l.LiveChanged(live) })
	}
}

// Unsubscribe removes l. A call already running finishes; nothing queued for l is delivered.
func (s *InkService) Unsubscribe(l Listener) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, f := range s.feeds {
		if f.listener == l {
			f.close()
			s.feeds = slices.Delete(s.feeds, i, i+1)
			return
		}
	}
}

// Status is the service's state as Settings → Ink shows it.
func (s *InkService) Status() Status {
	settings := s.settings.LoadSettings()
	st := Status{Enabled: settings.Ink.Enabled}
	if key, err := link.ParseKey(settings.Ink.Key); err == nil {
		st.Key, st.SieveID = key.Text(), key.SieveID()
	}
	s.mu.Lock()
	st.Supported, st.Link = !s.unsupported, s.state
	st.Session, st.HasSession = s.numbers, s.hasNumbers
	run := s.run
	s.mu.Unlock()
	var open []SyncedNote
	if run != nil {
		open = run.replicas.Notes()
	}
	st.Notes, st.Companions = s.synced(open)
	st.Live = s.view.Status()
	return st
}

// NotebookMeta is a Digital Note as the Meta panel shows it: the note as Status lists it, and its
// stored description.
type NotebookMeta struct {
	SyncedNote
	Description domain.NoteMetadata
	// DescribedSeq is the seq the description is of, 0 before the note is named.
	DescribedSeq uint32
	// DescribedBy and DescribedAt are the AI CLI that last described the note and when, as
	// domain.DocumentMeta.AiRun answers them.
	DescribedBy, DescribedAt string
	// WrittenAt is when, by the tablet's clock, the newest stroke ever put in the note was begun, one
	// since erased included; zero for a note never written on.
	WrittenAt time.Time
	// Abilities are the notebook's AI ability words (domain.Notebook.AIAbilities).
	Abilities []string
}

// Notebook is notebook uuid as the Meta panel shows it. A uuid that names no notebook is
// ErrNoSuchPage.
func (s *InkService) Notebook(uuid string) (NotebookMeta, error) {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return NotebookMeta{}, err
	}
	meta := nb.NotebookMeta()
	note := SyncedNote{UUID: uuid, Title: meta.Title(), Pages: len(nb.Entries()), Seq: meta.SyncedSeq(),
		Companion: meta.Companion(), Device: meta.Device().Name, Type: meta.Type(), Created: meta.Created()}
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	if run != nil {
		for _, open := range run.replicas.Notes() {
			if open.UUID == uuid {
				note = open
			}
		}
	}
	note.Name = meta.Titled(note.Title).Name()
	out := NotebookMeta{SyncedNote: note, Abilities: nb.AIAbilities()}
	if log, err := s.noteLog(uuid); err == nil && !note.Created.IsZero() {
		if start, ok := link.NewestStart(log); ok {
			out.WrittenAt = note.Created.Add(time.Duration(start) * time.Millisecond)
		}
	}
	out.Description, out.DescribedSeq, _ = meta.Description()
	out.DescribedBy, out.DescribedAt = domain.NewDocumentMeta(meta, func(map[string]string) {}).AiRun()
	return out, nil
}

// Live is the note and page a companion shows as being written now; the zero LiveNote when none
// is. Listeners hear each change as LiveChanged after it has happened.
func (s *InkService) Live() LiveNote {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.live
}

// ExportPage is the page at index page of notebook uuid, in the §4.2 export shape. A uuid that
// names no notebook, or a page it does not have, is ErrNoSuchPage.
func (s *InkService) ExportPage(uuid string, page int) ([]byte, error) {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return nil, err
	}
	var log []byte
	if asset, err := s.notebooks.LoadAsset(nb, StrokesKey); err == nil {
		log = asset.Body()
	}
	note := ReadStrokeBasedNote(uuid, log)
	if page < 0 || page >= note.PageCount() {
		return nil, fmt.Errorf("%w: %s has %d pages, not page %d", ErrNoSuchPage, uuid, note.PageCount(), page)
	}
	return note.ExportPage(page)
}

// OpenOnTabletJob is a job of SyncJobCategory, labelled as the opening of notebook uuid on its
// tablet, that runs OpenOnTablet(uuid, pageID) and, when it ends, calls answered once with what
// that returned. Its wait for the tablet is OpenOnTablet's own, bounded: a tablet that does not
// answer, drops the link or refuses is an ordinary result.
func (s *InkService) OpenOnTabletJob(uuid, pageID string, answered func(OpenResult, error)) services.JobDescriptor {
	name := s.noteName(uuid)
	if name == "" {
		name = "a notebook"
	}
	return services.JobDescriptor{
		Category:   SyncJobCategory,
		Meta:       domain.JobInfo{JobID: ident.New(), Label: "Opening " + name + " on the tablet", DocID: uuid},
		Work:       func() (any, error) { return s.OpenOnTablet(uuid, pageID) },
		OnFinished: func(result any) { answered(result.(OpenResult), nil) },
		OnError:    func(err error) { answered(OpenResult{}, err) },
	}
}

// OpenOnTablet asks the tablet notebook uuid came from to open it at the page
// pageID names, sending it the note's id and that page's, and waits a few seconds at most for its
// answer. pageID is a page id as the note's pages list it; "", or one that does not parse or is
// not one of the note's pages, is sent as the nil page id, leaving the page to the tablet. The
// tablet must be connected now: nothing is queued for a later session. A uuid that names no
// notebook from a companion is ErrNoSuchNote. It may be called from any goroutine and never
// holds up the session.
func (s *InkService) OpenOnTablet(uuid, pageID string) (OpenResult, error) {
	nb := s.notebookNow(uuid)
	if nb == nil {
		return OpenResult{}, fmt.Errorf("%w: %s", ErrNoSuchNote, uuid)
	}
	meta := nb.NotebookMeta()
	companion := meta.Companion()
	note, err := link.ParseID(meta.SourceID())
	if err != nil || companion == "" {
		return OpenResult{}, fmt.Errorf("%w: %s came from no companion", ErrNoSuchNote, uuid)
	}
	s.mu.Lock()
	run, wait := s.run, s.answerWait
	s.mu.Unlock()
	if run == nil || run.session == nil {
		return OpenResult{Outcome: OpenNoTablet}, nil
	}
	if run.link.Identity() != companion {
		return OpenResult{Outcome: OpenOtherTablet}, nil
	}
	answer, err := run.session.OpenNote(note, s.pageOf(uuid, pageID))
	if err != nil {
		return OpenResult{Outcome: OpenNoTablet}, nil
	}
	select {
	case err := <-answer:
		var refused *link.RefusedError
		switch {
		case err == nil:
			return OpenResult{Outcome: OpenOpened}, nil
		case errors.As(err, &refused):
			return OpenResult{Outcome: OpenRefused, Reason: refused.Reason}, nil
		default:
			return OpenResult{Outcome: OpenNoTablet}, nil
		}
	case <-wait(openAnswerWait):
		return OpenResult{Outcome: OpenNoAnswer}, nil
	}
}

// pageOf is the page of notebook uuid that pageID names, the zero ID when
// pageID does not parse or the note has no such page now.
func (s *InkService) pageOf(uuid, pageID string) link.ID {
	page, err := link.ParseID(pageID)
	if err != nil {
		return link.ID{}
	}
	log, err := s.noteLog(uuid)
	if err != nil {
		return link.ID{}
	}
	note := NewHeaderFold(uuid)
	note.Read(log)
	if note.present(page) < 0 {
		return link.ID{}
	}
	return page
}

// noteLog is the published log of notebook uuid as it stands now: the open session's replica of
// it, as NoteReplicas.log reads it, otherwise its asset; empty while the notebook has none. A uuid
// that names no notebook is ErrNoSuchPage.
func (s *InkService) noteLog(uuid string) ([]byte, error) {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	if run != nil {
		if log, ok := run.replicas.log(uuid); ok {
			return log, nil
		}
	}
	if asset, err := s.notebooks.LoadAsset(nb, StrokesKey); err == nil {
		return asset.Body(), nil
	}
	return nil, nil
}

// pageLog is the log of page of notebook uuid as the published log stands now, and the key of that
// whole log, as noteLog would read it: from the open session's replica of it (NoteReplica.pageLog)
// when it has one, otherwise from the page logs (PageLogs.read) with nothing unwritten. False when
// either is false, or uuid names no notebook.
func (s *InkService) pageLog(uuid string, page link.ID) (pageLogRead, bool) {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return pageLogRead{}, false
	}
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	if run != nil {
		if read, held, ok := run.replicas.pageLog(uuid, page); held {
			return read, ok
		}
	}
	return s.pageLogs.read(nb, page, nil)
}

// exists is nil when uuid names a notebook, and ErrNoSuchPage, as noteLog is, when it does not.
func (s *InkService) exists(uuid string) error {
	_, err := s.digitalNote(uuid)
	return err
}

// stands is the seq the published log of notebook uuid is known to reach: its open replica's, as
// NoteReplicas.publishedSeq reads it, otherwise its .meta's note_synced_seq; false when no notebook
// is held there.
func (s *InkService) stands(uuid string) (uint32, bool) {
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	if run != nil {
		if seq, ok := run.replicas.publishedSeq(uuid); ok {
			return seq, true
		}
	}
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return 0, false
	}
	return nb.NotebookMeta().SyncedSeq(), true
}

// rewind rewinds the replica of notebook uuid to its last good record, as
// rewindTo does, the refill a repair.
func (s *InkService) rewind(uuid string) error {
	return s.rewindTo(uuid, math.MaxUint32, syncRepair)
}

// Resync sets the log of notebook uuid aside and syncs it again from its first record. The tablet
// it came from must be connected now and list the note: otherwise it is ErrNotOffered and nothing
// changes. A uuid that names no notebook is ErrNoSuchPage.
func (s *InkService) Resync(uuid string) error {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return err
	}
	meta := nb.NotebookMeta()
	note, err := link.ParseID(meta.SourceID())
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	if err != nil || run == nil || run.session == nil || run.link.Identity() != meta.Companion() {
		return fmt.Errorf("%w: %s", ErrNotOffered, uuid)
	}
	if _, listed := run.listedHead(note); !listed {
		return fmt.Errorf("%w: %s", ErrNotOffered, uuid)
	}
	return s.rewindTo(uuid, 0, syncResync)
}

// rewindTo rewinds the replica of notebook uuid as NoteReplica.Rewind does to
// seq, and the note is heard as its log restarted. While a session with the tablet it came from
// runs, that session's replica is rewound and the note opened again from where it then stands, its
// refill a sync of kind;
// otherwise the rewind reaches the log and the .meta alone, and the next listing of the note catches
// it up. A uuid that names no notebook is ErrNoSuchPage.
func (s *InkService) rewindTo(uuid string, seq uint32, kind syncKind) error {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return err
	}
	companion := nb.NotebookMeta().Companion()
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	if run == nil || run.link.Identity() != companion {
		replicas := NewNoteReplicas(s.notebooks, s.staging, s.pageLogs, companion)
		note, _, err := replicas.Rewind(uuid, seq)
		if endErr := replicas.End(); err == nil {
			err = endErr
		}
		if err != nil {
			return err
		}
		s.publish(func(l Listener) { l.LogRestarted(uuid, note) })
		s.invalidateSoon()
		return nil
	}
	note, _, err := run.replicas.Rewind(uuid, seq)
	if err != nil {
		return err
	}
	run.rewound(note, kind)
	if err := run.session.Reopen(note); err != nil && !errors.Is(err, link.ErrNotRunning) {
		return err
	}
	return nil
}

// notebookNow is notebook uuid as it stands now, never saved as such: as its open replica holds it
// (NoteReplicas.notebookOf), otherwise as it is stored; nil when no notebook is held there.
func (s *InkService) notebookNow(uuid string) *domain.Notebook {
	if uuid == "" {
		return nil
	}
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	if run != nil {
		if nb, ok := run.replicas.notebookOf(uuid); ok {
			return nb
		}
	}
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return nil
	}
	return nb
}

// updatePage applies edit to page of notebook uuid as it is stored now, through
// NotebookService.Update: a page the notebook does not hold is not edited, and an edit that
// changes nothing writes nothing. edit must be pure.
func (s *InkService) updatePage(uuid string, page link.ID, edit func(*domain.SieveBlock)) error {
	_, err := s.notebooks.Update(uuid, func(nb *domain.Notebook) { nb.EditPage(page.String(), edit) })
	return err
}

// storedPage is page of notebook uuid as it is stored now; false when the notebook does not hold
// it.
func (s *InkService) storedPage(uuid string, page link.ID) (domain.SieveBlock, bool) {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return domain.SieveBlock{}, false
	}
	return nb.Page(page.String())
}

// noteName is what notebook uuid is called (domain.NotebookMeta.Name), its tablet's title read as
// notebookNow reads it; "" when no notebook is held there, or it has neither a name nor a title.
func (s *InkService) noteName(uuid string) string {
	nb := s.notebookNow(uuid)
	if nb == nil {
		return ""
	}
	return nb.NotebookMeta().Titled(nb.Title()).Name()
}

// keepDescription keeps d as the description of notebook uuid as its log stood at seq, in its
// .meta, and then shows it as metaChanged does. Its content file, and the title the tablet wrote
// in it, are not touched.
func (s *InkService) keepDescription(uuid string, seq uint32, d domain.NoteMetadata) error {
	if err := s.writeNoteMeta(uuid, func(nbs *services.NotebookService) (*domain.Notebook, error) {
		return nbs.Describe(uuid, d, seq)
	}); err != nil {
		return err
	}
	s.metaChanged(uuid)
	return nil
}

// clearDescription removes any stored summary, keywords and categories from notebook uuid's .meta,
// leaving its name untouched, and shows it as metaChanged does so a tablet that had been sent a
// description receives one empty META.
func (s *InkService) clearDescription(uuid string) error {
	if err := s.writeNoteMeta(uuid, func(nbs *services.NotebookService) (*domain.Notebook, error) {
		return nbs.ClearDescription(uuid)
	}); err != nil {
		return err
	}
	s.metaChanged(uuid)
	return nil
}

// Rename gives notebook uuid name, trimmed, by hand, and shows it as
// keepDescription shows a description: the namer then keeps the note's summary and keywords
// current and never its name, and the name is sent to the tablet as a description is. A blank name
// hands naming back to the namer, which names the note when it is next due; meanwhile it is called
// by its tablet's title. A name longer than MaxNameBytes is ErrNameTooLong; a note that is not
// Renamable (a diary) is ErrNamedByTablet; a uuid that names no notebook is ErrNoSuchPage.
func (s *InkService) Rename(uuid, name string) error {
	name = strings.TrimSpace(name)
	if len(name) > MaxNameBytes {
		return fmt.Errorf("%w: %d bytes", ErrNameTooLong, len(name))
	}
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return err
	}
	if !nb.Renamable() {
		return fmt.Errorf("%w: %s", ErrNamedByTablet, uuid)
	}
	if err := s.writeNoteMeta(uuid, func(nbs *services.NotebookService) (*domain.Notebook, error) {
		return nbs.Rename(uuid, name)
	}); err != nil {
		return err
	}
	s.mu.Lock()
	namer := s.namer
	s.mu.Unlock()
	if name == "" && namer != nil {
		namer.undescribed(uuid)
	}
	s.metaChanged(uuid)
	return nil
}

// metaChanged shows what the .meta of notebook uuid holds now: every session tab of the note
// takes its name, the Live view is told when it mirrors the note, and its description is sent to
// the tablet as sendDescription sends it.
func (s *InkService) metaChanged(uuid string) {
	s.showName(uuid)
	s.view.noteChanged(uuid)
	s.sendDescription(uuid)
}

// showName gives every session tab of notebook uuid the name it is called by now, which a sync
// of its tablet's title may have changed.
func (s *InkService) showName(uuid string) {
	if _, err := s.settings.RenameTabs(uuid, s.noteName(uuid)); err != nil {
		logger.Error("ink: renaming a named note's tabs", "container", uuid, "err", err.Error())
	}
}

// writeNoteMeta makes write, a write of the .meta of notebook uuid alone through the notebook
// service: under the open replica holding it, whose handle then holds what was written, when a
// session has one, otherwise directly.
func (s *InkService) writeNoteMeta(uuid string, write func(*services.NotebookService) (*domain.Notebook, error)) error {
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	if run != nil {
		if held, err := run.replicas.writeMeta(uuid, write); held {
			return err
		}
	}
	_, err := write(s.notebooks)
	return err
}

// sendDescription sends META of notebook uuid, and records the seq sent, when the session running
// now is with the tablet the note came from, that tablet offered the note on this connection, and
// the note's stored description is unsent (domain.NotebookMeta.Unsent) and not
// past the head the tablet is known to hold (sessionRun.knownHead). META carries the description's fields, its title the name Sieve
// gave the note, empty for one NamedByTablet, its namedBy (link.NamedByUser for a name a person
// gave, link.NamedByAI for the describer's, empty with an empty title), and its seq, and nothing else.
func (s *InkService) sendDescription(uuid string) {
	s.sending.Lock()
	defer s.sending.Unlock()
	m, companion, ready := s.descriptionToSend(uuid)
	if !ready {
		return
	}
	note, seq := m.Note, m.AsOfSeq
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	if run == nil || run.session == nil || run.link.Identity() != companion {
		return
	}
	if head, offered := run.knownHead(note); !offered || seq > head {
		return
	}
	if err := run.session.SendMeta(m); err != nil {
		logger.Info("ink: a note's description was not sent", "container", uuid, "err", err.Error())
		return
	}
	if err := s.writeNoteMeta(uuid, func(nbs *services.NotebookService) (*domain.Notebook, error) {
		return nbs.MarkSent(uuid, seq)
	}); err != nil {
		logger.Error("ink: recording a sent description", "container", uuid, "err", err.Error())
	}
}

// descriptionToSend is the META of the description of notebook uuid that its tablet has not been
// sent, and the companion the notebook came from. It is ready only once the notebook as stored has
// reached the seq the description is of: who names the note is read from what its tablet wrote, and
// until a catch-up to that seq is stored that is not known. False as well when no notebook is held
// there, its description has been sent, or its tablet's id of it cannot be read.
func (s *InkService) descriptionToSend(uuid string) (m link.Meta, companion string, ready bool) {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return link.Meta{}, "", false
	}
	meta := nb.NotebookMeta()
	if !meta.Unsent() {
		return link.Meta{}, "", false
	}
	d, seq, _ := meta.Description()
	if seq > meta.SyncedSeq() {
		return link.Meta{}, "", false
	}
	note, err := link.ParseID(meta.SourceID())
	if err != nil {
		return link.Meta{}, "", false
	}
	m = link.Meta{Note: note, Title: d.Title, Keywords: d.Keywords, Categories: d.Categories, Summary: d.Summary, AsOfSeq: seq}
	if m.Title != "" {
		m.NamedBy = link.NamedByAI
		if meta.NamedBy() == domain.NamedByHand {
			m.NamedBy = link.NamedByUser
		}
	}
	return m, meta.Companion(), true
}

// sendDescriptions sends, as sendDescription does, the description of every note of run's tablet
// whose stored description is unsent.
func (s *InkService) sendDescriptions(run *sessionRun) {
	found, err := s.notebooks.Find(map[string]string{"note_companion": run.link.Identity()})
	if err != nil {
		logger.Error("ink: finding descriptions to send", "err", err.Error())
		return
	}
	for uuid, meta := range found {
		if meta.Unsent() {
			s.sendDescription(uuid)
		}
	}
}

// offer records listed as what companion offers this Sieve now, and tells the invalidator when a
// later listing changes it; the session being connected tells it of the first.
func (s *InkService) offer(companion string, listed map[link.ID]bool) {
	s.mu.Lock()
	prior, had := s.offered[companion]
	if s.offered == nil {
		s.offered = map[string]map[link.ID]bool{}
	}
	s.offered[companion] = listed
	s.mu.Unlock()
	if had && !maps.Equal(prior, listed) {
		s.invalidate()
	}
}

// Deletion returns whether Sieve's copy of notebook uuid may be deleted now, and what its deletion
// means. A uuid that names no notebook is ErrNoSuchPage.
func (s *InkService) Deletion(uuid string) (Deletion, error) {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return DeleteRefused, err
	}
	meta := nb.NotebookMeta()
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	return run.deletion(meta), nil
}

// Delete removes Sieve's copy of notebook uuid, which NotebookService tells, and closes its
// tabs. A session holding the note open stops writing it. Nothing remembers the
// deletion: a note its companion still has is synced again whole at its next listing. A note
// whose Deletion is DeleteRefused is ErrStillOffered; a uuid that names no notebook is
// ErrNoSuchPage.
func (s *InkService) Delete(uuid string) error {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return err
	}
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	if run.deletion(nb.NotebookMeta()) == DeleteRefused {
		return fmt.Errorf("%w: %s", ErrStillOffered, uuid)
	}
	if run != nil {
		restore := run.replicas.forget(uuid)
		if err := s.notebooks.Delete(nb); err != nil {
			restore()
			return err
		}
	} else if err := s.notebooks.Delete(nb); err != nil {
		return err
	}
	if _, err := s.settings.CloseTabs(func(t domain.Tab) bool { return t.ID == uuid }); err != nil {
		logger.Error("ink: closing a deleted note's tabs", "err", err.Error())
	}
	logger.Info("ink: deleted a note", "container", uuid)
	return nil
}

// liveEnded closes every session tab of the Live view uuid, which has ended.
func (s *InkService) liveEnded(uuid string) {
	if _, err := s.settings.CloseTabs(func(t domain.Tab) bool { return t.ID == uuid }); err != nil {
		logger.Error("ink: closing the Live view's tabs", "err", err.Error())
	}
}

// digitalNote is notebook uuid as it is stored; a uuid that names no notebook, or one whose content
// file will not parse, is ErrNoSuchPage.
func (s *InkService) digitalNote(uuid string) (*domain.Notebook, error) {
	nb, err := s.notebooks.Load(uuid)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrNoSuchPage, uuid, err)
	}
	return nb, nil
}

// ensureKey is the key in settings, minted and saved when there is none. A key
// saved meanwhile by another caller is kept and answered instead of the one
// minted here.
func (s *InkService) ensureKey() (link.Key, error) {
	if key, err := link.ParseKey(s.settings.LoadSettings().Ink.Key); err == nil {
		return key, nil
	}
	minted, err := link.NewKey()
	if err != nil {
		return minted, err
	}
	settings, err := s.settings.UpdateSettings(func(settings *domain.Settings) {
		if _, err := link.ParseKey(settings.Ink.Key); err != nil {
			settings.Ink.Key = minted.Text()
		}
	})
	if err != nil {
		return link.Key{}, err
	}
	return link.ParseKey(settings.Ink.Key)
}

// loop runs sessions until ctx ends, pausing between them as redial says; a radio this platform
// does not support is not dialled again.
func (s *InkService) loop(ctx context.Context, done chan struct{}) {
	defer close(done)
	for {
		rejected := s.session(ctx)
		s.mu.Lock()
		unsupported := s.unsupported
		pause := s.redial.next(rejected)
		s.mu.Unlock()
		if unsupported {
			<-ctx.Done()
			return
		}
		if !s.wait(ctx, pause) {
			return
		}
	}
}

// wait pauses for d, or for the base pause from a wake on, and reports whether ctx is still live.
func (s *InkService) wait(ctx context.Context, d time.Duration) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case <-s.wake:
			s.mu.Lock()
			d = s.redial.base
			s.mu.Unlock()
		case <-s.after(d):
			return true
		}
	}
}

// session dials once and, when a companion answers, runs one session over it to its end. It
// reports whether the companion refused this Sieve's key or could not prove it. A session with the tablet
// a held note came from tells the invalidator as it starts: that note may not be deleted from then.
func (s *InkService) session(ctx context.Context) bool {
	s.mu.Lock()
	problem := s.state.Problem
	s.mu.Unlock()
	s.setState(LinkState{Phase: LinkLooking, Problem: problem})
	l, err := s.radio.Dial(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return false
		}
		if errors.Is(err, radio.ErrBluetoothUnsupported) {
			s.mu.Lock()
			s.unsupported = true
			s.mu.Unlock()
			s.invalidate()
			return false
		}
		if errors.Is(err, radio.ErrBluetoothOff) || errors.Is(err, radio.ErrBluetoothNotAuthorised) {
			s.setRadioProblem(err.Error())
			return false
		}
		s.setRadioProblem("")
		logger.Debug("ink: no companion", "err", err.Error())
		return false
	}
	s.setRadioProblem("")
	run := &sessionRun{svc: s, link: l, received: &countedReader{r: l},
		replicas: NewNoteReplicas(s.notebooks, s.staging, s.pageLogs, l.Identity())}
	run.jobs = newSyncJobs(s.jobs, run.describe)
	run.descriptions = newDescriptionSender(func() { s.sendDescriptions(run) })
	s.mu.Lock()
	run.session = link.NewSession(run, s.key, run.replicas, run, link.Plan{CatchUp: true, Follow: true})
	s.run = run
	delete(s.offered, l.Identity())
	s.mu.Unlock()
	if held, err := s.notebooks.Find(map[string]string{"note_companion": l.Identity()}); err == nil && len(held) > 0 {
		s.invalidate()
	}
	stop := context.AfterFunc(ctx, func() { l.Close() })
	err = run.session.Run()
	run.jobs.finishAll()
	stop()
	l.Close()
	run.descriptions.end()
	if endErr := run.replicas.End(); endErr != nil {
		logger.Error("ink: ending a session's replicas", "err", endErr.Error())
	}
	s.mu.Lock()
	s.run = nil
	s.mu.Unlock()
	return run.end(ctx, err)
}

// connected starts a session's numbers and enters the connected state.
func (s *InkService) connected(companion string, connect time.Duration) {
	s.mu.Lock()
	s.numbers, s.hasNumbers = SessionNumbers{Companion: companion, Connect: connect}, true
	s.redial.reset()
	s.lastFailure = ""
	s.mu.Unlock()
	s.setState(LinkState{Phase: LinkConnected, Companion: companion})
}

// setState enters state and reports whether it changed; a change is published and invalidated.
func (s *InkService) setState(state LinkState) bool {
	s.mu.Lock()
	changed := s.state != state
	s.state = state
	s.mu.Unlock()
	if changed {
		s.publish(func(l Listener) { l.LinkChanged(state) })
		s.invalidate()
	}
	return changed
}

// setRadioProblem shows problem as the link's problem, and with "" withdraws the one it showed
// last, leaving a problem a session ended on in place.
func (s *InkService) setRadioProblem(problem string) {
	s.mu.Lock()
	state, shown := s.state, s.radioProblem
	s.radioProblem = problem
	s.mu.Unlock()
	if problem == shown {
		return
	}
	if problem != "" || state.Problem == shown {
		state.Problem = problem
		s.setState(state)
	}
}

// publish queues event for every listener.
func (s *InkService) publish(event func(Listener)) {
	s.mu.Lock()
	feeds := append([]*listenerFeed(nil), s.feeds...)
	s.mu.Unlock()
	for _, f := range feeds {
		f.push(event)
	}
}

// invalidate tells the invalidator now.
func (s *InkService) invalidate() {
	s.mu.Lock()
	s.invalidated = time.Now()
	s.mu.Unlock()
	if s.invalidator != nil {
		s.invalidator.InkChanged()
	}
}

// invalidateSoon tells the invalidator unless it was told within the throttle.
func (s *InkService) invalidateSoon() {
	s.mu.Lock()
	due := time.Since(s.invalidated) >= s.throttle
	s.mu.Unlock()
	if due {
		s.invalidate()
	}
}

// synced lists the held Digital Notes by name and the companions they came from: each note in
// open as it stands there, every other from its .meta.
func (s *InkService) synced(open []SyncedNote) ([]SyncedNote, []Companion) {
	found, err := s.notebooks.Find(nil)
	if err != nil {
		logger.Error("ink: listing synced notes", "err", err.Error())
		return nil, nil
	}
	byUUID := map[string]SyncedNote{}
	for uuid, meta := range found {
		meta = meta.Lifted(func() (*domain.Notebook, error) { return s.notebooks.Load(uuid) })
		found[uuid] = meta
		byUUID[uuid] = SyncedNote{UUID: uuid, Title: meta.Title(), Pages: meta.PageCount(), Seq: meta.SyncedSeq(),
			Companion: meta.Companion(), Device: meta.Device().Name, Whiteboard: meta.Whiteboard(),
			Type: meta.Type(), Period: meta.Period(), DeviceID: meta.Device().ID, Created: meta.Created()}
	}
	for _, n := range open {
		byUUID[n.UUID] = n
	}
	s.mu.Lock()
	offered, run, unreadable := maps.Clone(s.offered), s.run, maps.Clone(s.unreadable)
	s.mu.Unlock()
	notes := make([]SyncedNote, 0, len(byUUID))
	for uuid, n := range byUUID {
		n.Name, n.NamedBy, n.NameFixed = found[uuid].Titled(n.Title).Name(), found[uuid].Titled(n.Title).NamedBy(), !found[uuid].Renamable()
		n.Deletion = run.deletion(found[uuid])
		n.Unreadable = unreadable[uuid]
		if listed, ok := offered[n.Companion]; ok {
			if source, err := link.ParseID(found[uuid].SourceID()); err == nil {
				n.Absent = !listed[source]
			}
		}
		notes = append(notes, n)
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].UUID < notes[j].UUID })
	byIdentity := map[string]int{}
	var companions []Companion
	for _, n := range notes {
		if n.Companion == "" {
			continue
		}
		i, ok := byIdentity[n.Companion]
		if !ok {
			i = len(companions)
			companions = append(companions, Companion{Identity: n.Companion})
			byIdentity[n.Companion] = i
		}
		companions[i].Notes++
		if n.Device != "" {
			companions[i].Device = n.Device
		}
	}
	sort.SliceStable(notes, func(i, j int) bool { return notes[i].Name < notes[j].Name })
	sort.Slice(companions, func(i, j int) bool { return companions[i].Identity < companions[j].Identity })
	return notes, companions
}

// sessionRun is one session: the link it runs over, counted as it is read, its replicas and its
// syncs' jobs. It is the session's Observer and is called on the session's goroutine only, but for
// Rewound, which may be called from any goroutine.
type sessionRun struct {
	svc      *InkService
	session  *link.Session
	link     radio.Link
	received *countedReader
	replicas *NoteReplicas
	jobs     *syncJobs
	// descriptions sends the descriptions the companion's listings make due.
	descriptions *descriptionSender
	// dropped marks a link the service closed on purpose, whose error is no failure.
	dropped atomic.Bool

	// listed is the head of each note the companion listed on this connection, and titles its
	// title, by note.
	listedMu sync.Mutex
	listed   map[link.ID]uint32
	titles   map[link.ID]string
	// named are the notes LIVE named on this connection, which the companion offers as it offers
	// what it listed.
	named map[link.ID]bool
	// heard is the highest seq of each note the companion answered an OPEN at or sent a record
	// of on this connection.
	heard map[link.ID]uint32

	connected bool
	// pending are the notes the catch-up has still to bring to their heads.
	pending  map[link.ID]bool
	started  time.Time
	from     int64
	caughtUp int
	live     bool
}

var (
	_ link.Observer = (*sessionRun)(nil)
	_ io.ReadWriter = (*sessionRun)(nil)
)

func (r *sessionRun) Read(p []byte) (int, error)  { return r.received.Read(p) }
func (r *sessionRun) Write(p []byte) (int, error) { return r.link.Write(p) }

// Notes is a NOTES frame: of the notes it lists, every description newer than the one last sent is
// sent. The first is the sign the handshake held: the session is connected, and the notes past what
// this Sieve holds are the catch-up.
func (r *sessionRun) Notes(notes []link.NoteEntry) {
	r.listedMu.Lock()
	r.listed = make(map[link.ID]uint32, len(notes))
	r.titles = make(map[link.ID]string, len(notes))
	for _, n := range notes {
		r.listed[n.ID], r.titles[n.ID] = n.HeadSeq, n.Title
	}
	offered := r.offeredLocked()
	r.listedMu.Unlock()
	r.svc.offer(r.link.Identity(), offered)
	r.descriptions.ask()
	if r.connected {
		return
	}
	r.connected = true
	r.pending = map[link.ID]bool{}
	for _, n := range notes {
		if have, err := r.replicas.Have(n.ID); err == nil && n.HeadSeq > have {
			r.pending[n.ID] = true
			r.jobs.queue(n.ID, syncCatchUp)
		}
	}
	r.svc.connected(r.link.Identity(), r.link.Elapsed())
}

// descriptionSender runs a session's passes over the descriptions to send off the session's
// goroutine, which must not wait on the store, one pass at a time: a pass asked for while one runs
// is run once after it, however many times it is asked for, and one asked for after end is never
// run. It is started with its session and ended with it. A nil descriptionSender does nothing.
type descriptionSender struct {
	pass func()
	// due holds a pass asked for and not yet begun; stop is closed by end, and ended once the
	// sender's goroutine has returned.
	due, stop, ended chan struct{}
}

// newDescriptionSender starts a sender whose pass is pass.
func newDescriptionSender(pass func()) *descriptionSender {
	d := &descriptionSender{pass: pass, due: make(chan struct{}, 1), stop: make(chan struct{}), ended: make(chan struct{})}
	go d.run()
	return d
}

// ask has a pass run, and returns at once.
func (d *descriptionSender) ask() {
	if d == nil {
		return
	}
	select {
	case d.due <- struct{}{}:
	default:
	}
}

// end begins no further pass, and returns once a pass under way has finished.
func (d *descriptionSender) end() {
	if d == nil {
		return
	}
	close(d.stop)
	<-d.ended
}

// run is the sender's goroutine: it runs each pass asked for until end.
func (d *descriptionSender) run() {
	defer close(d.ended)
	for {
		select {
		case <-d.stop:
			return
		case <-d.due:
			select {
			case <-d.stop:
				return
			default:
			}
			d.pass()
		}
	}
}

// deletion is what deleting the notebook whose .meta is meta means while r runs; r may be nil,
// when no session runs. It may be called from any goroutine.
func (r *sessionRun) deletion(meta domain.NotebookMeta) Deletion {
	if r == nil || r.link.Identity() != meta.Companion() {
		return DeleteReturns
	}
	source, err := link.ParseID(meta.SourceID())
	r.listedMu.Lock()
	defer r.listedMu.Unlock()
	if _, listed := r.listed[source]; r.listed == nil || (err == nil && (listed || r.named[source])) {
		return DeleteRefused
	}
	return DeleteLast
}

// offeredLocked is every note the companion offers on this connection: those it listed and those
// LIVE named. r.listedMu is held.
func (r *sessionRun) offeredLocked() map[link.ID]bool {
	offered := make(map[link.ID]bool, len(r.listed)+len(r.named))
	for note := range r.listed {
		offered[note] = true
	}
	for note := range r.named {
		offered[note] = true
	}
	return offered
}

// name records note as named by LIVE, and so offered; once the companion has listed, the service
// is told what it now offers.
func (r *sessionRun) name(note link.ID) {
	r.listedMu.Lock()
	if r.named[note] {
		r.listedMu.Unlock()
		return
	}
	if r.named == nil {
		r.named = map[link.ID]bool{}
	}
	r.named[note] = true
	var offered map[link.ID]bool
	if r.listed != nil {
		offered = r.offeredLocked()
	}
	r.listedMu.Unlock()
	if offered != nil {
		r.svc.offer(r.link.Identity(), offered)
	}
}

// knownHead is the highest seq the companion is known, on this connection, to hold of note: the
// head it listed it at, the head it answered an OPEN with or the last record it sent, whichever
// is highest. It is false when the companion has not offered the note on this connection: it
// neither listed it, nor named it by LIVE, nor sent anything of it. It may be called from any
// goroutine.
func (r *sessionRun) knownHead(note link.ID) (uint32, bool) {
	r.listedMu.Lock()
	defer r.listedMu.Unlock()
	listed, isListed := r.listed[note]
	heard, isHeard := r.heard[note]
	return max(listed, heard), isListed || isHeard || r.named[note]
}

// hear records that the companion holds note to seq at least.
func (r *sessionRun) hear(note link.ID, seq uint32) {
	r.listedMu.Lock()
	defer r.listedMu.Unlock()
	if r.heard == nil {
		r.heard = map[link.ID]uint32{}
	}
	r.heard[note] = max(r.heard[note], seq)
}

// listedHead is the head the companion listed note at on this connection; false when it did not
// list the note. It may be called from any goroutine.
func (r *sessionRun) listedHead(note link.ID) (uint32, bool) {
	r.listedMu.Lock()
	defer r.listedMu.Unlock()
	head, ok := r.listed[note]
	return head, ok
}

// describe is the note's container and its name, as a sync's job shows them: the name Sieve gives
// the note once a container holds it, otherwise the title the companion listed it with. It may be
// called from any goroutine.
func (r *sessionRun) describe(note link.ID) (string, string) {
	r.listedMu.Lock()
	title := r.titles[note]
	r.listedMu.Unlock()
	uuid, err := r.replicas.UUID(note)
	if err != nil || uuid == "" {
		return "", title
	}
	if name := r.svc.noteName(uuid); name != "" {
		return uuid, name
	}
	return uuid, title
}

// Opened is a HEAD: a note behind what the companion holds is being synced.
func (r *sessionRun) Opened(note link.ID, head, have uint32) {
	r.hear(note, head)
	r.jobs.begin(note, head, have)
	if r.pending[note] && r.started.IsZero() {
		r.started, r.from = time.Now(), r.received.n.Load()
	}
}

// Committed is a record appended to the note's replica: while the replica follows it is heard as
// committed at once; while it catches up it is heard when the catch-up is published (Done).
func (r *sessionRun) Committed(note link.ID, rec link.Record) {
	r.hear(note, rec.Seq)
	uuid, err := r.replicas.UUID(note)
	if err != nil {
		logger.Warn("ink: finding a committed note's container", "note", note.String(), "err", err.Error())
	}
	r.svc.mu.Lock()
	live := r.svc.live
	r.svc.mu.Unlock()
	if live.Note == note && live.Container == "" && uuid != "" {
		r.Live(note, live.Page)
	}
	r.jobs.progress(note, rec.Seq, uuid)
	if !r.replicas.isFollowing(note) {
		if len(r.pending) > 0 {
			r.svc.invalidateSoon()
		}
		return
	}
	r.svc.publish(func(l Listener) { l.RecordCommitted(uuid, note, rec) })
	structural := rec.Op != link.OpStrokeAdd && rec.Op != link.OpStrokeRemove
	if structural {
		r.svc.showName(uuid)
		r.svc.view.noteChanged(uuid)
	}
	if len(r.pending) > 0 || structural {
		r.svc.invalidateSoon()
	}
}

// Done is the note at its head, its replica settled: what the replica published is heard, and the
// catch-up's numbers move.
func (r *sessionRun) Done(note link.ID, _ uint32, records int) {
	r.jobs.finish(note)
	r.published(note)
	r.markUnreadable(note, false)
	if !r.pending[note] {
		return
	}
	delete(r.pending, note)
	r.caughtUp += records
	r.measure()
}

// published hands out what the note's replica published at its last Settle: a first log is
// heard as the log restarted, and records published onto a log as committed, in order.
func (r *sessionRun) published(note link.ID) {
	p, ok := r.replicas.takePublished(note)
	if !ok {
		return
	}
	uuid, err := r.replicas.UUID(note)
	if err != nil || uuid == "" {
		logger.Warn("ink: finding a published note's container", "note", note.String(), "err", fmt.Sprint(err))
		return
	}
	structural := p.First
	if p.First {
		r.svc.publish(func(l Listener) { l.LogRestarted(uuid, note) })
	} else {
		for _, rec := range p.Records {
			r.svc.publish(func(l Listener) { l.RecordCommitted(uuid, note, rec) })
			structural = structural || (rec.Op != link.OpStrokeAdd && rec.Op != link.OpStrokeRemove)
		}
	}
	if structural {
		r.svc.showName(uuid)
		r.svc.view.noteChanged(uuid)
		r.svc.invalidateSoon()
	}
	// A description kept while these records were held and not yet stored can be sent now.
	r.svc.sendDescription(uuid)
}

func (r *sessionRun) Live(note, page link.ID) {
	live := LiveNote{Note: note, Page: page}
	if note != (link.ID{}) {
		r.name(note)
		uuid, err := r.replicas.UUID(note)
		if err != nil {
			logger.Warn("ink: finding the live note's container", "note", note.String(), "err", err.Error())
		}
		live.Container = uuid
	}
	r.live = note != (link.ID{})
	r.svc.mu.Lock()
	same := r.svc.live == live
	r.svc.live = live
	r.svc.mu.Unlock()
	if same {
		return
	}
	r.svc.view.follow(live)
	r.svc.publish(func(l Listener) { l.LiveChanged(live) })
}

// Rewound is the note's replica rewound by the session, which found it damaged: its refill is a
// repair, as rewound has it.
func (r *sessionRun) Rewound(note link.ID, _ uint32) {
	r.rewound(note, syncRepair)
}

// rewound is the note's replica rewound, its refill a sync of kind: the sync waits for the note's
// HEAD and its log is heard as restarted. It may be called from any goroutine.
func (r *sessionRun) rewound(note link.ID, kind syncKind) {
	r.jobs.queue(note, kind)
	uuid, err := r.replicas.UUID(note)
	if err != nil {
		logger.Warn("ink: finding a rewound note's container", "note", note.String(), "err", err.Error())
	}
	if uuid == "" {
		return
	}
	r.svc.publish(func(l Listener) { l.LogRestarted(uuid, note) })
	r.svc.view.noteChanged(uuid)
	r.svc.invalidateSoon()
}

// Parked is the note stopped at a record of an op this Sieve does not know: its sync is over, a
// catch-up under way stays staged as after a lost link, and Settings shows the note as needing a
// newer Sieve.
func (r *sessionRun) Parked(note link.ID, seq uint32, op link.Op) {
	logger.Warn("ink: a note holds a record this Sieve does not understand; a newer Sieve is needed to sync it",
		"note", note.String(), "seq", seq, "op", op.String())
	r.jobs.finish(note)
	r.markUnreadable(note, true)
	if r.pending[note] {
		delete(r.pending, note)
		r.measure()
	}
}

// markUnreadable records whether the container of note holds records this Sieve does not
// understand, and has the views of ink shown again when that changed.
func (r *sessionRun) markUnreadable(note link.ID, unreadable bool) {
	uuid, err := r.replicas.UUID(note)
	if err != nil || uuid == "" {
		return
	}
	r.svc.mu.Lock()
	changed := r.svc.unreadable[uuid] != unreadable
	if unreadable {
		r.svc.unreadable[uuid] = true
	} else {
		delete(r.svc.unreadable, uuid)
	}
	r.svc.mu.Unlock()
	if changed {
		r.svc.invalidateSoon()
	}
}

func (r *sessionRun) Ink(records []link.LiveRecord) {
	r.svc.publish(func(l Listener) { l.LiveInk(records) })
}

func (r *sessionRun) Refused(note link.ID, reason string) {
	logger.Warn("ink: the companion refused a note", "note", note.String(), "reason", reason)
	if reason != link.RefuseAhead {
		r.jobs.finish(note)
	}
	if reason != link.RefuseAhead && r.pending[note] {
		delete(r.pending, note)
		r.measure()
	}
}

// measure writes the catch-up's numbers so far, and tells the invalidator when it is over.
func (r *sessionRun) measure() {
	var elapsed time.Duration
	var bytes int64
	if !r.started.IsZero() {
		elapsed, bytes = time.Since(r.started), r.received.n.Load()-r.from
	}
	s := r.svc
	s.mu.Lock()
	s.numbers.Records, s.numbers.Bytes, s.numbers.CatchUp = r.caughtUp, bytes, elapsed
	s.mu.Unlock()
	if len(r.pending) == 0 {
		s.invalidate()
	}
}

// end is the session over on err: nothing is live any more, and a failure the user must see is
// kept as the state's problem. A session ended by Stop or by a new key is no failure. It reports
// whether the companion refused this Sieve's key or could not prove it. A session that ends
// before connecting on the error the one before it ended on is logged at Debug.
func (r *sessionRun) end(ctx context.Context, err error) bool {
	if r.live {
		r.svc.mu.Lock()
		r.svc.live = LiveNote{}
		r.svc.mu.Unlock()
		r.svc.view.follow(LiveNote{})
		r.svc.publish(func(l Listener) { l.LiveChanged(LiveNote{}) })
	}
	text := fmt.Sprint(err)
	s := r.svc
	s.mu.Lock()
	repeat := !r.connected && err != nil && text == s.lastFailure
	if !r.connected && err != nil {
		s.lastFailure = text
	} else {
		s.lastFailure = ""
	}
	s.mu.Unlock()
	if repeat {
		logger.Debug("ink: session ended", "companion", r.link.Identity(), "err", text)
	} else {
		logger.Info("ink: session ended", "companion", r.link.Identity(), "err", text)
	}
	if ctx.Err() != nil {
		s.invalidate()
		return false
	}
	state := LinkState{Phase: LinkLooking}
	rejected := false
	switch {
	case r.dropped.Load() || err == nil:
	case errors.Is(err, link.ErrRefused):
		state.Problem, rejected = ProblemKeyRejected, true
	case errors.Is(err, link.ErrBadCompanion):
		state.Problem, rejected = ProblemCompanionKey, true
	default:
		state.Problem = "the link ended: " + err.Error()
	}
	s.setState(state)
	return rejected
}

// redialPause is the pause before the next dial: the base pause, doubled after each session in a
// row that the companion refused or could not prove the key on, up to max. Its zero value is not
// usable; base and max must be set.
type redialPause struct {
	base, max time.Duration
	// last is the pause after the last rejected session in the current run of them, 0 when the
	// last session was not rejected.
	last time.Duration
}

// next is the pause after a session that was rejected or not.
func (p *redialPause) next(rejected bool) time.Duration {
	if !rejected {
		p.last = 0
		return p.base
	}
	if p.last == 0 {
		p.last = p.base
	} else {
		p.last = min(2*p.last, p.max)
	}
	return p.last
}

// reset starts the doubling again from the base pause.
func (p *redialPause) reset() { p.last = 0 }

// countedReader is a reader that counts the bytes read through it.
type countedReader struct {
	r io.Reader
	n atomic.Int64
}

func (c *countedReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// listenerFeed delivers events to one listener in order, on at most one goroutine at a time,
// which runs only while events are queued.
type listenerFeed struct {
	listener Listener

	mu      sync.Mutex
	queue   []func(Listener)
	running bool
	closed  bool
}

func (f *listenerFeed) push(event func(Listener)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return
	}
	f.queue = append(f.queue, event)
	if !f.running {
		f.running = true
		go f.drain()
	}
}

func (f *listenerFeed) drain() {
	for {
		f.mu.Lock()
		if len(f.queue) == 0 || f.closed {
			f.queue, f.running = nil, false
			f.mu.Unlock()
			return
		}
		event := f.queue[0]
		f.queue = f.queue[1:]
		f.mu.Unlock()
		event(f.listener)
	}
}

func (f *listenerFeed) close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed, f.queue = true, nil
}
