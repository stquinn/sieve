// @ts-check
// The root of the JS component model: it paints the session Go gives it, mounts
// the lens of the session's active tab, and is the composition root that
// constructs every service and chrome child. The page's entry (shell/main.js)
// builds one over the ServiceContext and exposes it as `window.sieveWorkspace`,
// the only surviving global.

import { SieveTab } from './tab.js'
import { MountBinding } from './mount-binding.js'
import { LensTable } from './lens-table.js'
import { ContainerModelFeed } from '../container/container-model-feed.js'
import { DocumentService } from '../container/document-service.js'
import { ProviderAdapter } from '../container/provider-adapter.js'
import { BlockProviderAdapter } from '../container/block-provider-adapter.js'
import { InkProviderAdapter } from '../container/ink-provider-adapter.js'
import { InkConnections } from '../container/ink-connections.js'
import { ChatProviderAdapter } from '../container/chat-provider-adapter.js'
import { NoteEditor } from '../lens/document-editor/note-editor.js'
import { BlockLens } from '../lens/block/block-lens.js'
import { DigitalNoteLens } from '../lens/ink/digital-note-lens.js'
import { LiveInkLens } from '../lens/ink/live-ink-lens.js'
import { ChatLens } from '../lens/chat/chat-lens.js'
import { SurfaceIntent } from '../lens/abstract-surface.js'
import { CommandService } from './command-service.js'
import { MentionService } from './mention-service.js'
import { DraftPaste } from './draft-paste.js'
import { InvalidationService } from './invalidation-service.js'
import { ContainerChange } from './service-context.js'
import { ContainerKind, EditorMode } from '../generated/bindings/sieve/sieve/domain/models.js'
/** @typedef {import('../generated/bindings/sieve/sieve/domain/models.js').ExportFormat} ExportFormat */
/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').PageSession} PageSession */
/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').PageTab} PageTab */
import { InkPageDrawer } from './ink-page-drawer.js'
import { CommandBadges } from './command-badges.js'
import { AskPanel } from './ask-panel.js'
import { MacroCatalog } from './macro-catalog.js'
import { CodeFormattingService } from '../renderers/code-formatting-service.js'
import { PrettierFormatter } from '../renderers/prettier-formatter.js'
import { ModKey } from '../renderers/mod-key.js'
import { FindDialog } from './find-dialog.js'
import { StatusBar } from './status-bar.js'
import { ContainerPanel } from './container-panel.js'
import { SaveStates } from './save-states.js'
import { SidebarView } from './sidebar-view.js'
import { AssetPlacement } from './asset-placement.js'
import { WorkspaceLensHost } from './workspace-lens-host.js'
import { OrderedEditor } from './ordered-editor.js'
import { WorkspaceToolbar } from './workspace-toolbar.js'
import { TabStrip } from './tab-strip.js'
import { SessionLayout } from './session-layout.js'
import { LibraryChip } from './library-chip.js'
import { HelpDialog } from './help-dialog.js'
import { QuickSwitcher } from './quick-switcher.js'
import { SettingsDialog } from './settings-dialog.js'
import { ContainerActions } from './container-actions.js'
import { ItemDialogs } from './item-dialogs.js'
import { RunningJobs } from './running-jobs.js'
import { JobsStatus } from './jobs-status.js'
import { FocusDwell } from './focus-dwell.js'
import { WorkspaceMenus } from './workspace-menus.js'
import { ContextMenu } from '../renderers/context-menu.js'
import { EditorContextMenu } from '../lens/document-editor/context-menu.js'
import { SieveIcons } from '../base/icons.js'
import * as AppEvent from '../generated/bindings/events/index.js'

/** A document: a block tree that also projects itself as text. */
const DOCUMENT_MOUNTING = Object.freeze({ lens: NoteEditor, provider: BlockProviderAdapter, document: true })

