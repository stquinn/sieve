// @ts-check
// NoteEditor's whole definition: the lens that DEMANDS a block-capable container and
// edits it through the mode-swappable surfaces. Its constructor signature is its
// capability declaration — hand it a container that only speaks whole-content and
// the block verbs are simply absent.

import { ProseMirrorEditor } from './prosemirror-editor.js'
import { EditorMode } from '../../generated/bindings/sieve/sieve/domain/models.js'
import { blockIndexAt, docPosForBlockIndex } from './surfaces/block-position.js'
import { Ident } from '../../ident/ident.js'
import { buildAiContext, applyTargetHighlight } from '../extensions.js'
import { resolveEntriesForKind } from './surfaces/sieve-block-extension.js'
import { QuestionList } from '../../renderers/question-list.js'
import { ButtonGroup, ToolbarButton } from '../../renderers/toolbar-button.js'
import { getSieveIcon } from '../../renderers/block-kinds.js'
// Importing these modules also assigns their window.* handles as a side effect,
// still read by the remaining classic-script consumers.
import { WysiwygSurface } from './surfaces/wysiwyg-surface.js'
import { MarkdownSurface } from './surfaces/markdown-surface.js'
import { SieveIcons } from '../../base/icons.js'
import { LensCapability } from '../../contract/lens-capabilities.js'
import { EditorCall } from '../../contract/lens-host.js'
import { InsertDialogs } from './insert-dialogs.js'
import { Action } from '../../generated/bindings/sieve/sieve/block/models.js'

/**
 * @typedef {object} NoteEditorOptions
 * @property {any} [provider] — the container's provider; a note demands the block extension
 * @property {() => Promise<{body?: string, version?: number, scroll?: number}>} [loadContainer] — the host's loader (see AbstractEditor)
 */

/** How long a conversion waits for Go to echo a block the lens lifted out of a prose block. */
const LIFT_ECHO_TIMEOUT_MS = 5000

/** Both surfaces, the block one first. */
const NOTE_MODES = Object.freeze([EditorMode.ModeWysiwyg, EditorMode.ModeMarkdown])

/** How the mode toggle is drawn in each mode: what pressing it shows. */
const MODE_TOGGLE = Object.freeze({
  [EditorMode.ModeWysiwyg]: Object.freeze({ icon: 'markdown', title: 'View Markdown Source' }),
  [EditorMode.ModeMarkdown]: Object.freeze({ icon: 'eye', title: 'Return to WYSIWYG' }),
})

export class NoteEditor extends ProseMirrorEditor {
  /** @type {InsertDialogs} the dialogs that ask for a URL to insert at the caret */
  #dialogs = new InsertDialogs(this)

  /**
   * @param {string}           uuid
   * @param {NoteEditorOptions} [options]
   */
  constructor(uuid, options = {}) {
    super(uuid, options)
    this.onEvent((ev) => {
      if (ev.type === 'selection-changed' || ev.type === 'transaction') this.#syncTableToolbar()
    })
  }

  /** @override — the table toolbar goes with the editor whose caret opened it. */
  destroy() {
    this.#showTableToolbar(false)
    this.#dialogs.destroy()
    super.destroy()
  }

