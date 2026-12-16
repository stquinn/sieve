// @ts-check
// BlockRecordView — one whole block drawn as a RECORD: its kind's own renderer,
// with its normal chrome, marked READ-ONLY, so each kind drops its own editing
// and mutating affordances. No renderer is given a provider, so every outbound
// verb but retry is inert twice over.
//
// Handed a BlockRetryPort, the view hands it to the renderer, and, while the
// block it drew is failed (ERROR or TIMEOUT) and its kind draws no Retry of its
// own, places one RetryControl under the block. The view is drawn again from
// attrs when the block changes, so the control goes once the block is no longer
// failed.
//
// It is told the CONTAINER the block lives in, because a reference to something
// processed server-side is only fetchable relative to the container holding it.
//
// The renderer is handed the DrawnBlocks this view was given, so the block is
// there under its own id while it is drawn.
//
// A renderer that offers an open intent (`onOpen`, reporting a target that
// carries the address it opens, whether that names a FILE, and optionally
// `seek`, the text looked for there) has it forwarded to a callback this view
// was handed: a file's address to `openFile`, any other address to `open` with
// its text. The view knows no kind that offers one.

import { SieveBlock } from '../contract/sieve-block.js'
import { getBlockRenderer } from './block-renderers.js'
import { documentAssetUrl } from './asset-urls.js'
import { getLowlight, hastToHtml } from './highlighting.js'
import { RetryControl } from './retry-control.js'

/**
 * What a record view is told: where a block's open intents go, the DrawnBlocks,
 * the InkPagePort, the BlockRetryPort and the LensHost every renderer it draws
 * with is handed.
 * @typedef {{open?: (uri: string, seek?: string) => void, openFile?: (uri: string) => void,
 *   drawnBlocks?: import('./drawn-blocks.js').DrawnBlocks|null,
 *   inkPages?: import('../contract/ink-container-provider.js').InkPagePort|null,
 *   blockRetry?: import('../contract/container-provider.js').BlockRetryPort|null,
 *   lensHost?: import('../contract/lens-host.js').LensHost|null}} RecordOptions
 */

export class BlockRecordView {
  /** @type {string} */ #container
  /** @type {((uri: string, seek?: string) => void)|null} */ #open
  /** @type {((uri: string) => void)|null} */ #openFile
  /** @type {import('./drawn-blocks.js').DrawnBlocks|null} */ #drawnBlocks
  /** @type {import('../contract/ink-container-provider.js').InkPagePort|null} */ #inkPages
  /** @type {import('../contract/container-provider.js').BlockRetryPort|null} */ #blockRetry
  /** @type {import('../contract/lens-host.js').LensHost|null} */ #lensHost
  /** @type {import('./block-renderer.js').BlockRenderer|null} */ #renderer = null

  /**
   * @param {string} [container] the uuid of the container the block lives in
   * @param {RecordOptions} [options]
   *   `open` is told the address a drawn block asks to open, and the text it
   *   seeks there when it names one; `openFile` is told the address of a file
   *   a drawn block asks to open. Without the one a target needs, that
   *   open is not heard. `drawnBlocks`, `inkPages`, `blockRetry` and `lensHost` are handed
   *   to every renderer this view draws with; without `blockRetry` no Retry is
   *   placed.
   */
  constructor(container, options = {}) {
    this.#container = String(container || '')
    this.#open = typeof options.open === 'function' ? options.open : null
    this.#openFile = typeof options.openFile === 'function' ? options.openFile : null
    this.#drawnBlocks = options.drawnBlocks || null
    this.#inkPages = options.inkPages || null
    this.#blockRetry = options.blockRetry || null
    this.#lensHost = options.lensHost || null
  }

