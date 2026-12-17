// @ts-check
// One page of a Digital Note drawn on a white sheet in a scrolling surround: the
// renderer's SVG, the committed strokes arriving into it and the stroke under the
// pen drawn live. It asks its source for the page it is told to show and holds
// the stroke events for it that arrive meanwhile; it chooses no page and draws no
// chrome.
//
// The SVG is built once per page shown and is then only added to and trimmed.
// A committed pen stroke is a node of its own in the `pen` layer, appended and
// taken out. A tone band is ONE path however many pencil strokes are in it,
// because a renderer pays for every node a pattern fills: the sheet holds each
// pencil stroke's path data per band and rewrites the path of the bands a
// stroke added or removed touches. A live stroke is drawn in the `live` layer:
// a pen stroke's one path swapped, a pencil stroke's settled chunks kept in one
// path per band and only its growing tail swapped. Only showing a page —
// another one, a change to its own entry in the note, a restarted log — draws
// the SVG again.
//
// A sheet whose policy does not follow the tablet asks for a fixed page naming
// its renderer, and may be answered with the drawing that renderer kept of the
// page instead of the page: that SVG goes on the sheet as it is once it is found
// to hold nothing but what the renderer writes. Each band's kept path is then a
// fixed base that later strokes follow, and its pencil strokes have no data of
// their own, so removing one asks for the page in full. A page drawn in full is
// handed back as its drawing.
//
// An unbounded page is drawn through a PlaneWindow. Moving it rewrites the SVG's
// viewBox, size and background and redraws the `ruling` group alone; every stroke
// node stays where it is. Whether the window and the surround's scroll move on
// their own, and whether the window takes the surround's shape or the page's, is
// the sheet's SheetPolicy. A window that is fitting (PlaneWindow) frames the ink
// again when a stroke is committed or removed, when a stroke under the pen ends
// or is taken away, and, while the pen is outside it, at each frame, so the pen
// stays in view; a live point inside it moves nothing.
//
// A sheet may draw an image in place of a page (showImage): a photograph of a
// page, sized, stepped through LEVELS and capped as a fixed page is, at the
// image's own aspect. It asks its source for nothing.

import { InkRenderer, INK_LAYERS, INK_RULES } from './ink-renderer.js'
import { PageHeading } from './page-heading.js'
import { InkChange } from '../generated/bindings/sieve/sieve/notebook/models.js'
import { InkNoteSyncing } from '../contract/ink-container-provider.js'
import { rendererStyles } from './renderer-style-registry.js'
import { ImageClipboard } from './copy-image.js'
import { SyncingPanel } from './syncing-panel.js'
import { PlaneWindow, WindowEdge } from './plane-window.js'

/** @typedef {import('../contract/ink-container-provider.js').InkPageSource} InkPageSource */
/** @typedef {import('../contract/ink-container-provider.js').InkFeedEvent} InkFeedEvent */
/** @typedef {import('../contract/ink-container-provider.js').InkLiveRecord} InkLiveRecord */
/** @typedef {import('../contract/ink-container-provider.js').InkPage} InkPage */
/** @typedef {import('../contract/ink-container-provider.js').InkPageStroke} InkPageStroke */
/** @typedef {import('./ink-renderer.js').InkWindow} InkWindow */

/**
 * A page as the note's header lists it.
 * @typedef {Readonly<{id: string, template?: any, bounds?: string, name?: string}>} PageEntry
 */

/**
 * What a sheet tells the surface showing it: that what it draws changed, which
 * is what the surface measures and labels, each page answer it has drawn, and
 * that a whiteboard's zoomPercent changed.
 * @typedef {object} InkSheetHost
 * @property {() => void} onSheetChanged
 * @property {() => void} [onZoomChanged]
 * @property {(answer: import('../contract/ink-container-provider.js').InkPageAnswer) => void} [onAnswered]
 */

/**
 * Whether the view of a sheet moves on its own, and its shape. One that follows
 * the tablet puts a whiteboard's window on the tablet's whenever the tablet says
 * where it is, shows the sheet at the origin until it has, and scrolls the
 * surround to the stroke under the pen; one that marks edges shows, at the edge
 * of a whiteboard's window, where ink has landed out of view; one that fills the
 * surround gives a whiteboard's window the surround's shape rather than the
 * page's, and opens it framing all the ink.
 * @typedef {Readonly<{followsTablet: boolean, marksEdges: boolean, fillsSurround: boolean}>} SheetPolicy
 */

/**
 * How a fixed page is sized: one of InkSheet.Scale, or a percentage.
 * @typedef {string|number} SheetScale
 */

/**
 * Where a whiteboard's window is: its top-left, in page units, its zoom, and
 * whether it frames all the ink and follows it. A fitting placement is framed
 * round the ink as it is when the window opens there.
 * @typedef {Readonly<{x0: number, y0: number, zoom: number, fitting?: boolean}>} WindowPlacement
 */

/**
 * A stroke under the pen: what its begin said, the points so far, and what is
 * drawn for it — a pen stroke's path, or a pencil stroke's group, which holds one
 * path per band of `bands`, drawing the `settled` chunks so far, and then its `tail`.
 * @typedef {object} LiveStroke
 * @property {'pen'|'pencil'} tool
 * @property {1|2|3} widthClass
 * @property {{x: number, y: number, pressure: number, tMillis: number}[]} points
 * @property {boolean} ended
 * @property {Element|null} el
 * @property {number} settled
 * @property {Map<number, {el: Element, d: string}>} bands
 * @property {Element|null} tail
 * @property {ReturnType<typeof setTimeout>|null} linger
 */

/** How long an ended live stroke stays drawn when no committed stroke claims it. */
const LIVE_LINGER_MS = 3000

/** For this long after the reader scrolls the surround, the live stroke is not scrolled into view. */
const READER_SCROLL_MS = 800

/** A scroll event this soon after the sheet scrolled the surround is the sheet's own. */
const OWN_SCROLL_MS = 120

/** How far inside the surround's edge the live stroke is brought, in CSS pixels. */
const REVEAL_MARGIN_PX = 48

/** A window more template spacings across than this is drawn without its template's marks. */
const MAX_RULING_SPACINGS = 60

/** The key, in a band's stroke data, of the path a kept drawing brought for the band. */
const KEPT_BASE = ''

