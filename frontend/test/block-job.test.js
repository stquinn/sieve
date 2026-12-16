// @ts-check
// block-job.test.js — BlockJob: one block's job run again or stopped on the
// host's bound editor, named by its container and its own id, and a refusal
// said only to the log.

import { describe, it, expect, vi, afterEach } from 'vitest'
import { BlockJob } from '../src/static/renderers/block-job.js'
import { FakeLensHost } from './helpers/fake-lens-host.js'

const DOC = '0198c1a0-0000-7000-8000-0000000000d0'
const BLOCK = '0198c1a0-0000-7000-8000-0000000000b1'

/** Lets a refusal's rejection be handled. */
const settle = async () => { for (let i = 0; i < 5; i++) await Promise.resolve() }

describe('BlockJob', () => {
  afterEach(() => vi.restoreAllMocks())

  it.each([
    ['a host with no editor', null, DOC, BLOCK],
    ['no container', 'editor', '', BLOCK],
    ['no block', 'editor', DOC, ''],
  ])('there is none with %s', (_name, editor, container, block) => {
    const host = new FakeLensHost()
    expect(BlockJob.of(editor ? host.editor : null, container, block)).toBeNull()
  })

  it.each([
    ['retry', 'RetryBlockJob'],
    ['stop', 'StopBlockJob'],
  ])('%s calls %s on the editor, naming the container and the block', async (verb, method) => {
    const host = new FakeLensHost()
    const job = /** @type {any} */ (BlockJob.of(host.editor, DOC, BLOCK))
    job[verb]()
    await settle()
    expect(/** @type {any} */ (host.editor)[method].mock.calls).toEqual([[DOC, BLOCK]])
  })

  it.each([['retry', 'RetryBlockJob'], ['stop', 'StopBlockJob']])('a refused %s is said to the log and never thrown', async (verb, method) => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const host = new FakeLensHost()
    ;/** @type {any} */ (host.editor)[method].mockImplementation(() => Promise.reject(new Error('no job is running')))
    const job = /** @type {any} */ (BlockJob.of(host.editor, DOC, BLOCK))
    expect(job[verb]()).toBeUndefined()
    await settle()
    expect(warn).toHaveBeenCalledTimes(1)
  })
})
