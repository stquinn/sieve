// surfaces.test.js — P2.B unit tests for the input-surface classes.
// Imports the REAL surface modules (dual-use ES modules). MarkdownSurface is
// exercised end-to-end (happy-dom textarea + fake timers). WysiwygSurface's
// applyContainerChange is exercised as CALL-SHAPE tests against real ProseMirror docs
// (editor-fixture schema) with an injected fake TipTap bundle — these pin the
// undo-history-sacred semantics: tracked insertContentAt at the server's index,
// replace-by-id as a tracked range insert, and addToHistory:false ONLY on the
// token-swap and attrs-update paths. Full TipTap island mounting is exercised
// with a recording fake bundle (the extension list is config, not behavior).

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { EditorState, TextSelection } from '@tiptap/pm/state'
import { DOMParser as PMDOMParser, Schema, Slice } from '@tiptap/pm/model'
import { Editor, Extension as CoreExtension } from '@tiptap/core'
import { StarterKit } from '@tiptap/starter-kit'
import { Markdown } from 'tiptap-markdown'
import TaskList from '@tiptap/extension-task-list'
import TaskItem from '@tiptap/extension-task-item'
import Image from '@tiptap/extension-image'
import { Table, TableRow, TableHeader, TableCell } from '@tiptap/extension-table'
import Link from '@tiptap/extension-link'

// P4.E: WysiwygSurface now imports its app helpers from their OWNING modules (the
// shared TipTap bus is retired). The three side-effect extension modules build
// `Extension.create(...)` at module-eval time, so importing WysiwygSurface would
// throw against the bare test/setup.js vendor bag; the `let`-exported registry
// symbols (getSieveNodes, serializeNode, …) are undefined until app registration.
// We mock those owner modules with vi.mock + per-test vi.mocked overrides. Pure
// helper modules (block-render, block-kinds, render-empty) stay REAL.
// getBlockSelectionRange's default mirrors the pre-P4.E "no block-range" fallback
// (the live PM selection) so the basic feedSelection tests read the same range
// they used to; richness tests override it.
//
// P4.F: the surfaces IMPORT `T` from lens/surfaces/tiptap-vendor.js (the shared
// globalThis.TipTap bag installed by test/setup.js) instead of taking a host.T
// seam. Tests seed the fake vendor members onto that bag (the established P4.E
// pattern — Object.assign(globalThis.TipTap, …), never reassign) and clear them
// after each test so a fake bundle never leaks forward.
vi.mock('../src/static/lens/extensions.js', () => ({
  SelectionHighlight: {}, HighlightMark: {}, HeadingShortcuts: {}, SoftBreakKeys: {},
  AiShortcuts: { configure: () => ({}) },
}))
vi.mock('../src/static/lens/document-editor/block-chrome.js', () => ({
  BlockChrome: {},
  getBlockSelectionRange: vi.fn((view) => {
    const sel = view.state.selection
    return { from: sel.from, to: sel.to, active: !sel.empty, isBlockRange: false, isNodeSelection: !!sel.node }
  }),
}))
vi.mock('../src/static/lens/document-editor/surfaces/ai-target-decoration.js', () => ({ AiTargetDecoration: {} }))
vi.mock('../src/static/lens/document-editor/surfaces/prose-block.js', () => ({ BlockId: {} }))
vi.mock('../src/static/lens/document-editor/surfaces/prose-group.js', () => ({
  ProseGroup: {},
  proseBlockNodes: vi.fn((content) => { const out = []; content.forEach((n) => out.push(n)); return out }),
}))
// Only the two PM-bound entry points are stubbed; the pure half (DEFAULT_POLICY,
// textInputEdit, applyTextEdit, handleSubstitutionGuard — which the markdown
// surface uses for its pair/substitution rules) comes through REAL, so these
// tests exercise the shipped transforms rather than a fake of them.
vi.mock('../src/static/lens/document-editor/interaction-policy.js', async (importOriginal) => ({
  ...(await importOriginal()),
  policyEnterKeydown: vi.fn(() => false),
  buildInteractionPolicyExtension: vi.fn(() => ({})),
}))
vi.mock('../src/static/lens/document-editor/surfaces/sieve-block-extension.js', () => ({
  NativeCodeBlock: null,
  getSieveNodes: vi.fn(() => []),
  getSieveBlockLabel: vi.fn(() => null),
  serializeNode: vi.fn(() => 'ser'),
  sieveBlockAttrs: vi.fn((n) => n.attrs),
  sieveBlockFor: vi.fn(() => ({ mode: 'default' })),
  sieveBlockEntries: vi.fn(() => []),
  rendererFor: vi.fn(() => null),
}))
// Only the two DOM-fold DECISIONS are faked. selectedText comes through REAL —
// what feedSelection reports is what a copy puts on the clipboard, and a stubbed
// reading here would let the two drift without a test noticing.
vi.mock('../src/static/lens/document-editor/block-selection.js', async (importOriginal) => ({
  BlockSelection: Object.assign(Object.create((await importOriginal()).BlockSelection), {
    blockRange: vi.fn(() => null), textInside: vi.fn(() => null),
  }),
}))
vi.mock('../src/static/lens/document-editor/block-sync.js', () => ({
  seedBaseline: vi.fn((triples) => { const m = {}; triples.forEach((t) => { if (t.id) m[t.id] = t.content }); return m }),
  computeBlockSync: vi.fn(() => ({ next: {}, ops: [] })),
  computeOrderOp: vi.fn(() => ({ op: null, next: null })),
}))
// The two PLACEMENT lookups are faked so a test can read the index the surface
// asked for; the block-relative selection pair comes through REAL, because what
// the reorder test pins is the arithmetic that carries a caret across a permute.
vi.mock('../src/static/lens/document-editor/surfaces/block-position.js', async (importOriginal) => ({
  ...(await importOriginal()),
  docPosForBlockIndex: vi.fn(() => 7),
  blockIndexAfter: vi.fn(() => -1),
}))
vi.mock('../src/static/lens/document-editor/paste-context.js', () => ({
  caretInRawTextBlock: vi.fn(() => false),
  caretInTableCell: vi.fn(() => false),
  caretInReadOnlyRegion: vi.fn(() => false),
}))

import { AbstractSurface, SurfaceEvent } from '../src/static/lens/abstract-surface.js'
import { MarkdownSurface } from '../src/static/lens/document-editor/surfaces/markdown-surface.js'
import { WysiwygSurface } from '../src/static/lens/document-editor/surfaces/wysiwyg-surface.js'
import { Feature } from '../src/static/generated/bindings/sieve/sieve/domain/models.js'
import { buildBlocksHTML } from '../src/static/lens/document-editor/surfaces/block-render.js'
import { SieveBlock } from '../src/static/contract/sieve-block.js'
import { getBlockSelectionRange } from '../src/static/lens/document-editor/block-chrome.js'
import { BlockSelection } from '../src/static/lens/document-editor/block-selection.js'
import { computeBlockSync, computeOrderOp } from '../src/static/lens/document-editor/block-sync.js'
import { docPosForBlockIndex, blockIndexAfter } from '../src/static/lens/document-editor/surfaces/block-position.js'
import { caretInRawTextBlock, caretInTableCell, caretInReadOnlyRegion } from '../src/static/lens/document-editor/paste-context.js'
import { ActionMacro } from '../src/static/shell/trigger-providers.js'
import { LensCapability } from '../src/static/contract/lens-capabilities.js'
import { ASSET_DRAG_TYPE } from '../src/static/contract/container-provider.js'
import { policyEnterKeydown } from '../src/static/lens/document-editor/interaction-policy.js'
import { schema as fxSchema, build, docWithCaret, docWithCaretAt, docWithRange, docWithNodeSelection } from './helpers/editor-fixture.js'
// The REAL token rule: the chips pair against the surface's flat text with it,
// so a test asserting they agree must ask the same question they do.
import { MentionTokens } from '../src/static/renderers/mention-tokens.js'

// The trigger providers the surface builds are the REAL ones, recorded at
// construction: which of them a mount registers is what #mountTriggerPicker
// decides, and the only way to see that decision is to watch the constructions.
const triggerSpy = vi.hoisted(() => ({ /** @type {any[]} */ slash: [], /** @type {any[]} */ mention: [] }))
vi.mock('../src/static/shell/trigger-providers.js', async (importOriginal) => {
  const actual = /** @type {any} */ (await importOriginal())
  return Object.assign({}, actual, {
    SlashCommandProvider: class extends actual.SlashCommandProvider {
      constructor(commands, inScope) { super(commands, inScope); triggerSpy.slash.push({ commands, inScope }) }
    },
    MentionProvider: class extends actual.MentionProvider {
      constructor(source, onAccept, options) {
        super(source, onAccept, options)
        triggerSpy.mention.push({ source })
      }
    },
  })
})

afterEach(() => { vi.useRealTimers() })

// The shared vendor bag (installed by test/setup.js; lens/surfaces/tiptap-vendor.js's `T`
// is the same object). Seed fake vendor members onto it; clear them after each
// test so a fake TipTap bundle from one test never leaks into the next.
const VENDOR = /** @type {any} */ (globalThis).TipTap
function seedVendor(members) { Object.assign(VENDOR, members) }
afterEach(() => { for (const k of Object.keys(VENDOR)) delete VENDOR[k] })

// The app-helper module mocks are shared across tests: clear call history AND
// re-establish default implementations before each test, so a per-test
// vi.mocked(...).mockReturnValue override (feedSelection richness / caret-in-raw)
// never leaks forward and `toHaveBeenCalledTimes` counts only this test's calls.
beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(getBlockSelectionRange).mockImplementation((view) => {
    const sel = view.state.selection
    return { from: sel.from, to: sel.to, active: !sel.empty, isBlockRange: false, isNodeSelection: !!sel.node }
  })
  vi.mocked(BlockSelection.blockRange).mockReturnValue(null)
  vi.mocked(docPosForBlockIndex).mockReturnValue(7)
  vi.mocked(blockIndexAfter).mockReturnValue(-1)
  vi.mocked(computeBlockSync).mockReturnValue({ next: {}, ops: [] })
  vi.mocked(caretInRawTextBlock).mockReturnValue(false)
  vi.mocked(caretInTableCell).mockReturnValue(false)
  vi.mocked(caretInReadOnlyRegion).mockReturnValue(false)
})

// ── MarkdownSurface ───────────────────────────────────────────────────────────

// A fake host (the parent editor): the markdown surface calls its public API
// directly — onSurfaceEvent / setRawContent / reload.
function mdHost(overrides = {}) {
  return Object.assign({
    setRawContent: vi.fn(),
    reload: vi.fn(() => Promise.resolve()),
    onSurfaceEvent: vi.fn(),
  }, overrides)
}

/** A container stub: `blocks` maps id → {id, kind, attrs, text?}, in `order`. */
function containerOf(order, blocks) {
  return { getOrder: () => order, getBlock: (id) => blocks[id] || null }
}

function mountMd(content = 'seed body', host = mdHost()) {
  const root = document.createElement('div')
  document.body.appendChild(root)
  const s = new MarkdownSurface(host)
  s.mount(root, content)
  return { s, root, host, textarea: root.querySelector('textarea.markdown-editor') }
}

function typeInto(textarea, value) {
  textarea.value = value
  textarea.dispatchEvent(new Event('input', { bubbles: true }))
}

describe('MarkdownSurface (P2.B)', () => {
  it('is an AbstractSurface with mode markdown and null editorPane', () => {
    const s = new MarkdownSurface(mdHost())
    expect(s).toBeInstanceOf(AbstractSurface)
    expect(s.mode).toBe('markdown')
    expect(s.editorPane).toBeNull()
  })

  it('mount builds gutter + textarea under the root and seeds body', () => {
    const { s, root, textarea } = mountMd('hello world')
    expect(root.querySelector('.markdown-gutter')).toBeTruthy()
    expect(textarea).toBeTruthy()
    expect(textarea.value).toBe('hello world')
    expect(s.body).toBe('hello world')
  })

  it('stats() derives chars/lines/blockCount from its OWN body (surface owns the read, P4.D)', () => {
    const { s } = mountMd('line one\nline two\nline three')
    expect(s.stats()).toEqual({ chars: 28, lines: 3, blockCount: 3 })
    const { s: empty } = mountMd('')
    expect(empty.stats()).toEqual({ chars: 0, lines: 0, blockCount: 0 })
  })

  it('input debounces 500ms then submits ONE domain setRawContent; body updates immediately', () => {
    vi.useFakeTimers()
    const { s, host, textarea } = mountMd('a')
    typeInto(textarea, 'ab')
    expect(s.body).toBe('ab')            // body tracks the keystroke
    expect(host.setRawContent).not.toHaveBeenCalled()
    vi.advanceTimersByTime(499)
    expect(host.setRawContent).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1)
    expect(host.setRawContent).toHaveBeenCalledTimes(1)
    // Domain-shaped: the raw markdown only — NO wire envelope, NO uuid.
    expect(host.setRawContent).toHaveBeenCalledWith('ab')
  })

  it('input notifies the producer-named doc-changed event (no consumer knowledge)', () => {
    const { host, textarea } = mountMd('a')
    typeInto(textarea, 'ab')
    expect(host.onSurfaceEvent).toHaveBeenCalledWith(SurfaceEvent.DOC_CHANGED)
    expect(Object.isFrozen(SurfaceEvent.DOC_CHANGED)).toBe(true)
  })

  it('flushPending cancels the timer and submits immediately; idle flush is a no-op', () => {
    vi.useFakeTimers()
    const { s, host, textarea } = mountMd('a')
    s.flushPending()                      // idle → nothing
    expect(host.setRawContent).not.toHaveBeenCalled()
    typeInto(textarea, 'abc')
    s.flushPending()                      // pending → immediate submit
    expect(host.setRawContent).toHaveBeenCalledTimes(1)
    expect(host.setRawContent).toHaveBeenCalledWith('abc')
    vi.advanceTimersByTime(1000)          // timer cancelled → no double-submit
    expect(host.setRawContent).toHaveBeenCalledTimes(1)
  })

  it('the FIRST cue only records what the container holds — the load is already in the buffer', () => {
    const { s, host } = mountMd('hello')
    s.applyContainerChange({ blockIds: ['a'], orderChanged: true },
      containerOf(['a'], { a: { id: 'a', kind: 'code', attrs: {}, text: '```js\nseeded\n```' } }))
    expect(s.body).toBe('hello')
    expect(host.setRawContent).not.toHaveBeenCalled()
  })

  it('a block ARRIVING appends its serialized form to the buffer and hands the buffer over', () => {
    // A dialog insert while the user is in markdown mode. The buffer is what gets
    // saved and what a flip back re-parses, so a block that reached only Go's tree
    // would be lost by both.
    const { s, host, textarea } = mountMd('hello')
    s.applyContainerChange({ blockIds: [], orderChanged: false }, containerOf([], {}))
    s.applyContainerChange({ blockIds: ['c1'], orderChanged: true },
      containerOf(['c1'], { c1: { id: 'c1', kind: 'code', attrs: {}, text: '```js\ncode\n```' } }))
    expect(s.body).toBe('hello\n\n```js\ncode\n```\n')
    expect(textarea.value).toBe(s.body)
    expect(host.setRawContent).toHaveBeenCalledWith(s.body)
  })

  it('appends a block ONCE, however many times its cue names it', () => {
    const { s, host } = mountMd('hello')
    s.applyContainerChange({ blockIds: [], orderChanged: false }, containerOf([], {}))
    const held = containerOf(['c1'], { c1: { id: 'c1', kind: 'code', attrs: {}, text: 'FENCE' } })
    s.applyContainerChange({ blockIds: ['c1'], orderChanged: true }, held)
    s.applyContainerChange({ blockIds: ['c1'], orderChanged: false }, held)
    expect(s.body).toBe('hello\n\nFENCE\n')
    expect(host.setRawContent).toHaveBeenCalledTimes(1)
  })

  it('a block LEAVING asks the host to reload — a verbatim buffer cannot express a removal', () => {
    const { s, host } = mountMd('x')
    s.applyContainerChange({ blockIds: [], orderChanged: false },
      containerOf(['a'], { a: { id: 'a', kind: 'code', attrs: {} } }))
    s.applyContainerChange({ blockIds: ['a'], orderChanged: true }, containerOf([], {}))
    expect(host.reload).toHaveBeenCalledTimes(1)
    expect(host.setRawContent).not.toHaveBeenCalled()
  })

  it('an attrs change has no raw-markdown representation and is correctly ignored', () => {
    const { s, host } = mountMd('x')
    const held = containerOf(['a'], { a: { id: 'a', kind: 'code', attrs: { status: 'PENDING' } } })
    s.applyContainerChange({ blockIds: [], orderChanged: false }, held)
    s.applyContainerChange({ blockIds: ['a'], orderChanged: false }, held)
    expect(host.setRawContent).not.toHaveBeenCalled()
    expect(host.reload).not.toHaveBeenCalled()
  })

  it('unmount removes the DOM and kills a pending debounce', () => {
    vi.useFakeTimers()
    const { s, root, host, textarea } = mountMd('a')
    typeInto(textarea, 'ab')
    s.unmount()
    expect(root.children.length).toBe(0)
    vi.advanceTimersByTime(1000)
    expect(host.setRawContent).not.toHaveBeenCalled()
  })

  it('handles NO app-level chords: Mod+S / Mod+Alt+J bubble out untouched', () => {
    // App-level chords are owned by the native menu — the surface must not
    // consume the keys.
    const { textarea } = mountMd('a')
    const modS = new KeyboardEvent('keydown', { key: 's', ctrlKey: true, bubbles: true, cancelable: true })
    textarea.dispatchEvent(modS)
    expect(modS.defaultPrevented).toBe(false)
    const modAltJ = new KeyboardEvent('keydown', { key: 'j', ctrlKey: true, altKey: true, bubbles: true, cancelable: true })
    textarea.dispatchEvent(modAltJ)
    expect(modAltJ.defaultPrevented).toBe(false)
  })

  it('replaceBody swaps the buffer + textarea (softReload path)', () => {
    const { s, textarea } = mountMd('old')
    s.replaceBody('fresh from disk')
    expect(s.body).toBe('fresh from disk')
    expect(textarea.value).toBe('fresh from disk')
  })

  it('feedSelection reports a none descriptor (opaque buffer, no block model) — the document target', () => {
    const s = new MarkdownSurface(mdHost())
    expect(s.feedSelection()).toEqual({
      selectionType: 'none', caret: null, range: null, selectedText: null,
      blockId: null, blockIds: [], blockKind: null, ref: null, blockCursor: null,
      // P3.C: markdown mode with no textarea selection → the document target.
      target: { kind: 'document', ref: 'doc', range: null, label: 'Document' },
    })
  })
})

// ── WysiwygSurface: the container cue's placement (undo-history sacred) ───────

// A fake host (the parent editor): the wysiwyg surface calls its public API
// directly — onSurfaceEvent / flushSave, the insert-ANCHOR family, its paste,
// the editor its lens host carries, and the container `provider` it reads.
// `uuid` is read by the surface constructor; TestWysiwygSurface overrides it
// per call.
function wyHost(overrides = {}) {
  return Object.assign({
    // The container, read: the model the surface paints and states order against.
    provider: {
      mergeOrder: vi.fn((/** @type {string[]} */ order) => ({ held: true, order })),
      subscribe: vi.fn(),
      unsubscribe: vi.fn(),
      getUuid: () => 'doc-1',
      getKind: () => 'note',
      getOrder: vi.fn(() => []),
      getBlock: vi.fn(() => null),
    },
    // The editor the lens host carries: every block op the surface's sync makes
    // leaves through its ApplyOp, on the provider's container.
    lensHost: { editor: { ApplyOp: vi.fn(() => Promise.resolve()) } },
    // The lens's paste: the four paste kinds leave through it.
    canPaste: true,
    paste: vi.fn(() => Promise.resolve({ outcome: 'none' })),
    flushSave: vi.fn(),
    // The insert ANCHOR family: a surface names the block a new one should follow,
    // never a position. issue #33: paste/drop PEEK (side-effect-free) and consume
    // the empty-paragraph anchor only on a confirmed match.
    insertAnchorForBlock: vi.fn(() => null),
    peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: null, anchor: null })),
    peekInsertAnchorAt: vi.fn(() => ({ afterBlockId: null, anchor: null })),
    consumeInsertAnchor: vi.fn(),
    onSurfaceEvent: vi.fn(),
    // The lens's published spec, which the surface reads to compose the `{`
    // picker. A note mount's answer: everything but `/`, which it is handed no
    // command service for.
    getCapabilities: () => NOTE_CAPS,
    // The base lens claims no key at all; a mount that claims one says so here.
    claimKey: () => false,
    uuid: 'doc-1',
  }, overrides)
}

