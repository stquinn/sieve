package ink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
	"sieve/sieve/services"
)

// PageTranscriber transcribes a handwritten page from an image of it. ai.AIService implements it.
type PageTranscriber interface {
	// Tier is the AI's tier now; nothing is transcribed while it is domain.TierDumb.
	Tier() domain.Tier
	// TranscribePage transcribes the page of the note in container uuid whose image is the asset at page.
	TranscribePage(uuid string, page domain.Address) (domain.PageTranscript, error)
}

// DiagramDrawer draws a diagram's source as an SVG. services.PlantumlService implements it.
type DiagramDrawer interface {
	Render(source string) ([]byte, error)
}

// TranscriptListener hears that what is known of the transcript of a page changed: a transcript of it
// began, or ended in a transcript kept or in a failure. It is called on the goroutine that made the
// change and must return promptly.
type TranscriptListener interface {
	TranscriptChanged(container string, page link.ID)
}

// TranscriptStatus is whether a page has a transcript, and of which key.
type TranscriptStatus string

const (
	// TranscriptNone is a page with no transcript kept.
	TranscriptNone TranscriptStatus = "none"
	// TranscriptReady is a page whose transcript is of the key the page has now.
	TranscriptReady TranscriptStatus = "ready"
	// TranscriptStale is a page whose only transcript is of a key it no longer has, or that was
	// written on since it was transcribed.
	TranscriptStale TranscriptStatus = "stale"
	// TranscriptRunning is a page a job is transcribing.
	TranscriptRunning TranscriptStatus = "running"
	// TranscriptFailed is a page whose last transcription failed; it may still hold an earlier transcript.
	TranscriptFailed TranscriptStatus = "failed"
)

// TranscriptUnavailable is what the transcriber is told while the AI's tier is dumb.
const TranscriptUnavailable = "No AI is configured in Settings, so nothing can transcribe this page."

// TranscriptNoDrawer is what the transcriber is told when a page could not be transcribed because nothing
// connected could draw it.
const TranscriptNoDrawer = "Nothing is open that can draw this page. Open Sieve's window and transcribe it again."

// Transcript is what is known of the transcript of one page of a note.
type Transcript struct {
	Page   link.ID
	Status TranscriptStatus
	// Key is the page key the transcript is of; "" with TranscriptNone.
	Key string
	// Blocks are the transcript, in the page's order; nil with TranscriptNone.
	Blocks []domain.SieveBlock
	// Running is a transcript of the page under way.
	Running bool
	// Available is false while nothing can transcribe a page, and Unavailable then says why.
	Available   bool
	Unavailable string
	// Failed is what went wrong the last time the page was transcribed, "" when nothing did.
	Failed string
}

// PageTranscripts makes the transcripts of synced notes' pages on demand and keeps each in its page
// of the note's block: transcript, transcript_key (the page key it is of) and transcript_status,
// with transcript_error after a failure, each written through BlockContainerService.Update. The SVG
// of each PlantUML diagram in a transcript is the asset transcript-{P}-{K}-{block id}.svg, saved
// before the Update that names it and deleted once its page no longer holds it. A page is transcribed
// by one job in the AI pool, at most one per page at a time: its image is drawn, the transcriber
// transcribes it, and its parts become blocks — a text part the prose blocks the document codec
// parses its markdown into, a diagram part a diagram block, a PlantUML one drawn here so that it
// shows.
//
// A page is also transcribed without being asked when it is due (PageTranscripts.due) and
// domain.InkSettings.AutoTranscribes: when its note settles, a page written on since the note was last
// handed on, and one whose transcript is out of date (NoteSettled); and a page the reader stays on
// (PageViewed). It is safe for concurrent use.
type PageTranscripts struct {
	notes       *InkService
	images      PageImager
	transcriber PageTranscriber
	drawer      DiagramDrawer
	codec       *block.DocumentCodec
	engine      *services.JobEngine

	mu sync.Mutex
	// running is by container and page: a transcript under way in this Sieve.
	running   map[string]bool
	listeners []TranscriptListener
}

