// Integration: a REAL TipTap editor (StarterKit lists + Table + a sieve-code
// node) with the interaction-policy extension, verifying the contract's Tab
// column AND the load-bearing ordering rule: native keymaps run first, the
// policy plugin is the backstop (docs/editor-interaction-contract.md).
//
// Key dispatch goes through view.someProp('handleKeyDown', …) — the exact
// chain ProseMirror's own keydown listener walks, in the same plugin order —
// so a `true` result here means the browser default (focus escape) is
// prevented in the real app.
// real-vendor.js leads every other import on purpose: block-chrome.js reads its
// vendor members at module-eval time, so the bag must hold the real classes
// before that import is evaluated.
import './helpers/real-vendor.js'
import { describe, it, expect, afterEach, vi } from 'vitest'
import { Editor, Node, Extension } from '@tiptap/core'
import { StarterKit } from '@tiptap/starter-kit'
import { Table, TableRow, TableCell, TableHeader } from '@tiptap/extension-table'
import TaskList from '@tiptap/extension-task-list'
import TaskItem from '@tiptap/extension-task-item'
import { Plugin, Selection, TextSelection, NodeSelection } from '@tiptap/pm/state'
import { Decoration, DecorationSet } from '@tiptap/pm/view'
import { CellSelection } from '@tiptap/pm/tables'
import { TableGrid } from '../src/static/lens/document-editor/surfaces/table-grid.js'
import { CellSelectionGuard } from '../src/static/lens/document-editor/surfaces/cell-selection-guard.js'
import { BlockChrome } from '../src/static/lens/document-editor/block-chrome.js'
import { registerBlockKind } from '../src/static/renderers/block-kinds.js'
import { buildInteractionPolicyExtension, policyEnterKeydown, policySelectAllKeydown, CODE_TEXT_POLICY } from '../src/static/lens/document-editor/interaction-policy.js'
import { SoftBreakKeys } from '../src/static/lens/extensions.js'
import { NodeViewRegistry, HOST_BODY_SYNC } from '../src/static/lens/document-editor/surfaces/sieve-block-extension.js'

// The shape every raw-text renderer really has: a text/plain view of the WHOLE
// source. It is what made a partial cut copy the entire block, so the fakes
// serialize through it and through the shipped textOf.
const WHOLE_SOURCE_ADAPTER = { asContentEntry: (node) => [{ mimeType: 'text/plain', content: node.textContent }] }

// These take the SAME preset the real code-node-view.js / diagram-node-view.js
// declarations do, so the fakes cannot drift from what ships. (diagram's real
// caretStop:'render' + expandable are omitted here on purpose — these cases
// exercise its edit-mode keys.)
registerBlockKind({
  kind: 'code',
  native: false,
  renderer: {
    interactionPolicy: { ...CODE_TEXT_POLICY },
  },
})

// Mode-toggling kind (diagram/log pattern): Mod+Enter routes to onModEnter.
let modEnterCalls = 0
registerBlockKind({
  kind: 'diagram',
  native: false,
  renderer: {
    interactionPolicy: { ...CODE_TEXT_POLICY, modEnterTogglesMode: true },
    onModEnter() { modEnterCalls++; return true },
  },
})

registerBlockKind({
  kind: 'log',
  native: false,
  renderer: {
    interactionPolicy: { readOnlyText: true },
  },
})

// Prose is a block like any other and DECLARES its policy — mirrors the real
// declaration in lens/surfaces/prose-block.js (surround only, no autoclose). A native
// def is its own behaviour holder, so the policy sits on the def itself.
registerBlockKind({
  kind: 'prose',
  native: true,
  interactionPolicy: { surroundSelection: true },
})

const SieveCode = Node.create({
  name: 'sieve-code',
  group: 'block',
  content: 'text*',
  marks: '',
  code: true,
  defining: true,
  addAttributes() { return { kind: { default: 'code' }, id: { default: 'code-1' } } },
  renderText(props) { return NodeViewRegistry.textOf(props, WHOLE_SOURCE_ADAPTER) },
  parseHTML() { return [{ tag: 'pre.sieve-code' }] },
  renderHTML() { return ['pre', { class: 'sieve-code' }, ['code', 0]] },
})

const SieveDiagram = Node.create({
  name: 'sieve-diagram',
  group: 'block',
  content: 'text*',
  marks: '',
  code: true,
  defining: true,
  addAttributes() { return { kind: { default: 'diagram' }, id: { default: 'diagram-1' } } },
  renderText(props) { return NodeViewRegistry.textOf(props, WHOLE_SOURCE_ADAPTER) },
  parseHTML() { return [{ tag: 'pre.sieve-diagram' }] },
  renderHTML() { return ['pre', { class: 'sieve-diagram' }, ['code', 0]] },
})

const SieveLog = Node.create({
  name: 'sieve-log',
  group: 'block',
  content: 'text*',
  marks: '',
  code: true,
  defining: true,
  addAttributes() { return { kind: { default: 'log' }, id: { default: 'log-1' } } },
  renderText(props) { return NodeViewRegistry.textOf(props, WHOLE_SOURCE_ADAPTER) },
  parseHTML() { return [{ tag: 'pre.sieve-log' }] },
  renderHTML() { return ['pre', { class: 'sieve-log' }, ['code', 0]] },
})

// Read-only container (web-clip/ai-block shape): block+ content, caretStop.
registerBlockKind({
  kind: 'clip',
  native: false,
  renderer: { interactionPolicy: { caretStop: true } },
})

const SieveClip = Node.create({
  name: 'sieve-clip',
  group: 'block',
  content: 'block+',
  selectable: true,
  defining: true,
  addAttributes() { return { kind: { default: 'clip' }, id: { default: 'clip-1' } } },
  renderText(props) { return NodeViewRegistry.textOf(props, WHOLE_SOURCE_ADAPTER) },
  parseHTML() { return [{ tag: 'div.sieve-clip' }] },
  renderHTML() { return ['div', { class: 'sieve-clip' }, 0] },
})

// A container that hosts BLOCKS (the ai-block answer's shape): its content
// admits the sieveBlock group, so each child is an element. A reference is the
// atom an element can be.
const SieveAnswer = Node.create({
  name: 'sieve-answer',
  group: 'block',
  content: 'block+',
  selectable: true,
  defining: true,
  addAttributes() { return { kind: { default: 'answer' }, id: { default: 'answer-1' } } },
  parseHTML() { return [{ tag: 'div.sieve-answer' }] },
  renderHTML() { return ['div', { class: 'sieve-answer' }, 0] },
})

const SieveReference = Node.create({
  name: 'sieve-reference',
  group: 'block sieveBlock',
  atom: true,
  selectable: true,
  addAttributes() { return { kind: { default: 'reference' }, id: { default: 'ref-1' } } },
  parseHTML() { return [{ tag: 'div.sieve-reference' }] },
  renderHTML() { return ['div', { class: 'sieve-reference' }] },
})

let editor = null
afterEach(() => { if (editor) { editor.destroy(); editor = null } })

function makeEditor(contentJSON, extraExtensions = [], clipboardHost = undefined) {
  editor = new Editor({
    element: document.createElement('div'),
    // Mirrors wysiwyg-surface.js: the policy serializes the clipboard's text/plain.
    enableCoreExtensions: { clipboardTextSerializer: false },
    // Mirrors editor.js: Enter and Mod+A dispatch pre-core from editorProps
    // (core Keymap would otherwise claim Enter in code:true blocks, and
    // baseKeymap's Mod-a → selectAll would claim Mod+A everywhere); Tab is the
    // post-native backstop plugin inside the extension.
    editorProps: {
      handleKeyDown: (view, event) =>
        policyEnterKeydown(view, event) || policySelectAllKeydown(view, event),
    },
    extensions: [
      StarterKit.configure({ trailingNode: true }), // mirrors editor.js (caret contract clause 1)
      Table.configure({ resizable: false }),
      TableRow, TableHeader, TableCell,
      SieveCode, SieveDiagram, SieveLog, SieveClip, SieveAnswer, SieveReference,
      buildInteractionPolicyExtension({ Extension, Plugin, Selection, TextSelection, NodeSelection, Decoration, DecorationSet }, clipboardHost),
      ...extraExtensions,
    ],
    content: contentJSON,
  })
  return editor
}

