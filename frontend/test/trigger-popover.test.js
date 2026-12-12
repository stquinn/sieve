// @ts-check
// trigger-popover.test.js — the composer's trigger-driven hint popover (#74 P4).
//
// The `/` HALF OF THIS FILE IS THE UNCHANGED-BEHAVIOUR CONTRACT: every assertion
// in "slash trigger" is carried verbatim from the retired
// command-hint-popover.test.js. Only the CONSTRUCTION line changed (the popover
// takes providers now instead of hard-coding CommandService), which is the whole
// point of the generalisation: `/` must look exactly as it did.
//
// The construction line moved ONCE MORE for the TriggerHost seam (#38): the
// popover takes a host instead of a textarea, and the scan moved to the provider
// family that owns the token. Every assertion below is otherwise untouched —
// same reason as last time. The seam itself is pinned in trigger-host.test.js.
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { TriggerPopover } from '../src/static/shell/trigger-popover.js'
import { SlashCommandProvider, MentionProvider, TriggerProvider } from '../src/static/shell/trigger-providers.js'
import { TriggerLayout } from '../src/static/shell/trigger-layout.js'
import { TextareaHost } from './helpers/textarea-host.js'
import { ContractViolation } from '../src/static/contract/sieve-block.js'

function mountDom() {
  document.body.innerHTML = `
    <div id="ask-panel">
      <textarea class="ask-popup__input"></textarea>
    </div>
  `
  return {
    panel: document.getElementById('ask-panel'),
    textarea: /** @type {HTMLTextAreaElement} */ (document.querySelector('.ask-popup__input'))
  }
}

/** Types `value` and puts the caret at `caret` (default: end), then fires input. */
function type(textarea, value, caret) {
  textarea.value = value
  const at = caret == null ? value.length : caret
  textarea.setSelectionRange(at, at)
  textarea.dispatchEvent(new window.Event('input', { bubbles: true }))
}

const popoverEl = () => document.querySelector('.command-hint-popover')
const items = () => Array.from(document.querySelectorAll('.command-hint-item'))

// ── The `/` contract, carried verbatim ───────────────────────────────────────

describe('TriggerPopover — slash trigger (behaviour unchanged)', () => {
  let textarea
  let popover
  let commands

  beforeEach(() => {
    const dom = mountDom()
    textarea = dom.textarea
    commands = [
      { name: 'btw', description: 'Ask by the way' },
      { name: 'buffer', description: 'Buffer doc' }
    ]
    popover = new TriggerPopover(new TextareaHost(textarea), [new SlashCommandProvider({ list: () => commands })])
  })

  afterEach(() => {
    popover.destroy()
    document.body.innerHTML = ''
  })

  it('shows matching commands when typing slash prefix', () => {
    type(textarea, '/b')

    const el = popoverEl()
    expect(el).not.toBeNull()
    expect(/** @type {HTMLElement} */ (el).style.display).not.toBe('none')

    expect(items().length).toBe(2)
    expect(items()[0].textContent).toContain('/btw')
    expect(items()[1].textContent).toContain('/buffer')
  })

  it('filters commands according to input prefix', () => {
    type(textarea, '/btw')
    expect(items().length).toBe(1)
    expect(items()[0].textContent).toContain('/btw')
  })

  it('hides when input is cleared or does not start with slash', () => {
    type(textarea, '/b')
    type(textarea, 'hello')
    expect(/** @type {HTMLElement} */ (popoverEl()).style.display).toBe('none')
  })

  it('completes highlighted command on Tab or Enter', () => {
    type(textarea, '/bt')

    const event = new window.KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true })
    textarea.dispatchEvent(event)

    expect(textarea.value).toBe('/btw ')
    expect(textarea.selectionStart).toBe('/btw '.length)
    expect(textarea.selectionEnd).toBe('/btw '.length)
    expect(/** @type {HTMLElement} */ (popoverEl()).style.display).toBe('none')
  })

  it('navigates options with ArrowDown and ArrowUp', () => {
    type(textarea, '/b')

    const el = /** @type {HTMLElement} */ (popoverEl())
    let active = el.querySelector('.command-hint-item.is-active')
    expect(active?.textContent).toContain('/btw')

    textarea.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true }))
    active = el.querySelector('.command-hint-item.is-active')
    expect(active?.textContent).toContain('/buffer')

    textarea.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true, cancelable: true }))
    active = el.querySelector('.command-hint-item.is-active')
    expect(active?.textContent).toContain('/btw')
  })

  it('Escape dismisses without completing', () => {
    type(textarea, '/bt')
    textarea.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
    expect(/** @type {HTMLElement} */ (popoverEl()).style.display).toBe('none')
    expect(textarea.value).toBe('/bt')
  })

  it('a slash that is NOT at position 0 never triggers (start-of-line only)', () => {
    type(textarea, 'and/or')
    expect(/** @type {HTMLElement} */ (popoverEl()).style.display).toBe('none')
  })

  it('a slash after a sentence never opens the picker, at any caret position', () => {
    const text = 'what about /btw'
    for (let caret = 0; caret <= text.length; caret++) {
      type(textarea, text, caret)
      expect(/** @type {HTMLElement} */ (popoverEl()).style.display).toBe('none')
    }
  })

  it('a completed command with an argument closes, but editing the NAME reopens', () => {
    type(textarea, '/btw hello')
    expect(/** @type {HTMLElement} */ (popoverEl()).style.display).toBe('none')

    type(textarea, '/btw hello', 3)   // caret back inside "/bt"
    expect(/** @type {HTMLElement} */ (popoverEl()).style.display).not.toBe('none')
    expect(items().map((i) => i.textContent)).toEqual([expect.stringContaining('/btw')])
  })
})

