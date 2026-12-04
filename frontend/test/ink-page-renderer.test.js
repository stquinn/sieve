// @ts-check
// InkPageRenderer: one page of a Digital Note, as its ink or its transcript.

import { describe, it, expect, vi } from 'vitest'
import { InkPageRenderer } from '../src/static/renderers/ink-page-renderer.js'
import { getBlockRenderer } from '../src/static/renderers/block-renderers.js'
import { SieveBlock } from '../src/static/contract/sieve-block.js'
import { DrawnBlocks } from '../src/static/renderers/drawn-blocks.js'
import { documentAssetUrl } from '../src/static/renderers/asset-urls.js'

const DOC = '0198a1b2-0000-7000-8000-000000000001'
const PAGE = '0198a1b2-0000-7000-8000-0000000000aa'
const W = InkPageRenderer.Words

/** A page's wire shape: every key present, empty when the page has none.
 *  @param {Record<string, any>} [over] */
function page(over = {}) {
  return new SieveBlock('ink-page', {
    id: PAGE, name: '', image: `sieve://${DOC}/page-${PAGE}.png`, transcript: [],
    transcript_key: '', status: 'COMPLETE', error: '', ...over,
  })
}

const TRANSCRIBED = { transcript: [{ kind: 'prose', attrs: { id: 't1', content: 'Buy milk' } }], transcript_key: 'k1', status: 'COMPLETE' }

/** @param {SieveBlock} block @param {{readOnly?: boolean, drawnBlocks?: DrawnBlocks}} [options] */
function mount(block, options = {}) {
  const provider = { getUuid: () => DOC, requestRetry: vi.fn(), requestSetBlock: vi.fn(), flush: vi.fn() }
  const renderer = new InkPageRenderer(block, /** @type {any} */ (provider), undefined, options)
  const dom = renderer.render()
  const q = (/** @type {string} */ sel) => /** @type {HTMLElement} */ (dom.querySelector(sel))
  return {
    renderer, provider, dom,
    ink: () => q('.ink-page-block__ink'),
    image: () => /** @type {HTMLImageElement} */ (q('.ink-page-block__image')),
    transcript: () => q('.ink-transcript'),
    notice: () => q('.ink-transcript__notice'),
    transcribe: () => /** @type {HTMLButtonElement} */ (q('[data-ink-action="transcribe"]')),
    newDocument: () => /** @type {HTMLButtonElement} */ (q('[data-ink-action="new-document"]')),
    status: () => q('.action-status'),
  }
}

describe('InkPageRenderer', () => {
  it('is the ink-page kind\'s renderer', () => {
    expect(getBlockRenderer('ink-page')).toBe(InkPageRenderer)
  })

  it('shows one mode and hides the other', () => {
    const m = mount(page(TRANSCRIBED))
    expect(m.renderer.mode).toBe(InkPageRenderer.MODE.INK)
    expect([m.ink().hidden, m.transcript().hidden]).toEqual([false, true])
    m.renderer.setMode(InkPageRenderer.MODE.TRANSCRIPT)
    expect([m.ink().hidden, m.transcript().hidden]).toEqual([true, false])
    expect(m.dom.textContent).toContain('Buy milk')
    m.renderer.setMode(InkPageRenderer.MODE.INK)
    expect([m.ink().hidden, m.transcript().hidden]).toEqual([false, true])
  })

  it('shows the page\'s image while nothing is hosted, and the hosted element through an update', () => {
    const m = mount(page())
    expect(m.image().hidden).toBe(false)
    expect(m.image().getAttribute('src')).toBe(documentAssetUrl(DOC, `sieve://${DOC}/page-${PAGE}.png`))
    const sheet = document.createElement('div')
    m.renderer.hostInk(sheet)
    expect(sheet.parentElement).toBe(m.ink())
    expect(m.image().hidden).toBe(true)
    m.renderer.update(page(TRANSCRIBED))
    expect(sheet.parentElement).toBe(m.ink())
    expect(m.image().hidden).toBe(true)
  })

  it.each([
    ['never transcribed', {}, '', W.INVITE, 'Transcribe this page', false],
    ['with no status', { status: undefined }, '', W.INVITE, 'Transcribe this page', false],
    ['waiting, never transcribed', { status: 'PENDING' }, '', W.INVITE, 'Transcribe this page', false],
    ['being transcribed', { status: 'DISPATCHED' }, 'running', '', '', false],
    ['failed', { status: 'ERROR', error: 'The model failed.' }, 'failed', 'The model failed.', 'Try again', false],
    ['timed out', { status: 'TIMEOUT', error: 'cli timeout after 60 seconds' }, 'failed', 'cli timeout after 60 seconds', 'Try again', false],
    ['changed since', { ...TRANSCRIBED, status: 'PENDING' }, 'stale', W.STALE, 'Transcribe again', false],
    ['ready', TRANSCRIBED, 'ready', '', '', true],
  ])('says what a page %s says', (_name, attrs, status, notice, transcribe, offered) => {
    const m = mount(page(attrs))
    m.renderer.onNewDocument = () => Promise.resolve()
    expect(m.renderer.status).toBe(status)
    expect(m.notice().hidden ? '' : m.notice().textContent).toBe(notice)
    expect(m.transcribe().hidden ? '' : m.transcribe().textContent).toBe(transcribe)
    expect(m.newDocument().hidden).toBe(!offered)
    expect(m.status().textContent).toBe(status === 'running' ? W.RUNNING : '')
  })

  it('redraws its status when the page is updated, and clears a status that went back to empty', () => {
    const m = mount(page({ status: 'ERROR', error: 'boom' }))
    m.renderer.update(page({ status: 'DISPATCHED' }))
    expect(m.status().textContent).toBe(W.RUNNING)
    expect(m.notice().hidden).toBe(true)
    m.renderer.update(page(TRANSCRIBED))
    expect(m.status().textContent).toBe('')
    expect(m.dom.textContent).toContain('Buy milk')
  })

  it('asks its provider to retry the page when Transcribe is pressed', () => {
    const m = mount(page())
    m.transcribe().click()
    expect(m.provider.requestRetry).toHaveBeenCalledWith(PAGE)
  })

  it('read-only, offers no Transcribe, asks nothing, and says only that a page has no transcript', () => {
    const m = mount(page(), { readOnly: true })
    expect(m.transcribe().hidden).toBe(true)
    expect(m.notice().textContent).toBe(W.NONE)
    m.renderer.retry()
    expect(m.provider.requestRetry).not.toHaveBeenCalled()
  })

  it('draws New document only when the host set it, and says when one could not be made', async () => {
    const m = mount(page(TRANSCRIBED))
    expect(m.newDocument().hidden).toBe(true)
    const make = vi.fn(() => Promise.reject(new Error('no')))
    m.renderer.onNewDocument = make
    expect(m.newDocument().hidden).toBe(false)
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    await m.renderer.newDocument()
    warn.mockRestore()
    expect(make).toHaveBeenCalledOnce()
    expect(m.status().textContent).toBe(W.NOT_MADE)
  })

  it('puts a transcript\'s blocks in the DrawnBlocks it was given, and takes them out when destroyed', () => {
    const drawnBlocks = new DrawnBlocks()
    const m = mount(page(TRANSCRIBED), { drawnBlocks })
    expect(drawnBlocks.of('t1')).not.toBeNull()
    expect(drawnBlocks.of(PAGE)).toBe(m.renderer)
    m.renderer.destroy()
    expect(drawnBlocks.of('t1')).toBeNull()
  })
})
