// @ts-check
// A prompt IS its text: it has no block tree, so its container's provider offers
// the whole-content extension and nothing else. The mode is fixed 'markdown'. Its
// text is handed to Go as a document's markdown is (flushContents), and saved by
// the workspace's save as any container is.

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
}
