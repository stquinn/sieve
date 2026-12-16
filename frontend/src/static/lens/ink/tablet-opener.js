// @ts-check
// Open on device: asks the tablet a note came from to open the note at a page,
// saying in an ActionStatus that it is asking and then what came of it, in
// the host's words. A second
// ask while one is under way is the same ask. It is offered only for a note that
// came from a tablet, which the container's .meta says (NotebookFacts).

import { NotebookFacts } from '../../renderers/notebook-facts.js'

/** @typedef {import('../../contract/ink-container-provider.js').InkContainerProvider} InkContainerProvider */
/** @typedef {import('../../renderers/action-status.js').ActionStatus} ActionStatus */

export class TabletOpener {
  /** @type {InkContainerProvider} */ #provider
  /** @type {ActionStatus} */ #status
  /** @type {() => void} */ #onChange
  /** @type {Promise<void>|null} */ #opening = null

  /**
   * @param {InkContainerProvider} provider the note's provider
   * @param {ActionStatus} status where the asking and its outcome are said
   * @param {() => void} onChange told when an ask starts or ends
   */
  constructor(provider, status, onChange) {
    this.#provider = provider
    this.#status = status
    this.#onChange = onChange
  }

  /** @returns {string} the name of the device the note was written on; '' when unknown */
  get device() { return this.#facts().device }

  /** @returns {boolean} whether the note came from a tablet, which is when it is offered */
  get offered() { return this.#facts().fromTablet }

  /** @returns {boolean} whether an ask is under way */
  get opening() { return this.#opening !== null }

  /**
   * Asks the tablet to open the note at `pageId`.
   * @param {string|null} pageId the page the reader is on
   * @returns {Promise<void>}
   */
  open(pageId) {
    if (this.#opening) return this.#opening
    const device = this.device || 'the tablet'
    const status = this.#status
    status.showPending(`Opening on ${device}…`)
    this.#opening = this.#provider.openOnTablet(pageId)
      .then((result) => status.showResult(result.message), (err) => {
        console.warn('[ink] the tablet could not be asked to open the note', err)
        status.showResult('Could not ask the tablet')
      })
      .finally(() => {
        this.#opening = null
        this.#onChange()
      })
    this.#onChange()
    return this.#opening
  }

  /** @returns {NotebookFacts} the note's facts as they now stand */
  #facts() { return new NotebookFacts(this.#provider.getMeta()) }
}
