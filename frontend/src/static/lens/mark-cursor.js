// @ts-check
// mark-cursor.js — MarkCursor: the reader's place in one feature's result.

/**
 * @typedef {import('../contract/container-update-listener.js').MarkResult} MarkResult
 * @typedef {import('../contract/container-update-listener.js').SieveTextMark} SieveTextMark
 *
 * @typedef {object} CursorMark
 * @property {string} blockId  the block whose text the mark is in
 * @property {number} index    the mark's place among that block's marks
 * @property {Readonly<SieveTextMark>} mark
 */

/**
 * The reader's place in a feature's result as the host sent it. It answers the
 * surface find verbs (`position`, `step`, `current`) from the result's own
 * order and count: it draws nothing and works out no order. A new result keeps
 * the reader on the same mark when the result still holds it (same block,
 * same quote and occurrence); otherwise the reader stands on its first mark, so
 * a new search reads `1 of N`.
 */
export class MarkCursor {
  /** @type {ReadonlyArray<CursorMark>} */ #flat = Object.freeze([])
  /** @type {number} 0 = on nothing; otherwise 1-based */ #current = 0
  /** @type {number} */ #total = 0

  /** Takes a feature's whole result.
   *  @param {Readonly<MarkResult>} result
   *  @returns {boolean} whether the reader is kept on the mark it stood on */
  setResult(result) {
    const was = this.current()
    /** @type {CursorMark[]} */
    const flat = []
    for (const b of (result && result.blocks) || []) {
      (b.marks || []).forEach((mark, index) => flat.push(Object.freeze({ blockId: b.blockId, index, mark })))
    }
    this.#flat = Object.freeze(flat)
    this.#total = result && typeof result.count === 'number' ? result.count : flat.length
    const kept = was ? flat.findIndex((m) => m.blockId === was.blockId && this.#same(m.mark, was.mark)) : -1
    this.#current = kept >= 0 ? kept + 1 : (flat.length ? 1 : 0)
    return kept >= 0
  }

  /** @returns {{current: number, total: number}} */
  position() { return { current: this.#current, total: this.#total } }

  /** Moves to the next (+1) or previous (-1) mark, wrapping at either end.
   *  @param {number} delta @returns {{current: number, total: number}} */
  step(delta) {
    const n = this.#flat.length
    if (!n) { this.#current = 0; return this.position() }
    if (!this.#current) this.#current = delta < 0 ? n : 1
    else this.#current = ((this.#current - 1 + (delta < 0 ? -1 : 1)) % n + n) % n + 1
    return this.position()
  }

  /** The mark the reader stands on, or null.
   *  @returns {Readonly<CursorMark>|null} */
  current() { return this.#current ? this.#flat[this.#current - 1] : null }

  /** @param {Readonly<SieveTextMark>} a @param {Readonly<SieveTextMark>} b */
  #same(a, b) {
    const x = /** @type {Record<string, any>} */ (a), y = /** @type {Record<string, any>} */ (b)
    return x.quote === y.quote && x.occurrence === y.occurrence && x.class === y.class
  }
}
