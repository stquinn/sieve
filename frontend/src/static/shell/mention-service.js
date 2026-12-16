// @ts-check
// MentionService: the `@` picker's typeahead and its address lookup, through
// the bound workspace's Mentions and Resolve.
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
 * What MentionService needs of the bound workspace.
 * @typedef {object} MentionWorkspace
 * @property {(q: string) => Promise<MentionCandidate[]>} Mentions
 * @property {import('./service-context.js').WorkspaceBindings['Resolve']} Resolve
 */

export class MentionService {
  /** @type {MentionWorkspace} */ #workspace

  /** @param {MentionWorkspace} workspace the bound workspace */
  constructor(workspace) {
    if (!workspace || typeof workspace.Mentions !== 'function' || typeof workspace.Resolve !== 'function') {
      throw new ContractViolation('MentionService requires the bound workspace')
    }
    this.#workspace = workspace
  }

  /**
   * Asks Go what `query` could mention: every durable thing whose name holds
   * it, best first. Resolves with the candidates, or with an empty list when the
   * call fails — it NEVER rejects.
   * @param {string} query
   * @returns {Promise<MentionCandidate[]>}
   */
  search(query) {
    return this.#workspace.Mentions(query || '').then(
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
    return this.#workspace.Resolve(address).then(
      (/** @type {import('../generated/bindings/sieve/sieve/domain/models.js').OpenTarget} */ target) => ({ ...target, found: true, error: '' }),
      (err) => ({ uri: address, found: false, uuid: '', blockId: '', kind: '', title: '', error: String((err && err.message) || err) })
    )
  }
}
