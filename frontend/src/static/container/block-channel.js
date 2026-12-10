// @ts-check
// BlockChannel: one document's live wire — the socket, its pending queue, awaiters,
// timers and reconnect state.
// Transport contract:
// - A frame sent while the socket is not OPEN is queued, and the queue is sent, in
//   order, when a socket next opens, before the delegate's onOpen. A reconnect keeps
//   the queue and the awaiters; only close() discards them.
// - A socket that ends is replaced after a backoff of 1s doubling to 30s. close()
//   ends the channel: nothing reconnects after it.
// - Liveness is asked, never inferred from the clock. Every 15s the channel sends a
//   ping and waits 10s for its pong; a ping that drew none is sent once more, and
//   only when that draws none either is the socket closed and replaced. A clock that
//   jumps, as it does across a suspend, closes nothing.
// - A reply is consumed by the awaiter of its opId; one that arrives after its
//   awaiter gave up (5s, or the call's own timeoutMs) is dropped.

import { DocumentFrame } from '../generated/protocol.js'

/**
 * @typedef {object} ChannelDelegate  the per-document inbound router (the live editor)
 * @property {(msg: Record<string, any>) => void} onMessage  every routed frame the transport does not settle itself
 * @property {() => void} [onOpen]  the socket reached OPEN — fires on the FIRST connect and on every reconnect alike, because a consumer that resyncs cannot tell the two apart and must not try
 */

// WebSocket.readyState OPEN, fixed at 1 by the WHATWG spec. Referenced directly
// so this module does not depend on a global `WebSocket` (absent in the test env).
const WS_OPEN = 1

export class BlockChannel {
  /** How often the channel asks its socket whether it is alive. */
  static PING_EVERY_MS = 15000
  /** How long a ping waits for its pong. */
  static PONG_WITHIN_MS = 10000

  /** @type {(url: string) => WebSocket} */ #socketFactory
  /** @type {() => string} */ #wsUrl
  /** @type {ChannelDelegate} */ #delegate
  /** @type {(msg: Record<string, any>) => void} the wire owner's inbound hook (ContainerTransport): EVERY routed frame, not just the ones a surface applies */ #observeInbound

  /** @type {WebSocket|null} */ #ws = null
  /** @type {string[]} JSON strings queued while no socket is OPEN */ #pending = []
  /** @type {Map<string, (msg: Record<string, any>) => void>} opId → the reply settler */ #awaiters = new Map()
  /** @type {ReturnType<typeof setTimeout>|null} */ #reconnectTimer = null
  /** @type {ReturnType<typeof setInterval>|null} */ #pingInterval = null
  /** @type {ReturnType<typeof setTimeout>|null} runs while a ping waits for its pong */ #pongTimer = null
  /** @type {boolean} the ping now waiting is the second, sent because the first drew no pong */ #askedAgain = false
  /** @type {number} exponential-backoff delay, doubles per attempt, cap 30s */ #reconnectDelay = 1000

  /**
   * @param {(url: string) => WebSocket} socketFactory
   * @param {() => string} wsUrl
   * @param {ChannelDelegate} delegate
   * @param {(msg: Record<string, any>) => void} observeInbound
   */
  constructor(socketFactory, wsUrl, delegate, observeInbound) {
    this.#socketFactory = socketFactory
    this.#wsUrl = wsUrl
    this.#delegate = delegate
    this.#observeInbound = observeInbound
    this.#open()
  }

