// @ts-check

/** @typedef {import('../../../../renderers/block-renderer.js').BlockRenderer} BlockRenderer */

/**
 * The renderers one kind's node views have alive in any editor, by block id,
 * for the framework's entry points that name a block by its node alone (the
 * policy's Mod+Enter and expand chord, the context menu). One id can be drawn
 * by more than one editor at once, so each id holds a set, and find() prefers
 * the renderer inside the editor that asked.
 * @template {BlockRenderer} R
 */
export class LiveRenderers {
  /** @type {Map<string, Set<R>>} */ #byId = new Map()

  /** @param {string} id @param {R} r */
  track(id, r) {
    if (!id) return
    let set = this.#byId.get(id)
    if (!set) this.#byId.set(id, set = new Set())
    set.add(r)
  }

  /** @param {string} id @param {R} r */
  untrack(id, r) {
    const set = id ? this.#byId.get(id) : undefined
    if (!set) return
    set.delete(r)
    if (set.size === 0) this.#byId.delete(id)
  }

  /** @param {string} id @param {Element} [scope] @returns {R|null} */
  find(id, scope) {
    const set = id ? this.#byId.get(id) : undefined
    if (!set) return null
    let any = null
    for (const r of set) {
      if (scope && r.root && scope.contains(r.root)) return r
      any = any || r
    }
    return any
  }
}
