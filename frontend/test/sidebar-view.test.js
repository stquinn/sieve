// @ts-check
// sidebar-view.test.js — SidebarView: what it draws of the bound lists, what it
// reads again on which event, and what its gestures call.
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { SidebarView } from '../src/static/shell/sidebar-view.js'
import { ContainerChange, ContainerKind, Refusal, SearchField, TreeItem, UserIntent } from '../src/static/generated/bindings/sieve/sieve/domain/models.js'
import { ChatDay } from '../src/static/generated/bindings/sieve/sieve/editor/models.js'
import { deferred, fakeServices, settle } from './helpers/service-rig.js'

/** @type {ReturnType<typeof fakeServices>} */ let services
/** @type {any} */ let ws
/** @type {EventTarget} */ let events
/** @type {HTMLElement} */ let host
/** @type {SidebarView} */ let view

beforeEach(() => {
  document.body.innerHTML = '<div id="htmx-sidebar"></div>'
  host = /** @type {HTMLElement} */ (document.getElementById('htmx-sidebar'))
  services = fakeServices()
  events = new EventTarget()
  const verb = () => vi.fn(() => Promise.resolve(true))
  ws = { open: verb(), openSought: verb(), openSoughtAt: verb(), openAddress: verb(), newNote: verb(), settings: { show: vi.fn() } }
  view = new SidebarView(host, ws, services, events).attach()
  Element.prototype.scrollIntoView = vi.fn()
})
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); document.body.innerHTML = '' })

const tell = (/** @type {string} */ name, /** @type {any} */ detail) => { events.dispatchEvent(new CustomEvent(name, { detail })); return settle() }
/** What the page hears as it begins to listen (InvalidationService.resync). */
const resync = async () => {
  for (const name of ['sieve:invalidate-folders', 'sieve:invalidate-ink', 'sieve:containers-resync']) await tell(name)
}
const answers = (/** @type {any} */ call, /** @type {any} */ data) => call.mockImplementation(() => Promise.resolve(data))
const one = (/** @type {string} */ selector) => /** @type {HTMLElement} */ (host.querySelector(selector))
const rowOf = (/** @type {string} */ id) => one('[data-ctx-id="' + id + '"]')
const words = (/** @type {Element} */ el) => (el.textContent || '').trim()
const press = (/** @type {Element} */ el, /** @type {string} */ type, /** @type {any} */ init = {}) => {
  const event = new MouseEvent(type, { bubbles: true, cancelable: true, ...init })
  el.dispatchEvent(event)
  return event
}

const note = (/** @type {string} */ id, /** @type {any} */ more = {}) => ({ id, name: id.toUpperCase(), folder: false, open: false, parent: '', intent: '', children: [], ...more })
const folder = (/** @type {string} */ id, /** @type {boolean} */ open, /** @type {any[]} */ children = []) => note(id, { folder: true, open, children })
const notebook = (/** @type {string} */ uuid, /** @type {any} */ more = {}) => ({ uuid, name: uuid.toUpperCase(), pages: 2, whiteboard: false, absent: false, unreadable: false, deleteRefused: '', nameFixed: false, diary: false, ...more })
const notebooks = (/** @type {any} */ more = {}) => ({ shown: true, id: TreeItem.TreeNotebooks, open: true, live: null, notebooks: [], ...more })
const diary = (/** @type {any[]} */ devices, open = true) => ({ shown: true, id: TreeItem.TreeDiary, open, today: 'air', devices })
const buffers = (/** @type {any[]} */ rows, open = true) => ({ id: TreeItem.TreeBuffers, open, buffers: rows })

