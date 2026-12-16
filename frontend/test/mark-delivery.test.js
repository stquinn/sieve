// @ts-check
// MarkDelivery: a feature's result handed to what drew each block, with
// exactly one mark shown as current and only a step bringing it into view.

import { describe, it, expect } from 'vitest'
import { MarkDelivery } from '../src/static/lens/mark-delivery.js'
import { DrawnBlocks } from '../src/static/renderers/drawn-blocks.js'
import { FakeHighlights } from './helpers/fake-highlights.js'
import { FIND_FEATURE } from '../src/static/contract/container-update-listener.js'
import { Feature } from '../src/static/generated/bindings/sieve/sieve/domain/models.js'

const { mark } = FakeHighlights

/** @param {Array<[string, any[]]>} blocks */
const result = (blocks) => ({ count: blocks.reduce((n, [, m]) => n + m.length, 0), blocks: blocks.map(([blockId, marks]) => ({ blockId, marks })) })

/** A drawer that records what it was told, as `id:verb:…`. @param {string} id @param {string[]} log */
const recorder = (id, log) => ({
  setTextMarks: (/** @type {string} */ f, /** @type {any[]} */ marks) => log.push(`${id}:marks:${marks.length}`),
  showCurrentMark: (/** @type {string} */ f, /** @type {number|null} */ index, /** @type {boolean} */ reveal) => log.push(`${id}:current:${index}:${reveal}`),
})

describe('MarkDelivery', () => {
  it('hands each block its marks, shows the first as current without revealing it, and counts what nothing drew', () => {
    const drawn = new DrawnBlocks(), log = /** @type {string[]} */ ([])
    drawn.add('a', recorder('a', log)); drawn.add('b', recorder('b', log))
    const d = new MarkDelivery(drawn, 'find')
    d.setResult(result([['a', [mark('x'), mark('x', 1)]], ['b', [mark('y')]], ['unseen', [mark('z')]]]))
    expect(log).toEqual(['a:marks:2', 'b:marks:1', 'a:current:0:false'])
    expect(d.position()).toEqual({ current: 1, total: 4 })
  })

  it('reveals only on a step: the first forward one shows the mark it stands on, the next moves and takes current off the block it left', () => {
    const drawn = new DrawnBlocks(), log = /** @type {string[]} */ ([])
    drawn.add('a', recorder('a', log)); drawn.add('b', recorder('b', log))
    const d = new MarkDelivery(drawn, 'find')
    d.setResult(result([['a', [mark('x')]], ['b', [mark('y')]]]))
    log.length = 0
    expect([d.currentRevealed, d.step(1), d.currentRevealed]).toEqual([false, { current: 1, total: 2 }, true])
    expect(log).toEqual(['a:current:0:true'])
    log.length = 0
    expect(d.step(1)).toEqual({ current: 2, total: 2 })
    expect(log).toEqual(['a:current:null:false', 'b:current:0:true'])
  })

  it('keeps a mark revealed while results go on holding it, and steps back from one not revealed', () => {
    const d = new MarkDelivery(new DrawnBlocks(), 'find')
    d.setResult(result([['a', [mark('x')]], ['b', [mark('y')]]]))
    d.step(1)
    d.setResult(result([['a', [mark('x')]], ['b', [mark('y')]], ['c', [mark('z')]]]))
    expect([d.currentRevealed, d.step(1)]).toEqual([true, { current: 2, total: 3 }])
    d.setResult(result([['c', [mark('z')]], ['d', [mark('w')]]]))
    expect([d.currentRevealed, d.step(-1), d.currentRevealed]).toEqual([false, { current: 2, total: 2 }, true])
    d.setResult(result([]))
    expect([d.currentRevealed, d.step(1)]).toEqual([false, { current: 0, total: 0 }])
  })

  it('clears a block absent from the new result, and the current mark with it when the result empties', () => {
    const drawn = new DrawnBlocks(), log = /** @type {string[]} */ ([])
    drawn.add('a', recorder('a', log)); drawn.add('b', recorder('b', log))
    const d = new MarkDelivery(drawn, 'find')
    d.setResult(result([['a', [mark('x')]], ['b', [mark('y')]]]))
    log.length = 0
    d.setResult(result([['b', [mark('y')]]]))
    expect(log).toEqual(['a:marks:0', 'b:marks:1', 'a:current:null:false', 'b:current:0:false'])
    log.length = 0
    d.setResult(result([]))
    expect(log).toEqual(['b:marks:0', 'b:current:null:false'])
    expect(d.current()).toBe(null)
  })

  it('hands a block drawn after the result its marks and, when the reader stands on it, its current mark', () => {
    const drawn = new DrawnBlocks(), log = /** @type {string[]} */ ([])
    const d = new MarkDelivery(drawn, 'find')
    d.setResult(result([['a', [mark('x'), mark('x', 1)]]]))
    d.step(1)
    d.step(1)
    drawn.add('a', recorder('a', log))
    drawn.add('other', recorder('other', log))
    expect(log).toEqual(['a:marks:2', 'a:current:1:false'])
    d.destroy()
    drawn.add('a', recorder('a', log))
    expect(log).toHaveLength(2)
  })

  it('hands a drawer that drew again the marks it holds, and says whether it holds any', () => {
    const drawn = new DrawnBlocks(), log = /** @type {string[]} */ ([])
    drawn.add('a', recorder('a', log))
    const d = new MarkDelivery(drawn, 'find')
    expect(d.holdsMarks).toBe(false)
    d.setResult(result([['a', [mark('x')]]]))
    expect(d.holdsMarks).toBe(true)
    log.length = 0
    drawn.redrawn('a')
    expect(log).toEqual(['a:marks:1', 'a:current:0:false'])
    d.setResult(result([]))
    expect(d.holdsMarks).toBe(false)
  })

  it('calls bring with the block id just before a step or showCurrent reveals its mark, and not when a result only arrives', () => {
    const drawn = new DrawnBlocks(), log = /** @type {string[]} */ ([])
    drawn.add('a', recorder('a', log)); drawn.add('b', recorder('b', log))
    const d = new MarkDelivery(drawn, 'find', { bring: (id) => log.push(`bring:${id}`) })
    d.setResult(result([['a', [mark('x')]], ['b', [mark('y')]]]))
    expect(log).not.toContain('bring:a')
    log.length = 0
    expect(d.showCurrent()).toEqual({ current: 1, total: 2 })
    expect(log).toEqual(['bring:a', 'a:current:0:true'])
    log.length = 0
    d.step(1)
    expect(log).toEqual(['bring:b', 'a:current:null:false', 'b:current:0:true'])
  })

  it('reveals without moving on showCurrent when it was given no bring', () => {
    const drawn = new DrawnBlocks(), log = /** @type {string[]} */ ([])
    drawn.add('a', recorder('a', log))
    const d = new MarkDelivery(drawn, 'find')
    d.setResult(result([['a', [mark('x'), mark('x', 1)]]]))
    log.length = 0
    expect(d.showCurrent()).toEqual({ current: 1, total: 2 })
    expect(log).toEqual(['a:current:0:true'])
  })

  it('names the feature the find verbs walk by the wire word', () => {
    expect(FIND_FEATURE).toBe(Feature.FeatureFind)
  })
})
