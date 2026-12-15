package notebook

import (
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/ink"
	"sieve/sieve/ink/link"
	"sieve/sieve/services"
	"sieve/store"
)

// MaxNotebookNameBytes is the longest name a notebook may be given: the longest
// META carries to its tablet (docs/ink-contract.md §7.3).
const MaxNotebookNameBytes = 512

// ErrNotebookNameTooLong is a notebook given a name longer than
// MaxNotebookNameBytes.
var ErrNotebookNameTooLong = fmt.Errorf("a notebook's name is at most %d bytes", MaxNotebookNameBytes)

// ErrNotebookNamedByTablet is a rename of a notebook its tablet names
// (domain.Notebook.Renamable).
var ErrNotebookNamedByTablet = errors.New("the notebook is named by its tablet")

// ContainerChangeListener is told that a container changed behind whoever holds
// it open, so that an open session adopts what the container's owner now holds.
// editor.EditorService implements it.
type ContainerChangeListener interface {
	Refresh(uuid string) error
}

// NotebookService owns every notebook: every store.TypeNotebook storable. It is to a domain.Notebook
// what services.ChatService is to a domain.Chat, and the one writer of a notebook's files: its .meta,
// which holds its facts, and its content file, which holds its pages. A notebook is born in
// domain.DigitalInk and may be moved to any of domain.NotebookCategories.
//
// As a services.ContainerService: New makes nothing, since a notebook is made on the tablet it is
// written on and synced in, so every kind is services.ErrNotMadeHere. Rename gives the notebook a name,
// trimmed, by hand, in its .meta alone, under the replica of the session holding the notebook open
// when one does: a description then keeps it, the namer and the Live view are told, and it is sent
// to the tablet again (META, through ink.InkService). A blank name hands naming back: the notebook is
// called by its tablet's title, when that is marked a person's, and holds a description of no seq, so
// it is described when next due, and what is next described is sent. A name longer than
// MaxNotebookNameBytes is ErrNotebookNameTooLong, a notebook that is not Renamable (a diary)
// ErrNotebookNamedByTablet. Delete removes the notebook, its history and its assets, once the session
// holding it open has stopped writing it; it is ErrStillOffered, and nothing is removed, while its
// Deletion is DeleteRefused. The removal runs apart from every write, so a write that started first
// finishes before the notebook goes and one that starts after finds no notebook. A uuid naming no
// notebook is domain.ErrNotNotebook to every verb that takes one.
//
// It tells its services.ContainerEvents of each write: a write of the content file as saved, and as
// updated too when the .meta it writes with it changes more than the store's own stamps; a write of
// the .meta alone and a create as updated; a delete as deleted. Its ContainerChangeListener hears each
// successful save, each Update that writes and each .meta verb.
//
// Every notebook is read in the shape it has now (domain.NotebookMigrator): its facts in its .meta,
// and each page's transcription in its job status. One stored in an older shape is migrated as it is
// read, and written in that shape at its next write, or by MigrateStored.
//
// It keeps the notebooks in step with the tablets they are written on, through ink.InkService:
// while sync is enabled in settings and started, every session ink runs keeps its companion's notes
// in notebooks (NoteReplicas), shows each sync as a job, sends each note's description to its
// tablet, and follows the note shown live in the Live view. Its Listeners hear what those sessions
// do to the notebooks, and its Invalidator what the views of notebooks show apart from a write.
//
// As a domain.Lifecycle it is the sync: Start starts ink when sync is enabled in settings, minting
// the pairing key if there is none, and does nothing when sync is disabled or already started; Stop
// stops ink, and returns once the open session's replicas are written. A naming job already running
// finishes and keeps what it finds.
//
// The setters are wiring: each must be called before the service is shared.
type NotebookService interface {
	services.ContainerService
	domain.Lifecycle
	// SetEvents registers who hears each write; nil hears nothing.
	SetEvents(events services.ContainerEvents)
	// SetChangeListener registers who is told each notebook a write changed, and that the Live view's
	// node changed.
	SetChangeListener(l ContainerChangeListener)
	// SetPageJobs registers what runs the pages' transcription jobs (Transcripts); it does nothing
	// when nothing transcribes the pages.
	SetPageJobs(jobs PageJobs)

	// SetSyncEnabled saves the setting and starts or stops sync to match. Enabling mints the key the
	// first time.
	SetSyncEnabled(on bool) error
	// NewKey replaces this Sieve's pairing key, so every paired companion must be paired again, and,
	// while sync is started, starts ink again with it, so the next link proves the new key.
	NewKey() error
	// Status is the sync as Settings → Ink and the sidebar show it.
	Status() Status
	// Subscribe adds l, which must be comparable, to the listeners; it hears events from now on, first
	// of them LiveChanged for the note live now when one is.
	Subscribe(l Listener)
	// Unsubscribe removes l. A call already running finishes; nothing queued for l is delivered.
	Unsubscribe(l Listener)
	// Live is the note and page a companion shows as being written now; the zero LiveNote when none
	// is. Listeners hear each change as LiveChanged after it has happened.
	Live() LiveNote
	// Notebook is notebook uuid as the Meta panel shows it. A uuid that names no notebook is
	// ErrNoSuchPage.
	Notebook(uuid string) (NotebookMeta, error)
	// OpenOnTablet asks the tablet notebook uuid came from to open it at the page pageID names
	// (ink.InkService.OpenNote) and answers what came of it, in words naming the tablet. pageID is a page id as the note's pages
	// list it; "", or one that does not parse or is not one of the note's pages, is sent as the nil
	// page id, leaving the page to the tablet. The tablet must be connected now: nothing is queued for
	// a later session. A uuid that names no notebook from a companion is ErrNoSuchNote. It may be
	// called from any goroutine and never holds up the session.
	OpenOnTablet(uuid, pageID string) (Opening, error)
	// Resync sets the log of notebook uuid aside and syncs it again from its first record. The tablet
	// it came from must be connected now and list the note: otherwise it is ErrNotOffered and nothing
	// changes. A uuid that names no notebook is ErrNoSuchPage.
	Resync(uuid string) error
	// Deletion is whether Sieve's copy of notebook uuid may be deleted now, and what its deletion
	// means. A uuid that names no notebook is ErrNoSuchPage.
	Deletion(uuid string) (Deletion, error)
	// DiaryToday is the address where the diary of the device deviceID opens today, or for "" the
	// diary whose newest chunk is the newest held (Status.Diary): its Chunk for today, at the last
	// of its pages named today's date (YYYY-MM-DD), else at its last page; the chunk alone when it
	// has no pages. No such diary, or one with no chunks, is ErrNoSuchPage.
	DiaryToday(deviceID string) (string, error)
	// LiveNote is the uuid of the notebook the Live view mirrors; "" when it mirrors none.
	LiveNote() string
	// InkPage answers page pageID of notebook uuid, or for the Live view's uuid of the notebook it
	// mirrors, and holds that notebook's note open for uuid's view until ReleaseInk: the ink events
	// of a note held are told for the views holding it (InkEvents). renderer, the version of the
	// asker's ink renderer, asks for the drawing that renderer kept of the page as the note stands,
	// when there is one. A page refused is a *PageRefused: its Reason is RefusalSyncing while
	// the note has no published log yet.
	InkPage(uuid, pageID, renderer string) (InkPageAnswer, error)
	// KeepDrawing keeps drawing, an SVG document made at key (InkPageAnswer.Key) of page pageID of
	// notebook uuid, for the renderer it names, while the note is held open and still stands at key;
	// otherwise it keeps nothing. The Live view keeps none.
	KeepDrawing(uuid, pageID, key, drawing string)
	// PageViewed hands page pageID of notebook uuid to the page transcripts as looked at; what comes
	// of it is logged.
	PageViewed(uuid, pageID string)
	// ReleaseInk is the view of uuid, a notebook or the Live view, no longer holding any note open.
	ReleaseInk(uuid string)
	// PageDrawn hands drawing, the page's answer to the drawing asked of it under request, to the
	// drawer waiting for it (PageDrawer.Drawn). An answer nothing waits for is refused.
	PageDrawn(request string, drawing DrawnPage) error
	// ReconcileJob is PageLogs.ReconcileJob of the notebooks' page logs.
	ReconcileJob() services.JobDescriptor

	// Load returns notebook uuid, its facts in its .meta. A notebook whose body will not parse is an
	// error other than domain.ErrNotNotebook, so a broken file never reads as a missing one.
	Load(uuid string) (*domain.Notebook, error)
	// Update applies edit to notebook uuid as it is stored now, migrated, and writes what edit
	// changed. Update and every other write of a notebook run one at a time and each starts from
	// what is stored, so no caller loses what another wrote.
	//
	// edit may change the notebook's pages and set its facts (domain.Notebook.SetFacts). An edit that
	// changes neither writes nothing, moves no version and tells nobody. Otherwise the content file is
	// written, with the .meta, bumping the version, when the pages it encodes differ from the file
	// stored, as they do for a notebook still stored with its facts beside its pages; and the .meta
	// alone is written, moving no version, when they do not.
	//
	// edit must be pure: it reads and writes the notebook it is given, calls no service and takes no
	// lock. Whatever it needs, a page's key included, is worked out before the call.
	Update(uuid string, edit func(*domain.Notebook)) (*domain.Notebook, error)
	// MigrateStored writes once, content file and .meta together, every notebook stored in an older
	// shape — its content file holding its facts beside its pages, or a page holding the state of its
	// transcription in attrs of its own — as domain.NotebookMigrator reads it; a notebook already in
	// the shape it is read in is not touched. It logs each notebook it migrates and each it could not,
	// and goes on to the next; it returns how many it migrated. It tells nobody.
	MigrateStored() int

	// Source is the Router's source for the notebooks.
	Source() *Notebooks
	// LiveView is the Live view, the Router's source for its uuid.
	LiveView() *LiveView
	// PageKind is the processor of kind ink-page, its pages transcribed by Transcripts.
	PageKind() InkPageKind
	// Images keeps the images of the notes' pages.
	Images() *PageImages
	// Namer names the notes; nil when the service was given no describer.
	Namer() *NoteNamer
	// Transcripts transcribes the notes' pages; nil when the service was given no transcriber.
	Transcripts() *PageTranscripts
	// Drawings keeps the drawings views make of the notes' pages.
	Drawings() *PageDrawings
}

