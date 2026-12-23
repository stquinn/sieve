// @ts-check
import { MenuVerb } from './service-context.js'
import * as AppEvent from '../generated/bindings/events/index.js'
import { ExportFormat } from '../generated/bindings/sieve/sieve/domain/models.js'
import { Word } from '../generated/bindings/sieve/sieve/command/models.js'

/**
 * What a menu command asks of the workspace.
 * @typedef {object} MenuWorkspace
 * @property {() => Promise<any>} newNote
 * @property {() => Promise<any>} newChat
 * @property {() => Promise<any>} flushSave
 * @property {() => (Promise<any>|void)} closeActiveTab
 * @property {(format: ExportFormat) => Promise<void>} copyDocumentAs
 * @property {() => void} toggleFind
 * @property {() => void} findNext
 * @property {() => void} findPrev
 * @property {() => void} findInNotes
 * @property {() => Promise<boolean>} togglePresentation
 * @property {(verb: Word) => Promise<void>} fileContainer
 * @property {{toggleMode: () => any, toggleAiBlocks: () => any, createBlock: (kind: string, attrs: object) => any}|null} activeEditor
 * @property {() => ({insertWebClip: () => void, insertLinkCard: () => void}|null)} activeBlockEditor
 *   the active lens when it makes blocks, whose own insert verbs the Insert menu runs
 * @property {{showShortcuts: () => Promise<void>, showLicenses: () => Promise<void>}} help
 *   the help dialog, which draws what it shows itself
 * @property {{show: () => Promise<void>}} quickSwitcher
 *   the quick switcher dialog, which searches and draws itself
 */

/**
 * What a menu command asks of the library.
 * @typedef {object} MenuLibrary
 * @property {() => Promise<void>} open chooses a directory and opens the library in it
 * @property {() => Promise<void>} create chooses a directory and opens the library made in it
 * @property {(path: string) => Promise<void>} openAt opens the library at a path
 */

/**
 * A dialog a menu command shows: the view rendered into `#{dialog}-content`, then
 * `#{dialog}` shown modal.
 * @typedef {{view: string, dialog: string}} MenuDialog
 */

/**
 * MenuCommands — does what each click of a menu item the page acts on asks
 * (ServiceContext's `events`, `AppEvent.MenuCommand`): a workspace verb, a library
 * action, the help dialog, or a dialog rendered from its view and shown. A verb
 * it does not know does nothing.
 */
export class MenuCommands {
  /** @type {Readonly<Record<string, MenuDialog>>} */
  static #DIALOGS = Object.freeze({
    [MenuVerb.MenuSettings]: Object.freeze({ view: '/ui/views/settings', dialog: 'settings-dialog' }),
  })

  /** @type {Pick<import('./service-context.js').ServiceContext, 'events'>} */ #services
  /** @type {MenuWorkspace} */ #workspace
  /** @type {MenuLibrary} */ #library
  /** @type {(() => void)|null} */ #stop = null

  /**
   * @param {Pick<import('./service-context.js').ServiceContext, 'events'>} services
   * @param {MenuWorkspace} workspace
   * @param {MenuLibrary} library
   */
  constructor(services, workspace, library) {
    this.#services = services
    this.#workspace = workspace
    this.#library = library
  }

  /** Starts hearing the menu. @returns {this} */
  attach() {
    if (!this.#stop) this.#stop = this.#services.events.on(AppEvent.MenuCommand, (command) => { this.run(command) })
    return this
  }

  /** Stops hearing the menu. */
  detach() {
    if (this.#stop) this.#stop()
    this.#stop = null
  }

  /**
   * Does what `command` asks.
   * @param {import('../generated/bindings/sieve/models.js').MenuCommand} command
   * @returns {unknown} what the verb answers, a promise for one that runs on
   */
  run(command) {
    const ws = this.#workspace
    switch (command.verb) {
      case MenuVerb.MenuNewNote: return ws.newNote()
      case MenuVerb.MenuNewChat: return ws.newChat()
      case MenuVerb.MenuSave: return ws.flushSave()
      case MenuVerb.MenuCloseTab: return ws.closeActiveTab()
      case MenuVerb.MenuExportMarkdown: return ws.copyDocumentAs(ExportFormat.ExportFormatMarkdown)
      case MenuVerb.MenuExportConfluence: return ws.copyDocumentAs(ExportFormat.ExportFormatConfluence)
      case MenuVerb.MenuExportConfluenceCloud: return ws.copyDocumentAs(ExportFormat.ExportFormatConfluenceCloud)
      case MenuVerb.MenuOpenLibrary: return this.#library.open()
      case MenuVerb.MenuOpenRecent: return command.path ? this.#library.openAt(command.path) : undefined
      case MenuVerb.MenuCreateLibrary: return this.#library.create()
      case MenuVerb.MenuFind: return ws.toggleFind()
      case MenuVerb.MenuFindNext: return ws.findNext()
      case MenuVerb.MenuFindPrevious: return ws.findPrev()
      case MenuVerb.MenuFindInNotes: return ws.findInNotes()
      case MenuVerb.MenuToggleEditorMode: return ws.activeEditor?.toggleMode()
      case MenuVerb.MenuToggleAIBlocks: return ws.activeEditor?.toggleAiBlocks()
      case MenuVerb.MenuPresentation: return ws.togglePresentation()
      case MenuVerb.MenuSmartMetadata: return ws.fileContainer(Word.WordMetadata)
      case MenuVerb.MenuSmartFile: return ws.fileContainer(Word.WordFile)
      case MenuVerb.MenuKeepAndSmartFile: return ws.fileContainer(Word.WordKeepAndFile)
      case MenuVerb.MenuInsertWebClip: return ws.activeBlockEditor()?.insertWebClip()
      case MenuVerb.MenuInsertURLCard: return ws.activeBlockEditor()?.insertLinkCard()
      case MenuVerb.MenuInsertDiagram: return ws.activeEditor?.createBlock('diagram', {})
      case MenuVerb.MenuShortcuts: return ws.help.showShortcuts()
      case MenuVerb.MenuLicenses: return ws.help.showLicenses()
      case MenuVerb.MenuQuickSwitcher: return ws.quickSwitcher.show()
    }
    return MenuCommands.showDialog(command.verb)
  }

  /**
   * Shows the dialog the menu verb `verb` shows; nothing for a verb that shows
   * none.
   * @param {string} verb
   * @returns {Promise<void>|undefined} settles once the dialog is shown
   */
  static showDialog(verb) {
    const dialog = MenuCommands.#DIALOGS[verb]
    return dialog ? MenuCommands.#show(dialog) : undefined
  }

  /** @param {MenuDialog} dialog @returns {Promise<void>} */
  static #show(dialog) {
    const htmx = /** @type {any} */ (window).htmx
    if (!htmx) return Promise.resolve()
    return htmx.ajax('GET', dialog.view, { target: '#' + dialog.dialog + '-content', swap: 'innerHTML' })
      .then(() => { /** @type {HTMLDialogElement|null} */ (document.getElementById(dialog.dialog))?.showModal() })
  }
}