// Walk the real handleKeyDown chain (direct props, then plugins in order).
function press(key, opts = {}) {
  const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...opts })
  const handled = editor.view.someProp('handleKeyDown', (f) => f(editor.view, event))
  return { handled: !!handled, event }
}

function caretAt(pos) {
  const tr = editor.state.tr.setSelection(TextSelection.create(editor.state.doc, pos))
  editor.view.dispatch(tr)
}

function docText() { return editor.state.doc.textContent }

/** The document position of the cell at row `r`, column `c`: the position BEFORE
 *  the cell, which is what prosemirror-tables' range helpers take. */
function cellAt(table, r, c) {
  let pos = table.pos + 1
  for (let i = 0; i < r; i++) pos += table.node.child(i).nodeSize
  let cur = pos + 1
  for (let i = 0; i < c; i++) cur += table.node.child(r).child(i).nodeSize
  return cur
}

/** A caret position INSIDE that cell's first paragraph — past the cell's own
 *  border and the paragraph's. `cellAt` itself names a position in the row, from
 *  which a TextSelection has nothing to point into. */
function inCell(table, r, c) { return cellAt(table, r, c) + 2 }

describe('Tab in plain paragraph (contract: consume ∅)', () => {
  it('consumes Tab, inserts nothing', () => {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'hello' }] }] })
    caretAt(3)
    const { handled } = press('Tab')
    expect(handled).toBe(true) // focus can never escape
    expect(docText()).toBe('hello')
  })
  it('consumes Shift+Tab, inserts nothing', () => {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'hello' }] }] })
    caretAt(3)
    const { handled } = press('Tab', { shiftKey: true })
    expect(handled).toBe(true)
    expect(docText()).toBe('hello')
  })
})

describe('Tab in table (contract: native cell nav wins over the backstop)', () => {
  function makeTable() {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph' }] })
    editor.commands.insertTable({ rows: 2, cols: 2, withHeaderRow: false })
  }
  it('Tab moves to the next cell without inserting spaces', () => {
    makeTable()
    editor.commands.setContent // no-op guard: content set via insertTable
    // Put the caret in the FIRST cell.
    let firstCellPos = null
    editor.state.doc.descendants((node, pos) => {
      if (firstCellPos === null && node.type.name === 'tableCell') { firstCellPos = pos + 2 }
    })
    caretAt(firstCellPos)
    const before = editor.state.selection.from
    const { handled } = press('Tab')
    expect(handled).toBe(true)
    expect(editor.state.selection.from).toBeGreaterThan(before) // moved to next cell
    expect(docText()).toBe('') // no spaces injected anywhere
  })
  it('Shift+Tab in the FIRST cell is consumed (never a focus escape)', () => {
    makeTable()
    let firstCellPos = null
    editor.state.doc.descendants((node, pos) => {
      if (firstCellPos === null && node.type.name === 'tableCell') { firstCellPos = pos + 2 }
    })
    caretAt(firstCellPos)
    const { handled } = press('Tab', { shiftKey: true })
    expect(handled).toBe(true)
    expect(docText()).toBe('')
  })
})

// The range TableGrid computes is only right if prosemirror-tables ACCEPTS it:
// `setCellSelection` feeds the two positions to `CellSelection.create`, which
// throws on a position that is not in front of a cell. Asserting the resulting
// selection here is what stops an off-by-one in the grid's walk from reaching a
// user as a RangeError on the first click of Select Row (#147).
describe('table selection (contract: Table selection)', () => {
  /** A `rows`×`cols` headerless table, alone in the doc. */
  function makeTableGrid(rows, cols) {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph' }] })
    editor.commands.insertTable({ rows, cols, withHeaderRow: false })
  }

  /** The table in the document NOW, and a grid over it — the menu reads both
   *  off the live state at click time, so a case that edits first must too. */
  function gridNow() {
    let found = null
    editor.state.doc.descendants((node, pos) => {
      if (!found && node.type.name === 'table') found = { node, pos }
    })
    return { grid: new TableGrid(found.node, found.pos), table: found }
  }

  /** How many rows and columns the table in the document has now. */
  function shape() {
    let found = null
    editor.state.doc.descendants((node, pos) => {
      if (!found && node.type.name === 'table') found = node
    })
    return found ? { rows: found.childCount, cols: found.child(0).childCount } : null
  }

  it('Select Row builds a real CellSelection over the row', () => {
    makeTableGrid(3, 3)
    const { grid, table } = gridNow()
    editor.commands.setCellSelection(grid.rowRangeAt(cellAt(table, 1, 1)))
    const sel = editor.state.selection
    expect(sel instanceof CellSelection).toBe(true)
    expect(sel.isRowSelection()).toBe(true)
    expect(sel.ranges.length).toBe(3)
  })

  it('Select Column builds a real CellSelection over the column', () => {
    makeTableGrid(3, 3)
    const { grid, table } = gridNow()
    editor.commands.setCellSelection(grid.columnRangeAt(cellAt(table, 1, 1)))
    const sel = editor.state.selection
    expect(sel instanceof CellSelection).toBe(true)
    expect(sel.isColSelection()).toBe(true)
    expect(sel.ranges.length).toBe(3)
  })

  it('Backspace over a selected row clears the cells and leaves the structure', () => {
    makeTableGrid(3, 3)
    caretAt(inCell(gridNow().table, 1, 1))
    editor.commands.insertContent('gone')
    expect(docText()).toBe('gone')
    const { grid, table } = gridNow()
    editor.commands.setCellSelection(grid.rowRangeAt(cellAt(table, 1, 1)))
    press('Backspace')
    expect(docText()).toBe('')
    expect(shape()).toEqual({ rows: 3, cols: 3 })
  })

  // TipTap's Table extension binds Backspace/Delete to deleteTable when the
  // selection covers EVERY cell — which Select Row reaches in one click on a
  // single-row table. The contract records this as the one case where the key
  // takes structure.
  it('Backspace over a selection covering every cell deletes the table', () => {
    makeTableGrid(1, 3)
    const { grid, table } = gridNow()
    editor.commands.setCellSelection(grid.rowRangeAt(cellAt(table, 0, 0)))
    press('Backspace')
    expect(shape()).toBeNull()
  })

  // The menu is opened BY a right-click, and a right-click in a contenteditable
  // is a caret-placing gesture — so without the guard the selection the menu was
  // built over is a TextSelection in one cell by the time an entry runs. These
  // cases go through the real editor because the premise IS the vendor's:
  // `selectedCell` is prosemirror-tables' own decoration on the selected cells.
  describe('the right-click that opens a menu over it', () => {
    const guard = new CellSelectionGuard()

    /** The context-menu gesture on the cell at (r, c), as the guard sees it. */
    function contextClick(r, c, opts = {}) {
      const dom = editor.view.nodeDOM(cellAt(gridNow().table, r, c))
      let prevented = false
      const event = { button: 2, ctrlKey: false, ...opts, target: dom,
        preventDefault() { prevented = true } }
      return { handled: guard.handleMouseDown(editor.view, event), prevented, dom }
    }

    function selectRow(r) {
      const { grid, table } = gridNow()
      editor.commands.setCellSelection(grid.rowRangeAt(cellAt(table, r, 0)))
    }

    it('inside the selection is refused, so the caret never moves', () => {
      makeTableGrid(3, 3)
      selectRow(1)
      const { handled, prevented, dom } = contextClick(1, 2)
      expect(dom.classList.contains('selectedCell')).toBe(true)
      expect(handled).toBe(true)
      expect(prevented).toBe(true)
    })

    it('outside the selection is left alone, so the click collapses it', () => {
      makeTableGrid(3, 3)
      selectRow(1)
      const { handled, prevented, dom } = contextClick(0, 0)
      expect(dom.classList.contains('selectedCell')).toBe(false)
      expect(handled).toBe(false)
      expect(prevented).toBe(false)
    })

    // Ctrl+left is the menu gesture on macOS and Mod+click (link activation)
    // everywhere else, so the platform decides whether it is claimed at all.
    it('Ctrl+left is the same gesture on macOS', () => {
      const platform = navigator.platform
      Object.defineProperty(navigator, 'platform', { value: 'MacIntel', configurable: true })
      try {
        makeTableGrid(3, 3)
        selectRow(1)
        expect(contextClick(1, 2, { button: 0, ctrlKey: true }).handled).toBe(true)
      } finally {
        Object.defineProperty(navigator, 'platform', { value: platform, configurable: true })
      }
    })

    it('Ctrl+left is left alone off macOS, where it is Mod+click', () => {
      expect(navigator.platform).not.toMatch(/Mac/)
      makeTableGrid(3, 3)
      selectRow(1)
      expect(contextClick(1, 2, { button: 0, ctrlKey: true }).handled).toBe(false)
    })

    it('a plain left click is never claimed, even inside the selection', () => {
      makeTableGrid(3, 3)
      selectRow(1)
      expect(contextClick(1, 2, { button: 0 }).handled).toBe(false)
    })

    it('with no cell selection live, a right-click in a table is unclaimed', () => {
      makeTableGrid(3, 3)
      caretAt(inCell(gridNow().table, 1, 1))
      expect(contextClick(1, 1).handled).toBe(false)
    })
  })

  // #147: the gutter's drag handle is revealed by hover rules written for a
  // prose row, which a table matches only for some pointer positions — a grab
  // cursor flickering over a surface whose pointer gestures mean selection.
  describe('gutter chrome over a table', () => {
    function hosts() {
      return Array.from(editor.view.dom.querySelectorAll('.block-chrome-host'))
    }

    it('a prose block keeps its number and its handle', () => {
      makeEditor({ type: 'doc', content: [
        { type: 'paragraph', content: [{ type: 'text', text: 'one' }] },
      ] }, [BlockChrome])
      const [host] = hosts()
      expect(host.querySelector('.block-chrome-linenum').textContent).toBe('1')
      expect(host.querySelector('.block-chrome-handle')).not.toBeNull()
    })

    it('a table keeps its number and is given no handle', () => {
      makeEditor({ type: 'doc', content: [{ type: 'paragraph' }] }, [BlockChrome])
      editor.commands.insertTable({ rows: 2, cols: 2, withHeaderRow: false })
      const tableHost = hosts().find((h) => h.nextElementSibling?.tagName === 'TABLE')
      expect(tableHost).toBeDefined()
      expect(tableHost.querySelector('.block-chrome-linenum')).not.toBeNull()
      expect(tableHost.querySelector('.block-chrome-handle')).toBeNull()
    })
  })
})

