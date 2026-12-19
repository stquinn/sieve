// @ts-check
// DigitalNoteLens — a Digital Note's pages drawn by the real InkRenderer over a
// fake InkContainerProvider, so what is pinned is what reaches the mounted SVG:
// a page as it is answered, every committed stroke added to and trimmed from
// that same SVG, the stroke under the pen drawn once a frame and handed over to
// its committed markup, and a whiteboard's window moved by the reader without
// the page being drawn again — and never by the tablet. Its controls are what it
// puts in the workspace toolbar, drawn by the real WorkspaceToolbar, and its
// actions are also what its context menu offers.

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { getStroke } from 'perfect-freehand'
import { DigitalNoteLens } from '../src/static/lens/ink/digital-note-lens.js'
import { NotebookSurface } from '../src/static/lens/ink/notebook-surface.js'
import { InkPageRenderer } from '../src/static/renderers/ink-page-renderer.js'
import { SurfaceIntent } from '../src/static/lens/abstract-surface.js'
import { ActionStatus } from '../src/static/renderers/action-status.js'
import { ImageClipboard } from '../src/static/renderers/copy-image.js'
import { InkRenderer, INK_RULES } from '../src/static/renderers/ink-renderer.js'
import { InkChange } from '../src/static/generated/bindings/sieve/sieve/notebook/models.js'
import { OpenOutcome } from '../src/static/generated/bindings/sieve/sieve/ink/models.js'
import { VerticalScroll } from '../src/static/renderers/vertical-scroll.js'
import { closeLightbox } from '../src/static/ui/media-lightbox.js'
import { FakeHighlights } from './helpers/fake-highlights.js'
import { FakeLensHost } from './helpers/fake-lens-host.js'
import {
  ASPECT, DOTS, asDiary, bandData, FakeInkProvider, headingOf, Frames, GRID, Resizes, UUID, begin, drag, expectWindow, exportPage, key, layOut, layer, mark, noteAttrs, pen, pencil, points, renderer, settle, shownWindow, strokeEls, svgOf, tabletWindow, view, viewBoxOf, wheel,
  copiedImages, transcribed, TRANSCRIPT_BLOCKS, item, tap, toolbarFor, toolbarIds, placesOf, faceOf, optionsOf, choose, rightClick, menuOf, inkPagesOver,
} from './helpers/ink-lens-rig.js'

/**
 * A lens presented over a note of pages `ids`, each answered with `strokes` at seq 10, or over
 * a note with no published log when `syncing`; with `days`, a diary whose pages are named those days;
 * handed `viewState` and asked to reveal `reveal`, seeking `seek`, before it is presented.
 * @param {{ids?: string[], strokes?: any[], bounds?: string, template?: any, syncing?: boolean, key?: string, drawing?: string, days?: string[], viewState?: any, reveal?: string, seek?: string,
 *   abilities?: Record<string, boolean>, transcribed?: Record<string, Record<string, any>>}} [opts] with `abilities`, the container's; with `transcribed`, those pages' attrs
 */
async function presented(opts = {}) {
  const ids = opts.ids || ['p1', 'p2']
  const days = opts.days
  const provider = new FakeInkProvider(days ? asDiary(noteAttrs(ids, opts.bounds), ...days) : noteAttrs(ids, opts.bounds))
  provider.syncing = opts.syncing === true
  if (opts.abilities) provider.abilities = opts.abilities
  for (const [id, attrs] of Object.entries(opts.transcribed || {})) provider.setPage(id, attrs)
  ids.forEach((id, i) => provider.answers.set(id, {
    page: exportPage(opts.strokes || [pen('s1')], opts.template, days ? days[i] ?? '' : undefined), seq: 10, key: opts.key, drawing: opts.drawing,
  }))
  const inkPages = inkPagesOver(provider)
  const lensHost = new FakeLensHost()
  const lens = new DigitalNoteLens(UUID, { provider, inkPages, lensHost, viewState: opts.viewState })
  if (opts.reveal) lens.reveal(opts.reveal, opts.seek)
  const root = document.createElement('div')
  document.body.appendChild(root)
  const { bar, toolbar } = toolbarFor(lens)
  await lens.presentMode('wysiwyg', root)
  await settle()
  return { provider, inkPages, lensHost, lens, root, bar, toolbar, surface: /** @type {NotebookSurface} */ (lens.surface) }
}

/** The pages whose job the lens ran again, in order. @param {{lensHost: FakeLensHost}} shown @returns {string[]} */
const transcribing = (shown) => (shown.lensHost.editor?.RetryBlockJob.mock.calls || []).map(([uuid, id]) => uuid === UUID ? id : uuid + '/' + id)

/** @param {HTMLElement} bar @returns {string|undefined} the page drop-down's closed face */
const position = (bar) => faceOf(bar, 'tb-page-select')
/** @param {HTMLElement} bar */
const openLive = (bar) => item(bar, 'tb-open-live')
/** @param {HTMLElement} bar @param {number} n the page's place, from 1 @returns {boolean} whether its option is marked unseen */
const unseenPage = (bar, n) => optionsOf(bar, 'tb-page-select')[n - 1].startsWith('● ')
/** @param {HTMLElement} bar @returns {string} the value of the page chosen in the drop-down */
const chosenPage = (bar) => String(/** @type {HTMLSelectElement} */ (/** @type {unknown} */ (item(bar, 'tb-page-select'))).value)

/** The reader's surround, and so a whiteboard's window, is twice as wide as it is high. */
const SURROUND = Object.freeze({ width: 1000, height: 500 })

/** A whiteboard of these strokes, laid out filling the surround at (100, 50). @param {any[]} [strokes] */
async function whiteboard(strokes = [pen('a', 0.2, 0.2), pen('b', 2.4, 1.6)]) {
  const shown = await presented({ ids: ['w1'], bounds: 'unbounded', strokes, template: DOTS })
  layOut(shown.root, SURROUND)
  return shown
}


/** @param {HTMLElement} root @returns {string[]} the edges whose mark shows */
const edgeMarks = (root) => [...root.querySelectorAll('.ink-page__edge')].filter((el) => !(/** @type {HTMLElement} */ (el)).hidden).map((el) => String(el.getAttribute('data-ink-edge')))

