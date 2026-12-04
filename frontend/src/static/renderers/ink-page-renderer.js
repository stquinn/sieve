// @ts-check
// InkPageRenderer — the ink-page kind's look-and-feel: one page of a Digital
// Note, shown one of two ways.
//
//   ink        — a slot for the page's ink. A host that draws ink puts its own
//                element there with hostInk(); with nothing hosted the slot
//                shows the page's `image`.
//   transcript — the page's transcript, its blocks drawn read-only through
//                QuestionListView, under a bar that says what state its
//                transcription is in (status) and offers Transcribe (retry(),
//                the base's verb) and, when the host set onNewDocument, New
//                document.
//
// A renderer is of one page: turning the page is a new renderer, and an update
// of this page redraws the transcript side and the image, never a hosted
// element. Without the right to change the page the host builds it read-only,
// which leaves no Transcribe button and makes retry() inert.

import { BlockRenderer } from './block-renderer.js'
import { QuestionListView } from './question-list-view.js'
import { ActionStatus } from './action-status.js'
import { resolveImageSrc } from './asset-urls.js'
import { registerBlockRenderer } from './block-kinds.js'

/** @typedef {import('../contract/sieve-block.js').SieveBlock} SieveBlock */
/** @typedef {import('./question-list.js').QuestionElement} QuestionElement */

export class InkPageRenderer extends BlockRenderer {
  static rootClass = 'ink-page-block'

  /** The two ways a page is shown. */
  static MODE = Object.freeze({ INK: 'ink', TRANSCRIPT: 'transcript' })

  /**
   * The state of a page's transcription; '' for a page never transcribed and
   * not being transcribed. It is read from the page's job status and whether it
   * has a transcript (`transcript_key`): DISPATCHED is RUNNING, ERROR and
   * TIMEOUT FAILED, PENDING with a transcript STALE, and COMPLETE, which a page
   * with no status is, READY with a transcript.
   */
  static Status = Object.freeze({ READY: 'ready', STALE: 'stale', RUNNING: 'running', FAILED: 'failed' })

  /** What the transcript side says. */
  static Words = Object.freeze({
    INVITE: 'This page has not been transcribed yet. Transcribing it turns the handwriting into text and the sketches into diagrams.',
    NONE: 'This page has no transcript.',
    RUNNING: 'Transcribing this page…',
    STALE: 'This page has changed since it was transcribed.',
    TRANSCRIBE: 'Transcribe this page',
    TRANSCRIBE_AGAIN: 'Transcribe again',
    TRY_AGAIN: 'Try again',
    NEW_DOCUMENT: 'New document',
    MAKING: 'Making a document…',
    NOT_MADE: 'Could not make a document',
  })

  static styles = /* css */ `
  .ink-page-block [hidden] { display: none; }

  .ink-page-block__ink { position: relative; width: 100%; height: 100%; }

  .ink-page-block__image { display: block; max-width: 100%; margin: 0 auto; }

  .ink-transcript { background: var(--theme-bg); }

  .ink-transcript__page {
    box-sizing: border-box;
    max-width: var(--theme-editorMeasure, 46rem);
    padding: 20px 24px 48px;
    font-size: var(--doc-size, 16px);
    color: var(--theme-text);
  }

  .ink-transcript__bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
    margin-bottom: 16px;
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

  .ink-transcript__bar button:hover { background: var(--theme-bgAlt); }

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
`

  /** @type {string} */ #mode = InkPageRenderer.MODE.INK
  /** @type {(() => Promise<void>)|null} */ #onNewDocument = null
  /** @type {(() => void)|null} */ #onMakingChanged = null
  /** @type {Promise<void>|null} the New document under way */ #making = null
  /** @type {ActionStatus} what is under way, or came of the last New document */ #status = new ActionStatus()
  /** @type {QuestionListView|null} */ #list = null
  /** @type {HTMLElement|null} */ #inkSlot = null
  /** @type {HTMLImageElement|null} */ #image = null
  /** @type {HTMLElement|null} the element a host put in the ink slot */ #hosted = null
  /** @type {HTMLElement|null} */ #transcriptEl = null
  /** @type {HTMLElement|null} */ #notice = null
  /** @type {HTMLButtonElement|null} */ #transcribeButton = null
  /** @type {HTMLButtonElement|null} */ #newDocumentButton = null
  /** @type {HTMLElement|null} */ #blocks = null

