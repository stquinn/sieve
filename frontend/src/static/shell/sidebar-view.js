// @ts-check

/**
 * SidebarView — keeps the sidebar in the MODE the user put it in (tree or
 * library search) across an invalidation refetch.
 *
 * #htmx-sidebar carries ONE hard-wired `hx-get="/ui/views/sidebar"` — the tree —
 * fired by `sieve:invalidate-notes` / `sieve:invalidate-session`. The search
 * panel is swapped into that SAME container, so without re-pointing that request
 * any tab change, rename or delete refetches the tree over live search results.
 *
 * The container is the only element whose request is rewritten. The panel's own
 * "Close Search" button issues the identical GET from a DIFFERENT elt, and that
 * one must go through untouched or search could never be closed.
 *
 * It also opens a search result the reader clicks. A result row says what it is
 * in data attributes: `data-container`, the container's uuid; `data-at`, the
 * address of the place in it the terms were found; `data-sought`, the query,
 * on a row found by its content.
 *
 * Focus and caret need no handling here: htmx restores both to the element with
 * the same id after a swap, and the re-rendered input keeps `sidebar-search-input`.
 */
/**
 * What a clicked search result is opened through.
 * @typedef {object} HitOpener
 * @property {(uuid: string) => Promise<any>} open
 * @property {(uuid: string, text: string) => Promise<any>} openSought
 * @property {(uri: string, seek?: string) => Promise<boolean>} openAddress
 */

export class SidebarView {
  static SIDEBAR_ID = 'htmx-sidebar'
  static HIT_SELECTOR = '.store-search__item[data-container]'
  static TREE_PATH = '/ui/views/sidebar'
  static SEARCH_PATH = '/ui/views/sidebar/search'

  /** @type {EventTarget} */ #root
  /** @type {HitOpener|null} */ #opener
  /** @type {(e: Event) => void} */ #onClick
  /** @type {(e: Event) => void} */ #onConfigRequest
  /** @type {(e: Event) => void} */ #onBeforeSwap
  /** @type {(e: Event) => void} */ #onAfterSettle
  /** @type {number|null} */ #savedScrollTop = null
  /** @type {string} */ #activeUuid = ''

