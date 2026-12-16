// @ts-check
// BlockProviderAdapter: the host's provider for a DOCUMENT, the BlockContainerProvider
// and WholeContentProvider of contract/container-provider.js over one container.
// Its text is the document's markdown mode: getContents enters it, setContents
// leaves it. Possession of a provider is authorization for exactly ONE container:
// the uuid every verb names is the model's.
//
// Three properties hold across every block verb here:
//
//   NO LOCAL WRITE — not one method touches the model. Go leads, the model follows,
//     and a verb's effect reaches the lens as the change Go returned, folded by
//     the host, indistinguishable from another lens's edit or an AI job.
//   NO CORRELATION OUT — the verbs are void. A lens is later told that A change
//     happened; it never learns which change was its own.
//   POSITION FROM ORDER — anchoring is by block id, all the way to Go, which
//     resolves it against the authoritative tree. Neither a lens nor the host
//     computes a document position: the follower model trails Go by at least a
//     round trip, so an anchor it has not seen yet is one Go can still honour.

import { ContractViolation } from '../contract/sieve-block.js'
import { ProviderAdapter } from './provider-adapter.js'
import { OpType, PasteOutcome } from '../generated/bindings/sieve/sieve/block/models.js'

/**
 * The bound editor a document is edited through.
 * @typedef {object} DocumentBindings
 * @property {typeof import('../generated/bindings/sieve/sieve/bound/editor.js')} editor
 */

// The paste kinds a PastePayload names (contract/container-provider.js).
const PASTE_SMART = 'smart'
const PASTE_PLACE = 'place'
const PASTE_SLICE = 'slice'
const PASTE_NATIVE_CLIPBOARD = 'native-clipboard'
const PASTE_NATIVE_DROP = 'native-drop'

// Where a kind keeps its text: `content` by default, overridden by the three
// source-bearing kinds. The facade's `flush` names neither attr, so it resolves
// against this — in every provider that implements one.
/** @type {Readonly<Record<string, string>>} */
export const CONTENT_ATTR = Object.freeze({ code: 'source', diagram: 'source', log: 'source' })

export class BlockProviderAdapter extends ProviderAdapter {
  /** @type {import('./container-model.js').ContainerModel} */ #model
  /** @type {import('./document-service.js').DocumentService} */ #documents
  /** @type {DocumentBindings} */ #services

  /**
   * @param {import('./container-model.js').ContainerModel} model
   * @param {import('./document-service.js').DocumentService} documentService the queue every call on the container goes through
   * @param {DocumentBindings} services
   */
  constructor(model, documentService, services) {
    super(model)
    if (!documentService || typeof documentService.call !== 'function') {
      throw new ContractViolation('BlockProviderAdapter: construct over the DocumentService')
    }
    if (!services || !services.editor) throw new ContractViolation('BlockProviderAdapter: construct over the bound services')
    this.#model = model
    this.#documents = documentService
    this.#services = services
  }

