// @ts-check
// diagram-renderer.test.js — DoD coverage for DiagramRenderer (the diagram
// kind's look-and-feel class, docs/design/archive/specs/2026-07-20-block-renderer-extraction.md
// Phase 2 / issue #45, the epic's pilot). Bare-page protocol: render() alone
//
// A `window.mermaid` STUB is installed before any render-mode build —
// DiagramRenderer.ensureMermaid() only injects a real <script> when
// window.mermaid is absent, and happy-dom's <script src> handling performs a
// SYNCHRONOUS fetch that throws when the connection is refused (no dev server
// here). The stub keeps every assertion about DiagramRenderer's own DOM/CSS.
import { describe, it, expect, beforeAll, beforeEach, afterEach, vi } from 'vitest'
import { DiagramRenderer } from '../src/static/renderers/diagram-renderer.js'
import { FakeHighlights } from './helpers/fake-highlights.js'
import { SieveBlock } from '../src/static/contract/sieve-block.js'
import { FakeLensHost } from './helpers/fake-lens-host.js'

/** @param {object} payload */
function blk(payload) { return new SieveBlock('diagram', payload) }

function clearInjectedStyles() {
  document.adoptedStyleSheets = []
  document.head.querySelectorAll('style[data-sieve-renderer]').forEach((el) => el.remove())
}

function installBareThemeVars() {
  const el = document.createElement('style')
  el.setAttribute('data-test-root-vars', '')
  el.textContent = `
    :root {
      --theme-bg: #1a1b26;
      --theme-bgDark: #16161e;
      --theme-bgAlt: #1e2030;
      --theme-bgLight: #24273a;
      --theme-border: #2a2b3d;
      --theme-border2: #3b4261;
      --theme-text: #c0caf5;
      --theme-textDim: #a9b1d6;
      --theme-fg2: #9aa5ce;
      --theme-fg3: #565f89;
      --theme-gutterLineColor: #3b4261;
      --theme-lineNumberColor: #565f89;
      --theme-accent: #7aa2f7;
      --theme-accentPrimary: #7aa2f7;
      --theme-accentGreen: #9ece6a;
      --theme-accentRed: #f7768e;
      --theme-monoFont: monospace;
    }
  `
  document.head.appendChild(el)
  return el
}

/** @param {{svg?: string}} [opts] */
function installMermaidStub(opts) {
  const svg = (opts && opts.svg) || '<svg xmlns="http://www.w3.org/2000/svg"><g class="edgeLabel"><text>Yes</text></g></svg>';
  const win = /** @type {any} */ (window)
  win.mermaid = {
    initialize() {},
    render() { return Promise.resolve({ svg }) },
  }
}

/** render() alone = the complete block. Scratch construction: (block) only,
 *  unless a lens host is handed. @param {object} attrs @param {FakeLensHost} [lensHost] */
function mount(attrs, lensHost) {
  const renderer = new DiagramRenderer(blk(attrs), null, undefined, lensHost ? { lensHost } : undefined)
  const dom = renderer.render()
  return { renderer, dom }
}

