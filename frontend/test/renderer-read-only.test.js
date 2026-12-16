// @ts-check
// READ-ONLY — the framework flag a renderer honours when it is drawing a RECORD
// rather than a live block: full anatomy, normal chrome, no editing or mutating
// affordance. The base makes every outbound verb inert but the retry of a block
// told `runsJob`, through its LensHost's editor; each kind below disables the
// affordance that would have fired one. A record view told `runsJob` offers Retry
// on a failed block.

import { describe, it, expect, beforeAll, afterAll, beforeEach, afterEach, vi } from 'vitest'
import MarkdownIt from 'markdown-it'
import { CodeRenderer } from '../src/static/renderers/code-renderer.js'
import { LogRenderer } from '../src/static/renderers/log-renderer.js'
import { DiagramRenderer } from '../src/static/renderers/diagram-renderer.js'
import { ProseRenderer } from '../src/static/renderers/prose-renderer.js'
import { WebClipRenderer } from '../src/static/renderers/web-clip-renderer.js'
import { SmartImageRenderer } from '../src/static/renderers/smart-image-renderer.js'
import { InkPageRenderer } from '../src/static/renderers/ink-page-renderer.js'
import { SieveBlock } from '../src/static/contract/sieve-block.js'
import { BlockRecordView } from '../src/static/renderers/block-record-view.js'
import '../src/static/renderers/block-renderers.js'
import { documentAssetUrl } from '../src/static/renderers/asset-urls.js'
import { closeLightbox } from '../src/static/ui/media-lightbox.js'
import { getStroke } from 'perfect-freehand'
import { FakeLensHost } from './helpers/fake-lens-host.js'
import { FakeInkProvider, exportPage, inkPagesOver, noteAttrs, pen, settle, strokeEls } from './helpers/ink-lens-rig.js'

/** A provider that records every outbound verb it is asked to perform. */
function spyProvider() {
  return { getUuid() { return 'c' } }
}

/** What a renderer under `host` sent through its editor's ApplyOp. @param {FakeLensHost} host */
const applied = (host) => host.editor.ApplyOp.mock.calls

// A render-mode diagram injects a real <script src> when window.mermaid is
// absent, and happy-dom fetches it synchronously against no server.
function installMermaidStub() {
  /** @type {any} */ (window).mermaid = {
    initialize() {},
    render() { return Promise.resolve({ svg: '<svg xmlns="http://www.w3.org/2000/svg"></svg>' }) },
  }
}

const READ_ONLY = { readOnly: true }

describe('BlockRenderer — the read-only flag', () => {
  beforeAll(() => { Object.assign(/** @type {any} */ (globalThis).TipTap, { MarkdownIt }); installMermaidStub() })
  afterAll(() => { delete /** @type {any} */ (globalThis).TipTap.MarkdownIt })
  afterEach(() => { document.body.innerHTML = '' })

  it('is off by default and reported as it was given', () => {
    expect(new ProseRenderer(new SieveBlock('prose', {})).readOnly).toBe(false)
    expect(new ProseRenderer(new SieveBlock('prose', {}), null, undefined, READ_ONLY).readOnly).toBe(true)
  })

  it('makes EVERY outbound verb inert, whatever the kind asks', () => {
    const live = spyProvider()
    const liveHost = new FakeLensHost()
    const liveR = new LogRenderer(new SieveBlock('log', { id: 'b1', source: 'a' }), /** @type {any} */ (live), undefined, { lensHost: liveHost })
    liveR.render()
    liveR.toggleNoise(); liveR.setFilter('x'); liveR.retry(); liveR.setContent('y')
    expect([applied(liveHost).length, liveHost.editor?.RetryBlockJob.mock.calls]).toEqual([3, [['c', 'b1']]])

    const record = spyProvider()
    const recordHost = new FakeLensHost()
    const recordR = new LogRenderer(new SieveBlock('log', { id: 'b1', source: 'a' }), /** @type {any} */ (record), undefined, { readOnly: true, lensHost: recordHost })
    recordR.render()
    recordR.toggleNoise(); recordR.setFilter('x'); recordR.retry(); recordR.setContent('y')
    expect([applied(recordHost), recordHost.editor?.RetryBlockJob.mock.calls, recordR.canRetry, recordR.canStop]).toEqual([[], [], false, false])
  })

  it.each([
    ['drawn from no container', null, {}],
    ['under a host with no editor', spyProvider(), { editor: false }],
    ['under a host whose editor runs no job, as a draft\'s is', spyProvider(), { editor: { ApplyOp: () => Promise.resolve() } }],
  ])('a renderer %s has no job: it cannot retry or stop, and its retry reaches nothing', (_name, provider, host) => {
    const bare = new LogRenderer(new SieveBlock('log', { id: 'b1', source: 'a', status: 'ERROR' }), /** @type {any} */ (provider), undefined, { lensHost: new FakeLensHost(host) })
    expect([bare.job, bare.canRetry, bare.canStop]).toEqual([null, false, false])
    expect(() => bare.retry()).not.toThrow()
  })

  it('a read-only renderer told runsJob runs its job through the host\'s editor, naming its container and own block, and nothing else goes out', () => {
    const record = spyProvider()
    const host = new FakeLensHost()
    const r = new LogRenderer(new SieveBlock('log', { id: 'child-1', source: 'a' }), /** @type {any} */ (record), undefined, { readOnly: true, runsJob: true, lensHost: host })
    r.render()
    r.toggleNoise(); r.setFilter('x'); r.setContent('y'); r.retry()
    expect([r.canRetry, r.canStop, host.editor?.RetryBlockJob.mock.calls, applied(host)]).toEqual([true, false, [['c', 'child-1']], []])
  })
})

