// @ts-check
// InkRenderer against the ink conformance set (docs/ink-contract.md
// §Conformance): each fixture page renders to the SVG committed beside it, byte
// for byte. Regenerate those with `npx vitest run test/ink-renderer.test.js -u`
// only for a deliberate contract change.
import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import path from 'node:path'
import { getStroke } from 'perfect-freehand'
import { InkRenderer, INK_RULES } from '../src/static/renderers/ink-renderer.js'
import { PageHeading } from '../src/static/renderers/page-heading.js'

const ASSETS = path.resolve(process.cwd(), '../docs/design/specs/assets')
/** The fixtures of pages with no heading. */
const HEADLESS = Object.freeze([
  '2026-10-31-boox-test-page',
  '2026-11-02-live-page',
  '2026-11-02-width-tilt-pressure-ladder',
  '2026-12-17-pencil-shading',
])
const DIARY = '2026-11-21-diary-page'
const FIXTURES = Object.freeze([...HEADLESS, DIARY])
const PX = 1 / INK_RULES.grid

/** @param {string} fixture @returns {import('../src/static/renderers/ink-renderer.js').InkPage} */
const loadPage = (fixture) => JSON.parse(readFileSync(path.join(ASSETS, fixture, 'boox-page-strokes.json'), 'utf8'))

const renderer = new InkRenderer({ getStroke })

const AIR2_ASPECT = 0.8292971
const PAGE = Object.freeze({ x0: 0, y0: 0, x1: 1, y1: 1 / AIR2_ASPECT })

/**
 * The marks of a `ruling` group, read back from its markup.
 * @param {string} group
 * @returns {{h: number[], v: number[], dots: number[][], flagged: boolean, paths: number}}
 */
const marksOf = (group) => ({
  h: [...group.matchAll(/M-?[\d.]+ (-?[\d.]+)h[\d.]+v1h-/g)].map((m) => Number(m[1])),
  v: [...group.matchAll(/M(-?[\d.]+) -?[\d.]+v[\d.]+h1v-/g)].map((m) => Number(m[1])),
  dots: [...group.matchAll(/M(-?\d+) (-?\d+)m-3 0a3 3 0 1 0 6 0a3 3 0 1 0-6 0z/g)].map((m) => [Number(m[1]), Number(m[2])]),
  flagged: group.includes('data-ink-template="unknown"'),
  paths: (group.match(/<path /g) ?? []).length,
})

describe('InkRenderer renders the conformance set', () => {
  it.each(FIXTURES)('%s matches its committed SVG', async (fixture) => {
    await expect(renderer.renderPage(loadPage(fixture)))
      .toMatchFileSnapshot(path.join(ASSETS, fixture, 'boox-page-strokes.svg'))
  })

  it.each(HEADLESS.flatMap((fixture) => [
    [fixture, 'a diary page named by no date', { period: ['2026-11'], type: ['diary'] }, 'Kitchen'],
    [fixture, 'a notebook page named by a date', {}, '2026-11-20'],
  ]))('%s renders the same bytes as %s', (fixture, _, properties, name) => {
    const page = loadPage(fixture)
    const named = {
      ...page,
      note: { ...page.note, properties },
      page: { id: '019a0000-0000-7000-8000-000000000002', properties: { name: [name] } },
    }
    expect(renderer.renderPage(named)).toBe(renderer.renderPage(page))
  })

  it.each(FIXTURES)('%s renders the same bytes from a fresh renderer', (fixture) => {
    const page = loadPage(fixture)
    expect(new InkRenderer({ getStroke }).renderPage(page)).toBe(renderer.renderPage(page))
  })
})