describe('SidebarView — what it draws', () => {
  it('the four items around an empty library\'s line, Notebooks and Diary only when Go shows them', async () => {
    await resync()
    const items = () => [...host.querySelectorAll('.ink-tree__name, .buffers-tree__name, .sidebar__empty')].map(words)
    expect(items()).toEqual(['Chats', 'No filed documents yet', 'Buffers'])
    answers(services.notebooks.NotebookList, notebooks({ open: false }))
    answers(services.notebooks.DiaryList, diary([], false))
    await resync()
    expect(items()).toEqual(['Notebooks', 'Diary', 'Chats', 'No filed documents yet', 'Buffers'])
  })

  it('a folder\'s children one step further in while it is expanded, and what each row\'s menu and drag read', async () => {
    answers(services.workspace.FolderTree, [folder('f', true, [note('n', { parent: 'f', intent: UserIntent.IntentTrash }), folder('g', false)]), note('m')])
    await resync()
    const drawn = ['f', 'n', 'g', 'm'].map((id) => [rowOf(id).style.paddingLeft, rowOf(id).dataset.ctxType, rowOf(id).getAttribute('draggable')])
    expect(drawn).toEqual([['0.75rem', 'folder', null], ['2.5rem', 'note', 'true'], ['1.75rem', 'folder', null], ['1.5rem', 'note', 'true']])
    expect({ ...rowOf('n').dataset }).toEqual({ ctxId: 'n', ctxType: 'note', ctxName: 'N', ctxIntent: 'trash', ctxParentId: 'f' })
    expect([!!rowOf('n').querySelector('.sidebar__trash'), !!rowOf('m').querySelector('.sidebar__trash')]).toEqual([true, false])
    expect([rowOf('f'), rowOf('g')].map((row) => row.getAttribute('aria-expanded'))).toEqual(['true', 'false'])
  })

  it('every name as text', async () => {
    const name = '<img src=x> "a" & \'b\''
    answers(services.workspace.FolderTree, [note('n', { name }), { ...folder('f', true), name }])
    answers(services.workspace.BufferList, buffers([{ uuid: 'b', name, intent: '' }]))
    answers(services.workspace.ChatList, { id: TreeItem.TreeChats, open: true, groups: [{ day: ChatDay.ChatsToday, chats: [{ uuid: 'c', name }] }] })
    answers(services.notebooks.NotebookList, notebooks({ live: { uuid: 'v', device: name, note: name, waiting: false }, notebooks: [notebook('i', { name })] }))
    answers(services.notebooks.DiaryList, diary([{ id: '1', name, chunks: [] }, { id: '2', name, chunks: [] }]))
    await resync()
    expect(host.querySelector('img')).toBeNull()
    for (const id of ['n', 'f', 'b', 'c', 'i']) expect([rowOf(id).dataset.ctxName, words(rowOf(id)).startsWith(name)]).toEqual([name, true])
  })

  it('the chats under their days, each saying when it changed as briefly as its age allows', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: new Date(2026, 10, 27, 9, 30) })
    const at = (/** @type {number[]} */ ...when) => new Date(when[0], when[1], when[2], when[3], when[4]).toISOString()
    const chats = [['c1', at(2026, 10, 27, 0, 5)], ['c2', at(2026, 10, 26, 23, 59)], ['c3', at(2026, 10, 21, 0, 0)], ['c4', at(2026, 10, 20, 23, 0)], ['c5', at(2026, 10, 28, 1, 0)], ['c6', undefined]]
      .map(([uuid, modified]) => ({ uuid, name: uuid, modified }))
    answers(services.workspace.ChatList, { id: TreeItem.TreeChats, open: true, groups: [
      { day: ChatDay.ChatsToday, chats: chats.slice(0, 1) }, { day: ChatDay.ChatsYesterday, chats: chats.slice(1, 2) }, { day: ChatDay.ChatsEarlier, chats: chats.slice(2) }] })
    await resync()
    expect([...host.querySelectorAll('.chats-tree__group, .ink-tree__item')].map(words))
      .toEqual(['Today', 'c100:05', 'Yesterday', 'c2Thu', 'Earlier', 'c3Sat', 'c420 Nov', 'c528 Nov', 'c6'])
  })

  it('a notebook\'s pages and state', async () => {
    answers(services.notebooks.NotebookList, notebooks({ notebooks: [notebook('i', { pages: 1 }), notebook('w', { name: '', whiteboard: true, absent: true, unreadable: true })] }))
    await resync()
    expect([words(rowOf('i')), words(rowOf('w'))]).toEqual(['I1 page', 'Untitled notebooknot on tabletneeds a newer Sieve2 pages'])
    expect(rowOf('w').title).toBe('Whiteboard: Untitled notebook (not on the tablet: deleted there or no longer shared) (holds records this Sieve does not understand: a newer Sieve is needed to sync it)')
  })

  it.each([
    ['writing in a named notebook', { waiting: false, note: 'Ideas', device: 'Air' }, 'Live · AirIdeas', 1],
    ['writing in one of no name', { waiting: false, note: '', device: '' }, 'LiveUntitled notebook', 1],
    ['waiting', { waiting: true, note: '', device: 'Air' }, 'Live · AirWaiting for the tablet', 0],
  ])('the Live row while the tablet is %s, and a dot on the collapsed item only while it writes', async (_name, live, says, dots) => {
    answers(services.notebooks.NotebookList, notebooks({ live: { uuid: 'v', ...live } }))
    await resync()
    expect([words(rowOf('v')), rowOf('v').dataset.ctxType, host.querySelectorAll('.ink-tree__live-dot').length]).toEqual([says, 'inkLive', 0])
    answers(services.notebooks.NotebookList, notebooks({ open: false, live: { uuid: 'v', ...live } }))
    await resync()
    expect([rowOf('v'), host.querySelectorAll('.ink-tree__live-dot').length]).toEqual([null, dots])
  })

  it('one device\'s diary months alone, and several devices\' each under its device', async () => {
    const devices = [{ id: 'air', name: 'Air', chunks: [notebook('nov', { diary: true })] }, { id: 'max', name: '', chunks: [notebook('oct', { diary: true })] }]
    const rows = () => [...host.querySelectorAll('.ink-tree__item')].map((row) => [words(row), /** @type {HTMLElement} */ (row).style.paddingLeft])
    answers(services.notebooks.DiaryList, diary(devices.slice(0, 1)))
    await resync()
    expect(rows()).toEqual([['NOV2 pages', '2.5rem']])
    answers(services.notebooks.DiaryList, diary(devices))
    await resync()
    expect(rows()).toEqual([['Air', '2.5rem'], ['NOV2 pages', '3.5rem'], ['Unnamed device', '2.5rem'], ['OCT2 pages', '3.5rem']])
  })

  it('the buffers counted whether or not they are listed', async () => {
    const rows = [{ uuid: 'b', name: 'Draft', intent: '' }]
    answers(services.workspace.BufferList, buffers(rows, false))
    await resync()
    expect([words(one('.buffers-tree__count')), rowOf('b')]).toEqual(['1', null])
    answers(services.workspace.BufferList, buffers(rows))
    await resync()
    expect([rowOf('b').dataset.ctxType, rowOf('b').getAttribute('draggable')]).toEqual(['note', null])
  })
})