describe('BlockRecordView — Retry on a failed block, told runsJob', () => {
  beforeAll(() => { Object.assign(/** @type {any} */ (globalThis).TipTap, { MarkdownIt }); installMermaidStub() })
  afterAll(() => { delete /** @type {any} */ (globalThis).TipTap.MarkdownIt })
  afterEach(() => { document.body.innerHTML = '' })

  /** Draws `kind` of `attrs` in container 'c', placed in the page.
   *  @param {string} kind @param {Record<string, any>} attrs @param {FakeLensHost} [host]
   *  @param {boolean} [runsJob] */
  function drawn(kind, attrs, host = new FakeLensHost(), runsJob = true) {
    const view = new BlockRecordView('c', { runsJob, lensHost: host })
    const dom = /** @type {HTMLElement} */ (view.draw(kind, attrs))
    document.body.appendChild(dom)
    return dom
  }

  /** @param {Element} dom @returns {Element[]} every Retry the block shows */
  const retries = (dom) => Array.from(dom.querySelectorAll('.block-retry__button, .web-clip-block__retry'))

  it.each([
    ['ERROR', 1, 'This block failed.'],
    ['TIMEOUT', 1, 'This block timed out.'],
    ['STOPPED', 1, 'This block was stopped.'],
    ['COMPLETE', 0, undefined],
    ['PENDING', 0, undefined],
  ])('a %s block shows %i Retry', (status, count, said) => {
    const dom = drawn('code', { id: 'child-1', language: 'go', source: 'x := 1', status })
    expect(retries(dom).length).toBe(count)
    expect(dom.querySelector('.block-retry__text')?.textContent).toBe(said)
  })

  it('pressing Retry runs the block\'s own job in its container, and the control carries no identity', () => {
    const host = new FakeLensHost()
    const dom = drawn('code', { id: 'child-1', language: 'go', source: 'x := 1', status: 'ERROR' }, host)
    const control = /** @type {HTMLElement} */ (dom.querySelector('.block-retry'))
    const button = /** @type {HTMLButtonElement} */ (control.querySelector('button'))
    button.click()
    expect(host.editor?.RetryBlockJob.mock.calls).toEqual([['c', 'child-1']])
    expect(control.querySelectorAll('[data-id], [data-block-id]').length + (control.hasAttribute('data-id') ? 1 : 0)).toBe(0)
  })

  it.each([
    ['not told runsJob', new FakeLensHost(), false],
    ['under a host with no editor', new FakeLensHost({ editor: false }), true],
  ])('a view %s offers no Retry, however the block failed', (_name, host, runsJob) => {
    expect(retries(drawn('code', { id: 'child-1', language: 'go', source: 'x := 1', status: 'ERROR' }, host, runsJob)).length).toBe(0)
  })

  it('a failed web clip shows its own Retry and no second one, which runs its job', () => {
    const host = new FakeLensHost()
    const dom = drawn('web-clip', { id: 'clip-1', source: 'https://go.dev', status: 'ERROR', error: 'boom' }, host)
    expect(retries(dom).map((b) => b.className)).toEqual(['web-clip-block__retry'])
    const own = /** @type {HTMLButtonElement} */ (dom.querySelector('.web-clip-block__retry'))
    own.click()
    expect(host.editor?.RetryBlockJob.mock.calls).toEqual([['c', 'clip-1']])
  })
})

