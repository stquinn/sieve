// @ts-check
// invalidation-service.test.js — what the app tells every view becomes a
// page-global DOM event, and a page that begins to listen declares every topic
// stale, every session part changed and the containers to be resynced, and
// tells the app it listens.
import { describe, it, expect, beforeEach, vi } from 'vitest'
import { InvalidationService } from '../src/static/shell/invalidation-service.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'
import { FakeEvents } from './helpers/service-rig.js'


/** Every topic the app names, in the order the resync fires them. */
const TOPICS = ['prompts', 'settings', 'library', 'folders', 'assets', 'ink']

/** Every part of the session, as a resync names them. */
const PARTS = ['tabs', 'panels', 'layout', 'view']

/** What a resync publishes: every topic stale, a session update of every part, then the containers' resync. */
const RESYNC = [...TOPICS.map((t) => 'sieve:invalidate-' + t), 'sieve:session-updated', InvalidationService.CONTAINERS_RESYNC]

describe('InvalidationService — what every view is told', () => {
  /** @type {FakeEvents} */ let events
  /** @type {{Listening: import('vitest').Mock}} */ let desktop
  /** @type {EventTarget} */ let target
  /** @type {Array<{name: string, detail: any}>} */ let seen

  beforeEach(() => {
    events = new FakeEvents()
    desktop = { Listening: vi.fn(() => Promise.resolve()) }
    target = new EventTarget()
    seen = []
    // One listener per published name, so the assertions read the real contract
    // (a name htmx could subscribe to) rather than a wildcard nothing offers.
    for (const topic of TOPICS) {
      target.addEventListener('sieve:invalidate-' + topic,
        () => seen.push({ name: 'sieve:invalidate-' + topic, detail: null }))
    }
    target.addEventListener(InvalidationService.CONTAINERS_RESYNC,
      () => seen.push({ name: InvalidationService.CONTAINERS_RESYNC, detail: null }))
    for (const name of ['sieve:jobs-changed', 'sieve:container-deleted', 'sieve:session-updated', 'sieve:container-updated', 'sieve:document-save-state']) {
      target.addEventListener(name, (e) => seen.push({ name, detail: /** @type {CustomEvent} */ (e).detail }))
    }
  })

  /** @returns {InvalidationService} one published onto the recording target */
  const service = () => new InvalidationService(events, /** @type {any} */ (desktop), { target })

  it('refuses a construction without the app\'s events or the bound desktop', () => {
    expect(() => new InvalidationService(/** @type {any} */ (null), /** @type {any} */ (desktop))).toThrow(ContractViolation)
    expect(() => new InvalidationService(/** @type {any} */ ({}), /** @type {any} */ (desktop))).toThrow(ContractViolation)
    expect(() => new InvalidationService(events, /** @type {any} */ ({}))).toThrow(ContractViolation)
  })

  it('re-dispatches each topic told as sieve:invalidate-{topic}', () => {
    service()
    events.emit('workspace:invalidate', { topic: 'folders' })
    events.emit('workspace:invalidate', { topic: 'prompts' })
    expect(seen.map((e) => e.name)).toEqual(['sieve:invalidate-folders', 'sieve:invalidate-prompts'])
  })

  it('re-dispatches the jobs with the snapshot as its detail', () => {
    service()
    const active = [{ id: 'j1', label: '/file' }]
    events.emit('jobs:changed', { active, queued: [] })
    expect(seen).toEqual([{ name: 'sieve:jobs-changed', detail: { active, queued: [] } }])
  })

  it('re-dispatches a deletion with the uuid and the kind as its detail', () => {
    service()
    events.emit('container:deleted', { uuid: 'doc-a', kind: 'note' })
    expect(seen).toEqual([{ name: 'sieve:container-deleted', detail: { uuid: 'doc-a', kind: 'note' } }])
  })

  it('re-dispatches a container update with what the app told as its detail', () => {
    service()
    const update = { uuid: 'nb-1', kind: 'digital-note', name: 'Kitchen', meta: { summary: 'Units.' }, change: 'meta', created: true }
    events.emit('container:updated', update)
    expect(seen).toEqual([{ name: 'sieve:container-updated', detail: update }])
  })

  it('re-dispatches whether the editor owes a container a save with what the app told as its detail', () => {
    service()
    events.emit('document:save-state', { uuid: 'doc-a', dirty: true })
    expect(seen).toEqual([{ name: 'sieve:document-save-state', detail: { uuid: 'doc-a', dirty: true } }])
  })

  it.each([
    ['a scroll', ['view']],
    ['tabs and panels', ['tabs', 'panels']],
    ['a write that changed nothing', []],
  ])('re-dispatches a session update with the parts as its detail: %s', (_, parts) => {
    service()
    events.emit('session:updated', { parts })
    expect(seen).toEqual([{ name: 'sieve:session-updated', detail: { parts } }])
  })

  it('declares EVERY topic stale, every session part changed and the containers to resync once the page listens, then tells the app', async () => {
    const s = service()
    expect(desktop.Listening).not.toHaveBeenCalled()
    await s.resync()
    expect(seen.map((e) => e.name)).toEqual(RESYNC)
    expect(seen.find((e) => e.name === 'sieve:session-updated')?.detail).toEqual({ parts: PARTS })
    expect(desktop.Listening).toHaveBeenCalledTimes(1)
  })

  it('a resync the app refuses to hear still resolves', async () => {
    desktop.Listening.mockImplementation(() => Promise.reject(new Error('no library')))
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    await expect(service().resync()).resolves.toBeUndefined()
    expect(warn).toHaveBeenCalled()
    warn.mockRestore()
  })

  it('publishes an unknown topic rather than swallowing it (a Go build ahead of this one)', () => {
    service()
    const heard = []
    target.addEventListener('sieve:invalidate-newthing', () => heard.push('newthing'))
    events.emit('workspace:invalidate', { topic: 'newthing' })
    expect(heard).toEqual(['newthing'])
  })

})
