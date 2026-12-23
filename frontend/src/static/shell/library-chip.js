// @ts-check
// library-chip.js — LibraryChip: the status bar's chip naming the library open
// now, which a click on switches.

import { Topic } from './service-context.js'
import { InvalidationService } from './invalidation-service.js'

/** What the chip reads of the library. @typedef {{LibraryName: () => Promise<string>}} NameSource */

/**
 * The chip painted into `host` (`.status-bar__lib`): `#library-chip`, carrying
 * `data-action="open-library"` (LibraryActions answers its click), showing the
 * name the bound library says, read again each time the library goes stale once
 * attached.
 */
export class LibraryChip {
  /** @type {HTMLElement} */ #host
  /** @type {NameSource} */ #library
  /** @type {EventTarget} */ #invalidations

  /**
   * @param {HTMLElement} host the element the chip is painted into
   * @param {NameSource} library the bound library
   * @param {EventTarget} invalidations where a topic's invalidation is published (InvalidationService)
   */
  constructor(host, library, invalidations) {
    this.#host = host
    this.#library = library
    this.#invalidations = invalidations
  }

  /** Reads the name again whenever the library goes stale. @returns {this} */
  attach() {
    this.#invalidations.addEventListener(InvalidationService.invalidationName(Topic.TopicLibrary), () => { this.read() })
    return this
  }

  /** Reads the library's name and paints it. @returns {Promise<void>} never rejects */
  read() {
    return Promise.resolve()
      .then(() => this.#library.LibraryName())
      .then((name) => {
        this.#host.innerHTML = '<span id="library-chip" class="status-chip status-chip--library" title="Current library — click to switch" data-action="open-library">' +
          '<span class="lib-dot"></span>' + LibraryChip.#escape(name) + '</span>'
      })
      .catch((err) => console.warn('[library] the name was not read', err))
  }

  /** @param {string} s @returns {string} */
  static #escape(s) {
    return String(s ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
  }
}
