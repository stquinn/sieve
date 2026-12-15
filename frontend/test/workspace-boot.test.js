// workspace-boot.test.js — the page's entry, loaded as the app loads it: the
// workspace it builds, and that a page left alone after it loads is told what
// it missed, which only the boot's own call to the bound desktop's Listening
// asks for, once the views listen.

import { readFileSync } from 'node:fs'
import { describe, it, expect, afterEach, vi } from 'vitest'

// Workspace pulls its children at module-eval; SieveTab and the lens table drag in the editor →
// TipTap chain, which the bare test vendor bag can't build (workspace-open-url
// pattern). None of them participates in the dial.
vi.mock('../src/static/shell/tab.js', () => ({ SieveTab: class {} }))
vi.mock('../src/static/lens/document-editor/note-editor.js', () => ({ NoteEditor: class {} }))
vi.mock('../src/static/lens/prompt/prompt-editor.js', () => ({ PromptEditor: class {} }))
vi.mock('../src/static/shell/ask-panel.js', () => ({ AskPanel: class { pinFor() {} } }))
vi.mock('../src/static/shell/insert-dialogs.js', () => ({ InsertDialogs: class {} }))
vi.mock('../src/static/shell/find-dialog.js', () => ({ FindDialog: class {} }))
vi.mock('../src/static/shell/status-bar.js', () => ({ StatusBar: class {} }))
// The page's entry builds the ServiceContext over the desktop app's runtime.
vi.mock('@wailsio/runtime', async () => (await import('./helpers/service-rig.js')).fakeWailsRuntime())

describe('the page boots', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    vi.resetModules()
    // @ts-ignore — the module's singleton assignment
    delete window.sieveWorkspace
    // @ts-ignore
    delete window.htmx
  })

  /** The id the generated binding of the bound desktop's Listening calls by. */
  const LISTENING = Number(/export function Listening\(\) \{\s*return \$Call\.ByID\((\d+)\)/
    .exec(readFileSync('src/static/generated/bindings/sieve/sieve/bound/desktop.js', 'utf8'))?.[1])

  /**
   * Imports the page's entry, shell/main.js, FRESH, and reports whether the
   * tab strip listened for session updates each time the boot called the bound
   * desktop's Listening.
   */
  async function bootTheModule() {
    // The tabbar's refresh subscription is the marker for "the views listen":
    // it is installed by startTabbar, which must run BEFORE the app is told,
    // because what the app tells again is published to the views' listeners.
    let tabbarSubscribed = false
    const add = document.addEventListener.bind(document)
    vi.spyOn(document, 'addEventListener').mockImplementation((t, f, o) => {
      if (t === 'sieve:session-updated') tabbarSubscribed = true
      return add(t, f, o)
    })
    // @ts-ignore — the boots reach for htmx; a stub keeps the load quiet.
    window.htmx = { ajax: vi.fn(() => Promise.resolve()) }

    vi.resetModules()
    const runtime = /** @type {any} */ (await import('@wailsio/runtime'))
    /** @type {boolean[]} */ const subscribedAtListening = []
    runtime.Call.ByID.mockImplementation((/** @type {number} */ id) => {
      if (id === LISTENING) subscribedAtListening.push(tabbarSubscribed)
      return Promise.resolve()
    })
    await import('../src/static/shell/main.js')
    return { subscribedAtListening }
  }

  it('exposes the workspace it builds as window.sieveWorkspace, over the bound services\' generated bindings', async () => {
    await bootTheModule()
    const { SieveWorkspace } = await import('../src/static/shell/workspace.js')
    const { App } = await import('../src/static/generated/bindings/sieve/index.js')
    const workspace = /** @type {any} */ (window).sieveWorkspace
    expect(workspace).toBeInstanceOf(SieveWorkspace)
    expect(workspace.app).toBe(App)
  })

  it('tells the app the page listens once, at module load, with no user action, and only once the views listen', async () => {
    expect(LISTENING).toBeGreaterThan(0)
    const { subscribedAtListening } = await bootTheModule()
    expect(subscribedAtListening).toEqual([true])
  })

  // Every formatter it holds runs in the browser, and it is built in the
  // workspace's constructor, and a menu that cannot reach it silently
  // offers no Format at all.
  it('builds the code formatting service, ready to answer about a language', async () => {
    await bootTheModule()
    const svc = /** @type {any} */ (window).sieveWorkspace.codeFormattingService
    expect(Array.from(svc.supportedLanguages()).sort())
      .toEqual(['java', 'javascript', 'json', 'yaml'])
    // An alias answers, and so the fence that carries one can be formatted.
    expect(svc.supports('yml')).toBe(true)
    expect(svc.supports('go')).toBe(false)
  })
})
