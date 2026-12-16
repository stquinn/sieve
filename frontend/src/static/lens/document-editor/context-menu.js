// @ts-check
// EditorContextMenu — what a right-click in an editor's pane offers: spelling,
// the clipboard, the link, the table and the fence the caret is in, the inserts
// and asks the mount allows, and the conversions Go offers for what was
// clicked. It reaches only the pane and the lens mounted over it
// (`pane.sieveHost`); the workspace's own verbs are handed to it.
import { applyTargetHighlight } from '../extensions.js'
import { NodeViewRegistry, extractionItems } from './surfaces/sieve-block-extension.js'
import { enclosingBlockId } from './surfaces/block-position.js'
import { TableGrid } from './surfaces/table-grid.js'
import { ProseLink } from './surfaces/prose-link.js'
import { WysiwygSurface } from './surfaces/wysiwyg-surface.js'
import { CodeFormatAction } from './surfaces/code-format-action.js'
import { SPELL_FEATURE } from './surfaces/spell-decoration.js'
import { listRegisteredLanguages } from '../../renderers/highlighting.js'
import { selectNextScope } from './interaction-policy.js'

/** @typedef {import('../../renderers/context-menu.js').MenuItem} MenuItem */
/** @typedef {import('../../renderers/context-menu.js').MenuOffer} MenuOffer */

/**
 * The workspace's spelling verbs: a word ignored or learned is accepted in every
 * open document, so neither is the lens's.
 * @typedef {{ignore: (word: string) => void, learn: (word: string) => void}} SpellingVerbs
 */

/**
 * What a menu offers a macro: no text to complete into, and blocks made through
 * the lens the menu was raised over.
 */
class MenuMacroHost {
  /** @param {any} lens */
  constructor(lens) { this.lens = lens }

  replaceRange() {}

  /** @param {string} kind @param {Record<string, any>} attrs */
  createBlock(kind, attrs) { if (this.lens) this.lens.createBlock(kind, attrs) }

  /** A menu host over `lens`, as the trigger host a macro is run with: a macro
   *  run from a menu reaches only replaceRange and createBlock.
   *  @param {any} lens @returns {import('../../shell/trigger-host.js').TriggerHost} */
  static over(lens) { return /** @type {any} */ (new MenuMacroHost(lens)) }
}

export class EditorContextMenu {
  /** A menu pick reached by no token is handed an empty one: clearing it writes nothing.
   *  @type {import('../../shell/trigger-providers.js').TriggerToken} */
  static #NO_TOKEN = /** @type {any} */ (Object.freeze({ start: 0, end: 0, prefix: '' }))

  /** How many of a mark's corrections stand in the menu; the rest hang in a flyout. */
  static #SPELLING_OFFERS = 3

  /** The node types a right-click may name as the thing it is about.
   *  @type {Readonly<Record<string, boolean>>} */
  static #TARGETS = Object.freeze({ 'sieve-smart-image': true, 'sieve-ink-page': true, codeBlock: true, image: true, table: true })

  /** @type {SpellingVerbs|null} */ #spelling
  /** @type {Record<string, string>} */ #icons

  /**
   * @param {SpellingVerbs|null} spelling the workspace's spelling verbs; null offers neither
   * @param {Record<string, string>} icons the app's icons by name
   */
  constructor(spelling, icons) {
    this.#spelling = spelling
    this.#icons = icons
  }

  /**
   * Has `menu` answer every `editor` context, `{type: 'editor', editor: pane}`.
   * @param {import('../../renderers/context-menu.js').ContextMenu} menu @returns {this}
   */
  register(menu) {
    menu.register('editor', (context, x, y) => this.build(context.editor, x, y))
    return this
  }

