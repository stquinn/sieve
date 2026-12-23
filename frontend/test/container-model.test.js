// @ts-check
// container-model.test.js — the fold, the copies and the cue (issue #96 P1).
// ContainerModel is driven by DATA only: no service, no DOM.

import { describe, it, expect, vi } from 'vitest'
import { ContainerModel } from '../src/static/container/container-model.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'
import { Feature } from '../src/static/generated/bindings/sieve/sieve/domain/models.js'
import { change, marksFound } from './helpers/service-rig.js'
import { ChangeKind } from '../src/static/generated/bindings/sieve/sieve/editor/models.js'


/** A recording ContainerUpdateListener.
 *  @param {(change: any) => void} [onEach]  runs inside the cue, to read the model mid-emit
 *  @returns {{onChanged: (c: any) => void, seen: any[]}} */
function recorder(onEach) {
  /** @type {any[]} */
  const seen = []
  return {
    seen,
    onChanged: (change) => { seen.push(change); if (onEach) onEach(change) },
  }
}

/** A model seeded with three ordered blocks.
 *  @returns {ContainerModel} */
function seeded() {
  const model = new ContainerModel('doc-1')
  model.applyLoad({
    uuid: 'doc-1',
    blocks: [
      { id: 'p1', kind: 'prose', attrs: { content: 'hello' } },
      { id: 'c1', kind: 'code', attrs: { source: 'x=1' } },
      { id: 'a1', kind: 'ai-block', attrs: { question: 'Q?', status: 'PENDING' } },
    ],
  })
  return model
}

describe('ContainerModel construction', () => {
  it('requires a uuid', () => {
    expect(() => new ContainerModel('')).toThrow(ContractViolation)
  })

  it('carries kind as a data word, defaulting to note', () => {
    expect(new ContainerModel('doc-1').getKind()).toBe('note')
    expect(new ContainerModel('doc-1', 'chat').getKind()).toBe('chat')
    expect(new ContainerModel('doc-1').getUuid()).toBe('doc-1')
  })

  it('starts empty', () => {
    const model = new ContainerModel('doc-1')
    expect(model.getOrder()).toEqual([])
    expect(model.getBlock('anything')).toBeNull()
  })
})

describe('ContainerModel name', () => {
  it('is what the load says, and kept by an answer that does not say', () => {
    const model = new ContainerModel('doc-1', 'digital-note')
    expect(model.getName()).toBe('')
    model.applyLoad({ uuid: 'doc-1', name: 'Untitled 05/11', blocks: [] })
    expect(model.getName()).toBe('Untitled 05/11')
    model.applyLoad({ uuid: 'doc-1', blocks: [] })
    expect(model.getName()).toBe('Untitled 05/11')
  })
})

describe('ContainerModel.applyLoad', () => {
  it('seeds order and nodes from the load answer', () => {
    const model = seeded()
    expect(model.getOrder()).toEqual(['p1', 'c1', 'a1'])
    expect(model.getBlock('c1')).toEqual({ id: 'c1', kind: 'code', attrs: { source: 'x=1', id: 'c1' } })
  })

  it('RESETS: a second load retires what it no longer names, and re-orders the rest', () => {
    const model = seeded()
    model.applyLoad({ uuid: 'doc-1', blocks: [
      { id: 'a1', kind: 'ai-block', attrs: { question: 'Q?' } },
      { id: 'p1', kind: 'prose', attrs: { content: 'hello' } },
    ] })
    expect(model.getOrder()).toEqual(['a1', 'p1'])
    expect(model.getBlock('c1')).toBeNull()
  })

  it('skips id-less blocks', () => {
    const model = new ContainerModel('doc-1')
    model.applyLoad({ blocks: [{ kind: 'prose', attrs: {} }, { id: 'p1', kind: 'prose', attrs: {} }] })
    expect(model.getOrder()).toEqual(['p1'])
  })

  it('accepts an answer that names no uuid (Go found nothing), and refuses another container\'s', () => {
    const model = new ContainerModel('doc-1')
    expect(() => model.applyLoad({ blocks: [] })).not.toThrow()
    expect(() => model.applyLoad({ uuid: 'doc-2', blocks: [] })).toThrow(ContractViolation)
  })
})

