// ask-panel.test.js — the Ask panel as a PERMANENT Workspace child
// (shell/ask-panel.js), constructed once, wiring the STRUCTURAL #ask-panel DOM
// (index.html) — never rebuilding it. It owns the target-chip debounce, the
// focus round-trip (ws.getSelectionContext/setPosition), the pinned flag, and
// the ws.onSelectionUpdate subscription. On SEND it targets ws.activeAskableLens()
// — the active lens when it publishes `ask` — and calls the ONE lens seam
// (lens.askAi), never a workspace proxy.
//
// #118 fix round 4: the panel has no header — no label, no ✕ button. The box
// floats, and what it "is asking about" is shown ONLY by the footer's target
// chip; #dismiss is reached via Escape and the View-menu pin toggle.
//
// #118: the message is written in a COMPOSER MOUNT, so what these drive is that
// socket's verbs — read, harvest, submit, reset — and never a textarea. The
// draft's own plumbing is composer-mount.test.js's and the picker's is
// trigger-host-editor.test.js's; what is pinned HERE is the panel, which the
// swap was required to leave intact: the same open/close/pin, the same target
// chips, the same dispatch.

// FIRST: the panel now builds a ComposerMount, so importing it evaluates the
// lens chain, whose side-effect extension modules read the vendor bag as they
// load. Nothing here mounts a lens — the socket is injected — but the import
// still has to resolve.
import './helpers/seed-vendor.js'
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import fs from 'node:fs'
import path from 'node:path'
import { AskPanel } from '../src/static/shell/ask-panel.js'
import { CommandService } from '../src/static/shell/command-service.js'
import { ComposerMount } from '../src/static/shell/composer-mount.js'
import { InMemoryContainerProvider } from '../src/static/container/in-memory-container-provider.js'
import { QuestionList } from '../src/static/renderers/question-list.js'
import { ChatLens } from '../src/static/lens/chat/chat-lens.js'
import { ComposerEditor } from '../src/static/lens/document-editor/composer/composer-editor.js'
import { Ident } from '../src/static/ident/ident.js'
// GLOW DROPPED (P4.B) regression guard: ask-panel.js does NOT import these — the
// mock exists purely as a trip-wire so a future re-coupling would be caught here.
vi.mock('../src/static/lens/document-editor/surfaces/ai-target-decoration.js', () => ({
  setAiTargetGlow: vi.fn(), clearAiTargetGlow: vi.fn(), AiTargetDecoration: {},
}))
import { setAiTargetGlow } from '../src/static/lens/document-editor/surfaces/ai-target-decoration.js'

// Builds the structural #ask-panel exactly as index.html renders it (the child
// wires this, never rebuilds it), after the #session-layout state element that
// carries the persisted pin. The panel has no header — the box floats,
// carrying its own drag handle as its first child. The composer's fixture is a
// bare div: what mounts into it is the lens's business, not the panel's.
function mountPanelDom({ open = false, pinned = false } = {}) {
  document.body.innerHTML = `
    <div id="session-layout" data-askpanel="${pinned ? 'on' : 'off'}"></div>
    <div id="ask-panel" class="ask-panel ${open ? 'is-open' : ''}">
      <div class="ask-composer">
        <div class="ask-handle"></div>
        <div class="ask-popup__input"></div>
        <div class="ask-popup__footer">
          <button class="ask-popup__send">Send</button>
        </div>
      </div>
    </div>`
  return document.getElementById('ask-panel')
}

// Swaps in a fresh #session-layout as htmx does on the session refetch.
function repin(pinned) {
  const layout = document.createElement('div')
  layout.id = 'session-layout'
  layout.dataset.askpanel = pinned ? 'on' : 'off'
  document.getElementById('session-layout').replaceWith(layout)
  layout.dispatchEvent(new window.CustomEvent('htmx:load', { bubbles: true }))
}

/**
 * A stand-in for the draft socket: the ComposerMount verbs the panel uses, over
 * a plain string for the authored text and a REAL draft container for what the
 * message has attached — an attachment is a block of the draft, so a double
 * that kept it in a list would not be one. `harvest()` mirrors the real walk
 * closely enough for the panel's decisions — one prose element per
 * blank-line-separated block, then the container's own elements — and a test
 * needing a draft with structure in it pins the body with `compose`. Each
 * place the panel names keeps a draft of its own, as the real mount's do.
 */
function fakeComposer() {
  let focused = false
  let place = ''
  /** @type {Map<string, {value: string, elements: any[]|null, provider: InMemoryContainerProvider}>} */
  const drafts = new Map()
  const fresh = () => ({ value: '', elements: /** @type {any[]|null} */ (null), provider: new InMemoryContainerProvider() })
  const draft = () => {
    let d = drafts.get(place)
    if (!d) { d = fresh(); drafts.set(place, d) }
    return d
  }
  /** @type {Array<() => void>} */ const submits = []
  /** @type {Array<() => void>} */ const changes = []
  /** @type {Array<(c: any) => void>} */ const mentions = []
  /** @type {Array<(title: string) => void>} */ const detaches = []
  /** @type {Array<() => void>} */ const clears = []
  /** What this stand-in publishes about itself. A test that wants a narrower
   *  draft rewrites it before the panel opens — the hint row is derived from it,
   *  never from a list the panel keeps. */
  const caps = { markdown: true, mentions: true, commands: true, blocks: false }
  return {
    opened: 0,
    /** how many drafts were retired, sent or cleared */
    resets: 0,
    /** @type {(() => any)|null} where the panel said Up reads what was asked */
    recalled: null,
    /** @type {string[]} the titles the panel last told the draft to mark */
    marked: [],
    /** @type {string|null} the verb the panel last told the draft to mark */
    verb: null,
    /** @type {any[]} the elements the panel put into the draft, in order */
    inserted: [],
    caps,
    open() { this.opened++ },
    capabilities() { return this.opened ? this.caps : null },
    setMentionTitles(titles) { this.marked = Array.from(titles || []) },
    setCommandVerb(verb) { this.verb = verb || null },
    focus() { focused = true },
    hasFocus: () => focused,
    blur() { focused = false },
    read: () => draft().value,
    insert(...elements) {
      for (const element of elements) {
        this.inserted.push(element)
        draft().provider.requestAddBlock(element.kind, Object.assign({}, element.attrs))
      }
      changes.forEach((f) => f())
    },
    cut(start, end) { const d = draft(); d.value = d.value.slice(0, start) + d.value.slice(end); changes.forEach((f) => f()) },
    get provider() { return draft().provider },
    get place() { return place },
    setPlace(next) { place = next || '' },
    forget(gone) { drafts.delete(gone || '') },
    harvest() {
      const d = draft()
      const body = d.elements || d.value.split('\n\n').map((t) => t.trim()).filter(Boolean)
        .map((content, i) => ({ kind: 'prose', attrs: { id: 'b' + i, content } }))
      // The container holds the attachments and nothing else here, so the REAL
      // walk over it is exactly the attachment half of the harvest.
      return body.concat(ComposerMount.elementsOf(d.provider))
    },
    // A draft is a LIFETIME: retiring one hands back a different container, which
    // is what makes the attachments die with the message.
    reset() { this.resets++; drafts.set(place, fresh()) },
    recallFrom(source) { this.recalled = source },
    /** @type {((payload: any) => Promise<boolean>)|null} who the panel said places a paste's blocks */
    draftPaste: null,
    draftPasteWith(fn) { this.draftPaste = fn },
    onSubmit(fn) { submits.push(fn); return () => {} },
    onChanged(fn) { changes.push(fn); return () => {} },
    onMention(fn) { mentions.push(fn); return () => {} },
    onDetachRequest(fn) { detaches.push(fn); return () => {} },
    onClearRequest(fn) { clears.push(fn); return () => {} },

    // ── What the harness drives ──────────────────────────────────────────────
    /** Writes the whole message and fires the change stream, as an edit does. */
    type(next) { draft().value = next; changes.forEach((f) => f()) },
    /** Pins an exact harvest, for a draft with structure in it. Writing IS an
     *  edit, so it fires the change stream exactly as `type` does. */
    compose(list) {
      const d = draft()
      d.elements = list
      d.value = list.map((e) => e.attrs.content || e.attrs.source || '').join('\n\n')
      changes.forEach((f) => f())
    },
    /** The Mod+Enter the lens claimed. */
    submit() { submits.forEach((f) => f()) },
    /** The draft's menu asking for the document named by a token to be detached. */
    askDetach(title) { detaches.forEach((f) => f(title)) },
    /** The draft's menu asking for the whole message to be retired. */
    askClear() { clears.forEach((f) => f()) },
    /** A `@` candidate accepted in the draft: the echo lands in the text and the
     *  candidate reaches the panel's manifest, exactly as the surface does it. */
    mention(candidate, message) {
      draft().value = message == null ? '@' + candidate.title : message
      mentions.forEach((f) => f(candidate))
      changes.forEach((f) => f())
    },
  }
}

/** One prose element, as the composer harvests a one-line message. */
const prose = (content, id = 'b0') => ({ kind: 'prose', attrs: { id, content } })

// A fake editor exposing exactly the surface the AskPanel touches. P4.E: the
// panel reaches TipTap ONLY through editor methods now — the fake deliberately
// has NO `tiptap` handle, so any reach would read undefined and fail loudly.
function fakeEditor(target = { kind: 'block', ref: 'co-9', label: 'Code Block' }, mode = 'wysiwyg') {
  const context = { target, caret: 1, range: { from: 1, to: 4 } }
  return {
    mode,
    askAi: vi.fn(() => Promise.resolve()),
    getSelectionContext: vi.fn(() => context),
    _context: context,
  }
}

