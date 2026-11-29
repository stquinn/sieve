// @ts-check
// TextHighlights: marks resolved in a renderer's own DOM and painted as the
// shared named highlights, adding and removing only its own ranges.

import { describe, it, expect, afterEach } from 'vitest'
import { TextHighlights } from '../src/static/renderers/text-highlights.js'
import { FakeHighlights } from './helpers/fake-highlights.js'
import { Feature } from '../src/static/generated/protocol.js'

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

  it('shows one mark as current, and a new set or null takes it off', () => {
    const fake = new FakeHighlights()
    const h = new TextHighlights(fake.registry)
    const el = drawn('<code>x y x</code>')
    h.draw('find', { code: el }, [mark('x', 0), mark('x', 1)])
    h.showCurrent('find', 1)
    expect(fake.find()).toEqual({ all: ['x', 'x'], current: ['x'] })
    h.draw('find', { code: el }, [mark('y')])
    expect(fake.find()).toEqual({ all: ['y'], current: [] })
    h.draw('find', { code: el }, [mark('x'), mark('y')])
    h.showCurrent('find', 0)
    h.showCurrent('find', null)
    expect(fake.find().current).toEqual([])
  })

  it('brings the current mark into view, or the fallback when the mark is not drawn', () => {
    const h = new TextHighlights(new FakeHighlights().registry)
    const el = drawn('<code>x</code>')
    const fallback = document.createElement('div')
    /** @type {string[]} */ const scrolled = []
    const code = /** @type {HTMLElement} */ (el.firstElementChild)
    code.scrollIntoView = () => scrolled.push('mark')
    fallback.scrollIntoView = () => scrolled.push('fallback')
    h.draw('find', { code: el }, [mark('x'), mark('nope')])
    h.showCurrent('find', 0, fallback)
    h.showCurrent('find', 1, fallback)
    h.showCurrent('find', null, fallback)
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
    h.showCurrent('find', 0)
    el.innerHTML = '<p>a b c</p>'
    h.redraw()
    expect(fake.find()).toEqual({ all: ['b'], current: ['b'] })
  })

  it('names the features it styles by the wire words', () => {
    expect(TextHighlights.Feature.FIND).toBe(Feature.FIND)
  })

  it('draws nothing, and does not throw, on a page with no highlight registry', () => {
    const h = new TextHighlights(null)
    expect(() => { h.draw('find', { code: drawn('<code>x</code>') }, [mark('x')]); h.showCurrent('find', 0) }).not.toThrow()
  })
})
