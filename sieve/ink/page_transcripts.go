package ink

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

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
// shows. It is safe for concurrent use.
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
func (r *PageTranscripts) state(uuid string, page link.ID, key string) Transcript {
	st := Transcript{Page: page, Status: TranscriptNone, Available: true}
	if r.transcriber.Tier() == domain.TierDumb {
		st.Available, st.Unavailable = false, TranscriptUnavailable
	}
	if pg, ok := r.notes.storedPage(uuid, page); ok {
		st.Failed = pg.StringAttr(AttrTranscriptError)
		if children := NewInkPageKind().Children(&pg); len(children) > 0 {
			st.Key = pg.StringAttr(AttrTranscriptKey)
			for _, b := range children {
				st.Blocks = append(st.Blocks, *b)
			}
			st.Status = TranscriptStale
			if st.Key == key && pg.StringAttr(AttrTranscriptStatus) != string(TranscriptStale) {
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
