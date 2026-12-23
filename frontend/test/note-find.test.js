// @ts-check
// note-find.test.js — find in a note, drawn by what drew each block: a node
// view's renderer for a structured block or a projected element, a
// NativeProseMarks for prose ProseMirror draws natively, and the ai-block's
// question elements and a page's transcript by the views their renderers drew
// them with. A page among the note's blocks is pinned here too, as the one
// suite holding a note on the real stack: what it is carried as, Mod+Enter, and
// its block menu. So are a checklist in an ai-block's answer, and every node
// and mark the editor writes, drawn outside it by the sanctioned instance.
//
// THE REAL STACK: the WYSIWYG surface mounts a live TipTap Editor with its own
// extension list and every Sieve block node as the live registry mints it, and
// is painted through its own container path. Only the page's highlight
// registry is a stand-in (FakeHighlights), so what is asserted is what is drawn.
//
// NEW FILE because surfaces.test.js mocks sieve-block-extension.js for the
// whole file, so no node view can be built there.

import './helpers/live-sieve-nodes.js'
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import fs from 'node:fs'
import path from 'node:path'
import { TextSelection, NodeSelection } from '@tiptap/pm/state'
import { FakeHighlights } from './helpers/fake-highlights.js'
import { Feature } from '../src/static/generated/bindings/sieve/sieve/domain/models.js'
import { WysiwygSurface } from '../src/static/lens/document-editor/surfaces/wysiwyg-surface.js'
import { VerticalScroll } from '../src/static/renderers/vertical-scroll.js'
import { NativeProseMarks } from '../src/static/lens/document-editor/surfaces/native-prose-marks.js'
import { getStroke } from 'perfect-freehand'
import { InkChange } from '../src/static/generated/bindings/sieve/sieve/notebook/models.js'
import { Frames, NotebookWire, begin, drag, expectWindow, layOut, layer, pen, points, shownWindow, strokeEls, wheel } from './helpers/ink-lens-rig.js'
import { InkPageRenderer } from '../src/static/renderers/ink-page-renderer.js'
import { documentAssetUrl } from '../src/static/renderers/asset-urls.js'
import { ClipboardSlice } from '../src/static/lens/document-editor/clipboard-slice.js'
import { FakeLensHost } from './helpers/fake-lens-host.js'
import { renderSanctionedMarkdown } from '../src/static/renderers/sanctioned-markdown.js'

const { mark } = FakeHighlights

/** The note: prose, code, an ai-block whose question is one prose element and
 *  whose answer is a prose element drawn as two paragraphs and a code element,
 *  a web clip, a link card, an image whose description is not shown, a reference
 *  whose summary is closed, a diagram showing its picture, a transcribed page,
 *  then prose again. */
const ORDER = Object.freeze(['b1', 'c1', 'x1', 'w1', 'l1', 'i1', 'r1', 'd1', 'p1', 'b2'])
/** A block as the container model holds it, its id in its attrs too.
 *  @param {string} id @param {string} kind @param {Record<string, any>} attrs */
const held = (id, kind, attrs) => ({ id, kind, attrs: Object.assign({ id }, attrs) })
/** @type {Record<string, {id: string, kind: string, attrs: Record<string, any>}>} */
const BLOCKS = {
  b1: held('b1', 'prose', { content: 'a paragraph above' }),
  c1: held('c1', 'code', { language: 'text', source: 'let codeword = 1' }),
  x1: held('x1', 'ai-block', {
      status: 'COMPLETE', type: 'ASK',
      question: [{ kind: 'prose', attrs: { id: 'q1', content: 'what is the question?' } }],
      answer: [
        { kind: 'prose', attrs: { id: 'a1', content: 'first answer part\n\nsecond answer part' } },
        { kind: 'code', attrs: { id: 'a2', language: 'text', source: 'let answercode = 2' } },
      ],
  }),
  w1: held('w1', 'web-clip', { status: 'COMPLETE', mode: 'fetch', source: 'https://example.com', title: 'Clipped title', content: '## Heading\n\na **bold** transaction here' }),
  l1: held('l1', 'smart-card', { status: 'COMPLETE', href: 'https://card.example', siteName: 'Cardsite', title: 'Cardtitle', description: 'Carddescription' }),
  i1: held('i1', 'smart-image', { status: 'COMPLETE', src: '', summary: 'a pictured chart', showSummary: false }),
  r1: held('r1', 'reference', { status: 'COMPLETE', uri: 'sieve://d/x', cache: { title: 'Reftitle', summary: 'Refsummary', mime: 'sieve/note' } }),
  d1: held('d1', 'diagram', { status: 'COMPLETE', mode: 'render', diagramType: 'mermaid', source: 'graph TD\n  scriptword --> B' }),
  p1: held('p1', 'ink-page', {
    status: 'COMPLETE', name: 'Plans', image: 'sieve://doc-1/page-p1.png', transcript_key: 'k1', error: '',
    transcript: [{ kind: 'prose', attrs: { id: 'pt1', content: 'a handwritten pageword' } }],
  }),
  b2: held('b2', 'prose', { content: 'the paragraph below' }),
}

/** One match in each place a note draws text, in the host's reading order. */
const RESULT = Object.freeze({
  count: 18,
  blocks: [
    { blockId: 'b1', marks: [mark('paragraph', 0, 'prose')] },
    { blockId: 'c1', marks: [mark('codeword', 0, 'code')] },
    { blockId: 'q1', marks: [mark('question', 0, 'prose')] },
    { blockId: 'a1', marks: [mark('answer', 1, 'prose')] },
    { blockId: 'a2', marks: [mark('answercode', 0, 'code')] },
    { blockId: 'w1', marks: [mark('example.com', 0, 'key'), mark('Clipped', 0, 'label'), mark('bold transaction', 0, 'prose')] },
    { blockId: 'l1', marks: [mark('Cardsite', 0, 'label'), mark('Cardtitle', 0, 'label'), mark('Carddescription', 0, 'caption'), mark('card.example', 0, 'key')] },
    { blockId: 'i1', marks: [mark('pictured', 0, 'caption')] },
    { blockId: 'r1', marks: [mark('Reftitle', 0, 'label'), mark('Refsummary', 0, 'caption')] },
    { blockId: 'd1', marks: [mark('scriptword', 0, 'code')] },
    { blockId: 'pt1', marks: [mark('pageword', 0, 'prose')] },
    { blockId: 'b2', marks: [mark('below', 0, 'prose')] },
  ],
})

