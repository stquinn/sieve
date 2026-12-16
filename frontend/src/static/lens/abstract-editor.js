// @ts-check
// The stable identity for one open document's editing session: the uuid, dirty
// state, the save/destroy contract, and the document's INPUT SURFACE.
//
// Mode is DERIVED from the mounted surface, so there is no stored mode to fall
// out of sync. WHICH modes there are is the concrete lens's vocabulary: this
// class names none of them.

import { Lens } from './lens.js'
import { ContractViolation } from '../contract/sieve-block.js'
import { LensCapability } from '../contract/lens-capabilities.js'
import { INERT_LENS_HOST, EditorCall } from '../contract/lens-host.js'
import { SelectionModel } from './document-editor/selection-model.js'
import { AddressStatus } from '../renderers/address-status.js'
import { ButtonGroup, ToolbarButton, ToolbarPlace, ToolbarSeparator } from '../renderers/toolbar-button.js'
import { SurfaceEvent } from './abstract-surface.js'
import { OpType, PasteOutcome } from '../generated/bindings/sieve/sieve/block/models.js'

/**
 * @typedef {import('./abstract-surface.js').AbstractSurface} AbstractSurface
 * @typedef {import('./abstract-surface.js').SurfaceEventMsg} SurfaceEventMsg
 * @typedef {import('../contract/container-provider.js').BlockContainerProvider} BlockContainerProvider
 * @typedef {import('../contract/lens-capabilities.js').LensCapabilities} LensCapabilities
 * @typedef {import('../renderers/toolbar-button.js').ToolbarItem} ToolbarItem
 */

/**
 * How the mode toggle is drawn while a mode is in force: an icon or a text, and
 * a title saying what pressing it does.
 * @typedef {Readonly<{iconHtml?: string, text?: string, title: string}>} ModeToggleFace
 */

/** The one kind whose whole payload is text, so an empty one carries nothing. */
const PROSE_KIND = 'prose'

/** The full repertoire of an editing lens, before a subclass's identity or a
 *  missing dependency narrows it. */
const EVERY_CAPABILITY = Object.freeze({
  [LensCapability.MARKDOWN]: true,
  [LensCapability.MENTIONS]: true,
  [LensCapability.COMMANDS]: true,
  [LensCapability.BLOCKS]: true,
  [LensCapability.ASK]: true,
})

/**
 * @typedef {object} AbstractEditorOptions
 * @property {any} [provider]
 *   the mounted container's provider, pre-bound to one container by the host.
 *   REQUIRED: possession of a provider is what authorizes a lens to present a
 *   container at all.
 * @property {() => Promise<{body?: string, scroll?: number}>} [loadContainer]
 *   the HOST's loader for this container; `reload()` invokes it and repaints from
 *   the model it reseeded. Absent means this editor cannot reload.
 * @property {object|null} [mentionService]
 *   the `@`-picker peer the WYSIWYG surface hosts. Optional: without it the
 *   editor simply has no `@` picker.
 * @property {object|null} [macroCatalog]
 *   what the HOST offers the `{` picker — the block kinds and the host verbs a
 *   surface composes its own presets onto. Optional: without it a surface's
 *   picker offers its presets alone.
 * @property {object|null} [commandService]
 *   the `/` picker's peer, enumerating the backend verbs this mount may dispatch.
 *   Optional: without it the editor simply has no `/` picker.
 * @property {object|null} [codeFormattingService]
 *   what a code menu asks to pretty-print source. Optional: without it no Format
 *   is offered.
 * @property {import('../contract/ink-container-provider.js').InkPagePort|null} [inkPages]
 *   the host's InkPagePort, handed to every renderer this editor's surface
 *   builds. Optional: without it a notebook's page shows its image.
 * @property {import('../contract/lens-host.js').LensHost|null} [lensHost]
 *   the host's services (desktop, look, ask, help), used by this editor and
 *   handed to every renderer its surface builds. Optional: without it the
 *   editor has the inert host, whose services do nothing.
 * @property {() => boolean} [fileDropsArriveNatively]
 *   whether the host delivers a file dropped on the page through
 *   `placeFileDrop`, asked at each drop. Optional: without it the page's own
 *   `drop` places a dropped file.
 * @property {unknown} [viewState]
 *   what `viewState` answered on an earlier editor of the same lens over the
 *   same container, for the surface this editor creates to open where that one
 *   was left. Optional: without it the surface opens as for a first reading.
 */

export class AbstractEditor extends Lens {
  /** @type {string} */
  #uuid

  /** @type {boolean} whether the surface holds an edit it has not handed to the container */
  #holdsEdits = false

  /** @type {ReturnType<typeof setTimeout>|null} set from the surface handing its edits over until the host is heard on them */
  #handedTimer = null

  /** @type {AbstractSurface|null} */
  #surface = null

  /** @type {Array<(event: SurfaceEventMsg) => void>} surface-event registrants */
  #eventListeners = []

  /** @type {SelectionModel} the editor-private authority on selection/caret
   *  context OUTSIDE the surface. Fed via #feedSelectionModel, pulled through
   *  getSelectionContext. */
  #selectionModel

  /** @type {Readonly<LensCapabilities>} this lens's published specification:
   *  what its class can innately do, narrowed by the dependencies it was
   *  actually given. Computed once in the constructor and frozen — the lens
   *  instance is the single authority on it. */
  #capabilities

  /** @type {(() => Promise<{body?: string, scroll?: number}>)|null} */
  #loadContainer = null

  /** @type {object|null} the `@` picker's peer, held for the WYSIWYG surface. */
  #mentionService = null

  /** @type {object|null} the `{` picker's host half, held for the surface that
   *  composes its own presets onto it. */
  #macroCatalog = null

  /** @type {object|null} the `/` picker's peer, held for the WYSIWYG surface. */
  #commandService = null
  /** @type {import('../shell/trigger-host.js').TriggerPlacement|null} where the
   *  host wants this editor's trigger picker placed; null leaves it to the surface. */
  #triggerPlacement = null

  /** @type {object|null} what a code menu asks to pretty-print source. */
  #codeFormattingService = null

  /** @type {import('../contract/ink-container-provider.js').InkPagePort|null} */
  #inkPages = null

  /** @type {import('../contract/lens-host.js').LensHost} */
  #lensHost = INERT_LENS_HOST

  /** @type {() => boolean} */
  #fileDropsArriveNatively

  /** @type {unknown} the view state the next surface is handed: the one this editor was
   *  handed, until a surface it replaced answered one */
  #viewState = null

  /** @type {AddressStatus|null} built on demand over the mention peer. */
  #addressStatus = null

