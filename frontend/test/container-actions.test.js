// @ts-check
// container-actions.test.js — what a dialog's form or a menu item Go rendered declares done to a
// container is done through the bound workspace: renamed, deleted after its tab is closed, named now,
// or restored to a version through the workspace, with what came of it shown beside the element or
// said in the status bar.
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { ContainerActions } from '../src/static/shell/container-actions.js'

const UUID = '0198c1a0-0000-7000-8000-0000000000c1'

describe('ContainerActions', () => {
  /** @type {string[]} */ let order
  /** @type {any} */ let editor
  /** @type {any} */ let tabs
  /** @type {ContainerActions} */ let actions
  /** @type {any[]} */ let said
  const hear = (/** @type {any} */ e) => said.push(e.detail)

  beforeEach(() => {
    order = []
    said = []
    editor = {
      Rename: vi.fn((uuid, name) => { order.push('rename ' + uuid + ' ' + name); return Promise.resolve({}) }),
      Delete: vi.fn((uuid) => { order.push('delete ' + uuid); return Promise.resolve() }),
      NameNow: vi.fn((uuid) => { order.push('name now ' + uuid); return Promise.resolve() }),
    }
    tabs = {
      closeIfOpen: vi.fn((uuid) => { order.push('close ' + uuid); return Promise.resolve() }),
      restore: vi.fn((uuid, version) => { order.push('restore ' + uuid + ' ' + version); return Promise.resolve() }),
    }
    actions = new ContainerActions(document, editor, tabs).attach()
    document.addEventListener('sieve:status-message', hear)
  })

  afterEach(() => {
    actions.detach()
    document.removeEventListener('sieve:status-message', hear)
    document.body.innerHTML = ''
  })

  /** Renders a dialog, open, holding form, and submits the form.
   *  @param {string} form @returns {{dialog: HTMLDialogElement, submitted: Event}} */
  function submit(form) {
    document.body.innerHTML = '<dialog open>' + form + '</dialog>'
    const dialog = /** @type {HTMLDialogElement} */ (document.querySelector('dialog'))
    dialog.close = vi.fn()
    const submitted = new Event('submit', { bubbles: true, cancelable: true })
    const rendered = /** @type {HTMLFormElement} */ (document.querySelector('form'))
    rendered.dispatchEvent(submitted)
    return { dialog, submitted }
  }

  /** Lets every awaited call settle. */
  const settled = () => new Promise((resolve) => setTimeout(resolve, 0))

  it.each([
    ['rename', `<form data-action="rename" data-uuid="${UUID}"><input name="name" value="  Trips  "></form>`, ['rename ' + UUID + '   Trips  ']],
    ['rename to blank', `<form data-action="rename" data-uuid="${UUID}"><input name="name" value=""></form>`, ['rename ' + UUID + ' ']],
    ['delete', `<form data-action="delete" data-uuid="${UUID}"></form>`, ['close ' + UUID, 'delete ' + UUID]],
    ['restore', `<form data-action="restore" data-uuid="${UUID}" data-version="3"></form>`, ['restore ' + UUID + ' 3']],
  ])('a %s form submitted closes its dialog and asks the editor, posting nothing', async (_name, form, want) => {
    const { dialog, submitted } = submit(form)
    await settled()
    expect(submitted.defaultPrevented).toBe(true)
    expect(dialog.close).toHaveBeenCalled()
    expect(order).toEqual(want)
    expect(said).toEqual([])
  })

  it('a delete asks nothing of the editor once closing the tab fails, and says why', async () => {
    tabs.closeIfOpen.mockImplementation(() => Promise.reject(new Error('the strip could not be fetched')))
    submit(`<form data-action="delete" data-uuid="${UUID}"></form>`)
    await settled()
    expect(editor.Delete).not.toHaveBeenCalled()
    expect(said).toEqual([{ text: 'the strip could not be fetched', error: true }])
  })

  it.each([
    ['rename', 'Rename', `<form data-action="rename" data-uuid="${UUID}"><input name="name" value="x"></form>`],
    ['delete', 'Delete', `<form data-action="delete" data-uuid="${UUID}"></form>`],
    ['restore', 'restore', `<form data-action="restore" data-uuid="${UUID}" data-version="3"></form>`],
  ])('a %s Go refuses is said in the status bar in its words', async (_verb, method, form) => {
    const refused = () => Promise.reject(new Error('container: uuid names no container'))
    if (method in editor) editor[method].mockImplementation(refused)
    else tabs[method].mockImplementation(refused)
    submit(form)
    await settled()
    expect(said).toEqual([{ text: 'container: uuid names no container', error: true }])
  })

  it('a form that declares nothing, as another kind\'s htmx form, is left alone', async () => {
    const { submitted } = submit(`<form hx-patch="/api/note/${UUID}"><input name="name" value="x"></form>`)
    await settled()
    expect(submitted.defaultPrevented).toBe(false)
    expect(order).toEqual([])
  })

  it.each([
    ['named', () => Promise.resolve(), 'Naming…'],
    ['refused in words', () => Promise.reject(new Error('This chat has no answer to name it from yet.')), 'This chat has no answer to name it from yet.'],
    ['refused with no words', () => Promise.reject(new Error('')), 'Could not name this chat'],
  ])('name-now clicked shows what came of it beside itself: %s', async (_name, answer, shown) => {
    editor.NameNow.mockImplementation(answer)
    document.body.innerHTML = '<div><button data-action="name-now" data-uuid="' + UUID + '" data-failure="Could not name this chat">Name now</button>' +
      '<span data-action-status></span></div>'
    const button = /** @type {HTMLElement} */ (document.querySelector('button'))
    button.click()
    await settled()
    expect(editor.NameNow.mock.calls).toEqual([[UUID]])
    expect(document.querySelector('[data-action-status]')?.textContent).toBe(shown)
    expect(said).toEqual([])
  })

  it.each([
    ['named', () => Promise.resolve(), { text: 'Naming Trips…', error: false }],
    ['refused', () => Promise.reject(new Error('No AI is configured in Settings, so nothing can name this chat.')),
      { text: 'No AI is configured in Settings, so nothing can name this chat.', error: true }],
  ])('name-now clicked on an item that stops its click, with nothing beside it, says what came of it in the status bar: %s',
    async (_name, answer, want) => {
      editor.NameNow.mockImplementation(answer)
      document.body.innerHTML = '<div class="ctx-menu"><button data-action="name-now" data-uuid="' + UUID + '" data-name="Trips">Name now</button></div>'
      const button = /** @type {HTMLElement} */ (document.querySelector('button'))
      button.addEventListener('click', (e) => { e.stopPropagation(); button.remove() })
      button.click()
      await settled()
      expect(editor.NameNow.mock.calls).toEqual([[UUID]])
      expect(said).toEqual([want])
    })

  it('once detached, nothing declared is done', async () => {
    actions.detach()
    const { submitted } = submit(`<form data-action="delete" data-uuid="${UUID}"></form>`)
    document.body.insertAdjacentHTML('beforeend', '<button data-action="name-now" data-uuid="' + UUID + '"></button>')
    const button = /** @type {HTMLElement} */ (document.querySelector('button'))
    button.click()
    await settled()
    expect(submitted.defaultPrevented).toBe(false)
    expect(order).toEqual([])
  })
})
