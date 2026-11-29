// @ts-check
// block-renderer.test.js — DoD coverage for BlockRenderer's default
// fillTitle/fillBody (the body/title pull-back,
// docs/design/archive/specs/2026-07-20-block-renderer-extraction.md "Body/title
// pull-back", DEFECT SEC-B / issue #48). Exercised against the REAL
// AiBlockRenderer / WebClipRenderer classes (both inherit these defaults
// unmodified) rather than a throwaway subclass, so this suite proves the
// exact kinds the defect named actually get the fix.
import { describe, it, expect, beforeAll, afterAll, beforeEach, afterEach, vi } from 'vitest'
import MarkdownIt from 'markdown-it'
import { AiBlockRenderer } from '../src/static/renderers/ai-block-renderer.js'
import { WebClipRenderer } from '../src/static/renderers/web-clip-renderer.js'
import { SieveBlock } from '../src/static/contract/sieve-block.js'
import { ProseRenderer } from '../src/static/renderers/prose-renderer.js'
import { CodeRenderer } from '../src/static/renderers/code-renderer.js'
import { LogRenderer } from '../src/static/renderers/log-renderer.js'
import { DiagramRenderer } from '../src/static/renderers/diagram-renderer.js'
import { FakeHighlights } from './helpers/fake-highlights.js'

function clearInjectedStyles() {
  document.adoptedStyleSheets = []
  document.head.querySelectorAll('style[data-sieve-renderer]').forEach((el) => el.remove())
}

describe('BlockRenderer default fillTitle/fillBody', () => {
  beforeAll(() => {
    /** @type {any} */ (globalThis).TipTap = /** @type {any} */ (globalThis).TipTap || {}
    Object.assign(/** @type {any} */ (globalThis).TipTap, { MarkdownIt })
  })
  afterAll(() => {
    delete /** @type {any} */ (globalThis).TipTap.MarkdownIt
  })
  beforeEach(() => { clearInjectedStyles() })

  it('fillTitle renders markdown (feature parity) and marks the container sieve-rendered-content', () => {
    const renderer = new AiBlockRenderer(new SieveBlock('ai-block', {}))
    const el = document.createElement('div')
    renderer.fillTitle(el, 'What does `foo()` do?')
    expect(el.innerHTML).toContain('<code>foo()</code>')
    expect(el.classList.contains('sieve-rendered-content')).toBe(true)
  })

  it('SECURITY (DEFECT SEC-B, #48): AiBlockRenderer.fillTitle — a hostile question with <img onerror> stays inert', () => {
    const renderer = new AiBlockRenderer(new SieveBlock('ai-block', {}))
    const el = document.createElement('div')
    const hostile = '<img src=x onerror="window.__pwnedTitle = true">'
    renderer.fillTitle(el, hostile)
    expect(el.querySelector('img')).toBeNull()
    expect(el.innerHTML).toContain('&lt;img')
    expect(/** @type {any} */ (window).__pwnedTitle).toBeUndefined()
  })

  it('SECURITY (DEFECT SEC-B, #48): WebClipRenderer.fillTitle — a hostile fetched-page title with <script> stays inert', () => {
    const renderer = new WebClipRenderer(new SieveBlock('web-clip', {}))
    const el = document.createElement('div')
    const hostile = '<script>window.__pwnedTitle2 = true</script>'
    renderer.fillTitle(el, hostile)
    expect(el.querySelector('script')).toBeNull()
    expect(el.innerHTML).not.toContain('<script>')
    expect(/** @type {any} */ (window).__pwnedTitle2).toBeUndefined()
  })

  it('fillBody (bare page, no PM/editor) renders markdown for a future non-PM host', () => {
    const renderer = new AiBlockRenderer(new SieveBlock('ai-block', {}))
    const el = document.createElement('div')
    renderer.fillBody(el, 'A response with **bold** text and a [link](https://example.com).')
    expect(el.innerHTML).toContain('<strong>bold</strong>')
    expect(el.innerHTML).toContain('<a href="https://example.com">link</a>')
  })

  it('fillBody falls back to an empty paragraph for empty markdown', () => {
    const renderer = new WebClipRenderer(new SieveBlock('web-clip', {}))
    const el = document.createElement('div')
    renderer.fillBody(el, '')
    expect(el.innerHTML).toBe('<p></p>')
  })

  it('SECURITY (DEFECT SEC-B, #48): fillBody — hostile markdown body content stays inert', () => {
    const renderer = new WebClipRenderer(new SieveBlock('web-clip', {}))
    const el = document.createElement('div')
    renderer.fillBody(el, '<img src=x onerror="window.__pwnedBody = true">')
    expect(el.querySelector('img')).toBeNull()
    expect(/** @type {any} */ (window).__pwnedBody).toBeUndefined()
  })
})

