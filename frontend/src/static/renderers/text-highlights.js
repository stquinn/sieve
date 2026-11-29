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
// document's FlatText joins textblocks with — and at each `<br>`. A mark whose
// part was not handed, or whose quote does not resolve there, is not drawn.

import { QuoteAnchor } from './quote-anchor.js'

/** @typedef {import('../contract/container-update-listener.js').SieveTextMark} SieveTextMark */
/** @typedef {{add: (r: Range) => any, delete: (r: Range) => any, priority?: number}} HighlightLike */
/** @typedef {{get: (name: string) => any, set: (name: string, h: any) => any}} HighlightRegistry */
/** @typedef {Readonly<Record<string, Element|null|undefined>>} TextParts  a mark's class → the element holding that part's text */
/** @typedef {{parts: TextParts, marks: ReadonlyArray<Readonly<SieveTextMark>>, ranges: Map<number, Range>, current: number|null}} FeaturePaint */

/** One text node's place in a part's reading. @typedef {{node: Text, start: number, end: number}} TextSpan */

export class TextHighlights {
  /** The features whose marks the stylesheet gives a look (`::highlight(sieve-{feature})`).
   *  A renderer may not import the generated wire module, so the words are
   *  stated here; text-highlights.test.js pins them to the wire's `Feature`. */
  static Feature = Object.freeze({ FIND: 'find' })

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
   * The current mark is kept when the new set still has that index.
   * @param {string} feature
   * @param {TextParts} parts
   * @param {ReadonlyArray<Readonly<SieveTextMark>>} marks
   */
  draw(feature, parts, marks) {
    const was = this.#paints.get(feature)
    this.#unpaint(feature)
    if (!marks || !marks.length) { this.#paints.delete(feature); return }
    /** @type {FeaturePaint} */
    const paint = { parts: parts, marks: marks, ranges: this.#resolve(parts, marks), current: was ? was.current : null }
    if (paint.current !== null && paint.current >= marks.length) paint.current = null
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
   * Shows mark `index` of the feature's set as current and brings it into view;
   * a mark not drawn brings `fallback` into view instead. `null` shows none as
   * current and moves nothing.
   * @param {string} feature @param {number|null} index @param {Element|null} [fallback]
   */
  showCurrent(feature, index, fallback) {
    const paint = this.#paints.get(feature)
    if (paint) {
      this.#unpaint(feature)
      paint.current = index
      this.#paint(feature)
    }
    if (index === null) return
    const range = paint ? paint.ranges.get(index) : undefined
    const start = range ? range.startContainer : null
    const target = start ? (start.nodeType === 1 ? /** @type {Element} */ (start) : start.parentElement) : (fallback || null)
    if (target && typeof target.scrollIntoView === 'function') target.scrollIntoView({ block: 'nearest' })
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
      const el = parts[part]
      if (!el) continue
      const { text, spans } = TextHighlights.#read(el)
      const resolved = QuoteAnchor.spansFor(text, entries.map((e) => e.mark))
      for (const at of resolved) {
        const entry = /** @type {{mark: any, index: number}} */ (entries.find((e) => e.mark === at.mark))
        const range = TextHighlights.#range(el, spans, at.start, at.end)
        if (range) ranges.set(entry.index, range)
      }
    }
    return ranges
  }

  /**
   * An element's reading and where each of its text nodes sits in it.
   * @param {Element} root @returns {{text: string, spans: TextSpan[]}}
   */
  static #read(root) {
    /** @type {TextSpan[]} */ const spans = []
    let text = ''
    /** @type {Element|null} */ let lastBlock = null
    const doc = root.ownerDocument
    const walker = doc.createTreeWalker(root, 5 /* SHOW_ELEMENT | SHOW_TEXT */)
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
    return { text, spans }
  }

  /** Whether a text node is only the whitespace between block-level elements.
   *  @param {Text} t @returns {boolean} */
  static #isLayout(t) {
    if (t.data.trim() !== '') return false
    const parent = t.parentElement
    if (!parent || parent.closest('pre')) return false
    return Array.from(parent.children).some((c) => TextHighlights.#BLOCKS.has(c.tagName))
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
