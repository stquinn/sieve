// @ts-check
// Coverage for AiBlockRenderer, the ai-block kind's look-and-feel class.
// Bare-page protocol: render() ALONE yields the complete block — this pure class
// builds AND fills the body from bodyMarkdown() and the title from
// attrs.question, so a chat turn or embedded card gets a working block for free.
// (The note lens swaps an empty PM-managed body via buildBody.)
import { describe, it, expect, vi, beforeAll, afterAll, beforeEach, afterEach } from 'vitest'
import { FakeHighlights } from './helpers/fake-highlights.js'
import { FakeLensHost } from './helpers/fake-lens-host.js'
import MarkdownIt from 'markdown-it'
import { AiBlockRenderer } from '../src/static/renderers/ai-block-renderer.js'
import { SieveBlock } from '../src/static/contract/sieve-block.js'
import { DrawnBlocks } from '../src/static/renderers/drawn-blocks.js'

/** @param {object} payload */
function blk(payload) { return new SieveBlock('ai-block', payload) }

/** @typedef {import('../src/static/renderers/ai-block-renderer.js').AiBlockAttrs} AiBlockAttrs */

function clearInjectedStyles() {
  document.adoptedStyleSheets = []
  document.head.querySelectorAll('style[data-sieve-renderer]').forEach((el) => el.remove())
}

function installBareThemeVars() {
  const el = document.createElement('style')
  el.setAttribute('data-test-root-vars', '')
  el.textContent = `
    :root {
      --theme-bg:            #1a1b26;
      --theme-bgDark:        #16161e;
      --theme-border2:       #3b4261;
      --theme-accentPrimary: #7aa2f7;
      --theme-accentPurple:  #bb9af7;
      --theme-accentCyan:    #7dcfff;
      --theme-aiBlockBg:     rgba(122, 162, 247, 0.04);
      --theme-aiBlockBorder: rgba(122, 162, 247, 0.28);
      --theme-monoFont:      monospace;
    }
  `
  document.head.appendChild(el)
  return el
}

/** The answer of an ordinary exchange: one span of prose, as the one-element
 *  list it is. @param {string} content */
const prose = (content) => [{ kind: 'prose', attrs: { content } }]

/** @type {AiBlockAttrs} */
const REPRESENTATIVE_ATTRS = {
  id: 'ai-a1b2',
  ref: 'wc-c3d4,ai-e5f6',
  type: 'ASK',
  status: 'COMPLETE',
  question: 'What does this function do?',
  answer: prose('It parses the fence.\n\n```js\nfunction f() { return 1 }\n```'),
  createdAt: new Date().toISOString(),
}

/** The document a mounted block lives in — what its question's addresses are
 *  measured against. */
const DOC = '0198c1a0-0000-7000-8000-000000000001'

/** render() ALONE = the complete block. `container` mounts it in a document; a
 *  bare mount is a scratch instance, which is mounted nowhere. */
function mount(attrs, container) {
  const provider = container ? /** @type {any} */ ({ getUuid: () => container }) : undefined
  const renderer = new AiBlockRenderer(blk(attrs), provider)
  const dom = renderer.render()
  return { renderer, dom }
}

