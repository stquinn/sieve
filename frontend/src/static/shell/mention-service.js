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

/** @typedef {import('../generated/bindings/sieve/sieve/domain/models.js').Candidate} Candidate */
/** @typedef {import('../generated/bindings/sieve/sieve/domain/models.js').OpenTarget} OpenTarget */

/** What MentionService needs of the bound workspace.
 *  @typedef {Pick<import('./service-context.js').WorkspaceBindings, 'Mentions'|'Resolve'>} MentionWorkspace */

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
   * @returns {Promise<Candidate[]>}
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
   * or prefix-tested on the way out. Resolves with the target Go answers, or
   * with null when the address is empty or Go refuses it (it names nothing). It
   * NEVER rejects.
   * @param {string} uri
   * @returns {Promise<OpenTarget|null>}
   */
  resolve(uri) {
    const address = (uri || '').trim()
    if (!address) return Promise.resolve(null)
    return this.#workspace.Resolve(address).then((target) => target, () => null)
  }
}
