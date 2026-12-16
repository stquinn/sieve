// @ts-check
// invalidation-service.js — InvalidationService: what the desktop app tells
// every view, re-published as page-global DOM events on `document`: a topic gone
// stale as `sieve:invalidate-{topic}`, and each event of REPUBLISHED as
// `sieve:{its name, ':' read as '-'}` (`jobs:changed` as `sieve:jobs-changed`)
// with what the app told as the event's detail.
// DOM events rather than registered listeners because htmx views subscribe to
// these through `hx-trigger`, and htmx listens for real DOM events and nothing
// else; a view that lists one kind of container filters on the detail
// (`sieve:container-updated[detail.kind=='chat'] from:document`);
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

  /**
   * The app's events every view may hear, each re-published under the DOM name
   * `domName` gives it.
   * @type {readonly string[]}
   */
  static REPUBLISHED = Object.freeze([
    AppEvent.JobsChanged, AppEvent.ContainerDeleted, AppEvent.ContainerUpdated, AppEvent.SessionUpdated, AppEvent.DocumentSaveState,
  ])

  /**
   * The DOM event an app event of REPUBLISHED is re-published as.
   * @param {string} appEvent
   * @returns {string}
   */
  static domName(appEvent) { return 'sieve:' + appEvent.replace(':', '-') }

  /**
   * The DOM event the invalidation of `topic` is published as.
   * @param {string} topic
   * @returns {string}
   */
  static invalidationName(topic) { return 'sieve:invalidate-' + topic }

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
    for (const appEvent of InvalidationService.REPUBLISHED) {
      const name = InvalidationService.domName(appEvent)
      events.on(appEvent, (detail) => this.#publish(name, detail))
    }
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
    this.#publish(InvalidationService.domName(AppEvent.SessionUpdated), { parts: InvalidationService.#words(SessionPart) })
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
    this.#target.dispatchEvent(new CustomEvent(InvalidationService.invalidationName(topic), { bubbles: true }))
  }

  /**
   * Publishes `detail`, what the app told, as the DOM event `name`.
   * @param {string} name @param {object} detail
   */
  #publish(name, detail) {
    this.#target.dispatchEvent(new CustomEvent(name, { detail: detail, bubbles: true }))
  }
}
