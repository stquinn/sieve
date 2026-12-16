package notebook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"sieve/sieve/ink/link"
)

// askedPages is the PageDrawEvents a test asks the page through: it records each request, refuses
// it with refuse when that is set, and otherwise hands answer's drawing, when answer is set, to the
// requests it belongs to.
type askedPages struct {
	requests *PageDrawRequests
	refuse   error
	answer   func(PageDrawRequest) DrawnPage
	mu       sync.Mutex
	asked    []PageDrawRequest
}

func (a *askedPages) PageDrawRequested(r PageDrawRequest) error {
	a.mu.Lock()
	a.asked = append(a.asked, r)
	a.mu.Unlock()
	if a.refuse != nil {
		return a.refuse
	}
	if a.answer != nil {
		return a.requests.Drawn(r.Request, a.answer(r))
	}
	return nil
}

// last is the request asked last.
func (a *askedPages) last(t *testing.T) PageDrawRequest {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.asked) == 0 {
		t.Fatal("the page was asked nothing")
	}
	return a.asked[len(a.asked)-1]
}

// drawingOfPage1 is page 1, fixed, of a note whose export holds one stroke.
func drawingOfPage1(t *testing.T) PageDrawing {
	t.Helper()
	export, err := json.Marshal(InkPageExport{Note: InkExportNote{PageAspect: 0.75}, Strokes: []InkExportStroke{{ID: "s1"}}})
	if err != nil {
		t.Fatal(err)
	}
	return PageDrawing{Container: "0199aaaa-0000-7000-8000-000000000001", Page: page(1), Key: "k1", Bounds: link.BoundsFixed, Export: export}
}

// A drawing is asked of the page whole, under a request id of its own, and what the page answers
// under that id is the drawing: its PNG, or why it could not draw. No page to ask, a page that
// stays silent past the wait and a caller that gives up each end the drawing with their own error.
func TestPageDrawRequests_AsksThePageAndTakesItsAnswer(t *testing.T) {
	png := []byte("\x89PNG drawn")
	for _, tc := range []struct {
		name   string
		asked  func(*askedPages)
		ctx    func() context.Context
		want   []byte
		is     error
		saying string
	}{
		{"answered with a PNG", func(a *askedPages) {
			a.answer = func(PageDrawRequest) DrawnPage { return DrawnPage{PNG: png} }
		}, nil, png, nil, ""},
		{"a page that could not draw", func(a *askedPages) {
			a.answer = func(PageDrawRequest) DrawnPage { return DrawnPage{Error: "no 2d canvas context"} }
		}, nil, nil, nil, "no 2d canvas context"},
		{"no page to ask", func(a *askedPages) { a.refuse = fmt.Errorf("%w: no window is open", ErrNoDrawer) },
			nil, nil, ErrNoDrawer, "no window is open"},
		{"a page that stays silent", func(*askedPages) {}, nil, nil, ErrNoPageAnswer, ErrNoPageAnswer.Error()},
		{"a caller that gives up", func(*askedPages) {}, func() context.Context {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx
		}, nil, context.Canceled, context.Canceled.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				asked := &askedPages{}
				asked.requests = NewPageDrawRequests(asked)
				tc.asked(asked)
				ctx := context.Background()
				if tc.ctx != nil {
					ctx = tc.ctx()
				}
				drawn, err := asked.requests.DrawPage(ctx, drawingOfPage1(t))
				if string(drawn) != string(tc.want) || (tc.saying == "") != (err == nil) ||
					(tc.is != nil && !errors.Is(err, tc.is)) || (err != nil && !strings.Contains(err.Error(), tc.saying)) {
					t.Errorf("DrawPage: %q, %v; want %q, %v saying %q", drawn, err, tc.want, tc.is, tc.saying)
				}
				r := asked.last(t)
				if r.Request == "" || r.Container != "0199aaaa-0000-7000-8000-000000000001" || r.PageID != page(1).String() ||
					r.PageKey != "k1" || r.Bounds != "fixed" || r.Page.Note.PageAspect != 0.75 || len(r.Page.Strokes) != 1 {
					t.Errorf("asked %+v", r)
				}
			})
		})
	}
}

// A request takes one answer, under its own id: an answer under another id, a second answer and an
// answer to a request that has ended are refused.
func TestPageDrawRequests_TakesOneAnswerUnderTheRequestsID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		asked := &askedPages{}
		asked.requests = NewPageDrawRequests(asked)
		done := make(chan []byte, 1)
		go func() {
			drawn, _ := asked.requests.DrawPage(context.Background(), drawingOfPage1(t))
			done <- drawn
		}()
		synctest.Wait()
		id := asked.last(t).Request
		if err := asked.requests.Drawn("another id", DrawnPage{PNG: []byte("misdirected")}); err == nil {
			t.Error("an answer under another id was taken")
		}
		if err := asked.requests.Drawn(id, DrawnPage{PNG: []byte("drawn")}); err != nil {
			t.Fatalf("the answer under the request's id was refused: %v", err)
		}
		if err := asked.requests.Drawn(id, DrawnPage{PNG: []byte("again")}); err == nil {
			t.Error("a second answer to one request was taken")
		}
		if drawn := <-done; string(drawn) != "drawn" {
			t.Errorf("drawn %q, want the answer under the request's id", drawn)
		}
	})
}
