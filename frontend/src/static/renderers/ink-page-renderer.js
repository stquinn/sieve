// @ts-check
// InkPageRenderer — the ink-page kind's look-and-feel: one page, shown one of
// two ways, under a header holding the page's name and its controls.
//
//   ink        — the page's ink. A page whose block names its `origin`, its
//                own address in its notebook, drawn by a renderer handed the
//                host's InkPagePort (`inkPages`), is drawn on an InkSheet of
//                its own through the link the port gives for that address: the
//                renderer hears the notebook's feed from the link's `ready` to
//                destroy(), asks for the page the first time its ink is shown
//                once it is ready, and pans and zooms the sheet. A page with no
//                `origin`, a page made from an image, draws its `image` on an
//                InkSheet of its own with no link (InkSheet.showImage), zoomed,
//                moved, capped and remembered as a fixed page is; nothing is
//                asked of it. A page naming an origin with no port, and one
//                whose link is lost before its ink is drawn, shows its `image`
//                plainly. With no image either says the page has not been
//                drawn. A link lost once the ink is drawn leaves it drawn and
//                no longer followed.
//   transcript — the page's transcript, on a card of a reading measure centred
//                in the side: a heading saying what the page is (heading),
//                then a bar that says what state its transcription is in
//                (status) and what a New document under way came to, then the
//                blocks, drawn read-only through QuestionListView. The heading
//                is no block of the transcript.
//
// With room for both (SIDE_BY_SIDE_PX across the body), in any host,
// a page showing its transcript shows its ink beside it (sideBySide), the ink
// on the left; narrower it shows one or the other. What the reader chooses to
// have shown is one of SHOW (show(), showing): with room for both, the
// transcript alone too. Which of the two the transcript mode is (inkBeside) is
// remembered with the mode, and a host given the whole surface carries it from
// page to page (`inkBeside`).
//
// A page drawn from a container other than its notebook is a copy of the page,
// and has its link as its source once the link is ready. Its transcript, tags, name,
// image and drawing (CACHED) and its job's state and error (LIVE) are what the
// notebook holds of the page, taken from the link when it is ready and each
// time it tells them changed; Transcribe runs the page's job in the notebook the
// link names, through the LensHost's editor (BlockJob),
// offered while the notebook can transcribe. The copy's block is a cache of the
// CACHED attrs: each time the source is taken and the block's differ from it,
// or the block holds a job's state or error, one write on the host's editor
// puts the source's CACHED attrs in the block and clears its status and error
// (#cache). The transcript differs when its key does, or when the source holds
// none and the block one. The source is taken, the block written, and only
// then is the page drawn, from the source, so once the link is ready the stale
// copy is never shown; the block's echo of the write holds what the source
// says, and neither writes nor redraws the transcript. A read-only page and one
// with no provider write nothing. A link lost after it was ready leaves what
// the source last said, and offers no Transcribe. A page in its own notebook,
// one with no ready link, and one whose link was lost before it was ready read
// their block and ask their provider.
//
// The header's title says what the page is (title): while the page's link
// answers, its notebook's name and the page's place in it as the notebook's
// pager words a place (PageNames.place), following the notebook as the link
// tells it changed; otherwise the block's `name`. The transcript's heading says
// it of the page alone: its name, a date name spelled as a long date
// (PageNames.spelled), else its place while the link answers.
//
// Its controls are its own functions, described once (control(), Control):
// zoom out, the zoom readout, zoom in, Fit, Page / Transcript, Open in notebook,
// expand, Transcribe (retry(), the base's verb) and, when the host set
// onNewDocument, New document, each with what it says, whether it is offered,
// pressed or disabled now, and what pressing it does. Where they are drawn is
// the host's: a host that claims the header (handleBuild) draws them, all of
// them, where it likes from the same descriptions; otherwise the header draws
// the first seven beside the title, zoom and Fit only while the ink is shown
// and drawn, Open in notebook while the page names its origin and a host hears
// its open (onOpen), expand while there is ink drawn or an image, and the
// transcript's bar draws Transcribe and New document while they are offered.
// Opening the page in its notebook is the host's: the renderer hands its open
// listeners the page's `origin`, unread.
//
// The mode changes how the page is read and nothing of the page, so the toggle
// is live on a read-only page too. Until a reader (the toggle) or a host
// (setMode) chooses one, the page shows its transcript while it has one and its
// ink otherwise, so a page transcribed while it is on screen turns to its
// transcript; a chosen mode holds through every update and every change of
// width. A find match revealed in the transcript of a page showing its ink
// shows the transcript while it is current.
//
// A page not given the whole surface keeps how it was left in its block's
// `view` attr (PageView): the mode chosen, and a fixed page's scale and scroll
// or a whiteboard's window. It opens as its view says, and with none at its
// defaults: a fixed page whole within its frame, a whiteboard framing its ink.
// The view is written on the host's editor when a gesture ends (a run of the
// wheel settling, a drag or pinch released, a control pressed, the mode
// chosen), and only when it changed; a read-only page, or one with no provider,
// keeps it for its own life and writes nothing (BlockRenderer._pushAttrs). A
// host that gives the page its whole surface carries the view itself, through
// the options, and the page neither reads nor writes one.
//
// A renderer is of one page: turning the page is a new renderer, and an update
// of this page redraws the header and the image, the transcript side only when
// what it draws changed, and the ink only when what the drawing depends on
// changed or it is not drawn. Without the right to change the page the host builds it read-only,
// which leaves no Transcribe button and leaves retry() what BlockRenderer.retry
// allows a read-only block. The renderer knows
// the page alone, never where it is held.
//
// Who owns plain scrolling is the host's to say. A host that gives the page its
// whole surface (`wholeSurface`) has a plain wheel and drag move the page: a
// whiteboard's window always, a fixed page's scroll when it is larger than its
// surround. Otherwise the page is one block among others, and only Ctrl or Cmd
// with the wheel or a drag moves it, so what holds it scrolls; its sheet is
// fitted to the block's width and capped in height at 60vh. Ctrl or Cmd with the
// wheel, and a pinch, zoom a whiteboard about the pointer and step a fixed
// page's scale (InkSheet.LEVELS) in either.

import { BlockRenderer, REGION } from './block-renderer.js'
import { BlockJob } from './block-job.js'
import { QuestionListView } from './question-list-view.js'
import { ActionStatus } from './action-status.js'
import { resolveImageSrc } from './asset-urls.js'
import { registerBlockRenderer } from './block-kinds.js'
import { AdvancedHeaderProvider, HeaderBar, expandButton, segmentedToggle } from './header-bar.js'
import { DrawnBlocks } from './drawn-blocks.js'
import { AiBlockRenderer } from './ai-block-renderer.js'
import { InkSheet } from './ink-sheet.js'
import { INK_RULES } from './ink-renderer.js'
import { NotebookFacts } from './notebook-facts.js'
import { PageNames } from './page-names.js'
import { InkChange } from '../generated/bindings/sieve/sieve/notebook/models.js'
import { BlockStatus } from '../generated/bindings/sieve/sieve/domain/models.js'

/** @typedef {import('../contract/sieve-block.js').SieveBlock} SieveBlock */
/** @typedef {import('../contract/ink-container-provider.js').InkPageLink} InkPageLink */
/** @typedef {import('../contract/ink-container-provider.js').InkFeedEvent} InkFeedEvent */
/** @typedef {import('./ink-sheet.js').InkSheetHost} InkSheetHost */
/** @typedef {import('./ink-sheet.js').SheetScale} SheetScale */
/** @typedef {import('./ink-sheet.js').WindowPlacement} WindowPlacement */
/** @typedef {import('./ink-renderer.js').InkWindow} InkWindow */

/**
 * What a host may say of a page beyond BlockRenderer's RenderOptions: the mode it is
 * shown in first, whether it has the host's whole surface, the scale a fixed
 * page is sized at first (Fit page with the whole surface, else Fit width),
 * where a whiteboard's window opens until the page is first answered, the page
 * the tablet shows as written, and what the host hears of the ink: what its
 * sheet hears (InkSheetHost), a step of the scale by the reader's wheel or
 * pinch, and the sheet given up for the page's image, among it as onSheetChanged.
 * @typedef {import('./block-renderer.js').RenderOptions & {mode?: string,
 *   wholeSurface?: boolean, inkBeside?: boolean, scale?: SheetScale, window?: WindowPlacement|null, livePage?: string|null,
 *   inkHost?: Partial<InkSheetHost>}} InkPageOptions
 */
/** @typedef {import('./question-list.js').QuestionElement} QuestionElement */
/** @typedef {import('./drawn-blocks.js').MarkDrawer} MarkDrawer */
/** @typedef {import('../contract/container-update-listener.js').SieveTextMark} SieveTextMark */

/**
 * One choice of a control that holds one of several values.
 * @typedef {Readonly<{value: string, label: string, tone?: 'accent'|'green', disabled?: boolean}>} ControlChoice
 */

/**
 * One of a page's controls as it stands now: what it says, its tooltip, whether
 * the page offers it now, whether it is pressed or disabled, and what pressing it
 * does. A control holding one of several values (the mode) also lists them,
 * says which it holds and chooses one. Pressing a control the page does not
 * offer now changes nothing that could not be changed.
 * @typedef {Readonly<{id: string, label: string, title: string, offered: boolean, pressed: boolean,
 *   disabled: boolean, act: () => void, choices?: ReadonlyArray<ControlChoice>, value?: string,
 *   choose?: (value: string) => void}>} PageControl
 */

/**
 * What a page asks its host to open: its own address in its notebook, which is
 * no file.
 * @typedef {Readonly<{uri: string, file: false}>} PageOpenTarget
 */

/**
 * How a page outside its notebook was left, as its block's `view` attr holds it:
 * the mode a reader or host chose, and `beside` false when the reader has the transcript alone where
 * there is room for the ink beside it; a fixed page's scale and, when it was
 * scrolled, its scroll as fractions of how far it can scroll each way; a
 * whiteboard's window, fitting or placed by hand. A key is absent when there is
 * nothing to keep of it.
 * @typedef {Readonly<{mode?: string, beside?: boolean, scale?: SheetScale, scroll?: Readonly<{x: number, y: number}>,
 *   window?: WindowPlacement}>} PageView
 */

