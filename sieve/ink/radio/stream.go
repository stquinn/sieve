package radio

import (
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"sieve/logger"
)

// errSilent is a Read that waited the whole silence limit and received nothing.
var errSilent = errors.New("l2cap read: nothing received")

// errStalled is a Write that waited the whole silence limit with nothing taken.
var errStalled = errors.New("l2cap write: nothing taken")

// pollable is a byte channel whose Read and Write never block. Each returns 0
// and a nil error when the channel has nothing to give or no room to take; Read
// returns io.EOF at the end of the stream. Close is idempotent, and Read and
// Write stay safe to call after it.
type pollable interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Close()
}

// blockingStream gives a pollable channel blocking io.Reader and io.Writer
// semantics. Whoever delivers the channel's events calls notify; it never
// blocks, so it is safe on a callback queue that must not stall.
type blockingStream struct {
	ch pollable
	// silence is the longest one Read waits with nothing received, and one Write
	// with nothing taken; zero waits for ever.
	silence time.Duration

	// calls serialises every call into ch.
	calls   sync.Mutex
	readers sync.Mutex
	writers sync.Mutex

	readable chan struct{}
	writable chan struct{}

	ended     chan struct{}
	endOnce   sync.Once
	cause     error
	closeOnce sync.Once
}

func newBlockingStream(ch pollable, silence time.Duration) *blockingStream {
	return &blockingStream{
		ch:       ch,
		silence:  silence,
		readable: make(chan struct{}, 1),
		writable: make(chan struct{}, 1),
		ended:    make(chan struct{}),
	}
}

// notify wakes a Read (input) or a Write (!input) waiting on the channel.
func (s *blockingStream) notify(input bool) {
	wake := s.writable
	if input {
		wake = s.readable
	}
	select {
	case wake <- struct{}{}:
	default:
	}
}

// fail ends the stream: every Read and Write from now on, and any one waiting,
// returns cause. The first cause wins.
func (s *blockingStream) fail(cause error) {
	s.endOnce.Do(func() {
		s.cause = cause
		close(s.ended)
	})
}

// Read blocks until it can return at least one byte, the channel ends or
// fails, the stream is closed or failed, or silence passes with nothing
// received.
func (s *blockingStream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.readers.Lock()
	defer s.readers.Unlock()
	var silent <-chan time.Time
	if s.silence > 0 {
		timer := time.NewTimer(s.silence)
		defer timer.Stop()
		silent = timer.C
	}
	for {
		if err := s.endedErr(); err != nil {
			return 0, err
		}
		n, err := s.call(s.ch.Read, p)
		if n > 0 || err != nil {
			return n, err
		}
		select {
		case <-s.readable:
		case <-s.ended:
		case <-silent:
			return 0, fmt.Errorf("%w for %v", errSilent, s.silence)
		}
	}
}

// Write blocks until all of p is written, the channel fails, the stream is
// closed or failed, or silence passes with the channel taking nothing. It
// returns how many bytes the channel took.
func (s *blockingStream) Write(p []byte) (int, error) {
	s.writers.Lock()
	defer s.writers.Unlock()
	sent := 0
	for sent < len(p) {
		if err := s.endedErr(); err != nil {
			return sent, err
		}
		n, err := s.call(s.ch.Write, p[sent:])
		sent += n
		if err != nil {
			return sent, err
		}
		if n > 0 {
			continue
		}
		if stalled := s.awaitRoom(); stalled {
			return sent, fmt.Errorf("%w for %v", errStalled, s.silence)
		}
	}
	return sent, nil
}

// awaitRoom waits until the channel may have room or the stream has ended, and
// reports stalled when silence passed first.
func (s *blockingStream) awaitRoom() (stalled bool) {
	var silent <-chan time.Time
	if s.silence > 0 {
		timer := time.NewTimer(s.silence)
		defer timer.Stop()
		silent = timer.C
	}
	select {
	case <-s.writable:
	case <-s.ended:
	case <-silent:
		return true
	}
	return false
}

// Close closes the channel and unblocks any Read or Write, which return
// net.ErrClosed unless the stream had already failed. It is idempotent.
func (s *blockingStream) Close() error {
	s.fail(net.ErrClosed)
	s.closeOnce.Do(func() {
		s.calls.Lock()
		defer s.calls.Unlock()
		s.ch.Close()
	})
	return nil
}

func (s *blockingStream) endedErr() error {
	select {
	case <-s.ended:
		return s.cause
	default:
		return nil
	}
}

func (s *blockingStream) call(op func([]byte) (int, error), p []byte) (int, error) {
	s.calls.Lock()
	defer s.calls.Unlock()
	return op(p)
}

// nativeChannel is the platform's own byte channel under an endableChannel:
// non-blocking Read and Write, with the same contract as pollable's, and a
// Close that closes its streams.
type nativeChannel interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Close()
}

// endableChannel is a pollable over a native channel whose streams are
// serviced on a queue of their own, the queue that reports their end.
//
// The native channel's streams are closed on that queue, by the callback that
// reports their end: end records the cause and closes the native channel, the
// first time only. A caller's Close ends the channel and never reaches the
// native close; whoever closes a live link locally has the platform drop the
// connection, and the queue's report of that closes the streams.
//
// Once ended, no call reaches the native channel again: Read, Write and do
// answer with the cause. A call into the native channel and the native close
// exclude each other, so the queue never closes a stream a caller is inside;
// the native calls never block, so end waits for at most one of them.
//
// Every call made into the native channel is logged at debug level before it
// is made, and every one answered from the cause is logged as skipped, so
// after a fault in native code the log's last line names the call in flight.
type endableChannel struct {
	native nativeChannel

	mu       sync.Mutex
	cause    error
	isClosed bool // the native channel has been closed
}

func newEndableChannel(native nativeChannel) *endableChannel {
	return &endableChannel{native: native}
}

// end is called on the queue that services the native channel, when it
// reports the channel's end: it records cause, the first cause winning, and
// closes the native channel if it is not already closed.
func (c *endableChannel) end(cause error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cause == nil {
		c.cause = cause
	}
	if c.isClosed {
		return
	}
	c.isClosed = true
	logger.Info("ink channel native close", "cause", cause)
	c.native.Close()
}

// do runs call, which enters the native channel as op, unless the channel has
// ended, when it returns the cause and call is not run.
func (c *endableChannel) do(op string, call func()) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cause != nil {
		logger.Debug("ink channel call skipped", "op", op, "cause", c.cause)
		return c.cause
	}
	logger.Debug("ink channel call", "op", op)
	call()
	return nil
}

// closed reports whether the native channel has been closed.
func (c *endableChannel) closed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.isClosed
}

func (c *endableChannel) Read(p []byte) (n int, err error) {
	if cause := c.do("read", func() { n, err = c.native.Read(p) }); cause != nil {
		return 0, cause
	}
	return n, err
}

func (c *endableChannel) Write(p []byte) (n int, err error) {
	if cause := c.do("write", func() { n, err = c.native.Write(p) }); cause != nil {
		return 0, cause
	}
	return n, err
}

// Close ends the channel with net.ErrClosed unless it had already ended. It
// does not close the native channel.
func (c *endableChannel) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cause == nil {
		c.cause = net.ErrClosed
	}
	logger.Info("ink channel closed by sieve", "native_closed", c.isClosed)
}
