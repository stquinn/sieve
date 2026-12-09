package link

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
)

var testKey = Key{'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j'}

// recorder is an Observer that keeps what it is told, and calls opened, when set, at each HEAD and
// onCommit, when set, at each record committed.
type recorder struct {
	mu        sync.Mutex
	committed []uint32
	live      []ID
	livePages []ID
	rewound   []string
	refused   []string
	parked    []string
	done      chan uint32
	notes     chan struct{}
	opened    func(note ID)
	onCommit  func(rec Record)
}

func newRecorder() *recorder {
	return &recorder{done: make(chan uint32, 8), notes: make(chan struct{}, 8)}
}

func (r *recorder) Notes([]NoteEntry) {
	select {
	case r.notes <- struct{}{}:
	default:
	}
}
func (r *recorder) Opened(note ID, _, _ uint32) {
	if r.opened != nil {
		r.opened(note)
	}
}
func (r *recorder) Ink([]LiveRecord) {}
func (r *recorder) Refused(_ ID, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refused = append(r.refused, reason)
}
func (r *recorder) Done(_ ID, seq uint32, _ int) {
	r.done <- seq
}
func (r *recorder) Committed(_ ID, rec Record) {
	r.mu.Lock()
	r.committed = append(r.committed, rec.Seq)
	r.mu.Unlock()
	if r.onCommit != nil {
		r.onCommit(rec)
	}
}
func (r *recorder) Rewound(note ID, seq uint32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rewound = append(r.rewound, fmt.Sprintf("%x to %d", note[0], seq))
}

func (r *recorder) Parked(note ID, seq uint32, op Op) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.parked = append(r.parked, fmt.Sprintf("%x at %d, %s", note[0], seq, op))
}

// heardRewound is every rewind the recorder heard.
func (r *recorder) heardRewound() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.rewound...)
}
func (r *recorder) Live(note, page ID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.live = append(r.live, note)
	r.livePages = append(r.livePages, page)
}

// harness runs sessions against one companion over in-memory links. A harness is built inside a
// synctest bubble.
type harness struct {
	t         *testing.T
	companion *ScriptedCompanion
	replicas  *countingReplicas
	// obs is the observer of the last run.
	obs *recorder
}

// countingReplicas counts the replicas a session opens, and traces each Begin and Settle of them
// with the replica's cursor seq. When damageAt is set, the Append of the record at that seq, or
// the first Settle when damageAt is settleDamaged, rewinds the replica to rewindTo and is
// ErrRewound, once, as a replica finding its log damaged does.
type countingReplicas struct {
	*MemoryReplicas
	mu       sync.Mutex
	opened   int
	trace    []string
	damageAt uint32
	rewindTo uint32
}

// settleDamaged is a damageAt naming the first Settle.
const settleDamaged = ^uint32(0)

// damaged reports whether the event at seq is the damaged one, once, rewinding r if it is.
func (c *countingReplicas) damaged(seq uint32, r Replica) (bool, error) {
	c.mu.Lock()
	hit := c.damageAt != 0 && c.damageAt == seq
	if hit {
		c.damageAt = 0
	}
	c.mu.Unlock()
	if !hit {
		return false, nil
	}
	return true, r.Rewind(c.rewindTo)
}

func (c *countingReplicas) Open(note ID) (Replica, error) {
	c.mu.Lock()
	c.opened++
	c.mu.Unlock()
	r, err := c.MemoryReplicas.Open(note)
	return tracedReplica{r, c}, err
}

// takeTrace is the trace since it was last asked.
func (c *countingReplicas) takeTrace() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.trace
	c.trace = nil
	return t
}

func (c *countingReplicas) traced(event string, r Replica) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.trace = append(c.trace, fmt.Sprintf("%s at %d", event, r.Cursor().Seq))
}

// tracedReplica is a replica whose Begin and Settle are traced by its replicas.
type tracedReplica struct {
	Replica
	replicas *countingReplicas
}

func (r tracedReplica) Begin(head uint32) error {
	r.replicas.traced(fmt.Sprintf("begin %d", head), r.Replica)
	return r.Replica.Begin(head)
}

func (r tracedReplica) Settle() error {
	r.replicas.traced("settle", r.Replica)
	if hit, err := r.replicas.damaged(settleDamaged, r.Replica); hit {
		return errors.Join(ErrRewound, err)
	}
	return r.Replica.Settle()
}

func (r tracedReplica) Append(rec Record, body []byte) error {
	if hit, err := r.replicas.damaged(rec.Seq, r.Replica); hit {
		return errors.Join(ErrRewound, err)
	}
	return r.Replica.Append(rec, body)
}

