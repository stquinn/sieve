// @ts-check
// fake-lens-host.js — FakeLensHost: a LensHost (contract/lens-host.js) whose
// every verb is a recording mock, whose spelling setting the toggle flips, and
// whose redraw signal a test fires with redraw().

import { vi } from 'vitest'

/** @implements {import('../../src/static/contract/lens-host.js').LensHost} */
export class FakeLensHost {
  /** @type {boolean} */ #spelling
  /** @type {number} */ #look = 0
  /** @type {Set<import('../../src/static/contract/lens-host.js').RedrawListener>} */ #listeners = new Set()

  requestOpen = vi.fn()
  requestReveal = vi.fn()
  requestExport = vi.fn()
  requestWebClip = vi.fn()
  requestAttach = vi.fn()
  requestExplain = vi.fn()
  requestAsk = vi.fn()
  requestHelp = vi.fn()
  requestToggleSpelling = vi.fn(() => { this.#spelling = !this.#spelling })

  /** @param {{spelling?: boolean}} [options] */
  constructor(options = {}) {
    this.#spelling = !!options.spelling
  }

  getSpelling() { return this.#spelling }

  getLookVersion() { return this.#look }

  /** @param {import('../../src/static/contract/lens-host.js').RedrawListener} listener */
  subscribeRedraw(listener) { this.#listeners.add(listener) }

  /** @param {import('../../src/static/contract/lens-host.js').RedrawListener} listener */
  unsubscribeRedraw(listener) { this.#listeners.delete(listener) }

  /** How many listeners hear the redraw signal now. @returns {number} */
  get redrawListeners() { return this.#listeners.size }

  /** Fires the redraw signal: a new look, then every listener told. */
  redraw() {
    this.#look++
    for (const listener of [...this.#listeners]) listener.onRedraw()
  }
}
