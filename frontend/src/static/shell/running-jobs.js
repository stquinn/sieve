// @ts-check

/**
 * RunningJobs — waits for the AI jobs running now to end, showing the page's
 * pending overlay (`#pending-close-overlay`) with what is waiting while any
 * runs. A page without the overlay waits as well, showing nothing.
 */
export class RunningJobs {
  static POLL_MS = 500

  /** @type {Document} */ #doc
  /** @type {{readonly running: number}} */ #jobs

  /** @param {Document} doc the page the overlay is in
   *  @param {{readonly running: number}} jobs how many jobs run now */
  constructor(doc, jobs) {
    this.#doc = doc
    this.#jobs = jobs
  }

  /**
   * Resolves once no job runs. While one does, the overlay is shown with
   * `title` and `body`; it stays shown when this resolves.
   * @param {string} title @param {string} body
   * @returns {Promise<void>}
   */
  ended(title, body) {
    return new Promise((resolve) => {
      const check = () => {
        if (!(this.#jobs.running > 0)) { resolve(); return }
        this.#show(title, body)
        setTimeout(check, RunningJobs.POLL_MS)
      }
      check()
    })
  }

  /** Hides the overlay. */
  hide() {
    const overlay = this.#overlay()
    if (overlay) overlay.style.display = 'none'
  }

  /** @param {string} title @param {string} body */
  #show(title, body) {
    const overlay = this.#overlay()
    if (!overlay) return
    overlay.style.display = 'flex'
    const heading = overlay.querySelector('.pending-close-title')
    const text = overlay.querySelector('.pending-close-body')
    if (heading) heading.textContent = title
    if (text) text.textContent = body
  }

  /** @returns {HTMLElement|null} */
  #overlay() { return this.#doc.getElementById('pending-close-overlay') }
}
