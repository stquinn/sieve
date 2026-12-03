// @ts-check
// The reader's surface of a Digital Note, in both of its lens's modes. It holds
// once what the reader is on — the page, the pager, the pages with unseen ink,
// the highest seq and stroke start heard, the device and whether the note is a
// diary — and shows the page through the ink-page kind's renderer: in `page`
// its ink, on the one InkSheet the surface keeps for its whole life, and in
// `transcript` its transcript. It changes mode without being replaced
// (showMode), so the sheet stays attached and hearing the feed while the
// transcript is shown: a whiteboard's window, the size and a stroke under the
// pen are where they were on the way back, because nothing was taken down.
//
// The sheet is asked for no page until Page view is first shown, and while the
// transcript is shown it keeps the page it last drew; on the way back it is
// shown the page the reader is on. Which page is shown, and on a whiteboard
// which part of the plane, is the reader's alone and is never moved by the
// tablet; it is handed to the next surface over the note as a ReaderView.
//
// The note's facts are the container's attrs and its pages are its blocks. A
// right-click anywhere asks the lens for the lens's menu.
//
// Find walks every transcribed page. The whole result is held, so its count
// covers pages not shown; a page drawn, by the reader's hand or a step, is
// handed its marks. A step to a mark brings its page and the transcript in
// first, and a step forward from a mark not on screen shows that mark.

import { AbstractSurface, SurfaceEvent, SurfaceIntent } from '../abstract-surface.js'
import { INK_RULES } from '../../renderers/ink-renderer.js'
import { InkFeed } from '../../contract/ink-container-provider.js'
import { SieveBlock } from '../../contract/sieve-block.js'
import { FIND_FEATURE } from '../../contract/container-update-listener.js'
import { DrawnBlocks } from '../../renderers/drawn-blocks.js'
import { InkPageRenderer } from '../../renderers/ink-page-renderer.js'
import { PageHeading } from '../../renderers/page-heading.js'
import { PageNames } from '../../renderers/page-names.js'
import { rendererStyles } from '../../renderers/renderer-style-registry.js'
import { SyncingPanel } from '../../renderers/syncing-panel.js'
import { VerticalScroll } from '../../renderers/vertical-scroll.js'
import { ButtonGroup, ToolbarButton, ToolbarLabel, ToolbarPlace, ToolbarSelect } from '../../renderers/toolbar-button.js'
import { MarkDelivery } from '../mark-delivery.js'
import { InkPlace } from './ink-place.js'
import { InkSheet } from './ink-sheet.js'
import { KeptInView } from './kept-in-view.js'
import { NotePager } from './note-pager.js'

/** @typedef {import('../../contract/ink-container-provider.js').InkContainerProvider} InkContainerProvider */
/** @typedef {import('../../contract/ink-container-provider.js').InkFeedEvent} InkFeedEvent */
/** @typedef {import('../../renderers/ink-renderer.js').InkWindow} InkWindow */
/** @typedef {import('../abstract-surface.js').SurfaceStats} SurfaceStats */
/** @typedef {import('./ink-sheet.js').SheetScale} SheetScale */
/** @typedef {import('../../contract/ink-container-provider.js').InkPageAnswer} InkPageAnswer */

/**
 * The reader's view of a note: the mode it was shown in, the page shown, where a
 * whiteboard's window was, how a fixed page was sized, the pages marked unseen,
 * and the highest log seq and stroke start every mark was decided against. A
 * surface handed one opens where it says and marks the pages that took ink
 * written after it.
 * @typedef {Readonly<{mode: string, page: string|null, window: import('./ink-sheet.js').WindowPlacement|null,
 *   scale: SheetScale, unseen: ReadonlyArray<string>, seq: number, startMillis: number}>} ReaderView
 */

/**
 * What the surface asks of the lens that made it: the key claim, asked first
 * for every key pressed in the surface, where its events are reported, where
 * what came of an action is said, and the mode change a find step makes, which
 * presents before it settles.
 * @typedef {object} NotebookSurfaceHost
 * @property {(event: KeyboardEvent) => boolean} claimKey
 * @property {(mode: string) => Promise<boolean>} setMode
 * @property {(event: import('../abstract-surface.js').SurfaceEventMsg) => void} onSurfaceEvent
 * @property {import('../../renderers/action-status.js').ActionStatus} actionStatus
 */

/** The zoom factor of one press of a zoom key or button. */
const ZOOM_STEP = 1.25

/** Zoom per pixel of wheel travel with Ctrl or Cmd held: a factor of exp(-deltaY · this). */
const WHEEL_ZOOM = 0.002

/** Pixels of wheel travel, with Ctrl or Cmd held, that step a fixed page one level. */
const WHEEL_STEP_PX = 40

/** The pinch, as a factor of its scale since the last step, that steps a fixed page one level. */
const PINCH_STEP = 1.2

/** CSS pixels a wheel event counts per line when it reports lines. */
const WHEEL_LINE_PX = 16

/** What is said when the note has no page. */
const NO_PAGES = 'This note has no pages yet.'

export class NotebookSurface extends AbstractSurface {
  /** The modes this surface presents: a page's ink, and its transcript. */
  static Mode = Object.freeze({ PAGE: 'page', TRANSCRIPT: 'transcript' })

  /** The fits a fixed page's sheet is sized by: whole in the surround, or to the
   *  surround's width. Its scale is one of these or one of InkSheet.LEVELS. */
  static Scale = Object.freeze({ PAGE: InkSheet.Scale.PAGE, FIT: InkSheet.Scale.FIT })

  /** The scale drop-down's choices, in order: each level, then the fits. */
  static SCALES = Object.freeze([
    ...InkSheet.LEVELS.map((level) => Object.freeze({ scale: level, label: `${level}%` })),
    Object.freeze({ scale: InkSheet.Scale.FIT, label: 'Fit width' }),
    Object.freeze({ scale: InkSheet.Scale.PAGE, label: 'Fit page' }),
  ])

  /** What Copy page says: copied, no page drawn to copy, or the clipboard not taking it. */
  static CopyWords = Object.freeze({ COPIED: 'Copied', NOTHING: 'Nothing to copy yet', FAILED: 'Could not copy the page' })

