// @ts-check
// sidebar-view.js — SidebarView: the sidebar, which shows the library's tree
// with its four items, or the Library search.

import { ContainerChange, ContainerKind, SearchField, TreeItem, UserIntent } from '../generated/bindings/sieve/sieve/domain/models.js'
import { ChatDay } from '../generated/bindings/sieve/sieve/editor/models.js'
const SearchScope = { SearchSidebar: 'sidebar' } // TEMPORARY until #408
import { InvalidationService } from './invalidation-service.js'
import { Topic } from './service-context.js'

/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').TreeEntry} TreeEntry */
/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').ChatList} ChatList */
/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').BufferList} BufferList */
/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').SearchHit} SearchHit */
/** @typedef {import('../generated/bindings/sieve/sieve/notebook/models.js').NotebookList} NotebookList */
/** @typedef {import('../generated/bindings/sieve/sieve/notebook/models.js').NotebookRow} NotebookRow */
/** @typedef {import('../generated/bindings/sieve/sieve/notebook/models.js').DiaryList} DiaryList */

/**
 * The bound services the sidebar reads and acts through.
 * @typedef {object} SidebarServices
 * @property {Pick<import('./service-context.js').WorkspaceBindings, 'FolderTree' | 'ChatList' | 'BufferList' | 'SetFolderOpen' | 'Search'>} workspace
 * @property {Pick<import('./service-context.js').NotebooksBindings, 'NotebookList' | 'DiaryList' | 'DiaryToday'>} notebooks
 * @property {Pick<import('./service-context.js').LibraryBindings, 'Move'>} library
 */

/**
 * The workspace's verbs the sidebar's gestures call.
 * @typedef {object} SidebarWorkspace
 * @property {(uuid: string) => Promise<any>} open
 * @property {(uuid: string, text: string) => Promise<any>} openSought
 * @property {(uuid: string, at: string, text: string) => Promise<any>} openSoughtAt
 * @property {(address: string) => Promise<any>} openAddress
 * @property {() => Promise<any>} newNote
 * @property {{show: () => any}} settings
 */

/**
 * A part of the tree that is read and painted by itself.
 * @typedef {object} Section
 * @property {HTMLElement} el
 * @property {() => Promise<any>} read
 * @property {(data: any) => string} draw
 * @property {any} data what was last read, null before the first reading
 * @property {number} readings the readings begun
 * @property {Promise<void>} settled the last reading begun, done
 * @property {string} painted the markup painted last
 */

/** @typedef {'notebooks' | 'diary' | 'chats' | 'tree' | 'buffers'} SectionName */

/**
 * The sidebar of `host` (`#htmx-sidebar` in the app): a header over the
 * Notebooks, Diary and Chats items, the library's folders and filed notes, and
 * the Buffers item; or, in their place, the Library search.
 *
 * Each section is read through its own bound call and painted by itself, on the
 * events that change it (docs/how-the-sidebar-works.md), so writing on a tablet
 * never redraws the tree. The first reading is InvalidationService.resync's,
 * once the page listens. A reading overtaken by a later one is dropped, and one
 * that fails leaves what was painted. The sections are kept up to date while
 * the search is shown.
 *
 * A row that opens a container is `[data-ctx-id]` with the `data-ctx-*` its
 * context menu reads (WorkspaceMenus), and `data-active` on the active tab's.
 * It opens on the main button's mousedown, before a drag can begin, and on the
 * keyboard's click. `[data-sidebar-toggle]` expands or collapses the row it
 * names, which Go remembers. A filed note is dragged to the folder it is to be
 * filed in.
 */
export class SidebarView {
  static #ACTIVE_HIT = 'store-search__item--active'
  static #SEARCH_DELAY = 100
  static #DAY = 24 * 60 * 60 * 1000

  static #NOTE = '<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/>'
  static #MAGNIFIER = '<circle cx="11" cy="11" r="8"/><line x1="21" y1="21" x2="16.65" y2="16.65"/>'
  static #GEAR = '<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.68a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/>'
  static #PEN = '<path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4z"/>'
  static #CALENDAR = '<rect x="3" y="4" width="18" height="18" rx="2"/><line x1="16" y1="2" x2="16" y2="6"/><line x1="8" y1="2" x2="8" y2="6"/><line x1="3" y1="10" x2="21" y2="10"/>'
  static #BUBBLE = '<path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/>'
  static #BOARD = '<rect x="3" y="4" width="18" height="12" rx="1"/><path d="M12 16v4"/><path d="M8 20h8"/><path d="M7 12l3-3 2 2 4-4"/>'
  static #LIVE = '<circle cx="12" cy="12" r="2" fill="currentColor"/><path d="M16.24 7.76a6 6 0 0 1 0 8.48"/><path d="M7.76 16.24a6 6 0 0 1 0-8.48"/><path d="M19.07 4.93a10 10 0 0 1 0 14.14"/><path d="M4.93 19.07a10 10 0 0 1 0-14.14"/>'

