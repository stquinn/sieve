// @ts-check
// service-rig.js — shared test rig for the host data plane and the services
// under it. `fakeServices` is an object of ServiceContext's shape, each bound
// call a spy that resolves; `documentRig` builds a REAL DocumentService and
// follower models over it, and `providerRig` adds the provider a lens is
// handed, so a test holds what a lens holds and asserts the bound calls its
// verbs make. `change` builds the changes Go returns. FakeSocket stands in for
// the workspace channel's socket. Nothing touches a real socket or Go.

import { vi } from 'vitest'
import { DocumentService } from '../../src/static/container/document-service.js'
import { ContainerModelFeed } from '../../src/static/container/container-model-feed.js'
import { ContainerModel } from '../../src/static/container/container-model.js'
import { BlockProviderAdapter } from '../../src/static/container/block-provider-adapter.js'

/** A fake WebSocket that records sends and lets tests drive open/message/close. */
export class FakeSocket {
  /** @type {FakeSocket[]} */
  static instances = []
  static reset() { FakeSocket.instances = [] }

  /** @param {string} url */
  constructor(url) {
    this.url = url
    this.readyState = 0 // CONNECTING
    /** @type {string[]} */
    this.sent = []
    this.closed = false
    this.onopen = null
    this.onmessage = null
    this.onclose = null
    this.onerror = null
    FakeSocket.instances.push(this)
  }

  /** @param {string} data */
  send(data) { this.sent.push(data) }

  close() {
    this.closed = true
    this.readyState = 3 // CLOSED
    if (this.onclose) this.onclose()
  }

  // ── test drivers ──
  driveOpen() { this.readyState = 1; if (this.onopen) this.onopen() }
  /** @param {object} obj */
  driveMessage(obj) { if (this.onmessage) this.onmessage({ data: JSON.stringify(obj) }) }
  sentTypes() { return this.sent.map((s) => JSON.parse(s).type) }
  /** @param {string} t */
  sentOfType(t) { return this.sent.map((s) => JSON.parse(s)).filter((m) => m.type === t) }
}

/**
 * A recording DocumentService: every verb is a spy, and every call that answers
 * resolves, for a test holding the provider over it rather than the calls
 * underneath.
 * @param {Record<string, any>} [overrides]
 */
export function stubDocumentService(overrides = {}) {
  return Object.assign({
    createBlock: vi.fn(() => Promise.resolve()),
    updateBlock: vi.fn(() => Promise.resolve()),
    replaceBlock: vi.fn(() => Promise.resolve()),
    deleteBlock: vi.fn(() => Promise.resolve()),
    setBlockOrder: vi.fn(() => Promise.resolve()),
    extract: vi.fn(() => Promise.resolve()),
    retry: vi.fn(),
    persist: vi.fn(),
    paste: vi.fn(() => Promise.resolve({ outcome: 'none' })),
    drop: vi.fn(() => Promise.resolve({ outcome: 'none' })),
    place: vi.fn(() => Promise.resolve({ outcome: 'none' })),
    pasteSlice: vi.fn(() => Promise.resolve()),
    detectExtractions: vi.fn(() => Promise.resolve([])),
    getContents: vi.fn(() => Promise.resolve('# doc')),
    setContents: vi.fn(() => Promise.resolve()),
    flushContents: vi.fn(),
    replaceText: vi.fn(() => Promise.resolve('ok')),
  }, overrides)
}

/** Runs the promise jobs queued, and those they queue: what a bound call nobody
 *  awaits needs before its spy has been called. */
export const settle = async () => { for (let i = 0; i < 10; i++) await Promise.resolve() }

/**
 * The changes Go returns from a page call (`editor.Change`), one builder per
 * kind.
 */
