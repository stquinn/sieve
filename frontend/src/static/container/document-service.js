// @ts-check
// DocumentService: the folding of what the page's calls on an open container
// changed into its model. HOST data plane: no lens reaches it — a lens holds a
// provider.
//
// STATELESS PER CONTAINER. The uuid is a parameter on every verb, never a field,
// so one service speaks for every open container.
//
// ORDER IS THE EDITOR'S. The bound editor it is built over queues the calls Go
// declares ordered on their container (shell's OrderedEditor), so the calls it
// makes, and the calls whose answers `apply` and `applyPasted` fold, reach Go in
// the order they were made; a tab's close is queued after every call made
// before it on each container it closes (ContainerCalls).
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
import { SpellControl } from './spell-control.js'
import { Refusal } from '../generated/bindings/sieve/sieve/domain/models.js'

/**
 * The bound services a document's calls are made on.
 * @typedef {object} DocumentBindings
 * @property {EditorBindings} editor the bound editor, its ordered verbs queued per container
 * @property {typeof import('../generated/bindings/sieve/sieve/bound/workspace.js')} workspace
 */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/editor.js')} EditorBindings */

/**
 * The queue the bound editor's ordered calls wait on, for a call it does not
 * make itself.
 * @typedef {object} ContainerCalls
 * @property {<T>(uuids: ReadonlyArray<string>, call: (editor: EditorBindings) => PromiseLike<T>) => Promise<T>} across
 *   queues `call` after every call made before it on any of `uuids`' containers,
 *   and every call made after it on any of them waits for it; `call` is handed
 *   the bound editor unqueued, so several verbs it makes reach Go as one turn
 */
/** @typedef {import('./container-model.js').BlockChange} BlockChange */
/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').Content} Content */

/**
 * Where a created block lands: the id of the block it follows, or the front of
 * the container. Go resolves it against the authoritative tree, so a position is
 * never computed here. An empty anchor appends.
 * @typedef {import('../generated/bindings/sieve/sieve/block/models.js').Anchor} BlockAnchor
 */

/**
 * What the host acts on when it shows a container.
 * @typedef {object} Loaded
 * @property {string} body  the serialized form, the markdown surface's seed
 * @property {Readonly<ContainerTraits>} traits  what the container is, as its kind declares it
 */

/** @typedef {import('../generated/bindings/sieve/sieve/domain/models.js').ContainerTraits} ContainerTraits */

export class DocumentService {
  /** What replaceText resolves: the edit was made, its anchor no longer names
   *  the text it was read against, or it could not be made. */
  static TextReplaceOutcome = Object.freeze({ OK: 'ok', STALE: Refusal.RefusalStale, ERROR: 'error' })

  /** @type {DocumentBindings} */ #services
  /** @type {import('./container-model-feed.js').ContainerModelFeed} */ #feed
  /** @type {ContainerCalls} */ #calls
  /** @type {SpellControl} */ #spelling

  /**
   * @param {DocumentBindings} services
   * @param {import('./container-model-feed.js').ContainerModelFeed} feed the
   *   models a call's result is folded into
   * @param {ContainerCalls} calls the queue `services.editor` queues its ordered calls on
   */
  constructor(services, feed, calls) {
    if (!services || !services.editor || !services.workspace) throw new ContractViolation('DocumentService: construct over the bound editor and workspace')
    if (!feed || typeof feed.get !== 'function') throw new ContractViolation('DocumentService: construct over the ContainerModelFeed')
    if (!calls || typeof calls.across !== 'function') throw new ContractViolation('DocumentService: construct over the queue of the editor\'s calls')
    this.#services = services
    this.#feed = feed
    this.#calls = calls
    this.#spelling = new SpellControl(services.workspace)
  }

  /** @returns {SpellControl} whether spelling is checked in every document, and its verbs */
  get spelling() { return this.#spelling }

  /**
   * Folds the changes a call on container `uuid` answers into its model, and
   * settles once they are folded.
   * @param {string} uuid @param {PromiseLike<ReadonlyArray<BlockChange>|null>} call
   * @returns {Promise<void>}
   */
  apply(uuid, call) {
    return Promise.resolve(call).then((changes) => this.#fold(uuid, changes))
  }

  /**
   * Folds the changes a paste call on container `uuid` answers into its model,
   * and answers the paste's result.
   * @template R
   * @param {string} uuid @param {PromiseLike<{result: R, changes: ReadonlyArray<BlockChange>|null}>} call
   * @returns {Promise<R>}
   */
  applyPasted(uuid, call) {
    return Promise.resolve(call).then((pasted) => {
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
    return this.#services.editor.Load(uuid).then((content) => this.#loaded(uuid, content))
  }

  /**
   * Makes the stored version `version` of document `uuid` its content again,
   * edits not yet saved dropped. What Go restored resets the model as a load
   * does, and is answered as load answers it. Rejects when Go refuses.
   * @param {string} uuid @param {number} version @returns {Promise<Loaded>}
   */
  restore(uuid, version) {
    return this.#services.editor.Restore(uuid, version).then((content) => this.#loaded(uuid, content))
  }

  /**
   * Hands the whole document back as text and shows it as blocks again: Go
   * stores the text, re-parses it, and its blocks reset the model. Rejects when
   * either call fails, which is what keeps a mode flip where it is.
   * @param {string} uuid @param {string} text @returns {Promise<void>}
   */
  setContents(uuid, text) {
    return this.#calls.across([uuid], async (editor) => {
      await editor.UpdateMarkdown(uuid, text)
      return editor.EnterWysiwyg(uuid)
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
    return this.#services.editor.ReplaceText(uuid, /** @type {any} */ (edit))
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
   * containers has settled, and answers the session afterwards.
   * @param {ReadonlyArray<string>} uuids
   * @returns {Promise<import('../generated/bindings/sieve/sieve/editor/models.js').PageSession>}
   */
  closeTabs(uuids) {
    const ids = Array.from(uuids)
    return this.#calls.across(ids, () => this.#services.workspace.CloseTabs(ids))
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
    return { body: content.body, traits: Object.freeze(content.traits) }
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
