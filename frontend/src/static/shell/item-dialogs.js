// @ts-check
// item-dialogs.js — ItemDialogs: what the page asks before it renames, deletes,
// makes or restores something of the library.

import { Deletion } from '../generated/bindings/sieve/sieve/notebook/models.js'
import { Refusal } from '../generated/bindings/sieve/sieve/domain/models.js'
import { RefusalWords } from './refusal-words.js'

/**
 * The item a dialog is about.
 * @typedef {object} Item
 * @property {string} id a container's uuid, or a folder's id
 * @property {string} name what it is called now
 * @property {ItemKind} kind
 */

/** What the dialogs call an item: a buffer is a note.
 *  @typedef {'note'|'folder'|'notebook'|'chat'} ItemKind */

/**
 * The bound services the dialogs call.
 * @typedef {object} DialogServices
 * @property {Pick<import('./service-context.js').WorkspaceBindings, 'Rename' | 'Delete'>} workspace
 * @property {Pick<import('./service-context.js').LibraryBindings, 'NewFolder' | 'RenameFolder' | 'DeleteFolder' | 'FolderContents'>} library
 * @property {Pick<import('./service-context.js').NotebooksBindings, 'Deletion'>} notebooks
 * @property {Pick<import('./service-context.js').EditorBindings, 'DeleteAsset'>} editor
 */

/**
 * What the dialogs ask of the workspace's tabs.
 * @typedef {object} DialogTabs
 * @property {(uuid: string, version: number) => Promise<unknown>} restore makes
 *   a stored version of the document its content again and shows it as loaded
 */

/**
 * One dialog as it is drawn.
 * @typedef {object} Question
 * @property {string} title
 * @property {'danger'|'accent'} [tone] the title's colour, the text's when none is given
 * @property {ReadonlyArray<Node|string>} [says] the sentence under the title
 * @property {HTMLInputElement} [field] the one field, focused and selected as the dialog opens
 * @property {string} [expected] what the field must hold, exactly, before `verb` can be chosen
 * @property {string} [verb] the button that does it; none offers Cancel alone
 * @property {() => PromiseLike<unknown>} [act] does it
 * @property {boolean} [holds] stays open until `act` succeeds, saying why it was
 *   refused in the dialog, where every other closes at once and says it in the
 *   status bar
 */

/**
 * The dialog of `doc` (`#item-dialog`), which asks one question at a time and,
 * once it is answered, makes the bound call. Each verb draws its question, shows
 * it modal and settles once it is shown; none rejects. What a delete would mean
 * is read from Go first, and one Go refuses, or cannot say, gives the reason and
 * no way to delete. Nothing is repainted from here: a view hears what changed.
 * A page without the dialog shows nothing.
 */
export class ItemDialogs {
  /** @type {Readonly<Record<ItemKind, string>>} */
  static #NOUNS = Object.freeze({ note: 'Note', folder: 'Folder', notebook: 'Notebook', chat: 'Chat' })

