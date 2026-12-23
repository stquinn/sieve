// @ts-check
import { spawnSync } from 'node:child_process'
import { SieveApp } from './sieve-app.js'

/** @typedef {{ name: string, folder?: string, text?: string, summary?: string, tags?: string[], files?: Record<string, string> }} Written files are kept beside it: their bytes in base64, by name */

/**
 * What a test's library holds. `note`, `buffer`, `chat` and `folder` write it as
 * another program does, through Sieve's services and not its page: before Sieve
 * starts, or behind its back while it runs. `call` asks the running Sieve, as
 * its page does.
 */
export class Library {
  static #BOUND = '/ui/static/generated/bindings/sieve/sieve/bound/index.js'

  /** @type {SieveApp} */ #app
  /** @type {import('@playwright/test').Page} */ #page

  /** @param {SieveApp} app @param {import('@playwright/test').Page} page */
  constructor(app, page) {
    this.#app = app
    this.#page = page
  }

  /** Files a note. @param {Written} note @returns {string} its uuid */
  note(note) { return this.#write('note', note) }

  /** Writes a buffer. @param {Written} buffer @returns {string} its uuid */
  buffer(buffer) { return this.#write('buffer', buffer) }

  /** Makes a chat. @param {Written} chat @returns {string} its uuid */
  chat(chat) { return this.#write('chat', chat) }

  /** Makes a folder. @param {string} path */
  folder(path) { this.#write('folder', { name: path }) }

  /** Has container `uuid` last changed at `when`, with Sieve stopped. @param {string} uuid @param {Date} when */
  async changedAt(uuid, when) {
    await this.#app.editJSON('.meta', (meta) => meta.uuid === uuid, (meta) => { meta.modified = Library.#stamp(when) })
  }

  /**
   * Calls a method bound to the page, from the page.
   * @param {'Editor'|'Workspace'|'Library'|'Notebooks'} service @param {string} method @param {...unknown} args
   * @returns {Promise<any>}
   */
  call(service, method, ...args) {
    return this.#page.evaluate(async ([module, service, method, args]) => {
      const bound = await import(/** @type {string} */ (module))
      return bound[/** @type {string} */ (service)][/** @type {string} */ (method)](.../** @type {unknown[]} */ (args))
    }, [Library.#BOUND, service, method, args])
  }

  /** `when` as the store writes a time: local, to the second, naming no zone. @param {Date} when @returns {string} */
  static #stamp(when) {
    const two = (/** @type {number} */ n) => String(n).padStart(2, '0')
    return `${when.getFullYear()}-${two(when.getMonth() + 1)}-${two(when.getDate())}T${two(when.getHours())}:${two(when.getMinutes())}:${two(when.getSeconds())}`
  }

  /** @param {string} kind @param {Written} item @returns {string} */
  #write(kind, item) {
    const done = spawnSync(SieveApp.SEEDER, [this.#app.library], {
      input: JSON.stringify([{ kind, ...item }]), env: this.#app.env, encoding: 'utf8',
    })
    if (done.status !== 0) throw new Error(done.stderr || String(done.error))
    return JSON.parse(done.stdout)[0]
  }
}