// ── The provider registry ────────────────────────────────────────────────────

describe('TriggerPopover — the provider registry', () => {
  afterEach(() => { document.body.innerHTML = '' })

  it('routes each trigger to its own provider — no cross-talk', async () => {
    vi.useFakeTimers()
    const { textarea } = mountDom()
    const listCommands = vi.fn(() => [{ name: 'btw', description: 'by the way' }])
    const searchNotes = vi.fn(() => Promise.resolve([{ uri: 'container:1', title: 'Auth Design', detail: 'design/' }]))
    const popover = new TriggerPopover(new TextareaHost(textarea), [
      new SlashCommandProvider({ list: listCommands }),
      new MentionProvider({ search: searchNotes }, undefined, { debounceMs: 1 }),
    ])

    type(textarea, '/b')
    expect(items().map((i) => i.textContent)).toEqual([expect.stringContaining('/btw')])
    expect(searchNotes).not.toHaveBeenCalled()   // the mention source was never asked

    listCommands.mockClear()
    type(textarea, 'ask @au')
    await vi.advanceTimersByTimeAsync(10)
    expect(items().map((i) => i.textContent)).toEqual([expect.stringContaining('@Auth Design')])
    expect(listCommands).not.toHaveBeenCalled()  // the command list was never asked

    popover.destroy()
    vi.useRealTimers()
  })

  it('lists every mention match in a scrolling list that keeps the highlighted row in view', async () => {
    vi.useFakeTimers()
    const { textarea } = mountDom()
    const many = Array.from({ length: 30 }, (_, i) => ({ uri: 'container:' + i, title: 'Plum ' + i, detail: '' }))
    const popover = new TriggerPopover(new TextareaHost(textarea), [
      new MentionProvider({ search: () => Promise.resolve(many) }, undefined, { debounceMs: 1 }),
    ])
    const scrolled = vi.spyOn(window.HTMLElement.prototype, 'scrollIntoView')

    type(textarea, '@plum')
    await vi.advanceTimersByTimeAsync(10)
    const el = /** @type {HTMLElement} */ (popoverEl())
    expect(items()).toHaveLength(30)
    expect(el.style.overflowY).toBe('auto')
    expect(el.style.maxHeight).toBe('320px')

    scrolled.mockClear()
    textarea.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true, cancelable: true }))
    const active = document.querySelector('.command-hint-item.is-active')
    expect(active?.textContent).toContain('@Plum 29')
    expect(scrolled.mock.contexts).toContain(active)

    scrolled.mockRestore()
    popover.destroy()
    vi.useRealTimers()
  })

  it('rejects two providers claiming the same trigger', () => {
    const { textarea } = mountDom()
    const a = new SlashCommandProvider({ list: () => [] })
    const b = new SlashCommandProvider({ list: () => [] })
    expect(() => new TriggerPopover(new TextareaHost(textarea), [a, b])).toThrow(ContractViolation)
  })

  it('rejects a provider that is not a TriggerProvider', () => {
    const { textarea } = mountDom()
    expect(() => new TriggerPopover(new TextareaHost(textarea), [/** @type {any} */ ({ trigger: '#' })])).toThrow(ContractViolation)
  })

  it('the abstract provider refuses to be used directly', () => {
    const bare = new TriggerProvider()
    expect(() => bare.trigger).toThrow(ContractViolation)
    expect(() => bare.search('x')).toThrow(ContractViolation)
    expect(() => bare.render({})).toThrow(ContractViolation)
    expect(() => bare.accept({}, /** @type {any} */ (null), /** @type {any} */ (null))).toThrow(ContractViolation)
  })
})