  /** What an empty name means, for the kinds that take one. @type {Readonly<Partial<Record<ItemKind, string>>>} */
  static #UNNAMED = Object.freeze({
    notebook: "Empty: the tablet's title, until the AI names it",
    chat: "Empty: its first question's words, until the AI names it",
  })

  /** @type {Document|null} */ #doc
  /** @type {DialogServices} */ #services
  /** @type {DialogTabs} */ #tabs
  /** @type {number} counts the questions asked, so that a late answer from Go opens nothing over a newer one */ #asked = 0

  /**
   * @param {Document|null} doc the page the dialog is in; none shows nothing
   * @param {DialogServices} services
   * @param {DialogTabs} tabs
   */
  constructor(doc, services, tabs) {
    this.#doc = doc
    this.#services = services
    this.#tabs = tabs
  }

  /** Asks for `item`'s new name. @param {Item} item @returns {Promise<void>} */
  rename(item) {
    const { workspace, library } = this.#services
    return this.#ask(() => {
      const field = this.#field('Name', item.name, ItemDialogs.#UNNAMED[item.kind])
      return {
        title: 'Rename ' + ItemDialogs.#NOUNS[item.kind],
        field,
        verb: 'Rename',
        act: () => item.kind === 'folder' ? library.RenameFolder(item.id, field.value) : workspace.Rename(item.id, field.value),
      }
    })
  }

  /** Asks for a new folder's name. @returns {Promise<void>} */
  createFolder() {
    return this.#ask(() => {
      const field = this.#field('Folder Name', '', 'Folder Name')
      return { title: 'Create New Folder', field, verb: 'Create', act: () => this.#services.library.NewFolder(field.value) }
    })
  }

  /**
   * Asks whether to delete `item`, saying what goes with it. A folder that holds
   * anything is deleted only once its name is typed.
   * @param {Item} item @returns {Promise<void>}
   */
  delete(item) {
    const title = 'Delete ' + ItemDialogs.#NOUNS[item.kind]
    return this.#ask(async () => {
      try {
        return { title, tone: 'danger', verb: 'Delete', ...await this.#deletion(item) }
      } catch (err) {
        return { title, tone: 'danger', says: [RefusalWords.why(err)] }
      }
    })
  }

  /** Asks whether to make `version` of document `uuid` its content again.
   *  @param {string} uuid @param {number} version @returns {Promise<void>} */
  restore(uuid, version) {
    return this.#ask(() => ({
      title: 'Restore Version',
      tone: 'accent',
      says: ['Are you sure you want to restore version ', this.#strong(String(version)), '?',
        this.#element('span', 'item-dialog__aside', 'Any unsaved changes in the current document will be lost.')],
      verb: 'Restore',
      act: () => this.#tabs.restore(uuid, version),
    }))
  }

  /** Asks whether to delete asset `key` of container `uuid`.
   *  @param {string} uuid @param {string} key @returns {Promise<void>} */
  deleteAsset(uuid, key) {
    return this.#ask(() => ({
      title: 'Delete Asset',
      tone: 'danger',
      says: ['Delete ', this.#strong(key), '? This cannot be undone.'],
      verb: 'Delete',
      act: () => this.#services.editor.DeleteAsset(uuid, key),
      holds: true,
    }))
  }

  /** What deleting `item` takes with it, and the call that does it.
   *  @param {Item} item @returns {Promise<Partial<Question>>} */
  async #deletion(item) {
    const { workspace, library, notebooks } = this.#services
    const name = this.#strong(item.name)
    const act = () => workspace.Delete(item.id)
    switch (item.kind) {
      case 'folder': return this.#folderDeletion(item, name, await library.FolderContents(item.id))
      case 'notebook': {
        const means = await notebooks.Deletion(item.id)
        if (means === Deletion.DeleteRefused) return { verb: undefined, says: [RefusalWords.of(Refusal.RefusalStillOffered)] }
        const last = means === Deletion.DeleteLast
        return { act, says: ["This deletes Sieve's copy of ", name, ': its pages, its name and its transcripts. ' +
          'Documents made from its transcripts are kept. ' + (last
          ? 'The tablet no longer has this notebook, so this copy is the last one and cannot be recovered.'
          : 'The tablet is not connected: if it still has this notebook, it comes back at the next sync.')] }
      }
      case 'chat':
        return { act, says: ['This deletes ', name, ': every question and answer in it, and the files it keeps. This cannot be undone.'] }
      default:
        return { act, says: ['Are you sure you want to delete ', name, '? This cannot be undone.'] }
    }
  }

  /**
   * @param {Item} item @param {Node} name
   * @param {import('../generated/bindings/sieve/sieve/services/models.js').FolderContents} contents
   * @returns {Partial<Question>}
   */
  #folderDeletion(item, name, contents) {
    const act = () => this.#services.library.DeleteFolder(item.id)
    /** @type {Array<Node|string>} */ const held = []
    for (const [count, noun] of /** @type {const} */ ([[contents.notes, 'note'], [contents.folders, 'sub-folder']])) {
      if (!count) continue
      if (held.length) held.push(' and ')
      held.push(this.#strong(String(count)), ' ' + noun + (count === 1 ? '' : 's'))
    }
    if (!held.length) return { act, says: ['Are you sure you want to delete ', name, '? It is empty. This cannot be undone.'] }
    return {
      act,
      says: ['Deleting ', name, ' also deletes ', ...held, ' inside it, along with every version and asset they hold. This cannot be undone.'],
      field: this.#field('Type ' + item.name + ' to confirm', '', undefined),
      expected: item.name,
      verb: 'Delete everything',
    }
  }

  /** Shows what `question` answers, unless another was asked meanwhile.
   *  @param {() => Question|Promise<Question>} question @returns {Promise<void>} */
  async #ask(question) {
    const dialog = /** @type {HTMLDialogElement|null} */ (this.#doc?.getElementById('item-dialog') ?? null)
    if (!dialog) return
    const asked = ++this.#asked
    const q = await question()
    if (asked !== this.#asked) return
    dialog.replaceChildren(this.#draw(dialog, q))
    if (!dialog.open) dialog.showModal()
    q.field?.focus()
    q.field?.select()
  }

  /** @param {HTMLDialogElement} dialog @param {Question} q @returns {HTMLElement} */
  #draw(dialog, q) {
    const title = this.#element('h3', 'item-dialog__title', q.title)
    if (q.tone) title.classList.add('item-dialog__title--' + q.tone)
    dialog.setAttribute('aria-label', q.title)
    const refusal = this.#element('p', 'item-dialog__refusal')
    refusal.setAttribute('role', 'alert')
    refusal.hidden = true
    const cancel = /** @type {HTMLButtonElement} */ (this.#element('button', 'item-dialog__cancel', 'Cancel'))
    cancel.type = 'button'
    cancel.addEventListener('click', () => dialog.close())
    const buttons = this.#element('div', 'item-dialog__buttons', cancel)
    const form = /** @type {HTMLFormElement} */ (this.#element('form', 'item-dialog__form'))
    if (q.field) form.append(q.expected === undefined ? q.field : this.#confirming(q.field, q.expected))
    form.append(refusal, buttons)

    const { act, verb } = q
    if (act && verb) {
      const submit = /** @type {HTMLButtonElement} */ (this.#element('button', 'item-dialog__submit', verb))
      submit.type = 'submit'
      if (q.tone === 'danger') submit.classList.add('item-dialog__submit--danger')
      const ready = () => q.expected === undefined || q.field?.value === q.expected
      submit.disabled = !ready()
      q.field?.addEventListener('input', () => { submit.disabled = !ready() })
      buttons.append(submit)
      form.addEventListener('submit', (e) => {
        e.preventDefault()
        if (submit.disabled) return
        if (!q.holds) dialog.close()
        else submit.disabled = true
        Promise.resolve().then(act).then(
          () => { if (q.holds && form.isConnected) dialog.close() },
          (err) => {
            submit.disabled = false
            if (!q.holds || !form.isConnected || !dialog.open) return this.#say(RefusalWords.why(err))
            refusal.textContent = RefusalWords.why(err)
            refusal.hidden = false
          })
      })
    } else {
      form.addEventListener('submit', (e) => e.preventDefault())
    }
    return this.#element('div', 'item-dialog__body', title,
      ...(q.says ? [this.#element('p', 'item-dialog__says', ...q.says)] : []), form)
  }

  /** The field that must be typed into to confirm, under what to type.
   *  @param {HTMLInputElement} field @param {string} expected @returns {HTMLElement} */
  #confirming(field, expected) {
    field.autocapitalize = 'off'
    return this.#element('label', 'item-dialog__confirm',
      this.#element('span', '', 'Type ', this.#element('strong', 'item-dialog__expected', expected), ' to confirm'), field)
  }

  /** @param {string} label @param {string} value @param {string} [placeholder] @returns {HTMLInputElement} */
  #field(label, value, placeholder) {
    const field = /** @type {HTMLInputElement} */ (this.#element('input', 'item-dialog__field'))
    field.type = 'text'
    field.name = 'name'
    field.value = value
    field.autocomplete = 'off'
    field.spellcheck = false
    field.setAttribute('aria-label', label)
    if (placeholder) field.placeholder = placeholder
    return field
  }

  /** @param {string} text @returns {HTMLElement} */
  #strong(text) { return this.#element('strong', '', text) }

  /** @param {string} tag @param {string} cls @param {...(Node|string)} children text is added as text @returns {HTMLElement} */
  #element(tag, cls, ...children) {
    const el = /** @type {Document} */ (this.#doc).createElement(tag)
    if (cls) el.className = cls
    el.append(...children)
    return el
  }

  /** Says a refusal in the status bar. @param {string} text */
  #say(text) {
    this.#doc?.dispatchEvent(new CustomEvent('sieve:status-message', { detail: { text, error: true } }))
  }
}