  /** @param {EventTarget} [root] the event root to listen on (the document in the app; injectable for tests)
   *  @param {HitOpener} [opener] opens a search result clicked; without one a click opens nothing */
  constructor(root, opener) {
    this.#root = root || document
    this.#opener = opener || null
    this.#onClick = (e) => this.#openHit(e)
    this.#onConfigRequest = (e) => this.#retarget(/** @type {CustomEvent} */ (e).detail)
    this.#onBeforeSwap = (e) => {
      const detail = /** @type {CustomEvent} */ (e).detail
      if (!detail || !detail.target) return
      const target = detail.target
      if (target.id === SidebarView.SIDEBAR_ID || (target.closest && target.closest('#' + SidebarView.SIDEBAR_ID))) {
        const el = this.#scrollContainer()
        if (el) {
          this.#savedScrollTop = el.scrollTop
        }
      }
    }
    this.#onAfterSettle = (e) => {
      const detail = /** @type {CustomEvent} */ (e).detail
      if (!detail || !detail.target) return
      const target = detail.target
      if (target.id === SidebarView.SIDEBAR_ID || (target.closest && target.closest('#' + SidebarView.SIDEBAR_ID))) {
        if (this.#savedScrollTop !== null) {
          const el = this.#scrollContainer()
          if (el) {
            el.scrollTop = this.#savedScrollTop
          }
          this.#savedScrollTop = null
        }
        if (this.#activeUuid) {
          this.setActive(this.#activeUuid)
        }
      }
    }
  }

  /** @returns {this} */
  attach() {
    this.#root.addEventListener('htmx:configRequest', this.#onConfigRequest)
    this.#root.addEventListener('htmx:beforeSwap', this.#onBeforeSwap)
    this.#root.addEventListener('htmx:afterSettle', this.#onAfterSettle)
    this.#root.addEventListener('click', this.#onClick)
    return this
  }

  /** @returns {this} */
  detach() {
    this.#root.removeEventListener('htmx:configRequest', this.#onConfigRequest)
    this.#root.removeEventListener('htmx:beforeSwap', this.#onBeforeSwap)
    this.#root.removeEventListener('htmx:afterSettle', this.#onAfterSettle)
    this.#root.removeEventListener('click', this.#onClick)
    return this
  }

  /**
   * Sets the active document highlight across all sidebar sections (.sidebar__file).
   * Directly sets `data-active` on matching .sidebar__file[data-ctx-id="${uuid}"] and removes
   * it from any other elements without triggering DOM re-render or modifying scroll.
   * @param {string} [uuid]
   */
  setActive(uuid) {
    this.#activeUuid = uuid || ''
    const sidebar = this.#sidebar()
    if (!sidebar) return

    const current = sidebar.querySelectorAll('.sidebar__file[data-active]')
    for (const el of current) {
      el.removeAttribute('data-active')
    }

    if (uuid) {
      const safeId = typeof CSS !== 'undefined' && CSS.escape ? CSS.escape(uuid) : uuid.replace(/["\\]/g, '\\$&')
      const matches = sidebar.querySelectorAll(`.sidebar__file[data-ctx-id="${safeId}"]`)
      for (const el of matches) {
        el.setAttribute('data-active', '')
      }
    }
  }

  /**
   * Opens the search result a click landed in: at the place its terms were found
   * when the row names one, falling back to the container when that address
   * opens nothing; with its first match in view when it was found by its
   * content; otherwise as it was left.
   * @param {Event} e
   */
  #openHit(e) {
    const target = /** @type {Element|null} */ (e.target)
    const row = /** @type {HTMLElement|null} */ (target && target.closest ? target.closest('#' + SidebarView.SIDEBAR_ID + ' ' + SidebarView.HIT_SELECTOR) : null)
    const opener = this.#opener
    if (!row || !opener) return
    const { container = '', at, sought = '' } = row.dataset
    if (at) opener.openAddress(at, sought).then((opened) => opened || opener.open(container))
    else if (sought) opener.openSought(container, sought)
    else opener.open(container)
  }

  /**
   * Finds the #htmx-sidebar container within this.#root.
   * @returns {HTMLElement|null}
   */
  #sidebar() {
    const root = /** @type {any} */ (this.#root)
    return root.getElementById ? root.getElementById(SidebarView.SIDEBAR_ID) : null
  }

  /**
   * The scrollable element inside the sidebar, or the sidebar container itself.
   * @returns {HTMLElement|null}
   */
  #scrollContainer() {
    const sidebar = this.#sidebar()
    if (!sidebar) return null
    return sidebar.querySelector('.sidebar__content') || sidebar
  }

  /**
   * The live query when the search panel is mounted, or null in tree mode. The
   * INPUT is the truth, not a field on this class: the panel is server-rendered
   * markup a swap can replace at any moment, so a remembered query would drift.
   * @returns {string|null}
   */
  #liveQuery() {
    const input = /** @type {HTMLInputElement|null} */ (
      document.querySelector('#' + SidebarView.SIDEBAR_ID + ' .store-search__input'))
    return input ? input.value : null
  }

  /**
   * Rewrites the container's tree refetch into a search refetch while search is
   * open. htmx reads `path` and `parameters` back off the detail after the event,
   * so mutating them here re-points the request the container already armed.
   * @param {{elt?: Element, path?: string, parameters?: Record<string, any>}} detail
   */
  #retarget(detail) {
    if (!detail || !detail.elt || detail.elt.id !== SidebarView.SIDEBAR_ID) return
    if (detail.path !== SidebarView.TREE_PATH) return
    const query = this.#liveQuery()
    if (query === null) return
    detail.path = SidebarView.SEARCH_PATH
    if (detail.parameters) detail.parameters.q = query
  }
}