var _ NotebookService = (*notebookService)(nil)

// notebookService is the NotebookService over a store.
type notebookService struct {
	store  store.Store
	format *block.NotebookCodec
	// registry is the processors of the library, through which every page is read.
	registry *block.Registry
	listener ContainerChangeListener
	events   services.ContainerEvents
	// writes is held while save, Update, editMeta, MigrateStored or a write built
	// on them reads a notebook's stored files and writes them.
	writes sync.Mutex

	ink         ink.InkService
	settings    services.StateService
	staging     *NoteStaging
	pageLogs    *PageLogs
	jobs        *services.JobTracker
	invalidator Invalidator
	// replicas keeps the notes of the companion of the session running now (noteRun).
	replicas *NoteReplicas
	view     *LiveView
	source   *Notebooks
	images   *PageImages
	drawings *PageDrawings
	// stream carries the ink of the notes views hold open to the InkEvents.
	stream *inkStream
	// transcripts transcribes the pages; nil when nothing does.
	transcripts *PageTranscripts
	throttle    time.Duration
	// sending is held while a note's description is sent to the tablet and recorded as sent.
	sending sync.Mutex

	syncMu  sync.Mutex
	syncing bool
	run     *noteRun
	// live is the note a session's companion shows as being written now; the zero LiveNote when none.
	live  LiveNote
	feeds []*listenerFeed
	// namer names the notes while the notebooks sync; nil when nothing names them.
	namer *NoteNamer
	// unreadable are the notebooks whose note a session parked, until a later session brings that
	// note to its DONE.
	unreadable  map[string]bool
	invalidated time.Time
}