describe('SidebarView — what it reads again, and when', () => {
  const reads = () => ({ tree: services.workspace.FolderTree, buffers: services.workspace.BufferList, chats: services.workspace.ChatList,
    notebooks: services.notebooks.NotebookList, diary: services.notebooks.DiaryList })
  const { KindNote, KindBuffer, ChatKind, NotebookKind } = ContainerKind
  const { ChangeContent, ChangeMeta, ChangeLocation } = ContainerChange

  it('nothing until the page listens', async () => {
    await settle()
    for (const read of Object.values(reads())) expect(read).not.toHaveBeenCalled()
  })

  it.each([
    ['sieve:invalidate-folders', undefined, ['tree', 'buffers']],
    ['sieve:invalidate-ink', undefined, ['notebooks', 'diary']],
    ['sieve:containers-resync', undefined, ['chats']],
    ['sieve:container-updated', { kind: KindNote, change: ChangeMeta }, ['tree', 'buffers']],
    ['sieve:container-updated', { kind: KindBuffer, change: ChangeLocation }, ['tree', 'buffers']],
    ['sieve:container-updated', { kind: KindNote, change: ChangeContent }, []],
    ['sieve:container-updated', { kind: ChatKind, change: ChangeContent }, ['chats']],
    ['sieve:container-updated', { kind: NotebookKind, change: ChangeContent }, ['notebooks', 'diary']],
    ['sieve:container-deleted', { kind: KindBuffer }, ['tree', 'buffers']],
    ['sieve:container-deleted', { kind: ChatKind }, ['chats']],
    ['sieve:container-deleted', { kind: NotebookKind }, ['notebooks', 'diary']],
    ['sieve:invalidate-settings', undefined, []],
  ])('%s %j reads %j', async (name, detail, read) => {
    await tell(name, detail)
    expect(Object.entries(reads()).filter(([, call]) => call.mock.calls.length).map(([part]) => part)).toEqual(read)
  })

  it('a reading overtaken by a later one is dropped', async () => {
    const first = deferred()
    services.workspace.FolderTree.mockImplementationOnce(() => first.promise)
    await tell('sieve:invalidate-folders')
    answers(services.workspace.FolderTree, [note('late')])
    await tell('sieve:invalidate-folders')
    first.resolve([note('early')])
    await settle()
    expect([rowOf('early'), !!rowOf('late')]).toEqual([null, true])
  })

  it('a reading that fails leaves what was painted', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    answers(services.workspace.FolderTree, [note('n')])
    await resync()
    services.workspace.FolderTree.mockImplementation(() => Promise.reject(new Error('no')))
    await tell('sieve:invalidate-folders')
    expect([!!rowOf('n'), warn.mock.calls.length]).toEqual([true, 1])
  })

  it('a list unchanged is not painted again, and a row with the focus keeps it when its list is', async () => {
    answers(services.workspace.FolderTree, [note('a'), note('b')])
    await resync()
    const row = rowOf('b')
    row.focus()
    await tell('sieve:invalidate-folders')
    expect(rowOf('b')).toBe(row)
    answers(services.workspace.FolderTree, [note('b')])
    await tell('sieve:invalidate-folders')
    expect([rowOf('b') === row, document.activeElement === rowOf('b')]).toEqual([false, true])
  })

  it('a notebook\'s facts are its item\'s, expanded or not, a diary month\'s too', async () => {
    const refused = notebook('i', { deleteRefused: Refusal.RefusalStillOffered }), month = notebook('nov', { nameFixed: true })
    expect(view.notebook('i')).toBeNull()
    answers(services.notebooks.NotebookList, notebooks({ open: false, notebooks: [refused] }))
    answers(services.notebooks.DiaryList, diary([{ id: 'air', name: 'Air', chunks: [month] }], false))
    await resync()
    expect([view.notebook('i'), view.notebook('nov'), view.notebook('x')]).toEqual([refused, month, null])
  })
})

