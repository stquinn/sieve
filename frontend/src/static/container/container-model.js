// @ts-check
// The client's follower model of ONE container.
//
// It is a FOLD over the wire shapes that already exist: the load answer is the
// initial state, and the document channel's render-backs and the workspace's
// `container-updated` maintain it. There is no
// serialized-container frame and deliberately no optimistic apply path — Go
// leads, this follows, and an intent shows up here only as the effect Go echoed
// back.
//
// Reads hand out frozen deep COPIES. That is not defensiveness about callers: the
// same contract has to survive being served across a process boundary later,
// where a reference is not a thing that can be returned.

import { ContractViolation } from '../contract/sieve-block.js'
import { DocumentFrame } from '../generated/protocol.js'

/**
 * One child of the container, as JSON-shaped data.
 *
 * `text` is the block's own SERIALIZED form, present only when Go volunteered it,
 * which it does on a create. Deriving it is a processor's job on the Go side, so
 * there is no client path to it and no way to refresh it. Its one consumer is a
 * WHOLE-CONTENT lens: while a verbatim buffer is the authority, a block arriving
 * has to reach the BUFFER or it is lost by both the save and the flip back, and
 * this is the only projection of a single block that exists. It is a field rather
 * than an attr because it is not part of the block's state — nothing patches it,
 * and it must never travel back.
 *
 * @typedef {object} BlockNode
 * @property {string} id
 * @property {string} kind
 * @property {Record<string, any>} attrs  the opaque kind payload; carries `id`
 * @property {string} [text]  the block's serialized form, when Go volunteered it
 */

/**
 * What changed in one fold step. contract/container-update-listener.js holds
 * the semantics of every field.
 *
 * @typedef {object} ContainerChange
 * @property {ReadonlyArray<string>} blockIds  ids whose node arrived, changed or left
 * @property {boolean} orderChanged
 * @property {ReadonlyArray<string>} replaced  ids whose node this fold replaced whole
 */

/**
 * What a lens implements to consume container state. `onMarksChanged` is
 * optional; contract/container-update-listener.js holds the semantics of both.
 *
 * @typedef {import('../contract/container-update-listener.js').SieveTextMark} SieveTextMark
 *
 * @typedef {object} ContainerUpdateListener
 * @property {(change: Readonly<ContainerChange>) => void} onChanged
 * @property {((feature: string, blockId: string, marks: ReadonlyArray<Readonly<SieveTextMark>>) => void)} [onMarksChanged]
 * @property {((feature: string, result: Readonly<MarkResult>) => void)} [onMarkResult]
 *
 * @typedef {import('../contract/container-update-listener.js').MarkResult} MarkResult
 */

/**
 * The load answer this model seeds from — `load-content` / `wysiwyg-content` read
 * as data.
 *
 * @typedef {object} ContainerContent
 * @property {string} [uuid]  empty when Go found nothing, which seeds an empty container
 * @property {string} [name]  what the container is called; absent from an answer that does not say, which leaves the name held
 * @property {Array<{id?: string, kind?: string, attrs?: Record<string, any>}>} [blocks]
 * @property {Record<string, boolean>} [abilities]  what can be done with the container's text, by ability word; absent leaves what is held
 * @property {Record<string, string>} [meta]  the container's whole .meta, as strings; absent from an answer that does not say, which leaves the .meta held
 */

/**
 * What a container is, whole, as the workspace's `container-updated` tells it.
 *
 * @typedef {object} ContainerUpdate
 * @property {string} uuid  the container
 * @property {string} kind  its own noun: note | buffer | chat | digital-note
 * @property {string} name  what it is called now; '' when it has no name
 * @property {Record<string, string>} [meta]  its whole .meta, as strings; absent from a frame that carries none
 * @property {string} change  what changed about it, a `ContainerChange` word: what a listener filters on, never where its state is read
 * @property {boolean} edited  true while the session holding it open has content no save has written
 * @property {boolean} [created]  true on the write that made the container; absent otherwise
 */

// A block arriving without a kind is a WYSIWYG block, and the surface's own
// default for one is 'code'. Two independent defaults for the same absent field
// would put a differently-shaped block on each side of the same wire.
const DEFAULT_BLOCK_KIND = 'code'

