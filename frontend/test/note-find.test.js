// @ts-check
// note-find.test.js — find in a note, drawn by what drew each block: a node
// view's renderer for a structured block or a projected element, a
// NativeProseMarks for prose ProseMirror draws natively, and the ai-block's
// question elements by the views its renderer drew them with.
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
import { TextSelection } from '@tiptap/pm/state'
import { FakeHighlights } from './helpers/fake-highlights.js'
import { FIND_FEATURE } from '../src/static/contract/container-update-listener.js'
import { WysiwygSurface } from '../src/static/lens/document-editor/surfaces/wysiwyg-surface.js'
import { VerticalScroll } from '../src/static/renderers/vertical-scroll.js'
import { NativeProseMarks } from '../src/static/lens/document-editor/surfaces/native-prose-marks.js'

const { mark } = FakeHighlights

/** The note: prose, code, an ai-block whose question is one prose element and
 *  whose answer is a prose element drawn as two paragraphs and a code element,
 *  then prose again. */
const ORDER = Object.freeze(['b1', 'c1', 'x1', 'b2'])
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
  b2: held('b2', 'prose', { content: 'the paragraph below' }),
}

/** One match in each place a note draws text, in the host's reading order. */
const RESULT = Object.freeze({
  count: 6,
  blocks: [
    { blockId: 'b1', marks: [mark('paragraph', 0, 'prose')] },
    { blockId: 'c1', marks: [mark('codeword', 0, 'code')] },
    { blockId: 'q1', marks: [mark('question', 0, 'prose')] },
    { blockId: 'a1', marks: [mark('answer', 1, 'prose')] },
    { blockId: 'a2', marks: [mark('answercode', 0, 'code')] },
    { blockId: 'b2', marks: [mark('below', 0, 'prose')] },
  ],
})

/** What each place's match paints, in the result's order. */
const DRAWN = ['paragraph', 'codeword', 'question', 'answer', 'answercode', 'below']

/** The blocks and elements ProseMirror draws natively, the question aside: a
 *  question element is drawn by a renderer. */
const NATIVE = Object.freeze(['b1', 'a1', 'b2'])

/** Lets the body projection's deferred transaction run. */
const settle = async () => { for (let i = 0; i < 3; i++) await new Promise((r) => setTimeout(r, 0)) }

/** @type {Record<string, {id: string, kind: string, attrs: Record<string, any>}>} what the container holds now */
let blocks = BLOCKS

const provider = Object.freeze({
  getUuid: () => 'doc-1', getKind: () => 'note',
  getOrder: () => ORDER, getBlock: (/** @type {string} */ id) => blocks[id] || null,
  subscribe() {}, unsubscribe() {}, requestSetBlock() {}, requestRetry() {}, flush() {},
})

/** @type {any} */ let surface = null
/** @type {FakeHighlights} */ let fake
/** @type {any} */ let scrolled // every bringing of a match into view

