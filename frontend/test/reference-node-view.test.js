// @ts-check
// The PM/app half of the 'reference' kind: the adapter's schema declaration and,
// mainly, WHAT THE OPEN GESTURE BECOMES.
//
// The renderer reports a target and names no mechanism; this adapter is where
// that turns into an action:
//   the target's address, whatever it names, → the lens host's tabs.open. Go
//     owns the address grammar and decides what opening it is, so this side
//     never parses. For a file, the context menu also offers Show in Files and
//     Export, the desktop's RevealAsset and ExportAsset.
//
// Registration needs a TipTap runtime (NodeViewRegistry.register is an inert
// no-op without one), so a marker Node.create is seeded BEFORE the import, the
// way node-view-registry.test.js does. The registered adapter is then read back
// out of the shared block-kind registry.
import { describe, it, expect, beforeAll, afterAll, beforeEach, afterEach, vi } from 'vitest'
import { getBlockKind } from '../src/static/renderers/block-kinds.js'
import { SummaryEditDialog } from '../src/static/lens/document-editor/summary-edit-dialog.js'
import { FakeLensHost } from './helpers/fake-lens-host.js'

const VENDOR = /** @type {any} */ (globalThis).TipTap

/** @type {any} */ let adapter

beforeAll(async () => {
  VENDOR.Node = { create: (/** @type {any} */ cfg) => ({ __node: cfg.name }) }
  VENDOR.mergeAttributes = (/** @type {any} */ a, /** @type {any} */ b) => Object.assign({}, a, b)
  await import('../src/static/lens/document-editor/surfaces/node-views/reference-node-view.js')
  adapter = getBlockKind('reference').renderer
})

afterAll(() => { delete VENDOR.Node; delete VENDOR.mergeAttributes })

/** A PM node as this adapter sees one. @param {object} attrs */
function nodeOf(attrs) {
  return { type: { name: 'sieve-reference' }, attrs: Object.assign({ id: 'ref-1', kind: 'reference' }, attrs) }
}

/** The per-block ctx the framework hands makeNodeView. */
function ctxFor(uuid) {
  return { blockService: null, getEditor: () => (uuid ? { uuid: uuid } : null) }
}

function mount(attrs, uuid) {
  const view = adapter.makeNodeView(nodeOf(attrs), {}, () => 0, ctxFor(uuid))
  document.body.appendChild(view.dom)
  return view
}

function dblclickChip() {
  const chip = /** @type {HTMLElement} */ (document.querySelector('.sieve-reference-chip'))
  chip.dispatchEvent(new MouseEvent('dblclick', { bubbles: true, cancelable: true }))
}

describe('reference NodeView — schema and policy', () => {
  it('registers the kind as a caret-stopping atom', () => {
    expect(adapter).toBeTruthy()
    expect(adapter.interactionPolicy).toEqual({ caretStop: true })
    expect(adapter.nodeConfig.atom).toBe(true)
    expect(adapter.nodeConfig.selectable).toBe(true)
    expect(adapter.nodeConfig.draggable).toBe(false)
    expect(adapter.getFriendlyName()).toBe('Reference')
  })

  it('declares the face under `cache` and NEVER `kind` — that name is the framework’s block kind', () => {
    // BASE_ATTRS declares `kind` on every sieve-* node as the BLOCK's kind, so a
    // processor may not reuse the name: declaring it here would shadow the block
    // kind and emit a second data-kind. The face — what this block points at or
    // holds — is ONE `cache` attr, a map, so a target's facts can never be
    // mistaken for the reference's own. There is no `src` either — `uri` is the
    // one address attr, whether this block points or holds.
    expect(Object.keys(adapter.attrs).sort())
      .toEqual(['cache', 'displayAs', 'error', 'rel', 'uri'])
    expect(Object.keys(adapter.attrs)).not.toContain('kind')
    // A wire envelope carrying the reserved name is ignored, and the cache rides
    // the data-* costume as JSON (the ai-block attachments pattern).
    expect(adapter.parseAttrs({ kind: 'reference', cache: { mime: 'text/yaml', bytes: '12' } }))
      .toEqual({ uri: '', cache: '{"mime":"text/yaml","bytes":"12"}', error: '', rel: '', displayAs: '' })
  })

  it('carries a quote\'s role and how it is drawn, so the block it draws is the quote', () => {
    const attrs = { uri: 'sieve://9f2b/x1', rel: 'target', displayAs: 'quote', cache: { quote: 'the scanner trims' } }
    expect(adapter.parseAttrs(attrs))
      .toEqual({ uri: 'sieve://9f2b/x1', cache: '{"quote":"the scanner trims"}', error: '', rel: 'target', displayAs: 'quote' })
    const view = mount(attrs, 'doc-1')
    expect(view.dom.querySelector('.reference-block__quote')?.textContent).toBe('the scanner trims')
  })

  it('copies as its coordinate, so a pasted chip can become a chip again — held or not', () => {
    expect(adapter.asContentEntry(nodeOf({ uri: 'sieve://9f2b' })))
      .toEqual([{ mimeType: 'text/plain', content: 'sieve://9f2b' }])
    // A held file's uri is a leaf address in this same document — copying it
    // still yields a coordinate, exactly as a pointing reference does.
    expect(adapter.asContentEntry(nodeOf({ uri: 'sieve://doc-1/swagger.yml', cache: { mime: 'text/yaml' } })))
      .toEqual([{ mimeType: 'text/plain', content: 'sieve://doc-1/swagger.yml' }])
    // An addressless reference has no text form.
    expect(adapter.asContentEntry(nodeOf({ uri: '' }))).toBe(null)
  })

  it('ignores every mutation — the renderer rewrites this subtree, none of it is PM’s', () => {
    const view = mount({ uri: 'sieve://9f2b', cache: { title: 'Auth Design' } }, 'doc-1')
    expect(view.ignoreMutation()).toBe(true)
    expect(view.renderer).toBeTruthy()   // marks the kind MIGRATED for the seam
  })
})