// A fake workspace with a live selection stream + active editor + focus round-trip.
function fakeWorkspace(editor) {
  const subs = []
  return {
    _editor: editor,
    /** The mount the active tab holds — the host end of the container facade. */
    _mount: null,
    get activeTab() {
      return this._editor ? { editor: this._editor, mount: this._mount } : null
    },
    activeBlockEditor() { return this._editor || null },
    activeAskableLens() { return this._editor || null },
    onSelectionUpdate: (fn) => { subs.push(fn); return () => {} },
    onActiveTabChanged: () => () => {},
    emit: (ctx) => subs.forEach((fn) => fn(ctx)),
    getSelectionContext: vi.fn(() => (editor ? editor.getSelectionContext() : null)),
    setPosition: vi.fn(),
  }
}

/** The panel over a driveable draft. Every test builds it this way, so the
 *  socket is always the thing being typed into. */
function build(ws, { commands, badges, mentions } = {}) {
  const composer = fakeComposer()
  const panel = new AskPanel(ws, commands, badges, mentions, /** @type {any} */ (composer))
  return { panel, composer }
}

/** A bare keydown for a lens's `claimKey`. @param {string} key */
const A_KEY = (key) => /** @type {any} */ ({ key, shiftKey: false, altKey: false, ctrlKey: false, metaKey: false })

const send = () => /** @type {HTMLElement} */ (document.querySelector('.ask-popup__send')).click()
const escape = () => document.getElementById('ask-panel').dispatchEvent(
  new window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))

beforeEach(() => {
  vi.mocked(setAiTargetGlow).mockClear()
})
afterEach(() => {
  document.body.innerHTML = ''
  vi.useRealTimers()
})

describe('AskPanel — DOM wiring + open/close/toggle', () => {
  it('null-guards a missing #ask-panel (constructor no-ops, verbs safe)', () => {
    document.body.innerHTML = ''
    const { panel } = build(fakeWorkspace(fakeEditor()))
    expect(() => { panel.open(); panel.close(); panel.toggle() }).not.toThrow()
  })

  it('open() sets .is-open, seeds the target chip, brings up the draft and focuses it', () => {
    vi.useFakeTimers()
    const el = mountPanelDom()
    const ws = fakeWorkspace(fakeEditor({ kind: 'block', ref: 'co-9', label: 'Code Block' }))
    const { panel, composer } = build(ws)
    panel.open()
    expect(el.classList.contains('is-open')).toBe(true)
    expect(composer.opened).toBe(1)
    vi.runAllTimers()
    expect(el.querySelector('.ask-target-chip__label').textContent).toBe('Code Block')
    expect(composer.hasFocus()).toBe(true)
  })

  it('re-opening returns to the draft being written — close KEEPS it', () => {
    vi.useFakeTimers()
    mountPanelDom()
    const { panel, composer } = build(fakeWorkspace(fakeEditor()))
    panel.open()
    vi.runAllTimers()
    composer.type('half a question')
    panel.close()
    composer.blur()
    panel.open()
    expect(composer.read()).toBe('half a question')
    expect(composer.resets).toBe(0)
  })

  it('close() removes .is-open when unpinned and restores the focus coordinate', () => {
    const el = mountPanelDom({ open: true })
    const ws = fakeWorkspace(fakeEditor())
    const { panel } = build(ws)
    panel.open()             // pulls #focusReturn = ws.getSelectionContext()
    panel.close()
    expect(el.classList.contains('is-open')).toBe(false)
    expect(ws.setPosition).toHaveBeenCalled()
  })

  it('close() keeps .is-open when pinned', () => {
    const el = mountPanelDom({ open: true, pinned: true })
    const { panel } = build(fakeWorkspace(fakeEditor()))
    panel.close()
    expect(el.classList.contains('is-open')).toBe(true)
  })

  it('Escape while pinned untoggles through the persisted endpoint (no ✕ — the panel has no header)', () => {
    const ajax = vi.fn(() => Promise.resolve())
    window.htmx = { ajax }
    try {
      mountPanelDom({ open: true, pinned: true })
      build(fakeWorkspace(fakeEditor()))
      escape()
      expect(ajax).toHaveBeenCalledWith('POST', '/api/session/toggle/askpanel', { swap: 'none' })
    } finally {
      window.htmx = undefined
    }
  })

  it('a Ctrl+Shift+A jump-out (close) while pinned does NOT touch the persisted endpoint', () => {
    const ajax = vi.fn(() => Promise.resolve())
    window.htmx = { ajax }
    try {
      mountPanelDom({ open: true, pinned: true })
      const { panel } = build(fakeWorkspace(fakeEditor()))
      panel.close()                        // jump-out, not dismiss
      expect(ajax).not.toHaveBeenCalled()  // pin state untouched
    } finally {
      window.htmx = undefined
    }
  })

  it('toggle() opens when closed', () => {
    const el = mountPanelDom()
    const { panel } = build(fakeWorkspace(fakeEditor()))
    panel.toggle()
    expect(el.classList.contains('is-open')).toBe(true)
  })

  it('toggle() closes when the DRAFT has focus — the jump-out is focus-resolved', () => {
    mountPanelDom({ open: true })
    const ws = fakeWorkspace(fakeEditor())
    const { panel, composer } = build(ws)
    composer.focus()
    panel.toggle()
    expect(ws.setPosition).toHaveBeenCalled()   // returned to editor
  })
})

describe('AskPanel — F1 send targets the ACTIVE editor with the harvested question', () => {
  it('send calls the active block editor\'s askAi with the DRAFT AS A LIST and retires the draft', () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const { composer } = build(fakeWorkspace(editor))
    composer.type('why is the sky blue?')
    send()
    expect(editor.askAi).toHaveBeenCalledWith({
      type: 'ask',
      question: [prose('why is the sky blue?')],
      context: editor._context,
    })
    expect(composer.resets).toBe(1)   // a sent message leaves no draft behind
  })

  it('A DRAFT IS A LIST: every block written travels, in order', () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const { composer } = build(fakeWorkspace(editor))
    const written = [
      prose('why does this fail?', 'b0'),
      { kind: 'code', attrs: { id: 'b1', source: 'panic()', language: 'go' } },
      prose('and what should it do?', 'b2'),
    ]
    composer.compose(written)
    send()
    expect(editor.askAi.mock.calls[0][0].question).toEqual(written)
  })

  it('send is a no-op for an empty/whitespace question', () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const { composer } = build(fakeWorkspace(editor))
    composer.type('   ')
    send()
    expect(editor.askAi).not.toHaveBeenCalled()
  })

  it('send targets whatever editor is active AT SEND (re-pointed via activeAskableLens)', () => {
    mountPanelDom({ open: true })
    const first = fakeEditor()
    const ws = fakeWorkspace(first)
    const { composer } = build(ws)
    const second = fakeEditor()
    ws._editor = second
    composer.type('q')
    send()
    expect(first.askAi).not.toHaveBeenCalled()
    expect(second.askAi).toHaveBeenCalledWith({
      type: 'ask', question: [prose('q')], context: second._context,
    })
  })

  it('send is DUMB UI: it hands over the question + context and touches no tiptap/position seam', () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor({ kind: 'selection', ref: 'pr-1', label: 'Paragraph' }, 'wysiwyg')
    const { composer } = build(fakeWorkspace(editor))
    composer.type('q')
    send()
    // The editor owns EVERYTHING doc-facing inside askAi — the panel only hands over
    // the question + the context it rendered. No target-prep, no applyPosition.
    expect(editor.askAi).toHaveBeenCalledTimes(1)
    expect(editor.askAi.mock.calls[0][0].context).toBe(editor._context)
  })

  it('a markdown-mode send still asks (the editor owns any markdown handling in askAi)', () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor({ kind: 'document', ref: '', label: 'Document' }, 'markdown')
    const { composer } = build(fakeWorkspace(editor))
    composer.type('q')
    send()
    expect(editor.askAi).toHaveBeenCalledWith({
      type: 'ask', question: [prose('q')], context: editor._context,
    })
  })

  it('D-5 anti-race: send acts on the context the panel CAPTURED on open, not a re-read at send', () => {
    mountPanelDom()   // closed
    const editor = fakeEditor({ kind: 'block', ref: 'r1', label: 'A' })
    const ws = fakeWorkspace(editor)
    const { panel, composer } = build(ws)
    panel.open()                 // captures the CURRENT context (r1) as #lastContext
    editor._context = { target: { kind: 'block', ref: 'r2', label: 'B' }, caret: 9, range: null }
    editor.getSelectionContext = vi.fn(() => editor._context)
    composer.type('q')
    send()
    expect(editor.askAi.mock.calls[0][0].context.target.ref).toBe('r1')
  })

  it("the composer's SUBMIT gesture sends; Escape on the panel closes", () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const ws = fakeWorkspace(editor)
    const { composer } = build(ws)
    composer.type('q')
    composer.submit()
    expect(editor.askAi).toHaveBeenCalled()
    escape()
    expect(ws.setPosition).toHaveBeenCalled()
  })
})

