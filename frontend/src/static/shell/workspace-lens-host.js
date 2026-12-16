// @ts-check
// WorkspaceLensHost — the workspace's LensHost (contract/lens-host.js): what
// every lens the workspace mounts, and every renderer those lenses draw, is
// handed to ask the workspace for what is the workspace's to do, and to hear
// that what it drew from the look is stale.

import { MenuCommands } from './menu-commands.js'
import { MenuVerb, Topic } from './service-context.js'

/**
 * What the host asks of the workspace.
 * @typedef {object} LensHostWorkspace
 * @property {(address: string, seek?: string) => Promise<boolean>} openAddress
 * @property {(address: string) => Promise<boolean>} revealFile
 * @property {(address: string) => Promise<boolean>} exportFile
 * @property {{enabled: boolean, toggle: () => unknown}} spell
 * @property {() => void} openWebClipDialog
 * @property {() => void} beginFileAttach
 * @property {{open: () => unknown, explainActive: () => unknown}|null} askPanel
 */

/** @implements {import('../contract/lens-host.js').LensHost} */
export class WorkspaceLensHost {
  /** The topics whose invalidation makes what was drawn from the look stale:
   *  the theme is a setting. */
  static #REDRAW_TOPICS = Object.freeze([Topic.TopicSettings])

  /** @type {LensHostWorkspace} */ #workspace
  /** @type {Set<import('../contract/lens-host.js').RedrawListener>} */ #listeners = new Set()
  /** @type {number} */ #look = 0

  /**
   * @param {LensHostWorkspace} workspace
   * @param {EventTarget|null} invalidations where the invalidation of a topic is
   *   published as `sieve:invalidate-{topic}` (InvalidationService); none means
   *   the look never changes
   */
  constructor(workspace, invalidations) {
    this.#workspace = workspace
    if (invalidations) {
      for (const topic of WorkspaceLensHost.#REDRAW_TOPICS) {
        invalidations.addEventListener('sieve:invalidate-' + topic, () => this.#redraw())
      }
    }
  }

  /** @param {string} address @param {string} [seek] */
  requestOpen(address, seek) {
    if (address) this.#workspace.openAddress(address, seek)
  }

  /** @param {string} address */
  requestReveal(address) { this.#workspace.revealFile(address) }

  /** @param {string} address */
  requestExport(address) { this.#workspace.exportFile(address) }

  /** @returns {boolean} */
  getSpelling() { return !!this.#workspace.spell.enabled }

  requestToggleSpelling() { this.#workspace.spell.toggle() }

  requestWebClip() { this.#workspace.openWebClipDialog() }

  requestAttach() { this.#workspace.beginFileAttach() }

  requestExplain() { this.#workspace.askPanel?.explainActive() }

  requestAsk() { this.#workspace.askPanel?.open() }

  requestHelp() { MenuCommands.showDialog(MenuVerb.MenuShortcuts) }

  /** @returns {number} */
  getLookVersion() { return this.#look }

  /** @param {import('../contract/lens-host.js').RedrawListener} listener */
  subscribeRedraw(listener) { this.#listeners.add(listener) }

  /** @param {import('../contract/lens-host.js').RedrawListener} listener */
  unsubscribeRedraw(listener) { this.#listeners.delete(listener) }

  /** A new look: its version moves before any listener is told, so each reads it. */
  #redraw() {
    this.#look++
    for (const listener of [...this.#listeners]) listener.onRedraw()
  }
}
