// @ts-check
// smart-image-renderer.test.js — DoD coverage for SmartImageRenderer (the
// 'smart-image' kind's look-and-feel class; NORMATIVE contract:
// docs/design/archive/specs/2026-07-21-block-renderer-contract.md). Bare-page
// protocol: render() alone yields the complete block. Scratch construction is
// (block) only; the resize tests construct LIVE instances over a provider rig.
import { describe, it, expect, beforeAll, afterAll, beforeEach, afterEach, vi } from 'vitest'
import { SmartImageRenderer } from '../src/static/renderers/smart-image-renderer.js'
import { SieveBlock } from '../src/static/contract/sieve-block.js'
import { getBlockKind } from '../src/static/renderers/block-kinds.js'
import { closeLightbox } from '../src/static/ui/media-lightbox.js'
import { providerRig, settle } from './helpers/service-rig.js'
import { FakeLensHost } from './helpers/fake-lens-host.js'

/** @param {object} payload */
function blk(payload) { return new SieveBlock('smart-image', payload) }

function clearInjectedStyles() {
  document.adoptedStyleSheets = []
  document.head.querySelectorAll('style[data-sieve-renderer]').forEach((el) => el.remove())
}

function installBareThemeVars() {
  const el = document.createElement('style')
  el.setAttribute('data-test-root-vars', '')
  el.textContent = `
    :root {
      --theme-bg: #1a1b26;
      --theme-bgDark: #16161e;
      --theme-text: #c0caf5;
      --theme-accentPrimary: #7aa2f7;
      --theme-accentRed: #f7768e;
      --theme-aiBlockBorder: rgba(122, 162, 247, 0.28);
    }
  `
  document.head.appendChild(el)
  return el
}

/** render() alone = the complete block. Pass a provider and its lens host for LIVE instances. */
function mount(payload, provider, lensHost) {
  const renderer = new SmartImageRenderer(blk(payload), provider || null, undefined, lensHost ? { lensHost } : undefined)
  const dom = renderer.render()
  return { renderer, dom }
}

/** The real host data plane holding the image `id`, and a lens host carrying its
 *  ordered editor; `patchesFor` answers the attrs patches the editor was asked to
 *  apply to a block, once they are made. */
function serviceWithBlock(id) {
  const { provider, services, bound } = providerRig({ blocks: [{ id, kind: 'smart-image' }] })
  const lensHost = new FakeLensHost({ editor: bound.editor })
  /** @param {string} blockId */
  const patchesFor = async (blockId) => {
    await settle()
    return services.editor.ApplyOp.mock.calls
      .map((c) => /** @type {any} */ (c[1]))
      .filter((op) => op.type === 'update-block' && op.blockId === blockId)
      .map((op) => op.attrs)
  }
  return { provider, lensHost, services, patchesFor }
}