/** The ops a surface's sync sent through its host's editor, in order. @param {any} host */
const sent = (host) => host.lensHost.editor.ApplyOp.mock.calls.map((/** @type {any[]} */ c) => c[1])

/** What a NOTE mount publishes: a block-capable container, a mention service and
 *  no command service. The arrangement `macrosFor` must leave untouched. */
const NOTE_CAPS = Object.freeze({ markdown: true, mentions: true, commands: false, blocks: true })

/** What a COMPOSER mount publishes: a draft mints no blocks, and `/` is its own. */
const COMPOSER_CAPS = Object.freeze({ markdown: true, mentions: true, commands: true, blocks: false })

/** A host that edits no blocks: its lens pastes nothing and its host carries no editor, so nothing pastes into it as blocks. */
function wyBlocklessHost(overrides = {}) {
  return wyHost(Object.assign({
    canPaste: false,
    paste: undefined,
    lensHost: { editor: null },
    provider: {
      subscribe: vi.fn(), unsubscribe: vi.fn(),
      getUuid: () => 'text-1', getKind: () => 'code',
      getOrder: () => [], getBlock: () => null,
      setContents: vi.fn(),
    },
    uuid: 'text-1',
  }, overrides))
}

// A recorded fake editor over a REAL ProseMirror EditorState, so doc scans,
// setNodeMarkup, and addToHistory metas are the real thing while commands are
// recorded call-shapes.
function fakeEditorOver(schema, docNodes, caretAt) {
  const doc = schema.nodes.doc.create(null, docNodes)
  let state = EditorState.create({ schema, doc })
  if (caretAt != null) state = state.apply(state.tr.setSelection(TextSelection.create(doc, caretAt)))
  const dom = document.createElement('div')
  const calls = []
  const dispatched = []
  return {
    calls,
    dispatched,
    state,
    schema,
    storage: { markdown: { parser: { parse: (t) => '<p>' + t + '</p>' } } },
    view: { dom, dispatch: (tr) => { dispatched.push(tr); calls.push(['dispatch']) } },
    commands: {
      insertContentAt: (pos, content) => { calls.push(['insertContentAt', pos, content]); return true },
      focus: () => { calls.push(['focus']); return true },
      setTextSelection: (pos) => { calls.push(['setTextSelection', pos]); return true },
      command: (fn) => { const tr = state.tr; fn({ tr, state }); dispatched.push(tr); return true },
    },
    chain: () => {
      const c = {
        focus: () => c, setTextSelection: () => c, run: () => {},
        insertContentAt: (pos, content) => { calls.push(['insertContentAt', pos, content]); return c },
        command: (fn) => { fn({ tr: state.tr, state }); return c },
      }
      return c
    },
  }
}

// A surface whose live editor is injected (the mount path builds the real island
// in-app; these tests pin the applyContainerChange contract on the instance). The uuid is
// merged into the host (the surface reads host.uuid, P4.F) so the ('doc-1', host,
// ed) call shape is preserved.
class TestWysiwygSurface extends WysiwygSurface {
  constructor(uuid, host, editor) { super(Object.assign(host, { uuid })); this._ed = editor }
  get editorPane() { return this._ed }
}

describe('WysiwygSurface.applyContainerChange (placement, undo-sacred)', () => {
  // The render pipeline (#blockToNodes) reads ProseMirrorDOMParser off the
  // imported `T` (the shared vendor bag) — seed it: the ONE vendor member the
  // placement path needs.
  beforeEach(() => {
    vi.useFakeTimers() // deferred focus/scroll callbacks never run
    seedVendor({ ProseMirrorDOMParser: PMDOMParser })
  })

  /**
   * A surface already past its bootstrap paint, so the cues below are DELTAS.
   * The paint's own transaction is cleared off the recorder — it is the load
   * semantics, pinned separately, and would otherwise be counted as placement.
   */
  function painted(ed, host = wyHost()) {
    const s = new TestWysiwygSurface('doc-1', host, ed)
    s.paintContainer(containerOf([], {}))
    ed.dispatched.length = 0
    ed.calls.length = 0
    return s
  }

  const cue = (blockIds, orderChanged = false, replaced = []) => ({ blockIds, orderChanged, replaced })

  it('a block the doc does not hold is PLACED at its container index, TRACKED', () => {
    const ed = fakeEditorOver(fxSchema, [build.p('one', 'b1')])
    const s = painted(ed)
    s.applyContainerChange(cue(['srv-1']), containerOf(['b1', 'srv-1'], {
      b1: { id: 'b1', kind: 'prose', attrs: { id: 'b1', content: 'one' } },
      'srv-1': { id: 'srv-1', kind: 'prose', attrs: { id: 'srv-1', content: 'Hello' } },
    }))
    expect(docPosForBlockIndex).toHaveBeenCalledWith(ed.state.doc, 1)
    const ins = ed.calls.find((c) => c[0] === 'insertContentAt')
    expect(ins).toBeTruthy()
    expect(ins[1]).toBe(7)                    // the container's index, mapped — never a JS-chosen pos
    expect(ins[2].length).toBeGreaterThan(0)  // the server's node content
    expect(ed.dispatched.length).toBe(0)      // NO raw transaction — tracked command only
  })

  it('a block the doc ALREADY holds is never re-placed — the lens drew it', () => {
    // A prose block the user typed: the lens named it, Go echoed it back. There
    // is nothing to insert, and inserting would duplicate the paragraph.
    const ed = fakeEditorOver(fxSchema, [build.p('one', 'srv-3')])
    const s = painted(ed)
    s.applyContainerChange(cue(['srv-3']), containerOf(['srv-3'], {
      'srv-3': { id: 'srv-3', kind: 'prose', attrs: { id: 'srv-3', content: 'one' } },
    }))
    expect(ed.calls.find((c) => c[0] === 'insertContentAt')).toBeUndefined()
    expect(ed.dispatched.length).toBe(0)
  })

  it("a prose block the doc holds is NOT repainted — the lens owns its own text", () => {
    const ed = fakeEditorOver(fxSchema, [build.p('typed so far', 'p1')])
    const s = painted(ed)
    s.applyContainerChange(cue(['p1']), containerOf(['p1'], {
      p1: { id: 'p1', kind: 'prose', attrs: { id: 'p1', content: 'what Go last heard' } },
    }))
    expect(ed.dispatched.length).toBe(0)
    expect(ed.calls.find((c) => c[0] === 'insertContentAt')).toBeUndefined()
  })

  // The skip above is about text the lens is legitimately AHEAD of Go on. A
  // REPLACED block is the other case entirely: Go executed the rewrite — a
  // spelling correction the user asked for — so its text is the authoritative
  // one, and prose is placed by id like every other kind.
  it('a prose block the container REPLACED is placed by id — TRACKED, so the rewrite is undoable', () => {
    const held = build.p('teh cat', 'p1')
    const ed = fakeEditorOver(fxSchema, [held])
    const s = painted(ed)
    s.applyContainerChange(cue(['p1'], false, ['p1']), containerOf(['p1'], {
      p1: { id: 'p1', kind: 'prose', attrs: { id: 'p1', content: 'the cat' } },
    }))
    const ins = ed.calls.find((c) => c[0] === 'insertContentAt')
    expect(ins).toBeTruthy()
    expect(ins[1]).toEqual({ from: 0, to: held.nodeSize }) // replace-by-id range
    expect(JSON.stringify(ins[2])).toContain('the cat')    // the server's content, not the doc's
    expect(ed.dispatched.length).toBe(0)                   // tracked command, never addToHistory:false
  })

  // A reference declaring a `rel` is a QUESTION ELEMENT — the role stamp a
  // composer gesture mints — and no surface paints one: it belongs to the
  // question some block IS, not to the text being written. A document's own
  // references carry an EMPTY `rel`, so they stay body and place like the kinds
  // above.
  it('a reference declaring a rel is NOT painted — it is a question element, not body', () => {
    const ed = fakeEditorOver(fxSchema, [build.p('one', 'b1')])
    const s = painted(ed)
    s.applyContainerChange(cue(['att-1'], true), containerOf(['b1', 'att-1'], {
      'att-1': {
        id: 'att-1',
        kind: 'reference',
        attrs: { id: 'att-1', uri: 'sieve://other', rel: 'attach', cache: { title: 'Auth Design' } },
      },
    }))
    expect(ed.calls.find((c) => c[0] === 'insertContentAt')).toBeUndefined()
    expect(ed.dispatched.length).toBe(0)
  })

  // A reference that declares how it is drawn is a block of the text whatever
  // its rel: a quote in a draft is placed, refreshed and removed like any block.
  it.each([
    ['a rel and no displayAs is not body: its change is skipped', { rel: 'target' }, 0],
    ['a rel and a displayAs is body: its change is refreshed', { rel: 'target', displayAs: 'quote' }, 1],
    ['no rel is body: its change is refreshed', {}, 1],
  ])('a reference with %s', (_name, attrs, refreshed) => {
    const ed = fakeEditorOver(fxSchema, [build.reference('q-1'), build.p('after', 'b1')])
    const s = painted(ed)
    s.applyContainerChange(cue(['q-1']), containerOf(['q-1', 'b1'], {
      'q-1': { id: 'q-1', kind: 'reference', attrs: Object.assign({ id: 'q-1', uri: 'sieve://other/x', ref: 'r-1' }, attrs) },
    }))
    expect(ed.dispatched.length).toBe(refreshed)
  })

  it('a block is placed at its index among the BODY blocks — a question element it does not hold is not counted', () => {
    const ed = fakeEditorOver(fxSchema, [build.p('one', 'b1')])
    const s = painted(ed)
    s.applyContainerChange(cue(['srv-1']), containerOf(['att-1', 'b1', 'srv-1'], {
      'att-1': { id: 'att-1', kind: 'reference', attrs: { id: 'att-1', uri: 'sieve://other', rel: 'attach' } },
      b1: { id: 'b1', kind: 'prose', attrs: { id: 'b1', content: 'one' } },
      'srv-1': { id: 'srv-1', kind: 'prose', attrs: { id: 'srv-1', content: 'Hello' } },
    }))
    expect(docPosForBlockIndex).toHaveBeenCalledWith(ed.state.doc, 1)
  })

  it('a block whose KIND changed is replaced by id — TRACKED, so a transform is undoable', () => {
    const first = build.sieveCode('blk-1')
    const ed = fakeEditorOver(fxSchema, [first, build.p('second', 'keep-1')])
    const s = painted(ed)
    s.applyContainerChange(cue(['blk-1']), containerOf(['blk-1', 'keep-1'], {
      'blk-1': { id: 'blk-1', kind: 'prose', attrs: { id: 'blk-1', content: 'Replaced' } },
    }))
    const ins = ed.calls.find((c) => c[0] === 'insertContentAt')
    expect(ins).toBeTruthy()
    expect(ins[1]).toEqual({ from: 0, to: first.nodeSize }) // replace-by-id range
    expect(ed.dispatched.length).toBe(0)                    // tracked command, no raw tr
  })

  it("a block that LEFT the container is removed UNTRACKED — it is not this user's edit", () => {
    const gone = build.sieveCode('blk-1')
    const ed = fakeEditorOver(fxSchema, [gone, build.p('second', 'keep-1')])
    const s = painted(ed)
    s.applyContainerChange(cue(['blk-1'], true), containerOf(['keep-1'], {
      'keep-1': { id: 'keep-1', kind: 'prose', attrs: { id: 'keep-1' } },
    }))
    expect(ed.dispatched.length).toBeGreaterThan(0)
    expect(ed.dispatched[0].getMeta('addToHistory')).toBe(false)
    expect(ed.dispatched[0].doc.childCount).toBe(1)
  })

  // A reorder is a permute of the doc's children, expressed as a whole-document
  // replace — and a whole-document replace maps every position to a boundary. So
  // the selection is read BLOCK-RELATIVELY and put back in the same transaction,
  // or the caret leaves the block the user is typing in on every reorder cue.
  it.each([
    ['a top-level block', () => [build.p('alpha', 'b1'), build.p('bravo', 'b2')], 11, 4],
    ['a block\'s own nested content', () => [build.p('alpha', 'b1'), build.blockquote('b2')], 12, 5],
    ['the id-less trailing paragraph, where PM\'s own mapping stands',
      () => [build.p('alpha', 'b1'), build.p('bravo', 'b2'), build.p()], 15, null],
  ])('a reorder carries the caret in %s, untracked and in ONE transaction', (_name, nodes, caretAt, head) => {
    seedVendor({ TextSelection })
    const ed = fakeEditorOver(fxSchema, nodes(), caretAt)
    const s = painted(ed)
    s.applyContainerChange(cue([], true), containerOf(['b2', 'b1'], {
      b1: { id: 'b1', kind: 'prose', attrs: { id: 'b1' } },
      b2: { id: 'b2', kind: 'prose', attrs: { id: 'b2' } },
    }))
    expect(ed.dispatched).toHaveLength(1)
    const tr = ed.dispatched[0]
    expect(tr.getMeta('addToHistory')).toBe(false)
    expect(tr.doc.child(0).attrs.id).toBe('b2')
    expect(tr.selectionSet).toBe(head !== null)
    if (head !== null) expect(tr.selection.head).toBe(head)
  })

  it('a reorder never bumps the scroll counter — the reader is not moved', () => {
    seedVendor({ TextSelection })
    const ed = fakeEditorOver(fxSchema, [build.p('alpha', 'b1'), build.p('bravo', 'b2')], 11)
    const s = painted(ed)
    s.applyContainerChange(cue([], true), containerOf(['b2', 'b1'], {
      b1: { id: 'b1', kind: 'prose', attrs: { id: 'b1' } },
      b2: { id: 'b2', kind: 'prose', attrs: { id: 'b2' } },
    }))
    expect(ed.dispatched[0].scrolledIntoView).toBe(false)
  })

  it('an attrs change on a structured block is setNodeMarkup by id, addToHistory:false', () => {
    const ed = fakeEditorOver(fxSchema, [build.sieveCode('blk-1'), build.p('txt', 'p1')])
    const s = painted(ed)
    s.applyContainerChange(cue(['blk-1']), containerOf(['blk-1', 'p1'], {
      'blk-1': { id: 'blk-1', kind: 'code', attrs: { id: 'blk-1', ref: 'r-9' } },
    }))
    expect(ed.dispatched.length).toBe(1)
    const tr = ed.dispatched[0]
    expect(tr.getMeta('addToHistory')).toBe(false)
    expect(tr.doc.child(0).attrs.ref).toBe('r-9')
  })

  it('a cue naming a block NEITHER side holds does nothing at all', () => {
    const ed = fakeEditorOver(fxSchema, [build.p('first', 'a')])
    const s = painted(ed)
    s.applyContainerChange(cue(['nope']), containerOf(['a'], { a: { id: 'a', kind: 'prose', attrs: {} } }))
    expect(ed.calls.find((c) => c[0] === 'insertContentAt')).toBeUndefined()
    expect(ed.dispatched.length).toBe(0)
  })

  it('a cue without a live editor is a safe no-op', () => {
    const s = new TestWysiwygSurface('doc-1', wyHost(), null)
    expect(() => s.applyContainerChange(cue(['x']), containerOf([], {}))).not.toThrow()
  })

  it('the FIRST cue paints the whole container — bootstrap is just the first cue', () => {
    const ed = fakeEditorOver(fxSchema, [build.p('stale', 'old')])
    const s = new TestWysiwygSurface('doc-1', wyHost(), ed) // never painted
    s.applyContainerChange(cue(['n1'], true), containerOf(['n1'], {
      n1: { id: 'n1', kind: 'prose', attrs: { id: 'n1', content: 'fresh' } },
    }))
    // One whole-document replace, non-undoable — the load semantics, and the ONE
    // place they are legitimate.
    expect(ed.dispatched.length).toBe(1)
    expect(ed.dispatched[0].getMeta('addToHistory')).toBe(false)
  })

  it('re-orders the doc to match the container, UNTRACKED, only when the sets already agree', () => {
    const ed = fakeEditorOver(fxSchema, [build.p('one', 'b1'), build.p('two', 'b2')])
    const s = painted(ed)
    const held = {
      b1: { id: 'b1', kind: 'prose', attrs: {} },
      b2: { id: 'b2', kind: 'prose', attrs: {} },
    }
    s.applyContainerChange(cue([], true), containerOf(['b2', 'b1'], held))
    expect(ed.dispatched.length).toBe(1)
    expect(ed.dispatched[0].getMeta('addToHistory')).toBe(false)
    expect(ed.dispatched[0].doc.child(0).attrs.id).toBe('b2')
  })

  it('leaves the order alone while the doc holds something the container does not', () => {
    // A create still in flight, or the trailing editing surface: the two lists
    // describe different things, and reordering against the shorter one would
    // move a block past something the container cannot see.
    const ed = fakeEditorOver(fxSchema, [build.p('one', 'b1'), build.p('pending', '')])
    const s = painted(ed)
    s.applyContainerChange(cue([], true), containerOf(['b1', 'b2'], {
      b1: { id: 'b1', kind: 'prose', attrs: {} },
      b2: { id: 'b2', kind: 'prose', attrs: {} },
    }))
    expect(ed.dispatched.length).toBe(0)
  })

  it('says nothing when the doc is already in the container order', () => {
    const ed = fakeEditorOver(fxSchema, [build.p('one', 'b1'), build.p('two', 'b2')])
    const s = painted(ed)
    s.applyContainerChange(cue([], true), containerOf(['b1', 'b2'], {
      b1: { id: 'b1', kind: 'prose', attrs: {} },
      b2: { id: 'b2', kind: 'prose', attrs: {} },
    }))
    expect(ed.dispatched.length).toBe(0)
  })
})

// ── WysiwygSurface: mount / debounce / flushPending with a recording bundle ──

