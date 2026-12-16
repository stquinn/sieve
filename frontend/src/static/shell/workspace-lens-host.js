// @ts-check
// WorkspaceLensHost — the workspace's LensHost (contract/lens-host.js): the
// services every lens the workspace mounts, and every renderer those lenses
// draw, is handed, each over the workspace or the bound desktop.

import { MenuCommands } from './menu-commands.js'
import { MenuVerb, Topic } from './service-context.js'

/** @typedef {import('../contract/lens-host.js').RedrawListener} RedrawListener */
/** @typedef {import('../contract/lens-host.js').PickedFile} PickedFile */

/**
 * What the host asks of the workspace.
 * @typedef {object} LensHostWorkspace
 * @property {(address: string, seek?: string) => Promise<boolean>} openAddress
 * @property {{open: () => unknown}|null} askPanel
 */

/** @typedef {Pick<import('./service-context.js').DesktopBindings, 'PickFile'|'RevealAsset'|'ExportAsset'>} LensHostDesktop */

/**
 * The workspace's look, which changes when a setting does (the theme is one).
 * @implements {import('../contract/lens-host.js').LookService}
 */
class WorkspaceLook {
  /** The topics whose invalidation makes what was drawn from the look stale. */
  static #REDRAW_TOPICS = Object.freeze([Topic.TopicSettings])

  /** @type {Set<RedrawListener>} */ #listeners = new Set()
  /** @type {number} */ #version = 0

  /** @param {EventTarget|null} invalidations where the invalidation of a topic
   *   is published as `sieve:invalidate-{topic}` (InvalidationService); none
   *   means the look never changes */
  constructor(invalidations) {
    if (!invalidations) return
    for (const topic of WorkspaceLook.#REDRAW_TOPICS) {
      invalidations.addEventListener('sieve:invalidate-' + topic, () => this.#redraw())
    }
  }

  /** @returns {number} */
  getVersion() { return this.#version }

  /** @param {RedrawListener} listener */
  subscribe(listener) { this.#listeners.add(listener) }

  /** @param {RedrawListener} listener */
  unsubscribe(listener) { this.#listeners.delete(listener) }

  /** A new look: its version moves before any listener is told, so each reads it. */
  #redraw() {
    this.#version++
    for (const listener of [...this.#listeners]) listener.onRedraw()
  }
}

/** @implements {import('../contract/lens-host.js').LensHost} */
export class WorkspaceLensHost {
  /** @type {LensHostWorkspace} */ #workspace
  /** @type {LensHostDesktop} */ #desktop
  /** @type {Readonly<import('../contract/lens-host.js').DesktopService>} */ #desktopService
  /** @type {WorkspaceLook} */ #look
  /** @type {Readonly<import('../contract/lens-host.js').AskService>} */ #ask
  /** @type {Readonly<import('../contract/lens-host.js').HelpService>} */ #help

  /**
   * @param {LensHostWorkspace} workspace
   * @param {LensHostDesktop} desktop the bound desktop
   * @param {EventTarget|null} invalidations where the invalidation of a topic is
   *   published (InvalidationService); none means the look never changes
   */
  constructor(workspace, desktop, invalidations) {
    this.#workspace = workspace
    this.#desktop = desktop
    this.#desktopService = Object.freeze({
      open: (/** @type {string} */ address, /** @type {string|undefined} */ seek) => { if (address) this.#workspace.openAddress(address, seek) },
      reveal: (/** @type {string} */ address) => {
        if (address) this.#desktop.RevealAsset(address).catch((err) => console.warn('[lens-host] the file reveals nothing:', address, err))
      },
      export: (/** @type {string} */ address) => {
        if (address) this.#desktop.ExportAsset(address).catch((err) => console.warn('[lens-host] the file exports nothing:', address, err))
      },
      pickFile: () => this.#pickFile(),
    })
    this.#look = new WorkspaceLook(invalidations)
    this.#ask = Object.freeze({ open: () => { this.#workspace.askPanel?.open() } })
    this.#help = Object.freeze({ show: () => { MenuCommands.showDialog(MenuVerb.MenuShortcuts) } })
  }

  get desktop() { return this.#desktopService }

  get look() { return this.#look }

  get ask() { return this.#ask }

  get help() { return this.#help }

  /**
   * The file the person picks in the desktop's own chooser, read by Go. A file
   * Go refuses (unreadable, or over the attachment ceiling) is answered as none,
   * and the person is told why.
   * @returns {Promise<PickedFile|null>}
   */
  #pickFile() {
    return Promise.resolve(this.#desktop.PickFile()).then(
      (picked) => /** @type {PickedFile|null} */ (picked || null),
      (err) => {
        console.warn('[lens-host] no file was picked', err)
        if (typeof window !== 'undefined') window.alert(String((err && err.message) || err))
        return null
      })
  }
}
