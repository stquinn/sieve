// @ts-check
// The host's WholeContentProvider for a prompt: its text is the prompt's
// addendum, read and kept through the bound prompts. A prompt is no container
// the editor holds, so it has no blocks, no mode to leave and no change cue
// after the one at subscribe.

import { WholeContentAdapter } from './whole-content-adapter.js'

export class PromptAdapter extends WholeContentAdapter {
  /** @returns {Promise<string>} */
  getContents() { return this._documents.promptText(this.getUuid()) }

  /** @param {string} text @returns {Promise<void>} */
  setContents(text) { return this._documents.savePrompt(this.getUuid(), text || '') }

  /** @param {string} text */
  flushContents(text) {
    this._documents.savePrompt(this.getUuid(), text || '')
      .catch((err) => console.warn('[prompt] the prompt was not kept', this.getUuid(), err))
  }
}