/** Zoom per pixel of wheel travel with Ctrl or Cmd held: a factor of exp(-deltaY · this). */
const WHEEL_ZOOM = 0.002

/** Pixels of wheel travel, with Ctrl or Cmd held, that step a fixed page one level. */
const WHEEL_STEP_PX = 40

/** The pinch, as a factor of its scale since the last step, that steps a fixed page one level. */
const PINCH_STEP = 1.2

/** CSS pixels a wheel event counts per line when it reports lines. */
const WHEEL_LINE_PX = 16

/** The zoom factor of one press of zoom in on a whiteboard; zoom out is its inverse. */
const ZOOM_STEP = 1.25

/** How long after the last wheel event a run of the wheel has settled, in milliseconds. */
const WHEEL_SETTLE_MS = 400

/**
 * A block of a page's transcript as the lens's DrawnBlocks holds it: the
 * drawer of that block, standing in for it, which tells the page when one of
 * the block's marks is shown as current, before the block shows it, and when
 * the block's marks are taken away.
 * @implements {MarkDrawer}
 */
class TranscriptBlockDrawer {
  /** @type {MarkDrawer} */ #drawer
  /** @type {string} */ #id
  /** @type {{shown: (id: string, index: number|null, reveal: boolean) => void, cleared: (id: string) => void}} */ #page

  /**
   * @param {string} id the block's id @param {MarkDrawer} drawer what drew it
   * @param {{shown: (id: string, index: number|null, reveal: boolean) => void, cleared: (id: string) => void}} page
   */
  constructor(id, drawer, page) {
    this.#id = id
    this.#drawer = drawer
    this.#page = page
  }