describe('ContainerModel fold — inserted', () => {
  it('splices at the change index', () => {
    const model = seeded()
    model.applyChange(change.inserted('i1', 'smart-image', { src: 'a.png' }, 1))
    expect(model.getOrder()).toEqual(['p1', 'i1', 'c1', 'a1'])
    expect(model.getBlock('i1')).toEqual({ id: 'i1', kind: 'smart-image', attrs: { src: 'a.png', id: 'i1' } })
  })

  it('appends on Go\'s append index (-1) and on an index past the end', () => {
    const model = seeded()
    model.applyChange(change.inserted('i1', 'code', {}, -1))
    model.applyChange(change.inserted('i2', 'code', {}, 99))
    expect(model.getOrder()).toEqual(['p1', 'c1', 'a1', 'i1', 'i2'])
  })

  it('defaults an unnamed kind to code (the WYSIWYG surface default)', () => {
    const model = new ContainerModel('doc-1')
    model.applyChange({ kind: ChangeKind.ChangeInserted, block: { id: 'i1', kind: '', attrs: {} }, index: 0 })
    expect(model.getBlock('i1').kind).toBe('code')
  })

  it('re-inserting a known id refreshes the node without moving it', () => {
    const model = seeded()
    model.applyChange(change.inserted('c1', 'code', { source: 'x=2' }, 0))
    expect(model.getOrder()).toEqual(['p1', 'c1', 'a1'])
    expect(model.getBlock('c1').attrs.source).toBe('x=2')
  })

  it('ignores an id-less insert', () => {
    const model = seeded()
    const rec = recorder()
    model.subscribe(rec)
    model.applyChange(change.inserted('', 'code', {}, 0))
    expect(model.getOrder()).toEqual(['p1', 'c1', 'a1'])
    expect(rec.seen).toHaveLength(1) // the bootstrap cue only
  })
})

describe('ContainerModel fold — replaced', () => {
  it('takes the old block\'s slot with the new identity and drops the old node', () => {
    const model = seeded()
    model.applyChange(change.replaced('c1', 'd1', 'diagram', { source: 'graph' }))
    expect(model.getOrder()).toEqual(['p1', 'd1', 'a1'])
    expect(model.getBlock('c1')).toBeNull()
    expect(model.getBlock('d1')).toEqual({ id: 'd1', kind: 'diagram', attrs: { source: 'graph', id: 'd1' } })
  })

  it('appends when the old id is not held', () => {
    const model = seeded()
    model.applyChange(change.replaced('ghost', 'd1', 'diagram', {}))
    expect(model.getOrder()).toEqual(['p1', 'c1', 'a1', 'd1'])
  })

  it('reports both ids as changed', () => {
    const model = seeded()
    const rec = recorder()
    model.subscribe(rec)
    model.applyChange(change.replaced('c1', 'd1', 'diagram', {}))
    expect(rec.seen[1].blockIds).toEqual(['c1', 'd1'])
    expect(rec.seen[1].orderChanged).toBe(true)
    expect(rec.seen[1].replaced).toEqual(['d1'])
  })

  // The same id on both sides is a block Go REWROTE in place — a transform, or a
  // text edit it executed on the client's behalf. It keeps its slot, and the cue
  // NAMES it replaced: the node that arrived is the whole truth for that block,
  // not a patch onto what the reader holds.
  it('keeps the slot when the id is unchanged, and still names the block replaced', () => {
    const model = seeded()
    const rec = recorder()
    model.subscribe(rec)
    model.applyChange(change.replaced('p1', 'p1', 'prose', { content: 'the cat' }))
    expect(model.getOrder()).toEqual(['p1', 'c1', 'a1'])
    expect(model.getBlock('p1')).toEqual({ id: 'p1', kind: 'prose', attrs: { content: 'the cat', id: 'p1' } })
    expect(rec.seen[1]).toEqual({ blockIds: ['p1'], orderChanged: false, replaced: ['p1'] })
  })

  it('ignores a replace that names no new id', () => {
    const model = seeded()
    model.applyChange(change.replaced('c1', '', 'diagram', {}))
    expect(model.getOrder()).toEqual(['p1', 'c1', 'a1'])
  })
})

describe('ContainerModel fold — updated', () => {
  it('takes the attrs whole, keeping the kind when the change names none', () => {
    const model = seeded()
    model.applyChange(change.updated('a1', '', { question: 'Q?', status: 'COMPLETE', answer: 'A.' }))
    expect(model.getBlock('a1')).toEqual({
      id: 'a1', kind: 'ai-block', attrs: { question: 'Q?', status: 'COMPLETE', answer: 'A.', id: 'a1' },
    })
    model.applyChange(change.updated('a1', '', { status: 'FAILED' }))
    expect(model.getBlock('a1').attrs).toEqual({ status: 'FAILED', id: 'a1' })
  })

  it('leaves order alone', () => {
    const model = seeded()
    const rec = recorder()
    model.subscribe(rec)
    model.applyChange(change.updated('a1', '', { status: 'COMPLETE' }))
    expect(model.getOrder()).toEqual(['p1', 'c1', 'a1'])
    expect(rec.seen[1]).toEqual({ blockIds: ['a1'], orderChanged: false, replaced: [] })
  })

  it('is a no-op for an id the container never held', () => {
    const model = seeded()
    const rec = recorder()
    model.subscribe(rec)
    model.applyChange(change.updated('ghost', '', { status: 'COMPLETE' }))
    expect(model.getBlock('ghost')).toBeNull()
    expect(rec.seen).toHaveLength(1)
  })
})

