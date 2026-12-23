// @ts-check
import { spawn } from 'node:child_process'
import fs from 'node:fs/promises'
import net from 'node:net'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

/**
 * One run of Sieve over a throwaway library, in a folder of its own that is also
 * its home. It serves the page at `url`. Its PATH names a folder that is not
 * there, so it can start no AI CLI and no desktop program.
 */
export class SieveApp {
  static REPO = fileURLToPath(new URL('../..', import.meta.url))
  static BINARY = path.join(SieveApp.REPO, 'tmp/e2e/sieve')
  static SEEDER = path.join(SieveApp.REPO, 'tmp/e2e/seedlibrary')
  static TABLET = path.join(SieveApp.REPO, 'tmp/e2e/inkcompanion')

  /** @type {string} */ #home
  /** @type {import('node:child_process').ChildProcess|null} */ #process = null
  /** @type {string[]} */ #output = []
  /** @type {string} */ url = ''

  /** @param {string} home an empty folder */
  constructor(home) { this.#home = home }

  /** The library's folder. @returns {string} */
  get library() { return path.join(this.#home, 'library') }

  /** What Sieve and its tools run in: this folder alone. @returns {Record<string, string>} */
  get env() {
    return {
      HOME: this.#home, PATH: path.join(this.#home, 'bin'), TZ: process.env.TZ ?? '',
      XDG_CONFIG_HOME: path.join(this.#home, 'config'), XDG_STATE_HOME: path.join(this.#home, 'state'),
      XDG_CACHE_HOME: path.join(this.#home, 'cache'),
    }
  }

  /** Starts Sieve on the library, made when it is not there, and waits until it answers. */
  async start() {
    await fs.mkdir(this.library, { recursive: true })
    const port = await SieveApp.freePort()
    this.url = `http://127.0.0.1:${port}/`
    const child = spawn(SieveApp.BINARY, [this.library], {
      cwd: this.#home, env: { ...this.env, WAILS_SERVER_HOST: '127.0.0.1', WAILS_SERVER_PORT: String(port) },
    })
    this.#process = child
    for (const stream of [child.stdout, child.stderr]) stream.on('data', (data) => this.#output.push(String(data)))
    await this.#answers()
  }

  /** Quits Sieve as a signal does, and waits until it has written what it holds and ended. */
  async stop() {
    const child = this.#process
    this.#process = null
    if (!child || child.exitCode !== null) return
    const ended = new Promise((resolve) => child.once('exit', resolve))
    child.kill('SIGTERM')
    await ended
  }

  /** Whether Sieve is running. @returns {boolean} */
  get running() { return this.#process !== null }

  /** What Sieve has printed. @returns {string} */
  get output() { return this.#output.join('') }

  /**
   * Changes a JSON file of the library with Sieve stopped. The file is found by
   * its name and what it holds, never by where the store keeps it.
   * @param {string} name @param {(json: any) => boolean} which @param {(json: any) => void} change
   */
  async editJSON(name, which, change) {
    if (this.#process) throw new Error('stop Sieve before changing its files')
    const entries = await fs.readdir(this.library, { recursive: true, withFileTypes: true })
    for (const entry of entries.filter((e) => e.isFile() && e.name === name)) {
      const file = path.join(entry.parentPath, entry.name)
      const json = JSON.parse(await fs.readFile(file, 'utf8'))
      if (!which(json)) continue
      change(json)
      await fs.writeFile(file, JSON.stringify(json, null, 2))
      return
    }
    throw new Error(`the library holds no such ${name}`)
  }

  /** @returns {Promise<number>} a loopback port nothing listens on, below those the system gives to
   *  outgoing connections, so none takes it before it is listened on */
  static async freePort() {
    for (;;) {
      const port = 20_000 + Math.floor(Math.random() * 12_000)
      const free = await new Promise((resolve) => {
        const server = net.createServer().once('error', () => resolve(false))
        server.listen(port, '127.0.0.1', () => server.close(() => resolve(true)))
      })
      if (free) return port
    }
  }

  async #answers() {
    const deadline = Date.now() + 15_000
    for (;;) {
      if (this.#process?.exitCode !== null) throw new Error('Sieve ended at once:\n' + this.output)
      try {
        if ((await fetch(this.url)).ok) return
      } catch { /* not listening yet */ }
      if (Date.now() > deadline) throw new Error('Sieve did not answer:\n' + this.output)
      await new Promise((resolve) => setTimeout(resolve, 50))
    }
  }
}
