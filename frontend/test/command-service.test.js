// @ts-check
import { describe, it, expect, beforeEach } from 'vitest'
import { CommandService } from '../src/static/shell/command-service.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'
import { fakeServices, settle } from './helpers/service-rig.js'

describe('CommandService', () => {
  /** @type {ReturnType<typeof fakeServices>} */
  let services
  /** @type {CommandService} */
  let service

  const commands = [
    { name: 'btw', description: 'Ask by the way', family: 'ai', resultKind: 'ai-block' },
    { name: 'uuid', description: 'Generate a UUID', family: 'util', resultKind: 'command-result' }
  ]

  /** @param {any[]} cmds */
  const build = (cmds) => {
    services = fakeServices()
    service = new CommandService(/** @type {any} */ (services), { commands: cmds })
  }

  /** The invocation the nth RunCommand call carried. */
  const ran = (n = 0) => ({ inv: services.workspace.RunCommand.mock.calls[n][0] })

  /** Holds the next RunCommand call's answer until `answer` is called with it. */
  const answerLater = () => {
    /** @type {(r: any) => void} */
    let answer = () => {}
    services.workspace.RunCommand.mockImplementationOnce(() => new Promise((r) => { answer = r }))
    return (/** @type {any} */ first) => answer(first)
  }

  beforeEach(() => build(commands))

  it('needs the bound workspace and its events', () => {
    expect(() => new CommandService(/** @type {any} */ ({}))).toThrow(ContractViolation)
  })

  it('lists registered commands', () => {
    expect(service.list()).toEqual(commands)
  })

  it('resolves slash commands correctly', () => {
    expect(service.resolve('/btw what is this')).toEqual({ cmd: commands[0], args: 'what is this' })
    expect(service.resolve('/BTW what is this')).toEqual({ cmd: commands[0], args: 'what is this' })
    expect(service.resolve('/unknown foo')).toBeNull()
    expect(service.resolve('not a command')).toBeNull()
  })

  it('runs the command under the id Go names: the call answers PENDING and the event COMPLETE, and nothing after', async () => {
    const results = []
    service.dispatch('btw', 'hello', { docId: 'doc-1' }, (res) => { results.push(res) })

    const id = 'run-btw'
    const { inv } = ran()
    expect(inv).toEqual({ family: 'ai', cmd: 'btw', text: 'hello', context: { docId: 'doc-1' }, attachments: [], body: [] })

    await settle()
    expect(results.map((r) => r.status)).toEqual(['PENDING'])

    const done = { id, cmd: 'btw', status: 'COMPLETE', block: { kind: 'ai-block', attrs: { status: 'COMPLETE' } } }
    services.events.emit('editor:command-result', done)
    services.events.emit('editor:command-result', { ...done, block: { kind: 'ai-block', attrs: { stale: true } } })
    expect(results.map((r) => r.status)).toEqual(['PENDING', 'COMPLETE'])
    expect(results[1]).toEqual(done)
  })

  it.each([
    ['a later step makes the call\'s answer stale', 'PENDING', 1],
    ['a terminal step ends the run', 'COMPLETE', 0],
  ])('a step told before the call answers is kept for the run Go names: %s', async (_name, status, later) => {
    const answer = answerLater()
    const results = []
    service.dispatch('btw', 'hello', {}, (res) => { results.push(res) })

    services.events.emit('editor:command-result', { id: 'run-early', cmd: 'btw', status, block: { kind: 'ai-block', attrs: { partial: true } } })
    answer({ id: 'run-early', cmd: 'btw', status: 'PENDING', block: { kind: 'ai-block', attrs: {} } })
    await settle()
    expect(results).toHaveLength(1)
    expect(results[0].status).toBe(status)
    expect(results[0].block.attrs.partial).toBe(true)

    services.events.emit('editor:command-result', { id: 'run-early', cmd: 'btw', status: 'COMPLETE' })
    expect(results).toHaveLength(1 + later)
  })

  it('a command refused at once is an ERROR result saying why', async () => {
    services.workspace.RunCommand.mockImplementationOnce(() => Promise.reject(new Error('unknown command "nope"')))
    const results = []
    service.dispatch('nope', '', {}, (res) => { results.push(res) })
    await settle()
    expect(results).toEqual([{ id: '', cmd: 'nope', status: 'ERROR', error: 'unknown command "nope"' }])
  })

  it('tells no run of a step of a command it never ran', async () => {
    const results = []
    service.dispatch('btw', 'hello', {}, (res) => { results.push(res) })
    await settle()
    services.events.emit('editor:command-result', { id: 'run-never-mine', cmd: 'btw', status: 'COMPLETE' })
    expect(results.map((r) => [r.id, r.status])).toEqual([['run-btw', 'PENDING']])
  })

  it.each([
    ['once Go has named the run', true],
    ['before Go has named it, sent once it is named', false],
  ])('cancelling %s asks Go to cancel it by its id and hears nothing more of the command', async (_name, answered) => {
    const answer = answerLater()
    const results = []
    const handle = service.dispatch('btw', 'cancel me', {}, (res) => { results.push(res) })
    const first = { id: 'run-c', cmd: 'btw', status: 'PENDING' }
    if (answered) {
      answer(first)
      await settle()
      results.length = 0
    }
    handle.cancel()
    if (!answered) {
      expect(services.workspace.CancelCommand).not.toHaveBeenCalled()
      answer(first)
      await settle()
    }
    expect(services.workspace.CancelCommand.mock.calls).toEqual([['run-c']])

    services.events.emit('editor:command-result', { id: 'run-c', cmd: 'btw', status: 'COMPLETE' })
    await settle()
    expect(results).toEqual([])
  })

  it.each([
    ['util', 'uuid', commands],
    ['ai', 'btw', commands],
    ['', 'legacy', [{ name: 'legacy', description: 'no family' }]],
  ])('sends the family %j its descriptor declares for /%s', (family, cmd, cmds) => {
    build(cmds)
    service.dispatch(cmd, '', {})
    expect(ran().inv.family).toBe(family)
  })

  it('attachments and the body travel beside the context, as the blocks they were written as', () => {
    const body = [
      { kind: 'prose', attrs: { id: 'b1', content: '1. first\n2. second' } },
      { kind: 'code', attrs: { id: 'b2', source: 'panic()', language: 'go' } },
    ]
    service.dispatch('btw', 'about this', { docId: 'doc-1' }, undefined, [{ uri: 'container:9f2b', title: 'Auth Design' }], body)

    const { inv } = ran()
    expect(inv.attachments).toEqual([{ uri: 'container:9f2b', title: 'Auth Design' }])
    expect(inv.body).toEqual(body)
    expect(inv.text).toBe('about this')
    expect(inv.context).toEqual({ docId: 'doc-1' })
  })

  describe('dispatchFiling — the ai family\'s three verbs', () => {
    const filing = [
      { name: 'file', description: 'File it', family: 'ai' },
      { name: 'metadata', description: 'Re-evaluate', family: 'ai' },
      { name: 'keep-and-file', description: 'Keep, then file', family: 'ai' },
    ]

    it.each(['file', 'metadata', 'keep-and-file'])('runs /%s in the ai family with the document in context.docUuid', (verb) => {
      build(filing)
      service.dispatchFiling(/** @type {any} */ (verb), 'doc-42')

      const { inv } = ran()
      expect(inv.cmd).toBe(verb)
      expect(inv.family).toBe('ai')
      // Go's FilingCommand.Build reads exactly this key; an omission is a refusal
      // the caller never sees, since filing produces no result block either way.
      expect(inv.context).toEqual({ docUuid: 'doc-42' })
      expect(inv.text).toBe('')
    })

    it('refuses an unknown verb and a document-less invocation, loudly and before Go', () => {
      build(filing)
      expect(() => service.dispatchFiling(/** @type {any} */ ('smartFile'), 'doc-42')).toThrow(ContractViolation)
      expect(() => service.dispatchFiling('file', '')).toThrow(ContractViolation)
      expect(services.workspace.RunCommand).not.toHaveBeenCalled()
    })
  })
})
