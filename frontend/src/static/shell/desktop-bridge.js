// @ts-check

/**
 * The bound App service's methods, as the generated bindings export them.
 * @typedef {object} AppBindings
 * @property {() => Promise<void>} ClosingAck
 * @property {() => Promise<void>} Quit
 * @property {() => Promise<string>} PickDirectory
 * @property {() => Promise<string>} SelectVault
 * @property {() => Promise<string>} CreateVault
 * @property {() => Promise<string>} GetActiveUUID
 * @property {(path: string) => Promise<string>} SwitchLibrary
 * @property {(path: string) => Promise<void>} InitVault
 * @property {(id: string) => Promise<void>} ShowInFilesByID
 * @property {(address: string) => Promise<void>} OpenAsset
 * @property {(address: string) => Promise<void>} RevealAsset
 * @property {(address: string) => Promise<void>} ExportAsset
 */

/**
 * The names of the events the app emits, as the generated bindings export them.
 * @typedef {object} AppEventNames
 * @property {string} AppClosing the window was asked to close; no data
 * @property {string} AppFilesDropped files were dropped on the window; its data is a `FileDrop`
 */

/**
 * Where on the page a file drop landed: the point under the pointer, in CSS
 * pixels relative to the viewport, as a DOM event's `clientX`/`clientY` are.
 * @typedef {object} FileDrop
 * @property {number} x
 * @property {number} y
 */

/**
 * What the bridge needs of the Wails runtime and the bindings generated over it.
 * @typedef {object} DesktopRuntime
 * @property {AppBindings} app
 * @property {AppEventNames} names
 * @property {{On: (name: string, callback: (event: {data?: any}) => void) => () => void}} events
 * @property {{OpenURL: (url: string) => Promise<void>}} browser
 * @property {{SetText: (text: string) => Promise<void>}} clipboard
 */

/**
 * The page's one way into the desktop app hosting it: the bound App service's
 * methods, the app's events, the system browser and the system clipboard. No
 * other file touches the Wails runtime.
 *
 * The runtime is loaded on first use, not at construction, and once. A page
 * served by anything but the desktop app has none: every bound method then
 * rejects with `DesktopBridge.Unavailable`, `onClosing` and `onFilesDropped`
 * subscribe to nothing, and `openURL` and `copyText` fall back to the browser's
 * own.
 */
export class DesktopBridge {
  /** The rejection of a bound method called where there is no desktop app. */
  static Unavailable = class extends Error {
    constructor() { super('no desktop runtime: the page is not hosted by the desktop app') }
  }

  /** @type {() => Promise<DesktopRuntime>} */ #load
  /** @type {Promise<DesktopRuntime|null>|null} */ #runtime = null

  /**
   * @param {() => Promise<DesktopRuntime>} [load] resolves the runtime, or rejects
   *   when there is none. Defaults to the Wails runtime and the generated bindings.
   */
  constructor(load = DesktopBridge.#wails) {
    this.#load = load
  }