// takeOpened is how many replicas were opened since it was last asked.
func (c *countingReplicas) takeOpened() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.opened
	c.opened = 0
	return n
}

func newHarness(t *testing.T, records []Record) *harness {
	return &harness{t: t, companion: NewScriptedCompanion(testKey, vectorNote, vectorPage, records),
		replicas: &countingReplicas{MemoryReplicas: NewMemoryReplicas()}}
}

// memoryLink is one end of an in-memory byte stream. Each direction holds what is written to it
// until it is read, as a radio link's buffers do, so a write never waits for the other end to read;
// everything that waits in it waits on a sync.Cond, so it runs inside a synctest bubble. Closing an
// end fails its own reads and writes, and the other end reads what was written before, then io.EOF.
type memoryLink struct{ in, out *memoryStream }

// newMemoryLinks are the two ends of a new in-memory link.
func newMemoryLinks() (ours, theirs *memoryLink) {
	toCompanion, toSieve := newMemoryStream(), newMemoryStream()
	return &memoryLink{in: toSieve, out: toCompanion}, &memoryLink{in: toCompanion, out: toSieve}
}

func (l *memoryLink) Read(p []byte) (int, error)  { return l.in.read(p) }
func (l *memoryLink) Write(p []byte) (int, error) { return l.out.write(p) }

func (l *memoryLink) Close() error {
	l.in.end(true)
	l.out.end(false)
	return nil
}

// memoryStream is one direction of a memoryLink: the bytes written and not yet read.
type memoryStream struct {
	mu                     sync.Mutex
	ready                  *sync.Cond
	buf                    []byte
	readerGone, writerGone bool
}

func newMemoryStream() *memoryStream {
	s := &memoryStream{}
	s.ready = sync.NewCond(&s.mu)
	return s
}

func (s *memoryStream) write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readerGone || s.writerGone {
		return 0, io.ErrClosedPipe
	}
	s.buf = append(s.buf, p...)
	s.ready.Broadcast()
	return len(p), nil
}

func (s *memoryStream) read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.buf) == 0 && !s.readerGone && !s.writerGone {
		s.ready.Wait()
	}
	switch {
	case s.readerGone:
		return 0, io.ErrClosedPipe
	case len(s.buf) == 0:
		return 0, io.EOF
	}
	n := copy(p, s.buf)
	s.buf = s.buf[n:]
	return n, nil
}

// end closes the reading end of the stream when reader, otherwise its writing end.
func (s *memoryStream) end(reader bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if reader {
		s.readerGone, s.buf = true, nil
	} else {
		s.writerGone = true
	}
	s.ready.Broadcast()
}

// run runs one session with key and p to its end and returns its error.
func (h *harness) run(key Key, p Plan) error {
	h.t.Helper()
	h.obs = newRecorder()
	_, ended, link := h.start(key, p, h.obs)
	defer link.Close()
	return h.end(ended)
}

// start runs a session with key and p, heard by obs, until it ends on the error sent on ended or
// link is closed.
func (h *harness) start(key Key, p Plan, obs *recorder) (s *Session, ended <-chan error, link io.Closer) {
	ours, theirs := newMemoryLinks()
	go func() {
		_ = h.companion.Serve(theirs)
		theirs.Close()
	}()
	done := make(chan error, 1)
	s = NewSession(ours, key, h.replicas, obs, p)
	go func() { done <- s.Run() }()
	return s, done, ours
}

// end is the error the session ended on, once the bubble has settled.
func (h *harness) end(ended <-chan error) error {
	h.t.Helper()
	synctest.Wait()
	select {
	case err := <-ended:
		return err
	default:
		h.t.Fatal("the session did not finish")
		return nil
	}
}

// answer is the answer that came on answer, once the bubble has settled.
func (h *harness) answer(answer <-chan error) error {
	h.t.Helper()
	synctest.Wait()
	select {
	case err := <-answer:
		return err
	default:
		h.t.Fatal("no answer came")
		return nil
	}
}

func (h *harness) held() *MemoryReplica { return h.replicas.Replica(vectorNote) }

// opens is every OPEN's haveSeq since it was last asked, once the bubble has settled; it fails the
// test unless there are n.
func (h *harness) opens(n int) []uint32 {
	h.t.Helper()
	synctest.Wait()
	var out []uint32
	for len(h.companion.Opens) > 0 {
		out = append(out, <-h.companion.Opens)
	}
	if len(out) != n {
		h.t.Fatalf("OPENs asked from %v, want %d of them", out, n)
	}
	return out
}

