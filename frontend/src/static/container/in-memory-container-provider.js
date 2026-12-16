// @ts-check
// The container a DRAFT is edited through: it lives in the page, and it dies
// with the host that made it. No Go, no persistence, nothing behind it.
//
// It is BOTH HALVES AT ONCE — the model and what edits it. Its views read it as
// any provider is read, and edit it through its `editor`, the draft's LensHost
// editor, whose one verb applies an op to the model at once and echoes
// `onChanged`: there is no Go behind it to lead, so nothing here is optimistic.
// A block the lens already drew keeps the UUIDv7 the lens minted, and the draft
// adopts it.
//
// WHAT ITS EDITOR OMITS IS PART OF THE CONTRACT. It has no `Paste`, no
// `Extract`, no `ReplaceText` and no whole-content half. Each of those is server
// work, and each is gated at its call site by the presence of the verb; their
// ABSENCE is what removes the affordances riding them, so a stub here would
// silently put every one of them back.

import { ContainerModel } from './container-model.js'
import { OpType } from '../generated/bindings/sieve/sieve/block/models.js'
import { AbilityWord } from '../generated/bindings/sieve/sieve/domain/models.js'
import { Ident } from '../ident/ident.js'
import { ChangeKind } from '../generated/bindings/sieve/sieve/editor/models.js'

// The container's kind as a DATA word, alongside 'note': what is
// being edited is a message under composition, not a document.
const DRAFT_KIND = 'draft'

/**
 * @typedef {object} DraftSeed
 * @property {string} [uuid]   the draft's name; minted here when absent
 * @property {Array<{id?: string, kind?: string, attrs?: Record<string, any>}>} [blocks]
 *   what the draft starts as, in container order
 */

export class InMemoryContainerProvider {
  /** @type {ContainerModel} the draft's whole state, and the source of every
   *  read and every cue. */
  #model

  /** @param {DraftSeed} [seed] */
  constructor(seed = {}) {
    this.#model = new ContainerModel(seed.uuid || Ident.mint(), DRAFT_KIND)
    if (seed.blocks && seed.blocks.length) this.#model.applyLoad({ blocks: seed.blocks })
  }

  // ── The read minimum ───────────────────────────────────────────────────────

