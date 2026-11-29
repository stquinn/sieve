import { Schema } from '@tiptap/pm/model'
import { EditorState, TextSelection, NodeSelection } from '@tiptap/pm/state'

// Minimal schema mirroring the node-granular model (D-r.7): every top-level node
// — native prose (paragraph/heading/blockquote/list/table/codeBlock/image/hr) AND
// structured sieve-* — carries an `id` attribute (unified identity). resolveAiTarget
// keys off node NAME (flowing-text vs unit) + that id, so the schema only needs the
// right names, groups, and an `id` attr per top-level node type.
export const schema = new Schema({
  nodes: {
    doc: { content: 'block+' },
    paragraph: {
      group: 'block', content: 'inline*', attrs: { id: { default: '' }, elementId: { default: '' } },
      toDOM: (nd) => ['p', { 'data-id': nd.attrs.id }, 0], parseDOM: [{ tag: 'p' }],
    },
    heading: {
      group: 'block', content: 'inline*', attrs: { id: { default: '' } },
      toDOM: (nd) => ['h1', { 'data-id': nd.attrs.id }, 0],
    },
    blockquote: {
      group: 'block', content: 'block+', attrs: { id: { default: '' } },
      toDOM: (nd) => ['blockquote', { 'data-id': nd.attrs.id }, 0],
    },
    bulletList: {
      group: 'block', content: 'listItem+', attrs: { id: { default: '' } },
      toDOM: (nd) => ['ul', { 'data-id': nd.attrs.id }, 0],
    },
    listItem: { content: 'paragraph+', toDOM: () => ['li', 0] },
    table: {
      group: 'block', content: 'tableRow+', attrs: { id: { default: '' } },
      toDOM: (nd) => ['table', { 'data-id': nd.attrs.id }, ['tbody', 0]],
    },
    tableRow: { content: '(tableCell | tableHeader)+', toDOM: () => ['tr', 0] },
    tableCell: { content: 'paragraph+', toDOM: () => ['td', 0] },
    tableHeader: { content: 'paragraph+', toDOM: () => ['th', 0] },
    codeBlock: {
      group: 'block', content: 'text*', code: true, attrs: { id: { default: '' } },
      toDOM: (nd) => ['pre', { 'data-id': nd.attrs.id }, ['code', 0]],
    },
    image: {
      group: 'block', atom: true, selectable: true,
      attrs: { id: { default: '' }, src: { default: '' } },
      toDOM: (nd) => ['img', { 'data-id': nd.attrs.id, src: nd.attrs.src }],
    },
    horizontalRule: {
      group: 'block', atom: true, selectable: true, attrs: { id: { default: '' } },
      toDOM: (nd) => ['hr', { 'data-id': nd.attrs.id }],
    },
    // The invisible multi-paragraph wrapper (one backend prose block rendered
    // under a shared id) — mirrors prose-group.js. Flowing text for AI targeting.
    proseGroup: {
      group: 'block', content: 'block+', attrs: { id: { default: '' } },
      toDOM: (nd) => ['div', { 'data-id': nd.attrs.id, class: 'block-node prose-group' }, 0],
    },
    text: { group: 'inline' },
    // The break Shift+Enter inserts: no character, one document position — the
    // divergence the flat-text walk exists to close.
    hardBreak: { group: 'inline', inline: true, selectable: false, toDOM: () => ['br'] },
    // a generic sieve atom (e.g. sieve-code), and the ai-block follow-up atom
    'sieve-code': sieveAtom('code'),
    // the ai-block holds the nodes its answer is projected as, as the real one does
    'sieve-ai-block': Object.assign(sieveAtom('ai-block'), { atom: false, content: 'block*' }),
    // a structured element whose text is the node's own, as a log's lines are
    'sieve-log': {
      group: 'block', content: 'text*', code: true,
      attrs: { id: { default: '' }, kind: { default: 'log' } },
      toDOM: (nd) => ['pre', { 'data-type': 'sieve-log' }, 0],
    },
    'sieve-reference': sieveAtom('reference'),
    // a sieve CONTAINER: a non-atom block whose body holds blocks
    'sieve-web-clip': {
      group: 'block', content: 'block+',
      attrs: { id: { default: '' }, kind: { default: 'web-clip' } },
      toDOM: (nd) => ['div', { 'data-id': nd.attrs.id, 'data-type': 'sieve-web-clip' }, 0],
    },
  },
  marks: {
    highlight: { toDOM: () => ['mark', 0], parseDOM: [{ tag: 'mark' }] },
  },
})

function sieveAtom(kind) {
  return {
    group: 'block', atom: true, selectable: true,
    attrs: { id: { default: '' }, kind: { default: kind }, serialisedForm: { default: '' }, ref: { default: '' } },
    toDOM: (nd) => ['div', { 'data-id': nd.attrs.id, 'data-type': 'sieve-' + nd.attrs.kind }],
  }
}

const n = schema.nodes
const t = (s) => schema.text(s)

