// @ts-check
// save-states.js — SaveStates: whether each document is edited (dirty), as the
// app last said. A document says it (`sieve:document-save-state`) each time it
// changes, so what is held here is replaced by each saying and never worked
// out from a sequence of them. No other container is ever edited.

import { InvalidationService } from './invalidation-service.js'
import { DocumentSaveState } from '../generated/bindings/events/index.js'

export class SaveStates {
  /** @type {Map<string, boolean>} uuid → whether a save is owed the container, for every container the editor has named */
  #edited = new Map()
  /** @type {Set<(uuid: string) => void>} */
  #listeners = new Set()

  /** @param {EventTarget} [target]  where the workspace's events are published; `document` in the app */
  constructor(target = document) {
    target.addEventListener(InvalidationService.domName(DocumentSaveState), (e) => {
      const detail = /** @type {CustomEvent} */ (e).detail
      if (detail?.uuid) this.#set(String(detail.uuid), detail.dirty === true)
    })
    target.addEventListener('sieve:container-deleted', (e) => {
      const uuid = /** @type {CustomEvent} */ (e).detail?.uuid
      if (uuid && this.#edited.delete(uuid)) this.#notify(uuid)
    })
    // What was said before the page listened may no longer hold. The app names
    // every edited container again once it does, so nothing said is nothing
    // edited.
    target.addEventListener(InvalidationService.CONTAINERS_RESYNC, () => {
      const uuids = [...this.#edited.keys()]
      this.#edited.clear()
      for (const uuid of uuids) this.#notify(uuid)
    })
  }

  /**
   * Whether a save is owed container uuid: undefined when the editor has not said.
   * @param {string} uuid
   * @returns {boolean|undefined}
   */
  edited(uuid) { return this.#edited.get(uuid) }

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