  static styles = /* css */ `
  .ink-page {
    display: flex;
    flex-direction: column;
    flex: 1 1 auto;
    min-height: 0;
    background: var(--theme-bgDark);
    outline: none;
  }

  .ink-page [hidden] { display: none; }

  .ink-page > .ink-page-block,
  .ink-page .ink-page-block__body,
  .ink-page .ink-page-block__ink {
    display: flex;
    flex-direction: column;
    flex: 1 1 auto;
    min-height: 0;
  }

  .ink-page .ink-page-block__body > [hidden],
  .ink-page .ink-page-block__ink > [hidden] { display: none; }

  .ink-page .ink-transcript,
  .ink-page > .ink-notebook__empty {
    flex: 1 1 auto;
    min-height: 0;
    overflow-y: auto;
    background: var(--theme-bg);
  }

  .ink-notebook__empty {
    box-sizing: border-box;
    padding: 20px 24px;
    font-family: var(--theme-uiFont);
    font-size: 0.85em;
    color: var(--theme-textDim);
  }

  .ink-page--reader .ink-page__surround[data-bounds="unbounded"] .ink-page__sheet {
    cursor: grab;
    touch-action: none;
  }

  .ink-page--reader[data-draggable] .ink-page__sheet { cursor: grab; user-select: none; }

  .ink-page--reader[data-dragging] .ink-page__sheet { cursor: grabbing; }
`

  /** @type {InkContainerProvider} */ #provider
  /** @type {NotebookSurfaceHost} */ #host
  /** @type {InkSheet} */ #sheet
  /** @type {boolean} whether the pages may be transcribed, which builds each page's renderer able to */ #transcribes
  /** @type {DrawnBlocks} what the page shown drew, by block id */ #drawn = new DrawnBlocks()
  /** @type {MarkDelivery} the find result, delivered to #drawn, and the reader's place in it */
  #find = new MarkDelivery(this.#drawn, FIND_FEATURE, { bring: (blockId) => this.#bring(blockId) })

  /** @type {string} the mode shown, one of Mode */ #mode
  /** @type {boolean} between mount and unmount */ #mounted = false
  /** @type {HTMLElement} */ #root
  /** @type {KeptInView} the place in the transcript the reader was last taken to */ #kept
  /** @type {HTMLElement} what the transcript side says while no page is shown */ #empty
  /** @type {HTMLElement} */ #emptyNotice
  /** @type {SyncingPanel} shown in place of the empty notice while the note syncs */ #syncing = new SyncingPanel()
  /** @type {PageNames} */ #names = new PageNames()
  /** @type {NotePager} */ #pager = new NotePager(this, this.#names)
  /** @type {string} the name of the device the note was written on; '' when unknown */ #device = ''
  /** @type {boolean} whether the note is a diary */ #diary = false

  /** @type {string|null} the page the reader is on */ #shown = null
  /** @type {InkPageRenderer|null} the renderer of the page shown */ #page = null
  /** @type {string|null} what the page the sheet was last asked for was to be drawn with (InkSheet.drawnWith);
   *  null until it is asked for one, which waits for Page view */ #askedWith = null
  /** @type {boolean} whether a page, or the note's having none, has been shown */ #painted = false
  /** @type {Set<string>} pages with ink not seen since it arrived */ #unseen = new Set()
  /** @type {ReaderView|null} the view handed to this surface */ #handed = null
  /** @type {ReaderView|null} the view handed to this surface, until the sheet's first page is drawn */ #restored = null
  /** @type {string|null} the page asked to be revealed before the note's pages were known */ #revealing = null
  /** @type {string} the text sought on the page asked to be revealed before the note's pages were known */ #seeking = ''
  /** @type {string} the text sought on the page about to be shown first */ #sought = ''
  /** @type {number} the highest log seq heard, in a page answer or a stroke event */ #heardSeq = 0
  /** @type {number} the latest stroke start heard, in a page answer or a stroke event; -1 before any */ #heardMillis = -1
  /** @type {string|null} the Live view mirroring this note while it is live; null when it is not */ #liveView = null
  /** @type {number} the syncing ask under way, so only the latest is drawn */ #syncAsk = 0
  /** @type {Record<string, {left: number, top: number}>} the scroll each side was left at, by mode; none for a side not left yet */ #scroll = {}

  /** @type {{id: number, x: number, y: number}|null} the pointer dragging the sheet */ #drag = null
  /** @type {number} the scale the last WebKit gesture event reported */ #gestureScale = 1
  /** @type {number} Ctrl or Cmd wheel travel on a fixed page not yet stepped by, in CSS pixels */ #wheelTravel = 0