// Wiring is what NewNotebookService builds the service and its parts over, beside the store.
type Wiring struct {
	// Format reads and writes a notebook's content file.
	Format *block.NotebookCodec
	// Registry is the processors of the library, through which every page, and every block a
	// transcript's text is parsed into, is read.
	Registry *block.Registry
	// Ink syncs the notebooks with their tablets.
	Ink ink.InkService
	// Settings keeps the sync setting and the pairing key.
	Settings services.StateService
	// Jobs shows each sync as a job; nil shows none.
	Jobs *services.JobTracker
	// Staging stages the catch-ups.
	Staging *NoteStaging
	// Invalidator is told every change the views of notebooks show apart from a write; nil is told
	// nothing.
	Invalidator Invalidator
	// Drawer draws the pages' images; nil is nothing connected that can draw.
	Drawer PageDrawer
	// Describer describes the notes for the namer, whose jobs run on Engine; a nil Describer names
	// none.
	Describer NoteDescriber
	Engine    *services.JobEngine
	// Transcriber transcribes the pages; a nil Transcriber transcribes none.
	Transcriber PageTranscriber
	// Diagrams draws a transcript's PlantUML diagrams; nil leaves them undrawn.
	Diagrams DiagramDrawer
	// Assets keeps the SVGs of a page held in a document.
	Assets DocumentAssets
	// InkEvents hears the ink of every note a view holds open; nil hears nothing.
	InkEvents InkEvents
}

