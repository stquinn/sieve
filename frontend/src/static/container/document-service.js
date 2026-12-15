// @ts-check
// The document VOCABULARY: every verb the host speaks about an open container,
// over the bound editor, notebooks and prompts. HOST data plane: no lens
// reaches it — a lens holds a provider.
//
// STATELESS PER CONTAINER. The uuid is a parameter on every verb, never a field,
// so one service speaks for every open container.
//
// ONE CALL AT A TIME PER CONTAINER. Every verb is queued on its container's
// chain (CallChain), so Go serves a container's calls in the order they were
// made, and the tab's close is queued after them.
//
// A CALL'S RESULT IS FOLDED BEFORE IT ANSWERS. What a call changed, as Go
// returns it, is folded into the container's model (the feed's) before the
// verb's promise settles; a load or an enter-WYSIWYG resets it. A container with
// no model folds nothing.
//
// FAILURE. A verb that answers rejects when its call fails. A verb that answers
// nothing (persist, setPresenting, focus, flushContents, retry, setFeature,
// chatAppendExchange, inkKeepDrawing, inkPageViewed) logs a failure and returns
// nothing. replaceText alone resolves its failure as an outcome word.

import { ContractViolation } from '../contract/sieve-block.js'
import { CallChain } from './call-chain.js'

/** @typedef {import('../shell/service-context.js').EditorBindings} EditorBindings */
/** @typedef {import('../shell/service-context.js').NotebooksBindings} NotebooksBindings */
/** @typedef {import('../shell/service-context.js').PromptsBindings} PromptsBindings */
/** @typedef {import('./container-model.js').BlockChange} BlockChange */

/**
 * One change to the ink a view of a notebook shows (`notebook.InkEvent`).
 * @typedef {{uuid: string, change: string} & Record<string, any>} InkEvent
 */

/**
 * The services a DocumentService calls, as the host's ServiceContext offers
 * them, and the desktop app's ink events.
 * @typedef {object} DocumentServices
 * @property {EditorBindings} editor
 * @property {NotebooksBindings} notebooks
 * @property {PromptsBindings} prompts
 * @property {{onInk: (handler: (event: InkEvent) => void) => () => void}} events
 */

/**
 * Where a created block lands: the id of the block it follows, or the front of
 * the container. Go resolves it against the authoritative tree, so a position is
 * never computed here. An empty anchor appends.
 * @typedef {{afterBlockId?: string, atFront?: boolean}} BlockAnchor
 */

/**
 * What one paste or placement did (`block.PasteResult`).
 * @typedef {{outcome: string, kind?: string, id?: string, rawYaml?: string, html?: string}} PasteResult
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

/**
 * What a container is, as the session holding it open declares it
 * (`domain.ContainerTraits`).
 * @typedef {object} ContainerTraits
 * @property {boolean} holdsText  it can hold blocks whose text can be read
 * @property {boolean} readOnly  nothing the page sends can change that text
 * @property {boolean} reloadOnContentChange  its open view is loaded again
 *   whenever its content changes: the page holds nothing of its own in it to lose
 */

export class DocumentService {
  /** Why Go refused an ink page, as the `reason` of inkPage's rejection says it. */
  static InkPageRefusal = Object.freeze({
    /** the note has no published log yet; a log-restarted ink event follows once it has */
    SYNCING: 'syncing',
  })

  /** What replaceText resolves: the edit was made, its anchor no longer names
   *  the text it was read against, or it could not be made. */
  static TextReplaceOutcome = Object.freeze({ OK: 'ok', STALE: 'stale', ERROR: 'error' })

  /** A prompt's traits: its text is the person's to edit, and nothing reloads it. */
  static #PROMPT_TRAITS = Object.freeze({ holdsText: true, readOnly: false, reloadOnContentChange: false })

  /** @type {DocumentServices} */ #services
  /** @type {import('./container-model-feed.js').ContainerModelFeed} */ #feed
  /** @type {CallChain} */ #chain = new CallChain()

