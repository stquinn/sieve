package notebook

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"sync"
	"time"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/domain"
	"sieve/sieve/ink"
	"sieve/sieve/ink/link"
	"sieve/sieve/services"
)

// Invalidator is told what changed that the views of notebooks show and no notebook's write says:
// a write to a notebook is told through services.ContainerEvents.
type Invalidator interface {
	// InkChanged is what Settings → Ink or the sidebar's Notebooks and Diary items show having
	// changed apart from a notebook's write: what a tablet offers, a sync's progress or the Live
	// view. It is also an ink.Listener, told each change of the link.
	InkChanged()
	// ContainerDeleted is container uuid, of kind, no longer existing: the Live view, ended.
	ContainerDeleted(uuid string, kind domain.ContainerKind)
	// SessionChanged is the session's tabs having changed.
	SessionChanged()
}

// ErrNoSuchPage is an export of a container that is not a held Digital Note, or of a page it
// does not have.
var ErrNoSuchPage = errors.New("ink: no such note page")

// ErrNoSuchNote is a request about a container that is not a held Digital Note from a companion.
var ErrNoSuchNote = errors.New("ink: no such note")

// LiveNote is the note and page a companion shows as being written. The zero LiveNote is none.
type LiveNote struct {
	// Container is the uuid of the container holding the note, "" when none holds it yet.
	Container string
	Note      link.ID
	Page      link.ID
}

// Listener hears what the notebooks' sync sees. Each listener is called on a goroutine of its own,
// one call at a time, in the order the events happened; the service never waits for a listener and
// holds none of its locks during a call. A slow listener therefore only falls behind, and its
// backlog is held in memory until it catches up, so a listener must return promptly. A listener
// may call any method of the service. Records and slices it is given are shared: it must not
// modify them.
type Listener interface {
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

// ErrStillOffered is a delete of a note whose Deletion is DeleteRefused.
var ErrStillOffered = errors.New("ink: the tablet still offers this note")

// ErrNotOffered is a Resync of a note the tablet it came from does not list on a link open now.
var ErrNotOffered = errors.New("ink: the note's tablet is not connected or does not list it")

// ErrSyncing is a page asked of a Digital Note that has no published log yet: its first records
// are still arriving from the tablet, and the note is heard as its log restarted when they are
// published.
var ErrSyncing = errors.New("ink: the note is syncing from its tablet")

// Status is everything Settings → Ink and the sidebar's Ink section show: the link as ink knows it,
// beside the sync setting and the notebooks held.
type Status struct {
	Enabled bool
	// Key is this Sieve's pairing key in groups of four, "" before Ink is first enabled.
	Key string
	// SieveID is the name the key gives this Sieve on the link.
	SieveID string
	ink.Status
	Companions []Companion
	Notes      []SyncedNote
	Live       LiveStatus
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
}

// noteRun is the notebook side of one session with a companion, from ink.Observer.Began to Ended.
type noteRun struct {
	companion string
	jobs      *syncJobs
	// descriptions sends the descriptions the companion's listings make due.
	descriptions *descriptionSender
	// listed is the companion having sent its first NOTES.
	listed bool
	// live is the companion having shown a note live.
	live bool
}

func (s *notebookService) LiveView() *LiveView { return s.view }

// attachNamer makes namer the namer that runs while the notebooks sync, and hears its events.
func (s *notebookService) attachNamer(namer *NoteNamer) {
	s.Subscribe(namer)
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	s.namer = namer
	if s.syncing {
		namer.start()
	}
}

// beingWritten is NoteNamer.beingWritten of the note in uuid; false while nothing names the notes.
func (s *notebookService) beingWritten(uuid string) (since uint32, writing bool) {
	s.syncMu.Lock()
	namer := s.namer
	s.syncMu.Unlock()
	if namer == nil {
		return 0, false
	}
	return namer.beingWritten(uuid)
}

// inkSettings is the ink settings as they stand now.
func (s *notebookService) inkSettings() domain.InkSettings { return s.settings.LoadSettings().Ink }

func (s *notebookService) StartSync() error {
	if !s.inkSettings().Enabled {
		return nil
	}
	key, err := s.ensureKey()
	if err != nil {
		return err
	}
	s.syncMu.Lock()
	if s.syncing {
		s.syncMu.Unlock()
		return nil
	}
	s.syncing = true
	if s.namer != nil {
		s.namer.start()
	}
	s.syncMu.Unlock()
	s.ink.Start(key, s.replicas, syncObserver{s})
	return nil
}

func (s *notebookService) StopSync() {
	s.syncMu.Lock()
	syncing, namer := s.syncing, s.namer
	s.syncing = false
	s.syncMu.Unlock()
	if !syncing {
		return
	}
	if namer != nil {
		namer.stop()
	}
	s.ink.Stop()
}

func (s *notebookService) SetSyncEnabled(on bool) error {
	if _, err := s.settings.UpdateSettings(func(settings *domain.Settings) { settings.Ink.Enabled = on }); err != nil {
		return err
	}
	if !on {
		s.StopSync()
		return nil
	}
	return s.StartSync()
}

func (s *notebookService) NewKey() error {
	key, err := link.NewKey()
	if err != nil {
		return err
	}
	if _, err := s.settings.UpdateSettings(func(settings *domain.Settings) { settings.Ink.Key = key.Text() }); err != nil {
		return err
	}
	s.syncMu.Lock()
	syncing := s.syncing
	s.syncMu.Unlock()
	if syncing {
		s.ink.Stop()
		s.ink.Start(key, s.replicas, syncObserver{s})
	}
	s.invalidate()
	return nil
}

func (s *notebookService) Subscribe(l Listener) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	feed := &listenerFeed{listener: l}
	s.feeds = append(s.feeds, feed)
	if live := s.live; live != (LiveNote{}) {
		feed.push(func(l Listener) { l.LiveChanged(live) })
	}
}

