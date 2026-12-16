// @ts-check
// tab-strip.test.js — TabStrip paints the strip from the session Go gives the
// page, and turns its gestures into the workspace's verbs.

import { describe, it, expect, beforeEach, vi } from 'vitest'
import { TabStrip } from '../src/static/shell/tab-strip.js'
import { SieveIcons } from '../src/static/base/icons.js'
import { pageSession } from './helpers/service-rig.js'

/** @type {HTMLElement} */ let host
/** @type {{open: import('vitest').Mock, close: import('vitest').Mock, newNote: import('vitest').Mock}} */ let verbs
/** @type {Set<string>} */ let edited
/** @type {TabStrip} */ let strip

beforeEach(() => {
  document.body.innerHTML = '<div id="htmx-tabbar"></div>'
  host = /** @type {HTMLElement} */ (document.getElementById('htmx-tabbar'))
  verbs = { open: vi.fn(), close: vi.fn(), newNote: vi.fn() }
  edited = new Set()
  strip = new TabStrip(host, verbs, (uuid) => edited.has(uuid)).attach()
})

/** @param {string} id @returns {HTMLElement} the tab of id */
const tabOf = (id) => /** @type {HTMLElement} */ (host.querySelector('[data-tab-id="' + id + '"]'))

describe('TabStrip.paint', () => {
  it('paints each tab in order inside #tabs-area, then the overflow button, the new-tab button and the spacer', () => {
    strip.paint(pageSession(['a', 'b', 'c'], 'b'))
    expect([...host.children].map((el) => el.id || el.getAttribute('aria-label'))).toEqual(['tabs-area', 'tab-overflow', 'New tab', 'tab-spacer'])
    expect([...host.querySelectorAll('#tabs-area > [data-tab-id]')].map((el) => /** @type {HTMLElement} */ (el).dataset.tabIdx)).toEqual(['0', '1', '2'])
    expect(/** @type {HTMLElement} */ (host.querySelector('#tab-overflow')).style.display).toBe('none')
    expect(host.querySelector('#tab-overflow-btn')?.textContent).toBe('▼ 0')
  })

  it('marks the active tab, and gives each tab what its readers read of it', () => {
    strip.paint(pageSession(['a', 'b'], 'b', { lastViewed: 1700, intent: 'keep', name: 'Plans' }))
    const [a, b] = [tabOf('a'), tabOf('b')]
    expect({ ...b.dataset }).toEqual({
      tabId: 'b', tabIdx: '1', tabKind: 'note', tabViewed: '1700', tabActive: 'true',
      ctxId: 'b', ctxType: 'note', ctxName: 'Plans', ctxIntent: 'keep', ctxIsDir: 'false', ctxIsTab: 'true',
    })
    expect(a.dataset.tabActive).toBeUndefined()
    expect([a.getAttribute('draggable'), a.className]).toEqual(['true', 'flex items-stretch shrink-0 w-[250px]'])
  })

  it.each([
    ['active', 'b', ' bg-tn-bg text-tn-text border-t-tn-blue border-b-tn-bg', ''],
    ['inactive', 'a', ' bg-tn-bg-dark text-tn-text-dim hover:bg-tn-bg hover:text-tn-text border-t-transparent border-b-transparent', ' opacity-70'],
  ])('styles an %s tab as the strip always has', (_name, id, look, dim) => {
    strip.paint(pageSession(['a', 'b'], 'b'))
    const inner = /** @type {HTMLElement} */ (tabOf(id).firstElementChild)
    expect(inner.className).toBe('group flex items-center gap-1.5 pl-3 pr-1.5 h-full cursor-pointer w-full text-[14px] select-none transition-colors border-solid border-0 border-r-[1px] border-r-white/10 -mb-[2px] border-t-2 border-b-2 overflow-hidden' + look)
    expect(inner.querySelector('[data-tab-label]')?.className).toBe('flex-1 overflow-hidden text-ellipsis whitespace-nowrap min-w-0 text-left' + dim)
  })

  it.each([
    ['a note', { kind: 'note' }, 'note'],
    ['a buffer', { kind: 'buffer' }, 'note'],
    ['a prompt', { kind: 'prompt' }, 'prompt'],
    ['a notebook', { kind: 'digital-note' }, 'notebook'],
    ['the Live view', { kind: 'ink-live' }, 'inkLive'],
    ['a chat', { kind: 'chat' }, 'chat'],
    ['any other container', { kind: 'code' }, 'tab'],
  ])('offers %s its own menu', (_name, tab, menu) => {
    strip.paint(pageSession(['a'], 'a', tab))
    expect(tabOf('a').dataset.ctxType).toBe(menu)
  })

  it.each([
    ['a tab meant for the trash, whatever its kind: a red dot, dimmed when inactive', { kind: 'chat', intent: 'trash' }, 'span.bg-tn-red.rounded-full.opacity-40'],
    ['a notebook: the ink note icon, dimmed', { kind: 'digital-note' }, 'span.flex.opacity-40 > svg'],
    ['the Live view: the live icon in the accent red', { kind: 'ink-live' }, 'span.flex[style="color:var(--theme-accentRed);"] > svg'],
    ['a chat: its CHAT tag', { kind: 'chat' }, 'span.font-mono.text-tn-teal[data-tab-tag="chat"]'],
    ['a filed document: the filled page, masked by its own id', { status: 'filed' }, 'svg > defs > mask#doc-mask-a'],
    ['an unfiled document: the outlined page', { status: 'unfiled' }, 'svg[stroke="currentColor"] > polyline'],
  ])('draws for %s', (_name, tab, icon) => {
    strip.paint(pageSession(['a', 'b'], 'b', tab))
    const box = /** @type {HTMLElement} */ (tabOf('a').querySelector('.tab-icon-normal'))
    expect(box.querySelector(icon)).not.toBeNull()
    expect(box.children).toHaveLength(1)
    expect(tabOf('a').querySelector('.tab-spinner.hidden.animate-spin')).not.toBeNull()
  })

  it('draws the ink icons from the icon set', () => {
    strip.paint(pageSession(['a', 'b'], 'b', { kind: 'digital-note' }))
    const drawn = document.createElement('span')
    drawn.innerHTML = SieveIcons.inkNote
    expect(tabOf('a').querySelector('.tab-icon-normal span')?.innerHTML).toBe(drawn.innerHTML)
  })

  it('gives a chat\'s icon box room for its tag, and any other a fixed width', () => {
    strip.paint({ ...pageSession(['a', 'b'], 'b'), tabs: [pageSession(['a'], 'a', { kind: 'chat' }).tabs[0], pageSession(['b']).tabs[0]] })
    const box = (/** @type {string} */ id) => /** @type {HTMLElement} */ (tabOf(id).querySelector('.tab-icon-normal')?.parentElement).className
    expect([box('a'), box('b')]).toEqual([
      'flex items-center justify-center relative min-w-[1rem] h-4 shrink-0',
      'flex items-center justify-center relative w-4 h-4 shrink-0',
    ])
  })

  it('shows a tab\'s name, Untitled when it has none, escaped, and an M for a tab in markdown', () => {
    strip.paint({ ...pageSession(['a', 'b'], 'b'), tabs: [
      pageSession(['a'], 'a', { name: '<b>"Q&A"</b>', mode: 'markdown' }).tabs[0],
      pageSession(['b']).tabs[0],
    ] })
    expect([tabOf('a').querySelector('[data-tab-label]')?.textContent, tabOf('a').dataset.ctxName]).toEqual(['<b>"Q&A"</b>', '<b>"Q&A"</b>'])
    expect(tabOf('b').querySelector('[data-tab-label]')?.textContent).toBe('Untitled')
    const badge = (/** @type {string} */ id) => [...tabOf(id).querySelectorAll('span')].filter((el) => el.textContent === 'M')
    expect([badge('a').length, badge('b').length]).toEqual([1, 0])
  })

  it('marks each tab edited as the workspace says, when painted and when told', () => {
    edited.add('a')
    strip.paint(pageSession(['a', 'b'], 'b'))
    const marked = () => [...host.querySelectorAll('[data-tab-id]')]
      .filter((el) => !(/** @type {HTMLElement} */ (el.querySelector('[data-tab-edited]'))).hidden)
      .map((el) => /** @type {HTMLElement} */ (el).dataset.tabId)
    expect(marked()).toEqual(['a'])
    edited.add('b')
    edited.delete('a')
    strip.markEdited('b')
    strip.markEdited('a')
    strip.markEdited('nothing')
    expect(marked()).toEqual(['b'])
  })

  it('tells that it painted, bubbling, only when what it paints changed', () => {
    const painted = vi.fn()
    document.addEventListener(TabStrip.PAINTED, painted)
    strip.paint(pageSession(['a'], 'a'))
    strip.paint(pageSession(['a'], 'a'))
    strip.paint(pageSession(['a'], 'a', { scroll: 300 }))
    strip.paint(pageSession(['a'], 'a', { name: 'Plans' }))
    document.removeEventListener(TabStrip.PAINTED, painted)
    expect(painted).toHaveBeenCalledTimes(2)
  })
})

