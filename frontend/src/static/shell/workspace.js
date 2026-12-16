// @ts-check
// The root of the JS component model: it holds the open Tabs, tracks the active
// one, and is the composition root that constructs every service and chrome
// child. The page's entry (shell/main.js) builds one over the ServiceContext and
// exposes it as `window.sieveWorkspace`, the only surviving global.

import { SieveTab } from './tab.js'
import { MountBinding } from './mount-binding.js'
import { LensTable } from './lens-table.js'
import { ContainerModelFeed } from '../container/container-model-feed.js'
import { DocumentService } from '../container/document-service.js'
import { ProviderAdapter } from '../container/provider-adapter.js'
import { PromptAdapter } from '../container/prompt-adapter.js'
import { BlockProviderAdapter } from '../container/block-provider-adapter.js'
import { InkProviderAdapter } from '../container/ink-provider-adapter.js'
import { InkConnections } from '../container/ink-connections.js'
import { ChatProviderAdapter } from '../container/chat-provider-adapter.js'
import { NoteEditor } from '../lens/document-editor/note-editor.js'
import { PromptEditor } from '../lens/prompt/prompt-editor.js'
import { BlockLens } from '../lens/block/block-lens.js'
import { DigitalNoteLens } from '../lens/ink/digital-note-lens.js'
import { LiveInkLens } from '../lens/ink/live-ink-lens.js'
import { ChatLens } from '../lens/chat/chat-lens.js'
import { SurfaceIntent } from '../lens/abstract-surface.js'
import { SpellControl } from './spell-control.js'
import { CommandService } from './command-service.js'
import { MentionService } from './mention-service.js'
import { DraftPaste } from './draft-paste.js'
import { InvalidationService } from './invalidation-service.js'
import { ContainerChange, SessionPart } from './service-context.js'
import { ContainerKind } from '../generated/bindings/sieve/sieve/domain/models.js'
import { InkPageDrawer } from './ink-page-drawer.js'
import { CommandBadges } from './command-badges.js'
import { AskPanel } from './ask-panel.js'
import { InsertDialogs } from './insert-dialogs.js'
import { MacroCatalog } from './macro-catalog.js'
import { CodeFormattingService } from '../renderers/code-formatting-service.js'
import { PrettierFormatter } from '../renderers/prettier-formatter.js'
import { FindDialog } from './find-dialog.js'
import { StatusBar } from './status-bar.js'
import { SaveStates } from './save-states.js'
import { SidebarView } from './sidebar-view.js'
import { AssetPlacement } from './asset-placement.js'
import { WorkspaceLensHost } from './workspace-lens-host.js'
import { WorkspaceToolbar } from './workspace-toolbar.js'
import { TabLabels } from './tab-labels.js'
import { ContainerActions } from './container-actions.js'
import { RunningJobs } from './running-jobs.js'
import { JobsStatus } from './jobs-status.js'
import { FocusDwell } from './focus-dwell.js'
import { WorkspaceMenus } from './workspace-menus.js'
import { ContextMenu } from '../renderers/context-menu.js'
import { EditorContextMenu } from '../lens/document-editor/context-menu.js'
import { SieveIcons } from '../base/icons.js'
import * as AppEvent from '../generated/bindings/events/index.js'

/** A document: a block tree that also projects itself as text. */
const DOCUMENT_MOUNTING = Object.freeze({ lens: NoteEditor, provider: BlockProviderAdapter, container: true, document: true })

