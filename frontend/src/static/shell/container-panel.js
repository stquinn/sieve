// @ts-check
// container-panel.js — ContainerPanel: the panel beside the editor, showing the
// active tab's container: its Meta, its History and its Assets.

import { ContainerChange, ContainerKind, FilingStatus, UserIntent } from '../generated/bindings/sieve/sieve/domain/models.js'
import { InvalidationService } from './invalidation-service.js'
import { MountBinding } from './mount-binding.js'
import { Topic } from './service-context.js'

/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').ContainerPanel} PanelData */
/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').PanelAsset} PanelAsset */
/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').Description} Description */

/** The panel's tabs. @typedef {'meta' | 'history' | 'assets'} PanelTab */

/**
 * What the panel asks of the workspace: the active tab, whose lens says where
 * in its container it is, and to hear it change.
 * @typedef {Pick<import('./workspace.js').SieveWorkspace, 'activeTab' | 'onActiveTabChanged'>} PanelWorkspace
 */

/**
 * What the page alone knows of a container, by its uuid.
 * @typedef {object} PanelMarks
 * @property {(uuid: string) => boolean} edited whether it is edited
 * @property {(uuid: string) => boolean} thinking whether an AI job works on it
 */

/**
 * The panel of `host` (`#meta-panel` in the app). It reads the active
 * tab's container (the bound editor's ContainerPanel) and paints it whole each
 * time another tab is active, the container is written, an asset or a block
 * comes or goes, and never from a reading overtaken by a later one. Of a write
 * of content alone only a document is read again, each being a version of it: a
 * notebook written on is written at every stroke. A container with no panel, as
 * the Live view, shows no meta.
 *
 * It keeps which of its tabs is open from one container to the next, going back
 * to Meta where the container does not offer it: History is offered with a
 * version to list, Assets for every container. A container painted again keeps
 * its scroll position.
 *
 * Of a notebook's page tags it shows those of the page the active tab's lens is
 * at (its selection's `address`), and every page's when the lens is at none.
 *
 * It declares what is done by its markup: `[data-action]` for ContainerActions
 * and the `[data-asset-*]` rows for AssetPlacement. A container that takes no
 * writes has no Insert, drag or Delete.
 */
export class ContainerPanel {
  static #ROW = 'flex px-[0.9rem] py-[0.18rem] gap-[0.4rem]'
  static #LABEL = 'text-tn-text-dim shrink-0 w-[7.5rem] text-[15px] pt-[0.05rem] font-medium'
  static #RULE = '<div class="h-px bg-tn-border my-[0.3rem]"></div>'
  static #BUTTON = 'bg-tn-bg-alt border border-solid border-tn-border-2 rounded-[4px]'
  static #LIVE_BUTTON = 'text-tn-text cursor-pointer hover:bg-tn-blue hover:border-tn-blue hover:text-white transition-colors'
  static #NONE = '—'

  /** @type {HTMLElement} */ #host
  /** @type {PanelWorkspace} */ #ws
  /** @type {Pick<import('./service-context.js').EditorBindings, 'ContainerPanel'>} */ #editor
  /** @type {PanelMarks} */ #marks
  /** @type {EventTarget} */ #events
  /** @type {PanelTab} the tab open */ #open = 'meta'
  /** @type {string} the uuid of the container shown; "" for none */ #uuid = ''
  /** @type {PanelData|null} what was last read of it */ #data = null
  /** @type {string|null} the uuid it was read of */ #readOf = null
  /** @type {number} the readings begun */ #readings = 0
  /** @type {string|null} the markup painted last */ #painted = null
  /** @type {string} the container and tab painted last */ #paintedOf = ''
  /** @type {(() => void)|null} unsubscribe from the active tab's selection */ #unsub = null

  /**
   * @param {HTMLElement} host the element the panel is painted into
   * @param {PanelWorkspace} ws
   * @param {Pick<import('./service-context.js').EditorBindings, 'ContainerPanel'>} editor the bound editor
   * @param {PanelMarks} marks
   * @param {EventTarget} events where what the app tells is published (InvalidationService)
   */
  constructor(host, ws, editor, marks, events) {
    this.#host = host
    this.#ws = ws
    this.#editor = editor
    this.#marks = marks
    this.#events = events
  }