// NewPageTranscripts keeps the transcripts of notes's pages, drawn by images, transcribed by transcriber, their
// PlantUML diagrams drawn by drawer, their text parsed by codec, transcribed in jobs on engine. A nil
// drawer leaves every PlantUML diagram undrawn.
func NewPageTranscripts(notes *InkService, images PageImager, transcriber PageTranscriber, drawer DiagramDrawer,
	codec *block.DocumentCodec, engine *services.JobEngine) *PageTranscripts {
	return &PageTranscripts{notes: notes, images: images, transcriber: transcriber, drawer: drawer, codec: codec, engine: engine,
		running: map[string]bool{}}
}

// Subscribe adds l to the listeners.
func (r *PageTranscripts) Subscribe(l TranscriptListener) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.listeners = append(r.listeners, l)
}

// Unsubscribe removes l.
func (r *PageTranscripts) Unsubscribe(l TranscriptListener) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.listeners = slices.DeleteFunc(r.listeners, func(held TranscriptListener) bool { return held == l })
}

// Transcript is what is known of the transcript of page of the Digital Note in container uuid as the
// page stands now. A container that is not a Digital Note, or a page it does not have, is
// ErrNoSuchPage.
func (r *PageTranscripts) Transcript(uuid string, page link.ID) (Transcript, error) {
	_, key, err := r.page(uuid, page)
	if err != nil {
		return Transcript{}, err
	}
	return r.state(uuid, page, key), nil
}

// Transcribe starts transcribing page of the Digital Note in container uuid, unless a transcript of it
// is under way or nothing can transcribe it, and answers what is then known of its transcript. A page
// whose transcript is of the key it has now runs no job: it is set ready if it is not. A container
// that is not a Digital Note, or a page it does not have, is ErrNoSuchPage.
func (r *PageTranscripts) Transcribe(uuid string, page link.ID) (Transcript, error) {
	index, key, err := r.page(uuid, page)
	if err != nil {
		return Transcript{}, err
	}
	st := r.state(uuid, page, key)
	if st.Running || !st.Available {
		return st, nil
	}
	if st.Status != TranscriptNone && st.Key == key {
		if err := r.notes.updatePage(uuid, page, func(pg *domain.SieveBlock) {
			if pg.StringAttr(AttrTranscriptStatus) != string(TranscriptRunning) {
				pg.Attrs[AttrTranscriptStatus] = string(TranscriptReady)
				delete(pg.Attrs, AttrTranscriptError)
			}
		}); err != nil {
			return Transcript{}, err
		}
		return r.state(uuid, page, key), nil
	}
	id := uuid + "/" + page.String()
	r.mu.Lock()
	if r.running[id] {
		r.mu.Unlock()
		return r.state(uuid, page, key), nil
	}
	r.running[id] = true
	r.mu.Unlock()
	if err := r.notes.updatePage(uuid, page, func(pg *domain.SieveBlock) {
		pg.Attrs[AttrTranscriptStatus] = string(TranscriptRunning)
		delete(pg.Attrs, AttrTranscriptError)
	}); err != nil {
		r.mu.Lock()
		delete(r.running, id)
		r.mu.Unlock()
		return Transcript{}, err
	}
	r.tell(uuid, page)
	drawn := key
	r.engine.Submit(services.JobDescriptor{
		Category: block.CategoryAI,
		Meta: domain.JobInfo{JobID: "transcribe-page:" + id, DocID: uuid,
			Label: fmt.Sprintf("Transcribing %s, page %d", r.noteName(uuid), index+1)},
		Work: func() (any, error) {
			at, err := r.transcribe(uuid, page)
			if at != "" {
				drawn = at
			}
			return nil, err
		},
		OnFinished: func(any) {
			r.finished(uuid, page, drawn)
		},
		OnError: func(err error) {
			logger.Warn("ink: transcript a page failed", "container", uuid, "page", page.String(), "err", err.Error())
			r.failed(uuid, page, drawn, r.failure(err))
			r.finished(uuid, page, drawn)
		},
	})
	return r.state(uuid, page, key), nil
}

