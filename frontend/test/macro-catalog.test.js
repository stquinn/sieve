// @ts-check
// macro-catalog.test.js — the workspace's half of the `{` picker (#91 phase 2).
//
// The catalog is composed against the REAL renderer manifest, not a fixture: the
// kinds asserted here are the kinds the picker offers. What is pinned is the
// composition (every insertable kind, then Now), the freshness of each read, and
// what accepting Now writes.
import { describe, it, expect } from 'vitest'
import { MacroCatalog } from '../src/static/shell/macro-catalog.js'
import { BlockMacro, TextMacro } from '../src/static/shell/trigger-providers.js'
import { NowStamp } from '../src/static/shell/now-stamp.js'
import { TriggerHost } from '../src/static/shell/trigger-host.js'

/**
 * A document host that records both halves it could be asked for: the block it
 * was told to make, and the text range it was told to clear.
 */
class RecordingDocumentHost extends TriggerHost {
  constructor() {
    super()
    /** @type {Array<{kind: string, attrs: any, token: any}>} */ this.created = []
    /** @type {Array<[number, number, string]>} */ this.replaced = []
  }

  anchorElement() { return document.body }
  onKeyDown() { return () => {} }
  onDismiss() { return () => {} }
  createBlock(kind, attrs, token) { this.created.push({ kind, attrs, token }) }
  textAfter() { return '' }
  replaceRange(start, end, text) { this.replaced.push([start, end, text]) }
}

/** @param {any} macro @returns {import('../src/static/shell/trigger-providers.js').TriggerToken} */
function tokenFor(macro) {
  return Object.freeze({ provider: /** @type {any} */ (macro), start: 6, end: 10, prefix: 'web' })
}

/** @param {MacroCatalog} catalog @param {string} name */
function byName(catalog, name) {
  const found = catalog.list().find((m) => m.name === name)
  if (!found) throw new Error('no macro named ' + name)
  return found
}

describe('MacroCatalog — what the host offers the `{` picker', () => {
  it('leads with every insertable kind, in the vocabulary\'s own order', () => {
    const list = new MacroCatalog().list()
    expect(list.slice(0, 3).map((m) => m.name)).toEqual(['code', 'diagram', 'log'])
    for (const macro of list.slice(0, 3)) expect(macro).toBeInstanceOf(BlockMacro)
  })

  it('follows them with Now, and offers no verb of a lens\'s own', () => {
    const list = new MacroCatalog().list()
    expect(list.slice(3).map((m) => m.name)).toEqual(['now'])
    expect(list[3]).toBeInstanceOf(TextMacro)
  })

  it('names each entry and says what it is', () => {
    for (const macro of new MacroCatalog().list()) {
      expect(macro.label).toBeTruthy()
      expect(macro.description).toBeTruthy()
      expect(typeof macro.icon).toBe('string')
    }
  })

  it('mints its entries on every read — nothing accumulates and no defaults are shared', () => {
    const catalog = new MacroCatalog()
    const first = catalog.list()
    const second = catalog.list()
    expect(second.map((m) => m.name)).toEqual(first.map((m) => m.name))
    expect(second[0]).not.toBe(first[0])
  })
})

describe('MacroCatalog — accepting Now', () => {
  /** 14:44 local on 4 December 2026. */
  const AFTERNOON = () => new Date(2026, 11, 4, 14, 44, 31)

  /** @param {() => Date} clock @param {string} [arg] @returns {RecordingDocumentHost} */
  function acceptNow(clock, arg) {
    const host = new RecordingDocumentHost()
    const catalog = new MacroCatalog(new NowStamp({ clock, locale: 'en-IE' }))
    byName(catalog, 'now').run(/** @type {any} */ (host), tokenFor(null), arg)
    return host
  }

  it.each([
    ['no argument', undefined, '04/12/2026'],
    ['=d', 'd', '04/12/2026'],
    ['an unknown argument', 'x', '04/12/2026'],
    ['=t', 't', '14:44'],
    ['=dt', 'dt', '14:44 on 04/12/2026'],
  ])('replaces the token with the moment — %s', (_case, arg, text) => {
    expect(acceptNow(AFTERNOON, arg).replaced).toEqual([[6, 10, text]])
  })

  it('reads the LOCAL day, not UTC, just before midnight', () => {
    const lateNight = () => new Date(2026, 11, 4, 23, 59)
    expect(acceptNow(lateNight, 'dt').replaced).toEqual([[6, 10, '23:59 on 04/12/2026']])
  })

  it('reads the clock when accepted, not when the list was built', () => {
    let now = new Date(2026, 11, 4, 9, 0)
    const catalog = new MacroCatalog(new NowStamp({ clock: () => now, locale: 'en-IE' }))
    const macro = byName(catalog, 'now')
    now = new Date(2026, 11, 5, 10, 30)
    const host = new RecordingDocumentHost()
    macro.run(/** @type {any} */ (host), tokenFor(null), 'dt')
    expect(host.replaced).toEqual([[6, 10, '10:30 on 05/12/2026']])
  })

  it('creates nothing — the text is plain prose', () => {
    expect(acceptNow(AFTERNOON).created).toEqual([])
  })
})
