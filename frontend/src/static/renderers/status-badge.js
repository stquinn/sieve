// @ts-check
// StatusBadge — the shared status × isJobStale → state decision tree, so every
// kind reads status off ONE tree instead of re-deriving it (a hand-rolled badge
// collapses TIMEOUT into its generic "else → error" bucket).
//
// PM-free: a function of a block's attrs, usable by a renderer's own DOM
// building or by an adapter-side header builder that needs the same bucket.
// isJobStale itself lives in ./job-status.js.

import { isJobStale } from './job-status.js'

/** @typedef {'pending'|'stale'|'complete'|'timeout'|'error'} StatusBadgeState */

export class StatusBadge {
  /**
   * Classifies a block's job-lifecycle status into one of five buckets. 'stale'
   * means "DISPATCHED, but the server has no record of its job and the deadline
   * it stamped has passed" — see isJobStale in ./job-status.js.
   * @param {import('./job-status.js').JobAttrs} attrs
   * @returns {StatusBadgeState}
   */
  static classify(attrs) {
    const s = attrs.status || 'PENDING'
    if (s === 'PENDING' || s === 'DISPATCHED') {
      return isJobStale(attrs) ? 'stale' : 'pending'
    }
    if (s === 'COMPLETE') return 'complete'
    if (s === 'TIMEOUT') return 'timeout'
    return 'error'
  }
}
