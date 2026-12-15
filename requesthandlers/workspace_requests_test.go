package requesthandlers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"sieve/sieve"
	"sieve/sieve/domain"
	"sieve/sieve/editor"
	"sieve/sieve/notebook"
	"sieve/sieve/protocol"
	"sieve/store"
	"sieve/store/filestore"
)

// pageDrawing is the workspace wire's harness holding a synced note of one fixed page, its page
// images drawn over the wire.
type pageDrawing struct {
	t     *testing.T
	wires *httptest.Server
	sp    *sieve.ServiceProvider
	h     *WsHandler
	note  string
	jsonl []byte
	// clock fires a waiting request's timeout when sent to.
	clock chan time.Time
}

// laterDrawer draws through the drawer it holds, given once the handler that drawer asks exists.
type laterDrawer struct{ notebook.PageDrawer }

func newPageDrawing(t *testing.T) *pageDrawing {
	t.Helper()
	drawer := &laterDrawer{}
	wires, sp, h, _ := newWsTestServerOver(t, 0, nil, newTestFileStore(t), nil, testSpellService(),
		func(w *notebook.Wiring) { w.Drawer = drawer })
	drawer.PageDrawer = NewInkPageDrawer(h.broadcast.Requests())
	sp.Registry.Register(notebook.NewInkPageKind(sp.Registry))
	sp.Nodes = editor.NewRouter(sp.Notebooks.Source())
	p := &pageDrawing{t: t, wires: wires, sp: sp, h: h, clock: make(chan time.Time, 1)}
	h.broadcast.requests.after = func(time.Duration) <-chan time.Time { return p.clock }
	for _, rec := range inkLog(inkStrokeAdd(inkPage1, inkStroke(1))) {
		line, err := rec.JSONLine()
		if err != nil {
			t.Fatal(err)
		}
		p.jsonl = append(p.jsonl, line...)
	}
	c := newStoredNotebook(t, sp.Store, sp.Notebooks, nil)
	if _, err := (store.OwnedAssets{Store: sp.Store}).Save(c.Storable(), notebook.StrokesKey, p.jsonl); err != nil {
		t.Fatal(err)
	}
	p.note = c.UUID()
	return p
}

// key is the page key of the note's page.
func (p *pageDrawing) key() string {
	p.t.Helper()
	key, err := notebook.ReadStrokeBasedNote(p.note, p.jsonl).PageKey(0)
	if err != nil {
		p.t.Fatal(err)
	}
	return key
}

// image asks the note's page images for its first page.
func (p *pageDrawing) image() (notebook.PageImage, error) {
	return p.sp.Notebooks.Images().Image(context.Background(), p.note, 0)
}

// pageImages are the page images in the note's directory.
func (p *pageDrawing) pageImages() []string {
	p.t.Helper()
	c, err := p.sp.Notebooks.Load(p.note)
	if err != nil {
		p.t.Fatal(err)
	}
	var out []string
	for _, a := range c.Assets() {
		if strings.HasPrefix(a.Key(), "page-") {
			out = append(out, a.Key())
		}
	}
	return out
}

// drawingClient is a workspace client that answers every ink-draw-page it reads with answer,
// and reports each request it answered.
type drawingClient struct {
	conn  *websocket.Conn
	asked chan protocol.InkDrawPageFrame
}

// dialDrawing connects a workspace client that answers with answer; nil answers nothing.
func (p *pageDrawing) dialDrawing(answer func(protocol.InkDrawPageFrame) protocol.InkPageDrawnFrame) *drawingClient {
	p.t.Helper()
	d := &drawingClient{conn: dialWorkspaceWS(p.t, p.wires), asked: make(chan protocol.InkDrawPageFrame, 8)}
	p.t.Cleanup(func() { d.conn.Close() })
	go func() {
		for {
			_, raw, err := d.conn.ReadMessage()
			if err != nil {
				return
			}
			var frame protocol.InkDrawPageFrame
			if json.Unmarshal(raw, &frame) != nil || frame.Type != protocol.TypeInkDrawPage {
				continue
			}
			d.asked <- frame
			if answer != nil {
				reply := answer(frame)
				reply.Type, reply.CorrelationID = protocol.TypeInkPageDrawn, frame.CorrelationID
				if d.conn.WriteJSON(reply) != nil {
					return
				}
			}
		}
	}()
	return d
}