describe('DigitalNoteLens', () => {
  /** @type {Frames} */ let frames
  /** @type {Resizes} */ let resizes
  beforeEach(() => {
    Object.assign(/** @type {any} */ (globalThis).TipTap, { getStroke })
    frames = new Frames()
    frames.install()
    resizes = new Resizes()
    resizes.install()
    resizes.size = [SURROUND.width, SURROUND.height]
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    document.body.innerHTML = ''
  })

  it("shows the block's first page as it is answered, hearing the feed before asking for it, with no bar of its own", async () => {
    const { provider, root, bar, lens } = await presented()
    expect(lens.mode).toBe(NotebookSurface.Mode.PAGE)
    expect(provider.calls.slice(0, 5)).toEqual(['subscribeFeed', 'subscribe', 'subscribeFeed', 'subscribe', 'loadPage p1'])
    expect(position(bar)).toBe('1 / 2')
    expect([...root.querySelectorAll('button, header')].filter((el) => !el.closest('[hidden]'))).toHaveLength(0)
    expect(strokeEls(root, 's1')).toHaveLength(1)
    expect(layer(root, 'ruling').children.length).toBeGreaterThan(0)
    expect(item(bar, 'tb-ink-notice')).toBeNull()
  })

  const PAGER = ['tb-page-prev', 'tb-page-select', 'tb-page-next']
  const TOGGLE = ['|', 'tb-view-ink', 'tb-view-beside', 'tb-view-transcript']
  /** @param {Awaited<ReturnType<typeof presented>>} shown */
  const unableToOpen = async (shown) => {
    shown.provider.opening = { outcome: OpenOutcome.OpenNoTablet, reason: '', message: 'No tablet connected' }
    tap(shown.bar, 'tb-open-on-tablet')
    await settle()
  }
  it.each([
    ['a fixed page of a note from a tablet', {}, null,
      { start: PAGER, middle: ['tb-scale', 'tb-expand'], end: ['tb-open-on-tablet', 'tb-copy-page', ...TOGGLE] }],
    ['a whiteboard of one page', { ids: ['w1'], bounds: 'unbounded' }, null,
      { start: [], middle: ['tb-zoom-out', 'tb-zoom-in', 'tb-zoom-actual', 'tb-zoom-fit', 'tb-expand'], end: ['tb-open-on-tablet', 'tb-copy-page', ...TOGGLE] }],
    ['a page being written on the tablet, another page holding unseen ink, after an action said what came of it', {},
      async (/** @type {Awaited<ReturnType<typeof presented>>} */ shown) => {
        shown.provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'p1', view: 'live-view' })
        shown.provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p2', seq: 11, stroke: pen('s2') })
        await unableToOpen(shown)
      },
      { start: [...PAGER, 'tb-page-unseen'], middle: ['tb-scale', 'tb-expand'], end: ['tb-ink-status', 'tb-open-on-tablet', 'tb-copy-page', 'tb-open-live', ...TOGGLE] }],
    ['the transcript', {}, (/** @type {Awaited<ReturnType<typeof presented>>} */ shown) => shown.lens.setMode(NotebookSurface.Mode.TRANSCRIPT),
      { start: PAGER, middle: [], end: ['tb-open-on-tablet', 'tb-transcribe', ...TOGGLE] }],
    ['the transcript, after an action said what came of it', {},
      async (/** @type {Awaited<ReturnType<typeof presented>>} */ shown) => { await unableToOpen(shown); await shown.lens.setMode(NotebookSurface.Mode.TRANSCRIPT) },
      { start: PAGER, middle: [], end: ['tb-ink-status', 'tb-open-on-tablet', 'tb-transcribe', ...TOGGLE] }],
  ])('lays out the toolbar, for %s: the pager at the start, the sizing in the middle, the actions and then the mode toggle at the end', async (_name, opts, setup, places) => {
    const shown = await presented(opts)
    if (setup) await setup(shown)
    await settle()
    expect(placesOf(shown.bar)).toEqual(places)
    const pressed = ['ink', 'beside', 'transcript'].filter((view) => item(shown.bar, 'tb-view-' + view)?.classList.contains('active'))
    expect(pressed).toEqual([shown.lens.mode === NotebookSurface.Mode.PAGE ? 'ink' : 'transcript'])
  })

  it.each([
    ['a pen stroke', pen('s2', 0.5, 0.5)],
    ['a pencil stroke, to the one path of each band it touches', pencil('s2')],
  ])('adds %s above the held seq into the same SVG', async (_name, stroke) => {
    const { provider, root } = await presented()
    const svg = svgOf(root)
    const existing = strokeEls(root, 's1')[0]
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p1', seq: 11, stroke })
    const markup = renderer.renderStroke(/** @type {any} */ (stroke))
    expect(svgOf(root)).toBe(svg)
    expect(strokeEls(root, 's1')[0]).toBe(existing)
    expect(strokeEls(layer(root, 'pen'), 's2')).toHaveLength(markup.pen ? 1 : 0)
    expect(bandData(root)).toEqual(markup.bands)
    if (stroke.tool === 'pencil') expect(markup.bands.filter(Boolean).length).toBeGreaterThan(1)
  })

  it.each([
    ['at the held seq', 10],
    ['below it', 7],
  ])('drops a stroke event %s', async (_name, seq) => {
    const { provider, root } = await presented()
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p1', seq, stroke: pen('s2') })
    provider.emit({ change: InkChange.InkStrokeRemoved, pageId: 'p1', seq, strokeId: 's1' })
    expect(strokeEls(root, 's2')).toHaveLength(0)
    expect(strokeEls(root, 's1')).toHaveLength(1)
  })

  it('advertises where the reader is as its target\'s label — the page shown among the pages, and the mode — and mints no blocks', async () => {
    const { lens, surface } = await presented({ ids: ['p1', 'p2', 'p3'] })
    /** @type {any[]} */ const adverts = []
    lens.setSelectionListener({ onSelectionChanged: (c) => adverts.push(c) })
    expect(lens.getSelectionContext().target.label).toBe('Page 1 of 3')

    surface.turn(1)
    await settle()
    expect(adverts.at(-1).target.label).toBe('Page 2 of 3')
    expect(adverts.at(-1).docUuid).toBe(UUID)

    await lens.toggleMode()
    await settle()
    expect(adverts.at(-1).target.label).toBe('Page 2 of 3, transcript')
    expect(lens.getCapabilities().blocks).toBe(false)
  })

  it("removes a removed stroke, a pencil stroke's part of every band's one path, and leaves the rest", async () => {
    const { provider, root } = await presented({ strokes: [pencil('s1'), pencil('s2'), pen('s8'), pen('s9')] })
    const bands = renderer.renderStroke(/** @type {any} */ (pencil('s1'))).bands
    expect(bands.filter(Boolean).length).toBeGreaterThan(1)
    expect(bandData(root)).toEqual(bands.map((d) => d + d))
    provider.emit({ change: InkChange.InkStrokeRemoved, pageId: 'p1', seq: 11, strokeId: 's1' })
    provider.emit({ change: InkChange.InkStrokeRemoved, pageId: 'p1', seq: 12, strokeId: 's8' })
    expect(bandData(root)).toEqual(bands)
    expect([strokeEls(root, 's8').length, strokeEls(root, 's9').length]).toEqual([0, 1])
    provider.emit({ change: InkChange.InkStrokeRemoved, pageId: 'p1', seq: 13, strokeId: 's2' })
    expect(bandData(root)).toEqual(bands.map(() => ''))
  })

  it('hands back the drawing of a fixed page it drew in full, saying what it was made at, and none of a whiteboard', async () => {
    const { provider } = await presented({ strokes: [pen('s1'), pencil('t1')], key: 'ab12' })
    expect(provider.renderers).toEqual([InkRenderer.VERSION])
    expect(provider.kept.map((k) => [k.pageId, k.key])).toEqual([['p1', 'ab12']])
    const drawing = provider.kept[0].drawing
    expect(drawing).toMatch(new RegExp(`^<svg\\b[^>]*\\sdata-ink-key="ab12"[^>]*\\sdata-ink-renderer="${InkRenderer.VERSION}"`))
    expect(drawing).toMatch(/\sdata-ink-strokes="2"[^>]*\sdata-ink-newest="0"/)
    expect(drawing).not.toMatch(/\sstyle=/)

    const board = await presented({ ids: ['w1'], bounds: 'unbounded', key: 'ab12' })
    expect([board.provider.renderers, board.provider.kept]).toEqual([[undefined], []])
  })

  it('puts a kept drawing on the sheet as it is, adds strokes after it, and asks for the page in full to remove a stroke it cannot tell apart', async () => {
    const strokes = [pen('s1'), pencil('t1')]
    const full = await presented({ strokes, key: 'ab12' })
    const bands = bandData(full.root)
    const { provider, root } = await presented({ strokes, key: 'ab12', drawing: full.provider.kept[0].drawing })
    expect([provider.loads, provider.kept]).toEqual([1, []])
    expect(bandData(root)).toEqual(bands)
    expect(strokeEls(root, 's1')).toHaveLength(1)
    expect(layer(root, 'ruling').children.length).toBeGreaterThan(0)

    const more = renderer.renderStroke(/** @type {any} */ (pencil('t2'))).bands
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p1', seq: 11, stroke: pencil('t2') })
    expect(bandData(root)).toEqual(bands.map((d, i) => d + more[i]))
    provider.emit({ change: InkChange.InkStrokeRemoved, pageId: 'p1', seq: 12, strokeId: 's1' })
    provider.emit({ change: InkChange.InkStrokeRemoved, pageId: 'p1', seq: 13, strokeId: 't2' })
    expect([strokeEls(root, 's1').length, bandData(root), provider.loads]).toEqual([0, bands, 1])

    provider.answers.set('p1', { page: exportPage([]), seq: 14, key: 'cd34' })
    provider.emit({ change: InkChange.InkStrokeRemoved, pageId: 'p1', seq: 14, strokeId: 't1' })
    await settle()
    expect([provider.loads, provider.renderers.at(-1)]).toEqual([2, undefined])
    expect(bandData(root)).toEqual(bands.map(() => ''))
    expect(provider.kept.map((k) => k.key)).toEqual(['cd34'])
  })

  it('heads a diary page with its date, in the drawing it hands back and from that drawing kept', async () => {
    const full = await presented({ ids: ['p1'], days: ['2026-11-21'], key: 'ab12' })
    expect(headingOf(full.root)).toBe('Saturday 21 November 2026')
    expect(full.provider.kept[0].drawing).toContain('>Saturday 21 November 2026</text>')
    const { provider, root } = await presented({ ids: ['p1'], days: ['2026-11-21'], key: 'ab12', drawing: full.provider.kept[0].drawing })
    expect([provider.loads, provider.renderers, headingOf(root)]).toEqual([1, [InkRenderer.VERSION], 'Saturday 21 November 2026'])
  })

  it.each([
    ['a diary page renamed by another date', true, '2026-11-22', 2, 'Sunday 22 November 2026'],
    ['a diary page whose name is cleared', true, '', 2, null],
    ['a notebook page renamed', false, '2026-11-22', 1, null],
  ])('draws %s again only when its heading changes', async (_name, diary, day, loads, heading) => {
    const shown = await presented({ ids: ['p1'], days: diary ? ['2026-11-21'] : undefined })
    shown.provider.answers.set('p1', { page: exportPage([pen('s1')], undefined, diary ? day : undefined), seq: 11 })
    const attrs = noteAttrs(['p1'])
    attrs.note.pages = [{ ...attrs.note.pages[0], name: day }]
    shown.provider.setAttrs(diary ? asDiary(attrs, day) : attrs)
    await settle()
    expect([shown.provider.loads, headingOf(shown.root)]).toEqual([loads, heading])
  })

  it.each([
    ['made by another renderer', (/** @type {string} */ d) => d.replace(`data-ink-renderer="${InkRenderer.VERSION}"`, 'data-ink-renderer="0"')],
    ['holding an element the renderer never writes', (/** @type {string} */ d) => d.replace('</defs>', '</defs><image href="x"/>')],
    ['holding an attribute the renderer never writes', (/** @type {string} */ d) => d.replace('<g data-ink="pen"', '<g onclick="x()" data-ink="pen"')],
    ['painted with anything but a colour or a tone', (/** @type {string} */ d) => d.replace('fill="#000"', 'fill="url(http://x/y)"')],
    ['missing a layer', (/** @type {string} */ d) => d.replace('data-ink="live"', 'data-ink="other"')],
    ['no SVG', () => '<p>x</p>'],
  ])('asks for the page in full when its kept drawing is %s', async (_name, spoil) => {
    const strokes = [pen('s1'), pencil('t1')]
    const full = await presented({ strokes, key: 'ab12' })
    const drawing = spoil(full.provider.kept[0].drawing)
    expect(drawing).not.toBe(full.provider.kept[0].drawing)
    const { provider, root } = await presented({ strokes, key: 'ab12', drawing })
    expect(provider.renderers).toEqual([InkRenderer.VERSION, undefined])
    expect([strokeEls(root, 's1').length, bandData(root)]).toEqual([1, bandData(full.root)])
    expect(provider.kept).toHaveLength(1)
  })

  it('applies the stroke events heard while a page loads above the seq it is answered at', async () => {
    const provider = new FakeInkProvider(noteAttrs(['p1']))
    provider.defer = true
    const lens = new DigitalNoteLens(UUID, { provider, inkPages: inkPagesOver(provider) })
    const root = document.createElement('div')
    await lens.presentMode('page', root)
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p1', seq: 3, stroke: pen('early') })
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p1', seq: 5, stroke: pen('late') })
    provider.waiting[0].resolve({ page: exportPage([pen('s1')]), seq: 4 })
    await settle()
    expect(strokeEls(root, 'early')).toHaveLength(0)
    expect(strokeEls(root, 'late')).toHaveLength(1)
  })

  it('keeps the page turned from on screen until the page turned to is drawn', async () => {
    const { provider, root, surface } = await presented()
    provider.answers.set('p2', { page: exportPage([pen('s2')]), seq: 10 })
    provider.defer = true
    surface.turn(1)
    await settle()
    const blocks = () => [...root.querySelectorAll('.ink-page-block')].map((el) => [el.getAttribute('data-id'), el.hasAttribute('data-leaving')])
    expect([blocks(), strokeEls(root, 's1').length]).toEqual([[['p1', true], ['p2', false]], 1])
    provider.waiting[0].resolve({ page: exportPage([pen('s2')]), seq: 10 })
    await settle()
    expect([blocks(), strokeEls(root, 's1').length, strokeEls(root, 's2').length]).toEqual([[['p2', false]], 0, 1])
  })

  it('marks a page with ink not seen, and showing it clears the mark', async () => {
    const { provider, root, bar } = await presented()
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p2', seq: 11, stroke: pen('s2') })
    expect([unseenPage(bar, 2), unseenPage(bar, 1), chosenPage(bar)]).toEqual([true, false, 'p1'])
    expect(strokeEls(root, 's2')).toHaveLength(0)
    choose(bar, 'tb-page-select', 'p2')
    await settle()
    expect(position(bar)).toBe('2 / 2')
    expect([unseenPage(bar, 2), chosenPage(bar)]).toEqual([false, 'p2'])
  })

  it.each([
    ['previous', 'tb-page-prev', 'p2', 'p1'],
    ['next', 'tb-page-next', 'p1', 'p2'],
  ])('turns to the %s page from the toolbar, and dims the turn that would leave the note', async (_name, id, from, to) => {
    const { bar, surface } = await presented()
    surface.showPage(from)
    await settle()
    expect(item(bar, id)?.disabled).toBe(false)
    tap(bar, id)
    await settle()
    expect(surface.shownPage).toBe(to)
    expect(item(bar, id)?.disabled).toBe(true)
  })

  it('draws the stroke under the pen in the live layer, once a frame', async () => {
    const { provider, root } = await presented()
    provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'p1', view: 'live-view' })
    provider.emit({ change: InkChange.InkLive, records: [begin(7), ...points(7, 0, 4)] })
    provider.emit({ change: InkChange.InkLive, records: points(7, 4, 4) })
    provider.emit({ change: InkChange.InkLive, records: points(7, 8, 4) })
    expect(frames.queued.size).toBe(1)
    expect(layer(root, 'live').children).toHaveLength(0)
    frames.run()
    expect(layer(root, 'live').children).toHaveLength(1)
    const first = layer(root, 'live').firstElementChild
    provider.emit({ change: InkChange.InkLive, records: points(7, 12, 4) })
    frames.run()
    expect(layer(root, 'live').children).toHaveLength(1)
    expect(layer(root, 'live').firstElementChild).not.toBe(first)
    expect(layer(root, 'live').firstElementChild?.getAttribute('d')).not.toBe(first?.getAttribute('d'))
  })

  it('draws a pencil stroke under the pen in its tone, one path per band and its tail, and its commit changes nothing drawn', async () => {
    const { provider, root } = await presented()
    const stroke = { ...pencil('s7'), points: pencil('s7').points.slice(0, 36) }
    const records = stroke.points.map((q) => ({ record: 'point', stroke: 7, tool: null, widthClass: 0, ...q }))
    /** @param {Element} scope @returns {string[]} the path data drawn in each band's tone, lightest first */
    const toned = (scope) => INK_RULES.tone.keep.map((_, i) => [...scope.querySelectorAll(`path[fill="url(#ink-b${i})"]`)].map((el) => el.getAttribute('d')).join(''))
    provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'p1', view: 'live-view' })
    provider.emit({ change: InkChange.InkLive, records: [{ ...begin(7, 'pencil'), widthClass: stroke.widthClass }, ...records.slice(0, 12)] })
    frames.run()
    const first = layer(root, 'live').querySelector('path')
    expect(first?.getAttribute('fill')).toMatch(/^url\(#ink-b\d\)$/)
    for (let n = 12; n < records.length; n += 5) {
      provider.emit({ change: InkChange.InkLive, records: records.slice(n, n + 5) })
      frames.run()
    }
    expect(layer(root, 'live').querySelector('path')).toBe(first)
    const live = toned(layer(root, 'live'))
    expect(live.filter(Boolean).length).toBeGreaterThan(1)
    expect(layer(root, 'live').querySelectorAll('path').length).toBeLessThanOrEqual(live.filter(Boolean).length + 1)
    provider.emit({ change: InkChange.InkLive, records: [mark('end', 7)] })
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p1', seq: 11, stroke })
    expect(layer(root, 'live').children).toHaveLength(0)
    expect(bandData(root)).toEqual(live)
  })

  it('keeps an ended live stroke until its committed stroke is drawn, and then only that', async () => {
    const { provider, root } = await presented()
    provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'p1', view: 'live-view' })
    provider.emit({ change: InkChange.InkLive, records: [begin(7), ...points(7, 0, 12), mark('end', 7)] })
    frames.run()
    expect(layer(root, 'live').children).toHaveLength(1)
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p1', seq: 11, stroke: pen('s7', 0.5, 0.4) })
    expect(layer(root, 'live').children).toHaveLength(0)
    expect(strokeEls(root, 's7')).toHaveLength(1)
  })

  it('takes an ended live stroke no committed stroke claims away after a while', async () => {
    const { provider, root } = await presented()
    vi.useFakeTimers()
    provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'p1', view: 'live-view' })
    provider.emit({ change: InkChange.InkLive, records: [begin(7, 'pencil'), ...points(7, 0, 12), mark('end', 7)] })
    frames.run()
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p1', seq: 11, stroke: pen('s7') })
    expect(layer(root, 'live').children).toHaveLength(1)
    vi.advanceTimersByTime(3000)
    expect(layer(root, 'live').children).toHaveLength(0)
  })

  it('drops a live stroke the tablet abandons', async () => {
    const { provider, root } = await presented()
    provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'p1', view: 'live-view' })
    provider.emit({ change: InkChange.InkLive, records: [begin(7), ...points(7, 0, 12)] })
    frames.run()
    provider.emit({ change: InkChange.InkLive, records: [mark('remove', 7)] })
    expect(layer(root, 'live').children).toHaveLength(0)
  })

  it('draws no live records while the page shown is not the live page', async () => {
    const { provider, root, surface } = await presented()
    provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'p1', view: 'live-view' })
    surface.turn(1)
    await settle()
    provider.emit({ change: InkChange.InkLive, records: [begin(7), ...points(7, 0, 12)] })
    expect(frames.queued.size).toBe(0)
    expect(layer(root, 'live').children).toHaveLength(0)
  })

  it('never moves the reader off the page shown, marks the live page while it is written, and offers the Live view', async () => {
    const { provider, root, bar, surface, lens } = await presented()
    /** @type {any[]} */
    const intents = []
    lens.onEvent((e) => { if (e.type === 'open-container') intents.push(e) })
    expect(openLive(bar)).toBeNull()
    provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'p2', view: 'live-view' })
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p2', seq: 11, stroke: pen('s2') })
    await settle()
    expect([surface.shownPage, position(bar), provider.loads, unseenPage(bar, 2)]).toEqual(['p1', '1 / 2', 1, true])
    openLive(bar)?.click()
    expect(intents).toEqual([{ type: 'open-container', uuid: 'live-view' }])

    surface.turn(1)
    await settle()
    provider.emit({ change: InkChange.InkLive, records: [begin(7), ...points(7, 0, 4)] })
    frames.run()
    expect([surface.shownPage, layer(root, 'live').children.length]).toEqual(['p2', 1])
    provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'p1', view: 'live-view' })
    await settle()
    expect([surface.shownPage, provider.loads]).toEqual(['p2', 2])

    provider.emit({ change: InkChange.InkLivePage, live: false, pageId: null, view: null })
    expect(openLive(bar)).toBeNull()
    surface.openLive()
    expect(intents).toHaveLength(1)
  })

  it('reloads the shown page when the log restarts, and holds the new seq', async () => {
    const { provider, root } = await presented()
    provider.answers.set('p1', { page: exportPage([pen('n1')]), seq: 2 })
    provider.emit({ change: InkChange.InkLogRestarted })
    await settle()
    expect(provider.calls.filter((c) => c === 'loadPage p1')).toHaveLength(2)
    expect(strokeEls(root, 's1')).toHaveLength(0)
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p1', seq: 3, stroke: pen('n2') })
    expect(strokeEls(root, 'n2')).toHaveLength(1)
  })

  it.each([
    ['a page added', ['p1', 'p2', 'p3'], '1 / 3', 1],
    ['the shown page removed', ['p2'], '1 / 1', 2],
  ])('follows the block when %s', async (_name, ids, shows, loads) => {
    const { provider, bar } = await presented()
    provider.answers.set('p3', { page: exportPage([]), seq: 10 })
    provider.setAttrs(noteAttrs(ids))
    await settle()
    expect(position(bar)).toBe(shows)
    expect(provider.loads).toBe(loads)
  })

  it.each([
    [NotebookSurface.Mode.PAGE, 'a page it lists', ['p1']],
    [NotebookSurface.Mode.PAGE, 'no page', []],
    [NotebookSurface.Mode.TRANSCRIPT, 'no page', []],
  ])('in %s, says a note with no published log listing %s is syncing, and shows its page once the log restarts', async (mode, _name, ids) => {
    const shown = await presented({ ids, syncing: true })
    await shown.lens.setMode(mode)
    await settle()
    const panel = () => /** @type {HTMLElement|null} */ ([...shown.root.querySelectorAll('.ink-syncing')].find((p) => !p.closest('[hidden]')) || null)
    expect(panel()?.hidden).toBe(false)
    expect(panel()?.textContent).toMatch(/Syncing from the tablet/)
    shown.provider.syncing = false
    shown.provider.answers.set('p1', { page: exportPage([pen('n1')]), seq: 3 })
    shown.provider.setAttrs(noteAttrs(['p1']))
    shown.provider.emit({ change: InkChange.InkLogRestarted })
    await settle()
    expect(panel() === null || panel()?.hidden).toBe(true)
    if (mode === NotebookSurface.Mode.PAGE) expect(strokeEls(shown.root, 'n1')).toHaveLength(1)
    else expect(shown.root.querySelector('.ink-page-block')?.getAttribute('data-id')).toBe('p1')
  })

  it('asks again for a page that could not be loaded when the block changes', async () => {
    const { provider, root } = await presented({ ids: ['p1'] })
    provider.answers.delete('p1')
    provider.emit({ change: InkChange.InkLogRestarted })
    await settle()
    expect(root.querySelector('.ink-page__empty')?.textContent).toMatch(/could not be loaded/)
    provider.answers.set('p1', { page: exportPage([pen('n1')]), seq: 3 })
    provider.setAttrs(noteAttrs(['p1']))
    await settle()
    expect(strokeEls(root, 'n1')).toHaveLength(1)
    provider.setAttrs(noteAttrs(['p1']))
    await settle()
    expect(provider.loads).toBe(3)
  })

  it.each([
    ['all its ink, wherever it lies on the plane', [pen('a', -0.6, -0.4), pen('b', 1.4, 0.9)]],
    ['the sheet at the origin when it has none', []],
  ])('opens a whiteboard that is not live framing %s', async (_name, strokes) => {
    const { root } = await whiteboard(strokes)
    const w = shownWindow(root)
    expect((w.x1 - w.x0) / (w.y1 - w.y0)).toBeCloseTo(SURROUND.width / SURROUND.height, 3)
    if (!strokes.length) expectWindow(w, { x0: 0, y0: 0, x1: 1, y1: SURROUND.height / SURROUND.width })
    const points = strokes.flatMap((s) => s.points)
    for (const p of points) {
      expect(p.x).toBeGreaterThan(w.x0)
      expect(p.x).toBeLessThan(w.x1)
      expect(p.y).toBeGreaterThan(w.y0)
      expect(p.y).toBeLessThan(w.y1)
    }
    if (points.length) {
      const xs = points.map((p) => p.x)
      const ys = points.map((p) => p.y)
      const tight = (w.x1 - w.x0) - (Math.max(...xs) - Math.min(...xs)) <= 0.1001 || (w.y1 - w.y0) - (Math.max(...ys) - Math.min(...ys)) <= 0.1001
      expect(tight).toBe(true)
      expect(strokeEls(root, 'a')).toHaveLength(1)
    }
  })

  it.each([
    ['a VIEW', [view(-1.3, 2.17)]],
    ["a begin's origin", [begin(7, 'pen', -2, 0.5)]],
  ])("keeps the reader's window when the tablet moves its own, by %s", async (_name, records) => {
    const { provider, root } = await whiteboard()
    const before = svgOf(root).getAttribute('viewBox')
    provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'w1', view: 'live-view' })
    provider.emit({ change: InkChange.InkLive, records })
    frames.run()
    expect(svgOf(root).getAttribute('viewBox')).toBe(before)
  })

  /** The plane point under a client point of the laid-out sheet. */
  const planeAt = (/** @type {HTMLElement} */ root, /** @type {number} */ cx, /** @type {number} */ cy) => {
    const w = shownWindow(root)
    return { x: w.x0 + (cx - 100) / SURROUND.width * (w.x1 - w.x0), y: w.y0 + (cy - 50) / SURROUND.height * (w.y1 - w.y0) }
  }

  it.each([
    ['dragging the sheet', (/** @type {HTMLElement} */ root) => drag(root, [[400, 400], [350, 380], [300, 350]]),
      (/** @type {any} */ before, /** @type {any} */ after) => {
        const u = (before.x1 - before.x0) / SURROUND.width
        expectWindow(after, { x0: before.x0 + 100 * u, y0: before.y0 + 50 * u, x1: before.x1 + 100 * u, y1: before.y1 + 50 * u })
      }],
    ['the wheel', (/** @type {HTMLElement} */ root) => expect(wheel(root, { deltaX: 30, deltaY: 120 }).defaultPrevented).toBe(true),
      (/** @type {any} */ before, /** @type {any} */ after) => {
        const u = (before.x1 - before.x0) / SURROUND.width
        expectWindow(after, { x0: before.x0 + 30 * u, y0: before.y0 + 120 * u, x1: before.x1 + 30 * u, y1: before.y1 + 120 * u })
      }],
    ['Ctrl and the wheel, about the pointer', (/** @type {HTMLElement} */ root) => wheel(root, { deltaY: -200, ctrlKey: true, clientX: 250, clientY: 300 }),
      (/** @type {any} */ before, /** @type {any} */ after, /** @type {HTMLElement} */ root) => {
        expect(after.x1 - after.x0).toBeCloseTo((before.x1 - before.x0) / Math.exp(0.4), 4)
        const p = planeAt(root, 250, 300)
        expect(p.x).toBeCloseTo(before.x0 + 150 / SURROUND.width * (before.x1 - before.x0), 3)
        expect(p.y).toBeCloseTo(before.y0 + 250 / SURROUND.height * (before.y1 - before.y0), 3)
      }],
    ['an arrow key', (/** @type {HTMLElement} */ root) => expect(key(root, 'ArrowRight').defaultPrevented).toBe(true),
      (/** @type {any} */ before, /** @type {any} */ after) => {
        const step = 0.1 * (before.x1 - before.x0)
        expectWindow(after, { ...before, x0: before.x0 + step, x1: before.x1 + step })
      }],
    ['the + key', (/** @type {HTMLElement} */ root) => expect(key(root, '+', { shiftKey: true }).defaultPrevented).toBe(true),
      (/** @type {any} */ before, /** @type {any} */ after) => {
        expect((before.x1 - before.x0) / (after.x1 - after.x0)).toBeCloseTo(1.25, 4)
        expect((after.x0 + after.x1) / 2).toBeCloseTo((before.x0 + before.x1) / 2, 4)
      }],
    ['the zoom out button, after two zooms in', (/** @type {HTMLElement} */ _root, /** @type {HTMLElement} */ bar) => { tap(bar, 'tb-zoom-in'); tap(bar, 'tb-zoom-in'); tap(bar, 'tb-zoom-out') },
      (/** @type {any} */ before, /** @type {any} */ after) => {
        expect((before.x1 - before.x0) / (after.x1 - after.x0)).toBeCloseTo(1.25, 4)
        expect((after.y0 + after.y1) / 2).toBeCloseTo((before.y0 + before.y1) / 2, 4)
      }],
    ['the 100% button', (/** @type {HTMLElement} */ _root, /** @type {HTMLElement} */ bar) => tap(bar, 'tb-zoom-actual'),
      (/** @type {any} */ before, /** @type {any} */ after) => {
        expect((after.x1 - after.x0) * GRID).toBeCloseTo(SURROUND.width, 1)
        expect((after.x0 + after.x1) / 2).toBeCloseTo((before.x0 + before.x1) / 2, 4)
      }],
    ['the fit all button', (/** @type {HTMLElement} */ _root, /** @type {HTMLElement} */ bar) => tap(bar, 'tb-zoom-fit'),
      (/** @type {any} */ _before, /** @type {any} */ after) => {
        expect(after.x0).toBeLessThan(0.2)
        expect(after.x1).toBeGreaterThan(2.51)
      }],
  ])('%s moves the window, redrawing only the ruling, and the tablet does not move it back', async (_name, gesture, check) => {
    const { provider, root, bar } = await whiteboard()
    provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'w1', view: 'live-view' })
    provider.emit({ change: InkChange.InkLive, records: [view(2, 3)] })
    frames.run()
    const before = shownWindow(root)
    const svg = svgOf(root)
    const nodes = [...root.querySelectorAll('[data-stroke]')]
    const ruling = layer(root, 'ruling')
    gesture(root, bar)
    frames.run()
    check(before, shownWindow(root), root)
    expect([svgOf(root), [...root.querySelectorAll('[data-stroke]')], layer(root, 'ruling')]).toEqual([svg, nodes, ruling])
    const moved = svgOf(root).getAttribute('viewBox')
    provider.emit({ change: InkChange.InkLive, records: [view(-4, -4)] })
    frames.run()
    expect(svgOf(root).getAttribute('viewBox')).toBe(moved)
  })

  it('holds zoom between a quarter of a sheet and all the ink', async () => {
    const { root, surface } = await whiteboard([pen('a', -3, -2), pen('b', 4, 5)])
    const fit = shownWindow(root)
    for (let i = 0; i < 20; i++) key(root, '+', { shiftKey: true })
    frames.run()
    expect(shownWindow(root).x1 - shownWindow(root).x0).toBeCloseTo(0.25, 4)
    for (let i = 0; i < 40; i++) key(root, '-')
    frames.run()
    expect(shownWindow(root).x1 - shownWindow(root).x0).toBeCloseTo(fit.x1 - fit.x0, 4)
    surface.fitAll()
    frames.run()
    expectWindow(shownWindow(root), fit)
  })

  it.each([
    ['right', 3.5, 0.3],
    ['left', -3, 0.4],
    ['bottom', 0.3, 4],
    ['top', 0.3, -3],
  ])('marks the %s edge for a stroke added beyond a window the reader has moved, until the window shows it', async (edge, x, y) => {
    const { provider, root, surface } = await whiteboard([pen('a', 0.2, 0.2)])
    key(root, 'ArrowDown')
    frames.run()
    expect(edgeMarks(root)).toEqual([])
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'w1', seq: 11, stroke: pen('far', x, y) })
    expect(strokeEls(layer(root, 'pen'), 'far')).toHaveLength(1)
    expect(edgeMarks(root)).toEqual([edge])
    surface.fitAll()
    frames.run()
    expect(edgeMarks(root)).toEqual([])
  })

  it('marks no edge for a stroke added inside the window, and drops the mark of one removed', async () => {
    const { provider, root } = await whiteboard([pen('a', 0.2, 0.2)])
    key(root, 'ArrowDown')
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'w1', seq: 11, stroke: pen('near', 0.25, 0.22) })
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'w1', seq: 12, stroke: pen('far', 6, 0.3) })
    expect(edgeMarks(root)).toEqual(['right'])
    provider.emit({ change: InkChange.InkStrokeRemoved, pageId: 'w1', seq: 13, strokeId: 'far' })
    expect(edgeMarks(root)).toEqual([])
  })

  describe('Fit all, which goes on framing the ink until the reader moves the window', () => {
    /** @param {HTMLElement} bar @returns {boolean} whether Fit all is drawn pressed */
    const fitting = (bar) => !!item(bar, 'tb-zoom-fit')?.classList.contains('active')
    /** @param {{x0: number, y0: number, x1: number, y1: number}} w @param {number} x @param {number} y */
    const inside = (w, x, y) => x > w.x0 && x < w.x1 && y > w.y0 && y < w.y1

    it('is in force when a whiteboard opens framing its ink: a stroke committed far outside is framed with the rest, and its removal frames the rest again', async () => {
      const { provider, root, bar } = await whiteboard()
      const opened = shownWindow(root)
      expect(fitting(bar)).toBe(true)
      provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'w1', seq: 11, stroke: pen('far', 7, 4) })
      frames.run()
      const grown = shownWindow(root)
      expect([inside(grown, 7.01, 4.01), inside(grown, 0.2, 0.2), edgeMarks(root), fitting(bar)]).toEqual([true, true, [], true])
      provider.emit({ change: InkChange.InkStrokeRemoved, pageId: 'w1', seq: 12, strokeId: 'far' })
      frames.run()
      expectWindow(shownWindow(root), opened)
      expect(fitting(bar)).toBe(true)
    })

    it('leaves the window where it is for a stroke committed inside it', async () => {
      const { provider, root } = await whiteboard()
      const before = svgOf(root).getAttribute('viewBox')
      provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'w1', seq: 11, stroke: pen('near', 1, 1) })
      frames.run()
      expect(svgOf(root).getAttribute('viewBox')).toBe(before)
    })

    it('grows the window to keep the pen in view while a live stroke runs out of it, and never moves it for one inside', async () => {
      const { provider, root } = await whiteboard()
      const before = svgOf(root).getAttribute('viewBox')
      provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'w1', view: 'live-view' })
      /** @param {number} x @param {number} y @param {number} t */
      const at = (x, y, t) => ({ record: 'point', stroke: 7, tool: null, widthClass: 0, x, y, pressure: 0.5, tMillis: t, tiltX: 0, tiltY: 0 })
      provider.emit({ change: InkChange.InkLive, records: [begin(7, 'pen', 0, 0), at(1, 1, 0), at(1.5, 1.2, 10)] })
      frames.run()
      expect(svgOf(root).getAttribute('viewBox')).toBe(before)
      for (const [i, x] of [5, 6, 8].entries()) {
        provider.emit({ change: InkChange.InkLive, records: [at(x, 1.5, 20 + i * 10)] })
        frames.run()
        expect(inside(shownWindow(root), x, 1.5)).toBe(true)
      }
      provider.emit({ change: InkChange.InkLive, records: [mark('end', 7)] })
      provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'w1', seq: 11, stroke: { ...pen('s7', 1, 1), points: [{ x: 1, y: 1, pressure: 0.5, tMillis: 0 }, { x: 8, y: 1.5, pressure: 0.5, tMillis: 40 }] } })
      frames.run()
      const framed = shownWindow(root)
      expect([inside(framed, 8, 1.5), inside(framed, 0.2, 0.2), layer(root, 'live').children.length]).toEqual([true, true, 0])
    })

    it.each([
      ['dragging the sheet', (/** @type {HTMLElement} */ root) => drag(root, [[400, 400], [380, 390]])],
      ['the wheel', (/** @type {HTMLElement} */ root) => wheel(root, { deltaY: 20 })],
      ['Ctrl and the wheel', (/** @type {HTMLElement} */ root) => wheel(root, { deltaY: -50, ctrlKey: true, clientX: 300, clientY: 200 })],
      ['an arrow key', (/** @type {HTMLElement} */ root) => key(root, 'ArrowLeft')],
      ['the + key', (/** @type {HTMLElement} */ root) => key(root, '+', { shiftKey: true })],
      ['the zoom in button', (/** @type {HTMLElement} */ _root, /** @type {HTMLElement} */ bar) => tap(bar, 'tb-zoom-in')],
      ['the zoom out button', (/** @type {HTMLElement} */ _root, /** @type {HTMLElement} */ bar) => tap(bar, 'tb-zoom-out')],
      ['the 100% button', (/** @type {HTMLElement} */ _root, /** @type {HTMLElement} */ bar) => tap(bar, 'tb-zoom-actual')],
    ])('ends when the reader moves the window by %s: ink outside it is marked at the edge and the window stays, until Fit all is pressed again', async (_name, gesture) => {
      const { provider, root, bar } = await whiteboard()
      gesture(root, bar)
      frames.run()
      const taken = svgOf(root).getAttribute('viewBox')
      expect(fitting(bar)).toBe(false)
      provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'w1', seq: 11, stroke: pen('far', 9, 0.5) })
      frames.run()
      expect([svgOf(root).getAttribute('viewBox'), edgeMarks(root)]).toEqual([taken, ['right']])
      tap(bar, 'tb-zoom-fit')
      frames.run()
      expect([fitting(bar), inside(shownWindow(root), 9.01, 0.51), edgeMarks(root)]).toEqual([true, true, []])
      provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'w1', seq: 12, stroke: pen('farther', -6, 0.5) })
      frames.run()
      expect(inside(shownWindow(root), -5.99, 0.51)).toBe(true)
    })

    it.each([
      ['fitting, is framed round the ink as it is when the tab comes back', true],
      ['moved by the reader, keeps its place', false],
    ])('carries across a tab switch: a window %s', async (_name, fits) => {
      const shown = await whiteboard()
      if (!fits) { key(shown.root, 'ArrowDown'); frames.run() }
      const before = shownWindow(shown.root)
      const viewState = shown.lens.viewState
      shown.lens.destroy()
      shown.provider.answers.set('w1', { page: exportPage([pen('a', 0.2, 0.2), pen('b', 2.4, 1.6), pen('away', 6, 3)], DOTS), seq: 12 })
      const lens = new DigitalNoteLens(UUID, { provider: shown.provider, inkPages: shown.inkPages, viewState })
      shown.toolbar.show(lens)
      await lens.presentMode('page', shown.root)
      await settle()
      layOut(shown.root, SURROUND)
      frames.run()
      const after = shownWindow(shown.root)
      expect([fitting(shown.bar), inside(after, 6.01, 3.01)]).toEqual([fits, fits])
      if (!fits) expectWindow(after, before)
      shown.provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'w1', seq: 13, stroke: pen('later', -4, 0.5) })
      frames.run()
      expect(inside(shownWindow(shown.root), -3.99, 0.51)).toBe(fits)
    })
  })

  it("draws 100% pressed while the reader's window is at it, and Fit all while the window follows the ink", async () => {
    const { root, bar } = await whiteboard()
    const pressed = () => ['tb-zoom-actual', 'tb-zoom-fit'].filter((id) => item(bar, id)?.classList.contains('active'))
    expect(pressed()).toEqual(['tb-zoom-fit'])
    tap(bar, 'tb-zoom-actual')
    frames.run()
    expect(pressed()).toEqual(['tb-zoom-actual'])
    drag(root, [[400, 400], [350, 380]])
    frames.run()
    expect(pressed()).toEqual(['tb-zoom-actual'])
    wheel(root, { deltaY: -200, ctrlKey: true, clientX: 300, clientY: 200 })
    frames.run()
    expect(pressed()).toEqual([])
    tap(bar, 'tb-zoom-actual')
    frames.run()
    layOut(root, { width: SURROUND.width * 2, height: SURROUND.height * 2 })
    resizes.resize(/** @type {Element} */ (root.querySelector('.ink-page__surround')), SURROUND.width * 2, SURROUND.height * 2)
    expect(pressed()).toEqual([])
    tap(bar, 'tb-zoom-fit')
    frames.run()
    expect(pressed()).toEqual(['tb-zoom-fit'])
  })

  it.each([
    ['larger than its surround', [3000, 4000], [200, 350]],
    ['that fits its surround', [1000, 500], [100, 300]],
  ])('scrolls a fixed page %s with a drag, and only then', async (_name, [scrollWidth, scrollHeight], scrolled) => {
    const { root } = await presented()
    const surround = /** @type {HTMLElement} */ (root.querySelector('.ink-page__surround'))
    for (const [name, value] of Object.entries({ scrollWidth, scrollHeight, clientWidth: 1000, clientHeight: 500 })) {
      Object.defineProperty(surround, name, { value, configurable: true })
    }
    Object.assign(surround, { scrollLeft: 100, scrollTop: 300 })
    drag(root, [[400, 400], [350, 380], [300, 350]])
    expect([surround.scrollLeft, surround.scrollTop]).toEqual(scrolled)
  })

  it('leaves a fixed page that fits to itself: no gesture or zoom key moves it', async () => {
    const { root, bar, surface } = await presented()
    layOut(root, {})
    const viewBox = svgOf(root).getAttribute('viewBox')
    expect(wheel(root, { deltaY: 100 }).defaultPrevented).toBe(false)
    drag(root, [[400, 400], [300, 300]])
    expect(key(root, '+', { shiftKey: true }).defaultPrevented).toBe(false)
    expect(key(root, '-').defaultPrevented).toBe(false)
    expect([surface.pannable, surface.panBy(0.1, 0), surface.fitAll(), surface.window]).toEqual([false, false, false, null])
    expect(frames.queued.size).toBe(0)
    expect(svgOf(root).getAttribute('viewBox')).toBe(viewBox)
    expect([item(bar, 'tb-zoom-in'), item(bar, 'tb-scale') !== null]).toEqual([null, true])
  })

  it('never scrolls the reader to a live stroke written out of view', async () => {
    const { provider, root } = await presented()
    const surround = /** @type {HTMLElement} */ (root.querySelector('.ink-page__surround'))
    surround.getBoundingClientRect = () => /** @type {DOMRect} */ ({ left: 0, top: 0, width: 1000, height: 300, right: 1000, bottom: 300 })
    const scrollTo = vi.fn()
    surround.scrollTo = /** @type {any} */ (scrollTo)
    svgOf(root).getBoundingClientRect = () => /** @type {DOMRect} */ ({ left: 0, top: 0, width: 1000, height: 1000 / ASPECT, right: 1000, bottom: 1000 / ASPECT })
    provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'p1', view: 'live-view' })
    provider.emit({ change: InkChange.InkLive, records: [begin(7), ...points(7, 0, 4)] })
    frames.run()
    expect(layer(root, 'live').children).toHaveLength(1)
    expect(scrollTo).not.toHaveBeenCalled()
  })

  it.each([
    ['a fixed page', {}, ['Page 1 of 2', '2 strokes', 'Note Air 2']],
    ['a whiteboard', { ids: ['w1'], bounds: 'unbounded' }, ['Whiteboard', '2 strokes', 'Note Air 2']],
  ])('reports where the reader is, the ink on %s and the device it was written on to the status bar', async (_name, opts, readout) => {
    const { provider, lens } = await presented({ ...opts, strokes: [pen('s1')] })
    /** @type {any[]} */
    const seen = []
    lens.onEvent((e) => { if (e.type === 'stats') seen.push(e) })
    expect(lens.stats().readout?.map((c) => c.text)).toEqual([readout[0], '1 stroke', 'Note Air 2'])
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: opts.ids ? 'w1' : 'p1', seq: 11, stroke: pen('s2') })
    expect(seen.at(-1).readout.map((/** @type {any} */ c) => c.text)).toEqual(readout)
  })

  it('counts every stroke on the page, one that draws nothing included', async () => {
    const dot = { ...pencil('dot'), points: pencil('dot').points.slice(0, 1) }
    const { root, lens } = await presented({ strokes: [pen('s1'), dot] })
    expect(strokeEls(root, 'dot')).toHaveLength(0)
    expect(lens.stats().readout?.map((c) => c.text)).toEqual(['Page 1 of 2', '2 strokes', 'Note Air 2'])
  })

  it("gives a whiteboard's window the surround's shape: framed again while it frames the ink, otherwise kept about its centre", async () => {
    const { root } = await whiteboard()
    const surround = /** @type {HTMLElement} */ (root.querySelector('.ink-page__surround'))
    resizes.resize(surround, 600, 600)
    frames.run()
    const square = shownWindow(root)
    expect((square.x1 - square.x0) / (square.y1 - square.y0)).toBeCloseTo(1, 3)
    for (const [x, y] of [[0.2, 0.2], [2.51, 1.644]]) {
      expect([x > square.x0, x < square.x1, y > square.y0, y < square.y1]).toEqual([true, true, true, true])
    }
    key(root, 'ArrowRight')
    frames.run()
    const moved = shownWindow(root)
    resizes.resize(surround, SURROUND.width, SURROUND.height)
    frames.run()
    const wide = shownWindow(root)
    expect((wide.x1 - wide.x0) / (wide.y1 - wide.y0)).toBeCloseTo(2, 3)
    expect([(wide.x0 + wide.x1) / 2, (wide.y0 + wide.y1) / 2, wide.x1 - wide.x0])
      .toEqual([(moved.x0 + moved.x1) / 2, (moved.y0 + moved.y1) / 2, moved.x1 - moved.x0].map((v) => expect.closeTo(v, 3)))
  })

  describe('across a tab switch', () => {
    /**
     * Destroys the lens, as a tab switch does, and presents another over the
     * same note with the view state the first one reported.
     * @param {{provider: FakeInkProvider, lens: DigitalNoteLens, root: HTMLElement, toolbar: any}} shown
     */
    const remount = async (shown) => {
      const viewState = shown.lens.viewState
      shown.lens.destroy()
      const lens = new DigitalNoteLens(UUID, { provider: shown.provider, inkPages: shown.inkPages, viewState })
      shown.toolbar.show(lens)
      await lens.presentMode('wysiwyg', shown.root)
      await settle()
      return { ...shown, lens, surface: /** @type {NotebookSurface} */ (lens.surface) }
    }
    /** A stroke begun `startMillis` after the note was created. @param {string} id @param {number} startMillis */
    const at = (id, startMillis) => ({ ...pen(id), startMillis })

    describe.each([NotebookSurface.Mode.PAGE, NotebookSurface.Mode.TRANSCRIPT])('revealing a page in %s mode', (mode) => {
      /** A note of three pages shown in `mode` at p2. */
      const atP2 = async () => {
        const shown = await presented({ ids: ['p1', 'p2', 'p3'] })
        if (mode === NotebookSurface.Mode.TRANSCRIPT) await shown.lens.toggleMode()
        await settle()
        const surface = /** @type {any} */ (shown.lens.surface)
        surface.turn(1)
        await settle()
        return shown
      }
      /**
       * Destroys the lens, as a tab switch does, and presents another over the same note with
       * the view state the first one reported, asked to reveal `leaf` before it is presented.
       * @param {any} shown @param {string} leaf
       */
      const reopened = async (shown, leaf) => {
        const viewState = shown.lens.viewState
        shown.lens.destroy()
        const lens = new DigitalNoteLens(UUID, { provider: shown.provider, inkPages: shown.inkPages, viewState })
        lens.reveal(leaf)
        shown.toolbar.show(lens)
        const asked = shown.provider.calls.length
        await lens.presentMode('wysiwyg', shown.root)
        await settle()
        return { lens, surface: /** @type {any} */ (lens.surface), asked: shown.provider.calls.slice(asked) }
      }

      it('opens at a page asked before it is presented, over the page it was left on, and then forgets it', async () => {
        const shown = await atP2()
        const { lens, surface, asked } = await reopened(shown, 'p3')
        expect([lens.mode, surface.shownPage, chosenPage(shown.bar)]).toEqual([mode, 'p3', 'p3'])
        expect(asked.filter((call) => call.endsWith(' p2'))).toEqual([])
        surface.turn(-2)
        await lens.toggleMode()
        await settle()
        expect(/** @type {any} */ (lens.surface).shownPage).toBe('p1')
      })

      it('opens where it was left when the page asked is not among its pages', async () => {
        const { surface } = await reopened(await atP2(), 'p9')
        expect(surface.shownPage).toBe('p2')
      })

      it('shows a page asked while it is presented, and keeps it when presented again', async () => {
        const shown = await atP2()
        shown.lens.reveal('p3')
        shown.lens.reveal('p9')
        await settle()
        expect(/** @type {any} */ (shown.lens.surface).shownPage).toBe('p3')
        await shown.lens.presentMode('wysiwyg', shown.root)
        await settle()
        expect([shown.lens.mode, /** @type {any} */ (shown.lens.surface).shownPage]).toEqual([mode, 'p3'])
      })
    })

    describe.each([NotebookSurface.Mode.PAGE, NotebookSurface.Mode.TRANSCRIPT])('the page a note opens at in %s mode', (mode) => {
      /** The view a lens is handed: `mode`, at `page`. @param {string|null} page */
      const handed = (page) => ({ mode, page, window: null, scale: NotebookSurface.Scale.PAGE, unseen: [], seq: 0, startMillis: -1 })
      const DIARY_IDS = ['p1', 'p2', 'p3', 'p4']
      beforeEach(() => {
        vi.useFakeTimers({ toFake: ['Date'] })
        vi.setSystemTime(new Date(2026, 10, 21, 15, 0))
      })

      it.each([
        ["a diary, at the last of today's pages", DIARY_IDS, ['2026-11-20', '2026-11-21', '2026-11-21', '2026-11-22'], {}, 'p3'],
        ['a diary with no page of today, at its last page', DIARY_IDS, ['2026-11-18', '2026-11-19', '2026-11-20', ''], {}, 'p4'],
        ['a diary, at a page revealed', DIARY_IDS, ['2026-11-20', '2026-11-21', '2026-11-21', '2026-11-22'], { reveal: 'p1' }, 'p1'],
        ['a diary, at the page of the view restored', DIARY_IDS, ['2026-11-20', '2026-11-21', '2026-11-21', '2026-11-22'], { page: 'p4' }, 'p4'],
        ['an ordinary notebook, at its first page', ['p1', 'p2', 'p3'], undefined, {}, 'p1'],
      ])('opens %s', async (_name, ids, days, ask, want) => {
        const { lens } = await presented({ ids, days, viewState: handed(ask.page ?? null), reveal: ask.reveal })
        expect([lens.mode, /** @type {any} */ (lens.surface).shownPage]).toEqual([mode, want])
      })
    })

    it("keeps the page shown, the sheet's scale and the pages marked unseen", async () => {
      const shown = await presented({ ids: ['p1', 'p2', 'p3'] })
      shown.surface.turn(1)
      shown.surface.setScale(150)
      shown.provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p3', seq: 11, stroke: pen('s3') })
      await settle()
      const { surface, bar, provider } = await remount(shown)
      expect([surface.shownPage, surface.scale, [...surface.unseenPages]]).toEqual(['p2', 150, ['p3']])
      expect([unseenPage(bar, 3), chosenPage(bar), faceOf(bar, 'tb-scale')]).toEqual([true, 'p2', '150%'])
      expect(provider.loads).toBe(3)
    })

    it("keeps a whiteboard's window", async () => {
      const shown = await whiteboard()
      key(shown.root, 'ArrowDown')
      key(shown.root, '+', { shiftKey: true })
      frames.run()
      const before = shownWindow(shown.root)
      const { root } = await remount(shown)
      expectWindow(shownWindow(root), before)
    })

    it('marks the pages that took ink while it was away, and clears a mark only when its page is shown', async () => {
      const shown = await presented({ ids: ['p1', 'p2', 'p3'], strokes: [at('old', 100)] })
      shown.surface.turn(1)
      await settle()
      for (const id of ['p2', 'p3']) shown.provider.answers.set(id, { page: exportPage([at('old', 100)]), seq: 12 })
      shown.provider.answers.set('p1', { page: exportPage([at('old', 100), at('new', 500)]), seq: 12 })
      const { surface, bar } = await remount(shown)
      await settle()
      expect([surface.shownPage, [...surface.unseenPages]]).toEqual(['p2', ['p1']])
      expect(unseenPage(bar, 1)).toBe(true)
      surface.turn(1)
      await settle()
      expect([...surface.unseenPages]).toEqual(['p1'])
      choose(bar, 'tb-page-select', 'p1')
      await settle()
      expect([surface.shownPage, [...surface.unseenPages]]).toEqual(['p1', []])
    })

    it('asks for no other page when nothing was written while it was away', async () => {
      const shown = await presented({ ids: ['p1', 'p2', 'p3'] })
      const before = shown.provider.loads
      const { provider } = await remount(shown)
      await settle()
      expect(provider.loads - before).toBe(1)
    })
  })

  /** Fourteen pages, `p1`…`p14`. */
  const FOURTEEN = Array.from({ length: 14 }, (_, i) => `p${i + 1}`)

  it.each([
    ['page', null],
    ['transcript', ['Enter', { ctrlKey: true }]],
  ])('in the %s, lists every page in the drop-down, shows the one chosen, and turns with ‹ ›', async (_mode, flip) => {
    const shown = await presented({ ids: FOURTEEN })
    if (flip) { key(shown.root, .../** @type {[string, any]} */ (flip)); await settle() }
    const { bar } = shown
    expect([position(bar), optionsOf(bar, 'tb-page-select')]).toEqual(['1 / 14', FOURTEEN.map((_, i) => `Page ${i + 1}`)])
    choose(bar, 'tb-page-select', 'p9')
    await settle()
    expect([/** @type {any} */ (shown.lens.surface).shownPage, position(bar), chosenPage(bar)]).toEqual(['p9', '9 / 14', 'p9'])
    tap(bar, 'tb-page-next')
    await settle()
    tap(bar, 'tb-page-next')
    await settle()
    tap(bar, 'tb-page-prev')
    await settle()
    expect(position(bar)).toBe('10 / 14')
  })

  it.each([
    ['no page named', {}, ['Page 1', 'Page 2', 'Page 3'], '1 / 3', 'Page 1 of 3'],
    ['a page named, the others numbered', { 1: 'Kitchen' }, ['Page 1', 'Kitchen', 'Page 3'], '1 / 3', 'Page 1 of 3'],
    ['a blank name, numbered', { 0: '  ' }, ['Page 1', 'Page 2', 'Page 3'], '1 / 3', 'Page 1 of 3'],
    ['the page shown named, one of a run', { 0: 'Kitchen', 1: 'Kitchen' }, ['Kitchen · 1 / 2', 'Kitchen · 2 / 2', 'Page 3'], 'Kitchen · 1 / 2', 'Kitchen · 1 / 2'],
  ])('calls each page by its name, else its place, in the list, on its face, in the readout and as the place: %s', async (_name, names, labels, face, place) => {
    const { provider, bar, lens } = await presented({ ids: ['p1', 'p2', 'p3'] })
    const attrs = noteAttrs(['p1', 'p2', 'p3'])
    attrs.note.pages = attrs.note.pages.map((p, i) => (Object.hasOwn(names, i) ? { ...p, name: /** @type {any} */ (names)[i] } : p))
    provider.setAttrs(attrs)
    await settle()
    expect([optionsOf(bar, 'tb-page-select'), position(bar)]).toEqual([labels, face])
    expect([lens.stats().readout?.[0].text, lens.getSelectionContext().target.label]).toEqual([place, place])
  })

  it('marks each page with unseen ink in the list, and counts them beside it, the count showing each in turn', async () => {
    const { provider, bar, surface } = await presented({ ids: FOURTEEN })
    expect(item(bar, 'tb-page-unseen')).toBeNull()
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p9', seq: 11, stroke: pen('s2') })
    provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p5', seq: 12, stroke: pen('s3') })
    const unseen = () => item(bar, 'tb-page-unseen')
    expect([unseen()?.textContent, optionsOf(bar, 'tb-page-select').filter((t) => t.startsWith('● '))]).toEqual(['2 unseen', ['● Page 5', '● Page 9']])
    unseen()?.click()
    await settle()
    expect([surface.shownPage, unseen()?.textContent, unseenPage(bar, 5)]).toEqual(['p5', '1 unseen', false])
    unseen()?.click()
    await settle()
    expect([surface.shownPage, unseen()]).toEqual(['p9', null])
  })

  it('shows a notice in the toolbar for a template it cannot draw', async () => {
    const { bar } = await presented({ template: { id: 'hexagons', params: {} } })
    expect(item(bar, 'tb-ink-notice')?.textContent).toMatch(/unknown template/i)
  })

  /** @param {HTMLElement} root */
  const scaleOf = (root) => /** @type {HTMLElement} */ (root.querySelector('.ink-page__surround')).dataset.scale

  it('opens a note it has no view of at Fit page, the whole page in the surround, and offers every level and fit', async () => {
    const { root, bar, surface } = await presented()
    expect([surface.scale, scaleOf(root), svgOf(root).style.width, faceOf(bar, 'tb-scale')]).toEqual([NotebookSurface.Scale.PAGE, 'page', '100%', 'Fit page'])
    expect(optionsOf(bar, 'tb-scale')).toEqual(['25%', '50%', '75%', '100%', '150%', '200%', 'Fit width', 'Fit page'])
  })

  it.each([
    ['25%', '25', 25, `${GRID / 4}px`],
    ['100%', '100', 100, `${GRID}px`],
    ['200%', '200', 200, `${GRID * 2}px`],
    ['Fit width', 'fit', 'fit', '100%'],
    ['Fit page', 'page', 'page', '100%'],
  ])('sizes the sheet %s from the drop-down, and keeps it across a tab switch', async (label, value, scale, width) => {
    const shown = await presented()
    if (value === 'page') choose(shown.bar, 'tb-scale', '50')
    choose(shown.bar, 'tb-scale', value)
    expect([scaleOf(shown.root), svgOf(shown.root).style.width, shown.surface.scale, faceOf(shown.bar, 'tb-scale')]).toEqual([String(scale), width, scale, label])
    const viewState = shown.lens.viewState
    shown.lens.destroy()
    const lens = new DigitalNoteLens(UUID, { provider: shown.provider, inkPages: shown.inkPages, viewState })
    shown.toolbar.show(lens)
    await lens.presentMode('page', shown.root)
    await settle()
    expect([scaleOf(shown.root), /** @type {NotebookSurface} */ (lens.surface).scale, faceOf(shown.bar, 'tb-scale')]).toEqual([String(scale), scale, label])
  })

  describe('Ctrl and the wheel, and a pinch, on a fixed page', () => {
    /**
     * Lays the sheet out as a browser would at its scale: a fit at `fitWidth`
     * CSS pixels across, a level at its own width, the surround's scroll moving it.
     * @param {HTMLElement} root @param {number} fitWidth
     */
    const layOutScaled = (root, fitWidth) => {
      const svg = svgOf(root)
      const surround = /** @type {HTMLElement} */ (root.querySelector('.ink-page__surround'))
      /** @type {{left: number, top: number}} */ const scroll = { left: 0, top: 0 }
      Object.defineProperty(surround, 'scrollLeft', { get: () => scroll.left, set: (v) => { scroll.left = Math.max(0, v) }, configurable: true })
      Object.defineProperty(surround, 'scrollTop', { get: () => scroll.top, set: (v) => { scroll.top = Math.max(0, v) }, configurable: true })
      svg.getBoundingClientRect = () => {
        const width = svg.style.width.endsWith('px') ? parseFloat(svg.style.width) : fitWidth
        const box = { left: 100 - scroll.left, top: 50 - scroll.top, width, height: width / ASPECT }
        return /** @type {DOMRect} */ ({ ...box, right: box.left + box.width, bottom: box.top + box.height, x: box.left, y: box.top })
      }
      return scroll
    }

    it.each([
      ['Fit page, shown at 43%, in', 'page', 600, -1, 50],
      ['Fit page, shown at 43%, out', 'page', 600, 1, 25],
      ['Fit width, shown at 71%, in', 'fit', 1000, -1, 75],
      ['Fit width, shown at 71%, out', 'fit', 1000, 1, 50],
      ['Fit page, shown at 20%, out: nothing smaller', 'page', 281, 1, 'page'],
      ['Fit width, shown at 250%, in: nothing larger', 'fit', 3510, -1, 'fit'],
      ['100%, in', 100, 0, -1, 150],
      ['100%, out', 100, 0, 1, 75],
      ['200%, in: the largest', 200, 0, -1, 200],
      ['25%, out: the smallest', 25, 0, 1, 25],
    ])('steps from %s', async (_name, from, fitWidth, sign, to) => {
      const { root, bar, surface } = await presented()
      surface.setScale(from)
      layOutScaled(root, fitWidth)
      expect(wheel(root, { deltaY: 100 * sign, ctrlKey: true, clientX: 300, clientY: 300 }).defaultPrevented).toBe(true)
      expect([surface.scale, faceOf(bar, 'tb-scale')]).toEqual([to, NotebookSurface.SCALES.find((c) => c.scale === to)?.label])
    })

    it('steps one level for every 40 pixels of travel, a level per event at most, Cmd as Ctrl', async () => {
      const { root, surface } = await presented()
      surface.setScale(100)
      layOutScaled(root, 0)
      for (let i = 0; i < 3; i++) wheel(root, { deltaY: -12, metaKey: true })
      expect(surface.scale).toBe(100)
      wheel(root, { deltaY: -12, metaKey: true })
      expect(surface.scale).toBe(150)
      wheel(root, { deltaY: 30, metaKey: true })
      expect(surface.scale).toBe(150)
      wheel(root, { deltaY: -600, ctrlKey: true })
      expect(surface.scale).toBe(200)
    })

    it('keeps the point under the pointer where it is, as far as the scroll allows', async () => {
      const { root, surface } = await presented()
      surface.setScale(100)
      const scroll = layOutScaled(root, 0)
      wheel(root, { deltaY: -100, ctrlKey: true, clientX: 800, clientY: 650 })
      expect(surface.scale).toBe(150)
      const r = svgOf(root).getBoundingClientRect()
      expect([(800 - r.left) / r.width, (650 - r.top) / r.height]).toEqual([700 / GRID, 600 / (GRID / ASPECT)].map((v) => expect.closeTo(v, 6)))
      expect([scroll.left, scroll.top]).toEqual([350, 300].map((v) => expect.closeTo(v, 6)))
      surface.setScale(100)
      Object.assign(scroll, { left: 0, top: 0 })
      wheel(root, { deltaY: 100, ctrlKey: true, clientX: 800, clientY: 650 })
      expect([surface.scale, scroll.left, scroll.top]).toEqual([75, 0, 0])
    })

    it.each([
      ['spread', [1.1, 1.25, 1.6], 200],
      ['pinched', [0.9, 0.8, 0.6], 50],
    ])('a pinch %s steps a level each time it grows or shrinks by a fifth', async (_name, scales, to) => {
      const { root, surface } = await presented()
      surface.setScale(100)
      layOutScaled(root, 0)
      const surround = /** @type {HTMLElement} */ (root.querySelector('.ink-page__surround'))
      /** @param {string} type @param {number} scale */
      const gesture = (type, scale) => {
        const event = new Event(type, { bubbles: true, cancelable: true })
        Object.assign(event, { scale, clientX: 300, clientY: 300 })
        surround.dispatchEvent(event)
        return event
      }
      expect(gesture('gesturestart', 1).defaultPrevented).toBe(true)
      for (const scale of scales) gesture('gesturechange', scale)
      expect(surface.scale).toBe(to)
    })
  })

  it.each([
    ['PageDown', {}, 'p2', true],
    ['PageUp', {}, 'p1', true],
    ['PageDown', { shiftKey: true }, 'p1', false],
    ['ArrowRight', {}, 'p1', false],
  ])('%s %j turns to %s', async (key, mods, shows, claimed) => {
    const { root, surface } = await presented()
    const event = new KeyboardEvent('keydown', Object.assign({ key, bubbles: true, cancelable: true }, mods))
    const page = /** @type {HTMLElement} */ (root.querySelector('.ink-page'))
    page.dispatchEvent(event)
    await settle()
    expect([surface.shownPage, event.defaultPrevented]).toEqual([shows, claimed])
  })

  describe('Open on device', () => {
    /** @param {HTMLElement} bar */
    const action = (bar) => /** @type {HTMLButtonElement} */ (item(bar, 'tb-open-on-tablet'))
    /** @param {HTMLElement} bar @returns {string} what the toolbar says; '' when it says nothing */
    const status = (bar) => String(item(bar, 'tb-ink-status')?.textContent ?? '')

    it.each([
      ['what came of it, in the host\'s words', { outcome: OpenOutcome.OpenRefused, reason: 'busy', message: 'The tablet refused: busy' }, 'The tablet refused: busy'],
      ['nothing could be asked', new Error('no note'), 'Could not ask the tablet'],
    ])('says %s in the toolbar, briefly', async (_, opening, words) => {
      const { provider, bar } = await presented()
      provider.opening = opening
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      vi.useFakeTimers()
      action(bar).click()
      expect(status(bar)).toBe('Opening on Note Air 2…')
      await vi.advanceTimersByTimeAsync(0)
      expect([status(bar), action(bar).disabled]).toEqual([words, false])
      expect(provider.calls.filter((c) => c.startsWith('openOnTablet'))).toHaveLength(1)
      await vi.advanceTimersByTimeAsync(ActionStatus.SHOWN_MS)
      expect(item(bar, 'tb-ink-status')).toBeNull()
    })

    it('is one ask while one is under way, disabled meanwhile', async () => {
      const { provider, bar, lens } = await presented()
      /** @type {(v: any) => void} */ let answer = () => {}
      provider.opening = new Promise((resolve) => { answer = resolve })
      action(bar).click()
      const again = lens.openOnTablet()
      expect([action(bar).disabled, provider.calls.filter((c) => c.startsWith('openOnTablet')).length]).toEqual([true, 1])
      answer({ outcome: OpenOutcome.OpenOpened, reason: '', message: 'Opened on Note Air 2' })
      await again
      expect([action(bar).disabled, status(bar)]).toEqual([false, 'Opened on Note Air 2'])
    })

    it.each([
      ['the first page', [], 'p1'],
      ['the second page, turned to', [['PageDown']], 'p2'],
      ['the page shown in transcript', [['PageDown'], ['Enter', { ctrlKey: true }]], 'p2'],
    ])('asks for the page the reader is on: %s', async (_name, keys, page) => {
      const { provider, root, bar } = await presented()
      for (const [k, mods] of /** @type {Array<[string, any?]>} */ (keys)) {
        key(root, k, mods)
        await settle()
      }
      action(bar).click()
      await settle()
      expect(provider.calls.filter((c) => c.startsWith('openOnTablet'))).toEqual([`openOnTablet ${page}`])
    })

    it('is offered only for a note that came from a tablet', async () => {
      const { provider, bar } = await presented()
      expect(action(bar)).not.toBeNull()
      const { note_source_id: _, ...attrs } = noteAttrs(['p1', 'p2'])
      provider.setAttrs(attrs)
      await settle()
      expect(action(bar)).toBeNull()
    })
  })

  describe('its actions, in the toolbar and the context menu', () => {
    // The Mermaid in a transcript is drawn by a stand-in: the real one is a script the page loads.
    beforeEach(() => {
      vi.stubGlobal('mermaid', { initialize() {}, render: () => Promise.resolve({ svg: '<svg xmlns="http://www.w3.org/2000/svg"/>' }) })
    })

    /** The ids of the action buttons in the toolbar, in order. @param {HTMLElement} bar */
    const actionIds = (bar) => toolbarIds(bar).filter((id) => ['tb-open-on-tablet', 'tb-copy-page', 'tb-transcribe-page', 'tb-transcribe', 'tb-new-document', 'tb-open-live', 'tb-refresh-description'].includes(id))
    /** Chooses the entry of the context menu that says `label`. @param {{lens: DigitalNoteLens, root: HTMLElement}} shown @param {string} label */
    const fromMenu = (shown, label) => {
      const page = /** @type {Element} */ (shown.root.querySelector('.ink-page, .ink-transcript'))
      rightClick(shown.lens, page).intents[0].items.find((/** @type {any} */ i) => i.label === label).action()
    }
    /** @param {{lens: DigitalNoteLens, root: HTMLElement}} shown @returns {string[]} the context menu's entries */
    const menuNow = (shown) => menuOf(rightClick(shown.lens, /** @type {Element} */ (shown.root.querySelector('.ink-page, .ink-transcript'))).intents[0])

    const { note_source_id: _source, ...NOT_FROM_A_TABLET } = noteAttrs(['p1', 'p2'])
    const FAILED = Object.freeze({ status: 'ERROR', error: 'The model timed out.' })

    it.each([
      ['the page', {}, null, null,
        ['Open on device', 'Copy page', 'Transcribe this page', 'Refresh name and summary', '—', 'Transcript']],
      ['the page, while it is written on the tablet', {}, null, { change: InkChange.InkLivePage, live: true, pageId: 'p1', view: 'live-view' },
        ['Open on device', 'Copy page', 'Transcribe this page', 'Go to Live', 'Refresh name and summary', '—', 'Transcript']],
      ['the page of a note not from a tablet', { attrs: NOT_FROM_A_TABLET }, null, null,
        ['Copy page', 'Transcribe this page', 'Refresh name and summary', '—', 'Transcript']],
      ['a page with no transcript', { transcript: true }, null, null,
        ['Open on device', 'Transcribe this page', 'Refresh name and summary', '—', 'Page']],
      ['a transcript', { transcript: true }, transcribed(), null,
        ['Open on device', 'New document', 'Refresh name and summary', '—', 'Page']],
      ['a stale transcript', { transcript: true }, transcribed('PENDING'), null,
        ['Open on device', 'Transcribe again', 'Refresh name and summary', '—', 'Page']],
      ['a failed transcript', { transcript: true }, FAILED, null,
        ['Open on device', 'Try again', 'Refresh name and summary', '—', 'Page']],
      ['a transcript under way', { transcript: true }, { status: 'DISPATCHED' }, null,
        ['Open on device', 'Refresh name and summary', '—', 'Page']],
    ])('offers, on %s, the actions in the menu, and those not menu-only in the toolbar, from one list', async (_name, opts, page, event, menu) => {
      const shown = await presented()
      if (opts.attrs) { shown.provider.setAttrs(opts.attrs); await settle() }
      if (page) shown.provider.setPage('p1', page)
      if (opts.transcript) { key(shown.root, 'Enter', { ctrlKey: true }); await settle() }
      if (event) shown.provider.emit(event)
      const { intents, event: click, escaped } = rightClick(shown.lens, /** @type {Element} */ (shown.root.querySelector('.ink-page')))
      expect([click.defaultPrevented, escaped, intents.length]).toEqual([true, false, 1])
      expect(menuOf(intents[0])).toEqual(menu)
      const offered = shown.lens.actions.offered(shown.lens.mode)
      expect(actionIds(shown.bar)).toEqual(offered.filter((a) => !a.menuOnly).map((a) => 'tb-' + a.id))
      expect(offered.filter((a) => a.menuOnly).map((a) => a.id)).toEqual(['transcribe-page', 'refresh-description'].filter((id) => offered.some((a) => a.id === id)))
      expect(intents[0].items.slice(0, offered.length).map((/** @type {any} */ i) => i.label))
        .toEqual(offered.map((a) => (typeof a.label === 'function' ? a.label() : a.label)))
    })

    it('draws an action that cannot run now disabled in both, and runs one chosen from the menu', async () => {
      const { provider, lens, root, bar } = await presented()
      /** @type {(v: any) => void} */ let answer = () => {}
      provider.opening = new Promise((resolve) => { answer = resolve })
      provider.described = new Promise(() => {})
      const page = /** @type {Element} */ (root.querySelector('.ink-page'))
      const items = () => rightClick(lens, page).intents[0].items
      items().find((/** @type {any} */ i) => i.label === 'Open on device').action()
      items().find((/** @type {any} */ i) => i.label === 'Refresh name and summary').action()
      expect(menuOf({ items: items() })).toEqual(['[Open on device]', 'Copy page', 'Transcribe this page', '[Refresh name and summary]', '—', 'Transcript'])
      expect([item(bar, 'tb-open-on-tablet')?.disabled, item(bar, 'tb-copy-page')?.disabled]).toEqual([true, false])
      expect(provider.calls.filter((c) => c.startsWith('openOnTablet') || c === 'refreshDescription')).toEqual(['openOnTablet p1', 'refreshDescription'])
      answer({ outcome: OpenOutcome.OpenOpened, reason: '', message: 'Opened on Note Air 2' })
      await settle()
      expect(menuOf({ items: items() })[0]).toBe('Open on device')
      const copied = copiedImages()
      items().find((/** @type {any} */ i) => i.label === 'Copy page').action()
      await settle()
      expect([copied.length, item(bar, 'tb-ink-status')?.textContent]).toEqual([1, 'Copied'])
      items().find((/** @type {any} */ i) => i.label === 'Transcript').action()
      await settle()
      expect(lens.mode).toBe(NotebookSurface.Mode.TRANSCRIPT)
    })

    it.each([
      ['the transcript', '.ink-transcript'],
      ['a block of the transcript', '.ink-transcript__blocks > [data-kind="diagram"]'],
    ])('raises the same menu from a right-click on %s', async (_name, selector) => {
      const shown = await presented()
      shown.provider.setPage('p1', transcribed())
      key(shown.root, 'Enter', { ctrlKey: true })
      await settle()
      const { event, intents, escaped } = rightClick(shown.lens, /** @type {Element} */ (shown.root.querySelector(selector)), 410, 220)
      expect([event.defaultPrevented, escaped, intents[0].x, intents[0].y, menuOf(intents[0])])
        .toEqual([true, false, 410, 220, ['Open on device', 'New document', 'Refresh name and summary', '—', 'Page']])
    })

    it("places the menu the menu key raises at the surface's corner", async () => {
      const { lens, root } = await presented()
      const page = /** @type {HTMLElement} */ (root.querySelector('.ink-page'))
      page.getBoundingClientRect = () => /** @type {DOMRect} */ ({ left: 40, top: 90, width: 500, height: 400, right: 540, bottom: 490 })
      const { intents } = rightClick(lens, page, 0, 0)
      expect([intents[0].x, intents[0].y]).toEqual([56, 106])
    })

    it.each([
      ['untranscribed, it is transcribed', null, ['p1']],
      ['transcribed, it is shown as it is', transcribed(), []],
      ['being transcribed, it is left to finish', { status: 'DISPATCHED' }, []],
    ])('Transcribe this page, on the page, shows its transcript; %s', async (_name, page, retries) => {
      const shown = await presented()
      if (page) shown.provider.setPage('p1', page)
      fromMenu(shown, 'Transcribe this page')
      await settle()
      expect([shown.lens.mode, document.activeElement === shown.root.querySelector('.ink-page')]).toEqual([NotebookSurface.Mode.TRANSCRIPT, true])
      expect(transcribing(shown)).toEqual(retries)
    })

    it('Transcribe again in the transcript transcribes the page, from the menu as from the toolbar', async () => {
      const shown = await presented()
      shown.provider.setPage('p1', transcribed('PENDING'))
      key(shown.root, 'Enter', { ctrlKey: true })
      await settle()
      expect([menuNow(shown), item(shown.bar, 'tb-transcribe')?.textContent]).toEqual([expect.arrayContaining(['Transcribe again']), 'Transcribe again'])
      fromMenu(shown, 'Transcribe again')
      tap(shown.bar, 'tb-transcribe')
      await settle()
      expect(transcribing(shown)).toEqual(['p1', 'p1'])
    })

    it('offers no Refresh name and summary without the describe ability', async () => {
      const shown = await presented({ abilities: { transcribe: true } })
      expect(menuNow(shown)).not.toContain('Refresh name and summary')
    })

    describe('without the transcribe ability', () => {
      it('offers no Transcribe, in the menu or on the page, and asks for none', async () => {
        const shown = await presented({ abilities: { describe: true }, transcribed: { p1: transcribed('PENDING'), p2: {} } })
        expect(menuNow(shown)).not.toContain('Transcribe this page')
        key(shown.root, 'Enter', { ctrlKey: true })
        await settle()
        expect(shown.lens.mode).toBe(NotebookSurface.Mode.TRANSCRIPT)
        expect(menuNow(shown)).not.toContain('Transcribe again')
        expect([item(shown.bar, 'tb-transcribe'), shown.root.querySelector('[data-ink-action]')]).toEqual([null, null])
        await shown.lens.transcribeThisPage()
        key(shown.root, 'PageDown')
        await settle()
        expect(String(shown.root.querySelector('.ink-transcript__notice')?.textContent)).toBe(InkPageRenderer.Words.NONE)
        expect(transcribing(shown)).toEqual([])
      })

      it.each([
        ['offers the transcript when a page has one', { p1: {}, p2: transcribed() }, 'Transcript'],
        ['offers no transcript when no page has one', { p1: {}, p2: {} }, undefined],
      ])('%s', async (_name, pages, face) => {
        const shown = await presented({ abilities: { describe: true }, transcribed: pages })
        expect(item(shown.bar, 'tb-view-transcript')?.textContent).toBe(face)
        key(shown.root, 'Enter', { ctrlKey: true })
        await settle()
        expect(shown.lens.mode).toBe(face ? NotebookSurface.Mode.TRANSCRIPT : NotebookSurface.Mode.PAGE)
      })
    })

    it.each([
      ['asked', undefined, DigitalNoteLens.RefreshWords.ASKED],
      ['refused with a reason', new Error('No AI is configured.'), 'No AI is configured.'],
      ['refused in words', 'This note has no ink yet.', 'This note has no ink yet.'],
      ['refused with nothing to say', new Error(''), DigitalNoteLens.RefreshWords.FAILED],
    ])('Refresh name and summary asks the provider once, and says when it is %s', async (_name, described, words) => {
      const shown = await presented()
      const { provider, bar } = shown
      provider.described = described
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      vi.useFakeTimers()
      fromMenu(shown, 'Refresh name and summary')
      expect([item(bar, 'tb-ink-status')?.textContent, menuNow(shown)]).toEqual([DigitalNoteLens.RefreshWords.ASKING, expect.arrayContaining(['[Refresh name and summary]'])])
      await vi.advanceTimersByTimeAsync(0)
      expect([item(bar, 'tb-ink-status')?.textContent, menuNow(shown)]).toEqual([words, expect.arrayContaining(['Refresh name and summary'])])
      expect(provider.calls.filter((c) => c === 'refreshDescription')).toHaveLength(1)
      await vi.advanceTimersByTimeAsync(ActionStatus.SHOWN_MS)
      expect(item(bar, 'tb-ink-status')).toBeNull()
    })

    it('keeps what came of an action in the toolbar across a mode switch', async () => {
      const { provider, root, bar } = await presented()
      provider.opening = { outcome: OpenOutcome.OpenNoTablet, reason: '', message: 'No tablet connected' }
      tap(bar, 'tb-open-on-tablet')
      await settle()
      key(root, 'Enter', { ctrlKey: true })
      await settle()
      expect(item(bar, 'tb-ink-status')?.textContent).toBe('No tablet connected')
    })
  })

  describe('Copy page', () => {
    /** @param {HTMLElement} bar */
    const status = (bar) => item(bar, 'tb-ink-status')?.textContent
    /** @param {string} svg @returns {Element} the SVG document's root, as HTML parses inline SVG */
    const parsed = (svg) => {
      const template = document.createElement('template')
      template.innerHTML = svg
      return /** @type {Element} */ (template.content.firstElementChild)
    }

    it('copies the page drawn as a self-contained SVG, the whole sheet 1404 across, pencil tone and all, without the pen', async () => {
      const { provider, root, bar } = await presented({ strokes: [pen('s1'), pencil('t1')] })
      const copied = copiedImages()
      provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'p1', view: 'live-view' })
      provider.emit({ change: InkChange.InkLive, records: [begin(7), ...points(7, 0, 12)] })
      frames.run()
      expect(layer(root, 'live').children.length).toBe(1)
      tap(bar, 'tb-copy-page')
      await settle()
      expect(copied).toHaveLength(1)
      const { svg, width, height } = copied[0]
      expect([width, height]).toEqual([GRID, Math.round(GRID / ASPECT)])
      expect(svg.startsWith('<svg xmlns="http://www.w3.org/2000/svg"')).toBe(true)
      const doc = parsed(svg)
      expect([doc.getAttribute('width'), doc.getAttribute('height'), doc.getAttribute('viewBox')])
        .toEqual([String(GRID), String(Math.round(GRID / ASPECT)), `0 0 ${GRID} ${Math.round(GRID / ASPECT)}`])
      expect(doc.hasAttribute('style')).toBe(false)
      expect(doc.querySelectorAll('defs pattern').length).toBe(INK_RULES.tone.keep.length)
      expect(doc.querySelector('g[data-ink="ruling"]')?.children.length).toBeGreaterThan(0)
      expect(doc.querySelectorAll('[data-stroke="s1"]')).toHaveLength(1)
      expect(bandData(doc)).toEqual(renderer.renderStroke(/** @type {any} */ (pencil('t1'))).bands)
      expect(doc.querySelector('g[data-ink="b3"]')?.getAttribute('fill')).toBe('url(#ink-b3)')
      expect(doc.querySelector('g[data-ink="live"]')?.children.length).toBe(0)
      expect(svg).not.toMatch(/<image|<style|<foreignObject|href=|@import|font-family|class=/)
      expect(layer(root, 'live').children.length).toBe(1)
      expect(status(bar)).toBe('Copied')
    })

    it("copies a whiteboard's window as it is shown, 1404 across", async () => {
      const { bar, surface } = await whiteboard()
      const copied = copiedImages()
      surface.zoomBy(2)
      tap(bar, 'tb-copy-page')
      await settle()
      const w = /** @type {any} */ (surface.window)
      const doc = parsed(copied[0].svg)
      expect(doc.getAttribute('viewBox')).toBe(viewBoxOf(w))
      expect([copied[0].width, copied[0].height]).toEqual([GRID, Math.round(GRID * (w.y1 - w.y0) / (w.x1 - w.x0))])
    })

    it('says when there is nothing to copy, and when the clipboard does not take it', async () => {
      const { provider, bar } = await presented({ ids: [] })
      copiedImages()
      tap(bar, 'tb-copy-page')
      await settle()
      expect(status(bar)).toBe(NotebookSurface.CopyWords.NOTHING)
      provider.answers.set('p1', { page: exportPage([pen('s1')]), seq: 10 })
      provider.setAttrs(noteAttrs(['p1']))
      await settle()
      vi.spyOn(ImageClipboard.prototype, 'copySvg').mockRejectedValue(new Error('denied'))
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      tap(bar, 'tb-copy-page')
      await settle()
      expect(status(bar)).toBe(NotebookSurface.CopyWords.FAILED)
    })
  })

  it.each([
    ['a fixed page', () => presented()],
    ['a whiteboard, its window as it is shown', () => whiteboard()],
  ])('expands %s from the toolbar into the lightbox, a copy of its drawing, and writes nothing to the note', async (_name, open) => {
    const { root, bar } = await open()
    const svg = svgOf(root)
    try {
      tap(bar, 'tb-expand')
      const shown = /** @type {SVGSVGElement} */ (document.querySelector('.media-lightbox__content svg'))
      expect([strokeEls(shown, 'a').length + strokeEls(shown, 's1').length > 0, shown === svg, svgOf(root)]).toEqual([true, false, svg])
      expect(shown.getAttribute('viewBox')).toBe(svg.getAttribute('viewBox'))
      expect(/** @type {HTMLButtonElement} */ (item(bar, 'tb-expand')).title).toBe(InkPageRenderer.Words.EXPAND)
    } finally {
      closeLightbox()
    }
  })

  it('writes no view into the note for a gesture, a button or a mode switch, and sets no timer to: the lens carries the view', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const { root, bar, lens, lensHost } = await whiteboard()
    const written = lensHost.editor.ApplyOp
    const timers = vi.getTimerCount()
    wheel(root, { deltaY: -120, ctrlKey: true, clientX: 300, clientY: 300 })
    drag(root, [[400, 400], [300, 350]])
    tap(bar, 'tb-zoom-in')
    tap(bar, 'tb-zoom-fit')
    expect(vi.getTimerCount()).toBe(timers)
    await lens.setMode(NotebookSurface.Mode.TRANSCRIPT)
    vi.runAllTimers()
    expect(written).not.toHaveBeenCalled()
  })

  it('is read-only by construction', async () => {
    const { lens } = await presented()
    expect(lens.getCapabilities()).toEqual({ markdown: false, mentions: false, commands: false, blocks: false, ask: false })
    expect(await lens.setMode('markdown')).toBe(false)
    expect(await lens.setPresenting(true)).toBe(false)
    await lens.flushSave()
    expect(() => new DigitalNoteLens(UUID, { provider: { getOrder: () => [], subscribe: () => {} } })).toThrow('InkContainerProvider')
  })

  it('destroy stops hearing the feed and the block, and cancels its frame and timers', async () => {
    const { provider, lens, root } = await presented()
    vi.useFakeTimers()
    provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'p1', view: 'live-view' })
    provider.emit({ change: InkChange.InkLive, records: [begin(7), ...points(7, 0, 12), mark('end', 7)] })
    expect(frames.queued.size).toBe(1)
    lens.destroy()
    expect([provider.feedListeners.size, provider.modelListeners.size, frames.queued.size, vi.getTimerCount()]).toEqual([0, 0, 0, 0])
    expect(root.childElementCount).toBe(0)
  })

  describe('the transcript', () => {
    /** @param {HTMLElement} root @returns {string} */
    const notice = (root) => {
      const el = /** @type {HTMLElement} */ (root.querySelector('.ink-transcript__notice'))
      return el.hidden ? '' : String(el.textContent)
    }
    /** @param {HTMLElement} bar the toolbar @param {string} action @returns {string} what the action's button says; '' with none */
    const button = (bar, action) => String(item(bar, `tb-${action}`)?.textContent ?? '')
    /** @param {HTMLElement} root @returns {string[]} the kinds of the blocks drawn */
    const drawn = (root) => [...root.querySelectorAll('.ink-transcript__blocks > [data-kind]')].map((el) => String(el.getAttribute('data-kind')))
    /** @param {HTMLElement} root @returns {string} */
    const working = (root) => String(root.querySelector('.ink-transcript__bar .action-status')?.textContent || '')
    /** @param {HTMLElement} bar */
    const V = { PAGE: InkPageRenderer.SHOW.INK, BESIDE: InkPageRenderer.SHOW.BESIDE, TRANSCRIPT: InkPageRenderer.SHOW.TRANSCRIPT }
    /** A view's button. @param {HTMLElement} bar @param {string} view */
    const viewButton = (bar, view) => /** @type {HTMLButtonElement} */ (item(bar, 'tb-view-' + view))
    /** The views whose buttons are enabled, and the one pressed. @param {HTMLElement} bar */
    const views = (bar) => {
      const all = [V.PAGE, V.BESIDE, V.TRANSCRIPT]
      return [all.filter((v) => !viewButton(bar, v).disabled).map((v) => viewButton(bar, v).textContent), all.filter((v) => viewButton(bar, v).classList.contains('active')).join()]
    }
    /** Presses a view's button. @param {HTMLElement} bar @param {string} view */
    const choose = (bar, view) => { viewButton(bar, view).click() }

    // The Mermaid in a transcript is drawn by a stand-in: the real one is a script the page loads.
    beforeEach(() => {
      vi.stubGlobal('mermaid', { initialize() {}, render: () => Promise.resolve({ svg: '<svg xmlns="http://www.w3.org/2000/svg"/>' }) })
    })

    /** A lens presented over pages p1 and p2 and switched to its transcript. @param {Parameters<typeof presented>[0]} [opts] */
    async function transcript_(opts) {
      const shown = await presented(opts)
      key(shown.root, 'Enter', { ctrlKey: true })
      await settle()
      return { ...shown, surface: /** @type {NotebookSurface} */ (shown.lens.surface) }
    }

    it('Mod+Enter and the toolbar\'s view buttons switch between the page and its transcript on the one surface, the keyboard and the toolbar going with them', async () => {
      const { lens, root, bar, surface } = await presented()
      const page = surface.pageRenderer
      const svg = svgOf(root)
      expect(views(bar)).toEqual([['Page', 'Transcript'], V.PAGE])
      /** @type {string[]} */ const modes = []
      lens.onEvent((e) => { if (e.type === 'mode-changed') modes.push(String(e.mode)) })
      expect(key(root, 'Enter', { metaKey: true }).defaultPrevented).toBe(true)
      await settle()
      expect([lens.mode, lens.surface]).toEqual([NotebookSurface.Mode.TRANSCRIPT, surface])
      expect(document.activeElement).toBe(root.querySelector('.ink-page'))
      expect(views(bar)).toEqual([['Page', 'Transcript'], V.TRANSCRIPT])
      expect(toolbarIds(bar)).toEqual(['tb-page-prev', 'tb-page-select', 'tb-page-next', 'tb-open-on-tablet', 'tb-transcribe', 'tb-view-ink', 'tb-view-beside', 'tb-view-transcript'])
      choose(bar, V.PAGE)
      await settle()
      expect([lens.mode, lens.surface, surface.pageRenderer, svgOf(root)]).toEqual([NotebookSurface.Mode.PAGE, surface, page, svg])
      expect(document.activeElement).toBe(root.querySelector('.ink-page'))
      expect(item(bar, 'tb-scale')).not.toBeNull()
      expect(modes).toEqual([NotebookSurface.Mode.TRANSCRIPT, NotebookSurface.Mode.PAGE])
      expect(key(root, 'Enter', { altKey: true, ctrlKey: true }).defaultPrevented).toBe(false)
    })

    const WIDE = InkPageRenderer.SIDE_BY_SIDE_PX
    const ALL = ['Page', 'Side by side', 'Transcript'], NARROW = ['Page', 'Transcript']
    it.each([
      ['the transcript, wide enough, beside the page, sized from the toolbar', NotebookSurface.Mode.TRANSCRIPT, WIDE, [true, true, true, ALL, V.BESIDE]],
      ['the transcript, too narrow, alone, side by side disabled', NotebookSurface.Mode.TRANSCRIPT, WIDE - 1, [false, true, false, NARROW, V.TRANSCRIPT]],
      ['the page, wide enough, alone', NotebookSurface.Mode.PAGE, WIDE, [true, false, true, ALL, V.PAGE]],
    ])('shows %s, and carries the mode to the next surface', async (_name, mode, width, want) => {
      const shown = await presented({ transcribed: { p1: transcribed() } })
      await shown.lens.setMode(mode)
      resizes.resize(/** @type {HTMLElement} */ (shown.root.querySelector('.ink-page-block__body')), width, 800)
      await settle()
      const visible = (/** @type {string} */ selector) => !(/** @type {HTMLElement} */ (shown.root.querySelector(selector))).hidden
      expect([visible('.ink-page-block__ink'), visible('.ink-transcript'), item(shown.bar, 'tb-scale') !== null, ...views(shown.bar)]).toEqual(want)
      expect([shown.surface.inkShown, /** @type {any} */ (shown.lens.viewState).mode]).toEqual([want[0], mode])
    })

    it('shows the view whose button is pressed, the transcript alone where there is room for both too, and holds that choice across a narrow window, the page and the next surface', async () => {
      const shown = await presented({ transcribed: { p1: transcribed() } })
      const body = /** @type {HTMLElement} */ (shown.root.querySelector('.ink-page-block__body'))
      const seen = () => [shown.lens.mode, shown.surface.inkShown, views(shown.bar)[1], /** @type {any} */ (shown.lens.viewState).inkBeside]
      const pick = async (/** @type {string} */ view) => { choose(shown.bar, view); await settle() }
      const width = async (/** @type {number} */ px) => { resizes.resize(body, px, 800); await settle() }
      await width(WIDE)
      await pick(V.BESIDE)
      expect(seen()).toEqual([NotebookSurface.Mode.TRANSCRIPT, true, V.BESIDE, true])
      await pick(V.TRANSCRIPT)
      expect(seen()).toEqual([NotebookSurface.Mode.TRANSCRIPT, false, V.TRANSCRIPT, false])
      await pick(V.PAGE)
      expect(seen()).toEqual([NotebookSurface.Mode.PAGE, true, V.PAGE, false])
      await pick(V.BESIDE)
      await width(WIDE - 1)
      expect(seen()).toEqual([NotebookSurface.Mode.TRANSCRIPT, false, V.TRANSCRIPT, true])
      await pick(V.PAGE)
      await pick(V.TRANSCRIPT)
      expect(seen()).toEqual([NotebookSurface.Mode.TRANSCRIPT, false, V.TRANSCRIPT, true])
      await width(WIDE)
      expect(seen()).toEqual([NotebookSurface.Mode.TRANSCRIPT, true, V.BESIDE, true])
    })

    it.each([
      ['with room for both, the page, side by side, the transcript and round again', WIDE, [V.BESIDE, V.TRANSCRIPT, V.PAGE, V.BESIDE]],
      ['too narrow for both, the page and the transcript', WIDE - 1, [V.TRANSCRIPT, V.PAGE, V.TRANSCRIPT]],
    ])('Mod+Enter steps through the views that can be shown: %s', async (_name, width, want) => {
      const shown = await presented({ transcribed: { p1: transcribed() } })
      resizes.resize(/** @type {HTMLElement} */ (shown.root.querySelector('.ink-page-block__body')), width, 800)
      await settle()
      const seen = []
      for (let i = 0; i < want.length; i++) {
        key(shown.root, 'Enter', { ctrlKey: true })
        await settle()
        seen.push(views(shown.bar)[1])
      }
      expect(seen).toEqual(want)
    })

    it.each([
      ['untranscribed', {}, InkPageRenderer.Words.INVITE, { transcribe: 'Transcribe this page', 'new-document': '' }, [], ''],
      ['being transcribed', { status: 'DISPATCHED' }, '', { transcribe: '', 'new-document': '' }, [], InkPageRenderer.Words.RUNNING],
      ['transcribed', transcribed(), '', { transcribe: '', 'new-document': 'New document' }, ['prose', 'diagram'], ''],
      ['transcribed before the page changed', transcribed('PENDING'), InkPageRenderer.Words.STALE,
        { transcribe: 'Transcribe again', 'new-document': '' }, ['prose', 'diagram'], ''],
      ['being transcribed again', transcribed('DISPATCHED'), '', { transcribe: '', 'new-document': '' }, ['prose', 'diagram'], InkPageRenderer.Words.RUNNING],
      ['failed', { status: 'ERROR', error: 'The model timed out.' }, 'The model timed out.', { transcribe: 'Try again', 'new-document': '' }, [], ''],
    ])('draws a page %s, its Transcribe and New document in the toolbar and not on the page', async (_name, page, said, buttons, kinds, work) => {
      const { root, bar } = await transcript_({ transcribed: { p1: page } })
      expect(notice(root)).toBe(said)
      expect({ transcribe: button(bar, 'transcribe'), 'new-document': button(bar, 'new-document') }).toEqual(buttons)
      expect(root.querySelector('[data-ink-action]')).toBeNull()
      expect(drawn(root)).toEqual(kinds)
      expect(working(root)).toBe(work)
    })

    it("draws the transcript of the page the reader is on, a page's own, and turns with the pager and the page keys", async () => {
      const shown = await transcript_({ transcribed: { p1: transcribed() } })
      expect([position(shown.bar), drawn(shown.root)]).toEqual(['1 / 2', ['prose', 'diagram']])
      key(shown.root, 'PageDown')
      await settle()
      expect([position(shown.bar), drawn(shown.root), notice(shown.root)]).toEqual(['2 / 2', [], InkPageRenderer.Words.INVITE])
      tap(shown.bar, 'tb-page-prev')
      await settle()
      expect(drawn(shown.root)).toEqual(['prose', 'diagram'])
    })

    it('transcribes the page when asked, and draws what the page then holds; a change of another page redraws nothing', async () => {
      const shown = await transcript_()
      const { provider, root, bar, surface } = shown
      tap(bar, 'tb-transcribe')
      expect(transcribing(shown)).toEqual(['p1'])
      provider.setPage('p1', { status: 'DISPATCHED' })
      expect([working(root), button(bar, 'transcribe')]).toEqual([InkPageRenderer.Words.RUNNING, ''])
      const page = /** @type {InkPageRenderer} */ (surface.pageRenderer)
      const update = vi.spyOn(page, 'update')
      provider.setPage('p2', transcribed())
      expect([update.mock.calls.length, drawn(root)]).toEqual([0, []])
      provider.setPage('p1', transcribed())
      expect([update.mock.calls.length, surface.pageRenderer, working(root), drawn(root), button(bar, 'new-document')])
        .toEqual([1, page, '', ['prose', 'diagram'], 'New document'])
    })

    it('says a page changed since it was transcribed when the host says so; ink elsewhere marks its page', async () => {
      const { provider, root, bar } = await transcript_({ transcribed: { p1: transcribed() } })
      provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p1', seq: 11, stroke: pen('s2') })
      provider.setPage('p1', { status: 'PENDING' })
      expect([notice(root), button(bar, 'transcribe'), drawn(root)]).toEqual([InkPageRenderer.Words.STALE, 'Transcribe again', ['prose', 'diagram']])
      expect(unseenPage(bar, 1)).toBe(false)
      provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p2', seq: 13, stroke: pen('s4') })
      expect(unseenPage(bar, 2)).toBe(true)
    })

    it('New document asks for a document from the transcript and has the host open it', async () => {
      const shown = await transcript_({ transcribed: { p1: transcribed() } })
      /** @type {any[]} */ const opened = []
      shown.lens.onEvent((e) => { if (e.type === SurfaceIntent.OPEN_CONTAINER) opened.push(e.uuid) })
      tap(shown.bar, 'tb-new-document')
      await settle()
      expect([shown.provider.calls.at(-1), opened]).toEqual(['newDocumentFromTranscript p1', ['doc-new']])
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      shown.provider.made = new Error('not transcribed')
      tap(shown.bar, 'tb-new-document')
      await settle()
      expect([opened, working(shown.root)]).toEqual([['doc-new'], InkPageRenderer.Words.NOT_MADE])
    })

    it("keeps the toolbar's New document disabled only while a document is being made", async () => {
      const { provider, root, bar } = await transcript_({ transcribed: { p1: transcribed() } })
      const disabled = () => /** @type {HTMLButtonElement} */ (item(bar, 'tb-new-document')).disabled
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      /** @type {(err: Error) => void} */ let fail = () => {}
      provider.newDocumentFromTranscript = () => new Promise((_, reject) => { fail = reject })
      tap(bar, 'tb-new-document')
      await settle()
      expect(disabled()).toBe(true)
      fail(new Error('not made'))
      await settle()
      await settle()
      expect(disabled()).toBe(false)
    })

    describe('find across the pages, and a page revealed at the text sought', () => {
      /** @param {string} id @param {string} content */
      const prose = (id, content) => ({ kind: 'prose', attrs: { id, content } })
      /** Pages p1, p3 and p4 transcribed, p3 holding two of the word and p4 a diagram scripted with it; p2 not. */
      const PAGES = Object.freeze({
        p1: transcribed('COMPLETE', { transcript: [prose('a1', 'the kitchen tiles')] }),
        p3: transcribed('COMPLETE', { transcript: [prose('c1', 'nothing here'), prose('c2', 'the kitchen sink'), prose('c3', 'kitchen again')] }),
        p4: transcribed('COMPLETE', { transcript: [
          { kind: 'diagram', attrs: { id: 'd1', diagramType: 'mermaid', mode: 'render', source: 'flowchart TD; A[Kitchen] --> B' } }, prose('d2', 'the kitchen door'),
        ] }),
      })
      const kitchen = () => [FakeHighlights.mark('kitchen', 0, 'prose')]
      const RESULT = Object.freeze({ count: 3, blocks: [{ blockId: 'a1', marks: kitchen() }, { blockId: 'c2', marks: kitchen() }, { blockId: 'c3', marks: kitchen() }] })
      /** @param {Parameters<typeof presented>[0]} [opts] */
      const notebook = (opts = {}) => presented({ ids: ['p1', 'p2', 'p3', 'p4'], transcribed: PAGES, ...opts })
      /** @returns {Element[]} each element scrolled to from now on, once however often it is brought back */
      const scrolls = () => {
        /** @type {Element[]} */ const scrolled = []
        vi.spyOn(VerticalScroll, 'into').mockImplementation((el) => { if (el && scrolled.at(-1) !== el) scrolled.push(el) })
        return scrolled
      }
      /** @param {any} shown @returns {[string, string|null]} */
      const where = (shown) => [shown.lens.mode, shown.surface.shownPage]

      it('counts every page from Page view without moving; the first step shows match 1 in its transcript, the next goes on, turning and wrapping', async () => {
        const fake = new FakeHighlights().install()
        const shown = await notebook({ reveal: 'p2' })
        /** @type {string[]} */ const modes = []
        shown.lens.onEvent((e) => { if (e.type === 'mode-changed') modes.push(String(e.mode)) })
        shown.lens.onMarkResult('find', RESULT)
        expect([shown.lens.findPosition(), where(shown)]).toEqual([{ current: 1, total: 3 }, [NotebookSurface.Mode.PAGE, 'p2']])
        expect(shown.lens.findStep(1)).toEqual({ current: 1, total: 3 })
        expect(where(shown)).toEqual([NotebookSurface.Mode.TRANSCRIPT, 'p1'])
        expect(fake.find().current).toEqual(['kitchen'])
        expect(shown.lens.findStep(1)).toEqual({ current: 2, total: 3 })
        expect(where(shown)).toEqual([NotebookSurface.Mode.TRANSCRIPT, 'p3'])
        expect(shown.lens.findStep(1)).toEqual({ current: 3, total: 3 })
        expect(shown.lens.findStep(1)).toEqual({ current: 1, total: 3 })
        expect(where(shown)).toEqual([NotebookSurface.Mode.TRANSCRIPT, 'p1'])
        expect(shown.lens.findStep(-1)).toEqual({ current: 3, total: 3 })
        expect(where(shown)).toEqual([NotebookSurface.Mode.TRANSCRIPT, 'p3'])
        await settle()
        expect(modes).toEqual([NotebookSurface.Mode.TRANSCRIPT])
        expect(shown.lens.currentFindMark()).toMatchObject({ blockId: 'c3', quote: 'kitchen' })
      })

      it('shows no page header, in either mode, after turning the page, and after a find step that turns the page', async () => {
        new FakeHighlights().install()
        const shown = await notebook()
        const header = () => {
          const block = shown.root.querySelector('.ink-page-block')
          return [!!block && /** @type {HTMLElement} */ (block.firstElementChild).hidden, shown.root.querySelectorAll('.sieve-block__header, .sieve-block__toggle').length]
        }
        expect([where(shown), header()]).toEqual([[NotebookSurface.Mode.PAGE, 'p1'], [true, 0]])
        shown.surface.turn(1)
        await settle()
        expect([where(shown), header()]).toEqual([[NotebookSurface.Mode.PAGE, 'p2'], [true, 0]])
        shown.lens.onMarkResult('find', RESULT)
        shown.lens.findStep(1)
        shown.lens.findStep(1)
        await settle()
        expect([where(shown), header()]).toEqual([[NotebookSurface.Mode.TRANSCRIPT, 'p3'], [true, 0]])
      })

      it('steps past a mark in a block no page\'s transcript holds', async () => {
        new FakeHighlights().install()
        const shown = await transcript_({ ids: ['p1', 'p2', 'p3'], transcribed: PAGES })
        shown.lens.onMarkResult('find', { count: 3, blocks: [{ blockId: 'a1', marks: kitchen() }, { blockId: 'nowhere', marks: kitchen() }, { blockId: 'c2', marks: kitchen() }] })
        expect([1, 2, 3].map(() => shown.lens.findStep(1).current)).toEqual([1, 2, 3])
        expect(where(shown)).toEqual([NotebookSurface.Mode.TRANSCRIPT, 'p3'])
      })

      it('draws the marks of a page turned to by hand', async () => {
        const fake = new FakeHighlights().install()
        const shown = await transcript_({ ids: ['p1', 'p2', 'p3'], transcribed: PAGES })
        shown.lens.onMarkResult('find', RESULT)
        expect(fake.find().all).toEqual(['kitchen'])
        key(shown.root, 'PageDown')
        key(shown.root, 'PageDown')
        await settle()
        expect([shown.surface.shownPage, fake.find().all]).toEqual(['p3', ['kitchen', 'kitchen']])
      })

      it.each([
        ['before a surface is presented, the text on the page', true, 'p3', 'SINK', NotebookSurface.Mode.TRANSCRIPT, 'c2'],
        ['before a surface is presented, the text not on the page', true, 'p3', 'nowhere', NotebookSurface.Mode.TRANSCRIPT, ''],
        ['before a surface is presented, a page with no transcript', true, 'p2', 'kitchen', NotebookSurface.Mode.PAGE, ''],
        ['over an open notebook, the text on the page', false, 'p3', 'sink', NotebookSurface.Mode.TRANSCRIPT, 'c2'],
        ['over an open notebook, the text not on the page', false, 'p3', 'nowhere', NotebookSurface.Mode.TRANSCRIPT, ''],
        ['over an open notebook, a page with no transcript', false, 'p2', 'kitchen', NotebookSurface.Mode.PAGE, ''],
        ['to a diagram whose script is the first to hold the text', true, 'p4', 'kitchen', NotebookSurface.Mode.TRANSCRIPT, 'd1'],
      ])('reveals a page with a seek %s', async (_name, early, page, seek, mode, block) => {
        const scrolled = scrolls()
        const shown = early ? await notebook({ reveal: page, seek }) : await notebook()
        if (!early) {
          shown.lens.reveal(page, seek)
          await settle()
        }
        expect(where(shown)).toEqual([mode, page])
        const sought = /** @type {any} */ (PAGES)[page]?.transcript.findIndex((/** @type {any} */ b) => b.attrs.id === block) ?? -1
        expect(scrolled.map((el) => Array.from(/** @type {Element} */ (el.parentElement).children).indexOf(el))).toEqual(sought < 0 ? [] : [sought])
      })

      it.each([
        ['at once, at the text', 0, true],
        ['later, where the reader is', DigitalNoteLens.REVEAL_OWED_MS + 1, false],
      ])('a notebook revealed while open is presented again %s', async (_name, after, again) => {
        const scrolled = scrolls()
        const shown = await notebook()
        const now = Date.now()
        const clock = vi.spyOn(Date, 'now').mockReturnValue(now)
        shown.lens.reveal('p3', 'sink')
        clock.mockReturnValue(now + after)
        await shown.lens.presentMode('wysiwyg', shown.root)
        await settle()
        expect([shown.lens.mode, /** @type {NotebookSurface} */ (shown.lens.surface).shownPage]).toEqual([NotebookSurface.Mode.TRANSCRIPT, 'p3'])
        expect(scrolled.map((el) => el.isConnected)).toEqual(again ? [false, true] : [false])
      })

      it.each([
        ['a seek', (/** @type {any} */ shown) => shown.lens.reveal('p3', 'sink')],
        ['a find step', (/** @type {any} */ shown) => { shown.lens.onMarkResult('find', RESULT); shown.lens.findStep(-1) }],
      ])('keeps the place %s went to in view as the transcript grows, until the reader moves', async (_name, go) => {
        const resizes = new Resizes()
        resizes.install()
        new FakeHighlights().install()
        const shown = await notebook()
        const into = vi.spyOn(VerticalScroll, 'into').mockImplementation(() => {})
        const toBox = vi.spyOn(VerticalScroll, 'toBox').mockImplementation(() => {})
        const count = () => into.mock.calls.length + toBox.mock.calls.length
        go(shown)
        const blocks = /** @type {HTMLElement} */ (shown.root.querySelector('.ink-transcript__blocks'))
        expect(count()).toBe(1)
        resizes.resize(blocks, 600, 900)
        expect(count()).toBe(2)
        blocks.dispatchEvent(new Event('wheel', { bubbles: true }))
        resizes.resize(blocks, 600, 1200)
        expect(count()).toBe(2)
      })

      it('steps out of Page view without drawing the ink of the page it turns to', async () => {
        const shown = await notebook()
        shown.lens.onMarkResult('find', { count: 1, blocks: [{ blockId: 'c2', marks: kitchen() }] })
        shown.lens.findStep(1)
        await settle()
        expect([where(shown), shown.surface.pageRenderer?.inkDrawn]).toEqual([[NotebookSurface.Mode.TRANSCRIPT, 'p3'], false])
        expect(shown.provider.calls.filter((c) => c.startsWith('loadPage'))).toEqual(['loadPage p1'])
      })

      it('opens at a page revealed with a seek over the mode the reader left the note in', async () => {
        const shown = await notebook({ reveal: 'p3', seek: 'sink', viewState: { mode: NotebookSurface.Mode.PAGE, page: 'p1' } })
        expect(where(shown)).toEqual([NotebookSurface.Mode.TRANSCRIPT, 'p3'])
      })
    })

    it('keeps its mode, page and marks across a tab switch, and hands them back to the page', async () => {
      const shown = await transcript_()
      shown.surface.turn(1)
      shown.provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p1', seq: 11, stroke: pen('s9') })
      await settle()
      const viewState = shown.lens.viewState
      shown.lens.destroy()
      const lens = new DigitalNoteLens(UUID, { provider: shown.provider, inkPages: shown.inkPages, viewState })
      shown.toolbar.show(lens)
      await lens.presentMode('wysiwyg', shown.root)
      await settle()
      const surface = /** @type {NotebookSurface} */ (lens.surface)
      expect([lens.mode, surface.shownPage, [...surface.unseenPages]]).toEqual([NotebookSurface.Mode.TRANSCRIPT, 'p2', ['p1']])
      await lens.toggleMode()
      await settle()
      expect([lens.surface, surface.mode, surface.shownPage, [...surface.unseenPages]]).toEqual([surface, NotebookSurface.Mode.PAGE, 'p2', ['p1']])
    })

    it('opened in the transcript, asks for no page until Page is shown', async () => {
      const shown = await presented({ viewState: { mode: NotebookSurface.Mode.TRANSCRIPT, page: null, window: null, scale: 'page', unseen: [], seq: 10, startMillis: -1 } })
      expect([shown.lens.mode, shown.provider.loads]).toEqual([NotebookSurface.Mode.TRANSCRIPT, 0])
      await shown.lens.toggleMode()
      await settle()
      expect([shown.provider.calls.filter((c) => c.startsWith('loadPage')), strokeEls(shown.root, 's1').length]).toEqual([['loadPage p1'], 1])
    })

    it('shows, on the way back, the page the reader turned to in the transcript', async () => {
      const shown = await presented()
      key(shown.root, 'Enter', { ctrlKey: true })
      await settle()
      key(shown.root, 'PageDown')
      await settle()
      expect(shown.provider.calls.filter((c) => c.startsWith('loadPage'))).toEqual(['loadPage p1'])
      key(shown.root, 'Enter', { ctrlKey: true })
      await settle()
      expect([shown.surface.shownPage, shown.surface.pageRenderer?.inkDrawn, position(shown.bar)]).toEqual(['p2', true, '2 / 2'])
      expect(shown.provider.calls.filter((c) => c.startsWith('loadPage'))).toEqual(['loadPage p1', 'loadPage p2'])
    })

    it('puts a stroke committed while the transcript is shown on the page, with nothing loaded again', async () => {
      const shown = await presented()
      key(shown.root, 'Enter', { ctrlKey: true })
      await settle()
      shown.provider.emit({ change: InkChange.InkStrokeAdded, pageId: 'p1', seq: 11, stroke: pen('s2', 0.5, 0.5) })
      key(shown.root, 'Enter', { ctrlKey: true })
      await settle()
      expect([strokeEls(shown.root, 's2').length, shown.provider.loads]).toEqual([1, 1])
    })

    it("keeps a whiteboard's window, the stroke under the pen, the size and the scroll through Page, Transcript, Page", async () => {
      const board = await whiteboard()
      const { lens, root, provider } = board
      const board_ = /** @type {NotebookSurface} */ (lens.surface)
      board_.zoomBy(2)
      frames.run()
      const box = svgOf(root).getAttribute('viewBox')
      provider.emit({ change: InkChange.InkLivePage, live: true, pageId: 'w1', view: null })
      provider.emit({ change: InkChange.InkLive, records: [begin(1, 'pen', 0.5, 0.5), ...points(1, 0, 6)] })
      frames.run()
      const live = layer(root, 'live').innerHTML
      expect(live).not.toBe('')
      await lens.toggleMode()
      await settle()
      provider.emit({ change: InkChange.InkLive, records: points(1, 6, 4) })
      frames.run()
      await lens.toggleMode()
      await settle()
      frames.run()
      expect([svgOf(root).getAttribute('viewBox'), layer(root, 'live').innerHTML === '', provider.loads]).toEqual([box, false, 1])

      const page = await presented({ ids: ['p1'] })
      const surround = /** @type {HTMLElement} */ (page.root.querySelector('.ink-page__surround'))
      const surface = /** @type {NotebookSurface} */ (page.lens.surface)
      surface.setScale(200)
      Object.assign(surround, { scrollTop: 120, scrollLeft: 90 })
      await page.lens.toggleMode()
      await settle()
      Object.assign(surround, { scrollTop: 0, scrollLeft: 0 })
      await page.lens.toggleMode()
      await settle()
      expect([surround.scrollTop, surround.scrollLeft, surface.scale]).toEqual([120, 90, 200])
    })

    it('draws the page again on the way back only when what it is drawn with changed while the transcript was shown', async () => {
      const { lens, provider } = await presented()
      const there = async (/** @type {Record<string, any>} */ attrs) => {
        await lens.toggleMode()
        provider.setPage('p1', attrs)
        await settle()
        await lens.toggleMode()
        await settle()
        return provider.loads
      }
      expect([await there({ status: 'DISPATCHED' }), await there({ template: DOTS }), await there({})]).toEqual([1, 2, 2])
    })
  })

  describe('what is open, for commands', () => {
    it('carries the address of the page shown, following the pager', async () => {
      const { lens, root } = await presented()
      expect(lens.getSelectionContext().address).toBe(`sieve://${UUID}/p1`)
      key(root, 'PageDown')
      await settle()
      expect(lens.getSelectionContext().address).toBe(`sieve://${UUID}/p2`)
    })
  })

  describe('pages inserted and removed', () => {
    it('moves the pager, and keeps the page shown', async () => {
      const { provider, bar, surface } = await presented()
      provider.answers.set('p0', { page: exportPage([]), seq: 10 })
      provider.insertPage({ id: 'p0', template: null, bounds: 'fixed' }, 0)
      await settle()
      expect([position(bar), surface.shownPage]).toEqual(['2 / 3', 'p1'])
      provider.removePage('p0')
      await settle()
      expect([position(bar), surface.shownPage]).toEqual(['1 / 2', 'p1'])
    })
  })

  describe('telling the host the reader stayed on a page', () => {
    /** @param {FakeInkProvider} provider @returns {string[]} */
    const viewed = (provider) => provider.calls.filter((c) => c.startsWith('pageViewed'))
    /** @param {boolean} hidden */
    const showWindow = (hidden) => {
      Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden })
      document.dispatchEvent(new Event('visibilitychange'))
    }
    afterEach(() => { Reflect.deleteProperty(document, 'hidden') })

    it('tells it once, after three seconds on a page in Page view', async () => {
      vi.useFakeTimers()
      const { provider } = await presented()
      vi.advanceTimersByTime(2999)
      expect(viewed(provider)).toEqual([])
      vi.advanceTimersByTime(1)
      expect(viewed(provider)).toEqual(['pageViewed p1'])
      vi.advanceTimersByTime(10000)
      expect(viewed(provider)).toEqual(['pageViewed p1'])
    })

    it('tells it nothing of pages flicked past, only of the page stayed on', async () => {
      vi.useFakeTimers()
      const { provider, surface } = await presented({ ids: ['p1', 'p2', 'p3'] })
      vi.advanceTimersByTime(2000)
      surface.turn(1)
      await settle()
      vi.advanceTimersByTime(2000)
      surface.turn(1)
      await settle()
      expect(viewed(provider)).toEqual([])
      vi.advanceTimersByTime(3000)
      expect(viewed(provider)).toEqual(['pageViewed p3'])
    })

    it('tells it nothing in Transcript view', async () => {
      vi.useFakeTimers()
      const { provider, lens } = await presented()
      await lens.setMode(NotebookSurface.Mode.TRANSCRIPT)
      await settle()
      vi.advanceTimersByTime(10000)
      expect(viewed(provider)).toEqual([])
    })

    it('tells it nothing while the window is hidden, and waits again once it shows', async () => {
      vi.useFakeTimers()
      const { provider } = await presented()
      vi.advanceTimersByTime(2000)
      showWindow(true)
      vi.advanceTimersByTime(10000)
      expect(viewed(provider)).toEqual([])
      showWindow(false)
      vi.advanceTimersByTime(2999)
      expect(viewed(provider)).toEqual([])
      vi.advanceTimersByTime(1)
      expect(viewed(provider)).toEqual(['pageViewed p1'])
    })
  })
})
