// @ts-check
// tab-strip.js — TabStrip: the tab strip, painted whole from the session Go
// gives the page.

import { ContainerKind, EditorMode, FilingStatus, UserIntent } from '../generated/bindings/sieve/sieve/domain/models.js'
import { SieveIcons } from '../base/icons.js'

/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').PageSession} PageSession */
/** @typedef {import('../generated/bindings/sieve/sieve/editor/models.js').PageTab} PageTab */

/**
 * What the strip asks of the workspace it was constructed with.
 * @typedef {{open: (id: string) => any, close: (id: string) => any, newNote: () => any}} StripVerbs
 */

/**
 * The kind of the Live view's tab, which no generated enum carries.
 */
const INK_LIVE = 'ink-live'

/**
 * The strip of `host` (`#htmx-tabbar` in the app): one tab per session tab, in
 * order, `#tabs-area` holding them, then the overflow button, the new-tab
 * button and the spacer. A tab is the element `[data-tab-id="{id}"]`; it
 * carries its index (`data-tab-idx`), kind (`data-tab-kind`), when it was last
 * active (`data-tab-viewed`), `data-tab-active="true"` on the active one, and
 * the `data-ctx-*` its context menu reads. Its `[data-tab-label]` shows its
 * name, its `[data-tab-edited]` mark is hidden unless the container is edited,
 * and `.tab-icon-normal` and `.tab-spinner` are the icon and the spinner shown
 * in its place while a job runs on it.
 *
 * A mousedown with the main button on a tab opens it, a mousedown on its close
 * button closes it, and a click on the new-tab button makes a note, each
 * through the workspace's verb.
 */
export class TabStrip {
  /** The event dispatched on the host, bubbling, each time the strip is painted anew. */
  static PAINTED = 'sieve:tabs-painted'

  /** @type {HTMLElement} */ #host
  /** @type {StripVerbs} */ #verbs
  /** @type {(uuid: string) => boolean} */ #edited
  /** @type {string|null} the markup painted last */ #painted = null

  /**
   * @param {HTMLElement} host  the element the strip is painted into
   * @param {StripVerbs} verbs  the workspace whose verbs the strip's gestures call
   * @param {(uuid: string) => boolean} edited  whether container uuid is edited
   */
  constructor(host, verbs, edited) {
    this.#host = host
    this.#verbs = verbs
    this.#edited = edited
  }