describe('ContainerModel fold — removed', () => {
  it('drops the id from the order and the nodes', () => {
    const model = seeded()
    model.applyChange(change.removed('c1'))
    expect(model.getOrder()).toEqual(['p1', 'a1'])
    expect(model.getBlock('c1')).toBeNull()
  })

  it('reports the removed id, with the order changed', () => {
    const model = seeded()
    const rec = recorder()
    model.subscribe(rec)
    model.applyChange(change.removed('c1'))
    expect(rec.seen[1]).toEqual({ blockIds: ['c1'], orderChanged: true, replaced: [] })
  })

  it('is a no-op for an id the container never held, and for an id-less change', () => {
    const model = seeded()
    const rec = recorder()
    model.subscribe(rec)
    model.applyChange(change.removed('ghost'))
    model.applyChange({ kind: ChangeKind.ChangeRemoved })
    expect(model.getOrder()).toEqual(['p1', 'c1', 'a1'])
    expect(rec.seen).toHaveLength(1)
  })

  it('retires the id for good — a later attrs update has nothing to merge onto', () => {
    const model = seeded()
    model.applyChange(change.removed('c1'))
    model.applyChange(change.updated('c1', '', { source: 'x=2' }))
    expect(model.getBlock('c1')).toBeNull()
  })
})

describe('ContainerModel fold — order', () => {
  it('installs the whole new order without touching the nodes', () => {
    const model = seeded()
    model.applyChange(change.order(['a1', 'p1', 'c1']))
    expect(model.getOrder()).toEqual(['a1', 'p1', 'c1'])
    expect(model.getBlock('c1')).toEqual({ id: 'c1', kind: 'code', attrs: { source: 'x=1', id: 'c1' } })
  })

  it('reports an order change naming no block — nothing arrived or left', () => {
    const model = seeded()
    const rec = recorder()
    model.subscribe(rec)
    model.applyChange(change.order(['a1', 'p1', 'c1']))
    expect(rec.seen[1]).toEqual({ blockIds: [], orderChanged: true, replaced: [] })
  })

  it('drops a name it has no node for', () => {
    const model = seeded()
    model.applyChange(change.order(['a1', 'ghost', 'p1', 'c1']))
    expect(model.getOrder()).toEqual(['a1', 'p1', 'c1'])
    expect(model.getBlock('ghost')).toBeNull()
  })

  it('installs an empty order, and ignores a change carrying no order at all', () => {
    const model = seeded()
    model.applyChange(change.order([]))
    expect(model.getOrder()).toEqual([])
    model.applyChange({ kind: ChangeKind.ChangeOrder })
    expect(model.getOrder()).toEqual([])
  })

  it('takes the order from the change, not from a copy the caller keeps mutating', () => {
    const model = seeded()
    const order = change.order(['a1', 'p1', 'c1'])
    model.applyChange(order)
    order.order.push('p1')
    expect(model.getOrder()).toEqual(['a1', 'p1', 'c1'])
  })
})

// ── mergeOrder ───────────────────────────────────────────────────────────────
// The ONE reading of a partial order statement, shared by both providers: a
// surface can only name what it paints, so a statement is a subsequence, and what
// gets installed is that subsequence merged into the container's full order.

describe('ContainerModel.mergeOrder', () => {
  it.each([
    ['a full permutation, as itself', ['a1', 'p1', 'c1'], ['a1', 'p1', 'c1']],
    ['a subsequence into the slots those ids occupy', ['a1', 'p1'], ['a1', 'c1', 'p1']],
    ['two neighbours swapped, leaving the third alone', ['c1', 'p1'], ['c1', 'p1', 'a1']],
    ['a single id — which changes nothing', ['c1'], null],
    ['a subsequence already in the order held', ['p1', 'a1'], null],
    ['the whole order, unchanged', ['p1', 'c1', 'a1'], null],
    ['an empty statement, which says nothing', [], null],
  ])('reads %s', (_name, want, order) => {
    expect(seeded().mergeOrder(want)).toEqual({ held: true, order })
  })

  it('refuses the WHOLE statement when it names an id the container does not hold', () => {
    // A stranger is indistinguishable from a statement about a container that has
    // since moved on, and half of a stale statement is not better than none.
    expect(seeded().mergeOrder(['a1', 'ghost'])).toEqual({ held: false, order: null })
    expect(seeded().mergeOrder(['ghost'])).toEqual({ held: false, order: null })
  })

  it('is a READ — it states an order without installing one', () => {
    const model = seeded()
    model.mergeOrder(['a1', 'p1'])
    expect(model.getOrder()).toEqual(['p1', 'c1', 'a1'])
  })
})

describe('ContainerModel fold — unknown changes', () => {
  it('drops a change of no kind it knows, without a cue', () => {
    const model = seeded()
    const rec = recorder()
    model.subscribe(rec)
    model.applyChange(/** @type {any} */ ({ kind: 'invented', id: 'c1' }))
    model.applyChange(/** @type {any} */ (undefined))
    expect(rec.seen).toHaveLength(1)
    expect(model.getOrder()).toEqual(['p1', 'c1', 'a1'])
  })
})