// The invariant: whenever the panel is VISIBLE, the draft is MOUNTED. A pinned
// panel becomes visible without open() ever running (boot with ShowAskPanel, or
// the View-menu pin toggle) — the draft socket must not be left empty on either
// path, and neither path is a jump-in, so neither may steal focus.
describe('AskPanel — the draft is mounted whenever the panel is visible (fix round 1)', () => {
  it('constructing with the pin on opens the panel and mounts the composer', () => {
    const el = mountPanelDom({ pinned: true })
    const { composer } = build(fakeWorkspace(fakeEditor()))
    expect(el.classList.contains('is-open')).toBe(true)
    expect(composer.opened).toBe(1)
  })

  it('a refetched #session-layout pinning ON opens the panel and mounts the composer; OFF closes it', () => {
    const el = mountPanelDom()   // closed
    const { composer } = build(fakeWorkspace(fakeEditor()))
    expect(composer.opened).toBe(0)
    repin(true)
    expect(el.classList.contains('is-open')).toBe(true)
    expect(composer.opened).toBe(1)
    repin(true)                  // an unrelated session write: no second mount
    expect(composer.opened).toBe(1)
    repin(false)
    expect(el.classList.contains('is-open')).toBe(false)
  })

  it('neither boot-mount nor pin-mount focuses the composer — that stays open()\'s job', () => {
    mountPanelDom({ pinned: true })
    const { composer: bootComposer } = build(fakeWorkspace(fakeEditor()))
    expect(bootComposer.hasFocus()).toBe(false)

    mountPanelDom()   // closed
    const { composer: pinComposer } = build(fakeWorkspace(fakeEditor()))
    repin(true)
    expect(pinComposer.hasFocus()).toBe(false)
  })
})

// The footer's hint row is DERIVED, and these hold the panel to deriving it: it
// draws only once a lens exists to publish a spec, and it draws that lens's
// spec — never a list the panel keeps of what it thinks a composer does.
describe('AskPanel — the footer states what the draft answers to (#118 item 4)', () => {
  const hints = () => Array.from(document.querySelectorAll('.ask-popup__hint'))
    .map((h) => h.textContent)
  /** The mod key label `ComposerHints` resolves for the current test platform. */
  const MOD = navigator.platform && navigator.platform.includes('Mac') ? '⌘' : 'Ctrl'

  it('says nothing until a draft is mounted', () => {
    mountPanelDom()   // closed: no lens, so no spec
    build(fakeWorkspace(fakeEditor()))
    expect(hints()).toEqual([])
  })

  it('states the composer\'s claim plus what its LENS publishes, on open', () => {
    mountPanelDom()
    const { panel } = build(fakeWorkspace(fakeEditor()))
    panel.open()
    expect(hints()).toEqual([`${MOD}+Enter send`, '@ mention', '/ command'])
  })

  it('a draft built WITHOUT a mention service does not advertise `@`', () => {
    mountPanelDom()
    const { panel, composer } = build(fakeWorkspace(fakeEditor()))
    composer.caps = { markdown: true, mentions: false, commands: true, blocks: false }
    panel.open()
    expect(hints()).toEqual([`${MOD}+Enter send`, '/ command'])
  })

  it('a draft built WITHOUT a command service does not advertise `/`', () => {
    mountPanelDom()
    const { panel, composer } = build(fakeWorkspace(fakeEditor()))
    composer.caps = { markdown: true, mentions: true, commands: false, blocks: false }
    panel.open()
    expect(hints()).toEqual([`${MOD}+Enter send`, '@ mention'])
  })

  it('a PINNED panel, visible without an open(), states them too', () => {
    mountPanelDom({ pinned: true })
    build(fakeWorkspace(fakeEditor()))
    expect(hints()).toEqual([`${MOD}+Enter send`, '@ mention', '/ command'])
  })
})

// The `@Title` mark and the chip are two views of ONE manifest, so the panel —
// which holds it — is what tells the draft which titles to mark.
describe('AskPanel — the draft marks the @Titles it has attached (#118 item 5)', () => {
  const AUTH = { uri: 'container:9f2b', title: 'Auth Design', kind: 'note', detail: 'design/' }
  const RETRY = { uri: 'container:1a2b', title: 'Retry RFC', kind: 'note' }

  it('an accepted candidate reaches the draft as a title to mark', () => {
    mountPanelDom({ open: true })
    const { composer } = build(fakeWorkspace(fakeEditor()))
    composer.mention(AUTH, 'How does @Auth Design handle this?')
    expect(composer.marked).toEqual(['Auth Design'])
  })

  it('DELETING THE TOKEN UNMARKS IT: the marks follow the chips, edit by edit', () => {
    mountPanelDom({ open: true })
    const { composer } = build(fakeWorkspace(fakeEditor()))
    composer.mention(AUTH, 'about @Auth Design')
    composer.type('about nothing in particular')
    expect(composer.marked).toEqual([])
  })

  it('two attachments mark two titles, and dropping one leaves the other', () => {
    mountPanelDom({ open: true })
    const { composer } = build(fakeWorkspace(fakeEditor()))
    composer.mention(AUTH, '@Auth Design')
    composer.mention(RETRY, '@Auth Design and @Retry RFC')
    expect(composer.marked).toEqual(['Auth Design', 'Retry RFC'])
    composer.type('@Retry RFC alone')
    expect(composer.marked).toEqual(['Retry RFC'])
  })
})

describe('AskPanel — transitional sieve:ai-* consumers (moved OUT of editor.js)', () => {
  it('sieve:ai-ask opens the panel', () => {
    const el = mountPanelDom()
    build(fakeWorkspace(fakeEditor()))
    document.dispatchEvent(new window.CustomEvent('sieve:ai-ask'))
    expect(el.classList.contains('is-open')).toBe(true)
  })

  it('sieve:ai-explain asks with type explain + the current context (no target-prep step)', () => {
    mountPanelDom()
    const editor = fakeEditor({ kind: 'selection', ref: 'pr-1', label: 'Paragraph' }, 'wysiwyg')
    build(fakeWorkspace(editor))
    document.dispatchEvent(new window.CustomEvent('sieve:ai-explain'))
    expect(editor.askAi).toHaveBeenCalledWith({ type: 'explain', context: editor._context })
  })

  it('sieve:ai-explain STILL calls askAi in markdown — the editor owns the abort, not the panel', () => {
    mountPanelDom()
    const editor = fakeEditor({ kind: 'document', ref: '', label: 'Document' }, 'markdown')
    build(fakeWorkspace(editor))
    document.dispatchEvent(new window.CustomEvent('sieve:ai-explain'))
    expect(editor.askAi).toHaveBeenCalledWith({ type: 'explain', context: editor._context })
  })
})

describe('AskPanel — GLOW DROPPED (P4.B)', () => {
  it('a selection-update while the draft is focused does NOT paint a glow', () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const ws = fakeWorkspace(editor)
    const { composer } = build(ws)
    composer.focus()
    ws.emit({ target: { kind: 'selection', ref: 'pr-1', label: 'Paragraph', range: { from: 1, to: 4 } } })
    expect(setAiTargetGlow).not.toHaveBeenCalled()
  })
})

