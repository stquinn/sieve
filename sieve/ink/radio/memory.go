package radio

import (
	"context"
	"io"
	"slices"
	"sync"
	"time"
)

// Memory is a Radio whose links are in-memory byte streams to a companion served in this
// process. Each Dial opens a new link and runs serve on the companion's end of it, on a goroutine
// of its own, closing that end when serve returns.
//
// Each direction of a link holds what is written to it until it is read, as a radio's buffers do,
// so a write never waits for the other end to read. Everything that waits in a link waits on a
// sync.Cond, so a link runs inside a testing/synctest bubble.
//
// It is also a radio a test steers: it keeps when each Dial was made, and a Dial can be made to
// wait for its context (Hold), to fail (Fail), or to open a link that reports another identity
// (SpeakAs).
type Memory struct {
	serve func(io.ReadWriter) error

	mu       sync.Mutex
	identity string
	hold     bool
	fail     error
	// dialled is when each Dial was made, in order.
	dialled []time.Time
	// served are the companion's ends of the links dialled since the last Drop.
	served []*memoryEnd
}

// NewMemory returns a Radio whose every Link reports identity and is served by serve.
func NewMemory(identity string, serve func(io.ReadWriter) error) *Memory {
	return &Memory{identity: identity, serve: serve}
}

// Dial opens a link and starts serving its companion's end. It fails when ctx has ended, with
// ctx's error, and with the error Fail set; while Hold is on it waits for ctx to end.
func (m *Memory) Dial(ctx context.Context) (Link, error) {
	m.mu.Lock()
	m.dialled = append(m.dialled, time.Now())
	identity, hold, fail := m.identity, m.hold, m.fail
	m.mu.Unlock()
	if fail != nil {
		return nil, fail
	}
	if hold {
		<-ctx.Done()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	toCompanion, toSieve := newMemoryStream(), newMemoryStream()
	ours := &memoryEnd{in: toSieve, out: toCompanion, identity: identity}
	theirs := &memoryEnd{in: toCompanion, out: toSieve, identity: identity}
	m.mu.Lock()
	m.served = append(m.served, theirs)
	m.mu.Unlock()
	go func() {
		_ = m.serve(theirs)
		theirs.Close()
	}()
	return ours, nil
}

// Dialled is when each Dial was made, in order.
func (m *Memory) Dialled() []time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.dialled)
}

// Hold makes every Dial from now on wait for its context to end, as a scan that finds nothing
// does, while on is true.
func (m *Memory) Hold(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hold = on
}

// Fail makes every Dial from now on fail with err; nil makes them open links again.
func (m *Memory) Fail(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fail = err
}

// SpeakAs makes every link dialled from now on report identity.
func (m *Memory) SpeakAs(identity string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.identity = identity
}

// Drop closes the companion's end of every link dialled so far, as the companion going out of
// range does: each link reads what was written to it before, then io.EOF.
func (m *Memory) Drop() {
	m.mu.Lock()
	served := m.served
	m.served = nil
	m.mu.Unlock()
	for _, end := range served {
		end.Close()
	}
}

// memoryEnd is one end of an in-memory link: it reads in and writes out.
type memoryEnd struct {
	in, out  *memoryStream
	identity string
}

func (e *memoryEnd) Read(p []byte) (int, error)  { return e.in.read(p) }
func (e *memoryEnd) Write(p []byte) (int, error) { return e.out.write(p) }

// Close ends both directions at this end: its own reads and writes fail with io.ErrClosedPipe, the
// other end reads what was written before, then io.EOF, and its writes fail. Closing again does
// nothing.
func (e *memoryEnd) Close() error {
	e.in.closeReader()
	e.out.closeWriter()
	return nil
}

func (e *memoryEnd) Identity() string { return e.identity }

// Elapsed is 0: a link in memory is open as soon as it is dialled.
func (e *memoryEnd) Elapsed() time.Duration { return 0 }

// memoryStream is one direction of an in-memory link: the bytes written and not yet read.
type memoryStream struct {
	mu    sync.Mutex
	ready *sync.Cond
	buf   []byte
	// readerGone and writerGone are the reading and the writing end closed.
	readerGone, writerGone bool
}

func newMemoryStream() *memoryStream {
	s := &memoryStream{}
	s.ready = sync.NewCond(&s.mu)
	return s
}

// write holds p for the reader; it fails once either end is closed.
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

// read waits until there is something to read or an end is closed. It returns io.ErrClosedPipe
// once the reading end is closed, and io.EOF once the writing end is closed and everything it
// wrote has been read.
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

func (s *memoryStream) closeReader() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readerGone, s.buf = true, nil
	s.ready.Broadcast()
}

func (s *memoryStream) closeWriter() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writerGone = true
	s.ready.Broadcast()
}
