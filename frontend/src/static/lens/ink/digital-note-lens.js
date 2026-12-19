// @ts-check
// The reader's lens of a Digital Note, in two modes. In `page`, one page at a time
// as the tablet drew it, the committed strokes and the stroke under the pen
// arriving as they are written, and a whiteboard through a window the reader
// moves and zooms. In `transcript`, the page the reader is on as text and
// diagrams, which the reader asks for and can take away as a new document, beside
// the page while the surface has room for both.
// The reader is never moved: what is shown changes only by the reader's hand, and
// the page and the marks carry from one mode to the other. What it can do — open
// the page on the tablet, copy it, transcribe it, make a document of the transcript, go
// to the Live view, have the note named and summarised again — is one list,
// drawn as its context menu and, transcribing from the page and naming aside, in
// the toolbar; the page's Transcribe and New document are its renderer's controls
// (InkPageRenderer.control), which the surface's claim of the page's header leaves
// to the toolbar.
// Transcribing and naming are offered only while the container's abilities say
// `transcribe` and `describe`; without `transcribe` the transcript is offered
// only when some page has one. Both modes are one NotebookSurface, which changes
// mode without being replaced. It writes nothing of the note.

import { InkLens } from './ink-lens.js'
import { ToolbarButton } from '../../renderers/toolbar-button.js'
import { SurfaceEvent } from '../abstract-surface.js'
import { ActionList } from '../../renderers/action-list.js'
import { NotebookSurface } from './notebook-surface.js'
import { InkPageRenderer } from '../../renderers/ink-page-renderer.js'
import { TabletOpener } from './tablet-opener.js'

const { PAGE, TRANSCRIPT } = NotebookSurface.Mode

/** The modes a note is presented in; neither needs a seed. */
const MODES = Object.freeze([PAGE, TRANSCRIPT])

/** What the context menu's mode toggle says in each mode: what choosing it shows. */
const MODE_TOGGLE = Object.freeze({
  [PAGE]: Object.freeze({ text: 'Transcript', title: 'Show the transcript of the page as text and diagrams' }),
  [TRANSCRIPT]: Object.freeze({ text: 'Page', title: 'Show the page as it was written' }),
})

/** What the toolbar's view buttons say of each of the views (InkPageRenderer.SHOW). */
const VIEW = InkPageRenderer.SHOW
const VIEW_TITLES = Object.freeze({
  [VIEW.INK]: 'Show the page as it was written',
  [VIEW.BESIDE]: 'Show the page and its transcript side by side',
  [VIEW.TRANSCRIPT]: 'Show the transcript of the page as text and diagrams',
})

const PAGE_ONLY = Object.freeze([PAGE])
const TRANSCRIPT_ONLY = Object.freeze([TRANSCRIPT])

/** How long the reader stays on one page in Page view, with the window showing, before the host is told. */
const VIEWED_AFTER_MS = 3000

/** The page each page key turns by. */
const PAGE_KEYS = Object.freeze({ PageUp: -1, PageDown: 1 })

/** The fraction of a whiteboard's window each arrow key moves it by, across and down. */
const PAN_KEYS = Object.freeze({
  ArrowLeft: Object.freeze([-0.1, 0]),
  ArrowRight: Object.freeze([0.1, 0]),
  ArrowUp: Object.freeze([0, -0.1]),
  ArrowDown: Object.freeze([0, 0.1]),
})

/** The factor each zoom key zooms a whiteboard's window by, about its centre. */
const ZOOM_KEYS = Object.freeze({ '+': 1.25, '=': 1.25, '-': 0.8, '_': 0.8 })

export class DigitalNoteLens extends InkLens {
  /** What Refresh name and summary says: asking, asked, or that nothing could be asked. */
  static RefreshWords = Object.freeze({
    ASKING: 'Asking for a new name and summary…',
    ASKED: 'A new name and summary were asked for',
    FAILED: 'Could not ask for a new name and summary',
  })

