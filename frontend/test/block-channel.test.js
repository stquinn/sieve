// @ts-check
// block-channel.test.js — the workspace socket's channel: its queue, its
// reconnect and its liveness, driven over FakeSockets on fake timers.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { FakeSocket } from './helpers/service-rig.js'
import { BlockChannel } from '../src/static/container/block-channel.js'
import { WorkspaceFrame } from '../src/static/generated/protocol.js'

/** A channel over FakeSockets, and what its delegate heard.
 *  @param {{open?: boolean}} [opts] whether its first socket opens at once (yes by default) */
function channelRig(opts = {}) {
  /** @type {any[]} */ const heard = []
  /** @type {string[]} */ const atOpen = []
  const channel = new BlockChannel(
    (url) => /** @type {any} */ (new FakeSocket(url)),
    () => 'ws://test/api/ws/workspace',
    {
      onMessage: (msg) => { heard.push(msg) },
      onOpen: () => { atOpen.push(FakeSocket.instances[FakeSocket.instances.length - 1].sentTypes().join(',')) },
    },
  )
  const sock = FakeSocket.instances[0]
  if (opts.open !== false) sock.driveOpen()
  return { channel, sock, heard, atOpen }
}

describe('BlockChannel', () => {
  beforeEach(() => FakeSocket.reset())
  afterEach(() => vi.useRealTimers())

  it('dials the URL it is given, and hands its delegate every frame but the pong', () => {
    const { sock, heard } = channelRig()
    expect(sock.url).toBe('ws://test/api/ws/workspace')
    sock.driveMessage({ type: 'invalidate', topic: 'library' })
    sock.driveMessage({ type: WorkspaceFrame.PONG })
    expect(heard).toEqual([{ type: 'invalidate', topic: 'library' }])
  })

  it('queues sends made before OPEN and sends them, in order, when it opens', () => {
    const { channel, sock } = channelRig({ open: false })
    channel.send({ type: 'first' })
    channel.send({ type: 'second' })
    expect(sock.sent).toEqual([])
    sock.driveOpen()
    expect(sock.sentTypes()).toEqual(['first', 'second'])
  })

  it('close closes the socket and suppresses the reconnect', () => {
    vi.useFakeTimers()
    const { channel, sock } = channelRig()
    channel.close()
    expect(sock.closed).toBe(true)
    vi.advanceTimersByTime(60000)
    expect(FakeSocket.instances.length).toBe(1)
  })

  it('reconnects after a backoff when the socket closes unasked', () => {
    vi.useFakeTimers()
    const { sock } = channelRig()
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    sock.close()
    expect(FakeSocket.instances.length).toBe(1)
    vi.advanceTimersByTime(1000)
    expect(FakeSocket.instances.length).toBe(2)
  })

  it('what was queued across a reconnect is sent in the order it was made, before onOpen', () => {
    vi.useFakeTimers()
    const { channel, sock, atOpen } = channelRig()
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    sock.close()
    channel.send({ type: 'first' })
    channel.send({ type: 'second' })
    vi.advanceTimersByTime(1000)
    const next = FakeSocket.instances[1]
    expect(next.sent).toEqual([])
    next.driveOpen()
    expect(next.sentTypes()).toEqual(['first', 'second'])
    expect(sock.sentTypes()).toEqual([])
    expect(atOpen).toEqual(['', 'first,second'])
  })

  it('close discards what was queued, and nothing is sent or opened after it', () => {
    vi.useFakeTimers()
    const { channel, sock } = channelRig({ open: false })
    channel.send({ type: 'first' })
    channel.close()
    sock.driveOpen()
    vi.advanceTimersByTime(60000)
    expect(sock.sent).toEqual([])
    expect(FakeSocket.instances.length).toBe(1)
  })

  it('a socket that answers its ping stays open, whatever the clock says', () => {
    vi.useFakeTimers()
    const { sock } = channelRig()
    vi.setSystemTime(Date.now() + 60 * 60 * 1000)
    vi.advanceTimersByTime(BlockChannel.PING_EVERY_MS)
    expect(sock.sentTypes()).toEqual([WorkspaceFrame.PING])
    sock.driveMessage({ type: WorkspaceFrame.PONG })
    vi.advanceTimersByTime(BlockChannel.PONG_WITHIN_MS * 2)
    expect(sock.closed).toBe(false)
    expect(FakeSocket.instances.length).toBe(1)
  })

  it('a ping that draws no pong is sent once more before anything is closed', () => {
    vi.useFakeTimers()
    const { sock } = channelRig()
    vi.advanceTimersByTime(BlockChannel.PING_EVERY_MS + BlockChannel.PONG_WITHIN_MS)
    expect(sock.sentTypes()).toEqual([WorkspaceFrame.PING, WorkspaceFrame.PING])
    expect(sock.closed).toBe(false)
    sock.driveMessage({ type: WorkspaceFrame.PONG })
    vi.advanceTimersByTime(BlockChannel.PONG_WITHIN_MS)
    expect(sock.closed).toBe(false)
  })

  it('a socket that answers neither ping is closed and replaced', () => {
    vi.useFakeTimers()
    const { sock } = channelRig()
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.advanceTimersByTime(BlockChannel.PING_EVERY_MS + 2 * BlockChannel.PONG_WITHIN_MS)
    expect(sock.closed).toBe(true)
    expect(FakeSocket.instances.length).toBe(1)
    vi.advanceTimersByTime(1000)
    expect(FakeSocket.instances.length).toBe(2)
  })
})