function mountBundle(state) {
  // `extend` returns the same stub so an extended-then-configured extension
  // (Image, whose src attribute is re-rendered) reads like every other one here.
  const ext = { configure: () => ({}), extend: () => ext, name: 'ext' }
  let lastEditor = null
  const T = {
    Node: { create: (cfg) => cfg },
    Extension: { create: (cfg) => cfg },
    Plugin: function (cfg) { this.cfg = cfg },
    // A real PluginKey reads its plugin's own state out of the editor state; this
    // one reads the slot its name gives it, which is the same relationship — and
    // is what lets a test stage what a decoration set is holding.
    PluginKey: function (name) { this.name = name; this.getState = (s) => (s && s[name]) || null },
    DecorationSet: { empty: [], create: () => [] },
    Decoration: { node: () => ({}), inline: () => ({}) },
    StarterKit: ext, Placeholder: ext, Link: ext, Table: ext, Image: ext, Markdown: ext,
    AiShortcuts: ext, TaskItem: ext,
    TableRow: {}, TableHeader: {}, TableCell: {}, TaskList: {},
    BlockChrome: {}, AiTargetDecoration: {},
    HighlightMark: {}, SelectionHighlight: {}, BlockId: {},
    buildInteractionPolicyExtension: () => ({}),
    getSieveNodes: () => [],
    serializeNode: () => 'ser',
    sieveBlockAttrs: (n) => n.attrs,
    seedBaseline: (triples) => { const m = {}; triples.forEach((t) => { if (t.id) m[t.id] = t.content }); return m },
    computeBlockSync: vi.fn(() => ({ next: {}, ops: [{ type: 'update-block', blockId: 'b1' }] })),
    Editor: function (opts) {
      lastEditor = this
      this.options = opts
      this.state = state
      this.schema = state.schema
      // No clipboardTextParser answers someProp, so a text replay takes pasteText.
      this.view = {
        dom: document.createElement('div'), dispatch: vi.fn(), state: state,
        someProp: vi.fn(() => undefined), pasteHTML: vi.fn(), pasteText: vi.fn(),
      }
      this.storage = { markdown: { parser: { parse: (t) => t } } }
      // The event seam a real Editor carries: the surface's trigger picker
      // subscribes to `update`/`blur` through it on every mount.
      this.handlers = {}
      this.on = (event, fn) => { (this.handlers[event] = this.handlers[event] || []).push(fn) }
      this.off = (event, fn) => {
        this.handlers[event] = (this.handlers[event] || []).filter((h) => h !== fn)
      }
      this.commands = { insertContentAt: vi.fn(), insertContent: vi.fn(), focus: vi.fn(), scrollIntoView: vi.fn() }
      this.destroyed = false
      this.destroy = () => { this.destroyed = true }
      if (opts.onCreate) opts.onCreate()
    },
  }
  return { T, editor: () => lastEditor }
}

describe('WysiwygSurface mount lifecycle (P2.B, recording bundle)', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    // These mounts hold a single block b1; the debounced sync emits its update-block
    // op (the recording bundle's old computeBlockSync default, now the mocked import).
    vi.mocked(computeBlockSync).mockReturnValue({ next: {}, ops: [{ type: 'update-block', blockId: 'b1' }] })
    // Order is quiet unless a test says otherwise — reset so one test's reorder
    // cannot leak a set-order into the next.
    vi.mocked(computeOrderOp).mockReturnValue({ op: null, next: null })
  })

  function mountWy(host = wyHost(), blocks = [build.p('one', 'b1')]) {
    const doc = fxSchema.nodes.doc.create(null, blocks)
    const state = EditorState.create({ schema: fxSchema, doc })
    const { T, editor } = mountBundle(state)
    seedVendor(T) // the surface imports T from the vendor bag (P4.F) — seed the fake bundle
    const s = new WysiwygSurface(host)
    const root = document.createElement('div')
    document.body.appendChild(root)
    s.mount(root, null)
    return { s, root, host, T, ed: editor() }
  }

  // WHOSE PER-BLOCK MARKS THIS SURFACE DRAWS. Marks arrive for every
  // switched-on producer; spelling is drawn as decorations, find is drawn from
  // its whole result (note-find.test.js), and anything else is dropped.
  describe('the marks this mount draws', () => {
    const mark = { locator: 'content', quote: 'teh', occurrence: 0, grain: 'word', class: 'prose', suggestions: [] }

    it.each([
      ['spelling squiggles', Feature.FeatureSpellCheck, 1],
      ['find, drawn from its whole result instead', Feature.FeatureFind, 0],
      ['a producer nothing here can draw', 'nonesuch', 0],
    ])('%s → %i dispatch', (_name, feature, dispatches) => {
      const { s, ed } = mountWy()
      s.setTextMarks(feature, 'b1', [mark])
      expect(ed.view.dispatch).toHaveBeenCalledTimes(dispatches)
    })

    // AND WHAT IT ADVERTISES IS WHAT IT DECORATES. The selection descriptor
    // carries the marks under the caret, each stamped with the feature that drew
    // it, and a consumer filters. The plugin state is staged directly: which
    // marks resolve where is spell-marks.test.js's business.
    /** @param {string} blockId */
    const held = (blockId) => ({
      hits: [{ blockId: blockId, mark: mark, ranges: [{ from: 1, to: 4 }] }],
    })

    it('advertises the spelling marks under the caret, each stamped with its feature', () => {
      const { s, ed } = mountWy()
      ed.state.sieveSpellDecoration = held('b1')
      expect(s.feedSelection().textMarks).toEqual([Object.assign({ blockId: 'b1', feature: Feature.FeatureSpellCheck }, mark)])
    })

    it('advertises none where no set is drawing anything under the caret', () => {
      const { s } = mountWy()
      expect(s.feedSelection().textMarks).toEqual([])
    })
  })

  // THE TRIGGERS ONE MOUNT ANSWERS TO (#118). `{` is unconditional; `@` and `/`
  // are each registered only for a mount actually handed the service behind them.
  describe('the trigger picker this mount builds', () => {
    beforeEach(() => { triggerSpy.slash.length = 0; triggerSpy.mention.length = 0 })

    it('registers neither `@` nor `/` for a mount handed neither service', () => {
      mountWy()
      expect(triggerSpy.mention).toEqual([])
      expect(triggerSpy.slash).toEqual([])
    })

    it('registers `@` against the mention service it was handed', () => {
      const mentionService = { search: () => Promise.resolve([]) }
      mountWy(wyHost({ mentionService }))
      expect(triggerSpy.mention.map((m) => m.source)).toEqual([mentionService])
      expect(triggerSpy.slash).toEqual([])
    })

    it('registers `/` against the command service it was handed, scoped by a predicate', () => {
      const commandService = { list: () => [] }
      mountWy(wyHost({ commandService, getCapabilities: () => COMPOSER_CAPS }))
      expect(triggerSpy.slash).toHaveLength(1)
      expect(triggerSpy.slash[0].commands).toBe(commandService)
      expect(typeof triggerSpy.slash[0].inScope).toBe('function')
    })
  })

  // ── THE MOUNT'S OWN KEY CLAIMS (#118 2c) ──────────────────────────────────
  //
  // A claim is resolved BY FOCUS, and by construction: this hook fires on the
  // view the keystroke landed in, so what these pin is the ORDER inside one
  // mount — the claim runs pre-core, ahead of the Enter family's own pre-core
  // routing, and a mount that claims nothing changes nothing.
  describe('the key claims this mount makes', () => {
    beforeEach(() => { vi.mocked(policyEnterKeydown).mockClear() })
    const keydown = (key) => ({ key, preventDefault: vi.fn(), shiftKey: false, altKey: false, metaKey: false, ctrlKey: false })

    it('asks the LENS first, and consumes the key it claims', () => {
      const claimKey = vi.fn(() => true)
      const { ed } = mountWy(wyHost({ claimKey }))
      const event = keydown('Enter')
      expect(ed.options.editorProps.handleKeyDown(ed.view, event)).toBe(true)
      expect(claimKey).toHaveBeenCalledWith(event)
      expect(event.preventDefault).toHaveBeenCalled()
      // The policy never saw it: a claimed key is settled before the Enter family.
      expect(policyEnterKeydown).not.toHaveBeenCalled()
    })

    it('a mount that claims NOTHING leaves the Enter family exactly where it was', () => {
      const claimKey = vi.fn(() => false)
      const { ed } = mountWy(wyHost({ claimKey }))
      const event = keydown('Enter')
      ed.options.editorProps.handleKeyDown(ed.view, event)
      expect(claimKey).toHaveBeenCalled()
      expect(event.preventDefault).not.toHaveBeenCalled()
      expect(policyEnterKeydown).toHaveBeenCalled()
    })

    it('the claim is asked of EVERY key, not only Enter — a mount decides what it owns', () => {
      const claimKey = vi.fn(() => false)
      const { ed } = mountWy(wyHost({ claimKey }))
      for (const key of ['Escape', 'Tab', 'a']) {
        ed.options.editorProps.handleKeyDown(ed.view, keydown(key))
      }
      expect(claimKey.mock.calls.map((c) => c[0].key)).toEqual(['Escape', 'Tab', 'a'])
    })
  })

  // ── THE FLAT TEXT A CHIP ROW READS (#118 2d) ──────────────────────────────
  describe('the surface as a message someone else can read and edit', () => {
    it('reads its text blocks as ONE string, joined by newlines', () => {
      const doc = fxSchema.nodes.doc.create(null, [build.p('one', 'b1'), build.p('two', 'b2')])
      const { s } = mountWy()
      s.editorPane.state = EditorState.create({ schema: fxSchema, doc })
      expect(s.plainText()).toBe('one\ntwo')
    })

    it('cuts a span back out of that string, as one dispatched edit', () => {
      const doc = fxSchema.nodes.doc.create(null, [build.p('ask @Auth about it', 'b1')])
      const { s } = mountWy()
      const state = EditorState.create({ schema: fxSchema, doc })
      s.editorPane.state = state
      s.deletePlainRange(4, 10)                     // '@Auth '
      const [tr] = s.editorPane.view.dispatch.mock.calls[0]
      expect(tr.doc.textContent).toBe('ask about it')
    })

    it('an empty range dispatches nothing', () => {
      const { s } = mountWy()
      s.editorPane.view.dispatch.mockClear()
      s.deletePlainRange(3, 3)
      expect(s.editorPane.view.dispatch).not.toHaveBeenCalled()
    })

    // A hard break costs a document position and contributes nothing to
    // `textContent`, so a flat reading built off `textContent` drifts one place
    // per Shift+Enter — and the chips, which pair against that reading, drift
    // with it while the mark stays exact. These pin the two ways that showed.
    describe('a hard break is a character of the message', () => {
      /** @param {any[]} content */
      const over = (content) => {
        const doc = fxSchema.nodes.doc.create(null, [build.inline(content, 'b1')])
        const { s } = mountWy()
        s.editorPane.state = EditorState.create({ schema: fxSchema, doc })
        return s
      }

      it('reads as a NEWLINE, so a token opening the second line is a token', () => {
        const s = over([build.text('see:'), build.br(), build.text('@Notes')])
        expect(s.plainText()).toBe('see:\n@Notes')
        // The boundary character is the break, not the `:` the old reading glued on.
        expect(MentionTokens.spans(s.plainText(), 'Notes')).toEqual([{ start: 5, end: 11 }])
      })

      it('cuts the token the flat reading names, not the character before it', () => {
        const s = over([build.br(), build.text('@Notes here')])
        expect(s.plainText()).toBe('\n@Notes here')
        const [span] = MentionTokens.spans(s.plainText(), 'Notes')
        s.deletePlainRange(span.start, span.end)
        const [tr] = s.editorPane.view.dispatch.mock.calls[0]
        expect(tr.doc.textContent).toBe(' here')
        expect(tr.doc.firstChild.firstChild.type.name).toBe('hardBreak')
      })

      it('is itself cuttable, as the one character it reads as', () => {
        const s = over([build.text('ask'), build.br(), build.text('now')])
        s.deletePlainRange(3, 4)
        const [tr] = s.editorPane.view.dispatch.mock.calls[0]
        expect(tr.doc.textContent).toBe('asknow')
        expect(tr.doc.firstChild.childCount).toBe(1)
      })
    })

    // The newline BETWEEN two blocks is one the reading invents: no position
    // holds it, so a cut spanning it must not join the blocks.
    it('a cut across two blocks takes the text and leaves the blocks', () => {
      const doc = fxSchema.nodes.doc.create(null, [build.p('one', 'b1'), build.p('two', 'b2')])
      const { s } = mountWy()
      s.editorPane.state = EditorState.create({ schema: fxSchema, doc })
      s.deletePlainRange(2, 5)                      // 'e', the newline, 't'
      const [tr] = s.editorPane.view.dispatch.mock.calls[0]
      expect(tr.doc.childCount).toBe(2)
      expect(tr.doc.child(0).textContent).toBe('on')
      expect(tr.doc.child(1).textContent).toBe('wo')
    })
  })

  it('mount constructs the island on the root and exposes editorPane + window.__tiptap', () => {
    const { s, root, ed } = mountWy()
    expect(ed).toBeTruthy()
    expect(ed.options.element).toBe(root)
    expect(s.editorPane).toBe(ed)
    expect(window.__tiptap).toBe(ed)
    expect(s.mode).toBe('wysiwyg')
  })

  // The global names THE DOCUMENT pane: block-chrome and the app menu read it,
  // so a draft mounted elsewhere on the page must not aim them at itself.
  it('a mount that holds NO blocks leaves window.__tiptap alone', () => {
    const { ed } = mountWy()
    expect(window.__tiptap).toBe(ed)          // the document mount claimed it
    const draft = mountWy(wyHost({ getCapabilities: () => COMPOSER_CAPS }))
    expect(window.__tiptap).toBe(ed)          // …and the draft left it there
    draft.s.unmount()
    expect(window.__tiptap).toBe(ed)          // nor did unmounting the draft clear it
  })

  // #67, 2026-07-27: link activation (Mod+Click → BrowserOpenURL) is APP-GLOBAL —
  // a document-level CAPTURE listener in shell/workspace.js bootEditorLifecycle().
  // Capture on `document` runs before anything on view.dom AND calls
  // stopPropagation(), so a PM-level click handler here can never see a Mod+Click.
  // One existed and was measured at 0 invocations in the running app; this pins the
  // deletion so it is not "helpfully" restored (docs/editor-interaction-contract.md).
  it('declares NO editorProps click handler — link activation is owned app-globally', () => {
    const { ed } = mountWy()
    expect(ed.options.editorProps.handleDOMEvents.click).toBeUndefined()
  })

  it('the editor root wears the document typography scope beside .tiptap', () => {
    const { ed } = mountWy()
    expect(ed.options.editorProps.attributes.class).toBe('sieve-typeset')
  })

  it('mount stamps the parent Editor onto the pane as sieveHost (the NodeView→Editor handle)', () => {
    // A block capability (ctx.getEditor) reaches the Editor through
    // editorPane.sieveHost — the pane the surface built, stamped with its host.
    const { host, ed } = mountWy()
    expect(ed.sieveHost).toBe(host)
  })

  it('mount stamps the CONTAINER PROVIDER onto the pane — a NodeView reaches no transport', () => {
    const { host, ed } = mountWy()
    expect(ed.blockProvider).toBe(host.provider)
  })

  it('mount paints NOTHING — the container\'s bootstrap cue is what paints', () => {
    const { s, ed } = mountWy()
    expect(ed.view.dispatch).not.toHaveBeenCalled()
    // …and the surface says so, by subscribing rather than by having been handed
    // a block list: nothing was passed to mount at all.
    expect(s.editorPane).toBe(ed)
  })

  it('onUpdate debounces 500ms then submits granular block ops through the host\'s editor, on the provider\'s container', () => {
    vi.mocked(computeBlockSync).mockReturnValue({ next: {}, ops: [{ type: 'update-block', blockId: 'b1', kind: 'prose', attrs: { content: 'x' } }] })
    const { host, ed } = mountWy()
    ed.options.onUpdate({ editor: ed })
    expect(sent(host)).toEqual([])
    vi.advanceTimersByTime(500)
    expect(computeBlockSync).toHaveBeenCalledTimes(1)
    expect(host.lensHost.editor.ApplyOp.mock.calls).toEqual([
      ['doc-1', { type: 'update-block', blockId: 'b1', kind: 'prose', attrs: { content: 'x' } }],
    ])
  })

  it('#submitOps maps the observer batch IN ORDER, and a create NAMES ITSELF', () => {
    const host = wyHost()
    vi.mocked(computeBlockSync).mockReturnValue({ next: {}, ops: [
      { type: 'create-block', blockId: 'pr-new', kind: 'prose', attrs: { content: 'new' }, index: 1 },
      { type: 'update-block', blockId: 'b1', kind: 'prose', attrs: { content: 'x' } },
      { type: 'replace-block', blockId: 'b3', kind: 'ai-block', attrs: { answer: [] } },
      { type: 'delete-block', blockId: 'b2' },
    ] })
    const doc = fxSchema.nodes.doc.create(null, [build.p('one', 'b1')])
    const state = EditorState.create({ schema: fxSchema, doc })
    const bundle = mountBundle(state)
    seedVendor(bundle.T)
    const s = new WysiwygSurface(Object.assign(host, { uuid: 'doc-1' }))
    const root = document.createElement('div')
    document.body.appendChild(root)
    s.mount(root, null)
    const ed = bundle.editor()
    ed.options.onUpdate({ editor: ed })
    vi.advanceTimersByTime(500)
    // Emission order preserved exactly. The create carries the id the identity
    // plugin minted at birth, and an ANCHOR — the block it follows — never an index.
    expect(sent(host)).toEqual([
      { type: 'create-block', blockId: 'pr-new', kind: 'prose', attrs: { content: 'new', id: 'pr-new' }, afterBlockId: 'b1' },
      { type: 'update-block', blockId: 'b1', kind: 'prose', attrs: { content: 'x' } },
      { type: 'replace-block', blockId: 'b3', kind: 'ai-block', attrs: { answer: [] } },
      { type: 'delete-block', blockId: 'b2' },
    ])
  })

  it('onUpdate notifies doc-changed; selection/transaction/focus emit their events', () => {
    const { host, ed } = mountWy()
    ed.options.onUpdate({ editor: ed })
    expect(host.onSurfaceEvent).toHaveBeenCalledWith(SurfaceEvent.DOC_CHANGED)
    ed.options.onSelectionUpdate({ editor: ed })
    expect(host.onSurfaceEvent).toHaveBeenCalledWith(SurfaceEvent.SELECTION_CHANGED)
    ed.options.onTransaction({ editor: ed })
    expect(host.onSurfaceEvent).toHaveBeenCalledWith(SurfaceEvent.TRANSACTION)
    ed.view.dom.dispatchEvent(new Event('focusin'))
    expect(host.onSurfaceEvent).toHaveBeenCalledWith(SurfaceEvent.FOCUS_CHANGED)
  })

  it('a body-projection transaction reports doc-projected, never doc-changed (#90)', () => {
    // The NodeView body projection (sieve-block-extension syncMdInto) dispatches a
    // DEFERRED transaction that materialises the server's own body markdown into
    // contentDOM — after the mount's suppression window has closed. It changes the
    // doc, so PM reports it, but nothing the USER authored changed: reporting it as
    // doc-changed made every freshly opened document show the dirty dot before a
    // keystroke. It is still a content change, so stats must still see it.
    const { host, ed } = mountWy()
    const projection = { getMeta: (k) => (k === 'sieve-md-sync' ? true : undefined) }
    ed.options.onUpdate({ editor: ed, transaction: projection })
    expect(host.onSurfaceEvent).toHaveBeenCalledWith(SurfaceEvent.DOC_PROJECTED)
    expect(host.onSurfaceEvent).not.toHaveBeenCalledWith(SurfaceEvent.DOC_CHANGED)
  })

  it('a change the CONTAINER makes to the doc reports doc-projected: the host wrote it, and nobody here holds it', () => {
    // A job's result, an AI block placed, a block removed elsewhere: Go holds
    // these already. Reported as doc-changed, each read as an edit the lens
    // holds, and the document showed unsaved until the surface's sync ran out.
    const { s, host, ed } = mountWy()
    const userTr = { getMeta: () => undefined }
    s.applyContainerChange({ blockIds: [], orderChanged: false }, containerOf([], {}))
    host.onSurfaceEvent.mockClear()
    // The transaction the change dispatches reaches the observer while it is applied.
    const during = { getOrder: () => ['b1'], getBlock: () => { ed.options.onUpdate({ editor: ed, transaction: userTr }); return null } }
    s.applyContainerChange({ blockIds: ['gone'], orderChanged: false }, during)
    expect(host.onSurfaceEvent).toHaveBeenCalledWith(SurfaceEvent.DOC_PROJECTED)
    expect(host.onSurfaceEvent).not.toHaveBeenCalledWith(SurfaceEvent.DOC_CHANGED)

    // And only while it is applied: the user's next transaction is an edit.
    ed.options.onUpdate({ editor: ed, transaction: userTr })
    expect(host.onSurfaceEvent).toHaveBeenCalledWith(SurfaceEvent.DOC_CHANGED)
  })

  it('a user transaction still reports doc-changed even though both carry a transaction', () => {
    const { host, ed } = mountWy()
    const userTr = { getMeta: () => undefined }
    ed.options.onUpdate({ editor: ed, transaction: userTr })
    expect(host.onSurfaceEvent).toHaveBeenCalledWith(SurfaceEvent.DOC_CHANGED)
    expect(host.onSurfaceEvent).not.toHaveBeenCalledWith(SurfaceEvent.DOC_PROJECTED)
  })

  it('a reorder submits ONE set-order, the whole order the model merges it into, after the batch (#94)', () => {
    // The observer's signature is positionless, so order is reported separately —
    // and LAST, because set-order installs a COMPLETE order and must land after
    // this tick's creates and deletes have moved the server's set.
    vi.mocked(computeBlockSync).mockReturnValue({ next: {}, ops: [{ type: 'delete-block', blockId: 'gone' }] })
    vi.mocked(computeOrderOp).mockReturnValue({ op: { type: 'set-order', order: ['b1', 'b2'] }, next: ['b1', 'b2'] })
    const { host, ed } = mountWy()
    ed.options.onUpdate({ editor: ed })
    vi.advanceTimersByTime(500)
    expect(host.provider.mergeOrder).toHaveBeenCalledWith(['b1', 'b2'])
    expect(sent(host)).toEqual([
      { type: 'delete-block', blockId: 'gone' },
      { type: 'set-order', blockId: '', order: ['b1', 'b2'] },
    ])
  })

  it('sends nothing when neither content nor order moved', () => {
    vi.mocked(computeBlockSync).mockReturnValue({ next: {}, ops: [] })
    vi.mocked(computeOrderOp).mockReturnValue({ op: null, next: ['b1'] })
    const { host, ed } = mountWy()
    ed.options.onUpdate({ editor: ed })
    vi.advanceTimersByTime(500)
    expect(sent(host)).toEqual([])
  })

  it.each([
    ['the order the container already holds', { held: true, order: null }],
    ['an order naming a block the container does not hold', { held: false, order: null }],
  ])('sends no order for %s', (_name, merged) => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.mocked(computeBlockSync).mockReturnValue({ next: {}, ops: [] })
    vi.mocked(computeOrderOp).mockReturnValue({ op: { type: 'set-order', order: ['b1', 'ghost'] }, next: ['b1', 'ghost'] })
    const host = wyHost()
    host.provider.mergeOrder.mockReturnValue(merged)
    const { ed } = mountWy(host)
    ed.options.onUpdate({ editor: ed })
    vi.advanceTimersByTime(500)
    expect(sent(host)).toEqual([])
  })

  it('flushPending fires the pending sync immediately, exactly once', () => {
    vi.mocked(computeBlockSync).mockReturnValue({ next: {}, ops: [{ type: 'update-block', blockId: 'b1', kind: 'prose', attrs: { content: 'x' } }] })
    const { s, host, ed } = mountWy()
    ed.options.onUpdate({ editor: ed })
    s.flushPending()
    expect(sent(host)).toHaveLength(1)
    vi.advanceTimersByTime(1000)
    expect(sent(host)).toHaveLength(1) // timer cancelled — no double sync
    s.flushPending()                   // idle → no-op
    expect(sent(host)).toHaveLength(1)
  })

  it('unmount destroys the island, clears the root and window.__tiptap, kills the timer', () => {
    const { s, root, host, ed } = mountWy()
    ed.options.onUpdate({ editor: ed })
    s.unmount()
    expect(ed.destroyed).toBe(true)
    expect(root.innerHTML).toBe('')
    expect(window.__tiptap).toBeNull()
    expect(s.editorPane).toBeNull()
    vi.advanceTimersByTime(1000)
    expect(sent(host)).toEqual([])
  })
})