// settledDrawWait bounds the drawing of a settled note's first due page, which tells whether
// anything connected can draw its pages before any of them is submitted.
const settledDrawWait = 30 * time.Second

var _ SettledNoteListener = (*PageTranscripts)(nil)

// NoteSettled transcribes the due pages of the Digital Note in container uuid, which has settled, that
// were written on since seq since or have a transcript that is out of date. A page never transcribed and
// not written on since is left for its reader (PageViewed), so writing in an old notebook does not
// transcribe the whole of it. It does nothing, and answers true, while no AI is configured or pages are not transcribed without
// being asked. It answers false, submitting nothing, when the note's first due page cannot be drawn
// now, nothing connected being able to draw it or the drawing not ending in time, so that the note
// stays due and no page is marked failed. It also answers false when a page written on since then is
// being transcribed already, which may have drawn it before it was written on.
func (r *PageTranscripts) NoteSettled(uuid string, since uint32) bool {
	if !r.automatic() {
		return true
	}
	log, err := r.notes.noteLog(uuid)
	if err != nil {
		logger.Warn("ink: reading a settled note to transcribe it", "container", uuid, "err", err.Error())
		return errors.Is(err, ErrNoSuchPage)
	}
	note, written := ReadStrokeBasedNote(uuid, log), r.writtenSince(log, since)
	var due []int
	done := true
	for i, at := range note.Pages() {
		if written[at.ID] && r.isRunning(uuid, at.ID) {
			done = false
			continue
		}
		if status, ok := r.due(uuid, note, i); ok && (written[at.ID] || status == TranscriptStale) {
			due = append(due, i)
		}
	}
	if len(due) == 0 {
		return done
	}
	ctx, cancel := context.WithTimeout(context.Background(), settledDrawWait)
	defer cancel()
	if _, err := r.images.Image(ctx, uuid, due[0]); errors.Is(err, ErrNoDrawer) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	for _, i := range due {
		page := note.Pages()[i].ID
		logger.Info("ink: transcribing a settled note's page", "container", uuid, "page", page.String())
		if _, err := r.Transcribe(uuid, page); err != nil {
			logger.Warn("ink: transcribing a settled note's page", "container", uuid, "page", page.String(), "err", err.Error())
		}
	}
	return done
}

// isRunning reports whether a transcript of page of the note in container uuid is under way here.
func (r *PageTranscripts) isRunning(uuid string, page link.ID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running[uuid+"/"+page.String()]
}

// PageViewed is page of the Digital Note in container uuid having been looked at for a while: it is
// transcribed when it is due and pages are transcribed without being asked. A page written on in a note
// that has not settled since is left for NoteSettled, so a page is not transcribed half written. A
// container that is not a Digital Note, or a page it does not have, is ErrNoSuchPage.
func (r *PageTranscripts) PageViewed(uuid string, page link.ID) error {
	if !r.automatic() {
		return nil
	}
	log, err := r.notes.noteLog(uuid)
	if err != nil {
		return err
	}
	note := ReadStrokeBasedNote(uuid, log)
	for i, at := range note.Pages() {
		if at.ID != page {
			continue
		}
		if _, ok := r.due(uuid, note, i); !ok {
			return nil
		}
		if since, writing := r.notes.beingWritten(uuid); writing && r.writtenSince(log, since)[page] {
			return nil
		}
		_, err = r.Transcribe(uuid, page)
		return err
	}
	return fmt.Errorf("%w: %s has no page %s", ErrNoSuchPage, uuid, page)
}

// automatic reports whether pages are transcribed without being asked now: an AI is configured and
// the setting is on.
func (r *PageTranscripts) automatic() bool {
	return r.transcriber.Tier() != domain.TierDumb && r.notes.settings.LoadSettings().Ink.AutoTranscribes()
}

