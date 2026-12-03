// @ts-check
// ink-provider-adapter.test.js — a Digital Note's provider: its pages asked for
// over the container's channel, and its ink frames as the feed's events. The
// feed's delivery itself is the base adapter's (provider-adapter.test.js).

import { describe, it, expect, beforeEach, vi } from 'vitest'
import { serviceRig, FakeSocket } from './helpers/service-rig.js'
import { ContainerModel } from '../src/static/container/container-model.js'
import { InkProviderAdapter } from '../src/static/container/ink-provider-adapter.js'
import { ProviderAdapter } from '../src/static/container/provider-adapter.js'
import { InkFeed, InkNoteSyncing, InkOpening, InkTranscriptState } from '../src/static/contract/ink-container-provider.js'
import { DocumentFrame } from '../src/static/generated/protocol.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'

const UUID = 'note-1'
const STROKE = { id: 's1', tool: 'pen', widthClass: 2, startMillis: 5, points: [{ x: 0.25, y: 0.5, pressure: 0.75, tMillis: 0, tiltX: 0, tiltY: 0, size: 0 }] }

function rig() {
  const r = serviceRig({ uuid: UUID })
  const model = new ContainerModel(UUID, 'digital-note')
  model.applyLoad({ uuid: UUID, blocks: [{ id: 'p1', kind: 'ink-page', attrs: {} }], attrs: { title: 'Ideas' } })
  return Object.assign(r, { provider: new InkProviderAdapter(model, r.documentService) })
}

/** @param {any} sock @returns {string} */
function pageOpId(sock) {
  const sent = sock.sentOfType(DocumentFrame.INK_PAGE)
  return sent[sent.length - 1].opId
}

