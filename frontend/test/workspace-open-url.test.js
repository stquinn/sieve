// workspace-open-url.test.js — openAddress over the real MentionService: Go
// decides what a coordinate opens, and the workspace opens the uuid it answers
// through the bound editor.

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'

vi.mock('@wailsio/runtime', async () => (await import('./helpers/service-rig.js')).fakeWailsRuntime())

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

// openAddress is the WHOLE of what JS knows about a coordinate: hand it over,
// get back a uuid, open that. The grammar is Go's (#75) and the lookup is the
// MentionService's, so these drive the REAL service over the bound editor's
// Resolve — a stubbed resolver would prove nothing about the thing that broke.
describe('SieveWorkspace.openAddress — Go decides what a coordinate opens', () => {
  const UUID = '2f1c9a4e-0b7d-4a11-9c3e-6d5f8b2a1e00'

  /** @returns {{ws: any, services: ReturnType<typeof fakeServices>}} */
  function workspace() {
    const services = fakeServices()
    const ws = new SieveWorkspace(/** @type {any} */ (services))
    return { ws, services }
  }

  it.each([
    ['a container address', 'sieve://' + UUID, ''],
    // The form the retired JS decode dropped on the floor: its guard returned
    // early, so the click did nothing and said nothing.
    ['a block address, opening its container', 'sieve://' + UUID + '/b7', 'b7'],
  ])('asks Go what %s opens and opens the uuid it answers with', async (_name, address, blockId) => {
    const { ws, services } = workspace()
    services.editor.Resolve.mockResolvedValueOnce({ URI: address, UUID, BlockID: blockId, Kind: 'note', Title: '' })
    await ws.openAddress(address)
    expect(services.editor.Resolve).toHaveBeenCalledWith(address)
    expect(services.editor.OpenTab.mock.calls).toEqual([[UUID]])
  })

  it('opens nothing when Go says the address resolves to nothing', async () => {
    const { ws, services } = workspace()
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    services.editor.Resolve.mockRejectedValueOnce(new Error('node: address resolves to nothing'))
    expect(await ws.openAddress('sieve://gone')).toBe(false)
    expect(services.editor.OpenTab).not.toHaveBeenCalled()
  })

  it('an empty address opens nothing and never asks Go', async () => {
    const { ws, services } = workspace()
    expect(await ws.openAddress('')).toBe(false)
    expect(services.editor.Resolve).not.toHaveBeenCalled()
    expect(ajax).not.toHaveBeenCalled()
  })
})