describe('AiBlockRenderer (Phase 3 — bare-page DoD)', () => {
  /** @type {HTMLStyleElement} */
  let rootVars

  beforeAll(() => {
    clearInjectedStyles();
    /** @type {any} */ (globalThis).TipTap = /** @type {any} */ (globalThis).TipTap || {}
    Object.assign(/** @type {any} */ (globalThis).TipTap, { MarkdownIt })
  })
  afterAll(() => { delete /** @type {any} */ (globalThis).TipTap.MarkdownIt })
  beforeEach(() => { rootVars = installBareThemeVars() })
  afterEach(() => { rootVars.remove(); document.body.innerHTML = '' })

  it('registers its static styles exactly once across multiple instances (register-once contract)', () => {
    new AiBlockRenderer(blk({}))
    new AiBlockRenderer(blk({}))
    new AiBlockRenderer(blk({}))
    const matches = document.adoptedStyleSheets.filter((sheet) =>
      Array.from(sheet.cssRules).some((rule) => rule.cssText.indexOf('.ai-block') === 0))
    expect(matches.length).toBe(1)
  })

  it('render() builds the shell + badge + FILLED question title + FILLED answer body, styled purely from --theme-* vars', () => {
    const { renderer, dom } = mount(REPRESENTATIVE_ATTRS)
    document.body.appendChild(dom)

    expect(dom.className).toBe('sieve-ai-block ai-block sieve-typeset')
    expect(dom.getAttribute('data-id')).toBe('ai-a1b2')
    expect(dom.getAttribute('data-ai-ref')).toBe('wc-c3d4,ai-e5f6')

    const badge = dom.querySelector('.ai-block__badge')
    expect(badge?.textContent).toBe('ASK')

    // The PURE renderer fills the title (question) + body (answer) itself.
    const title = dom.querySelector('.sieve-block__heading')
    expect(title?.textContent).toContain('What does this function do?')
    const body = Array.from(dom.children).find((c) => c.classList.contains('sieve-block__content'))
    expect(body).toBeTruthy()
    expect(renderer.body).toBe(body)
    expect(body?.textContent).toContain('It parses the fence')

    expect(getComputedStyle(/** @type {Element} */ (badge)).color.toLowerCase()).toBe('#7aa2f7')
  })

  // A question composed in the document is a LIST OF BLOCKS, and the TITLE
  // region is where that list is drawn. A question the block has nothing to draw
  // for — one that is only a target the chain already lights — shows no region
  // at all, which is exactly what an Explain looked like before the list existed.
  it('a question composed as a list draws the list in the title region', () => {
    const { dom } = mount({
      ...REPRESENTATIVE_ATTRS,
      question: [
        { kind: 'reference', attrs: { uri: 'sieve://' + DOC, rel: 'target' } },
        { kind: 'prose', attrs: { content: 'What does this function do?' } },
      ],
    })
    expect(dom.querySelector('.sieve-block__heading')?.textContent).toContain('What does this function do?')

    const bare = mount({ ...REPRESENTATIVE_ATTRS, question: [{ kind: 'reference', attrs: { uri: 'sieve://' + DOC, rel: 'target' } }] }, DOC)
    const title = /** @type {HTMLElement|null} */ (bare.dom.querySelector('.sieve-block__heading'))
    expect(title?.style.display).toBe('none')
  })

  it('puts each question element in its DrawnBlocks under the element\'s own id, which draws its marks', () => {
    const hl = new FakeHighlights().install()
    try {
      const drawnBlocks = new DrawnBlocks()
      const renderer = new AiBlockRenderer(blk({ ...REPRESENTATIVE_ATTRS, question: [{ kind: 'prose', attrs: { id: 'q-el', content: 'What does this do?' } }] }), undefined, undefined, { drawnBlocks })
      renderer.render()
      const element = /** @type {any} */ (drawnBlocks.of('q-el'))
      element.setTextMarks('find', [FakeHighlights.mark('does', 0, 'prose')])
      element.showCurrentMark('find', 0, false)
      expect(hl.find()).toEqual({ all: ['does'], current: ['does'] })
      renderer.destroy()
      expect(drawnBlocks.of('q-el')).toBeNull()
    } finally { vi.unstubAllGlobals() }
  })

  it('badge state machine: PENDING (fresh) shows the thinking state, EXPLAIN types show EXPLAIN', () => {
    const { dom } = mount({ id: 'ai-b2c3', ref: 'doc', type: 'EXPLAIN', status: 'PENDING', createdAt: new Date().toISOString() })
    const badge = dom.querySelector('.ai-block__badge')
    expect(badge?.className).toBe('ai-block__badge ai-block__badge--thinking')
    expect(badge?.textContent).toBe('EXPLAIN')
  })

  it('badge state machine: a stale DISPATCHED job (past its deadline) reports the error state, not thinking', () => {
    const stale = new Date(Date.now() - 10 * 60 * 1000).toISOString()
    const { dom } = mount({ id: 'ai-c3d4', ref: 'doc', type: 'ASK', status: 'DISPATCHED', jobDeadline: stale })
    const badge = dom.querySelector('.ai-block__badge')
    expect(badge?.className).toBe('ai-block__badge ai-block__badge--error')
  })

  it('badge state machine: COMPLETE carries no state modifier class', () => {
    const { dom } = mount(REPRESENTATIVE_ATTRS)
    const badge = dom.querySelector('.ai-block__badge')
    expect(badge?.className).toBe('ai-block__badge')
  })

  it('badge state machine: STOPPED, which is no failure, carries no state modifier class', () => {
    const { dom } = mount({ id: 'ai-d4e6', ref: 'doc', type: 'ASK', status: 'STOPPED' })
    expect(dom.querySelector('.ai-block__badge')?.className).toBe('ai-block__badge')
  })

  it('badge state machine: a non-COMPLETE, non-PENDING/DISPATCHED status (ERROR) reports the error state', () => {
    const { dom } = mount({ id: 'ai-d4e5', ref: 'doc', type: 'ASK', status: 'ERROR' })
    const badge = dom.querySelector('.ai-block__badge')
    expect(badge?.className).toBe('ai-block__badge ai-block__badge--error')
  })

  it('update() patches the badge and data-id/data-ai-ref in place without rebuilding the shell', () => {
    const { renderer, dom } = mount({ id: 'ai-e5f6', ref: 'doc', type: 'ASK', status: 'PENDING', createdAt: new Date().toISOString() })
    const badgeBefore = dom.querySelector('.ai-block__badge')

    renderer.update(blk({ id: 'ai-e5f6', ref: 'wc-a1b2', type: 'ASK', status: 'COMPLETE' }))

    expect(dom.getAttribute('data-ai-ref')).toBe('wc-a1b2')
    const badgeAfter = dom.querySelector('.ai-block__badge')
    expect(badgeAfter).toBe(badgeBefore) // same element, patched in place
    expect(badgeAfter?.className).toBe('ai-block__badge')
  })

  it('is in its DrawnBlocks under its own id while drawn, and destroy() takes it out', () => {
    const drawnBlocks = new DrawnBlocks()
    const renderer = new AiBlockRenderer(blk(REPRESENTATIVE_ATTRS), undefined, undefined, { drawnBlocks })
    renderer.render()
    expect(drawnBlocks.of(REPRESENTATIVE_ATTRS.id)).toBe(renderer)
    renderer.destroy()
    expect(drawnBlocks.of(REPRESENTATIVE_ATTRS.id)).toBeNull()
  })
})

// ── The answer is a list of blocks ───────────────────────────────────────────
// The BODY is ProseMirror's contentDOM, filled from bodyMarkdown(), so what an
// answer projects into the document is the MARKDOWN its elements are.
//
// THE ORDINARY EXCHANGE IS BYTE-IDENTICAL. An answer of one prose element must
// render exactly the text that element carries, trimmed and nothing else — the
// projected PM content, and with it selection and copy, is then the same
// document it was when an answer was a string.

