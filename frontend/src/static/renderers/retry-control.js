// @ts-check
// RetryControl: the one control a child block is given by the view composing it
// — a short line saying its job failed, timed out or was stopped, and Retry. It
// is kind-blind: the composing view places it beside an unfinished child whose
// kind draws no Retry of its own (BlockRenderer.drawsOwnRetry) and whose job it
// holds (BlockJob), which pressing Retry runs again. It carries no block
// identity in its DOM. Its
// button's face (button()) is the face of every block job control.

import { rendererStyles } from './renderer-style-registry.js'
import { BlockStatus } from '../generated/bindings/sieve/sieve/domain/models.js'

export class RetryControl {
  /** CSS text using ONLY --theme-* vars for colour. */
  static styles = /* css */ `
  .block-retry {
    display: flex;
    align-items: center;
    gap: 0.75em;
    margin-top: 6px;
    color: var(--theme-textDim);
    font-style: italic;
    font-size: calc(var(--doc-size) * 0.85);
  }

  .block-retry__button {
    min-height: 28px;
    padding: 2px 10px;
    border: 1px solid var(--theme-border2);
    border-radius: 6px;
    background: var(--theme-bg);
    color: var(--theme-accentPrimary);
    font-family: var(--theme-uiFont);
    font-style: normal;
    font-size: calc(var(--doc-size) * 0.75);
    cursor: pointer;
  }

  .block-retry__button:hover,
  .block-retry__button:focus-visible {
    border-color: var(--theme-accentPrimary);
    outline: none;
  }
`

  /** The selector this control's styles hang off. */
  static ROOT_CLASS = 'block-retry'

  /** The statuses of a block whose job ended without finishing. */
  static #UNFINISHED = Object.freeze([BlockStatus.BlockStatusError, BlockStatus.BlockStatusTimeout, BlockStatus.BlockStatusStopped])

  /** What the line says of each unfinished status. */
  static #SAYS = Object.freeze({ [BlockStatus.BlockStatusTimeout]: 'This block timed out.', [BlockStatus.BlockStatusStopped]: 'This block was stopped.' })

  /**
   * Is a block of this status unfinished — failed, timed out or stopped — and
   * so offered Retry?
   * @param {unknown} status @returns {boolean}
   */
  static unfinished(status) { return RetryControl.#UNFINISHED.includes(String(status || '')) }

  /**
   * A block job control's button: its words, and the label assistive
   * technology and the tooltip read. Pressing it leaves the page's selection
   * where it was, and its click runs `act` and goes no further.
   * @param {string} words @param {string} label @param {() => void} act
   * @returns {HTMLButtonElement}
   */
  static button(words, label, act) {
    rendererStyles.register(RetryControl)
    const button = document.createElement('button')
    button.type = 'button'
    button.className = RetryControl.ROOT_CLASS + '__button'
    button.setAttribute('aria-label', label)
    button.title = label
    button.textContent = words
    button.addEventListener('mousedown', (e) => e.preventDefault())
    button.addEventListener('click', (e) => {
      e.stopPropagation()
      act()
    })
    return button
  }

  /** @type {HTMLElement} */ #element

  /**
   * @param {unknown} status the unfinished block's status: TIMEOUT says it timed
   *   out, STOPPED that it was stopped, anything else that it failed
   * @param {import('./block-job.js').BlockJob} job the job pressing Retry runs again
   */
  constructor(status, job) {
    rendererStyles.register(RetryControl)
    const row = document.createElement('div')
    row.className = RetryControl.ROOT_CLASS
    row.setAttribute('contenteditable', 'false')
    const text = document.createElement('span')
    text.className = RetryControl.ROOT_CLASS + '__text'
    text.textContent = /** @type {Record<string, string>} */ (RetryControl.#SAYS)[String(status)] || 'This block failed.'
    row.append(text, RetryControl.button('Retry', 'Run this block again', () => job.retry()))
    this.#element = row
  }

  /** @returns {HTMLElement} the control, for the composing view to place */
  get element() { return this.#element }
}
