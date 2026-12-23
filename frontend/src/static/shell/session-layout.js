// @ts-check
// session-layout.js — SessionLayout: the state element the stylesheets key the
// panels and the AI controls on, painted from the session and the settings.

import { Topic } from './service-context.js'
import { InvalidationService } from './invalidation-service.js'

/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').PagePanels} PagePanels */

/** What the layout reads of the workspace. @typedef {{PageSettings: () => Promise<{smart: boolean}>}} SettingsSource */

/**
 * The layout element `el` (`#session-layout`): `data-sidebar`, `data-meta`,
 * `data-toolbar`, `data-line-numbers` and `data-askpanel` are `on` or `off` as
 * the session's panels say (`paintPanels`), and `data-tier` is `smart` or `dumb`
 * as the settings say (`Smart`), read again each time the settings or the
 * library go stale once attached.
 */
export class SessionLayout {
  /** The topics whose invalidation makes the tier stale. */
  static #TIER_TOPICS = Object.freeze([Topic.TopicSettings, Topic.TopicLibrary])

  /** Each panel flag and the attribute that shows it. @type {ReadonlyArray<[keyof PagePanels, string]>} */
  static #FLAGS = Object.freeze([
    ['sidebar', 'sidebar'], ['meta', 'meta'], ['toolbar', 'toolbar'], ['lineNumbers', 'lineNumbers'], ['askPanel', 'askpanel'],
  ])

  /** @type {HTMLElement} */ #el
  /** @type {SettingsSource} */ #settings
  /** @type {EventTarget} */ #invalidations

  /**
   * @param {HTMLElement} el the layout element
   * @param {SettingsSource} settings the bound workspace, whose PageSettings say the tier
   * @param {EventTarget} invalidations where a topic's invalidation is published (InvalidationService)
   */
  constructor(el, settings, invalidations) {
    this.#el = el
    this.#settings = settings
    this.#invalidations = invalidations
  }

  /** Reads the tier again whenever the settings or the library go stale. @returns {this} */
  attach() {
    for (const topic of SessionLayout.#TIER_TOPICS) {
      this.#invalidations.addEventListener(InvalidationService.invalidationName(topic), () => { this.readTier() })
    }
    return this
  }

  /** Paints which panels `panels` shows. @param {PagePanels} panels */
  paintPanels(panels) {
    for (const [flag, attr] of SessionLayout.#FLAGS) this.#el.dataset[attr] = panels[flag] ? 'on' : 'off'
  }

  /** Reads the settings and paints the tier they say. @returns {Promise<void>} never rejects */
  readTier() {
    return Promise.resolve()
      .then(() => this.#settings.PageSettings())
      .then((settings) => { this.#el.dataset.tier = settings.smart ? 'smart' : 'dumb' })
      .catch((err) => console.warn('[layout] the tier was not read', err))
  }
}
