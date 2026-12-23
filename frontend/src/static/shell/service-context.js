// @ts-check
import { Events } from '@wailsio/runtime'
import { Editor, Desktop, Library, Notebooks, Settings, Workspace } from '../generated/bindings/sieve/sieve/bound/index.js'
import { DesktopBridge } from './desktop-bridge.js'

export { MenuVerb } from '../generated/bindings/sieve/models.js'
export { ContainerChange, SessionPart, Topic } from '../generated/bindings/sieve/sieve/domain/models.js'

/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/editor.js')} EditorBindings */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/desktop.js')} DesktopBindings */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/library.js')} LibraryBindings */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/workspace.js')} WorkspaceBindings */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/notebooks.js')} NotebooksBindings */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/settings.js')} SettingsBindings */

/**
 * What a context is built over: the generated binding of each bound Go service,
 * and the desktop app's runtime events its `events` hear through.
 * @typedef {object} ServiceRuntime
 * @property {EditorBindings} editor
 * @property {WorkspaceBindings} workspace
 * @property {DesktopBindings} desktop
 * @property {LibraryBindings} library
 * @property {NotebooksBindings} notebooks
 * @property {SettingsBindings} settings
 * @property {import('./desktop-bridge.js').DesktopRuntime} events
 */

/**
 * The page's one way to the Go services that host it. Each bound Go service is
 * a member, and the member is that service's generated binding module itself,
 * so a call site speaks the Go method's own name and is checked against its
 * generated signature: `editor`, `workspace`, `library`, `notebooks`,
 * `settings` and `desktop` (`bound.Editor`, `bound.Workspace`, `bound.Library`,
 * `bound.Notebooks`, `bound.Settings` and `bound.Desktop`, the page's half of
 * the allow-list whose Go half is package `bound`). `events` is what the desktop app tells the page.
 *
 * It is the only importer of the runtime's calls and events and of the
 * generated service modules, which load with it: a page the desktop app does
 * not host fails to load this module, and so builds no context.
 */
export class ServiceContext {
  /** @type {Readonly<ServiceRuntime>} */
  static #WAILS = Object.freeze({
    editor: Editor,
    workspace: Workspace,
    desktop: Desktop,
    library: Library,
    notebooks: Notebooks,
    settings: Settings,
    events: Events,
  })

  /** @type {ServiceRuntime} */ #runtime
  /** @type {EditorBindings} */ #editor
  /** @type {WorkspaceBindings} */ #workspace
  /** @type {DesktopBindings} */ #desktop
  /** @type {LibraryBindings} */ #library
  /** @type {NotebooksBindings} */ #notebooks
  /** @type {SettingsBindings} */ #settings
  /** @type {DesktopBridge} */ #events

  /**
   * @param {ServiceRuntime} [runtime] what the members are; defaults to the
   *   desktop app's runtime and the generated bindings
   */
  constructor(runtime = ServiceContext.#WAILS) {
    this.#runtime = runtime
    this.#editor = runtime.editor
    this.#workspace = runtime.workspace
    this.#desktop = runtime.desktop
    this.#library = runtime.library
    this.#notebooks = runtime.notebooks
    this.#settings = runtime.settings
    this.#events = new DesktopBridge(runtime.events)
  }

  /**
   * This context with `editor` as its editor and every other member as it is.
   * @param {EditorBindings} editor @returns {ServiceContext}
   */
  withEditor(editor) { return new ServiceContext(Object.assign({}, this.#runtime, { editor })) }

  /** @returns {EditorBindings} the open containers' content, each by its uuid */
  get editor() { return this.#editor }

  /** @returns {WorkspaceBindings} the workspace: its tabs, its containers by kind, its commands, mentions, spelling, settings and panels */
  get workspace() { return this.#workspace }

  /** @returns {DesktopBindings} the desktop: the browser, the clipboard, the file manager, its dialogs, the shutdown */
  get desktop() { return this.#desktop }

  /** @returns {LibraryBindings} the open library: opening or making another, and moving a note between its folders */
  get library() { return this.#library }

  /** @returns {NotebooksBindings} the synced notebooks: the live note, a page's ink, opening one on its tablet, syncing one again, a diary's today */
  get notebooks() { return this.#notebooks }

  /** @returns {SettingsBindings} the settings dialog's read and its save */
  get settings() { return this.#settings }

  /** @returns {DesktopBridge} what the desktop app tells the page: closing, file drops, menu commands, a job's block, marks, ink, and what every view is told */
  get events() { return this.#events }
}