  /** Listens for the strip's gestures on the host. @returns {this} */
  attach() {
    this.#host.addEventListener('mousedown', (e) => {
      const target = /** @type {Element|null} */ (e.target)
      const tab = /** @type {HTMLElement|null} */ (target?.closest('[data-tab-id]') ?? null)
      if (!tab) return
      const id = tab.dataset.tabId || ''
      if (target?.closest('[data-tab-close]')) {
        e.stopPropagation()
        this.#verbs.close(id)
      } else if (e.button === 0 && !target?.closest('button')) {
        this.#verbs.open(id)
      }
    })
    this.#host.addEventListener('click', (e) => {
      if (/** @type {Element|null} */ (e.target)?.closest('[data-tab-new]')) this.#verbs.newNote()
    })
    return this
  }

  /**
   * Paints `session`'s tabs, each marked edited as the workspace says, and
   * dispatches PAINTED. A session that paints what is painted already changes
   * nothing and dispatches nothing.
   * @param {PageSession} session
   */
  paint(session) {
    const html = TabStrip.#strip(session)
    if (html === this.#painted) return
    this.#painted = html
    this.#host.innerHTML = html
    for (const tab of session.tabs) this.markEdited(tab.id)
    this.#host.dispatchEvent(new CustomEvent(TabStrip.PAINTED, { bubbles: true }))
  }

  /**
   * Shows the tab of container uuid as edited or not, as the workspace says. A
   * uuid no tab shows changes nothing.
   * @param {string} uuid
   */
  markEdited(uuid) {
    const mark = /** @type {HTMLElement|null} */ (
      this.#host.querySelector('[data-tab-id="' + CSS.escape(uuid) + '"] [data-tab-edited]'))
    if (mark) mark.hidden = !this.#edited(uuid)
  }

  /** @param {PageSession} session @returns {string} */
  static #strip(session) {
    return '<div id="tabs-area" class="flex items-stretch shrink overflow-hidden min-w-0">' +
      session.tabs.map((tab, i) => TabStrip.#tab(tab, i, tab.id === session.active)).join('') +
      '</div>' +
      '<div id="tab-overflow" class="relative shrink-0 items-stretch border-0 border-l border-solid border-white/10" style="display:none">' +
      '<button id="tab-overflow-btn" class="px-3 bg-tn-bg-alt border-none h-full text-[15px] font-mono font-bold leading-none transition-colors text-tn-text-dim hover:text-tn-text hover:bg-tn-bg">▼ 0</button>' +
      '</div>' +
      '<button data-tab-new aria-label="New tab" class="px-3 bg-transparent border-none h-full text-tn-muted hover:text-tn-text hover:bg-tn-bg-alt text-[20px] leading-none shrink-0 transition-colors border-0 border-l border-solid border-white/10">+</button>' +
      '<div id="tab-spacer" class="flex-1 min-w-0"></div>'
  }

  /** @param {PageTab} tab @param {number} i @param {boolean} active @returns {string} */
  static #tab(tab, i, active) {
    const id = TabStrip.#escape(tab.id)
    const name = TabStrip.#escape(tab.name || 'Untitled')
    return '<div class="flex items-stretch shrink-0 w-[250px]"' +
      ' data-tab-id="' + id + '" data-tab-idx="' + i + '" data-tab-kind="' + TabStrip.#escape(tab.kind) + '"' +
      ' data-tab-viewed="' + tab.lastViewed + '"' + (active ? ' data-tab-active="true"' : '') +
      ' data-ctx-id="' + id + '" data-ctx-type="' + TabStrip.#menu(tab.kind) + '" data-ctx-name="' + name + '"' +
      ' data-ctx-intent="' + TabStrip.#escape(tab.intent) + '" data-ctx-is-dir="false" data-ctx-is-tab="true" draggable="true">' +
      '<div class="group flex items-center gap-1.5 pl-3 pr-1.5 h-full cursor-pointer w-full text-[14px] select-none transition-colors border-solid border-0 border-r-[1px] border-r-white/10 -mb-[2px] border-t-2 border-b-2 overflow-hidden' +
      (active ? ' bg-tn-bg text-tn-text border-t-tn-blue border-b-tn-bg' : ' bg-tn-bg-dark text-tn-text-dim hover:bg-tn-bg hover:text-tn-text border-t-transparent border-b-transparent') + '">' +
      '<div class="flex items-center justify-center relative ' + (tab.kind === ContainerKind.ChatKind ? 'min-w-[1rem]' : 'w-4') + ' h-4 shrink-0">' +
      '<div class="tab-icon-normal flex items-center justify-center">' + TabStrip.#icon(tab, active) + '</div>' +
      '<span class="tab-spinner absolute hidden w-3.5 h-3.5 shrink-0 rounded-full border-[1.5px] border-solid border-tn-cyan border-t-transparent animate-spin"></span>' +
      '</div>' +
      '<span data-tab-label class="flex-1 overflow-hidden text-ellipsis whitespace-nowrap min-w-0 text-left' + (active ? '' : ' opacity-70') + '">' + name + '</span>' +
      '<span data-tab-edited hidden class="w-1.5 h-1.5 rounded-full shrink-0 bg-tn-red" title="Unsaved changes"></span>' +
      (tab.mode === EditorMode.ModeMarkdown ? '<span class="text-[12px] text-tn-blue font-bold font-mono bg-tn-bg-alt px-1.5 rounded shrink-0">M</span>' : '') +
      '<button data-tab-close aria-label="Close tab" class="ml-0.5 opacity-0 group-hover:opacity-40 hover:!opacity-100 hover:text-tn-red shrink-0 transition-opacity flex items-center justify-center w-4 h-4 text-[15px] leading-none">×</button>' +
      '</div></div>'
  }

  /**
   * The icon a tab shows: a red dot for a container meant for the trash, then by
   * kind, then a filed or an unfiled document.
   * @param {PageTab} tab @param {boolean} active @returns {string}
   */
  static #icon(tab, active) {
    if (tab.intent === UserIntent.IntentTrash) {
      return '<span class="w-1.5 h-1.5 rounded-full shrink-0 bg-tn-red' + (active ? '' : ' opacity-40') + '"></span>'
    }
    if (tab.kind === ContainerKind.NotebookKind) return '<span class="flex opacity-40 shrink-0">' + SieveIcons.inkNote + '</span>'
    if (tab.kind === INK_LIVE) return '<span class="flex shrink-0" style="color:var(--theme-accentRed);">' + SieveIcons.inkLive + '</span>'
    if (tab.kind === ContainerKind.ChatKind) {
      return '<span class="font-mono font-bold text-[10.5px] leading-none tracking-[0.08em] text-tn-teal shrink-0" data-tab-tag="chat">CHAT</span>'
    }
    if (tab.status === FilingStatus.StatusFiled) {
      const mask = 'doc-mask-' + TabStrip.#escape(tab.id)
      return '<svg viewBox="0 0 24 24" class="w-3.5 h-3.5 opacity-40 shrink-0" fill="none" stroke-linecap="round" stroke-linejoin="round">' +
        '<defs><mask id="' + mask + '"><rect width="24" height="24" fill="white" />' +
        '<line x1="16" y1="13" x2="8" y2="13" stroke="black" stroke-width="2" />' +
        '<line x1="16" y1="17" x2="8" y2="17" stroke="black" stroke-width="2" />' +
        '<line x1="10" y1="9" x2="8" y2="9" stroke="black" stroke-width="2" /></mask></defs>' +
        '<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" fill="currentColor" mask="url(#' + mask + ')" /></svg>'
    }
    return '<svg viewBox="0 0 24 24" class="w-3.5 h-3.5 opacity-40 shrink-0" stroke="currentColor" stroke-width="2" fill="none" stroke-linecap="round" stroke-linejoin="round">' +
      '<path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/>' +
      '<line x1="16" y1="13" x2="8" y2="13"/><line x1="16" y1="17" x2="8" y2="17"/><line x1="10" y1="9" x2="8" y2="9"/></svg>'
  }

  /**
   * The context menu a tab of `kind` offers, as `data-ctx-type` names it.
   * @param {string} kind @returns {string}
   */
  static #menu(kind) {
    switch (kind) {
      case ContainerKind.KindNote:
      case ContainerKind.KindBuffer: return 'note'
      case ContainerKind.TabKindPrompt: return 'prompt'
      case ContainerKind.NotebookKind: return 'notebook'
      case INK_LIVE: return 'inkLive'
      case ContainerKind.ChatKind: return 'chat'
      default: return 'tab'
    }
  }

  /** @param {string} text @returns {string} text as HTML text or an attribute's value */
  static #escape(text) {
    return String(text ?? '').replace(/[&<>"']/g, (c) => '&#' + c.charCodeAt(0) + ';')
  }
}
