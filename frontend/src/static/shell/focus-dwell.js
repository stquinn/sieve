// @ts-check
// FocusDwell — counts the user's dwell on the document shown: one focus once it
// has been shown FIRST_MS, then one every EVERY_MS it stays shown, each only
// while the user has been active (a key, a pointer move, a scroll or a click)
// within IDLE_MS.

export class FocusDwell {
  static FIRST_MS = 30 * 1000
  static EVERY_MS = 5 * 60 * 1000
  static IDLE_MS = 3 * 60 * 1000

  /** @type {Document} */ #doc
  /** @type {(uuid: string) => void} */ #focus
  /** @type {() => number} */ #now
  /** @type {number} */ #lastActivity
  /** @type {string} */ #shown = ''
  /** @type {ReturnType<typeof setTimeout>|null} */ #first = null
  /** @type {ReturnType<typeof setInterval>|null} */ #every = null
  /** @type {boolean} whether it has stopped, after which it counts nothing */ #stopped = false

  /**
   * @param {Document} doc the page whose activity counts
   * @param {(uuid: string) => void} focus counts one focus on a container
   * @param {() => number} [now] the clock activity is stamped by, in ms
   */
  constructor(doc, focus, now = () => Date.now()) {
    this.#doc = doc
    this.#focus = focus
    this.#now = now
    this.#lastActivity = now()
  }

  /** Starts hearing the user's activity. @returns {this} */
  attach() {
    const active = () => { this.#lastActivity = this.#now() }
    // keydown is not passive: WebKitGTK ignores preventDefault in later handlers
    // of an event whose capture-phase listener is passive.
    this.#doc.addEventListener('keydown', active, { capture: true })
    for (const type of ['mousemove', 'scroll', 'click']) this.#doc.addEventListener(type, active, { passive: true, capture: true })
    return this
  }

  /**
   * Counts the dwell on `uuid` from now, ending the count on what was shown
   * before; '' ends it and counts nothing. Being shown is itself activity.
   * Once stopped it counts nothing.
   * @param {string} uuid
   */
  arm(uuid) {
    if (this.#first) clearTimeout(this.#first)
    if (this.#every) clearInterval(this.#every)
    this.#first = this.#every = null
    this.#shown = uuid
    if (!uuid || this.#stopped) return
    this.#lastActivity = this.#now()
    const dwell = () => {
      if (this.#shown === uuid && this.#now() - this.#lastActivity <= FocusDwell.IDLE_MS) this.#focus(uuid)
    }
    this.#first = setTimeout(dwell, FocusDwell.FIRST_MS)
    this.#every = setInterval(dwell, FocusDwell.EVERY_MS)
  }

  /** Ends the count for good: no focus is counted from now, whatever is armed. */
  stop() {
    this.#stopped = true
    this.arm('')
  }
}