beforeEach(() => {
  blocks = BLOCKS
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

/** The surface mounted and painted with the note. */
async function mounted() {
  const host = {
    uuid: 'doc-1', provider: provider, placeholder: '',
    claimKey: () => false, onSurfaceEvent() {}, flushSave() {}, consumeInsertAnchor() {},
    getCapabilities: () => ({ markdown: true, mentions: false, commands: false, blocks: true }),
  }
  surface = new WysiwygSurface(/** @type {any} */ (host))
  const root = document.createElement('div')
  document.body.appendChild(root)
  surface.mount(root, null)
  surface.applyContainerChange({ blockIds: ORDER }, provider)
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
    s.setMarkResult(FIND_FEATURE, RESULT)
    expect(fake.find().all.sort()).toEqual([...DRAWN].sort())
  })

  it('draws an answer element projected as several nodes as one reading, joined as its text is', async () => {
    const { s, ed } = await mounted()
    s.setMarkResult(FIND_FEATURE, { count: 2, blocks: [{ blockId: 'a1', marks: [mark('part\nsecond', 0, 'prose'), mark('answer', 1, 'prose')] }] })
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
    s.setMarkResult(FIND_FEATURE, RESULT)
    expect(s.findPosition()).toEqual({ current: 1, total: 6 })
    expect(fake.find().current).toEqual(['paragraph'])
    expect(scrolled).not.toHaveBeenCalled()
  })

  it('steps through the matches in the result\'s order, one current at a time, revealing each', async () => {
    const { s } = await mounted()
    s.setMarkResult(FIND_FEATURE, RESULT)
    /** @type {Array<[string|undefined, string[]]>} */ const seen = []
    for (let i = 0; i < DRAWN.length; i++) {
      s.findStep(1)
      seen.push([s.currentFindMark()?.blockId, fake.find().current])
    }
    expect(seen).toEqual([
      ['c1', ['codeword']], ['q1', ['question']], ['a1', ['answer']],
      ['a2', ['answercode']], ['b2', ['below']], ['b1', ['paragraph']],
    ])
    expect(scrolled).toHaveBeenCalledTimes(DRAWN.length)
  })

  it('takes every match down with an empty result', async () => {
    const { s } = await mounted()
    s.setMarkResult(FIND_FEATURE, RESULT)
    s.setMarkResult(FIND_FEATURE, { count: 0, blocks: [] })
    expect(fake.find()).toEqual({ all: [], current: [] })
    expect(s.findStep(1)).toEqual({ current: 0, total: 0 })
    expect(s.currentFindMark()).toBeNull()
  })

  it.each([
    ['a paragraph', 'paragraph above', 'b1', 'paragraph', 'prose'],
    ['a code block', 'let codeword', 'c1', 'codeword', 'code'],
  ])('draws the marks of %s again over what typing in it changed, without bringing them into view', async (_name, text, blockId, quote, cls) => {
    const { s, ed } = await mounted()
    s.setMarkResult(FIND_FEATURE, { count: 1, blocks: [{ blockId, marks: [mark(quote, 0, cls)] }] })
    const at = textStart(ed, text)
    ed.view.dispatch(ed.state.tr.setSelection(TextSelection.create(ed.state.doc, at)).insertText('typed '))
    expect(fake.find()).toEqual({ all: [quote], current: [quote] })
    expect(scrolled).not.toHaveBeenCalled()
  })

  it('draws an answer projected again with the marks its elements held, the current one still current', async () => {
    const { s } = await mounted()
    s.setMarkResult(FIND_FEATURE, RESULT)
    for (let i = 0; i < 4; i++) s.findStep(1)
    const x1 = BLOCKS.x1
    blocks = Object.assign({}, BLOCKS, { x1: held('x1', 'ai-block', Object.assign({}, x1.attrs, {
      answer: x1.attrs.answer.concat([{ kind: 'prose', attrs: { id: 'a3', content: 'one more line' } }]),
    })) })
    s.applyContainerChange({ blockIds: ['x1'] }, provider)
    await settle()
    expect(fake.find().all.sort()).toEqual([...DRAWN].sort())
    expect(fake.find().current).toEqual(['answercode'])
    expect(scrolled).toHaveBeenCalledTimes(4)
  })

  it('draws a block whose node view was built again with the marks it held, without a new result', async () => {
    const { s, ed } = await mounted()
    s.setMarkResult(FIND_FEATURE, RESULT)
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
    s.setMarkResult(FIND_FEATURE, RESULT)
    expect(NATIVE.map((id) => drawn.of(id) instanceof NativeProseMarks)).toEqual(NATIVE.map(() => true))
    s.setMarkResult(FIND_FEATURE, { count: 0, blocks: [] })
    expect(NATIVE.map((id) => drawn.of(id))).toEqual(NATIVE.map(() => null))
  })

  it('with marks held, draws again only the paragraph an edit changed', async () => {
    const { s, ed } = await mounted()
    s.setMarkResult(FIND_FEATURE, RESULT)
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
    s.setMarkResult(FIND_FEATURE, RESULT)
    const first = ed.state.doc.firstChild
    ed.view.dispatch(ed.state.tr.delete(0, first.nodeSize))
    expect(fake.find().all).not.toContain('paragraph')
    expect(fake.find().all).toContain('below')
  })

  it('draws find with no decoration: per-block frames for find draw nothing', async () => {
    const { s } = await mounted()
    s.setTextMarks(FIND_FEATURE, 'b1', [mark('paragraph', 0, 'prose')])
    expect(fake.find()).toEqual({ all: [], current: [] })
    expect(document.querySelector('[class*="find"]')).toBeNull()
  })
})
