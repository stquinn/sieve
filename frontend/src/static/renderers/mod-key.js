// @ts-check
// The platform's command modifier: Command on a Mac, Control everywhere else.

export class ModKey {
  /** @returns {boolean} whether this platform's modifier is Command */
  static #mac() {
    return typeof navigator !== 'undefined' && !!navigator.platform && navigator.platform.includes('Mac')
  }

  /**
   * Whether `event` was made with the platform's modifier held.
   * @param {{metaKey?: boolean, ctrlKey?: boolean}|null|undefined} event
   * @returns {boolean}
   */
  static held(event) {
    if (!event) return false
    return !!(ModKey.#mac() ? event.metaKey : event.ctrlKey)
  }

  /** @returns {string} the modifier's name as a key hint shows it */
  static get label() { return ModKey.#mac() ? '⌘' : 'Ctrl' }
}