// NewNotebookService prepares domain.DigitalInk and builds the service over st and w, with its
// parts: the page logs, the replicas, the Live view, the Router's source, the page images and
// drawings, and, as w gives what they need, the namer and the page transcripts. The namer hands
// each settled note to the transcripts.
func NewNotebookService(st store.Store, w Wiring) (NotebookService, error) {
	if err := st.PrepareCategory(domain.DigitalInk); err != nil {
		return nil, err
	}
	s := &notebookService{store: st, format: w.Format, registry: w.Registry, events: services.SilentEvents{},
		ink: w.Ink, settings: w.Settings, staging: w.Staging, jobs: w.Jobs, invalidator: w.Invalidator,
		throttle: time.Second, unreadable: map[string]bool{}}
	s.pageLogs = newPageLogs(s)
	s.replicas = newNoteReplicas(s, w.Staging, s.pageLogs, "")
	s.view = newLiveView(s)
	s.source = newNotebooks(s)
	s.images = newPageImages(s, w.Drawer)
	s.drawings = newPageDrawings(s)
	s.stream = newInkStream(s, w.InkEvents, newOpenNotes(s), s.drawings, s.view.UUID())
	s.Subscribe(s.stream)
	if w.Transcriber != nil {
		s.transcripts = newPageTranscripts(s, s.images, w.Transcriber, w.Diagrams, block.NewDocumentCodec(w.Registry), nil, w.Assets)
	}
	if w.Describer != nil {
		namer := newNoteNamer(s, s.images, w.Describer, w.Engine)
		if s.transcripts != nil {
			namer.OnSettled(s.transcripts)
		}
	}
	return s, nil
}

func (s *notebookService) SetPageJobs(jobs PageJobs) {
	if s.transcripts != nil {
		s.transcripts.jobs = jobs
	}
}

func (s *notebookService) Source() *Notebooks { return s.source }

func (s *notebookService) PageKind() InkPageKind {
	return NewInkPageKind(s.registry).transcribedBy(s.transcripts)
}

func (s *notebookService) Images() *PageImages { return s.images }

func (s *notebookService) Namer() *NoteNamer {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	return s.namer
}

func (s *notebookService) Transcripts() *PageTranscripts { return s.transcripts }

func (s *notebookService) Drawings() *PageDrawings { return s.drawings }

func (s *notebookService) InkPage(uuid, pageID, renderer string) (InkPageAnswer, error) {
	return s.stream.answerPage(uuid, pageID, renderer)
}

func (s *notebookService) KeepDrawing(uuid, pageID, key, drawing string) {
	s.stream.keepDrawing(uuid, pageID, key, drawing)
}

func (s *notebookService) PageViewed(uuid, pageID string) {
	if s.transcripts == nil {
		return
	}
	page, err := link.ParseID(pageID)
	if err == nil {
		err = s.transcripts.PageViewed(uuid, page)
	}
	if err != nil {
		logger.Warn("ink: a page looked at", "container", uuid, "page", pageID, "err", err.Error())
	}
}

func (s *notebookService) ReleaseInk(uuid string) { s.stream.release(uuid) }

func (s *notebookService) PageDrawn(request string, drawing DrawnPage) error {
	return s.images.Drawn(request, drawing)
}

func (s *notebookService) ReconcileJob() services.JobDescriptor { return s.pageLogs.ReconcileJob() }

func (s *notebookService) SetEvents(events services.ContainerEvents) {
	if events == nil {
		events = services.SilentEvents{}
	}
	s.events = events
}

func (s *notebookService) SetChangeListener(l ContainerChangeListener) {
	s.listener = l
	s.view.setListener(l)
}

func (s *notebookService) New(kind domain.ContainerKind) (domain.Container, error) {
	return nil, fmt.Errorf("%w: a notebook is made on the tablet it is written in", services.ErrNotMadeHere)
}

// create makes a new notebook with no pages, in domain.DigitalInk. Its uuid is minted here and
// handed to facts, which returns the notebook's facts as .meta values (domain.NotebookFacts.Meta).
// Its .meta holds its uuid, those facts and the counts of its pages (domain.Notebook.PageCounts).
func (s *notebookService) create(facts func(uuid string) map[string]string) (*domain.Notebook, error) {
	id := ident.New()
	body, err := s.format.Encode(nil)
	if err != nil {
		return nil, fmt.Errorf("notebook: create: %w", err)
	}
	meta := map[string]string{}
	maps.Copy(meta, facts(id))
	maps.Copy(meta, domain.NewNotebook(nil, nil, nil).PageCounts())
	meta["uuid"] = id
	ms, err := s.store.CreateTyped(domain.DigitalInk, id, store.TypeNotebook, meta, body)
	if err != nil {
		return nil, fmt.Errorf("notebook: create: %w", err)
	}
	nb, err := s.open(ms)
	if err != nil {
		return nil, err
	}
	s.events.ContainerUpdated(id, domain.ChangeMeta, true)
	return nb, nil
}

