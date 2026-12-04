// @ts-check
// The host's answer to "what can a `{` do here": the catalog of MACROS the
// trigger picker offers.
//
// MACROS ARE TO THE FRONTEND WHAT COMMANDS ARE TO THE BACKEND. A command is a
// backend verb — declared in Go beside the logic it runs, enumerated to clients,
// dispatched over the wire. A macro is a frontend verb — declared beside the
// capability it fronts, enumerated to whatever renders verbs (the `{` picker
// now, a toolbar later), invoked with the caret's token. A new verb picks its
// side by WHERE ITS LOGIC HAPPENS: mutating domain state is a command, driving a
// frontend capability (a dialog, native editing) is a macro.
//
// AN ENTRY IS DECLARED WHERE ITS CAPABILITY LIVES. The workspace owns the Web
// Clip dialog and the toolbar's attach flow, so those verbs are declared here;
// a surface's PM-native presets are declared on that surface and appended at
// the mount that composes them.
//
// ONE DOOR PER DESTINATION: the Web Clip dialog's "Card" rung already makes a
// smart-card, so the picker carries no separate Link Card entry to the same
// place.

import { getSieveIcon } from '../renderers/block-kinds.js'
import { listInsertableKinds } from '../renderers/block-renderers.js'
import { BlockMacro, ActionMacro, TextMacro } from './trigger-providers.js'
import { NowStamp } from './now-stamp.js'
import { ContractViolation } from '../contract/sieve-block.js'
import { LensCapability } from '../contract/lens-capabilities.js'

/**
 * The workspace verbs this catalog fronts — the one-call dialog opener and the
 * file attach the toolbar and the context menu already call.
 * @typedef {object} InsertDialogHost
 * @property {(url?: string) => void} openWebClipDialog
 * @property {() => void} beginFileAttach
 */

export class MacroCatalog {
  /** @type {InsertDialogHost} */ #dialogs
  /** @type {NowStamp} */ #stamp

  /** @param {InsertDialogHost} dialogs  the workspace, whose Web Clip dialog the
   *   URL entry fronts. Read at RUN time, so a catalog built before the chrome
   *   boots still reaches the dialogs once they exist.
   * @param {NowStamp} [stamp]  what the Now entry formats the moment with */
  constructor(dialogs, stamp = new NowStamp()) {
    if (!dialogs) throw new ContractViolation('MacroCatalog requires a dialog host')
    this.#dialogs = dialogs
    this.#stamp = stamp
  }

  /**
   * Every entry this host offers, kinds first. READ FRESH each time: a kind's
   * icon resolves through the renderer registry and its defaults are the create
   * path's to enrich, so neither may be shared between two acceptances.
   * @returns {import('./trigger-providers.js').Macro[]}
   */
  list() {
    const dialogs = this.#dialogs
    const stamp = this.#stamp
    /** @type {import('./trigger-providers.js').Macro[]} */
    const entries = listInsertableKinds().map((kind) => new BlockMacro(kind))
    return entries.concat([
      new ActionMacro({
        label: 'Web Clip',
        name: 'web-clip',
        description: 'Capture a page from a URL',
        icon: getSieveIcon('web-clip'),
        requires: LensCapability.BLOCKS,
        action: () => dialogs.openWebClipDialog(),
      }),
      new ActionMacro({
        label: 'Attach File',
        name: 'image',
        description: 'A file — the paste pipeline decides its block',
        icon: MacroCatalog.#icon('paperclip'),
        requires: LensCapability.BLOCKS,
        action: () => dialogs.beginFileAttach(),
      }),
      new TextMacro({
        label: 'Now',
        name: 'now',
        description: "Today's date — =t time, =dt time and date",
        icon: MacroCatalog.#icon('calendar'),
        requires: LensCapability.MARKDOWN,
        text: (arg) => stamp.format(arg),
      }),
    ])
  }

  /** @param {string} name @returns {string} the shared icon set's markup for `name`, read the way the toolbar reads it */
  static #icon(name) {
    const icons = /** @type {any} */ (window).SieveIcons
    return (icons && icons[name]) || ''
  }
}
