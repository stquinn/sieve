// workspace-open-url.test.js — openAddress over the bound desktop: Go decides
// what an address opens, and the workspace presents the tab it answers.

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'


// Workspace pulls its children at module-eval; SieveTab and the lens table drag in the editor →
// TipTap chain, which the bare test vendor bag can't build. open()/close() only
// touch window.htmx, so stub the children out (surfaces/ai-target pattern).
vi.mock('../src/static/shell/tab.js', () => ({ SieveTab: class {} }))
vi.mock('../src/static/lens/document-editor/note-editor.js', () => ({ NoteEditor: class {} }))
vi.mock('../src/static/lens/document-editor/context-menu.js', () => ({ EditorContextMenu: class { register() { return this } } }))
vi.mock('../src/static/lens/prompt/prompt-editor.js', () => ({ PromptEditor: class {} }))
vi.mock('../src/static/shell/ask-panel.js', () => ({ AskPanel: class { pinFor() {} } }))
vi.mock('../src/static/shell/insert-dialogs.js', () => ({ InsertDialogs: class {} }))
vi.mock('../src/static/shell/find-dialog.js', () => ({ FindDialog: class {} }))
vi.mock('../src/static/shell/status-bar.js', () => ({ StatusBar: class {} }))

import { SieveWorkspace } from '../src/static/shell/workspace.js'
import { fakeServices } from './helpers/service-rig.js'

let ajax

beforeEach(() => {
  ajax = vi.fn(() => Promise.resolve())
  // @ts-ignore — minimal htmx stub; an open's present swaps and settles at once.
  window.htmx = { ajax, swap: (_target, _content, _spec, swapOptions) => swapOptions.afterSettleCallback() }
  // @ts-ignore
  global.fetch = vi.fn(() => Promise.resolve({ ok: true, text: () => Promise.resolve('') }))
})

afterEach(() => {
  // @ts-ignore
  delete window.htmx
  vi.restoreAllMocks()
})

// openAddress is the WHOLE of what JS knows about an address: hand it to the
// bound desktop's Open, which decides what opening it is, and present the tab Go
// answers when it answers one.
describe('SieveWorkspace.openAddress — Go decides what an address opens', () => {
  const UUID = '2f1c9a4e-0b7d-4a11-9c3e-6d5f8b2a1e00'

  /** @returns {{ws: any, services: ReturnType<typeof fakeServices>}} */
  function workspace() {
    const services = fakeServices()
    const ws = new SieveWorkspace(/** @type {any} */ (services))
    return { ws, services }
  }

  /** @returns {string[]} the views fetched */
  const fetched = () => /** @type {any} */ (global.fetch).mock.calls.map((/** @type {any[]} */ c) => c[0])

  it.each([
    ['a container address: its tab, presented', 'sieve://' + UUID, { tab: { id: UUID, mode: 'wysiwyg' }, leaf: '' }, ['/ui/views/tabs', '/ui/views/editor?uuid=' + UUID + '&mode=wysiwyg']],
    ['a block address: its container\'s tab, presented', 'sieve://' + UUID + '/b7', { tab: { id: UUID, mode: 'wysiwyg' }, leaf: 'b7' }, ['/ui/views/tabs', '/ui/views/editor?uuid=' + UUID + '&mode=wysiwyg']],
    ['a file or a web page, which the desktop opened: nothing presented', 'https://example.com/a', { tab: null, leaf: '' }, []],
  ])('hands Go %s', async (_name, address, opened, views) => {
    const { ws, services } = workspace()
    services.desktop.Open.mockResolvedValueOnce(opened)
    expect(await ws.openAddress(address)).toBe(true)
    expect(services.desktop.Open.mock.calls).toEqual([[address]])
    expect(fetched()).toEqual(views)
    expect(services.editor.OpenTab).not.toHaveBeenCalled()
  })

  it('opens nothing when Go refuses the address', async () => {
    const { ws, services } = workspace()
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    services.desktop.Open.mockRejectedValueOnce(new Error('open: node: address resolves to nothing'))
    expect(await ws.openAddress('sieve://gone')).toBe(false)
    expect(fetched()).toEqual([])
  })

  it('an empty address opens nothing and never asks Go', async () => {
    const { ws, services } = workspace()
    expect(await ws.openAddress('')).toBe(false)
    expect(services.desktop.Open).not.toHaveBeenCalled()
    expect(ajax).not.toHaveBeenCalled()
  })
})
