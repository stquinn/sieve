package notebook

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"sieve/ident"
	"sieve/logger"
	"sieve/sieve/block"
	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
	"sieve/sieve/services"
)

// PageTranscriber transcribes a handwritten page from an image of it. The composition root's
// transcriber of the AI layer implements it.
type PageTranscriber interface {
	// Tier is the AI's tier now; nothing is transcribed while it is domain.TierDumb.
	Tier() domain.Tier
	// Job is the job id whose work is work, handed transcribe, which transcribes the page of the note
	// in container uuid whose image is the asset at page as part of the job: stopping the job ends a
	// transcription under way.
	Job(id string, work func(transcribe func(uuid string, page domain.Address) (domain.PageTranscript, error)) (any, error)) services.Job
}

// DiagramDrawer draws a diagram's source as an SVG. services.PlantumlService implements it.
type DiagramDrawer interface {
	Render(source string) ([]byte, error)
}

// PageJobs is what the transcripts need of whatever runs blocks' jobs: a page's transcription is
// the page's job (InkPageKind.DescribeJob), run whether its notebook is open or not.
// editor.EditorService implements it.
type PageJobs interface {
	// RetryBlockJob makes block id of container uuid PENDING and dispatches its job, or says why it
	// may not run.
	RetryBlockJob(uuid, id string) error
	// RecoverJobs runs again the job of every block of container uuid left DISPATCHED with no run
	// behind it.
	RecoverJobs(uuid string)
	// Blocks returns container uuid's current blocks, as copies.
	Blocks(uuid string) ([]domain.SieveBlock, error)
}

// TranscriptNoDrawer is what the transcriber is told when a page could not be transcribed because nothing
// connected could draw it.
const TranscriptNoDrawer = "Nothing is open that can draw this page. Open Sieve's window and transcribe it again."

// TranscriptNothingToRead is what the transcriber is told when a page held in a document with no image
// is asked to be transcribed: it has nothing to be read from.
const TranscriptNothingToRead = "This page has no image, so there is nothing to transcribe it from."

// DocumentAssets keeps and deletes the assets of a container that is no notebook. services.AssetService
// implements it.
type DocumentAssets interface {
	Save(ownerUUID, assetKey string, data []byte) (*domain.ImageAsset, error)
	Delete(ownerUUID, filename string) error
}

// PageTranscripts is the transcription of pages: a page of a notebook, and a page made from an image held
// in a document. A page is held in its notebook, or in a document as a copy of a notebook's page (whose job
// is its notebook's, InkPageKind.Copied) or as a page made from an image, which names an image and no
// origin and is transcribed from that image where it is held (imageJob).
//
// A notebook's page: A page's transcription is the
// page's job: job describes it for InkPageKind, and the job framework claims, runs, applies and
// reports it, writing the page through NotebookService, so a page's status is its job status
// (InkPageKind). The job draws the page's image, has the transcriber transcribe it and makes its parts
// blocks — a text part the prose blocks the document codec parses its markdown into, a diagram part a
// diagram block, a PlantUML one drawn here so that it shows — kept in the page as its transcript,
// with transcript_key the page key it is of. The SVG of each PlantUML diagram in a transcript is the
// asset transcript-{P}-{K}-{block id}.svg, saved before the write that names it and deleted once its
// page no longer holds it.
//
// It also decides which pages are due a transcript and asks for them (PageJobs.RetryBlockJob) without
// being asked, while domain.InkSettings.AutoTranscribes: when its note settles, a page written on
// since the note was last handed on, and one whose transcript is out of date (NoteSettled); and a
// page the reader stays on (PageViewed). It is safe for concurrent use.
type PageTranscripts struct {
	notes       *notebookService
	images      PageImager
	transcriber PageTranscriber
	drawer      DiagramDrawer
	codec       *block.DocumentCodec
	jobs        PageJobs
	assets      DocumentAssets
}