/** What each place's match paints, in the result's order. */
const DRAWN = ['paragraph', 'codeword', 'question', 'answer', 'answercode', 'example.com', 'Clipped', 'bold transaction',
  'Cardsite', 'Cardtitle', 'Carddescription', 'card.example', 'pictured', 'Reftitle', 'Refsummary', 'scriptword', 'pageword', 'below']

/** The blocks and elements ProseMirror draws natively, the question aside: a
 *  question element is drawn by a renderer. */
const NATIVE = Object.freeze(['b1', 'a1', 'b2'])

/** Matches a diagram's script while it is showing. */
const SCRIPT_SHOWN = '.sieve-block--diagram .sieve-block__body:not([hidden])'

/** Matches a page's transcript while it is showing. */
const TRANSCRIPT_SHOWN = '.ink-page-block .ink-transcript:not([hidden])'

/** Presses the Page side of the page's toggle, as a reader does. */
const showPage = () => /** @type {HTMLElement} */ (document.querySelector('.ink-page-block .sieve-block__toggle-btn[data-value="ink"]'))
  .dispatchEvent(new MouseEvent('mousedown', { button: 0, bubbles: true, cancelable: true }))

/** Lets the body projection's deferred transaction run. */
const settle = async () => { for (let i = 0; i < 3; i++) await new Promise((r) => setTimeout(r, 0)) }

/** @type {Record<string, {id: string, kind: string, attrs: Record<string, any>}>} what the container holds now */
let blocks = BLOCKS
/** @type {ReadonlyArray<string>} the container's order now */
let order = ORDER

const pushed = vi.fn() // every block update sent through the host's editor, as (blockId, attrs)
const raised = vi.fn() // every event the surface raised to its host
/** @type {FakeLensHost} the lens host its renderers are handed */ let lensHost
/** every ask of which kinds a block could become, as the lens host's editor is asked it; answers none unless a test says otherwise */
const offered = vi.fn((/** @type {string} */ _kind, /** @type {any[]} */ _entries) => Promise.resolve(/** @type {any[]} */ ([])))

const provider = Object.freeze({
  getUuid: () => 'doc-1', getKind: () => 'note',
  getOrder: () => order, getBlock: (/** @type {string} */ id) => blocks[id] || null,
  subscribe() {}, unsubscribe() {},
})

/** @type {any} */ let surface = null
/** @type {FakeHighlights} */ let fake
/** @type {any} */ let scrolled // every bringing of a match into view

beforeEach(() => {
  blocks = BLOCKS
  order = ORDER
  pushed.mockClear()
  raised.mockClear()
  lensHost = new FakeLensHost()
  lensHost.editor.ApplyOp.mockImplementation((/** @type {string} */ _uuid, /** @type {any} */ op) => {
    if (op.type === 'update-block') pushed(op.blockId, op.attrs)
    return Promise.resolve()
  })
  lensHost.editor.DetectExtractions.mockImplementation((/** @type {string} */ _uuid, /** @type {string} */ kind, /** @type {any[]} */ entries) => offered(kind, entries))
  offered.mockClear()
  fake = new FakeHighlights().install()
  scrolled = vi.fn()
  vi.spyOn(VerticalScroll, 'toBox').mockImplementation(scrolled)
  vi.spyOn(VerticalScroll, 'into').mockImplementation(scrolled)
})

