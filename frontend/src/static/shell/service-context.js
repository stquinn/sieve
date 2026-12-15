// @ts-check
import { Events } from '@wailsio/runtime'
import { Editor, Desktop, Library, Notebooks, Prompts, Session } from '../generated/bindings/sieve/sieve/bound/index.js'
import * as AppEvents from '../generated/bindings/events/index.js'
import { DesktopBridge } from './desktop-bridge.js'

export { MenuVerb, Topic } from '../generated/bindings/sieve/models.js'
export { ContainerChange, SessionPart } from '../generated/bindings/sieve/sieve/domain/models.js'

/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/editor.js')} EditorBindings */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/desktop.js')} DesktopBindings */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/library.js')} LibraryBindings */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/session.js')} SessionBindings */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/notebooks.js')} NotebooksBindings */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/prompts.js')} PromptsBindings */

/**
 * What a context is built over: the generated binding of each bound Go service,
 * and the parts of the desktop app's runtime its `events` hear through.
 * @typedef {object} ServiceRuntime
 * @property {EditorBindings} editor
 * @property {DesktopBindings} desktop
 * @property {LibraryBindings} library
 * @property {SessionBindings} session
 * @property {PromptsBindings} prompts
 * @property {NotebooksBindings} notebooks
 * @property {import('./desktop-bridge.js').DesktopRuntime} events
 */

/**
 * The page's one way to the Go services that host it. Each bound Go service is
 * a member, and the member is that service's generated binding module itself,
 * so a call site speaks the Go method's own name and is checked against its
 * generated signature: `editor`, `session`, `prompts`, `library`, `notebooks`
 * and `desktop` (`bound.Editor`, `bound.Session`, `bound.Prompts`,
 * `bound.Library`, `bound.Notebooks` and `bound.Desktop`, the page's half of
 * the allow-list whose Go half is package `bound`). `events` is what the desktop app tells the page.
 *
 * It is the only importer of the Wails runtime and of the bindings generated
 * over it, which load with it: a page the desktop app does not host fails to
 * load this module, and so builds no context.
 */
export class ServiceContext {
  /** @type {Readonly<ServiceRuntime>} */
  static #WAILS = Object.freeze({
    editor: Editor,
    desktop: Desktop,
    library: Library,
    session: Session,
    prompts: Prompts,
    notebooks: Notebooks,
    events: Object.freeze({ names: AppEvents, events: Events }),
  })

  /** @type {EditorBindings} */ #editor
  /** @type {DesktopBindings} */ #desktop
  /** @type {LibraryBindings} */ #library
  /** @type {SessionBindings} */ #session
  /** @type {PromptsBindings} */ #prompts
  /** @type {NotebooksBindings} */ #notebooks
  /** @type {DesktopBridge} */ #events

  /**
   * @param {ServiceRuntime} [runtime] what the members are; defaults to the
   *   desktop app's runtime and the generated bindings
   */
  constructor(runtime = ServiceContext.#WAILS) {
    this.#editor = runtime.editor
    this.#desktop = runtime.desktop
    this.#library = runtime.library
    this.#session = runtime.session
    this.#prompts = runtime.prompts
    this.#notebooks = runtime.notebooks
    this.#events = new DesktopBridge(runtime.events)
  }

  /** @returns {EditorBindings} the workspace's service side, by container uuid or kind */
  get editor() { return this.#editor }

  /** @returns {DesktopBindings} the desktop: the browser, the clipboard, the file manager, its dialogs, the shutdown */
  get desktop() { return this.#desktop }

  /** @returns {LibraryBindings} the open library: opening or making another, and moving a note between its folders */
  get library() { return this.#library }

  /** @returns {SessionBindings} the session: its panels and their sizes */
  get session() { return this.#session }

  /** @returns {PromptsBindings} the prompts: reading, keeping and removing one's addendum */
  get prompts() { return this.#prompts }

  /** @returns {NotebooksBindings} the synced notebooks: the live note, a page's ink, opening one on its tablet, syncing one again, a diary's today */
  get notebooks() { return this.#notebooks }

  /** @returns {DesktopBridge} what the desktop app tells the page: closing, file drops, menu commands, a job's block, marks, ink, and what every view is told */
  get events() { return this.#events }
}