  /** @type {Readonly<Record<string, string>>} */
  static #DAYS = Object.freeze({ [ChatDay.ChatsToday]: 'Today', [ChatDay.ChatsYesterday]: 'Yesterday', [ChatDay.ChatsEarlier]: 'Earlier' })

  /** @type {ReadonlyArray<[string, string, string]>} each field a search matches, its badge's words and look */
  static #BADGES = Object.freeze([
    [SearchField.SearchName, 'Title', ''], [SearchField.SearchTags, 'Tag', ''], [SearchField.SearchSummary, 'Summary', ''],
    [SearchField.SearchContent, 'Content', ' store-search__badge--text'],
  ])

  /** @type {HTMLElement} */ #host
  /** @type {SidebarWorkspace} */ #ws
  /** @type {SidebarServices} */ #services
  /** @type {EventTarget} */ #events
  /** @type {Record<SectionName, Section>} */ #sections
  /** @type {HTMLElement} */ #treePane
  /** @type {HTMLElement} */ #searchPane
  /** @type {HTMLInputElement} */ #input
  /** @type {HTMLElement} */ #results
  /** @type {string} the uuid of the active tab's container; "" for none */ #active = ''
  /** @type {{id: string, parent: string}|null} the note being dragged */ #dragged = null
  /** @type {number} the searches begun */ #searches = 0
  /** @type {ReturnType<typeof setTimeout>|undefined} */ #searchTimer

  /**
   * @param {HTMLElement} host the element the sidebar is painted into
   * @param {SidebarWorkspace} ws
   * @param {SidebarServices} services
   * @param {EventTarget} events where what the app tells is published (InvalidationService)
   */
  constructor(host, ws, services, events) {
    this.#host = host
    this.#ws = ws
    this.#services = services
    this.#events = events
    host.innerHTML = SidebarView.#frame()
    const part = (/** @type {string} */ name) => /** @type {HTMLElement} */ (host.querySelector('[data-sidebar-part="' + name + '"]'))
    /** @param {string} name @param {() => Promise<any>} read @param {(data: any) => string} draw @returns {Section} */
    const section = (name, read, draw) => ({ el: part(name), read, draw, data: null, readings: 0, settled: Promise.resolve(), painted: '' })
    this.#sections = {
      notebooks: section('notebooks', () => services.notebooks.NotebookList(), SidebarView.#notebooks),
      diary: section('diary', () => services.notebooks.DiaryList(), SidebarView.#diary),
      chats: section('chats', () => services.workspace.ChatList(), SidebarView.#chats),
      tree: section('tree', () => services.workspace.FolderTree(), SidebarView.#tree),
      buffers: section('buffers', () => services.workspace.BufferList(), SidebarView.#buffers),
    }
    this.#treePane = part('library')
    this.#searchPane = part('search')
    this.#results = part('results')
    this.#input = /** @type {HTMLInputElement} */ (part('query'))
  }

  /** Listens for the sidebar's gestures and for what changes it. @returns {this} */
  attach() {
    this.#listen()
    this.#host.addEventListener('mousedown', (e) => { if (e.button === 0) this.#openRow(e) })
    this.#host.addEventListener('click', (e) => this.#click(e))
    this.#host.addEventListener('dragstart', (e) => this.#dragStart(e))
    this.#host.addEventListener('dragover', (e) => this.#dragOver(e))
    this.#host.addEventListener('dragleave', (e) => SidebarView.#closest(e, '.sidebar__dir')?.classList.remove('sidebar__dir--drag-over'))
    this.#host.addEventListener('drop', (e) => this.#drop(e))
    this.#host.addEventListener('dragend', () => this.#dragEnd())
    this.#input.addEventListener('focus', () => this.#input.select())
    this.#input.addEventListener('keydown', (e) => this.#searchKey(e))
    this.#input.addEventListener('input', () => {
      this.#mark(null)
      clearTimeout(this.#searchTimer)
      this.#searchTimer = setTimeout(() => this.#search(), SidebarView.#SEARCH_DELAY)
    })
    return this
  }

  /** Marks the rows of container uuid as the active tab's, and no other. @param {string} uuid "" for none */
  setActive(uuid) {
    this.#active = uuid
    this.#markActive(this.#treePane)
  }

  /**
   * Scrolls the tree to the active tab's row when it is out of view, once the
   * readings begun have been painted. A row inside a collapsed folder or item
   * is not there, and nothing is expanded to show it.
   * @returns {Promise<void>} never rejects
   */
  async revealActive() {
    await Promise.all(Object.values(this.#sections).map((section) => section.settled))
    this.#treePane.querySelector('[data-active]')?.scrollIntoView({ block: 'nearest' })
  }

  /** Puts the caret in the Library search, selecting what it holds, and shows
   *  the search, blank, when the tree is shown. */
  focusSearch() {
    if (this.#searchPane.hidden) {
      this.#input.value = ''
      this.#search()
      this.#show(true)
    }
    this.#input.focus()
    this.#input.select()
  }

  /**
   * The synced notebook or diary chunk uuid as its item was last read, listed
   * whether or not the item is expanded; null when neither has it.
   * @param {string} uuid @returns {NotebookRow|null}
   */
  notebook(uuid) {
    /** @type {NotebookRow[]} */
    const rows = [...(this.#sections.notebooks.data?.notebooks ?? []),
      ...(this.#sections.diary.data?.devices ?? []).flatMap((/** @type {any} */ device) => device.chunks)]
    return rows.find((row) => row.uuid === uuid) ?? null
  }

  #listen() {
    const documents = () => {
      this.#read('tree')
      this.#read('buffers')
      if (!this.#searchPane.hidden) this.#search()
    }
    const notebooks = () => { this.#read('notebooks'); this.#read('diary') }
    const chats = () => { this.#read('chats') }
    const container = (/** @type {string} */ kind, /** @type {boolean} */ named) => {
      if (kind === ContainerKind.NotebookKind) notebooks()
      else if (kind === ContainerKind.ChatKind) chats()
      else if (named && (kind === ContainerKind.KindNote || kind === ContainerKind.KindBuffer)) documents()
    }
    this.#events.addEventListener(InvalidationService.invalidationName(Topic.TopicFolders), documents)
    this.#events.addEventListener(InvalidationService.invalidationName(Topic.TopicInk), notebooks)
    this.#events.addEventListener(InvalidationService.CONTAINERS_RESYNC, chats)
    this.#events.addEventListener('sieve:container-updated', (e) => {
      const { kind, change } = /** @type {CustomEvent} */ (e).detail ?? {}
      container(kind, change === ContainerChange.ChangeMeta || change === ContainerChange.ChangeLocation)
    })
    this.#events.addEventListener('sieve:container-deleted', (e) => container(/** @type {CustomEvent} */ (e).detail?.kind, true))
  }

  /** @param {SectionName} name @returns {Promise<void>} never rejects */
  #read(name) {
    const section = this.#sections[name], reading = ++section.readings
    section.settled = Promise.resolve().then(section.read).then((data) => {
      if (reading !== section.readings) return
      section.data = data
      this.#paint(section)
    }).catch((err) => { console.warn('[sidebar] not read: ' + name, err) })
    return section.settled
  }

  /** Paints what was last read of `section`, leaving alone what is painted
   *  already; the row that had the focus has it again.
   *  @param {Section} section */
  #paint(section) {
    const html = section.draw(section.data)
    if (html === section.painted) return
    const key = (/** @type {Element|null|undefined} */ button) => button instanceof HTMLElement
      ? button.dataset.sidebarToggle || button.dataset.ctxId || button.dataset.sidebarToday : undefined
    const focused = key(section.el.querySelector('button:focus'))
    section.painted = html
    section.el.innerHTML = html
    this.#markActive(section.el)
    if (focused) {
      const again = [...section.el.querySelectorAll('button')].find((button) => key(button) === focused)
      again?.focus({ preventScroll: true })
    }
  }

  /** @param {HTMLElement} within */
  #markActive(within) {
    for (const row of within.querySelectorAll('.sidebar__file')) {
      row.toggleAttribute('data-active', !!this.#active && row.getAttribute('data-ctx-id') === this.#active)
    }
  }

  /** @param {boolean} search whether the search is shown, or the tree */
  #show(search) {
    this.#searchPane.hidden = !search
    this.#treePane.hidden = search
  }

  /** @param {Event} e */
  #openRow(e) {
    const row = SidebarView.#closest(e, '.sidebar__file[data-ctx-id]')
    if (row) this.#ws.open(row.dataset.ctxId || '')
  }

  /** @param {MouseEvent} e */
  #click(e) {
    const el = SidebarView.#closest(e, '[data-sidebar-do], [data-sidebar-toggle], [data-sidebar-today], [data-container]')
    if (!el) {
      if (e.detail === 0) this.#openRow(e)
      return
    }
    const { sidebarDo, sidebarToggle, sidebarToday } = el.dataset
    if (sidebarToggle !== undefined) this.#toggle(el, sidebarToggle)
    else if (sidebarToday !== undefined) this.#openToday(sidebarToday)
    else if (sidebarDo === 'search') this.focusSearch()
    else if (sidebarDo === 'new-note') this.#ws.newNote()
    else if (sidebarDo === 'settings') this.#ws.settings.show()
    else if (sidebarDo === 'close-search') this.#show(false)
    else { this.#mark(el); this.#openHit(el) }
  }

  /** @param {HTMLElement} el @param {string} id */
  #toggle(el, id) {
    const name = /** @type {SectionName} */ (/** @type {HTMLElement} */ (el.closest('[data-sidebar-part]')).dataset.sidebarPart)
    this.#services.workspace.SetFolderOpen(id, el.getAttribute('aria-expanded') !== 'true')
      .catch((err) => console.warn('[sidebar] not kept whether it is expanded', id, err))
      .then(() => this.#read(name))
  }

  /** @param {string} device */
  #openToday(device) {
    this.#services.notebooks.DiaryToday(device)
      .then((address) => address ? this.#ws.openAddress(address) : undefined)
      .catch((err) => console.warn('[sidebar] today opens nothing', err))
  }

  /** @param {DragEvent} e */
  #dragStart(e) {
    const file = SidebarView.#closest(e, '.sidebar__file')
    if (!file) return
    this.#dragged = { id: file.dataset.ctxId || '', parent: file.dataset.ctxParentId || '' }
    file.classList.add('sidebar__file--dragged')
    if (!e.dataTransfer) return
    e.dataTransfer.effectAllowed = 'move'
    e.dataTransfer.setData('text/plain', this.#dragged.id)
    const ghost = document.createElement('div')
    ghost.className = 'sidebar__ghost'
    ghost.textContent = file.dataset.ctxName || ''
    document.body.appendChild(ghost)
    e.dataTransfer.setDragImage(ghost, 10, 10)
    setTimeout(() => ghost.remove(), 0)
  }

  /** The folder a drag is over, when the note dragged is not in it already.
   *  @param {Event} e @returns {HTMLElement|null} */
  #dropFolder(e) {
    const dir = this.#dragged ? SidebarView.#closest(e, '.sidebar__dir') : null
    return dir && dir.dataset.ctxId !== this.#dragged?.parent ? dir : null
  }

  /** @param {DragEvent} e */
  #dragOver(e) {
    const dir = this.#dropFolder(e)
    if (!dir) return
    e.preventDefault()
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
    dir.classList.add('sidebar__dir--drag-over')
  }

  /** @param {DragEvent} e */
  #drop(e) {
    const dir = this.#dropFolder(e)
    if (!dir || !this.#dragged) return
    e.preventDefault()
    this.#services.library.Move(this.#dragged.id, dir.dataset.ctxId || '')
      .catch((err) => console.warn('[sidebar] the note was not moved', err))
  }

  #dragEnd() {
    this.#dragged = null
    for (const look of ['sidebar__file--dragged', 'sidebar__dir--drag-over']) {
      for (const el of this.#host.querySelectorAll('.' + look)) el.classList.remove(look)
    }
  }

  /** Searches for what the input holds and paints what is found, unless a later
   *  search has begun; the result chosen stays chosen while it is still found. */
  #search() {
    clearTimeout(this.#searchTimer)
    const search = ++this.#searches, query = this.#input.value
    const paint = (/** @type {string} */ html) => {
      if (search !== this.#searches) return
      const { container, at } = this.#chosen()?.dataset ?? {}
      const top = this.#results.scrollTop
      this.#results.innerHTML = html
      this.#results.scrollTop = top
      if (container) this.#mark(this.#hits().find((hit) => hit.dataset.container === container && hit.dataset.at === at) ?? null)
    }
    if (!query) { paint(SidebarView.#found('', [])); return }
    Promise.resolve().then(() => this.#services.workspace.Search(SearchScope.SearchSidebar, query))
      .then((hits) => paint(SidebarView.#found(query, hits)))
      .catch((err) => console.warn('[sidebar] the library was not searched', err))
  }

  /** @param {KeyboardEvent} e */
  #searchKey(e) {
    if (e.isComposing || e.keyCode === 229) return
    if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return
    if (e.key === 'Escape') { e.preventDefault(); this.#show(false); return }
    const hits = this.#hits(), chosen = this.#chosen()
    if (!hits.length) return
    const at = chosen ? hits.indexOf(chosen) : -1
    if (e.key === 'ArrowDown') this.#choose(hits[(at + 1) % hits.length])
    else if (e.key === 'ArrowUp') this.#choose(hits[at < 0 ? hits.length - 1 : (at - 1 + hits.length) % hits.length])
    else if (e.key === 'Enter' && chosen) this.#openHit(chosen)
    else return
    e.preventDefault()
  }

  /** @returns {HTMLElement[]} */
  #hits() { return /** @type {HTMLElement[]} */ ([...this.#results.querySelectorAll('[data-container]')]) }

  /** @returns {HTMLElement|null} the result chosen */
  #chosen() { return this.#results.querySelector('.' + SidebarView.#ACTIVE_HIT) }

  /** @param {HTMLElement|null} hit the result to show as chosen, and no other */
  #mark(hit) {
    for (const row of this.#hits()) {
      row.classList.toggle(SidebarView.#ACTIVE_HIT, row === hit)
      if (row === hit) row.setAttribute('aria-selected', 'true')
      else row.removeAttribute('aria-selected')
    }
  }

  /** @param {HTMLElement} hit */
  #choose(hit) {
    this.#mark(hit)
    hit.scrollIntoView({ block: 'nearest' })
  }

  /**
   * Opens a result: at the place its terms were found when it names one, with
   * its first match found when it was found by its content, otherwise as it was
   * left.
   * @param {HTMLElement} hit
   */
  #openHit(hit) {
    const { container = '', at, sought = '' } = hit.dataset
    if (at) this.#ws.openSoughtAt(container, at, sought)
    else if (sought) this.#ws.openSought(container, sought)
    else this.#ws.open(container)
  }

  /** @returns {string} */
  static #frame() {
    const S = SidebarView
    const button = (/** @type {string} */ does, /** @type {string} */ title, /** @type {string} */ icon) =>
      '<button type="button" class="sidebar__icon-btn" ' + does + ' title="' + title + '">' + S.#svg(icon, '', 18) + '</button>'
    return '<div class="sidebar__pane" data-sidebar-part="library">' +
      '<div class="sidebar__header"><span class="sidebar__title">Library</span><div class="sidebar__buttons">' +
      button('data-sidebar-do="search"', 'Search Library (⌘⇧F)', S.#MAGNIFIER) +
      button('data-sidebar-do="new-note"', 'New Note (⌘N)', '<line x1="12" y1="5" x2="12" y2="19"/><line x1="5" y1="12" x2="19" y2="12"/>') +
      button('data-action="create-folder"', 'Create Folder',
        '<path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"/><line x1="12" y1="11" x2="12" y2="17"/><line x1="9" y1="14" x2="15" y2="14"/>') +
      button('data-sidebar-do="settings"', 'Settings (⌘,)', S.#GEAR) +
      '</div></div>' +
      '<div class="sidebar__content">' +
      '<div class="ink-tree" data-sidebar-part="notebooks"></div>' +
      '<div class="ink-tree" data-sidebar-part="diary"></div>' +
      '<div class="ink-tree" data-sidebar-part="chats"></div>' +
      '<div data-sidebar-part="tree"></div>' +
      '<div class="buffers-tree" data-sidebar-part="buffers"></div>' +
      '</div></div>' +
      '<div class="sidebar__pane store-search" data-sidebar-part="search" hidden>' +
      '<div class="store-search__header"><h3 class="store-search__title">' + S.#svg(S.#MAGNIFIER) + 'Library Search</h3>' +
      '<button type="button" class="store-search__close" data-sidebar-do="close-search" title="Close Search">' +
      S.#svg('<line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/>', '', 16) + '</button></div>' +
      '<div class="store-search__input-wrapper"><div class="store-search__field">' + S.#svg(S.#MAGNIFIER) +
      '<input type="text" class="store-search__input" data-sidebar-part="query" placeholder="Search library..."></div></div>' +
      '<div class="store-search__results scrollbar-hide" data-sidebar-part="results"></div></div>'
  }

  /** @param {NotebookList} list @returns {string} */
  static #notebooks(list) {
    const S = SidebarView
    if (!list.shown) return ''
    const { live, notebooks } = list
    return S.#item('ink-tree', TreeItem.TreeNotebooks, list.open, 'Notebooks: the notebooks synced from your tablets',
      S.#svg(S.#PEN, 'ink-icon') + '<span class="ink-tree__name">Notebooks</span>' +
      (!list.open && live && !live.waiting ? '<span class="ink-tree__live-dot" title="The tablet is writing"></span>' : '')) +
      (!list.open ? '' : (live ? S.#live(live) : '') +
        (notebooks.length ? notebooks.map((row) => S.#notebook(row, 1)).join('') : S.#empty('No synced notebooks yet')))
  }

  /** @param {NonNullable<NotebookList['live']>} live @returns {string} */
  static #live(live) {
    const S = SidebarView, name = 'Live' + (live.device ? ' · ' + live.device : '')
    const says = live.waiting ? 'Waiting for the tablet' : 'The tablet is writing'
    return S.#row({ id: live.uuid, type: 'inkLive', name, look: 'ink-tree__item ink-tree__item--live' + (live.waiting ? ' ink-tree__item--waiting' : ''),
      title: says + (live.note ? ': ' + live.note : ''), depth: 1 },
    S.#svg(S.#LIVE, 'ink-icon') + '<span class="ink-tree__text"><span class="ink-tree__label">' + S.#escape(name) + '</span>' +
      '<span class="ink-tree__meta">' + S.#escape(live.waiting ? says : live.note || 'Untitled notebook') + '</span></span>')
  }

  /** A synced notebook or a diary chunk. @param {NotebookRow} row @param {number} depth @returns {string} */
  static #notebook(row, depth) {
    const S = SidebarView, name = row.name || 'Untitled notebook'
    return S.#row({ id: row.uuid, type: 'notebook', name, depth,
      look: 'ink-tree__item' + (row.whiteboard ? ' ink-tree__item--whiteboard' : '') + (row.absent ? ' ink-tree__item--absent' : ''),
      title: (row.whiteboard ? 'Whiteboard: ' : '') + name + (row.absent ? ' (not on the tablet: deleted there or no longer shared)' : '') +
        (row.unreadable ? ' (holds records this Sieve does not understand: a newer Sieve is needed to sync it)' : '') },
    S.#svg(row.diary ? S.#CALENDAR : row.whiteboard ? S.#BOARD : S.#PEN, 'ink-icon') +
      '<span class="ink-tree__label">' + S.#escape(name) + '</span>' +
      (row.absent ? '<span class="ink-tree__absent">not on tablet</span>' : '') +
      (row.unreadable ? '<span class="ink-tree__unreadable">needs a newer Sieve</span>' : '') +
      '<span class="ink-tree__meta ink-tree__meta--count">' + row.pages + (row.pages === 1 ? ' page' : ' pages') + '</span>')
  }

  /** @param {DiaryList} list @returns {string} */
  static #diary(list) {
    const S = SidebarView
    if (!list.shown) return ''
    const chunks = (/** @type {DiaryList['devices'][number]} */ device, /** @type {number} */ depth) =>
      device.chunks.map((row) => S.#notebook(row, depth)).join('')
    const device = (/** @type {DiaryList['devices'][number]} */ d) => {
      const name = d.name || 'Unnamed device'
      return '<button type="button" class="sidebar__file ink-tree__item" data-sidebar-today="' + S.#escape(d.id) + '" style="padding-left:' + S.#indent(1.5, 1) +
        '" title="' + S.#escape(name) + ': open today\'s page">' + S.#svg(S.#CALENDAR, 'ink-icon') +
        '<span class="ink-tree__label">' + S.#escape(name) + '</span></button>' + chunks(d, 2)
    }
    return '<div class="ink-tree__row" style="padding-left:' + S.#indent(0.75, 0) + '">' +
      '<button type="button" class="ink-tree__chevron diary-tree__toggle" data-sidebar-toggle="' + TreeItem.TreeDiary + '" aria-expanded="' + list.open +
      '" title="' + (list.open ? 'Collapse' : 'Expand') + ' the Diary">' + S.#chevron(list.open) + '</button>' +
      '<button type="button" class="diary-tree__open" data-sidebar-today="' + S.#escape(list.today) + '" title="Diary: open today\'s page">' +
      S.#svg(S.#CALENDAR, 'ink-icon') + '<span class="ink-tree__name">Diary</span></button></div>' +
      (!list.open ? '' : list.devices.length === 1 ? chunks(list.devices[0], 1) : list.devices.map(device).join(''))
  }

  /** @param {ChatList} list @returns {string} */
  static #chats(list) {
    const S = SidebarView, now = new Date()
    return S.#item('ink-tree', TreeItem.TreeChats, list.open, 'Chats: your conversations with a model',
      S.#svg(S.#BUBBLE, 'ink-icon') + '<span class="ink-tree__name">Chats</span>', ' data-ctx-id="' + TreeItem.TreeChats + '" data-ctx-type="chats" data-ctx-name="Chats"') +
      (!list.open ? '' : !list.groups.length ? S.#empty('No chats yet') : list.groups.map((group) =>
        '<div class="chats-tree__group" role="heading" aria-level="3" style="padding-left:' + S.#indent(1.5, 1) + '">' + S.#DAYS[group.day] + '</div>' +
        group.chats.map((chat) => S.#row({ id: chat.uuid, type: 'chat', name: chat.name, look: 'ink-tree__item', title: chat.name, depth: 1 },
          S.#svg(S.#BUBBLE, 'ink-icon') + '<span class="ink-tree__label">' + S.#escape(chat.name) + '</span>' +
          (chat.modified ? '<span class="chats-tree__when">' + S.#when(new Date(chat.modified), now) + '</span>' : ''))).join('')).join(''))
  }

  /** @param {TreeEntry[]} entries @returns {string} */
  static #tree(entries) {
    return entries.length ? entries.map((entry) => SidebarView.#entry(entry, 0)).join('') : '<div class="sidebar__empty">No filed documents yet</div>'
  }

  /** @param {TreeEntry} entry @param {number} depth @returns {string} */
  static #entry(entry, depth) {
    const S = SidebarView, id = S.#escape(entry.id), name = S.#escape(entry.name)
    if (entry.folder) {
      return '<button type="button" class="sidebar__dir" style="padding-left:' + S.#indent(0.75, depth) + '" data-sidebar-toggle="' + id + '" aria-expanded="' + entry.open +
        '" data-ctx-id="' + id + '" data-ctx-type="folder" data-ctx-name="' + name + '">' +
        '<span class="sidebar__chevron">' + S.#chevron(entry.open) + '</span>' +
        (entry.open ? S.#svg('<path d="M6 14l1.45-2.9A2 2 0 0 1 9.24 10H20a2 2 0 0 1 1.94 2.5l-1.55 6a2 2 0 0 1-1.94 1.5H4a2 2 0 0 1-2-2V5c0-1.1.9-2 2-2h3.93a2 2 0 0 1 1.66.9l.82 1.2a2 2 0 0 0 1.66.9H18a2 2 0 0 1 2 2v2"/>', 'sidebar__dir-icon')
          : S.#svg('<path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"/>', 'sidebar__dir-icon')) +
        '<span class="sidebar__dir-name">' + name + '</span></button>' +
        entry.children.map((child) => S.#entry(child, depth + 1)).join('')
    }
    return S.#row({ id: entry.id, type: 'note', name: entry.name, intent: entry.intent, depth, more: ' draggable="true" data-ctx-parent-id="' + S.#escape(entry.parent) + '"' },
      S.#svg(S.#NOTE + '<line x1="16" y1="13" x2="8" y2="13"/><line x1="16" y1="17" x2="8" y2="17"/>', 'sidebar__file-icon') +
      '<span class="sidebar__file-text">' + S.#trashMark(entry.intent) + '<span class="sidebar__file-name">' + name + '</span></span>')
  }

  /** @param {BufferList} list @returns {string} */
  static #buffers(list) {
    const S = SidebarView
    const icon = S.#svg('<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" stroke-dasharray="3 3"/><polyline points="14 2 14 8 20 8"/>', 'buffers-icon')
    return S.#item('buffers-tree', TreeItem.TreeBuffers, list.open, 'Buffers: what you have written and not yet filed',
      icon + '<span class="buffers-tree__name">Buffers</span><span class="buffers-tree__count">' + list.buffers.length + '</span>') +
      (!list.open ? '' : !list.buffers.length ? S.#empty('No buffers') : list.buffers.map((buffer) =>
        S.#row({ id: buffer.uuid, type: 'note', name: buffer.name, intent: buffer.intent, look: 'buffers-tree__item', title: buffer.name, depth: 1 },
          icon + S.#trashMark(buffer.intent) + '<span class="buffers-tree__label">' + S.#escape(buffer.name) + '</span>')).join(''))
  }

  /** The row of one of the four items, which expands it. `more` is attributes of
   *  its own. @param {'ink-tree'|'buffers-tree'} block its style's
   *  @param {TreeItem} id @param {boolean} open @param {string} title @param {string} inner @param {string} [more] @returns {string} */
  static #item(block, id, open, title, inner, more = '') {
    return '<button type="button" class="' + block + '__row" style="padding-left:' + SidebarView.#indent(0.75, 0) + '" data-sidebar-toggle="' + id +
      '" aria-expanded="' + open + '" title="' + title + '"' + more + '><span class="' + block + '__chevron">' + SidebarView.#chevron(open) + '</span>' + inner + '</button>'
  }

  /** A row that opens container `id`: `type` is its context menu's, `look` its
   *  classes besides, `more` attributes of its own.
   *  @param {{id: string, type: string, name: string, depth: number, intent?: string, look?: string, title?: string, more?: string}} row
   *  @param {string} inner @returns {string} */
  static #row({ id, type, name, depth, intent = '', look = '', title = '', more = '' }, inner) {
    const esc = SidebarView.#escape
    return '<button type="button" class="sidebar__file' + (look && ' ' + look) + '" style="padding-left:' + SidebarView.#indent(1.5, depth) + '" data-ctx-id="' + esc(id) +
      '" data-ctx-type="' + type + '" data-ctx-name="' + esc(name) + '" data-ctx-intent="' + esc(intent) + '"' + (title && ' title="' + esc(title) + '"') + more + '>' + inner + '</button>'
  }

  /** @param {string} query @param {SearchHit[]} hits @returns {string} */
  static #found(query, hits) {
    const S = SidebarView
    if (!hits.length) {
      return '<div class="store-search__msg">' + (query ? 'No results found for "' + S.#escape(query) + '"' : 'Enter a query to search the library') + '</div>'
    }
    return hits.map((hit) => {
      const matched = hit.matched ?? []
      const icon = hit.type === 'diary' ? S.#CALENDAR : hit.kind === ContainerKind.ChatKind ? S.#BUBBLE : hit.kind === ContainerKind.NotebookKind ? S.#PEN : S.#NOTE
      return '<div class="store-search__item" data-container="' + S.#escape(hit.container) + '"' + (hit.at ? ' data-at="' + S.#escape(hit.at) + '"' : '') +
        (hit.at || matched.includes(SearchField.SearchContent) ? ' data-sought="' + S.#escape(query) + '"' : '') + '>' +
        '<div class="store-search__item-info">' + S.#svg(icon, 'store-search__item-icon') +
        '<span class="store-search__item-name">' + S.#escape(hit.title) + '</span></div>' +
        '<div class="store-search__item-badges">' + S.#BADGES.filter(([field]) => matched.includes(/** @type {any} */ (field)))
          .map(([, words, look]) => '<span class="store-search__badge' + look + '">' + words + '</span>').join('') + '</div>' +
        (hit.detail ? '<div class="store-search__item-snippet">' + S.#escape(hit.detail) + '</div>' : '') + '</div>'
    }).join('')
  }

  /** When a chat last changed, as briefly as its age allows: the time on the day
   *  it is read, the weekday on the six days before, otherwise the day and month.
   *  @param {Date} at @param {Date} now @returns {string} */
  static #when(at, now) {
    const day = (/** @type {Date} */ d) => Date.UTC(d.getFullYear(), d.getMonth(), d.getDate())
    const days = (day(now) - day(at)) / SidebarView.#DAY
    if (days === 0) return String(at.getHours()).padStart(2, '0') + ':' + String(at.getMinutes()).padStart(2, '0')
    if (days > 0 && days < 7) return at.toLocaleDateString('en-US', { weekday: 'short' })
    return at.getDate() + ' ' + at.toLocaleDateString('en-US', { month: 'short' })
  }

  /** @param {string} words @returns {string} */
  static #empty(words) { return '<div class="sidebar__empty" style="padding-left:' + SidebarView.#indent(1.5, 1) + '">' + words + '</div>' }

  /** @param {string} intent @returns {string} */
  static #trashMark(intent) { return intent === UserIntent.IntentTrash ? '<span class="sidebar__trash" title="Marked as trash"></span>' : '' }

  /** @param {boolean} open @returns {string} */
  static #chevron(open) { return SidebarView.#svg(open ? '<polyline points="6 9 12 15 18 9"/>' : '<polyline points="9 18 15 12 9 6"/>') }

  /** @param {number} base @param {number} depth @returns {string} the left padding, in rem, of a row nested `depth` deep */
  static #indent(base, depth) { return (base + depth) + 'rem' }

  /** @param {string} body @param {string} [cls] @param {number} [size] @returns {string} */
  static #svg(body, cls = '', size = 14) {
    return '<svg' + (cls && ' class="' + cls + '"') + ' viewBox="0 0 24 24" width="' + size + '" height="' + size +
      '" stroke="currentColor" stroke-width="2" fill="none" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' + body + '</svg>'
  }

  /** @param {Event} e @param {string} selector @returns {HTMLElement|null} */
  static #closest(e, selector) { return e.target instanceof Element ? e.target.closest(selector) : null }

  /** @param {string} text @returns {string} text as HTML text or an attribute's value */
  static #escape(text) { return String(text ?? '').replace(/[&<>"']/g, (c) => '&#' + c.charCodeAt(0) + ';') }
}
