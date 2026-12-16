// @ts-check
// document-wire.test.js — DocumentService over the ordered editor: what a load
// answers and resets, that what a call changed is folded into the container's
// model BEFORE the call answers, that a mode switch's two verbs reach Go as one
// turn, that a tab's close is queued after its container's calls, and how each
// failure reaches the caller. The services are fakeServices spies; nothing
// reaches Go. The order of single calls is the OrderedEditor's
// (ordered-editor.test.js).

import { describe, it, expect, vi, afterEach } from 'vitest'
import { documentRig, change, content, deferred, goError, settle, pageSession } from './helpers/service-rig.js'
import { DocumentService } from '../src/static/container/document-service.js'
import { ContainerModelFeed } from '../src/static/container/container-model-feed.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'
import { Refusal } from '../src/static/generated/bindings/sieve/sieve/domain/models.js'

/** The spy of one bound call. @param {{services: any}} rig @param {string} service @param {string} method
 *  @returns {import('vitest').Mock} */
const bound = (rig, service, method) => rig.services[service][method]

const SEED = [
  { id: 'p1', kind: 'prose', attrs: { content: 'hello' } },
  { id: 'c1', kind: 'code', attrs: { source: 'x=1' } },
]

afterEach(() => vi.restoreAllMocks())

describe('DocumentService construction', () => {
  const calls = { across: () => Promise.resolve() }
  it.each([
    ['no services', null, new ContainerModelFeed(), calls],
    ['services without the editor', {}, new ContainerModelFeed(), calls],
    ['no feed', { editor: {}, workspace: {} }, null, calls],
    ['no queue of the editor\'s calls', { editor: {}, workspace: {} }, new ContainerModelFeed(), null],
  ])('refuses %s', (_, services, feed, queue) => {
    expect(() => new DocumentService(/** @type {any} */ (services), /** @type {any} */ (feed), /** @type {any} */ (queue))).toThrow(ContractViolation)
  })
})

