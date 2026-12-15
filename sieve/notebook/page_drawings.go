package notebook

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"sieve/logger"
	"sieve/sieve/domain"
	"sieve/sieve/ink/link"
)

// drawingStamp reads what a kept drawing was made at off its root element.
var drawingStamp = regexp.MustCompile(`^<svg\b[^>]*\sdata-ink-key="([0-9a-f-]+)"[^>]*\sdata-ink-renderer="([^"]+)"`)

// PageDrawings keeps the drawing of a Digital Note's page — the SVG a view drew of it — beside
// the note's log, and names it in the page's drawing attr (AttrPageDrawing) as the asset's
// absolute address. The drawing of page P made at key K is the asset drawing-{P}-{K}.svg, so a
// drawing of another key is another address. A drawing says what it was made at on its root
// element, data-ink-key (an OpenNote key) before data-ink-renderer (the version of the renderer
// that drew it), and is only ever handed back to that renderer, with that key.
//
// Keeping a drawing writes its page through the notebook's one writer (NotebookService.Update),
// as naming a page's image does, so the page's ordinary update tells every view; it moves
// neither the log nor anything else of the page. It is safe for concurrent use.
type PageDrawings struct {
	notes *InkService
	// keeping is held while a drawing is saved, named and the drawings it supersedes deleted.
	keeping sync.Mutex
}

// NewPageDrawings keeps the drawings of the pages of the notes svc holds.
func NewPageDrawings(svc *InkService) *PageDrawings {
	return &PageDrawings{notes: svc}
}

// Kept is the drawing the page of the Digital Note in container uuid names in its drawing attr,
// when renderer made it, and the key it says it was made at; otherwise nil.
func (d *PageDrawings) Kept(uuid string, page link.ID, renderer string) (svg []byte, key string) {
	if renderer == "" {
		return nil, ""
	}
	nb, err := d.notes.digitalNote(uuid)
	if err != nil {
		return nil, ""
	}
	asset, ok := d.named(nb, page)
	if !ok {
		return nil, ""
	}
	kept, err := d.notes.notebooks.LoadAsset(nb, asset)
	if err != nil {
		return nil, ""
	}
	at, by, ok := d.stamp(kept.Body())
	if !ok || by != renderer {
		return nil, ""
	}
	return kept.Body(), at
}

// Keep saves svg as the drawing of page of the Digital Note in container uuid made at key, names
// it in the page's drawing attr, and then deletes every other drawing of the page. A drawing whose
// root does not say it was made at key is refused, as is a page the notebook does not hold.
// Keeping, again, the drawing the page names, by the renderer that made it, writes nothing.
func (d *PageDrawings) Keep(uuid string, page link.ID, key string, svg []byte) error {
	at, renderer, ok := d.stamp(svg)
	if !ok || at != key {
		return fmt.Errorf("ink: the drawing of page %s of %s does not say it was made at %s", page, uuid, key)
	}
	d.keeping.Lock()
	defer d.keeping.Unlock()
	nb, err := d.notes.digitalNote(uuid)
	if err != nil {
		return err
	}
	if _, held := nb.Page(page.String()); !held {
		return fmt.Errorf("%w: %s holds no page %s", ErrNoSuchPage, uuid, page)
	}
	asset := d.assetKey(page, key)
	if named, ok := d.named(nb, page); ok && named == asset {
		if kept, err := d.notes.notebooks.LoadAsset(nb, asset); err == nil {
			if _, by, ok := d.stamp(kept.Body()); ok && by == renderer {
				return nil
			}
		}
	}
	if _, err := d.notes.notebooks.SaveAsset(nb, asset, svg); err != nil {
		return fmt.Errorf("ink: keeping the drawing of page %s of %s: %w", page, uuid, err)
	}
	address := domain.NewLeafAddress(uuid, asset).String()
	if err := d.notes.updatePage(uuid, page, func(pg *domain.SieveBlock) { pg.Attrs[AttrPageDrawing] = address }); err != nil {
		return fmt.Errorf("ink: naming the drawing of page %s of %s: %w", page, uuid, err)
	}
	for _, a := range nb.Assets() {
		if a.Key() != asset && (strings.HasPrefix(a.Key(), d.assetKey(page, "")) || a.Key() == d.unnamedKey(page)) {
			if err := d.notes.notebooks.DeleteAsset(nb, a.Key()); err != nil {
				logger.Warn("ink: removing a superseded page drawing", "container", uuid, "asset", a.Key(), "err", err.Error())
			}
		}
	}
	return nil
}

// named is the key of the asset of nb that page names in its drawing attr; false when the page
// names none of nb's.
func (d *PageDrawings) named(nb *domain.Notebook, page link.ID) (string, bool) {
	pg, ok := nb.Page(page.String())
	if !ok {
		return "", false
	}
	addr, err := domain.ParseAddress(strings.TrimSpace(pg.StringAttr(AttrPageDrawing)))
	if err != nil || addr.IsContainer() || addr.Container != domain.NewContainerAddress(nb.UUID()).Container {
		return "", false
	}
	return addr.Leaf, true
}

// stamp is the key and the renderer svg's root says it was made at.
func (d *PageDrawings) stamp(svg []byte) (key, renderer string, ok bool) {
	end := bytes.IndexByte(svg, '>')
	if end < 0 {
		return "", "", false
	}
	m := drawingStamp.FindSubmatch(svg[:end+1])
	if m == nil {
		return "", "", false
	}
	return string(m[1]), string(m[2]), true
}

// assetKey is the key of the drawing of page made at key; with key "" it is the prefix every
// drawing of the page shares.
func (d *PageDrawings) assetKey(page link.ID, key string) string {
	if key == "" {
		return "drawing-" + page.String() + "-"
	}
	return "drawing-" + page.String() + "-" + key + ".svg"
}

// unnamedKey is the key of a drawing of page kept as notebook-{page}.svg, a name no page's drawing
// attr gives: it is never read, and Keep deletes it.
func (d *PageDrawings) unnamedKey(page link.ID) string {
	return "notebook-" + page.String() + ".svg"
}
