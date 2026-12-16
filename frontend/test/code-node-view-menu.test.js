// @ts-check
// The 'code' kind's context-menu declaration: the Language flyout, whose accept
// COMMITS THROUGH THE WALL — one attrs update carrying both the picked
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

/** @returns {{updateAttributes: (patch: any) => void, patches: any[]}} the attrs update of a block a mount can write, recording each patch */
function updateDouble() {
  /** @type {any[]} */ const patches = []
  return { patches, updateAttributes: (/** @type {any} */ patch) => { patches.push(patch) } }
}

describe('CodeNodeView.buildContextMenuItems — the Language flyout', () => {
  it('offers Language with the registry languages under it, Plain first', () => {
    const { updateAttributes } = updateDouble()
    const items = adapter.buildContextMenuItems({ node: nodeOf({ language: 'go' }), updateAttributes })
    const language = items.find((/** @type {any} */ i) => i.label === 'Language')
    expect(language).toBeTruthy()
    expect(Array.isArray(language.children)).toBe(true)
    expect(language.children[0].label).toBe('Plain')
    // The list is the highlighter's own registration, not a hand-written copy.
    const names = language.children.map((/** @type {any} */ c) => c.label)
    expect(names).toEqual(['Plain', 'bash', 'go', 'python'])
  })

  it('checkmarks the current language and only it', () => {
    const { updateAttributes } = updateDouble()
    const items = adapter.buildContextMenuItems({ node: nodeOf({ language: 'go' }), updateAttributes })
    const children = items.find((/** @type {any} */ i) => i.label === 'Language').children
    const active = children.filter((/** @type {any} */ c) => c.cls === 'ctx-item--active')
    expect(active.map((/** @type {any} */ c) => c.label)).toEqual(['go'])
  })

  it('accepting commits BOTH attrs in one patch: the pick, and detectionMethod manual', () => {
    const { updateAttributes, patches } = updateDouble()
    const items = adapter.buildContextMenuItems({ node: nodeOf({ language: '' }), updateAttributes })
    const children = items.find((/** @type {any} */ i) => i.label === 'Language').children
    children.find((/** @type {any} */ c) => c.label === 'go').action()
    expect(patches).toEqual([{ language: 'go', detectionMethod: 'manual' }])
  })

  it('Plain commits an EMPTY language, still stamped manual', () => {
    const { updateAttributes, patches } = updateDouble()
    const items = adapter.buildContextMenuItems({ node: nodeOf({ language: 'go' }), updateAttributes })
    items.find((/** @type {any} */ i) => i.label === 'Language').children[0].action()
    expect(patches).toEqual([{ language: '', detectionMethod: 'manual' }])
  })

  it('offers no Language entry to a mount that cannot write the block', () => {
    const items = adapter.buildContextMenuItems({ node: nodeOf({ language: 'go' }), updateAttributes: null })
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

  /** @param {any} node @param {any} updateAttributes */
  function copyEntry(node, updateAttributes) {
    return adapter.buildContextMenuItems({ node, updateAttributes })
      .find((/** @type {any} */ i) => i.label === 'Copy source')
  }

  it('copies the LIVE PM text, not the debounced source attr', () => {
    const written = captureClipboard()
    const { updateAttributes } = updateDouble()
    const node = nodeOf({ source: 'stale' })
    node.textContent = 'fresh = 1\n'
    copyEntry(node, updateAttributes).action()
    expect(written).toEqual(['fresh = 1\n'])
  })

  it('falls back to the source attr for a node holding no PM text', () => {
    const written = captureClipboard()
    const { updateAttributes } = updateDouble()
    copyEntry(nodeOf({ source: 'from the attr' }), updateAttributes).action()
    expect(written).toEqual(['from the attr'])
  })

  it('copies the inner text alone — no fence, no language line', () => {
    const written = captureClipboard()
    const { updateAttributes } = updateDouble()
    const node = nodeOf({ language: 'go', source: 'package main' })
    copyEntry(node, updateAttributes).action()
    expect(written).toEqual(['package main'])
  })

  // It mutates nothing, so the readOnly/unwritable gate that removes Language and
  // Format must not remove this.
  it('survives a mount that cannot write the block', () => {
    const labels = adapter.buildContextMenuItems({ node: nodeOf({ language: 'go', source: 'x' }), updateAttributes: null })
      .map((/** @type {any} */ i) => i.label)
    expect(labels).toEqual(['go block', 'Copy source'])
  })

  it('is not offered by a block with no source at all', () => {
    const { updateAttributes } = updateDouble()
    expect(copyEntry(nodeOf({ source: '' }), updateAttributes)).toBeUndefined()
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

  /** @param {object} arg @param {string} arg.language @param {any} arg.updateAttributes @param {any} arg.lens */
  function menu({ language, updateAttributes, lens }) {
    return adapter.buildContextMenuItems({
      node: nodeOf({ language, source: 'x = 1' }),
      editorPane: { state: null },
      getPos: () => 1,
      updateAttributes,
      getEditor: () => lens,
    })
  }

  it('stands after Language for a supported language on an editable block', () => {
    const { updateAttributes } = updateDouble()
    const labels = menu({ language: 'json', updateAttributes, lens: lensWith(['json']) })
      .map((/** @type {any} */ i) => i.label)
    expect(labels).toEqual(['json block', 'Language', 'Format', 'Copy source'])
  })

  it('is absent for a language the service does not format', () => {
    const { updateAttributes } = updateDouble()
    const labels = menu({ language: 'go', updateAttributes, lens: lensWith(['json']) })
      .map((/** @type {any} */ i) => i.label)
    expect(labels).not.toContain('Format')
  })

  it('is absent to a mount that cannot write the block', () => {
    const labels = menu({ language: 'json', updateAttributes: null, lens: lensWith(['json']) })
      .map((/** @type {any} */ i) => i.label)
    expect(labels).toEqual(['json block', 'Copy source'])
  })

  it('is absent in a mount with no formatting service, and in a bare pane', () => {
    const { updateAttributes } = updateDouble()
    expect(menu({ language: 'json', updateAttributes, lens: {} })
      .map((/** @type {any} */ i) => i.label)).not.toContain('Format')
    expect(menu({ language: 'json', updateAttributes, lens: null })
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
    expect(adapter.buildContextMenuItems({ node: titled, updateAttributes: null })[0]).toEqual({ type: 'header', label: 'main.go' })
    expect(adapter.buildAiCtx(titled)).toEqual({ contextLabel: 'main.go' })

    const untitledLang = nodeOf({ language: 'go', title: '   ', source: 'x' })
    expect(adapter.buildContextMenuItems({ node: untitledLang, updateAttributes: null })[0]).toEqual({ type: 'header', label: 'go block' })
    expect(adapter.buildAiCtx(untitledLang)).toEqual({ contextLabel: 'go block' })

    const untitledPlain = nodeOf({ language: 'unknown', title: '', source: 'x' })
    expect(adapter.buildContextMenuItems({ node: untitledPlain, updateAttributes: null })[0]).toEqual({ type: 'header', label: 'Code block' })
    expect(adapter.buildAiCtx(untitledPlain)).toEqual({ contextLabel: 'Code block' })
  })
})