  /**
   * Shows the document as markdown and answers its body, which is from then the
   * truth until `setContents` hands it back. Rejects when Go refuses, which is
   * what keeps a mode flip where it is.
   * @returns {Promise<string>}
   */
  getContents() {
    const uuid = this.getUuid()
    return this.#documents.call(uuid, () => this.#services.editor.EnterMarkdown(uuid)).catch((e) => {
      console.warn('[block-provider] getContents did not answer', e)
      throw e
    })
  }

  /**
   * The one whole-content member that answers: the mode flip must not unmount
   * anything until Go has taken the buffer, and stays where it is when it rejects.
   * @param {string} text @returns {Promise<void>}
   */
  setContents(text) { return this.#documents.setContents(this.getUuid(), text || '') }

  /**
   * The in-flight whole-document handoff: Go keeps this text and does NOT
   * re-parse it.
   * @param {string} text
   */
  flushContents(text) {
    const uuid = this.getUuid()
    this.#documents.call(uuid, () => this.#services.editor.UpdateMarkdown(uuid, text || ''))
      .catch((err) => console.warn('[block-provider] flushContents failed', uuid, err))
  }

  /**
   * Puts a new block into the container. `attrs.id` is the block's own name when
   * the lens already drew it (a paragraph typed into existence) — Go validates
   * and adopts it; omitting it asks Go to mint one.
   * @param {string} kind @param {Record<string, any>} attrs
   * @param {string|null} [afterBlockId] anchor; omitted or unknown appends, null is the front
   */
  requestAddBlock(kind, attrs, afterBlockId) {
    if (!kind) throw new ContractViolation('requestAddBlock: kind is required')
    const named = attrs && typeof attrs.id === 'string' ? attrs.id : ''
    this.#settle(this.#applyOp(Object.assign({ type: OpType.OpCreateBlock, blockId: named, kind: kind, attrs: attrs || {} }, this.#anchorOf(afterBlockId))), 'requestAddBlock')
  }

  /**
   * @param {string} blockId @param {Record<string, any>} patch a DELTA, not the whole bag
   */
  requestSetBlock(blockId, patch) {
    const node = this.#model.getBlock(blockId)
    if (!node) return this.#drop('requestSetBlock', blockId)
    this.#settle(this.#applyOp({ type: OpType.OpUpdateBlock, blockId: blockId, kind: node.kind, attrs: patch || {} }), 'requestSetBlock')
  }

  /**
   * States a block whole under `kind`, which may not be the kind the model holds:
   * the lens is ahead of Go here, holding a block it put back itself.
   * @param {string} blockId @param {string} kind @param {Record<string, any>} attrs the whole payload
   */
  requestReplaceBlock(blockId, kind, attrs) {
    if (!this.#model.getBlock(blockId)) return this.#drop('requestReplaceBlock', blockId)
    this.#settle(this.#applyOp({ type: OpType.OpReplaceBlock, blockId: blockId, kind: kind, attrs: attrs || {} }), 'requestReplaceBlock')
  }

  /**
   * Asks for a block to leave the container. Void like its siblings: the block
   * leaves this lens's view when Go's removal reaches the fold, which is when it
   * leaves every other lens watching the same container.
   * @param {string} blockId
   */
  requestRemoveBlock(blockId) {
    if (!this.#model.getBlock(blockId)) return this.#drop('requestRemoveBlock', blockId)
    this.#settle(this.#applyOp({ type: OpType.OpDeleteBlock, blockId: blockId }), 'requestRemoveBlock')
  }

  /**
   * States the relative order of the named children. The list may be a SUBSEQUENCE
   * of what the container holds — a surface can only name what it paints, and a
   * container also holds children no surface draws — so it is merged into the
   * follower's full order and the COMPLETE permutation is what goes to Go. Go
   * refuses anything that is not a permutation of the authority, and a refused
   * statement is simply re-derived on the next quiet tick.
   *
   * THIS VERB CONSULTS THE MODEL, and it is the one that should. Its siblings
   * anchor by id precisely so that Go, not the follower, decides a position; an
   * order statement is not a position but a claim about relative order, and the
   * follower's own order is the only thing the unnamed children's places can come
   * from.
   * @param {ReadonlyArray<string>} order
   */
  requestSetOrder(order) {
    const statement = this.#model.mergeOrder(order)
    if (!statement.held) {
      return this.#drop('requestSetOrder: names a block the container does not hold', Array.from(order || []).join(','))
    }
    if (!statement.order) return  // nothing to say — an empty statement, or already so
    this.#settle(this.#applyOp({ type: OpType.OpSetOrder, blockId: '', order: statement.order }), 'requestSetOrder')
  }

  /**
   * Plays back an offer `detectExtractions` produced: Go recognises the entries as
   * targetKind and applies the operation. Whether that REPLACES the source or adds
   * beside it is Go's decision from `operation`, and so is where an additive result
   * lands — after the source block it names.
   * @param {string} blockId @param {string} targetKind @param {string} operation
   * @param {Array<{mimeType: string, content: string}>} entries
   */
  requestTransform(blockId, targetKind, operation, entries) {
    if (!this.#model.getBlock(blockId)) return this.#drop('requestTransform', blockId)
    const uuid = this.getUuid()
    this.#settle(this.#documents.apply(uuid, () => this.#services.editor.Extract(uuid, targetKind, entries || [], /** @type {any} */ (operation), blockId)), 'requestTransform')
  }

  /**
   * Re-runs whatever async work the block declares. Kind-blind: what retry means for
   * a flavour is the processor's business. Void — the outcome is the block's status
   * attrs changing, which arrives as `onChanged`.
   * @param {string} blockId
   */
  requestRetry(blockId) {
    if (!this.#model.getBlock(blockId)) return this.#drop('requestRetry', blockId)
    this.#retry(blockId)
  }

  /**
   * Stops the block's running job. Void: the outcome is the block arriving
   * STOPPED as `onChanged`; a block with no job running is declined by Go and
   * logged.
   * @param {string} blockId
   */
  requestStop(blockId) {
    if (!this.#model.getBlock(blockId)) return this.#drop('requestStop', blockId)
    const uuid = this.getUuid()
    this.#settle(this.#documents.call(uuid, () => this.#services.editor.StopBlockJob(uuid, blockId)), 'requestStop')
  }

  /**
   * Re-runs the job of a block held inside `holderId`. Only the holder is checked
   * here: a child is not in the follower's flat model, and Go resolves it at any
   * depth.
   * @param {string} holderId @param {string} blockId
   */
  requestRetryHeld(holderId, blockId) {
    if (!this.#model.getBlock(holderId)) return this.#drop('requestRetryHeld', holderId)
    if (!blockId) return this.#drop('requestRetryHeld: no held block', holderId)
    this.#retry(blockId)
  }

  /**
   * Writes what belongs in a marked run's place. The anchor is the mark exactly
   * as the host handed it over, its grain included — Go resolves it at that
   * grain in the block's current text — so a run the user has since typed over
   * is left alone rather than overwritten at stale offsets.
   *
   * Void like its siblings, and SILENT on a run that no longer resolves: the
   * correction either arrives as the block's own change or does not, and the
   * marks that follow are what say which.
   * @param {string} blockId
   * @param {Readonly<import('../contract/container-update-listener.js').SieveTextMark>} anchor
   * @param {string} replacement
   */
  requestReplaceText(blockId, anchor, replacement) {
    if (!this.#model.getBlock(blockId)) return this.#drop('requestReplaceText', blockId)
    this.#documents.replaceText(this.getUuid(), Object.assign({}, anchor, { blockId: blockId }), replacement)
  }

  /** @returns {boolean} whether spelling is checked, in this document and every other */
  isSpellChecked() { return this.#documents.spelling.enabled }

  /** Checks spelling, or stops, in this document and every other.
   *  @param {boolean} checked */
  requestSpellCheck(checked) { this.#documents.spelling.check(checked) }

  /**
   * Asks the container to reach disk NOW rather than on its own debounce. It is not
   * `flush`: flush hands over one block's in-flight text, this commits whatever the
   * container already holds. Void and unanswered — a save announces itself to the
   * whole workspace as a `container-updated`.
   */
  requestPersist() {
    const uuid = this.getUuid()
    this.#settle(this.#documents.call(uuid, () => this.#services.editor.Flush(uuid)), 'requestPersist')
  }

  /**
   * Asks Go what to make of a clipboard, a drop, or a gesture the page could not
   * read at all. `payload.kind` says which it is, and which call carries it:
   *
   *   smart            the entries, to the bound Paste.
   *   native-drop      a drop that landed: the entries to the bound Drop, which
   *                    takes the dropped files from the native drop bucket first,
   *                    else the files the entries name.
   *   native-clipboard nothing to the bound Paste, which reads the OS clipboard:
   *                    the page was handed an empty DataTransfer.
   *   place            the entries to the bound Place, never a smart paste.
   *   slice            the slice to the bound PasteSlice; it names no block.
   *
   * Resolves the facade's decision:
   *
   *   block   — Go created one; it is in the model before this resolves.
   *   content — Go composed a fragment for the caret; the caller inserts it.
   *   none    — not a Sieve concern; the caller replays the clipboard natively.
   *
   * A failed or declined paste resolves `none`, which is the correct instruction
   * rather than a swallowed failure: the caller's local replay is still the
   * right move.
   * @param {import('../contract/container-provider.js').PastePayload} payload
   * @param {string|null} afterBlockId
   * @returns {Promise<import('../contract/container-provider.js').PasteDecision>}
   */
  paste(payload, afterBlockId) {
    return this.#pasted(/** @type {any} */ (payload) || {}, this.#anchorOf(afterBlockId))
      .then((result) => this.#decisionOf(result))
      .catch((e) => {
        console.warn('[block-provider] paste did not answer, replaying locally', e)
        return { outcome: PasteOutcome.OutcomeNothing }
      })
  }

  /**
   * The call a paste payload's kind is carried by, answering Go's PasteResult.
   * @param {Record<string, any>} p @param {import('./document-service.js').BlockAnchor} anchor
   * @returns {Promise<Record<string, any>>}
   */
  #pasted(p, anchor) {
    const uuid = this.getUuid()
    const editor = this.#services.editor
    switch (p.kind || PASTE_SMART) {
      case PASTE_SLICE:
        return this.#documents.apply(uuid, () => editor.PasteSlice(uuid, anchor, p.slice || [])).then(() => ({ outcome: PasteOutcome.OutcomeBlock }))
      case PASTE_PLACE:
        return this.#documents.applyPasted(uuid, () => editor.Place(uuid, anchor, p.entries || []))
      case PASTE_NATIVE_CLIPBOARD:
        return this.#documents.applyPasted(uuid, () => editor.Paste(uuid, anchor, []))
      case PASTE_NATIVE_DROP:
        return this.#documents.applyPasted(uuid, () => editor.Drop(uuid, anchor, p.entries || []))
      default:
        return this.#documents.applyPasted(uuid, () => editor.Paste(uuid, anchor, p.entries || []))
    }
  }

  /**
   * Which kinds Go can turn this content into, and with which operations. An
   * empty list is a legitimate answer, so a failure degrades to one rather than
   * rejecting into a caller that has a menu open.
   * @param {string} sourceKind @param {Array<{mimeType: string, content: string}>} entries
   * @returns {Promise<Array<import('../contract/container-provider.js').ExtractionOffer>>}
   */
  detectExtractions(sourceKind, entries) {
    return this.#services.editor.DetectExtractions(this.getUuid(), sourceKind, entries || [])
      .then((offers) => offers || [], (e) => {
        console.warn('[block-provider] detectExtractions did not answer', e)
        return []
      })
  }

  /**
   * Hands the host a block's lens-owned draft text. Unprefixed because a flush
   * always lands, where a `request*` may be declined. It sends the same update-block
   * op `requestSetBlock` does; what differs is which side owns the value.
   * @param {string} blockId @param {string} text
   */
  flush(blockId, text) {
    const node = this.#model.getBlock(blockId)
    if (!node) return this.#drop('flush', blockId)
    const patch = /** @type {Record<string, any>} */ ({})
    patch[CONTENT_ATTR[node.kind] || 'content'] = text
    this.#settle(this.#applyOp({ type: OpType.OpUpdateBlock, blockId: blockId, kind: node.kind, attrs: patch }), 'flush')
  }

  /**
   * The facade's anchor argument in the shape Go reads it. It is a
   * translation and NOT a lookup — an id this client has not seen yet still
   * travels, because Go is the one that resolves it.
   *
   *   omitted / undefined / ''  → the empty anchor, Go's append. No anchor named.
   *   null                      → the front. The caller named the START of the
   *                               container, which is a real place and a different
   *                               statement from "wherever".
   *   an id                     → after that block; Go appends if it is gone.
   * @param {string|null|undefined} afterBlockId
   * @returns {import('./document-service.js').BlockAnchor}
   */
  #anchorOf(afterBlockId) {
    if (afterBlockId === null) return { atFront: true }
    if (!afterBlockId) return {}
    return { afterBlockId: afterBlockId }
  }

  /**
   * Go's PasteResult as the facade's decision. `html` is Go's name for the
   * composed fragment and `content` is the facade's; the rest of the union is
   * bookkeeping a lens has no use for.
   * @param {Record<string, any>} result
   * @returns {import('../contract/container-provider.js').PasteDecision}
   */
  #decisionOf(result) {
    const r = result || {}
    if (r.outcome === PasteOutcome.OutcomeBlock) return { outcome: PasteOutcome.OutcomeBlock }
    if (r.outcome === PasteOutcome.OutcomeContent && r.html) return { outcome: PasteOutcome.OutcomeContent, content: r.html }
    return { outcome: PasteOutcome.OutcomeNothing }
  }

  /**
   * Has Go apply one block op to the container, its changes folded in. Every
   * kind's payload rides in `attrs`.
   * @param {Record<string, any>} op @returns {Promise<void>}
   */
  #applyOp(op) {
    const uuid = this.getUuid()
    return this.#documents.apply(uuid, () => this.#services.editor.ApplyOp(uuid, /** @type {any} */ (op)))
  }

  /** Re-runs a block's job; its progress arrives as the block changing.
   *  @param {string} blockId */
  #retry(blockId) {
    const uuid = this.getUuid()
    this.#settle(this.#documents.call(uuid, () => this.#services.editor.RetryBlockJob(uuid, blockId)), 'requestRetry')
  }

  /**
   * A verb naming something this container does not hold is DROPPED with a
   * warning, never thrown: these are void, they are called mid-gesture, and a
   * throw would take the gesture down with it.
   * @param {string} verb @param {string} id
   */
  #drop(verb, id) {
    console.warn('[block-provider] ' + verb + ': unknown block id, dropped', id)
  }

  /**
   * Consumes a verb's call. The facade has no onAck — effects ARE the ack — so a
   * failure is logged and discarded rather than escaping as an unhandled
   * rejection.
   * @param {Promise<unknown>} call @param {string} verb
   */
  #settle(call, verb) {
    Promise.resolve(call).catch((e) => console.warn('[block-provider] ' + verb + ' failed', e))
  }
}
