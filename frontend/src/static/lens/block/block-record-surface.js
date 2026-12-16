// @ts-check
// The one surface BlockLens has: each block of the container drawn as a record by
// its kind's renderer, or as a card naming the kind and the block's title when
// nothing draws that kind. It is redrawn whole on every change — a block
// container holds one block — and offers nothing to type into. The find result
// is drawn by the renderer of each block it names.

import { AbstractSurface } from '../abstract-surface.js'
import { BlockRecordView } from '../../renderers/block-record-view.js'
import { rendererStyles } from '../../renderers/renderer-style-registry.js'
import { DrawnBlocks } from '../../renderers/drawn-blocks.js'
import { MarkDelivery } from '../mark-delivery.js'
import { Feature } from '../../generated/bindings/sieve/sieve/domain/models.js'

export class BlockRecordSurface extends AbstractSurface {
  /** The mode this surface presents. */
  static MODE = 'block'

  static styles = /* css */ `
  .block-record {
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding: 16px 24px;
  }

  .block-record__card {
    display: flex;
    align-items: baseline;
    gap: 10px;
    padding: 10px 14px;
    border: 1px solid var(--theme-border2);
    border-radius: 4px;
    background: var(--theme-bg);
  }

  .block-record__kind {
    flex: 0 0 auto;
    font-family: var(--theme-monoFont);
    font-size: 0.75em;
    letter-spacing: 0.04em;
    color: var(--theme-accentPrimary);
  }

  .block-record__title {
    flex: 1 1 auto;
    color: var(--theme-text);
  }
`

  /** @type {string} */ #container
  /** @type {import('../../contract/ink-container-provider.js').InkPagePort|null} */ #inkPages
  /** @type {import('../../contract/lens-host.js').LensHost|null} */ #lensHost
  /** @type {HTMLElement|null} */ #root = null
  /** @type {BlockRecordView[]} */ #views = []
  /** @type {DrawnBlocks} the blocks every view drew, by id */ #drawn = new DrawnBlocks()
  /** @type {MarkDelivery} the find result, delivered to #drawn, and the reader's place in it */ #find = new MarkDelivery(this.#drawn, Feature.FeatureFind)

  /**
   * @param {string} container the uuid of the container drawn
   * @param {import('../../contract/ink-container-provider.js').InkPagePort|null} [inkPages] handed to every block's renderer
   * @param {import('../../contract/lens-host.js').LensHost|null} [lensHost] handed to every block's renderer
   */
  constructor(container, inkPages = null, lensHost = null) {
    super()
    this.#container = container
    this.#inkPages = inkPages
    this.#lensHost = lensHost
    rendererStyles.register(BlockRecordSurface)
  }

  /** @returns {string} */
  get mode() { return BlockRecordSurface.MODE }

  /** @returns {{ chars: number, lines: number, blockCount: number }} */
  stats() { return { chars: 0, lines: 0, blockCount: this.#views.length } }

  /**
   * Takes the find result whole and delivers it to the blocks the surface drew;
   * any other feature's is ignored. Nothing scrolls until the reader steps.
   * @override @param {string} feature
   * @param {Readonly<import('../../contract/container-update-listener.js').MarkResult>} result */
  setMarkResult(feature, result) {
    if (feature === Feature.FeatureFind) this.#find.setResult(result)
  }

  /** @override @returns {{current: number, total: number}} */
  findPosition() { return this.#find.position() }

  /**
   * Moves to the next (+1) or previous (-1) find mark, shows it as current and
   * brings it into view; the mark left is shown as current no longer.
   * @override @param {number} delta @returns {{current: number, total: number}}
   */
  findStep(delta) { return this.#find.step(delta) }

  /** @override */
  showFindMark() { this.#find.showCurrent() }

  /** @override */
  findMarkShown() { return this.#find.currentRevealed }

  /** @override @returns {Record<string, any>|null} the current find mark, with its block's id */
  currentFindMark() {
    const at = this.#find.current()
    return at ? { ...at.mark, blockId: at.blockId } : null
  }

  /** @param {HTMLElement} rootEl */
  mount(rootEl) {
    this.#root = document.createElement('div')
    this.#root.className = 'block-record'
    rootEl.appendChild(this.#root)
  }

  unmount() {
    this.#release()
    this.#find.destroy()
    if (this.#root) this.#root.remove()
    this.#root = null
  }

  /** @param {unknown} _change @param {any} provider */
  applyContainerChange(_change, provider) { this.paintContainer(provider) }

  /** @param {any} provider */
  paintContainer(provider) {
    const root = this.#root
    if (!root) return
    this.#release()
    root.replaceChildren()
    for (const id of provider.getOrder()) {
      const node = provider.getBlock(id)
      if (!node) continue
      const view = new BlockRecordView(this.#container, { drawnBlocks: this.#drawn, inkPages: this.#inkPages, lensHost: this.#lensHost })
      this.#views.push(view)
      root.appendChild(view.draw(node.kind, node.attrs) || this.#card(node.kind, node.attrs))
    }
  }

  flushPending() {}

  #release() {
    for (const view of this.#views) view.destroy()
    this.#views = []
  }

  /**
   * @param {string} kind @param {Record<string, any>} attrs
   * @returns {HTMLElement}
   */
  #card(kind, attrs) {
    const card = document.createElement('div')
    card.className = 'block-record__card'
    card.setAttribute('data-kind', kind)
    const label = document.createElement('span')
    label.className = 'block-record__kind'
    label.textContent = kind
    const title = document.createElement('span')
    title.className = 'block-record__title'
    title.textContent = String((attrs && attrs.title) || '')
    card.append(label, title)
    return card
  }
}
