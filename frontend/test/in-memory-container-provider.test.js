// @ts-check
// in-memory-container-provider.test.js — the DRAFT container (#118), held against
// the same expectations the wire-backed provider already meets.
//
// This is an EQUIVALENCE suite. Every behaviour a lens can observe through the
// wall is asserted twice: once against the real BlockProviderAdapter, edited on
// the host's ordered editor and kept by the answers Go's calls would return, and
// once against the in-memory provider, edited on its own editor, which is its own
// authority. What the two arrangements share is the lens-visible half —
// bootstrap-on-subscribe, frozen reads, the order read — and that a view edits
// either with an ApplyOp naming the container. What they do NOT share is
// deliberate and asserted here too: the draft's editor offers no paste, no
// extraction, no transform and no text-replace, and the draft no whole-content
// half, because omission is how a capability is declined.

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { InMemoryContainerProvider } from '../src/static/container/in-memory-container-provider.js'
import { Ident } from '../src/static/ident/ident.js'
import { providerRig, change, settle } from './helpers/service-rig.js'
import { OpType } from '../src/static/generated/bindings/sieve/sieve/block/models.js'

const SEED = Object.freeze([
  { id: 'p1', kind: 'prose', attrs: { content: 'one' } },
  { id: 'c1', kind: 'code', attrs: { source: 'x=1' } },
  { id: 'p2', kind: 'prose', attrs: { content: 'two' } },
])

/** A cue recorder — the whole of what a lens hears. */
function recorder() {
  /** @type {any[]} */ const cues = []
  return { cues, onChanged: (change) => cues.push(change) }
}

/**
 * The WIRE arrangement: the real provider over a follower model, edited on the
 * rig's ordered editor, whose answers the test plays (`services.editor`).
 * Nothing here is optimistic — that is the point of the comparison.
 */
function wireArrangement() {
  const rig = providerRig({ blocks: SEED.map((b) => Object.assign({}, b)) })
  return { provider: rig.provider, editor: rig.bound.editor, bound: rig.services.editor }
}

/** The DRAFT arrangement: the same seed, edited on its own editor, and no wire at all. */
function draftArrangement() {
  const provider = new InMemoryContainerProvider({ uuid: 'doc-1', blocks: SEED.map((b) => Object.assign({}, b)) })
  return { provider, editor: provider.editor, bound: null }
}

const ARRANGEMENTS = [
  { name: 'wire-backed', make: wireArrangement },
  { name: 'in-memory', make: draftArrangement },
]

/** A create op, as a view sends one. @param {string} kind @param {Record<string, any>} attrs @param {Record<string, any>} [anchor] */
const create = (kind, attrs, anchor = {}) => Object.assign({ type: OpType.OpCreateBlock, blockId: attrs.id || '', kind, attrs }, anchor)

// ── The half both providers answer identically ───────────────────────────────

describe.each(ARRANGEMENTS)('$name provider — the read minimum', ({ make }) => {
  /** @type {any} */ let provider

  beforeEach(() => { provider = make().provider })

  it('names its container', () => {
    expect(provider.getUuid()).toBe('doc-1')
    expect(typeof provider.getKind()).toBe('string')
  })

  it('states the child order', () => {
    expect(provider.getOrder()).toEqual(['p1', 'c1', 'p2'])
  })

  it('hands out FROZEN copies, never a live reference', () => {
    const block = provider.getBlock('c1')
    expect(Object.isFrozen(block)).toBe(true)
    expect(Object.isFrozen(block.attrs)).toBe(true)
    expect(provider.getBlock('c1')).not.toBe(block)
  })

  it('stamps a block\'s own id into its attrs bag', () => {
    expect(provider.getBlock('p1').attrs.id).toBe('p1')
  })

  it('answers null for a block it does not hold', () => {
    expect(provider.getBlock('ghost')).toBeNull()
  })

  it('cues a new subscriber with the whole container — bootstrap IS the first onChanged', () => {
    const lens = recorder()
    provider.subscribe(lens)
    expect(lens.cues).toEqual([{ blockIds: ['p1', 'c1', 'p2'], orderChanged: true, replaced: [] }])
  })

  it('stops cueing an unsubscribed listener', async () => {
    const arrangement = make()
    const lens = recorder()
    arrangement.provider.subscribe(lens)
    arrangement.provider.unsubscribe(lens)
    lens.cues.length = 0
    arrangement.bound?.ApplyOp.mockResolvedValueOnce({ changes: [change.inserted('p3', 'prose', { content: 'later' }, 3)] })
    await arrangement.editor.ApplyOp('doc-1', create('prose', { content: 'later', id: 'p3' }))
    expect(arrangement.provider.getOrder()).toEqual(['p1', 'c1', 'p2', 'p3'])
    expect(lens.cues).toEqual([])
  })

  it('reads the whole order a statement about some of its children implies', () => {
    expect(provider.mergeOrder(['p2', 'p1'])).toEqual({ held: true, order: ['p2', 'c1', 'p1'] })
    expect(provider.mergeOrder(['p1', 'ghost'])).toEqual({ held: false, order: null })
  })
})