  /**
   * The menu for a right-click at the viewport point (x, y) in `pane`, the caret
   * first moved there when the selection does not cover it. A pane in markdown
   * mode, which has none, is offered nothing.
   * @param {any} pane the TipTap editor @param {number} [x] @param {number} [y]
   * @returns {MenuOffer}
   */
  build(pane, x, y) {
    if (!pane) return { items: [] }
    const IC = this.#icons
    if (x != null && y != null) {
      const posAt = pane.view.posAtCoords({ left: x, top: y })
      if (posAt && posAt.pos != null && !EditorContextMenu.#covers(pane.state.selection, posAt.pos)) {
        pane.commands.setTextSelection(posAt.pos)
      }
    }
    const sel = pane.state.selection
    const hasSelection = !sel.empty
    const lens = pane.sieveHost || null
    const holdsBlocks = !!(lens && lens.canEditBlocks)
    // The menu speaks only of links that exist; `isNew` is Mod+K's creation path.
    let proseLink = ProseLink.forSelection(pane.view)
    if (proseLink && proseLink.isNew) proseLink = null
    const target = EditorContextMenu.#targetAround(pane.state)

    /** @type {MenuItem[]} */
    const items = []
    this.#spellingItems(lens, pane, items)

    if (hasSelection) {
      items.push({ icon: IC.copy, label: 'Copy', action: () => EditorContextMenu.#clipboard(pane, 'copy') })
      items.push({ icon: IC.cut, label: 'Cut', action: () => EditorContextMenu.#clipboard(pane, 'cut') })
    }
    // A text paste: the page reads only the clipboard's text views, which take the
    // smart-paste path a Mod+V of them takes.
    items.push({ icon: IC.paste, label: 'Paste', action: () => {
      pane.commands.focus()
      EditorContextMenu.#readClipboard().then((clip) => {
        if (!clip.text && !clip.html) return
        const host = pane.sieveHost
        if (host && typeof host.pasteText === 'function') { host.pasteText(clip.text, clip.html); return }
        pane.commands.insertContent(clip.text)
      }).catch((err) => console.error('[context-menu] clipboard read failed', err))
    } })
    items.push({ icon: IC.paste, label: 'Paste as plain text', action: () => {
      pane.commands.focus()
      navigator.clipboard.readText().then((text) => {
        const host = pane.sieveHost
        if (text && host && typeof host.pastePlainText === 'function') host.pastePlainText(text)
      }).catch((err) => console.error('[context-menu] clipboard read failed', err))
    } })
    if (hasSelection) items.push({ icon: IC.trash, label: 'Delete', action: () => pane.commands.deleteSelection() })
    // The rung the Mod+A ladder takes, so Select All in a code block selects the code.
    items.push({ icon: IC.selectAll, label: 'Select All', action: () => {
      pane.commands.focus()
      if (!selectNextScope(pane.view)) pane.commands.selectAll()
    } })

    if (proseLink) {
      const link = proseLink
      items.push({ type: 'divider' })
      items.push({ type: 'header', label: EditorContextMenu.#ellipsise(link.href, 52) })
      items.push({ icon: IC.edit, label: 'Edit Link…', action: () => link.edit() })
      items.push({ icon: IC.copy, label: 'Copy Link', action: () => link.copy() })
    }

    // An attachment and its `@Title` token are one object: the token's menu removes both.
    const mention = (lens && typeof lens.mentionTitleAt === 'function') ? lens.mentionTitleAt(sel.from) : null
    if (mention && typeof lens.requestDetach === 'function') {
      items.push({ type: 'divider' })
      items.push({ icon: IC.close, label: 'Remove Attachment', action: () => lens.requestDetach(mention) })
    }

    const table = EditorContextMenu.#enclosing(sel.$from, { table: true })
    if (table) this.#tableItems(pane, sel, table, items)

    const fence = EditorContextMenu.#enclosing(sel.$from, { codeBlock: true })
    if (fence) {
      items.push({ type: 'divider' })
      items.push({ icon: IC.code, label: 'Language', children: this.#languageItems(pane, fence) })
      const format = CodeFormatAction.offer({
        lens, pane, node: fence.node, getPos: () => fence.pos,
        language: (fence.node.attrs && fence.node.attrs.language) || '',
        editable: holdsBlocks,
      })
      if (format) items.push(format)
    }

    // The menu and the `{` picker read one catalog, filtered by one rule.
    const inserts = (lens && typeof lens.getCapabilities === 'function')
      ? WysiwygSurface.macrosFor(lens.macroCatalog || null, pane, lens.getCapabilities()) : []
    if (inserts.length) {
      items.push({ type: 'divider' })
      for (const macro of inserts) {
        items.push({ icon: macro.icon, label: 'Insert ' + macro.label, action: () => macro.run(MenuMacroHost.over(pane.sieveHost), EditorContextMenu.#NO_TOKEN) })
      }
    }

    // The `==` mark names an ask target, which only a mount that makes blocks has.
    const highlighted = pane.isActive('highlight')
    if (holdsBlocks && (hasSelection || highlighted)) {
      items.push({ icon: IC.highlight, label: highlighted ? 'Unhighlight Target' : 'Highlight Target', action: () => {
        if (highlighted) { pane.chain().extendMarkRange('highlight').unsetMark('highlight').focus().run(); return }
        applyTargetHighlight(pane, { from: pane.state.selection.from, to: pane.state.selection.to })
        pane.commands.focus()
      } })
    }
    // Ask and Explain answer into the document, so only a mount holding blocks offers them.
    if (holdsBlocks) {
      items.push({ type: 'divider' })
      items.push({ icon: IC.sparkle, label: 'Ask AI...', action: () => document.dispatchEvent(new CustomEvent('sieve:ai-ask')) })
      items.push({ icon: IC.info, label: 'Explain', action: () => document.dispatchEvent(new CustomEvent('sieve:ai-explain')) })
    }

    // A code block or table named by the click, not one the caret is inside.
    if (target && (target.node.type.name === 'codeBlock' || target.node.type.name === 'table') &&
        !(table && target.node.type.name === 'table')) {
      items.push({ type: 'divider' })
      items.push({ icon: IC.trash, label: 'Delete Block', cls: 'ctx-item--danger', action: () => {
        pane.view.dispatch(pane.state.tr.delete(target.pos, target.pos + target.node.nodeSize))
        pane.commands.focus()
      } })
    }

    // Emptying a draft retires the lens with it, and has no undo.
    if (lens && typeof lens.requestClear === 'function') {
      items.push({ type: 'divider' })
      items.push({ icon: IC.trash, label: 'Clear Draft', cls: 'ctx-item--danger', action: () => lens.requestClear() })
    }

    const source = EditorContextMenu.#source(pane, target, proseLink, x, y)
    if (!source) return { items }
    source.editor = pane.sieveHost || null
    return { items, more: extractionItems(source) }
  }

  /**
   * The corrections of the spelling mark under the caret, the lens's own, and
   * the workspace's Ignore and Add to dictionary for its word, leading the menu.
   * @param {any} lens @param {any} pane @param {MenuItem[]} items
   */
  #spellingItems(lens, pane, items) {
    const mark = EditorContextMenu.#spellingMark(lens)
    if (!mark) return
    const IC = this.#icons
    const offers = mark.suggestions || []
    const replace = (/** @type {string} */ word) => ({ icon: IC.check, label: "Replace with '" + word + "'", action: () => {
      lens.replaceText(mark, word)
      pane.commands.focus()
    } })
    const shown = EditorContextMenu.#SPELLING_OFFERS
    for (const word of offers.slice(0, shown)) items.push(replace(word))
    if (offers.length > shown) items.push({ label: 'More suggestions', children: offers.slice(shown).map(replace) })
    if (offers.length) items.push({ type: 'divider' })
    const spelling = this.#spelling
    items.push({ label: 'Ignore', action: () => { spelling?.ignore(mark.quote); pane.commands.focus() } })
    items.push({ label: 'Add to dictionary', action: () => { spelling?.learn(mark.quote); pane.commands.focus() } })
    items.push({ type: 'divider' })
  }

  /** The table section: the row and column verbs, a header row, Delete Table.
   *  @param {any} pane @param {any} sel @param {{node: any, pos: number}} table @param {MenuItem[]} items */
  #tableItems(pane, sel, table, items) {
    const IC = this.#icons
    const run = (/** @type {string} */ name) => () => { pane.chain().focus()[name]().run() }
    const cell = EditorContextMenu.#enclosing(sel.$from, { tableCell: true, tableHeader: true })
    items.push({ type: 'divider' })
    items.push({ type: 'header', label: 'Table' })
    items.push({ icon: IC.table, label: 'Row', children: [
      ...(cell ? [{ icon: IC.tableRowSelect, label: 'Select Row', action: EditorContextMenu.#selectCells(pane, table, cell, 'row') }] : []),
      { icon: IC.tableRowPlusTop, label: 'Add Above', action: run('addRowBefore') },
      { icon: IC.tableRowPlusBottom, label: 'Add Below', action: run('addRowAfter') },
      { icon: IC.tableRowRemove, label: 'Delete Row', action: run('deleteRow') },
    ] })
    items.push({ icon: IC.table, label: 'Column', children: [
      ...(cell ? [{ icon: IC.tableColumnSelect, label: 'Select Column', action: EditorContextMenu.#selectCells(pane, table, cell, 'column') }] : []),
      { icon: IC.tableColumnPlusLeft, label: 'Add Left', action: run('addColumnBefore') },
      { icon: IC.tableColumnPlusRight, label: 'Add Right', action: run('addColumnAfter') },
      { icon: IC.tableColumnRemove, label: 'Delete Column', action: run('deleteColumn') },
    ] })
    // `toggleHeaderRow` only ever adds one, so a table that has one is offered nothing.
    if (!EditorContextMenu.#hasHeaderRow(table.node)) {
      items.push({ icon: IC.tableHeader, label: 'Add Header Row', action: run('toggleHeaderRow') })
    }
    items.push({ icon: IC.trash, label: 'Delete Table', cls: 'ctx-item--danger', action: run('deleteTable') })
  }

  /** The languages the fence may be tagged with: Plain, which is no tag, then the
   *  highlighter's registered languages, the current one ticked.
   *  @param {any} pane @param {{node: any}} fence @returns {MenuItem[]} */
  #languageItems(pane, fence) {
    const current = (fence.node.attrs && fence.node.attrs.language) || ''
    const type = fence.node.type.name
    const item = (/** @type {string} */ label, /** @type {string|null} */ language, /** @type {boolean} */ isCurrent) => ({
      icon: isCurrent ? this.#icons.check : null,
      label,
      cls: isCurrent ? 'ctx-item--active' : '',
      action: () => { pane.chain().focus().updateAttributes(type, { language }).run() },
    })
    return [item('Plain', null, !current), ...listRegisteredLanguages().map((name) => item(name, name, name === current))]
  }

  /**
   * What Go is asked to offer conversions of: a code block or image clicked,
   * read from the element at the click, or the link under the caret, a range in
   * a block that has no id of its own.
   * @param {any} pane @param {{node: any, pos: number}|null} target @param {any} proseLink
   * @param {number} [x] @param {number} [y] @returns {any}
   */
  static #source(pane, target, proseLink, x, y) {
    const kind = target && target.node.type.name
    if (target && (kind === 'codeBlock' || kind === 'image') && x != null && y != null) {
      const el = document.elementFromPoint(x, y)
      const res = el ? NodeViewRegistry.extractContentEntryFromEditor({ target: el }, pane) : null
      if (!res || !res.entries) return null
      return {
        sourceNode: target.node,
        sourceKind: kind,
        entries: res.entries,
        blockId: (target.node.attrs && target.node.attrs.id) ? target.node.attrs.id : enclosingBlockId(pane.state.doc, target.pos),
        sourcePos: target.pos,
        extractSourceLabel: res.extractSourceLabel,
      }
    }
    if (proseLink && proseLink.href) {
      return {
        sourceNode: null,
        // 'prose' keeps the prose processor's own Embed offer out of the link's.
        sourceKind: 'prose',
        entries: proseLink.contentEntries(),
        blockId: enclosingBlockId(pane.state.doc, proseLink.from),
        sourceRange: proseLink.range,
        extractSourceLabel: 'link',
      }
    }
    return null
  }

  /** The first node a right-click may be about at or beside the selection.
   *  @param {any} state @returns {{node: any, pos: number}|null} */
  static #targetAround(state) {
    const { from, to } = state.selection
    /** @type {{node: any, pos: number}|null} */
    let found = null
    state.doc.nodesBetween(from === to ? Math.max(0, from - 1) : from, from === to ? Math.min(state.doc.content.size, to + 1) : to,
      (/** @type {any} */ node, /** @type {number} */ pos) => {
        if (found || !EditorContextMenu.#TARGETS[node.type.name]) return undefined
        found = { node, pos }
        return false
      })
    return found
  }

  /** The spelling mark the lens advertises under the caret: of those touching it,
   *  the first carrying corrections, else the first. A lens that cannot replace
   *  text is not asked. @param {any} lens @returns {any} */
  static #spellingMark(lens) {
    if (!lens || typeof lens.getSelectionContext !== 'function' || typeof lens.replaceText !== 'function') return null
    const marks = (lens.getSelectionContext().textMarks || []).filter((/** @type {any} */ m) => m.feature === SPELL_FEATURE)
    return marks.find((/** @type {any} */ m) => m.suggestions && m.suggestions.length) || marks[0] || null
  }

  /** The innermost ancestor of `$pos` whose type is in `names`, with where it starts.
   *  @param {any} $pos @param {Record<string, boolean>} names @returns {{node: any, pos: number}|null} */
  static #enclosing($pos, names) {
    if (!$pos) return null
    for (let d = $pos.depth; d > 0; d--) {
      const node = $pos.node(d)
      if (node && names[node.type.name]) return { node, pos: $pos.before(d) }
    }
    return null
  }

  /** Whether `selection` covers `pos` by its ranges: a cell selection's `from`
   *  and `to` enclose its head cell alone. @param {any} selection @param {number} pos */
  static #covers(selection, pos) {
    return ((selection && selection.ranges) || []).some((/** @type {any} */ r) => pos >= r.$from.pos && pos <= r.$to.pos)
  }

  /** Runs the webview's own copy or cut, so the ClipboardEvent reaches the
   *  interaction policy as Mod+C and Mod+X do. @param {any} pane @param {'copy'|'cut'} command */
  static #clipboard(pane, command) {
    pane.commands.focus()
    if (!document.execCommand(command)) console.warn('[context-menu] the webview refused ' + command)
  }

  /** The clipboard's text/plain and, where the platform reads it, its text/html.
   *  @returns {Promise<{text: string, html: string}>} */
  static #readClipboard() {
    const clipboard = navigator.clipboard
    const textOnly = () => clipboard.readText().then((text) => ({ text: text || '', html: '' }))
    if (typeof clipboard.read !== 'function') return textOnly()
    return clipboard.read().then((items) => {
      const read = (/** @type {string} */ mime) => {
        const item = items.find((it) => it.types.indexOf(mime) >= 0)
        return item ? item.getType(mime).then((blob) => blob.text()) : Promise.resolve('')
      }
      return Promise.all([read('text/plain'), read('text/html')]).then(([text, html]) => ({ text, html }))
    }).catch(textOnly)
  }

  /** Selects the row or column of `cell` as the table's grid places it, so a
   *  merged cell selects every column it spans.
   *  @param {any} pane @param {{node: any, pos: number}} table @param {{node: any, pos: number}} cell
   *  @param {'row'|'column'} axis @returns {() => void} */
  static #selectCells(pane, table, cell, axis) {
    return () => {
      const grid = new TableGrid(table.node, table.pos)
      const range = axis === 'row' ? grid.rowRangeAt(cell.pos) : grid.columnRangeAt(cell.pos)
      if (!range) { pane.chain().focus().run(); return }
      pane.chain().focus().setCellSelection(range).run()
    }
  }

  /** Whether `table`'s first row is header cells only. @param {any} table @returns {boolean} */
  static #hasHeaderRow(table) {
    const first = table.firstChild
    if (!first || !first.childCount) return false
    let all = true
    first.forEach((/** @type {any} */ cell) => { if (cell.type.name !== 'tableHeader') all = false })
    return all
  }

  /** `text` cut in its middle to `max` characters. @param {string} text @param {number} max */
  static #ellipsise(text, max) {
    const s = String(text || '')
    if (s.length <= max) return s
    const head = Math.ceil((max - 1) / 2)
    return s.slice(0, head) + '…' + s.slice(s.length - (max - 1 - head))
  }
}