  /** @type {Promise<boolean>|null} the in-flight mode flip; reentrant setMode coalesces onto it */
  #modeFlip = null

  /** @type {boolean} AI-block visibility for THIS editor (mirrored as a CSS class on the root) */
  #showAiBlocks = true

  /** @type {boolean} whether THIS editor is presenting (mirrored as a CSS class on the root) */
  #presenting = false

  /** @type {boolean} set while a whole-container LOAD is mid-flight. A save
   *  would race the re-render, and a cue names blocks against a model halfway
   *  through being reset; the repaint at the end answers both. */
  #reloadInProgress = false

  /**
   * @param {string}                uuid    — document uuid; the editor's fixed identity
   * @param {AbstractEditorOptions} [options]
   */
  constructor(uuid, options = {}) {
    super(options.provider)
    if (!uuid) throw new ContractViolation('AbstractEditor: uuid is required')
    this.#uuid = uuid
    this.#selectionModel = new SelectionModel(uuid)
    // Bridge the SelectionModel push onto the editor's ONE onEvent stream.
    this.#selectionModel.onUpdate((ctx) => {
      this.#emitEvent({ type: 'selection-update', context: ctx })
      // An ADVERT, not a request: nothing here waits for or reads an answer.
      this.advertiseSelection(ctx)
    })
    this.#loadContainer = options.loadContainer || null
    this.#mentionService = options.mentionService || null
    this.#macroCatalog = options.macroCatalog || null
    this.#commandService = options.commandService || null
    this.#triggerPlacement = options.triggerPlacement || null
    this.#codeFormattingService = options.codeFormattingService || null
    this.#inkPages = options.inkPages || null
    this.#lensHost = options.lensHost || INERT_LENS_HOST
    this.#fileDropsArriveNatively = options.fileDropsArriveNatively || (() => false)
    this.#viewState = options.viewState ?? null
    this.#capabilities = this.#deriveCapabilities()
  }

  /**
   * @override — the editor's OWN uuid, fixed at construction and outliving any
   * one mount.
   * @returns {string}
   */
  get uuid() { return this.#uuid }

  /**
   * The reader's view of the container: the surface's own while one is
   * presented, else the one the next surface is handed. The host keeps it across a
   * tab switch and hands it to the next editor over the container.
   * @returns {unknown}
   */
  get viewState() { return this.#surface ? this.#surface.viewState() : this.#viewState }

  /** @protected @returns {unknown} the view state for the surface this editor creates next */
  get _handedViewState() { return this.#viewState }

  /**
   * @override — the base's provider, WIDENED: which verbs are present IS the
   * capability declaration this class probes for, so a narrower type would make
   * every probe an error.
   * @returns {any}
   */
  get provider() { return super.provider }

  /**
   * The abilities of this CLASS, before any dependency narrows them. A subclass
   * whose identity forbids one says so here, and no dependency can grant it back.
   * @protected
   * @returns {Readonly<LensCapabilities>}
   */
  get _innateCapabilities() { return /** @type {any} */ (EVERY_CAPABILITY) }

  /**
   * The ONE artifact a consumer reads to know what this lens can do. The SAME
   * frozen object for the lens's whole life: a mount cannot renegotiate it, and
   * nothing outside may author one.
   * @returns {Readonly<LensCapabilities>}
   */
  getCapabilities() { return this.#capabilities }

  /** Innate abilities narrowed by what this lens was actually given. Called ONCE,
   *  from the constructor, against the options already stored.
   *
   *  `blocks` needs a host editor that applies a block op. `ask` needs the
   *  lens's own `askAi` and a container that can hold the exchange it starts:
   *  one the lens mints blocks in, or a chat, which takes a question as an
   *  exchange of its own through the host editor's AppendExchange.
   *  @returns {Readonly<LensCapabilities>} */
  #deriveCapabilities() {
    const innate = /** @type {any} */ (this._innateCapabilities)
    const blocks = !!innate[LensCapability.BLOCKS] && typeof this.#lensHost.editor?.ApplyOp === 'function'
    return Object.freeze({
      [LensCapability.MARKDOWN]: !!innate[LensCapability.MARKDOWN],
      [LensCapability.MENTIONS]: !!innate[LensCapability.MENTIONS] && !!this.#mentionService,
      [LensCapability.COMMANDS]: !!innate[LensCapability.COMMANDS] && !!this.#commandService,
      [LensCapability.BLOCKS]: blocks,
      [LensCapability.ASK]: !!innate[LensCapability.ASK]
        && typeof (/** @type {any} */ (this)).askAi === 'function'
        && (blocks || (typeof (/** @type {any} */ (this.provider)).getExchanges === 'function'
          && typeof this.#lensHost.editor?.AppendExchange === 'function')),
    })
  }

  /** @returns {boolean} */
  get canEditBlocks() { return this.#capabilities.blocks }

  /** What this lens invites you to write in it while it is empty. A fact of the
   *  class, like its mode and its capabilities — a mount does not name it.
   *  @returns {string} */
  get placeholder() { return 'Start writing…' }

  /**
   * This MOUNT's key claims: keys the lens takes before its surface, its
   * interaction policy and the editor core ever see them. Asked from the
   * surface's pre-core keydown hook, so the claim composes with the Enter
   * family's existing ordering rather than bypassing it.
   *
   * PRECEDENCE IS FOCUS, and by construction: the hook fires on the view the
   * keystroke landed in, so two live editors on one page never contend.
   *
   * The base claims NOTHING — an editing lens that has not said otherwise wants
   * the ordinary editor behaviour for every key.
   * @param {KeyboardEvent} _event
   * @returns {boolean} whether the keypress was consumed
   */
  claimKey(_event) { return false }

  /**
   * A `@` candidate was accepted in a mount that cannot hold a block, so the
   * echo went into the text and the candidate itself has nowhere to be. A lens
   * whose host keeps a manifest overrides this to pass it on; the base drops it,
   * which is the right answer for a document — there the mention became a block.
   * @param {import('../shell/mention-service.js').MentionCandidate} _candidate
   */
  onMentionAccepted(_candidate) {}

  /** The mounted surface's text as ONE string, blocks joined by newlines — the
   *  read half of the coordinate space `deletePlainRange` cuts in.
   *  @returns {string} */
  plainText() { return this.#surface ? this.#surface.plainText() : '' }

  /** Cuts `[start, end)` out of that text as one tracked edit.
   *  @param {number} start @param {number} end */
  deletePlainRange(start, end) {
    if (this.#surface) this.#surface.deletePlainRange(start, end)
  }

  /**
   * The documents this lens's host says are attached, by title: every `@Title`
   * token naming one is marked where it is written.
   *
   * IT IS THE HOST'S ANSWER, NOT THE LENS'S. A lens holds no manifest — the
   * arrangement it sits in does — so a mount that keeps none simply never calls
   * this and nothing is marked, which is the correct reading of a document
   * where a mention became a block instead.
   * @param {ReadonlyArray<string|undefined>} titles
   */
  setMentionTitles(titles) {
    if (this.#surface) this.#surface.setMentionTitles(titles)
  }

  /**
   * The command this lens's host says the draft currently resolves to: the
   * leading `/verb` token is marked where it is written.
   *
   * IT IS THE HOST'S ANSWER, NOT THE LENS'S, for the reason `setMentionTitles`
   * is: the registry of verbs belongs to the arrangement, so a mount that keeps
   * none never calls this and nothing is marked.
   * @param {string|null} verb the command name, without its slash
   */
  setCommandVerb(verb) {
    if (this.#surface) this.#surface.setCommandVerb(verb)
  }

  /** The title of the marked `@Title` token at `pos`, or null where none is
   *  marked — which is every position of a lens whose host keeps no manifest.
   *  @param {number} pos @returns {string|null} */
  mentionTitleAt(pos) {
    return this.#surface ? this.#surface.mentionTitleAt(pos) : null
  }

  get mentionService() { return this.#mentionService }

  /** What the host offers this editor's `/` picker, or null.
   *  @returns {object|null} */
  get commandService() { return this.#commandService }

  /** What the host offers this editor's `{` picker, or null.
   *  @returns {object|null} */
  get macroCatalog() { return this.#macroCatalog }

  /** The placement the host chose for this editor's trigger picker, or null when
   *  the surface decides for itself.
   *  @returns {import('../shell/trigger-host.js').TriggerPlacement|null} */
  get triggerPlacement() { return this.#triggerPlacement }

  /** What a code menu in this editor asks to pretty-print source, or null.
   *  @returns {object|null} */
  get codeFormattingService() { return this.#codeFormattingService }

  /** The host's InkPagePort, which this editor's surface hands every renderer it
   *  builds, or null.
   *  @returns {import('../contract/ink-container-provider.js').InkPagePort|null} */
  get inkPages() { return this.#inkPages }

  /** The host's LensHost, which this editor speaks to and its surface hands
   *  every renderer it builds; the inert one when the host gave none.
   *  @returns {import('../contract/lens-host.js').LensHost} */
  get lensHost() { return this.#lensHost }

  /** What this editor has learned about whether the coordinates its blocks render
   *  still resolve; null in bare constructions. Owned HERE, not by the workspace,
   *  so its memory dies with the editor and reopening asks again.
   *  @returns {AddressStatus|null} */
  get addressStatus() {
    if (!this.#addressStatus && this.#mentionService) {
      this.#addressStatus = new AddressStatus(/** @type {any} */ (this.#mentionService))
    }
    return this.#addressStatus
  }

  /** @returns {AbstractSurface|null} The mounted input surface, or null. */
  get surface() { return this.#surface }

  /** Current editing mode, DERIVED from the mounted surface; the subclass default
   *  applies before any surface mounts.
   *  @returns {string} */
  get mode() { return this.#surface ? this.#surface.mode : this._defaultMode }

  /**
   * The modes this lens can be presented in. ABSTRACT: the repertoire is the
   * concrete lens's vocabulary, and `setMode` refuses any target outside it.
   * @protected
   * @returns {ReadonlyArray<string>}
   */
  get _modes() {
    throw new ContractViolation('AbstractEditor: _modes must be declared by the concrete editor type')
  }

  /**
   * The mode in force before any surface mounts. ABSTRACT, for the reason
   * `_modes` is.
   * @protected
   * @returns {string}
   */
  get _defaultMode() {
    throw new ContractViolation('AbstractEditor: _defaultMode must be declared by the concrete editor type')
  }

  /**
   * The one mode whose surface presents the container AS BLOCKS, reading the
   * model on its bootstrap cue. Every other mode of the repertoire is a verbatim
   * buffer, seeded by the container's own projection. Null for a lens that never
   * presents blocks.
   * @protected
   * @returns {string|null}
   */
  get _blockMode() { return null }

  /**
   * The modes whose surface needs no seed: it reads the container on its
   * bootstrap cue, as the block mode's does. A lens whose other modes are further
   * views of the container, rather than verbatim buffers, names them here too.
   * Two seedless modes are flipped between without the container being asked for
   * anything, so a lens that cannot edit blocks flips between them, and the
   * surface it leaves hands the next one where the reader was.
   * @protected
   * @returns {ReadonlyArray<string>}
   */
  get _seedlessModes() { return this._blockMode === null ? [] : [this._blockMode] }

  /** @returns {unknown|null} the mounted surface's own editing engine, opaque to
   *  this class; null when no surface is mounted or the surface exposes none. */
  get editorPane() { return this.#surface ? this.#surface.editorPane : null }

  /**
   * Whether the lens holds an edit it has not handed to the container. It says
   * nothing of whether the container has been saved: that is the host's to say.
   * @returns {boolean}
   */
  get holdsEdits() { return this.#holdsEdits }

  /**
   * The host has said whether the container is saved. An edit this lens has
   * handed over is the host's to answer for from now on, so the lens lets go
   * of it; an edit it still holds stays held.
   */
  saveStateHeard() {
    if (this.#handedTimer) this._setHoldsEdits(false)
  }

  /**
   * Records whether the lens holds an edit it has not handed over, and tells the
   * event stream when that changes, as `{type: 'held-edits', held}`.
   * @protected
   * @param {boolean} held
   */
  _setHoldsEdits(held) {
    if (this.#handedTimer) { clearTimeout(this.#handedTimer); this.#handedTimer = null }
    if (this.#holdsEdits === held) return
    this.#holdsEdits = held
    this.#emitEvent({ type: 'held-edits', held: held })
  }

  /**
   * The surface handed over what it held. The lens goes on answering that it
   * holds the edit until the host is heard on this container (saveStateHeard), so that nothing
   * reads "no edit anywhere" in the gap between the two; an edit the host says
   * nothing of is let go after HANDED_GRACE_MS. A lens whose container is not
   * saved by being handed the edit overrides this to keep holding it.
   * @protected
   */
  _editsHanded() {
    if (!this.#holdsEdits || this.#handedTimer) return
    this.#handedTimer = setTimeout(() => { this._setHoldsEdits(false) }, AbstractEditor.HANDED_GRACE_MS)
  }

  /** How long a handed-over edit is still answered as held with no word from the host. */
  static HANDED_GRACE_MS = 1000

  /**
   * Registers a listener for the editor-domain event stream: the mounted
   * surface's events plus the editor's OWN mode-changed / mode-change-failed /
   * presenting-changed.
   * @param {(event: SurfaceEventMsg) => void} fn
   * @returns {() => void} unsubscribe
   */
  onEvent(fn) {
    this.#eventListeners.push(fn)
    return () => {
      this.#eventListeners = this.#eventListeners.filter((l) => l !== fn)
    }
  }

  /** @param {SurfaceEventMsg} event */
  #emitEvent(event) {
    for (const fn of this.#eventListeners) {
      try { fn(event) } catch (e) { console.error('[editor] surface-event listener threw', e) }
    }
  }

  /**
   * The SurfaceListener handler. Feeds the SelectionModel FIRST, so an onEvent
   * handler pulling getSelectionContext() sees the fresh context.
   * @param {SurfaceEventMsg} event
   */
  onSurfaceEvent(event) {
    this.#feedSelectionModel(event)
    this.#emitEvent(event)
    const type = event && event.type
    // Both kinds of content change refresh what MEASURES the document; only an
    // authored one is an edit the surface holds.
    if (type === 'doc-changed' || type === 'doc-projected') this.#emitStats()
    if (type === 'doc-changed') this._setHoldsEdits(true)
    else if (type === 'edits-handed') this._editsHanded()
  }

  /** The current frozen SelectionContext — the pull path for actions needing the
   *  caret/selection context WITHOUT reaching into PM or the DOM.
   *  @returns {import('./document-editor/selection-model.js').SelectionContext} */
  getSelectionContext() { return this.#selectionModel.getContext() }

  /** Subscribes to `selection-update`, fired on meaningful change only.
   *  @param {(ctx: import('./document-editor/selection-model.js').SelectionContext) => void} fn
   *  @returns {() => void} unsubscribe */
  onSelectionUpdate(fn) { return this.#selectionModel.onUpdate(fn) }

  /** The ONE place the SelectionModel is fed. Called BEFORE #emitEvent.
   *  @param {SurfaceEventMsg} event */
  #feedSelectionModel(event) {
    const s = this.#surface
    if (!s) return
    const t = event && event.type
    if (t === 'selection-changed' || t === 'transaction' || t === 'focus-changed') {
      const raw = s.feedSelection()
      if (raw) this.#selectionModel.ingest(raw)
    } else if (t === 'scroll-changed') {
      // Its OWN channel: a raw selection descriptor carries no scroll field and
      // must not be able to reset it.
      this.#selectionModel.setScroll(s.feedScroll())
    }
    if (t === 'focus-changed') {
      this.#selectionModel.setFocusZone(this.#deriveFocusZone())
    }
  }

  /** Derives the focus zone from live DOM focus plus the mounted surface:
   *  'markdown' for a verbatim buffer, 'block-inner' for an inner form control
   *  inside a sieve block, else 'editor'.
   *  @returns {import('./document-editor/selection-model.js').SelectionContext['focusZone']} */
  #deriveFocusZone() {
    if (this.mode !== this._blockMode) return 'markdown'
    const active = (typeof document !== 'undefined') ? document.activeElement : null
    if (active && typeof active.closest === 'function' && active.closest('.sieve-block__edit')) {
      return 'block-inner'
    }
    return 'editor'
  }

  /**
   * Builds the input surface for a mode. ABSTRACT: which surface classes an
   * editor can present is TYPE-DEFINING knowledge on the concrete editor, which
   * hands the surface THIS editor (`host`) — no services bag.
   * @protected
   * @param {string} mode
   * @returns {AbstractSurface}
   */
  _createSurface(mode) {
    throw new ContractViolation('AbstractEditor: _createSurface must be implemented by the concrete editor type')
  }

  /**
   * Presents the input surface for a mode. The ONE place surfaces are swapped:
   * the reader's view the outgoing surface answers, when it answers one, is what
   * the new surface is handed.
   * @param {string} mode
   * @param {HTMLElement} rootEl  — the editor's root
   * @param {unknown}     content — surface seed (markdown string, or {body, blocks})
   * @returns {AbstractSurface} the mounted surface
   */
  presentSurface(mode, rootEl, content) {
    if (this.#surface) this.#viewState = this.#surface.viewState() ?? this.#viewState
    if (this.isMounted) this.unmount()
    const next = this._createSurface(mode)
    if (!next || typeof next.mount !== 'function' || typeof next.unmount !== 'function') {
      throw new ContractViolation('AbstractEditor: _createSurface must return a surface')
    }
    // A mount root can arrive pre-classed by a PREVIOUS editor's toggle.
    rootEl.classList.toggle('hide-ai-blocks', !this.#showAiBlocks)
    rootEl.classList.toggle('presenting', this.#presenting)
    next.mount(rootEl, content)
    next.setPresenting(this.#presenting)
    this.#surface = next
    // Mount LAST: subscribing cues immediately with the whole container, so the
    // surface mounts empty and the bootstrap cue paints it. Painting the WHOLE
    // container is only safe here, at open — no undo history yet to lose.
    super.mount(rootEl)
    // Seed stats for the new surface; doc-changed emits them thereafter.
    this.#emitStats()
    this.#emitEvent(SurfaceEvent.TOOLBAR_CHANGED)
    return next
  }

  /**
   * Presents a mode with the seed that mode requires — the ONE way a HOST puts a
   * container on screen. Which seed a surface needs is this lens's knowledge, so
   * a caller supplies a mode and a root and nothing else: a host that also
   * supplied the content could seed a verbatim buffer with something the
   * container never said.
   *
   * A mode outside this lens's repertoire presents its default mode: the host
   * states the shape the reader left the container in, and a lens with fewer
   * shapes has only its own to offer.
   *
   * A markdown projection that never arrives leaves the buffer unpresentable,
   * and the container is then presented as blocks, the shape it can always be
   * read in. Only a lens with a block mode has a verbatim mode to fail.
   * @param {string} mode
   * @param {HTMLElement} rootEl — the editor's root
   * @returns {Promise<AbstractSurface>} the mounted surface
   */
  async presentMode(mode, rootEl) {
    const shape = this._modes.includes(mode) ? mode : this._defaultMode
    let seed
    try {
      seed = await this.#seedFor(shape)
    } catch (err) {
      console.error('[editor] the container did not project its text; presenting its blocks instead', err)
      return this.presentSurface(/** @type {string} */ (this._blockMode), rootEl, null)
    }
    return this.presentSurface(shape, rootEl, seed)
  }

  /**
   * The seed a surface needs to be presented in `mode`.
   *
   * A verbatim buffer is seeded by the container's own projection — the ask that
   * also hands the container's text over to that buffer, which is why a buffer
   * surface is never presented without it. A seedless mode reads the model on its
   * bootstrap cue and needs no seed at all.
   *
   * REJECTS when the projection does not arrive, or there is no editor to ask
   * for it: an unseeded verbatim buffer would state that the container is empty.
   * @param {string} mode
   * @returns {Promise<string|null>}
   */
  #seedFor(mode) {
    if (this._seedlessModes.includes(mode)) return Promise.resolve(null)
    const editor = this.#lensHost.editor
    if (typeof editor?.EnterMarkdown !== 'function') return Promise.reject(new ContractViolation('the host carries no editor to project the container\'s text'))
    return editor.EnterMarkdown(this.#uuid)
  }

  /**
   * @override — tears the surface down BEFORE the base drops the subscription and
   * empties the root. The order is load-bearing: a WysiwygSurface destroys a live
   * ProseMirror view, which must still own its DOM when it does.
   */
  unmount() {
    if (this.#surface) {
      this.#surface.unmount()
      this.#surface = null
    }
    super.unmount()
  }

  /**
   * @override — the container changed. WHO changed it is deliberately unsayable.
   * Re-READS, since nothing is carried in the cue. Suppressed during a
   * host-driven load, which repaints anyway.
   * @param {Readonly<{blockIds: ReadonlyArray<string>, orderChanged: boolean, replaced?: ReadonlyArray<string>}>} change
   */
  paint(change) {
    if (this.#reloadInProgress) return
    const surface = this.#surface
    if (!surface) return
    surface.applyContainerChange(change || { blockIds: [], orderChanged: false, replaced: [] }, this.provider)
  }

  /**
   * The contract's optional marks cue: one feature's COMPLETE set of text marks
   * for one block, replacing what is drawn for that pair. Unlike `paint` it
   * carries its answer, because marks are the host's derived reading of a block
   * and not container state there is anything to read back.
   *
   * WHICH producer's findings these are is passed through rather than judged
   * here: the surface owns the drawing, so it owns knowing which of its
   * decoration sets a feature belongs to.
   *
   * It is NOT suppressed during a load. A mark is placed by finding its quote in
   * what is drawn, so one arriving against a half-replaced document simply
   * resolves against the document that ends up there.
   * @param {string} feature
   * @param {string} blockId
   * @param {ReadonlyArray<import('../contract/container-update-listener.js').SieveTextMark>} marks
   */
  onMarksChanged(feature, blockId, marks) {
    if (this.#surface) this.#surface.setTextMarks(feature, blockId, marks || [])
  }

  /**
   * The contract's optional result cue: one feature's whole result, in the
   * host's order and with its count, after the per-block cues of the same frame.
   * The surface holds the reader's place in it. Chrome that shows the count — a
   * find bar's "n of m" — learns it moved from the `marks-changed` event; which
   * producers a listener cares about is the listener's business.
   * @param {string} feature
   * @param {Readonly<import('../contract/container-update-listener.js').MarkResult>} result
   */
  onMarkResult(feature, result) {
    if (this.#surface) this.#surface.setMarkResult(feature, result)
    this.#emitEvent({ type: 'marks-changed', feature: feature })
  }

  /**
   * Asks for what belongs in a marked run's place. The mark is one the surface
   * is drawing — the host resolves its anchor in the block's current text — so
   * this lens computes no position and writes nothing itself: the corrected
   * block arrives as an ordinary container change, and a run that has moved on
   * arrives as nothing.
   *
   * The surface is FLUSHED first. The host rewrites the block text it holds and
   * echoes the whole block back, so anything typed since the last debounced sync
   * must reach it before the rewrite is computed — otherwise the echo places
   * text that predates the typing, and the typing is gone.
   *
   * A lens that edits no blocks, or one whose host's editor cannot write text
   * this way, asks nothing.
   * @param {Record<string, any>} mark a mark from `getSelectionContext().textMarks`
   * @param {string} replacement
   */
  replaceText(mark, replacement) {
    if (!mark || !mark.blockId || !this.canEditBlocks) return
    const editor = this.#lensHost.editor
    if (typeof editor?.ReplaceText !== 'function') return
    if (this.#surface) this.#surface.flushPending()
    const edit = Object.assign({}, mark, { replacement: String(replacement == null ? '' : replacement) })
    EditorCall.settle(editor.ReplaceText(this.provider.getUuid(), /** @type {any} */ (edit)), 'text-replace in ' + mark.blockId)
  }

  #emitStats() { this.#emitEvent({ type: 'stats', ...this.stats() }) }

  /** The current document stats, DELEGATED to the active surface. A PULL seam, so
   *  a consumer arriving after the initial seed reads the current value.
   *  @returns {import('./abstract-surface.js').SurfaceStats} */
  stats() {
    return this.#surface ? this.#surface.stats() : { chars: 0, lines: 0, blockCount: 0 }
  }

  // Each find verb DELEGATES to the mounted surface, which is where the matches
  // are drawn and therefore the only place that knows where the reader stands
  // among them. Nothing here searches: the matches arrive as the host's find
  // marks, so a surface that draws none stands on nothing.

  /** @returns {{current:number,total:number}} */
  findPosition() { return this.#surface ? this.#surface.findPosition() : { current: 0, total: 0 } }

  /** @param {number} delta +1 for the next match, -1 for the previous
   *  @returns {{current:number,total:number}} */
  findStep(delta) { return this.#surface ? this.#surface.findStep(delta) : { current: 0, total: 0 } }

  /** Brings the match the reader is standing on into view, without stepping. */
  showFindMark() { if (this.#surface) this.#surface.showFindMark() }

  /** @returns {boolean} whether the match the reader is standing on has been brought into view */
  findMarkShown() { return this.#surface ? this.#surface.findMarkShown() : false }

  /** The match the reader is standing on, as the anchor a replace is spent
   *  through — `replaceText` takes exactly this.
   *  @returns {Record<string, any>|null} */
  currentFindMark() { return this.#surface ? this.#surface.currentFindMark() : null }

  /**
   * Hands the container the whole raw buffer this lens holds — the whole-content
   * flavour of `flush` — on the host's editor (`UpdateMarkdown`). Deliberately
   * NOT `setContents`: that means "re-parse this", and a half-typed break-glass
   * buffer must not be re-parsed. A lens that cannot edit its container's
   * blocks, or a host whose editor keeps no buffer, hands over nothing.
   * @param {string} raw
   */
  setRawContent(raw) {
    const editor = this.#lensHost.editor
    if (!this.canEditBlocks || typeof editor?.UpdateMarkdown !== 'function') return
    EditorCall.settle(editor.UpdateMarkdown(this.#uuid, raw || ''), 'hand-over of the buffer of ' + this.#uuid)
  }

  /** Pastes a clipboard's text views through the mounted surface's paste path, so
   *  it produces the same document a Mod+V of a clipboard holding only them would.
   *  @param {string} text its text/plain view @param {string} [html] its text/html view
   *  @returns {Promise<PasteOutcome>} */
  pasteText(text, html) {
    return this.#surface ? this.#surface.pasteText(text, html) : Promise.resolve(PasteOutcome.OutcomeNothing)
  }

  /** Pastes text literally at the caret of the mounted surface: no smart paste, no
   *  markdown parse. @param {string} text @returns {boolean} true when pasted */
  pastePlainText(text) {
    return this.#surface ? this.#surface.pastePlainText(text) : false
  }

  /** Places clipboard-shaped entries at the caret through the mounted surface's
   *  paste path, as a `place` paste.
   *  @param {import('../contract/container-provider.js').ContentEntry[]} entries
   *  @returns {Promise<PasteOutcome>} */
  pasteEntries(entries) {
    return this.#surface ? this.#surface.pasteEntries(entries) : Promise.resolve(PasteOutcome.OutcomeNothing)
  }

  /** Places the files the desktop app holds from a file drop, at the point the
   *  drop landed, through the mounted surface.
   *  @param {number} x @param {number} y the point, as a DOM event's clientX and clientY
   *  @returns {boolean} whether the drop was placed */
  placeFileDrop(x, y) {
    return this.#surface ? this.#surface.placeFileDrop(x, y) : false
  }

  /** Whether the host delivers a file dropped on this editor through
   *  `placeFileDrop`. While it does, the page's own `drop` of files places
   *  nothing.
   *  @returns {boolean} */
  get fileDropsArriveNatively() { return this.#fileDropsArriveNatively() }

  /**
   * Called when this editor's tab is activated / presented.
   * Routes activation to the mounted surface.
   * @override
   * @param {{scroll?: number, fresh?: boolean, last?: unknown}} [info]
   */
  activated(info) {
    if (!this.#surface) return
    this.#surface.activated(info)
  }

  /** Restores focus/selection from a SelectionContext coordinate — the WRITE side
   *  of getSelectionContext. Safe no-op when no surface is mounted.
   *  @param {Partial<import('./document-editor/selection-model.js').SelectionContext>|null} ctx */
  applyPosition(ctx) {
    if (!this.#surface) return
    this.#surface.applyPosition(ctx)
    // ctx is the PRE-reload pulled context, so a null scroll (never reported yet)
    // is correctly a no-op rather than a forced park.
    this.#surface.applyScroll(ctx && ctx.scroll)
  }

  /** Restores (or parks) the scroller position on a FRESH load, right after the
   *  surface presents its content; 0 is where the surface opens a container it
   *  has never shown.
   *  @param {number} value */
  restoreScroll(value) {
    if (this.#surface) this.#surface.applyScroll(value)
  }

  /**
   * Switches the editing mode in place with stay-on-failure semantics:
   *
   *   1. flush the current surface (pending edits reach Go's shadow first)
   *   2. send enter-markdown / enter-wysiwyg and AWAIT the reply (5s)
   *   3. only on the reply, swap the surface — the mode getter flips because the
   *      surface did.
   *
   * On timeout/error the promise rejects and NOTHING was unmounted. A late reply
   * finds no awaiter. A reentrant call coalesces onto the in-flight promise.
   *
   * Exactly ONE 'mode-changed' is emitted per ACTUAL flip however many callers
   * coalesced, and ONE 'mode-change-failed' per failure; their handlers attach
   * here so a caller that ignores the promise never produces an unhandled
   * rejection.
   * @param {string} target
   * @returns {Promise<boolean>} whether the mode changed
   */
  setMode(target) {
    if (!this._modes.includes(target)) return Promise.resolve(false)
    // A container with no block extension has one shape to be in as text, and
    // flips only between views that need no seed.
    if (!this.canEditBlocks && !this.#seedlessFlip(target)) return Promise.resolve(false)
    if (!this.#surface || target === this.mode) return Promise.resolve(false)
    if (this.#modeFlip) return this.#modeFlip
    this.#modeFlip = this.#flipTo(target).finally(() => { this.#modeFlip = null })
    this.#modeFlip.then(
      (changed) => { if (changed) this.#emitEvent({ type: 'mode-changed', mode: this.mode }) },
      (err) => { this.#emitEvent({ type: 'mode-change-failed', mode: this.mode, error: err }) },
    )
    return this.#modeFlip
  }

  /** Sugar over setMode: steps to the mode after the current one in the
   *  repertoire, wrapping round — with two modes, a flip.
   *  @returns {Promise<boolean>} whether the mode changed */
  toggleMode() {
    const modes = this._modes
    return this.setMode(modes[(modes.indexOf(this.mode) + 1) % modes.length])
  }

  /**
   * What this lens puts in the workspace toolbar, in order: the mounted
   * surface's groups, each followed by a separator when the item after it is
   * drawn in the same place, then the lens's own groups. A fresh answer each
   * time it is asked; the lens emits `toolbar-changed` when it would answer
   * otherwise.
   * @returns {ToolbarItem[]}
   */
  toolbarContents() {
    const surface = this.#surface ? this.#surface.toolbarContents() : []
    const own = this._toolbarGroups()
    const all = [...surface, ...own]
    /** @type {ToolbarItem[]} */
    const items = []
    surface.forEach((group, i) => {
      items.push(group)
      const place = group.place ?? ToolbarPlace.START
      if (i + 1 < all.length && (all[i + 1].place ?? ToolbarPlace.START) === place) items.push(new ToolbarSeparator(place))
    })
    items.push(...own)
    return items
  }

  /**
   * The lens's own toolbar groups, after the surface's. The base offers the mode
   * toggle alone; a lens with groups of its own places the toggle among them.
   * @protected
   * @returns {ToolbarItem[]}
   */
  _toolbarGroups() {
    const toggle = this.modeToggle()
    return toggle ? [new ButtonGroup([toggle])] : []
  }

  /**
   * The ONE mode toggle every lens draws: a button that steps to the next mode
   * of the repertoire, as `toggleMode` does, drawn with the face the lens gives
   * the mode in force. Null for a lens of one mode.
   * @returns {ToolbarButton|null}
   */
  modeToggle() {
    const face = this.modeToggleFace
    if (!face) return null
    return new ToolbarButton({
      id: 'tb-toggle-mode-btn',
      iconHtml: face.iconHtml,
      text: face.text,
      title: face.title,
      onClick: () => { this.toggleMode() },
    })
  }

  /**
   * How the mode toggle is drawn now: the face the lens gives the mode in force,
   * else the next mode's name. Null for a lens of one mode.
   * @returns {ModeToggleFace|null}
   */
  get modeToggleFace() {
    const modes = this._modes
    if (modes.length < 2) return null
    const next = modes[(modes.indexOf(this.mode) + 1) % modes.length]
    return this._modeToggleFace(this.mode) || { text: next, title: 'Show ' + next }
  }

  /**
   * How the mode toggle is drawn while `mode` is in force; null draws it with
   * the next mode's name.
   * @protected
   * @param {string} _mode
   * @returns {ModeToggleFace|null}
   */
  _modeToggleFace(_mode) { return null }

  /**
   * @param {string} target
   * @returns {Promise<boolean>}
   */
  async #flipTo(target) {
    const old = /** @type {import('./abstract-surface.js').AbstractSurface} */ (this.#surface)
    // Flush pending edits BEFORE the handshake so Go's shadow is current.
    old.flushPending()

    if (this.#seedlessFlip(target)) {
      if (old.showMode(target)) {
        this.#emitStats()
        this.#emitEvent(SurfaceEvent.TOOLBAR_CHANGED)
      } else this.presentSurface(target, /** @type {HTMLElement} */ (this.host), null)
      return true
    }

    // Both directions speak WHOLE-CONTENT through the same provider.
    const provider = this.provider
    let payload
    if (target !== this._blockMode) {
      // The frontend never serialises a document; that stays Go's job.
      payload = await this.#seedFor(target)
    } else {
      // Hand the whole buffer back; Go re-parses and its blocks become the truth
      // again. That reset reaches this lens as the bootstrap cue of the new
      // surface, so nothing is passed through here.
      const buffer = old.body || ''
      if (!buffer.trim() && this.#containerHoldsContent()) {
        // Handing this over would have the container re-parse itself into
        // nothing, and this lens paint the nothing. The buffer is what is wrong,
        // so the container is not told about it and the flip does not happen.
        console.error('[editor] refusing to hand over an empty buffer: the container holds content', this.uuid)
        throw new ContractViolation('empty buffer over a container that holds content')
      }
      await provider.setContents(buffer)
      payload = null
    }

    // Success only — the swap is unreachable on timeout/error.
    this.presentSurface(target, /** @type {HTMLElement} */ (this.host), payload)
    return true
  }

  /** @param {string} target @returns {boolean} whether the mode in force and
   *  `target` both need no seed */
  #seedlessFlip(target) {
    const seedless = this._seedlessModes
    return seedless.includes(this.mode) && seedless.includes(target)
  }

  /**
   * Whether the container holds anything a whole-document buffer would have to
   * carry. Prose carries its text and an empty paragraph carries none; every
   * structured kind carries its payload in attrs and so always counts.
   *
   * A container that holds nothing is a document a reader may legitimately have
   * emptied, which is why emptiness alone is never the test.
   * @returns {boolean}
   */
  #containerHoldsContent() {
    const provider = this.provider
    for (const id of provider.getOrder()) {
      const node = provider.getBlock(id)
      if (!node) continue
      if (node.kind && node.kind !== PROSE_KIND) return true
      if (String((node.attrs && node.attrs.content) || '').trim() !== '') return true
    }
    return false
  }

  /** Toggles AI-block visibility for THIS editor, mirrored as the
   *  `hide-ai-blocks` class on the editor-owned root.
   *  @returns {boolean} whether AI blocks are now shown */
  toggleAiBlocks() {
    this.#showAiBlocks = !this.#showAiBlocks
    if (this.host) this.host.classList.toggle('hide-ai-blocks', !this.#showAiBlocks)
    return this.#showAiBlocks
  }

  /** @returns {boolean} whether THIS editor is in Presentation Mode */
  get presenting() { return this.#presenting }

  /** Toggles Presentation Mode; see setPresenting.
   *  @returns {Promise<boolean>} whether the editor is now presenting */
  togglePresentation() { return this.setPresenting(!this.#presenting) }

  /** Sets Presentation Mode for THIS editor: only the slide holding the caret
   *  is drawn, mirrored as the `presenting` class on the editor-owned root.
   *  Presenting is a view of blocks, so turning it on from a buffer flips to the
   *  block mode first; a flip that fails leaves presenting off. A document with no
   *  slide markers has nothing to present: turning on does nothing. Idempotent:
   *  exactly one 'presenting-changed' is emitted per actual change.
   *  @param {boolean} presenting
   *  @returns {Promise<boolean>} whether the editor is now presenting */
  async setPresenting(presenting) {
    const want = !!presenting
    if (want === this.#presenting) return this.#presenting
    if (want && !(this.#surface && this.#surface.hasSlideMarkers())) return false
    if (want && this.mode !== this._blockMode) {
      await this.setMode(/** @type {string} */ (this._blockMode))
      if (this.mode !== this._blockMode) return false
    }
    this.#presenting = want
    if (this.host) this.host.classList.toggle('presenting', want)
    if (this.#surface) this.#surface.setPresenting(want)
    this.#emitEvent({ type: 'presenting-changed', presenting: want })
    return want
  }

  /**
   * The ONE create path: a create op on the host's editor, anchored after a
   * BLOCK ID. Callers pass a stable id or nothing, NEVER a document position.
   * `null` means the front; OMITTED, or a stale or unknown id, appends.
   * `attrs.id` names a block the lens already drew; omitted, the editor names it.
   * @param {string} kind
   * @param {Record<string, any>} [attrs]
   * @param {string|null} [afterBlockId] — a stable block id, never a position
   */
  createBlock(kind, attrs, afterBlockId) {
    attrs = attrs || {}
    // diagram default: an empty (source-less) diagram opens straight into edit mode.
    if (kind === 'diagram' && !attrs.source) attrs.mode = 'edit'
    if (!this.canEditBlocks || !kind) return
    const op = Object.assign({ type: OpType.OpCreateBlock, blockId: typeof attrs.id === 'string' ? attrs.id : '', kind: kind, attrs: attrs },
      EditorCall.anchor(afterBlockId))
    EditorCall.settle(/** @type {any} */ (this.#lensHost.editor).ApplyOp(this.provider.getUuid(), op), 'create of a ' + kind)
  }

  /** @returns {boolean} whether a paste into this lens's container is the
   *  host editor's to make (`paste`): a lens that edits blocks, under a host
   *  whose editor pastes */
  get canPaste() { return this.canEditBlocks && typeof this.#lensHost.editor?.Paste === 'function' }

  /**
   * Asks the host's editor what to make of a clipboard, a drop, or a gesture the
   * page could not read at all. `payload.kind` says which it is, and which verb
   * carries it:
   *
   *   smart            the entries, to Paste.
   *   native-drop      a drop that landed: the entries to Drop, which takes the
   *                    dropped files from the native drop bucket first, else the
   *                    files the entries name.
   *   native-clipboard nothing to Paste, which reads the OS clipboard: the page
   *                    was handed an empty DataTransfer.
   *   place            the entries to Place, never a smart paste.
   *   slice            the slice to PasteSlice; it names no block.
   *
   * Resolves the decision:
   *
   *   block   — Go created one; it is in the model before this resolves.
   *   content — Go composed a fragment for the caret; the caller inserts it.
   *   none    — not a Sieve concern; the caller replays the clipboard natively.
   *
   * A failed or declined paste, and a host whose editor does not paste
   * (`canPaste`), resolve `none`, which is the correct instruction rather than a
   * swallowed failure: the caller's local replay is still the right move.
   * @param {import('../contract/container-provider.js').PastePayload} payload
   * @param {string|null|undefined} afterBlockId
   * @returns {Promise<import('../contract/container-provider.js').PasteDecision>}
   */
  paste(payload, afterBlockId) {
    const editor = this.#lensHost.editor
    if (!this.canPaste || !editor) return Promise.resolve({ outcome: PasteOutcome.OutcomeNothing })
    const p = /** @type {Record<string, any>} */ (payload || {})
    const uuid = this.provider.getUuid()
    const anchor = EditorCall.anchor(afterBlockId)
    /** @type {Promise<any>} */
    let pasted
    switch (p.kind || 'smart') {
      case 'slice':
        pasted = editor.PasteSlice(uuid, anchor, p.slice || []).then(() => ({ result: { outcome: PasteOutcome.OutcomeBlock } }))
        break
      case 'place':
        pasted = editor.Place(uuid, anchor, p.entries || [])
        break
      case 'native-clipboard':
        pasted = editor.Paste(uuid, anchor, [])
        break
      case 'native-drop':
        pasted = editor.Drop(uuid, anchor, p.entries || [])
        break
      default:
        pasted = editor.Paste(uuid, anchor, p.entries || [])
    }
    return pasted
      .then((answer) => AbstractEditor.#decisionOf(answer && answer.result))
      .catch((e) => {
        console.warn('[editor] paste did not answer, replaying locally', e)
        return { outcome: PasteOutcome.OutcomeNothing }
      })
  }

  /**
   * Go's PasteResult as the decision `paste` resolves. `html` is Go's name for
   * the composed fragment and `content` is the decision's.
   * @param {Record<string, any>|null|undefined} result
   * @returns {import('../contract/container-provider.js').PasteDecision}
   */
  static #decisionOf(result) {
    const r = result || {}
    if (r.outcome === PasteOutcome.OutcomeBlock) return { outcome: PasteOutcome.OutcomeBlock }
    if (r.outcome === PasteOutcome.OutcomeContent && r.html) return { outcome: PasteOutcome.OutcomeContent, content: r.html }
    return { outcome: PasteOutcome.OutcomeNothing }
  }

  /**
   * Inserts `url` at the caret as a titled hyperlink — the INLINE sibling of
   * createBlock, separate because a link is a mark over text, not a member of the
   * document list. The work is the surface's.
   * @param {string} url
   * @returns {Promise<boolean>} whether a link was inserted (false in a surface
   *   with no inline marks)
   */
  insertLink(url) {
    return this.#surface ? this.#surface.insertLink(url) : Promise.resolve(false)
  }

  /**
   * @returns {boolean} whether a save should be suppressed (a whole-container
   * load is mid-flight; a save now would race the re-render).
   */
  isSaveSuppressed() { return this.#reloadInProgress }

  /**
   * Re-reads the whole container and repaints, preserving the caret.
   * ONLY for genuine LOADS — never for an ordinary change, which arrives as a cue
   * and is placed as a tracked transaction. A whole repaint is
   * `addToHistory:false` by construction and WIPES UNDO HISTORY.
   *
   * The load itself is the HOST's: `load`, the editor's own loader when none is
   * given. What belongs here is the pair either side of it — hold the cues while
   * the model is mid-reset, and paint once at the end. Rejects when the load does.
   * @param {(() => Promise<{body?: string}|null|undefined>)|null} [load]
   * @returns {Promise<void>}
   */
  async reload(load = this.#loadContainer) {
    if (!load) return
    const mode = this.mode
    this.#reloadInProgress = true
    // Pull the focus coordinate before the async load so the caret survives.
    const focus = this.getSelectionContext()
    try {
      const data = (await load()) || {}
      const surface = this.#surface
      if (!surface || !this._modes.includes(mode)) return
      if (this._seedlessModes.includes(mode)) {
        // The container model is the truth the repaint reads — the same reads
        // every cue uses, so a load and a change paint from ONE source.
        surface.paintContainer(this.provider)
        this.#reloadInProgress = false
        this.applyPosition(focus)
      } else {
        surface.replaceBody(data.body || '')
      }
    } finally {
      this.#reloadInProgress = false
    }
  }

  /**
   * Hands over anything the surface's debounced observer is still holding, so the
   * host's copy of the text is current. It is the NARROW half of `flushSave`:
   * nothing is persisted, because a caller that is about to have Go rewrite the
   * text needs the host to hold what the reader typed, not disk to hold it.
   */
  flushEdits() {
    if (this.#surface) this.#surface.flushPending()
  }

  /**
   * Puts the caret back in the surface. Chrome that took the keyboard — a find
   * bar, a dialog — calls it on the way out; where the caret goes is the
   * surface's own answer, so nothing here says.
   */
  focus() {
    if (this.#surface) this.#surface.focusEditor()
  }

  /**
   * Hands the provider any edit the surface's debounce still holds, then saves
   * the container on the host's editor (`Flush`), queued behind those edits. Both
   * are asked before this returns and neither is awaited: the save announces
   * itself as a `container-updated`. A lens that cannot edit its container's
   * blocks, or a host with no editor, saves nothing. The
   * returned promise is already settled.
   * @returns {Promise<unknown>}
   */
  flushSave() {
    const s = this.#surface
    if (s) s.flushPending()
    const editor = this.#lensHost.editor
    if (this.canEditBlocks && typeof editor?.Flush === 'function') EditorCall.settle(editor.Flush(this.#uuid), 'save of ' + this.#uuid)
    return Promise.resolve()
  }

  /**
   * Tears the editor session down: unmounts the surface and stops hearing its
   * container. Subclasses that extend destroy() must call super.destroy().
   */
  destroy() {
    // A lens hands back only what it took: the surface, the subscription, the
    // element.
    this.unmount()
    if (this.#handedTimer) { clearTimeout(this.#handedTimer); this.#handedTimer = null }
    this.setSelectionListener(null)
  }
}
