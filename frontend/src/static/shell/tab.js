// @ts-check
// tab.js — a Tab is the identity of one open container session: a uuid, the
// container's kind as the server stated it, the mount bound to it, and its
// editor once one is attached. Which lens a kind gets is the workspace's
// LensTable's to say.

import { AbstractEditor } from '../lens/abstract-editor.js'
import { EditorMode } from '../lens/document-editor/editor-mode.js'
import { MountBinding } from './mount-binding.js'

export class SieveTab {
  /** @type {string} */
  #uuid

  /** @type {string} the container's kind; empty when the server stated none */
  #kind

  /** @type {AbstractEditor|null} */
  #editor = null

  /**
   * The tab's editing mode — the CLIENT-SIDE record that survives a tab switch:
   * the editor is destroyed on switch, the Tab identity persists. The server
   * persists mode independently, so this is a hint, not the source of truth.
   * @type {string}
   */
  #mode = EditorMode.WYSIWYG

  /**
   * Whether the tab's editor was last presenting — the client-side record that
   * survives a tab switch, as #mode does. null until this session has recorded
   * one, when the load answer's persisted flag is the only word.
   * @type {boolean|null}
   */
  #presenting = null

  /**
   * The reader's view of the container as the last editor left it — what its
   * `viewState` answered when it was destroyed — handed to the next editor over
   * it. Opaque here. null until an editor has been destroyed.
   * @type {unknown}
   */
  #viewState = null

  /** @type {boolean} whether this tab has completed an activation in this session */
  #hasActivated = false

  /** @type {(() => void)|null} unsubscribe from the attached editor's event stream */
  #unsubEditor = null

  /**
   * The MOUNT this tab's editor is bound to: one container, its follower model,
   * its provider and its presence seam. It is the tab's, not the editor's,
   * because it outlives an editor swap and because closing it is a host act.
   * @type {MountBinding|null}
   */
  #mount = null

  /** @type {(() => void)|null} unsubscribe from the mount's selection adverts */
  #unsubAdvert = null

  /**
   * Republishes the attached editor's `selection-update` context. This registry
   * and #statsListeners belong to the Tab IDENTITY, not the editor, so their
   * subscribers keep working when a new editor attaches after a mode flip.
   * @type {Array<(ctx: import('../lens/document-editor/selection-model.js').SelectionContext) => void>}
   */
  #selectionListeners = []

  /** @type {Array<(ev: import('../lens/abstract-surface.js').SurfaceStats) => void>} */
  #statsListeners = []

  /** @type {Array<(held: boolean) => void>} */
  #heldEditsListeners = []

  /**
   * @param {string} uuid — the container's uuid
   * @param {string} [kind] — the container's kind, as the server stated it
   */
  constructor(uuid, kind) {
    if (!uuid) throw new Error('SieveTab: uuid is required')
    this.#uuid = uuid
    this.#kind = kind || ''
  }

