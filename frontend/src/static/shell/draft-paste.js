// @ts-check
// DraftPaste: a paste into a draft, through the bound editor's DraftPaste.
//
// A draft is the client's own container, so Go places nothing in it: it builds
// the blocks the paste makes, as a note's paste would, and answers them for the
// host to place.

import { ContractViolation } from '../contract/sieve-block.js'

/** @typedef {import('../lens/document-editor/prosemirror-editor.js').PastePayload} PastePayload */

/** A block as Go built it for a draft. @typedef {import('../generated/bindings/sieve/sieve/block/models.js').FrontendBlock} DraftBlock */

/**
 * What DraftPaste needs of the bound editor.
 * @typedef {object} DraftPasteEditor
 * @property {(container: string, items: any[], native: boolean) => Promise<DraftBlock[]>} DraftPaste
 */

export class DraftPaste {
  /** @type {DraftPasteEditor} */ #editor

  /** @param {DraftPasteEditor} editor the bound editor */
  constructor(editor) {
    if (!editor || typeof editor.DraftPaste !== 'function') {
      throw new ContractViolation('DraftPaste requires the bound editor')
    }
    this.#editor = editor
  }

  /**
   * Asks Go for the blocks a paste into a draft makes, any bytes they hold kept
   * as assets of `container`. Resolves with them in paste order, empty when the
   * paste makes none, the container is unknown or the call fails. It NEVER
   * rejects.
   * @param {string} container
   * @param {PastePayload} payload
   * @returns {Promise<DraftBlock[]>}
   */
  build(container, payload) {
    if (!container) return Promise.resolve([])
    return this.#editor.DraftPaste(container, (payload && payload.items) || [], !!(payload && payload.native)).then(
      (blocks) => (Array.isArray(blocks) ? blocks : []),
      (err) => {
        console.warn('[draft-paste]', err)
        return []
      }
    )
  }
}
