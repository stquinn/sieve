// @ts-check
import { describe, it, expect, vi } from 'vitest'
import { ServiceContext } from '../src/static/shell/service-context.js'
import { DesktopBridge } from '../src/static/shell/desktop-bridge.js'
import * as EditorBinding from '../src/static/generated/bindings/sieve/sieve/bound/editor.js'
import * as DesktopBinding from '../src/static/generated/bindings/sieve/sieve/bound/desktop.js'
import * as LibraryBinding from '../src/static/generated/bindings/sieve/sieve/bound/library.js'
import { Events } from '@wailsio/runtime'
import { AppClosing, MenuCommand } from '../src/static/generated/bindings/events/index.js'


describe('ServiceContext — the page\'s one way to the Go services hosting it', () => {
  it('by default, each bound service\'s member is its generated binding module itself', () => {
    const services = new ServiceContext()
    expect(services.editor).toBe(EditorBinding)
    expect(services.desktop).toBe(DesktopBinding)
    expect(services.library).toBe(LibraryBinding)
  })

  it('by default, its events hear the app through the Wails runtime, handing each handler the event\'s data', () => {
    const services = new ServiceContext()
    const heard = vi.fn()
    services.events.on(MenuCommand, heard)
    const [[name, callback]] = /** @type {any} */ (Events.On).mock.calls
    callback({ data: { verb: 'new', path: '' } })
    expect(name).toBe('menu:command')
    expect(heard).toHaveBeenCalledWith({ verb: 'new', path: '' })
  })

  it('offers what it is handed unwrapped, and its events over the runtime it is handed', () => {
    const on = vi.fn(() => () => {})
    const runtime = /** @type {any} */ ({
      editor: { Rename: vi.fn() },
      desktop: { Quit: vi.fn() },
      library: { OpenLibrary: vi.fn() },
      events: { On: on },
    })
    const services = new ServiceContext(runtime)
    expect(services.editor).toBe(runtime.editor)
    expect(services.desktop).toBe(runtime.desktop)
    expect(services.library).toBe(runtime.library)
    expect(services.events).toBeInstanceOf(DesktopBridge)
    services.events.on(AppClosing, () => {})
    expect(on.mock.calls.map((/** @type {any[]} */ c) => c[0])).toEqual(['app:closing'])
  })
})
