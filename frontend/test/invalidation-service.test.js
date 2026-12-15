// @ts-check
// invalidation-service.test.js — the workspace channel's push tenant: every
// server-INITIATED frame becomes a page-global DOM event, and a (re)connect
// declares every topic stale and the containers to be resynced.
import { describe, it, expect, beforeEach, vi } from 'vitest'
import { WorkspaceService } from '../src/static/shell/workspace-service.js'
import { InvalidationService } from '../src/static/shell/invalidation-service.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'

/** Every topic the contract names, in the order the resync fires them. */
const TOPICS = ['prompts', 'library', 'folders', 'assets', 'ink']

/** What a connect publishes: every topic stale, a session update of every part, then the containers' resync. */
const RESYNC = [...TOPICS.map((t) => 'sieve:invalidate-' + t), 'sieve:session-updated', InvalidationService.CONTAINERS_RESYNC]

class FakeWebSocket {
  /** @type {any} */ onopen = null
  /** @type {any} */ onmessage = null
  /** @type {any} */ onclose = null
  /** @type {any} */ onerror = null
  readyState = 1 // OPEN
  sent = []
  closed = false

  constructor(url) { this.url = url }

  send(data) { this.sent.push(JSON.parse(data)) }
  close() { this.closed = true; if (this.onclose) this.onclose() }
  /** Drives the socket to OPEN — the plane's connect fan-out rides this. */
  driveOpen() { if (this.onopen) this.onopen() }
  receive(msg) { if (this.onmessage) this.onmessage({ data: JSON.stringify(msg) }) }
}

