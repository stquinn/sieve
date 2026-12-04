// @ts-check
// The PM/app half of the 'reference' kind: the adapter's schema declaration and,
// mainly, WHAT THE OPEN GESTURE BECOMES.
//
// The renderer reports a target and names no mechanism; this adapter is where
// that turns into an action:
//   points (uri, not held) → the container, through workspace.openAddress. Go
//     owns the address grammar, so this side never parses.
//   holds  (mime — this block's own uri names bytes it holds) → the file,
//     through workspace.openFile, handed the same opaque address. Show in Files,
//     from the context menu, reveals the document's directory.
//
// Registration needs a TipTap runtime (NodeViewRegistry.register is an inert
// no-op without one), so a marker Node.create is seeded BEFORE the import, the
// way node-view-registry.test.js does. The registered adapter is then read back
// out of the shared block-kind registry.
import { describe, it, expect, beforeAll, afterAll, beforeEach, afterEach, vi } from 'vitest'
import { getBlockKind } from '../src/static/renderers/block-kinds.js'
import { SummaryEditDialog } from '../src/static/lens/document-editor/summary-edit-dialog.js'

const VENDOR = /** @type {any} */ (globalThis).TipTap
const W = /** @type {any} */ (globalThis)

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
  /** @type {any} */ let openAddress
  /** @type {any} */ let openFile
  /** @type {any} */ let revealFile
  /** @type {any} */ let exportFile

  beforeEach(() => {
    openAddress = vi.fn()
    openFile = vi.fn()
    revealFile = vi.fn()
    exportFile = vi.fn()
    W.sieveWorkspace = { openAddress: openAddress, openFile: openFile, revealFile: revealFile, exportFile: exportFile, activeEditor: null }
  })

  afterEach(() => {
    delete W.sieveWorkspace
    delete W.sieveShowInFiles
    document.body.innerHTML = ''
  })

  it.each([
    ['a reference: the coordinate, seeking nothing', { uri: 'sieve://9f2b', cache: { title: 'Auth Design' } }, '.sieve-reference-chip', [['sieve://9f2b', undefined]]],
    ['a quote: the coordinate, and the quoted text it seeks there', { uri: 'sieve://9f2b/x1', displayAs: 'quote', cache: { quote: 'TrimSpace erases the signal.' } }, '.reference-block__quote', [['sieve://9f2b/x1', 'TrimSpace erases the signal.']]],
  ])('POINTS: hands the workspace %s, and opens no file', (_name, attrs, drawn, calls) => {
    mount(attrs, 'doc-1')
    const el = /** @type {HTMLElement} */ (document.querySelector(drawn))
    el.dispatchEvent(new MouseEvent('dblclick', { bubbles: true, cancelable: true }))
    expect(openAddress.mock.calls).toEqual(calls)
    expect(openFile).not.toHaveBeenCalled()
  })

  it('HOLDS: hands the workspace the file’s address to open — never a path or a URL', () => {
    mount({ uri: 'sieve://doc-1/swagger.yml', cache: { title: 'Payments API', mime: 'text/yaml' } }, 'doc-1')
    dblclickChip()
    expect(openAddress).not.toHaveBeenCalled()
    expect(openFile.mock.calls).toEqual([['sieve://doc-1/swagger.yml']])
    expect(revealFile).not.toHaveBeenCalled()
  })

  it('a pointer at an asset opens the asset as a file — it names one, though it holds none', () => {
    mount({ uri: 'sieve://doc-2/hello-world.rs', cache: { title: 'hello-world.rs', mime: 'sieve/asset' } }, 'doc-1')
    dblclickChip()
    expect(openAddress).not.toHaveBeenCalled()
    expect(openFile.mock.calls).toEqual([['sieve://doc-2/hello-world.rs']])
    const items = adapter.buildContextMenuItems({ node: nodeOf({ uri: 'sieve://doc-2/hello-world.rs', cache: { mime: 'sieve/asset' } }), getEditor: () => ({ uuid: 'doc-1' }) })
    expect(items.map((/** @type {any} */ i) => i.label)).toEqual(['Reference', 'Open File', 'Show in Files', 'Export…', 'Copy Address'])
    items[2].action()
    expect(revealFile.mock.calls).toEqual([['sieve://doc-2/hello-world.rs']])
    items[3].action()
    expect(exportFile.mock.calls).toEqual([['sieve://doc-2/hello-world.rs']])
  })

  it('does nothing for a block that addresses nothing', () => {
    mount({}, 'doc-1')
    dblclickChip()
    expect(openAddress).not.toHaveBeenCalled()
    expect(openFile).not.toHaveBeenCalled()
    expect(revealFile).not.toHaveBeenCalled()
  })

  it('offers the same one rule from the context menu', () => {
    const cites = adapter.buildContextMenuItems({ node: nodeOf({ uri: 'sieve://9f2b' }), getEditor: () => ({ uuid: 'doc-1' }) })
    expect(cites[0]).toEqual({ type: 'header', label: 'Reference' })
    expect(cites.map((/** @type {any} */ i) => i.label)).toEqual(['Reference', 'Open Reference', 'Copy Address'])
    cites[1].action()
    expect(openAddress.mock.calls).toEqual([['sieve://9f2b', undefined]])

    const holds = adapter.buildContextMenuItems({ node: nodeOf({ uri: 'sieve://doc-1/swagger.yml', cache: { mime: 'text/yaml' } }), getEditor: () => ({ uuid: 'doc-1' }) })
    expect(holds.map((/** @type {any} */ i) => i.label)).toEqual(['Reference', 'Open File', 'Show in Files', 'Export…', 'Copy Filename'])
    holds[1].action()
    expect(openFile.mock.calls).toEqual([['sieve://doc-1/swagger.yml']])
    holds[2].action()
    expect(revealFile.mock.calls).toEqual([['sieve://doc-1/swagger.yml']])
    holds[3].action()
    expect(exportFile.mock.calls).toEqual([['sieve://doc-1/swagger.yml']])

    // A block addressing nothing offers the header alone — no action that lies.
    expect(adapter.buildContextMenuItems({ node: nodeOf({}), getEditor: () => null }).length).toBe(1)
  })
})