// request is the next request d was asked, failing after frameWait.
func (d *drawingClient) request(t *testing.T) protocol.InkDrawPageFrame {
	t.Helper()
	select {
	case f := <-d.asked:
		return f
	case <-time.After(frameWait):
		t.Fatal("the client was asked nothing")
		return protocol.InkDrawPageFrame{}
	}
}

// aPNG is a small real PNG.
func aPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func drawnAs(img []byte) func(protocol.InkDrawPageFrame) protocol.InkPageDrawnFrame {
	return func(protocol.InkDrawPageFrame) protocol.InkPageDrawnFrame {
		return protocol.InkPageDrawnFrame{PNG: base64.StdEncoding.EncodeToString(img)}
	}
}

// A page image is asked of the client that connected last, which is sent the page whole; the PNG
// it answers with is the image and is kept. The kept image resolves through the Router to a file
// on disk.
func TestWorkspaceRequests_TheNewestClientDrawsThePageAndItIsKept(t *testing.T) {
	p := newPageDrawing(t)
	img := aPNG(t)
	p.dialDrawing(drawnAs([]byte("not this one")))
	newest := p.dialDrawing(drawnAs(img))

	drawn, err := p.image()
	if err != nil || !bytes.Equal(drawn.Asset.Body(), img) {
		t.Fatalf("Image: %v, %q", err, drawn.Asset.Body())
	}
	if drawn.Key != p.key() {
		t.Errorf("key %q, want %q", drawn.Key, p.key())
	}
	asked := newest.request(t)
	if asked.CorrelationID == "" || asked.Container != p.note || asked.PageID != inkPage1.String() || asked.PageKey != p.key() ||
		asked.Bounds != "fixed" || asked.Page.Note.PageAspect != 0.75 || len(asked.Page.Strokes) != 1 {
		t.Errorf("asked %+v", asked)
	}
	kept := p.pageImages()
	if len(kept) != 1 || kept[0] != "page-"+inkPage1.String()+"-"+p.key()+".png" {
		t.Fatalf("kept %v", kept)
	}
	node, err := p.sp.Nodes.Resolve(domain.NewLeafAddress(p.note, kept[0]))
	if err != nil || node.Path == "" {
		t.Fatalf("resolve: %+v, %v", node, err)
	}
	onDisk, err := os.ReadFile(filepath.Join(p.sp.Store.(*filestore.FileStore).Root(), node.Path))
	if err != nil || !bytes.Equal(onDisk, img) {
		t.Errorf("%s on disk: %v", node.Path, err)
	}
}

// A request asks the connection that joined last, and only it, and counts an answer only from
// that connection under the request's correlation id.
func TestWorkspaceRequests_AsksTheNewestConnectionAndHearsOnlyIt(t *testing.T) {
	b := NewWorkspaceBroadcast(nil, nil)
	earlier, asked := newRecordedConn(), newRecordedConn()
	b.join(earlier.wsConn)
	b.join(asked.wsConn)
	ids := make(chan string, 1)
	got := make(chan interface{}, 1)
	go func() {
		answer, err := b.Requests().Ask(context.Background(), func(id string) interface{} {
			ids <- id
			return protocol.NewInkDrawPageFrame(id, "note", "p", "k", "fixed", protocol.InkPageExport{})
		})
		if err != nil {
			answer = err
		}
		got <- answer
	}()
	var id string
	select {
	case id = <-ids:
	case <-time.After(frameWait):
		t.Fatal("nothing was asked")
	}

	if b.requests.answer(earlier.wsConn, id, "forged") {
		t.Error("an answer from a connection not asked was taken")
	}
	if b.requests.answer(asked.wsConn, "another id", "misdirected") {
		t.Error("an answer under another correlation id was taken")
	}
	if !b.requests.answer(asked.wsConn, id, "drawn") {
		t.Fatal("the answer of the connection asked was refused")
	}
	select {
	case answer := <-got:
		if answer != "drawn" {
			t.Errorf("answer %v, want the asked connection's", answer)
		}
	case <-time.After(frameWait):
		t.Fatal("Ask never returned")
	}
	if heard := earlier.heard(); len(heard) != 0 {
		t.Errorf("the earlier connection was asked %v", heard)
	}
	if heard := asked.heard(); len(heard) != 1 || heard[0]["type"] != protocol.TypeInkDrawPage || heard[0]["correlationId"] != id {
		t.Errorf("the newest connection was asked %v", heard)
	}
}

