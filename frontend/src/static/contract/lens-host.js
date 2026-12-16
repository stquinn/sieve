// @ts-check
// What a HOST hands every lens it mounts and, through the lens, every renderer
// the lens draws: the services any lens may need of the host, one property per
// service, fixed when the host is built. What only one kind of container needs
// is that kind's own (its surface, or its provider), never the host's.

/**
 * What hears the host's look change, registered through `LookService.subscribe`.
 * @typedef {object} RedrawListener
 * @property {() => void} onRedraw what the listener drew from the host's look
 *   (its theme) is stale: draw it again
 */

/**
 * A file the person picked, read as the one content view a paste matches on:
 * `content` is its bytes as a data URI, `mimeType` its media type, and
 * `context.filename` its name. A lens pastes it as it was answered.
 * @typedef {import('../generated/bindings/sieve/sieve/block/models.js').ContentEntry} PickedFile
 */

/**
 * The desktop the host runs on. `open`, `reveal` and `export` are void and may
 * be declined silently; an effect arrives as whatever it changes (a tab opened,
 * a file written), never as an answer.
 *
 * An address is OPAQUE here: a lens hands on the address it holds and never
 * parses, classifies or splits it. What opening it means (a container's tab and
 * the leaf revealed in it, a file handed to the system, a web page in the
 * browser) is the host's to decide.
 *
 * @typedef {object} DesktopService
 * @property {(address: string, seek?: string) => void} open opens what
 *   `address` names. `seek` is text the opener is looking for at the place
 *   opened, handed to the lens that shows it, unread
 * @property {(address: string) => void} reveal shows the file `address` names
 *   in the system's file manager
 * @property {(address: string) => void} export saves a copy of the file
 *   `address` names where the person chooses
 * @property {() => Promise<PickedFile|null>} pickFile asks the person for one
 *   file and answers it; null when they cancelled, or the file could not be
 *   taken (the host tells them why). Never rejects
 */

/**
 * The host's look: what a renderer draws from the host rather than from its
 * block (the theme).
 * @typedef {object} LookService
 * @property {() => number} getVersion which look the host shows: it changes
 *   exactly when the listeners are told to redraw, so whatever was drawn under
 *   another version is stale
 * @property {(listener: RedrawListener) => void} subscribe
 * @property {(listener: RedrawListener) => void} unsubscribe
 */

/**
 * The host's Ask panel, where a question is written to the lens the host
 * shows. The panel's subject is what the lens's selection says it is; what
 * asking MEANS is the lens's.
 * @typedef {object} AskService
 * @property {() => void} open opens the panel with the caret in the question,
 *   or hands the caret back when the question already has it
 */

/**
 * The host's help.
 * @typedef {object} HelpService
 * @property {() => void} show shows the app's help: its keyboard shortcuts
 */

/**
 * @typedef {object} LensHost
 * @property {Readonly<DesktopService>} desktop
 * @property {Readonly<LookService>} look
 * @property {Readonly<AskService>} ask
 * @property {Readonly<HelpService>} help
 */

/**
 * The host of a lens or renderer mounted with none: nothing opens, no file is
 * picked, the look never changes and no listener is ever told to redraw, no
 * panel opens and no help is shown. A host that cannot offer some service
 * spreads this and supplies the rest.
 * @type {Readonly<LensHost>}
 */
export const INERT_LENS_HOST = Object.freeze({
  desktop: Object.freeze({
    open: () => {},
    reveal: () => {},
    export: () => {},
    pickFile: () => Promise.resolve(null),
  }),
  look: Object.freeze({
    getVersion: () => 0,
    subscribe: () => {},
    unsubscribe: () => {},
  }),
  ask: Object.freeze({ open: () => {} }),
  help: Object.freeze({ show: () => {} }),
})
