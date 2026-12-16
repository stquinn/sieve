// @ts-check
// command-badges.js — status-bar badge lifecycle for correlated command jobs:
// one badge per command id (pending → holding → dismissed), and the badge IS
// the re-summon affordance.
//
// The pending state is KIND-AGNOSTIC: `block` starts as null and the popup shows
// a generic spinner + command name. Only when the server result arrives does the
// block become a real SieveBlock with its final kind. A command that completes
// with no block has nothing to show: its badge goes and no popup opens.

import { SieveBlock } from '../contract/sieve-block.js'
import { CommandPopup } from './command-popup.js'
import { rendererStyles } from '../renderers/renderer-style-registry.js'
import { commandBadgesStyles } from './command-badges.styles.js'
import { Status } from '../generated/bindings/sieve/sieve/command/models.js'

/**
 * @typedef {object} BadgeEntry
 * @property {HTMLElement} el
 * @property {import('./command-service.js').DispatchHandle} handle
 * @property {string} state
 * @property {import('./command-popup.js').CommandMeta} meta
 * @property {SieveBlock|null} block
 * @property {CommandPopup|null} popup
 */

/**
 * Places a copy of `element`, a block of the answer held by `holderId`, in the
 * document `docUuid`, reporting whether it could.
 * @typedef {(docUuid: string, element: {kind: string, attrs: Record<string, any>}, holderId: string) => boolean} AddToDocument
 */

export class CommandBadges {
  static styles = commandBadgesStyles

  /** @type {HTMLElement|null} */ #slot
  /** @type {Map<string, BadgeEntry>} */ #entries = new Map()
  /** @type {AddToDocument|null} */ #addToDocument
  /** @type {import('../contract/lens-host.js').LensHost|undefined} */ #lensHost

  /**
   * @param {HTMLElement|null} [slot] the .status-bar__command-badges element
   * @param {AddToDocument} [addToDocument] places a copy of an answer block in a
   *   document; absent, a popup's blocks offer no Add to Document
   * @param {import('../contract/lens-host.js').LensHost} [lensHost] where what a
   *   popup's block asks to open goes
   */
  constructor(slot, addToDocument, lensHost) {
    rendererStyles.register(CommandBadges)
    this.#slot = slot || (typeof document !== 'undefined' ? document.querySelector('.status-bar__command-badges') : null)
    this.#addToDocument = addToDocument || null
    this.#lensHost = lensHost
  }

  /**
   * @param {import('./command-service.js').DispatchHandle} handle
   * @param {import('./command-popup.js').CommandMeta} meta  `docUuid` names the
   *   document the command was run over, where its blocks are added
   */
  track(handle, meta) {
    if (!this.#slot) return
    const el = document.createElement('button')
    el.type = 'button'
    el.className = 'command-badge command-badge--pending'
    el.title = '/' + meta.cmd + (meta.text ? ' ' + meta.text : '')
    el.setAttribute('aria-label', el.title)
    el.textContent = '/' + meta.cmd
    this.#slot.appendChild(el)

    /** @type {BadgeEntry} */
    const entry = {
      el,
      handle,
      state: 'pending',
      meta,
      popup: /** @type {CommandPopup|null} */ (null),
      block: /** @type {SieveBlock|null} */ (null),
    }
    this.#entries.set(handle.id, entry)
    el.addEventListener('click', () => this.#toggle(entry))
    if (typeof handle.onResult === 'function') {
      handle.onResult((r) => this.#onResult(entry, r))
    }
  }

  /** @param {BadgeEntry} entry @param {import('./command-service.js').CommandResult} r */
  #onResult(entry, r) {
    if (r.status === Status.StatusComplete && !r.block && !entry.block) {
      this.#remove(entry)
      return
    }
    if (r.block) {
      entry.block = new SieveBlock(r.block.kind, r.block.attrs)
    } else if (r.status === Status.StatusError) {
      if (entry.block) {
        // Merge the error into a FRESH block of the SAME kind (never a
        // hardcoded 'ai-block'); the block keeps its identity.
        entry.block = new SieveBlock(entry.block.kind, Object.assign({}, entry.block.payload, { status: 'ERROR', error: r.error || '' }))
      } else {
        // No block ever arrived — do NOT fabricate an ai-block. Carry the error
        // on the meta so the popup renders a generic, kind-less error view.
        entry.meta = Object.assign({}, entry.meta, { error: r.error || 'Command failed.' })
      }
    }

    if (r.status === Status.StatusComplete || r.status === Status.StatusError) {
      entry.state = 'holding'
      entry.el.className = 'command-badge command-badge--holding' + (r.status === Status.StatusError ? ' command-badge--error' : '')
      this.#summon(entry)
    } else if (entry.popup && entry.popup.visible) {
      entry.popup.update(entry.block, entry.meta)
    }
  }

  /** @param {BadgeEntry} entry */
  #toggle(entry) {
    if (entry.popup && entry.popup.visible) {
      entry.popup.hide()
    } else {
      this.#summon(entry)
    }
  }

  /** @param {BadgeEntry} entry */
  #summon(entry) {
    if (!entry.popup) {
      const place = this.#addToDocument
      const docUuid = entry.meta.docUuid
      entry.popup = new CommandPopup({
        anchor: entry.el,
        onDelete: () => this.#delete(entry),
        onAddToDocument: place && docUuid ? (element, holderId) => place(docUuid, element, holderId) : undefined,
        lensHost: this.#lensHost,
      })
    }
    entry.popup.show(entry.block, entry.meta)
  }

  /** @param {BadgeEntry} entry */
  #delete(entry) {
    if (entry.state === 'pending' && entry.handle && typeof entry.handle.cancel === 'function') {
      entry.handle.cancel()
    }
    this.#remove(entry)
  }

  /** Takes the badge and its popup away. @param {BadgeEntry} entry */
  #remove(entry) {
    if (entry.popup) {
      entry.popup.destroy()
    }
    entry.el.remove()
    this.#entries.delete(entry.handle.id)
  }
}
