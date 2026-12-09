# How to test code that uses timers and goroutines

A test passes on any machine, however slow, or it is not finished. A test that
waits on the wall clock is a guess at how fast the machine is, and a slow or busy
runner guesses differently.

## The rules

1. **A test whose outcome depends on a timer, or on a goroutine other than its
   own, runs in a `testing/synctest` bubble.** Inside `synctest.Test`,
   `time.Sleep`, `time.After`, timers and `time.Now` are virtual: time moves only
   when every goroutine in the bubble is durably blocked, so a wait is exact and
   costs nothing. `synctest.Wait()` returns once every other goroutine in the
   bubble has exited or durably blocked. Use production delays; a shortened
   debounce buys nothing.
2. **Behaviour is tested on the service that owns it**, with a recording fake for
   whatever it announces through. A socket test checks that a frame is encoded
   and routed, and nothing else.
3. **A test never sleeps or polls on the wall clock, and never reads an elapsed
   time from it,** outside the functions named in `sieve/clocktest/waits_test.go`,
   each with its reason. `TestTestsUseTheWallClockOnlyWhereAllowed` fails the
   build otherwise.
4. **A test's setup starts nothing it does not wait for.** A block created
   PENDING has its job dispatched; create it COMPLETE and write the case's state
   afterwards.

## Elapsed time is not asserted

How long something took is a fact about the machine, and a test does not assert
it. A test takes an action, observes its effect, and weighs the effect against an
expectation; where a duration was standing in for a property, the property is
asserted. A suggestion is cheap because it allocates nothing for a word it
passes, so `spell_service_test.go` counts allocations (5 to 14 over 82,638 words,
the same on any machine and under the race detector) rather than timing the
call. How long it takes is a benchmark, which is read and never fails. A wait
that must end is asserted by its ending: a deadline by the outcome it gives, a
byte cap by the bytes consumed. Inside a bubble an elapsed time is virtual and
exact, and may be asserted as the exact value the code under test produces.

## Writing a bubbled test

Wrap the body, or the `t.Run` body of a table test:

```go
t.Run(tc.name, func(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		es := newTestEditor(t, ds, st, block.DefaultAutosaveDebounce)
		// ...
		time.Sleep(block.DefaultAutosaveDebounce) // virtual
		synctest.Wait()
		// one assertion, on what has now settled
	})
})
```

Everything the test uses is built inside the bubble, `t.Cleanup` included.

## What a bubble cannot hold

- **Real network I/O**: an `httptest.Server`, a real socket, a real file watcher,
  Bluetooth. A goroutine blocked on one is not durably blocked, virtual time
  never moves and the test hangs. `net.Pipe` and channels are fine, and so are
  real file reads and writes.
- **A goroutine that never ends.** The bubble does not return while one is
  blocked for good. Stop what you start: a job engine is built with the
  package's `newTestEngine`, which stops it with the test.
- **A wait on a mutex** held across a virtual sleep: a mutex wait is not a
  durable block.

## Socket tests

They cannot be bubbled, so they wait for a signal, never for a time:

- `dialWS` and `dialWorkspaceWS` return once the handler has finished connecting
  the socket (its connection is `reading`), reading nothing from it. Whatever
  the server sent as it connected is still there to read.
- `closeAndSettle` returns once the server has closed its end, which it does
  only after its teardown and the owner's flush.

## Proving a fix

A timing fault needs real parallelism to show. One process run many times, or
copies pinned to one core, will pass hundreds of runs over a fault a multi-core
runner hits in three. Build the test binary and run many copies at once:

```bash
nix develop -c env CGO_ENABLED=0 go test -c -o /tmp/pkg.test ./sieve/editor/
cd sieve/editor && for i in $(seq 1 16); do
  /tmp/pkg.test -test.run 'TestSessions_' -test.count=150 > /tmp/out-$i.txt 2>&1 &
done; wait; grep -h '^PASS\|^FAIL\|--- FAIL' /tmp/out-*.txt | sort | uniq -c
```

Then run both CI suites side by side, as the runner does, and on the runner
itself more than once: a first green run proves little.
