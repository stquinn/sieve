// @ts-check
// The 'reference' kind's look-and-feel class. Bare-page protocol: render() alone
// yields the complete block, with no ProseMirror, no editor and no window.* in
// sight.
//
// Four properties here are load-bearing rather than mechanical:
//
//   • DANGLING IS NOT THE ERROR STATUS. The processor settles a reference whose
//     target is gone as COMPLETE with a non-empty `error`, KEEPING the cached
//     face. A renderer that greys on `status === 'ERROR'` would draw every
//     dangling block as if it were fine.
//   • THE CHIP IS NOT A CARD. It shrink-wraps and it lifts the ai-block footer's
//     15rem clamp, because in a document the chip is the block's whole identity.
//   • DOUBLE click opens, single click does not. Single click belongs to the
//     shared interaction policy (it selects the block); a handler here would
//     fight it, and the two gestures differing is deliberate.
//   • THE INTENT NAMES NO MECHANISM. The renderer reports WHAT to open, never
//     how — a hosted build with no file manager has to be able to answer
//     differently without this class changing.
import { describe, it, expect, afterEach } from 'vitest'
import { ReferenceRenderer } from '../src/static/renderers/reference-renderer.js'
import { SieveBlock } from '../src/static/contract/sieve-block.js'
import { StatusBadge } from '../src/static/renderers/status-badge.js'

/** @param {object} payload */
function blk(payload) { return new SieveBlock('reference', payload) }

/** render() alone = the complete block (bare-page protocol). */
function mount(payload) {
  const renderer = new ReferenceRenderer(blk(payload))
  const dom = renderer.render()
  document.body.appendChild(dom)
  return { renderer, dom }
}

const chipOf = (/** @type {HTMLElement} */ dom) =>
  /** @type {HTMLElement} */ (dom.querySelector('.sieve-reference-chip'))
const partOf = (/** @type {HTMLElement} */ dom, /** @type {string} */ part) =>
  /** @type {HTMLElement|null} */ (dom.querySelector('.sieve-reference-chip__' + part))
const chevronOf = (/** @type {HTMLElement} */ dom) =>
  /** @type {HTMLElement|null} */ (dom.querySelector('.reference-block__chevron'))
const summaryOf = (/** @type {HTMLElement} */ dom) =>
  /** @type {HTMLElement} */ (dom.querySelector('.reference-block__summary'))

/** A real bubbling double click on `el`. */
function dblclick(/** @type {HTMLElement} */ el) {
  el.dispatchEvent(new MouseEvent('dblclick', { bubbles: true, cancelable: true }))
}

/** A held file, resolved. The face lives under `cache` — root attrs describe
 *  the POINTING, the cache the POINTED-AT — and `cache.mime` (never a `src`
 *  attr) is what says the block holds these bytes. */
const HELD = {
  id: 'ref-1', uri: 'sieve://doc-1/swagger.yml',
  cache: { summary: 'openapi: 3.0.0', bytes: '421888', mime: 'text/yaml' },
  status: 'COMPLETE', error: '', createdAt: '2026-08-19T10:00:00Z',
}

/** A pointer, resolved: names another container, holds nothing. Its cached mime
 *  lives in Sieve's own space, which is exactly what says it points rather than
 *  holds. */
const CITES = {
  id: 'ref-2', uri: 'sieve://9f2b',
  cache: { title: 'Auth Design', summary: 'Token rotation and session binding', mime: 'sieve/note' },
  status: 'COMPLETE', error: '', createdAt: '2026-08-19T10:00:00Z',
}

/** `base` with its cache patched — the shorthand every face variation uses. */
function withFace(base, patch) {
  return { ...base, cache: { ...(base.cache || {}), ...patch } }
}

afterEach(() => { document.body.innerHTML = '' })