  /** @returns {string} */
  get uuid() { return this.#uuid }

  /** @returns {string} the container's kind; empty when the server stated none */
  get kind() { return this.#kind }

  /** @returns {string} */
  get mode() { return this.#mode }

  /**
   * Records the tab's editing mode. Needed on the load path because
   * `mode-changed` does not fire on the initial surface present.
   * @param {string} mode
   */
  recordMode(mode) { this.#mode = mode }

  /** @returns {boolean|null} null before this session recorded one */
  get presenting() { return this.#presenting }

  /**
   * Records whether the tab's editor is presenting; the load path's sibling of
   * recordMode.
   * @param {boolean} presenting
   */
  recordPresenting(presenting) { this.#presenting = !!presenting }

  /** @returns {boolean} whether this tab has completed activation in this session */
  get hasActivated() { return this.#hasActivated }

  /** Marks that this tab has completed activation. */
  markActivated() { this.#hasActivated = true }

  /** @returns {unknown} the view state recorded last; null before one is */
  get viewState() { return this.#viewState }

  /**
   * Records the reader's view of the container, for the next editor over it.
   * @param {unknown} viewState
   */
  recordViewState(viewState) { this.#viewState = viewState ?? null }

  /** @returns {AbstractEditor|null} null before one mounts */
  get editor() { return this.#editor }

  /** @returns {MountBinding|null} null before one is attached */
  get mount() { return this.#mount }

  /**
   * Records the mount and takes up its presence stream.
   * @param {MountBinding} mount
   */
  attachMount(mount) {
    if (!(mount instanceof MountBinding)) throw new Error('SieveTab.attachMount: expected a MountBinding')
    if (this.#unsubAdvert) { this.#unsubAdvert(); this.#unsubAdvert = null }
    this.#mount = mount
    this.#unsubAdvert = mount.onSelectionAdvert((ctx) => {
      this.#notifySelectionListeners(ctx)
    })
  }

  /**
   * Closes and forgets this tab's mount: the container's channel closes and its
   * follower model is discarded. Idempotent.
   */
  detachMount() {
    if (this.#unsubAdvert) { this.#unsubAdvert(); this.#unsubAdvert = null }
    if (this.#mount) { this.#mount.close(); this.#mount = null }
  }

  /**
   * The last advert the mounted lens made, or null when none was.
   * @returns {any|null}
   */
  getSelectionContext() {
    return this.#mount ? this.#mount.getSelectionContext() : null
  }

  /**
   * Takes up the editor's event stream so the Tab self-records mode on each flip.
   * @param {AbstractEditor} ed
   */
  attachEditor(ed) {
    if (!(ed instanceof AbstractEditor)) throw new Error('SieveTab.attachEditor: expected SieveEditor')
    this.#editor = ed
    // Presence flows the other way: the lens advertises to the MOUNT, which
    // republishes to this tab's registry.
    if (this.#mount) ed.setSelectionListener(this.#mount)
    this.#unsubEditor = ed.onEvent((e) => {
      if (e.type === 'mode-changed') this.#mode = e.mode
      else if (e.type === 'presenting-changed') this.#presenting = e.presenting
      else if (e.type === 'stats') this.#notifyStatsListeners(e)
      else if (/** @type {any} */ (e).type === 'held-edits') this.#notifyHeldEdits()
    })
  }

  /**
   * Whether the attached editor holds an edit it has not handed to the
   * container; false with no editor attached.
   * @returns {boolean}
   */
  get holdsEdits() { return !!this.#editor && this.#editor.holdsEdits }

  /**
   * Registers a listener called with holdsEdits each time it may have changed.
   * @param {(held: boolean) => void} fn
   * @returns {() => void} unsubscribe
   */
  onHeldEdits(fn) {
    this.#heldEditsListeners.push(fn)
    return () => { this.#heldEditsListeners = this.#heldEditsListeners.filter((l) => l !== fn) }
  }

  #notifyHeldEdits() {
    const held = this.holdsEdits
    for (const fn of this.#heldEditsListeners) {
      try { fn(held) } catch (e) { console.error('[tab] held-edits listener threw', e) }
    }
  }

  /**
   * Registers a listener for this tab's selection-update stream — the mounted
   * lens's presence advert, republished here.
   * @param {(ctx: import('../lens/document-editor/selection-model.js').SelectionContext) => void} fn
   * @returns {() => void} unsubscribe
   */
  onSelectionUpdate(fn) {
    this.#selectionListeners.push(fn)
    return () => { this.#selectionListeners = this.#selectionListeners.filter((l) => l !== fn) }
  }

  /** @param {import('../lens/document-editor/selection-model.js').SelectionContext} ctx */
  #notifySelectionListeners(ctx) {
    for (const fn of this.#selectionListeners) {
      try { fn(ctx) } catch (e) { console.error('[SieveTab] selectionUpdate listener threw', e) }
    }
  }

  /**
   * Registers a listener for this tab's `stats` stream — the attached editor's
   * doc-stats event, forwarded here.
   * @param {(ev: import('../lens/abstract-surface.js').SurfaceStats) => void} fn
   * @returns {() => void} unsubscribe
   */
  onStats(fn) {
    this.#statsListeners.push(fn)
    return () => { this.#statsListeners = this.#statsListeners.filter((l) => l !== fn) }
  }

  /** @param {import('../lens/abstract-surface.js').SurfaceStats} ev */
  #notifyStatsListeners(ev) {
    for (const fn of this.#statsListeners) {
      try { fn(ev) } catch (e) { console.error('[SieveTab] stats listener threw', e) }
    }
  }

  /**
   * Detaches the editor reference and unsubscribes from its event stream; the
   * caller still owns editor.destroy(). The recorded #mode is KEPT.
   */
  detachEditor() {
    if (this.#unsubEditor) { this.#unsubEditor(); this.#unsubEditor = null }
    const held = this.holdsEdits
    this.#editor = null
    if (held) this.#notifyHeldEdits()
  }
}

window.SieveTab = SieveTab