  /** @returns {Promise<DesktopRuntime>} */
  static async #wails() {
    const [runtime, bindings, names] = await Promise.all([
      import('@wailsio/runtime'),
      import('../generated/bindings/sieve/index.js'),
      import('../generated/bindings/events/index.js'),
    ])
    return { app: bindings.App, names: names, events: runtime.Events, browser: runtime.Browser, clipboard: runtime.Clipboard }
  }

  /** @returns {Promise<DesktopRuntime|null>} */
  #resolve() {
    if (!this.#runtime) {
      this.#runtime = this.#load().catch((err) => {
        console.warn('[desktop] no desktop runtime; desktop verbs are unavailable', err)
        return null
      })
    }
    return this.#runtime
  }

  /**
   * @template T
   * @param {(app: AppBindings) => Promise<T>} call
   * @returns {Promise<T>}
   */
  async #call(call) {
    const runtime = await this.#resolve()
    if (!runtime) throw new DesktopBridge.Unavailable()
    return call(runtime.app)
  }

  /** @returns {Promise<boolean>} whether the page is hosted by the desktop app */
  async available() {
    return (await this.#resolve()) !== null
  }

  /**
   * Calls `handler` each time the app's window is asked to close. The app holds
   * the window open until the page answers with `closingAck` and then `quit`.
   * @param {() => void} handler
   * @returns {Promise<boolean>} whether there is an app to hear it from
   */
  async onClosing(handler) {
    const runtime = await this.#resolve()
    if (!runtime) return false
    runtime.events.On(runtime.names.AppClosing, () => handler())
    return true
  }

  /**
   * Calls `handler` with the point each file drop on the app's window landed at.
   * The app holds the dropped files for a `native-drop` paste to take; the page
   * places them there.
   * @param {(at: FileDrop) => void} handler
   * @returns {Promise<boolean>} whether there is an app to hear it from, and so
   *   whether a file dropped on the page reaches it this way
   */
  async onFilesDropped(handler) {
    const runtime = await this.#resolve()
    if (!runtime) return false
    runtime.events.On(runtime.names.AppFilesDropped, (event) => handler({ x: event.data.x, y: event.data.y }))
    return true
  }

  /** Tells the app the page heard the close request and owns the shutdown from here. @returns {Promise<void>} */
  closingAck() { return this.#call((app) => app.ClosingAck()) }

  /** Quits the app. @returns {Promise<void>} */
  quit() { return this.#call((app) => app.Quit()) }

  /** Asks the user for a directory, with no other effect. @returns {Promise<string>} its absolute path, '' when cancelled */
  pickDirectory() { return this.#call((app) => app.PickDirectory()) }

  /** Asks the user for an existing library and switches to it. @returns {Promise<string>} its path, '' when cancelled */
  selectVault() { return this.#call((app) => app.SelectVault()) }

  /** Asks the user where to create a library, creates it and switches to it. @returns {Promise<string>} its path, '' when cancelled */
  createVault() { return this.#call((app) => app.CreateVault()) }

  /** Initialises a library at `path` and switches to it. @param {string} path @returns {Promise<void>} */
  initVault(path) { return this.#call((app) => app.InitVault(path)) }

  /** Switches to the existing library at `path`. @param {string} path @returns {Promise<string>} its path, '' when nothing changed */
  switchLibrary(path) { return this.#call((app) => app.SwitchLibrary(path)) }

  /** @returns {Promise<string>} the uuid of the session's active tab, '' when none */
  activeUUID() { return this.#call((app) => app.GetActiveUUID()) }

  /** Reveals a container, a prompt or a folder in the system's file manager. @param {string} id @returns {Promise<void>} */
  showInFiles(id) { return this.#call((app) => app.ShowInFilesByID(id)) }

  /** Opens the asset at an absolute Sieve address with the system's own application for it. @param {string} address @returns {Promise<void>} */
  openAsset(address) { return this.#call((app) => app.OpenAsset(address)) }

  /** Reveals the asset at an absolute Sieve address in the system's file manager. @param {string} address @returns {Promise<void>} */
  revealAsset(address) { return this.#call((app) => app.RevealAsset(address)) }

  /** Saves the asset at an absolute Sieve address where the user chooses. @param {string} address @returns {Promise<void>} */
  exportAsset(address) { return this.#call((app) => app.ExportAsset(address)) }

  /**
   * Opens a web address in the system's browser; with no desktop app, in a new
   * browser window.
   * @param {string} url
   * @returns {Promise<void>}
   */
  async openURL(url) {
    const runtime = await this.#resolve()
    if (runtime) return runtime.browser.OpenURL(url)
    window.open(url, '_blank')
  }

  /**
   * Puts `text` on the system clipboard. The app's own clipboard is used where
   * there is one, because the browser's refuses a write that no gesture in the
   * page caused, as a native menu click is not.
   * @param {string} text
   * @returns {Promise<void>}
   */
  async copyText(text) {
    const runtime = await this.#resolve()
    if (runtime) return runtime.clipboard.SetText(text)
    return navigator.clipboard.writeText(text)
  }
}
