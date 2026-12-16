// shell.test.js — unit tests for the Workspace/Tab/Editor shell.
// Imports the REAL classes from src/static/shell/*.js (dual-use ES modules —
// same pattern as block-position.js), so class drift is caught by the suite.
//
// AN EDITOR IS A LENS (issue #96): it is constructed against ONE container
// PROVIDER and holds no service at all, so these tests hand it a fake provider
// and assert the VERBS it calls. The bound calls under them are
// document-wire.test.js's; the host's half of a mount is mount-binding.test.js's.
// Go is fakeServices throughout.

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'


// P4.E: NoteEditor → WysiwygSurface now statically imports the three side-effect
// extension modules (Search/BlockChrome/AiTargetDecoration build Extension.create
// at module-eval time), which would throw against the bare test/setup.js vendor
// bag. These tests never mount a real WysiwygSurface (they use fake surfaces), so
// inert stubs satisfy the imports; the pure position helpers (ai-target /
// block-position) the editor really calls stay REAL.
vi.mock('../src/static/lens/extensions.js', () => ({
  SelectionHighlight: {}, HighlightMark: {},
  AiShortcuts: { configure: () => ({}) },
  // askAi imports these (was the shared bus): buildAiContext is pure over
  // context.target; applyTargetHighlight is spied to assert the ranged D-5 call.
  buildAiContext: vi.fn((context) => ({ blockRef: (context && context.target && context.target.ref) || 'doc', contextLabel: 'x' })),
  applyTargetHighlight: vi.fn(),
}))
vi.mock('../src/static/lens/document-editor/block-chrome.js', () => ({
  BlockChrome: {}, getBlockSelectionRange: vi.fn(),
}))
vi.mock('../src/static/lens/document-editor/surfaces/ai-target-decoration.js', () => ({ AiTargetDecoration: {} }))
vi.mock('../src/static/lens/document-editor/surfaces/prose-block.js', () => ({ BlockId: {} }))
// ProseMirrorEditor's insert-position math imports these.
// Mock them so the insert-position + askAi tests drive the delegation via vi.mocked.
vi.mock('../src/static/lens/document-editor/surfaces/ai-target.js', () => ({
  blockInsertPos: vi.fn(() => 42),
}))
vi.mock('../src/static/lens/document-editor/surfaces/block-position.js', () => ({
  blockIndexForInsert: vi.fn(() => 3),
  emptyParagraphAnchor: vi.fn(() => null),
  docPosForBlockIndex: vi.fn(),
  blockIndexAfter: vi.fn(),
  blockIndexAt: vi.fn(() => -1),
  enclosingBlockId: vi.fn(),
}))

import { SieveTab } from '../src/static/shell/tab.js'
import { SieveWorkspace } from '../src/static/shell/workspace.js'
import { AbstractEditor, AbstractEditor as SieveEditor } from '../src/static/lens/abstract-editor.js'
import { Lens } from '../src/static/lens/lens.js'
import { ProseMirrorEditor } from '../src/static/lens/document-editor/prosemirror-editor.js'
import { NoteEditor } from '../src/static/lens/document-editor/note-editor.js'
import { ComposerEditor } from '../src/static/lens/document-editor/composer/composer-editor.js'
import { PromptEditor } from '../src/static/lens/prompt/prompt-editor.js'
import { BlockLens } from '../src/static/lens/block/block-lens.js'
import { DigitalNoteLens } from '../src/static/lens/ink/digital-note-lens.js'
import { LiveInkLens } from '../src/static/lens/ink/live-ink-lens.js'
import { ChatLens } from '../src/static/lens/chat/chat-lens.js'
import { LensTable } from '../src/static/shell/lens-table.js'
import { ProviderAdapter } from '../src/static/container/provider-adapter.js'
import { InkProviderAdapter } from '../src/static/container/ink-provider-adapter.js'
import { ChatProviderAdapter } from '../src/static/container/chat-provider-adapter.js'
import { PromptAdapter } from '../src/static/container/prompt-adapter.js'
import { BlockProviderAdapter } from '../src/static/container/block-provider-adapter.js'
import { AbstractSurface, SurfaceIntent } from '../src/static/lens/abstract-surface.js'
import { WysiwygSurface } from '../src/static/lens/document-editor/surfaces/wysiwyg-surface.js'
import { MarkdownSurface } from '../src/static/lens/document-editor/surfaces/markdown-surface.js'
import { AskPanel } from '../src/static/shell/ask-panel.js'
import { EditorMode } from '../src/static/lens/document-editor/editor-mode.js'
import { blockInsertPos } from '../src/static/lens/document-editor/surfaces/ai-target.js'
import { blockIndexForInsert, emptyParagraphAnchor } from '../src/static/lens/document-editor/surfaces/block-position.js'
import { buildAiContext, applyTargetHighlight } from '../src/static/lens/extensions.js'
import { MountBinding } from '../src/static/shell/mount-binding.js'
import { RunningJobs } from '../src/static/shell/running-jobs.js'
import { ContainerModelFeed } from '../src/static/container/container-model-feed.js'
import { documentRig, fakeServices, content, settle } from './helpers/service-rig.js'

/** The page's window, as the scripts that are not modules see it. */
const win = /** @type {any} */ (window)

// No test here reaches the network: a fetch a test has not answered itself is
// refused, as a server that is not there refuses it.
beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn((/** @type {string} */ url) => Promise.reject(new TypeError('shell.test.js answers no fetch of ' + url))))
})
afterEach(() => { vi.unstubAllGlobals() })

/** A workspace over fake Go services (`fakeServices`, or `services`).
 *  @param {any} [services] */
function newWorkspace(services = fakeServices()) {
  return new SieveWorkspace(/** @type {any} */ (services))
}

