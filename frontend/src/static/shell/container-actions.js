// @ts-check

/**
 * The bound workspace's methods a container action calls (ServiceContext's `workspace`).
 * @typedef {Pick<import('./service-context.js').WorkspaceBindings, 'Rename' | 'Delete' | 'NameNow'>} ActionWorkspace
 */

/**
 * What a container action asks of the workspace's tabs.
 * @typedef {object} ActionTabs
 * @property {(uuid: string) => Promise<unknown>} closeIfOpen closes the
 *   container's tab when one is open, and resolves once the strip has settled
 * @property {(uuid: string, version: number) => Promise<unknown>} restore makes
 *   a stored version of the document its content again and shows it as loaded
 */

/**
 * ContainerActions — does to a container what an element Go rendered declares,
 * by calling the bound workspace. The element carries what it is as data and no
 * script:
 *
 *  - `form[data-action="rename"][data-uuid]`, submitted: the container is renamed
 *    to the form's `name` field.
 *  - `form[data-action="delete"][data-uuid]`, submitted: the container's tab is
 *    closed when one is open, and then the container is deleted.
 *  - `form[data-action="restore"][data-uuid][data-version]`, submitted: the
 *    document's stored version `data-version` is made its content again.
 *  - `[data-action="name-now"][data-uuid]`, clicked: the container is named now.
 *    `data-name`, when given, is what it is called, and `data-failure` what is
 *    said of a refusal that gives no words.
 *
 * A submitted form closes the dialog it sits in. What came of naming is shown
 * in the `[data-action-status]` element beside the clicked one when there is
 * one, and said in the status bar (`sieve:status-message`) otherwise; a rename,
 * a delete or a restore that fails is said in the status bar.
 *
 * It listens on its root by delegation. A click is heard in the capture phase,
 * so an element that stops its own click from propagating, as a context menu's
 * item does, still acts.
 */
export class ContainerActions {
  static RENAME = 'rename'
  static DELETE = 'delete'
  static NAME_NOW = 'name-now'
  static RESTORE = 'restore'

  /** The actions a submitted form declares. */
  static #SUBMITTED = Object.freeze([ContainerActions.RENAME, ContainerActions.DELETE, ContainerActions.RESTORE])

  /** @type {EventTarget} */ #root
  /** @type {ActionWorkspace} */ #workspace
  /** @type {ActionTabs} */ #tabs
  /** @type {(e: Event) => void} */ #onSubmit
  /** @type {(e: Event) => void} */ #onClick

  /**
   * @param {EventTarget} root where the declaring elements are rendered; `document` in the app
   * @param {ActionWorkspace} workspace
   * @param {ActionTabs} tabs
   */
  constructor(root, workspace, tabs) {
    this.#root = root
    this.#workspace = workspace
    this.#tabs = tabs
    this.#onSubmit = (e) => this.#submitted(e)
    this.#onClick = (e) => this.#clicked(e)
  }

  /** Starts listening. @returns {this} */
  attach() {
    this.#root.addEventListener('submit', this.#onSubmit)
    this.#root.addEventListener('click', this.#onClick, true)
    return this
  }

  /** Stops listening. */
  detach() {
    this.#root.removeEventListener('submit', this.#onSubmit)
    this.#root.removeEventListener('click', this.#onClick, true)
  }

  /** @param {Event} e */
  #submitted(e) {
    const form = /** @type {HTMLFormElement|null} */ (e.target instanceof Element ? e.target.closest('form[data-action]') : null)
    const uuid = form?.dataset.uuid
    const action = form?.dataset.action
    if (!form || !uuid || !ContainerActions.#SUBMITTED.includes(action || '')) return
    e.preventDefault()
    form.closest('dialog')?.close()
    if (action === ContainerActions.RENAME) {
      const field = /** @type {HTMLInputElement|null} */ (form.elements.namedItem('name'))
      this.#workspace.Rename(uuid, field ? field.value : '').catch((err) => this.#say(this.#words(err), true))
    } else if (action === ContainerActions.RESTORE) {
      this.#tabs.restore(uuid, Number(form.dataset.version)).catch((err) => this.#say(this.#words(err), true))
    } else {
      this.#delete(uuid)
    }
  }

  /** @param {string} uuid @returns {Promise<void>} */
  async #delete(uuid) {
    try {
      await this.#tabs.closeIfOpen(uuid)
      await this.#workspace.Delete(uuid)
    } catch (err) {
      this.#say(this.#words(err), true)
    }
  }

  /** @param {Event} e */
  #clicked(e) {
    const el = /** @type {HTMLElement|null} */ (e.target instanceof Element ? e.target.closest('[data-action]') : null)
    const uuid = el?.dataset.uuid
    if (!el || !uuid || el.dataset.action !== ContainerActions.NAME_NOW) return
    const status = /** @type {HTMLElement|null} */ (el.parentElement?.querySelector('[data-action-status]') ?? null)
    const naming = el.dataset.name ? 'Naming ' + el.dataset.name + '…' : 'Naming…'
    this.#workspace.NameNow(uuid).then(
      () => this.#show(status, naming, false),
      (err) => this.#show(status, this.#words(err) || el.dataset.failure || '', true))
  }

  /** Shows text in status, or says it in the status bar when there is none.
   *  @param {HTMLElement|null} status @param {string} text @param {boolean} error */
  #show(status, text, error) {
    if (status) status.textContent = text
    else this.#say(text, error)
  }

  /** @param {string} text @param {boolean} error */
  #say(text, error) {
    document.dispatchEvent(new CustomEvent('sieve:status-message', { detail: { text: text, error: error } }))
  }

  /** @param {unknown} err @returns {string} */
  #words(err) {
    return err instanceof Error ? err.message : String(err ?? '')
  }
}
