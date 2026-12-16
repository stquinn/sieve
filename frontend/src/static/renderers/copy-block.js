// @ts-check
// Puts blocks on the clipboard, so a paste into a note makes the same blocks and a
// paste anywhere else is their text. It needs a block's kind, its attrs and the
// container it is in, and nothing of what draws it: a note's copy and a chat's
// write the same views through it.

/** The prefix of the view that is a block itself: `sieve/<kind>`, its attrs as JSON. */
const VIEW_PREFIX = 'sieve/'

/** The view that is the copied blocks in order, one set of entries for each. */
const SLICE_VIEW = 'sieve/slice'

/**
 * One view of a block, as the backend's paste matchers read it.
 * @typedef {import('../generated/bindings/sieve/sieve/block/models.js').ContentEntry} ContentEntry
 */

/**
 * One copied item: its views, whether it is a block copied whole rather than some
 * of its characters, and whether it is a sieve block rather than native prose.
 * @typedef {{entries: ContentEntry[], whole: boolean, sieve: boolean}} CopiedItem
 */

/**
 * What a copy puts on the clipboard: the text any application reads, and the
 * items a note makes blocks of.
 * @typedef {{plain: string, html?: string, items: CopiedItem[]}} BlockCopy
 */

export class BlockClipboard {
  /**
   * The view that is a block itself: every attr it holds.
   * @param {string} kind
   * @param {Readonly<Record<string, any>>} attrs
   * @param {string} [container] the uuid of the container it is copied out of, so a
   *   paste elsewhere can still read what its attrs name relative to that container
   * @returns {ContentEntry}
   */
  static viewOf(kind, attrs, container) {
    /** @type {ContentEntry} */
    const view = { mimeType: VIEW_PREFIX + kind, content: JSON.stringify(attrs) }
    if (container) view.context = { container }
    return view
  }

  /**
   * Writes a copy's views onto a copy event's `clipboardData`. An item that is
   * only characters has no view of its own, so a copy of nothing else is text.
   * @param {DataTransfer} clipboardData
   * @param {BlockCopy} copy
   */
  static write(clipboardData, copy) {
    clipboardData.setData('text/plain', copy.plain)
    if (copy.html !== undefined) clipboardData.setData('text/html', copy.html)
    const items = copy.items
    if (!items.some((item) => item.whole)) return
    clipboardData.setData(SLICE_VIEW, JSON.stringify(items.map((item) => item.entries)))
    // A single whole sieve block also exposes the rest of its ContentEntry array,
    // so a cross-context paste hits the same backend matchers. Not its text views:
    // setData replaces, and those were written above.
    if (items.length !== 1 || !items[0].sieve) return
    for (const entry of items[0].entries) {
      if (entry.mimeType === 'text/plain' || entry.mimeType === 'text/html') continue
      clipboardData.setData(entry.mimeType, entry.content)
    }
  }

  /**
   * Copies whole blocks with no selection to copy from, as a Copy button does.
   * Prose alone is its text, so nothing is written for it. Only a copy event can
   * carry a `sieve/` type, so this runs the browser's copy and answers it; call it
   * inside the user's gesture. WebKit runs a copy over no selection only when
   * `beforecopy` is claimed, and reports a copy a listener answered as failed, so
   * being answered is what counts.
   * @param {string} plain the blocks' text
   * @param {ReadonlyArray<{kind: string, attrs?: Record<string, any>}>} blocks
   * @param {string} container the uuid of the container the blocks are in
   * @returns {boolean} whether the copy was written; when not, `plain` is the copy
   */
  static copyBlocks(plain, blocks, container) {
    if (!blocks.some((block) => block.kind !== 'prose') || typeof document.execCommand !== 'function') return false
    const items = blocks.map((block) => ({
      entries: [BlockClipboard.viewOf(block.kind, block.attrs || {}, container)], whole: true, sieve: block.kind !== 'prose',
    }))
    let written = false
    const claim = (/** @type {Event} */ e) => e.preventDefault()
    const answer = (/** @type {ClipboardEvent} */ e) => {
      if (!e.clipboardData) return
      e.preventDefault()
      e.stopImmediatePropagation()
      BlockClipboard.write(e.clipboardData, { plain, items })
      written = true
    }
    document.addEventListener('beforecopy', claim, true)
    document.addEventListener('copy', answer, true)
    try { document.execCommand('copy') } finally {
      document.removeEventListener('beforecopy', claim, true)
      document.removeEventListener('copy', answer, true)
    }
    return written
  }
}