func (s *notebookService) Unsubscribe(l Listener) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	for i, f := range s.feeds {
		if f.listener == l {
			f.close()
			s.feeds = slices.Delete(s.feeds, i, i+1)
			return
		}
	}
}

func (s *notebookService) Status() Status {
	settings := s.inkSettings()
	st := Status{Enabled: settings.Enabled, Status: s.ink.Status()}
	if key, err := link.ParseKey(settings.Key); err == nil {
		st.Key, st.SieveID = key.Text(), key.SieveID()
	}
	var open []SyncedNote
	if s.session() != nil {
		open = s.replicas.Notes()
	}
	st.Notes, st.Companions = s.synced(open, st.Offered)
	st.Live = s.view.Status()
	return st
}

// session is the notebook side of the session running now; nil when none is.
func (s *notebookService) session() *noteRun {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	return s.run
}

func (s *notebookService) Notebook(uuid string) (NotebookMeta, error) {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return NotebookMeta{}, err
	}
	meta := nb.NotebookMeta()
	note := SyncedNote{UUID: uuid, Title: meta.Title(), Pages: len(nb.Entries()), Seq: meta.SyncedSeq(),
		Companion: meta.Companion(), Device: meta.Device().Name, Created: meta.Created()}
	if s.session() != nil {
		for _, open := range s.replicas.Notes() {
			if open.UUID == uuid {
				note = open
			}
		}
	}
	note.Name = meta.Titled(note.Title).Name()
	out := NotebookMeta{SyncedNote: note}
	if log, err := s.noteLog(uuid); err == nil && !note.Created.IsZero() {
		if start, ok := link.NewestStart(log); ok {
			out.WrittenAt = note.Created.Add(time.Duration(start) * time.Millisecond)
		}
	}
	out.Description, out.DescribedSeq, _ = meta.Description()
	out.DescribedBy, out.DescribedAt = domain.NewDocumentMeta(meta, func(map[string]string) {}).AiRun()
	return out, nil
}

func (s *notebookService) Live() LiveNote {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	return s.live
}

