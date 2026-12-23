// @ts-check
/** @typedef {import('@playwright/test').Page} Page */
/** @typedef {import('@playwright/test').Locator} Locator */

/**
 * The sidebar and what it opens, as a reader finds them: by role, name and
 * visible text. The few marks that have neither are read here and nowhere else,
 * so a test never names a class, an id or an attribute.
 */
export class Sidebar {
  /** @type {Page} */ #page
  /** @type {Locator} */ root

  /** @param {Page} page */
  constructor(page) {
    this.#page = page
    this.root = page.locator('#sidebar-wrapper')
  }

  /** The row whose name is `name`: a note, a folder, a chat, a buffer, a notebook or an item.
   *  @param {string} name @returns {Locator} */
  row(name) { return this.root.getByRole('button').filter({ has: this.#page.getByText(name, { exact: true }) }) }

  /** The rows' names in the order they stand, without the sidebar's header.
   *  @param {string[]} names those to look for @returns {Promise<string[]>} */
  async order(...names) {
    // One at a time: calls made together can each wait for ever on the handler that waits for HTMX.
    const at = []
    for (const name of names) at.push({ name, y: (await this.row(name).boundingBox())?.y ?? Infinity })
    return at.sort((a, b) => a.y - b.y).map((row) => row.name)
  }

  /** Whether the row is drawn as the active tab's. @param {string} name @returns {Locator} */
  active(name) { return this.row(name).and(this.#page.locator('[data-active]')) }

  /** Whether the row shows the red mark of a note marked as trash. @param {string} name @returns {Promise<boolean>} */
  trashed(name) {
    return this.row(name).evaluate((row) => {
      const probe = row.appendChild(document.createElement('i'))
      probe.style.background = 'var(--theme-accentRed)'
      const red = getComputedStyle(probe).backgroundColor
      probe.remove()
      return [...row.querySelectorAll('*')].some((el) => getComputedStyle(el).backgroundColor === red)
    })
  }

  /** How far the list is scrolled. @returns {Promise<number>} */
  scrolled() { return this.#scroller((el) => el.scrollTop) }

  /** Scrolls the list. @param {number} top */
  scrollTo(top) { return this.#scroller((el, top) => { el.scrollTop = top }, top) }

  /** Opens the row's context menu and returns it. @param {string} name @returns {Promise<Menu>} */
  async menu(name) {
    await this.row(name).click({ button: 'right' })
    return new Menu(this.#page)
  }

  /** The tab called `name` in the strip. @param {string} name @returns {Locator} */
  tab(name) { return this.#page.locator('[data-tab-id]').filter({ has: this.#page.getByText(name, { exact: true }) }) }

  /** The tab of the container shown. @returns {Locator} */
  get activeTab() { return this.#page.locator('[data-tab-active]') }

  /** The gear in the sidebar's header, which opens Settings. @returns {Locator} */
  get settings() { return this.root.getByRole('button', { name: /^Settings/ }) }

  /** The dialog open now. @returns {Locator} */
  get dialog() { return this.#page.getByRole('dialog') }

  /** The search box, there while the sidebar shows the search. @returns {Locator} */
  get search() { return this.root.getByPlaceholder('Search library...').filter({ visible: true }) }

  /** The search result called `name`. @param {string} name @returns {Locator} */
  hit(name) { return this.root.locator('[data-container]').filter({ has: this.#page.getByText(name, { exact: true }) }) }

  /** Reads or moves whatever element of the sidebar scrolls.
   *  @template T @param {(el: Element, arg: any) => T} act @param {unknown} [arg] @returns {Promise<T>} */
  async #scroller(act, arg) {
    const el = await this.root.evaluateHandle((root) => [root, ...root.querySelectorAll('*')]
      .find((e) => ['auto', 'scroll'].includes(getComputedStyle(e).overflowY) && e.scrollHeight > e.clientHeight) ?? root)
    return /** @type {any} */ (el).evaluate(act, arg)
  }
}

/** The context menu open now. */
export class Menu {
  /** @type {Page} */ #page

  /** @param {Page} page */
  constructor(page) { this.#page = page }

  /** What the menu offers, in order, without its header. @returns {Locator} */
  get items() { return this.#page.locator('.sieve-context-menu').getByRole('button') }

  /** The item called `label`. @param {string} label @returns {Locator} */
  item(label) { return this.items.filter({ hasText: label }) }

  /** @param {string} label */
  async choose(label) { await this.item(label).click() }
}