describe('SidebarView — the active tab\'s row', () => {
  beforeEach(() => answers(services.workspace.FolderTree, [note('a'), note('b')]))
  const active = () => [...host.querySelectorAll('[data-active]')].map((row) => /** @type {HTMLElement} */ (row).dataset.ctxId)

  it('is marked in place, whether it was drawn before or after', async () => {
    view.setActive('b')
    await resync()
    expect(active()).toEqual(['b'])
    const row = rowOf('a')
    view.setActive('a')
    expect([active(), rowOf('a') === row]).toEqual([['a'], true])
    view.setActive('')
    expect(active()).toEqual([])
  })

  it('is scrolled to once the readings begun are painted, and not at all when it is not there', async () => {
    const tree = deferred()
    services.workspace.FolderTree.mockImplementation(() => tree.promise)
    await resync()
    view.setActive('b')
    const revealed = view.revealActive()
    await settle()
    expect(Element.prototype.scrollIntoView).not.toHaveBeenCalled()
    tree.resolve([note('a'), note('b')])
    await revealed
    expect(vi.mocked(Element.prototype.scrollIntoView).mock.contexts).toEqual([rowOf('b')])
    view.setActive('elsewhere')
    await view.revealActive()
    expect(Element.prototype.scrollIntoView).toHaveBeenCalledTimes(1)
  })
})