describe('the kinds that honour it', () => {
  beforeAll(() => { Object.assign(/** @type {any} */ (globalThis).TipTap, { MarkdownIt }); installMermaidStub() })
  afterAll(() => { delete /** @type {any} */ (globalThis).TipTap.MarkdownIt })
  afterEach(() => { document.body.innerHTML = '' })

  it('diagram: no EDIT toggle, no engine picker and no title field — a record is the rendered diagram', () => {
    const attrs = { id: 'd1', diagramType: 'mermaid', mode: 'edit', source: 'graph TD; a-->b', title: 'Request flow' }
    const live = new DiagramRenderer(new SieveBlock('diagram', attrs)).render()
    expect(live.querySelector('.sieve-block__toggle')).toBeTruthy()
    expect(live.querySelector('select.diagram-block__engine')).toBeTruthy()

    const record = new DiagramRenderer(new SieveBlock('diagram', attrs), null, undefined, READ_ONLY).render()
    expect(record.querySelector('.sieve-block__toggle')).toBeNull()
    expect(record.querySelector('select.diagram-block__engine')).toBeNull()
    // mode:'edit' on the block, RENDERED all the same — the record shows the
    // diagram, never the source surface it was last left on.
    expect(record.querySelector('input.diagram-block__title-input')).toBeNull()
    expect(record.querySelector('.diagram-block__engine-wrap')).toBeNull()
    expect(record.querySelector('.sieve-block__badge')).toBeNull()
    expect(record.querySelector('.diagram-block__title')?.textContent).toBe('Request flow')
  })

  it('code: the language badge stays, the title renders as plain text, and the text surface stops accepting edits', () => {
    const attrs = { id: 'c1', language: 'go', source: 'func f() {}', title: 'main.go' }
    const live = new CodeRenderer(new SieveBlock('code', attrs)).render()
    expect(/** @type {HTMLElement} */ (live.querySelector('pre')).getAttribute('contenteditable')).toBeNull()
    expect(live.querySelector('input.code-block__title-input')).toBeTruthy()

    const record = new CodeRenderer(new SieveBlock('code', attrs), null, undefined, READ_ONLY).render()
    expect(record.querySelector('.sieve-block__badge')?.textContent).toBe('go')
    expect(record.querySelector('.code-block__title')?.textContent).toBe('main.go')
    expect(record.querySelector('input.code-block__title-input')).toBeNull()
    const pre = /** @type {HTMLElement} */ (record.querySelector('pre'))
    expect(pre.getAttribute('contenteditable')).toBe('false')
    expect(pre.style.pointerEvents).toBe('none')

    const untitled = new CodeRenderer(new SieveBlock('code', { id: 'c2', language: 'go', source: 'func f() {}', title: '   ' }), null, undefined, READ_ONLY).render()
    expect(untitled.querySelector('.sieve-block__badge')?.textContent).toBe('go')
    expect(untitled.querySelector('.code-block__title')).toBeNull()
    expect(untitled.querySelector('input.code-block__title-input')).toBeNull()
  })

  it('log: the bar keeps what it SAYS and loses what it DOES', () => {
    const attrs = { id: 'l1', source: 'WARN a', logFormatName: 'syslog' }
    const live = new LogRenderer(new SieveBlock('log', attrs)).render()
    expect(live.querySelectorAll('button').length).toBeGreaterThan(0)

    const record = new LogRenderer(new SieveBlock('log', attrs), null, undefined, READ_ONLY).render()
    expect(record.querySelector('.sieve-block__badge')?.textContent).toBe('Log')
    expect(record.textContent).toContain('Format: syslog')     // a fact about the log
    // The raw/explore toggle is the one control that changes the BLOCK.
    expect(record.querySelector('.log-block__toggle')).toBeNull()
  })

  it('web clip: a failed, timed-out or interrupted clip says so, and offers no Retry read-only', () => {
    const stale = new Date(Date.now() - 10 * 60 * 1000).toISOString()
    for (const attrs of [
      { status: 'ERROR', error: 'the page did not load' },
      { status: 'TIMEOUT' },
      { status: 'DISPATCHED', jobDeadline: stale },
    ]) {
      const block = new SieveBlock('web-clip', Object.assign({ id: 'w1', source: 'https://go.dev' }, attrs))
      expect(new WebClipRenderer(block, /** @type {any} */ (spyProvider()), undefined, { lensHost: new FakeLensHost() }).render().querySelector('.web-clip-block__retry')).toBeTruthy()
      const record = new WebClipRenderer(block, null, undefined, READ_ONLY).render()
      expect(record.querySelector('.web-clip-block__label')?.textContent).toBeTruthy()
      expect(record.querySelector('.web-clip-block__retry')).toBeNull()
    }
  })

  it('smart image: the image, its status and its expand button stay, the resize handles go', () => {
    const block = new SieveBlock('smart-image', { id: 'i1', src: 'sieve://c/chart.png', width: '4', height: '3', status: 'COMPLETE' })
    expect(new SmartImageRenderer(block).render().querySelectorAll('.image-resizer').length).toBe(3)
    const record = new SmartImageRenderer(block, null, undefined, READ_ONLY).render()
    expect(record.querySelector('img')).toBeTruthy()
    expect(record.querySelector('.smart-image-status')).toBeTruthy()
    expect(record.querySelector('.sieve-block__expand-btn')).toBeTruthy()
    expect(record.querySelectorAll('.image-resizer').length).toBe(0)
  })

  it('ink page: drawn as a record from another container beside other blocks, it draws from that container, its toggle and expand stay live and Transcribe goes', async () => {
    const container = '0198c1a0-0000-7000-8000-0000000000c9'
    const image = `sieve://${container}/page.png`
    const svg = `sieve://${container}/transcript-b2-k-t2.svg`
    const fetched = vi.fn(() => Promise.resolve(new Response('<svg xmlns="http://www.w3.org/2000/svg"></svg>')))
    vi.stubGlobal('fetch', fetched)
    const column = document.createElement('div')
    document.body.appendChild(column)
    const views = [
      ['prose', { id: 'b1', content: 'Before the page' }],
      ['ink-page', { id: 'b2', name: 'Plans', image, transcript_key: 'k', status: 'PENDING', transcript: [
        { kind: 'prose', attrs: { id: 't1', content: 'Buy milk' } },
        { kind: 'diagram', attrs: { id: 't2', diagramType: 'plantuml', mode: 'render', source: 'A -> B', status: 'COMPLETE', svgAsset: svg } },
      ] }],
      ['diagram', { id: 'b3', diagramType: 'mermaid', mode: 'render', source: 'graph TD; a-->b' }],
    ].map(([kind, attrs]) => {
      const view = new BlockRecordView(container)
      column.appendChild(/** @type {HTMLElement} */ (view.draw(String(kind), /** @type {any} */ (attrs))))
      return view
    })
    try {
      const page = /** @type {HTMLElement} */ (column.querySelector('.ink-page-block'))
      const press = (/** @type {Element|null} */ el) => el?.dispatchEvent(new MouseEvent('mousedown', { button: 0, bubbles: true, cancelable: true }))
      expect(Array.from(column.children).map((c) => c.getAttribute('data-kind'))).toEqual(['prose', 'ink-page', 'diagram'])
      expect(page.querySelector('[data-ink-action="transcribe"]')?.hasAttribute('hidden')).toBe(true)
      expect(/** @type {HTMLImageElement} */ (page.querySelector('.ink-page__photo')).getAttribute('src')).toBe(documentAssetUrl(container, image))
      expect(fetched.mock.calls.map((c) => /** @type {any[]} */ (c)[0])).toEqual([documentAssetUrl(container, svg)])
      const transcript = /** @type {HTMLElement} */ (page.querySelector('.ink-transcript'))
      expect([transcript.hidden, views[1].renderer?.copyText()]).toEqual([false, 'Buy milk\n\n```plantuml\nA -> B\n```'])
      press(page.querySelector('.sieve-block__toggle-btn[data-value="ink"]'))
      expect(transcript.hidden).toBe(true)
      press(page.querySelector('.sieve-block__expand-btn'))
      expect(document.querySelector('.media-lightbox__content img')?.getAttribute('src')).toBe(documentAssetUrl(container, image))
      expect(column.querySelectorAll('.ink-page-block .sieve-block__toggle').length).toBe(1)
    } finally {
      closeLightbox()
      vi.unstubAllGlobals()
    }
  })

  it('ink page: a record naming its origin draws its notebook\'s ink through the port its view was handed, its zoom and expand live, and Transcribe stays gone', async () => {
    Object.assign(/** @type {any} */ (globalThis).TipTap, { getStroke })
    const notebook = new FakeInkProvider(noteAttrs(['np1']))
    notebook.answers.set('np1', { page: exportPage([pen('s1')]), seq: 10 })
    const view = new BlockRecordView('0198c1a0-0000-7000-8000-0000000000c9', { inkPages: inkPagesOver(notebook) })
    const page = /** @type {HTMLElement} */ (view.draw('ink-page', { id: 'b2', name: 'Plans', origin: /** @type {any} */ (notebook.getBlock('np1')).attrs.origin }))
    document.body.appendChild(page)
    await settle()
    expect([strokeEls(page, 's1').length, page.querySelector('[data-ink-action="transcribe"]')?.hasAttribute('hidden')]).toEqual([1, true])
    const press = (/** @type {string} */ sel) => page.querySelector(sel)?.dispatchEvent(new MouseEvent('mousedown', { button: 0, bubbles: true, cancelable: true }))
    press(`.ink-page-block__control[title="${InkPageRenderer.Words.ZOOM_IN}"]`)
    const record = /** @type {InkPageRenderer} */ (view.renderer)
    expect([record.scale, record.view]).toEqual([150, { scale: 150 }])
    try {
      press('.sieve-block__expand-btn')
      expect(strokeEls(/** @type {HTMLElement} */ (document.querySelector('.media-lightbox__content')), 's1')).toHaveLength(1)
    } finally {
      closeLightbox()
    }
    view.destroy()
    expect(notebook.feedListeners.size).toBe(0)
  })

  // A RECORD SHOWS WHAT PROCESSING ALREADY PRODUCED. `parsedAssetRef` is the
  // observable fact that the parse job ran (log_processor.go stamps it in the
  // job's Apply); the resolved url is whether this context can reach the result.
  describe('log: read-only honours the block\'s processed state', () => {
    const PARSED = {
      id: 'l2', source: '2026-08-27 11:04 WARN retry\n2026-08-27 11:05 ERROR gave up',
      parsedAssetRef: 'log-l2.json', resolvedAssetUrl: '/ui/assets/c/log-l2.json',
      status: 'COMPLETE',
    }
    /** @type {any} */ let realFetch
    /** @type {string[]} */ let fetched

    beforeEach(() => {
      fetched = []
      realFetch = globalThis.fetch
      globalThis.fetch = /** @type {any} */ ((url) => {
        fetched.push(String(url))
        return Promise.resolve({ json: () => Promise.resolve({ lines: [
          { lineNumber: '1', level: 'WARN', message: 'retry', raw: 'WARN retry', severity: 'warn' },
          { lineNumber: '2', level: 'ERROR', message: 'gave up', raw: 'ERROR gave up', severity: 'error' },
        ] }) })
      })
    })
    afterEach(() => { globalThis.fetch = realFetch })

    /** Drains the microtasks the asset load and its table render run on. */
    const settled = () => new Promise((r) => setTimeout(r, 0))

    it('renders the RICH view from the asset processing already produced', async () => {
      const host = new FakeLensHost()
      const renderer = new LogRenderer(new SieveBlock('log', PARSED), /** @type {any} */ (spyProvider()), undefined, { ...READ_ONLY, lensHost: host })
      const dom = renderer.render()
      await settled()

      expect(LogRenderer.recordMode(PARSED)).toBe('explore')
      expect(/** @type {HTMLElement} */ (dom.querySelector('.log-block__explore-area')).style.display).toBe('flex')
      expect(dom.querySelectorAll('.log-block__row').length).toBeGreaterThan(1)   // header + lines
      expect(dom.textContent).toContain('gave up')

      // It RESOLVED what existed and asked for nothing else: no job, no verb.
      expect(fetched).toEqual(['/ui/assets/c/log-l2.json'])
      expect(applied(host)).toEqual([])
      // The one control that changes the BLOCK is gone.
      expect(dom.querySelector('.log-block__toggle')).toBeNull()
    })

    // READ-ONLY FORBIDS MUTATION, NOT EXPLORATION. The filter and the column
    // buttons change how the log is READ, so a record keeps them live — and
    // holds what they say locally, because it has no block of its own to write.
    it('keeps its read affordances live, and writes none of them back', async () => {
      const host = new FakeLensHost()
      const renderer = new LogRenderer(new SieveBlock('log', PARSED), /** @type {any} */ (spyProvider()), undefined, { ...READ_ONLY, lensHost: host })
      const dom = renderer.render()
      document.body.appendChild(dom)
      await settled()

      const filter = /** @type {HTMLInputElement} */ (dom.querySelector('input'))
      expect(filter).toBeTruthy()
      expect(dom.querySelectorAll('.sieve-block__badge--clickable').length).toBeGreaterThan(0)  // column buttons
      const before = dom.querySelectorAll('.log-block__rows .log-block__row').length
      expect(before).toBe(2)

      filter.value = 'gave up'
      filter.dispatchEvent(new Event('input', { bubbles: true }))
      await settled()

      // The view MOVED — the filter is live, not decoration.
      const rows = Array.from(dom.querySelectorAll('.log-block__rows .log-block__row'))
      expect(rows.length).toBe(1)
      expect(rows[0].textContent).toContain('gave up')

      // A column button is live too.
      const col = /** @type {HTMLElement} */ (dom.querySelectorAll('.sieve-block__badge--clickable')[0])
      const label = col.textContent
      col.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }))
      await settled()
      expect(dom.querySelector('.log-block__row--header')?.textContent).not.toContain(String(label).toLowerCase())

      // And NOTHING was written: no verb out, and the block's own attrs are as
      // they were — the reading lives with the record, not the block.
      expect(applied(host)).toEqual([])
      expect(PARSED.filter).toBeUndefined()
      expect(PARSED.disabledCols).toBeUndefined()
    })

    it('falls back to RAW when nothing was ever produced, and fetches nothing', async () => {
      const bare = { id: 'l3', source: 'WARN a' }
      const host = new FakeLensHost()
      const dom = new LogRenderer(new SieveBlock('log', bare), /** @type {any} */ (spyProvider()), undefined, { ...READ_ONLY, lensHost: host }).render()
      await settled()

      expect(LogRenderer.recordMode(bare)).toBe('raw')
      expect(/** @type {HTMLElement} */ (dom.querySelector('.log-block__explore-area')).style.display).toBe('none')
      expect(fetched).toEqual([])
      expect(applied(host)).toEqual([])
    })

    it('a reference this context cannot resolve is not a rich view to show', async () => {
      const unresolvable = { id: 'l4', source: 'WARN a', parsedAssetRef: 'log-l4.json' }
      const dom = new LogRenderer(new SieveBlock('log', unresolvable), null, undefined, READ_ONLY).render()
      await settled()

      expect(LogRenderer.recordMode(unresolvable)).toBe('raw')
      expect(/** @type {HTMLElement} */ (dom.querySelector('.log-block__explore-area')).style.display).toBe('none')
      expect(fetched).toEqual([])

      // THE HEADER AGREES WITH THE BODY. Both read `mode` off the same view, so
      // a bar cannot offer EXPLORE controls over a body that fell back to raw —
      // a filter, and columns, for a table that is not there.
      expect(dom.querySelector('input')).toBeNull()
      const controls = Array.from(dom.querySelectorAll('.sieve-block__badge--clickable'))
      expect(controls.map((c) => c.textContent)).toEqual(['Toggle Noise'])   // the RAW view's own
    })
  })
})
