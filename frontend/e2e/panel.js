// @ts-check
/** @typedef {import('@playwright/test').Locator} Locator */

/** The panel beside the editor, as a reader finds it. The marks its rows carry are read here and nowhere else. */
export class Panel {
  /** @type {Locator} */ root

  /** @type {import('./library.js').Library} */ #library

  /** @param {import('@playwright/test').Page} page @param {import('./library.js').Library} library */
  constructor(page, library) {
    this.root = page.locator('#meta-panel')
    this.#library = library
  }

  /** Shows the panel, hidden in a new library, as the View menu does. */
  async show() {
    await this.#library.call('Workspace', 'TogglePanel', 'meta')
    await this.root.waitFor()
  }

  /** Meta, History or Assets. @param {string} name @returns {Locator} */
  tab(name) { return this.button(name) }

  /** @param {string} name @returns {Locator} */
  button(name) { return this.root.getByRole('button', { name, exact: true }) }

  /** What the panel says of `label`. @param {string} label @returns {Locator} */
  fact(label) { return this.root.locator(`[data-panel-row="${label}"] > :last-child`) }

  /** The versions listed, newest first. @returns {Locator} */
  get versions() { return this.root.locator('[data-panel-version]') }

  /** The row of the file called `name`. @param {string} name @returns {Locator} */
  file(name) { return this.root.locator('[data-asset-row]').filter({ hasText: name }) }
}
