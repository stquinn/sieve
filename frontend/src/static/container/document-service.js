// @ts-check
// DocumentService: the one queue of calls on each open container, and the
// folding of what they changed into its model. HOST data plane: no lens
// reaches it — a lens holds a provider.
//
// STATELESS PER CONTAINER. The uuid is a parameter on every verb, never a field,
// so one service speaks for every open container.
//
// ONE CALL AT A TIME PER CONTAINER. A call that reads or changes what the
// container holds (its blocks, its text, its save, an export of it), or whose
// answer is folded into its model, is queued on its container's chain
// (CallChain) through `call`, `apply` or `applyPasted`, so Go serves a
// container's calls in the order they were made, and the tab's close is queued
// after them. A call on anything else (the tab, the dwell, a notebook's ink and
// tablet, the naming, a prompt, a lookup over what the caller passes) is made
// by its caller on the bound service directly.
//
// A CALL'S RESULT IS FOLDED BEFORE IT ANSWERS. What a call changed, as Go
// returns it, is folded into the container's model (the feed's) before the
// call's promise settles; a load or an enter-WYSIWYG resets it. A container with
// no model folds nothing.
//
// FAILURE. Every call rejects when Go's call fails, except replaceText, which
// resolves its failure as an outcome word.
//
// SPELLING is checked in every document or in none, so the one switch of it
// (`spelling`) is this service's, shared by every document's provider.

import { ContractViolation } from '../contract/sieve-block.js'
import { CallChain } from './call-chain.js'
import { SpellControl } from './spell-control.js'
import { Refusal } from '../generated/bindings/sieve/sieve/domain/models.js'

/** @typedef {import('../shell/service-context.js').EditorBindings} EditorBindings */
/** @typedef {import('./container-model.js').BlockChange} BlockChange */
/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').Content} Content */

/**
 * Where a created block lands: the id of the block it follows, or the front of
 * the container. Go resolves it against the authoritative tree, so a position is
 * never computed here. An empty anchor appends.
 * @typedef {{afterBlockId?: string, atFront?: boolean}} BlockAnchor
 */

/**
 * What the host acts on when it shows a container.
 * @typedef {object} Loaded
 * @property {string} body  the serialized form, the markdown surface's seed
 * @property {{mode: string}} meta  the mode the container is shown in
 * @property {number} scroll  the tab's saved offset
 * @property {number} version  the baseline a later `container-updated` is newer than; 0 when unversioned
 * @property {boolean} presenting  whether the tab was left in Presentation Mode
 * @property {Readonly<ContainerTraits>} traits  what the session holding the container open declares it is
 */

/** @typedef {import('../generated/bindings/sieve/sieve/domain/models.js').ContainerTraits} ContainerTraits */

export class DocumentService {
  /** What replaceText resolves: the edit was made, its anchor no longer names
   *  the text it was read against, or it could not be made. */
  static TextReplaceOutcome = Object.freeze({ OK: 'ok', STALE: Refusal.RefusalStale, ERROR: 'error' })

  /** @type {Pick<import('../shell/service-context.js').ServiceContext, 'editor'>} */ #services
  /** @type {import('./container-model-feed.js').ContainerModelFeed} */ #feed
  /** @type {CallChain} */ #chain = new CallChain()
  /** @type {SpellControl} */ #spelling

  /**
   * @param {Pick<import('../shell/service-context.js').ServiceContext, 'editor'>} services
   * @param {import('./container-model-feed.js').ContainerModelFeed} feed the
   *   models a call's result is folded into
   */
  constructor(services, feed) {
    if (!services || !services.editor) throw new ContractViolation('DocumentService: construct over the bound editor')
    if (!feed || typeof feed.get !== 'function') throw new ContractViolation('DocumentService: construct over the ContainerModelFeed')
    this.#services = services
    this.#feed = feed
    this.#spelling = new SpellControl(services.editor)
  }

