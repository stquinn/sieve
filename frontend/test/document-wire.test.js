// @ts-check
// document-wire.test.js — DocumentService over the bound editor: what a load
// answers and resets, that what a call changed is folded into the container's
// model BEFORE the call answers, that a container's calls run one at a time in
// order with its tab's close last, and how each failure reaches the caller. The
// services are fakeServices spies; nothing reaches Go.

import { describe, it, expect, vi, afterEach } from 'vitest'
import { documentRig, change, content } from './helpers/service-rig.js'
import { DocumentService } from '../src/static/container/document-service.js'
import { ContainerModelFeed } from '../src/static/container/container-model-feed.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'
import { Refusal } from '../src/static/generated/bindings/sieve/sieve/domain/models.js'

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
    ['services without the editor', {}, new ContainerModelFeed()],
    ['no feed', { editor: {} }, null],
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
    ['apply', (changes) => changes, (ds, answer) => ds.apply('doc-1', () => Promise.resolve(answer))],
    ['applyPasted', (changes) => ({ result: { outcome: 'block' }, changes }), (ds, answer) => ds.applyPasted('doc-1', () => Promise.resolve(answer))],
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
    await rig.documentService.apply('doc-1', () => Promise.resolve([change.inserted('i1', 'code', {}, 0), change.order(['p1', 'c1', 'i1']), change.removed('c1')]))
    expect(rig.model.getOrder()).toEqual(['p1', 'i1'])
  })

  it('folds nothing for a container with no model, and still answers', async () => {
    const rig = documentRig()
    await expect(rig.documentService.apply('doc-9', () => Promise.resolve([change.inserted('i1', 'code', {}, 0)]))).resolves.toBeUndefined()
    expect(rig.feed.get('doc-9')).toBeNull()
  })

  it('answers a paste\'s result', async () => {
    const rig = documentRig()
    await expect(rig.documentService.applyPasted('doc-1', () => Promise.resolve({ result: { outcome: 'content', html: '<p>x</p>' }, changes: [] })))
      .resolves.toEqual({ outcome: 'content', html: '<p>x</p>' })
  })

  it.each([
    ['call', (/** @type {DocumentService} */ ds) => ds.call('doc-1', () => Promise.reject(goError('boom')))],
    ['apply', (/** @type {DocumentService} */ ds) => ds.apply('doc-1', () => Promise.reject(goError('boom')))],
    ['applyPasted', (/** @type {DocumentService} */ ds) => ds.applyPasted('doc-1', () => Promise.reject(goError('boom')))],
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

describe('DocumentService — one call at a time per container, its tab\'s close last', () => {
  it('runs a container\'s calls in the order they were made, each after the last settled', async () => {
    const rig = documentRig()
    const first = deferred()
    /** @type {string[]} */ const ran = []
    const one = rig.documentService.call('doc-1', () => { ran.push('one'); return first.promise })
    const two = rig.documentService.call('doc-1', () => { ran.push('two'); return Promise.resolve() })
    await settle()
    expect(ran).toEqual(['one'])
    first.resolve()
    await Promise.all([one, two])
    expect(ran).toEqual(['one', 'two'])
  })

  it('a call that failed holds up nothing behind it', async () => {
    const rig = documentRig()
    const one = rig.documentService.call('doc-1', () => Promise.reject(goError('boom')))
    const two = rig.documentService.call('doc-1', () => Promise.resolve('two'))
    await expect(one).rejects.toThrow('boom')
    await expect(two).resolves.toBe('two')
  })

  it('a call on another container does not wait', async () => {
    const rig = documentRig()
    rig.documentService.call('doc-1', () => new Promise(() => {}))
    await expect(rig.documentService.call('doc-2', () => Promise.resolve('two'))).resolves.toBe('two')
  })

  it('closes the tabs once every call made before on any of their containers has settled', async () => {
    const rig = documentRig()
    const one = deferred()
    const two = deferred()
    rig.documentService.call('doc-1', () => one.promise)
    rig.documentService.call('doc-2', () => two.promise).catch(() => {})
    const closed = rig.documentService.closeTabs(['doc-1', 'doc-2'])
    await settle()
    one.resolve()
    await settle()
    expect(rig.services.editor.CloseTabs).not.toHaveBeenCalled()
    two.reject(goError('boom'))
    await expect(closed).resolves.toEqual({ id: 'after-close', mode: 'wysiwyg' })
    expect(rig.services.editor.CloseTabs).toHaveBeenCalledWith(['doc-1', 'doc-2'])
  })
})