// ── The token-under-caret scan ───────────────────────────────────────────────

describe('TriggerProvider.scanToken — the token under the caret', () => {
  const providers = () => new Map([
    ['/', new SlashCommandProvider({ list: () => [] })],
    ['@', new MentionProvider({ search: () => [] })],
  ])

  it('finds a slash token only at position 0', () => {
    expect(TriggerProvider.scanToken('/bt', 3, providers())?.prefix).toBe('bt')
    expect(TriggerProvider.scanToken('x/bt', 4, providers())).toBeNull()
  })

  it('finds an @ token MID-TEXT, after a space', () => {
    const token = TriggerProvider.scanToken('How does @auth', 14, providers())
    expect(token?.prefix).toBe('auth')
    expect(token?.start).toBe(9)
    expect(token?.end).toBe(14)
    expect(token?.provider.trigger).toBe('@')
  })

  it('finds an @ token at position 0', () => {
    expect(TriggerProvider.scanToken('@au', 3, providers())?.prefix).toBe('au')
  })

  it('picks the @ NEAREST the caret when there are several', () => {
    const text = '@one and @two'
    const token = TriggerProvider.scanToken(text, text.length, providers())
    expect(token?.prefix).toBe('two')
    expect(token?.start).toBe(9)
  })

  it('scans from the CARET, not the end of the text', () => {
    const text = '@one and @two'
    // Caret parked just after "@on".
    expect(TriggerProvider.scanToken(text, 3, providers())?.prefix).toBe('on')
  })

  it('refuses an @ glued to a preceding word (an email address is not a mention)', () => {
    expect(TriggerProvider.scanToken('me@example', 10, providers())).toBeNull()
  })

  it('returns null when there is no trigger at all', () => {
    expect(TriggerProvider.scanToken('plain words', 11, providers())).toBeNull()
    expect(TriggerProvider.scanToken('', 0, providers())).toBeNull()
  })
})

// ── Token span: stickiness is a PROVIDER TRAIT, not a scanner special case ────
//
// The scan asks the claiming provider TWO questions, one about each side of the
// trigger: acceptsBoundary() about the character before it, acceptsPrefix()
// about the text typed since. `/` overrides the first, `@` overrides the second
// — neither is an if-branch in the scanner.

