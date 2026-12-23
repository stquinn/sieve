// @ts-check
// container-actions.test.js — what a clicked element declares is done: its container named now
// through the bound workspace, with what came of it shown beside the element or said in the status
// bar, or the dialog that asks opened on what the element is about.
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { ContainerActions } from '../src/static/shell/container-actions.js'

const UUID = '0198c1a0-0000-7000-8000-0000000000c1'

describe('ContainerActions', () => {
  /** @type {any} */ let editor
  /** @type {any} */ let dialogs
  /** @type {ContainerActions} */ let actions
  /** @type {any[]} */ let said
  const hear = (/** @type {any} */ e) => said.push(e.detail)

  beforeEach(() => {
    said = []
    editor = { NameNow: vi.fn(() => Promise.resolve()) }
    dialogs = { rename: vi.fn(), createFolder: vi.fn(), restore: vi.fn(), deleteAsset: vi.fn() }
    actions = new ContainerActions(document, editor, dialogs).attach()
    document.addEventListener('sieve:status-message', hear)
  })

  afterEach(() => {
    actions.detach()
    document.removeEventListener('sieve:status-message', hear)
    document.body.innerHTML = ''
  })

  /** Lets every awaited call settle. */
  const settled = () => new Promise((resolve) => setTimeout(resolve, 0))

  it.each([
    ['rename', `data-uuid="${UUID}" data-name="Trips &amp; plans" data-kind="chat"`, 'rename', [{ id: UUID, name: 'Trips & plans', kind: 'chat' }]],
    ['create-folder', '', 'createFolder', []],
    ['restore', `data-uuid="${UUID}" data-version="3"`, 'restore', [UUID, 3]],
    ['delete-asset', `data-uuid="${UUID}" data-key="café.png"`, 'deleteAsset', [UUID, 'café.png']],
  ])('%s clicked, on the element or in it, opens its dialog on what it declares', (action, data, opens, want) => {
    document.body.innerHTML = `<button data-action="${action}" ${data}><b>Go</b></button>`
    const inside = /** @type {HTMLElement} */ (document.querySelector('b'))
    inside.click()
    expect(dialogs[opens].mock.calls).toEqual([want])
  })

  it('an action it does not know, and a click on what declares none, do nothing', () => {
    document.body.innerHTML = '<button data-action="nonesuch">x</button><button>y</button>'
    for (const button of document.querySelectorAll('button')) button.click()
    for (const spy of [editor.NameNow, ...Object.values(dialogs)]) expect(spy).not.toHaveBeenCalled()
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
    document.body.innerHTML = '<button data-action="name-now" data-uuid="' + UUID + '"></button>'
    const button = /** @type {HTMLElement} */ (document.querySelector('button'))
    button.click()
    await settled()
    expect(editor.NameNow).not.toHaveBeenCalled()
  })
})