describe('DiagramRenderer (Phase 2 pilot — bare-page DoD)', () => {
  /** @type {HTMLStyleElement} */
  let rootVars

  beforeAll(() => { clearInjectedStyles() })
  beforeEach(() => { rootVars = installBareThemeVars() })
  afterEach(() => {
    rootVars.remove()
    document.body.innerHTML = ''
    const win = /** @type {any} */ (window)
    delete win.mermaid
  })

  it('registers its static styles exactly once across multiple instances (register-once contract)', () => {
    new DiagramRenderer(blk({}))
    new DiagramRenderer(blk({}))
    new DiagramRenderer(blk({}))
    const matches = document.adoptedStyleSheets.filter((sheet) =>
      Array.from(sheet.cssRules).some((rule) => rule.cssText.indexOf('.sieve-block--diagram') === 0))
    expect(matches.length).toBe(1)
  })

  it('render() builds edit-mode DOM styled purely from --theme-* vars — no app stylesheet required', () => {
    const { dom } = mount({ id: 'di-test', source: 'flowchart TD\n  A --> B', diagramType: 'mermaid', mode: 'edit' })
    document.body.appendChild(dom)

    expect(dom.className).toBe('sieve-block sieve-block--diagram sieve-typeset')
    expect(dom.querySelector('.sieve-block__body')).toBeTruthy()
    expect(dom.querySelector('.sieve-block__gutter')).toBeTruthy()
    expect(/** @type {HTMLElement} */ (dom.querySelector('.sieve-block__body')).hidden).toBe(false)
    expect(/** @type {HTMLElement} */ (dom.querySelector('.diagram-block__render')).hidden).toBe(true)

    const gutterSpan = dom.querySelector('.sieve-block__gutter span')
    expect(gutterSpan).toBeTruthy()
    expect(getComputedStyle(/** @type {Element} */ (gutterSpan)).color.toLowerCase()).toBe('#565f89')
  })

  it('exposes codeElement as the <code> element the adapter binds as ProseMirror contentDOM', () => {
    const { renderer, dom } = mount({ id: 'di-test', source: 'graph TD', diagramType: 'mermaid', mode: 'edit' })
    expect(renderer.codeElement).toBeTruthy()
    expect(renderer.codeElement?.tagName).toBe('CODE')
    expect(dom.contains(renderer.codeElement)).toBe(true)
  })

  it('render mode attaches the render body, shows the SVG, and patches the edgeLabel escape hatch into the SVG\'s own <style>', async () => {
    installMermaidStub()
    const { dom } = mount({ id: 'di-test', source: 'flowchart TD\n  A --> B', diagramType: 'mermaid', mode: 'render' })
    document.body.appendChild(dom)

    expect(dom.querySelector('.diagram-block__render')).toBeTruthy()
    expect(/** @type {HTMLElement} */ (dom.querySelector('.sieve-block__body')).hidden).toBe(true)
    expect(dom.querySelector('.diagram-block__loading')).toBeTruthy()

    await new Promise((resolve) => setTimeout(resolve, 0))

    const svg = dom.querySelector('.diagram-block__render svg')
    expect(svg).toBeTruthy()
    const style = svg?.querySelector('style')
    expect(style).toBeTruthy()
    expect(style?.textContent).toContain('.edgeLabel')
    expect(style?.textContent).toContain('var(--theme-text)')
  })

  it('update() records a mode transition only when attrs.mode actually changes (read via takeModeTransition)', () => {
    installMermaidStub()
    const { renderer } = mount({ id: 'di-test', source: 'graph TD', diagramType: 'mermaid', mode: 'edit' })

    renderer.update(blk({ id: 'di-test', source: 'graph TD; A-->B', diagramType: 'mermaid', mode: 'edit' }))
    expect(renderer.takeModeTransition()).toBeNull()

    renderer.update(blk({ id: 'di-test', source: 'graph TD; A-->B', diagramType: 'mermaid', mode: 'render' }))
    expect(renderer.takeModeTransition()).toEqual({ modeChangedTo: 'render' })
  })

  // ProseMirror is handed the edit surface's <code> as contentDOM. A contentDOM
  // that leaves the document reads to PM as content the user deleted, and it
  // dispatches a replace to match — so the mode flip switches visibility only.
  it('both mode surfaces stay attached across a flip; only visibility and the code element move with it', () => {
    installMermaidStub()
    const { renderer, dom } = mount({ id: 'di-test', source: 'graph TD', diagramType: 'mermaid', mode: 'edit' })
    document.body.appendChild(dom)
    const codeEl = renderer.codeElement
    const editBody = /** @type {HTMLElement} */ (dom.querySelector('.sieve-block__body'))
    const renderBody = /** @type {HTMLElement} */ (dom.querySelector('.diagram-block__render'))

    /** @param {'edit'|'render'} mode */
    const flipTo = (mode) => renderer.update(blk({ id: 'di-test', source: 'graph TD', diagramType: 'mermaid', mode }))

    flipTo('render')
    expect(dom.contains(editBody)).toBe(true)
    expect(dom.contains(renderBody)).toBe(true)
    expect(dom.contains(codeEl)).toBe(true)
    expect(editBody.hidden).toBe(true)
    expect(renderBody.hidden).toBe(false)

    flipTo('edit')
    expect(dom.contains(codeEl)).toBe(true)
    expect(renderer.codeElement).toBe(codeEl)
    expect(editBody.hidden).toBe(false)
    expect(renderBody.hidden).toBe(true)
  })

  it('a read-only diagram authored in edit mode still draws as a record, both surfaces attached', () => {
    installMermaidStub()
    const renderer = new DiagramRenderer(blk({ id: 'di-ro', source: 'graph TD', diagramType: 'mermaid', mode: 'edit' }), null, undefined, { readOnly: true })
    const dom = renderer.render()
    const editBody = /** @type {HTMLElement} */ (dom.querySelector('.sieve-block__body'))
    expect(dom.contains(renderer.codeElement)).toBe(true)
    expect(editBody.hidden).toBe(true)
    expect(/** @type {HTMLElement} */ (dom.querySelector('.diagram-block__render')).hidden).toBe(false)

    // An update must not walk a record back into an editable surface.
    renderer.update(blk({ id: 'di-ro', source: 'graph TD; A-->B', diagramType: 'mermaid', mode: 'edit' }))
    expect(editBody.hidden).toBe(true)
  })

  it('a read-only diagram shows its script for a revealed match, and its picture again after', () => {
    installMermaidStub()
    const renderer = new DiagramRenderer(blk({ source: 'graph TD\nA-->B', mode: 'render' }), null, undefined, { readOnly: true })
    const dom = renderer.render()
    const script = /** @type {HTMLElement} */ (dom.querySelector('.sieve-block__body'))
    const picture = /** @type {HTMLElement} */ (dom.querySelector('.diagram-block__render'))
    renderer.setTextMarks('find', [FakeHighlights.mark('A-->B', 0, 'code')])
    renderer.showCurrentMark('find', 0, false)
    expect([script.hidden, picture.hidden]).toEqual([true, false])
    renderer.showCurrentMark('find', 0, true)
    expect([script.hidden, picture.hidden, renderer.codeElement?.textContent]).toEqual([false, true, 'graph TD\nA-->B'])
    renderer.showCurrentMark('find', null, false)
    expect([script.hidden, picture.hidden]).toEqual([true, false])
  })

  it('syncGutterLineCount keeps the gutter line count current without a full update() call', () => {
    const { renderer, dom } = mount({ id: 'di-test', source: 'a', diagramType: 'mermaid', mode: 'edit' })
    const gutter = dom.querySelector('.sieve-block__gutter')
    expect(gutter?.childElementCount).toBe(1)

    renderer.syncGutterLineCount('a\nb\nc')
    expect(gutter?.childElementCount).toBe(3)
  })

  it('destroy() is safe to call and does not throw', () => {
    installMermaidStub()
    const { renderer } = mount({ id: 'di-test', source: 'graph TD', diagramType: 'mermaid', mode: 'render' })
    expect(() => renderer.destroy()).not.toThrow()
  })

  it('header exposes an engine <select> reflecting diagramType, with both engines', () => {
    const { dom } = mount({ id: 'di-test', source: 'graph TD', diagramType: 'plantuml', mode: 'edit' })
    const select = /** @type {HTMLSelectElement} */ (dom.querySelector('select.diagram-block__engine'))
    expect(select).toBeTruthy()
    expect(Array.from(select.options).map((o) => o.value)).toEqual(['mermaid', 'plantuml'])
    expect(select.value).toBe('plantuml')
  })

  it('picking an engine pushes diagramType through the provider (no source translation)', () => {
    /** @type {{id: string, patch: object}[]} */
    const pushes = []
    const provider = { requestSetBlock: (id, patch) => { pushes.push({ id, patch }) }, getBlock: () => null }
    const renderer = new DiagramRenderer(blk({ id: 'di-x', source: 'A->B', diagramType: 'mermaid', mode: 'edit' }), provider)
    const dom = renderer.render()
    const select = /** @type {HTMLSelectElement} */ (dom.querySelector('select.diagram-block__engine'))
    select.value = 'plantuml'
    select.dispatchEvent(new Event('change'))
    expect(pushes).toEqual([{ id: 'di-x', patch: { diagramType: 'plantuml' } }])
    // Re-picking the current engine is a no-op (no redundant push).
    const renderer2 = new DiagramRenderer(blk({ id: 'di-y', source: 'A->B', diagramType: 'mermaid', mode: 'edit' }), provider)
    renderer2.setDiagramType('mermaid')
    expect(pushes.length).toBe(1)
  })

  it('the header is mode-aware: edit holds the chip, engine and title field; render holds only the title', () => {
    const attrs = { id: 'di-h', source: 'graph TD', diagramType: 'mermaid', title: 'Request flow' }
    const edit = mount(Object.assign({}, attrs, { mode: 'edit' })).dom
    expect(edit.querySelector('.sieve-block__badge')?.textContent).toBe('diagram')
    expect(edit.querySelector('select.diagram-block__engine')).toBeTruthy()
    const input = /** @type {HTMLInputElement} */ (edit.querySelector('input.diagram-block__title-input'))
    expect(input.value).toBe('Request flow')
    expect(input.placeholder).toBe('Title…')
    expect(edit.querySelector('.diagram-block__title')).toBeNull()

    const render = mount(Object.assign({}, attrs, { mode: 'render' })).dom
    expect(render.querySelector('.sieve-block__badge')).toBeNull()
    expect(render.querySelector('select.diagram-block__engine')).toBeNull()
    expect(render.querySelector('input.diagram-block__title-input')).toBeNull()
    expect(render.querySelector('.diagram-block__title')?.textContent).toBe('Request flow')

    const untitled = mount(Object.assign({}, attrs, { mode: 'render', title: '' })).dom
    expect(untitled.querySelector('.diagram-block__title')).toBeNull()
  })

  it('the header\'s Edit / Render toggle is the shared one: it acts on mousedown without taking focus, pushes the mode, and is absent from a record', () => {
    installMermaidStub()
    /** @type {{id: string, patch: object}[]} */
    const pushes = []
    const provider = { requestSetBlock: (id, patch) => { pushes.push({ id, patch }) }, getBlock: () => null }
    const renderer = new DiagramRenderer(blk({ id: 'di-m', source: 'A->B', diagramType: 'mermaid', mode: 'render' }), provider)
    const dom = renderer.render()
    const buttons = Array.from(dom.querySelectorAll('.sieve-block__toggle .sieve-block__toggle-btn'))
    expect(buttons.map((b) => b.textContent?.trim())).toEqual(['Edit', 'Render'])
    const active = /** @type {HTMLElement} */ (dom.querySelector('.sieve-block__toggle-btn--active'))
    expect([active.textContent?.trim(), active.dataset.tone]).toEqual(['Render', 'green'])
    const down = new MouseEvent('mousedown', { button: 0, bubbles: true, cancelable: true })
    buttons[0].dispatchEvent(down)
    expect(down.defaultPrevented).toBe(true)
    expect(pushes).toEqual([{ id: 'di-m', patch: { mode: 'edit' } }])
    buttons[1].dispatchEvent(new MouseEvent('mousedown', { button: 0, bubbles: true, cancelable: true }))
    expect(pushes.length).toBe(1)

    const record = new DiagramRenderer(blk({ source: 'A->B', mode: 'render' }), null, undefined, { readOnly: true }).render()
    expect(record.querySelector('.sieve-block__toggle')).toBeNull()
  })

  it('the title field pushes a trimmed title once on change, and an unchanged title pushes nothing', () => {
    /** @type {{id: string, patch: object}[]} */
    const pushes = []
    const provider = { requestSetBlock: (id, patch) => { pushes.push({ id, patch }) }, getBlock: () => null, getUuid: () => 'doc-uuid' }
    const renderer = new DiagramRenderer(blk({ id: 'di-t', source: 'A->B', diagramType: 'mermaid', mode: 'edit', title: 'Old' }), provider)
    const dom = renderer.render()
    const input = /** @type {HTMLInputElement} */ (dom.querySelector('input.diagram-block__title-input'))
    input.value = 'Old'
    input.dispatchEvent(new Event('change'))
    expect(pushes).toEqual([])
    input.value = '  Request flow  '
    input.dispatchEvent(new Event('change'))
    expect(pushes).toEqual([{ id: 'di-t', patch: { title: 'Request flow' } }])
  })

  it('the title field keeps its keys and clipboard from the editor, and Escape restores the committed title', () => {
    const { dom } = mount({ id: 'di-e', source: 'A->B', diagramType: 'mermaid', mode: 'edit', title: 'Kept' })
    /** @type {string[]} */
    const leaked = []
    for (const type of ['keydown', 'paste', 'mousedown']) dom.addEventListener(type, () => { leaked.push(type) })
    const input = /** @type {HTMLInputElement} */ (dom.querySelector('input.diagram-block__title-input'))
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'z', ctrlKey: true, bubbles: true }))
    input.dispatchEvent(new Event('paste', { bubbles: true }))
    input.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }))
    expect(leaked).toEqual([])

    input.value = 'Discarded'
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(input.value).toBe('Kept')
  })
})

