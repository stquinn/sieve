// @ts-check
// chat-provider-adapter.test.js — a chat's provider: its exchanges read as the
// follower model holds them, and a question asked, an unanswered exchange
// retried, a running one stopped and the chat named now or by hand as calls on the bound editor and workspace. The read minimum and the feed are
// the base adapter's (provider-adapter.test.js).

import { describe, it, expect, afterEach, vi } from 'vitest'
import { providerRig, fakeServices, change } from './helpers/service-rig.js'
import { ContainerModel } from '../src/static/container/container-model.js'
import { ChatProviderAdapter } from '../src/static/container/chat-provider-adapter.js'
import { ProviderAdapter } from '../src/static/container/provider-adapter.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'

const CHAT = '0198c1a0-0000-7000-8000-0000000000c1'
const X1 = '0198c1a0-0000-7000-8000-0000000000e1'
const X2 = '0198c1a0-0000-7000-8000-0000000000e2'
const CODE = '0198c1a0-0000-7000-8000-0000000000f1'

const prose = (/** @type {string} */ content) => ({ kind: 'prose', attrs: { content } })

/** A chat holding two exchanges, the first answered, the second failed. */
function rig() {
  const r = providerRig({
    uuid: CHAT, kind: 'chat', Adapter: ChatProviderAdapter, blocks: [
      { id: X1, kind: 'ai-block', attrs: { status: 'COMPLETE', question: [prose('why?')], answer: [prose('because')] } },
      { id: X2, kind: 'ai-block', attrs: { status: 'ERROR', question: [prose('and then?')], answer: [] } },
    ],
  })
  return Object.assign(r, { chat: /** @type {ChatProviderAdapter} */ (r.provider), editor: r.services.editor })
}

const settle = async () => { for (let i = 0; i < 10; i++) await Promise.resolve() }

