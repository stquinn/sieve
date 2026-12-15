package notebook

import (
	"maps"
	"strconv"

	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
)

// StrokesKey is the asset key of a notebook's log, its source.
const StrokesKey = "strokes.jsonl"

// Provenance is where a notebook's log comes from, and how far this Sieve holds it.
type Provenance struct {
	// Companion is the companion's identity on the link.
	Companion string
	// SourceID is the companion's note id.
	SourceID link.ID
	// SyncedSeq is the seq of the last record of the source the notebook's facts describe; the
	// source asset holds at least that far.
	SyncedSeq uint32
}

// LoggedNotebook is a notebook as its tablet's log gives it at one cursor: the facts and pages a
// fold of the log and its provenance make, taken when it is built. Its facts are a
// domain.NotebookFacts (contract §5), written as .meta values; its pages are one block of
// domain.PageKind per page of the fold, in order, holding id, template and bounds, and its name
// when it has one, and, once the notebook has a uuid, its origin and the address of its log
// (InkPageKind.Place). It carries no ink, and nothing Sieve derived for a page: what a stored
// notebook holds of that is kept by Pages and Rebuild.
type LoggedNotebook struct {
	// container is the uuid of the fold's notebook, "" before it has one.
	container string
	facts     domain.NotebookFacts
	pages     []domain.SieveBlock
}

// NewLoggedNotebook is note, as replayed, from p.
func NewLoggedNotebook(note *StrokeBasedNote, p Provenance) LoggedNotebook {
	h := note.Header()
	l := LoggedNotebook{container: note.ID(), pages: make([]domain.SieveBlock, 0, note.PageCount())}
	for _, page := range note.Pages() {
		entry := map[string]interface{}{
			"id": page.ID.String(), "template": l.template(page.Template), "bounds": page.Bounds.String(),
		}
		if name := page.Name(); name != "" {
			entry["name"] = name
		}
		l.pages = append(l.pages, domain.SieveBlock{ID: page.ID.String(), Kind: domain.PageKind, Attrs: entry})
	}
	l.facts = domain.NotebookFacts{
		Title:      h.Title,
		Created:    note.Created(),
		PageAspect: l.number(h.PageAspect),
		Template:   l.noteTemplate(h.Template),
		Properties: note.Properties(),
		Device:     domain.NotebookDevice{ID: h.Device.ID, Name: h.Device.Name, Model: h.Device.Model},
		Companion:  p.Companion,
		SourceID:   p.SourceID.String(),
		SyncedSeq:  p.SyncedSeq,
	}
	return l
}

// Meta are the notebook's facts as the log gives them, without its source, as .meta values
// (domain.NotebookFacts.Meta).
func (l LoggedNotebook) Meta() map[string]string { return l.facts.Meta() }

// Born are the facts of the new notebook uuid as .meta values: Meta, with its source asset the
// absolute address of its log. It is what the notebook service creates the notebook with.
func (l LoggedNotebook) Born(uuid string) map[string]string {
	facts := l.facts
	facts.Source = domain.NewLeafAddress(uuid, StrokesKey).String()
	return facts.Meta()
}

// Pages are the notebook's pages as the log gives them, in order, each carrying the attrs Sieve
// derived (pageDerivedAttrs) for the page of the same id held, which may be nil; a page held does
// not hold carries nothing. Each page is placed in held's uuid, otherwise in the fold's, and in
// neither while both are "". Each page's attrs are a copy of its own.
func (l LoggedNotebook) Pages(held *domain.Notebook) []domain.SieveBlock {
	container := l.container
	if held != nil && held.UUID() != "" {
		container = held.UUID()
	}
	kind := NewInkPageKind()
	pages := make([]domain.SieveBlock, len(l.pages))
	for i, page := range l.pages {
		page.Attrs = maps.Clone(page.Attrs)
		if container != "" {
			kind.Place(&page, container)
		}
		if held != nil {
			if was, ok := held.Page(page.ID); ok {
				for _, key := range pageDerivedAttrs {
					if v, derived := was.Attrs[key]; derived {
						page.Attrs[key] = v
					}
				}
			}
		}
		pages[i] = page
	}
	return pages
}

// Rebuild makes nb the notebook the log gives: Meta set as its facts (domain.Notebook.SetFacts),
// and Pages(nb) its whole list of pages. The change is local until the notebook is written.
func (l LoggedNotebook) Rebuild(nb *domain.Notebook) {
	nb.SetFacts(l.Meta())
	nb.Rebuild(l.Pages(nb))
}

// Notebook is the notebook the log gives, as a notebook never stored: its .meta Meta and the counts
// of its pages (domain.Notebook.PageCounts).
func (l LoggedNotebook) Notebook() *domain.Notebook {
	pages := l.Pages(nil)
	meta := l.Meta()
	maps.Copy(meta, domain.NewNotebook(nil, nil, pages).PageCounts())
	return domain.NewNotebook(nil, meta, pages)
}

// template is a TemplateRef as a page's attr: nil, or {id, params} with params by name.
func (l LoggedNotebook) template(t *link.Template) interface{} {
	if t == nil {
		return nil
	}
	params := map[string]interface{}{}
	for _, p := range t.Params {
		params[p.Name] = l.number(p.Value)
	}
	return map[string]interface{}{"id": t.ID, "params": params}
}

// noteTemplate is a TemplateRef as the note's fact: nil, or its id and params by name.
func (l LoggedNotebook) noteTemplate(t *link.Template) *domain.NotebookTemplate {
	if t == nil {
		return nil
	}
	params := map[string]float64{}
	for _, p := range t.Params {
		params[p.Name] = l.number(p.Value)
	}
	return &domain.NotebookTemplate{ID: t.ID, Params: params}
}

// number is f as the float64 of its shortest binary32 form, so a fact reads as the log does.
func (l LoggedNotebook) number(f float32) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(float64(f), 'g', -1, 32), 64)
	return v
}