// newPageTranscripts transcribes notes's pages, drawn by images, transcribed by transcriber, their
// PlantUML diagrams drawn by drawer, their text parsed by codec, each as its page's job run by jobs;
// the SVGs of a page held in a document are kept in assets. A nil drawer leaves every PlantUML diagram
// undrawn.
func newPageTranscripts(notes *notebookService, images PageImager, transcriber PageTranscriber, drawer DiagramDrawer,
	codec *block.DocumentCodec, jobs PageJobs, assets DocumentAssets) *PageTranscripts {
	return &PageTranscripts{notes: notes, images: images, transcriber: transcriber, drawer: drawer, codec: codec, jobs: jobs,
		assets: assets}
}

// admit is ErrNoTranscriber while no AI is configured, and otherwise nil.
func (r *PageTranscripts) admit() error {
	if r.transcriber.Tier() == domain.TierDumb {
		return ErrNoTranscriber
	}
	return nil
}

// ask asks for page of the Digital Note in container uuid to be transcribed without a person asking
// (NoteSettled, PageViewed); a person's ask runs the page's job (PageJobs.RetryBlockJob). A page whose
// transcript is of the key it has now runs no job, and is COMPLETE if it is not and is not being
// transcribed; a page being transcribed starts nothing; any other has its job run
// (PageJobs.RetryBlockJob). While no AI is configured it is ErrNoTranscriber and nothing is stored
// on the page. A container that is not a Digital Note, or a page it does not have, is
// ErrNoSuchPage.
func (r *PageTranscripts) ask(uuid string, page link.ID) error {
	_, key, err := r.page(uuid, page)
	if err != nil {
		return err
	}
	if err := r.admit(); err != nil {
		return err
	}
	if pg, ok := r.notes.storedPage(uuid, page); ok && r.current(pg, key) {
		kind := NewInkPageKind(r.notes.registry)
		if status := kind.Status(&pg); status == domain.BlockStatusComplete || status == domain.BlockStatusDispatched {
			return nil
		}
		return r.notes.updatePage(uuid, page, func(pg *domain.SieveBlock) {
			if kind.Status(pg) != domain.BlockStatusDispatched {
				pg.Attrs["status"] = string(domain.BlockStatusComplete)
				delete(pg.Attrs, "error")
			}
		})
	}
	if err := r.jobs.RetryBlockJob(uuid, page.String()); err != nil && !errors.Is(err, block.ErrJobRunning) {
		return err
	}
	return nil
}

// current reports whether page, whose key is key now, has a transcript of that key.
func (r *PageTranscripts) current(page domain.SieveBlock, key string) bool {
	return NewInkPageKind(r.notes.registry).Transcribed(&page) && page.StringAttr(AttrTranscriptKey) == key
}

// settledDrawWait bounds the drawing of a settled note's first due page, which tells whether
// anything connected can draw its pages before any of them is asked for.
const settledDrawWait = 30 * time.Second

var _ SettledNoteListener = (*PageTranscripts)(nil)

// NoteSettled asks for the due pages of the Digital Note in container uuid, which has settled, that
// were written on since seq since or wait to be transcribed again (PENDING). A page never transcribed
// and not written on since is left for its reader (PageViewed), so writing in an old notebook does not
// transcribe the whole of it. It does nothing, and answers true, while no AI is configured or pages are
// not transcribed without being asked. It answers false, asking for nothing, when the note's first due
// page cannot be drawn now, nothing connected being able to draw it or the drawing not ending in time,
// so that the note stays due and no page is marked failed. It also answers false when a page written
// on since then is being transcribed already, which may have drawn it before it was written on.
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
	kind := NewInkPageKind(r.notes.registry)
	var due []int
	done := true
	for i, at := range note.Pages() {
		if written[at.ID] && r.running(uuid, at.ID) {
			done = false
			continue
		}
		if pg, ok := r.due(uuid, note, i); ok && (written[at.ID] || kind.Status(&pg) == domain.BlockStatusPending) {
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
		if err := r.ask(uuid, page); err != nil {
			logger.Warn("ink: transcribing a settled note's page", "container", uuid, "page", page.String(), "err", err.Error())
		}
	}
	return done
}