// writtenSince are the pages of log that a record past seq since put ink on, took ink off, or added.
func (r *PageTranscripts) writtenSince(log []byte, since uint32) map[link.ID]bool {
	written := map[link.ID]bool{}
	for line := range bytes.Lines(log) {
		rec, err := link.ParseJSONLine(line)
		if err != nil {
			break
		}
		if rec.Seq <= since {
			continue
		}
		switch rec.Op {
		case link.OpStrokeAdd, link.OpStrokeRemove, link.OpPageAdd:
			written[rec.Page] = true
		}
	}
	return written
}

// due reports whether the page at index i of note, the note in container uuid, is due a transcript
// without being asked, and its stored transcript status: it has ink, no transcript of it is under way,
// and that status is absent or stale. A ready page costs nothing, and a failed one waits until it is
// written on (InkPageKind.MarkDue) or someone asks. A page the block does not hold yet is not due, since
// its transcript could not be kept.
func (r *PageTranscripts) due(uuid string, note *StrokeBasedNote, i int) (TranscriptStatus, bool) {
	if len(note.Strokes(i)) == 0 {
		return "", false
	}
	page := note.Pages()[i].ID
	if r.isRunning(uuid, page) {
		return "", false
	}
	pg, ok := r.notes.storedPage(uuid, page)
	if !ok {
		return "", false
	}
	status := TranscriptStatus(pg.StringAttr(AttrTranscriptStatus))
	return status, status == "" || status == TranscriptStale
}

// Copy is what a document made from the transcript of page of the Digital Note in container uuid
// holds and is called: the transcript's blocks, ready or stale, and "{the note's name} — page {n}".
// A page with no transcript is an error; a container that is not a Digital Note, or a page it does
// not have, is ErrNoSuchPage.
func (r *PageTranscripts) Copy(uuid string, page link.ID) (string, []domain.SieveBlock, error) {
	index, key, err := r.page(uuid, page)
	if err != nil {
		return "", nil, err
	}
	st := r.state(uuid, page, key)
	if st.Status == TranscriptNone {
		return "", nil, fmt.Errorf("ink: page %s of %s has no transcript", page, uuid)
	}
	return fmt.Sprintf("%s — page %d", r.noteName(uuid), index+1), st.Blocks, nil
}

// transcribe is the job's work: the page is drawn, transcribed and made blocks, and the transcript
// kept. It answers the key the page was drawn at, "" when it was not drawn.
func (r *PageTranscripts) transcribe(uuid string, page link.ID) (string, error) {
	index, _, err := r.page(uuid, page)
	if err != nil {
		return "", err
	}
	img, err := r.images.Image(context.Background(), uuid, index)
	if err != nil {
		return "", err
	}
	transcript, err := r.transcriber.TranscribePage(uuid, img.Address)
	if err != nil {
		return img.Key, err
	}
	blocks, err := r.blocks(uuid, page, img.Key, transcript)
	if err != nil {
		return img.Key, err
	}
	return img.Key, r.keep(uuid, page, img.Key, blocks)
}

// finished is the job on page of uuid over, its status already written: the page is due again when
// its key has moved from drawn, the key the job drew, and the listeners are told.
func (r *PageTranscripts) finished(uuid string, page link.ID, drawn string) {
	if _, key, err := r.page(uuid, page); err == nil && key != drawn {
		if err := r.notes.updatePage(uuid, page, NewInkPageKind().MarkDue); err != nil {
			logger.Warn("ink: marking a page due", "container", uuid, "page", page.String(), "err", err.Error())
		}
	}
	r.mu.Lock()
	delete(r.running, uuid+"/"+page.String())
	r.mu.Unlock()
	r.tell(uuid, page)
}

// failed writes failure as the outcome of the job on page of uuid.
func (r *PageTranscripts) failed(uuid string, page link.ID, drawn, failure string) {
	if err := r.notes.updatePage(uuid, page, func(pg *domain.SieveBlock) {
		pg.Attrs[AttrTranscriptStatus] = string(TranscriptFailed)
		pg.Attrs[AttrTranscriptError] = failure
	}); err != nil {
		logger.Warn("ink: keeping a page's failure", "container", uuid, "page", page.String(), "err", err.Error())
	}
}

