// @ts-check
import { describe, it, expect, afterEach, vi } from 'vitest'
import { QuickSwitcher } from '../src/static/shell/quick-switcher.js'
import { ContainerKind } from '../src/static/generated/bindings/sieve/sieve/domain/models.js'
import { SearchScope } from '../src/static/generated/bindings/sieve/sieve/editor/models.js'
import { deferred, settle } from './helpers/service-rig.js'

/** @param {Partial<import('../src/static/generated/bindings/sieve/sieve/editor/models.js').SearchHit>} fields */
function hit(fields) {
  return {
    container: 'id-1',
    title: 'Untitled',
    kind: ContainerKind.KindNote,
    type: '',
    folder: '',
    detail: '',
    matched: [],
    at: '',
    isOpen: false,
    ...fields,
  }
}

/** The quick switcher dialog in an otherwise empty page, over a stubbed Search. */
function rig(searchImpl = () => Promise.resolve([])) {
  document.body.innerHTML = '<dialog id="quickswitcher-dialog"><div id="quickswitcher-dialog-content"></div></dialog>'
  const dialog = /** @type {any} */ (document.getElementById('quickswitcher-dialog'))
  dialog.showModal = vi.fn(() => { dialog.open = true })
  dialog.close = vi.fn(() => {
    if (!dialog.open) return
    dialog.open = false
    dialog.dispatchEvent(new Event('close'))
  })
  const workspace = { Search: vi.fn(searchImpl) }
  const open = vi.fn()
  const switcher = new QuickSwitcher(document, workspace, open)
  return { dialog, workspace, open, switcher }
}

const input = () => /** @type {HTMLInputElement} */ (document.querySelector('.quick-switch__input'))
const items = () => /** @type {HTMLElement[]} */ ([...document.querySelectorAll('.quick-switch__item')])
const active = () => /** @type {HTMLElement|null} */ (document.querySelector('.quick-switch__item--active'))

/** @param {string} key */
function press(key) {
  const ev = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true })
  input().dispatchEvent(ev)
  return ev
}

/** @param {string} value */
function type(value) {
  const el = input()
  el.value = value
  el.dispatchEvent(new Event('input', { bubbles: true }))
}

