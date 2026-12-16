// @ts-check
// fake-lens-host.js — FakeLensHost: a LensHost (contract/lens-host.js) whose
// every verb is a recording mock, whose PickFile answers the file it was built
// with, whose editor is every verb of the bound Editor resolving (StopBlockJob
// STOPPED, DetectExtractions no offers) unless built with another or none, and
// whose look a test changes with redraw().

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
   * @param {{picked?: PickedFile|null, editor?: boolean|object}} [options] the file `PickFile`
   *   answers (none answers null); `editor: false` builds the host with no editor, and an
   *   object is the editor itself (a rig's ordered editor, a draft's own)
   */
  constructor(options = {}) {
    const picked = options.picked || null
    this.desktop = Object.freeze({
      RevealAsset: vi.fn(() => Promise.resolve()),
      ExportAsset: vi.fn(() => Promise.resolve()),
      PickFile: vi.fn(() => Promise.resolve(picked)),
    })
    /** @type {any} */
    this.editor = options.editor === false ? null : typeof options.editor === 'object' ? options.editor : Object.freeze(fakeBinding(Editor, {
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

  /**
   * The ops of `type` sent through the editor's ApplyOp, in the order sent.
   * @param {string} type @returns {Array<Record<string, any>>}
   */
  ops(type) {
    return this.editor.ApplyOp.mock.calls.map((/** @type {any[]} */ c) => c[1]).filter((/** @type {any} */ op) => op.type === type)
  }

  /**
   * Each create sent through the editor's ApplyOp, as `[kind, attrs, anchor]`:
   * the anchor the block it follows, null for the front, undefined to append.
   * @returns {Array<[string, Record<string, any>, string|null|undefined]>}
   */
  creates() {
    return this.ops('create-block').map((op) => [op.kind, op.attrs, op.atFront ? null : op.afterBlockId])
  }

  /**
   * Each update sent through the editor's ApplyOp, as `{id, patch}`.
   * @returns {Array<{id: string, patch: Record<string, any>}>}
   */
  updates() {
    return this.ops('update-block').map((op) => ({ id: op.blockId, patch: op.attrs }))
  }

  /** How many listeners hear the redraw signal now. @returns {number} */
  get redrawListeners() { return this.#listeners.size }

  /** Changes the look: a new version, then every listener told. */
  redraw() {
    this.#look++
    for (const listener of [...this.#listeners]) listener.onRedraw()
  }
}