describe('Tab in list (native indent wins; backstop otherwise)', () => {
  it('first item cannot sink — backstop consumes, doc unchanged', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'bulletList', content: [
        { type: 'listItem', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'one' }] }] },
      ] },
    ] })
    caretAt(4)
    const before = editor.getJSON()
    const { handled } = press('Tab')
    expect(handled).toBe(true)
    expect(editor.getJSON()).toEqual(before)
  })
  it('second item sinks into a nested list (native behaviour intact)', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'bulletList', content: [
        { type: 'listItem', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'one' }] }] },
        { type: 'listItem', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'two' }] }] },
      ] },
    ] })
    // caret inside "two"
    let pos = null
    editor.state.doc.descendants((node, p) => {
      if (node.isText && node.text === 'two') pos = p + 1
    })
    caretAt(pos)
    const { handled } = press('Tab')
    expect(handled).toBe(true)
    const json = JSON.stringify(editor.getJSON())
    expect((json.match(/bulletList/g) || []).length).toBe(2) // nested list created
  })
})

describe('Tab in sieve-code (contract: indent 2)', () => {
  function makeCode(text) {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-code', content: text ? [{ type: 'text', text }] : [] },
      { type: 'paragraph' },
    ] })
  }
  it('collapsed caret inserts 2 spaces at the caret', () => {
    makeCode('abc')
    caretAt(3) // between b and c (block starts at 1)
    const { handled } = press('Tab')
    expect(handled).toBe(true)
    expect(docText()).toBe('ab  c')
  })
  it('multi-line selection indents each line at line start', () => {
    makeCode('aa\nbb')
    // select from inside line 1 to inside line 2
    const tr = editor.state.tr.setSelection(TextSelection.create(editor.state.doc, 2, 5))
    editor.view.dispatch(tr)
    const { handled } = press('Tab')
    expect(handled).toBe(true)
    expect(docText()).toBe('  aa\n  bb')
  })
  it('Shift+Tab de-indents up to 2 leading spaces per line', () => {
    makeCode('  aa\n bb')
    const tr = editor.state.tr.setSelection(TextSelection.create(editor.state.doc, 2, 8))
    editor.view.dispatch(tr)
    const { handled } = press('Tab', { shiftKey: true })
    expect(handled).toBe(true)
    expect(docText()).toBe('aa\nbb')
  })
  it('Shift+Tab with nothing to de-indent is still consumed', () => {
    makeCode('aa')
    caretAt(2)
    const { handled } = press('Tab', { shiftKey: true })
    expect(handled).toBe(true)
    expect(docText()).toBe('aa')
  })
})