export const change = Object.freeze({
  /** @param {string} id @param {string} kind @param {Record<string, any>} [attrs] @param {number} [index] @param {string} [markdown] */
  inserted: (id, kind, attrs = {}, index = -1, markdown) => {
    /** @type {Record<string, any>} */
    const c = { kind: ContainerModel.ChangeKind.INSERTED, block: { id, kind, attrs }, index }
    if (markdown !== undefined) c.markdown = markdown
    return c
  },
  /** @param {string} id @param {string} kind @param {Record<string, any>} [attrs] */
  updated: (id, kind, attrs = {}) => ({ kind: ContainerModel.ChangeKind.UPDATED, block: { id, kind, attrs }, index: 0 }),
  /** @param {string} replaces @param {string} id @param {string} kind @param {Record<string, any>} [attrs] */
  replaced: (replaces, id, kind, attrs = {}) => ({ kind: ContainerModel.ChangeKind.REPLACED, block: { id, kind, attrs }, replaces, index: 0 }),
  /** @param {string} id */
  removed: (id) => ({ kind: ContainerModel.ChangeKind.REMOVED, id, index: 0 }),
  /** @param {string[]} order */
  order: (order) => ({ kind: ContainerModel.ChangeKind.ORDER, order, index: 0 }),
})

/**
 * One feature's marks as Go raises them (`editor.Marks`), each block's marks in
 * the shape a lens reads, spelled as Go spells them.
 * @param {string} uuid @param {string} feature @param {boolean} complete
 * @param {Array<[string, Array<Record<string, any>>]>} blocks block id and its marks
 */
export function marksFound(uuid, feature, complete, blocks) {
  return {
    uuid, feature, complete,
    blocks: blocks.map(([blockId, marks]) => ({
      BlockID: blockId,
      Marks: marks.map((m) => ({
        BlockID: blockId, Locator: m.locator ?? '', Quote: m.quote ?? '', Occurrence: m.occurrence ?? 0,
        Grain: m.grain ?? '', Start: m.start ?? 0, End: m.end ?? 0, Class: m.class ?? '', Suggestions: m.suggestions ?? [],
      })),
    })),
  }
}

/**
 * The desktop app's events as ServiceContext's `events` offers them, each
 * subscription a spy, and `emit` raising one as the app would.
 */
export class FakeEvents {
  /** @type {Map<string, Set<(data: any) => void>>} */ #heard = new Map()