// running reports whether page of the note in container uuid is being transcribed: its job is
// DISPATCHED.
func (r *PageTranscripts) running(uuid string, page link.ID) bool {
	pg, ok := r.notes.storedPage(uuid, page)
	return ok && pg.Status() == domain.BlockStatusDispatched
}

// PageViewed is page of the Digital Note in container uuid having been looked at for a while: it is
// asked for when it is due and pages are transcribed without being asked. A page written on in a note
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
		return r.ask(uuid, page)
	}
	return fmt.Errorf("%w: %s has no page %s", ErrNoSuchPage, uuid, page)
}

// automatic reports whether pages are transcribed without being asked now: an AI is configured and
// the setting is on.
func (r *PageTranscripts) automatic() bool {
	return r.transcriber.Tier() != domain.TierDumb && r.notes.inkSettings().AutoTranscribes()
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
// without being asked, with the page as stored: it has ink and waits to be transcribed
// (InkPageKind.Due). A transcribed page costs nothing, one being transcribed is not due, and a failed
// one waits until it is written on (InkPageKind.MarkDue) or someone asks. A page the notebook does not
// hold yet is not due, since its transcript could not be kept.
func (r *PageTranscripts) due(uuid string, note *StrokeBasedNote, i int) (domain.SieveBlock, bool) {
	if len(note.Strokes(i)) == 0 {
		return domain.SieveBlock{}, false
	}
	pg, ok := r.notes.storedPage(uuid, note.Pages()[i].ID)
	if !ok || !NewInkPageKind(r.notes.registry).Due(&pg) {
		return domain.SieveBlock{}, false
	}
	return pg, true
}

// Copy is what a document made from the transcript of page of the Digital Note in container uuid
// holds and is called: the transcript's blocks, of the page as it is or as it was, and "{the note's
// name} — page {n}". A page with no transcript is an error; a container that is not a Digital Note, or
// a page it does not have, is ErrNoSuchPage.
func (r *PageTranscripts) Copy(uuid string, page link.ID) (string, []domain.SieveBlock, error) {
	index, _, err := r.page(uuid, page)
	if err != nil {
		return "", nil, err
	}
	kind := NewInkPageKind(r.notes.registry)
	pg, ok := r.notes.storedPage(uuid, page)
	if !ok || !kind.Transcribed(&pg) {
		return "", nil, fmt.Errorf("ink: page %s of %s has no transcript", page, uuid)
	}
	var blocks []domain.SieveBlock
	for _, b := range kind.Children(&pg) {
		blocks = append(blocks, *b)
	}
	return fmt.Sprintf("%s — page %d", r.noteName(uuid), index+1), blocks, nil
}

// pageTranscript is what a page's job found: the transcript's blocks, of the page at key.
type pageTranscript struct {
	key    string
	blocks []domain.SieveBlock
}

// job is the transcription of page, a page of the Digital Note in container uuid, as the page's job
// id (InkPageKind.DescribeJob), in the AI pool and named for the note and the page. Its Job is the
// transcriber's (PageTranscriber.Job) and its work transcribe, failing in words the transcriber can act on (failure); its Apply lands the transcript
// on the page at the key it was drawn at, COMPLETE; once that, or the failure, is written, its
// Settled deletes the SVGs the page held before and holds no longer and sets the page due again
// (InkPageKind.MarkDue) when it was written on while it was transcribed. A page in a container that
// holds no notebook and names no origin is transcribed from its image (imageJob); one naming an origin is
// a notebook's page, whatever a failed load of its notebook said.
func (r *PageTranscripts) job(id, uuid string, page domain.SieveBlock) *block.ProcessorJob {
	_, err := r.notes.Load(uuid)
	if errors.Is(err, domain.ErrNotNotebook) && strings.TrimSpace(page.StringAttr(AttrPageOrigin)) == "" {
		return r.imageJob(id, uuid, page)
	}
	pageID, err := link.ParseID(page.ID)
	if err != nil {
		return nil
	}
	label := "Transcribing " + r.noteName(uuid)
	index, drawn, err := r.page(uuid, pageID)
	if err == nil {
		label = fmt.Sprintf("%s, page %d", label, index+1)
	}
	held := r.notes.registry.HeldAssets(page, domain.NewContainerAddress(uuid))
	return &block.ProcessorJob{
		Category: block.CategoryAI,
		Label:    label,
		Job: r.transcriber.Job(id, func(transcribe func(string, domain.Address) (domain.PageTranscript, error)) (any, error) {
			found, err := r.transcribe(uuid, pageID, transcribe)
			if found.key != "" {
				drawn = found.key
			}
			if err != nil {
				logger.Warn("ink: transcribing a page failed", "container", uuid, "page", pageID.String(), "err", err.Error())
				return nil, errors.New(r.failure(err))
			}
			return found, nil
		}),
		Apply: func(result any, blk *domain.SieveBlock) {
			found, _ := result.(pageTranscript)
			blk.SetElements(AttrTranscript, domain.Elements(found.blocks))
			blk.Attrs[AttrTranscriptKey] = found.key
			blk.Attrs["status"] = string(domain.BlockStatusComplete)
			delete(blk.Attrs, "error")
		},
		Settled: func() { r.settled(uuid, pageID, drawn, held) },
	}
}

// transcribe is the work of the job of page of uuid, transcribing through transcribe: the page is drawn, transcribed and made blocks,
// whatever transcript it holds, since a job is only run when asked for (ask holds back a page whose
// transcript is current). What it found names the key the page was drawn at, "" when it was not drawn.
func (r *PageTranscripts) transcribe(uuid string, page link.ID, transcribe func(string, domain.Address) (domain.PageTranscript, error)) (pageTranscript, error) {
	index, _, err := r.page(uuid, page)
	if err != nil {
		return pageTranscript{}, err
	}
	if err := r.admit(); err != nil {
		return pageTranscript{}, err
	}
	img, err := r.images.Image(context.Background(), uuid, index)
	if err != nil {
		return pageTranscript{}, err
	}
	found := pageTranscript{key: img.Key}
	transcript, err := transcribe(uuid, img.Address)
	if err != nil {
		return found, err
	}
	found.blocks, err = r.blocks(uuid, transcript, r.notebookSVGs(uuid, page, img.Key))
	return found, err
}

// imageJob is the transcription of page, a page made from an image held in container uuid, a container
// that is no notebook, as the page's job. The page's key is its image's absolute address. Its Work
// transcribes the image, whatever transcript the page holds; its Apply lands the
// transcript as the notebook page's job does; its Settled, which runs only once that transcript has
// landed on the page, deletes from the container's assets each transcript SVG the page held before that
// no block of the container holds now (heldInDocument). It touches nothing of a notebook. A page
// with no image, or one whose image is no address, has a job that changes nothing and fails with
// TranscriptNothingToRead.
func (r *PageTranscripts) imageJob(id, uuid string, page domain.SieveBlock) *block.ProcessorJob {
	const label = "Transcribing an image"
	image := strings.TrimSpace(page.StringAttr(AttrPageImage))
	addr, err := domain.ResolveAssetReference(image, domain.NewContainerAddress(uuid))
	if image == "" || err != nil || addr.Container == "" {
		return &block.ProcessorJob{
			Category: block.CategoryAI,
			Label:    label,
			Job:      services.NewJob(id, func() (any, error) { return nil, errors.New(TranscriptNothingToRead) }),
		}
	}
	key := addr.String()
	held := r.notes.registry.HeldAssets(page, domain.NewContainerAddress(uuid))
	return &block.ProcessorJob{
		Category: block.CategoryAI,
		Label:    label,
		Job: r.transcriber.Job(id, func(transcribe func(string, domain.Address) (domain.PageTranscript, error)) (any, error) {
			if err := r.admit(); err != nil {
				return nil, err
			}
			transcript, err := transcribe(uuid, addr)
			if err == nil {
				var blocks []domain.SieveBlock
				if blocks, err = r.blocks(uuid, transcript, r.documentSVGs(uuid, page.ID, key)); err == nil {
					return pageTranscript{key: key, blocks: blocks}, nil
				}
			}
			logger.Warn("ink: transcribing an image failed", "container", uuid, "page", page.ID, "err", err.Error())
			return nil, errors.New(r.failure(err))
		}),
		Apply: func(result any, blk *domain.SieveBlock) {
			found, _ := result.(pageTranscript)
			blk.SetElements(AttrTranscript, domain.Elements(found.blocks))
			blk.Attrs[AttrTranscriptKey] = found.key
			blk.Attrs["status"] = string(domain.BlockStatusComplete)
			delete(blk.Attrs, "error")
		},
		Settled: func() {
			kept, ok := r.heldInDocument(uuid)
			if !ok {
				return
			}
			for _, asset := range r.superseded(page.ID, held, kept) {
				if err := r.assets.Delete(uuid, asset); err != nil {
					logger.Warn("ink: removing a superseded transcript's diagram", "container", uuid, "asset", asset, "err", err.Error())
				}
			}
		},
	}
}

// heldInDocument is every asset of container uuid that its blocks hold now, read as the container holds
// them, and false when the container cannot be read.
func (r *PageTranscripts) heldInDocument(uuid string) ([]string, bool) {
	blocks, err := r.jobs.Blocks(uuid)
	if err != nil {
		return nil, false
	}
	self := domain.NewContainerAddress(uuid)
	var kept []string
	for _, b := range blocks {
		kept = append(kept, r.notes.registry.HeldAssets(b, self)...)
	}
	return kept, true
}

// svgKeeper keeps the SVG of the diagram block id of a transcript beside the page, answering the address
// it is kept at.
type svgKeeper func(id string, svg []byte) (string, error)

// notebookSVGs keeps each SVG of the transcript of page of the notebook uuid at key in the notebook, as
// transcript-{page}-{key}-{diagram id}.svg.
func (r *PageTranscripts) notebookSVGs(uuid string, page link.ID, key string) svgKeeper {
	return func(id string, svg []byte) (string, error) {
		nb, err := r.notes.Load(uuid)
		if err != nil {
			return "", err
		}
		asset := r.assetKey(page.String(), key) + "-" + id + ".svg"
		if _, err := r.notes.saveAsset(nb, asset, svg); err != nil {
			return "", fmt.Errorf("ink: keeping a diagram of page %s of %s: %w", page, uuid, err)
		}
		return domain.NewLeafAddress(uuid, asset).String(), nil
	}
}

// documentSVGs keeps each SVG of the transcript of the page block page, held in container uuid, of the
// image at the address image, in the container's assets, as transcript-{page}-{short hash of image}-{diagram
// id}.svg.
func (r *PageTranscripts) documentSVGs(uuid, page, image string) svgKeeper {
	sum := sha256.Sum256([]byte(image))
	return func(id string, svg []byte) (string, error) {
		asset := r.assetKey(page, hex.EncodeToString(sum[:4])) + "-" + id + ".svg"
		if _, err := r.assets.Save(uuid, asset, svg); err != nil {
			return "", fmt.Errorf("ink: keeping a diagram of page %s of %s: %w", page, uuid, err)
		}
		return domain.NewLeafAddress(uuid, asset).String(), nil
	}
}

// settled is what follows the written end of the job on page of uuid, which drew it at drawn and
// held the assets held before: each transcript SVG of the page it held and holds no longer is
// deleted, and the page is due again when its key has moved from drawn.
func (r *PageTranscripts) settled(uuid string, page link.ID, drawn string, held []string) {
	if stored, ok := r.notes.storedPage(uuid, page); ok {
		r.dropSuperseded(uuid, page, held, stored)
	}
	if _, key, err := r.page(uuid, page); err == nil && key != drawn {
		if err := r.notes.updatePage(uuid, page, NewInkPageKind(r.notes.registry).MarkDue); err != nil {
			logger.Warn("ink: marking a page due", "container", uuid, "page", page.String(), "err", err.Error())
		}
	}
}

// dropSuperseded deletes each transcript SVG of page of uuid among held that stored, the page as
// stored now, holds no longer.
func (r *PageTranscripts) dropSuperseded(uuid string, page link.ID, held []string, stored domain.SieveBlock) {
	gone := r.superseded(page.String(), held, r.notes.registry.HeldAssets(stored, domain.NewContainerAddress(uuid)))
	if len(gone) == 0 {
		return
	}
	nb, err := r.notes.Load(uuid)
	if err != nil {
		logger.Warn("ink: removing a superseded transcript's diagrams", "container", uuid, "err", err.Error())
		return
	}
	for _, asset := range gone {
		if err := r.notes.deleteAsset(nb, asset); err != nil {
			logger.Warn("ink: removing a superseded transcript's diagram", "container", uuid, "asset", asset, "err", err.Error())
		}
	}
}

// superseded are the transcript SVGs of the page block page among held that kept does not hold.
func (r *PageTranscripts) superseded(page string, held, kept []string) []string {
	var gone []string
	for _, asset := range held {
		if strings.HasPrefix(asset, r.assetKey(page, "")) && !slices.Contains(kept, asset) {
			gone = append(gone, asset)
		}
	}
	return gone
}

// failure is what the transcriber is told of a transcript that ended in err.
func (r *PageTranscripts) failure(err error) string {
	if errors.Is(err, ErrNoDrawer) {
		return TranscriptNoDrawer
	}
	return "The page could not be transcribed: " + err.Error()
}

// blocks are the blocks of transcript, a transcript of a page of uuid, in its order, each drawn SVG kept
// by keep. A part with nothing in it is left out.
func (r *PageTranscripts) blocks(uuid string, transcript domain.PageTranscript, keep svgKeeper) ([]domain.SieveBlock, error) {
	var out []domain.SieveBlock
	for _, part := range transcript.Parts {
		if strings.TrimSpace(part.Type) == domain.TranscriptPartDiagram {
			if strings.TrimSpace(part.Source) == "" {
				continue
			}
			blk, err := r.diagram(uuid, part, keep)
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

// diagram is the diagram block of part, a part of the transcript of a page of uuid: Mermaid unless part
// names PlantUML, and a PlantUML diagram drawn and its SVG kept by keep, or marked as not drawn.
func (r *PageTranscripts) diagram(uuid string, part domain.TranscriptPart, keep svgKeeper) (domain.SieveBlock, error) {
	engine := "mermaid"
	if strings.EqualFold(strings.TrimSpace(part.Language), "plantuml") {
		engine = "plantuml"
	}
	registry := r.notes.registry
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
		logger.Info("ink: a transcript's PlantUML diagram was not drawn", "container", uuid, "err", err.Error())
		drawn.NotDrawn(&blk, r.notDrawn(err))
		return blk, nil
	}
	at, err := keep(id, svg)
	if err != nil {
		return domain.SieveBlock{}, err
	}
	drawn.Drawn(&blk, at)
	return blk, nil
}

// notDrawn is what a transcriber is told of a diagram the drawer would not draw, err.
func (r *PageTranscripts) notDrawn(err error) error {
	if errors.Is(err, services.ErrPlantumlServerUnavailable) {
		return errors.New("no PlantUML server could be reached to draw this diagram")
	}
	return errors.New("PlantUML could not draw this diagram")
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

// assetKey is the key every SVG of the transcript of the page block page at key begins with; with key
// "" it is the prefix every one of the page's transcript assets shares, a transcript-{page}-{key}.json
// of an older Sieve included.
func (r *PageTranscripts) assetKey(page, key string) string {
	if key == "" {
		return "transcript-" + page + "-"
	}
	return "transcript-" + page + "-" + key
}

// ReconcileJob is Reconcile, as a job of ReconcileJobCategory.
func (r *PageTranscripts) ReconcileJob() services.JobDescriptor {
	return services.JobDescriptor{
		Category: ReconcileJobCategory,
		Meta:     domain.JobInfo{Label: "Checking notebooks' transcripts"},
		Job:      services.NewJob(ident.New(), func() (any, error) { r.Reconcile(); return nil, nil }),
	}
}

// Reconcile is the pass made when a library opens, over every Digital Note in it: a page with a
// transcript-{page}-{key}.json file of an older Sieve and no transcript of its own takes the file's
// blocks, ids and all, and its key, COMPLETE when that key is the page's now and otherwise PENDING, the
// file at the page's key preferred; once that is stored, the page's files are deleted, as they are for a
// page that has its transcript already. A file that does not parse, or names a page the note does not
// have, is logged and left. A page with an image file and no image gets it, and a PENDING page whose
// transcript is of its key now is COMPLETE. A note with a page left being transcribed by a Sieve that
// stopped has its jobs recovered (PageJobs.RecoverJobs). A note needing none of that is not read past
// its content file.
func (r *PageTranscripts) Reconcile() {
	found, err := r.notes.find(nil)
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

// reconcile is Reconcile of notebook uuid.
func (r *PageTranscripts) reconcile(uuid string) error {
	nb, err := r.notes.Load(uuid)
	if err != nil {
		return err
	}
	kind := NewInkPageKind(r.notes.registry)
	pages := map[string]domain.SieveBlock{}
	need, stuck := false, false
	for _, pg := range nb.Pages() {
		pages[pg.ID] = pg
		switch kind.Status(&pg) {
		case domain.BlockStatusDispatched:
			stuck = true
		case domain.BlockStatusPending:
			need = true
		}
	}
	if stuck {
		defer r.jobs.RecoverJobs(uuid)
	}
	files := map[string][]string{}
	images := map[string][]string{}
	for _, a := range nb.Assets() {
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
		has := kind.Transcribed(&pg)
		for _, name := range names {
			kept, ok := r.readKept(nb, name)
			if !ok {
				continue
			}
			drop = append(drop, name)
			if has {
				continue
			}
			has = true
			status := domain.BlockStatusPending
			if kept.Key == keys[id] {
				status = domain.BlockStatusComplete
			}
			blocks := kept.blocks()
			steps = append(steps, func(p *domain.SieveBlock) {
				p.SetElements(AttrTranscript, blocks)
				p.Attrs[AttrTranscriptKey] = kept.Key
				p.Attrs["status"] = string(status)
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
		if key := keys[id]; key != "" && kind.Status(&pg) == domain.BlockStatusPending && r.current(pg, key) {
			steps = append(steps, func(p *domain.SieveBlock) {
				if kind.Status(p) == domain.BlockStatusPending && r.current(*p, key) {
					p.Attrs["status"] = string(domain.BlockStatusComplete)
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
	saved, err := r.notes.Update(uuid, func(nb *domain.Notebook) {
		for id, edit := range edits {
			nb.EditPage(id, edit)
		}
	})
	if err != nil {
		return err
	}
	for _, name := range drop {
		if err := r.notes.deleteAsset(saved, name); err != nil {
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

// readKept is the transcript the asset name of nb holds; false, logged, when it cannot be read or parsed.
func (r *PageTranscripts) readKept(nb *domain.Notebook, name string) (keptTranscript, bool) {
	asset, err := r.notes.loadAsset(nb, name)
	if err != nil {
		logger.Warn("ink: a kept transcript cannot be read", "container", nb.UUID(), "asset", name, "err", err.Error())
		return keptTranscript{}, false
	}
	var kept keptTranscript
	if err := json.Unmarshal(asset.Body(), &kept); err != nil || kept.Key == "" {
		logger.Warn("ink: a kept transcript does not parse", "container", nb.UUID(), "asset", name)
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
