// @ts-check
// fake-lens-host.js — FakeLensHost: a LensHost (contract/lens-host.js) whose
// every verb is a recording mock, whose PickFile answers the file it was built
// with, whose editor is every verb of the bound Editor resolving (StopBlockJob
// STOPPED, DetectExtractions no offers) unless built without one, and whose look
// a test changes with redraw().

import { vi } from 'vitest'
import { fakeBinding } from './service-rig.js'
import { Editor } from '../../src/static/generated/bindings/sieve/sieve/bound/index.js'

/** @typedef {import('../../src/static/contract/lens-host.js').RedrawListener} RedrawListener */
/** @typedef {import('../../src/static/contract/lens-host.js').PickedFile} PickedFile */

/** @implements {import('../../src/static/contract/lens-host.js').LensHost} */
export class FakeLensHost {
  /** @type {number} */ #look = 0
  /** @type {Set<RedrawListener>} */ #listeners = new Set()

  /**
   * @param {{picked?: PickedFile|null, editor?: boolean}} [options] the file `PickFile`
   *   answers (none answers null); `editor: false` builds the host with no editor, as a draft's is
   */
  constructor(options = {}) {
    const picked = options.picked || null
    this.desktop = Object.freeze({
      RevealAsset: vi.fn(() => Promise.resolve()),
      ExportAsset: vi.fn(() => Promise.resolve()),
      PickFile: vi.fn(() => Promise.resolve(picked)),
    })
    /** @type {any} */
    this.editor = options.editor === false ? null : Object.freeze(fakeBinding(Editor, {
      StopBlockJob: () => Promise.resolve('STOPPED'),
      DetectExtractions: () => Promise.resolve([]),
    }))
    this.tabs = Object.freeze({ open: vi.fn() })
    this.look = Object.freeze({
      getVersion: () => this.#look,
      subscribe: (/** @type {RedrawListener} */ listener) => { this.#listeners.add(listener) },
      unsubscribe: (/** @type {RedrawListener} */ listener) => { this.#listeners.delete(listener) },
    })
    this.ask = Object.freeze({ open: vi.fn() })
    this.help = Object.freeze({ show: vi.fn() })
  }

  /** How many listeners hear the redraw signal now. @returns {number} */
  get redrawListeners() { return this.#listeners.size }

  /** Changes the look: a new version, then every listener told. */
  redraw() {
    this.#look++
    for (const listener of [...this.#listeners]) listener.onRedraw()
  }
}
