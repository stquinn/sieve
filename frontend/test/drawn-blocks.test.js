// @ts-check
// DrawnBlocks: what one lens drew, by block id.

import { describe, it, expect } from 'vitest'
import { DrawnBlocks } from '../src/static/renderers/drawn-blocks.js'
import { SieveBlock } from '../src/static/contract/sieve-block.js'
import { ProseRenderer } from '../src/static/renderers/prose-renderer.js'

const drawer = () => ({ setTextMarks() {}, showCurrentMark() {} })

describe('DrawnBlocks', () => {
  it('answers what drew a block, and forgets it only for the drawer that is removed', () => {
    const drawn = new DrawnBlocks()
    const first = drawer(), second = drawer()
    drawn.add('a', first)
    expect(drawn.of('a')).toBe(first)
    drawn.add('a', second)
    drawn.remove('a', first)
    expect(drawn.of('a')).toBe(second)
    drawn.remove('a', second)
    expect(drawn.of('a')).toBe(null)
  })

  it('tells a watcher of each drawer added until it stops watching', () => {
    const drawn = new DrawnBlocks()
    /** @type {string[]} */ const heard = []
    const stop = drawn.watch((id) => heard.push(id))
    drawn.add('a', drawer())
    stop()
    drawn.add('b', drawer())
    expect(heard).toEqual(['a'])
  })

  it('tells a watcher a held drawer drew again, under its own word, and tells nothing for a block nothing drew', () => {
    const drawn = new DrawnBlocks()
    const a = drawer()
    drawn.add('a', a)
    /** @type {Array<[string, any]>} */ const heard = []
    drawn.watch((id, d) => heard.push([id, d]))
    drawn.redrawn('a')
    drawn.redrawn('unseen')
    expect(heard).toEqual([['a', a]])
    expect(drawn.of('unseen')).toBe(null)
  })

  it('holds a renderer handed it from when it renders until it is destroyed', () => {
    const drawn = new DrawnBlocks()
    const r = new ProseRenderer(new SieveBlock('prose', { id: 'p1', content: 'x' }), null, undefined, { drawnBlocks: drawn })
    expect(drawn.of('p1')).toBe(null)
    r.render()
    expect(drawn.of('p1')).toBe(r)
    r.destroy()
    expect(drawn.of('p1')).toBe(null)
  })
})
