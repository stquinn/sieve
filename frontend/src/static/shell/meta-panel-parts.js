// @ts-check
// meta-panel-parts.js — which part of a container the Meta panel speaks of, as a
// Workspace child. The server renders the Meta panel of a container shown a
// part at a time (a notebook, by its pages) with one `[data-meta-part]` element
// for each part that has something to say, named by the part's address, and one
// `[data-meta-part-none]` element for a part that has nothing. This shows the
// element of the part the active tab's lens is at (its selection's `address`)
// and hides the rest, each time the lens moves, the active tab changes or the
// panel settles. A lens at no part shows every part. An element is hidden by
// its inline style as well as its `hidden` attribute, since a part laid out as
// a flex row has a class that outranks the attribute.

export class MetaPanelParts {
  /** The id of the Meta panel's element. */
  static PANEL = 'htmx-meta-panel'

  /** @type {import('./workspace.js').SieveWorkspace} */
  #ws
  /** @type {(() => void)|null} unsubscribe from the active tab's selection stream */
  #unsub = null

  /** @param {import('./workspace.js').SieveWorkspace} ws */
  constructor(ws) {
    this.#ws = ws
    document.addEventListener('htmx:afterSettle', (e) => {
      const detail = /** @type {CustomEvent} */ (e).detail
      if (detail && detail.target && detail.target.id === MetaPanelParts.PANEL) this.#show()
    })
    this.#ws.onActiveTabChanged((tab) => this.#pointAt(tab))
    this.#pointAt(this.#ws.activeTab)
  }

  /** @param {import('./tab.js').SieveTab|null} tab */
  #pointAt(tab) {
    if (this.#unsub) { this.#unsub(); this.#unsub = null }
    if (tab) this.#unsub = tab.onSelectionUpdate(() => this.#show())
    this.#show()
  }

  /** Shows the part the active tab's lens is at, and the element for none when no part is its. */
  #show() {
    const panel = document.getElementById(MetaPanelParts.PANEL)
    if (!panel) return
    const tab = this.#ws.activeTab
    const context = tab ? tab.getSelectionContext() : null
    const at = context && typeof context.address === 'string' ? context.address : ''
    let shown = false
    for (const part of /** @type {NodeListOf<HTMLElement>} */ (panel.querySelectorAll('[data-meta-part]'))) {
      const here = at === '' || part.getAttribute('data-meta-part') === at
      MetaPanelParts.#hide(part, !here)
      shown = shown || here
    }
    for (const none of /** @type {NodeListOf<HTMLElement>} */ (panel.querySelectorAll('[data-meta-part-none]'))) {
      MetaPanelParts.#hide(none, shown)
    }
  }

  /** @param {HTMLElement} el @param {boolean} hidden */
  static #hide(el, hidden) {
    el.hidden = hidden
    el.style.display = hidden ? 'none' : ''
  }
}
