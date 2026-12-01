// @ts-check
// The ONE markdown-it instance every non-PM renderer fill (title, body) runs on.
//
// html:false — raw HTML embedded in markdown text renders as inert, escaped
// text, never live DOM. This is deliberately NOT the editor's own markdown-it
// instance, which runs html:true so ProseMirror's own HTML parsing/paste path
// works; that instance's output is filtered by the PM schema before it reaches
// the DOM, which is why html:true is safe THERE and unsafe here. Escaped raw
// HTML displaying as literal text in a title or body is the accepted trade.
// Two exceptions are admitted live, by TableSkeletonRule and nothing else: a line
// made only of the HTML skeleton TableMarkdown writes a table in, and a bare <br>.
//
// markdown-it-mark (the ==mark== extension) is `.use()`d here explicitly to
// match the editor's feature set, which gets it through a tiptap-markdown hook
// this standalone instance has no equivalent of.

import { T } from './vendor-libs.js'
import { storeFileSrc } from './asset-urls.js'

/** @type {any} */
let _md = null

/**
 * The sanctioned markdown-it instance — constructed lazily (once per module
 * lifetime) the first time a renderer actually fills a title/body, so a host
 * that never renders markdown never pays for the vendor bundle lookup.
 * @returns {any|null} null if the vendor bundle hasn't loaded T.MarkdownIt yet
 *   (unit tests with no vendor stub, or a host that hasn't wired T).
 */
export function sanctionedMarkdownIt() {
  if (_md) return _md
  if (!T.MarkdownIt) return null
  _md = new T.MarkdownIt({ html: false })
  if (T.markdownItMark) _md.use(T.markdownItMark)
  installStoreFileImageRule(_md)
  new TableSkeletonRule().installOn(_md)
  return _md
}

/**
 * Points a relative image at the store's file route as it renders. A rendered
 * fill is injected into the app shell, so `![](diagrams/flow.png)` would
 * otherwise be resolved against the shell's own URL and 404. Only the RENDERED
 * attribute changes — this instance never writes markdown back.
 * @param {any} md the markdown-it instance to rule
 */
function installStoreFileImageRule(md) {
  var inherited = md.renderer.rules.image
  md.renderer.rules.image = function (tokens, idx, options, env, self) {
    var attrs = tokens[idx].attrs || []
    var i = tokens[idx].attrIndex('src')
    if (i >= 0) attrs[i][1] = storeFileSrc(attrs[i][1])
    return inherited
      ? inherited(tokens, idx, options, env, self)
      : self.renderToken(tokens, idx, options)
  }
}

/**
 * Admits, live, exactly the raw HTML that `TableMarkdown` writes: the table
 * skeleton it uses for a table a pipe row cannot hold, and the `<br>` a hard
 * break in a pipe cell is written as. The block rule accepts a line only when
 * the whole line is skeleton tags; a cell's markdown between those lines is
 * parsed as ordinary markdown, and the browser assembles the table around it.
 * The only attributes admitted are numeric `colspan`/`rowspan`. Any other raw
 * HTML stays escaped.
 */
export class TableSkeletonRule {
  /** A whole line of skeleton tags, nothing else. @type {RegExp} */
  static LINE = /^(?:<\/?(?:table|tr)>|<(?:td|th)(?: (?:colspan|rowspan)="\d{1,3}")*>|<\/(?:td|th)>)+$/

  /** A bare line break at the start of the input. @type {RegExp} */
  static BREAK = /^<br ?\/?>/

  /** Puts both rules on `md`, ahead of markdown-it's own (inert) HTML rules.
   *  @param {any} md the markdown-it instance */
  installOn(md) {
    md.block.ruler.before('html_block', 'table_skeleton', this.#blockRule.bind(this), {
      alt: ['paragraph', 'reference', 'blockquote'],
    })
    md.inline.ruler.before('html_inline', 'table_skeleton_br', this.#inlineRule.bind(this))
  }

  /** @param {any} state @param {number} startLine @param {number} _endLine @param {boolean} silent
   *  @returns {boolean} */
  #blockRule(state, startLine, _endLine, silent) {
    if (state.sCount[startLine] - state.blkIndent >= 4) return false
    const line = state.src.slice(state.bMarks[startLine] + state.tShift[startLine], state.eMarks[startLine]).trimEnd()
    if (!TableSkeletonRule.LINE.test(line)) return false
    if (silent) return true
    state.line = startLine + 1
    const token = state.push('html_block', '', 0)
    token.map = [startLine, state.line]
    token.content = line + '\n'
    return true
  }

  /** @param {any} state @param {boolean} silent @returns {boolean} */
  #inlineRule(state, silent) {
    if (state.src.charCodeAt(state.pos) !== 0x3C) return false
    const match = TableSkeletonRule.BREAK.exec(state.src.slice(state.pos))
    if (!match) return false
    if (!silent) state.push('html_inline', '', 0).content = '<br>'
    state.pos += match[0].length
    return true
  }
}

/**
 * Renders markdown text via the sanctioned instance. Falls back to HTML-escaped
 * plain text (a textContent round-trip) when the vendor MarkdownIt export is
 * unavailable, so a missing vendor bundle never means "raw text reaches
 * innerHTML unescaped".
 * @param {string} text
 * @returns {string} HTML string, safe to assign to innerHTML
 */
export function renderSanctionedMarkdown(text) {
  var md = sanctionedMarkdownIt()
  try {
    if (md) return md.render((text || '').trim())
  } catch (_) {
    console.log('Failed to render markdown')
  }
  var div = document.createElement('div')
  div.textContent = text || ''
  return div.innerHTML
}
