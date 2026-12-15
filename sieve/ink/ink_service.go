// Package ink makes this Sieve the central for SieveInk companions: it dials a companion over a
// radio.Radio, runs a link.Session over each link, and dials again whenever the link ends. It
// deals only in the link's own types, note ids and records, and knows nothing of what is made of
// them: the replicas a session keeps and the observer it tells are handed to it at Start.
package ink

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"sieve/logger"
	"sieve/sieve/ink/link"
	"sieve/sieve/ink/radio"
)

// LinkPhase is where the link to a companion stands.
type LinkPhase string

const (
	LinkOff       LinkPhase = "off"
	LinkLooking   LinkPhase = "looking"
	LinkConnected LinkPhase = "connected"
)

// The problems a session can end on that the user must act on.
const (
	ProblemKeyRejected  = "key rejected — re-enter the key on the Boox"
	ProblemCompanionKey = "the companion could not prove the key"
)

// openAnswerWait is how long OpenNote waits for the companion's answer.
const openAnswerWait = 5 * time.Second

// LinkState is the link as the user sees it.
type LinkState struct {
	Phase LinkPhase
	// Companion is the identity of the companion connected to, "" unless Phase is LinkConnected.
	Companion string
	// Problem is the failure the last session ended on, kept until a session next connects; ""
	// when there is none.
	Problem string
}

// SessionNumbers are one session's measurements. The catch-up runs from the first note the
// session opens to bring it up to its head to the last such note done.
type SessionNumbers struct {
	// Companion is the companion's identity.
	Companion string
	// Connect is the time from the companion being seen to the stream being open.
	Connect time.Duration
	// Records is how many records the catch-up committed.
	Records int
	// Bytes is how many bytes the link received during the catch-up.
	Bytes int64
	// CatchUp is how long the catch-up took; zero when there was nothing to catch up.
	CatchUp time.Duration
}

// KBps is the catch-up's throughput in kilobytes a second, 0 when there was no catch-up.
func (n SessionNumbers) KBps() float64 {
	if n.CatchUp <= 0 {
		return 0
	}
	return float64(n.Bytes) / 1000 / n.CatchUp.Seconds()
}

// Status is what the service knows of the link.
type Status struct {
	// Supported is false once the radio has said this platform has no Bluetooth ink.
	Supported bool
	Link      LinkState
	// Session is the current session's numbers, otherwise the last one's; HasSession is false
	// before any session connected.
	Session    SessionNumbers
	HasSession bool
	// Offered is, by companion identity, the notes that companion offered on the last link it
	// listed on: those its last NOTES listed and those LIVE named. A companion that has not listed
	// since the service was built is absent.
	Offered map[string]map[link.ID]bool
}

// Offering is what a companion says of one note on the link open now.
type Offering int

const (
	// NotConnected is no session with the companion running now.
	NotConnected Offering = iota
	// Unlisted is a session with the companion running whose NOTES has not yet come.
	Unlisted
	// Offered is the companion having listed the note on this link, or LIVE having named it.
	Offered
	// Withdrawn is the companion having listed on this link without the note, and LIVE not having
	// named it.
	Withdrawn
)

// OpenOutcome is what came of asking the companion to open a note.
type OpenOutcome string

const (
	// OpenOpened is the companion showing the note, live.
	OpenOpened OpenOutcome = "opened"
	// OpenNoTablet is no companion connected.
	OpenNoTablet OpenOutcome = "no-tablet"
	// OpenOtherTablet is a companion connected that is not the one asked.
	OpenOtherTablet OpenOutcome = "other-tablet"
	// OpenRefused is the companion refusing, for OpenResult.Reason.
	OpenRefused OpenOutcome = "refused"
	// OpenNoAnswer is the companion not answering in time.
	OpenNoAnswer OpenOutcome = "no-answer"
)

// OpenResult is what came of asking the companion to open a note: the outcome and, when the
// companion refused, its REFUSE reason (link.RefuseNotForeground, link.RefuseNotOffered or another).
type OpenResult struct {
	Outcome OpenOutcome
	Reason  string
}

