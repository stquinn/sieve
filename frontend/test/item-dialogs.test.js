// @ts-check
// item-dialogs.test.js — what each dialog asks, what it calls once answered, and where a refusal
// is said.
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { ItemDialogs } from '../src/static/shell/item-dialogs.js'
import { Deletion } from '../src/static/generated/bindings/sieve/sieve/notebook/models.js'
import { Refusal } from '../src/static/generated/bindings/sieve/sieve/domain/models.js'
import { deferred, fakeServices, goError, goRefusal, settle } from './helpers/service-rig.js'

/** @typedef {import('../src/static/shell/item-dialogs.js').ItemKind} ItemKind */

describe('ItemDialogs', () => {
  /** @type {any} */ let services
  /** @type {any} */ let tabs
  /** @type {any} */ let dialog
  /** @type {ItemDialogs} */ let dialogs
  /** @type {any[]} */ let said
  const hear = (/** @type {any} */ e) => said.push(e.detail)

  beforeEach(() => {
    said = []
    document.body.innerHTML = '<dialog id="item-dialog"></dialog>'
    dialog = document.getElementById('item-dialog')
    dialog.showModal = vi.fn(() => { dialog.open = true })
    dialog.close = vi.fn(() => { dialog.open = false })
    services = fakeServices()
    services.library.FolderContents.mockResolvedValue({ notes: 0, folders: 0 })
    services.notebooks.Deletion.mockResolvedValue(Deletion.DeleteReturns)
    tabs = { restore: vi.fn(() => Promise.resolve()) }
    dialogs = new ItemDialogs(document, services, tabs)
    document.addEventListener('sieve:status-message', hear)
  })

  afterEach(() => {
    document.removeEventListener('sieve:status-message', hear)
    document.body.innerHTML = ''
  })

  const title = () => dialog.querySelector('h3').textContent
  const says = () => dialog.querySelector('.item-dialog__says')?.textContent
  const field = () => /** @type {HTMLInputElement|null} */ (dialog.querySelector('input'))
  const buttons = () => [...dialog.querySelectorAll('button')].map((b) => b.textContent)
  const submit = () => /** @type {HTMLButtonElement} */ (dialog.querySelector('button[type="submit"]'))
  const press = async () => { submit().click(); await settle() }
  const type = (/** @type {string} */ text) => {
    const input = /** @type {HTMLInputElement} */ (field())
    input.value = text
    input.dispatchEvent(new Event('input', { bubbles: true }))
  }
  const item = (/** @type {ItemKind} */ kind) => ({ id: 'x1', name: 'Ideas <b>', kind })

  it.each(/** @type {Array<[ItemKind, string, string, string, string]>} */ ([
    ['note', 'Rename Note', '', 'workspace', 'Rename'],
    ['folder', 'Rename Folder', '', 'library', 'RenameFolder'],
    ['notebook', 'Rename Notebook', "Empty: the tablet's title, until the AI names it", 'workspace', 'Rename'],
    ['chat', 'Rename Chat', "Empty: its first question's words, until the AI names it", 'workspace', 'Rename'],
  ]))('a %s is renamed by its owner, its name offered to type over', async (kind, heading, placeholder, service, verb) => {
    await dialogs.rename(item(kind))
    const input = /** @type {HTMLInputElement} */ (field())
    expect([title(), input.value, input.placeholder, buttons()]).toEqual([heading, 'Ideas <b>', placeholder, ['Cancel', 'Rename']])
    expect([document.activeElement === input, input.selectionStart, input.selectionEnd]).toEqual([true, 0, 9])
    type('')
    await press()
    expect(services[service][verb].mock.calls).toEqual([['x1', '']])
    expect([dialog.open, said]).toEqual([false, []])
  })

  it('a folder is made by the name typed', async () => {
    await dialogs.createFolder()
    expect([title(), field()?.placeholder]).toEqual(['Create New Folder', 'Folder Name'])
    type('Fresh')
    await press()
    expect(services.library.NewFolder.mock.calls).toEqual([['Fresh']])
  })

  it('a version is restored through the workspace', async () => {
    await dialogs.restore('x1', 3)
    expect([title(), says()]).toEqual(['Restore Version',
      'Are you sure you want to restore version 3?Any unsaved changes in the current document will be lost.'])
    await press()
    expect(tabs.restore.mock.calls).toEqual([['x1', 3]])
  })

  it.each(/** @type {Array<[string, ItemKind, () => void, string, string, string]>} */ ([
    ['a note', 'note', () => {}, 'Delete Note', 'Are you sure you want to delete Ideas <b>? This cannot be undone.', 'Delete'],
    ['a chat', 'chat', () => {}, 'Delete Chat', 'This deletes Ideas <b>: every question and answer in it, and the files it keeps. This cannot be undone.', 'Delete'],
    ['a notebook that may come back', 'notebook', () => {}, 'Delete Notebook', 'it comes back at the next sync.', 'Delete'],
    ['the last copy of a notebook', 'notebook', () => services.notebooks.Deletion.mockResolvedValue(Deletion.DeleteLast), 'Delete Notebook',
      'this copy is the last one and cannot be recovered.', 'Delete'],
    ['an empty folder', 'folder', () => {}, 'Delete Folder', 'Are you sure you want to delete Ideas <b>? It is empty. This cannot be undone.', 'Delete'],
  ]))('%s is deleted once asked, in its own words', async (_name, kind, given, heading, words, verb) => {
    given()
    await dialogs.delete(item(kind))
    expect([title(), field(), buttons()]).toEqual([heading, null, ['Cancel', verb]])
    expect(says()).toContain(words)
    await press()
    expect((kind === 'folder' ? services.library.DeleteFolder : services.workspace.Delete).mock.calls).toEqual([['x1']])
    expect(dialog.open).toBe(false)
  })

  it.each([
    [{ notes: 1, folders: 0 }, 'also deletes 1 note inside it'],
    [{ notes: 0, folders: 1 }, 'also deletes 1 sub-folder inside it'],
    [{ notes: 3, folders: 2 }, 'also deletes 3 notes and 2 sub-folders inside it'],
  ])('a folder holding %o says so and is deleted only once its name is typed exactly', async (contents, words) => {
    services.library.FolderContents.mockResolvedValue(contents)
    await dialogs.delete(item('folder'))
    expect(says()).toContain(words)
    expect([submit().textContent, submit().disabled, document.activeElement === field()]).toEqual(['Delete everything', true, true])
    type('ideas <b>')
    dialog.querySelector('form').dispatchEvent(new Event('submit', { cancelable: true }))
    await settle()
    expect([submit().disabled, dialog.open, services.library.DeleteFolder.mock.calls.length]).toEqual([true, true, 0])
    type('Ideas <b>')
    await press()
    expect(services.library.DeleteFolder.mock.calls).toEqual([['x1']])
  })

  it('a notebook its tablet still offers says so and offers no Delete', async () => {
    services.notebooks.Deletion.mockResolvedValue(Deletion.DeleteRefused)
    await dialogs.delete(item('notebook'))
    expect([says(), buttons()]).toEqual(['The tablet still has this notebook. Delete it there, or stop sharing it, first.', ['Cancel']])
  })

  it.each(/** @type {Array<[ItemKind, string, string]>} */ ([
    ['folder', 'library', 'FolderContents'],
    ['notebook', 'notebooks', 'Deletion'],
  ]))('a %s whose delete Go cannot weigh says why and offers no Delete', async (kind, service, read) => {
    services[service][read].mockRejectedValue(goError('no such page'))
    await dialogs.delete(item(kind))
    expect([says(), buttons(), dialog.open]).toEqual(['no such page', ['Cancel'], true])
    dialog.querySelector('button').click()
    expect(dialog.open).toBe(false)
  })

  it.each([
    ['a blank name', goRefusal(Refusal.RefusalBlankName), 'A name cannot be blank.'],
    ['a long name', goRefusal(Refusal.RefusalNameTooLong), 'That name is too long for a notebook.'],
    ['a diary', goRefusal(Refusal.RefusalNamedByTablet), 'This notebook is named on its tablet.'],
    ['a fault', goError('disk full'), 'disk full'],
  ])('a call that fails for %s says why in the status bar, its dialog closed', async (_, err, text) => {
    services.workspace.Rename.mockRejectedValue(err)
    await dialogs.rename(item('notebook'))
    await press()
    expect([dialog.open, said]).toEqual([false, [{ text, error: true }]])
  })

  it('an asset\'s dialog stays until it is deleted, saying why it was refused, and may be tried again', async () => {
    const why = 'Used in this document — delete the block that holds it first'
    services.editor.DeleteAsset.mockRejectedValueOnce(goRefusal(Refusal.RefusalAssetInUse))
    await dialogs.deleteAsset('x1', 'café.png')
    expect([title(), says()]).toEqual(['Delete Asset', 'Delete café.png? This cannot be undone.'])
    await press()
    const refusal = dialog.querySelector('[role="alert"]')
    expect([dialog.open, refusal.hidden, refusal.textContent, submit().disabled, said]).toEqual([true, false, why, false, []])
    await press()
    expect(services.editor.DeleteAsset.mock.calls).toEqual([['x1', 'café.png'], ['x1', 'café.png']])
    expect(dialog.open).toBe(false)
  })

  it('a question answered late does not replace one asked since', async () => {
    const slow = deferred()
    services.library.FolderContents.mockReturnValue(slow.promise)
    const late = dialogs.delete(item('folder'))
    await dialogs.createFolder()
    slow.resolve({ notes: 1, folders: 0 })
    await late
    expect([title(), dialog.showModal.mock.calls.length]).toEqual(['Create New Folder', 1])
  })

  it('a page without the dialog shows nothing', async () => {
    document.body.innerHTML = ''
    await expect(dialogs.createFolder()).resolves.toBeUndefined()
    await expect(new ItemDialogs(null, services, tabs).delete(item('note'))).resolves.toBeUndefined()
  })
})
