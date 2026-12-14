// @ts-check
import { DesktopBridge } from './desktop-bridge.js'

/**
 * A chat as a bound service returns it: what a container's update reports of a
 * container whole.
 * @typedef {object} Chat
 * @property {string} uuid
 * @property {string} kind always 'chat'
 * @property {string} name what the chat is called now
 * @property {Readonly<Record<string, string>>} meta its whole .meta, as strings
 */

/**
 * What the page may do to a chat (Go: bound.ChatsPort). Every write is
 * announced on the workspace wire as the chat service announces its writes.
 * @typedef {object} Chats
 * @property {(title: string) => Promise<Chat>} create makes a chat with no
 *   exchanges; a title is a name given by hand, '' leaves it to be named
 * @property {(uuid: string, name: string) => Promise<Chat>} rename names the chat
 *   by hand; a blank name hands naming back
 * @property {(uuid: string) => Promise<void>} delete removes the chat and the
 *   files it keeps
 */

/**
 * What the page may ask of whoever names the chats (Go: bound.ChatNamingPort).
 * @typedef {object} ChatNaming
 * @property {(uuid: string) => Promise<void>} nameNow resolves once the chat's
 *   naming is under way; rejects with words a person can be shown when nothing
 *   can name it now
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
  /** @type {Readonly<Chats>} */ #chats
  /** @type {Readonly<ChatNaming>} */ #chatNaming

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
    this.#chats = Object.freeze({
      create: (/** @type {string} */ title) => this.#call((bound) => bound.Chats.Create(title)),
      rename: (/** @type {string} */ uuid, /** @type {string} */ name) => this.#call((bound) => bound.Chats.Rename(uuid, name)),
      delete: (/** @type {string} */ uuid) => this.#call((bound) => bound.Chats.Delete(uuid)),
    })
    this.#chatNaming = Object.freeze({
      nameNow: (/** @type {string} */ uuid) => this.#call((bound) => bound.ChatNaming.NameNow(uuid)),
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

  /** @returns {Readonly<Chats>} */
  get chats() { return this.#chats }

  /** @returns {Readonly<ChatNaming>} */
  get chatNaming() { return this.#chatNaming }
}
