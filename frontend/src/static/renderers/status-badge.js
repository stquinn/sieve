// @ts-check
// StatusBadge — the shared status × isJobStale → state decision tree, so every
// kind reads status off ONE tree instead of re-deriving it (a hand-rolled badge
// collapses TIMEOUT into its generic "else → error" bucket).
//
// PM-free: a function of a block's attrs, usable by a renderer's own DOM
// building or by an adapter-side header builder that needs the same bucket.
// isJobStale itself lives in ./job-status.js.

import { isJobStale } from './job-status.js'
import { BlockStatus } from '../generated/bindings/sieve/sieve/domain/models.js'

/** @typedef {'pending'|'stale'|'complete'|'stopped'|'timeout'|'error'} StatusBadgeState */

export class StatusBadge {
  /**
   * Classifies a block's job-lifecycle status into one of six buckets. 'stale'
   * means "DISPATCHED, but the server has no record of its job and the deadline
   * it stamped has passed" — see isJobStale in ./job-status.js. 'stopped' is a
   * job a person stopped, which is no failure: it keeps what the job wrote.
   * @param {import('./job-status.js').JobAttrs} attrs
   * @returns {StatusBadgeState}
   */
  static classify(attrs) {
    const s = attrs.status || BlockStatus.BlockStatusPending
    if (s === BlockStatus.BlockStatusPending || s === BlockStatus.BlockStatusDispatched) {
      return isJobStale(attrs) ? 'stale' : 'pending'
    }
    if (s === BlockStatus.BlockStatusComplete) return 'complete'
    if (s === BlockStatus.BlockStatusStopped) return 'stopped'
    if (s === BlockStatus.BlockStatusTimeout) return 'timeout'
    return 'error'
  }
}
