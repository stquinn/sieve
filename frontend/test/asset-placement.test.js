// @ts-check
// AssetPlacement — the Assets tab's Insert and drag. Both build the same paste:
// an asset the row names a holder for travels as that block's sieve view (the
// server shares the file and carries the description), any other as its address
// (the server adopts the file).

import { describe, it, expect, afterEach, vi } from 'vitest'
import { AssetPlacement } from '../src/static/shell/asset-placement.js'
import { FakeLensHost } from './helpers/fake-lens-host.js'
import { ASSET_DRAG_TYPE } from '../src/static/contract/container-provider.js'

const DOC = 'doc-1'
const ADDRESS = 'sieve://doc-1/holiday.png'
const HOLDER = { id: 'img-1', kind: 'smart-image', attrs: { id: 'img-1', src: ADDRESS, title: 'holiday.png', summary: 'A beach' } }
const FILE_HOLDER = { id: 'ref-1', kind: 'reference', attrs: { id: 'ref-1', uri: 'sieve://doc-1/plan.pdf', cache: { title: 'plan.pdf', mime: 'application/pdf' } } }

function workspace({ uuid = DOC, blocks = [HOLDER, FILE_HOLDER] } = {}) {
  const editor = { pasteEntries: vi.fn(() => Promise.resolve('block')) }
  const provider = { getBlock: vi.fn((id) => blocks.find((b) => b.id === id) || null) }
  const lensHost = new FakeLensHost()
  return {
    editor,
    provider,
    lensHost,
    ws: {
      activeTab: { uuid, editor, mount: { provider } },
      activeBlockEditor: () => editor,
    },
  }
}

/** One Assets tab row, as the server renders it. A row of a read-only
 *  container carries no Insert, no Delete and no drag. */
function row({ document: doc = DOC, holder = '', name = 'holiday.png', inUse = false, inUseHint = 'Held by a block in this document', readOnly = false } = {}) {
  const list = document.createElement('div')
  list.setAttribute('data-asset-document', doc)
  const deleteBtn = readOnly ? ''
    : inUse
      ? `<button data-asset-delete disabled title="${inUseHint}">Delete</button>`
      : `<button data-asset-delete data-action="delete-asset" data-uuid="${doc}" data-key="holiday.png">Delete</button>`
  list.innerHTML = `<div data-asset-row data-asset-address="${ADDRESS}" data-asset-holder="${holder}" data-asset-name="${name}"${readOnly ? '' : ' draggable="true"'}>
    ${readOnly ? '' : '<button data-asset-insert>Insert</button>'}
    <button data-asset-export>Export</button>
    ${deleteBtn}
  </div>`
  document.body.appendChild(list)
  return /** @type {HTMLElement} */ (list.firstElementChild)
}

afterEach(() => { document.body.innerHTML = '' })

describe('AssetPlacement.entriesFor', () => {
  it.each([
    ['an unused asset is its address', '', null, [{ mimeType: 'text/uri-list', content: ADDRESS }]],
    ['an asset whose holder the document no longer holds is its address', 'img-1', { blocks: [] }, [{ mimeType: 'text/uri-list', content: ADDRESS }]],
    ['an asset a smart-image holds is that block\'s view', 'img-1', null, [{
      mimeType: 'sieve/smart-image',
      content: JSON.stringify(Object.assign({}, HOLDER.attrs, { kind: 'smart-image' })),
      context: { container: DOC },
    }]],
    ['a file a reference holds is that block\'s view', 'ref-1', null, [{
      mimeType: 'sieve/reference',
      content: JSON.stringify(Object.assign({}, FILE_HOLDER.attrs, { kind: 'reference' })),
      context: { container: DOC },
    }]],
  ])('%s', (_name, holder, wsOpts, want) => {
    const { ws, lensHost } = workspace(wsOpts || {})
    expect(new AssetPlacement(ws, lensHost).entriesFor(row({ holder }))).toEqual(want)
  })

  it('nothing when the row is another document\'s', () => {
    const { ws, lensHost } = workspace()
    expect(new AssetPlacement(ws, lensHost).entriesFor(row({ document: 'doc-2' }))).toBeNull()
  })
})

