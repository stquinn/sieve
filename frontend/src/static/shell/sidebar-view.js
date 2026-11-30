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
 * Focus and caret need no handling here: htmx restores both to the element with
 * the same id after a swap, and the re-rendered input keeps `sidebar-search-input`.
 */
export class SidebarView {
  static SIDEBAR_ID = 'htmx-sidebar'
  static TREE_PATH = '/ui/views/sidebar'
  static SEARCH_PATH = '/ui/views/sidebar/search'

  /** @type {EventTarget} */ #root
  /** @type {(e: Event) => void} */ #onConfigRequest
  /** @type {(e: Event) => void} */ #onBeforeSwap
  /** @type {(e: Event) => void} */ #onAfterSettle
  /** @type {() => void} */ #onSessionInvalidation
  /** @type {number|null} */ #savedScrollTop = null
  /** @type {string} */ #activeUuid = ''

  /** @param {EventTarget} [root] the event root to listen on (the document in the app; injectable for tests) */
  constructor(root) {
    this.#root = root || document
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
    this.#onSessionInvalidation = () => {
      const mount = typeof document !== 'undefined' ? document.getElementById('tiptap-mount') : null
      const activeUuid = mount ? mount.getAttribute('data-uuid') : null
      if (activeUuid) {
        this.setActive(activeUuid)
      }
    }
  }

  /** @returns {this} */
  attach() {
    this.#root.addEventListener('htmx:configRequest', this.#onConfigRequest)
    this.#root.addEventListener('htmx:beforeSwap', this.#onBeforeSwap)
    this.#root.addEventListener('htmx:afterSettle', this.#onAfterSettle)
    this.#root.addEventListener('sieve:invalidate-session', this.#onSessionInvalidation)
    this.#root.addEventListener('session:changed', this.#onSessionInvalidation)
    return this
  }

  /** @returns {this} */
  detach() {
    this.#root.removeEventListener('htmx:configRequest', this.#onConfigRequest)
    this.#root.removeEventListener('htmx:beforeSwap', this.#onBeforeSwap)
    this.#root.removeEventListener('htmx:afterSettle', this.#onAfterSettle)
    this.#root.removeEventListener('sieve:invalidate-session', this.#onSessionInvalidation)
    this.#root.removeEventListener('session:changed', this.#onSessionInvalidation)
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
   * Finds the #htmx-sidebar container within this.#root or document.
   * @returns {HTMLElement|null}
   */
  #sidebar() {
    const root = /** @type {any} */ (this.#root)
    if (root.getElementById) {
      return root.getElementById(SidebarView.SIDEBAR_ID)
    }
    if (root.querySelector) {
      if (root.id === SidebarView.SIDEBAR_ID) return root
      const found = root.querySelector('#' + SidebarView.SIDEBAR_ID)
      if (found) return found
    }
    if (typeof document !== 'undefined') {
      return document.getElementById(SidebarView.SIDEBAR_ID)
    }
    return null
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
