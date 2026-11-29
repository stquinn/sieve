// @ts-check
// NativeProseMarks — what draws the marks of one prose block ProseMirror draws
// natively, standing in DrawnBlocks where a renderer would for any other block.
// It paints over the DOM ProseMirror drew for that block and changes none of it.

import { TextHighlights } from '../../../renderers/text-highlights.js'

/** @typedef {import('../../../contract/container-update-listener.js').SieveTextMark} SieveTextMark */

export class NativeProseMarks {
  /** @type {TextHighlights} */ #highlights = new TextHighlights()
  /** @type {Element[]} the block's elements, the one array every draw is handed,
   *  so a redraw reads the elements held now */ #elements

  /**
   * @param {ReadonlyArray<Element>} elements what ProseMirror drew for the block,
   *   in reading order: one element for a top-level block, and every node an
   *   answer's element was projected as for that element
   */
  constructor(elements) {
    this.#elements = elements.slice()
  }

  /** @param {string} feature @param {ReadonlyArray<Readonly<SieveTextMark>>} marks */
  setTextMarks(feature, marks) {
    this.#highlights.draw(feature, { [TextHighlights.TextClass.PROSE]: this.#elements }, marks)
  }

  /** @param {string} feature @param {number|null} index @param {boolean} reveal */
  showCurrentMark(feature, index, reveal) {
    this.#highlights.showCurrent(feature, index, reveal, this.#elements[0] || null)
  }

  /**
   * Paints every feature's marks again over `elements`: what ProseMirror drew
   * the block as since they were last painted.
   * @param {ReadonlyArray<Element>} elements
   */
  redraw(elements) {
    this.#elements.splice(0, this.#elements.length, ...elements)
    this.#highlights.redraw()
  }

  /** Removes everything it painted. */
  clear() { this.#highlights.clear() }
}
