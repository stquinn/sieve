// @ts-check
// DraftPaste: the JS protocol peer for a paste into a draft. A TENANT of the
// workspace channel: it speaks `draft-paste` and claims `draft-pasted`.
//
// A draft is the client's own container, so Go places nothing in it: it builds
// the blocks the paste makes, as a note's paste would, and answers them for the
// host to place.
//
// It rides the workspace socket, never HTTP, because a `native` paste has Go
// read the user's clipboard, and the socket's origin allow-list and upgrade
// token are what keep that to the app's own page.

import { ContractViolation } from '../contract/sieve-block.js'
import { WorkspaceFrame } from '../generated/protocol.js'

/** @typedef {import('../lens/document-editor/prosemirror-editor.js').PastePayload} PastePayload */

/** A block as Go built it for a draft. @typedef {{id: string, kind: string, attrs: Record<string, any>}} DraftBlock */

const DRAFT_FRAMES = Object.freeze([WorkspaceFrame.DRAFT_PASTED])

/** A paste Go never answers settles empty, so it falls back to native. */
const DEFAULT_TIMEOUT_MS = 10000

export class DraftPaste {
  /** @type {import('./workspace-service.js').WorkspaceService} */ #workspace
  /** @type {Map<string, {settle: (blocks: DraftBlock[]) => void, timer: ReturnType<typeof setTimeout>}>} */
  #pending = new Map()
  /** @type {number} */ #timeoutMs

  /**
   * @param {import('./workspace-service.js').WorkspaceService} workspace
   * @param {{timeoutMs?: number}} [options]
   */
  constructor(workspace, options = {}) {
    if (!workspace || typeof workspace.send !== 'function' || typeof workspace.registerTenant !== 'function') {
      throw new ContractViolation('DraftPaste requires a WorkspaceService')
    }
    this.#workspace = workspace
    this.#timeoutMs = options.timeoutMs || DEFAULT_TIMEOUT_MS
    this.#workspace.registerTenant(this)
  }

  /** @returns {readonly string[]} */
  get frameTypes() { return DRAFT_FRAMES }

  /** @param {Record<string, any>} msg */
  onFrame(msg) {
    const cid = msg && msg.correlationId
    if (!cid) return
    this.#settle(cid, Array.isArray(msg.blocks) ? msg.blocks : [])
  }

  /**
   * Asks Go for the blocks a paste into a draft makes, any bytes they hold kept
   * as assets of `container`. Resolves with them in paste order, empty when the
   * paste makes none, the container is unknown or Go never answered. It NEVER
   * rejects.
   * @param {string} container
   * @param {PastePayload} payload
   * @returns {Promise<DraftBlock[]>}
   */
  build(container, payload) {
    if (!container) return Promise.resolve([])
    const cid = this.#workspace.newCorrelationId()
    return new Promise((settle) => {
      this.#pending.set(cid, {
        settle: settle,
        timer: setTimeout(() => this.#settle(cid, []), this.#timeoutMs),
      })
      this.#workspace.send({
        type: WorkspaceFrame.DRAFT_PASTE,
        correlationId: cid,
        container: container,
        items: (payload && payload.items) || [],
        native: !!(payload && payload.native),
      })
    })
  }

  /** @param {string} cid @param {DraftBlock[]} blocks */
  #settle(cid, blocks) {
    const entry = this.#pending.get(cid)
    if (!entry) return
    this.#pending.delete(cid)
    clearTimeout(entry.timer)
    entry.settle(blocks)
  }
}