describe('InkRenderer tone band patterns', () => {
  /** @param {string} svg @param {number} band @returns {Set<number>} the cells of the tile the band's pattern paints, as `y * tile + x` */
  const cellsOf = (svg, band) => {
    const inner = svg.match(new RegExp(`<pattern id="ink-b${band}" patternUnits="userSpaceOnUse" width="96" height="96">([^]*?)</pattern>`))?.[1] ?? ''
    const d = inner.match(new RegExp(`^<path stroke="${INK_RULES.tone.grain}" stroke-width="1" d="([^"]+)"/>$`))?.[1] ?? ''
    const cells = new Set()
    for (const row of d.split('M').filter(Boolean)) {
      const [, x0, y, runs] = /** @type {RegExpMatchArray} */ (row.match(/^(\d+) (\d+)\.5(.*)$/))
      let x = Number(x0)
      for (const [, gap, run] of runs.matchAll(/(?:m(\d+) 0)?h(\d+)/g)) {
        x += Number(gap ?? 0)
        for (let k = 0; k < Number(run); k++) cells.add(Number(y) * 96 + x + k)
        x += Number(run)
      }
    }
    return cells
  }

  it('paints each band its keep fraction of one grain field, a darker band holding every grain of a lighter', () => {
    const svg = renderer.renderPage({ note: { pageAspect: AIR2_ASPECT }, strokes: [] })
    const { keep, tile } = INK_RULES.tone
    const bands = keep.map((_, i) => cellsOf(svg, i))
    bands.forEach((cells, i) => {
      expect(Math.abs(cells.size / (tile * tile) - keep[i]), `band ${i} coverage`).toBeLessThan(0.01)
      if (i > 0) expect([...bands[i - 1]].every((cell) => cells.has(cell)), `band ${i} holds band ${i - 1}`).toBe(true)
    })
    expect(bands[keep.length - 1].size).toBe(tile * tile)
  })
})

describe('InkRenderer heads a diary page', () => {
  const HEADING = '<text x="196.6" y="56.2" font-size="38.6" font-family="sans-serif" fill="#000000">Saturday 21 November 2026</text>'
  /** @param {string} svg @returns {string} the ruling group, whole */
  const rulingOf = (svg) => (svg.match(/<g data-ink="ruling"[^>]*>[^]*?<\/g>/) ?? [''])[0]

  it('prints the date as the ruling group\'s last child, under every stroke', () => {
    const svg = renderer.renderPage(loadPage(DIARY))
    expect(rulingOf(svg).endsWith(`\n${HEADING}\n</g>`)).toBe(true)
    expect(svg.match(/<text /g)).toHaveLength(1)
    expect(svg.indexOf(HEADING)).toBeLessThan(svg.indexOf('data-ink="pen"'))
  })

  it.each([
    ['another date', ['2026-12-01'], 'Tuesday 1 December 2026'],
    ['no name', [], null],
  ])('prints the page named by %s with its own heading', (_, name, want) => {
    const page = loadPage(DIARY)
    const svg = renderer.renderPage({ ...page, page: { ...page.page, properties: { name } } })
    const texts = [...svg.matchAll(/<text [^>]*>([^<]*)<\/text>/g)].map((m) => m[1])
    expect(texts).toEqual(want ? [want] : [])
  })

  it('prints a heading on a page with no marks, and draws it with the ruling of a window', () => {
    const heading = PageHeading.at({ id: 'blank' }, 'Saturday 21 November 2026')
    expect(renderer.renderRuling({ id: 'blank' }, PAGE, heading))
      .toBe('<g data-ink="ruling" fill="#888888">\n<text x="28.1" y="56.2" font-size="38.6" font-family="sans-serif" fill="#000000">Saturday 21 November 2026</text>\n</g>')
    const page = loadPage(DIARY)
    const window = { x0: -0.5, y0: -0.5, x1: 0.5, y1: 0.5 }
    expect(renderer.renderPage(page, window)).toContain(renderer.renderRuling(page.note.template, window, PageHeading.of(page)))
    expect(renderer.renderRuling(page.note.template, window, PageHeading.of(page))).toContain(HEADING)
  })

  it('prints a heading it is handed in place of the page\'s own', () => {
    const page = loadPage(DIARY)
    expect(renderer.renderPage(page, undefined, null)).not.toContain('<text ')
    expect(renderer.renderPage(loadPage(HEADLESS[0]), undefined, PageHeading.of(page))).toContain('Saturday 21 November 2026')
  })
})

