// @ts-check
// workspace-service.test.js — the workspace-channel wire owner.
// Multi-tenancy on ONE socket: what Go pushes has more than one tenant, so the
// socket belongs to the plane rather than to any one of them.
import { describe, it, expect, beforeEach, vi } from 'vitest'
import { WorkspaceService } from '../src/static/shell/workspace-service.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'

class FakeWebSocket {
  /** @type {any} */ onopen = null
  /** @type {any} */ onmessage = null
  /** @type {any} */ onclose = null
  /** @type {any} */ onerror = null
  readyState = 1 // OPEN
  sent = []
  closed = false

  constructor(url) {
    this.url = url
    setTimeout(() => { if (this.onopen) this.onopen() }, 0)
  }

  send(data) { this.sent.push(JSON.parse(data)) }
  close() { this.closed = true; if (this.onclose) this.onclose() }
  receive(msg) { if (this.onmessage) this.onmessage({ data: JSON.stringify(msg) }) }
}

/**
 * A minimal tenant: declares its frame vocabulary, records what it is handed.
 * @param {string[]} frameTypes
 */
function fakeTenant(frameTypes) {
  return {
    frameTypes: frameTypes,
    received: /** @type {any[]} */ ([]),
    /** @param {Record<string, any>} frame */
    onFrame(frame) { this.received.push(frame) },
  }
}

