// @ts-check
// status-bar.test.js — the save state the bar shows, and the block last hovered.
import { describe, it, expect, beforeEach, vi } from 'vitest'
import { StatusBar } from '../src/static/shell/status-bar.js'
import { SaveStates } from '../src/static/shell/save-states.js'
import { FakeEvents } from './helpers/service-rig.js'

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
    document.body.innerHTML = '<div class="status-bar__save"></div>'
    held = false
    heldListeners = []
    switched = []
    const ws = { get activeTab() { return active }, onActiveTabChanged: (/** @type {(tab: any) => void} */ fn) => { switched.push(fn) } }
    const events = new FakeEvents()
    const states = new SaveStates(events)
    tell = (uuid, edited) => events.emit('document:save-state', { uuid, dirty: edited })
    resync = () => states.forgetAll()
    deleted = (uuid) => events.emit('container:deleted', { uuid, kind: 'note' })
    new StatusBar(/** @type {any} */ (ws), states)
  })

  /** The editor tells whether container uuid is edited.
   *  @type {(uuid: string, edited: boolean) => void} */
  let tell
  /** The page listens again, and is told everything anew. @type {() => void} */
  let resync
  /** The app tells that container uuid is gone. @type {(uuid: string) => void} */
  let deleted
  /** @type {Array<(tab: any) => void>} who hears the active tab change */ let switched = []

  /** The active tab's lens takes or hands over an edit. @param {boolean} holds */
  const hold = (holds) => {
    held = holds
    for (const fn of heldListeners) fn()
  }

  const shown = () => (document.querySelector('.status-bar__save')?.textContent || '').toLowerCase()

  it('says nothing of another container\'s edit', () => {
    tell('note-2', true)
    expect(shown()).toBe('')
  })

  it('shows what the editor said last', () => {
    tell('note-1', true)
    expect(shown()).toBe('unsaved')
    tell('note-1', false)
    expect(shown()).toBe('saved')
  })

  it('shows unsaved while the lens holds an edit the wire has not heard of, and the wire\'s word once it is handed over', () => {
    tell('note-1', false)
    hold(true)
    expect(shown()).toBe('unsaved')
    // The edit came to nothing: nothing reached the container, so no update follows.
    hold(false)
    expect(shown()).toBe('saved')
  })

  it('forgets what the app said when the page listens again, and takes the word that follows', () => {
    tell('note-1', true)
    resync()
    expect(shown()).toBe('')
    tell('note-1', true)
    expect(shown()).toBe('unsaved')
  })

  it('forgets what the app said of a container it tells is gone', () => {
    tell('note-1', true)
    deleted('note-1')
    expect(shown()).toBe('')
  })

  it('shows no save state once no tab is shown', () => {
    tell('note-1', true)
    switched.forEach((fn) => fn(null))
    expect(shown()).toBe('')
  })
})

describe('StatusBar hovered block', () => {
  /** @type {Array<(tab: any) => void>} */ let switched = []
  const tab = (/** @type {string} */ uuid) => ({ uuid, onStats: () => () => {}, holdsEdits: false, onHeldEdits: () => () => {} })

  beforeEach(() => {
    document.body.innerHTML = '<div class="status-bar__blockid"></div>'
    switched = []
    const ws = { activeTab: tab('note-1'), onActiveTabChanged: (/** @type {(tab: any) => void} */ fn) => { switched.push(fn) } }
    new StatusBar(/** @type {any} */ (ws), new SaveStates(new FakeEvents()))
  })

  const slot = () => /** @type {HTMLElement} */ (document.querySelector('.status-bar__blockid'))
  const hover = (/** @type {any} */ detail) => document.dispatchEvent(new CustomEvent('editor:blockhover', { detail }))

  it.each([
    ['the pointer leaving the block keeps it, to be clicked', () => hover(null), 'prose·b-1 ⧉'],
    ['another tab shown clears it: the block is the last tab\'s', () => switched.forEach((fn) => fn(tab('note-2'))), ''],
    ['no tab shown clears it', () => switched.forEach((fn) => fn(null)), ''],
  ])('shows the block last hovered: %s', (_name, act, want) => {
    hover({ id: 'b-1', kind: 'prose' })
    expect(slot().textContent).toBe('prose·b-1 ⧉')
    act()
    expect(slot().textContent).toBe(want)
  })
})
