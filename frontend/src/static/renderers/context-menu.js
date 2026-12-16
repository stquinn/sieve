// @ts-check
// ContextMenu — the app's one context menu: what a right-click raises, where it
// stands, its one level of flyout, and its dismissal. What a menu OFFERS is not
// its business: each context type is answered by the builder registered for it.

/**
 * An entry of a menu: an action (or a parent of a flyout), a header, or a
 * divider. `data` is written to the button's dataset, for an entry declaring
 * what it does as data that a listener elsewhere acts on.
 * @typedef {object} MenuItem
 * @property {'header'|'divider'} [type]
 * @property {string} [label]
 * @property {string|null} [icon] an SVG string
 * @property {string} [cls] extra classes for the button
 * @property {boolean} [disabled]
 * @property {string} [hint] why it is disabled, or what it does, shown beside it
 * @property {Record<string, string>} [data]
 * @property {MenuItem[]} [children] a flyout's entries; a parent runs no action
 * @property {() => void} [action]
 */

/**
 * What a builder answers for a context: the entries the menu opens with, and
 * entries that arrive later, appended below a divider when the menu that opened
 * is still open then.
 * @typedef {{items: ReadonlyArray<MenuItem>, more?: Promise<ReadonlyArray<MenuItem>>}} MenuOffer
 */

/**
 * What a right-click raises, as the `sieve:contextmenu` event's detail: where,
 * and a context whose `type` names the builder that answers it.
 * @typedef {{x: number, y: number, context: {type: string, [key: string]: any}}} MenuRequest
 */

export class ContextMenu {
  /** The DOM event a right-click raises, its detail a MenuRequest. */
  static EVENT = 'sieve:contextmenu'

  /** The context type whose entries the request carries itself, as
   *  `context.items` and, arriving later, `context.more`. */
  static ITEMS = 'sieveBlock'

  /** The id of the open menu's element. */
  static ID = 'sieve-context-menu'

  /** @type {Document} */ #doc
  /** @type {Map<string, (context: any, x: number, y: number) => MenuOffer>} */ #builders = new Map()
  /** @type {HTMLElement|null} */ #open = null

  /** @param {Document} [doc] */
  constructor(doc = document) {
    this.#doc = doc
    this.register(ContextMenu.ITEMS, (context) => ({ items: context.items || [], more: context.more }))
  }

  /**
   * Has `build` answer every request of context type `type`.
   * @param {string} type @param {(context: any, x: number, y: number) => MenuOffer} build
   * @returns {this}
   */
  register(type, build) {
    this.#builders.set(type, build)
    return this
  }

