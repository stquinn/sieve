// @ts-check
// RetryControl: the one control a child block is given by the view composing it
// — a short line saying its job failed or timed out, and Retry. It is kind-blind:
// the composing view places it beside a failed child whose kind draws no Retry
// of its own (BlockRenderer.drawsOwnRetry), and only when it was handed a
// BlockRetryPort. It carries no block identity in its DOM.

import { rendererStyles } from './renderer-style-registry.js'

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
  static #FAILED = Object.freeze(['ERROR', 'TIMEOUT'])

  /**
   * Is a block of this status failed, and so offered Retry?
   * @param {unknown} status @returns {boolean}
   */
  static failed(status) { return RetryControl.#FAILED.includes(String(status || '')) }

  /** @type {HTMLElement} */ #element

  /**
   * @param {unknown} status the failed block's status: TIMEOUT says it timed out,
   *   anything else that it failed
   * @param {() => void} retry what pressing Retry does
   */
  constructor(status, retry) {
    rendererStyles.register(RetryControl)
    const row = document.createElement('div')
    row.className = RetryControl.ROOT_CLASS
    row.setAttribute('contenteditable', 'false')
    const text = document.createElement('span')
    text.className = RetryControl.ROOT_CLASS + '__text'
    text.textContent = String(status) === 'TIMEOUT' ? 'This block timed out.' : 'This block failed.'
    const button = document.createElement('button')
    button.type = 'button'
    button.className = RetryControl.ROOT_CLASS + '__button'
    button.setAttribute('aria-label', 'Run this block again')
    button.title = 'Run this block again'
    button.textContent = 'Retry'
    button.addEventListener('mousedown', (e) => e.preventDefault())
    button.addEventListener('click', (e) => {
      e.stopPropagation()
      retry()
    })
    row.append(text, button)
    this.#element = row
  }

  /** @returns {HTMLElement} the control, for the composing view to place */
  get element() { return this.#element }
}