export class SieveWorkspace {
  /** How each container kind is mounted: one line per kind with a lens of its
   *  own, and every other block kind read-only in the fallback lens. */
  static #LENSES = new LensTable(Object.freeze({
    [ContainerKind.KindNote]: DOCUMENT_MOUNTING,
    [ContainerKind.KindBuffer]: DOCUMENT_MOUNTING,
    [ContainerKind.NotebookKind]: Object.freeze({ lens: DigitalNoteLens, provider: InkProviderAdapter, document: false }),
    [ContainerKind.KindLive]: Object.freeze({ lens: LiveInkLens, provider: InkProviderAdapter, document: false }),
    [ContainerKind.ChatKind]: Object.freeze({ lens: ChatLens, provider: ChatProviderAdapter, document: false, pinsAskPanel: true }),
  }), Object.freeze({ lens: BlockLens, provider: ProviderAdapter, document: false }))

  /** @type {Map<string, SieveTab>} uuid → the Tab of each container a lens has been mounted for */
  #tabs = new Map()

  /** @type {SieveTab|null} the tab whose lens is mounted in #tiptap-mount */
  #shown = null

  /** @type {Array<(tab: SieveTab|null) => void>} */
  #activeTabListeners = []

  /** @type {PageSession} the session Go gave the page last, replaced whole by each it gives */
  #session = Object.freeze({ revision: 0, tabs: [], active: '', panels: /** @type {any} */ ({}), sizes: /** @type {any} */ ({}) })

  /** @type {Promise<void>} the settling of the last session call asked: each is
   *  made once the one before has settled */
  #calls = Promise.resolve()

  /** @type {boolean} the workspace has stopped, and asks and takes nothing more */
  #stopped = false

  /** @type {TabStrip|null} the tab strip, painted from #session */
  #strip = null

  /** @type {Array<(ctx: import('../lens/document-editor/selection-model.js').SelectionContext|null) => void>}
   *  republishes the ACTIVE tab's selection stream only. */
  #selectionListeners = []

  /** @type {(() => void)|null} unsubscribe from the ACTIVE tab's onSelectionUpdate */
  #unsubActiveSelection = null

  /** @type {HTMLElement|null} the element the shown tab's lens is mounted in */
  #mountEl = null

  /** @type {string|null} last hovered block key — dedup for editor:blockhover. */
  #lastHoverKey = null

  /** @type {ReturnType<typeof setTimeout>|null} lazy scroll-persist debounce, for the active tab only */
  #scrollPersistTimer = null

  /** @type {{uuid: string, leaf: string, seek: string|undefined}|null} the leaf `openAddress`
   *  asked revealed in the container it opened, and the text sought there, for the next
   *  activation to hand that container's lens; any activation takes it, so one of another
   *  container discards it */
  #pendingReveal = null

  /** @type {{uuid: string, text: string}|null} the text `openSought` is to find in the container it
   *  opened, for the next presentation to hand the find bar; any presentation takes it */
  #pendingSought = null

  /** @type {DocumentService} the host's document calls over the bound services */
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


  /** @type {WorkspaceLensHost} the LensHost every lens this workspace mounts is handed */
  #lensHost

  /** @type {WorkspaceToolbar} the toolbar, showing the active tab's lens's answer */
  #toolbar

  /** @type {import('./service-context.js').ServiceContext} the page's one way to the Go services hosting
   *  it, its editor the OrderedEditor's */
  #services

  /** @type {OrderedEditor} the bound editor as every call of the page makes it,
   *  each answer applied to #feed's model of the container it named */
  #editor

  /** @type {boolean} whether the desktop app tells this page of a file drop
   *  (`AppFilesDropped`), so an editor places one only when told */
  #nativeFileDrops = false

  /** @type {MacroCatalog} what this host offers a `{` picker: the block kinds
   *  and the moment. Built ONCE — a lens composes its own entries onto a read of
   *  it, and registers nothing. */
  #macroCatalog

  /**
   * @param {import('./service-context.js').ServiceContext} bound the Go services hosting the page
   */
  constructor(bound) {
    this.#feed = new ContainerModelFeed()
    this.#editor = new OrderedEditor(bound.editor, this.#feed)
    const services = bound.withEditor(this.#editor.editor)
    this.#services = services
    this.#documentService = new DocumentService(services, this.#editor)
    this.#commandService = new CommandService(services)
    this.#mentionService = new MentionService(services.workspace)
    this.#inkConnections = new InkConnections(this.#documentService, this.#feed, this.#mentionService, services)
    this.#draftPaste = new DraftPaste(services.editor)
    this.#codeFormattingService = new CodeFormattingService([new PrettierFormatter()])
    this.#invalidationService = new InvalidationService(services.events, services.desktop)
    this.#saveStates = new SaveStates(services.events)
    this.#inkPageDrawer = new InkPageDrawer(services.events, services.notebooks)
    this.#help = new HelpDialog(typeof document !== 'undefined' ? document : null, services.desktop)
    this.#quickSwitcher = new QuickSwitcher(typeof document !== 'undefined' ? document : null, services.workspace, (id) => this.open(id))
    this.#settingsDialog = new SettingsDialog(typeof document !== 'undefined' ? document : null, services)
    this.#itemDialogs = new ItemDialogs(typeof document !== 'undefined' ? document : null, services, this)
    this.#lensHost = new WorkspaceLensHost(this, services.desktop, services.editor, typeof document !== 'undefined' ? document : null)
    this.#macroCatalog = new MacroCatalog()
    this.#toolbar = new WorkspaceToolbar(typeof document !== 'undefined' ? document.getElementById('editor-toolbar') : null)
    if (typeof document !== 'undefined') {
      this.#jobs = new JobsStatus(document, services.events).attach()
      this.#dwell = new FocusDwell(document, (uuid) => {
        this.#services.workspace.Focus(uuid).catch((err) => console.warn('[workspace] focus failed', uuid, err))
      })
      this.#contextMenu = new ContextMenu(document)
      new EditorContextMenu(this.#documentService.spelling, SieveIcons).register(this.#contextMenu)
      this.#menus = new WorkspaceMenus(this.#services, this, this.#itemDialogs, (uuid) => this.#sidebarView?.notebook(uuid) ?? null, document)
        .register(this.#contextMenu)
    }
  }

  /** @returns {import('./service-context.js').DesktopBindings} the bound desktop, for the page's scripts that are not modules */
  get desktop() { return this.#services.desktop }

  /** @returns {import('./service-context.js').WorkspaceBindings} the bound workspace, for the page's scripts that are not modules */
  get workspace() { return this.#services.workspace }

  /** @returns {import('./service-context.js').LibraryBindings} the bound library, for the page's scripts that are not modules */
  get library() { return this.#services.library }

  /** @returns {import('./service-context.js').NotebooksBindings} the bound notebooks, for the page's scripts that are not modules */
  get notebooks() { return this.#services.notebooks }

  get commandService() { return this.#commandService }

  get draftPaste() { return this.#draftPaste }

  get macroCatalog() { return this.#macroCatalog }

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

  /** The Tab of uuid, made when there is none.
   *  @param {string} uuid @param {string} [kind] the container's kind, as the session states it
   *  @returns {SieveTab} */
  #tabFor(uuid, kind) {
    let tab = this.#tabs.get(uuid)
    if (!tab) {
      tab = new SieveTab(uuid, kind)
      this.#tabs.set(uuid, tab)
      tab.onHeldEdits(() => this.#markEdited(uuid))
    }
    return tab
  }

  /** Lets go of everything held for container uuid: its tab's lens and mount,
   *  the tab itself, and the Ask panel's draft written for it.
   *  @param {string} uuid */
  #forget(uuid) {
    const tab = this.#tabs.get(uuid)
    if (tab) {
      this.#unmount(tab)
      this.#tabs.delete(uuid)
      if (this.#shown === tab) {
        this.#shown = null
        this.#switchSelectionSource(null)
        this.#notifyActiveTabListeners()
        this.#toolbar.show(null)
      }
    }
    this.#askPanel?.dropDraft(uuid)
  }

  /** Whether the session the page holds has a tab of container uuid.
   *  @param {string} uuid @returns {boolean} */
  #holds(uuid) { return this.#session.tabs.some((tab) => tab.id === uuid) }

  /** @returns {SieveTab|null} the tab whose lens is mounted: the session's active one once it is shown */
  get activeTab() { return this.#shown }

  /** @returns {PageSession} the session Go gave the page last */
  get session() { return this.#session }

  /**
   * Asks Go `call`, a session verb, once every session call asked before has
   * settled, and takes the session it answers. A stopped workspace asks
   * nothing, and answers null.
   * @param {() => Promise<PageSession|null|undefined>|null} call
   * @returns {Promise<PageSession|null>}
   */
  #ask(call) {
    if (this.#stopped) return Promise.resolve(null)
    const asked = this.#calls.then(() => this.#stopped ? null : call())
    this.#calls = asked.then(() => undefined, () => undefined)
    return asked.then((session) => {
      if (session) this.#take(session)
      return session || null
    })
  }

  /** Asks Go for the session as it stands, and takes it. @returns {Promise<void>} never rejects */
  #refresh() {
    return this.#ask(() => this.#services.workspace.Session())
      .then(() => undefined, (err) => console.warn('[workspace] the session was not read', err))
  }

  /**
   * Takes `session` as the page's, replacing the one held, unless it is numbered
   * no later than the one held (`revision`), which it then leaves: the strip is painted
   * from it, everything held for a tab it no longer has is let go, and the lens
   * of its active tab is mounted when another is shown. When its active tab is
   * shown already, the leaf and the text an opener asked of that tab are handed
   * to its lens.
   * @param {PageSession} session
   */
  #take(session) {
    if (this.#stopped || session.revision <= this.#session.revision) return
    const before = this.#session
    this.#session = session
    this.#strip?.paint(session)
    this.#layout?.paintPanels(session.panels)
    this.#askPanel?.showPinned(session.panels.askPanel)
    const active = session.tabs.find((tab) => tab.id === session.active)
    if (!active) {
      if (this.#shown) this.initEditor(null, '')
    } else if (this.#shown?.uuid === active.id) {
      this.#presentPending(active.id)
    } else {
      this.#show(active)
    }
    const open = new Set(session.tabs.map((tab) => tab.id))
    for (const uuid of new Set([...before.tabs.map((tab) => tab.id), ...this.#tabs.keys()])) {
      if (!open.has(uuid)) this.#forget(uuid)
    }
  }

  /**
   * Mounts the lens of `tab` in a new #tiptap-mount, scrolled to its top, in
   * place of the one shown.
   * @param {PageTab} tab
   */
  #show(tab) {
    const el = document.createElement('div')
    el.id = 'tiptap-mount'
    el.className = 'editor-panel'
    el.setAttribute('data-file-drop-target', '')
    el.dataset.uuid = tab.id
    el.dataset.mode = tab.mode
    el.dataset.kind = tab.kind
    el.style.cssText = 'flex: 1; min-height: 0; height: 100%; display: flex; flex-direction: column;'
    const scroller = document.getElementById('htmx-editor')
    if (scroller) {
      document.getElementById('tiptap-mount')?.remove()
      scroller.prepend(el)
      scroller.scrollTop = 0
    }
    this.initEditor(el, tab.id, tab.mode, tab.kind)
  }

  /**
   * Hands the shown lens of container uuid the leaf `openAddress` asked
   * revealed in it, and the find bar the text `openSought` asked found in it.
   * @param {string} uuid
   */
  #presentPending(uuid) {
    const reveal = this.#pendingReveal
    if (reveal && reveal.uuid === uuid) {
      this.#pendingReveal = null
      this.#shown?.editor?.reveal(reveal.leaf, reveal.seek)
    }
    const sought = this.#pendingSought
    if (sought && sought.uuid === uuid) {
      this.#pendingSought = null
      this.#findDialog?.containerPresented(sought.text)
    }
  }

  /**
   * States to Go that the page shows the tab of uuid, when the session's
   * active tab is still that one by the time the call is made.
   * @param {string} uuid @returns {Promise<void>} never rejects
   */
  #activate(uuid) {
    return this.#ask(() => this.#session.active === uuid ? this.#services.workspace.Activate(uuid) : null)
      .then(() => undefined, (err) => console.warn('[workspace] the tab shown was not stated', uuid, err))
  }

  // Each tab verb asks Go, and the page paints the session Go answers. A verb
  // says its own failure in the status bar and never rejects, so a gesture
  // calls one and is done.

  /**
   * Opens (or focuses) the container for a uuid through the bound workspace, which
   * decides what the uuid is, and takes the session it answers. A refusal is
   * said in the status bar.
   * @param {string} uuid @returns {Promise<boolean>} whether Go opened it; never rejects
   */
  open(uuid) {
    return this.#ask(() => this.#services.workspace.OpenTab(uuid))
      .then((session) => !!session, (err) => { this.#sayFailure(err); return false })
  }

  /**
   * Opens the container for a uuid and, once it is presented, finds `text` in it
   * and brings the first match into view. One that holds no match, or does not
   * offer find, opens as `open` opens it.
   * @param {string} uuid @param {string} text @returns {Promise<boolean>} whether Go opened it; never rejects
   */
  openSought(uuid, text) {
    const pending = { uuid: uuid, text: text }
    this.#pendingSought = pending
    return this.open(uuid).then((opened) => this.#sought(pending, opened))
  }

  /**
   * Opens the container `uuid` at `at`, the address of the place `text` was
   * found in it, as openAddress opens it with `text` sought there, and, once it
   * is presented, finds `text` in it as openSought does. When `at` opens
   * nothing the container itself is opened, with `text` still found.
   * @param {string} uuid @param {string} at @param {string} text @returns {Promise<boolean>} whether Go opened anything; never rejects
   */
  async openSoughtAt(uuid, at, text) {
    const pending = { uuid: uuid, text: text }
    this.#pendingSought = pending
    return this.#sought(pending, (await this.openAddress(at, text)) || (await this.open(uuid)))
  }

  /**
   * Lets go of the text `pending` seeks when what was to show it did not open.
   * @param {{uuid: string, text: string}} pending @param {boolean} opened @returns {boolean} opened
   */
  #sought(pending, opened) {
    if (!opened && this.#pendingSought === pending) this.#pendingSought = null
    return opened
  }

  /**
   * Opens what an address names — the verb behind clicking a mention, a
   * reference or a link — through the bound desktop's `Open`, which decides what
   * that is: a container's tab, a file handed to the system, a web page in the
   * browser. `uri` is OPAQUE to every line of this file. When Go answers a tab,
   * that tab's lens reveals the leaf Go answered, handed `seek`, the text the
   * opener is looking for there, unread: at once when it is the tab shown, else
   * once the session Go tells shows it.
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
    this.#pendingReveal = opened.leaf ? { uuid: opened.tab, leaf: opened.leaf, seek: seek } : null
    if (this.#shown?.uuid === opened.tab && this.#session.active === opened.tab) this.#presentPending(opened.tab)
    return true
  }

  /** Makes a buffer and opens it in a tab. @returns {Promise<any>} */
  newNote() {
    return this.#services.workspace.NewContainer(ContainerKind.KindBuffer)
      .then((buffer) => this.open(buffer.uuid))
      .catch((err) => this.#sayFailure(err))
  }

  /** Makes a chat and opens it in a tab. @returns {Promise<any>} */
  newChat() {
    return this.#services.workspace.NewContainer(ContainerKind.ChatKind)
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

  /**
   * Makes the stored version `version` of document `uuid` its content again.
   * What Go restored resets the container's model as a load, and the lens
   * showing it, when one does, is painted again as a whole from it: a restore
   * is a load, never a change, so it wipes the lens's undo history. Rejects
   * when Go refuses.
   * @param {string} uuid @param {number} version @returns {Promise<void>}
   */
  async restore(uuid, version) {
    const restoring = () => this.#documentService.restore(uuid, version)
    const editor = this.getTab(uuid)?.editor
    await (editor ? editor.reload(restoring) : restoring())
  }

  /** @returns {Promise<any>|void} */
  closeActiveTab() {
    if (this.#shown) return this.close(this.#shown.uuid)
  }

  /** @returns {string[]} the id of every tab the session holds */
  #openTabIds() {
    return this.#session.tabs.map((tab) => tab.id)
  }

  /** Closes every open tab. The server empties the session and mints one fresh
   *  note. @returns {Promise<any>} */
  closeAll() { return this.#closeTabs(this.#openTabIds()) }

  /** @param {string} keepUuid @returns {Promise<any>} */
  closeOthers(keepUuid) {
    return this.#closeTabs(this.#openTabIds().filter((u) => u !== keepUuid))
  }

  /**
   * The ONE close path: the bound workspace closes the id SET, once every call made
   * about those containers has settled, and owns the active-tab re-point, the
   * Smart-Close filing and the empty-becomes-fresh-note. When the shown tab is
   * among them its editor's edits are saved first (flushSave), so the calls
   * handing them over are on its container's queue ahead of the close. The
   * session it answers is taken.
   * @param {string[]} uuids @returns {Promise<any>}
   */
  #closeTabs(uuids) {
    if (!uuids.length) return Promise.resolve()
    const shown = this.activeEditor
    const saved = shown && uuids.includes(shown.uuid) ? this.flushSave() : Promise.resolve()
    return saved.then(() => this.#ask(() => this.#documentService.closeTabs(uuids)))
      .catch((err) => this.#sayFailure(err))
  }

  /**
   * Moves the tab at `fromIdx` to insertion position `toPos` through the bound
   * workspace and resolves once the session it answers is taken. A refusal is
   * said in the status bar.
   * @param {number} fromIdx — source tab index
   * @param {number} toPos — target insertion position
   * @returns {Promise<void>} never rejects
   */
  reorder(fromIdx, toPos) {
    return this.#ask(() => this.#services.workspace.MoveTab(fromIdx, toPos))
      .then(() => undefined, (err) => this.#sayFailure(err))
  }

  /** Whether container uuid is edited, as SaveStates says of it and its tab's
   *  lens. @param {string} uuid @returns {boolean} */
  #edited(uuid) {
    return this.#saveStates.edited(uuid, !!this.getTab(uuid)?.holdsEdits) === true
  }

  /** Marks container uuid as edited or not wherever the page shows it is.
   *  @param {string} uuid */
  #markEdited(uuid) {
    this.#strip?.markEdited(uuid)
    this.#containerPanel?.markEdited(uuid)
  }

  /**
   * Activates the document for a uuid, owning the editor lifecycle end-to-end.
   * The SINGLE place a previous editor is destroyed:
   *
   * - tab SWITCH: the previous editor and its mount are destroyed BEFORE the new
   *   one is created, so one container never has two models.
   * - TEARDOWN (uuid ''): the shown editor is destroyed and its tab let go.
   * - Same-uuid re-activation: the editor and its mount are KEPT.
   *
   * The leaf an `openAddress` of this uuid asked revealed, and the text it
   * sought there, are handed to the tab's lens here, new or kept, before it is
   * presented again.
   *
   * @param {string} uuid — target container uuid, or '' to tear down
   * @param {object} [options] — passed to the lens constructor; the provider and
   *   loader are the host's own
   * @param {string} [kind] the container's kind, as the session states it
   * @returns {SieveTab|null} the activated Tab, or null after a teardown
   */
  activateDocument(uuid, options, kind) {
    const reveal = this.#pendingReveal
    this.#pendingReveal = null
    const prev = this.#shown
    if (prev && prev.uuid !== uuid) {
      if (prev.editor) {
    // The ONE place a tab's editor goes away: pull its scroll coordinate and flush
    // it BEFORE the SelectionModel holding it is destroyed.
        this.#persistScroll(prev)
        prev.recordViewState(prev.editor.viewState)
      }
      // The MOUNT goes with the editor: closing it discards the container's
      // follower model. The tab still holds the container in Go.
      this.#unmount(prev)
      if (!uuid) this.#forget(prev.uuid)
    }
    if (!uuid) {
      this.#sidebarView?.setActive('')
      return null
    }
    this.#sidebarView?.setActive(uuid)

    const tab = this.#tabFor(uuid, kind)
    this.#setShown(tab)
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

  /** Destroys `tab`'s editor, when it has one, and closes its mount.
   *  @param {SieveTab} tab */
  #unmount(tab) {
    if (tab.editor) {
      tab.editor.destroy()
      tab.detachEditor()
    }
    this.#detachMount(tab)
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
    return this.#shown ? this.#shown.editor : null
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
   * Mounts the lens of container uuid in `mountEl`, as the session's active
   * tab is mounted: the shown tab's lens, new or kept, is stated to Go
   * (#activate), and once that has settled the container is loaded and the
   * surface presented in `mode`, with the presenting and scroll the session's
   * tab of uuid holds (none and 0 when it holds no such tab). A lens kept restores its scroll; a
   * new one is handed the view the last lens over the container left. A later
   * mount, or a stop, supersedes the load. A falsy mountEl or uuid tears the
   * shown lens down.
   * @param {HTMLElement|null} mountEl
   * @param {string} uuid
   * @param {string} [mode] the session's mode of the tab
   * @param {string} [kind] the container's kind, as the session states it
   */
  initEditor(mountEl, uuid, mode, kind) {
    const sought = this.#pendingSought && this.#pendingSought.uuid === uuid ? this.#pendingSought.text : ''
    if (sought) this.#pendingSought = null
    // Flush the previous editor while it is still attached, so its edits are
    // queued on ITS container before any teardown. A tab Go has closed was
    // saved before Go was asked to close it, and has nothing to save into now.
    const prev = this.activeEditor
    if (prev && prev.surface && this.#holds(prev.uuid)) this.flushSave()

    if (!mountEl || !uuid) {
      this.#syncShell('')
      return
    }

    const kept = !!this.getTab(uuid)?.editor
    this.#syncShell(uuid, kind)
    this.#mountEl = mountEl
    const tab = this.#shown
    const mount = tab ? tab.mount : null
    if (!tab || !mount) return
    const current = () => this.#shown === tab && tab.mount === mount
    // The LOAD is a host act: it seeds the container's follower model and answers
    // with the facts only the host acts on. It is made once the tab has been
    // stated shown, so a change Go tells only of the tab shown is either in the
    // load or told after it.
    this.#activate(uuid).then(() => current() ? mount.load() : null)
      .then((data) => {
        if (!data || !current()) return
        const ed = tab.editor
        if (!ed) return
        const isMarkdown = mode === EditorMode.ModeMarkdown
        const view = this.#session.tabs.find((t) => t.id === uuid)
        // The MODE is the host's to choose and the seed is the lens's to fetch:
        // presentMode unmounts any previous surface, then subscribes — and the
        // subscription's first cue is what paints.
        return ed.presentMode(isMarkdown ? EditorMode.ModeMarkdown : EditorMode.ModeWysiwyg, mountEl).then(() => {
          if (!current()) return
          document.body.classList.toggle('markdown-mode', ed.mode === EditorMode.ModeMarkdown)
          return ed.setPresenting(!!view?.presenting).then(() => {
            if (!current()) return
            this.#mirrorPresenting()
            const scroll = view?.scroll || 0
            if (kept) {
              ed.restoreScroll(scroll)
            } else {
              const last = tab.viewState
              ed.activated({ scroll, fresh: last == null, last })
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
   * @param {string} [kind] the container's kind, as the session states it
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
   *  a document with no slide markers — changes nothing and sends nothing.
   *  @returns {Promise<boolean>} whether the active editor is now presenting */
  async togglePresentation() {
    const ed = this.activeEditor
    if (!ed || !ed.canEditBlocks) return false
    const before = ed.presenting
    const now = await ed.togglePresentation()
    if (now !== before) {
      this.#ask(() => this.#services.workspace.SetPresenting(ed.uuid, now))
        .catch((err) => console.warn('[workspace] set-presenting failed', ed.uuid, err))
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
   *  `markdown-mode` class, the failure alert, the
   *  body `presenting` class, a lens asking for a container it was handed to be
   *  opened (`open-container`, its `uuid`), a lens asking for its own menu,
   *  which the app's one context menu shows, and a lens saying the reader
   *  quoted, which the Ask panel puts into its draft: `quote` hands the panel
   *  what it carries, `blockId` and `text`, with the uuid of the container the
   *  active tab holds.
   *  @param {{type: string, mode?: string, error?: unknown, uuid?: string, blockId?: string, text?: string, x?: number, y?: number, items?: ReadonlyArray<any>}} event */
  onEditorModeEvent(event) {
    if (event.type === SurfaceIntent.OPEN_CONTAINER) {
      if (event.uuid) this.open(event.uuid)
    } else if (event.type === SurfaceIntent.QUOTE) {
      const tab = this.#shown
      if (tab) this.#askPanel?.insertQuote(tab.uuid, event.blockId || '', event.text || '')
    } else if (event.type === SurfaceIntent.CONTEXT_MENU) {
      this.#contextMenu?.open(event.x || 0, event.y || 0, [...(event.items || [])])
    } else if (event.type === 'presenting-changed') {
      this.#mirrorPresenting()
    } else if (event.type === 'mode-changed') {
      document.body.classList.toggle('markdown-mode', this.activeEditor?.mode === EditorMode.ModeMarkdown)
    } else if (event.type === 'mode-change-failed') {
      console.error('[editor] mode toggle failed; staying in ' + event.mode, event.error)
      window.alert('Mode switch failed — staying in ' + event.mode + ' mode.')
    }
  }

  /**
   * Ends the app as its window closes: the desktop is told first that this page
   * owns the shutdown, the AI jobs running now are waited for, the workspace
   * stops (its edits saved), and then the desktop is asked to quit.
   * @returns {Promise<void>}
   */
  async #close() {
    this.#services.desktop.ClosingAck().catch((err) => console.warn('[workspace] the desktop was not told the page owns the shutdown', err))
    await new RunningJobs(document, this.jobs).ended('Closing...', 'Waiting for AI background tasks to finish')
    await this.stop()
    this.#services.desktop.Quit().catch((err) => console.warn('[workspace] the desktop did not quit', err))
  }

  /**
   * Files container `uuid`, the active tab's when none is given, by `verb` once
   * its save has been written (flushSave): filing reads what is on disk, and
   * the verb's call is not ordered with the save's.
   * Nothing is filed when there is no container.
   * @param {import('../generated/bindings/sieve/sieve/command/models.js').Word} verb a filing verb @param {string} [uuid]
   * @returns {Promise<void>}
   */
  fileContainer(verb, uuid) {
    const id = uuid || this.#shown?.uuid
    if (!id) return Promise.resolve()
    return this.flushSave(id).then(() => { this.#commandService.dispatchFiling(verb, id) })
  }

  /**
   * Saves container `uuid`, the active editor's when none is given; a container
   * no tab holds has nothing unsaved, and resolves at once. When the
   * active editor shows it, the editor first hands over the edits it holds
   * (flushEdits); one bound Flush is queued behind the calls carrying them,
   * both before this returns, and this resolves once Go has written it. Never
   * rejects.
   * @param {string} [uuid]
   * @returns {Promise<void>}
   */
  flushSave(uuid = this.activeEditor?.uuid) {
    const tab = uuid ? this.getTab(uuid) : null
    if (!tab) return Promise.resolve()
    const ed = this.activeEditor
    if (ed && ed.uuid === uuid) ed.flushEdits()
    return this.#services.editor.Flush(uuid)
      .then(() => undefined, (err) => console.warn('[workspace] the save did not land', uuid, err))
  }

  /**
   * Stops everything this workspace calls Go for on its own, as a library
   * switch and the window closing require before they ask Go to end what it
   * serves: the shown editor's edits are saved (flushSave), then every tab's
   * editor and mount go, with their debounces and the ink they follow, and so
   * do the focus dwell, the scroll-position save, the page drawings the app
   * asks for and the session calls not yet made. It resolves once the save has
   * landed and the session call already made has settled; from then on the
   * workspace makes no call of its own and takes no session. It does not start
   * again: the page is loaded again to be used.
   * @returns {Promise<void>} never rejects
   */
  stop() {
    const saved = this.flushSave()
    this.#stopped = true
    this.#dwell?.stop()
    if (this.#scrollPersistTimer) { clearTimeout(this.#scrollPersistTimer); this.#scrollPersistTimer = null }
    for (const tab of this.#tabs.values()) this.#unmount(tab)
    this.#toolbar.show(null)
    this.#inkConnections.stop()
    this.#inkPageDrawer.stop()
    return Promise.all([saved, this.#calls]).then(() => undefined)
  }

  /** Registers the app-level editor DOM listeners. Called once at module load. */
  bootEditorLifecycle() {
    // The session as the app tells it whenever it is written.
    this.#services.events.on(AppEvent.SessionUpdated, (updated) => {
      if (updated?.session) this.#take(updated.session)
    })

    // RECONCILIATION, not an operation: the app tells that a container is
    // already gone, and everything this workspace still holds for it goes too.
    // Which tab is shown next is the session's, which Go writes and tells.
    // Tearing down a MOUNTED editor here does NOT flush the scroll coordinate:
    // there is no document left to restore it into.
    this.#services.events.on(AppEvent.ContainerDeleted, (deleted) => {
      const uuid = deleted?.uuid
      if (!uuid) return
      this.#forget(uuid)
      this.#inkConnections.deleted(uuid)
    })

    // What a container now is reaches its mounted model; a content write loads
    // it again when its traits say so.
    this.#services.events.on(AppEvent.ContainerUpdated, (update) => {
      if (!update?.uuid) return
      this.#feed.get(update.uuid)?.applyContainerUpdate(update)
      this.#reloadOnContentChange(update)
    })

    // What a job changed of a block, and what inspection found, reach the model
    // of the container they name, when one is mounted; else they are dropped.
    this.#services.events.on(AppEvent.EditorBlockChanged, (changed) => { this.#feed.get(changed?.uuid)?.applyBlockChanged(changed) })
    this.#services.events.on(AppEvent.EditorMarks, (marks) => { this.#feed.get(marks?.uuid)?.applyMarks(marks) })

    // A tab is marked edited from the same two words the status bar reads: what
    // the wire last said of its container, and that its lens still holds an edit
    // (#tabFor hears each tab say so).
    this.#saveStates.onChanged((uuid) => {
      this.getTab(uuid)?.saveStateHeard()
      this.#markEdited(uuid)
    })

    // A file dropped on the page is told by the desktop app, not by the DOM:
    // the active editor places it where it landed.
    this.#services.events.on(AppEvent.AppFilesDropped, (at) => { this.activeBlockEditor()?.placeFileDrop(at.x, at.y) })
    this.#nativeFileDrops = true

    this.#services.events.on(AppEvent.AppClosing, () => { this.#close() })

    // Capture phase is load-bearing: it must win before link handlers.
    document.addEventListener('click', (e) => {
      if (ModKey.held(e)) {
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

  /**
   * Copies the active container's export in `format` to the clipboard. A HOST
   * verb, not a lens one: the rendering and filtering the export applies are Go's,
   * not any lens's projection. The flush first is what includes what the user just
   * typed.
   *
   * The menu that asks for it is native, so the copy goes through the desktop
   * app's clipboard (the bound desktop's CopyText). A tab whose kind is mounted as no
   * document has nothing to export, and nothing is asked or shown.
   * @param {ExportFormat} format the export format Go renders
   * @returns {Promise<void>}
   */
  copyDocumentAs(format) {
    const tab = this.#shown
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
    return this.#shown && this.#shown.editor
      ? this.#shown.editor.getSelectionContext()
      : null
  }

  /** Restore focus/selection on the active tab — a VERB on the Workspace, never on
   *  the frozen context. Safe no-op when nothing is open.
   *  @param {import('../lens/document-editor/selection-model.js').SelectionContext|null} ctx */
  setPosition(ctx) {
    if (ctx && this.#shown && this.#shown.editor) {
      this.#shown.editor.applyPosition(ctx)
    }
  }

  /** Makes `tab` the shown one; a chat's tab shown again is told it is
   *  activated again. @param {SieveTab} tab */
  #setShown(tab) {
    if (this.#shown === tab) {
      const pins = SieveWorkspace.#LENSES.lookup(tab.kind).pinsAskPanel
      this.#askPanel?.pinFor(pins ? tab.uuid : null)
      if (pins && tab.editor) tab.editor.activated({ fresh: false })
      return
    }
    this.#shown = tab
    this.#dwell?.arm(tab.uuid)
    this.#switchSelectionSource(tab)
    this.#notifyActiveTabListeners()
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
    const tab = this.#shown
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
   *  through the bound workspace. Fire-and-forget: scroll is caret-class state.
   *  @param {SieveTab} tab */
  #persistScroll(tab) {
    if (this.#scrollPersistTimer) { clearTimeout(this.#scrollPersistTimer); this.#scrollPersistTimer = null }
    const ctx = tab.editor ? tab.editor.getSelectionContext() : null
    if (!ctx || ctx.scroll == null) return
    if (!tab.uuid || !this.#holds(tab.uuid)) return
    const offset = Math.round(ctx.scroll)
    this.#ask(() => this.#services.workspace.SetScroll(tab.uuid, offset))
      .catch((err) => console.warn('[workspace] scroll', tab.uuid, err))
  }

  /** @type {AskPanel|null} the permanent Ask-panel child (constructed once) */
  #askPanel = null

  /** @type {SessionLayout|null} the panel flags and tier the stylesheets key on */
  #layout = null

  /** @type {LibraryChip|null} the status bar's name of the library open now */
  #libraryChip = null

  /** @type {HelpDialog} the Quick Reference and the licences */
  #help
  /** @type {SettingsDialog} the settings dialog */
  #settingsDialog

  /** @type {QuickSwitcher} the quick switcher dialog */
  #quickSwitcher
  /** @type {ItemDialogs} what is asked before an item is renamed, deleted, made or restored */
  #itemDialogs

  /** @type {FindDialog|null} the find-and-replace bar child */
  #findDialog = null

  /** @type {CommandBadges|null} the command badges child */
  #commandBadges = null

  /** @type {ContainerPanel|null} the panel beside the editor, showing the active tab's container */
  #containerPanel = null
  /** @type {StatusBar|null} the status-bar child (stats/save/blockid slots) */
  #statusBar = null

  /** @type {SaveStates} whether each container is edited, as the app last said */
  #saveStates

  /** @type {SidebarView|null} the sidebar: the library's tree and the Library search */
  #sidebarView = null

  /** @type {AssetPlacement|null} the Assets tab's Insert and drag */
  #assetPlacement = null

  /** @type {ContainerActions|null} what a clicked element declares done */
  #containerActions = null

  /** @type {ContextMenu|null} the one context menu, answering the editor's and the workspace's contexts */
  #contextMenu = null

  /** @type {WorkspaceMenus|null} what a right-click on a tab or a sidebar row offers */
  #menus = null

  #contextMenuAttached = false

  /** @type {JobsStatus|null} the AI jobs running, drawn in the status bar */
  #jobs = null

  /** @type {FocusDwell|null} counts the user's dwell on the active tab's container */
  #dwell = null

  /** Constructs the Workspace-owned chrome children, once at module load. Each
   *  null-guards its structural DOM, so a headless import leaves writes no-ops. */
  bootChrome() {
    if (!this.#commandBadges) this.#commandBadges = new CommandBadges(null, (docUuid, element, holderId) => this.#addToDocument(docUuid, element, holderId), this.#lensHost)
    if (!this.#askPanel) this.#askPanel = new AskPanel(this, this.#commandService, this.#commandBadges, this.#mentionService)
    if (!this.#findDialog) this.#findDialog = new FindDialog(this)
    if (!this.#statusBar) this.#statusBar = new StatusBar(this, this.#saveStates)
    const panel = document.getElementById('meta-panel')
    if (!this.#containerPanel && panel) {
      this.#containerPanel = new ContainerPanel(panel, this, this.#services.editor, {
        edited: (uuid) => this.#edited(uuid), thinking: (uuid) => !!this.#jobs?.spins(uuid),
      }, document).attach()
    }
    const sidebar = document.getElementById('htmx-sidebar')
    if (!this.#sidebarView && sidebar) this.#sidebarView = new SidebarView(sidebar, this, this.#services, document).attach()
    if (!this.#assetPlacement) this.#assetPlacement = new AssetPlacement(this, this.#lensHost).attach()
    if (!this.#containerActions) this.#containerActions = new ContainerActions(document, this.#services.workspace, this.#itemDialogs).attach()
    const layout = document.getElementById('session-layout')
    if (!this.#layout && layout) this.#layout = new SessionLayout(layout, this.#services.workspace, document).attach()
    const lib = /** @type {HTMLElement|null} */ (document.querySelector('.status-bar__lib'))
    if (!this.#libraryChip && lib) this.#libraryChip = new LibraryChip(lib, this.#services.library, document).attach()
    const strip = document.getElementById('htmx-tabbar')
    if (!this.#strip && strip) {
      this.#strip = new TabStrip(strip, this, (uuid) => this.#edited(uuid)).attach()
      this.#strip.paint(this.#session)
    }
    if (this.#contextMenu && !this.#contextMenuAttached) {
      this.#contextMenuAttached = true
      this.#contextMenu.attach()
      this.#menus?.attach()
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
   * Forgets every save state said before (SaveStates.forgetAll: the app says
   * each again once the page listens), tells every view what it may have
   * missed before it listened (InvalidationService.resync), then reads the
   * session and takes it, which
   * mounts its active tab and states it shown: until the page states the tab
   * it shows, the app tells it nothing of a container's blocks or marks. The
   * sidebar is then scrolled to that tab's row, this once.
   * Called once, after the boots that install the views' DOM listeners.
   * @returns {Promise<void>} never rejects
   */
  bootEvents() {
    this.#saveStates.forgetAll()
    return this.#invalidationService.resync().then(() => this.#refresh()).then(() => this.#sidebarView?.revealActive())
  }

  /**
   * Reads the page's settings once (the bound workspace's PageSettings) and hands
   * each to its owner: the commands to the CommandService, and whether spelling
   * is checked to the DocumentService's SpellControl. With no library open there
   * are none, and each owner keeps its own default.
   * @returns {Promise<void>} never rejects
   */
  bootSettings() {
    return Promise.resolve()
      .then(() => this.#services.workspace.PageSettings())
      .then((settings) => {
        this.#commandService.setCommands(settings.commands)
        this.#documentService.spelling.enabled = settings.spellcheckEnabled
      })
      .catch((err) => console.warn('[workspace] the page settings were not read', err))
  }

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

  /** @returns {HelpDialog} the help dialog: the Quick Reference and the licences */
  get help() { return this.#help }

  /** @returns {QuickSwitcher} the quick switcher dialog */
  get quickSwitcher() { return this.#quickSwitcher }
  /** @returns {SettingsDialog} the settings dialog, drawn and saved through the bound settings */
  get settings() { return this.#settingsDialog }
}
