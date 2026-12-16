// @ts-check
// block-provider-adapter.test.js — a document's provider: the model, read, and
// the whole-content handoff and spelling switch it carries, against a STUB
// DocumentService. A view edits the container on its host's editor, not here:
// those calls are pinned with the views that make them, and the applying of
// their answers in ordered-editor.test.js.

import { describe, it, expect, beforeEach } from 'vitest'
import { ContainerModel } from '../src/static/container/container-model.js'
import { BlockProviderAdapter } from '../src/static/container/block-provider-adapter.js'
import { ProviderAdapter } from '../src/static/container/provider-adapter.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'
import { stubDocumentService as stubDocuments } from './helpers/service-rig.js'

const UUID = 'doc-1'

/** A model holding p1 (prose), c1 (code), p2 (prose) in that order. */
function seeded(uuid = UUID) {
  const model = new ContainerModel(uuid, 'note')
  model.applyLoad({
    uuid: uuid,
    blocks: [
      { id: 'p1', kind: 'prose', attrs: { content: 'one' } },
      { id: 'c1', kind: 'code', attrs: { source: 'x=1' } },
      { id: 'p2', kind: 'prose', attrs: { content: 'two' } },
    ],
  })
  return model
}

describe('BlockProviderAdapter', () => {
  /** @type {ContainerModel} */ let model
  /** @type {any} */ let documents
  /** @type {BlockProviderAdapter} */ let provider

  beforeEach(() => {
    model = seeded()
    documents = stubDocuments()
    provider = new BlockProviderAdapter(model, documents)
  })

  it('demands the model and the DocumentService', () => {
    expect(() => new BlockProviderAdapter(seeded(), /** @type {any} */ (null))).toThrow(ContractViolation)
    expect(() => new BlockProviderAdapter(/** @type {any} */ (null), stubDocuments())).toThrow(ContractViolation)
  })

  it('is a ContainerProvider, so a read-only mount and a writing one share one read surface', () => {
    expect(provider).toBeInstanceOf(ProviderAdapter)
    expect(provider.getUuid()).toBe(UUID)
    expect(provider.getOrder()).toEqual(['p1', 'c1', 'p2'])
  })

  it('carries no verb that edits the container: a view edits it on its host\'s editor', () => {
    for (const verb of ['requestAddBlock', 'requestSetBlock', 'requestReplaceBlock', 'requestRemoveBlock',
      'requestSetOrder', 'requestTransform', 'requestReplaceText', 'paste', 'flush']) {
      expect(/** @type {any} */ (provider)[verb]).toBeUndefined()
    }
  })

  // An order statement names only what a view paints; the merge into the whole
  // order is a READ of the model, which the view makes before it states the
  // order. The merge's readings are pinned in container-model.test.js.
  describe('mergeOrder', () => {
    it.each([
      ['a full permutation', ['p1', 'p2', 'c1'], { held: true, order: ['p1', 'p2', 'c1'] }],
      ['a subsequence, into the slots those ids occupy', ['p2', 'p1'], { held: true, order: ['p2', 'c1', 'p1'] }],
      ['the order the container already holds', ['p1', 'c1', 'p2'], { held: true, order: null }],
      ['a block the container does not hold', ['p1', 'c1', 'ghost'], { held: false, order: null }],
    ])('reads %s', (_name, order, want) => {
      expect(provider.mergeOrder(order)).toEqual(want)
      expect(model.getOrder()).toEqual(['p1', 'c1', 'p2'])
    })
  })

  describe('whole-content (a document carries BOTH extensions)', () => {
    it('hands the whole container back and answers when Go has taken it', async () => {
      await provider.setContents('# edited')
      expect(documents.setContents).toHaveBeenCalledWith(UUID, '# edited')
    })
  })
})
