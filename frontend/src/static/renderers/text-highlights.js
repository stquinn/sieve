// @ts-check
// TextHighlights — one renderer's text marks painted over the DOM it drew, with
// the CSS Custom Highlight API: no element is added, moved or rewrapped, so the
// drawn text is untouched and a selection or copy inside it is too.
//
// A feature's marks are painted as the shared highlight `sieve-{feature}`, and
// the one shown as current as `sieve-{feature}-current` on top of it. Every
// renderer on the page paints into the same two highlights, so a TextHighlights
// adds and removes only the ranges it put there.
//
// A mark is resolved by name (QuoteAnchor) in the reading of the PART its
// `class` says it is in: the element the renderer handed for that class, read
// as its text with a newline between block-level elements — the newline the
// document's FlatText joins textblocks with — and at each `<br>`. A part handed
// as several elements reads as each in turn, joined the same way. A mark whose
// part was not handed, or whose quote does not resolve there, is not drawn.

import { QuoteAnchor } from './quote-anchor.js'
import { VerticalScroll } from './vertical-scroll.js'

/** @typedef {import('../contract/container-update-listener.js').SieveTextMark} SieveTextMark */
/** @typedef {{add: (r: Range) => any, delete: (r: Range) => any, priority?: number}} HighlightLike */
/** @typedef {{get: (name: string) => any, set: (name: string, h: any) => any}} HighlightRegistry */
/** @typedef {Readonly<Record<string, Element|ReadonlyArray<Element>|null|undefined>>} TextParts  a mark's class → the element, or the elements in reading order, holding that part's text */
/** @typedef {{parts: TextParts, marks: ReadonlyArray<Readonly<SieveTextMark>>, ranges: Map<number, Range>, current: number|null}} FeaturePaint */

/** One text node's place in a part's reading. @typedef {{node: Text, start: number, end: number}} TextSpan */

export class TextHighlights {
  /** The classes a mark's part is named by; the words are Go's `domain.TextClass*`. */
  static TextClass = Object.freeze({ PROSE: 'prose', CODE: 'code', LABEL: 'label', CAPTION: 'caption', KEY: 'key' })

