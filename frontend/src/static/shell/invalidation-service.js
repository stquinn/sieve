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
import * as AppEvent from '../generated/bindings/events/index.js'

/**
 * @typedef {object} InvalidationServiceOptions
 * @property {EventTarget} [target]
 *   — where the events are published; defaults to `document`. Injected for tests.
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
   * @param {Pick<import('./desktop-bridge.js').DesktopBridge, 'on'>} events what the desktop app tells the page
   * @param {ListeningDesktop} desktop the bound desktop, told when the views listen
   * @param {InvalidationServiceOptions} [options]
   */
  constructor(events, desktop, options = {}) {
    if (!events || typeof events.on !== 'function') {
      throw new ContractViolation('InvalidationService requires the desktop app\'s events')
    }
    if (!desktop || typeof desktop.Listening !== 'function') {
      throw new ContractViolation('InvalidationService requires the bound desktop')
    }
    this.#desktop = desktop
    this.#target = options.target || document
    events.on(AppEvent.WorkspaceInvalidate, (invalidation) => this.#publishInvalidation(invalidation.topic))
    events.on(AppEvent.JobsChanged, (snapshot) => this.#publish('sieve:jobs-changed', snapshot))
    events.on(AppEvent.ContainerDeleted, (deleted) => this.#publish('sieve:container-deleted', deleted))
    events.on(AppEvent.ContainerUpdated, (update) => this.#publish('sieve:container-updated', update))
    events.on(AppEvent.SessionUpdated, (updated) => this.#publish('sieve:session-updated', updated))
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
    this.#publish('sieve:session-updated', { parts: InvalidationService.#words(SessionPart) })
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
   * Publishes `detail`, what the app told, as the DOM event `name`.
   * @param {string} name @param {object} detail
   */
  #publish(name, detail) {
    this.#target.dispatchEvent(new CustomEvent(name, { detail: detail, bubbles: true }))
  }
}
