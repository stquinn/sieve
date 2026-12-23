// @ts-check
// container-panel.test.js — what the panel beside the editor shows of the active tab's container.
import { describe, it, expect, beforeEach, vi } from 'vitest'
import { ContainerPanel } from '../src/static/shell/container-panel.js'
import { ContainerKind } from '../src/static/generated/bindings/sieve/sieve/domain/models.js'
import { settle, deferred } from './helpers/service-rig.js'

const P1 = 'sieve://nb/p1', P2 = 'sieve://nb/p2', P3 = 'sieve://nb/p3'
const description = { summary: '', keywords: [], categories: [], cli: '', aiEvaluated: '' }
const facts = {
  status: 'filed', version: 3, focusCount: 7, intent: '', aiKeep: null, aiEval: 'none', aiEvaluated: '', aiFolder: '', aiJustification: '',
  displayName: 'Roadmap', filename: 'roadmap', givenName: '', cli: '', summary: '', tags: [], densitySignals: [],
}
const nbFacts = { description, describedSeq: 0, tabletTitle: 'Ideas', device: 'Note Air', pages: 2, syncedSeq: 40, tagged: [] }
const asset = { address: 'sieve://note/a.png', url: '/assets/note/a.png', name: 'A "photo"', detail: 'Page 1', fileName: 'a.png', mimeType: 'image/png', image: true, inUse: false, holderId: '' }

/** What Go answers of a container. @param {string} kind @param {any} [own] */
const panelOf = (kind, own = {}) => ({ uuid: kind, kind, name: '', document: null, chat: null, notebook: null, versions: [], assets: [], readOnly: false, ...own })
const note = (own = {}, d = {}) => panelOf('note', { name: 'roadmap', document: { ...facts, ...d }, ...own })
const chat = (own = {}, c = {}) => panelOf('chat', { name: 'Parsers', chat: { description, givenName: '', ...c }, ...own })
const notebook = (own = {}, n = {}) => ({ ...panelOf('notebook', { name: 'Ideas', notebook: { ...nbFacts, ...n }, ...own }), kind: ContainerKind.NotebookKind })
const versions = [{ id: 'v2', created: new Date(2026, 11, 3, 9, 5).toISOString(), size: 2048 }, { id: 'v1', created: new Date(2026, 10, 21, 14, 30).toISOString(), size: 500 }]

/** A tab whose lens is at `address`, and which tells its listeners when moved.
 *  @param {string} uuid @param {string|null} [address] */
function tabOf(uuid, address = null) {
  /** @type {Array<() => void>} */ let listeners = []
  return {
    uuid,
    getSelectionContext: () => ({ address }),
    /** @param {() => void} fn */
    onSelectionUpdate(fn) { listeners.push(fn); return () => { listeners = listeners.filter((l) => l !== fn) } },
    /** @param {string|null} to */
    move(to) { address = to; for (const fn of listeners) fn() },
    get heard() { return listeners.length },
  }
}