func (s *notebookService) Load(uuid string) (*domain.Notebook, error) {
	ms, err := s.stored(uuid)
	if err != nil {
		return nil, err
	}
	return s.open(ms)
}

// save writes nb's pages as its content file and its .meta, bumping the version and writing a
// snapshot where the notebook's category keeps history (domain.DigitalInk keeps none). The .meta
// written is the notebook's .meta as stored now, migrated, with the facts nb set
// (domain.Notebook.SetFacts, as domain.NotebookMeta.Laid lays them: a changed title takes the name
// back for the tablet) and the counts of its pages laid over it: what a .meta verb wrote after nb
// was loaded is kept, and nb's own .meta gives only the version it was loaded at. It returns the
// new notebook; nb is stale. store.ErrStaleStorable is surfaced.
func (s *notebookService) save(nb *domain.Notebook) (*domain.Notebook, error) {
	saved, wrote, err := s.saveUntold(nb)
	if err != nil {
		return nil, err
	}
	s.told(saved, wrote)
	return saved, nil
}

// saveUntold is save without telling anyone, and what it wrote.
func (s *notebookService) saveUntold(nb *domain.Notebook) (*domain.Notebook, notebookWrite, error) {
	body, err := s.format.Encode(nb.Entries())
	if err != nil {
		return nil, notebookWrite{}, fmt.Errorf("notebook %s: save: %w", nb.UUID(), err)
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	ms := nb.Storable()
	meta := nb.NotebookMeta()
	var storedMeta map[string]string
	if stored, err := s.stored(nb.UUID()); err == nil {
		storedMeta = maps.Clone(stored.Meta())
		meta = maps.Clone(stored.Meta())
		if current, err := s.open(stored); err == nil {
			meta = current.NotebookMeta()
		}
		meta["version"] = ms.Meta()["version"]
	}
	meta = domain.NotebookMeta(meta).Laid(nb.FactsSet())
	maps.Copy(meta, nb.PageCounts())
	ms.SetMeta(meta)
	ms.SetBody(body)
	return s.written(ms, nb.UUID(), storedMeta)
}

// notebookWrite is what a write of a notebook wrote: its content file (with its
// .meta), and its .meta changed beyond the store's own stamps.
type notebookWrite struct {
	content, meta bool
}

// told tells what was written of nb: the change listener first, so that the
// session open on it has adopted the write before the events tell anyone to
// read it again.
func (s *notebookService) told(nb *domain.Notebook, wrote notebookWrite) {
	if wrote.content || wrote.meta {
		s.tell(nb.UUID())
	}
	if wrote.content {
		s.events.ContainerUpdated(nb.UUID(), domain.ChangeContent, false)
		s.events.ContainerUpdated(nb.UUID(), domain.ChangeState, false)
	}
	if wrote.meta {
		s.events.ContainerUpdated(nb.UUID(), domain.ChangeMeta, false)
	}
}

// written writes ms, content file and .meta, bumping its version, and says what
// it wrote against storedMeta, the .meta stored before. The caller holds writes.
func (s *notebookService) written(ms store.MetaStorable, uuid string, storedMeta map[string]string) (*domain.Notebook, notebookWrite, error) {
	was := domain.NewDocumentMeta(ms.Meta(), nil).Version()
	saved, err := s.write(ms, uuid)
	if err != nil {
		return nil, notebookWrite{}, err
	}
	wrote := notebookWrite{content: saved.Version() != was}
	wrote.meta = wrote.content && s.metaChanged(storedMeta, saved.Storable().Meta())
	return saved, wrote, nil
}

// metaChanged reports whether after differs from before beyond the keys the
// store stamps on a content write.
func (s *notebookService) metaChanged(before, after map[string]string) bool {
	stamped := func(k string) bool { return k == "version" || k == "modified" || k == store.MetaKeyContentHash }
	for k, v := range after {
		if !stamped(k) && before[k] != v {
			return true
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok && !stamped(k) {
			return true
		}
	}
	return false
}

func (s *notebookService) Update(uuid string, edit func(*domain.Notebook)) (*domain.Notebook, error) {
	updated, wrote, err := s.update(uuid, edit)
	if err != nil {
		return nil, err
	}
	s.told(updated, wrote)
	return updated, nil
}

// update is Update without telling anyone, and what it wrote: nothing when edit
// changed nothing.
func (s *notebookService) update(uuid string, edit func(*domain.Notebook)) (*domain.Notebook, notebookWrite, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	ms, err := s.stored(uuid)
	if err != nil {
		return nil, notebookWrite{}, err
	}
	storedMeta, storedBody := maps.Clone(ms.Meta()), ms.Body()
	current, err := s.open(ms)
	if err != nil {
		return nil, notebookWrite{}, err
	}
	before, err := s.format.Encode(current.Entries())
	if err != nil {
		return nil, notebookWrite{}, fmt.Errorf("notebook %s: update: %w", uuid, err)
	}
	was := current.NotebookMeta()
	edit(current)
	body, err := s.format.Encode(current.Entries())
	if err != nil {
		return nil, notebookWrite{}, fmt.Errorf("notebook %s: update: %w", uuid, err)
	}
	meta := current.NotebookMeta()
	if string(body) == string(before) && maps.Equal(meta, was) {
		return current, notebookWrite{}, nil
	}
	if string(body) != string(storedBody) {
		maps.Copy(meta, current.PageCounts())
		ms.SetMeta(meta)
		ms.SetBody(body)
		return s.written(ms, uuid, storedMeta)
	}
	if maps.Equal(meta, storedMeta) {
		return current, notebookWrite{}, nil
	}
	ms.SetMeta(meta)
	written, err := s.writeMeta(ms, uuid)
	if err != nil {
		return nil, notebookWrite{}, err
	}
	return written, notebookWrite{meta: true}, nil
}

// write saves ms, bumping its version, and opens what was saved. The caller
// holds writes.
func (s *notebookService) write(ms store.MetaStorable, uuid string) (*domain.Notebook, error) {
	saved, err := s.store.Save(ms)
	if err != nil {
		return nil, fmt.Errorf("notebook %s: save: %w", uuid, err)
	}
	savedMS, ok := saved.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("notebook %s: save: not MetaStorable", uuid)
	}
	return s.open(savedMS)
}

// writeMeta saves ms's .meta alone, moving no version, and opens the notebook as
// stored after the write. The caller holds writes.
func (s *notebookService) writeMeta(ms store.MetaStorable, uuid string) (*domain.Notebook, error) {
	if _, err := s.store.SaveMeta(ms); err != nil {
		return nil, fmt.Errorf("notebook %s: save meta: %w", uuid, err)
	}
	reloaded, err := s.store.Load(ms.Category(), uuid)
	if err != nil {
		return nil, fmt.Errorf("notebook %s: save meta: %w", uuid, err)
	}
	reloadedMS, ok := reloaded.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("%w: %s", domain.ErrNotNotebook, uuid)
	}
	return s.open(reloadedMS)
}

