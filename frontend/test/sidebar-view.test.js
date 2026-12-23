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

/** The page's window, as the scripts that are not modules see it. */
const win = /** @type {any} */ (window)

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

  it.each([
    ['the search shown: its input takes the caret, its query selected, and nothing is fetched', 'plan', true],
    ['the tree shown: the search is fetched into the sidebar', null, false],
  ])('focusSearch puts the caret in the Library search with %s', (_name, query, focused) => {
    const ajax = vi.fn(() => Promise.resolve())
    const prev = /** @type {any} */ (window).htmx
    win.htmx = { ajax }
    const input = query === null ? null : mountSearch(query)
    view.focusSearch()
    win.htmx = prev
    expect(document.activeElement === input).toBe(focused)
    if (input) expect([input.selectionStart, input.selectionEnd]).toEqual([0, query.length])
    expect(ajax.mock.calls).toEqual(focused ? [] : [['GET', '/ui/views/sidebar/search?q=', { target: '#htmx-sidebar', swap: 'innerHTML' }]])
  })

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

  it('keeps the scroll position and the search result chosen when a second swap begins before the first settles', () => {
    const draw = () => {
      sidebar.innerHTML = '<div class="sidebar__content"><div class="store-search__item" data-container="doc-1"></div></div>'
      return /** @type {HTMLElement} */ (sidebar.querySelector('.sidebar__content'))
    }
    const tell = (/** @type {string} */ name) => document.dispatchEvent(new CustomEvent(name, { detail: { target: sidebar } }))
    const content = draw()
    content.scrollTop = 320
    content.children[0].classList.add('store-search__item--active')

    tell('htmx:beforeSwap'); draw()
    tell('htmx:beforeSwap')
    const last = draw()
    tell('htmx:afterSettle')
    tell('htmx:afterSettle')

    expect(last.scrollTop).toBe(320)
    expect(last.children[0].classList.contains('store-search__item--active')).toBe(true)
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

  /** @param {string} attrs the result row's data attributes */
  async function clicked(attrs) {
    document.body.innerHTML = '<div id="htmx-sidebar"><div class="store-search__item" ' + attrs + '><span class="store-search__item-name">x</span></div></div>'
    const opener = { open: vi.fn(async () => {}), openSought: vi.fn(async () => {}), openSoughtAt: vi.fn(async () => {}) }
    const view = new SidebarView(document, opener).attach()
    const name = /** @type {HTMLElement} */ (document.querySelector('.store-search__item-name'))
    name.click()
    await Promise.resolve()
    await Promise.resolve()
    view.detach()
    return [opener.openSoughtAt.mock.calls, opener.openSought.mock.calls, opener.open.mock.calls]
  }

  it.each([
    ['found by its name, as it was left', 'data-container="n1"', [[], [], [['n1']]]],
    ['found by its content, with the query sought', 'data-container="n1" data-sought="a &quot;b&quot; &lt; c"', [[], [['n1', 'a "b" < c']], []]],
    ['found at a place, at that address with the query sought', 'data-container="n1" data-at="sieve://n1/p2" data-sought="ledger"', [[['n1', 'sieve://n1/p2', 'ledger']], [], []]],
  ])('opens one %s', async (_name, attrs, calls) => {
    expect(await clicked(attrs)).toEqual(calls)
  })

  it('opens nothing for a click outside a result, or once detached', async () => {
    document.body.innerHTML = '<div id="htmx-sidebar"><input class="store-search__input"></div><div class="store-search__item" data-container="n1"></div>'
    const opener = { open: vi.fn(async () => {}), openSought: vi.fn(async () => {}), openSoughtAt: vi.fn(async () => {}) }
    const view = new SidebarView(document, opener).attach()
    for (const el of document.querySelectorAll('input, .store-search__item')) /** @type {HTMLElement} */ (el).click()
    view.detach()
    expect(opener.open).not.toHaveBeenCalled()
  })

  it('highlights the clicked row and clears any previous highlight', () => {
    document.body.innerHTML =
      '<div id="htmx-sidebar">' +
      '<div id="search-results-list">' +
      '<div class="store-search__item" data-container="n1"><span class="store-search__item-name">One</span></div>' +
      '<div class="store-search__item" data-container="n2"><span class="store-search__item-name">Two</span></div>' +
      '</div></div>'
    const opener = { open: vi.fn(async () => {}), openSought: vi.fn(async () => {}), openSoughtAt: vi.fn(async () => {}) }
    const view = new SidebarView(document, opener).attach()
    const rows = /** @type {NodeListOf<HTMLElement>} */ (document.querySelectorAll('.store-search__item'))

    rows[0].click()
    expect(rows[0].classList.contains('store-search__item--active')).toBe(true)
    expect(rows[0].getAttribute('aria-selected')).toBe('true')
    expect(rows[1].classList.contains('store-search__item--active')).toBe(false)

    rows[1].click()
    expect(rows[0].classList.contains('store-search__item--active')).toBe(false)
    expect(rows[0].hasAttribute('aria-selected')).toBe(false)
    expect(rows[1].classList.contains('store-search__item--active')).toBe(true)
    expect(rows[1].getAttribute('aria-selected')).toBe('true')
    view.detach()
  })
})

