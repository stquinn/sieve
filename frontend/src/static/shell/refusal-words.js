// @ts-check
// refusal-words.js — RefusalWords: what a person reads of a call Go refused.

import { Refusal } from '../generated/bindings/sieve/sieve/domain/models.js'

/**
 * The words of each Refusal, the code Go answers instead of doing what the page
 * asked. A refused call rejects with its code as the error's `cause`.
 */
export class RefusalWords {
  /** @type {Readonly<Record<string, string>>} */
  static #WORDS = Object.freeze({
    [Refusal.RefusalBlankName]: 'A name cannot be blank.',
    [Refusal.RefusalNameTooLong]: 'That name is too long for a notebook.',
    [Refusal.RefusalNamedByTablet]: 'This notebook is named on its tablet.',
    [Refusal.RefusalStillOffered]: 'The tablet still has this notebook. Delete it there, or stop sharing it, first.',
    [Refusal.RefusalAssetInUse]: 'Used in this document — delete the block that holds it first',
  })

  /** The words of `refusal`, "" for the zero Refusal and for one with none.
   *  @param {string|undefined} refusal @returns {string} */
  static of(refusal) { return RefusalWords.#WORDS[refusal ?? ''] ?? '' }

  /** Why a call failed: the words of its refusal, or else what the error says of itself.
   *  @param {unknown} err @returns {string} */
  static why(err) {
    if (!(err instanceof Error)) return String(err ?? '')
    return RefusalWords.of(/** @type {string|undefined} */ (err.cause)) || err.message
  }
}