describe('InvalidationService — the push tenant', () => {
  /** @type {FakeWebSocket[]} */ let sockets
  /** @type {WorkspaceService} */ let workspace
  /** @type {EventTarget} */ let target
  /** @type {Array<{name: string, detail: any}>} */ let seen

  beforeEach(() => {
    sockets = []
    workspace = new WorkspaceService({
      socketFactory: (url) => {
        const ws = new FakeWebSocket(url)
        sockets.push(ws)
        return /** @type {any} */ (ws)
      },
      wsUrl: () => 'ws://test/api/ws/workspace',
    })
    target = new EventTarget()
    seen = []
    // One listener per published name, so the assertions read the real contract
    // (a name htmx could subscribe to) rather than a wildcard nothing offers.
    for (const topic of TOPICS) {
      target.addEventListener('sieve:invalidate-' + topic,
        () => seen.push({ name: 'sieve:invalidate-' + topic, detail: null }))
    }
    target.addEventListener(InvalidationService.CONTAINERS_RESYNC,
      () => seen.push({ name: InvalidationService.CONTAINERS_RESYNC, detail: null }))
    target.addEventListener('sieve:jobs-changed',
      (e) => seen.push({ name: 'sieve:jobs-changed', detail: /** @type {CustomEvent} */ (e).detail }))
    target.addEventListener('sieve:container-deleted',
      (e) => seen.push({ name: 'sieve:container-deleted', detail: /** @type {CustomEvent} */ (e).detail }))
    target.addEventListener('sieve:session-updated',
      (e) => seen.push({ name: 'sieve:session-updated', detail: /** @type {CustomEvent} */ (e).detail }))
    target.addEventListener('sieve:container-updated',
      (e) => seen.push({ name: 'sieve:container-updated', detail: /** @type {CustomEvent} */ (e).detail }))
  })

  /** @returns {InvalidationService} a tenant published onto the recording target */
  const tenant = () => new InvalidationService(workspace, { target })

  it('refuses a construction without a WorkspaceService', () => {
    expect(() => new InvalidationService(/** @type {any} */ (null))).toThrow(ContractViolation)
    expect(() => new InvalidationService(/** @type {any} */ ({}))).toThrow(ContractViolation)
  })

  it('claims the five server-initiated words, and nothing else', () => {
    const t = tenant()
    expect(t.frameTypes).toEqual(['invalidate', 'jobs-changed', 'container-deleted', 'container-updated', 'session-updated'])
    // The claim is exclusive: a second tenant on either word is refused.
    expect(() => workspace.registerTenant({ frameTypes: ['invalidate'], onFrame: () => {} }))
      .toThrow(ContractViolation)
  })

  it('re-dispatches an invalidate frame as sieve:invalidate-{topic}', () => {
    tenant()
    workspace.open()
    sockets[0].receive({ type: 'invalidate', topic: 'folders' })
    sockets[0].receive({ type: 'invalidate', topic: 'prompts' })
    expect(seen.map((e) => e.name)).toEqual(['sieve:invalidate-folders', 'sieve:invalidate-prompts'])
  })

  it('re-dispatches jobs-changed with the snapshot as its detail', () => {
    tenant()
    workspace.open()
    const active = [{ id: 'j1', label: '/file' }]
    sockets[0].receive({ type: 'jobs-changed', active, queued: [] })
    expect(seen).toHaveLength(1)
    expect(seen[0].name).toBe('sieve:jobs-changed')
    expect(seen[0].detail).toEqual({ active, queued: [] })
  })

  it('normalises a jobs snapshot with lists missing — a consumer reads a length, never null', () => {
    tenant()
    workspace.open()
    sockets[0].receive({ type: 'jobs-changed' })
    expect(seen[0].detail).toEqual({ active: [], queued: [] })
  })

  it('re-dispatches container-deleted with the uuid and the kind as its detail', () => {
    tenant()
    workspace.open()
    sockets[0].receive({ type: 'container-deleted', uuid: 'doc-a', kind: 'note' })
    expect(seen).toEqual([{ name: 'sieve:container-deleted', detail: { uuid: 'doc-a', kind: 'note' } }])
  })

  it('ignores a container-deleted that names no uuid — there is nothing to reconcile', () => {
    tenant()
    workspace.open()
    expect(() => sockets[0].receive({ type: 'container-deleted' })).not.toThrow()
    expect(seen).toEqual([])
  })

  it.each([
    ['a notebook, whole',
      { uuid: 'nb-1', kind: 'digital-note', name: 'Kitchen', meta: { summary: 'Units.', note_title: 'Ideas' }, change: 'meta', edited: false },
      { uuid: 'nb-1', kind: 'digital-note', name: 'Kitchen', meta: { summary: 'Units.', note_title: 'Ideas' }, change: 'meta', edited: false }],
    ['a document edited and not yet saved',
      { uuid: 'doc-b', kind: 'note', name: 'Plans', meta: { uuid: 'doc-b', version: '7' }, change: 'content', edited: true },
      { uuid: 'doc-b', kind: 'note', name: 'Plans', meta: { uuid: 'doc-b', version: '7' }, change: 'content', edited: true }],
    ['a document saved',
      { uuid: 'doc-b', kind: 'note', name: 'Plans', meta: { uuid: 'doc-b', version: '8' }, change: 'state', edited: false },
      { uuid: 'doc-b', kind: 'note', name: 'Plans', meta: { uuid: 'doc-b', version: '8' }, change: 'state', edited: false }],
    // A frame that says nothing of whether the container is edited says it is not:
    // a holder replaces what it has, and has no other word to keep.
    ['a chat with no meta, and no word of its save state',
      { uuid: 'chat-1', kind: 'chat', name: 'Parser errors' },
      { uuid: 'chat-1', kind: 'chat', name: 'Parser errors', change: '', edited: false }],
    ['a container with no name',
      { uuid: 'doc-a', kind: 'buffer', name: '', meta: { uuid: 'doc-a' }, change: 'meta', edited: false },
      { uuid: 'doc-a', kind: 'buffer', name: '', meta: { uuid: 'doc-a' }, change: 'meta', edited: false }],
    ['a container just made',
      { uuid: 'chat-2', kind: 'chat', name: '', meta: { uuid: 'chat-2' }, change: 'meta', edited: false, created: true },
      { uuid: 'chat-2', kind: 'chat', name: '', meta: { uuid: 'chat-2' }, change: 'meta', edited: false, created: true }],
  ])('re-dispatches container-updated with the frame\'s fields as its detail: %s', (_, frame, detail) => {
    tenant()
    workspace.open()
    sockets[0].receive({ type: 'container-updated', ...frame })
    expect(seen).toEqual([{ name: 'sieve:container-updated', detail }])
  })

  it.each([
    ['a scroll', ['view']],
    ['tabs and panels', ['tabs', 'panels']],
    ['a write that changed nothing', []],
  ])('re-dispatches session-updated with the parts as its detail: %s', (_, parts) => {
    tenant()
    workspace.open()
    sockets[0].receive({ type: 'session-updated', parts })
    expect(seen).toEqual([{ name: 'sieve:session-updated', detail: { parts } }])
  })

  it('treats a session-updated with no parts as one that changed none', () => {
    tenant()
    workspace.open()
    sockets[0].receive({ type: 'session-updated' })
    expect(seen).toEqual([{ name: 'sieve:session-updated', detail: { parts: [] } }])
  })

  it('ignores a container-updated that names no uuid — nothing could hold it', () => {
    tenant()
    workspace.open()
    expect(() => sockets[0].receive({ type: 'container-updated', name: 'x' })).not.toThrow()
    expect(seen).toEqual([])
  })

  it('declares EVERY topic stale and the containers to resync when the socket connects', () => {
    tenant()
    workspace.open()
    sockets[0].driveOpen()
    expect(seen.map((e) => e.name)).toEqual(RESYNC)
  })

  it('resyncs again on every RECONNECT, because that is when it missed the most', () => {
    tenant()
    workspace.open()
    sockets[0].driveOpen()
    seen.length = 0
    // A reconnect is a fresh socket reaching OPEN — the same signal, no first-time flag.
    sockets[0].driveOpen()
    expect(seen.map((e) => e.name)).toEqual(RESYNC)
  })

  it('does NOT ask for jobs on connect — the server pushes that snapshot unprompted', () => {
    tenant()
    workspace.open()
    sockets[0].driveOpen()
    expect(sockets[0].sent).toEqual([])
    expect(seen.some((e) => e.name === 'sieve:jobs-changed')).toBe(false)
  })

  it('is told about the connect exactly ONCE, though it claims two frame words', () => {
    const t = tenant()
    const spy = vi.spyOn(t, 'onConnect')
    workspace.open()
    sockets[0].driveOpen()
    expect(spy).toHaveBeenCalledTimes(1)
    spy.mockRestore()
  })

  it('publishes an unknown topic rather than swallowing it (a Go build ahead of this one)', () => {
    tenant()
    workspace.open()
    const heard = []
    target.addEventListener('sieve:invalidate-newthing', () => heard.push('newthing'))
    sockets[0].receive({ type: 'invalidate', topic: 'newthing' })
    expect(heard).toEqual(['newthing'])
  })

  it('ignores an invalidate that names no topic', () => {
    tenant()
    workspace.open()
    expect(() => sockets[0].receive({ type: 'invalidate' })).not.toThrow()
    expect(seen).toEqual([])
  })
})