func TestCatchUpResumesFromTheCursor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, vectorRecords[:2])
		if err := h.run(testKey, Plan{CatchUp: true}); err != nil {
			t.Fatalf("first session: %v", err)
		}
		h.companion.SetRecords(vectorRecords)
		if err := h.run(testKey, Plan{CatchUp: true}); err != nil {
			t.Fatalf("second session: %v", err)
		}
		if have := h.opens(2); have[0] != 0 || have[1] != 2 {
			t.Errorf("OPENs asked from %v, want 0 then 2", have)
		}
		if got := h.held().Cursor().Seq; got != uint32(len(vectorRecords)) {
			t.Errorf("held %d", got)
		}
		h.replicas.takeOpened()
		if err := h.run(testKey, Plan{CatchUp: true}); err != nil {
			t.Fatalf("third session: %v", err)
		}
		h.opens(0)
		if n := h.replicas.takeOpened(); n != 0 {
			t.Errorf("a note known to be held to its head opened %d replicas", n)
		}
	})
}

// Each HEAD begins its note's catch-up at the head it names, and its DONE settles the replica
// holding every record before the observer hears it done.
func TestAHeadBeginsTheCatchUpThatItsDoneSettles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, vectorRecords[:2])
		if err := h.run(testKey, Plan{CatchUp: true}); err != nil {
			t.Fatal(err)
		}
		h.companion.SetRecords(vectorRecords)
		h.obs = newRecorder()
		_, ended, link := h.start(testKey, Plan{CatchUp: true}, h.obs)
		defer link.Close()
		all := uint32(len(vectorRecords))
		if seq := <-h.obs.done; seq != all {
			t.Errorf("done at %d", seq)
		}
		settled := h.replicas.takeTrace()
		if err := h.end(ended); err != nil {
			t.Fatal(err)
		}
		want := []string{"begin 2 at 0", "settle at 2", fmt.Sprintf("begin %d at 2", all), fmt.Sprintf("settle at %d", all)}
		if !slices.Equal(settled, want) {
			t.Errorf("traced %v by the second DONE, want %v", settled, want)
		}
	})
}

func TestAcksAreSentForWhatIsHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, vectorRecords)
		if err := h.run(testKey, Plan{CatchUp: true}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		select {
		case seq := <-h.companion.Acks:
			if seq != uint32(len(vectorRecords)) {
				t.Errorf("acked %d", seq)
			}
		default:
			t.Error("no ACK")
		}
	})
}

func TestAReplicaTheCompanionDisownsIsRewoundToNothingAndAskedForAgain(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(*ScriptedCompanion)
		aside int
	}{
		{"a HEAD whose hash differs", func(c *ScriptedCompanion) { c.CorruptHead = true }, len(vectorRecords)},
		{"REFUSE ahead", func(c *ScriptedCompanion) { c.RefuseAhead = true }, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t, vectorRecords[:2])
				if err := h.run(testKey, Plan{CatchUp: true}); err != nil {
					t.Fatal(err)
				}
				h.opens(1)
				h.companion.SetRecords(vectorRecords)
				c.setup(h.companion)
				if err := h.run(testKey, Plan{CatchUp: true}); err != nil {
					t.Fatal(err)
				}
				if have := h.opens(2); have[0] != 2 || have[1] != 0 {
					t.Errorf("OPENs asked from %v, want 2 then 0", have)
				}
				if aside := h.held().Aside(); len(aside) != 1 || len(aside[0]) != c.aside {
					t.Errorf("set aside %v", aside)
				}
				if heard := h.obs.heardRewound(); !slices.Equal(heard, []string{fmt.Sprintf("%x to 0", vectorNote[0])}) {
					t.Errorf("the observer heard %v rewound, want the note to 0 once", heard)
				}
				if got := h.held().Cursor().Seq; got != uint32(len(vectorRecords)) {
					t.Errorf("held %d", got)
				}
			})
		})
	}
}