  /** @returns {MarkDrawer} what drew the block */
  get drawer() { return this.#drawer }

  /** @param {string} feature @param {ReadonlyArray<SieveTextMark>} marks */
  setTextMarks(feature, marks) {
    this.#drawer.setTextMarks(feature, marks)
    if (!marks.length) this.#page.cleared(this.#id)
  }

  /** @param {string} feature @param {number|null} index @param {boolean} reveal */
  showCurrentMark(feature, index, reveal) {
    this.#page.shown(this.#id, index, reveal)
    this.#drawer.showCurrentMark(feature, index, reveal)
  }

  /** @returns {string} */
  get markedText() { return String(this.#drawer.markedText || '') }
}

/** The header of a page: its title, then the controls it offers: zoom out, the readout, zoom in and
 *  Fit as one group, the mode toggle, Open in notebook, and expand. */
class InkPageHeader extends AdvancedHeaderProvider {
  /** @param {Record<string, any>} _attrs @param {InkPageRenderer} r @returns {HTMLElement[]} */
  left(_attrs, r) { return HeaderBar.titleText(r.title, 'ink-page-block__title') }

  /** @param {Record<string, any>} _attrs @param {InkPageRenderer} r @returns {HTMLElement[]} */
  right(_attrs, r) {
    const C = InkPageRenderer.Control
    /** @type {HTMLElement[]} */
    const els = []
    const zoom = [C.ZOOM_OUT, C.ZOOM, C.ZOOM_IN, C.FIT].map((id) => r.control(id)).filter((c) => c.offered)
    if (zoom.length) {
      const group = document.createElement('div')
      group.className = 'ink-page-block__zoom'
      group.append(...zoom.map((c) => HeaderBar.button({
        label: c.label, title: c.title, pressed: c.pressed, disabled: c.disabled, className: 'ink-page-block__control', onPress: c.act,
      })))
      els.push(group)
    }
    const mode = r.control(C.MODE)
    els.push(segmentedToggle([...(mode.choices || [])], String(mode.value), (value) => { if (mode.choose) mode.choose(value) }))
    const open = r.control(C.OPEN)
    if (open.offered) els.push(HeaderBar.button({ label: open.label, title: open.title, className: 'ink-page-block__control', onPress: open.act }))
    const expand = r.control(C.EXPAND)
    if (expand.offered) els.push(expandButton(expand.label, expand.act))
    return els
  }
}

export class InkPageRenderer extends BlockRenderer {
  static rootClass = 'sieve-block sieve-block--ink-page ink-page-block'

  /** The two ways a page is shown. */
  static MODE = Object.freeze({ INK: 'ink', TRANSCRIPT: 'transcript' })

  /** What a reader chooses to have shown (showing, show()): the ink, the transcript, or the two
   *  side by side, which is the transcript mode with the ink beside it (inkBeside) and is chosen
   *  only while there is room for both (roomForBoth). */
  static SHOW = Object.freeze({ INK: 'ink', BESIDE: 'beside', TRANSCRIPT: 'transcript' })

  /**
   * The state of a page's transcription; '' for a page never transcribed and
   * not being transcribed. It is read from the page's job status and whether it
   * has a transcript (`transcript_key`): DISPATCHED is RUNNING, ERROR and
   * TIMEOUT FAILED, PENDING or STOPPED with a transcript STALE, and COMPLETE,
   * which a page with no status is, READY with a transcript.
   */
  static Status = Object.freeze({ READY: 'ready', STALE: 'stale', RUNNING: 'running', FAILED: 'failed' })

  /** The page's controls (control()): those a header draws, in its order, then the transcript's. */
  static Control = Object.freeze({
    ZOOM_OUT: 'zoom-out', ZOOM: 'zoom', ZOOM_IN: 'zoom-in', FIT: 'fit', MODE: 'mode', OPEN: 'open', EXPAND: 'expand',
    TRANSCRIBE: 'transcribe', NEW_DOCUMENT: 'new-document',
  })

  /** The width of the body, in CSS pixels, from which a page given the whole surface shows its
   *  transcript beside its ink: the ink at a usable width and the transcript's reading measure. */
  static SIDE_BY_SIDE_PX = 1080

  /** What the transcript side says. */
  static Words = Object.freeze({
    PAGE: 'Page',
    TRANSCRIPT: 'Transcript',
    UNDRAWN: 'This page has not been drawn yet.',
    INVITE: 'This page has not been transcribed yet. Transcribing it turns the handwriting into text and the sketches into diagrams.',
    NONE: 'This page has no transcript.',
    RUNNING: 'Transcribing this page…',
    STALE: 'This page has changed since it was transcribed.',
    TRANSCRIBE: 'Transcribe this page',
    TRANSCRIBE_AGAIN: 'Transcribe again',
    TRY_AGAIN: 'Try again',
    TRANSCRIBE_TITLE: 'Transcribe this page as text and diagrams',
    REPLAY: 'Replay',
    NEW_DOCUMENT: 'New document',
    NEW_DOCUMENT_TITLE: 'Make an ordinary document from this transcript',
    MAKING: 'Making a document…',
    NOT_MADE: 'Could not make a document',
    ZOOM_OUT: 'Zoom out',
    ZOOM_IN: 'Zoom in',
    ACTUAL_SIZE: 'One grid unit to a pixel',
    FULL_SIZE: 'Show the page at 100%',
    FIT_ALL: 'Fit all',
    FIT_ALL_TITLE: 'Frame all the ink, and keep framing it as it changes',
    FIT: 'Fit',
    FIT_TITLE: 'Show the whole page',
    MODE_TITLE: 'Show the page as it was written, or its transcript',
    BESIDE: 'Side by side',
    OPEN_IN_NOTEBOOK: 'Open in notebook',
    EXPAND: 'Expand',
  })

  /** The attrs of a page its source says, which a copy's block caches: its transcript, tags, name, image and drawing. */
  static #CACHED = Object.freeze(['transcript', 'transcript_key', 'tags', 'name', 'image', 'drawing'])

  /** The attrs of a page its source says, which no copy keeps: its job's state and error. */
  static #LIVE = Object.freeze(['status', 'error'])


  static styles = /* css */ `
  .ink-page-block [hidden] { display: none; }

  .ink-page-block {
    border: 1px solid var(--theme-border);
    border-radius: 6px;
    background: var(--theme-bgDark);
    transition: border-color 0.2s ease, background-color 0.2s ease, box-shadow 0.2s ease;
  }

  .ink-page-block:hover {
    border-color: var(--theme-border2);
    box-shadow: 0 4px 20px color-mix(in srgb, var(--theme-bgDark) 25%, transparent);
  }

  .ink-page-block > .sieve-block__header {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 5px 10px 5px 8px;
    border-bottom: 1px solid var(--theme-border);
    border-radius: 6px 6px 0 0;
    background: var(--theme-bgAlt);
  }

  .ink-page-block__title {
    font-size: calc(var(--doc-size) * 0.8);
    font-weight: 600;
    color: var(--theme-text);
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ink-page-block__zoom { display: flex; align-items: center; gap: 2px; }

  .ink-page-block__control {
    min-width: 22px;
    height: 22px;
    padding: 0 6px;
    border: 1px solid transparent;
    border-radius: 4px;
    background: none;
    font-family: var(--theme-uiFont);
    font-size: calc(var(--doc-size) * 0.7);
    font-variant-numeric: tabular-nums;
    color: var(--theme-fg3);
    cursor: pointer;
  }

  .ink-page-block__control:hover:not(:disabled) { color: var(--theme-text); background: var(--theme-bgLight); }

  .ink-page-block__control--pressed {
    border-color: var(--theme-border2);
    background: var(--theme-bgDark);
    color: var(--sieve-focus-accent, var(--theme-accent));
  }

  .ink-page-block__control:disabled { opacity: 0.4; cursor: default; }

  .ink-page-block__control:focus-visible {
    outline: 2px solid var(--theme-accentPrimary);
    outline-offset: 1px;
  }

  .ink-page-block__body { overflow: hidden; border-radius: 0 0 6px 6px; }

  .ink-page-block__ink { position: relative; width: 100%; height: 100%; }

  .ink-page-block[data-whole-surface] .ink-page__surround[data-bounds="unbounded"] .ink-page__sheet {
    cursor: grab;
    touch-action: none;
  }

  .ink-page-block[data-draggable] .ink-page__sheet { cursor: grab; user-select: none; }

  .ink-page-block[data-dragging] .ink-page__sheet { cursor: grabbing; }

  .ink-page-block:not([data-whole-surface]) .ink-page__surround {
    max-height: 60vh;
    padding: 12px;
    overflow: hidden;
  }

  .ink-page-block:not([data-whole-surface]) .ink-page__surround[data-scale="fit"] .ink-page__sheet {
    width: min(100%, calc((60vh - 24px) * var(--ink-aspect, 1)));
  }

  .ink-page-block:not([data-whole-surface]) .ink-page__surround[data-bounds="unbounded"] {
    aspect-ratio: 4 / 3;
    min-height: 0;
  }

  .ink-page-block__image { display: block; max-width: 100%; margin: 0 auto; }

  .ink-page-block__undrawn {
    padding: 20px;
    font-family: var(--theme-uiFont);
    font-size: 0.85em;
    color: var(--theme-textDim);
  }

  .ink-transcript {
    box-sizing: border-box;
    padding: 12px;
    font-size: var(--doc-size, 16px);
    background: var(--theme-bg);
  }

  .ink-transcript__page {
    box-sizing: border-box;
    min-height: 100%;
    max-width: 70ch;
    margin: 0 auto;
    padding: 15px 21px 21px;
    border-radius: 8px;
    background: var(--theme-bgAlt);
    box-shadow: 0 0 0 1px var(--theme-border2), 0 2px 12px color-mix(in srgb, var(--theme-bgDark) 40%, transparent);
    color: var(--theme-text);
  }

  .ink-transcript__heading {
    margin-bottom: 14px;
    padding-bottom: 10px;
    border-bottom: 1px solid var(--theme-border);
    font-family: var(--theme-uiFont);
    font-size: 1.1em;
    font-weight: 600;
    line-height: 1.3;
    color: var(--theme-text);
  }

  .ink-transcript__bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
    margin-bottom: 14px;
    font-family: var(--theme-uiFont);
    font-size: 0.85em;
    color: var(--theme-textDim);
  }

  .ink-transcript__notice { flex: 1 1 auto; }

  .ink-transcript__bar .action-status { color: var(--theme-text); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }

  .ink-transcript__notice[data-tone="warn"] { color: var(--theme-accentYellow); }

  .ink-transcript__bar button {
    border: 1px solid var(--theme-border2);
    border-radius: 4px;
    background: none;
    color: var(--theme-text);
    font: inherit;
    padding: 3px 10px;
    cursor: pointer;
  }

  .ink-transcript__bar button:hover { background: var(--theme-bgLight); }

  .ink-transcript__bar button:disabled { opacity: 0.5; cursor: default; }

  .ink-transcript__bar button:focus-visible {
    outline: 2px solid var(--theme-accentPrimary);
    outline-offset: 1px;
  }

  .ink-transcript__blocks {
    font-family: var(--theme-editorFont, inherit);
    line-height: var(--theme-editorLineHeight, 1.75);
  }

  .ink-transcript__blocks > .ai-block__element + .ai-block__element { margin-top: 0.75rem; }

  .ink-transcript__blocks[data-stale] { opacity: 0.75; }

  .ink-page-block[data-side-by-side] > .ink-page-block__body { display: flex; flex-direction: row; }

  .ink-page-block[data-side-by-side] .ink-page-block__ink { flex: 1 1 0; min-width: 0; }

  .ink-page-block[data-side-by-side] .ink-transcript {
    flex: 0 0 min(50%, calc(70ch + 24px));
    min-width: 0;
    border-left: 1px solid var(--theme-border);
  }
`

  /** @type {string|null} the mode chosen, a MODE member; null until one is */ #mode = null
  /** @type {string|null} the transcript block whose current find match shows the transcript */ #foundIn = null
  /** @type {HeaderBar|null} */ #headerBar = null
  /** @type {DrawnBlocks|null} what the transcript drew, relayed to the lens's DrawnBlocks */ #transcriptDrawn = null
  /** @type {Map<string, TranscriptBlockDrawer>} what stands in the lens's DrawnBlocks for each transcript block */ #relayed = new Map()
  /** @type {(() => void)|null} */ #unwatch = null
  /** @type {(() => Promise<void>)|null} */ #onNewDocument = null
  /** @type {(() => void)|null} */ #onMakingChanged = null
  /** @type {Promise<void>|null} the New document under way */ #making = null
  /** @type {ActionStatus} what is under way, or came of the last New document */ #status = new ActionStatus(() => this.#fitBar())
  /** @type {QuestionListView|null} */ #list = null
  /** @type {HTMLElement|null} */ #inkSlot = null
  /** @type {HTMLImageElement|null} */ #image = null
  /** @type {HTMLElement|null} what the ink side says with no ink to show */ #undrawn = null
  /** @type {InkPageLink|null} the link the ink is drawn through, from render() for a page naming its origin to a
   *  host that gave a port */ #link = null
  /** @type {Readonly<Record<string, any>>|null} what the page's source says of it (CACHED and LIVE), as last taken
   *  from the link; null while it has said nothing, and for a page in its own notebook */
  #source = null
  /** @type {string} #source as one comparable string */ #sourceKey = ''
  /** @type {string} what the transcript side was last drawn from (#transcriptKey); '' before it is drawn */ #drawnTranscript = ''
  /** @type {unknown} the transcript attr the transcript side last drew */ #drawnElements = null
  /** @type {InkSheet|null} the sheet the ink is drawn on, from render() while there is a link */ #sheet = null
  /** @type {Partial<InkSheetHost>} */ #inkHost
  /** @type {boolean} whether the host gives the page its whole surface */ #wholeSurface
  /** @type {SheetScale} how a fixed page is sized until the sheet is built */ #scale
  /** @type {WindowPlacement|null} where a whiteboard's window opens, until the page is first answered */ #at
  /** @type {string|null} the page the tablet shows as written, until the sheet is built */ #livePage
  /** @type {boolean} from render() to destroy() or the link's loss, with a link: the sheet is following the page */ #hearing = false
  /** @type {string|null} what the page was drawn with when the sheet was last asked for it (InkSheet.drawnWith);
   *  null until it is first asked */ #askedWith = null
  /** @type {{id: number, x: number, y: number}|null} the pointer dragging the sheet */ #drag = null
  /** @type {number} the scale the last WebKit gesture event reported */ #gestureScale = 1
  /** @type {number} Ctrl or Cmd wheel travel on a fixed page not yet stepped by, in CSS pixels */ #wheelTravel = 0
  /** @type {boolean} whether the page keeps its view in its block: it is not given the whole surface */ #remembers
  /** @type {PageView} the view the page was left at: read from its block, then as last remembered */ #view = Object.freeze({})
  /** @type {string} #view as one comparable string */ #viewKey = '{}'
  /** @type {ReturnType<typeof setTimeout>|null} until a run of the wheel has settled */ #wheelSettling = null
  /** @type {boolean} whether the drag under way has moved the page */ #dragMoved = false
  /** @type {{x: number, y: number}|null} the scroll the view gives a fixed page, until it is first drawn */ #scrollAt = null
  /** @type {string} the controls as the header last drew them (#controlsKey) */ #drawnControls = ''
  /** @type {PageNames} */ #names = new PageNames()
  /** @type {Array<(target: PageOpenTarget) => void>} what hears the page asked opened in its notebook */ #openListeners = []
  /** @type {HTMLElement|null} */ #transcriptEl = null
  /** @type {HTMLElement|null} */ #heading = null
  /** @type {HTMLElement|null} */ #bar = null
  /** @type {HTMLElement|null} */ #notice = null
  /** @type {HTMLButtonElement|null} the bar's Transcribe; null while a host draws the controls */ #transcribeButton = null
  /** @type {HTMLButtonElement|null} the bar's New document; null while a host draws the controls */ #newDocumentButton = null
  /** @type {HTMLElement|null} */ #blocks = null
  /** @type {boolean} whether the body is at least SIDE_BY_SIDE_PX across, as last measured */ #wide = false
  /** @type {boolean} whether the reader has the ink beside the transcript when there is room for both */ #beside
  /** @type {ResizeObserver|null} measures the body, from render() to destroy(), with the whole surface */ #sizes = null

  /**
   * @param {SieveBlock} block
   * @param {import('../contract/container-provider.js').BlockContainerProvider|null} [provider]
   * @param {(renderer: BlockRenderer, region: string, container: HTMLElement, block: SieveBlock) => boolean} [handleBuild]
   * @param {InkPageOptions} [options]
   */
  constructor(block, provider, handleBuild, options = {}) {
    super(block, provider, handleBuild, options)
    this.#inkHost = options.inkHost || {}
    this.#wholeSurface = options.wholeSurface === true
    this.#remembers = !this.#wholeSurface
    const view = this.#remembers ? InkPageRenderer.viewOf(block.payload.view) : null
    this.#beside = (options.inkBeside ?? view?.beside) !== false
    if (view) {
      this.#view = view
      this.#viewKey = JSON.stringify(view)
      this.#scrollAt = view.scroll || null
    }
    this.#scale = options.scale ?? view?.scale ?? this.#fitScale
    this.#at = options.window || view?.window || null
    this.#livePage = options.livePage ?? null
    const mode = options.mode ?? view?.mode
    if (mode !== undefined) this.#mode = mode === InkPageRenderer.MODE.TRANSCRIPT ? InkPageRenderer.MODE.TRANSCRIPT : InkPageRenderer.MODE.INK
  }

  /**
   * The view `raw` says a page was left at, holding only what it says well, in one
   * order; null when it says nothing a page can use.
   * @param {unknown} raw a block's `view` attr
   * @returns {PageView|null}
   */
  static viewOf(raw) {
    if (!raw || typeof raw !== 'object') return null
    const r = /** @type {Record<string, any>} */ (raw)
    const M = InkPageRenderer.MODE
    const finite = (/** @type {unknown} */ n) => typeof n === 'number' && Number.isFinite(n)
    /** @type {Record<string, any>} */
    const view = {}
    if (r.mode === M.INK || r.mode === M.TRANSCRIPT) view.mode = r.mode
    if (r.beside === false) view.beside = false
    if (r.scale === InkSheet.Scale.FIT || r.scale === InkSheet.Scale.PAGE || InkSheet.LEVELS.includes(r.scale)) view.scale = r.scale
    const s = r.scroll
    if (s && finite(s.x) && finite(s.y)) view.scroll = Object.freeze({ x: Math.min(Math.max(s.x, 0), 1), y: Math.min(Math.max(s.y, 0), 1) })
    const w = r.window
    if (w && finite(w.x0) && finite(w.y0) && finite(w.zoom) && w.zoom > 0) {
      view.window = Object.freeze({ x0: w.x0, y0: w.y0, zoom: w.zoom, fitting: w.fitting === true })
    }
    return Object.keys(view).length ? Object.freeze(view) : null
  }

  /** @returns {PageView} how the page was last left: what it opened at, then what was last remembered */
  get view() { return this.#view }

  /** @returns {SheetScale} the scale Fit sizes a fixed page at: whole in the surround with the whole
   *  surface, else to the block's width within its capped height, which is the whole page too */
  get #fitScale() { return this.#wholeSurface ? InkSheet.Scale.PAGE : InkSheet.Scale.FIT }

  /** @returns {HTMLElement|null} the transcript side, which a host scrolls; null before render() */
  get transcriptElement() { return this.#transcriptEl }

  /** @returns {string} the way the page is shown, a MODE member: the transcript while a find
   *  match current in it shows it, else the mode chosen, else the transcript while the page has
   *  one and its ink while it has none */
  get mode() {
    const M = InkPageRenderer.MODE
    if (this.#foundIn !== null) return M.TRANSCRIPT
    if (this.#mode !== null) return this.#mode
    return this.transcript.length > 0 ? M.TRANSCRIPT : M.INK
  }

  /** @returns {string} the state of the page's transcription, a Status member or '' */
  get status() {
    const S = InkPageRenderer.Status
    const attrs = this.#shown
    const transcribed = String(attrs.transcript_key || '') !== ''
    switch (String(attrs.status || BlockStatus.BlockStatusComplete)) {
      case BlockStatus.BlockStatusDispatched: return S.RUNNING
      case BlockStatus.BlockStatusError:
      case BlockStatus.BlockStatusTimeout: return S.FAILED
      case BlockStatus.BlockStatusPending:
      case BlockStatus.BlockStatusStopped: return transcribed ? S.STALE : ''
      default: return transcribed ? S.READY : ''
    }
  }

  /** @returns {ReadonlyArray<QuestionElement>} the page's transcript, in the page's order */
  get transcript() { return InkPageRenderer.transcriptOf(this.#shown) }

  /**
   * The element of the transcript drawn at `target`, with the DOM drawing it; null when `target` is on
   * none, the page's own drawing included.
   * @param {Node|null} target @returns {{element: QuestionElement, dom: HTMLElement}|null}
   */
  transcriptElementAt(target) { return this.#list ? this.#list.elementAt(target) : null }

  /**
   * The attrs the page's transcript, name, image and drawing and its job's state
   * are read from: what its source last said of them, while it has said
   * anything, else its block's own.
   * @returns {Readonly<Record<string, any>>}
   */
  get #shown() { return this.#source || this.block.payload }

  /** @returns {boolean} whether the page can be asked to be transcribed: not read-only and, while its source
   *  speaks for it, while its link answers and its notebook can transcribe; else while the container it is
   *  drawn from can (ContainerProvider.canTranscribe) */
  get #transcribes() {
    if (this.readOnly) return false
    if (this.#source === null) return this._canTranscribe
    return this.#hearing && !!this.#link && this.#link.canTranscribe()
  }

  /**
   * The transcript of the page `payload` is, in the page's order; none when it has none.
   * @param {Record<string, any>} payload @returns {ReadonlyArray<QuestionElement>}
   */
  static transcriptOf(payload) {
    const t = payload && payload.transcript
    return Array.isArray(t) ? t.filter((e) => e && e.kind) : []
  }

  /**
   * The tags the page `payload` is are found by, in the order it holds them; none when it has none.
   * @param {Readonly<Record<string, any>>|null|undefined} payload @returns {ReadonlyArray<string>}
   */
  static tagsOf(payload) {
    const t = payload && payload.tags
    return Array.isArray(t) ? t.filter((tag) => typeof tag === 'string' && tag !== '') : []
  }

  /**
   * What is copied of the page `payload` is: its transcript as markdown, each element as its kind
   * reads (AiBlockRenderer.answerMarkdown); '' for a page with none.
   * @param {Record<string, any>} payload @returns {string}
   */
  static copyTextFor(payload) { return AiBlockRenderer.answerMarkdown(InkPageRenderer.transcriptOf(payload)) }

  /** @returns {string} what the Transcribe button says; '' while none is offered */
  get transcribeLabel() {
    if (!this.#transcribes) return ''
    const S = InkPageRenderer.Status, W = InkPageRenderer.Words
    switch (this.status) {
      case '': return W.TRANSCRIBE
      case S.STALE: return W.TRANSCRIBE_AGAIN
      case S.FAILED: return W.TRY_AGAIN
      default: return ''
    }
  }

  /** @returns {string} what the item that runs the page's job again says (retry()): its Transcribe
   *  button's words while it has one, else Replay while its transcript is current; '' while the page
   *  cannot be asked or is being transcribed */
  get runAgainLabel() {
    const label = this.transcribeLabel
    if (label || !this.#transcribes) return label
    return this.status === InkPageRenderer.Status.READY ? InkPageRenderer.Words.REPLAY : ''
  }

  /** @returns {boolean} whether a document can be made from the transcript shown */
  get documentOffered() {
    return this.#onNewDocument !== null && this.status === InkPageRenderer.Status.READY && this.transcript.length > 0
  }

  /** @returns {boolean} whether a New document is under way */
  get making() { return this.#making !== null }

  /**
   * What New document does: the host makes a document from this page's
   * transcript and opens it, settling once it has. Unset, no New document is
   * drawn.
   * @param {(() => Promise<void>)|null} fn
   */
  set onNewDocument(fn) {
    this.#onNewDocument = fn
    this.#drawTranscript()
  }

  /** Hears each time `making` changes. @param {(() => void)|null} fn */
  set onMakingChanged(fn) { this.#onMakingChanged = fn }

  /** @returns {HTMLElement} */
  buildHeader() {
    this.#headerBar = new HeaderBar(new InkPageHeader())
    this.#drawnControls = this.#controlsKey()
    return this.#headerBar.render(this.block.payload, this)
  }

  /** @returns {HTMLElement} the ink side, then the transcript side */
  buildBody() {
    const body = document.createElement('div')
    body.className = 'ink-page-block__body'

    this.#inkSlot = document.createElement('div')
    this.#inkSlot.className = 'ink-page-block__ink'
    const origin = String(this.block.payload.origin || '')
    const port = this._inkPages
    if (port && origin) this.#follow(port.page(origin, this))
    else if (!origin) this.#inkSlot.append(this.#buildSheet(null).element)
    else this.#buildImage()

    this.#transcriptEl = document.createElement('div')
    this.#transcriptEl.className = 'ink-transcript'
    const page = document.createElement('div')
    page.className = 'ink-transcript__page'
    this.#heading = document.createElement('div')
    this.#heading.className = 'ink-transcript__heading'
    this.#heading.setAttribute('role', 'heading')
    this.#heading.setAttribute('aria-level', '2')
    this.#bar = document.createElement('div')
    this.#bar.className = 'ink-transcript__bar'
    this.#notice = document.createElement('span')
    this.#notice.className = 'ink-transcript__notice'
    this.#bar.append(this.#notice, this.#status.element)
    if (!this.externallyManaged(REGION.HEADER)) {
      const C = InkPageRenderer.Control
      this.#newDocumentButton = this.#button(C.NEW_DOCUMENT, InkPageRenderer.Words.NEW_DOCUMENT, InkPageRenderer.Words.NEW_DOCUMENT_TITLE)
      this.#newDocumentButton.addEventListener('click', () => { this.newDocument() })
      this.#transcribeButton = this.#button(C.TRANSCRIBE, '', '')
      this.#transcribeButton.addEventListener('click', () => this.retry())
      this.#bar.append(this.#newDocumentButton, this.#transcribeButton)
    }
    this.#blocks = document.createElement('div')
    this.#blocks.className = 'ink-transcript__blocks'
    page.append(this.#heading, this.#bar, this.#blocks)
    this.#transcriptEl.append(page)
    if (this._drawnBlocks) {
      this.#transcriptDrawn = new DrawnBlocks()
      this.#unwatch = this.#transcriptDrawn.watch((id, drawer) => this.#relay(id, drawer))
    }
    this.#list = new QuestionListView(this._container, { drawnBlocks: this.#transcriptDrawn, lensHost: this._lensHost })

    body.append(this.#inkSlot, this.#transcriptEl)
    if (typeof ResizeObserver === 'function') {
      this.#sizes = new ResizeObserver((entries) => this.#measured(entries[entries.length - 1].contentRect.width))
      this.#sizes.observe(body)
    }
    this.#drawImage()
    this.#drawTranscript()
    this.#showMode()
    return body
  }

  /** @param {SieveBlock} block */
  update(block) {
    super.update(block)
    this.#drawImage()
    this.#drawTranscript()
    this.#showMode()
  }

  /**
   * Chooses the way the page is shown, shows it, moves the toggle and remembers
   * it. A transcript shown for a find match is shown for it no longer.
   * @param {string} mode a MODE member
   */
  setMode(mode) {
    const M = InkPageRenderer.MODE
    this.#mode = mode === M.TRANSCRIPT ? M.TRANSCRIPT : M.INK
    this.#foundIn = null
    this.#showMode()
    this.#remember()
  }

  /**
   * The page as it is drawn, for the lightbox: a copy of the sheet's drawing
   * (InkSheet.pageDrawing) while its ink is drawn, else its image; null with
   * neither. It is titled as the page is (title), or Page with no title.
   * @returns {{ element: Element, title: string, mode: 'media' }|null}
   */
  expandContent() {
    const title = this.title || InkPageRenderer.Words.PAGE
    const drawing = this.#sheet && this.inkDrawn ? this.#sheet.pageDrawing() : null
    if (drawing) return { element: drawing.element, title, mode: 'media' }
    const src = this.#imageSrc()
    if (!src) return null
    const img = document.createElement('img')
    img.src = src
    img.alt = ''
    return { element: img, title, mode: 'media' }
  }

  /** @returns {boolean} whether expandContent() has something to show: ink drawn, or an image */
  get expandable() { return this.inkDrawn || this.#imageSrc() !== '' }

  /**
   * What the header calls the page: while its link answers, its notebook's name
   * and its place there (PageNames.place), joined by ` · `, each left out when
   * it is not known; else, and when neither is, its block's name trimmed. '' for
   * none.
   * @returns {string}
   */
  get title() {
    const link = this.#link
    if (link && this.#hearing && link.pageId !== null) {
      const title = [link.notebookName.trim(), this.#place].filter(Boolean).join(' · ')
      if (title) return title
    }
    return String(this.#shown.name || '').trim()
  }

  /**
   * What the transcript's heading calls the page: its name, a date name spelled
   * as a long date (PageNames.spelled); with none, its place in its notebook
   * while its link answers (PageNames.place); else ''.
   * @returns {string}
   */
  get heading() {
    const name = String(this.#shown.name || '').trim()
    return name ? PageNames.spelled(name) : this.#place
  }

  /** @returns {string} the page's place among its link's pages (PageNames.place); '' while the link does
   *  not answer or does not list the page */
  get #place() {
    const link = this.#link
    if (!link || !this.#hearing || link.pageId === null) return ''
    const pages = link.pages
    const at = pages.findIndex((p) => p.id === link.pageId)
    return at >= 0 ? this.#names.place(pages, at) : ''
  }

  /** @returns {boolean} whether there is room for the ink beside the transcript: while the body is at
   *  least SIDE_BY_SIDE_PX across */
  get roomForBoth() { return this.#wide }

  /** @returns {string} what is shown, a SHOW member: side by side only while the ink is beside the transcript */
  get showing() {
    if (this.mode !== InkPageRenderer.MODE.TRANSCRIPT) return InkPageRenderer.SHOW.INK
    return this.sideBySide ? InkPageRenderer.SHOW.BESIDE : InkPageRenderer.SHOW.TRANSCRIPT
  }

  /** @returns {ReadonlyArray<ControlChoice>} what a reader may choose to have shown, in the order the
   *  choices are drawn and stepped through: side by side disabled without room for both */
  get showChoices() {
    const S = InkPageRenderer.SHOW, W = InkPageRenderer.Words
    return Object.freeze([
      Object.freeze({ value: S.INK, label: W.PAGE }),
      Object.freeze({ value: S.BESIDE, label: W.BESIDE, disabled: !this.roomForBoth }),
      Object.freeze({ value: S.TRANSCRIPT, label: W.TRANSCRIPT, tone: /** @type {'green'} */ ('green') }),
    ])
  }

  /**
   * Shows what the reader chose and remembers it as the mode is. With room for both, the transcript
   * is shown alone and side by side shows the ink beside it; without, both show the transcript and
   * leave which of the two it is as it was.
   * @param {string} which a SHOW member
   */
  show(which) {
    const S = InkPageRenderer.SHOW, M = InkPageRenderer.MODE
    if (which !== S.INK && this.roomForBoth) this.#beside = which === S.BESIDE
    this.setMode(which === S.INK ? M.INK : M.TRANSCRIPT)
    this.#sheetChanged()
  }

  /** @returns {boolean} whether the reader has the ink beside the transcript when there is room for both */
  get inkBeside() { return this.#beside }

  /** Shows the ink beside the transcript when there is room for both, or the transcript alone.
   *  @param {boolean} on */
  setInkBeside(on) {
    if (this.#beside === on) return
    this.#beside = on
    this.#showMode()
    this.#remember()
    this.#sheetChanged()
  }

  /** @returns {boolean} whether the transcript is shown beside the ink: with room for both, while the reader
   *  has the ink beside it (inkBeside) */
  get sideBySide() { return this.roomForBoth && this.#beside && this.mode === InkPageRenderer.MODE.TRANSCRIPT }

  /** @returns {boolean} whether the ink side is shown: in its own mode, or beside the transcript */
  get inkShown() { return this.mode === InkPageRenderer.MODE.INK || this.sideBySide }

  /** The notebook's name, its pages or the page's attrs there changed, as the link tells it: the page
   *  is drawn again as its source now says. */
  onNotebookChanged() { this.#heard() }

  /**
   * Asks for the page to be transcribed: of its notebook, the one its link names, while its source
   * speaks for it, and else of the container it is drawn from (BlockRenderer.retry) while that can
   * transcribe. Nothing is asked while no Transcribe is offered for a page whose source speaks for it.
   */
  retry() {
    if (this.#source === null) {
      if (this._canTranscribe) super.retry()
      return
    }
    const link = this.#link
    const job = this.#transcribes && link ? BlockJob.of(this._lensHost.editor, link.notebook || '', link.pageId || '') : null
    if (job) job.retry()
  }

  /**
   * Registers interest in "the reader asked the page opened in its notebook";
   * Open in notebook is offered while at least one is registered and the page
   * names its origin. The renderer never opens anything itself.
   * @param {(target: PageOpenTarget) => void} fn
   * @returns {() => void} unsubscribe
   */
  onOpen(fn) {
    this.#openListeners.push(fn)
    this.#controlsChanged()
    return () => {
      this.#openListeners = this.#openListeners.filter((l) => l !== fn)
      this.#controlsChanged()
    }
  }

  /** Hands each open listener the page's `origin`, to open the page in its notebook; a page naming
   *  no origin asks nothing. */
  openInNotebook() {
    const uri = String(this.block.payload.origin || '')
    if (!uri) return
    /** @type {PageOpenTarget} */
    const target = Object.freeze({ uri, file: false })
    for (const fn of [...this.#openListeners]) {
      try { fn(target) } catch (err) { console.error('[ink] open listener threw', err) }
    }
  }

  /** @returns {boolean} whether the page shown is a whiteboard, as its block says */
  get #whiteboard() { return this.block.payload.bounds === 'unbounded' }

  /**
   * One of the page's controls as it stands now (PageControl). Zoom out, the
   * readout, zoom in and Fit are offered while the ink is shown and drawn; on a
   * whiteboard they zoom its window by ZOOM_STEP, show it one grid unit to a
   * pixel and frame all its ink, following it; on a fixed page they step its
   * scale through InkSheet.LEVELS about the surround's centre, show it at 100%
   * and fit it whole. The mode is always offered, Open in notebook while the page
   * names its origin and an open listener is registered, expand while there is
   * ink drawn or an image. Pressing a zoom control or choosing the mode
   * remembers the view.
   * @param {string} id a Control member
   * @returns {PageControl}
   */
  control(id) {
    const C = InkPageRenderer.Control, M = InkPageRenderer.MODE, W = InkPageRenderer.Words
    const sheet = this.#sheet
    const zooming = !!sheet && this.inkShown && this.inkDrawn
    const board = this.#whiteboard
    const percent = sheet ? sheet.percent : 0
    const levels = InkSheet.LEVELS
    switch (id) {
      case C.ZOOM_OUT:
        return this.#described(id, '−', W.ZOOM_OUT, zooming, false, !board && percent <= levels[0], () => this.#zoomStep(-1))
      case C.ZOOM_IN:
        return this.#described(id, '+', W.ZOOM_IN, zooming, false, !board && percent >= levels[levels.length - 1], () => this.#zoomStep(1))
      case C.ZOOM:
        return board
          ? this.#described(id, `${percent || 100}%`, W.ACTUAL_SIZE, zooming, this.zoomPercent === 100 && !this.fitting, false, () => this.showActualSize())
          : this.#described(id, `${percent || 100}%`, W.FULL_SIZE, zooming, this.scale === 100, false, () => { this.scale = 100 })
      case C.FIT:
        return board
          ? this.#described(id, W.FIT_ALL, W.FIT_ALL_TITLE, zooming, this.fitting, false, () => this.fitAll())
          : this.#described(id, W.FIT, W.FIT_TITLE, zooming, this.scale === this.#fitScale, false, () => { this.scale = this.#fitScale })
      case C.MODE: {
        const mode = this.mode
        return Object.freeze({
          id, label: mode === M.TRANSCRIPT ? W.TRANSCRIPT : W.PAGE, title: W.MODE_TITLE, offered: true, pressed: false, disabled: false,
          act: () => this.setMode(mode === M.TRANSCRIPT ? M.INK : M.TRANSCRIPT),
          choices: this.showChoices, value: this.showing, choose: (/** @type {string} */ value) => this.show(value),
        })
      }
      case C.OPEN: {
        const offered = String(this.block.payload.origin || '') !== '' && this.#openListeners.length > 0
        return Object.freeze({ id, label: '↗', title: W.OPEN_IN_NOTEBOOK, offered, pressed: false, disabled: false, act: () => this.openInNotebook() })
      }
      case C.EXPAND:
        return Object.freeze({ id, label: '⤢', title: W.EXPAND, offered: this.expandable, pressed: false, disabled: false, act: () => this.expand() })
      case C.TRANSCRIBE: {
        const label = this.transcribeLabel
        return Object.freeze({ id, label, title: W.TRANSCRIBE_TITLE, offered: label !== '', pressed: false, disabled: false, act: () => this.retry() })
      }
      case C.NEW_DOCUMENT:
        return Object.freeze({
          id, label: W.NEW_DOCUMENT, title: W.NEW_DOCUMENT_TITLE, offered: this.documentOffered, pressed: false, disabled: this.making,
          act: () => { this.newDocument() },
        })
    }
    throw new RangeError(`InkPageRenderer: no control ${id}`)
  }

  /** @returns {ReadonlyArray<PageControl>} every control, in Control's order */
  get controls() { return Object.values(InkPageRenderer.Control).map((id) => this.control(id)) }

  /**
   * A control whose press does `act`, then draws the header's controls again and remembers the view.
   * @param {string} id @param {string} label @param {string} title @param {boolean} offered
   * @param {boolean} pressed @param {boolean} disabled @param {() => void} act
   * @returns {PageControl}
   */
  #described(id, label, title, offered, pressed, disabled, act) {
    return Object.freeze({ id, label, title, offered, pressed, disabled, act: () => {
      act()
      this.#controlsChanged()
      this.#remember()
    } })
  }

  /** Zooms a whiteboard by ZOOM_STEP, or steps a fixed page a level about the surround's centre.
   *  @param {number} direction above 0 for larger */
  #zoomStep(direction) {
    const sheet = this.#sheet
    if (!sheet) return
    if (this.#whiteboard) {
      this.zoomBy(direction > 0 ? ZOOM_STEP : 1 / ZOOM_STEP)
      return
    }
    const r = sheet.element.getBoundingClientRect()
    this.stepScale(direction, r.left + r.width / 2, r.top + r.height / 2)
  }

  /** @returns {string} what is copied of the page (copyTextFor) */
  copyText() { return InkPageRenderer.copyTextFor(this.#shown) }

  /** @returns {HTMLElement|null} the surround the sheet scrolls in, which a host scrolls; null without a sheet */
  get inkElement() { return this.#sheet ? this.#sheet.element : null }

  /** @returns {boolean} whether the page is drawn on the sheet */
  get inkDrawn() { return !!this.#sheet && this.#sheet.drawn !== null && this.#sheet.drawn === this.#sheet.shown }

  /** @returns {boolean} whether the sheet waits on the page's answer */
  get inkLoading() { return !!this.#sheet && this.#sheet.loading }

  /** @returns {SheetScale} how a fixed page is sized: one of InkSheet.Scale or InkSheet.LEVELS */
  get scale() { return this.#sheet ? this.#sheet.scale : this.#scale }

  /** @param {SheetScale} scale */
  set scale(scale) {
    this.#scale = scale
    if (this.#sheet) this.#sheet.scale = scale
  }

  /** @returns {boolean} whether the ink is shown and drawn through a window the reader can move */
  get pannable() { return !!this.#sheet && this.inkShown && this.#sheet.pannable }

  /** @returns {InkWindow|null} the part of the plane shown; null for a fixed page */
  get window() { return this.#sheet ? this.#sheet.window : null }

  /** @returns {WindowPlacement|null} where a whiteboard's window is; null for a fixed page */
  get placement() { return this.#sheet ? this.#sheet.placement : null }

  /** @returns {boolean} whether a whiteboard's window frames all its ink and follows it */
  get fitting() { return !!this.#sheet && this.#sheet.fitting }

  /** @returns {number} the percentage a whiteboard is drawn at (InkSheet.zoomPercent); 0 for a fixed page */
  get zoomPercent() { return this.#sheet ? this.#sheet.zoomPercent : 0 }

  /** @returns {number} the committed strokes on the page drawn; 0 while it is not */
  get strokeCount() { return this.#sheet ? this.#sheet.strokeCount : 0 }

  /** @returns {number} the latest startMillis among the page's strokes as it was last answered; -1 with none */
  get newestStart() { return this.#sheet ? this.#sheet.newestStart : -1 }

  /** @returns {boolean} whether the page drawn shows a template it cannot draw */
  get unknownTemplate() { return !!this.#sheet && this.#sheet.unknownTemplate }

  /**
   * Draws the page on the sheet when its ink is shown and what the drawing
   * depends on has changed since the sheet was asked for it, or it is not drawn
   * (its load failed). A host calls it when the note around the page changed.
   */
  showInk() {
    const sheet = this.#sheet
    const link = this.#link
    const pageId = link ? link.pageId : null
    if (!sheet || !link || pageId === null || !this.#hearing || !this.inkShown) return
    sheet.setNote({ ...new NotebookFacts(link.facts).header(), pages: [{ ...this.block.payload, id: pageId }] })
    const drawnWith = sheet.drawnWith(pageId)
    if (this.#askedWith === drawnWith && sheet.shown === pageId && (sheet.drawn === pageId || sheet.loading)) return
    this.#askedWith = drawnWith
    sheet.show(pageId, InkPageRenderer.Words.UNDRAWN, this.#at)
  }

  /**
   * Shows a fixed page at the next level in `direction`, keeping the point
   * under the pointer where it is as far as the surround's scroll allows.
   * @param {number} direction above 0 for larger
   * @param {number} clientX @param {number} clientY
   * @returns {boolean} false at either end, and on a whiteboard
   */
  stepScale(direction, clientX, clientY) {
    if (!this.#sheet || !this.#sheet.stepScale(direction, clientX, clientY)) return false
    this.#sheetChanged()
    return true
  }

  /**
   * Moves a whiteboard's window by fractions of its own size.
   * @param {number} fx @param {number} fy
   * @returns {boolean} false when the page is not a whiteboard
   */
  panBy(fx, fy) {
    const w = this.window
    if (!this.#sheet || !w) return false
    return this.#sheet.moveWindow((plane) => plane.pan(fx * (w.x1 - w.x0), fy * (w.y1 - w.y0)))
  }

  /**
   * Zooms a whiteboard's window about its centre, within its limits.
   * @param {number} factor above 1 zooms in
   * @returns {boolean} false when the page is not a whiteboard
   */
  zoomBy(factor) {
    return !!this.#sheet && this.#sheet.moveWindow((plane) => plane.zoomBy(factor))
  }

  /** Zooms a whiteboard's window about its centre to one grid unit per CSS
   *  pixel. @returns {boolean} false when not a whiteboard or not laid out */
  showActualSize() {
    const width = this.#sheet ? this.#sheet.laidOutWidth : 0
    if (!this.#sheet || !width) return false
    return this.#sheet.moveWindow((plane) => plane.zoomBy(INK_RULES.grid / width / plane.zoom))
  }

  /** Frames all of a whiteboard's ink, and goes on framing it until the reader moves
   *  the window. @returns {boolean} false when the page is not a whiteboard */
  fitAll() {
    return !!this.#sheet && this.#sheet.moveWindow((plane) => plane.fitAll())
  }

  /**
   * Puts the page drawn on the clipboard as an image (InkSheet.copyPage).
   * @returns {Promise<boolean>} false when no page is drawn; rejects when the
   *   clipboard does not take the image
   */
  copyPage() { return this.#sheet ? this.#sheet.copyPage() : Promise.resolve(false) }

  /**
   * One event of the page's notebook's feed, heard through the link from its
   * `ready` to destroy() or its loss.
   * @param {InkFeedEvent} event
   */
  onFeed(event) {
    const sheet = this.#sheet
    if (!this.#hearing || !sheet) return
    switch (event.change) {
      case InkChange.InkStrokeAdded:
      case InkChange.InkStrokeRemoved:
        sheet.takeStroke(event)
        break
      case InkChange.InkLive:
        sheet.takeLive(event.records)
        break
      case InkChange.InkLivePage:
        sheet.livePage = event.live ? event.pageId : null
        break
      case InkChange.InkLogRestarted:
        if (this.#askedWith !== null) sheet.restart(InkPageRenderer.Words.UNDRAWN)
        break
    }
  }

  /**
   * Draws the page's ink through `link`: builds the sheet over it, draws the
   * page once the link is ready, and gives the sheet up for the page's image
   * when the link is lost before the page is drawn.
   * @param {InkPageLink} link
   */
  #follow(link) {
    this.#link = link
    const slot = /** @type {HTMLElement} */ (this.#inkSlot)
    slot.append(this.#buildSheet(link).element)
    if (link.pageId === null) {
      link.ready.then(() => {
        this.#heard()
        this.showInk()
      })
    } else if (this.#takeSource()) {
      this.#cache()
    }
    link.lost.then(() => this.#linkLost())
  }

  /**
   * Takes what the page's source says of it now (CACHED and LIVE) from the link, while it answers for a
   * page of a notebook other than the one the page is drawn from. A string attr the source lacks is
   * '', and a transcript it lacks is none.
   * @returns {boolean} whether it differs from what was taken before
   */
  #takeSource() {
    const link = this.#link
    if (!link || !this.#hearing || link.notebook === null || link.notebook === this._container) return false
    const attrs = link.attrs
    if (!attrs) return false
    /** @type {Record<string, any>} */
    const source = {}
    for (const key of [...InkPageRenderer.#CACHED, ...InkPageRenderer.#LIVE]) {
      if (key === 'transcript') source[key] = InkPageRenderer.transcriptOf(attrs)
      else if (key === 'tags') source[key] = InkPageRenderer.tagsOf(attrs)
      else source[key] = String(attrs[key] || '')
    }
    const key = JSON.stringify(source)
    if (key === this.#sourceKey) return false
    this.#source = Object.freeze(source)
    this.#sourceKey = key
    return true
  }

  /**
   * Puts what the source says of the page's CACHED attrs in the copy's block, in one write through the
   * provider, when the block's differ or the block holds a job's state or error, which the same write
   * clears. The transcript differs when its key does, and when the source has none and the block holds
   * one. A page whose source has said nothing writes nothing, and so does a read-only page and one with
   * no provider (BlockRenderer._pushAttrs).
   */
  #cache() {
    const source = this.#source
    if (!source) return
    const held = this.block.payload
    const text = (/** @type {unknown} */ v) => String(v || '')
    const stale = InkPageRenderer.#CACHED.some((key) => key !== 'transcript' && key !== 'tags' && text(held[key]) !== source[key]) ||
      JSON.stringify(InkPageRenderer.tagsOf(held)) !== JSON.stringify(source.tags) ||
      (source.transcript.length === 0 && InkPageRenderer.transcriptOf(held).length > 0)
    const status = text(held.status)
    const jobHeld = (status !== '' && status !== BlockStatus.BlockStatusComplete) || text(held.error) !== ''
    if (!stale && !jobHeld) return
    /** @type {Record<string, any>} */
    const patch = {}
    for (const key of InkPageRenderer.#CACHED) patch[key] = source[key]
    if (jobHeld) Object.assign(patch, { status: '', error: '' })
    this._pushAttrs(patch)
  }

  /** The link said something changed: what the source says now is taken, and when it changed the copy's
   *  block is brought to it (#cache) and then the transcript side and the mode are drawn from it; else
   *  the header and the transcript side, which say where the page is, are drawn again. */
  #heard() {
    if (!this.#takeSource()) {
      this.#drawHeader()
      this.#drawTranscript()
      return
    }
    this.#cache()
    this.#drawImage()
    this.#drawTranscript()
    this.#showMode()
  }

  /** The link can no longer answer: the title is the name last shown, what the source last said stays
   *  and is asked nothing more, the ink drawn stays and is no longer followed, and with none drawn the
   *  page shows its image. */
  #linkLost() {
    const sheet = this.#sheet
    if (!sheet || !this.#hearing) return
    const drawn = sheet.drawn !== null
    this.#dropSheet()
    this.#drawHeader()
    this.#drawTranscript()
    if (drawn) return
    sheet.element.remove()
    this.#sheet = null
    this.#buildImage()
    this.#drawImage()
    this.#sheetChanged()
  }

  /** What the sheet draws changed: the host is told, a fixed page newly drawn is scrolled where its
   *  view left it, and the header's controls are drawn again when they changed. */
  #sheetChanged() {
    if (this.#inkHost.onSheetChanged) this.#inkHost.onSheetChanged()
    const sheet = this.#sheet
    const at = this.#scrollAt
    if (sheet && at && sheet.drawn !== null) {
      this.#scrollAt = null
      const surround = sheet.element
      surround.scrollLeft = at.x * Math.max(0, surround.scrollWidth - surround.clientWidth)
      surround.scrollTop = at.y * Math.max(0, surround.scrollHeight - surround.clientHeight)
    }
    this.#controlsChanged()
  }

  /** @returns {string} what the header draws of the controls now, as one comparable string */
  #controlsKey() {
    return JSON.stringify(this.controls.map((c) => [c.offered, c.label, c.pressed, c.disabled, c.value ?? null]))
  }

  /** Draws the header again when what it draws of the controls changed. A host that claimed the
   *  header has none, and nothing is worked out. */
  #controlsChanged() {
    if (this.#headerBar && this.#controlsKey() !== this.#drawnControls) this.#drawHeader()
  }

  /**
   * Remembers the view the page is at now (PageView) in its block's `view`, when
   * it keeps one and the view changed since it was last read or remembered.
   */
  #remember() {
    if (!this.#remembers) return
    const view = this.#viewNow()
    const key = JSON.stringify(view)
    if (key === this.#viewKey) return
    this.#view = view
    this.#viewKey = key
    this._pushAttrs({ view })
  }

  /** @returns {PageView} the view as it is now: the mode chosen and, while the page is drawn, its
   *  scale and scroll or its window, else those it was last left at */
  #viewNow() {
    const was = this.#view
    /** @type {Record<string, any>} */
    const view = {}
    if (this.#mode !== null) view.mode = this.#mode
    if (!this.#beside) view.beside = false
    const sheet = this.#sheet
    if (sheet && sheet.drawn !== null) {
      const placement = sheet.placement
      if (placement) view.window = placement
      else {
        view.scale = sheet.scale
        const s = sheet.element
        const [rx, ry] = [s.scrollWidth - s.clientWidth, s.scrollHeight - s.clientHeight]
        const [x, y] = [rx > 0 ? s.scrollLeft / rx : 0, ry > 0 ? s.scrollTop / ry : 0]
        if (x || y) view.scroll = { x: Math.round(x * 1e4) / 1e4, y: Math.round(y * 1e4) / 1e4 }
      }
    } else {
      for (const key of /** @type {const} */ (['scale', 'scroll', 'window'])) if (was[key] !== undefined) view[key] = was[key]
    }
    return /** @type {PageView} */ (InkPageRenderer.viewOf(view) || Object.freeze({}))
  }

  /** Builds what the ink side shows with no ink: the page's image, and the words for a page with none. */
  #buildImage() {
    this.#image = document.createElement('img')
    this.#image.className = 'ink-page-block__image'
    this.#image.alt = ''
    this.#undrawn = document.createElement('div')
    this.#undrawn.className = 'ink-page-block__undrawn'
    this.#undrawn.textContent = InkPageRenderer.Words.UNDRAWN
    const slot = /** @type {HTMLElement} */ (this.#inkSlot)
    slot.append(this.#image, this.#undrawn)
  }

  /**
   * Builds the sheet over `link`, starts it hearing its surround, and starts
   * hearing the reader's wheel, pinch and drag on it. With no link the sheet
   * draws the page's image (InkSheet.showImage), as for a page made from an
   * image, which names no origin.
   * @param {InkPageLink|null} link @returns {InkSheet}
   */
  #buildSheet(link) {
    const host = this.#inkHost
    const sheet = new InkSheet(/** @type {any} */ (link), {
      onSheetChanged: () => this.#sheetChanged(),
      onZoomChanged: () => {
        if (host.onZoomChanged) host.onZoomChanged()
        this.#controlsChanged()
      },
      onAnswered: (answer) => {
        this.#at = null
        if (host.onAnswered) host.onAnswered(answer)
      },
    }, InkSheet.Policy.READER, this.#scale)
    sheet.livePage = this.#livePage
    this.#sheet = sheet
    if (this.root && this.#wholeSurface) this.root.dataset.wholeSurface = ''
    const surface = sheet.sheetElement
    surface.addEventListener('pointerdown', this.#onPointerDown)
    surface.addEventListener('pointermove', this.#onPointerMove)
    surface.addEventListener('pointerup', this.#onPointerUp)
    surface.addEventListener('pointercancel', this.#onPointerUp)
    sheet.element.addEventListener('wheel', this.#onWheel, { passive: false })
    sheet.element.addEventListener('gesturestart', this.#onGesture)
    sheet.element.addEventListener('gesturechange', this.#onGesture)
    sheet.element.addEventListener('gestureend', this.#onGestureEnd)
    sheet.attach()
    this.#hearing = link !== null
    return sheet
  }

  /** Releases the link, if any, stops hearing the reader, and drops the sheet's every pending frame, timer and load. */
  #dropSheet() {
    const sheet = this.#sheet
    const link = this.#link
    if (!sheet || (link && !this.#hearing)) return
    if (link) link.release()
    this.#hearing = false
    sheet.detach()
    this.#drag = null
    const surface = sheet.sheetElement
    surface.removeEventListener('pointerdown', this.#onPointerDown)
    surface.removeEventListener('pointermove', this.#onPointerMove)
    surface.removeEventListener('pointerup', this.#onPointerUp)
    surface.removeEventListener('pointercancel', this.#onPointerUp)
    sheet.element.removeEventListener('wheel', this.#onWheel)
    sheet.element.removeEventListener('gesturestart', this.#onGesture)
    sheet.element.removeEventListener('gesturechange', this.#onGesture)
    sheet.element.removeEventListener('gestureend', this.#onGestureEnd)
    if (this.#wheelSettling) clearTimeout(this.#wheelSettling)
    this.#wheelSettling = null
  }

  /** Whether a drag of `event`'s pointer moves the page: without the whole surface only with Ctrl or
   *  Cmd held; then a whiteboard's window always, and a fixed page larger than its surround, which a
   *  finger scrolls as the browser does. @param {PointerEvent} event @returns {boolean} */
  #draggable(event) {
    const sheet = this.#sheet
    if (!sheet || (!this.#wholeSurface && !(event.ctrlKey || event.metaKey))) return false
    if (this.pannable) return true
    const surround = sheet.element
    return sheet.drawn !== null && event.pointerType !== 'touch' &&
      (surround.scrollWidth > surround.clientWidth || surround.scrollHeight > surround.clientHeight)
  }

  /** @param {PointerEvent} event */
  #onPointerDown = (event) => {
    const sheet = this.#sheet
    if (!sheet || event.button !== 0 || !this.#draggable(event)) return
    event.preventDefault()
    this.#drag = { id: event.pointerId, x: event.clientX, y: event.clientY }
    this.#dragMoved = false
    const surface = sheet.sheetElement
    if (typeof surface.setPointerCapture === 'function') surface.setPointerCapture(event.pointerId)
    if (this.root) this.root.dataset.dragging = ''
  }

  /** @param {PointerEvent} event */
  #onPointerMove = (event) => {
    const sheet = this.#sheet
    const drag = this.#drag
    if (!sheet) return
    if (!drag && this.root) this.root.toggleAttribute('data-draggable', this.#draggable(event))
    if (!drag || event.pointerId !== drag.id) return
    const [dx, dy] = [event.clientX - drag.x, event.clientY - drag.y]
    drag.x = event.clientX
    drag.y = event.clientY
    if (dx || dy) this.#dragMoved = true
    if (!this.pannable) {
      sheet.element.scrollLeft -= dx
      sheet.element.scrollTop -= dy
      return
    }
    const u = sheet.unitsPerPixel()
    if (u && (dx || dy)) sheet.moveWindow((plane) => plane.pan(-dx * u, -dy * u))
  }

  /** A drag released: the view is remembered when it moved the page. @param {PointerEvent} event */
  #onPointerUp = (event) => {
    if (!this.#drag || event.pointerId !== this.#drag.id) return
    this.#drag = null
    if (this.root) delete this.root.dataset.dragging
    if (this.#dragMoved) this.#remember()
    this.#dragMoved = false
  }

  /**
   * On a whiteboard a wheel moves the window, and with Ctrl or Cmd held (which
   * is also how a trackpad pinch arrives) zooms it about the pointer. On a fixed
   * page the wheel scrolls, and with Ctrl or Cmd held steps the scale a level
   * for every WHEEL_STEP_PX of travel, about the pointer. Without the whole
   * surface a wheel without Ctrl or Cmd is left to what holds the page. A page
   * that keeps its view remembers it once a run of the wheel it took has settled.
   * @param {WheelEvent} event
   */
  #onWheel = (event) => {
    const sheet = this.#sheet
    const zoom = event.ctrlKey || event.metaKey
    if (!sheet || (!this.#wholeSurface && !zoom)) return
    if (!this.pannable && !(zoom && sheet.drawn !== null)) return
    event.preventDefault()
    if (this.#remembers) {
      if (this.#wheelSettling) clearTimeout(this.#wheelSettling)
      this.#wheelSettling = setTimeout(() => {
        this.#wheelSettling = null
        this.#remember()
      }, WHEEL_SETTLE_MS)
    }
    const px = event.deltaMode === 1 ? WHEEL_LINE_PX : event.deltaMode === 2 ? sheet.element.clientHeight : 1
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
    const u = sheet.unitsPerPixel()
    if (u && (dx || dy)) sheet.moveWindow((plane) => plane.pan(dx * u, dy * u))
  }

  /**
   * WebKit's pinch: `scale` is the pinch's total since it began. On a whiteboard
   * it zooms the window with the fingers; on a fixed page it steps the scale a
   * level each time it grows or shrinks by PINCH_STEP since the last step.
   * @param {Event} event
   */
  #onGesture = (event) => {
    const sheet = this.#sheet
    if (!sheet || (!this.pannable && sheet.drawn === null)) return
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

  /** A pinch released: the view is remembered. */
  #onGestureEnd = () => { this.#remember() }

  /** @param {number} factor @param {number} clientX @param {number} clientY */
  #zoomAt(factor, clientX, clientY) {
    const sheet = /** @type {InkSheet} */ (this.#sheet)
    const at = sheet.planeAt(clientX, clientY)
    if (!at) {
      this.zoomBy(factor)
      return
    }
    sheet.moveWindow((plane) => plane.zoomAbout(factor, at.x, at.y))
  }

  /**
   * Asks the host to make a document from this page's transcript, and says what
   * is under way and what came of it. A second ask while one is under way is
   * the same ask.
   * @returns {Promise<void>}
   */
  newDocument() {
    if (this.#making) return this.#making
    const make = this.#onNewDocument
    if (!make || !this.documentOffered) return Promise.resolve()
    this.#status.showPending(InkPageRenderer.Words.MAKING)
    this.#making = Promise.resolve()
      .then(make)
      .then(() => { this.#status.clear() }, (err) => {
        console.warn('[ink] a document could not be made from the transcript', err)
        this.#status.showResult(InkPageRenderer.Words.NOT_MADE)
      })
      .finally(() => {
        this.#making = null
        this.#makingChanged()
      })
    this.#makingChanged()
    return this.#making
  }

  /** Whether a New document is under way changed: the transcript side and the controls are drawn
   *  again, and the host is told. */
  #makingChanged() {
    this.#drawTranscript()
    this.#controlsChanged()
    if (this.#onMakingChanged) this.#onMakingChanged()
  }

  destroy() {
    if (this.#sizes) this.#sizes.disconnect()
    this.#sizes = null
    this.#dropSheet()
    if (this.#list) this.#list.destroy()
    if (this.#unwatch) this.#unwatch()
    this.#unwatch = null
    this.#prune(true)
    this.#status.clear()
    super.destroy()
  }

  #showMode() {
    if (!this.#inkSlot || !this.#transcriptEl) return
    const mode = this.mode
    this.#inkSlot.hidden = !this.inkShown
    this.#transcriptEl.hidden = mode !== InkPageRenderer.MODE.TRANSCRIPT
    if (this.root) {
      this.root.dataset.mode = mode
      this.root.toggleAttribute('data-side-by-side', this.sideBySide)
    }
    this.#drawHeader()
    this.showInk()
  }

  /**
   * The body was measured `width` across: when that moves it across SIDE_BY_SIDE_PX, the page is
   * shown again and the host told its sheet changed.
   * @param {number} width
   */
  #measured(width) {
    const wide = width >= InkPageRenderer.SIDE_BY_SIDE_PX
    if (wide === this.#wide) return
    this.#wide = wide
    this.#showMode()
    this.#sheetChanged()
  }

  #drawHeader() {
    if (!this.#headerBar) return
    this.#drawnControls = this.#controlsKey()
    this.#headerBar.update(this.block.payload, this)
  }

  /** @returns {string} the url of the page's image; '' for a page with none */
  #imageSrc() {
    return resolveImageSrc(String(this.#shown.image || ''), this._container)
  }

  #drawImage() {
    const sheet = this.#sheet
    if (sheet && !this.#link) {
      sheet.showImage(this.#imageSrc(), InkPageRenderer.Words.UNDRAWN)
      return
    }
    const image = this.#image
    if (!image) return
    const src = this.#imageSrc()
    image.hidden = !src
    if (src) { if (image.getAttribute('src') !== src) image.src = src }
    else image.removeAttribute('src')
    if (this.#undrawn) this.#undrawn.hidden = src !== ''
  }

  /**
   * A transcript block's current find match is `index` (null for none); it
   * shows the transcript when it is revealed, and goes on showing it while it
   * stays current. @param {string} id @param {number|null} index @param {boolean} reveal
   */
  #markShown(id, index, reveal) {
    if (index !== null && (reveal || this.#foundIn === id)) this.#showFound(id)
    else if (this.#foundIn === id) this.#showFound(null)
  }

  /** @param {string|null} id the transcript block whose match shows the transcript, or null */
  #showFound(id) {
    if (this.#foundIn === id) return
    this.#foundIn = id
    this.#showMode()
  }

  /** Stands a TranscriptBlockDrawer for the transcript block `id` in the lens's DrawnBlocks.
   *  @param {string} id @param {MarkDrawer} drawer */
  #relay(id, drawer) {
    const lens = this._drawnBlocks
    if (!lens) return
    const relayed = this.#relayed.get(id)
    if (relayed && relayed.drawer === drawer) { lens.redrawn(id); return }
    const standIn = new TranscriptBlockDrawer(id, drawer, {
      shown: (blockId, index, reveal) => this.#markShown(blockId, index, reveal),
      cleared: (blockId) => { if (this.#foundIn === blockId) this.#showFound(null) },
    })
    this.#relayed.set(id, standIn)
    lens.add(id, standIn)
  }

  /** Takes out of the lens's DrawnBlocks what stands for a transcript block no longer drawn, or
   *  with `all`, for every one. @param {boolean} [all] */
  #prune(all = false) {
    const lens = this._drawnBlocks
    for (const [id, standIn] of this.#relayed) {
      if (!all && this.#transcriptDrawn && this.#transcriptDrawn.of(id) === standIn.drawer) continue
      this.#relayed.delete(id)
      if (lens) lens.remove(id, standIn)
      if (!all && this.#foundIn === id) this.#showFound(null)
    }
  }

  /** @returns {string} what the transcript side draws, the transcript's elements aside, as one comparable string */
  #transcriptKey() {
    const shown = this.#shown
    return JSON.stringify([this.heading, this.status, String(shown.error || ''), String(shown.transcript_key || ''), this.#transcribes,
      this.transcribeLabel, this.documentOffered, this.making])
  }

  /** Draws the transcript side as the page now says it, when what it draws changed since it was last drawn. */
  #drawTranscript() {
    const notice = this.#notice, blocks = this.#blocks
    if (!notice || !blocks || !this.#list) return
    const S = InkPageRenderer.Status, W = InkPageRenderer.Words
    const key = this.#transcriptKey()
    const elements = this.transcript
    const shownTranscript = this.#shown.transcript
    if (key === this.#drawnTranscript && shownTranscript === this.#drawnElements) return
    this.#drawnTranscript = key
    this.#drawnElements = shownTranscript
    const status = this.status
    let text = ''
    let tone = ''
    switch (status) {
      case S.RUNNING: break
      case S.FAILED:
        text = String(this.#shown.error || '')
        tone = 'warn'
        break
      case S.STALE:
        text = W.STALE
        tone = 'warn'
        break
      case S.READY: break
      default:
        text = this.#transcribes ? W.INVITE : W.NONE
    }
    if (status === S.RUNNING) this.#status.showPending(W.RUNNING)
    else if (this.#status.text === W.RUNNING) this.#status.clear()
    notice.textContent = text
    notice.hidden = text === ''
    if (tone) notice.dataset.tone = tone
    else delete notice.dataset.tone
    const heading = /** @type {HTMLElement} */ (this.#heading)
    heading.textContent = this.heading
    heading.hidden = heading.textContent === ''
    const C = InkPageRenderer.Control
    for (const [button, id] of /** @type {const} */ ([[this.#transcribeButton, C.TRANSCRIBE], [this.#newDocumentButton, C.NEW_DOCUMENT]])) {
      if (!button) continue
      const control = this.control(id)
      button.textContent = control.label
      button.hidden = !control.offered
      button.disabled = control.disabled
    }
    this.#fitBar()
    this.#list.fill(blocks, elements)
    this.#prune()
    blocks.hidden = elements.length === 0
    if (status === S.STALE) blocks.dataset.stale = ''
    else delete blocks.dataset.stale
  }

  /** Hides the transcript's bar while it shows nothing. */
  #fitBar() {
    const bar = this.#bar
    if (bar) bar.hidden = [...bar.children].every((el) => /** @type {HTMLElement} */ (el).hidden)
  }

  /** @param {string} action @param {string} text @param {string} label @returns {HTMLButtonElement} */
  #button(action, text, label) {
    const button = document.createElement('button')
    button.type = 'button'
    button.dataset.inkAction = action
    button.textContent = text
    if (label) button.setAttribute('aria-label', label)
    return button
  }
}

registerBlockRenderer('ink-page', () => InkPageRenderer)