export class SieveWorkspace {
  /** How each container kind is mounted: one line per kind with a lens of its
   *  own, and every other block kind read-only in the fallback lens. */
  static #LENSES = new LensTable(Object.freeze({
    note: DOCUMENT_MOUNTING,
    buffer: DOCUMENT_MOUNTING,
    prompt: Object.freeze({ lens: PromptEditor, provider: PromptAdapter, container: false, document: false }),
    'digital-note': Object.freeze({ lens: DigitalNoteLens, provider: InkProviderAdapter, container: true, document: false }),
    'ink-live': Object.freeze({ lens: LiveInkLens, provider: InkProviderAdapter, container: true, document: false }),
    chat: Object.freeze({ lens: ChatLens, provider: ChatProviderAdapter, container: true, document: false, pinsAskPanel: true }),
  }), Object.freeze({ lens: BlockLens, provider: ProviderAdapter, container: true, document: false }))

  /** @type {Map<string, SieveTab>} uuid → Tab */
  #tabs = new Map()

  /** @type {SieveTab|null} */
  #activeTab = null

  /** @type {Array<(tab: SieveTab|null) => void>} */
  #activeTabListeners = []

  /** @type {boolean} whether the boot has subscribed the page to the app's events,
   *  after which each tab made active is declared to the bound editor */
  #declaresActiveTab = false

  /** @type {Promise<void>} the settling of the last active-tab declaration
   *  queued: each goes to the bound editor once the one before has settled */
  #declaration = Promise.resolve()

  /** @type {string} the container the latest declaration queued names; one
   *  still waiting its turn that names another is not sent */
  #declaring = ''

  /** @type {Array<(ctx: import('../lens/document-editor/selection-model.js').SelectionContext|null) => void>}
   *  republishes the ACTIVE tab's selection stream only. */
  #selectionListeners = []

  /** @type {(() => void)|null} unsubscribe from the ACTIVE tab's onSelectionUpdate */
  #unsubActiveSelection = null

  /** @type {string} the active editor's uuid ('' when torn down). Load-bearing
   * staleness guard: initEditor sets this synchronously before the async load and
   * the load's `.then` re-checks it, so a later init supersedes an in-flight load. */
  #currentUuid = ''

  /** @type {HTMLElement|null} the active editor's mount element. QUIRK PRESERVED
   * (do NOT "fix"): this is NOT cleared on teardown. */
  #currentMountEl = null

  /** @type {string|null} last hovered block key — dedup for editor:blockhover. */
  #lastHoverKey = null

  /** @type {ReturnType<typeof setTimeout>|null} lazy scroll-persist debounce, for the active tab only */
  #scrollPersistTimer = null

  /** @type {boolean} a deletion took the active tab away, and the next tab strip
   *  rendered opens the tab it marks active unless something else is mounted by then */
  #reopenAfterDeletion = false

  /** @type {{uuid: string, leaf: string, seek: string|undefined}|null} the leaf `openAddress`
   *  asked revealed in the container it opened, and the text sought there, for the next
   *  activation to hand that container's lens; any activation takes it, so one of another
   *  container discards it */
  #pendingReveal = null

  /** @type {{uuid: string, text: string}|null} the text `openSought` is to find in the container it
   *  opened, for the next presentation to hand the find bar; any presentation takes it */
  #pendingSought = null

  /** @type {string|null|undefined} the insert anchor `beginFileAttach` captured
   *  before the file picker blurred the editor, held for `attachFile` to spend.
   *  `undefined` is "append", as every insert anchor reads it. */
  #pendingAttachAnchor = undefined

  /** @type {DocumentService} the document vocabulary over the bound services,
   *  folding what a call changed into #feed. */
  #documentService

  /** @type {ContainerModelFeed} one follower model per open container. The HOST's
   *  data plane: a lens sees only the provider a MountBinding wraps around it. */
  #feed

  /** @type {CommandService} the workspace command plane's slash-command tenant. */
  #commandService

  /** @type {MentionService} the plane's `@`-picker tenant. */
  #mentionService

  /** @type {InkConnections} the InkPagePort every lens hands its renderers: one
   *  connection per notebook, a mounted notebook's being its tab's. */
  #inkConnections
  /** @type {DraftPaste} the peer a paste into a draft asks for its blocks */
  #draftPaste

  /** @type {CodeFormattingService} what a menu asks to pretty-print source. Not
   *  a wire tenant at all — every formatter it holds runs in the browser. */
  #codeFormattingService

  /** @type {InvalidationService} what re-publishes what every view is told as DOM events */
  #invalidationService

  /** @type {InkPageDrawer} what draws a note's page when the app asks; held so it stays alive */
  #inkPageDrawer

  /** @type {SpellControl} the workspace's spelling verbs, and the toggle's state. */
  #spell

  /** @type {WorkspaceLensHost} the LensHost every lens this workspace mounts is handed */
  #lensHost

  /** @type {WorkspaceToolbar} the toolbar, showing the active tab's lens's answer */
  #toolbar

  /** @type {import('./service-context.js').ServiceContext} the page's one way to the Go services hosting it */
  #services

  /** @type {boolean} whether the desktop app tells this page of a file drop
   *  (`AppFilesDropped`), so an editor places one only when told */
  #nativeFileDrops = false

  /** @type {MacroCatalog} what this host offers a `{` picker: the block kinds,
   *  plus the URL verbs it owns the dialogs for. Built ONCE — a surface composes
   *  its own presets onto a read of it, and registers nothing. */
  #macroCatalog

  /**
   * @param {import('./service-context.js').ServiceContext} services the Go services hosting the page
   */
  constructor(services) {
    this.#services = services
    this.#feed = new ContainerModelFeed()
    this.#documentService = new DocumentService(services, this.#feed)
    this.#commandService = new CommandService(services)
    this.#mentionService = new MentionService(services.editor)
    this.#inkConnections = new InkConnections(this.#documentService, this.#feed, this.#mentionService, services)
    this.#draftPaste = new DraftPaste(services.editor)
    this.#codeFormattingService = new CodeFormattingService([new PrettierFormatter()])
    this.#invalidationService = new InvalidationService(services.events, services.desktop)
    this.#inkPageDrawer = new InkPageDrawer(services.events, services.notebooks)
    this.#spell = new SpellControl(services.editor)
    this.#lensHost = new WorkspaceLensHost(this, typeof document !== 'undefined' ? document : null)
    this.#macroCatalog = new MacroCatalog(this)
    this.#toolbar = new WorkspaceToolbar(typeof document !== 'undefined' ? document.getElementById('editor-toolbar') : null)
    if (typeof document !== 'undefined') {
      this.#jobs = new JobsStatus(document).attach()
      this.#dwell = new FocusDwell(document, (uuid) => {
        this.#services.editor.Focus(uuid).catch((err) => console.warn('[workspace] focus failed', uuid, err))
      })
      this.#contextMenu = new ContextMenu(document)
      new EditorContextMenu(this.#spell, SieveIcons).register(this.#contextMenu)
      new WorkspaceMenus(this.#services, this, document).register(this.#contextMenu)
    }
  }

  get documentService() { return this.#documentService }

  /** @returns {import('./service-context.js').DesktopBindings} the bound desktop, for the page's scripts that are not modules */
  get desktop() { return this.#services.desktop }

  /** @returns {import('./service-context.js').EditorBindings} the bound editor, for the page's scripts that are not modules */
  get editor() { return this.#services.editor }

  /** @returns {import('./service-context.js').PromptsBindings} the bound prompts, for the page's scripts that are not modules */
  get prompts() { return this.#services.prompts }

  /** @returns {import('./service-context.js').SessionBindings} the bound session, for the page's scripts that are not modules */
  get session() { return this.#services.session }

  /** @returns {import('./service-context.js').LibraryBindings} the bound library, for the page's scripts that are not modules */
  get library() { return this.#services.library }

  /** @returns {import('./service-context.js').NotebooksBindings} the bound notebooks, for the page's scripts that are not modules */
  get notebooks() { return this.#services.notebooks }

  get commandService() { return this.#commandService }

  get mentionService() { return this.#mentionService }

  get draftPaste() { return this.#draftPaste }

  get codeFormattingService() { return this.#codeFormattingService }

  get macroCatalog() { return this.#macroCatalog }

  get spell() { return this.#spell }

  /** @returns {WorkspaceLensHost} the LensHost every lens this workspace mounts is handed */
  get lensHost() { return this.#lensHost }

  /** @returns {{readonly running: number}} how many AI jobs run now */
  get jobs() { return this.#jobs || { running: 0 } }

  /** @returns {LensTable} which lens and provider each container kind is mounted with */
  static get lensTable() { return SieveWorkspace.#LENSES }

  /** @param {string} uuid @returns {SieveTab|null} */
  getTab(uuid) {
    return this.#tabs.get(uuid) ?? null
  }

  /** Opens (creates) a Tab for the uuid if not already tracked, marks it active.
   *  @param {string} uuid @param {string} [kind] the container's kind, as the server stated it
   *  @returns {SieveTab} */
  openTab(uuid, kind) {
    if (!uuid) throw new Error('SieveWorkspace.openTab: uuid is required')
    let tab = this.#tabs.get(uuid)
    if (!tab) {
      tab = new SieveTab(uuid, kind)
      this.#tabs.set(uuid, tab)
      tab.onHeldEdits(() => this.#markEdited(uuid))
    }
    this.#setActiveTab(tab)
    return tab
  }

  /** Closes the Tab for a uuid. If it was active, activeTab becomes null. The
   *  Ask panel's draft written for the container goes with it.
   *  @param {string} uuid */
  closeTab(uuid) {
    const tab = this.#tabs.get(uuid)
    if (tab) {
      this.#tabs.delete(uuid)
      if (this.#activeTab === tab) {
        this.#activeTab = null
        this.#switchSelectionSource(null)
        this.#notifyActiveTabListeners()
        this.#toolbar.show(null)
      }
    }
    this.#askPanel?.dropDraft(uuid)
  }

  /** @returns {SieveTab|null} */
  get activeTab() { return this.#activeTab }

  // These are the ONLY front-end entry points for tab mutation and the tabbar
  // render. Each asks the bound editor, then presents what the session now holds.

  /**
   * Opens (or focuses) the container for a uuid through the bound editor, which
   * decides what the uuid is, then presents the tab it answers: the strip, and
   * the editor mounted with the tab's kind, whose re-init drives
   * activateDocument — so there is no client prune here. A refusal is said in
   * the status bar and rejects.
   * @param {string} uuid @returns {Promise<any>}
   */
  open(uuid) {
    return this.#services.editor.OpenTab(uuid)
      .then((tab) => this.#present(tab))
      .catch((err) => { this.#sayFailure(err); throw err })
  }

  /**
   * Opens the container for a uuid and, once it is presented, finds `text` in it
   * and brings the first match into view. One that holds no match, or does not
   * offer find, opens as `open` opens it.
   * @param {string} uuid @param {string} text @returns {Promise<any>}
   */
  openSought(uuid, text) {
    const pending = { uuid: uuid, text: text }
    this.#pendingSought = pending
    return this.open(uuid).catch((/** @type {unknown} */ err) => {
      if (this.#pendingSought === pending) this.#pendingSought = null
      throw err
    })
  }

  /**
   * Opens the container `uuid` at `at`, the address of the place `text` was
   * found in it, as openAddress opens it with `text` sought there, and, once it
   * is presented, finds `text` in it as openSought does. When `at` opens
   * nothing the container itself is opened, with `text` still found.
   * @param {string} uuid @param {string} at @param {string} text @returns {Promise<any>}
   */
  async openSoughtAt(uuid, at, text) {
    const pending = { uuid: uuid, text: text }
    this.#pendingSought = pending
    try {
      return (await this.openAddress(at, text)) || (await this.open(uuid))
    } catch (err) {
      if (this.#pendingSought === pending) this.#pendingSought = null
      throw err
    }
  }

  /**
   * Opens what an address names — the verb behind clicking a mention, a
   * reference or a link — through the bound desktop's `Open`, which decides what
   * that is: a container's tab, a file handed to the system, a web page in the
   * browser. `uri` is OPAQUE to every line of this file. When Go answers a tab,
   * it is presented, and its lens reveals the leaf Go answered, handed `seek`,
   * the text the opener is looking for there, unread; the leaf reaches the lens
   * at the activation the presentation causes.
   * @param {string} uri @param {string} [seek]
   * @returns {Promise<boolean>} whether Go opened anything
   */
  async openAddress(uri, seek) {
    if (!uri) return false
    let opened
    try {
      opened = await this.#services.desktop.Open(uri)
    } catch (err) {
      console.warn('[workspace] address opens nothing:', uri, err)
      return false
    }
    if (!opened.tab) return true
    this.#pendingReveal = opened.leaf ? { uuid: opened.tab.id, leaf: opened.leaf, seek: seek } : null
    await this.#present(opened.tab)
    return true
  }

  /**
   * Reveals the file an asset holds at a Sieve address in the desktop's file
   * manager.
   * @param {string} uri
   * @returns {Promise<boolean>}
   */
  async revealFile(uri) {
    if (!uri) return false
    try {
      await this.#services.desktop.RevealAsset(uri)
      return true
    } catch (err) {
      console.warn('[workspace] file reveals nothing:', uri, err)
      return false
    }
  }

  /**
   * Exports the file an asset holds at a Sieve address via the desktop save dialog.
   * @param {string} uri
   * @returns {Promise<boolean>}
   */
  async exportFile(uri) {
    if (!uri) return false
    try {
      await this.#services.desktop.ExportAsset(uri)
      return true
    } catch (err) {
      console.warn('[workspace] file exports nothing:', uri, err)
      return false
    }
  }

  /** Makes a buffer and opens it in a tab. @returns {Promise<any>} */
  newNote() {
    return this.#services.editor.NewContainer(ContainerKind.KindBuffer)
      .then((buffer) => this.open(buffer.uuid))
      .catch((err) => this.#sayFailure(err))
  }

  /** Makes a chat and opens it in a tab. @returns {Promise<any>} */
  newChat() {
    return this.#services.editor.NewContainer(ContainerKind.ChatKind)
      .then((chat) => this.open(chat.uuid))
      .catch((err) => this.#sayFailure(err))
  }

  /** Says in the status bar why a call failed. @param {unknown} err */
  #sayFailure(err) {
    const text = err instanceof Error ? err.message : String(err)
    document.dispatchEvent(new CustomEvent('sieve:status-message', { detail: { text: text, error: true } }))
  }

  /** @param {string} uuid @returns {Promise<any>} */
  close(uuid) { return this.#closeTabs([uuid]) }

  /** Closes the tab of `uuid` when one is open, as `close` closes it.
   *  @param {string} uuid @returns {Promise<any>} */
  closeIfOpen(uuid) {
    return this.#openTabIds().includes(uuid) ? this.close(uuid) : Promise.resolve()
  }

  /**
   * Makes the stored version `version` of document `uuid` its content again.
   * What Go restored resets the container's model as a load, and the lens
   * showing it, when one does, loads it again as a whole: a restore is a load,
   * never a change, so it wipes the lens's undo history. Rejects when Go refuses.
   * @param {string} uuid @param {number} version @returns {Promise<void>}
   */
  async restore(uuid, version) {
    await this.#documentService.restore(uuid, version)
    await this.getTab(uuid)?.editor?.reload()
  }

  /** @returns {Promise<any>|void} */
  closeActiveTab() {
    if (this.#activeTab) return this.close(this.#activeTab.uuid)
  }

  /** The authoritative list of ALL open tab ids, read from the rendered strip and
   *  NOT #tabs: #tabs holds only tabs ACTIVATED this session, so one loaded from
   *  the session but never clicked has no entry.
   *  @returns {string[]} */
  #openTabIds() {
    return Array.from(document.querySelectorAll('#tabs-area [data-tab-id]'))
      .map((el) => /** @type {HTMLElement} */ (el).dataset.tabId)
      .filter((id) => !!id)
  }

  /** Closes every open tab. The server empties the session and mints one fresh
   *  note; the funnel prunes the old identities. @returns {Promise<any>} */
  closeAll() { return this.#closeTabs(this.#openTabIds()) }

  /** @param {string} keepUuid @returns {Promise<any>} */
  closeOthers(keepUuid) {
    return this.#closeTabs(this.#openTabIds().filter((u) => u !== keepUuid))
  }

  /**
   * The ONE close path: the bound editor closes the id SET, once every call made
   * about those containers has settled, and owns the active-tab re-point, the
   * Smart-Close filing and the empty-becomes-fresh-note. When the active tab is
   * among them its editor's edits are saved first (flushSave), so the calls
   * handing them over are on its container's queue ahead of the close. The tab
   * it answers active is presented, and the closed identities are pruned once
   * that has settled — AFTER the OOB editor mount has destroyed the outgoing
   * editor while #activeTab still pointed at it. Pruning earlier nulls
   * #activeTab first and leaks that editor.
   * @param {string[]} uuids @returns {Promise<any>}
   */
  #closeTabs(uuids) {
    if (!uuids.length) return Promise.resolve()
    const shown = this.activeEditor
    const saved = shown && uuids.includes(shown.uuid) ? this.flushSave() : Promise.resolve()
    return saved.then(() => this.#documentService.closeTabs(uuids))
      .then((active) => this.#present(active, () => { for (const uuid of uuids) this.closeTab(uuid) }))
      .catch((err) => this.#sayFailure(err))
  }

  /**
   * Moves the tab at `fromIdx` to insertion position `toPos` through the bound
   * editor and resolves once the strip it leaves has settled.
   * @param {number} fromIdx — source tab index
   * @param {number} toPos — target insertion position
   * @returns {Promise<any>}
   */
  reorder(fromIdx, toPos) {
    return this.#services.editor.MoveTab(fromIdx, toPos)
      .then(() => window.htmx ? this.#swapStrip(this.#fetchText('/ui/views/tabs')) : undefined)
  }

  /**
   * Presents `tab`, the session's active tab: the strip, and the editor mounted
   * for it out of band, swapped as one and settled before `settled` runs.
   * @param {{id: string, mode: string}} tab
   * @param {() => void} [settled] run once both have settled
   * @returns {Promise<void>}
   */
  #present(tab, settled) {
    if (!window.htmx) return Promise.resolve()
    const editor = '/ui/views/editor?uuid=' + encodeURIComponent(tab.id) + '&mode=' + encodeURIComponent(tab.mode || 'wysiwyg')
    return this.#swapStrip(Promise.all([this.#fetchText('/ui/views/tabs'), this.#fetchText(editor)])
      .then((parts) => parts.join('')), settled)
  }

  /** @param {string} url @returns {Promise<string>} the body `url` answers a GET with */
  #fetchText(url) {
    return fetch(url).then((res) => {
      if (!res.ok) throw new Error('GET ' + url + ': ' + res.status)
      return res.text()
    })
  }

  /**
   * Swaps the strip `html` is into #htmx-tabbar, with whatever it carries out of
   * band, settling as a request's swap does, and resolves once it has settled.
   * It is fetched and swapped rather than sent through htmx.ajax: htmx keeps one
   * request in flight per source and queues only the last, so a strip asked
   * while it is being refetched would be dropped. A strip swapped here is this
   * window's own, which the tab bar seats.
   * @param {Promise<string>} strip
   * @param {() => void} [settled] run once the strip has settled
   * @returns {Promise<void>}
   */
  #swapStrip(strip, settled) {
    if (!window.htmx) return Promise.resolve()
    return strip
      .then((html) => new Promise((resolve) => {
        const target = document.getElementById('htmx-tabbar')
        window.htmx.swap('#htmx-tabbar', html, { swapStyle: 'innerHTML' }, {
          eventInfo: { target },
          afterSettleCallback: () => { if (settled) settled(); resolve() },
        })
      }))
  }

  /**
   * Marks the tab of container uuid edited or not on the strip.
   * @param {string} uuid
   */
  #markEdited(uuid) {
    const tab = this.getTab(uuid)
    this.#tabLabels.markEdited(uuid, !!(tab && tab.holdsEdits) || this.#saveStates.edited(uuid) === true)
  }

  /** Fetches and renders the tab strip. The boot and invalidation refetch entry
   *  point — #htmx-tabbar carries no hx-get/hx-trigger of its own. After a
   *  deletion took the active tab away, the strip's active tab is opened once it
   *  lands, unless a tab has become active meanwhile.
   *  @returns {Promise<any>} */
  loadTabs() {
    return Promise.resolve(this.#ajax('GET', '/ui/views/tabs')).then((result) => {
      this.#reopenActive()
      return result
    })
  }

  #reopenActive() {
    if (!this.#reopenAfterDeletion) return
    this.#reopenAfterDeletion = false
    if (this.#activeTab) return
    const active = /** @type {HTMLElement|null} */ (document.querySelector('#tabs-area [data-tab-active]'))
    const uuid = active ? active.dataset.tabId : ''
    if (uuid) this.open(uuid)
  }

  /**
   * Shared htmx.ajax over the tabbar mount. Always resolves to a promise, so
   * `.then` prunes are safe even without htmx present.
   * @param {'GET'|'POST'} method
   * @param {string} url
   * @param {object} [extraOpts] — merged into the swap options
   * @returns {Promise<any>}
   */
  #ajax(method, url, extraOpts) {
    if (!window.htmx) return Promise.resolve()
    const opts = Object.assign({ target: '#htmx-tabbar', swap: 'innerHTML' }, extraOpts)
    return window.htmx.ajax(method, url, opts)
  }

  /**
   * Activates the document for a uuid, owning the editor lifecycle end-to-end.
   * The SINGLE place a previous editor is destroyed:
   *
   * - tab SWITCH: the previous editor and its mount are destroyed BEFORE the new
   *   one is created, so one container never has two models.
   * - TEARDOWN (uuid ''): the active editor is destroyed and its tab closed.
   * - Same-uuid re-activation: the editor and its mount are KEPT.
   *
   * The leaf an `openAddress` of this uuid asked revealed, and the text it
   * sought there, are handed to the tab's lens here, new or kept, before it is
   * presented again.
   *
   * @param {string} uuid — target container uuid, or '' to tear down
   * @param {object} [options] — passed to the lens constructor; the provider and
   *   loader are the host's own
   * @param {string} [kind] the container's kind, as the server stated it
   * @returns {SieveTab|null} the activated Tab, or null after a teardown
   */
  activateDocument(uuid, options, kind) {
    const reveal = this.#pendingReveal
    this.#pendingReveal = null
    const prev = this.#activeTab
    if (prev && prev.uuid !== uuid) {
      if (prev.editor) {
    // The ONE place a tab's editor goes away: pull its scroll coordinate and flush
    // it BEFORE the SelectionModel holding it is destroyed.
        this.#persistScroll(prev)
        prev.recordViewState(prev.editor.viewState)
        prev.editor.destroy()
        prev.detachEditor()
      }
      // The MOUNT goes with the editor: closing it discards the container's
      // follower model. The tab still holds the container in Go.
      this.#detachMount(prev)
      if (!uuid) this.closeTab(prev.uuid)
    }
    if (!uuid) {
      this.#sidebarView?.setActive('')
      return null
    }
    this.#sidebarView?.setActive(uuid)

    const tab = this.openTab(uuid, kind)
    if (!tab.editor) {
    // Close-before-open on ONE uuid: one container, one model.
      this.#detachMount(tab)
    // THE MOUNT SEQUENCE. The host builds the container's model and hands the
    // lens ONE dependency: the provider. Which lens and which provider depend on
    // what the container IS, and that decision is the LensTable's.
      const mounting = SieveWorkspace.#LENSES.lookup(tab.kind)
      const mount = new MountBinding(uuid, this.#documentService, this.#feed, tab.kind, mounting, this.#services)
      tab.attachMount(mount)
      this.#inkConnections.adopt(mount.provider)
      tab.attachEditor(new mounting.lens(uuid, Object.assign({
        provider: mount.provider,
        loadContainer: () => mount.load(),
        mentionService: this.#mentionService,
        macroCatalog: this.#macroCatalog,
        codeFormattingService: this.#codeFormattingService,
        inkPages: this.#inkConnections,
        lensHost: this.#lensHost,
        fileDropsArriveNatively: () => this.#nativeFileDrops,
        viewState: tab.viewState,
        focusComposer: () => this.#askPanel?.focusComposer(),
      }, options)))
    }
    if (reveal && reveal.uuid === uuid && tab.editor) tab.editor.reveal(reveal.leaf, reveal.seek)
    this.#toolbar.show(tab.editor)
    return tab
  }

  /**
   * Loads a mounted container again, into its model as a load, when `update`
   * says its content changed (`content`) and its traits say its view is to be
   * read again then. Any other change leaves the editor alone.
   * @param {Readonly<{uuid: string, change?: string}>} update
   */
  #reloadOnContentChange(update) {
    if (update.change !== ContainerChange.ChangeContent) return
    const mount = this.getTab(update.uuid)?.mount
    if (!mount?.traits?.reloadOnContentChange) return
    mount.load().catch((err) => console.warn('[workspace] the container could not be loaded again', update.uuid, err))
  }

  /** Closes `tab`'s mount, the InkPagePort letting go of it first.
   *  @param {SieveTab} tab */
  #detachMount(tab) {
    if (tab.mount) this.#inkConnections.drop(tab.mount.provider)
    tab.detachMount()
  }

  /** The live editor for the active tab, or null. Call sites speak the editor's
   *  DOMAIN methods; a disconnected editor no-ops transport-backed ops safely.
   *  @returns {import('../lens/abstract-editor.js').AbstractEditor|null} */
  get activeEditor() {
    return this.#activeTab ? this.#activeTab.editor : null
  }

  /** The active editor when it can edit blocks — the one a block verb (a caret
   *  anchor, an Explain, a placement) is addressed to — or null.
   *  @returns {import('../lens/document-editor/note-editor.js').NoteEditor|null} */
  activeBlockEditor() {
    const ed = this.activeEditor
    return ed && ed.getCapabilities().blocks ? /** @type {any} */ (ed) : null
  }

  /** The active editor when it can be asked (the `ask` capability) — the one the
   *  Ask panel's question is put to — or null.
   *  @returns {(import('../lens/abstract-editor.js').AbstractEditor & {askAi: (job: object) => Promise<void>})|null} */
  activeAskableLens() {
    const ed = this.activeEditor
    return ed && ed.getCapabilities().ask ? /** @type {any} */ (ed) : null
  }

  /** Every lens this host has mounted right now — the active tab's and the
   *  panel's draft. A host with several instruments on the page has several,
   *  and a gesture belongs to exactly one of them.
   *  @returns {Array<any>} */
  #mountedLenses() {
    return [this.activeEditor, this.#askPanel?.composer?.editor || null]
  }

  /** The mounted lens whose fixture contains `target`, or null outside them all.
   *  WHICH mount a gesture happened in is a fact about the GESTURE: a lens
   *  publishes the element it was mounted in, so nothing here names a mount and
   *  a second arrangement needs no second listener.
   *  @param {any} target the event target
   *  @returns {any|null} */
  #lensAt(target) {
    if (!target || typeof target.closest !== 'function') return null
    for (const lens of this.#mountedLenses()) {
      if (lens && lens.isMounted && lens.host && lens.host.contains(target)) return lens
    }
    return null
  }

  /**
   * Public entry point called from index.html. Opens/activates the shell Tab and
   * its editor, loads the body, and presents the surface. Falsy mountEl/uuid tears
   * the active editor down.
   * @param {HTMLElement|null} mountEl
   * @param {string} uuid
   * @param {string} [mode]
   * @param {string} [kind] the container's kind, as the server stated it
   */
  initEditor(mountEl, uuid, mode, kind) {
    const sought = this.#pendingSought && this.#pendingSought.uuid === uuid ? this.#pendingSought.text : ''
    if (sought) this.#pendingSought = null
    // Flush the previous editor while it is still attached, so its edits are
    // queued on ITS container before any teardown.
    const prev = this.activeEditor
    if (prev && prev.surface) this.flushSave()
    // initEditor never destroys editors directly: that is activateDocument's, and
    // the previous surface is unmounted by presentSurface or editor.destroy().

    if (!mountEl || !uuid) {
      // Teardown — #syncShell('') destroys the active editor and closes its tab.
      this.#syncShell('')
      this.#currentUuid = ''
      return
    }

    const isReload = uuid === this.#currentUuid
    // Set the staleness guard SYNCHRONOUSLY before the fetch: the load's `.then`
    // re-checks it, so a later init supersedes this load.
    this.#currentUuid = uuid
    this.#syncShell(uuid, kind)
    this.#currentMountEl = mountEl
    const wantMode = mode || this.#activeTab?.mode || 'wysiwyg'

    // The LOAD is a host act: it seeds the container's follower model and answers
    // with the facts only the host acts on. The lens is handed none of it; it
    // paints from the model on its subscription's bootstrap cue. It is made once
    // the declaration of the tab (#declareActiveTab) has settled, so a change Go
    // tells only of the declared tab is either in the load or told after it.
    const tab = this.#activeTab
    const mount = tab ? tab.mount : null
    if (!mount) return
    this.#declaration.then(() => mount.load())
      .then((data) => {
        if (this.#currentUuid !== uuid) return // a later init superseded this load

        const isMarkdown = wantMode === 'markdown' || data.meta.mode === 'markdown'

        const ed = this.activeEditor
        if (!ed) return
        // The editor's saved-fact baseline is the version this load served, and a
        // save can land the moment it mounts.
        ed.seedVersion(data.version)
        // The MODE is the host's to choose and the seed is the lens's to fetch:
        // this load answer says which shape the reader left the container in, and
        // nothing here hands over content. presentMode unmounts any previous
        // surface, then subscribes — and the subscription's first cue is what
        // paints.
        return ed.presentMode(isMarkdown ? 'markdown' : 'wysiwyg', mountEl).then(() => {
          if (this.#currentUuid !== uuid) return // a later init superseded this present
          // mode-changed fires only on an actual flip, not on the initial mount.
          if (this.#activeTab) this.#activeTab.recordMode(ed.mode)
          document.body.classList.toggle('markdown-mode', ed.mode === 'markdown')
          // The tab's own record is fresher than the persisted flag once this
          // session has one: the call recording a toggle may still be in flight.
          const recorded = this.#activeTab?.presenting
          return ed.setPresenting(recorded ?? data.presenting).then(() => {
            if (this.#currentUuid !== uuid) return
            this.#activeTab?.recordPresenting(ed.presenting)
            this.#mirrorPresenting()
            const scroll = data.scroll || 0
            if (isReload) {
              ed.restoreScroll(scroll)
            } else {
              const activeTab = this.#activeTab
              const fresh = activeTab ? !activeTab.hasActivated : true
              // Read returning viewState strictly from teardown record to avoid race with fresh editor selection
              const last = activeTab?.hasActivated ? activeTab.viewState : null
              ed.activated({ scroll, fresh, last })
              if (activeTab) activeTab.markActivated()
            }
            // After the reader's place is restored, which a match brought into view is to win over.
            this.#findDialog?.containerPresented(sought)
          })
        })
      })
      .catch((err) => { console.error('[editor] load failed', err) })
  }

  /**
   * Syncs the shell to a tab-lifecycle transition, and ONLY when a NEW editor
   * instance was created subscribes its mode-event reaction.
   * ATTACH-ONCE-PER-EDITOR-INSTANCE: a same-uuid re-init reuses the existing
   * editor and must NOT re-subscribe, or mode-changed would double-fire.
   * @param {string} uuid — target uuid, or '' to tear down
   * @param {string} [kind] the container's kind, as the server stated it
   */
  #syncShell(uuid, kind) {
    const existing = this.getTab(uuid)
    const hadEditor = !!(existing && existing.editor)
    const tab = this.activateDocument(uuid, undefined, kind)
    this.#mirrorPresenting()
    if (tab && tab.editor && !hadEditor) {
      tab.editor.onEvent(this.onEditorModeEvent.bind(this))
      // The lazy crash-safety flush, on top of the guaranteed one in
      // activateDocument. scroll-changed never fires the meaningful
      // selection-update broadcast, so this is a SEPARATE listener.
      tab.editor.onEvent((e) => { if (e.type === 'scroll-changed') this.#scheduleScrollPersist(tab) })
    }
  }

  /** Toggles Presentation Mode on the active editor, records the outcome on the
   *  session's tab and mirrors it onto the chrome. An editor that cannot present —
   *  a prompt, a document with no slide markers — changes nothing and sends nothing.
   *  @returns {Promise<boolean>} whether the active editor is now presenting */
  async togglePresentation() {
    const ed = this.activeEditor
    if (!ed || !ed.canEditBlocks) return false
    const before = ed.presenting
    const now = await ed.togglePresentation()
    if (now !== before) {
      this.#services.editor.SetPresenting(ed.uuid, now).catch((err) => console.warn('[workspace] set-presenting failed', ed.uuid, err))
    }
    this.#mirrorPresenting()
    return now
  }

  /** The workspace-owned `presenting` class on `body`, the selector shell.css
   *  hides the chrome by. It follows the ACTIVE editor, so a tab that is not
   *  presenting shows the chrome the session configures. */
  #mirrorPresenting() {
    document.body.classList.toggle('presenting', !!this.activeEditor?.presenting)
  }

  /** The non-toolbar chrome reactions to the editor's view events: the body
   *  `markdown-mode` class plus the tab-strip re-render, the failure alert, the
   *  body `presenting` class, a lens asking for something to be opened, a lens
   *  asking for its own menu, which the app's one context menu shows, and a lens
   *  saying the reader quoted, which the Ask panel puts into its draft.
   *
   *  `open-file` and `open-url` hand their `uri` to `openAddress`, as Go
   *  decides what opening it is.
   *  `open-container` names what to open by EITHER `uri`, an address the lens
   *  was handed, which `openAddress` resolves, OR `uuid`, a container the lens
   *  was handed, which `open` opens; an address is taken when both are given.
   *  The `seek` beside an address goes to `openAddress` with it, unread.
   *  `quote` hands the panel what it carries, `blockId` and `text`, with the
   *  uuid of the container the active tab holds.
   *  @param {{type: string, mode?: string, error?: unknown, uuid?: string, uri?: string, seek?: string, blockId?: string, text?: string, x?: number, y?: number, items?: ReadonlyArray<any>}} event */
  onEditorModeEvent(event) {
    if (event.type === SurfaceIntent.OPEN_CONTAINER) {
      if (event.uri) this.openAddress(event.uri, event.seek)
      else if (event.uuid) this.open(event.uuid)
    } else if (event.type === SurfaceIntent.OPEN_FILE || event.type === SurfaceIntent.OPEN_URL) {
      if (event.uri) this.openAddress(event.uri)
    } else if (event.type === SurfaceIntent.QUOTE) {
      const tab = this.#activeTab
      if (tab) this.#askPanel?.insertQuote(tab.uuid, event.blockId || '', event.text || '')
    } else if (event.type === SurfaceIntent.CONTEXT_MENU) {
      this.#contextMenu?.open(event.x || 0, event.y || 0, [...(event.items || [])])
    } else if (event.type === 'presenting-changed') {
      this.#mirrorPresenting()
    } else if (event.type === 'mode-changed') {
      document.body.classList.toggle('markdown-mode', this.activeEditor?.mode === 'markdown')
      this.loadTabs()
    } else if (event.type === 'mode-change-failed') {
      console.error('[editor] mode toggle failed; staying in ' + event.mode, event.error)
      window.alert('Mode switch failed — staying in ' + event.mode + ' mode.')
    }
  }

  /**
   * Ends the app as its window closes: the desktop is told first that this page
   * owns the shutdown, the active editor's edits are saved, the AI jobs running
   * now are waited for, and then the desktop is asked to quit.
   * @returns {Promise<void>}
   */
  async #close() {
    this.#services.desktop.ClosingAck().catch((err) => console.warn('[workspace] the desktop was not told the page owns the shutdown', err))
    await this.flushSave()
    await new RunningJobs(document, this.jobs).ended('Closing...', 'Waiting for AI background tasks to finish')
    this.#services.desktop.Quit().catch((err) => console.warn('[workspace] the desktop did not quit', err))
  }

  /**
   * Files container `uuid`, the active tab's when none is given, by `verb` once
   * the active editor's save has LANDED: filing reads what is on disk, and the
   * verb's call is not ordered with the save's.
   * Nothing is filed when there is no container.
   * @param {'file'|'metadata'|'keep-and-file'} verb @param {string} [uuid]
   * @returns {Promise<void>}
   */
  fileContainer(verb, uuid) {
    return this.saveAndSettle().then(() => {
      const id = uuid || this.#activeTab?.uuid
      if (id) this.#commandService.dispatchFiling(verb, id)
    })
  }

  /**
   * Saves the active editor's edits. For a container the editor holds, the
   * editor hands over the edits it holds (flushEdits) and one bound Flush is
   * queued behind the calls carrying them, both before this returns, and this
   * resolves once Go has written it. Any other editor saves itself (its
   * flushSave), and this resolves once it has. Never rejects.
   * @returns {Promise<void>}
   */
  flushSave() {
    const ed = this.activeEditor
    if (!ed) return Promise.resolve()
    const uuid = ed.uuid
    const tab = this.getTab(uuid)
    if (!tab || !SieveWorkspace.#LENSES.lookup(tab.kind).container) {
      return Promise.resolve(ed.flushSave()).then(() => undefined)
    }
    ed.flushEdits()
    return this.#documentService.call(uuid, () => this.#services.editor.Flush(uuid))
      .then(() => undefined, (err) => console.warn('[workspace] the save did not land', uuid, err))
  }

  /** Saves and resolves once the save has LANDED — for a caller whose next step
   *  reads the document from disk over another wire. @returns {Promise<void>} */
  saveAndSettle() {
    return this.activeEditor ? this.activeEditor.saveAndSettle() : Promise.resolve()
  }

  /**
   * Reloads the active tab when it shows `uuid` and is no container, as a
   * prompt is not: a container hears its own changes in its model and is left
   * alone. A caller that changed a prompt through a bound service asks this once
   * the change is made.
   * @param {string} [uuid] what was changed; none for any
   */
  reloadShown(uuid) {
    const tab = this.#activeTab
    if (tab && tab.uuid === this.#currentUuid && (uuid === undefined || uuid === tab.uuid) &&
        !SieveWorkspace.#LENSES.lookup(tab.kind).container) {
      this.initEditor(this.#currentMountEl, this.#currentUuid, this.activeEditor?.mode, tab.kind)
    }
  }

  /** Registers the app-level editor DOM listeners. Called once at module load. */
  bootEditorLifecycle() {
    document.addEventListener('notes:changed', () => this.reloadShown())

    // RECONCILIATION, not an operation: the app tells that a container is
    // already gone, and everything this workspace still holds for it goes too.
    // Deleting a BACKGROUND note reaches no element the delete's own response
    // swaps, which is why the news arrives as the app's event. A container that
    // goes with no response at all (the Live view ending) leaves the active tab
    // to the next tab strip rendered.
    //
    // Tearing down a MOUNTED editor here is the ORDINARY path, and it is safe:
    // destroy() performs exactly the unmount activateDocument performs on a
    // switch. It deliberately does NOT flush the scroll coordinate —
    // there is no document left to restore it into. Either order is idempotent.
    document.addEventListener('sieve:container-deleted', (e) => {
      const uuid = /** @type {CustomEvent} */ (e).detail?.uuid
      if (!uuid) return
      const tab = this.getTab(uuid)
      if (tab) {
        if (this.#activeTab === tab) this.#reopenAfterDeletion = true
        if (tab.editor) {
          tab.editor.destroy()
          tab.detachEditor()
        }
        this.#detachMount(tab)
        this.closeTab(uuid)
      }
      this.#inkConnections.deleted(uuid)
    })

    document.addEventListener('sieve:container-updated', (e) => {
      const update = /** @type {CustomEvent<import('../container/container-model.js').ContainerUpdate>} */ (e).detail
      if (!update?.uuid) return
      this.#feed.get(update.uuid)?.applyContainerUpdate(update)
      this.#tabLabels.rename(update.uuid, update.name)
      this.#reloadOnContentChange(update)
    })

    // What a job changed of a block, and what inspection found, reach the model
    // of the container they name, when one is mounted; else they are dropped.
    this.#services.events.on(AppEvent.EditorBlockChanged, (changed) => { this.#feed.get(changed?.uuid)?.applyBlockChanged(changed) })
    this.#services.events.on(AppEvent.EditorMarks, (marks) => { this.#feed.get(marks?.uuid)?.applyMarks(marks) })

    // A tab is marked edited from the same two words the status bar reads: what
    // the wire last said of its container, and that its lens still holds an edit
    // (openTab hears each tab say so). The strip is drawn again by the server, which marks
    // nothing, so every settle marks it again.
    this.#saveStates.onChanged((uuid) => this.#markEdited(uuid))
    const markAll = () => { for (const uuid of this.#tabLabels.shown()) this.#markEdited(uuid) }
    document.addEventListener('htmx:afterSettle', markAll)
    document.addEventListener('htmx:oobAfterSwap', markAll)

    // A file dropped on the page is told by the desktop app, not by the DOM:
    // the active editor places it where it landed.
    this.#services.events.on(AppEvent.AppFilesDropped, (at) => { this.activeBlockEditor()?.placeFileDrop(at.x, at.y) })
    this.#nativeFileDrops = true

    this.#services.events.on(AppEvent.AppClosing, () => { this.#close() })

    // Capture phase is load-bearing: it must win before link handlers.
    document.addEventListener('click', (e) => {
      if (window.isMod(e)) {
        const a = e.target.closest ? e.target.closest('a') : null
        if (a && a.href && a.href.match(/^https?:\/\//)) {
          e.preventDefault()
          e.stopPropagation()
          this.#services.desktop.OpenURL(a.href).catch((err) => console.warn('[workspace] the browser opens nothing:', a.href, err))
        }
      }
    }, true)

    // Suppress the native context menu inside ANY mounted lens (capture).
    document.addEventListener('contextmenu', (e) => {
      if (this.#lensAt(e.target)) e.preventDefault()
    }, true)

    // Editor context menu: in a mounted lens, not on a sieve block. The two
    // listeners are the two PHASES — suppress before anything else sees the
    // gesture, offer after a block's own handler has had its refusal (it stops
    // propagation) — and both resolve the same way.
    document.addEventListener('contextmenu', (e) => {
      const ed = this.#lensAt(e.target)
      if (!ed) return
      if (e.target.closest('.ai-block, .image-block, .web-clip-block, .sieve-block')) return
      // No link is scraped off the DOM: the menu resolves it from the DOCUMENT,
      // the only view carrying the mark's range for the Convert offers.
      document.dispatchEvent(new CustomEvent('sieve:contextmenu', {
        detail: { x: e.clientX, y: e.clientY, context: { type: 'editor', editor: ed.editorPane } }
      }))
    })

    // Fires only when the hovered block changes.
    document.addEventListener('mouseover', (e) => {
      const inMount = e.target.closest && e.target.closest('#tiptap-mount')
      const el = inMount ? e.target.closest('[data-id]') : null
      const key = el ? (el.getAttribute('data-kind') || 'prose') + '·' + el.getAttribute('data-id') : null
      if (key === this.#lastHoverKey) return
      this.#lastHoverKey = key
      document.dispatchEvent(new CustomEvent('editor:blockhover', {
        detail: el ? { id: el.getAttribute('data-id'), kind: el.getAttribute('data-kind') || 'prose' } : null
      }))
    })
  }

  // Each delegates DIRECTLY to a Workspace-owned child or to the active tab's
  // MOUNT. These public verbs ARE the component API the native menu calls.

  toggleFind() { this.#findDialog?.toggle() }

  findNext() { this.#findDialog?.next() }

  findPrev() { this.#findDialog?.prev() }

  /** Puts the caret in the Library search, the sidebar's. */
  findInNotes() { this.#sidebarView?.focusSearch() }

  /** @param {string} [url] optional href prefill */
  openWebClipDialog(url) { this.#insertDialogs?.openWebClip(url) }

  /** @param {string} [url] optional href prefill */
  openUrlCardDialog(url) { this.#insertDialogs?.openUrlCard(url) }

  /**
   * Copies the active container's export in `format` to the clipboard. A HOST
   * verb, not a lens one: the rendering and filtering the export applies are Go's,
   * not any lens's projection. The flush first is what includes what the user just
   * typed.
   *
   * The menu that asks for it is native, so the copy goes through the desktop
   * app's clipboard (the bound desktop's CopyText). A tab whose kind is mounted as no
   * document has nothing to export, and nothing is asked or shown.
   * @param {'markdown'|'confluence'|'confluence-cloud'} format the export format word Go renders
   * @returns {Promise<void>}
   */
  copyDocumentAs(format) {
    const tab = this.#activeTab
    const mount = tab ? tab.mount : null
    if (!tab || !mount || !SieveWorkspace.#LENSES.lookup(tab.kind).document) return Promise.resolve()
    return this.flushSave()
      .then(() => mount.exportAs(format))
      .then((text) => {
        if (text == null) return
        return this.#services.desktop.CopyText(text)
      })
      .catch((err) => { console.warn(`export (${format}) copy failed`, err) })
  }

  /**
   * Opens the file picker for an attach, capturing the insert ANCHOR first:
   * opening the picker blurs the editor, and the caret would re-derive to the end
   * of the document. NON-consuming, so a cancelled pick leaves the blank line.
   * It names no block kind: the paste-match registry decides that from the bytes.
   * No-op without a block-capable active editor.
   */
  beginFileAttach() {
    const editor = this.activeBlockEditor()
    if (!editor) return
    this.#pendingAttachAnchor = editor.captureImageInsert()
    const input = document.getElementById('tb-attach-input')
    if (input) /** @type {HTMLInputElement} */ (input).click()
  }

  /**
   * Attaches the file the picker returned, after the anchor `beginFileAttach`
   * captured, and spends that anchor. The created block arrives as a container
   * change; the promise reports only a failure.
   * @param {{mimeType: string, content: string, filename: string}} file
   * @returns {Promise<unknown>}
   */
  attachFile(file) {
    const afterBlockId = this.#pendingAttachAnchor
    this.#pendingAttachAnchor = undefined
    const mount = this.#activeTab ? this.#activeTab.mount : null
    const provider = mount ? /** @type {any} */ (mount.provider) : null
    if (!provider || typeof provider.paste !== 'function') return Promise.resolve()
    // context.filename is what says "this came from a FILE" rather than "this is
    // pasted text": without it a picked .yml is claimed by nobody.
    return provider.paste({
      kind: 'smart',
      entries: [{ mimeType: file.mimeType, content: file.content, context: { filename: file.filename } }],
    }, afterBlockId)
  }

  /** @param {(tab: SieveTab|null) => void} fn @returns {() => void} unsubscribe */
  onActiveTabChanged(fn) {
    this.#activeTabListeners.push(fn)
    return () => {
      this.#activeTabListeners = this.#activeTabListeners.filter(l => l !== fn)
    }
  }

  /**
   * Register a listener for the ACTIVE tab's selection stream. On an active-tab
   * change the previous subscription is dropped and the new tab's taken up, with
   * an immediate republish; an active-to-null teardown emits a null context.
   * @param {(ctx: import('../lens/document-editor/selection-model.js').SelectionContext|null) => void} fn
   * @returns {() => void} unsubscribe
   */
  onSelectionUpdate(fn) {
    this.#selectionListeners.push(fn)
    return () => {
      this.#selectionListeners = this.#selectionListeners.filter(l => l !== fn)
    }
  }

  /** @returns {import('../lens/document-editor/selection-model.js').SelectionContext|null} */
  getSelectionContext() {
    return this.#activeTab && this.#activeTab.editor
      ? this.#activeTab.editor.getSelectionContext()
      : null
  }

  /** Restore focus/selection on the active tab — a VERB on the Workspace, never on
   *  the frozen context. Safe no-op when nothing is open.
   *  @param {import('../lens/document-editor/selection-model.js').SelectionContext|null} ctx */
  setPosition(ctx) {
    if (ctx && this.#activeTab && this.#activeTab.editor) {
      this.#activeTab.editor.applyPosition(ctx)
    }
  }

  /** @param {SieveTab|null} tab */
  #setActiveTab(tab) {
    if (this.#activeTab === tab) {
      this.#askPanel?.pinFor(tab && SieveWorkspace.#LENSES.lookup(tab.kind).pinsAskPanel ? tab.uuid : null)
      if (tab && SieveWorkspace.#LENSES.lookup(tab.kind).pinsAskPanel && tab.editor) {
        tab.editor.activated({ fresh: false })
      }
      return
    }
    this.#activeTab = tab
    this.#dwell?.arm(tab?.uuid || '')
    this.#switchSelectionSource(tab)
    this.#notifyActiveTabListeners()
    this.#declareActiveTab()
  }

  /**
   * Declares the active tab's container the one the page shows, once the boot
   * has subscribed to the app's events (bootEvents). Declarations reach the
   * bound editor one at a time in the order they were made, each once the one
   * before has settled, so the last one Go hears names the tab shown; one still
   * waiting when a later one names another container is not sent.
   */
  #declareActiveTab() {
    const uuid = this.#activeTab?.uuid
    if (!this.#declaresActiveTab || !uuid) return
    this.#declaring = uuid
    this.#declaration = this.#declaration.then(() => {
      if (this.#declaring !== uuid) return
      return this.#services.editor.SetActiveTab(uuid)
        .catch((err) => console.warn('[workspace] the active tab was not declared', uuid, err))
    })
  }

  /**
   * Re-points the republished selection stream at the new active tab and
   * synthesizes an immediate republish, because a tab change IS a selection
   * change. Null-guarded: when the new tab has no editor yet, nothing is
   * synthesized and the tab's own forward delivers the first context.
   * @param {SieveTab|null} tab
   */
  #switchSelectionSource(tab) {
    if (this.#unsubActiveSelection) { this.#unsubActiveSelection(); this.#unsubActiveSelection = null }
    if (!tab) { this.#notifySelectionListeners(null); return }
    this.#unsubActiveSelection = tab.onSelectionUpdate((ctx) => this.#notifySelectionListeners(ctx))
    // The synth pulls from the MOUNT — the host end of the presence seam, which
    // holds the last advert the lens made.
    const synth = tab.getSelectionContext()
    if (synth) this.#notifySelectionListeners(synth)
  }

  #notifyActiveTabListeners() {
    const tab = this.#activeTab
    this.#askPanel?.pinFor(tab && SieveWorkspace.#LENSES.lookup(tab.kind).pinsAskPanel ? tab.uuid : null)
    for (const fn of this.#activeTabListeners) {
      try { fn(tab) } catch (e) { console.error('[SieveWorkspace] activeTabChanged listener threw', e) }
    }
  }

  /** @param {import('../lens/document-editor/selection-model.js').SelectionContext|null} ctx */
  #notifySelectionListeners(ctx) {
    for (const fn of this.#selectionListeners) {
      try { fn(ctx) } catch (e) { console.error('[SieveWorkspace] selectionUpdate listener threw', e) }
    }
  }

  /** Debounces a lazy scroll-persist for the ACTIVE tab. One timer suffices: only
   *  the active tab has a live editor to report scroll-changed from.
   *  @param {SieveTab} tab */
  #scheduleScrollPersist(tab) {
    if (this.#scrollPersistTimer) clearTimeout(this.#scrollPersistTimer)
    this.#scrollPersistTimer = setTimeout(() => {
      this.#scrollPersistTimer = null
      this.#persistScroll(tab)
    }, 3000)
  }

  /** Pulls a tab's scroll coordinate — a PULL, never a push — and persists it
   *  through the bound editor. Fire-and-forget: scroll is caret-class state.
   *  @param {SieveTab} tab */
  #persistScroll(tab) {
    if (this.#scrollPersistTimer) { clearTimeout(this.#scrollPersistTimer); this.#scrollPersistTimer = null }
    const ctx = tab.editor ? tab.editor.getSelectionContext() : null
    if (!ctx || ctx.scroll == null) return
    if (!tab.uuid) return
    this.#services.editor.SetScroll(tab.uuid, Math.round(ctx.scroll))
      .catch((err) => console.warn('[workspace] scroll', tab.uuid, err))
  }

  /** @type {AskPanel|null} the permanent Ask-panel child (constructed once) */
  #askPanel = null

  /** @type {InsertDialogs|null} the URL insert dialogs child */
  #insertDialogs = null

  /** @type {FindDialog|null} the find-and-replace bar child */
  #findDialog = null

  /** @type {CommandBadges|null} the command badges child */
  #commandBadges = null

  /** @type {StatusBar|null} the status-bar child (stats/save/blockid slots) */
  #statusBar = null

  /** @type {SaveStates} whether each container is edited, as the app last said */
  #saveStates = new SaveStates()

  /** @type {TabLabels} what each tab of the strip shows of its container */
  #tabLabels = new TabLabels(document)

  /** @type {SidebarView|null} keeps the sidebar's tree/search mode across invalidations */
  #sidebarView = null

  /** @type {AssetPlacement|null} the Assets tab's Insert and drag */
  #assetPlacement = null

  /** @type {ContainerActions|null} what a rendered dialog or menu item declares done to a container */
  #containerActions = null

  /** @type {ContextMenu|null} the one context menu, answering the editor's and the workspace's contexts */
  #contextMenu = null

  #contextMenuAttached = false

  /** @type {JobsStatus|null} the AI jobs running, drawn in the status bar */
  #jobs = null

  /** @type {FocusDwell|null} counts the user's dwell on the active tab's container */
  #dwell = null

  /** @type {number} see maxAttachmentBytes */
  #maxAttachmentBytes = Number.POSITIVE_INFINITY

  /** Constructs the Workspace-owned chrome children, once at module load. Each
   *  null-guards its structural DOM, so a headless import leaves writes no-ops. */
  bootChrome() {
    if (!this.#commandBadges) this.#commandBadges = new CommandBadges(null, (docUuid, element, holderId) => this.#addToDocument(docUuid, element, holderId))
    if (!this.#askPanel) this.#askPanel = new AskPanel(this, this.#commandService, this.#commandBadges, this.#mentionService)
    if (!this.#insertDialogs) this.#insertDialogs = new InsertDialogs(this)
    if (!this.#findDialog) this.#findDialog = new FindDialog(this)
    if (!this.#statusBar) this.#statusBar = new StatusBar(this, this.#saveStates)
    if (!this.#sidebarView) this.#sidebarView = new SidebarView(document, this).attach()
    if (!this.#assetPlacement) this.#assetPlacement = new AssetPlacement(this).attach()
    if (!this.#containerActions) this.#containerActions = new ContainerActions(document, this.#services.editor, this).attach()
    if (this.#contextMenu && !this.#contextMenuAttached) {
      this.#contextMenuAttached = true
      this.#contextMenu.attach()
      this.#dwell?.attach()
      SieveWorkspace.#drawIcons(document)
    }
  }

  /** Draws into each `[data-icon]` element of the page's own markup the icon it names.
   *  @param {Document} doc */
  static #drawIcons(doc) {
    for (const el of doc.querySelectorAll('[data-icon]')) {
      const icon = SieveIcons[el.getAttribute('data-icon') || '']
      if (icon) el.insertAdjacentHTML('afterbegin', icon)
    }
  }

  /**
   * Tells every view what it may have missed before it listened
   * (InvalidationService.resync), then declares the active tab to the bound
   * editor, as every tab made active from then on is: until the page declares
   * the tab it shows, the app tells it nothing of a container's blocks or
   * marks. Called once, after the boots that install the views' DOM listeners.
   * @returns {Promise<void>} never rejects
   */
  bootEvents() {
    return this.#invalidationService.resync().then(() => {
      this.#declaresActiveTab = true
      this.#declareActiveTab()
    })
  }

  /**
   * Reads the page's settings once (the bound editor's PageSettings) and hands
   * each to its owner: the commands to the CommandService, whether spelling is
   * checked to the SpellControl, and the attachment ceiling to
   * `maxAttachmentBytes`. With no library open there are none, and each owner
   * keeps its own default.
   * @returns {Promise<void>} never rejects
   */
  bootSettings() {
    return Promise.resolve()
      .then(() => this.#services.editor.PageSettings())
      .then((settings) => {
        this.#commandService.setCommands(settings.commands)
        this.#spell.enabled = settings.spellcheckEnabled
        this.#maxAttachmentBytes = settings.maxAttachmentBytes
      })
      .catch((err) => console.warn('[workspace] the page settings were not read', err))
  }

  /** @returns {number} the most bytes a file attached to the Ask panel may have; unbounded until the page settings are read */
  get maxAttachmentBytes() { return this.#maxAttachmentBytes }

  /** @returns {CommandBadges|null} */
  get commandBadges() { return this.#commandBadges }

  /**
   * Places a copy of a block of a popup answer in the document docUuid, when
   * that document is the active editor that can hold blocks.
   * @param {string} docUuid @param {{kind: string, attrs: Record<string, any>}} element @param {string} holderId
   * @returns {boolean} whether it was placed
   */
  #addToDocument(docUuid, element, holderId) {
    const ed = this.activeBlockEditor()
    if (!ed || ed.uuid !== docUuid) return false
    ed.addToDocument(element, holderId)
    return true
  }

  /** @returns {AskPanel|null} the permanent Ask-panel child */
  get askPanel() { return this.#askPanel }

  /** @returns {InsertDialogs|null} the URL insert dialogs child */
  get insertDialogs() { return this.#insertDialogs }

  /** @returns {FindDialog|null} the find-and-replace bar child */
  get findDialog() { return this.#findDialog }

  /**
   * Boots the tab strip and subscribes to the refresh signals every other panel
   * declares as an hx-trigger; the Workspace OWNS the tabbar render, so its mount
   * has no attributes of its own to carry them. The strip shows which tabs are
   * open (the session) and what each container is (its name, kind, filed state
   * and intent), so it refetches on a session-updated naming the tabs and on a container-updated
   * that says the .meta or the location of a container one of its tabs shows
   * changed. Whether a container is edited is marked in place (#markEdited).
   *
   * TWO SIGNALS, ONE SUBJECT: the app's event (told whoever made the change) and
   * the HX-Trigger response event (reaching only the request that made it).
   * Both are listened for because they answer different questions, and a
   * duplicate refetch is cheaper than a strip that lags its own click.
   */
  startTabbar() {
    const boot = () => { if (document.getElementById('htmx-tabbar')) this.loadTabs() }
    if (document.readyState === 'loading') {
      document.addEventListener('DOMContentLoaded', boot, { once: true })
    } else {
      boot()
    }
    const refresh = () => this.loadTabs()
    document.addEventListener('sieve:session-updated', (e) => {
      if (/** @type {CustomEvent} */ (e).detail?.parts?.includes(SessionPart.SessionTabs)) this.loadTabs()
    })
    document.addEventListener('sieve:container-updated', (e) => {
      const detail = /** @type {CustomEvent} */ (e).detail
      const shown = detail?.change === ContainerChange.ChangeMeta || detail?.change === ContainerChange.ChangeLocation
      if (shown && detail.uuid && this.getTab(detail.uuid)) this.loadTabs()
    })
    document.addEventListener('notes:changed', refresh)
  }
}
