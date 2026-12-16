// @ts-check
// job-status.test.js — the renderer package's job-liveness mirror. It has no
// endpoint to poll: the app tells the whole snapshot once the page listens
// and on every change, and InvalidationService republishes that
// as `sieve:jobs-changed` with the snapshot as the event DETAIL — already an
// object, never a JSON string.
import { describe, it, expect } from 'vitest'
import { isJobActive, isJobQueued, isJobStale } from '../src/static/renderers/job-status.js'

/** @param {object} snapshot */
function push(snapshot) {
  document.dispatchEvent(new CustomEvent('sieve:jobs-changed', { detail: snapshot }))
}

describe('job-status tracker', () => {
  it('mirrors a pushed snapshot into the active and queued sets', () => {
    push({ active: [{ jobId: 'a1' }], queued: [{ jobId: 'q1' }] })
    expect(isJobActive('a1')).toBe(true)
    expect(isJobQueued('q1')).toBe(true)
    expect(isJobActive('q1')).toBe(false)
    expect(isJobQueued('a1')).toBe(false)
  })

  it('REPLACES both sets on every push — a job absent from the snapshot is gone', () => {
    push({ active: [{ jobId: 'a1' }], queued: [{ jobId: 'q1' }] })
    push({ active: [], queued: [] })
    expect(isJobActive('a1')).toBe(false)
    expect(isJobQueued('q1')).toBe(false)
  })

  it('survives a snapshot with a list missing rather than treating it as a crash', () => {
    push({ active: [{ jobId: 'a1' }] })
    expect(isJobActive('a1')).toBe(true)
    expect(isJobQueued('a1')).toBe(false)
  })

  describe('isJobStale', () => {
    const past = new Date(Date.now() - 1000).toISOString()
    const future = new Date(Date.now() + 60 * 1000).toISOString()
    it.each([
      ['DISPATCHED, unreported, its deadline passed', { jobId: 'gone', status: 'DISPATCHED', jobDeadline: past }, true],
      ['DISPATCHED, unreported, no deadline', { jobId: 'gone', status: 'DISPATCHED' }, true],
      ['DISPATCHED, unreported, its deadline to come', { jobId: 'gone', status: 'DISPATCHED', jobDeadline: future }, false],
      ['DISPATCHED and active, its deadline passed', { jobId: 'a1', status: 'DISPATCHED', jobDeadline: past }, false],
      ['DISPATCHED and queued, its deadline passed: waiting on a bounded pool', { jobId: 'q1', status: 'DISPATCHED', jobDeadline: past }, false],
      ['DISPATCHED, its block id reported but not its job', { id: 'a1', jobId: 'gone', status: 'DISPATCHED', jobDeadline: past }, true],
      ['PENDING: not yet claimed', { jobId: 'gone', status: 'PENDING', jobDeadline: past }, false],
      ['COMPLETE', { jobId: 'gone', status: 'COMPLETE', jobDeadline: past }, false],
    ])('%s → %s', (_name, attrs, want) => {
      push({ active: [{ jobId: 'a1' }], queued: [{ jobId: 'q1' }] })
      expect(isJobStale(attrs)).toBe(want)
    })
  })
})