  /**
   * @param {DocumentServices} services
   * @param {import('./container-model-feed.js').ContainerModelFeed} feed the
   *   models a call's result is folded into
   */
  constructor(services, feed) {
    if (!services || !services.editor || !services.notebooks || !services.prompts || !services.events) {
      throw new ContractViolation('DocumentService: construct over the bound editor, notebooks, prompts and events')
    }
    if (!feed || typeof feed.get !== 'function') throw new ContractViolation('DocumentService: construct over the ContainerModelFeed')
    this.#services = services
    this.#feed = feed
  }

  /**
   * Loads a container, whether or not a tab holds it: its blocks reset its
   * model, and what only the host acts on is answered. Rejects when Go refuses
   * it, as a uuid that names nothing.
   * @param {string} uuid @returns {Promise<Loaded>}
   */
  load(uuid) {
    return this.#queue(uuid, () => this.#services.editor.Load(uuid)).then((content) => this.#loaded(uuid, content))
  }

  /**
   * Makes the stored version `version` of document `uuid` its content again,
   * edits not yet saved dropped. What Go restored resets the model as a load
   * does, and is answered as load answers it. Rejects when Go refuses.
   * @param {string} uuid @param {number} version @returns {Promise<Loaded>}
   */
  restore(uuid, version) {
    return this.#queue(uuid, () => this.#services.editor.Restore(uuid, version)).then((content) => this.#loaded(uuid, content))
  }

