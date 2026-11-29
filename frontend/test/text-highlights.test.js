// @ts-check
// TextHighlights: marks resolved in a renderer's own DOM and painted as the
// shared named highlights, adding and removing only its own ranges.

import { describe, it, expect, afterEach, vi } from 'vitest'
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
    /** @param {string} quote */
    const alone = (quote) => { h.draw('find', { prose: el }, [mark(quote, 0, 'prose')]); return fake.find().all }
    expect(alone('x y')).toEqual(['x y'])
    expect(alone('xy')).toEqual([])
    expect(alone('y\nz')).toEqual(['yz'])
  })

  describe('revealing the current mark', () => {
    /** A pane 200px tall that scrolls, scrolled to 500 down and 77 across,
     *  holding one code block taller than it whose text nodes sit at the
     *  stated tops. @param {number[]} tops */
    function staged(tops) {
      const scroller = document.createElement('div')
      scroller.style.overflowY = 'auto'
      Object.defineProperty(scroller, 'scrollHeight', { value: 5000 })
      Object.defineProperty(scroller, 'clientHeight', { value: 200 })
      scroller.getBoundingClientRect = () => /** @type {any} */ ({ top: 0, bottom: 200, height: 200 })
      scroller.scrollTop = 500
      scroller.scrollLeft = 77
      scroller.scrollTo = vi.fn()
      scroller.scrollIntoView = vi.fn()
      const code = document.createElement('code')
      code.innerHTML = tops.map((_, i) => '<div>line' + i + '</div>').join('')
      code.getBoundingClientRect = () => /** @type {any} */ ({ top: -100, bottom: 3900, height: 4000 })
      code.scrollIntoView = vi.fn()
      scroller.appendChild(code)
      document.body.appendChild(scroller)
      const tops_ = new Map(Array.from(code.querySelectorAll('div')).map((d, i) => [d.firstChild, tops[i]]))
      vi.spyOn(Range.prototype, 'getBoundingClientRect').mockImplementation(function () {
        const top = /** @type {number} */ (tops_.get(this.startContainer))
        return /** @type {any} */ ({ top: top, bottom: top + 20, height: 20 })
      })
      return { scroller, code }
    }
    afterEach(() => { vi.restoreAllMocks() })

    it('centres the match itself, in a block taller than the view, and never scrolls sideways', () => {
      const { scroller, code } = staged([10, 3000])
      const h = new TextHighlights(new FakeHighlights().registry)
      h.draw('find', { code: code }, [mark('line0', 0), mark('line1', 0)])
      h.showCurrent('find', 1, true)
      expect(scroller.scrollTo).toHaveBeenCalledWith({ top: 500 + 3000 - 90, left: 77, behavior: 'smooth' })
      expect(code.scrollIntoView).not.toHaveBeenCalled()
      expect(scroller.scrollIntoView).not.toHaveBeenCalled()
    })

    it('scrolls only when told to reveal, and to the fallback when the mark is not drawn', () => {
      const { scroller, code } = staged([3000])
      const fallback = document.createElement('div')
      fallback.getBoundingClientRect = () => /** @type {any} */ ({ top: 400, bottom: 420, height: 20 })
      scroller.appendChild(fallback)
      const h = new TextHighlights(new FakeHighlights().registry)
      h.draw('find', { code: code }, [mark('line0', 0), mark('nope')])
      h.showCurrent('find', 0, false, fallback)
      h.showCurrent('find', 1, false, fallback)
      expect(scroller.scrollTo).not.toHaveBeenCalled()
      h.showCurrent('find', 1, true, fallback)
      expect(scroller.scrollTo).toHaveBeenLastCalledWith({ top: 500 + 220, left: 77, behavior: 'smooth' })
      h.showCurrent('find', null, true, fallback)
      expect(scroller.scrollTo).toHaveBeenCalledTimes(1)
    })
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
