// @ts-check
// meta-panel-parts.test.js — the Meta panel speaks of the part the active tab's lens is at.
import { describe, it, expect, beforeEach } from 'vitest'
import { MetaPanelParts } from '../src/static/shell/meta-panel-parts.js'

const P1 = 'sieve://note/p1', P2 = 'sieve://note/p2', P3 = 'sieve://note/p3'

/** The Meta panel as the server renders a notebook whose first two pages have tags, each a flex row. */
const PANEL = `<div data-meta-parts>
  <div class="flex" data-meta-part="${P1}">kitchen</div>
  <div class="flex" data-meta-part="${P2}">garden</div>
  <div data-meta-part-none>none</div>
</div>`

/** A tab whose lens is at `address`, and which tells its listeners when moved. @param {string|null} address */
function tabAt(address) {
  /** @type {Array<() => void>} */ let listeners = []
  return {
    address,
    getSelectionContext() { return { address: this.address } },
    /** @param {() => void} fn */
    onSelectionUpdate(fn) { listeners.push(fn); return () => { listeners = listeners.filter((l) => l !== fn) } },
    /** @param {string|null} to */
    move(to) { this.address = to; for (const fn of listeners) fn() },
    get heard() { return listeners.length },
  }
}

describe('MetaPanelParts', () => {
  /** @type {ReturnType<typeof tabAt>|null} */ let active = null
  /** @type {Array<(tab: any) => void>} */ let switched = []
  const ws = { get activeTab() { return active }, onActiveTabChanged: (/** @type {(tab: any) => void} */ fn) => { switched.push(fn) } }
  /** The text of what the panel shows, as laid out: Tailwind's `.flex` outranks the `hidden` attribute. */
  const shown = () => [...document.querySelectorAll('[data-meta-parts] > *')].filter((el) => getComputedStyle(el).display !== 'none').map((el) => el.textContent)
  /** The server swaps the panel in again. */
  const settle = () => {
    const panel = /** @type {HTMLElement} */ (document.getElementById('htmx-meta-panel'))
    panel.innerHTML = PANEL
    document.dispatchEvent(new CustomEvent('htmx:afterSettle', { detail: { target: panel } }))
  }
  /** Makes `tab` the active tab. @param {ReturnType<typeof tabAt>|null} tab */
  const activate = (tab) => { active = tab; for (const fn of switched) fn(tab) }

  beforeEach(() => {
    document.head.innerHTML = '<style>[hidden] { display: none } .flex { display: flex }</style>'
    document.body.innerHTML = `<div id="htmx-meta-panel">${PANEL}</div>`
    active = tabAt(P1)
    switched = []
    new MetaPanelParts(/** @type {any} */ (ws))
  })

  it.each([
    ['a part that has something to say', P1, ['kitchen']],
    ['another', P2, ['garden']],
    ['a part with nothing to say', P3, ['none']],
    ['no part', null, ['kitchen', 'garden']],
  ])('shows what the panel says of %s', (_name, address, want) => {
    /** @type {ReturnType<typeof tabAt>} */ (active).move(address)
    expect(shown()).toEqual(want)
  })

  it('follows the lens as it moves, the panel as it settles, and the tab shown', () => {
    const first = /** @type {ReturnType<typeof tabAt>} */ (active)
    expect(shown()).toEqual(['kitchen'])
    first.move(P2)
    expect(shown()).toEqual(['garden'])
    settle()
    expect(shown()).toEqual(['garden'])
    const other = tabAt(P3)
    activate(other)
    expect([shown(), first.heard, other.heard]).toEqual([['none'], 0, 1])
    activate(null)
    expect([shown(), other.heard]).toEqual([['kitchen', 'garden'], 0])
  })
})