describe('InkRenderer.renderPage through a window', () => {
  const page = () => loadPage('2026-10-31-boox-test-page')
  const WINDOW = Object.freeze({ x0: -0.25, y0: -0.5, x1: 0.75, y1: 0.25 })

  it('has the window in grid units as its viewBox, filled white, with the ruling over the window', () => {
    const svg = renderer.renderPage(page(), WINDOW)
    expect(svg.split('\n')[0]).toBe('<svg xmlns="http://www.w3.org/2000/svg" width="1404" height="1053" viewBox="-351 -702 1404 1053">')
    expect(svg).toContain('<rect x="-351" y="-702" width="1404" height="1053" fill="#fff"/>')
    expect(svg).toContain(renderer.renderRuling(page().note.template, WINDOW))
    expect(renderer.windowBox(WINDOW)).toEqual({ x: '-351', y: '-702', width: '1404', height: '1053' })
  })

  it('places every stroke on the plane exactly as a fixed page does', () => {
    /** @param {string} svg @returns {string[]} the pen layer and each tone band's, whole */
    const ink = (svg) => svg.match(/<g data-ink="(pen|b\d)"[^>]*>[^]*?<\/g>/g) ?? []
    const fixed = ink(renderer.renderPage(page()))
    const windowed = ink(renderer.renderPage(page(), WINDOW))
    expect(windowed).toHaveLength(1 + INK_RULES.tone.keep.length)
    expect(windowed.filter((group) => group.includes('<path ')).length).toBeGreaterThan(2)
    expect(windowed).toEqual(fixed)
  })

  it('refuses a window with no area', () => {
    expect(() => renderer.renderPage(page(), { x0: 0, y0: 0, x1: 0, y1: 1 })).toThrow('window')
  })
})

describe('InkRenderer.widthFor', () => {
  // Widths measured on the ladder fixture's tablet PNG (its README), in pixels
  // at a 1404-pixel page; the rule must land within a pixel of each.
  it.each([
    ['pen', 1, 0.95, 5.5],
    ['pen', 2, 0.95, 6.5],
    ['pen', 3, 0.95, 9.0],
    ['pencil', 1, 0.98, 6.0],
    ['pencil', 2, 0.98, 8.0],
    ['pencil', 3, 0.98, 11.0],
    ['pencil', 2, 0.23, 8.0],
    ['pencil', 2, 0.50, 8.0],
    ['pencil', 2, 0.83, 8.0],
    ['pencil', 2, 0.97, 8.0],
  ])('%s class %i at p=%f is %fpx wide', (tool, widthClass, pressure, px) => {
    expect(Math.abs(renderer.widthFor(/** @type {any} */ (tool), widthClass, pressure) - px * PX)).toBeLessThan(PX)
  })

  // The rules themselves: affine in the nominal class width, a pencil as wide at every pressure.
  it.each([
    ['pen', 0.95, 0.76],
    ['pencil', 0.1, 1.09],
    ['pencil', 1, 1.09],
  ])('%s at p=%f is 4.2px + %f x nominal', (tool, pressure, slope) => {
    for (const widthClass of /** @type {const} */ ([1, 2, 3])) {
      expect(renderer.widthFor(/** @type {any} */ (tool), widthClass, pressure))
        .toBeCloseTo(4.2 * PX + slope * INK_RULES.nominal[widthClass], 5)
    }
  })

  it.each([
    ['marker', 2],
    ['pen', 4],
  ])('rejects tool %s class %i', (tool, widthClass) => {
    expect(() => renderer.widthFor(/** @type {any} */ (tool), widthClass, 0.5)).toThrow(/ink: unknown/)
  })
})

