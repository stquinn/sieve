// @ts-check
import { DesktopBridge } from './desktop-bridge.js'

/**
 * A container as a bound service returns it, whatever its kind: what a
 * container's update reports of a container whole (Go: domain.ContainerReport).
 * @typedef {object} Container
 * @property {string} uuid
 * @property {string} kind its noun: note | buffer | chat | digital-note
 * @property {string} name what it is called now
 * @property {Readonly<Record<string, string>>} meta its whole .meta, as strings
 */

/**
 * What the page may ask of the workspace's service side, by uuid or by kind,
 * whatever the container's kind (Go: bound.EditorPort). Every write is announced
 * on the workspace wire as the container's own service announces its writes. A
 * refusal rejects with words a person can be shown.
 * @typedef {object} Editor
 * @property {(kind: string) => Promise<Container>} newContainer makes a new,
 *   empty container of kind and opens nothing; a kind the page cannot make is
 *   refused
 * @property {(uuid: string, name: string) => Promise<Container>} rename names
 *   the container by hand, its tabs with it; what a blank name means is the
 *   kind's to say
 * @property {(uuid: string) => Promise<void>} delete removes the container and
 *   what it keeps, then ends its open session without writing; a refused
 *   delete ends nothing
 * @property {(uuid: string) => Promise<void>} nameNow resolves once the
 *   container's naming is under way
 */

/** @typedef {typeof import('../generated/bindings/sieve/sieve/bound/index.js')} BoundBindings */

/**
 * What the context loads: the desktop app's own runtime and the bound services'
 * bindings.
 * @typedef {object} ServiceRuntime
 * @property {import('./desktop-bridge.js').DesktopRuntime} desktop
 * @property {BoundBindings} bound
 */

/**
 * The page's one way to the Go services that host it: the desktop app's own
 * verbs (`desktop`) and one member per bound Go service, each method a call
 * the page awaits. It is the only importer of the Wails runtime and of the
 * bindings generated over it, and what a member offers is the page's half of
 * the allow-list whose Go half is package `bound`. The workspace owns one and
 * passes it to what needs it.
 *
 * The runtime is loaded on first use, once. A page served by anything but the
 * desktop app has none: every bound call then rejects with
 * `DesktopBridge.Unavailable`, and `desktop` behaves as DesktopBridge says.
 */
export class ServiceContext {
  /** @type {() => Promise<ServiceRuntime>} */ #load
  /** @type {Promise<ServiceRuntime|null>|null} */ #runtime = null
  /** @type {DesktopBridge} */ #desktop
  /** @type {Readonly<Editor>} */ #editor

  /**
   * @param {() => Promise<ServiceRuntime>} [load] resolves the runtime, or
   *   rejects when there is none. Defaults to the Wails runtime and the
   *   generated bindings.
   */
  constructor(load = ServiceContext.#wails) {
    this.#load = load
    this.#desktop = new DesktopBridge(() => this.#resolve().then((runtime) => {
      if (!runtime) throw new DesktopBridge.Unavailable()
      return runtime.desktop
    }))
    this.#editor = Object.freeze({
      newContainer: (/** @type {string} */ kind) => this.#call((bound) => bound.Editor.NewContainer(/** @type {any} */ (kind))),
      rename: (/** @type {string} */ uuid, /** @type {string} */ name) => this.#call((bound) => bound.Editor.Rename(uuid, name)),
      delete: (/** @type {string} */ uuid) => this.#call((bound) => bound.Editor.Delete(uuid)),
      nameNow: (/** @type {string} */ uuid) => this.#call((bound) => bound.Editor.NameNow(uuid)),
    })
  }

  /** @returns {Promise<ServiceRuntime>} */
  static async #wails() {
    const [runtime, app, bound, names] = await Promise.all([
      import('@wailsio/runtime'),
      import('../generated/bindings/sieve/index.js'),
      import('../generated/bindings/sieve/sieve/bound/index.js'),
      import('../generated/bindings/events/index.js'),
    ])
    return {
      desktop: { app: app.App, names: names, events: runtime.Events, browser: runtime.Browser, clipboard: runtime.Clipboard },
      bound: bound,
    }
  }

  /** @returns {Promise<ServiceRuntime|null>} */
  #resolve() {
    if (!this.#runtime) {
      this.#runtime = this.#load().catch((err) => {
        console.warn('[services] no desktop runtime; bound services are unavailable', err)
        return null
      })
    }
    return this.#runtime
  }

  /**
   * @template T
   * @param {(bound: BoundBindings) => Promise<T>} call
   * @returns {Promise<T>}
   */
  async #call(call) {
    const runtime = await this.#resolve()
    if (!runtime) throw new DesktopBridge.Unavailable()
    return call(runtime.bound)
  }

  /** @returns {DesktopBridge} the desktop app's own verbs */
  get desktop() { return this.#desktop }

  /** @returns {Readonly<Editor>} the workspace's service side */
  get editor() { return this.#editor }
}