// Observer is told what each session does. Every call is made on the service's loop goroutine,
// one at a time: Began as a link opens, before its session runs; then the session's link.Observer
// calls; then Ended once the session has returned and its link is closed. A method must not block
// for long: the link waits while it runs.
type Observer interface {
	link.Observer
	// Began is a session with companion about to run.
	Began(companion string)
	// Ended is the session Began announced over: no link.Observer call of it follows.
	Ended()
}

// Listener hears that Status has changed.
type Listener interface {
	// InkChanged is Status having changed: the link's state, the session's numbers, what a companion
	// offers, or whether the radio is supported. It is called on one of the service's goroutines,
	// holding none of its locks, and must return promptly.
	InkChanged()
}

// InkService keeps the link to SieveInk companions. Between Start and Stop it dials a companion,
// runs one link.Session over each link that opens (catching up every note its replicas are behind
// on, then following the note shown live), and dials again whenever the link ends: after a base
// pause, doubled after each session in a row that the companion refused or could not prove the key
// on, up to a limit. A radio that says this platform has no Bluetooth ink is not dialled again
// until the next Start. It is safe for concurrent use.
//
// The acts and questions about a note concern the session running now, and only when it is with
// the companion named: with no such session, a question answers as for a note never offered and an
// act is link.ErrNotRunning.
type InkService interface {
	// Start begins dialling with key, keeping the notes in replicas and telling obs of each session;
	// it does nothing while the service is running.
	Start(key link.Key, replicas link.Replicas, obs Observer)
	// Stop ends the link and the loop, and returns once the open session has ended (Observer.Ended
	// has returned). The link is LinkOff after it.
	Stop()
	// Status is what the service knows of the link now.
	Status() Status
	// SendMeta sends m to companion (link.Session.SendMeta).
	SendMeta(companion string, m link.Meta) error
	// OpenNote asks companion to show note at page (link.Session.OpenNote) and waits a few seconds
	// at most for its answer. It may be called from any goroutine and never holds up the session.
	OpenNote(companion string, note, page link.ID) OpenResult
	// Reopen has companion send note again from its replica's cursor (link.Session.Reopen).
	Reopen(companion string, note link.ID) error
	// Listed is note as companion's last NOTES on this link listed it; false when it did not.
	Listed(companion string, note link.ID) (link.NoteEntry, bool)
	// KnownHead is the highest seq companion is known, on this link, to hold of note: the head it
	// listed it at, the head it answered an OPEN with or the last record it sent, whichever is
	// highest. False when the companion has not offered the note on this link: it neither listed
	// it, nor named it by LIVE, nor sent anything of it.
	KnownHead(companion string, note link.ID) (uint32, bool)
	// Offering is what companion says of note on the link open now.
	Offering(companion string, note link.ID) Offering
}

// inkService is the InkService over a radio.
type inkService struct {
	radio    radio.Radio
	listener Listener
	throttle time.Duration

	mu          sync.Mutex
	cancel      context.CancelFunc
	done        chan struct{}
	run         *sessionRun
	state       LinkState
	unsupported bool
	// radioProblem is the problem the radio itself last reported: Bluetooth off, or Sieve not
	// allowed to use it. It is shown until a Dial fails for another reason or succeeds.
	radioProblem string
	numbers      SessionNumbers
	hasNumbers   bool
	told         time.Time
	redial       redialPause
	// lastFailure is the error the last session ended on before connecting, "" after one connects.
	lastFailure string
	// offered is Status.Offered.
	offered map[string]map[link.ID]bool
}

// NewInkService is the service over r, telling l, which may be nil, each change of its Status. It
// does nothing until Start.
func NewInkService(r radio.Radio, l Listener) InkService {
	return &inkService{
		radio: r, listener: l, throttle: time.Second,
		state: LinkState{Phase: LinkOff}, redial: redialPause{base: time.Second, max: 30 * time.Second},
	}
}

func (s *inkService) Start(key link.Key, replicas link.Replicas, obs Observer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.done = cancel, make(chan struct{})
	s.redial.reset()
	go s.loop(ctx, s.done, key, replicas, obs)
}

