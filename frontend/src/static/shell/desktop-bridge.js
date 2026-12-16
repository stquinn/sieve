// @ts-check

/**
 * What each event the app emits carries, by its name: the Wails runtime's
 * `Events.CustomEvents`, which the generated
 * `generated/bindings/github.com/wailsapp/wails/v3/internal/eventdata.d.ts`
 * declares from the events the app registers.
 * @typedef {import('@wailsio/runtime').Events.CustomEvents} AppEventData
 */

/**
 * The part of the Wails runtime the bridge hears through; ServiceContext hands
 * it over.
 * @typedef {{On: (name: string, callback: (event: {data?: any}) => void) => () => void}} DesktopRuntime
 */

/**
 * What the desktop app tells the page, as ServiceContext's `events`: each event
 * by the name the generated bindings export for it, its data the generated
 * model of that name.
 */
export class DesktopBridge {
  /** @type {DesktopRuntime} */ #runtime

  /** @param {DesktopRuntime} runtime */
  constructor(runtime) {
    this.#runtime = runtime
  }

  /**
   * Calls `handler` with the data of each event `name` the app emits.
   * @template {keyof AppEventData} N
   * @param {N} name
   * @param {(data: AppEventData[N]) => void} handler
   * @returns {() => void} stops hearing it
   */
  on(name, handler) {
    return this.#runtime.On(name, (event) => handler(event.data))
  }
}
