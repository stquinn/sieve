// @ts-check
// invalidation-service.js — InvalidationService: what the desktop app tells
// every view, re-published as page-global DOM events on `document`: a topic gone
// stale as `sieve:invalidate-{topic}`, the job snapshot as `sieve:jobs-changed`,
// a container gone as `sieve:container-deleted`, what a container now is as
// `sieve:container-updated` and a write of the session as
// `sieve:session-updated`, each with what the app told as the event's detail.
// DOM events rather than registered listeners because htmx views subscribe to
// these through `hx-trigger`, and htmx listens for real DOM events and nothing
// else; a view that lists one kind of container filters on the detail
// (`sieve:container-updated[detail.kind=='chat'&&detail.change!='content'] from:document`);
// a view of the session filters on `detail.parts` the same way.
// It re-dispatches; it never acts, and nothing here knows what a topic MEANS.

import { ContractViolation } from '../contract/sieve-block.js'
import { Topic, SessionPart } from './service-context.js'

/**
 * The jobs snapshot as the `sieve:jobs-changed` detail carries it. Both lists
 * are always present — an absent one is not "no jobs".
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
 * What a session update carries as the detail of its event.
 * @typedef {object} SessionUpdated
 * @property {string[]} parts  the parts of the session the write changed
 */

/**
 * What a deletion carries as the detail of its event.
 * @typedef {object} ContainerDeleted
 * @property {string} uuid
 * @property {string} kind
 */

/**
 * What the desktop app tells the page that this service re-publishes: the
 * DesktopBridge's subscriptions to it.
 * @typedef {Pick<import('./desktop-bridge.js').DesktopBridge,
 *   'onInvalidate' | 'onJobsChanged' | 'onContainerDeleted' | 'onContainerUpdated' | 'onSessionUpdated'>} ViewEvents
 */

/**
 * The bound desktop's call a page makes once its views listen.
 * @typedef {Pick<import('./service-context.js').DesktopBindings, 'Listening'>} ListeningDesktop
 */

export class InvalidationService {
  /**
   * The event published once, beside every topic, when the page's views begin
   * to listen (`resync`): whatever a container update says may have changed
   * before they did. A view that refetches on container events and on no topic
   * triggers on it too.
   */
  static CONTAINERS_RESYNC = 'sieve:containers-resync'

  /** @type {ListeningDesktop} */ #desktop
  /** @type {EventTarget} */ #target

  /**
   * Hears every event it re-publishes from now on.
   * @param {ViewEvents} events what the desktop app tells the page
   * @param {ListeningDesktop} desktop the bound desktop, told when the views listen
   * @param {InvalidationServiceOptions} [options]
   */
  constructor(events, desktop, options = {}) {
    if (!events || typeof events.onInvalidate !== 'function') {
      throw new ContractViolation('InvalidationService requires the desktop app\'s events')
    }
    if (!desktop || typeof desktop.Listening !== 'function') {
      throw new ContractViolation('InvalidationService requires the bound desktop')
    }
    this.#desktop = desktop
    this.#target = options.target || document
    events.onInvalidate((topic) => { if (topic) this.#publishInvalidation(String(topic)) })
    events.onJobsChanged((snapshot) => this.#publishJobs(snapshot))
    events.onContainerDeleted((deleted) => {
      if (deleted?.uuid) this.#publishContainerDeleted({ uuid: String(deleted.uuid), kind: String(deleted.kind || '') })
    })
    events.onContainerUpdated((update) => {
      if (update?.container?.uuid) this.#publishContainerUpdated(update)
    })
    events.onSessionUpdated((updated) => {
      this.#publishSessionUpdated(Array.isArray(updated?.parts) ? updated.parts.map(String) : [])
    })
  }

  /**
   * Called once the page's views listen: declares EVERY topic stale, publishes
   * a session update naming every part and publishes CONTAINERS_RESYNC — a view
   * cannot know what it missed before it listened — and then has the app tell
   * again what no view can ask for, the job snapshot and every edited container
   * (the bound desktop's `Listening`).
   * @returns {Promise<void>} settles once the app has been told; never rejects
   */
  resync() {
    for (const topic of InvalidationService.#words(Topic)) this.#publishInvalidation(topic)
    this.#publishSessionUpdated(InvalidationService.#words(SessionPart))
    this.#target.dispatchEvent(new CustomEvent(InvalidationService.CONTAINERS_RESYNC, { bubbles: true }))
    return this.#desktop.Listening().catch((err) => console.warn('[invalidation] the app was not told the page listens', err))
  }

  /**
   * Every value of a generated enum, its Go zero value left out.
   * @param {Record<string, string>} generated
   * @returns {string[]}
   */
  static #words(generated) {
    return Object.entries(generated).filter(([key]) => key !== '$zero').map(([, word]) => word)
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
   * @param {Record<string, any>} snapshot
   */
  #publishJobs(snapshot) {
    /** @type {JobsSnapshot} */
    const detail = {
      active: Array.isArray(snapshot?.active) ? snapshot.active : [],
      queued: Array.isArray(snapshot?.queued) ? snapshot.queued : [],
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
   * container's report with what changed, whether a save is owed it and
   * whether the write made it.
   * @param {import('./desktop-bridge.js').ContainerUpdated} update
   */
  #publishContainerUpdated(update) {
    const container = update.container
    /** @type {import('../container/container-model.js').ContainerUpdate} */
    const detail = {
      uuid: String(container.uuid),
      kind: String(container.kind || ''),
      name: String(container.name || ''),
      change: String(update.change || ''),
      edited: update.edited === true,
    }
    if (container.meta && typeof container.meta === 'object') detail.meta = container.meta
    if (update.created === true) detail.created = true
    this.#target.dispatchEvent(new CustomEvent('sieve:container-updated', { detail: detail, bubbles: true }))
  }
}