describe('ContainerPanel', () => {
  /** @type {any} */ let active
  /** @type {Array<(tab: any) => void>} */ let switched
  /** @type {HTMLElement} */ let host
  /** @type {EventTarget} */ let events
  /** @type {import('vitest').Mock} */ let read
  /** @type {ContainerPanel} */ let panel
  const edited = new Set(), thinking = new Set()

  /** Makes `tab` the active one and lets the panel read it. @param {any} tab */
  const activate = async (tab) => { active = tab; for (const fn of switched) fn(tab); await settle() }
  /** Shows what Go answers of a container. @param {any} data @param {string|null} [address] */
  const show = async (data, address = null) => {
    read.mockResolvedValue(data)
    const tab = tabOf(data.uuid, address)
    await activate(tab)
    return tab
  }
  const tabs = () => [...host.querySelectorAll('[data-panel-tab]')].map((b) => b.textContent + (b.getAttribute('aria-pressed') === 'true' ? '*' : ''))
  const open = (/** @type {string} */ tab) => /** @type {HTMLElement} */ (host.querySelector(`[data-panel-tab="${tab}"]`)).click()
  /** The rows' values by their labels. */
  const rows = () => Object.fromEntries([...host.querySelectorAll('[data-panel-row]')].map((row) => [row.getAttribute('data-panel-row'), row.lastElementChild?.textContent]))
  const does = () => [...host.querySelectorAll('[data-action]')].map((b) => ({ .../** @type {HTMLElement} */ (b).dataset }))

  beforeEach(() => {
    document.body.innerHTML = '<div id="panel"></div>'
    host = /** @type {HTMLElement} */ (document.getElementById('panel'))
    active = null
    switched = []
    edited.clear()
    thinking.clear()
    events = new EventTarget()
    read = vi.fn()
    const ws = { get activeTab() { return active }, onActiveTabChanged: (/** @type {any} */ fn) => { switched.push(fn) } }
    panel = new ContainerPanel(host, /** @type {any} */ (ws), /** @type {any} */ ({ ContainerPanel: read }),
      { edited: (uuid) => edited.has(uuid), thinking: (uuid) => thinking.has(uuid) }, events).attach()
  })

  it('says there is no note with no tab, and no meta of a container with no panel', async () => {
    expect(host.textContent).toBe('No note selected')
    read.mockResolvedValue(null)
    await activate(tabOf('live'))
    expect(tabs()).toEqual(['Meta*'])
    expect(host.textContent).toContain('No meta')
    await activate(null)
    expect(host.textContent).toBe('No note selected')
  })

  it('shows a document: a dash for what it does not say, null for no intent', async () => {
    await show(note())
    expect(rows()).toMatchObject({ Status: 'filed', Version: '3', 'Focus count': '7', 'User intent': 'null', 'AI keep': '—', 'AI evaluated': '—',
      'Display name': 'Roadmap', Filename: 'roadmap', Summary: '—', Tags: '—', Created: '—', UUID: 'note' })
    await show(note({}, { intent: 'trash', aiKeep: false, aiEvaluated: '2026-12-03T09:42:00', tags: ['a', '<b>'], modified: new Date(2026, 10, 21, 14, 30).toISOString() }))
    expect(rows()).toMatchObject({ 'User intent': 'trash', 'AI keep': 'discard', 'AI evaluated': 'Dec 3, 2026, 9:42 AM', Tags: 'a<b>', Modified: 'Nov 21, 2026, 2:30 PM' })
    await show(note({}, { aiEvaluated: 'last week' }))
    expect(rows()['AI evaluated']).toBe('last week')
  })

  it('shows a chat, which can be named and renamed here', async () => {
    await show(chat({}, { givenName: 'Mine', description: { ...description, summary: 'Three kinds.', keywords: ['parser'], categories: ['Code'], cli: 'agy' } }))
    expect(rows()).toMatchObject({ 'Display name': 'Parsers', 'Name you gave': 'Mine', CLI: 'agy', Summary: 'Three kinds.', Tags: 'parser', Categories: 'Code' })
    expect(does()).toEqual([
      { action: 'name-now', uuid: 'chat', failure: 'Could not name this chat' },
      { action: 'rename', uuid: 'chat', name: 'Parsers', kind: 'chat' },
    ])
    await show(chat({ name: '' }))
    expect(rows()['Display name']).toBe('Untitled')
  })

  it('shows a notebook, its tablet\'s title only where that differs, and none of a description for one never described', async () => {
    await show(notebook())
    expect(rows()).toMatchObject({ Name: 'Ideas', Device: 'Note Air', Pages: '2', 'Synced to': 'seq 40', 'Described as of': 'not yet named', Keywords: '—' })
    expect(rows()).not.toHaveProperty('Tablet title')
    expect(does()).toEqual([{ action: 'name-now', uuid: 'notebook', failure: 'Could not name this notebook' }])
    await show(notebook({ name: 'Kitchen' }, { describedSeq: 12 }))
    expect(rows()).toMatchObject({ Name: 'Kitchen', 'Tablet title': 'Ideas', 'Described as of': 'seq 12' })
    await show(notebook({ name: '' }, { description: null, tabletTitle: '' }))
    expect(rows().Name).toBe('Untitled notebook')
    expect(rows()).not.toHaveProperty('Described as of')
    expect(does()).toEqual([])
  })

  describe('the page tags of a notebook', () => {
    const tagged = [{ address: P1, tags: ['kitchen'] }, { address: P2, tags: ['garden'] }]
    const shown = () => [...host.querySelectorAll('[data-panel-page-tags] [data-panel-row]')].map((row) => row.lastElementChild?.textContent)

    it.each([
      ['a page with tags', P1, ['kitchen']],
      ['another', P2, ['garden']],
      ['a page with none', P3, ['—']],
      ['no page', null, ['kitchen', 'garden']],
    ])('are those of the page the lens is at: %s', async (_name, address, want) => {
      await show(notebook({}, { tagged }), address)
      expect(shown()).toEqual(want)
    })

    it('follow the lens as it moves, and only the active tab\'s', async () => {
      const first = await show(notebook({}, { tagged }), P1)
      first.move(P2)
      expect(shown()).toEqual(['garden'])
      const other = tabOf('notebook', P3)
      await activate(other)
      expect([shown(), first.heard, other.heard]).toEqual([['—'], 0, 1])
    })
  })

  it('lists versions, the first the current one and the rest to be restored', async () => {
    await show(note({ versions }))
    expect(tabs()).toEqual(['Meta*', 'History', 'Assets'])
    open('history')
    expect([...host.querySelectorAll('[data-panel-version]')].map((v) => [...v.querySelectorAll('span, button')].map((el) => el.textContent)))
      .toEqual([['v2', '3/12/26 @ 09:05 - 2 KB', 'Current'], ['v1', '21/11/26 @ 14:30 - 500 B', 'Restore']])
    expect(does()).toEqual([{ action: 'restore', uuid: 'note', version: 'v1' }])
  })

  describe('an asset\'s row', () => {
    const row = () => /** @type {HTMLElement} */ (host.querySelector('[data-asset-row]'))
    const offers = () => [...row().querySelectorAll('button')].map((b) => b.textContent + (b.disabled ? ' (off)' : ''))

    it.each([
      ['unused', {}, false, ['Insert', 'Export', 'Delete'], true, [{ action: 'delete-asset', uuid: 'note', key: 'a.png', assetDelete: '' }]],
      ['in use', { inUse: true, holderId: 'b1' }, false, ['Insert', 'Export', 'Delete (off)'], true, []],
      ['of a container that takes no writes', {}, true, ['Export'], false, []],
    ])('%s', async (_name, own, readOnly, buttons, drags, actions) => {
      await show(note({ readOnly, assets: [{ ...asset, ...own }] }))
      open('assets')
      expect(offers()).toEqual(buttons)
      expect(row().getAttribute('draggable') === 'true').toBe(drags)
      expect(does()).toEqual(actions)
      expect(row().dataset).toMatchObject({ assetAddress: asset.address, assetName: asset.name, assetHolder: own.holderId ?? '' })
      expect(row().textContent?.includes('Unused')).toBe(!own.inUse)
    })

    it('has a thumbnail only for an image, and there is a line for no assets', async () => {
      await show(note({ assets: [asset, { ...asset, image: false }] }))
      open('assets')
      expect([...host.querySelectorAll('[data-asset-row]')].map((r) => !!r.querySelector('img'))).toEqual([true, false])
      await show(note())
      expect(host.textContent).toContain('No owned assets found.')
    })
  })

  it('keeps its tab from one container to the next, going back to Meta where that is not offered', async () => {
    await show(note({ versions }))
    open('assets')
    await show(chat())
    expect(tabs()).toEqual(['Meta', 'Assets*'])
    await show(note({ versions }))
    open('history')
    await show(chat())
    expect(tabs()).toEqual(['Meta*', 'Assets'])
  })

  it.each([
    ['its document is saved, which is a version', 'sieve:container-updated', { uuid: 'note', change: 'content' }, 1],
    ['its container is described or renamed', 'sieve:container-updated', { uuid: 'note', change: 'meta' }, 1],
    ['another container is written', 'sieve:container-updated', { uuid: 'other' }, 0],
    ['an asset comes or goes', 'sieve:invalidate-assets', undefined, 1],
    ['a block comes or goes', 'sieve:container-membership-changed', { uuid: 'note' }, 1],
    ['the page listens again', 'sieve:containers-resync', undefined, 1],
  ])('reads again when %s', async (_name, event, detail, reads) => {
    await show(note())
    read.mockClear()
    read.mockResolvedValue(note({}, { version: 4 }))
    events.dispatchEvent(new CustomEvent(event, { detail }))
    await settle()
    expect(read).toHaveBeenCalledTimes(reads)
    expect(rows().Version).toBe(reads ? '4' : '3')
  })

  it('does not read a notebook again at each stroke, but does when it is described', async () => {
    await show(notebook())
    read.mockClear()
    events.dispatchEvent(new CustomEvent('sieve:container-updated', { detail: { uuid: 'notebook', change: 'content' } }))
    expect(read).not.toHaveBeenCalled()
    events.dispatchEvent(new CustomEvent('sieve:container-updated', { detail: { uuid: 'notebook', change: 'meta' } }))
    await settle()
    expect(read).toHaveBeenCalledTimes(1)
  })

  it('keeps its place when painted again, and paints nothing a later reading overtook', async () => {
    await show(note())
    const scroll = () => /** @type {HTMLElement} */ (host.querySelector('[data-panel-scroll]'))
    scroll().scrollTop = 40
    const slow = deferred()
    read.mockReturnValueOnce(slow.promise).mockResolvedValue(note({}, { version: 9 }))
    panel.read()
    await panel.read()
    slow.resolve(note({}, { version: 4 }))
    await settle()
    expect([rows().Version, scroll().scrollTop]).toEqual(['9', 40])
    await show(chat())
    expect(scroll().scrollTop).toBe(0)
  })

  it('does not show one container as another while that is read', async () => {
    const first = await show(notebook({}, { tagged: [{ address: P1, tags: ['kitchen'] }] }))
    const slow = deferred()
    read.mockReturnValue(slow.promise)
    edited.add('note')
    await activate(tabOf('note'))
    panel.markEdited('note')
    first.move(P2)
    expect(rows().Name).toBe('Ideas')
    expect(host.querySelector('[data-panel-edited]')?.classList.contains('bg-tn-red')).toBe(false)
    slow.resolve(note())
    await settle()
    expect(rows()['Display name']).toBe('Roadmap')
    expect(host.querySelector('[data-panel-edited]')?.classList.contains('bg-tn-red')).toBe(true)
  })

  it('shows no meta of a container that cannot be read', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    read.mockRejectedValue(new Error('gone'))
    await activate(tabOf('note'))
    expect(host.textContent).toContain('No meta')
    warn.mockRestore()
  })

  it('marks its container edited, and an AI job at work on it, through a repaint', async () => {
    const dot = () => host.querySelector('[data-panel-edited]')?.classList.contains('bg-tn-red')
    const spins = () => !document.getElementById('meta-thinking-spinner')?.classList.contains('hidden')
    await show(note())
    expect([dot(), spins()]).toEqual([false, false])
    edited.add('note')
    thinking.add('note')
    panel.markEdited('other')
    expect(dot()).toBe(false)
    panel.markEdited('note')
    expect(dot()).toBe(true)
    await show(note({}, { version: 4 }))
    expect([dot(), spins()]).toEqual([true, true])
  })
})
