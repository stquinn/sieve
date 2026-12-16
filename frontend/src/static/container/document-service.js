// @ts-check
// DocumentService: the host's calls on an open container that answer the host
// rather than the model: a load's and a restore's traits and body, a mode flip,
// a text-replace's outcome and a tab's close. HOST data plane: no lens reaches
// it — a lens holds a provider.
//
// STATELESS PER CONTAINER. The uuid is a parameter on every verb, never a field,
// so one service speaks for every open container.
//
// ORDER AND THE MODEL ARE THE EDITOR'S. The bound editor it is built over
// (shell's OrderedEditor) queues the calls Go declares ordered on their
// container and applies each answer to the container's model before the call
// settles, so the calls it makes reach Go in the order they were made and a
// load or an enter-WYSIWYG has reset the model before it answers; a tab's close
// is queued after every call made before it on each container it closes
// (ContainerCalls).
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
/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').Content} Content */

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
  /** @type {ContainerCalls} */ #calls
  /** @type {SpellControl} */ #spelling

  /**
   * @param {DocumentBindings} services
   * @param {ContainerCalls} calls the queue `services.editor` queues its ordered calls on
   */
  constructor(services, calls) {
    if (!services || !services.editor || !services.workspace) throw new ContractViolation('DocumentService: construct over the bound editor and workspace')
    if (!calls || typeof calls.across !== 'function') throw new ContractViolation('DocumentService: construct over the queue of the editor\'s calls')
    this.#services = services
    this.#calls = calls
    this.#spelling = new SpellControl(services.workspace)
  }

  /** @returns {SpellControl} whether spelling is checked in every document, and its verbs */
  get spelling() { return this.#spelling }

  /**
   * Loads a container, whether or not a tab holds it: its blocks reset its
   * model, and what only the host acts on is answered. Rejects when Go refuses
   * it, as a uuid that names nothing.
   * @param {string} uuid @returns {Promise<Loaded>}
   */
  load(uuid) {
    return this.#services.editor.Load(uuid).then((content) => DocumentService.#loaded(content))
  }

  /**
   * Makes the stored version `version` of document `uuid` its content again,
   * edits not yet saved dropped. What Go restored resets the model as a load
   * does, and is answered as load answers it. Rejects when Go refuses.
   * @param {string} uuid @param {number} version @returns {Promise<Loaded>}
   */
  restore(uuid, version) {
    return this.#services.editor.Restore(uuid, version).then((content) => DocumentService.#loaded(content))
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
      await editor.EnterWysiwyg(uuid)
    })
  }

  /**
   * A text-replace: one anchored run of a block's text, written by Go against
   * the block's CURRENT text. It takes the MARK, and it is the ONE place a mark
   * becomes Go's edit. The quote and the grain are demanded: an anchor missing
   * either resolves nowhere.
   *
   * The corrected block is in the model before this settles, and what settles is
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
      .then((replaced) => replaced.refused === Refusal.RefusalStale ? DocumentService.TextReplaceOutcome.STALE : DocumentService.TextReplaceOutcome.OK)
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

  /** What only the host acts on of the content Go served.
   *  @param {Content} content @returns {Loaded} */
  static #loaded(content) {
    return { body: content.body, traits: Object.freeze(content.traits) }
  }
}
