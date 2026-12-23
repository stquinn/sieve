// @ts-check
// WorkspaceMenus — what a right-click on a workspace item offers: a tab, a
// sidebar note or folder, a notebook and the Live view, the Chats item and a
// chat. Every action is a bound call, a Workspace verb or a dialog of ItemDialogs.

import { SieveIcons as IC } from '../base/icons.js'
import { RefusalWords } from './refusal-words.js'
import { UserIntent } from '../generated/bindings/sieve/sieve/domain/models.js'
import { OpenOutcome } from '../generated/bindings/sieve/sieve/ink/models.js'
import { Word } from '../generated/bindings/sieve/sieve/command/models.js'

/** @typedef {import('../renderers/context-menu.js').MenuItem} MenuItem */
/** @typedef {import('../renderers/context-menu.js').MenuOffer} MenuOffer */
/** @typedef {import('../renderers/context-menu.js').ContextMenu} ContextMenu */

/**
 * The context a sidebar row or a tab raises, from its `data-ctx-*` attributes.
 * @typedef {object} ItemContext
 * @property {string} id
 * @property {string} [name]
 * @property {UserIntent} [intent] a note's declared intent, the zero intent when none
 * @property {boolean} [isTab]
 */

/**
 * What the Notebooks and Diary items say of a notebook that its menu turns on.
 * @typedef {Pick<import('../generated/bindings/sieve/sieve/notebook/models.js').NotebookRow, 'deleteRefused' | 'nameFixed'>} NotebookFacts
 */

/**
 * The bound services the menus call.
 * @typedef {object} MenuServices
 * @property {Pick<import('./service-context.js').WorkspaceBindings, 'SetUserIntent' | 'NameNow'>} workspace
 * @property {Pick<import('./service-context.js').NotebooksBindings, 'OpenOnTablet' | 'Resync' | 'LiveNote'>} notebooks
 * @property {Pick<import('./service-context.js').DesktopBindings, 'ShowInFiles'>} desktop
 */

/**
 * The Workspace verbs the menus call.
 * @typedef {object} MenuWorkspace
 * @property {(uuid: string) => Promise<any>} open
 * @property {(uuid: string) => Promise<any>} close
 * @property {(uuid: string) => Promise<any>} closeOthers
 * @property {() => Promise<any>} closeAll
 * @property {() => Promise<any>} newChat
 * @property {(verb: import('../generated/bindings/sieve/sieve/command/models.js').Word, uuid: string) => any} fileContainer
 */

/** The dialogs the menus open.
 *  @typedef {Pick<import('./item-dialogs.js').ItemDialogs, 'rename' | 'delete'>} MenuDialogs */
/** @typedef {import('./item-dialogs.js').ItemKind} ItemKind */

export class WorkspaceMenus {
  /** @type {MenuServices} */ #services
  /** @type {MenuWorkspace} */ #workspace
  /** @type {MenuDialogs} */ #dialogs
  /** @type {(uuid: string) => NotebookFacts|null} */ #facts
  /** @type {Document} */ #doc

  /**
   * @param {MenuServices} services @param {MenuWorkspace} workspace
   * @param {MenuDialogs} dialogs
   * @param {(uuid: string) => NotebookFacts|null} facts a notebook's, null for one no item lists
   * @param {Document} [doc] the page the items are in
   */
  constructor(services, workspace, dialogs, facts, doc = document) {
    this.#services = services
    this.#workspace = workspace
    this.#dialogs = dialogs
    this.#facts = facts
    this.#doc = doc
  }

