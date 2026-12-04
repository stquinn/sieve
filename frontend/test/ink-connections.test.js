// @ts-check
// ink-connections.test.js — the host's InkPagePort: one connection per notebook,
// shared by every page shown of it, closed when the last lets go, and for a
// notebook mounted in a tab that tab's own, which no release closes. Driven on
// the real host stack over FakeSockets (NotebookWire), a mounted notebook by a
// real MountBinding.

import { describe, it, expect, beforeEach } from 'vitest'
import { InkConnections } from '../src/static/container/ink-connections.js'
import { InkProviderAdapter } from '../src/static/container/ink-provider-adapter.js'
import { MountBinding } from '../src/static/shell/mount-binding.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'
import { InkFeed } from '../src/static/contract/ink-container-provider.js'
import { DocumentFrame } from '../src/static/generated/protocol.js'
import { FakeSocket } from './helpers/service-rig.js'
import { NotebookWire, pen, settle } from './helpers/ink-lens-rig.js'

/** A link's holder that keeps what it hears of the feed, and counts the times it is told the notebook changed. */
const listener = () => {
  /** @type {any[]} */ const heard = []
  const holder = { heard, told: 0, onFeed: (/** @type {any} */ event) => { heard.push(event) }, onNotebookChanged: () => { holder.told++ } }
  return holder
}

/** @param {Promise<void>} promise @returns {Promise<boolean>} whether it has resolved */
const settled = async (promise) => {
  let done = false
  promise.then(() => { done = true })
  await settle()
  return done
}

/** The notebook of `wire` mounted in a tab, as the workspace mounts it and the port adopts it.
 *  @param {NotebookWire} wire */
const mountIn = async (wire) => {
  const mount = new MountBinding(wire.uuid, wire.documents, wire.feed, InkConnections.NOTEBOOK_KIND,
    { lens: /** @type {any} */ (null), provider: InkProviderAdapter, channel: true, document: false })
  mount.openChannel({ onMessage: () => {} })
  const loaded = mount.load()
  await wire.connect()
  await loaded
  wire.port.adopt(mount.provider)
  return mount
}

/** A stroke added to the page `pageId`, as Go pushes it. @param {string} pageId @param {number} seq */
const stroke = (pageId, seq) => ({ type: DocumentFrame.INK_STROKE_ADDED, pageId, seq, stroke: pen('n' + seq) })

/** Where a link's notebook is reached: over a connection opened here, or over the tab it is mounted in. */
const NOTEBOOKS = /** @type {const} */ ([
  ['opened here', false],
  ['mounted in a tab', true],
])