// ── WysiwygSurface: #handleSmartPaste / #handleSmartDrop ──────────────────────
// The paste / drop pipelines are #private methods wired at
// editorProps.handlePaste / handleDrop. They ask the CONTAINER what to make of
// the gesture — ONE query, four payload kinds — and name where with an ANCHOR
// the host resolved, never an index. Undo-sacred: the local replay's
// insertContent stays a TRACKED command.

describe('WysiwygSurface #handleSmartPaste / #handleSmartDrop (P4.A)', () => {
  beforeEach(() => {
    // The moved code now reads the caretInRawTextBlock ES import (paste-context.js,
    // mocked above). Default false (a normal prose caret); tests override per-case.
    vi.mocked(caretInRawTextBlock).mockReturnValue(false)
  })

  // The surface speaks no transport at all: every gesture leaves through
  // provider.paste, and the tests stub that one query (wyHost's default answers
  // `none`; override per case).

  // Mount a real WysiwygSurface via the recording bundle; expose the editorProps
  // handlers (the wiring the editor gives ProseMirror) + the fake editor + host.
  function mountPaste(host = wyHost(), uuid = 'doc-1', opts = {}) {
    if (opts.caretInRawTextBlock) vi.mocked(caretInRawTextBlock).mockImplementation(opts.caretInRawTextBlock)
    if (opts.caretInTableCell) vi.mocked(caretInTableCell).mockImplementation(opts.caretInTableCell)
    if (opts.caretInReadOnlyRegion) vi.mocked(caretInReadOnlyRegion).mockImplementation(opts.caretInReadOnlyRegion)
    const doc = fxSchema.nodes.doc.create(null, [build.p('one', 'b1')])
    const state = EditorState.create({ schema: fxSchema, doc })
    const bundle = mountBundle(state)
    seedVendor(bundle.T) // the surface imports T from the vendor bag
    const s = new WysiwygSurface(Object.assign(host, { uuid }))
    const root = document.createElement('div')
    document.body.appendChild(root)
    s.mount(root, null)
    const ed = bundle.editor()
    return { s, ed, host, props: ed.options.editorProps, uuid }
  }

  /** The kinds this host's provider was asked about, in order. */
  const pasteKinds = (host) => host.paste.mock.calls.map((c) => c[0].kind)

  function clip({ text = '', html = '', slice = '', prose = '', items = [] } = {}) {
    return {
      getData: (mime) => ({ 'text/plain': text, 'text/html': html, 'sieve/slice': slice, 'sieve/prose': prose }[mime] || ''),
      items,
      files: [],
    }
  }

  it('editorProps.handlePaste is wired to the surface pipeline (not a retired onPaste dep)', () => {
    const { props } = mountPaste()
    expect(typeof props.handlePaste).toBe('function')
    expect(typeof props.handleDrop).toBe('function')
  })

  // TipTap's core serializer is a priority-100 plugin and would answer before the
  // interaction policy's: switched off, the policy's text/plain is the one written.
  it('switches TipTap\'s core clipboardTextSerializer off', () => {
    const { ed } = mountPaste()
    expect(ed.options.enableCoreExtensions).toEqual({ clipboardTextSerializer: false })
  })

  // A pasted ```ai-block fence is a block arriving in its own serialized form, so
  // it is a structural mutation and Go owns it (the ai-block processor claims its
  // own fence; the block comes back over insert-block). The surface used to
  // reconstruct the node itself — the one place a paste minted structure locally.
  it('a pasted ai-block fence goes to Go like any other paste — no local node is built', async () => {
    const host = wyHost({ peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: 'b-2', anchor: null })) })
    host.paste.mockReturnValue(Promise.resolve({ outcome: 'block', kind: 'ai-block', id: 'ab-9' }))
    const text = '```ai-block\nid: ab-1\nref: doc\nstatus: COMPLETE\n```'
    const strItem = { kind: 'string', type: 'text/plain', getAsString: (cb) => cb(text) }
    const { ed, props } = mountPaste(host, 'doc-1')
    const event = { clipboardData: Object.assign(clip({ text, items: [strItem] }), { items: [strItem] }), target: {}, preventDefault: vi.fn() }

    expect(props.handlePaste({}, event)).toBe(true)
    expect(event.preventDefault).toHaveBeenCalled()
    await new Promise((r) => setTimeout(r, 0))

    expect(host.paste).toHaveBeenCalledWith(
      { kind: 'smart', entries: [{ mimeType: 'text/plain', content: text }] }, 'b-2')
    // Nothing local: the block is Go's to create and its render-back is what
    // renders it.
    expect(ed.commands.insertContent).not.toHaveBeenCalled()
  })

  it('caret in a raw-text block → returns false (native paste), no insert', () => {
    const { ed, props } = mountPaste(wyHost(), 'doc-1', { caretInRawTextBlock: () => true })
    const event = { clipboardData: clip({ text: 'plain' }), target: {}, preventDefault: vi.fn() }
    expect(props.handlePaste({}, event)).toBe(false)
    expect(ed.commands.insertContent).not.toHaveBeenCalled()
  })

  // A table cell takes inline text but no blocks: every clipboard shape is the
  // native paste, which prosemirror-tables merges into the cell (#192). A
  // read-only region (D3 web-clip body, D5 ai-block body) takes nothing: its node
  // view's guard consumes the native paste. Either way Go is never asked.
  const SENTENCE = 'go here -> there'
  const CLIPBOARDS = [
    ['plain text', { text: SENTENCE }],
    ['a list item copied as html', { text: SENTENCE, html: '<ul><li><p>go here -&gt; there</p></li></ul>' }],
    ['another cell (PM cell html)', { text: 'alpha', html: '<table><tbody><tr><td><p>alpha</p></td></tr></tbody></table>' }],
    ['a prose copy', { text: SENTENCE, prose: JSON.stringify({ content: SENTENCE }) }],
    ['a URL with words', { text: 'see https://example.com/x here' }],
    ['a multi-block slice', { slice: JSON.stringify([{ kind: 'prose', content: 'a' }, { kind: 'code', content: 'b' }]) }],
  ]
  const GATES = [
    ['a table cell', { caretInTableCell: () => true }],
    ['a read-only region (D3/D5)', { caretInReadOnlyRegion: () => true }],
  ]
  it.each(GATES.flatMap(([gate, opts]) => CLIPBOARDS.map(([label, data]) => [gate, label, opts, data])))(
    'caret in %s, clipboard holds %s → native paste, Go never asked', (_gate, _label, opts, data) => {
    const { ed, props, host } = mountPaste(wyHost(), 'doc-1', opts)
    const strItem = { kind: 'string', type: 'text/plain', getAsString: (cb) => cb(data.text || '') }
    const event = { clipboardData: Object.assign(clip(data), { items: [strItem] }), target: {}, preventDefault: vi.fn() }
    expect(props.handlePaste({}, event)).toBe(false)
    expect(event.preventDefault).not.toHaveBeenCalled()
    expect(host.paste).not.toHaveBeenCalled()
    expect(ed.commands.insertContent).not.toHaveBeenCalled()
  })

  it.each([
    ['a table cell', { caretInTableCell: () => true }, [[SENTENCE]]],
    ['a read-only region', { caretInReadOnlyRegion: () => true }, []],
  ])('context-menu Paste in %s: Go never asked, the text pasted natively or not at all', async (_gate, opts, pasted) => {
    const { s, ed, host } = mountPaste(wyHost(), 'doc-1', opts)
    expect(await s.pasteText(SENTENCE)).toBe('none')
    expect(host.paste).not.toHaveBeenCalled()
    expect(ed.view.pasteText.mock.calls).toEqual(pasted)
    expect(ed.commands.insertContent).not.toHaveBeenCalled()
  })

  // H2: the context-menu Paste hands the surface whichever text views the async
  // clipboard could read; Go sees them in clipboard order, and a decline pastes
  // them natively, html preferred.
  it.each([
    ['text and html', 'hi', '<p><b>hi</b></p>',
      [{ mimeType: 'text/plain', content: 'hi' }, { mimeType: 'text/html', content: '<p><b>hi</b></p>' }], 'pasteHTML', '<p><b>hi</b></p>'],
    ['text only', 'hi', undefined, [{ mimeType: 'text/plain', content: 'hi' }], 'pasteText', 'hi'],
  ])('H2 context-menu Paste of %s: Go asked with those views, a decline pastes them natively', async (_label, text, html, entries, method, arg) => {
    const { s, ed, host } = mountPaste(wyHost(), 'doc-1')
    expect(await s.pasteText(text, html)).toBe('none')
    expect(host.paste.mock.calls[0][0]).toEqual({ kind: 'smart', entries })
    expect(ed.view[method]).toHaveBeenCalledWith(arg)
  })

  it('H4 paste as plain text in a read-only region: nothing pasted, Go never asked', () => {
    const { s, ed, host } = mountPaste(wyHost(), 'doc-1', { caretInReadOnlyRegion: () => true })
    expect(s.pastePlainText('# Title')).toBe(false)
    expect(ed.view.dispatch).not.toHaveBeenCalled()
    expect(host.paste).not.toHaveBeenCalled()
  })

  it('smart paste: PEEKS the anchor (side-effect-free), asks the container, leaves the anchor to the block\'s placement on outcome:block, returns true', async () => {
    const anchor = { id: 'p-1' }
    const host = wyHost({ peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: 'b-4', anchor })) })
    host.paste.mockReturnValue(Promise.resolve({ outcome: 'block', kind: 'code', id: 'co-1' }))
    const strItem = { kind: 'string', type: 'text/plain', getAsString: (cb) => cb('hello') }
    const { ed, props } = mountPaste(host, 'doc-1')
    const event = { clipboardData: Object.assign(clip({ text: 'hello', items: [strItem] }), { items: [strItem] }), target: {}, preventDefault: vi.fn() }
    const handled = props.handlePaste({}, event)
    expect(handled).toBe(true)
    expect(host.peekInsertAnchorForBlock).toHaveBeenCalledTimes(1)
    expect(host.insertAnchorForBlock).not.toHaveBeenCalled() // no EAGER consume
    expect(event.preventDefault).toHaveBeenCalled()
    await new Promise((r) => setTimeout(r, 0))
    expect(host.paste).toHaveBeenCalledWith(expect.objectContaining({ kind: 'smart' }), 'b-4')
    // outcome:block before the block has arrived → the blank line waits for its placement.
    expect(host.consumeInsertAnchor).not.toHaveBeenCalled()
    // The block arrives over the insert-block render-back — the surface must NOT
    // also replay the clipboard locally (the #67 double-paste regression: with the
    // `matched` flag gone, a stale reader saw undefined and took the replay branch).
    expect(ed.commands.insertContent).not.toHaveBeenCalled()
  })

  // A declined smart-paste is ProseMirror's own paste of the clipboard as READ
  // FROM `items` (WebKitGTK's getData comes back empty), html preferred. It never
  // consumes the empty-paragraph anchor (issue #33), and never goes through
  // insertContent, whose markdown parse is what escaped `->` (#193).
  const itemsOf = (views) => Object.entries(views).map(([type, v]) => ({ kind: 'string', type, getAsString: (cb) => cb(v) }))
  it.each([
    ['text only → the text paste', {}, { 'text/plain': 'hello' }, 'pasteText', 'hello'],
    ['html and text → pasteHTML', {}, { 'text/plain': 'hello', 'text/html': '<p><b>hello</b></p>' }, 'pasteHTML', '<p><b>hello</b></p>'],
    ['getData short of the html → the items\' html', { html: '' }, { 'text/plain': 'hi', 'text/html': '<p>hi</p>' }, 'pasteHTML', '<p>hi</p>'],
  ])('smart-paste outcome:none, %s, anchor kept', async (_label, sync, items, method, arg) => {
    const anchor = { id: 'p-1' }
    const host = wyHost({ peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: 'b-0', anchor })) })
    const { ed, props } = mountPaste(host, 'doc-1')
    const data = Object.assign({ text: items['text/plain'], html: items['text/html'] || '' }, sync)
    const event = { clipboardData: Object.assign(clip(data), { items: itemsOf(items) }), target: {}, preventDefault: vi.fn() }
    props.handlePaste({}, event)
    await new Promise((r) => setTimeout(r, 0))
    expect(ed.view[method]).toHaveBeenCalledWith(arg)
    expect(ed.commands.insertContent).not.toHaveBeenCalled()
    expect(host.consumeInsertAnchor).not.toHaveBeenCalled()
  })

  it('the native replay re-enters handlePaste, which steps aside: Go is asked once', async () => {
    const { ed, props, host } = mountPaste(wyHost(), 'doc-1')
    const items = { 'text/plain': 'hi', 'text/html': '<p>hi</p>' }
    const reentry = []
    ed.view.pasteHTML.mockImplementation(() => {
      reentry.push(props.handlePaste({}, { clipboardData: Object.assign(clip({ text: 'hi', html: '<p>hi</p>' }), { items: itemsOf(items) }), target: {}, preventDefault: vi.fn() }))
    })
    props.handlePaste({}, { clipboardData: Object.assign(clip({ text: 'hi', html: '<p>hi</p>' }), { items: itemsOf(items) }), target: {}, preventDefault: vi.fn() })
    await new Promise((r) => setTimeout(r, 0))
    expect(reentry).toEqual([false])
    expect(host.paste).toHaveBeenCalledTimes(1)
  })

  // ── outcome:content — the #67 link paste ────────────────────────────────────
  // Go composed an anchor for the caret (a link whose <title> it fetched). There is
  // no block and no render-back: the surface pastes Go's fragment INSTEAD of the
  // clipboard, as html so it stays inline in the caret's paragraph, and leaves the
  // empty-paragraph anchor alone (it was minted to hold a BLOCK's place).
  it('smart-paste outcome:content → pastes GO\'s fragment as html, not the clipboard, and never consumes the anchor', async () => {
    const anchor = { id: 'p-1' }
    const host = wyHost({ peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: 'b-0', anchor })) })
    const frag = '<a href="https://example.com">Example Domain</a>'
    host.paste.mockReturnValue(Promise.resolve({ outcome: 'content', content: frag }))
    const strItem = { kind: 'string', type: 'text/plain', getAsString: (cb) => cb('https://example.com') }
    const { ed, props } = mountPaste(host, 'doc-1')
    const event = { clipboardData: Object.assign(clip({ text: 'https://example.com', items: [strItem] }), { items: [strItem] }), target: {}, preventDefault: vi.fn() }
    expect(props.handlePaste({}, event)).toBe(true)
    await new Promise((r) => setTimeout(r, 0))
    expect(ed.view.pasteHTML).toHaveBeenCalledTimes(1)
    expect(ed.view.pasteHTML).toHaveBeenCalledWith(frag)
    expect(ed.commands.insertContent).not.toHaveBeenCalled()
    expect(host.consumeInsertAnchor).not.toHaveBeenCalled()
  })

  // The union must FAIL SAFE. A build that meets an outcome it does not know (Go
  // grows one) has to replay the clipboard — the one behaviour that never loses the
  // user's paste. Silently dropping it is the failure mode this pins shut.
  it.each([
    ['an unknown outcome', { outcome: 'quantum-block' }],
    ['a missing outcome', {}],
    ['content with no fragment', { outcome: 'content', content: '' }],
    ['a null body', null],
  ])('smart-paste degrades %s to the native paste (never a swallowed paste)', async (_label, result) => {
    const anchor = { id: 'p-1' }
    const host = wyHost({ peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: 'b-0', anchor })) })
    host.paste.mockReturnValue(Promise.resolve(result))
    const strItem = { kind: 'string', type: 'text/plain', getAsString: (cb) => cb('hello') }
    const { ed, props } = mountPaste(host, 'doc-1')
    const event = { clipboardData: Object.assign(clip({ text: 'hello', items: [strItem] }), { items: [strItem] }), target: {}, preventDefault: vi.fn() }
    props.handlePaste({}, event)
    await new Promise((r) => setTimeout(r, 0))
    expect(ed.view.pasteText).toHaveBeenCalledWith('hello')
    expect(ed.commands.insertContent).not.toHaveBeenCalled()
    expect(host.consumeInsertAnchor).not.toHaveBeenCalled()
  })

  it('a multi-block slice is the SAME query with kind:slice, anchored at the caret', () => {
    const host = wyHost({ insertAnchorForBlock: vi.fn(() => 'b-7') })
    const { props } = mountPaste(host, 'doc-1')
    const slice = [{ kind: 'prose', content: 'a' }, { kind: 'code', content: 'b' }]
    const event = { clipboardData: clip({ slice: JSON.stringify(slice) }), target: {}, preventDefault: vi.fn() }
    const handled = props.handlePaste({}, event)
    expect(handled).toBe(true)
    expect(event.preventDefault).toHaveBeenCalled()
    expect(host.paste).toHaveBeenCalledWith({ kind: 'slice', slice }, 'b-7')
  })

  // WebKitGTK can withhold a flavour of its own from the synchronous getData and
  // deliver it only as an item. A multi-block slice among them is still the
  // blocks it lists — an answer copied whole is its elements, never the
  // text/html that flattens each one into prose.
  it('a multi-block slice delivered only among the items is still pasted as its blocks', async () => {
    const host = wyHost({ insertAnchorForBlock: vi.fn(() => 'b-7'), peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: 'b-7', anchor: null })) })
    const { props } = mountPaste(host, 'doc-1')
    const slice = [[{ mimeType: 'sieve/prose', content: '{"content":"a"}' }], [{ mimeType: 'sieve/code', content: '{"source":"b"}' }]]
    const str = (type, value) => ({ kind: 'string', type, getAsString: (cb) => cb(value) })
    const items = [str('text/plain', 'a\n\nb'), str('text/html', '<p>a</p><pre><code class="language-go">b</code></pre>'), str('sieve/slice', JSON.stringify(slice))]
    const event = { clipboardData: Object.assign(clip({ text: 'a\n\nb', items }), { items }), target: {}, preventDefault: vi.fn() }
    expect(props.handlePaste({}, event)).toBe(true)
    await new Promise((r) => setTimeout(r, 0))
    expect(host.paste).toHaveBeenCalledWith({ kind: 'slice', slice }, 'b-7')
    expect(pasteKinds(host)).toEqual(['slice'])
  })

  // ── The NATIVE CLIPBOARD (#87) ───────────────────────────────────────────────
  // Two paste shapes the page can see but cannot READ. A file-manager COPY offers
  // the same `text/uri-list` a desktop drag does, so it takes the drop verb; and a
  // screenshot copied by an ordinary desktop tool arrives as a DataTransfer that
  // exists and is completely empty, which no handler can salvage — so the
  // emptiness is the signal and Go reads the clipboard itself.
  describe('the native clipboard (#87)', () => {
    // A clipboard as WebKitGTK hands one over for a Spectacle screenshot.
    function emptyClip() {
      return { getData: () => '', types: [], items: [], files: [] }
    }
    function uriListClip(list) {
      return {
        getData: (mime) => (mime === 'text/uri-list' ? list : ''),
        types: ['text/uri-list'], items: [], files: [],
      }
    }

    it('an EMPTY DataTransfer → nativeClipboardPaste at the PEEKED caret index, and the gesture is claimed', async () => {
      const anchor = { id: 'p-1' }
      const host = wyHost({ peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: 'b-4', anchor })) })
      host.paste.mockReturnValue(
        Promise.resolve({ outcome: 'block', kind: 'smart-image', id: 'si-1' }))
      const { ed, props } = mountPaste(host, 'doc-1')
      const event = { clipboardData: emptyClip(), target: {}, preventDefault: vi.fn() }

      expect(props.handlePaste({}, event)).toBe(true)
      expect(event.preventDefault).toHaveBeenCalled()
      expect(host.insertAnchorForBlock).not.toHaveBeenCalled() // no EAGER consume
      await new Promise((r) => setTimeout(r, 0))
      // NO clipboard rides the payload: there was none to send, and that is the point.
      expect(host.paste).toHaveBeenCalledWith({ kind: 'native-clipboard' }, 'b-4')
      expect(pasteKinds(host)).toEqual(['native-clipboard'])
      expect(host.consumeInsertAnchor).not.toHaveBeenCalled() // waits for the block's placement
      expect(ed.commands.insertContent).not.toHaveBeenCalled()
    })

    it('an empty clipboard the server makes nothing of consumes no anchor and replays nothing', async () => {
      const anchor = { id: 'p-1' }
      const host = wyHost({ peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: 'b-0', anchor })) })
      host.paste.mockReturnValue(Promise.resolve({ outcome: 'none' }))
      const { ed, props } = mountPaste(host, 'doc-1')

      props.handlePaste({}, { clipboardData: emptyClip(), target: {}, preventDefault: vi.fn() })
      await new Promise((r) => setTimeout(r, 0))
      expect(host.consumeInsertAnchor).not.toHaveBeenCalled() // blank line preserved
      // The page never held the content, so there is nothing to put back.
      expect(ed.commands.insertContent).not.toHaveBeenCalled()
    })

    it('a COPIED FILE the page can name still goes to the NATIVE clipboard read', async () => {
      const host = wyHost({ peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: 'b-4', anchor: null })) })
      host.paste.mockReturnValue(Promise.resolve({ outcome: 'block' }))
      const { props } = mountPaste(host, 'doc-1')
      const event = { clipboardData: uriListClip('file:///home/u/report.pdf\r\n'), target: {}, preventDefault: vi.fn() }
      expect(props.handlePaste({}, event)).toBe(true)
      await new Promise((r) => setTimeout(r, 0))
      // One backend mechanism for every native gesture: the page's list is only
      // the recogniser; Go asks GTK for the clipboard's own uris.
      expect(host.paste).toHaveBeenCalledWith({ kind: 'native-clipboard' }, 'b-4')
      expect(pasteKinds(host)).toEqual(['native-clipboard'])
    })

    it('a copied http URL is not a file — the ordinary pipeline still gets it', async () => {
      const host = wyHost()
      const { props } = mountPaste(host, 'doc-1')
      const strItem = { kind: 'string', type: 'text/uri-list', getAsString: (cb) => cb('https://example.com/page') }
      const event = {
        clipboardData: Object.assign(uriListClip('https://example.com/page\r\n'), { items: [strItem] }),
        target: {}, preventDefault: vi.fn(),
      }

      expect(props.handlePaste({}, event)).toBe(true)
      await new Promise((r) => setTimeout(r, 0))
      expect(pasteKinds(host)).toEqual(['smart'])
    })

    // The REGRESSION GUARD on the emptiness test. A DataTransfer that answers
    // getData while exposing no `types` still HAS content — reading the
    // collections alone would send every such paste to Go with nothing on it.
    // THE DOLPHIN-COPY SHAPE: flavours advertised, every getData '', no file
    // items. Advertised-but-unreadable is the native-read signal — Go asks GTK
    // for the uris itself.
    it('a copied file the page cannot read — types advertised, nothing readable — goes native', async () => {
      const host = wyHost({ peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: 'b-4', anchor: null })) })
      host.paste.mockReturnValue(Promise.resolve({ outcome: 'block' }))
      const { props } = mountPaste(host, 'doc-1')
      const event = {
        clipboardData: {
          types: ['text/uri-list', 'text/plain'],
          getData: () => '',
          items: [{ kind: 'string', type: 'text/uri-list', getAsString: () => {} }],
          files: [],
        },
        target: {}, preventDefault: vi.fn(),
      }
      expect(props.handlePaste({}, event)).toBe(true)
      await new Promise((r) => setTimeout(r, 0))
      expect(host.paste).toHaveBeenCalledWith({ kind: 'native-clipboard' }, 'b-4')
      expect(pasteKinds(host)).toEqual(['native-clipboard'])
    })

    it('a clipboard that answers getData but lists no types is NOT empty', async () => {
      const host = wyHost()
      const { props } = mountPaste(host, 'doc-1')
      const strItem = { kind: 'string', type: 'text/plain', getAsString: (cb) => cb('hello') }
      const event = {
        clipboardData: Object.assign(clip({ text: 'hello' }), { items: [strItem] }),
        target: {}, preventDefault: vi.fn(),
      }

      expect(props.handlePaste({}, event)).toBe(true)
      await new Promise((r) => setTimeout(r, 0))
      expect(pasteKinds(host)).toEqual(['smart'])
    })

    it('a paste into a WHOLE-CONTENT container is left to PM — it has no block tree', () => {
      // The exclusion is by TYPE, not by a uuid test: the provider carries no
      // paste query at all, because there is nothing to paste a block into.
      const host = wyBlocklessHost()
      const { props } = mountPaste(host, 'text-1')
      expect(props.handlePaste({}, { clipboardData: emptyClip(), target: {}, preventDefault: vi.fn() })).toBe(false)
      expect(props.handlePaste({}, {
        clipboardData: uriListClip('file:///a.png\r\n'), target: {}, preventDefault: vi.fn(),
      })).toBe(false)
      expect(host.paste).toBeUndefined()
    })
  })

  // ── A paste the container cannot take (#297) ─────────────────────────────────
  // A draft container has no `paste`. A draft's lens is offered an image or an
  // unreadable clipboard; everything else, a multi-block slice among it, is the
  // native paste it always was.
  describe('no paste provider: a paste into a draft (#297)', () => {
    /** A draft's host, and `offered`: the payload of the paste it is next offered. */
    function draftHost(took = true) {
      /** @type {(payload: any) => void} */ let heard = () => {}
      const offered = new Promise((resolve) => { heard = resolve })
      const host = wyHost({ takesDraftPaste: true, pasteIntoDraft: vi.fn((payload) => { heard(payload); return Promise.resolve(took) }) })
      delete host.paste
      return Object.assign(host, { offered })
    }
    const imageItem = () => ({
      kind: 'file', type: 'image/png',
      getAsFile: () => new File([new Uint8Array([137, 80, 78, 71])], 'shot.png', { type: 'image/png' }),
    })

    it('each image is offered to the lens as an item of its own, a data-URI view, and the gesture is claimed', async () => {
      const host = draftHost()
      const { props, ed } = mountPaste(host)
      const event = { clipboardData: clip({ items: [imageItem(), imageItem()] }), target: {}, preventDefault: vi.fn() }
      expect(props.handlePaste({}, event)).toBe(true)
      expect(event.preventDefault).toHaveBeenCalled()
      const payload = await host.offered
      expect(payload.items).toHaveLength(2)
      expect(payload.items[0]).toHaveLength(1)
      expect(payload.items[0][0].mimeType).toBe('image/png')
      expect(payload.items[0][0].content).toMatch(/^data:image\/png;base64,/)
      expect(payload.items[0][0].context).toEqual({ filename: 'shot.png' })
      expect(ed.view.pasteText).not.toHaveBeenCalled()
    })

    it('an EMPTY clipboard (a desktop screenshot) is offered as native', async () => {
      const host = draftHost()
      const { props } = mountPaste(host)
      const event = { clipboardData: { getData: () => '', types: [], items: [], files: [] }, target: {}, preventDefault: vi.fn() }
      expect(props.handlePaste({}, event)).toBe(true)
      expect(await host.offered).toEqual({ native: true })
    })

    it('an image the lens declines pastes the text beside it natively', async () => {
      const host = draftHost(false)
      const { props, ed } = mountPaste(host)
      const event = { clipboardData: clip({ text: 'caption', items: [imageItem()] }), target: {}, preventDefault: vi.fn() }
      const pasted = new Promise((resolve) => { ed.view.pasteText.mockImplementation(resolve) })
      expect(props.handlePaste({}, event)).toBe(true)
      expect(await pasted).toBe('caption')
    })

    it.each([
      ['plain text', clip({ text: 'hello' })],
      ['a multi-block slice', clip({ text: 'one\n\ntwo', slice: JSON.stringify([{ kind: 'prose' }, { kind: 'prose' }]) })],
    ])('%s is the native paste, never offered', (_label, data) => {
      const host = draftHost()
      const { props } = mountPaste(host)
      expect(props.handlePaste({}, { clipboardData: data, target: {}, preventDefault: vi.fn() })).toBe(false)
      expect(host.pasteIntoDraft).not.toHaveBeenCalled()
    })

    it('a lens that is no draft\'s leaves even an image to the native paste', () => {
      const host = draftHost()
      host.takesDraftPaste = false
      const { props } = mountPaste(host)
      expect(props.handlePaste({}, { clipboardData: clip({ items: [imageItem()] }), target: {}, preventDefault: vi.fn() })).toBe(false)
      expect(host.pasteIntoDraft).not.toHaveBeenCalled()
    })
  })

  // ── The DROP path (#86) ──────────────────────────────────────────────────────
  // WebKitGTK hands the page no readable File for a file-manager drag — only the
  // `text/uri-list` the OS put on the drag — so the surface owns the GESTURE and
  // the PLACEMENT and Go does the reading. These pin that split: what counts as a
  // desktop file drag, that the uri-list is forwarded verbatim, and that the
  // union is read exactly as the paste path reads it.

  // The ONE drop mechanism: every external drop is the GESTURE paging the
  // backend — the frame carries only the index, and Go redeems the native drop
  // bucket (Wails OnFileDrop). The page's view of the drop is never consulted;
  // dt models it only to prove that NOTHING in it matters.
  function dt(uriList = '') {
    return {
      types: uriList !== '' ? ['text/uri-list', 'text/html'] : ['text/plain'],
      getData: (mime) => (mime === 'text/uri-list' ? uriList : ''),
      items: [],
    }
  }

  function dropUriList(host, uriList, result) {
    host.paste.mockReturnValue(Promise.resolve(result || { outcome: 'none' }))
    const { ed, props } = mountPaste(host, 'doc-1')
    ed.view.posAtCoords = () => ({ pos: 12 })
    ed.state.selection = { to: 0 }
    const event = { dataTransfer: dt(uriList), clientX: 1, clientY: 1, preventDefault: vi.fn() }
    return { ed, handled: props.handleDrop({}, event, null, false), event }
  }

  it('an external drop PEEKS insertIndexAt(dropPos), redeems the bucket with what it read as the hint', async () => {
    const host = wyHost({ peekInsertAnchorAt: vi.fn(() => ({ afterBlockId: 'b-9', anchor: null })) })
    const list = 'file:///home/u/swagger.yml\r\n'
    const { handled, event } = dropUriList(host, list, { outcome: 'block' })
    expect(handled).toBe(true)
    expect(host.peekInsertAnchorAt).toHaveBeenCalledWith(12)
    expect(host.insertAnchorForBlock).not.toHaveBeenCalled() // no EAGER consume on drop
    // Without this PM inserts the file:/// path as text — the whole #86 symptom.
    expect(event.preventDefault).toHaveBeenCalled()
    await new Promise((r) => setTimeout(r, 0))
    // The bucket is the source; readable text rides only as the bucket-miss hint.
    expect(host.paste).toHaveBeenCalledWith(
      { kind: 'native-drop', entries: [{ mimeType: 'text/uri-list', content: list }] }, 'b-9')
  })

  it('a drop whose DataTransfer is COMPLETELY unreadable redeems with an empty hint', async () => {
    const host = wyHost({ peekInsertAnchorAt: vi.fn(() => ({ afterBlockId: 'b-9', anchor: null })) })
    const { handled, event } = dropUriList(host, '', { outcome: 'block' })
    expect(handled).toBe(true)
    expect(event.preventDefault).toHaveBeenCalled()
    await new Promise((r) => setTimeout(r, 0))
    expect(host.paste).toHaveBeenCalledWith({ kind: 'native-drop', entries: [] }, 'b-9')
  })

  it('an internal PM drag (moved, or view.dragging) is never claimed', () => {
    const host = wyHost()
    const { ed, props } = mountPaste(host, 'doc-1')
    const event = { dataTransfer: { types: [], getData: () => '', items: [] }, clientX: 1, clientY: 1, preventDefault: vi.fn() }
    expect(props.handleDrop({}, event, { content: [] }, true)).toBe(false)
    ed.view.dragging = { slice: {}, move: false }
    expect(props.handleDrop({}, event, { content: [] }, false)).toBe(false)
    expect(host.paste).not.toHaveBeenCalled()
  })

  // THE TRAP that shipped path-as-text: PM parses an external drop's text into a
  // slice too, so a non-null slice must NOT read as "internal" — and that slice
  // is ALSO the one readable view of a VSCode-style drop (WebKitGTK starves
  // getData for every flavour; PM got the text through WebKit's internal
  // channel), so its text rides the frame as the page hint.
  it('an external drop only the SLICE could read → claimed, slice text is the hint', async () => {
    const host = wyHost({ peekInsertAnchorAt: vi.fn(() => ({ afterBlockId: 'b-9', anchor: null })) })
    host.paste.mockReturnValue(Promise.resolve({ outcome: 'block' }))
    const { ed, props } = mountPaste(host, 'doc-1')
    ed.view.posAtCoords = () => ({ pos: 12 })
    ed.view.dragging = null
    ed.state.selection = { to: 0 }
    const slice = { content: { size: 30, textBetween: () => '/home/u/dragged/handler.go' } }
    const event = { dataTransfer: { types: ['text/plain'], getData: () => '', items: [] }, clientX: 1, clientY: 1, preventDefault: vi.fn() }
    expect(props.handleDrop({}, event, slice, false)).toBe(true)
    expect(event.preventDefault).toHaveBeenCalled()
    await new Promise((r) => setTimeout(r, 0))
    expect(host.paste).toHaveBeenCalledWith(
      { kind: 'native-drop', entries: [{ mimeType: 'text/plain', content: '/home/u/dragged/handler.go' }] }, 'b-9')
  })

  // A desktop app that tells the page of a file drop (fileDropsArriveNatively)
  // places it through placeFileDrop, at the point it landed, by the same path a
  // DOM drop takes. Some platforms ALSO deliver the DOM drop: one carrying files
  // is then only claimed, so one gesture is one placement.
  describe('a file drop the desktop app tells the page of', () => {
    const filesDt = () => ({ types: ['Files', 'text/uri-list'], getData: (m) => (m === 'text/uri-list' ? 'file:///a.png\r\n' : ''), items: [] })

    function mountNative(native = true) {
      const host = wyHost({ peekInsertAnchorAt: vi.fn(() => ({ afterBlockId: 'b-9', anchor: null })), fileDropsArriveNatively: native })
      host.paste.mockReturnValue(Promise.resolve({ outcome: 'block' }))
      const m = mountPaste(host, 'doc-1')
      m.ed.view.posAtCoords = vi.fn(() => ({ pos: 12 }))
      m.ed.state.selection = { to: 0 }
      return m
    }

    it('is placed at the point it landed, redeeming the bucket with no hint, and takes the drop cursor down', async () => {
      const { s, ed, host } = mountNative()
      const dragend = vi.fn()
      ed.view.dom.addEventListener('dragend', dragend)
      expect(s.placeFileDrop(40, 50)).toBe(true)
      expect(ed.view.posAtCoords).toHaveBeenCalledWith({ left: 40, top: 50 })
      expect(host.peekInsertAnchorAt).toHaveBeenCalledWith(12)
      expect(dragend).toHaveBeenCalledTimes(1)
      await new Promise((r) => setTimeout(r, 0))
      expect(host.paste.mock.calls).toEqual([[{ kind: 'native-drop', entries: [] }, 'b-9']])
    })

    it.each([
      ['the DOM drop, then the desktop app\'s', (s, props, event) => { props.handleDrop({}, event, null, false); s.placeFileDrop(1, 1) }],
      ['the desktop app\'s, then the DOM drop', (s, props, event) => { s.placeFileDrop(1, 1); props.handleDrop({}, event, null, false) }],
    ])('one gesture delivered both ways is placed once: %s', async (_order, deliver) => {
      const { s, props, host } = mountNative()
      const event = { dataTransfer: filesDt(), clientX: 1, clientY: 1, preventDefault: vi.fn() }
      deliver(s, props, event)
      expect(event.preventDefault).toHaveBeenCalled()
      await new Promise((r) => setTimeout(r, 0))
      expect(host.paste.mock.calls).toEqual([[{ kind: 'native-drop', entries: [] }, 'b-9']])
    })

    it.each([
      ['carries no files', { types: ['text/plain'], getData: (m) => (m === 'text/plain' ? 'dragged text' : ''), items: [] }, true,
        [{ mimeType: 'text/plain', content: 'dragged text' }]],
      ['carries files, and nothing tells the page of file drops', filesDt(), false,
        [{ mimeType: 'text/uri-list', content: 'file:///a.png\r\n' }]],
    ])('a DOM drop that %s is placed by the page', async (_what, dataTransfer, native, hint) => {
      const { props, host } = mountNative(native)
      expect(props.handleDrop({}, { dataTransfer, clientX: 1, clientY: 1, preventDefault: vi.fn() }, null, false)).toBe(true)
      await new Promise((r) => setTimeout(r, 0))
      expect(host.paste.mock.calls).toEqual([[{ kind: 'native-drop', entries: hint }, 'b-9']])
    })

    it('a container with no block tree places nothing', () => {
      const { s } = mountPaste(wyBlocklessHost(), 'text-1')
      expect(s.placeFileDrop(1, 1)).toBe(false)
    })
  })

  it('a drop into a WHOLE-CONTENT container is left to PM — it has no block tree', () => {
    const host = wyBlocklessHost()
    const { props } = mountPaste(host, 'text-1')
    const event = { dataTransfer: dt('file:///a.png\r\n'), clientX: 1, clientY: 1, preventDefault: vi.fn() }
    expect(props.handleDrop({}, event, null, false)).toBe(false)
    expect(host.paste).toBeUndefined()
  })

  // The drop handler reads the SAME union as paste, so its branch selection is
  // pinned the same way.
  describe('handleSmartDrop consumes the paste union', () => {
    const LIST = 'file:///home/u/x.png\r\n'

    it('outcome:block → the anchor waits for the block, inserts nothing locally', async () => {
      const anchor = { id: 'p-1' }
      const host = wyHost({ peekInsertAnchorAt: vi.fn(() => ({ afterBlockId: 'b-9', anchor })) })
      const { ed } = dropUriList(host, LIST, { outcome: 'block', kind: 'smart-image', id: 'si-1' })
      await new Promise((r) => setTimeout(r, 0))
      expect(host.consumeInsertAnchor).not.toHaveBeenCalled()
      expect(ed.commands.insertContentAt).not.toHaveBeenCalled()
    })

    it("outcome:content → inserts Go's fragment AT THE DROP POSITION, keeping the anchor", async () => {
      const anchor = { id: 'p-1' }
      const host = wyHost({ peekInsertAnchorAt: vi.fn(() => ({ afterBlockId: 'b-9', anchor })) })
      const frag = '<a href="https://example.com">Example Domain</a>'
      const { ed } = dropUriList(host, LIST, { outcome: 'content', content: frag })
      await new Promise((r) => setTimeout(r, 0))
      // 12 is posAtCoords — the DROP coordinate, never the caret.
      expect(ed.commands.insertContentAt).toHaveBeenCalledWith(12, frag)
      expect(host.consumeInsertAnchor).not.toHaveBeenCalled()
      expect(ed.commands.scrollIntoView).toHaveBeenCalled()
    })

    // A drag naming a file this machine no longer has answers `none`. The caret's
    // empty paragraph must survive it — which is what the PEEK is for.
    it('outcome:none → never touches the document (a drop has no clipboard to replay)', async () => {
      const host = wyHost({ peekInsertIndexAt: vi.fn(() => ({ index: 9, anchor: { id: 'p-1' } })) })
      const { ed } = dropUriList(host, LIST, { outcome: 'none' })
      await new Promise((r) => setTimeout(r, 0))
      expect(ed.commands.insertContentAt).not.toHaveBeenCalled()
      expect(ed.commands.insertContent).not.toHaveBeenCalled()
      expect(host.consumeInsertAnchor).not.toHaveBeenCalled()
    })
  })

  it('paste in a whole-content container: no round trip at all (returns false)', () => {
    const { props } = mountPaste(wyBlocklessHost(), 'text-1')
    const event = { clipboardData: clip({ text: 'plain', items: [] }), target: {}, preventDefault: vi.fn() }
    expect(props.handlePaste({}, event)).toBe(false)
  })

  // Placing an asset from the Assets tab: Insert and drop send the same paste and
  // differ only in where the anchor comes from.
  describe('asset placement', () => {
    const ENTRIES = [{ mimeType: 'text/uri-list', content: 'sieve://doc-1/holiday.png' }]

    it('pasteEntries with no caret placed since mount lands at the end — no anchor', async () => {
      const host = wyHost()
      host.paste.mockReturnValue(Promise.resolve({ outcome: 'block' }))
      const { s } = mountPaste(host, 'doc-1')
      await expect(s.pasteEntries(ENTRIES)).resolves.toBe('block')
      expect(host.paste).toHaveBeenCalledWith({ kind: 'place', entries: ENTRIES }, undefined)
      expect(host.peekInsertAnchorForBlock).not.toHaveBeenCalled()
    })

    it('pasteEntries once the editor has held focus follows the caret block, consuming its anchor', async () => {
      const anchor = { id: 'p-1' }
      const host = wyHost({ peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: 'b1', anchor })) })
      host.paste.mockReturnValue(Promise.resolve({ outcome: 'block' }))
      const { s, ed } = mountPaste(host, 'doc-1')
      ed.view.dom.dispatchEvent(new Event('focusin'))
      await s.pasteEntries(ENTRIES)
      expect(host.paste).toHaveBeenCalledWith({ kind: 'place', entries: ENTRIES }, 'b1')
      expect(host.consumeInsertAnchor).toHaveBeenCalledWith(anchor)
    })

    /** A drag over b1's lower half: its box spans y 0..20. */
    function assetDrag(ed, types = [ASSET_DRAG_TYPE]) {
      ed.view.posAtCoords = () => ({ pos: 1 })
      ed.view.nodeDOM = () => ({ getBoundingClientRect: () => ({ top: 0, height: 20 }) })
      return {
        dataTransfer: { types, getData: (t) => (t === ASSET_DRAG_TYPE ? JSON.stringify(ENTRIES) : ''), items: [], dropEffect: '' },
        clientX: 1, clientY: 15, preventDefault: vi.fn(),
      }
    }

    it('a drop carrying the asset type pastes its entries after the boundary block, at the boundary', async () => {
      const host = wyHost()
      host.paste.mockReturnValue(Promise.resolve({ outcome: 'block' }))
      const { ed, props } = mountPaste(host, 'doc-1')
      const event = assetDrag(ed)
      expect(props.handleDrop({}, event, null, false)).toBe(true)
      expect(event.preventDefault).toHaveBeenCalled()
      expect(host.paste).toHaveBeenCalledWith({ kind: 'place', entries: ENTRIES }, 'b1')
      expect(host.peekInsertAnchorAt).not.toHaveBeenCalled()
    })

    it('dragover accepts only the asset type, as a copy', () => {
      const { ed, props } = mountPaste(wyHost(), 'doc-1')
      const asset = assetDrag(ed)
      expect(props.handleDOMEvents.dragover(ed.view, asset)).toBe(true)
      expect(asset.preventDefault).toHaveBeenCalled()
      expect(asset.dataTransfer.dropEffect).toBe('copy')
      const other = assetDrag(ed, ['text/plain'])
      expect(props.handleDOMEvents.dragover(ed.view, other)).toBe(false)
      expect(other.preventDefault).not.toHaveBeenCalled()
    })
  })

  // ── insertLink — the Insert-from-URL ladder's "Link" rung (#67) ──────────────
  // It is a CALLER of the paste path, not a second link-inserting mechanism: the
  // same paste query (which is what fetches the title in Go), the same
  // peek/consume anchor contract, the same decision reader. These pin that reuse —
  // a hand-rolled local `<a>` build would fail every one of them.
  describe('WysiwygSurface.insertLink (Link rung reuses the paste round-trip)', () => {
    it("sends the URL as a text/plain entry at the PEEKED index, and inserts GO's anchor at the caret", async () => {
      const anchor = { id: 'p-1' }
      const host = wyHost({ peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: 'b-3', anchor })) })
      const frag = '<a href="https://example.com">Example Domain</a>'
      host.paste.mockReturnValue(Promise.resolve({ outcome: 'content', content: frag }))
      const { s, ed } = mountPaste(host, 'doc-1')

      await expect(s.insertLink('https://example.com')).resolves.toBe(true)

      expect(host.paste).toHaveBeenCalledWith(
        { kind: 'smart', entries: [{ mimeType: 'text/plain', content: 'https://example.com' }] }, 'b-3')
      expect(ed.view.pasteHTML).toHaveBeenCalledWith(frag)
      // Inline insert into the caret's own paragraph — the block anchor is untouched.
      expect(host.consumeInsertAnchor).not.toHaveBeenCalled()
    })

    it('an outcome:block URL (an image) becomes that BLOCK — the pipeline decides, this rung does not second-guess it', async () => {
      const anchor = { id: 'p-1' }
      const host = wyHost({ peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: 'b-3', anchor })) })
      host.paste.mockReturnValue(Promise.resolve({ outcome: 'block', kind: 'smart-image', id: 'si-1' }))
      const { s, ed } = mountPaste(host, 'doc-1')

      await expect(s.insertLink('https://example.com/cat.png')).resolves.toBe(true)
      expect(host.consumeInsertAnchor).not.toHaveBeenCalled() // waits for the block's placement
      expect(ed.commands.insertContent).not.toHaveBeenCalled()
    })

    it('outcome:none pastes the bare URL natively (the degraded outcome a paste of it gives)', async () => {
      const host = wyHost({ peekInsertAnchorForBlock: vi.fn(() => ({ afterBlockId: 'b-0', anchor: null })) })
      host.paste.mockReturnValue(Promise.resolve({ outcome: 'none' }))
      const { s, ed } = mountPaste(host, 'doc-1')

      await expect(s.insertLink('https://example.com')).resolves.toBe(false)
      expect(ed.view.pasteText).toHaveBeenCalledWith('https://example.com')
      expect(ed.commands.insertContent).not.toHaveBeenCalled()
    })

    it('a failed round-trip resolves false and inserts NOTHING (no title-less fallback anchor)', async () => {
      const host = wyHost()
      host.paste.mockReturnValue(Promise.reject(new Error('offline')))
      const { s, ed } = mountPaste(host, 'doc-1')
      const err = vi.spyOn(console, 'error').mockImplementation(() => {})

      await expect(s.insertLink('https://example.com')).resolves.toBe(false)
      expect(ed.commands.insertContent).not.toHaveBeenCalled()
      err.mockRestore()
    })

    it('no url, and a whole-content container, are inert (no round trip)', async () => {
      const host = wyHost()
      const { s } = mountPaste(host, 'doc-1')
      await expect(s.insertLink('')).resolves.toBe(false)

      const wholeContentHost = wyBlocklessHost()
      const p = mountPaste(wholeContentHost, 'text-1')
      await expect(p.s.insertLink('https://example.com')).resolves.toBe(false)

      expect(host.paste).not.toHaveBeenCalled()
      expect(wholeContentHost.provider.paste).toBeUndefined()
    })
  })
})