describe('QuickSwitcher — the quick switcher modal dialog over bound Workspace.Search', () => {
  afterEach(() => { vi.restoreAllMocks(); document.body.innerHTML = '' })

  it('shows modal, focuses the input, searches with empty query, and draws icons, open badge, folder and escaped text', async () => {
    const hits = [
      hit({ container: 'buf-1', title: 'Scratch <draft>', kind: ContainerKind.KindBuffer, isOpen: true }),
      hit({ container: 'note-1', title: 'Auth & Design', kind: ContainerKind.KindNote, folder: 'eng/auth', isOpen: false }),
      hit({ container: 'nb-1', title: 'Kitchen plans', kind: ContainerKind.NotebookKind }),
      hit({ container: 'live-1', title: 'Live ink', kind: ContainerKind.KindLive }),
    ]
    const { dialog, workspace, switcher } = rig(() => Promise.resolve(hits))

    await switcher.show()

    expect(dialog.showModal).toHaveBeenCalledTimes(1)
    expect(document.activeElement).toBe(input())
    expect(workspace.Search.mock.calls).toEqual([[SearchScope.SearchQuickSwitcher, '']])

    const rows = items()
    expect(rows.map((r) => r.dataset.container)).toEqual(['buf-1', 'note-1', 'nb-1', 'live-1'])
    expect(rows[0].querySelector('.quick-switch__name')?.textContent).toContain('Scratch <draft>')
    expect(rows[0].querySelector('.quick-switch__badge')?.textContent).toBe('open')
    expect(rows[0].querySelector('.quick-switch__path')).toBeNull()
    expect(rows[0].querySelector('.quick-switch__icon')?.innerHTML).toContain('M18.5 2.5')

    expect(rows[1].querySelector('.quick-switch__name')?.textContent).toContain('Auth & Design')
    expect(rows[1].querySelector('.quick-switch__badge')).toBeNull()
    expect(rows[1].querySelector('.quick-switch__path')?.textContent).toBe('eng/auth')
    expect(rows[1].querySelector('.quick-switch__icon')?.innerHTML).not.toContain('M18.5 2.5')

    expect(rows[2].querySelector('.quick-switch__icon')?.innerHTML).toContain('M12 20h9')
    expect(rows[3].querySelector('.quick-switch__icon')?.innerHTML).toContain('cx="12"')
    expect(active()?.dataset.container).toBe('buf-1')
  })

  it('moves selection with ArrowDown and ArrowUp (wrapping), and opens the active hit on Enter', async () => {
    const hits = [
      hit({ container: 'a', title: 'Alpha' }),
      hit({ container: 'b', title: 'Beta' }),
      hit({ container: 'c', title: 'Gamma' }),
    ]
    const { dialog, open, switcher } = rig(() => Promise.resolve(hits))
    await switcher.show()

    expect(active()?.dataset.container).toBe('a')
    expect(press('ArrowDown').defaultPrevented).toBe(true)
    expect(active()?.dataset.container).toBe('b')
    press('ArrowDown')
    expect(active()?.dataset.container).toBe('c')
    press('ArrowDown')
    expect(active()?.dataset.container).toBe('a')

    expect(press('ArrowUp').defaultPrevented).toBe(true)
    expect(active()?.dataset.container).toBe('c')
    press('ArrowUp')
    expect(active()?.dataset.container).toBe('b')

    expect(press('Enter').defaultPrevented).toBe(true)
    expect(open).toHaveBeenCalledWith('b')
    expect(dialog.close).toHaveBeenCalledTimes(1)
  })

  it('opens a hit on click and closes on Escape or backdrop click', async () => {
    const hits = [
      hit({ container: 'a', title: 'Alpha' }),
      hit({ container: 'b', title: 'Beta' }),
    ]
    const { dialog, open, switcher } = rig(() => Promise.resolve(hits))
    await switcher.show()

    items()[1].click()
    expect(open).toHaveBeenCalledWith('b')
    expect(dialog.close).toHaveBeenCalledTimes(1)

    await switcher.show()
    press('Escape')
    expect(dialog.close).toHaveBeenCalledTimes(2)
    expect(open).toHaveBeenCalledTimes(1)

    await switcher.show()
    dialog.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    expect(dialog.close).toHaveBeenCalledTimes(3)
  })

  it('shows an escaped empty message when nothing matches, and Escape still closes', async () => {
    const { dialog, switcher } = rig(() => Promise.resolve([]))
    await switcher.show()
    type('<missing>')
    await settle()

    expect(document.querySelector('.quick-switch__empty')?.textContent).toBe('No files found matching "<missing>"')
    press('ArrowDown')
    press('Enter')
    press('Escape')
    expect(dialog.close).toHaveBeenCalledTimes(1)
  })

  it('drops a slow answer when a newer query has already been issued', async () => {
    const initial = deferred()
    const slow = deferred()
    const fast = deferred()
    const calls = [initial, slow, fast]
    let i = 0
    const { switcher } = rig(() => calls[i++].promise)

    const opening = switcher.show()
    initial.resolve([hit({ container: 'init', title: 'Initial' })])
    await opening
    expect(items().map((r) => r.dataset.container)).toEqual(['init'])

    type('a')
    type('auth')

    fast.resolve([hit({ container: 'newer', title: 'Auth Design' })])
    await settle()
    expect(items().map((r) => r.dataset.container)).toEqual(['newer'])

    slow.resolve([hit({ container: 'stale', title: 'All Notes' })])
    await settle()
    expect(items().map((r) => r.dataset.container)).toEqual(['newer'])
  })

  it('drops an in-flight answer that arrives after the dialog closes', async () => {
    const pending = deferred()
    const { dialog, switcher } = rig(() => pending.promise)

    const opening = switcher.show()
    dialog.close()
    pending.resolve([hit({ container: 'late', title: 'Late' })])
    await opening

    expect(items()).toEqual([])
  })

  it('shows nothing when the page has no quick switcher dialog', async () => {
    document.body.innerHTML = ''
    const workspace = { Search: vi.fn(() => Promise.resolve([])) }
    await expect(new QuickSwitcher(document, workspace, vi.fn()).show()).resolves.toBeUndefined()
    expect(workspace.Search).not.toHaveBeenCalled()
  })
})
