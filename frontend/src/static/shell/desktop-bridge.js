// @ts-check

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
 * What the bridge needs of the Wails runtime and the event names generated over
 * it; ServiceContext hands it over.
 * @typedef {object} DesktopRuntime
 * @property {AppEventNames} names
 * @property {{On: (name: string, callback: (event: {data?: any}) => void) => () => void}} events
 * @property {{OpenURL: (url: string) => Promise<void>}} browser
 * @property {{SetText: (text: string) => Promise<void>}} clipboard
 */

/**
 * The desktop app's own runtime as the page uses it, as ServiceContext's
 * `desktop`: the app's events, the system browser and the system clipboard.
 */
export class DesktopBridge {
  /** @type {DesktopRuntime} */ #runtime

  /** @param {DesktopRuntime} runtime */
  constructor(runtime) {
    this.#runtime = runtime
  }

  /**
   * Calls `handler` each time the app's window is asked to close. The app holds
   * the window open until the page answers with the App service's `ClosingAck`
   * and then `Quit`.
   * @param {() => void} handler
   * @returns {() => void} stops hearing it
   */
  onClosing(handler) {
    return this.#runtime.events.On(this.#runtime.names.AppClosing, () => handler())
  }

  /**
   * Calls `handler` with the point each file drop on the app's window landed at.
   * The app holds the dropped files for a `native-drop` paste to take; the page
   * places them there.
   * @param {(at: FileDrop) => void} handler
   * @returns {() => void} stops hearing it
   */
  onFilesDropped(handler) {
    return this.#runtime.events.On(this.#runtime.names.AppFilesDropped, (event) => handler({ x: event.data.x, y: event.data.y }))
  }

  /** Opens a web address in the system's browser. @param {string} url @returns {Promise<void>} */
  openURL(url) { return this.#runtime.browser.OpenURL(url) }

  /**
   * Puts `text` on the system clipboard through the app's own, because the
   * browser's refuses a write that no gesture in the page caused, as a native
   * menu click is not.
   * @param {string} text
   * @returns {Promise<void>}
   */
  copyText(text) { return this.#runtime.clipboard.SetText(text) }
}