// ── Where the two arrangements differ: WHO leads ─────────────────────────────

describe('the wire-backed provider follows — an edit reaches the lens as Go\'s answer', () => {
  it('holds nothing until the answer is applied; the cue is the answer', async () => {
    const { provider, editor, bound } = wireArrangement()
    const lens = recorder()
    provider.subscribe(lens)
    lens.cues.length = 0
    /** @type {(value: any) => void} */ let answer = () => {}
    bound.ApplyOp.mockReturnValueOnce(new Promise((resolve) => { answer = resolve }))

    const made = editor.ApplyOp('doc-1', create('prose', { content: 'typed', id: 'p3' }, { afterBlockId: 'p1' }))
    await settle()
    expect(provider.getOrder()).toEqual(['p1', 'c1', 'p2'])
    expect(lens.cues).toEqual([])

    answer({ changes: [change.inserted('p3', 'prose', { content: 'typed' }, 1)] })
    await made
    expect(provider.getOrder()).toEqual(['p1', 'p3', 'c1', 'p2'])
    expect(lens.cues).toEqual([{ blockIds: ['p3'], orderChanged: true, replaced: [] }])
  })
})

describe('the in-memory provider IS the authority — its editor applies an op at once', () => {
  /** @type {InMemoryContainerProvider} */ let provider
  /** @type {ReturnType<typeof recorder>} */ let lens
  /** @param {Record<string, any>} op */
  const apply = (op) => provider.editor.ApplyOp(provider.getUuid(), op)

  beforeEach(() => {
    provider = draftArrangement().provider
    lens = recorder()
    provider.subscribe(lens)
    lens.cues.length = 0
  })

  it('applies a create and echoes the SAME cue the wire path produces, answering nothing', async () => {
    const answered = apply(create('prose', { content: 'typed', id: 'p3' }, { afterBlockId: 'p1' }))
    expect(provider.getOrder()).toEqual(['p1', 'p3', 'c1', 'p2'])
    expect(lens.cues).toEqual([{ blockIds: ['p3'], orderChanged: true, replaced: [] }])
    expect(provider.getBlock('p3')).toEqual({ id: 'p3', kind: 'prose', attrs: { content: 'typed', id: 'p3' } })
    await expect(answered).resolves.toBeUndefined()
  })

  it('ADOPTS the id the lens minted — a block born in a lens keeps its name', () => {
    const born = Ident.mint()
    apply(create('prose', { content: 'typed', id: born }))
    expect(provider.getOrder()[3]).toBe(born)
    expect(provider.getBlock(born).attrs.id).toBe(born)
  })

  it('mints a UUIDv7 for a block that arrives without one', () => {
    apply(create('prose', { content: 'unnamed' }))
    const id = provider.getOrder()[3]
    expect(Ident.valid(id)).toBe(true)
  })

  it('appends for an empty anchor and for one the container does not hold', () => {
    apply(create('prose', { id: 'a' }))
    apply(create('prose', { id: 'b' }, { afterBlockId: 'ghost' }))
    expect(provider.getOrder()).toEqual(['p1', 'c1', 'p2', 'a', 'b'])
  })

  it('puts an anchor at the FRONT there — a place, not an absence', () => {
    apply(create('prose', { id: 'a' }, { atFront: true }))
    expect(provider.getOrder()).toEqual(['a', 'p1', 'c1', 'p2'])
  })

  it('MERGES an update — a delta never erases the keys it omits', () => {
    apply({ type: OpType.OpUpdateBlock, blockId: 'c1', kind: 'code', attrs: { source: 'x=2' } })
    expect(provider.getBlock('c1').attrs).toEqual({ id: 'c1', source: 'x=2' })
    expect(lens.cues).toEqual([{ blockIds: ['c1'], orderChanged: false, replaced: [] }])
  })

  it('REPLACES a block whole under a new kind, in its slot', () => {
    apply({ type: OpType.OpReplaceBlock, blockId: 'c1', kind: 'ai-block', attrs: { answer: [] } })
    expect(provider.getOrder()).toEqual(['p1', 'c1', 'p2'])
    expect(provider.getBlock('c1')).toEqual({ id: 'c1', kind: 'ai-block', attrs: { answer: [], id: 'c1' } })
  })

  it('removes a block and says the order changed', () => {
    apply({ type: OpType.OpDeleteBlock, blockId: 'c1' })
    expect(provider.getOrder()).toEqual(['p1', 'p2'])
    expect(lens.cues).toEqual([{ blockIds: ['c1'], orderChanged: true, replaced: [] }])
  })

  it('installs a complete new order', () => {
    apply({ type: OpType.OpSetOrder, blockId: '', order: ['p2', 'p1', 'c1'] })
    expect(provider.getOrder()).toEqual(['p2', 'p1', 'c1'])
    expect(lens.cues).toEqual([{ blockIds: [], orderChanged: true, replaced: [] }])
  })

  it.each([
    ['a create naming no kind', create('', {})],
    ['an update of a block it does not hold', { type: OpType.OpUpdateBlock, blockId: 'ghost', kind: 'prose', attrs: { content: 'x' } }],
    ['a removal of a block it does not hold', { type: OpType.OpDeleteBlock, blockId: 'ghost' }],
    ['a replacement of a block it does not hold', { type: OpType.OpReplaceBlock, blockId: 'ghost', kind: 'prose', attrs: {} }],
  ])('drops %s with a warning rather than throwing mid-gesture', async (_name, op) => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    await expect(apply(op)).resolves.toBeUndefined()
    expect(lens.cues).toEqual([])
    expect(warn).toHaveBeenCalled()
    warn.mockRestore()
  })

  it('drops an op naming another container', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    provider.editor.ApplyOp('doc-2', create('prose', { id: 'a' }))
    expect(provider.getOrder()).toEqual(['p1', 'c1', 'p2'])
    warn.mockRestore()
  })

  it('names itself when it is given no name — a draft is a real container', () => {
    const bare = new InMemoryContainerProvider()
    expect(Ident.valid(bare.getUuid())).toBe(true)
    expect(bare.getOrder()).toEqual([])
  })

  it('calls itself a draft, so an affordance reading the container kind can tell', () => {
    expect(provider.getKind()).toBe('draft')
  })
})