describe('ContainerModel.applyBlockChanged', () => {
  it.each([
    ['updates a block it holds, in its slot',
      { uuid: 'doc-1', block: { id: 'a1', kind: 'ai-block', attrs: { status: 'COMPLETE' } } },
      ['p1', 'c1', 'a1'], { a1: { status: 'COMPLETE', id: 'a1' } }, [{ blockIds: ['a1'], orderChanged: false, replaced: [] }]],
    ['replaces the block in the slot `replaces` names',
      { uuid: 'doc-1', block: { id: 'd1', kind: 'diagram', attrs: { source: 'g' } }, replaces: 'c1' },
      ['p1', 'd1', 'a1'], { d1: { source: 'g', id: 'd1' }, c1: null }, [{ blockIds: ['c1', 'd1'], orderChanged: true, replaced: ['d1'] }]],
    ['holds back a change to a block it does not hold',
      { uuid: 'doc-1', block: { id: 'ghost', kind: 'code', attrs: {} } },
      ['p1', 'c1', 'a1'], { ghost: null }, []],
    ['holds back a replacement of a block it does not hold',
      { uuid: 'doc-1', block: { id: 'd1', kind: 'diagram', attrs: {} }, replaces: 'ghost' },
      ['p1', 'c1', 'a1'], { d1: null }, []],
  ])('%s', (_, changed, order, attrs, cues) => {
    const model = seeded()
    const rec = recorder()
    model.subscribe(rec)
    model.applyBlockChanged(/** @type {any} */ (changed))
    expect(model.getOrder()).toEqual(order)
    for (const [id, want] of Object.entries(attrs)) expect(model.getBlock(id)?.attrs ?? null).toEqual(want)
    expect(rec.seen.slice(1)).toEqual(cues)
  })

  /** A change no page call made to block `id`, its status `status`.
   *  @param {string} id @param {string} status @param {string} [replaces] */
  const changedTo = (id, status, replaces) =>
    /** @type {any} */ ({ uuid: 'doc-1', block: { id, kind: 'ai-block', attrs: { status } }, ...(replaces ? { replaces } : {}) })
  /** @param {string} id @returns {any} the block arriving by a page call's answer */
  const answered = (id) => change.inserted(id, 'ai-block', { status: 'PENDING' }, 3)

  it.each([
    ['a change waiting for a block is folded when the block arrives by an answer',
      (/** @type {ContainerModel} */ m) => { m.applyBlockChanged(changedTo('n1', 'COMPLETE')); m.applyChange(answered('n1')) },
      { n1: 'COMPLETE' }],
    ['the latest change waiting for a block replaces an earlier one',
      (/** @type {ContainerModel} */ m) => {
        m.applyBlockChanged(changedTo('n1', 'RUNNING'))
        m.applyBlockChanged(changedTo('n1', 'COMPLETE'))
        m.applyChange(answered('n1'))
      },
      { n1: 'COMPLETE' }],
    ['a replacement waiting for the block it replaces is folded when that block arrives',
      (/** @type {ContainerModel} */ m) => { m.applyBlockChanged(changedTo('d1', 'COMPLETE', 'n1')); m.applyChange(answered('n1')) },
      { n1: null, d1: 'COMPLETE' }],
    ['a change waiting for a block a load holds is folded after the load',
      (/** @type {ContainerModel} */ m) => {
        m.applyBlockChanged(changedTo('n1', 'COMPLETE'))
        m.applyLoad({ uuid: 'doc-1', blocks: [{ id: 'n1', kind: 'ai-block', attrs: { status: 'PENDING' } }] })
      },
      { n1: 'COMPLETE' }],
    ['a load drops every change waiting for a block it does not hold',
      (/** @type {ContainerModel} */ m) => {
        m.applyBlockChanged(changedTo('n1', 'COMPLETE'))
        m.applyLoad({ uuid: 'doc-1', blocks: [] })
        m.applyChange(answered('n1'))
      },
      { n1: 'PENDING' }],
    ['a change to a block removed is not folded, and brings it back by no later arrival',
      (/** @type {ContainerModel} */ m) => {
        m.applyChange(change.removed('a1'))
        m.applyBlockChanged(changedTo('a1', 'COMPLETE'))
        m.applyChange(change.removed('a1'))
        m.applyChange(answered('a1'))
      },
      { a1: 'PENDING' }],
    ['a replacement waiting for a block removed goes with it',
      (/** @type {ContainerModel} */ m) => {
        m.applyBlockChanged(changedTo('d1', 'COMPLETE', 'n1'))
        m.applyChange(change.removed('n1'))
        m.applyChange(answered('n1'))
      },
      { n1: 'PENDING', d1: null }],
  ])('%s', (_, steps, statuses) => {
    const model = seeded()
    steps(model)
    for (const [id, want] of Object.entries(statuses)) expect(model.getBlock(id)?.attrs.status ?? null).toBe(want)
  })
})

describe('ContainerModel abilities', () => {
  it('keeps the load answer\'s abilities, frozen, and is empty when the answer has none', () => {
    const model = new ContainerModel('chat-1', 'chat')
    expect(model.getAbilities()).toEqual({})
    model.applyLoad({ uuid: 'chat-1', blocks: [], abilities: { find: true, replace: false } })
    expect(model.getAbilities()).toEqual({ find: true, replace: false })
    expect(Object.isFrozen(model.getAbilities())).toBe(true)
  })
})