// The top rung is NOT ours: the verb declines and `baseKeymap`'s Mod-a →
// selectAll serves the document. That is why these cases go through the real
// editor rather than calling the verb — the native keymap is half the ladder,
// and `press` walks the same chain ProseMirror's own listener does.
describe('Mod+A select-scope ladder (contract: Select-scope ladder, #153)', () => {
  /** @param {string} text code alone in the doc, with a trailing paragraph. */
  function makeCodeDoc(text) {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-code', content: [{ type: 'text', text }] },
      { type: 'paragraph', content: [{ type: 'text', text: 'after' }] },
    ] })
  }

  // Ctrl, not Meta: prosemirror-keymap resolves `Mod-a` per platform and jsdom
  // is not a Mac, so Ctrl is what `baseKeymap`'s selectAll is bound to here —
  // and the native keymap IS the ladder's top rung, so these presses must reach
  // it.
  function modA() { return press('a', { ctrlKey: true }) }

  function sel() { return editor.state.selection }

  /** Does the selection cover the whole document? The ladder's top rung. */
  function coversDoc() {
    return sel().from <= 1 && sel().to >= editor.state.doc.content.size - 1
  }

  /** The table in the doc now. */
  function tableNow() {
    let found = null
    editor.state.doc.descendants((node, pos) => { if (!found && node.type.name === 'table') found = { node, pos } })
    return found
  }

  it('first press in a sieve block selects that block\'s text and nothing else', () => {
    makeCodeDoc('aa\nbb')
    caretAt(3)
    expect(modA().handled).toBe(true)
    expect(editor.state.doc.textBetween(sel().from, sel().to)).toBe('aa\nbb')
  })

  // The chord is the PLATFORM's Mod and nothing else. Off a Mac that is Ctrl
  // alone: Cmd+A is not an editor chord here, and claiming it would also claim
  // the Mac's Ctrl+A, which macBaseKeymap binds to selectTextblockStart.
  it('leaves Cmd+A alone off a Mac', () => {
    makeCodeDoc('aa\nbb')
    caretAt(3)
    expect(press('a', { metaKey: true }).handled).toBe(false)
    expect(sel().empty).toBe(true)
  })

  it('leaves Ctrl+Cmd+A alone — one Mod, not either', () => {
    makeCodeDoc('aa\nbb')
    caretAt(3)
    expect(press('a', { ctrlKey: true, metaKey: true }).handled).toBe(false)
    expect(sel().empty).toBe(true)
  })

  // On a Mac the same ladder hangs off Cmd, and Ctrl+A must be left to
  // macBaseKeymap's emacs line-start binding. IS_MAC is read once at module
  // eval, so the platform has to be in place before the import.
  it('on a Mac the chord is Cmd+A, and Ctrl+A is left to selectTextblockStart', async () => {
    const platform = navigator.platform
    Object.defineProperty(navigator, 'platform', { value: 'MacIntel', configurable: true })
    vi.resetModules()
    try {
      const mac = await import('../src/static/lens/document-editor/interaction-policy.js')
      const ctrlA = new KeyboardEvent('keydown', { key: 'a', ctrlKey: true, cancelable: true })
      expect(mac.policySelectAllKeydown(null, ctrlA)).toBe(false)
      expect(ctrlA.defaultPrevented).toBe(false)
    } finally {
      Object.defineProperty(navigator, 'platform', { value: platform, configurable: true })
      vi.resetModules()
    }
  })

  // prosemirror-keymap falls back to the PHYSICAL key only where event.key is
  // not ASCII — a Cyrillic or Greek layout. On AZERTY the physical KeyA types
  // `q`, so reading `code` unconditionally made Ctrl+Q select the scope.
  it('ignores AZERTY Ctrl+Q, whose code is KeyA', () => {
    makeCodeDoc('aa\nbb')
    caretAt(3)
    expect(press('q', { ctrlKey: true, code: 'KeyA' }).handled).toBe(false)
    expect(sel().empty).toBe(true)
  })

  it('still claims a non-ASCII layout whose KeyA is Ctrl+ф', () => {
    makeCodeDoc('aa\nbb')
    caretAt(3)
    expect(press('ф', { ctrlKey: true, code: 'KeyA' }).handled).toBe(true)
    expect(editor.state.doc.textBetween(sel().from, sel().to)).toBe('aa\nbb')
  })

  // An answer's elements are selected whole, first and last whatever their
  // kind: an atom at either end is inside the rung, which a text selection
  // would leave out. The next press is the document.
  it.each([
    ['references at both ends', ['ref', 'p', 'ref']],
    ['prose at both ends', ['p', 'ref', 'p']],
  ])('first press in an answer selects every element of it — %s', (_name, kinds) => {
    const child = (k) => k === 'ref'
      ? { type: 'sieve-reference' }
      : { type: 'paragraph', content: [{ type: 'text', text: 'para' }] }
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-answer', content: kinds.map(child) },
      { type: 'paragraph', content: [{ type: 'text', text: 'after' }] },
    ] })
    const answer = editor.state.doc.child(0)
    caretAt(kinds[0] === 'p' ? 3 : 1 + answer.child(0).nodeSize + 2)
    expect(modA().handled).toBe(true)
    expect([sel().from, sel().to]).toEqual([1, 1 + answer.content.size])
    expect(sel().toJSON()).toEqual({ type: 'content', pos: 0 })
    expect(modA().handled).toBe(true)
    expect(coversDoc()).toBe(true)
  })

  it('second press escalates to the document', () => {
    makeCodeDoc('aa\nbb')
    caretAt(3)
    modA()
    expect(modA().handled).toBe(true)
    expect(coversDoc()).toBe(true)
  })

  it('a third press is idle — the document is the last rung', () => {
    makeCodeDoc('aa\nbb')
    caretAt(3)
    modA(); modA()
    modA()
    expect(coversDoc()).toBe(true)
    expect(docText()).toBe('aa\nbbafter')
  })

  // PM places an AllSelection on the editor element's own child boundaries,
  // between BlockChrome's contenteditable=false widgets, where WebKitGTK leaves
  // the last block unpainted. BlockChrome re-anchors it on the text at both ends.
  it('the document rung\'s DOM selection is anchored on the first and last text', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'paragraph', content: [{ type: 'text', text: 'one' }] },
      { type: 'paragraph', content: [{ type: 'text', text: 'three' }] },
    ] }, [BlockChrome])
    document.body.appendChild(editor.view.dom)
    try {
      editor.view.focus()
      caretAt(2)
      // happy-dom's Selection does not move on setBaseAndExtent, so the call
      // itself is what is pinned.
      const set = vi.spyOn(document.getSelection(), 'setBaseAndExtent')
      modA()
      expect(sel().toJSON().type).toBe('all')
      const [anchor, anchorOffset, focus, focusOffset] = set.mock.calls.at(-1)
      expect([anchor.nodeValue, anchorOffset, focus.nodeValue, focusOffset]).toEqual(['one', 0, 'three', 5])
      set.mockRestore()
    } finally {
      document.getSelection().removeAllRanges()
      editor.view.dom.remove()
    }
  })

  it('prose is untouched: one press takes the document, as native selectAll always did', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'paragraph', content: [{ type: 'text', text: 'one' }] },
      { type: 'paragraph', content: [{ type: 'text', text: 'two' }] },
    ] })
    caretAt(2)
    expect(modA().handled).toBe(true)
    expect(coversDoc()).toBe(true)
  })

  it('a selected caret-stop block goes straight to the document — it is covered already', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-clip', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'clipped' }] }] },
      { type: 'paragraph' },
    ] })
    editor.view.dispatch(editor.state.tr.setSelection(NodeSelection.create(editor.state.doc, 0)))
    expect(modA().handled).toBe(true)
    expect(coversDoc()).toBe(true)
  })

  // #153's rungs. The table rung is ASKED for as a NodeSelection on the table,
  // which is what prosemirror-tables then normalises into a cell selection over
  // every cell (`allowTableNodeSelection: false`, its default). These cases pin
  // the normalised result, because that is what the user gets.
  describe('in a table (#153)', () => {
    function makeTableDoc() {
      makeEditor({ type: 'doc', content: [{ type: 'paragraph' }] })
      editor.commands.insertTable({ rows: 2, cols: 2, withHeaderRow: false })
      const table = tableNow()
      caretAt(inCell(table, 0, 0))
      editor.commands.insertContent('cell')
      return tableNow()
    }

    it('first press selects the cell\'s own text', () => {
      makeTableDoc()
      expect(modA().handled).toBe(true)
      expect(editor.state.doc.textBetween(sel().from, sel().to)).toBe('cell')
    })

    it('second press selects the whole table — every cell, as the vendor normalises it', () => {
      makeTableDoc()
      modA()
      expect(modA().handled).toBe(true)
      expect(sel() instanceof CellSelection).toBe(true)
      expect(sel().ranges.length).toBe(4) // 2×2
    })

    it('third press escalates to the document', () => {
      makeTableDoc()
      modA(); modA()
      expect(modA().handled).toBe(true)
      expect(coversDoc()).toBe(true)
    })

    // A row selection is already broader than one cell, so the ladder must not
    // demote it to the cell the head happens to be in.
    it('from a row selection the next rung is the table, never back down to a cell', () => {
      const table = makeTableDoc()
      const grid = new TableGrid(table.node, table.pos)
      editor.commands.setCellSelection(grid.rowRangeAt(cellAt(table, 0, 0)))
      expect(sel().ranges.length).toBe(2) // one row of a 2×2
      expect(modA().handled).toBe(true)
      expect(sel() instanceof CellSelection).toBe(true)
      expect(sel().ranges.length).toBe(4) // the whole table
    })

    // WebKit refuses the between-cells DOM range PM places for a cell selection
    // and keeps the first rung's text range, which the DOM observer then reads
    // back as a one-cell TextSelection — so copy took one cell (#175).
    // BlockChrome re-anchors the range on the first and last selected text,
    // skipping empty cells.
    it('the table rung\'s DOM selection is anchored on the first and last cell text', () => {
      makeEditor({ type: 'doc', content: [{ type: 'paragraph' }] }, [BlockChrome])
      document.body.appendChild(editor.view.dom)
      try {
        editor.view.focus()
        editor.commands.insertTable({ rows: 2, cols: 2, withHeaderRow: false })
        caretAt(inCell(tableNow(), 1, 0))
        editor.commands.insertContent('last')
        caretAt(inCell(tableNow(), 0, 0))
        editor.commands.insertContent('first')
        const set = vi.spyOn(document.getSelection(), 'setBaseAndExtent')
        const setCur = vi.spyOn(editor.view.domObserver, 'setCurSelection')
        modA(); modA()
        expect(sel() instanceof CellSelection).toBe(true)
        const [anchor, anchorOffset, focus, focusOffset] = set.mock.calls.at(-1)
        expect([anchor.nodeValue, anchorOffset, focus.nodeValue, focusOffset]).toEqual(['first', 0, 'last', 4])
        expect(setCur).toHaveBeenCalled()
        set.mockRestore()
        setCur.mockRestore()
      } finally {
        document.getSelection().removeAllRanges()
        editor.view.dom.remove()
      }
    })
  })

  // The ladder is bare Mod+A. The Shift and Alt variants belong to whatever
  // else claims them, now or later.
  it('declines Shift+Mod+A and Mod+Alt+A', () => {
    makeCodeDoc('aa')
    caretAt(2)
    for (const mods of [{ shiftKey: true }, { altKey: true }]) {
      const event = new KeyboardEvent('keydown', { key: 'a', ctrlKey: true, ...mods })
      expect(policySelectAllKeydown(editor.view, event)).toBe(false)
    }
    expect(sel().empty).toBe(true)
  })
})

