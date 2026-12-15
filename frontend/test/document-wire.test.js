// @ts-check
// document-wire.test.js — DocumentService over the bound services: which bound
// call each verb makes and with what, that what a call changed is folded into
// the container's model BEFORE the verb answers, that a container's calls run one
// at a time in order with its tab's close last, and how each failure reaches the
// caller. The services are fakeServices spies; nothing reaches Go.

import { describe, it, expect, vi, afterEach } from 'vitest'
import { documentRig, change, content } from './helpers/service-rig.js'
import { DocumentService } from '../src/static/container/document-service.js'
import { ContainerModelFeed } from '../src/static/container/container-model-feed.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'

/** A promise the test settles. */
function deferred() {
  /** @type {(value?: any) => void} */ let resolve = () => {}
  /** @type {(reason?: any) => void} */ let reject = () => {}
  const promise = new Promise((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

/** A failure as the Wails runtime raises one: Go's error marshalled as `cause`.
 *  @param {string} message @param {Record<string, any>} [cause] */
const goError = (message, cause) => Object.assign(new Error(message), { cause })

/** Runs queued work to quiescence. */
const settle = async () => { for (let i = 0; i < 10; i++) await Promise.resolve() }

/** The spy of one bound call. @param {{services: any}} rig @param {string} service @param {string} method
 *  @returns {import('vitest').Mock} */
const bound = (rig, service, method) => rig.services[service][method]

const SEED = [
  { id: 'p1', kind: 'prose', attrs: { content: 'hello' } },
  { id: 'c1', kind: 'code', attrs: { source: 'x=1' } },
]

afterEach(() => vi.restoreAllMocks())

describe('DocumentService construction', () => {
  it.each([
    ['no services', null, new ContainerModelFeed()],
    ['services without events', { editor: {}, notebooks: {}, prompts: {} }, new ContainerModelFeed()],
    ['no feed', { editor: {}, notebooks: {}, prompts: {}, events: {} }, null],
  ])('refuses %s', (_, services, feed) => {
    expect(() => new DocumentService(/** @type {any} */ (services), /** @type {any} */ (feed))).toThrow(ContractViolation)
  })
})

describe('DocumentService.load and restore — the host facts, and the container to the model as a load', () => {
  /** Each verb that serves a container whole: its name, the bound call it makes, and how it is asked. */
  const LOADS = [
    ['load', 'Load', ['doc-1'], (/** @type {any} */ ds) => ds.load('doc-1')],
    ['restore', 'Restore', ['doc-1', 4], (/** @type {any} */ ds) => ds.restore('doc-1', 4)],
  ]

  it.each(LOADS)('%s answers only what the HOST acts on, the version from the container\'s meta', async (_verb, method, args, ask) => {
    const rig = documentRig()
    rig.services.editor[method].mockResolvedValueOnce(content('doc-1', {
      body: 'B', mode: 'markdown', meta: { version: '7' }, tab: { scroll: 120, presenting: true }, blocks: SEED,
      traits: { readOnly: true, reloadOnContentChange: true },
    }))
    await expect(ask(rig.documentService)).resolves.toEqual({
      body: 'B', meta: { mode: 'markdown' }, scroll: 120, version: 7, presenting: true,
      traits: { holdsText: true, readOnly: true, reloadOnContentChange: true },
    })
    expect(rig.services.editor[method]).toHaveBeenCalledWith(...args)
  })

  it.each(LOADS)('%s resets the model to the container served — its blocks, name, meta and abilities — before it answers', async (_verb, method, _args, ask) => {
    const rig = documentRig({ blocks: [{ id: 'old', kind: 'code' }] })
    rig.services.editor[method].mockResolvedValueOnce(content('doc-1', {
      name: 'Kitchen', meta: { version: '3' }, blocks: SEED, abilities: { find: true },
    }))
    await ask(rig.documentService).then(() => {
      expect(rig.model.getOrder()).toEqual(['p1', 'c1'])
      expect(rig.model.getName()).toBe('Kitchen')
      expect(rig.model.getMeta()).toEqual({ version: '3' })
      expect(rig.model.getAbilities()).toEqual({ find: true })
    })
  })

  it.each(LOADS)('%s rejects when Go refuses the container, and leaves the model as it was', async (_verb, method, _args, ask) => {
    const rig = documentRig({ blocks: SEED })
    rig.services.editor[method].mockRejectedValueOnce(goError('refused'))
    await expect(ask(rig.documentService)).rejects.toThrow('refused')
    expect(rig.model.getOrder()).toEqual(['p1', 'c1'])
  })

  it('loads a prompt as its addendum, shown as markdown', async () => {
    const rig = documentRig()
    rig.services.prompts.Addendum.mockResolvedValueOnce('be brief')
    await expect(rig.documentService.loadPrompt('note-meta')).resolves.toEqual({
      body: 'be brief', meta: { mode: 'markdown' }, scroll: 0, version: 0, presenting: false,
      traits: { holdsText: true, readOnly: false, reloadOnContentChange: false },
    })
    expect(rig.services.prompts.Addendum).toHaveBeenCalledWith('note-meta')
  })
})

describe('DocumentService verbs — the bound call each makes', () => {
  /** @type {Array<[string, (ds: DocumentService) => unknown, string, string, any[]]>} */
  const verbs = [
    ['persist', (ds) => ds.persist('doc-1'), 'editor', 'Flush', ['doc-1']],
    ['setPresenting', (ds) => ds.setPresenting('doc-1', true), 'editor', 'SetPresenting', ['doc-1', true]],
    ['focus', (ds) => ds.focus('doc-1'), 'editor', 'Focus', ['doc-1']],
    ['flushContents', (ds) => ds.flushContents('doc-1', '# body'), 'editor', 'UpdateMarkdown', ['doc-1', '# body']],
    ['getContents', (ds) => ds.getContents('doc-1'), 'editor', 'EnterMarkdown', ['doc-1']],
    ['exportAs', (ds) => ds.exportAs('doc-1', 'markdown'), 'editor', 'ExportAs', ['doc-1', 'markdown']],
    ['retry', (ds) => ds.retry('doc-1', 'b1'), 'editor', 'RetryBlockJob', ['doc-1', 'b1']],
    ['setFeature', (ds) => ds.setFeature('doc-1', 'find', true, { term: 'x' }), 'editor', 'SetFeature', ['doc-1', 'find', true, { term: 'x' }]],
    ['setFeature with no parameters', (ds) => ds.setFeature('doc-1', 'spell-check', false), 'editor', 'SetFeature', ['doc-1', 'spell-check', false, {}]],
    ['detectExtractions', (ds) => ds.detectExtractions('doc-1', 'prose', [{ mimeType: 'text/plain', content: 'x' }]), 'editor', 'DetectExtractions', ['doc-1', 'prose', [{ mimeType: 'text/plain', content: 'x' }]]],
    ['extract', (ds) => ds.extract('doc-1', 'b1', 'code', 'transform', [{ mimeType: 'text/plain', content: 'x' }]), 'editor', 'Extract', ['doc-1', 'code', [{ mimeType: 'text/plain', content: 'x' }], 'transform', 'b1']],
    ['paste', (ds) => ds.paste('doc-1', { afterBlockId: 'b1' }, [{ mimeType: 'text/plain', content: 'x' }]), 'editor', 'Paste', ['doc-1', { afterBlockId: 'b1' }, [{ mimeType: 'text/plain', content: 'x' }]]],
    ['place', (ds) => ds.place('doc-1', { atFront: true }, [{ mimeType: 'image/png', content: 'a' }]), 'editor', 'Place', ['doc-1', { atFront: true }, [{ mimeType: 'image/png', content: 'a' }]]],
    ['pasteSlice', (ds) => ds.pasteSlice('doc-1', {}, [[{ mimeType: 'text/plain', content: 'x' }]]), 'editor', 'PasteSlice', ['doc-1', {}, [[{ mimeType: 'text/plain', content: 'x' }]]]],
    ['chatAppendExchange', (ds) => ds.chatAppendExchange('doc-1', [{ kind: 'prose', attrs: { content: 'why?' } }, { kind: 'code', attrs: { id: 'b-1', source: 'x' } }]),
      'editor', 'AppendExchange', ['doc-1', [{ ID: '', Kind: 'prose', Attrs: { content: 'why?' }, Aliases: [] }, { ID: 'b-1', Kind: 'code', Attrs: { id: 'b-1', source: 'x' }, Aliases: [] }]]],
    ['inkDescribe', (ds) => ds.inkDescribe('doc-1'), 'editor', 'NameNow', ['doc-1']],
    ['inkTranscriptDocument', (ds) => ds.inkTranscriptDocument('doc-1', 'pg1'), 'editor', 'NewDocumentFromTranscript', ['doc-1', 'pg1']],
    ['inkPage', (ds) => ds.inkPage('doc-1', 'pg1'), 'notebooks', 'InkPage', ['doc-1', 'pg1', '']],
    ['inkPage naming its renderer', (ds) => ds.inkPage('doc-1', 'pg1', 'svg-1'), 'notebooks', 'InkPage', ['doc-1', 'pg1', 'svg-1']],
    ['inkKeepDrawing', (ds) => ds.inkKeepDrawing('doc-1', 'pg1', 'k1', '<svg/>'), 'notebooks', 'KeepDrawing', ['doc-1', 'pg1', 'k1', '<svg/>']],
    ['inkPageViewed', (ds) => ds.inkPageViewed('doc-1', 'pg1'), 'notebooks', 'PageViewed', ['doc-1', 'pg1']],
    ['inkOpenOnTablet', (ds) => ds.inkOpenOnTablet('doc-1', 'pg1'), 'notebooks', 'OpenOnTablet', ['doc-1', 'pg1']],
    ['promptText', (ds) => ds.promptText('note-meta'), 'prompts', 'Addendum', ['note-meta']],
    ['savePrompt', (ds) => ds.savePrompt('note-meta', 'be brief'), 'prompts', 'SaveAddendum', ['note-meta', 'be brief']],
  ]

  it.each(verbs)('%s', async (_, act, service, method, args) => {
    const rig = documentRig()
    const pending = act(rig.documentService)
    await settle()
    await pending
    expect(bound(rig, service, method).mock.calls).toEqual([args])
  })

  /** @type {Array<[string, (ds: DocumentService) => unknown, string]>} */
  const forgotten = [
    ['persist', (ds) => ds.persist('doc-1'), 'Flush'],
    ['setPresenting', (ds) => ds.setPresenting('doc-1', true), 'SetPresenting'],
    ['focus', (ds) => ds.focus('doc-1'), 'Focus'],
    ['flushContents', (ds) => ds.flushContents('doc-1', 'x'), 'UpdateMarkdown'],
    ['retry', (ds) => ds.retry('doc-1', 'b1'), 'RetryBlockJob'],
    ['setFeature', (ds) => ds.setFeature('doc-1', 'find', true), 'SetFeature'],
    ['chatAppendExchange', (ds) => ds.chatAppendExchange('doc-1', [{ kind: 'prose', attrs: {} }]), 'AppendExchange'],
  ]

  it.each(forgotten)('%s answers nothing, and logs a failure rather than rejecting', async (_, act, method) => {
    const rig = documentRig()
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    bound(rig, 'editor', method).mockRejectedValueOnce(goError('boom'))
    expect(act(rig.documentService)).toBeUndefined()
    await settle()
    expect(warn).toHaveBeenCalledTimes(1)
  })

  it.each([
    ['inkKeepDrawing', (/** @type {DocumentService} */ ds) => ds.inkKeepDrawing('doc-1', 'pg1', 'k', '<svg/>'), 'KeepDrawing'],
    ['inkPageViewed', (/** @type {DocumentService} */ ds) => ds.inkPageViewed('doc-1', 'pg1'), 'PageViewed'],
  ])('%s answers nothing, and logs a failure rather than rejecting', async (_, act, method) => {
    const rig = documentRig()
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    bound(rig, 'notebooks', method).mockRejectedValueOnce(goError('boom'))
    expect(act(rig.documentService)).toBeUndefined()
    await settle()
    expect(warn).toHaveBeenCalledTimes(1)
  })

  it.each([
    ['exportAs', (/** @type {DocumentService} */ ds) => ds.exportAs('doc-1', 'markdown'), 'ExportAs'],
    ['getContents', (/** @type {DocumentService} */ ds) => ds.getContents('doc-1'), 'EnterMarkdown'],
    ['detectExtractions', (/** @type {DocumentService} */ ds) => ds.detectExtractions('doc-1', 'prose', []), 'DetectExtractions'],
    ['paste', (/** @type {DocumentService} */ ds) => ds.paste('doc-1', {}, []), 'Paste'],
    ['createBlock', (/** @type {DocumentService} */ ds) => ds.createBlock('doc-1', 'prose', {}), 'ApplyOp'],
    ['inkDescribe', (/** @type {DocumentService} */ ds) => ds.inkDescribe('doc-1'), 'NameNow'],
    ['inkTranscriptDocument', (/** @type {DocumentService} */ ds) => ds.inkTranscriptDocument('doc-1', 'pg1'), 'NewDocumentFromTranscript'],
  ])('%s rejects when its call fails', async (_, act, method) => {
    const rig = documentRig()
    bound(rig, 'editor', method).mockRejectedValueOnce(goError('boom'))
    await expect(act(rig.documentService)).rejects.toThrow('boom')
  })

  it('answers detectExtractions\' offers, and none for Go\'s null', async () => {
    const rig = documentRig()
    rig.services.editor.DetectExtractions.mockResolvedValueOnce([{ kind: 'code', actions: ['extract'] }]).mockResolvedValueOnce(null)
    await expect(rig.documentService.detectExtractions('doc-1', 'prose', [])).resolves.toEqual([{ kind: 'code', actions: ['extract'] }])
    await expect(rig.documentService.detectExtractions('doc-1', 'prose', [])).resolves.toEqual([])
  })

  it('answers a paste\'s and a placement\'s PasteResult', async () => {
    const rig = documentRig()
    rig.services.editor.Paste.mockResolvedValueOnce({ result: { outcome: 'content', html: '<p>x</p>' }, changes: [] })
    rig.services.editor.Place.mockResolvedValueOnce({ result: { outcome: 'block', kind: 'smart-image', id: 'i1' }, changes: [] })
    await expect(rig.documentService.paste('doc-1', {}, [])).resolves.toEqual({ outcome: 'content', html: '<p>x</p>' })
    await expect(rig.documentService.place('doc-1', {}, [])).resolves.toEqual({ outcome: 'block', kind: 'smart-image', id: 'i1' })
  })
})

describe('DocumentService membership verbs — the block op Go applies', () => {
  /** @type {Array<[string, (ds: DocumentService) => Promise<void>, Record<string, any>]>} */
  const ops = [
    ['create, after a block', (ds) => ds.createBlock('doc-1', 'prose', { content: 'hi' }, { afterBlockId: 'b1' }),
      { type: 'create-block', blockId: '', kind: 'prose', attrs: { content: 'hi' }, afterBlockId: 'b1' }],
    ['create, at the front, named by its creator, with aliases', (ds) => ds.createBlock('doc-1', 'prose', { content: 'x', id: 'born-1' }, { atFront: true }, { aliases: ['old-1'] }),
      { type: 'create-block', blockId: 'born-1', kind: 'prose', attrs: { content: 'x', id: 'born-1' }, aliases: ['old-1'], atFront: true }],
    ['create, appended: no position at all', (ds) => ds.createBlock('doc-1', 'prose', { content: 'hi' }),
      { type: 'create-block', blockId: '', kind: 'prose', attrs: { content: 'hi' } }],
    ['update', (ds) => ds.updateBlock('doc-1', 'co-1', 'code', { source: 'x = 1' }),
      { type: 'update-block', blockId: 'co-1', kind: 'code', attrs: { source: 'x = 1' } }],
    ['update with no patch: an empty bag', (ds) => ds.updateBlock('doc-1', 'co-1', 'code', /** @type {any} */ (undefined)),
      { type: 'update-block', blockId: 'co-1', kind: 'code', attrs: {} }],
    ['replace', (ds) => ds.replaceBlock('doc-1', 'co-1', 'ai-block', { answer: [] }),
      { type: 'replace-block', blockId: 'co-1', kind: 'ai-block', attrs: { answer: [] } }],
    ['delete', (ds) => ds.deleteBlock('doc-1', 'b9'), { type: 'delete-block', blockId: 'b9' }],
    ['set the order', (ds) => ds.setBlockOrder('doc-1', ['b2', 'b1']), { type: 'set-order', blockId: '', order: ['b2', 'b1'] }],
  ]

  it.each(ops)('%s', async (_, act, op) => {
    const rig = documentRig()
    await act(rig.documentService)
    expect(rig.services.editor.ApplyOp.mock.calls).toEqual([['doc-1', op]])
  })
})

describe('DocumentService — what a call changed is folded before it answers', () => {
  /** @type {Array<[string, any, string[], Record<string, any>]>} */
  const kinds = [
    ['inserted, at its index', change.inserted('i1', 'code', { source: 'y' }, 1), ['p1', 'i1', 'c1'], { i1: { source: 'y', id: 'i1' } }],
    ['updated, whole', change.updated('c1', 'code', { source: 'x=2' }), ['p1', 'c1'], { c1: { source: 'x=2', id: 'c1' } }],
    ['replaced, in the slot it replaces', change.replaced('c1', 'd1', 'diagram', { source: 'g' }), ['p1', 'd1'], { d1: { source: 'g', id: 'd1' }, c1: null }],
    ['removed', change.removed('p1'), ['c1'], { p1: null }],
    ['order', change.order(['c1', 'p1']), ['c1', 'p1'], {}],
  ]

  /** @type {Array<[string, string, (changes: any[]) => any, (ds: DocumentService) => Promise<unknown>]>} */
  const calls = [
    ['a block op', 'ApplyOp', (changes) => changes, (ds) => ds.createBlock('doc-1', 'code', {})],
    ['an extraction', 'Extract', (changes) => changes, (ds) => ds.extract('doc-1', 'p1', 'code', 'extract', [])],
    ['a slice paste', 'PasteSlice', (changes) => changes, (ds) => ds.pasteSlice('doc-1', {}, [])],
    ['a paste', 'Paste', (changes) => ({ result: { outcome: 'block' }, changes }), (ds) => ds.paste('doc-1', {}, [])],
    ['a placement', 'Place', (changes) => ({ result: { outcome: 'block' }, changes }), (ds) => ds.place('doc-1', {}, [])],
    ['a text replace', 'ReplaceText', (changes) => changes[0],
      (ds) => ds.replaceText('doc-1', /** @type {any} */ ({ blockId: 'p1', quote: 'hello', grain: 'word' }), 'hi')],
  ]

  for (const [callName, method, answer, act] of calls) {
    it.each(kinds)(`${callName}: %s`, async (_, one, order, attrs) => {
      const rig = documentRig({ blocks: SEED })
      bound(rig, 'editor', method).mockResolvedValueOnce(answer([one]))
      await act(rig.documentService).then(() => {
        expect(rig.model.getOrder()).toEqual(order)
        for (const [id, want] of Object.entries(attrs)) expect(rig.model.getBlock(id)?.attrs ?? null).toEqual(want)
      })
    })
  }

  it.each([
    ['setFeature', 'SetFeature', (/** @type {DocumentService} */ ds) => ds.setFeature('doc-1', 'find', true, { replaceAll: 'x' })],
    ['chatAppendExchange', 'AppendExchange', (/** @type {DocumentService} */ ds) => ds.chatAppendExchange('doc-1', [{ kind: 'prose', attrs: {} }])],
  ])('%s folds what it changed, though nobody awaits it', async (_, method, act) => {
    const rig = documentRig({ blocks: SEED })
    bound(rig, 'editor', method).mockResolvedValueOnce([change.inserted('x1', 'prose', {}, -1)])
    act(rig.documentService)
    await settle()
    expect(rig.model.getOrder()).toEqual(['p1', 'c1', 'x1'])
  })

  it('folds the changes in the order Go returned them', async () => {
    const rig = documentRig({ blocks: SEED })
    rig.services.editor.ApplyOp.mockResolvedValueOnce([change.inserted('i1', 'code', {}, 0), change.order(['p1', 'c1', 'i1']), change.removed('c1')])
    await rig.documentService.createBlock('doc-1', 'code', {})
    expect(rig.model.getOrder()).toEqual(['p1', 'i1'])
  })

  it('folds nothing for a container with no model, and still answers', async () => {
    const rig = documentRig()
    rig.services.editor.ApplyOp.mockResolvedValueOnce([change.inserted('i1', 'code', {}, 0)])
    await expect(rig.documentService.createBlock('doc-9', 'code', {})).resolves.toBeUndefined()
    expect(rig.feed.get('doc-9')).toBeNull()
  })
})

describe('DocumentService mode switch — markdown, and back to blocks', () => {
  it('setContents keeps the text, re-enters WYSIWYG, and resets the model to Go\'s reparse before it answers', async () => {
    const rig = documentRig({ blocks: SEED })
    rig.services.editor.EnterWysiwyg.mockResolvedValueOnce(content('doc-1', { blocks: [{ id: 'r1', kind: 'prose', attrs: { content: 'raw' } }] }))
    await rig.documentService.setContents('doc-1', '# raw').then(() => {
      expect(rig.model.getOrder()).toEqual(['r1'])
    })
    expect(rig.services.editor.UpdateMarkdown).toHaveBeenCalledWith('doc-1', '# raw')
    expect(rig.services.editor.EnterWysiwyg.mock.invocationCallOrder[0]).toBeGreaterThan(rig.services.editor.UpdateMarkdown.mock.invocationCallOrder[0])
  })

  it.each([
    ['the text is refused', 'UpdateMarkdown', 0],
    ['WYSIWYG is refused', 'EnterWysiwyg', 1],
  ])('setContents rejects when %s, and the model stays as it was', async (_, method, enters) => {
    const rig = documentRig({ blocks: SEED })
    bound(rig, 'editor', method).mockRejectedValueOnce(goError('refused'))
    await expect(rig.documentService.setContents('doc-1', '# raw')).rejects.toThrow('refused')
    expect(rig.services.editor.EnterWysiwyg).toHaveBeenCalledTimes(enters)
    expect(rig.model.getOrder()).toEqual(['p1', 'c1'])
  })

  it('getContents answers the markdown Go entered', async () => {
    const rig = documentRig()
    rig.services.editor.EnterMarkdown.mockResolvedValueOnce('# doc')
    await expect(rig.documentService.getContents('doc-1')).resolves.toBe('# doc')
  })
})

describe('DocumentService.replaceText — the write the marks made possible', () => {
  const mark = { blockId: 'p1', locator: 'content', quote: 'teh', occurrence: 1, grain: 'word', start: 12, end: 15 }

  it('sends the anchor whole, as Go spells a TextEdit; an empty replacement is a deletion', async () => {
    const rig = documentRig()
    await rig.documentService.replaceText('doc-1', /** @type {any} */ (mark), '')
    expect(rig.services.editor.ReplaceText.mock.calls).toEqual([['doc-1', {
      BlockID: 'p1', Locator: 'content', Quote: 'teh', Occurrence: 1, Grain: 'word', Start: 12, End: 15, Replacement: '',
    }]])
  })

  it.each([
    ['no block named', { blockId: '' }],
    ['no quote', { quote: '' }],
    ['no grain', { grain: '' }],
  ])('refuses an anchor with %s, calling nothing', (_, broken) => {
    const rig = documentRig()
    expect(() => rig.documentService.replaceText('doc-1', /** @type {any} */ ({ ...mark, ...broken }), 'the')).toThrow(ContractViolation)
    expect(rig.services.editor.ReplaceText).not.toHaveBeenCalled()
  })

  it.each([
    ['the edit was made', () => Promise.resolve(change.replaced('p1', 'p1', 'prose', { content: 'the' })), 'ok'],
    ['Go\'s StaleText: the anchor no longer names the text', () => Promise.reject(goError('stale', { reason: 'stale', blockId: 'p1' })), 'stale'],
    ['any other failure', () => Promise.reject(goError('boom')), 'error'],
  ])('resolves the outcome word: %s', async (_, answer, outcome) => {
    const rig = documentRig()
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    rig.services.editor.ReplaceText.mockImplementationOnce(answer)
    await expect(rig.documentService.replaceText('doc-1', /** @type {any} */ (mark), 'the')).resolves.toBe(outcome)
  })
})

describe('DocumentService ink', () => {
  it('answers the page, the seq and key it reflects, and the events that follow it', async () => {
    const rig = documentRig()
    const after = [{ uuid: 'doc-1', change: 'stroke-added', pageId: 'pg1', seq: 11 }]
    rig.services.notebooks.InkPage.mockResolvedValueOnce({ pageId: 'pg1', seq: 10, key: 'k', page: { strokes: [] }, after })
    await expect(rig.documentService.inkPage('doc-1', 'pg1')).resolves.toEqual({ page: { strokes: [] }, drawing: null, seq: 10, key: 'k', after })
  })

  it('answers the drawing kept in place of the page', async () => {
    const rig = documentRig()
    rig.services.notebooks.InkPage.mockResolvedValueOnce({ pageId: 'pg1', seq: 10, key: 'k', drawing: '<svg/>', after: [] })
    await expect(rig.documentService.inkPage('doc-1', 'pg1', 'svg-1')).resolves.toEqual({ page: null, drawing: '<svg/>', seq: 10, key: 'k', after: [] })
  })

  it.each([
    ['syncing', { reason: 'syncing', pageId: 'pg1' }, DocumentService.InkPageRefusal.SYNCING],
    ['for no reason it names', { reason: '', pageId: 'pg1' }, ''],
    ['with no cause', undefined, ''],
  ])('rejects a refused page, naming why: %s', async (_, cause, reason) => {
    const rig = documentRig()
    rig.services.notebooks.InkPage.mockRejectedValueOnce(goError('refused', cause))
    await expect(rig.documentService.inkPage('doc-1', 'pg1')).rejects.toMatchObject({ reason })
  })

  it('answers what came of asking the tablet to open a page', async () => {
    const rig = documentRig()
    rig.services.notebooks.OpenOnTablet.mockResolvedValueOnce({ outcome: 'unreachable', reason: 'asleep', message: 'x' })
    await expect(rig.documentService.inkOpenOnTablet('doc-1', 'pg1')).resolves.toEqual({ outcome: 'unreachable', reason: 'asleep' })
  })

  it('answers the uuid of the document made from a transcript', async () => {
    const rig = documentRig()
    rig.services.editor.NewDocumentFromTranscript.mockResolvedValueOnce('new-doc')
    await expect(rig.documentService.inkTranscriptDocument('doc-1', 'pg1')).resolves.toBe('new-doc')
  })

  it('observes the ink events of its notebook alone, in order, until unsubscribed', () => {
    const rig = documentRig()
    /** @type {any[]} */ const seen = []
    const stop = rig.documentService.observeInk('doc-1', (e) => seen.push(e.seq))
    rig.services.events.emit('ink', { uuid: 'doc-1', change: 'stroke-added', seq: 1 })
    rig.services.events.emit('ink', { uuid: 'doc-2', change: 'stroke-added', seq: 2 })
    rig.services.events.emit('ink', { uuid: 'doc-1', change: 'live', seq: 3 })
    stop()
    rig.services.events.emit('ink', { uuid: 'doc-1', change: 'live', seq: 4 })
    expect(seen).toEqual([1, 3])
  })
})

describe('DocumentService — one call at a time per container, its tab\'s close last', () => {
  it('runs a container\'s calls in the order they were made, each after the last settled', async () => {
    const rig = documentRig()
    const first = deferred()
    rig.services.editor.ApplyOp.mockImplementationOnce(() => first.promise)
    const one = rig.documentService.createBlock('doc-1', 'code', {})
    const two = rig.documentService.deleteBlock('doc-1', 'b1')
    await settle()
    expect(rig.services.editor.ApplyOp).toHaveBeenCalledTimes(1)
    first.resolve([])
    await Promise.all([one, two])
    expect(rig.services.editor.ApplyOp.mock.calls.map((c) => c[1].type)).toEqual(['create-block', 'delete-block'])
  })

  it('a call that failed holds up nothing behind it', async () => {
    const rig = documentRig()
    rig.services.editor.ApplyOp.mockRejectedValueOnce(goError('boom'))
    const one = rig.documentService.createBlock('doc-1', 'code', {})
    const two = rig.documentService.deleteBlock('doc-1', 'b1')
    await expect(one).rejects.toThrow('boom')
    await expect(two).resolves.toBeUndefined()
  })

  it('a call on another container does not wait', async () => {
    const rig = documentRig()
    rig.services.editor.ApplyOp.mockImplementationOnce(() => new Promise(() => {}))
    rig.documentService.createBlock('doc-1', 'code', {})
    await rig.documentService.createBlock('doc-2', 'code', {})
    expect(rig.services.editor.ApplyOp).toHaveBeenCalledTimes(2)
  })

  it('closes the tabs once every call made before on any of their containers has settled', async () => {
    const rig = documentRig()
    const one = deferred()
    const two = deferred()
    rig.services.editor.ApplyOp.mockImplementationOnce(() => one.promise).mockImplementationOnce(() => two.promise)
    rig.documentService.createBlock('doc-1', 'code', {})
    rig.documentService.createBlock('doc-2', 'code', {}).catch(() => {})
    const closed = rig.documentService.closeTabs(['doc-1', 'doc-2'])
    await settle()
    one.resolve([])
    await settle()
    expect(rig.services.editor.CloseTabs).not.toHaveBeenCalled()
    two.reject(goError('boom'))
    await expect(closed).resolves.toEqual({ id: 'after-close', mode: 'wysiwyg' })
    expect(rig.services.editor.CloseTabs).toHaveBeenCalledWith(['doc-1', 'doc-2'])
  })
})