describe('InkRenderer.renderLiveStroke', () => {
  const page = loadPage('2026-10-31-boox-test-page')
  const svg = renderer.renderPage(page)
  const pen = page.strokes.find((s) => s.tool === 'pen')
  const pencil = page.strokes.find((s) => s.tool === 'pencil')
  if (!pen || !pencil) throw new Error('fixture needs both tools')

  it('draws a pen stroke exactly as the page does', () => {
    const live = renderer.renderLiveStroke(pen)
    expect(live).toMatch(/^<path data-stroke=/)
    expect(svg).toContain(live)
  })

  /** @param {ReadonlyArray<{band: number, d: string}|null>} chunks @returns {string[]} the path data per band, as `renderStroke` gives it */
  const banded = (chunks) => INK_RULES.tone.keep.map((_, i) => chunks.map((c) => (c && c.band === i ? c.d : '')).join(''))

  it('draws a whole pencil stroke as a group of one path per band it touches, each in its band\'s tone, exactly as the page does', () => {
    const live = renderer.renderLiveStroke(pencil)
    expect(live).toMatch(new RegExp(`^<g data-stroke="${pencil.id}">`))
    const paths = [...live.matchAll(/<path fill="url\(#ink-b(\d)\)" d="([^"]*)"\/>/g)].map((m) => ({ band: Number(m[1]), d: m[2] }))
    expect(paths.length).toBeGreaterThan(1)
    expect(new Set(paths.map((p) => p.band)).size).toBe(paths.length)
    expect(banded(paths)).toEqual(renderer.renderStroke(pencil).bands)
    expect(paths.map((p) => renderer.tonedPath(p.band, p.d)).join('')).toBe(live.slice(live.indexOf('>') + 1, -'</g>'.length))
  })

  it('writes a band as one path of its strokes\' path data in order, and nothing for a band with none', () => {
    const [light, dark] = renderer.renderStroke(pencil).bands.filter(Boolean)
    expect(renderer.bandPath([light, '', dark])).toBe(`<path d="${light}${dark}"/>`)
    expect(renderer.bandPath(['', ''])).toBe('')
    expect(svg).toContain(renderer.bandPath(page.strokes.map((s) => renderer.renderStroke(s).bands[6])))
  })

  it.each([1, 3, 10, 37])('settles each pencil chunk, arriving %i points at a time, exactly as it will commit, and gives it once', (batch) => {
    const chunk = INK_RULES.pencil.chunk
    /** @type {{band: number, d: string}[]} */ const drawn = []
    let next = 0
    for (let n = batch; ; n = Math.min(n + batch, pencil.points.length)) {
      const sofar = { ...pencil, points: pencil.points.slice(0, n) }
      const answer = renderer.renderLivePencil(sofar, next)
      drawn.push(...answer.settled)
      next = answer.next
      expect(next).toBe(Math.max(0, Math.floor((n - 1) / chunk)))
      const whole = renderer.renderLivePencil(sofar, 0)
      expect([...drawn, answer.tail]).toEqual([...whole.settled, whole.tail])
      if (n === pencil.points.length) break
    }
    const commit = renderer.renderLivePencil(pencil, 0)
    expect(banded([...drawn, commit.tail])).toEqual(renderer.renderStroke(pencil).bands)
  })
  it('draws nothing from a single point', () => {
    expect(renderer.renderLiveStroke({ ...pencil, points: pencil.points.slice(0, 1) })).toBe('')
  })
})

