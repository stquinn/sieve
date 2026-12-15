// workspace-boot.test.js — the page's entry, loaded as the app loads it: the
// workspace it builds, and that a page left alone after it loads is told what
// it missed, which only the boot's own call to the bound desktop's Listening
// asks for, once the views listen.

import { readFileSync } from 'node:fs'
import { describe, it, expect, afterEach, vi } from 'vitest'
import { settle } from './helpers/service-rig.js'

// Workspace pulls its children at module-eval; SieveTab and the lens table drag in the editor →
// TipTap chain, which the bare test vendor bag can't build (workspace-open-url
// pattern). None of them participates in the dial.
vi.mock('../src/static/shell/tab.js', () => ({
  SieveTab: class {
    /** @param {string} uuid */ constructor(uuid) { this.uuid = uuid }
    onHeldEdits() {}
    onSelectionUpdate() { return () => {} }
    getSelectionContext() { return null }
  },
}))
vi.mock('../src/static/lens/document-editor/note-editor.js', () => ({ NoteEditor: class {} }))
vi.mock('../src/static/lens/document-editor/context-menu.js', () => ({ EditorContextMenu: class { register() { return this } } }))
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

  /** The id the generated binding of a bound service's `method` calls by.
   *  @param {string} service @param {string} method */
  const callID = (service, method) => Number(new RegExp('export function ' + method + '\\([^)]*\\) \\{\\s*return \\$Call\\.ByID\\((\\d+)')
    .exec(readFileSync('src/static/generated/bindings/sieve/sieve/bound/' + service + '.js', 'utf8'))?.[1])
  const LISTENING = callID('desktop', 'Listening')
  const SET_ACTIVE_TAB = callID('editor', 'SetActiveTab')

  /**
   * Imports the page's entry, shell/main.js, FRESH, with the tab of `active`
   * made active as the page's restored tab is, before the boot has settled. It
   * reports whether the tab strip listened for session updates each time the
   * boot called the bound desktop's Listening, and every Listening and
   * SetActiveTab call in order.
   * @param {string} [active]
   */
  async function bootTheModule(active) {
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
    /** @type {string[]} */ const calls = []
    runtime.Call.ByID.mockImplementation((/** @type {number} */ id, /** @type {any[]} */ ...args) => {
      if (id === LISTENING) { subscribedAtListening.push(tabbarSubscribed); calls.push('Listening') }
      if (id === SET_ACTIVE_TAB) calls.push('SetActiveTab ' + args[0])
      return Promise.resolve()
    })
    await import('../src/static/shell/main.js')
    const workspace = /** @type {any} */ (window).sieveWorkspace
    if (active) workspace.openTab(active)
    await settle()
    return { subscribedAtListening, calls }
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

  // Until the page declares the tab it shows, the app tells it no marks: the
  // restored tab is declared once the boot has subscribed and told the app it
  // listens, and every tab made active after.
  it('declares the active tab once the views listen, and each tab made active after', async () => {
    expect(SET_ACTIVE_TAB).toBeGreaterThan(0)
    const { calls } = await bootTheModule('restored')
    expect(calls).toEqual(['Listening', 'SetActiveTab restored'])
    const workspace = /** @type {any} */ (window).sieveWorkspace
    workspace.openTab('next')
    await settle()
    expect(calls).toEqual(['Listening', 'SetActiveTab restored', 'SetActiveTab next'])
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