describe('ReferenceRenderer — the block is a chip', () => {
  it('draws ONE chip inside a shrink-wrapping line, and no card shell', () => {
    const { dom } = mount(CITES)
    expect(dom.className).toBe('reference-block sieve-typeset')
    expect(dom.getAttribute('data-id')).toBe('ref-2')
    expect(dom.getAttribute('data-kind')).toBe('reference')
    expect(dom.querySelectorAll('.sieve-reference-chip').length).toBe(1)
    expect(chipOf(dom).parentElement?.className).toBe('reference-block__line')
    // No header bar, no toolbar, no status badge: that is card furniture.
    expect(dom.querySelector('.sieve-block__heading')).toBe(null)
    expect(dom.querySelector('.ai-block__badge')).toBe(null)
  })

  it('labels a citation with its cached title and carries the coordinate as identity', () => {
    const { dom } = mount(CITES)
    expect(partOf(dom, 'label')?.textContent).toBe('Auth Design')
    expect(chipOf(dom).getAttribute('data-uri')).toBe('sieve://9f2b')
    expect(chipOf(dom).getAttribute('title')).toBe('sieve://9f2b')
  })

  it('labels a held file with its filename when nothing has titled it, and is NOT addressed', () => {
    const { dom } = mount(HELD)
    expect(partOf(dom, 'label')?.textContent).toBe('swagger.yml')
    // A held file's own chip carries no data-uri — its click activation is
    // inert, which is right: this block opens on a double click.
    expect(chipOf(dom).hasAttribute('data-uri')).toBe(false)
  })

  it('prefers an explicit title over the filename derived from its uri', () => {
    const { dom } = mount(withFace(HELD, { title: 'Payments API' }))
    expect(partOf(dom, 'label')?.textContent).toBe('Payments API')
    expect(ReferenceRenderer.filenameOf('sieve://doc-1/swagger.yml')).toBe('swagger.yml')
    expect(ReferenceRenderer.filenameOf('a/b/c.pdf')).toBe('c.pdf')
  })

  it('is never blank — a reference addressing nothing is still a label', () => {
    const { dom } = mount({ id: 'ref-3', status: 'COMPLETE' })
    expect(partOf(dom, 'label')?.textContent).toBe('Reference')
  })
})

describe('ReferenceRenderer — kind and size as quiet secondary text', () => {
  it('reads "yaml · 412 KB" after the label for a held file', () => {
    const { dom } = mount(HELD)
    expect(partOf(dom, 'detail')?.textContent).toBe('yaml · 412 KB')
  })

  it('shortens to the kind alone for a citation, and omits the slot entirely when neither is known', () => {
    expect(partOf(mount(CITES).dom, 'detail')?.textContent).toBe('note')
    document.body.innerHTML = ''
    expect(partOf(mount({ id: 'x', uri: 'sieve://1', status: 'PENDING' }).dom, 'detail')).toBe(null)
  })

  it('ignores the reserved `kind` attr — the block kind never describes the target', () => {
    // `kind` is the FRAMEWORK's attr (BASE_ATTRS) for the block's own kind, so a
    // payload carrying it must still read the noun off `mime`; regressing to
    // `kind` would print "reference" as if it described the file.
    const { dom } = mount({ ...withFace(HELD, { mime: '' }), kind: 'reference' })
    expect(partOf(dom, 'detail')?.textContent).toBe('412 KB')
  })

  it('derives the noun from `mime` for both halves — there is no second attr', () => {
    // sieve/note reduces to "note" by exactly the rule text/yaml reduces to
    // "yaml", which is why one attr carries the whole vocabulary.
    expect(partOf(mount(withFace(CITES, { mime: 'sieve/note' })).dom, 'detail')?.textContent).toBe('note')
    document.body.innerHTML = ''
    expect(partOf(mount(withFace(CITES, { mime: 'text/plain' })).dom, 'detail')?.textContent).toBe('text')
  })

  it('formats sizes the way the processor does, and renders nothing for an unparseable one', () => {
    expect(ReferenceRenderer.humanSize('900')).toBe('900 B')
    expect(ReferenceRenderer.humanSize('1536')).toBe('1.5 KB')
    expect(ReferenceRenderer.humanSize('421888')).toBe('412 KB')
    expect(ReferenceRenderer.humanSize('5242880')).toBe('5.0 MB')
    expect(ReferenceRenderer.humanSize('')).toBe('')
    expect(ReferenceRenderer.humanSize('later')).toBe('')
    expect(ReferenceRenderer.humanSize('-1')).toBe('')
  })
})

