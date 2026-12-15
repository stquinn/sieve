// @ts-check
// invalidation-service.js — InvalidationService: the workspace channel's push
// tenant. It claims the server-INITIATED frames `invalidate`, `jobs-changed`,
// `container-deleted`, `container-updated` and `session-updated`, and
// re-publishes each as a page-global DOM event on `document`, a container or
// session frame with its fields as the event's detail. DOM events rather than registered listeners because htmx views
// subscribe to these through `hx-trigger`, and htmx listens for real DOM events
// and nothing else; a view that lists one kind of container filters on the
// detail (`sieve:container-updated[detail.kind=='chat'&&detail.change!='content'] from:document`); a view of the session filters on
// `detail.parts` the same way.
// It re-dispatches; it never acts, and nothing here knows what a topic MEANS.

import { ContractViolation } from '../contract/sieve-block.js'
import { WorkspaceFrame, AllTopics, AllSessionParts } from '../generated/protocol.js'

const PUSH_FRAMES = Object.freeze([
  WorkspaceFrame.INVALIDATE,
  WorkspaceFrame.JOBS_CHANGED,
  WorkspaceFrame.CONTAINER_DELETED,
  WorkspaceFrame.CONTAINER_UPDATED,
  WorkspaceFrame.SESSION_UPDATED,
])

/**
 * Every subject the server can declare stale. A CLOSED list on both sides: a
 * topic no client knows is a view nothing refetches. It is also the list
 * onConnect resyncs.
 */
const TOPICS = AllTopics

/**
 * The jobs snapshot as it arrives, and as the `sieve:jobs-changed` detail carries
 * it. Both lists are always present — an absent one is not "no jobs".
 * @typedef {object} JobsSnapshot
 * @property {object[]} active  jobs a worker is running now
 * @property {object[]} queued  jobs waiting for a worker
 */

/**
 * @typedef {object} InvalidationServiceOptions
 * @property {EventTarget} [target]
 *   — where the events are published; defaults to `document`. Injected for tests.
 */

/**
 * What a session frame carries as the detail of its event.
 * @typedef {object} SessionUpdated
 * @property {string[]} parts  the parts of the session the write changed
 */

/**
 * What a container frame carries as the detail of its event.
 * @typedef {object} ContainerDeleted
 * @property {string} uuid
 * @property {string} kind
 */

export class InvalidationService {
  /**
   * The event published once on every connect, beside every topic: whatever the
   * container frames say may have changed while the socket was down. A view
   * that refetches on container events and on no topic triggers on it too.
   */
  static CONTAINERS_RESYNC = 'sieve:containers-resync'

  /** @type {import('./workspace-service.js').WorkspaceService} */ #workspace
  /** @type {EventTarget} */ #target

  /**
   * @param {import('./workspace-service.js').WorkspaceService} workspace
   * @param {InvalidationServiceOptions} [options]
   */
  constructor(workspace, options = {}) {
    if (!workspace || typeof workspace.registerTenant !== 'function') {
      throw new ContractViolation('InvalidationService requires a WorkspaceService')
    }
    this.#workspace = workspace
    this.#target = options.target || document
    // Register before any socket opens: the server pushes the jobs snapshot the
    // moment one connects, and an unclaimed frame is dropped.
    this.#workspace.registerTenant(this)
  }

  /** @returns {readonly string[]} */
  get frameTypes() { return PUSH_FRAMES }

  /** @param {Record<string, any>} msg */
  onFrame(msg) {
    if (msg.type === WorkspaceFrame.JOBS_CHANGED) {
      this.#publishJobs(msg)
      return
    }
    if (msg.type === WorkspaceFrame.CONTAINER_DELETED) {
      if (msg.uuid) this.#publishContainerDeleted({ uuid: String(msg.uuid), kind: String(msg.kind || '') })
      return
    }
    if (msg.type === WorkspaceFrame.CONTAINER_UPDATED) {
      if (msg.uuid) this.#publishContainerUpdated(msg)
      return
    }
    if (msg.type === WorkspaceFrame.SESSION_UPDATED) {
      this.#publishSessionUpdated(Array.isArray(msg.parts) ? msg.parts.map(String) : [])
      return
    }
    if (msg.topic) this.#publishInvalidation(String(msg.topic))
  }

  /**
   * Declares EVERY topic stale, once, publishes a session update naming every
   * part, and publishes CONTAINERS_RESYNC — the
   * client cannot know what it missed before the socket came up. The jobs
   * snapshot is deliberately not resynced here: the server sends one unprompted
   * on every connect.
   */
  onConnect() {
    for (const topic of TOPICS) this.#publishInvalidation(topic)
    this.#publishSessionUpdated([...AllSessionParts])
    this.#target.dispatchEvent(new CustomEvent(InvalidationService.CONTAINERS_RESYNC, { bubbles: true }))
  }

  /**
   * Publishes one topic as `sieve:invalidate-{topic}`, the topic in the event's
   * name and no detail.
   * @param {string} topic
   */
  #publishInvalidation(topic) {
    this.#target.dispatchEvent(new CustomEvent('sieve:invalidate-' + topic, { bubbles: true }))
  }

  /**
   * Publishes a session write as `sieve:session-updated`, detail = the parts it changed.
   * @param {string[]} parts
   */
  #publishSessionUpdated(parts) {
    /** @type {SessionUpdated} */
    const detail = { parts }
    this.#target.dispatchEvent(new CustomEvent('sieve:session-updated', { detail: detail, bubbles: true }))
  }

  /**
   * Publishes the job snapshot as `sieve:jobs-changed`, detail = the snapshot.
   * @param {Record<string, any>} msg
   */
  #publishJobs(msg) {
    /** @type {JobsSnapshot} */
    const detail = {
      active: Array.isArray(msg.active) ? msg.active : [],
      queued: Array.isArray(msg.queued) ? msg.queued : [],
    }
    this.#target.dispatchEvent(new CustomEvent('sieve:jobs-changed', { detail: detail, bubbles: true }))
  }

  /**
   * Publishes an accomplished deletion as `sieve:container-deleted`.
   * @param {ContainerDeleted} detail
   */
  #publishContainerDeleted(detail) {
    this.#target.dispatchEvent(new CustomEvent('sieve:container-deleted', { detail: detail, bubbles: true }))
  }

  /**
   * Publishes what a container now is as `sieve:container-updated`, detail = the
   * frame's fields.
   * @param {Record<string, any>} msg
   */
  #publishContainerUpdated(msg) {
    /** @type {import('../container/container-model.js').ContainerUpdate} */
    const detail = {
      uuid: String(msg.uuid),
      kind: String(msg.kind || ''),
      name: String(msg.name || ''),
      change: String(msg.change || ''),
      edited: msg.edited === true,
    }
    if (msg.meta && typeof msg.meta === 'object') detail.meta = msg.meta
    if (msg.created === true) detail.created = true
    this.#target.dispatchEvent(new CustomEvent('sieve:container-updated', { detail: detail, bubbles: true }))
  }
}
