// @ts-check
// ordered-editor.test.js — OrderedEditor: the bound editor as the page calls
// it. A verb Go declares ordered (its Ordered answer) is queued per container on
// its first argument, one call at a time in the order made; any other verb goes
// at once; a call made before Go has answered waits for the answer. The bound
// editor is a fakeServices spy; nothing reaches Go.

import { describe, it, expect } from 'vitest'
import { OrderedEditor } from '../src/static/shell/ordered-editor.js'
import { fakeServices, deferred, goError, settle } from './helpers/service-rig.js'

/** An OrderedEditor over a fake bound editor, Go's answer to Ordered already heard. */
async function rig() {
  const bound = fakeServices().editor
  const ordered = new OrderedEditor(bound)
  await settle()
  return { bound, ordered, editor: ordered.editor }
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
    expect(handed).toBe(bound)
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