describe('SidebarView — keyboard navigation in Library Search', () => {
  /** @type {SidebarView} */ let view
  /** @type {HTMLElement} */ let sidebar
  /** @type {{ open: ReturnType<typeof vi.fn>, openSought: ReturnType<typeof vi.fn>, openSoughtAt: ReturnType<typeof vi.fn> }} */ let opener

  /**
   * Mounts a search panel with the given result rows into #htmx-sidebar.
   * @param {string} query
   * @param {Array<{container: string, at?: string, sought?: string, name?: string}>} items
   */
  function mountSearchWithResults(query, items) {
    const rowsHtml = items.map((item, i) =>
      '<div class="store-search__item" data-container="' + item.container + '"' +
      (item.at ? ' data-at="' + item.at + '"' : '') +
      (item.sought ? ' data-sought="' + item.sought + '"' : '') +
      '><span class="store-search__item-name">' + (item.name || ('Hit ' + (i + 1))) + '</span></div>'
    ).join('')
    sidebar.innerHTML =
      '<div class="store-search">' +
      '<button class="store-search__close" type="button"></button>' +
      '<input id="sidebar-search-input" class="store-search__input" value="' + query + '">' +
      '<div id="search-results-list" class="store-search__results">' + rowsHtml + '</div>' +
      '</div>'
    const input = /** @type {HTMLInputElement} */ (sidebar.querySelector('#sidebar-search-input'))
    input.value = query
    const rows = /** @type {HTMLElement[]} */ (Array.from(sidebar.querySelectorAll('.store-search__item')))
    for (const r of rows) r.scrollIntoView = vi.fn()
    return { input, rows }
  }

  /** @param {HTMLElement} target @param {string} key @param {KeyboardEventInit} [init] */
  function press(target, key, init = {}) {
    const ev = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...init })
    target.dispatchEvent(ev)
    return ev
  }

  beforeEach(() => {
    document.body.innerHTML = '<div id="htmx-sidebar"></div>'
    sidebar = /** @type {HTMLElement} */ (document.getElementById('htmx-sidebar'))
    opener = {
      open: vi.fn(async () => {}),
      openSought: vi.fn(async () => {}),
      openSoughtAt: vi.fn(async () => {}),
    }
    view = new SidebarView(document, opener).attach()
  })

  afterEach(() => { view.detach(); document.body.innerHTML = '' })

  it('ArrowDown highlights first hit, advances, wraps to first, and scrolls into view', () => {
    const { input, rows } = mountSearchWithResults('q', [
      { container: 'n1' },
      { container: 'n2' },
      { container: 'n3' },
    ])

    const e1 = press(input, 'ArrowDown')
    expect(e1.defaultPrevented).toBe(true)
    expect(rows[0].classList.contains('store-search__item--active')).toBe(true)
    expect(rows[0].getAttribute('aria-selected')).toBe('true')
    expect(rows[0].scrollIntoView).toHaveBeenCalledWith({ block: 'nearest' })

    press(input, 'ArrowDown')
    expect(rows[0].classList.contains('store-search__item--active')).toBe(false)
    expect(rows[0].hasAttribute('aria-selected')).toBe(false)
    expect(rows[1].classList.contains('store-search__item--active')).toBe(true)
    expect(rows[1].scrollIntoView).toHaveBeenCalledWith({ block: 'nearest' })

    press(input, 'ArrowDown')
    expect(rows[2].classList.contains('store-search__item--active')).toBe(true)

    // Wrap last -> first
    press(input, 'ArrowDown')
    expect(rows[2].classList.contains('store-search__item--active')).toBe(false)
    expect(rows[0].classList.contains('store-search__item--active')).toBe(true)
  })

  it('ArrowUp from unselected highlights last hit, steps backward, and wraps to last', () => {
    const { input, rows } = mountSearchWithResults('q', [
      { container: 'n1' },
      { container: 'n2' },
    ])

    const e1 = press(input, 'ArrowUp')
    expect(e1.defaultPrevented).toBe(true)
    expect(rows[1].classList.contains('store-search__item--active')).toBe(true)
    expect(rows[1].getAttribute('aria-selected')).toBe('true')
    expect(rows[1].scrollIntoView).toHaveBeenCalledWith({ block: 'nearest' })

    press(input, 'ArrowUp')
    expect(rows[1].classList.contains('store-search__item--active')).toBe(false)
    expect(rows[0].classList.contains('store-search__item--active')).toBe(true)

    // Wrap first -> last
    press(input, 'ArrowUp')
    expect(rows[0].classList.contains('store-search__item--active')).toBe(false)
    expect(rows[1].classList.contains('store-search__item--active')).toBe(true)
  })

  it.each([
    ['title hit via open', { container: 'n1' }, [[], [], [['n1']]]],
    ['content hit via openSought', { container: 'n2', sought: 'plan' }, [[], [['n2', 'plan']], []]],
    ['addressed hit via openSoughtAt', { container: 'n3', at: 'sieve://n3/p2', sought: 'ledger' }, [[['n3', 'sieve://n3/p2', 'ledger']], [], []]],
  ])('Enter opens the highlighted %s', (_label, item, expected) => {
    const { input } = mountSearchWithResults('plan', [item])
    press(input, 'ArrowDown')
    const ev = press(input, 'Enter')
    expect(ev.defaultPrevented).toBe(true)
    expect([opener.openSoughtAt.mock.calls, opener.openSought.mock.calls, opener.open.mock.calls]).toEqual(expected)
  })

  it('Enter does nothing when no row is highlighted or results are empty', () => {
    const { input } = mountSearchWithResults('plan', [{ container: 'n1' }])
    const e1 = press(input, 'Enter')
    expect(e1.defaultPrevented).toBe(false)
    expect(opener.open).not.toHaveBeenCalled()

    const { input: emptyInput } = mountSearchWithResults('none', [])
    const e2 = press(emptyInput, 'Enter')
    expect(e2.defaultPrevented).toBe(false)
    expect(opener.open).not.toHaveBeenCalled()
  })

  it('typing (input event) clears the active highlight so Enter does not open a stale row', () => {
    const { input, rows } = mountSearchWithResults('plan', [{ container: 'n1' }])
    press(input, 'ArrowDown')
    expect(rows[0].classList.contains('store-search__item--active')).toBe(true)

    input.value = 'plans'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    expect(rows[0].classList.contains('store-search__item--active')).toBe(false)
    expect(rows[0].hasAttribute('aria-selected')).toBe(false)

    const ev = press(input, 'Enter')
    expect(ev.defaultPrevented).toBe(false)
    expect(opener.open).not.toHaveBeenCalled()
  })

  it('Escape prevents default and clicks .store-search__close', () => {
    const { input } = mountSearchWithResults('plan', [{ container: 'n1' }])
    const closeBtn = /** @type {HTMLElement} */ (sidebar.querySelector('.store-search__close'))
    const clicked = vi.fn()
    closeBtn.addEventListener('click', clicked)

    const ev = press(input, 'Escape')
    expect(ev.defaultPrevented).toBe(true)
    expect(clicked).toHaveBeenCalledTimes(1)
  })

  it.each([
    ['ctrlKey', { ctrlKey: true }],
    ['metaKey', { metaKey: true }],
    ['altKey', { altKey: true }],
    ['shiftKey', { shiftKey: true }],
    ['IME isComposing', { isComposing: true }],
    ['IME keyCode 229', { keyCode: 229 }],
  ])('ignores keydowns with %s', (_label, init) => {
    const { input, rows } = mountSearchWithResults('plan', [{ container: 'n1' }])
    const ev = press(input, 'ArrowDown', init)
    expect(ev.defaultPrevented).toBe(false)
    expect(rows[0].classList.contains('store-search__item--active')).toBe(false)
  })

  it('ignores keydowns outside #htmx-sidebar .store-search__input and once detached', () => {
    const { input, rows } = mountSearchWithResults('plan', [{ container: 'n1' }])
    const outside = document.createElement('input')
    outside.className = 'store-search__input'
    document.body.appendChild(outside)

    press(outside, 'ArrowDown')
    expect(rows[0].classList.contains('store-search__item--active')).toBe(false)

    view.detach()
    press(input, 'ArrowDown')
    expect(rows[0].classList.contains('store-search__item--active')).toBe(false)
  })

  it('preserves the highlighted hit across a full #htmx-sidebar invalidation swap by (container, at)', () => {
    const items = [
      { container: 'n1', at: 'sieve://n1/p1', sought: 'plan' },
      { container: 'n1', at: 'sieve://n1/p2', sought: 'plan' },
    ]
    const { input } = mountSearchWithResults('plan', items)
    press(input, 'ArrowDown')
    press(input, 'ArrowDown')

    document.dispatchEvent(new CustomEvent('htmx:beforeSwap', {
      bubbles: true,
      detail: { target: sidebar },
    }))

    const { rows: nextRows } = mountSearchWithResults('plan', items)

    document.dispatchEvent(new CustomEvent('htmx:afterSettle', {
      bubbles: true,
      detail: { target: sidebar },
    }))

    expect(nextRows[0].classList.contains('store-search__item--active')).toBe(false)
    expect(nextRows[1].classList.contains('store-search__item--active')).toBe(true)
    expect(nextRows[1].getAttribute('aria-selected')).toBe('true')
  })

  it('resets the highlight on a #search-results-list query swap', () => {
    const { input } = mountSearchWithResults('plan', [
      { container: 'n1' },
      { container: 'n2' },
    ])
    press(input, 'ArrowDown')
    const list = /** @type {HTMLElement} */ (sidebar.querySelector('#search-results-list'))

    document.dispatchEvent(new CustomEvent('htmx:beforeSwap', {
      bubbles: true,
      detail: { target: list },
    }))

    list.innerHTML =
      '<div class="store-search__item" data-container="n1"><span class="store-search__item-name">Hit 1</span></div>' +
      '<div class="store-search__item" data-container="n2"><span class="store-search__item-name">Hit 2</span></div>'

    document.dispatchEvent(new CustomEvent('htmx:afterSettle', {
      bubbles: true,
      detail: { target: list },
    }))

    const nextRows = sidebar.querySelectorAll('.store-search__item')
    expect(nextRows[0].classList.contains('store-search__item--active')).toBe(false)
    expect(nextRows[1].classList.contains('store-search__item--active')).toBe(false)
  })
})