  /**
   * Loads the prompt `id`: its addendum is its body, shown as markdown.
   * @param {string} id @returns {Promise<Loaded>}
   */
  loadPrompt(id) {
    return this.promptText(id).then((body) => ({ body: body, meta: { mode: 'markdown' }, scroll: 0, version: 0, presenting: false, traits: DocumentService.#PROMPT_TRAITS }))
  }

  /** The addendum of the prompt `id`. @param {string} id @returns {Promise<string>} */
  promptText(id) {
    return this.#queue(id, () => this.#services.prompts.Addendum(id)).then((body) => body || '')
  }

  /** Keeps `text` as the addendum of the prompt `id`.
   *  @param {string} id @param {string} text @returns {Promise<void>} */
  savePrompt(id, text) {
    return this.#queue(id, () => this.#services.prompts.SaveAddendum(id, text))
  }

  /**
   * Asks Go to write the container to disk now rather than on its debounce. The
   * save announces itself to the whole workspace as a `container-updated`.
   * @param {string} uuid
   */
  persist(uuid) {
    this.#forget(uuid, 'flush', () => this.#services.editor.Flush(uuid))
  }

  /** Records on the tab whether the container is in Presentation Mode.
   *  @param {string} uuid @param {boolean} presenting */
  setPresenting(uuid, presenting) {
    this.#forget(uuid, 'set-presenting', () => this.#services.editor.SetPresenting(uuid, presenting))
  }

  /** The dwell ping: the user is looking at this container. @param {string} uuid */
  focus(uuid) {
    this.#forget(uuid, 'focus', () => this.#services.editor.Focus(uuid))
  }

  /**
   * Shows the document as markdown and answers its body, which is from then the
   * truth until `setContents` hands it back. Rejects when Go refuses, which is
   * what keeps a mode flip where it is.
   * @param {string} uuid @returns {Promise<string>}
   */
  getContents(uuid) {
    return this.#queue(uuid, () => this.#services.editor.EnterMarkdown(uuid))
  }

  /**
   * Hands the whole document back as text and shows it as blocks again: Go
   * stores the text, re-parses it, and its blocks reset the model. Rejects when
   * either call fails, which is what keeps a mode flip where it is.
   * @param {string} uuid @param {string} text @returns {Promise<void>}
   */
  setContents(uuid, text) {
    return this.#queue(uuid, async () => {
      await this.#services.editor.UpdateMarkdown(uuid, text)
      return this.#services.editor.EnterWysiwyg(uuid)
    }).then((content) => { this.#reset(uuid, content) })
  }

  /**
   * The in-flight whole-document handoff: keep this buffer, do NOT re-parse it.
   * @param {string} uuid @param {string} text
   */
  flushContents(uuid, text) {
    this.#forget(uuid, 'update-markdown', () => this.#services.editor.UpdateMarkdown(uuid, text))
  }

  /**
   * The server's clean whole-document export (ai-blocks filtered, cards and clips
   * reduced to links): what "Copy as Markdown" puts on the clipboard.
   * @param {string} uuid @param {string} format @returns {Promise<string>}
   */
  exportAs(uuid, format) {
    return this.#queue(uuid, () => this.#services.editor.ExportAs(uuid, format))
  }

  /**
   * Pastes where `anchor` names: the OS clipboard, which Go reads itself, when
   * `entries` is empty; else `entries`. Resolves Go's `PasteResult`, whose
   * `outcome` is the field the caller switches on: `block` (made, and folded into
   * the model), `content` (insert `html`) or `none` (replay the clipboard
   * locally).
   * @param {string} uuid @param {BlockAnchor} anchor @param {object[]} entries
   * @returns {Promise<PasteResult>}
   */
  paste(uuid, anchor, entries) {
    return this.#pasted(uuid, () => this.#services.editor.Paste(uuid, anchor, /** @type {any[]} */ (entries)))
  }

  /**
   * Places a drop that has just landed where `anchor` names: the files Go holds
   * from the native drop bucket; else the files `entries` name; else `entries`,
   * as a paste of them. Resolves Go's `PasteResult`, as `paste` does.
   * @param {string} uuid @param {BlockAnchor} anchor @param {object[]} entries
   * @returns {Promise<PasteResult>}
   */
  drop(uuid, anchor, entries) {
    return this.#pasted(uuid, () => this.#services.editor.Drop(uuid, anchor, /** @type {any[]} */ (entries)))
  }

  /**
   * Places `entries` the host chose where `anchor` names, as a paste is
   * resolved, the block made never marked a smart paste.
   * @param {string} uuid @param {BlockAnchor} anchor @param {object[]} entries
   * @returns {Promise<PasteResult>}
   */
  place(uuid, anchor, entries) {
    return this.#pasted(uuid, () => this.#services.editor.Place(uuid, anchor, /** @type {any[]} */ (entries)))
  }

  /**
   * Pastes a copied multi-block selection where `anchor` names, reconstructed
   * server-side; the blocks made are folded into the model.
   * @param {string} uuid @param {BlockAnchor} anchor @param {object[][]} slice
   * @returns {Promise<void>}
   */
  pasteSlice(uuid, anchor, slice) {
    return this.#queue(uuid, () => this.#services.editor.PasteSlice(uuid, anchor, /** @type {any[][]} */ (slice)))
      .then((changes) => this.#fold(uuid, changes))
  }

  /**
   * Which (kind, actions) Go can extract or transform this content into.
   * @param {string} uuid @param {string} sourceKind
   * @param {Array<{mimeType: string, content: string}>} entries
   * @returns {Promise<Array<{kind: string, actions: string[]}>>}
   */
  detectExtractions(uuid, sourceKind, entries) {
    return this.#queue(uuid, () => this.#services.editor.DetectExtractions(uuid, sourceKind, entries || []))
      .then((offers) => offers || [])
  }

  /**
   * MEMBERSHIP: add a block where `anchor` names. A block its creator already
   * named carries that name in `attrs.id`, which Go validates and adopts; an
   * unnamed block asks Go to mint.
   * @param {string} uuid @param {string} kind @param {Record<string, any>} attrs
   * @param {BlockAnchor} [anchor]
   * @param {{aliases?: string[]}} [opts]
   * @returns {Promise<void>}
   */
  createBlock(uuid, kind, attrs, anchor, opts) {
    const blockId = (attrs && typeof attrs.id === 'string') ? attrs.id : ''
    const op = this.#blockOp('create-block', blockId, kind, attrs || {}, opts && opts.aliases)
    return this.#applyOp(uuid, Object.assign(op, anchor || {}))
  }

  /** MEMBERSHIP: an attrs DELTA for one block.
   *  @param {string} uuid @param {string} blockId @param {string} kind
   *  @param {Record<string, any>} patch @returns {Promise<void>} */
  updateBlock(uuid, blockId, kind, patch) {
    return this.#applyOp(uuid, this.#blockOp('update-block', blockId, kind, patch))
  }

  /** MEMBERSHIP: one block stated WHOLE under the kind it now has — the same id,
   *  slot and aliases, `attrs` its entire payload.
   *  @param {string} uuid @param {string} blockId @param {string} kind
   *  @param {Record<string, any>} attrs @returns {Promise<void>} */
  replaceBlock(uuid, blockId, kind, attrs) {
    return this.#applyOp(uuid, this.#blockOp('replace-block', blockId, kind, attrs))
  }

  /** MEMBERSHIP: remove a block. @param {string} uuid @param {string} blockId @returns {Promise<void>} */
  deleteBlock(uuid, blockId) {
    return this.#applyOp(uuid, { type: 'delete-block', blockId: blockId })
  }

  /**
   * MEMBERSHIP: install the container's COMPLETE top-level block order. `order`
   * must name every block Go holds: a partial list is refused.
   * @param {string} uuid @param {string[]} order @returns {Promise<void>}
   */
  setBlockOrder(uuid, order) {
    return this.#applyOp(uuid, { type: 'set-order', blockId: '', order: order })
  }

  /**
   * A block extraction or transform: Go recognises the entries as `targetKind`
   * and applies `operation`, beside the source block or in its slot.
   * @param {string} uuid @param {string} blockId @param {string} targetKind
   * @param {string} operation @param {Array<{mimeType: string, content: string}>} entries
   * @returns {Promise<void>}
   */
  extract(uuid, blockId, targetKind, operation, entries) {
    return this.#queue(uuid, () => this.#services.editor.Extract(uuid, targetKind, entries || [], /** @type {any} */ (operation), blockId))
      .then((changes) => this.#fold(uuid, changes))
  }

  /** Re-runs a block's job; its progress arrives as the block changing.
   *  @param {string} uuid @param {string} blockId */
  retry(uuid, blockId) {
    this.#forget(uuid, 'retry ' + blockId, () => this.#services.editor.RetryBlockJob(uuid, blockId))
  }

  /**
   * Asks a question in this chat, as a new exchange after the last. Each block
   * goes as Go's block, its creator's name lifted from `attrs.id` ('' asks Go to
   * name it). The exchange made is folded in; its answer arrives as the block
   * changing.
   * @param {string} uuid
   * @param {ReadonlyArray<{kind: string, attrs?: Record<string, any>}>} question
   */
  chatAppendExchange(uuid, question) {
    const blocks = (question || []).map((b) => {
      const attrs = b.attrs || {}
      return { ID: typeof attrs.id === 'string' ? attrs.id : '', Kind: b.kind, Attrs: attrs, Aliases: [] }
    })
    this.#forget(uuid, 'append-exchange', () => this.#services.editor.AppendExchange(uuid, blocks)
      .then((changes) => this.#fold(uuid, changes)))
  }

  /**
   * A text-replace: one anchored run of a block's text, written by Go against
   * the block's CURRENT text. It takes the MARK, and it is the ONE place a mark
   * becomes Go's edit. The quote and the grain are demanded: an anchor missing
   * either resolves nowhere.
   *
   * The corrected block is folded in before this settles, and what settles is
   * which of three things happened: `ok`, `stale` (the anchor no longer names
   * the text, which Go refuses with a StaleText) or `error`. Never rejects.
   * @param {string} uuid
   * @param {Readonly<import('../contract/container-update-listener.js').SieveTextMark> & {blockId?: string}} mark
   * @param {string} replacement
   * @returns {Promise<string>} one of DocumentService.TextReplaceOutcome
   */
  replaceText(uuid, mark, replacement) {
    if (!mark || !mark.blockId) throw new ContractViolation('replaceText: the anchor must name the block it is in')
    if (!mark.quote) throw new ContractViolation('replaceText: the anchor must carry the quote it names')
    if (!mark.grain) throw new ContractViolation('replaceText: the anchor must carry the grain its occurrence is counted at')
    const edit = {
      BlockID: mark.blockId,
      Locator: mark.locator || '',
      Quote: mark.quote,
      Occurrence: mark.occurrence || 0,
      Grain: mark.grain,
      Start: mark.start || 0,
      End: mark.end || 0,
      Replacement: String(replacement == null ? '' : replacement),
    }
    return this.#queue(uuid, () => this.#services.editor.ReplaceText(uuid, edit)).then(
      (change) => { this.#fold(uuid, [change]); return DocumentService.TextReplaceOutcome.OK },
      (err) => {
        if (DocumentService.#causeOf(err).reason === DocumentService.TextReplaceOutcome.STALE) return DocumentService.TextReplaceOutcome.STALE
        console.warn('[document-service] text-replace failed', mark.blockId, err)
        return DocumentService.TextReplaceOutcome.ERROR
      })
  }

  /**
   * Switches a text-service feature on or off for THIS container alone, with
   * what it is to work with. What it finds arrives as marks; what an imperative
   * among the parameters changed is folded in.
   * @param {string} uuid @param {string} feature @param {boolean} enabled
   * @param {Record<string, any>} [parameters]
   */
  setFeature(uuid, feature, enabled, parameters) {
    this.#forget(uuid, 'feature ' + feature, () => this.#services.editor.SetFeature(uuid, feature, enabled, parameters || {})
      .then((changes) => this.#fold(uuid, changes)))
  }

  /**
   * One page of this notebook as it is drawn now, in the export shape, the seq
   * of the last record of the note's log it reflects, and the ink events that
   * follow it. Given `renderer`, Go may answer with the drawing that renderer
   * kept in place of the page; exactly one of `page` and `drawing` is set. An
   * empty `pageId` asks of the note alone, which Go always refuses.
   *
   * REJECTS when Go refuses; the Error's `reason` is Go's, one of
   * DocumentService.InkPageRefusal or ''.
   * @param {string} uuid @param {string} pageId @param {string} [renderer]
   * @returns {Promise<{page: Record<string, any>|null, drawing: string|null, seq: number, key: string, after: ReadonlyArray<InkEvent>}>}
   */
  inkPage(uuid, pageId, renderer) {
    return this.#queue(uuid, () => this.#services.notebooks.InkPage(uuid, pageId, renderer || '')).then(
      (answer) => ({
        page: /** @type {Record<string, any>|null} */ (answer.page || null),
        drawing: answer.page ? null : (answer.drawing || null),
        seq: answer.seq || 0,
        key: answer.key || '',
        after: /** @type {InkEvent[]} */ (answer.after || []),
      }),
      (err) => {
        throw Object.assign(new Error('ink-page ' + pageId + ' refused: ' + DocumentService.#messageOf(err)),
          { reason: String(DocumentService.#causeOf(err).reason || '') })
      })
  }

  /**
   * Hands Go the drawing made of one page of this notebook from the inkPage
   * answer whose key is `key`. Go keeps it while the note still stands at that key.
   * @param {string} uuid @param {string} pageId @param {string} key @param {string} drawing an SVG document
   */
  inkKeepDrawing(uuid, pageId, key, drawing) {
    this.#forget(uuid, 'keep-drawing', () => this.#services.notebooks.KeepDrawing(uuid, pageId, key, drawing))
  }

  /** Tells Go the reader has stayed on page `pageId` of this notebook.
   *  @param {string} uuid @param {string} pageId */
  inkPageViewed(uuid, pageId) {
    this.#forget(uuid, 'page-viewed', () => this.#services.notebooks.PageViewed(uuid, pageId))
  }

  /**
   * Asks the tablet this notebook came from to open it at page `pageId`, and
   * resolves what came of it. Rejects when Go asked nothing.
   * @param {string} uuid @param {string} pageId
   * @returns {Promise<{outcome: string, reason: string}>}
   */
  inkOpenOnTablet(uuid, pageId) {
    return this.#queue(uuid, () => this.#services.notebooks.OpenOnTablet(uuid, pageId))
      .then((opening) => ({ outcome: String(opening.outcome), reason: String(opening.reason || '') }))
  }

  /**
   * Makes a new document from the transcript of one page of this notebook and
   * resolves its uuid. Rejects when Go made nothing.
   * @param {string} uuid @param {string} pageId @returns {Promise<string>}
   */
  inkTranscriptDocument(uuid, pageId) {
    return this.#queue(uuid, () => this.#services.editor.NewDocumentFromTranscript(uuid, pageId)).then(String)
  }

  /**
   * Asks for this notebook to be named now, and resolves once the naming is
   * under way. Rejects with Go's words when nothing can name it now.
   * @param {string} uuid @returns {Promise<void>}
   */
  inkDescribe(uuid) {
    return this.#queue(uuid, () => this.#services.editor.NameNow(uuid))
  }

  /**
   * Subscribe to the ink events of this notebook, or of the Live view this uuid
   * names, in the order Go raised them.
   * @param {string} uuid @param {(event: InkEvent) => void} observer
   * @returns {() => void} unsubscribe
   */
  observeInk(uuid, observer) {
    if (typeof observer !== 'function') throw new ContractViolation('DocumentService.observeInk: observer must be a function')
    return this.#services.events.onInk((event) => { if (event && event.uuid === uuid) observer(event) })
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

  /**
   * @template T
   * @param {string} uuid @param {() => PromiseLike<T>} call @returns {Promise<T>}
   */
  #queue(uuid, call) {
    return this.#chain.enqueue(uuid, call)
  }

  /** Queues a call nobody awaits, logging its failure.
   *  @param {string} uuid @param {string} label @param {() => PromiseLike<unknown>} call */
  #forget(uuid, label, call) {
    this.#queue(uuid, call).catch((err) => console.warn('[document-service] ' + label + ' failed', uuid, err))
  }

  /** A paste whose answer carries the changes it made.
   *  @param {string} uuid @param {() => PromiseLike<{result: any, changes: BlockChange[]}>} call
   *  @returns {Promise<PasteResult>} */
  #pasted(uuid, call) {
    return this.#queue(uuid, call).then((pasted) => {
      this.#fold(uuid, pasted.changes)
      return pasted.result
    })
  }

  /** @param {string} uuid @param {Record<string, any>} op @returns {Promise<void>} */
  #applyOp(uuid, op) {
    return this.#queue(uuid, () => this.#services.editor.ApplyOp(uuid, /** @type {any} */ (op)))
      .then((changes) => this.#fold(uuid, changes))
  }

  /** A block op as Go reads one. Every kind's payload rides in `attrs`.
   *  @param {string} type @param {string} blockId @param {string} kind
   *  @param {Record<string, any>} [attrs] @param {string[]} [aliases]
   *  @returns {Record<string, any>} */
  #blockOp(type, blockId, kind, attrs, aliases) {
    const op = /** @type {Record<string, any>} */ ({ type: type, blockId: blockId, kind: kind, attrs: attrs || {} })
    if (aliases && aliases.length) op.aliases = aliases
    return op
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
   *  @param {string} uuid @param {any} content the editor's Content @returns {Loaded} */
  #loaded(uuid, content) {
    this.#reset(uuid, content)
    const container = /** @type {any} */ (content.container)
    const traits = content.traits || {}
    return {
      body: content.body || '',
      meta: { mode: content.mode || 'wysiwyg' },
      scroll: (content.tab && content.tab.scroll) || 0,
      version: Number((container && container.meta && container.meta.version) || 0),
      presenting: !!(content.tab && content.tab.presenting),
      traits: Object.freeze({
        holdsText: !!traits.holdsText,
        readOnly: !!traits.readOnly,
        reloadOnContentChange: !!traits.reloadOnContentChange,
      }),
    }
  }

  /** Resets the container's model to the content Go served.
   *  @param {string} uuid @param {any} content the editor's Content */
  #reset(uuid, content) {
    const model = this.#feed.get(uuid)
    if (!model) return
    const container = content.container || null
    model.applyLoad({
      uuid: container ? container.uuid : undefined,
      name: container ? container.name : undefined,
      meta: container ? container.meta : undefined,
      blocks: content.blocks || [],
      abilities: content.abilities || undefined,
    })
  }

  /** What Go marshalled of the error a call returned; {} when it marshalled none.
   *  @param {unknown} err @returns {Record<string, any>} */
  static #causeOf(err) {
    const cause = err && typeof err === 'object' ? /** @type {any} */ (err).cause : null
    return cause && typeof cause === 'object' ? cause : {}
  }

  /** @param {unknown} err @returns {string} */
  static #messageOf(err) {
    return err instanceof Error ? err.message : String(err)
  }
}