func (s *inkService) Stop() {
	s.mu.Lock()
	cancel, done := s.cancel, s.done
	s.cancel, s.done = nil, nil
	s.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
	s.setState(LinkState{Phase: LinkOff})
}

func (s *inkService) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	offered := make(map[string]map[link.ID]bool, len(s.offered))
	for companion, notes := range s.offered {
		offered[companion] = maps.Clone(notes)
	}
	return Status{Supported: !s.unsupported, Link: s.state, Session: s.numbers, HasSession: s.hasNumbers, Offered: offered}
}

// session is the session running now with companion; nil when none is.
func (s *inkService) session(companion string) *sessionRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run == nil || s.run.link.Identity() != companion {
		return nil
	}
	return s.run
}

func (s *inkService) SendMeta(companion string, m link.Meta) error {
	run := s.session(companion)
	if run == nil {
		return link.ErrNotRunning
	}
	return run.session.SendMeta(m)
}

func (s *inkService) OpenNote(companion string, note, page link.ID) OpenResult {
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	if run == nil {
		return OpenResult{Outcome: OpenNoTablet}
	}
	if run.link.Identity() != companion {
		return OpenResult{Outcome: OpenOtherTablet}
	}
	answer, err := run.session.OpenNote(note, page)
	if err != nil {
		return OpenResult{Outcome: OpenNoTablet}
	}
	select {
	case err := <-answer:
		var refused *link.RefusedError
		switch {
		case err == nil:
			return OpenResult{Outcome: OpenOpened}
		case errors.As(err, &refused):
			return OpenResult{Outcome: OpenRefused, Reason: refused.Reason}
		default:
			return OpenResult{Outcome: OpenNoTablet}
		}
	case <-time.After(openAnswerWait):
		return OpenResult{Outcome: OpenNoAnswer}
	}
}

func (s *inkService) Reopen(companion string, note link.ID) error {
	run := s.session(companion)
	if run == nil {
		return link.ErrNotRunning
	}
	return run.session.Reopen(note)
}

func (s *inkService) Listed(companion string, note link.ID) (link.NoteEntry, bool) {
	run := s.session(companion)
	if run == nil {
		return link.NoteEntry{}, false
	}
	return run.listedEntry(note)
}

func (s *inkService) KnownHead(companion string, note link.ID) (uint32, bool) {
	run := s.session(companion)
	if run == nil {
		return 0, false
	}
	return run.knownHead(note)
}

func (s *inkService) Offering(companion string, note link.ID) Offering {
	run := s.session(companion)
	if run == nil {
		return NotConnected
	}
	return run.offering(note)
}

