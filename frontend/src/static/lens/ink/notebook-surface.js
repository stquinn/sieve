// @ts-check
// The reader's surface of a Digital Note, in both of its lens's modes. It holds
// once what the reader is on — the page, the pager, the pages with unseen ink,
// the highest seq and stroke start heard, the device and whether the note is a
// diary — and shows the page through the ink-page kind's renderer, built over
// the note's provider, handed the host's InkPagePort and given the whole
// surface: in `page` its ink, which the renderer finds through the port by the
// page's own address and draws, pans and zooms on a sheet of its own, and in
// `transcript` its transcript, beside its ink while the page has room for both
// (InkPageRenderer.roomForBoth). It changes mode without being replaced
// (showMode), and the page's renderer with it, so its sheet stays attached and
// hearing the feed while the transcript is shown: a whiteboard's window, the
// size and a stroke under the pen are where they were on the way back, because
// nothing was taken down.
//
// A page turn is a new renderer. The surface carries across it what the reader
// set, the scale, and what the feed said, the page being written; in Page view
// the page turned from stays on screen over the page turned to until that is
// drawn. A renderer asks for its page no sooner than its ink is shown. Which
// page is shown, and on a whiteboard which part of the plane, is the reader's
// alone and is never moved by the tablet; it is handed to the next surface over
// the note as a ReaderView.
//
// The note's facts are the container's .meta (NotebookFacts) and its pages are its blocks. A
// right-click anywhere asks the lens for the lens's menu.
//
// Find walks every transcribed page. The whole result is held, so its count
// covers pages not shown; a page drawn, by the reader's hand or a step, is
// handed its marks. A step to a mark brings its page and the transcript in
// first, and a step forward from a mark not on screen shows that mark.

import { AbstractSurface, SurfaceEvent, SurfaceIntent } from '../abstract-surface.js'
import { InkChange } from '../../generated/bindings/sieve/sieve/notebook/models.js'
import { SieveBlock } from '../../contract/sieve-block.js'
import { Feature } from '../../generated/bindings/sieve/sieve/domain/models.js'
import { DrawnBlocks } from '../../renderers/drawn-blocks.js'
import { InkPageRenderer } from '../../renderers/ink-page-renderer.js'
import { InkSheet } from '../../renderers/ink-sheet.js'
import { NotebookFacts } from '../../renderers/notebook-facts.js'
import { REGION } from '../../renderers/block-renderer.js'
import { PageNames } from '../../renderers/page-names.js'
import { rendererStyles } from '../../renderers/renderer-style-registry.js'
import { SyncingPanel } from '../../renderers/syncing-panel.js'
import { VerticalScroll } from '../../renderers/vertical-scroll.js'
import { ButtonGroup, ToolbarButton, ToolbarLabel, ToolbarPlace, ToolbarSelect } from '../../renderers/toolbar-button.js'
import { MarkDelivery } from '../mark-delivery.js'
import { InkPlace } from './ink-place.js'
import { KeptInView } from './kept-in-view.js'
import { NotePager } from './note-pager.js'

/** @typedef {import('../../contract/ink-container-provider.js').InkContainerProvider} InkContainerProvider */
/** @typedef {import('../../contract/ink-container-provider.js').InkFeedEvent} InkFeedEvent */
/** @typedef {import('../../renderers/ink-renderer.js').InkWindow} InkWindow */
/** @typedef {import('../abstract-surface.js').SurfaceStats} SurfaceStats */
/** @typedef {import('../../renderers/ink-sheet.js').SheetScale} SheetScale */
/** @typedef {import('../../renderers/ink-sheet.js').PageEntry} PageEntry */
/** @typedef {import('../../contract/ink-container-provider.js').InkPageAnswer} InkPageAnswer */