  /** @returns {SpellControl} whether spelling is checked in every document, and its verbs */
  get spelling() { return this.#spelling }

  /**
   * Makes `call` on container `uuid` once every call queued before on it has
   * settled, and answers what it answers.
   * @template T
   * @param {string} uuid @param {() => PromiseLike<T>} call @returns {Promise<T>}
   */
  call(uuid, call) {
    return this.#chain.enqueue(uuid, call)
  }

  /**
   * Makes `call` on container `uuid` as `call` does, and folds the changes it
   * answers into the container's model before it settles.
   * @param {string} uuid @param {() => PromiseLike<ReadonlyArray<BlockChange>|null>} call
   * @returns {Promise<void>}
   */
  apply(uuid, call) {
    return this.call(uuid, call).then((changes) => this.#fold(uuid, changes))
  }

  /**
   * Makes a paste `call` on container `uuid` as `call` does, folds the changes
   * its answer carries, and answers the paste's result.
   * @template R
   * @param {string} uuid @param {() => PromiseLike<{result: R, changes: ReadonlyArray<BlockChange>|null}>} call
   * @returns {Promise<R>}
   */
  applyPasted(uuid, call) {
    return this.call(uuid, call).then((pasted) => {
      this.#fold(uuid, pasted.changes)
      return pasted.result
    })
  }

  /**
   * Loads a container, whether or not a tab holds it: its blocks reset its
   * model, and what only the host acts on is answered. Rejects when Go refuses
   * it, as a uuid that names nothing.
   * @param {string} uuid @returns {Promise<Loaded>}
   */
  load(uuid) {
    return this.call(uuid, () => this.#services.editor.Load(uuid)).then((content) => this.#loaded(uuid, content))
  }

  /**
   * Makes the stored version `version` of document `uuid` its content again,
   * edits not yet saved dropped. What Go restored resets the model as a load
   * does, and is answered as load answers it. Rejects when Go refuses.
   * @param {string} uuid @param {number} version @returns {Promise<Loaded>}
   */
  restore(uuid, version) {
    return this.call(uuid, () => this.#services.editor.Restore(uuid, version)).then((content) => this.#loaded(uuid, content))
  }

  /**
   * Hands the whole document back as text and shows it as blocks again: Go
   * stores the text, re-parses it, and its blocks reset the model. Rejects when
   * either call fails, which is what keeps a mode flip where it is.
   * @param {string} uuid @param {string} text @returns {Promise<void>}
   */
  setContents(uuid, text) {
    return this.call(uuid, async () => {
      await this.#services.editor.UpdateMarkdown(uuid, text)
      return this.#services.editor.EnterWysiwyg(uuid)
    }).then((content) => { this.#reset(uuid, content) })
  }

  /**
   * A text-replace: one anchored run of a block's text, written by Go against
   * the block's CURRENT text. It takes the MARK, and it is the ONE place a mark
   * becomes Go's edit. The quote and the grain are demanded: an anchor missing
   * either resolves nowhere.
   *
   * The corrected block is folded in before this settles, and what settles is
   * which of three things happened: `OK`, `STALE` (the anchor no longer names
   * the text, which Go answers refused as stale) or `ERROR`. Never rejects.
   * @param {string} uuid
   * @param {Readonly<import('../contract/container-update-listener.js').SieveTextMark> & {blockId?: string}} mark
   * @param {string} replacement
   * @returns {Promise<string>} one of DocumentService.TextReplaceOutcome
   */
  replaceText(uuid, mark, replacement) {
    if (!mark || !mark.blockId) throw new ContractViolation('replaceText: the anchor must name the block it is in')
    if (!mark.quote) throw new ContractViolation('replaceText: the anchor must carry the quote it names')
    if (!mark.grain) throw new ContractViolation('replaceText: the anchor must carry the grain its occurrence is counted at')
    const edit = Object.assign({}, mark, { replacement: String(replacement == null ? '' : replacement) })
    return this.call(uuid, () => this.#services.editor.ReplaceText(uuid, /** @type {any} */ (edit)))
      .then((replaced) => {
        this.#fold(uuid, replaced.changes)
        return replaced.refused === Refusal.RefusalStale ? DocumentService.TextReplaceOutcome.STALE : DocumentService.TextReplaceOutcome.OK
      })
      .catch((err) => {
        console.warn('[document-service] text-replace failed', mark.blockId, err)
        return DocumentService.TextReplaceOutcome.ERROR
      })
  }

  /**
   * Closes the tabs of `uuids`, once every call made before on any of their
   * containers has settled, and answers the tab active afterwards.
   * @param {ReadonlyArray<string>} uuids @returns {Promise<{id: string, mode: string}>}
   */
  closeTabs(uuids) {
    const ids = Array.from(uuids)
    return this.#chain.enqueueAcross(ids, () => this.#services.editor.CloseTabs(ids))
  }

  /** Folds what a call changed into the container's model, in order.
   *  @param {string} uuid @param {ReadonlyArray<BlockChange>|null|undefined} changes */
  #fold(uuid, changes) {
    const model = this.#feed.get(uuid)
    if (!model) return
    for (const change of changes || []) model.applyChange(change)
  }

  /** Resets the container's model to the content Go served, and answers what
   *  only the host acts on of it.
   *  @param {string} uuid @param {Content} content @returns {Loaded} */
  #loaded(uuid, content) {
    this.#reset(uuid, content)
    return {
      body: content.body,
      meta: { mode: content.mode },
      scroll: content.tab.scroll || 0,
      version: Number(content.container?.meta?.version || 0),
      presenting: !!content.tab.presenting,
      traits: Object.freeze(content.traits),
    }
  }

  /** Resets the container's model to the content Go served.
   *  @param {string} uuid @param {Content} content */
  #reset(uuid, content) {
    const model = this.#feed.get(uuid)
    if (!model) return
    const container = content.container
    model.applyLoad({
      uuid: container ? container.uuid : undefined,
      name: container ? container.name : undefined,
      meta: container ? container.meta : undefined,
      blocks: content.blocks,
      abilities: content.abilities,
    })
  }
}