// Build a doc + place a TextSelection inside the block at `blockIndex`
// at character offset `charOffset` (collapsed caret). Returns { editor }.
export function docWithCaret(nodes, blockIndex, charOffset) {
  const doc = n.doc.create(null, nodes)
  let state = EditorState.create({ schema, doc })
  // position of blockIndex's content start:
  let pos = 1 // after doc open
  for (let i = 0; i < blockIndex; i++) pos += nodes[i].nodeSize
  const sel = TextSelection.create(state.doc, pos + 1 + (charOffset || 0))
  state = state.apply(state.tr.setSelection(sel))
  // P4.E: feedSelection reads getBlockSelectionRange(ed.view); the view mirrors the
  // state so a real/mocked range helper can read ed.view.state (no live EditorView).
  return { editor: { state, view: { state } }, schema }
}

// Build a doc and place a collapsed caret at the nearest valid text position to
// `absPos` — robust for nested top-level nodes (lists, blockquotes, tables) where
// the inner text position is awkward to compute by hand.
export function docWithCaretNear(nodes, absPos) {
  const doc = n.doc.create(null, nodes)
  let state = EditorState.create({ schema, doc })
  state = state.apply(state.tr.setSelection(TextSelection.near(state.doc.resolve(absPos), 1)))
  return { editor: { state, view: { state } }, state, schema }
}

// Build a doc with a collapsed caret at an exact absolute doc position.
export function docWithCaretAt(nodes, pos) {
  const doc = n.doc.create(null, nodes)
  let state = EditorState.create({ schema, doc })
  state = state.apply(state.tr.setSelection(TextSelection.create(state.doc, pos)))
  return { editor: { state, view: { state } }, state, schema }
}

// Build a doc with a TextSelection spanning [from,to] (absolute doc positions).
export function docWithRange(nodes, from, to) {
  const doc = n.doc.create(null, nodes)
  let state = EditorState.create({ schema, doc })
  state = state.apply(state.tr.setSelection(TextSelection.create(state.doc, from, to)))
  // P4.E: feedSelection reads getBlockSelectionRange(ed.view); the view mirrors the
  // state so a real/mocked range helper can read ed.view.state (no live EditorView).
  return { editor: { state, view: { state } }, schema }
}

// Build a doc with a NodeSelection on the block at `blockIndex`.
export function docWithNodeSelection(nodes, blockIndex) {
  const doc = n.doc.create(null, nodes)
  let state = EditorState.create({ schema, doc })
  let pos = 1
  for (let i = 0; i < blockIndex; i++) pos += nodes[i].nodeSize
  state = state.apply(state.tr.setSelection(NodeSelection.create(state.doc, pos - 1)))
  // P4.E: feedSelection reads getBlockSelectionRange(ed.view); the view mirrors the
  // state so a real/mocked range helper can read ed.view.state (no live EditorView).
  return { editor: { state, view: { state } }, schema }
}

// Convenience node builders for tests. Native nodes accept an optional id so a
// test can address the block it expects to resolve.
export const build = {
  p: (text, id) => n.paragraph.create(id ? { id } : null, text ? t(text) : null),
  heading: (text, id) => n.heading.create(id ? { id } : null, text ? t(text) : null),
  code: (text, id) => n.codeBlock.create(id ? { id } : null, text ? t(text) : null),
  blockquote: (id, inner) => n.blockquote.create(id ? { id } : null, inner || [n.paragraph.create(null, t('quote'))]),
  bulletList: (id, items) => n.bulletList.create(id ? { id } : null,
    (items || ['item']).map((s) => n.listItem.create(null, n.paragraph.create(null, t(s))))),
  table: (id, text, cell = 'tableCell') => n.table.create(id ? { id } : null,
    n.tableRow.create(null, n[cell].create(null, n.paragraph.create(null, t(text || 'cell'))))),
  image: (id) => n.image.create({ id: id || '', src: 'x.png' }),
  hr: (id) => n.horizontalRule.create(id ? { id } : null),
  sieveCode: (id) => n['sieve-code'].create({ id, kind: 'code', serialisedForm: '' }),
  proseGroup: (id, texts) => n.proseGroup.create(id ? { id } : null,
    (texts || ['one', 'two']).map((s) => n.paragraph.create(null, t(s)))),
  webClip: (id, text) => n['sieve-web-clip'].create({ id }, n.paragraph.create(null, t(text || 'body'))),
  reference: (id) => n['sieve-reference'].create({ id, kind: 'reference', serialisedForm: '' }),
  aiBlock: (id, ref, answer) => n['sieve-ai-block'].create({ id, kind: 'ai-block', serialisedForm: '', ref: ref || '' }, answer || null),
  // An answer's prose element, projected: a paragraph naming the element it draws.
  elementP: (text, elementId) => n.paragraph.create({ elementId }, t(text)),
  log: (id, text) => n['sieve-log'].create({ id, kind: 'log' }, text ? t(text) : null),
  br: () => n.hardBreak.create(),
  // A paragraph over arbitrary inline content — the builder a break needs, since
  // `p` takes a string.
  inline: (content, id) => n.paragraph.create(id ? { id } : null, content),
  text: (s) => t(s),
}
