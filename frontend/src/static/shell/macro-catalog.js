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
// AN ENTRY IS DECLARED WHERE ITS CAPABILITY LIVES. The host offers the block
// kinds and the moment; a lens's own verbs (a web clip, an attached file) and a
// surface's PM-native presets are declared on that lens or surface and appended
// at the mount that composes them.

import { listInsertableKinds } from '../renderers/block-renderers.js'
import { BlockMacro, TextMacro } from './trigger-providers.js'
import { NowStamp } from './now-stamp.js'
import { LensCapability } from '../contract/lens-capabilities.js'
import { SieveIcons } from '../base/icons.js'

export class MacroCatalog {
  /** @type {NowStamp} */ #stamp

  /** @param {NowStamp} [stamp]  what the Now entry formats the moment with */
  constructor(stamp = new NowStamp()) {
    this.#stamp = stamp
  }

  /**
   * Every entry this host offers, kinds first. READ FRESH each time: a kind's
   * icon resolves through the renderer registry and its defaults are the create
   * path's to enrich, so neither may be shared between two acceptances.
   * @returns {import('./trigger-providers.js').Macro[]}
   */
  list() {
    const stamp = this.#stamp
    /** @type {import('./trigger-providers.js').Macro[]} */
    const entries = listInsertableKinds().map((kind) => new BlockMacro(kind))
    return entries.concat([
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
    return SieveIcons[name] || ''
  }
}
