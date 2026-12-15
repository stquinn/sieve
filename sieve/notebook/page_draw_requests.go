package notebook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"sieve/ident"
)

// ErrNoPageAnswer is a drawing asked of the page that it did not answer in time.
var ErrNoPageAnswer = errors.New("the page did not answer")

// pageAnswerWait is how long a drawing asked of the page waits for its answer.
const pageAnswerWait = 60 * time.Second

// PageDrawRequest is a drawing of one page of a Digital Note asked of the page, as a PNG. It
// carries everything the drawing needs: the page fetches nothing and needs no tab open. A fixed
// page is drawn whole, 1404 pixels wide; an unbounded page is drawn framed to all its ink with a
// margin, its longer side at most 4096 pixels. Only committed ink is drawn. The page answers it
// through NotebookService.PageDrawn under Request.
type PageDrawRequest struct {
	// Request is what the answer is given under.
	Request string `json:"request"`
	// Container is the note's uuid.
	Container string `json:"container"`
	// PageID is the page's id, the id of its block.
	PageID string `json:"pageId"`
	// PageKey is the hash of what is on the page, which the image is kept under.
	PageKey string `json:"pageKey"`
	// Bounds is "fixed" or "unbounded".
	Bounds string        `json:"bounds"`
	Page   InkPageExport `json:"page"`
}

// PageDrawEvents tells the page a drawing asked of it. An error wrapping ErrNoDrawer is no page
// there to ask.
type PageDrawEvents interface {
	PageDrawRequested(r PageDrawRequest) error
}

// PageDrawRequests is the PageDrawer that asks the page: it tells its PageDrawEvents a
// PageDrawRequest under a fresh request id and waits for the answer Drawn hands it under that id.
// It is safe for concurrent use, and a drawing holds no lock while it waits.
type PageDrawRequests struct {
	events PageDrawEvents

	mu      sync.Mutex
	pending map[string]chan DrawnPage
}

var _ PageDrawer = (*PageDrawRequests)(nil)

// NewPageDrawRequests asks the page through events.
func NewPageDrawRequests(events PageDrawEvents) *PageDrawRequests {
	return &PageDrawRequests{events: events, pending: map[string]chan DrawnPage{}}
}

// DrawPage asks the page to draw page and returns the PNG it answers with. No page to ask wraps
// ErrNoDrawer; no answer within the wait is ErrNoPageAnswer; ctx ending is ctx's error; a page that
// could not draw says why.
func (r *PageDrawRequests) DrawPage(ctx context.Context, page PageDrawing) ([]byte, error) {
	var export InkPageExport
	if err := json.Unmarshal(page.Export, &export); err != nil {
		return nil, fmt.Errorf("reading the export of page %s: %w", page.Page, err)
	}
	id := ident.New()
	answer := make(chan DrawnPage, 1)
	r.mu.Lock()
	r.pending[id] = answer
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.pending, id)
		r.mu.Unlock()
	}()
	timeout := time.After(pageAnswerWait)
	request := PageDrawRequest{Request: id, Container: page.Container, PageID: page.Page.String(), PageKey: page.Key,
		Bounds: page.Bounds.String(), Page: export}
	if err := r.events.PageDrawRequested(request); err != nil {
		return nil, err
	}
	select {
	case drawn := <-answer:
		if drawn.Error != "" {
			return nil, fmt.Errorf("the window could not draw the page: %s", drawn.Error)
		}
		return drawn.PNG, nil
	case <-timeout:
		return nil, ErrNoPageAnswer
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Drawn hands drawing to the DrawPage that asked for it under request. An answer nothing waits for,
// or a second answer to one request, is refused.
func (r *PageDrawRequests) Drawn(request string, drawing DrawnPage) error {
	r.mu.Lock()
	answer, ok := r.pending[request]
	delete(r.pending, request)
	r.mu.Unlock()
	if !ok {
		return fmt.Errorf("no drawing is waiting for %s", request)
	}
	answer <- drawing
	return nil
}

// InkPageExport is one page of a Digital Note as the ink renderer takes it: the note's header,
// the page itself, and the page's strokes in the order they were added.
type InkPageExport struct {
	Note    InkExportNote     `json:"note"`
	Page    InkExportPage     `json:"page"`
	Strokes []InkExportStroke `json:"strokes"`
}

// InkExportPage is the page an export is of.
type InkExportPage struct {
	// ID is the companion's page id.
	ID string `json:"id"`
	// Properties is the page's properties, each key to its values; {} when it has none.
	Properties map[string][]string `json:"properties"`
}

// InkExportNote is the header of the note a page belongs to.
type InkExportNote struct {
	// ID is the companion's note id.
	ID string `json:"id"`
	// Created is RFC 3339 in UTC.
	Created string `json:"created"`
	Title   string `json:"title"`
	// PageAspect is page width over page height.
	PageAspect float32 `json:"pageAspect"`
	// Template is the note's default page template; nil when it has none.
	Template *InkExportTemplate `json:"template"`
	Device   InkExportDevice    `json:"device"`
	// Properties is the note's properties, each key to its values; {} when it has none.
	Properties map[string][]string `json:"properties"`
}

// InkExportTemplate is a page template: its id and its parameters by name.
type InkExportTemplate struct {
	ID     string             `json:"id"`
	Params map[string]float64 `json:"params"`
}

// InkExportDevice is the tablet the note was written on.
type InkExportDevice struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Model string `json:"model"`
}

// InkExportStroke is one stroke on the page.
type InkExportStroke struct {
	ID         string `json:"id"`
	Tool       string `json:"tool"`
	WidthClass uint8  `json:"widthClass"`
	// StartMillis is milliseconds since the note's created.
	StartMillis uint64           `json:"startMillis"`
	Points      []InkExportPoint `json:"points"`
}

// InkExportPoint is one sampled pen point, in page units.
type InkExportPoint struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
	// Pressure is 0 to 1.
	Pressure float32 `json:"pressure"`
	// TMillis is milliseconds from the stroke's first point.
	TMillis uint32 `json:"tMillis"`
	TiltX   int8   `json:"tiltX"`
	TiltY   int8   `json:"tiltY"`
	// Size is always 0 in an export.
	Size float32 `json:"size"`
}
