// @ts-check
// DrawnBlocks — the renderers of the blocks one mounted lens has drawn, by
// block id. A lens owns one for as long as it is mounted and hands it to every
// renderer it creates (BlockRenderer's `drawnBlocks` option); a renderer adds
// itself under its block's id when it first renders, says it drew again when
// it renders again, and removes itself when it is destroyed. A child block
// drawn by its parent's renderer is here under its own id, exactly as a
// top-level block is.
//
// It holds no blocks and no marks: the model is the blocks, and this is what
// one lens drew of them.

/**
 * What a drawn block answers to. Every BlockRenderer is one; so is anything a
 * lens registers in a renderer's place for text it draws some other way.
 * @typedef {object} MarkDrawer
 * @property {(feature: string, marks: ReadonlyArray<import('../contract/container-update-listener.js').SieveTextMark>) => void} setTextMarks
 * @property {(feature: string, index: number|null, reveal: boolean) => void} showCurrentMark
 * @property {string} [markedText] the drawn text its marks are found in; '' or absent when it draws none
 */

export class DrawnBlocks {
  /** @type {Map<string, MarkDrawer>} */ #byId = new Map()
  /** @type {Set<(id: string, drawer: MarkDrawer) => void>} */ #watchers = new Set()

  /**
   * Records that `drawer` drew block `id`, replacing any earlier one, and tells
   * every watcher.
   * @param {string} id @param {MarkDrawer} drawer
   */
  add(id, drawer) {
    if (!id) return
    this.#byId.set(id, drawer)
    this.#tell(id, drawer)
  }

  /**
   * Tells every watcher that what drew block `id` drew it again, over DOM that
   * holds none of what it painted before. Nothing is told when nothing drew it.
   * @param {string} id
   */
  redrawn(id) {
    const drawer = id ? this.#byId.get(id) : undefined
    if (drawer) this.#tell(id, drawer)
  }

  /**
   * Forgets `drawer` for block `id`. A drawer that has since been replaced
   * leaves its replacement in place.
   * @param {string} id @param {MarkDrawer} drawer
   */
  remove(id, drawer) {
    if (this.#byId.get(id) === drawer) this.#byId.delete(id)
  }

  /** What drew block `id`, or null. @param {string} id @returns {MarkDrawer|null} */
  of(id) { return this.#byId.get(id) || null }

  /**
   * Tells `listener` of every drawer added, and every drawer that drew again,
   * from now on.
   * @param {(id: string, drawer: MarkDrawer) => void} listener
   * @returns {() => void} stops telling it
   */
  watch(listener) {
    this.#watchers.add(listener)
    return () => { this.#watchers.delete(listener) }
  }

  /** @param {string} id @param {MarkDrawer} drawer */
  #tell(id, drawer) {
    for (const listener of this.#watchers) listener(id, drawer)
  }
}