// failure is what the transcriber is told of a transcript that ended in err.
func (r *PageTranscripts) failure(err error) string {
	if errors.Is(err, ErrNoDrawer) {
		return TranscriptNoDrawer
	}
	return "The page could not be transcribed: " + err.Error()
}

// blocks are the blocks of transcript, a transcript of page of uuid at key, in its order. A part with
// nothing in it is left out.
func (r *PageTranscripts) blocks(uuid string, page link.ID, key string, transcript domain.PageTranscript) ([]domain.SieveBlock, error) {
	var out []domain.SieveBlock
	for _, part := range transcript.Parts {
		if strings.TrimSpace(part.Type) == domain.TranscriptPartDiagram {
			if strings.TrimSpace(part.Source) == "" {
				continue
			}
			blk, err := r.diagram(uuid, page, key, part)
			if err != nil {
				return nil, err
			}
			out = append(out, blk)
			continue
		}
		if strings.TrimSpace(part.Markdown) == "" {
			continue
		}
		prose, err := r.codec.Deserialize(part.Markdown)
		if err != nil {
			return nil, fmt.Errorf("ink: a transcript's text: %w", err)
		}
		out = append(out, prose...)
	}
	return out, nil
}

// diagram is the diagram block of part, a part of the transcript of page of uuid at key: Mermaid
// unless part names PlantUML, and a PlantUML diagram drawn and its SVG kept beside the transcript,
// or marked as not drawn.
func (r *PageTranscripts) diagram(uuid string, page link.ID, key string, part domain.TranscriptPart) (domain.SieveBlock, error) {
	engine := "mermaid"
	if strings.EqualFold(strings.TrimSpace(part.Language), "plantuml") {
		engine = "plantuml"
	}
	registry := block.GlobalRegistry()
	id := ident.New()
	attrs, ok := registry.InitialAttrs(block.KindDiagram, id,
		map[string]interface{}{"source": strings.TrimSpace(part.Source), "diagramType": engine, "mode": "render"})
	if !ok {
		return domain.SieveBlock{}, fmt.Errorf("ink: no %s kind to hold a diagram in", block.KindDiagram)
	}
	blk := domain.NewSieveBlock(block.KindDiagram, id, attrs)
	drawn, elsewhere := registry.Get(block.KindDiagram).(block.DrawnElsewhere)
	if !elsewhere {
		return blk, nil
	}
	source, ok := drawn.DrawingSource(blk)
	if !ok {
		return blk, nil
	}
	if r.drawer == nil {
		drawn.NotDrawn(&blk, errors.New("PlantUML could not draw this diagram"))
		return blk, nil
	}
	svg, err := r.drawer.Render(source)
	if err != nil {
		logger.Info("ink: a transcript's PlantUML diagram was not drawn", "container", uuid, "page", page.String(), "err", err.Error())
		drawn.NotDrawn(&blk, r.notDrawn(err))
		return blk, nil
	}
	c, err := r.notes.containers.Load(uuid)
	if err != nil {
		return domain.SieveBlock{}, err
	}
	asset := r.assetKey(page, key) + "-" + id + ".svg"
	if _, err := r.notes.containers.SaveAsset(c, asset, svg); err != nil {
		return domain.SieveBlock{}, fmt.Errorf("ink: keeping a diagram of page %s of %s: %w", page, uuid, err)
	}
	drawn.Drawn(&blk, domain.NewLeafAddress(uuid, asset).String())
	return blk, nil
}

// notDrawn is what a transcriber is told of a diagram the drawer would not draw, err.
func (r *PageTranscripts) notDrawn(err error) error {
	if errors.Is(err, services.ErrPlantumlServerUnavailable) {
		return errors.New("no PlantUML server could be reached to draw this diagram")
	}
	return errors.New("PlantUML could not draw this diagram")
}