describe('ContainerModel container meta', () => {
  it('holds the load answer\'s .meta, frozen, each value a string; none before an answer carries one, and the held one kept by an answer that carries none', () => {
    const model = new ContainerModel('nb-1', 'digital-note')
    model.applyLoad({ uuid: 'nb-1', blocks: [], meta: { uuid: 'nb-1', note_title: 'Ideas', note_page_aspect: '0.75' } })
    expect(model.getMeta()).toEqual({ uuid: 'nb-1', note_title: 'Ideas', note_page_aspect: '0.75' })
    expect(Object.isFrozen(model.getMeta())).toBe(true)
    model.applyLoad({ uuid: 'nb-1', blocks: [] })
    expect(model.getMeta()).toEqual({ uuid: 'nb-1', note_title: 'Ideas', note_page_aspect: '0.75' })
    expect(seeded().getMeta()).toBeNull()
  })

  it('ignores a block-attrs-updated naming the container\'s own uuid, which is no block it holds', () => {
    const model = new ContainerModel('nb-1', 'digital-note')
    model.applyLoad({ uuid: 'nb-1', blocks: [{ id: 'pg1', kind: 'ink-page', attrs: {} }], meta: { note_title: 'Ideas' } })
    const rec = recorder()
    model.subscribe(rec)
    model.applyChange(change.updated('nb-1', '', { note_title: 'Renamed' }))
    expect(model.getMeta()).toEqual({ note_title: 'Ideas' })
    expect(model.getBlock('nb-1')).toBeNull()
    expect(rec.seen).toHaveLength(1)
  })
})

describe('ContainerModel — applyContainerUpdate', () => {
  const LOADED = { uuid: 'nb-1', name: 'Ideas', blocks: [{ id: 'pg1', kind: 'ink-page', attrs: {} }],
    meta: { uuid: 'nb-1', note_title: 'Ideas', note_synced_seq: '4', note_page_aspect: '0.75' } }
  const NO_BLOCK = { blockIds: [], orderChanged: false, replaced: [] }

  it.each([
    ['a new name and meta',
      { name: 'Kitchen', meta: { ...LOADED.meta, display_name: 'Kitchen' } },
      'Kitchen', { ...LOADED.meta, display_name: 'Kitchen' }, [NO_BLOCK]],
    ['a fact changed, the name kept',
      { name: 'Ideas', meta: { ...LOADED.meta, note_synced_seq: '5' } },
      'Ideas', { ...LOADED.meta, note_synced_seq: '5' }, [NO_BLOCK]],
    ['a key left out, which is gone',
      { name: 'Ideas', meta: { uuid: 'nb-1', note_title: 'Ideas' } },
      'Ideas', { uuid: 'nb-1', note_title: 'Ideas' }, [NO_BLOCK]],
    ['no meta, which leaves none',
      { name: 'Ideas' },
      'Ideas', null, [NO_BLOCK]],
    ['no name, which leaves none',
      { meta: LOADED.meta },
      '', LOADED.meta, [NO_BLOCK]],
    ['nothing different, keys in another order, which tells nobody',
      { name: 'Ideas', meta: { note_page_aspect: '0.75', note_synced_seq: '4', note_title: 'Ideas', uuid: 'nb-1' } },
      'Ideas', LOADED.meta, []],
  ])('replaces the name and meta whole: %s', (_, frame, name, meta, cues) => {
    const model = new ContainerModel('nb-1', 'digital-note')
    model.applyLoad(LOADED)
    const rec = recorder()
    model.subscribe(rec)
    model.applyContainerUpdate(/** @type {any} */ ({ uuid: 'nb-1', kind: 'digital-note', name: '', ...frame }))
    expect(model.getName()).toBe(name)
    expect(model.getMeta()).toEqual(meta)
    if (meta) expect(Object.isFrozen(model.getMeta())).toBe(true)
    expect(rec.seen.slice(1)).toEqual(cues)
    expect(model.getOrder()).toEqual(['pg1'])
  })

  it('ignores an update for another container', () => {
    const model = new ContainerModel('nb-1', 'digital-note')
    model.applyLoad(LOADED)
    const rec = recorder()
    model.subscribe(rec)
    model.applyContainerUpdate({ uuid: 'nb-2', kind: 'digital-note', name: 'Kitchen', meta: { note_title: 'Kitchen' } })
    expect(model.getName()).toBe('Ideas')
    expect(model.getMeta()).toEqual(LOADED.meta)
    expect(rec.seen).toHaveLength(1)
  })
})

