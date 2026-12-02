// @ts-check
// The 'code' kind's context-menu declaration: the Language flyout, whose accept
// COMMITS THROUGH THE WALL — one requestSetBlock carrying both the picked
// language and the `manual` detection method, so the server's detection
// pipeline never second-guesses a human's pick.
//
// Registration needs a TipTap runtime (NodeViewRegistry.register is an inert
// no-op without one), so a marker Node.create is seeded BEFORE the import, the
// way reference-node-view.test.js does.
import { describe, it, expect, beforeAll, afterAll, afterEach, vi } from 'vitest'
import { getBlockKind } from '../src/static/renderers/block-kinds.js'

// The enumeration is the registry's and has its own tests (context-menu-
// structure); here it is seeded so the assertions are about the FLYOUT's shape
// and its commit, not about which languages ship.
const REGISTERED = ['python', 'go', 'bash']
vi.mock('../src/static/renderers/highlighting.js', () => ({
  getLowlight: () => ({ listLanguages: () => REGISTERED }),
  listRegisteredLanguages: () => REGISTERED.slice().sort(),
  hastToHtml: () => '',
  applyHighlighting: () => {},
}))

const VENDOR = /** @type {any} */ (globalThis).TipTap

/** @type {any} */ let adapter

beforeAll(async () => {
  VENDOR.Node = { create: (/** @type {any} */ cfg) => ({ __node: cfg.name }) }
  VENDOR.mergeAttributes = (/** @type {any} */ a, /** @type {any} */ b) => Object.assign({}, a, b)
  await import('../src/static/lens/document-editor/surfaces/node-views/code-node-view.js')
  adapter = getBlockKind('code').renderer
})

afterAll(() => { delete VENDOR.Node; delete VENDOR.mergeAttributes })

/** A PM node as this adapter sees one. @param {object} attrs */
function nodeOf(attrs) {
  return { type: { name: 'sieve-code' }, attrs: Object.assign({ id: 'co-1', kind: 'code' }, attrs) }
}

/** @returns {{provider: any, patches: any[]}} a block-capable provider double */
function providerDouble() {
  /** @type {any[]} */ const patches = []
  return {
    patches,
    provider: { requestSetBlock: (/** @type {string} */ id, /** @type {any} */ patch) => { patches.push([id, patch]) } },
  }
}

describe('CodeNodeView.buildContextMenuItems — the Language flyout', () => {
  it('offers Language with the registry languages under it, Plain first', () => {
    const { provider } = providerDouble()
    const items = adapter.buildContextMenuItems({ node: nodeOf({ language: 'go' }), provider })
    const language = items.find((/** @type {any} */ i) => i.label === 'Language')
    expect(language).toBeTruthy()
    expect(Array.isArray(language.children)).toBe(true)
    expect(language.children[0].label).toBe('Plain')
    // The list is the highlighter's own registration, not a hand-written copy.
    const names = language.children.map((/** @type {any} */ c) => c.label)
    expect(names).toEqual(['Plain', 'bash', 'go', 'python'])
  })

  it('checkmarks the current language and only it', () => {
    const { provider } = providerDouble()
    const items = adapter.buildContextMenuItems({ node: nodeOf({ language: 'go' }), provider })
    const children = items.find((/** @type {any} */ i) => i.label === 'Language').children
    const active = children.filter((/** @type {any} */ c) => c.cls === 'ctx-item--active')
    expect(active.map((/** @type {any} */ c) => c.label)).toEqual(['go'])
  })

  it('accepting commits BOTH attrs in one patch: the pick, and detectionMethod manual', () => {
    const { provider, patches } = providerDouble()
    const items = adapter.buildContextMenuItems({ node: nodeOf({ language: '' }), provider })
    const children = items.find((/** @type {any} */ i) => i.label === 'Language').children
    children.find((/** @type {any} */ c) => c.label === 'go').action()
    expect(patches).toEqual([['co-1', { language: 'go', detectionMethod: 'manual' }]])
  })

  it('Plain commits an EMPTY language, still stamped manual', () => {
    const { provider, patches } = providerDouble()
    const items = adapter.buildContextMenuItems({ node: nodeOf({ language: 'go' }), provider })
    items.find((/** @type {any} */ i) => i.label === 'Language').children[0].action()
    expect(patches).toEqual([['co-1', { language: '', detectionMethod: 'manual' }]])
  })

  it('offers no Language entry to a mount whose provider cannot set a block', () => {
    const items = adapter.buildContextMenuItems({ node: nodeOf({ language: 'go' }), provider: {} })
    expect(items.find((/** @type {any} */ i) => i.label === 'Language')).toBeUndefined()
    // The header is still this kind's own.
    expect(items[0]).toEqual({ type: 'header', label: 'go block' })
  })
})