export class ContainerModel {
  /** @type {string} */ #uuid
  /** @type {string} */ #kind
  /** @type {string} */ #name = ''
  /** @type {Readonly<Record<string, boolean>>} */ #abilities = Object.freeze({})
  /** @type {Readonly<Record<string, string>>|null} */ #meta = null
  /** @type {string[]} */ #order = []
  /** @type {Map<string, Readonly<BlockNode>>} */ #nodes = new Map()
  /** @type {Map<string, Map<string, ReadonlyArray<Readonly<SieveTextMark>>>>} feature →
   *  blockId → what that producer found in the block's text. Server-pushed and
   *  never computed here, replaced whole per (feature, block), and kept for ids
   *  this container does not (yet) hold: a mark set can outrun the load answer
   *  that names its block, and dropping it would lose a mark nothing would push
   *  again.
   *
   *  KEYED BY FEATURE FIRST: two producers reading the same block are two
   *  independent answers, and each replaces only its own. */
  #marks = new Map()
  /** @type {Set<ContainerUpdateListener>} */ #listeners = new Set()

  /**
   * @param {string} uuid
   * @param {string} [kind]  the container's kind as a DATA word, the noun the server states ('note', 'chat', 'digital-note', or for a node served as its one block that block's kind, …);
   *   affordances read it, nothing subclasses on it
   */
  constructor(uuid, kind = 'note') {
    if (!uuid) throw new ContractViolation('ContainerModel: uuid is required')
    this.#uuid = uuid
    this.#kind = kind || 'note'
  }

