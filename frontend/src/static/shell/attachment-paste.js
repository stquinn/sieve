// @ts-check
// AttachmentPaste: the JS protocol peer for the composer's paste. A TENANT of
// the workspace channel: it speaks `attach-paste` and claims `attach-pasted`.
//
// It rides the workspace socket, never HTTP, because a `native` paste has Go
// read the user's clipboard, and the socket's origin allow-list and upgrade
// token are what keep that to the app's own page.

import { ContractViolation } from '../contract/sieve-block.js'
import { WorkspaceFrame } from '../generated/protocol.js'

/** @typedef {import('../lens/document-editor/prosemirror-editor.js').PastePayload} PastePayload */

/** @typedef {import('./composer-attachments.js').HeldAsset} HeldAsset */

const ATTACH_FRAMES = Object.freeze([WorkspaceFrame.ATTACH_PASTED])

/** A paste Go never answers settles empty, so it falls back to native. */
const DEFAULT_TIMEOUT_MS = 10000

export class AttachmentPaste {
  /** @type {import('./workspace-service.js').WorkspaceService} */ #workspace
  /** @type {Map<string, {settle: (held: HeldAsset[]) => void, timer: ReturnType<typeof setTimeout>}>} */
  #pending = new Map()
  /** @type {number} */ #timeoutMs

  /**
   * @param {import('./workspace-service.js').WorkspaceService} workspace
   * @param {{timeoutMs?: number}} [options]
   */
  constructor(workspace, options = {}) {
    if (!workspace || typeof workspace.send !== 'function' || typeof workspace.registerTenant !== 'function') {
      throw new ContractViolation('AttachmentPaste requires a WorkspaceService')
    }
    this.#workspace = workspace
    this.#timeoutMs = options.timeoutMs || DEFAULT_TIMEOUT_MS
    this.#workspace.registerTenant(this)
  }

  /** @returns {readonly string[]} */
  get frameTypes() { return ATTACH_FRAMES }

  /** @param {Record<string, any>} msg */
  onFrame(msg) {
    const cid = msg && msg.correlationId
    if (!cid) return
    this.#settle(cid, Array.isArray(msg.attachments) ? msg.attachments : [])
  }

  /**
   * Asks Go to keep a paste's images as assets of `container`. Resolves with
   * what was kept, empty when nothing was an image, the container is unknown or
   * Go never answered. It NEVER rejects.
   * @param {string} container
   * @param {PastePayload} payload
   * @returns {Promise<HeldAsset[]>}
   */
  attach(container, payload) {
    if (!container) return Promise.resolve([])
    const cid = this.#workspace.newCorrelationId()
    return new Promise((settle) => {
      this.#pending.set(cid, {
        settle: settle,
        timer: setTimeout(() => this.#settle(cid, []), this.#timeoutMs),
      })
      this.#workspace.send({
        type: WorkspaceFrame.ATTACH_PASTE,
        correlationId: cid,
        container: container,
        entries: (payload && payload.entries) || [],
        native: !!(payload && payload.native),
      })
    })
  }

  /** @param {string} cid @param {HeldAsset[]} held */
  #settle(cid, held) {
    const entry = this.#pending.get(cid)
    if (!entry) return
    this.#pending.delete(cid)
    clearTimeout(entry.timer)
    entry.settle(held)
  }
}