describe('AskPanel — @ attachments (#74 P4, re-sourced onto the draft in #118)', () => {
  const AUTH = { uri: 'container:9f2b', title: 'Auth Design', kind: 'note', detail: 'design/' }
  const chips = () => Array.from(document.querySelectorAll('.ask-chip'))
  /** The question the panel sent, and the reference elements in it — an
   *  attachment travels as a BLOCK OF THE MESSAGE, so that is where it is read. */
  const question = (editor) => editor.askAi.mock.calls[0][0].question
  const sent = (editor) => question(editor).filter((el) => el.kind === 'reference')

  it('a candidate accepted in the draft adds a chip carrying its address', () => {
    const el = mountPanelDom({ open: true })
    const { composer } = build(fakeWorkspace(fakeEditor()))
    composer.mention(AUTH, 'How does @Auth Design handle this?')
    expect(chips().length).toBe(1)
    expect(chips()[0].getAttribute('data-uri')).toBe('container:9f2b')
    expect(el.querySelector('.ask-chip__label').textContent).toBe('Auth Design')
  })

  it('send carries the attachment as an ELEMENT OF THE QUESTION and then clears the chips', () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const { composer } = build(fakeWorkspace(editor))
    composer.mention(AUTH, 'How does @Auth Design handle retries?')
    send()
    // ONE list, and no second copy riding beside it: the panel passes no
    // attachments of its own, because the message already contains them.
    expect(editor.askAi).toHaveBeenCalledWith({
      type: 'ask',
      question: [
        prose('How does @Auth Design handle retries?'),
        QuestionList.attachment('container:9f2b', 'Auth Design'),
      ],
      context: editor._context,
    })
    expect(chips().length).toBe(0)
  })

  it('SEND-TIME SETTLEMENT: an attachment whose @Title was deleted leaves the draft', () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const { composer } = build(fakeWorkspace(editor))
    composer.mention(AUTH, '@Auth Design')
    expect(chips().length).toBe(1)

    composer.type('never mind, generic question')
    send()
    expect(sent(editor)).toEqual([])
  })

  it('the ✕ on a chip detaches it — and takes the @Title token out of the draft', () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const { composer } = build(fakeWorkspace(editor))
    composer.mention(AUTH, 'ask @Auth Design about it')
    const remove = /** @type {HTMLElement} */ (document.querySelector('.ask-chip__remove'))
    remove.click()
    expect(chips().length).toBe(0)
    expect(composer.read()).toBe('ask about it')

    send()
    expect(sent(editor)).toEqual([])
  })

  // The draft's own menu reaches the element through the same door the chip's ✕
  // does: a token and its element are ONE object, so removing either removes both.
  it('the draft asking to detach a title does exactly what the ✕ does', () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const { composer } = build(fakeWorkspace(editor))
    composer.mention(AUTH, 'ask @Auth Design about it')
    composer.askDetach('Auth Design')
    expect(chips().length).toBe(0)
    expect(composer.read()).toBe('ask about it')

    send()
    expect(sent(editor)).toEqual([])
  })

  it('a title nothing is attached under is a no-op, chips and message untouched', () => {
    mountPanelDom({ open: true })
    const { composer } = build(fakeWorkspace(fakeEditor()))
    composer.mention(AUTH, 'ask @Auth Design about it')
    composer.askDetach('Retry RFC')
    expect(chips().length).toBe(1)
    expect(composer.read()).toBe('ask @Auth Design about it')
  })

  it('LIVE RECONCILE: breaking the token drops the chip immediately, not at send', () => {
    mountPanelDom({ open: true })
    const { composer } = build(fakeWorkspace(fakeEditor()))
    composer.mention(AUTH, 'How does @Auth Design work?')
    expect(chips().length).toBe(1)

    // One character out of the title — the state the old code claimed was still
    // attached right up until send silently dropped it.
    composer.type('How does @Auth Desig work?')
    expect(chips().length).toBe(0)
  })

  it('UNDO re-attaches: the token coming back brings its chip and its element', () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const { composer } = build(fakeWorkspace(editor))
    composer.mention(AUTH, 'How does @Auth Design work?')
    composer.type('How does work?')
    expect(chips().length).toBe(0)

    composer.type('How does @Auth Design work?')
    expect(chips().length).toBe(1)
    send()
    expect(sent(editor)).toEqual([QuestionList.attachment('container:9f2b', 'Auth Design')])
  })

  it('a slash command carries the SAME manifest shape (attachments are not Ask-only)', () => {
    // …and the reference is in the BODY as well: an attachment is an element of
    // the message, and the manifest is a second, settled reading of it.
    mountPanelDom({ open: true })
    const commands = {
      list: () => [{ name: 'btw', description: 'by the way' }],
      resolve: vi.fn(() => ({ cmd: { name: 'btw' }, args: 'about @Auth Design' })),
      dispatch: vi.fn(() => ({ correlationId: 'c-x', onResult: vi.fn(), cancel: vi.fn() })),
    }
    const { composer } = build(fakeWorkspace(fakeEditor()), { commands })
    composer.mention(AUTH, '/btw about @Auth Design')
    send()
    expect(commands.dispatch).toHaveBeenCalledWith(
      'btw', 'about @Auth Design', expect.anything(), undefined,
      [{ uri: 'container:9f2b', title: 'Auth Design' }],
      [prose('about @Auth Design'),
        QuestionList.attachment('container:9f2b', 'Auth Design')])
  })

  it('with no MentionService the panel still works — nothing ever attaches', () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const { composer } = build(fakeWorkspace(editor))
    composer.type('plain @question')
    send()
    expect(sent(editor)).toEqual([])
  })
})

// A draft is a LIFETIME, and clearing it retires the whole arrangement rather
// than blanking a value — which is also why it is undo-less and says so. It is
// not a dismissal: the panel stays where it is and the caret goes back into the
// fresh message.
describe('AskPanel — clearing the draft (#118 3c)', () => {
  const AUTH = { uri: 'container:9f2b', title: 'Auth Design', kind: 'note', detail: 'design/' }

  it('retires the draft and takes its attachments with it', () => {
    mountPanelDom({ open: true })
    const { composer } = build(fakeWorkspace(fakeEditor()))
    composer.mention(AUTH, 'ask @Auth Design about it')
    expect(document.querySelectorAll('.ask-chip').length).toBe(1)

    composer.askClear()
    expect(composer.resets).toBe(1)
    expect(composer.read()).toBe('')
    expect(document.querySelectorAll('.ask-chip').length).toBe(0)
  })

  it('leaves the panel open and puts the caret back in the message', () => {
    const el = mountPanelDom({ open: true })
    const { composer } = build(fakeWorkspace(fakeEditor()))
    composer.type('half a question')
    composer.blur()

    composer.askClear()
    expect(el.classList.contains('is-open')).toBe(true)
    expect(composer.hasFocus()).toBe(true)
  })
})

// ── The target renders as chips in the footer (#74) ───────────────────────────
//
// A target chip is NOT an attachment: the editor owns the selection and the
// panel merely draws it, so it carries no ✕ (the cross keeps exactly one
// meaning — drop an attachment) and it never reaches the manifest.
describe('AskPanel — the footer shows what the message will act on', () => {
  const targetChips = () => document.querySelectorAll('.ask-target-chip')

  it('renders ONE view-only chip for the target, with no remove affordance', () => {
    vi.useFakeTimers()
    const el = mountPanelDom()
    const { panel } = build(fakeWorkspace(fakeEditor({ kind: 'block', ref: 'co-1', label: 'Code Block' })))
    panel.open()
    vi.runAllTimers()

    const chips = targetChips()
    expect(chips.length).toBe(1)
    expect(chips[0].querySelector('.ask-target-chip__label').textContent).toBe('Code Block')
    expect(chips[0].querySelector('button')).toBe(null)          // no ✕: the editor owns the selection
    expect(el.querySelectorAll('.ask-chip').length).toBe(0)      // and it is not an attachment chip
  })

  it('tracks the selection stream', () => {
    vi.useFakeTimers()
    mountPanelDom()
    const editor = fakeEditor({ kind: 'document', ref: 'doc', label: 'Document' })
    const ws = fakeWorkspace(editor)
    const { panel } = build(ws)
    panel.open()
    vi.runAllTimers()
    expect(targetChips()[0].textContent).toContain('Document')

    editor.getSelectionContext = () => ({ target: { kind: 'selection', ref: 'pr-1', label: '“retry policy”' } })
    ws.emit({ target: { kind: 'selection', ref: 'pr-1', label: '“retry policy”' } })
    vi.runAllTimers()
    expect(targetChips()[0].textContent).toContain('“retry policy”')
  })

  it('does NOT repaint the target chip while the panel is closed', () => {
    vi.useFakeTimers()
    const editor = fakeEditor({ kind: 'block', ref: 'co-1', label: 'Code Block' })
    const ws = fakeWorkspace(editor)
    mountPanelDom({ open: true })
    const { panel } = build(ws)
    panel.open()
    vi.runAllTimers()
    expect(targetChips()[0].textContent).toContain('Code Block')

    panel.close()
    editor.getSelectionContext = () => ({ target: { kind: 'selection', ref: 'pr-1', label: 'Paragraph' } })
    ws.emit({ target: { kind: 'selection', ref: 'pr-1', label: 'Paragraph' } })
    vi.runAllTimers()
    expect(targetChips()[0].textContent).toContain('Code Block')   // untouched
  })

  it('is NOT an attachment: it never becomes one, and a send leaves it standing', () => {
    vi.useFakeTimers()
    const el = mountPanelDom({ open: true })
    const editor = fakeEditor({ kind: 'document', ref: 'doc', label: 'Document' })
    const { panel, composer } = build(fakeWorkspace(editor))
    panel.open()
    vi.runAllTimers()
    composer.mention({ uri: 'container:9f2b', title: 'Auth Design', kind: 'note', detail: 'design/' },
      'How does @Auth Design work?')

    // One of each in the footer, told apart by class — and only one is removable.
    expect(targetChips().length).toBe(1)
    expect(el.querySelectorAll('.ask-chip').length).toBe(1)
    expect(el.querySelectorAll('.ask-chip__remove').length).toBe(1)

    send()
    expect(editor.askAi.mock.calls[0][0].question
      .filter((/** @type {any} */ el) => el.kind === 'reference'))
      .toEqual([QuestionList.attachment('container:9f2b', 'Auth Design')])
    // The attachment chip clears with the message; the target belongs to the
    // editor, so it is still there.
    expect(el.querySelectorAll('.ask-chip').length).toBe(0)
    expect(targetChips().length).toBe(1)
  })

  it('renders nothing before the panel has a context', () => {
    mountPanelDom()
    build(fakeWorkspace(null))
    expect(targetChips().length).toBe(0)
  })

  it('THE FOOTER IS HINTS + CHIPS + CUE + SEND, in reading order and on ONE row (#118, #126)', () => {
    vi.useFakeTimers()
    const el = mountPanelDom()
    const { panel } = build(fakeWorkspace(fakeEditor({ kind: 'document', ref: 'doc', label: 'Document' })))
    panel.open()
    vi.runAllTimers()

    const footer = el.querySelector('.ask-popup__footer')
    expect(Array.from(footer.children).map((c) => c.className.split(' ')[0]))
      .toEqual(['ask-popup__hints', 'ask-popup__target', 'ask-popup__chips',
        'ask-popup__command', 'ask-popup__send'])
    expect(targetChips().length).toBe(1)
  })

  it('a SELECTION gets a chip per block, labelled from the ACTIVE CONTAINER (#82)', () => {
    vi.useFakeTimers()
    mountPanelDom()
    const ws = fakeWorkspace(fakeEditor({ kind: 'selection', ref: 'b1,b2', label: '“retry policy”' }))
    ws._editor.getSelectionContext = () => ({
      docUuid: 'u-1',
      target: { kind: 'selection', ref: 'b1,b2', label: '“retry policy”' },
      blockIds: ['b1', 'b2'],
    })
    const held = {
      b1: { id: 'b1', kind: 'prose', attrs: {} },
      b2: { id: 'b2', kind: 'code', attrs: { language: 'go' } },
    }
    ws._mount = { provider: { getBlock: (id) => held[id] || null, subscribe() {}, unsubscribe() {} } }
    const { panel } = build(ws)
    panel.open()
    vi.runAllTimers()

    const labels = Array.from(targetChips())
      .map((c) => c.querySelector('.ask-target-chip__label').textContent)
    expect(labels).toEqual(['“retry policy”', 'prose', 'go'])
  })

  it('repaints a chip when the block behind it changes under a still selection (#82)', () => {
    vi.useFakeTimers()
    const ws = fakeWorkspace(fakeEditor({ kind: 'selection', ref: 'b2', label: '“retry policy”' }))
    ws._editor.getSelectionContext = () => ({
      docUuid: 'u-1',
      target: { kind: 'selection', ref: 'b2', label: '“retry policy”' },
      blockIds: ['b2'],
    })
    let language = 'go'
    /** @type {any[]} */ const listeners = []
    ws._mount = {
      provider: {
        getBlock: (id) => ({ id, kind: 'code', attrs: { language } }),
        subscribe: (l) => listeners.push(l),
        unsubscribe: () => {},
      },
    }
    mountPanelDom()
    const { panel } = build(ws)
    panel.open()
    vi.runAllTimers()
    const language1 = () => targetChips()[1].querySelector('.ask-target-chip__label').textContent
    expect(language1()).toBe('go')

    // The caret has not moved — only the block's own truth changed. The panel is
    // a SECOND follower of the same container, so it hears the cue directly.
    language = 'rust'
    listeners.forEach((l) => l.onChanged({ blockIds: ['b2'], orderChanged: false }))
    expect(language1()).toBe('rust')
  })
})

