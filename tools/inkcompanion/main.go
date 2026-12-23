// Command inkcompanion is a scripted SieveInk tablet for looking at ink in Sieve without one: it
// listens on TCP and serves one generated notebook as link.ScriptedCompanion does, under a pairing
// key.
//
//	go run ./tools/inkcompanion -new-key
//	go run ./tools/inkcompanion -key "ABCD EFGH IJKL MNOP" -listen 127.0.0.1:47321
//
// Sieve dials it when the store's settings.json holds
//
//	"ink": {"enabled": true, "key": "<the key>", "tcp": "127.0.0.1:47321"}
//
// and no pairing step is needed. Run Sieve on a throwaway store with XDG_STATE_HOME and
// XDG_CONFIG_HOME set, never on a library in use.
package main

import (
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"time"

	"sieve/sieve/ink/link"
)

// notebook is the note the companion serves, as its flags describe it.
type notebook struct {
	// number tells this notebook from the others the companion can serve.
	number     int
	title      string
	pages      int
	strokes    int
	whiteboard bool
	// diary, when set, is the month (2006-01) the notebook is a diary's chunk of; its last page is
	// today's.
	diary string
	// newer ends the log with a record of an op no Sieve knows.
	newer bool
}

// id is the n-th of the ids the notebook is built from, in class: the note, a page or a stroke.
func (n notebook) id(class byte, i int) link.ID {
	return link.ID{0x01, 0x9a, 0, 0, 0, 0, 0x70, class, 0x80, 0, 0, 0, 0, 0, byte(i >> 8), byte(i)}
}

// note is the id of the notebook.
func (n notebook) note() link.ID { return n.id(0xa0, n.number) }

// page is the id of the page at index i.
func (n notebook) page(i int) link.ID { return n.id(0x10, 256*n.number+i+1) }

// log is the notebook as a log: its header, then each page and its strokes, a wavy line a row. The
// last page is unbounded when the notebook has a whiteboard.
func (n notebook) log() []link.Record {
	ruled := &link.Template{ID: "ruled", Params: []link.TemplateParam{{Name: "spacing", Value: 0.05}, {Name: "margin", Value: 0.12}}}
	recs := []link.Record{{
		Op: link.OpNoteHeader, Note: n.note(), CreatedMillis: 1_700_000_000_000, Title: n.title, PageAspect: 0.75, Template: ruled,
		Device: link.Device{ID: "inkcompanion", Name: "Scripted tablet", Model: "inkcompanion"},
	}}
	if n.diary != "" {
		recs = append(recs, link.Record{Op: link.OpNoteProperty, Key: "type", Values: []string{"diary"}},
			link.Record{Op: link.OpNoteProperty, Key: "period", Values: []string{n.diary}})
	}
	stroke := 0
	for p := 0; p < n.pages; p++ {
		bounds := link.BoundsFixed
		if n.whiteboard && p == n.pages-1 {
			bounds = link.BoundsUnbounded
		}
		recs = append(recs, link.Record{Op: link.OpPageAdd, Page: n.page(p), Index: uint32(p), Template: ruled, Bounds: bounds})
		for row := 0; row < n.strokes; row++ {
			stroke++
			recs = append(recs, link.Record{
				Op: link.OpStrokeAdd, Page: n.page(p), Stroke: n.id(0x40, stroke), Tool: link.ToolPen, WidthClass: 2,
				StartMillis: uint64(1000 * stroke), Points: n.line(row),
			})
		}
	}
	if n.diary != "" {
		recs = append(recs, link.Record{Op: link.OpPageProperty, Page: n.page(n.pages - 1), Key: "name", Values: []string{time.Now().Format(time.DateOnly)}})
	}
	if n.newer {
		recs = append(recs, link.Record{Op: 200})
	}
	for i := range recs {
		recs[i].Seq = uint32(i + 1)
	}
	return recs
}

// line is the points of the wavy line on row.
func (n notebook) line(row int) []link.Point {
	points := make([]link.Point, 0, 120)
	for i := 0; i < 120; i++ {
		x := 0.14 + float64(i)*0.006
		y := 0.12 + float64(row)*0.08 + 0.012*math.Sin(float64(i)/3+float64(row)) + 0.006*math.Sin(float64(i)/0.9)
		points = append(points, link.Point{X: float32(x), Y: float32(y), Pressure: 0.7, TMillis: uint32(i * 8)})
	}
	return points
}

// slowLink is a link whose every write waits delay first, so a catch-up takes long enough to watch.
type slowLink struct {
	io.ReadWriter
	delay time.Duration
}

func (s slowLink) Write(p []byte) (int, error) {
	time.Sleep(s.delay)
	return s.ReadWriter.Write(p)
}

// server serves a notebook to every Sieve that dials it.
type server struct {
	companion *link.ScriptedCompanion
	delay     time.Duration
}

// listen accepts on addr until the listener fails, serving each connection on its own goroutine.
func (s server) listen(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	fmt.Println("listening on", ln.Addr())
	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		go s.serve(conn)
	}
}

// serve runs one session over conn and says how it ended.
func (s server) serve(conn net.Conn) {
	defer conn.Close()
	var rw io.ReadWriter = conn
	if s.delay > 0 {
		rw = slowLink{ReadWriter: conn, delay: s.delay}
	}
	fmt.Println("session from", conn.RemoteAddr(), "ended:", s.companion.Serve(rw))
}

func main() {
	newKey := flag.Bool("new-key", false, "print a fresh pairing key and exit")
	key := flag.String("key", "", "the pairing key Sieve's settings hold")
	listen := flag.String("listen", "127.0.0.1:47321", "the address to listen on")
	title := flag.String("title", "Scripted notebook", "the notebook's title")
	pages := flag.Int("pages", 2, "how many pages the notebook has")
	strokes := flag.Int("strokes", 8, "how many strokes each page has")
	whiteboard := flag.Bool("whiteboard", false, "make the last page a whiteboard")
	number := flag.Int("notebook", 0, "which notebook to serve: each number, up to 255, is another one")
	diary := flag.String("diary", "", "make the notebook the diary chunk of this month, as 2026-12, its last page today's")
	newer := flag.Bool("newer", false, "end the notebook with a record only a newer Sieve understands")
	live := flag.Bool("live", false, "say the tablet is writing in the notebook")
	delay := flag.Duration("delay", 0, "wait this long before each write, to slow a catch-up down")
	flag.Parse()

	if *newKey {
		k, err := link.NewKey()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(k.Text())
		return
	}
	k, err := link.ParseKey(*key)
	if err != nil {
		fmt.Fprintln(os.Stderr, "inkcompanion: -key:", err)
		os.Exit(2)
	}
	n := notebook{number: *number, diary: *diary, newer: *newer, title: *title, pages: *pages, strokes: *strokes, whiteboard: *whiteboard}
	s := server{companion: link.NewScriptedCompanion(k, n.note(), n.page(0), n.log()), delay: *delay}
	s.companion.Live = *live
	if err := s.listen(*listen); err != nil {
		fmt.Fprintln(os.Stderr, "inkcompanion:", err)
		os.Exit(1)
	}
}