describe('DocumentService.load and restore — the host facts, and the container to the model as a load', () => {
  /** Each verb that serves a container whole: its name, the bound call it makes, and how it is asked. */
  const LOADS = [
    ['load', 'Load', ['doc-1'], (/** @type {any} */ ds) => ds.load('doc-1')],
    ['restore', 'Restore', ['doc-1', 4], (/** @type {any} */ ds) => ds.restore('doc-1', 4)],
  ]

  it.each(LOADS)('%s answers only what the HOST acts on', async (_verb, method, args, ask) => {
    const rig = documentRig()
    rig.services.editor[method].mockResolvedValueOnce(content('doc-1', {
      body: 'B', mode: 'markdown', meta: { version: '7' }, tab: { scroll: 120, presenting: true }, blocks: SEED,
      traits: { readOnly: true, reloadOnContentChange: true },
    }))
    await expect(ask(rig.documentService)).resolves.toEqual({
      body: 'B', traits: { holdsText: true, readOnly: true, reloadOnContentChange: true },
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

  /** @type {Array<[string, (changes: any[]) => any, (ds: DocumentService, answer: any) => Promise<unknown>]>} */
  const calls = [
    ['apply', (changes) => changes, (ds, answer) => ds.apply('doc-1', Promise.resolve(answer))],
    ['applyPasted', (changes) => ({ result: { outcome: 'block' }, changes }), (ds, answer) => ds.applyPasted('doc-1', Promise.resolve(answer))],
    ['a text replace', (changes) => ({ changes }), (ds) => ds.replaceText('doc-1', /** @type {any} */ ({ blockId: 'p1', quote: 'hello', grain: 'word' }), 'hi')],
  ]

  for (const [callName, answer, act] of calls) {
    it.each(kinds)(`${callName}: %s`, async (_, one, order, attrs) => {
      const rig = documentRig({ blocks: SEED })
      rig.services.editor.ReplaceText.mockResolvedValueOnce(answer([one]))
      await act(rig.documentService, answer([one])).then(() => {
        expect(rig.model.getOrder()).toEqual(order)
        for (const [id, want] of Object.entries(attrs)) expect(rig.model.getBlock(id)?.attrs ?? null).toEqual(want)
      })
    })
  }

  it('folds the changes in the order Go returned them', async () => {
    const rig = documentRig({ blocks: SEED })
    await rig.documentService.apply('doc-1', Promise.resolve([change.inserted('i1', 'code', {}, 0), change.order(['p1', 'c1', 'i1']), change.removed('c1')]))
    expect(rig.model.getOrder()).toEqual(['p1', 'i1'])
  })

  it('folds nothing for a container with no model, and still answers', async () => {
    const rig = documentRig()
    await expect(rig.documentService.apply('doc-9', Promise.resolve([change.inserted('i1', 'code', {}, 0)]))).resolves.toBeUndefined()
    expect(rig.feed.get('doc-9')).toBeNull()
  })

  it('answers a paste\'s result', async () => {
    const rig = documentRig()
    await expect(rig.documentService.applyPasted('doc-1', Promise.resolve({ result: { outcome: 'content', html: '<p>x</p>' }, changes: [] })))
      .resolves.toEqual({ outcome: 'content', html: '<p>x</p>' })
  })

  it.each([
    ['apply', (/** @type {DocumentService} */ ds) => ds.apply('doc-1', Promise.reject(goError('boom')))],
    ['applyPasted', (/** @type {DocumentService} */ ds) => ds.applyPasted('doc-1', Promise.reject(goError('boom')))],
  ])('%s rejects when its call fails', async (_, act) => {
    await expect(act(documentRig().documentService)).rejects.toThrow('boom')
  })
})

describe('DocumentService mode switch — back to blocks', () => {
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

  it('setContents reaches Go as one turn: a call made on the container meanwhile waits for both its verbs', async () => {
    const rig = documentRig({ blocks: SEED })
    const stored = deferred()
    rig.services.editor.UpdateMarkdown.mockReturnValueOnce(stored.promise)
    const switched = rig.documentService.setContents('doc-1', '# raw')
    await settle()
    const saved = rig.bound.editor.Flush('doc-1')
    stored.resolve()
    await Promise.all([switched, saved])
    expect(rig.services.editor.Flush.mock.invocationCallOrder[0]).toBeGreaterThan(rig.services.editor.EnterWysiwyg.mock.invocationCallOrder[0])
  })
})

describe('DocumentService.replaceText — the write the marks made possible', () => {
  const mark = { blockId: 'p1', locator: 'content', quote: 'teh', occurrence: 1, grain: 'word', start: 12, end: 15 }

  it('sends the mark whole as Go\'s TextEdit; an empty replacement is a deletion', async () => {
    const rig = documentRig()
    await rig.documentService.replaceText('doc-1', /** @type {any} */ (mark), '')
    expect(rig.services.editor.ReplaceText.mock.calls).toEqual([['doc-1', { ...mark, replacement: '' }]])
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
    ['the edit was made', () => Promise.resolve({ changes: [change.replaced('p1', 'p1', 'prose', { content: 'the' })] }), DocumentService.TextReplaceOutcome.OK],
    ['Go answers it refused as stale: the anchor no longer names the text', () => Promise.resolve({ refused: Refusal.RefusalStale, changes: null }), DocumentService.TextReplaceOutcome.STALE],
    ['any other failure', () => Promise.reject(goError('boom')), DocumentService.TextReplaceOutcome.ERROR],
  ])('resolves the outcome word: %s', async (_, answer, outcome) => {
    const rig = documentRig()
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    rig.services.editor.ReplaceText.mockImplementationOnce(answer)
    await expect(rig.documentService.replaceText('doc-1', /** @type {any} */ (mark), 'the')).resolves.toBe(outcome)
  })
})

describe('DocumentService.closeTabs — after every call made before on each container it closes', () => {
  it('closes the tabs once every call made before on any of their containers has settled', async () => {
    const rig = documentRig()
    const one = deferred()
    const two = deferred()
    rig.services.editor.Flush.mockReturnValueOnce(one.promise).mockReturnValueOnce(two.promise)
    rig.bound.editor.Flush('doc-1')
    rig.bound.editor.Flush('doc-2').catch(() => {})
    const closed = rig.documentService.closeTabs(['doc-1', 'doc-2'])
    await settle()
    one.resolve()
    await settle()
    expect(rig.services.workspace.CloseTabs).not.toHaveBeenCalled()
    two.reject(goError('boom'))
    await expect(closed).resolves.toEqual({ ...pageSession(['after-close']), revision: expect.any(Number) })
    expect(rig.services.workspace.CloseTabs).toHaveBeenCalledWith(['doc-1', 'doc-2'])
  })
})