afterEach(async () => {
  // Block chrome finishes drawing on a later tick, and must find its view alive.
  await settle()
  if (surface) surface.unmount()
  surface = null
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

/** The surface mounted and painted with the note, its host handing renderers `inkPages`.
 *  @param {any} [inkPages] */
async function mounted(inkPages = null) {
  const host = {
    uuid: 'doc-1', provider: provider, placeholder: '', inkPages, lensHost,
    claimKey: () => false, onSurfaceEvent: raised, flushSave() {}, consumeInsertAnchor() {}, ask() {}, explain() {},
    getCapabilities: () => ({ markdown: true, mentions: false, commands: false, blocks: true }),
  }
  surface = new WysiwygSurface(/** @type {any} */ (host))
  const root = document.createElement('div')
  document.body.appendChild(root)
  surface.mount(root, null)
  surface.applyContainerChange({ blockIds: order }, provider)
  await settle()
  return { s: surface, ed: /** @type {any} */ (surface.editorPane) }
}

/** The document position just inside the text of the first node whose text
 *  holds `needle`. @param {any} ed @param {string} needle */
function textStart(ed, needle) {
  let at = -1
  ed.state.doc.descendants((/** @type {any} */ node, /** @type {number} */ pos) => {
    if (at < 0 && node.isText && node.text.includes(needle)) at = pos
  })
  return at
}

/** The code element drawing `text`. @param {string} text */
const codeHolding = (text) => Array.from(document.querySelectorAll('code')).find((c) => (c.textContent || '').includes(text))

describe('find in a note', () => {
  it('draws each match with what drew its block, the question and the answer included', async () => {
    const { s } = await mounted()
    s.setMarkResult(Feature.FeatureFind, RESULT)
    expect(fake.find().all.sort()).toEqual([...DRAWN].sort())
  })

  it('draws an answer element projected as several nodes as one reading, joined as its text is', async () => {
    const { s, ed } = await mounted()
    s.setMarkResult(Feature.FeatureFind, { count: 2, blocks: [{ blockId: 'a1', marks: [mark('part\nsecond', 0, 'prose'), mark('answer', 1, 'prose')] }] })
    const ranges = Array.from(/** @type {Set<Range>} */ (fake.registry.get('sieve-find')))
    const first = ed.view.nodeDOM(textStart(ed, 'first answer') - 1)
    const second = ed.view.nodeDOM(textStart(ed, 'second answer') - 1)
    expect([first.tagName, second.tagName, first === second]).toEqual(['P', 'P', false])
    const [across, answer] = ranges
    expect(ranges.map((r) => r.toString())).toEqual(['partsecond', 'answer'])
    expect([first.contains(across.startContainer), second.contains(across.endContainer)]).toEqual([true, true])
    expect(second.contains(answer.startContainer)).toBe(true)
  })

  it('lands a new search on its first match, shown as current and not brought into view', async () => {
    const { s } = await mounted()
    s.setMarkResult(Feature.FeatureFind, RESULT)
    expect(s.findPosition()).toEqual({ current: 1, total: RESULT.count })
    expect(fake.find().current).toEqual(['paragraph'])
    expect(scrolled).not.toHaveBeenCalled()
  })

  it('steps through the matches in the result\'s order, one current at a time, revealing each', async () => {
    const { s } = await mounted()
    s.setMarkResult(Feature.FeatureFind, RESULT)
    /** @type {Array<[string|undefined, string[]]>} */ const seen = []
    for (let i = 0; i < DRAWN.length; i++) {
      s.findStep(1)
      seen.push([s.currentFindMark()?.blockId, fake.find().current])
    }
    expect(seen).toEqual([
      ['b1', ['paragraph']], ['c1', ['codeword']], ['q1', ['question']], ['a1', ['answer']],
      ['a2', ['answercode']], ['w1', ['example.com']], ['w1', ['Clipped']], ['w1', ['bold transaction']],
      ['l1', ['Cardsite']], ['l1', ['Cardtitle']], ['l1', ['Carddescription']], ['l1', ['card.example']],
      ['i1', ['pictured']], ['r1', ['Reftitle']], ['r1', ['Refsummary']], ['d1', ['scriptword']],
      ['pt1', ['pageword']], ['b2', ['below']],
    ])
    expect(scrolled).toHaveBeenCalledTimes(DRAWN.length)
  })

  it.each([
    ['an image description', 'i1', '.smart-image-summary--shown', null],
    ['a reference summary', 'r1', '.reference-block__summary--shown', null],
    ['a diagram script', 'd1', SCRIPT_SHOWN, null],
    ['the transcript of a page the reader turned to its ink', 'pt1', TRANSCRIPT_SHOWN, showPage],
  ])('opens %s that is not shown only while a match revealed in it is current', async (_name, id, shown, prepare) => {
    const { s } = await mounted()
    if (prepare) prepare()
    pushed.mockClear()
    const bar = document.body.appendChild(document.createElement('input'))
    bar.focus()
    const open = () => !!document.querySelector(shown)
    const only = { count: 1, blocks: RESULT.blocks.filter((b) => b.blockId === id).map((b) => ({ blockId: id, marks: b.marks.slice(-1) })) }
    s.setMarkResult(Feature.FeatureFind, only)
    expect(open()).toBe(false)
    s.showFindMark()
    await settle()
    expect(open()).toBe(true)
    s.setMarkResult(Feature.FeatureFind, { count: 2, blocks: [...only.blocks, ...RESULT.blocks.slice(-1)] })
    s.findStep(1)
    expect([s.currentFindMark()?.blockId, open()]).toEqual(['b2', false])
    s.findStep(1)
    expect(open()).toBe(true)
    s.setMarkResult(Feature.FeatureFind, { count: 0, blocks: [] })
    expect(open()).toBe(false)
    expect([document.activeElement, pushed.mock.calls]).toEqual([bar, []])
  })

  it.each([
    ['written in by the reader becomes edit mode and stays open', true],
    ['rewritten by Replace closes when find moves on', false],
  ])('a diagram script opened for a match and %s', async (_name, typed) => {
    const { s, ed } = await mounted()
    s.setMarkResult(Feature.FeatureFind, { count: 1, blocks: RESULT.blocks.filter((b) => b.blockId === 'd1') })
    s.showFindMark()
    vi.spyOn(ed.view, 'hasFocus').mockReturnValue(typed)
    const at = textStart(ed, 'scriptword')
    ed.view.dispatch(ed.state.tr.setSelection(TextSelection.create(ed.state.doc, at + 3)).insertText('x'))
    await settle()
    expect(pushed.mock.calls.filter(([, patch]) => 'mode' in patch)).toEqual(typed ? [['d1', { mode: 'edit' }]] : [])
    s.setMarkResult(Feature.FeatureFind, { count: 0, blocks: [] })
    expect(!!document.querySelector(SCRIPT_SHOWN)).toBe(typed)
  })

  it('takes every match down with an empty result', async () => {
    const { s } = await mounted()
    s.setMarkResult(Feature.FeatureFind, RESULT)
    s.setMarkResult(Feature.FeatureFind, { count: 0, blocks: [] })
    expect(fake.find()).toEqual({ all: [], current: [] })
    expect(s.findStep(1)).toEqual({ current: 0, total: 0 })
    expect(s.currentFindMark()).toBeNull()
  })

  it.each([
    ['a paragraph', 'paragraph above', 'b1', 'paragraph', 'prose'],
    ['a code block', 'let codeword', 'c1', 'codeword', 'code'],
  ])('draws the marks of %s again over what typing in it changed, without bringing them into view', async (_name, text, blockId, quote, cls) => {
    const { s, ed } = await mounted()
    s.setMarkResult(Feature.FeatureFind, { count: 1, blocks: [{ blockId, marks: [mark(quote, 0, cls)] }] })
    const at = textStart(ed, text)
    ed.view.dispatch(ed.state.tr.setSelection(TextSelection.create(ed.state.doc, at)).insertText('typed '))
    expect(fake.find()).toEqual({ all: [quote], current: [quote] })
    expect(scrolled).not.toHaveBeenCalled()
  })

  it('shows the match the reader stands on without stepping', async () => {
    const { s } = await mounted()
    s.setMarkResult(Feature.FeatureFind, RESULT)
    expect(scrolled).not.toHaveBeenCalled()
    s.showFindMark()
    expect(scrolled).toHaveBeenCalledTimes(1)
    expect([s.findPosition(), fake.find().current]).toEqual([{ current: 1, total: RESULT.count }, [DRAWN[0]]])
  })

  it('draws an answer projected again with the marks its elements held, the current one still current', async () => {
    const { s } = await mounted()
    s.setMarkResult(Feature.FeatureFind, RESULT)
    for (let i = 0; i < 5; i++) s.findStep(1)
    const x1 = BLOCKS.x1
    blocks = Object.assign({}, BLOCKS, { x1: held('x1', 'ai-block', Object.assign({}, x1.attrs, {
      answer: x1.attrs.answer.concat([{ kind: 'prose', attrs: { id: 'a3', content: 'one more line' } }]),
    })) })
    s.applyContainerChange({ blockIds: ['x1'] }, provider)
    await settle()
    expect(fake.find().all.sort()).toEqual([...DRAWN].sort())
    expect(fake.find().current).toEqual(['answercode'])
    expect(scrolled).toHaveBeenCalledTimes(5)
  })

  it('draws a block whose node view was built again with the marks it held, without a new result', async () => {
    const { s, ed } = await mounted()
    s.setMarkResult(Feature.FeatureFind, RESULT)
    s.findStep(1)
    s.findStep(1)
    const drawnBefore = codeHolding('codeword')
    const pos = ed.state.doc.child(0).nodeSize
    ed.view.dispatch(ed.state.tr.delete(pos, pos + ed.state.doc.child(1).nodeSize))
    expect(fake.find().all).not.toContain('codeword')
    ed.commands.undo()
    expect(codeHolding('codeword')).not.toBe(drawnBefore)
    expect(fake.find()).toEqual({ all: expect.arrayContaining(['codeword']), current: ['codeword'] })
  })


  it('does no work for marks while it holds none, and stands in for native prose when a result arrives', async () => {
    const { s, ed } = await mounted()
    const drawn = ed.drawnBlocks
    const added = vi.spyOn(drawn, 'add'), redrawn = vi.spyOn(drawn, 'redrawn'), redraw = vi.spyOn(NativeProseMarks.prototype, 'redraw')
    ed.view.dispatch(ed.state.tr.setSelection(TextSelection.create(ed.state.doc, textStart(ed, 'paragraph above'))).insertText('typed '))
    await settle()
    expect([added.mock.calls.length, redrawn.mock.calls.length, redraw.mock.calls.length]).toEqual([0, 0, 0])
    expect(NATIVE.map((id) => drawn.of(id))).toEqual(NATIVE.map(() => null))
    s.setMarkResult(Feature.FeatureFind, RESULT)
    expect(NATIVE.map((id) => drawn.of(id) instanceof NativeProseMarks)).toEqual(NATIVE.map(() => true))
    s.setMarkResult(Feature.FeatureFind, { count: 0, blocks: [] })
    expect(NATIVE.map((id) => drawn.of(id))).toEqual(NATIVE.map(() => null))
  })

  it('with marks held, draws again only the paragraph an edit changed', async () => {
    const { s, ed } = await mounted()
    s.setMarkResult(Feature.FeatureFind, RESULT)
    const redraw = vi.spyOn(NativeProseMarks.prototype, 'redraw')
    const told = vi.spyOn(ed.drawnBlocks, 'redrawn')
    ed.view.dispatch(ed.state.tr.setSelection(TextSelection.create(ed.state.doc, textStart(ed, 'the paragraph below'))).insertText('typed '))
    await settle()
    expect(redraw.mock.contexts).toEqual([ed.drawnBlocks.of('b2')])
    expect(told).not.toHaveBeenCalled()
    expect(fake.find().all.sort()).toEqual([...DRAWN].sort())
  })
  it('stops drawing a prose block that leaves the document', async () => {
    const { s, ed } = await mounted()
    s.setMarkResult(Feature.FeatureFind, RESULT)
    const first = ed.state.doc.firstChild
    ed.view.dispatch(ed.state.tr.delete(0, first.nodeSize))
    expect(fake.find().all).not.toContain('paragraph')
    expect(fake.find().all).toContain('below')
  })

  it('draws find with no decoration: per-block frames for find draw nothing', async () => {
    const { s } = await mounted()
    s.setTextMarks(Feature.FeatureFind, 'b1', [mark('paragraph', 0, 'prose')])
    expect(fake.find()).toEqual({ all: [], current: [] })
    expect(document.querySelector('[class*="find"]')).toBeNull()
  })
})

describe('a page in a note', () => {
  /** The page's node and its position. @param {any} ed */
  function pageNode(ed) {
    /** @type {{node: any, pos: number}|null} */ let found = null
    ed.state.doc.forEach((/** @type {any} */ node, /** @type {number} */ pos) => {
      if (!found && node.type.name === 'sieve-ink-page') found = { node, pos }
    })
    return /** @type {{node: any, pos: number}} */ (found)
  }

  /** The mode the page shows, as its toggle says. */
  const shownMode = () => /** @type {HTMLElement} */ (document.querySelector('.ink-page-block .sieve-block__toggle-btn--active')).dataset.value

  /** A notebook's page as a note holds it, every attr a page has: a whiteboard, or a fixed page with no job. */
  const PAGES = Object.freeze([
    ['a whiteboard', {
      ...BLOCKS.p1.attrs, origin: 'sieve://nb-1/np1', strokes: 'sieve://nb-1/strokes-np1.jsonl', drawing: 'sieve://nb-1/drawing-np1.svg',
      bounds: 'unbounded', template: { id: 'grid', params: { spacing: 24 } }, createdAt: '2026-12-01T10:00:00Z',
      view: { mode: 'ink', window: { x0: 0.25, y0: -1.5, zoom: 2, fitting: false } },
    }],
    ['a fixed page with no job', (({ status: _status, error: _error, ...attrs }) => ({
      ...attrs, origin: 'sieve://nb-1/np2', strokes: 'sieve://nb-1/strokes-np2.jsonl', drawing: '', bounds: 'fixed', template: null,
    }))(BLOCKS.p1.attrs)],
  ])

  /** The `sieve/ink-page` view a copy of the note's page puts on the clipboard, its attrs read back. @param {any} ed */
  function copiedPage(ed) {
    ed.view.dispatch(ed.state.tr.setSelection(NodeSelection.create(ed.state.doc, pageNode(ed).pos)))
    /** @type {Record<string, string>} */ const data = {}
    new ClipboardSlice({ view: ed.view, editor: ed, uuid: 'doc-1' }).write(/** @type {any} */ ({ setData: (/** @type {string} */ mime, /** @type {string} */ value) => { data[mime] = value } }))
    return JSON.parse(data['sieve/ink-page'])
  }

  it.each(PAGES)('is a node carrying %s whole, so its copy pasted back is the page it was', async (_name, attrs) => {
    blocks = { ...BLOCKS, p1: held('p1', 'ink-page', attrs) }
    const { ed } = await mounted()
    const copied = copiedPage(ed)
    expect(copied).toEqual(expect.objectContaining({ kind: 'ink-page', status: '', error: '', ...attrs }))
    await settle()
    surface.unmount()
    surface = null
    document.body.innerHTML = ''
    const { id: _id, ...pasted } = copied
    blocks = { ...BLOCKS, p1: held('p1', 'ink-page', pasted) }
    const again = await mounted()
    expect(copiedPage(again.ed)).toEqual(copied)
  })

  it('opens on its transcript, and Mod+Enter on it shows it the other way and back, remembering each in its view', async () => {
    const { ed } = await mounted()
    expect(shownMode()).toBe('transcript')
    ed.view.dispatch(ed.state.tr.setSelection(NodeSelection.create(ed.state.doc, pageNode(ed).pos)))
    const modEnter = () => ed.view.someProp('handleKeyDown', (/** @type {any} */ f) =>
      f(ed.view, new KeyboardEvent('keydown', { key: 'Enter', ctrlKey: true, cancelable: true })))
    expect([modEnter(), shownMode()]).toEqual([true, 'ink'])
    expect([modEnter(), shownMode()]).toEqual([true, 'transcript'])
    expect(pushed.mock.calls).toEqual([['p1', { view: { mode: 'ink' } }], ['p1', { view: { mode: 'transcript' } }]])
  })

  describe('its view, its ink drawn through the host\'s port', () => {
    /** @type {Frames} */ let frames
    beforeEach(() => {
      Object.assign(/** @type {any} */ (globalThis).TipTap, { getStroke })
      frames = new Frames()
      frames.install()
    })

    /**
     * The note mounted with its page a whiteboard of a notebook reached through the bound services,
     * holding `view`, its ink drawn and laid out.
     * @param {Record<string, any>|undefined} view
     */
    async function inked(view) {
      const wire = new NotebookWire(['np1'])
      const { name, image, transcript, transcript_key } = BLOCKS.p1.attrs
      wire.notebook.setPage('np1', { name, image, transcript, transcript_key })
      blocks = { ...BLOCKS, p1: held('p1', 'ink-page', { ...BLOCKS.p1.attrs, origin: wire.origin('np1'), bounds: 'unbounded', view }) }
      const shown = await mounted(wire.port)
      if (!view) showPage()
      await wire.connect()
      const page = /** @type {HTMLElement} */ (document.querySelector('.ink-page-block'))
      layOut(page, { width: 800, height: 600 })
      frames.run()
      return { ...shown, page, wire }
    }

    /** Presses the page's header control titled `title`. @param {HTMLElement} page @param {string} title */
    const control = (page, title) => /** @type {HTMLElement} */ (page.querySelector(`.ink-page-block__control[title="${title}"]`))
      .dispatchEvent(new MouseEvent('mousedown', { button: 0, bubbles: true, cancelable: true }))

    it('draws its zoom controls in its header, which zoom it, and frame its ink again', async () => {
      const { page } = await inked(undefined)
      const before = shownWindow(page)
      control(page, InkPageRenderer.Words.ZOOM_OUT)
      frames.run()
      const zoomed = shownWindow(page)
      expect((zoomed.x1 - zoomed.x0) / (before.x1 - before.x0)).toBeCloseTo(1.25, 3)
      control(page, InkPageRenderer.Words.FIT_ALL_TITLE)
      frames.run()
      expectWindow(shownWindow(page), before)
    })

    it('writes one view for a zoom then a released drag, carries it on the page\'s node, and opens the note again as it was left', async () => {
      const { s, ed, page } = await inked(undefined)
      pushed.mockClear()
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      try {
        for (let i = 0; i < 3; i++) wheel(page, { deltaY: 40, ctrlKey: true, clientX: 300, clientY: 300 })
        drag(page, [[400, 400], [380, 390], [300, 350]], { ctrlKey: true })
        vi.advanceTimersByTime(1000)
      } finally {
        vi.useRealTimers()
      }
      frames.run()
      const left = shownWindow(page)
      expect(pushed.mock.calls).toEqual([['p1', { view: { mode: 'ink', window: expect.objectContaining({ fitting: false }) } }]])
      const view = pushed.mock.calls[0][1].view
      blocks = { ...blocks, p1: held('p1', 'ink-page', { ...blocks.p1.attrs, view }) }
      s.applyContainerChange({ blockIds: ['p1'] }, provider)
      expect(pageNode(ed).node.attrs.view).toEqual(view)
      await settle()
      surface.unmount()
      surface = null
      document.body.innerHTML = ''
      frames.queued.clear()
      pushed.mockClear()
      const again = await inked(view)
      expect([shownMode(), again.page.dataset.mode]).toEqual(['ink', 'ink'])
      expectWindow(shownWindow(again.page), left)
      expect(pushed).not.toHaveBeenCalled()
    })
  })

  /** The items of the page's block menu, as the app's context menu is handed them, right-clicked on `at`, the page
   *  itself unless given. @param {Element|null} [at] @returns {any[]} */
  function menuItems(at = null) {
    /** @type {any[]} */ let items = []
    const listen = (/** @type {any} */ e) => { items = e.detail.context.items }
    document.addEventListener('sieve:contextmenu', listen)
    try {
      /** @type {HTMLElement} */ (at || document.querySelector('.ink-page-block'))
        .dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))
    } finally {
      document.removeEventListener('sieve:contextmenu', listen)
    }
    return items
  }

  /** @param {any[]} items @returns {string[]} each item's label, a header marked `# ` and a divider `—` */
  const labels = (items) => items.map((it) => it.type === 'header' ? '# ' + it.label : (it.label || '—'))

  it('offers its own items, then expand and every block verb, in its block menu', async () => {
    await mounted()
    const items = menuItems()
    expect(labels(items)).toEqual([
      '# Plans', 'Show page', 'Copy transcript', '—', 'Expand', '—', 'Ask AI…', 'Explain', '—', 'Delete',
    ])
    items.find((it) => it.label === 'Show page').action()
    expect(shownMode()).toBe('ink')
  })

  /** A page made from an image, transcribed or not, and where in it the menu is asked for: `asked` is each
   *  source the server is asked about, as its kind and its entries' mime types with the block each is held in,
   *  and `menu` each section offering a conversion, as its header and its offer. */
  const IMAGE_PAGES = Object.freeze([
    { name: 'showing its photo, right-clicked on the photo', offers: 'offers to convert the page whole, from its own view',
      mode: 'ink', attrs: { status: 'PENDING', transcript: [], transcript_key: '' },
      at: (/** @type {HTMLElement} */ page) => page.querySelector('.ink-page__photo'),
      asked: [['ink-page', [['sieve/ink-page', '']]]], menu: [['# FROM THE WHOLE PAGE', 'Convert to Image']] },
    { name: 'showing its transcript, right-clicked on a diagram of it', offers: 'offers the diagram as an element the page holds, then the page whole',
      mode: 'transcript',
      attrs: { status: 'COMPLETE', transcript_key: 'sieve://doc-1/photo.png',
        transcript: [{ kind: 'diagram', attrs: { id: 'pd1', diagramType: 'mermaid', source: 'graph TD\n  TDS<br/>MOCK --> B' } }] },
      at: (/** @type {HTMLElement} */ page) => page.querySelector(TRANSCRIPT_SHOWN + ' .sieve-block--diagram'),
      asked: [['diagram', [['text/plain', 'p1'], ['sieve/diagram', 'p1']]], ['ink-page', [['sieve/ink-page', '']]]],
      menu: [['# FROM DIAGRAM', 'Extract as Image'], ['# FROM THE WHOLE PAGE', 'Convert to Image']] },
    { name: 'showing its transcript, right-clicked on its text', offers: 'offers the text as an element the page holds, then the page whole',
      mode: 'transcript',
      attrs: { status: 'COMPLETE', transcript_key: 'sieve://doc-1/photo.png',
        transcript: [{ kind: 'prose', attrs: { content: 'Ship on Friday' } }] },
      at: (/** @type {HTMLElement} */ page) => page.querySelector(TRANSCRIPT_SHOWN + ' .ai-block__element'),
      asked: [['prose', [['text/plain', 'p1']]], ['ink-page', [['sieve/ink-page', '']]]],
      menu: [['# FROM TEXT', 'Extract as Image'], ['# FROM THE WHOLE PAGE', 'Convert to Image']] },
  ])

  it.each(IMAGE_PAGES)('made from an image, draws its image on its sheet, and $name, $offers', async ({ mode, attrs, at, asked, menu }) => {
    const image = 'sieve://doc-1/photo.png'
    blocks = { ...BLOCKS, p1: held('p1', 'ink-page', { name: '', image, error: '', ...attrs }) }
    offered.mockImplementation((kind) => Promise.resolve(
      [{ kind: 'smart-image', actions: [kind === 'ink-page' ? 'transform' : 'extract'] }]))
    await mounted()
    const page = /** @type {HTMLElement} */ (document.querySelector('.ink-page-block'))
    expect([page.querySelector('.ink-page__photo')?.getAttribute('src'), page.querySelector('.ink-page-block__image'), shownMode()])
      .toEqual([documentAssetUrl('doc-1', image), null, mode])
    const target = at(page)
    expect(target).not.toBeNull()
    /** @type {any[]} */ let shown = []
    /** @type {Promise<any[]>|undefined} */ let more
    const listen = (/** @type {any} */ e) => { shown = shown.concat(e.detail.context.items); more = e.detail.context.more }
    document.addEventListener('sieve:contextmenu', listen)
    try {
      /** @type {HTMLElement} */ (target).dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))
      await settle()
    } finally {
      document.removeEventListener('sieve:contextmenu', listen)
    }
    shown = shown.concat(more ? await more : [])
    const sent = offered.mock.calls.map(([kind, entries]) =>
      [kind, entries.map((/** @type {any} */ e) => [e.mimeType, (e.context && e.context.parentId) || ''])])
    expect(sent).toEqual(asked)
    const sections = labels(shown)
    expect(menu.map((/** @type {string[]} */ [header]) => sections.slice(sections.indexOf(header), sections.indexOf(header) + 2)))
      .toEqual(menu)
    expect(sections.filter((/** @type {string} */ l) => /^(Convert to|Extract as) /.test(l))).toHaveLength(menu.length)
    const whole = offered.mock.calls[offered.mock.calls.length - 1][1]
    expect(JSON.parse(whole[0].content)).toEqual(expect.objectContaining({ id: 'p1', image }))
  })

  it('naming its origin, is titled as its notebook places it, and offers Open in notebook in its header and its menu, each asking the lens host\'s desktop to open its address', async () => {
    const wire = new NotebookWire(['np0', 'np1'])
    wire.notebook.name = 'Untitled 04/12'
    const { transcript, transcript_key } = BLOCKS.p1.attrs
    wire.notebook.setPage('np1', { transcript, transcript_key })
    blocks = { ...BLOCKS, p1: held('p1', 'ink-page', { ...BLOCKS.p1.attrs, origin: wire.origin('np1') }) }
    await mounted(wire.port)
    await wire.connect()
    const page = /** @type {HTMLElement} */ (document.querySelector('.ink-page-block'))
    expect(page.querySelector('.ink-page-block__title')?.textContent).toBe('Untitled 04/12 · Page 2 of 2')
    const items = menuItems()
    expect(labels(items).slice(0, 4)).toEqual(['# Untitled 04/12 · Page 2 of 2', 'Show page', InkPageRenderer.Words.OPEN_IN_NOTEBOOK, 'Copy transcript'])
    items.find((it) => it.label === InkPageRenderer.Words.OPEN_IN_NOTEBOOK).action()
    const open = /** @type {HTMLElement} */ (page.querySelector(`.ink-page-block__control[title="${InkPageRenderer.Words.OPEN_IN_NOTEBOOK}"]`))
    open.dispatchEvent(new MouseEvent('mousedown', { button: 0, bubbles: true, cancelable: true }))
    expect(lensHost.tabs.open.mock.calls).toEqual([[wire.origin('np1')], [wire.origin('np1')]])
  })

  it('naming its origin, shows its notebook\'s transcript and job, caches the transcript in the note, which find then matches, and its block menu\'s Try again asks the notebook', async () => {
    const wire = new NotebookWire(['np1'])
    wire.notebook.setPage('np1', { status: 'ERROR', error: 'The model failed.' })
    blocks = { ...BLOCKS, p1: held('p1', 'ink-page', { ...BLOCKS.p1.attrs, origin: wire.origin('np1'), status: 'ERROR', error: 'This page is not in a notebook.' }) }
    const { s } = await mounted(wire.port)
    await wire.connect()
    /** Hands the note's page back to it as the container holds it once it took the page's last write, as Go echoes it. */
    const echo = () => {
      const [, patch] = pushed.mock.calls[pushed.mock.calls.length - 1]
      blocks = { ...blocks, p1: held('p1', 'ink-page', { ...blocks.p1.attrs, ...patch }) }
      s.applyContainerChange({ blockIds: ['p1'] }, provider)
    }
    const page = /** @type {HTMLElement} */ (document.querySelector('.ink-page-block'))
    const notice = () => page.querySelector('.ink-transcript__notice')?.textContent
    const cached = (/** @type {any[]} */ transcript, /** @type {string} */ key) => ({ transcript, transcript_key: key, tags: [], name: '', image: '', drawing: '' })
    expect([notice(), shownMode(), pushed.mock.calls]).toEqual(['The model failed.', 'ink', [['p1', { ...cached([], ''), status: '', error: '' }]]])
    echo()
    const retry = menuItems().find((it) => it.label === InkPageRenderer.Words.TRY_AGAIN)
    retry.action()
    await wire.answerPages()
    expect(lensHost.editor?.RetryBlockJob.mock.calls).toEqual([[wire.uuid, 'np1']])
    const { transcript, transcript_key } = BLOCKS.p1.attrs
    wire.pageChanged('np1', { status: 'COMPLETE', error: '', transcript, transcript_key })
    expect([shownMode(), document.querySelector(TRANSCRIPT_SHOWN)?.textContent]).toEqual(['transcript', expect.stringContaining('a handwritten pageword')])
    expect(pushed.mock.calls.slice(1)).toEqual([['p1', cached(transcript, transcript_key)]])
    echo()
    expect([pushed.mock.calls.length, lensHost.editor?.RetryBlockJob.mock.calls.length, labels(menuItems()).includes(InkPageRenderer.Words.TRY_AGAIN)]).toEqual([2, 1, false])
    s.setMarkResult(Feature.FeatureFind, { count: 1, blocks: [{ blockId: 'pt1', marks: [mark('pageword', 0, 'prose')] }] })
    expect(fake.find().all).toEqual(['pageword'])
  })

  it('naming its origin, draws its notebook\'s ink through the host\'s port, and takes a stroke and a live batch from it', async () => {
    Object.assign(/** @type {any} */ (globalThis).TipTap, { getStroke })
    const frames = new Frames()
    frames.install()
    const wire = new NotebookWire(['np1'])
    blocks = { ...BLOCKS, p1: held('p1', 'ink-page', { ...BLOCKS.p1.attrs, origin: wire.origin('np1') }) }
    await mounted(wire.port)
    showPage()
    await wire.connect()
    const page = /** @type {HTMLElement} */ (document.querySelector('.ink-page-block'))
    expect([strokeEls(page, 's-np1').length, page.querySelector('.ink-page-block__image')]).toEqual([1, null])
    wire.ink({ change: InkChange.InkStrokeAdded, pageId: 'np1', seq: 11, stroke: pen('n1', 0.5, 0.5) })
    wire.ink({ change: InkChange.InkLivePage, live: true, pageId: 'np1', view: '' })
    wire.ink({ change: InkChange.InkLive, records: [begin(7), ...points(7, 0, 4)] })
    frames.run()
    expect([strokeEls(page, 'n1').length, layer(page, 'live').children.length]).toEqual([1, 1])
  })

  it.each([
    ['moved ahead of the other past more blocks than ProseMirror looks ahead for a node\'s view', () => {
      order = ['pb', 'pa', 'b1', 'c1', 'x1', 'b2']
      surface.applyContainerChange({ blockIds: [], orderChanged: true }, provider)
    }],
    ['named again under its id as a copy of the other page', () => {
      blocks = { ...blocks, pb: held('pb', 'ink-page', { ...blocks.pb.attrs, origin: blocks.pa.attrs.origin }) }
      surface.applyContainerChange({ blockIds: ['pb'] }, provider)
    }],
  ])('of two pages of one notebook, each draws the page its block names when one is %s, and the view it no longer has lets its page go', async (_name, change) => {
    Object.assign(/** @type {any} */ (globalThis).TipTap, { getStroke })
    new Frames().install()
    const wire = new NotebookWire(['np1', 'np2'])
    wire.notebook.setPage('np1', { transcript: [{ kind: 'prose', attrs: { id: 't1', content: 'the first page' } }], transcript_key: 'k1' })
    wire.notebook.setPage('np2', { transcript: [{ kind: 'prose', attrs: { id: 't2', content: 'the second page' } }], transcript_key: 'k2' })
    /** A copy of the notebook's page `pageId`, shown as its ink. @param {string} id @param {string} pageId */
    const copy = (id, pageId) => held(id, 'ink-page', { name: '', origin: wire.origin(pageId), bounds: 'fixed', view: { mode: 'ink' } })
    blocks = { ...BLOCKS, pa: copy('pa', 'np1'), pb: copy('pb', 'np2') }
    order = ['pa', 'b1', 'c1', 'x1', 'pb', 'b2']
    const { ed } = await mounted(wire.port)
    await wire.connect()
    /** Each page the note shows, in its order: its block, then what its view draws: its title, the strokes of its ink, its transcript. */
    const drawn = () => {
      /** @type {any[]} */ const pages = []
      ed.state.doc.forEach((/** @type {any} */ node, /** @type {number} */ pos) => {
        if (node.type.name !== 'sieve-ink-page') return
        const el = /** @type {HTMLElement} */ (ed.view.nodeDOM(pos))
        pages.push([node.attrs.id, el.querySelector('.ink-page-block__title')?.textContent,
          [...new Set(strokeEls(el, 's-np1').concat(strokeEls(el, 's-np2')).map((s) => s.getAttribute('data-stroke')))],
          el.querySelector('.ink-transcript__blocks')?.textContent?.trim()])
      })
      return pages
    }
    /** What a copy of `pageId` draws. @param {string} id @param {string} pageId */
    const page = (id, pageId) => [id, `Page ${pageId === 'np1' ? 1 : 2} of 2`, ['s-' + pageId], pageId === 'np1' ? 'the first page' : 'the second page']
    expect(drawn()).toEqual([page('pa', 'np1'), page('pb', 'np2')])
    const before = [...document.querySelectorAll('.ink-page-block')]

    change()
    await wire.answerPages()

    /** The notebook page the block `id` names now. @param {string} id */
    const named = (id) => String(blocks[id].attrs.origin).split('/').pop() || ''
    const pages = order.filter((id) => id === 'pa' || id === 'pb')
    expect(drawn()).toEqual(pages.map((id) => page(id, named(id))))
    const after = [...document.querySelectorAll('.ink-page-block')]
    const gone = before.filter((el) => !after.includes(el))
    expect([gone.length, after.length]).toEqual([1, 2])
    wire.ink({ change: InkChange.InkStrokeAdded, pageId: 'np1', seq: 11, stroke: pen('n1', 0.5, 0.5) })
    wire.ink({ change: InkChange.InkStrokeAdded, pageId: 'np2', seq: 11, stroke: pen('n2', 0.5, 0.5) })
    expect(after.map((el) => [strokeEls(el, 'n1').length, strokeEls(el, 'n2').length]))
      .toEqual(pages.map((id) => (named(id) === 'np1' ? [1, 0] : [0, 1])))
    expect([strokeEls(gone[0], 'n1').length, strokeEls(gone[0], 'n2').length, wire.open, wire.loads]).toEqual([0, 0, true, 1])
    expect(labels(menuItems()).slice(0, 1)).toEqual([`# ${drawn()[0][1]}`])
  })
})