func (s *notebookService) ExportPage(uuid string, page int) ([]byte, error) {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return nil, err
	}
	var log []byte
	if asset, err := s.loadAsset(nb, StrokesKey); err == nil {
		log = asset.Body()
	}
	note := ReadStrokeBasedNote(uuid, log)
	if page < 0 || page >= note.PageCount() {
		return nil, fmt.Errorf("%w: %s has %d pages, not page %d", ErrNoSuchPage, uuid, note.PageCount(), page)
	}
	return note.ExportPage(page)
}

func (s *notebookService) OpenOnTabletJob(uuid, pageID string, answered func(ink.OpenResult, error)) services.JobDescriptor {
	name := s.noteName(uuid)
	if name == "" {
		name = "a notebook"
	}
	return services.JobDescriptor{
		Category:   SyncJobCategory,
		Meta:       domain.JobInfo{JobID: ident.New(), Label: "Opening " + name + " on the tablet", DocID: uuid},
		Work:       func() (any, error) { return s.OpenOnTablet(uuid, pageID) },
		OnFinished: func(result any) { answered(result.(ink.OpenResult), nil) },
		OnError:    func(err error) { answered(ink.OpenResult{}, err) },
	}
}

func (s *notebookService) OpenOnTablet(uuid, pageID string) (ink.OpenResult, error) {
	nb := s.notebookNow(uuid)
	if nb == nil {
		return ink.OpenResult{}, fmt.Errorf("%w: %s", ErrNoSuchNote, uuid)
	}
	meta := nb.NotebookMeta()
	companion := meta.Companion()
	note, err := link.ParseID(meta.SourceID())
	if err != nil || companion == "" {
		return ink.OpenResult{}, fmt.Errorf("%w: %s came from no companion", ErrNoSuchNote, uuid)
	}
	return s.ink.OpenNote(companion, note, s.pageOf(uuid, pageID)), nil
}

// pageOf is the page of notebook uuid that pageID names, the zero ID when
// pageID does not parse or the note has no such page now.
func (s *notebookService) pageOf(uuid, pageID string) link.ID {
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
func (s *notebookService) noteLog(uuid string) ([]byte, error) {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return nil, err
	}
	if s.session() != nil {
		if log, ok := s.replicas.log(uuid); ok {
			return log, nil
		}
	}
	if asset, err := s.loadAsset(nb, StrokesKey); err == nil {
		return asset.Body(), nil
	}
	return nil, nil
}

// pageLog is the log of page of notebook uuid as the published log stands now, and the key of that
// whole log, as noteLog would read it: from the open session's replica of it (NoteReplica.pageLog)
// when it has one, otherwise from the page logs (PageLogs.read) with nothing unwritten. False when
// either is false, or uuid names no notebook.
func (s *notebookService) pageLog(uuid string, page link.ID) (pageLogRead, bool) {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return pageLogRead{}, false
	}
	if s.session() != nil {
		if read, held, ok := s.replicas.pageLog(uuid, page); held {
			return read, ok
		}
	}
	return s.pageLogs.read(nb, page, nil)
}

// exists is nil when uuid names a notebook, and ErrNoSuchPage, as noteLog is, when it does not.
func (s *notebookService) exists(uuid string) error {
	_, err := s.digitalNote(uuid)
	return err
}