/** A promise a test settles by hand, so a call can be held mid-air. */
function deferred() {
  /** @type {(value?: any) => void} */ let resolve = () => {}
  /** @type {(reason?: any) => void} */ let reject = () => {}
  const promise = new Promise((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

// ── Test doubles ─────────────────────────────────────────────────────────────

/**
 * A REAL MountBinding over fakeServices — the host's half of a mount, as the
 * shell actually builds it.
 * @param {string} uuid @param {string} [kind]
 */
function hostMount(uuid = 'u', kind = 'note') {
  const { documentService, feed, services } = documentRig({ uuid: '' })
  return new MountBinding(uuid, documentService, feed, kind, SieveWorkspace.lensTable.lookup(kind), /** @type {any} */ (services))
}

/**
 * A fake container provider — the whole Lens↔Host wall as a test double, with
 * the block extension AND the whole-content one, which is exactly what a
 * DOCUMENT's provider carries. Reads answer from a scriptable order/blocks pair;
 * every verb is a spy; `cue` fires the change each subscriber hears.
 *
 * The three underscore-prefixed members are the TEST's handles on it, not
 * contract — a lens never sees them.
 */
function fakeProvider(overrides = {}) {
  /** @type {any[]} */ const listeners = []
  const order = []
  /** @type {Record<string, any>} */ const blocks = {}
  return Object.assign({
    getUuid: () => 'u',
    getKind: () => 'note',
    getOrder: () => order,
    getBlock: (id) => blocks[id] || null,
    // Subscribing CUES immediately with the whole container — bootstrap is just
    // the first onChanged, and a lens that painted differently at open would be
    // two painting paths.
    subscribe: vi.fn((l) => { listeners.push(l); l.onChanged({ blockIds: order.slice(), orderChanged: true }) }),
    unsubscribe: vi.fn((l) => { const i = listeners.indexOf(l); if (i >= 0) listeners.splice(i, 1) }),
    requestAddBlock: vi.fn(),
    requestSetBlock: vi.fn(),
    requestRemoveBlock: vi.fn(),
    requestSetOrder: vi.fn(),
    requestTransform: vi.fn(),
    requestRetry: vi.fn(),
    requestRetryHeld: vi.fn(),
    requestPersist: vi.fn(),
    paste: vi.fn(() => Promise.resolve({ outcome: 'none' })),
    detectExtractions: vi.fn(() => Promise.resolve([])),
    flush: vi.fn(),
    getContents: vi.fn(() => Promise.resolve('FROM GO')),
    setContents: vi.fn(() => Promise.resolve()),
    flushContents: vi.fn(),
    _order: order,
    _blocks: blocks,
    _cue: (change) => listeners.slice().forEach((l) => l.onChanged(change)),
    _listeners: listeners,
  }, overrides)
}

/**
 * A container that speaks whole-content and NOTHING else — a prompt's. The block
 * verbs are absent rather than stubbed: that absence IS the capability
 * declaration a lens reads.
 */
function wholeContentProvider(overrides = {}) {
  const p = fakeProvider(overrides)
  for (const verb of ['requestAddBlock', 'requestSetBlock', 'requestRemoveBlock',
    'requestSetOrder', 'requestTransform', 'requestRetry', 'requestPersist',
    'paste', 'detectExtractions', 'flush']) delete p[verb]
  return p
}

// A fake input surface implementing the AbstractSurface contract, recording
// lifecycle + ops into a shared ordered log (P2.B).
class FakeSurface extends AbstractSurface {
  constructor(mode, log = []) {
    super()
    this._mode = mode
    this.log = log
    this.mounted = false
    this.unmountCount = 0
    this.mountArgs = null
    this.changes = []
    this.bodyValue = 'the body'
    this.editorPaneValue = mode === 'wysiwyg' ? { fake: 'tiptap' } : null
    this.flushCount = 0
    this.slideMarkers = true
  }
  get mode() { return this._mode }
  get editorPane() { return this.mounted ? this.editorPaneValue : null }
  get body() { return this._mode === 'markdown' ? this.bodyValue : null }
  mount(rootEl, content) { this.mounted = true; this.mountArgs = [rootEl, content]; this.log.push('mount:' + this._mode) }
  unmount() { this.mounted = false; this.unmountCount++; this.log.push('unmount:' + this._mode) }
  // The ONE inbound path: a container cue names ids, and the surface re-reads
  // them off the provider. Recorded so the tests can assert what arrived.
  applyContainerChange(change, provider) { this.changes.push(change); this.log.push('cue') }
  flushPending() { this.flushCount++; this.log.push('flush:' + this._mode) }
  // reload() calls these polymorphically (wysiwyg → paintContainer from the model,
  // markdown → replaceBody with the host's body). Recorders for those tests.
  paintContainer(provider) { this.painted = provider; this.log.push('paint') }
  replaceBody(body) { this.replacedBody = body; this.bodyValue = body }
  setPresenting(presenting) { this.presenting = presenting }
  hasSlideMarkers() { return this.slideMarkers }
  // P3.A: raw selection descriptor the editor pulls on a selection/transaction/
  // focus event. `feedDescriptor` lets a test script what the surface reports.
  feedSelection() { this.feedCount = (this.feedCount || 0) + 1; return this.feedDescriptor || null }
}

// P2.C.2: the injected-factory seam died — editors construct their own surfaces
// (protected _createSurface, the type-defining repertoire). Tests exercise the
// REAL editor types through that protected contract via a subclass mixin
// (no-construction-seams rule; tests use the public/protected contract). The
// override records every surface into `made` and logs lifecycle order into
// `surfaceLog`. P4.F: the `services` bag is dissolved — the surface calls the
// editor's public API directly (onSurfaceEvent / setRawContent), which tests
// drive by calling those editor methods on `ed`.
function withFakeSurfaces(Base) {
  return class extends Base {
    surfaceLog = []
    made = []
    _createSurface(mode) {
      const s = new FakeSurface(mode, this.surfaceLog)
      this.made.push(s)
      return s
    }
  }
}
// The base names no mode: a lens declares its repertoire. These declare the
// document editor's two, as plain words, to drive the base's own mode logic.
const TWO_MODES = Object.freeze(['wysiwyg', 'markdown'])
function withTwoModes(Base) {
  return class extends Base {
    get _modes() { return TWO_MODES }
    get _defaultMode() { return 'wysiwyg' }
    get _blockMode() { return 'wysiwyg' }
  }
}
const FakeSurfaceEditor = withFakeSurfaces(withTwoModes(AbstractEditor))
const FakeSurfaceSieveEditor = withFakeSurfaces(withTwoModes(SieveEditor)) // P1 alias kept exercised
const FakeSurfaceNoteEditor = withFakeSurfaces(NoteEditor)

// Builds a NoteEditor over a fake container — its ONE business dependency, plus
// the host's loader. The _createSurface override records every surface it makes
// into `made` and logs lifecycle order into `log`.
function noteRig(uuid = 'n', options = {}) {
  const provider = options.provider || fakeProvider()
  const loadContainer = options.loadContainer || vi.fn(() => Promise.resolve({ body: '', version: 0, scroll: 0 }))
  const ed = new FakeSurfaceNoteEditor(uuid, Object.assign({}, options, { provider, loadContainer }))
  return { ed, provider, loadContainer, log: ed.surfaceLog, made: ed.made }
}

function makeNote(uuid = 'n', options = {}) { return noteRig(uuid, options).ed }

// ── P1: shell skeleton ───────────────────────────────────────────────────────

describe('SieveEditor (P1 identity, P2.B surface-derived)', () => {
  it('exposes uuid via getter', () => {
    const ed = new SieveEditor('abc-123', { provider: fakeProvider() })
    expect(ed.uuid).toBe('abc-123')
  })

  it('mode is the declared default with no surface, and derives from the mounted surface', () => {
    const ed = new FakeSurfaceSieveEditor('abc-123', { provider: fakeProvider() })
    expect(ed.mode).toBe('wysiwyg')
    ed.presentSurface('markdown', document.createElement('div'), 'body')
    expect(ed.mode).toBe('markdown') // live derivation
  })

  it('triggerPlacement is the host\'s option, passed through untouched; null when the host chose none', () => {
    const placement = { place() {} }
    expect(new FakeSurfaceSieveEditor('abc-123', { provider: fakeProvider(), triggerPlacement: placement }).triggerPlacement).toBe(placement)
    expect(new FakeSurfaceSieveEditor('abc-123', { provider: fakeProvider() }).triggerPlacement).toBeNull()
  })

  it('editorPane is null with no surface and derives from the mounted surface', () => {
    const ed = new FakeSurfaceSieveEditor('abc-123', { provider: fakeProvider() })
    expect(ed.editorPane).toBeNull()
    ed.presentSurface('wysiwyg', document.createElement('div'), { body: '', blocks: [] })
    expect(ed.editorPane).toEqual({ fake: 'tiptap' })
  })

  it('throws if uuid missing', () => {
    expect(() => new SieveEditor('', { provider: fakeProvider() })).toThrow('uuid is required')
  })
})

describe('SieveTab', () => {
  it('exposes uuid', () => {
    const tab = new SieveTab('tab-uuid')
    expect(tab.uuid).toBe('tab-uuid')
  })

  it('editor is null before attachEditor', () => {
    const tab = new SieveTab('tab-uuid')
    expect(tab.editor).toBeNull()
  })

  it('attachEditor sets the editor', () => {
    const tab = new SieveTab('tab-uuid')
    const ed = new SieveEditor('tab-uuid', { provider: fakeProvider() })
    tab.attachEditor(ed)
    expect(tab.editor).toBe(ed)
  })

  it('attachEditor rejects non-SieveEditor values', () => {
    const tab = new SieveTab('tab-uuid')
    expect(() => tab.attachEditor({ uuid: 'tab-uuid' })).toThrow('expected SieveEditor')
  })

  it('detachEditor clears the editor', () => {
    const tab = new SieveTab('tab-uuid')
    const ed = new SieveEditor('tab-uuid', { provider: fakeProvider() })
    tab.attachEditor(ed)
    tab.detachEditor()
    expect(tab.editor).toBeNull()
  })

  it('throws if uuid missing', () => {
    expect(() => new SieveTab('')).toThrow('uuid is required')
  })

  // ── P2.D: SieveTab owns #mode (retires the tabModes module global) ────────────

  it('mode defaults to wysiwyg', () => {
    const tab = new SieveTab('tab-uuid')
    expect(tab.mode).toBe(EditorMode.WYSIWYG)
  })

  it('recordMode updates the mode (the load-path seed)', () => {
    const tab = new SieveTab('tab-uuid')
    tab.recordMode(EditorMode.MARKDOWN)
    expect(tab.mode).toBe(EditorMode.MARKDOWN)
  })

  it('attachEditor subscribes to the editor stream; a mode-changed event records the tab mode', () => {
    const tab = new SieveTab('tab-uuid')
    const ed = new SieveEditor('tab-uuid', { provider: fakeProvider() })
    let emit
    ed.onEvent = (fn) => { emit = fn; return () => { emit = null } }
    tab.attachEditor(ed)
    expect(tab.mode).toBe(EditorMode.WYSIWYG)
    emit({ type: 'mode-changed', mode: EditorMode.MARKDOWN })
    expect(tab.mode).toBe(EditorMode.MARKDOWN)
  })

  it('non-mode events do not disturb the recorded mode', () => {
    const tab = new SieveTab('tab-uuid')
    const ed = new SieveEditor('tab-uuid', { provider: fakeProvider() })
    let emit
    ed.onEvent = (fn) => { emit = fn; return () => {} }
    tab.attachEditor(ed)
    tab.recordMode(EditorMode.MARKDOWN)
    emit({ type: 'doc-changed' })
    expect(tab.mode).toBe(EditorMode.MARKDOWN)
  })

  it('detachEditor unsubscribes from the editor stream', () => {
    const tab = new SieveTab('tab-uuid')
    const ed = new SieveEditor('tab-uuid', { provider: fakeProvider() })
    let emit
    let unsubscribed = false
    ed.onEvent = (fn) => { emit = fn; return () => { unsubscribed = true; emit = null } }
    tab.attachEditor(ed)
    tab.detachEditor()
    expect(unsubscribed).toBe(true)
  })

  it('the tab mode survives detach (client-side record persists across tab switch)', () => {
    const tab = new SieveTab('tab-uuid')
    const ed = new SieveEditor('tab-uuid', { provider: fakeProvider() })
    ed.onEvent = (fn) => { return () => {} }
    tab.attachEditor(ed)
    tab.recordMode(EditorMode.MARKDOWN)
    tab.detachEditor()
    expect(tab.mode).toBe(EditorMode.MARKDOWN)
  })
})

describe('SieveWorkspace', () => {
  let ws

  beforeEach(() => { ws = newWorkspace() })

  it('activeTab is null initially', () => {
    expect(ws.activeTab).toBeNull()
  })

  it('openTab creates and activates a tab', () => {
    const tab = ws.openTab('doc-1')
    expect(tab).toBeInstanceOf(SieveTab)
    expect(tab.uuid).toBe('doc-1')
    expect(ws.activeTab).toBe(tab)
  })

  it('openTab is idempotent for same uuid', () => {
    const t1 = ws.openTab('doc-1')
    const t2 = ws.openTab('doc-1')
    expect(t1).toBe(t2)
  })

  it('openTab switches activeTab', () => {
    ws.openTab('doc-1')
    const t2 = ws.openTab('doc-2')
    expect(ws.activeTab).toBe(t2)
  })

  it('openTab throws on empty uuid', () => {
    expect(() => ws.openTab('')).toThrow('uuid is required')
  })

  it('getTab returns existing tab or null', () => {
    expect(ws.getTab('doc-1')).toBeNull()
    const tab = ws.openTab('doc-1')
    expect(ws.getTab('doc-1')).toBe(tab)
  })

  it('closeTab removes the tab', () => {
    ws.openTab('doc-1')
    ws.closeTab('doc-1')
    expect(ws.getTab('doc-1')).toBeNull()
  })

  it('closeTab clears activeTab when active tab is closed', () => {
    ws.openTab('doc-1')
    ws.closeTab('doc-1')
    expect(ws.activeTab).toBeNull()
  })

  it('closeTab does not clear activeTab when a different tab is closed', () => {
    ws.openTab('doc-1')
    ws.openTab('doc-2') // doc-2 is now active
    ws.closeTab('doc-1')
    expect(ws.activeTab?.uuid).toBe('doc-2')
  })

  it('closeTab of unknown uuid is a no-op', () => {
    ws.openTab('doc-1')
    ws.closeTab('nope')
    expect(ws.activeTab?.uuid).toBe('doc-1')
  })

  it('onActiveTabChanged fires on openTab', () => {
    const calls = []
    ws.onActiveTabChanged(tab => calls.push(tab?.uuid ?? null))
    ws.openTab('doc-1')
    expect(calls).toEqual(['doc-1'])
  })

  it('onActiveTabChanged fires with null on closeTab of active tab', () => {
    ws.openTab('doc-1')
    const calls = []
    ws.onActiveTabChanged(tab => calls.push(tab?.uuid ?? null))
    ws.closeTab('doc-1')
    expect(calls).toEqual([null])
  })

  it('onActiveTabChanged unsubscribe stops notifications', () => {
    const calls = []
    const unsub = ws.onActiveTabChanged(tab => calls.push(tab?.uuid ?? null))
    ws.openTab('doc-1')
    unsub()
    ws.openTab('doc-2')
    expect(calls).toEqual(['doc-1']) // only the first
  })

  it('hears the page draws and what every view is told from construction', () => {
    const services = fakeServices()
    newWorkspace(services)
    const heard = services.events.on.mock.calls.map((c) => c[0])
    for (const name of ['notebook:draw-page', 'workspace:invalidate', 'jobs:changed', 'container:updated', 'container:deleted', 'session:updated']) {
      expect(heard.filter((n) => n === name)).toHaveLength(1)
    }
  })

  it('reads the page settings at boot and hands each to its owner', async () => {
    const services = fakeServices()
    const commands = [{ name: 'now', description: 'the time', family: 'util', resultKind: 'command-result' }]
    services.editor.PageSettings.mockResolvedValueOnce({ spellcheckEnabled: false, maxAttachmentBytes: 1024, commands, assetUrlPrefix: '/ui/assets/' })
    const w = newWorkspace(services)
    expect([w.spell.enabled, w.maxAttachmentBytes, w.commandService.list()]).toEqual([true, Number.POSITIVE_INFINITY, []])
    await w.bootSettings()
    expect([w.spell.enabled, w.maxAttachmentBytes, w.commandService.list()]).toEqual([false, 1024, commands])
    expect(services.editor.PageSettings).toHaveBeenCalledTimes(1)
  })

  it('keeps each owner\'s own setting when no library is open to read them from', async () => {
    const services = fakeServices()
    services.editor.PageSettings.mockRejectedValueOnce(new Error('no library'))
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const w = newWorkspace(services)
    await expect(w.bootSettings()).resolves.toBeUndefined()
    expect([w.spell.enabled, w.maxAttachmentBytes, w.commandService.list()]).toEqual([true, Number.POSITIVE_INFINITY, []])
    warn.mockRestore()
  })

  it('tells the app the page listens only when its events boot, after the views listen', async () => {
    const services = fakeServices()
    const w = newWorkspace(services)
    expect(services.desktop.Listening).not.toHaveBeenCalled()
    await w.bootEvents()
    expect(services.desktop.Listening).toHaveBeenCalledTimes(1)
  })

  it('declares each active tab once the one before has settled, never one a later declaration superseded while it waited', async () => {
    const services = fakeServices()
    /** @type {Map<string, ReturnType<typeof deferred>>} */ const held = new Map()
    services.editor.SetActiveTab.mockImplementation((/** @type {string} */ uuid) => {
      const d = deferred()
      held.set(uuid, d)
      return d.promise
    })
    const w = newWorkspace(services)
    w.openTab('A')
    await w.bootEvents()
    w.openTab('B')
    w.openTab('C')
    w.openTab('A')
    await settle()
    expect(services.editor.SetActiveTab.mock.calls).toEqual([['A']])
    held.get('A')?.resolve()
    await settle()
    expect(services.editor.SetActiveTab.mock.calls).toEqual([['A'], ['A']])
  })

  it('workspace.activeTab.editor.uuid chain works', () => {
    const tab = ws.openTab('chain-test')
    const ed = new SieveEditor('chain-test', { provider: fakeProvider() })
    tab.attachEditor(ed)
    expect(ws.activeTab.editor.uuid).toBe('chain-test')
  })
})

// ── P2.A: AbstractEditor hierarchy owns WS + save + doc/dirty state ──────────────

describe('AbstractEditor (P2.A base, P2.B surfaces)', () => {
  it('flushSave is concrete on the base (P2.B.2); destroy unmounts the surface', async () => {
    const ed = new FakeSurfaceEditor('u', { provider: fakeProvider() })
    const root = document.createElement('div')
    const surface = ed.presentSurface('markdown', root, 'x')
    // Disconnected editor: flushPending fires on the surface, and the save is
    // fire-and-forget — the promise is already settled.
    await expect(ed.flushSave()).resolves.toBeUndefined()
    expect(surface.flushCount).toBe(1)
    expect(() => ed.destroy()).not.toThrow()
    expect(surface.unmountCount).toBe(1)
    expect(ed.surface).toBeNull()
  })

  it('a whole-content container has no mode to flip to — setMode resolves false', async () => {
    // Not a PromptEditor override: the base reads its CAPABILITY off the provider
    // it was handed. A container with no block extension is its text and nothing
    // else, so there is no second shape to present it in.
    const ed = new PromptEditor('prompt:p', { provider: wholeContentProvider() })
    await expect(ed.setMode('wysiwyg')).resolves.toBe(false)
  })
})

describe('AbstractEditor surface events + domain API (P2.B / P4.F)', () => {
  // P4.F: the surface calls the editor's PUBLIC API directly (no services bag) —
  // onSurfaceEvent is the SurfaceListener handler, applyBlockOps/updateText are the
  // domain methods. Tests drive them by calling those methods on `ed`, exactly as
  // the surface now does.
  function rig() {
    const ed = new FakeSurfaceEditor('u', { provider: fakeProvider() })
    ed.presentSurface('markdown', document.createElement('div'), 'x')
    return { ed }
  }

  it('forwards surface notifications to registered listeners; unsubscribe stops them', () => {
    const { ed } = rig()
    const seen = []
    // A doc-changed ALSO produces a follow-up `stats` and `held-edits` on the same
    // stream — filter them out; this test is about the forward/unsubscribe mechanism.
    const unsub = ed.onEvent((ev) => { if (ev.type !== 'stats' && ev.type !== 'held-edits') seen.push(ev.type) })
    ed.onSurfaceEvent({ type: 'doc-changed' })
    expect(seen).toEqual(['doc-changed'])
    unsub()
    ed.onSurfaceEvent({ type: 'selection-changed' })
    expect(seen).toEqual(['doc-changed']) // unsubscribed
  })

  it('holds an edit from a doc-changed until its surface has handed it over and the host is heard on it, and says so once each way', () => {
    // Whether the container is SAVED is not this lens's to say: the workspace's
    // container-updated carries that. The lens says only that it holds an edit
    // the container has not been handed, which is what the chrome shows before
    // the wire has heard of it.
    vi.useFakeTimers()
    try {
      const ed = new FakeSurfaceEditor('held-edits-own-uuid', { provider: fakeProvider() })
      ed.presentSurface('markdown', document.createElement('div'), 'x')
      const held = []
      ed.onEvent((ev) => { if (ev.type === 'held-edits') held.push(ev.held) })
      const heard = (uuid) => document.dispatchEvent(new CustomEvent('sieve:container-updated', {
        detail: { uuid, kind: 'note', name: '', change: 'content', edited: true },
      }))
      expect(ed.holdsEdits).toBe(false)

      ed.onSurfaceEvent({ type: 'doc-changed' })
      ed.onSurfaceEvent({ type: 'doc-changed' })
      expect(held).toEqual([true])

      // Handed over, the edit is in flight: the wire has not said it yet, and
      // answering "no edit" now would show a saved document for that gap.
      heard('held-edits-own-uuid') // a word heard BEFORE the handover is not about it
      ed.onSurfaceEvent({ type: 'edits-handed' })
      heard('someone-else')
      expect(ed.holdsEdits).toBe(true)
      heard('held-edits-own-uuid')
      expect(held).toEqual([true, false])

      // An edit the host says nothing of is let go.
      ed.onSurfaceEvent({ type: 'doc-changed' })
      ed.onSurfaceEvent({ type: 'edits-handed' })
      vi.advanceTimersByTime(AbstractEditor.HANDED_GRACE_MS)
      expect(held).toEqual([true, false, true, false])

      // Handing over with nothing held is not news.
      ed.onSurfaceEvent({ type: 'edits-handed' })
      expect(held).toEqual([true, false, true, false])
      ed.destroy()
    } finally { vi.useRealTimers() }
  })

  it('a doc-projected refreshes stats but is no edit the lens holds (#90)', () => {
    // The NodeView body projection materialises the server's own body markdown into
    // the doc after the mount's suppression window closes. It grows the document —
    // so the word count must follow it — but the user has authored nothing.
    const { ed } = rig()
    const seen = []
    ed.onEvent((ev) => seen.push(ev.type))
    ed.onSurfaceEvent({ type: 'doc-projected' })
    expect(ed.holdsEdits).toBe(false)
    expect(seen).toEqual(['doc-projected', 'stats'])
  })

  it('a throwing listener does not break the other registrants', () => {
    const { ed } = rig()
    const seen = []
    ed.onEvent(() => { throw new Error('boom') })
    ed.onEvent((ev) => { if (ev.type !== 'stats' && ev.type !== 'held-edits') seen.push(ev.type) })
    expect(() => ed.onSurfaceEvent({ type: 'doc-changed' })).not.toThrow()
    expect(seen).toEqual(['doc-changed'])
  })

  it('base setRawContent/createBlock DROP domain output (disconnected prompt behavior)', () => {
    const { ed } = rig()
    expect(() => ed.setRawContent('md')).not.toThrow()
    expect(() => ed.createBlock('code', {})).not.toThrow()
  })

  it('onSurfaceEvent for a NON doc-changed event feeds + emits only: the lens holds no edit', () => {
    const { ed } = rig()
    const seen = []
    ed.onEvent((ev) => { if (ev.type !== 'stats') seen.push(ev.type) })
    ed.onSurfaceEvent({ type: 'selection-changed' })
    expect(seen).toEqual(['selection-changed'])
    expect(ed.holdsEdits).toBe(false)
  })
})

describe('AbstractEditor SelectionModel wiring (P3.A)', () => {
  // Mounts a fake surface and returns handles to drive its notify + script its
  // feedSelection descriptor.
  function rig(mode = 'wysiwyg') {
    const ed = new FakeSurfaceEditor('u', { provider: fakeProvider() })
    ed.presentSurface(mode, document.createElement('div'), 'x')
    return { ed, surface: () => ed.surface, notify: () => ed.onSurfaceEvent.bind(ed) }
  }

  it('exposes an initial none SelectionContext for the editor uuid', () => {
    const ed = new FakeSurfaceEditor('doc-9', { provider: fakeProvider() })
    const ctx = ed.getSelectionContext()
    expect(ctx.docUuid).toBe('doc-9')
    expect(ctx.selectionType).toBe('none')
    expect(ctx.focusZone).toBe('editor')
    expect(Object.isFrozen(ctx)).toBe(true)
  })

  it('feeds the model on selection-changed → getSelectionContext reflects the descriptor', () => {
    const { ed, surface, notify } = rig()
    surface().feedDescriptor = { selectionType: 'caret', caret: 3, range: { from: 3, to: 3 }, blockId: 'b1', blockIds: ['b1'], blockKind: 'prose' }
    notify()({ type: 'selection-changed' })
    const ctx = ed.getSelectionContext()
    expect(ctx.blockId).toBe('b1')
    expect(ctx.caret).toBe(3)
    expect(ctx.selectionType).toBe('caret')
  })

  it('feeds on transaction and on focus-changed too', () => {
    const { ed, surface, notify } = rig()
    surface().feedDescriptor = { selectionType: 'block', blockId: 'bt', blockIds: ['bt'], blockKind: 'code', caret: 1, range: { from: 0, to: 2 } }
    notify()({ type: 'transaction' })
    expect(ed.getSelectionContext().blockId).toBe('bt')
    surface().feedDescriptor = { selectionType: 'block', blockId: 'bf', blockIds: ['bf'], blockKind: 'code', caret: 1, range: { from: 0, to: 2 } }
    notify()({ type: 'focus-changed' })
    expect(ed.getSelectionContext().blockId).toBe('bf')
  })

  it('does NOT feed the model on doc-changed (not a selection event)', () => {
    const { ed, surface, notify } = rig()
    notify()({ type: 'doc-changed' })
    expect(surface().feedCount).toBeUndefined() // feedSelection never called
    expect(ed.getSelectionContext().selectionType).toBe('none')
  })

  it('onSelectionUpdate fires on a meaningful change and still runs the legacy onEvent fan-out', () => {
    const { ed, surface, notify } = rig()
    const selUpdates = []
    const events = []
    ed.onSelectionUpdate((ctx) => selUpdates.push(ctx.blockId))
    ed.onEvent((ev) => events.push(ev.type))
    surface().feedDescriptor = { selectionType: 'caret', caret: 1, range: { from: 1, to: 1 }, blockId: 'b1', blockIds: ['b1'], blockKind: 'prose' }
    notify()({ type: 'selection-changed' })
    expect(selUpdates).toEqual(['b1'])
    // The raw selection-changed still reaches onEvent (legacy fan-out preserved);
    // P3.B ALSO bridges the model push as a selection-update on the same stream.
    expect(events).toContain('selection-changed')
    expect(events).toContain('selection-update')
  })

  it('a caret-only move within the same block does not fire onSelectionUpdate but is pullable', () => {
    const { ed, surface, notify } = rig()
    surface().feedDescriptor = { selectionType: 'caret', caret: 1, range: { from: 1, to: 1 }, blockId: 'b1', blockIds: ['b1'], blockKind: 'prose' }
    notify()({ type: 'selection-changed' }) // baseline
    const selUpdates = []
    ed.onSelectionUpdate((ctx) => selUpdates.push(ctx.caret))
    surface().feedDescriptor = { selectionType: 'caret', caret: 4, range: { from: 4, to: 4 }, blockId: 'b1', blockIds: ['b1'], blockKind: 'prose' }
    notify()({ type: 'selection-changed' })
    expect(selUpdates).toEqual([]) // coalesced
    expect(ed.getSelectionContext().caret).toBe(4) // but pullable
  })

  it('markdown surface focus-changed derives the markdown focus zone', () => {
    const { ed, surface, notify } = rig('markdown')
    surface().feedDescriptor = { selectionType: 'none' }
    notify()({ type: 'focus-changed' })
    expect(ed.getSelectionContext().focusZone).toBe('markdown')
  })
})

// ── P3.B: the push plumbing editor → tab → workspace ─────────────────────────────

describe('AbstractEditor selection-update onEvent bridge (P3.B)', () => {
  // Mounts a fake surface + scripts feedSelection; drives notify to push the model.
  function rig() {
    const ed = new FakeSurfaceEditor('u', { provider: fakeProvider() })
    ed.presentSurface('wysiwyg', document.createElement('div'), 'x')
    return { ed, surface: () => ed.surface, notify: () => ed.onSurfaceEvent.bind(ed) }
  }

  it("the model's meaningful push emits {type:'selection-update', context} on onEvent", () => {
    const { ed, surface, notify } = rig()
    const events = []
    ed.onEvent((ev) => events.push(ev))
    surface().feedDescriptor = { selectionType: 'caret', caret: 1, range: { from: 1, to: 1 }, blockId: 'b1', blockIds: ['b1'], blockKind: 'prose' }
    notify()({ type: 'selection-changed' })
    // BOTH the raw selection-changed (legacy fan-out food) and the model bridge event.
    const bridge = events.find((e) => e.type === 'selection-update')
    expect(bridge).toBeTruthy()
    expect(bridge.context.blockId).toBe('b1')
    expect(bridge.context.docUuid).toBe('u')
    expect(events.map((e) => e.type)).toContain('selection-changed')
  })

  it('a coalesced caret-only move does NOT emit a selection-update onEvent', () => {
    const { ed, surface, notify } = rig()
    surface().feedDescriptor = { selectionType: 'caret', caret: 1, range: { from: 1, to: 1 }, blockId: 'b1', blockIds: ['b1'], blockKind: 'prose' }
    notify()({ type: 'selection-changed' }) // baseline (fires once)
    const bridges = []
    ed.onEvent((ev) => { if (ev.type === 'selection-update') bridges.push(ev) })
    surface().feedDescriptor = { selectionType: 'caret', caret: 4, range: { from: 4, to: 4 }, blockId: 'b1', blockIds: ['b1'], blockKind: 'prose' }
    notify()({ type: 'selection-changed' })
    expect(bridges).toEqual([]) // coalesced — no meaningful change
  })
})

describe('SieveTab selection forwarding — the presence seam, host-ward', () => {
  // Presence flows the OPPOSITE way to everything else at the wall: the lens
  // ADVERTISES what it is looking at and the host listens. The listener is the
  // MOUNT, and the tab republishes what the mount hears — which is why the tab's
  // registry outlives the editor that fed it (a mode flip builds a new lens
  // against the same container).
  //
  // A mount is a real MountBinding here rather than a stub: it IS the
  // SelectionListener, and a test that faked it would be asserting the wiring
  // against its own idea of the seam.

  /** A tab with a mount attached, and the lens's advertise function. */
  function mountedTab(uuid = 'u') {
    const tab = new SieveTab(uuid)
    tab.attachMount(hostMount(uuid))
    return { tab, advertise: (ctx) => tab.mount.onSelectionChanged(ctx) }
  }

  it('republishes the advert the mounted lens made', () => {
    const { tab, advertise } = mountedTab()
    const seen = []
    tab.onSelectionUpdate((ctx) => seen.push(ctx))
    advertise({ blockId: 'b1', docUuid: 'u' })
    expect(seen).toEqual([{ blockId: 'b1', docUuid: 'u' }])
  })

  it('a lens registers the MOUNT as its selection listener when it attaches', () => {
    // The wiring under test: the tab hands the editor its mount, so the editor's
    // own SelectionModel push lands on the seam without either end naming the other.
    const { tab } = mountedTab()
    const ed = new FakeSurfaceEditor('u', { provider: fakeProvider() })
    tab.attachEditor(ed)
    ed.presentSurface('wysiwyg', document.createElement('div'), null)
    const seen = []
    tab.onSelectionUpdate((ctx) => seen.push(ctx.blockId))
    ed.surface.feedDescriptor = { selectionType: 'caret', caret: 1, range: { from: 1, to: 1 }, blockId: 'b1', blockIds: ['b1'], blockKind: 'prose' }
    ed.onSurfaceEvent({ type: 'selection-changed' })
    expect(seen).toEqual(['b1'])
  })

  it('a Tab-level listener survives an editor swap — the registry belongs to the TAB', () => {
    const { tab, advertise } = mountedTab()
    const seen = []
    tab.onSelectionUpdate((ctx) => seen.push(ctx.blockId))
    tab.attachEditor(new FakeSurfaceEditor('u', { provider: fakeProvider() }))
    advertise({ blockId: 'from-a' })
    tab.detachEditor()
    tab.attachEditor(new FakeSurfaceEditor('u', { provider: fakeProvider() }))
    advertise({ blockId: 'from-b' })
    expect(seen).toEqual(['from-a', 'from-b'])
  })

  it('the pull answers the last advert, from the mount', () => {
    const { tab, advertise } = mountedTab()
    expect(tab.getSelectionContext()).toBeNull()
    advertise({ blockId: 'b1' })
    expect(tab.getSelectionContext()).toEqual({ blockId: 'b1' })
  })

  it('detachMount ends the forward — the tab holds nothing for a container it closed', () => {
    const tab = new SieveTab('u')
    const mount = hostMount('u')
    tab.attachMount(mount)
    const seen = []
    tab.onSelectionUpdate((ctx) => seen.push(ctx.blockId))
    tab.detachMount()
    mount.onSelectionChanged(/** @type {any} */ ({ blockId: 'after-close' }))
    expect(seen).toEqual([])
    expect(tab.getSelectionContext()).toBeNull()
  })

  it('unsubscribe stops selection delivery', () => {
    const { tab, advertise } = mountedTab()
    const seen = []
    const unsub = tab.onSelectionUpdate((ctx) => seen.push(ctx.blockId))
    advertise({ blockId: 'b1' })
    unsub()
    advertise({ blockId: 'b2' })
    expect(seen).toEqual(['b1'])
  })

  it('a throwing selection listener does not break the others', () => {
    const { tab, advertise } = mountedTab()
    const seen = []
    tab.onSelectionUpdate(() => { throw new Error('boom') })
    tab.onSelectionUpdate((ctx) => seen.push(ctx.blockId))
    expect(() => advertise({ blockId: 'b1' })).not.toThrow()
    expect(seen).toEqual(['b1'])
  })
})

describe('SieveWorkspace.onSelectionUpdate republish (P3.B)', () => {
  // The whole presence chain, exercised through REAL objects: the mount is the
  // lens's SelectionListener, the tab republishes what the mount heard, and the
  // workspace republishes the ACTIVE tab's stream. push() enters at the seam a
  // lens would use.
  function open(ws, uuid, ctx = null) {
    const tab = ws.openTab(uuid)
    const mount = hostMount(uuid)
    tab.attachMount(mount)
    if (ctx) mount.onSelectionChanged(ctx)
    return { push: (c) => mount.onSelectionChanged(c) }
  }

  // Re-activates an ALREADY-open tab (the same-uuid re-activation flow). This is
  // the switch where the D4 synth fires: the target tab's mount already holds an
  // advert.
  function switchTo(ws, uuid) { ws.openTab(uuid) }

  it('republishes the ACTIVE tab pushes to onSelectionUpdate subscribers', () => {
    const ws = newWorkspace()
    const active = open(ws, 'doc-a')
    const seen = []
    ws.onSelectionUpdate((ctx) => seen.push(ctx && ctx.blockId))
    active.push({ blockId: 'b1' })
    expect(seen).toEqual(['b1'])
  })

  it('a BACKGROUND tab push does NOT reach onSelectionUpdate', () => {
    const ws = newWorkspace()
    const a = open(ws, 'doc-a')
    const b = open(ws, 'doc-b') // b now active, a background
    const seen = []
    ws.onSelectionUpdate((ctx) => seen.push(ctx && ctx.blockId))
    a.push({ blockId: 'from-bg' }) // background — ignored
    b.push({ blockId: 'from-active' })
    expect(seen).toEqual(['from-active'])
  })

  it('unsubscribe stops delivery', () => {
    const ws = newWorkspace()
    const a = open(ws, 'doc-a')
    const seen = []
    const unsub = ws.onSelectionUpdate((ctx) => seen.push(ctx && ctx.blockId))
    a.push({ blockId: 'b1' })
    unsub()
    a.push({ blockId: 'b2' })
    expect(seen).toEqual(['b1'])
  })

  it('D4: switching to a tab whose editor has a context synthesizes an immediate republish', () => {
    const ws = newWorkspace()
    open(ws, 'doc-a', { blockId: 'a-ctx' })
    open(ws, 'doc-b', { blockId: 'b-ctx' }) // both open+attached; b active
    const seen = []
    ws.onSelectionUpdate((ctx) => seen.push(ctx && ctx.blockId))
    switchTo(ws, 'doc-a') // re-activate the already-attached A → synth a-ctx now
    expect(seen).toEqual(['a-ctx'])
  })

  it('D4: active → null (teardown) emits a null context', () => {
    const ws = newWorkspace()
    open(ws, 'doc-a', { blockId: 'a-ctx' })
    const seen = []
    ws.onSelectionUpdate((ctx) => seen.push(ctx))
    ws.closeTab('doc-a') // active closed → null
    expect(seen).toEqual([null])
  })

  it('D4 null-guard: switching to a tab whose lens has advertised nothing synthesizes nothing', () => {
    const ws = newWorkspace()
    open(ws, 'doc-a', null) // mounted, but the lens has made no advert yet
    const seen = []
    ws.onSelectionUpdate((ctx) => seen.push(ctx))
    // the tab is already active from open(); switch to a second advert-less tab.
    open(ws, 'doc-b', null)
    expect(seen).toEqual([]) // nothing to synthesize
  })

  it('after a switch, the OLD tab is unsubscribed (no leak)', () => {
    const ws = newWorkspace()
    const a = open(ws, 'doc-a')
    const b = open(ws, 'doc-b') // now b active, a should be unsubscribed
    const seen = []
    ws.onSelectionUpdate((ctx) => seen.push(ctx && ctx.blockId))
    a.push({ blockId: 'stale' }) // a is background AND unsubscribed
    b.push({ blockId: 'live' })
    expect(seen).toEqual(['live'])
  })
})

describe('AbstractEditor.presentSurface (P2.B lifecycle)', () => {
  it('mounts via _createSurface and stores the root', () => {
    const ed = new FakeSurfaceEditor('u', { provider: fakeProvider() })
    const root = document.createElement('div')
    const s = ed.presentSurface('markdown', root, 'seed')
    expect(ed.made).toEqual([s])
    expect(s.mountArgs).toEqual([root, 'seed'])
    expect(ed.surface).toBe(s)
  })

  it('unmounts the previous surface BEFORE mounting the next', () => {
    const ed = new FakeSurfaceEditor('u', { provider: fakeProvider() })
    const root = document.createElement('div')
    ed.presentSurface('markdown', root, 'seed')
    ed.presentSurface('wysiwyg', root, { body: '', blocks: [] })
    // Each present ends in a bootstrap cue: mounting subscribes, and subscribing
    // cues with the whole container, so the fresh surface paints from the model.
    expect(ed.surfaceLog).toEqual(['mount:markdown', 'cue', 'unmount:markdown', 'mount:wysiwyg', 'cue'])
  })

  it('presentSurface on the abstract base throws — the repertoire lives on concrete types', () => {
    const ed = new AbstractEditor('u', { provider: fakeProvider() })
    expect(() => ed.presentSurface('markdown', document.createElement('div'), '')).toThrow('_createSurface')
  })
})

// A HOST names a mode and a root and supplies no content: which seed a surface
// needs is the lens's knowledge. A markdown surface is a verbatim buffer, so it
// is only ever presented over the container's own projection — the same ask the
// flip makes, which is also what hands the container's text over to that buffer.
describe('AbstractEditor.presentMode — the host names a mode, the lens fetches its seed', () => {
  it('markdown is seeded by the container projection, and asks for it exactly once', async () => {
    const { ed, provider, made } = noteRig('n')
    provider.getContents.mockResolvedValue('# from the container')
    const root = document.createElement('div')
    await ed.presentMode('markdown', root)
    expect(provider.getContents).toHaveBeenCalledTimes(1)
    expect(made[0].mountArgs).toEqual([root, '# from the container'])
    expect(ed.mode).toBe('markdown')
  })

  it('wysiwyg is seeded by nothing — the bootstrap cue paints it from the model', async () => {
    const { ed, provider, made } = noteRig('n')
    await ed.presentMode('wysiwyg', document.createElement('div'))
    expect(provider.getContents).not.toHaveBeenCalled()
    expect(made[0].mountArgs[1]).toBeNull()
    expect(made[0].changes).toHaveLength(1)
  })

  it('a projection that never arrives presents the BLOCKS instead — never an unseeded buffer', async () => {
    const { ed, provider, made } = noteRig('n')
    provider.getContents.mockRejectedValue(new Error('ws timeout: enter-markdown'))
    const errors = vi.spyOn(console, 'error').mockImplementation(() => {})
    await ed.presentMode('markdown', document.createElement('div'))
    expect(made).toHaveLength(1)
    expect(made[0].mode).toBe('wysiwyg')
    expect(ed.mode).toBe('wysiwyg')
    expect(errors).toHaveBeenCalled()
  })

  it('a whole-content container has no blocks to fall back to, so the failure reaches the host', async () => {
    const ed = new FakeSurfaceEditor('prompt:p', { provider: wholeContentProvider() })
    ed.provider.getContents.mockRejectedValue(new Error('refused'))
    await expect(ed.presentMode('markdown', document.createElement('div'))).rejects.toThrow('refused')
    expect(ed.made).toHaveLength(0)
  })
})

describe('the workspace LensTable — a kind decides the lens, never a uuid', () => {
  it.each([
    ['note', NoteEditor, BlockProviderAdapter, true, true, false],
    ['buffer', NoteEditor, BlockProviderAdapter, true, true, false],
    ['prompt', PromptEditor, PromptAdapter, false, false, false],
    ['code', BlockLens, ProviderAdapter, true, false, false],
    ['digital-note', DigitalNoteLens, InkProviderAdapter, true, false, false],
    ['ink-live', LiveInkLens, InkProviderAdapter, true, false, false],
    ['chat', ChatLens, ChatProviderAdapter, true, false, true],
    ['a-kind-nothing-draws', BlockLens, ProviderAdapter, true, false, false],
    ['', NoteEditor, BlockProviderAdapter, true, true, false],
  ])('%j mounts its lens over its provider', (kind, lens, provider, container, isDocument, pinsAskPanel) => {
    const mounting = SieveWorkspace.lensTable.lookup(kind)
    expect(mounting.lens).toBe(lens)
    expect(mounting.provider).toBe(provider)
    expect(mounting.container).toBe(container)
    expect(mounting.document).toBe(isDocument)
    expect(!!mounting.pinsAskPanel).toBe(pinsAskPanel)
    expect(Object.isFrozen(mounting)).toBe(true)
  })

  it('refuses a table that cannot mount a document or has no fallback', () => {
    const fallback = { lens: BlockLens, provider: ProviderAdapter, container: true }
    expect(() => new LensTable({}, fallback)).toThrow('must say how a note is mounted')
    expect(() => new LensTable({ note: fallback }, /** @type {any} */ (null))).toThrow('fallback')
  })

  it('a kind word the table holds only through Object.prototype is still the fallback', () => {
    expect(SieveWorkspace.lensTable.lookup('constructor').lens).toBe(BlockLens)
  })
})

describe('NoteEditor lifecycle — a lens holds no wire (issue #96)', () => {
  it('destroy unmounts the active surface and drops the container subscription', () => {
    const { ed, made, provider } = noteRig('n')
    ed.presentSurface('markdown', document.createElement('div'), 'x')
    expect(provider.subscribe).toHaveBeenCalledTimes(1)
    ed.destroy()
    expect(made[0].unmountCount).toBe(1)
    expect(ed.surface).toBeNull()
    // A lens hands back only what it took. Discarding the container's model is
    // the MOUNT's, and a lens that did either would be
    // deciding the lifetime of something it does not own.
    expect(provider.unsubscribe).toHaveBeenCalledWith(ed)
  })

  it('a second destroy is inert', () => {
    const { ed, made } = noteRig('n')
    ed.presentSurface('markdown', document.createElement('div'), 'x')
    ed.destroy()
    expect(() => ed.destroy()).not.toThrow()
    expect(made[0].unmountCount).toBe(1)
  })
})

// ── P2.B: setMode — the awaited in-place surface swap ───────────────────────────

describe('NoteEditor.setMode — the flip is ONE lens using both of its container\'s vocabularies', () => {
  afterEach(() => vi.useRealTimers())

  function flipRig(startMode = 'markdown') {
    const rig = noteRig('n')
    const root = document.createElement('div')
    rig.ed.presentSurface(startMode, root, startMode === 'markdown' ? 'seed' : null)
    rig.log.length = 0 // drop setup entries; tests assert the flip only
    return Object.assign(rig, { root })
  }

  it('markdown→wysiwyg: flushes, hands the WHOLE buffer back, and paints from the reparse', async () => {
    const rig = flipRig('markdown')
    rig.made[0].bodyValue = 'LIVE BODY'
    const held = deferred()
    rig.provider.setContents.mockReturnValue(held.promise)

    const flip = rig.ed.setMode('wysiwyg')
    // Flush first: the buffer Go is handed must be the one the user is looking at.
    expect(rig.log[0]).toBe('flush:markdown')
    expect(rig.provider.setContents).toHaveBeenCalledWith('LIVE BODY')
    // Nothing is torn down until Go has taken it — stay-on-failure.
    expect(rig.made[0].unmountCount).toBe(0)

    held.resolve()
    await expect(flip).resolves.toBe(true)
    expect(rig.log).toEqual(['flush:markdown', 'unmount:markdown', 'mount:wysiwyg', 'cue'])
    expect(rig.made[0].unmountCount).toBe(1) // exactly once
    // The new surface mounts EMPTY and is painted by its bootstrap cue: Go's
    // reparse reached the model, and the subscription is the one painting path.
    // Passing blocks through the flip would be a second one.
    expect(rig.made[1].mountArgs).toEqual([rig.root, null])
    expect(rig.made[1].changes).toHaveLength(1)
    expect(rig.ed.mode).toBe('wysiwyg')
  })

  it('wysiwyg→markdown: flushes, asks for the container\'s own projection, mounts it', async () => {
    const rig = flipRig('wysiwyg')
    rig.provider.getContents.mockResolvedValue('FROM GO')
    const flip = rig.ed.setMode('markdown')
    expect(rig.log[0]).toBe('flush:wysiwyg')
    await expect(flip).resolves.toBe(true)
    expect(rig.provider.getContents).toHaveBeenCalledTimes(1)
    expect(rig.log).toEqual(['flush:wysiwyg', 'unmount:wysiwyg', 'mount:markdown', 'cue'])
    // The projection is Go's — the frontend never serialises a document.
    expect(rig.made[1].mountArgs).toEqual([rig.root, 'FROM GO'])
    expect(rig.ed.mode).toBe('markdown')
  })

  it('a projection that never arrives leaves the editor exactly where it was', async () => {
    const rig = flipRig('wysiwyg')
    rig.provider.getContents.mockRejectedValue(new Error('ws timeout: enter-markdown'))
    await expect(rig.ed.setMode('markdown')).rejects.toThrow('ws timeout')
    expect(rig.made).toHaveLength(1)           // no new surface was ever created
    expect(rig.made[0].unmountCount).toBe(0)   // the old one never unmounted
    expect(rig.made[0].mounted).toBe(true)
    expect(rig.ed.mode).toBe('wysiwyg')        // stay-on-failure
  })

  it('a late projection is dropped — the failed flip took its continuation with it', async () => {
    const rig = flipRig('wysiwyg')
    const held = deferred()
    rig.provider.getContents.mockReturnValue(held.promise)
    const flip = rig.ed.setMode('markdown')
    const assertion = expect(flip).rejects.toThrow('gone')
    held.reject(new Error('gone'))
    await assertion
    expect(rig.made).toHaveLength(1)
    expect(rig.ed.mode).toBe('wysiwyg')
  })

  /** Puts blocks in the container the fake provider answers for. */
  function hold(provider, ...blocks) {
    for (const b of blocks) { provider._order.push(b.id); provider._blocks[b.id] = b }
    return provider
  }

  it('markdown→wysiwyg with an EMPTY buffer over a container that holds content is refused', async () => {
    const rig = flipRig('markdown')
    hold(rig.provider, { id: 'b1', kind: 'prose', attrs: { content: 'alpha alpha alpha' } })
    rig.made[0].bodyValue = '   '
    const errors = vi.spyOn(console, 'error').mockImplementation(() => {})

    await expect(rig.ed.setMode('wysiwyg')).rejects.toThrow('empty buffer')
    // The container is never told: a re-parse of nothing would replace what it
    // holds, and this lens would paint the result.
    expect(rig.provider.setContents).not.toHaveBeenCalled()
    expect(rig.made).toHaveLength(1)
    expect(rig.made[0].unmountCount).toBe(0)
    expect(rig.ed.mode).toBe('markdown')
    expect(errors).toHaveBeenCalled()
  })

  it('an emptied container still flips — emptiness alone is never the test', async () => {
    // Empty prose carries nothing, so a buffer with nothing in it states this
    // container correctly and the reader is allowed to have emptied it.
    const rig = flipRig('markdown')
    hold(rig.provider, { id: 'b1', kind: 'prose', attrs: { content: '' } })
    rig.made[0].bodyValue = ''
    await expect(rig.ed.setMode('wysiwyg')).resolves.toBe(true)
    expect(rig.provider.setContents).toHaveBeenCalledWith('')
    expect(rig.ed.mode).toBe('wysiwyg')
  })

  it('a structured block carries its payload in attrs, so an empty buffer over one is refused', async () => {
    const rig = flipRig('markdown')
    hold(rig.provider, { id: 'b1', kind: 'smart-image', attrs: { src: '/api/assets/x.png' } })
    rig.made[0].bodyValue = ''
    vi.spyOn(console, 'error').mockImplementation(() => {})
    await expect(rig.ed.setMode('wysiwyg')).rejects.toThrow('empty buffer')
    expect(rig.provider.setContents).not.toHaveBeenCalled()
  })

  it('setMode with a value not in EditorMode resolves false and asks the container nothing', async () => {
    const rig = flipRig('markdown')
    await expect(rig.ed.setMode('markdwon')).resolves.toBe(false)
    expect(rig.provider.getContents).not.toHaveBeenCalled()
    expect(rig.provider.setContents).not.toHaveBeenCalled()
    expect(rig.made).toHaveLength(1)
    expect(rig.ed.mode).toBe('markdown')
  })

  it('setMode to the current mode is a no-op resolving false', async () => {
    const rig = flipRig('markdown')
    await expect(rig.ed.setMode('markdown')).resolves.toBe(false)
    expect(rig.log).toEqual([])
  })

  it('setMode with no surface mounted is a no-op resolving false', async () => {
    await expect(noteRig('n').ed.setMode('markdown')).resolves.toBe(false)
  })

  it('a mode outside the lens\'s repertoire is refused, and the container is not asked', async () => {
    const rig = flipRig('markdown')
    await expect(rig.ed.setMode('outline')).resolves.toBe(false)
    expect(rig.provider.setContents).not.toHaveBeenCalled()
    expect(rig.ed.mode).toBe('markdown')
  })

  it('a WHOLE-CONTENT container has no second shape — the flip is refused by TYPE', async () => {
    // The refusal is not a uuid test or a subclass override: the provider carries
    // no block extension, so there is no block tree to present.
    const ed = new FakeSurfaceEditor('prompt:p', { provider: wholeContentProvider() })
    ed.presentSurface('markdown', document.createElement('div'), 'x')
    await expect(ed.setMode('wysiwyg')).resolves.toBe(false)
  })

  it('two modes that need no seed flip with no blocks capability, ask the container nothing, and hand the view over, as presenting again does', async () => {
    // A lens whose modes are two views of one container, neither a verbatim
    // buffer: the flip is a surface swap, and the surface left says where the
    // reader was to the one presented.
    class TwoViews extends withFakeSurfaces(AbstractEditor) {
      get _modes() { return ['first', 'second'] }
      get _defaultMode() { return 'first' }
      get _blockMode() { return 'first' }
      get _seedlessModes() { return ['first', 'second'] }
      get _innateCapabilities() { return { markdown: false, mentions: false, commands: false, blocks: false } }
      _createSurface(mode) {
        const s = super._createSurface(mode)
        s.handed = this._handedViewState
        s.viewState = () => ({ left: mode })
        return s
      }
    }
    const provider = wholeContentProvider()
    const ed = new TwoViews('u', { provider, viewState: { left: 'before' } })
    const root = document.createElement('div')
    await ed.presentMode('first', root)
    expect(ed.canEditBlocks).toBe(false)
    /** @type {any[]} */ const events = []
    ed.onEvent((e) => events.push(e.type))
    await expect(ed.setMode('second')).resolves.toBe(true)
    await expect(ed.toggleMode()).resolves.toBe(true)
    await ed.presentMode('second', root)
    expect(ed.made.map((m) => [m.mode, m.mountArgs[1], m.handed])).toEqual([
      ['first', null, { left: 'before' }], ['second', null, { left: 'first' }], ['first', null, { left: 'second' }],
      ['second', null, { left: 'first' }],
    ])
    expect(provider.getContents).not.toHaveBeenCalled()
    expect(provider.setContents).not.toHaveBeenCalled()
    expect(events.filter((t) => t === 'mode-changed')).toHaveLength(2)
  })

  it('a surface that presents the mode itself is not replaced: one mode-changed, and the stats and toolbar asked again', async () => {
    class OneSurface extends withFakeSurfaces(AbstractEditor) {
      get _modes() { return ['first', 'second'] }
      get _defaultMode() { return 'first' }
      get _blockMode() { return 'first' }
      get _seedlessModes() { return ['first', 'second'] }
      get _innateCapabilities() { return { markdown: false, mentions: false, commands: false, blocks: false } }
      _createSurface(mode) {
        const s = super._createSurface(mode)
        let shown = mode
        Object.defineProperty(s, 'mode', { get: () => shown })
        s.showMode = (/** @type {string} */ m) => { shown = m; return true }
        return s
      }
    }
    const ed = new OneSurface('u', { provider: wholeContentProvider() })
    await ed.presentMode('first', document.createElement('div'))
    const surface = ed.surface
    /** @type {any[]} */ const events = []
    ed.onEvent((e) => events.push(e.type))
    await expect(ed.setMode('second')).resolves.toBe(true)
    expect([ed.surface, ed.mode, ed.made.length]).toEqual([surface, 'second', 1])
    expect(events.filter((t) => t === 'mode-changed')).toHaveLength(1)
    expect(events).toEqual(expect.arrayContaining(['stats', 'toolbar-changed']))
  })

  it('reentrant setMode while a flip is in flight coalesces to the same promise', async () => {
    const rig = flipRig('markdown')
    const held = deferred()
    rig.provider.setContents.mockReturnValue(held.promise)
    const first = rig.ed.setMode('wysiwyg')
    const second = rig.ed.setMode('wysiwyg')
    expect(second).toBe(first)
    expect(rig.provider.setContents).toHaveBeenCalledTimes(1)
    held.resolve()
    await first
    expect(rig.made).toHaveLength(2) // exactly one new surface
  })

  it('destroy mid-flight: the flip dies without mounting anything', async () => {
    const rig = flipRig('markdown')
    const held = deferred()
    rig.provider.setContents.mockReturnValue(held.promise)
    const flip = rig.ed.setMode('wysiwyg')
    const assertion = expect(flip).rejects.toThrow()
    rig.ed.destroy()
    held.reject(new Error('editor destroyed'))
    await assertion
    expect(rig.made).toHaveLength(1) // no wysiwyg surface ever created
  })
})

// ── The ONE inbound path: the container cue ─────────────────────────────────────

describe('AbstractEditor.onChanged — origin-blind, and the only way in', () => {
  it('subscribing CUES immediately, so the mount IS the paint', () => {
    // Bootstrap is just the first onChanged. The surface mounts empty and the cue
    // paints it from the model the host already seeded — one painting path, with
    // no separate "initial render" to keep in step with the repaint.
    const { ed, made, provider } = noteRig('n')
    ed.presentSurface('wysiwyg', document.createElement('div'), null)
    expect(provider.subscribe).toHaveBeenCalledWith(ed)
    expect(made[0].log).toEqual(['mount:wysiwyg', 'cue'])
  })

  it('hands the cue AND the provider to the surface, which re-reads what changed', () => {
    const { ed, made, provider } = noteRig('n')
    ed.presentSurface('wysiwyg', document.createElement('div'), null)
    made[0].changes.length = 0
    provider._cue({ blockIds: ['b1', 'b2'], orderChanged: false })
    expect(made[0].changes).toEqual([{ blockIds: ['b1', 'b2'], orderChanged: false }])
  })

  it('says nothing about WHO changed the container — one repaint story, not one per origin', () => {
    // A cue from this lens\'s own verb, another lens, a finished AI job and the
    // watcher are the same event, and the contract cannot even express which was
    // which. This test exists to pin that absence.
    const { ed, made, provider } = noteRig('n')
    ed.presentSurface('wysiwyg', document.createElement('div'), null)
    made[0].changes.length = 0
    ed.createBlock('code', {}, 'b1')
    provider._cue({ blockIds: ['new-1'], orderChanged: true })
    expect(Object.keys(made[0].changes[0])).toEqual(['blockIds', 'orderChanged'])
  })

  it('a cue with no surface mounted is dropped safely', () => {
    const { ed } = noteRig('n')
    expect(() => ed.onChanged({ blockIds: ['b1'], orderChanged: false })).not.toThrow()
  })

  it('presenting a NEW surface drops the old subscription first', () => {
    // A torn-down surface that stayed subscribed would be cued into a DOM it no
    // longer owns.
    const { ed, provider } = noteRig('n')
    ed.presentSurface('wysiwyg', document.createElement('div'), null)
    ed.presentSurface('markdown', document.createElement('div'), 'x')
    expect(provider.unsubscribe).toHaveBeenCalledWith(ed)
    expect(provider.subscribe).toHaveBeenCalledTimes(2)
    expect(provider._listeners).toEqual([ed]) // subscribed exactly once, still
  })

  it('cues are HELD while a whole-container load is mid-flight', async () => {
    // A cue arriving mid-load names blocks against a model halfway through being
    // reset; reacting piecemeal would author tracked edits the user never made.
    // The repaint at the end of the load is the whole answer.
    let release
    const rig = noteRig('n', { loadContainer: vi.fn(() => new Promise((r) => { release = r })) })
    rig.ed.presentSurface('wysiwyg', document.createElement('div'), null)
    rig.made[0].changes.length = 0
    const reloading = rig.ed.reload()
    rig.provider._cue({ blockIds: ['mid-load'], orderChanged: false })
    expect(rig.made[0].changes).toEqual([])
    release({ body: '', version: 3 })
    await reloading
    expect(rig.made[0].painted).toBe(rig.provider)
  })
})

// ── flush/save routing ──────────────────────────────────────────────────────────

describe('flushSave routing — in-flight text down, then persist', () => {
  it('a NoteEditor flushes the active surface BEFORE asking the container to persist', () => {
    const { ed, made, log, provider } = noteRig('n')
    ed.presentSurface('markdown', document.createElement('div'), 'x')
    log.length = 0
    ed.flushSave()
    expect(made[0].flushCount).toBe(1)
    expect(log[0]).toBe('flush:markdown')
    expect(provider.requestPersist).toHaveBeenCalledTimes(1)
  })

  it('flushSave with no surface still asks the container to persist', () => {
    const { ed, provider } = noteRig('n')
    ed.flushSave()
    expect(provider.requestPersist).toHaveBeenCalledTimes(1)
  })

  it('a bare lens (no container) drops both halves rather than throwing', async () => {
    const ed = new FakeSurfaceEditor('u', { provider: fakeProvider() })
    ed.presentSurface('markdown', document.createElement('div'), 'x')
    await expect(ed.flushSave()).resolves.toBeUndefined()
  })

  it('a PROMPT persists by STATING ITSELF — the buffer IS the container', async () => {
    // requestPersist would be asking a container to write down what it holds, and
    // what a prompt holds is whatever this lens last said it was.
    const provider = wholeContentProvider()
    const ed = new (withFakeSurfaces(PromptEditor))('prompt:p', { provider })
    const surface = ed.presentSurface('markdown', document.createElement('div'), 'seed')
    surface.bodyValue = 'prompt body'
    ed.onSurfaceEvent({ type: 'doc-changed' })
    await ed.flushSave()
    expect(provider.setContents).toHaveBeenCalledWith('prompt body')
  })

  it('an UNTOUCHED prompt does not write — reading one must not write', async () => {
    // A save on open would be a write for a prompt merely READ.
    const provider = wholeContentProvider()
    const ed = new (withFakeSurfaces(PromptEditor))('prompt:p', { provider })
    const surface = ed.presentSurface('markdown', document.createElement('div'), 'seed')
    surface.bodyValue = 'seed'
    await ed.flushSave()
    expect(provider.setContents).not.toHaveBeenCalled()
  })

  it('a prompt holds its edit until the save is ANSWERED: handing the buffer over stores nothing, and a failed save keeps it', async () => {
    // No workspace frame tells a prompt's save: it is no stored container. The
    // answer to the save is the only word that it landed.
    const provider = wholeContentProvider()
    const ed = new (withFakeSurfaces(PromptEditor))('prompt:p', { provider })
    ed.presentSurface('markdown', document.createElement('div'), 'seed')
    ed.onSurfaceEvent({ type: 'doc-changed' })
    ed.onSurfaceEvent({ type: 'edits-handed' })
    expect(ed.holdsEdits).toBe(true)

    provider.setContents.mockRejectedValueOnce(new Error('disk full'))
    const logged = vi.spyOn(console, 'error').mockImplementation(() => {})
    await ed.flushSave()
    logged.mockRestore()
    expect(ed.holdsEdits).toBe(true)

    await ed.saveAndSettle()
    expect(ed.holdsEdits).toBe(false)
    ed.destroy()
  })

  it('PromptEditor mode is markdown by default (fixed)', () => {
    expect(new PromptEditor('prompt:p', { provider: wholeContentProvider() }).mode).toBe('markdown')
  })

  it('a prompt skips the save while a whole-container load is mid-flight', async () => {
    // A save now would race the re-render; isSaveSuppressed is the same flag that
    // holds the container cues.
    let release
    const provider = wholeContentProvider()
    const ed = new (withFakeSurfaces(PromptEditor))('prompt:p', {
      provider, loadContainer: vi.fn(() => new Promise((r) => { release = r })),
    })
    ed.presentSurface('markdown', document.createElement('div'), 'seed')
    const reloading = ed.reload()
    expect(ed.isSaveSuppressed()).toBe(true)
    await ed.flushSave()
    expect(provider.setContents).not.toHaveBeenCalled()
    release({ body: 'x' })
    await reloading
    expect(ed.isSaveSuppressed()).toBe(false)
  })
})

// ── P2.A fix wave: workspace-owned editor lifecycle (the ONE teardown path) ──────

const OPEN = ContainerModelFeed.prototype.open
const CLOSE = ContainerModelFeed.prototype.close

describe('SieveWorkspace.activateDocument editor lifecycle (P2.A fix wave)', () => {
  afterEach(() => vi.restoreAllMocks())

  // A Workspace whose containers' models are logged as they are opened and
  // discarded, by uuid.
  function loggingWorkspace(log) {
    vi.spyOn(ContainerModelFeed.prototype, 'open').mockImplementation(function (uuid, kind) {
      if (!this.get(uuid)) log.push('open:' + uuid)
      return OPEN.call(this, uuid, kind)
    })
    vi.spyOn(ContainerModelFeed.prototype, 'close').mockImplementation(function (uuid) {
      if (this.get(uuid)) log.push('close:' + uuid)
      CLOSE.call(this, uuid)
    })
    return newWorkspace()
  }
  const edOpts = {}

  it("tab switch: A's model is discarded before B's is opened, exactly once", () => {
    const log = []
    const w = loggingWorkspace(log)
    const tabA = w.activateDocument('doc-a', edOpts)
    const tabB = w.activateDocument('doc-b', edOpts)

    expect(log).toEqual(['open:doc-a', 'close:doc-a', 'open:doc-b']) // A closed BEFORE B opened; A closed exactly once
    expect(tabA.editor).toBeNull() // detached after destroy
    expect(tabB.editor).toBeInstanceOf(NoteEditor)
    expect(w.activeTab).toBe(tabB)
  })

  it("tab switch: the outgoing editor's view state is kept on its tab and handed to that tab's next editor", () => {
    const w = loggingWorkspace([])
    const tabA = w.activateDocument('doc-a', edOpts)
    const state = Object.freeze({ page: 'p2' })
    Object.defineProperty(tabA.editor, 'viewState', { get: () => state })
    w.activateDocument('doc-b', edOpts)
    expect(tabA.viewState).toBe(state)
    w.activateDocument('doc-a', edOpts)
    expect([tabA.editor.viewState, w.getTab('doc-b').viewState]).toEqual([state, null])
  })

  it("tab switch: the outgoing tab's scroll is kept through the bound editor, as a whole offset", () => {
    const services = fakeServices()
    const w = newWorkspace(services)
    const tabA = w.activateDocument('doc-a', edOpts)
    vi.spyOn(tabA.editor, 'getSelectionContext').mockReturnValue(/** @type {any} */ ({ scroll: 420.6 }))
    w.activateDocument('doc-b', edOpts)
    expect(services.editor.SetScroll.mock.calls).toEqual([['doc-a', 421]])
  })

  // The leaf an address names, and the text sought there, reach the lens of the
  // container it opened at the activation that open causes — a new lens, or the
  // one kept — and only there.
  describe('openAddress reveals the leaf the address names', () => {
    /** @param {SieveWorkspace} w @param {string} uuid @param {string} blockId @param {string} [seek] */
    const openAt = async (w, uuid, blockId, seek) => {
      vi.mocked(w.desktop.Open).mockResolvedValue(/** @type {any} */ ({ tab: { id: uuid, mode: 'wysiwyg' }, leaf: blockId }))
      expect(await w.openAddress('sieve://' + uuid + (blockId ? '/' + blockId : ''), seek)).toBe(true)
    }
    let prevHtmx
    let prevFetch
    beforeEach(() => {
      prevHtmx = window.htmx
      prevFetch = global.fetch
      window.htmx = /** @type {any} */ ({
        ajax: vi.fn(() => Promise.resolve()),
        swap: (_target, _content, _spec, swapOptions) => swapOptions.afterSettleCallback(),
      })
      global.fetch = /** @type {any} */ (vi.fn(() => Promise.resolve({ ok: true, text: () => Promise.resolve('') })))
    })
    afterEach(() => { window.htmx = prevHtmx; global.fetch = prevFetch })

    it.each([
      ['a container not open', [], 'doc-a', 'b7', undefined, [['doc-a', 'b7', undefined]]],
      ['a container open in another tab', ['doc-a', 'doc-b'], 'doc-a', 'b7', undefined, [['doc-a', 'b7', undefined]]],
      ['the active container', ['doc-a'], 'doc-a', 'b7', undefined, [['doc-a', 'b7', undefined]]],
      ['a leaf and the text sought there, as given', [], 'doc-a', 'b7', ' the quoted words…', [['doc-a', 'b7', ' the quoted words…']]],
      ['a whole container', [], 'doc-a', '', 'the quoted words', []],
    ])('%s', async (_name, before, uuid, blockId, seek, want) => {
      const w = loggingWorkspace([])
      for (const id of before) w.activateDocument(id, edOpts)
      /** @type {Array<[string, string, string|undefined]>} */ const revealed = []
      vi.spyOn(Lens.prototype, 'reveal').mockImplementation(function (leaf, sought) { revealed.push([this.uuid, leaf, sought]) })
      await openAt(w, uuid, blockId, seek)
      expect(revealed).toEqual([])
      w.activateDocument(uuid, edOpts)
      w.activateDocument(uuid, edOpts)
      expect(revealed).toEqual(want)
    })

    it('another activation first discards it', async () => {
      const w = loggingWorkspace([])
      /** @type {string[]} */ const revealed = []
      vi.spyOn(Lens.prototype, 'reveal').mockImplementation((leaf) => { revealed.push(leaf) })
      await openAt(w, 'doc-a', 'b7')
      w.activateDocument('doc-b', edOpts)
      w.activateDocument('doc-a', edOpts)
      expect(revealed).toEqual([])
    })
  })

  it('a lens the workspace mounts is handed the workspace\'s lens host', () => {
    const w = loggingWorkspace([])
    expect(w.activateDocument('doc-a', edOpts).editor.lensHost).toBe(w.lensHost)
  })

  it('same-uuid re-activation keeps the editor instance and its model', () => {
    const log = []
    const w = loggingWorkspace(log)
    const tab1 = w.activateDocument('doc-a', edOpts)
    const ed1 = tab1.editor

    const tab2 = w.activateDocument('doc-a', edOpts)
    expect(tab2).toBe(tab1)
    expect(tab2.editor).toBe(ed1) // same instance — no destroy, no new model
    expect(log).toEqual(['open:doc-a'])
  })

  it('teardown to empty: single destroy, tab closed, no throw; repeat is a no-op', () => {
    const log = []
    const w = loggingWorkspace(log)
    w.activateDocument('doc-a', edOpts)

    expect(() => w.activateDocument('', edOpts)).not.toThrow()
    expect(log.filter((e) => e.startsWith('close:')).length).toBe(1) // exactly one close
    expect(w.getTab('doc-a')).toBeNull()
    expect(w.activeTab).toBeNull()

    // Second teardown with nothing open must not throw or close anything else.
    expect(() => w.activateDocument('', edOpts)).not.toThrow()
    expect(log.filter((e) => e.startsWith('close:')).length).toBe(1)
  })

  it('re-activating a tab whose lens died out of band RETIRES the old mount', () => {
    // An editor torn down out of band leaves the tab holding a mount with no lens
    // on it. The next activation must retire that mount, not merely stop pointing
    // at it, and the mount it builds has a model of its own that the stale one,
    // torn down later, leaves alone.
    const log = []
    const w = loggingWorkspace(log)
    const tab = w.activateDocument('doc-a', edOpts)
    tab.editor.destroy()
    tab.detachEditor()          // what an OOB swap leaves behind
    const stale = tab.mount

    w.activateDocument('doc-a', edOpts)
    expect(tab.mount).not.toBe(stale)
    expect(log).toEqual(['open:doc-a', 'close:doc-a', 'open:doc-a'])
    stale.close()
    expect(log).toHaveLength(3)
  })

  it('prompt tabs participate, over a mount that is no container', () => {
    const log = []
    const w = loggingWorkspace(log)
    w.activateDocument('doc-a', edOpts)
    const promptTab = w.activateDocument('p', edOpts, 'prompt')

    expect(promptTab.editor).toBeInstanceOf(PromptEditor)
    expect(promptTab.kind).toBe('prompt')
    expect(promptTab.mount.provider).toBeInstanceOf(PromptAdapter)
    expect(log).toEqual(['open:doc-a', 'close:doc-a', 'open:p'])
  })

  it('the lens follows the stated kind: a prompt-shaped id stated a note is a note', () => {
    const w = loggingWorkspace([])
    const tab = w.activateDocument('prompt:p', edOpts, 'note')
    expect(tab.editor).toBeInstanceOf(NoteEditor)
    expect(tab.mount.provider).toBeInstanceOf(BlockProviderAdapter)
  })

  describe("the Ask panel, pinned open for a tab whose mounting says so", () => {
    /** A workspace whose chrome includes the one Ask panel, over its structural DOM. */
    function withPanel() {
      document.body.innerHTML = '<div id="ask-panel" class="ask-panel"><div class="ask-composer">' +
        '<div class="ask-handle"></div><div class="ask-popup__input"></div>' +
        '<div class="ask-popup__footer"><button class="ask-popup__send">Send</button></div></div></div>'
      vi.spyOn(ComposerEditor.prototype, 'presentSurface').mockImplementation(() => /** @type {any} */ (null))
      const w = loggingWorkspace([])
      w.bootChrome()
      return { w, el: /** @type {HTMLElement} */ (document.getElementById('ask-panel')) }
    }
    afterEach(() => { document.body.innerHTML = ''; vi.restoreAllMocks(); vi.useRealTimers() })

    it.each([
      ['chat', ChatLens, true],
      ['note', NoteEditor, false],
      ['code', BlockLens, false],
    ])('a %s tab gets its lens, and the panel pinned open only where its kind says so', (kind, lens, pinned) => {
      const { w, el } = withPanel()
      const tab = w.activateDocument('doc-' + kind, edOpts, kind)
      expect(tab.editor).toBeInstanceOf(lens)
      expect(el.classList.contains('is-pinned')).toBe(pinned)
      expect(el.classList.contains('is-open')).toBe(pinned)
    })

    it('is ONE panel across a chat and a note, pinned open only while the chat is active, the chat\'s draft its own', () => {
      const { w, el } = withPanel()
      const panel = w.askPanel
      w.activateDocument('doc-chat', edOpts, 'chat')
      const chatDraft = panel?.composer?.provider
      expect(panel?.composer?.place).toBe('doc-chat')
      expect(panel?.composer?.editor).toBeInstanceOf(ComposerEditor)
      w.activateDocument('doc-a', edOpts)
      expect(w.askPanel).toBe(panel)
      expect(panel?.composer?.place).toBe('')
      expect(el.classList.contains('is-pinned')).toBe(false)
      w.activateDocument('doc-chat', edOpts, 'chat')
      expect(el.classList.contains('is-pinned')).toBe(true)
      expect(panel?.composer?.provider).toBe(chatDraft)
      w.activateDocument('', edOpts)
      expect(el.classList.contains('is-pinned')).toBe(false)
    })

    it('hands the panel a quote with the uuid of the container the active tab holds, and asks nothing else of it on any other event', () => {
      const { w } = withPanel()
      const quote = vi.spyOn(AskPanel.prototype, 'insertQuote').mockImplementation(() => {})
      w.activateDocument('doc-chat', edOpts, 'chat')
      w.onEditorModeEvent({ type: 'selection-changed' })
      w.onEditorModeEvent({ type: SurfaceIntent.QUOTE, blockId: 'x-1', text: 'the scanner trims' })
      expect(quote.mock.calls).toEqual([['doc-chat', 'x-1', 'the scanner trims']])
    })

    it.each([
      ['its tab closes', (/** @type {SieveWorkspace} */ w) => w.closeTab('doc-chat')],
      ['it is deleted', (/** @type {SieveWorkspace} */ w) => {
        w.bootEditorLifecycle()
        document.dispatchEvent(new CustomEvent('sieve:container-deleted', { detail: { uuid: 'doc-chat' } }))
      }],
    ])('a chat\'s draft goes when %s', (_name, gone) => {
      const { w } = withPanel()
      const panel = w.askPanel
      w.activateDocument('doc-chat', edOpts, 'chat')
      const chatDraft = panel?.composer?.provider
      w.activateDocument('doc-a', edOpts)
      gone(w)
      w.activateDocument('doc-chat', edOpts, 'chat')
      expect(panel?.composer?.provider).not.toBe(chatDraft)
    })

    it('keeps document.activeElement inside the Ask composer after 200ms across sidebar open, tab switch, new chat, and re-clicking the active chat sidebar row', () => {
      vi.useFakeTimers()
      const { w, el } = withPanel()
      const inputHost = /** @type {HTMLElement} */ (el.querySelector('.ask-popup__input'))
      const sidebarRow = document.createElement('button')
      sidebarRow.className = 'sidebar__file ink-tree__item'
      document.body.appendChild(sidebarRow)

      vi.mocked(ComposerEditor.prototype.presentSurface).mockRestore()
      vi.spyOn(ComposerEditor.prototype, '_createSurface').mockImplementation(function () {
        const surface = new FakeSurface('wysiwyg')
        const origMount = surface.mount.bind(surface)
        surface.mount = (rootEl, content) => {
          origMount(rootEl, content)
          const editable = document.createElement('button')
          editable.className = 'ProseMirror'
          rootEl.appendChild(editable)
          surface.editorPaneValue = {
            commands: { focus: () => { editable.focus() } },
          }
        }
        return /** @type {any} */ (surface)
      })

      // 1. Open chat from sidebar (focus starts on the clicked sidebar row)
      sidebarRow.focus()
      expect(document.activeElement).toBe(sidebarRow)
      w.activateDocument('chat-1', edOpts, 'chat')
      vi.advanceTimersByTime(200)
      expect(inputHost.contains(document.activeElement)).toBe(true)
      expect(w.askPanel?.composer?.hasFocus()).toBe(true)

      // 2. Switch from a note to a chat
      w.activateDocument('note-1', edOpts, 'note')
      sidebarRow.focus()
      w.activateDocument('chat-1', edOpts, 'chat')
      vi.advanceTimersByTime(200)
      expect(inputHost.contains(document.activeElement)).toBe(true)
      expect(w.askPanel?.composer?.hasFocus()).toBe(true)

      // 3. Create a new chat
      sidebarRow.focus()
      w.activateDocument('chat-2', edOpts, 'chat')
      vi.advanceTimersByTime(200)
      expect(inputHost.contains(document.activeElement)).toBe(true)
      expect(w.askPanel?.composer?.hasFocus()).toBe(true)

      // 4. Re-click the already-active chat's sidebar row (focus moves to row on mousedown)
      sidebarRow.focus()
      expect(document.activeElement).toBe(sidebarRow)
      w.activateDocument('chat-2', edOpts, 'chat')
      vi.advanceTimersByTime(200)
      expect(inputHost.contains(document.activeElement)).toBe(true)
      expect(w.askPanel?.composer?.hasFocus()).toBe(true)
    })
  })

  describe('the workspace toolbar', () => {
    /** A workspace over a toolbar host in the document. */
    function withToolbar() {
      const bar = document.createElement('div')
      bar.id = 'editor-toolbar'
      document.body.appendChild(bar)
      return { bar, w: loggingWorkspace([]) }
    }
    afterEach(() => { document.body.innerHTML = '' })

    it('shows the active lens\'s answer on every switch, and empties for a lens with none and on teardown', () => {
      const { bar, w } = withToolbar()
      const ids = () => [...bar.querySelectorAll('[id]')].map((el) => el.id)
      w.activateDocument('doc-a', edOpts)
      expect(ids()).toEqual(['tb-toggle-mode-btn', 'tb-spellcheck-btn', 'tb-clip-btn', 'tb-attach-btn', 'tb-explain-btn', 'tb-ask-btn', 'tb-help-btn'])
      w.activateDocument('p', edOpts, 'prompt')
      expect(bar.childElementCount).toBe(0)
      w.activateDocument('blk-1', edOpts, 'code')
      expect(bar.childElementCount).toBe(0)
      w.activateDocument('doc-a', edOpts)
      expect(ids()[0]).toBe('tb-toggle-mode-btn')
      w.activateDocument('', edOpts)
      expect(bar.childElementCount).toBe(0)
    })

    it('asks the lens again when it presents a surface, and follows the tab closed under it', () => {
      const { bar, w } = withToolbar()
      const tab = w.activateDocument('doc-a', edOpts)
      const asked = vi.spyOn(tab.editor, 'toolbarContents')
      tab.editor.presentSurface('markdown', document.createElement('div'), 'the body')
      expect(asked).toHaveBeenCalledTimes(1)
      w.closeTab('doc-a')
      expect(bar.childElementCount).toBe(0)
    })
  })

  it('a container whose kind has no lens of its own mounts the fallback lens, read-only, over a model of its own', () => {
    const log = []
    const w = loggingWorkspace(log)
    const tab = w.activateDocument('blk-1', edOpts, 'code')
    expect(tab.editor).toBeInstanceOf(BlockLens)
    expect(tab.mount.provider.constructor).toBe(ProviderAdapter)
    expect(tab.editor.getCapabilities()).toEqual({ markdown: false, mentions: false, commands: false, blocks: false, ask: false })
    expect(log).toEqual(['open:blk-1'])
  })
})

// ── P4.F: the editor.js BOOT/LIFECYCLE half moved onto SieveWorkspace ────────────
// activeEditor / initEditor / #syncShell / onEditorModeEvent /
// flushSave were editor.js free functions + module vars; they are now Workspace
// methods (editor.js is DELETED). These pin the load-bearing invariants the move
// had to preserve: the initEditor staleness guard and onEditorModeEvent attach-once.
describe('SieveWorkspace editor lifecycle (P4.F — moved from editor.js)', () => {
  let origFetch
  beforeEach(() => { origFetch = global.fetch })
  afterEach(() => { global.fetch = origFetch; vi.unstubAllGlobals(); vi.restoreAllMocks(); document.body.classList.remove('markdown-mode', 'presenting') })

  /** A workspace whose active tab holds a real mount with a scripted load answer
   *  and a mounted fake-surface note editor, so initEditor runs its whole load path.
   *  @param {object} answer the load answer's typed shape */
  function loadRig(answer, kind = 'note') {
    const services = fakeServices()
    const w = newWorkspace(services)
    const tab = w.openTab('doc-a', kind)
    const mount = hostMount('doc-a', kind)
    vi.spyOn(mount, 'load').mockResolvedValue(Object.assign({ body: '', meta: { mode: 'wysiwyg' }, scroll: 0, version: 0, presenting: false }, answer))
    tab.attachMount(mount)
    const ed = new FakeSurfaceNoteEditor('doc-a', { provider: fakeProvider() })
    vi.spyOn(ed, 'restoreScroll')
    vi.spyOn(ed, 'applyPosition')
    vi.spyOn(ed, 'activated')
    tab.attachEditor(ed)
    return { w, tab, ed, services, el: document.createElement('div') }
  }
  const settle = async () => { for (let i = 0; i < 6; i++) await new Promise((r) => setTimeout(r, 0)) }

  it('initEditor loads the container once the declaration naming it shown has settled', async () => {
    const { w, tab, services, el } = loadRig({})
    const declared = deferred()
    services.editor.SetActiveTab.mockImplementation(() => declared.promise)
    await w.bootEvents()
    w.initEditor(el, 'doc-a')
    await settle()
    expect(services.editor.SetActiveTab.mock.calls).toEqual([['doc-a']])
    expect(tab.mount.load).not.toHaveBeenCalled()
    declared.resolve()
    await settle()
    expect(tab.mount.load).toHaveBeenCalledTimes(1)
  })

  it('initEditor on initial open with scroll 0 delegates to activated({ scroll: 0, fresh: true, last: null })', async () => {
    const { w, ed, el } = loadRig({ scroll: 0 })
    w.initEditor(el, 'doc-a')
    await settle()
    expect(ed.activated).toHaveBeenCalledTimes(1)
    expect(ed.activated).toHaveBeenCalledWith({ scroll: 0, fresh: true, last: null })
    expect(ed.restoreScroll).not.toHaveBeenCalled()
  })

  it('initEditor on initial open with scroll > 0 delegates to activated with preserved scroll', async () => {
    const { w, ed, el } = loadRig({ scroll: 240 })
    w.initEditor(el, 'doc-a')
    await settle()
    expect(ed.activated).toHaveBeenCalledTimes(1)
    expect(ed.activated).toHaveBeenCalledWith({ scroll: 240, fresh: true, last: null })
    expect(ed.restoreScroll).not.toHaveBeenCalled()
  })

  it('initEditor on background reload (same uuid / reloadChannelless) calls restoreScroll without calling activated', async () => {
    const { w, ed, el } = loadRig({ scroll: 120 }, 'prompt')
    w.bootEditorLifecycle()
    w.initEditor(el, 'doc-a', 'markdown', 'prompt')
    await settle()
    expect(ed.activated).toHaveBeenCalledTimes(1)
    expect(ed.restoreScroll).not.toHaveBeenCalled()

    ed.activated.mockClear()
    w.reloadShown('doc-a')
    await settle()
    expect(ed.activated).not.toHaveBeenCalled()
    expect(ed.restoreScroll).toHaveBeenCalledTimes(1)
    expect(ed.restoreScroll).toHaveBeenCalledWith(120)
  })

  it('initEditor on tab revisit passes fresh: false and last selection to activated', async () => {
    const { w, tab, ed, el } = loadRig({ scroll: 80 })
    w.initEditor(el, 'doc-a')
    await settle()
    expect(tab.hasActivated).toBe(true)

    const savedViewState = { caret: 42, range: { from: 42, to: 42 }, selection: { from: 42, to: 42 } }
    Object.defineProperty(ed, 'viewState', { get: () => savedViewState })

    // Switch away to doc-b (destroys ed, recording ed.viewState into tab.viewState, sets currentUuid to doc-b)
    w.initEditor(document.createElement('div'), 'doc-b', 'markdown', 'prompt')
    expect(tab.viewState).toBe(savedViewState)

    // Build real second editor for doc-a on return; do NOT stub getSelectionContext
    const mount2 = hostMount('doc-a', 'note')
    vi.spyOn(mount2, 'load').mockResolvedValue({ body: '', meta: { mode: 'wysiwyg' }, scroll: 80, version: 0, presenting: false })
    tab.attachMount(mount2)
    const ed2 = new FakeSurfaceNoteEditor('doc-a', { provider: fakeProvider() })
    vi.spyOn(ed2, 'activated')
    tab.attachEditor(ed2)

    // Switch back to doc-a
    w.initEditor(el, 'doc-a')
    await settle()

    expect(ed2.activated).toHaveBeenCalledWith({ scroll: 80, fresh: false, last: savedViewState })
  })

  describe('WysiwygSurface, MarkdownSurface, and ChatLens activation caret and scroll placement', () => {
    class StubWysiwygSurface extends WysiwygSurface {
      constructor(pane) {
        super(/** @type {any} */ ({ uuid: 'doc-a', provider: fakeProvider(), getCapabilities: () => ({}) }))
        this._pane = pane
      }
      get editorPane() { return this._pane }
    }

    const flushRafs = () => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))

    it('WysiwygSurface with scroll 0 and fresh true focuses view and places caret at 0 immediately', () => {
      const dom = document.createElement('div')
      const focusSpy = vi.fn()
      const setSelSpy = vi.fn()
      const pane = {
        view: { dom, focus: focusSpy, posAtCoords: vi.fn() },
        state: { doc: { content: { size: 50 } } },
        commands: { setTextSelection: setSelSpy },
      }
      const surface = new StubWysiwygSurface(pane)
      surface.activated({ scroll: 0, fresh: true, last: null })
      expect(focusSpy).toHaveBeenCalledTimes(1)
      expect(setSelSpy).toHaveBeenCalledWith({ from: 0, to: 0 })
      expect(pane.view.posAtCoords).not.toHaveBeenCalled()
    })

    it('WysiwygSurface with scroll > 0 and fresh true resolves viewport-top caret via posAtCoords after double-RAF scroll and focuses with preventScroll', async () => {
      const scroller = document.createElement('div')
      scroller.id = 'htmx-editor'
      scroller.getBoundingClientRect = () => /** @type {any} */ ({ left: 20, top: 80, width: 600, height: 400 })
      const root = document.createElement('div')
      scroller.appendChild(root)
      document.body.appendChild(scroller)

      const dom = document.createElement('div')
      const focusSpy = vi.fn()
      const setSelSpy = vi.fn()
      let scrollAtCoordsRead = -1
      const posAtCoords = vi.fn(() => {
        scrollAtCoordsRead = scroller.scrollTop
        return { pos: 18, inside: 16 }
      })
      const pane = {
        view: { dom, focus: focusSpy, posAtCoords },
        state: { doc: { content: { size: 50 } } },
        commands: { setTextSelection: setSelSpy },
      }
      const surface = new StubWysiwygSurface(pane)
      root.appendChild(dom)
      surface.activated({ scroll: 240, fresh: true, last: null })

      // Before double-RAF settles, posAtCoords and selection have not fired prematurely.
      expect(posAtCoords).not.toHaveBeenCalled()
      expect(setSelSpy).not.toHaveBeenCalled()

      await flushRafs()

      expect(scroller.scrollTop).toBe(240)
      expect(scrollAtCoordsRead).toBe(240)
      expect(posAtCoords).toHaveBeenCalledWith({ left: 21, top: 81 })
      expect(setSelSpy).toHaveBeenCalledWith({ from: 18, to: 18 })
      expect(focusSpy).toHaveBeenCalledWith({ preventScroll: true })
      expect(scroller.scrollTop).toBe(240)
      scroller.remove()
    })

    it('WysiwygSurface on tab return (fresh: false, last) restores selection and applies scroll', () => {
      const dom = document.createElement('div')
      const focusSpy = vi.fn()
      const setSelSpy = vi.fn()
      const pane = {
        view: { dom, focus: focusSpy, posAtCoords: vi.fn() },
        state: { doc: { content: { size: 50 } } },
        commands: { setTextSelection: setSelSpy },
      }
      const surface = new StubWysiwygSurface(pane)
      surface.activated({ scroll: 150, fresh: false, last: { selection: { caret: 33, range: { from: 33, to: 33 } } } })
      expect(setSelSpy).toHaveBeenCalledWith({ from: 33, to: 33 })
      expect(focusSpy).toHaveBeenCalled()
    })

    it('WysiwygSurface with scroll > 0 falls back safely to caret 0 with preventScroll when posAtCoords returns null (jsdom no-layout)', async () => {
      const scroller = document.createElement('div')
      scroller.id = 'htmx-editor'
      const dom = document.createElement('div')
      scroller.appendChild(dom)
      document.body.appendChild(scroller)

      const focusSpy = vi.fn()
      const setSelSpy = vi.fn()
      const posAtCoords = vi.fn(() => null)
      const pane = {
        view: { dom, focus: focusSpy, posAtCoords },
        state: { doc: { content: { size: 50 } } },
        commands: { setTextSelection: setSelSpy },
      }
      const surface = new StubWysiwygSurface(pane)
      surface.activated({ scroll: 300, fresh: true, last: null })

      await flushRafs()

      expect(posAtCoords).toHaveBeenCalledTimes(1)
      expect(setSelSpy).toHaveBeenCalledWith({ from: 0, to: 0 })
      expect(focusSpy).toHaveBeenCalledWith({ preventScroll: true })
      expect(scroller.scrollTop).toBe(300)
      scroller.remove()
    })

    it('MarkdownSurface with scroll 0 and fresh true focuses textarea at caret 0', () => {
      const root = document.createElement('div')
      document.body.appendChild(root)
      const surface = new MarkdownSurface(/** @type {any} */ ({ setRawContent() {}, reload() {}, onSurfaceEvent() {} }))
      surface.mount(root, 'first line\nsecond line\nthird line\nfourth line')
      const ta = /** @type {HTMLTextAreaElement} */ (root.querySelector('textarea.markdown-editor'))
      const focusSpy = vi.spyOn(ta, 'focus')

      surface.activated({ scroll: 0, fresh: true, last: null })
      expect(ta.selectionStart).toBe(0)
      expect(ta.selectionEnd).toBe(0)
      expect(focusSpy).toHaveBeenCalled()

      surface.unmount()
      root.remove()
    })

    it('MarkdownSurface on tab return (fresh: false, last) restores selection and applies scroll', () => {
      const root = document.createElement('div')
      document.body.appendChild(root)
      const surface = new MarkdownSurface(/** @type {any} */ ({ setRawContent() {}, reload() {}, onSurfaceEvent() {} }))
      surface.mount(root, 'first line\nsecond line\nthird line\nfourth line')
      const ta = /** @type {HTMLTextAreaElement} */ (root.querySelector('textarea.markdown-editor'))
      const focusSpy = vi.spyOn(ta, 'focus')

      surface.activated({ scroll: 40, fresh: false, last: { selection: { caret: 15, range: { from: 15, to: 15 } } } })
      expect(ta.selectionStart).toBe(15)
      expect(ta.selectionEnd).toBe(15)
      expect(focusSpy).toHaveBeenCalled()

      surface.unmount()
      root.remove()
    })

    it('MarkdownSurface with scroll > 0 applies scroll and focuses with preventScroll', () => {
      const root = document.createElement('div')
      document.body.appendChild(root)
      const surface = new MarkdownSurface(/** @type {any} */ ({ setRawContent() {}, reload() {}, onSurfaceEvent() {} }))
      surface.mount(root, 'first line\nsecond line\nthird line\nfourth line')
      const ta = /** @type {HTMLTextAreaElement} */ (root.querySelector('textarea.markdown-editor'))
      const focusSpy = vi.spyOn(ta, 'focus')

      surface.activated({ scroll: 45, fresh: true, last: null })
      expect(focusSpy).toHaveBeenCalledWith({ preventScroll: true })

      surface.unmount()
      root.remove()
    })

    it('ChatLens.activated calls focusComposer callback provided in options', () => {
      const focusComposerSpy = vi.fn()
      const chat = new ChatLens('chat-x', {
        provider: /** @type {any} */ ({
          getOrder: () => [], subscribe: () => {}, unsubscribe: () => {}, getUuid: () => 'chat-x',
          getExchanges: () => [], requestRetry: () => {}, requestRetryHeld: () => {}, nameNow: () => {}, rename: () => {},
        }),
        focusComposer: focusComposerSpy,
      })
      chat.activated({ scroll: 0, fresh: true, last: null })
      expect(focusComposerSpy).toHaveBeenCalledTimes(1)
    })
  })

  it.each([
    ['markdown-mode from the load answer', { meta: { mode: 'markdown' } }, null, 'markdown-mode'],
    ['presenting from the load answer', { presenting: true }, null, 'presenting'],
    ["presenting from the tab's own record over a stale persisted flag", { presenting: false }, true, 'presenting'],
  ])('initEditor mirrors %s onto body', async (_name, answer, recorded, cls) => {
    const { w, tab, el } = loadRig(answer)
    if (recorded !== null) tab.recordPresenting(recorded)
    w.initEditor(el, 'doc-a')
    await settle()
    expect(document.body.classList.contains(cls)).toBe(true)
    if (cls === 'presenting') expect(tab.presenting).toBe(true)
  })

  it('an open find bar searches a container once its load answer says it can be, and is handed the text it was opened for or found at, once', async () => {
    const { w, tab, ed, el } = loadRig({})
    /** @type {Record<string, boolean>} */ let abilities = {}
    Object.defineProperty(ed.provider, 'getAbilities', { value: () => abilities })
    vi.mocked(tab.mount.load).mockImplementation(async () => {
      abilities = { find: true }
      return /** @type {any} */ ({ body: '', meta: { mode: 'wysiwyg' }, scroll: 0, version: 0, presenting: false })
    })
    const sent = vi.spyOn(tab.mount, 'setFeature').mockImplementation(() => {})
    w.bootChrome()
    const bar = /** @type {import('../src/static/shell/find-dialog.js').FindDialog} */ (w.findDialog)
    bar.open()
    const term = /** @type {HTMLInputElement} */ (document.querySelector('.editor-find__input'))
    term.value = 'transaction'
    const other = w.openTab('doc-b', 'note')
    sent.mockClear()
    w.initEditor(el, 'doc-a')
    expect(sent.mock.calls.filter((c) => c[1])).toEqual([])
    await settle()
    expect(sent.mock.calls.filter((c) => c[1])).toEqual([['find', true, { term: 'transaction', caseSensitive: false }]])

    const presented = vi.spyOn(bar, 'containerPresented')
    vi.spyOn(w, 'open').mockResolvedValue(undefined)
    // A reload of the container in front, between the click and the open it causes, is not that open.
    const otherMount = hostMount('doc-b', 'note')
    vi.spyOn(otherMount, 'load').mockResolvedValue(/** @type {any} */ ({ body: '', meta: { mode: 'wysiwyg' }, scroll: 0, version: 0, presenting: false }))
    other.attachMount(otherMount)
    other.attachEditor(new FakeSurfaceNoteEditor('doc-b', { provider: fakeProvider({ getAbilities: () => ({ find: true }) }) }))
    await w.openSought('doc-b', 'ledger')
    w.initEditor(el, 'doc-a')
    await settle()
    w.initEditor(el, 'doc-b')
    await settle()
    w.initEditor(el, 'doc-b')
    await settle()
    expect(presented.mock.calls).toEqual([[''], ['ledger'], ['']])

    // Opened at the place it was found, the text is handed over the same way, and an
    // address that opens nothing falls back to the container.
    const opened = vi.mocked(w.open)
    opened.mockClear()
    const addressed = vi.spyOn(w, 'openAddress').mockResolvedValue(false)
    await w.openSoughtAt('doc-b', 'sieve://doc-b/p2', 'ledger')
    w.initEditor(el, 'doc-b')
    await settle()
    expect([addressed.mock.calls, opened.mock.calls, presented.mock.calls.slice(3)]).toEqual([[['sieve://doc-b/p2', 'ledger']], [['doc-b']], [['ledger']]])
    bar.close()
    document.querySelector('.editor-find-bar')?.remove()
  })

  it('togglePresentation toggles the active editor, records it on the wire and mirrors it', async () => {
    const { w, ed, el, services } = loadRig({})
    w.initEditor(el, 'doc-a')
    await settle()
    const sent = services.editor.SetPresenting
    expect(await w.togglePresentation()).toBe(true)
    expect(ed.presenting).toBe(true)
    expect(document.body.classList.contains('presenting')).toBe(true)
    expect(await w.togglePresentation()).toBe(false)
    expect(document.body.classList.contains('presenting')).toBe(false)
    expect(sent.mock.calls).toEqual([['doc-a', true], ['doc-a', false]])
  })

  it.each([
    ['a document with no slide markers', (ed) => { ed.surface.slideMarkers = false }],
    ['a lens that cannot edit blocks (a prompt)', (ed) => { Object.defineProperty(ed, 'canEditBlocks', { get: () => false }) }],
  ])('togglePresentation on %s returns false and sends nothing', async (_name, cripple) => {
    const { w, ed, el, services } = loadRig({})
    w.initEditor(el, 'doc-a')
    await settle()
    cripple(ed)
    const sent = services.editor.SetPresenting
    expect(await w.togglePresentation()).toBe(false)
    expect(sent).not.toHaveBeenCalled()
    expect(document.body.classList.contains('presenting')).toBe(false)
  })

  it('a tab switch re-mirrors presenting from the new active editor', async () => {
    const { w, el } = loadRig({ presenting: true })
    w.initEditor(el, 'doc-a')
    await settle()
    expect(document.body.classList.contains('presenting')).toBe(true)
    global.fetch = vi.fn(() => new Promise(() => {}))
    w.initEditor(el, 'prompt:b', undefined, 'prompt')
    expect(document.body.classList.contains('presenting')).toBe(false)
  })

  it.each([
    ['a prompt, which has no model to hear its changes in, reloads', 'prompt', 'reload-prompt', 1],
    ['a prompt not the one changed does not', 'prompt', 'another', 0],
    ['a container whose kind has no lens of its own, which hears them in its model, does not', 'code', 'reload-code', 0],
  ])('reloadShown: %s', (_name, kind, changed, reloads) => {
    const w = newWorkspace()
    w.bootEditorLifecycle()
    global.fetch = vi.fn(() => new Promise(() => {}))
    const el = document.createElement('div')
    w.initEditor(el, 'reload-' + kind, undefined, kind)
    const init = vi.spyOn(w, 'initEditor')
    w.reloadShown(changed)
    expect(init).toHaveBeenCalledTimes(reloads)
    if (reloads) expect(init).toHaveBeenCalledWith(el, 'reload-' + kind, expect.anything(), kind)
    init.mockRestore()
    w.initEditor(null, '')
    vi.unstubAllGlobals()
  })

  it('activeEditor mirrors activeTab.editor and is null-safe', () => {
    const w = newWorkspace()
    expect(w.activeEditor).toBeNull() // no active tab
    const tab = w.openTab('doc-a')
    expect(w.activeEditor).toBeNull() // tab open, no editor attached yet
    const ed = new SieveEditor('doc-a', { provider: fakeProvider() })
    tab.attachEditor(ed)
    expect(w.activeEditor).toBe(ed)
  })

  it.each([
    ['a container the editor holds: its edits handed over, then one Flush, resolving once Go has written it', 'note', ['edits', 'flush doc-a'], [['doc-a']]],
    ['a prompt, by its editor\'s own save, resolving once it has saved', 'prompt', ['save'], []],
  ])('flushSave resolves quietly with no active editor, else saves %s', async (_name, kind, order, flushed) => {
    const services = fakeServices()
    const w = newWorkspace(services)
    await expect(w.flushSave()).resolves.toBeUndefined()
    const tab = w.openTab('doc-a', kind)
    const ed = new SieveEditor('doc-a', { provider: fakeProvider() })
    /** @type {string[]} */ const did = []
    ed.flushSave = vi.fn(() => { did.push('save'); return Promise.resolve() })
    ed.flushEdits = vi.fn(() => { did.push('edits') })
    services.editor.Flush.mockImplementation((/** @type {string} */ uuid) => { did.push('flush ' + uuid); return Promise.resolve() })
    tab.attachEditor(ed)
    await expect(w.flushSave()).resolves.toBeUndefined()
    expect(did).toEqual(order)
    expect(services.editor.Flush.mock.calls).toEqual(flushed)
  })

  it('onEditorModeEvent: mode-changed toggles body class + reloads tabs', () => {
    const w = newWorkspace()
    const tab = w.openTab('doc-a')
    const ed = new SieveEditor('doc-a', { provider: fakeProvider() })
    tab.attachEditor(ed)
    Object.defineProperty(ed, 'mode', { get: () => 'markdown', configurable: true })
    const loadSpy = vi.spyOn(w, 'loadTabs').mockReturnValue(Promise.resolve())
    w.onEditorModeEvent({ type: 'mode-changed' })
    expect(document.body.classList.contains('markdown-mode')).toBe(true)
    expect(loadSpy).toHaveBeenCalledOnce()
  })

  it('onEditorModeEvent: mode-change-failed alerts the stay-on-failure message', () => {
    const w = newWorkspace()
    const alertSpy = vi.spyOn(window, 'alert').mockImplementation(() => {})
    vi.spyOn(console, 'error').mockImplementation(() => {})
    w.onEditorModeEvent({ type: 'mode-change-failed', mode: 'wysiwyg', error: new Error('x') })
    expect(alertSpy).toHaveBeenCalledWith('Mode switch failed — staying in wysiwyg mode.')
  })

  it('initEditor: a superseded in-flight load is dropped (staleness guard)', async () => {
    const services = fakeServices()
    const w = newWorkspace(services)
    // A prompt is read as its text BOTH for the host's load and for the lens's
    // projection, so a prompt is asked more than once and each ask gets its own
    // settler.
    /** @type {Record<string, Array<(body: string) => void>>} */
    const pending = {}
    services.prompts.Addendum.mockImplementation((id) => new Promise((res) => {
      ;(pending[id] = pending[id] || []).push(res)
    }))
    /** Settles every ask made for a uuid, and any the settling provokes. */
    const answer = async (uuid, body) => {
      for (let round = 0; round < 4; round++) {
        await new Promise((r) => setTimeout(r, 0))
        for (const settle of (pending[uuid] || []).splice(0)) settle(body)
      }
      await new Promise((r) => setTimeout(r, 0))
    }
    const mount = document.createElement('div')

    w.initEditor(mount, 'prompt:a', 'markdown', 'prompt') // load A pending, currentUuid='prompt:a'
    w.initEditor(mount, 'prompt:b', 'markdown', 'prompt') // supersedes A, currentUuid='prompt:b'
    const edB = w.activeEditor
    const present = vi.spyOn(edB, 'presentSurface').mockImplementation(() => {})

    await answer('prompt:a', 'A') // resolve the STALE load
    expect(present).not.toHaveBeenCalled() // guard dropped it; edB untouched

    await answer('prompt:b', 'B') // resolve the CURRENT load
    expect(present).toHaveBeenCalledOnce() // current load presented into edB
    // The seed is the container's own projection, never the load answer's body.
    expect(present.mock.calls[0]).toEqual(['markdown', mount, 'B'])
  })

  it('initEditor: onEditorModeEvent attaches ONCE per editor instance (no re-subscribe on same-uuid re-init)', () => {
    const w = newWorkspace()
    global.fetch = vi.fn(() => new Promise(() => {})) // load never resolves; only the sync subscribe path matters
    const onEventSpy = vi.spyOn(PromptEditor.prototype, 'onEvent')
    const mount = document.createElement('div')

    w.initEditor(mount, 'prompt:a', 'markdown', 'prompt')
    const afterFirst = onEventSpy.mock.calls.length // Tab.attachEditor + #syncShell subscribed
    expect(afterFirst).toBeGreaterThan(0)
    w.initEditor(mount, 'prompt:a', 'markdown', 'prompt') // same uuid: editor + subscription KEPT
    expect(onEventSpy.mock.calls.length).toBe(afterFirst) // no new subscription — mode-changed won't double-fire
  })
})

// Deletion is an accomplished server-side fact the app tells as an event.
// The workspace RECONCILES against it: whatever it still holds for that uuid —
// the editor (whose destroy closes its container) and the tab bookkeeping
// — goes away. Nothing here performs a deletion, so the handler must be
// idempotent and must tolerate a tab the response's OOB editor swap already
// tore down.
describe('SieveWorkspace tab strip refresh (shell/workspace.js startTabbar)', () => {
  // The strip shows which tabs are open and what each container is, so it refetches on the
  // session topic and on a container-updated of a container one of its tabs shows; nothing
  // else a container's write announces reaches it.
  it('refetches on the session and on container-updated of a container a tab shows, and on nothing else', () => {
    const w = newWorkspace()
    w.openTab('doc-a')
    const load = vi.spyOn(w, 'loadTabs').mockReturnValue(Promise.resolve())
    w.startTabbar()
    load.mockClear()
    const fire = (name, detail) => document.dispatchEvent(new CustomEvent(name, { detail }))

    fire('sieve:container-updated', { uuid: 'doc-a', kind: 'buffer', name: 'Plans', change: 'meta', edited: false })
    expect(load).toHaveBeenCalledTimes(1)
    fire('sieve:container-updated', { uuid: 'doc-a', kind: 'note', name: 'Plans', change: 'location', edited: false })
    expect(load).toHaveBeenCalledTimes(2)
    load.mockClear()
    fire('sieve:container-updated', { uuid: 'doc-elsewhere', kind: 'note', name: 'x', change: 'meta', edited: false })
    fire('sieve:container-updated', {})
    // An edit and a save change nothing the strip draws: the edited mark is set in place.
    fire('sieve:container-updated', { uuid: 'doc-a', kind: 'buffer', name: 'Plans', change: 'content', edited: true })
    fire('sieve:container-updated', { uuid: 'doc-a', kind: 'buffer', name: 'Plans', change: 'state', edited: false })
    fire('sieve:invalidate-notes')
    expect(load).toHaveBeenCalledTimes(0)
    // A session write refreshes the strip only when it names the tabs.
    fire('sieve:session-updated', { parts: ['view', 'panels', 'layout'] })
    fire('sieve:session-updated', { parts: [] })
    fire('sieve:session-updated', {})
    expect(load).toHaveBeenCalledTimes(0)
    fire('sieve:session-updated', { parts: ['tabs'] })
    expect(load).toHaveBeenCalledTimes(1)
    fire('sieve:session-updated', { parts: ['view', 'tabs'] })
    expect(load).toHaveBeenCalledTimes(2)
  })
})

describe('SieveWorkspace edited marks on the tab strip (shell/workspace.js bootEditorLifecycle)', () => {
  /** The strip as the server draws it: no tab marked. */
  const STRIP = '<div id="tabs-area">' + ['doc-a', 'doc-b'].map((uuid) =>
    `<div data-tab-id="${uuid}"><span data-tab-label>x</span><span data-tab-edited hidden></span></div>`).join('') + '</div>'
  const drawStrip = () => {
    document.body.innerHTML = STRIP
    document.dispatchEvent(new CustomEvent('htmx:afterSettle', { detail: { target: document.body } }))
  }
  const marked = () => [...document.querySelectorAll('#tabs-area [data-tab-id]')]
    .filter((el) => !el.querySelector('[data-tab-edited]').hidden).map((el) => el.dataset.tabId)
  const tell = (uuid, edited, change) => document.dispatchEvent(new CustomEvent('sieve:container-updated', {
    detail: { uuid, kind: 'note', name: 'x', change, edited },
  }))

  it('marks a tab from what the wire last said of its container, and again each time the strip is drawn', () => {
    const w = newWorkspace()
    w.bootEditorLifecycle()
    w.openTab('doc-a')
    w.openTab('doc-b')
    drawStrip()
    expect(marked()).toEqual([])

    tell('doc-b', true, 'content')
    expect(marked()).toEqual(['doc-b'])
    drawStrip()
    expect(marked()).toEqual(['doc-b'])

    tell('doc-b', false, 'state')
    expect(marked()).toEqual([])
  })

  it('marks the active tab while its lens holds an edit the wire has not heard of', () => {
    const w = newWorkspace()
    w.bootEditorLifecycle()
    const tab = w.openTab('doc-a')
    const editor = new FakeSurfaceNoteEditor('doc-a', { provider: fakeProvider() })
    tab.attachEditor(editor)
    drawStrip()

    editor.onSurfaceEvent({ type: 'doc-changed' })
    expect(marked()).toEqual(['doc-a'])
    // Handed over and heard of: the mark is now the wire's to say.
    editor.onSurfaceEvent({ type: 'edits-handed' })
    tell('doc-a', true, 'content')
    expect(marked()).toEqual(['doc-a'])
    tell('doc-a', false, 'state')
    expect(marked()).toEqual([])
  })
})

describe('SieveWorkspace — what a job changed and what inspection found reach the model of the container they name', () => {
  /** A workspace with `doc-a` mounted and loaded holding p1, and a listener on its provider. */
  async function mounted() {
    const services = fakeServices()
    const w = newWorkspace(services)
    w.bootEditorLifecycle()
    const tab = w.activateDocument('doc-a', {})
    services.editor.Load.mockResolvedValueOnce(content('doc-a', { blocks: [{ id: 'p1', kind: 'prose', attrs: { content: 'teh cat' } }] }))
    await w.documentService.load('doc-a')
    /** @type {any[]} */ const cues = []
    /** @type {any[]} */ const marks = []
    tab.mount.provider.subscribe({ onChanged: (c) => cues.push(c), onMarksChanged: (f, id, m) => marks.push([f, id, m.map((x) => x.quote)]) })
    cues.length = 0
    return { services, w, provider: tab.mount.provider, cues, marks }
  }

  const MARK = { locator: 'content', quote: 'teh', occurrence: 0, grain: 'word', start: 0, end: 3, class: 'prose', suggestions: ['the'] }

  it.each([
    ['a block of the mounted container is updated in its model',
      { uuid: 'doc-a', block: { id: 'p1', kind: 'prose', attrs: { content: 'the cat' } } }, 'the cat', 1],
    ['a block the mounted container does not hold is dropped',
      { uuid: 'doc-a', block: { id: 'ghost', kind: 'prose', attrs: { content: 'x' } } }, 'teh cat', 0],
    ['a block of a container nothing mounts is dropped',
      { uuid: 'doc-z', block: { id: 'p1', kind: 'prose', attrs: { content: 'x' } } }, 'teh cat', 0],
  ])('editor:block-changed — %s', async (_name, changed, content, heard) => {
    const { services, provider, cues } = await mounted()
    services.events.emit('editor:block-changed', changed)
    expect(provider.getBlock('p1').attrs.content).toBe(content)
    expect(provider.getBlock('ghost')).toBeNull()
    expect(cues).toHaveLength(heard)
  })

  it.each([
    ['the mounted container\'s marks reach its model', 'doc-a', [['spell-check', 'p1', ['teh']]]],
    ['marks of a container nothing mounts are dropped', 'doc-z', []],
  ])('editor:marks — %s', async (_name, uuid, want) => {
    const { services, marks } = await mounted()
    services.events.emit('editor:marks', { uuid, feature: 'spell-check', complete: false, blocks: [{ blockId: 'p1', marks: [MARK] }] })
    expect(marks).toEqual(want)
  })

  it('a container closed hears no more', async () => {
    const { services, w, provider, cues } = await mounted()
    w.activateDocument('', {})
    services.events.emit('editor:block-changed', { uuid: 'doc-a', block: { id: 'p1', kind: 'prose', attrs: { content: 'late' } } })
    expect(cues).toEqual([])
    expect(provider.getBlock('p1').attrs.content).toBe('teh cat')
  })
})

describe('SieveWorkspace — a whole container changed from outside the page', () => {
  /** A workspace with `doc-a` mounted, loaded holding p1 with `traits`, and Go's next answer holding p2. */
  async function mounted(traits) {
    const services = fakeServices()
    const w = newWorkspace(services)
    w.bootEditorLifecycle()
    const tab = w.activateDocument('doc-a', {})
    services.editor.Load.mockResolvedValueOnce(content('doc-a', { blocks: [{ id: 'p1', kind: 'prose', attrs: { content: 'one' } }], traits }))
    await tab.mount.load()
    const next = content('doc-a', { blocks: [{ id: 'p2', kind: 'prose', attrs: { content: 'two' } }], traits })
    services.editor.Load.mockResolvedValue(next)
    services.editor.Restore.mockResolvedValue(next)
    services.editor.Load.mockClear()
    return { services, w, tab }
  }
  const tell = (uuid, change) => document.dispatchEvent(new CustomEvent('sieve:container-updated', {
    detail: { uuid, kind: 'digital-note', name: 'x', change, edited: false },
  }))

  it.each([
    ['its content changed', true, 'doc-a', 'content', 1],
    ['it was saved', true, 'doc-a', 'state', 0],
    ['its .meta alone changed', true, 'doc-a', 'meta', 0],
    ['another container changed', true, 'doc-b', 'content', 0],
    ['its content changed, and its traits do not say to', false, 'doc-a', 'content', 0],
  ])('a mount is loaded again, into its model as a load, by its traits alone: %s', async (_name, reloads, uuid, change, loads) => {
    const { services, tab } = await mounted({ reloadOnContentChange: reloads })
    tell(uuid, change)
    await settle()
    expect(services.editor.Load).toHaveBeenCalledTimes(loads)
    expect(tab.mount.provider.getOrder()).toEqual(loads ? ['p2'] : ['p1'])
  })

  it('a restore is Go\'s restored content loaded into the model, and the lens showing it loads again', async () => {
    const { services, w, tab } = await mounted({})
    const reload = vi.spyOn(tab.editor, 'reload').mockResolvedValue(undefined)
    await w.restore('doc-a', 3)
    expect(services.editor.Restore).toHaveBeenCalledWith('doc-a', 3)
    expect(tab.mount.provider.getOrder()).toEqual(['p2'])
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('a restore Go refuses rejects, leaving the model and the lens as they were', async () => {
    const { services, w, tab } = await mounted({})
    const reload = vi.spyOn(tab.editor, 'reload').mockResolvedValue(undefined)
    services.editor.Restore.mockRejectedValueOnce(new Error('no such version'))
    await expect(w.restore('doc-a', 99)).rejects.toThrow('no such version')
    expect(tab.mount.provider.getOrder()).toEqual(['p1'])
    expect(reload).not.toHaveBeenCalled()
  })
})

describe('SieveWorkspace container-deleted reconciliation (shell/workspace.js bootEditorLifecycle)', () => {
  /**
   * A tab holding what the shell holds: a real MOUNT over the container's model,
   * and a lens constructed against its provider. Closing the mount is a host
   * act, and the lens has no say in it, so this is what the reconciliation has
   * to reach.
   */
  const withEditor = (w, uuid) => {
    const tab = w.openTab(uuid)
    const mount = hostMount(uuid)
    const close = vi.spyOn(mount, 'close')
    tab.attachMount(mount)
    const editor = new FakeSurfaceNoteEditor(uuid, { provider: mount.provider })
    const destroy = vi.spyOn(editor, 'destroy')
    tab.attachEditor(editor)
    return { tab, editor, destroy, close }
  }

  it('drops the named document: its lens is destroyed, its mount closed, its tab gone', () => {
    const w = newWorkspace()
    w.bootEditorLifecycle()
    const { destroy, close } = withEditor(w, 'doc-a')

    document.dispatchEvent(new CustomEvent('sieve:container-deleted', { detail: { uuid: 'doc-a' } }))
    expect(destroy).toHaveBeenCalledOnce()
    expect(close).toHaveBeenCalled()
    expect(w.getTab('doc-a')).toBeNull()
  })

  it('leaves every other document alone', () => {
    const w = newWorkspace()
    w.bootEditorLifecycle()
    const survivor = withEditor(w, 'doc-keep')
    withEditor(w, 'doc-gone')

    document.dispatchEvent(new CustomEvent('sieve:container-deleted', { detail: { uuid: 'doc-gone' } }))
    expect(survivor.destroy).not.toHaveBeenCalled()
    expect(survivor.close).not.toHaveBeenCalled()
    expect(w.getTab('doc-keep')).not.toBeNull()
  })

  it('is idempotent: an unknown uuid, a repeat, and a uuid-less event are all no-ops', () => {
    const w = newWorkspace()
    w.bootEditorLifecycle()
    const closeTab = vi.spyOn(w, 'closeTab')
    const { destroy } = withEditor(w, 'doc-a')

    const deleted = (uuid) =>
      document.dispatchEvent(new CustomEvent('sieve:container-deleted', { detail: { uuid } }))
    deleted('doc-a')
    deleted('doc-a')          // the news arrives twice — the second finds nothing
    expect(destroy).toHaveBeenCalledOnce()

    closeTab.mockClear()
    deleted('never-opened')   // a uuid this window never held reaches no bookkeeping
    expect(closeTab).not.toHaveBeenCalled()

    document.dispatchEvent(new CustomEvent('sieve:container-deleted', { detail: {} }))
    document.dispatchEvent(new CustomEvent('sieve:container-deleted'))
    document.dispatchEvent(new CustomEvent('sieve:invalidate-folders'))
    expect(closeTab).not.toHaveBeenCalled()
  })

  // The ORDINARY loopback order, not an edge case: the delete handler emits the
  // frame before it renders, so the requesting window normally reconciles while
  // the deleted note's editor is still MOUNTED and active. Nothing may throw and
  // the surface must actually come down — the response's OOB swap mounts a fresh
  // one for the new active tab straight afterwards.
  it('tears down the ACTIVE note while its surface is still mounted', () => {
    const w = newWorkspace()
    w.bootEditorLifecycle()
    const { editor, close } = withEditor(w, 'doc-active')
    const surface = editor.presentSurface('wysiwyg', document.createElement('div'), null)
    expect(w.activeTab?.uuid).toBe('doc-active')
    expect(surface.mounted).toBe(true)

    expect(() => document.dispatchEvent(
      new CustomEvent('sieve:container-deleted', { detail: { uuid: 'doc-active' } }),
    )).not.toThrow()

    expect(surface.unmountCount).toBe(1)
    expect(surface.mounted).toBe(false)
    expect(close).toHaveBeenCalled()
    expect(w.getTab('doc-active')).toBeNull()
    expect(w.activeTab).toBeNull()
  })

  it('tolerates the ACTIVE note whose editor the OOB swap already destroyed', () => {
    const w = newWorkspace()
    w.bootEditorLifecycle()
    const { tab, editor } = withEditor(w, 'doc-active')
    editor.destroy()
    tab.detachEditor()   // what activateDocument leaves behind after the swap

    expect(() => document.dispatchEvent(
      new CustomEvent('sieve:container-deleted', { detail: { uuid: 'doc-active' } }),
    )).not.toThrow()
    expect(w.getTab('doc-active')).toBeNull()
    expect(w.activeTab).toBeNull()
  })

  describe('a deletion that took the active tab', () => {
    let prevHtmx
    beforeEach(() => {
      prevHtmx = window.htmx
      window.htmx = /** @type {any} */ ({
        ajax: () => {
          document.body.innerHTML = '<div id="tabs-area"><div data-tab-id="doc-next" data-tab-active="true"></div></div>'
          return Promise.resolve()
        },
      })
    })
    afterEach(() => { window.htmx = prevHtmx; document.body.innerHTML = '' })

    it.each([
      ['nothing else has become active', false, ['doc-next']],
      ['another tab became active before the strip landed', true, []],
    ])('opens the tab the next strip marks active, once, when %s', async (_name, replaced, opened) => {
      const w = newWorkspace()
      w.bootEditorLifecycle()
      withEditor(w, 'doc-gone')
      const open = vi.spyOn(w, 'open').mockResolvedValue(undefined)
      document.dispatchEvent(new CustomEvent('sieve:container-deleted', { detail: { uuid: 'doc-gone' } }))
      if (replaced) w.openTab('doc-mounted')
      await w.loadTabs()
      await w.loadTabs()
      expect(open.mock.calls.map(([uuid]) => uuid)).toEqual(opened)
    })

    it('a background deletion reopens nothing', async () => {
      const w = newWorkspace()
      w.bootEditorLifecycle()
      withEditor(w, 'doc-bg')
      w.openTab('doc-active')
      const open = vi.spyOn(w, 'open').mockResolvedValue(undefined)
      document.dispatchEvent(new CustomEvent('sieve:container-deleted', { detail: { uuid: 'doc-bg' } }))
      w.closeTab('doc-active')
      await w.loadTabs()
      expect(open).not.toHaveBeenCalled()
    })
  })

  it('a background reconciliation leaves the active tab standing', () => {
    const w = newWorkspace()
    w.bootEditorLifecycle()
    w.openTab('doc-bg')
    w.openTab('doc-active')   // the later open is the active one

    document.dispatchEvent(new CustomEvent('sieve:container-deleted', { detail: { uuid: 'doc-bg' } }))
    expect(w.activeTab?.uuid).toBe('doc-active')

    document.dispatchEvent(new CustomEvent('sieve:container-deleted', { detail: { uuid: 'doc-active' } }))
    expect(w.activeTab).toBeNull()
  })
})

describe('the wall is the whole surface (issue #96)', () => {
  it('no editor type exposes a transport, a wire verb, or a document position', () => {
    const note = makeNote('n')
    const prompt = new PromptEditor('prompt:p', { provider: wholeContentProvider() })
    for (const ed of [note, prompt]) {
      const it = /** @type {any} */ (ed)
      // Transport, and the retired editor-owned wire verbs.
      for (const name of ['wsSend', 'wsSendAndAwait', '_wsSend', '_awaitReply', 'applyServerOp',
        'applyBlockOps', 'updateText', 'flush', 'enterMarkdown', 'enterWysiwyg', 'retryBlockJob',
        'copyAsMarkdown', 'softReload']) {
        expect(typeof it[name]).not.toBe('function')
      }
      // And no INDEX arithmetic: an anchor is a block id, and turning one into a
      // position is the host's, against its own follower model.
      for (const name of ['insertIndexForBlock', 'commitInsertIndex', 'peekInsertIndex', 'setInsertPos', 'takeInsertPos']) {
        expect(typeof it[name]).not.toBe('function')
      }
      // The surviving lens surface is uniform across the hierarchy.
      for (const name of ['flushSave', 'createBlock', 'setRawContent', 'reload', 'onChanged']) {
        expect(typeof it[name]).toBe('function')
      }
    }
    note.destroy(); prompt.destroy()
  })

  // The caret-reading verbs are a ProseMirror editor's; extract and askAi are a note's.
  const CARET_VERBS = ['captureImageInsert', 'captureInsertPos', 'insertAnchorForBlock', 'insertAnchorAt',
    'peekInsertAnchor', 'peekInsertAnchorForBlock', 'peekInsertAnchorAt', 'consumeInsertAnchor']
  const NOTE_VERBS = ['extract', 'askAi', 'questionsAsked']
  it.each([
    { lens: 'NoteEditor', make: () => makeNote('n'), proseMirror: true, note: true },
    { lens: 'ComposerEditor', make: () => new ComposerEditor('d', { provider: fakeProvider() }), proseMirror: true, note: false },
    { lens: 'PromptEditor', make: () => new PromptEditor('prompt:p', { provider: wholeContentProvider() }), proseMirror: false, note: false },
  ])('$lens: the hierarchy decides which caret and note verbs exist', ({ make, proseMirror, note }) => {
    const ed = /** @type {any} */ (make())
    expect(ed).toBeInstanceOf(AbstractEditor)
    expect(ed instanceof ProseMirrorEditor).toBe(proseMirror)
    for (const name of CARET_VERBS) expect(typeof ed[name], name).toBe(proseMirror ? 'function' : 'undefined')
    for (const name of NOTE_VERBS) expect(typeof ed[name], name).toBe(note ? 'function' : 'undefined')
    ed.destroy()
  })

  it('a lens holds exactly ONE business object, and that object is the provider', () => {
    const provider = fakeProvider()
    const ed = makeNote('n', { provider })
    expect(ed.provider).toBe(provider)
    expect(ed.canEditBlocks).toBe(true)
    ed.destroy()
  })

  it('capability is READ off the provider, never declared by the type', () => {
    // Hand a NoteEditor a whole-content-only container and its block verbs are
    // simply absent — which is why a prompt gets a different type rather than a flag.
    const ed = makeNote('n', { provider: wholeContentProvider() })
    expect(ed.canEditBlocks).toBe(false)
    expect(() => ed.createBlock('code', {})).not.toThrow()
    ed.destroy()
  })
})

// ── A container with no block tree: every block verb is absent, not stubbed ──────

describe('a WHOLE-CONTENT lens (the prompt pseudo-document)', () => {
  it('createBlock is a silent no-op — there is no block tree to add to', () => {
    const provider = wholeContentProvider()
    const ed = new PromptEditor('prompt:x', { provider })
    expect(() => ed.createBlock('code', {})).not.toThrow()
  })

  it('setRawContent is the whole-content FLUSH — keep this, do not re-parse it', () => {
    // Deliberately not setContents: that one means "the text is the document now",
    // and a half-typed break-glass buffer is exactly what must not be re-parsed.
    const provider = wholeContentProvider()
    const ed = new PromptEditor('prompt:x', { provider })
    ed.setRawContent('# hello')
    expect(provider.flushContents).toHaveBeenCalledWith('# hello')
    expect(provider.setContents).not.toHaveBeenCalled()
  })

  it('a bare lens (no container at all) drops every verb quietly', async () => {
    const ed = new PromptEditor('prompt:x', { provider: wholeContentProvider() })
    expect(() => ed.setRawContent('# x')).not.toThrow()
    expect(() => ed.createBlock('code', {})).not.toThrow()
    await expect(ed.flushSave()).resolves.toBeUndefined()
  })
})

describe('saveAndSettle — the wait for the save to LAND', () => {
  /** Live `sieve:container-updated` listeners, so a wait that leaks one is visible. */
  let live
  beforeEach(() => {
    live = new Set()
    const add = document.addEventListener.bind(document)
    const remove = document.removeEventListener.bind(document)
    vi.spyOn(document, 'addEventListener').mockImplementation((t, f, o) => {
      if (t === 'sieve:container-updated') live.add(f)
      return add(t, f, o)
    })
    vi.spyOn(document, 'removeEventListener').mockImplementation((t, f, o) => {
      if (t === 'sieve:container-updated') live.delete(f)
      return remove(t, f, o)
    })
  })
  afterEach(() => { vi.restoreAllMocks(); vi.useRealTimers() })

  /** The wire says container uuid is stored at version, and why it says so. */
  const fire = (uuid, version, change = 'state', edited = false) =>
    document.dispatchEvent(new CustomEvent('sieve:container-updated', {
      detail: { uuid, kind: 'note', name: '', meta: { version: String(version) }, change, edited },
    }))

  it('settles on a NEWER version of its own uuid — not another uuid, not a version it already knew', async () => {
    const ed = makeNote('settle-newer')
    ed.seedVersion(4)
    const waiting = live.size

    let settled = false
    const landed = ed.saveAndSettle(60000).then(() => { settled = true })
    expect(live.size).toBe(waiting + 1)

    fire('someone-else', 99)                 // another document's save is not this one's
    fire('settle-newer', 4, 'content', true) // its own edit reaching the server is no save
    fire('settle-newer', 4, 'meta', true)    // nor a rename while a save is still owed
    fire('settle-newer', 3, 'state', true)   // nor a write the document changed under
    fire('settle-newer', 4, 'meta', false)   // nor word that nothing is owed: a save now being written reads so
    await Promise.resolve()
    expect(settled).toBe(false)

    fire('settle-newer', 5)
    await landed
    expect(live.size).toBe(waiting) // and the wait took its listener with it
  })

  it('settles at graceMs when no fact arrives, and leaves no listener behind', async () => {
    vi.useFakeTimers()
    const ed = makeNote('settle-grace')
    ed.seedVersion(1)
    const waiting = live.size

    const landed = ed.saveAndSettle(3000)
    expect(live.size).toBe(waiting + 1)
    await vi.advanceTimersByTimeAsync(3000)
    await landed
    expect(live.size).toBe(waiting)
  })

  it('registers its listener BEFORE it asks, so a save that lands in the same tick settles it', async () => {
    vi.useFakeTimers()
    const ed = makeNote('settle-loopback')
    ed.seedVersion(1)
    // A loopback save fast enough to announce itself inside flushSave's own tick.
    ed.flushSave = () => { fire('settle-loopback', 2); return Promise.resolve() }

    // No timer is advanced, so only the listener can have settled this: had it
    // been registered after the ask, the fact would have been gone by then.
    await ed.saveAndSettle(60000)
  })
})

// ── P2.C: EditorMode + editor-bound commands + workspace chrome delegation ─────

describe('EditorMode (P2.C)', () => {
  it('is frozen and enumerates exactly the two modes', () => {
    expect(Object.isFrozen(EditorMode)).toBe(true)
    expect(EditorMode).toEqual({ WYSIWYG: 'wysiwyg', MARKDOWN: 'markdown' })
  })
})

describe('AbstractEditor.toggleMode (P2.C — binary-flip sugar over setMode)', () => {
  // Like flipRig, plus an unfiltered event collector so specs can assert the
  // producer emissions (mode-changed / mode-change-failed) exactly.
  function modeRig(startMode = 'markdown') {
    const rig = noteRig('n')
    const root = document.createElement('div')
    rig.ed.presentSurface(startMode, root, startMode === 'markdown' ? 'seed' : null)
    const events = []
    // presentSurface (the flip mount) also emits `stats` and `toolbar-changed`;
    // these tests pin the mode-changed/failed emissions only.
    rig.ed.onEvent((ev) => { if (ev.type !== 'stats' && ev.type !== 'toolbar-changed') events.push(ev) })
    return Object.assign(rig, { root, events })
  }

  it("derives the target from the current mode and returns setMode's promise", async () => {
    const rig = modeRig('markdown')
    await expect(rig.ed.toggleMode()).resolves.toBe(true)
    expect(rig.provider.setContents).toHaveBeenCalledTimes(1)
    expect(rig.ed.mode).toBe(EditorMode.WYSIWYG)
  })

  it('emits mode-changed with the NEW mode exactly once on a successful flip', async () => {
    const rig = modeRig('markdown')
    await rig.ed.toggleMode()
    expect(rig.events).toEqual([{ type: 'mode-changed', mode: 'wysiwyg' }])
  })

  it('a direct setMode caller also produces the mode-changed emission (producer lives in the flip path)', async () => {
    const rig = modeRig('markdown')
    await rig.ed.setMode('wysiwyg')
    expect(rig.events).toEqual([{ type: 'mode-changed', mode: 'wysiwyg' }])
  })

  it('on failure: rejects and emits mode-change-failed once with the UNCHANGED mode', async () => {
    const rig = modeRig('markdown')
    rig.provider.setContents.mockRejectedValue(new Error('ws timeout: enter-wysiwyg'))
    await expect(rig.ed.toggleMode()).rejects.toThrow('ws timeout')
    expect(rig.events).toEqual([
      { type: 'mode-change-failed', mode: 'markdown', error: expect.any(Error) },
    ])
    expect(rig.ed.mode).toBe(EditorMode.MARKDOWN) // stay-on-failure
  })

  it('a no-op toggle (no surface mounted) resolves false and emits nothing', async () => {
    const rig = noteRig('n')
    const events = []
    rig.ed.onEvent((ev) => events.push(ev))
    await expect(rig.ed.toggleMode()).resolves.toBe(false)
    expect(events).toEqual([])
  })

  it('a whole-content container: toggleMode resolves false and emits nothing', async () => {
    const ed = new (withFakeSurfaces(PromptEditor))('prompt:p', { provider: wholeContentProvider() })
    ed.presentSurface('markdown', document.createElement('div'), 'x')
    const events = []
    ed.onEvent((ev) => events.push(ev))
    await expect(ed.toggleMode()).resolves.toBe(false)
    expect(events).toEqual([])
    ed.destroy()
  })

  it('reentrant toggleMode coalesces onto the in-flight flip and emits mode-changed ONCE', async () => {
    const rig = modeRig('markdown')
    let release
    rig.provider.setContents.mockReturnValue(new Promise((r) => { release = r }))
    const first = rig.ed.toggleMode()
    expect(rig.ed.toggleMode()).toBe(first)
    expect(rig.provider.setContents).toHaveBeenCalledTimes(1)
    release()
    await first
    expect(rig.events).toEqual([{ type: 'mode-changed', mode: 'wysiwyg' }])
  })
})

describe('AbstractEditor.toggleAiBlocks (P2.C)', () => {
  function rigWithRoot() {
    const ed = new FakeSurfaceEditor('u', { provider: fakeProvider() })
    const root = document.createElement('div')
    ed.presentSurface('markdown', root, 'x')
    return { ed, root }
  }

  it('starts showing AI blocks — no class before any toggle', () => {
    const { root } = rigWithRoot()
    expect(root.classList.contains('hide-ai-blocks')).toBe(false)
  })

  it('first toggle hides: adds hide-ai-blocks to the editor root and returns false', () => {
    const { ed, root } = rigWithRoot()
    expect(ed.toggleAiBlocks()).toBe(false)
    expect(root.classList.contains('hide-ai-blocks')).toBe(true)
  })

  it('second toggle shows again: class removed, returns true', () => {
    const { ed, root } = rigWithRoot()
    ed.toggleAiBlocks()
    expect(ed.toggleAiBlocks()).toBe(true)
    expect(root.classList.contains('hide-ai-blocks')).toBe(false)
  })

  it('without a mounted root it flips state without throwing', () => {
    const ed = new AbstractEditor('u', { provider: fakeProvider() })
    expect(() => ed.toggleAiBlocks()).not.toThrow()
  })

  it('state is per-editor: toggling one editor does not touch another root', () => {
    const a = rigWithRoot()
    const b = rigWithRoot()
    a.ed.toggleAiBlocks()
    expect(a.root.classList.contains('hide-ai-blocks')).toBe(true)
    expect(b.root.classList.contains('hide-ai-blocks')).toBe(false)
  })

  it('presentSurface clears a stale hide-ai-blocks class a previous editor left on the mount root (P2.C.2)', () => {
    const root = document.createElement('div')
    root.classList.add('hide-ai-blocks') // stale — THIS editor never toggled
    const ed = new FakeSurfaceEditor('u', { provider: fakeProvider() })
    ed.presentSurface('markdown', root, 'x')
    expect(root.classList.contains('hide-ai-blocks')).toBe(false)
  })

  it('presentSurface KEEPS hide-ai-blocks for an editor that toggled hidden (remount is state-driven, not a blind clear)', () => {
    const root = document.createElement('div')
    const ed = new FakeSurfaceEditor('u', { provider: fakeProvider() })
    ed.presentSurface('markdown', root, 'x')
    ed.toggleAiBlocks() // hide
    expect(root.classList.contains('hide-ai-blocks')).toBe(true)
    ed.presentSurface('markdown', root, 'x') // remount (flip-path parity)
    expect(root.classList.contains('hide-ai-blocks')).toBe(true)
  })
})

describe('AbstractEditor.togglePresentation (#178)', () => {
  function rigWithRoot(mode) {
    const ed = new FakeSurfaceEditor('u', { provider: fakeProvider() })
    const root = document.createElement('div')
    ed.presentSurface(mode, root, mode === 'markdown' ? 'x' : null)
    return { ed, root }
  }

  it('turns presenting on and off, mirrored on the root and told to the surface', async () => {
    const { ed, root } = rigWithRoot('wysiwyg')
    expect(await ed.togglePresentation()).toBe(true)
    expect(root.classList.contains('presenting')).toBe(true)
    expect(ed.surface.presenting).toBe(true)
    expect(await ed.togglePresentation()).toBe(false)
    expect(root.classList.contains('presenting')).toBe(false)
    expect(ed.surface.presenting).toBe(false)
  })

  it('flips markdown to WYSIWYG before presenting', async () => {
    const { ed, root } = rigWithRoot('markdown')
    expect(await ed.togglePresentation()).toBe(true)
    expect(ed.mode).toBe('wysiwyg')
    expect(ed.surface.presenting).toBe(true)
    expect(root.classList.contains('presenting')).toBe(true)
  })

  it.each(['wysiwyg', 'markdown'])('does nothing in a %s document with no slide markers', async (mode) => {
    const { ed, root } = rigWithRoot(mode)
    ed.surface.slideMarkers = false
    expect(await ed.togglePresentation()).toBe(false)
    expect(ed.mode).toBe(mode)
    expect(ed.surface.presenting).toBeFalsy()
    expect(root.classList.contains('presenting')).toBe(false)
  })

  it('turning off still works once every marker is gone', async () => {
    const { ed, root } = rigWithRoot('wysiwyg')
    await ed.togglePresentation()
    ed.surface.slideMarkers = false
    expect(await ed.togglePresentation()).toBe(false)
    expect(root.classList.contains('presenting')).toBe(false)
  })

  it('exposes presenting, and emits exactly one presenting-changed per actual change', async () => {
    const { ed } = rigWithRoot('wysiwyg')
    const events = []
    ed.onEvent((e) => { if (e.type === 'presenting-changed') events.push(e.presenting) })
    expect(ed.presenting).toBe(false)
    expect(await ed.setPresenting(true)).toBe(true)
    expect(await ed.setPresenting(true)).toBe(true)
    expect(ed.presenting).toBe(true)
    expect(await ed.togglePresentation()).toBe(false)
    expect(await ed.setPresenting(false)).toBe(false)
    expect(events).toEqual([true, false])
  })

  it('setPresenting(true) obeys the no-slide-markers guard and emits nothing', async () => {
    const { ed } = rigWithRoot('wysiwyg')
    ed.surface.slideMarkers = false
    const events = []
    ed.onEvent((e) => { if (e.type === 'presenting-changed') events.push(e) })
    expect(await ed.setPresenting(true)).toBe(false)
    expect(events).toEqual([])
  })

  it('a remounted surface is told the editor is still presenting', async () => {
    const { ed, root } = rigWithRoot('wysiwyg')
    await ed.togglePresentation()
    ed.presentSurface('wysiwyg', root, null)
    expect(ed.surface.presenting).toBe(true)
    expect(root.classList.contains('presenting')).toBe(true)
  })
})

// ── ProseMirrorEditor.createBlock — the ONE create path, said in BLOCK IDS ──
// A lens never computes a document position. What it has is a caret or a drop
// coordinate; what the wall accepts is an ANCHOR, and the anchor vocabulary is
// three-valued: `undefined` = "no anchor, append", `null` = "the front", an id =
// "after that one". Turning an id into a position is the host's arithmetic
// against its own follower model.
describe('ProseMirrorEditor.createBlock (block-id-anchored; the host resolves the position)', () => {
  beforeEach(() => {
    vi.mocked(blockInsertPos).mockClear().mockImplementation(() => 42)
    vi.mocked(blockIndexForInsert).mockClear().mockReturnValue(3)
    vi.mocked(emptyParagraphAnchor).mockClear().mockReturnValue(null)
  })

  const FakeSurfaceProseMirrorEditor = withFakeSurfaces(withTwoModes(ProseMirrorEditor))
  function pmRig(provider = fakeProvider()) {
    return { ed: new FakeSurfaceProseMirrorEditor('u', { provider }), provider }
  }

  /** A wysiwyg lens whose fake editorPane carries a doc of id-bearing children. */
  function wysiwygEd(ids = ['b0', 'b1', 'b2', 'b3', 'b4']) {
    const rig = pmRig()
    rig.ed.presentSurface('wysiwyg', document.createElement('div'), null)
    const children = ids.map((id) => ({ attrs: { id } }))
    rig.ed.surface.editorPaneValue = {
      state: { doc: { childCount: children.length, child: (i) => children[i] } },
    }
    return rig
  }

  it('no anchor → DERIVES one from the caret, and states it as an id', () => {
    // blockIndexForInsert is mocked to 3, so the new block follows the child at
    // index 2 — the anchor the caret named, never the index itself.
    const rig = wysiwygEd()
    rig.ed.createBlock('code', {})
    expect(rig.provider.requestAddBlock).toHaveBeenCalledWith('code', {}, 'b2')
  })

  it('defaults attrs to {} when omitted', () => {
    const rig = wysiwygEd()
    rig.ed.createBlock('code')
    expect(rig.provider.requestAddBlock).toHaveBeenCalledWith('code', {}, expect.anything())
  })

  it('an EXPLICIT anchor is passed through untouched — no caret is read', () => {
    const rig = wysiwygEd()
    rig.ed.createBlock('code', {}, 'b7')
    expect(rig.provider.requestAddBlock).toHaveBeenCalledWith('code', {}, 'b7')
    expect(blockIndexForInsert).not.toHaveBeenCalled()
  })

  it('null means the FRONT of the container — a real place, not "wherever"', () => {
    const rig = wysiwygEd()
    rig.ed.createBlock('code', {}, null)
    expect(rig.provider.requestAddBlock).toHaveBeenCalledWith('code', {}, null)
  })

  it('walks BACK past a node with no id — the trailing surface cannot anchor anything', () => {
    const rig = wysiwygEd()
    rig.ed.surface.editorPaneValue.state.doc.child = (i) => (i === 2 ? { attrs: {} } : { attrs: { id: 'b' + i } })
    rig.ed.createBlock('code', {})
    expect(rig.provider.requestAddBlock).toHaveBeenCalledWith('code', {}, 'b1')
  })

  it('diagram with no source defaults attrs.mode to edit', () => {
    const rig = wysiwygEd()
    rig.ed.createBlock('diagram')
    expect(rig.provider.requestAddBlock).toHaveBeenCalledWith('diagram', { mode: 'edit' }, expect.anything())
  })

  it('diagram WITH a source keeps its attrs (no mode override)', () => {
    const rig = wysiwygEd()
    rig.ed.createBlock('diagram', { source: 'graph TD' })
    expect(rig.provider.requestAddBlock).toHaveBeenCalledWith('diagram', { source: 'graph TD' }, expect.anything())
  })

  it('markdown mode has no caret to read, so a dialog insert APPENDS', () => {
    const rig = pmRig()
    rig.ed.presentSurface('markdown', document.createElement('div'), 'body')
    expect(() => rig.ed.createBlock('smart-card', { href: 'https://x' })).not.toThrow()
    expect(rig.provider.requestAddBlock).toHaveBeenCalledWith('smart-card', { href: 'https://x' }, undefined)
  })

  it('a container with no block extension gets no verb at all', () => {
    const { ed } = pmRig(wholeContentProvider())
    expect(() => ed.createBlock('code', {})).not.toThrow()
    ed.destroy()
  })
})

// ── NoteEditor.askAi — the SINGLE AI-job seam, PURE over context ────────────
// ONE method for both ask and explain (they differ only by type + whether a
// question exists). It is a pure operator over the SelectionContext the caller
// PASSES — the context the panel LAST RENDERED, i.e. the label the user saw.
// buildAiContext (ref), the == highlight (context.target.range) and the ANCHOR
// (context.blockIds) all derive from that context, NEVER a live re-read: a live
// read would race the label (panel shows target C1, editor acts on drifted C2).

describe('NoteEditor.askAi (the single AI-job seam, pure over context)', () => {
  // A wysiwyg lens with a scripted selection descriptor + a fake editorPane
  // carrying the handles askAi touches (state/view/commands). buildAiContext +
  // applyTargetHighlight are module-mocked (top of file).
  function seamRig(mode = 'wysiwyg', target = { kind: 'block', ref: 'co-9', label: 'Code Block' }) {
    const rig = noteRig('u')
    const ed = rig.ed
    ed.presentSurface(mode, document.createElement('div'), mode === 'markdown' ? 'md body' : null)
    if (mode === 'wysiwyg') ed.surface.editorPaneValue = {
      state: { doc: { textContent: 'doc text', childCount: 3, child: (i) => ({ attrs: { id: 'b' + i } }) }, selection: { to: 5 } },
      view: {},
      commands: { focus: vi.fn(), setTextSelection: vi.fn() },
      isActive: () => false,
    }
    // Seed a resolved AI target + block ids into the SelectionModel via the descriptor.
    ed.surface.feedDescriptor = {
      selectionType: 'block', blockId: 'b1', blockIds: ['b1'], blockKind: 'code',
      caret: 1, range: { from: 1, to: 3 }, target,
    }
    ed.onSurfaceEvent({ type: 'selection-changed' })
    return Object.assign(rig, { ed })
  }

  beforeEach(() => {
    vi.mocked(buildAiContext).mockClear()
    vi.mocked(applyTargetHighlight).mockClear()
  })

  it('mints the question as a LIST: what it is about, then what was asked', async () => {
    const rig = seamRig('wysiwyg', { kind: 'block', ref: 'co-9', label: 'Code Block' })
    const flushSave = vi.spyOn(rig.ed, 'flushSave')
    const createBlock = vi.spyOn(rig.ed, 'createBlock')
    await rig.ed.askAi({ type: 'ask', question: 'why?' })
    // The target is a bare reference DECLARING its role, addressed against this
    // editor's own container; the typed text is one prose element after it.
    const question = [
      { kind: 'reference', attrs: { uri: 'sieve://u/co-9', rel: 'target' } },
      { kind: 'prose', attrs: { content: 'why?' } },
    ]
    // The anchor is the context's stable BLOCK ID — no live caret read, and no
    // position: turning that id into one is the host's, through the verb.
    expect(createBlock).toHaveBeenCalledWith('ai-block', { type: 'ASK', question }, 'b1')
    expect(rig.provider.requestAddBlock).toHaveBeenCalledWith('ai-block', { type: 'ASK', question }, 'b1')
    expect(flushSave).toHaveBeenCalled()                  // flush BEFORE create
    expect(flushSave.mock.invocationCallOrder[0]).toBeLessThan(createBlock.mock.invocationCallOrder[0])
  })

  // A multi-block selection is a question about EACH of them, in span order.
  it('one target reference per block of the selection', async () => {
    const rig = seamRig('wysiwyg')
    vi.mocked(buildAiContext).mockReturnValueOnce({ blockRef: 'pr-a,pr-b', contextLabel: 'Two blocks' })
    await rig.ed.askAi({ type: 'ask', question: 'q' })
    expect(rig.provider.requestAddBlock.mock.calls[0][1].question).toEqual([
      { kind: 'reference', attrs: { uri: 'sieve://u/pr-a', rel: 'target' } },
      { kind: 'reference', attrs: { uri: 'sieve://u/pr-b', rel: 'target' } },
      { kind: 'prose', attrs: { content: 'q' } },
    ])
  })

  // A follow-up is an ask about the parent exchange, so the list BEGINS with a
  // reference to it — the same gesture, no second path.
  it('a follow-up begins with a target reference to the parent exchange', async () => {
    const rig = seamRig('wysiwyg', { kind: 'block', ref: 'ai-parent', label: 'Ask AI' })
    await rig.ed.askAi({ type: 'ask', question: 'and then?' })
    expect(rig.provider.requestAddBlock.mock.calls[0][1].question[0]).toEqual(
      { kind: 'reference', attrs: { uri: 'sieve://u/ai-parent', rel: 'target' } })
  })

  it('no context block id → no anchor; createBlock derives one from the caret', async () => {
    const rig = seamRig('wysiwyg', { kind: 'document', ref: '', label: 'Document' })
    const createBlock = vi.spyOn(rig.ed, 'createBlock').mockImplementation(() => {})
    await rig.ed.askAi({ type: 'ask', question: 'q', context: { blockIds: [], target: { kind: 'document', ref: '', label: 'Document' } } })
    expect(createBlock.mock.calls[0][2]).toBeUndefined()
  })

  it('PURITY: acts on the PASSED context, NEVER the editor live selection (anti-race)', async () => {
    // Live selection resolves to co-live / block b1 …
    const rig = seamRig('wysiwyg', { kind: 'block', ref: 'co-live', label: 'Live' })
    // … but the caller passes a DIFFERENT context — what the panel actually rendered.
    const passed = {
      blockIds: ['bPanel'], blockId: 'bPanel', caret: 2,
      target: { kind: 'block', ref: 'co-panel', range: { from: 2, to: 4 }, label: 'Panel' },
    }
    await rig.ed.askAi({ type: 'ask', question: 'q', context: passed })
    expect(buildAiContext).toHaveBeenCalledWith(passed)
    const [, attrs, anchor] = rig.provider.requestAddBlock.mock.calls[0]
    expect(attrs.question[0].attrs.uri).toBe('sieve://u/co-panel')  // the panel's target, not the live co-live
    expect(anchor).toBe('bPanel')                                   // the panel's anchor, not the live b1
  })

  it('selection target: highlights the CONTEXT target range (not the live selection)', async () => {
    const rig = seamRig('wysiwyg')
    const passed = {
      blockIds: ['b1'], blockId: 'b1', caret: 3,
      target: { kind: 'selection', ref: 'pr-1', range: { from: 5, to: 9 }, label: 'Paragraph' },
    }
    await rig.ed.askAi({ type: 'ask', question: 'q', context: passed })
    expect(applyTargetHighlight).toHaveBeenCalledWith(rig.ed.surface.editorPaneValue, { from: 5, to: 9 })
  })

  it('block target carries no == extent → no highlight', async () => {
    const rig = seamRig('wysiwyg', { kind: 'block', ref: 'co-9', label: 'Code Block' })
    await rig.ed.askAi({ type: 'ask', question: 'q' })
    expect(applyTargetHighlight).not.toHaveBeenCalled()
  })

  // Explain asks nothing in words, so the list is its target and nothing else —
  // a prose element with no text would be a question that is not there.
  it('explain: type is EXPLAIN and the list is the target alone', async () => {
    const rig = seamRig('wysiwyg', { kind: 'block', ref: 'pr-1', label: 'Paragraph' })
    await rig.ed.askAi({ type: 'explain', context: rig.ed.getSelectionContext() })
    expect(rig.provider.requestAddBlock).toHaveBeenCalledWith('ai-block', {
      type: 'EXPLAIN',
      question: [{ kind: 'reference', attrs: { uri: 'sieve://u/pr-1', rel: 'target' } }],
    }, 'b1')
  })

  it('explain in markdown mode is a NO-OP (no inline target to explain)', async () => {
    const rig = seamRig('markdown', { kind: 'document', ref: '', label: 'Document' })
    await rig.ed.askAi({ type: 'explain', context: rig.ed.getSelectionContext() })
    expect(rig.provider.requestAddBlock).not.toHaveBeenCalled()
  })

  it('ask in markdown mode still asks — no block ids there, so the answer appends', async () => {
    const rig = seamRig('markdown', { kind: 'document', ref: '', label: 'Document' })
    await rig.ed.askAi({ type: 'ask', question: 'q', context: { blockIds: [], blockId: null, target: { kind: 'document', ref: '', label: 'Document' } } })
    // A whole-document target is the CONTAINER's own address — no leaf.
    expect(rig.provider.requestAddBlock).toHaveBeenCalledWith('ai-block', {
      type: 'ASK',
      question: [
        { kind: 'reference', attrs: { uri: 'sieve://u', rel: 'target' } },
        { kind: 'prose', attrs: { content: 'q' } },
      ],
    }, undefined)
  })

  // WHAT WAS ASKED OF IT is read from the document: each ai-block's question as
  // its asker wrote it, in document order, without the targets the ask added.
  it('questionsAsked: each ai-block\'s question in document order, the targets askAi added left out, an Explain absent', () => {
    const quote = { kind: 'reference', attrs: { uri: 'sieve://u/b1', rel: 'target', displayAs: 'quote', cache: { quote: 'the region column' } } }
    const attachment = { kind: 'reference', attrs: { uri: 'sieve://other', rel: 'attach', cache: { title: 'Auth Design' } } }
    const target = { kind: 'reference', attrs: { uri: 'sieve://u/b1', rel: 'target' } }
    /** @type {Record<string, any>} */
    const blocks = {
      a1: { id: 'a1', kind: 'ai-block', attrs: { type: 'ASK', question: [target, { kind: 'prose', attrs: { content: 'first?' } }] } },
      p1: { id: 'p1', kind: 'prose', attrs: { content: 'text' } },
      e1: { id: 'e1', kind: 'ai-block', attrs: { type: 'EXPLAIN', question: [target] } },
      a2: { id: 'a2', kind: 'ai-block', attrs: { type: 'ASK', question: [target, quote, { kind: 'prose', attrs: { content: 'why?' } }, attachment] } },
    }
    const provider = fakeProvider({ getOrder: () => ['a1', 'p1', 'e1', 'a2'], getBlock: (/** @type {string} */ id) => blocks[id] || null })
    const asked = noteRig('u', { provider }).ed.questionsAsked()
    expect(asked).toEqual([
      [{ kind: 'prose', attrs: { content: 'first?' } }],
      [quote, { kind: 'prose', attrs: { content: 'why?' } }, attachment],
    ])
    expect(Object.isFrozen(asked) && Object.isFrozen(asked[1]) && Object.isFrozen(asked[1][0].attrs)).toBe(true)
  })

  it('falls back to the whole document when buildAiContext yields no blockRef', async () => {
    const rig = seamRig('wysiwyg', { kind: 'document', ref: '', label: 'Document' })
    vi.mocked(buildAiContext).mockReturnValueOnce({})   // no blockRef
    await rig.ed.askAi({ type: 'ask', question: 'q' })
    expect(rig.provider.requestAddBlock.mock.calls[0][1].question[0]).toEqual(
      { kind: 'reference', attrs: { uri: 'sieve://u', rel: 'target' } })
  })

  // The picker's manifest becomes reference elements of the question declaring
  // `attach`, carrying the address they were offered under and the title that
  // labelled it as their cached face. Attaching nothing adds nothing.
  it('an attached document becomes a reference element declaring attach', async () => {
    const rig = seamRig('wysiwyg', { kind: 'block', ref: 'co-9', label: 'Code Block' })
    await rig.ed.askAi({ type: 'ask', question: 'q', attachments: [{ uri: 'sieve://9f2b', title: 'X' }] })
    expect(rig.provider.requestAddBlock.mock.calls[0][1].question).toEqual([
      { kind: 'reference', attrs: { uri: 'sieve://u/co-9', rel: 'target' } },
      { kind: 'prose', attrs: { content: 'q' } },
      { kind: 'reference', attrs: { uri: 'sieve://9f2b', rel: 'attach', cache: { title: 'X' } } },
    ])
    rig.provider.requestAddBlock.mockClear()
    await rig.ed.askAi({ type: 'ask', question: 'q', attachments: [] })
    expect(rig.provider.requestAddBlock.mock.calls[0][1].question).toHaveLength(2)
  })
})

// ── The insert ANCHOR family: where a new block goes, said in block ids ────────
// A lens never computes a document position for Go. What it knows is WHICH BLOCK
// the new one should follow, and the host turns that into a position against its
// own follower model. Everything here is the translation between the two things
// the lens genuinely has — a caret, or a drop coordinate — and the one thing the
// wall accepts: an anchor id.
//
// The vocabulary is three-valued, and the three values are different statements:
// `undefined` = "no anchor, append"; `null` = "the front"; an id = "after that one".

// A recording fake editorPane: a doc of id-bearing children, a fresh `tr` per read
// whose delete records (from,to) and whose meta stays whatever the code sets it to,
// and a view that records dispatched trs.
function fakeAnchorPane(children) {
  const dispatched = []
  const makeTr = () => {
    const meta = {}
    return {
      deletedRange: null,
      delete(from, to) { this.deletedRange = { from, to }; return this },
      setMeta(k, v) { meta[k] = v; return this },
      getMeta(k) { return meta[k] },
    }
  }
  let currentTr = makeTr()
  const doc = {
    childCount: children.length,
    child(i) { return children[i] },
    forEach(fn) { let off = 0; children.forEach((n, i) => { fn(n, off, i); off += n.nodeSize }) },
  }
  return { dispatched, state: { doc, get tr() { currentTr = makeTr(); return currentTr } }, view: { dispatch(tr) { dispatched.push(tr) } } }
}

/** A top-level prose node: its id, its text (emptiness) and its nodeSize. */
function pnode({ id = '', text = '', size = 2 } = {}) {
  return { attrs: { id }, textContent: text, nodeSize: size, type: { name: 'paragraph' } }
}

// A minimal surface exposing an injected editorPane + a flushPending recorder, so
// a ProseMirrorEditor's anchor methods have a live `this.editorPane` / `this.surface`.
class AnchorSurface extends AbstractSurface {
  constructor(editorPane) { super(); this._tt = editorPane; this.flushCount = 0 }
  get mode() { return 'wysiwyg' }
  get editorPane() { return this.mounted ? this._tt : null }
  mount() { this.mounted = true }
  unmount() { this.mounted = false }
  applyContainerChange() {}
  flushPending() { this.flushCount++ }
  feedSelection() { return null }
}

class AnchorEditor extends withTwoModes(ProseMirrorEditor) {
  constructor(uuid, editorPane, options) { super(uuid, options); this._tt = editorPane }
  _createSurface() { return new AnchorSurface(this._tt) }
}

function anchorEditor(children = [pnode({ id: 'a', text: 'a' }), pnode({ id: 'b', text: 'b' })]) {
  const pane = fakeAnchorPane(children)
  const ed = new AnchorEditor('u', pane, { provider: fakeProvider() })
  ed.presentSurface('wysiwyg', document.createElement('div'), null)
  return { ed, pane }
}

describe('ProseMirrorEditor insert anchors — the caret becomes a block id', () => {
  beforeEach(() => {
    vi.mocked(blockInsertPos).mockImplementation(() => 42)
    vi.mocked(blockIndexForInsert).mockReturnValue(2)
    vi.mocked(emptyParagraphAnchor).mockReturnValue(null)
  })

  it('captureInsertPos delegates to the blockInsertPos helper (block placement)', () => {
    const { ed } = anchorEditor()
    expect(ed.captureInsertPos()).toBe(42)
    expect(blockInsertPos).toHaveBeenCalledWith(expect.anything())
  })

  it('with NO empty-paragraph anchor: the id of the block the caret follows, no dispatch', () => {
    const { ed, pane } = anchorEditor()
    expect(ed.insertAnchorForBlock()).toBe('b') // index 2 → the child before it
    expect(pane.dispatched).toEqual([])
  })

  it('index 0 is NULL — the front of the container, not "wherever"', () => {
    const { ed } = anchorEditor()
    vi.mocked(blockIndexForInsert).mockReturnValue(0)
    expect(ed.insertAnchorForBlock()).toBeNull()
  })

  it('an empty-paragraph anchor is CONSUMED as a PLAIN TRACKED delete, and the new block takes its slot', () => {
    const { ed, pane } = anchorEditor([pnode({ id: 'a', text: 'a' }), pnode({ id: 'blank' }), pnode({ id: 'c', text: 'c' })])
    vi.mocked(emptyParagraphAnchor).mockReturnValue({ from: 2, to: 4, index: 1 })
    expect(ed.insertAnchorForBlock()).toBe('a') // the block before the freed slot
    expect(pane.dispatched).toHaveLength(1)
    expect(pane.dispatched[0].deletedRange).toEqual({ from: 2, to: 4 })
    // THE UNDO GUARD: the empty-paragraph delete is an ORDINARY tracked prose
    // edit — never addToHistory:false, never a reload.
    expect(pane.dispatched[0].getMeta('addToHistory')).toBeUndefined()
    expect(ed.surface.flushCount).toBe(1)
  })

  it('a sole-block doc keeps its paragraph (deleting the only child is schema-invalid)', () => {
    const { ed, pane } = anchorEditor([pnode({ id: 'only' })])
    vi.mocked(emptyParagraphAnchor).mockReturnValue({ from: 0, to: 2, index: 0 })
    expect(ed.insertAnchorForBlock()).toBeNull() // index 0 → the front
    expect(pane.dispatched).toEqual([])
  })

  it('insertAnchorAt(pos) commits an EXPLICIT position — the drop-coordinate path', () => {
    const { ed } = anchorEditor()
    expect(ed.insertAnchorAt(99)).toBe('b')
    expect(blockIndexForInsert).toHaveBeenCalledWith(expect.anything(), 99)
  })

  it('captureImageInsert anchors WITHOUT consuming — a cancelled upload must leave the blank line', () => {
    const { ed, pane } = anchorEditor()
    expect(ed.captureImageInsert()).toBe('b')
    expect(pane.dispatched).toEqual([])
  })

  it('with no mounted surface every anchor is "append", and nothing throws', () => {
    const ed = new AnchorEditor('u', fakeAnchorPane([]), { provider: fakeProvider() })
    expect(ed.insertAnchorForBlock()).toBeUndefined()
    expect(ed.insertAnchorAt(1)).toBeUndefined()
    expect(ed.captureImageInsert()).toBeUndefined()
    expect(ed.captureInsertPos()).toBeNull()
  })
})

// ── issue #33: deferred empty-paragraph consumption (peek / consume split) ──────
// The paste/drop path must NOT eat the caret's blank line before the server
// confirms a block match. The dialog/createBlock path consumes EAGERLY — correct
// there, because that call point IS the confirmation. But a smart-paste commits
// before knowing the outcome: on no-match PM remaps the now-orphaned caret into
// the adjacent code:true block and the fallback insertContent() prepends the text
// there. peekInsertAnchor is the SIDE-EFFECT-FREE half (anchor + a HANDLE);
// consumeInsertAnchor defers the delete to the `block` outcome, locating the
// paragraph BY ID — never by a captured position, which an arrival can shift.
//
// The paragraph being held open is a PLACEHOLDER, not an identity. That is why it
// stayed its own mechanism when block identity stopped needing one.
describe('ProseMirrorEditor deferred anchor consume (issue #33)', () => {
  beforeEach(() => {
    vi.mocked(blockInsertPos).mockImplementation(() => 42)
    vi.mocked(blockIndexForInsert).mockReturnValue(2)
    vi.mocked(emptyParagraphAnchor).mockReturnValue(null)
  })

  it('peek with NO anchor → the plain anchor id, NO dispatch (side-effect-free)', () => {
    const { ed, pane } = anchorEditor()
    const peek = ed.peekInsertAnchorForBlock()
    expect(peek.afterBlockId).toBe('b')
    expect(peek.anchor).toBeNull()
    expect(pane.dispatched).toEqual([]) // THE FIX: no eager delete at peek
  })

  it('peek with an empty-paragraph anchor → the freed slot plus a HANDLE, NO dispatch', () => {
    const { ed, pane } = anchorEditor([pnode({ id: 'a', text: 'a' }), pnode({ id: 'p-1' }), pnode({ id: 'c', text: 'code', size: 4 })])
    vi.mocked(emptyParagraphAnchor).mockReturnValue({ from: 2, to: 4, index: 1 })
    const peek = ed.peekInsertAnchorForBlock()
    expect(peek.afterBlockId).toBe('a')
    expect(peek.anchor).toEqual({ id: 'p-1' })
    expect(pane.dispatched).toEqual([]) // deferred — nothing deleted yet
  })

  it('peek on a sole-block doc yields NO handle (the blank line is kept)', () => {
    const { ed } = anchorEditor([pnode({ id: 'p-1' })])
    vi.mocked(emptyParagraphAnchor).mockReturnValue({ from: 0, to: 2, index: 0 })
    const peek = ed.peekInsertAnchorForBlock()
    expect(peek.afterBlockId).toBeNull()
    expect(peek.anchor).toBeNull()
  })

  it('consume deletes the paragraph located BY ID as a PLAIN TRACKED edit + flushPending', () => {
    const { ed, pane } = anchorEditor([pnode({ id: 'a', text: 'a' }), pnode({ id: 'p-1' }), pnode({ id: 'c', text: 'code', size: 4 })])
    ed.consumeInsertAnchor({ id: 'p-1' })
    expect(pane.dispatched).toHaveLength(1)
    expect(pane.dispatched[0].deletedRange).toEqual({ from: 2, to: 4 }) // child[1] follows child[0] (size 2)
    expect(pane.dispatched[0].getMeta('addToHistory')).toBeUndefined()  // undo sanctity
    expect(ed.surface.flushCount).toBe(1)
  })

  it('consume WITH the placing transaction adds the delete to it: no dispatch and no flush of its own (E14)', () => {
    const { ed, pane } = anchorEditor([pnode({ id: 'a', text: 'a' }), pnode({ id: 'p-1' }), pnode({ id: 'c', text: 'code', size: 4 })])
    const placing = pane.state.tr
    placing.doc = pane.state.doc
    ed.consumeInsertAnchor({ id: 'p-1' }, placing)
    expect(placing.deletedRange).toEqual({ from: 2, to: 4 })
    expect(pane.dispatched).toEqual([])
    expect(ed.surface.flushCount).toBe(0)
  })

  it('consume is a no-op when the handle is null (the no-match / error path)', () => {
    const { ed, pane } = anchorEditor([pnode({ id: 'p-1' }), pnode({ id: 'c', text: 'code', size: 4 })])
    ed.consumeInsertAnchor(null)
    expect(pane.dispatched).toEqual([])
  })

  it('consume is a no-op when the id is not found', () => {
    const { ed, pane } = anchorEditor([pnode({ id: 'other' }), pnode({ id: 'c', text: 'code', size: 4 })])
    ed.consumeInsertAnchor({ id: 'p-1' })
    expect(pane.dispatched).toEqual([])
  })

  it('consume never deletes the doc sole child', () => {
    const { ed, pane } = anchorEditor([pnode({ id: 'p-1' })])
    ed.consumeInsertAnchor({ id: 'p-1' })
    expect(pane.dispatched).toEqual([])
  })

  it('consume skips a paragraph that is no longer empty (typed into before the answer came)', () => {
    const { ed, pane } = anchorEditor([pnode({ id: 'a', text: 'a' }), pnode({ id: 'p-1', text: 'typed' }), pnode({ id: 'c', text: 'code', size: 4 })])
    ed.consumeInsertAnchor({ id: 'p-1' })
    expect(pane.dispatched).toEqual([])
  })
})

// ── The whole-container reload ─────────────────────────────────────────────────
// ONLY for genuine LOADS (an AI whole-document answer, a restore) — never for an
// ordinary change, which arrives as a cue and is placed as a tracked transaction.
// A whole repaint is addToHistory:false by construction and so WIPES UNDO HISTORY.
describe('AbstractEditor.reload — the host loads, the lens repaints once', () => {
  class ReloadSurface extends AbstractSurface {
    constructor(mode) { super(); this._mode = mode; this.painted = null; this.replaced = null }
    get mode() { return this._mode }
    get editorPane() { return this._mode === 'wysiwyg' ? { fake: true } : null }
    get body() { return this._mode === 'markdown' ? 'md' : null }
    mount() { this.mounted = true }
    unmount() { this.mounted = false }
    applyContainerChange() {}
    flushPending() {}
    feedSelection() { return null }
    paintContainer(provider) { this.painted = provider }
    replaceBody(body) { this.replaced = body }
  }
  class ReloadEditor extends withTwoModes(AbstractEditor) {
    _createSurface(mode) { return new ReloadSurface(mode) }
  }

  function reloadRig(mode, data = { body: 'fresh markdown', version: 9 }) {
    const provider = fakeProvider()
    const loadContainer = vi.fn(() => Promise.resolve(data))
    const ed = new ReloadEditor('u', { provider, loadContainer })
    ed.presentSurface(mode, document.createElement('div'), mode === 'markdown' ? 'seed' : null)
    return { ed, provider, loadContainer }
  }

  it('wysiwyg: repaints from the MODEL the load reseeded — one source for load and cue alike', async () => {
    const rig = reloadRig('wysiwyg')
    await rig.ed.reload()
    expect(rig.loadContainer).toHaveBeenCalledTimes(1)
    // Not the load's payload: the blocks went into the follower model, and the
    // repaint reads it through the same provider every cue uses.
    expect(rig.ed.surface.painted).toBe(rig.provider)
    expect(rig.ed.isSaveSuppressed()).toBe(false)
  })

  it('markdown: replaces the buffer with the body the HOST loaded', async () => {
    const rig = reloadRig('markdown')
    await rig.ed.reload()
    expect(rig.ed.surface.replaced).toBe('fresh markdown')
    expect(rig.ed.isSaveSuppressed()).toBe(false)
  })

  it('the load\'s version becomes the editor\'s baseline', async () => {
    const rig = reloadRig('markdown')
    const seed = vi.spyOn(rig.ed, 'seedVersion')
    await rig.ed.reload()
    expect(seed).toHaveBeenCalledWith(9)
  })

  it('saves are suppressed mid-flight, and released after', async () => {
    let release
    const provider = fakeProvider()
    const ed = new ReloadEditor('u', { provider, loadContainer: () => new Promise((r) => { release = r }) })
    ed.presentSurface('wysiwyg', document.createElement('div'), null)
    const reloading = ed.reload()
    expect(ed.isSaveSuppressed()).toBe(true)
    release({ body: '', version: 1 })
    await reloading
    expect(ed.isSaveSuppressed()).toBe(false)
  })

  it('a lens with no loader cannot reload, and says so by doing nothing', async () => {
    const provider = fakeProvider()
    const ed = new ReloadEditor('u', { provider })
    ed.presentSurface('wysiwyg', document.createElement('div'), null)
    await ed.reload()
    expect(ed.surface.painted).toBeNull()
    expect(ed.isSaveSuppressed()).toBe(false)
  })

  it('a failed load releases the suppression rather than freezing the editor', async () => {
    const provider = fakeProvider()
    const err = vi.spyOn(console, 'error').mockImplementation(() => {})
    const ed = new ReloadEditor('u', { provider, loadContainer: () => Promise.reject(new Error('gone')) })
    ed.presentSurface('markdown', document.createElement('div'), 'seed')
    await ed.reload()
    expect(ed.isSaveSuppressed()).toBe(false)
    err.mockRestore()
  })
})

describe('SieveWorkspace chrome delegation (P2.C transitional; P4.C/P4.D dissolved)', () => {
  // P4.C moved the find bar + the two insert dialogs OUT of the provideChrome
  // registry into Workspace-owned children (FindDialog / InsertDialogs, built by
  // bootChrome). P4.D retired the registry ENTIRELY: copyDocumentAs now
  // delegates DIRECTLY to the active editor's copyAsMarkdown (the editor owns the
  // export). provideChrome / #chromeCall / WorkspaceChrome are GONE. These tests pin
  // the post-P4.D contract.

  it('the provideChrome registry is GONE (no method on the Workspace)', () => {
    const w = newWorkspace()
    expect(w.provideChrome).toBeUndefined()
  })

  it('copyDocumentAs null-guards a tab with no mount (no throw)', () => {
    const w = newWorkspace()
    w.openTab('doc-1')
    expect(() => w.copyDocumentAs('markdown')).not.toThrow()
    expect(() => newWorkspace().copyDocumentAs('markdown')).not.toThrow()
  })

  it('the find + insert-dialog verbs delegate to the Workspace children, NOT #chromeCall', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    try {
      const w = newWorkspace()
      w.bootChrome()
      const find = w.findDialog
      const dialogs = w.insertDialogs
      expect(find).toBeTruthy()
      expect(dialogs).toBeTruthy()
      const toggle = vi.spyOn(find, 'toggle').mockImplementation(() => {})
      const clip = vi.spyOn(dialogs, 'openWebClip').mockImplementation(() => {})
      const card = vi.spyOn(dialogs, 'openUrlCard').mockImplementation(() => {})

      w.toggleFind()
      w.openWebClipDialog('https://a.example')
      w.openUrlCardDialog('https://b.example')

      expect(toggle).toHaveBeenCalledTimes(1)
      expect(clip).toHaveBeenCalledWith('https://a.example')
      expect(card).toHaveBeenCalledWith('https://b.example')
      // These verbs never hit the provideChrome registry → no unregistered-chrome warn.
      expect(warn).not.toHaveBeenCalled()
    } finally {
      warn.mockRestore()
    }
  })

  it('the find + insert-dialog verbs null-guard safely before bootChrome', () => {
    const w = newWorkspace()
    // No bootChrome() → children are null; verbs must no-op, not throw.
    expect(() => { w.toggleFind(); w.openWebClipDialog(); w.openUrlCardDialog() }).not.toThrow()
  })
})

// ── Copy as <format> is a HOST verb ────────────────────────────────────────────
// The menu acts on the workspace, and the filtering the export applies (ai-blocks
// dropped, cards and clips reduced to links) is Go's, not any lens's projection —
// so it goes through the MOUNT, not through the wall.

describe('SieveWorkspace.copyDocumentAs', () => {
  let setText
  beforeEach(() => { setText = vi.fn(() => Promise.resolve()) })

  /** A workspace over a desktop whose clipboard is `setText`. */
  function copying() {
    const services = fakeServices()
    services.desktop.CopyText = setText
    return newWorkspace(services)
  }

  /** A workspace with one open tab, of `kind`, whose mount answers a scripted export.
   *  @param {string|null} md @param {string} [kind] */
  function exporting(md, kind) {
    const w = copying()
    const tab = w.openTab('doc-9', kind)
    const mount = hostMount('doc-9')
    vi.spyOn(mount, 'exportAs').mockResolvedValue(md)
    tab.attachMount(mount)
    return { w, mount }
  }

  it.each(['markdown', 'confluence', 'confluence-cloud'])('flushes first, then writes the SERVER\'s %s export to the desktop app\'s clipboard', async (format) => {
    const { w, mount } = exporting('# clean export')
    const flush = vi.spyOn(w, 'flushSave')
    await w.copyDocumentAs(format)
    // The flush is what makes the export include what the user has just typed.
    expect(flush).toHaveBeenCalled()
    expect(mount.exportAs).toHaveBeenCalledWith(format)
    expect(setText).toHaveBeenCalledWith('# clean export')
  })

  it('a container with nothing to export copies nothing', async () => {
    const { w } = exporting(null)
    await w.copyDocumentAs('markdown')
    expect(setText).not.toHaveBeenCalled()
  })

  it.each(['digital-note', 'ink-live', 'code', 'prompt'])('a %s tab holds no document: nothing is asked, copied or shown', async (kind) => {
    const alert = vi.spyOn(window, 'alert').mockImplementation(() => {})
    const { w, mount } = exporting('# never', kind)
    const flush = vi.spyOn(w, 'flushSave')
    await w.copyDocumentAs('markdown')
    expect([mount.exportAs, flush, setText, alert].map((spy) => spy.mock.calls.length)).toEqual([0, 0, 0, 0])
    alert.mockRestore()
  })

  it('no mount, nothing to copy — and no lens ever had this verb', async () => {
    const w = copying()
    await w.copyDocumentAs('markdown')
    expect(setText).not.toHaveBeenCalled()
    expect(typeof (/** @type {any} */ (makeNote('n'))).copyAsMarkdown).not.toBe('function')
  })
})

describe('SieveWorkspace block verbs — addressed to the active BLOCK editor', () => {
  /** A workspace whose active tab holds `ed` over a mount, over `services`.
   *  @param {any} ed @param {any} [services] */
  function activeWith(ed, services) {
    const w = newWorkspace(services)
    const tab = w.openTab(ed.uuid)
    const mount = hostMount(ed.uuid)
    tab.attachMount(mount)
    tab.attachEditor(ed)
    return { w, mount }
  }

  afterEach(() => { document.body.innerHTML = '' })

  it.each([
    ['a note', () => makeNote('n'), true, true],
    ['a prompt', () => new PromptEditor('prompt:p', { provider: wholeContentProvider() }), false, false],
    ['a chat', () => new ChatLens('chat-1', { provider: fakeProvider({ getExchanges: () => [], requestAsk: vi.fn(), nameNow: vi.fn(), rename: vi.fn() }) }), false, true],
    ['a container whose kind has no lens of its own', () => new BlockLens('blk-1', { provider: fakeProvider() }), false, false],
  ])('for %s, activeBlockEditor answers only when it can edit blocks and activeAskableLens only when it can be asked', (_label, make, isBlockEditor, isAskable) => {
    const ed = make()
    const { w } = activeWith(ed)
    expect(w.activeBlockEditor()).toBe(isBlockEditor ? ed : null)
    expect(w.activeAskableLens()).toBe(isAskable ? ed : null)
    ed.destroy()
  })

  it('with no tab open there is no block editor and nothing to ask', () => {
    expect(newWorkspace().activeBlockEditor()).toBeNull()
    expect(newWorkspace().activeAskableLens()).toBeNull()
  })

  it('beginFileAttach captures the anchor BEFORE the picker opens, and attachFile spends it once', async () => {
    document.body.innerHTML = '<input id="tb-attach-input" type="file">'
    const input = /** @type {HTMLInputElement} */ (document.getElementById('tb-attach-input'))
    const ed = makeNote('n')
    const order = []
    vi.spyOn(ed, 'captureImageInsert').mockImplementation(() => { order.push('capture'); return 'b2' })
    vi.spyOn(input, 'click').mockImplementation(() => { order.push('picker') })
    const { w, mount } = activeWith(ed)
    const paste = vi.spyOn(/** @type {any} */ (mount.provider), 'paste').mockResolvedValue({ outcome: 'block' })

    w.beginFileAttach()
    expect(order).toEqual(['capture', 'picker'])
    const file = { mimeType: 'image/png', content: 'data:image/png;base64,AA', filename: 'a.png' }
    await w.attachFile(file)
    await w.attachFile(file)
    expect(paste.mock.calls.map((c) => c[1])).toEqual(['b2', undefined])
    expect(paste.mock.calls[0][0]).toEqual({
      kind: 'smart',
      entries: [{ mimeType: 'image/png', content: 'data:image/png;base64,AA', context: { filename: 'a.png' } }],
    })
    ed.destroy()
  })

  it.each([
    ['a note', () => makeNote('n'), [[40, 50]]],
    ['a prompt', () => new PromptEditor('prompt:p', { provider: wholeContentProvider() }), []],
  ])('a file drop the desktop app tells of is placed by the active block editor, at its point: %s', (_label, make, placed) => {
    const services = fakeServices()
    const ed = make()
    const place = vi.spyOn(ed, 'placeFileDrop').mockReturnValue(true)
    activeWith(ed, services).w.bootEditorLifecycle()
    services.events.emit('app:files-dropped', { x: 40, y: 50 })
    expect(place.mock.calls).toEqual(placed)
    ed.destroy()
  })

  it('beginFileAttach opens no picker without a block editor', () => {
    document.body.innerHTML = '<input id="tb-attach-input" type="file">'
    const clicked = vi.spyOn(/** @type {HTMLInputElement} */ (document.getElementById('tb-attach-input')), 'click')
    const ed = new PromptEditor('prompt:p', { provider: wholeContentProvider() })
    activeWith(ed).w.beginFileAttach()
    expect(clicked).not.toHaveBeenCalled()
    ed.destroy()
  })
})

describe('AbstractEditor stats producer (P4.D)', () => {
  it('presentSurface emits an initial stats event on the stream', () => {
    const ed = new FakeSurfaceEditor('u', { provider: fakeProvider() })
    const events = []
    ed.onEvent((ev) => events.push(ev))
    ed.presentSurface('markdown', document.createElement('div'), 'hello\nworld')
    const stats = events.find((e) => e.type === 'stats')
    expect(stats).toBeTruthy()
    // markdown surface body drives #docText → 'the body' (FakeSurface.bodyValue).
    expect(typeof stats.chars).toBe('number')
    expect(typeof stats.lines).toBe('number')
  })

  it('a doc-changed surface event emits a follow-up stats event', () => {
    const ed = new FakeSurfaceEditor('u', { provider: fakeProvider() })
    ed.presentSurface('markdown', document.createElement('div'), 'x')
    const events = []
    ed.onEvent((ev) => events.push(ev.type))
    ed.onSurfaceEvent({ type: 'doc-changed' })
    expect(events).toContain('doc-changed')
    expect(events).toContain('stats')
  })
})

// ── Workspace tab-lifecycle verbs ────────────────────────────────────────────
// open, newNote, newChat, reorder and close/closeAll/closeOthers make their bound
// editor call, then fetch the tab strip (and the editor mounted for the active
// tab) and apply it with htmx.swap, a close pruning in the afterSettleCallback;
// loadTabs is htmx.ajax. These tests stub fetch, htmx.swap and htmx.ajax, and
// the swap stub drives the settle so a close's prune fires.

describe('SieveWorkspace tab-lifecycle verbs (P2.D facade)', () => {
  let ws
  /** @type {ReturnType<typeof fakeServices>} */ let services
  let ajaxCalls
  let fetchCalls
  let prevHtmx
  let prevFetch

  beforeEach(() => {
    services = fakeServices()
    ws = newWorkspace(services)
    ajaxCalls = []
    fetchCalls = []
    prevHtmx = window.htmx
    prevFetch = global.fetch
    window.htmx = {
      ajax: (method, url, opts) => {
        ajaxCalls.push({ method, url, opts })
        return Promise.resolve()
      },
      // a tab verb's strip and editor are fetched and swapped through htmx.swap;
      // a close's prune runs in the afterSettleCallback (AFTER the OOB editor
      // mount), so drive it here.
      swap: (target, content, swapSpec, swapOptions) => {
        if (swapOptions && swapOptions.afterSettleCallback) swapOptions.afterSettleCallback()
      },
    }
    const fetchMock = (url, init) => {
      fetchCalls.push({ url, body: init && init.body })
      return Promise.resolve({ ok: true, text: () => Promise.resolve(url === '/ui/views/tabs' ? '<div>tabbar</div>' : '<div>editor</div>') })
    }
    global.fetch = fetchMock
    window.fetch = fetchMock
  })

  afterEach(() => { window.htmx = prevHtmx; global.fetch = prevFetch; document.body.innerHTML = '' })

  // The rendered tab strip — the AUTHORITATIVE list of open tabs that closeAll /
  // closeOthers enumerate (a session tab need not have a #tabs entry).
  function renderStrip(...ids) {
    document.body.innerHTML = '<div id="htmx-tabbar"><div id="tabs-area">' +
      ids.map((id) => `<div data-tab-id="${id}"></div>`).join('') + '</div></div>'
  }

  it.each([
    ['a note', 'doc-1', '/ui/views/editor?uuid=doc-1&mode=wysiwyg'],
    ['a prompt, its id encoded in the query', 'prompt:file', '/ui/views/editor?uuid=prompt%3Afile&mode=wysiwyg'],
  ])('open opens %s through the bound editor, then swaps the strip and the editor mounted for the tab as one', async (_name, id, editor) => {
    /** @type {any[]} */ const swaps = []
    window.htmx.swap = (target, content, swapSpec, swapOptions) => {
      swaps.push({ target, content, swapSpec })
      swapOptions.afterSettleCallback()
    }
    await ws.open(id)
    expect(services.editor.OpenTab.mock.calls).toEqual([[id]])
    expect(fetchCalls.map((c) => c.url)).toEqual(['/ui/views/tabs', editor])
    expect(swaps).toEqual([{ target: '#htmx-tabbar', content: '<div>tabbar</div><div>editor</div>', swapSpec: { swapStyle: 'innerHTML' } }])
    expect(ajaxCalls).toEqual([])
  })

  it('open says in the status bar why the editor refused, presents nothing, and rejects', async () => {
    services.editor.OpenTab.mockImplementation(() => Promise.reject(new Error('nothing is named ghost')))
    /** @type {any[]} */ const said = []
    const hear = (/** @type {any} */ e) => said.push(e.detail)
    document.addEventListener('sieve:status-message', hear)
    await expect(ws.open('ghost')).rejects.toThrow('nothing is named ghost')
    document.removeEventListener('sieve:status-message', hear)
    expect(said).toEqual([{ text: 'nothing is named ghost', error: true }])
    expect(fetchCalls).toEqual([])
  })

  it.each([
    ['a uuid, through open', { uuid: 'note-x' }, [], ['note-x']],
    ['an address, through openAddress', { uri: 'sieve://note-x/b7' }, [['sieve://note-x/b7', undefined]], []],
    ['an address and the text sought there, both through openAddress, as given', { uri: 'sieve://note-x/b7', seek: '  Quoted text…' }, [['sieve://note-x/b7', '  Quoted text…']], []],
    ['both, by its address', { uuid: 'note-x', uri: 'sieve://note-y' }, [['sieve://note-y', undefined]], []],
    ['neither: nothing', {}, [], []],
  ])('opens what a lens asks for when it names %s', (_name, intent, addresses, uuids) => {
    const openAddress = vi.spyOn(ws, 'openAddress').mockResolvedValue(true)
    const open = vi.spyOn(ws, 'open')
    ws.onEditorModeEvent({ type: 'open-container', ...intent })
    expect(openAddress.mock.calls).toEqual(addresses)
    expect(open.mock.calls).toEqual(uuids.map((u) => [u]))
  })

  it.each([
    ['a web address', SurfaceIntent.OPEN_URL, { uri: 'https://example.com/a' }, [['https://example.com/a']]],
    ['a file\'s address', SurfaceIntent.OPEN_FILE, { uri: 'sieve://doc/key' }, [['sieve://doc/key']]],
    ['no address: nothing', SurfaceIntent.OPEN_URL, {}, []],
  ])('opens what a lens asks to open as a file or on the web through openAddress, as Go decides: %s', (_name, type, intent, addresses) => {
    const openAddress = vi.spyOn(ws, 'openAddress').mockResolvedValue(true)
    ws.onEditorModeEvent({ type, ...intent })
    expect(openAddress.mock.calls).toEqual(addresses)
  })

  it.each([
    ['revealFile', 'RevealAsset'],
    ['exportFile', 'ExportAsset'],
  ])('%s hands the address to the bound desktop\'s %s and says whether it was taken', async (verb, bound) => {
    const app = /** @type {any} */ (services.desktop)
    await expect(ws[verb]('sieve://doc/key')).resolves.toBe(true)
    expect(app[bound].mock.calls).toEqual([['sieve://doc/key']])
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    app[bound].mockRejectedValueOnce(new Error('refused'))
    await expect(ws[verb]('sieve://doc/key')).resolves.toBe(false)
    await expect(ws[verb]('')).resolves.toBe(false)
    expect(app[bound]).toHaveBeenCalledTimes(2)
    warn.mockRestore()
  })

  // The LensHost every lens is mounted with: each verb is a bound call or a
  // workspace verb, and the settings topic going stale is the redraw signal.
  it.each([
    ['requestOpen', ['sieve://doc/b7', 'quoted'], 'Open', [['sieve://doc/b7']]],
    ['requestReveal', ['sieve://doc/key'], 'RevealAsset', [['sieve://doc/key']]],
    ['requestExport', ['sieve://doc/key'], 'ExportAsset', [['sieve://doc/key']]],
  ])('the lens host\'s %s makes the bound desktop\'s %s call', async (verb, args, bound, calls) => {
    services.desktop.Open.mockResolvedValue(/** @type {any} */ ({ tab: null, leaf: '' }))
    ws.lensHost[verb](...args)
    await settle()
    expect(/** @type {any} */ (services.desktop)[bound].mock.calls).toEqual(calls)
  })

  it.each([
    ['requestToggleSpelling', () => vi.spyOn(ws.spell, 'toggle').mockImplementation(() => {})],
    ['requestWebClip', () => vi.spyOn(ws, 'openWebClipDialog').mockImplementation(() => {})],
    ['requestAttach', () => vi.spyOn(ws, 'beginFileAttach').mockImplementation(() => {})],
  ])('the lens host\'s %s is the workspace\'s own verb', (verb, spy) => {
    const done = spy()
    ws.lensHost[verb]()
    expect(done).toHaveBeenCalledTimes(1)
  })

  it('the lens host\'s requestHelp shows the shortcuts dialog the menu shows', () => {
    ws.lensHost.requestHelp()
    expect(ajaxCalls.map((c) => [c.url, c.opts.target])).toEqual([['/ui/views/help', '#help-dialog-content']])
  })

  it('the lens host tells its listeners to redraw, a new look version first, when the settings go stale, and for no other topic', () => {
    /** @type {number[]} */ const heard = []
    const listener = { onRedraw: () => heard.push(ws.lensHost.getLookVersion()) }
    ws.lensHost.subscribeRedraw(listener)
    services.events.emit('workspace:invalidate', { topic: 'folders' })
    services.events.emit('workspace:invalidate', { topic: 'settings' })
    ws.lensHost.unsubscribeRedraw(listener)
    services.events.emit('workspace:invalidate', { topic: 'settings' })
    expect([heard, ws.lensHost.getLookVersion()]).toEqual([[1], 2])
  })

  it('when the window is asked to close, it acknowledges, saves, waits for the save to land and the running jobs to end, then quits', async () => {
    vi.useFakeTimers()
    const close = () => services.events.emit('app:closing')
    const order = /** @type {string[]} */ ([])
    const saved = deferred()
    services.desktop.ClosingAck.mockImplementation(() => { order.push('ack'); return Promise.resolve() })
    services.desktop.Quit.mockImplementation(() => { order.push('quit'); return Promise.resolve() })
    vi.spyOn(ws, 'flushSave').mockImplementation(() => { order.push('flush'); return saved.promise.then(() => { order.push('saved') }) })
    ws.bootEditorLifecycle()
    const jobs = (/** @type {any[]} */ active) => document.dispatchEvent(new CustomEvent('sieve:jobs-changed', { detail: { active, queued: [] } }))
    close()
    await vi.advanceTimersByTimeAsync(2000)
    expect(order).toEqual(['ack', 'flush'])
    jobs([{ jobId: 'j1' }])
    saved.resolve()
    await vi.advanceTimersByTimeAsync(2000)
    expect(order).toEqual(['ack', 'flush', 'saved'])
    jobs([])
    await vi.advanceTimersByTimeAsync(RunningJobs.POLL_MS)
    expect(order).toEqual(['ack', 'flush', 'saved', 'quit'])
    vi.useRealTimers()
  })

  it.each([
    ['the container it names', 'doc-2', [['metadata', 'doc-2']]],
    ['the active tab\'s, when it names none', undefined, [['metadata', 'doc-1']]],
  ])('fileContainer files %s once the save has landed', async (_name, uuid, filed) => {
    ws.openTab('doc-1')
    const order = /** @type {string[]} */ ([])
    vi.spyOn(ws, 'saveAndSettle').mockImplementation(() => { order.push('settled'); return Promise.resolve() })
    const dispatch = vi.spyOn(ws.commandService, 'dispatchFiling').mockImplementation(() => { order.push('filed') })
    await ws.fileContainer('metadata', uuid)
    expect(dispatch.mock.calls).toEqual(filed)
    expect(order).toEqual(['settled', 'filed'])
  })

  it('fileContainer files nothing with no container named and no tab open', async () => {
    const dispatch = vi.spyOn(ws.commandService, 'dispatchFiling').mockImplementation(() => {})
    await ws.fileContainer('file')
    expect(dispatch).not.toHaveBeenCalled()
  })

  it.each([
    ['its items at its point', { x: 120, y: 80, items: [{ label: 'Copy page', action: () => {} }] }, { x: 120, y: 80, labels: ['Copy page'] }],
    ['an empty menu for an intent with none', { x: 5, y: 6 }, { x: 5, y: 6, labels: [] }],
  ])("shows the menu a lens asks for through the app's one context menu: %s", (_name, intent, shown) => {
    ws.onEditorModeEvent({ type: 'context-menu', ...intent })
    const menu = document.getElementById('sieve-context-menu')
    expect(menu && { x: parseInt(menu.style.left), y: parseInt(menu.style.top),
      labels: Array.from(menu.querySelectorAll('.ctx-item')).map((b) => b.textContent) })
      .toEqual(shown.labels.length ? { x: shown.x, y: shown.y, labels: shown.labels } : null)
    menu?.remove()
    expect(ajaxCalls).toEqual([])
  })

  it.each([
    ['newNote', 'buffer'],
    ['newChat', 'chat'],
  ])('%s makes a %s through the bound editor, then opens it in a tab', async (verb, kind) => {
    await ws[verb]()
    expect(services.editor.NewContainer.mock.calls).toEqual([[kind]])
    expect(services.editor.OpenTab.mock.calls).toEqual([['new-' + kind]])
  })

  it('newChat says in the status bar why the editor refused, and opens nothing', async () => {
    services.editor.NewContainer.mockImplementation(() => Promise.reject(new Error('this kind of container is not made here')))
    /** @type {any[]} */ const said = []
    const hear = (/** @type {any} */ e) => said.push(e.detail)
    document.addEventListener('sieve:status-message', hear)
    await ws.newChat()
    document.removeEventListener('sieve:status-message', hear)
    expect(said).toEqual([{ text: 'this kind of container is not made here', error: true }])
    expect(ajaxCalls).toEqual([])
  })

  it.each([
    ['open in a tab, closes it', ['chat-1'], ['close chat-1']],
    ['in no tab, closes nothing', ['doc-a'], []],
  ])('closeIfOpen of a container %s', async (_name, open, want) => {
    renderStrip(...open)
    await ws.closeIfOpen('chat-1')
    expect(services.editor.CloseTabs.mock.calls.map((c) => 'close ' + c[0].join(','))).toEqual(want)
  })

  it('reorder moves the tab through the bound editor, then swaps the strip outside htmx\'s request queue and resolves once it has settled', async () => {
    /** @type {any[]} */ const swaps = []
    window.htmx.swap = (target, content, swapSpec, swapOptions) => {
      swaps.push({ target, content, swapSpec })
      swapOptions.afterSettleCallback()
    }
    await ws.reorder(2, 0)
    expect(services.editor.MoveTab.mock.calls).toEqual([[2, 0]])
    expect(ajaxCalls).toEqual([])
    expect(fetchCalls.map((c) => c.url)).toEqual(['/ui/views/tabs'])
    expect(swaps).toEqual([{ target: '#htmx-tabbar', content: '<div>tabbar</div>', swapSpec: { swapStyle: 'innerHTML' } }])
  })

  it('loadTabs GETs /ui/views/tabs into the tabbar', () => {
    ws.loadTabs()
    expect(ajaxCalls).toEqual([
      { method: 'GET', url: '/ui/views/tabs', opts: { target: '#htmx-tabbar', swap: 'innerHTML' } },
    ])
  })

  it('close closes the id SET through the bound editor, presents the tab it answers and prunes after the swap settles', async () => {
    ws.openTab('doc-a')
    ws.openTab('doc-b') // doc-b active
    services.editor.CloseTabs.mockResolvedValue({ id: 'doc-b', mode: 'markdown' })
    await ws.close('doc-a') // background close
    expect(services.editor.CloseTabs.mock.calls).toEqual([[['doc-a']]])
    expect(fetchCalls.map((c) => c.url)).toEqual(['/ui/views/tabs', '/ui/views/editor?uuid=doc-b&mode=markdown'])
    expect(ws.getTab('doc-a')).toBeNull()          // pruned
    expect(ws.activeTab?.uuid).toBe('doc-b')       // active untouched
  })

  it('closeOthers closes every OPEN id EXCEPT the kept one (from the rendered strip, not #tabs)', async () => {
    renderStrip('doc-a', 'doc-b', 'doc-c') // all three are open in the session…
    ws.openTab('doc-b')                    // …but only doc-b was ever JS-activated
    await ws.closeOthers('doc-b')
    expect(services.editor.CloseTabs.mock.calls[0][0].sort()).toEqual(['doc-a', 'doc-c'])
    expect(ws.getTab('doc-b')).not.toBeNull()      // the kept tab survives
  })

  it('close of the active tab prunes it without a stale entry (active already re-set by the swap re-init)', async () => {
    // Model the real flow: the swap+OOB re-init has already activated the successor
    // before the .then prune runs; here doc-a stays active (no successor) so the
    // prune nulls it. Either way close() leaves no leaked entry.
    ws.openTab('doc-a')
    await ws.close('doc-a')
    expect(ws.getTab('doc-a')).toBeNull()
    expect(ws.activeTab).toBeNull()
  })

  it('close leaks no editor: the pruned tab is the one whose editor was already destroyed', async () => {
    const opts = {}
    const tabA = ws.activateDocument('doc-a', opts)
    // Successor activates (destroys A's editor, detaches it), THEN the prune runs.
    ws.activateDocument('doc-b', opts)
    expect(tabA.editor).toBeNull() // destroyed+detached by activateDocument
    await ws.close('doc-a')
    expect(ws.getTab('doc-a')).toBeNull()
    expect(ws.activeTab?.uuid).toBe('doc-b')
  })

  it('close of the active tab hands its editor\'s held edits to Go and saves before the close, whose call waits for theirs', async () => {
    const tab = ws.activateDocument('doc-a', {})
    const applied = deferred()
    /** @type {string[]} */ const calls = []
    services.editor.ApplyOp.mockImplementation((/** @type {string} */ uuid) => { calls.push('apply ' + uuid); return applied.promise })
    services.editor.Flush.mockImplementation((/** @type {string} */ uuid) => { calls.push('flush ' + uuid); return Promise.resolve() })
    services.editor.CloseTabs.mockImplementation((/** @type {string[]} */ ids) => { calls.push('close ' + ids.join(',')); return Promise.resolve({ id: 'after-close', mode: 'wysiwyg' }) })
    tab.editor.flushEdits = () => tab.mount.provider.requestAddBlock('prose', { content: 'typed' })
    const closed = ws.close('doc-a')
    await settle()
    expect(calls).toEqual(['apply doc-a'])
    applied.resolve([])
    await closed
    expect(calls).toEqual(['apply doc-a', 'flush doc-a', 'close doc-a'])
  })

  it('close of a tab that is not active saves nothing first', async () => {
    ws.activateDocument('doc-a', {})
    await ws.close('doc-b')
    expect(services.editor.Flush).not.toHaveBeenCalled()
    expect(services.editor.CloseTabs.mock.calls).toEqual([[['doc-b']]])
  })

  it('closeActiveTab closes the active tab; noop when none active', async () => {
    ws.closeActiveTab() // no active tab
    expect(services.editor.CloseTabs).not.toHaveBeenCalled()
    ws.openTab('doc-x')
    await ws.closeActiveTab()
    expect(services.editor.CloseTabs.mock.calls).toEqual([[['doc-x']]])
  })

  it('closeAll closes every OPEN tab id (from the rendered strip, not #tabs) and prunes them', async () => {
    renderStrip('doc-a', 'doc-b', 'doc-c') // three open in the session
    ws.openTab('doc-b')                    // only one JS-activated — strip is the source of truth
    await ws.closeAll()
    expect(services.editor.CloseTabs.mock.calls[0][0].sort()).toEqual(['doc-a', 'doc-b', 'doc-c'])
    expect(ws.getTab('doc-b')).toBeNull()  // the JS-activated one is pruned
  })

  it('every verb returns a promise', async () => {
    const verbs = [ws.open('d'), ws.newNote(), ws.newChat(), ws.reorder(0, 1), ws.loadTabs(), ws.close('d'), ws.closeAll(), ws.closeOthers('d')]
    for (const verb of verbs) expect(verb).toBeInstanceOf(Promise)
    await Promise.allSettled(verbs)
  })

  it('verbs guard on window.htmx (no throw when htmx is absent)', () => {
    window.htmx = undefined
    expect(() => ws.open('d')).not.toThrow()
    expect(() => ws.newNote()).not.toThrow()
    expect(() => ws.newChat()).not.toThrow()
    expect(() => ws.close('d')).not.toThrow()
    expect(() => ws.closeAll()).not.toThrow()
    expect(() => ws.reorder(0, 1)).not.toThrow()
    expect(() => ws.loadTabs()).not.toThrow()
  })
})
