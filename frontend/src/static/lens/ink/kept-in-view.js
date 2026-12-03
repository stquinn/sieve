// @ts-check
// kept-in-view.js — KeptInView: what the reader was taken to, kept in view while
// the content around it is still being drawn.

/**
 * Brings a place into view again each time the content it is in changes
 * size: a diagram is drawn some time after its block, and one above the place
 * shown pushes it away. It lets go at the reader's first gesture in `root`, so
 * it never moves a reader who has moved on.
 */
export class KeptInView {
  static #GESTURES = Object.freeze(['wheel', 'pointerdown', 'touchstart', 'keydown'])

  /** @type {HTMLElement} */ #root
  /** @type {ResizeObserver|null} watches the content while something is kept */ #sizes = null
  #onGesture = () => this.release()

  /** @param {HTMLElement} root where the reader's gestures are heard */
  constructor(root) { this.#root = root }

  /**
   * Calls `show` whenever `content` changes size, until released or something
   * else is kept. The caller has brought the place into view once already.
   * @param {Element|null} content @param {() => void} show brings the place into view
   */
  keep(content, show) {
    this.release()
    if (!content || typeof ResizeObserver !== 'function') return
    this.#sizes = new ResizeObserver(() => show())
    this.#sizes.observe(content)
    for (const type of KeptInView.#GESTURES) this.#root.addEventListener(type, this.#onGesture, { capture: true, passive: true })
  }

  /** Keeps nothing from now on. */
  release() {
    if (!this.#sizes) return
    this.#sizes.disconnect()
    this.#sizes = null
    for (const type of KeptInView.#GESTURES) this.#root.removeEventListener(type, this.#onGesture, { capture: true })
  }
}