  /** @returns {HTMLElement|null} the transcript side, which a host scrolls; null before render() */
  get transcriptElement() { return this.#transcriptEl }

  /** @returns {string} the way the page is shown, a MODE member */
  get mode() { return this.#mode }

  /** @returns {string} the state of the page's transcription, a Status member or '' */
  get status() {
    const S = InkPageRenderer.Status
    const transcribed = String(this.block.payload.transcript_key || '') !== ''
    switch (String(this.block.payload.status || 'COMPLETE')) {
      case 'DISPATCHED': return S.RUNNING
      case 'ERROR':
      case 'TIMEOUT': return S.FAILED
      case 'PENDING': return transcribed ? S.STALE : ''
      default: return transcribed ? S.READY : ''
    }
  }

  /** @returns {ReadonlyArray<QuestionElement>} the page's transcript, in the page's order */
  get transcript() {
    const t = this.block.payload.transcript
    return Array.isArray(t) ? t.filter((e) => e && e.kind) : []
  }

  /** @returns {string} what the Transcribe button says; '' while none is offered */
  get transcribeLabel() {
    if (this.readOnly) return ''
    const S = InkPageRenderer.Status, W = InkPageRenderer.Words
    switch (this.status) {
      case '': return W.TRANSCRIBE
      case S.STALE: return W.TRANSCRIBE_AGAIN
      case S.FAILED: return W.TRY_AGAIN
      default: return ''
    }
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

  /** @returns {HTMLElement} the ink side, then the transcript side */
  buildBody() {
    const body = document.createElement('div')
    body.className = 'ink-page-block__body'

    this.#inkSlot = document.createElement('div')
    this.#inkSlot.className = 'ink-page-block__ink'
    this.#image = document.createElement('img')
    this.#image.className = 'ink-page-block__image'
    this.#image.alt = ''
    this.#inkSlot.append(this.#image)

    this.#transcriptEl = document.createElement('div')
    this.#transcriptEl.className = 'ink-transcript'
    const page = document.createElement('div')
    page.className = 'ink-transcript__page'
    const bar = document.createElement('div')
    bar.className = 'ink-transcript__bar'
    this.#notice = document.createElement('span')
    this.#notice.className = 'ink-transcript__notice'
    this.#newDocumentButton = this.#button('new-document', InkPageRenderer.Words.NEW_DOCUMENT, 'Make an ordinary document from this transcript')
    this.#newDocumentButton.addEventListener('click', () => { this.newDocument() })
    this.#transcribeButton = this.#button('transcribe', '', '')
    this.#transcribeButton.addEventListener('click', () => this.retry())
    bar.append(this.#notice, this.#status.element, this.#newDocumentButton, this.#transcribeButton)
    this.#blocks = document.createElement('div')
    this.#blocks.className = 'ink-transcript__blocks'
    page.append(bar, this.#blocks)
    this.#transcriptEl.append(page)
    this.#list = new QuestionListView(this._container, { drawnBlocks: this._drawnBlocks })

    body.append(this.#inkSlot, this.#transcriptEl)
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
  }

  /**
   * Shows the page one way and hides the other.
   * @param {string} mode a MODE member
   */
  setMode(mode) {
    const M = InkPageRenderer.MODE
    this.#mode = mode === M.TRANSCRIPT ? M.TRANSCRIPT : M.INK
    this.#showMode()
  }

  /**
   * Puts `element` in the ink slot in place of the page's image. The element
   * stays there through every update until another is hosted.
   * @param {HTMLElement} element
   */
  hostInk(element) {
    if (!this.#inkSlot) return
    if (this.#hosted && this.#hosted !== element && this.#hosted.parentNode === this.#inkSlot) this.#hosted.remove()
    this.#hosted = element
    this.#inkSlot.append(element)
    this.#drawImage()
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
    const button = /** @type {HTMLButtonElement} */ (this.#newDocumentButton)
    this.#status.showPending(InkPageRenderer.Words.MAKING)
    button.disabled = true
    this.#making = Promise.resolve()
      .then(make)
      .then(() => { this.#status.clear() }, (err) => {
        console.warn('[ink] a document could not be made from the transcript', err)
        this.#status.showResult(InkPageRenderer.Words.NOT_MADE)
      })
      .finally(() => {
        this.#making = null
        button.disabled = false
        if (this.#onMakingChanged) this.#onMakingChanged()
      })
    if (this.#onMakingChanged) this.#onMakingChanged()
    return this.#making
  }

  destroy() {
    if (this.#list) this.#list.destroy()
    this.#status.clear()
    super.destroy()
  }

  #showMode() {
    if (!this.#inkSlot || !this.#transcriptEl) return
    const transcript = this.#mode === InkPageRenderer.MODE.TRANSCRIPT
    this.#inkSlot.hidden = transcript
    this.#transcriptEl.hidden = !transcript
    if (this.root) this.root.dataset.mode = this.#mode
  }

  #drawImage() {
    const image = this.#image
    if (!image) return
    const src = this.#hosted ? '' : resolveImageSrc(String(this.block.payload.image || ''), this._container)
    image.hidden = !src
    if (src) { if (image.getAttribute('src') !== src) image.src = src }
    else image.removeAttribute('src')
  }

  #drawTranscript() {
    const notice = this.#notice, blocks = this.#blocks
    if (!notice || !blocks || !this.#list) return
    const S = InkPageRenderer.Status, W = InkPageRenderer.Words
    const status = this.status
    const elements = this.transcript
    let text = ''
    let tone = ''
    switch (status) {
      case S.RUNNING: break
      case S.FAILED:
        text = String(this.block.payload.error || '')
        tone = 'warn'
        break
      case S.STALE:
        text = W.STALE
        tone = 'warn'
        break
      case S.READY: break
      default:
        text = this.readOnly ? W.NONE : W.INVITE
    }
    if (status === S.RUNNING) this.#status.showPending(W.RUNNING)
    else if (!this.#making) this.#status.clear()
    notice.textContent = text
    notice.hidden = text === ''
    if (tone) notice.dataset.tone = tone
    else delete notice.dataset.tone
    const label = this.transcribeLabel
    const transcribe = /** @type {HTMLButtonElement} */ (this.#transcribeButton)
    transcribe.textContent = label
    transcribe.hidden = label === ''
    const newDocument = /** @type {HTMLButtonElement} */ (this.#newDocumentButton)
    newDocument.hidden = !this.documentOffered
    this.#list.fill(blocks, elements)
    blocks.hidden = elements.length === 0
    if (status === S.STALE) blocks.dataset.stale = ''
    else delete blocks.dataset.stale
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