  onClosing = vi.fn((/** @type {(data: any) => void} */ h) => this.#on('closing', h))
  onFilesDropped = vi.fn((/** @type {(data: any) => void} */ h) => this.#on('files-dropped', h))
  onMenuCommand = vi.fn((/** @type {(data: any) => void} */ h) => this.#on('menu-command', h))
  onBlockChanged = vi.fn((/** @type {(data: any) => void} */ h) => this.#on('block-changed', h))
  onMarks = vi.fn((/** @type {(data: any) => void} */ h) => this.#on('marks', h))
  onInk = vi.fn((/** @type {(data: any) => void} */ h) => this.#on('ink', h))
  onCommandResult = vi.fn((/** @type {(data: any) => void} */ h) => this.#on('command-result', h))

  /**
   * Raises one event to everything hearing it.
   * @param {'closing'|'files-dropped'|'menu-command'|'block-changed'|'marks'|'ink'|'command-result'} name @param {any} [data]
   */
  emit(name, data) {
    for (const handler of [...(this.#heard.get(name) || [])]) handler(data)
  }

  /** @param {string} name @param {(data: any) => void} handler @returns {() => void} */
  #on(name, handler) {
    let set = this.#heard.get(name)
    if (!set) { set = new Set(); this.#heard.set(name, set) }
    set.add(handler)
    return () => { set.delete(handler) }
  }
}

/**
 * The editor's Content for `uuid`, as Load and EnterWysiwyg answer it.
 * @param {string} uuid
 * Its traits are a document's unless `opts.traits` says otherwise.
 * @param {{kind?: string, name?: string, meta?: Record<string, string>, mode?: string, body?: string, blocks?: Array<Record<string, any>>, tab?: Record<string, any>, abilities?: Record<string, boolean>, traits?: Record<string, boolean>}} [opts]
 */
export function content(uuid, opts = {}) {
  return {
    container: { uuid, kind: opts.kind || 'note', name: opts.name || '', meta: opts.meta || {} },
    mode: opts.mode || 'wysiwyg',
    body: opts.body || '',
    blocks: opts.blocks || [],
    tab: Object.assign({ id: uuid, scroll: 0, active: true, mode: opts.mode || 'wysiwyg' }, opts.tab || {}),
    abilities: opts.abilities || {},
    traits: Object.assign({ holdsText: true, readOnly: false, reloadOnContentChange: false }, opts.traits || {}),
  }
}

/**
 * An object of ServiceContext's shape, each method a spy that resolves: the
 * bound editor's, session's, prompts', library's, notebooks' and desktop's, as
 * their generated bindings name them, and the desktop app's events (a
 * FakeEvents). The editor's tab verbs answer a tab of the id asked, in wysiwyg;
 * its Load, Restore and EnterWysiwyg an empty container; every call that changes blocks
 * no change.
 */
export function fakeServices() {
  return {
    editor: {
      NewContainer: vi.fn((/** @type {string} */ kind) => Promise.resolve({ uuid: 'new-' + kind, kind, name: '', meta: {} })),
      Rename: vi.fn((/** @type {string} */ uuid, /** @type {string} */ name) => Promise.resolve({ uuid, kind: 'chat', name, meta: {} })),
      Delete: vi.fn((/** @type {string} */ _uuid) => Promise.resolve()),
      NameNow: vi.fn((/** @type {string} */ _uuid) => Promise.resolve()),
      ActiveContainer: vi.fn(() => Promise.resolve('')),
      OpenTab: vi.fn((/** @type {string} */ id) => Promise.resolve({ id, mode: 'wysiwyg' })),
      CloseTabs: vi.fn((/** @type {string[]} */ _ids) => Promise.resolve({ id: 'after-close', mode: 'wysiwyg' })),
      MoveTab: vi.fn((/** @type {number} */ _from, /** @type {number} */ _to) => Promise.resolve()),
      SetUserIntent: vi.fn((/** @type {string} */ uuid, /** @type {string} */ _intent) => Promise.resolve({ uuid })),
      Load: vi.fn((/** @type {string} */ uuid) => Promise.resolve(content(uuid))),
      Restore: vi.fn((/** @type {string} */ uuid, /** @type {number} */ _version) => Promise.resolve(content(uuid))),
      ApplyOp: vi.fn((/** @type {string} */ _uuid, /** @type {any} */ _op) => Promise.resolve([])),
      Extract: vi.fn((/** @type {string} */ _uuid, /** @type {string} */ _kind, /** @type {any[]} */ _entries, /** @type {string} */ _action, /** @type {string} */ _source) => Promise.resolve([])),
      PasteSlice: vi.fn((/** @type {string} */ _uuid, /** @type {any} */ _anchor, /** @type {any[][]} */ _slice) => Promise.resolve([])),
      Paste: vi.fn((/** @type {string} */ _uuid, /** @type {any} */ _anchor, /** @type {any[]} */ _views) => Promise.resolve({ result: { outcome: 'none' }, changes: [] })),
      Place: vi.fn((/** @type {string} */ _uuid, /** @type {any} */ _anchor, /** @type {any[]} */ _views) => Promise.resolve({ result: { outcome: 'none' }, changes: [] })),
      Drop: vi.fn((/** @type {string} */ _uuid, /** @type {any} */ _anchor, /** @type {any[]} */ _views) => Promise.resolve({ result: { outcome: 'none' }, changes: [] })),
      DraftPaste: vi.fn((/** @type {string} */ _container, /** @type {any[]} */ _items, /** @type {boolean} */ _native) => Promise.resolve([])),
      DetectExtractions: vi.fn((/** @type {string} */ _uuid, /** @type {string} */ _kind, /** @type {any[]} */ _entries) => Promise.resolve([])),
      ReplaceText: vi.fn((/** @type {string} */ _uuid, /** @type {any} */ edit) => Promise.resolve(change.replaced(edit.BlockID, edit.BlockID, 'prose'))),
      ReplaceTextBatch: vi.fn((/** @type {string} */ _uuid, /** @type {string} */ id, /** @type {any[]} */ _edits) => Promise.resolve(change.replaced(id, id, 'prose'))),
      UpdateMarkdown: vi.fn((/** @type {string} */ _uuid, /** @type {string} */ _markdown) => Promise.resolve()),
      Flush: vi.fn((/** @type {string} */ _uuid) => Promise.resolve()),
      EnterMarkdown: vi.fn((/** @type {string} */ _uuid) => Promise.resolve('')),
      EnterWysiwyg: vi.fn((/** @type {string} */ uuid) => Promise.resolve(content(uuid))),
      ExportAs: vi.fn((/** @type {string} */ _uuid, /** @type {string} */ _format) => Promise.resolve('')),
      Focus: vi.fn((/** @type {string} */ _uuid) => Promise.resolve()),
      SetPresenting: vi.fn((/** @type {string} */ _uuid, /** @type {boolean} */ _presenting) => Promise.resolve()),
      SetFeature: vi.fn((/** @type {string} */ _uuid, /** @type {string} */ _feature, /** @type {boolean} */ _enabled, /** @type {any} */ _parameters) => Promise.resolve([])),
      RetryBlockJob: vi.fn((/** @type {string} */ _uuid, /** @type {string} */ _id) => Promise.resolve()),
      AppendExchange: vi.fn((/** @type {string} */ _uuid, /** @type {any[]} */ _question) => Promise.resolve([])),
      NewDocumentFromTranscript: vi.fn((/** @type {string} */ _uuid, /** @type {string} */ _pageID) => Promise.resolve('')),
      SetScroll: vi.fn((/** @type {string} */ _uuid, /** @type {number} */ _offset) => Promise.resolve()),
      Mentions: vi.fn((/** @type {string} */ _q) => Promise.resolve([])),
      Resolve: vi.fn((/** @type {string} */ uri) => Promise.resolve({ URI: uri, UUID: '', BlockID: '', Kind: '', Title: '' })),
      IgnoreWord: vi.fn((/** @type {string} */ _word) => Promise.resolve()),
      LearnWord: vi.fn((/** @type {string} */ _word) => Promise.resolve()),
      SetWorkspaceFeature: vi.fn((/** @type {string} */ _feature, /** @type {boolean} */ _enabled, /** @type {any} */ _parameters) => Promise.resolve()),
      RunCommand: vi.fn((/** @type {string} */ id, /** @type {any} */ inv) => Promise.resolve({ id, cmd: inv.cmd, status: 'PENDING' })),
      CancelCommand: vi.fn((/** @type {string} */ _id) => Promise.resolve()),
    },
    session: {
      TogglePanel: vi.fn((/** @type {string} */ _panel) => Promise.resolve()),
      Resize: vi.fn((/** @type {object} */ _sizes) => Promise.resolve()),
      ShowSettingsPanel: vi.fn((/** @type {string} */ _tab) => Promise.resolve()),
    },
    prompts: {
      Addendum: vi.fn((/** @type {string} */ _id) => Promise.resolve('')),
      SaveAddendum: vi.fn((/** @type {string} */ _id, /** @type {string} */ _body) => Promise.resolve()),
      RemoveAddendum: vi.fn((/** @type {string} */ _id) => Promise.resolve()),
    },
    notebooks: {
      LiveNote: vi.fn(() => Promise.resolve('')),
      OpenOnTablet: vi.fn((/** @type {string} */ _uuid, /** @type {string} */ _pageID) => Promise.resolve({ outcome: 'opened', reason: '', message: 'Opened on the tablet' })),
      DiaryToday: vi.fn((/** @type {string} */ _device) => Promise.resolve('')),
      Resync: vi.fn((/** @type {string} */ _uuid) => Promise.resolve()),
      InkPage: vi.fn((/** @type {string} */ _uuid, /** @type {string} */ pageID, /** @type {string} */ _renderer) => Promise.resolve({ pageId: pageID, seq: 0, key: '', page: { strokes: [] }, after: [] })),
      KeepDrawing: vi.fn((/** @type {string} */ _uuid, /** @type {string} */ _pageID, /** @type {string} */ _key, /** @type {string} */ _drawing) => Promise.resolve()),
      PageViewed: vi.fn((/** @type {string} */ _uuid, /** @type {string} */ _pageID) => Promise.resolve()),
      PageDrawn: vi.fn((/** @type {string} */ _request, /** @type {any} */ _drawing) => Promise.resolve()),
    },
    desktop: {
      OpenURL: vi.fn((/** @type {string} */ _url) => Promise.resolve()),
      CopyText: vi.fn((/** @type {string} */ _text) => Promise.resolve()),
      ChooseDirectory: vi.fn((/** @type {string} */ _title) => Promise.resolve('')),
      ShowInFiles: vi.fn((/** @type {string} */ _id) => Promise.resolve()),
      OpenAsset: vi.fn((/** @type {string} */ _address) => Promise.resolve()),
      RevealAsset: vi.fn((/** @type {string} */ _address) => Promise.resolve()),
      ExportAsset: vi.fn((/** @type {string} */ _address) => Promise.resolve()),
      ClosingAck: vi.fn(() => Promise.resolve()),
      Quit: vi.fn(() => Promise.resolve()),
    },
    library: {
      OpenLibrary: vi.fn((/** @type {string} */ _path) => Promise.resolve()),
      CreateLibrary: vi.fn((/** @type {string} */ _path) => Promise.resolve()),
      Move: vi.fn((/** @type {string} */ uuid, /** @type {string} */ _folder) => Promise.resolve({ uuid })),
    },
    events: new FakeEvents(),
  }
}

/**
 * A module of `@wailsio/runtime`'s shape, for `vi.mock('@wailsio/runtime', …)`:
 * what the generated bindings and ServiceContext import of it, each call a spy
 * that resolves and each event subscription hearing nothing.
 */
export function fakeWailsRuntime() {
  /** @param {any} source */
  const Any = (source) => source
  return {
    Call: { ByID: vi.fn(() => Promise.resolve()) },
    CancellablePromise: Promise,
    // The runtime's creation functions, as the generated models call them. A
    // fresh event registry on each read: every evaluation of the generated
    // bindings fills one and freezes it.
    Create: {
      Any,
      /** @param {(source: any) => any} element */
      Array: (element) => (/** @type {any} */ source) => (source === null ? [] : element === Any ? source : source.map(element)),
      /** @param {(source: any) => any} _key @param {(source: any) => any} value */
      Map: (_key, value) => (/** @type {any} */ source) => {
        if (source === null) return {}
        if (value !== Any) for (const k in source) source[k] = value(source[k])
        return source
      },
      /** @param {(source: any) => any} element */
      Nullable: (element) => (/** @type {any} */ source) => (source === null ? null : element(source)),
      get Events() { return {} },
    },
    Events: { On: vi.fn(() => () => {}) },
  }
}

/**
 * The host data plane for one container over fakeServices: a real feed, the
 * container's follower model seeded with `blocks`, and a real DocumentService
 * folding into it. `uuid` is 'doc-1' and `kind` a note by default; an empty
 * `uuid` opens no model, for a test that opens its own.
 * @param {{uuid?: string, kind?: string, blocks?: Array<{id: string, kind: string, attrs?: Record<string, any>}>}} [opts]
 */
export function documentRig(opts = {}) {
  const uuid = opts.uuid === undefined ? 'doc-1' : opts.uuid
  const services = fakeServices()
  const feed = new ContainerModelFeed()
  const documentService = new DocumentService(/** @type {any} */ (services), feed)
  const model = /** @type {ContainerModel} */ (uuid ? feed.open(uuid, opts.kind || 'note') : null)
  if (opts.blocks) {
    model.applyLoad({ uuid: uuid, blocks: opts.blocks.map((b) => ({ id: b.id, kind: b.kind, attrs: b.attrs || {} })) })
  }
  return { uuid, services, feed, documentService, model }
}

/**
 * documentRig and the provider a lens would be handed: `Adapter` is the
 * provider class its mounting wraps the model in (BlockProviderAdapter by
 * default). A verb asserted through `provider` makes its bound call on
 * `services`.
 * @param {{uuid?: string, kind?: string, Adapter?: new (model: any, documentService: any, services: any) => any, blocks?: Array<{id: string, kind: string, attrs?: Record<string, any>}>}} [opts]
 */
export function providerRig(opts = {}) {
  const rig = documentRig(opts)
  const Adapter = opts.Adapter || BlockProviderAdapter
  const provider = new Adapter(rig.model, rig.documentService, rig.services)
  return Object.assign({}, rig, { provider })
}
