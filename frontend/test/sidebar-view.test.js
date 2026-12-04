// @ts-check
// sidebar-view.test.js — the sidebar's MODE survives an invalidation refetch.
//
// #htmx-sidebar carries ONE hard-wired hx-get="/ui/views/sidebar" (the tree)
// fired by a document's container events and the folders topic. The search panel
// is swapped into that same container, so opening a file — which adds a tab and
// therefore invalidates `session` — used to refetch the tree and destroy the
// search mid-flow (issue #93).
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { SidebarView } from '../src/static/shell/sidebar-view.js'

/** The htmx:configRequest detail shape this class reads (htmx 2.0.10). */
function configRequest(elt, path) {
  const detail = { elt, path, parameters: /** @type {Record<string, any>} */ ({}), verb: 'get' }
  elt.dispatchEvent(new CustomEvent('htmx:configRequest', { detail, bubbles: true }))
  return detail
}

describe('SidebarView — mode survives the invalidation refetch', () => {
  /** @type {SidebarView} */ let view
  /** @type {HTMLElement} */ let sidebar

  beforeEach(() => {
    document.body.innerHTML = '<div id="htmx-sidebar"></div>'
    sidebar = /** @type {HTMLElement} */ (document.getElementById('htmx-sidebar'))
    view = new SidebarView().attach()
  })

  afterEach(() => { view.detach(); document.body.innerHTML = '' })

  /** Mounts the search panel into the container, as the search swap does. */
  function mountSearch(query) {
    sidebar.innerHTML =
      '<div class="store-search">' +
      '<button class="store-search__close"></button>' +
      '<input id="sidebar-search-input" class="store-search__input" value="' + query + '">' +
      '</div>'
    const input = /** @type {HTMLInputElement} */ (sidebar.querySelector('.store-search__input'))
    input.value = query
    return input
  }

  it('leaves the tree refetch alone in tree mode', () => {
    sidebar.innerHTML = '<div class="sidebar__file"></div>'
    const d = configRequest(sidebar, '/ui/views/sidebar')
    expect(d.path).toBe('/ui/views/sidebar')
    expect(d.parameters.q).toBeUndefined()
  })

  it('rewrites the container refetch to the search view, carrying the live query', () => {
    mountSearch('plan')
    const d = configRequest(sidebar, '/ui/views/sidebar')
    expect(d.path).toBe('/ui/views/sidebar/search')
    expect(d.parameters.q).toBe('plan')
  })

  it('carries an empty query rather than dropping the parameter', () => {
    mountSearch('')
    const d = configRequest(sidebar, '/ui/views/sidebar')
    expect(d.path).toBe('/ui/views/sidebar/search')
    expect(d.parameters.q).toBe('')
  })

  it('leaves the panel-owned Close Search request alone, so search still closes', () => {
    mountSearch('plan')
    const close = /** @type {HTMLElement} */ (sidebar.querySelector('.store-search__close'))
    const d = configRequest(close, '/ui/views/sidebar')
    expect(d.path).toBe('/ui/views/sidebar')
  })

  it('never rewrites a request that is not the tree fetch', () => {
    mountSearch('plan')
    const d = configRequest(sidebar, '/ui/views/sidebar/search')
    expect(d.path).toBe('/ui/views/sidebar/search')
    expect(d.parameters.q).toBeUndefined()
  })

  it('updates data-active attributes in-place without re-rendering markup', () => {
    sidebar.innerHTML =
      '<div class="sidebar__content">' +
      '<button class="sidebar__file" data-ctx-id="doc-1"><span class="sidebar__file-name">Doc 1</span></button>' +
      '<button class="sidebar__file" data-ctx-id="doc-2"><span class="sidebar__file-name">Doc 2</span></button>' +
      '<button class="sidebar__file ink-tree__item" data-ctx-id="ink-1"><span class="ink-tree__label">Note 1</span></button>' +
      '</div>'

    const doc1 = sidebar.querySelector('[data-ctx-id="doc-1"]')
    const doc2 = sidebar.querySelector('[data-ctx-id="doc-2"]')
    const ink1 = sidebar.querySelector('[data-ctx-id="ink-1"]')

    view.setActive('doc-2')
    expect(doc2?.hasAttribute('data-active')).toBe(true)
    expect(doc1?.hasAttribute('data-active')).toBe(false)
    expect(ink1?.hasAttribute('data-active')).toBe(false)
    // DOM reference is strictly preserved (no re-render or replacement)
    expect(sidebar.querySelector('[data-ctx-id="doc-2"]')).toBe(doc2)

    view.setActive('ink-1')
    expect(doc2?.hasAttribute('data-active')).toBe(false)
    expect(ink1?.hasAttribute('data-active')).toBe(true)

    view.setActive('')
    expect(ink1?.hasAttribute('data-active')).toBe(false)
    expect(sidebar.querySelectorAll('.sidebar__file[data-active]').length).toBe(0)
  })

  it('preserves scroll position across #htmx-sidebar swaps', () => {
    sidebar.innerHTML =
      '<div class="sidebar__content">' +
      '<button class="sidebar__file" data-ctx-id="doc-1">Doc 1</button>' +
      '</div>'
    const content = /** @type {HTMLElement} */ (sidebar.querySelector('.sidebar__content'))
    content.scrollTop = 320

    // 1. Before swap: capture scroll position
    document.dispatchEvent(new CustomEvent('htmx:beforeSwap', {
      bubbles: true,
      detail: { target: sidebar }
    }))

    // 2. Simulate HTMX swap: innerHTML replaced, scroll resets to 0
    sidebar.innerHTML =
      '<div class="sidebar__content">' +
      '<button class="sidebar__file" data-ctx-id="doc-1">Doc 1</button>' +
      '<button class="sidebar__file" data-ctx-id="doc-2">Doc 2</button>' +
      '</div>'
    const newContent = /** @type {HTMLElement} */ (sidebar.querySelector('.sidebar__content'))
    expect(newContent.scrollTop).toBe(0)

    // 3. After settle: restore captured scroll position
    document.dispatchEvent(new CustomEvent('htmx:afterSettle', {
      bubbles: true,
      detail: { target: sidebar }
    }))

    expect(newContent.scrollTop).toBe(320)
  })

  it('re-applies active highlight after #htmx-sidebar settle if activeUuid was set', () => {
    sidebar.innerHTML =
      '<div class="sidebar__content">' +
      '<button class="sidebar__file" data-ctx-id="doc-1">Doc 1</button>' +
      '</div>'
    view.setActive('doc-1')

    document.dispatchEvent(new CustomEvent('htmx:beforeSwap', {
      bubbles: true,
      detail: { target: sidebar }
    }))

    // Simulate swap with fresh HTML where data-active is not yet present
    sidebar.innerHTML =
      '<div class="sidebar__content">' +
      '<button class="sidebar__file" data-ctx-id="doc-1">Doc 1</button>' +
      '</div>'

    document.dispatchEvent(new CustomEvent('htmx:afterSettle', {
      bubbles: true,
      detail: { target: sidebar }
    }))

    const doc1 = sidebar.querySelector('[data-ctx-id="doc-1"]')
    expect(doc1?.hasAttribute('data-active')).toBe(true)
  })
})