  /** @returns {string} */
  getUuid() { return this.#uuid }

  /** @returns {string} */
  getKind() { return this.#kind }

  /** What can be done with the container's text, by ability word, as the load
   *  answer stated it; an absent word is false. It does not change while the
   *  container is open.
   *  @returns {Readonly<Record<string, boolean>>} */
  getAbilities() { return this.#abilities }

  /** @returns {string} what the container is called; '' when it has no name */
  getName() { return this.#name }

  /** The container's .meta, what it is apart from its blocks, as the last load
   *  answer carrying one or the last `applyContainerUpdate` gave it; null before
   *  either did.
   *  @returns {Readonly<Record<string, string>>|null} */
  getMeta() { return this.#meta ? Object.freeze({ ...this.#meta }) : null }

  /** @returns {ReadonlyArray<string>} the child ids in container order */
  getOrder() { return Object.freeze(this.#order.slice()) }

  /** @param {string} id @returns {Readonly<BlockNode>|null} */
  getBlock(id) {
    const node = id ? this.#nodes.get(id) : undefined
    return node ? this.#deepFreeze(structuredClone(node)) : null
  }

  /**
   * The container's COMPLETE order implied by a statement about SOME of its
   * children — a read, not a write.
   *
   * A statement may be a subsequence: a surface can only name what it paints, and
   * a container also holds children no surface draws (a question's reference
   * elements). The named ids take the stated sequence in the slots they
   * collectively occupy; every unnamed id keeps its place. So a partial statement
   * says what it means — the relative order of these — and never what it does not.
   *
   * @param {ReadonlyArray<string>} order the ids being placed, in the order wanted
   * @returns {{held: boolean, order: string[]|null}} `held` is false when the
   *   statement names an id this container does not hold, which makes the whole of
   *   it unusable: a stranger is indistinguishable from a stale statement about a
   *   container that has since moved on. `order` is the full order to install, or
   *   null when there is nothing to install — an empty statement, or one that
   *   merges to the order already held.
   */
  mergeOrder(order) {
    const want = Array.from(order || [])
    const held = this.#order
    if (!want.every((id) => held.indexOf(id) >= 0)) return { held: false, order: null }
    if (!want.length) return { held: true, order: null }
    const named = new Set(want)
    let next = 0
    const merged = held.map((id) => (named.has(id) ? want[next++] : id))
    if (merged.every((id, i) => id === held[i])) return { held: true, order: null }
    return { held: true, order: merged }
  }

  /** Registers a listener and immediately cues it with the whole container:
   *  bootstrap is not a separate handshake, it is the first `onChanged`, so a lens
   *  has exactly one read-and-paint path. Marks bootstrap the same way — every
   *  set this model already holds is cued — so a lens mounting onto a container
   *  that was checked before it arrived draws the same as one that was there.
   *  @param {ContainerUpdateListener} listener */
  subscribe(listener) {
    if (!listener || typeof listener.onChanged !== 'function') {
      throw new ContractViolation('ContainerModel.subscribe: listener must implement onChanged')
    }
    this.#listeners.add(listener)
    this.#deliver(listener, this.#change(this.#order, true))
    for (const [feature, held] of this.#marks) {
      for (const [blockId, marks] of held) this.#deliverMarks(listener, feature, blockId, marks)
      this.#deliverResult(listener, feature, this.markResult(feature))
    }
  }

  /** @param {ContainerUpdateListener} listener */
  unsubscribe(listener) { this.#listeners.delete(listener) }

  /** Seeds the whole container from a load answer — a RESET, not a merge. The
   *  answer is the complete truth at that moment, so it is the one inbound shape
   *  that can retire a child this model still holds without naming it.
   *  @param {ContainerContent} content */
  applyLoad(content) {
    const c = content || {}
    if (c.uuid && c.uuid !== this.#uuid) {
      throw new ContractViolation(
        'ContainerModel.applyLoad: content for ' + c.uuid + ' loaded into the model for ' + this.#uuid)
    }
    /** @type {string[]} */
    const order = []
    /** @type {Map<string, Readonly<BlockNode>>} */
    const nodes = new Map()
    for (const b of c.blocks || []) {
      if (!b || !b.id) continue
      order.push(b.id)
      nodes.set(b.id, this.#node(b.id, b.kind, b.attrs))
    }
    this.#order = order
    this.#nodes = nodes
    if (typeof c.name === 'string') this.#name = c.name
    if (c.abilities && typeof c.abilities === 'object') this.#abilities = Object.freeze({ ...c.abilities })
    if (c.meta && typeof c.meta === 'object') this.#meta = this.#metaOf(c.meta)
    this.#emit(order, true)
  }

  /**
   * Folds one document-channel render-back. Frames this model does not claim are
   * dropped in silence — it shares its channel with acks, mode replies and the
   * ping watchdog. A frame's ORIGIN is not read here and not carried out.
   * @param {Record<string, any>} frame
   */
  applyFrame(frame) {
    const f = frame || {}
    if (f.type === DocumentFrame.INSERT_BLOCK) this.#applyInsert(f)
    else if (f.type === DocumentFrame.REPLACE_BLOCK) this.#applyReplace(f)
    else if (f.type === DocumentFrame.BLOCK_ATTRS_UPDATED) this.#applyAttrs(f)
    else if (f.type === DocumentFrame.REMOVE_BLOCK) this.#applyRemove(f)
    else if (f.type === DocumentFrame.ORDER_CHANGED) this.#applyOrderChanged(f)
    else if (f.type === DocumentFrame.TEXT_MARKS) this.#applyMarks(f)
  }

  /** Takes a workspace `container-updated` for this container, what it is
   *  itself, whole: its name and its .meta replace those held, an absent meta
   *  leaving it none. An update for another container is ignored. The cue names
   *  no block, and nothing is cued when neither differs from what is held.
   *  @param {Readonly<ContainerUpdate>} update */
  applyContainerUpdate(update) {
    if (!update || update.uuid !== this.#uuid) return
    const name = String(update.name || '')
    const meta = this.#metaOf(update.meta)
    if (name === this.#name && this.#sameValue(meta, this.#meta)) return
    this.#name = name
    this.#meta = meta
    this.#emit([], false)
  }

  /** A .meta as the wire carries it, frozen, each value a string; null for none.
   *  @param {unknown} meta @returns {Readonly<Record<string, string>>|null} */
  #metaOf(meta) {
    if (!meta || typeof meta !== 'object') return null
    /** @type {Record<string, string>} */
    const held = {}
    for (const [key, value] of Object.entries(meta)) held[key] = String(value)
    return Object.freeze(held)
  }

  /**
   * Folds one feature's `text-marks` frame. A COMPLETE frame is the feature's
   * whole result and replaces everything held for it, in the order it came: a
   * block held before and absent now is cleared. Any other frame replaces what
   * is held for the blocks it names, and nothing else. Each block whose marks
   * the frame touched is handed to `onMarksChanged`, then the feature's result
   * as it now stands to `onMarkResult`. Marks are not folded into the block: a
   * mark is a reading OF a block, it never travels back.
   * @param {Record<string, any>} f
   */
  #applyMarks(f) {
    if (!f.feature) return
    /** @type {Array<{blockId: string, marks: ReadonlyArray<Readonly<SieveTextMark>>}>} */
    const named = []
    for (const b of Array.isArray(f.blocks) ? f.blocks : []) {
      if (!b || !b.blockId) continue
      /** @type {SieveTextMark[]} */
      const cloned = structuredClone(b.marks || [])
      named.push({ blockId: b.blockId, marks: this.#deepFreeze(cloned) })
    }
    const before = this.#marks.get(f.feature) || new Map()
    const held = f.complete ? new Map() : new Map(before)
    for (const b of named) {
      if (b.marks.length) held.set(b.blockId, b.marks)
      else held.delete(b.blockId)
    }
    if (held.size) this.#marks.set(f.feature, held)
    else this.#marks.delete(f.feature)

    /** @type {ReadonlyArray<Readonly<SieveTextMark>>} */
    const none = Object.freeze([])
    const touched = named.slice()
    if (f.complete) {
      for (const blockId of before.keys()) {
        if (!held.has(blockId) && !named.some((b) => b.blockId === blockId)) touched.push({ blockId, marks: none })
      }
    }
    const result = this.markResult(f.feature)
    for (const listener of this.#listeners) {
      for (const b of touched) this.#deliverMarks(listener, f.feature, b.blockId, b.marks)
      this.#deliverResult(listener, f.feature, result)
    }
  }

  /**
   * One feature's result as this model holds it: the blocks with marks, in the
   * order the host sent them, and how many marks they hold.
   * @param {string} feature @returns {Readonly<MarkResult>}
   */
  markResult(feature) {
    const held = this.#marks.get(feature) || new Map()
    const blocks = []
    let count = 0
    for (const [blockId, marks] of held) {
      blocks.push(Object.freeze({ blockId, marks }))
      count += marks.length
    }
    return Object.freeze({ count, blocks: Object.freeze(blocks) })
  }

  /** Retires every feature's marks on a block the container no longer holds.
   *  @param {string} blockId */
  #forgetMarks(blockId) {
    for (const [feature, held] of this.#marks) {
      if (!held.delete(blockId)) continue
      if (!held.size) this.#marks.delete(feature)
    }
  }

  /** @param {Record<string, any>} f */
  #applyInsert(f) {
    if (!f.id) return
    const node = this.#node(f.id, f.kind, f.attrs, f.markdown)
    const known = this.#order.indexOf(f.id) >= 0
    this.#nodes.set(f.id, node)
    if (!known) this.#order.splice(this.#positionFor(f.index), 0, f.id)
    this.#emit([f.id], !known)
  }

  /**
   * Installs a block the host REWROTE, in the slot the old one held. The node is
   * taken WHOLE — this frame is not a patch — so the cue names it replaced and a
   * lens holding its own copy of that block's content takes this one.
   *
   * The ids may be the same block (a transform, a text edit Go executed) or two
   * (a transform that minted a fresh identity), and only the second retires an
   * id: whatever still has to ROUTE for it is the transport's business.
   * @param {Record<string, any>} f
   */
  #applyReplace(f) {
    if (!f.newId) return
    const node = this.#node(f.newId, f.newKind, f.attrs)
    this.#nodes.set(f.newId, node)
    if (f.newId === f.oldId) { this.#emit([f.newId], false, [f.newId]); return }

    const at = f.oldId ? this.#order.indexOf(f.oldId) : -1
    if (at >= 0) this.#order[at] = f.newId
    else this.#order.push(f.newId)
    if (f.oldId) { this.#nodes.delete(f.oldId); this.#forgetMarks(f.oldId) }
    this.#emit(f.oldId ? [f.oldId, f.newId] : [f.newId], true, [f.newId])
  }

  /** An update of a block this container holds merges into its node; one naming
   *  any other id, the container's own uuid included, changes nothing.
   *  @param {Record<string, any>} f */
  #applyAttrs(f) {
    const prior = f.id ? this.#nodes.get(f.id) : undefined
    if (!prior) return // an id this container never held has no kind to author under
    // MERGE, though Go documents this frame's attrs as the full bag: a partial bag
    // must not silently erase the keys it omits, and a full one makes the merge an
    // identity anyway.
    this.#nodes.set(f.id, this.#node(f.id, prior.kind, Object.assign({}, prior.attrs, f.attrs)))
    this.#emit([f.id], false)
  }

  /** @param {Record<string, any>} f */
  #applyRemove(f) {
    if (!f.id || !this.#nodes.has(f.id)) return // an id this container never held has nothing to retire
    const at = this.#order.indexOf(f.id)
    if (at >= 0) this.#order.splice(at, 1)
    this.#nodes.delete(f.id)
    this.#forgetMarks(f.id)
    this.#emit([f.id], at >= 0)
  }

  /**
   * Installs the container's complete new child order. A name this model has no
   * node for is dropped: it is a position that cannot be painted, and the next
   * load answer repairs it. Ids it does NOT name are left alone — a block leaves
   * by remove-block, and Go echoes only permutations of what the container holds.
   * @param {Record<string, any>} f
   */
  #applyOrderChanged(f) {
    if (!Array.isArray(f.order)) return
    this.#order = f.order.filter((id) => this.#nodes.has(id))
    this.#emit([], true)
  }

  /**
   * Authors a node from wire parts. `id` is stamped into the attrs bag as well as
   * the field, because the bag is what a renderer and the fenced serializer read a
   * block's identity out of. The bag is CLONED, so the model owns every byte of
   * its state, and the clone refuses a non-serializable attr at the door — this
   * state is destined to cross a process boundary intact.
   * @param {string} id @param {string} [kind] @param {Record<string, any>} [attrs]
   * @param {string} [text] the block's serialized form, when Go volunteered it
   * @returns {Readonly<BlockNode>}
   */
  #node(id, kind, attrs, text) {
    const bag = structuredClone(attrs || {})
    bag.id = id
    /** @type {BlockNode} */
    const node = { id: id, kind: kind || DEFAULT_BLOCK_KIND, attrs: bag }
    if (typeof text === 'string' && text !== '') node.text = text
    return this.#deepFreeze(node)
  }

  /** The insertion slot for a wire index; -1 and anything past the end both mean
   *  "at the end". @param {number} index @returns {number} */
  #positionFor(index) {
    const end = this.#order.length
    return typeof index === 'number' && index >= 0 && index < end ? index : end
  }

  /** @param {ReadonlyArray<string>} blockIds @param {boolean} orderChanged
   *  @param {ReadonlyArray<string>} [replaced] */
  #emit(blockIds, orderChanged, replaced) {
    const change = this.#change(blockIds, orderChanged, replaced)
    for (const listener of this.#listeners) this.#deliver(listener, change)
  }

  /** @param {ReadonlyArray<string>} blockIds @param {boolean} orderChanged
   *  @param {ReadonlyArray<string>} [replaced]
   *  @returns {Readonly<ContainerChange>} */
  #change(blockIds, orderChanged, replaced) {
    return Object.freeze({
      blockIds:     Object.freeze(blockIds.slice()),
      orderChanged: orderChanged,
      replaced:     Object.freeze((replaced || []).slice()),
    })
  }

  /** A throwing listener is isolated: the fold that produced the cue is already
   *  committed. @param {ContainerUpdateListener} listener @param {Readonly<ContainerChange>} change */
  #deliver(listener, change) {
    try { listener.onChanged(change) } catch (e) { console.error('[container-model] listener threw', e) }
  }

  /** A listener with nowhere to draw a mark does not implement the method, which
   *  is a legitimate lens and not a failure. Throwing is isolated as above.
   *  @param {ContainerUpdateListener} listener @param {string} feature
   *  @param {string} blockId
   *  @param {ReadonlyArray<Readonly<SieveTextMark>>} marks */
  #deliverMarks(listener, feature, blockId, marks) {
    if (typeof listener.onMarksChanged !== 'function') return
    try { listener.onMarksChanged(feature, blockId, marks) } catch (e) { console.error('[container-model] listener threw', e) }
  }

  /** As #deliverMarks, for a feature's whole result.
   *  @param {ContainerUpdateListener} listener @param {string} feature
   *  @param {Readonly<MarkResult>} result */
  #deliverResult(listener, feature, result) {
    if (typeof listener.onMarkResult !== 'function') return
    try { listener.onMarkResult(feature, result) } catch (e) { console.error('[container-model] listener threw', e) }
  }

  /** Whether two JSON-shaped values hold the same data, keys in any order.
   *  @param {any} a @param {any} b @returns {boolean} */
  #sameValue(a, b) {
    if (a === b) return true
    if (!a || !b || typeof a !== 'object' || typeof b !== 'object') return false
    if (Array.isArray(a) !== Array.isArray(b)) return false
    const keys = Object.keys(a)
    if (keys.length !== Object.keys(b).length) return false
    return keys.every((key) => Object.prototype.hasOwnProperty.call(b, key) && this.#sameValue(a[key], b[key]))
  }

  /**
   * @template T
   * @param {T} value @returns {Readonly<T>}
   */
  #deepFreeze(value) {
    const obj = /** @type {any} */ (value)
    if (obj && typeof obj === 'object' && !Object.isFrozen(obj)) {
      Object.freeze(obj)
      for (const key of Object.keys(obj)) this.#deepFreeze(obj[key])
    }
    return value
  }
}