describe('AiBlockRenderer — the answer the body shows', () => {
  beforeAll(() => {
    clearInjectedStyles();
    /** @type {any} */ (globalThis).TipTap = /** @type {any} */ (globalThis).TipTap || {}
    Object.assign(/** @type {any} */ (globalThis).TipTap, { MarkdownIt })
  })
  afterAll(() => { delete /** @type {any} */ (globalThis).TipTap.MarkdownIt })
  afterEach(() => { document.body.innerHTML = '' })

  /** The markdown a COMPLETE block projects. @param {any} answer */
  const body = (answer) => new AiBlockRenderer(blk({ id: 'ai-a1b2', status: 'COMPLETE', answer })).bodyMarkdown()

  // The formula the body was rendered by before the answer became a list. Every
  // one-prose answer must still produce exactly this.
  /** @param {string} text */
  const asString = (text) => (text || '').trim()

  const SPANS = [
    'It parses the fence.',
    'It parses the fence.\n\n```js\nfunction f() { return 1 }\n```',
    '  leading and trailing whitespace  ',
    '# A heading\n\n- a\n- b\n',
    'a *literal* `---` and an [inline link](sieve://9f2b)',
    '',
    '   ',
  ]

  it('one prose element renders EXACTLY what the string form rendered', () => {
    for (const text of SPANS) expect(body(prose(text))).toBe(asString(text))
  })

  it('a bare string answer renders as the one prose element it is', () => {
    for (const text of SPANS) expect(body(text)).toBe(asString(text))
  })

  it('an unanswered block renders nothing at all, whatever shape the absence took', () => {
    for (const nothing of [undefined, null, [], '', '   ', 0, {}]) expect(body(nothing)).toBe('')
  })

  it('every element renders as the kind it is, in authored order, one span apiece', () => {
    const md = body([
      { kind: 'prose', attrs: { content: 'The pool was exhausted first.' } },
      { kind: 'code', attrs: { language: 'go', source: 'func backoff() {}' } },
      { kind: 'log', attrs: { source: '11:04 WARN pool exhausted' } },
      { kind: 'diagram', attrs: { diagramType: 'mermaid', source: 'graph TD\n  A --> B' } },
      { kind: 'reference', attrs: { uri: 'sieve://9f2b/0197', cache: { title: 'Retry RFC §4' } } },
      { kind: 'prose', attrs: { content: 'Raise the ceiling.' } },
    ])
    expect(md).toBe([
      'The pool was exhausted first.',
      '```go\nfunc backoff() {}\n```',
      '```\n11:04 WARN pool exhausted\n```',
      '```mermaid\ngraph TD\n  A --> B\n```',
      '[Retry RFC §4](sieve://9f2b/0197)',
      'Raise the ceiling.',
    ].join('\n\n'))
  })

  it('a fence around source that carries its own fence is longer than what is inside it', () => {
    const source = 'the RFC writes it as:\n```go\nmin(base<<attempt, ceiling)\n```'
    expect(body([{ kind: 'code', attrs: { language: 'go', source } }])).toBe('````go\n' + source + '\n````')
  })

  it('a reference with no cached title is labelled by its address, and one addressing nothing renders nothing', () => {
    expect(body([{ kind: 'reference', attrs: { uri: 'sieve://9f2b/0197' } }])).toBe('[sieve://9f2b/0197](sieve://9f2b/0197)')
    expect(body([{ kind: 'reference', attrs: {} }])).toBe('')
  })

  it('a link is well-formed however hostile its title and address are', () => {
    const md = body([{
      kind: 'reference',
      attrs: { uri: 'sieve://9f2b/notes (draft).md', cache: { title: 'a [bracketed] title' } },
    }])
    expect(md).toBe('[a \\[bracketed\\] title](<sieve://9f2b/notes (draft).md>)')
  })

  it('an element renders whatever text it carries when the kind is one this lens has no mapping for', () => {
    expect(body([{ kind: 'web-clip', attrs: { content: 'the clipped text', source: 'https://example.com' } }]))
      .toBe('the clipped text')
    expect(body([{ kind: 'mystery-kind', attrs: { source: 'literal text' } }])).toBe('literal text')
    expect(body([{ kind: 'mystery-kind', attrs: {} }])).toBe('')
  })

  it('an element that renders to nothing leaves no gap between the ones that do', () => {
    const md = body([
      { kind: 'prose', attrs: { content: 'first' } },
      { kind: 'code', attrs: { language: 'go', source: '   ' } },
      { kind: 'prose', attrs: { content: 'second' } },
    ])
    expect(md).toBe('first\n\nsecond')
  })

  it('junk in the list is dropped rather than drawn', () => {
    expect(body([null, 'a bare string', { attrs: { content: 'kindless' } }, { kind: 'prose', attrs: { content: 'real' } }]))
      .toBe('real')
  })

  // The body holds only the answer, or a failure's message when none landed;
  // the footer's status line says what the answer's state is, so neither is
  // ever drawn in the other. While thinking holds no block the root is marked
  // awaiting, which empties the body out of the way of the status line.
  it('the body is the answer or a failure, and the footer says the exchange is thinking, still thinking or was cut short', () => {
    const answer = prose('an answer arriving')
    const due = new Date(Date.now() + 10 * 60 * 1000).toISOString()
    const stale = new Date(Date.now() - 10 * 60 * 1000).toISOString()
    for (const [name, attrs, wantBody, wantStatus] of /** @type {[string, any, string, string][]} */ ([
      ['complete', { status: 'COMPLETE', answer }, 'an answer arriving', ''],
      ['running, nothing written', { status: 'PENDING' }, '', 'thinking'],
      ['running, blocks written', { status: 'DISPATCHED', jobDeadline: due, answer }, 'an answer arriving', 'still thinking'],
      ['given up on, nothing written', { status: 'DISPATCHED', jobDeadline: stale }, 'Request timed out. (Right-click to Retry)', ''],
      ['failed, nothing written', { status: 'ERROR', error: 'the CLI timed out' }, 'the CLI timed out', ''],
      ['given up on, blocks written', { status: 'DISPATCHED', jobDeadline: stale, answer }, 'an answer arriving', AiBlockRenderer.CUT_SHORT],
      ['failed, blocks written', { status: 'ERROR', error: 'the CLI failed', answer }, 'an answer arriving', AiBlockRenderer.CUT_SHORT],
      ['timed out, blocks written', { status: 'TIMEOUT', error: 'cli timeout', answer }, 'an answer arriving', AiBlockRenderer.CUT_SHORT],
      ['stopped, nothing written', { status: 'STOPPED' }, AiBlockRenderer.STOPPED_BODY, ''],
      ['stopped, blocks written', { status: 'STOPPED', answer }, 'an answer arriving', AiBlockRenderer.STOPPED],
    ])) {
      const { renderer, dom } = mount({ id: 'ai-a1b2', ...attrs })
      expect(renderer.bodyMarkdown(), name).toBe(wantBody)
      expect(renderer.statusLine(), name).toBe(wantStatus)
      const status = /** @type {HTMLElement} */ (dom.querySelector('.sieve-block__footer .ai-block__status'))
      expect(status.textContent, name).toBe(wantStatus)
      expect(status.style.display, name).toBe(wantStatus ? '' : 'none')
      expect(dom.querySelector('.sieve-block__content')?.textContent, name).not.toContain('thinking')
      expect(dom.classList.contains('ai-block--awaiting'), name).toBe(wantStatus === 'thinking')
    }
  })

  // Stop shows beside the status while the job runs, and only to a renderer that
  // can stop the block: one drawn to work on, from its container, under a host
  // with an editor.
  it.each([
    ['running', { status: 'DISPATCHED' }, 'writable', true],
    ['running, read-only', { status: 'DISPATCHED' }, 'read-only', false],
    ['running, with no provider', { status: 'DISPATCHED' }, 'none', false],
    ['running, under a host with no editor', { status: 'DISPATCHED' }, 'no editor', false],
    ['waiting to run', { status: 'PENDING' }, 'writable', false],
    ['given up on', { status: 'DISPATCHED', jobDeadline: new Date(Date.now() - 10 * 60 * 1000).toISOString() }, 'writable', false],
    ['stopped', { status: 'STOPPED' }, 'writable', false],
    ['complete', { status: 'COMPLETE' }, 'writable', false],
  ])('Stop, %s: offered %s', (_name, attrs, provided, offered) => {
    const provider = provided === 'none' ? undefined : /** @type {any} */ ({ getUuid: () => DOC })
    const host = new FakeLensHost({ editor: provided !== 'no editor' })
    const renderer = new AiBlockRenderer(blk({ id: 'ai-s1', jobDeadline: new Date(Date.now() + 60 * 1000).toISOString(), ...attrs }), provider, null, { readOnly: provided === 'read-only', lensHost: host })
    const dom = renderer.render()
    const stop = /** @type {HTMLElement} */ (dom.querySelector('.sieve-block__footer .ai-block__stop'))
    expect(stop.hidden).toBe(!offered)
    if (!offered) return
    const button = /** @type {HTMLButtonElement} */ (stop.querySelector('button'))
    expect([button.title, button.getAttribute('aria-label'), button.textContent, !!button.querySelector('svg rect')]).toEqual(['Stop', 'Stop', '', true])
    button.click()
    expect(host.editor?.StopBlockJob.mock.calls).toEqual([[DOC, 'ai-s1']])
  })

  it('Stop goes once the job stops', () => {
    const provider = /** @type {any} */ ({ getUuid: () => DOC })
    const due = new Date(Date.now() + 60 * 1000).toISOString()
    const renderer = new AiBlockRenderer(blk({ id: 'ai-s2', status: 'DISPATCHED', jobDeadline: due }), provider, null, { lensHost: new FakeLensHost() })
    const dom = renderer.render()
    renderer.update(blk({ id: 'ai-s2', status: 'STOPPED', jobDeadline: due }))
    expect(/** @type {HTMLElement} */ (dom.querySelector('.ai-block__stop')).hidden).toBe(true)
  })

  it('the status line goes when the answer settles', () => {
    const answer = prose('an answer arriving')
    const { renderer, dom } = mount({ id: 'ai-a1b2', status: 'DISPATCHED', jobDeadline: new Date(Date.now() + 60 * 1000).toISOString(), answer })
    renderer.update(blk({ id: 'ai-a1b2', status: 'COMPLETE', answer }))
    expect(/** @type {HTMLElement} */ (dom.querySelector('.ai-block__status')).style.display).toBe('none')
  })

  it('the drawn body carries the answer the list composed', () => {
    const { renderer } = mount({
      ...REPRESENTATIVE_ATTRS,
      answer: [
        { kind: 'prose', attrs: { content: 'The pool was exhausted first.' } },
        { kind: 'code', attrs: { language: 'go', source: 'func backoff() {}' } },
      ],
    })
    const content = renderer.body
    expect(content?.textContent).toContain('The pool was exhausted first.')
    expect(content?.querySelector('code')?.textContent).toContain('func backoff() {}')
  })
})