describe('ReferenceRenderer — dangling is a normal state', () => {
  const DANGLING = {
    ...CITES,
    status: 'COMPLETE',                            // NOT 'ERROR' — the resolve completed
    error: 'nothing answers for sieve://9f2b any more', // and found nothing
  }

  it('greys a COMPLETE block carrying an error, KEEPING the face it cached', () => {
    const { dom } = mount(DANGLING)
    expect(chipOf(dom).className).toContain('sieve-reference-chip--missing')
    // Still identifiable, still addressed: a reference whose target is gone
    // still says what it pointed at.
    expect(partOf(dom, 'label')?.textContent).toBe('Auth Design')
    expect(chipOf(dom).getAttribute('data-uri')).toBe('sieve://9f2b')
    expect(chipOf(dom).getAttribute('title')).toBe(DANGLING.error)
  })

  it('does not grey a COMPLETE block with no error — the ordinary case', () => {
    expect(chipOf(mount(CITES).dom).className).toBe('sieve-reference-chip')
  })

  it('greys a genuinely FAILED job too — one predicate, because neither can be opened', () => {
    const { dom } = mount({ ...HELD, status: 'ERROR', error: 'reference: read swagger.yml: no such asset' })
    expect(chipOf(dom).className).toContain('sieve-reference-chip--missing')
    expect(partOf(dom, 'label')?.textContent).toBe('swagger.yml')
  })

  it('dims while the job is still in flight', () => {
    const { dom } = mount({ id: 'ref-9', uri: 'sieve://9f2b', status: 'PENDING', createdAt: new Date().toISOString() })
    expect(dom.className).toContain('reference-block--pending')
    expect(mount(CITES).dom.className).not.toContain('reference-block--pending')
  })
})

describe('ReferenceRenderer — the chevron reads the asset in place', () => {
  it('offers no chevron when there is nothing to reveal', () => {
    const { dom } = mount(withFace(CITES, { summary: '' }))
    expect(chevronOf(dom)).toBe(null)
    expect(summaryOf(dom).className).not.toContain('--shown')
  })

  it('reveals the summary on the chip, not in a header bar', () => {
    const { dom, renderer } = mount(CITES)
    const chevron = chevronOf(dom)
    expect(chevron).not.toBe(null)
    // ON the chip: a flex child of it, so the two hover as one object.
    expect(chevron?.parentElement?.className).toContain('sieve-reference-chip')
    expect(summaryOf(dom).textContent).toBe(CITES.cache.summary)
    expect(summaryOf(dom).className).not.toContain('--shown')

    chevron?.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }))
    expect(renderer.expanded).toBe(true)
    expect(summaryOf(dom).className).toContain('reference-block__summary--shown')
    expect(chevronOf(dom)?.getAttribute('aria-expanded')).toBe('true')

    chevronOf(dom)?.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }))
    expect(renderer.expanded).toBe(false)
    expect(summaryOf(dom).className).not.toContain('--shown')
  })

  it('keeps the disclosure open across a render-back, and re-fills the revealed text', () => {
    const { dom, renderer } = mount(CITES)
    renderer.toggleSummary(true)
    renderer.update(blk(withFace(CITES, { summary: 'Rewritten by the resolve' })))
    expect(renderer.expanded).toBe(true)
    expect(summaryOf(dom).textContent).toBe('Rewritten by the resolve')
    expect(summaryOf(dom).className).toContain('--shown')
  })

  it('cannot be expanded into nothing', () => {
    const { renderer, dom } = mount(withFace(CITES, { summary: '' }))
    expect(renderer.toggleSummary(true)).toBe(false)
    expect(summaryOf(dom).className).not.toContain('--shown')
  })
})