describe('TriggerProvider.scanToken — token span (a provider trait)', () => {
  const providers = () => new Map([
    ['/', new SlashCommandProvider({ list: () => [] })],
    ['@', new MentionProvider({ search: () => [] })],
  ])

  it('a mention token SURVIVES spaces — a title is several words', () => {
    expect(TriggerProvider.scanToken('@sprite sheet', 13, providers())?.prefix).toBe('sprite sheet')
    const token = TriggerProvider.scanToken('ask @sprite sheet an', 20, providers())
    expect(token?.prefix).toBe('sprite sheet an')
    expect(token?.start).toBe(4)
  })

  it('a mention token still stops at a NEWLINE — a token never crosses a line', () => {
    expect(TriggerProvider.scanToken('@sprite\nsheet', 13, providers())).toBeNull()
  })

  it('a mention token stops after four words (the runaway backstop)', () => {
    expect(TriggerProvider.scanToken('@one two three four', 19, providers())?.prefix).toBe('one two three four')
    expect(TriggerProvider.scanToken('@one two three four five', 24, providers())).toBeNull()
  })

  it('a mention token stops after sixty characters (the runaway backstop)', () => {
    const sixty = 'x'.repeat(60)
    expect(TriggerProvider.scanToken('@' + sixty, 61, providers())?.prefix).toBe(sixty)
    expect(TriggerProvider.scanToken('@' + sixty + 'x', 62, providers())).toBeNull()
  })

  it('a slash token still TERMINATES at whitespace (byte-identical to before)', () => {
    expect(TriggerProvider.scanToken('/btw ', 5, providers())).toBeNull()
    expect(TriggerProvider.scanToken('/btw hello', 10, providers())).toBeNull()
  })

  // ── The `/` start-of-line invariant (#74 P5) ───────────────────────────────
  //
  // acceptsBoundary === (start === 0) is now the ONLY thing keeping a slash after
  // a sentence from opening a command picker — a shape the command protocol has
  // no room for. The old popover enforced it crudely (value.startsWith('/') plus
  // "any space anywhere hides it"); nothing pinned it after the token scan
  // replaced that.

  it('a mid-sentence slash never triggers, at ANY caret position', () => {
    const text = 'what about /btw'
    for (let caret = 0; caret <= text.length; caret++) {
      expect(TriggerProvider.scanToken(text, caret, providers())).toBeNull()
    }
  })

  it('but the caret moved back INSIDE the command name still completes it', () => {
    // The one intentional difference from the old popover: editing the command
    // name re-offers the picker, because the token under the caret is the command.
    expect(TriggerProvider.scanToken('/btw hello', 3, providers())?.prefix).toBe('bt')
  })

  it('the start-of-line rule does NOT leak onto @, which is a mid-text trigger', () => {
    const text = 'what about @btw'
    expect(TriggerProvider.scanToken(text, text.length, providers())?.prefix).toBe('btw')
    expect(TriggerProvider.scanToken('what about @btw docs', 20, providers())?.prefix).toBe('btw docs')
  })
})

// ── The `@` provider ─────────────────────────────────────────────────────────

describe('MentionProvider — the debounced, mid-text trigger', () => {
  afterEach(() => { document.body.innerHTML = ''; vi.useRealTimers() })

  it('debounces the round-trip and renders the answering candidates', async () => {
    vi.useFakeTimers()
    const { textarea } = mountDom()
    const search = vi.fn(() => Promise.resolve([
      { uri: 'container:9f2b', title: 'Auth Design', kind: 'note', detail: 'design/ · #auth' },
    ]))
    const popover = new TriggerPopover(new TextareaHost(textarea), [new MentionProvider({ search }, undefined, { debounceMs: 40 })])

    type(textarea, 'how does @a')
    type(textarea, 'how does @au')
    type(textarea, 'how does @aut')
    expect(search).not.toHaveBeenCalled()   // still inside the debounce window

    await vi.advanceTimersByTimeAsync(50)
    // ONE round-trip for three keystrokes, carrying the LAST prefix.
    expect(search).toHaveBeenCalledTimes(1)
    expect(search.mock.calls[0][0]).toBe('aut')

    expect(items().length).toBe(1)
    expect(items()[0].textContent).toContain('@Auth Design')
    expect(items()[0].textContent).toContain('design/ · #auth')
    popover.destroy()
  })

  it('never queries on a bare @ (Go answers an empty query with nothing)', async () => {
    vi.useFakeTimers()
    const { textarea } = mountDom()
    const search = vi.fn(() => Promise.resolve([]))
    const popover = new TriggerPopover(new TextareaHost(textarea), [new MentionProvider({ search }, undefined, { debounceMs: 5 })])

    type(textarea, 'hello @')
    await vi.advanceTimersByTimeAsync(20)
    expect(search).not.toHaveBeenCalled()
    expect(/** @type {HTMLElement} */ (popoverEl()).style.display).toBe('none')
    popover.destroy()
  })

  it('accepting inserts the literal @Title in place of the token AND notifies the sink', async () => {
    vi.useFakeTimers()
    const { textarea } = mountDom()
    const candidate = { uri: 'container:9f2b', title: 'Auth Design', kind: 'note', detail: 'design/' }
    const attached = []
    const popover = new TriggerPopover(new TextareaHost(textarea), [
      new MentionProvider({ search: () => Promise.resolve([candidate]) }, (c) => attached.push(c), { debounceMs: 1 }),
    ])

    type(textarea, 'How does @au handle this?', 12)   // caret right after "@au"
    await vi.advanceTimersByTimeAsync(10)
    expect(items().length).toBe(1)

    textarea.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }))

    // The token is REPLACED in place and the existing gap is reused — an accepted
    // mention never doubles the space that already followed the token.
    expect(textarea.value).toBe('How does @Auth Design handle this?')
    expect(textarea.selectionStart).toBe('How does @Auth Design '.length)
    expect(attached).toEqual([candidate])
    expect(/** @type {HTMLElement} */ (popoverEl()).style.display).toBe('none')
    popover.destroy()
  })

  it('a stale answer never overwrites a newer query\'s list', async () => {
    vi.useFakeTimers()
    const { textarea } = mountDom()
    /** @type {Array<(v: any) => void>} */ const resolvers = []
    const search = vi.fn(() => new Promise((resolve) => resolvers.push(resolve)))
    const popover = new TriggerPopover(new TextareaHost(textarea), [new MentionProvider({ search }, undefined, { debounceMs: 1 })])

    type(textarea, '@aa')
    await vi.advanceTimersByTimeAsync(5)
    type(textarea, '@bb')
    await vi.advanceTimersByTimeAsync(5)
    expect(resolvers.length).toBe(2)

    resolvers[1]([{ uri: 'container:b', title: 'Bee' }])
    await vi.advanceTimersByTimeAsync(1)
    resolvers[0]([{ uri: 'container:a', title: 'Ay' }])   // the STALE answer lands last
    await vi.advanceTimersByTimeAsync(1)

    expect(items().map((i) => i.textContent)).toEqual([expect.stringContaining('@Bee')])
    popover.destroy()
  })
})