  /**
   * @override — the mode toggle and spelling, insert, Explain and Ask, and Help.
   * @protected
   * @returns {ButtonGroup[]}
   */
  _toolbarGroups() {
    const provider = /** @type {import('../../contract/container-provider.js').BlockContainerProvider} */ (this.provider)
    // Spelling is checked in every document or none; the button repaints the
    // moment it is pressed rather than waiting for the editor's next event.
    const spellButton = new ToolbarButton({
      id: 'tb-spellcheck-btn', iconHtml: NoteEditor.#icon('spellcheck'), title: 'Spell check',
      active: () => provider.isSpellChecked(),
      onClick: () => { provider.requestSpellCheck(!provider.isSpellChecked()); spellButton.refresh() },
    })
    const modeGroup = new ButtonGroup([/** @type {ToolbarButton} */ (this.modeToggle()), spellButton])

    const insertGroup = new ButtonGroup([
      new ToolbarButton({
        iconHtml: getSieveIcon('code') || '', title: 'Insert code block',
        onClick: () => this.#insertBlock('code'),
      }),
      new ToolbarButton({
        iconHtml: getSieveIcon('diagram') || '', title: 'Insert diagram',
        onClick: () => this.#insertBlock('diagram'),
      }),
      new ToolbarButton({
        id: 'tb-clip-btn', iconHtml: getSieveIcon('web-clip') || '', title: 'Insert web clip',
        onClick: () => this.insertWebClip(),
      }),
      new ToolbarButton({
        id: 'tb-attach-btn', iconHtml: NoteEditor.#icon('paperclip'), title: 'Attach a file',
        onClick: () => { this.attachFile() },
      }),
    ])

    const aiGroup = new ButtonGroup([
      new ToolbarButton({
        id: 'tb-explain-btn', iconHtml: NoteEditor.#icon('explain'), title: 'Explain',
        onClick: () => { this.explain() },
      }),
      new ToolbarButton({
        id: 'tb-ask-btn', iconHtml: NoteEditor.#icon('ask'), title: 'Ask',
        onClick: () => this.ask(),
      }),
    ], { className: 'tb-ai-query' })

    const helpGroup = new ButtonGroup([
      new ToolbarButton({
        id: 'tb-help-btn', iconHtml: NoteEditor.#icon('help'), title: 'Help',
        onClick: () => this.lensHost.help.show(),
      }),
    ], { className: 'tb-help' })

    return [modeGroup, insertGroup, aiGroup, helpGroup]
  }

  /**
   * @override — a web clip and an attached file, each through this lens's own
   * verb at its caret.
   * @returns {ReadonlyArray<import('./prosemirror-editor.js').InsertVerb>}
   */
  get insertVerbs() {
    return Object.freeze([
      Object.freeze({
        label: 'Web Clip', name: 'web-clip', description: 'Capture a page from a URL',
        icon: getSieveIcon('web-clip') || '', requires: LensCapability.BLOCKS,
        run: () => this.insertWebClip(),
      }),
      Object.freeze({
        label: 'Attach File', name: 'image', description: 'A file — the paste pipeline decides its block',
        icon: NoteEditor.#icon('paperclip'), requires: LensCapability.BLOCKS,
        run: () => { this.attachFile() },
      }),
    ])
  }

  /**
   * Asks for a URL, and puts what the person chooses of its page at the caret:
   * a link, a card, or a web clip of the page summarised or fetched whole.
   * Nothing is asked of a lens that cannot make blocks.
   * @param {string} [url] what the dialog's URL starts as
   */
  insertWebClip(url) {
    if (this.canEditBlocks) this.#dialogs.openWebClip(url)
  }

  /**
   * Asks for a URL, and puts a card of its page at the caret. Nothing is asked
   * of a lens that cannot make blocks.
   * @param {string} [url] what the dialog's URL starts as
   */
  insertLinkCard(url) {
    if (this.canEditBlocks) this.#dialogs.openUrlCard(url)
  }

  /**
   * Asks the host for a file and pastes it after the block the caret is in;
   * which block it becomes is the container's paste to decide. The anchor is
   * read before the host is asked, since its picker takes the caret away, and
   * a picker that is cancelled, or whose file Go refuses (the person is told
   * why), leaves the document as it was. Settles once the
   * paste is answered, or at once when the lens cannot make blocks or nothing
   * was picked.
   * @returns {Promise<void>}
   */
  attachFile() {
    if (!this.canEditBlocks) return Promise.resolve()
    const afterBlockId = /** @type {string|null} */ (this.captureImageInsert())
    return this.lensHost.desktop.PickFile()
      .then(
        (file) => file || null,
        (err) => {
          console.warn('[note-editor] no file was picked', err)
          if (typeof window !== 'undefined') window.alert(String((err && err.message) || err))
          return null
        })
      .then((file) => file ? this.paste({ kind: 'smart', entries: [file] }, afterBlockId) : null)
      .then(() => {}, (err) => { console.error('[note-editor] attach failed', err) })
  }