// loop runs sessions until ctx ends, pausing between them as redial says; a radio this platform
// does not support is not dialled again.
func (s *inkService) loop(ctx context.Context, done chan struct{}, key link.Key, replicas link.Replicas, obs Observer) {
	defer close(done)
	for {
		rejected := s.dial(ctx, key, replicas, obs)
		s.mu.Lock()
		unsupported := s.unsupported
		pause := s.redial.next(rejected)
		s.mu.Unlock()
		if unsupported {
			<-ctx.Done()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// dial dials once and, when a companion answers, runs one session over it to its end. It reports
// whether the companion refused this Sieve's key or could not prove it.
func (s *inkService) dial(ctx context.Context, key link.Key, replicas link.Replicas, obs Observer) bool {
	s.mu.Lock()
	problem := s.state.Problem
	s.mu.Unlock()
	s.setState(LinkState{Phase: LinkLooking, Problem: problem})
	l, err := s.radio.Dial(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return false
		}
		if errors.Is(err, radio.ErrBluetoothUnsupported) {
			s.mu.Lock()
			s.unsupported = true
			s.mu.Unlock()
			s.tell()
			return false
		}
		if errors.Is(err, radio.ErrBluetoothOff) || errors.Is(err, radio.ErrBluetoothNotAuthorised) {
			s.setRadioProblem(err.Error())
			return false
		}
		s.setRadioProblem("")
		logger.Debug("ink: no companion", "err", err.Error())
		return false
	}
	s.setRadioProblem("")
	run := &sessionRun{svc: s, link: l, received: &countedReader{r: l}, replicas: replicas, obs: obs}
	run.session = link.NewSession(run, key, replicas, run, link.Plan{CatchUp: true, Follow: true})
	s.mu.Lock()
	s.run = run
	delete(s.offered, l.Identity())
	s.mu.Unlock()
	obs.Began(l.Identity())
	stop := context.AfterFunc(ctx, func() { l.Close() })
	err = run.session.Run()
	stop()
	l.Close()
	obs.Ended()
	s.mu.Lock()
	s.run = nil
	s.mu.Unlock()
	return run.end(ctx, err)
}

// connected starts a session's numbers and enters the connected state.
func (s *inkService) connected(companion string, connect time.Duration) {
	s.mu.Lock()
	s.numbers, s.hasNumbers = SessionNumbers{Companion: companion, Connect: connect}, true
	s.redial.reset()
	s.lastFailure = ""
	s.mu.Unlock()
	s.setState(LinkState{Phase: LinkConnected, Companion: companion})
}

// setState enters state; a change is told to the listener.
func (s *inkService) setState(state LinkState) {
	s.mu.Lock()
	changed := s.state != state
	s.state = state
	s.mu.Unlock()
	if changed {
		s.tell()
	}
}

// setRadioProblem shows problem as the link's problem, and with "" withdraws the one it showed
// last, leaving a problem a session ended on in place.
func (s *inkService) setRadioProblem(problem string) {
	s.mu.Lock()
	state, shown := s.state, s.radioProblem
	s.radioProblem = problem
	s.mu.Unlock()
	if problem == shown {
		return
	}
	if problem != "" || state.Problem == shown {
		state.Problem = problem
		s.setState(state)
	}
}

// offer records listed as what companion offers this Sieve now, and tells the listener when a
// later listing changes it; the session being connected tells it of the first.
func (s *inkService) offer(companion string, listed map[link.ID]bool) {
	s.mu.Lock()
	prior, had := s.offered[companion]
	if s.offered == nil {
		s.offered = map[string]map[link.ID]bool{}
	}
	s.offered[companion] = listed
	s.mu.Unlock()
	if had && !maps.Equal(prior, listed) {
		s.tell()
	}
}

// tell tells the listener now.
func (s *inkService) tell() {
	s.mu.Lock()
	s.told = time.Now()
	s.mu.Unlock()
	if s.listener != nil {
		s.listener.InkChanged()
	}
}

// tellSoon tells the listener unless it was told within the throttle.
func (s *inkService) tellSoon() {
	s.mu.Lock()
	due := time.Since(s.told) >= s.throttle
	s.mu.Unlock()
	if due {
		s.tell()
	}
}

// sessionRun is one session: the link it runs over, counted as it is read, and what the companion
// has said on it. It is the session's link.Observer, keeping the link's bookkeeping and passing each
// call on to the observer the service was started with; it is called on the session's goroutine
// only.
type sessionRun struct {
	svc      *inkService
	session  *link.Session
	link     radio.Link
	received *countedReader
	replicas link.Replicas
	obs      Observer

	// listed is each note the companion listed on this connection, by note; nil until it lists.
	listedMu sync.Mutex
	listed   map[link.ID]link.NoteEntry
	// named are the notes LIVE named on this connection, which the companion offers as it offers
	// what it listed.
	named map[link.ID]bool
	// heard is the highest seq of each note the companion answered an OPEN at or sent a record
	// of on this connection.
	heard map[link.ID]uint32

	connected bool
	// pending are the notes the catch-up has still to bring to their heads.
	pending  map[link.ID]bool
	started  time.Time
	from     int64
	caughtUp int
}

var (
	_ link.Observer = (*sessionRun)(nil)
	_ io.ReadWriter = (*sessionRun)(nil)
)

func (r *sessionRun) Read(p []byte) (int, error)  { return r.received.Read(p) }
func (r *sessionRun) Write(p []byte) (int, error) { return r.link.Write(p) }

// Notes is a NOTES frame. The first is the sign the handshake held: the session is connected, and
// the notes past what the replicas hold are the catch-up.
func (r *sessionRun) Notes(notes []link.NoteEntry) {
	r.listedMu.Lock()
	r.listed = make(map[link.ID]link.NoteEntry, len(notes))
	for _, n := range notes {
		r.listed[n.ID] = n
	}
	offered := r.offeredLocked()
	r.listedMu.Unlock()
	r.svc.offer(r.link.Identity(), offered)
	if r.connected {
		r.obs.Notes(notes)
		return
	}
	r.connected = true
	r.pending = map[link.ID]bool{}
	for _, n := range notes {
		if have, err := r.replicas.Have(n.ID); err == nil && n.HeadSeq > have {
			r.pending[n.ID] = true
		}
	}
	r.obs.Notes(notes)
	r.svc.connected(r.link.Identity(), r.link.Elapsed())
}

// offeredLocked is every note the companion offers on this connection: those it listed and those
// LIVE named. r.listedMu is held.
func (r *sessionRun) offeredLocked() map[link.ID]bool {
	offered := make(map[link.ID]bool, len(r.listed)+len(r.named))
	for note := range r.listed {
		offered[note] = true
	}
	for note := range r.named {
		offered[note] = true
	}
	return offered
}

// name records note as named by LIVE, and so offered; once the companion has listed, the service
// is told what it now offers.
func (r *sessionRun) name(note link.ID) {
	r.listedMu.Lock()
	if r.named[note] {
		r.listedMu.Unlock()
		return
	}
	if r.named == nil {
		r.named = map[link.ID]bool{}
	}
	r.named[note] = true
	var offered map[link.ID]bool
	if r.listed != nil {
		offered = r.offeredLocked()
	}
	r.listedMu.Unlock()
	if offered != nil {
		r.svc.offer(r.link.Identity(), offered)
	}
}

// knownHead is InkService.KnownHead on this connection. It may be called from any goroutine.
func (r *sessionRun) knownHead(note link.ID) (uint32, bool) {
	r.listedMu.Lock()
	defer r.listedMu.Unlock()
	listed, isListed := r.listed[note]
	heard, isHeard := r.heard[note]
	return max(listed.HeadSeq, heard), isListed || isHeard || r.named[note]
}

// listedEntry is InkService.Listed on this connection. It may be called from any goroutine.
func (r *sessionRun) listedEntry(note link.ID) (link.NoteEntry, bool) {
	r.listedMu.Lock()
	defer r.listedMu.Unlock()
	n, ok := r.listed[note]
	return n, ok
}

// offering is InkService.Offering on this connection. It may be called from any goroutine.
func (r *sessionRun) offering(note link.ID) Offering {
	r.listedMu.Lock()
	defer r.listedMu.Unlock()
	if _, listed := r.listed[note]; listed || r.named[note] {
		return Offered
	}
	if r.listed == nil {
		return Unlisted
	}
	return Withdrawn
}

// hear records that the companion holds note to seq at least.
func (r *sessionRun) hear(note link.ID, seq uint32) {
	r.listedMu.Lock()
	defer r.listedMu.Unlock()
	if r.heard == nil {
		r.heard = map[link.ID]uint32{}
	}
	r.heard[note] = max(r.heard[note], seq)
}

// Opened is a HEAD: a note of the catch-up opened first starts its clock.
func (r *sessionRun) Opened(note link.ID, head, have uint32) {
	r.hear(note, head)
	r.obs.Opened(note, head, have)
	if r.pending[note] && r.started.IsZero() {
		r.started, r.from = time.Now(), r.received.n.Load()
	}
}

// Committed is a record appended to the note's replica; while the catch-up runs, the listener is
// told of its progress at most once a throttle.
func (r *sessionRun) Committed(note link.ID, rec link.Record) {
	r.hear(note, rec.Seq)
	r.obs.Committed(note, rec)
	if len(r.pending) > 0 {
		r.svc.tellSoon()
	}
}

// Done is the note at its head: a note of the catch-up done moves its numbers.
func (r *sessionRun) Done(note link.ID, seq uint32, records int) {
	r.obs.Done(note, seq, records)
	if !r.pending[note] {
		return
	}
	delete(r.pending, note)
	r.caughtUp += records
	r.measure()
}

func (r *sessionRun) Live(note, page link.ID) {
	if note != (link.ID{}) {
		r.name(note)
	}
	r.obs.Live(note, page)
}

func (r *sessionRun) Ink(records []link.LiveRecord) { r.obs.Ink(records) }

func (r *sessionRun) Rewound(note link.ID, seq uint32) { r.obs.Rewound(note, seq) }

// Parked is the note stopped at a record of an op this Sieve does not know: it leaves the catch-up.
func (r *sessionRun) Parked(note link.ID, seq uint32, op link.Op) {
	r.obs.Parked(note, seq, op)
	if r.pending[note] {
		delete(r.pending, note)
		r.measure()
	}
}

// Refused is an OPEN refused: unless the companion is only ahead, the note leaves the catch-up.
func (r *sessionRun) Refused(note link.ID, reason string) {
	r.obs.Refused(note, reason)
	if reason != link.RefuseAhead && r.pending[note] {
		delete(r.pending, note)
		r.measure()
	}
}

// measure writes the catch-up's numbers so far, and tells the listener when it is over.
func (r *sessionRun) measure() {
	var elapsed time.Duration
	var bytes int64
	if !r.started.IsZero() {
		elapsed, bytes = time.Since(r.started), r.received.n.Load()-r.from
	}
	s := r.svc
	s.mu.Lock()
	s.numbers.Records, s.numbers.Bytes, s.numbers.CatchUp = r.caughtUp, bytes, elapsed
	s.mu.Unlock()
	if len(r.pending) == 0 {
		s.tell()
	}
}

// end is the session over on err: a failure the user must see is kept as the state's problem. A
// session ended by Stop is no failure. It reports whether the companion refused this Sieve's key
// or could not prove it. A session that ends before connecting on the error the one before it
// ended on is logged at Debug.
func (r *sessionRun) end(ctx context.Context, err error) bool {
	text := fmt.Sprint(err)
	s := r.svc
	s.mu.Lock()
	repeat := !r.connected && err != nil && text == s.lastFailure
	if !r.connected && err != nil {
		s.lastFailure = text
	} else {
		s.lastFailure = ""
	}
	s.mu.Unlock()
	if repeat {
		logger.Debug("ink: session ended", "companion", r.link.Identity(), "err", text)
	} else {
		logger.Info("ink: session ended", "companion", r.link.Identity(), "err", text)
	}
	if ctx.Err() != nil {
		s.tell()
		return false
	}
	state := LinkState{Phase: LinkLooking}
	rejected := false
	switch {
	case err == nil:
	case errors.Is(err, link.ErrRefused):
		state.Problem, rejected = ProblemKeyRejected, true
	case errors.Is(err, link.ErrBadCompanion):
		state.Problem, rejected = ProblemCompanionKey, true
	default:
		state.Problem = "the link ended: " + err.Error()
	}
	s.setState(state)
	return rejected
}

// redialPause is the pause before the next dial: the base pause, doubled after each session in a
// row that the companion refused or could not prove the key on, up to max. Its zero value is not
// usable; base and max must be set.
type redialPause struct {
	base, max time.Duration
	// last is the pause after the last rejected session in the current run of them, 0 when the
	// last session was not rejected.
	last time.Duration
}

// next is the pause after a session that was rejected or not.
func (p *redialPause) next(rejected bool) time.Duration {
	if !rejected {
		p.last = 0
		return p.base
	}
	if p.last == 0 {
		p.last = p.base
	} else {
		p.last = min(2*p.last, p.max)
	}
	return p.last
}

// reset starts the doubling again from the base pause.
func (p *redialPause) reset() { p.last = 0 }

// countedReader is a reader that counts the bytes read through it.
type countedReader struct {
	r io.Reader
	n atomic.Int64
}

func (c *countedReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}