describe('what the note\'s editor writes, drawn outside it', () => {
  /** Each node and mark of the shipping schema: what loads one, and the element
   *  its markdown must draw as through the sanctioned instance. Nodes sharing a
   *  case share one load. */
  const TABLE = { html: '<table><tr><th><p>H</p></th></tr><tr><td><p>c</p></td></tr></table>', drawn: 'table tr th + *, table tr td' }
  const LIST = { html: '<ul><li><p>a</p></li></ul>', drawn: 'ul:not([data-type]) > li' }
  const TASKS = { html: '<ul data-type="taskList"><li data-type="taskItem" data-checked="true"><p>a</p></li></ul>', drawn: 'ul[data-type="taskList"] > li[data-type="taskItem"][data-checked="true"] > label > input:checked' }
  /** @type {Record<string, {html: string, drawn: string}>} */
  const CASES = {
    paragraph: { html: '<p>plain</p>', drawn: 'p' },
    text: { html: '<p>plain</p>', drawn: 'p' },
    blockquote: { html: '<blockquote><p>q</p></blockquote>', drawn: 'blockquote > p' },
    bulletList: LIST,
    listItem: LIST,
    orderedList: { html: '<ol><li><p>a</p></li></ol>', drawn: 'ol > li' },
    hardBreak: { html: '<p>a<br>b</p>', drawn: 'p > br' },
    heading: { html: '<h2>h</h2>', drawn: 'h2' },
    horizontalRule: { html: '<p>a</p><hr><p>b</p>', drawn: 'hr' },
    table: TABLE,
    tableRow: TABLE,
    tableHeader: TABLE,
    tableCell: TABLE,
    image: { html: '<img src="https://example.com/x.png">', drawn: 'img[src="https://example.com/x.png"]' },
    codeBlock: { html: '<pre><code>let x</code></pre>', drawn: 'pre > code' },
    taskList: TASKS,
    taskItem: TASKS,
    bold: { html: '<p><strong>b</strong></p>', drawn: 'strong' },
    italic: { html: '<p><em>i</em></p>', drawn: 'em' },
    strike: { html: '<p><s>s</s></p>', drawn: 's' },
    code: { html: '<p><code>c</code></p>', drawn: 'p > code' },
    underline: { html: '<p><u>u</u></p>', drawn: 'u' },
    highlight: { html: '<p><mark>m</mark></p>', drawn: 'mark' },
    link: { html: '<p><a href="https://example.com">l</a></p>', drawn: 'a[href="https://example.com"]' },
  }
  /** Never drawn as prose: the top node, the transparent prose container, the
   *  slide divider, and every Sieve block, which its own kind draws. */
  const EXCLUDED = (/** @type {string} */ name) => ['doc', 'proseGroup', 'slideMarker'].includes(name) || name.startsWith('sieve-')

  it('has a case for every node and mark the schema holds', async () => {
    const { ed } = await mounted()
    const names = [...Object.keys(ed.schema.nodes), ...Object.keys(ed.schema.marks)].filter((n) => !EXCLUDED(n))
    expect(names.filter((n) => !CASES[n])).toEqual([])
  })

  it.each(Object.entries(CASES))('draws a written %s as the editor would', async (_name, { html, drawn }) => {
    const { ed } = await mounted()
    ed.commands.setContent(html)
    const host = document.createElement('div')
    host.innerHTML = renderSanctionedMarkdown(ed.storage.markdown.getMarkdown())
    expect(host.innerHTML).not.toContain('&lt;')
    expect(host.querySelector(drawn)).not.toBeNull()
  })
})

