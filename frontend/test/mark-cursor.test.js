// @ts-check
// MarkCursor: the reader's place in one feature's result.

import { describe, it, expect } from 'vitest'
import { MarkCursor } from '../src/static/lens/mark-cursor.js'
import { FakeHighlights } from './helpers/fake-highlights.js'

const { mark } = FakeHighlights

/** @param {Array<[string, any[]]>} blocks */
const result = (blocks) => ({ count: blocks.reduce((n, [, m]) => n + m.length, 0), blocks: blocks.map(([blockId, marks]) => ({ blockId, marks })) })

describe('MarkCursor', () => {
  it('stands on nothing before a result, on the first mark of a new one, and counts it', () => {
    const c = new MarkCursor()
    expect([c.position(), c.current()]).toEqual([{ current: 0, total: 0 }, null])
    c.setResult(result([['a', [mark('x'), mark('x', 1)]], ['b', [mark('y')]]]))
    expect([c.position(), c.current()?.blockId, c.current()?.index]).toEqual([{ current: 1, total: 3 }, 'a', 0])
  })

  it.each([
    ['forward from the first', [1], 2, 'a', 1],
    ['back from the first wraps', [-1], 3, 'b', 0],
    ['forward across blocks', [1, 1], 3, 'b', 0],
    ['forward wraps', [1, 1, 1], 1, 'a', 0],
    ['back', [1, -1], 1, 'a', 0],
  ])('steps %s', (_name, deltas, at, blockId, index) => {
    const c = new MarkCursor()
    c.setResult(result([['a', [mark('x'), mark('x', 1)]], ['b', [mark('y')]]]))
    for (const d of deltas) c.step(d)
    expect(c.position().current).toBe(at)
    expect([c.current()?.blockId, c.current()?.index]).toEqual([blockId, index])
  })

  it('steps nowhere in an empty result', () => {
    const c = new MarkCursor()
    c.setResult(result([]))
    expect(c.step(1)).toEqual({ current: 0, total: 0 })
  })

  it('keeps its place across a new result that still holds the mark, and goes to the first when it does not', () => {
    const c = new MarkCursor()
    c.setResult(result([['a', [mark('x')]], ['b', [mark('y')]]]))
    c.step(1)
    c.setResult(result([['z', [mark('w')]], ['a', [mark('x')]], ['b', [mark('y')]]]))
    expect([c.position(), c.current()?.blockId]).toEqual([{ current: 3, total: 3 }, 'b'])
    c.setResult(result([['a', [mark('x')]]]))
    expect([c.position(), c.current()?.blockId]).toEqual([{ current: 1, total: 1 }, 'a'])
    c.setResult(result([]))
    expect([c.position(), c.current()]).toEqual([{ current: 0, total: 0 }, null])
  })
})