describe('WorkspaceService — the workspace-channel wire owner', () => {
  /** @type {FakeWebSocket[]} */ let sockets
  /** @type {WorkspaceService} */ let service

  beforeEach(() => {
    sockets = []
    service = new WorkspaceService({
      socketFactory: (url) => {
        const ws = new FakeWebSocket(url)
        sockets.push(ws)
        return /** @type {any} */ (ws)
      },
      wsUrl: () => 'ws://test/api/ws/workspace',
    })
  })

  /** @returns {FakeWebSocket} the live socket (fails loudly if there is not exactly one) */
  const liveSocket = () => {
    expect(sockets.length).toBe(1)
    return sockets[0]
  }

  it('routes each inbound frame to the tenant that claims its type — and only that one', async () => {
    const invalidations = fakeTenant(['invalidate'])
    const drawings = fakeTenant(['ink-draw-page'])
    service.registerTenant(invalidations)
    service.registerTenant(drawings)
    service.open()
    await new Promise((r) => setTimeout(r, 10))

    liveSocket().receive({ type: 'invalidate', correlationId: 'c-1', status: 'PENDING' })
    liveSocket().receive({ type: 'ink-draw-page', correlationId: 'c-2', candidates: [] })

    expect(invalidations.received.map((f) => f.correlationId)).toEqual(['c-1'])
    expect(drawings.received.map((f) => f.correlationId)).toEqual(['c-2'])
  })

  it('drops a frame no tenant claims without throwing', async () => {
    const invalidations = fakeTenant(['invalidate'])
    service.registerTenant(invalidations)
    service.open()
    await new Promise((r) => setTimeout(r, 10))

    expect(() => liveSocket().receive({ type: 'unclaimed-frame', correlationId: 'c-9' })).not.toThrow()
    expect(invalidations.received).toEqual([])
  })

  it('drops an inbound frame with no type at all without throwing', async () => {
    service.registerTenant(fakeTenant(['invalidate']))
    service.open()
    await new Promise((r) => setTimeout(r, 10))

    expect(() => liveSocket().receive({ correlationId: 'c-9' })).not.toThrow()
  })

  it('keeps ONE socket for many tenants — repeated open() never opens a second', async () => {
    service.registerTenant(fakeTenant(['invalidate']))
    service.open()
    service.registerTenant(fakeTenant(['ink-draw-page']))
    service.open()
    await new Promise((r) => setTimeout(r, 10))

    expect(sockets.length).toBe(1)
  })

  it('rejects a second tenant claiming a frame type already claimed', () => {
    service.registerTenant(fakeTenant(['invalidate']))
    expect(() => service.registerTenant(fakeTenant(['invalidate', 'ink-draw-page'])))
      .toThrow(ContractViolation)
  })

  it('rejects a tenant that declares no frame types or no onFrame', () => {
    expect(() => service.registerTenant(/** @type {any} */ ({ frameTypes: [], onFrame: () => {} })))
      .toThrow(ContractViolation)
    expect(() => service.registerTenant(/** @type {any} */ ({ frameTypes: ['x'] })))
      .toThrow(ContractViolation)
  })

  it('unregisters a tenant, freeing its frame types for a later claim', async () => {
    const first = fakeTenant(['invalidate'])
    const unregister = service.registerTenant(first)
    service.open()
    await new Promise((r) => setTimeout(r, 10))

    unregister()
    liveSocket().receive({ type: 'invalidate', correlationId: 'c-1' })
    expect(first.received).toEqual([])

    const second = fakeTenant(['invalidate'])
    expect(() => service.registerTenant(second)).not.toThrow()
    liveSocket().receive({ type: 'invalidate', correlationId: 'c-2' })
    expect(second.received.length).toBe(1)
  })

  it('isolates a throwing tenant — the wire survives and siblings keep receiving', async () => {
    const spy = vi.spyOn(console, 'error').mockImplementation(() => {})
    const bad = {
      frameTypes: ['invalidate'],
      onFrame() { throw new Error('tenant exploded') },
    }
    const good = fakeTenant(['ink-draw-page'])
    service.registerTenant(bad)
    service.registerTenant(good)
    service.open()
    await new Promise((r) => setTimeout(r, 10))

    expect(() => liveSocket().receive({ type: 'invalidate' })).not.toThrow()
    liveSocket().receive({ type: 'ink-draw-page', correlationId: 'c-2' })
    expect(good.received.length).toBe(1)
    spy.mockRestore()
  })

  it('tells every interested tenant the socket is up, and each of them exactly once', async () => {
    const both = Object.assign(fakeTenant(['invalidate', 'jobs-changed']), { connects: 0, onConnect() { this.connects++ } })
    const uninterested = fakeTenant(['ink-draw-page']) // declares no onConnect
    service.registerTenant(both)
    service.registerTenant(uninterested)
    service.open()
    await new Promise((r) => setTimeout(r, 10))

    // Two claimed words, ONE announcement — the table keys on words, not tenants.
    expect(both.connects).toBe(1)
    expect(() => liveSocket().receive({ type: 'ink-draw-page' })).not.toThrow()
  })

  it('isolates a tenant that throws on connect — its siblings are still told', async () => {
    const spy = vi.spyOn(console, 'error').mockImplementation(() => {})
    const bad = { frameTypes: ['invalidate'], onFrame: () => {}, onConnect() { throw new Error('resync exploded') } }
    const good = Object.assign(fakeTenant(['ink-draw-page']), { connects: 0, onConnect() { this.connects++ } })
    service.registerTenant(bad)
    service.registerTenant(good)
    service.open()
    await new Promise((r) => setTimeout(r, 10))

    expect(good.connects).toBe(1)
    spy.mockRestore()
  })

  it('close() tears the socket down; tenants outlive it and a later open re-opens', async () => {
    const invalidations = fakeTenant(['invalidate'])
    service.registerTenant(invalidations)
    service.open()
    await new Promise((r) => setTimeout(r, 10))
    const first = liveSocket()

    service.close()
    expect(first.closed).toBe(true)

    // Registrations are plane-level, not socket-level: the tenant is still
    // routed on the replacement wire.
    service.open()
    await new Promise((r) => setTimeout(r, 10))
    expect(sockets.length).toBe(2)
    sockets[1].receive({ type: 'invalidate', correlationId: 'c-1' })
    expect(invalidations.received.length).toBe(1)
  })
})