describe('AssetPlacement gestures, delegated from a stable ancestor', () => {
  it('Insert hands the entries to the active editor', () => {
    const { ws, lensHost, editor } = workspace()
    const placement = new AssetPlacement(ws, lensHost).attach()
    row().querySelector('[data-asset-insert]').dispatchEvent(new MouseEvent('click', { bubbles: true }))
    expect(editor.pasteEntries).toHaveBeenCalledWith([{ mimeType: 'text/uri-list', content: ADDRESS }])
    placement.detach()
  })

  it('Export hands the lensHost the row\'s address', () => {
    const { ws, lensHost } = workspace()
    const placement = new AssetPlacement(ws, lensHost).attach()
    row().querySelector('[data-asset-export]')?.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    expect(lensHost.desktop.ExportAsset).toHaveBeenCalledWith(ADDRESS)
    placement.detach()
  })

  it.each([
    ['Show in Files', 2, 'RevealAsset', 'the file reveals nothing'],
    ['Export…', 3, 'ExportAsset', 'the file exports nothing'],
  ])('%s that Go refuses is warned about with the address, and is no unhandled rejection', async (_label, index, verb, message) => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const { ws, lensHost } = workspace()
    lensHost.desktop[verb].mockRejectedValueOnce(new Error('no file manager'))
    const placement = new AssetPlacement(ws, lensHost).attach()
    let menuDetail = null
    const onMenu = (e) => { menuDetail = e.detail }
    document.addEventListener('sieve:contextmenu', onMenu)
    row().dispatchEvent(new MouseEvent('contextmenu', { bubbles: true }))
    menuDetail.context.items[index].action()
    await Promise.resolve()
    await Promise.resolve()
    expect(warn.mock.calls.map((c) => [String(c[0]).includes(message), c[1]])).toEqual([[true, ADDRESS]])
    document.removeEventListener('sieve:contextmenu', onMenu)
    placement.detach()
    warn.mockRestore()
  })

  it('a right-click dispatches sieve:contextmenu with items acting on the row\'s address', () => {
    const { ws, lensHost, editor } = workspace()
    const placement = new AssetPlacement(ws, lensHost).attach()
    let menuDetail = null
    const onMenu = (e) => { menuDetail = e.detail }
    document.addEventListener('sieve:contextmenu', onMenu)

    const r = row({ name: 'holiday.png' })
    r.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, clientX: 42, clientY: 84 }))

    expect(menuDetail).toBeTruthy()
    expect(menuDetail.x).toBe(42)
    expect(menuDetail.y).toBe(84)
    expect(menuDetail.context.type).toBe('sieveBlock')

    const items = menuDetail.context.items
    expect(items.map((i) => i.label || i.type)).toEqual([
      'holiday.png',
      'Open',
      'Show in Files',
      'Export…',
      'Copy Address',
      'divider',
      'Insert',
      'Delete…',
    ])

    // Header
    expect(items[0]).toEqual({ type: 'header', label: 'holiday.png' })

    // Open
    items[1].action()
    expect(lensHost.tabs.open).toHaveBeenCalledWith(ADDRESS)

    // Show in Files
    items[2].action()
    expect(lensHost.desktop.RevealAsset).toHaveBeenCalledWith(ADDRESS)

    // Export…
    items[3].action()
    expect(lensHost.desktop.ExportAsset).toHaveBeenCalledWith(ADDRESS)

    // Copy Address
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    items[4].action()
    expect(writeText).toHaveBeenCalledWith(ADDRESS)

    // Insert
    items[6].action()
    expect(editor.pasteEntries).toHaveBeenCalledWith([{ mimeType: 'text/uri-list', content: ADDRESS }])

    // Delete (not in use)
    const deleteBtn = r.querySelector('[data-asset-delete]')
    const clickSpy = vi.spyOn(deleteBtn, 'click')
    items[7].action()
    expect(clickSpy).toHaveBeenCalled()

    document.removeEventListener('sieve:contextmenu', onMenu)
    placement.detach()
  })

  it.each([
    ['a writable row', false],
    ['a read-only row', true],
  ])('a double-click on %s opens the asset; on one of its buttons it does not', (_name, readOnly) => {
    const { ws, lensHost } = workspace()
    const placement = new AssetPlacement(ws, lensHost).attach()
    const r = row({ readOnly })
    r.dispatchEvent(new MouseEvent('dblclick', { bubbles: true, cancelable: true }))
    expect(lensHost.tabs.open.mock.calls).toEqual([[ADDRESS]])
    const exportBtn = /** @type {HTMLElement} */ (r.querySelector('[data-asset-export]'))
    exportBtn.dispatchEvent(new MouseEvent('dblclick', { bubbles: true, cancelable: true }))
    expect(lensHost.tabs.open.mock.calls).toEqual([[ADDRESS]])
    placement.detach()
  })

  it('a read-only container\'s row offers only what it carries: no Insert, no Delete', () => {
    const { ws, lensHost } = workspace()
    const placement = new AssetPlacement(ws, lensHost).attach()
    let menuDetail = null
    const onMenu = (e) => { menuDetail = e.detail }
    document.addEventListener('sieve:contextmenu', onMenu)

    row({ readOnly: true }).dispatchEvent(new MouseEvent('contextmenu', { bubbles: true }))

    const items = menuDetail.context.items
    expect(items.map((i) => i.label || i.type)).toEqual(['holiday.png', 'Open', 'Show in Files', 'Export…', 'Copy Address'])
    items[3].action()
    expect(lensHost.desktop.ExportAsset).toHaveBeenCalledWith(ADDRESS)

    document.removeEventListener('sieve:contextmenu', onMenu)
    placement.detach()
  })

  it('Delete is disabled when the asset is in use', () => {
    const { ws, lensHost } = workspace()
    const placement = new AssetPlacement(ws, lensHost).attach()
    let menuDetail = null
    const onMenu = (e) => { menuDetail = e.detail }
    document.addEventListener('sieve:contextmenu', onMenu)

    const r = row({ inUse: true, inUseHint: 'Used in 1 block' })
    r.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true }))

    expect(menuDetail).toBeTruthy()
    const deleteItem = menuDetail.context.items.find((i) => i.label === 'Delete…')
    expect(deleteItem.disabled).toBe(true)
    expect(deleteItem.hint).toBe('Used in 1 block')

    document.removeEventListener('sieve:contextmenu', onMenu)
    placement.detach()
  })

  it('a drag carries the same entries under the private type', () => {
    const { ws, lensHost } = workspace()
    const placement = new AssetPlacement(ws, lensHost).attach()
    const setData = vi.fn()
    const event = new Event('dragstart', { bubbles: true, cancelable: true })
    Object.defineProperty(event, 'dataTransfer', { value: { setData, effectAllowed: '' } })
    row({ holder: 'img-1' }).dispatchEvent(event)
    expect(setData).toHaveBeenCalledWith(ASSET_DRAG_TYPE, JSON.stringify(new AssetPlacement(ws, lensHost).entriesFor(document.querySelector('[data-asset-row]'))))
    expect(event.defaultPrevented).toBe(false)
    placement.detach()
  })

  it('a drag with nothing to place is refused', () => {
    const { ws, lensHost } = workspace()
    const placement = new AssetPlacement(ws, lensHost).attach()
    const event = new Event('dragstart', { bubbles: true, cancelable: true })
    Object.defineProperty(event, 'dataTransfer', { value: { setData: vi.fn(), effectAllowed: '' } })
    row({ document: 'doc-2' }).dispatchEvent(event)
    expect(event.defaultPrevented).toBe(true)
    placement.detach()
  })
})