describe('Enter (contract: raw-text newline + auto-indent; native prose untouched)', () => {
  it('Enter in sieve-code inserts newline copying leading whitespace', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-code', content: [{ type: 'text', text: '  ab' }] },
      { type: 'paragraph' },
    ] })
    caretAt(5) // end of "  ab" (block starts at 1)
    const { handled } = press('Enter')
    expect(handled).toBe(true)
    expect(docText()).toBe('  ab\n  ')
  })
  it('Enter in a paragraph stays native (splits into two paragraphs)', () => {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'ab' }] }] })
    caretAt(2)
    const { handled } = press('Enter')
    expect(handled).toBe(true) // handled by StarterKit's keymap, not swallowed
    expect(editor.getJSON().content.length).toBe(2)
  })
  it('Mod+Enter in a mode-toggling kind routes to onModEnter', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-diagram', content: [{ type: 'text', text: 'graph' }] },
      { type: 'paragraph' },
    ] })
    caretAt(3)
    const before = modEnterCalls
    const { handled } = press('Enter', { ctrlKey: true })
    expect(handled).toBe(true)
    expect(modEnterCalls).toBe(before + 1)
    expect(docText()).toBe('graph') // toggle, not newline, not escape
  })
  it('Enter in read-only text (log) is consumed', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-log', content: [{ type: 'text', text: 'line1' }] },
      { type: 'paragraph' },
    ] })
    caretAt(3)
    const { handled } = press('Enter')
    expect(handled).toBe(true)
    expect(docText()).toBe('line1')
  })
})

describe('Shift+Enter universal escape (contract: insert ¶ after block)', () => {
  it('escapes a code block to a new paragraph below', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-code', content: [{ type: 'text', text: 'code' }] },
      { type: 'paragraph', content: [{ type: 'text', text: 'tail' }] },
    ] })
    caretAt(3) // inside the code text
    const { handled } = press('Enter', { shiftKey: true })
    expect(handled).toBe(true)
    // New paragraph inserted between code block and 'tail'; caret inside it.
    const json = editor.getJSON()
    expect(json.content[0].type).toBe('sieve-code')
    expect(json.content[0].content[0].text).toBe('code') // content untouched
    expect(json.content[1].type).toBe('paragraph')
    expect(json.content[1].content).toBeUndefined() // the new empty paragraph
    expect(editor.state.selection.$from.parent.type.name).toBe('paragraph')
  })
  it('escapes read-only log text', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-log', content: [{ type: 'text', text: 'line' }] },
      { type: 'paragraph' },
    ] })
    caretAt(3)
    const { handled } = press('Enter', { shiftKey: true })
    expect(handled).toBe(true)
    expect(editor.getJSON().content[1].type).toBe('paragraph')
  })
  it.each([
    ['Shift+Enter', { shiftKey: true }],
    ['Mod+Enter', { ctrlKey: true }],
  ])('prose %s is one soft break, and the caret is scrolled to', (_chord, modifiers) => {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'ab' }] }] }, [SoftBreakKeys])
    caretAt(2)
    const scrolled = []
    editor.on('transaction', ({ transaction }) => scrolled.push(transaction.scrolledIntoView))
    expect(press('Enter', modifiers).handled).toBe(true)
    expect(editor.getJSON().content[0].content.map((n) => n.type)).toEqual(['text', 'hardBreak', 'text'])
    expect(scrolled).toEqual([true])
  })
})

describe('Read-only caret stops (contract clause 4)', () => {
  function makeClipDoc() {
    makeEditor({ type: 'doc', content: [
      { type: 'paragraph', content: [{ type: 'text', text: 'above' }] },
      { type: 'sieve-clip', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'inner' }] }] },
      { type: 'paragraph', content: [{ type: 'text', text: 'below' }] },
    ] })
  }
  it('ArrowDown from the paragraph above selects the clip whole (no dive)', () => {
    makeClipDoc()
    caretAt(6) // end of 'above'
    const { handled } = press('ArrowDown')
    expect(handled).toBe(true)
    expect(editor.state.selection.node?.type.name).toBe('sieve-clip')
  })
  it('ArrowDown while the clip is selected lands below it', () => {
    makeClipDoc()
    editor.view.dispatch(editor.state.tr.setSelection(NodeSelection.create(editor.state.doc, 7)))
    const { handled } = press('ArrowDown')
    expect(handled).toBe(true)
    expect(editor.state.selection.node).toBeUndefined()
    expect(editor.state.selection.$from.parent.textContent).toBe('below')
  })
  it('ArrowUp from below selects the clip; ArrowUp again lands above', () => {
    makeClipDoc()
    let belowPos = null
    editor.state.doc.descendants((node, p) => { if (node.isText && node.text === 'below') belowPos = p + 1 })
    caretAt(belowPos)
    expect(press('ArrowUp').handled).toBe(true)
    expect(editor.state.selection.node?.type.name).toBe('sieve-clip')
    expect(press('ArrowUp').handled).toBe(true)
    expect(editor.state.selection.$from.parent.textContent).toBe('above')
  })
  it('plain Enter on the selected clip inserts a paragraph after it', () => {
    makeClipDoc()
    editor.view.dispatch(editor.state.tr.setSelection(NodeSelection.create(editor.state.doc, 7)))
    const { handled } = press('Enter')
    expect(handled).toBe(true)
    const json = editor.getJSON()
    expect(json.content[1].type).toBe('sieve-clip')
    expect(json.content[2].type).toBe('paragraph')
    expect(json.content[2].content).toBeUndefined() // new empty paragraph
  })
})

describe('Smart Home in raw-text blocks', () => {
  it('first press → first non-ws char; second press → column 0', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-code', content: [{ type: 'text', text: '    code' }] },
      { type: 'paragraph' },
    ] })
    caretAt(9) // end of '    code' (block starts at 1)
    expect(press('Home').handled).toBe(true)
    expect(editor.state.selection.from).toBe(5) // first non-ws
    expect(press('Home').handled).toBe(true)
    expect(editor.state.selection.from).toBe(1) // column 0
  })
  it('Home in prose stays native', () => {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'ab' }] }] })
    caretAt(2)
    expect(press('Home').handled).toBe(false)
  })
})

describe('Read-only text typing (log) via policy', () => {
  it('typing a character is consumed', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-log', content: [{ type: 'text', text: 'line' }] },
      { type: 'paragraph' },
    ] })
    caretAt(3)
    expect(press('x').handled).toBe(true)
    expect(docText()).toBe('line')
  })
  it('Backspace mid-text is consumed', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-log', content: [{ type: 'text', text: 'line' }] },
      { type: 'paragraph' },
    ] })
    caretAt(3)
    expect(press('Backspace').handled).toBe(true)
    expect(docText()).toBe('line')
  })
})

describe('Trailing node (contract clause 1: no dead-ends)', () => {
  it('a doc ending in a structured block gets a trailing paragraph on first edit', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'paragraph', content: [{ type: 'text', text: 'x' }] },
      { type: 'sieve-code', content: [{ type: 'text', text: 'end' }] },
    ] })
    // TrailingNode applies via appendTransaction — i.e. from the first
    // transaction onward (app docs render through transactions).
    editor.view.dispatch(editor.state.tr.insertText('!', 2))
    const json = editor.getJSON()
    expect(json.content[json.content.length - 1].type).toBe('paragraph')
  })
})