  /** How long after a reveal over the surface showing a surface presented next is still taken to the
   *  same place, in milliseconds. */
  static REVEAL_OWED_MS = 3000

  /** @type {TabletOpener} */ #opener = new TabletOpener(this.provider, this.actionStatus, () => this.onSurfaceEvent(SurfaceEvent.TOOLBAR_CHANGED))
  /** @type {Promise<void>|null} the Refresh name and summary under way */ #refreshing = null
  /** @type {{leaf: string, seek: string, until: number}|null} the page the surface presented next is to reveal, the text sought on it, and when that lapses */ #revealing = null
  /** @type {string|null} the page in Page view the reader is on, timed or already told */ #viewing = null
  /** @type {ReturnType<typeof setTimeout>|null} */ #viewTimer = null
  #onVisibility = () => this.#watchView()

  /**
   * @param {string} uuid
   * @param {import('../abstract-editor.js').AbstractEditorOptions} [options]
   */
  constructor(uuid, options = {}) {
    super(uuid, options)
    document.addEventListener('visibilitychange', this.#onVisibility)
  }

  /** @protected @returns {ReadonlyArray<string>} */
  get _modes() { return MODES }

  /** The transcript when a page with one was asked to be revealed with text to seek, else the mode the
   *  reader left the note in, else `page`.
   *  @protected @returns {string} */
  get _defaultMode() {
    const revealing = this.#owed
    if (revealing && revealing.seek && this.#hasTranscript(revealing.leaf)) return TRANSCRIPT
    const view = /** @type {{mode?: string}|null} */ (this.viewState)
    return view && view.mode === TRANSCRIPT ? TRANSCRIPT : PAGE
  }

  /** @protected @returns {string} */
  get _blockMode() { return PAGE }

  /** @protected @returns {ReadonlyArray<string>} */
  get _seedlessModes() { return MODES }

  /** @returns {string} */
  get placeholder() { return '' }

  /** @override @protected @returns {ActionList} */
  _declareActions() {
    const page = () => (this.#notebook()?.mode === PAGE ? this.#notebook() : null)
    const transcript = () => (this.#notebook()?.mode === TRANSCRIPT ? this.#notebook() : null)
    const control = (/** @type {string} */ id) => transcript()?.pageControl(id) ?? null
    const C = InkPageRenderer.Control, W = InkPageRenderer.Words
    const opener = this.#opener
    return new ActionList([
      {
        id: 'open-on-tablet', label: 'Open on device', title: 'Open this page on the tablet the note was written on', modes: MODES,
        applies: () => opener.offered, enabled: () => !opener.opening, run: () => this.openOnTablet(),
      },
      {
        id: 'copy-page', label: 'Copy page', title: 'Copy the page as an image', modes: PAGE_ONLY,
        run: () => page()?.copyPage(),
      },
      {
        id: 'transcribe-page', label: W.TRANSCRIBE, title: W.TRANSCRIBE_TITLE, modes: PAGE_ONLY,
        applies: () => this.provider.canTranscribe() && page()?.shownPage != null,
        menuOnly: true, run: () => this.transcribeThisPage(),
      },
      {
        id: 'transcribe', label: () => control(C.TRANSCRIBE)?.label || '', title: W.TRANSCRIBE_TITLE, modes: TRANSCRIPT_ONLY,
        applies: () => !!control(C.TRANSCRIBE)?.offered, run: () => control(C.TRANSCRIBE)?.act(),
      },
      {
        id: 'new-document', label: W.NEW_DOCUMENT, title: W.NEW_DOCUMENT_TITLE, modes: TRANSCRIPT_ONLY,
        applies: () => !!control(C.NEW_DOCUMENT)?.offered, enabled: () => !control(C.NEW_DOCUMENT)?.disabled,
        run: () => control(C.NEW_DOCUMENT)?.act(),
      },
      {
        id: 'open-live', label: 'Go to Live', short: 'Live', className: 'tb-live', modes: PAGE_ONLY,
        title: 'This note is being written on the tablet: open the Live view',
        applies: () => !!page()?.liveView, run: () => page()?.openLive(),
      },
      {
        id: 'refresh-description', label: 'Refresh name and summary', short: 'Refresh name', modes: MODES,
        title: 'Ask for the note to be named and summarised again from its ink',
        applies: () => this.provider.canDescribe(), enabled: () => this.#refreshing === null, menuOnly: true, run: () => this.refreshDescription(),
      },
    ])
  }

  /** @returns {NotebookSurface|null} the surface presented, once it is */
  #notebook() { return this.surface instanceof NotebookSurface ? this.surface : null }

  /** @returns {boolean} whether the transcript is offered: while pages can be transcribed,
   *  while it is shown, or while some page has a transcript to read */
  get #transcriptOffered() {
    const notebook = this.#notebook()
    return this.provider.canTranscribe() || this.mode === TRANSCRIPT || (!!notebook && notebook.anyTranscript)
  }

  /**
   * @override — no toggle while the transcript is not offered.
   * @returns {import('../abstract-editor.js').ModeToggleFace|null}
   */
  get modeToggleFace() { return this.#transcriptOffered ? super.modeToggleFace : null }

  /**
   * Asks the tablet the note came from to open it at the page the reader is on.
   * @returns {Promise<void>}
   */
  openOnTablet() {
    const notebook = this.#notebook()
    return this.#opener.open(notebook ? notebook.shownPage : null)
  }

  /**
   * Transcribes the page the reader is on: in the transcript, as the page's Transcribe control does;
   * on the page, by showing the transcript, which has the page transcribed when it has
   * never been. Without the `transcribe` ability it does nothing.
   * @returns {Promise<void>}
   */
  transcribeThisPage() {
    if (!this.provider.canTranscribe()) return Promise.resolve()
    const notebook = this.#notebook()
    if (notebook && notebook.mode === TRANSCRIPT) {
      notebook.pageControl(InkPageRenderer.Control.TRANSCRIBE)?.act()
      return Promise.resolve()
    }
    return this.setMode(TRANSCRIPT).then((changed) => {
      const shown = this.#notebook()
      if (!shown || shown.mode !== TRANSCRIPT) return
      shown.transcribeIfUntranscribed()
      if (changed) this.focus()
    })
  }

  /**
   * Asks for the note to be named and summarised again, saying in the action
   * status that it is asking and then what came of it. A second ask while one is
   * under way is the same ask.
   * @returns {Promise<void>}
   */
  refreshDescription() {
    if (this.#refreshing) return this.#refreshing
    const W = DigitalNoteLens.RefreshWords
    const status = this.actionStatus
    this.#refreshing = new Promise((resolve) => { resolve(this.provider.refreshDescription()) })
      .then(() => status.showResult(W.ASKED), (err) => {
        console.warn('[ink] the note could not be named again', err)
        const said = typeof err === 'string' ? err : err instanceof Error ? err.message : ''
        status.showResult(said || W.FAILED)
      })
      .finally(() => {
        this.#refreshing = null
        this.onSurfaceEvent(SurfaceEvent.TOOLBAR_CHANGED)
      })
    status.showPending(W.ASKING)
    return this.#refreshing
  }

  /**
   * @override — what a surface shows having changed may be the reader on
   * another page, or out of Page view.
   * @param {import('../abstract-surface.js').SurfaceEventMsg} event
   */
  onSurfaceEvent(event) {
    super.onSurfaceEvent(event)
    this.#watchView()
  }

  /** @override */
  unmount() {
    this.#stopWatching()
    super.unmount()
  }

  /** @override */
  destroy() {
    document.removeEventListener('visibilitychange', this.#onVisibility)
    this.#stopWatching()
    super.destroy()
  }

  /**
   * Times the reader's stay on the page shown in Page view while the window
   * shows, and tells the host once they have stayed VIEWED_AFTER_MS on it, once a
   * stay. Another page, another mode or a hidden window starts the wait again.
   */
  #watchView() {
    const notebook = this.#notebook()
    const page = notebook && notebook.mode === PAGE && !document.hidden ? notebook.shownPage || null : null
    if (page === this.#viewing) return
    this.#stopWatching()
    this.#viewing = page
    if (page === null) return
    this.#viewTimer = setTimeout(() => {
      this.#viewTimer = null
      this.provider.pageViewed(page)
    }, VIEWED_AFTER_MS)
  }

  #stopWatching() {
    if (this.#viewTimer !== null) clearTimeout(this.#viewTimer)
    this.#viewTimer = null
    this.#viewing = null
  }

  /** @override @protected @param {string} mode
   *  @returns {import('../abstract-editor.js').ModeToggleFace} */
  _modeToggleFace(mode) {
    const next = this.#choices().find((c) => c.value === this.#nextView())
    return next && next.value === VIEW.BESIDE ? { text: next.label, title: VIEW_TITLES[next.value] } : MODE_TOGGLE[mode === TRANSCRIPT ? TRANSCRIPT : PAGE]
  }

  /**
   * The toolbar chooses the view with one button for each choice the page shown offers
   * (InkPageRenderer.showChoices), the one shown pressed, a disabled choice disabled. None while
   * the transcript is not offered.
   * @override @protected
   * @returns {ToolbarButton[]}
   */
  _modeButtons() {
    if (!this.#transcriptOffered) return []
    const now = (/** @type {string} */ view) => this.#choices().find((c) => c.value === view)
    return this.#choices().map((choice) => new ToolbarButton({
      id: 'tb-view-' + choice.value, text: choice.label, title: VIEW_TITLES[/** @type {keyof typeof VIEW_TITLES} */ (choice.value)],
      enabled: () => !now(choice.value)?.disabled,
      active: () => this.view === choice.value,
      onClick: () => { this.showView(choice.value) },
    }))
  }

  /** @returns {ReadonlyArray<import('../../renderers/ink-page-renderer.js').ControlChoice>} the views the
   *  page shown offers; none while no page is shown */
  #choices() {
    return this.#notebook()?.pageControl(InkPageRenderer.Control.MODE)?.choices || []
  }

  /** @returns {string} the view after the one shown, among those that can be chosen now, wrapping
   *  round; the one shown while there is no other */
  #nextView() {
    const views = this.#choices().filter((c) => !c.disabled).map((c) => c.value)
    return views.length ? views[(views.indexOf(this.view) + 1) % views.length] : this.view
  }

