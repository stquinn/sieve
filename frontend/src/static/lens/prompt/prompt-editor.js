// @ts-check
// A prompt IS its text: it has no block tree, so its container's provider offers
// the whole-content extension and nothing else. The mode is fixed 'markdown', and
// saving is `setContents` — the only way to state a container whose entire truth
// is a buffer.

import { AbstractEditor } from '../abstract-editor.js'
import { EditorMode } from '../../generated/bindings/sieve/sieve/domain/models.js'
import { MarkdownSurface } from '../document-editor/surfaces/markdown-surface.js'

/**
 * @typedef {object} PromptEditorOptions
 * @property {any} [provider] — the container's provider; a prompt demands only whole-content
 * @property {() => Promise<{body?: string, version?: number, scroll?: number}>} [loadContainer] — the host's loader (see AbstractEditor)
 */

/** The one surface a prompt has. */
const PROMPT_MODES = Object.freeze([EditorMode.ModeMarkdown])

export class PromptEditor extends AbstractEditor {
  /**
   * @param {string}              uuid
   * @param {PromptEditorOptions} [options]
   */
  constructor(uuid, options = {}) {
    super(uuid, options)
  }

  /**
   * @protected
   * @returns {import('../../generated/bindings/sieve/sieve/domain/models.js').EditorMode}
   */
  get _defaultMode() { return EditorMode.ModeMarkdown }

  /** @protected @returns {ReadonlyArray<import('../../generated/bindings/sieve/sieve/domain/models.js').EditorMode>} */
  get _modes() { return PROMPT_MODES }

  /**
   * Markdown ONLY — `mode` is deliberately ignored; a prompt has no other surface.
   * @protected
   * @param {import('../../generated/bindings/sieve/sieve/domain/models.js').EditorMode} mode
   * @returns {import('../abstract-surface.js').AbstractSurface}
   */
  _createSurface(mode) {
    return new MarkdownSurface(this)
  }

  /** @returns {Promise<unknown>} */
  flushSave() {
    // A reload replaces the whole document; a save mid-reload would race it.
    if (this.isSaveSuppressed()) return Promise.resolve()
    // An untouched prompt has nothing to state; saving one is a write for a
    // prompt the user only READ.
    if (!this.holdsEdits) return Promise.resolve()

    const s = this.surface
    const body = (s && s.body) || ''
    const provider = this.provider
    // A prompt persists by STATING ITSELF: the buffer is the container, so the only
    // way to save it is to hand the whole thing over. A bare construction (no
    // provider) resolves quietly. Its answer is the only word that the save
    // landed: a prompt is no stored container, and no workspace frame tells it.
    const saved = provider ? provider.setContents(body) : Promise.resolve()
    return Promise.resolve(saved)
      .then(() => { if (this.surface && this.surface.body === body) this._setHoldsEdits(false) })
      .catch((err) => { console.error('[editor] save failed', err) })
  }

  /**
   * @override — a prompt is held by this lens until it is SAVED: the surface
   * handing its buffer over stores nothing.
   * @protected
   */
  _editsHanded() {}
}
