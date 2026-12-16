// @ts-check
// WorkspaceLensHost — the workspace's LensHost (contract/lens-host.js): the
// services every lens the workspace mounts, and every renderer those lenses
// draw, is handed: the bound desktop and editor themselves, and services over
// the workspace.

import { MenuCommands } from './menu-commands.js'
import { MenuVerb, Topic } from './service-context.js'
import { InvalidationService } from './invalidation-service.js'

/** @typedef {import('../contract/lens-host.js').RedrawListener} RedrawListener */

/**
 * What the host asks of the workspace.
 * @typedef {object} LensHostWorkspace
 * @property {(address: string, seek?: string) => Promise<boolean>} openAddress
 * @property {{open: () => unknown}|null} askPanel
 */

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
      invalidations.addEventListener(InvalidationService.invalidationName(topic), () => this.#redraw())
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
  /** @type {import('../contract/lens-host.js').DesktopService} */ #desktop
  /** @type {import('../contract/lens-host.js').EditorService} */ #editor
  /** @type {Readonly<import('../contract/lens-host.js').TabsService>} */ #tabs
  /** @type {WorkspaceLook} */ #look
  /** @type {Readonly<import('../contract/lens-host.js').AskService>} */ #ask
  /** @type {Readonly<import('../contract/lens-host.js').HelpService>} */ #help

  /**
   * @param {LensHostWorkspace} workspace
   * @param {import('../contract/lens-host.js').DesktopService} desktop the bound desktop, handed to lenses as it is
   * @param {import('../contract/lens-host.js').EditorService} editor the bound editor as the workspace calls it
   *   (OrderedEditor), handed to lenses as it is
   * @param {EventTarget|null} invalidations where the invalidation of a topic is
   *   published (InvalidationService); none means the look never changes
   */
  constructor(workspace, desktop, editor, invalidations) {
    this.#workspace = workspace
    this.#desktop = desktop
    this.#editor = editor
    this.#tabs = Object.freeze({
      open: (/** @type {string} */ address, /** @type {string|undefined} */ seek) => { if (address) this.#workspace.openAddress(address, seek) },
    })
    this.#look = new WorkspaceLook(invalidations)
    this.#ask = Object.freeze({ open: () => { this.#workspace.askPanel?.open() } })
    this.#help = Object.freeze({ show: () => { MenuCommands.showDialog(MenuVerb.MenuShortcuts) } })
  }

  get desktop() { return this.#desktop }

  get editor() { return this.#editor }

  get tabs() { return this.#tabs }

  get look() { return this.#look }

  get ask() { return this.#ask }

  get help() { return this.#help }
}