// ── Attachments ──────────────────────────────────────────────────────────────
// The ai-block renders the documents its question attached, as chips in the
// FOOTER region — the same place the composer puts them.
//
// The ROW (.ai-block__attachments) is ai-block's; the CHIP inside it is the
// shared ReferenceChip, which owns its own class. What is tested here is
// ai-block's MAPPING onto it — which field labels a chip, what makes one
// dangling, when the row hides. The component's own contract is
// reference-chip.test.js.

describe('AiBlockRenderer — the attachment chip row', () => {
  /** @type {HTMLStyleElement} */ let rootVars

  beforeAll(() => {
    clearInjectedStyles();
    /** @type {any} */ (globalThis).TipTap = /** @type {any} */ (globalThis).TipTap || {}
    Object.assign(/** @type {any} */ (globalThis).TipTap, { MarkdownIt })
  })
  afterAll(() => { delete /** @type {any} */ (globalThis).TipTap.MarkdownIt })
  beforeEach(() => { rootVars = installBareThemeVars() })
  afterEach(() => { rootVars.remove(); document.body.innerHTML = '' })

  const withAttachments = (attachments) => ({ ...REPRESENTATIVE_ATTRS, attachments })

  it('renders one chip per attachment, labelled with the cached title', () => {
    const { dom } = mount(withAttachments([
      { uri: 'container:9f2b', title: 'Auth Design' },
      { uri: 'container:1a2b', title: 'Retry RFC' },
    ]))
    const chips = dom.querySelectorAll('.sieve-reference-chip')
    expect(chips.length).toBe(2)
    expect(chips[0].textContent).toContain('Auth Design')
    expect(chips[0].getAttribute('data-uri')).toBe('container:9f2b')
    expect(chips[1].textContent).toContain('Retry RFC')
  })

  it('duplicate titles stay two distinct chips — the ADDRESS is the identity', () => {
    const { dom } = mount(withAttachments([
      { uri: 'container:aaa', title: 'Notes' },
      { uri: 'container:bbb', title: 'Notes' },
    ]))
    const chips = dom.querySelectorAll('.sieve-reference-chip')
    expect(Array.from(chips).map((c) => c.getAttribute('data-uri'))).toEqual(['container:aaa', 'container:bbb'])
  })

  it('an ai-block with no attachments renders no row at all (absent IS the empty case)', () => {
    const { dom } = mount(REPRESENTATIVE_ATTRS)
    expect(dom.querySelectorAll('.sieve-reference-chip').length).toBe(0)
    const row = dom.querySelector('.ai-block__attachments')
    expect(/** @type {HTMLElement} */ (row).style.display).toBe('none')
  })

  it('a chip with nothing left to show renders MISSING — dangling is a normal state', () => {
    const { dom } = mount(withAttachments([{ uri: 'container:gone' }]))
    const chip = /** @type {HTMLElement} */ (dom.querySelector('.sieve-reference-chip'))
    expect(chip.className).toContain('sieve-reference-chip--missing')
    // Falls back to the address so the chip is still identifiable, never blank.
    expect(chip.textContent).toContain('container:gone')
  })

  it('clicking a chip reports the address to whoever registered for it (no window reach)', () => {
    const { renderer, dom } = mount(withAttachments([{ uri: 'container:9f2b', title: 'Auth Design' }]))
    /** @type {string[]} */ const opened = []
    const off = renderer.onOpenAttachment((uri) => opened.push(uri))

    const chip = /** @type {HTMLElement} */ (dom.querySelector('.sieve-reference-chip'))
    chip.click()
    expect(opened).toEqual(['container:9f2b'])

    off()
    chip.click()
    expect(opened).toEqual(['container:9f2b'])   // unsubscribed
  })

  it('update() re-fills the chip row in place when server truth arrives', () => {
    const { renderer, dom } = mount(REPRESENTATIVE_ATTRS)
    const rowBefore = dom.querySelector('.ai-block__attachments')
    expect(dom.querySelectorAll('.sieve-reference-chip').length).toBe(0)

    renderer.update(blk(withAttachments([{ uri: 'container:9f2b', title: 'Auth Design' }])))

    expect(dom.querySelector('.ai-block__attachments')).toBe(rowBefore)  // same element
    expect(dom.querySelectorAll('.sieve-reference-chip').length).toBe(1)
  })

  it('the row is not editable — it is chrome inside a PM-managed block', () => {
    const { dom } = mount(withAttachments([{ uri: 'container:9f2b', title: 'Auth Design' }]))
    const row = /** @type {HTMLElement} */ (dom.querySelector('.sieve-block__footer > .ai-block__attachments'))
    expect(row.getAttribute('contenteditable')).toBe('false')
    expect(dom.querySelector('.sieve-block__footer')?.getAttribute('contenteditable')).toBe('false')
  })
})