// editMeta applies edit to the .meta of notebook uuid as it is stored now,
// migrated, and writes the .meta alone: the content file is not encoded, the
// version does not move and no snapshot is written. save, Update and editMeta run
// one at a time and each starts from the stored .meta, so none loses what
// another wrote. edit must not set the keys the store writes or the notebook's
// facts. Every .meta verb is built on it. It returns the notebook as stored
// after the write; a uuid naming no notebook is domain.ErrNotNotebook. The
// listener hears it as it hears a Save.
func (s *notebookService) editMeta(uuid string, edit func(domain.DocumentMeta)) (*domain.Notebook, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	ms, err := s.stored(uuid)
	if err != nil {
		return nil, err
	}
	current, err := s.open(ms)
	if err != nil {
		return nil, err
	}
	meta := current.NotebookMeta()
	edit(domain.NewDocumentMeta(meta, func(map[string]string) {}))
	ms.SetMeta(meta)
	saved, err := s.writeMeta(ms, uuid)
	if err != nil {
		return nil, err
	}
	s.told(saved, notebookWrite{meta: true})
	return saved, nil
}

// writeDescription keeps d as the description of notebook uuid as its tablet's log stood at seq, in
// its .meta alone, keeping its name when who names it is Kept (domain.NamedBy.Kept: a person or its
// tablet). It returns the notebook as stored after the write.
func (s *notebookService) writeDescription(uuid string, d domain.NoteMetadata, seq uint32) (*domain.Notebook, error) {
	return s.editMeta(uuid, func(m domain.DocumentMeta) {
		d.WriteTo(m, domain.NotebookMeta(m.All()).NamedBy().Kept(), uint64(seq))
	})
}

