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
 * The bound desktop service, as a lens may call it: the file manager's reveal
 * and export of the asset an address names, and the native file chooser.
 * `PickFile` rejects with Go's reason when the file is refused (unreadable, or
 * over the attachment ceiling) and answers null when the person cancelled.
 * @typedef {Pick<typeof import('../generated/bindings/sieve/sieve/bound/desktop.js'), 'RevealAsset'|'ExportAsset'|'PickFile'>} DesktopService
 */

/**
 * The bound editor, whole, as a lens calls it: every verb names the container
 * by its uuid. The host queues a call of a verb Go declares ordered behind the
 * calls made before it on the same container, and makes every other at once,
 * so a lens calls each as it is: an edit is served after the edit before it,
 * and a job's `StopBlockJob` or `RetryBlockJob` waits on no save. A call
 * answers once Go has served it and rejects with Go's reason when refused.
 * @typedef {typeof import('../generated/bindings/sieve/sieve/bound/editor.js')} EditorService
 */

/**
 * The host's tabs: what a lens asks of the page when what it shows names
 * another place. The effect arrives as whatever it changes (a tab shown, a
 * place revealed in it), never as an answer.
 *
 * An address is OPAQUE here: a lens hands on the address it holds and never
 * parses, classifies or splits it. What opening it means (a container's tab and
 * the leaf revealed in it, a file handed to the system, a web page in the
 * browser) is the host's to decide.
 *
 * @typedef {object} TabsService
 * @property {(address: string, seek?: string) => void} open opens what
 *   `address` names; void, and may be declined silently. `seek` is text the
 *   opener is looking for at the place opened, handed to the lens that shows
 *   it, unread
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
 * @property {Readonly<EditorService>|null} editor null for a host whose content
 *   is no container Go holds (a draft's), so nothing is called on Go
 * @property {Readonly<TabsService>} tabs
 * @property {Readonly<LookService>} look
 * @property {Readonly<AskService>} ask
 * @property {Readonly<HelpService>} help
 */

/**
 * The host of a lens or renderer mounted with none: nothing opens, nothing is
 * revealed or exported, no file is picked, no block's job is run, the look never changes and no listener is ever told to redraw, no
 * panel opens and no help is shown. A host that cannot offer some service
 * spreads this and supplies the rest.
 * @type {Readonly<LensHost>}
 */
export const INERT_LENS_HOST = Object.freeze({
  desktop: Object.freeze({
    RevealAsset: () => Promise.resolve(),
    ExportAsset: () => Promise.resolve(),
    PickFile: () => Promise.resolve(null),
  }),
  editor: null,
  tabs: Object.freeze({ open: () => {} }),
  look: Object.freeze({
    getVersion: () => 0,
    subscribe: () => {},
    unsubscribe: () => {},
  }),
  ask: Object.freeze({ open: () => {} }),
  help: Object.freeze({ show: () => {} }),
})