describe('InkRenderer.renderRuling', () => {
  const ruling = (/** @type {any} */ template, /** @type {any} */ window = PAGE) => marksOf(renderer.renderRuling(template, window))

  // The contract's presets on a fixed Note Air 2 page (1404 x 1693 grid units).
  it.each([
    ['ruled', { spacing: 0.05, margin: 0.12 }, { h: [25, 0, 1685], v: [168] }],
    ['ruled', { spacing: 0.05 }, { h: [25, 0, 1685], v: [] }],
    ['ruled', { spacing: 0.038, margin: 0.12 }, { h: [32, 0, 1654], v: [168] }],
    ['ruled', { spacing: 0.038 }, { h: [32, 0, 1654], v: [] }],
    ['grid', { spacing: 0.04 }, { h: [31, 0, 1685], v: [0, 1348], vCount: 25 }],
  ])('%s %j draws its lines', (id, params, want) => {
    const m = ruling({ id, params })
    expect([m.h.length, m.h[0], m.h[m.h.length - 1]]).toEqual(want.h)
    expect(m.v.length).toBe(want.vCount ?? want.v.length)
    expect(want.v.every((x) => m.v.includes(x))).toBe(true)
    expect(m.dots).toEqual([])
    expect(m.flagged).toBe(false)
  })

  it('draws dots at every crossing of a dots template', () => {
    const m = ruling({ id: 'dots', params: { spacing: 0.04 } })
    expect(m.dots.length).toBe(26 * 31)
    expect(m.dots[0]).toEqual([0, 0])
    expect(m.dots[m.dots.length - 1]).toEqual([1404, 1685])
    expect([m.h, m.v]).toEqual([[], []])
    expect(m.paths).toBe(1)
  })

  it('paints the ruling first after the background, in the mark colour', () => {
    const group = renderer.renderRuling({ id: 'ruled', params: { spacing: 0.05 } }, PAGE)
    expect(group.startsWith('<g data-ink="ruling" fill="#888888">')).toBe(true)
    const svg = renderer.renderPage({ note: { pageAspect: AIR2_ASPECT, template: { id: 'ruled', params: { spacing: 0.05 } } }, strokes: [] })
    const lines = svg.split('\n')
    expect(lines[2]).toMatch(/^<rect /)
    expect(lines[3]).toBe(group.split('\n')[0])
    expect(svg).toContain(group)
    expect(svg.indexOf('data-ink="ruling"')).toBeLessThan(svg.indexOf('data-ink="pen"'))
  })

  it.each([
    ['blank', { id: 'blank' }],
    ['no template', null],
    ['no spacing', { id: 'grid', params: {} }],
    ['no params', { id: 'ruled' }],
    ['zero spacing', { id: 'dots', params: { spacing: 0 } }],
    ['zero spacing with margin', { id: 'ruled', params: { spacing: 0, margin: 0.12 } }],
  ])('%s draws an empty group, unflagged', (_, template) => {
    const group = renderer.renderRuling(template, PAGE)
    expect(group).toBe('<g data-ink="ruling" fill="#888888"></g>')
  })

  it('treats margin 0 like an absent margin', () => {
    expect(ruling({ id: 'ruled', params: { spacing: 0.05, margin: 0 } }).v).toEqual([])
  })

  it('draws an unknown id as blank and flags the group', () => {
    const group = renderer.renderRuling({ id: 'isometric', params: { spacing: 0.05 } }, PAGE)
    expect(marksOf(group)).toMatchObject({ h: [], v: [], dots: [], flagged: true })
    expect(group).toBe('<g data-ink="ruling" fill="#888888" data-ink-template="unknown"></g>')
  })

  it('rounds each mark position, not the spacing', () => {
    // 0.05 is 70.2 grid units: accumulated rounding of 70 would give 210, not 211.
    expect(ruling({ id: 'ruled', params: { spacing: 0.05 } }, { x0: 0, y0: 0, x1: 1, y1: 0.2 }).h).toEqual([0, 70, 140, 211])
  })

  it('tiles an unbounded plane on its own origin into negative coordinates', () => {
    const m = ruling({ id: 'ruled', params: { spacing: 0.05, margin: 0.12 } }, { x0: -1.5, y0: -0.3, x1: 0.5, y1: 0.3 })
    expect(m.h.length).toBe(13)
    expect([m.h[0], m.h[6], m.h[12]]).toEqual([-421, 0, 421])
    expect(m.v).toEqual([-1236, 168])
  })

  it('clips lines to the window', () => {
    const group = renderer.renderRuling({ id: 'ruled', params: { spacing: 0.5 } }, { x0: -1.5, y0: 0, x1: 0.5, y1: 1 })
    expect(group).toContain('M-2106 0h2808v1h-2808z')
  })

  it.each([
    ['grid', { spacing: 0.04 }],
    ['ruled', { spacing: 0.05, margin: 0.12 }],
    ['dots', { spacing: 0.04 }],
  ])('%s marks are identical in the overlap of two windows', (id, params) => {
    const template = { id, params }
    const wide = ruling(template, { x0: -1, y0: -1, x1: 1, y1: 1 })
    const narrow = ruling(template, { x0: -0.5, y0: -0.5, x1: 0.5, y1: 0.5 })
    const g = INK_RULES.grid
    const inside = (/** @type {number} */ c) => c >= -0.5 * g && c < 0.5 * g
    expect(narrow.h.length + narrow.v.length + narrow.dots.length).toBeGreaterThan(0)
    expect(wide.h.filter(inside)).toEqual(narrow.h)
    expect(wide.v.filter(inside)).toEqual(narrow.v)
    expect(wide.dots.filter(([x, y]) => inside(x) && inside(y))).toEqual(narrow.dots)
  })

  it('counts a mark touching the window only when it overlaps its interior', () => {
    const at = (/** @type {number} */ y0, /** @type {number} */ y1) =>
      ruling({ id: 'ruled', params: { spacing: 0.5 } }, { x0: 0, y0, x1: 1, y1 }).h
    expect(at(0, 0.5)).toEqual([0])
    expect(at(0.5, 1)).toEqual([702])
    expect(at(0, 0.5001)).toEqual([0, 702])
  })
})
