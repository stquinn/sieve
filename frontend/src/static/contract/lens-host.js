// @ts-check
// What a HOST hands every lens it mounts and, through the lens, every renderer
// the lens draws: the verbs that are the host's to do rather than the
// container's, and the host's signal that what was drawn from its look is stale.

/**
 * What hears the host's redraw signal, registered through
 * `LensHost.subscribeRedraw`.
 * @typedef {object} RedrawListener
 * @property {() => void} onRedraw what the listener drew from the host's look
 *   (its theme) is stale: draw it again
 */

/**
 * The host's own verbs, and its look. Every verb is void and may be declined
 * silently; an effect arrives as whatever it changes (a tab opened, a setting
 * written), never as an answer.
 *
 * An address is OPAQUE here: a lens hands on the address it holds and never
 * parses, classifies or splits it. What opening it means (a container's tab and
 * the leaf revealed in it, a file handed to the system, a web page in the
 * browser) is the host's to decide.
 *
 * @typedef {object} LensHost
 * @property {(address: string, seek?: string) => void} requestOpen opens what
 *   `address` names. `seek` is text the opener is looking for at the place
 *   opened, handed to the lens that shows it, unread
 * @property {(address: string) => void} requestReveal shows the file `address`
 *   names in the system's file manager
 * @property {(address: string) => void} requestExport saves a copy of the file
 *   `address` names where the person chooses
 * @property {() => boolean} getSpelling whether spelling is checked: a setting
 *   of the whole workspace, not of one container
 * @property {() => void} requestToggleSpelling checks spelling when it is not
 *   checked, and stops when it is
 * @property {() => void} requestWebClip asks for a web page to clip into the
 *   container the host shows
 * @property {() => void} requestAttach asks for a file to attach to the
 *   container the host shows
 * @property {() => void} requestExplain explains what is selected in the
 *   container the host shows
 * @property {() => void} requestAsk opens where a question is asked
 * @property {() => void} requestHelp shows the help
 * @property {() => number} getLookVersion which look the host shows: it changes
 *   exactly when the host signals a redraw, so whatever was drawn under another
 *   version is stale
 * @property {(listener: RedrawListener) => void} subscribeRedraw
 * @property {(listener: RedrawListener) => void} unsubscribeRedraw
 */

/**
 * The host of a lens or renderer mounted with none: every verb does nothing,
 * spelling is not checked, the look never changes and no listener is ever told
 * to redraw. A host that cannot do some verb spreads this and supplies the rest.
 * @type {Readonly<LensHost>}
 */
export const INERT_LENS_HOST = Object.freeze({
  requestOpen: () => {},
  requestReveal: () => {},
  requestExport: () => {},
  getSpelling: () => false,
  requestToggleSpelling: () => {},
  requestWebClip: () => {},
  requestAttach: () => {},
  requestExplain: () => {},
  requestAsk: () => {},
  requestHelp: () => {},
  getLookVersion: () => 0,
  subscribeRedraw: () => {},
  unsubscribeRedraw: () => {},
})