// ── Mod+K: the link chord (contract, #67) ───────────────────────────────────
// Owned by the policy extension like every other chord (per-renderer key
// handlers are FORBIDDEN). Two behaviours in one chord: a caret inside a link
// EDITS it; a non-empty selection CREATES one — the only link-creation path in
// WYSIWYG. Driven end-to-end through the shared dialog so the wiring, not a
// mocked seam, is what passes.
describe('Mod+K link chord', () => {
  // The dialog is a lazily-built SINGLETON: once opened it stays in the DOM,
  // so "not shown" is `open === false`, never absence.
  function linkDialog() { return document.querySelector('dialog.link-edit-popup') }
  function dialogShown() { return !!linkDialog()?.open }
  function dialogInputs() { return linkDialog().querySelectorAll('.block-edit-popup__input') }
  function save() { linkDialog().querySelector('.ask-popup__send').click() }

  afterEach(() => { linkDialog()?.close() })

  it('with the caret inside a link, opens the editor prefilled with that link', () => {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph', content: [
      { type: 'text', text: 'go ' },
      { type: 'text', text: 'here', marks: [{ type: 'link', attrs: { href: 'https://old.example.com' } }] },
      { type: 'text', text: ' now' },
    ] }] })
    caretAt(6)
    expect(press('k', { ctrlKey: true }).handled).toBe(true)
    expect(dialogInputs()[0].value).toBe('https://old.example.com')
    expect(dialogInputs()[1].value).toBe('here')
  })

  it('saving rewrites the href in the document (an ordinary tracked prose edit)', () => {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph', content: [
      { type: 'text', text: 'here', marks: [{ type: 'link', attrs: { href: 'https://old.example.com' } }] },
    ] }] })
    caretAt(3)
    press('k', { ctrlKey: true })
    dialogInputs()[0].value = 'https://new.example.com'
    save()
    let href = null
    editor.state.doc.descendants((n) => {
      const m = (n.marks || []).find((mk) => mk.type.name === 'link')
      if (m) href = m.attrs.href
    })
    expect(href).toBe('https://new.example.com')
  })

  it('with text SELECTED and no link, creates one over the selection', () => {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'read the docs' }] }] })
    editor.commands.setTextSelection({ from: 6, to: 14 })
    expect(press('k', { ctrlKey: true }).handled).toBe(true)
    expect(dialogInputs()[0].value).toBe('')        // no URL yet
    expect(dialogInputs()[1].value).toBe('the docs') // the selected text is the label
    dialogInputs()[0].value = 'https://example.com/docs'
    save()
    let mark = null
    editor.state.doc.descendants((n) => {
      const m = (n.marks || []).find((mk) => mk.type.name === 'link')
      if (m) mark = m
    })
    expect(mark?.attrs.href).toBe('https://example.com/docs')
    expect(docText()).toBe('read the docs')
  })

  it('a bare caret in unlinked prose is NATIVE — nothing to edit, nothing to create', () => {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'plain' }] }] })
    caretAt(3)
    expect(press('k', { ctrlKey: true }).handled).toBe(false)
    expect(dialogShown()).toBe(false)
  })

  it('is NATIVE inside a raw-text sieve block (no marks there — links are prose)', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-code', content: [{ type: 'text', text: 'code' }] },
      { type: 'paragraph' },
    ] })
    caretAt(3)
    expect(press('k', { ctrlKey: true }).handled).toBe(false)
  })

  it('is NATIVE in a paragraph INSIDE a sieve container (Go authors that body)', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-clip', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'clipped' }] }] },
      { type: 'paragraph' },
    ] })
    editor.commands.setTextSelection({ from: 3, to: 8 })
    expect(press('k', { ctrlKey: true }).handled).toBe(false)
  })

  it('Mod+Shift+K and Mod+Alt+K are left alone (the chord is bare Mod+K)', () => {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'read the docs' }] }] })
    editor.commands.setTextSelection({ from: 6, to: 14 })
    expect(press('k', { ctrlKey: true, shiftKey: true }).handled).toBe(false)
    expect(press('k', { ctrlKey: true, altKey: true }).handled).toBe(false)
    expect(dialogShown()).toBe(false)
  })
})

// ── Pair behaviours through the REAL PM chain ──────────────────────────────
// textInput goes through view.someProp('handleTextInput', …) — the same walk
// ProseMirror does for a typed character — so a `true` here means the shipped
// editor produced this text, not a unit-level restatement of the transform.
function type(ch) {
  const { from, to } = editor.state.selection
  const handled = editor.view.someProp('handleTextInput', (f) => f(editor.view, from, to, ch))
  return !!handled
}

describe('surround selection (contract: pair characters wrap a selection)', () => {
  it('wraps a code-block selection and leaves it selected', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-code', content: [{ type: 'text', text: 'hello world' }] },
    ] })
    editor.commands.setTextSelection({ from: 1, to: 6 })
    expect(type('"')).toBe(true)
    expect(docText()).toBe('"hello" world')
    expect(editor.state.selection.from).toBe(2)
    expect(editor.state.selection.to).toBe(7) // still on `hello`, now inside the quotes
  })

  it('wraps a PROSE selection without flattening its marks', () => {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph', content: [
      { type: 'text', text: 'plain ' },
      { type: 'text', text: 'bold', marks: [{ type: 'bold' }] },
    ] }] })
    editor.commands.setTextSelection({ from: 7, to: 11 })
    expect(type('(')).toBe(true)
    expect(docText()).toBe('plain (bold)')
    // The wrapped run must STILL be bold — surround inserts around content,
    // it never rewrites it (that is why the edit is two ops, not a replace).
    const marksOnBold = editor.state.doc.resolve(9).marks().map((m) => m.type.name)
    expect(marksOnBold).toContain('bold')
  })

  it('a plain paragraph does NOT autoclose (prose declares surround only)', () => {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'hi' }] }] })
    caretAt(3)
    expect(type('(')).toBe(false) // native: a lone `(` is inserted by PM
  })
})

describe('autoclose + pair expansion in code (contract)', () => {
  it('typing an opener inserts the pair and puts the caret inside', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-code', content: [{ type: 'text', text: 'x = ' }] },
    ] })
    caretAt(5)
    expect(type('[')).toBe(true)
    expect(docText()).toBe('x = []')
    expect(editor.state.selection.from).toBe(6)
  })

  it('typing the closer types OVER it rather than doubling', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-code', content: [{ type: 'text', text: 'f()' }] },
    ] })
    caretAt(3)
    expect(type(')')).toBe(true)
    expect(docText()).toBe('f()')
    expect(editor.state.selection.from).toBe(4)
  })

  it('Backspace between an empty pair removes both halves', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-code', content: [{ type: 'text', text: 'f()' }] },
    ] })
    caretAt(3)
    expect(press('Backspace').handled).toBe(true)
    expect(docText()).toBe('f')
  })

  it('Backspace elsewhere stays native', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-code', content: [{ type: 'text', text: 'abc' }] },
    ] })
    caretAt(3)
    expect(press('Backspace').handled).toBe(false)
  })

  it('Enter between an empty pair expands to a block at the line indent', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-code', content: [{ type: 'text', text: '  if x {}' }] },
    ] })
    caretAt(9) // between { and }
    expect(press('Enter').handled).toBe(true)
    expect(docText()).toBe('  if x {\n    \n  }')
  })

  it('Enter NOT between a pair keeps the plain auto-indent behaviour', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-code', content: [{ type: 'text', text: '  if x {' }] },
    ] })
    caretAt(9)
    expect(press('Enter').handled).toBe(true)
    expect(docText()).toBe('  if x {\n  ')
  })

  it('a read-only kind takes none of it', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-log', content: [{ type: 'text', text: 'log line' }] },
    ] })
    caretAt(3)
    expect(type('(')).toBe(false)
    expect(press('Backspace').handled).toBe(true) // consumed by readOnlyText, not by pair-delete
    expect(docText()).toBe('log line')
  })
})

describe('literalGlyphs decoration', () => {
  it('decorates code and diagram blocks but not prose', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'paragraph', content: [{ type: 'text', text: 'prose' }] },
      { type: 'sieve-code', content: [{ type: 'text', text: 'code' }] },
      { type: 'sieve-diagram', content: [{ type: 'text', text: 'uml' }] },
    ] })
    const decorated = []
    editor.view.someProp('decorations', (f) => {
      const set = f.call(
        editor.view.state.plugins.find((p) => p.props && p.props.decorations && p.getState),
        editor.state,
      )
      return set
    })
    // Walk every plugin's decorations and collect the literal-glyph ones.
    editor.state.plugins.forEach((p) => {
      if (!p.props || !p.props.decorations) return
      const set = p.props.decorations.call(p, editor.state)
      if (!set || !set.find) return
      set.find().forEach((d) => {
        if (d.type && d.type.attrs && d.type.attrs.class === 'sieve-literal-glyphs') {
          decorated.push(editor.state.doc.nodeAt(d.from).type.name)
        }
      })
    })
    expect(decorated).toContain('sieve-code')
    expect(decorated).toContain('sieve-diagram')
    expect(decorated).not.toContain('paragraph')
  })
})