// ── The dry stop and token abandonment ───────────────────────────────────────
//
// A sticky token has to be able to STOP, or an `@` typed in an ordinary sentence
// would query for ever and ambush the typist with a picker that swallows Enter.
// Three things stop it: a query that comes back empty (dry), Escape, and
// acceptance. All three ABANDON the token — typing forward from there stays
// closed, backspacing to a shorter prefix re-arms it.

describe('TriggerPopover — the dry stop', () => {
  afterEach(() => { document.body.innerHTML = ''; vi.useRealTimers() })

  /** A library that answers what CONTAINS the query — Go's substring rule. */
  function library(titles) {
    return vi.fn((q) => Promise.resolve(
      titles
        .filter((t) => t.toLowerCase().includes(String(q).toLowerCase()))
        .map((t) => ({ uri: 'container:' + t.toLowerCase().replace(/\s+/g, '-'), title: t }))
    ))
  }

  const TITLES = ['Sprite Sheet Analysis', 'Sprite Atlas', 'Sprite Packing', 'Sprites 101', 'Sprite Notes']

  function mount(titles, onAccept) {
    vi.useFakeTimers()
    const { textarea } = mountDom()
    const search = library(titles)
    const popover = new TriggerPopover(new TextareaHost(textarea), [
      new MentionProvider({ search }, onAccept, { debounceMs: 1 }),
    ])
    return { textarea, search, popover }
  }

  const visible = () => /** @type {HTMLElement} */ (popoverEl()).style.display !== 'none'

  it('narrows across spaces and accepts the whole multi-word title', async () => {
    const { textarea, popover } = mount(TITLES)

    type(textarea, '@sprite')
    await vi.advanceTimersByTimeAsync(10)
    expect(items().length).toBe(5)

    type(textarea, '@sprite sheet')            // the space no longer closes it
    await vi.advanceTimersByTimeAsync(10)
    expect(visible()).toBe(true)
    expect(items().map((i) => i.textContent)).toEqual([expect.stringContaining('@Sprite Sheet Analysis')])

    type(textarea, '@sprite sheet an')
    await vi.advanceTimersByTimeAsync(10)
    expect(items().length).toBe(1)

    textarea.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }))
    expect(textarea.value).toBe('@Sprite Sheet Analysis ')
    expect(visible()).toBe(false)
    popover.destroy()
  })

  it('a completed mention never re-opens on its own trailing space', async () => {
    const { textarea, search, popover } = mount(TITLES)

    type(textarea, '@sprite sheet')
    await vi.advanceTimersByTimeAsync(10)
    const queriesBeforeAccept = search.mock.calls.length

    textarea.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }))
    await vi.advanceTimersByTimeAsync(50)

    // The write-back's own input echo is OUR edit, not the user's: no round-trip,
    // no picker. ("@Sprite Sheet Analysis " would otherwise match itself.)
    expect(search.mock.calls.length).toBe(queriesBeforeAccept)
    expect(visible()).toBe(false)
    popover.destroy()
  })

  it('a query with no candidates closes the picker AND abandons the token', async () => {
    const attached = []
    const { textarea, search, popover } = mount(['Auth Design', 'Author Notes'], (c) => attached.push(c))

    type(textarea, '@auth')
    await vi.advanceTimersByTimeAsync(10)
    expect(items().length).toBe(2)

    type(textarea, '@auth handles')
    await vi.advanceTimersByTimeAsync(10)
    expect(visible()).toBe(false)

    const queriesWhenDry = search.mock.calls.length
    type(textarea, '@auth handles this')
    type(textarea, '@auth handles this?')
    await vi.advanceTimersByTimeAsync(50)

    // Typing FORWARD from a dry token asks nothing and shows nothing: extending a
    // query that matched nothing cannot match more.
    expect(search.mock.calls.length).toBe(queriesWhenDry)
    expect(visible()).toBe(false)
    // And nothing was attached: an attachment exists only if a candidate is ACCEPTED.
    expect(attached).toEqual([])
    popover.destroy()
  })

  it('backspacing to a SHORTER prefix re-arms the abandoned token', async () => {
    const { textarea, search, popover } = mount(['Auth Design', 'Author Notes'])

    type(textarea, '@auth handles')
    await vi.advanceTimersByTimeAsync(10)
    expect(visible()).toBe(false)

    search.mockClear()
    type(textarea, '@auth')                     // backspaced back into the title
    await vi.advanceTimersByTimeAsync(10)
    expect(search).toHaveBeenCalledWith('auth')
    expect(visible()).toBe(true)
    expect(items().length).toBe(2)
    popover.destroy()
  })

  it('Escape abandons the token, not just the popover', async () => {
    const { textarea, search, popover } = mount(TITLES)

    type(textarea, '@sprite')
    await vi.advanceTimersByTimeAsync(10)
    expect(visible()).toBe(true)

    textarea.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
    expect(visible()).toBe(false)

    search.mockClear()
    type(textarea, '@sprite s')
    type(textarea, '@sprite sheet')
    await vi.advanceTimersByTimeAsync(50)
    expect(search).not.toHaveBeenCalled()
    expect(visible()).toBe(false)
    popover.destroy()
  })

  it('the runaway backstop stops querying past four words even while matching', async () => {
    // Every prefix here matches (the library answers a substring of itself), so
    // only the cap can stop it.
    const { textarea, search, popover } = mount(['one two three four five six'])

    type(textarea, '@one two three four')
    await vi.advanceTimersByTimeAsync(10)
    expect(visible()).toBe(true)

    search.mockClear()
    type(textarea, '@one two three four five')
    await vi.advanceTimersByTimeAsync(50)
    expect(search).not.toHaveBeenCalled()
    expect(visible()).toBe(false)
    popover.destroy()
  })

  it('a bare @ is not a dry token — typing on still queries', async () => {
    const { textarea, search, popover } = mount(TITLES)

    type(textarea, 'ask @')                     // never queried: Go floors a blank query
    await vi.advanceTimersByTimeAsync(10)
    expect(search).not.toHaveBeenCalled()
    expect(visible()).toBe(false)

    type(textarea, 'ask @sprite')
    await vi.advanceTimersByTimeAsync(10)
    expect(search).toHaveBeenCalledTimes(1)
    expect(visible()).toBe(true)
    popover.destroy()
  })

  // ── The two seams the composer drives the abandonment record through ───────
  //
  // reset() is the composer CLEARING (a send): the record's (index, prefix) then
  // describes text that no longer exists. applyOwnEdit() is the composer EDITING
  // ITSELF (deleting an attachment's token): the `input` that fires is ours, not
  // the user's — the same guard acceptance already uses, not a second one.

  it('reset() forgets the abandonment record, so a prefix that went dry asks again', async () => {
    const { textarea, search, popover } = mount(['Auth Design'])

    type(textarea, '@zzz')
    await vi.advanceTimersByTimeAsync(10)
    expect(visible()).toBe(false)               // dry → abandoned

    search.mockClear()
    type(textarea, '@zzz')
    await vi.advanceTimersByTimeAsync(10)
    expect(search).not.toHaveBeenCalled()       // still abandoned, as designed

    popover.reset()                             // the composer cleared (a send)
    type(textarea, '@zzz')
    await vi.advanceTimersByTimeAsync(10)
    expect(search).toHaveBeenCalledWith('zzz')
    popover.destroy()
  })

  it('applyOwnEdit() makes a programmatic edit OURS: no query, and the record is untouched', async () => {
    const { textarea, search, popover } = mount(['Auth Design'])

    type(textarea, '@auth')
    await vi.advanceTimersByTimeAsync(10)
    expect(visible()).toBe(true)

    search.mockClear()
    // What a token deletion does: rewrite the value, move the caret, fire input.
    popover.applyOwnEdit(() => {
      textarea.value = 'ask @auth'
      textarea.setSelectionRange(9, 9)
      textarea.dispatchEvent(new window.Event('input', { bubbles: true }))
    })
    await vi.advanceTimersByTimeAsync(50)
    expect(search).not.toHaveBeenCalled()
    // DEAF IS NOT CLOSED. A list left open over text the edit just rewrote would
    // complete Enter into a span that no longer exists.
    expect(visible()).toBe(false)

    // Nothing was recorded as abandoned by it: the user typing on still queries.
    type(textarea, 'ask @author')
    await vi.advanceTimersByTimeAsync(10)
    expect(search).toHaveBeenCalledWith('author')
    popover.destroy()
  })
})