/**
 * The reader's view of a note: the mode it was shown in, the page shown, where a
 * whiteboard's window was, how a fixed page was sized, the pages marked unseen,
 * and the highest log seq and stroke start every mark was decided against. A
 * surface handed one opens where it says and marks the pages that took ink
 * written after it.
 * @typedef {Readonly<{mode: string, page: string|null, window: import('../../renderers/ink-sheet.js').WindowPlacement|null,
 *   scale: SheetScale, unseen: ReadonlyArray<string>, seq: number, startMillis: number, inkBeside?: boolean}>} ReaderView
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
  .ink-page > .ink-page-block:hover,
  .ink-page > .ink-page-block:focus-within {
    margin: 0;
    border: none;
    border-radius: 0;
    box-shadow: none !important;
    background: none !important;
  }

  .ink-page .ink-page-block__body { overflow: visible; border-radius: 0; }

  .ink-page .ink-transcript { padding: 24px 24px 48px; }

  /* Beside the ink, the transcript's card sits in its half as the page sits in the surround. */
  .ink-page .ink-page-block[data-side-by-side] .ink-transcript { padding: 24px; }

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

  .ink-page--reader { position: relative; }

  .ink-page--reader > .ink-page-block[data-leaving] {
    position: absolute;
    inset: 0;
    z-index: 1;
  }

  .ink-page--reader[data-mode="page"] > .ink-notebook__empty {
    padding: 24px;
    background: none;
    font: inherit;
    color: var(--theme-muted);
    text-align: center;
  }

  .ink-page--reader[data-mode="page"] .ink-notebook__notice { margin: 48px auto; }
