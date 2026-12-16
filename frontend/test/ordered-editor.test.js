// @ts-check
// ordered-editor.test.js — OrderedEditor: the bound editor as the page calls
// it. A verb Go declares ordered (its Ordered answer) is queued per container on
// its first argument, one call at a time in the order made; any other verb goes
// at once; a call made before Go has answered waits for the answer; each answer
// is applied to the model of the container the call named, as its Go type says.
// The bound editor is a fakeServices spy; nothing reaches Go.

import { describe, it, expect } from 'vitest'
import { OrderedEditor } from '../src/static/shell/ordered-editor.js'
import { ContainerModelFeed } from '../src/static/container/container-model-feed.js'
import { fakeServices, deferred, goError, settle, change, content } from './helpers/service-rig.js'

/** An OrderedEditor over a fake bound editor and a feed holding the model of
 *  'doc-1' (p1, p2), Go's answer to Ordered already heard. */
async function rig() {
  const bound = fakeServices().editor
  const feed = new ContainerModelFeed()
  const model = feed.open('doc-1', 'note')
  model.applyLoad({ uuid: 'doc-1', blocks: [{ id: 'p1', kind: 'prose', attrs: {} }, { id: 'p2', kind: 'prose', attrs: {} }] })
  const ordered = new OrderedEditor(bound, feed)
  await settle()
  return { bound, ordered, editor: ordered.editor, model }
}

describe('OrderedEditor — an ordered verb, one call at a time per container', () => {
  it('runs a container\'s calls in the order they were made, each after the last settled', async () => {
    const { bound, editor } = await rig()
    const first = deferred()
    bound.ApplyOp.mockReturnValueOnce(first.promise)
    const one = editor.ApplyOp('doc-1', /** @type {any} */ ({}))
    const two = editor.Flush('doc-1')
    await settle()
    expect([bound.ApplyOp.mock.calls.length, bound.Flush.mock.calls.length]).toEqual([1, 0])
    first.resolve()
    await Promise.all([one, two])
    expect(bound.Flush.mock.invocationCallOrder[0]).toBeGreaterThan(bound.ApplyOp.mock.invocationCallOrder[0])
  })

  it('a call that failed holds up nothing behind it', async () => {
    const { bound, editor } = await rig()
    bound.Flush.mockRejectedValueOnce(goError('boom'))
    bound.ExportAs.mockResolvedValueOnce('two')
    const one = editor.Flush('doc-1')
    const two = editor.ExportAs('doc-1', /** @type {any} */ ('markdown'))
    await expect(one).rejects.toThrow('boom')
    await expect(two).resolves.toBe('two')
  })

  it('a call on another container does not wait', async () => {
    const { bound, editor } = await rig()
    bound.Flush.mockReturnValueOnce(new Promise(() => {}))
    bound.ExportAs.mockResolvedValueOnce('two')
    editor.Flush('doc-1')
    await expect(editor.ExportAs('doc-2', /** @type {any} */ ('markdown'))).resolves.toBe('two')
  })

  it('across queues one call behind every call made before on each container it names, and hands it the bound editor unqueued', async () => {
    const { bound, ordered, editor } = await rig()
    const one = deferred()
    bound.Flush.mockReturnValueOnce(one.promise)
    editor.Flush('doc-1')
    /** @type {any} */ let handed = null
    const joint = ordered.across(['doc-1', 'doc-2'], (e) => { handed = e; return Promise.resolve('both') })
    const after = editor.ExportAs('doc-2', /** @type {any} */ ('markdown'))
    await settle()
    expect([handed, bound.ExportAs.mock.calls.length]).toEqual([null, 0])
    one.resolve()
    await expect(joint).resolves.toBe('both')
    await after
    const inner = deferred()
    bound.UpdateMarkdown.mockReturnValueOnce(inner.promise)
    handed.UpdateMarkdown('doc-1', '# x')
    handed.Flush('doc-1')
    expect([bound.UpdateMarkdown.mock.calls.length, bound.Flush.mock.calls.length]).toEqual([1, 2])
  })
})

describe('OrderedEditor — an immediate verb goes at once', () => {
  it('a Stop sent while an ordered call on its container is unsettled goes at once', async () => {
    const { bound, editor } = await rig()
    bound.Flush.mockReturnValueOnce(new Promise(() => {}))
    editor.Flush('doc-1')
    editor.StopBlockJob('doc-1', 'ai-1')
    expect(bound.StopBlockJob.mock.calls).toEqual([['doc-1', 'ai-1']])
  })

  it.each([
    ['RetryBlockJob', ['doc-1', 'ai-1']],
    ['DetectExtractions', ['doc-1', 'prose', []]],
    ['DraftPaste', ['doc-1', [], false]],
  ])('%s goes at once, past an unsettled ordered call', async (verb, args) => {
    const { bound, editor } = await rig()
    bound.Flush.mockReturnValueOnce(new Promise(() => {}))
    editor.Flush('doc-1')
    const call = /** @type {Record<string, Function>} */ (/** @type {unknown} */ (editor))[verb]
    call(...args)
    expect(bound[verb].mock.calls).toEqual([args])
  })
})