// ── The LAYOUT seam: a list of rows, or a grid of cells (#157) ────────────────
//
// A provider declares its shape as DATA (columns, rows, caption) and the popover
// reads it — so a grid is a declaration and not a second popover. These pin the
// popover's half: what it draws, and the arrow model the shape implies. The
// emoji picker's own declarations are in emoji-picker.test.js.

describe('TriggerPopover — a GRID layout', () => {
  /** A provider over single letters, gridded 3 wide, so a 2-D move is countable. */
  class GridProvider extends TriggerProvider {
    /** @param {Partial<import('../src/static/shell/trigger-layout.js').TriggerLayoutSpec>} [spec] */
    constructor(spec) {
      super()
      this.declared = new TriggerLayout(Object.assign({ columns: 3, rows: 2, hasCaption: true }, spec))
    }

    get trigger() { return ':' }

    get minPrefixLength() { return 1 }

    get layout() { return this.declared }

    /** @param {string} prefix */
    search(prefix) {
      return 'abcdefg'.split('').filter((c) => c.startsWith(prefix) || prefix === 'x')
        .map((c) => ({ glyph: c.toUpperCase(), name: 'letter ' + c }))
    }

    /** @param {{glyph: string, name: string}} item */
    render(item) { return this.renderCell(item.glyph, item.name) }

    /** @param {{glyph: string}} item @param {any} token @param {any} host */
    accept(item, token, host) { this.replaceToken(host, token, item.glyph) }
  }

  let textarea
  let popover

  /** @param {Partial<import('../src/static/shell/trigger-layout.js').TriggerLayoutSpec>} [spec] */
  function mountGrid(spec) {
    const dom = mountDom()
    textarea = dom.textarea
    popover = new TriggerPopover(new TextareaHost(textarea), [new GridProvider(spec)])
    return popover
  }

  const cells = () => Array.from(document.querySelectorAll('.command-hint-item--cell'))
  const caption = () => /** @type {HTMLElement|null} */ (document.querySelector('.command-hint-caption'))
  const activeAt = () => cells().findIndex((c) => c.classList.contains('is-active'))

  afterEach(() => {
    popover.destroy()
    document.body.innerHTML = ''
  })

  const press = (key) => textarea.dispatchEvent(new window.KeyboardEvent('keydown', { key, bubbles: true }))

  it('draws one CELL per candidate, and the container as the declared columns', () => {
    mountGrid()
    type(textarea, ':x')

    expect(cells().length).toBe(7)
    expect(cells()[0].textContent).toBe('A')
    const el = /** @type {HTMLElement} */ (popoverEl())
    expect(el.style.display).toBe('grid')
    expect(el.style.gridTemplateColumns).toContain('repeat(3,')
  })

  it('captions the SELECTED cell, which is what makes a wall of glyphs readable', () => {
    mountGrid()
    type(textarea, ':x')

    expect(caption()?.textContent).toBe('letter a')
    press('ArrowRight')
    expect(caption()?.textContent).toBe('letter b')
  })

  it('omits the caption when the layout declares none', () => {
    mountGrid({ hasCaption: false })
    type(textarea, ':x')

    expect(cells().length).toBe(7)
    expect(caption()).toBeNull()
  })

  it('marks the selected cell, so what is selected is visible without reading it', () => {
    mountGrid()
    type(textarea, ':x')

    expect(activeAt()).toBe(0)
    const marked = /** @type {HTMLElement} */ (cells()[0])
    expect(marked.style.boxShadow).toContain('inset')
    expect(marked.style.background).not.toBe('transparent')
  })

  // THE ARROW MODEL FOLLOWS THE SHAPE. ↑/↓ step by a whole ROW in a grid, and
  // ←/→ become the picker's only where there is another column to reach.
  it('steps ↓/↑ by a whole row', () => {
    mountGrid()
    type(textarea, ':x')

    press('ArrowDown')
    expect(activeAt()).toBe(3)
    press('ArrowUp')
    expect(activeAt()).toBe(0)
  })

  it('steps ←/→ by one cell, wrapping at both ends', () => {
    mountGrid()
    type(textarea, ':x')

    press('ArrowRight')
    expect(activeAt()).toBe(1)
    press('ArrowLeft')
    expect(activeAt()).toBe(0)
    press('ArrowLeft')
    expect(activeAt()).toBe(6)
  })

  it('caps its height at the declared rows, so a long table scrolls', () => {
    mountGrid()
    type(textarea, ':x')

    const el = /** @type {HTMLElement} */ (popoverEl())
    expect(parseInt(el.style.maxHeight, 10)).toBeLessThan(320)
  })

  it('accepts a cell on Enter, writing the glyph into the text', () => {
    mountGrid()
    type(textarea, 'hi :x')

    press('ArrowRight')
    press('Enter')

    expect(textarea.value).toBe('hi B ')
  })

  it('stays SHUT on the bare trigger — minPrefixLength is a scanner rule', () => {
    mountGrid()
    type(textarea, 'hello :')

    expect(/** @type {HTMLElement} */ (popoverEl()).style.display).toBe('none')

    type(textarea, 'hello :a')
    expect(/** @type {HTMLElement} */ (popoverEl()).style.display).not.toBe('none')
  })
})

describe('TriggerPopover — a LIST leaves ←/→ to the caret', () => {
  let textarea
  let popover

  beforeEach(() => {
    const dom = mountDom()
    textarea = dom.textarea
    popover = new TriggerPopover(new TextareaHost(textarea), [
      new SlashCommandProvider({ list: () => [{ name: 'btw' }, { name: 'buffer' }] })
    ])
  })

  afterEach(() => {
    popover.destroy()
    document.body.innerHTML = ''
  })

  // A completion being narrowed is still text being typed: taking ←/→ from a
  // one-column list would strand the caret for every trigger that has one.
  it('does not claim ←/→ in a one-column list', () => {
    type(textarea, '/b')
    const e = new window.KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true })
    textarea.dispatchEvent(e)

    expect(e.defaultPrevented).toBe(false)
    expect(items()[0].classList.contains('is-active')).toBe(true)
  })

  it('still steps ↓/↑ by one, which is what a row is in a list', () => {
    type(textarea, '/b')
    textarea.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }))

    expect(items()[1].classList.contains('is-active')).toBe(true)
  })
})