// ── Clipboard ────────────────────────────────────────────────────────────────
// Copy and cut are per-kind INTERACTION, so they are pinned here beside Tab and
// Enter rather than at the surface. The handlers are driven the way ProseMirror's
// own listener drives them, through the handleDOMEvents chain.

const SOURCE = 'line one\nline two\nline three'
// 'line two' inside SOURCE: content starts at doc position 1, 'line one\n' is 9
// characters, so the middle line spans [10, 18).
const MIDDLE = { from: 10, to: 18 }

function clip() {
  const data = {}
  return { data, setData: (mime, value) => { data[mime] = value }, getData: (mime) => data[mime] || '' }
}

// The exact chain prosemirror-view walks for a clipboard event: the first
// handleDOMEvents map with a handler for the type wins, and preventDefault also
// counts as handled.
function fireClipboard(type, clipboardData = clip()) {
  const event = { type, clipboardData, defaultPrevented: false, preventDefault() { this.defaultPrevented = true } }
  const handled = editor.view.someProp('handleDOMEvents', (handlers) => {
    const handler = handlers[type]
    return handler ? (handler(editor.view, event) || event.defaultPrevented) : false
  })
  return { handled: !!handled, data: clipboardData.data }
}

function rangeAt(from, to) {
  editor.view.dispatch(editor.state.tr.setSelection(TextSelection.create(editor.state.doc, from, to)))
}

function selectBlock(pos) {
  editor.view.dispatch(editor.state.tr.setSelection(NodeSelection.create(editor.state.doc, pos)))
}

function oneBlock(type) {
  makeEditor({ type: 'doc', content: [{ type, content: [{ type: 'text', text: SOURCE }] }] })
}

describe('copy (contract: a partial PM range copies the selected characters — universal, not a per-kind opt-in)', () => {
  const CASES = [
    { node: 'sieve-code', kind: 'code', literal: true },
    { node: 'sieve-diagram', kind: 'diagram', literal: true },
    { node: 'sieve-log', kind: 'log', literal: true },
  ]

  for (const c of CASES) {
    it(`${c.kind}: a partial range copies the selected characters`, () => {
      oneBlock(c.node)
      rangeAt(MIDDLE.from, MIDDLE.to)
      const { handled, data } = fireClipboard('copy')
      expect(handled).toBe(true)
      expect(data['text/plain']).toBe('line two')
    })

    it(`${c.kind}: C3 a partial range writes no sieve/* view`, () => {
      oneBlock(c.node)
      rangeAt(MIDDLE.from, MIDDLE.to)
      const { data } = fireClipboard('copy')
      expect(Object.keys(data).sort()).toEqual(['text/html', 'text/plain'])
    })

    it(`${c.kind}: a whole-block NodeSelection copies the whole source`, () => {
      oneBlock(c.node)
      selectBlock(0)
      const { handled, data } = fireClipboard('copy')
      expect(handled).toBe(true)
      expect(data['text/plain']).toBe(SOURCE)
      expect(JSON.parse(data['sieve/slice'])).toHaveLength(1)
    })
  }

  it('a non-atom kind with no clipboard declaration still copies the selected characters for a partial range', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-clip', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'clipped text' }] }] },
    ] })
    rangeAt(3, 7) // 'lipp', strictly inside the clip's paragraph
    const { handled, data } = fireClipboard('copy')
    expect(handled).toBe(true)
    expect(data['text/plain']).toBe('lipp')
  })

  it('a non-atom kind with no clipboard declaration still copies the whole source for a whole-block selection', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'sieve-clip', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'clipped text' }] }] },
    ] })
    selectBlock(0)
    const { handled, data } = fireClipboard('copy')
    expect(handled).toBe(true)
    expect(data['text/plain']).toBe('clipped text')
  })

  it('pure prose is left to ProseMirror', () => {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'hello' }] }] })
    rangeAt(1, 4)
    const { handled, data } = fireClipboard('copy')
    expect(handled).toBe(false)
    expect(data['sieve/slice']).toBeUndefined()
  })
})

describe('cut (contract: copy plus an ordinary delete — no kind has a cut rule)', () => {
  for (const node of ['sieve-code', 'sieve-diagram']) {
    it(`${node}: a partial cut takes the characters and removes exactly them`, () => {
      oneBlock(node)
      rangeAt(MIDDLE.from, MIDDLE.to)
      const { handled, data } = fireClipboard('cut')
      expect(handled).toBe(true)
      expect(data['text/plain']).toBe('line two')
      expect(docText()).toBe('line one\n\nline three')
    })

    it(`${node}: a whole-block cut removes the block`, () => {
      oneBlock(node)
      selectBlock(0)
      expect(fireClipboard('cut').handled).toBe(true)
      expect(editor.state.doc.childCount === 0 || editor.state.doc.child(0).type.name !== node).toBe(true)
    })

    it(`${node}: a cut at a collapsed caret with no highlight is not handled`, () => {
      oneBlock(node)
      rangeAt(MIDDLE.from, MIDDLE.from)
      const { handled, data } = fireClipboard('cut')
      expect(handled).toBe(false)
      expect(Object.keys(data)).toHaveLength(0)
      expect(docText()).toBe(SOURCE)
    })
  }

  it('log: a partial cut copies and leaves the document UNCHANGED', () => {
    oneBlock('sieve-log')
    rangeAt(MIDDLE.from, MIDDLE.to)
    const { handled, data } = fireClipboard('cut')
    expect(handled).toBe(true)
    expect(data['text/plain']).toBe('line two')
    expect(docText()).toBe(SOURCE)
  })

  it('log: a whole-block cut removes the block — read-only is about TEXT', () => {
    oneBlock('sieve-log')
    selectBlock(0)
    expect(fireClipboard('cut').handled).toBe(true)
    expect(editor.state.doc.childCount === 0 || editor.state.doc.child(0).type.name !== 'sieve-log').toBe(true)
  })

  it('pure prose is left to ProseMirror', () => {
    makeEditor({ type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'hello' }] }] })
    rangeAt(1, 4)
    expect(fireClipboard('cut').handled).toBe(false)
    expect(docText()).toBe('hello')
  })
})

describe('the native clipboard path (the policy\'s text serializer)', () => {
  it('a partial range serializes as the selected characters, not the whole block', () => {
    oneBlock('sieve-code')
    rangeAt(MIDDLE.from, MIDDLE.to)
    const sel = editor.state.selection
    expect(editor.view.serializeForClipboard(sel.content()).text).toBe('line two')
  })

  it('a whole-block selection serializes as the renderer text/plain view', () => {
    oneBlock('sieve-code')
    selectBlock(0)
    expect(editor.view.serializeForClipboard(editor.state.selection.content()).text).toBe(SOURCE)
  })

  it('editor.getText() still reads the whole block', () => {
    oneBlock('sieve-code')
    expect(editor.getText()).toBe(SOURCE)
  })
})