// stands is the seq the published log of notebook uuid is known to reach: its open replica's, as
// NoteReplicas.publishedSeq reads it, otherwise its .meta's note_synced_seq; false when no notebook
// is held there.
func (s *notebookService) stands(uuid string) (uint32, bool) {
	if s.session() != nil {
		if seq, ok := s.replicas.publishedSeq(uuid); ok {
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
func (s *notebookService) rewind(uuid string) error {
	return s.rewindTo(uuid, math.MaxUint32, syncRepair)
}

func (s *notebookService) Resync(uuid string) error {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return err
	}
	meta := nb.NotebookMeta()
	note, err := link.ParseID(meta.SourceID())
	if err != nil {
		return fmt.Errorf("%w: %s", ErrNotOffered, uuid)
	}
	if _, listed := s.ink.Listed(meta.Companion(), note); !listed {
		return fmt.Errorf("%w: %s", ErrNotOffered, uuid)
	}
	return s.rewindTo(uuid, 0, syncResync)
}

// rewindTo rewinds the replica of notebook uuid as NoteReplica.Rewind does to seq, and the note is
// heard as its log restarted. While a session with the tablet it came from runs, that session's
// replica is rewound and the tablet asked to send the note again from where it then stands, its
// refill a sync of kind; otherwise the rewind reaches the log and the .meta alone, and the next
// listing of the note catches it up. A uuid that names no notebook is ErrNoSuchPage.
func (s *notebookService) rewindTo(uuid string, seq uint32, kind syncKind) error {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return err
	}
	companion := nb.NotebookMeta().Companion()
	run := s.session()
	if run == nil || run.companion != companion {
		replicas := newNoteReplicas(s, s.staging, s.pageLogs, companion)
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
	note, _, err := s.replicas.Rewind(uuid, seq)
	if err != nil {
		return err
	}
	s.rewound(run, note, kind)
	if err := s.ink.Reopen(companion, note); err != nil && !errors.Is(err, link.ErrNotRunning) {
		return err
	}
	return nil
}

// rewound is the note's replica rewound in run, its refill a sync of kind: the sync waits for the
// note's HEAD and its log is heard as restarted. It may be called from any goroutine.
func (s *notebookService) rewound(run *noteRun, note link.ID, kind syncKind) {
	run.jobs.queue(note, kind)
	uuid, err := s.replicas.UUID(note)
	if err != nil {
		logger.Warn("ink: finding a rewound note's container", "note", note.String(), "err", err.Error())
	}
	if uuid == "" {
		return
	}
	s.publish(func(l Listener) { l.LogRestarted(uuid, note) })
	s.view.noteChanged(uuid)
	s.invalidateSoon()
}

// notebookNow is notebook uuid as it stands now, never saved as such: as its open replica holds it
// (NoteReplicas.notebookOf), otherwise as it is stored; nil when no notebook is held there.
func (s *notebookService) notebookNow(uuid string) *domain.Notebook {
	if uuid == "" {
		return nil
	}
	if s.session() != nil {
		if nb, ok := s.replicas.notebookOf(uuid); ok {
			return nb
		}
	}
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return nil
	}
	return nb
}

// updatePage applies edit to page of notebook uuid as it is stored now, through Update: a page the
// notebook does not hold is not edited, and an edit that changes nothing writes nothing. edit must
// be pure.
func (s *notebookService) updatePage(uuid string, page link.ID, edit func(*domain.SieveBlock)) error {
	_, err := s.Update(uuid, func(nb *domain.Notebook) { nb.EditPage(page.String(), edit) })
	return err
}

// storedPage is page of notebook uuid as it is stored now; false when the notebook does not hold
// it.
func (s *notebookService) storedPage(uuid string, page link.ID) (domain.SieveBlock, bool) {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return domain.SieveBlock{}, false
	}
	return nb.Page(page.String())
}

// noteName is what notebook uuid is called (domain.NotebookMeta.Name), its tablet's title read as
// notebookNow reads it; "" when no notebook is held there, or it has neither a name nor a title.
func (s *notebookService) noteName(uuid string) string {
	nb := s.notebookNow(uuid)
	if nb == nil {
		return ""
	}
	return nb.NotebookMeta().Titled(nb.Title()).Name()
}

// keepDescription keeps d as the description of notebook uuid as its log stood at seq, in its
// .meta, and then shows it as showMeta does. Its content file, and the title the tablet wrote in
// it, are not touched.
func (s *notebookService) keepDescription(uuid string, seq uint32, d domain.NoteMetadata) error {
	if _, err := s.writeNoteMeta(uuid, func() (*domain.Notebook, error) {
		return s.writeDescription(uuid, d, seq)
	}); err != nil {
		return err
	}
	s.showMeta(uuid)
	return nil
}

// renamed makes write, the write of a name given by hand to the .meta of notebook uuid, as
// writeNoteMeta makes a write, and shows what it wrote: a notebook left with no description is
// told to the namer, which names it when it is next due, the Live view is told when it mirrors the
// note, and the name is sent to the tablet as a description is (sendDescription).
func (s *notebookService) renamed(uuid string, write func() (*domain.Notebook, error)) (*domain.Notebook, error) {
	renamed, err := s.writeNoteMeta(uuid, write)
	if err != nil {
		return nil, err
	}
	s.syncMu.Lock()
	namer := s.namer
	s.syncMu.Unlock()
	if _, _, described := renamed.Description(); !described && namer != nil {
		namer.undescribed(uuid)
	}
	s.view.noteChanged(uuid)
	s.sendDescription(uuid)
	return renamed, nil
}