describe('SmartImageRenderer (bare-page DoD)', () => {
  /** @type {HTMLStyleElement} */
  let rootVars

  beforeAll(() => { clearInjectedStyles() })
  beforeEach(() => { rootVars = installBareThemeVars() })
  afterEach(() => { closeLightbox(); rootVars.remove(); document.body.innerHTML = '' })

  it('registers its static styles exactly once across multiple instances (register-once contract)', () => {
    new SmartImageRenderer(blk({}))
    new SmartImageRenderer(blk({}))
    new SmartImageRenderer(blk({}))
    const matches = document.adoptedStyleSheets.filter((sheet) =>
      Array.from(sheet.cssRules).some((rule) => rule.cssText.indexOf('.node-image') === 0))
    expect(matches.length).toBe(1)
  })

  it('render() builds the image wrapper + three resize handles + hidden badge, styled purely from --theme-* vars', () => {
    const { dom } = mount({ id: 'im-a1b2', src: '/ui/assets/doc-uuid/pic.png', alt: 'a cat', status: 'COMPLETE' })
    document.body.appendChild(dom)

    expect(dom.className).toBe('image-block node-image sieve-typeset')
    expect(dom.getAttribute('data-id')).toBe('im-a1b2')
    const img = /** @type {HTMLImageElement} */ (dom.querySelector('img'))
    expect(img.src).toContain('/ui/assets/doc-uuid/pic.png')
    expect(img.alt).toBe('a cat')
    expect(Array.from(dom.querySelectorAll('.image-resizer')).map((h) => h.className)).toEqual([
      'image-resizer image-resizer--corner', 'image-resizer image-resizer--right', 'image-resizer image-resizer--bottom',
    ])

    const badge = /** @type {HTMLElement} */ (dom.querySelector('.smart-image-status'));
    expect(getComputedStyle(badge).display).toBe('none')
  })

  it('resolveSrc is a pure (src, uuid) function — proxies remote URLs, resolves relative asset paths, passes through data/blob/absolute URLs', () => {
    expect(SmartImageRenderer.resolveSrc('https://example.com/x.png')).toContain('/ui/image-proxy?url=')
    expect(SmartImageRenderer.resolveSrc('data:image/png;base64,AAAA')).toBe('data:image/png;base64,AAAA')
    expect(SmartImageRenderer.resolveSrc('/already/absolute.png')).toBe('/already/absolute.png')
    expect(SmartImageRenderer.resolveSrc('.assets/pic.png', 'doc-uuid')).toBe('/ui/assets/doc-uuid/pic.png')
    expect(SmartImageRenderer.resolveSrc('pic.png', 'doc-uuid')).toBe('/ui/assets/doc-uuid/pic.png')
  })

  it.each([
    ['an absolute address, against the container it names', 'sieve://doc-uuid/lake.svg', '', '/ui/assets/doc-uuid/lake.svg'],
    ['a container-relative key, against the container it is drawn from', '/lake.svg', 'doc-uuid', '/ui/assets/doc-uuid/lake.svg'],
    ['a served route, as it is', '/ui/assets/doc-uuid/lake.svg', 'other-uuid', '/ui/assets/doc-uuid/lake.svg'],
  ])('draws its image from what its src resolves to: %s', (_name, src, container, served) => {
    const renderer = new SmartImageRenderer(blk({ id: 'im-r1', src, status: 'COMPLETE' }), null, undefined, { readOnly: true, container })
    const img = /** @type {HTMLImageElement} */ (renderer.render().querySelector('img'))
    expect(img.getAttribute('src')).toBe(served)
  })

  it('badge state: PENDING (fresh) shows "Processing…"', () => {
    const { dom } = mount({ id: 'im-b2c3', src: '/x.png', status: 'PENDING', createdAt: new Date().toISOString() })
    const badge = /** @type {HTMLElement} */ (dom.querySelector('.smart-image-status'));
    expect(badge.textContent).toBe('Processing…')
    expect(badge.className).toContain('smart-image-status--pending')
  })

  it('badge state: a stale DISPATCHED job reports error, not stuck Processing', () => {
    const stale = new Date(Date.now() - 10 * 60 * 1000).toISOString()
    const { dom } = mount({ id: 'im-c3d4', src: '/x.png', status: 'DISPATCHED', jobDeadline: stale })
    const badge = /** @type {HTMLElement} */ (dom.querySelector('.smart-image-status'));
    expect(badge.className).toContain('smart-image-status--error')
    expect(badge.textContent).toBe('Failed')
  })

  it('badge state: STOPPED says so, with no error look', () => {
    const { dom } = mount({ id: 'im-c3d5', src: '/x.png', status: 'STOPPED' })
    const badge = /** @type {HTMLElement} */ (dom.querySelector('.smart-image-status'));
    expect(badge.textContent).toBe('Stopped')
    expect(badge.className).toBe('smart-image-status smart-image-status--stopped')
  })

  it('badge state: ERROR shows the framework error text; COMPLETE hides the badge', () => {
    const { renderer, dom } = mount({ id: 'im-d4e5', src: '/x.png', status: 'ERROR', error: 'decode failed' })
    document.body.appendChild(dom)
    let badge = /** @type {HTMLElement} */ (dom.querySelector('.smart-image-status'));
    expect(badge.textContent).toBe('decode failed')

    renderer.update(blk({ id: 'im-d4e5', src: '/x.png', status: 'COMPLETE' }))
    badge = /** @type {HTMLElement} */ (dom.querySelector('.smart-image-status'));
    expect(getComputedStyle(badge).display).toBe('none')
  })

  /**
   * Mount a live 200×100 image (stored, since jsdom has no layout) and drag one
   * handle by (dx, dy); returns the attrs every update-block carried, once made.
   * @param {string} handle @param {number} dx @param {number} dy @param {object} [size]
   */
  function drag(handle, dx, dy, size = { width: '200', height: '100' }) {
    const { provider, lensHost, patchesFor } = serviceWithBlock('im-e5f6')
    const { dom } = mount({ id: 'im-e5f6', src: '/x.png', status: 'COMPLETE', ...size }, provider, lensHost)
    document.body.appendChild(dom)
    const el = /** @type {HTMLElement} */ (dom.querySelector(`.image-resizer--${handle}`))
    el.dispatchEvent(new MouseEvent('mousedown', { clientX: 100, clientY: 100, bubbles: true }))
    window.dispatchEvent(new MouseEvent('mousemove', { clientX: 100 + dx, clientY: 100 + dy, bubbles: true }))
    window.dispatchEvent(new MouseEvent('mouseup', { bubbles: true }))
    return { patches: patchesFor('im-e5f6'), dom }
  }

  it.each([
    ['corner keeps the ratio', 'corner', 40, 999, { width: '240', height: '120' }],
    ['right edge moves width only', 'right', 40, 999, { width: '240', height: '100' }],
    ['bottom edge moves height only', 'bottom', 999, 40, { width: '200', height: '140' }],
    ['right edge floors width at 40', 'right', -500, 0, { width: '40', height: '100' }],
    ['bottom edge floors height at 40', 'bottom', 0, -500, { width: '200', height: '40' }],
    ['corner floors the short side at 40, ratio kept', 'corner', -500, 0, { width: '80', height: '40' }],
  ])('drag: %s — commits once through the resize verb', async (_name, handle, dx, dy, expected) => {
    const { patches, dom } = drag(handle, dx, dy)
    expect(await patches).toEqual([expected])
    expect(/** @type {HTMLImageElement} */ (dom.querySelector('img')).style.width).toBe(expected.width + 'px')
  })

  it('corner floors the short side at 40 on a tall image too', async () => {
    expect(await drag('corner', -500, 0, { width: '100', height: '200' }).patches).toEqual([{ width: '40', height: '80' }])
  })

  it('a press and release with no movement commits nothing', async () => {
    for (const handle of ['corner', 'right', 'bottom']) expect(await drag(handle, 0, 0).patches).toEqual([])
  })

  it('double-click on the corner resets to the decoded natural size; a sizeless image clears both attrs', async () => {
    const { provider, lensHost, patchesFor } = serviceWithBlock('im-e5f6')
    const { dom } = mount({ id: 'im-e5f6', src: '/x.png', status: 'COMPLETE', width: '200', height: '100' }, provider, lensHost)
    const img = /** @type {HTMLImageElement} */ (dom.querySelector('img'))
    const corner = /** @type {HTMLElement} */ (dom.querySelector('.image-resizer--corner'))

    corner.dispatchEvent(new MouseEvent('dblclick', { bubbles: true }))
    Object.defineProperty(img, 'naturalWidth', { value: 1200 })
    Object.defineProperty(img, 'naturalHeight', { value: 800 })
    corner.dispatchEvent(new MouseEvent('dblclick', { bubbles: true }))
    const right = /** @type {HTMLElement} */ (dom.querySelector('.image-resizer--right'))
    right.dispatchEvent(new MouseEvent('dblclick', { bubbles: true }))

    expect(await patchesFor('im-e5f6')).toEqual([{ width: '', height: '' }, { width: '1200', height: '800' }])
  })

  it('resize(width, height) asks the editor for the expected block op, through the real host data plane', async () => {
    const { provider, lensHost, services } = serviceWithBlock('im-f6a7')
    const { renderer } = mount({ id: 'im-f6a7', src: '/x.png', status: 'COMPLETE' }, provider, lensHost)

    renderer.resize('320', '240')
    await settle()

    expect(services.editor.ApplyOp.mock.calls).toEqual([
      ['doc-1', { type: 'update-block', blockId: 'im-f6a7', kind: 'smart-image', attrs: { width: '320', height: '240' } }],
    ])
  })

  it('destroy() is safe to call and does not throw (base no-op)', () => {
    const { renderer } = mount({ id: 'im-a7b8', src: '/x.png', status: 'COMPLETE' })
    expect(() => renderer.destroy()).not.toThrow()
  })

  it.each([
    ['COMPLETE with a served route', { src: '/ui/assets/doc-uuid/pic.png', alt: 'a cat', status: 'COMPLETE' }, '', '/ui/assets/doc-uuid/pic.png', 'a cat'],
    ['PENDING (describing) with an absolute sieve:// address', { src: 'sieve://doc-uuid/pic.png', title: 'sketch.png', status: 'PENDING' }, '', '/ui/assets/doc-uuid/pic.png', 'sketch.png'],
    ['ERROR (dumb mode) with an absolute sieve:// address', { src: 'sieve://doc-uuid/pic.png', status: 'ERROR', error: 'AI disabled' }, '', '/ui/assets/doc-uuid/pic.png', 'Image'],
    ['container-relative src when a container is given', { src: '/pic.png', alt: 'chart', status: 'DISPATCHED' }, 'doc-uuid', '/ui/assets/doc-uuid/pic.png', 'chart'],
  ])('offers expandContent() and the ⤢ button whenever src resolves: %s', (_label, payload, container, expectedSrc, expectedTitle) => {
    const renderer = new SmartImageRenderer(blk({ id: 'im-ex', ...payload }), null, undefined, container ? { container } : undefined)
    const dom = renderer.render()

    const spec = renderer.expandContent()
    expect(spec).not.toBeNull()
    expect(spec?.mode).toBe('media')
    expect(spec?.title).toBe(expectedTitle)
    expect(spec?.element).toBeInstanceOf(HTMLImageElement)
    expect(spec?.element.isConnected).toBe(false)
    expect(spec?.element.getAttribute('src')).toBe(expectedSrc)

    const btn = dom.querySelector('.smart-image-frame .sieve-block__expand-btn')
    expect(btn).not.toBeNull()
    expect(btn?.getAttribute('aria-label')).toBe('Expand')
    expect(btn?.textContent).toBe('⤢')
  })

  it('omits expandContent() and the ⤢ button when src is empty or unresolvable, and syncs across update()', () => {
    for (const payload of [{}, { src: '' }, { src: '   ' }, { src: 'pic.png' }, { src: '/pic.png' }]) {
      const { renderer, dom } = mount({ id: 'im-no-ex', status: 'COMPLETE', ...payload })
      expect(renderer.expandContent()).toBeNull()
      expect(dom.querySelector('.sieve-block__expand-btn')).toBeNull()
    }

    const { renderer, dom } = mount({ id: 'im-sync', src: '', status: 'PENDING' })
    expect(dom.querySelector('.sieve-block__expand-btn')).toBeNull()

    renderer.update(blk({ id: 'im-sync', src: '/ui/assets/doc-uuid/pic.png', status: 'PENDING' }))
    expect(dom.querySelector('.smart-image-frame .sieve-block__expand-btn')).not.toBeNull()

    renderer.update(blk({ id: 'im-sync', src: '', status: 'PENDING' }))
    expect(dom.querySelector('.sieve-block__expand-btn')).toBeNull()
  })

  it('clicking the ⤢ button calls expand() and opens the lightbox with a fresh unresized <img>', () => {
    const { renderer, dom } = mount({
      id: 'im-click', src: '/ui/assets/doc-uuid/pic.png', alt: 'Architecture', width: '180', height: '90', status: 'PENDING',
    })
    document.body.appendChild(dom)
    const expandSpy = vi.spyOn(renderer, 'expand')

    const btn = /** @type {HTMLElement} */ (dom.querySelector('.sieve-block__expand-btn'))
    expect(btn).not.toBeNull()
    btn.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }))

    expect(expandSpy).toHaveBeenCalledTimes(1)
    const overlay = document.querySelector('.media-lightbox')
    expect(overlay).not.toBeNull()
    expect(overlay?.querySelector('.media-lightbox__title')?.textContent).toBe('Architecture')
    const lightboxImg = /** @type {HTMLImageElement} */ (overlay?.querySelector('.media-lightbox__content img'))
    expect(lightboxImg).toBeInstanceOf(HTMLImageElement)
    expect(lightboxImg.getAttribute('src')).toBe('/ui/assets/doc-uuid/pic.png')
    expect(lightboxImg.style.width).toBe('')
    expect(dom.querySelector('.smart-image-frame img')?.isConnected).toBe(true)
  })

  it('activates the ⤢ button via Enter, Space, and keyboard/AT click without double-firing on mouse click', () => {
    const { renderer, dom } = mount({
      id: 'im-kbd', src: '/ui/assets/doc-uuid/pic.png', alt: 'Chart', status: 'COMPLETE',
    })
    document.body.appendChild(dom)
    const expandSpy = vi.spyOn(renderer, 'expand').mockImplementation(() => {})
    const btn = /** @type {HTMLButtonElement} */ (dom.querySelector('.sieve-block__expand-btn'))

    expect(btn.type).toBe('button')

    // Mouse click sequence (mousedown + detail:1 click) fires once.
    btn.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true, button: 0, detail: 1 }))
    btn.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, button: 0, detail: 1 }))
    expect(expandSpy).toHaveBeenCalledTimes(1)

    // Right-click mousedown does not expand.
    btn.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true, button: 2, detail: 1 }))
    expect(expandSpy).toHaveBeenCalledTimes(1)

    // Keyboard activation via Enter and Space.
    btn.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }))
    btn.dispatchEvent(new KeyboardEvent('keydown', { key: ' ', bubbles: true, cancelable: true }))
    expect(expandSpy).toHaveBeenCalledTimes(3)

    // Programmatic / assistive-tech click (detail === 0).
    btn.click()
    expect(expandSpy).toHaveBeenCalledTimes(4)
  })

  it('suppresses expandContent() and removes the ⤢ button when the image fails to load, and restores on a new src or load', () => {
    const { renderer, dom } = mount({
      id: 'im-broken', src: '/ui/assets/doc-uuid/missing.png', status: 'ERROR', error: 'fetch failed',
    })
    document.body.appendChild(dom)
    const img = /** @type {HTMLImageElement} */ (dom.querySelector('img'))
    expect(renderer.expandContent()).not.toBeNull()
    expect(dom.querySelector('.sieve-block__expand-btn')).not.toBeNull()

    img.dispatchEvent(new Event('error'))
    expect(renderer.expandContent()).toBeNull()
    expect(dom.querySelector('.sieve-block__expand-btn')).toBeNull()
    renderer.expand()
    expect(document.querySelector('.media-lightbox')).toBeNull()

    // Unrelated update on the same broken src does not re-enable expand.
    renderer.update(blk({ id: 'im-broken', src: '/ui/assets/doc-uuid/missing.png', status: 'TIMEOUT' }))
    expect(renderer.expandContent()).toBeNull()
    expect(dom.querySelector('.sieve-block__expand-btn')).toBeNull()

    // A new src resets the failure state and restores expand.
    renderer.update(blk({ id: 'im-broken', src: '/ui/assets/doc-uuid/ok.png', status: 'COMPLETE' }))
    expect(renderer.expandContent()).not.toBeNull()
    expect(dom.querySelector('.sieve-block__expand-btn')).not.toBeNull()

    // Failing again then succeeding on load restores expand too.
    img.dispatchEvent(new Event('error'))
    expect(renderer.expandContent()).toBeNull()
    img.dispatchEvent(new Event('load'))
    expect(renderer.expandContent()).not.toBeNull()
    expect(dom.querySelector('.sieve-block__expand-btn')).not.toBeNull()
  })
})