// A rendered diagram is a pure function of (engine, theme, source), and drawing
// it is expensive enough that ProseMirror recreating the NodeView — which it does
// on any decoration change, hover included — showed as a visible twitch: the SVG
// cleared to a spinner and faded back in. These pin that a repaint happens only
// when one of those inputs actually moved.
describe('DiagramRenderer — the rendered SVG is memoized', () => {
  /** @type {HTMLStyleElement} */
  let rootVars
  beforeEach(() => { rootVars = installBareThemeVars() })
  afterEach(() => {
    rootVars.remove()
    document.body.innerHTML = ''
    const win = /** @type {any} */ (window)
    delete win.mermaid
  })

  /** A mermaid whose every render is distinguishable, and which records what it
   *  was asked for. @returns {{sources: string[]}} */
  function installCountingMermaid() {
    /** @type {string[]} */
    const sources = []
    let n = 0
    const win = /** @type {any} */ (window)
    win.mermaid = {
      initialize() {},
      /** @param {string} _id @param {string} src */
      render(_id, src) {
        sources.push(src)
        return Promise.resolve({ svg: '<svg xmlns="http://www.w3.org/2000/svg" id="paint-' + (++n) + '"></svg>' })
      },
    }
    return { sources }
  }

  const settle = () => new Promise((resolve) => setTimeout(resolve, 0))
  /** @param {HTMLElement} dom */
  const svgIn = (dom) => dom.querySelector('.diagram-block__render svg')
  /** @param {HTMLElement} dom */
  const loadingIn = (dom) => dom.querySelector('.diagram-block__loading')

  it('an update carrying identical attrs leaves the painted SVG untouched', async () => {
    installCountingMermaid()
    const attrs = { id: 'di-mem-1', source: 'graph TD; memo --> same', diagramType: 'mermaid', mode: 'render' }
    const { renderer, dom } = mount(attrs)
    document.body.appendChild(dom)
    await settle()
    const painted = svgIn(dom)
    expect(painted).toBeTruthy()

    renderer.update(blk(Object.assign({}, attrs)))
    // Not "an equal SVG" — the SAME element. Anything else is a repaint the
    // user sees.
    expect(svgIn(dom)).toBe(painted)
    expect(loadingIn(dom)).toBeFalsy()
  })

  it('a second renderer over the same attrs paints from the cache, with no loading gap', async () => {
    const mermaid = installCountingMermaid()
    const attrs = { id: 'di-mem-2', source: 'graph TD; cache --> hit', diagramType: 'mermaid', mode: 'render' }
    const first = mount(attrs)
    document.body.appendChild(first.dom)
    await settle()
    const painted = svgIn(first.dom)
    expect(painted).toBeTruthy()

    // What a NodeView recreation is: a fresh renderer over unchanged attrs.
    // It must paint SYNCHRONOUSLY — a spinner between the two is the twitch.
    const second = mount(Object.assign({}, attrs))
    expect(loadingIn(second.dom)).toBeFalsy()
    expect(svgIn(second.dom)).toBeTruthy()
    expect(svgIn(second.dom)?.getAttribute('id')).toBe(painted?.getAttribute('id'))
    expect(mermaid.sources.length).toBe(1)
  })

  it('a title change leaves the painted SVG untouched — the title is not a render input', async () => {
    const mermaid = installCountingMermaid()
    const attrs = { id: 'di-mem-t', source: 'graph TD; title --> only', diagramType: 'mermaid', mode: 'render', title: 'Before' }
    const { renderer, dom } = mount(attrs)
    document.body.appendChild(dom)
    await settle()
    const painted = svgIn(dom)
    expect(painted).toBeTruthy()

    renderer.update(blk(Object.assign({}, attrs, { title: 'After' })))
    await settle()
    expect(svgIn(dom)).toBe(painted)
    expect(mermaid.sources.length).toBe(1)
    expect(dom.querySelector('.diagram-block__title')?.textContent).toBe('After')
  })

  it('a changed source repaints', async () => {
    installCountingMermaid()
    const attrs = { id: 'di-mem-3', source: 'graph TD; before --> x', diagramType: 'mermaid', mode: 'render' }
    const { renderer, dom } = mount(attrs)
    document.body.appendChild(dom)
    await settle()
    const first = svgIn(dom)?.getAttribute('id')

    renderer.update(blk(Object.assign({}, attrs, { source: 'graph TD; after --> y' })))
    await settle()
    expect(svgIn(dom)?.getAttribute('id')).not.toBe(first)
  })

  it('the host\'s redraw repaints, though engine and source are unchanged', async () => {
    const mermaid = installCountingMermaid()
    const lensHost = new FakeLensHost()
    const source = 'graph TD; theme --> swap'
    const { dom } = mount({ id: 'di-mem-4', source, diagramType: 'mermaid', mode: 'render' }, lensHost)
    document.body.appendChild(dom)
    await settle()
    const first = svgIn(dom)?.getAttribute('id')
    expect(mermaid.sources.filter((s) => s === source).length).toBe(1)

    lensHost.redraw()
    await settle()
    expect(mermaid.sources.filter((s) => s === source).length).toBe(2)
    expect(svgIn(dom)?.getAttribute('id')).not.toBe(first)
  })

  it('a document event repaints nothing: the redraw is heard only from the host', async () => {
    const mermaid = installCountingMermaid()
    const { dom } = mount({ id: 'di-mem-6', source: 'graph TD; deaf --> doc', diagramType: 'mermaid', mode: 'render' }, new FakeLensHost())
    document.body.appendChild(dom)
    await settle()
    document.dispatchEvent(new Event('sieve:invalidate-settings'))
    await settle()
    expect(mermaid.sources.length).toBe(1)
  })

  it('listens to its host from its render to its destroy', () => {
    installCountingMermaid()
    const lensHost = new FakeLensHost()
    const { renderer } = mount({ id: 'di-mem-7', source: 'graph TD; a --> b', diagramType: 'mermaid', mode: 'render' }, lensHost)
    expect(lensHost.redrawListeners).toBe(1)
    renderer.destroy()
    expect(lensHost.redrawListeners).toBe(0)
  })

  it('flipping to edit and back repaints nothing — the render surface was only hidden', async () => {
    const mermaid = installCountingMermaid()
    const attrs = { id: 'di-mem-5', source: 'graph TD; flip --> back', diagramType: 'mermaid', mode: 'render' }
    const { renderer, dom } = mount(attrs)
    document.body.appendChild(dom)
    await settle()
    const painted = svgIn(dom)

    renderer.update(blk(Object.assign({}, attrs, { mode: 'edit' })))
    renderer.update(blk(Object.assign({}, attrs, { mode: 'render' })))
    expect(svgIn(dom)).toBe(painted)
    expect(mermaid.sources.length).toBe(1)
  })
})

