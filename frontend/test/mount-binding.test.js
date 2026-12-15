// @ts-check
// mount-binding.test.js — the host's half of one mount.
//
// Three things are under test. The assembly: a binding builds the provider its
// Mounting names over its container's model, and that provider's verbs reach the
// bound editor through the DocumentService. The lifetime: the model is the
// mount's, opened with it and discarded on its close, and a container is loaded
// through the editor while a prompt is read as its text. And the presence seam:
// adverts flow host-ward and land where the shell's selection plumbing reads them.

import { describe, it, expect, afterEach, vi } from 'vitest'
import { documentRig, change, content } from './helpers/service-rig.js'
import { MountBinding } from '../src/static/shell/mount-binding.js'
import { BlockProviderAdapter } from '../src/static/container/block-provider-adapter.js'
import { PromptAdapter } from '../src/static/container/prompt-adapter.js'
import { ProviderAdapter } from '../src/static/container/provider-adapter.js'
import { InkProviderAdapter } from '../src/static/container/ink-provider-adapter.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'

const UUID = 'doc-1'

/** What a document is mounted with, as the workspace's LensTable states it. The
 *  binding reads only the provider and the container flag, so no lens is named. */
const DOCUMENT = Object.freeze({ lens: Object, provider: BlockProviderAdapter, container: true })
const PROMPT = Object.freeze({ lens: Object, provider: PromptAdapter, container: false })

const settle = async () => { for (let i = 0; i < 10; i++) await Promise.resolve() }

/** A document mounted and loaded with two prose blocks. */
async function mounted() {
  const rig = documentRig({ uuid: '' })
  const binding = new MountBinding(UUID, rig.documentService, rig.feed, 'note', DOCUMENT, /** @type {any} */ (rig.services))
  rig.services.editor.Load.mockResolvedValueOnce(content(UUID, {
    blocks: [{ id: 'p1', kind: 'prose', attrs: { content: 'one' } }, { id: 'p2', kind: 'prose', attrs: { content: 'two' } }],
  }))
  await binding.load()
  return { rig, binding, editor: rig.services.editor }
}