// ── The paste matrix on a REAL editor (#193) ─────────────────────────────────
// The surface's own editorProps over real TipTap (StarterKit, tables, task
// lists, tiptap-markdown), with Go declining every paste. Copies are composed by
// ProseMirror's own clipboard serializer, so each row exercises what a declined
// Ctrl+C / Ctrl+V does end to end. `id` is a stand-in for the prose BlockId
// attribute (mocked in this file): same `data-id` parse rule, no minting.
describe('WysiwygSurface — a declined paste is ProseMirror\'s own paste (#193 paste matrix)', () => {
  const StandInBlockId = CoreExtension.create({
    name: 'standInBlockId',
    addGlobalAttributes: () => [{
      types: ['paragraph', 'heading', 'blockquote', 'bulletList', 'taskList', 'table', 'codeBlock'],
      attributes: {
        id: {
          default: '',
          parseHTML: (el) => el.getAttribute('data-id') || '',
          renderHTML: (attrs) => (attrs.id ? { 'data-id': attrs.id } : {}),
        },
      },
    }],
  })

  let mounted = null
  afterEach(() => { if (mounted) mounted.destroy(); mounted = null })

  /** Mounts the surface over a real editor holding `content` (top-level JSON). */
  function mountReal(content) {
    const doc = fxSchema.nodes.doc.create(null, [build.p('seed')])
    const { T } = mountBundle(EditorState.create({ schema: fxSchema, doc }))
    T.Link = Link
    T.Editor = function (opts) {
      mounted = new Editor({
        ...opts,
        extensions: [
          StarterKit.configure({ link: false, trailingNode: false }), StandInBlockId,
          opts.extensions.find((e) => e && e.name === 'link'),
          Table, TableRow, TableHeader, TableCell, TaskList, TaskItem.configure({ nested: true }),
          Image.configure({ inline: false, allowBase64: true }),
          Markdown.configure({ html: true, transformPastedText: true }),
        ],
        content: '<p></p>',
      })
      return mounted
    }
    T.ProseMirrorDOMParser = PMDOMParser
    seedVendor(T)
    const host = wyHost()
    const s = new WysiwygSurface(host)
    const root = document.createElement('div')
    document.body.appendChild(root)
    s.mount(root, null)
    const ed = /** @type {any} */ (s.editorPane)
    const loaded = ed.schema.nodeFromJSON({ type: 'doc', content })
    ed.view.dispatch(ed.state.tr.replaceWith(0, ed.state.doc.content.size, loaded.content).setMeta('addToHistory', false))
    return { s, ed, host }
  }

  const P = (id, text) => ({ type: 'paragraph', attrs: { id }, content: text ? [{ type: 'text', text }] : [] })
  const li = (text) => ({ type: 'listItem', content: [P('', text)] })
  /** [from, to) of the n-th occurrence of `needle` in the doc's text. */
  function find(ed, needle) {
    let hit = null
    ed.state.doc.descendants((node, pos) => {
      if (hit || !node.isText) return
      const i = node.text.indexOf(needle)
      if (i >= 0) hit = { from: pos + i, to: pos + i + needle.length }
    })
    if (!hit) throw new Error('no text ' + needle)
    return hit
  }
  const select = (ed, from, to = from) => ed.view.dispatch(ed.state.tr.setSelection(TextSelection.create(ed.state.doc, from, to)))
  const startOf = (ed, id) => { let at = -1; ed.state.doc.forEach((n, off) => { if (at < 0 && n.attrs.id === id) at = off + 1 }); return at }
  /** What PM's own copy of the current selection puts on the clipboard. */
  function copy(ed) {
    const { dom, text } = ed.view.serializeForClipboard(ed.state.selection.content())
    return { 'text/html': dom.innerHTML, 'text/plain': text }
  }
  async function paste(ed, views) {
    const clipboardData = {
      getData: (mime) => views[mime] || '',
      items: Object.entries(views).map(([type, v]) => ({ kind: 'string', type, getAsString: (cb) => cb(v) })),
      files: [],
    }
    const handled = ed.view.someProp('handlePaste', (f) => f(ed.view, { clipboardData, target: ed.view.dom, preventDefault() {} }, Slice.empty))
    for (let i = 0; i < 3; i++) await new Promise((r) => setTimeout(r, 0))
    return handled
  }
  const texts = (ed) => { const out = []; ed.state.doc.forEach((n) => out.push(n.textContent)); return out }
  const types = (ed) => { const out = []; ed.state.doc.forEach((n) => out.push(n.type.name)); return out }
  const ids = (ed) => { const out = []; ed.state.doc.forEach((n) => out.push(n.attrs.id)); return out }

  it.each([
    ['A1 a word mid-paragraph: no split',
      [P('p1', 'alpha beta gamma'), P('p2', 'delta epsilon')],
      (ed) => { const w = find(ed, 'beta'); select(ed, w.from, w.to); const c = copy(ed); select(ed, find(ed, 'epsilon').from + 3); return c },
      (ed) => expect(texts(ed)).toEqual(['alpha beta gamma', 'delta epsbetailon'])],
    ['A2 two paragraphs into a third: split once, text intact',
      [P('p1', 'one'), P('p2', 'two'), P('p3', 'three four')],
      (ed) => { select(ed, startOf(ed, 'p1'), startOf(ed, 'p2') + 3); const c = copy(ed); select(ed, find(ed, 'three four').from + 5); return c },
      (ed) => expect(texts(ed)).toEqual(['one', 'two', 'threeone', 'two four'])],
    ['A5-mid heading text mid-paragraph: text only',
      [{ type: 'heading', attrs: { id: 'h1', level: 2 }, content: [{ type: 'text', text: 'Title' }] }, P('p1', 'body text')],
      (ed) => { const w = find(ed, 'Title'); select(ed, w.from, w.to); const c = copy(ed); select(ed, find(ed, 'body text').from + 4); return c },
      (ed) => { expect(types(ed)).toEqual(['heading', 'paragraph']); expect(texts(ed)).toEqual(['Title', 'bodyTitle text']) }],
    ['A6 a list item (copied across the item boundary) into a list: a sibling item',
      [{ type: 'bulletList', attrs: { id: 'l1' }, content: [li('apple'), li('banana')] }, P('p1', 'between'),
        { type: 'bulletList', attrs: { id: 'l2' }, content: [li('cherry'), li('date')] }],
      (ed) => { select(ed, find(ed, 'apple').to, find(ed, 'banana').to); const c = copy(ed); select(ed, find(ed, 'cherry').to); return c },
      (ed) => {
        expect(types(ed)).toEqual(['bulletList', 'paragraph', 'bulletList'])
        const items = []; ed.state.doc.child(2).forEach((n) => items.push(n.textContent))
        expect(items).toEqual(['cherry', 'banana', 'date'])
      }],
    ['A8 a task item keeps checked',
      [{ type: 'taskList', attrs: { id: 't1' }, content: [{ type: 'taskItem', attrs: { checked: true }, content: [P('', 'done thing')] }] }, P('p2', '')],
      (ed) => { const w = find(ed, 'done thing'); select(ed, w.from, w.to); const c = copy(ed); select(ed, ed.state.doc.content.size - 1); return c },
      (ed) => { expect(types(ed)[1]).toBe('taskList'); expect(ed.state.doc.child(1).firstChild.attrs.checked).toBe(true) }],
    ['A9 a blockquote stays a blockquote',
      [{ type: 'blockquote', attrs: { id: 'q1' }, content: [P('', 'quoted words')] }, P('p2', '')],
      (ed) => { const w = find(ed, 'quoted words'); select(ed, w.from, w.to); const c = copy(ed); select(ed, ed.state.doc.content.size - 1); return c },
      (ed) => expect(types(ed)).toEqual(['blockquote', 'blockquote'])],
    ['A12 over a selection: replaced, the source keeps its id',
      [P('p1', 'keep OLD keep'), P('p2', 'new')],
      (ed) => { const w = find(ed, 'new'); select(ed, w.from, w.to); const c = copy(ed); const o = find(ed, 'OLD'); select(ed, o.from, o.to); return c },
      (ed) => { expect(texts(ed)).toEqual(['keep new keep', 'new']); expect(ids(ed)).toEqual(['p1', 'p2']) }],
    ['ids never ride the clipboard: whole paragraphs pasted above their source arrive id-less',
      [P('p0', 'top'), P('p1', 'one'), P('p2', 'two'), P('p3', 'three')],
      (ed) => { select(ed, startOf(ed, 'p1'), find(ed, 'three').to); const c = copy(ed); select(ed, find(ed, 'top').to); return c },
      (ed) => {
        expect(texts(ed)).toEqual(['topone', 'two', 'three', 'one', 'two', 'three'])
        expect(ids(ed)).toEqual(['p0', '', '', 'p1', 'p2', 'p3'])
      }],
    ['B6 cell text at the end of a paragraph: inline',
      [{ type: 'table', attrs: { id: 't1' }, content: [{ type: 'tableRow', content: [{ type: 'tableCell', content: [P('', 'alpha')] }] }] }, P('p1', 'target')],
      (ed) => { const w = find(ed, 'alpha'); select(ed, w.from, w.to); const c = copy(ed); select(ed, find(ed, 'target').to); return c },
      (ed) => expect(texts(ed)).toEqual(['alpha', 'targetalpha'])],
    ['B6b cell text mid-paragraph: inline, no split',
      [{ type: 'table', attrs: { id: 't1' }, content: [{ type: 'tableRow', content: [{ type: 'tableCell', content: [P('', 'alpha')] }] }] }, P('p1', 'target')],
      (ed) => { const w = find(ed, 'alpha'); select(ed, w.from, w.to); const c = copy(ed); select(ed, find(ed, 'target').from + 3); return c },
      (ed) => expect(texts(ed)).toEqual(['alpha', 'taralphaget'])],
    ['B8 an html table behind <meta charset>: no stray paragraph',
      [P('p1', 'target')],
      (ed) => { select(ed, find(ed, 'target').to); return { 'text/html': '<meta charset="utf-8"><table><tbody><tr><td>Name</td><td>Qty</td></tr></tbody></table>', 'text/plain': 'Name\tQty' } },
      (ed) => expect(types(ed)).toEqual(['paragraph', 'table'])],
    ['E10 a web page: prose with its marks, <pre> a code block, the image a link to its URL',
      [P('p1', 'x'), P('p2', '')],
      (ed) => {
        select(ed, ed.state.doc.content.size - 1)
        return { 'text/html': '<meta charset="utf-8"><h2>Title</h2><p>see <a href="https://example.com/">here</a> and <b>bold</b></p>'
          + '<p><img src="https://example.com/chart.png" alt="A chart"></p><pre><code>x := 1</code></pre>', 'text/plain': 'Title\n\nsee here and bold\n\nx := 1' }
      },
      (ed) => {
        expect(types(ed)).toEqual(['paragraph', 'heading', 'paragraph', 'paragraph', 'codeBlock'])
        expect(texts(ed)).toEqual(['x', 'Title', 'see here and bold', 'A chart', 'x := 1'])
        const json = JSON.stringify(ed.getJSON())
        expect(json).not.toContain('"type":"image"')
        expect(json).toContain('"href":"https://example.com/chart.png"')
        expect(json).toContain('"type":"bold"')
      }],
    ['E15 text and one <img>: the text kept, the image a link; an <img> inside a link is its alt text',
      [P('p1', 'x'), P('p2', '')],
      (ed) => {
        select(ed, ed.state.doc.content.size - 1)
        return { 'text/html': '<p>Intro <img src="https://example.com/a.png"> and <a href="https://example.com/"><img src="https://example.com/b.png" alt="logo"></a> end</p>' }
      },
      (ed) => {
        expect(texts(ed)).toEqual(['x', 'Intro https://example.com/a.png and logo end'])
        expect(JSON.stringify(ed.getJSON())).not.toContain('"type":"image"')
      }],
    ['an image Sieve serves (data: or its own route) stays an image',
      [P('p1', 'x'), P('p2', '')],
      (ed) => { select(ed, ed.state.doc.content.size - 1); return { 'text/html': '<img src="/ui/assets/doc/a.png"><p>after</p>' } },
      (ed) => expect(types(ed)).toEqual(['paragraph', 'image', 'paragraph'])],
    ['E6-js `x := 1` mid-paragraph: inline',
      [P('p1', 'before after')],
      (ed) => { select(ed, find(ed, 'before after').from + 7); return { 'text/plain': 'x := 1' } },
      (ed) => expect(texts(ed)).toEqual(['before x := 1after'])],
    ['#192 `->` as text reads `->`',
      [P('p1', 'x'), P('p2', '')],
      (ed) => { select(ed, ed.state.doc.content.size - 1); return { 'text/plain': 'go -> stop' } },
      (ed) => expect(texts(ed)).toEqual(['x', 'go -> stop'])],
    ['C14 partial prose + fence from a container pasted mid-paragraph: text inline, fence as a code block, tail paragraph follows',
      [P('p1', 'alpha beta')],
      (ed) => {
        select(ed, find(ed, 'alpha beta').from + 5)
        // What clipboard-slice.test.js "C14 a paragraph into its code fence" composes.
        return { 'text/html': '<p data-pm-slice="1 0 []">this:</p>\n<pre data-pm-slice="0 1 []"><code class="language-go">fmt.Pri</code></pre>',
          'text/plain': 'this:\n\nfmt.Pri' }
      },
      (ed) => {
        expect(types(ed)).toEqual(['paragraph', 'codeBlock', 'paragraph'])
        expect(texts(ed)).toEqual(['alphathis:', 'fmt.Pri', ' beta'])
        expect(ed.state.doc.child(1).attrs.language).toBe('go')
      }],
    ['E9 markdown source as text still renders',
      [P('p1', 'x'), P('p2', '')],
      (ed) => { select(ed, ed.state.doc.content.size - 1); return { 'text/plain': '# Title\n\n- one\n- two\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\nSome **bold** text.' } },
      (ed) => {
        expect(types(ed)).toEqual(['paragraph', 'heading', 'bulletList', 'table', 'paragraph'])
        expect(JSON.stringify(ed.getJSON())).toContain('"type":"bold"')
      }],
  ])('%s', async (_row, content, arrange, verify) => {
    const { ed, host } = mountReal(content)
    const views = arrange(ed)
    expect(await paste(ed, views)).toBe(true)
    verify(ed)
    // The native replay re-enters handlePaste; Go is still asked exactly once.
    expect(host.paste).toHaveBeenCalledTimes(1)
  })

  // H4: paste as plain text is the clipboard's text/plain, literal: no markdown
  // parse, no smart paste, no paste rule, no escaping.
  const CELL = (text) => ({ type: 'table', attrs: { id: 't1' }, content: [{ type: 'tableRow', content: [{ type: 'tableCell', content: [P('', text)] }] }] })
  it.each([
    ['`# Title` stays literal text', [P('p1', 'x')], '# Title', ['paragraph'], ['x# Title']],
    ['`->` stays `->`', [P('p1', 'x')], ' go -> stop', ['paragraph'], ['x go -> stop']],
    ['`**bold**` keeps its asterisks', [P('p1', 'x')], ' a **b** c', ['paragraph'], ['x a **b** c']],
    ['two lines are two paragraphs, the first joining the caret\'s', [P('p1', 'x')], 'one\n- two', ['paragraph', 'paragraph'], ['xone', '- two']],
    ['into a code block, as it is', [{ type: 'codeBlock', attrs: { id: 'c1' }, content: [{ type: 'text', text: 'x' }] }], '# a\n\n  b',
      ['codeBlock'], ['x# a\n\n  b']],
    ['into a table cell, inside the cell', [CELL('x')], '# Title', ['table'], ['x# Title']],
  ])('H4 paste as plain text: %s', (_row, content, text, expectedTypes, expectedTexts) => {
    const { s, ed, host } = mountReal(content)
    const end = find(ed, 'x').to
    select(ed, end)
    expect(s.pastePlainText(text)).toBe(true)
    expect(types(ed)).toEqual(expectedTypes)
    expect(texts(ed)).toEqual(expectedTexts)
    expect(JSON.stringify(ed.getJSON())).not.toContain('"marks"')
    expect(host.paste).not.toHaveBeenCalled()
  })

  // B5: a cell takes text, never a block. A bare URL is one link over exactly
  // its characters; a URL among words is text.
  it.each([
    ['a bare URL between letters: a link over exactly the URL', 'https://example.com/x',
      [{ text: 'x' }, { text: 'https://example.com/x', href: 'https://example.com/x' }, { text: 'x' }]],
    ['a URL with words: text', ' see https://example.com/x here ', [{ text: 'x see https://example.com/x here x' }]],
  ])('B5 Mod+V into a table cell, %s', async (_row, text, runs) => {
    const actual = /** @type {any} */ (await vi.importActual('../src/static/lens/document-editor/paste-context.js'))
    vi.mocked(caretInTableCell).mockImplementation(actual.caretInTableCell)
    const { ed, host } = mountReal([CELL('xx')])
    select(ed, find(ed, 'xx').from + 1)
    const clipboardData = { getData: (mime) => (mime === 'text/plain' ? text : ''), items: [], files: [] }
    ed.view.pasteText(text, { clipboardData, target: ed.view.dom, preventDefault() {} })
    const cellRuns = []
    ed.state.doc.child(0).firstChild.firstChild.firstChild.forEach((n) => {
      const link = n.marks.find((m) => m.type.name === 'link')
      cellRuns.push(link ? { text: n.text, href: link.attrs.href } : { text: n.text })
    })
    expect(cellRuns).toEqual(runs)
    expect(host.paste).not.toHaveBeenCalled()
  })

  it('A13 over a range spanning a code block: replaced, one undo restores all three', async () => {
    const { ed } = mountReal([P('p0', 'XYZ'), P('p1', 'before text'),
      { type: 'codeBlock', attrs: { id: 'c1', language: 'go' }, content: [{ type: 'text', text: 'x := 1' }] }, P('p2', 'after text')])
    const w = find(ed, 'XYZ'); select(ed, w.from, w.to)
    const views = copy(ed)
    select(ed, find(ed, 'text').from, find(ed, 'after').to)
    const before = JSON.stringify(ed.getJSON())
    await paste(ed, views)
    expect(texts(ed)).toEqual(['XYZ', 'before XYZ text'])
    ed.commands.undo()
    expect(JSON.stringify(ed.getJSON())).toBe(before)
  })

  // The anchor a smart paste holds open and the block Go places there are one
  // history step, even when the block arrives after ProseMirror's 500ms group
  // window has closed.
  it('E14 one undo after a smart paste whose block lands 600ms after the ack', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    try {
      const content = [P('p1', 'before'), P('p2', ''), P('p3', 'after')]
      const { s, ed, host } = mountReal(content)
      s.paintContainer(containerOf([], {}))
      const loaded = ed.schema.nodeFromJSON({ type: 'doc', content })
      ed.view.dispatch(ed.state.tr.replaceWith(0, ed.state.doc.content.size, loaded.content).setMeta('addToHistory', false))
      host.peekInsertAnchorForBlock.mockReturnValue({ afterBlockId: 'p1', anchor: { id: 'p2' } })
      host.paste.mockResolvedValue({ outcome: 'block', kind: 'prose', id: 'srv-1' })
      host.consumeInsertAnchor.mockImplementation((anchor, tr) => {
        const step = tr || ed.state.tr
        step.doc.forEach((n, off) => { if (n.attrs.id === anchor.id) step.delete(off, off + n.nodeSize) })
        if (!tr) ed.view.dispatch(step)
      })
      vi.mocked(docPosForBlockIndex).mockImplementationOnce((doc, index) => {
        let pos = 0
        for (let k = 0; k < index; k++) pos += doc.child(k).nodeSize
        return pos
      })
      const before = JSON.stringify(ed.getJSON())
      select(ed, startOf(ed, 'p2'))

      await paste(ed, { 'text/plain': 'x := 1\ny := 2\nz := 3' })
      vi.setSystemTime(Date.now() + 600)
      s.applyContainerChange({ blockIds: ['srv-1'], orderChanged: false }, containerOf(['p1', 'srv-1', 'p3'], {
        p1: { id: 'p1', kind: 'prose', attrs: { id: 'p1', content: 'before' } },
        'srv-1': { id: 'srv-1', kind: 'prose', attrs: { id: 'srv-1', content: 'pasted' } },
        p3: { id: 'p3', kind: 'prose', attrs: { id: 'p3', content: 'after' } },
      }))

      expect(texts(ed)).toEqual(['before', 'pasted', 'after'])
      ed.commands.undo()
      expect(JSON.stringify(ed.getJSON())).toBe(before)
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('WysiwygSurface.feedSelection (P3.A raw descriptor from live PM)', () => {
  // Injects a real PM state (fixture) as the surface's live editor and reads
  // feedSelection — PLAIN strings only, no PM node escapes.
  function surfaceOver(fixture) {
    return new TestWysiwygSurface('doc-1', wyHost(), fixture.editor)
  }

  it('no editor → a none descriptor', () => {
    const s = new TestWysiwygSurface('doc-1', wyHost(), null)
    expect(s.feedSelection()).toEqual({
      selectionType: 'none', caret: null, range: null, selectedText: null,
      blockId: null, blockIds: [], blockKind: null, ref: null, blockCursor: null,
      // P3.C: no editor → the document target.
      target: { kind: 'document', ref: 'doc', range: null, label: 'Document' },
    })
  })

  it('a caret in a prose block → caret, blockId + native kind, single-block span', () => {
    const s = surfaceOver(docWithCaret([build.p('hello world', 'b1')], 0, 2))
    const d = s.feedSelection()
    expect(d.selectionType).toBe('caret')
    expect(d.range.from).toBe(d.range.to) // collapsed
    expect(d.blockId).toBe('b1')
    expect(d.blockIds).toEqual(['b1'])
    expect(d.blockKind).toBe('paragraph') // native node type name
    expect(d.selectedText).toBeNull()
    expect(d.ref).toBeNull()
    // P3.C: label lives inside the resolved target; a caret in flowing prose → document.
    expect(d.target).toEqual({ kind: 'document', ref: 'doc', range: null, label: 'Document' })
  })

  it('a non-empty text selection → range with selectedText', () => {
    // "hello world" in block b1: select a middle span.
    const s = surfaceOver(docWithRange([build.p('hello world', 'b1')], 2, 7))
    const d = s.feedSelection()
    expect(d.selectionType).toBe('range')
    expect(d.range).toEqual({ from: 2, to: 7 })
    expect(typeof d.selectedText).toBe('string')
    expect(d.selectedText.length).toBeGreaterThan(0)
    expect(d.blockId).toBe('b1')
  })

  it('a NodeSelection on a sieve block → block, its kind + ref, no PM node', () => {
    const s = surfaceOver(docWithNodeSelection([build.aiBlock('ai-1', 'anchor-x')], 0))
    const d = s.feedSelection()
    expect(d.selectionType).toBe('block')
    expect(d.blockId).toBe('ai-1')
    expect(d.blockIds).toEqual(['ai-1'])
    expect(d.blockKind).toBe('ai-block') // sieve node attrs.kind, not type.name
    expect(d.ref).toBe('anchor-x')
    // The resolved target is plain values only (P3.C: no PM node in or out).
    expect(d.target.kind).toBe('block')
    expect(d.target.ref).toBe('ai-1')
    expect(d.target.label).toBe('Follow-up')
    expect('node' in d.target).toBe(false)
    // No PM node leaks into the plain descriptor (target is a plain sub-object).
    Object.values(d).forEach((v) => {
      if (v === null || Array.isArray(v)) return
      if (typeof v !== 'object') return
      if ('from' in v) return                 // a range
      if ('kind' in v) return                 // the plain target sub-object
      throw new Error('unexpected object in descriptor: ' + JSON.stringify(v))
    })
  })
})

describe('WysiwygSurface.feedSelection richness (P3.B: block-range, dom-fold, multi-block)', () => {
  // P4.E: getBlockSelectionRange (block-chrome's authoritative range) and
  // BlockSelection.blockRange (the read-only-region fold) are ES imports (mocked
  // above); each test drives them via vi.mocked. The surface reads BOTH, never
  // raw state.selection alone. The global beforeEach re-establishes their defaults.
  function surfaceWith(fixture) {
    return new TestWysiwygSurface('doc-1', wyHost(), fixture.editor)
  }
  const setRange = (range) => vi.mocked(getBlockSelectionRange).mockReturnValue(range)
  const setFold = (fold) => vi.mocked(BlockSelection.blockRange).mockReturnValue(fold)

  it('block-chrome multi-block range (isBlockRange) → range spanning every overlapped blockId', () => {
    // Three prose blocks; block-chrome reports a gutter range covering b1 + b2.
    const nodes = [build.p('alpha', 'b1'), build.p('beta', 'b2'), build.p('gamma', 'b3')]
    const fx = docWithCaret(nodes, 0, 0) // PM selection is a caret in b1; the block-range overrides
    // Doc positions: b1 [0..7), b2 [7..13), b3 [13..20) roughly — cover b1..b2.
    const b1End = nodes[0].nodeSize            // 7
    setRange({ from: 1, to: b1End + 2, active: true, isBlockRange: true, isNodeSelection: false })
    const d = surfaceWith(fx).feedSelection()
    expect(d.selectionType).toBe('range')          // block-range folds to 'range'
    expect(d.blockIds).toEqual(['b1', 'b2'])        // full overlap span
    expect(d.blockId).toBe('b1')                    // primary = first/head block
    expect(d.blockIds).toContain(d.blockId)         // blockIds ⊇ [blockId]
  })

  it('a single NodeSelection is still block (not folded to range)', () => {
    const fx = docWithNodeSelection([build.aiBlock('ai-1', 'r')], 0)
    // block-chrome falls back to the PM NodeSelection (isBlockRange:false).
    const sel = fx.editor.state.selection
    setRange({ from: sel.from, to: sel.to, active: true, isBlockRange: false, isNodeSelection: true })
    const d = surfaceWith(fx).feedSelection()
    expect(d.selectionType).toBe('block')
    expect(d.blockIds).toEqual(['ai-1'])
  })

  it('read-only-region DOM highlight (F5): BlockSelection.blockRange fold → range on that block', () => {
    // PM selection is a caret in b1, but the user highlighted read-only text in b2.
    const nodes = [build.p('alpha', 'b1'), build.aiBlock('ai-2', 'r2')]
    const fx = docWithCaret(nodes, 0, 0)
    const b1End = nodes[0].nodeSize
    setRange({ from: 1, to: 1, active: false, isBlockRange: false, isNodeSelection: false })
    // The fold re-targets onto b2's range.
    setFold({ from: b1End, to: b1End + nodes[1].nodeSize })
    // Stub window.getSelection so the surface can read the highlighted string.
    const prev = window.getSelection
    window.getSelection = () => ({ isCollapsed: false, toString: () => 'highlighted', rangeCount: 1 })
    try {
      const d = surfaceWith(fx).feedSelection()
      expect(d.selectionType).toBe('range')     // folded to range
      expect(d.blockId).toBe('ai-2')            // the block the highlight actually lives in
      expect(d.blockIds).toContain('ai-2')
      expect(d.selectedText).toBe('highlighted')
    } finally {
      window.getSelection = prev
    }
  })

  it('a collapsed caret AT a block boundary reports a single-block blockIds === [blockId]', () => {
    // child(0) is an empty paragraph (nodeSize 2), so pos 2 is the exact boundary
    // between the two blocks — the defect: overlap matched BOTH. A collapsed caret
    // spans exactly one block (its primary); blockIds must be [blockId].
    const nodes = [build.p('', 'lo-223d'), build.p('interior', 'co-48ef')]
    const boundary = nodes[0].nodeSize // 2 — end of block 0 / start of block 1
    const fx = docWithCaretAt(nodes, boundary)
    setRange({ from: boundary, to: boundary, active: false, isBlockRange: false, isNodeSelection: false })
    const d = surfaceWith(fx).feedSelection()
    expect(d.selectionType).toBe('caret')
    expect(d.blockIds).toEqual([d.blockId]) // single-block; no spurious second block
    expect(d.blockIds.length).toBe(1)
  })

  it('a caret straddling a block boundary within the same primary block is stable (no spurious blockIds change)', () => {
    // Two caret positions whose PRIMARY block is the SAME (co-48ef): the boundary
    // caret (pos 2) and an interior caret (pos 4). blockIds must be identical so
    // the model's meaningful-diff coalesces the move (no spurious push).
    const nodes = [build.p('', 'lo-223d'), build.p('interior', 'co-48ef')]
    const boundary = nodes[0].nodeSize            // 2
    const interior = boundary + 2                 // 4 — inside co-48ef
    setRange({ from: boundary, to: boundary, active: false, isBlockRange: false, isNodeSelection: false })
    const atBoundary = surfaceWith(docWithCaretAt(nodes, boundary)).feedSelection()
    setRange({ from: interior, to: interior, active: false, isBlockRange: false, isNodeSelection: false })
    const atInterior = surfaceWith(docWithCaretAt(nodes, interior)).feedSelection()
    // Both carets sit in co-48ef (the boundary caret STARTS co-48ef). blockId +
    // blockIds identical → the meaningful-diff won't fire on the 2→4 move.
    expect(atBoundary.blockId).toBe('co-48ef')
    expect(atInterior.blockId).toBe('co-48ef')
    expect(atBoundary.blockIds).toEqual(atInterior.blockIds)
  })

  it('no block-range and no dom fold → the P3.A single-block behaviour is preserved', () => {
    const fx = docWithRange([build.p('hello world', 'b1')], 2, 7)
    setRange({ from: 2, to: 7, active: true, isBlockRange: false, isNodeSelection: false })
    const prev = window.getSelection
    window.getSelection = () => ({ isCollapsed: true, toString: () => '', rangeCount: 0 })
    try {
      const d = surfaceWith(fx).feedSelection()
      expect(d.selectionType).toBe('range')
      expect(d.blockId).toBe('b1')
      expect(d.blockIds).toEqual(['b1'])
    } finally {
      window.getSelection = prev
    }
  })
})

// P3.E — the blockCursor half of the coordinate + the symmetric WRITE side, now
// OWNED by the surface (inlined, symmetric with MarkdownSurface.applyPosition). The
// block branch is DOM-only (no editor); the doc-caret branch drives `this.editorPane`.
describe('WysiwygSurface blockCursor capture + applyPosition (P3.E)', () => {
  // A surface over a real PM fixture, so feedSelection gets past the `!ed` guard and
  // we can read the surface-merged blockCursor (the block-inner DOM read).
  function surfaceWithDoc() {
    return new TestWysiwygSurface('doc-1', wyHost(), docWithCaret([build.p('hello', 'b1')], 0, 2).editor)
  }
  beforeEach(() => { document.body.innerHTML = '' })
  afterEach(() => { document.body.innerHTML = '' })

  // ── capture (feedSelection merges the block-inner cursor) ──────────────────────
  it('focus not in a block → feedSelection blockCursor is null', () => {
    const s = surfaceWithDoc()
    expect(s.feedSelection().blockCursor).toBeNull()
  })

  it('focused .sieve-block__edit → feedSelection blockCursor is the { start, end } token', () => {
    const host = document.createElement('div')
    host.setAttribute('data-id', 'code-7')
    const ta = document.createElement('textarea')
    ta.className = 'sieve-block__edit'
    ta.value = 'print(1)'
    host.appendChild(ta)
    document.body.appendChild(host)
    ta.focus()
    ta.selectionStart = ta.selectionEnd = 5

    const token = surfaceWithDoc().feedSelection().blockCursor
    expect(token.start).toBe(5)
    expect(token.end).toBe(5)
  })

  it('per-flavour hook overrides the generic textarea read', () => {
    const host = document.createElement('div')
    host.setAttribute('data-id', 'blk-9')
    host.__sieveFocus = { capture: () => ({ pane: 'stdout', line: 12 }) }
    const ta = document.createElement('textarea')
    ta.className = 'sieve-block__edit'
    host.appendChild(ta)
    document.body.appendChild(host)
    ta.focus()

    expect(surfaceWithDoc().feedSelection().blockCursor).toEqual({ pane: 'stdout', line: 12 })
  })

  // ── restore (applyPosition) ────────────────────────────────────────────────────
  it('block ctx → focuses the block textarea and restores selection', () => {
    const host = document.createElement('div')
    host.setAttribute('data-id', 'code-7')
    const ta = document.createElement('textarea')
    ta.className = 'sieve-block__edit'
    ta.value = 'print(1)'
    host.appendChild(ta)
    document.body.appendChild(host)

    new TestWysiwygSurface('doc-1', wyHost(), null)
      .applyPosition({ blockId: 'code-7', blockCursor: { start: 3, end: 6 } })
    expect(document.activeElement).toBe(ta)
    expect(ta.selectionStart).toBe(3)
    expect(ta.selectionEnd).toBe(6)
  })

  it('per-flavour restore hook is used when present', () => {
    const host = document.createElement('div')
    host.setAttribute('data-id', 'blk-9')
    let restored = null
    host.__sieveFocus = { restore: (t) => { restored = t } }
    document.body.appendChild(host)

    new TestWysiwygSurface('doc-1', wyHost(), null)
      .applyPosition({ blockId: 'blk-9', blockCursor: { pane: 'stdout' } })
    expect(restored).toEqual({ pane: 'stdout' })
  })

  it('clamps a stale token past the textarea length', () => {
    const host = document.createElement('div')
    host.setAttribute('data-id', 'code-7')
    const ta = document.createElement('textarea')
    ta.className = 'sieve-block__edit'
    ta.value = 'ab'
    host.appendChild(ta)
    document.body.appendChild(host)

    new TestWysiwygSurface('doc-1', wyHost(), null)
      .applyPosition({ blockId: 'code-7', blockCursor: { start: 99, end: 99 } })
    expect(ta.selectionStart).toBe(2)
    expect(ta.selectionEnd).toBe(2)
  })

  // ── round-trip: capture → context → applyPosition restores the inner cursor ─────
  it('blockCursor round-trips through capture → context → applyPosition', () => {
    const host = document.createElement('div')
    host.setAttribute('data-id', 'code-7')
    const ta = document.createElement('textarea')
    ta.className = 'sieve-block__edit'
    ta.value = 'print(1)'
    host.appendChild(ta)
    document.body.appendChild(host)
    ta.focus()
    ta.selectionStart = ta.selectionEnd = 4

    const blockCursor = surfaceWithDoc().feedSelection().blockCursor
    expect(blockCursor).toEqual({ start: 4, end: 4 })

    ta.blur()
    new TestWysiwygSurface('doc-1', wyHost(), null)
      .applyPosition({ blockId: 'code-7', blockCursor, caret: 12 })
    expect(document.activeElement).toBe(ta)
    expect(ta.selectionStart).toBe(4)
  })

  // ── doc-caret CLAMP branch, driving the surface's own this.editorPane seam ──────
  it('doc-caret branch clamps a range past the current doc size', () => {
    let captured = null
    const stubEd = {
      view: { focus() {} },
      state: { doc: { content: { size: 10 } } },
      commands: { setTextSelection(r) { captured = r } },
    }
    new TestWysiwygSurface('doc-1', wyHost(), stubEd)
      .applyPosition({ blockId: null, blockCursor: null, range: { from: 99, to: 99 } })
    expect(captured).toEqual({ from: 10, to: 10 })
  })
})

describe('WysiwygSurface.paintContainer — a LOAD parks the caret+scroll at the TOP (issue #51)', () => {
  // A whole-doc replaceWith maps the prior selection to the END of the new
  // content; left there, the mount/reload focus scrolls every opened document
  // to its bottom (defect observed 2026-07-22: "documents always open scrolled
  // to the end"). A load is not an edit — the caret belongs at the doc start.
  //
  // issue #51 root-caused the SCROLL half of this: a captured WebKitGTK stack
  // trace showed ProseMirror's own updateStateInner PRESERVING the scroller's
  // prior offset across the replace (its default for what looks like an
  // ordinary edit) unless the transaction's scrollToSelection counter
  // advanced. The fix folds the caret reset AND `tr.scrollIntoView()` into the
  // SAME transaction as the replace — no separate post-dispatch
  // commands.setTextSelection call (that would be a second, later transaction
  // PM has no reason to scroll for). A reload's own caret/scroll restore runs
  // AFTER the paint, so genuine mid-session reloads still put the user back
  // where they had been.
  beforeEach(() => {
    vi.useFakeTimers()
    seedVendor({ ProseMirrorDOMParser: PMDOMParser, TextSelection })
  })

  it('the dispatched transaction carries the doc-start selection AND requests scrollIntoView', () => {
    const ed = fakeEditorOver(fxSchema, [build.p('old content', 'b1')])
    const s = new TestWysiwygSurface('doc-1', wyHost(), ed)
    s.paintContainer(containerOf(['p1'], {
      p1: { id: 'p1', kind: 'prose', attrs: { id: 'p1', content: 'hello' } },
    }))
    expect(ed.dispatched).toHaveLength(1)
    const tr = ed.dispatched[0]
    expect(tr.scrolledIntoView).toBe(true) // PM itself takes the "scroll to selection" branch
    expect(tr.selection.from).toBe(TextSelection.atStart(tr.doc).from) // doc start, not the replace's default end-of-content
    // The old two-dispatch mechanism (a separate commands.setTextSelection(0)
    // AFTER the replace landed) is retired — everything rides one transaction.
    expect(ed.calls.some((c) => c[0] === 'setTextSelection')).toBe(false)
  })
})

describe('WysiwygSurface.paintContainer — prose renders through tiptap-markdown', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    seedVendor({ ProseMirrorDOMParser: PMDOMParser, TextSelection })
  })

  // A repaint (a tab switch, a markdown-mode round trip) renders each prose block
  // from its markdown. It must go through tiptap-markdown's parse, whose extension
  // hooks are what mark a list as a task list: markdown-it's bare render turned
  // every task list into a bullet list on the next repaint.
  it('keeps a task list a task list, checked state and all', () => {
    const real = new Editor({
      element: null,
      extensions: [StarterKit, TaskList, TaskItem.configure({ nested: true }), Markdown.configure({ html: true })],
      content: '',
    })
    const ed = fakeEditorOver(real.schema, [real.schema.nodes.paragraph.create()])
    ed.storage = real.storage
    const s = new TestWysiwygSurface('doc-1', wyHost(), ed)
    s.paintContainer(containerOf(['p1'], {
      p1: { id: 'p1', kind: 'prose', attrs: { id: 'p1', content: '- [ ] one\n- [x] two' } },
    }))
    const items = []
    ed.dispatched[0].doc.descendants((n) => { if (n.type.name === 'taskItem') items.push(n.attrs.checked) })
    expect(ed.dispatched[0].doc.firstChild.type.name).toBe('taskList')
    expect(items).toEqual([false, true])
    real.destroy()
  })
})

// ── The `{` picker's entries (#91 phase 2) ──────────────────────────────────

describe('WysiwygSurface.macrosFor — composing one mount\'s macros', () => {
  /** A live-pane stub recording the command chain a preset drives. */
  function paneStub() {
    /** @type {any[]} */ const calls = []
    /** @type {any} */ const chain = {
      focus: () => { calls.push(['focus']); return chain },
      insertTable: (opts) => { calls.push(['insertTable', opts]); return chain },
      toggleBlockquote: () => { calls.push(['toggleBlockquote']); return chain },
      setHorizontalRule: () => { calls.push(['setHorizontalRule']); return chain },
      setCodeBlock: (opts) => { calls.push(['setCodeBlock', opts]); return chain },
      insertSlideMarker: () => { calls.push(['insertSlideMarker']); return chain },
      run: () => { calls.push(['run']); return true },
    }
    return { calls, chain: () => chain }
  }

  /** A host catalog offering `names`, as MacroCatalog does: workspace verbs, so
   *  each mints server-side material and requires `blocks`. */
  function catalogOf(...names) {
    return {
      list: () => names.map((n) => new ActionMacro({
        label: n, requires: LensCapability.BLOCKS, action: () => {},
      })),
    }
  }

  it('leads with everything the HOST offers, then this surface\'s own presets', () => {
    const macros = WysiwygSurface.macrosFor(catalogOf('Code', 'Diagram'), paneStub(), NOTE_CAPS)
    expect(macros.map((m) => m.label)).toEqual(['Code', 'Diagram', 'Table', 'Quote', 'Divider', 'Fence', 'Slide marker'])
  })

  /** A lens's insert verb, recording what it was run with. @param {string} label @param {string} requires */
  function verbOf(label, requires = LensCapability.BLOCKS) {
    return Object.freeze({ label, name: label.toLowerCase(), description: label, icon: '', requires, run: vi.fn() })
  }

  it('places the LENS\'s own verbs between the host\'s entries and the presets, each running that verb with the argument typed', () => {
    const clip = verbOf('Web Clip')
    const macros = WysiwygSurface.macrosFor(catalogOf('Code'), paneStub(), NOTE_CAPS, [clip, verbOf('Attach File')])
    expect(macros.map((m) => m.label)).toEqual(['Code', 'Web Clip', 'Attach File', 'Table', 'Quote', 'Divider', 'Fence', 'Slide marker'])
    macros[1].run(/** @type {any} */ ({ replaceRange: () => {} }), token(0, 4), 'https://example.com')
    expect(clip.run.mock.calls).toEqual([['https://example.com']])
  })

  it('drops a lens verb the mount cannot honour, by the same rule as any entry', () => {
    const macros = WysiwygSurface.macrosFor(null, paneStub(), COMPOSER_CAPS, [verbOf('Web Clip')])
    expect(macros.map((m) => m.label)).toEqual(['Table', 'Quote', 'Divider', 'Fence', 'Slide marker'])
  })

  it('offers its presets alone when the host carries no catalog', () => {
    expect(WysiwygSurface.macrosFor(null, paneStub(), NOTE_CAPS).map((m) => m.name)).toEqual(['table', 'blockquote', 'hr', 'fence', 'slide'])
  })

  it('names and describes each preset, so it reads like any other entry', () => {
    const table = WysiwygSurface.macrosFor(null, paneStub(), NOTE_CAPS)[0]
    expect(table.label).toBe('Table')
    expect(table.description).toBeTruthy()
  })

  // COMPOSING IS NOT REGISTERING: the presets are a class-level declaration read
  // afresh here, so a second mount cannot append a second Table.
  it('composes fresh every time — two mounts produce no duplicate entry', () => {
    const catalog = catalogOf('Code')
    const first = WysiwygSurface.macrosFor(catalog, paneStub(), NOTE_CAPS)
    const second = WysiwygSurface.macrosFor(catalog, paneStub(), NOTE_CAPS)
    expect(second.map((m) => m.label)).toEqual(first.map((m) => m.label))
    expect(second.map((m) => m.label)).toEqual(['Code', 'Table', 'Quote', 'Divider', 'Fence', 'Slide marker'])
    expect(second[1]).not.toBe(first[1])
  })

  it('binds each preset to the pane it was composed for', () => {
    const pane = paneStub()
    const other = paneStub()
    WysiwygSurface.macrosFor(null, pane, NOTE_CAPS)[0].run(/** @type {any} */ ({ replaceRange: () => {} }), token(0, 6))
    expect(other.calls).toEqual([])
    expect(pane.calls.length).toBeGreaterThan(0)
  })

  it('clears the token, then runs the toolbar\'s OWN insertTable command', () => {
    const pane = paneStub()
    /** @type {any[]} */ const cleared = []
    const host = /** @type {any} */ ({
      replaceRange: (start, end, text) => {
        cleared.push([start, end, text])
        expect(pane.calls).toEqual([]) // the token goes FIRST — a native insert never precedes it
      },
    })

    WysiwygSurface.macrosFor(null, pane, NOTE_CAPS)[0].run(host, token(4, 8))

    expect(cleared).toEqual([[4, 8, '']])
    expect(pane.calls).toEqual([
      ['focus'], ['insertTable', { rows: 3, cols: 3, withHeaderRow: true }], ['run'],
    ])
  })

  it('clears the token, then runs the toolbar\'s OWN toggleBlockquote command', () => {
    const pane = paneStub()
    /** @type {any[]} */ const cleared = []
    const host = /** @type {any} */ ({
      replaceRange: (start, end, text) => {
        cleared.push([start, end, text])
        expect(pane.calls).toEqual([]) // the token goes FIRST — a native insert never precedes it
      },
    })

    WysiwygSurface.macrosFor(null, pane, NOTE_CAPS)[1].run(host, token(4, 8))

    expect(cleared).toEqual([[4, 8, '']])
    expect(pane.calls).toEqual([['focus'], ['toggleBlockquote'], ['run']])
  })

  it.each([
    ['Divider', 2, ['setHorizontalRule']],
    ['Slide marker', 4, ['insertSlideMarker']],
  ])('clears the token, then runs the %s preset\'s own command', (_label, index, call) => {
    const pane = paneStub()
    /** @type {any[]} */ const cleared = []
    const host = /** @type {any} */ ({
      replaceRange: (start, end, text) => {
        cleared.push([start, end, text])
        expect(pane.calls).toEqual([]) // the token goes FIRST — a native insert never precedes it
      },
    })

    WysiwygSurface.macrosFor(null, pane, NOTE_CAPS)[index].run(host, token(4, 8))

    expect(cleared).toEqual([[4, 8, '']])
    expect(pane.calls).toEqual([['focus'], call, ['run']])
  })

  // The Fence preset is a `{` macro AND a target of the token's argument tail
  // (#118 bonus): `{fence=go` carries `go` past the picker into `run` as an
  // ordinary token argument, not a Fence-specific wire.
  describe('Fence — the language rides the token\'s argument tail', () => {
    it('clears the token, then sets a plain code block when no language was typed', () => {
      const pane = paneStub()
      /** @type {any[]} */ const cleared = []
      const host = /** @type {any} */ ({ replaceRange: (start, end, text) => { cleared.push([start, end, text]) } })

      WysiwygSurface.macrosFor(null, pane, NOTE_CAPS)[3].run(host, token(4, 9))

      expect(cleared).toEqual([[4, 9, '']])
      expect(pane.calls).toEqual([['focus'], ['setCodeBlock', undefined], ['run']])
    })

    it('tags the language when the trigger runs it with an argument — the `{fence=go` path', () => {
      const pane = paneStub()
      const host = /** @type {any} */ ({ replaceRange: () => {} })

      WysiwygSurface.macrosFor(null, pane, NOTE_CAPS)[3].run(host, token(4, 12), 'go')

      expect(pane.calls).toEqual([['focus'], ['setCodeBlock', { language: 'go' }], ['run']])
    })

    it('treats a bare separator (`{fence=`) as no language, same as none typed', () => {
      const pane = paneStub()
      const host = /** @type {any} */ ({ replaceRange: () => {} })

      WysiwygSurface.macrosFor(null, pane, NOTE_CAPS)[3].run(host, token(4, 10), '')

      expect(pane.calls).toEqual([['focus'], ['setCodeBlock', undefined], ['run']])
    })
  })

  // ONE CATALOG, MANY MOUNTS (#118). The workspace hands every mount the same
  // entries; what differs is the lens's published spec, and the filter is the
  // same rule for a catalog entry and a preset alike.

  it('leaves a NOTE mount\'s list exactly as it was — everything on offer is supported', () => {
    const macros = WysiwygSurface.macrosFor(catalogOf('Code', 'Diagram'), paneStub(), NOTE_CAPS)
    expect(macros.map((m) => m.label)).toEqual(['Code', 'Diagram', 'Table', 'Quote', 'Divider', 'Fence', 'Slide marker'])
  })

  it('drops every block-minting entry for a COMPOSER mount, keeping the flow presets', () => {
    const macros = WysiwygSurface.macrosFor(catalogOf('Code', 'Diagram'), paneStub(), COMPOSER_CAPS)
    expect(macros.map((m) => m.label)).toEqual(['Table', 'Quote', 'Divider', 'Fence', 'Slide marker'])
  })

  it('offers nothing at all to a mount that supports neither', () => {
    const caps = Object.freeze({ markdown: false, mentions: false, commands: false, blocks: false })
    expect(WysiwygSurface.macrosFor(catalogOf('Code'), paneStub(), caps, [verbOf('Web Clip')])).toEqual([])
  })

  /** @param {number} start @param {number} end */
  function token(start, end) {
    return /** @type {any} */ (Object.freeze({ provider: null, start, end, prefix: 'tab' }))
  }
})