  /**
   * Has `menu` answer each workspace context type with these menus.
   * @param {ContextMenu} menu @returns {this}
   */
  register(menu) {
    /** @type {Record<string, (ctx: ItemContext) => MenuItem[]>} */
    const builders = {
      note: (ctx) => this.#note(ctx),
      folder: (ctx) => [...this.#header(ctx), this.#rename(ctx, 'folder'), ...this.#libraryItems(ctx, 'folder', 'Folder')],
      tab: (ctx) => [...this.#header(ctx), ...this.#tabItems(ctx.id)],
      notebook: (ctx) => this.#notebook(ctx),
      inkLive: (ctx) => this.#inkLive(ctx),
      chats: () => [{ icon: IC.ask, label: 'New Chat', action: () => this.#workspace.newChat() }],
      chat: (ctx) => this.#chat(ctx),
    }
    for (const [type, build] of Object.entries(builders)) menu.register(type, (ctx) => ({ items: build(ctx) }))
    return this
  }

  /**
   * Raises the context menu of the item right-clicked: the nearest element
   * around the pointer with a `data-ctx-id`, whose `data-ctx-*` are its context
   * and whose `data-ctx-type` names the menu, a note's without one.
   * @returns {this}
   */
  attach() {
    this.#doc.addEventListener('contextmenu', (e) => {
      const item = e.target instanceof Element ? /** @type {HTMLElement|null} */ (e.target.closest('[data-ctx-id]')) : null
      if (!item) return
      e.preventDefault()
      const { ctxId, ctxType, ctxName = '', ctxIntent = '', ctxIsTab } = item.dataset
      this.#doc.dispatchEvent(new CustomEvent('sieve:contextmenu', { detail: { x: e.clientX, y: e.clientY,
        context: { type: ctxType || 'note', id: ctxId, name: ctxName, intent: ctxIntent, isTab: ctxIsTab === 'true' } } }))
    })
    return this
  }

  /** @param {ItemContext} ctx @returns {MenuItem[]} */
  #note(ctx) {
    const { id, intent } = ctx
    const declare = (/** @type {UserIntent} */ to) => () => {
      this.#services.workspace.SetUserIntent(id, to)
        .catch((/** @type {Error} */ err) => this.#say('Could not mark the note: ' + err.message, true))
    }
    return [
      ...this.#header(ctx),
      { icon: IC.smartFile, label: 'Smart File', action: () => this.#workspace.fileContainer(Word.WordFile, id) },
      { icon: IC.smartMeta, label: 'Smart Metadata', action: () => this.#workspace.fileContainer(Word.WordMetadata, id) },
      { type: 'divider' },
      { icon: IC.keep, label: 'Mark as Keep', cls: 'ctx-item--keep' + (intent === UserIntent.IntentKeep ? ' ctx-item--active' : ''), action: declare(UserIntent.IntentKeep) },
      { icon: IC.markTrash, label: 'Mark as Trash', cls: 'ctx-item--trash' + (intent === UserIntent.IntentTrash ? ' ctx-item--active' : ''), action: declare(UserIntent.IntentTrash) },
      ...(intent ? [{ icon: IC.clearIntent, label: 'Clear Intent', action: declare(UserIntent.$zero) }] : []),
      { type: 'divider' },
      this.#rename(ctx, 'note'),
      ...this.#libraryItems(ctx, 'note', 'Note'),
      ...(ctx.isTab ? this.#tabItems(id) : []),
    ]
  }

  /** A synced notebook as a tree row or a tab: its own actions, a library
   *  item's, and on a tab a tab's. @param {ItemContext} ctx @returns {MenuItem[]} */
  #notebook(ctx) {
    const { id } = ctx
    const called = ctx.name || 'the notebook'
    const facts = this.#facts(id)
    const notebooks = this.#services.notebooks
    return [
      ...this.#header(ctx),
      ...(ctx.isTab ? [] : [{ icon: IC.eye, label: 'Open', action: () => this.#workspace.open(id) }]),
      { icon: IC.externalLink, label: 'Open on device', action: () => {
        this.#say('Opening ' + called + ' on the tablet…')
        notebooks.OpenOnTablet(id, '')
          .then((answer) => this.#say(answer.message, answer.outcome !== OpenOutcome.OpenOpened))
          .catch((/** @type {Error} */ err) => this.#say(err.message, true))
      } },
      { icon: IC.refresh, label: 'Resync', action: () => {
        notebooks.Resync(id)
          .then(() => this.#say('Resyncing ' + called + ' from the tablet…'))
          .catch((/** @type {Error} */ err) => this.#say('Could not resync ' + called + ': ' + err.message, true))
      } },
      { icon: IC.refresh, label: 'Refresh name and summary', action: () => {
        this.#services.workspace.NameNow(id)
          .then(() => this.#say('Naming ' + called + '…'))
          .catch((/** @type {Error} */ err) => this.#say(err.message, true))
      } },
      ...(facts?.nameFixed ? [] : [this.#rename(ctx, 'notebook')]),
      { type: 'divider' },
      ...this.#libraryItems(ctx, 'notebook', 'Notebook', RefusalWords.of(facts?.deleteRefused || '')),
      ...(ctx.isTab ? this.#tabItems(id) : []),
    ]
  }

  /** The Live view as its row or its tab: the notebook it mirrors opened, and on
   *  a tab a tab's verbs. @param {ItemContext} ctx @returns {MenuItem[]} */
  #inkLive(ctx) {
    return [
      ...this.#header(ctx),
      { icon: IC.eye, label: 'Open this note', action: () => {
        this.#services.notebooks.LiveNote()
          .then((/** @type {string} */ note) => note ? this.#workspace.open(note) : this.#say('The tablet is not writing in a notebook', true))
          .catch((/** @type {Error} */ err) => this.#say('Could not find the live notebook: ' + err.message, true))
      } },
      ...(ctx.isTab ? this.#tabItems(ctx.id) : []),
    ]
  }

  /** @param {ItemContext} ctx @returns {MenuItem[]} */
  #chat(ctx) {
    return [
      ...this.#header(ctx),
      ...(ctx.isTab ? [] : [{ icon: IC.eye, label: 'Open', action: () => this.#workspace.open(ctx.id) }]),
      { icon: IC.refresh, label: 'Name now', data: { action: 'name-now', uuid: ctx.id, name: ctx.name || 'the chat' } },
      this.#rename(ctx, 'chat'),
      { type: 'divider' },
      this.#delete(ctx, 'chat', 'Chat'),
      ...(ctx.isTab ? this.#tabItems(ctx.id) : []),
    ]
  }

  /** @param {ItemContext} ctx @returns {MenuItem[]} */
  #header(ctx) { return ctx.name ? [{ type: 'header', label: ctx.name }] : [] }

  /** @param {string} id @returns {MenuItem[]} */
  #tabItems(id) {
    const ws = this.#workspace
    return [
      { type: 'divider' },
      { icon: IC.close, label: 'Close Tab', action: () => ws.close(id) },
      { icon: IC.close, label: 'Close Others', action: () => ws.closeOthers(id) },
      { icon: IC.closeAll, label: 'Close All Tabs', action: () => ws.closeAll() },
    ]
  }

  /** What every library item offers: Show in Files, and Delete behind the delete
   *  dialog of its kind, disabled saying why when `refused` is set.
   *  @param {ItemContext} ctx @param {ItemKind} kind @param {string} noun @param {string} [refused]
   *  @returns {MenuItem[]} */
  #libraryItems(ctx, kind, noun, refused) {
    return [
      { icon: IC.folder, label: 'Show in Files', action: () => {
        this.#services.desktop.ShowInFiles(ctx.id).catch((/** @type {Error} */ err) => console.error('[context-menu] ShowInFiles failed', err))
      } },
      { type: 'divider' },
      this.#delete(ctx, kind, noun, refused),
    ]
  }

  /** @param {ItemContext} ctx @param {ItemKind} kind @returns {MenuItem} */
  #rename(ctx, kind) {
    return { icon: IC.edit, label: 'Rename...', action: () => this.#dialogs.rename({ id: ctx.id, name: ctx.name || '', kind }) }
  }

  /** @param {ItemContext} ctx @param {ItemKind} kind @param {string} noun @param {string} [refused] @returns {MenuItem} */
  #delete(ctx, kind, noun, refused) {
    return { icon: IC.trash, label: 'Delete ' + noun + '...', cls: 'ctx-item--danger', disabled: !!refused, hint: refused || '',
      action: () => this.#dialogs.delete({ id: ctx.id, name: ctx.name || '', kind }) }
  }

  /** Says `text` in the status bar. @param {string} text @param {boolean} [error] */
  #say(text, error) {
    this.#doc.dispatchEvent(new CustomEvent('sieve:status-message', { detail: { text, error: !!error } }))
  }
}