describe('InkConnections', () => {
  beforeEach(() => FakeSocket.reset())

  it('demands the DocumentService, the follower models and an address resolver', () => {
    const wire = new NotebookWire(['p1'])
    expect(() => new InkConnections(/** @type {any} */ ({}), wire.feed, wire.resolver)).toThrow(ContractViolation)
    expect(() => new InkConnections(wire.documents, /** @type {any} */ ({}), wire.resolver)).toThrow(ContractViolation)
    expect(() => new InkConnections(wire.documents, wire.feed, /** @type {any} */ ({}))).toThrow(ContractViolation)
  })

  it('answers two pages of one notebook over one connection, each holder hearing its feed, and closes it when the last lets go', async () => {
    const wire = new NotebookWire(['p1', 'p2'])
    const [a, b] = [listener(), listener()]
    const [one, two] = [wire.port.page(wire.origin('p1'), a), wire.port.page(wire.origin('p2'), b)]
    expect([one.pageId, two.pageId]).toEqual([null, null])
    await wire.connect()
    expect([one.pageId, two.pageId, wire.sockets.length]).toEqual(['p1', 'p2', 1])
    wire.push(stroke('p1', 11))
    expect([a.heard.map((e) => e.type), b.heard.map((e) => e.type)]).toEqual([[InkFeed.STROKE_ADDED], [InkFeed.STROKE_ADDED]])
    one.release()
    expect([wire.open, wire.sockets[0].closed]).toEqual([true, false])
    two.release()
    expect([wire.open, wire.sockets[0].closed, wire.feed.get(wire.uuid)]).toEqual([false, true, null])
    wire.port.page(wire.origin('p1'), listener())
    await settle()
    expect(wire.sockets.filter((s) => !s.closed)).toHaveLength(1)
  })

  it.each(NOTEBOOKS)('gives a link to a page of a notebook %s its facts, name and pages, and tells a holder that read them each time they change', async (_name, mounted) => {
    const wire = new NotebookWire(['p1', 'p2'])
    wire.notebook.name = 'Ideas'
    const mount = mounted ? await mountIn(wire) : null
    const [reader, other] = [listener(), listener()]
    const link = wire.port.page(wire.origin('p2'), reader)
    wire.port.page(wire.origin('p1'), other)
    if (!mounted) await wire.connect()
    const now = () => [link.notebookName, link.pages.map((p) => p.id + (p.name ? ':' + p.name : '')), reader.told]
    expect([link.facts, ...now()]).toEqual([wire.notebook.getMeta(), 'Ideas', ['p1', 'p2'], 0])
    const model = /** @type {any} */ (wire.feed.get(wire.uuid))
    const seen = []
    wire.push({ type: DocumentFrame.BLOCK_ATTRS_UPDATED, id: 'p2', attrs: { name: 'Kitchen' } })
    seen.push(now())
    wire.push({ type: DocumentFrame.BLOCK_ATTRS_UPDATED, id: 'p2', attrs: { status: 'DISPATCHED' } })
    seen.push(now())
    model.applyContainerUpdate({ uuid: wire.uuid, kind: InkConnections.NOTEBOOK_KIND, name: 'Kitchen notes', meta: wire.notebook.getMeta() })
    seen.push(now())
    wire.push({ type: DocumentFrame.REMOVE_BLOCK, id: 'p1' })
    seen.push(now())
    expect(seen).toEqual([
      ['Ideas', ['p1', 'p2:Kitchen'], 1],
      ['Ideas', ['p1', 'p2:Kitchen'], 1],
      ['Kitchen notes', ['p1', 'p2:Kitchen'], 2],
      ['Kitchen notes', ['p2:Kitchen'], 3],
    ])
    expect(other.told).toBe(0)
    link.release()
    model.applyContainerUpdate({ uuid: wire.uuid, kind: InkConnections.NOTEBOOK_KIND, name: 'Gone', meta: wire.notebook.getMeta() })
    expect([reader.told, link.notebookName, link.pages]).toEqual([3, '', []])
    if (mount) mount.close()
  })

  it.each(NOTEBOOKS)('gives a link to a page of a notebook %s the page\'s attrs, follows its transcript, its job\'s status and error, and asks the notebook to transcribe it', async (_name, mounted) => {
    const wire = new NotebookWire(['p1', 'p2'])
    const mount = mounted ? await mountIn(wire) : null
    const reader = listener()
    const link = wire.port.page(wire.origin('p2'), reader)
    if (!mounted) await wire.connect()
    const now = () => {
      const attrs = /** @type {any} */ (link.attrs)
      return [attrs.status, attrs.error, attrs.transcript.length, reader.told]
    }
    expect([link.notebook, link.canTranscribe(), ...now()]).toEqual([wire.uuid, true, 'COMPLETE', '', 0, 0])
    const seen = []
    for (const attrs of [
      { status: 'DISPATCHED' },
      { status: 'ERROR', error: 'The model failed.' },
      { status: 'COMPLETE', error: '', transcript: [{ kind: 'prose', attrs: { id: 't1', content: 'Buy milk' } }], transcript_key: 'k1' },
      { status: 'PENDING' },
    ]) {
      wire.push({ type: DocumentFrame.BLOCK_ATTRS_UPDATED, id: 'p2', attrs })
      seen.push(now())
    }
    wire.push({ type: DocumentFrame.BLOCK_ATTRS_UPDATED, id: 'p1', attrs: { status: 'DISPATCHED' } })
    seen.push(now())
    expect(seen).toEqual([
      ['DISPATCHED', '', 0, 1],
      ['ERROR', 'The model failed.', 0, 2],
      ['COMPLETE', '', 1, 3],
      ['PENDING', '', 1, 4],
      ['PENDING', '', 1, 4],
    ])
    const sock = wire.sockets[0]
    link.transcribe()
    expect(sock.sentOfType(DocumentFrame.RETRY_BLOCK_JOB).map((f) => [f.uuid, f.id])).toEqual([[wire.uuid, 'p2']])
    link.release()
    link.transcribe()
    expect([sock.sentOfType(DocumentFrame.RETRY_BLOCK_JOB).length, link.attrs, link.notebook, link.canTranscribe()]).toEqual([1, null, null, false])
    if (mount) mount.close()
  })

  it('answers a page of the notebook mounted in a tab at once, over that tab\'s connection, which no release closes', async () => {
    const wire = new NotebookWire(['p1'])
    const mount = await mountIn(wire)
    const heard = listener()
    const link = wire.port.page(wire.origin('p1'), heard)
    expect([link.pageId, wire.resolver.resolve.mock.calls.length, wire.sockets.length]).toEqual(['p1', 0, 1])
    wire.push(stroke('p1', 11))
    expect(heard.heard).toHaveLength(1)
    await expect(Promise.all([link.loadPage('p1'), wire.answerPages()])).resolves.toMatchObject([{ seq: 10 }, undefined])
    link.release()
    expect([wire.open, wire.sockets[0].closed]).toEqual([true, false])
    mount.close()
  })

  it('leaves nothing open for a release after the tab went, the page lost and heard no more', async () => {
    const wire = new NotebookWire(['p1'])
    const mount = await mountIn(wire)
    const heard = listener()
    const link = wire.port.page(wire.origin('p1'), heard)
    wire.port.drop(mount.provider)
    mount.close()
    expect(await settled(link.lost)).toBe(true)
    link.release()
    await settle()
    expect([wire.open, wire.sockets.length, wire.feed.get(wire.uuid), heard.heard]).toEqual([false, 1, null, []])
    await expect(link.loadPage('p1')).rejects.toThrow()
  })

  it('hands a connection it opened to a tab that mounts the notebook, and leaves that tab\'s to it', async () => {
    const wire = new NotebookWire(['p1'])
    const link = wire.port.page(wire.origin('p1'), listener())
    await wire.connect()
    const mount = new MountBinding(wire.uuid, wire.documents, wire.feed, InkConnections.NOTEBOOK_KIND,
      { lens: /** @type {any} */ (null), provider: InkProviderAdapter, channel: true, document: false })
    mount.openChannel({ onMessage: () => {} })
    wire.port.adopt(mount.provider)
    link.release()
    expect([wire.open, wire.sockets.filter((s) => !s.closed).length]).toEqual([true, 1])
  })

  it.each([
    ['its address resolves to nothing', (/** @type {NotebookWire} */ w) => { w.targets.clear() }, 0],
    ['its notebook does not hold the page', (/** @type {NotebookWire} */ w) => { w.notebook.removePage('p1') }, 1],
  ])('loses a page when %s, and keeps nothing open', async (_name, arrange, dialled) => {
    const wire = new NotebookWire(['p1'])
    arrange(wire)
    const link = wire.port.page(wire.origin('p1'), listener())
    if (dialled) await wire.connect()
    expect([await settled(link.lost), link.pageId, wire.open, wire.sockets.length]).toEqual([true, null, false, dialled])
    await expect(link.noteSyncing()).rejects.toThrow()
  })

  it('loses a page whose notebook is deleted while it is followed, and closes the connection', async () => {
    const wire = new NotebookWire(['p1'])
    const heard = listener()
    const link = wire.port.page(wire.origin('p1'), heard)
    await wire.connect()
    wire.port.deleted(wire.uuid)
    expect([await settled(link.lost), wire.open, link.facts]).toEqual([true, false, null])
    link.keepDrawing('p1', 'k', '<svg/>')
    expect(heard.heard).toEqual([])
  })

  it('ignores a mount that is not a notebook\'s', () => {
    const wire = new NotebookWire(['p1'])
    const note = { getUuid: () => wire.uuid, getOrder: () => [], getBlock: () => null }
    wire.port.adopt(note)
    const link = wire.port.page(wire.origin('p1'), listener())
    expect(link.pageId).toBeNull()
    expect(wire.resolver.resolve).toHaveBeenCalledOnce()
    link.release()
  })
})