  /**
   * Opens a menu for each request raised on the document, and closes the open
   * one on a click outside it or on Escape. A request of a type nothing answers
   * opens nothing.
   * @returns {this}
   */
  attach() {
    this.#doc.addEventListener(ContextMenu.EVENT, (e) => {
      const request = /** @type {CustomEvent<MenuRequest>} */ (e).detail
      const build = request && request.context ? this.#builders.get(request.context.type) : undefined
      if (!build) return
      const offer = build(request.context, request.x, request.y)
      this.open(request.x, request.y, offer.items, offer.more)
    })
    // A document 'contextmenu' listener would run for the very event that
    // opened the menu and close it.
    this.#doc.addEventListener('click', (e) => {
      if (this.#open && !this.#open.contains(/** @type {Node} */ (e.target))) this.close()
    })
    this.#doc.addEventListener('keydown', (e) => { if (e.key === 'Escape') this.close() })
    return this
  }

  /**
   * Opens a menu of `items` at the viewport point (x, y), in place of any menu
   * open, kept inside the window. No items opens none, closing the one open.
   * @param {number} x @param {number} y @param {ReadonlyArray<MenuItem>} items
   * @param {Promise<ReadonlyArray<MenuItem>>} [more] entries appended below a divider once
   *   they arrive, while this menu is still the one open
   */
  open(x, y, items, more) {
    this.close()
    if (!items.length) return
    const menu = this.#doc.createElement('div')
    menu.id = ContextMenu.ID
    menu.className = 'sieve-context-menu'
    menu.style.left = x + 'px'
    menu.style.top = y + 'px'
    this.#appendItems(menu, items)
    this.#doc.body.appendChild(menu)
    this.#open = menu
    requestAnimationFrame(() => ContextMenu.#keepInWindow(menu))
    if (more) {
      more.then((extra) => {
        if (this.#open !== menu || !extra.length) return
        this.#appendItems(menu, [{ type: 'divider' }, ...extra])
        requestAnimationFrame(() => ContextMenu.#keepInWindow(menu))
      }).catch((err) => console.warn('[context-menu] the entries that were to follow failed', err))
    }
  }

  /** Closes the open menu, if any. */
  close() {
    this.#open?.remove()
    this.#open = null
  }

  /** @param {HTMLElement} list @param {ReadonlyArray<MenuItem>} items */
  #appendItems(list, items) {
    for (const item of items) {
      if (item.type === 'header') {
        const header = this.#doc.createElement('div')
        header.className = 'ctx-header'
        header.textContent = item.label || ''
        list.appendChild(header)
      } else if (item.type === 'divider') {
        const divider = this.#doc.createElement('div')
        divider.className = 'ctx-separator'
        list.appendChild(divider)
      } else {
        list.appendChild(this.#button(item))
      }
    }
  }

  /** One item's button. A parent, an item carrying `children`, opens its flyout
   *  on click and Enter rather than acting.
   *  @param {MenuItem} item @returns {HTMLElement} */
  #button(item) {
    const btn = this.#doc.createElement('button')
    btn.className = 'ctx-item' + (item.cls ? ' ' + item.cls : '') + (item.disabled ? ' ctx-item--disabled' : '')
    if (item.disabled) btn.setAttribute('disabled', '')
    if (item.icon) {
      const icon = this.#doc.createElement('span')
      icon.innerHTML = item.icon
      btn.appendChild(icon)
    }
    const label = this.#doc.createElement('span')
    label.textContent = item.label || ''
    btn.appendChild(label)
    for (const [key, value] of Object.entries(item.data || {})) btn.dataset[key] = value
    if (item.hint) {
      const hint = this.#doc.createElement('span')
      hint.className = 'ctx-item__hint'
      hint.textContent = item.hint
      btn.appendChild(hint)
      btn.title = item.hint
    }
    if (item.children && item.children.length) {
      new Flyout(btn, item.children, (list, children) => this.#appendItems(list, children))
      return btn
    }
    btn.addEventListener('click', (ev) => {
      ev.stopPropagation()
      // The whole menu closes, not the list the button sits in: a flyout's item
      // accepting takes the menu with it.
      this.close()
      if (typeof item.action === 'function') item.action()
    })
    return btn
  }

  /** Keeps `menu` inside the window: flipped left past the right edge, shifted
   *  up past the bottom, and height-capped when even that is not enough.
   *  @param {HTMLElement} menu */
  static #keepInWindow(menu) {
    const r = menu.getBoundingClientRect()
    if (r.right > window.innerWidth - 8) menu.style.left = (window.innerWidth - r.width - 8) + 'px'
    let top = r.top
    if (r.bottom > window.innerHeight - 8) {
      top = Math.max(0, window.innerHeight - r.height - 8)
      menu.style.top = top + 'px'
    }
    ContextMenu.capHeight(menu, top)
  }

  /** Caps `el`'s height to the room left above the window's bottom edge, and only
   *  then makes it scroll: a scrolling list clips its absolutely placed flyouts.
   *  @param {HTMLElement} el @param {number} topInViewport */
  static capHeight(el, topInViewport) {
    const available = window.innerHeight - 8 - topInViewport
    if (available >= el.getBoundingClientRect().height) return
    el.style.boxSizing = 'border-box'
    el.style.maxHeight = Math.max(0, available) + 'px'
    el.style.overflowY = 'auto'
  }
}

/**
 * The one level of flyout a parent item hangs, a child of the list the parent
 * sits in, so closing the menu closes it. Hover opens it, and leaving both the
 * parent and the flyout closes it after a grace period, so the pointer crossing
 * the strip between them does not; Right, Enter and Space open it with focus,
 * Up and Down move within, Left and Escape close it at once and hand focus back.
 */
class Flyout {
  /** How long a hover close waits for the pointer to reach the parent or the flyout. */
  static CLOSE_GRACE_MS = 150

  /** @type {HTMLElement} */ #btn
  /** @type {ReadonlyArray<MenuItem>} */ #children
  /** @type {(list: HTMLElement, items: ReadonlyArray<MenuItem>) => void} */ #fill
  /** @type {HTMLElement|null} */ #list = null
  /** @type {ReturnType<typeof setTimeout>|null} */ #closeTimer = null

  /**
   * @param {HTMLElement} btn the parent item
   * @param {ReadonlyArray<MenuItem>} children
   * @param {(list: HTMLElement, items: ReadonlyArray<MenuItem>) => void} fill draws items into a list
   */
  constructor(btn, children, fill) {
    this.#btn = btn
    this.#children = children
    this.#fill = fill
    btn.classList.add('ctx-item--parent')
    btn.setAttribute('aria-haspopup', 'true')
    btn.setAttribute('aria-expanded', 'false')
    const arrow = btn.ownerDocument.createElement('span')
    arrow.className = 'ctx-item__arrow'
    arrow.textContent = '›'
    btn.appendChild(arrow)
    btn.addEventListener('mouseenter', () => this.#show(false))
    btn.addEventListener('mouseleave', (ev) => {
      if (!this.#list || !this.#list.contains(/** @type {Node|null} */ (ev.relatedTarget))) this.#scheduleClose()
    })
    btn.addEventListener('click', (ev) => { ev.stopPropagation(); this.#show(true) })
    btn.addEventListener('keydown', (ev) => {
      if (ev.key !== 'ArrowRight' && ev.key !== 'Enter' && ev.key !== ' ') return
      ev.preventDefault()
      this.#show(true)
    })
  }

  /** @param {boolean} takeFocus whether focus follows into the flyout */
  #show(takeFocus) {
    this.#cancelClose()
    if (!this.#list) {
      const list = this.#btn.ownerDocument.createElement('div')
      list.className = 'sieve-context-submenu'
      this.#fill(list, this.#children)
      const parent = /** @type {HTMLElement} */ (this.#btn.parentNode)
      parent.appendChild(list)
      this.#list = list
      this.#btn.setAttribute('aria-expanded', 'true')
      this.#place(list)
      list.addEventListener('mouseenter', () => this.#cancelClose())
      // The pointer leaves for the element it is now over, a button inside the
      // flyout rather than the flyout itself.
      list.addEventListener('mouseleave', (ev) => {
        if (!this.#btn.contains(/** @type {Node|null} */ (ev.relatedTarget))) this.#scheduleClose()
      })
      list.addEventListener('keydown', (ev) => this.#onKey(ev))
    }
    if (takeFocus) Flyout.#focusFirst(this.#list)
  }

  /** @param {boolean} refocus */
  #close(refocus) {
    this.#cancelClose()
    if (!this.#list) return
    this.#list.remove()
    this.#list = null
    this.#btn.setAttribute('aria-expanded', 'false')
    if (refocus) this.#btn.focus()
  }

  #scheduleClose() {
    if (this.#closeTimer != null) return
    this.#closeTimer = setTimeout(() => { this.#closeTimer = null; this.#close(false) }, Flyout.CLOSE_GRACE_MS)
  }

  #cancelClose() {
    if (this.#closeTimer == null) return
    clearTimeout(this.#closeTimer)
    this.#closeTimer = null
  }

  /** @param {KeyboardEvent} ev */
  #onKey(ev) {
    if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
      ev.preventDefault()
      Flyout.#moveFocus(/** @type {HTMLElement} */ (this.#list), ev.key === 'ArrowDown' ? 1 : -1)
    } else if (ev.key === 'ArrowLeft') {
      ev.preventDefault()
      ev.stopPropagation()
      this.#close(true)
    } else if (ev.key === 'Escape') {
      // Escape closes the flyout first; a second one reaches the document and
      // closes the menu.
      ev.stopPropagation()
      this.#close(true)
    }
  }

  /** Beside the parent, flipped to its other side past the window's right edge,
   *  shifted up past its bottom, and height-capped as the menu is.
   *  @param {HTMLElement} list */
  #place(list) {
    list.style.top = Math.max(0, this.#btn.offsetTop - 6) + 'px'
    const menuRect = /** @type {HTMLElement} */ (this.#btn.parentNode).getBoundingClientRect()
    if (menuRect.right + list.getBoundingClientRect().width > window.innerWidth - 8) {
      list.classList.add('sieve-context-submenu--flipped')
    }
    let top = list.offsetTop
    const bottom = menuRect.top + top + list.getBoundingClientRect().height
    if (bottom > window.innerHeight - 8) {
      top = Math.max(0, top - (bottom - (window.innerHeight - 8)))
      list.style.top = top + 'px'
    }
    ContextMenu.capHeight(list, menuRect.top + top)
  }

  /** @param {HTMLElement} list */
  static #focusFirst(list) {
    const first = /** @type {HTMLElement|null} */ (list.querySelector('.ctx-item:not([disabled])'))
    if (first) first.focus()
  }

  /** @param {HTMLElement} list @param {number} step */
  static #moveFocus(list, step) {
    const buttons = /** @type {HTMLElement[]} */ (Array.from(list.querySelectorAll('.ctx-item:not([disabled])')))
    if (!buttons.length) return
    const at = buttons.indexOf(/** @type {HTMLElement} */ (list.ownerDocument.activeElement))
    if (at === -1) { buttons[step > 0 ? 0 : buttons.length - 1].focus(); return }
    buttons[(at + step + buttons.length) % buttons.length].focus()
  }
}