describe('DiagramRenderer.renderDiagramSvgEntry — engine-branched acquisition', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    const win = /** @type {any} */ (window)
    delete win.mermaid
  })

  /** @param {string} text */
  function stubFetch(text) {
    vi.stubGlobal('fetch', () => Promise.resolve({ ok: true, status: 200, text: () => Promise.resolve(text) }))
  }

  /** @param {string} text */
  function stubCountingFetch(text) {
    /** @type {string[]} */
    const calls = []
    vi.stubGlobal('fetch', (/** @type {any} */ url) => {
      calls.push(String(url))
      return Promise.resolve({ ok: true, status: 200, text: () => Promise.resolve(text) })
    })
    return { calls }
  }

  it('plantuml with svgAsset fetches the same-origin asset and returns an image/svg+xml entry', async () => {
    stubFetch('<svg id="puml"></svg>')
    const node = { attrs: { kind: 'diagram', diagramType: 'plantuml', svgAsset: '/ui/assets/doc-uuid/di-x.svg', source: '@startuml' } }
    const entry = await DiagramRenderer.renderDiagramSvgEntry(node, [])
    expect(entry).toEqual({ mimeType: 'image/svg+xml', content: '<svg id="puml"></svg>' })
  })

  it('plantuml with sieve URI svgAsset resolves and fetches the asset', async () => {
    stubFetch('<svg id="puml"></svg>')
    const node = { attrs: { kind: 'diagram', diagramType: 'plantuml', svgAsset: 'sieve://doc-uuid/di-x.svg', source: '@startuml' } }
    const entry = await DiagramRenderer.renderDiagramSvgEntry(node, [])
    expect(entry).toEqual({ mimeType: 'image/svg+xml', content: '<svg id="puml"></svg>' })
  })

  it('plantuml with a legacy relative svgAsset resolves against containerUuid argument without node attr', async () => {
    const f = stubCountingFetch('<svg id="puml"></svg>')
    const node = { attrs: { kind: 'diagram', diagramType: 'plantuml', svgAsset: '/di-x.svg', source: '@startuml' } }
    const entry = await DiagramRenderer.renderDiagramSvgEntry(node, [], 'doc-uuid')
    expect(entry).toEqual({ mimeType: 'image/svg+xml', content: '<svg id="puml"></svg>' })
    expect(f.calls).toContain('/ui/assets/doc-uuid/di-x.svg')
  })

  it('plantuml with a legacy relative svgAsset and no container rejects rather than fetching a broken route', async () => {
    const f = stubCountingFetch('<svg id="puml"></svg>')
    const node = { attrs: { kind: 'diagram', diagramType: 'plantuml', svgAsset: '/di-x.svg', source: '@startuml' } }
    await expect(DiagramRenderer.renderDiagramSvgEntry(node, [])).rejects.toThrow(/relative/)
    expect(f.calls).toEqual([])
  })

  it('plantuml with no svgAsset yields no entry (never rendered → nothing to extract)', async () => {
    const node = { attrs: { kind: 'diagram', diagramType: 'plantuml', svgAsset: '', source: '@startuml' } }
    expect(await DiagramRenderer.renderDiagramSvgEntry(node, [])).toBeNull()
  })

  // Mermaid draws a label's line break as HTML (`<br>`), which no XML parser reads; the entry is the SVG
  // as a file holds it, so an `<img>` of it draws.
  it.each([
    ['a plain diagram', '<svg id="mmd"></svg>', '<svg id="mmd"/>'],
    ['a label with a line break',
      '<svg id="mmd"><style>#mmd .a>p{x:1}</style><foreignObject><div xmlns="http://www.w3.org/1999/xhtml" title="a&amp;b">TDS<br>MOCK</div></foreignObject></svg>',
      '<svg id="mmd"><style>#mmd .a&gt;p{x:1}</style><foreignObject><div xmlns="http://www.w3.org/1999/xhtml" title="a&amp;b">TDS<br/>MOCK</div></foreignObject></svg>'],
  ])('mermaid renders locally via mermaid.render, %s serialised as XML', async (_name, svg, xml) => {
    installMermaidStub({ svg })
    const node = { attrs: { kind: 'diagram', diagramType: 'mermaid', source: 'graph TD; A["TDS<br/>MOCK"]-->B' } }
    expect(await DiagramRenderer.renderDiagramSvgEntry(node, [])).toEqual({ mimeType: 'image/svg+xml', content: xml })
  })
})