describe('SmartImageNodeView.getExpandContent', () => {
  const VENDOR = /** @type {any} */ (globalThis).TipTap
  /** @type {any} */ let adapter

  beforeAll(async () => {
    VENDOR.Node = { create: (/** @type {any} */ cfg) => ({ __node: cfg.name }) }
    VENDOR.mergeAttributes = (/** @type {any} */ a, /** @type {any} */ b) => Object.assign({}, a, b)
    await import('../src/static/lens/document-editor/surfaces/node-views/smart-image-node-view.js')
    adapter = getBlockKind('smart-image').renderer
  })

  afterAll(() => { delete VENDOR.Node; delete VENDOR.mergeAttributes })
  afterEach(() => { closeLightbox(); document.body.innerHTML = '' })

  it('delegates to the live SmartImageRenderer.expandContent() across statuses, updates, and destroy()', () => {
    const node = (/** @type {Record<string, any>} */ attrs) => ({
      type: { name: 'sieve-smart-image' },
      attrs: Object.assign({ id: 'im-nv-1', kind: 'smart-image', alt: 'Sketch' }, attrs),
    })
    const ctx = {
      provider: null,
      getEditor: () => ({ uuid: 'doc-1' }),
      renderOptions: { readOnly: false },
    }
    const view = adapter.makeNodeView(node({ src: 'cat.png', status: 'PENDING' }), {}, () => 0, ctx)

    const pendingSpec = adapter.getExpandContent(node({ src: 'cat.png', status: 'PENDING' }))
    expect(pendingSpec).not.toBeNull()
    expect(pendingSpec.title).toBe('Sketch')
    expect(pendingSpec.element.getAttribute('src')).toBe('/ui/assets/doc-1/cat.png')

    view.update(node({ src: '', status: 'COMPLETE' }))
    expect(adapter.getExpandContent(node({ src: '', status: 'COMPLETE' }))).toBeNull()

    view.update(node({ src: 'cat.png', status: 'ERROR', error: 'dumb mode' }))
    expect(adapter.getExpandContent(node({ src: 'cat.png', status: 'ERROR' }))).not.toBeNull()

    view.destroy()
    expect(adapter.getExpandContent(node({ src: 'cat.png', status: 'COMPLETE' }))).toBeNull()
  })

  it('resolves the renderer inside the asking editor when two editors draw the same block id', () => {
    const node = (/** @type {Record<string, any>} */ attrs) => ({
      type: { name: 'sieve-smart-image' },
      attrs: Object.assign({ id: 'im-nv-2', kind: 'smart-image', alt: 'Twin' }, attrs),
    })
    const ctxFor = (/** @type {string} */ uuid) => ({ provider: null, getEditor: () => ({ uuid }), renderOptions: { readOnly: false } })
    const editorA = document.createElement('div'), editorB = document.createElement('div')
    const viewA = adapter.makeNodeView(node({ src: 'a.png' }), {}, () => 0, ctxFor('doc-a'))
    const viewB = adapter.makeNodeView(node({ src: 'b.png' }), {}, () => 0, ctxFor('doc-b'))
    editorA.appendChild(viewA.dom); editorB.appendChild(viewB.dom)

    expect(adapter.getExpandContent(node({ src: 'a.png' }), editorA).element.getAttribute('src')).toBe('/ui/assets/doc-a/a.png')
    expect(adapter.getExpandContent(node({ src: 'b.png' }), editorB).element.getAttribute('src')).toBe('/ui/assets/doc-b/b.png')

    // Destroying one editor's view leaves the other's renderer reachable.
    viewB.destroy()
    expect(adapter.getExpandContent(node({ src: 'a.png' }), editorA)).not.toBeNull()
    expect(adapter.getExpandContent(node({ src: 'a.png' }))).not.toBeNull()
    viewA.destroy()
    expect(adapter.getExpandContent(node({ src: 'a.png' }), editorA)).toBeNull()
  })
})
