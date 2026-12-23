// @ts-check
// quick-switcher.js — QuickSwitcher: the quick switcher modal dialog, drawn
// into #quickswitcher-dialog-content from the bound workspace's search.

import { ContainerKind } from '../generated/bindings/sieve/sieve/domain/models.js'
import { SearchScope } from '../generated/bindings/sieve/sieve/editor/models.js'

/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').SearchHit} SearchHit */

/**
 * What the quick switcher asks of the workspace.
 * @typedef {{Search: (scope: SearchScope, q: string) => Promise<SearchHit[]>}} SearchSource
 */

/**
 * The quick switcher dialog of `doc` (`#quickswitcher-dialog`, painted into
 * `#quickswitcher-dialog-content`): lists everything in the library through
 * `workspace.Search(SearchScope.SearchQuickSwitcher, q)`, filters as the person
 * types, moves selection with ArrowUp/ArrowDown, opens the active hit on Enter
 * or click, and closes on Escape or backdrop click. A slow answer from an
 * earlier query never replaces a newer one. A page without the dialog shows
 * nothing.
 */
export class QuickSwitcher {
  static SEARCH_DELAY_MS = 50

  /** @type {Document|null} */ #doc
  /** @type {SearchSource} */ #workspace
  /** @type {(id: string) => unknown} */ #open
  /** @type {number} */ #seq = 0
  /** @type {number} */ #activeIndex = -1
  /** @type {HTMLElement|null} */ #list = null
  /** @type {HTMLInputElement|null} */ #input = null
  /** @type {HTMLDialogElement|null} */ #boundDialog = null
  /** @type {ReturnType<typeof setTimeout>|null} */ #timer = null
  /** @type {boolean} */ #inFlight = false
  /** @type {string|null} */ #inFlightQuery = null
  /** @type {string|null} */ #paintedQuery = null
  /** @type {boolean} */ #pendingEnter = false

  /**
   * @param {Document|null} doc the page the dialog is in; none shows nothing
   * @param {SearchSource} workspace the bound workspace, which searches
   * @param {(id: string) => unknown} open opens the chosen container by uuid
   */
  constructor(doc, workspace, open) {
    this.#doc = doc
    this.#workspace = workspace
    this.#open = open
  }

  /**
   * Draws the quick switcher, shows it modal, focuses the input and loads the
   * initial list.
   * @returns {Promise<void>} settles once the initial search is painted; never rejects
   */
  show() {
    const dialog = /** @type {HTMLDialogElement|null} */ (this.#doc?.getElementById('quickswitcher-dialog'))
    const content = this.#doc?.getElementById('quickswitcher-dialog-content')
    if (!dialog || !content) return Promise.resolve()

    this.#bindDialog(dialog)
    this.#clearTimer()
    this.#pendingEnter = false
    this.#inFlight = false
    this.#inFlightQuery = null
    this.#paintedQuery = null

    content.innerHTML =
      '<div class="quick-switch" style="margin-top: 0; border: none; width: 100%; box-shadow: none; background: transparent;">' +
        '<input type="text" name="q" placeholder="Search files by name..." class="quick-switch__input" />' +
        '<div id="quick-switch-list" class="quick-switch__list"></div>' +
      '</div>'

    const input = /** @type {HTMLInputElement|null} */ (content.querySelector('.quick-switch__input'))
    this.#input = input
    this.#list = /** @type {HTMLElement|null} */ (content.querySelector('#quick-switch-list'))
    this.#activeIndex = -1

    input?.addEventListener('input', () => { this.#scheduleSearch(input.value, dialog) })
    input?.addEventListener('keydown', (e) => { this.#onKeyDown(e, dialog) })
    this.#list?.addEventListener('click', (e) => {
      const target = /** @type {HTMLElement|null} */ (e.target)
      const item = /** @type {HTMLElement|null} */ (target?.closest?.('.quick-switch__item'))
      if (item?.dataset.container) this.#choose(item.dataset.container, dialog)
    })

    if (!dialog.open) dialog.showModal()
    input?.focus()
    return this.#search('', dialog)
  }

  /** @param {HTMLDialogElement} dialog */
  #bindDialog(dialog) {
    if (this.#boundDialog === dialog) return
    this.#boundDialog = dialog
    dialog.addEventListener('close', () => {
      this.#clearTimer()
      this.#pendingEnter = false
      this.#inFlight = false
      this.#inFlightQuery = null
      this.#seq++
    })
    dialog.addEventListener('click', (e) => {
      if (e.target === dialog) dialog.close()
    })
  }

  #clearTimer() {
    if (this.#timer !== null) {
      clearTimeout(this.#timer)
      this.#timer = null
    }
  }

  /** @param {string} query @param {HTMLDialogElement} dialog */
  #scheduleSearch(query, dialog) {
    this.#clearTimer()
    this.#pendingEnter = false
    this.#inFlight = false
    this.#inFlightQuery = null
    this.#seq++
    this.#timer = setTimeout(() => {
      this.#timer = null
      this.#search(query, dialog)
    }, QuickSwitcher.SEARCH_DELAY_MS)
  }

