// @ts-check
// The host's WholeContentProvider for a prompt: its text is the prompt's
// addendum, read and kept through the bound prompts. A prompt is no container
// the editor holds, so it has no blocks, no mode to leave and no change cue
// after the one at subscribe.

import { WholeContentAdapter } from './whole-content-adapter.js'

export class PromptAdapter extends WholeContentAdapter {
  /** A prompt's traits: its text is the person's to edit, and nothing reloads it. */
  static #TRAITS = Object.freeze({ holdsText: true, readOnly: false, reloadOnContentChange: false })

  /**
   * Loads the prompt: its addendum is its body, shown as markdown.
   * @returns {Promise<import('./document-service.js').Loaded>}
   */
  load() {
    return this.getContents().then((body) => ({ body: body, meta: { mode: 'markdown' }, scroll: 0, version: 0, presenting: false, traits: PromptAdapter.#TRAITS }))
  }

  /** @returns {Promise<string>} the prompt's addendum */
  getContents() { return this._services.prompts.Addendum(this.getUuid()) }

  /** @param {string} text @returns {Promise<void>} */
  setContents(text) { return this._services.prompts.SaveAddendum(this.getUuid(), text || '') }

  /** @param {string} text */
  flushContents(text) {
    this.setContents(text).catch((err) => console.warn('[prompt] the prompt was not kept', this.getUuid(), err))
  }
}