describe('a checklist in a note', () => {
  /** The checkbox of the task item reading `text`. @param {string} text */
  const boxOf = (text) => /** @type {HTMLInputElement} */ ([...document.querySelectorAll('li[data-checked]')]
    .find((li) => (li.textContent || '').includes(text))?.querySelector('input'))

  beforeEach(() => {
    blocks = {
      b1: held('b1', 'prose', { content: '- [ ] my own task\n- [x] my finished one' }),
      x1: held('x1', 'ai-block', {
        status: 'COMPLETE', type: 'ASK',
        question: [{ kind: 'prose', attrs: { id: 'q1', content: 'a list?' } }],
        answer: [{ kind: 'prose', attrs: { id: 'a1', content: '- [ ] an answered task\n- [x] a done one' } }],
      }),
    }
    order = ['b1', 'x1']
  })

  it('cannot be ticked in an ai-block\'s answer, and still can in the note\'s own prose', async () => {
    const { ed } = await mounted()
    expect([boxOf('an answered task')?.disabled, boxOf('a done one')?.disabled, boxOf('a done one')?.checked]).toEqual([true, true, true])
    const own = boxOf('my own task')
    expect(own.disabled).toBe(false)
    own.checked = true
    own.dispatchEvent(new Event('change', { bubbles: true }))
    /** @type {boolean[]} */ const ticked = []
    ed.state.doc.descendants((/** @type {any} */ n) => { if (n.type.name === 'taskItem' && n.textContent === 'my own task') ticked.push(n.attrs.checked) })
    expect(ticked).toEqual([true])
  })

  it('strikes a ticked item through only where its box can be ticked', async () => {
    const sheet = document.createElement('style')
    sheet.textContent = fs.readFileSync(path.resolve(process.cwd(), 'src/static/editor.css'), 'utf8')
    document.head.appendChild(sheet)
    try {
      await mounted()
      const struck = (/** @type {string} */ text) => {
        const body = /** @type {Element} */ (boxOf(text).closest('li')?.lastElementChild)
        return getComputedStyle(body).textDecoration.includes('line-through')
      }
      expect({ own: struck('my finished one'), ownOpen: struck('my own task'), answered: struck('a done one') })
        .toEqual({ own: true, ownOpen: false, answered: false })
    } finally {
      sheet.remove()
    }
  })
})
