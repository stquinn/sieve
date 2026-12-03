// @ts-check
// mark-delivery.js — MarkDelivery: how a surface hands one feature's result to
// the renderers that drew its blocks.

import { MarkCursor } from './mark-cursor.js'

/**
 * @typedef {import('../contract/container-update-listener.js').MarkResult} MarkResult
 * @typedef {import('../contract/container-update-listener.js').SieveTextMark} SieveTextMark
 * @typedef {import('../renderers/drawn-blocks.js').DrawnBlocks} DrawnBlocks
 * @typedef {import('../renderers/drawn-blocks.js').MarkDrawer} MarkDrawer
 */

/**
 * One feature's result, delivered to what drew each block and walked by a
 * MarkCursor. For each block in a result, the drawer DrawnBlocks holds for its
 * id is handed that block's marks; a block that held marks and is absent from
 * the new result is handed the empty set. The result is kept, so a drawer
 * added later is handed the marks held for its id. A block nothing has drawn
 * is counted and not drawn.
 *
 * Exactly one mark is shown as current: the one the cursor stands on. A result
 * arriving shows it without bringing it into view; only a step, or
 * showCurrent, reveals it. A step forward from a mark not yet revealed reveals
 * that mark and does not move on, so the first step after a search shows its
 * first match wherever that is. A mark stays revealed while results go on
 * holding it. A surface that draws only some of its blocks at a time gives a
 * `bring`, called with the block id just before a mark in it is revealed, to
 * draw that block where the reader can see it.
 */
export class MarkDelivery {
  /** @type {DrawnBlocks} */ #drawn
  /** @type {string} */ #feature
  /** @type {MarkCursor} */ #cursor = new MarkCursor()
  /** @type {Map<string, ReadonlyArray<Readonly<SieveTextMark>>>} block id → its marks */ #held = new Map()
  /** @type {{blockId: string, index: number}|null} the mark shown as current */ #shown = null
  /** @type {boolean} whether the mark the cursor stands on has been revealed */ #revealed = false
  /** @type {() => void} */ #unwatch
  /** @type {((blockId: string) => void)|null} draws a block where the reader can see it */ #bring

  /**
   * @param {DrawnBlocks} drawn the lens's drawn blocks @param {string} feature
   * @param {{bring?: (blockId: string) => void}} [options]
   */
  constructor(drawn, feature, options = {}) {
    this.#drawn = drawn
    this.#feature = feature
    this.#bring = options.bring || null
    this.#unwatch = drawn.watch((id, drawer) => this.#added(id, drawer))
  }

  /** Takes the feature's whole result as the host holds it.
   *  @param {Readonly<MarkResult>} result */
  setResult(result) {
    /** @type {Map<string, ReadonlyArray<Readonly<SieveTextMark>>>} */
    const next = new Map()
    for (const b of (result && result.blocks) || []) next.set(b.blockId, b.marks || [])
    for (const id of this.#held.keys()) {
      if (!next.has(id)) this.#drawn.of(id)?.setTextMarks(this.#feature, [])
    }
    for (const [id, marks] of next) this.#drawn.of(id)?.setTextMarks(this.#feature, marks)
    this.#held = next
    if (!this.#cursor.setResult(result)) this.#revealed = false
    this.#show(false)
  }

  /** @returns {{current: number, total: number}} */
  position() { return this.#cursor.position() }

  /** Whether the result it holds names any block. */
  get holdsMarks() { return this.#held.size > 0 }

  /** Whether the mark the reader stands on has been brought into view. */
  get currentRevealed() { return this.#revealed }

  /** Moves the reader to the next (+1) or previous (-1) mark and brings it into
   *  view. A step forward from a mark not yet revealed reveals that mark instead.
   *  @param {number} delta @returns {{current: number, total: number}} */
  step(delta) {
    if (delta > 0 && !this.#revealed && this.#cursor.current()) return this.showCurrent()
    const at = this.#cursor.step(delta)
    this.#reveal()
    return at
  }

  /** Brings the mark the reader stands on into view without moving the reader.
   *  @returns {{current: number, total: number}} */
  showCurrent() {
    this.#reveal()
    return this.#cursor.position()
  }

  /** The mark the reader stands on, with its block id, or null. */
  current() { return this.#cursor.current() }

  /** Stops hearing of drawers added to the lens's drawn blocks. */
  destroy() { this.#unwatch() }

  /** Brings the cursor's block in, then shows its mark as current and reveals it. */
  #reveal() {
    const at = this.#cursor.current()
    if (at && this.#bring) this.#bring(at.blockId)
    this.#revealed = !!at
    this.#show(true)
  }

  /** Shows the cursor's mark as current, and takes current off the one shown
   *  before when that was another. @param {boolean} reveal */
  #show(reveal) {
    const at = this.#cursor.current()
    const was = this.#shown
    if (was && (!at || at.blockId !== was.blockId)) this.#drawn.of(was.blockId)?.showCurrentMark(this.#feature, null, false)
    this.#shown = at ? { blockId: at.blockId, index: at.index } : null
    if (at) this.#drawn.of(at.blockId)?.showCurrentMark(this.#feature, at.index, reveal)
  }

  /** @param {string} id @param {MarkDrawer} drawer */
  #added(id, drawer) {
    const marks = this.#held.get(id)
    if (!marks) return
    drawer.setTextMarks(this.#feature, marks)
    if (this.#shown && this.#shown.blockId === id) drawer.showCurrentMark(this.#feature, this.#shown.index, false)
  }
}