  /** @returns {string} the view shown, an InkPageRenderer.SHOW member */
  get view() {
    if (this.mode !== TRANSCRIPT) return VIEW.INK
    return this.#notebook()?.inkShown ? VIEW.BESIDE : VIEW.TRANSCRIPT
  }

  /**
   * Shows `view`. Side by side and the transcript are the transcript mode, with the ink beside it or
   * without (InkPageRenderer.show); which of the two is chosen holds for every page of the note.
   * @param {string} view an InkPageRenderer.SHOW member
   * @returns {Promise<boolean>}
   */
  showView(view) {
    if (view === VIEW.INK) return this.setMode(PAGE)
    const notebook = this.#notebook()
    if (notebook && notebook.roomForBoth) notebook.setInkBeside(view === VIEW.BESIDE)
    return this.setMode(TRANSCRIPT)
  }


  /**
   * Mod+Enter steps through the views (toggleMode). Bare PageUp and PageDown turn the
   * page in either. On a whiteboard shown as a page, where the surround does not
   * scroll, the bare arrows move the window and `+`/`=` and `-`/`_` zoom it,
   * Shift allowed since it is how `+` is typed. Nothing else with Alt, Ctrl or
   * Cmd is claimed.
   * @param {KeyboardEvent} event
   * @returns {boolean}
   */
  claimKey(event) {
    if (event.key === 'Enter' && (event.metaKey || event.ctrlKey) && !event.altKey && !event.shiftKey) {
      if (this.#transcriptOffered) this.toggleMode()
      return true
    }
    const surface = this.#notebook()
    if (!surface) return false
    if (event.altKey || event.ctrlKey || event.metaKey) return false
    const key = event.key
    if (surface.mode === PAGE) {
      if (Object.hasOwn(ZOOM_KEYS, key)) return surface.zoomBy(ZOOM_KEYS[/** @type {keyof typeof ZOOM_KEYS} */ (key)])
      if (event.shiftKey) return false
      if (Object.hasOwn(PAN_KEYS, key)) {
        const [fx, fy] = PAN_KEYS[/** @type {keyof typeof PAN_KEYS} */ (key)]
        return surface.panBy(fx, fy)
      }
    }
    if (event.shiftKey || !Object.hasOwn(PAGE_KEYS, key)) return false
    surface.turn(PAGE_KEYS[/** @type {keyof typeof PAGE_KEYS} */ (key)])
    return true
  }
  /**
   * @override — steps to the next of the views that can be shown now (InkPageRenderer.SHOW), the
   * keyboard going to the surface.
   * @returns {Promise<boolean>} whether the mode changed
   */
  toggleMode() {
    const mode = this.mode
    return this.showView(this.#nextView()).then(() => {
      this.focus()
      return this.mode !== mode
    })
  }

