// @ts-check

/**
 * The bound workspace's methods a container action calls (ServiceContext's `workspace`).
 * @typedef {Pick<import('./service-context.js').WorkspaceBindings, 'NameNow'>} ActionWorkspace
 */

/** The dialogs an action opens.
 *  @typedef {Pick<import('./item-dialogs.js').ItemDialogs, 'rename' | 'createFolder' | 'restore' | 'deleteAsset'>} ActionDialogs */

/**
 * ContainerActions — does what a clicked element declares, the element carrying
 * what it is about as data and no script:
 *
 *  - `[data-action="name-now"][data-uuid]`: the container is named now.
 *    `data-name`, when given, is what it is called, and `data-failure` what is
 *    said of a refusal that gives no words.
 *  - `[data-action="rename"][data-uuid][data-name][data-kind]`,
 *    `[data-action="create-folder"]`,
 *    `[data-action="restore"][data-uuid][data-version]` and
 *    `[data-action="delete-asset"][data-uuid][data-key]`: the dialog that asks
 *    is opened (ItemDialogs).
 *
 * What came of naming is shown in the `[data-action-status]` element beside the
 * clicked one when there is one, and said in the status bar
 * (`sieve:status-message`) otherwise.
 *
 * It listens on its root by delegation, in the capture phase, so an element that
 * stops its own click from propagating, as a context menu's item does, still
 * acts.
 */
export class ContainerActions {
  /** @type {EventTarget} */ #root
  /** @type {ActionWorkspace} */ #workspace
  /** @type {Readonly<Record<string, (el: HTMLElement) => unknown>>} what each declared action does */ #actions
  /** @type {(e: Event) => void} */ #onClick

  /**
   * @param {EventTarget} root where the declaring elements are rendered; `document` in the app
   * @param {ActionWorkspace} workspace
   * @param {ActionDialogs} dialogs
   */
  constructor(root, workspace, dialogs) {
    this.#root = root
    this.#workspace = workspace
    this.#actions = Object.freeze({
      'name-now': (el) => this.#nameNow(el),
      'rename': ({ dataset: d }) => dialogs.rename({ id: d.uuid || '', name: d.name || '',
        kind: /** @type {import('./item-dialogs.js').ItemKind} */ (d.kind) }),
      'create-folder': () => dialogs.createFolder(),
      'restore': ({ dataset: d }) => dialogs.restore(d.uuid || '', Number(d.version)),
      'delete-asset': ({ dataset: d }) => dialogs.deleteAsset(d.uuid || '', d.key || ''),
    })
    this.#onClick = (e) => {
      const el = /** @type {HTMLElement|null} */ (e.target instanceof Element ? e.target.closest('[data-action]') : null)
      if (el) this.#actions[el.dataset.action || '']?.(el)
    }
  }

  /** Starts listening. @returns {this} */
  attach() {
    this.#root.addEventListener('click', this.#onClick, true)
    return this
  }

  /** Stops listening. */
  detach() { this.#root.removeEventListener('click', this.#onClick, true) }

  /** @param {HTMLElement} el */
  #nameNow(el) {
    const uuid = el.dataset.uuid
    if (!uuid) return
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
    else document.dispatchEvent(new CustomEvent('sieve:status-message', { detail: { text: text, error: error } }))
  }

  /** @param {unknown} err @returns {string} */
  #words(err) {
    return err instanceof Error ? err.message : String(err ?? '')
  }
}
