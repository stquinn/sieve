// @ts-check
import { execFileSync } from 'node:child_process'
import { SieveApp } from './sieve-app.js'

/** Builds the programs the tests run: Sieve for a browser, what fills a library, and the scripted tablet. */
export default function build() {
  const go = (/** @type {string[]} */ ...args) => execFileSync('go', ['build', ...args], {
    cwd: SieveApp.REPO, stdio: 'inherit', env: { ...process.env, CGO_ENABLED: '0' },
  })
  go('-tags', 'server purego', '-o', SieveApp.BINARY, '.')
  go('-o', SieveApp.SEEDER, './tools/seedlibrary')
  go('-o', SieveApp.TABLET, './tools/inkcompanion')
}
