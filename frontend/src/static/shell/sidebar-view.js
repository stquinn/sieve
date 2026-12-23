// @ts-check

/**
 * SidebarView — keeps the sidebar in the MODE the user put it in (tree or
 * library search) across an invalidation refetch.
 *
 * #htmx-sidebar carries ONE hard-wired `hx-get="/ui/views/sidebar"` — the tree —
 * fired by a document's container events and the folders topic. The search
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
 * @property {(uuid: string, at: string, text: string) => Promise<any>} openSoughtAt
 */

export class SidebarView {
  static SIDEBAR_ID = 'htmx-sidebar'
  static HIT_SELECTOR = '.store-search__item[data-container]'
  static INPUT_SELECTOR = '.store-search__input'
  static CLOSE_SELECTOR = '.store-search__close'
  static ACTIVE_CLASS = 'store-search__item--active'
  static TREE_PATH = '/ui/views/sidebar'
  static SEARCH_PATH = '/ui/views/sidebar/search'

  /** @type {EventTarget} */ #root
  /** @type {HitOpener|null} */ #opener
  /** @type {(e: Event) => void} */ #onClick
  /** @type {(e: Event) => void} */ #onKeyDown
  /** @type {(e: Event) => void} */ #onInput
  /** @type {(e: Event) => void} */ #onConfigRequest
  /** @type {(e: Event) => void} */ #onBeforeSwap
  /** @type {(e: Event) => void} */ #onAfterSettle
  /** Where the list was scrolled, and the search result chosen, before the swaps
   *  that have not settled; a swap that begins before another settles keeps them.
   *  @type {number|null} */ #savedScrollTop = null
  /** @type {{container: string, at: string}|null} */ #savedHitKey = null
  /** @type {string} */ #activeUuid = ''