// A replica that is ErrRewound — it found its log damaged on an Append or a Settle, or was rewound
// from another goroutine while records were in flight — has its note opened again from its cursor
// and the link kept; the observer hears the rewind from the session only when the session sent
// that OPEN, not when one was already unanswered.
func TestARewoundReplicaIsOpenedAgainFromItsCursorAndTheLinkKept(t *testing.T) {
	all := uint32(len(vectorRecords))
	for _, c := range []struct {
		name     string
		damageAt uint32
		// elsewhere rewinds from another goroutine at the record of this seq, and reopen then sends
		// OPEN from there too.
		elsewhere uint32
		reopen    bool
		rewindTo  uint32
		heard     []string
	}{
		{"an Append finds the log damaged", 4, 0, false, 2, []string{fmt.Sprintf("%x to 2", vectorNote[0])}},
		{"a Settle finds the staged records damaged", settleDamaged, 0, false, 2, []string{fmt.Sprintf("%x to 2", vectorNote[0])}},
		{"a rewind elsewhere with records in flight", 0, 3, false, 1, []string{fmt.Sprintf("%x to 1", vectorNote[0])}},
		{"a rewind and an OPEN elsewhere with records in flight", 0, 3, true, 1, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t, vectorRecords)
				h.replicas.damageAt, h.replicas.rewindTo = c.damageAt, c.rewindTo
				obs := newRecorder()
				sessions := make(chan *Session, 1)
				elsewhere := c.elsewhere
				obs.onCommit = func(rec Record) {
					if elsewhere == 0 || rec.Seq != elsewhere {
						return
					}
					elsewhere = 0
					s := <-sessions
					done := make(chan error, 1)
					go func() {
						err := h.held().Rewind(c.rewindTo)
						if err == nil && c.reopen {
							err = s.Reopen(vectorNote)
						}
						done <- err
					}()
					if err := <-done; err != nil {
						t.Error(err)
					}
				}
				started, ended, link := h.start(testKey, Plan{CatchUp: true}, obs)
				sessions <- started
				defer link.Close()
				if err := h.end(ended); err != nil {
					t.Fatalf("the link was dropped: %v", err)
				}
				if have := h.opens(2); have[0] != 0 || have[1] != c.rewindTo {
					t.Errorf("OPENs asked from %v, want 0 then %d", have, c.rewindTo)
				}
				if got := h.held().Records(); uint32(len(got)) != all || h.held().Cursor().Seq != all {
					t.Errorf("held %d records at %d", len(got), h.held().Cursor().Seq)
				}
				if aside := h.held().Aside(); len(aside) != 1 {
					t.Errorf("kept %d logs aside", len(aside))
				}
				if heard := obs.heardRewound(); !slices.Equal(heard, c.heard) {
					t.Errorf("the observer heard %v rewound, want %v", heard, c.heard)
				}
			})
		})
	}
}

func TestOpAndDoneBeforeTheHeadAreIgnored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, vectorRecords)
		h.companion.StaleBeforeHead = true
		if err := h.run(testKey, Plan{CatchUp: true}); err != nil {
			t.Fatal(err)
		}
		if got := h.held().Cursor().Seq; got != uint32(len(vectorRecords)) {
			t.Errorf("held %d", got)
		}
	})
}

func TestAGapDropsTheLinkAndKeepsTheContiguousRecords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, vectorRecords)
		h.companion.GapAt = 3
		if err := h.run(testKey, Plan{CatchUp: true}); err == nil {
			t.Fatal("a gap was accepted")
		}
		if got := h.held().Cursor().Seq; got != 2 {
			t.Errorf("held %d", got)
		}
	})
}

// A record of an op this Sieve does not know parks its note: nothing of it from there is taken or
// acked, the observer hears it once, and the link is kept for the other note, which the catch-up
// still brings to its head and verifies against its HEAD, whether it is queued after the parked note
// or before it.
func TestARecordOfAnUnknownOpParksItsNoteAndKeepsTheLink(t *testing.T) {
	later := append(append(append([]Record{}, vectorRecords[:2]...), Record{Seq: 3, Op: 24}), vectorRecords[3:]...)
	for _, c := range []struct {
		name   string
		parked ID
	}{
		{"the first note queued", vectorNote},
		{"the last note queued", ID{0xff, 15: 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t, vectorRecords)
				other := ID{0xff, 15: 1}
				h.companion.SetNote(other, vectorRecords)
				if c.parked == vectorNote {
					h.companion.SetRecords(later)
				} else {
					h.companion.SetNote(other, later)
				}
				if err := h.run(testKey, Plan{CatchUp: true}); err != nil {
					t.Fatalf("the link was dropped: %v", err)
				}
				good := vectorNote
				if c.parked == vectorNote {
					good = other
				}
				if parked, held := h.replicas.Replica(c.parked).Cursor().Seq, h.replicas.Replica(good).Cursor(); parked != 2 || held != chainOf(t, vectorRecords) {
					t.Errorf("held the parked note to %d and the other to %d", parked, held.Seq)
				}
				want := []string{fmt.Sprintf("%x at 3, op(24)", c.parked[0])}
				h.obs.mu.Lock()
				parked, rewound := h.obs.parked, h.obs.rewound
				h.obs.mu.Unlock()
				if !slices.Equal(parked, want) || len(rewound) != 0 {
					t.Errorf("heard %v parked and %v rewound, want %v parked", parked, rewound, want)
				}
				if len(h.obs.done) != 1 {
					t.Errorf("heard %d notes done, want the other one", len(h.obs.done))
				}
				for len(h.companion.Acks) > 0 {
					if seq := <-h.companion.Acks; seq != 2 && seq != uint32(len(vectorRecords)) {
						t.Errorf("acked %d", seq)
					}
				}
			})
		})
	}
}