  /** @param {string} query @param {HTMLDialogElement} dialog @returns {Promise<void>} */
  #search(query, dialog) {
    this.#clearTimer()
    const seq = ++this.#seq
    this.#inFlight = true
    this.#inFlightQuery = query
    return Promise.resolve()
      .then(() => this.#workspace.Search(SearchScope.SearchQuickSwitcher, query))
      .then((hits) => {
        if (seq !== this.#seq) return
        this.#inFlight = false
        this.#inFlightQuery = null
        this.#paintedQuery = query
        const list = hits || []
        this.#renderList(list, query)
        if (this.#pendingEnter) {
          this.#pendingEnter = false
          if (list.length > 0 && list[0].container) this.#choose(list[0].container, dialog)
        }
      })
      .catch((err) => {
        if (seq === this.#seq) {
          this.#inFlight = false
          this.#inFlightQuery = null
          this.#pendingEnter = false
        }
        console.warn('[quick-switcher] search failed', err)
      })
  }

  /** @param {SearchHit[]} hits @param {string} query */
  #renderList(hits, query) {
    if (!this.#list) return
    if (hits.length === 0) {
      this.#activeIndex = -1
      this.#list.innerHTML = '<div class="quick-switch__empty">No files found matching &quot;' + QuickSwitcher.#escape(query) + '&quot;</div>'
      return
    }
    this.#activeIndex = 0
    this.#list.innerHTML = hits.map((hit, idx) => QuickSwitcher.#row(hit, idx === 0)).join('')
  }

  /** @param {KeyboardEvent} e @param {HTMLDialogElement} dialog */
  #onKeyDown(e, dialog) {
    if (e.key === 'Escape') {
      e.preventDefault()
      dialog.close()
      return
    }
    if (e.key === 'Enter') {
      e.preventDefault()
      const query = this.#input ? this.#input.value : ''
      if (this.#timer !== null) {
        this.#pendingEnter = true
        this.#search(query, dialog)
        return
      }
      if (this.#inFlight) {
        this.#pendingEnter = true
        if (this.#inFlightQuery !== query) this.#search(query, dialog)
        return
      }
      if (this.#paintedQuery !== query) {
        this.#pendingEnter = true
        this.#search(query, dialog)
        return
      }
      if (!this.#list) return
      const items = /** @type {NodeListOf<HTMLElement>} */ (this.#list.querySelectorAll('.quick-switch__item'))
      const active = this.#activeIndex >= 0 ? items[this.#activeIndex] : null
      if (active?.dataset.container) this.#choose(active.dataset.container, dialog)
      return
    }
    if (!this.#list) return
    const items = /** @type {NodeListOf<HTMLElement>} */ (this.#list.querySelectorAll('.quick-switch__item'))
    if (items.length === 0) return

    if (e.key === 'ArrowDown') {
      e.preventDefault()
      this.#moveActive(items, (this.#activeIndex + 1) % items.length)
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      this.#moveActive(items, this.#activeIndex <= 0 ? items.length - 1 : this.#activeIndex - 1)
    }
  }

  /** @param {NodeListOf<HTMLElement>} items @param {number} next */
  #moveActive(items, next) {
    if (this.#activeIndex >= 0 && this.#activeIndex < items.length) {
      items[this.#activeIndex].classList.remove('quick-switch__item--active')
    }
    this.#activeIndex = next
    items[next].classList.add('quick-switch__item--active')
    items[next].scrollIntoView?.({ block: 'nearest' })
  }

  /** @param {string} container @param {HTMLDialogElement} dialog */
  #choose(container, dialog) {
    this.#clearTimer()
    this.#pendingEnter = false
    this.#inFlight = false
    this.#inFlightQuery = null
    this.#seq++
    dialog.close()
    this.#open(container)
  }

  /** @param {SearchHit} hit @param {boolean} active @returns {string} */
  static #row(hit, active) {
    const esc = QuickSwitcher.#escape
    return '<div class="quick-switch__item' + (active ? ' quick-switch__item--active' : '') + '" data-container="' + esc(hit.container) + '">' +
      '<span class="quick-switch__icon">' + QuickSwitcher.#icon(hit.kind) + '</span>' +
      '<div class="quick-switch__info">' +
        '<div class="quick-switch__name">' +
          esc(hit.title) +
          (hit.isOpen ? '<span class="quick-switch__badge">open</span>' : '') +
        '</div>' +
        (hit.folder ? '<span class="quick-switch__path">' + esc(hit.folder) + '</span>' : '') +
      '</div>' +
    '</div>'
  }

  /** @param {string} kind @returns {string} */
  static #icon(kind) {
    if (kind === ContainerKind.KindBuffer) {
      return '<svg viewBox="0 0 24 24" width="16" height="16" stroke="currentColor" stroke-width="2" fill="none"><path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7"/><path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z"/></svg>'
    }
    if (kind === ContainerKind.NotebookKind) {
      return '<svg viewBox="0 0 24 24" width="16" height="16" stroke="currentColor" stroke-width="2" fill="none" stroke-linecap="round" stroke-linejoin="round"><path d="M12 20h9"/><path d="M16.5 3.5a2.121 2.121 0 0 1 3 3L7 19l-4 1 1-4z"/></svg>'
    }
    if (kind === ContainerKind.KindLive) {
      return '<svg viewBox="0 0 24 24" width="16" height="16" stroke="currentColor" stroke-width="2" fill="none" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="2" fill="currentColor"/><path d="M16.24 7.76a6 6 0 0 1 0 8.48"/><path d="M7.76 16.24a6 6 0 0 1 0-8.48"/><path d="M19.07 4.93a10 10 0 0 1 0 14.14"/><path d="M4.93 19.07a10 10 0 0 1 0-14.14"/></svg>'
    }
    return '<svg viewBox="0 0 24 24" width="16" height="16" stroke="currentColor" stroke-width="2" fill="none"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/></svg>'
  }

  /** @param {string} s @returns {string} */
  static #escape(s) {
    return String(s ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;')
  }
}
