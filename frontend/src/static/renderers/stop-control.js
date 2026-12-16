// @ts-check
// StopControl: the control that stops a block's job while it runs — a button
// reading Stop, with RetryControl's button face. It is kind-blind: the view
// drawing a block places it while the block's job is running (offered) and the
// view holds the block's job (BlockJob), which pressing it stops. It carries no
// block identity in its DOM.

import { RetryControl } from './retry-control.js'
import { isJobStale } from './job-status.js'
import { BlockStatus } from '../generated/bindings/sieve/sieve/domain/models.js'

export class StopControl {
  /**
   * Is a block with these attrs running a job that can be stopped: DISPATCHED,
   * and its job not given up on (isJobStale)? A PENDING block's job has not
   * begun, and a chat batch runs under its last exchange, the one DISPATCHED.
   * @param {import('./job-status.js').JobAttrs} attrs @returns {boolean}
   */
  static offered(attrs) { return attrs.status === BlockStatus.BlockStatusDispatched && !isJobStale(attrs) }

  /** @type {HTMLButtonElement} */ #element

  /** @param {import('./block-job.js').BlockJob} job the job pressing Stop stops */
  constructor(job) {
    this.#element = RetryControl.button('Stop', 'Stop this block\'s job', () => job.stop())
  }

  /** @returns {HTMLButtonElement} the control, for the drawing view to place */
  get element() { return this.#element }
}