// keep keeps blocks as the transcript of page of uuid at key, ready, in one Update, and then deletes
// the SVGs the page held before and holds no longer. A page the note no longer holds keeps nothing.
func (r *PageTranscripts) keep(uuid string, page link.ID, key string, blocks []domain.SieveBlock) error {
	self := domain.NewContainerAddress(uuid)
	registry := block.GlobalRegistry()
	before := map[string]bool{}
	if pg, ok := r.notes.storedPage(uuid, page); ok {
		for _, held := range registry.HeldAssets(pg, self) {
			before[held] = true
		}
	}
	c, err := r.notes.containers.Update(uuid, func(b *domain.SieveBlock) {
		NewDigitalNoteKind().EditPage(b, page, func(pg *domain.SieveBlock) {
			pg.SetElements(AttrTranscript, domain.Elements(blocks))
			pg.Attrs[AttrTranscriptKey] = key
			pg.Attrs[AttrTranscriptStatus] = string(TranscriptReady)
			delete(pg.Attrs, AttrTranscriptError)
		})
	})
	if err != nil {
		return fmt.Errorf("ink: keeping the transcript of page %s of %s: %w", page, uuid, err)
	}
	if pg, ok := r.notes.storedPage(uuid, page); ok {
		for _, held := range registry.HeldAssets(pg, self) {
			delete(before, held)
		}
	}
	for asset := range before {
		if !strings.HasPrefix(asset, r.assetKey(page, "")) {
			continue
		}
		if err := r.notes.containers.DeleteAsset(c, asset); err != nil {
			logger.Warn("ink: removing a superseded transcript's diagram", "container", uuid, "asset", asset, "err", err.Error())
		}
	}
	return nil
}

// state is what is known of the transcript of page of uuid, whose key is key now, as its page holds it.
// A transcript of key is ready even in a page stored as stale.
func (r *PageTranscripts) state(uuid string, page link.ID, key string) Transcript {
	st := Transcript{Page: page, Status: TranscriptNone, Available: true}
	if r.transcriber.Tier() == domain.TierDumb {
		st.Available, st.Unavailable = false, TranscriptUnavailable
	}
	if pg, ok := r.notes.storedPage(uuid, page); ok {
		st.Failed = pg.StringAttr(AttrTranscriptError)
		if kind := NewInkPageKind(); kind.Transcribed(&pg) {
			st.Key = pg.StringAttr(AttrTranscriptKey)
			for _, b := range kind.Children(&pg) {
				st.Blocks = append(st.Blocks, *b)
			}
			st.Status = TranscriptStale
			if st.Key == key {
				st.Status = TranscriptReady
			}
		}
	}
	r.mu.Lock()
	st.Running = r.running[uuid+"/"+page.String()]
	r.mu.Unlock()
	return st
}

// page is the index of page in the note in uuid as it stands now, and the page's key.
func (r *PageTranscripts) page(uuid string, page link.ID) (int, string, error) {
	log, err := r.notes.noteLog(uuid)
	if err != nil {
		return 0, "", err
	}
	note := ReadStrokeBasedNote(uuid, log)
	for i, at := range note.Pages() {
		if at.ID == page {
			key, err := note.PageKey(i)
			return i, key, err
		}
	}
	return 0, "", fmt.Errorf("%w: %s has no page %s", ErrNoSuchPage, uuid, page)
}

// noteName is what the note in uuid is called, or UntitledNotebook.
func (r *PageTranscripts) noteName(uuid string) string {
	if name := strings.TrimSpace(r.notes.noteName(uuid)); name != "" {
		return name
	}
	return UntitledNotebook
}

// tell tells every listener that the transcript of page of uuid changed.
func (r *PageTranscripts) tell(uuid string, page link.ID) {
	r.mu.Lock()
	listeners := slices.Clone(r.listeners)
	r.mu.Unlock()
	for _, l := range listeners {
		l.TranscriptChanged(uuid, page)
	}
}

