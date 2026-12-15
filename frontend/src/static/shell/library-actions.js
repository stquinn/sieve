// @ts-check
import { RunningJobs } from './running-jobs.js'

/**
 * The bound library's methods (ServiceContext's `library`).
 * @typedef {Pick<import('./service-context.js').LibraryBindings, 'OpenLibrary' | 'CreateLibrary'>} ActionLibrary
 */

/**
 * The bound desktop's method a library action calls (ServiceContext's `desktop`).
 * @typedef {Pick<import('./service-context.js').DesktopBindings, 'ChooseDirectory'>} ActionDesktop
 */

/**
 * LibraryActions — opens another library, as an element Go rendered declares or
 * a menu command asks, by calling the bound library. The element carries what it
 * is as data and no script:
 *
 *  - `[data-action="open-library"]`, clicked: a directory is chosen, and the
 *    library in it opened.
 *  - `[data-action="create-library"]`, clicked: a directory is chosen, and the
 *    library made in it, or the one it holds, opened.
 *  - `form[data-action="create-library-at"]`, submitted: the library at the
 *    form's `path` field is opened, made there when the folder is empty or not
 *    there.
 *
 * Before a library is opened, the AI jobs running now are waited for and the
 * active editor's edits saved. Once one is open the page loads itself again,
 * whole, over it. The `library` topic is not that signal: it asks views to
 * refetch, and every connect publishes it. A library that does
 * not open is said in an alert, and the library open now stays as it was.
 *
 * It listens on its root by delegation.
 */
export class LibraryActions {
  static OPEN = 'open-library'
  static CREATE = 'create-library'
  static CREATE_AT = 'create-library-at'
  /** How long a save is given to land after it is sent, before the library changes. */
  static SAVE_SETTLE_MS = 300

  /** @type {Document} */ #root
  /** @type {ActionLibrary} */ #library
  /** @type {ActionDesktop} */ #desktop
  /** @type {() => Promise<unknown>} */ #flush
  /** @type {RunningJobs} */ #jobs
  /** @type {(e: Event) => void} */ #onClick
  /** @type {(e: Event) => void} */ #onSubmit
  /** @type {() => void} */ #reload

  /**
   * @param {Document} root the page the declaring elements are rendered in
   * @param {ActionLibrary} library
   * @param {ActionDesktop} desktop
   * @param {() => Promise<unknown>} flush saves the active editor's edits
   * @param {{readonly running: number}} jobs how many AI jobs run now
   * @param {() => void} [reload] loads the page again; `location.reload` by default
   */
  constructor(root, library, desktop, flush, jobs, reload = () => root.location.reload()) {
    this.#root = root
    this.#library = library
    this.#desktop = desktop
    this.#flush = flush
    this.#jobs = new RunningJobs(root, jobs)
    this.#onClick = (e) => this.#clicked(e)
    this.#onSubmit = (e) => this.#submitted(e)
    this.#reload = reload
  }

  /** Starts listening. @returns {this} */
  attach() {
    this.#root.addEventListener('click', this.#onClick)
    this.#root.addEventListener('submit', this.#onSubmit)
    return this
  }

  /** Stops listening. */
  detach() {
    this.#root.removeEventListener('click', this.#onClick)
    this.#root.removeEventListener('submit', this.#onSubmit)
  }

  /** Chooses a directory and opens the library in it. @returns {Promise<void>} */
  open() {
    return this.#chosen('Open a Sieve Library', (path) => this.#library.OpenLibrary(path))
  }

  /** Chooses a directory and opens the library made in it, or the one it holds. @returns {Promise<void>} */
  create() {
    return this.#chosen('Choose a Folder for the New Library', (path) => this.#library.CreateLibrary(path))
  }

  /** Opens the existing library at `path`. @param {string} path @returns {Promise<void>} */
  openAt(path) {
    return this.#switch(() => this.#library.OpenLibrary(path))
  }

  /** Opens the library at `path`, made there when the folder is empty or not there.
   *  @param {string} path @returns {Promise<void>} */
  createAt(path) {
    return this.#switch(() => this.#library.CreateLibrary(path))
  }

  /**
   * Asks for a directory titled `title` and, unless the chooser was cancelled,
   * opens it with `opening`.
   * @param {string} title @param {(path: string) => Promise<void>} opening
   * @returns {Promise<void>}
   */
  async #chosen(title, opening) {
    let path = ''
    try {
      path = await this.#desktop.ChooseDirectory(title)
    } catch (err) {
      console.error('[library] the directory chooser failed', err)
      return
    }
    if (path) await this.#switch(() => opening(path))
  }

  /**
   * Waits for the running jobs, saves, then runs `opening` and loads the page
   * again over the library it opened; a refusal is said and reloads nothing.
   * @param {() => Promise<void>} opening
   * @returns {Promise<void>}
   */
  async #switch(opening) {
    try {
      await this.#jobs.ended('Switching library…', 'Waiting for AI tasks to finish')
      await this.#flush()
      await new Promise((resolve) => setTimeout(resolve, LibraryActions.SAVE_SETTLE_MS))
      await opening()
      this.#reload()
    } catch (err) {
      console.error('[library] the library did not open', err)
      window.alert('Could not open that library:\n' + (err instanceof Error ? err.message : String(err)))
    } finally {
      this.#jobs.hide()
    }
  }

  /** @param {Event} e */
  #clicked(e) {
    const el = e.target instanceof Element ? e.target.closest('[data-action]') : null
    const action = el instanceof HTMLElement ? el.dataset.action : undefined
    if (action === LibraryActions.OPEN) { e.preventDefault(); this.open() }
    else if (action === LibraryActions.CREATE) { e.preventDefault(); this.create() }
  }

  /** @param {Event} e */
  #submitted(e) {
    const form = e.target instanceof HTMLFormElement && e.target.dataset.action === LibraryActions.CREATE_AT ? e.target : null
    if (!form) return
    e.preventDefault()
    const path = String(new FormData(form).get('path') || '').trim()
    if (path) this.createAt(path)
  }
}
