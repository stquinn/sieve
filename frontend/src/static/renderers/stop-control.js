// @ts-check
// StopControl: the control that stops a block's job while it runs — a button
// wearing a square stop icon (SieveIcons.stop), named "Stop", on RetryControl's
// button face. It is kind-blind and the same wherever a job runs (an ai-block,
// a chat's answer): the view drawing a block places it while the block's job is
// running (offered) and the view holds the block's job (BlockJob), which
// pressing it stops. It carries no block identity in its DOM.

import { RetryControl } from './retry-control.js'
import { isJobStale } from './job-status.js'
import { rendererStyles } from './renderer-style-registry.js'
import { SieveIcons } from '../base/icons.js'
import { BlockStatus } from '../generated/bindings/sieve/sieve/domain/models.js'

export class StopControl {
  /** CSS text using ONLY --theme-* vars for colour. */
  static styles = /* css */ `
  .block-retry__button.block-stop {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    padding: 2px 7px;
  }
`

  /** The class the control wears beside RetryControl's button face. */
  static ROOT_CLASS = 'block-stop'

  /** What the control is called, by its tooltip and to assistive technology. */
  static LABEL = 'Stop'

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
    rendererStyles.register(StopControl)
    const button = RetryControl.button('', StopControl.LABEL, () => job.stop())
    button.classList.add(StopControl.ROOT_CLASS)
    button.innerHTML = SieveIcons.stop
    this.#element = button
  }

  /** @returns {HTMLButtonElement} the control, for the drawing view to place */
  get element() { return this.#element }
}