describe('InkProviderAdapter', () => {
  beforeEach(() => FakeSocket.reset())

  it('demands a DocumentService, and reads its pages and its own attrs as any provider does', () => {
    const model = new ContainerModel(UUID, 'digital-note')
    expect(() => new InkProviderAdapter(model, /** @type {any} */ ({}))).toThrow(ContractViolation)
    const { provider } = rig()
    expect(provider).toBeInstanceOf(ProviderAdapter)
    expect(provider.getKind()).toBe('digital-note')
    expect(provider.getAttrs()?.title).toBe('Ideas')
    expect(provider.getBlock('p1')?.kind).toBe('ink-page')
  })

  it('requestRetry sends a retry-block-job naming a page it holds, and drops one it does not', () => {
    const { provider, sock } = rig()
    provider.requestRetry('p1')
    provider.requestRetry('ghost')
    expect(sock.sentOfType(DocumentFrame.RETRY_BLOCK_JOB)).toEqual([{ type: DocumentFrame.RETRY_BLOCK_JOB, uuid: UUID, id: 'p1' }])
  })

  it('loadPage resolves the page the wire carried and the seq it reflects, frozen where it is', async () => {
    const { provider, sock } = rig()
    const page = { note: { pageAspect: 0.75 }, strokes: [STROKE] }
    const copies = vi.spyOn(globalThis, 'structuredClone')
    const pending = provider.loadPage('p1')
    sock.driveMessage({ type: DocumentFrame.INK_PAGE_CONTENT, opId: pageOpId(sock), pageId: 'p1', seq: 4, key: 'k4', page })
    const answer = await pending
    expect(answer).toEqual({ page, drawing: null, seq: 4, key: 'k4' })
    expect(copies).not.toHaveBeenCalled()
    copies.mockRestore()
    expect(Object.isFrozen(answer.page.strokes[0].points[0])).toBe(true)
  })

  it('loadPage rejects a page the note does not have', async () => {
    const { provider, sock } = rig()
    const pending = provider.loadPage('p9')
    sock.driveMessage({ type: DocumentFrame.INK_PAGE_CONTENT, opId: pageOpId(sock), pageId: 'p9', seq: 0, page: null, error: 'no page p9' })
    await expect(pending).rejects.toThrow('no page p9')
    await expect(pending).rejects.not.toBeInstanceOf(InkNoteSyncing)
  })

  it('loadPage rejects with an InkNoteSyncing while the note has no published log', async () => {
    const { provider, sock } = rig()
    const pending = provider.loadPage('p1')
    sock.driveMessage({ type: DocumentFrame.INK_PAGE_CONTENT, opId: pageOpId(sock), pageId: 'p1', seq: 0, page: null, error: 'syncing', reason: 'syncing' })
    await expect(pending).rejects.toBeInstanceOf(InkNoteSyncing)
    await expect(pending).rejects.toMatchObject({ pageId: 'p1' })
  })

  it.each([
    ['the note has no published log', { error: 'syncing', reason: 'syncing' }, true],
    ['it has one', { error: 'no page' }, false],
  ])('noteSyncing asks of the note alone, and answers whether %s', async (_name, refusal, syncing) => {
    const { provider, sock } = rig()
    const pending = provider.noteSyncing()
    expect(sock.sentOfType(DocumentFrame.INK_PAGE).at(-1).pageId).toBe('')
    sock.driveMessage({ type: DocumentFrame.INK_PAGE_CONTENT, opId: pageOpId(sock), pageId: '', seq: 0, page: null, ...refusal })
    expect(await pending).toBe(syncing)
  })

  it('pageViewed sends an ink-page-viewed naming the page and waits for nothing', () => {
    const { provider, sock } = rig()
    expect(provider.pageViewed('p2')).toBeUndefined()
    expect(sock.sentOfType(DocumentFrame.INK_PAGE_VIEWED)).toEqual([{ type: DocumentFrame.INK_PAGE_VIEWED, pageId: 'p2' }])
  })

  it('openOnTablet asks for the page shown, resolves what came of asking the tablet, frozen, and rejects what asked nothing', async () => {
    const { provider, sock } = rig()
    const opId = () => sock.sentOfType(DocumentFrame.INK_OPEN_ON_TABLET).at(-1).opId
    const pending = provider.openOnTablet('p2')
    expect(sock.sentOfType(DocumentFrame.INK_OPEN_ON_TABLET).at(-1).pageId).toBe('p2')
    sock.driveMessage({ type: DocumentFrame.INK_OPEN_ON_TABLET_RESULT, opId: opId(), outcome: InkOpening.OPENED })
    const result = await pending
    expect(result).toEqual({ outcome: InkOpening.OPENED, reason: '' })
    expect(Object.isFrozen(result)).toBe(true)
    const refused = provider.openOnTablet('p1')
    sock.driveMessage({ type: DocumentFrame.INK_OPEN_ON_TABLET_RESULT, opId: opId(), error: 'no note' })
    await expect(refused).rejects.toThrow('no note')
  })

  it.each([
    ['loadTranscript', DocumentFrame.INK_TRANSCRIPT],
    ['transcribePage', DocumentFrame.INK_TRANSCRIBE_PAGE],
  ])('%s resolves the page\'s transcript, frozen, every field said', async (verb, type) => {
    const { provider, sock } = rig()
    const pending = /** @type {any} */ (provider)[verb]('p1')
    sock.driveMessage({
      type: DocumentFrame.INK_TRANSCRIPT_CONTENT, opId: sock.sentOfType(type).at(-1).opId, pageId: 'p1',
      transcript: { state: InkTranscriptState.STALE, key: 'k0', running: true, available: true, blocks: [{ id: 'b1', kind: 'prose', attrs: { content: 'hi' } }] },
    })
    const transcript = await pending
    expect(transcript).toEqual({
      pageId: 'p1', state: InkTranscriptState.STALE, key: 'k0', running: true, available: true, unavailable: '', failed: '',
      blocks: [{ id: 'b1', kind: 'prose', attrs: { id: 'b1', content: 'hi' } }],
    })
    expect(Object.isFrozen(transcript.blocks[0].attrs)).toBe(true)
  })

  it('refreshDescription resolves once the host accepted it, and rejects with the host\'s words', async () => {
    const { provider, sock } = rig()
    const opId = () => sock.sentOfType(DocumentFrame.INK_DESCRIBE).at(-1).opId
    const accepted = provider.refreshDescription()
    sock.driveMessage({ type: DocumentFrame.INK_DESCRIBE_RESULT, opId: opId() })
    await expect(accepted).resolves.toBeUndefined()
    const refused = provider.refreshDescription()
    sock.driveMessage({ type: DocumentFrame.INK_DESCRIBE_RESULT, opId: opId(), error: 'This notebook has no ink to name it from.' })
    await expect(refused).rejects.toThrow('This notebook has no ink to name it from.')
  })

  it('newDocumentFromTranscript resolves the new document\'s uuid', async () => {
    const { provider, sock } = rig()
    const pending = provider.newDocumentFromTranscript('p1')
    sock.driveMessage({ type: DocumentFrame.INK_TRANSCRIPT_DOCUMENT_RESULT, opId: sock.sentOfType(DocumentFrame.INK_TRANSCRIPT_DOCUMENT).at(-1).opId, uuid: 'doc-2' })
    await expect(pending).resolves.toBe('doc-2')
  })

  it('turns each ink frame into its event, in order, and nothing else into one', () => {
    const { provider, sock } = rig()
    /** @type {any[]} */ const heard = []
    provider.subscribeFeed({ onFeed: (e) => heard.push(e) })
    sock.driveMessage({ type: DocumentFrame.INK_LIVE_PAGE, live: true, pageId: 'p1', view: 'v1' })
    sock.driveMessage({
      type: DocumentFrame.INK_LIVE, records: [
        { record: 'begin', stroke: 3, tool: 'pencil', widthClass: 2, x: -0.5, y: 1.25, pressure: 0, tMillis: 0, tiltX: 0, tiltY: 0 },
        { record: 'point', stroke: 3, x: -0.25, y: 1.5, pressure: 0.5, tMillis: 16, tiltX: 10, tiltY: -10 },
        { record: 'view', stroke: 0, x: -1, y: 2, pressure: 0, tMillis: 0, tiltX: 0, tiltY: 0 },
      ],
    })
    sock.driveMessage({ type: DocumentFrame.BLOCK_ATTRS_UPDATED, id: UUID, attrs: { title: 'Ideas' } })
    sock.driveMessage({ type: DocumentFrame.INK_STROKE_ADDED, pageId: 'p1', seq: 5, stroke: STROKE })
    sock.driveMessage({ type: DocumentFrame.INK_STROKE_REMOVED, pageId: 'p1', seq: 6, strokeId: 's1' })
    sock.driveMessage({ type: DocumentFrame.INK_LOG_RESTARTED })
    sock.driveMessage({ type: DocumentFrame.INK_TRANSCRIPT_CHANGED, pageId: 'p1', transcript: { state: InkTranscriptState.NONE, running: true, available: true } })
    sock.driveMessage({ type: DocumentFrame.INK_LIVE_PAGE, live: false })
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
      {
        type: InkFeed.TRANSCRIPT,
        transcript: { pageId: 'p1', state: InkTranscriptState.NONE, key: '', blocks: [], running: true, available: true, unavailable: '', failed: '' },
      },
      { type: InkFeed.LIVE_PAGE, live: false, pageId: null, view: null },
    ])
    expect(heard.every((e) => Object.isFrozen(e))).toBe(true)
    expect(Object.isFrozen(heard[1].records[1])).toBe(true)
  })

  it('stops observing the channel when the last listener leaves', () => {
    const { provider, sock } = rig()
    /** @type {any[]} */ const heard = []
    const listener = { onFeed: (/** @type {any} */ e) => heard.push(e) }
    provider.subscribeFeed(listener)
    provider.unsubscribeFeed(listener)
    sock.driveMessage({ type: DocumentFrame.INK_STROKE_REMOVED, pageId: 'p1', seq: 6, strokeId: 's1' })
    expect(heard).toEqual([])
  })
})
