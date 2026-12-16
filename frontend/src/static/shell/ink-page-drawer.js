// @ts-check
// InkPageDrawer: draws a Digital Note's page when the app asks (the desktop
// app's page-draw event). It draws the page the request carries with
// InkRenderer, rasterises that SVG to a PNG and answers through the bound
// notebooks' PageDrawn under the request's id: the PNG in base64, or why there
// is none. It needs no tab open.

import { ContractViolation } from '../contract/sieve-block.js'
import { InkRenderer, INK_RULES } from '../renderers/ink-renderer.js'
import { ImageClipboard } from '../renderers/copy-image.js'
import * as AppEvent from '../generated/bindings/events/index.js'

/** @typedef {import('../renderers/ink-renderer.js').InkPage} InkPage */
/** @typedef {import('../renderers/ink-renderer.js').InkWindow} InkWindow */

/**
 * The framing of an unbounded page's image: the margin left round its ink, in
 * page units, and the most pixels its longer side may have.
 */
export const INK_PAGE_IMAGE = Object.freeze({ margin: 0.05, maxSide: 4096 })

/**
 * @typedef {object} InkPageDrawerOptions
 * @property {InkRenderer} [renderer] defaults to a fresh InkRenderer
 * @property {{svgToPng: (svg: string, width: number, height: number) => Promise<Blob>}} [rasteriser]
 *   defaults to an ImageClipboard
 */

/**
 * What InkPageDrawer answers through: the bound notebooks' PageDrawn.
 * @typedef {object} PageDrawnNotebooks
 * @property {(request: string, drawing: {png?: string, error?: string}) => Promise<void>} PageDrawn
 */

export class InkPageDrawer {
  /** @type {PageDrawnNotebooks} */ #notebooks
  /** @type {InkRenderer} */ #renderer
  /** @type {NonNullable<InkPageDrawerOptions['rasteriser']>} */ #rasteriser
  /** @type {() => void} stops hearing the app's asks */ #unhear

  /**
   * Draws each page the app asks for from now on.
   * @param {Pick<import('./desktop-bridge.js').DesktopBridge, 'on'>} events what the desktop app tells the page
   * @param {PageDrawnNotebooks} notebooks the bound notebooks it answers through
   * @param {InkPageDrawerOptions} [options]
   */
  constructor(events, notebooks, options = {}) {
    if (!events || typeof events.on !== 'function') {
      throw new ContractViolation('InkPageDrawer requires the desktop app\'s events')
    }
    if (!notebooks || typeof notebooks.PageDrawn !== 'function') {
      throw new ContractViolation('InkPageDrawer requires the bound notebooks')
    }
    this.#notebooks = notebooks
    this.#renderer = options.renderer || new InkRenderer()
    this.#rasteriser = options.rasteriser || new ImageClipboard()
    this.#unhear = events.on(AppEvent.NotebookDrawPage, (request) => { this.draw(request) })
  }

  /** Draws no page the app asks for from now on; a drawing already under way is still answered. */
  stop() {
    this.#unhear()
  }

  /**
   * Draws the page `request` carries and answers it; a request with no id has
   * nowhere to be answered and is dropped.
   * @param {import('../generated/bindings/sieve/sieve/notebook/models.js').PageDrawRequest} request
   * @returns {Promise<void>} settles once the answer is sent; never rejects
   */
  draw(request) {
    const id = request?.request || ''
    if (!id) return Promise.resolve()
    return Promise.resolve()
      .then(() => {
        const { svg, width, height } = this.imageOf(request.page, request.bounds)
        return this.#rasteriser.svgToPng(svg, width, height)
      })
      .then((png) => png.arrayBuffer())
      .then(
        (bytes) => this.#answer(id, { png: InkPageDrawer.#base64(new Uint8Array(bytes)) }),
        (err) => this.#answer(id, { error: String((err && err.message) || err) }),
      )
  }

  /**
   * A page's image as an SVG document and the pixel size to rasterise it at. A
   * fixed page is the whole sheet, INK_RULES.grid pixels wide. An unbounded page
   * is the frame inkFrame gives it at INK_RULES.grid pixels to a page width,
   * scaled down until its longer side is at most INK_PAGE_IMAGE.maxSide.
   * @param {InkPage} page
   * @param {string} bounds 'fixed' or 'unbounded'
   * @returns {{svg: string, width: number, height: number}}
   */
  imageOf(page, bounds) {
    const g = INK_RULES.grid
    if (bounds !== 'unbounded') {
      const svg = this.#renderer.renderPage(page)
      return { svg, width: g, height: Math.round(g / page.note.pageAspect) }
    }
    const frame = this.inkFrame(page)
    const w = (frame.x1 - frame.x0) * g
    const h = (frame.y1 - frame.y0) * g
    const scale = Math.min(1, INK_PAGE_IMAGE.maxSide / Math.max(w, h))
    return {
      svg: this.#renderer.renderPage(page, frame),
      width: Math.max(1, Math.round(w * scale)),
      height: Math.max(1, Math.round(h * scale)),
    }
  }

  /**
   * The rectangle of the plane holding every point of every stroke, with
   * INK_PAGE_IMAGE.margin round it; a sheet at the origin for a page with no ink.
   * @param {InkPage} page
   * @returns {InkWindow}
   */
  inkFrame(page) {
    let [x0, y0, x1, y1] = [Infinity, Infinity, -Infinity, -Infinity]
    for (const stroke of page.strokes) {
      for (const p of stroke.points) {
        x0 = Math.min(x0, p.x); y0 = Math.min(y0, p.y)
        x1 = Math.max(x1, p.x); y1 = Math.max(y1, p.y)
      }
    }
    if (!(x1 >= x0)) return Object.freeze({ x0: 0, y0: 0, x1: 1, y1: 1 / page.note.pageAspect })
    const m = INK_PAGE_IMAGE.margin
    return Object.freeze({ x0: x0 - m, y0: y0 - m, x1: x1 + m, y1: y1 + m })
  }

  /**
   * @param {string} request @param {{png?: string, error?: string}} drawing
   * @returns {Promise<void>}
   */
  #answer(request, drawing) {
    return this.#notebooks.PageDrawn(request, drawing)
      .catch((err) => console.warn('[ink] page drawn', request, err))
  }

  /** @param {Uint8Array} bytes @returns {string} */
  static #base64(bytes) {
    let binary = ''
    for (let i = 0; i < bytes.length; i += 0x8000) {
      binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
    }
    return btoa(binary)
  }
}