describe('ContainerModel fold — marks', () => {
  /** One mark as a lens reads it. @param {string} quote @param {number} [occurrence] */
  const mark = (quote, occurrence) => ({
    locator: 'content', quote: quote, occurrence: occurrence || 0, grain: '',
    start: 0, end: quote.length, class: 'prose', suggestions: [],
  })

  const SPELL = Feature.FeatureSpellCheck
  const OTHER = 'find'

  /** One feature's push for one block. @param {string} feature @param {string} blockId @param {any[]} marks */
  const push = (feature, blockId, marks) => marksFound('doc-1', feature, false, [[blockId, marks]])

  /** One feature's whole result. @param {string} feature @param {Array<[string, any[]]>} blocks */
  const whole = (feature, blocks) => marksFound('doc-1', feature, true, blocks)

  /** A recorder that also hears the optional marks cue. Each cue is recorded as
   *  the triple it arrives as, so a test can assert WHOSE marks landed where.
   *  @returns {{onChanged: (c: any) => void, onMarksChanged: (f: string, id: string, m: any) => void, seen: any[], marks: any[]}} */
  const marksRecorder = () => {
    /** @type {any[]} */ const seen = []
    /** @type {any[]} */ const marks = []
    return {
      seen,
      marks,
      onChanged: (change) => { seen.push(change) },
      onMarksChanged: (feature, blockId, pushed) => { marks.push([feature, blockId, pushed]) },
    }
  }

  it('hands a block\'s mark set to the listener, and cues no container change', () => {
    const model = seeded()
    const rec = marksRecorder()
    model.subscribe(rec)
    model.applyMarks(push(SPELL, 'p1', [mark('teh')]))
    expect(rec.marks).toEqual([[SPELL, 'p1', [mark('teh')]]])
    // Marks are a reading OF the container, not a change TO it.
    expect(rec.seen).toHaveLength(1)
    expect(model.getBlock('p1')).toEqual({ id: 'p1', kind: 'prose', attrs: { content: 'hello', id: 'p1' } })
  })

  it('REPLACES the block\'s previous set rather than adding to it', () => {
    const model = seeded()
    const rec = marksRecorder()
    model.subscribe(rec)
    model.applyMarks(push(SPELL, 'p1', [mark('teh'), mark('adn')]))
    model.applyMarks(push(SPELL, 'p1', [mark('adn')]))
    expect(rec.marks[1]).toEqual([SPELL, 'p1', [mark('adn')]])
  })

  it('an empty array is the CLEAR — a corrected block loses its marks', () => {
    const model = seeded()
    const rec = marksRecorder()
    model.subscribe(rec)
    model.applyMarks(push(SPELL, 'p1', [mark('teh')]))
    model.applyMarks(push(SPELL, 'p1', []))
    expect(rec.marks[1]).toEqual([SPELL, 'p1', []])

    // …and the cleared set is not replayed to whoever subscribes next.
    const later = marksRecorder()
    model.subscribe(later)
    expect(later.marks).toEqual([])
  })

  // TWO PRODUCERS, ONE BLOCK. Each set is keyed by the feature that found it, so
  // a second producer's push neither overwrites the first's nor is cleared by it.
  it('keeps each feature\'s marks on the same block apart, clear included', () => {
    const model = seeded()
    const rec = marksRecorder()
    model.subscribe(rec)
    model.applyMarks(push(SPELL, 'p1', [mark('teh')]))
    model.applyMarks(push(OTHER, 'p1', [mark('cat')]))
    model.applyMarks(push(SPELL, 'p1', []))
    expect(rec.marks).toEqual([
      [SPELL, 'p1', [mark('teh')]],
      [OTHER, 'p1', [mark('cat')]],
      [SPELL, 'p1', []],
    ])

    // What survives is exactly the feature that was never cleared.
    const later = marksRecorder()
    model.subscribe(later)
    expect(later.marks).toEqual([[OTHER, 'p1', [mark('cat')]]])
  })

  it('replays every held set at subscribe — bootstrap, the way onChanged is', () => {
    const model = seeded()
    model.applyMarks(push(SPELL, 'p1', [mark('teh')]))
    model.applyMarks(push(OTHER, 'c1', [mark('adn')]))
    const rec = marksRecorder()
    model.subscribe(rec)
    expect(rec.marks).toEqual([[SPELL, 'p1', [mark('teh')]], [OTHER, 'c1', [mark('adn')]]])
  })

  it('keeps marks for a block the container does not hold yet — a push can outrun the load', () => {
    const model = new ContainerModel('doc-1')
    model.applyMarks(push(SPELL, 'p1', [mark('teh')]))
    model.applyLoad({ uuid: 'doc-1', blocks: [{ id: 'p1', kind: 'prose', attrs: { content: 'teh' } }] })
    const rec = marksRecorder()
    model.subscribe(rec)
    expect(rec.marks).toEqual([[SPELL, 'p1', [mark('teh')]]])
  })

  it('retires the marks of a block a load no longer holds, and keeps those of one it does', () => {
    const model = seeded()
    model.applyMarks(push(SPELL, 'p1', [mark('teh')]))
    model.applyMarks(push(OTHER, 'p1', [mark('cat')]))
    model.applyMarks(push(SPELL, 'c1', [mark('adn')]))
    model.applyLoad({ uuid: 'doc-1', blocks: [{ id: 'c1', kind: 'code', attrs: { source: 'adn' } }] })
    const rec = marksRecorder()
    model.subscribe(rec)
    expect(rec.marks).toEqual([[SPELL, 'c1', [mark('adn')]]])
  })

  it('retires a block\'s marks with the block, on remove and on a transform\'s new identity', () => {
    const model = seeded()
    model.applyMarks(push(SPELL, 'p1', [mark('teh')]))
    model.applyMarks(push(OTHER, 'p1', [mark('cat')]))
    model.applyMarks(push(SPELL, 'c1', [mark('adn')]))
    model.applyChange(change.removed('p1'))
    model.applyChange(change.replaced('c1', 'c2', 'diagram', {}))
    const rec = marksRecorder()
    model.subscribe(rec)
    expect(rec.marks).toEqual([])
  })

  it('drops a block named by no id, and a listener that cannot draw marks is not asked to', () => {
    const model = seeded()
    const plain = recorder()
    model.subscribe(plain)
    expect(() => model.applyMarks(push(SPELL, '', [mark('teh')]))).not.toThrow()
    expect(() => model.applyMarks(push('', 'p1', [mark('teh')]))).not.toThrow()
    expect(() => model.applyMarks(push(SPELL, 'p1', [mark('teh')]))).not.toThrow()
    expect(plain.seen).toHaveLength(1)
  })

  it('a complete result replaces the feature\'s whole result, clears what it left out, and keeps its order', () => {
    const model = seeded()
    /** @type {any[]} */ const results = []
    const rec = { ...marksRecorder(), onMarkResult: (/** @type {string} */ f, /** @type {any} */ r) => { results.push([f, r]) } }
    model.subscribe(rec)
    model.applyMarks(whole(OTHER, [['c1', [mark('x')]], ['p1', [mark('x'), mark('x', 1)]]]))
    model.applyMarks(whole(OTHER, [['el-9', [mark('x')]], ['c1', [mark('x')]]]))
    expect(rec.marks.slice(2)).toEqual([[OTHER, 'el-9', [mark('x')]], [OTHER, 'c1', [mark('x')]], [OTHER, 'p1', []]])
    const [feature, result] = results[results.length - 1]
    expect(feature).toBe(OTHER)
    expect(result.count).toBe(2)
    expect(result.blocks.map((/** @type {any} */ b) => b.blockId)).toEqual(['el-9', 'c1'])
    expect(model.markResult(OTHER)).toEqual(result)
  })

  it('a result that is not complete replaces only the blocks it names', () => {
    const model = seeded()
    model.applyMarks(push(SPELL, 'p1', [mark('teh')]))
    model.applyMarks(push(SPELL, 'c1', [mark('adn')]))
    model.applyMarks(push(SPELL, 'p1', []))
    expect(model.markResult(SPELL)).toEqual({ count: 1, blocks: [{ blockId: 'c1', marks: [mark('adn')] }] })
  })

  it('isolates a listener that throws on the marks cue', () => {
    const model = seeded()
    const bad = { onChanged: () => {}, onMarksChanged: () => { throw new Error('boom') } }
    const good = marksRecorder()
    model.subscribe(bad)
    model.subscribe(good)
    expect(() => model.applyMarks(push(SPELL, 'p1', [mark('teh')]))).not.toThrow()
    expect(good.marks).toHaveLength(1)
  })

  it('hands out frozen marks it owns every byte of', () => {
    const model = seeded()
    const rec = marksRecorder()
    model.subscribe(rec)
    const sent = [mark('teh')]
    model.applyMarks(push(SPELL, 'p1', sent))
    const [, , held] = rec.marks[0]
    expect(Object.isFrozen(held)).toBe(true)
    expect(Object.isFrozen(held[0])).toBe(true)
    sent[0].quote = 'mutated'
    expect(held[0].quote).toBe('teh')
  })
})