// showMeta shows what the .meta of notebook uuid holds now: every session tab of the note takes
// its name, the Live view is told when it mirrors the note, and its description is sent to the
// tablet as sendDescription sends it.
func (s *notebookService) showMeta(uuid string) {
	s.showName(uuid)
	s.view.noteChanged(uuid)
	s.sendDescription(uuid)
}

// showName gives every session tab of notebook uuid the name it is called by now, which a sync
// of its tablet's title may have changed.
func (s *notebookService) showName(uuid string) {
	if _, err := s.settings.RenameTabs(uuid, s.noteName(uuid)); err != nil {
		logger.Error("ink: renaming a named note's tabs", "container", uuid, "err", err.Error())
	}
}

// writeNoteMeta makes write, a write of the .meta of notebook uuid alone, and returns what it
// returns: under the open replica holding it, whose handle then holds what was written, when a
// session has one, otherwise directly.
func (s *notebookService) writeNoteMeta(uuid string, write func() (*domain.Notebook, error)) (*domain.Notebook, error) {
	if s.session() != nil {
		if written, held, err := s.replicas.writeMeta(uuid, write); held {
			return written, err
		}
	}
	return write()
}

// sendDescription sends META of notebook uuid through ink, and records the seq sent, when the
// tablet the note came from has offered the note on the link open now, and the note's stored
// description is unsent (domain.NotebookMeta.Unsent) and not past the head that tablet is known to
// hold (ink.InkService.KnownHead). META carries the description's fields, its title the name Sieve
// gave the note, empty for one NamedByTablet, its namedBy (link.NamedByUser for a name a person
// gave, link.NamedByAI for the describer's, empty with an empty title), and its seq, and nothing
// else.
func (s *notebookService) sendDescription(uuid string) {
	s.sending.Lock()
	defer s.sending.Unlock()
	m, companion, ready := s.descriptionToSend(uuid)
	if !ready {
		return
	}
	if head, offered := s.ink.KnownHead(companion, m.Note); !offered || m.AsOfSeq > head {
		return
	}
	if err := s.ink.SendMeta(companion, m); err != nil {
		logger.Info("ink: a note's description was not sent", "container", uuid, "err", err.Error())
		return
	}
	if _, err := s.writeNoteMeta(uuid, func() (*domain.Notebook, error) {
		return s.markSent(uuid, m.AsOfSeq)
	}); err != nil {
		logger.Error("ink: recording a sent description", "container", uuid, "err", err.Error())
	}
}

