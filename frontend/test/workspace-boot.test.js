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
    /** @param {string} uuid */ constructor(uuid) { this.uuid = uuid; this.editor = null; this.mount = null }
    /** @param {any} mount */ attachMount(mount) { this.mount = mount }
    detachMount() { this.mount = null }
    /** @param {any} editor */ attachEditor(editor) { this.editor = editor }
    detachEditor() { this.editor = null }
    onHeldEdits() {}
    onSelectionUpdate() { return () => {} }
    getSelectionContext() { return null }
  },
}))
vi.mock('../src/static/lens/document-editor/note-editor.js', () => ({
  NoteEditor: class { onEvent() { return () => {} } reveal() {} },
}))
vi.mock('../src/static/lens/document-editor/context-menu.js', () => ({ EditorContextMenu: class { register() { return this } } }))
vi.mock('../src/static/lens/prompt/prompt-editor.js', () => ({ PromptEditor: class {} }))
vi.mock('../src/static/shell/ask-panel.js', () => ({ AskPanel: class { pinFor() {} } }))
vi.mock('../src/static/shell/find-dialog.js', () => ({ FindDialog: class {} }))
vi.mock('../src/static/shell/status-bar.js', () => ({ StatusBar: class {} }))
// The page's entry builds the ServiceContext over the desktop app's runtime.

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
  const SESSION = callID('workspace', 'Session')
  const ACTIVATE = callID('workspace', 'Activate')

  /**
   * Imports the page's entry, shell/main.js, FRESH, with Go holding a session
   * whose active tab is `active`. It reports whether the workspace listened for
   * session updates each time the boot called the bound desktop's Listening,
   * and every Listening, Session and Activate call in order.
   * @param {string} [active]
   */
  async function bootTheModule(active) {
    // The workspace's session subscription is the marker for "the views listen":
    // it is installed by bootEditorLifecycle, which must run BEFORE the app is
    // told, because what the app tells again is published to the views' listeners.
    let sessionSubscribed = false
    const add = document.addEventListener.bind(document)
    vi.spyOn(document, 'addEventListener').mockImplementation((t, f, o) => {
      if (t === 'sieve:session-updated') sessionSubscribed = true
      return add(t, f, o)
    })
    // @ts-ignore — the boots reach for htmx; a stub keeps the load quiet.
    window.htmx = { ajax: vi.fn(() => Promise.resolve()) }
    vi.spyOn(console, 'error').mockImplementation(() => {})

    vi.resetModules()
    const runtime = /** @type {any} */ (await import('@wailsio/runtime'))
    /** @type {boolean[]} */ const subscribedAtListening = []
    /** @type {string[]} */ const calls = []
    const session = (/** @type {string[]} */ ids) => ({
      tabs: ids.map((id) => ({ id, kind: 'note', name: '', status: '', intent: '', mode: 'wysiwyg', presenting: false, scroll: 0, lastViewed: 0 })),
      active: ids[0] || '', panels: {}, sizes: {},
    })
    const held = session(active ? [active] : [])
    runtime.Call.ByID.mockImplementation((/** @type {number} */ id, /** @type {any[]} */ ...args) => {
      if (id === LISTENING) { subscribedAtListening.push(sessionSubscribed); calls.push('Listening') }
      if (id === SESSION) { calls.push('Session'); return Promise.resolve(held) }
      if (id === ACTIVATE) { calls.push('Activate ' + args[0]); return Promise.resolve(held) }
      return Promise.resolve()
    })
    await import('../src/static/shell/main.js')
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

  // Until the page states the tab it shows, the app tells it no marks: once the
  // boot has subscribed and told the app it listens, it reads the session and
  // states shown the session's active tab, which it mounts.
  it('reads the session once the views listen, and states its active tab shown', async () => {
    expect([SESSION, ACTIVATE].every((id) => id > 0)).toBe(true)
    const { calls } = await bootTheModule('restored')
    expect(calls).toEqual(['Listening', 'Session', 'Activate restored'])
    expect(/** @type {any} */ (window).sieveWorkspace.activeTab?.uuid).toBe('restored')
  })
})
