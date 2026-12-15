// @ts-check
// ink-provider-adapter.test.js — a Digital Note's provider: its pages asked for
// through the bound notebooks, and the notebook's ink events as the feed's
// events. The feed's delivery itself is the base adapter's
// (provider-adapter.test.js).

import { describe, it, expect, vi, afterEach } from 'vitest'
import { documentRig } from './helpers/service-rig.js'
import { ContainerModel } from '../src/static/container/container-model.js'
import { InkProviderAdapter } from '../src/static/container/ink-provider-adapter.js'
import { ProviderAdapter } from '../src/static/container/provider-adapter.js'
import { InkFeed, InkNoteSyncing, InkOpening } from '../src/static/contract/ink-container-provider.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'
import { InkChange } from '../src/static/generated/bindings/sieve/sieve/notebook/models.js'

vi.mock('@wailsio/runtime', async () => (await import('./helpers/service-rig.js')).fakeWailsRuntime())

const UUID = 'note-1'
const STROKE = { id: 's1', tool: 'pen', widthClass: 2, startMillis: 5, points: [{ x: 0.25, y: 0.5, pressure: 0.75, tMillis: 0, tiltX: 0, tiltY: 0, size: 0 }] }

/** A failure as the Wails runtime raises one: Go's error marshalled as `cause`.
 *  @param {string} message @param {Record<string, any>} [cause] */
const goError = (message, cause) => Object.assign(new Error(message), { cause })

/** @param {Record<string, boolean>} [abilities] what the load answer says can be done */
function rig(abilities) {
  const r = documentRig({ uuid: UUID, kind: 'digital-note' })
  r.model.applyLoad({ uuid: UUID, blocks: [{ id: 'p1', kind: 'ink-page', attrs: {} }], meta: { note_title: 'Ideas' }, abilities })
  const { notebooks, editor, events } = r.services
  return Object.assign(r, { provider: new InkProviderAdapter(r.model, r.documentService), notebooks, editor, events })
}

const settle = async () => { for (let i = 0; i < 10; i++) await Promise.resolve() }