describe('ReferenceRenderer — double click opens, and names no mechanism', () => {
  it('reports the COORDINATE for a block that points', () => {
    const { dom, renderer } = mount(CITES)
    /** @type {any[]} */ const seen = []
    renderer.onOpen((t) => seen.push(t))
    dblclick(chipOf(dom))
    expect(seen).toEqual([{ uri: 'sieve://9f2b', title: 'Auth Design', held: false, file: false }])
  })

  it('reports the ASSET for a block that holds — no URL, no path, no file manager', () => {
    const { dom, renderer } = mount(HELD)
    /** @type {any[]} */ const seen = []
    renderer.onOpen((t) => seen.push(t))
    dblclick(chipOf(dom))
    expect(seen).toEqual([{ uri: 'sieve://doc-1/swagger.yml', title: 'swagger.yml', held: true, file: true }])
  })

  it('targetFor: held and file are read from the FACE (its mime), never a separate attr', () => {
    expect(ReferenceRenderer.targetFor(HELD)).toEqual({ uri: 'sieve://doc-1/swagger.yml', title: 'swagger.yml', held: true, file: true })
    expect(ReferenceRenderer.targetFor(CITES)).toEqual({ uri: 'sieve://9f2b', title: 'Auth Design', held: false, file: false })
    // A pointer at an asset holds nothing, yet names a file: it opens as one.
    expect(ReferenceRenderer.targetFor(withFace(CITES, { mime: 'sieve/asset' }))).toEqual({ uri: 'sieve://9f2b', title: 'Auth Design', held: false, file: true })
    expect(ReferenceRenderer.targetFor({})).toBe(null)
  })

  it('does NOT fire on a single click — selecting the block is the shared policy’s', () => {
    const { dom, renderer } = mount(CITES)
    let fired = 0
    renderer.onOpen(() => { fired++ })
    chipOf(dom).dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }))
    expect(fired).toBe(0)
  })

  it('does NOT fire from the chevron — reading in place is not opening', () => {
    const { dom, renderer } = mount(CITES)
    let fired = 0
    renderer.onOpen(() => { fired++ })
    const chevron = chevronOf(dom)
    if (chevron) dblclick(chevron)
    expect(fired).toBe(0)
  })

  it('does nothing at all for a block that addresses nothing', () => {
    const { dom, renderer } = mount({ id: 'ref-3', status: 'COMPLETE' })
    let fired = 0
    renderer.onOpen(() => { fired++ })
    dblclick(chipOf(dom))
    expect(fired).toBe(0)
  })

  it('unsubscribes cleanly, and survives a listener that throws', () => {
    const { dom, renderer } = mount(CITES)
    let good = 0
    const off = renderer.onOpen(() => { throw new Error('boom') })
    renderer.onOpen(() => { good++ })
    dblclick(chipOf(dom))
    expect(good).toBe(1)
    off()
    dblclick(chipOf(dom))
    expect(good).toBe(2)
  })

  it('copies the address, or the filename when it holds one', () => {
    expect(new ReferenceRenderer(blk(CITES)).copyText()).toBe('sieve://9f2b')
    expect(new ReferenceRenderer(blk(HELD)).copyText()).toBe('swagger.yml')
    expect(new ReferenceRenderer(blk({})).copyText()).toBe('')
  })
})

