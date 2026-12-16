// @ts-check
// spell-control.js — SpellControl: the workspace's spelling verbs, through the
// bound editor. Accepting a word for now (IgnoreWord) or for good (LearnWord)
// is a judgement about that word; the toggle switches the feature itself
// (SetWorkspaceFeature, the one switch every text-service producer shares,
// naming spelling as its subject). It holds the one piece of state the client
// keeps about spelling: whether the toggle is on.
//
// None of the three answers anything the page draws: what a client sees of any
// of them is the marks that follow, which the lens already draws without
// knowing why they changed.
//
// The toggle's state is a persisted GLOBAL. The page reads it at boot and the
// server owns it thereafter, so this holds the last value it sent rather than
// asking: the button has to repaint the instant it is pressed.

import { Feature } from '../generated/bindings/sieve/sieve/domain/models.js'

/**
 * What SpellControl needs of the bound editor.
 * @typedef {object} SpellEditor
 * @property {import('./service-context.js').EditorBindings['SetWorkspaceFeature']} SetWorkspaceFeature
 * @property {(word: string) => Promise<void>} IgnoreWord
 * @property {(word: string) => Promise<void>} LearnWord
 */

export class SpellControl {
  /** @type {SpellEditor} */ #editor
  /** @type {boolean} */ #enabled = true

  /** @param {SpellEditor} editor the bound editor */
  constructor(editor) {
    this.#editor = editor
  }

  /** @returns {boolean} whether spell checking is on; on until the persisted setting is read */
  get enabled() { return this.#enabled }

  /** @param {boolean} enabled the persisted setting, as the page read it at boot */
  set enabled(enabled) { this.#enabled = enabled }

  /**
   * Flips the toggle and tells the server, which persists it and either clears
   * every mark or re-checks every open document. Spelling takes no parameters:
   * it is on or off.
   * @returns {boolean} the state flipped INTO
   */
  toggle() {
    this.#enabled = !this.#enabled
    this.#editor.SetWorkspaceFeature(Feature.FeatureSpellCheck, this.#enabled, {})
      .catch((err) => console.warn('[spell] toggle', err))
    return this.#enabled
  }

  /**
   * Stops flagging a word for the rest of this run.
   * @param {string} word as it was written; the server folds it
   */
  ignore(word) {
    if (!word) return
    this.#editor.IgnoreWord(word).catch((err) => console.warn('[spell] ignore', err))
  }

  /**
   * Adds a word to the user's dictionary, which survives a restart.
   * @param {string} word as it was written; the server folds it
   */
  learn(word) {
    if (!word) return
    this.#editor.LearnWord(word).catch((err) => console.warn('[spell] learn', err))
  }
}