  /**
   * @param {InkContainerProvider} provider the note's provider; its feed is heard
   *   from mount to unmount
   * @param {NotebookSurfaceHost} host
   * @param {{mode?: string, view?: ReaderView|null, transcribes?: boolean}} [options]
   *   the mode shown first, where an earlier surface over the note left the
   *   reader, and whether its pages may be transcribed
   */
  constructor(provider, host, options = {}) {
    super()
    this.#provider = provider
    this.#host = host
    this.#mode = options.mode === NotebookSurface.Mode.TRANSCRIPT ? NotebookSurface.Mode.TRANSCRIPT : NotebookSurface.Mode.PAGE
    this.#transcribes = options.transcribes === true
    rendererStyles.register(NotebookSurface)
    const view = options.view || null
    const scale = view && NotebookSurface.#isScale(view.scale) ? view.scale : NotebookSurface.Scale.PAGE
    this.#sheet = new InkSheet(provider, {
      onSheetChanged: () => this.#sheetChanged(),
      onAnswered: (answer) => this.#answered(answer),
      onZoomChanged: () => this.#measured(),
    }, InkSheet.Policy.READER, scale)
    if (view) {
      this.#handed = view
      this.#restored = view
      this.#unseen = new Set(view.unseen)
      this.#heardSeq = view.seq
      this.#heardMillis = view.startMillis
    }
    this.#root = this.#el('div', 'ink-page ink-page--reader')
    this.#root.tabIndex = 0
    this.#kept = new KeptInView(this.#root)
    this.#empty = this.#el('div', 'ink-notebook__empty')
    this.#emptyNotice = this.#el('p', 'ink-notebook__notice')
    this.#emptyNotice.textContent = NO_PAGES
    this.#syncing.element.hidden = true
    this.#empty.append(this.#emptyNotice, this.#syncing.element)
    this.#root.append(this.#sheet.element, this.#empty)
    this.#layOut()
  }

  /** @returns {string} the mode shown */
  get mode() { return this.#mode }

  /**
   * Shows the note in `mode` without being replaced.
   * @override @param {string} mode
   * @returns {boolean} whether `mode` is one this surface presents
   */
  showMode(mode) {
    const M = NotebookSurface.Mode
    if (mode !== M.PAGE && mode !== M.TRANSCRIPT) return false
    if (mode === this.#mode) return true
    this.#kept.release()
    const leaving = this.#scroller()
    if (leaving) this.#scroll[this.#mode] = { left: leaving.scrollLeft, top: leaving.scrollTop }
    this.#mode = mode
    if (this.#page) this.#page.setMode(this.#rendererMode())
    this.#layOut()
    if (mode === M.PAGE && this.#sheetLags()) this.#showSheet()
    if (mode === M.TRANSCRIPT && this.#shown === null) this.#drawEmpty()
    const arriving = this.#scroller()
    if (arriving) {
      const { left, top } = this.#scroll[mode] || { left: 0, top: 0 }
      arriving.scrollLeft = left
      arriving.scrollTop = top
    }
    this.#toolbarChanged()
    this.#measured()
    return true
  }

  /** @returns {string|null} the id of the page the reader is on */
  get shownPage() { return this.#shown }

  /**
   * Takes the find result whole; any other feature's is ignored. Nothing moves
   * until the reader steps.
   * @override @param {string} feature
   * @param {Readonly<import('../../contract/container-update-listener.js').MarkResult>} result */
  setMarkResult(feature, result) {
    if (feature === FIND_FEATURE) this.#find.setResult(result)
  }

  /** @override @returns {{current: number, total: number}} */
  findPosition() { return this.#find.position() }

  /**
   * Moves to the next (+1) or previous (-1) find mark and brings it into view,
   * turning to its page and showing the transcript. A step forward from a mark
   * not on screen shows that mark instead of moving on.
   * @override @param {number} delta @returns {{current: number, total: number}}
   */
  findStep(delta) {
    const at = this.#find.current()
    const position = delta > 0 && at && !this.#onScreen(at.blockId) ? this.#find.showCurrent() : this.#find.step(delta)
    this.#keepFound()
    return position
  }

  /** @override */
  showFindMark() {
    this.#find.showCurrent()
    this.#keepFound()
  }

  /** Keeps the current find mark, which a step has just shown, in view until the result it is in is replaced. */
  #keepFound() {
    const found = this.#find.current()
    if (!found) return
    this.#kept.keep(this.#blocksElement(), () => {
      if (this.#find.current() === found) this.#find.showCurrent()
    })
  }

  /** @override @returns {Record<string, any>|null} the current find mark, with its block's id */
  currentFindMark() {
    const at = this.#find.current()
    return at ? { ...at.mark, blockId: at.blockId } : null
  }

  /** @returns {InkPageRenderer|null} the renderer of the page shown */
  get pageRenderer() { return this.#page }

  /** @returns {InkSheet} the sheet the ink is drawn on, the surface's whole life */
  get sheet() { return this.#sheet }

  /** @returns {SheetScale} one of NotebookSurface.Scale or InkSheet.LEVELS */
  get scale() { return this.#sheet.scale }

  /** @returns {string|null} the Live view mirroring this note while it is live; null when it is not */
  get liveView() { return this.#liveView }

  /** @returns {boolean} whether the page shown is drawn through a window the reader can move */
  get pannable() { return this.#mode === NotebookSurface.Mode.PAGE && this.#sheet.pannable }

  /** @returns {InkWindow|null} the part of the plane shown; null for a fixed page */
  get window() { return this.#sheet.window }

  /** @returns {ReadonlySet<string>} the pages marked as holding ink not yet seen */
  get unseenPages() { return this.#unseen }

  /** @returns {boolean} whether some page of the note has a transcript */
  get anyTranscript() {
    return this.#sheet.pages.some((p) => typeof p.transcript_key === 'string' && p.transcript_key !== '')
  }

  /** @returns {string} what the page shown is offered to be transcribed as; '' while it is not */
  get transcribeLabel() { return this.#page ? this.#page.transcribeLabel : '' }

  /** @returns {boolean} whether a document can be made from the transcript of the page shown */
  get documentOffered() { return !!this.#page && this.#page.documentOffered }

  /** @returns {boolean} whether a New document is under way */
  get making() { return !!this.#page && this.#page.making }

  /** @override @returns {Readonly<import('../document-editor/selection-model.js').RawSelectionDescriptor>} the page shown */
  feedSelection() {
    return InkPlace.describe(this.#mode, this.#names, this.#sheet.pages, this.#index(), this.#provider.getUuid())
  }

  /**
   * Where the reader is and what the page holds: its place in the note (or that
   * it is the whiteboard), then in Page view its strokes and in the transcript
   * its transcript's blocks, and the device the note was written on.
   * @returns {SurfaceStats}
   */
  stats() {
    const index = this.#index()
    const where = index < 0 ? 'No pages'
      : this.#sheet.isUnbounded(this.#shown) ? 'Whiteboard'
        : this.#names.place(this.#sheet.pages, index)
    const device = this.#device ? [Object.freeze({ text: this.#device, title: 'Written on' })] : []
    if (this.#mode === NotebookSurface.Mode.TRANSCRIPT) {
      const page = this.#page
      const count = page ? page.transcript.length : 0
      return {
        chars: 0, lines: 0, blockCount: count,
        readout: Object.freeze([
          Object.freeze({ text: where, title: 'Page' }),
          Object.freeze({ text: page && page.status !== '' ? `Transcript, ${count} block${count === 1 ? '' : 's'}` : 'No transcript', title: 'Transcript' }),
          ...device,
        ]),
      }
    }
    const count = this.#sheet.strokeCount
    return {
      chars: 0, lines: 0, blockCount: 0,
      readout: Object.freeze([
        Object.freeze({ text: where, title: 'Page' }),
        Object.freeze({ text: `${count} stroke${count === 1 ? '' : 's'}`, title: 'Strokes on this page' }),
        ...device,
      ]),
    }
  }

  /**
   * What the surface offers the toolbar: at the start, the pager (but on a
   * whiteboard of one page); in Page view also that the template is unknown,
   * and in the middle the scale on a fixed page or the window on a whiteboard.
   * @returns {ButtonGroup[]}
   */
  toolbarContents() {
    const sheet = this.#sheet
    const whiteboard = sheet.isUnbounded(this.#shown)
    /** @type {ButtonGroup[]} */
    const groups = []
    if (!(whiteboard && sheet.pages.length === 1)) groups.push(this.#pager.group(sheet.pages, this.#shown, this.#unseen))
    if (this.#mode !== NotebookSurface.Mode.PAGE) return groups
    if (sheet.unknownTemplate) {
      groups.push(new ButtonGroup([new ToolbarLabel({ id: 'tb-ink-notice', className: 'tb-notice', text: () => 'Unknown template, drawn blank' })]))
    }
    groups.push(whiteboard ? this.#windowGroup() : this.#scaleGroup())
    return groups
  }

  /** @returns {ButtonGroup} the scale drop-down, the scale in force chosen */
  #scaleGroup() {
    return new ButtonGroup([new ToolbarSelect({
      id: 'tb-scale', title: 'Size',
      options: NotebookSurface.SCALES.map((choice) => ({ value: String(choice.scale), label: choice.label })),
      value: () => String(this.#sheet.scale),
      onChange: (value) => this.setScale(/^\d+$/.test(value) ? Number(value) : value),
    })], { label: 'Size', place: ToolbarPlace.MIDDLE })
  }

  /** @returns {ButtonGroup} a whiteboard's zoom and framing: Fit all pressed while the window follows the ink,
   *  100% while the reader's window is at it */
  #windowGroup() {
    return new ButtonGroup([
      new ToolbarButton({ id: 'tb-zoom-out', text: '−', title: 'Zoom out', onClick: () => { this.zoomBy(1 / ZOOM_STEP) } }),
      new ToolbarButton({ id: 'tb-zoom-in', text: '+', title: 'Zoom in', onClick: () => { this.zoomBy(ZOOM_STEP) } }),
      new ToolbarButton({
        id: 'tb-zoom-actual', text: '100%', title: 'One grid unit to a pixel',
        active: () => !this.#sheet.fitting && this.#sheet.zoomPercent === 100, onClick: () => { this.showActualSize() },
      }),
      new ToolbarButton({
        id: 'tb-zoom-fit', text: 'Fit all', title: 'Frame all the ink, and keep framing it as it changes',
        active: () => this.#sheet.fitting, onClick: () => { this.fitAll() },
      }),
    ], { label: 'Window', place: ToolbarPlace.MIDDLE })
  }

  /**
   * Where the reader is, for the next surface over the note.
   * @returns {ReaderView}
   */
  viewState() {
    const sheet = this.#sheet
    const handed = this.#handed
    const drawn = sheet.drawn !== null && sheet.drawn === this.#shown
    return Object.freeze({
      mode: this.#mode,
      page: this.#shown ?? (handed ? handed.page : null),
      window: drawn ? sheet.placement : (handed && handed.page === this.#shown ? handed.window : null),
      scale: sheet.scale,
      unseen: Object.freeze([...this.#unseen]),
      seq: this.#heardSeq,
      startMillis: this.#heardMillis,
    })
  }

  /**
   * Puts the note in the editor's root and starts hearing the feed, which is
   * before the container's first cue asks for a page.
   * @param {HTMLElement} rootEl
   */
  mount(rootEl) {
    const sheet = this.#sheet.sheetElement
    const surround = this.#sheet.element
    this.#root.addEventListener('click', this.#onClick)
    this.#root.addEventListener('keydown', this.#onKeyDown)
    this.#root.addEventListener('contextmenu', this.#onContextMenu)
    sheet.addEventListener('pointerdown', this.#onPointerDown)
    sheet.addEventListener('pointermove', this.#onPointerMove)
    sheet.addEventListener('pointerup', this.#onPointerUp)
    sheet.addEventListener('pointercancel', this.#onPointerUp)
    surround.addEventListener('wheel', this.#onWheel, { passive: false })
    surround.addEventListener('gesturestart', this.#onGesture)
    surround.addEventListener('gesturechange', this.#onGesture)
    rootEl.appendChild(this.#root)
    this.#mounted = true
    this.#sheet.attach()
    this.#provider.subscribeFeed(this)
  }

  /** Stops hearing the feed, drops every pending frame, timer and load, and
   *  removes the DOM. */
  unmount() {
    const sheet = this.#sheet.sheetElement
    const surround = this.#sheet.element
    this.#provider.unsubscribeFeed(this)
    this.#mounted = false
    this.#syncAsk++
    this.#sheet.detach()
    this.#drag = null
    this.#dropPage()
    this.#find.destroy()
    this.#root.removeEventListener('click', this.#onClick)
    this.#root.removeEventListener('keydown', this.#onKeyDown)
    this.#root.removeEventListener('contextmenu', this.#onContextMenu)
    sheet.removeEventListener('pointerdown', this.#onPointerDown)
    sheet.removeEventListener('pointermove', this.#onPointerMove)
    sheet.removeEventListener('pointerup', this.#onPointerUp)
    sheet.removeEventListener('pointercancel', this.#onPointerUp)
    surround.removeEventListener('wheel', this.#onWheel)
    surround.removeEventListener('gesturestart', this.#onGesture)
    surround.removeEventListener('gesturechange', this.#onGesture)
    this.#root.remove()
  }

  /**
   * The note changed. The page shown is redrawn by its renderer when its own
   * block is among those changed; another page is shown only when the page
   * shown has gone, and the sheet draws its page again only when what the
   * drawing depends on changed or it is not drawn (its load failed).
   * @param {{blockIds?: ReadonlyArray<string>}} change @param {InkContainerProvider} provider
   */
  applyContainerChange(change, provider) {
    const shown = this.#shown
    const index = this.#index()
    this.#read(provider)
    const target = this.#target(index)
    if (!this.#painted || target !== shown) {
      this.#show(target)
      return
    }
    const ids = change && Array.isArray(change.blockIds) ? change.blockIds : null
    const page = this.#page
    if (page && target !== null && (!ids || ids.includes(target))) {
      const block = this.#blockOf(target)
      if (block) page.update(block)
    }
    if (this.#mode === NotebookSurface.Mode.PAGE && this.#sheetLags()) this.#showSheet()
    this.#toolbarChanged()
    this.#measured()
  }

  /** Draws the page shown again from the note as it now stands.
   *  @param {InkContainerProvider} provider */
  paintContainer(provider) {
    const index = this.#index()
    this.#read(provider)
    this.#show(this.#target(index), true)
  }

  /**
   * The page to show: before any is shown, the page asked to be revealed when the
   * note lists it, which is then forgotten, else the page handed over; after, the
   * page shown while the note lists it; else the page now at the shown page's
   * index, or before any is shown the page a reader starts at
   * (`PageNames.startOf`), else none.
   * @param {number} index the shown page's index before the note changed
   * @returns {string|null}
   */
  #target(index) {
    const sheet = this.#sheet
    const pages = sheet.pages
    const revealing = this.#revealing
    const seeking = this.#seeking
    this.#revealing = null
    this.#seeking = ''
    if (!this.#painted && sheet.indexOf(revealing) >= 0) {
      this.#sought = seeking
      return revealing
    }
    if (sheet.indexOf(this.#shown) >= 0) return this.#shown
    const handed = this.#handed ? this.#handed.page : null
    if (!this.#painted && sheet.indexOf(handed) >= 0) return handed
    const at = this.#shown === null ? this.#names.startOf(pages, this.#diary) : Math.min(Math.max(index, 0), pages.length - 1)
    return at >= 0 ? pages[at].id : null
  }

  flushPending() {}

  /** Puts the keyboard on the note. */
  focusEditor() { this.#root.focus() }

  /**
   * One event of the note's feed, heard in either mode.
   * @param {InkFeedEvent} event
   */
  onFeed(event) {
    if (!this.#mounted) return
    switch (event.type) {
      case InkFeed.STROKE_ADDED:
      case InkFeed.STROKE_REMOVED:
        this.#heard(event.seq, event.type === InkFeed.STROKE_ADDED ? [event.stroke] : [])
        this.#sheet.takeStroke(event)
        if (event.pageId !== this.#shown) {
          this.#unseen.add(event.pageId)
          this.#toolbarChanged()
        }
        break
      case InkFeed.LIVE:
        this.#sheet.takeLive(event.records)
        break
      case InkFeed.LIVE_PAGE:
        this.#sheet.livePage = event.live ? event.pageId : null
        this.#liveView = event.live && event.view ? event.view : null
        this.#toolbarChanged()
        break
      case InkFeed.LOG_RESTARTED:
        this.#unseen.clear()
        this.#heardSeq = 0
        if (this.#askedWith !== null) this.#sheet.restart(NO_PAGES)
        if (this.#shown === null && this.#sheet.pages.length) this.#show(this.#sheet.pages[this.#names.startOf(this.#sheet.pages, this.#diary)].id)
        break
    }
  }

  /** Shows the page `pageId`. @param {string} pageId */
  showPage(pageId) {
    if (pageId !== this.#shown) this.#show(pageId)
  }

  /**
   * Shows the page `pageId` when the note lists it and, with `seek` while the
   * transcript shows, scrolls the transcript to the first of its blocks whose
   * text holds `seek`, ignoring case, else to its top. Asked before the note's
   * pages are known, it is the page first shown, over the one handed over, once.
   * @param {string} pageId @param {string} [seek]
   */
  reveal(pageId, seek = '') {
    if (!this.#painted) {
      this.#revealing = pageId
      this.#seeking = seek
      return
    }
    if (this.#sheet.indexOf(pageId) < 0) return
    this.showPage(pageId)
    if (seek) this.#seek(seek)
  }

  /** @returns {HTMLElement|null} the element holding a row for each block of the page shown's transcript */
  #blocksElement() {
    const scroller = this.#page ? this.#page.transcriptElement : null
    return scroller ? scroller.querySelector('.ink-transcript__blocks') : null
  }

  /** Scrolls the transcript shown to the first of its blocks whose text holds `text`, ignoring case,
   *  and keeps it in view, else to its top. A block's text is what find would mark in it, so a
   *  diagram is found by its script. @param {string} text */
  #seek(text) {
    const page = this.#page
    const scroller = page ? page.transcriptElement : null
    const blocks = this.#blocksElement()
    if (this.#mode !== NotebookSurface.Mode.TRANSCRIPT || !page || !scroller || !blocks) return
    const sought = text.toLowerCase()
    const at = page.transcript.findIndex((e) => {
      const drawer = this.#drawn.of(String((e.attrs && e.attrs.id) || ''))
      return !!drawer && String(drawer.markedText || '').toLowerCase().includes(sought)
    })
    const row = at < 0 ? null : blocks.children[at]
    if (row) {
      const show = () => VerticalScroll.into(row, 'center')
      show()
      this.#kept.keep(blocks, show)
      return
    }
    this.#kept.release()
    scroller.scrollTop = 0
  }

  /**
   * Shows the page `delta` pages on from the shown one, clamped to the note.
   * @param {number} delta
   */
  turn(delta) {
    const pages = this.#sheet.pages
    const index = this.#index()
    const to = Math.min(Math.max(index + delta, 0), pages.length - 1)
    if (to < 0 || to === index) return
    this.#show(pages[to].id)
  }

  /** Shows the first page with unseen ink after the shown one, from the start
   *  again past the last. Does nothing while no page has any. */
  showNextUnseen() {
    const pages = this.#sheet.pages
    const from = this.#index()
    for (let i = 1; i <= pages.length; i++) {
      const page = pages[(from + i) % pages.length]
      if (this.#unseen.has(page.id)) {
        this.#show(page.id)
        return
      }
    }
  }

  /** Asks for the page shown to be transcribed, as its Transcribe button does. */
  transcribePage() {
    if (this.#page) this.#page.retry()
  }

  /** Has the page shown transcribed if it has never been. */
  transcribeIfUntranscribed() {
    if (this.#page && this.#page.status === '') this.#page.retry()
  }

  /**
   * Makes a document from the transcript of the page shown, as its New document
   * button does.
   * @returns {Promise<void>}
   */
  newDocument() {
    return this.#page ? this.#page.newDocument() : Promise.resolve()
  }

  /** Asks the host to open the Live view mirroring this note. Does nothing while
   *  the note is not live. */
  openLive() {
    if (this.#liveView) this.#host.onSurfaceEvent({ type: SurfaceIntent.OPEN_CONTAINER, uuid: this.#liveView })
  }

  /**
   * Puts the page drawn on the clipboard as an image, and says so.
   * @returns {Promise<void>}
   */
  copyPage() {
    const words = NotebookSurface.CopyWords
    const status = this.#host.actionStatus
    return this.#sheet.copyPage().then(
      (copied) => status.showResult(copied ? words.COPIED : words.NOTHING),
      (err) => {
        console.warn('[ink] the page could not be copied', err)
        status.showResult(words.FAILED)
      })
  }

  /** @param {unknown} scale @returns {boolean} whether it is one of NotebookSurface.SCALES */
  static #isScale(scale) { return NotebookSurface.SCALES.some((choice) => choice.scale === scale) }

  /** @param {SheetScale} scale one of NotebookSurface.SCALES: how a fixed page is sized from now on */
  setScale(scale) {
    if (!NotebookSurface.#isScale(scale) || scale === this.#sheet.scale) return
    this.#sheet.scale = scale
    this.#toolbarChanged()
  }

  /**
   * Shows a fixed page at the next level in `direction`, keeping the point
   * under the pointer where it is as far as the surround's scroll allows.
   * @param {number} direction above 0 for larger
   * @param {number} clientX @param {number} clientY
   * @returns {boolean} false at either end, and on a whiteboard
   */
  stepScale(direction, clientX, clientY) {
    if (!this.#sheet.stepScale(direction, clientX, clientY)) return false
    this.#toolbarChanged()
    return true
  }

  /**
   * Moves a whiteboard's window by fractions of its own size.
   * @param {number} fx @param {number} fy
   * @returns {boolean} false when the page shown is not a whiteboard
   */
  panBy(fx, fy) {
    const w = this.#sheet.window
    if (!w) return false
    return this.#sheet.moveWindow((plane) => plane.pan(fx * (w.x1 - w.x0), fy * (w.y1 - w.y0)))
  }

  /**
   * Zooms a whiteboard's window about its centre, within its limits.
   * @param {number} factor above 1 zooms in
   * @returns {boolean} false when the page shown is not a whiteboard
   */
  zoomBy(factor) {
    return this.#sheet.moveWindow((plane) => plane.zoomBy(factor))
  }

  /** Zooms a whiteboard's window about its centre to one grid unit per CSS
   *  pixel. @returns {boolean} false when not a whiteboard or not laid out */
  showActualSize() {
    const width = this.#sheet.laidOutWidth
    if (!width) return false
    return this.#sheet.moveWindow((plane) => plane.zoomBy(INK_RULES.grid / width / plane.zoom))
  }

  /** Frames all of a whiteboard's ink, and goes on framing it until the reader moves
   *  the window. @returns {boolean} false when the page shown is not a whiteboard */
  fitAll() {
    return this.#sheet.moveWindow((plane) => plane.fitAll())
  }

  /** Reads the note's facts from the container's attrs and its pages from its blocks.
   *  @param {InkContainerProvider} provider */
  #read(provider) {
    const attrs = provider.getAttrs() || {}
    const note = attrs.note || {}
    const pages = provider.getOrder()
      .map((id) => provider.getBlock(id))
      .filter((b) => b && b.kind === 'ink-page')
      .map((b) => ({ ...(/** @type {any} */ (b).attrs || {}), id: /** @type {any} */ (b).id }))
    this.#sheet.setNote({ ...note, pages })
    this.#diary = PageHeading.isDiary(note.properties)
    this.#device = String((attrs.note_device && attrs.note_device.name) || '')
  }

  /** @param {string} id @returns {SieveBlock|null} the page `id` as a block */
  #blockOf(id) {
    const data = this.#provider.getBlock(id)
    if (!data) return null
    return new SieveBlock(data.kind, { ...(data.attrs || {}), id: data.id })
  }

  /**
   * The page whose transcript holds the block `blockId`.
   * @param {string} blockId @returns {string|null}
   */
  #pageOf(blockId) {
    for (const id of this.#provider.getOrder()) {
      const transcript = /** @type {any} */ (this.#provider.getBlock(id))?.attrs?.transcript
      if (Array.isArray(transcript) && transcript.some((e) => e && e.attrs && e.attrs.id === blockId)) return id
    }
    return null
  }

  /** @param {string} blockId @returns {boolean} whether the reader can see the block: the transcript
   *  shows, and it is the page shown's. The page's renderer draws the transcript in Page view too, hidden. */
  #onScreen(blockId) {
    return this.#mode === NotebookSurface.Mode.TRANSCRIPT && this.#shown !== null && this.#pageOf(blockId) === this.#shown
  }

  /** Shows the transcript, through the lens so the mode is recorded, and turns to the page whose
   *  transcript holds `blockId`. The transcript comes first, so the sheet keeps the page it last
   *  drew. @param {string} blockId */
  #bring(blockId) {
    const page = this.#pageOf(blockId)
    if (this.#mode !== NotebookSurface.Mode.TRANSCRIPT) this.#host.setMode(NotebookSurface.Mode.TRANSCRIPT)
    if (page !== null && page !== this.#shown) this.#show(page)
  }

  /** @returns {number} the index of the page shown; -1 when none is */
  #index() { return this.#sheet.indexOf(this.#shown) }

  /**
   * Shows the page `pageId`, in a new renderer when it is another page or
   * `again`, and in Page view on the sheet.
   * @param {string|null} pageId @param {boolean} [again]
   */
  #show(pageId, again = false) {
    this.#painted = true
    if (pageId !== null) this.#unseen.delete(pageId)
    if (pageId !== this.#shown || again || (pageId !== null && !this.#page)) {
      if (pageId !== this.#shown) delete this.#scroll[NotebookSurface.Mode.TRANSCRIPT]
      this.#dropPage()
      this.#shown = pageId
      const block = pageId === null ? null : this.#blockOf(pageId)
      if (block) this.#page = this.#build(block)
    }
    this.#layOut()
    if (this.#mode === NotebookSurface.Mode.PAGE) this.#showSheet()
    else if (pageId === null) this.#drawEmpty()
    const sought = this.#sought
    this.#sought = ''
    if (sought) this.#seek(sought)
    this.#toolbarChanged()
    this.#measured()
  }

  /** @param {SieveBlock} block @returns {InkPageRenderer} the renderer of the page shown, its sheet hosted */
  #build(block) {
    const page = new InkPageRenderer(block, this.#provider, undefined, { readOnly: !this.#transcribes, drawnBlocks: this.#drawn })
    const pageId = block.id
    page.onNewDocument = () => this.#provider.newDocumentFromTranscript(pageId).then((uuid) => {
      this.#host.onSurfaceEvent({ type: SurfaceIntent.OPEN_CONTAINER, uuid })
    })
    page.onMakingChanged = () => this.#toolbarChanged()
    this.#root.insertBefore(page.render(), this.#empty)
    page.setMode(this.#rendererMode())
    page.hostInk(this.#sheet.element)
    return page
  }

  /** Takes the renderer of the page shown down, the sheet back into the surface. */
  #dropPage() {
    const page = this.#page
    this.#page = null
    this.#kept.release()
    if (!page) return
    this.#root.insertBefore(this.#sheet.element, this.#empty)
    page.destroy()
    if (page.root) page.root.remove()
  }

  /** @returns {boolean} whether the sheet has to be asked for the page shown: it was asked for none or
   *  another, what the page is drawn with has changed since, or it is not drawn (its load failed) */
  #sheetLags() {
    const sheet = this.#sheet
    const shown = this.#shown
    return this.#askedWith !== sheet.drawnWith(shown) || sheet.shown !== shown ||
      (shown !== null && sheet.drawn !== shown && !sheet.loading)
  }

  /** Asks the sheet for the page shown, opening a whiteboard where the view handed over left it. */
  #showSheet() {
    this.#askedWith = this.#sheet.drawnWith(this.#shown)
    const restored = this.#restored
    this.#sheet.show(this.#shown, NO_PAGES, restored && restored.page === this.#shown ? restored.window : null)
  }

  /** Says, on the transcript side, that the note has no page, or that it is syncing. */
  #drawEmpty() {
    this.#syncing.element.hidden = true
    this.#emptyNotice.hidden = false
    const ask = ++this.#syncAsk
    this.#provider.noteSyncing().then((syncing) => {
      if (!syncing || ask !== this.#syncAsk || !this.#mounted) return
      this.#emptyNotice.hidden = true
      this.#syncing.element.hidden = false
    }, (err) => console.warn('[ink] whether the note is syncing could not be asked', err))
  }

  /** Shows what the mode shows: the page's renderer, or with no page the sheet in Page view and the empty notice in the transcript. */
  #layOut() {
    const page = this.#mode === NotebookSurface.Mode.PAGE
    this.#root.dataset.mode = this.#mode
    this.#empty.hidden = page || this.#page !== null
    if (!this.#page) this.#sheet.element.hidden = !page
    else this.#sheet.element.hidden = false
  }

  /** @returns {string} the renderer's mode for the mode shown */
  #rendererMode() {
    return this.#mode === NotebookSurface.Mode.PAGE ? InkPageRenderer.MODE.INK : InkPageRenderer.MODE.TRANSCRIPT
  }

  /** @returns {HTMLElement|null} what scrolls in the mode shown */
  #scroller() {
    if (this.#mode === NotebookSurface.Mode.PAGE) return this.#sheet.element
    return this.#page ? this.#page.transcriptElement : null
  }

  /**
   * A page answer was drawn. The first after a ReaderView was handed over, when
   * the log has moved past the seq the view was decided against, marks every
   * other page holding a stroke begun after the latest stroke start it had heard.
   * @param {InkPageAnswer} answer
   */
  #answered(answer) {
    const restored = this.#restored
    this.#restored = null
    this.#heard(answer.seq, [{ startMillis: this.#sheet.newestStart }])
    if (!restored || answer.seq <= restored.seq) return
    const shown = this.#sheet.shown
    for (const page of this.#sheet.pages) {
      if (page.id === shown || this.#unseen.has(page.id)) continue
      this.#provider.loadPage(page.id).then((other) => {
        if (!this.#mounted) return
        const strokes = other.page ? other.page.strokes : []
        this.#heard(other.seq, strokes)
        if (page.id === this.#shown || !strokes.some((s) => s.startMillis > restored.startMillis)) return
        this.#unseen.add(page.id)
        this.#toolbarChanged()
      }, () => {})
    }
  }

  /**
   * Accounts a log seq and the strokes it brought as heard.
   * @param {number} seq @param {ReadonlyArray<{startMillis: number}>} strokes
   */
  #heard(seq, strokes) {
    this.#heardSeq = Math.max(this.#heardSeq, seq)
    for (const stroke of strokes) this.#heardMillis = Math.max(this.#heardMillis, stroke.startMillis)
  }

  #sheetChanged() {
    this.#toolbarChanged()
    this.#measured()
  }

  /** Reports that what toolbarContents() offers may have changed. */
  #toolbarChanged() {
    if (this.#mounted) this.#host.onSurfaceEvent(SurfaceEvent.TOOLBAR_CHANGED)
  }

  /** Reports that what stats() measures may have changed. */
  #measured() {
    if (this.#mounted) this.#host.onSurfaceEvent(SurfaceEvent.DOC_PROJECTED)
  }

  /** A click on the sheet puts the keyboard on the note. @param {Event} event */
  #onClick = (event) => {
    const target = /** @type {Element} */ (event.target)
    if (target && this.#sheet.sheetElement.contains(target)) this.#root.focus()
  }

  /** @param {KeyboardEvent} event */
  #onKeyDown = (event) => {
    if (this.#host.claimKey(event)) event.preventDefault()
  }

  /** Whether a drag of `event`'s pointer moves the page: a whiteboard's window always, and a fixed
   *  page larger than its surround, which a finger scrolls as the browser does.
   *  @param {PointerEvent} event @returns {boolean} */
  #draggable(event) {
    if (this.pannable) return true
    const surround = this.#sheet.element
    return this.#sheet.drawn !== null && event.pointerType !== 'touch' &&
      (surround.scrollWidth > surround.clientWidth || surround.scrollHeight > surround.clientHeight)
  }

  /** @param {PointerEvent} event */
  #onPointerDown = (event) => {
    if (event.button !== 0 || !this.#draggable(event)) return
    event.preventDefault()
    this.#root.focus()
    this.#drag = { id: event.pointerId, x: event.clientX, y: event.clientY }
    const sheet = this.#sheet.sheetElement
    if (typeof sheet.setPointerCapture === 'function') sheet.setPointerCapture(event.pointerId)
    this.#root.dataset.dragging = ''
  }

  /** @param {PointerEvent} event */
  #onPointerMove = (event) => {
    const drag = this.#drag
    if (!drag) this.#root.toggleAttribute('data-draggable', this.#draggable(event))
    if (!drag || event.pointerId !== drag.id) return
    const [dx, dy] = [event.clientX - drag.x, event.clientY - drag.y]
    drag.x = event.clientX
    drag.y = event.clientY
    if (!this.pannable) {
      this.#sheet.element.scrollLeft -= dx
      this.#sheet.element.scrollTop -= dy
      return
    }
    const u = this.#sheet.unitsPerPixel()
    if (u && (dx || dy)) this.#sheet.moveWindow((plane) => plane.pan(-dx * u, -dy * u))
  }

  /** @param {PointerEvent} event */
  #onPointerUp = (event) => {
    if (!this.#drag || event.pointerId !== this.#drag.id) return
    this.#drag = null
    delete this.#root.dataset.dragging
  }

  /**
   * On a whiteboard a wheel moves the window, and with Ctrl or Cmd held (which
   * is also how a trackpad pinch arrives) zooms it about the pointer. On a fixed
   * page the wheel scrolls, and with Ctrl or Cmd held steps the scale a level
   * for every WHEEL_STEP_PX of travel, about the pointer.
   * @param {WheelEvent} event
   */
  #onWheel = (event) => {
    const zoom = event.ctrlKey || event.metaKey
    if (!this.pannable && !(zoom && this.#sheet.drawn !== null)) return
    event.preventDefault()
    const px = event.deltaMode === 1 ? WHEEL_LINE_PX : event.deltaMode === 2 ? this.#sheet.element.clientHeight : 1
    let [dx, dy] = [event.deltaX * px, event.deltaY * px]
    if (!this.pannable) {
      if (Math.sign(dy) !== Math.sign(this.#wheelTravel)) this.#wheelTravel = 0
      this.#wheelTravel += dy
      if (Math.abs(this.#wheelTravel) < WHEEL_STEP_PX) return
      this.stepScale(this.#wheelTravel < 0 ? 1 : -1, event.clientX, event.clientY)
      this.#wheelTravel = 0
      return
    }
    if (zoom) {
      this.#zoomAt(Math.exp(-dy * WHEEL_ZOOM), event.clientX, event.clientY)
      return
    }
    if (event.shiftKey && !dx) [dx, dy] = [dy, 0]
    const u = this.#sheet.unitsPerPixel()
    if (u && (dx || dy)) this.#sheet.moveWindow((plane) => plane.pan(dx * u, dy * u))
  }

  /**
   * WebKit's pinch: `scale` is the pinch's total since it began. On a whiteboard
   * it zooms the window with the fingers; on a fixed page it steps the scale a
   * level each time it grows or shrinks by PINCH_STEP since the last step.
   * @param {Event} event
   */
  #onGesture = (event) => {
    if (!this.pannable && this.#sheet.drawn === null) return
    event.preventDefault()
    const e = /** @type {any} */ (event)
    const scale = Number(e.scale) || 1
    if (event.type === 'gesturestart') {
      this.#gestureScale = scale
      return
    }
    const factor = scale / this.#gestureScale
    if (this.pannable) {
      this.#zoomAt(factor, Number(e.clientX), Number(e.clientY))
      this.#gestureScale = scale
    } else if (factor >= PINCH_STEP || factor <= 1 / PINCH_STEP) {
      this.stepScale(factor > 1 ? 1 : -1, Number(e.clientX), Number(e.clientY))
      this.#gestureScale = scale
    }
  }

  /** A right-click, or the menu key, anywhere in the note — a transcript's block
   *  included — asks the lens for its menu, and nothing else is offered.
   *  @param {MouseEvent} event */
  #onContextMenu = (event) => {
    event.preventDefault()
    event.stopPropagation()
    this.#host.onSurfaceEvent(this.contextMenuIntent(event, this.#root))
  }

  /** @param {number} factor @param {number} clientX @param {number} clientY */
  #zoomAt(factor, clientX, clientY) {
    const at = this.#sheet.planeAt(clientX, clientY)
    if (!at) {
      this.zoomBy(factor)
      return
    }
    this.#sheet.moveWindow((plane) => plane.zoomAbout(factor, at.x, at.y))
  }

  /** @param {string} tag @param {string} className @returns {HTMLElement} */
  #el(tag, className) {
    const el = document.createElement(tag)
    el.className = className
    return el
  }
}