describe('DiagramRenderer — plantuml passive display branch', () => {
  /** @type {HTMLStyleElement} */
  let rootVars
  beforeEach(() => { rootVars = installBareThemeVars() })
  afterEach(() => {
    rootVars.remove()
    document.body.innerHTML = ''
    vi.unstubAllGlobals()
  })
  /** @param {string} text */
  function stubFetch(text) {
    vi.stubGlobal('fetch', () => Promise.resolve({ ok: true, status: 200, text: () => Promise.resolve(text) }))
  }
  const NOW = () => new Date().toISOString()

  // A plantuml render is the backend's: it re-renders what a theme change puts
  // out of date, so the client sends nothing back.
  it('a theme change pushes nothing for a rendered plantuml block', () => {
    stubFetch('<svg></svg>')
    /** @type {{id: string, patch: object}[]} */
    const pushes = []
    const provider = { requestSetBlock: (id, patch) => { pushes.push({ id, patch }) }, getBlock: () => null, getUuid: () => 'doc-uuid' }
    const lensHost = new FakeLensHost()
    const renderer = new DiagramRenderer(blk({ id: 'di-t', source: '@startuml\nA->B\n@enduml', diagramType: 'plantuml', mode: 'render', status: 'COMPLETE', svgAsset: 'sieve://doc-uuid/di-t.svg', createdAt: NOW() }), provider, undefined, { lensHost })
    document.body.appendChild(renderer.render())
    lensHost.redraw()
    expect(pushes).toEqual([])
  })

  it('PENDING shows the job-status spinner (no fetch, no error card)', () => {
    const { dom } = mount({ id: 'di-p', source: '@startuml\nA->B\n@enduml', diagramType: 'plantuml', mode: 'render', status: 'PENDING', createdAt: NOW() })
    document.body.appendChild(dom)
    expect(dom.querySelector('.diagram-block__spinner')).toBeTruthy()
    expect(dom.querySelector('.diagram-block__error')).toBeFalsy()
  })

  it.each([
    ['a record shows the source under the error card', true, 1],
    ['an editable block keeps its source for edit mode', false, 0],
  ])('ERROR: %s', (_name, readOnly, sources) => {
    const renderer = new DiagramRenderer(blk({ id: 'di-e', source: 'Alice -> Bob: hi', diagramType: 'plantuml', mode: 'render', status: 'ERROR', error: 'no server', createdAt: NOW() }),
      null, undefined, { readOnly })
    const dom = renderer.render()
    document.body.appendChild(dom)
    expect(dom.querySelector('.diagram-block__error-msg')?.textContent).toBe('no server')
    expect([...dom.querySelectorAll('.diagram-block__source')].map((el) => el.textContent)).toEqual(sources ? ['Alice -> Bob: hi'] : [])
  })

  it('COMPLETE fetches the svgAsset and inlines it into the panzoom wrap', async () => {
    stubFetch('<svg id="puml-live"></svg>')
    const { dom } = mount({ id: 'di-c', source: '@startuml\nA->B\n@enduml', diagramType: 'plantuml', mode: 'render', status: 'COMPLETE', svgAsset: 'sieve://doc-uuid/di-c.svg', createdAt: NOW() })
    document.body.appendChild(dom)
    await new Promise((r) => setTimeout(r, 0))
    const svg = dom.querySelector('.diagram-block__panzoom svg')
    expect(svg).toBeTruthy()
    expect(svg?.getAttribute('id')).toBe('puml-live')
  })

  it('COMPLETE with a legacy relative svgAsset resolves against provider container and fetches', async () => {
    const f = countingFetch('<svg id="puml-rel"></svg>')
    const fakeProvider = { getUuid: () => 'doc-uuid', requestSetBlock() {}, flush() {}, requestRetry() {} }
    const renderer = new DiagramRenderer(blk({
      id: 'di-rel', source: '@startuml\nA->B\n@enduml', diagramType: 'plantuml', mode: 'render',
      status: 'COMPLETE', svgAsset: '/di-rel.svg', createdAt: NOW(),
    }), /** @type {any} */ (fakeProvider))
    const dom = renderer.render()
    document.body.appendChild(dom)
    await settle()
    expect(f.calls).toContain('/ui/assets/doc-uuid/di-rel.svg')
    expect(dom.querySelector('.diagram-block__panzoom svg')).toBeTruthy()
  })

  it('COMPLETE with sieve URI svgAsset resolves foreign container and fetches', async () => {
    const f = countingFetch('<svg id="puml-foreign"></svg>')
    const { dom } = mount({
      id: 'di-foreign', source: '@startuml\nA->B\n@enduml', diagramType: 'plantuml', mode: 'render',
      status: 'COMPLETE', svgAsset: 'sieve://foreign-uuid/di-f.svg', createdAt: NOW(),
    })
    document.body.appendChild(dom)
    await settle()
    expect(f.calls).toContain('/ui/assets/foreign-uuid/di-f.svg')
    expect(dom.querySelector('.diagram-block__panzoom svg')).toBeTruthy()
  })

  /** A fetch that records every URL it was asked for. @param {string} text */
  function countingFetch(text) {
    /** @type {string[]} */
    const calls = []
    vi.stubGlobal('fetch', (/** @type {any} */ url) => {
      calls.push(String(url))
      return Promise.resolve({ ok: true, status: 200, text: () => Promise.resolve(text) })
    })
    return { calls }
  }

  const settle = () => new Promise((r) => setTimeout(r, 0))

  /** A COMPLETE plantuml block. The memo is keyed by source + asset URL + theme
   *  and NOT by block id — two blocks rendering the same source from the same
   *  URL are the same bytes — so each test needs its own `tag` to get a cache
   *  entry of its own. @param {string} tag */
  const puml = (tag) => ({
    id: 'di-' + tag, createdAt: NOW(),
    source: '@startuml\n' + tag + '->cache\n@enduml', diagramType: 'plantuml', mode: 'render',
    status: 'COMPLETE', svgAsset: '/ui/assets/doc-uuid/' + tag + '.svg',
  })

  // Recreation costs a NETWORK round trip here, so the memo matters more than it
  // does for mermaid.
  it('a recreated renderer paints the cached asset without fetching again', async () => {
    const f = countingFetch('<svg id="puml-memo"></svg>')
    const attrs = puml('memo')
    const first = mount(attrs)
    document.body.appendChild(first.dom)
    await settle()
    expect(first.dom.querySelector('.diagram-block__panzoom svg')).toBeTruthy()
    expect(f.calls.length).toBe(1)

    const second = mount(Object.assign({}, attrs))
    expect(second.dom.querySelector('.diagram-block__loading')).toBeFalsy()
    expect(second.dom.querySelector('.diagram-block__panzoom svg')).toBeTruthy()
    expect(f.calls.length).toBe(1)
  })

  it('a different svgAsset fetches again', async () => {
    const f = countingFetch('<svg id="puml-a"></svg>')
    const attrs = puml('memo-2')
    const first = mount(attrs)
    document.body.appendChild(first.dom)
    await settle()
    expect(f.calls.length).toBe(1)

    mount(Object.assign({}, attrs, { svgAsset: '/ui/assets/doc-uuid/memo-2b.svg' }))
    await settle()
    expect(f.calls.length).toBe(2)
  })

  // The asset is overwritten IN PLACE at a stable URL, and a theme switch is one
  // of the things that rewrites it — so the theme has to be part of what the
  // bytes are remembered under, or a recreation would serve the old theme's SVG.
  it('after a theme change a recreated renderer refetches rather than serving pre-theme bytes', async () => {
    const f = countingFetch('<svg id="puml-theme"></svg>')
    const lensHost = new FakeLensHost()
    const attrs = puml('memo-3')
    const first = mount(attrs, lensHost)
    document.body.appendChild(first.dom)
    await settle()
    expect(f.calls.length).toBe(1)

    lensHost.redraw()
    mount(Object.assign({}, attrs), lensHost)
    await settle()
    expect(f.calls.length).toBe(2)
  })

  it('ERROR shows the error card carrying the backend error attr', () => {
    const { dom } = mount({ id: 'di-e', source: '@startuml\nbad\n@enduml', diagramType: 'plantuml', mode: 'render', status: 'ERROR', error: 'server returned 502', createdAt: NOW() })
    document.body.appendChild(dom)
    const msg = dom.querySelector('.diagram-block__error-msg')
    expect(msg).toBeTruthy()
    expect(msg?.textContent).toContain('server returned 502')
  })
})