// ── Dangling attachments ─────────────────────────────────────────────────────
// An attachment persists {uri, title} and nothing else, so a chip whose target
// document was deleted goes on showing the cached title. Given an AddressStatus
// the renderer ASKS, and greys the chip when the answer is "that resolves to
// nothing", keeping the title readable: orphaned but readable, never an error.
//
// The renderer stays transport-blind — it holds an oracle with a remembered
// verdict and an ask, and never learns there is an app behind one.

describe('AiBlockRenderer — a chip whose target is gone', () => {
  /** @type {HTMLStyleElement} */ let rootVars

  beforeAll(() => {
    clearInjectedStyles();
    /** @type {any} */ (globalThis).TipTap = /** @type {any} */ (globalThis).TipTap || {}
    Object.assign(/** @type {any} */ (globalThis).TipTap, { MarkdownIt })
  })
  afterAll(() => { delete /** @type {any} */ (globalThis).TipTap.MarkdownIt })
  beforeEach(() => { rootVars = installBareThemeVars() })
  afterEach(() => { rootVars.remove(); document.body.innerHTML = '' })

  const AUTH = { uri: 'container:9f2b', title: 'Auth Design' }
  const withAttachments = (attachments) => ({ ...REPRESENTATIVE_ATTRS, attachments })

  /**
   * A stub AddressStatus: the same two-method contract, no wire, and the same
   * TIMING — a verdict lands only when the probe settles, which is what makes
   * the no-flicker assertion below meaningful. It deliberately does NOT memoise
   * its probes: capping them is the RENDERER's half of the discipline, and
   * `probes` is how that is counted.
   */
  function fakeAddresses(answers) {
    return {
      probes: /** @type {string[]} */ ([]),
      verdicts: new Map(),
      stateOf(uri) { return this.verdicts.get(uri) || 'unknown' },
      check(uri) {
        this.probes.push(uri)
        return Promise.resolve(answers[uri] || 'live').then((state) => {
          this.verdicts.set(uri, state)
          return state
        })
      },
    }
  }

  /** Drains the microtask queue the probes and their redraws run on. */
  const settled = () => new Promise((resume) => setTimeout(resume, 0))

  const chipOf = (dom) => /** @type {HTMLElement} */ (dom.querySelector('.sieve-reference-chip'))

  it('renders NORMALLY until the answer arrives — a block never flickers through dangling', () => {
    const { renderer, dom } = mount(withAttachments([AUTH]))
    renderer.probeAttachmentsWith(/** @type {any} */ (fakeAddresses({ 'container:9f2b': 'dangling' })))
    // Synchronously, before the probe settles: nothing has been answered yet.
    expect(chipOf(dom).className).not.toContain('sieve-reference-chip--missing')
  })

  it('greys the chip once the address answers DANGLING, keeping the cached title', async () => {
    const { renderer, dom } = mount(withAttachments([AUTH]))
    renderer.probeAttachmentsWith(/** @type {any} */ (fakeAddresses({ 'container:9f2b': 'dangling' })))
    await settled()

    const chip = chipOf(dom)
    expect(chip.className).toContain('sieve-reference-chip--missing')
    expect(chip.textContent).toContain('Auth Design')          // orphaned but READABLE
    expect(chip.getAttribute('title')).toContain('no longer available')
    expect(chip.getAttribute('data-uri')).toBe('container:9f2b')   // and still clickable
  })

  it('leaves a LIVE address alone', async () => {
    const { renderer, dom } = mount(withAttachments([AUTH]))
    renderer.probeAttachmentsWith(/** @type {any} */ (fakeAddresses({ 'container:9f2b': 'live' })))
    await settled()

    const chip = chipOf(dom)
    expect(chip.className).not.toContain('sieve-reference-chip--missing')
    expect(chip.getAttribute('title')).toBe('container:9f2b')
  })

  it('greys only the chip whose target is gone', async () => {
    const { renderer, dom } = mount(withAttachments([AUTH, { uri: 'container:1a2b', title: 'Retry RFC' }]))
    renderer.probeAttachmentsWith(/** @type {any} */ (fakeAddresses({ 'container:9f2b': 'dangling' })))
    await settled()

    const chips = dom.querySelectorAll('.sieve-reference-chip')
    expect(chips[0].className).toContain('sieve-reference-chip--missing')
    expect(chips[1].className).not.toContain('sieve-reference-chip--missing')
  })

  it('a redraw asks NOTHING further — the verdict is remembered, not re-fetched', async () => {
    const { renderer, dom } = mount(withAttachments([AUTH]))
    const addresses = fakeAddresses({ 'container:9f2b': 'dangling' })
    renderer.probeAttachmentsWith(/** @type {any} */ (addresses))
    await settled()
    expect(addresses.probes).toEqual(['container:9f2b'])

    // Every keystroke inside the document redraws the block. None of them may
    // reach the oracle again — that is the whole cost discipline.
    for (let i = 0; i < 5; i++) renderer.update(blk(withAttachments([AUTH])))
    await settled()

    expect(addresses.probes).toEqual(['container:9f2b'])
    expect(chipOf(dom).className).toContain('sieve-reference-chip--missing')
  })

  it('an attachment arriving later is probed on the update that brings it', async () => {
    const { renderer, dom } = mount(REPRESENTATIVE_ATTRS)
    const addresses = fakeAddresses({ 'container:9f2b': 'dangling' })
    renderer.probeAttachmentsWith(/** @type {any} */ (addresses))
    expect(addresses.probes).toEqual([])         // nothing attached yet

    renderer.update(blk(withAttachments([AUTH])))
    await settled()

    expect(addresses.probes).toEqual(['container:9f2b'])
    expect(chipOf(dom).className).toContain('sieve-reference-chip--missing')
  })

  it('without an oracle the row renders exactly as it did before #82', () => {
    const { dom } = mount(withAttachments([AUTH]))
    const chip = chipOf(dom)
    expect(chip.className).not.toContain('sieve-reference-chip--missing')
    expect(chip.textContent).toContain('Auth Design')
  })
})

