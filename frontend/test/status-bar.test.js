// @ts-check
// status-bar.test.js — the save state the bar and the Meta panel's dot show.
import { describe, it, expect, beforeEach, vi } from 'vitest'
import { StatusBar } from '../src/static/shell/status-bar.js'
import { SaveStates } from '../src/static/shell/save-states.js'
import { InvalidationService } from '../src/static/shell/invalidation-service.js'
import { ContainerChange } from '../src/static/shell/service-context.js'

vi.mock('@wailsio/runtime', async () => (await import('./helpers/service-rig.js')).fakeWailsRuntime())

/** The Meta panel as the server renders it: its dot always clean. */
const PANEL = '<span id="meta-dirty-dot" class="bg-tn-green"></span>'

describe('StatusBar save state', () => {
  /** The active tab: whether its lens holds an edit, and who hears that change. */
  let held = false
  /** @type {Array<() => void>} */ let heldListeners = []
  const active = {
    uuid: 'note-1',
    onStats: () => () => {},
    get holdsEdits() { return held },
    /** @param {() => void} fn */
    onHeldEdits: (fn) => { heldListeners.push(fn); return () => {} },
  }

  beforeEach(() => {
    document.body.innerHTML =
      `<div class="status-bar__save"></div><div id="htmx-meta-panel">${PANEL}</div>`
    held = false
    heldListeners = []
    const ws = { get activeTab() { return active }, onActiveTabChanged: () => {} }
    // A target of its own: `document` outlives a test, and so would a listener on it.
    const wire = new EventTarget()
    tell = (uuid, edited, change = ContainerChange.ChangeState) =>
      wire.dispatchEvent(new CustomEvent('sieve:container-updated', { detail: { uuid, kind: 'note', name: '', change, edited } }))
    resync = () => wire.dispatchEvent(new CustomEvent(InvalidationService.CONTAINERS_RESYNC))
    new StatusBar(/** @type {any} */ (ws), new SaveStates(wire))
  })

  /** The app tells whether container uuid is edited.
   *  @type {(uuid: string, edited: boolean, change?: string) => void} */
  let tell
  /** The page listens again, and is told everything anew. @type {() => void} */
  let resync

  /** The active tab's lens takes or hands over an edit. @param {boolean} holds */
  const hold = (holds) => {
    held = holds
    for (const fn of heldListeners) fn()
  }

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
  ])('a refetched Meta panel: %s', (_, edited, uuid, want) => {
    tell(uuid, edited)
    swapPanel()
    expect(shown()).toEqual(want)
  })

  it('shows what the last update said, whatever the update was sent for', () => {
    tell('note-1', true, ContainerChange.ChangeContent)
    expect(shown()).toEqual({ dot: 'unsaved', bar: 'unsaved' })
    // A rename while edited says edited still; a rename after the save says saved.
    tell('note-1', true, ContainerChange.ChangeMeta)
    expect(shown()).toEqual({ dot: 'unsaved', bar: 'unsaved' })
    tell('note-1', false, ContainerChange.ChangeMeta)
    expect(shown()).toEqual({ dot: 'saved', bar: 'saved' })
  })

  it('shows unsaved while the lens holds an edit the wire has not heard of, and the wire\'s word once it is handed over', () => {
    tell('note-1', false)
    hold(true)
    expect(shown()).toEqual({ dot: 'unsaved', bar: 'unsaved' })
    // The edit came to nothing: nothing reached the container, so no update follows.
    hold(false)
    expect(shown()).toEqual({ dot: 'saved', bar: 'saved' })
  })

  it('forgets what the app said when the page listens again, and takes the word that follows', () => {
    tell('note-1', true)
    resync()
    expect(shown().bar).toBe('')
    tell('note-1', true, ContainerChange.ChangeContent)
    expect(shown()).toEqual({ dot: 'unsaved', bar: 'unsaved' })
  })
})
