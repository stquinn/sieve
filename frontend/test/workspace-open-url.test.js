// workspace-open-url.test.js — openAddress over the bound desktop: Go decides
// what an address opens, and the workspace reads the session when it opened a tab.

import { describe, it, expect, afterEach, vi } from 'vitest'


// Workspace pulls its children at module-eval; SieveTab and the lens table drag in the editor →
// TipTap chain, which the bare test vendor bag can't build. openAddress mounts
// nothing here, so stub the children out (surfaces/ai-target pattern).
vi.mock('../src/static/shell/tab.js', () => ({ SieveTab: class {} }))
vi.mock('../src/static/lens/document-editor/note-editor.js', () => ({ NoteEditor: class {} }))
vi.mock('../src/static/lens/document-editor/context-menu.js', () => ({ EditorContextMenu: class { register() { return this } } }))
vi.mock('../src/static/lens/prompt/prompt-editor.js', () => ({ PromptEditor: class {} }))
vi.mock('../src/static/shell/ask-panel.js', () => ({ AskPanel: class { pinFor() {} } }))
vi.mock('../src/static/shell/find-dialog.js', () => ({ FindDialog: class {} }))
vi.mock('../src/static/shell/status-bar.js', () => ({ StatusBar: class {} }))

import { SieveWorkspace } from '../src/static/shell/workspace.js'
import { fakeServices } from './helpers/service-rig.js'

afterEach(() => { vi.restoreAllMocks() })

// openAddress is the WHOLE of what JS knows about an address: hand it to the
// bound desktop's Open, which decides what opening it is, and, when Go answers
// that it opened a tab, read the session Go then holds.
describe('SieveWorkspace.openAddress — Go decides what an address opens', () => {
  const UUID = '2f1c9a4e-0b7d-4a11-9c3e-6d5f8b2a1e00'

  /** @returns {{ws: any, services: ReturnType<typeof fakeServices>}} */
  function workspace() {
    const services = fakeServices()
    const ws = new SieveWorkspace(/** @type {any} */ (services))
    return { ws, services }
  }

  it.each([
    ['a container address: its tab, the session read', 'sieve://' + UUID, { tab: UUID, leaf: '' }, 1],
    ['a block address: its container\'s tab, the session read', 'sieve://' + UUID + '/b7', { tab: UUID, leaf: 'b7' }, 1],
    ['a file or a web page, which the desktop opened: nothing read', 'https://example.com/a', { tab: '', leaf: '' }, 0],
  ])('hands Go %s', async (_name, address, opened, reads) => {
    const { ws, services } = workspace()
    services.desktop.Open.mockResolvedValueOnce(opened)
    expect(await ws.openAddress(address)).toBe(true)
    expect(services.desktop.Open.mock.calls).toEqual([[address]])
    expect(services.workspace.Session).toHaveBeenCalledTimes(reads)
    expect(services.workspace.OpenTab).not.toHaveBeenCalled()
  })

  it('opens nothing when Go refuses the address', async () => {
    const { ws, services } = workspace()
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    services.desktop.Open.mockRejectedValueOnce(new Error('open: node: address resolves to nothing'))
    expect(await ws.openAddress('sieve://gone')).toBe(false)
    expect(services.workspace.Session).not.toHaveBeenCalled()
  })

  it('an empty address opens nothing and never asks Go', async () => {
    const { ws, services } = workspace()
    expect(await ws.openAddress('')).toBe(false)
    expect(services.desktop.Open).not.toHaveBeenCalled()
  })
})
