// @ts-check
// tab-labels.js — TabLabels: what each tab of the rendered strip shows of its
// container, its name and whether it is edited, set in place for the tab of one
// container without the strip being fetched again.

/**
 * A tab of the strip is the element `[data-tab-id="{uuid}"]` under
 * `#tabs-area`; what it is called is said twice, by its `[data-tab-label]` text
 * and its `data-ctx-name`, which its context menu and the overflow list read.
 * Whether it is edited is shown by its `[data-tab-edited]` mark, hidden while
 * it is not.
 */
export class TabLabels {
  /** @type {ParentNode} */ #root

  /** @param {ParentNode} root  where the strip is rendered; `document` in the app */
  constructor(root) {
    this.#root = root
  }

  /**
   * Shows name on the tab of container uuid. An empty name, or a uuid no tab
   * holds, changes nothing.
   * @param {string} uuid
   * @param {string} name
   */
  rename(uuid, name) {
    if (!uuid || !name) return
    const tab = /** @type {HTMLElement|null} */ (
      this.#root.querySelector('#tabs-area [data-tab-id="' + CSS.escape(uuid) + '"]'))
    if (!tab) return
    tab.dataset.ctxName = name
    const label = tab.querySelector('[data-tab-label]')
    if (label) label.textContent = name
  }

  /**
   * Shows the tab of container uuid as edited, or not. A uuid no tab holds
   * changes nothing.
   * @param {string} uuid
   * @param {boolean} edited
   */
  markEdited(uuid, edited) {
    if (!uuid) return
    const mark = /** @type {HTMLElement|null} */ (
      this.#root.querySelector('#tabs-area [data-tab-id="' + CSS.escape(uuid) + '"] [data-tab-edited]'))
    if (mark) mark.hidden = !edited
  }

  /** @returns {string[]} the uuid of every tab the strip shows */
  shown() {
    return [...this.#root.querySelectorAll('#tabs-area [data-tab-id]')]
      .map((tab) => /** @type {HTMLElement} */ (tab).dataset.tabId || '')
      .filter(Boolean)
  }
}
