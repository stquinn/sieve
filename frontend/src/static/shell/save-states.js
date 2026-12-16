// @ts-check
// save-states.js — SaveStates: whether each document is edited (dirty), as the
// app last said. A document says it (`document:save-state`) each time it
// changes, so what is held here is replaced by each saying and never worked
// out from a sequence of them. No other container is ever edited.

import * as AppEvent from '../generated/bindings/events/index.js'

export class SaveStates {
  /** @type {Map<string, boolean>} uuid → whether a save is owed the container, for every container the editor has named */
  #edited = new Map()
  /** @type {Set<(uuid: string) => void>} */
  #listeners = new Set()

  /** @param {Pick<import('./desktop-bridge.js').DesktopBridge, 'on'>} events what the desktop app tells the page */
  constructor(events) {
    events.on(AppEvent.DocumentSaveState, (said) => {
      if (said?.uuid) this.#set(String(said.uuid), said.dirty === true)
    })
    events.on(AppEvent.ContainerDeleted, (deleted) => {
      const uuid = deleted?.uuid
      if (uuid && this.#edited.delete(uuid)) this.#notify(uuid)
    })
  }

  /**
   * Whether a save is owed container uuid: true while a lens over it holds an
   * edit it has not handed over (`held`), else what the app last said, and
   * undefined when it has said nothing.
   * @param {string} uuid
   * @param {boolean} [held] whether a lens over the container holds an edit
   * @returns {boolean|undefined}
   */
  edited(uuid, held = false) { return held ? true : this.#edited.get(uuid) }

  /**
   * Forgets everything the app said: what was said before the page listens may
   * no longer hold, and once it listens the app names every edited container
   * again.
   */
  forgetAll() {
    const uuids = [...this.#edited.keys()]
    this.#edited.clear()
    for (const uuid of uuids) this.#notify(uuid)
  }

  /**
   * Registers a listener called with the uuid of each container whose answer
   * here may have changed.
   * @param {(uuid: string) => void} fn
   * @returns {() => void} unsubscribe
   */
  onChanged(fn) {
    this.#listeners.add(fn)
    return () => { this.#listeners.delete(fn) }
  }

  /** @param {string} uuid @param {boolean} edited */
  #set(uuid, edited) {
    if (this.#edited.get(uuid) === edited) return
    this.#edited.set(uuid, edited)
    this.#notify(uuid)
  }

  /** @param {string} uuid */
  #notify(uuid) {
    for (const fn of this.#listeners) {
      try { fn(uuid) } catch (e) { console.error('[save-states] listener threw', e) }
    }
  }
}