describe('ContainerModel reads are frozen copies', () => {
  it('getBlock returns a new object each call, equal but never the same', () => {
    const model = seeded()
    const a = model.getBlock('c1')
    const b = model.getBlock('c1')
    expect(a).toEqual(b)
    expect(a).not.toBe(b)
    expect(a.attrs).not.toBe(b.attrs)
  })

  it('a returned block is deeply frozen and mutating it cannot reach the model', () => {
    const model = seeded()
    const block = model.getBlock('c1')
    expect(Object.isFrozen(block)).toBe(true)
    expect(Object.isFrozen(block.attrs)).toBe(true)
    expect(() => { /** @type {any} */ (block).kind = 'diagram' }).toThrow(TypeError)
    expect(() => { /** @type {any} */ (block).attrs.source = 'mutated' }).toThrow(TypeError)
    expect(model.getBlock('c1').kind).toBe('code')
    expect(model.getBlock('c1').attrs.source).toBe('x=1')
  })

  it('getOrder returns a frozen copy that cannot be spliced into the model', () => {
    const model = seeded()
    const order = model.getOrder()
    expect(Object.isFrozen(order)).toBe(true)
    expect(() => /** @type {any} */ (order).push('nope')).toThrow(TypeError)
    expect(model.getOrder()).toEqual(['p1', 'c1', 'a1'])
  })

  it('the change cue is frozen too', () => {
    const model = seeded()
    const rec = recorder()
    model.subscribe(rec)
    expect(Object.isFrozen(rec.seen[0])).toBe(true)
    expect(Object.isFrozen(rec.seen[0].blockIds)).toBe(true)
  })
})