describe('InkProviderAdapter', () => {
  afterEach(() => vi.restoreAllMocks())

  it('switches on the feed\'s words, which are Go\'s notebook.InkChange, every one and no other', () => {
    const { $zero, ...changes } = InkChange
    expect(Object.values(InkFeed).sort()).toEqual(Object.values(changes).sort())
  })

  it('demands a DocumentService, and reads its pages and its .meta as any provider does', () => {
    const model = new ContainerModel(UUID, 'digital-note')
    expect(() => new InkProviderAdapter(model, /** @type {any} */ ({}))).toThrow(ContractViolation)
    const { provider } = rig()
    expect(provider).toBeInstanceOf(ProviderAdapter)
    expect(provider.getKind()).toBe('digital-note')
    expect(provider.getMeta()?.note_title).toBe('Ideas')
    expect(provider.getBlock('p1')?.kind).toBe('ink-page')
  })

  it('requestRetry runs the job of a page it holds, and drops one it does not', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const { provider, editor } = rig()
    provider.requestRetry('p1')
    provider.requestRetry('ghost')
    await settle()
    expect(editor.RetryBlockJob.mock.calls).toEqual([[UUID, 'p1']])
  })

  it('requestRetryHeld is refused, even for a page it holds: a notebook runs only a page\'s job', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const { provider, editor } = rig()
    provider.requestRetryHeld('p1', 't1')
    await settle()
    expect(editor.RetryBlockJob).not.toHaveBeenCalled()
  })

  it('loadPage resolves the page Go answered and the seq it reflects, frozen where it is', async () => {
    const { provider, notebooks } = rig()
    const page = { note: { pageAspect: 0.75 }, strokes: [STROKE] }
    notebooks.InkPage.mockResolvedValueOnce({ pageId: 'p1', seq: 4, key: 'k4', page, after: [] })
    const copies = vi.spyOn(globalThis, 'structuredClone')
    const answer = await provider.loadPage('p1', 'svg-1')
    expect(notebooks.InkPage).toHaveBeenCalledWith(UUID, 'p1', 'svg-1')
    expect(answer).toEqual({ page, drawing: null, seq: 4, key: 'k4' })
    expect(copies).not.toHaveBeenCalled()
    expect(Object.isFrozen(answer.page.strokes[0].points[0])).toBe(true)
  })

  it('loadPage delivers the ink events that follow the page to the feed before it answers', async () => {
    const { provider, notebooks } = rig()
    /** @type {any[]} */ const heard = []
    provider.subscribeFeed({ onFeed: (e) => heard.push(e) })
    notebooks.InkPage.mockResolvedValueOnce({
      pageId: 'p1', seq: 4, key: 'k4', page: { strokes: [] },
      after: [{ uuid: UUID, change: InkFeed.STROKE_ADDED, pageId: 'p1', seq: 5, stroke: STROKE }],
    })
    await provider.loadPage('p1').then(() => {
      expect(heard).toEqual([{ type: InkFeed.STROKE_ADDED, pageId: 'p1', seq: 5, stroke: STROKE }])
    })
  })

  it('loadPage rejects a page the note does not have', async () => {
    const { provider, notebooks } = rig()
    notebooks.InkPage.mockRejectedValueOnce(goError('no page p9', { reason: '', pageId: 'p9' }))
    const pending = provider.loadPage('p9')
    await expect(pending).rejects.toThrow('no page p9')
    await expect(pending).rejects.not.toBeInstanceOf(InkNoteSyncing)
  })

  it('loadPage rejects with an InkNoteSyncing while the note has no published log', async () => {
    const { provider, notebooks } = rig()
    notebooks.InkPage.mockRejectedValueOnce(goError('syncing', { reason: 'syncing', pageId: 'p1' }))
    const pending = provider.loadPage('p1')
    await expect(pending).rejects.toBeInstanceOf(InkNoteSyncing)
    await expect(pending).rejects.toMatchObject({ pageId: 'p1' })
  })

  it.each([
    ['the note has no published log', { reason: 'syncing', pageId: '' }, true],
    ['it has one', { reason: '', pageId: '' }, false],
  ])('noteSyncing asks of the note alone, and answers whether %s', async (_name, refusal, syncing) => {
    const { provider, notebooks } = rig()
    notebooks.InkPage.mockRejectedValueOnce(goError('refused', refusal))
    expect(await provider.noteSyncing()).toBe(syncing)
    expect(notebooks.InkPage).toHaveBeenCalledWith(UUID, '', '')
  })

  it('pageViewed tells Go the page and waits for nothing', async () => {
    const { provider, notebooks } = rig()
    expect(provider.pageViewed('p2')).toBeUndefined()
    await settle()
    expect(notebooks.PageViewed.mock.calls).toEqual([[UUID, 'p2']])
  })

  it('keepDrawing hands Go the drawing of a page at a key, and waits for nothing', async () => {
    const { provider, notebooks } = rig()
    expect(provider.keepDrawing('p1', 'k4', '<svg/>')).toBeUndefined()
    await settle()
    expect(notebooks.KeepDrawing.mock.calls).toEqual([[UUID, 'p1', 'k4', '<svg/>']])
  })

  it('openOnTablet asks for the page shown, resolves what came of asking the tablet, frozen, and rejects what asked nothing', async () => {
    const { provider, notebooks } = rig()
    notebooks.OpenOnTablet.mockResolvedValueOnce({ outcome: InkOpening.OPENED, reason: '', message: '' })
    const result = await provider.openOnTablet('p2')
    expect(notebooks.OpenOnTablet).toHaveBeenCalledWith(UUID, 'p2')
    expect(result).toEqual({ outcome: InkOpening.OPENED, reason: '' })
    expect(Object.isFrozen(result)).toBe(true)
    notebooks.OpenOnTablet.mockRejectedValueOnce(goError('no note'))
    await expect(provider.openOnTablet('p1')).rejects.toThrow('no note')
  })

  it.each([
    ['an AI configured', { transcribe: true, describe: true }, [true, true]],
    ['no AI configured', undefined, [false, false]],
  ])('says whether it can transcribe and describe, by the load answer\'s abilities, with %s', (_name, abilities, can) => {
    const { provider } = rig(abilities)
    expect([provider.canTranscribe(), provider.canDescribe()]).toEqual(can)
  })

  it('refreshDescription resolves once the host accepted it, and rejects with the host\'s words', async () => {
    const { provider, editor } = rig()
    await expect(provider.refreshDescription()).resolves.toBeUndefined()
    expect(editor.NameNow).toHaveBeenCalledWith(UUID)
    editor.NameNow.mockRejectedValueOnce(goError('This notebook has no ink to name it from.'))
    await expect(provider.refreshDescription()).rejects.toThrow('This notebook has no ink to name it from.')
  })

  it('newDocumentFromTranscript resolves the new document\'s uuid', async () => {
    const { provider, editor } = rig()
    editor.NewDocumentFromTranscript.mockResolvedValueOnce('doc-2')
    await expect(provider.newDocumentFromTranscript('p1')).resolves.toBe('doc-2')
    expect(editor.NewDocumentFromTranscript).toHaveBeenCalledWith(UUID, 'p1')
  })

  it('turns each ink event of its notebook into its feed event, in order, and nothing else into one', () => {
    const { provider, events } = rig()
    /** @type {any[]} */ const heard = []
    provider.subscribeFeed({ onFeed: (e) => heard.push(e) })
    events.emit('ink', { uuid: UUID, change: InkFeed.LIVE_PAGE, live: true, pageId: 'p1', view: 'v1' })
    events.emit('ink', {
      uuid: UUID, change: InkFeed.LIVE, records: [
        { record: 'begin', stroke: 3, tool: 'pencil', widthClass: 2, x: -0.5, y: 1.25, pressure: 0, tMillis: 0, tiltX: 0, tiltY: 0 },
        { record: 'point', stroke: 3, x: -0.25, y: 1.5, pressure: 0.5, tMillis: 16, tiltX: 10, tiltY: -10 },
        { record: 'view', stroke: 0, x: -1, y: 2, pressure: 0, tMillis: 0, tiltX: 0, tiltY: 0 },
      ],
    })
    events.emit('ink', { uuid: UUID, change: 'invented' })
    events.emit('ink', { uuid: 'other-note', change: InkFeed.LOG_RESTARTED })
    events.emit('ink', { uuid: UUID, change: InkFeed.STROKE_ADDED, pageId: 'p1', seq: 5, stroke: STROKE })
    events.emit('ink', { uuid: UUID, change: InkFeed.STROKE_REMOVED, pageId: 'p1', seq: 6, strokeId: 's1' })
    events.emit('ink', { uuid: UUID, change: InkFeed.LOG_RESTARTED })
    events.emit('ink', { uuid: UUID, change: InkFeed.LIVE_PAGE, live: false })
    expect(heard).toEqual([
      { type: InkFeed.LIVE_PAGE, live: true, pageId: 'p1', view: 'v1' },
      {
        type: InkFeed.LIVE, records: [
          { record: 'begin', stroke: 3, tool: 'pencil', widthClass: 2, x: -0.5, y: 1.25, pressure: 0, tMillis: 0, tiltX: 0, tiltY: 0 },
          { record: 'point', stroke: 3, tool: null, widthClass: 0, x: -0.25, y: 1.5, pressure: 0.5, tMillis: 16, tiltX: 10, tiltY: -10 },
          { record: 'view', stroke: 0, tool: null, widthClass: 0, x: -1, y: 2, pressure: 0, tMillis: 0, tiltX: 0, tiltY: 0 },
        ],
      },
      { type: InkFeed.STROKE_ADDED, pageId: 'p1', seq: 5, stroke: STROKE },
      { type: InkFeed.STROKE_REMOVED, pageId: 'p1', seq: 6, strokeId: 's1' },
      { type: InkFeed.LOG_RESTARTED },
      { type: InkFeed.LIVE_PAGE, live: false, pageId: null, view: null },
    ])
    expect(heard.every((e) => Object.isFrozen(e))).toBe(true)
    expect(Object.isFrozen(heard[1].records[1])).toBe(true)
  })

  it('stops hearing ink events when the last listener leaves', () => {
    const { provider, events } = rig()
    /** @type {any[]} */ const heard = []
    const listener = { onFeed: (/** @type {any} */ e) => heard.push(e) }
    provider.subscribeFeed(listener)
    provider.unsubscribeFeed(listener)
    events.emit('ink', { uuid: UUID, change: InkFeed.STROKE_REMOVED, pageId: 'p1', seq: 6, strokeId: 's1' })
    expect(heard).toEqual([])
  })
})