// ── The question's @mentions ─────────────────────────────────────────────────
// The literal `@Auth Design` inside the rendered question is marked with the
// SAME accent its footer chip carries, so the inline mention and the chip read
// as one object. Only titles this block actually attached are marked — the data
// is the matcher, never a `@\w+` regex.

describe('AiBlockRenderer — @mentions inside the question', () => {
  /** @type {HTMLStyleElement} */ let rootVars

  beforeAll(() => {
    clearInjectedStyles();
    /** @type {any} */ (globalThis).TipTap = /** @type {any} */ (globalThis).TipTap || {}
    Object.assign(/** @type {any} */ (globalThis).TipTap, { MarkdownIt })
  })
  afterAll(() => { delete /** @type {any} */ (globalThis).TipTap.MarkdownIt })
  beforeEach(() => { rootVars = installBareThemeVars() })
  afterEach(() => { rootVars.remove(); document.body.innerHTML = '' })

  /** @param {Element|null} title */
  const mentions = (title) => Array.from(title?.querySelectorAll('.ai-block__mention') || []).map((m) => m.textContent)
  /** @param {HTMLElement} dom */
  const heading = (dom) => dom.querySelector('.sieve-block__heading')

  it('marks the attached title where it appears in the question, prose untouched', () => {
    const { dom } = mount({
      ...REPRESENTATIVE_ATTRS,
      question: 'How does @Auth Design handle retries?',
      attachments: [{ uri: 'container:9f2b', title: 'Auth Design' }],
    })
    const title = heading(dom)
    expect(mentions(title)).toEqual(['@Auth Design'])
    expect(title?.textContent?.trim()).toBe('How does @Auth Design handle retries?')
  })

  it('marks every occurrence — two attachments sharing a title mark both tokens', () => {
    const { dom } = mount({
      ...REPRESENTATIVE_ATTRS,
      question: 'Does @Notes agree with @Notes?',
      attachments: [{ uri: 'container:aaa', title: 'Notes' }, { uri: 'container:bbb', title: 'Notes' }],
    })
    expect(mentions(heading(dom))).toEqual(['@Notes', '@Notes'])
  })

  it('marks NOTHING that is not attached — an email, an unattached name, a stray @', () => {
    const { dom } = mount({
      ...REPRESENTATIVE_ATTRS,
      question: 'Mail stephen@example.com, ask @Retry RFC, mind the @ sign',
      attachments: [{ uri: 'container:9f2b', title: 'Auth Design' }],
    })
    expect(mentions(heading(dom))).toEqual([])
  })

  it('does not disturb the question\'s markdown rendering, and skips code spans', () => {
    const { dom } = mount({
      ...REPRESENTATIVE_ATTRS,
      question: '**Compare** `@Auth Design` with @Auth Design',
      attachments: [{ uri: 'container:9f2b', title: 'Auth Design' }],
    })
    const title = heading(dom)
    expect(title?.querySelector('strong')?.textContent).toBe('Compare')
    expect(title?.querySelector('code')?.textContent).toBe('@Auth Design')
    expect(mentions(title)).toEqual(['@Auth Design'])
    expect(title?.querySelector('code')?.querySelector('.ai-block__mention')).toBeNull()
  })

  it('an HTML-shaped title renders as INERT TEXT — no node is ever built from it (SEC-B #48)', () => {
    const evil = '<img src=x onerror="alert(1)">'
    const { dom } = mount({
      ...REPRESENTATIVE_ATTRS,
      question: 'What does @' + evil + ' say?',
      attachments: [{ uri: 'container:evil', title: evil }],
    })
    document.body.appendChild(dom)
    const title = heading(dom)
    expect(dom.querySelector('img')).toBeNull()
    expect(document.querySelectorAll('img').length).toBe(0)
    expect(mentions(title)).toEqual(['@' + evil])
    expect(title?.textContent?.trim()).toBe('What does @' + evil + ' say?')
  })

  it('only the QUESTION is marked — the answer is prose the AI wrote', () => {
    const { renderer, dom } = mount({
      ...REPRESENTATIVE_ATTRS,
      question: 'Summarise @Auth Design',
      answer: prose('The @Auth Design note says retries are capped.'),
      attachments: [{ uri: 'container:9f2b', title: 'Auth Design' }],
    })
    expect(mentions(heading(dom))).toEqual(['@Auth Design'])
    // The ANSWER body specifically: a prose element drawn inside the question
    // wears the framework's content class too, so the class alone names both.
    expect(/** @type {HTMLElement} */ (renderer.body).querySelectorAll('.ai-block__mention').length).toBe(0)
  })

  it('update() marks the question when the server\'s attachments arrive after the block', () => {
    const { renderer, dom } = mount({ ...REPRESENTATIVE_ATTRS, status: 'PENDING', question: 'Summarise @Auth Design' })
    expect(mentions(heading(dom))).toEqual([])

    renderer.update(blk({
      ...REPRESENTATIVE_ATTRS,
      question: 'Summarise @Auth Design',
      attachments: [{ uri: 'container:9f2b', title: 'Auth Design' }],
    }))
    expect(mentions(heading(dom))).toEqual(['@Auth Design'])
  })

  it('a question with no attachments renders exactly as it did before the marking existed', () => {
    const { dom } = mount({ ...REPRESENTATIVE_ATTRS, question: 'What about @Auth Design?' })
    const title = heading(dom)
    expect(mentions(title)).toEqual([])
    expect(title?.textContent?.trim()).toBe('What about @Auth Design?')
  })
})