describe('AskPanel — Slash command routing (#55)', () => {
  it('dispatches a valid slash command via commandService and retires the draft', () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const commands = {
      // list() is part of the CommandService contract the `/` provider consumes.
      list: () => [{ name: 'btw', description: 'Ask btw' }],
      resolve: vi.fn((input) => input.startsWith('/btw')
        ? { cmd: { name: 'btw', description: 'Ask btw' }, args: 'what is X' } : null),
      // Returns a dispatch handle; the badge (not the panel) wires onResult.
      dispatch: vi.fn(() => ({ correlationId: 'c-x', onResult: vi.fn(), cancel: vi.fn() })),
    }
    const { composer } = build(fakeWorkspace(editor), { commands })
    composer.type('/btw what is X')
    send()

    expect(commands.resolve).toHaveBeenCalledWith('/btw what is X')
    // Dispatched with NO onResult callback — the dead editor.handleCommandResult
    // seam was removed; the badge owns the result lifecycle via handle.onResult.
    // Both flavors say the same one-line message: the raw text, and the verb
    // element carrying its remainder.
    expect(commands.dispatch).toHaveBeenCalledWith(
      'btw', 'what is X', expect.anything(), undefined, [], [prose('what is X')])
    expect(editor.askAi).not.toHaveBeenCalled()
    expect(composer.resets).toBe(1)
  })

  it('a command send while pinned keeps the panel open (no dismiss-on-send)', () => {
    const el = mountPanelDom({ open: true, pinned: true })
    const commands = {
      list: () => [{ name: 'btw', description: 'Ask btw' }],
      resolve: vi.fn(() => ({ cmd: { name: 'btw', description: 'Ask btw' }, args: 'x' })),
      dispatch: vi.fn(() => ({ correlationId: 'c-x', onResult: vi.fn(), cancel: vi.fn() })),
    }
    const { composer } = build(fakeWorkspace(fakeEditor()), { commands })
    composer.type('/btw x')
    send()

    expect(commands.dispatch).toHaveBeenCalled()
    expect(composer.resets).toBe(1)
    expect(el.classList.contains('is-open')).toBe(true)   // pinned → send never unpins
  })

  it('a draft whose ONE block is a code fence is an ask, whatever it contains', () => {
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const commands = {
      list: () => [], resolve: vi.fn(() => ({ cmd: { name: 'btw' }, args: '' })), dispatch: vi.fn(),
    }
    const { composer } = build(fakeWorkspace(editor), { commands })
    composer.compose([{ kind: 'code', attrs: { id: 'b0', source: '/etc/hosts', language: '' } }])
    send()

    expect(commands.dispatch).not.toHaveBeenCalled()
    expect(editor.askAi).toHaveBeenCalledTimes(1)
  })
})

// ── Command mode is DERIVED, and VISIBLE (#126) ──────────────────────────────
//
// THERE IS NO ARMED FLAG. What the draft resolves to is read afresh from the
// message against the registry, so arming is typing a verb the registry knows
// and disarming is any edit that breaks that reading.
//
// ONE PREDICATE FEEDS BOTH: the cue the footer paints and the branch send takes
// come from the same call, which is what these hold — every case asserts the
// visible state AND, where a send follows, that the send agrees with it.
//
// THE REGISTRY IS THE REAL ONE. `/usr/bin/thing` is a path rather than a verb
// only because a real resolve says so, so these run against a real
// CommandService over a stub plane rather than a hand-written resolve that could
// be made to say anything.
describe('AskPanel — command mode is derived from the draft (#126)', () => {
  const VERBS = [
    { name: 'btw', description: 'By the way', family: 'ai' },
    { name: 'uuid', description: 'Generate a UUID', family: 'util' },
  ]
  const AUTH = { uri: 'container:9f2b', title: 'Auth Design', kind: 'note' }

  /** The real command tenant over a stub plane: real `resolve`, real frames. */
  function commandPlane(commands = VERBS) {
    /** @type {any[]} */ const frames = []
    const service = new CommandService(/** @type {any} */ ({
      send: (/** @type {any} */ frame) => frames.push(frame),
      registerTenant: () => {},
      newCorrelationId: () => 'c-1',
    }), { commands })
    return { service, frames }
  }

  const badge = () => document.querySelector('.ask-command-chip')
  const sendLabel = () => /** @type {HTMLElement} */ (
    document.querySelector('.ask-popup__send')).textContent
  const sendArmed = () => /** @type {HTMLElement} */ (
    document.querySelector('.ask-popup__send')).classList.contains('ask-popup__send--command')
  /** The cue repaint is debounced on the change stream, like the target chip. */
  const settle = () => vi.advanceTimersByTime(150)

  /** The panel over the real registry, with the timers the cue needs. */
  function armable() {
    vi.useFakeTimers()
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const plane = commandPlane()
    const built = build(fakeWorkspace(editor), { commands: plane.service })
    return { editor, composer: built.composer, frames: plane.frames }
  }

  it('a resolving verb at position 0 of the first element arms the cue, Send and the token', () => {
    const { composer } = armable()
    composer.type('/btw what is X')
    settle()

    expect(badge().textContent).toContain('/btw')
    expect(badge().textContent).toContain('By the way')
    expect(sendLabel()).toBe('Run /btw')
    expect(sendArmed()).toBe(true)
    expect(composer.verb).toBe('btw')
  })

  it('/usr/bin/thing resolves to no verb: it is a question about a path', () => {
    const { composer, editor, frames } = armable()
    composer.type('/usr/bin/thing is missing')
    settle()

    expect(badge()).toBeNull()
    expect(sendLabel()).toBe('Send')
    expect(sendArmed()).toBe(false)
    expect(composer.verb).toBeNull()

    send()
    expect(frames).toEqual([])
    expect(editor.askAi.mock.calls[0][0].question)
      .toEqual([prose('/usr/bin/thing is missing')])
  })

  it('a verb that does not OPEN the message is text — a command is not punctuation', () => {
    const { composer, editor, frames } = armable()
    composer.compose([prose('what about this', 'b0'), prose('/btw later', 'b1')])
    settle()

    expect(badge()).toBeNull()
    expect(composer.verb).toBeNull()

    send()
    expect(frames).toEqual([])
    expect(editor.askAi).toHaveBeenCalledTimes(1)
  })

  it('BLOCKS UNDER THE VERB ARE ITS BODY: they keep it armed and travel as blocks', () => {
    const { composer, editor, frames } = armable()
    const fence = { kind: 'code', attrs: { id: 'b1', source: 'x := 1', language: 'go' } }
    composer.compose([prose('/btw what is this', 'b0'), fence, prose('and this?', 'b2')])
    settle()

    expect(sendLabel()).toBe('Run /btw')
    send()

    expect(editor.askAi).not.toHaveBeenCalled()
    expect(frames.length).toBe(1)
    expect(frames[0].cmd).toBe('btw')
    // TWO PROJECTIONS of the one message, verb removed from both: args.text is
    // the composer's raw plaintext, body the blocks — the verb element replaced
    // in place by its remainder, keeping its authored id.
    expect(frames[0].args.text).toBe('what is this\n\nx := 1\n\nand this?')
    expect(frames[0].body).toEqual(
      [prose('what is this'), fence, prose('and this?', 'b2')])
  })

  it('a one-line command still arms, and sends with an empty body', () => {
    const { composer, frames } = armable()
    composer.type('/uuid')
    settle()

    expect(sendLabel()).toBe('Run /uuid')
    send()
    expect(frames[0].cmd).toBe('uuid')
    expect(frames[0].args.text).toBe('')
    expect(frames[0].body).toEqual([])
  })

  it('EDITING THE VERB AWAY DISARMS: there is no flag to leave behind', () => {
    const { composer, editor } = armable()
    composer.type('/btw what is X')
    settle()
    expect(sendLabel()).toBe('Run /btw')

    composer.type('/btwx what is X')
    settle()
    expect(badge()).toBeNull()
    expect(sendLabel()).toBe('Send')
    expect(composer.verb).toBeNull()

    send()
    expect(editor.askAi).toHaveBeenCalledTimes(1)
  })

  it('DISPLACING THE VERB LINE DISARMS: it is no longer what the message opens with', () => {
    const { composer } = armable()
    composer.compose([prose('/btw what is X', 'b0')])
    settle()
    expect(sendLabel()).toBe('Run /btw')

    composer.compose([prose('actually, first this', 'z0'), prose('/btw what is X', 'b0')])
    settle()
    expect(sendLabel()).toBe('Send')
  })

  it('an attachment written before the verb does not displace it — a reference is not the head', () => {
    const { composer, frames } = armable()
    composer.compose([
      QuestionList.attachment(AUTH.uri, AUTH.title),
      prose('/btw what is X', 'b0'),
    ])
    settle()

    expect(sendLabel()).toBe('Run /btw')
    send()
    expect(frames[0].cmd).toBe('btw')
    // …and it is still an element of the message, so it rides in the body too,
    // keeping its place ahead of the verb element's remainder.
    expect(frames[0].body).toEqual([
      QuestionList.attachment(AUTH.uri, AUTH.title),
      prose('what is X'),
    ])
  })

  it('sending takes the cue down with the draft', () => {
    const { composer } = armable()
    composer.type('/btw what is X')
    settle()
    expect(sendArmed()).toBe(true)

    send()
    expect(badge()).toBeNull()
    expect(sendLabel()).toBe('Send')
    expect(sendArmed()).toBe(false)
    expect(composer.verb).toBeNull()
  })

  it('WITH NOWHERE TO PUT AN ANSWER only a command runs: an ask is refused in words, a command still sent', () => {
    vi.useFakeTimers()
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const ws = fakeWorkspace(editor)
    ws.activeAskableLens = () => null
    const plane = commandPlane()
    const { composer } = build(ws, { commands: plane.service })
    const sendButton = () => /** @type {HTMLButtonElement} */ (document.querySelector('.ask-popup__send'))
    const refusal = () => document.querySelector('.ask-popup__refusal')

    composer.type('what does this page say?')
    settle()
    expect(refusal()?.textContent).toBe(AskPanel.ASK_UNAVAILABLE)
    expect(sendButton().disabled).toBe(true)
    composer.submit()
    expect(editor.askAi).not.toHaveBeenCalled()
    expect(composer.resets).toBe(0)

    composer.type('/uuid')
    settle()
    expect(refusal()).toBeNull()
    expect(sendButton().disabled).toBe(false)
    expect(sendLabel()).toBe('Run /uuid')
    send()
    expect(plane.frames).toHaveLength(1)
  })

  it('a cue painted before the active tab\'s lens mounted is painted again at that lens\'s first advert', () => {
    vi.useFakeTimers()
    mountPanelDom({ open: true })
    const editor = fakeEditor()
    const ws = fakeWorkspace(editor)
    ws.activeAskableLens = () => null
    const { composer } = build(ws, { commands: commandPlane().service })
    const refusal = () => document.querySelector('.ask-popup__refusal')
    composer.type('what is X?')
    settle()
    expect(refusal()?.textContent).toBe(AskPanel.ASK_UNAVAILABLE)

    ws.activeAskableLens = () => editor
    ws.emit(editor.getSelectionContext())
    settle()
    expect(refusal()).toBeNull()
  })

  it('a panel with no command service never arms — nothing resolves', () => {
    vi.useFakeTimers()
    mountPanelDom({ open: true })
    const { composer } = build(fakeWorkspace(fakeEditor()))
    composer.type('/btw what is X')
    settle()

    expect(badge()).toBeNull()
    expect(sendLabel()).toBe('Send')
    expect(composer.verb).toBeNull()
  })
})