describe('SidebarView — its gestures', () => {
  it('a row opens on the main button\'s press and on the keyboard\'s click, and on no other', async () => {
    answers(services.workspace.FolderTree, [note('n')])
    await resync()
    const name = one('.sidebar__file-name')
    press(name, 'mousedown', { button: 2 })
    press(name, 'click', { detail: 1 })
    expect(ws.open).not.toHaveBeenCalled()
    press(name, 'mousedown', { button: 0 })
    press(rowOf('n'), 'click', { detail: 0 })
    expect(ws.open.mock.calls).toEqual([['n'], ['n']])
  })

  it.each([
    ['a folder', () => rowOf('f'), 'f', 'FolderTree'],
    ['Chats', () => rowOf('chats'), TreeItem.TreeChats, 'ChatList'],
    ['Buffers', () => one('.buffers-tree__row'), TreeItem.TreeBuffers, 'BufferList'],
  ])('%s is expanded, and its section alone read again once Go has kept it', async (_name, row, id, read) => {
    answers(services.workspace.FolderTree, [folder('f', false)])
    await resync()
    const kept = deferred()
    services.workspace.SetFolderOpen.mockImplementation(() => kept.promise)
    vi.clearAllMocks()
    row().click()
    await settle()
    expect(services.workspace[read]).not.toHaveBeenCalled()
    kept.resolve()
    await settle()
    expect(services.workspace.SetFolderOpen.mock.calls).toEqual([[id, true]])
    expect(['FolderTree', 'ChatList', 'BufferList'].filter((call) => services.workspace[call].mock.calls.length)).toEqual([read])
  })

  it('the Diary\'s chevron collapses it; its row, and a device\'s, open their today', async () => {
    answers(services.notebooks.DiaryList, diary([{ id: 'air', name: 'Air', chunks: [] }, { id: 'max', name: 'Max', chunks: [] }]))
    services.notebooks.DiaryToday.mockImplementation((/** @type {string} */ id) => Promise.resolve(id === 'air' ? 'sieve://nov/p1' : ''))
    await resync()
    one('.diary-tree__toggle').click()
    one('.diary-tree__open').click()
    one('[data-sidebar-today="max"]').click()
    await settle()
    expect(services.workspace.SetFolderOpen.mock.calls).toEqual([[TreeItem.TreeDiary, false]])
    expect(services.notebooks.DiaryToday.mock.calls).toEqual([['air'], ['max']])
    expect(ws.openAddress.mock.calls).toEqual([['sieve://nov/p1']])
  })

  it('the header makes a note and opens Settings, and declares Create Folder', () => {
    one('[title^="New Note"]').click()
    one('[title^="Settings"]').click()
    expect([ws.newNote.mock.calls.length, ws.settings.show.mock.calls.length, one('[title="Create Folder"]').dataset.action]).toEqual([1, 1, 'create-folder'])
  })

  it('a note is moved to the folder it is dropped on, and not to its own', async () => {
    answers(services.workspace.FolderTree, [folder('f', true, [note('n', { parent: 'f' })]), folder('g', false)])
    await resync()
    const over = (/** @type {string} */ id) => press(rowOf(id), 'dragover').defaultPrevented
    expect(over('g')).toBe(false)
    press(rowOf('n'), 'dragstart')
    expect([over('f'), over('g'), rowOf('g').classList.contains('sidebar__dir--drag-over')]).toEqual([false, true, true])
    press(rowOf('f'), 'drop')
    press(rowOf('g'), 'drop')
    press(rowOf('n'), 'dragend')
    expect(services.library.Move.mock.calls).toEqual([['n', 'g']])
    expect([host.querySelector('.sidebar__dir--drag-over, .sidebar__file--dragged'), over('g')]).toEqual([null, false])
  })
})