describe('ReferenceRenderer — drawn as a quote', () => {
  /** A target reference drawn as a quote, its quoted text in the cache. */
  const QUOTE = {
    id: 'ref-3', uri: 'sieve://0198c1a0-0000-7000-8000-0000000000c1/0198c1a0-0000-7000-8000-0000000000e1',
    rel: 'target', displayAs: ReferenceRenderer.DisplayAs.QUOTE,
    cache: { [ReferenceRenderer.QUOTE_KEY]: 'look:\n```go\nx := 1' },
    status: 'COMPLETE', error: '', createdAt: '2026-08-19T10:00:00Z',
  }
  const quoteOf = (/** @type {HTMLElement} */ dom) => /** @type {HTMLElement|null} */ (dom.querySelector('.reference-block__quote'))

  it('draws a blockquote of the quoted text as plain text, a fence included, and no chip', () => {
    const { dom } = mount(QUOTE)
    const quote = /** @type {HTMLElement} */ (quoteOf(dom))
    expect(quote.tagName).toBe('BLOCKQUOTE')
    expect(quote.textContent).toBe('look:\n```go\nx := 1')
    expect(quote.children.length).toBe(0)
    expect(chipOf(dom)).toBeNull()
    expect(chevronOf(dom)).toBeNull()
    expect(dom.classList.contains('reference-block--quote')).toBe(true)
  })

  it.each([
    ['its target has no cached title', {}, 'Quoted'],
    ['its target has a cached title', { title: 'Why does it panic?' }, 'Quoted from Why does it panic?'],
  ])('says where it is from in its tooltip alone when %s', (_name, face, said) => {
    const { dom } = mount(withFace(QUOTE, face))
    expect(quoteOf(dom)?.title).toBe(said)
    expect(dom.textContent).not.toContain('Quoted')
  })

  it.each([
    ['no displayAs', { displayAs: undefined }],
    ['a displayAs it does not know', { displayAs: 'card' }],
    ['an empty displayAs', { displayAs: '' }],
  ])('a reference with %s draws its chip, whatever its cache holds', (_name, patch) => {
    const { dom } = mount({ ...QUOTE, ...patch })
    expect(quoteOf(dom)).toBeNull()
    expect(chipOf(dom)).not.toBeNull()
    expect(dom.classList.contains('reference-block--quote')).toBe(false)
  })

  it('a render-back moves the block between its two faces', () => {
    const { renderer, dom } = mount(QUOTE)
    renderer.update(blk({ ...QUOTE, displayAs: '' }))
    expect([!!quoteOf(dom), !!chipOf(dom)]).toEqual([false, true])
    renderer.update(blk(QUOTE))
    expect([!!quoteOf(dom), !!chipOf(dom)]).toEqual([true, false])
  })

  it('double click opens what it quotes, as any reference does, seeking there the text it quotes', () => {
    const { renderer, dom } = mount(QUOTE)
    /** @type {any[]} */ const opened = []
    renderer.onOpen((target) => opened.push(target))
    dblclick(/** @type {HTMLElement} */ (quoteOf(dom)))
    expect(opened).toEqual([{ uri: QUOTE.uri, title: QUOTE.uri, held: false, file: false, seek: 'look:\n```go\nx := 1' }])
  })

  it.each([
    ['drawn as a quote: the text it quotes', QUOTE, 'look:\n```go\nx := 1'],
    ['not drawn as one: nothing, whatever its cache holds', { ...QUOTE, displayAs: '' }, undefined],
    ['drawn as a quote of blank text: nothing', withFace(QUOTE, { [ReferenceRenderer.QUOTE_KEY]: '  ' }), undefined],
  ])('targetFor a reference %s is what it seeks', (_name, payload, seek) => {
    const target = /** @type {import('../src/static/renderers/reference-renderer.js').ReferenceTarget} */ (ReferenceRenderer.targetFor(payload))
    expect(target.uri).toBe(QUOTE.uri)
    expect(target.seek).toBe(seek)
    expect('seek' in target).toBe(seek !== undefined)
  })

  it('reads its quote only when drawn as one', () => {
    expect(ReferenceRenderer.quoteOf(QUOTE)).toBe('look:\n```go\nx := 1')
    expect(ReferenceRenderer.quoteOf({ ...QUOTE, displayAs: '' })).toBe('')
  })
})