// descriptionToSend is the META of the description of notebook uuid that its tablet has not been
// sent, and the companion the notebook came from. It is ready only once the notebook as stored has
// reached the seq the description is of: who names the note is read from what its tablet wrote, and
// until a catch-up to that seq is stored that is not known. False as well when no notebook is held
// there, its description has been sent, or its tablet's id of it cannot be read.
func (s *notebookService) descriptionToSend(uuid string) (m link.Meta, companion string, ready bool) {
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

// sendDescriptions sends, as sendDescription does, the description of every note of companion
// whose stored description is unsent.
func (s *notebookService) sendDescriptions(companion string) {
	found, err := s.find(map[string]string{"note_companion": companion})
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

func (s *notebookService) Deletion(uuid string) (Deletion, error) {
	nb, err := s.digitalNote(uuid)
	if err != nil {
		return DeleteRefused, err
	}
	return s.deletion(nb.NotebookMeta()), nil
}

// deletion is what deleting the notebook whose .meta is meta means now, as the companion it came
// from offers it on the link open now (ink.InkService.Offering).
func (s *notebookService) deletion(meta domain.NotebookMeta) Deletion {
	source, _ := link.ParseID(meta.SourceID())
	switch s.ink.Offering(meta.Companion(), source) {
	case ink.NotConnected:
		return DeleteReturns
	case ink.Withdrawn:
		return DeleteLast
	default:
		return DeleteRefused
	}
}

// deleted makes remove, the removal of Sieve's copy of notebook uuid, once a session holding the
// note open has stopped writing it, and returns what remove returns; a removal that fails leaves
// the session writing the note as before. Nothing remembers the deletion: a note its companion
// still has is synced again whole at its next listing. A note whose Deletion is DeleteRefused is
// ErrStillOffered, and remove is not called.
func (s *notebookService) deleted(uuid string, remove func() error) error {
	nb, err := s.Load(uuid)
	if err != nil {
		return err
	}
	if s.deletion(nb.NotebookMeta()) == DeleteRefused {
		return fmt.Errorf("%w: %s", ErrStillOffered, uuid)
	}
	if s.session() != nil {
		restore := s.replicas.forget(uuid)
		if err := remove(); err != nil {
			restore()
			return err
		}
	} else if err := remove(); err != nil {
		return err
	}
	logger.Info("ink: deleted a note", "container", uuid)
	return nil
}

// liveEnded closes every session tab of the Live view uuid, which has ended.
func (s *notebookService) liveEnded(uuid string) {
	if _, err := s.settings.CloseTabs(func(t domain.Tab) bool { return t.ID == uuid }); err != nil {
		logger.Error("ink: closing the Live view's tabs", "err", err.Error())
	}
}

// digitalNote is notebook uuid as it is stored; a uuid that names no notebook, or one whose content
// file will not parse, is ErrNoSuchPage.
func (s *notebookService) digitalNote(uuid string) (*domain.Notebook, error) {
	nb, err := s.Load(uuid)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrNoSuchPage, uuid, err)
	}
	return nb, nil
}