describe('ContainerModel owns its state', () => {
  it('copies out of the change: mutating it afterwards never reaches the model', () => {
    const model = new ContainerModel('doc-1')
    const inserted = change.inserted('i1', 'code', { meta: { lang: 'go' } }, 0)
    model.applyChange(inserted)
    inserted.block.attrs.meta.lang = 'rust'
    expect(model.getBlock('i1').attrs.meta.lang).toBe('go')
  })

  it('leaves the caller\'s answer unfrozen — freezing an argument is not this class\'s business', () => {
    const model = new ContainerModel('doc-1')
    const content = { uuid: 'doc-1', blocks: [{ id: 'p1', kind: 'prose', attrs: { meta: { tone: 'dry' } } }] }
    model.applyLoad(content)
    expect(Object.isFrozen(content.blocks[0].attrs.meta)).toBe(false)
  })

  it('refuses an attr that could not cross a process boundary', () => {
    const model = new ContainerModel('doc-1')
    expect(() => model.applyChange(change.inserted('i1', 'code', { render: () => 'nope' }, 0))).toThrow()
    expect(model.getBlock('i1')).toBeNull()
  })
})

describe('ContainerModel subscription', () => {
  it('cues a new listener with the whole container — bootstrap is the first onChanged', () => {
    const model = seeded()
    const rec = recorder()
    model.subscribe(rec)
    expect(rec.seen).toEqual([{ blockIds: ['p1', 'c1', 'a1'], orderChanged: true, replaced: [] }])
  })

  it('cues an empty container too, so a lens has one paint path', () => {
    const rec = recorder()
    new ContainerModel('doc-1').subscribe(rec)
    expect(rec.seen).toEqual([{ blockIds: [], orderChanged: true, replaced: [] }])
  })

  it('refuses a listener that does not implement onChanged', () => {
    const model = seeded()
    expect(() => model.subscribe(/** @type {any} */ ({}))).toThrow(ContractViolation)
    expect(() => model.subscribe(/** @type {any} */ (null))).toThrow(ContractViolation)
  })

  it('emits POST-FOLD: the handler already reads the new state', () => {
    const model = seeded()
    /** @type {any[]} */
    const readDuring = []
    const rec = recorder(() => {
      readDuring.push({ order: model.getOrder(), block: model.getBlock('i1') })
    })
    model.subscribe(rec)
    model.applyChange(change.inserted('i1', 'code', { source: 'new' }, 0))
    expect(readDuring[1].order).toEqual(['i1', 'p1', 'c1', 'a1'])
    expect(readDuring[1].block.attrs.source).toBe('new')
  })

  it('fans one cue out to every listener', () => {
    const model = seeded()
    const a = recorder()
    const b = recorder()
    model.subscribe(a)
    model.subscribe(b)
    model.applyChange(change.updated('a1', '', { status: 'COMPLETE' }))
    expect(a.seen).toHaveLength(2)
    expect(b.seen).toHaveLength(2)
  })

  it('unsubscribe stops the cues; unsubscribing an unknown listener is inert', () => {
    const model = seeded()
    const rec = recorder()
    model.subscribe(rec)
    model.unsubscribe(rec)
    model.unsubscribe(recorder())
    model.applyChange(change.updated('a1', '', { status: 'COMPLETE' }))
    expect(rec.seen).toHaveLength(1)
  })

  it('isolates a throwing listener from its siblings and from the fold', () => {
    const model = seeded()
    const bad = { onChanged: () => { throw new Error('boom') } }
    const good = recorder()
    model.subscribe(bad)
    model.subscribe(good)
    expect(() => model.applyChange(change.updated('a1', '', { status: 'COMPLETE' }))).not.toThrow()
    expect(good.seen).toHaveLength(2)
    expect(model.getBlock('a1').attrs.status).toBe('COMPLETE')
  })
})

describe('ContainerModel cue shape — origin-blind', () => {
  // The cue says WHAT changed. It never says who asked, and a stray correlation
  // reappearing on it is the whole regression this pins: a lens that could read
  // one would start treating its own effects differently from everyone else's.
  it('emits exactly blockIds, orderChanged and replaced, whatever the change carried', () => {
    const model = seeded()
    const rec = recorder()
    model.subscribe(rec)
    model.applyChange({ ...change.inserted('i1', 'code', {}, 0), opId: 'op-7' })
    model.applyChange(change.updated('i1', '', { status: 'COMPLETE' }))
    model.applyChange(change.replaced('i1', 'd1', 'diagram', {}))
    model.applyChange(change.order(['d1', 'p1', 'c1', 'a1']))
    model.applyChange(change.removed('d1'))
    model.applyLoad({ uuid: 'doc-1', blocks: [{ id: 'p1', kind: 'prose', attrs: {} }] })

    expect(rec.seen).toHaveLength(7) // the subscribe cue, then one per fold
    for (const cue of rec.seen) {
      expect(Object.keys(cue).sort()).toEqual(['blockIds', 'orderChanged', 'replaced'])
    }
  })
})