// chainOf is the cursor a replica holding records stands at.
func chainOf(t *testing.T, records []Record) Cursor {
	t.Helper()
	var c Cursor
	for _, r := range records {
		body, err := r.Body()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Accept(r, body); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func TestFollowOpensTheLiveNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, vectorRecords)
		h.companion.Live = true
		obs := newRecorder()
		_, ended, link := h.start(testKey, Plan{List: true, Follow: true}, obs)
		synctest.Wait()
		select {
		case seq := <-obs.done:
			if seq != uint32(len(vectorRecords)) {
				t.Errorf("done at %d", seq)
			}
		default:
			t.Fatal("the live note was not caught up")
		}
		link.Close()
		if err := h.end(ended); err == nil {
			t.Error("a following session ended without its link closing")
		}
		obs.mu.Lock()
		defer obs.mu.Unlock()
		if len(obs.live) != 1 || obs.live[0] != vectorNote || len(obs.committed) != len(vectorRecords) {
			t.Errorf("live %v, committed %v", obs.live, obs.committed)
		}
	})
}

// META sent while the session runs reaches the companion, cut to its limits; before the handshake
// and after Run has returned it is ErrNotRunning and nothing is written.
func TestSendMetaReachesTheCompanionOnlyWhileTheSessionRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, vectorRecords)
		meta := Meta{vectorNote, strings.Repeat("t", 600), []string{"k", "budget, rough"}, []string{"Work"}, "A line.", 6, NamedByUser}
		unstarted := NewSession(&bytes.Buffer{}, testKey, NewMemoryReplicas(), newRecorder(), Plan{})
		if err := unstarted.SendMeta(meta); !errors.Is(err, ErrNotRunning) {
			t.Errorf("before the handshake: %v", err)
		}

		obs := newRecorder()
		s, ended, link := h.start(testKey, Plan{List: true, Follow: true}, obs)
		<-obs.notes
		if err := s.SendMeta(meta); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		select {
		case got := <-h.companion.Metas:
			want := meta.Truncated()
			if got.Note != vectorNote || got.Title != want.Title || len(got.Title) != 512 || !slices.Equal(got.Keywords, meta.Keywords) ||
				!slices.Equal(got.Categories, meta.Categories) || got.Summary != meta.Summary || got.AsOfSeq != 6 || got.NamedBy != NamedByUser {
				t.Errorf("the companion received %+v", got)
			}
		default:
			t.Fatal("no META reached the companion")
		}
		link.Close()
		_ = h.end(ended)
		if err := s.SendMeta(meta); !errors.Is(err, ErrNotRunning) {
			t.Errorf("after Run returned: %v", err)
		}
		if got := h.companion.ReceivedMetas(); len(got) != 1 {
			t.Errorf("the companion received %d METAs, want 1", len(got))
		}
	})
}