  /**
   * Explains what is at the caret: an Explain answer is put after it. Markdown
   * mode has no caret target, so nothing is explained there.
   * @returns {Promise<void>}
   */
  explain() {
    return this.askAi({ type: 'explain', context: this.getSelectionContext() })
  }

  /** Opens the host's Ask panel over this document: a question written there is
   *  asked of what this lens's selection names (askAi). */
  ask() {
    this.lensHost.ask.open()
  }

  /** @override @protected @param {string} mode
   *  @returns {import('../abstract-editor.js').ModeToggleFace} */
  _modeToggleFace(mode) {
    const face = mode === EditorMode.ModeMarkdown ? MODE_TOGGLE[EditorMode.ModeMarkdown] : MODE_TOGGLE[EditorMode.ModeWysiwyg]
    return Object.freeze({ iconHtml: NoteEditor.#icon(face.icon), title: face.title })
  }

  /** A toolbar insert (code/diagram): the editor derives the caret index. @param {string} kind */
  #insertBlock(kind) {
    if (this.mode === EditorMode.ModeMarkdown) return
    this.createBlock(kind, {})
  }

  /**
   * Shows the static #table-toolbar while the caret is in a table, and tracks
   * --table-toolbar-h for the gutter separator. FOCUS-GATED: the bar is an
   * active-editing affordance, and a restored selection that resolves inside a
   * table fires selection-changed while the editor is unfocused.
   */
  #syncTableToolbar() {
    const ed = /** @type {any} */ (this.editorPane)
    const focused = !!(ed && ed.view && ed.view.hasFocus && ed.view.hasFocus())
    this.#showTableToolbar(focused && !!(ed.isActive && ed.isActive('table')))
  }