describe('reference NodeView — double click opens where it lives', () => {
  /** @type {FakeLensHost} */ let lensHost

  beforeEach(() => { document.body.innerHTML = ''; lensHost = new FakeLensHost() })

  afterEach(() => { document.body.innerHTML = '' })

  /** @param {object} attrs */
  function mountHosted(attrs) {
    const ctx = Object.assign(ctxFor('doc-1'), { renderOptions: { lensHost } })
    document.body.appendChild(adapter.makeNodeView(nodeOf(attrs), {}, () => 0, ctx).dom)
  }

  /** @param {object} attrs @returns {any[]} */
  const menuFor = (attrs) => adapter.buildContextMenuItems({ node: nodeOf(attrs), getEditor: () => ({ uuid: 'doc-1' }), lensHost })

  // The address is handed over whole, whatever it names: what opening it means
  // (the container, or the file) is the host's to decide.
  it.each([
    ['a reference: the coordinate, seeking nothing', { uri: 'sieve://9f2b', cache: { title: 'Auth Design' } }, '.sieve-reference-chip', [['sieve://9f2b', undefined]]],
    ['a quote: the coordinate, and the quoted text it seeks there', { uri: 'sieve://9f2b/x1', displayAs: 'quote', cache: { quote: 'TrimSpace erases the signal.' } }, '.reference-block__quote', [['sieve://9f2b/x1', 'TrimSpace erases the signal.']]],
    ['a held file: its address, never a path or a URL', { uri: 'sieve://doc-1/swagger.yml', cache: { title: 'Payments API', mime: 'text/yaml' } }, '.sieve-reference-chip', [['sieve://doc-1/swagger.yml', undefined]]],
    ['a pointer at an asset: its address', { uri: 'sieve://doc-2/hello-world.rs', cache: { title: 'hello-world.rs', mime: 'sieve/asset' } }, '.sieve-reference-chip', [['sieve://doc-2/hello-world.rs', undefined]]],
  ])('hands the host %s to open', (_name, attrs, drawn, calls) => {
    mountHosted(attrs)
    const el = /** @type {HTMLElement} */ (document.querySelector(drawn))
    el.dispatchEvent(new MouseEvent('dblclick', { bubbles: true, cancelable: true }))
    expect(lensHost.tabs.open.mock.calls).toEqual(calls)
    expect(lensHost.desktop.RevealAsset).not.toHaveBeenCalled()
  })

  it('does nothing for a block that addresses nothing', () => {
    mountHosted({})
    dblclickChip()
    expect(lensHost.tabs.open).not.toHaveBeenCalled()
  })

  it('a node view mounted with no host opens nothing, never a throw', () => {
    mount({ uri: 'sieve://9f2b', cache: { title: 'Auth Design' } }, 'doc-1')
    expect(() => dblclickChip()).not.toThrow()
  })

  it.each([
    ['Show in Files', 2, 'RevealAsset', 'the file reveals nothing'],
    ['Export…', 3, 'ExportAsset', 'the file exports nothing'],
  ])('%s that Go refuses is warned about with the address', async (_label, index, verb, message) => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    lensHost.desktop[verb].mockRejectedValueOnce(new Error('no file manager'))
    menuFor({ uri: 'sieve://doc-1/swagger.yml', cache: { mime: 'text/yaml' } })[index].action()
    await Promise.resolve()
    await Promise.resolve()
    expect(warn.mock.calls.map((c) => [String(c[0]).includes(message), c[1]])).toEqual([[true, 'sieve://doc-1/swagger.yml']])
    warn.mockRestore()
  })

  it('offers the same one verb from the context menu, and the file verbs for a file', () => {
    const cites = menuFor({ uri: 'sieve://9f2b' })
    expect(cites[0]).toEqual({ type: 'header', label: 'Reference' })
    expect(cites.map((/** @type {any} */ i) => i.label)).toEqual(['Reference', 'Open Reference', 'Copy Address'])
    cites[1].action()
    expect(lensHost.tabs.open.mock.calls).toEqual([['sieve://9f2b', undefined]])

    const holds = menuFor({ uri: 'sieve://doc-1/swagger.yml', cache: { mime: 'text/yaml' } })
    expect(holds.map((/** @type {any} */ i) => i.label)).toEqual(['Reference', 'Open File', 'Show in Files', 'Export…', 'Copy Filename'])
    holds[1].action()
    holds[2].action()
    holds[3].action()
    expect([lensHost.tabs.open.mock.calls[1], lensHost.desktop.RevealAsset.mock.calls, lensHost.desktop.ExportAsset.mock.calls]).toEqual([
      ['sieve://doc-1/swagger.yml', undefined], [['sieve://doc-1/swagger.yml']], [['sieve://doc-1/swagger.yml']],
    ])

    const asset = menuFor({ uri: 'sieve://doc-2/hello-world.rs', cache: { mime: 'sieve/asset' } })
    expect(asset.map((/** @type {any} */ i) => i.label)).toEqual(['Reference', 'Open File', 'Show in Files', 'Export…', 'Copy Address'])

    // A block addressing nothing offers the header alone — no action that lies.
    expect(adapter.buildContextMenuItems({ node: nodeOf({}), getEditor: () => null }).length).toBe(1)
  })
})

