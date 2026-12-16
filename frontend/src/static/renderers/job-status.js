// @ts-check
// The shared job-lifecycle tracker for block renderers/badges.
//
// A block whose work runs as a server JOB (ai-block, web-clip, smart-card, …)
// shows PENDING/DISPATCHED until the job lands. Which jobs are ACTIVE or QUEUED
// is the jobs snapshot Go tells (`sieve:jobs-changed`): the whole snapshot once
// the page says it listens, and again on every change, so it never asks.
//
// It is NOT folded into StatusBadge: StatusBadge.classify is a pure function of
// a block's attrs, whereas job tracking is STATEFUL — two live id sets replaced
// on every snapshot.

import { BlockStatus } from '../generated/bindings/sieve/sieve/domain/models.js'

/** The attrs of a block that say whether its job is stale: `jobId` is the id of
 * the job Go stamped on the block at the claim, the id the jobs snapshot holds.
 * @typedef {{ jobId?: string, status?: string, jobDeadline?: string|null }} JobAttrs */

class JobStatusTracker {
  /** @type {Set<string>} */ #active = new Set()
  /** @type {Set<string>} */ #queued = new Set()

  constructor() {
    if (typeof document !== 'undefined') {
      document.addEventListener('sieve:jobs-changed', (e) => {
        this.#replace(/** @type {any} */ (e).detail || {})
      })
    }
  }

  /** @param {{active?: {jobId?: string}[], queued?: {jobId?: string}[]}} payload */
  #replace(payload) {
    this.#active.clear()
    this.#queued.clear()
    ;(payload.active || []).forEach((j) => { if (j.jobId) this.#active.add(j.jobId) })
    ;(payload.queued || []).forEach((j) => { if (j.jobId) this.#queued.add(j.jobId) })
  }

  /** @param {string} [id] true if the job is running on the server right now. */
  isActive(id) { return !!id && this.#active.has(id) }

  /** @param {string} [id] true if the job is waiting in the engine queue (not yet running). */
  isQueued(id) { return !!id && this.#queued.has(id) }

  /**
   * A block's job is stale when the block is DISPATCHED, the snapshot holds its
   * job (`jobId`) neither active nor queued, and the deadline Go stamped on it
   * at the claim (`jobDeadline`) has passed or is absent. A PENDING block is never
   * stale: Go has not claimed its run yet.
   * @param {JobAttrs} attrs
   */
  isStale(attrs) {
    if (attrs.status !== BlockStatus.BlockStatusDispatched) return false
    if (this.isActive(attrs.jobId) || this.isQueued(attrs.jobId)) return false
    return !attrs.jobDeadline || Date.now() >= Date.parse(attrs.jobDeadline)
  }
}

const tracker = new JobStatusTracker()

/** @param {string} [id] */
export function isJobActive(id) { return tracker.isActive(id) }
/** @param {string} [id] */
export function isJobQueued(id) { return tracker.isQueued(id) }
/** @param {JobAttrs} attrs */
export function isJobStale(attrs) { return tracker.isStale(attrs) }
