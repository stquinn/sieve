// @ts-check
// The shipping task item: TipTap's `taskItem`, whose checkbox is disabled while
// the item sits inside a read-only region (an ai-block's answer, a web clip).
// A tick there would change the drawn body and never be saved, and the
// region's `readOnlyText` wall does not stop it: a checkbox is a DOM control,
// not typed text.

import { T } from './tiptap-vendor.js'
import { isReadOnlyRegion } from '../interaction-policy.js'

export class ReadOnlyTaskItem {
  /** Whether the node at `pos` in `doc` has a read-only region among its ancestors.
   *  @param {any} doc @param {number|undefined} pos @returns {boolean} */
  static inReadOnlyRegion(doc, pos) {
    if (typeof pos !== 'number' || pos < 0 || pos > doc.content.size) return false
    const $pos = doc.resolve(pos)
    for (let d = $pos.depth; d > 0; d--) {
      if (isReadOnlyRegion($pos.node(d).type.name)) return true
    }
    return false
  }

  /** The `taskItem` node, nested items allowed.
   *  @returns {any} */
  static node() {
    return T.TaskItem.extend({
      addNodeView() {
        const inherited = this.parent && this.parent()
        if (!inherited) return null
        return (/** @type {any} */ props) => {
          const view = inherited(props)
          const checkbox = view.dom.querySelector('input[type="checkbox"]')
          if (!checkbox) return view
          const lock = () => {
            checkbox.disabled = ReadOnlyTaskItem.inReadOnlyRegion(props.editor.state.doc, props.getPos())
          }
          lock()
          const update = view.update
          view.update = (/** @type {any} */ node, /** @type {any[]} */ ...rest) => {
            const ok = update(node, ...rest)
            if (ok) lock()
            return ok
          }
          return view
        }
      },
    }).configure({ nested: true })
  }
}