  get delegate() { return this.#delegate }

  /** Opens a socket in place of the one held, keeping the queue and the awaiters. */
  #open() {
    this.#dropSocket()

    const ws = this.#socketFactory(this.#wsUrl())
    this.#ws = ws

    ws.onopen = () => {
      console.log('[editor] ws connected')
      this.#reconnectDelay = 1000

      const queued = this.#pending
      this.#pending = []
      queued.forEach((m) => ws.send(m))

      // AFTER the queue: a queued request is older than this connection, so it
      // must not be overtaken by whatever the open hook sends.
      if (this.#delegate.onOpen) this.#delegate.onOpen()

      this.#pingInterval = setInterval(() => this.#ask(), BlockChannel.PING_EVERY_MS)
    }

    ws.onmessage = (event) => this.#handleMessage(event)

    ws.onclose = () => {
      console.warn('[editor] ws closed. Reconnecting in ' + this.#reconnectDelay + 'ms...')
      this.#lost()
    }

    ws.onerror = (err) => { console.error('[editor] ws error', err) }
  }

  /** Ends the channel: the socket is closed, nothing reconnects, and what was queued or awaited is discarded. */
  close() {
    this.#dropSocket()
    this.#pending = []
    this.#awaiters.clear()
  }

  /** Stops every timer and closes the socket held, without its close being heard as a loss. */
  #dropSocket() {
    if (this.#reconnectTimer) { clearTimeout(this.#reconnectTimer); this.#reconnectTimer = null }
    this.#stopAsking()
    if (this.#ws) {
      this.#ws.onclose = null
      this.#ws.close()
      this.#ws = null
    }
  }

  /** The socket is gone: a new one opens after the backoff. */
  #lost() {
    this.#stopAsking()
    if (this.#reconnectTimer) clearTimeout(this.#reconnectTimer)
    this.#reconnectTimer = setTimeout(() => {
      this.#reconnectDelay = Math.min(this.#reconnectDelay * 2, 30000)
      this.#open()
    }, this.#reconnectDelay)
  }

  #stopAsking() {
    if (this.#pingInterval) { clearInterval(this.#pingInterval); this.#pingInterval = null }
    if (this.#pongTimer) { clearTimeout(this.#pongTimer); this.#pongTimer = null }
    this.#askedAgain = false
  }

  /** Asks the socket whether it is alive, unless a ping is already waiting for its pong. */
  #ask() {
    if (this.#pongTimer) return
    this.#ping()
  }

  /** Sends a ping and starts the wait for its pong. */
  #ping() {
    if (!this.#ws || this.#ws.readyState !== WS_OPEN) return
    this.#ws.send(JSON.stringify({ type: DocumentFrame.PING }))
    this.#pongTimer = setTimeout(() => this.#unanswered(), BlockChannel.PONG_WITHIN_MS)
  }

  /** A ping drew no pong in time: it is sent once more, and a second silence ends the socket. */
  #unanswered() {
    this.#pongTimer = null
    if (!this.#askedAgain) {
      this.#askedAgain = true
      this.#ping()
      return
    }
    console.warn('[editor] ws: two pings unanswered, reconnecting')
    const ws = this.#ws
    if (ws) {
      ws.onclose = null
      ws.close()
    }
    this.#lost()
  }

  /** @param {{data?: string}} event */
  #handleMessage(event) {
    const msg = JSON.parse(event.data || '{}')
    if (msg.type === DocumentFrame.PONG) {
      if (this.#pongTimer) { clearTimeout(this.#pongTimer); this.#pongTimer = null }
      this.#askedAgain = false
      return
    }
    if (msg.opId !== undefined) {
      const settle = this.#awaiters.get(msg.opId)
      if (settle) {
        this.#awaiters.delete(msg.opId)
        settle(msg)
      }
      return
    }

    // The observer runs FIRST and sees EVERY routed frame: it feeds the container's
    // follower model, which is what every mounted lens reads. The delegate is what
    // is left over — traffic that is nobody's document truth, such as a server error.
    this.#observeInbound(msg)
    this.#delegate.onMessage(msg)
  }

  /**
   * Sends msg on the open socket, or queues it for the next one that opens.
   * @param {Record<string, any>} msg
   */
  send(msg) {
    const data = JSON.stringify(msg)
    if (this.#ws && this.#ws.readyState === WS_OPEN) {
      this.#ws.send(data)
    } else {
      this.#pending.push(data)
    }
  }

  /**
   * @param {string} opId @param {Record<string, any>} msg @param {string} [label]
   * @param {number} [timeoutMs] per-call ceiling; defaults to the standard 5s.
   *   A caller whose server-side counterpart can legitimately run past 5s (e.g.
   *   document-service's paste verbs — Go's paste path downloads images
   *   synchronously) must raise this, or the ack outlives the awaiter.
   */
  awaitReply(opId, msg, label, timeoutMs) {
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.#awaiters.delete(opId)
        reject(new Error('ws timeout: ' + (label || opId)))
      }, timeoutMs || 5000)
      this.#awaiters.set(opId, (m) => { clearTimeout(timer); resolve(m) })
      this.send(Object.assign({}, msg, { opId: opId }))
    })
  }

  /**
   * @param {string} opId @param {Record<string, any>} msg @param {string} [label]
   * @param {number} [timeoutMs] per-call ceiling; defaults to the standard 5s (see awaitReply).
   */
  awaitAck(opId, msg, label, timeoutMs) {
    return new Promise((resolve) => {
      const timer = setTimeout(() => {
        this.#awaiters.delete(opId)
        resolve({ ok: false, error: 'ws timeout: ' + (label || opId) })
      }, timeoutMs || 5000)
      this.#awaiters.set(opId, (m) => { clearTimeout(timer); resolve({ ok: m.ok === true, error: m.error }) })
      this.send(Object.assign({}, msg, { opId: opId }))
    })
  }
}