func (s *notebookService) Rename(uuid, name string) (domain.Container, error) {
	name = strings.TrimSpace(name)
	if len(name) > MaxNotebookNameBytes {
		return nil, fmt.Errorf("%w: %d bytes", ErrNotebookNameTooLong, len(name))
	}
	nb, err := s.Load(uuid)
	if err != nil {
		return nil, err
	}
	if !nb.Renamable() {
		return nil, fmt.Errorf("%w: %s", ErrNotebookNamedByTablet, uuid)
	}
	renamed, err := s.renamed(uuid, func() (*domain.Notebook, error) {
		return s.editMeta(uuid, func(m domain.DocumentMeta) {
			m.SetDisplayName(name)
			all := m.All()
			delete(all, domain.MetaKeySentSeq)
			if name != "" {
				all[domain.MetaKeyNamedBy] = string(domain.NamedByHand)
				return
			}
			delete(all, domain.MetaKeyNamedBy)
			delete(all, domain.MetaKeyDescribed)
		})
	})
	if err != nil {
		return nil, err
	}
	return renamed, nil
}

// markSent records in the .meta of notebook uuid alone that the description of its tablet's log
// to seq was sent to the tablet. It returns the notebook as stored after the write.
func (s *notebookService) markSent(uuid string, seq uint32) (*domain.Notebook, error) {
	return s.editMeta(uuid, func(m domain.DocumentMeta) {
		m.All()[domain.MetaKeySentSeq] = strconv.FormatUint(uint64(seq), 10)
	})
}

// find returns, keyed by uuid, the .meta of every notebook whose .meta holds each of face's
// fields with the same value, in any of the categories a notebook can be in and at any folder
// depth. It reads .meta only and parses no body, so a notebook whose body will not parse is still
// found.
func (s *notebookService) find(face map[string]string) (map[string]domain.NotebookMeta, error) {
	listed, err := s.store.ListFrom(domain.NotebookCategories, "")
	if err != nil {
		return nil, fmt.Errorf("notebook: find: %w", err)
	}
	found := map[string]domain.NotebookMeta{}
	for _, ms := range s.listed(listed) {
		if s.shows(ms.Meta(), face) {
			found[ms.Key()] = maps.Clone(ms.Meta())
		}
	}
	return found, nil
}

// shows reports whether meta holds every field of face with the same value.
func (s *notebookService) shows(meta, face map[string]string) bool {
	for k, v := range face {
		if got, ok := meta[k]; !ok || got != v {
			return false
		}
	}
	return true
}

func (s *notebookService) Delete(uuid string) error {
	return s.deleted(uuid, func() error { return s.remove(uuid) })
}

// remove removes notebook uuid, its history and its assets, apart from every write, and tells it.
func (s *notebookService) remove(uuid string) error {
	s.writes.Lock()
	ms, err := s.stored(uuid)
	if err == nil {
		err = s.store.Delete(ms)
	}
	s.writes.Unlock()
	if err != nil {
		return err
	}
	s.events.ContainerDeleted(uuid, domain.NotebookKind)
	return nil
}

// saveAsset keeps data as a file beside the notebook, replacing any file of the same key. The
// notebook's version does not move.
func (s *notebookService) saveAsset(nb *domain.Notebook, assetKey string, data []byte) (store.AssetStorable, error) {
	return store.OwnedAssets{Store: s.store}.Save(nb.Storable(), assetKey, data)
}

// appendAsset appends data to a file beside the notebook, creating it when absent, without
// reading or rewriting what the file already holds. The notebook's version does not move.
func (s *notebookService) appendAsset(nb *domain.Notebook, assetKey string, data []byte) (store.AssetStorable, error) {
	return store.OwnedAssets{Store: s.store}.Append(nb.Storable(), assetKey, data)
}

// loadAsset reads a file the notebook keeps.
func (s *notebookService) loadAsset(nb *domain.Notebook, assetKey string) (store.AssetStorable, error) {
	return s.store.LoadAsset(nb.Storable().Category(), nb.UUID(), assetKey)
}

// deleteAsset removes a file the notebook keeps. nb's Assets list is stale afterwards; Load again
// to read it.
func (s *notebookService) deleteAsset(nb *domain.Notebook, assetKey string) error {
	return s.store.DeleteAsset(nb.Storable().Category(), nb.UUID(), assetKey)
}