// PINNED FOR A CONTAINER, AND OVER A CHAT (#259). The workspace pins the ONE
// panel open for a tab whose mounting says so; the panel stays the same instance,
// presented as the user's pin presents it, and reaches the chat's lens only as
// it reaches any lens: the context it advertised, and its ask. The lens here is a real ChatLens over a recording
// chat provider, unpresented — what it publishes and what its ask does need no
// surface.
describe('AskPanel — pinned open for the active container, and over a chat as over a note (#259)', () => {
  const CHAT = '0198c1a0-0000-7000-8000-0000000000c1'
  const OTHER = '0198c1a0-0000-7000-8000-0000000000c2'

  function chat() {
    const provider = {
      getUuid: () => CHAT, getKind: () => 'chat', getOrder: () => [], getBlock: () => null,
      subscribe: vi.fn(), unsubscribe: vi.fn(),
      getExchanges: () => [], requestRetry: vi.fn(), requestRetryHeld: vi.fn(), requestAsk: vi.fn(), nameNow: vi.fn(), rename: vi.fn(),
    }
    return { lens: new ChatLens(CHAT, { provider }), provider }
  }

  /** A command plane that resolves `/btw` and records what it dispatched. */
  function btwPlane() {
    return {
      list: () => [{ name: 'btw', description: 'Ask btw' }],
      resolve: vi.fn((input) => input.startsWith('/btw') ? { cmd: { name: 'btw', description: 'Ask btw' }, args: '' } : null),
      dispatch: vi.fn(() => ({ correlationId: 'c-x', onResult: vi.fn(), cancel: vi.fn() })),
    }
  }

  it('pinning for a container shows the panel open as pinned, brings the draft up and gives it the caret', () => {
    vi.useFakeTimers()
    const el = mountPanelDom()
    const { panel, composer } = build(fakeWorkspace(fakeEditor()))
    panel.pinFor(CHAT)
    expect([...el.classList].sort()).toEqual(['ask-panel', 'is-open', 'is-pinned'])
    expect(composer.opened).toBe(1)
    vi.runAllTimers()
    expect(composer.hasFocus()).toBe(true)
  })

  it('pinned for a container, it is the pinned panel: its handle is there and no height is written over the user\'s', () => {
    const el = mountPanelDom()
    const appRoot = document.createElement('div')
    appRoot.id = 'app-root'
    appRoot.style.setProperty('--ask-panel-h', '312px')
    document.body.prepend(appRoot)
    const { panel } = build(fakeWorkspace(fakeEditor()))
    panel.pinFor(CHAT)
    expect(el.querySelector('.ask-composer > .ask-handle')).not.toBeNull()
    expect(el.getAttribute('style')).toBeNull()
    expect(appRoot.style.getPropertyValue('--ask-panel-h')).toBe('312px')
  })

  // THE LOOK IS THE PINNED PANEL'S. No rule styles a panel by the container it is
  // pinned for, and `is-pinned` reaches only the rule the user's pin reaches.
  it('the stylesheets style no docked panel, and is-pinned only as the user\'s pin', () => {
    const rules = ['editor.css', 'shell.css']
      .map((f) => fs.readFileSync(path.resolve(process.cwd(), 'src/static', f), 'utf8').replace(/\/\*[\s\S]*?\*\//g, ''))
      .flatMap((css) => [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({ selectors: m[1].split(',').map((x) => x.trim()), body: m[2] })))
    expect(rules.length).toBeGreaterThan(100)
    expect(rules.filter((r) => r.selectors.some((x) => x.includes('docked')))).toEqual([])
    const pinned = rules.filter((r) => r.selectors.some((x) => x.includes('is-pinned')))
    expect(pinned.map((r) => r.selectors)).toEqual([['#session-layout[data-askpanel="on"] ~ * #ask-panel', '#ask-panel.is-pinned']])
    expect(rules.filter((r) => r.selectors.some((x) => /ask-handle/.test(x)) && /display:\s*none/.test(r.body))).toEqual([])
  })

  it.each([
    ['a jump-out', (/** @type {AskPanel} */ panel) => panel.close()],
    ['Escape', () => escape()],
    ['an ask sent', (/** @type {AskPanel} */ _panel, /** @type {any} */ composer) => { composer.type('q'); send() }],
  ])('%s leaves a panel pinned for a container open', (_name, act) => {
    const el = mountPanelDom()
    const { panel, composer } = build(fakeWorkspace(fakeEditor()))
    panel.pinFor(CHAT)
    act(panel, composer)
    expect(el.classList.contains('is-open')).toBe(true)
  })

  it('Escape on a panel pinned for a container does not unpin the user\'s pin', () => {
    mountPanelDom({ pinned: true })
    const ajax = vi.fn()
    window.htmx = /** @type {any} */ ({ ajax })
    const { panel } = build(fakeWorkspace(fakeEditor()))
    panel.pinFor(CHAT)
    escape()
    expect(ajax).not.toHaveBeenCalled()
    delete /** @type {any} */ (window).htmx
  })

  it('a sent message leaves the caret in the next draft of a panel pinned for a container', () => {
    mountPanelDom()
    const { panel, composer } = build(fakeWorkspace(fakeEditor()))
    panel.pinFor(CHAT)
    composer.type('q')
    composer.blur()
    send()
    expect(composer.resets).toBe(1)
    expect(composer.hasFocus()).toBe(true)
  })

  // RELEASED, IT IS WHAT THE USER HAD. Pinning for a container writes nothing of
  // the user's: leaving the tab returns the panel to the pin the user set, or to
  // floating, open or closed, as it stood before.
  it.each([
    ['floating and closed, it is closed again', { pinned: false, open: false }, ['ask-panel']],
    ['floating and open, it is open again, floating', { pinned: false, open: true }, ['ask-panel', 'is-open']],
    ['pinned by the user, it stays pinned', { pinned: true, open: false }, ['ask-panel', 'is-open', 'is-pinned']],
  ])('releasing returns the panel to what the user had and the workspace\'s draft, keeping the container\'s: %s', (_name, before, classes) => {
    const el = mountPanelDom(before)
    const { panel, composer } = build(fakeWorkspace(fakeEditor()))
    panel.pinFor(CHAT)
    panel.pinFor(OTHER)
    composer.type('half a question')
    panel.pinFor(null)
    expect([...el.classList].sort()).toEqual(classes)
    expect(document.getElementById('session-layout')?.dataset.askpanel).toBe(before.pinned ? 'on' : 'off')
    expect(composer.place).toBe('')
    panel.pinFor(OTHER)
    expect(composer.read()).toBe('half a question')
    expect(composer.resets).toBe(0)
  })

  it('the user unpinning while the panel is pinned for a container leaves it open there, and closed once released', () => {
    const el = mountPanelDom({ pinned: true })
    const { panel } = build(fakeWorkspace(fakeEditor()))
    panel.pinFor(CHAT)
    repin(false)
    expect([...el.classList].sort()).toEqual(['ask-panel', 'is-open', 'is-pinned'])
    panel.pinFor(null)
    expect([...el.classList].sort()).toEqual(['ask-panel'])
  })

  // A PINNED-FOR PANEL'S DRAFT IS ITS CONTAINER'S. Each container it is pinned
  // for keeps its own unsent draft, and the draft over notes is the workspace's
  // one, which no visit to a container disturbs.
  it('two containers keep separate drafts, and the workspace\'s draft is untouched by visiting them', () => {
    mountPanelDom()
    const { panel, composer } = build(fakeWorkspace(fakeEditor()))
    composer.type('about the note')
    panel.pinFor(CHAT)
    expect(composer.read()).toBe('')
    composer.type('to the first chat')
    panel.pinFor(OTHER)
    expect(composer.read()).toBe('')
    composer.type('to the second chat')
    panel.pinFor(null)
    expect(composer.read()).toBe('about the note')
    panel.pinFor(CHAT)
    expect(composer.read()).toBe('to the first chat')
    panel.pinFor(OTHER)
    expect(composer.read()).toBe('to the second chat')
    expect(composer.resets).toBe(0)
  })

  it('a sent message retires its container\'s draft, and leaves the others\' drafts alone', () => {
    mountPanelDom()
    const { panel, composer } = build(fakeWorkspace(fakeEditor()))
    panel.pinFor(OTHER)
    composer.type('kept')
    panel.pinFor(CHAT)
    composer.type('q')
    send()
    expect([composer.resets, composer.read()]).toEqual([1, ''])
    panel.pinFor(OTHER)
    expect(composer.read()).toBe('kept')
  })

  it.each([
    ['while the panel is pinned for it', (/** @type {AskPanel} */ panel) => { panel.dropDraft(CHAT); panel.pinFor(OTHER) }],
    ['while its tab is in the background', (/** @type {AskPanel} */ panel) => { panel.pinFor(OTHER); panel.dropDraft(CHAT) }],
  ])('a container\'s draft dropped %s is forgotten', (_name, drop) => {
    mountPanelDom()
    const { panel, composer } = build(fakeWorkspace(fakeEditor()))
    panel.pinFor(CHAT)
    composer.type('unsent')
    drop(panel)
    panel.pinFor(CHAT)
    expect(composer.read()).toBe('')
  })

  it('releasing a panel that was never pinned for a container changes nothing: a note\'s tab switch leaves it alone', () => {
    const el = mountPanelDom({ open: true })
    const { panel } = build(fakeWorkspace(fakeEditor()))
    panel.pinFor(null)
    expect([...el.classList].sort()).toEqual(['ask-panel', 'is-open'])
  })

  it('over a chat, send asks the chat the harvested draft, verbatim, through the lens, and clears the draft', () => {
    mountPanelDom()
    const { lens, provider } = chat()
    const { panel, composer } = build(fakeWorkspace(lens))
    panel.pinFor(CHAT)
    const written = [prose('why does this fail?', 'b0'), { kind: 'code', attrs: { id: 'b1', source: 'panic()', language: 'go' } }]
    composer.compose(written)
    send()
    expect(provider.requestAsk.mock.calls).toEqual([[written]])
    expect(composer.resets).toBe(1)
  })

  // A QUOTE IS HANDED OVER. The workspace hands the panel what the lens quoted
  // and the container it is in; the panel mints the reference from that, when
  // and only when it is asked to, and never asks the selection context for it.
  const X = '0198c1a0-0000-7000-8000-0000000000e1'
  const NOTE = '0198c1a0-0000-7000-8000-0000000000a1'

  it('a quote mints the reference it is handed into the draft, and the question asked carries it in place', () => {
    mountPanelDom()
    const { lens, provider } = chat()
    const { panel, composer } = build(fakeWorkspace(lens))
    panel.pinFor(CHAT)
    panel.insertQuote(CHAT, X, 'the scanner trims')
    const quote = QuestionList.quotation(CHAT, X, 'the scanner trims')
    expect(composer.inserted).toEqual([quote])
    expect(quote?.attrs.uri).toBe('sieve://' + CHAT + '/' + X)
    composer.type('why?')
    send()
    const [[asked]] = provider.requestAsk.mock.calls
    expect(asked.map((/** @type {any} */ el) => el.kind)).toEqual(['prose', 'reference'])
    expect(asked[1].attrs).toMatchObject(/** @type {any} */ (quote).attrs)
  })

  it('a quote leaves the selection context alone: it is not read, and the target chip keeps what it showed', () => {
    vi.useFakeTimers()
    mountPanelDom()
    const editor = fakeEditor({ kind: 'block', ref: X, label: '"second?"' })
    const ws = fakeWorkspace(editor)
    const { panel } = build(ws)
    panel.pinFor(CHAT)
    vi.runAllTimers()
    const shown = document.querySelector('.ask-popup__target')?.textContent
    ws.getSelectionContext.mockClear()
    editor.getSelectionContext.mockClear()
    panel.insertQuote(CHAT, X, 'the scanner trims')
    vi.runAllTimers()
    expect(ws.getSelectionContext).not.toHaveBeenCalled()
    expect(editor.getSelectionContext).not.toHaveBeenCalled()
    expect(document.querySelector('.ask-popup__target')?.textContent).toBe(shown)
    expect(shown).toContain('"second?"')
  })

  it('two quotes are two blocks of the draft, each kept', () => {
    mountPanelDom()
    const { lens } = chat()
    const { panel, composer } = build(fakeWorkspace(lens))
    panel.pinFor(CHAT)
    panel.insertQuote(CHAT, X, 'first')
    panel.insertQuote(CHAT, X, 'second')
    expect(ComposerMount.elementsOf(composer.provider).map((el) => el.attrs.cache.quote)).toEqual(['first', 'second'])
  })

  it('a selection that only moves mints nothing, though it carries selected text', () => {
    vi.useFakeTimers()
    mountPanelDom()
    const { lens } = chat()
    const quoted = Object.freeze({
      docUuid: CHAT, selectionType: 'block', blockId: X, blockIds: [X], selectedText: 'the scanner trims',
      target: Object.freeze({ kind: 'block', ref: X, range: null, label: '"the scanner trims"' }),
    })
    vi.spyOn(lens, 'getSelectionContext').mockReturnValue(/** @type {any} */ (quoted))
    const ws = fakeWorkspace(lens)
    const { panel, composer } = build(ws)
    panel.pinFor(CHAT)
    ws.emit(quoted)
    vi.advanceTimersByTime(150)
    expect(document.querySelector('.ask-popup__target')?.textContent).toContain('"the scanner trims"')
    expect(composer.inserted).toEqual([])
  })

  it.each([
    ['blank text', NOTE, '  '],
    ['no container', '', 'x'],
  ])('%s is no quote', (_name, container, text) => {
    mountPanelDom()
    const { panel, composer } = build(fakeWorkspace(fakeEditor()))
    panel.insertQuote(container, X, text)
    expect(composer.inserted).toEqual([])
  })

  it('a quote over a note is minted by the same rule: the panel has no branch on what the container is', () => {
    const el = mountPanelDom()
    const { panel, composer } = build(fakeWorkspace(fakeEditor()))
    panel.insertQuote(NOTE, X, 'the region column')
    expect(composer.inserted).toEqual([QuestionList.quotation(NOTE, X, 'the region column')])
    expect(el.classList.contains('is-open')).toBe(true)
    expect(composer.hasFocus()).toBe(true)
  })

  it.each([
    ['', false],
    [', after a quote, still its ordinary one', true],
  ])('over a chat, a draft that resolves to a command dispatches it with the chat as its context%s', (_name, quoted) => {
    mountPanelDom()
    const { lens, provider } = chat()
    const commands = btwPlane()
    const { panel, composer } = build(fakeWorkspace(lens), { commands })
    panel.pinFor(CHAT)
    if (quoted) panel.insertQuote(CHAT, X, 'the scanner trims')
    composer.type('/btw what is X')
    send()
    expect(commands.dispatch).toHaveBeenCalledTimes(1)
    const context = /** @type {any} */ (commands.dispatch.mock.calls[0])[2]
    expect(context).toBe(lens.getSelectionContext())
    expect([context.docUuid, context.selectedText]).toEqual([CHAT, null])
    expect(provider.requestAsk).not.toHaveBeenCalled()
  })
})

// UP RECALLS WHAT THE CURRENT EDITOR SAYS WAS ASKED OF IT. The panel hands its
// composer one source, read at the key: `questionsAsked()` of the active lens
// that can be asked. Driven here over the REAL composer mount (its surface
// stubbed) and real ChatLenses over recording chat providers, so nothing the
// panel sent is what is recalled: the chats' exchanges are.
describe('AskPanel — Up recalls what the current editor says was asked of it (#102)', () => {
  const CHAT = '0198c1a0-0000-7000-8000-0000000000c1'
  const OTHER = '0198c1a0-0000-7000-8000-0000000000c2'
  const X = '0198c1a0-0000-7000-8000-0000000000e1'

  beforeEach(() => {
    window.isMod = (e) => !!(e.ctrlKey || e.metaKey)
    vi.spyOn(ComposerEditor.prototype, 'presentSurface').mockImplementation(() => /** @type {any} */ (null))
  })
  afterEach(() => { vi.restoreAllMocks() })

  /** A ChatLens over a chat whose exchanges asked `questions`, each a list of
   *  elements; `exchanges` grows as the test asks more.
   *  @param {string} uuid @param {...any[]} questions */
  function chatAsked(uuid, ...questions) {
    const exchanges = questions.map((question, i) => Object.freeze({ id: uuid + '-x' + i, kind: 'ai-block', attrs: Object.freeze({ status: 'COMPLETE', question }) }))
    const provider = {
      getUuid: () => uuid, getKind: () => 'chat', getOrder: () => exchanges.map((x) => x.id), getBlock: () => null,
      subscribe: vi.fn(), unsubscribe: vi.fn(),
      getExchanges: () => exchanges.slice(), requestRetry: vi.fn(), requestRetryHeld: vi.fn(), requestAsk: vi.fn(), nameNow: vi.fn(), rename: vi.fn(),
    }
    return { lens: new ChatLens(uuid, { provider }), exchanges }
  }

  /** @param {string} content */
  const asked = (content) => [{ kind: 'prose', attrs: { id: Ident.mint(), content } }]

  /** The panel over the real composer mount, pinned for `uuid` with `lens` active.
   *  @param {any} lens @param {string} uuid */
  function panelOver(lens, uuid) {
    mountPanelDom()
    const ws = fakeWorkspace(lens)
    const mount = new ComposerMount(/** @type {HTMLElement} */ (document.querySelector('.ask-popup__input')))
    const panel = new AskPanel(/** @type {any} */ (ws), undefined, undefined, undefined, mount)
    panel.pinFor(uuid)
    return { panel, mount, ws }
  }

  /** @param {ComposerMount} mount @param {string} key @returns {boolean} claimed */
  const press = (mount, key) => /** @type {ComposerEditor} */ (mount.editor).claimKey(A_KEY(key))

  /** @param {ComposerMount} mount @returns {string} the draft, a prose block as its text, any other as its kind */
  const draft = (mount) => ComposerMount.elementsOf(/** @type {any} */ (mount.provider))
    .map((e) => e.kind === 'prose' ? e.attrs.content : e.kind).join('|')

  it('Up recalls the chat\'s last question with nothing sent in this run; Up again goes back, Down forward to empty', () => {
    const { lens } = chatAsked(CHAT, asked('first?'), asked('second?'))
    const { mount } = panelOver(lens, CHAT)
    expect([press(mount, 'ArrowUp'), draft(mount)]).toEqual([true, 'second?'])
    expect([press(mount, 'ArrowUp'), draft(mount)]).toEqual([true, 'first?'])
    expect([press(mount, 'ArrowDown'), draft(mount)]).toEqual([true, 'second?'])
    expect([press(mount, 'ArrowDown'), draft(mount)]).toEqual([true, ''])
    expect(press(mount, 'ArrowDown')).toBe(false)
  })

  it('a question asked while the panel is open is the first recalled', () => {
    const { lens, exchanges } = chatAsked(CHAT, asked('first?'))
    const { mount } = panelOver(lens, CHAT)
    exchanges.push(Object.freeze({ id: 'x-new', kind: 'ai-block', attrs: Object.freeze({ status: 'PENDING', question: asked('just now?') }) }))
    expect([press(mount, 'ArrowUp'), draft(mount)]).toEqual([true, 'just now?'])
  })

  it('a recalled question with a quote and an attachment comes back with both, its attachment chipped', () => {
    const quote = /** @type {any} */ (QuestionList.quotation(CHAT, X, 'the scanner trims'))
    const attachment = /** @type {any} */ (QuestionList.attachment('sieve://0198c1a0-0002-7000-8000-0000000000f1', 'Auth Design'))
    const { lens } = chatAsked(CHAT, [quote, { kind: 'prose', attrs: { content: 'why?' } }, attachment])
    const { mount } = panelOver(lens, CHAT)
    press(mount, 'ArrowUp')
    const recalled = ComposerMount.elementsOf(/** @type {any} */ (mount.provider))
    expect(recalled.map((e) => e.kind)).toEqual(['reference', 'prose', 'reference'])
    expect(recalled[0].attrs).toMatchObject(quote.attrs)
    expect(recalled[2]).toEqual(attachment)
  })

  it('Up in a draft with words in it is not claimed, and the lens is not asked', () => {
    const { lens } = chatAsked(CHAT, asked('first?'))
    const read = vi.spyOn(lens, 'questionsAsked')
    const { mount } = panelOver(lens, CHAT)
    const provider = /** @type {any} */ (mount.provider)
    provider.requestAddBlock('prose', { content: 'half a question' })
    expect(press(mount, 'ArrowUp')).toBe(false)
    expect(read).not.toHaveBeenCalled()
    expect(draft(mount)).toBe('half a question')
  })

  it('a lens that says nothing of what was asked of it has nothing to recall: Up is not claimed', () => {
    const { mount } = panelOver(fakeEditor(), '')
    mount.open()
    expect([press(mount, 'ArrowUp'), draft(mount)]).toEqual([false, ''])
  })

  it('each chat recalls only its own questions', () => {
    const a = chatAsked(CHAT, asked('to a?'))
    const b = chatAsked(OTHER, asked('to b?'))
    const { panel, mount, ws } = panelOver(a.lens, CHAT)
    expect([press(mount, 'ArrowUp'), draft(mount)]).toEqual([true, 'to a?'])
    ws._editor = b.lens
    panel.pinFor(OTHER)
    expect([press(mount, 'ArrowUp'), draft(mount)]).toEqual([true, 'to b?'])
    expect(press(mount, 'ArrowUp')).toBe(true)
    expect(draft(mount)).toBe('to b?')
  })
})

describe('AskPanel — a paste into the draft (#297)', () => {
  const CHAT = '0190c9a4-0000-7000-8000-00000000c4a7'
  const SHOT = { id: '0190c9a4-0000-7000-8000-0000000000a1', kind: 'smart-image',
    attrs: { id: '0190c9a4-0000-7000-8000-0000000000a1', src: 'sieve://' + CHAT + '/image.png', width: '1', height: '1', status: 'COMPLETE' } }
  const SECOND = { id: '0190c9a4-0000-7000-8000-0000000000a2', kind: 'smart-image',
    attrs: { id: '0190c9a4-0000-7000-8000-0000000000a2', src: 'sieve://' + CHAT + '/image-2.png', status: 'COMPLETE' } }
  /** A workspace whose active lens is the chat, and whose peer builds `blocks` for any paste. */
  const pasting = (editor, blocks) => {
    const ws = /** @type {any} */ (fakeWorkspace(editor))
    ws.draftPaste = { build: vi.fn(() => Promise.resolve(blocks)) }
    return ws
  }
  const images = (composer) => composer.provider.getOrder().map((id) => composer.provider.getBlock(id))
    .filter((b) => b.kind === 'smart-image')
  const question = (editor) => editor.askAi.mock.calls[0][0].question

  it('asks for the blocks in the asking container and places each, in order, as a block of the draft', async () => {
    mountPanelDom({ open: true })
    const editor = Object.assign(fakeEditor(), { uuid: CHAT })
    const ws = pasting(editor, [SHOT, SECOND])
    const { composer } = build(ws)

    expect(await composer.draftPaste({ native: true })).toBe(true)

    expect(ws.draftPaste.build).toHaveBeenCalledWith(CHAT, { native: true })
    expect(images(composer).map((b) => b.attrs.src)).toEqual([SHOT.attrs.src, SECOND.attrs.src])
  })

  it('sends a placed image as a smart-image element of the question, with no attachment', async () => {
    mountPanelDom({ open: true })
    const editor = Object.assign(fakeEditor(), { uuid: CHAT })
    const { composer } = build(pasting(editor, [SHOT]))
    await composer.draftPaste({ native: true })
    composer.type('what is in this?')

    send()

    const sent = question(editor)
    expect(sent.filter((el) => el.kind === 'reference')).toEqual([])
    expect(sent.filter((el) => el.kind === 'smart-image').map((el) => el.attrs.src)).toEqual([SHOT.attrs.src])
  })

  it('places nothing, and lets the paste go native, when the paste made no block', async () => {
    mountPanelDom({ open: true })
    const editor = Object.assign(fakeEditor(), { uuid: CHAT })
    const { composer } = build(pasting(editor, []))
    expect(await composer.draftPaste({ native: true })).toBe(false)
    expect(images(composer)).toEqual([])
  })

  it('with no container to ask in, asks for nothing and lets the paste go native', async () => {
    mountPanelDom({ open: true })
    const ws = pasting(null, [SHOT])
    const { composer } = build(ws)
    expect(await composer.draftPaste({ native: true })).toBe(false)
    expect(ws.draftPaste.build).not.toHaveBeenCalled()
  })
})
