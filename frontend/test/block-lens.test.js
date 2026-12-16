// @ts-check
// BlockLens — the lens a container gets when its kind has none of its
// own. It is mounted over the real read-only provider (ProviderAdapter over a
// ContainerModel), so what is pinned is the whole path from a load answer and an
// attrs echo to what is drawn, and that nothing it does can write.

import { describe, it, expect, afterEach, vi } from 'vitest'
import { BlockLens } from '../src/static/lens/block/block-lens.js'
import { ContainerModel } from '../src/static/container/container-model.js'
import { ProviderAdapter } from '../src/static/container/provider-adapter.js'
import { VerticalScroll } from '../src/static/renderers/vertical-scroll.js'
import { FakeHighlights } from './helpers/fake-highlights.js'
import { change, marksFound } from './helpers/service-rig.js'
import '../src/static/renderers/block-renderers.js'
import { FakeLensHost } from './helpers/fake-lens-host.js'

const UUID = '0190a0a0-0000-7000-8000-000000000001'

/** A BlockLens presented over a container holding one block of `kind`. */
async function presented(kind, attrs, lensHost) {
  const model = new ContainerModel(UUID, kind)
  model.applyLoad({ uuid: UUID, blocks: [{ id: UUID, kind: kind, attrs: Object.assign({ id: UUID }, attrs) }] })
  const lens = new BlockLens(UUID, { provider: new ProviderAdapter(model), lensHost })
  const root = document.createElement('div')
  document.body.appendChild(root)
  await lens.presentMode('wysiwyg', root)
  return { model, lens, root }
}

describe('BlockLens', () => {
  afterEach(() => { document.body.innerHTML = '' })

  it("draws the container's block through its kind's renderer, as a record", async () => {
    const { lens, root } = await presented('code', { source: 'x := 1', language: 'go', title: 'a snippet' })
    expect(lens.mode).toBe('block')
    const block = root.querySelector('[data-kind="code"]')
    expect(block).not.toBeNull()
    expect(block?.textContent).toContain('x := 1')
    expect(root.querySelector('.block-record__card')).toBeNull()
    expect(root.querySelector('[contenteditable="true"], textarea, input:not([readonly])')).toBeNull()
  })

  it('draws a card naming the kind and the title for a kind nothing draws', async () => {
    const { root } = await presented('a-kind-nothing-draws', { title: 'Shopping list' })
    const card = root.querySelector('.block-record__card')
    expect(card?.querySelector('.block-record__kind')?.textContent).toBe('a-kind-nothing-draws')
    expect(card?.querySelector('.block-record__title')?.textContent).toBe('Shopping list')
  })

  it('repaints from the provider when the container changes', async () => {
    const { model, root } = await presented('a-kind-nothing-draws', { title: 'before' })
    model.applyChange(change.updated(UUID, '', { ...model.getBlock(UUID).attrs, title: 'after' }))
    expect(root.querySelector('.block-record__title')?.textContent).toBe('after')
  })

  it('is read-only by construction: no capability, and no verb reaches its host\'s editor', async () => {
    const lensHost = new FakeLensHost()
    const { lens } = await presented('code', { source: 'x := 1' }, lensHost)
    expect(lens.getCapabilities()).toEqual({ markdown: false, mentions: false, commands: false, blocks: false, ask: false })
    expect(lens.canEditBlocks).toBe(false)
    expect(lens.canPaste).toBe(false)
    expect(typeof (/** @type {any} */ (lens.provider)).setContents).toBe('undefined')
    lens.createBlock('code', {})
    lens.replaceText({ blockId: UUID }, 'y')
    lens.setRawContent('raw')
    await lens.flushSave()
    expect(await lens.setMode('markdown')).toBe(false)
    const edits = ['ApplyOp', 'ReplaceText', 'Paste', 'Place', 'PasteSlice', 'Drop', 'Extract', 'AppendExchange', 'UpdateMarkdown', 'Flush']
    expect(edits.filter((verb) => lensHost.editor[verb].mock.calls.length)).toEqual([])
  })

  it('destroy empties the root and stops following the container', async () => {
    const { model, lens, root } = await presented('a-kind-nothing-draws', { title: 'before' })
    lens.destroy()
    expect(root.childElementCount).toBe(0)
    model.applyChange(change.updated(UUID, '', { ...model.getBlock(UUID).attrs, title: 'after' }))
    expect(root.childElementCount).toBe(0)
  })
})

// FIND. Go offers find for a stored block of a text-bearing kind; the result is
// drawn by the block's own renderer, counted and stepped.
describe('BlockLens — find', () => {
  afterEach(() => { document.body.innerHTML = ''; vi.unstubAllGlobals(); vi.restoreAllMocks() })

  /** @param {number} count */
  const found = (count) => marksFound(UUID, 'find', true,
    count ? [[UUID, Array.from({ length: count }, (_, i) => FakeHighlights.mark('x', i, 'code'))]] : [])

  it("draws the result in the block's renderer, reads 1 of N, and steps through it", async () => {
    const fake = new FakeHighlights().install()
    const scrolled = vi.spyOn(VerticalScroll, 'toBox').mockImplementation(() => {})
    const { model, lens } = await presented('code', { source: 'x := 1\nx = 2' })
    model.applyMarks(found(2))
    expect(fake.find()).toEqual({ all: ['x', 'x'], current: ['x'] })
    expect(lens.findPosition()).toEqual({ current: 1, total: 2 })
    expect(lens.currentFindMark()).toMatchObject({ blockId: UUID, occurrence: 0 })
    expect(scrolled).not.toHaveBeenCalled()
    expect(lens.findStep(1)).toEqual({ current: 1, total: 2 })
    expect(scrolled).toHaveBeenCalledTimes(1)
    expect(lens.findStep(1)).toEqual({ current: 2, total: 2 })
    expect(lens.currentFindMark()).toMatchObject({ blockId: UUID, occurrence: 1 })
    expect(scrolled).toHaveBeenCalled()
  })

  it('keeps the result drawn when the block is drawn again', async () => {
    const fake = new FakeHighlights().install()
    const { model } = await presented('code', { source: 'x := 1\nx = 2' })
    model.applyMarks(found(2))
    model.applyChange(change.updated(UUID, '', { ...model.getBlock(UUID).attrs, title: 'renamed' }))
    expect(fake.find()).toEqual({ all: ['x', 'x'], current: ['x'] })
  })

  it('destroy stops it: a later result draws nothing and is not counted', async () => {
    const fake = new FakeHighlights().install()
    const { model, lens } = await presented('code', { source: 'x := 1\nx = 2' })
    lens.destroy()
    model.applyMarks(found(2))
    expect(fake.find()).toEqual({ all: [], current: [] })
    expect(lens.findPosition()).toEqual({ current: 0, total: 0 })
  })
})