  /** @returns {string} */
  getUuid() { return this.#model.getUuid() }

  /** @returns {string} */
  getKind() { return this.#model.getKind() }

  /** @returns {Readonly<Record<string, boolean>>} */
  getAbilities() { return this.#model.getAbilities() }

  /** @returns {boolean} whether the container's abilities say `transcribe` */
  canTranscribe() { return this.getAbilities()[AbilityWord.AbilityTranscribe] === true }

  /** @returns {Readonly<Record<string, string>>|null} */
  getMeta() { return this.#model.getMeta() }

  /** @returns {string} */
  getName() { return this.#model.getName() }

  /** @returns {ReadonlyArray<string>} the child ids in container order */
  getOrder() { return this.#model.getOrder() }

  /** @param {string} id @returns {Readonly<import('./container-model.js').BlockNode>|null} */
  getBlock(id) { return this.#model.getBlock(id) }

  /** @param {import('./container-model.js').ContainerUpdateListener} listener */
  subscribe(listener) { this.#model.subscribe(listener) }

  /** @param {import('./container-model.js').ContainerUpdateListener} listener */
  unsubscribe(listener) { this.#model.unsubscribe(listener) }

  /** A draft has no feed, so a listener never hears an event.
   *  @param {import('../contract/container-feed-listener.js').ContainerFeedListener} listener */
  subscribeFeed(listener) {}

  /** @param {import('../contract/container-feed-listener.js').ContainerFeedListener} listener */
  unsubscribeFeed(listener) {}

  /** The order `order` states, merged into the draft's whole order: a read,
   *  as ContainerModel.mergeOrder answers it.
   *  @param {ReadonlyArray<string>} order @returns {{held: boolean, order: string[]|null}} */
  mergeOrder(order) { return this.#model.mergeOrder(order) }

  // ── The draft's editor ─────────────────────────────────────────────────────

  /**
   * What the draft's views edit it through, as a container Go holds is edited
   * through the host's editor: `ApplyOp(uuid, op)` applies one block op to the
   * draft at once and answers nothing. It is the only verb it has, so a view
   * offers nothing that needs another. An op naming another container, or a
   * block the draft does not hold, is dropped with a warning.
   * @returns {Readonly<{ApplyOp: (uuid: string, op: Record<string, any>) => Promise<void>}>}
   */
  get editor() { return this.#editor }

  /** @type {Readonly<{ApplyOp: (uuid: string, op: Record<string, any>) => Promise<void>}>} */
  #editor = Object.freeze({
    ApplyOp: (/** @type {string} */ uuid, /** @type {Record<string, any>} */ op) => {
      if (uuid !== this.getUuid()) this.#drop('ApplyOp: another container', uuid)
      else this.#apply(op || {})
      return Promise.resolve()
    },
  })

  /**
   * Applies one block op to the draft. A create keeps `attrs.id`, the name the
   * lens gave a block it already drew, and mints one otherwise; it lands after
   * the op's anchor. An update merges its attrs into the block's; a replace
   * takes the block whole under the op's kind, cued as an insertion of a block
   * already held, because the lens already holds it; an order installs the
   * order it names whole.
   * @param {Record<string, any>} op
   */
  #apply(op) {
    switch (op.type) {
      case OpType.OpCreateBlock: {
        if (!op.kind) return this.#drop('ApplyOp: a create names no kind', op.blockId || '')
        const bag = Object.assign({}, op.attrs)
        this.#model.applyChange({
          kind: ChangeKind.ChangeInserted,
          block: { id: bag.id || op.blockId || Ident.mint(), kind: op.kind, attrs: bag },
          index: this.#slotAfter(op),
        })
        return
      }
      case OpType.OpUpdateBlock:
        if (this.#holds(op.blockId)) this.#patch(op.blockId, op.attrs || {})
        return
      case OpType.OpReplaceBlock:
        if (!this.#holds(op.blockId)) return
        this.#model.applyChange({
          kind: ChangeKind.ChangeInserted,
          block: { id: op.blockId, kind: op.kind, attrs: Object.assign({}, op.attrs) },
          index: this.#model.getOrder().indexOf(op.blockId),
        })
        return
      case OpType.OpDeleteBlock:
        if (this.#holds(op.blockId)) this.#model.applyChange({ kind: ChangeKind.ChangeRemoved, id: op.blockId })
        return
      case OpType.OpSetOrder: {
        const statement = this.#model.mergeOrder(op.order || [])
        if (!statement.held) return this.#drop('ApplyOp: an order naming a block the draft does not hold', Array.from(op.order || []).join(','))
        if (statement.order) this.#model.applyChange({ kind: ChangeKind.ChangeOrder, order: statement.order })
        return
      }
      default:
        this.#drop('ApplyOp: an op the draft does not take', String(op.type))
    }
  }

  /** Merges `patch` into the attrs of a block the draft holds.
   *  @param {string} blockId @param {Record<string, any>} patch */
  #patch(blockId, patch) {
    const node = this.#model.getBlock(blockId)
    if (!node) return
    this.#model.applyChange({
      kind: ChangeKind.ChangeUpdated,
      block: { id: blockId, kind: node.kind, attrs: Object.assign({}, node.attrs, patch) },
    })
  }

  /**
   * The container position a child anchored by `anchor` takes (the editor's
   * Anchor): the front when it says so, after the block it names, and appended
   * when it names none or one the draft does not hold.
   * @param {{atFront?: boolean, afterBlockId?: string}} anchor @returns {number}
   */
  #slotAfter(anchor) {
    if (anchor.atFront) return 0
    const order = this.#model.getOrder()
    const at = anchor.afterBlockId ? order.indexOf(anchor.afterBlockId) : -1
    return at < 0 ? order.length : at + 1
  }

  /** @param {string} blockId @returns {boolean} */
  #holds(blockId) {
    if (this.#model.getBlock(blockId)) return true
    this.#drop('ApplyOp: unknown block id', blockId)
    return false
  }

  /** An op the draft cannot honour is dropped with a warning, never thrown:
   *  its views call it mid-gesture.
   *  @param {string} reason @param {string} detail */
  #drop(reason, detail) {
    console.warn('[in-memory-container] ' + reason + ', dropped', detail)
  }
}