// ── The question list drives the block's three affordances ───────────────────
// The question is folded once and read in three places: what it is ABOUT
// becomes the chain the hover glow walks, what it was HANDED becomes the footer
// chip row (and the marks on the `@Title` tokens inside the question), and what
// it IS is drawn in the title region. This is where the block's own reading of
// those slots is pinned; how the drawn list LOOKS is question-list-view.test.js.

describe('AiBlockRenderer — the question drives the chain, the chips and the title', () => {
  /** @type {HTMLStyleElement} */ let rootVars

  beforeAll(() => {
    clearInjectedStyles();
    /** @type {any} */ (globalThis).TipTap = /** @type {any} */ (globalThis).TipTap || {}
    Object.assign(/** @type {any} */ (globalThis).TipTap, { MarkdownIt })
  })
  afterAll(() => { delete /** @type {any} */ (globalThis).TipTap.MarkdownIt })
  beforeEach(() => { rootVars = installBareThemeVars() })
  afterEach(() => { rootVars.remove(); document.body.innerHTML = '' })

  const LEAF = '0198c1a0-0000-7000-8000-000000000010'
  const OTHER = '0198c1a0-ffff-7000-8000-0000000000ff'
  /** @param {string} uri @param {string} rel @param {string} [title] */
  const ref = (uri, rel, title) => ({
    kind: 'reference',
    attrs: title ? { uri, rel, cache: { title } } : { uri, rel },
  })

  it('the chain names the local targets, and only those', () => {
    const { dom } = mount({
      ...REPRESENTATIVE_ATTRS,
      ref: '',
      question: [
        ref('sieve://' + DOC, 'target'),
        ref('sieve://' + DOC + '/' + LEAF, 'target'),
        ref('sieve://' + OTHER + '/x', 'target'),
      ],
    }, DOC)
    expect(dom.getAttribute('data-ai-ref')).toBe('doc,' + LEAF)
  })

  it('a question about nothing names no chain — detached is an absence', () => {
    const { dom } = mount({ ...REPRESENTATIVE_ATTRS, ref: '', question: [{ kind: 'prose', attrs: { content: 'why?' } }] }, DOC)
    expect(dom.getAttribute('data-ai-ref')).toBe('')
  })

  it("update() re-stamps the chain when the block's question arrives", () => {
    const { renderer, dom } = mount({ ...REPRESENTATIVE_ATTRS, ref: '', question: [] }, DOC)
    expect(dom.getAttribute('data-ai-ref')).toBe('')
    renderer.update(blk({ ...REPRESENTATIVE_ATTRS, ref: '', question: [ref('sieve://' + DOC + '/' + LEAF, 'target')] }))
    expect(dom.getAttribute('data-ai-ref')).toBe(LEAF)
  })

  it('the attach-role elements are the footer chips, labelled by their cached title', () => {
    const { dom } = mount({
      ...REPRESENTATIVE_ATTRS,
      question: [
        ref('sieve://' + DOC, 'target'),
        { kind: 'prose', attrs: { content: 'How does @Auth Design handle retries?' } },
        ref('sieve://' + OTHER, 'attach', 'Auth Design'),
        ref('sieve://0198c1a0-bbbb-7000-8000-0000000000bb', 'quote', 'Rate Limits'),
      ],
    }, DOC)
    const row = /** @type {HTMLElement} */ (dom.querySelector('.ai-block__attachments'))
    const chips = row.querySelectorAll('.sieve-reference-chip')
    // The unrecognised role falls to the address, which is elsewhere: attached.
    expect(Array.from(chips).map((c) => c.querySelector('.sieve-reference-chip__label')?.textContent)).toEqual(['Auth Design', 'Rate Limits'])
    expect(row.style.display).toBe('flex')
  })

  it("marks the `@Title` of a document the question's own elements attached", () => {
    const { dom } = mount({
      ...REPRESENTATIVE_ATTRS,
      question: [
        { kind: 'prose', attrs: { content: 'How does @Auth Design handle retries?' } },
        ref('sieve://' + OTHER, 'attach', 'Auth Design'),
      ],
    }, DOC)
    const marks = Array.from(dom.querySelectorAll('.sieve-block__heading .ai-block__mention')).map((m) => m.textContent)
    expect(marks).toEqual(['@Auth Design'])
  })

  it('an unchanged question is not redrawn on every update', () => {
    const question = [{ kind: 'prose', attrs: { content: 'why?' } }]
    const { renderer, dom } = mount({ ...REPRESENTATIVE_ATTRS, question }, DOC)
    const drawn = dom.querySelector('.ai-block__element')
    for (let i = 0; i < 5; i++) renderer.update(blk({ ...REPRESENTATIVE_ATTRS, status: 'PENDING', question }))
    expect(dom.querySelector('.ai-block__element')).toBe(drawn)   // the same node, never rebuilt
  })

  it('destroy() releases what the question list composed', () => {
    const { renderer } = mount({
      ...REPRESENTATIVE_ATTRS,
      question: [{ kind: 'log', attrs: { source: 'a\nb' } }],
    }, DOC)
    expect(() => renderer.destroy()).not.toThrow()
  })
})
