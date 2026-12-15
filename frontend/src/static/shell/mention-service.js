// @ts-check
// MentionService: the `@` picker's typeahead and its address lookup, through
// the bound editor's Mentions and Resolve.
//
// It is the ONLY place the picker reaches Go, and debouncing is not its
// business: it asks whatever it is asked, whenever it is asked.
//
// JS NEVER DECODES A COORDINATE — a uri travels through here as an OPAQUE
// string, and what comes back is already actionable: a uuid and a block id.

import { ContractViolation } from '../contract/sieve-block.js'

/**
 * One offer from Go's Router enumeration face (`domain.Candidate`).
 * @typedef {object} MentionCandidate
 * @property {string} uri
 * @property {string} title
 * @property {string} [kind]
 * @property {string} [detail]  the picker's disambiguation line (folder · snippet)
 * @property {string} [summary] the target's OWN one-liner — a different sentence
 *   from `detail`, and what an accepted mention seeds into the block it mints
 */

/**
 * Where a coordinate opens (Go's `domain.OpenTarget`) — the only thing the
 * frontend is allowed to know about an address. `found` false means Go refused
 * or found nothing, and `error` says which.
 * @typedef {object} MentionTarget
 * @property {string} uri      the address it was resolved from
 * @property {boolean} found
 * @property {string} uuid     the document to open
 * @property {string} blockId  the block to reveal, empty for a whole container
 * @property {string} kind
 * @property {string} title
 * @property {string} error
 */

/**
 * What MentionService needs of the bound editor.
 * @typedef {object} MentionEditor
 * @property {(q: string) => Promise<MentionCandidate[]>} Mentions
 * @property {(uri: string) => Promise<{URI: string, UUID: string, BlockID: string, Kind: string, Title: string}>} Resolve
 */

export class MentionService {
  /** @type {MentionEditor} */ #editor

  /** @param {MentionEditor} editor the bound editor */
  constructor(editor) {
    if (!editor || typeof editor.Mentions !== 'function' || typeof editor.Resolve !== 'function') {
      throw new ContractViolation('MentionService requires the bound editor')
    }
    this.#editor = editor
  }

  /**
   * Asks Go what `query` could mention: every durable thing whose name holds
   * it, best first. Resolves with the candidates, or with an empty list when the
   * call fails — it NEVER rejects.
   * @param {string} query
   * @returns {Promise<MentionCandidate[]>}
   */
  search(query) {
    return this.#editor.Mentions(query || '').then(
      (candidates) => (Array.isArray(candidates) ? candidates : []),
      (err) => {
        console.warn('[mention] search', err)
        return []
      }
    )
  }

  /**
   * Asks Go WHERE a coordinate opens. `uri` is opaque here — never parsed, split
   * or prefix-tested on the way out. Resolves with the target, which says
   * `found: false` and why when Go refuses it, or with null when the address is
   * empty. It NEVER rejects.
   * @param {string} uri
   * @returns {Promise<MentionTarget|null>}
   */
  resolve(uri) {
    const address = (uri || '').trim()
    if (!address) return Promise.resolve(null)
    return this.#editor.Resolve(address).then(
      (target) => ({
        uri: (target && target.URI) || address,
        found: true,
        uuid: (target && target.UUID) || '',
        blockId: (target && target.BlockID) || '',
        kind: (target && target.Kind) || '',
        title: (target && target.Title) || '',
        error: '',
      }),
      (err) => ({ uri: address, found: false, uuid: '', blockId: '', kind: '', title: '', error: String((err && err.message) || err) })
    )
  }
}
