// @ts-check
import { execFileSync, spawn } from 'node:child_process'
import { SieveApp } from './sieve-app.js'

/** What the tablet serves. @typedef {{ notebook?: number, title?: string, pages?: number, diary?: string, newer?: boolean, live?: boolean }} Served */

/** The scripted tablet, paired with a Sieve over TCP and serving one notebook at a time. */
export class Tablet {
  /** @type {SieveApp} */ #app
  /** @type {string} */ #key
  /** @type {string} */ #address
  /** @type {import('node:child_process').ChildProcess|null} */ #process = null

  /** @param {SieveApp} app @param {string} key @param {string} address */
  constructor(app, key, address) {
    this.#app = app
    this.#key = key
    this.#address = address
  }

  /** A tablet `app` syncs with from its next start: its library is made, with Ink on and the pairing kept.
   *  @param {SieveApp} app @returns {Promise<Tablet>} */
  static async pairedWith(app) {
    const key = execFileSync(SieveApp.TABLET, ['-new-key'], { encoding: 'utf8' }).trim()
    const address = `127.0.0.1:${await SieveApp.freePort()}`
    await app.start()
    await app.stop()
    await app.editJSON('settings.json', () => true, (settings) => { settings.ink = { ...settings.ink, enabled: true, key, tcp: address } })
    return new Tablet(app, key, address)
  }

  /** Serves `served`, in place of what it served before. @param {Served} served */
  async serve(served) {
    await this.stop()
    const flags = Object.entries(served).map(([name, value]) => `-${name}=${value}`)
    const child = spawn(SieveApp.TABLET, ['-key', this.#key, '-listen', this.#address, ...flags], { env: this.#app.env })
    this.#process = child
    await new Promise((resolve, reject) => {
      child.stdout.once('data', resolve)
      child.once('exit', () => reject(new Error('the tablet ended at once')))
    })
  }

  /** Goes out of reach. */
  async stop() {
    const child = this.#process
    this.#process = null
    if (!child || child.exitCode !== null) return
    child.removeAllListeners('exit')
    const ended = new Promise((resolve) => child.once('exit', resolve))
    child.kill()
    await ended
  }
}
