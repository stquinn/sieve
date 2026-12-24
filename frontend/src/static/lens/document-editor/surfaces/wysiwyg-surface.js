// @ts-check
// The TipTap WYSIWYG input surface: the TipTap island, the block-to-node render
// pipeline, and the placement of whatever the container tells it changed.
//
// INBOUND IS ONE CUE. The surface does not receive server ops; it is told the
// container changed and re-reads the blocks it names from the follower model.
//
// UNDO HISTORY IS SACRED (CLAUDE.md). An arrival or replacement lands as a
// TRACKED transaction; a change nobody in this editor made — attrs, a departure,
// a reorder — is addToHistory:false. Prose the editor already holds is skipped.
// A whole repaint is only ever used for a LOAD, never for a change.

import { AbstractSurface, SurfaceEvent } from '../../abstract-surface.js'
import { ToolbarButton, ButtonGroup } from '../../../renderers/toolbar-button.js'
import { T } from './tiptap-vendor.js'
import { BlockId } from './prose-block.js'
import { ProseGroup, proseBlockNodes } from './prose-group.js'
import { BlockChrome, getBlockSelectionRange } from '../block-chrome.js'
import { AiTargetDecoration } from './ai-target-decoration.js'
import { MentionDecorations } from './mention-decoration.js'
import { CommandVerbDecorations } from './command-verb-decoration.js'
import { SpellDecorations } from './spell-decoration.js'
import { NativeProseMarks } from './native-prose-marks.js'
import { MarkDelivery } from '../../mark-delivery.js'
import { DrawnBlocks } from '../../../renderers/drawn-blocks.js'
import { Feature, EditorMode } from '../../../generated/bindings/sieve/sieve/domain/models.js'
import { OpType, PasteOutcome } from '../../../generated/bindings/sieve/sieve/block/models.js'
import { FlatText } from './flat-text.js'
import { VerticalScroll } from '../../../renderers/vertical-scroll.js'
import { SelectionHighlight, HighlightMark, AiShortcuts, HeadingShortcuts, SoftBreakKeys } from '../../extensions.js'
import { policyEnterKeydown, policySelectAllKeydown, buildInteractionPolicyExtension } from '../interaction-policy.js'
import { TriggerPopover } from '../../../shell/trigger-popover.js'
import {
  ActionMacro, BlockInsertProvider, EmojiProvider, MentionProvider, SlashCommandProvider,
} from '../../../shell/trigger-providers.js'
import { ProseMirrorHost, BlockMakingProseMirrorHost, CaretPlacement } from '../../../shell/trigger-host.js'
import { getSieveNodes, getSieveBlockLabel, serializeNode, sieveBlockAttrs, NativeCodeBlock } from './sieve-block-extension.js'
import { BlockSelection } from '../block-selection.js'
import { ClipboardSlice } from '../clipboard-slice.js'
import { isNativeProseNodeName } from '../../../renderers/block-kinds.js'
import { SieveBlock } from '../../../contract/sieve-block.js'
import { LensCapability } from '../../../contract/lens-capabilities.js'
import { buildBlocksHTML, proseContent } from './block-render.js'
import { seedBaseline, computeBlockSync, computeOrderOp } from '../block-sync.js'
import { docPosForBlockIndex, blockIndexAfter, blockOffsetOf, posForBlockOffset } from './block-position.js'
import { reloadReplacement } from './render-empty.js'
import { caretInRawTextBlock, caretInTableCell, caretInReadOnlyRegion } from '../paste-context.js'
import { CaretTriggerPort } from './caret-trigger-port.js'
import { CellSelectionGuard } from './cell-selection-guard.js'
import { TableMarkdown } from './table-markdown.js'
import { SlideMarker } from './slide-marker.js'
import { SlideFocus } from './slide-focus.js'
import { ReadOnlyTaskItem } from './read-only-task-item.js'
import { BlockImage } from './block-image.js'
import { ProseText } from './prose-text.js'
import { ProseLink } from './prose-link.js'
import { BlockDropTarget } from './block-drop-target.js'
import { ASSET_DRAG_TYPE } from '../../../contract/container-provider.js'
import { EditorCall } from '../../../contract/lens-host.js'
import { BlockIdentity } from '../../../renderers/block-identity.js'
import { BlockRenderer } from '../../../renderers/block-renderer.js'
import { ModKey } from '../../../renderers/mod-key.js'
import { SieveIcons } from '../../../base/icons.js'

const FORMATTING_GROUPS = Object.freeze([
  Object.freeze([
    Object.freeze({ icon: 'bold', title: 'Bold', cmd: (c) => c.toggleBold(), active: ['bold'] }),
    Object.freeze({ icon: 'italic', title: 'Italic', cmd: (c) => c.toggleItalic(), active: ['italic'] }),
    Object.freeze({ icon: 'strike', title: 'Strikethrough', cmd: (c) => c.toggleStrike(), active: ['strike'] }),
    Object.freeze({ icon: 'code', title: 'Inline code', cmd: (c) => c.toggleCode(), active: ['code'] }),
  ]),
  Object.freeze([
    Object.freeze({ icon: 'h1', title: 'Heading 1', cmd: (c) => c.toggleHeading({ level: 1 }), active: ['heading', { level: 1 }] }),
    Object.freeze({ icon: 'h2', title: 'Heading 2', cmd: (c) => c.toggleHeading({ level: 2 }), active: ['heading', { level: 2 }] }),
    Object.freeze({ icon: 'h3', title: 'Heading 3', cmd: (c) => c.toggleHeading({ level: 3 }), active: ['heading', { level: 3 }] }),
  ]),
  Object.freeze([
    Object.freeze({ icon: 'bulletList', title: 'Bullet list', cmd: (c) => c.toggleBulletList(), active: ['bulletList'] }),
    Object.freeze({ icon: 'orderedList', title: 'Ordered list', cmd: (c) => c.toggleOrderedList(), active: ['orderedList'] }),
    Object.freeze({ icon: 'taskList', title: 'Task list', cmd: (c) => c.toggleTaskList(), active: ['taskList'] }),
  ]),
  Object.freeze([
    Object.freeze({ icon: 'blockquote', title: 'Blockquote', cmd: (c) => c.toggleBlockquote(), active: ['blockquote'] }),
    Object.freeze({ icon: 'table', title: 'Insert 3×3 table', cmd: (c) => c.insertTable({ rows: 3, cols: 3, withHeaderRow: true }), active: null }),
    Object.freeze({ icon: 'horizontalRule', title: 'Horizontal rule', cmd: (c) => c.setHorizontalRule(), active: null }),
  ]),
])

// The StarterKit `link` configuration. A link is ORDINARY MARKDOWN, not a Sieve
// block, so the `link` MARK must exist in the schema: without it PM drops <a> on
// parse and the href is destroyed on the first load. Every flag is load-bearing:
//   openOnClick:false — in a Wails webview an anchor that navigates replaces the
//     running application. Opening is Mod+Click, owned app-globally by
//     shell/workspace.js's document capture listener.
//   linkOnPaste:false / autolink:false — GO owns paste, and TipTap must not race
//     it by minting its own marks from pasted or typed text. The Link mark's
//     paste RULES are not governed by either flag, so the surface installs the
//     mark with `addPasteRules` emptied (`Link.extend`), and StarterKit's own
//     copy is switched off.
//   HTMLAttributes — seeds the MARK's attribute defaults, so nulling target/rel
//     drops the default target="_blank": a new-window request is
//     meaningless-to-hazardous in a webview. There is deliberately no `title`
//     hint, because `title` is a genuine Link mark ATTRIBUTE and a value set
//     here is overwritten by the mark's own null on every render.
//   protocols — the Link mark validates hrefs against an allow-list on parse and
//     drops the mark on a miss, so a sieve:// address (a reference element in a
//     projected answer, or one authored in prose) must be registered or it
//     degrades to bare text.
// Exported so the round-trip test pins the SHIPPING config, not a copy.
export const LINK_OPTIONS = Object.freeze({
  openOnClick: false,
  linkOnPaste: false,
  autolink: false,
  protocols: Object.freeze(['sieve']),
  HTMLAttributes: Object.freeze({ class: 'prose-link', target: null, rel: null }),
})

const NATIVE_UNIT_LABEL = Object.freeze({
  blockquote: 'Quote', codeBlock: 'Code Block',
  bulletList: 'List', orderedList: 'List', taskList: 'Task List',
  table: 'Table', image: 'Image', horizontalRule: 'Divider', slideMarker: 'Slide Marker',
})

/** @typedef {import('../prosemirror-editor.js').ProseMirrorEditor} WysiwygHost */

export class WysiwygSurface extends AbstractSurface {
  /** @type {string} */
  #uuid

  /** @type {WysiwygHost} the parent editor, whose public API this calls
   *  directly. Block-domain intents leave through its `provider`. */
  #host

  /** @type {any} the TipTap vendor bundle */
  #T

  /** @type {HTMLElement|null} */
  #rootEl = null

  /** @type {any} the live TipTap Editor instance */
  #editorPane = null

  /** @type {MentionDecorations|null} this mount's `@Title` marks — one instance
   *  per surface, so two live editors never address each other's state */
  #mentions = null

  /** @type {CommandVerbDecorations|null} this mount's `/verb` mark, one instance
   *  per surface for the same reason */
  #commandVerb = null

  /** @type {SpellDecorations|null} this mount's spelling squiggles, one instance
   *  per surface for the same reason */
  #spell = null

  /** @type {DrawnBlocks} what drew each block and element of this mount, by id:
   *  the renderer of each node view, and a NativeProseMarks for each prose block
   *  ProseMirror draws natively */
  #drawn = new DrawnBlocks()

  /** @type {MarkDelivery} the host's find result, handed to what drew each block */
  #find = new MarkDelivery(this.#drawn, Feature.FeatureFind)

  /** @type {Map<string, NativeProseMarks>} the NativeProseMarks this surface added
   *  to #drawn, by block or element id */
  #nativeProse = new Map()

  /** @type {MutationObserver|null} what tells this surface ProseMirror drew
   *  something again, observing only while #drawnDoc is held */
  #redrawn = null

  /** @type {any} the document #nativeProse was last brought up to, null while
   *  find holds no marks */
  #drawnDoc = null

  /** @type {Record<string, string>|null} per-mount block-sync cache
   *  ({ [blockId]: serializedContent }) the thin observer diffs against */
  #blockContentCache = null

  /** @type {string[]|null} per-mount block-ORDER baseline. Separate from
   *  #blockContentCache because a block's signature is deliberately
   *  positionless — order is its own fact. */
  #blockOrderCache = null

  /** @type {ReturnType<typeof setTimeout>|null} 500ms observer debounce */
  #syncTimer = null

  /** @type {boolean} whether this surface has painted yet. The FIRST cue after a
   *  mount names the whole container and has no undo history to protect, so it
   *  paints everything; every later cue is a delta. */
  #painted = false

  /** @type {boolean} suppresses the observer while the FRAMEWORK writes the
   *  server's own truth into the doc. Without it a load reports as a user edit:
   *  the document goes dirty on open and syncs back what it was given. */
  #suppressUpdate = false

  /** @type {boolean} true while applyContainerChange writes the container's own
   *  change into the doc. What the observer sees then is the host's, reported
   *  as a projection: nothing here was authored, so nothing here is held. */
  #applyingContainerChange = false

  /** @type {(() => void)|null} the document-level `selectionchange` handler.
   *  Read-only-region highlights do NOT fire PM's onSelectionUpdate, so the model
   *  would never hear them. Stored so unmount removes it. */
  #onDocSelectionChange = null

  /** @type {HTMLElement|null} the scrollable ancestor #editor-scroll, NOT this
   *  surface's own root — #tiptap-mount is a flex child with no overflow. */
  #scroller = null

  /** @type {(() => void)|null} the scroller's debounced 'scroll' handler — stored so unmount removes it */
  #onScroll = null

  /** @type {ReturnType<typeof setTimeout>|null} scroll-report debounce */
  #scrollTimer = null

  /** @type {TriggerPopover|null} the `@` picker hosted in this document. Null
   *  when the editor was built without a MentionService: the picker is an
   *  affordance, never a requirement to edit. */
  #triggerPicker = null

  /** @type {CellSelectionGuard} keeps a table cell selection alive across the
   *  right-click that opens a menu over it. */
  #cellSelectionGuard = new CellSelectionGuard()

  /** @type {boolean} whether the editor has held focus since this surface
   *  mounted; until it has, there is no caret for a placement to follow */
  #hasCaret = false

  /** @type {Map<string, {id: string}>} the empty-paragraph anchor of each pasted
   *  block Go confirmed and this doc does not hold yet, by block id: the block's
   *  placement consumes it in the same transaction */
  #pendingAnchors = new Map()

  /** @type {boolean} true while a declined paste is replayed through
   *  ProseMirror's own paste, which re-enters `handlePaste` */
  #replaying = false

  /**
   * @param {WysiwygHost} host — the parent editor (supplies uuid + the public API)
   */
  constructor(host) {
    super()
    if (!host) throw new Error('WysiwygSurface: host is required')
    if (!host.uuid) throw new Error('WysiwygSurface: uuid is required')
    this.#uuid = host.uuid
    this.#host = host
    this.#T = T
  }

  /** @returns {import('../../../generated/bindings/sieve/sieve/domain/models.js').EditorMode} */
  get mode() { return EditorMode.ModeWysiwyg }

