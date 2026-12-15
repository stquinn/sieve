// @ts-check
// container-model-feed.test.js — the host's registry of live models: one per
// container, from its open to its close. What reaches a model is DocumentService's
// fold (document-wire.test.js) and the workspace's event routing (shell.test.js).

import { describe, it, expect } from 'vitest'
import { ContainerModelFeed } from '../src/static/container/container-model-feed.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'

describe('ContainerModelFeed', () => {
  it('answers one model per container, of the kind it was opened as, and the same one twice', () => {
    const feed = new ContainerModelFeed()
    const model = feed.open('doc-1', 'chat')
    expect(feed.open('doc-1')).toBe(model)
    expect(feed.get('doc-1')).toBe(model)
    expect(model.getKind()).toBe('chat')
    expect(feed.open('doc-2')).not.toBe(model)
  })

  it('refuses to open no container', () => {
    expect(() => new ContainerModelFeed().open('')).toThrow(ContractViolation)
  })

  it.each([
    ['a container never opened', (/** @type {ContainerModelFeed} */ _feed) => {}, 'doc-9'],
    ['a container closed', (/** @type {ContainerModelFeed} */ feed) => { feed.close('doc-1') }, 'doc-1'],
    ['a container closed twice', (/** @type {ContainerModelFeed} */ feed) => { feed.close('doc-1'); feed.close('doc-1') }, 'doc-1'],
    ['no container', (/** @type {ContainerModelFeed} */ _feed) => {}, ''],
  ])('answers no model for %s', (_, act, uuid) => {
    const feed = new ContainerModelFeed()
    feed.open('doc-1')
    act(feed)
    expect(feed.get(uuid)).toBeNull()
  })

  it('opens a fresh model for a container closed and opened again', () => {
    const feed = new ContainerModelFeed()
    const first = feed.open('doc-1')
    feed.close('doc-1')
    expect(feed.open('doc-1')).not.toBe(first)
  })
})
