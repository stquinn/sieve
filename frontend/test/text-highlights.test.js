// @ts-check
// TextHighlights: marks resolved in a renderer's own DOM and painted as the
// shared named highlights, adding and removing only its own ranges.

import { describe, it, expect, afterEach } from 'vitest'
import { TextHighlights } from '../src/static/renderers/text-highlights.js'
import { FakeHighlights } from './helpers/fake-highlights.js'

const { mark } = FakeHighlights

/** @param {string} html @returns {HTMLElement} */
const drawn = (html) => {
  const el = document.createElement('div')
  el.innerHTML = html
  document.body.appendChild(el)
  return el
}

describe('TextHighlights', () => {
  afterEach(() => { document.body.innerHTML = '' })

  it('paints each mark that resolves in its part, and none whose part was not handed', () => {
    const fake = new FakeHighlights()
    const h = new TextHighlights(fake.registry)
    const el = drawn('<pre><code>let <span>a</span> = a + b</code></pre>')
    h.draw('find', { code: el }, [mark('a', 1), mark('a', 0), mark('b', 0, 'label'), mark('zz')])
    expect(fake.find()).toEqual({ all: ['a', 'a'], current: [] })
  })

  it('reads block-level children as lines joined by a newline, as the flat text of a document does', () => {
    const fake = new FakeHighlights()
    const h = new TextHighlights(fake.registry)
    const el = drawn('<p>one <em>two</em></p>\n<p>three</p>')
    h.draw('find', { prose: el }, [mark('two\nthree', 0, 'prose'), mark('one two', 0, 'prose'), mark('twothree', 0, 'prose')])
    expect(fake.find().all).toEqual(['two\nthree', 'one two'])
  })

  it('reads a part handed as several elements as one reading, in the order handed', () => {
    const fake = new FakeHighlights()
    const h = new TextHighlights(fake.registry)
    const host = drawn('<h2>the pool</h2><p>other</p><p>the pool again</p>')
    const [heading, , last] = Array.from(host.children)
    h.draw('find', { prose: [heading, last] }, [mark('pool', 1, 'prose'), mark('pool the', 0, 'prose'), mark('other', 0, 'prose')])
    const ranges = Array.from(/** @type {Set<Range>} */ (fake.registry.get('sieve-find')))
    expect(ranges.map((r) => r.toString())).toEqual(['pool'])
    expect(last.contains(ranges[0].startContainer)).toBe(true)
  })

  it('shows one mark as current, and a new set or null takes it off', () => {
    const fake = new FakeHighlights()
    const h = new TextHighlights(fake.registry)
    const el = drawn('<code>x y x z</code>')
    h.draw('find', { code: el }, [mark('x', 0), mark('x', 1)])
    h.showCurrent('find', 1, false)
    expect(fake.find()).toEqual({ all: ['x', 'x'], current: ['x'] })
    h.draw('find', { code: el }, [mark('y'), mark('z')])
    expect(fake.find()).toEqual({ all: ['y', 'z'], current: [] })
    h.showCurrent('find', 0, false)
    h.showCurrent('find', null, false)
    expect(fake.find().current).toEqual([])
  })

  it('keeps an inline space between inline elements in a part that also holds a block', () => {
    const fake = new FakeHighlights()
    const h = new TextHighlights(fake.registry)
    const el = drawn('<ul><li><code>x</code> <em>y</em><ul><li>z</li></ul></li></ul>')
    h.draw('find', { prose: el }, [mark('x y', 0, 'prose'), mark('xy', 0, 'prose'), mark('y\nz', 0, 'prose')])
    expect(fake.find().all).toEqual(['x y', 'yz'])
  })

  it('brings the current mark into view only when told to reveal it, or the fallback when it is not drawn', () => {
    const h = new TextHighlights(new FakeHighlights().registry)
    const el = drawn('<code>x</code>')
    const fallback = document.createElement('div')
    /** @type {string[]} */ const scrolled = []
    const code = /** @type {HTMLElement} */ (el.firstElementChild)
    code.scrollIntoView = () => scrolled.push('mark')
    fallback.scrollIntoView = () => scrolled.push('fallback')
    h.draw('find', { code: el }, [mark('x'), mark('nope')])
    h.showCurrent('find', 0, false, fallback)
    h.showCurrent('find', 1, false, fallback)
    expect(scrolled).toEqual([])
    h.showCurrent('find', 0, true, fallback)
    h.showCurrent('find', 1, true, fallback)
    h.showCurrent('find', null, true, fallback)
    expect(scrolled).toEqual(['mark', 'fallback'])
  })

  it('shares the named highlight with others, removing only its own ranges', () => {
    const fake = new FakeHighlights()
    const mine = new TextHighlights(fake.registry)
    const theirs = new TextHighlights(fake.registry)
    mine.draw('find', { code: drawn('<code>mine</code>') }, [mark('mine')])
    theirs.draw('find', { code: drawn('<code>theirs</code>') }, [mark('theirs')])
    mine.draw('find', { code: drawn('<code>-</code>') }, [])
    expect(fake.find().all).toEqual(['theirs'])
    theirs.clear()
    expect(fake.find().all).toEqual([])
  })

  it('redraws over text drawn again, keeping the current mark', () => {
    const fake = new FakeHighlights()
    const h = new TextHighlights(fake.registry)
    const el = drawn('<p>a b</p>')
    h.draw('find', { prose: el }, [mark('b', 0, 'prose')])
    h.showCurrent('find', 0, false)
    el.innerHTML = '<p>a b c</p>'
    h.redraw()
    expect(fake.find()).toEqual({ all: ['b'], current: ['b'] })
  })

  it('draws nothing, and does not throw, on a page with no highlight registry', () => {
    const h = new TextHighlights(null)
    expect(() => { h.draw('find', { code: drawn('<code>x</code>') }, [mark('x')]); h.showCurrent('find', 0, true) }).not.toThrow()
  })
})