// R-5: text/plain is readable plain text with its structure kept. Pure prose and
// cell selections reach it through ProseMirror's own copy; a range holding a sieve
// block through ClipboardSlice. Both render through ClipboardText.
describe('clipboard text/plain keeps structure (R-5)', () => {
  const text = (t) => ({ type: 'text', text: t })
  const para = (...inline) => ({ type: 'paragraph', content: inline })
  const bold = (t) => ({ type: 'text', text: t, marks: [{ type: 'bold' }] })
  const item = (...blocks) => ({ type: 'listItem', content: blocks })
  const cell = (t, type = 'tableCell') => ({ type, content: [para(text(t))] })
  const table = (rows) => ({ type: 'table', content: rows.map((r, i) => ({ type: 'tableRow', content: r.map((t) => cell(t, i === 0 ? 'tableHeader' : 'tableCell')) })) })
  const nativeText = () => editor.view.serializeForClipboard(editor.state.selection.content()).text
  const selectAll = () => editor.commands.selectAll()

  it.each([
    ['B9 a table: rows by newline, cells by tab', [table([['Fruit', 'Qty'], ['Apple', '3']])], () => selectBlock(0),
      'Fruit\tQty\nApple\t3'],
    ['G1 heading, list and bold: no markup, one blank line between blocks',
      [{ type: 'heading', attrs: { level: 1 }, content: [text('Title')] },
        { type: 'bulletList', content: [item(para(text('one'))), item(para(text('two')))] },
        para(text('a '), bold('bold'), text(' word'))], selectAll,
      'Title\n\n- one\n- two\n\na bold word'],
    ['an ordered list numbers from its start; a nested list sits two spaces in',
      [{ type: 'orderedList', attrs: { start: 3 }, content: [
        item(para(text('three')), { type: 'bulletList', content: [item(para(text('inner')))] }), item(para(text('four')))] }], selectAll,
      '3. three\n  - inner\n4. four'],
    ['task items carry their box', [{ type: 'taskList', content: [
      { type: 'taskItem', attrs: { checked: true }, content: [para(text('done'))] },
      { type: 'taskItem', attrs: { checked: false }, content: [para(text('todo'))] }] }], selectAll,
      '- [x] done\n- [ ] todo'],
    ['a hard break is a newline', [para(text('one'), { type: 'hardBreak' }, text('two'))], selectAll, 'one\ntwo'],
    ['G3 a whole code block is its source', [{ type: 'codeBlock', attrs: { language: 'go' }, content: [text('x := 1\ny := 2')] }], () => selectBlock(0),
      'x := 1\ny := 2'],
  ])('%s', (_row, content, select, expected) => {
    makeEditor({ type: 'doc', content }, [TaskList, TaskItem.configure({ nested: true })])
    select()
    expect(nativeText()).toBe(expected)
  })

  it('B10 a cell selection is only the selected cells', () => {
    makeEditor({ type: 'doc', content: [table([['a', 'b', 'c'], ['d', 'e', 'f'], ['g', 'h', 'i']])] })
    const t = { node: editor.state.doc.child(0), pos: 0 }
    const $anchor = editor.state.doc.resolve(cellAt(t, 1, 1))
    const $head = editor.state.doc.resolve(cellAt(t, 2, 2))
    editor.view.dispatch(editor.state.tr.setSelection(new CellSelection($anchor, $head)))
    expect(nativeText()).toBe('e\tf\nh\ti')
  })

  it('H6 a range of heading, code block and list: every block keeps its structure', () => {
    makeEditor({ type: 'doc', content: [
      { type: 'heading', attrs: { level: 2 }, content: [text('Head')] },
      { type: 'sieve-code', content: [text('src()')] },
      { type: 'bulletList', content: [item(para(text('item one'))), item(para(text('item two')))] },
    ] })
    selectAll()
    const { handled, data } = fireClipboard('copy')
    expect(handled).toBe(true)
    expect(data['text/plain']).toBe('Head\n\nsrc()\n\n- item one\n- item two')
  })
})

// H4: Mod+Shift+V pastes the clipboard's text/plain literally. The keydown is left
// to the browser, so an engine that fires its own paste event for the chord does.
describe('Mod+Shift+V paste as plain text (H4)', () => {
  const chord = { ctrlKey: true, shiftKey: true }
  const pasteEvent = (text) => {
    const clipboardData = clip()
    if (text !== undefined) clipboardData.setData('text/plain', text)
    return fireClipboard('paste', clipboardData)
  }
  let host
  let readText
  function plainEditor() {
    host = { pastePlainText: vi.fn() }
    makeEditor({ type: 'doc', content: [{ type: 'paragraph' }] }, [], host)
  }
  const stubClipboard = (value) => Object.defineProperty(navigator, 'clipboard', { value, configurable: true })
  const realClipboard = navigator.clipboard
  afterEach(() => { vi.useRealTimers(); stubClipboard(realClipboard) })

  it.each([['Ctrl', { ctrlKey: true }], ['Cmd', { metaKey: true }]])(
    '%s+Shift+V then the engine\'s paste event: its text/plain, pasted plainly and consumed', (_mod, mod) => {
    plainEditor()
    expect(press('V', { ...mod, shiftKey: true }).handled).toBe(false)
    expect(pasteEvent('# Title').handled).toBe(true)
    expect(host.pastePlainText).toHaveBeenCalledWith('# Title')
  })

  it('with no paste event in the window, the clipboard is read and pasted plainly — once', async () => {
    vi.useFakeTimers()
    readText = vi.fn(() => Promise.resolve('go -> stop'))
    stubClipboard({ readText })
    plainEditor()
    press('v', chord)
    await vi.advanceTimersByTimeAsync(1000)
    expect(readText).toHaveBeenCalledTimes(1)
    expect(host.pastePlainText.mock.calls).toEqual([['go -> stop']])
  })

  it('a paste event after the chord cancels the read', async () => {
    vi.useFakeTimers()
    readText = vi.fn(() => Promise.resolve('late'))
    stubClipboard({ readText })
    plainEditor()
    press('v', chord)
    pasteEvent('now')
    await vi.advanceTimersByTimeAsync(1000)
    expect(readText).not.toHaveBeenCalled()
    expect(host.pastePlainText.mock.calls).toEqual([['now']])
  })

  it.each([
    ['a Mod+V paste', () => {}],
    ['a second paste after the chord\'s one', () => { press('v', chord); pasteEvent('first') }],
  ])('%s is not consumed', (_label, before) => {
    plainEditor()
    before()
    host.pastePlainText.mockClear()
    expect(pasteEvent('x').handled).toBe(false)
    expect(host.pastePlainText).not.toHaveBeenCalled()
  })
})

describe('readOnlyText is a document-level wall (filterTransaction)', () => {
  function logDoc() { oneBlock('sieve-log') }

  it('refuses a delete of part of the text', () => {
    logDoc()
    editor.view.dispatch(editor.state.tr.delete(MIDDLE.from, MIDDLE.to))
    expect(docText()).toBe(SOURCE)
  })

  it('refuses a paste over the selection', () => {
    logDoc()
    rangeAt(MIDDLE.from, MIDDLE.to)
    editor.view.dispatch(editor.state.tr.insertText('pasted', MIDDLE.from, MIDDLE.to))
    expect(docText()).toBe(SOURCE)
  })

  it('refuses an insertion at the very start of the text', () => {
    logDoc()
    editor.view.dispatch(editor.state.tr.insertText('x', 1))
    expect(docText()).toBe(SOURCE)
  })

  it('lets a selection-only transaction through', () => {
    logDoc()
    rangeAt(MIDDLE.from, MIDDLE.to)
    expect(editor.state.selection.from).toBe(MIDDLE.from)
    expect(editor.state.selection.to).toBe(MIDDLE.to)
  })

  it('lets a whole-node replacement through — that is how every host paint arrives', () => {
    logDoc()
    const replacement = editor.schema.nodes['sieve-log'].create(null, editor.schema.text('fresh lines'))
    const size = editor.state.doc.child(0).nodeSize
    editor.view.dispatch(editor.state.tr.replaceWith(0, size, replacement))
    expect(docText()).toBe('fresh lines')
  })

  it('lets a whole-document repaint through', () => {
    logDoc()
    const para = editor.schema.nodes.paragraph.create(null, editor.schema.text('reloaded'))
    editor.view.dispatch(editor.state.tr.replaceWith(0, editor.state.doc.content.size, para))
    expect(docText()).toBe('reloaded')
  })

  it('lets the host body projection write INSIDE the text — it alone says so', () => {
    logDoc()
    const tr = editor.state.tr.insertText('projected', MIDDLE.from, MIDDLE.to)
    tr.setMeta(HOST_BODY_SYNC, true)
    editor.view.dispatch(tr)
    expect(docText()).toBe('line one\nprojected\nline three')
  })

  it('leaves a writable kind alone', () => {
    oneBlock('sieve-code')
    editor.view.dispatch(editor.state.tr.delete(MIDDLE.from, MIDDLE.to))
    expect(docText()).toBe('line one\n\nline three')
  })
})