// ensureKey is the key in settings, minted and saved when there is none. A key
// saved meanwhile by another caller is kept and answered instead of the one
// minted here.
func (s *notebookService) ensureKey() (link.Key, error) {
	if key, err := link.ParseKey(s.inkSettings().Key); err == nil {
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

// publish queues event for every listener.
func (s *notebookService) publish(event func(Listener)) {
	s.syncMu.Lock()
	feeds := append([]*listenerFeed(nil), s.feeds...)
	s.syncMu.Unlock()
	for _, f := range feeds {
		f.push(event)
	}
}

// invalidate tells the invalidator now.
func (s *notebookService) invalidate() {
	s.syncMu.Lock()
	s.invalidated = time.Now()
	s.syncMu.Unlock()
	if s.invalidator != nil {
		s.invalidator.InkChanged()
	}
}

// invalidateSoon tells the invalidator unless it was told within the throttle.
func (s *notebookService) invalidateSoon() {
	s.syncMu.Lock()
	due := time.Since(s.invalidated) >= s.throttle
	s.syncMu.Unlock()
	if due {
		s.invalidate()
	}
}

// synced lists the held Digital Notes by name and the companions they came from: each note in
// open as it stands there, every other from its .meta, absent from what its companion offered by
// offered (ink.Status.Offered).
func (s *notebookService) synced(open []SyncedNote, offered map[string]map[link.ID]bool) ([]SyncedNote, []Companion) {
	found, err := s.find(nil)
	if err != nil {
		logger.Error("ink: listing synced notes", "err", err.Error())
		return nil, nil
	}
	byUUID := map[string]SyncedNote{}
	for uuid, meta := range found {
		meta = meta.Lifted(func() (*domain.Notebook, error) { return s.Load(uuid) })
		found[uuid] = meta
		byUUID[uuid] = SyncedNote{UUID: uuid, Title: meta.Title(), Pages: meta.PageCount(), Seq: meta.SyncedSeq(),
			Companion: meta.Companion(), Device: meta.Device().Name, Whiteboard: meta.Whiteboard(),
			Type: meta.Type(), Period: meta.Period(), DeviceID: meta.Device().ID, Created: meta.Created()}
	}
	for _, n := range open {
		byUUID[n.UUID] = n
	}
	s.syncMu.Lock()
	unreadable := maps.Clone(s.unreadable)
	s.syncMu.Unlock()
	notes := make([]SyncedNote, 0, len(byUUID))
	for uuid, n := range byUUID {
		n.Name, n.NamedBy, n.NameFixed = found[uuid].Titled(n.Title).Name(), found[uuid].Titled(n.Title).NamedBy(), !found[uuid].Renamable()
		n.Deletion = s.deletion(found[uuid])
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

// syncObserver is the notebooks' side of every session ink runs: it keeps the notes in notebooks
// through the service's replicas, shows each sync as a job, sends the notes' descriptions, follows
// the note shown live and tells the service's listeners. Its calls come one at a time, on ink's
// loop goroutine.
type syncObserver struct{ s *notebookService }

var _ ink.Observer = syncObserver{}

// Began is a session with companion about to run: the replicas hold that companion's notes, and a
// held note of it may no longer be deleted.
func (o syncObserver) Began(companion string) {
	s := o.s
	s.replicas.begin(companion)
	run := &noteRun{companion: companion}
	run.jobs = newSyncJobs(s.jobs, func(note link.ID) (string, string) { return s.describe(companion, note) })
	run.descriptions = newDescriptionSender(func() { s.sendDescriptions(companion) })
	s.syncMu.Lock()
	s.run = run
	s.syncMu.Unlock()
	if held, err := s.find(map[string]string{"note_companion": companion}); err == nil && len(held) > 0 {
		s.invalidate()
	}
}

// Ended is the session over: every sync's job ends, the replicas are written and released, and
// nothing is live any more.
func (o syncObserver) Ended() {
	s := o.s
	run := s.session()
	if run == nil {
		return
	}
	run.jobs.finishAll()
	run.descriptions.end()
	if err := s.replicas.End(); err != nil {
		logger.Error("ink: ending a session's replicas", "err", err.Error())
	}
	s.syncMu.Lock()
	s.run = nil
	s.syncMu.Unlock()
	if run.live {
		s.syncMu.Lock()
		s.live = LiveNote{}
		s.syncMu.Unlock()
		s.view.follow(LiveNote{})
		s.publish(func(l Listener) { l.LiveChanged(LiveNote{}) })
	}
}

// describe is the container of note of companion and its name, as a sync's job shows them: the
// name Sieve gives the note once a container holds it, otherwise the title the companion listed it
// with. It may be called from any goroutine.
func (s *notebookService) describe(companion string, note link.ID) (string, string) {
	listed, _ := s.ink.Listed(companion, note)
	uuid, err := s.replicas.UUID(note)
	if err != nil || uuid == "" {
		return "", listed.Title
	}
	if name := s.noteName(uuid); name != "" {
		return uuid, name
	}
	return uuid, listed.Title
}

// Notes is a NOTES frame: every description newer than the one last sent is sent. The first
// queues a sync of every note past what the replicas hold.
func (o syncObserver) Notes(notes []link.NoteEntry) {
	s, run := o.s, o.s.session()
	run.descriptions.ask()
	if run.listed {
		return
	}
	run.listed = true
	for _, n := range notes {
		if have, err := s.replicas.Have(n.ID); err == nil && n.HeadSeq > have {
			run.jobs.queue(n.ID, syncCatchUp)
		}
	}
}

// Opened is a HEAD: a note behind what the companion holds is being synced.
func (o syncObserver) Opened(note link.ID, head, have uint32) {
	o.s.session().jobs.begin(note, head, have)
}

// Committed is a record appended to the note's replica: while the replica follows it is heard as
// committed at once; while it catches up it is heard when the catch-up is published (Done).
func (o syncObserver) Committed(note link.ID, rec link.Record) {
	s, run := o.s, o.s.session()
	uuid, err := s.replicas.UUID(note)
	if err != nil {
		logger.Warn("ink: finding a committed note's container", "note", note.String(), "err", err.Error())
	}
	live := s.Live()
	if live.Note == note && live.Container == "" && uuid != "" {
		o.Live(note, live.Page)
	}
	run.jobs.progress(note, rec.Seq, uuid)
	if !s.replicas.isFollowing(note) {
		return
	}
	s.publish(func(l Listener) { l.RecordCommitted(uuid, note, rec) })
	if rec.Op != link.OpStrokeAdd && rec.Op != link.OpStrokeRemove {
		s.showName(uuid)
		s.view.noteChanged(uuid)
		s.invalidateSoon()
	}
}

// Done is the note at its head, its replica settled: what the replica published is heard.
func (o syncObserver) Done(note link.ID, _ uint32, _ int) {
	o.s.session().jobs.finish(note)
	o.published(note)
	o.markUnreadable(note, false)
}

// published hands out what the note's replica published at its last Settle: a first log is
// heard as the log restarted, and records published onto a log as committed, in order.
func (o syncObserver) published(note link.ID) {
	s := o.s
	p, ok := s.replicas.takePublished(note)
	if !ok {
		return
	}
	uuid, err := s.replicas.UUID(note)
	if err != nil || uuid == "" {
		logger.Warn("ink: finding a published note's container", "note", note.String(), "err", fmt.Sprint(err))
		return
	}
	structural := p.First
	if p.First {
		s.publish(func(l Listener) { l.LogRestarted(uuid, note) })
	} else {
		for _, rec := range p.Records {
			s.publish(func(l Listener) { l.RecordCommitted(uuid, note, rec) })
			structural = structural || (rec.Op != link.OpStrokeAdd && rec.Op != link.OpStrokeRemove)
		}
	}
	if structural {
		s.showName(uuid)
		s.view.noteChanged(uuid)
		s.invalidateSoon()
	}
	// A description kept while these records were held and not yet stored can be sent now.
	s.sendDescription(uuid)
}

func (o syncObserver) Live(note, page link.ID) {
	s, run := o.s, o.s.session()
	live := LiveNote{Note: note, Page: page}
	if note != (link.ID{}) {
		uuid, err := s.replicas.UUID(note)
		if err != nil {
			logger.Warn("ink: finding the live note's container", "note", note.String(), "err", err.Error())
		}
		live.Container = uuid
	}
	run.live = note != (link.ID{})
	s.syncMu.Lock()
	same := s.live == live
	s.live = live
	s.syncMu.Unlock()
	if same {
		return
	}
	s.view.follow(live)
	s.publish(func(l Listener) { l.LiveChanged(live) })
}

// Rewound is the note's replica rewound by the session, which found it damaged: its refill is a
// repair, as rewound has it.
func (o syncObserver) Rewound(note link.ID, _ uint32) {
	o.s.rewound(o.s.session(), note, syncRepair)
}

// Parked is the note stopped at a record of an op this Sieve does not know: its sync is over, a
// catch-up under way stays staged as after a lost link, and Settings shows the note as needing a
// newer Sieve.
func (o syncObserver) Parked(note link.ID, seq uint32, op link.Op) {
	logger.Warn("ink: a note holds a record this Sieve does not understand; a newer Sieve is needed to sync it",
		"note", note.String(), "seq", seq, "op", op.String())
	o.s.session().jobs.finish(note)
	o.markUnreadable(note, true)
}

// markUnreadable records whether the container of note holds records this Sieve does not
// understand, and has the views of ink shown again when that changed.
func (o syncObserver) markUnreadable(note link.ID, unreadable bool) {
	s := o.s
	uuid, err := s.replicas.UUID(note)
	if err != nil || uuid == "" {
		return
	}
	s.syncMu.Lock()
	changed := s.unreadable[uuid] != unreadable
	if unreadable {
		s.unreadable[uuid] = true
	} else {
		delete(s.unreadable, uuid)
	}
	s.syncMu.Unlock()
	if changed {
		s.invalidateSoon()
	}
}

func (o syncObserver) Ink(records []link.LiveRecord) {
	o.s.publish(func(l Listener) { l.LiveInk(records) })
}

func (o syncObserver) Refused(note link.ID, reason string) {
	logger.Warn("ink: the companion refused a note", "note", note.String(), "reason", reason)
	if reason != link.RefuseAhead {
		o.s.session().jobs.finish(note)
	}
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
