// @ts-check
// InkPageRenderer: one page of a Digital Note, as its ink or its transcript.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { getStroke } from 'perfect-freehand'
import { InkPageRenderer } from '../src/static/renderers/ink-page-renderer.js'
import { InkChange } from '../src/static/generated/bindings/sieve/sieve/notebook/models.js'
import { getBlockRenderer } from '../src/static/renderers/block-renderers.js'
import { SieveBlock } from '../src/static/contract/sieve-block.js'
import { DrawnBlocks } from '../src/static/renderers/drawn-blocks.js'
import { PageNames } from '../src/static/renderers/page-names.js'
import { documentAssetUrl } from '../src/static/renderers/asset-urls.js'
import { closeLightbox } from '../src/static/ui/media-lightbox.js'
import { FakeHighlights } from './helpers/fake-highlights.js'
import { FakeLensHost } from './helpers/fake-lens-host.js'
import {
  FakeInkProvider, Frames, NotebookWire, Resizes, begin, drag, expectWindow, exportPage, inkPagesOver, layOut, layer, noteAttrs, originOf, pen, points, settle, shownWindow, strokeEls, svgOf, wheel,
} from './helpers/ink-lens-rig.js'

const DOC = '0198a1b2-0000-7000-8000-000000000001'
const PAGE = '0198a1b2-0000-7000-8000-0000000000aa'
const W = InkPageRenderer.Words

/** A page's wire shape: every key present, empty when the page has none.
 *  @param {Record<string, any>} [over] */
function page(over = {}) {
  return new SieveBlock('ink-page', {
    id: PAGE, name: '', image: `sieve://${DOC}/page-${PAGE}.png`, transcript: [],
    transcript_key: '', status: 'COMPLETE', error: '', ...over,
  })
}

const TRANSCRIBED = { transcript: [{ kind: 'prose', attrs: { id: 't1', content: 'Buy milk' } }], transcript_key: 'k1', status: 'COMPLETE' }
const M = InkPageRenderer.MODE

/** The provider of the note a page is drawn in, which can transcribe its pages unless `transcribes` is false.
 *  @param {boolean} [transcribes] */
const noteProvider = (transcribes = true) => ({
  getUuid: () => DOC, canTranscribe: () => transcribes,
  subscribeFeed: vi.fn(), unsubscribeFeed: vi.fn(),
})

/** What a page wrote to its block through its host's editor, as `[blockId, patch]` in order. @param {FakeLensHost} host */
const writes = (host) => host.ops('update-block').map((op) => [op.blockId, op.attrs])

/** @param {SieveBlock} block @param {import('../src/static/renderers/ink-page-renderer.js').InkPageOptions & {transcribes?: boolean}} [options] */
function mount(block, options = {}) {
  const provider = noteProvider(options.transcribes)
  const lensHost = new FakeLensHost()
  const renderer = new InkPageRenderer(block, /** @type {any} */ (provider), undefined, { lensHost, ...options })
  const dom = renderer.render()
  return { renderer, provider, lensHost, dom, ...parts(dom) }
}

/** The parts of a page drawn as `dom`. @param {HTMLElement} dom */
function parts(dom) {
  const q = (/** @type {string} */ sel) => /** @type {HTMLElement} */ (dom.querySelector(sel))
  return {
    ink: () => q('.ink-page-block__ink'),
    image: () => /** @type {HTMLImageElement} */ (q('.ink-page-block__image')),
    transcript: () => q('.ink-transcript'),
    notice: () => q('.ink-transcript__notice'),
    heading: () => q('.ink-transcript__heading'),
    bar: () => q('.ink-transcript__bar'),
    transcribe: () => /** @type {HTMLButtonElement} */ (q('[data-ink-action="transcribe"]')),
    newDocument: () => /** @type {HTMLButtonElement} */ (q('[data-ink-action="new-document"]')),
    status: () => q('.action-status'),
    title: () => q('.ink-page-block__title'),
    toggle: (/** @type {string} */ mode) => q(`.sieve-block__toggle-btn[data-value="${mode}"]`),
    active: () => q('.sieve-block__toggle-btn--active').dataset.value,
    expandButton: () => q('.sieve-block__expand-btn'),
    undrawn: () => q('.ink-page-block__undrawn'),
    photo: () => /** @type {HTMLImageElement} */ (q('.ink-page__photo')),
    surround: () => q('.ink-page__surround'),
  }
}

/** Loads the image a page made from an image draws on its sheet, as a browser would, at its natural
 *  `width` by `height`, laid out at `shown` CSS pixels wide. @param {HTMLElement} dom
 *  @param {number} width @param {number} height @param {number} [shown] */
function loadPhoto(dom, width, height, shown = width) {
  const photo = parts(dom).photo()
  Object.defineProperty(photo, 'naturalWidth', { value: width, configurable: true })
  Object.defineProperty(photo, 'naturalHeight', { value: height, configurable: true })
  photo.getBoundingClientRect = () => /** @type {DOMRect} */ ({ left: 100, top: 50, width: shown, height: shown * height / width, right: 100 + shown, bottom: 50 + shown * height / width, x: 100, y: 50 })
  photo.dispatchEvent(new Event('load'))
}

/** Presses `button` as a pointer does. @param {HTMLElement} button */
function press(button) {
  button.dispatchEvent(new MouseEvent('mousedown', { button: 0, bubbles: true, cancelable: true }))
}

