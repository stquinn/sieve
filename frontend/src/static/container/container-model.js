// @ts-check
// The client's follower model of ONE container.
//
// It is a FOLD: the editor's load answer is the initial state, and what is
// folded after it is what Go says changed — the changes a page call returns,
// the block a job changed, the marks inspection found, and the workspace's
// `container-updated`. There is deliberately no optimistic apply path: Go
// leads, this follows, and an intent shows up here only as the change Go
// reported.
//
// Reads hand out frozen deep COPIES. That is not defensiveness about callers: the
// same contract has to survive being served across a process boundary later,
// where a reference is not a thing that can be returned.

import { ContractViolation } from '../contract/sieve-block.js'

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
 * The load answer this model seeds from: the editor's `Content` read as data.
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

/**
 * A block as the editor serves it (`block.FrontendBlock`).
 * @typedef {{id: string, kind?: string, attrs?: Record<string, any>}} ServedBlock
 */

/**
 * One change a page call made to the container's blocks (`editor.Change`).
 * `block` is the top-level block as it stands after the call, whole.
 *
 * @typedef {object} BlockChange
 * @property {string} kind  one of ContainerModel.ChangeKind
 * @property {ServedBlock|null} [block]  the block inserted, updated or replaced
 * @property {string} [markdown]  the block's serialized form, when its kind has one
 * @property {number} [index]  where an inserted block stands among the top-level blocks
 * @property {string} [replaces]  the id of the block a replaced block took the slot of
 * @property {string} [id]  the id of the block removed
 * @property {string[]} [order]  every top-level block's id, in the order now held
 */

/**
 * A change to one block that no page call made (`editor.BlockChanged`): `block`
 * whole, in the slot of `replaces` when it names one.
 * @typedef {{uuid: string, block: ServedBlock, replaces?: string}} BlockChanged
 */

/**
 * One feature's marks (`editor.Marks`). Each block's entry and each mark are
 * spelled as Go names their fields.
 *
 * @typedef {object} MarksFound
 * @property {string} uuid
 * @property {string} feature
 * @property {boolean} complete  the feature's whole result, replacing all held for it
 * @property {Array<{BlockID: string, Marks: Array<Record<string, any>>|null}>} blocks
 */

// A block arriving without a kind is a WYSIWYG block, and the surface's own
// default for one is 'code'. Two independent defaults for the same absent field
// would put a differently-shaped block on each side of the same wire.
const DEFAULT_BLOCK_KIND = 'code'

export class ContainerModel {
  /** What one BlockChange did, as the editor's `ChangeKind` spells it. */
  static ChangeKind = Object.freeze({
    INSERTED: 'inserted',
    UPDATED: 'updated',
    REPLACED: 'replaced',
    REMOVED: 'removed',
    ORDER: 'order',
  })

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
   * Folds one change a page call made. Each change is its own cue, as each
   * would be had another view made it. A change of a kind this model does not
   * know changes nothing.
   * @param {Readonly<BlockChange>} change
   */
  applyChange(change) {
    const c = change || /** @type {BlockChange} */ ({ kind: '' })
    const block = c.block
    switch (c.kind) {
      case ContainerModel.ChangeKind.INSERTED:
        if (block) this.#applyInsert(block, c.index, c.markdown)
        break
      case ContainerModel.ChangeKind.UPDATED:
        if (block) this.#applyUpdate(block)
        break
      case ContainerModel.ChangeKind.REPLACED:
        if (block) this.#applyReplace(c.replaces || block.id, block)
        break
      case ContainerModel.ChangeKind.REMOVED:
        this.#applyRemove(c.id || '')
        break
      case ContainerModel.ChangeKind.ORDER:
        this.#applyOrderChanged(c.order)
        break
    }
  }

