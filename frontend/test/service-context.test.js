// @ts-check
import { describe, it, expect, vi, afterEach } from 'vitest'
import { ServiceContext } from '../src/static/shell/service-context.js'
import { DesktopBridge } from '../src/static/shell/desktop-bridge.js'

const CHAT = Object.freeze({ uuid: '0198c1a0-0000-7000-8000-0000000000c1', kind: 'chat', name: 'Plans', meta: {} })

/** A runtime whose every bound service's method is a spy answering `CHAT`. */
function fakeRuntime() {
  const bound = {
    Chats: {
      Create: vi.fn(() => Promise.resolve(CHAT)),
      Rename: vi.fn(() => Promise.resolve(CHAT)),
      Delete: vi.fn(() => Promise.resolve()),
    },
    ChatNaming: { NameNow: vi.fn(() => Promise.resolve()) },
  }
  const desktop = {
    app: { Quit: vi.fn(() => Promise.resolve()) },
    names: { AppClosing: 'app:closing', AppFilesDropped: 'app:files-dropped' },
    events: { On: vi.fn(() => () => {}) },
    browser: { OpenURL: vi.fn(() => Promise.resolve()) },
    clipboard: { SetText: vi.fn(() => Promise.resolve()) },
  }
  return /** @type {any} */ ({ desktop, bound })
}

afterEach(() => { vi.restoreAllMocks() })

describe('ServiceContext — the page\'s one way to the Go services hosting it', () => {
  it.each([
    ['chats', 'create', ['  Plans  '], 'Chats', 'Create', CHAT],
    ['chats', 'rename', [CHAT.uuid, 'Plans'], 'Chats', 'Rename', CHAT],
    ['chats', 'delete', [CHAT.uuid], 'Chats', 'Delete', undefined],
    ['chatNaming', 'nameNow', [CHAT.uuid], 'ChatNaming', 'NameNow', undefined],
  ])('%s.%s calls the bound %s.%s with what it is given and answers what it answers',
    async (member, verb, args, service, method, answer) => {
      const rt = fakeRuntime()
      const services = /** @type {any} */ (new ServiceContext(() => Promise.resolve(rt)))
      await expect(services[member][verb](...args)).resolves.toBe(answer)
      expect(rt.bound[service][method].mock.calls).toEqual([args])
    })

  it('a refusal reaches the caller as the bound call rejects', async () => {
    const rt = fakeRuntime()
    rt.bound.ChatNaming.NameNow.mockImplementation(() => Promise.reject(new Error('This chat has no answer to name it from yet.')))
    await expect(new ServiceContext(() => Promise.resolve(rt)).chatNaming.nameNow(CHAT.uuid))
      .rejects.toThrow('This chat has no answer to name it from yet.')
  })

  it('offers each service as a frozen member, and nothing the allow-list does not name', () => {
    const services = new ServiceContext(() => Promise.resolve(fakeRuntime()))
    expect(Object.keys(services.chats).sort()).toEqual(['create', 'delete', 'rename'])
    expect(Object.keys(services.chatNaming)).toEqual(['nameNow'])
    expect(Object.isFrozen(services.chats) && Object.isFrozen(services.chatNaming)).toBe(true)
  })

  it('loads the runtime once, on first use, and shares it with the desktop app\'s verbs', async () => {
    const rt = fakeRuntime()
    const load = vi.fn(() => Promise.resolve(rt))
    const services = new ServiceContext(load)
    expect(load).not.toHaveBeenCalled()
    await services.chats.create('')
    await services.desktop.quit()
    await services.chatNaming.nameNow(CHAT.uuid)
    expect(load).toHaveBeenCalledTimes(1)
    expect(rt.desktop.app.Quit).toHaveBeenCalledTimes(1)
  })

  it('the default runtime is Wails\' own, which a page outside the desktop app does not have', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const services = new ServiceContext()
    await expect(services.chats.create('')).rejects.toBeInstanceOf(DesktopBridge.Unavailable)
    await expect(services.desktop.available()).resolves.toBe(false)
    await expect(services.desktop.quit()).rejects.toBeInstanceOf(DesktopBridge.Unavailable)
  })
})
