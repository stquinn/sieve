// @ts-check
// status-bar.test.js — the save state the bar and the Meta panel's dot show.
import { describe, it, expect, beforeEach } from 'vitest'
import { StatusBar } from '../src/static/shell/status-bar.js'

/** The Meta panel as the server renders it: its dot always clean. */
const PANEL = '<span id="meta-dirty-dot" class="bg-tn-green"></span>'

describe('StatusBar save state', () => {
  /** @type {{ uuid: string, onStats: () => () => void }} */ let active

  beforeEach(() => {
    document.body.innerHTML =
      `<div class="status-bar__save"></div><div id="htmx-meta-panel">${PANEL}</div>`
    active = { uuid: 'note-1', onStats: () => () => {} }
    const ws = { get activeTab() { return active }, onActiveTabChanged: () => {} }
    new StatusBar(/** @type {any} */ (ws))
  })

  /** @param {boolean} dirty @param {string} uuid */
  const report = (dirty, uuid) =>
    document.dispatchEvent(new CustomEvent('sieve:meta-dirty', { detail: { dirty, uuid } }))

  /** The server swaps a fresh panel in, as any refetch of it does. */
  const swapPanel = () => {
    const panel = /** @type {HTMLElement} */ (document.getElementById('htmx-meta-panel'))
    panel.innerHTML = PANEL
    document.dispatchEvent(new CustomEvent('htmx:afterSettle', { detail: { target: panel } }))
  }

  /** @returns {{ dot: string, bar: string }} what the dot and the bar say */
  const shown = () => ({
    dot: document.getElementById('meta-dirty-dot')?.classList.contains('bg-tn-red') ? 'unsaved' : 'saved',
    bar: (document.querySelector('.status-bar__save')?.textContent || '').toLowerCase(),
  })

  it.each([
    ['an unsaved edit of the active tab stays unsaved', true, 'note-1', { dot: 'unsaved', bar: 'unsaved' }],
    ['a saved one stays saved', false, 'note-1', { dot: 'saved', bar: 'saved' }],
    ['an unsaved edit of another container is not this panel\'s', true, 'note-2', { dot: 'saved', bar: '' }],
  ])('a refetched Meta panel: %s', (_, dirty, uuid, want) => {
    report(dirty, uuid)
    swapPanel()
    expect(shown()).toEqual(want)
  })
})