// The clipboard views of a diagram block, off the kind's NodeView adapter. Every
// mime a single-block copy composes reaches the OS clipboard, so an entry that
// carries no real content is data a foreign application pastes.
describe('diagram NodeView — the clipboard views of one block', () => {
  /** @type {any} */ let adapter

  beforeAll(async () => {
    const VENDOR = /** @type {any} */ (globalThis).TipTap
    Object.assign(VENDOR, {
      PluginKey: class PluginKey {},
      Extension: { create: (/** @type {any} */ o) => o },
      Node: { create: (/** @type {any} */ cfg) => ({ __node: cfg.name }) },
      mergeAttributes: (/** @type {any} */ a, /** @type {any} */ b) => Object.assign({}, a, b),
    })
    await import('../src/static/lens/document-editor/surfaces/node-views/diagram-node-view.js')
    adapter = (await import('../src/static/renderers/block-kinds.js')).getBlockKind('diagram').renderer
  })

  it('is the source and nothing else — no placeholder SVG for the OS clipboard', () => {
    const node = { type: { name: 'sieve-diagram' }, textContent: '', attrs: { source: 'graph TD; A-->B' } }
    expect(adapter.asContentEntry(node)).toEqual([
      { mimeType: 'text/plain', content: 'graph TD; A-->B' },
    ])
  })

  it('is nothing for a block with no source yet', () => {
    expect(adapter.asContentEntry({ type: { name: 'sieve-diagram' }, textContent: '', attrs: { source: '' } })).toBeNull()
  })
})