// A page nobody draws is an error, and nothing is kept: with no client the answer comes at once,
// a client that stays silent or leaves runs the request out, and a client that could not draw
// says why.
func TestWorkspaceRequests_APageNobodyDrawsIsAnError(t *testing.T) {
	for _, tc := range []struct {
		name   string
		client func(p *pageDrawing)
		is     error
		says   string
	}{
		{"no client connected", func(*pageDrawing) {}, notebook.ErrNoDrawer, ErrNoWorkspaceClient.Error()},
		{"a client that stays silent", func(p *pageDrawing) {
			c := p.dialDrawing(nil)
			go func() {
				<-c.asked
				p.clock <- time.Now()
			}()
		}, ErrNoWorkspaceAnswer, ErrNoWorkspaceAnswer.Error()},
		{"a client that leaves unanswered", func(p *pageDrawing) {
			c := p.dialDrawing(nil)
			go func() {
				<-c.asked
				c.conn.Close()
			}()
		}, ErrNoWorkspaceAnswer, ErrNoWorkspaceAnswer.Error()},
		{"a client that could not draw", func(p *pageDrawing) {
			p.dialDrawing(func(protocol.InkDrawPageFrame) protocol.InkPageDrawnFrame {
				return protocol.InkPageDrawnFrame{Error: "no 2d canvas context"}
			})
		}, nil, "no 2d canvas context"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPageDrawing(t)
			tc.client(p)
			_, err := p.image()
			if err == nil || (tc.is != nil && !errors.Is(err, tc.is)) || !strings.Contains(err.Error(), tc.says) {
				t.Errorf("Image: %v, want %v saying %q", err, tc.is, tc.says)
			}
			if kept := p.pageImages(); len(kept) != 0 {
				t.Errorf("kept %v", kept)
			}
		})
	}
	t.Run("asked directly with no client", func(t *testing.T) {
		p := newPageDrawing(t)
		if _, err := p.h.broadcast.Requests().Ask(context.Background(), func(string) interface{} { return nil }); !errors.Is(err, ErrNoWorkspaceClient) {
			t.Errorf("Ask: %v", err)
		}
	})
}

// A page the note does not have is ErrNoSuchPage, and asks no client anything.
func TestInkPageImage_AnUnknownPageIsNoSuchPage(t *testing.T) {
	p := newPageDrawing(t)
	client := newRecordedConn()
	p.h.broadcast.join(client.wsConn)
	for _, tc := range []struct {
		uuid string
		page int
	}{
		{"0199aaaa-0000-7000-8000-000000000000", 0},
		{p.note, 1},
		{p.note, -1},
	} {
		if _, err := p.sp.Notebooks.Images().Image(context.Background(), tc.uuid, tc.page); !errors.Is(err, notebook.ErrNoSuchPage) {
			t.Errorf("%s page %d: %v", tc.uuid, tc.page, err)
		}
	}
	if asked := client.heard(); len(asked) != 0 {
		t.Errorf("a client was asked %v", asked)
	}
}
