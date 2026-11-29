// @ts-check
// A stand-in for the page's CSS highlight registry (`CSS.highlights`), which
// jsdom and happy-dom do not have, and a text mark to paint with it.

import { vi } from 'vitest'

export class FakeHighlights {
  /** @type {Map<string, Set<Range>>} */ registry = new Map()

  /** Puts this registry where TextHighlights looks for the page's. Undo with `vi.unstubAllGlobals()`. */
  install() {
    vi.stubGlobal('CSS', { highlights: this.registry })
    return this
  }

  /** The text of every range painted under `name`. @param {string} name @returns {string[]} */
  painted(name) {
    const held = this.registry.get(name)
    return held ? Array.from(held, (r) => r.toString()) : []
  }

  /** The find marks painted, and the current one. @returns {{all: string[], current: string[]}} */
  find() {
    return { all: this.painted('sieve-find'), current: this.painted('sieve-find-current') }
  }

  /**
   * A literal text mark.
   * @param {string} quote @param {number} [occurrence] @param {string} [cls] the part it is in
   * @returns {import('../../src/static/contract/container-update-listener.js').SieveTextMark}
   */
  static mark(quote, occurrence = 0, cls = 'code') {
    return { locator: 'L', quote, occurrence, grain: 'literal', start: 0, end: 0, class: cls, suggestions: [] }
  }
}