describe('OrderedEditor — what Go declares', () => {
  it('asks Go once which verbs are ordered, and a call made before the answer waits for it, then goes as it says', async () => {
    const bound = fakeServices().editor
    const answer = deferred()
    bound.Ordered.mockReturnValueOnce(answer.promise)
    const flush = deferred()
    bound.Flush.mockReturnValueOnce(flush.promise)
    const editor = new OrderedEditor(bound).editor
    editor.Flush('doc-1')
    editor.UpdateMarkdown('doc-1', '# x')
    await settle()
    expect([bound.Flush.mock.calls.length, bound.UpdateMarkdown.mock.calls.length]).toEqual([0, 0])
    answer.resolve(['Flush', 'UpdateMarkdown'])
    await settle()
    expect([bound.Flush.mock.calls.length, bound.UpdateMarkdown.mock.calls.length]).toEqual([1, 0])
    flush.resolve()
    await settle()
    expect([bound.Ordered.mock.calls.length, bound.UpdateMarkdown.mock.calls.length]).toEqual([1, 1])
  })

  it('a verb Go does not name goes at once', async () => {
    const bound = fakeServices().editor
    bound.Ordered.mockResolvedValueOnce(['UpdateMarkdown'])
    const editor = new OrderedEditor(bound).editor
    await settle()
    bound.Flush.mockReturnValueOnce(new Promise(() => {}))
    editor.Flush('doc-1')
    editor.Flush('doc-1')
    expect(bound.Flush.mock.calls.length).toBe(2)
  })

  it('fails every call when Go does not answer which verbs are ordered: none goes unqueued', async () => {
    const bound = fakeServices().editor
    bound.Ordered.mockRejectedValueOnce(goError('boom'))
    const editor = new OrderedEditor(bound).editor
    await expect(editor.Flush('doc-1')).rejects.toThrow('boom')
    await expect(editor.StopBlockJob('doc-1', 'b')).rejects.toThrow('boom')
    expect([bound.Flush.mock.calls.length, bound.StopBlockJob.mock.calls.length]).toEqual([0, 0])
  })

  it('answers the same function for a verb every time it is asked', async () => {
    const { editor } = await rig()
    expect(editor.Flush).toBe(editor.Flush)
  })
})

describe('OrderedEditor — an answer keeps the model of the container it named', () => {
  it.each([
    ['an answer carrying changes (Changed)', 'ApplyOp', ['doc-1', {}], { changes: [change.removed('p1'), change.inserted('p3', 'prose', {}, 1)] }, ['p2', 'p3']],
    ['a paste carrying changes (Pasted)', 'Paste', ['doc-1', {}, []], { result: { outcome: 'block' }, changes: [change.inserted('p3', 'prose', {}, 0)] }, ['p3', 'p1', 'p2']],
    ['a text-replace carrying changes (TextReplaced)', 'ReplaceText', ['doc-1', { blockId: 'p2' }], { refused: '', changes: [change.order(['p2', 'p1'])] }, ['p2', 'p1']],
    ['an answer carrying blocks (Content), the model reloaded whole', 'EnterWysiwyg', ['doc-1'], content('doc-1', { blocks: [{ id: 'q1', kind: 'prose', attrs: {} }] }), ['q1']],
    ['any other answer, nothing applied', 'StopBlockJob', ['doc-1', 'p1'], 'STOPPED', ['p1', 'p2']],
  ])('%s', async (_what, verb, args, answer, order) => {
    const { bound, editor, model } = await rig()
    bound[verb].mockResolvedValueOnce(answer)
    const call = /** @type {Record<string, Function>} */ (/** @type {unknown} */ (editor))[verb]
    await expect(call(...args)).resolves.toBe(answer)
    expect(model.getOrder()).toEqual(order)
  })

  it('applies the answer before the caller\'s continuation runs', async () => {
    const { bound, editor, model } = await rig()
    bound.ApplyOp.mockResolvedValueOnce({ changes: [change.removed('p1')] })
    const seen = await editor.ApplyOp('doc-1', /** @type {any} */ ({})).then(() => model.getOrder())
    expect(seen).toEqual(['p2'])
  })

  it('applies an ordered call\'s answer before the next call on its container is sent', async () => {
    const { bound, editor, model } = await rig()
    const first = deferred()
    bound.ApplyOp.mockReturnValueOnce(first.promise)
    /** @type {ReadonlyArray<string>|null} */ let atSecond = null
    bound.Flush.mockImplementationOnce(() => { atSecond = model.getOrder(); return Promise.resolve() })
    editor.ApplyOp('doc-1', /** @type {any} */ ({}))
    const second = editor.Flush('doc-1')
    first.resolve({ changes: [change.removed('p1')] })
    await second
    expect(atSecond).toEqual(['p2'])
  })

  it('a failed call applies nothing and rejects', async () => {
    const { bound, editor, model } = await rig()
    bound.ApplyOp.mockRejectedValueOnce(goError('refused'))
    await expect(editor.ApplyOp('doc-1', /** @type {any} */ ({}))).rejects.toThrow('refused')
    expect(model.getOrder()).toEqual(['p1', 'p2'])
  })

  it('a call naming a container with no open model applies nothing', async () => {
    const { bound, editor, model } = await rig()
    const answer = { changes: [change.removed('p1')] }
    bound.ApplyOp.mockResolvedValueOnce(answer)
    await expect(editor.ApplyOp('doc-2', /** @type {any} */ ({}))).resolves.toBe(answer)
    expect(model.getOrder()).toEqual(['p1', 'p2'])
  })

  it('a verb across hands is applied as it answers', async () => {
    const { bound, ordered, model } = await rig()
    bound.EnterWysiwyg.mockResolvedValueOnce(content('doc-1', { blocks: [{ id: 'q1', kind: 'prose', attrs: {} }] }))
    await ordered.across(['doc-1'], (e) => e.EnterWysiwyg('doc-1'))
    expect(model.getOrder()).toEqual(['q1'])
  })
})