// assetKey is the key every SVG of the transcript of page at key begins with; with key "" it is the
// prefix every one of the page's transcript assets shares, a transcript-{page}-{key}.json of an
// older Sieve included.
func (r *PageTranscripts) assetKey(page link.ID, key string) string {
	if key == "" {
		return "transcript-" + page.String() + "-"
	}
	return "transcript-" + page.String() + "-" + key
}

// Reconcile is the pass made when a library opens, over every Digital Note in it: a page with a
// transcript-{page}-{key}.json file of an older Sieve and no transcript of its own takes the file's
// blocks, ids and all, and its key, ready when that key is the page's now and otherwise stale, the file
// at the page's key preferred; once that is stored, the page's files are deleted, as they are for a page
// that has its transcript already. A file that does not parse, or names a page the note does not have, is
// logged and left. A page with an image file and no image gets it, a page left running by a Sieve
// that stopped goes due again, and a stale page whose transcript is of its key now is ready. A note needing none of that is not read past its block.
func (r *PageTranscripts) Reconcile() {
	found, err := r.notes.containers.Find(KindDigitalNote, nil)
	if err != nil {
		logger.Warn("ink: finding the notes to reconcile", "err", err.Error())
		return
	}
	for uuid := range found {
		if err := r.reconcile(uuid); err != nil {
			logger.Warn("ink: reconciling a note's pages", "container", uuid, "err", err.Error())
		}
	}
}

// reconcile is Reconcile of the note in container uuid.
func (r *PageTranscripts) reconcile(uuid string) error {
	c, err := r.notes.containers.Load(uuid)
	if err != nil {
		return err
	}
	blk := c.Block()
	pages := map[string]domain.SieveBlock{}
	need := false
	for _, pg := range NewDigitalNoteKind().Children(&blk) {
		pages[pg.ID] = *pg
		status := TranscriptStatus(pg.StringAttr(AttrTranscriptStatus))
		need = need || status == TranscriptRunning || status == TranscriptStale
	}
	files := map[string][]string{}
	images := map[string][]string{}
	for _, a := range c.Assets() {
		name := a.Key()
		switch {
		case strings.HasPrefix(name, "transcript-") && strings.HasSuffix(name, ".json"):
			page := r.pageOfAsset(name, "transcript-")
			if _, ok := pages[page]; !ok {
				logger.Warn("ink: a kept transcript names a page the note does not have", "container", uuid, "asset", name)
				continue
			}
			files[page] = append(files[page], name)
			need = true
		case strings.HasPrefix(name, "page-") && strings.HasSuffix(name, ".png"):
			page := r.pageOfAsset(name, "page-")
			if pg, ok := pages[page]; ok && pg.StringAttr(AttrPageImage) == "" {
				images[page] = append(images[page], name)
				need = true
			}
		}
	}
	if !need {
		return nil
	}
	keys := map[string]string{}
	if log, err := r.notes.noteLog(uuid); err == nil {
		note := ReadStrokeBasedNote(uuid, log)
		for i, at := range note.Pages() {
			if key, err := note.PageKey(i); err == nil {
				keys[at.ID.String()] = key
			}
		}
	}
	edits := map[string]func(*domain.SieveBlock){}
	var drop []string
	for id, pg := range pages {
		var steps []func(*domain.SieveBlock)
		names := slices.Clone(files[id])
		if at := slices.Index(names, "transcript-"+id+"-"+keys[id]+".json"); at > 0 {
			names[0], names[at] = names[at], names[0]
		}
		has := NewInkPageKind().Transcribed(&pg)
		for _, name := range names {
			kept, ok := r.readKept(c, name)
			if !ok {
				continue
			}
			drop = append(drop, name)
			if has {
				continue
			}
			has = true
			status := TranscriptStale
			if kept.Key == keys[id] {
				status = TranscriptReady
			}
			blocks := kept.blocks()
			steps = append(steps, func(p *domain.SieveBlock) {
				p.SetElements(AttrTranscript, blocks)
				p.Attrs[AttrTranscriptKey] = kept.Key
				p.Attrs[AttrTranscriptStatus] = string(status)
			})
		}
		if found := images[id]; len(found) > 0 {
			name := found[0]
			for _, f := range found {
				if f == "page-"+id+"-"+keys[id]+".png" {
					name = f
				}
			}
			address := domain.NewLeafAddress(uuid, name).String()
			steps = append(steps, func(p *domain.SieveBlock) { p.Attrs[AttrPageImage] = address })
		}
		r.mu.Lock()
		running := r.running[uuid+"/"+id]
		r.mu.Unlock()
		if pg.StringAttr(AttrTranscriptStatus) == string(TranscriptRunning) && !running {
			steps = append(steps, func(p *domain.SieveBlock) {
				if p.StringAttr(AttrTranscriptStatus) != string(TranscriptRunning) {
					return
				}
				delete(p.Attrs, AttrTranscriptStatus)
				if NewInkPageKind().Transcribed(p) {
					p.Attrs[AttrTranscriptStatus] = string(TranscriptStale)
				}
			})
		}
		if key := keys[id]; key != "" && pg.StringAttr(AttrTranscriptStatus) == string(TranscriptStale) && pg.StringAttr(AttrTranscriptKey) == key {
			steps = append(steps, func(p *domain.SieveBlock) {
				if p.StringAttr(AttrTranscriptStatus) == string(TranscriptStale) && p.StringAttr(AttrTranscriptKey) == key {
					p.Attrs[AttrTranscriptStatus] = string(TranscriptReady)
				}
			})
		}
		if len(steps) > 0 {
			edits[id] = func(p *domain.SieveBlock) {
				for _, step := range steps {
					step(p)
				}
			}
		}
	}
	saved, err := r.notes.containers.Update(uuid, func(b *domain.SieveBlock) {
		for _, pg := range NewDigitalNoteKind().Children(b) {
			if edit, ok := edits[pg.ID]; ok {
				edit(pg)
			}
		}
	})
	if err != nil {
		return err
	}
	for _, name := range drop {
		if err := r.notes.containers.DeleteAsset(saved, name); err != nil {
			logger.Warn("ink: removing a transcript moved into its page", "container", uuid, "asset", name, "err", err.Error())
		}
	}
	return nil
}