// `Copy source` is a NAMED VERB writing one text/plain payload, the Copy Link /
// Copy URL pattern — not a second clipboard handler. So what is pinned here is
// the payload (the LIVE text, no fence, no language line) and that it survives a
// mount that cannot be written to.
describe('CodeNodeView.buildContextMenuItems — the Copy source entry', () => {
  /** @returns {string[]} what writeText was called with, in order */
  function captureClipboard() {
    /** @type {string[]} */ const written = []
    vi.stubGlobal('navigator', { clipboard: { writeText: (/** @type {string} */ t) => { written.push(t); return Promise.resolve() } } })
    return written
  }

  afterEach(() => { vi.unstubAllGlobals() })

  /** @param {any} node @param {any} provider */
  function copyEntry(node, provider) {
    return adapter.buildContextMenuItems({ node, provider })
      .find((/** @type {any} */ i) => i.label === 'Copy source')
  }

  it('copies the LIVE PM text, not the debounced source attr', () => {
    const written = captureClipboard()
    const { provider } = providerDouble()
    const node = nodeOf({ source: 'stale' })
    node.textContent = 'fresh = 1\n'
    copyEntry(node, provider).action()
    expect(written).toEqual(['fresh = 1\n'])
  })

  it('falls back to the source attr for a node holding no PM text', () => {
    const written = captureClipboard()
    const { provider } = providerDouble()
    copyEntry(nodeOf({ source: 'from the attr' }), provider).action()
    expect(written).toEqual(['from the attr'])
  })

  it('copies the inner text alone — no fence, no language line', () => {
    const written = captureClipboard()
    const { provider } = providerDouble()
    const node = nodeOf({ language: 'go', source: 'package main' })
    copyEntry(node, provider).action()
    expect(written).toEqual(['package main'])
  })

  // It mutates nothing, so the readOnly/unwritable gate that removes Language and
  // Format must not remove this.
  it('survives a mount whose provider cannot set a block', () => {
    const labels = adapter.buildContextMenuItems({ node: nodeOf({ language: 'go', source: 'x' }), provider: {} })
      .map((/** @type {any} */ i) => i.label)
    expect(labels).toEqual(['go block', 'Copy source'])
  })

  it('is not offered by a block with no source at all', () => {
    const { provider } = providerDouble()
    expect(copyEntry(nodeOf({ source: '' }), provider)).toBeUndefined()
  })
})

// Format is CodeFormatAction's, and what it does with the node is asserted in
// code-format-action.test.js. What belongs here is the WIRING: that this kind
// hands the action its own node and the lens it is mounted in, and gates it on
// the same writability Language is gated on.
describe('CodeNodeView.buildContextMenuItems — the Format entry', () => {
  /** @param {string[]} languages a formatting service claiming these */
  function lensWith(languages) {
    return { codeFormattingService: { supports: (/** @type {string} */ l) => languages.includes(l) } }
  }

  /** @param {object} arg @param {string} arg.language @param {any} arg.provider @param {any} arg.lens */
  function menu({ language, provider, lens }) {
    return adapter.buildContextMenuItems({
      node: nodeOf({ language, source: 'x = 1' }),
      editorPane: { state: null },
      getPos: () => 1,
      provider,
      getEditor: () => lens,
    })
  }

  it('stands after Language for a supported language on an editable block', () => {
    const { provider } = providerDouble()
    const labels = menu({ language: 'json', provider, lens: lensWith(['json']) })
      .map((/** @type {any} */ i) => i.label)
    expect(labels).toEqual(['json block', 'Language', 'Format', 'Copy source'])
  })

  it('is absent for a language the service does not format', () => {
    const { provider } = providerDouble()
    const labels = menu({ language: 'go', provider, lens: lensWith(['json']) })
      .map((/** @type {any} */ i) => i.label)
    expect(labels).not.toContain('Format')
  })

  it('is absent to a mount whose provider cannot set a block', () => {
    const labels = menu({ language: 'json', provider: {}, lens: lensWith(['json']) })
      .map((/** @type {any} */ i) => i.label)
    expect(labels).toEqual(['json block', 'Copy source'])
  })

  it('is absent in a mount with no formatting service, and in a bare pane', () => {
    const { provider } = providerDouble()
    expect(menu({ language: 'json', provider, lens: {} })
      .map((/** @type {any} */ i) => i.label)).not.toContain('Format')
    expect(menu({ language: 'json', provider, lens: null })
      .map((/** @type {any} */ i) => i.label)).not.toContain('Format')
  })
})

describe('CodeNodeView — title attribute and labels', () => {
  it('declares title in attrs and parseAttrs so data-title round-trips through HTML parse', () => {
    expect(adapter.attrs.title.default).toBe('')
    const el = document.createElement('div')
    el.setAttribute('data-title', 'main.go')
    expect(adapter.attrs.title.parseHTML(el)).toBe('main.go')
    expect(adapter.parseAttrs({ source: 'x', language: 'go', title: 'main.go' }).title).toBe('main.go')
    expect(adapter.parseAttrs({ source: 'x' }).title).toBe('')
  })

  it('prefers title for the context-menu header and buildAiCtx, falling back to <lang> block / Code block when untitled', () => {
    const titled = nodeOf({ language: 'go', title: 'main.go', source: 'x' })
    expect(adapter.buildContextMenuItems({ node: titled, provider: {} })[0]).toEqual({ type: 'header', label: 'main.go' })
    expect(adapter.buildAiCtx(titled)).toEqual({ contextLabel: 'main.go' })

    const untitledLang = nodeOf({ language: 'go', title: '   ', source: 'x' })
    expect(adapter.buildContextMenuItems({ node: untitledLang, provider: {} })[0]).toEqual({ type: 'header', label: 'go block' })
    expect(adapter.buildAiCtx(untitledLang)).toEqual({ contextLabel: 'go block' })

    const untitledPlain = nodeOf({ language: 'unknown', title: '', source: 'x' })
    expect(adapter.buildContextMenuItems({ node: untitledPlain, provider: {} })[0]).toEqual({ type: 'header', label: 'Code block' })
    expect(adapter.buildAiCtx(untitledPlain)).toEqual({ contextLabel: 'Code block' })
  })
})