  /** @returns {unknown|null} the live TipTap instance */
  get editorPane() { return this.#editorPane }

  /**
   * @override
   * @returns {{ chars: number, lines: number, blockCount: number }}
   */
  stats() {
    const ed = this.#editorPane
    const text = (ed && ed.state && ed.state.doc && ed.state.doc.textContent) || ''
    const lines = text === '' ? 0 : text.split('\n').length
    const blockCount = (ed && ed.state && ed.state.doc) ? ed.state.doc.childCount : lines
    return { chars: text.length, lines, blockCount }
  }

  /**
   * @override — where the reader stands in the host's find result: its count
   * and its order, whichever of this surface's blocks draws each match.
   * @returns {{current:number,total:number}}
   */
  findPosition() { return this.#find.position() }

  /** @override — moves through the result's order, wraps at either end, and
   *  shows what it landed on, bringing it into view.
   *  @param {number} delta +1 for the next match, -1 for the previous
   *  @returns {{current:number,total:number}} */
  findStep(delta) { return this.#find.step(delta) }

  /** @override */
  showFindMark() { this.#find.showCurrent() }

  /** @override */
  findMarkShown() { return this.#find.currentRevealed }

  /** @override — the match the reader is standing on, carrying the block it was
   *  pushed for, as the anchor a replace is spent through; null when there is
   *  none.
   *  @returns {Record<string, any>|null} */
  currentFindMark() {
    const cur = this.#find.current()
    return cur ? Object.assign({ blockId: cur.blockId }, cur.mark) : null
  }

  /** @override — find's result is drawn by what drew each block it names. While
   *  it names none, nothing stands in for native prose and nothing is redrawn.
   *  @param {string} feature
   *  @param {Readonly<import('../../../contract/container-update-listener.js').MarkResult>} result */
  setMarkResult(feature, result) {
    if (feature !== Feature.FeatureFind) return
    const ed = /** @type {any} */ (this.#editorPane)
    const names = !!(result && result.blocks && result.blocks.length)
    if (names && !this.#drawnDoc && ed && ed.view) this.#startDrawing(ed.view)
    this.#find.setResult(result)
    if (!this.#find.holdsMarks) this.#stopDrawing()
  }

  /**
   * Stands a NativeProseMarks in #drawn for each native prose block and each
   * prose element of a block's projected body, and starts hearing of what
   * ProseMirror draws again.
   * @param {any} view a ProseMirror view
   */
  #startDrawing(view) {
    /** @type {Set<string>} */ const present = new Set()
    view.state.doc.forEach((/** @type {any} */ node, /** @type {number} */ pos) => this.#drawBlock(view, node, pos, present))
    this.#drawnDoc = view.state.doc
    if (this.#redrawn) this.#redrawn.observe(view.dom, { childList: true, characterData: true, subtree: true })
  }

  /** Stops hearing of what ProseMirror draws again, and takes every
   *  NativeProseMarks out of #drawn. */
  #stopDrawing() {
    if (this.#redrawn) this.#redrawn.disconnect()
    for (const id of Array.from(this.#nativeProse.keys())) this.#forgetNative(id)
    this.#drawnDoc = null
  }

  /**
   * Draws over what ProseMirror drew again: the top-level blocks these changes
   * to its DOM fall in, and the blocks the document changed in since #drawnDoc.
   * A NativeProseMarks is added for native prose that appeared there and removed
   * for native prose that left. Silent unless marks are held.
   * @param {ReadonlyArray<MutationRecord>} records
   */
  #drawnAgain(records) {
    const ed = /** @type {any} */ (this.#editorPane)
    const was = this.#drawnDoc
    if (!ed || !ed.view || !was) return
    const view = ed.view
    const doc = view.state.doc
    const again = WysiwygSurface.#redrawnBlocks(view, records)
    /** @type {Set<string>} */ const gone = new Set()
    if (was !== doc) {
      const start = was.content.findDiffStart(doc.content)
      const end = start == null ? null : was.content.findDiffEnd(doc.content)
      if (start != null && end) {
        const overlap = start - Math.min(end.a, end.b)
        const endWas = overlap > 0 ? end.a + overlap : end.a
        const endNow = overlap > 0 ? end.b + overlap : end.b
        WysiwygSurface.#eachBlockBetween(was, start, endWas, (node) => {
          for (const id of WysiwygSurface.#nativeProseIds(node)) gone.add(id)
        })
        WysiwygSurface.#eachBlockBetween(doc, start, endNow, (_node, pos, index) => again.set(index, pos))
      }
      this.#drawnDoc = doc
    }
    /** @type {Set<string>} */ const present = new Set()
    for (const [index, pos] of again) this.#drawBlock(view, doc.child(index), pos, present)
    for (const id of gone) if (!present.has(id)) this.#forgetNative(id)
  }

  /**
   * Draws top-level block `node` at `pos` again with whatever drew it and its
   * elements, so a mark follows its text into the DOM ProseMirror drew it as:
   * a native prose block or prose element over the nodes drawing it, any other
   * by telling #drawn it drew again.
   * @param {any} view @param {any} node @param {number} pos @param {Set<string>} present
   *   the native prose ids drawn, added to
   */
  #drawBlock(view, node, pos, present) {
    if (isNativeProseNodeName(node.type.name)) {
      if (node.attrs.id) this.#drawNative(node.attrs.id, [WysiwygSurface.#domAt(view, pos)], present)
      return
    }
    this.#drawn.redrawn(node.attrs.id)
    /** @type {Map<string, Array<Element|null>>} */ const prose = new Map()
    node.forEach((/** @type {any} */ child, /** @type {number} */ offset) => {
      const id = child.attrs.id || child.attrs.elementId || ''
      if (!id) return
      if (!isNativeProseNodeName(child.type.name)) { this.#drawn.redrawn(id); return }
      const dom = WysiwygSurface.#domAt(view, pos + 1 + offset)
      const held = prose.get(id)
      if (held) held.push(dom)
      else prose.set(id, [dom])
    })
    for (const [id, elements] of prose) this.#drawNative(id, elements, present)
  }

  /**
   * Draws native prose `id`'s marks over `elements`, what ProseMirror drew it
   * as, adding a NativeProseMarks for it when it has none.
   * @param {string} id @param {Array<Element|null>} elements @param {Set<string>} present
   */
  #drawNative(id, elements, present) {
    present.add(id)
    const drawnAs = /** @type {Element[]} */ (elements.filter(Boolean))
    const held = this.#nativeProse.get(id)
    if (held) { held.redraw(drawnAs); return }
    const marks = new NativeProseMarks(drawnAs)
    this.#nativeProse.set(id, marks)
    this.#drawn.add(id, marks)
  }

  /** Takes native prose `id`'s NativeProseMarks out of #drawn, and what it
   *  painted with it. @param {string} id */
  #forgetNative(id) {
    const marks = this.#nativeProse.get(id)
    if (!marks) return
    this.#drawn.remove(id, marks)
    marks.clear()
    this.#nativeProse.delete(id)
  }

  /** The DOM node drawing the node at `pos`, or null when the view draws none
   *  there. @param {any} view @param {number} pos @returns {Element|null} */
  static #domAt(view, pos) {
    try {
      return view.nodeDOM(pos) || null
    } catch (_) {
      return null
    }
  }

  /** The ids of the native prose `node` holds: its own when it is native prose,
   *  else its native prose elements'. @param {any} node @returns {string[]} */
  static #nativeProseIds(node) {
    if (isNativeProseNodeName(node.type.name)) return node.attrs.id ? [node.attrs.id] : []
    /** @type {string[]} */ const ids = []
    node.forEach((/** @type {any} */ child) => {
      const id = child.attrs.id || child.attrs.elementId
      if (id && isNativeProseNodeName(child.type.name)) ids.push(id)
    })
    return ids
  }

  /**
   * Calls `visit` with each top-level block of `doc` that the range `from`…`to`
   * touches, its position and its index.
   * @param {any} doc @param {number} from @param {number} to
   * @param {(node: any, pos: number, index: number) => void} visit
   */
  static #eachBlockBetween(doc, from, to, visit) {
    if (from > to) to = from
    const $from = doc.resolve(Math.min(from, doc.content.size))
    let index = $from.index(0)
    let pos = $from.depth > 0 ? $from.before(1) : $from.pos
    while (index < doc.childCount && pos < to) {
      const node = doc.child(index)
      visit(node, pos, index)
      pos += node.nodeSize
      index++
    }
  }

  /** What block chrome draws: no text of a block is inside it. */
  static #CHROME = '.block-chrome-host'

  /** Whether `record` changed nothing but block chrome: inside it, or adding
   *  and removing only it. @param {MutationRecord} record @returns {boolean} */
  static #onlyChrome(record) {
    const target = record.target.nodeType === 1 ? /** @type {Element} */ (record.target) : record.target.parentElement
    if (target && target.closest(WysiwygSurface.#CHROME)) return true
    if (record.type !== 'childList') return false
    const changed = [...Array.from(record.addedNodes), ...Array.from(record.removedNodes)]
    return changed.length > 0 && changed.every((n) => n.nodeType === 1 && /** @type {Element} */ (n).matches(WysiwygSurface.#CHROME))
  }

  /**
   * The top-level blocks whose DOM these mutations changed, by index, with
   * each one's position: each changed node's outermost element below the
   * editor's root, read back to the document's top-level block it draws.
   * @param {any} view @param {ReadonlyArray<MutationRecord>} records
   * @returns {Map<number, number>}
   */
  static #redrawnBlocks(view, records) {
    /** @type {Set<Node>} */ const tops = new Set()
    for (const record of records) {
      if (WysiwygSurface.#onlyChrome(record)) continue
      if (record.target === view.dom) { record.addedNodes.forEach((n) => tops.add(n)); continue }
      let top = /** @type {Node|null} */ (record.target)
      while (top && top.parentNode !== view.dom) top = top.parentNode
      if (top) tops.add(top)
    }
    const doc = view.state.doc
    /** @type {Map<number, number>} */ const blocks = new Map()
    for (const top of tops) {
      if (!top.isConnected) continue
      try {
        const $at = doc.resolve(view.posAtDOM(top, 0))
        const index = $at.index(0)
        if (index < doc.childCount) blocks.set(index, $at.depth > 0 ? $at.before(1) : $at.pos)
      } catch (_) { /* a node the view no longer maps */ }
    }
    return blocks
  }

  /**
   * @returns {ButtonGroup[]}
   */
  toolbarContents() {
    const self = this
    const icons = SieveIcons
    return FORMATTING_GROUPS.map((specs) => new ButtonGroup(specs.map((spec) => new ToolbarButton({
      iconHtml: icons[spec.icon] || '',
      title: spec.title,
      onClick: () => { const ed = self.#editorPane; if (ed) spec.cmd(ed.chain().focus()).run() },
      active: spec.active ? () => { const ed = self.#editorPane; return !!(ed && ed.isActive.apply(ed, spec.active)) } : undefined,
    }))))
  }

  /**
   * @param {HTMLElement} rootEl
   * @param {unknown}     content — { body, blocks } from the load / enter-wysiwyg reply
   */
  mount(rootEl, content) {
    var self = this
    var T = this.#T
    var uuid = this.#uuid
    var el = rootEl
    var initialized = false
    this.#rootEl = rootEl
    this.#painted = false
    var mentions = new MentionDecorations(T)
    this.#mentions = mentions
    var commandVerb = new CommandVerbDecorations(T)
    this.#commandVerb = commandVerb
    var spell = new SpellDecorations(T)
    this.#spell = spell

    // The doc top level holds NATIVE block nodes and structured sieve blocks as
    // siblings: a prose block IS one native top-level node, not a custom
    // container, and PM owns node creation/splitting/merging natively. Identity
    // rides on each native node's `id` attr.
    var SieveDocument = T.Node.create({ name: 'doc', topNode: true, content: '(block | sieveBlock)+' })

    var editorPane = new T.Editor({
      element: el,
      // The interaction policy serializes the clipboard's text/plain.
      enableCoreExtensions: { clipboardTextSerializer: false },
      extensions: [
        SieveDocument,
        BlockId,
        // trailingNode:true — caret contract clause 1 (no dead-ends). A
        // Gapcursor-only bet fails for non-atom read-only containers.
        T.StarterKit.configure({ document: false, text: false, link: false, codeBlock: false, trailingNode: true, history: { depth: 10000, newGroupDelay: 500 } }),
        T.Link.extend({ addPasteRules: function () { return [] } }).configure(LINK_OPTIONS),
        T.Placeholder.configure({ placeholder: function (p) { return p.editor.isEmpty ? self.#host.placeholder : '' } }),
        BlockChrome,
        AiTargetDecoration,
        mentions.extension,
        commandVerb.extension,
        spell.extension,
        TableMarkdown.node({ resizable: false }),
        T.TableRow,
        T.TableHeader,
        T.TableCell,
        SlideMarker.node(),
        SlideFocus.extension(),
        // Priority 50, so it runs AFTER native keymaps like list indent and
        // table cell-nav. Per-renderer key handlers are forbidden.
        buildInteractionPolicyExtension(T, {
          uuid: uuid,
          effectiveRange: function (v) { return getBlockSelectionRange(v) },
          pastePlainText: function (text) { self.pastePlainText(text) },
        }),

        BlockImage.node(),
        ProseText.node(),
        BlockDropTarget.extension(),
        HighlightMark,
        SelectionHighlight,
        // After StarterKit: the heading node type must exist for the autoformat
        // to have something to convert to.
        HeadingShortcuts,
        SoftBreakKeys,
        T.Extension.create({
          name: 'sieveFocusPlugin',
          addProseMirrorPlugins: function () {
            return [
              new T.Plugin({
                props: {
                  decorations: function (state) {
                    var sel = state.selection
                    if (!sel) return T.DecorationSet.empty
                    var decos = []
                    if (sel.node && String(sel.node.type.name).indexOf('sieve-') === 0) {
                      decos.push(T.Decoration.node(sel.from, sel.to, { class: 'sieve-block--focused' }))
                    } else if (sel.$from) {
                      var $from = sel.$from
                      for (var d = $from.depth; d >= 0; d--) {
                        var node = $from.node(d)
                        if (node && String(node.type.name).indexOf('sieve-') === 0) {
                          decos.push(T.Decoration.node($from.before(d), $from.after(d), { class: 'sieve-block--focused' }))
                          break
                        }
                      }
                    }
                    return T.DecorationSet.create(state.doc, decos)
                  }
                }
              })
            ]
          }
        }),
      ].concat(NativeCodeBlock ? [NativeCodeBlock] : [])
       .concat(ProseGroup ? [ProseGroup] : [])
       .concat(getSieveNodes()).concat([
        T.TaskList,
        ReadOnlyTaskItem.node(),
        // No `link` option: tiptap-markdown has none, so one would be inert.
        // `linkify` stays false so a bare URL is NOT silently turned into a link
        // on load — Go decides that.
        T.Markdown.configure({ html: true, transformPastedText: true }),
        AiShortcuts.configure({
          // ASK (Mod+Shift+A) is owned by the Ask panel's document listener.
          // EXPLAIN is the lens's own verb, where the lens has one.
          onExplain: () => {
            const lens = /** @type {any} */ (this.#host)
            if (typeof lens.explain === 'function') lens.explain()
          },
        }),
      ]),
      // Seed one empty native paragraph. renderBlocksIntoEditor replaces it for a
      // non-empty doc; an empty doc keeps this typeable paragraph.
      content: '<p></p>',
      editorProps: {
        attributes: { spellcheck: 'false', class: BlockRenderer.TYPESET_CLASS },
        handleDOMEvents: {
          // There is deliberately NO `click` handler for Mod+Click. Link
          // activation is APP-GLOBAL: shell/workspace.js's document-level CAPTURE
          // listener runs before anything on `view.dom` and calls
          // stopPropagation, so a PM-level handler here could never fire.
          mousedown: function (view, event) {
            return self.#cellSelectionGuard.handleMouseDown(view, event)
          },
          dragover: function (view, event) { return self.#trackAssetDrag(view, event) },
          dragleave: function (view, event) {
            if (!view.dom.contains(/** @type {any} */ (event).relatedTarget)) BlockDropTarget.show(view, null)
            return false
          },
        },
        handlePaste: function (_view, event) { return self.#handleSmartPaste(event) },
        transformPastedHTML: function (html) { return WysiwygSurface.#linkRemoteImages(BlockIdentity.stripHTML(html)) },
        handleDrop: function (_view, event, slice, moved) {
          return self.#handleAssetDrop(event) || self.#handleSmartDrop(event, slice, moved)
        },
        handleKeyDown: function (view, event) {
          // THE MOUNT'S OWN CLAIMS, ahead of everything: pre-core here, so a
          // claimed Enter is settled before the interaction policy and before
          // TipTap's core keymap. The picker still wins over both — it listens
          // in the capture phase on this same element.
          if (self.#host.claimKey(event)) {
            event.preventDefault()
            return true
          }
          if (event.key === 's' && ModKey.held(event)) {
            event.preventDefault()
            self.#host.flushSave()
            return true
          }
          // Enter routes through the interaction policy FROM HERE, pre-core,
          // because TipTap's core Keymap would otherwise consume Enter in
          // code:true blocks.
          if (event.key === 'Enter' && policyEnterKeydown &&
              policyEnterKeydown(view, event, self.#host)) {
            return true
          }
          // Mod+A likewise, and for the mirror reason: baseKeymap binds
          // Mod-a → selectAll at priority 100, so the ladder's lower rungs
          // have to be settled before it.
          if (policySelectAllKeydown(view, event)) {
            return true
          }
          // Tab/Shift+Tab belong to the interaction-policy extension — never
          // handle them here: editorProps runs BEFORE extension keymaps and would
          // shadow list indent and table cell navigation.
          return false
        },
      },
      onCreate: function () {
        initialized = true
      },
      onSelectionUpdate: function () {
        self.#host.onSurfaceEvent(SurfaceEvent.SELECTION_CHANGED)
      },
      onTransaction: function () {
        // The view has drawn this transaction by now, so what it drew again is
        // drawn over before anything else reads it.
        if (self.#redrawn && self.#drawnDoc) self.#drawnAgain(self.#redrawn.takeRecords())
        self.#host.onSurfaceEvent(SurfaceEvent.TRANSACTION)
      },
      onUpdate: function (p) {
        if (!initialized || self.#suppressUpdate) return
        // A body projection and a container's own change ARE real doc changes,
        // but they are the framework writing what the server holds into the
        // doc, so they report as DOC_PROJECTED: measurements refresh, and
        // nothing is an edit this surface holds.
        var tr = p && p.transaction
        var projected = self.#applyingContainerChange || !!(tr && tr.getMeta && tr.getMeta('sieve-md-sync'))
        // The thin observer only reports the change and (re)arms a debounce; the
        // diff and wire send happen once typing settles, in syncDocument.
        self.#host.onSurfaceEvent(projected ? SurfaceEvent.DOC_PROJECTED : SurfaceEvent.DOC_CHANGED)
        if (self.#syncTimer) clearTimeout(self.#syncTimer)
        self.#syncTimer = setTimeout(function () {
          self.#syncTimer = null
          self.#syncDocument(editorPane)
          self.#host.onSurfaceEvent(SurfaceEvent.EDITS_HANDED)
        }, 500)
      },
    })

    this.#editorPane = editorPane
    // Stamp the parent Editor onto the pane, so a block capability can reach the
    // Editor's PUBLIC API — never the backend, never a window global.
    editorPane.sieveHost = this.#host
    // The mounted container's PROVIDER rides the same stamp, and is the whole of
    // what a renderer can reach outward.
    editorPane.blockProvider = this.#host.provider || null
    // So does this mount's DrawnBlocks, which every renderer a node view builds
    // adds itself to.
    editorPane.drawnBlocks = this.#drawn
    // And the host's InkPagePort, which every renderer is handed.
    editorPane.inkPages = this.#host.inkPages || null
    // And the host's LensHost, which every renderer and node view is handed.
    editorPane.lensHost = this.#host.lensHost || null
    this.#redrawn = new MutationObserver(function (records) { self.#drawnAgain(records) })
    // The global names THE DOCUMENT pane (X-C debt: block-chrome and the app
    // menu read it). A mount that holds no blocks is not a document, so it
    // leaves the pointer where it is rather than aiming the menu at a draft.
    if (this.#claimsDocumentGlobals()) window.__tiptap = editorPane

    // The document is NOT painted here: the surface mounts holding the schema's
    // empty paragraph, and the container's bootstrap cue paints it — the same
    // read-and-place path every later change takes.
    this.#seedBlockCache(editorPane, [])

    // Inner form controls, where PM's native onSelectionUpdate will not fire.
    editorPane.view.dom.addEventListener('focusin', function() {
      self.#hasCaret = true
      self.#host.onSurfaceEvent(SurfaceEvent.FOCUS_CHANGED)
    })

    // A highlight inside a READ-ONLY region does not fire onSelectionUpdate, so
    // feed the model through the SAME selection-changed path.
    this.#onDocSelectionChange = function () { self.#host.onSurfaceEvent(SurfaceEvent.SELECTION_CHANGED) }
    document.addEventListener('selectionchange', this.#onDocSelectionChange)

    // #editor-scroll is the PERSISTENT scroll ancestor; rootEl never scrolls
    // itself. Found by ANCESTRY, so a surface mounted elsewhere on the page
    // reports no scroll rather than another mount's. Absent in a bare mount,
    // where the surface simply never reports.
    this.#scroller = rootEl.closest ? rootEl.closest('#editor-scroll') : null
    if (this.#scroller) {
      this.#onScroll = function () {
        if (self.#scrollTimer) clearTimeout(self.#scrollTimer)
        self.#scrollTimer = setTimeout(function () {
          self.#scrollTimer = null
          self.#host.onSurfaceEvent(SurfaceEvent.SCROLL_CHANGED)
        }, 300)
      }
      this.#scroller.addEventListener('scroll', this.#onScroll, { passive: true })
    }

    this.#mountTriggerPicker()
  }

  unmount() {
    this.#painted = false
    this.#pendingAnchors.clear()
    // Before the view dies: the picker's subscriptions are ON it, and its popover
    // lives on document.body where an orphan would survive the remount.
    if (this.#triggerPicker) { this.#triggerPicker.destroy(); this.#triggerPicker = null }
    if (this.#syncTimer) { clearTimeout(this.#syncTimer); this.#syncTimer = null }
    if (this.#onDocSelectionChange) {
      document.removeEventListener('selectionchange', this.#onDocSelectionChange)
      this.#onDocSelectionChange = null
    }
    if (this.#scrollTimer) { clearTimeout(this.#scrollTimer); this.#scrollTimer = null }
    if (this.#scroller && this.#onScroll) this.#scroller.removeEventListener('scroll', this.#onScroll)
    this.#scroller = null
    this.#onScroll = null
    if (this.#redrawn) { this.#redrawn.disconnect(); this.#redrawn = null }
    if (this.#editorPane) {
      this.#editorPane.destroy()
      this.#editorPane = null
    }
    if (this.#rootEl) this.#rootEl.innerHTML = ''
    this.#rootEl = null
    this.#mentions = null
    this.#commandVerb = null
    this.#spell = null
    for (const marks of this.#nativeProse.values()) marks.clear()
    this.#nativeProse.clear()
    this.#drawnDoc = null
    this.#find.destroy()
    this.#drawn = new DrawnBlocks()
    this.#find = new MarkDelivery(this.#drawn, Feature.FeatureFind)
    this.#blockContentCache = null
    if (this.#claimsDocumentGlobals()) window.__tiptap = null
  }

  /** Whether this mount is the page's DOCUMENT surface, and so the owner of the
   *  globals the chrome reads. A lens that mints no blocks is not.
   *  @returns {boolean} */
  #claimsDocumentGlobals() {
    const host = /** @type {any} */ (this.#host)
    const caps = typeof host.getCapabilities === 'function' ? host.getCapabilities() : null
    return !caps || !!caps[LensCapability.BLOCKS]
  }

  /**
   * @override — the doc's text blocks joined by newlines, in document order,
   * with a hard break reading as a newline of its own. NESTED blocks included: a
   * list item is text someone wrote, and a token in one is as real as a token in
   * a paragraph.
   * @returns {string}
   */
  plainText() {
    const ed = /** @type {any} */ (this.editorPane)
    return ed ? new FlatText(ed.state.doc).text : ''
  }

  /**
   * @override — cuts `[start, end)` out of `plainText()`. Applied back to front
   * so each deletion leaves the earlier positions valid, and as ONE tracked
   * transaction, because removing a mention is one undoable step.
   * @param {number} start @param {number} end
   */
  deletePlainRange(start, end) {
    const ed = /** @type {any} */ (this.editorPane)
    if (!ed || end <= start) return
    const tr = ed.state.tr
    for (const range of new FlatText(ed.state.doc).ranges(start, end).reverse()) {
      tr.delete(range.from, range.to)
    }
    if (tr.docChanged) ed.view.dispatch(tr)
  }

  /**
   * @override — marks every `@Title` token of these titles in the surface. A
   * meta-only transaction, so the draft is neither dirtied nor made undoable by
   * a change to what it has attached.
   * @param {ReadonlyArray<string|undefined>} titles
   */
  setMentionTitles(titles) {
    const ed = /** @type {any} */ (this.editorPane)
    if (ed && ed.view && this.#mentions) this.#mentions.apply(ed.view, titles)
  }

  /**
   * @override — marks the leading `/verb` token, where the draft opens with the
   * one the host names. A meta-only transaction, for the same reason.
   * @param {string|null} verb
   */
  setCommandVerb(verb) {
    const ed = /** @type {any} */ (this.editorPane)
    if (ed && ed.view && this.#commandVerb) this.#commandVerb.apply(ed.view, verb)
  }

  /** @override @param {boolean} presenting */
  setPresenting(presenting) {
    const ed = /** @type {any} */ (this.editorPane)
    if (ed && ed.view) SlideFocus.setPresenting(ed.view, presenting)
  }

  /** @override @returns {boolean} */
  hasSlideMarkers() {
    const ed = /** @type {any} */ (this.editorPane)
    return !!(ed && ed.state && SlideFocus.hasMarkers(ed.state.doc))
  }

  /**
   * @override — draws one top-level block's spelling marks as squiggles,
   * replacing what was drawn for it. A meta-only transaction, for the reason
   * `setMentionTitles` is: what a producer found about a block is not an edit to
   * it. Every other feature's per-block marks are ignored: find's are drawn
   * from its whole result (`setMarkResult`).
   * @param {string} feature
   * @param {string} blockId
   * @param {ReadonlyArray<import('../../../contract/container-update-listener.js').SieveTextMark>} marks
   */
  setTextMarks(feature, blockId, marks) {
    const ed = /** @type {any} */ (this.editorPane)
    if (feature === Feature.FeatureSpellCheck && ed && ed.view && this.#spell) this.#spell.apply(ed.view, blockId, marks)
  }

  /**
   * @override — the title of the `@Title` token at a DOCUMENT position, read off
   * the marks this surface is drawing.
   * @param {number} pos
   * @returns {string|null}
   */
  mentionTitleAt(pos) {
    const ed = /** @type {any} */ (this.editorPane)
    if (!ed || !ed.view || !this.#mentions) return null
    return this.#mentions.titleAt(ed.view, pos)
  }

  /** @override — hands the caret back to ProseMirror, where it was. */
  focusEditor() {
    const ed = /** @type {any} */ (this.editorPane)
    if (ed && ed.commands) ed.commands.focus()
  }

  /**
   * @override — the shell scroller's current position, or null when absent.
   * @returns {number|null}
   */
  feedScroll() {
    const scroller = this.#resolveScroller()
    return scroller ? scroller.scrollTop : null
  }

  /** @returns {HTMLElement|null} */
  #resolveScroller() {
    if (this.#scroller) return this.#scroller
    const ed = /** @type {any} */ (this.editorPane)
    const dom = ed && ed.view && ed.view.dom
    return (dom && typeof dom.closest === 'function') ? dom.closest('#editor-scroll') : null
  }

  /**
   * @override — restores (or parks) the shell scroller. Deferred two animation
   * frames: the content is rendered synchronously BEFORE this runs but not yet
   * laid out, and an immediate scrollTop clamps to 0 against a short scrollHeight.
   * null/undefined means nothing to restore; 0 is a real park-at-top value.
   * @param {number|null|undefined} value
   */
  applyScroll(value) {
    if (value == null) return
    const scroller = this.#resolveScroller()
    if (!scroller) return
    requestAnimationFrame(function () {
      requestAnimationFrame(function () { scroller.scrollTop = value })
    })
  }

  /** Immediate flush of the pending debounced block-sync. Idle: no-op. */
  flushPending() {
    if (!this.#syncTimer) return
    clearTimeout(this.#syncTimer)
    this.#syncTimer = null
    const ed = this.editorPane
    if (ed) this.#syncDocument(ed)
    this.#host.onSurfaceEvent(SurfaceEvent.EDITS_HANDED)
  }

  /**
   * This surface's own macros: the PM-NATIVE presets, whose acceptance is a
   * command against the live pane rather than a create on the server. Each
   * inserts markdown-representable flow, so each requires only `markdown` of the
   * mount it lands in. The declaration is CLASS-LEVEL and the icon is named
   * rather than resolved, so nothing here depends on when a mount happens.
   * @type {ReadonlyArray<{label: string, name: string, description: string, icon: string, requires: string, run: (pane: any, arg?: string) => void}>}
   */
  static #PRESETS = Object.freeze([Object.freeze({
    label: 'Table',
    name: 'table',
    description: '3×3 with a header row',
    icon: 'table',
    requires: LensCapability.MARKDOWN,
    run: (/** @type {any} */ pane) => { pane.chain().focus().insertTable({ rows: 3, cols: 3, withHeaderRow: true }).run() },
  }), Object.freeze({
    label: 'Quote',
    name: 'blockquote',
    description: 'An indented quotation',
    icon: 'blockquote',
    requires: LensCapability.MARKDOWN,
    run: (/** @type {any} */ pane) => { pane.chain().focus().toggleBlockquote().run() },
  }), Object.freeze({
    label: 'Divider',
    name: 'hr',
    description: 'A horizontal rule',
    icon: 'horizontalRule',
    requires: LensCapability.MARKDOWN,
    run: (/** @type {any} */ pane) => { pane.chain().focus().setHorizontalRule().run() },
  }), Object.freeze({
    label: 'Fence',
    name: 'fence',
    description: 'A fenced code block — =lang tags the language, e.g. fence=go',
    icon: 'code',
    requires: LensCapability.MARKDOWN,
    // The trigger's argument tail (`go` from `{fence=go`) IS the language,
    // passed through verbatim: nothing here validates or guesses it, the same
    // rule harvest already applies to a hand-typed ```go fence.
    run: (/** @type {any} */ pane, /** @type {string|undefined} */ arg) => {
      const language = arg && arg.trim() ? arg.trim() : undefined
      pane.chain().focus().setCodeBlock(language ? { language } : undefined).run()
    },
  }), Object.freeze({
    label: 'Slide marker',
    name: 'slide',
    description: 'Starts a new slide in Presentation Mode',
    icon: 'horizontalRule',
    requires: LensCapability.MARKDOWN,
    run: (/** @type {any} */ pane) => { pane.chain().focus().insertSlideMarker().run() },
  })])

  /**
   * The `{` picker's entries for ONE mount: everything the host's catalog offers,
   * then the lens's own insert verbs, then this surface's presets bound to
   * `pane`, keeping only what the mounted lens supports.
   *
   * ONE RULE FOR EVERY PART. A catalog entry, a lens verb and a preset alike
   * name the capability they require, and the lens's published spec answers — so
   * the same catalog serves every mount and no entry ever names one.
   *
   * COMPOSING IS NOT REGISTERING. The presets are read afresh and minted here, so
   * a second mount produces a second list rather than a longer one.
   * @param {{list: () => import('../../../shell/trigger-providers.js').Macro[]}|null} catalog
   * @param {any} pane  the live TipTap editor a preset acts on
   * @param {Readonly<Record<string, boolean>>} caps  the mounted lens's published capabilities
   * @param {ReadonlyArray<import('../prosemirror-editor.js').InsertVerb>} [verbs]  the lens's own insert verbs
   * @returns {import('../../../shell/trigger-providers.js').Macro[]}
   */
  static macrosFor(catalog, pane, caps, verbs = []) {
    const icons = SieveIcons
    const own = verbs.map((verb) => new ActionMacro({
      label: verb.label,
      name: verb.name,
      description: verb.description,
      icon: verb.icon,
      requires: verb.requires,
      action: (/** @type {string|undefined} */ arg) => verb.run(arg),
    }))
    return (catalog ? catalog.list() : []).concat(own, WysiwygSurface.#PRESETS.map((preset) => new ActionMacro({
      label: preset.label,
      name: preset.name,
      description: preset.description,
      icon: icons[preset.icon] || '',
      requires: preset.requires,
      action: (/** @type {string|undefined} */ arg) => preset.run(pane, arg),
    }))).filter((macro) => !!caps[macro.requires])
  }

  /**
   * Wires the picker over the live view, with the triggers THIS MOUNT answers
   * to. Each optional service is registered only when the host carries it: a
   * missing OPTIONAL service is an affordance the mount lacks, never a mount
   * failure.
   *
   *   `{` — run a macro: insert a block of a named kind, or drive a capability
   *         the host already has. Always registered: the catalog answers
   *         locally, so it needs no service. WHICH entries it offers is the
   *         lens's published capabilities, applied in macrosFor.
   *   `:` — insert an emoji, as a grid of glyphs. Always registered, for the
   *         same reason `{` is: the catalog is a local table. It needs a
   *         character after the colon before it opens at all.
   *   `@` — mention a document, which in a block-capable mount becomes a
   *         reference block. Needs a MentionService.
   *   `/` — run a slash command against what is being written. Needs a
   *         CommandService, and fires only in the container's FIRST block: a
   *         command OPENS a message rather than punctuating one. A document
   *         mount is handed no such service and so has no `/` at all.
   */
  #mountTriggerPicker() {
    // Idempotent: a re-mount without an unmount would leave the old picker's
    // element on document.body and its subscriptions on a dead view.
    if (this.#triggerPicker) { this.#triggerPicker.destroy(); this.#triggerPicker = null }
    const editorPane = this.#editorPane
    if (!editorPane) return
    const host = /** @type {any} */ (this.#host)
    const caps = host.getCapabilities()
    const macros = WysiwygSurface.macrosFor(host.macroCatalog || null, editorPane, caps, host.insertVerbs || [])
    const port = new CaretTriggerPort(editorPane, this.#host, () => this.flushPending())
    /** @type {import('../../../shell/trigger-providers.js').TriggerProvider[]} */
    const providers = [new BlockInsertProvider({ list: () => macros }), new EmojiProvider()]
    if (host.mentionService) {
      providers.push(new MentionProvider(host.mentionService, (c) => host.onMentionAccepted(c)))
    }
    if (host.commandService) {
      providers.push(new SlashCommandProvider(host.commandService, () => port.caretInFirstBlock()))
    }
    // The host CLASS carries the block-making capability, so a provider probing
    // for it reads the same fact the lens published.
    const triggerHost = caps[LensCapability.BLOCKS]
      ? new BlockMakingProseMirrorHost(port)
      : new ProseMirrorHost(port)
    this.#triggerPicker = new TriggerPopover(triggerHost, providers, host.triggerPlacement || new CaretPlacement())
  }

  // Tiptap-bound clipboard/drag I/O, wired at editorProps.handlePaste/handleDrop.
  // Nothing here CREATES a block: every branch either steps aside or hands the
  // payload to the container and waits, because a paste that mints structure
  // locally is a second document authority.
  //
  // ONE QUERY, FOUR KINDS — a readable clipboard, a Sieve slice, a drop the OS
  // caught, a clipboard the page cannot read at all — as DATA in the payload
  // rather than four methods.

  /**
   * The container's paste DECISION, read defensively. Anything this build does
   * not recognise degrades to `none`, including a `content` outcome carrying no
   * fragment: an unknown future outcome must fall back to the native paste of
   * the clipboard, never to a silently swallowed paste.
   * @param {{outcome?: PasteOutcome, content?: string, id?: string}|null|undefined} decision
   * @returns {PasteOutcome}
   */
  #pasteOutcome(decision) {
    if (!decision) return PasteOutcome.OutcomeNothing
    if (decision.outcome === PasteOutcome.OutcomeBlock) return PasteOutcome.OutcomeBlock
    if (decision.outcome === PasteOutcome.OutcomeContent && decision.content) return PasteOutcome.OutcomeContent
    return PasteOutcome.OutcomeNothing
  }

  /**
   * Plays ONE smart-paste round-trip result into the document — the SINGLE place
   * the union is consumed.
   *
   *   block   — the block arrives over the insert-block render-back at its own
   *             server index; all that is left is consuming the empty-paragraph
   *             anchor that held its place. Until the block is placed, the anchor
   *             waits for it, and the placement consumes it in its own
   *             transaction, so one undo takes back the whole paste.
   *   content — Go composed a fragment for the caret. The anchor is deliberately
   *             NOT consumed: it was minted to hold a BLOCK's place.
   *   none    — nothing is placed and the anchor is left intact; a caller
   *             holding the clipboard hands it to `#replayNatively`.
   *
   * @param {{outcome?: PasteOutcome, content?: string, id?: string}|null|undefined} decision
   * @param {{anchor: {id: string}|null, at?: number}} placement
   *   `at` — an explicit DROP coordinate; omitted = the live caret.
   * @returns {PasteOutcome} the outcome that was applied
   */
  #applyPasteResult(decision, placement) {
    const ed = this.#editorPane
    if (!ed) return PasteOutcome.OutcomeNothing
    const outcome = this.#pasteOutcome(decision)
    if (outcome === PasteOutcome.OutcomeBlock) {
      const id = decision && decision.id
      if (id && placement.anchor && !this.#findNodeById(ed, id)) this.#pendingAnchors.set(id, placement.anchor)
      else this.#host.consumeInsertAnchor(placement.anchor)
      return outcome
    }
    const content = outcome === PasteOutcome.OutcomeContent ? (decision && decision.content) : null
    if (!content) return outcome
    if (placement.at != null) {
      ed.commands.insertContentAt(placement.at, content)
      ed.commands.scrollIntoView()
    } else {
      // Go's fragment is inline html (a link): pasted as html so it joins the
      // paragraph the caret is in, as the clipboard itself would.
      this.#replayNatively(content, '')
    }
    return outcome
  }

  /**
   * Inserts `url` at the caret as a hyperlink THROUGH THE SAME Go round-trip a
   * paste of that URL takes, so Go fetches the title and composes the anchor.
   * There is deliberately no local "just make an <a>" fallback, because one that
   * cannot fetch a title is the dumber path this exists to avoid.
   *
   * The dialog's other three rungs call `editor.createBlock` because they MAKE
   * BLOCKS; a link is an inline mark with no block to create. A URL the pipeline
   * claims for a kind still becomes that BLOCK here.
   * @param {string} url
   * @returns {Promise<boolean>} true when Go's content (or block) landed
   */
  insertLink(url) {
    const paster = this.#paster()
    if (!url || !this.#editorPane || !paster) return Promise.resolve(false)
    const peek = this.#host.peekInsertAnchorForBlock()
    return paster
      .paste({ kind: 'smart', entries: [{ mimeType: 'text/plain', content: url }] }, peek.afterBlockId)
      .then((decision) => {
        if (this.#applyPasteResult(decision, { anchor: peek.anchor }) !== PasteOutcome.OutcomeNothing) return true
        this.#replayNatively('', url)
        return false
      })
      .catch((err) => {
        console.error('[wysiwyg-surface] insert link failed', err)
        return false
      })
  }

  /**
   * @override — pastes a clipboard's text views through the SAME pipeline a
   * keyboard paste takes. A container with no paste query, a caret in a table
   * cell, a declined paste and a failed one all paste natively, except that a
   * bare URL in a cell is pasted as a link; a caret in a read-only region pastes
   * nothing.
   * @param {string} text its text/plain view
   * @param {string} [html] its text/html view, where the platform offers one
   * @returns {Promise<PasteOutcome>}
   */
  pasteText(text, html = '') {
    const ed = this.#editorPane
    if (!ed || (!text && !html) || caretInReadOnlyRegion(ed)) return Promise.resolve(PasteOutcome.OutcomeNothing)
    const inCell = caretInTableCell(ed)
    if (inCell && ProseLink.pasteURL(ed.view, text)) return Promise.resolve(PasteOutcome.OutcomeNothing)
    const paster = inCell ? null : this.#paster()
    if (!paster) {
      this.#replayNatively(html, text)
      return Promise.resolve(PasteOutcome.OutcomeNothing)
    }
    const entries = [{ mimeType: 'text/plain', content: text }, { mimeType: 'text/html', content: html }]
      .filter((entry) => entry.content)
    const peek = this.#host.peekInsertAnchorForBlock()
    return paster
      .paste({ kind: 'smart', entries }, peek.afterBlockId)
      .then((decision) => {
        const outcome = this.#applyPasteResult(decision, { anchor: peek.anchor })
        if (outcome === PasteOutcome.OutcomeNothing) this.#replayNatively(html, text)
        return outcome
      })
      .catch((err) => {
        console.error('[wysiwyg-surface] menu paste failed', err)
        this.#replayNatively(html, text)
        return PasteOutcome.OutcomeNothing
      })
  }

  /**
   * @override — pastes `text` literally at the caret: no smart paste, no markdown
   * parse and no paste rules. Each line is a paragraph, as in ProseMirror's own
   * plain-text paste; in a code block the text goes in as it is. A caret in a
   * read-only region pastes nothing.
   *
   * The transaction carries `paste` but not the `uiEvent: 'paste'` that
   * `view.pasteText` stamps, because TipTap's paste rules run on that one and
   * would turn `**b**` bold.
   * @param {string} text
   * @returns {boolean} true when the text was pasted
   */
  pastePlainText(text) {
    const ed = this.#editorPane
    if (!ed || !text || caretInReadOnlyRegion(ed)) return false
    const state = ed.view.state
    const tr = state.selection.$from.parent.type.spec.code
      ? state.tr.insertText(text.replace(/\r\n?/g, '\n'))
      : state.tr.replaceSelection(WysiwygSurface.#plainTextSlice(state, text))
    ed.view.dispatch(tr.scrollIntoView().setMeta('paste', true))
    return true
  }

  /** `text` as ProseMirror's plain-text paste parses it: one paragraph per line,
   *  open at both ends so the first and last lines join the caret's paragraph.
   *  @param {any} state @param {string} text @returns {any} the slice */
  static #plainTextSlice(state, text) {
    const dom = document.createElement('div')
    text.split(/(?:\r\n?|\n)+/).forEach((line) => {
      dom.appendChild(document.createElement('p')).textContent = line
    })
    return T.ProseMirrorDOMParser.fromSchema(state.schema)
      .parseSlice(dom, { preserveWhitespace: true, context: state.selection.$from })
  }

  /**
   * Pastes a clipboard the container declined through ProseMirror's own paste,
   * exactly as an unclaimed Ctrl+V: a copied slice keeps its open depth and
   * context, `transformPasted*` and `clipboardTextParser` run, and the Link and
   * table paste handling applies. Text is an ordinary text paste, never a
   * plain-text one, so markdown source renders.
   *
   * `view.pasteHTML` re-enters `handlePaste`; `#replaying` makes
   * `#handleSmartPaste` step aside for it. The text branch dispatches its own
   * transaction and runs no `handlePaste`, so the gates that need one (cells,
   * read-only regions) must have stepped aside before Go was asked.
   * @param {string} html the clipboard's text/html view, or ''
   * @param {string} text its text/plain view, or ''
   */
  #replayNatively(html, text) {
    const view = this.#editorPane && this.#editorPane.view
    if (!view || (!html && !text)) return
    const slice = html ? null : WysiwygSurface.#textPasteSlice(view, text)
    if (slice) {
      view.dispatch(view.state.tr.replaceSelection(slice)
        .scrollIntoView().setMeta('paste', true).setMeta('uiEvent', 'paste'))
      return
    }
    this.#asReplay(() => {
      if (html) view.pasteHTML(html)
      else view.pasteText(text)
    })
  }

  /**
   * Pasted html with every remote image (an `http(s)` src) made a link to its
   * URL, labelled with its alt text or else the URL; an image already inside a
   * link becomes its alt text alone. A native paste stores no asset, so a remote
   * image kept as an `image` node would load from the network or draw broken; an
   * image Go recognises is a smart-image and never reaches this paste.
   * @param {string} html @returns {string}
   */
  static #linkRemoteImages(html) {
    if (!html || !/<img\b/i.test(html)) return html
    const template = document.createElement('template')
    template.innerHTML = html
    for (const img of template.content.querySelectorAll('img')) {
      const src = (img.getAttribute('src') || '').trim()
      if (!/^https?:\/\//i.test(src)) continue
      const alt = (img.getAttribute('alt') || '').trim()
      if (img.closest('a')) {
        img.replaceWith(alt)
        continue
      }
      const link = document.createElement('a')
      link.setAttribute('href', src)
      link.textContent = alt || src
      img.replaceWith(link)
    }
    return template.innerHTML
  }

  /** Runs one of ProseMirror's own pastes, which re-enters `handlePaste`, with
   *  `#handleSmartPaste` stepping aside for it. @param {() => void} paste */
  #asReplay(paste) {
    this.#replaying = true
    try {
      paste()
    } finally {
      this.#replaying = false
    }
  }

  /**
   * The slice ProseMirror builds for an ordinary (non-plain) text paste at the
   * selection, through the view's `transformPastedText`, `clipboardTextParser`
   * (tiptap-markdown's parse) and `transformPasted`.
   * @param {any} view @param {string} text
   * @returns {any} the slice, or null when no text parser claims the text
   */
  static #textPasteSlice(view, text) {
    let input = text
    view.someProp('transformPastedText', (f) => { input = f(input, false, view) })
    let slice = view.someProp('clipboardTextParser', (f) => f(input, view.state.selection.$from, false, view))
    if (!slice) return null
    view.someProp('transformPasted', (f) => { slice = f(slice, view, false) })
    return slice
  }

  /**
   * @override — places clipboard-shaped entries through the container's paste,
   * as a `place`, after the caret's block; with no caret placed since
   * this surface mounted, at the end of the document.
   * @param {import('../../../contract/container-provider.js').ContentEntry[]} entries
   * @returns {Promise<PasteOutcome>}
   */
  pasteEntries(entries) {
    const paster = this.#paster()
    if (!paster || !this.#editorPane || !entries || !entries.length) return Promise.resolve(PasteOutcome.OutcomeNothing)
    const peek = this.#hasCaret
      ? this.#host.peekInsertAnchorForBlock()
      : { afterBlockId: undefined, anchor: null }
    return paster
      .paste({ kind: 'place', entries }, peek.afterBlockId)
      .then((decision) => this.#applyPasteResult(decision, { anchor: peek.anchor }))
      .catch((err) => {
        console.error('[wysiwyg-surface] entry paste failed', err)
        return PasteOutcome.OutcomeNothing
      })
  }

  /**
   * Shows the insertion line at the block boundary under a drag carrying
   * ASSET_DRAG_TYPE, and accepts it as a copy. Any other drag is PM's.
   * @param {any} view @param {DragEvent} event
   * @returns {boolean} true when the drag is an asset placement
   */
  #trackAssetDrag(view, event) {
    if (!WysiwygSurface.#carriesAsset(event.dataTransfer) || !this.#paster()) return false
    event.preventDefault()
    if (event.dataTransfer) event.dataTransfer.dropEffect = 'copy'
    const boundary = BlockDropTarget.boundaryAtCoords(view, event.clientX, event.clientY)
    BlockDropTarget.show(view, boundary ? boundary.pos : null)
    return true
  }

  /**
   * Places a dropped asset at the block boundary under the pointer: its entries
   * go to the container as a `place` paste anchored after the boundary's block.
   * @param {DragEvent} event
   * @returns {boolean} true when the drop is an asset placement
   */
  #handleAssetDrop(event) {
    const ed = this.#editorPane
    if (!ed || !WysiwygSurface.#carriesAsset(event.dataTransfer)) return false
    BlockDropTarget.show(ed.view, null)
    const paster = this.#paster()
    if (!paster) return false
    event.preventDefault()
    let entries = null
    try { entries = JSON.parse(event.dataTransfer?.getData(ASSET_DRAG_TYPE) || 'null') } catch (e) { entries = null }
    const boundary = BlockDropTarget.boundaryAtCoords(ed.view, event.clientX, event.clientY)
    if (!Array.isArray(entries) || !entries.length || !boundary) return true
    paster.paste({ kind: 'place', entries }, boundary.afterBlockId)
      .then((decision) => this.#applyPasteResult(decision, { anchor: null, at: boundary.pos }))
      .catch((err) => { console.error('[wysiwyg-surface] asset drop failed', err) })
    return true
  }

  /** @param {DataTransfer|null|undefined} transfer @returns {boolean} */
  static #carriesAsset(transfer) {
    return !!transfer && Array.from(transfer.types || []).includes(ASSET_DRAG_TYPE)
  }

  /** What a paste into the container is asked of (the host's `paste`), or
   *  null when the host's editor does not paste (`canPaste`).
   *  @returns {any} */
  #paster() {
    const host = /** @type {any} */ (this.#host)
    return host.canPaste && typeof host.paste === 'function' ? host : null
  }

  /**
   * @param {ClipboardEvent} event
   * @returns {boolean} true when handled (native paste suppressed)
   */
  #handleSmartPaste(event) {
    if (this.#replaying || !event.clipboardData || !this.#editorPane) return false

    if (event.target && (/** @type {any} */ (event.target).tagName === 'INPUT' || /** @type {any} */ (event.target).tagName === 'TEXTAREA')) {
      return false
    }

    // Caret inside a raw-text fenced block: paste is a literal text paste into
    // that block, not a smart-paste. Step aside.
    if (caretInRawTextBlock && caretInRawTextBlock(this.#editorPane)) {
      return false
    }

    // Caret inside a table cell: the cell takes text, never a block, so the
    // native paste (prosemirror-tables' cell merge) runs instead; a bare URL is
    // the one exception, pasted as a link over exactly its characters.
    if (caretInTableCell(this.#editorPane)) {
      if (!ProseLink.pasteURL(this.#editorPane.view, event.clipboardData.getData('text/plain'))) return false
      event.preventDefault()
      return true
    }

    // Caret inside a read-only region: its node view's paste guard consumes it.
    if (caretInReadOnlyRegion(this.#editorPane)) {
      return false
    }

    var text = event.clipboardData.getData('text/plain')
    var html = event.clipboardData.getData('text/html')

    // A pasted ```ai-block fence is NOT handled here: it is a block arriving in
    // serialized form, which is a structural mutation and belongs to Go.

    // A multi-block slice is reconstructed by Go, one block per item at
    // cursorIndex+i, each render-backing via insert-block. A single-block slice
    // falls through to the smart-paste pipeline below.
    var sliceData = event.clipboardData.getData('sieve/slice')
    if (this.#pasteSlice(sliceData)) {
      event.preventDefault()
      return true
    }

    // Two shapes leave through Go: gestures the webview can see but not READ.
    if (this.#paster()) {
      // A COPIED FILE the page can name still routes to the NATIVE clipboard
      // read. The list the page read is only the RECOGNISER; Go asks GTK itself.
      if (WysiwygSurface.#localFileURIs(event.clipboardData) !== null) {
        return this.#pasteThroughGo(event, 'native file paste')
      }
      // A CLIPBOARD THE PAGE CANNOT SEE AT ALL. WebKitGTK delivers a paste event
      // whose DataTransfer is completely empty for a desktop-tool screenshot,
      // while any normal GTK process reads the same offer fine. That emptiness is
      // the only signal there is, so it is the trigger.
      if (WysiwygSurface.#offersNothing(event.clipboardData)) {
        return this.#pasteThroughGo(event, 'native clipboard paste')
      }
    }

    if (this.#paster()) {
      var self = this
      if (event.clipboardData && event.clipboardData.items) {
        var promises = []
        Array.from(event.clipboardData.items).forEach(function(item) {
          if (item.kind === 'file') {
            var file = item.getAsFile()
            if (file) promises.push(WysiwygSurface.#readFile(file))
          } else if (item.kind === 'string') {
            promises.push(new Promise(function(resolve) {
              item.getAsString(function(str) {
                resolve({ mimeType: item.type, content: str })
              })
            }))
          }
        })

        // PEEK, not consume: the caret's empty-paragraph anchor is eaten ONLY
        // once a match is confirmed, so a no-match leaves the blank line and
        // caret intact and the native paste lands there.
        var peek = this.#host.peekInsertAnchorForBlock()
        event.preventDefault()

        Promise.all(promises).then(function(results) {
          var read = results.filter(function(r) { return r !== null })
          // The strings the replay pastes: the ones read from `items`, which
          // WebKitGTK delivers where the synchronous getData comes back empty.
          var readView = function (mime) {
            var hit = read.find(function (r) { return r.mimeType === mime })
            return (hit && hit.content) || ''
          }
          // WebKitGTK can withhold the slice from the synchronous getData and
          // deliver it here, among the items.
          if (!sliceData && self.#pasteSlice(readView('sieve/slice'))) return
          var replayHTML = readView('text/html') || html
          var replayText = readView('text/plain') || text
          var paster = self.#paster()
          if (!paster) return
          paster.paste({ kind: 'smart', entries: ClipboardSlice.withSliceContext(read, sliceData) }, peek.afterBlockId)
            .then(function (decision) {
              if (self.#applyPasteResult(decision, { anchor: peek.anchor }) === PasteOutcome.OutcomeNothing) {
                self.#replayNatively(replayHTML, replayText)
              }
            })
            .catch(function (err) {
              console.error('[wysiwyg-surface] smart paste failed', err)
              self.#replayNatively(replayHTML, replayText)
            })
        })
        return true
      }
    }

    if (!this.#paster() && /** @type {any} */ (this.#host).takesDraftPaste) {
      return this.#offerToDraft(event, html, text)
    }

    return false
  }

  /**
   * Offers a draft's lens a paste its container cannot place: one carrying an
   * image file, each file an item of its own, or a clipboard the page cannot
   * read at all (a desktop screenshot, see `#offersNothing`). Anything else, a
   * multi-block slice among them, is left to the native paste. When the lens
   * declines, the text the page could read is pasted natively.
   * @param {ClipboardEvent} event
   * @param {string} html @param {string} text
   * @returns {boolean} whether the gesture was claimed
   */
  #offerToDraft(event, html, text) {
    const transfer = /** @type {DataTransfer} */ (event.clipboardData)
    const nothing = WysiwygSurface.#offersNothing(transfer)
    const images = Array.from(transfer.items || [])
      .filter((i) => i.kind === 'file' && (i.type || '').startsWith('image/'))
      .map((i) => i.getAsFile())
      .filter((f) => f !== null)
    if (!nothing && images.length === 0) return false
    event.preventDefault()
    const host = /** @type {any} */ (this.#host)
    const offered = nothing
      ? Promise.resolve({ native: true })
      : Promise.all(images.map((f) => WysiwygSurface.#readFile(/** @type {File} */ (f))))
        .then((read) => ({ items: read.flatMap((r) => r ? [[r]] : []) }))
    offered
      .then((payload) => host.pasteIntoDraft(payload))
      .then((took) => { if (!took && (html || text)) this.#replayNatively(html, text) })
      .catch((err) => {
        console.error('[wysiwyg-surface] draft paste failed', err)
        if (html || text) this.#replayNatively(html, text)
      })
    return true
  }

  /**
   * One clipboard file as a content entry: a data URI, with its name in
   * context when it has one. Null when it cannot be read.
   * @param {File} file
   * @returns {Promise<{mimeType: string, content: string, context?: Record<string, any>}|null>}
   */
  static #readFile(file) {
    return new Promise((resolve) => {
      const reader = new FileReader()
      reader.onload = () => {
        /** @type {{mimeType: string, content: string, context?: Record<string, any>}} */
        const entry = { mimeType: file.type, content: String(reader.result) }
        if (file.name) entry.context = { filename: file.name }
        resolve(entry)
      }
      reader.onerror = () => resolve(null)
      reader.readAsDataURL(file)
    })
  }

  /**
   * Pastes `sliceData` as the blocks it lists when it lists more than one, at the
   * caret: Go reconstructs each item as a block of its own. A slice of one block
   * is not taken here, so its flat views reach the smart paste.
   * @param {string} sliceData a `sieve/slice` payload, or ''
   * @returns {boolean} whether it was pasted as a slice
   */
  #pasteSlice(sliceData) {
    if (!sliceData || !this.#paster()) return false
    var slice
    try {
      slice = JSON.parse(sliceData)
    } catch (e) {
      console.error('[wysiwyg-surface] failed to parse a sieve/slice paste', e)
      return false
    }
    if (!Array.isArray(slice) || slice.length < 2) return false
    this.#paster()
      .paste({ kind: 'slice', slice: slice }, this.#host.insertAnchorForBlock())
      .catch(function (err) { console.error('[wysiwyg-surface] paste-slice failed', err) })
    return true
  }

  /**
   * Claims a paste whose content the page cannot read and hands the gesture to
   * Go, at the CARET.
   *
   * BOTH native paste shapes are ONE payload kind — `native-clipboard` — because
   * they are one question: the page cannot read this, please read it yourself.
   * The page never held the content, so a `none` outcome has nothing to paste.
   * @param {ClipboardEvent} event
   * @param {string} label named in the failure log
   * @returns {boolean} always true — the gesture is claimed either way
   */
  #pasteThroughGo(event, label) {
    const peek = this.#host.peekInsertAnchorForBlock()
    event.preventDefault()
    const paster = this.#paster()
    if (!paster) return true // no block extension: paste suppressed, dropped
    paster.paste({ kind: 'native-clipboard' }, peek.afterBlockId)
      .then((decision) => this.#applyPasteResult(decision, { anchor: peek.anchor }))
      .catch((err) => { console.error('[wysiwyg-surface] ' + label + ' failed', err) })
    return true
  }

  /**
   * True when a DataTransfer offers nothing THE PAGE CAN READ.
   *
   * Not "no types": WebKitGTK advertises flavours whose content it then refuses
   * to hand over, and its string items only deliver after the handler returns,
   * when the store is already empty. An advertised-but-unreadable offer IS the
   * native-read signal. A real readable File takes the ordinary pipeline, as does
   * any flavour `getData` actually answers.
   * @param {DataTransfer} transfer
   * @returns {boolean}
   */
  static #offersNothing(transfer) {
    for (const flavour of ['text/plain', 'text/html', 'text/uri-list', 'sieve/slice']) {
      if (transfer.getData(flavour)) return false
    }
    if (transfer.files && transfer.files.length) return false
    return !Array.from(transfer.items || []).some((i) => i.kind === 'file')
  }

  /**
   * A DROP is a native-file gesture the page can see but cannot READ. WebKitGTK
   * never materialises a `File` for a file-manager drag: the whole drop arrives
   * as the `text/uri-list` the OS put on it, and no amount of reading
   * `DataTransfer` produces bytes. So this owns the GESTURE and the PLACEMENT
   * only, and hands the uri-list to Go, which does the reading.
   *
   * A drop carrying files, where the host delivers file drops itself
   * (`fileDropsArriveNatively`), is claimed and placed by `placeFileDrop`
   * instead: the desktop app tells the page of every file drop it caught, and
   * some platforms deliver this DOM drop as well.
   *
   * Everything else is left to ProseMirror.
   * @param {DragEvent} event
   * @returns {boolean} true when handled (native drop suppressed)
   */
  #handleSmartDrop(event, slice, moved) {
    if (!event.dataTransfer || !this.#editorPane) return false
    // A container with no block extension has no block tree to drop into.
    if (!this.#paster()) return false
    // Internal PM drags are PM's own and never claimed. THE TRAP: `slice` is NOT
    // the discriminator, because PM parses any droppable content into a slice,
    // including an external drop's path text, so gating on it hands every
    // external drop back to PM. `view.dragging` marks a drag that ORIGINATED
    // here; everything else is external and pages the backend. The page's own
    // view of the drop is never consulted — WebKitGTK starves it — so the
    // OS-level catch (Wails OnFileDrop) feeds the native drop bucket.
    if (moved || this.#editorPane.view.dragging) return false

    // Claim the drop BEFORE the round trip. Without this PM inserts the `file:///…`
    // path as text.
    event.preventDefault()
    if (this.#host.fileDropsArriveNatively && Array.from(event.dataTransfer.types || []).includes('Files')) return true

    // The frame means "there was a drop at this position — take it from the
    // native drop bucket", plus whatever text the page could read as a HINT: some
    // source apps never offer a file URI at any layer. Go consults the hint ONLY
    // when the bucket is empty.
    const hint = []
    for (const flavour of ['text/uri-list', 'text/plain']) {
      const v = event.dataTransfer.getData(flavour)
      if (v) hint.push({ mimeType: flavour, content: v })
    }
    // WebKitGTK starves getData for EVERY flavour, but PM parsed the drop into
    // `slice` through WebKit's INTERNAL channel — the one readable view left.
    if (hint.length === 0 && slice && slice.content && slice.content.size) {
      const text = slice.content.textBetween(0, slice.content.size, '\n', '\n').trim()
      if (text) hint.push({ mimeType: 'text/plain', content: text })
    }
    this.#placeDrop(event.clientX, event.clientY, hint)
    return true
  }

  /**
   * Places the files the desktop app holds from a file drop at the point
   * (`x`, `y`) it landed, as the page's own drop places one, and takes the drop
   * cursor down: the page is told of this drop instead of receiving it, so
   * nothing else ends the drag.
   * @override
   * @param {number} x @param {number} y
   * @returns {boolean} whether the drop was placed
   */
  placeFileDrop(x, y) {
    if (!this.#editorPane || !this.#paster()) return false
    this.#editorPane.view.dom.dispatchEvent(new Event('dragend'))
    this.#placeDrop(x, y, [])
    return true
  }

  /**
   * Sends a `native-drop` paste for a drop at the point (`x`, `y`): "take what
   * the native drop bucket holds, else make what you can of `hint`, and place
   * it here". The insert anchor is PEEKED, never consumed eagerly: a drag the
   * bucket cannot answer resolves `none`, and the caret's empty paragraph must
   * survive that.
   * @param {number} x @param {number} y the point, as a DOM event's clientX and clientY
   * @param {import('../../../contract/container-provider.js').ContentEntry[]} hint
   */
  #placeDrop(x, y, hint) {
    const coords = this.#editorPane.view.posAtCoords({ left: x, top: y })
    const insertPos = coords ? coords.pos : this.#editorPane.state.selection.to
    const peek = this.#host.peekInsertAnchorAt(insertPos)
    this.#paster().paste({ kind: 'native-drop', entries: hint }, peek.afterBlockId)
      .then((decision) => this.#applyPasteResult(decision, { anchor: peek.anchor, at: insertPos }))
      .catch((err) => { console.error('[wysiwyg-surface] native file drop failed', err) })
  }

  /**
   * Whether a `text/uri-list` names at least one LOCAL file. The test is the URI
   * SCHEME: a link dragged out of a browser puts its http URL on this same
   * flavour, and that is content to paste rather than a file to read.
   * @param {string} list
   * @returns {boolean}
   */
  static #namesAFile(list) {
    return list.split('\n').some((line) => {
      const uri = line.trim()
      return uri !== '' && !uri.startsWith('#') && uri.toLowerCase().startsWith('file:')
    })
  }

  /**
   * The `text/uri-list` of a transfer that names LOCAL FILES, or null. This is the
   * synchronous getData view, which WebKitGTK may answer with '' — fine HERE,
   * because an unreadable copied-file paste falls through to the
   * `native-clipboard` read. Only the DROP path needs the async items read.
   * @param {DataTransfer} transfer
   * @returns {string|null}
   */
  static #localFileURIs(transfer) {
    const list = transfer.getData('text/uri-list')
    if (!list) return null
    return WysiwygSurface.#namesAFile(list) ? list : null
  }

  /**
   * Builds a RAW selection descriptor from the LIVE PM state — the ONLY place PM
   * selection is read for the SelectionModel, and no PM node escapes.
   *
   * This owns the PARTS THAT NEED THE LIVE VIEW/DOM: the effective range and the
   * read-only-region DOM highlight fold. The PM-only assembly is
   * #buildSelectionDescriptor's.
   * @returns {import('../selection-model.js').RawSelectionDescriptor}
   */
  feedSelection() {
    const ed = /** @type {any} */ (this.editorPane)
    if (!ed || !ed.state) {
      return {
        selectionType: 'none', caret: null, range: null, selectedText: null,
        blockId: null, blockIds: [], blockKind: null, ref: null, blockCursor: null,
        target: { kind: 'document', ref: 'doc', range: null, label: 'Document' },
      }
    }
    const T = this.#T
    const state = ed.state
    const sel = state.selection

    // The EFFECTIVE range: block-chrome's authoritative range, falling back to
    // the live PM selection.
    let er = (T && getBlockSelectionRange)
      ? getBlockSelectionRange(ed.view)
      : { from: sel.from, to: sel.to, active: !sel.empty, isBlockRange: false, isNodeSelection: !!sel.node }

    // A highlight inside a contentEditable=false region leaves PM's selection
    // elsewhere, so re-target onto the block it actually lives in.
    const domSel = (typeof window !== 'undefined' && window.getSelection) ? window.getSelection() : null
    let domSelText = null
    if (domSel && !domSel.isCollapsed && domSel.toString && domSel.toString().trim() && T) {
      const blockDescs = this.#topBlockDescriptors(ed)
      const retarget = BlockSelection.blockRange(domSel, er, blockDescs)
      if (retarget) {
        er = { from: retarget.from, to: retarget.to, active: true, isBlockRange: false, isNodeSelection: false }
        domSelText = domSel.toString()
      }
    }

    const raw = this.#buildSelectionDescriptor(state.doc, sel, er, T, domSelText)
    // The DOM read the pure PM core must NOT do: focus inside a block's inner
    // editor merges its OWN cursor as the opaque blockCursor.
    raw.blockCursor = this.#captureBlockCursor()
    // The marks this surface is DRAWING under that same range. They live in the
    // plugin, not in the document, so they are read here rather than off the doc
    // the pure core walks.
    raw.textMarks = this.#textMarksAt(state, er.from, er.to)
    return raw
  }

  /**
   * Every mark this surface draws as a decoration under `[from, to]`, each
   * stamped with the feature that drew it; a consumer decides which of them are
   * its business.
   * @param {any} state a ProseMirror editor state
   * @param {number} from @param {number} to
   * @returns {Array<Record<string, any>>}
   */
  #textMarksAt(state, from, to) {
    return this.#spell ? this.#spell.marksAt(state, from, to) : []
  }

  /**
   * DORMANT SEAM: captures a block's inner cursor only when focus sits in a
   * `.sieve-block__edit` form control. No shipped block is built that way — code,
   * diagram and log edit via a PM contentDOM — so this returns null in practice.
   * Kept as the extension point for a future non-PM inner editor.
   * @returns {object|null}
   */
  #captureBlockCursor() {
    const ae = document.activeElement
    if (ae && ae.classList && ae.classList.contains('sieve-block__edit')) {
      const host = ae.closest ? ae.closest('[data-id]') : null
      if (host) {
        const hook = /** @type {any} */ (host).__sieveFocus
        return (hook && typeof hook.capture === 'function')
          ? hook.capture()
          : { start: /** @type {any} */ (ae).selectionStart, end: /** @type {any} */ (ae).selectionEnd }
      }
    }
    return null
  }

  /**
   * @override
   * Captures current selection range/caret as view state for tab preservation.
   * @returns {{caret: number, range: {from: number, to: number}, selection: {from: number, to: number}}|null}
   */
  viewState() {
    const ed = /** @type {any} */ (this.editorPane)
    if (!ed || !ed.state || !ed.state.selection) return null
    const { from, to } = ed.state.selection
    return { caret: from, range: { from, to }, selection: { from, to } }
  }

  /**
   * Restores focus/selection coordinate onto the surface. A coordinate
   * carrying a blockCursor restores INSIDE that block; otherwise the DOCUMENT
   * caret/range is re-resolved against the current doc size.
   * @param {Partial<import('../selection-model.js').SelectionContext>|null} ctx
   */
  applyPosition(ctx) {
    // (a) block-inner cursor.
    if (ctx && ctx.blockId && ctx.blockCursor != null) {
      const host = document.querySelector('[data-id="' + ctx.blockId + '"]')
      if (host) {
        const hook = /** @type {any} */ (host).__sieveFocus
        if (hook && typeof hook.restore === 'function') { hook.restore(ctx.blockCursor); return }
        const ta = /** @type {any} */ (host.querySelector('.sieve-block__edit'))
        if (ta) {
          ta.focus()
          const tk = /** @type {any} */ (ctx.blockCursor) || {}
          const len = ta.value.length
          const s = Math.min(tk.start || 0, len)
          const e = Math.min(tk.end != null ? tk.end : s, len)
          try { ta.selectionStart = s; ta.selectionEnd = e } catch (_) {}
          return
        }
      }
      // block/textarea gone → fall through to the doc caret.
    }
    // (b) doc caret/range re-resolved against the CURRENT doc: a captured Selection
    // is bound to its doc instance and would throw if anything edited in between.
    const ed = /** @type {any} */ (this.editorPane)
    if (ed) {
      if (ed.view && typeof ed.view.focus === 'function') ed.view.focus()
      const size = ed.state.doc.content.size
      const c = (ctx && ctx.range)
        ? ctx.range
        : { from: (ctx && ctx.caret != null) ? ctx.caret : (ctx && /** @type {any} */ (ctx).from != null ? /** @type {any} */ (ctx).from : null),
            to: (ctx && ctx.caret != null) ? ctx.caret : (ctx && /** @type {any} */ (ctx).to != null ? /** @type {any} */ (ctx).to : null) }
      const from = Math.min(c.from != null ? c.from : 0, size)
      const to = Math.min(c.to != null ? c.to : from, size)
      try { ed.commands.setTextSelection({ from: from, to: to }) } catch (_) {}
    }
  }

  /**
   * @override
   * @param {{scroll?: number, fresh?: boolean, last?: unknown}} [info]
   */
  activated({ scroll = 0, fresh = true, last = null } = {}) {
    const ed = /** @type {any} */ (this.editorPane)
    if (!ed) return
    if (!fresh && last) {
      const raw = /** @type {any} */ (last.selection || last)
      const ctx = (raw && raw.caret != null)
        ? raw
        : { caret: raw?.from ?? raw?.caret ?? null, range: (raw?.from != null && raw?.to != null) ? { from: raw.from, to: raw.to } : raw?.range ?? null }
      this.applyPosition(ctx)
      this.applyScroll(scroll)
      return
    }
    if (scroll > 0) {
      const scroller = this.#resolveScroller()
      requestAnimationFrame(() => {
        requestAnimationFrame(() => {
          if (this.editorPane !== ed) return
          if (scroller) scroller.scrollTop = scroll
          const rect = (scroller && scroller.getBoundingClientRect)
            ? scroller.getBoundingClientRect()
            : (ed.view && ed.view.dom && ed.view.dom.getBoundingClientRect ? ed.view.dom.getBoundingClientRect() : null)
          const coords = { left: (rect ? rect.left : 0) + 1, top: (rect ? rect.top : 0) + 1 }
          const hit = (ed.view && typeof ed.view.posAtCoords === 'function')
            ? ed.view.posAtCoords(coords)
            : null
          const size = ed.state.doc.content.size
          const pos = Math.min(Math.max(0, (hit && typeof hit.pos === 'number') ? hit.pos : 0), size)
          try { ed.commands.setTextSelection({ from: pos, to: pos }) } catch (_) {}
          if (ed.view && typeof ed.view.focus === 'function') ed.view.focus({ preventScroll: true })
        })
      })
      return
    }
    this.applyScroll(0)
    try { ed.commands.setTextSelection({ from: 0, to: 0 }) } catch (_) {}
    if (ed.view && typeof ed.view.focus === 'function') ed.view.focus()
  }

  /** Ordered top-level sieve-block descriptors — the read-only-region fold input.
   *  Only sieve nodes hold a region PM cannot track.
   *  @param {any} ed @returns {Array<{from:number,to:number,dom:any}>} */
  #topBlockDescriptors(ed) {
    const out = []
    const view = ed.view
    ed.state.doc.forEach((node, offset) => {
      if (String(node.type.name).indexOf('sieve-') === 0) {
        out.push({ from: offset, to: offset + node.nodeSize, dom: view && view.nodeDOM ? view.nodeDOM(offset) : null })
      }
    })
    return out
  }

  /**
   * Build the full PLAIN raw descriptor from a live PM — the ONE place PM is read
   * into a descriptor, and no PM node ever escapes.
   *
   * Classification: single NodeSelection → 'block'; block-range or dom-fold →
   * 'range'; collapsed → 'caret'; else non-empty text → 'range'.
   *
   * @param {any} doc              the PM doc
   * @param {any} sel              the PM selection (state.selection)
   * @param {{from:number,to:number,active:boolean,isBlockRange?:boolean,isNodeSelection?:boolean}} er  the effective range (surface-computed)
   * @param {any} T                truthy gate: enables the rich getSieveBlockLabel path (#labelFor)
   * @param {string|null} [domSelText]  read-only-region DOM highlight text, or null
   * @returns {import('../selection-model.js').RawSelectionDescriptor}
   */
  #buildSelectionDescriptor(doc, sel, er, T, domSelText = null) {
    let selectionType
    if (er.isNodeSelection && !er.isBlockRange) selectionType = 'block'
    else if (er.isBlockRange) selectionType = 'range'
    else if (domSelText !== null) selectionType = 'range'
    else if (er.from === er.to) selectionType = 'caret'
    else selectionType = 'range'

    const span = this.#blocksInRange(doc, er.from, er.to)
    const primary = this.#primaryBlock(doc, sel, span)

    let selectedText = null
    // ' ' as the node separator: this reading is a one-line label, not clipboard text.
    if (selectionType === 'range') selectedText = BlockSelection.selectedText(doc, er, domSelText, ' ')

    const primaryId = this.#nodeBlockId(primary)
    // A COLLAPSED caret spans exactly ONE block — its primary. A RANGE keeps the
    // full multi-block overlap span.
    const blockIds = (selectionType === 'caret')
      ? (primaryId ? [primaryId] : [])
      : span.map((b) => b.id).filter(Boolean)

    const blockKind = this.#nodeBlockKind(primary)
    const range = { from: er.from, to: er.to }
    const label = this.#labelFor(primary, selectionType, blockKind, selectedText, T)
    const target = this.#resolveTarget(selectionType, blockKind, primaryId, blockIds, range, label)

    return {
      selectionType: selectionType,
      caret: sel.head,
      range: range,
      selectedText: selectedText,
      blockId: primaryId,
      blockIds: blockIds,
      blockKind: blockKind,
      ref: this.#nodeRef(primary),
      target: target,
    }
  }

  /**
   * The resolved AI `target` — four ordered cases, from PLAIN values:
   *   (a) NodeSelection of a UNIT (proseGroup excluded) → block by id
   *   (b) text selection OR node-selected proseGroup → selection + ref chain
   *   (c) bare caret in a UNIT → block by id
   *   (d) bare caret in flowing text / none → document
   * @param {'none'|'caret'|'range'|'block'} selectionType
   * @param {string|null} blockKind
   * @param {string|null} blockId
   * @param {string[]} blockIds
   * @param {{from:number,to:number}|null} range
   * @param {string} label
   * @returns {{kind:'block'|'selection'|'document', ref:string, range:{from:number,to:number}|null, label:string}}
   */
  #resolveTarget(selectionType, blockKind, blockId, blockIds, range, label) {
    // (a) NodeSelection of a UNIT block.
    if (selectionType === 'block' && blockKind !== 'proseGroup') {
      return { kind: 'block', ref: blockId || 'doc', range: range, label: label }
    }
    // (b) non-empty text selection OR node-selected proseGroup → ref chain.
    if (selectionType === 'range' || (selectionType === 'block' && blockKind === 'proseGroup')) {
      const ref = (blockIds && blockIds.length) ? blockIds.join(',') : (blockId || 'doc')
      return { kind: 'selection', ref: ref, range: range, label: label }
    }
    // (c) bare caret in a UNIT.
    if (selectionType === 'caret' && !this.#isFlowingText(blockKind)) {
      return { kind: 'block', ref: blockId || 'doc', range: range, label: label }
    }
    // (d) bare caret in flowing text / none → the document.
    return { kind: 'document', ref: 'doc', range: null, label: label }
  }

  /**
   * The PRIMARY block node: a NodeSelection targets its own node; otherwise the
   * block at the selection HEAD, when that block is inside the spanned range.
   * When the effective range was re-targeted the head block is NOT in the span,
   * so fall to the FIRST block the range spans.
   *
   * DOC-LEVEL GAP (a collapsed caret between top-level nodes): prefer the
   * ADJACENT non-flowing UNIT, so a caret in the gap after an hr targets that
   * unit rather than a flowing paragraph.
   * @param {any} doc @param {any} sel @param {any} span
   * @returns {any|null}
   */
  #primaryBlock(doc, sel, span) {
    if (sel.node) return sel.node
    const spanNodes = span.map((b) => b.node)
    let head = null
    const $from = sel.$from
    if ($from && $from.depth >= 1) head = $from.node(1)
    else if ($from && doc.childCount) {
      // Doc-level gap: prefer the adjacent non-flowing unit (gap-adjacency).
      const before = $from.nodeBefore
      if (before && !this.#isFlowingText(before.type.name)) return before
      const after = $from.nodeAfter
      if (after && !this.#isFlowingText(after.type.name)) return after
      // No adjacent unit (both flowing / absent) → the index-clamped child.
      const idx = Math.max(0, doc.resolve($from.pos).index(0))
      head = doc.child(Math.min(idx, doc.childCount - 1))
    }
    if (head && spanNodes.indexOf(head) >= 0) return head
    return span.length ? span[0].node : head
  }

  /** Every top-level block whose extent overlaps `[from,to]`, in document order.
   *  A collapsed caret still lands in exactly the block it sits in.
   *  @param {any} doc @param {number} from @param {number} to
   *  @returns {Array<{node:any,id:string|null}>} */
  #blocksInRange(doc, from, to) {
    const out = []
    doc.forEach((node, offset) => {
      const nodeFrom = offset
      const nodeTo = offset + node.nodeSize
      const overlaps = (from === to)
        ? (from >= nodeFrom && from <= nodeTo)
        : (from < nodeTo && to > nodeFrom)
      if (overlaps) out.push({ node, id: this.#nodeBlockId(node) })
    })
    return out
  }

  /** @param {any} node @returns {string|null} the block's durable id, or null */
  #nodeBlockId(node) {
    const id = node && node.attrs && node.attrs.id
    return id || null
  }

  /** The block kind as a PLAIN string: a sieve-* node carries `attrs.kind`, a
   *  native prose node is its PM type name.
   *  @param {any} node @returns {string|null} */
  #nodeBlockKind(node) {
    if (!node || !node.type) return null
    if (node.attrs && node.attrs.kind) return node.attrs.kind
    return node.type.name || null
  }

  /** @param {any} node @returns {string|null} block ref/anchor (ai-block re-chain) */
  #nodeRef(node) {
    const ref = node && node.attrs && node.attrs.ref
    return ref || null
  }

  /**
   * The friendly display label for the resolved target, ALWAYS populated. The
   * surface holds the PM `primary` node here, so RICH sieve labels (e.g.
   * 'Javascript Code Block') are preserved and must not regress to a bare
   * title-cased kind.
   * @param {any} primary                    the PM node owning the selection (or null)
   * @param {'none'|'caret'|'range'|'block'} selectionType
   * @param {string|null} blockKind
   * @param {string|null} selectedText
   * @param {any} T                          truthy gate: enables the rich getSieveBlockLabel path
   * @returns {string}
   */
  #labelFor(primary, selectionType, blockKind, selectedText, T) {
    // A range, or a node-selected proseGroup (invisible grouping → its passage),
    // is a text selection → a snippet.
    if (selectionType === 'range' ||
        (selectionType === 'block' && blockKind === 'proseGroup')) {
      return this.quoteSnippet(
        selectedText != null ? selectedText : (primary ? primary.textContent : ''))
    }
    // A whole-unit NodeSelection / caret-in-unit → the block's noun.
    if (primary && selectionType !== 'none') {
      const name = primary.type.name
      if (name === 'aiBlock' || name === 'sieve-ai-block') return 'Follow-up'
      if (name.indexOf('sieve-') === 0) {
        return (T && getSieveBlockLabel)
          ? getSieveBlockLabel(primary)
          : this.#titleCase(primary.attrs && primary.attrs.kind)
      }
      if (!this.#isFlowingText(name) && NATIVE_UNIT_LABEL[name]) return NATIVE_UNIT_LABEL[name]
    }
    return 'Document'
  }

  #titleCase(kind) {
    if (!kind) return 'Block'
    return kind.charAt(0).toUpperCase() + kind.slice(1).replace(/-/g, ' ')
  }

  /**
   * The ONE discriminator. A top-level block is flowing text iff it is a
   * paragraph, heading or proseGroup — content a bare caret cannot disambiguate,
   * so it targets the whole document. Every other top-level kind is a discrete
   * UNIT you target as a whole by its id.
   *
   * proseGroup counts as flowing text because it is a backend contrivance: one
   * multi-paragraph prose block under a shared id, visually indistinguishable
   * from individually-minted paragraphs. A bare caret may only target units the
   * user can SEE as units.
   * @param {string|null} kind
   */
  #isFlowingText(kind) {
    return kind === 'paragraph' || kind === 'heading' || kind === 'proseGroup'
  }

  // The surface is told WHAT changed and re-reads each block from the follower
  // model. Who changed it is unsayable.
  //
  // TRACKED-NESS IS NOT UNIFORM, deliberately. An ARRIVAL and a REPLACEMENT are
  // placements of something the user asked for, so they are tracked. A DEPARTURE,
  // an attrs refresh and a reorder are changes nobody here made, and tracking
  // those would mean the user's next Mod+Z undid someone else's work.

  /**
   * @param {{blockIds: ReadonlyArray<string>, orderChanged: boolean, replaced?: ReadonlyArray<string>}} change
   * @param {any} provider the mounted container's provider (reads only, here)
   */
  applyContainerChange(change, provider) {
    const ed = /** @type {any} */ (this.editorPane)
    if (!ed || !provider) return
    // The first cue after a mount IS the bootstrap: it names the whole container
    // and there is no undo history to lose, so it paints everything.
    if (!this.#painted) { this.paintContainer(provider); return }
    this.#applyingContainerChange = true
    try {
      this.#applyChange(change, provider)
    } finally {
      this.#applyingContainerChange = false
    }
  }

  /**
   * @param {{blockIds: ReadonlyArray<string>, orderChanged: boolean, replaced?: ReadonlyArray<string>}} change
   * @param {any} provider
   */
  #applyChange(change, provider) {
    const ed = /** @type {any} */ (this.editorPane)
    const replaced = new Set((change && change.replaced) || [])
    for (const id of (change && change.blockIds) || []) {
      const node = provider.getBlock(id)
      const held = this.#findNodeById(ed, id)
      if (!node) { if (held) this.#removeBlockNode(id); continue }
      if (!WysiwygSurface.#isBody(node)) continue
      if (!held) { this.#placeBlock(node, this.#bodyOrder(provider).indexOf(id)); continue }
      const heldKind = (held.node.attrs && held.node.attrs.kind) || ''
      // A REPLACED block is the host's whole truth for that slot, and a block
      // that changed kind cannot be patched into the one the doc holds. Both
      // are placed, prose included.
      if (replaced.has(id) || (heldKind && heldKind !== node.kind)) { this.#replaceBlockNode(id, node); continue }
      // PROSE THE EDITOR ALREADY HOLDS IS SKIPPED: its text is the lens's own,
      // the one piece of state that legitimately lives ahead of Go. Baseline it
      // instead, so the observer does not re-create a block Go already has.
      if (node.kind === 'prose') { this.#noteServerBlock(id); continue }
      this.#refreshBlockAttrs(id, node.attrs)
    }
    if (change && change.orderChanged) this.#reconcileOrder(this.#bodyOrder(provider))
  }

  /** Paints the WHOLE container from the model — the bootstrap cue, and a genuine
   *  LOAD. One non-undoable transaction, so it WIPES UNDO HISTORY by
   *  construction: never call it for a change.
   *  @param {any} provider */
  paintContainer(provider) {
    const ed = /** @type {any} */ (this.editorPane)
    if (!ed || !provider) return
    const blocks = this.#blocksFromContainer(provider)
    this.#suppressUpdate = true
    try {
      this.#renderBlocksIntoEditor(ed, blocks, { allowEmpty: true })
      this.#seedBlockCache(ed, blocks)
      this.#painted = true
    } catch (err) {
      console.error('[wysiwyg-surface] container paint failed', err)
    } finally {
      this.#suppressUpdate = false
    }
  }

  /** The container's BODY blocks as the pipeline's typed blocks, in order. The
   *  model hands out plain frozen data and the pipeline is block-native; this is
   *  where the two meet.
   *  @param {any} provider @returns {SieveBlock[]} */
  #blocksFromContainer(provider) {
    const out = []
    for (const id of provider.getOrder()) {
      const n = provider.getBlock(id)
      if (n && WysiwygSurface.#isBody(n)) {
        out.push(new SieveBlock(n.kind, Object.assign({}, n.attrs, { id: n.id, kind: n.kind })))
      }
    }
    return out
  }

  /** The ids of the container's body blocks, in container order — the order the
   *  document can actually state, since it holds nothing else.
   *  @param {any} provider @returns {string[]} */
  #bodyOrder(provider) {
    return provider.getOrder().filter((/** @type {string} */ id) =>
      WysiwygSurface.#isBody(provider.getBlock(id)))
  }

  /**
   * Whether a container block is BODY — material a surface paints.
   *
   * A reference declaring a `rel` is a QUESTION ELEMENT wearing its role stamp:
   * it belongs to the question some block IS, not to the text being written, so
   * no surface paints one and the observer never sees it — unless it declares
   * how it is drawn (`displayAs`), which makes it a block of the text like any
   * other. A document's own references carry an empty `rel`, and every other
   * kind is body whatever it holds.
   * @param {{kind: string, attrs?: Record<string, any>}|null} node
   * @returns {boolean}
   */
  static #isBody(node) {
    if (!node) return false
    const attrs = node.attrs || {}
    return !(node.kind === 'reference' && !!attrs.rel && !attrs.displayAs)
  }

  /** The first node carrying this id, at any depth, or null.
   *  @param {any} ed @param {string} id @returns {{pos: number, node: any}|null} */
  #findNodeById(ed, id) {
    if (!id) return null
    let hit = null
    ed.state.doc.descendants(function (node, pos) {
      if (hit) return false
      if (node.attrs && node.attrs.id === id) { hit = { pos: pos, node: node }; return false }
    })
    return hit
  }

  /** Places a block the container holds but this doc does not, at the position
   *  it occupies among the container's body blocks — a TRACKED transaction, so
   *  it is one undoable step, which also consumes the anchor a paste of this
   *  block left waiting.
   *  @param {{id: string, kind: string, attrs: Record<string, any>}} node
   *  @param {number} index the block's position in the container's body order */
  #placeBlock(node, index) {
    var self = this
    var ed = /** @type {any} */ (this.editorPane)
    if (!ed) return
    var kind = node.kind || 'code'
    var blk = new SieveBlock(kind, Object.assign({}, node.attrs, { id: node.id, kind: kind }))
    var content = this.#blockToNodes(ed, blk).map(function (n) { return n.toJSON() })
    if (!content.length) return

    // The index counts the container's body blocks, the ones this doc holds; a negative index appends.
    var at = index >= 0 ? this.#docPosForBlockIndex(ed, index) : ed.state.doc.content.size
    var anchor = this.#pendingAnchors.get(node.id) || null
    this.#pendingAnchors.delete(node.id)
    ed.chain().insertContentAt(at, content)
      .command(function (/** @type {any} */ ctx) { self.#host.consumeInsertAnchor(anchor, ctx.tr); return true })
      .run()
    if (anchor) this.flushPending()

    // A server-authored block is authoritative — baseline it so the observer
    // never re-creates it (prose especially, which it otherwise owns).
    this.#noteServerBlock(node.id)

    if (!node.attrs.source && (kind === 'code' || kind === 'diagram')) {
      setTimeout(function () {
        var focusEl = document.querySelector('[data-id="' + node.id + '"] .sieve-block__edit')
        if (focusEl) /** @type {HTMLElement} */ (focusEl).focus()
      }, 50)
    } else if (kind !== 'ai-block') {
      // Return focus with the caret AFTER the new block so the user can keep
      // typing. code/diagram focus their own edit surface; AI answers never do.
      setTimeout(function () {
        var e2 = /** @type {any} */ (self.editorPane)
        if (!e2) return
        var doc = e2.state.doc
        var idxAfter = blockIndexAfter(doc, node.id)
        if (idxAfter < 0) { e2.commands.focus(); return }
        var pos = docPosForBlockIndex(doc, idxAfter)
        e2.chain().focus().setTextSelection(Math.min(pos, e2.state.doc.content.size)).run()
      }, 60)
    }

    this.#scrollTo(node.id)
  }

  /** Places the host's block over the one the doc holds for that id — a
   *  transform, or a text rewrite Go executed. Tracked: insertContentAt(range, …)
   *  is undoable, and the observer propagates an undo to the backend — one that
   *  puts back another kind as a replace-block.
   *  @param {string} id @param {{id: string, kind: string, attrs: Record<string, any>}} node */
  #replaceBlockNode(id, node) {
    var ed = /** @type {any} */ (this.editorPane)
    if (!ed) return
    var held = this.#findNodeById(ed, id)
    if (!held) return
    var kind = node.kind || 'prose'
    var blk = new SieveBlock(kind, Object.assign({}, node.attrs, { id: node.id, kind: kind }))
    var content = this.#blockToNodes(ed, blk).map(function (n) { return n.toJSON() })
    if (!content.length) return
    ed.commands.insertContentAt({ from: held.pos, to: held.pos + held.node.nodeSize }, content) // tracked → undoable
    this.#noteServerBlock(node.id)
    this.#scrollTo(node.id)
  }

  /** A block left the container. UNTRACKED: nobody here made this edit, and a
   *  tracked delete would put someone else's change atop the user's undo stack.
   *  @param {string} id */
  #removeBlockNode(id) {
    var ed = /** @type {any} */ (this.editorPane)
    if (!ed) return
    var held = this.#findNodeById(ed, id)
    if (!held) return
    // A remove cue names a TOP-LEVEL block. A nested NATIVE PROSE match is a
    // stale leftover id on a node something wrapped (identity strips it on the
    // next pass), never the container's block — deleting it would tear content
    // out of a blockquote or list the user is inside. A nested sieve-* match
    // stays deletable: a container kind's children are genuinely addressed.
    if (isNativeProseNodeName(held.node.type.name) && ed.state.doc.resolve(held.pos).depth > 0) return
    var tr = ed.state.tr.delete(held.pos, held.pos + held.node.nodeSize)
    tr.setMeta('addToHistory', false)
    ed.view.dispatch(tr)
    if (this.#blockContentCache) delete this.#blockContentCache[id]
  }

  /** A block's attrs changed. Untracked, for the same reason a departure is.
   *  @param {string} id @param {Record<string, any>} attrs */
  #refreshBlockAttrs(id, attrs) {
    var ed = /** @type {any} */ (this.editorPane)
    if (!ed) return
    var parsed = attrs || {}

    ed.commands.command(function (commandProps) {
      var tr = commandProps.tr
      commandProps.state.doc.descendants(function (node, pos) {
        // Match any sieve-* node by id (the container's data says nothing about
        // which PM node type renders it).
        if (node.type.name.startsWith('sieve-') && node.attrs.id === id) {
          var nextAttrs = Object.assign({}, node.attrs, {
            status:          parsed.status   || node.attrs.status,
          })
          Object.keys(parsed).forEach(function (k) {
            // Apply only keys already in the schema. `kind` is refused alongside
            // id/status: BASE_ATTRS declares it on EVERY sieve-* node, so a
            // processor attrs bag carrying one would silently retype the node the
            // moment a job completed. Kind changes by replacement only.
            if (k !== 'id' && k !== 'status' && k !== 'kind' && (k in node.attrs)) {
              nextAttrs[k] = parsed[k]
            }
          })
          try {
            tr.setNodeMarkup(pos, null, nextAttrs)
            tr.setMeta('addToHistory', false)
          } catch (err) {
            console.error('[wysiwyg-surface] setNodeMarkup failed:', err, nextAttrs)
          }
          return false
        }
      })
      return true
    })
  }

  /**
   * Re-orders the doc's top-level blocks to match the container's order.
   *
   * ONLY when the doc holds exactly the container's blocks: while a node is still
   * pending the two lists describe different things, and reordering against a
   * list missing an id would move a block past something the container cannot
   * see. Leaving it alone is safe — the next cue after the sets agree reorders.
   *
   * THE CARET SURVIVES. The permute is a whole-doc replace, which maps every
   * position to a boundary, so the selection is read BLOCK-RELATIVELY first and
   * put back against the permuted doc in the same transaction. It does NOT
   * scroll: nobody in this editor asked for this change, and a restore that bumped
   * the transaction's scroll counter would move the viewport under a reader.
   * @param {ReadonlyArray<string>} order
   */
  #reconcileOrder(order) {
    var ed = /** @type {any} */ (this.editorPane)
    if (!ed) return
    var doc = ed.state.doc
    var held = []
    var trailing = []
    var byId = new Map()
    doc.forEach(function (child) {
      var id = child.attrs && child.attrs.id
      if (id) { held.push(id); byId.set(id, child) } else { trailing.push(child) }
    })
    if (held.length !== order.length) return
    for (var i = 0; i < order.length; i++) if (!byId.has(order[i])) return
    var same = true
    for (var j = 0; j < order.length; j++) if (held[j] !== order[j]) { same = false; break }
    if (same) return

    var selection = ed.state.selection
    var anchor = blockOffsetOf(doc, selection.anchor)
    var head = blockOffsetOf(doc, selection.head)
    var nodes = order.map(function (id) { return byId.get(id) }).concat(trailing)
    var tr = ed.state.tr.replaceWith(0, doc.content.size, nodes)
    this.#restoreSelection(tr, anchor, head)
    tr.setMeta('addToHistory', false)
    ed.view.dispatch(tr)
    this.#blockOrderCache = order.slice()
  }

  /**
   * Puts a block-relative selection reading back on `tr`'s own doc, so the permute
   * and the restore are ONE transaction and the caret never visibly moves.
   *
   * Left alone — PM's mapped selection stands — when either end named no block: a
   * caret in the id-less trailing paragraph, or in a block the permute did not
   * carry. There is nothing to compute from in either case, and a guess is worse
   * than PM's.
   * @param {any} tr
   * @param {{id: string, offset: number}|null} anchor
   * @param {{id: string, offset: number}|null} head
   */
  #restoreSelection(tr, anchor, head) {
    if (!anchor || !head) return
    var anchorPos = posForBlockOffset(tr.doc, anchor)
    var headPos = posForBlockOffset(tr.doc, head)
    if (anchorPos < 0 || headPos < 0) return
    try {
      // `between` resolves both ends to positions the schema actually accepts, so
      // an offset landing on an atom or a node boundary degrades to the nearest
      // valid selection instead of throwing mid-dispatch.
      tr.setSelection(this.#T.TextSelection.between(tr.doc.resolve(anchorPos), tr.doc.resolve(headPos)))
    } catch (err) {
      console.warn('[wysiwyg-surface] could not restore the caret across a reorder', err)
    }
  }

  /** Brings a block into view. An async answer carries no focus, so it can land
   *  below the fold; deferred so the NodeView has rendered, 'nearest' so it does
   *  not jump when already visible, and vertically only so an arrival never
   *  moves the text the reader is looking at sideways.
   *  @param {string} id */
  #scrollTo(id) {
    if (!id) return
    setTimeout(function () {
      VerticalScroll.into(document.querySelector('[data-id="' + id + '"]'), 'nearest')
    }, 60)
  }

  /**
   * Renders ONE SieveBlock to its ProseMirror node(s) — the single place that
   * knows how a block becomes editor nodes, shared by the whole-document load and
   * the per-block render-back so a block renders identically however it arrives.
   * Parsed in ISOLATION, so a block the schema rejects is logged and skipped.
   * @param {any} editorPane @param {import('../../../contract/sieve-block.js').SieveBlock} b @returns {any[]}
   */
  #blockToNodes(editorPane, b) {
    var T = this.#T
    // tiptap-markdown's parse, not markdown-it's bare render: parse also runs every
    // extension's setup and updateDOM hooks, which is how a task list is told apart
    // from a bullet list.
    var mdRender = function (t) { return editorPane.storage.markdown.parser.parse(t) }
    var PMDP = T.ProseMirrorDOMParser || T.DOMParser
    var parser = PMDP.fromSchema(editorPane.state.schema)
    var bhtml = buildBlocksHTML([b], mdRender)
    var out = []
    try {
      var tmp = document.createElement('div')
      tmp.innerHTML = (bhtml || '').trim()
      if (b.kind === 'prose') {
        // proseBlockNodes stamps the block id: one node → that node; >1 → one
        // proseGroup.
        var produced = proseBlockNodes(parser.parse(tmp).content, b.id || '', editorPane.state.schema)
        if (!produced.length) console.error('[editor] prose block (' + (b.id || '') + ') produced no node from:\n' + (bhtml || '').trim().slice(0, 200))
        produced.forEach(function (n) { out.push(n) })
      } else {
        // Structured: take ONLY the sieve-<kind> node, ignoring stray parse output.
        var want = 'sieve-' + b.kind
        parser.parse(tmp).content.forEach(function (n) { if (n.type.name === want) out.push(n) })
        if (!out.length) console.error('[editor] block (' + b.kind + ' ' + (b.id || '') + ') produced no ' + want + ' node from:\n' + (bhtml || '').trim().slice(0, 200))
      }
    } catch (e) {
      console.error('[editor] block (' + b.kind + ' ' + (b.id || '') + ') failed to render:', e, '\n--- HTML ---\n' + bhtml)
    }
    return out
  }

  /**
   * Replaces the whole document with the block list, in one non-undoable
   * transaction. opts.allowEmpty: a genuinely-empty block list clears the editor
   * to one empty paragraph instead of keeping stale content. Set only by
   * paintContainer.
   * @param {any} editorPane @param {import('../../../contract/sieve-block.js').SieveBlock[]} blocks @param {{allowEmpty?: boolean}} [opts]
   */
  #renderBlocksIntoEditor(editorPane, blocks, opts) {
    var self = this
    var T = this.#T
    var nodes = []
    ;(blocks || []).forEach(function (b) {
      self.#blockToNodes(editorPane, b).forEach(function (n) { nodes.push(n) })
    })
    var replacement = reloadReplacement(nodes, opts || {}, editorPane.state.schema)
    if (replacement === null) return // keep existing content (transient empty)
    var tr = editorPane.state.tr
    tr.replaceWith(0, editorPane.state.doc.content.size, replacement)
    tr.setMeta('addToHistory', false)
    // The whole-doc replace maps the prior selection to the END of the new
    // content; a load is not an edit, so park the caret at the doc start IN THE
    // SAME transaction. PM's view DEFAULTS to preserving the scroller's prior
    // offset unless the transaction's scrollToSelection counter advanced, so an
    // unadorned replace carries the PREVIOUS document's scroll into this one.
    // `scrollIntoView()` bumps that counter. Never assign scrollTop after the
    // fact: that races PM's own restore rather than replacing it.
    try {
      tr.setSelection(T.TextSelection.atStart(tr.doc))
      tr.scrollIntoView()
    } catch (_) {}
    editorPane.view.dispatch(tr)
  }

  /**
   * Serialize one top-level block to the (id, kind, content) the sync diff needs.
   * A structured sieve block's `content` is a change-SIGNATURE only, never emitted
   * as an op: the JSON of its attrs, which changes iff its persistent state does.
   * Its `attrs` are its payload as a create-block or replace-block states it:
   * every attr the node holds a value for, less `kind`, which the op names itself.
   * Every other top-level node is a prose block, whose content is its CLEAN
   * markdown — native nodes never embed markers, and Go re-wraps on save.
   * @param {any} ed @param {any} node
   */
  #topBlockTriple(ed, node) {
    var name = node.type.name
    if (name.indexOf('sieve-') === 0) {
      var all = sieveBlockAttrs(node)
      var attrs = {}
      for (var k in all) if (k !== 'kind' && all[k] !== null) attrs[k] = all[k]
      return { id: node.attrs.id || '', kind: node.attrs.kind || name, content: JSON.stringify(all), attrs: attrs }
    }
    var content = (serializeNode(ed, node) || '').trim()
    return { id: node.attrs.id || '', kind: 'prose', content: content }
  }

  /** @param {any} ed @returns {any[]|null} */
  #collectTopBlocks(ed) {
    var out = []
    var doc = ed.state.doc
    for (var i = 0; i < doc.childCount; i++) {
      var t = this.#topBlockTriple(ed, doc.child(i))
      if (!t) return null
      out.push(t)
    }
    return out
  }

  /**
   * Seed the sync baseline from GO's view, NOT the editor, so a block PM created
   * client-side is absent from it and the first sync emits a create-block.
   * Seeding from the editor would hide such a block from Go forever, its
   * update-block failing "block not found".
   * @param {any} editorPane @param {Array<any>|null} serverBlocks
   */
  #seedBlockCache(editorPane, serverBlocks) {
    // The structured signature is the JSON of the RENDERED node's attrs. The
    // SERVER block's would stringify differently and phantom-flag a change on the
    // first diff, so read it straight off the just-rendered editor.
    var structuredSig = {}
    this.#collectTopBlocks(editorPane).forEach(function (t) {
      if (t.kind !== 'prose' && t.id) structuredSig[t.id] = t.content
    })
    var triples = (serverBlocks || []).map(function (b) {
      return {
        id: b.id,
        kind: b.kind,
        content: b.kind === 'prose' ? proseContent(b) : (structuredSig[b.id] || ''),
      }
    })
    // Includes EVERY id'd server block, even an empty one, so the first edit to a
    // loaded block is an update-block and never a duplicate create.
    this.#blockContentCache = seedBaseline
      ? seedBaseline(triples)
      : {}
    this.#blockOrderCache = triples.filter(function (t) { return !!t.id }).map(function (t) { return t.id })
  }

  /**
   * The debounced domain submit: granular block-ops only, with NO whole-document
   * fallback. It NEVER mutates the document — pure read + submit.
   * @param {any} ed
   */
  #syncDocument(ed) {
    var curr = this.#collectTopBlocks(ed)
    if (!curr || !computeBlockSync) return
    var r = computeBlockSync(curr, this.#blockContentCache)
    this.#blockContentCache = r.next
    // Order rides LAST: it installs the COMPLETE order, so it must land after
    // this tick's creates and deletes have moved the server's set.
    var o = computeOrderOp(curr, this.#blockOrderCache, r.ops)
    this.#blockOrderCache = o.next
    var ops = o.op ? r.ops.concat([o.op]) : r.ops
    if (ops.length) this.#submitOps(ops, curr)
  }

  /**
   * The ONE place the observer's op batch becomes the host editor's ApplyOp
   * calls, on the provider's container. Emission order is preserved, so the
   * container sees the tick's creates before its order statement. A create-block
   * block NAMES ITSELF: the id minted at birth rides in `attrs.id`, and the
   * anchor is the block it follows — never an index. An update is sent under
   * the kind the model holds. An order may name only what this surface paints,
   * so it is merged into the model's whole order first (`mergeOrder`); one
   * naming a block the model does not hold is dropped, and one that changes
   * nothing is not sent. A surface whose host edits no blocks drops the batch.
   * @param {any[]} ops @param {any[]} curr the top-level blocks this batch was diffed from
   */
  #submitOps(ops, curr) {
    var provider = this.#host.provider
    var editor = this.#host.lensHost && this.#host.lensHost.editor
    if (!provider || !editor || typeof editor.ApplyOp !== 'function') return
    var uuid = provider.getUuid()
    for (var i = 0; i < ops.length; i++) {
      var op = ops[i]
      /** @type {Record<string, any>|null} */
      var sent = null
      if (op.type === OpType.OpCreateBlock) {
        sent = Object.assign({ type: op.type, blockId: op.blockId, kind: op.kind, attrs: Object.assign({}, op.attrs, { id: op.blockId }) },
          EditorCall.anchor(this.#anchorBefore(curr, op.index)))
      } else if (op.type === OpType.OpUpdateBlock) {
        var held = provider.getBlock(op.blockId)
        sent = { type: op.type, blockId: op.blockId, kind: held ? held.kind : op.kind, attrs: op.attrs || {} }
      } else if (op.type === OpType.OpReplaceBlock) {
        sent = { type: op.type, blockId: op.blockId, kind: op.kind, attrs: op.attrs || {} }
      } else if (op.type === OpType.OpDeleteBlock) {
        sent = { type: op.type, blockId: op.blockId }
      } else if (op.type === OpType.OpSetOrder) {
        var statement = provider.mergeOrder(op.order)
        if (!statement.held) {
          console.warn('[wysiwyg-surface] an order naming a block the container does not hold, dropped', Array.from(op.order || []).join(','))
        } else if (statement.order) {
          sent = { type: op.type, blockId: '', order: statement.order }
        }
      }
      if (sent) EditorCall.settle(editor.ApplyOp(uuid, /** @type {any} */ (sent)), sent.type + ' of ' + (sent.blockId || uuid))
    }
  }

  /** The block a new child at document index `index` should follow. Walks BACK
   *  past anything with no id, and answers `null` at the front — a real place, and
   *  a different statement from "wherever".
   *  @param {any[]} curr @param {number} index @returns {string|null} */
  #anchorBefore(curr, index) {
    for (var i = Math.min(index, (curr || []).length) - 1; i >= 0; i--) {
      if (curr[i] && curr[i].id) return curr[i].id
    }
    return null
  }

  /** Baseline a server-created block so the thin observer sees it as
   *  already-present and never re-creates it. Derived from the rendered node so
   *  its signature matches topBlockTriple exactly.
   *  @param {string} id */
  #noteServerBlock(id) {
    var ed = /** @type {any} */ (this.editorPane)
    if (!this.#blockContentCache || !id || !ed) return
    var found = null
    ed.state.doc.forEach(function (node) {
      if (!found && node.attrs && node.attrs.id === id) found = node
    })
    if (!found) return
    var seed = seedBaseline ? seedBaseline([this.#topBlockTriple(ed, found)]) : null
    if (seed) for (var k in seed) this.#blockContentCache[k] = seed[k]
  }

  /** Maps a top-level BLOCK index (Go's tree position) to the editor doc position
   *  before that node, so a render-back lands where Go put it.
   *  @param {any} editorPane @param {number} idx */
  #docPosForBlockIndex(editorPane, idx) {
    return docPosForBlockIndex(editorPane.state.doc, idx)
  }
}
