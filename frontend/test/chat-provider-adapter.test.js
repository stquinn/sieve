// @ts-check
// chat-provider-adapter.test.js — a chat's provider: its exchanges read as the
// follower model holds them, an exchange asked on the host's editor arriving as
// any block does, and the chat named now or by hand as calls on the bound
// workspace. The read minimum and the feed are
// the base adapter's (provider-adapter.test.js).

import { describe, it, expect, afterEach, vi } from 'vitest'
import { providerRig, change } from './helpers/service-rig.js'
import { ContainerModel } from '../src/static/container/container-model.js'
import { ChatProviderAdapter } from '../src/static/container/chat-provider-adapter.js'
import { ProviderAdapter } from '../src/static/container/provider-adapter.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'

const CHAT = '0198c1a0-0000-7000-8000-0000000000c1'
const X1 = '0198c1a0-0000-7000-8000-0000000000e1'
const X2 = '0198c1a0-0000-7000-8000-0000000000e2'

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

describe('ChatProviderAdapter', () => {
  afterEach(() => vi.restoreAllMocks())

  it('demands the bound workspace, and is read as any provider is, its kind the chat\'s', () => {
    const { documentService } = rig()
    expect(() => new ChatProviderAdapter(new ContainerModel(CHAT, 'chat'), documentService, /** @type {any} */ ({ workspace: {} }))).toThrow(ContractViolation)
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

  it('a new exchange, applied from what asking returned, and each block of its answer arrive as a note\'s blocks do', async () => {
    const { chat, model, editor, bound } = rig()
    /** @type {any[]} */ const changes = []
    chat.subscribe({ onChanged: (c) => changes.push(c) })
    changes.length = 0
    const X3 = '0198c1a0-0000-7000-8000-0000000000e3'
    editor.AppendExchange.mockResolvedValueOnce({ changes: [change.inserted(X3, 'ai-block', { status: 'PENDING', question: [prose('more')] }, -1)] })
    await bound.editor.AppendExchange(CHAT, [prose('more')])
    model.applyBlockChanged({ uuid: CHAT, block: { id: X3, kind: 'ai-block', attrs: { status: 'PENDING', question: [prose('more')], answer: [prose('one')] } } })
    expect(changes.map((c) => [c.blockIds, c.orderChanged])).toEqual([[[X3], true], [[X3], false]])
    const last = chat.getExchanges().at(-1)
    expect(last?.id).toBe(X3)
    expect(last?.attrs.question).toEqual([prose('more')])
    expect(last?.attrs.answer).toEqual([prose('one')])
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
})