// Truncated cuts each field to the companion's limit on a rune boundary and leaves what fits as it
// was.
func TestMetaTruncatedFitsTheCompanionsLimits(t *testing.T) {
	terms := func(n int, term string) []string { return slices.Repeat([]string{term}, n) }
	for _, tc := range []struct {
		name string
		in   Meta
		want Meta
	}{
		{"what fits", Meta{Title: "Kitchen", Keywords: []string{"a, b"}, Categories: []string{}, Summary: "One line."},
			Meta{Title: "Kitchen", Keywords: []string{"a, b"}, Categories: []string{}, Summary: "One line."}},
		{"a title at the limit", Meta{Title: strings.Repeat("t", 512)}, Meta{Title: strings.Repeat("t", 512)}},
		{"a long title", Meta{Title: strings.Repeat("t", 513)}, Meta{Title: strings.Repeat("t", 512)}},
		{"a title cut inside a rune", Meta{Title: strings.Repeat("t", 511) + "é"}, Meta{Title: strings.Repeat("t", 511)}},
		{"a long summary", Meta{Summary: strings.Repeat("s", 5000)}, Meta{Summary: strings.Repeat("s", 4096)}},
		{"a summary cut inside a rune", Meta{Summary: strings.Repeat("s", 4094) + "€"}, Meta{Summary: strings.Repeat("s", 4094)}},
		{"too many terms", Meta{Keywords: terms(70, "k"), Categories: terms(65, "c")}, Meta{Keywords: terms(64, "k"), Categories: terms(64, "c")}},
		{"a long term", Meta{Keywords: []string{strings.Repeat("k", 127) + "é", "short"}},
			Meta{Keywords: []string{strings.Repeat("k", 127), "short"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.in.Title != "" {
				tc.in.NamedBy, tc.want.NamedBy = NamedByAI, NamedByAI
			}
			got := tc.in.Truncated()
			if got.Title != tc.want.Title || got.Summary != tc.want.Summary || !slices.Equal(got.Keywords, tc.want.Keywords) ||
				!slices.Equal(got.Categories, tc.want.Categories) || got.NamedBy != tc.want.NamedBy {
				t.Errorf("Truncated = %+v", got)
			}
			if _, err := got.encode(); err != nil {
				t.Errorf("the truncated META does not encode: %v", err)
			}
		})
	}
}

// META is valid when namedBy is ai or user exactly when the title is not empty; Sieve sends no other,
// and a companion drops one it receives without dropping the link.
func TestMetaNamedByPairsWithTheTitle(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   Meta
		ok   bool
	}{
		{"ai title", Meta{Title: "T", NamedBy: NamedByAI}, true},
		{"user title", Meta{Title: "T", NamedBy: NamedByUser}, true},
		{"untitled", Meta{}, true},
		{"title with none", Meta{Title: "T"}, false},
		{"none with a title", Meta{Title: "T", NamedBy: ""}, false},
		{"a mark on no title", Meta{NamedBy: NamedByAI}, false},
		{"another word", Meta{Title: "T", NamedBy: "AI"}, false},
		{"hand", Meta{Title: "T", NamedBy: "hand"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.in.Valid(); (err == nil) != tc.ok {
				t.Errorf("Valid = %v, want ok %t", err, tc.ok)
			}
			if _, err := tc.in.encode(); (err == nil) != tc.ok {
				t.Errorf("encode = %v, want ok %t", err, tc.ok)
			}
			if err := tc.in.Truncated().Valid(); (err == nil) != tc.ok {
				t.Errorf("Truncated().Valid = %v, want ok %t", err, tc.ok)
			}
		})
	}
}

// A META in the version 1 layout is a malformed frame and a META that breaks the namedBy rule is
// dropped; the link stays up in the second case, and the next valid META is received.
func TestScriptedCompanionDropsAMetaBreakingTheNamedByRule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, vectorRecords)
		obs := newRecorder()
		s, ended, link := h.start(testKey, Plan{List: true, Follow: true}, obs)
		<-obs.notes
		bad := newFrame(frameMeta).id(vectorNote).string("Title").strings(nil).strings(nil).string("").u32(6).string("hand").b
		if err := s.stream.writeIf(func() bool { return true }, bad); err != nil {
			t.Fatal(err)
		}
		if err := s.SendMeta(Meta{Note: vectorNote, Title: "T", AsOfSeq: 6, NamedBy: NamedByUser}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		select {
		case got := <-h.companion.Metas:
			if got.Title != "T" || got.NamedBy != NamedByUser {
				t.Errorf("the companion received %+v", got)
			}
		default:
			t.Fatal("the link did not survive a META that broke the namedBy rule")
		}
		if got := h.companion.ReceivedMetas(); len(got) != 1 {
			t.Errorf("the companion kept %d METAs, want 1", len(got))
		}
		link.Close()
		_ = h.end(ended)
	})
}

