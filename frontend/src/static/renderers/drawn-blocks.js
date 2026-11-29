// @ts-check
// DrawnBlocks — the renderers of the blocks one mounted lens has drawn, by
// block id. A lens owns one for as long as it is mounted and hands it to every
// renderer it creates (BlockRenderer's `drawnBlocks` option); a renderer adds
// itself under its block's id when it renders and removes itself when it is
// destroyed. A child block drawn by its parent's renderer is here under its own
// id, exactly as a top-level block is.
//
// It holds no blocks and no marks: the model is the blocks, and this is what
// one lens drew of them.

/**
 * What a drawn block answers to. Every BlockRenderer is one; so is anything a
 * lens registers in a renderer's place for text it draws some other way.
 * @typedef {object} MarkDrawer
 * @property {(feature: string, marks: ReadonlyArray<import('../contract/container-update-listener.js').SieveTextMark>) => void} setTextMarks
 * @property {(feature: string, index: number|null, reveal: boolean) => void} showCurrentMark
 */

export class DrawnBlocks {
  /** @type {Map<string, MarkDrawer>} */ #byId = new Map()
  /** @type {Set<(id: string, drawer: MarkDrawer) => void>} */ #onAdded = new Set()

  /**
   * Records that `drawer` drew block `id`, replacing any earlier one, and tells
   * every watcher.
   * @param {string} id @param {MarkDrawer} drawer
   */
  add(id, drawer) {
    if (!id) return
    this.#byId.set(id, drawer)
    for (const listener of this.#onAdded) listener(id, drawer)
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
   * Tells `listener` of every drawer added from now on.
   * @param {(id: string, drawer: MarkDrawer) => void} listener
   * @returns {() => void} stops telling it
   */
  watch(listener) {
    this.#onAdded.add(listener)
    return () => { this.#onAdded.delete(listener) }
  }
}