  /** Shows the active tab's container from now on. @returns {this} */
  attach() {
    this.#host.addEventListener('click', (e) => {
      const tab = /** @type {HTMLElement|null} */ (e.target instanceof Element ? e.target.closest('[data-panel-tab]') : null)
      if (!tab) return
      this.#open = /** @type {PanelTab} */ (tab.dataset.panelTab)
      this.#paint()
    })
    this.#events.addEventListener('sieve:container-updated', (e) => {
      const { uuid, change } = /** @type {CustomEvent} */ (e).detail ?? {}
      if (uuid && uuid === this.#uuid && (change !== ContainerChange.ChangeContent || this.#data?.document)) this.read()
    })
    this.#events.addEventListener(InvalidationService.invalidationName(Topic.TopicAssets), () => { this.read() })
    this.#events.addEventListener(InvalidationService.CONTAINERS_RESYNC, () => { this.read() })
    this.#events.addEventListener(MountBinding.MEMBERSHIP_CHANGED, () => { this.read() })
    this.#ws.onActiveTabChanged((tab) => this.#show(tab))
    this.#show(this.#ws.activeTab)
    return this
  }

  /** Reads the container shown again and paints it. @returns {Promise<void>} never rejects */
  read() {
    const reading = ++this.#readings, uuid = this.#uuid
    const take = (/** @type {PanelData|null} */ data) => {
      if (reading !== this.#readings) return
      this.#data = data
      this.#readOf = uuid
      this.#paint()
    }
    if (!uuid) { take(null); return Promise.resolve() }
    return Promise.resolve()
      .then(() => this.#editor.ContainerPanel(uuid))
      .then(take, (err) => { console.warn('[container-panel] the container was not read', uuid, err); take(null) })
  }

  /** Shows container uuid as edited or not, as the workspace says, when it is
   *  the one shown. @param {string} uuid */
  markEdited(uuid) {
    const dot = this.#host.querySelector('[data-panel-edited]')
    if (!dot || uuid !== this.#uuid || uuid !== this.#readOf) return
    const edited = this.#marks.edited(uuid)
    dot.classList.toggle('bg-tn-red', edited)
    dot.classList.toggle('bg-tn-green', !edited)
  }

  /** @param {import('./tab.js').SieveTab|null} tab */
  #show(tab) {
    this.#unsub?.()
    this.#unsub = tab ? tab.onSelectionUpdate(() => { if (this.#data?.notebook) this.#paint() }) : null
    this.#uuid = tab ? tab.uuid : ''
    this.read()
  }

  /** Paints what was last read, once the container shown has been; what is
   *  painted already is left as it is. */
  #paint() {
    if (this.#readOf !== this.#uuid) return
    const html = this.#uuid ? this.#frame() : '<div class="meta-panel__empty">No note selected</div>'
    if (html !== this.#painted) {
      const of = this.#uuid + ' ' + this.#open
      const top = of === this.#paintedOf ? this.#host.querySelector('[data-panel-scroll]')?.scrollTop ?? 0 : 0
      this.#host.innerHTML = html
      this.#painted = html
      this.#paintedOf = of
      const scroll = this.#host.querySelector('[data-panel-scroll]')
      if (scroll && top) scroll.scrollTop = top
    }
    this.markEdited(this.#uuid)
    this.#host.querySelector('#meta-thinking-spinner')?.classList.toggle('hidden', !this.#marks.thinking(this.#uuid))
  }

  /** @returns {string} */
  #frame() {
    const data = this.#data
    /** @type {Array<[PanelTab, string]>} */
    const tabs = [['meta', 'Meta']]
    if (data?.versions.length) tabs.push(['history', 'History'])
    if (data) tabs.push(['assets', 'Assets'])
    if (!tabs.some(([id]) => id === this.#open)) this.#open = 'meta'
    return '<div class="flex flex-col h-full overflow-hidden">' +
      '<div class="flex items-center justify-between text-[13px] font-semibold uppercase tracking-[0.05em] text-tn-text px-[0.9rem] h-[44px] border-0 border-b border-solid border-tn-border shrink-0 bg-tn-bg-dark">' +
      '<div class="flex gap-[1.2rem] h-full">' + tabs.map(([id, label]) => this.#tab(id, label)).join('') + '</div>' +
      '<span id="meta-thinking-spinner" class="flex items-center gap-[5px] text-[10.5px] font-medium text-tn-cyan opacity-90 mr-2 hidden">' +
      '<span class="w-[7px] h-[7px] shrink-0 rounded-full border-[1.5px] border-solid border-tn-cyan border-t-transparent animate-spin"></span>Thinking</span>' +
      '</div>' +
      '<div class="flex items-center gap-[0.5rem] px-[0.9rem] py-2 border-0 border-b border-solid border-tn-border shrink-0 bg-tn-bg-dark">' +
      '<span data-panel-edited class="w-2 h-2 rounded-full shrink-0 bg-tn-green"></span>' +
      '<span data-panel-name class="font-mono text-[11px] text-tn-text-dim overflow-hidden text-ellipsis whitespace-nowrap min-w-0">' +
      ContainerPanel.#escape(data ? ContainerPanel.#name(data) : '') + '</span></div>' +
      '<div data-panel-scroll class="flex-1 min-h-0 overflow-y-auto bg-tn-bg-dark">' + this.#body() + '</div></div>'
  }

  /** @param {PanelTab} id @param {string} label @returns {string} */
  #tab(id, label) {
    const open = id === this.#open
    return '<button type="button" data-panel-tab="' + id + '" aria-pressed="' + open + '" ' +
      'class="flex items-center bg-transparent border-0 cursor-pointer text-[13px] font-semibold uppercase tracking-[0.05em] transition-colors h-full border-b-2 border-solid -mb-px px-0 ' +
      (open ? 'text-tn-text border-tn-blue' : 'text-tn-muted border-transparent hover:text-tn-text-dim') + '">' + label + '</button>'
  }

  /** @returns {string} */
  #body() {
    const data = this.#data
    if (data && this.#open === 'history') return ContainerPanel.#history(data)
    if (data && this.#open === 'assets') return ContainerPanel.#assets(data)
    if (data?.document) return ContainerPanel.#document(data, data.document)
    if (data?.chat) return ContainerPanel.#chat(data, data.chat)
    if (data?.notebook) return this.#notebook(data, data.notebook)
    return '<div class="text-xs text-tn-subtle px-[0.9rem] py-[0.6rem] italic">No meta</div>'
  }

  /** @param {PanelData} data @param {NonNullable<PanelData['document']>} d @returns {string} */
  static #document(data, d) {
    const P = ContainerPanel
    const keep = d.aiKeep === null ? '' : d.aiKeep ? 'keep' : 'discard'
    return '<div class="py-[0.3rem]">' +
      P.#row('Status', d.status, d.status === FilingStatus.StatusFiled ? 'text-tn-green' : 'text-tn-yellow') +
      P.#row('Version', String(d.version)) +
      P.#row('Focus count', String(d.focusCount)) +
      P.#row('Now', P.#when(new Date()), 'text-tn-blue') +
      P.#RULE +
      P.#row('User intent', d.intent || 'null',
        d.intent === UserIntent.IntentKeep ? 'text-tn-blue' : d.intent === UserIntent.IntentTrash ? 'text-tn-red' : 'text-tn-muted') +
      P.#row('AI keep', keep, keep === 'keep' ? 'text-tn-green' : keep ? 'text-tn-red font-bold' : 'text-tn-text') +
      P.#row('AI eval', d.aiEval, d.aiEval === 'complete' ? 'text-tn-green' : d.aiEval === 'timeout' ? 'text-tn-red' : 'text-tn-muted') +
      P.#row('AI evaluated', P.#when(d.aiEvaluated)) +
      P.#row('AI folder', d.aiFolder) +
      P.#RULE +
      P.#row('Display name', d.displayName) +
      P.#row('Filename', d.filename) +
      P.#row('Name you gave', d.givenName) +
      P.#row('CLI', d.cli) +
      P.#RULE +
      P.#prose('Summary', d.summary) +
      P.#chips('Tags', d.tags) +
      P.#prose('AI why', d.aiJustification) +
      P.#chips('Density', d.densitySignals) +
      P.#RULE +
      P.#row('Created', P.#when(d.created)) +
      P.#row('Modified', P.#when(d.modified)) +
      P.#RULE +
      P.#id(data.uuid) + '</div>'
  }

  /** @param {PanelData} data @param {NonNullable<PanelData['chat']>} chat @returns {string} */
  static #chat(data, chat) {
    const P = ContainerPanel, name = P.#name(data)
    return '<div class="py-[0.3rem]">' +
      P.#row('Display name', name) +
      P.#row('Name you gave', chat.givenName) +
      P.#described(chat.description) +
      P.#description(chat.description, 'Tags') +
      P.#RULE +
      P.#row('Modified', P.#when(chat.modified)) +
      P.#RULE +
      P.#id(data.uuid) +
      P.#verbs(P.#nameNow(data.uuid, 'Name now', 'Could not name this chat') +
        P.#button('Rename…', 'data-action="rename" data-uuid="' + P.#escape(data.uuid) + '" data-name="' + P.#escape(name) +
          '" data-kind="' + ContainerKind.ChatKind + '"', 'text-[13px] px-[0.6rem] py-[0.25rem]')) + '</div>'
  }

  /** @param {PanelData} data @param {NonNullable<PanelData['notebook']>} nb @returns {string} */
  #notebook(data, nb) {
    const P = ContainerPanel, name = P.#name(data)
    return '<div class="py-[0.3rem]">' +
      P.#row('Name', name) +
      (nb.tabletTitle && nb.tabletTitle !== name ? P.#row('Tablet title', nb.tabletTitle) : '') +
      (nb.description ? P.#described(nb.description) + P.#description(nb.description, 'Keywords') : '') +
      P.#RULE +
      P.#row('Device', nb.device) +
      P.#row('Pages', String(nb.pages)) +
      P.#row('Created', P.#when(nb.created)) +
      P.#row('Last written', P.#when(nb.written)) +
      P.#row('Synced to', 'seq ' + nb.syncedSeq) +
      (nb.description ? P.#row('Described as of', nb.describedSeq > 0 ? 'seq ' + nb.describedSeq : 'not yet named') : '') +
      P.#RULE +
      '<div data-panel-page-tags>' + this.#pageTags(nb.tagged) + '</div>' +
      P.#RULE +
      P.#id(data.uuid) +
      (nb.description ? P.#verbs(P.#nameNow(data.uuid, 'Refresh name and summary', 'Could not name this notebook')) : '') + '</div>'
  }

  /** The tags of the page the active tab's lens is at, or of every page when it
   *  is at none. @param {NonNullable<PanelData['notebook']>['tagged']} tagged @returns {string} */
  #pageTags(tagged) {
    const at = this.#ws.activeTab?.getSelectionContext()?.address
    const shown = typeof at === 'string' && at ? tagged.filter((page) => page.address === at) : tagged
    return shown.map((page) => ContainerPanel.#chips('Page tags', page.tags)).join('') || ContainerPanel.#row('Page tags', '')
  }

  /** @param {PanelData} data @returns {string} */
  static #history(data) {
    const P = ContainerPanel
    return '<div class="py-[0.3rem]">' + data.versions.map((v, i) => {
      const id = P.#escape(v.id)
      return '<div data-panel-version="' + id + '" class="flex justify-between items-center px-[0.9rem] py-[0.6rem] border-0 border-b border-solid border-tn-border">' +
        '<div class="flex flex-col gap-[0.2rem]"><span class="text-tn-text font-semibold text-[14px]">' + id + '</span>' +
        '<span class="text-tn-text-dim text-[12px]">' + P.#stamp(v.created) + ' - ' + P.#size(v.size) + '</span></div>' +
        '<div class="flex flex-col gap-[0.2rem]">' +
        (i === 0
          ? '<span class="text-[13px] text-tn-text-dim italic px-[0.6rem] py-[0.25rem]">Current</span>'
          : P.#button('Restore', 'data-action="restore" data-uuid="' + P.#escape(data.uuid) + '" data-version="' + id + '"', 'text-[13px] px-[0.6rem] py-[0.25rem]')) +
        '</div></div>'
    }).join('') + '</div>'
  }

  /** @param {PanelData} data @returns {string} */
  static #assets(data) {
    if (!data.assets.length) {
      return '<div class="py-[0.3rem]"><div class="text-xs text-tn-subtle px-[0.9rem] py-[0.6rem] italic">No owned assets found.</div></div>'
    }
    return '<div class="py-[0.3rem]"><div class="flex flex-col gap-1 p-[0.9rem]" data-asset-document="' + ContainerPanel.#escape(data.uuid) + '">' +
      data.assets.map((asset) => ContainerPanel.#asset(asset, data)).join('') + '</div></div>'
  }

  /** @param {PanelAsset} asset @param {PanelData} data @returns {string} */
  static #asset(asset, { uuid, readOnly }) {
    const P = ContainerPanel, esc = P.#escape, name = esc(asset.name), size = 'text-[12px] px-[0.5rem] py-[0.15rem]'
    let remove = ''
    if (!readOnly && asset.inUse) {
      remove = '<button type="button" data-asset-delete disabled title="Used in this document — delete the block that holds it first" class="' +
        P.#BUTTON + ' ' + size + ' text-tn-muted cursor-not-allowed opacity-50">Delete</button>'
    } else if (!readOnly) {
      remove = '<button type="button" data-asset-delete data-action="delete-asset" data-uuid="' + esc(uuid) + '" data-key="' + esc(asset.fileName) + '" class="' +
        P.#BUTTON + ' ' + size + ' text-tn-text cursor-pointer hover:bg-tn-red hover:border-tn-red hover:text-white transition-colors">Delete</button>'
    }
    return '<div class="flex items-center gap-[0.6rem] rounded-[6px] overflow-hidden border border-solid border-tn-border bg-tn-bg' + (readOnly ? '' : ' cursor-grab') + '"' +
      ' data-asset-row data-asset-address="' + esc(asset.address) + '" data-asset-holder="' + esc(asset.holderId) + '" data-asset-name="' + name + '"' +
      (readOnly ? '' : ' draggable="true"') + '>' +
      '<div class="w-[84px] h-[56px] shrink-0 bg-tn-bg-alt flex items-center justify-center overflow-hidden">' +
      (asset.image
        ? '<img src="' + esc(asset.url) + '" alt="' + name + '" class="w-full h-full object-cover" loading="lazy" draggable="false">'
        : '<svg viewBox="0 0 24 24" width="24" height="24" stroke="currentColor" stroke-width="1.5" fill="none" class="text-tn-muted"><path d="M13 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9z"/><polyline points="13 2 13 9 20 9"/></svg>') +
      '</div><div class="flex flex-col min-w-0 flex-1 gap-[2px] py-[0.4rem]"><div class="flex items-center gap-[0.4rem] min-w-0">' +
      '<div class="text-[12px] font-medium text-tn-text truncate" title="' + name + (asset.detail ? ' — ' + esc(asset.detail) : '') + '">' + name + '</div>' +
      (asset.inUse ? '' : '<span class="shrink-0 bg-tn-bg-alt border border-solid border-tn-border-2 rounded-[3px] text-tn-yellow text-[10px] px-[0.35rem] py-[0.05rem] whitespace-nowrap">Unused</span>') +
      '</div>' +
      // The name on disk is there to be copied, so it is never cut and can be selected.
      '<div class="text-[11px] text-tn-text-dim font-mono break-all select-text cursor-text">' + esc(asset.fileName) + '</div>' +
      '<div class="text-[11px] text-tn-text-dim truncate">' + esc(asset.mimeType) + '</div></div>' +
      '<div class="flex flex-col gap-[0.2rem] shrink-0 pr-[0.5rem]">' +
      (readOnly ? '' : P.#button('Insert', 'data-asset-insert', size)) + P.#button('Export', 'data-asset-export', size) + remove + '</div></div>'
  }

  /** What the container is called, or what one with no name is.
   *  @param {PanelData} data @returns {string} */
  static #name(data) {
    return data.name || (data.kind === ContainerKind.NotebookKind ? 'Untitled notebook' : 'Untitled')
  }

  /** Who described a container, and when. @param {Description} d @returns {string} */
  static #described(d) {
    return ContainerPanel.#row('CLI', d.cli) + ContainerPanel.#row('AI described', ContainerPanel.#when(d.aiEvaluated))
  }

  /** @param {Description} d @param {string} keywords what its keywords are labelled @returns {string} */
  static #description(d, keywords) {
    return ContainerPanel.#prose('Summary', d.summary) + ContainerPanel.#chips(keywords, d.keywords) + ContainerPanel.#chips('Categories', d.categories)
  }

  /** A row of label and value, a dash for none.
   *  @param {string} label @param {string} value @param {string} [look] the value's colour @returns {string} */
  static #row(label, value, look = 'text-tn-text') {
    return ContainerPanel.#labelled(label, 'leading-[1.5]',
      '<span class="' + look + ' text-base break-words flex-1">' + ContainerPanel.#escape(value || ContainerPanel.#NONE) + '</span>')
  }

  /** @param {string} label @param {string} text @returns {string} */
  static #prose(label, text) {
    return ContainerPanel.#labelled(label, 'leading-[1.5]',
      '<span class="text-tn-text-dim italic text-[15px] leading-[1.5] flex-1 break-words">' + ContainerPanel.#escape(text || ContainerPanel.#NONE) + '</span>')
  }

  /** @param {string} label @param {string[]} words @returns {string} */
  static #chips(label, words) {
    if (!words.length) return ContainerPanel.#row(label, '')
    return ContainerPanel.#labelled(label, 'items-start', '<div class="flex flex-wrap gap-1 flex-1">' + words.map((word) =>
      '<span class="bg-tn-bg-alt border border-solid border-tn-border-2 rounded-[3px] text-tn-blue text-[10px] px-[0.35rem] py-[0.05rem] whitespace-nowrap">' +
      ContainerPanel.#escape(word) + '</span>').join('') + '</div>')
  }

  /** @param {string} uuid @returns {string} */
  static #id(uuid) {
    return ContainerPanel.#labelled('UUID', 'leading-[1.5]',
      '<span class="font-mono text-[11px] text-tn-muted break-all select-all flex-1">' + ContainerPanel.#escape(uuid) + '</span>')
  }

  /** @param {string} label @param {string} look @param {string} value markup @returns {string} */
  static #labelled(label, look, value) {
    return '<div data-panel-row="' + label + '" class="' + ContainerPanel.#ROW + ' ' + look + '"><span class="' + ContainerPanel.#LABEL + '">' + label + '</span>' + value + '</div>'
  }

  /** @param {string} buttons markup @returns {string} */
  static #verbs(buttons) { return '<div class="flex items-center gap-[0.6rem] px-[0.9rem] py-[0.6rem]">' + buttons + '</div>' }

  /** @param {string} uuid @param {string} label @param {string} failure what is said of a refusal with no words @returns {string} */
  static #nameNow(uuid, label, failure) {
    return ContainerPanel.#button(label, 'data-action="name-now" data-uuid="' + ContainerPanel.#escape(uuid) + '" data-failure="' + failure + '"', 'text-[13px] px-[0.6rem] py-[0.25rem]') +
      '<span class="text-[12px] text-tn-text-dim" data-action-status role="status"></span>'
  }

  /** @param {string} label @param {string} attrs markup @param {string} size @returns {string} */
  static #button(label, attrs, size) {
    return '<button type="button" ' + attrs + ' class="' + ContainerPanel.#BUTTON + ' ' + size + ' ' + ContainerPanel.#LIVE_BUTTON + '">' + label + '</button>'
  }

  /**
   * A moment as "Dec 3, 2026, 9:42 AM", in this computer's zone, which is also
   * what one written without a zone is in; "" for none, and one that is no time
   * as it is written.
   * @param {string|Date|undefined} at @returns {string}
   */
  static #when(at) {
    if (!at) return ''
    const date = new Date(at)
    if (Number.isNaN(date.getTime())) return String(at)
    return date.toLocaleString('en-US', { month: 'short', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit' }).replace(/\u202f/g, ' ')
  }

  /** A version's moment, as "3/12/26 @ 09:42". @param {string} at @returns {string} */
  static #stamp(at) {
    const date = new Date(at), two = (/** @type {number} */ n) => String(n).padStart(2, '0')
    return date.getDate() + '/' + (date.getMonth() + 1) + '/' + two(date.getFullYear() % 100) + ' @ ' + two(date.getHours()) + ':' + two(date.getMinutes())
  }

  /** @param {number} bytes @returns {string} */
  static #size(bytes) {
    if (bytes < 1024) return bytes + ' B'
    if (bytes < 1024 * 1024) return Math.floor(bytes / 1024) + ' KB'
    return (bytes / (1024 * 1024)).toFixed(1) + ' MB'
  }

  /** @param {string} s @returns {string} */
  static #escape(s) {
    return String(s ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
  }
}