describe('ReferenceRenderer — drawn as a picture (#297)', () => {
  const SHOT = {
    id: 'ref-4', uri: 'sieve://0198c1a0-0000-7000-8000-0000000000c1/pasted.png',
    rel: 'attach', displayAs: ReferenceRenderer.DisplayAs.PICTURE,
    cache: { title: 'pasted.png', mime: 'image/png', target: 'asset', bytes: '70' },
    status: 'COMPLETE', error: '', createdAt: '2026-08-19T10:00:00Z',
  }
  const pictureOf = (/** @type {HTMLElement} */ dom) => /** @type {HTMLImageElement|null} */ (dom.querySelector('.reference-block__line > .image-block img'))

  it('draws the image it holds as a read-only smart-image, named by its title, and no chip', () => {
    const { dom } = mount(SHOT)
    const img = /** @type {HTMLImageElement} */ (pictureOf(dom))
    expect(img.getAttribute('src')).toBe(ReferenceRenderer.imageUrlFor(SHOT))
    expect(img.alt).toBe('pasted.png')
    expect(dom.querySelector('.image-resizer')).toBeNull()
    expect(chipOf(dom)).toBeNull()
    expect(dom.classList.contains('reference-block--picture')).toBe(true)
  })

  it('draws no status on it, since no job ever describes a picture it holds', () => {
    const badge = /** @type {HTMLElement} */ (mount({ ...SHOT, status: '', createdAt: '' }).dom.querySelector('.smart-image-status'))
    expect(badge.textContent).toBe('')
    expect(badge.classList.contains('smart-image-status--error')).toBe(false)
  })

  it.each([
    ['sizes it from its cached width and height', withFace(SHOT, { width: '640', height: '480' }), { src: SHOT.uri, alt: 'pasted.png', status: StatusBadge.NO_JOB, width: '640', height: '480' }, '640px'],
    ['leaves it unsized without them', SHOT, { src: SHOT.uri, alt: 'pasted.png', status: StatusBadge.NO_JOB }, ''],
  ])('%s', (_name, payload, attrs, width) => {
    expect(ReferenceRenderer.pictureOf(payload)).toEqual(attrs)
    expect(/** @type {HTMLImageElement} */ (pictureOf(mount(payload).dom)).style.width).toBe(width)
  })

  it.each([
    ['not drawn as one', { ...SHOT, displayAs: '' }],
    ['drawn as one but holding no image', withFace(SHOT, { mime: 'application/pdf' })],
  ])('a reference %s is its chip', (_name, payload) => {
    const { dom } = mount(payload)
    expect([!!pictureOf(dom), !!chipOf(dom)]).toEqual([false, true])
  })
})

describe('ReferenceRenderer — the stylesheet', () => {
  // No clearing here: the registry's register-once set is a module singleton, so
  // emptying document.adoptedStyleSheets would prove nothing (the second
  // register is a no-op by design). Counting the sheets that survive every
  // instance built by this whole file is the property that matters.
  it('registers exactly once however many instances are built', () => {
    new ReferenceRenderer(blk(CITES))
    new ReferenceRenderer(blk(HELD))
    new ReferenceRenderer(blk({}))
    const mine = document.adoptedStyleSheets.filter((sheet) =>
      Array.from(sheet.cssRules).some((rule) => rule.cssText.indexOf('.reference-block') === 0))
    expect(mine.length).toBe(1)
  })

  it('names no colour of its own — every one is a --theme-*/--chip-* token', () => {
    const css = ReferenceRenderer.styles
    expect(css).not.toMatch(/#[0-9a-fA-F]{3,8}\b/)
    expect(css).not.toMatch(/\brgba?\(/)
    expect(css).toContain('var(--theme-fg2)')
    expect(css).toContain('var(--chip-accent)')
  })

  it('shrink-wraps rather than filling the line, and lifts the footer chip’s clamp', () => {
    const css = ReferenceRenderer.styles
    expect(css).toContain('width: max-content')
    // `max-width: 100%` is the text column's bound and is fine; a bare
    // `width: 100%` would be the card behaviour this kind refuses.
    expect(css).not.toMatch(/(^|[^-])width: 100%/m)
    // The clamp is the ROW's to set: saying nothing here is what lets the block's
    // chip carry a full title, bounded only by the text column.
    expect(css).not.toContain('--chip-max-width')
  })

  it('flips the chevron by swapping its glyph — no transform inside a contentEditable', () => {
    expect(ReferenceRenderer.styles).not.toContain('transform')
  })
})