`

  /** @type {InkContainerProvider} */ #provider
  /** @type {NotebookSurfaceHost} */ #host
  /** @type {ReadonlyArray<PageEntry>} the note's pages, each its block's attrs and id, in order */ #pages = []
  /** @type {SheetScale} how a fixed page is sized, carried from page to page */ #scale
  /** @type {string|null} the page the tablet shows as written, as the feed last said */ #livePage = null
  /** @type {HTMLElement|null} the page turned from, kept over the page turned to until that is drawn */ #leaving = null
  /** @type {boolean} whether the pages may be transcribed, which builds each page's renderer able to */ #transcribes
  /** @type {import('../../contract/ink-container-provider.js').InkPagePort|null} handed to each page's renderer */ #inkPages
  /** @type {DrawnBlocks} what the page shown drew, by block id */ #drawn = new DrawnBlocks()
  /** @type {MarkDelivery} the find result, delivered to #drawn, and the reader's place in it */
  #find = new MarkDelivery(this.#drawn, Feature.FeatureFind, { bring: (blockId) => this.#bring(blockId) })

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
  /** @type {import('../../contract/lens-host.js').LensHost|null} */ #lensHost = null
  /** @type {InkPageRenderer|null} the renderer of the page shown */ #page = null
  /** @type {boolean} whether a page, or the note's having none, has been shown */ #painted = false
  /** @type {Set<string>} pages with ink not seen since it arrived */ #unseen = new Set()
  /** @type {boolean} whether the reader has a page's ink beside its transcript when there is room for both */ #inkBeside = true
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

  /**
   * @param {InkContainerProvider} provider the note's provider; its feed is heard
   *   from mount to unmount
   * @param {NotebookSurfaceHost} host
   * @param {{mode?: string, view?: ReaderView|null, transcribes?: boolean,
   *   inkPages?: import('../../contract/ink-container-provider.js').InkPagePort|null,
   *   lensHost?: import('../../contract/lens-host.js').LensHost|null}} [options]
   *   the mode shown first, where an earlier surface over the note left the
   *   reader, whether its pages may be transcribed, and the host's InkPagePort
   *   and LensHost, handed to each page's renderer
   */
  constructor(provider, host, options = {}) {
    super()
    this.#provider = provider
    this.#host = host
    this.#mode = options.mode === NotebookSurface.Mode.TRANSCRIPT ? NotebookSurface.Mode.TRANSCRIPT : NotebookSurface.Mode.PAGE
    this.#transcribes = options.transcribes === true
    this.#inkPages = options.inkPages || null
    this.#lensHost = options.lensHost || null
    rendererStyles.register(NotebookSurface)
    const view = options.view || null
    this.#scale = view && NotebookSurface.#isScale(view.scale) ? view.scale : NotebookSurface.Scale.PAGE
    if (view) {
      this.#inkBeside = view.inkBeside !== false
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
    this.#root.append(this.#empty)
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
    this.#endLeaving()
    const leaving = this.#scroller()
    if (leaving) this.#scroll[this.#mode] = { left: leaving.scrollLeft, top: leaving.scrollTop }
    this.#mode = mode
    if (this.#page) this.#page.setMode(this.#rendererMode())
    this.#layOut()
    if (this.#shown === null) this.#drawEmpty()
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
    if (feature === Feature.FeatureFind) this.#find.setResult(result)
  }

  /** @override @returns {{current: number, total: number}} */
  findPosition() { return this.#find.position() }

  /**
   * Moves to the next (+1) or previous (-1) find mark and brings it into view,
   * turning to its page and showing the transcript.
   * @override @param {number} delta @returns {{current: number, total: number}}
   */
  findStep(delta) {
    const position = this.#find.step(delta)
    this.#keepFound()
    return position
  }

  /** @override */
  showFindMark() {
    this.#find.showCurrent()
    this.#keepFound()
  }

  /** @override */
  findMarkShown() { return this.#find.currentRevealed }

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

  /** @returns {SheetScale} one of NotebookSurface.Scale or InkSheet.LEVELS */
  get scale() { return this.#page ? this.#page.scale : this.#scale }

  /** @returns {string|null} the Live view mirroring this note while it is live; null when it is not */
  get liveView() { return this.#liveView }

  /** @returns {boolean} whether the page shown is drawn through a window the reader can move */
  get pannable() { return !!this.#page && this.#page.pannable }

  /** @returns {boolean} whether the ink is shown: in Page view, and beside the transcript (InkPageRenderer.sideBySide) */
  get inkShown() { return this.#page ? this.#page.inkShown : this.#mode === NotebookSurface.Mode.PAGE }

  /** @returns {boolean} whether the transcript, when shown, is shown beside the ink (InkPageRenderer.roomForBoth) */
  get roomForBoth() { return !!this.#page && this.#page.roomForBoth }

  /** @returns {boolean} whether the reader has a page's ink beside its transcript when there is room for both */
  get inkBeside() { return this.#inkBeside }

  /** Shows a page's ink beside its transcript when there is room for both, or the transcript alone,
   *  for every page of the note. @param {boolean} on */
  setInkBeside(on) {
    this.#inkBeside = on
    if (this.#page) this.#page.setInkBeside(on)
  }

  /** @returns {InkWindow|null} the part of the plane shown; null for a fixed page */
  get window() { return this.#page ? this.#page.window : null }

  /** @returns {ReadonlySet<string>} the pages marked as holding ink not yet seen */
  get unseenPages() { return this.#unseen }

  /** @returns {boolean} whether some page of the note has a transcript */
  get anyTranscript() {
    return this.#pages.some((p) => typeof (/** @type {any} */ (p)).transcript_key === 'string' && (/** @type {any} */ (p)).transcript_key !== '')
  }

  /**
   * The page shown's control `id` as it stands now (InkPageRenderer.control); null while no page is.
   * The surface claims the page's header, so the lens draws Transcribe and New document from these.
   * @param {string} id an InkPageRenderer.Control member
   * @returns {import('../../renderers/ink-page-renderer.js').PageControl|null}
   */
  pageControl(id) { return this.#page ? this.#page.control(id) : null }

  /** @override @returns {Readonly<import('../document-editor/selection-model.js').RawSelectionDescriptor>} the page shown */
  feedSelection() {
    return InkPlace.describe(this.#mode, this.#names, this.#pages, this.#index(), this.#provider.getUuid())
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
      : this.#isUnbounded(this.#shown) ? 'Whiteboard'
        : this.#names.place(this.#pages, index)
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
    const count = this.#page ? this.#page.strokeCount : 0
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
   * whiteboard of one page); while the ink is shown also that the template is
   * unknown, and in the middle the scale on a fixed page or the window on a
   * whiteboard, then expand while the page offers it. The window's buttons and expand are the
   * page renderer's controls (InkPageRenderer.control), drawn as toolbar buttons.
   * @returns {ButtonGroup[]}
   */
  toolbarContents() {
    const whiteboard = this.#isUnbounded(this.#shown)
    /** @type {ButtonGroup[]} */
    const groups = []
    if (!(whiteboard && this.#pages.length === 1)) groups.push(this.#pager.group(this.#pages, this.#shown, this.#unseen))
    if (!this.inkShown) return groups
    if (this.#page && this.#page.unknownTemplate) {
      groups.push(new ButtonGroup([new ToolbarLabel({ id: 'tb-ink-notice', className: 'tb-notice', text: () => 'Unknown template, drawn blank' })]))
    }
    groups.push(whiteboard ? this.#windowGroup() : this.#scaleGroup())
    return groups
  }

  /** @returns {ButtonGroup} the scale drop-down, the scale in force chosen, then expand */
  #scaleGroup() {
    return new ButtonGroup([new ToolbarSelect({
      id: 'tb-scale', title: 'Size',
      options: NotebookSurface.SCALES.map((choice) => ({ value: String(choice.scale), label: choice.label })),
      value: () => String(this.scale),
      onChange: (value) => this.setScale(/^\d+$/.test(value) ? Number(value) : value),
    }), ...this.#expandButton()], { label: 'Size', place: ToolbarPlace.MIDDLE })
  }

  /** @returns {ButtonGroup} a whiteboard's zoom and framing, then expand: Fit all pressed while the window
   *  follows the ink, 100% while the reader's window is at it */
  #windowGroup() {
    const C = InkPageRenderer.Control
    return new ButtonGroup([
      this.#controlButton(C.ZOOM_OUT, 'tb-zoom-out'),
      this.#controlButton(C.ZOOM_IN, 'tb-zoom-in'),
      this.#controlButton(C.ZOOM, 'tb-zoom-actual', '100%'),
      this.#controlButton(C.FIT, 'tb-zoom-fit'),
      ...this.#expandButton(),
    ], { label: 'Window', place: ToolbarPlace.MIDDLE })
  }

  /** @returns {ToolbarButton[]} expand, while the page shown offers it */
  #expandButton() {
    const page = this.#page
    return page && page.control(InkPageRenderer.Control.EXPAND).offered ? [this.#controlButton(InkPageRenderer.Control.EXPAND, 'tb-expand')] : []
  }

  /**
   * The page shown's control `control` as a toolbar button: its label (or `text`), its title, pressed
   * as it is, pressing it as the page does.
   * @param {string} control an InkPageRenderer.Control member @param {string} id the button's id
   * @param {string} [text] what the button says in place of the control's label
   * @returns {ToolbarButton}
   */
  #controlButton(control, id, text) {
    const now = () => (this.#page ? this.#page.control(control) : null)
    const at = now()
    return new ToolbarButton({
      id, text: text ?? (at ? at.label : ''), title: at ? at.title : '',
      active: () => !!now()?.pressed, onClick: () => { now()?.act() },
    })
  }

  /**
   * Where the reader is, for the next surface over the note.
   * @returns {ReaderView}
   */
  viewState() {
    const page = this.#page
    const handed = this.#handed
    return Object.freeze({
      mode: this.#mode,
      inkBeside: this.#inkBeside,
      page: this.#shown ?? (handed ? handed.page : null),
      window: page && page.inkDrawn ? page.placement : (handed && handed.page === this.#shown ? handed.window : null),
      scale: this.scale,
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
    this.#root.addEventListener('pointerdown', this.#onPointerDown)
    this.#root.addEventListener('keydown', this.#onKeyDown)
    this.#root.addEventListener('contextmenu', this.#onContextMenu)
    rootEl.appendChild(this.#root)
    this.#mounted = true
    this.#provider.subscribeFeed(this)
  }

  /** Stops hearing the feed, takes the page's renderer down, which drops every
   *  pending frame, timer and load, and removes the DOM. */
  unmount() {
    this.#provider.unsubscribeFeed(this)
    this.#mounted = false
    this.#syncAsk++
    this.#dropPage()
    this.#endLeaving()
    this.#find.destroy()
    this.#root.removeEventListener('pointerdown', this.#onPointerDown)
    this.#root.removeEventListener('keydown', this.#onKeyDown)
    this.#root.removeEventListener('contextmenu', this.#onContextMenu)
    this.#root.remove()
  }

  /**
   * The note changed. The page shown is redrawn by its renderer when its own
   * block is among those changed; another page is shown only when the page
   * shown has gone, and the renderer draws its ink again only when what the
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
    if (page) page.showInk()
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
    const pages = this.#pages
    const revealing = this.#revealing
    const seeking = this.#seeking
    this.#revealing = null
    this.#seeking = ''
    if (!this.#painted && this.#indexOf(revealing) >= 0) {
      this.#sought = seeking
      return revealing
    }
    if (this.#indexOf(this.#shown) >= 0) return this.#shown
    const handed = this.#handed ? this.#handed.page : null
    if (!this.#painted && this.#indexOf(handed) >= 0) return handed
    const at = this.#shown === null ? this.#names.startOf(pages, this.#diary) : Math.min(Math.max(index, 0), pages.length - 1)
    return at >= 0 ? pages[at].id : null
  }

  flushPending() {}

  /** Puts the keyboard on the note. */
  focusEditor() { this.#root.focus() }

  /**
   * One event of the note's feed, heard in either mode: what it says of the
   * note. What it draws on the page shown, the page's renderer hears itself.
   * @param {InkFeedEvent} event
   */
  onFeed(event) {
    if (!this.#mounted) return
    switch (event.change) {
      case InkChange.InkStrokeAdded:
      case InkChange.InkStrokeRemoved:
        this.#heard(event.seq, event.change === InkChange.InkStrokeAdded ? [event.stroke] : [])
        if (event.pageId !== this.#shown) {
          this.#unseen.add(event.pageId)
          this.#toolbarChanged()
        }
        break
      case InkChange.InkLivePage:
        this.#livePage = event.live ? event.pageId : null
        this.#liveView = event.live && event.view ? event.view : null
        this.#toolbarChanged()
        break
      case InkChange.InkLogRestarted:
        this.#unseen.clear()
        this.#heardSeq = 0
        if (this.#shown !== null) break
        if (this.#pages.length) this.#show(this.#pages[this.#names.startOf(this.#pages, this.#diary)].id)
        else if (this.#mode === NotebookSurface.Mode.PAGE) this.#drawEmpty()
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
    if (this.#indexOf(pageId) < 0) return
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
    const pages = this.#pages
    const index = this.#index()
    const to = Math.min(Math.max(index + delta, 0), pages.length - 1)
    if (to < 0 || to === index) return
    this.#show(pages[to].id)
  }

  /** Shows the first page with unseen ink after the shown one, from the start
   *  again past the last. Does nothing while no page has any. */
  showNextUnseen() {
    const pages = this.#pages
    const from = this.#index()
    for (let i = 1; i <= pages.length; i++) {
      const page = pages[(from + i) % pages.length]
      if (this.#unseen.has(page.id)) {
        this.#show(page.id)
        return
      }
    }
  }

  /** Has the page shown transcribed if it has never been. */
  transcribeIfUntranscribed() {
    if (this.#page && this.#page.status === '') this.#page.retry()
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
    return (this.#page ? this.#page.copyPage() : Promise.resolve(false)).then(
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
    if (!NotebookSurface.#isScale(scale) || scale === this.scale) return
    this.#scale = scale
    if (this.#page) this.#page.scale = scale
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
    return !!this.#page && this.#page.stepScale(direction, clientX, clientY)
  }

  /**
   * Moves a whiteboard's window by fractions of its own size.
   * @param {number} fx @param {number} fy
   * @returns {boolean} false when the page shown is not a whiteboard
   */
  panBy(fx, fy) { return !!this.#page && this.#page.panBy(fx, fy) }

  /**
   * Zooms a whiteboard's window about its centre, within its limits.
   * @param {number} factor above 1 zooms in
   * @returns {boolean} false when the page shown is not a whiteboard
   */
  zoomBy(factor) { return !!this.#page && this.#page.zoomBy(factor) }

  /** Zooms a whiteboard's window about its centre to one grid unit per CSS
   *  pixel. @returns {boolean} false when not a whiteboard or not laid out */
  showActualSize() { return !!this.#page && this.#page.showActualSize() }

  /** Frames all of a whiteboard's ink, and goes on framing it until the reader moves
   *  the window. @returns {boolean} false when the page shown is not a whiteboard */
  fitAll() { return !!this.#page && this.#page.fitAll() }

  /** Reads the note's facts from the container's .meta and its pages from its blocks.
   *  @param {InkContainerProvider} provider */
  #read(provider) {
    const facts = new NotebookFacts(provider.getMeta())
    this.#pages = provider.getOrder()
      .map((id) => provider.getBlock(id))
      .filter((b) => b && b.kind === 'ink-page')
      .map((b) => ({ ...(/** @type {any} */ (b).attrs || {}), id: /** @type {any} */ (b).id }))
    this.#diary = facts.isDiary
    this.#device = facts.device
  }

  /** @param {string|null} pageId @returns {number} -1 for a page the note does not list */
  #indexOf(pageId) {
    return pageId === null ? -1 : this.#pages.findIndex((p) => p.id === pageId)
  }

  /** @param {string|null} pageId @returns {boolean} whether the note lists it as a whiteboard */
  #isUnbounded(pageId) {
    const entry = this.#pages[this.#indexOf(pageId)]
    return !!entry && entry.bounds === 'unbounded'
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

  /** Shows the transcript, through the lens so the mode is recorded, and turns to the page whose
   *  transcript holds `blockId`. The transcript comes first, so the page turned to is built showing
   *  it and asks for no ink. @param {string} blockId */
  #bring(blockId) {
    const page = this.#pageOf(blockId)
    if (this.#mode !== NotebookSurface.Mode.TRANSCRIPT) this.#host.setMode(NotebookSurface.Mode.TRANSCRIPT)
    if (page !== null && page !== this.#shown) this.#show(page)
  }

  /** @returns {number} the index of the page shown; -1 when none is */
  #index() { return this.#indexOf(this.#shown) }

  /**
   * Shows the page `pageId`, in a new renderer when it is another page or
   * `again`; with no page, says so.
   * @param {string|null} pageId @param {boolean} [again]
   */
  #show(pageId, again = false) {
    this.#painted = true
    if (pageId !== null) this.#unseen.delete(pageId)
    if (pageId !== this.#shown || again || (pageId !== null && !this.#page)) {
      if (pageId !== this.#shown) delete this.#scroll[NotebookSurface.Mode.TRANSCRIPT]
      this.#dropPage(pageId !== null)
      this.#shown = pageId
      const block = pageId === null ? null : this.#blockOf(pageId)
      if (block) this.#page = this.#build(block)
      if (!this.#page) this.#endLeaving()
    } else if (this.#page) {
      this.#page.showInk()
    }
    this.#layOut()
    if (pageId === null) this.#drawEmpty()
    const sought = this.#sought
    this.#sought = ''
    if (sought) this.#seek(sought)
    this.#toolbarChanged()
    this.#measured()
  }

  /**
   * The renderer of the page shown, given the surface whole: in the mode shown,
   * at the scale carried, on the page the tablet is writing, and, for the page
   * of the view handed over, opening a whiteboard where that view left it.
   * @param {SieveBlock} block @returns {InkPageRenderer}
   */
  #build(block) {
    const restored = this.#restored
    const page = new InkPageRenderer(block, this.#provider, NotebookSurface.#claimHeader, {
      readOnly: !this.#transcribes,
      drawnBlocks: this.#drawn,
      inkPages: this.#inkPages,
      lensHost: this.#lensHost,
      mode: this.#rendererMode(),
      wholeSurface: true,
      inkBeside: this.#inkBeside,
      scale: this.#scale,
      window: restored && restored.page === block.id ? restored.window : null,
      livePage: this.#livePage,
      inkHost: {
        onSheetChanged: () => this.#sheetChanged(page),
        onZoomChanged: () => this.#measured(),
        onAnswered: (answer) => this.#answered(page, answer),
      },
    })
    const pageId = block.id
    page.onNewDocument = () => this.#provider.newDocumentFromTranscript(pageId).then((uuid) => {
      this.#host.onSurfaceEvent({ type: SurfaceIntent.OPEN_CONTAINER, uuid })
    })
    page.onMakingChanged = () => this.#toolbarChanged()
    this.#root.insertBefore(page.render(), this.#empty)
    return page
  }

  /** Takes a page's header over and hides it: the toolbar holds what it would, and the transcript's
   *  Transcribe and New document (pageControl). The renderer's
   *  handleBuild. @param {import('../../renderers/block-renderer.js').BlockRenderer} _renderer
   *  @param {string} region @param {HTMLElement} container @returns {boolean} */
  static #claimHeader(_renderer, region, container) {
    if (region !== REGION.HEADER) return true
    container.hidden = true
    return false
  }

  /**
   * Takes the renderer of the page shown down, carrying its scale. With `cover`,
   * in Page view, a page whose ink is drawn stays on screen over the page turned
   * to until that is drawn (#endLeaving).
   * @param {boolean} [cover]
   */
  #dropPage(cover = false) {
    const page = this.#page
    this.#page = null
    this.#kept.release()
    if (!page) return
    this.#scale = page.scale
    const covers = cover && this.#mode === NotebookSurface.Mode.PAGE && page.inkDrawn
    page.destroy()
    const root = page.root
    if (!root) return
    if (!covers) {
      root.remove()
      return
    }
    this.#endLeaving()
    root.dataset.leaving = ''
    this.#leaving = root
  }

  /** Takes the page turned from off the screen. */
  #endLeaving() {
    if (this.#leaving) this.#leaving.remove()
    this.#leaving = null
  }

  /** Says, in place of a page, that the note has no page, or that it is syncing. */
  #drawEmpty() {
    this.#syncing.element.hidden = true
    this.#emptyNotice.hidden = false
    const ask = ++this.#syncAsk
    this.#provider.noteSyncing().then((syncing) => {
      if (!syncing || ask !== this.#syncAsk || !this.#mounted) return
      this.#emptyNotice.hidden = true
      this.#syncing.element.hidden = false
    })
  }

  /** Shows what the mode shows: the page's renderer, or with no page the empty notice. */
  #layOut() {
    this.#root.dataset.mode = this.#mode
    this.#empty.hidden = this.#page !== null
  }

  /** @returns {string} the renderer's mode for the mode shown */
  #rendererMode() {
    return this.#mode === NotebookSurface.Mode.PAGE ? InkPageRenderer.MODE.INK : InkPageRenderer.MODE.TRANSCRIPT
  }

  /** @returns {HTMLElement|null} what scrolls in the mode shown */
  #scroller() {
    if (!this.#page) return null
    return this.#mode === NotebookSurface.Mode.PAGE ? this.#page.inkElement : this.#page.transcriptElement
  }

  /**
   * The page shown drew an answer, which ends a page turn. The first after a
   * ReaderView was handed over, when the log has moved past the seq the view was
   * decided against, marks every other page holding a stroke begun after the
   * latest stroke start it had heard.
   * @param {InkPageRenderer} page @param {InkPageAnswer} answer
   */
  #answered(page, answer) {
    this.#endLeaving()
    const restored = this.#restored
    this.#restored = null
    this.#heard(answer.seq, [{ startMillis: page.newestStart }])
    if (!restored || answer.seq <= restored.seq) return
    for (const other of this.#pages) {
      if (other.id === page.id || this.#unseen.has(other.id)) continue
      this.#provider.loadPage(other.id).then((loaded) => {
        if (!this.#mounted) return
        const strokes = loaded.page ? loaded.page.strokes : []
        this.#heard(loaded.seq, strokes)
        if (other.id === this.#shown || !strokes.some((s) => s.startMillis > restored.startMillis)) return
        this.#unseen.add(other.id)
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

  /** What `page` draws changed; once it waits on no answer, a page turn to it has ended.
   *  @param {InkPageRenderer} page */
  #sheetChanged(page) {
    if (!page.inkLoading) this.#endLeaving()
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

  /** A press on the page's ink puts the keyboard on the note. @param {PointerEvent} event */
  #onPointerDown = (event) => {
    const target = /** @type {Element} */ (event.target)
    const ink = this.#page ? this.#page.inkElement : null
    if (event.button === 0 && ink && target && ink.contains(target)) this.#root.focus()
  }

  /** @param {KeyboardEvent} event */
  #onKeyDown = (event) => {
    if (this.#host.claimKey(event)) event.preventDefault()
  }

  /** A right-click, or the menu key, anywhere in the note — a transcript's block
   *  included — asks the lens for its menu, and nothing else is offered.
   *  @param {MouseEvent} event */
  #onContextMenu = (event) => {
    event.preventDefault()
    event.stopPropagation()
    this.#host.onSurfaceEvent(this.contextMenuIntent(event, this.#root))
  }

  /** @param {string} tag @param {string} className @returns {HTMLElement} */
  #el(tag, className) {
    const el = document.createElement(tag)
    el.className = className
    return el
  }
}