describe('ChatProviderAdapter', () => {
  afterEach(() => vi.restoreAllMocks())

  it('demands a DocumentService and the bound editor, and is read as any provider is, its kind the chat\'s', () => {
    const { documentService } = rig()
    expect(() => new ChatProviderAdapter(new ContainerModel(CHAT, 'chat'), /** @type {any} */ ({}), fakeServices())).toThrow(ContractViolation)
    expect(() => new ChatProviderAdapter(new ContainerModel(CHAT, 'chat'), documentService, /** @type {any} */ ({ editor: {} }))).toThrow(ContractViolation)
    const { chat } = rig()
    expect(chat).toBeInstanceOf(ProviderAdapter)
    expect(chat.getKind()).toBe('chat')
    expect(chat.getOrder()).toEqual([X1, X2])
  })

  it('getExchanges is the exchanges in the chat\'s order, frozen copies', () => {
    const { chat } = rig()
    const exchanges = chat.getExchanges()
    expect(exchanges.map((x) => x.id)).toEqual([X1, X2])
    expect(exchanges[0].attrs.answer).toEqual([prose('because')])
    expect(Object.isFrozen(exchanges)).toBe(true)
    expect(Object.isFrozen(exchanges[0].attrs.answer[0])).toBe(true)
  })

  it('a new exchange, folded from what asking returned, and each block of its answer arrive as a note\'s blocks do', async () => {
    const { chat, model, editor } = rig()
    /** @type {any[]} */ const changes = []
    chat.subscribe({ onChanged: (c) => changes.push(c) })
    changes.length = 0
    const X3 = '0198c1a0-0000-7000-8000-0000000000e3'
    editor.AppendExchange.mockResolvedValueOnce([change.inserted(X3, 'ai-block', { status: 'PENDING', question: [prose('more')] }, -1)])
    chat.requestAsk([prose('more')])
    await settle()
    model.applyBlockChanged({ uuid: CHAT, block: { id: X3, kind: 'ai-block', attrs: { status: 'PENDING', question: [prose('more')], answer: [prose('one')] } } })
    expect(changes.map((c) => [c.blockIds, c.orderChanged])).toEqual([[[X3], true], [[X3], false]])
    const last = chat.getExchanges().at(-1)
    expect(last?.id).toBe(X3)
    expect(last?.attrs.question).toEqual([prose('more')])
    expect(last?.attrs.answer).toEqual([prose('one')])
  })

  it('requestAsk appends the question as an exchange, each block as asked, and writes nothing of its own', async () => {
    const { chat, model, editor } = rig()
    const before = model.getOrder()
    chat.requestAsk([prose('first'), { kind: 'code', attrs: { id: CODE, source: 'x := 1', language: 'go' } }])
    expect(model.getOrder()).toEqual(before)
    await settle()
    expect(editor.AppendExchange.mock.calls).toEqual([[CHAT, [
      { kind: 'prose', attrs: { content: 'first' } },
      { kind: 'code', attrs: { id: CODE, source: 'x := 1', language: 'go' } },
    ]]])
  })

  it.each([
    ['an empty question', []],
    ['no list at all', /** @type {any} */ (null)],
  ])('requestAsk drops %s with a warning, asking nothing', async (_name, question) => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const { chat, editor } = rig()
    chat.requestAsk(question)
    await settle()
    expect(editor.AppendExchange).not.toHaveBeenCalled()
    expect(warn).toHaveBeenCalled()
  })

  it.each([
    ['nameNow', (/** @type {ChatProviderAdapter} */ chat) => chat.nameNow(), 'workspace', 'NameNow', [CHAT]],
    ['rename', (/** @type {ChatProviderAdapter} */ chat) => chat.rename('  Mine  '), 'workspace', 'Rename', [CHAT, '  Mine  ']],
    ['rename to blank', (/** @type {ChatProviderAdapter} */ chat) => chat.rename(''), 'workspace', 'Rename', [CHAT, '']],
  ])('%s calls the bound workspace and resolves once it is taken', async (_name, call, service, method, args) => {
    const { chat, model, services } = rig()
    const before = model.getOrder()
    await expect(call(chat)).resolves.toBeUndefined()
    expect(/** @type {any} */ (services)[service][method].mock.calls).toEqual([args])
    expect(model.getOrder()).toEqual(before)
  })

  it.each([
    ['nameNow', (/** @type {ChatProviderAdapter} */ chat) => chat.nameNow(), 'workspace', 'NameNow'],
    ['rename', (/** @type {ChatProviderAdapter} */ chat) => chat.rename('Mine'), 'workspace', 'Rename'],
  ])('%s rejects with the host\'s words when the workspace refuses', async (_name, call, service, method) => {
    const { chat, services } = rig()
    const refusing = /** @type {any} */ (services)[service][method]
    refusing.mockImplementation(() => Promise.reject(new Error('This chat has no answer to name it from yet.')))
    await expect(call(chat)).rejects.toThrow('This chat has no answer to name it from yet.')
  })

  it('requestRetry runs the exchange\'s job again, and drops an id the chat does not hold', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const { chat, editor } = rig()
    chat.requestRetry(X2)
    chat.requestRetry('0198c1a0-0000-7000-8000-0000000000ff')
    await settle()
    expect(editor.RetryBlockJob.mock.calls).toEqual([[CHAT, X2]])
    expect(warn).toHaveBeenCalledTimes(1)
  })

  it('requestStop stops the exchange\'s job, drops an id the chat does not hold, and says a refusal only to the log', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const { chat, editor } = rig()
    chat.requestStop(X2)
    chat.requestStop('0198c1a0-0000-7000-8000-0000000000ff')
    await settle()
    expect(editor.StopBlockJob.mock.calls).toEqual([[CHAT, X2]])
    expect(warn).toHaveBeenCalledTimes(1)
    editor.StopBlockJob.mockImplementation(() => Promise.reject(new Error('no job is running')))
    expect(chat.requestStop(X2)).toBeUndefined()
    await settle()
    expect(warn).toHaveBeenCalledTimes(2)
  })

  it('requestRetryHeld runs the held block\'s job again, and drops it when the chat does not hold the exchange', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const { chat, editor } = rig()
    chat.requestRetryHeld(X1, CODE)
    chat.requestRetryHeld('0198c1a0-0000-7000-8000-0000000000ff', CODE)
    chat.requestRetryHeld(X1, '')
    await settle()
    expect(editor.RetryBlockJob.mock.calls).toEqual([[CHAT, CODE]])
    expect(warn).toHaveBeenCalledTimes(2)
  })
})