  /**
   * Draws a block, releasing whatever this view drew before.
   * @param {string} kind
   * @param {Record<string, any>} attrs the block's wire attrs
   * @returns {HTMLElement|null} the block's DOM, or null when nothing draws its kind
   */
  draw(kind, attrs) {
    this.destroy()
    const Renderer = getBlockRenderer(kind)
    if (!Renderer) return null
    const renderer = new Renderer(new SieveBlock(kind, this.#resolved(attrs || {})), null, undefined,
      { readOnly: true, drawnBlocks: this.#drawnBlocks, container: this.#container, inkPages: this.#inkPages, blockRetry: this.#blockRetry, lensHost: this.#lensHost })
    const dom = renderer.render()
    if (BlockRecordView.#writeOwnText(renderer, attrs || {})) renderer.update(renderer.block)
    this.#forwardOpen(renderer)
    this.#offerRetry(renderer, dom, attrs || {})
    this.#renderer = renderer
    return dom
  }

  /**
   * Places a RetryControl under a failed block, when this view was handed a
   * port and the block's kind draws no Retry of its own.
   * @param {import('./block-renderer.js').BlockRenderer} renderer @param {HTMLElement} dom
   * @param {Record<string, any>} attrs
   */
  #offerRetry(renderer, dom, attrs) {
    if (!this.#blockRetry || renderer.drawsOwnRetry || !RetryControl.failed(attrs.status)) return
    dom.appendChild(new RetryControl(attrs.status, () => renderer.retry()).element)
  }

  /** @param {any} renderer */
  #forwardOpen(renderer) {
    const open = this.#open, openFile = this.#openFile
    if ((!open && !openFile) || typeof renderer.onOpen !== 'function') return
    renderer.onOpen((/** @type {{uri?: string, seek?: string, file?: boolean}} */ target) => {
      const uri = String((target && target.uri) || '')
      const seek = String((target && target.seek) || '')
      if (!uri) return
      if (target.file) { if (openFile) openFile(uri); return }
      if (!open) return
      if (seek) open(uri, seek)
      else open(uri)
    })
  }

  /** The renderer of the block last drawn, or null. @returns {import('./block-renderer.js').BlockRenderer|null} */
  get renderer() { return this.#renderer }

  /** Releases the renderer this view drew with. Idempotent. */
  destroy() {
    if (this.#renderer) this.#renderer.destroy()
    this.#renderer = null
  }

  /**
   * The attrs with what a LENS would have resolved for them added.
   *
   * A kind whose content was processed server-side names the result by a
   * reference the container holds, and turning that into a fetchable url takes
   * the container. A block that was never processed gets nothing, and its kind
   * falls back to whatever it can show from its own text — as does one whose
   * reference names a container this view was not told.
   * @param {Record<string, any>} attrs
   * @returns {Record<string, any>}
   */
  #resolved(attrs) {
    const ref = String(attrs.parsedAssetRef || '')
    // A ref the store minted is already a served route and needs no container;
    // only a bare one has to be resolved against the container holding it.
    if (!ref || (!ref.startsWith('/') && !this.#container)) return attrs
    return Object.assign({}, attrs, { resolvedAssetUrl: documentAssetUrl(this.#container, ref) })
  }

  /**
   * Writes the text a lens would otherwise own into the renderer.
   *
   * A kind whose content is literal source text renders it through a ProseMirror
   * contentDOM in a document — the renderer builds the `<code>` and PM fills it.
   * There is no ProseMirror here, so the record fills it, and highlights the
   * element rather than the subtree: the shared subtree pass wraps every `<pre>`
   * in a line gutter, and the renderer already drew one.
   *
   * The renderer may be handed its marks as it finishes rendering, before this
   * text is there; updating it once the text is written draws them over it.
   * @param {any} renderer @param {Record<string, any>} attrs
   * @returns {boolean} whether there was text to write, and so marks to draw again
   */
  static #writeOwnText(renderer, attrs) {
    const code = typeof renderer.codeElement === 'undefined' ? null : renderer.codeElement
    if (!code) return false
    const source = String(attrs.source || '')
    code.textContent = source
    if (typeof renderer.syncGutterLineCount === 'function') renderer.syncGutterLineCount(source)
    const lang = String(attrs.language || '').trim()
    const low = getLowlight()
    if (lang && lang !== 'unknown' && low && source) {
      try { code.innerHTML = hastToHtml(low.highlight(lang, source).children) } catch (e) { /* unknown language: the plain text stands */ }
    }
    return true
  }
}