  /** @param {EventTarget} [root] the event root to listen on (the document in the app; injectable for tests)
   *  @param {HitOpener} [opener] opens a search result clicked; without one a click opens nothing */
  constructor(root, opener) {
    this.#root = root || document
    this.#opener = opener || null
    this.#onClick = (e) => this.#openHit(e)
    this.#onKeyDown = (e) => this.#handleKeyDown(e)
    this.#onInput = (e) => this.#handleInput(e)
    this.#onConfigRequest = (e) => this.#retarget(/** @type {CustomEvent} */ (e).detail)
    this.#onBeforeSwap = (e) => {
      const detail = /** @type {CustomEvent} */ (e).detail
      if (!detail || !detail.target) return
      const target = detail.target
      if (target.id === SidebarView.SIDEBAR_ID || (target.closest && target.closest('#' + SidebarView.SIDEBAR_ID))) {
        const el = this.#scrollContainer()
        if (el && this.#savedScrollTop === null) {
          this.#savedScrollTop = el.scrollTop
        }
      }
      if (target.id === SidebarView.SIDEBAR_ID) {
        const rows = this.#hitRows()
        const idx = this.#activeHitIndex(rows)
        if (idx >= 0) {
          const row = rows[idx]
          this.#savedHitKey = { container: row.dataset.container || '', at: row.dataset.at || '' }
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
      if (target.id === SidebarView.SIDEBAR_ID && this.#savedHitKey) {
        const key = this.#savedHitKey
        this.#savedHitKey = null
        const rows = this.#hitRows()
        const matchIdx = rows.findIndex(
          (r) => (r.dataset.container || '') === key.container && (r.dataset.at || '') === key.at
        )
        if (matchIdx >= 0) {
          this.#markActiveRow(rows, matchIdx)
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
    this.#root.addEventListener('keydown', this.#onKeyDown)
    this.#root.addEventListener('input', this.#onInput)
    return this
  }

  /** @returns {this} */
  detach() {
    this.#root.removeEventListener('htmx:configRequest', this.#onConfigRequest)
    this.#root.removeEventListener('htmx:beforeSwap', this.#onBeforeSwap)
    this.#root.removeEventListener('htmx:afterSettle', this.#onAfterSettle)
    this.#root.removeEventListener('click', this.#onClick)
    this.#root.removeEventListener('keydown', this.#onKeyDown)
    this.#root.removeEventListener('input', this.#onInput)
    return this
  }

  /**
   * Puts the caret in the Library search, selecting what it holds; the sidebar
   * shows the search first when it shows the tree.
   */
  focusSearch() {
    const sidebar = this.#sidebar()
    const input = /** @type {HTMLInputElement|null} */ (sidebar && sidebar.querySelector(SidebarView.INPUT_SELECTOR))
    if (input) { input.focus(); input.select(); return }
    const htmx = /** @type {any} */ (window).htmx
    if (htmx) htmx.ajax('GET', SidebarView.SEARCH_PATH + '?q=', { target: '#' + SidebarView.SIDEBAR_ID, swap: 'innerHTML' })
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
   * Opens the search result a click landed in and highlights its row.
   * @param {Event} e
   */
  #openHit(e) {
    const target = /** @type {Element|null} */ (e.target)
    const row = /** @type {HTMLElement|null} */ (target && target.closest ? target.closest('#' + SidebarView.SIDEBAR_ID + ' ' + SidebarView.HIT_SELECTOR) : null)
    if (!row) return
    const rows = this.#hitRows()
    const idx = rows.indexOf(row)
    if (idx >= 0) this.#markActiveRow(rows, idx)
    this.#activateRow(row)
  }

  /**
   * Opens a search result row: at the place its terms were found when the row
   * names one; with its first match found when it was found by its content;
   * otherwise as it was left.
   * @param {HTMLElement} row
   */
  #activateRow(row) {
    const opener = this.#opener
    if (!opener) return
    const { container = '', at, sought = '' } = row.dataset
    if (at) opener.openSoughtAt(container, at, sought)
    else if (sought) opener.openSought(container, sought)
    else opener.open(container)
  }

  /**
   * Handles ArrowDown, ArrowUp, Enter and Escape when focus is in the Library Search input.
   * @param {Event} e
   */
  #handleKeyDown(e) {
    const ke = /** @type {KeyboardEvent} */ (e)
    if (ke.isComposing || ke.keyCode === 229) return
    if (ke.altKey || ke.ctrlKey || ke.metaKey || ke.shiftKey) return
    const target = /** @type {Element|null} */ (ke.target)
    if (!target || !target.closest || !target.closest('#' + SidebarView.SIDEBAR_ID + ' ' + SidebarView.INPUT_SELECTOR)) return

    if (ke.key === 'Escape') {
      const closeBtn = /** @type {HTMLElement|null} */ (this.#sidebar()?.querySelector(SidebarView.CLOSE_SELECTOR) || null)
      if (closeBtn) {
        ke.preventDefault()
        closeBtn.click()
      }
      return
    }

    const rows = this.#hitRows()
    if (!rows.length) return
    const idx = this.#activeHitIndex(rows)

    if (ke.key === 'ArrowDown') {
      ke.preventDefault()
      this.#selectHit(rows, (idx + 1) % rows.length)
    } else if (ke.key === 'ArrowUp') {
      ke.preventDefault()
      this.#selectHit(rows, idx < 0 ? rows.length - 1 : (idx - 1 + rows.length) % rows.length)
    } else if (ke.key === 'Enter' && idx >= 0) {
      ke.preventDefault()
      this.#activateRow(rows[idx])
    }
  }

  /**
   * Clears the highlighted search result when the query input changes so Enter
   * cannot open a stale hit during the HTMX input debounce.
   * @param {Event} e
   */
  #handleInput(e) {
    const target = /** @type {Element|null} */ (e.target)
    if (!target || !target.closest || !target.closest('#' + SidebarView.SIDEBAR_ID + ' ' + SidebarView.INPUT_SELECTOR)) return
    this.#clearSelectedHit()
  }

  /** @returns {HTMLElement[]} */
  #hitRows() {
    const sidebar = this.#sidebar()
    if (!sidebar) return []
    return /** @type {HTMLElement[]} */ (Array.from(sidebar.querySelectorAll(SidebarView.HIT_SELECTOR)))
  }

  /** @param {HTMLElement[]} rows @returns {number} */
  #activeHitIndex(rows) {
    return rows.findIndex((r) => r.classList.contains(SidebarView.ACTIVE_CLASS))
  }

  /** @param {HTMLElement[]} rows @param {number} index */
  #markActiveRow(rows, index) {
    for (let i = 0; i < rows.length; i++) {
      const active = i === index
      rows[i].classList.toggle(SidebarView.ACTIVE_CLASS, active)
      if (active) rows[i].setAttribute('aria-selected', 'true')
      else rows[i].removeAttribute('aria-selected')
    }
  }

  /** @param {HTMLElement[]} rows @param {number} index */
  #selectHit(rows, index) {
    this.#markActiveRow(rows, index)
    const row = rows[index]
    if (row && typeof row.scrollIntoView === 'function') {
      row.scrollIntoView({ block: 'nearest' })
    }
  }

  #clearSelectedHit() {
    this.#savedHitKey = null
    for (const row of this.#hitRows()) {
      row.classList.remove(SidebarView.ACTIVE_CLASS)
      row.removeAttribute('aria-selected')
    }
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
