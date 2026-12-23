// @ts-check
// service-rig.js — shared test rig for the host data plane and the services
// under it. `fakeServices` is an object of ServiceContext's shape, each bound
// call a spy that resolves; `documentRig` builds REAL follower models, a REAL
// OrderedEditor over its editor applying each answer to them, and a REAL
// DocumentService over that, and `providerRig` adds the provider a lens is
// handed, so a test holds what a lens holds and asserts the bound calls a view
// makes on the rig's editor (`bound.editor`). `change` builds the changes Go
// returns, and `op` the block ops a view sends. Nothing touches Go.

import { vi } from 'vitest'
import { DocumentService } from '../../src/static/container/document-service.js'
import { OrderedEditor } from '../../src/static/shell/ordered-editor.js'
import { ContainerModelFeed } from '../../src/static/container/container-model-feed.js'
import { ContainerModel } from '../../src/static/container/container-model.js'
import { BlockProviderAdapter } from '../../src/static/container/block-provider-adapter.js'
import { Editor, Desktop, Library, Notebooks, Settings, Workspace } from '../../src/static/generated/bindings/sieve/sieve/bound/index.js'
import { SettingsPanel, TreeItem } from '../../src/static/generated/bindings/sieve/sieve/domain/models.js'
import { ChangeKind } from '../../src/static/generated/bindings/sieve/sieve/editor/models.js'
import { PasteOutcome, OpType } from '../../src/static/generated/bindings/sieve/sieve/block/models.js'
import { Status } from '../../src/static/generated/bindings/sieve/sieve/command/models.js'
import { OpenOutcome } from '../../src/static/generated/bindings/sieve/sieve/ink/models.js'

/**
 * A DocumentService whose verbs are spies that resolve, for a provider built
 * without the rig.
 * @param {Record<string, any>} [overrides]
 */
export function stubDocumentService(overrides = {}) {
  return Object.assign({
    setContents: vi.fn(() => Promise.resolve()),
    replaceText: vi.fn(() => Promise.resolve(DocumentService.TextReplaceOutcome.OK)),
  }, overrides)
}

/** Runs the promise jobs queued, and those they queue: what a bound call nobody
 *  awaits needs before its spy has been called. */
export const settle = async () => { for (let i = 0; i < 30; i++) await Promise.resolve() }