describe('InkPageRenderer', () => {
  it('is the ink-page kind\'s renderer', () => {
    expect(getBlockRenderer('ink-page')).toBe(InkPageRenderer)
  })

  /** Presses the toggle's `mode`, as a reader chooses. @param {string} mode */
  const reader = (mode) => (/** @type {ReturnType<typeof mount>} */ m) => press(m.toggle(mode))
  /** Sets `mode`, as a host chooses. @param {string} mode */
  const host = (mode) => (/** @type {ReturnType<typeof mount>} */ m) => m.renderer.setMode(mode)

  it.each([
    ['with a transcript, unchosen, opens on it', TRANSCRIBED, null, null, M.TRANSCRIPT, M.TRANSCRIPT],
    ['with none, unchosen, opens on the page', {}, null, null, M.INK, M.INK],
    ['unchosen, turns to its first transcript', {}, null, TRANSCRIBED, M.INK, M.TRANSCRIPT],
    ['unchosen, turns back to the page when its transcript goes', TRANSCRIBED, null, {}, M.TRANSCRIPT, M.INK],
    ['chosen by a reader, keeps the page through its first transcript', {}, reader(M.INK), TRANSCRIBED, M.INK, M.INK],
    ['chosen by a host, keeps the page through its first transcript', {}, host(M.INK), TRANSCRIBED, M.INK, M.INK],
    ['chosen by a reader, keeps its transcript through an update', TRANSCRIBED, reader(M.TRANSCRIPT), { ...TRANSCRIBED, name: 'Plans' }, M.TRANSCRIPT, M.TRANSCRIPT],
  ])('a page %s', (_name, attrs, choose, updated, before, after) => {
    const m = mount(page(attrs))
    if (choose) choose(m)
    expect([m.renderer.mode, m.active(), m.transcript().hidden]).toEqual([before, before, before !== M.TRANSCRIPT])
    if (updated) m.renderer.update(page(updated))
    expect([m.renderer.mode, m.active(), m.transcript().hidden]).toEqual([after, after, after !== M.TRANSCRIPT])
  })

  it('shows one mode and hides the other', () => {
    const m = mount(page(TRANSCRIBED))
    m.renderer.setMode(InkPageRenderer.MODE.INK)
    expect([m.ink().hidden, m.transcript().hidden]).toEqual([false, true])
    m.renderer.setMode(InkPageRenderer.MODE.TRANSCRIPT)
    expect([m.ink().hidden, m.transcript().hidden]).toEqual([true, false])
    expect(m.dom.textContent).toContain('Buy milk')
    m.renderer.setMode(InkPageRenderer.MODE.INK)
    expect([m.ink().hidden, m.transcript().hidden]).toEqual([false, true])
  })

  it('a page with no origin, handed the port, draws its image on its own sheet through an update, and asks the port for nothing', () => {
    const inkPages = { page: vi.fn() }
    const m = mount(page(), { mode: M.INK, inkPages })
    const photo = m.photo()
    expect([photo.getAttribute('src'), m.image(), m.renderer.inkDrawn]).toEqual([documentAssetUrl(DOC, `sieve://${DOC}/page-${PAGE}.png`), null, false])
    loadPhoto(m.dom, 600, 800)
    m.renderer.update(page(TRANSCRIBED))
    m.renderer.setMode(M.INK)
    expect([m.photo(), m.renderer.inkDrawn, m.surround().contains(photo)]).toEqual([photo, true, true])
    expect(inkPages.page).not.toHaveBeenCalled()
    expect(m.provider.subscribeFeed).not.toHaveBeenCalled()
  })

  it('a page with an origin, handed no port, shows its image through an update', () => {
    const attrs = { origin: originOf(DOC, PAGE) }
    const inkPages = { page: vi.fn() }
    const m = mount(page(attrs), { mode: M.INK, inkPages: null })
    expect(m.image().hidden).toBe(false)
    expect(m.image().getAttribute('src')).toBe(documentAssetUrl(DOC, `sieve://${DOC}/page-${PAGE}.png`))
    m.renderer.update(page({ ...attrs, ...TRANSCRIBED }))
    expect([m.image().hidden, m.dom.querySelector('.ink-page__surround')]).toEqual([false, null])
    expect(inkPages.page).not.toHaveBeenCalled()
    expect(m.provider.subscribeFeed).not.toHaveBeenCalled()
  })

  it.each([
    ['never transcribed', {}, '', W.INVITE, 'Transcribe this page', false],
    ['with no status', { status: undefined }, '', W.INVITE, 'Transcribe this page', false],
    ['waiting, never transcribed', { status: 'PENDING' }, '', W.INVITE, 'Transcribe this page', false],
    ['being transcribed', { status: 'DISPATCHED' }, 'running', '', '', false],
    ['failed', { status: 'ERROR', error: 'The model failed.' }, 'failed', 'The model failed.', 'Try again', false],
    ['timed out', { status: 'TIMEOUT', error: 'cli timeout after 60 seconds' }, 'failed', 'cli timeout after 60 seconds', 'Try again', false],
    ['changed since', { ...TRANSCRIBED, status: 'PENDING' }, 'stale', W.STALE, 'Transcribe again', false],
    ['stopped, never transcribed', { status: 'STOPPED' }, '', W.INVITE, 'Transcribe this page', false],
    ['stopped, transcribed before', { ...TRANSCRIBED, status: 'STOPPED' }, 'stale', W.STALE, 'Transcribe again', false],
    ['ready', TRANSCRIBED, 'ready', '', '', true],
  ])('says what a page %s says', (_name, attrs, status, notice, transcribe, offered) => {
    const m = mount(page(attrs))
    m.renderer.onNewDocument = () => Promise.resolve()
    expect(m.renderer.status).toBe(status)
    expect(m.notice().hidden ? '' : m.notice().textContent).toBe(notice)
    expect(m.transcribe().hidden ? '' : m.transcribe().textContent).toBe(transcribe)
    expect(m.newDocument().hidden).toBe(!offered)
    expect(m.status().textContent).toBe(status === 'running' ? W.RUNNING : '')
  })

  it('redraws its status when the page is updated, and clears a status that went back to empty', () => {
    const m = mount(page({ status: 'ERROR', error: 'boom' }))
    m.renderer.update(page({ status: 'DISPATCHED' }))
    expect(m.status().textContent).toBe(W.RUNNING)
    expect(m.notice().hidden).toBe(true)
    m.renderer.update(page(TRANSCRIBED))
    expect(m.status().textContent).toBe('')
    expect(m.dom.textContent).toContain('Buy milk')
  })

  it.each([
    ['never transcribed', {}, W.TRANSCRIBE, false, true],
    ['failed', { status: 'ERROR', error: 'The model failed.' }, W.TRY_AGAIN, false, true],
    ['changed since', { ...TRANSCRIBED, status: 'PENDING' }, W.TRANSCRIBE_AGAIN, false, true],
    ['being transcribed', { status: 'DISPATCHED' }, '', false, true],
    ['ready', { ...TRANSCRIBED, tags: ['kubernetes'] }, '', true, false],
  ])('describes Transcribe and New document on a page %s, and a host claiming its header draws them in place of its bar', async (_name, attrs, transcribe, offered, barShown) => {
    const C = InkPageRenderer.Control
    const claimed = (/** @type {any} */ _r, /** @type {string} */ region) => region !== 'header'
    const renderer = new InkPageRenderer(page(attrs), /** @type {any} */ (noteProvider()), claimed, { lensHost: new FakeLensHost() })
    const p = parts(renderer.render())
    /** @type {(v?: unknown) => void} */ let made = () => {}
    renderer.onNewDocument = () => new Promise((resolve) => { made = resolve })
    const described = () => [C.TRANSCRIBE, C.NEW_DOCUMENT].map((id) => {
      const c = renderer.control(id)
      return [c.offered, c.offered ? c.label : '', c.disabled]
    })
    expect(described()).toEqual([[transcribe !== '', transcribe, false], [offered, offered ? W.NEW_DOCUMENT : '', false]])
    expect([p.transcribe(), p.newDocument(), p.bar().hidden]).toEqual([null, null, !barShown])
    if (!offered) return
    renderer.control(C.NEW_DOCUMENT).act()
    expect([described()[1], p.status().textContent, p.bar().hidden]).toEqual([[true, W.NEW_DOCUMENT, true], W.MAKING, false])
    await settle()
    made()
    await renderer.newDocument()
    expect([described()[1], p.bar().hidden]).toEqual([[true, W.NEW_DOCUMENT, false], true])
  })

  it.each([
    ['named, by its name', { name: ' Plans ' }, 'Plans'],
    ['named by a date, by that date spelled', { name: '2026-12-19' }, PageNames.spelled('2026-12-19')],
    ['unnamed, outside its notebook, by nothing', {}, ''],
  ])('heads its transcript, a page %s, with no block of it', (_name, over, heading) => {
    const drawnBlocks = new DrawnBlocks()
    const m = mount(page({ ...TRANSCRIBED, ...over }), { drawnBlocks })
    expect([m.renderer.heading, m.heading().hidden ? '' : m.heading().textContent]).toEqual([heading, heading])
    expect([m.renderer.copyText(), m.heading().closest('.ink-transcript__blocks'), drawnBlocks.of('t1')?.markedText]).toEqual(['Buy milk', null, 'Buy milk'])
  })

  it('runs the page\'s job in its container when Transcribe is pressed', () => {
    const m = mount(page())
    m.transcribe().click()
    expect(m.lensHost.editor?.RetryBlockJob.mock.calls).toEqual([[DOC, PAGE]])
  })

  it.each([
    ['never transcribed', {}, {}, W.TRANSCRIBE],
    ['transcribed', { ...TRANSCRIBED, transcript_key: `sieve://${DOC}/page-${PAGE}.png` }, {}, W.REPLAY],
    ['transcribed, in a container that cannot transcribe', TRANSCRIBED, { transcribes: false }, ''],
    ['transcribed, read-only', TRANSCRIBED, { readOnly: true }, ''],
    ['being transcribed', { status: 'DISPATCHED' }, {}, ''],
    ['failed', { status: 'ERROR', error: 'The model failed.' }, {}, W.TRY_AGAIN],
  ])('a page made from an image %s offers its job run again as a notebook\'s page does', (_name, over, options, label) => {
    expect(mount(page(over), options).renderer.runAgainLabel).toBe(label)
  })

  it.each([
    ['read-only', { readOnly: true }],
    ['in a container that cannot transcribe', { transcribes: false }],
  ])('%s, offers no Transcribe, asks nothing, and says only that a page has no transcript', (_name, options) => {
    const m = mount(page(), options)
    expect(m.transcribe().hidden).toBe(true)
    expect(m.notice().textContent).toBe(W.NONE)
    m.renderer.retry()
    expect(m.lensHost.editor?.RetryBlockJob).not.toHaveBeenCalled()
  })

  it('draws New document only when the host set it, and says when one could not be made', async () => {
    const m = mount(page(TRANSCRIBED))
    expect(m.newDocument().hidden).toBe(true)
    const make = vi.fn(() => Promise.reject(new Error('no')))
    m.renderer.onNewDocument = make
    expect(m.newDocument().hidden).toBe(false)
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    await m.renderer.newDocument()
    warn.mockRestore()
    expect(make).toHaveBeenCalledOnce()
    expect(m.status().textContent).toBe(W.NOT_MADE)
  })

  it('puts a transcript\'s blocks in the DrawnBlocks it was given, and takes them out when destroyed', () => {
    const drawnBlocks = new DrawnBlocks()
    const m = mount(page(TRANSCRIBED), { drawnBlocks })
    expect(drawnBlocks.of('t1')).not.toBeNull()
    expect(drawnBlocks.of(PAGE)).toBe(m.renderer)
    m.renderer.destroy()
    expect(drawnBlocks.of('t1')).toBeNull()
  })

  it.each([
    ['live, remembers each mode chosen in its view', {}, [[PAGE, { view: { mode: M.INK } }], [PAGE, { view: { mode: M.TRANSCRIPT } }]]],
    ['read-only, keeps the mode chosen and writes nothing', { readOnly: true }, []],
    ['given the whole surface, writes nothing', { wholeSurface: true }, []],
  ])('%s, changes its mode by its header\'s toggle, which reads Page and Transcript', (_name, options, written) => {
    const m = mount(page(TRANSCRIBED), options)
    expect([m.toggle(M.INK).textContent, m.toggle(M.TRANSCRIPT).textContent]).toEqual([W.PAGE, W.TRANSCRIPT])
    press(m.toggle(M.INK))
    expect([m.renderer.mode, m.active(), m.ink().hidden, m.transcript().hidden]).toEqual([M.INK, M.INK, false, true])
    press(m.toggle(M.TRANSCRIPT))
    press(m.toggle(M.TRANSCRIPT))
    expect([m.renderer.mode, m.active(), m.ink().hidden, m.transcript().hidden]).toEqual([M.TRANSCRIPT, M.TRANSCRIPT, true, false])
    expect(writes(m.lensHost)).toEqual(written)
  })

  it.each([
    ['a mode, chosen, holds through its first transcript', { mode: M.INK }, {}, TRANSCRIBED, M.INK],
    ['no mode leaves the default, which turns to its first transcript', { scale: 150 }, {}, TRANSCRIBED, M.TRANSCRIPT],
    ['a mode is not read with the whole surface', { mode: M.INK }, { wholeSurface: true }, TRANSCRIBED, M.TRANSCRIPT],
    ['nothing it can use is no view', { mode: 'sideways', scale: 33, window: { x0: 'a' } }, {}, {}, M.INK],
  ])('opens from a view in its block: %s', (_name, view, options, updated, after) => {
    const m = mount(page({ view }), options)
    m.renderer.update(page({ view, ...updated }))
    expect(m.renderer.mode).toBe(after)
    expect(writes(m.lensHost)).toEqual([])
  })

  it('moves its toggle when a host sets its mode', () => {
    const m = mount(page(TRANSCRIBED))
    m.renderer.setMode(M.INK)
    expect(m.active()).toBe(M.INK)
    m.renderer.setMode(M.TRANSCRIPT)
    expect(m.active()).toBe(M.TRANSCRIPT)
  })

  it.each([
    ['named, with no origin, by its name', { name: ' Plans ' }, 'Plans'],
    ['unnamed, with no origin, by nothing', {}, null],
    ['named, with an origin and no port, by its name', { name: 'Plans', origin: `sieve://${DOC}/${PAGE}` }, 'Plans'],
  ])('is titled, %s', (_name, over, title) => {
    expect(mount(page(over)).title()?.textContent ?? null).toBe(title)
  })

  it('offers Open in notebook while it names its origin and a host hears its open, and hands the host its origin', () => {
    const origin = `sieve://${DOC}/${PAGE}`
    const opened = vi.fn()
    const open = (/** @type {HTMLElement} */ dom) => /** @type {HTMLElement|null} */ (dom.querySelector(`.ink-page-block__control[title="${W.OPEN_IN_NOTEBOOK}"]`))
    const m = mount(page({ origin }))
    expect([open(m.dom), m.renderer.control(InkPageRenderer.Control.OPEN).offered]).toEqual([null, false])
    const off = m.renderer.onOpen(opened)
    const header = [...m.dom.querySelectorAll('.sieve-block__header > *')].map((el) => el.getAttribute('title') ?? el.className)
    expect(header.slice(-2)).toEqual([W.OPEN_IN_NOTEBOOK, 'sieve-block__expand-btn'])
    press(/** @type {HTMLElement} */ (open(m.dom)))
    expect(opened.mock.calls).toEqual([[{ uri: origin, file: false }]])
    off()
    expect(open(m.dom)).toBeNull()
    const bare = mount(page())
    bare.renderer.onOpen(opened)
    bare.renderer.openInNotebook()
    expect([open(bare.dom), opened.mock.calls.length]).toEqual([null, 1])
  })

  it('expands to its image, and offers no expand without one', () => {
    const m = mount(page({ name: 'Plans' }))
    press(m.expandButton())
    const shown = /** @type {HTMLImageElement} */ (document.querySelector('.media-lightbox__content img'))
    expect(shown.getAttribute('src')).toBe(documentAssetUrl(DOC, `sieve://${DOC}/page-${PAGE}.png`))
    expect(document.querySelector('.media-lightbox__title')?.textContent).toBe('Plans')
    closeLightbox()
    const bare = mount(page({ image: '' }))
    expect(bare.expandButton()).toBeNull()
    expect(bare.renderer.expandContent()).toBeNull()
  })

  it('says a page with no image and no ink has not been drawn', () => {
    const m = mount(page({ image: '' }))
    expect([m.dom.querySelector('.ink-page__empty')?.textContent, m.photo()]).toEqual([W.UNDRAWN, null])
    expect(mount(page()).dom.querySelector('.ink-page__empty')).toBeNull()
  })

  it.each([
    ['its transcript, each element as its kind reads', { ...TRANSCRIBED, transcript: [...TRANSCRIBED.transcript, { kind: 'diagram', attrs: { id: 't2', source: 'A -> B', diagramType: 'plantuml' } }] },
      'Buy milk\n\n```plantuml\nA -> B\n```'],
    ['nothing without a transcript', {}, ''],
  ])('copies %s', (_name, attrs, text) => {
    expect(mount(page(attrs)).renderer.copyText()).toBe(text)
  })

  it('shows its transcript for a match revealed in it while showing its ink, and its ink again when the reader moves on', () => {
    const drawnBlocks = new DrawnBlocks()
    const m = mount(page(TRANSCRIBED), { drawnBlocks, readOnly: true })
    press(m.toggle(M.INK))
    const block = /** @type {any} */ (drawnBlocks.of('t1'))
    expect(block.markedText).toBe('Buy milk')
    block.setTextMarks('find', [FakeHighlights.mark('milk', 0, 'prose')])
    block.showCurrentMark('find', 0, false)
    expect([m.renderer.mode, m.transcript().hidden]).toEqual([M.INK, true])
    block.showCurrentMark('find', 0, true)
    expect([m.renderer.mode, m.active(), m.transcript().hidden]).toEqual([M.TRANSCRIPT, M.TRANSCRIPT, false])
    block.showCurrentMark('find', 0, false)
    expect(m.renderer.mode).toBe(M.TRANSCRIPT)
    block.showCurrentMark('find', null, false)
    expect([m.renderer.mode, m.active(), m.ink().hidden]).toEqual([M.INK, M.INK, false])

    block.showCurrentMark('find', 0, true)
    block.setTextMarks('find', [])
    expect(m.renderer.mode).toBe(M.INK)

    m.renderer.setMode(M.TRANSCRIPT)
    block.showCurrentMark('find', 0, true)
    block.showCurrentMark('find', null, false)
    expect(m.renderer.mode).toBe(M.TRANSCRIPT)
  })

  describe('through the host\'s port, in a note', () => {
    /** @type {Frames} */ let frames
    /** @type {Resizes} */ let resizes
    beforeEach(() => {
      Object.assign(/** @type {any} */ (globalThis).TipTap, { getStroke })
      frames = new Frames()
      frames.install()
      resizes = new Resizes()
      resizes.install()
      resizes.size = [1000, 500]
    })
    afterEach(() => {
      vi.useRealTimers()
      vi.unstubAllGlobals()
      closeLightbox()
      document.body.innerHTML = ''
    })

    /**
     * The page PAGE of a notebook, as the notebook holds it with `over`, drawn among a note's blocks
     * over the note's provider, through a port answering it from its notebook with a stroke at seq
     * 10; a whiteboard when `bounds` says so.
     * @param {import('../src/static/renderers/ink-page-renderer.js').InkPageOptions} [options] @param {string} [bounds]
     * @param {Record<string, any>} [over]
     * @param {(provider: FakeInkProvider, note: ReturnType<typeof noteProvider>) => void} [arrange] what the notebook and
     *   the note's provider are made before the page is drawn
     */
    const inked = async (options = {}, bounds = 'fixed', over = {}, arrange = () => {}) => {
      const provider = new FakeInkProvider(noteAttrs([PAGE], bounds))
      provider.answers.set(PAGE, { page: exportPage([pen('s1')]), seq: 10 })
      const note = noteProvider()
      arrange(provider, note)
      const data = /** @type {any} */ (provider.getBlock(PAGE))
      const inkPages = inkPagesOver(provider)
      const lensHost = new FakeLensHost()
      const renderer = new InkPageRenderer(new SieveBlock('ink-page', { ...data.attrs, ...over, id: PAGE }), /** @type {any} */ (note), undefined,
        { mode: M.INK, inkPages, lensHost, ...options })
      const dom = renderer.render()
      document.body.appendChild(dom)
      await settle()
      if (bounds === 'unbounded') layOut(dom, { width: 1000, height: 500 })
      return { provider, note, renderer, dom, inkPages, lensHost }
    }

    /** What a note's copy of a page says once it was asked to transcribe it in the note. */
    const STALE_COPY = Object.freeze({ transcript: [], transcript_key: '', status: 'ERROR', error: 'This page is not in a notebook.' })

    /** What a copy's block caches of `attrs`, a page as its notebook holds it. @param {Record<string, any>} attrs */
    const cachedOf = (attrs) => ({
      transcript: attrs.transcript || [], transcript_key: attrs.transcript_key || '', tags: attrs.tags || [], name: attrs.name || '', image: attrs.image || '',
      drawing: attrs.drawing || '',
    })

    /** The page's block as its note's host hands it back once it took the writes sent through `lensHost` since this was
     *  made; each call hands back those not handed back yet. @param {InkPageRenderer} renderer @param {FakeLensHost} lensHost */
    const echoes = (renderer, lensHost) => {
      let echoed = 0
      return () => {
        const calls = writes(lensHost)
        for (; echoed < calls.length; echoed++) renderer.update(new SieveBlock('ink-page', { ...renderer.block.payload, ...calls[echoed][1] }))
      }
    }

    /** What a page says of its transcription: its status, its notice, its Transcribe button, the mode it shows and the text it copies.
     *  @param {InkPageRenderer} renderer @param {HTMLElement} dom */
    const says = (renderer, dom) => {
      const p = parts(dom)
      return [renderer.status, p.notice().hidden ? '' : p.notice().textContent, p.transcribe().hidden ? '' : p.transcribe().textContent, renderer.mode, renderer.copyText()]
    }

    it.each([
      ['transcribed', TRANSCRIBED, true, W.REPLAY],
      ['transcribed, its notebook unable to transcribe', TRANSCRIBED, false, ''],
      ['changed since', { ...TRANSCRIBED, status: 'PENDING' }, true, W.TRANSCRIBE_AGAIN],
      ['being transcribed', { status: 'DISPATCHED' }, true, ''],
      ['failed', { status: 'ERROR', error: 'The model failed.' }, true, W.TRY_AGAIN],
    ])('offers its job run again as the page says, Replay once a page %s holds a current transcript', async (_name, source, transcribes, label) => {
      const { renderer } = await inked({ mode: undefined }, 'fixed', STALE_COPY, (p) => {
        p.abilities.transcribe = transcribes
        p.setPage(PAGE, source)
      })
      expect(renderer.runAgainLabel).toBe(label)
    })

    it.each([
      ['transcribed', TRANSCRIBED, true, ['ready', '', '', M.TRANSCRIPT, 'Buy milk']],
      ['waiting, never transcribed', { status: 'PENDING' }, true, ['', W.INVITE, W.TRANSCRIBE, M.INK, '']],
      ['changed since', { ...TRANSCRIBED, status: 'PENDING' }, true, ['stale', W.STALE, W.TRANSCRIBE_AGAIN, M.TRANSCRIPT, 'Buy milk']],
      ['being transcribed', { status: 'DISPATCHED' }, true, ['running', '', '', M.INK, '']],
      ['failed', { status: 'ERROR', error: 'The model failed.' }, true, ['failed', 'The model failed.', W.TRY_AGAIN, M.INK, '']],
      ['failed, its notebook unable to transcribe', { status: 'ERROR', error: 'The model failed.' }, false, ['failed', 'The model failed.', '', M.INK, '']],
      ['never transcribed, its notebook unable to transcribe', {}, false, ['', W.NONE, '', M.INK, '']],
    ])('with a ready link, says what its notebook holds of a page %s, in place of its own copy', async (_name, source, transcribes, said) => {
      const { provider, renderer, dom, lensHost } = await inked({ mode: undefined }, 'fixed', STALE_COPY, (p) => {
        p.abilities.transcribe = transcribes
        p.setPage(PAGE, source)
      })
      expect(says(renderer, dom)).toEqual(said)
      if (said[2]) parts(dom).transcribe().click()
      if (!transcribes) renderer.retry()
      const cached = { ...cachedOf(/** @type {any} */ (provider.getBlock(PAGE)).attrs), status: '', error: '' }
      expect([lensHost.editor?.RetryBlockJob.mock.calls, writes(lensHost)])
        .toEqual([said[2] ? [[provider.getUuid(), PAGE]] : [], [[PAGE, cached]]])
    })

    it.each([
      ['unnamed, by its place in its notebook', {}, 'Page 1 of 1'],
      ['named, by its name', { name: 'Plans' }, 'Plans'],
      ['named by a date, by that date spelled', { name: '2026-12-19' }, PageNames.spelled('2026-12-19')],
    ])('with a ready link, heads its transcript, a page %s', async (_name, source, heading) => {
      const { dom } = await inked({ mode: M.TRANSCRIPT }, 'fixed', {}, (p) => p.setPage(PAGE, { ...TRANSCRIBED, ...source }))
      expect(parts(dom).heading().textContent).toBe(heading)
    })

    /** What a page shows: its ink, its transcript, whether side by side, and whether its ink is drawn and Fit offered.
     *  @param {InkPageRenderer} renderer @param {HTMLElement} dom */
    const shows = (renderer, dom) => [!parts(dom).ink().hidden, !parts(dom).transcript().hidden, dom.hasAttribute('data-side-by-side'),
      renderer.inkDrawn, renderer.control(InkPageRenderer.Control.FIT).offered]
    const WIDE = InkPageRenderer.SIDE_BY_SIDE_PX
    it.each([
      ['given the whole surface, wide enough, its transcript beside its ink', { wholeSurface: true }, M.TRANSCRIPT, WIDE, [true, true, true, true, true]],
      ['given the whole surface, too narrow, its transcript alone', { wholeSurface: true }, M.TRANSCRIPT, WIDE - 1, [false, true, false, false, false]],
      ['given the whole surface, wide enough, its ink alone in Page', { wholeSurface: true }, M.INK, WIDE, [true, false, false, true, true]],
      ['among blocks, wide enough, its transcript beside its ink', {}, M.TRANSCRIPT, WIDE, [true, true, true, true, true]],
      ['among blocks, too narrow, its transcript alone', {}, M.TRANSCRIPT, WIDE - 1, [false, true, false, false, false]],
    ])('shows, %s', async (_name, options, mode, width, shown) => {
      const sheetChanged = vi.fn()
      const { renderer, dom, provider } = await inked({ mode, ...options, inkHost: { onSheetChanged: sheetChanged } }, 'fixed', {}, (p) => p.setPage(PAGE, TRANSCRIBED))
      const body = /** @type {HTMLElement} */ (dom.querySelector('.ink-page-block__body'))
      resizes.resize(body, width, 800)
      await settle()
      expect(shows(renderer, dom)).toEqual(shown)
      expect(provider.calls.filter((c) => c.startsWith('loadPage'))).toEqual(shown[0] ? [`loadPage ${PAGE}`] : [])
      expect(sheetChanged.mock.calls.length > 0).toBe(shown[0])
    })

    it('among blocks, offers the ink, the two side by side and the transcript in its header, side by side only with room for both, and remembers the transcript chosen alone', async () => {
      const m = mount(page(TRANSCRIBED))
      const body = /** @type {HTMLElement} */ (m.dom.querySelector('.ink-page-block__body'))
      const S = InkPageRenderer.SHOW
      const offered = () => [S.INK, S.BESIDE, S.TRANSCRIPT].map((v) => [m.toggle(v).textContent, m.toggle(v).disabled])
      expect([offered(), m.active(), m.renderer.showing]).toEqual([[[W.PAGE, false], [W.BESIDE, true], [W.TRANSCRIPT, false]], S.TRANSCRIPT, S.TRANSCRIPT])
      press(m.toggle(S.BESIDE))
      expect(m.renderer.showing).toBe(S.TRANSCRIPT)
      resizes.resize(body, WIDE, 800)
      expect([offered()[1], m.active(), m.renderer.showing, m.ink().hidden]).toEqual([[W.BESIDE, false], S.BESIDE, S.BESIDE, false])
      press(m.toggle(S.TRANSCRIPT))
      expect([m.active(), m.renderer.showing, m.ink().hidden, m.transcript().hidden]).toEqual([S.TRANSCRIPT, S.TRANSCRIPT, true, false])
      expect(writes(m.lensHost).at(-1)).toEqual([PAGE, { view: { mode: M.TRANSCRIPT, beside: false } }])
      const again = mount(page({ ...TRANSCRIBED, view: { mode: M.TRANSCRIPT, beside: false } }))
      resizes.resize(/** @type {HTMLElement} */ (again.dom.querySelector('.ink-page-block__body')), WIDE, 800)
      expect(again.renderer.showing).toBe(S.TRANSCRIPT)
      press(again.toggle(S.BESIDE))
      expect([again.renderer.showing, writes(again.lensHost).at(-1)]).toEqual([S.BESIDE, [PAGE, { view: { mode: M.TRANSCRIPT } }]])
    })

    it('given the whole surface, follows its width: the ink beside the transcript from SIDE_BY_SIDE_PX, the transcript alone below, the mode held', async () => {
      const { renderer, dom } = await inked({ mode: M.TRANSCRIPT, wholeSurface: true }, 'fixed', {}, (p) => p.setPage(PAGE, TRANSCRIBED))
      const body = /** @type {HTMLElement} */ (dom.querySelector('.ink-page-block__body'))
      const seen = () => [renderer.mode, renderer.roomForBoth, renderer.sideBySide, renderer.inkShown]
      expect(seen()).toEqual([M.TRANSCRIPT, false, false, false])
      resizes.resize(body, WIDE + 200, 800)
      expect(seen()).toEqual([M.TRANSCRIPT, true, true, true])
      renderer.setMode(M.INK)
      expect(seen()).toEqual([M.INK, true, false, true])
      renderer.setMode(M.TRANSCRIPT)
      renderer.setInkBeside(false)
      expect([...seen(), renderer.inkBeside]).toEqual([M.TRANSCRIPT, true, false, false, false])
      renderer.setMode(M.INK)
      expect(seen()).toEqual([M.INK, true, false, true])
      renderer.setMode(M.TRANSCRIPT)
      renderer.setInkBeside(true)
      expect(seen()).toEqual([M.TRANSCRIPT, true, true, true])
      resizes.resize(body, WIDE - 200, 800)
      expect(seen()).toEqual([M.TRANSCRIPT, false, false, false])
      renderer.destroy()
      expect(resizes.observing).toBe(0)
    })

    const OLDER = Object.freeze({ transcript: [{ kind: 'prose', attrs: { id: 't0', content: 'Buy bread' } }], transcript_key: 'k0' })
    it.each([
      ['holding the key its notebook holds', {}, TRANSCRIBED, {}, false, null],
      ['holding another transcript at the key its notebook holds', { transcript: OLDER.transcript }, TRANSCRIBED, {}, false, null],
      ['holding an older key', OLDER, TRANSCRIBED, {}, false, (/** @type {any} */ source) => cachedOf(source)],
      ['holding a transcript its notebook no longer holds', TRANSCRIBED, {}, {}, false, (/** @type {any} */ source) => cachedOf(source)],
      ['holding a transcript of no key, its notebook none', { transcript: OLDER.transcript }, {}, {}, false, (/** @type {any} */ source) => cachedOf(source)],
      ['holding other tags at the key its notebook holds', { tags: ['old'] }, { ...TRANSCRIBED, tags: ['kubernetes'] }, {}, false, (/** @type {any} */ source) => cachedOf(source)],
      ['holding a stale ERROR', STALE_COPY, TRANSCRIBED, {}, false, (/** @type {any} */ source) => ({ ...cachedOf(source), status: '', error: '' })],
      ['holding an older key, read-only', OLDER, TRANSCRIBED, { readOnly: true }, false, null],
      ['holding an older key, in its own notebook', OLDER, TRANSCRIBED, {}, true, null],
    ])('a copy %s is written its notebook\'s transcript, tags, name, image and drawing once, when out of date, and its echo writes and redraws nothing', async (_name, over, source, options, own, written) => {
      const { provider, renderer, dom, lensHost } = await inked({ mode: M.TRANSCRIPT, ...options }, 'fixed', over, (p, n) => {
        p.setPage(PAGE, { ...source, name: 'Plans', drawing: `sieve://${p.getUuid()}/drawing-${PAGE}.svg` })
        if (own) n.getUuid = () => p.getUuid()
      })
      const attrs = /** @type {any} */ (provider.getBlock(PAGE)).attrs
      expect(writes(lensHost)).toEqual(written ? [[PAGE, written(attrs)]] : [])
      const drawn = Array.from(parts(dom).transcript().querySelectorAll('.ink-transcript__blocks > *'))
      const said = says(renderer, dom)
      echoes(renderer, lensHost)()
      expect([writes(lensHost).length, says(renderer, dom)]).toEqual([written ? 1 : 0, said])
      expect(Array.from(parts(dom).transcript().querySelectorAll('.ink-transcript__blocks > *'))).toEqual(drawn)
    })

    it('follows what its notebook holds of the page as it changes, caching it in its block when it changed, and keeps what it last held once its link is lost', async () => {
      const { provider, renderer, dom, inkPages, lensHost } = await inked({ mode: undefined }, 'fixed', STALE_COPY)
      const echo = echoes(renderer, lensHost)
      echo()
      const seen = [says(renderer, dom)]
      for (const attrs of [{ status: 'DISPATCHED' }, { status: 'ERROR', error: 'The model failed.' }, TRANSCRIBED, { status: 'PENDING' }]) {
        provider.setPage(PAGE, attrs)
        echo()
        seen.push(says(renderer, dom))
      }
      inkPages.drop(provider)
      await settle()
      provider.setPage(PAGE, { status: 'DISPATCHED' })
      seen.push(says(renderer, dom))
      renderer.retry()
      expect(seen).toEqual([
        ['', W.INVITE, W.TRANSCRIBE, M.INK, ''],
        ['running', '', '', M.INK, ''],
        ['failed', 'The model failed.', W.TRY_AGAIN, M.INK, ''],
        ['ready', '', '', M.TRANSCRIPT, 'Buy milk'],
        ['stale', W.STALE, W.TRANSCRIBE_AGAIN, M.TRANSCRIPT, 'Buy milk'],
        ['stale', W.STALE, '', M.TRANSCRIPT, 'Buy milk'],
      ])
      expect(parts(dom).transcript().textContent).toContain('Buy milk')
      expect([lensHost.editor?.RetryBlockJob.mock.calls, writes(lensHost)]).toEqual([[], [
        [PAGE, { ...cachedOf({}), status: '', error: '' }],
        [PAGE, cachedOf(TRANSCRIBED)],
      ]])
      expect(renderer.block.payload).toEqual(expect.objectContaining({ ...cachedOf(TRANSCRIBED), status: '', error: '' }))
    })

    it('draws its page on its own sheet, hearing its notebook\'s feed before asking for it, and takes a stroke and a live batch', async () => {
      const { provider, note, renderer, dom } = await inked()
      expect(provider.calls).toEqual(['subscribeFeed', 'subscribe', `loadPage ${PAGE}`])
      expect(note.subscribeFeed).not.toHaveBeenCalled()
      expect([strokeEls(dom, 's1').length, renderer.inkDrawn, renderer.strokeCount, dom.querySelector('.ink-page-block__image')]).toEqual([1, true, 1, null])
      provider.emit({ change: InkChange.InkStrokeAdded, pageId: PAGE, seq: 11, stroke: pen('s2', 0.5, 0.5) })
      expect([strokeEls(dom, 's2').length, renderer.strokeCount]).toEqual([1, 2])
      provider.emit({ change: InkChange.InkLivePage, live: true, pageId: PAGE, view: null })
      provider.emit({ change: InkChange.InkLive, records: [begin(7), ...points(7, 0, 4)] })
      frames.run()
      expect(layer(dom, 'live').children).toHaveLength(1)
    })

    it('asks for no page while its transcript is shown, and for its page when its ink first is', async () => {
      const { provider, renderer } = await inked({ mode: M.TRANSCRIPT })
      expect(provider.calls).toEqual(['subscribeFeed', 'subscribe'])
      renderer.setMode(M.INK)
      await settle()
      expect([provider.loads, renderer.inkDrawn]).toEqual([1, true])
    })

    /** How a page is held for a gesture: among blocks, given the whole surface, or showing its transcript beside its ink. */
    const HELD = Object.freeze({
      block: Object.freeze({}),
      whole: Object.freeze({ wholeSurface: true }),
      beside: Object.freeze({ wholeSurface: true, mode: M.TRANSCRIPT }),
    })
    it.each([
      ['in a block, a plain wheel leaves a whiteboard', HELD.block, 'unbounded', (/** @type {HTMLElement} */ d) => wheel(d, { deltaY: 120 }), false],
      ['in a block, a plain drag leaves a whiteboard', HELD.block, 'unbounded', (/** @type {HTMLElement} */ d) => drag(d, [[400, 400], [300, 350]]), false],
      ['in a block, a plain wheel leaves a fixed page', HELD.block, 'fixed', (/** @type {HTMLElement} */ d) => wheel(d, { deltaY: -100 }), false],
      ['in a block, Ctrl and the wheel zoom a whiteboard', HELD.block, 'unbounded', (/** @type {HTMLElement} */ d) => wheel(d, { deltaY: -200, ctrlKey: true, clientX: 250, clientY: 300 }), true],
      ['in a block, Ctrl and a drag move a whiteboard', HELD.block, 'unbounded', (/** @type {HTMLElement} */ d) => drag(d, [[400, 400], [300, 350]], { ctrlKey: true }), true],
      ['in a block, Ctrl and the wheel step a fixed page', HELD.block, 'fixed', (/** @type {HTMLElement} */ d) => wheel(d, { deltaY: -100, ctrlKey: true }), true],
      ['with the whole surface, a plain wheel moves a whiteboard', HELD.whole, 'unbounded', (/** @type {HTMLElement} */ d) => wheel(d, { deltaX: 30, deltaY: 120 }), true],
      ['with the whole surface, a plain drag moves a whiteboard', HELD.whole, 'unbounded', (/** @type {HTMLElement} */ d) => drag(d, [[400, 400], [300, 350]]), true],
      ['beside its transcript, a plain wheel moves a whiteboard', HELD.beside, 'unbounded', (/** @type {HTMLElement} */ d) => wheel(d, { deltaX: 30, deltaY: 120 }), true],
      ['beside its transcript, Ctrl and the wheel step a fixed page', HELD.beside, 'fixed', (/** @type {HTMLElement} */ d) => wheel(d, { deltaY: -100, ctrlKey: true }), true],
    ])('%s', async (_name, held, bounds, gesture, moves) => {
      if (held === HELD.beside) resizes.size = [InkPageRenderer.SIDE_BY_SIDE_PX, 800]
      const { renderer, dom } = await inked(held, bounds)
      expect(renderer.sideBySide).toBe(held === HELD.beside)
      const at = () => [bounds === 'unbounded' ? shownWindow(dom) : null, renderer.scale]
      const before = at()
      gesture(dom)
      frames.run()
      if (moves) expect(at()).not.toEqual(before)
      else expect(at()).toEqual(before)
    })

    it('with nothing remembered, shows a fixed page whole, in a block and with the whole surface, and a whiteboard framing its ink', async () => {
      const [block, whole, board] = [await inked(), await inked({ wholeSurface: true }), await inked({}, 'unbounded')]
      expect([block.renderer.scale, whole.renderer.scale, board.renderer.fitting]).toEqual(['fit', 'page', true])
      expect([block.dom.hasAttribute('data-whole-surface'), whole.dom.hasAttribute('data-whole-surface')]).toEqual([false, true])
    })

    /** The header's zoom controls, each as what it says, whether it is pressed and whether it is disabled.
     *  @param {HTMLElement} dom */
    const zoomControls = (dom) => [...dom.querySelectorAll('.ink-page-block__control')]
      .map((b) => [b.textContent, b.getAttribute('aria-pressed') === 'true', /** @type {HTMLButtonElement} */ (b).disabled])
    /** Presses the header's control titled `title`. @param {HTMLElement} dom @param {string} title */
    const pressControl = (dom, title) => press(/** @type {HTMLElement} */ (dom.querySelector(`.ink-page-block__control[title="${title}"]`)))
    /** What the page shows of its size: a fixed page's scale, a whiteboard's percentage and whether it fits.
     *  @param {InkPageRenderer} r */
    const sized = (r) => (r.window ? [r.zoomPercent, r.fitting] : [r.scale])

    it.each([
      ['a fixed page', 'fixed', [['−', false, false], ['100%', false, false], ['+', false, false], ['Fit', true, false]], [
        [W.ZOOM_IN, [150], ['150%', false]],
        [W.FULL_SIZE, [100], ['100%', true]],
        [W.ZOOM_OUT, [75], ['75%', false]],
        [W.FIT_TITLE, ['fit'], ['100%', false]],
      ]],
      ['a whiteboard', 'unbounded', [['−', false, false], [expect.stringMatching(/^\d+%$/), false, false], ['+', false, false], ['Fit all', true, false]], [
        [W.ZOOM_IN, [285, false], ['285%', false]],
        [W.ACTUAL_SIZE, [100, false], ['100%', true]],
        [W.ZOOM_OUT, [80, false], ['80%', false]],
        [W.FIT_ALL_TITLE, [247, true], ['247%', false]],
      ]],
    ])('draws %s\'s zoom controls in its header beside its title while its ink is shown, each doing what it says', async (_name, bounds, first, steps) => {
      const { renderer, dom } = await inked({}, bounds)
      frames.run()
      const header = /** @type {HTMLElement} */ (dom.querySelector('.sieve-block__header'))
      expect([header.querySelector('.ink-page-block__title')?.textContent, zoomControls(dom)]).toEqual(['Page 1 of 1', first])
      for (const [title, size, readout] of steps) {
        pressControl(dom, /** @type {string} */ (title))
        frames.run()
        expect([sized(renderer), zoomControls(dom)[1].slice(0, 2)]).toEqual([size, readout])
      }
      renderer.setMode(M.TRANSCRIPT)
      expect(zoomControls(dom)).toEqual([])
    })

    /** @param {HTMLElement} dom @returns {string|null} what the header's title says; null for none */
    const titleOf = (dom) => dom.querySelector('.sieve-block__header .ink-page-block__title')?.textContent ?? null
    /** A page put first in the notebook. */
    const FIRST = Object.freeze({ id: 'p0', template: null, bounds: 'fixed' })

    it.each([
      ['an unnamed page of a named notebook, by the notebook and its place', 'Untitled 04/12', {}, false, 'Untitled 04/12 · Page 2 of 2'],
      ['a named page, by the notebook and its place in its run', 'Untitled 04/12', { name: 'Kitchen' }, true, 'Untitled 04/12 · Kitchen · 2 / 2'],
      ['a page of a notebook with no name, by its place', '', {}, false, 'Page 2 of 2'],
    ])('with a ready link, is titled as its notebook places it: %s', async (_name, notebook, named, both, title) => {
      const { dom } = await inked({}, 'fixed', { name: 'Plans' }, (p) => {
        p.name = notebook
        p.insertPage(both ? { ...FIRST, ...named } : FIRST, 0)
        if (Object.keys(named).length) p.setPage(PAGE, named)
      })
      expect(titleOf(dom)).toBe(title)
    })

    it('follows its notebook\'s name and its pages as they change', async () => {
      const { provider, dom } = await inked({}, 'fixed', {}, (p) => { p.name = 'Ideas' })
      const seen = [titleOf(dom)]
      provider.rename('Kitchen notes')
      seen.push(titleOf(dom))
      provider.insertPage(FIRST, 0)
      seen.push(titleOf(dom))
      provider.setPage(PAGE, { name: 'Tiles' })
      seen.push(titleOf(dom))
      provider.removePage('p0')
      seen.push(titleOf(dom))
      expect(seen).toEqual(['Ideas · Page 1 of 1', 'Kitchen notes · Page 1 of 1', 'Kitchen notes · Page 2 of 2', 'Kitchen notes · Tiles · 1 / 1', 'Kitchen notes · Tiles · 1 / 1'])
    })

    it('zooms a page made from an image as a fixed page once it has loaded, capped at its own aspect, moves it with Ctrl held, remembers its view, and expands its image', async () => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      const m = mount(page(), { mode: M.INK })
      expect([zoomControls(m.dom), !!m.expandButton()]).toEqual([[], true])
      loadPhoto(m.dom, 600, 800)
      const sheet = /** @type {HTMLElement} */ (m.dom.querySelector('.ink-page__sheet'))
      expect([zoomControls(m.dom), sheet.style.getPropertyValue('--ink-aspect'), m.surround().dataset.scale])
        .toEqual([[['−', false, false], ['100%', false, false], ['+', false, false], ['Fit', true, false]], '0.75', 'fit'])
      pressControl(m.dom, W.ZOOM_IN)
      expect([m.renderer.scale, m.photo().style.width, zoomControls(m.dom)[1].slice(0, 2)]).toEqual([150, '900px', ['150%', false]])
      for (let i = 0; i < 3; i++) wheel(m.dom, { deltaY: -50, ctrlKey: true, clientX: 400, clientY: 300 })
      vi.advanceTimersByTime(400)
      const surround = m.surround()
      for (const [name, value] of Object.entries({ scrollWidth: 1200, clientWidth: 600, scrollHeight: 1600, clientHeight: 500 })) {
        Object.defineProperty(surround, name, { value, configurable: true })
      }
      drag(m.dom, [[400, 400], [380, 390]])
      expect([surround.scrollLeft, surround.scrollTop]).toEqual([0, 0])
      drag(m.dom, [[400, 400], [380, 390]], { ctrlKey: true })
      expect([surround.scrollLeft, surround.scrollTop]).toEqual([20, 10])
      expect(writes(m.lensHost).map(([id, patch]) => [id, patch.view])).toEqual([
        [PAGE, { mode: M.INK, scale: 150 }],
        [PAGE, { mode: M.INK, scale: 200 }],
        [PAGE, { mode: M.INK, scale: 200, scroll: { x: 0.0333, y: 0.0091 } }],
      ])
      press(m.expandButton())
      expect(/** @type {HTMLImageElement} */ (document.querySelector('.media-lightbox__content img')).getAttribute('src')).toBe(m.photo().getAttribute('src'))
      closeLightbox()
      const again = mount(page({ view: { scale: 150 } }), { mode: M.INK })
      loadPhoto(again.dom, 600, 800)
      expect([again.renderer.scale, again.photo().style.width]).toEqual([150, '900px'])
    })

    it('expands to a copy of its drawing while its ink is drawn, leaving the sheet as it is', async () => {
      const { dom } = await inked({ readOnly: true }, 'fixed', { name: 'Plans' })
      const svg = svgOf(dom)
      press(/** @type {HTMLElement} */ (dom.querySelector('.sieve-block__expand-btn')))
      const shown = /** @type {SVGSVGElement} */ (document.querySelector('.media-lightbox__content svg'))
      expect([strokeEls(shown, 's1').length, shown === svg, svgOf(dom), document.querySelector('.media-lightbox__title')?.textContent])
        .toEqual([1, false, svg, 'Page 1 of 1'])
    })

    it.each([
      ['live, writes it once each time it changed', {}, 2],
      ['read-only, keeps it and writes nothing', { readOnly: true }, 0],
    ])('remembers a fixed page\'s scale when a control is pressed and when a run of the wheel settles: %s', async (_name, options, count) => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      const { renderer, dom, lensHost } = await inked(options)
      pressControl(dom, W.ZOOM_IN)
      pressControl(dom, W.FIT_TITLE)
      pressControl(dom, W.FIT_TITLE)
      expect(renderer.view).toEqual({ mode: M.INK, scale: 'fit' })
      for (let i = 0; i < 3; i++) wheel(dom, { deltaY: -50, ctrlKey: true })
      expect(writes(lensHost).length).toBe(count)
      vi.advanceTimersByTime(400)
      expect(renderer.view).toEqual({ mode: M.INK, scale: 200 })
      expect(writes(lensHost).map(([id, patch]) => [id, patch.view.scale])).toEqual(
        count ? [[PAGE, 150], [PAGE, 'fit'], [PAGE, 200]] : [])
    })

    it('remembers a whiteboard\'s window once when a run of the wheel settles, once when a drag that moved it is released, and never per tick or move', async () => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      const { renderer, dom, lensHost } = await inked({}, 'unbounded')
      for (let i = 0; i < 4; i++) wheel(dom, { deltaY: -40, ctrlKey: true, clientX: 250, clientY: 300 })
      frames.run()
      expect(writes(lensHost)).toEqual([])
      vi.advanceTimersByTime(400)
      const zoomed = renderer.placement
      drag(dom, [[400, 400], [380, 390], [300, 350]], { ctrlKey: true })
      drag(dom, [[300, 350]], { ctrlKey: true })
      expect(writes(lensHost)).toEqual([
        [PAGE, { view: { mode: M.INK, window: { ...zoomed, fitting: false } } }],
        [PAGE, { view: { mode: M.INK, window: renderer.placement } }],
      ])
    })

    it.each([
      ['a whiteboard placed by hand opens where it was put, and stays there as ink lands', 'unbounded', false],
      ['a whiteboard left on Fit opens framing its ink, and goes on following it', 'unbounded', true],
    ])('%s', async (_name, bounds, fitting) => {
      const first = await inked({}, bounds)
      first.renderer.zoomBy(2)
      if (fitting) first.renderer.fitAll()
      frames.run()
      const left = /** @type {any} */ (first.renderer.placement)
      const again = await inked({}, bounds, { view: { window: left } })
      frames.run()
      expectWindow(shownWindow(again.dom), shownWindow(first.dom))
      again.provider.emit({ change: InkChange.InkStrokeAdded, pageId: PAGE, seq: 11, stroke: pen('far', 4, 4) })
      frames.run()
      expect([again.renderer.fitting, shownWindow(again.dom).x1 > 4]).toEqual([fitting, fitting])
      expect(writes(again.lensHost)).toEqual([])
    })

    it('opens a fixed page at the scale its view left it at', async () => {
      const { renderer, dom } = await inked({}, 'fixed', { view: { scale: 150 } })
      expect([renderer.scale, /** @type {HTMLElement} */ (dom.querySelector('.ink-page__surround')).dataset.scale]).toEqual([150, '150'])
    })

    it('leaves no subscription, listener, frame or observer when destroyed', async () => {
      const { provider, renderer, dom } = await inked({ wholeSurface: true }, 'unbounded')
      provider.emit({ change: InkChange.InkLivePage, live: true, pageId: PAGE, view: null })
      provider.emit({ change: InkChange.InkLive, records: [begin(7), ...points(7, 0, 4)] })
      const svg = svgOf(dom)
      renderer.destroy()
      expect([provider.feedListeners.size, frames.queued.size, resizes.observing]).toEqual([0, 0, 0])
      expect(wheel(dom, { deltaY: 120 }).defaultPrevented).toBe(false)
      provider.emit({ change: InkChange.InkStrokeAdded, pageId: PAGE, seq: 11, stroke: pen('s2') })
      expect([svgOf(dom), strokeEls(dom, 's2').length]).toEqual([svg, 0])
    })

    describe('over its notebook reached through the bound services', () => {
      /** A page of `wire`'s notebook drawn in a note through the wire's port, its ink shown.
       *  @param {NotebookWire} wire @param {string} id @param {Record<string, any>} [over] */
      const drawnIn = (wire, id, over = {}) => {
        const data = /** @type {any} */ (wire.notebook.getBlock(id))
        const renderer = new InkPageRenderer(new SieveBlock('ink-page', { ...data.attrs, image: `sieve://${DOC}/page-${id}.png`, id, ...over }),
          /** @type {any} */ (noteProvider()), undefined, { mode: M.INK, inkPages: wire.port })
        const dom = renderer.render()
        document.body.appendChild(dom)
        return { renderer, dom }
      }

      it('draws two pages of one notebook over one connection, follows it for each, and closes it when the last lets go', async () => {
        const wire = new NotebookWire(['p1', 'p2'])
        const [one, two] = [drawnIn(wire, 'p1'), drawnIn(wire, 'p2')]
        await wire.connect()
        expect(wire.loads).toBe(1)
        expect([one.renderer.inkDrawn, two.renderer.inkDrawn, strokeEls(one.dom, 's-p1').length, strokeEls(two.dom, 's-p2').length]).toEqual([true, true, 1, 1])
        wire.ink({ change: InkChange.InkStrokeAdded, pageId: 'p2', seq: 11, stroke: pen('n2') })
        expect([strokeEls(one.dom, 'n2').length, strokeEls(two.dom, 'n2').length]).toEqual([0, 1])
        one.renderer.destroy()
        expect(wire.open).toBe(true)
        two.renderer.destroy()
        expect([wire.open, wire.feed.get(wire.uuid)]).toEqual([false, null])
      })

      it('shows a fixed page whole in its block at its notebook\'s aspect, titled as its notebook places it', async () => {
        const wire = new NotebookWire(['p1', 'p2'])
        wire.notebook.name = 'Untitled 04/12'
        const { renderer, dom } = drawnIn(wire, 'p2')
        expect(titleOf(dom)).toBeNull()
        await wire.connect()
        const surround = /** @type {HTMLElement} */ (dom.querySelector('.ink-page__surround'))
        const sheet = /** @type {HTMLElement} */ (dom.querySelector('.ink-page__sheet'))
        expect([renderer.inkDrawn, surround.dataset.scale, sheet.style.getPropertyValue('--ink-aspect'), titleOf(dom)])
          .toEqual([true, 'fit', '0.75', 'Untitled 04/12 · Page 2 of 2'])
      })

      it.each([
        ['its address resolves to nothing', (/** @type {NotebookWire} */ w) => { w.targets.clear() }, 0],
        ['its notebook does not hold it', (/** @type {NotebookWire} */ w) => { w.notebook.removePage('p1') }, 1],
      ])('shows its image, titled by its name, and keeps nothing open, when %s', async (_name, arrange, dialled) => {
        const wire = new NotebookWire(['p1'])
        wire.notebook.name = 'Ideas'
        const { dom } = drawnIn(wire, 'p1', { name: 'Plans' })
        arrange(wire)
        if (dialled) await wire.connect()
        else await settle()
        const image = /** @type {HTMLImageElement} */ (dom.querySelector('.ink-page-block__image'))
        expect([image?.hidden, dom.querySelector('.ink-page__surround'), wire.loads, wire.open, titleOf(dom)]).toEqual([false, null, dialled, false, 'Plans'])
      })

      it('shows its image when its notebook cannot be reached, and closes the connection it tried', async () => {
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
        const wire = new NotebookWire(['p1'])
        wire.services.editor.Load.mockImplementation(() => Promise.reject(new Error('not held')))
        const { dom } = drawnIn(wire, 'p1')
        await wire.connect()
        warn.mockRestore()
        expect([dom.querySelector('.ink-page-block__image')?.hasAttribute('hidden'), dom.querySelector('.ink-page__surround'), wire.open]).toEqual([false, null, false])
      })

      it('keeps what it drew, and follows no more, when its notebook is deleted while it is shown', async () => {
        const wire = new NotebookWire(['p1'])
        const { renderer, dom } = drawnIn(wire, 'p1')
        await wire.connect()
        const svg = svgOf(dom)
        wire.port.deleted(wire.uuid)
        expect([svgOf(dom), strokeEls(dom, 's-p1').length, renderer.inkDrawn, wire.open]).toEqual([svg, 1, true, false])
        renderer.update(new SieveBlock('ink-page', { ...renderer.block.payload, name: 'Renamed' }))
        renderer.setMode(M.TRANSCRIPT)
        renderer.setMode(M.INK)
        expect([svgOf(dom), dom.querySelector('.ink-page__empty')]).toEqual([svg, null])
        expect(() => renderer.destroy()).not.toThrow()
      })
    })
  })
})
