// @ts-check
import { describe, it, expect, vi } from 'vitest'
import { ServiceContext } from '../src/static/shell/service-context.js'
import { DesktopBridge } from '../src/static/shell/desktop-bridge.js'
import * as AppBinding from '../src/static/generated/bindings/sieve/app.js'
import * as EditorBinding from '../src/static/generated/bindings/sieve/sieve/bound/editor.js'
import { Events } from '@wailsio/runtime'

vi.mock('@wailsio/runtime', async () => (await import('./helpers/service-rig.js')).fakeWailsRuntime())

describe('ServiceContext — the page\'s one way to the Go services hosting it', () => {
  it('by default, each bound service\'s member is its generated binding module itself', () => {
    const services = new ServiceContext()
    expect(services.app).toBe(AppBinding)
    expect(services.editor).toBe(EditorBinding)
  })

  it('by default, its desktop hears the app\'s events through the Wails runtime, by their generated names', () => {
    new ServiceContext().desktop.onClosing(() => {})
    expect(/** @type {any} */ (Events.On).mock.calls.map((/** @type {any[]} */ c) => c[0])).toEqual(['app:closing'])
  })

  it('offers what it is handed unwrapped, and its desktop over the runtime it is handed', () => {
    const runtime = /** @type {any} */ ({
      app: { Quit: vi.fn() },
      editor: { Rename: vi.fn() },
      desktop: { names: {}, events: {}, browser: { OpenURL: vi.fn(() => Promise.resolve()) }, clipboard: {} },
    })
    const services = new ServiceContext(runtime)
    expect(services.app).toBe(runtime.app)
    expect(services.editor).toBe(runtime.editor)
    expect(services.desktop).toBeInstanceOf(DesktopBridge)
    services.desktop.openURL('https://example.com')
    expect(runtime.desktop.browser.OpenURL.mock.calls).toEqual([['https://example.com']])
  })
})