describe('reference NodeView — Set Summary… on a held file', () => {
  const HELD = { uri: 'sieve://doc-1/board.pdf', cache: { title: 'board.pdf', mime: 'application/pdf', bytes: '9' } }

  afterEach(() => { SummaryEditDialog.shared().close() })

  /** @param {object} attrs @param {any} [provider] */
  function labelsOf(attrs, provider) {
    return adapter.buildContextMenuItems({ node: nodeOf(attrs), provider: provider, getEditor: () => ({ uuid: 'doc-1' }) })
      .map((/** @type {any} */ i) => i.label)
  }

  it('is offered on a held file with a provider, and not on a pointer or without one', () => {
    const provider = { requestSetBlock: vi.fn() }
    expect(labelsOf(HELD, provider)).toContain('Set Summary…')
    expect(labelsOf({ uri: 'sieve://9f2b', cache: { title: 'Auth Design', mime: 'sieve/note' } }, provider)).not.toContain('Set Summary…')
    expect(labelsOf(HELD, undefined)).not.toContain('Set Summary…')
    expect(labelsOf(HELD, {})).not.toContain('Set Summary…')
  })

  it.each([
    ['saving sends the whole face with the new summary', 'Q3 board pack, final', 'Q3 board pack, final'],
    ['clearing sends an empty summary, for Go to refill', '   ', ''],
  ])('%s', (_name, typed, sent) => {
    const provider = { requestSetBlock: vi.fn() }
    const items = adapter.buildContextMenuItems({ node: nodeOf(HELD), provider: provider, getEditor: () => ({ uuid: 'doc-1' }) })
    items.find((/** @type {any} */ i) => i.label === 'Set Summary…').action()

    const input = /** @type {HTMLTextAreaElement} */ (document.querySelector('.summary-edit-popup textarea'))
    input.value = typed
    input.dispatchEvent(new Event('input'))
    const save = /** @type {HTMLButtonElement} */ (document.querySelector('.summary-edit-popup .ask-popup__send'))
    save.click()

    expect(provider.requestSetBlock.mock.calls).toEqual([['ref-1', { cache: Object.assign({}, HELD.cache, { summary: sent }) }]])
  })
})
