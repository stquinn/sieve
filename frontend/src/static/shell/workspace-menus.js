// @ts-check
// WorkspaceMenus — what a right-click on a workspace item offers: a tab, a
// sidebar note or folder, a notebook and the Live view, the Chats item and a
// chat, and a prompt. Every action is a bound call or a Workspace verb. The
// rename and delete dialogs are fragments Go renders; their submits are
// ContainerActions'.

import { SieveIcons as IC } from '../base/icons.js'
import { UserIntent } from '../generated/bindings/sieve/sieve/domain/models.js'
import { OpenOutcome } from '../generated/bindings/sieve/sieve/ink/models.js'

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
 * @property {boolean} [isVirtual] a prompt with no addendum
 * @property {string} [deleteRefused] why a notebook may not be deleted, "" when it may
 * @property {boolean} [nameFixed] a notebook its tablet names
 */

/**
 * The bound services the menus call.
 * @typedef {object} MenuServices
 * @property {Pick<import('./service-context.js').WorkspaceBindings, 'SetUserIntent' | 'NameNow'>} workspace
 * @property {Pick<import('./service-context.js').NotebooksBindings, 'OpenOnTablet' | 'Resync' | 'LiveNote'>} notebooks
 * @property {Pick<import('./service-context.js').PromptsBindings, 'RemoveAddendum'>} prompts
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
 * @property {(uuid?: string) => void} reloadShown
 * @property {(verb: string, uuid: string) => any} fileContainer
 */

export class WorkspaceMenus {
  /** @type {MenuServices} */ #services
  /** @type {MenuWorkspace} */ #workspace
  /** @type {Document} */ #doc

  /**
   * @param {MenuServices} services @param {MenuWorkspace} workspace
   * @param {Document} [doc] the page the dialogs and the Notebooks item are in
   */
  constructor(services, workspace, doc = document) {
    this.#services = services
    this.#workspace = workspace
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
      prompt: (ctx) => this.#prompt(ctx),
      tab: (ctx) => [...this.#header(ctx), ...this.#tabItems(ctx.id)],
      notebook: (ctx) => this.#notebook(ctx),
      inkLive: (ctx) => this.#inkLive(ctx),
      chats: () => [{ icon: IC.ask, label: 'New Chat', action: () => this.#workspace.newChat() }],
      chat: (ctx) => this.#chat(ctx),
    }
    for (const [type, build] of Object.entries(builders)) menu.register(type, (ctx) => ({ items: build(ctx) }))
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
      { icon: IC.smartFile, label: 'Smart File', action: () => this.#workspace.fileContainer('file', id) },
      { icon: IC.smartMeta, label: 'Smart Metadata', action: () => this.#workspace.fileContainer('metadata', id) },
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
    const facts = this.#notebookFacts(ctx)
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
      ...(facts.nameFixed ? [] : [this.#rename(ctx, 'notebook')]),
      { type: 'divider' },
      ...this.#libraryItems(ctx, 'notebook', 'Notebook', facts.deleteRefused),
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
  #prompt(ctx) {
    const { id } = ctx
    return [
      ...this.#header(ctx),
      { icon: IC.edit, label: 'Edit Prompt', action: () => this.#workspace.open(id) },
      ...(ctx.isVirtual ? [] : [{ icon: IC.refresh, label: 'Remove Addendum', cls: 'ctx-item--danger', action: () => {
        this.#services.prompts.RemoveAddendum(id)
          .then(() => this.#workspace.reloadShown(id))
          .catch((/** @type {Error} */ err) => this.#say('Could not remove the addendum: ' + err.message, true))
      } }]),
      ...(ctx.isTab ? this.#tabItems(id) : []),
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
   *  dialog of its type, disabled saying why when `refused` is set.
   *  @param {ItemContext} ctx @param {string} type @param {string} noun @param {string} [refused]
   *  @returns {MenuItem[]} */
  #libraryItems(ctx, type, noun, refused) {
    return [
      { icon: IC.folder, label: 'Show in Files', action: () => {
        this.#services.desktop.ShowInFiles(ctx.id).catch((/** @type {Error} */ err) => console.error('[context-menu] ShowInFiles failed', err))
      } },
      { type: 'divider' },
      this.#delete(ctx, type, noun, refused),
    ]
  }

  /** @param {ItemContext} ctx @param {string} type @returns {MenuItem} */
  #rename(ctx, type) {
    return { icon: IC.edit, label: 'Rename...', action: () => this.#dialog('rename', ctx, type) }
  }

  /** @param {ItemContext} ctx @param {string} type @param {string} noun @param {string} [refused] @returns {MenuItem} */
  #delete(ctx, type, noun, refused) {
    return { icon: IC.trash, label: 'Delete ' + noun + '...', cls: 'ctx-item--danger', disabled: !!refused, hint: refused || '',
      action: () => this.#dialog('delete', ctx, type) }
  }

  /** Fetches the `which` dialog Go renders for the item into its dialog, and shows it.
   *  @param {'rename'|'delete'} which @param {ItemContext} ctx @param {string} type */
  #dialog(which, ctx, type) {
    const url = '/ui/views/sidebar/dialog/' + which + '?id=' + encodeURIComponent(ctx.id) +
      '&name=' + encodeURIComponent(ctx.name || '') + '&type=' + type
    const htmx = /** @type {any} */ (window).htmx
    htmx.ajax('GET', url, { target: '#' + which + '-dialog-content', swap: 'innerHTML' })
      .then(() => /** @type {HTMLDialogElement} */ (this.#doc.getElementById(which + '-dialog')).showModal())
  }

  /** A notebook's facts: on a row its own context, on a tab those of the
   *  Notebooks item's facts marker for it, which that item redraws as ink changes.
   *  @param {ItemContext} ctx @returns {{deleteRefused: string, nameFixed: boolean}} */
  #notebookFacts(ctx) {
    if (!ctx.isTab) return { deleteRefused: ctx.deleteRefused || '', nameFixed: !!ctx.nameFixed }
    const marker = this.#doc.querySelector('[data-ink-facts="' + ctx.id + '"]')
    return {
      deleteRefused: (marker && marker.getAttribute('data-ctx-delete-refused')) || '',
      nameFixed: !!marker && marker.getAttribute('data-ctx-name-fixed') === 'true',
    }
  }

  /** Says `text` in the status bar. @param {string} text @param {boolean} [error] */
  #say(text, error) {
    this.#doc.dispatchEvent(new CustomEvent('sieve:status-message', { detail: { text, error: !!error } }))
  }
}
