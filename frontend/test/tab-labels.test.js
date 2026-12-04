// @ts-check
// tab-labels.test.js — the tab of a container takes a new name in place.
import { describe, it, expect, beforeEach } from 'vitest'
import { TabLabels } from '../src/static/shell/tab-labels.js'

/** One tab of the strip as tabbar.html renders it, reduced to what names it.
 *  @param {string} uuid @param {string} name @returns {string} */
const tab = (uuid, name) =>
  `<div data-tab-id="${uuid}" data-ctx-name="${name}"><div><span data-tab-label>${name}</span></div></div>`

describe('TabLabels', () => {
  /** @type {HTMLElement} */ let root

  beforeEach(() => {
    root = document.createElement('div')
    root.innerHTML = `<div id="tabs-area">${tab('chat-1', 'Untitled chat')}${tab('nb-1', 'Ideas')}</div>`
  })

  /** @param {string} uuid @returns {{label: string, ctx: string}} what the tab of uuid shows */
  const shown = (uuid) => {
    const el = /** @type {HTMLElement} */ (root.querySelector(`[data-tab-id="${uuid}"]`))
    return { label: el.querySelector('[data-tab-label]')?.textContent || '', ctx: el.dataset.ctxName || '' }
  }

  it.each([
    ['its own uuid takes the name', 'chat-1', 'Parser errors',
      { label: 'Parser errors', ctx: 'Parser errors' }, { label: 'Ideas', ctx: 'Ideas' }],
    ['another uuid leaves it as it is', 'chat-2', 'Parser errors',
      { label: 'Untitled chat', ctx: 'Untitled chat' }, { label: 'Ideas', ctx: 'Ideas' }],
    ['an empty name leaves it as it is', 'chat-1', '',
      { label: 'Untitled chat', ctx: 'Untitled chat' }, { label: 'Ideas', ctx: 'Ideas' }],
  ])('rename: %s', (_, uuid, name, chat, notebook) => {
    new TabLabels(root).rename(uuid, name)
    expect(shown('chat-1')).toEqual(chat)
    expect(shown('nb-1')).toEqual(notebook)
  })
})