  /**
   * @override — brings the page `leaf` into view. With `seek`, on a page that has
   * a transcript, the transcript is shown, scrolled to the first of its blocks
   * whose text holds `seek`; otherwise the page is shown in whichever mode is
   * showing. The surface presented next opens there too, once, over where the
   * reader last left the note: whenever that is when none is showing, and within
   * REVEAL_OWED_MS when one is, since the host asks at the activation an open
   * causes, which is followed by the lens being presented again. A page the note
   * does not list changes nothing.
   * @param {string} leaf a page id
   * @param {string} [seek] the text looked for on the page
   */
  reveal(leaf, seek) {
    if (typeof leaf !== 'string' || !leaf) return
    const sought = typeof seek === 'string' ? seek.trim() : ''
    const notebook = this.#notebook()
    this.#revealing = { leaf, seek: sought, until: notebook ? Date.now() + DigitalNoteLens.REVEAL_OWED_MS : Infinity }
    if (!notebook) return
    const transcript = sought !== '' && this.#hasTranscript(leaf)
    if (transcript) this.setMode(TRANSCRIPT)
    notebook.reveal(leaf, transcript ? sought : '')
  }

  /** @returns {{leaf: string, seek: string}|null} what the surface presented next is to reveal, unless that has lapsed */
  get #owed() {
    const revealing = this.#revealing
    return revealing && Date.now() <= revealing.until ? revealing : null
  }

  /** @param {string} pageId @returns {boolean} whether the provider's page `pageId` has a transcript */
  #hasTranscript(pageId) {
    const transcript = /** @type {any} */ (this.provider.getBlock(pageId))?.attrs?.transcript
    return Array.isArray(transcript) && transcript.length > 0
  }

  /**
   * @protected
   * @param {string} mode
   * @returns {NotebookSurface}
   */
  _createSurface(mode) {
    const view = /** @type {import('./notebook-surface.js').ReaderView|null} */ (this._handedViewState)
    const surface = new NotebookSurface(this.provider, this, { mode, view, transcribes: this.provider.canTranscribe(), inkPages: this.inkPages, lensHost: this.lensHost })
    const revealing = this.#owed
    if (revealing !== null) surface.reveal(revealing.leaf, mode === TRANSCRIPT ? revealing.seek : '')
    this.#revealing = null
    return surface
  }
}