/** A promise the test settles by hand, so a call can be held mid-air. */
export function deferred() {
  /** @type {(value?: any) => void} */ let resolve = () => {}
  /** @type {(reason?: any) => void} */ let reject = () => {}
  const promise = new Promise((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

/** A bound call's failure as the Wails runtime rejects with it.
 *  @param {string} message Go's error @returns {Error} */
export const goError = (message) => new Error(message)

/** A bound call Go refused, as the Wails runtime rejects with it.
 *  @param {string} refusal a domain.Refusal @returns {Error} */
export const goRefusal = (refusal) => new Error(refusal, { cause: refusal })

/**
 * The changes Go returns from a page call (`editor.Change`), one builder per
 * kind.
 */
export const change = Object.freeze({
  /** @param {string} id @param {string} kind @param {Record<string, any>} [attrs] @param {number} [index] @param {string} [markdown] */
  inserted: (id, kind, attrs = {}, index = -1, markdown) => {
    /** @type {Record<string, any>} */
    const c = { kind: ChangeKind.ChangeInserted, block: { id, kind, attrs }, index }
    if (markdown !== undefined) c.markdown = markdown
    return c
  },
  /** @param {string} id @param {string} kind @param {Record<string, any>} [attrs] */
  updated: (id, kind, attrs = {}) => ({ kind: ChangeKind.ChangeUpdated, block: { id, kind, attrs }, index: 0 }),
  /** @param {string} replaces @param {string} id @param {string} kind @param {Record<string, any>} [attrs] */
  replaced: (replaces, id, kind, attrs = {}) => ({ kind: ChangeKind.ChangeReplaced, block: { id, kind, attrs }, replaces, index: 0 }),
  /** @param {string} id */
  removed: (id) => ({ kind: ChangeKind.ChangeRemoved, id, index: 0 }),
  /** @param {string[]} order */
  order: (order) => ({ kind: ChangeKind.ChangeOrder, order, index: 0 }),
})

/**
 * The block ops a view sends through an editor's ApplyOp (`block.BlockOp`),
 * one builder per type. `edit` sends one to the container a provider names,
 * through the editor the provider carries: a draft's own.
 */
export const op = Object.freeze({
  /** @param {string} kind @param {Record<string, any>} [attrs] @param {Record<string, any>} [anchor] */
  create: (kind, attrs = {}, anchor = {}) =>
    Object.assign({ type: OpType.OpCreateBlock, blockId: typeof attrs.id === 'string' ? attrs.id : '', kind, attrs }, anchor),
  /** @param {string} blockId */
  remove: (blockId) => ({ type: OpType.OpDeleteBlock, blockId }),
  /** @param {{getUuid(): string, editor: {ApplyOp: Function}}} provider @param {Record<string, any>} sent */
  edit: (provider, sent) => provider.editor.ApplyOp(provider.getUuid(), sent),
})

/**
 * One feature's marks as Go raises them (`editor.Marks`), each mark's absent
 * fields their zero.
 * @param {string} uuid @param {string} feature @param {boolean} complete
 * @param {Array<[string, Array<Record<string, any>>]>} blocks block id and its marks
 */
export function marksFound(uuid, feature, complete, blocks) {
  return {
    uuid, feature, complete,
    blocks: blocks.map(([blockId, marks]) => ({
      blockId,
      marks: marks.map((m) => ({
        locator: '', quote: '', occurrence: 0, grain: '', start: 0, end: 0, class: '', suggestions: [], ...m,
      })),
    })),
  }
}

/**
 * The desktop app's events as ServiceContext's `events` offers them: `on` a spy
 * hearing an event by its generated name, and `emit` raising one with its data
 * as the app would.
 */
export class FakeEvents {
  /** @type {Map<string, Set<(data: any) => void>>} */ #heard = new Map()

  on = vi.fn((/** @type {keyof import('../../src/static/shell/desktop-bridge.js').AppEventData} */ name, /** @type {(data: any) => void} */ handler) => {
    let set = this.#heard.get(name)
    if (!set) { set = new Set(); this.#heard.set(name, set) }
    set.add(handler)
    return () => { set.delete(handler) }
  })

  /**
   * Raises one event to everything hearing it.
   * @param {keyof import('../../src/static/shell/desktop-bridge.js').AppEventData} name
   * @param {any} [data]
   */
  emit(name, data) {
    for (const handler of [...(this.#heard.get(name) || [])]) handler(data)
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

/** @type {{ last: number }} the revision of the last session pageSession made */
const sessions = { last: 0 }

/**
 * The session as Go gives it the page (`editor.PageSession`): a tab of each of
 * `ids`, in order, `active` the active one (the last by default), every tab a
 * note in wysiwyg unless `tab` says otherwise, numbered after every session
 * made before it, as Go numbers the sessions it hands out.
 * @param {string[]} ids @param {string} [active] @param {Record<string, any>} [tab]
 */
export function pageSession(ids, active = ids[ids.length - 1] || '', tab = {}) {
  return {
    revision: ++sessions.last,
    tabs: ids.map((id) => ({ id, kind: 'note', name: '', status: '', intent: '', mode: 'wysiwyg', presenting: false, scroll: 0, lastViewed: 0, ...tab })),
    active,
    panels: { sidebar: false, meta: false, toolbar: false, askPanel: false, lineNumbers: false },
    sizes: { sidebarWidth: 0, metaWidth: 0, askPanelHeight: 0 },
  }
}

/**
 * Every function a generated binding module exports, as a spy that resolves
 * nothing, overridden by `answers` where a test needs the call to answer data.
 * @param {Record<string, unknown>} binding @param {Record<string, (...args: any[]) => any>} answers
 * @returns {Record<string, import('vitest').Mock>}
 */
export function fakeBinding(binding, answers) {
  /** @type {Record<string, import('vitest').Mock>} */
  const fake = {}
  for (const [name, member] of Object.entries(binding)) {
    if (typeof member === 'function') fake[name] = vi.fn(answers[name] || (() => Promise.resolve()))
  }
  return fake
}

/**
 * The verbs EditorService.Ordered answers: the methods of Go's OrderedVerbs
 * (sieve/editor/editor_service.go). TestPageEditor_EveryVerbIsOrderedOrImmediate
 * reads this list and fails when it is not those methods.
 */
export const ORDERED_VERBS = Object.freeze(['AppendExchange', 'ApplyOp', 'DeleteAsset', 'Drop', 'EnterMarkdown', 'EnterWysiwyg', 'ExportAs', 'Extract', 'Flush', 'Load', 'Paste', 'PasteSlice', 'Place', 'ReplaceText', 'Restore', 'SetFeature', 'UpdateMarkdown'])

/**
 * An object of ServiceContext's shape: every function each bound service's
 * generated binding exports, as a spy that resolves, and the desktop app's
 * events (a FakeEvents). The calls that answer data answer the least a caller
 * reads: the workspace's OpenTab a session of the one tab asked, and its
 * CloseTabs a session of one tab, 'after-close'; the
 * editor's Load, Restore and EnterWysiwyg an empty container, and its Ordered
 * the verbs Go declares ordered (ORDERED_VERBS); every call that changes blocks
 * no change; a lookup nothing.
 */
export function fakeServices() {
  return {
    editor: /** @type {any} */ (fakeBinding(Editor, {
      Ordered: () => Promise.resolve(ORDERED_VERBS.slice()),
      Load: (/** @type {string} */ uuid) => Promise.resolve(content(uuid)),
      Restore: (/** @type {string} */ uuid) => Promise.resolve(content(uuid)),
      EnterWysiwyg: (/** @type {string} */ uuid) => Promise.resolve(content(uuid)),
      EnterMarkdown: () => Promise.resolve(''),
      ExportAs: () => Promise.resolve(''),
      Paste: () => Promise.resolve({ result: { outcome: PasteOutcome.OutcomeNothing }, changes: [] }),
      Place: () => Promise.resolve({ result: { outcome: PasteOutcome.OutcomeNothing }, changes: [] }),
      Drop: () => Promise.resolve({ result: { outcome: PasteOutcome.OutcomeNothing }, changes: [] }),
      DetectExtractions: () => Promise.resolve([]),
      DraftPaste: () => Promise.resolve([]),
      ReplaceText: (/** @type {string} */ _uuid, /** @type {any} */ edit) => Promise.resolve({ changes: [change.replaced(edit.blockId, edit.blockId, 'prose')] }),
    })),
    workspace: /** @type {any} */ (fakeBinding(Workspace, {
      NewContainer: (/** @type {string} */ kind) => Promise.resolve({ uuid: 'new-' + kind, kind, name: '', meta: {} }),
      Rename: (/** @type {string} */ uuid, /** @type {string} */ name) => Promise.resolve({ uuid, kind: 'chat', name, meta: {} }),
      OpenTab: (/** @type {string} */ id) => Promise.resolve(pageSession([id])),
      CloseTabs: () => Promise.resolve(pageSession(['after-close'])),
      SetUserIntent: (/** @type {string} */ uuid) => Promise.resolve({ uuid }),
      NewDocumentFromTranscript: () => Promise.resolve(''),
      Mentions: () => Promise.resolve([]),
      FolderTree: () => Promise.resolve([]),
      ChatList: () => Promise.resolve({ id: TreeItem.TreeChats, open: false, groups: [] }),
      BufferList: () => Promise.resolve({ id: TreeItem.TreeBuffers, open: false, buffers: [] }),
      Search: () => Promise.resolve([]),
      Resolve: (/** @type {string} */ uri) => Promise.resolve({ uri, uuid: '', blockId: '', kind: '', title: '' }),
      RunCommand: (/** @type {any} */ inv) => Promise.resolve({ id: 'run-' + inv.cmd, cmd: inv.cmd, status: Status.StatusPending }),
      PageSettings: () => Promise.resolve({ spellcheckEnabled: true, commands: [], assetUrlPrefix: '/ui/assets/' }),
    })),
    notebooks: /** @type {any} */ (fakeBinding(Notebooks, {
      NotebookList: () => Promise.resolve({ shown: false, id: TreeItem.TreeNotebooks, open: false, live: null, notebooks: [] }),
      DiaryList: () => Promise.resolve({ shown: false, id: TreeItem.TreeDiary, open: false, today: '', devices: [] }),
      LiveNote: () => Promise.resolve(''),
      DiaryToday: () => Promise.resolve(''),
      OpenOnTablet: () => Promise.resolve({ outcome: OpenOutcome.OpenOpened, reason: '', message: 'Opened on the tablet' }),
      InkPage: (/** @type {string} */ _uuid, /** @type {string} */ pageID) => Promise.resolve({ pageId: pageID, seq: 0, key: '', page: { strokes: [] }, after: [] }),
    })),
    settings: /** @type {any} */ (fakeBinding(Settings, { Settings: () => Promise.resolve(new SettingsPanel()), SaveSettings: () => Promise.resolve() })),
    desktop: /** @type {any} */ (fakeBinding(Desktop, { ChooseDirectory: () => Promise.resolve('') })),
    library: /** @type {any} */ (fakeBinding(Library, { Move: (/** @type {string} */ uuid) => Promise.resolve({ uuid }) })),
    events: new FakeEvents(),
    /** This object with `editor` as its editor, as ServiceContext.withEditor answers.
     *  @param {any} editor */
    withEditor(editor) { return Object.assign({}, this, { editor }) },
  }
}

/**
 * The host data plane for one container over fakeServices: a real feed, the
 * container's follower model seeded with `blocks`, a real OrderedEditor applying
 * each answer to it (`bound.editor`), and a real DocumentService over that. `uuid` is 'doc-1' and `kind` a note by default; an empty
 * `uuid` opens no model, for a test that opens its own.
 * @param {{uuid?: string, kind?: string, blocks?: Array<{id: string, kind: string, attrs?: Record<string, any>}>}} [opts]
 */
export function documentRig(opts = {}) {
  const uuid = opts.uuid === undefined ? 'doc-1' : opts.uuid
  const services = fakeServices()
  const feed = new ContainerModelFeed()
  const ordered = new OrderedEditor(services.editor, feed)
  const bound = services.withEditor(ordered.editor)
  const documentService = new DocumentService(/** @type {any} */ (bound), ordered)
  const model = /** @type {ContainerModel} */ (uuid ? feed.open(uuid, opts.kind || 'note') : null)
  if (opts.blocks) {
    model.applyLoad({ uuid: uuid, blocks: opts.blocks.map((b) => ({ id: b.id, kind: b.kind, attrs: b.attrs || {} })) })
  }
  return { uuid, services, bound, ordered, feed, documentService, model }
}

/**
 * documentRig and the provider a lens would be handed: `Adapter` is the
 * provider class its mounting wraps the model in (BlockProviderAdapter by
 * default), over the rig's bound services (`bound`).
 * @param {{uuid?: string, kind?: string, Adapter?: new (model: any, documentService: any, services: any) => any, blocks?: Array<{id: string, kind: string, attrs?: Record<string, any>}>}} [opts]
 */
export function providerRig(opts = {}) {
  const rig = documentRig(opts)
  const Adapter = opts.Adapter || BlockProviderAdapter
  const provider = new Adapter(rig.model, rig.documentService, rig.bound)
  return Object.assign({}, rig, { provider })
}