// stored is the storable of notebook uuid as the store holds it now; a uuid
// naming no notebook is domain.ErrNotNotebook, saying what uuid names instead
// when it names a storable of another type.
func (s *notebookService) stored(uuid string) (store.MetaStorable, error) {
	storable, err := s.store.LoadByUUID(uuid)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", domain.ErrNotNotebook, uuid, err)
	}
	ms, ok := storable.(store.MetaStorable)
	if !ok {
		return nil, fmt.Errorf("%w: %s", domain.ErrNotNotebook, uuid)
	}
	if !s.owns(ms) {
		return nil, fmt.Errorf("%w: %s is a %s", domain.ErrNotNotebook, uuid, ms.Type())
	}
	return ms, nil
}

// owns reports whether ms is a notebook: a store.TypeNotebook storable.
func (s *notebookService) owns(ms store.MetaStorable) bool {
	return ms.Type() == store.TypeNotebook
}

// tell tells the listener that notebook uuid changed.
func (s *notebookService) tell(uuid string) {
	if s.listener == nil {
		return
	}
	if err := s.listener.Refresh(uuid); err != nil {
		logger.Warn("notebook: listener could not reload", "uuid", uuid, "err", err)
	}
}

func (s *notebookService) MigrateStored() int {
	listed, err := s.store.ListFrom(domain.NotebookCategories, "")
	if err != nil {
		logger.Error("notebook: listing notebooks to migrate", "err", err.Error())
		return 0
	}
	migrated := 0
	for _, ms := range s.listed(listed) {
		done, err := s.migrateStored(ms.Key())
		if err != nil {
			logger.Error("notebook: could not migrate a notebook", "uuid", ms.Key(), "err", err.Error())
			continue
		}
		if done {
			logger.Info("notebook: migrated to the shape it is read in", "uuid", ms.Key())
			migrated++
		}
	}
	return migrated
}

// migrateStored writes notebook uuid, its .meta and then its content file, when
// it is stored in an older shape; done is false, and nothing is written, when it
// is not. The .meta is written first and alone: an older content file is the
// only place some of its facts are held, so it is rewritten only once they are
// in the .meta, and a run cut short between the two is migrated again to the
// same result.
func (s *notebookService) migrateStored(uuid string) (done bool, err error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	ms, err := s.stored(uuid)
	if err != nil {
		return false, err
	}
	nb, older, err := s.opened(ms)
	if err != nil || !older {
		return false, err
	}
	body, err := s.format.Encode(nb.Entries())
	if err != nil {
		return false, err
	}
	meta := nb.NotebookMeta()
	maps.Copy(meta, nb.PageCounts())
	ms.SetMeta(meta)
	if _, err := s.store.SaveMeta(ms); err != nil {
		return false, fmt.Errorf("notebook %s: migrate its .meta: %w", uuid, err)
	}
	ms.SetBody(body)
	_, err = s.write(ms, uuid)
	return err == nil, err
}

// listed is every notebook storable in listed, at any folder depth.
func (s *notebookService) listed(listed []store.Storable) []store.MetaStorable {
	var out []store.MetaStorable
	for len(listed) > 0 {
		item := listed[0]
		listed = listed[1:]
		if folder, ok := item.(store.FolderStorable); ok {
			listed = append(listed, folder.Owns()...)
			continue
		}
		if ms, ok := item.(store.MetaStorable); ok && s.owns(ms) {
			out = append(out, ms)
		}
	}
	return out
}

func (s *notebookService) OpenStored(ms store.MetaStorable) (domain.Container, error) {
	nb, err := s.open(ms)
	if err != nil {
		return nil, err
	}
	return nb, nil
}

// open reads the pages out of a notebook storable's body and pairs them with
// it, read as domain.NotebookMigrator migrates it: its .meta with the facts its
// body holds beside them, and its pages.
func (s *notebookService) open(ms store.MetaStorable) (*domain.Notebook, error) {
	nb, _, err := s.opened(ms)
	return nb, err
}

// opened is open, and whether the notebook read differs from the one stored:
// its body held its facts beside its pages, or a page was migrated.
func (s *notebookService) opened(ms store.MetaStorable) (*domain.Notebook, bool, error) {
	pages, legacy, err := s.format.Decode(ms.Body())
	if err != nil {
		return nil, false, fmt.Errorf("notebook %s: parse body: %w", ms.Key(), err)
	}
	migrator := domain.NotebookMigrator{}
	meta, _ := migrator.Migrate(legacy, ms.Meta(), ms.Key())
	pages, migrated := migrator.Pages(pages)
	return domain.NewNotebook(ms, meta, pages), legacy != nil || migrated, nil
}