// ── Capability is SHAPE ──────────────────────────────────────────────────────

describe('what the in-memory provider deliberately does NOT offer', () => {
  it.each(['Paste', 'Drop', 'Place', 'PasteSlice', 'Extract', 'DetectExtractions', 'ReplaceText', 'Flush', 'StopBlockJob', 'RetryBlockJob'])(
    'its editor has no %s — the absence is what removes the affordance riding it',
    (verb) => {
      const editor = /** @type {any} */ (new InMemoryContainerProvider().editor)
      expect(typeof editor[verb]).toBe('undefined')
      expect(typeof wireArrangement().editor[verb]).toBe('function')
    },
  )

  it('has no setContents — a draft has no whole-content half', () => {
    expect(typeof (/** @type {any} */ (new InMemoryContainerProvider())).setContents).toBe('undefined')
    expect(typeof (/** @type {any} */ (wireArrangement().provider)).setContents).toBe('function')
  })
})

// ── Subsequence order: a surface names only what it paints ───────────────────
//
// The draft holds an attach element no surface draws, so the order a surface
// can state is a SUBSEQUENCE. The draft's editor merges a set-order it is sent
// into its whole order, as the model's mergeOrder reads it (pinned in
// container-model.test.js), and says nothing when there is nothing to say.

const ELEMENT_SEED = Object.freeze([
  { id: 'b1', kind: 'prose', attrs: { content: 'one' } },
  { id: 'b2', kind: 'prose', attrs: { content: 'two' } },
  { id: 'at', kind: 'reference', attrs: { uri: 'sieve://x', rel: 'attach' } },
])

describe('the in-memory provider\'s set-order over a draft holding blocks no surface draws', () => {
  it.each([
    ['reorders the named subsequence, leaving the unnamed element in place', ['b2', 'b1'], ['b2', 'b1', 'at']],
    ['takes a statement naming every child as the full permutation', ['at', 'b2', 'b1'], ['at', 'b2', 'b1']],
    ['says nothing when the merge is the order already held', ['b1', 'b2'], null],
    ['says nothing about an empty statement', [], null],
    ['drops a statement naming an id the container does not hold', ['b2', 'stranger'], null],
  ])('%s', (_name, want, expected) => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const provider = new InMemoryContainerProvider({ blocks: ELEMENT_SEED.map((b) => Object.assign({}, b)) })
    const lens = recorder()
    provider.subscribe(lens)
    lens.cues.length = 0
    provider.editor.ApplyOp(provider.getUuid(), { type: OpType.OpSetOrder, blockId: '', order: want })
    expect(lens.cues.length ? Array.from(provider.getOrder()) : null).toEqual(expected)
    warn.mockRestore()
  })
})
