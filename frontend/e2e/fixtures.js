// @ts-check
import { test as base, expect } from '@playwright/test'
import { mkdtemp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { SieveApp } from './sieve-app.js'
import { Library } from './library.js'
import { Sidebar } from './sidebar.js'
import { Panel } from './panel.js'

export { expect }

/**
 * @typedef {object} SieveFixtures
 * @property {SieveApp} app a Sieve of the test's own, not started
 * @property {Library} library what its library holds, empty at first
 * @property {Sidebar} sidebar the sidebar of its page
 * @property {Panel} panel the panel beside its editor
 * @property {() => Promise<void>} open shows Sieve in `page`, started when it is not running
 */

/** @type {import('@playwright/test').TestType<import('@playwright/test').PlaywrightTestArgs & SieveFixtures, {}>} */
export const test = /** @type {any} */ (base.extend({
  app: async ({}, use, info) => {
    const home = await mkdtemp(path.join(tmpdir(), 'sieve-e2e-'))
    const app = new SieveApp(home)
    await use(app)
    await app.stop()
    if (info.status !== info.expectedStatus) await info.attach('sieve output', { body: app.output })
    await rm(home, { recursive: true, force: true })
  },
  library: async ({ app, page }, use) => { await use(new Library(app, page)) },
  sidebar: async ({ page }, use) => { await use(new Sidebar(page)) },
  panel: async ({ page, library }, use) => { await use(new Panel(page, library)) },
  open: async ({ app, page, sidebar }, use) => {
    // HTMX draws markup a moment before it answers a click or a key. While what it drew is
    // marked so, every action waits.
    const drawnUnwired = page.locator('.htmx-added').filter({ visible: true }).first()
    await page.addLocatorHandler(drawnUnwired, async () => {})
    await use(async () => {
      if (!app.running) await app.start()
      await page.goto(app.url)
      await expect(sidebar.row('Buffers')).toBeVisible()
    })
  },
}))