describe('MountBinding', () => {
  afterEach(() => { vi.restoreAllMocks(); vi.useRealTimers() })

  it('demands a uuid, a DocumentService, a real feed and a Mounting', () => {
    const rig = documentRig({ uuid: '' })
    const feed = rig.feed
    expect(() => new MountBinding('', rig.documentService, feed, 'note', DOCUMENT)).toThrow(ContractViolation)
    expect(() => new MountBinding(UUID, /** @type {any} */ (null), feed, 'note', DOCUMENT)).toThrow(ContractViolation)
    expect(() => new MountBinding(UUID, rig.documentService, /** @type {any} */ ({}), 'note', DOCUMENT)).toThrow(ContractViolation)
    expect(() => new MountBinding(UUID, rig.documentService, feed, 'note', /** @type {any} */ (undefined))).toThrow(ContractViolation)
  })

  it.each([
    ['a document', 'note', BlockProviderAdapter, true],
    ['a prompt', 'prompt', PromptAdapter, false],
    ['a container whose kind has no lens of its own', 'code', ProviderAdapter, true],
    ['a digital note', 'digital-note', InkProviderAdapter, true],
  ])('mounts %s over the provider its Mounting names, announcing membership only for a container', async (_name, kind, provider, container) => {
    const rig = documentRig({ uuid: '' })
    const binding = new MountBinding(UUID, rig.documentService, rig.feed, kind, { lens: Object, provider: provider, container: container })
    expect(binding.provider.constructor).toBe(provider)
    expect(binding.provider.getKind()).toBe(kind)

    const heard = vi.fn()
    document.addEventListener(MountBinding.MEMBERSHIP_CHANGED, heard)
    rig.feed.get(UUID)?.applyChange(change.inserted('b1', 'prose', {}, -1))
    await new Promise((resolve) => setTimeout(resolve, 150))
    document.removeEventListener(MountBinding.MEMBERSHIP_CHANGED, heard)
    expect(heard).toHaveBeenCalledTimes(container ? 1 : 0)
    binding.close()
  })

  it('hands out a provider bound to this container and nothing else', async () => {
    const { binding } = await mounted()
    expect(binding.getUuid()).toBe(UUID)
    expect(binding.provider).toBeInstanceOf(BlockProviderAdapter)
    expect(binding.provider.getUuid()).toBe(UUID)
    expect(binding.provider.getOrder()).toEqual(['p1', 'p2'])
  })

  it('opens its container\'s model with it, and discards the model on close', async () => {
    const { rig, binding } = await mounted()
    expect(rig.feed.get(UUID)).not.toBeNull()
    binding.close()
    expect(rig.feed.get(UUID)).toBeNull()
  })

  it('a spent binding closed again leaves the model of the mount after it alone', async () => {
    const { rig, binding } = await mounted()
    binding.close()
    const next = new MountBinding(UUID, rig.documentService, rig.feed, 'note', DOCUMENT)
    const model = rig.feed.get(UUID)
    binding.close()
    expect(rig.feed.get(UUID)).toBe(model)
    next.close()
  })

  it.each([
    ['a container, through the editor, keeping the traits Go served', DOCUMENT, 'editor', 'Load', [UUID],
      { holdsText: true, readOnly: true, reloadOnContentChange: true }],
    ['a prompt, as its text, which nothing reloads', PROMPT, 'prompts', 'Addendum', [UUID],
      { holdsText: true, readOnly: false, reloadOnContentChange: false }],
  ])('loads %s', async (_name, mounting, service, method, args, traits) => {
    const rig = documentRig({ uuid: '' })
    const binding = new MountBinding(UUID, rig.documentService, rig.feed, 'note', mounting)
    rig.services.editor.Load.mockResolvedValueOnce(content(UUID, { traits: { readOnly: true, reloadOnContentChange: true } }))
    expect(binding.traits).toBeNull()
    await binding.load()
    expect(/** @type {any} */ (rig.services)[service][method].mock.calls).toEqual([args])
    expect(binding.traits).toEqual(traits)
  })

  it('rejects the load of a container Go refuses, keeping no traits', async () => {
    const rig = documentRig({ uuid: '' })
    const binding = new MountBinding(UUID, rig.documentService, rig.feed, 'note', DOCUMENT)
    rig.services.editor.Load.mockRejectedValueOnce(new Error('names nothing'))
    await expect(binding.load()).rejects.toThrow('names nothing')
    expect(binding.traits).toBeNull()
  })

  it.each([
    ['a container, as Go exports it', DOCUMENT, 'editor', 'ExportAs', [UUID, 'markdown']],
    ['a prompt, as its text', PROMPT, 'prompts', 'Addendum', [UUID]],
  ])('exports %s', async (_name, mounting, service, method, args) => {
    const rig = documentRig({ uuid: '' })
    const binding = new MountBinding(UUID, rig.documentService, rig.feed, 'note', mounting)
    await binding.exportAs()
    expect(/** @type {any} */ (rig.services)[service][method].mock.calls).toEqual([args])
  })

  it('setFeature switches a feature for its container alone', async () => {
    const { binding, editor } = await mounted()
    binding.setFeature('find', true, { term: 'x' })
    await settle()
    expect(editor.SetFeature.mock.calls).toEqual([[UUID, 'find', true, { term: 'x' }]])
  })

  // TWO DOORS, ONE CALL: the shell's answering `replaceText` and the lens's void
  // `requestReplaceText` reach the same mapping, which lives in DocumentService and
  // is pinned there (document-wire.test.js). What is under test here is that both
  // doors arrive at it, and the membership guard this end adds.
  describe('replaceText — both doors, one call', () => {
    const mark = { blockId: 'p1', locator: 'content', quote: 'teh', occurrence: 1, grain: 'word', start: 12, end: 15 }
    const EDIT = { BlockID: 'p1', Locator: 'content', Quote: 'teh', Occurrence: 1, Grain: 'word', Start: 12, End: 15, Replacement: 'the' }

    it('the host door writes the anchor as the mark carried it, and answers the outcome', async () => {
      const { binding, editor } = await mounted()
      await expect(binding.replaceText(mark, 'the')).resolves.toBe('ok')
      expect(editor.ReplaceText.mock.calls).toEqual([[UUID, EDIT]])
    })

    it('the LENS door makes the identical call', async () => {
      const { binding, editor } = await mounted()
      binding.provider.requestReplaceText('p1', mark, 'the')
      await settle()
      expect(editor.ReplaceText.mock.calls).toEqual([[UUID, EDIT]])
    })

    it.each([
      ['a block that has gone', { blockId: 'ghost' }],
      ['no block named at all', { blockId: '' }],
    ])('answers %s as an error without calling anything', async (_name, absent) => {
      const { binding, editor } = await mounted()
      expect(await binding.replaceText(/** @type {any} */ ({ ...mark, ...absent }), 'the')).toBe('error')
      expect(editor.ReplaceText).not.toHaveBeenCalled()
    })
  })

  // The verbs a lens makes reach the editor through the DocumentService; the
  // ops themselves are pinned in document-wire.test.js. What is pinned here is
  // the assembly: the provider the binding built speaks for its container.
  it.each([
    ['requestAddBlock, anchored on a block id', (/** @type {any} */ p) => p.requestAddBlock('code', { source: 'x=1' }, 'not-yet-folded'), 'ApplyOp',
      [UUID, { type: 'create-block', blockId: '', kind: 'code', attrs: { source: 'x=1' }, afterBlockId: 'not-yet-folded' }]],
    ['requestSetBlock, under the model\'s kind', (/** @type {any} */ p) => p.requestSetBlock('p2', { content: 'edited' }), 'ApplyOp',
      [UUID, { type: 'update-block', blockId: 'p2', kind: 'prose', attrs: { content: 'edited' } }]],
    ['requestRemoveBlock', (/** @type {any} */ p) => p.requestRemoveBlock('p1'), 'ApplyOp', [UUID, { type: 'delete-block', blockId: 'p1' }]],
    ['requestSetOrder, the order complete', (/** @type {any} */ p) => p.requestSetOrder(['p2', 'p1']), 'ApplyOp', [UUID, { type: 'set-order', blockId: '', order: ['p2', 'p1'] }]],
    ['flush, under the kind\'s content attr', (/** @type {any} */ p) => p.flush('p1', 'typed text'), 'ApplyOp',
      [UUID, { type: 'update-block', blockId: 'p1', kind: 'prose', attrs: { content: 'typed text' } }]],
    ['requestTransform', (/** @type {any} */ p) => p.requestTransform('p1', 'code', 'transform', [{ mimeType: 'text/plain', content: 'x' }]), 'Extract',
      [UUID, 'code', [{ mimeType: 'text/plain', content: 'x' }], 'transform', 'p1']],
    ['detectExtractions', (/** @type {any} */ p) => p.detectExtractions('prose', []), 'DetectExtractions', [UUID, 'prose', []]],
    ['paste', (/** @type {any} */ p) => p.paste({ entries: [] }, 'p1'), 'Paste', [UUID, { afterBlockId: 'p1' }, []]],
  ])('the provider\'s %s reaches the editor for its container', async (_name, act, method, args) => {
    const { binding, editor } = await mounted()
    act(binding.provider)
    await settle()
    expect(/** @type {any} */ (editor)[method].mock.calls).toEqual([args])
  })

  it('leaves the model alone until Go\'s change is folded — a verb is a request, not an apply', async () => {
    const { binding, editor } = await mounted()
    /** @type {(changes: any[]) => void} */ let answer = () => {}
    editor.ApplyOp.mockImplementationOnce(() => new Promise((resolve) => { answer = resolve }))
    binding.provider.requestSetOrder(['p2', 'p1'])
    await settle()
    expect(binding.provider.getOrder()).toEqual(['p1', 'p2'])
    answer([change.order(['p2', 'p1'])])
    await settle()
    expect(binding.provider.getOrder()).toEqual(['p2', 'p1'])
  })

  it('announces a gained or lost block once per burst, and nothing for an edit', async () => {
    vi.useFakeTimers()
    const { binding, rig } = await mounted()
    const model = /** @type {any} */ (rig.feed.get(UUID))
    const heard = vi.fn()
    document.addEventListener(MountBinding.MEMBERSHIP_CHANGED, heard)
    vi.runAllTimers()
    heard.mockClear()

    model.applyChange(change.updated('p1', 'prose', { content: 'edited' }))
    vi.runAllTimers()
    expect(heard).not.toHaveBeenCalled()

    model.applyChange(change.removed('p1'))
    model.applyChange(change.inserted('p3', 'prose', { content: 'three' }, -1))
    vi.runAllTimers()
    expect(heard).toHaveBeenCalledTimes(1)
    expect(heard.mock.calls[0][0].detail).toEqual({ uuid: UUID })

    binding.close()
    document.removeEventListener(MountBinding.MEMBERSHIP_CHANGED, heard)
  })

  // ── Presence ──────────────────────────────────────────────────────────────

  it('is the SelectionListener a lens registers, and republishes what it hears', async () => {
    const { binding } = await mounted()
    /** @type {any[]} */ const heard = []
    const unsubscribe = binding.onSelectionAdvert((ctx) => heard.push(ctx))

    expect(binding.getSelectionContext()).toBeNull()

    const advert = Object.freeze({ docUuid: UUID, selectionType: 'block', blockId: 'p1' })
    binding.onSelectionChanged(/** @type {any} */ (advert))

    expect(heard).toEqual([advert])
    expect(binding.getSelectionContext()).toBe(advert)

    unsubscribe()
    binding.onSelectionChanged(/** @type {any} */ ({ docUuid: UUID, selectionType: 'none' }))
    expect(heard).toHaveLength(1)
    // The pull stays current even with nobody subscribed — the shell synthesizes
    // a republish from it on tab activation.
    expect(binding.getSelectionContext().selectionType).toBe('none')
  })

  it('isolates a throwing advert listener from its siblings', async () => {
    const { binding } = await mounted()
    vi.spyOn(console, 'error').mockImplementation(() => {})
    /** @type {any[]} */ const heard = []
    binding.onSelectionAdvert(() => { throw new Error('consumer exploded') })
    binding.onSelectionAdvert((ctx) => heard.push(ctx))

    binding.onSelectionChanged(/** @type {any} */ ({ docUuid: UUID }))
    expect(heard).toHaveLength(1)
  })

  it('refuses a non-function advert listener', async () => {
    const { binding } = await mounted()
    expect(() => binding.onSelectionAdvert(/** @type {any} */ (null))).toThrow(ContractViolation)
  })
})