// An OPEN-NOTE sent while the session runs carries the page asked for and is answered by the LIVE
// it brings, naming the page the companion now shows, which a following session then catches up;
// or by the companion's refusal with its reason, which the observer never hears as a refused OPEN.
func TestOpenNoteMidSessionIsAnsweredByLiveOrARefusal(t *testing.T) {
	second := ID{0xee, 15: 2}
	records := append(append([]Record{}, vectorRecords[:5]...), Record{Seq: 6, Op: OpPageAdd, Page: second, Bounds: BoundsFixed})
	for _, c := range []struct {
		name     string
		answer   OpenNoteAnswer
		page     ID
		want     string
		livePage ID
	}{
		{"live at the page asked for", OpenNoteAnswer{}, second, "", second},
		{"live, no page asked for", OpenNoteAnswer{}, ID{}, "", vectorPage},
		{"live, a page the note does not have", OpenNoteAnswer{}, ID{0xdd, 15: 3}, "", vectorPage},
		{"not in front", OpenNoteAnswer{Refuse: RefuseNotForeground}, second, RefuseNotForeground, ID{}},
		{"not offered", OpenNoteAnswer{Refuse: RefuseNotOffered}, second, RefuseNotOffered, ID{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t, records)
				h.companion.SetOpenNoteAnswer(c.answer)
				obs := newRecorder()
				s, ended, link := h.start(testKey, Plan{List: true, Follow: true}, obs)
				<-obs.notes
				answer, err := s.OpenNote(vectorNote, c.page)
				if err != nil {
					t.Fatal(err)
				}
				got := h.answer(answer)
				var refused *RefusedError
				switch {
				case c.want == "" && got != nil:
					t.Errorf("answered %v, want the note live", got)
				case c.want != "" && (!errors.As(got, &refused) || refused.Reason != c.want):
					t.Errorf("answered %v, want refused %s", got, c.want)
				}
				if c.want == "" {
					if seq := <-obs.done; seq != uint32(len(records)) {
						t.Errorf("the note opened was caught up to %d", seq)
					}
				}
				if asked := <-h.companion.OpenNotes; asked != (OpenNoteRequest{vectorNote, c.page}) {
					t.Errorf("OPEN-NOTE asked for %+v", asked)
				}
				link.Close()
				_ = h.end(ended)
				obs.mu.Lock()
				defer obs.mu.Unlock()
				if len(obs.refused) != 0 {
					t.Errorf("the observer heard %v refused", obs.refused)
				}
				if c.want == "" && (len(obs.livePages) != 1 || obs.livePages[0] != c.livePage) {
					t.Errorf("LIVE named pages %v, want %s", obs.livePages, c.livePage)
				}
			})
		})
	}
}

// A refused OPEN-NOTE of a note the catch-up is bringing to its head, or of one still queued for
// it, leaves the catch-up as it was: both notes reach their heads and no OPEN is refused.
func TestARefusedOpenNoteDoesNotDisturbTheCatchUp(t *testing.T) {
	other := ID{0xff, 15: 1}
	for _, c := range []struct {
		name   string
		target ID
	}{
		{"the note being caught up", vectorNote},
		{"a note queued for the catch-up", other},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t, vectorRecords)
				h.companion.SetNote(other, vectorRecords[:3])
				h.companion.SetOpenNoteAnswer(OpenNoteAnswer{Refuse: RefuseNotOffered})
				obs := newRecorder()
				answers := make(chan (<-chan error), 1)
				sessions := make(chan *Session, 1)
				obs.opened = func(note ID) {
					if note != vectorNote {
						return
					}
					answer, err := (<-sessions).OpenNote(c.target, ID{})
					if err != nil {
						t.Error(err)
					}
					answers <- answer
				}
				s, ended, link := h.start(testKey, Plan{CatchUp: true}, obs)
				sessions <- s
				defer link.Close()
				if err := h.end(ended); err != nil {
					t.Fatal(err)
				}
				var refused *RefusedError
				if got := h.answer(<-answers); !errors.As(got, &refused) || refused.Reason != RefuseNotOffered {
					t.Errorf("answered %v", got)
				}
				if a, b := h.replicas.Replica(vectorNote).Cursor().Seq, h.replicas.Replica(other).Cursor().Seq; a != uint32(len(vectorRecords)) || b != 3 {
					t.Errorf("caught up to %d and %d", a, b)
				}
				if len(obs.refused) != 0 {
					t.Errorf("the observer heard %v refused", obs.refused)
				}
			})
		})
	}
}

// OPEN-NOTE and Reopen are ErrNotRunning before the handshake and after Run has returned, and an
// OPEN-NOTE still awaited when the session ends is answered ErrNotRunning.
func TestOpenNoteOutsideARunningSessionIsErrNotRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, vectorRecords)
		unstarted := NewSession(&bytes.Buffer{}, testKey, NewMemoryReplicas(), newRecorder(), Plan{})
		if _, err := unstarted.OpenNote(vectorNote, vectorPage); !errors.Is(err, ErrNotRunning) {
			t.Errorf("before the handshake: %v", err)
		}
		if err := unstarted.Reopen(vectorNote); !errors.Is(err, ErrNotRunning) {
			t.Errorf("Reopen before the handshake: %v", err)
		}

		obs := newRecorder()
		s, ended, link := h.start(testKey, Plan{List: true}, obs)
		if err := h.end(ended); err != nil {
			t.Fatal(err)
		}
		link.Close()
		if _, err := s.OpenNote(vectorNote, vectorPage); !errors.Is(err, ErrNotRunning) {
			t.Errorf("after Run returned: %v", err)
		}
		if err := s.Reopen(vectorNote); !errors.Is(err, ErrNotRunning) {
			t.Errorf("Reopen after Run returned: %v", err)
		}

		h.companion.SetOpenNoteAnswer(OpenNoteAnswer{Silent: true})
		obs = newRecorder()
		s, ended, link = h.start(testKey, Plan{List: true, Follow: true}, obs)
		<-obs.notes
		answer, err := s.OpenNote(vectorNote, ID{})
		if err != nil {
			t.Fatal(err)
		}
		link.Close()
		_ = h.end(ended)
		if got := h.answer(answer); !errors.Is(got, ErrNotRunning) {
			t.Errorf("awaited as the session ended: %v", got)
		}
	})
}

func TestHandshakeFailsClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wrong := Key{}
		if err := newHarness(t, nil).run(wrong, Plan{List: true}); !errors.Is(err, ErrRefused) {
			t.Errorf("a wrong key: %v", err)
		}

		ours, theirs := net.Pipe()
		defer ours.Close()
		defer theirs.Close()
		go func() {
			rogue := newFrameStream(theirs)
			_ = rogue.write(newFrame(frameChallenge).u8(protocolVersion).raw(make([]byte, nonceBytes)).b)
			_, _ = rogue.read(limitBeforeProof)
			_ = rogue.write(newFrame(frameOK).raw(make([]byte, proofBytes)).b)
		}()
		if err := NewSession(ours, testKey, NewMemoryReplicas(), newRecorder(), Plan{List: true}).Run(); !errors.Is(err, ErrBadCompanion) {
			t.Errorf("a rogue companion: %v", err)
		}
	})
}

// TestSealedStreamFailsClosed runs a real handshake, then hands the session sealed frames damaged per case.
func TestSealedStreamFailsClosed(t *testing.T) {
	for _, c := range []struct {
		name   string
		damage func(frames [][]byte) []byte
	}{
		{"tampered", func(f [][]byte) []byte { w := bytes.Join(f, nil); w[len(w)-1] ^= 1; return w }},
		{"replayed", func(f [][]byte) []byte { return bytes.Join([][]byte{f[0], f[0]}, nil) }},
		{"truncated", func(f [][]byte) []byte { w := bytes.Join(f, nil); return w[:len(w)-3] }},
		{"reordered", func(f [][]byte) []byte { return bytes.Join([][]byte{f[1], f[0]}, nil) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			ours, theirs := net.Pipe()
			defer ours.Close()
			go func() {
				defer theirs.Close()
				stream := newFrameStream(theirs)
				cNonce := make([]byte, nonceBytes)
				_ = stream.write(newFrame(frameChallenge).u8(protocolVersion).raw(cNonce).b)
				frame, _ := stream.read(limitBeforeProof)
				in := &frameReader{b: frame[1:]}
				in.string()
				sNonce := append([]byte{}, in.take(nonceBytes)...)
				_ = stream.write(newFrame(frameOK).raw(testKey.CompanionProof(sNonce)).b)
				sessionKey, _ := testKey.SessionKey(cNonce, sNonce)
				var wire bytes.Buffer
				sealed := &frameStream{w: &wire}
				_ = sealed.upgrade(sessionKey, CompanionToSieve, SieveToCompanion)
				var frames [][]byte
				for _, plain := range [][]byte{newFrame(frameNotes).u32(0).b, newFrame(frameInk).b} {
					wire.Reset()
					_ = sealed.write(plain)
					frames = append(frames, append([]byte{}, wire.Bytes()...))
				}
				go func() { _, _ = io.Copy(io.Discard, theirs) }()
				_, _ = theirs.Write(c.damage(frames))
			}()
			if err := NewSession(ours, testKey, NewMemoryReplicas(), newRecorder(), Plan{List: true, Follow: true}).Run(); err == nil {
				t.Fatal("damage went unnoticed")
			}
		})
	}
}

func TestACompanionFrameOutsideTheProtocolIsAnError(t *testing.T) {
	s := NewSession(&bytes.Buffer{}, testKey, NewMemoryReplicas(), newRecorder(), Plan{})
	for _, frameType := range []byte{frameHello, frameList, frameOpen, frameAck, frameMeta, frameOpenNote, 99} {
		if _, err := s.handle([]byte{frameType}); err == nil {
			t.Errorf("frame type %d was taken", frameType)
		}
	}
}