  /** Elements that start a new line of a part's reading. */
  static #BLOCKS = new Set(['P', 'DIV', 'LI', 'PRE', 'BLOCKQUOTE', 'H1', 'H2', 'H3', 'H4', 'H5', 'H6',
    'TD', 'TH', 'TR', 'DT', 'DD', 'FIGCAPTION', 'TABLE', 'UL', 'OL', 'HR', 'SECTION', 'ARTICLE'])

  /** @type {HighlightRegistry|null} */ #registry
  /** @type {Map<string, FeaturePaint>} feature → what this painted for it */ #paints = new Map()

  /**
   * @param {HighlightRegistry|null} [registry] where the named highlights live;
   *   the page's `CSS.highlights` when omitted, and nothing is painted where
   *   there is none
   */
  constructor(registry = TextHighlights.#pageRegistry()) {
    this.#registry = registry || null
  }

  /**
   * Paints one feature's complete mark set, replacing what this painted for it.
   * None of the new set is current until showCurrent says which.
   * @param {string} feature
   * @param {TextParts} parts
   * @param {ReadonlyArray<Readonly<SieveTextMark>>} marks
   */
  draw(feature, parts, marks) {
    this.#unpaint(feature)
    if (!marks || !marks.length) { this.#paints.delete(feature); return }
    /** @type {FeaturePaint} */
    const paint = { parts: parts, marks: marks, ranges: this.#resolve(parts, marks), current: null }
    this.#paints.set(feature, paint)
    this.#paint(feature)
  }

  /** Paints every feature's marks again over the parts' current text: what a
   *  renderer calls after it redrew the text they are in. */
  redraw() {
    for (const [feature, paint] of this.#paints) {
      this.#unpaint(feature)
      paint.ranges = this.#resolve(paint.parts, paint.marks)
      this.#paint(feature)
    }
  }

  /**
   * Shows mark `index` of the feature's set as current; `null` shows none.
   * With `reveal` the mark's own rectangle is centred in the nearest pane that
   * scrolls vertically, and nothing scrolls sideways; `fallback` is brought into
   * view instead when the mark is not drawn. Without `reveal` nothing scrolls.
   * @param {string} feature @param {number|null} index @param {boolean} reveal
   * @param {Element|null} [fallback]
   */
  showCurrent(feature, index, reveal, fallback) {
    const paint = this.#paints.get(feature)
    if (paint) {
      this.#unpaint(feature)
      paint.current = index
      this.#paint(feature)
    }
    if (index === null || !reveal) return
    const range = paint ? paint.ranges.get(index) : undefined
    const start = range ? range.startContainer : null
    const within = start ? (start.nodeType === 1 ? /** @type {Element} */ (start) : start.parentElement) : null
    if (range && within && typeof range.getBoundingClientRect === 'function') {
      VerticalScroll.toBox(within, range.getBoundingClientRect(), 'center')
    } else if (fallback) {
      VerticalScroll.into(fallback, 'nearest')
    }
  }

  /** The class of the part mark `index` of the feature's set is in, or ''.
   *  @param {string} feature @param {number|null} index @returns {string} */
  classOf(feature, index) {
    const paint = this.#paints.get(feature)
    const mark = paint && index !== null ? paint.marks[index] : undefined
    return String((mark && mark.class) || '')
  }

  /** Removes everything this painted. */
  clear() {
    for (const feature of this.#paints.keys()) this.#unpaint(feature)
    this.#paints.clear()
  }

  /** @param {string} feature */
  #paint(feature) {
    const paint = this.#paints.get(feature)
    if (!paint) return
    const all = this.#highlight('sieve-' + feature, 0)
    const current = this.#highlight('sieve-' + feature + '-current', 1)
    for (const [index, range] of paint.ranges) {
      if (all) all.add(range)
      if (current && index === paint.current) current.add(range)
    }
  }

  /** @param {string} feature */
  #unpaint(feature) {
    const paint = this.#paints.get(feature)
    if (!paint) return
    const all = this.#highlight('sieve-' + feature, 0)
    const current = this.#highlight('sieve-' + feature + '-current', 1)
    for (const range of paint.ranges.values()) {
      if (all) all.delete(range)
      if (current) current.delete(range)
    }
  }

  /**
   * The shared highlight named `name`, made when the page has none yet.
   * @param {string} name @param {number} priority @returns {HighlightLike|null}
   */
  #highlight(name, priority) {
    if (!this.#registry) return null
    let held = this.#registry.get(name)
    if (!held) {
      const Ctor = /** @type {any} */ (globalThis).Highlight
      held = typeof Ctor === 'function' ? new Ctor() : new Set()
      held.priority = priority
      this.#registry.set(name, held)
    }
    return held
  }

  /**
   * Each mark's Range by its index in `marks`, for those that resolve.
   * @param {TextParts} parts @param {ReadonlyArray<Readonly<SieveTextMark>>} marks
   * @returns {Map<number, Range>}
   */
  #resolve(parts, marks) {
    /** @type {Map<number, Range>} */ const ranges = new Map()
    /** @type {Map<string, Array<{mark: Readonly<SieveTextMark>, index: number}>>} */ const byPart = new Map()
    marks.forEach((mark, index) => {
      const part = String((mark && mark.class) || '')
      const held = byPart.get(part)
      if (held) held.push({ mark, index })
      else byPart.set(part, [{ mark, index }])
    })
    for (const [part, entries] of byPart) {
      const held = parts[part]
      /** @type {ReadonlyArray<Element>} */
      const roots = !held ? [] : Array.isArray(held) ? held : [/** @type {Element} */ (held)]
      if (!roots.length) continue
      const { text, spans } = TextHighlights.#read(roots)
      const resolved = QuoteAnchor.spansFor(text, entries.map((e) => e.mark))
      for (const at of resolved) {
        const entry = /** @type {{mark: any, index: number}} */ (entries.find((e) => e.mark === at.mark))
        const range = TextHighlights.#range(roots[0], spans, at.start, at.end)
        if (range) ranges.set(entry.index, range)
      }
    }
    return ranges
  }

  /**
   * The elements' reading, each in turn, and where each of their text nodes
   * sits in it.
   * @param {ReadonlyArray<Element>} roots @returns {{text: string, spans: TextSpan[]}}
   */
  static #read(roots) {
    /** @type {TextSpan[]} */ const spans = []
    let text = ''
    /** @type {Element|null} */ let lastBlock = null
    for (const root of roots) {
      const walker = root.ownerDocument.createTreeWalker(root, 5 /* SHOW_ELEMENT | SHOW_TEXT */)
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        if (node.nodeType === 1) {
          if (/** @type {Element} */ (node).tagName === 'BR') text += '\n'
          continue
        }
        const t = /** @type {Text} */ (node)
        if (TextHighlights.#isLayout(t)) continue
        const value = t.data
        const block = TextHighlights.#blockOf(t, root)
        if (lastBlock && block !== lastBlock && text && !text.endsWith('\n')) text += '\n'
        lastBlock = block
        spans.push({ node: t, start: text.length, end: text.length + value.length })
        text += value
      }
    }
    return { text, spans }
  }

  /** Whether a text node is only the whitespace between block-level elements:
   *  each side of it is a block-level element or the edge of its parent, and at
   *  least one is an element. A space between two inline elements is text.
   *  @param {Text} t @returns {boolean} */
  static #isLayout(t) {
    if (t.data.trim() !== '') return false
    const parent = t.parentElement
    if (!parent || parent.closest('pre')) return false
    const sides = [t.previousSibling, t.nextSibling]
    if (!sides.some(Boolean)) return false
    return sides.every((n) => !n || (n.nodeType === 1 && TextHighlights.#BLOCKS.has(/** @type {Element} */ (n).tagName)))
  }

  /** @param {Node} node @param {Element} root @returns {Element} */
  static #blockOf(node, root) {
    for (let el = node.parentElement; el && el !== root; el = el.parentElement) {
      if (TextHighlights.#BLOCKS.has(el.tagName)) return el
    }
    return root
  }

  /**
   * @param {Element} root @param {TextSpan[]} spans @param {number} start @param {number} end
   * @returns {Range|null}
   */
  static #range(root, spans, start, end) {
    const from = spans.find((s) => start >= s.start && start < s.end)
    const to = spans.find((s) => end > s.start && end <= s.end)
    if (!from || !to) return null
    const range = root.ownerDocument.createRange()
    range.setStart(from.node, start - from.start)
    range.setEnd(to.node, end - to.start)
    return range
  }

  /** @returns {HighlightRegistry|null} */
  static #pageRegistry() {
    const css = /** @type {any} */ (globalThis).CSS
    return css && css.highlights ? css.highlights : null
  }
}
