package ink

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"sieve/sieve/ink/link"
	"sieve/sieve/ink/radio"
)

// linkKey is the pairing key every test companion holds.
var linkKey = link.Key{'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j'}

const companionID = "companion-identity"

// redialBase is the service's base pause between dials.
const redialBase = time.Second

func testID(n byte) link.ID {
	return link.ID{0x01, 0x9a, 0, 0, 0, 0, 0x70, 0, 0x80, 0, 0, 0, 0, 0, 0, n}
}

var (
	noteID = testID(0xa0)
	pageID = testID(0x11)
)

// strokesLog is a note of one fixed page holding n strokes, numbered from seq 1.
func strokesLog(n int) []link.Record {
	ops := []link.Record{
		{Op: link.OpNoteHeader, Note: noteID, CreatedMillis: 1_700_000_000_000, Title: "Strokes", PageAspect: 0.75},
		{Op: link.OpPageAdd, Page: pageID, Bounds: link.BoundsFixed},
	}
	for i := range n {
		ops = append(ops, link.Record{Op: link.OpStrokeAdd, Page: pageID, Stroke: testID(byte(0x40 + i)), Tool: link.ToolPen,
			WidthClass: 2, Points: []link.Point{{X: 0.25, Y: 0.5, Pressure: 0.75}}})
	}
	for i := range ops {
		ops[i].Seq = uint32(i + 1)
	}
	return ops
}

// testRadio hands out in-memory links to a scripted companion and records when each Dial was made.
type testRadio struct {
	memory *radio.Memory
	// hold makes every Dial wait for its context, as a scan that finds nothing does.
	hold atomic.Bool
	// fail, when set, is every Dial's error.
	fail atomic.Pointer[error]

	mu sync.Mutex
	// at is when each Dial was made, in order.
	at []time.Time
}

func newTestRadio(t *testing.T, companion *link.ScriptedCompanion) *testRadio {
	r := &testRadio{memory: radio.NewMemory(companionID, companion.Serve)}
	t.Cleanup(r.drop)
	return r
}

func (r *testRadio) Dial(ctx context.Context) (radio.Link, error) {
	r.mu.Lock()
	r.at = append(r.at, time.Now())
	r.mu.Unlock()
	if err := r.fail.Load(); err != nil {
		return nil, *err
	}
	if r.hold.Load() {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return r.memory.Dial(ctx)
}

// dialled is when each Dial was made, in order.
func (r *testRadio) dialled() []time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.at)
}

// drop closes the companion's end of every link, as the companion going out of range does.
func (r *testRadio) drop() { r.memory.Drop() }

// recordingObserver keeps each call it is told as a line.
type recordingObserver struct {
	mu    sync.Mutex
	lines []string
}

func (o *recordingObserver) add(format string, args ...any) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.lines = append(o.lines, fmt.Sprintf(format, args...))
}

// heard is every line so far.
func (o *recordingObserver) heard() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.lines)
}

func (o *recordingObserver) Began(companion string)       { o.add("began %s", companion) }
func (o *recordingObserver) Ended()                       { o.add("ended") }
func (o *recordingObserver) Notes(notes []link.NoteEntry) { o.add("notes %d", len(notes)) }
func (o *recordingObserver) Opened(_ link.ID, head, have uint32) {
	o.add("opened %d from %d", head, have)
}
func (o *recordingObserver) Committed(_ link.ID, rec link.Record) { o.add("committed %d", rec.Seq) }
func (o *recordingObserver) Done(_ link.ID, seq uint32, records int) {
	o.add("done %d after %d", seq, records)
}
func (o *recordingObserver) Live(note, _ link.ID)             { o.add("live %t", note != link.ID{}) }
func (o *recordingObserver) Ink(records []link.LiveRecord)    { o.add("ink %d", len(records)) }
func (o *recordingObserver) Refused(_ link.ID, reason string) { o.add("refused %s", reason) }
func (o *recordingObserver) Rewound(_ link.ID, seq uint32)    { o.add("rewound %d", seq) }
func (o *recordingObserver) Parked(_ link.ID, seq uint32, _ link.Op) {
	o.add("parked %d", seq)
}

// inkRig is a companion reached through a testRadio, the replicas a session keeps its notes in, an
// observer that records every session, and the service over them. It counts what its listener is
// told. A rig whose service is started is built inside a synctest bubble.
type inkRig struct {
	t         *testing.T
	companion *link.ScriptedCompanion
	radio     *testRadio
	replicas  *link.MemoryReplicas
	obs       *recordingObserver
	changes   atomic.Int32
	svc       *inkService
}

func newInkRig(t *testing.T, records []link.Record) *inkRig {
	t.Helper()
	rig := &inkRig{t: t, companion: link.NewScriptedCompanion(linkKey, noteID, pageID, records),
		replicas: link.NewMemoryReplicas(), obs: &recordingObserver{}}
	rig.radio = newTestRadio(t, rig.companion)
	rig.svc = NewInkService(rig.radio, rig).(*inkService)
	t.Cleanup(rig.svc.Stop)
	return rig
}

func (rig *inkRig) InkChanged() { rig.changes.Add(1) }

// start starts the service under key.
func (rig *inkRig) start(key link.Key) { rig.svc.Start(key, rig.replicas, rig.obs) }

// settled is the status once every other goroutine of the rig's bubble has done all it can
// without time passing; it fails the test unless ok holds of it.
func (rig *inkRig) settled(what string, ok func(Status) bool) Status {
	rig.t.Helper()
	synctest.Wait()
	st := rig.svc.Status()
	if !ok(st) {
		rig.t.Fatalf("not %s: %+v", what, st)
	}
	return st
}

// stop stops the service and fails unless Stop returned with no time passing and the link off.
func (rig *inkRig) stop() {
	rig.t.Helper()
	started := time.Now()
	rig.svc.Stop()
	if waited := time.Since(started); waited != 0 {
		rig.t.Errorf("Stop returned after %v", waited)
	}
	if phase := rig.svc.Status().Link.Phase; phase != LinkOff {
		rig.t.Errorf("stopped in %s", phase)
	}
}

func connected(st Status) bool { return st.Link.Phase == LinkConnected }
