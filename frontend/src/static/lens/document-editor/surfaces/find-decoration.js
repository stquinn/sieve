// @ts-check
// Find matches as inline decorations: every match the server found highlighted,
// and the one the reader is standing on emphasised. The mark machinery is
// `TextMarkDecorations`; what is here is the highlight and the current match.
//
// THE CURRENT MATCH IS TOLD, NEVER WORKED OUT. Which match the reader stands on
// is the surface's `MarkCursor`, read off the host's whole result; this plugin
// holds only the `{blockId, index}` it was last told and paints the hit that
// names it. The set is rebuilt on every change, so the told target is held
// across rebuilds, and a hit that stops resolving simply stops being drawn.

import { TextMarkDecorations } from './text-mark-decorations.js'
import { VerticalScroll } from './vertical-scroll.js'

/** The class every match carries. */
export const FIND_MARK_CLASS = 'sieve-find-mark'

/** The class the match the reader is standing on carries, in addition. */
export const FIND_CURRENT_CLASS = 'sieve-find-mark--current'

/** The class a match carries on the ONE repaint that made it current, and on no
 *  other. Its presence is the whole one-shot: the next rebuild drops it, so the
 *  settle animation it names runs once per arrival rather than on every
 *  keystroke that repaints the set. */
export const FIND_SETTLE_CLASS = 'sieve-find-mark--settling'

/** The producer whose marks this draws. A lens may not import the generated wire
 *  module, so this states the word the contract's `feature` is compared against;
 *  `find-marks` rows in `spell-marks.test.js` pin it to the Go-side vocabulary. */
export const FIND_FEATURE = 'find'

/** @typedef {{blockId: string, index: number}} FindTarget the current match: a
 *  block and the mark's place among that block's marks */

export class FindDecorations extends TextMarkDecorations {
  /** @param {any} T the TipTap/ProseMirror vendor bag */
  constructor(T) {
    super(T, 'sieveFindDecoration', FIND_FEATURE)
  }

  /**
   * @override — every resolved match is highlighted; the current one is
   * highlighted AND emphasised; and on the repaint that MADE it current it is
   * settled in on top of both. The classes compose rather than replacing each
   * other. A `show` message replaces the held target; anything else — a marks
   * push, an edit — keeps it.
   * @param {ReadonlyArray<import('./text-mark-decorations.js').MarkHit>} hits
   * @param {any} meta @param {any} cursor @param {any} Decoration
   * @returns {{cursor: any, decorations: any[]}}
   */
  paintHits(hits, meta, cursor, Decoration) {
    const told = !!meta && Object.prototype.hasOwnProperty.call(meta, 'current')
    const target = told ? meta.current : cursor
    const current = (told && meta.settle)
      ? FIND_MARK_CLASS + ' ' + FIND_CURRENT_CLASS + ' ' + FIND_SETTLE_CLASS
      : FIND_MARK_CLASS + ' ' + FIND_CURRENT_CLASS

    /** @type {any[]} */ const decorations = []
    for (const hit of hits) {
      const className = FindDecorations.#names(hit, target) ? current : FIND_MARK_CLASS
      for (const range of hit.ranges) {
        decorations.push(Decoration.inline(range.from, range.to, { class: className }))
      }
    }
    return { cursor: target || null, decorations: decorations }
  }

  /**
   * Tells the view which match is current — null for none of the matches it
   * draws — as a meta-only transaction. `settle` marks this repaint as the one
   * the match BECAME current on.
   * @param {any} view a ProseMirror view
   * @param {FindTarget|null} current
   * @param {boolean} settle
   */
  show(view, current, settle) {
    this.signal(view, { current: current ? { blockId: current.blockId, index: current.index } : null, settle: !!settle })
  }

  /**
   * Scrolls the current match to the vertical MIDDLE of the editor's viewport,
   * so a match found near an edge is read in its surroundings rather than
   * clipped against them. Vertically and never sideways: a run of replaces is a
   * run of these, and each one that moved the text left would leave it further
   * from where the reader put it.
   * @param {any} view a ProseMirror view
   */
  scrollToCurrent(view) {
    VerticalScroll.into(this.#currentElement(view), 'center')
  }

  /**
   * What to scroll for the current match.
   *
   * THE DRAWN DECORATION WHERE THERE IS ONE: it is the match itself, where a
   * document position names the whole block around it — and centring a block
   * taller than the viewport leaves the match off screen.
   *
   * Otherwise the block the match sits in, because the decoration can be
   * unreachable from the view's DOM: a diagram in render mode orphans its
   * `<code>` contentDOM, and everything drawn inside it with it. `nodeDOM(pos)`
   * resolves only when pos sits exactly on a child's start boundary, and then
   * yields a raw text node with no `scrollIntoView`; `domAtPos` resolves any
   * position, so this climbs from there to the nearest element and falls back to
   * the top-level block's NodeView wrapper when that element has no geometry.
   * @param {any} view a ProseMirror view
   * @returns {any}
   */
  #currentElement(view) {
    const drawn = (view.dom && view.dom.querySelector) ? view.dom.querySelector('.' + FIND_CURRENT_CLASS) : null
    if (drawn) return drawn

    const target = this.heldCursor(view.state)
    const hit = this.heldHits(view.state).find((h) => FindDecorations.#names(h, target))
    if (!hit || !hit.ranges.length) return null
    const at = hit.ranges[0].from

    const located = view.domAtPos(at)
    let dom = located && located.node
    while (dom && dom.nodeType !== 1) dom = dom.parentNode
    const box = dom && dom.getBoundingClientRect ? dom.getBoundingClientRect() : null
    if (dom && document.contains(dom) && box && (box.width || box.height)) return dom
    const $pos = view.state.doc.resolve(at)
    return $pos.depth >= 1 ? view.nodeDOM($pos.before(1)) : null
  }

  /** @param {import('./text-mark-decorations.js').MarkHit} hit @param {any} target */
  static #names(hit, target) {
    return !!target && hit.blockId === target.blockId && hit.index === target.index
  }
}