// A block's OUTER margin is the framework's (editor.css .sieve-block,
// .sieve-node), one value for every kind: no kind's stylesheet sets one on its
// root. Its inner parts' margins are its own.
describe("a kind's root outer margin", () => {
  it.each(['ai-block', 'code', 'command-result', 'diagram', 'log', 'prose', 'reference', 'smart-card', 'smart-image', 'web-clip'])(
    '%s sets none on its root', async (kind) => {
      const { getBlockRenderer } = await import('../src/static/renderers/block-renderers.js')
      const Renderer = /** @type {any} */ (getBlockRenderer(kind))
      const roots = String(Renderer.rootClass).split(/\s+/).filter(Boolean).map((c) => '.' + c)
      const sheet = String(Renderer.styles).replace(/\/\*[\s\S]*?\*\//g, '')
      /** @type {string[]} */
      const found = []
      for (const [, selectors, body] of sheet.matchAll(/([^{}]+)\{([^}]*)\}/g)) {
        const onRoot = selectors.split(',').some((sel) => roots.includes(sel.trim()))
        if (onRoot && /(^|;|\s)margin(-top|-bottom)?\s*:/.test(body)) found.push(selectors.trim())
      }
      expect(found).toEqual([])
    })
})

describe('a renderer that is the block draws its own find marks', () => {
  beforeAll(() => {
    /** @type {any} */ (globalThis).TipTap = /** @type {any} */ (globalThis).TipTap || {}
    Object.assign(/** @type {any} */ (globalThis).TipTap, { MarkdownIt })
  })
  afterAll(() => { delete /** @type {any} */ (globalThis).TipTap.MarkdownIt })
  afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); document.body.innerHTML = '' })

  /** A record of `Renderer` over `attrs`, with its text written as a record view writes it.
   *  @param {any} Renderer @param {string} kind @param {Record<string, any>} attrs */
  const drawn = (Renderer, kind, attrs) => {
    const renderer = new Renderer(new SieveBlock(kind, Object.assign({ id: 'b1' }, attrs)), null, undefined, { readOnly: true })
    document.body.appendChild(renderer.render())
    if (renderer.codeElement) renderer.codeElement.textContent = attrs.source
    return renderer
  }

  it.each([
    ['prose', ProseRenderer, { content: 'a *b* a' }, 'prose'],
    ['code', CodeRenderer, { source: 'a b a' }, 'code'],
    ['log', LogRenderer, { source: 'a b a' }, 'code'],
    ['diagram', DiagramRenderer, { source: 'a b a', mode: 'edit' }, 'code'],
  ])('%s: draws the marks for its own id in its text, shows the current one and brings it into view', (_kind, Renderer, attrs, cls) => {
    const fake = new FakeHighlights().install()
    const renderer = drawn(Renderer, _kind, attrs)
    const marks = [FakeHighlights.mark('a', 0, cls), FakeHighlights.mark('a', 1, cls), FakeHighlights.mark('b', 0, 'label')]
    renderer.setTextMarks('find', 'other', marks)
    expect(fake.find().all).toEqual([])
    renderer.setTextMarks('find', 'b1', marks)
    expect(fake.find()).toEqual({ all: ['a', 'a'], current: [] })
    /** @type {string[]} */ const scrolled = []
    vi.spyOn(Element.prototype, 'scrollIntoView').mockImplementation(function () { scrolled.push(this === renderer.root ? 'block' : 'mark') })
    renderer.showCurrentMark('find', 'b1', 1)
    renderer.showCurrentMark('find', 'b1', 2)
    expect([fake.find().current, scrolled]).toEqual([[], ['mark', 'block']])
    renderer.showCurrentMark('find', 'b1', 0)
    expect(fake.find().current).toEqual(['a'])
    renderer.setTextMarks('find', 'b1', [])
    expect(fake.find()).toEqual({ all: [], current: [] })
  })

  it('prose draws its marks again when it redraws its body', () => {
    const fake = new FakeHighlights().install()
    const renderer = drawn(ProseRenderer, 'prose', { content: 'one' })
    renderer.setTextMarks('find', 'b1', [FakeHighlights.mark('two', 0, 'prose')])
    expect(fake.find().all).toEqual([])
    renderer.update(new SieveBlock('prose', { id: 'b1', content: 'one two' }))
    expect(fake.find().all).toEqual(['two'])
  })
})
