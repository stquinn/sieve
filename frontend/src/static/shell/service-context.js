// @ts-check
import { Events, Browser, Clipboard } from '@wailsio/runtime'
import { App } from '../generated/bindings/sieve/index.js'
import { Editor } from '../generated/bindings/sieve/sieve/bound/index.js'
import * as AppEvents from '../generated/bindings/events/index.js'
import { DesktopBridge } from './desktop-bridge.js'

/** @typedef {typeof import('../generated/bindings/sieve/app.js')} AppBindings */
/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/editor.js')} EditorBindings */

/**
 * What a context is built over: the generated binding of each bound Go service,
 * and the parts of the desktop app's runtime its `desktop` speaks through.
 * @typedef {object} ServiceRuntime
 * @property {AppBindings} app
 * @property {EditorBindings} editor
 * @property {import('./desktop-bridge.js').DesktopRuntime} desktop
 */

/**
 * The page's one way to the Go services that host it. Each bound Go service is
 * a member, and the member is that service's generated binding module itself,
 * so a call site speaks the Go method's own name and is checked against its
 * generated signature: `app` (the App service) and `editor` (`bound.Editor`, the
 * page's half of the allow-list whose Go half is package `bound`). `desktop` is
 * the app's events, the system browser and the system clipboard.
 *
 * It is the only importer of the Wails runtime and of the bindings generated
 * over it, which load with it: a page the desktop app does not host fails to
 * load this module, and so builds no context.
 */
export class ServiceContext {
  /** @type {Readonly<ServiceRuntime>} */
  static #WAILS = Object.freeze({
    app: App,
    editor: Editor,
    desktop: Object.freeze({ names: AppEvents, events: Events, browser: Browser, clipboard: Clipboard }),
  })

  /** @type {AppBindings} */ #app
  /** @type {EditorBindings} */ #editor
  /** @type {DesktopBridge} */ #desktop

  /**
   * @param {ServiceRuntime} [runtime] what the members are; defaults to the
   *   desktop app's runtime and the generated bindings
   */
  constructor(runtime = ServiceContext.#WAILS) {
    this.#app = runtime.app
    this.#editor = runtime.editor
    this.#desktop = new DesktopBridge(runtime.desktop)
  }

  /** @returns {AppBindings} the App service: libraries, Show in Files, assets, the closing handshake */
  get app() { return this.#app }

  /** @returns {EditorBindings} the workspace's service side, by container uuid or kind */
  get editor() { return this.#editor }

  /** @returns {DesktopBridge} the app's events, the system browser and the system clipboard */
  get desktop() { return this.#desktop }
}