  /**
   * Folds a change to one block no page call made. A block in a slot of its own
   * is updated; one in the slot of `replaces` replaces it. Either way the block
   * it names must be one this model holds: any other is dropped, since the
   * next change to it states it whole again.
   * @param {Readonly<BlockChanged>} changed
   */
  applyBlockChanged(changed) {
    const block = changed && changed.block
    if (!block || !block.id) return
    if (changed.replaces) {
      if (this.#nodes.has(changed.replaces)) this.#applyReplace(changed.replaces, block)
      return
    }
    if (this.#nodes.has(block.id)) this.#applyUpdate(block)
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
   * Folds one feature's marks. A COMPLETE result replaces everything held for
   * the feature, in the order it came: a block held before and absent now is
   * cleared. Any other replaces what is held for the blocks it names, and
   * nothing else. Each block whose marks it touched is handed to
   * `onMarksChanged`, then the feature's result as it now stands to
   * `onMarkResult`. Marks are not folded into the block: a mark is a reading OF
   * a block, it never travels back.
   * @param {Readonly<MarksFound>} f
   */
  applyMarks(f) {
    if (!f || !f.feature) return
    /** @type {Array<{blockId: string, marks: ReadonlyArray<Readonly<SieveTextMark>>}>} */
    const named = []
    for (const b of Array.isArray(f.blocks) ? f.blocks : []) {
      if (!b || !b.BlockID) continue
      const marks = (b.Marks || []).map((m) => this.#markOf(m))
      named.push({ blockId: b.BlockID, marks: this.#deepFreeze(marks) })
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

  /** One mark as a lens reads it, from Go's spelling of it.
   *  @param {Record<string, any>} m @returns {SieveTextMark} */
  #markOf(m) {
    return {
      locator: String(m.Locator || ''),
      quote: String(m.Quote || ''),
      occurrence: Number(m.Occurrence || 0),
      grain: String(m.Grain || ''),
      start: Number(m.Start || 0),
      end: Number(m.End || 0),
      class: String(m.Class || ''),
      suggestions: Array.isArray(m.Suggestions) ? m.Suggestions.map(String) : [],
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

  /** An id the container already holds takes the kind and attrs `block`
   *  carries, in its own slot.
   *  @param {ServedBlock} block @param {number|undefined} index @param {string|undefined} markdown */
  #applyInsert(block, index, markdown) {
    if (!block.id) return
    const node = this.#node(block.id, block.kind, block.attrs, markdown)
    const known = this.#order.indexOf(block.id) >= 0
    this.#nodes.set(block.id, node)
    if (!known) this.#order.splice(this.#positionFor(index), 0, block.id)
    this.#emit([block.id], !known)
  }

  /** A block whose attrs changed, stated whole; one this container does not
   *  hold changes nothing. @param {ServedBlock} block */
  #applyUpdate(block) {
    const prior = block.id ? this.#nodes.get(block.id) : undefined
    if (!prior) return
    this.#nodes.set(block.id, this.#node(block.id, block.kind || prior.kind, block.attrs))
    this.#emit([block.id], false)
  }

  /**
   * Installs a block the host REWROTE, in the slot `oldId` held. The node is
   * taken WHOLE, so the cue names it replaced and a lens holding its own copy of
   * that block's content takes this one. The ids are the same block (a text edit
   * Go executed) or two (a transform that minted a fresh identity), and only the
   * second retires an id.
   * @param {string} oldId @param {ServedBlock} block
   */
  #applyReplace(oldId, block) {
    if (!block.id) return
    const node = this.#node(block.id, block.kind, block.attrs)
    this.#nodes.set(block.id, node)
    if (block.id === oldId) { this.#emit([block.id], false, [block.id]); return }

    const at = oldId ? this.#order.indexOf(oldId) : -1
    if (at >= 0) this.#order[at] = block.id
    else this.#order.push(block.id)
    if (oldId) { this.#nodes.delete(oldId); this.#forgetMarks(oldId) }
    this.#emit(oldId ? [oldId, block.id] : [block.id], true, [block.id])
  }

  /** @param {string} id */
  #applyRemove(id) {
    if (!id || !this.#nodes.has(id)) return // an id this container never held has nothing to retire
    const at = this.#order.indexOf(id)
    if (at >= 0) this.#order.splice(at, 1)
    this.#nodes.delete(id)
    this.#forgetMarks(id)
    this.#emit([id], at >= 0)
  }

  /**
   * Installs the container's complete new child order. A name this model has no
   * node for is dropped: it is a position that cannot be painted, and the next
   * load answer repairs it. Ids it does NOT name are left alone: a block leaves
   * by its removal, and Go states only permutations of what the container holds.
   * @param {ReadonlyArray<string>|undefined} order
   */
  #applyOrderChanged(order) {
    if (!Array.isArray(order)) return
    this.#order = order.filter((id) => this.#nodes.has(id))
    this.#emit([], true)
  }

  /**
   * Authors a node from the parts Go served. `id` is stamped into the attrs bag as well as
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

  /** The insertion slot for an index Go named; -1 and anything past the end both mean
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