describe('TabStrip gestures', () => {
  /** @param {Element} el @param {number} button */
  const press = (el, button) => el.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, button }))

  it.each([
    ['the main button on a tab opens it', (/** @type {HTMLElement} */ tab) => press(/** @type {Element} */ (tab.querySelector('[data-tab-label]')), 0), [['b']], []],
    ['another button on a tab opens nothing', (/** @type {HTMLElement} */ tab) => press(tab, 2), [], []],
    ['a press on its close button closes it, and opens nothing', (/** @type {HTMLElement} */ tab) => press(/** @type {Element} */ (tab.querySelector('[aria-label="Close tab"]')), 0), [], [['b']]],
  ])('%s', (_name, gesture, opened, closed) => {
    strip.paint(pageSession(['a', 'b'], 'a'))
    const outside = vi.fn()
    document.addEventListener('mousedown', outside)
    gesture(tabOf('b'))
    document.removeEventListener('mousedown', outside)
    expect([verbs.open.mock.calls, verbs.close.mock.calls]).toEqual([opened, closed])
    expect(outside).toHaveBeenCalledTimes(closed.length ? 0 : 1)
  })

  it('a click on the new-tab button makes a note', () => {
    strip.paint(pageSession(['a'], 'a'))
    ;/** @type {HTMLElement} */ (host.querySelector('[aria-label="New tab"]')).click()
    expect(verbs.newNote).toHaveBeenCalledTimes(1)
  })
})
