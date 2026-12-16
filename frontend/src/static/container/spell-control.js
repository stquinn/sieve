// @ts-check
// spell-control.js — SpellControl: whether spelling is checked, and the
// spelling verbs, through the bound workspace. Accepting a word for now
// (IgnoreWord) or for good (LearnWord) is a judgement about that word; the
// switch turns the feature itself on or off (SetWorkspaceFeature, the one
// switch every text-service producer shares, naming spelling as its subject).
//
// Spelling is checked in every document or in none: Go keeps the switch in the
// person's settings and applies it to every open document at once. This holds
// the last value the page read at boot or sent, since a switch has to repaint
// the instant it is pressed. None of the verbs answers anything a page draws:
// what a client sees of any of them is the marks that follow.

import { Feature } from '../generated/bindings/sieve/sieve/domain/models.js'

/**
 * What SpellControl needs of the bound workspace.
 * @typedef {object} SpellWorkspace
 * @property {typeof import('../generated/bindings/sieve/sieve/bound/workspace.js').SetWorkspaceFeature} SetWorkspaceFeature
 * @property {(word: string) => Promise<void>} IgnoreWord
 * @property {(word: string) => Promise<void>} LearnWord
 */

export class SpellControl {
  /** @type {SpellWorkspace} */ #workspace
  /** @type {boolean} */ #enabled = true

  /** @param {SpellWorkspace} workspace the bound workspace */
  constructor(workspace) {
    this.#workspace = workspace
  }

  /** @returns {boolean} whether spell checking is on; on until the persisted setting is read */
  get enabled() { return this.#enabled }

  /** @param {boolean} enabled the persisted setting, as the page read it at boot */
  set enabled(enabled) { this.#enabled = enabled }

  /**
   * Turns checking on or off, and tells the server, which persists it and
   * either clears every mark or re-checks every open document. Spelling takes no
   * parameters: it is on or off.
   * @param {boolean} enabled
   */
  check(enabled) {
    this.#enabled = !!enabled
    this.#workspace.SetWorkspaceFeature(Feature.FeatureSpellCheck, this.#enabled, {})
      .catch((err) => console.warn('[spell] switch', err))
  }

  /**
   * Stops flagging a word for the rest of this run.
   * @param {string} word as it was written; the server folds it
   */
  ignore(word) {
    if (!word) return
    this.#workspace.IgnoreWord(word).catch((err) => console.warn('[spell] ignore', err))
  }

  /**
   * Adds a word to the user's dictionary, which survives a restart.
   * @param {string} word as it was written; the server folds it
   */
  learn(word) {
    if (!word) return
    this.#workspace.LearnWord(word).catch((err) => console.warn('[spell] learn', err))
  }
}