/** The elements a kept drawing may hold, and the attributes they may carry. */
const KEPT_ELEMENTS = Object.freeze(new Set(['svg', 'defs', 'pattern', 'rect', 'g', 'path', 'text']))
const KEPT_ATTRIBUTES = Object.freeze(new Set([
  'xmlns', 'width', 'height', 'viewbox', 'x', 'y', 'fill', 'd', 'id', 'patternunits', 'stroke', 'stroke-opacity', 'stroke-width', 'stroke-linecap',
  'font-size', 'font-family',
  'data-ink', 'data-stroke', 'data-ink-template', 'data-ink-key', 'data-ink-renderer', 'data-ink-strokes', 'data-ink-newest',
]))
/** What a `fill` or `stroke` of a kept drawing may be: a colour, or one of the tone patterns. */
const KEPT_PAINT = /^(#[0-9a-f]{3,8}|url\(#ink-b\d\))$/i

export class InkSheet {
  /** The policies a sheet is built with. */
  static Policy = Object.freeze({
    /** @type {SheetPolicy} the reader's: nothing moves but by the reader */
    READER: Object.freeze({ followsTablet: false, marksEdges: true, fillsSurround: true }),
    /** @type {SheetPolicy} the mirror's: the view is the tablet's */
    MIRROR: Object.freeze({ followsTablet: true, marksEdges: false, fillsSurround: false }),
  })

  /**
   * The fits a fixed page's sheet can be sized by: whole within the surround, or
   * to the surround's width. Each follows the surround's size as it changes. A
   * sheet's scale is one of these or a percentage, at which one grid unit is that
   * percentage of a CSS pixel.
   */
  static Scale = Object.freeze({ PAGE: 'page', FIT: 'fit' })

  /** The percentages a fixed page steps through, smallest first. */
  static LEVELS = Object.freeze([25, 50, 75, 100, 150, 200])

  static styles = /* css */ `
  .ink-page__surround {
    flex: 1 1 auto;
    min-height: 0;
    overflow: auto;
    padding: 24px;
  }

  .ink-page__sheet {
    margin: 0 auto;
    width: fit-content;
    box-shadow: 0 0 0 1px var(--theme-border2), 0 2px 10px color-mix(in srgb, var(--theme-text) 18%, transparent);
  }

  .ink-page__surround[data-scale="fit"] .ink-page__sheet { width: auto; max-width: 100%; }

  .ink-page__surround .ink-page__sheet[data-notice] { width: auto; box-shadow: none; }

  .ink-page__surround[data-scale="page"],
  .ink-page__surround[data-bounds="unbounded"] { container-type: size; min-height: 240px; }

  .ink-page__surround[data-scale="page"] .ink-page__sheet {
    width: min(100cqw, calc(100cqh * var(--ink-aspect, 1)));
  }

  .ink-page__surround[data-bounds="unbounded"] { overflow: hidden; }

  .ink-page__surround[data-bounds="unbounded"] .ink-page__sheet {
    position: relative;
    width: min(100cqw, calc(100cqh * var(--ink-aspect, 1)));
    max-width: none;
    user-select: none;
  }

  .ink-page__sheet > svg,
  .ink-page__sheet > img { display: block; height: auto; }

  .ink-page__sheet > svg [data-ink="ruling"] text { font-family: var(--theme-uiFont); }

  .ink-page__edge {
    position: absolute;
    width: 0;
    height: 0;
    border: 8px solid transparent;
    pointer-events: none;
  }

  .ink-page__edge[data-ink-edge="left"] { left: 4px; top: 50%; translate: 0 -50%; border-left-width: 0; border-right-color: var(--theme-accentPrimary); }
  .ink-page__edge[data-ink-edge="right"] { right: 4px; top: 50%; translate: 0 -50%; border-right-width: 0; border-left-color: var(--theme-accentPrimary); }
  .ink-page__edge[data-ink-edge="top"] { top: 4px; left: 50%; translate: -50% 0; border-top-width: 0; border-bottom-color: var(--theme-accentPrimary); }
  .ink-page__edge[data-ink-edge="bottom"] { bottom: 4px; left: 50%; translate: -50% 0; border-bottom-width: 0; border-top-color: var(--theme-accentPrimary); }

  .ink-page__empty {
    margin: 48px auto;
    color: var(--theme-muted);
    text-align: center;
  }
`

  /** @type {InkPageSource} */ #provider
  /** @type {InkSheetHost} */ #host
  /** @type {SheetPolicy} */ #policy
  /** @type {InkRenderer} */ #renderer = new InkRenderer()
  /** @type {ImageClipboard} */ #clipboard = new ImageClipboard()

  /** @type {boolean} between attach and detach */ #attached = false
  /** @type {HTMLElement} */ #surround
  /** @type {HTMLElement} */ #sheet
  /** @type {HTMLElement} the edge marks laid over a whiteboard's sheet */ #edges
  /** @type {Map<string, HTMLElement>} each edge mark, by WindowEdge */ #edgeMarks = new Map()

  /** @type {ReadonlyArray<PageEntry>} */ #pages = []
  /** @type {any} the note header's attrs: pageAspect, template */ #note = {}
  /** @type {SheetScale} how a fixed page is sized */ #scale

  /** @type {string|null} the page shown, null when none is */ #shown = null
  /** @type {number} the seq of the log the shown page reflects */ #seq = 0
  /** @type {number} the load the shown page waits on; 0 when it is drawn */ #loading = 0
  /** @type {number} the last load asked for, so an answer to an older one is dropped */ #loads = 0
  /** @type {InkFeedEvent[]} stroke events for the shown page heard while it loads */ #held = []
  /** @type {string|null} the page the SVG on the sheet draws */ #drawn = null
  /** @type {SVGSVGElement|null} the SVG on the sheet */ #svg = null
  /** @type {HTMLImageElement|null} the image on the sheet in place of a page (showImage) */ #photo = null
  /** @type {number} the photo's width over its height; 0 until it has loaded */ #photoAspect = 0
  /** @type {Element|null} the SVG's white background */ #background = null
  /** @type {any} the template the drawn page is ruled with, as its answer gave it */ #template = null
  /** @type {PageHeading|null} what the drawn page is headed with, as its answer gave it */ #heading = null
  /** @type {PlaneWindow|null} the window an unbounded page is drawn through; null for a fixed page */ #plane = null
  /** @type {number} the surround's width over its height; 0 while it is not measured */ #surroundShape = 0
  /** @type {ResizeObserver|null} measures the surround while attached, when the window fills it */ #resizing = null
  /** @type {{page: string, at: WindowPlacement}|null} where the window opens when that page is next drawn */ #placeNext = null
  /** @type {Set<string>} the committed strokes on the shown page the sheet knows by id, drawn or not */ #strokeIds = new Set()
  /** @type {number} the strokes of a kept drawing that have no node, so are not known by id */ #keptUnknown = 0
  /** @type {number} the latest startMillis among the strokes of the page as it was answered; -1 with none */ #newestStart = -1
  /** @type {number} the zoomPercent the host was last told of */ #toldZoom = 0
  /** @type {boolean} whether the drawn SVG lags the plane window */ #windowStale = false
  /** @type {Set<string>} strokes the feed added outside the window, not yet in it */ #offWindow = new Set()
  /** @type {Map<string, Element>|null} the drawn SVG's layers by name; null while none is drawn for the shown page */ #layers = null
  /** @type {Map<string, Element[]>} the node of each committed pen stroke, by stroke id */ #strokes = new Map()
  /** @type {Map<string, string>[]} per tone band, the path data of each committed stroke in it, by stroke id, in commit order */ #bands = []
  /** @type {Set<number>} the tone bands whose path lags #bands */ #staleBands = new Set()

  /** @type {string|null} the page the tablet shows as written; null when none */ #livePage = null
  /** @type {Map<number, LiveStroke>} the strokes under the pen, in the order they began */ #live = new Map()
  /** @type {Set<number>} live strokes whose path is out of date */ #stale = new Set()
  /** @type {number} the pending animation frame; 0 when none */ #frame = 0

  /** @type {number} Date.now() of the reader's last scroll of the surround */ #readerScrollAt = -Infinity
  /** @type {number} Date.now() of the sheet's last scroll of the surround */ #ownScrollAt = -Infinity

  /**
   * @param {InkPageSource} provider what pages are asked of
   * @param {InkSheetHost} host
   * @param {SheetPolicy} policy
   * @param {SheetScale} scale how a fixed page is sized at first
   */
  constructor(provider, host, policy, scale) {
    this.#provider = provider
    this.#host = host
    this.#policy = policy
    this.#scale = scale
    rendererStyles.register(InkSheet)
    this.#surround = this.#el('div', 'ink-page__surround')
    this.#sheet = this.#el('div', 'ink-page__sheet')
    this.#surround.appendChild(this.#sheet)
    this.#edges = this.#el('div', 'ink-page__edges')
    for (const edge of Object.values(WindowEdge)) {
      const mark = this.#el('span', 'ink-page__edge')
      mark.dataset.inkEdge = edge
      mark.hidden = true
      this.#edgeMarks.set(edge, mark)
      this.#edges.appendChild(mark)
    }
    this.#applyScale()
  }

  /** @returns {HTMLElement} the surround, which holds the sheet */
  get element() { return this.#surround }

  /** @returns {HTMLElement} the sheet itself */
  get sheetElement() { return this.#sheet }

  /** @returns {string|null} the page shown */
  get shown() { return this.#shown }

  /** @returns {string|null} the page the SVG on the sheet draws */
  get drawn() { return this.#drawn }

  /** @returns {boolean} whether the shown page waits on its answer */
  get loading() { return this.#loading !== 0 }

  /** @returns {number} the committed strokes on the shown page, a stroke that draws nothing
   *  included; 0 while none is drawn */
  get strokeCount() { return this.#layers ? this.#strokeIds.size + this.#keptUnknown : 0 }

  /** @returns {number} the latest startMillis among the strokes of the page as it was last answered; -1 with none */
  get newestStart() { return this.#newestStart }

  /** @returns {ReadonlyArray<PageEntry>} the note's pages */
  get pages() { return this.#pages }

  /** @returns {boolean} whether the page shown is drawn through a window */
  get pannable() { return this.#plane !== null && this.#layers !== null }

  /** @returns {InkWindow|null} the part of the plane shown; null for a fixed page */
  get window() { return this.#plane ? this.#plane.window : null }

  /** @returns {WindowPlacement|null} where the window is; null for a fixed page */
  get placement() {
    const plane = this.#plane
    return plane ? Object.freeze({ x0: plane.window.x0, y0: plane.window.y0, zoom: plane.zoom, fitting: plane.fitting }) : null
  }

  /** @returns {boolean} whether a whiteboard's window frames all its ink and follows it */
  get fitting() { return !!this.#plane && this.#plane.fitting }

  /** @returns {SheetScale} */
  get scale() { return this.#scale }

  /** @param {SheetScale} scale */
  set scale(scale) {
    this.#scale = scale
    this.#applyScale()
  }

  /**
   * Sizes a fixed page at the next of LEVELS in `direction` from the size it is
   * shown at, a fit's included, keeping the point under (`clientX`, `clientY`)
   * where it is as far as the surround's scroll allows. At either end, or on a
   * whiteboard, nothing changes.
   * @param {number} direction above 0 for larger
   * @param {number} clientX @param {number} clientY
   * @returns {boolean} whether the scale changed
   */
  stepScale(direction, clientX, clientY) {
    const svg = this.#figure
    if (this.#plane || !svg || !direction) return false
    const now = this.#percent(svg)
    const levels = InkSheet.LEVELS
    const to = direction > 0 ? levels.find((l) => l > now + 0.5) : [...levels].reverse().find((l) => l < now - 0.5)
    if (to === undefined) return false
    const before = svg.getBoundingClientRect()
    this.scale = to
    const after = svg.getBoundingClientRect()
    if (before.width && before.height && after.width && after.height) {
      this.#surround.scrollLeft += after.left + (clientX - before.left) / before.width * after.width - clientX
      this.#surround.scrollTop += after.top + (clientY - before.top) / before.height * after.height - clientY
    }
    return true
  }

  /** @returns {SVGSVGElement|HTMLImageElement|null} what a fixed page is sized by: the SVG on the sheet,
   *  or the photo once it has loaded */
  get #figure() { return this.#svg || (this.#photoAspect ? this.#photo : null) }

  /** @param {SVGSVGElement|HTMLImageElement} figure @returns {number} its natural width in CSS pixels */
  #naturalWidth(figure) {
    return figure instanceof HTMLImageElement ? figure.naturalWidth : Number(figure.getAttribute('width'))
  }

  /** @param {SVGSVGElement|HTMLImageElement} svg @returns {number} the percentage the page is shown at; 100 while it is not laid out */
  #percent(svg) {
    if (typeof this.#scale === 'number') return this.#scale
    const natural = this.#naturalWidth(svg)
    const shown = this.laidOutWidth
    return natural > 0 && shown > 0 ? shown / natural * 100 : 100
  }

  /** @returns {string|null} the page the tablet shows as written */
  get livePage() { return this.#livePage }

  /**
   * The page the tablet shows as written, or none. A move to another page drops
   * the strokes under the pen and forgets where the tablet's window was.
   * @param {string|null} pageId
   */
  set livePage(pageId) {
    if (pageId !== this.#livePage) {
      this.#clearLive()
      if (this.#plane) this.#plane.forgetTablet()
    }
    this.#livePage = pageId
  }

  /** Starts hearing the surround's scroll and, when the window fills it, its size. */
  attach() {
    this.#attached = true
    this.#surround.addEventListener('scroll', this.#onScroll)
    if (this.#policy.fillsSurround && typeof ResizeObserver === 'function') {
      this.#resizing = new ResizeObserver((entries) => {
        const box = entries[entries.length - 1].contentRect
        if (box.width > 0 && box.height > 0) {
          this.#reshape(box.width / box.height)
          this.#tellZoom()
        }
      })
      this.#resizing.observe(this.#surround)
    }
  }

  /** Stops hearing the surround, and drops every pending frame, timer and load. */
  detach() {
    this.#attached = false
    this.#surround.removeEventListener('scroll', this.#onScroll)
    if (this.#resizing) this.#resizing.disconnect()
    this.#resizing = null
    this.#clearLive()
    if (this.#frame) cancelAnimationFrame(this.#frame)
    this.#frame = 0
    this.#loads++
    this.#layers = null
  }

  /**
   * The note's header as its block holds it: pageAspect, template and pages.
   * @param {any} note
   */
  setNote(note) {
    this.#note = note || {}
    this.#pages = Array.isArray(this.#note.pages) ? this.#note.pages.filter((/** @type {any} */ p) => p && p.id) : []
  }

  /** What the drawing of a page depends on in the header, as one comparable string.
   *  @param {string|null} pageId @returns {string} */
  drawnWith(pageId) {
    const entry = this.#pages[this.indexOf(pageId)]
    if (!entry) return ''
    return JSON.stringify([entry.template ?? null, entry.bounds ?? null, this.#note.template ?? null, this.#note.pageAspect ?? null,
      PageHeading.textOf(this.#note.properties, entry.name)])
  }

  /** @param {string|null} pageId @returns {number} -1 for a page the note does not list */
  indexOf(pageId) {
    return pageId === null ? -1 : this.#pages.findIndex((p) => p.id === pageId)
  }

  /** @param {string|null} pageId @returns {boolean} */
  isUnbounded(pageId) {
    const entry = this.#pages[this.indexOf(pageId)]
    return !!entry && entry.bounds === 'unbounded'
  }

  /**
   * Asks for a page and draws it when it comes. The SVG already shown stays until
   * then; stroke events for the page heard meanwhile are held and applied above
   * the seq the answer reflects. Null shows that there is no page, in `empty`'s words.
   * A whiteboard newly drawn opens at `at` when given one. While the note has no
   * published log the sheet shows a SyncingPanel instead, null or not.
   * @param {string|null} pageId
   * @param {string} empty what is said when pageId is null
   * @param {WindowPlacement|null} [at]
   */
  show(pageId, empty, at = null) {
    this.#placeNext = pageId !== null && at ? { page: pageId, at } : null
    if (pageId !== this.#shown) {
      this.#clearLive()
      this.#layers = null
    }
    this.#shown = pageId
    this.#seq = 0
    this.#held = []
    const load = ++this.#loads
    if (pageId === null) {
      this.#loading = 0
      this.#showEmpty(empty)
      this.#provider.noteSyncing().then((syncing) => {
        if (syncing && load === this.#loads && this.#attached) this.#showSyncing()
      })
      return
    }
    this.#loading = load
    this.#ask(pageId, load, this.#keeps(pageId))
  }

  /**
   * Draws the image at `src` on the sheet in place of any page, as a fixed page at the image's aspect.
   * It is shown (`shown`) at once and drawn (`drawn`, both being `src`) once it has loaded, when the
   * host is told; one that fails to load shows `empty`, and so does an empty `src`. The image already
   * shown is not drawn again.
   * @param {string} src @param {string} empty
   */
  showImage(src, empty) {
    if (src && src === this.#shown && this.#photo) return
    this.#clearLive()
    this.#placeNext = null
    this.#shown = src || null
    this.#held = []
    this.#loading = 0
    const load = ++this.#loads
    if (!src) {
      this.#showEmpty(empty)
      return
    }
    this.#clear()
    const photo = /** @type {HTMLImageElement} */ (this.#el('img', 'ink-page__photo'))
    photo.alt = ''
    photo.draggable = false
    this.#photo = photo
    this.#loading = load
    photo.addEventListener('load', () => {
      if (load !== this.#loads || this.#photo !== photo) return
      this.#loading = 0
      this.#photoAspect = photo.naturalWidth > 0 && photo.naturalHeight > 0 ? photo.naturalWidth / photo.naturalHeight : 1
      this.#surround.scrollTo(0, 0)
      this.#drawn = src
      this.#applyScale()
      this.#host.onSheetChanged()
    })
    photo.addEventListener('error', () => {
      if (load !== this.#loads || this.#photo !== photo) return
      this.#loading = 0
      this.#showEmpty(empty)
    })
    delete this.#sheet.dataset.notice
    this.#sheet.replaceChildren(photo)
    photo.src = src
  }

  /** @param {string} pageId @returns {boolean} whether the page's drawing is kept: a fixed page, read rather than mirrored */
  #keeps(pageId) {
    return !this.#policy.followsTablet && !this.isUnbounded(pageId)
  }

  /**
   * Asks for the page load `load` waits on and draws the answer: the page, or its
   * kept drawing when `kept` allows one. A kept drawing that cannot go on the
   * sheet is asked for again as the page.
   * @param {string} pageId @param {number} load @param {boolean} kept
   */
  #ask(pageId, load, kept) {
    this.#provider.loadPage(pageId, kept ? InkRenderer.VERSION : undefined).then((answer) => {
      if (load !== this.#loads || !this.#attached) return
      if (answer.page) this.#draw(answer.page)
      else if (!answer.drawing || !this.#drawKept(answer.drawing)) return this.#ask(pageId, load, false)
      this.#seq = answer.seq
      this.#loading = 0
      if (answer.page && answer.key && this.#keeps(pageId)) this.#provider.keepDrawing(pageId, answer.key, this.#drawing(answer.key))
      if (this.#host.onAnswered) this.#host.onAnswered(answer)
      const held = this.#held
      this.#held = []
      for (const event of held) this.takeStroke(event)
    }, (err) => {
      if (load !== this.#loads || !this.#attached) return
      this.#loading = 0
      if (err instanceof InkNoteSyncing) {
        this.#showSyncing()
        return
      }
      console.warn('[ink] the page could not be loaded', pageId, err)
      this.#showEmpty('This page could not be loaded.')
    })
  }

  /** Asks for the shown page again, in full, holding the stroke events heard meanwhile. */
  #reload() {
    const load = ++this.#loads
    this.#loading = load
    this.#held = []
    this.#ask(/** @type {string} */ (this.#shown), load, false)
  }

  /**
   * A stroke event of the feed: applied to the shown page, or held while it
   * loads. Reports whether it was for the shown page.
   * @param {InkFeedEvent} event a stroke-added or stroke-removed
   * @returns {boolean}
   */
  takeStroke(event) {
    if (/** @type {any} */ (event).pageId !== this.#shown) return false
    if (this.#loading) this.#held.push(event)
    else this.#applyStroke(event)
    return true
  }

  /**
   * Live records, drawn while the shown page is the live page. A whiteboard
   * records where the tablet's window is, and moves onto it when the policy
   * follows the tablet.
   * @param {ReadonlyArray<InkLiveRecord>} records
   */
  takeLive(records) {
    if (this.#livePage === null || this.#livePage !== this.#shown) return
    let refit = false
    for (const r of records) {
      switch (r.record) {
        case 'view':
          if (this.#plane) {
            this.#plane.setView(r.x, r.y)
            this.#followTablet()
          }
          break
        case 'begin':
          if (this.#plane && !this.#plane.viewHeard) {
            this.#plane.setOrigin(r.x, r.y)
            this.#followTablet()
          }
          this.#dropLive(r.stroke)
          this.#live.set(r.stroke, {
            tool: r.tool === 'pencil' ? 'pencil' : 'pen',
            widthClass: /** @type {1|2|3} */ ([1, 2, 3].includes(r.widthClass) ? r.widthClass : 2),
            points: [], ended: false, el: null, settled: 0, bands: new Map(), tail: null, linger: null,
          })
          break
        case 'point': {
          const stroke = this.#live.get(r.stroke)
          if (!stroke || stroke.ended) break
          stroke.points.push({ x: r.x, y: r.y, pressure: r.pressure, tMillis: r.tMillis })
          this.#stale.add(r.stroke)
          break
        }
        case 'end': {
          const stroke = this.#live.get(r.stroke)
          if (!stroke || stroke.ended) break
          stroke.ended = true
          stroke.linger = setTimeout(() => {
            this.#dropLive(r.stroke)
            this.#followInk()
          }, LIVE_LINGER_MS)
          refit = true
          break
        }
        case 'remove':
          this.#dropLive(r.stroke)
          refit = true
          break
      }
    }
    if (refit) this.#followInk()
    this.#schedule()
  }

  /** The note's log restarted: the strokes under the pen go and the shown page
   *  is asked for again. @param {string} empty what is said when no page is shown */
  restart(empty) {
    this.#clearLive()
    this.show(this.#shown, empty)
  }

  /**
   * Moves a whiteboard's window, which is redrawn at the next frame.
   * @param {(plane: PlaneWindow) => void} move
   * @returns {boolean} false when the page shown is not a whiteboard
   */
  moveWindow(move) {
    if (!this.pannable) return false
    const plane = /** @type {PlaneWindow} */ (this.#plane)
    const fitting = plane.fitting
    move(plane)
    this.#windowMoved()
    if (plane.fitting !== fitting) this.#host.onSheetChanged()
    return true
  }

  /** @returns {number} the SVG's laid-out width in CSS pixels; 0 while it is not laid out */
  get laidOutWidth() { const figure = this.#figure; return figure ? figure.getBoundingClientRect().width : 0 }

  /** @param {number} x @param {number} y client pixels @returns {{x: number, y: number}|null} page units */
  planeAt(x, y) {
    const w = this.#shownWindow()
    const r = this.#svg ? this.#svg.getBoundingClientRect() : null
    if (!w || !r || !r.width || !r.height) return null
    return { x: w.x0 + (x - r.left) / r.width * (w.x1 - w.x0), y: w.y0 + (y - r.top) / r.height * (w.y1 - w.y0) }
  }

  /** @returns {number} page units per CSS pixel on the sheet; 0 while it is not laid out */
  unitsPerPixel() {
    const w = this.#shownWindow()
    const width = this.laidOutWidth
    return w && width ? (w.x1 - w.x0) / width : 0
  }

  /** @returns {number} the percentage a whiteboard is drawn at, 100 being one grid unit to a CSS
   *  pixel; 0 for a fixed page and while it is not laid out */
  get zoomPercent() {
    const units = this.#plane ? this.unitsPerPixel() : 0
    return units ? Math.round(100 / (units * INK_RULES.grid)) : 0
  }

  /** @returns {number} the percentage the page is drawn at, rounded: a whiteboard's zoomPercent, a fixed
   *  page's level, or at a fit its laid-out width over its natural width (100 while it is not laid
   *  out); 0 while no page is drawn */
  get percent() {
    if (this.#plane) return this.zoomPercent
    const figure = this.#figure
    return figure ? Math.round(this.#percent(figure)) : 0
  }

  #tellZoom() {
    const zoom = this.zoomPercent
    if (!zoom || zoom === this.#toldZoom) return
    this.#toldZoom = zoom
    if (this.#host.onZoomChanged) this.#host.onZoomChanged()
  }

  /** @returns {boolean} whether the drawn page shows a template it cannot draw */
  get unknownTemplate() {
    return !!this.#svg && !!this.#svg.querySelector('g[data-ink="ruling"][data-ink-template="unknown"]')
  }

  /**
   * The page as the sheet draws it, as a self-contained SVG document to make an
   * image of: the white sheet, the ruling and the committed ink — of the whole
   * page for a fixed page, of the window for a whiteboard — without the stroke
   * under the pen or the sheet's own styling, sized INK_RULES.grid pixels across.
   * Null while the page shown is not drawn.
   * @returns {{svg: string, width: number, height: number}|null}
   */
  pageImage() {
    const drawing = this.pageDrawing()
    return drawing ? { svg: new XMLSerializer().serializeToString(drawing.element), width: drawing.width, height: drawing.height } : null
  }

  /**
   * The page as pageImage draws it, as an SVG element of its own, apart from the
   * sheet. Null while the page shown is not drawn.
   * @returns {{element: SVGSVGElement, width: number, height: number}|null}
   */
  pageDrawing() {
    if (!this.#svg || !this.#layers || this.#drawn !== this.#shown) return null
    if (this.#windowStale) {
      this.#windowStale = false
      this.#applyWindow()
    }
    const copy = this.#still()
    const [, , w, h] = String(copy.getAttribute('viewBox')).trim().split(/\s+/).map(Number)
    if (!(w > 0 && h > 0)) return null
    const width = INK_RULES.grid
    const height = Math.max(1, Math.round(width * h / w))
    copy.setAttribute('width', String(width))
    copy.setAttribute('height', String(height))
    return { element: copy, width, height }
  }

  /** @returns {SVGSVGElement} a copy of the SVG on the sheet without the stroke under the pen or the sheet's styling */
  #still() {
    const copy = /** @type {SVGSVGElement} */ (/** @type {SVGSVGElement} */ (this.#svg).cloneNode(true))
    copy.removeAttribute('style')
    copy.querySelector('g[data-ink="live"]')?.replaceChildren()
    return copy
  }

  /**
   * The fixed page on the sheet as the drawing kept of it at `key`: the SVG as
   * drawn, its root saying what it was made at and what it draws.
   * @param {string} key @returns {string}
   */
  #drawing(key) {
    const copy = this.#still()
    copy.setAttribute('data-ink-key', key)
    copy.setAttribute('data-ink-renderer', InkRenderer.VERSION)
    copy.setAttribute('data-ink-strokes', String(this.strokeCount))
    copy.setAttribute('data-ink-newest', String(this.#newestStart))
    return new XMLSerializer().serializeToString(copy)
  }

  /**
   * Puts the page as pageImage draws it on the clipboard as a PNG.
   * @returns {Promise<boolean>} false when no page is drawn; rejects when the
   *   clipboard does not take the image
   */
  copyPage() {
    const image = this.pageImage()
    if (!image) return Promise.resolve(false)
    return this.#clipboard.copySvg(image.svg, image.width, image.height).then(() => true)
  }

  /** @param {string} text */
  #showEmpty(text) {
    this.#clear()
    const empty = this.#el('p', 'ink-page__empty')
    empty.textContent = text
    this.#sheet.dataset.notice = ''
    this.#sheet.replaceChildren(empty)
    this.#applyScale()
    this.#host.onSheetChanged()
  }

  /** Shows, in place of any page, that the note is syncing from the tablet. */
  #showSyncing() {
    this.#clear()
    this.#sheet.dataset.notice = ''
    this.#sheet.replaceChildren(new SyncingPanel().element)
    this.#applyScale()
    this.#host.onSheetChanged()
  }

  /** Forgets every page drawn. */
  #clear() {
    this.#layers = null
    this.#drawn = null
    this.#svg = null
    this.#photo = null
    this.#photoAspect = 0
    this.#background = null
    this.#plane = null
    this.#strokes = new Map()
    this.#bands = []
    this.#staleBands.clear()
  }

  /**
   * Draws the page. A whiteboard drawn again keeps the window it had; one newly
   * shown opens where it was asked to, or else, when the policy follows the
   * tablet, on the tablet's window, or the sheet at the origin until the tablet
   * has said where it is, and otherwise framed round all its ink.
   * @param {Readonly<InkPage>} page
   */
  #draw(page) {
    const placeNext = this.#placeNext
    this.#placeNext = null
    if (this.isUnbounded(this.#shown)) {
      const aspect = page.note.pageAspect
      const same = this.#plane !== null && this.#drawn === this.#shown && this.#plane.aspect === aspect
      if (!same) {
        this.#plane = new PlaneWindow(aspect)
        if (this.#policy.fillsSurround && this.#surroundShape) this.#plane.shape = this.#surroundShape
      }
      const plane = /** @type {PlaneWindow} */ (this.#plane)
      plane.setStrokes(page.strokes)
      const at = !same && placeNext && placeNext.page === this.#shown ? placeNext.at : null
      if (at && at.fitting) plane.fitAll()
      else if (at) plane.place(at.x0, at.y0, at.zoom)
      else if (!same && this.#policy.followsTablet) plane.place(0, 0, 1)
      else if (!same) plane.fitAll()
      else plane.follow(this.#liveBox())
      if (this.#policy.followsTablet) plane.showTablet()
    } else {
      this.#plane = null
    }
    this.#strokeIds = new Set(page.strokes.map((stroke) => stroke.id))
    this.#keptUnknown = 0
    this.#newestStart = page.strokes.reduce((newest, stroke) => Math.max(newest, Number(stroke.startMillis) || 0), -1)
    this.#template = page.note.template ?? null
    this.#heading = PageHeading.of(/** @type {any} */ (page))
    this.#offWindow = new Set()
    this.#windowStale = false
    const window = this.#plane ? this.#plane.window : undefined
    const note = window ? { ...page.note, template: this.#rulingTemplate(window) } : page.note
    const svg = /** @type {SVGSVGElement} */ (this.#parse(this.#renderer.renderPage(/** @type {any} */ ({ note, strokes: [] }), window, this.#heading))[0])
    this.#svg = svg
    this.#background = [...svg.children].find((el) => el.tagName.toLowerCase() === 'rect') ?? null
    this.#layers = new Map(INK_LAYERS.map((name) => [name, /** @type {Element} */ (svg.querySelector(`g[data-ink="${name}"]`))]))
    this.#strokes = new Map()
    this.#bands = INK_RULES.tone.keep.map(() => new Map())
    this.#staleBands.clear()
    this.#append('pen', page.strokes.map((stroke) => this.#hold(stroke)).join(''))
    this.#paintBands()
    delete this.#sheet.dataset.notice
    if (this.#plane && this.#policy.marksEdges) this.#sheet.replaceChildren(svg, this.#edges)
    else this.#sheet.replaceChildren(svg)
    this.#drew()
  }

  /** The SVG now on the sheet is the shown page's: the sheet is sized and the strokes under the pen drawn into it. */
  #drew() {
    this.#markEdges()
    if (this.#drawn !== this.#shown) this.#surround.scrollTo(0, 0)
    this.#drawn = this.#shown
    this.#applyScale()
    for (const n of this.#live.keys()) this.#stale.add(n)
    for (const stroke of this.#live.values()) Object.assign(stroke, { el: null, settled: 0, bands: new Map(), tail: null })
    this.#schedule()
    this.#host.onSheetChanged()
  }

  /**
   * Puts the kept drawing of the shown fixed page on the sheet as it is. Refused,
   * and nothing changed, when it was made by another renderer, lacks a layer, or
   * holds anything but the elements, attributes and paints the renderer writes.
   * @param {string} drawing an SVG document
   * @returns {boolean} whether it was drawn
   */
  #drawKept(drawing) {
    const svg = /** @type {SVGSVGElement|undefined} */ (this.#parse(drawing)[0])
    if (!svg || svg.tagName.toLowerCase() !== 'svg' || svg.getAttribute('data-ink-renderer') !== InkRenderer.VERSION) return false
    for (const el of [svg, ...svg.querySelectorAll('*')]) {
      if (!KEPT_ELEMENTS.has(el.tagName.toLowerCase())) return false
      for (const attr of el.attributes) {
        if (!KEPT_ATTRIBUTES.has(attr.name.toLowerCase())) return false
        if ((attr.name === 'fill' || attr.name === 'stroke') && !KEPT_PAINT.test(attr.value)) return false
      }
    }
    const layers = new Map(INK_LAYERS.map((name) => [name, svg.querySelector(`g[data-ink="${name}"]`)]))
    if ([...layers.values()].some((group) => !group)) return false
    this.#placeNext = null
    this.#plane = null
    this.#template = null
    this.#heading = null
    this.#offWindow = new Set()
    this.#windowStale = false
    this.#svg = svg
    this.#background = [...svg.children].find((el) => el.tagName.toLowerCase() === 'rect') ?? null
    this.#layers = /** @type {Map<string, Element>} */ (layers)
    this.#strokes = new Map()
    this.#staleBands.clear()
    this.#bands = INK_RULES.tone.keep.map((_, i) => {
      const d = /** @type {Element} */ (layers.get(`b${i}`)).firstElementChild?.getAttribute('d')
      return new Map(d ? [[KEPT_BASE, d]] : [])
    })
    const [pen, live] = [/** @type {Element} */ (layers.get('pen')), /** @type {Element} */ (layers.get('live'))]
    for (const el of pen.children) this.#index(el)
    live.replaceChildren()
    this.#strokeIds = new Set(this.#strokes.keys())
    this.#keptUnknown = Math.max(0, (Number(svg.getAttribute('data-ink-strokes')) || 0) - this.#strokeIds.size)
    this.#newestStart = Number(svg.getAttribute('data-ink-newest') ?? -1)
    delete this.#sheet.dataset.notice
    this.#sheet.replaceChildren(svg)
    this.#drew()
    return true
  }

  /**
   * The template a window is ruled with: the page's own, or, once the window is
   * so wide that its marks would sit under a pixel or two apart, the same id with
   * no params, which draws no marks.
   * @param {InkWindow} window @returns {any}
   */
  #rulingTemplate(window) {
    const template = this.#template
    const spacing = Number(template?.params?.spacing)
    if (!template || !(spacing > 0) || (window.x1 - window.x0) / spacing <= MAX_RULING_SPACINGS) return template
    return Object.freeze({ id: template.id })
  }

  /** Brings the drawn SVG to the plane window: its box, its background and its
   *  ruling. Every stroke node stays as it is. */
  #applyWindow() {
    const svg = this.#svg
    const plane = this.#plane
    const ruling = this.#layers && this.#layers.get('ruling')
    if (!svg || !plane || !ruling) return
    const window = plane.window
    const box = this.#renderer.windowBox(window)
    svg.setAttribute('viewBox', `${box.x} ${box.y} ${box.width} ${box.height}`)
    svg.setAttribute('width', box.width)
    svg.setAttribute('height', box.height)
    if (this.#background) {
      for (const [name, value] of Object.entries(box)) this.#background.setAttribute(name, value)
    }
    const fresh = this.#fragment(this.#renderer.renderRuling(this.#rulingTemplate(window), window, this.#heading))[0]
    ruling.replaceChildren(...fresh.childNodes)
    this.#markEdges()
    this.#tellZoom()
  }

  /** Shows the mark on each edge of the window beyond which ink the feed added
   *  lies unseen, and forgets the ink the window now shows. */
  #markEdges() {
    /** @type {Set<string>} */
    const edges = new Set()
    const plane = this.#plane
    for (const id of [...this.#offWindow]) {
      const extent = plane ? plane.extentOf(id) : undefined
      if (!plane || !extent || plane.shows(extent)) this.#offWindow.delete(id)
      else edges.add(plane.edgeOf(extent))
    }
    for (const [edge, mark] of this.#edgeMarks) mark.hidden = !edges.has(edge)
  }

  /** @param {InkFeedEvent} event */
  #applyStroke(event) {
    const e = /** @type {any} */ (event)
    if (!this.#layers || e.seq <= this.#seq) return
    this.#seq = e.seq
    if (e.change === InkChange.InkStrokeRemoved) {
      if (this.#keptUnknown && !this.#strokeIds.has(e.strokeId)) {
        this.#reload()
        return
      }
      for (const el of this.#strokes.get(e.strokeId) || []) el.remove()
      this.#strokes.delete(e.strokeId)
      this.#bands.forEach((band, i) => { if (band.delete(e.strokeId)) this.#staleBands.add(i) })
      this.#paintBands()
      this.#strokeIds.delete(e.strokeId)
      if (this.#plane) {
        this.#plane.removeStroke(e.strokeId)
        this.#followInk()
        this.#markEdges()
      }
      this.#host.onSheetChanged()
      return
    }
    this.#strokeIds.add(e.stroke.id)
    this.#append('pen', this.#hold(e.stroke))
    this.#paintBands()
    if (this.#shown === this.#livePage) this.#claimLive(e.stroke)
    if (this.#plane) {
      this.#plane.addStroke(e.stroke)
      this.#followInk()
      const extent = this.#plane.extentOf(e.stroke.id)
      if (extent && !this.#plane.shows(extent)) this.#offWindow.add(e.stroke.id)
      this.#markEdges()
    }
    this.#host.onSheetChanged()
  }

  /**
   * Takes a committed stroke's tone-band path data into #bands, leaving those
   * bands stale.
   * @param {Readonly<InkPageStroke>} stroke
   * @returns {string} the markup of its node in the `pen` layer; '' when it has none
   */
  #hold(stroke) {
    const markup = this.#renderer.renderStroke(/** @type {any} */ (stroke))
    markup.bands.forEach((part, i) => {
      if (!part) return
      this.#bands[i].set(stroke.id, part)
      this.#staleBands.add(i)
    })
    return markup.pen
  }

  /** Rewrites the one path of every stale tone band from the strokes it holds. */
  #paintBands() {
    for (const i of this.#staleBands) {
      const group = /** @type {Element} */ (/** @type {Map<string, Element>} */ (this.#layers).get(`b${i}`))
      group.replaceChildren(...this.#fragment(this.#renderer.bandPath(this.#bands[i].values())))
    }
    this.#staleBands.clear()
  }

  /** @param {string} layer @param {string} markup */
  #append(layer, markup) {
    if (!markup) return
    const group = /** @type {Element} */ (/** @type {Map<string, Element>} */ (this.#layers).get(layer))
    for (const el of this.#fragment(markup)) {
      group.appendChild(el)
      this.#index(el)
    }
  }

  /** @param {Element} el */
  #index(el) {
    const id = el.getAttribute('data-stroke')
    if (!id) return
    const els = this.#strokes.get(id)
    if (els) els.push(el)
    else this.#strokes.set(id, [el])
  }

  /** When the policy follows the tablet, puts the window on the tablet's at the next frame. */
  #followTablet() {
    if (this.#policy.followsTablet && this.#plane && this.#plane.showTablet()) this.#windowMoved()
  }

  /**
   * A committed stroke on the live page takes the place of the oldest ended
   * live stroke drawn with the same tool and width class.
   * @param {Readonly<InkPageStroke>} committed
   */
  #claimLive(committed) {
    for (const [n, stroke] of this.#live) {
      if (stroke.ended && stroke.tool === committed.tool && stroke.widthClass === committed.widthClass) {
        this.#dropLive(n)
        return
      }
    }
  }

  #windowMoved() {
    this.#windowStale = true
    this.#schedule()
  }

  /** A fitting window frames the ink and the strokes under the pen again, when that moves it. */
  #followInk() {
    if (this.#plane && this.#plane.follow(this.#liveBox())) this.#windowMoved()
  }

  /** @returns {InkWindow|null} the extent of every stroke under the pen; null while there is none */
  #liveBox() {
    let [x0, y0, x1, y1] = [Infinity, Infinity, -Infinity, -Infinity]
    for (const stroke of this.#live.values()) {
      for (const p of stroke.points) {
        x0 = Math.min(x0, p.x); y0 = Math.min(y0, p.y)
        x1 = Math.max(x1, p.x); y1 = Math.max(y1, p.y)
      }
    }
    return x1 >= x0 ? { x0, y0, x1, y1 } : null
  }

  /** The surround took another shape: a window that fills it takes the same one.
   *  @param {number} shape width over height */
  #reshape(shape) {
    if (shape === this.#surroundShape) return
    this.#surroundShape = shape
    if (!this.#plane) return
    this.#plane.shape = shape
    this.#applyScale()
    this.#windowMoved()
  }

  #schedule() {
    if (this.#frame || !this.#attached || (this.#stale.size === 0 && !this.#windowStale)) return
    this.#frame = requestAnimationFrame(() => this.#onFrame())
  }

  /** One frame: a fitting window grown to hold the pen when it has left it, the window
   *  brought up to date, then every changed live stroke. */
  #onFrame() {
    this.#frame = 0
    const plane = this.#plane
    const live = plane && plane.fitting && this.#stale.size ? this.#liveBox() : null
    if (plane && live && !plane.holds(live) && plane.follow(live)) this.#windowStale = true
    if (this.#windowStale) {
      this.#windowStale = false
      this.#applyWindow()
    }
    this.#redrawLive()
  }

  /** Redraws the path of every live stroke that changed since the last frame. */
  #redrawLive() {
    const group = this.#layers && this.#layers.get('live')
    if (!group || this.#stale.size === 0) return
    for (const n of this.#stale) {
      const stroke = this.#live.get(n)
      if (!stroke) continue
      const drawn = { id: `live-${n}`, tool: stroke.tool, widthClass: stroke.widthClass, points: stroke.points }
      if (stroke.tool === 'pencil') {
        this.#redrawLivePencil(stroke, drawn, group)
        continue
      }
      const markup = this.#renderer.renderLiveStroke(drawn)
      const el = markup ? this.#fragment(markup)[0] : null
      if (stroke.el && el) stroke.el.replaceWith(el)
      else if (stroke.el) stroke.el.remove()
      else if (el) group.appendChild(el)
      stroke.el = el
    }
    this.#stale.clear()
    this.#revealLive()
  }

  /**
   * Adds the chunks of a pencil stroke under the pen that settled since it was
   * last drawn to the path of each one's band, and swaps its tail: a settled
   * chunk is computed once.
   * @param {LiveStroke} stroke
   * @param {import('./ink-renderer.js').InkStroke} drawn
   * @param {Element} group the `live` layer
   */
  #redrawLivePencil(stroke, drawn, group) {
    const { settled, next, tail } = this.#renderer.renderLivePencil(drawn, stroke.settled)
    if (stroke.tail) stroke.tail.remove()
    stroke.tail = null
    stroke.settled = next
    if (!settled.length && !tail) return
    if (!stroke.el) {
      stroke.el = /** @type {Element} */ (this.#fragment(`<g data-stroke="${drawn.id}"></g>`)[0])
      group.appendChild(stroke.el)
    }
    /** @type {Set<number>} */
    const grown = new Set()
    for (const chunk of settled) {
      const band = stroke.bands.get(chunk.band)
      if (band) {
        band.d += chunk.d
        grown.add(chunk.band)
      } else {
        const el = this.#fragment(this.#renderer.tonedPath(chunk.band, chunk.d))[0]
        stroke.el.appendChild(el)
        stroke.bands.set(chunk.band, { el, d: chunk.d })
      }
    }
    for (const n of grown) {
      const band = /** @type {{el: Element, d: string}} */ (stroke.bands.get(n))
      band.el.setAttribute('d', band.d)
    }
    if (!tail) return
    stroke.tail = this.#fragment(this.#renderer.tonedPath(tail.band, tail.d))[0]
    stroke.el.appendChild(stroke.tail)
  }

  /**
   * On a fixed page, when the policy follows the tablet, scrolls the surround the
   * least that brings the newest point of the stroke under the pen within
   * REVEAL_MARGIN_PX of its edges, unless the reader has scrolled it in the last
   * READER_SCROLL_MS.
   */
  #revealLive() {
    if (this.#plane || !this.#policy.followsTablet || this.#livePage !== this.#shown) return
    if (Date.now() - this.#readerScrollAt < READER_SCROLL_MS) return
    const strokes = [...this.#live.values()]
    const newest = strokes[strokes.length - 1]
    if (!newest || newest.ended || !newest.points.length) return
    const p = newest.points[newest.points.length - 1]
    const at = this.#clientOf(p.x, p.y)
    const view = this.#surround.getBoundingClientRect()
    if (!at || !view.width || !view.height) return
    const m = Math.min(REVEAL_MARGIN_PX, view.width / 4, view.height / 4)
    const dx = at.x < view.left + m ? at.x - view.left - m : at.x > view.right - m ? at.x - view.right + m : 0
    const dy = at.y < view.top + m ? at.y - view.top - m : at.y > view.bottom - m ? at.y - view.bottom + m : 0
    if (!dx && !dy) return
    this.#ownScrollAt = Date.now()
    this.#surround.scrollTo(this.#surround.scrollLeft + dx, this.#surround.scrollTop + dy)
  }

  /** @param {number} n */
  #dropLive(n) {
    const stroke = this.#live.get(n)
    if (!stroke) return
    if (stroke.linger) clearTimeout(stroke.linger)
    if (stroke.el) stroke.el.remove()
    this.#live.delete(n)
    this.#stale.delete(n)
  }

  #clearLive() {
    for (const n of [...this.#live.keys()]) this.#dropLive(n)
  }

  /** @returns {InkWindow|null} the part of the plane the SVG on the sheet shows */
  #shownWindow() {
    if (this.#plane) return this.#plane.window
    const aspect = Number(this.#note.pageAspect)
    return this.#svg && aspect > 0 ? { x0: 0, y0: 0, x1: 1, y1: 1 / aspect } : null
  }

  /** @param {number} x @param {number} y page units @returns {{x: number, y: number}|null} client pixels */
  #clientOf(x, y) {
    const w = this.#shownWindow()
    const r = this.#svg ? this.#svg.getBoundingClientRect() : null
    if (!w || !r || !r.width || !r.height) return null
    return { x: r.left + (x - w.x0) / (w.x1 - w.x0) * r.width, y: r.top + (y - w.y0) / (w.y1 - w.y0) * r.height }
  }

  #applyScale() {
    this.#surround.dataset.scale = String(this.#scale)
    const aspect = this.#plane ? this.#plane.shape : this.#photo ? this.#photoAspect : Number(this.#note.pageAspect)
    if (this.#plane) this.#surround.dataset.bounds = 'unbounded'
    else delete this.#surround.dataset.bounds
    if (aspect > 0) this.#sheet.style.setProperty('--ink-aspect', String(aspect))
    else this.#sheet.style.removeProperty('--ink-aspect')
    const svg = this.#figure
    if (!svg) return
    const scale = this.#scale
    svg.style.width = this.#plane || typeof scale !== 'number' ? '100%' : `${this.#naturalWidth(svg) * scale / 100}px`
  }

  #onScroll = () => {
    if (Date.now() - this.#ownScrollAt > OWN_SCROLL_MS) this.#readerScrollAt = Date.now()
  }

  /**
   * Nodes from the renderer's markup, parsed as HTML parses inline SVG, so every
   * element lands in the SVG namespace.
   * @param {string} markup @returns {Element[]}
   */
  #parse(markup) {
    const template = document.createElement('template')
    template.innerHTML = markup
    return [...template.content.children]
  }

  /** @param {string} markup SVG elements @returns {Element[]} */
  #fragment(markup) {
    return [.../** @type {Element} */ (this.#parse(`<svg>${markup}</svg>`)[0]).children]
  }

  /** @param {string} tag @param {string} className @returns {HTMLElement} */
  #el(tag, className) {
    const el = document.createElement(tag)
    el.className = className
    return el
  }
}
