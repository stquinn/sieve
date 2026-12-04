// @ts-check

/**
 * The current moment as prose, in local time: what the `{now` macro inserts.
 *
 * | form | output (en-IE)        |
 * |------|-----------------------|
 * | `d`  | `04/12/2026`          |
 * | `t`  | `14:44`               |
 * | `dt` | `14:44 on 04/12/2026` |
 *
 * The date is the locale's short date; with no locale given it is the webview's
 * own, which follows the OS. The time is 24-hour `HH:MM`. Every part is read
 * through local getters, so the date is the local day even just before midnight.
 * Any form this class does not know formats as `d`.
 */
export class NowStamp {
  static FORMS = Object.freeze({ d: 'd', t: 't', dt: 'dt' })

  /** @type {() => Date} */ #clock
  /** @type {Intl.DateTimeFormat} */ #dateFormat

  /**
   * @param {object} [options]
   * @param {() => Date} [options.clock]  the source of "now"
   * @param {string} [options.locale]     a BCP 47 tag; undefined is the runtime's own
   */
  constructor({ clock = () => new Date(), locale = undefined } = {}) {
    this.#clock = clock
    this.#dateFormat = new Intl.DateTimeFormat(locale, { dateStyle: 'short' })
  }

  /**
   * @param {string} [form]  one of `NowStamp.FORMS`
   * @returns {string}
   */
  format(form) {
    const now = this.#clock()
    switch (form) {
      case NowStamp.FORMS.t: return this.#time(now)
      case NowStamp.FORMS.dt: return `${this.#time(now)} on ${this.#dateFormat.format(now)}`
      default: return this.#dateFormat.format(now)
    }
  }

  /** @param {Date} now @returns {string} */
  #time(now) {
    return `${String(now.getHours()).padStart(2, '0')}:${String(now.getMinutes()).padStart(2, '0')}`
  }
}