describe('SidebarView — the Library search', () => {
  const hit = (/** @type {string} */ container, /** @type {any} */ more = {}) => ({ container, title: container.toUpperCase(), kind: 'note', matched: [], ...more })
  const input = () => /** @type {HTMLInputElement} */ (one('input'))
  const rows = () => /** @type {HTMLElement[]} */ ([...host.querySelectorAll('[data-container]')])
  const chosen = () => rows().filter((row) => row.getAttribute('aria-selected') === 'true').map((row) => row.dataset.container)
  const key = (/** @type {string} */ name, /** @type {any} */ init = {}) => {
    const event = new KeyboardEvent('keydown', { key: name, bubbles: true, cancelable: true, ...init })
    input().dispatchEvent(event)
    return event.defaultPrevented
  }
  const type = (/** @type {string} */ query) => { input().value = query; input().dispatchEvent(new Event('input', { bubbles: true })) }
  /** @param {string} query @param {any[]} hits */
  const search = async (query, hits) => {
    answers(services.workspace.Search, hits)
    type(query)
    await vi.advanceTimersByTimeAsync(100)
  }

  beforeEach(() => {
    vi.useFakeTimers()
    services.workspace.Search = vi.fn(() => Promise.resolve([]))
    view.focusSearch()
  })

  it('takes the tree\'s place, blank with the caret in it, and gives it back on Escape or its button', () => {
    const shown = () => [one('.store-search').hidden, one('[data-sidebar-part="library"]').hidden]
    expect([shown(), document.activeElement === input(), words(one('.store-search__msg'))]).toEqual([[false, true], true, 'Enter a query to search the library'])
    expect([key('Escape'), shown()]).toEqual([true, [true, false]])
    one('[title^="Search Library"]').click()
    expect(shown()).toEqual([false, true])
    one('.store-search__close').click()
    expect(shown()).toEqual([true, false])
  })

  it('asked for again, keeps what it holds and selects it', async () => {
    await search('plan', [hit('a')])
    input().blur()
    view.focusSearch()
    expect([input().value, input().selectionStart, input().selectionEnd, rows().length]).toEqual(['plan', 0, 4, 1])
  })

  it('asks once the typing pauses, nothing for a blank query, and paints the last query\'s answer alone', async () => {
    const slow = deferred()
    services.workspace.Search.mockImplementationOnce(() => slow.promise)
    type('p')
    await vi.advanceTimersByTimeAsync(99)
    type('pl')
    await vi.advanceTimersByTimeAsync(100)
    await search('plan', [hit('new')])
    slow.resolve([hit('old')])
    await vi.advanceTimersByTimeAsync(0)
    expect(services.workspace.Search.mock.calls.map((/** @type {any[]} */ call) => call[1])).toEqual(['pl', 'plan'])
    expect(rows().map((row) => row.dataset.container)).toEqual(['new'])
    await search('', [hit('x')])
    expect([services.workspace.Search.mock.calls.length, rows().length]).toEqual([2, 0])
  })

  it('draws where each result was found, and says when there is none', async () => {
    const { SearchName, SearchTags, SearchSummary, SearchContent } = SearchField
    await search('a <b>', [hit('a', { matched: [SearchContent, SearchSummary, SearchTags, SearchName], detail: 'so <b>' })])
    expect([...host.querySelectorAll('.store-search__badge')].map(words)).toEqual(['Title', 'Tag', 'Summary', 'Content'])
    expect(words(one('.store-search__item-snippet'))).toBe('so <b>')
    await search('a <b>', [])
    expect(words(one('.store-search__msg'))).toBe('No results found for "a <b>"')
  })

  it.each([
    ['found by its name, as it was left', { matched: [SearchField.SearchName] }, 'open', ['n1']],
    ['found by its content, with the query sought', { matched: [SearchField.SearchContent] }, 'openSought', ['n1', 'a "b" < c']],
    ['found at a place, there', { at: 'sieve://n1/p2' }, 'openSoughtAt', ['n1', 'sieve://n1/p2', 'a "b" < c']],
  ])('opens a result %s, clicked or chosen with Enter', async (_name, more, verb, call) => {
    await search('a "b" < c', [hit('n1', more)])
    expect(key('Enter')).toBe(false)
    press(one('.store-search__item-name'), 'click', { detail: 1 })
    expect(chosen()).toEqual(['n1'])
    expect(key('Enter')).toBe(true)
    expect(Object.fromEntries(['open', 'openSought', 'openSoughtAt'].filter((name) => ws[name].mock.calls.length).map((name) => [name, ws[name].mock.calls])))
      .toEqual({ [verb]: [call, call] })
  })

  it('the arrows choose a result, round both ends, bringing it into view', async () => {
    await search('q', [hit('a'), hit('b'), hit('c')])
    const after = (/** @type {string} */ name) => { key(name); return chosen()[0] }
    expect(['ArrowDown', 'ArrowDown', 'ArrowDown', 'ArrowDown', 'ArrowUp'].map(after)).toEqual(['a', 'b', 'c', 'a', 'c'])
    expect(vi.mocked(Element.prototype.scrollIntoView).mock.contexts.at(-1)).toBe(rows()[2])
    type('q')
    expect([chosen(), key('ArrowUp'), chosen()]).toEqual([[], true, ['c']])
  })

  it.each([['ctrlKey'], ['metaKey'], ['altKey'], ['shiftKey'], ['isComposing']])('a key with %s is not its own', async (held) => {
    await search('q', [hit('a')])
    expect([key('ArrowDown', { [held]: true }), chosen()]).toEqual([false, []])
  })

  it('while shown, is searched again when the tree\'s containers change, the result chosen kept', async () => {
    await search('q', [hit('a'), hit('b', { at: 'sieve://b/1' }), hit('b', { at: 'sieve://b/2' })])
    for (let i = 0; i < 3; i++) key('ArrowDown')
    answers(services.workspace.Search, [hit('b', { at: 'sieve://b/2', title: 'Renamed' }), hit('a')])
    await tell('sieve:container-updated', { kind: ContainerKind.KindNote, change: ContainerChange.ChangeMeta })
    expect(rows().filter((row) => row.getAttribute('aria-selected')).map((row) => [row.dataset.at, words(one('.store-search__item-name'))])).toEqual([['sieve://b/2', 'Renamed']])
    const asked = services.workspace.Search.mock.calls.length
    await tell('sieve:invalidate-ink')
    key('Escape')
    await tell('sieve:invalidate-folders')
    expect(services.workspace.Search.mock.calls.length).toBe(asked)
  })
})
