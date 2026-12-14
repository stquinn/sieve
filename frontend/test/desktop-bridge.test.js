// @ts-check
import { describe, it, expect, vi, afterEach } from 'vitest'
import { DesktopBridge } from '../src/static/shell/desktop-bridge.js'

/** The event names the generated bindings export. */
const NAMES = { AppClosing: 'app:closing', AppFilesDropped: 'app:files-dropped' }

/** A runtime whose every bound method and runtime verb is a spy, and whose
 *  `emit(name, data)` raises an event as the app would. */
function fakeRuntime() {
  /** @type {Map<string, Array<(event: {data?: any}) => void>>} */ const heard = new Map()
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
    On: vi.fn((/** @type {string} */ name, /** @type {(event: {data?: any}) => void} */ cb) => {
      heard.set(name, [...(heard.get(name) || []), cb])
      return () => {}
    }),
  }
  const browser = { OpenURL: vi.fn(() => Promise.resolve()) }
  const clipboard = { SetText: vi.fn(() => Promise.resolve()) }
  /** @param {string} name @param {any} [data] */
  const emit = (name, data) => (heard.get(name) || []).forEach((cb) => cb({ data }))
  return { app, names: NAMES, events, browser, clipboard, emit }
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

  // Each subscription hears its own event and not the other, as the generated
  // bindings name them, and hands the handler what the page needs of its data.
  const SUBSCRIPTIONS = [
    ['onClosing', NAMES.AppClosing, NAMES.AppFilesDropped, undefined, []],
    ['onFilesDropped', NAMES.AppFilesDropped, NAMES.AppClosing, { x: 40, y: 50 }, [{ x: 40, y: 50 }]],
  ]

  it.each(SUBSCRIPTIONS)('%s calls its handler each time the app emits %s', async (subscribe, name, other, data, args) => {
    const rt = fakeRuntime()
    const handler = vi.fn()
    await expect(/** @type {any} */ (new DesktopBridge(() => Promise.resolve(rt)))[subscribe](handler)).resolves.toBe(true)
    rt.emit(other, data)
    rt.emit(name, data)
    rt.emit(name, data)
    expect(handler.mock.calls).toEqual([args, args])
  })

  it.each(SUBSCRIPTIONS)('with no desktop app, %s subscribes to nothing', async (subscribe) => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const handler = vi.fn()
    await expect(/** @type {any} */ (new DesktopBridge(() => Promise.reject(new Error('404'))))[subscribe](handler)).resolves.toBe(false)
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
