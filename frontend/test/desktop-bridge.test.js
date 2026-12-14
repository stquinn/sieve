// @ts-check
import { describe, it, expect, vi, afterEach } from 'vitest'
import { DesktopBridge } from '../src/static/shell/desktop-bridge.js'

/** A runtime whose every bound method and runtime verb is a spy. */
function fakeRuntime() {
  /** @type {Array<(event: unknown) => void>} */ const closing = []
  const app = {
    ClosingAck: vi.fn(() => Promise.resolve()),
    Quit: vi.fn(() => Promise.resolve()),
    PickDirectory: vi.fn(() => Promise.resolve('/picked')),
    SelectVault: vi.fn(() => Promise.resolve('/selected')),
    CreateVault: vi.fn(() => Promise.resolve('/created')),
    GetActiveUUID: vi.fn(() => Promise.resolve('uuid-1')),
    SwitchLibrary: vi.fn((/** @type {string} */ p) => Promise.resolve(p)),
    InitVault: vi.fn(() => Promise.resolve()),
    ShowInFilesByID: vi.fn(() => Promise.resolve()),
    OpenAsset: vi.fn(() => Promise.resolve()),
    RevealAsset: vi.fn(() => Promise.resolve()),
    ExportAsset: vi.fn(() => Promise.resolve()),
  }
  const events = {
    On: vi.fn((/** @type {string} */ name, /** @type {(event: unknown) => void} */ cb) => {
      if (name === DesktopBridge.CLOSING_EVENT) closing.push(cb)
      return () => {}
    }),
  }
  const browser = { OpenURL: vi.fn(() => Promise.resolve()) }
  const clipboard = { SetText: vi.fn(() => Promise.resolve()) }
  return { app, events, browser, clipboard, emitClosing: () => closing.forEach((cb) => cb({ name: DesktopBridge.CLOSING_EVENT })) }
}

afterEach(() => { vi.restoreAllMocks() })

describe('DesktopBridge — the page\'s one way into the desktop app', () => {
  it.each([
    ['closingAck', [], 'ClosingAck', [], undefined],
    ['quit', [], 'Quit', [], undefined],
    ['pickDirectory', [], 'PickDirectory', [], '/picked'],
    ['selectVault', [], 'SelectVault', [], '/selected'],
    ['createVault', [], 'CreateVault', [], '/created'],
    ['initVault', ['/lib'], 'InitVault', ['/lib'], undefined],
    ['switchLibrary', ['/lib'], 'SwitchLibrary', ['/lib'], '/lib'],
    ['activeUUID', [], 'GetActiveUUID', [], 'uuid-1'],
    ['showInFiles', ['id-7'], 'ShowInFilesByID', ['id-7'], undefined],
    ['openAsset', ['sieve://d/k'], 'OpenAsset', ['sieve://d/k'], undefined],
    ['revealAsset', ['sieve://d/k'], 'RevealAsset', ['sieve://d/k'], undefined],
    ['exportAsset', ['sieve://d/k'], 'ExportAsset', ['sieve://d/k'], undefined],
  ])('%s calls the bound %s and answers what it answers', async (verb, args, bound, boundArgs, answer) => {
    const rt = fakeRuntime()
    const bridge = /** @type {any} */ (new DesktopBridge(() => Promise.resolve(rt)))
    await expect(bridge[verb](...args)).resolves.toBe(answer)
    expect(/** @type {any} */ (rt.app)[bound].mock.calls).toEqual([boundArgs])
  })

  it.each(['closingAck', 'quit', 'pickDirectory', 'selectVault', 'createVault', 'initVault', 'switchLibrary', 'activeUUID', 'showInFiles', 'openAsset', 'revealAsset', 'exportAsset'])(
    'with no desktop app, %s rejects as Unavailable', async (verb) => {
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      const bridge = /** @type {any} */ (new DesktopBridge(() => Promise.reject(new Error('404'))))
      await expect(bridge[verb]('x')).rejects.toBeInstanceOf(DesktopBridge.Unavailable)
    })

  it('loads the runtime once, on first use and not at construction', async () => {
    const rt = fakeRuntime()
    const load = vi.fn(() => Promise.resolve(rt))
    const bridge = new DesktopBridge(load)
    expect(load).not.toHaveBeenCalled()
    await bridge.quit()
    await bridge.openURL('https://example.com')
    await expect(bridge.available()).resolves.toBe(true)
    expect(load).toHaveBeenCalledTimes(1)
  })

  it('says whether there is a desktop app', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    await expect(new DesktopBridge(() => Promise.resolve(fakeRuntime())).available()).resolves.toBe(true)
    await expect(new DesktopBridge(() => Promise.reject(new Error('404'))).available()).resolves.toBe(false)
  })

  it('calls the closing handler with nothing each time the app emits its closing event', async () => {
    const rt = fakeRuntime()
    const handler = vi.fn()
    await expect(new DesktopBridge(() => Promise.resolve(rt)).onClosing(handler)).resolves.toBe(true)
    rt.emitClosing()
    rt.emitClosing()
    expect(handler.mock.calls).toEqual([[], []])
  })

  it('with no desktop app, subscribes to no closing event', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const handler = vi.fn()
    await expect(new DesktopBridge(() => Promise.reject(new Error('404'))).onClosing(handler)).resolves.toBe(false)
    expect(handler).not.toHaveBeenCalled()
  })

  it.each([
    ['the system browser', true, [['https://example.com']], []],
    ['a new browser window, with no desktop app', false, [], [['https://example.com', '_blank']]],
  ])('opens a web address in %s', async (_name, hosted, viaApp, viaWindow) => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const rt = fakeRuntime()
    const open = vi.spyOn(window, 'open').mockImplementation(() => null)
    const bridge = new DesktopBridge(() => hosted ? Promise.resolve(rt) : Promise.reject(new Error('404')))
    await bridge.openURL('https://example.com')
    expect(rt.browser.OpenURL.mock.calls).toEqual(viaApp)
    expect(open.mock.calls).toEqual(viaWindow)
  })

  it.each([
    ['the app\'s clipboard', true, [['text']], []],
    ['the browser\'s clipboard, with no desktop app', false, [], [['text']]],
  ])('copies text to %s', async (_name, hosted, viaApp, viaBrowser) => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const rt = fakeRuntime()
    const writeText = vi.fn(() => Promise.resolve())
    const prev = navigator.clipboard
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    try {
      await new DesktopBridge(() => hosted ? Promise.resolve(rt) : Promise.reject(new Error('404'))).copyText('text')
    } finally {
      Object.defineProperty(navigator, 'clipboard', { value: prev, configurable: true })
    }
    expect(rt.clipboard.SetText.mock.calls).toEqual(viaApp)
    expect(writeText.mock.calls).toEqual(viaBrowser)
  })

  it('the default runtime is Wails\' own, which a page outside the desktop app does not have', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    await expect(new DesktopBridge().available()).resolves.toBe(false)
  })
})
