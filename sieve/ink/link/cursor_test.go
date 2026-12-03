package link

import (
	"bytes"
	"testing"
)

func TestCursorTakesOnlyTheNextSeq(t *testing.T) {
	first, _ := vectorRecords[0].Body()
	second, _ := vectorRecords[1].Body()
	third, _ := vectorRecords[2].Body()
	var c Cursor
	if err := c.Accept(vectorRecords[0], first); err != nil {
		t.Fatal(err)
	}
	held := c
	for _, r := range []struct {
		name   string
		record Record
		body   []byte
	}{
		{"a repeat", vectorRecords[0], first},
		{"a gap", vectorRecords[2], third},
	} {
		if err := c.Accept(r.record, r.body); err == nil {
			t.Errorf("%s was taken", r.name)
		}
		if c != held {
			t.Errorf("%s moved the cursor to %+v", r.name, c)
		}
	}
	if err := c.Accept(vectorRecords[1], second); err != nil || c.Seq != 2 {
		t.Errorf("seq 2 after 1: %+v, %v", c, err)
	}
}

// A replica held as JSON Lines reaches the same chain as the binary log it came from.
func TestCursorReplaysJSONLinesToTheBinaryChain(t *testing.T) {
	var fromBinary, fromLines Cursor
	var lines bytes.Buffer
	for _, r := range vectorRecords {
		body, _ := r.Body()
		if err := fromBinary.Accept(r, body); err != nil {
			t.Fatal(err)
		}
		line, err := r.JSONLine()
		if err != nil {
			t.Fatal(err)
		}
		lines.Write(line)
	}
	for _, line := range bytes.SplitAfter(bytes.TrimSuffix(lines.Bytes(), []byte("\n")), []byte("\n")) {
		r, err := ParseJSONLine(line)
		if err != nil {
			t.Fatal(err)
		}
		body, err := r.Body()
		if err != nil {
			t.Fatal(err)
		}
		if err := fromLines.Accept(r, body); err != nil {
			t.Fatal(err)
		}
	}
	if fromLines != fromBinary {
		t.Errorf("JSON Lines reached %+v, the binary log %+v", fromLines, fromBinary)
	}
}

// NewestStart is the latest start of any stroke added, in whatever order and erased since or not;
// text that spells the member names no stroke.
func TestNewestStart(t *testing.T) {
	stroke := func(n byte, start uint64) Record {
		return Record{Op: OpStrokeAdd, Page: ID{1}, Stroke: ID{n}, Tool: ToolPen, WidthClass: 2, StartMillis: start, Points: []Point{{X: 0.5, Y: 0.5, Pressure: 0.5, TMillis: 90}}}
	}
	header := Record{Op: OpNoteHeader, Note: ID{9}, Title: `"startMillis":999999`, PageAspect: 0.75}
	for _, tc := range []struct {
		name    string
		records []Record
		want    uint64
		found   bool
	}{
		{"no stroke", []Record{header}, 0, false},
		{"one at the start", []Record{header, stroke(1, 0)}, 0, true},
		{"the newest first, then erased", []Record{header, stroke(1, 5000), stroke(2, 40), {Op: OpStrokeRemove, Page: ID{1}, Stroke: ID{1}}}, 5000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log []byte
			for i, r := range tc.records {
				r.Seq = uint32(i + 1)
				line, err := r.JSONLine()
				if err != nil {
					t.Fatal(err)
				}
				log = append(log, line...)
			}
			if got, found := NewestStart(log); got != tc.want || found != tc.found {
				t.Errorf("NewestStart = %d, %v; want %d, %v", got, found, tc.want, tc.found)
			}
		})
	}
}