// pageOfAsset is the page id an asset named prefix{page id}-… is of; "" when name is too short to name one.
func (r *PageTranscripts) pageOfAsset(name, prefix string) string {
	rest := strings.TrimPrefix(name, prefix)
	if len(rest) < 36 {
		return ""
	}
	return rest[:36]
}

// readKept is the transcript the asset name of c holds; false, logged, when it cannot be read or parsed.
func (r *PageTranscripts) readKept(c *domain.BlockContainer, name string) (keptTranscript, bool) {
	asset, err := r.notes.containers.LoadAsset(c, name)
	if err != nil {
		logger.Warn("ink: a kept transcript cannot be read", "container", c.UUID(), "asset", name, "err", err.Error())
		return keptTranscript{}, false
	}
	var kept keptTranscript
	if err := json.Unmarshal(asset.Body(), &kept); err != nil || kept.Key == "" {
		logger.Warn("ink: a kept transcript does not parse", "container", c.UUID(), "asset", name)
		return keptTranscript{}, false
	}
	return kept, true
}

// keptTranscript is a page's transcript as an older Sieve kept it, in the asset
// transcript-{page}-{key}.json; Reconcile moves it into its page.
type keptTranscript struct {
	Key    string      `json:"key"`
	Blocks []keptBlock `json:"blocks"`
}

// keptBlock is one block of a kept transcript.
type keptBlock struct {
	ID    string                 `json:"id"`
	Kind  string                 `json:"kind"`
	Attrs map[string]interface{} `json:"attrs"`
}

// blocks are the kept blocks as elements, each with the id it was kept with.
func (k keptTranscript) blocks() domain.Elements {
	out := make(domain.Elements, 0, len(k.Blocks))
	for _, b := range k.Blocks {
		out = append(out, domain.NewSieveBlock(b.Kind, b.ID, b.Attrs))
	}
	return out
}