  /** @param {boolean} inTable */
  #showTableToolbar(inTable) {
    const tableToolbar = document.getElementById('table-toolbar')
    if (!tableToolbar) return
    tableToolbar.style.display = inTable ? 'flex' : 'none'
    const appRoot = document.getElementById('app-root')
    if (appRoot) appRoot.style.setProperty('--table-toolbar-h', inTable ? '32px' : '0px')
  }

  /** @param {string} key @returns {string} the SieveIcons SVG for a key, or '' */
  static #icon(key) {
    return SieveIcons[key] || ''
  }

  /**
   * NoteEditor's repertoire: BOTH surfaces, mode-mapped. Each surface receives THIS
   * editor as its single constructor arg and calls its public API directly.
   * @protected
   * @param {import('../../generated/bindings/sieve/sieve/domain/models.js').EditorMode} mode
   * @returns {import('../abstract-surface.js').AbstractSurface}
   */
  _createSurface(mode) {
    if (mode === EditorMode.ModeMarkdown) return new MarkdownSurface(this)
    return new WysiwygSurface(this)
  }

  /** @protected @returns {ReadonlyArray<import('../../generated/bindings/sieve/sieve/domain/models.js').EditorMode>} */
  get _modes() { return NOTE_MODES }

  /** @protected @returns {import('../../generated/bindings/sieve/sieve/domain/models.js').EditorMode} */
  get _defaultMode() { return EditorMode.ModeWysiwyg }

  /**
   * Requests a block extraction/transform: stamps the caller context onto the
   * first entry, resolves the entries for the target kind, then names the SOURCE
   * BLOCK and the operation. Where the result lands is Go's — an additive extract
   * follows its source, a transform keeps the source's slot.
   *
   * RANGE SOURCES (`sourceRange`). A prose link is a mark over a text range, not a
   * block, so an in-place TRANSFORM has nothing to replace and would destroy the
   * surrounding sentence. Its playback is #consumeSourceRange instead — an
   * ordinary additive create, so the wire verb stays `extract`.
   *
   * NESTED NODE SOURCES (`sourcePos`). A native node inside a multi-node prose
   * block (a fence in a markdown document Go holds as one block) has no id of its
   * own, so `blockId` names the enclosing block, and transforming that would
   * replace all of it. Its playback is #liftToBlock first: the node becomes a
   * top-level block, and the transform names that block instead, once the
   * container holds it (#whenHeld). A lifted block the container never comes to
   * hold is not transformed at all.
   * @param {{blockId: string, targetKind: string, operation: string, sourceNode?: object, sourcePos?: number|null, entries: object[], context?: object, sourceRange?: {from: number, to: number}}} payload
   * @returns {Promise<void>}
   */
  extract({ blockId, targetKind, operation, sourceNode, sourcePos, entries, context, sourceRange }) {
    entries = entries || []
    if (entries.length > 0 && context && Object.keys(context).length > 0) {
      entries[0].context = context
    }
    let wireOp = operation
    /** @type {Promise<boolean>} */
    let held = Promise.resolve(true)
    if (sourceRange) {
      wireOp = Action.ActionExtract
      this.#consumeSourceRange(sourceRange)
    } else if (operation === Action.ActionTransform && sourcePos != null) {
      const lifted = this.#liftToBlock(sourcePos, sourceNode)
      if (lifted) {
        blockId = lifted
        held = this.#whenHeld(lifted)
      }
    }
    const res = resolveEntriesForKind ? resolveEntriesForKind(targetKind, sourceNode, entries, this.uuid) : entries
    return Promise.all([held, res]).then(([isHeld, resolved]) => {
      if (!isHeld) {
        console.warn('[note-editor] lifted block never reached the container; transform not sent', blockId)
        return
      }
      const editor = this.lensHost.editor
      if (!this.canEditBlocks || typeof editor?.Extract !== 'function') return
      EditorCall.settle(editor.Extract(this.provider.getUuid(), targetKind, resolved || [], /** @type {any} */ (wireOp), blockId), 'transform of ' + blockId)
    })
  }

  /**
   * Resolves true once the container holds block `id`, false after
   * LIFT_ECHO_TIMEOUT_MS without it. A block this lens created reaches the
   * container only with Go's echo of its create, a round trip after the flush,
   * and Go refuses a call naming it before then.
   * @param {string} id
   * @returns {Promise<boolean>}
   */
  #whenHeld(id) {
    const provider = this.provider
    if (provider.getBlock(id)) return Promise.resolve(true)
    return new Promise((resolve) => {
      let settled = false
      /** @type {import('../../contract/container-update-listener.js').ContainerUpdateListener} */
      const listener = { onChanged: () => { if (provider.getBlock(id)) settle(true) } }
      /** @param {boolean} isHeld */
      const settle = (isHeld) => {
        if (settled) return
        settled = true
        clearTimeout(timer)
        provider.unsubscribe(listener)
        resolve(isHeld)
      }
      const timer = setTimeout(() => settle(false), LIFT_ECHO_TIMEOUT_MS)
      provider.subscribe(listener)
    })
  }

  /**
   * Adds a copy of a block held outside this document — an element of an answer
   * whose holder is not a block here (a popup command's block, `holderId`) — as
   * a top-level block: directly after the block the caret is in, else at the
   * end. It is the nested source's Add to Document: the element's own
   * `sieve/<kind>` view stamped with its holder as `parentId`, played back as an
   * additive extract of its own kind, which Go builds with an id of its own and
   * places after the anchor; the editor places it as a tracked transaction.
   * @param {{kind: string, attrs: Record<string, any>}} element
   * @param {string} holderId
   * @returns {Promise<void>}
   */
  addToDocument(element, holderId) {
    const ctx = this.getSelectionContext()
    const ids = (ctx && ctx.blockIds && ctx.blockIds.length) ? ctx.blockIds : (ctx && ctx.blockId ? [ctx.blockId] : [])
    const order = this.provider.getOrder()
    const anchorId = ids.length ? ids[ids.length - 1] : order[order.length - 1]
    if (!anchorId) return Promise.resolve()
    return this.extract({
      blockId: anchorId,
      targetKind: element.kind,
      operation: Action.ActionExtract,
      entries: [{
        mimeType: 'sieve/' + element.kind,
        content: JSON.stringify(element.attrs || {}),
        context: { parentId: holderId },
      }],
    })
  }

  /**
   * Consumes a RANGE SOURCE and returns the block index its replacement is created
   * at: delete the range, then the enclosing paragraph too if that emptied it
   * (never the doc's sole child — schema-invalid). Both are TRACKED prose edits,
   * never addToHistory:false, because converting a link must be ONE undoable step.
   * The anchor derives from the RANGE, not a block id: a freshly typed paragraph
   * may not have been minted one yet.
   * @param {{from: number, to: number}} range
   */
  #consumeSourceRange(range) {
    const ed = this.editorPane
    if (!ed) return
    // Stale range: tr.delete THROWS out of range, and a throw here would take the
    // whole conversion with it.
    if (range.to > ed.state.doc.content.size || range.from < 0) return
    const paraIdx = blockIndexAt(ed.state.doc, range.from)
    if (paraIdx < 0) return
    if (range.to > range.from) ed.view.dispatch(ed.state.tr.delete(range.from, range.to))

    const doc = ed.state.doc
    const para = paraIdx < doc.childCount ? doc.child(paraIdx) : null
    if (para && doc.childCount > 1 && para.type.name === 'paragraph' && para.textContent.trim() === '') {
      const from = docPosForBlockIndex(doc, paraIdx)
      ed.view.dispatch(ed.state.tr.delete(from, from + para.nodeSize))
    }
    this.flushEdits()
  }

  /**
   * Lifts the block node at `pos` out of the top-level block that holds it and
   * returns its new block id, or '' when there is nothing to lift (the node is
   * already top level, is inline, or `pos` is stale).
   *
   * The holder is replaced, in place, by up to three top-level nodes: the part
   * before the node (keeping the holder's id), the node (a new id), and the part
   * after (a new id). An empty part is dropped. It is ONE tracked prose edit,
   * never addToHistory:false, flushed so Go applies it before the transform the
   * host makes after it on the container's calls.
   * @param {number} pos the position just before the node
   * @param {object} [sourceNode] the node the caller saw there
   * @returns {string}
   */
  #liftToBlock(pos, sourceNode) {
    const ed = this.editorPane
    if (!ed) return ''
    const doc = ed.state.doc
    if (pos < 0 || pos >= doc.content.size) return ''
    const $pos = doc.resolve(pos)
    const node = doc.nodeAt(pos)
    if ($pos.depth === 0 || !node || !node.isBlock) return ''
    if (sourceNode && /** @type {any} */ (sourceNode).type !== node.type) return ''

    const index = $pos.index(0)
    const holder = doc.child(index)
    const start = docPosForBlockIndex(doc, index)
    const before = holder.cut(0, pos - start - 1)
    const after = holder.cut(pos + node.nodeSize - start - 1)
    const id = Ident.mint()
    const parts = [
      before,
      node.type.create(Object.assign({}, node.attrs, { id }), node.content, node.marks),
      after.type.create(Object.assign({}, after.attrs, { id: Ident.mint() }), after.content, after.marks),
    ].filter((part, i) => i === 1 || part.content.size > 0)
    try {
      parts.forEach((part) => part.check())
    } catch (_) {
      return ''
    }
    ed.view.dispatch(ed.state.tr.replaceWith(start, start + holder.nodeSize, parts))
    this.flushEdits()
    return id
  }

  /**
   * The SINGLE AI-job seam, for every entry point. PURE over `context` — the
   * SelectionContext the panel LAST RENDERED, i.e. the label the user saw. It
   * NEVER re-reads the live selection on write: that would race the label (panel
   * shows target C1, editor acts on a drifted C2).
   *
   * MINTS THE QUESTION AS A LIST OF BLOCKS, in gesture order: what the message is
   * about (the resolved target, or the parent exchange of a follow-up), the text
   * as prose, then what the `@` picker attached. Every reference it mints
   * declares its role.
   *
   * Applies the == target highlight, anchors the insert AFTER the target's
   * top-level block, flushes the pending sync, creates the ai-block, and
   * collapses the caret to the target end. EXPLAIN in markdown is a no-op; ASK
   * still works.
   * @param {{ type: 'ask'|'explain', question?: string|ReadonlyArray<import('../../renderers/question-list.js').QuestionElement>, context?: import('./selection-model.js').SelectionContext, attachments?: Array<{uri: string, title?: string}> }} job
   *   `question` is either the text of a one-line ask or the element list a
   *   composer authored; both land in the body slot, between the target and the
   *   attachments. `attachments` is the composer's manifest; each entry becomes a
   *   reference element of the question declaring `attach`.
   * @returns {Promise<void>}
   */
  askAi({ type, question, context, attachments }) {
    // EXPLAIN needs an inline target; markdown mode has none → nothing to explain.
    if (type === 'explain' && this.mode === EditorMode.ModeMarkdown) return Promise.resolve()
    const ctx = context || this.getSelectionContext()
    const aiCtx = buildAiContext(ctx)
    const blockType = type === 'explain' ? 'EXPLAIN' : 'ASK'
    const target = ctx && ctx.target
    const ed = this.editorPane
    // Anchor AFTER the target's LAST block from the CONTEXT's ids, not the live
    // selection, so it survives a caret that drifted after the label rendered.
    const ids = (ctx.blockIds && ctx.blockIds.length) ? ctx.blockIds : (ctx.blockId ? [ctx.blockId] : [])
    const anchorId = ids[ids.length - 1]
    if (ed) {
      // Protocol-significant: the == mark tells Go which words the answer is
      // about. Only a ranged wysiwyg selection marks.
      if (target && target.kind === 'selection' && this.mode !== EditorMode.ModeMarkdown && target.range) {
        applyTargetHighlight(ed, target.range)
      }
      ed.commands.focus()
    }
    const done = this.flushSave()
      .then(() => {
        const list = new QuestionList(this.uuid)
          .about((aiCtx && aiCtx.blockRef) || 'doc')
        if (Array.isArray(question)) list.body(question)
        else list.ask(/** @type {string|undefined} */ (question))
        list.attach(attachments)
        this.createBlock('ai-block', { type: blockType, question: list.elements }, anchorId)
      })
      .catch((err) => { console.error('[editor] askAi flush error:', err) })
    // Editor owns its cursor: collapse focus to the target end.
    if (ed && ed.view) {
      try { ed.commands.setTextSelection(ed.state.selection.to) } catch (e) { /* best-effort */ }
    }
    return done
  }

  /**
   * The questions asked in this document, in document order: the question of
   * each of its ai-blocks as its asker wrote it, without the targets `askAi`
   * added from the selection. An ai-block whose question gives no element — an
   * Explain — is left out.
   * @returns {ReadonlyArray<ReadonlyArray<Readonly<import('../../renderers/question-list.js').QuestionElement>>>}
   */
  questionsAsked() {
    return Object.freeze(this.provider.getOrder()
      .map((/** @type {string} */ id) => this.provider.getBlock(id))
      .filter((/** @type {any} */ node) => !!node && node.kind === 'ai-block')
      .map((/** @type {any} */ node) => QuestionList.written(node.attrs && node.attrs.question))
      .filter((/** @type {ReadonlyArray<any>} */ question) => question.length > 0))
  }
}