describe('SidebarView — a search result clicked', () => {
  afterEach(() => { document.body.innerHTML = '' })

  /** @param {string} attrs the result row's data attributes @param {boolean} [addressOpens] */
  async function clicked(attrs, addressOpens = true) {
    document.body.innerHTML = '<div id="htmx-sidebar"><div class="store-search__item" ' + attrs + '><span class="store-search__item-name">x</span></div></div>'
    const opener = { open: vi.fn(async () => {}), openSought: vi.fn(async () => {}), openAddress: vi.fn(async () => addressOpens) }
    const view = new SidebarView(document, opener).attach()
    const name = /** @type {HTMLElement} */ (document.querySelector('.store-search__item-name'))
    name.click()
    await Promise.resolve()
    await Promise.resolve()
    view.detach()
    return [opener.openAddress.mock.calls, opener.openSought.mock.calls, opener.open.mock.calls]
  }

  it.each([
    ['found by its name, as it was left', 'data-container="n1"', [[], [], [['n1']]]],
    ['found by its content, with the query sought', 'data-container="n1" data-sought="a &quot;b&quot; &lt; c"', [[], [['n1', 'a "b" < c']], []]],
    ['found at a place, at that address with the query', 'data-container="n1" data-at="sieve://n1/p2" data-sought="ledger"', [[['sieve://n1/p2', 'ledger']], [], []]],
  ])('opens one %s', async (_name, attrs, calls) => {
    expect(await clicked(attrs)).toEqual(calls)
  })

  it('opens the container when the address of the place opens nothing', async () => {
    expect(await clicked('data-container="n1" data-at="sieve://n1/gone" data-sought="ledger"', false)).toEqual([[['sieve://n1/gone', 'ledger']], [], [['n1']]])
  })

  it('opens nothing for a click outside a result, or once detached', async () => {
    document.body.innerHTML = '<div id="htmx-sidebar"><input class="store-search__input"></div><div class="store-search__item" data-container="n1"></div>'
    const opener = { open: vi.fn(async () => {}), openSought: vi.fn(async () => {}), openAddress: vi.fn(async () => true) }
    const view = new SidebarView(document, opener).attach()
    for (const el of document.querySelectorAll('input, .store-search__item')) /** @type {HTMLElement} */ (el).click()
    view.detach()
    expect(opener.open).not.toHaveBeenCalled()
  })
})