describe('reference NodeView — Set Summary… on a held file', () => {
  const HELD = { uri: 'sieve://doc-1/board.pdf', cache: { title: 'board.pdf', mime: 'application/pdf', bytes: '9' } }

  afterEach(() => { SummaryEditDialog.shared().close() })

  /** @param {object} attrs @param {any} [updateAttributes] */
  function labelsOf(attrs, updateAttributes) {
    return adapter.buildContextMenuItems({ node: nodeOf(attrs), updateAttributes, getEditor: () => ({ uuid: 'doc-1' }) })
      .map((/** @type {any} */ i) => i.label)
  }

  it('is offered on a held file in a mount that can write its block, and not on a pointer or in one that cannot', () => {
    const updateAttributes = vi.fn()
    expect(labelsOf(HELD, updateAttributes)).toContain('Set Summary…')
    expect(labelsOf({ uri: 'sieve://9f2b', cache: { title: 'Auth Design', mime: 'sieve/note' } }, updateAttributes)).not.toContain('Set Summary…')
    expect(labelsOf(HELD, undefined)).not.toContain('Set Summary…')
    expect(labelsOf(HELD, null)).not.toContain('Set Summary…')
  })

  it.each([
    ['saving sends the whole face with the new summary', 'Q3 board pack, final', 'Q3 board pack, final'],
    ['clearing sends an empty summary, for Go to refill', '   ', ''],
  ])('%s', (_name, typed, sent) => {
    const updateAttributes = vi.fn()
    const items = adapter.buildContextMenuItems({ node: nodeOf(HELD), updateAttributes, getEditor: () => ({ uuid: 'doc-1' }) })
    items.find((/** @type {any} */ i) => i.label === 'Set Summary…').action()

    const input = /** @type {HTMLTextAreaElement} */ (document.querySelector('.summary-edit-popup textarea'))
    input.value = typed
    input.dispatchEvent(new Event('input'))
    const save = /** @type {HTMLButtonElement} */ (document.querySelector('.summary-edit-popup .ask-popup__send'))
    save.click()

    expect(updateAttributes.mock.calls).toEqual([[{ cache: Object.assign({}, HELD.cache, { summary: sent }) }]])
  })
})
