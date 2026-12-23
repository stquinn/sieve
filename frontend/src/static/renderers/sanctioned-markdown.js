// @ts-check
// The ONE markdown-it instance every non-PM renderer fill (title, body) runs on.
//
// html:false — raw HTML embedded in markdown text renders as inert, escaped
// text, never live DOM. This is deliberately NOT the editor's own markdown-it
// instance, which runs html:true so ProseMirror's own HTML parsing/paste path
// works; that instance's output is filtered by the PM schema before it reaches
// the DOM, which is why html:true is safe THERE and unsafe here. Escaped raw
// HTML displaying as literal text in a title or body is the accepted trade.
// Three exceptions are admitted live, by EditorHtmlRule and nothing else: a line
// made only of the HTML skeleton TableMarkdown writes a table in, a bare <br>,
// and a bare <u>…</u> pair. TaskListRule writes the task list markup itself.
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
  new EditorHtmlRule().installOn(_md)
  new TaskListRule().installOn(_md)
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
 * Admits, live, exactly the raw HTML the editor's markdown writes: the table
 * skeleton `TableMarkdown` uses for a table a pipe row cannot hold, the `<br>`
 * a hard break in a pipe cell is written as, and the `<u>…</u>` an underline
 * is written as. The block rule accepts a line only when the whole line is
 * skeleton tags; a cell's markdown between those lines is parsed as ordinary
 * markdown, and the browser assembles the table around it. The only attributes
 * admitted are numeric `colspan`/`rowspan`. An underline is admitted only as a
 * bare `<u>` with its bare `</u>` later in the same inline run, and what lies
 * between is parsed as markdown. Any other raw HTML stays escaped.
 */
export class EditorHtmlRule {
  /** A whole line of skeleton tags, nothing else. @type {RegExp} */
  static LINE = /^(?:<\/?(?:table|tr)>|<(?:td|th)(?: (?:colspan|rowspan)="\d{1,3}")*>|<\/(?:td|th)>)+$/

  /** A bare line break at the start of the input. @type {RegExp} */
  static BREAK = /^<br ?\/?>/

  /** The bare tags that open and close an underline. */
  static U_OPEN = '<u>'
  static U_CLOSE = '</u>'

  /** Puts the rules on `md`, ahead of markdown-it's own (inert) HTML rules.
   *  @param {any} md the markdown-it instance */
  installOn(md) {
    md.block.ruler.before('html_block', 'table_skeleton', this.#blockRule.bind(this), {
      alt: ['paragraph', 'reference', 'blockquote'],
    })
    md.inline.ruler.before('html_inline', 'table_skeleton_br', this.#breakRule.bind(this))
    md.inline.ruler.before('html_inline', 'underline', this.#underlineRule.bind(this))
  }

  /** @param {any} state @param {number} startLine @param {number} _endLine @param {boolean} silent
   *  @returns {boolean} */
  #blockRule(state, startLine, _endLine, silent) {
    if (state.sCount[startLine] - state.blkIndent >= 4) return false
    const line = state.src.slice(state.bMarks[startLine] + state.tShift[startLine], state.eMarks[startLine]).trimEnd()
    if (!EditorHtmlRule.LINE.test(line)) return false
    if (silent) return true
    state.line = startLine + 1
    const token = state.push('html_block', '', 0)
    token.map = [startLine, state.line]
    token.content = line + '\n'
    return true
  }

  /** @param {any} state @param {boolean} silent @returns {boolean} */
  #breakRule(state, silent) {
    if (state.src.charCodeAt(state.pos) !== 0x3C) return false
    const match = EditorHtmlRule.BREAK.exec(state.src.slice(state.pos))
    if (!match) return false
    if (!silent) state.push('html_inline', '', 0).content = '<br>'
    state.pos += match[0].length
    return true
  }

  /** A `<u>` at the caret whose `</u>` closes it before the run ends: both tags
   *  are emitted live and the text between is tokenized as inline markdown.
   *  @param {any} state @param {boolean} silent @returns {boolean} */
  #underlineRule(state, silent) {
    const open = EditorHtmlRule.U_OPEN
    const close = EditorHtmlRule.U_CLOSE
    if (!state.src.startsWith(open, state.pos)) return false
    const start = state.pos + open.length
    const end = state.src.indexOf(close, start)
    if (end < 0 || end + close.length > state.posMax) return false
    if (!silent) {
      const max = state.posMax
      state.push('html_inline', '', 0).content = open
      state.pos = start
      state.posMax = end
      state.md.inline.tokenize(state)
      state.posMax = max
      state.push('html_inline', '', 0).content = close
    }
    state.pos = end + close.length
    return true
  }
}

/**
 * Draws a bullet list whose every item opens with `[ ]`, `[x]` or `[X]` as the
 * editor's own task list: `ul[data-type="taskList"]` holding
 * `li[data-type="taskItem"][data-checked]`, each a `label` with a disabled
 * checkbox followed by a `div` with the item's content. That is the markup the
 * editor's `TaskItem` parses and the typeset styles draw. Each list is judged
 * on its own items, so a nested list may be a task list inside a bullet list
 * or the reverse; a list with any item that does not open with a box stays
 * bullets.
 */
export class TaskListRule {
  /** An item's opening box, and the space after it. @type {RegExp} */
  static BOX = /^\[([ xX])\](?:[ \t]+|$)/

  /** Puts the rule on `md`, after the block parse and before the inline one,
   *  so the box is gone from an item's text before it is read as markdown.
   *  @param {any} md the markdown-it instance */
  installOn(md) {
    md.core.ruler.before('inline', 'task_list', this.#coreRule.bind(this))
  }

  /** @param {any} state */
  #coreRule(state) {
    const tokens = state.tokens
    for (let i = tokens.length - 1; i >= 0; i--) {
      if (tokens[i].type === 'bullet_list_open') this.#convert(tokens, i)
    }
  }

  /** The inline token that opens each direct item of the list at `open`, or
   *  null when any item does not open with a box.
   *  @param {any[]} tokens @param {number} open @returns {number[]|null} items' list_item_open indexes */
  #taskItems(tokens, open) {
    const level = tokens[open].level
    /** @type {number[]} */
    const items = []
    for (let i = open + 1; i < tokens.length; i++) {
      const t = tokens[i]
      if (t.level === level && t.type === 'bullet_list_close') return items
      if (t.level !== level + 1 || t.type !== 'list_item_open') continue
      const inline = tokens[i + 2]
      if (tokens[i + 1].type !== 'paragraph_open' || !inline || inline.type !== 'inline') return null
      if (!TaskListRule.BOX.test(inline.content)) return null
      items.push(i)
    }
    return null
  }

  /** Rewrites the list at `open` as a task list when every item opens with a box.
   *  @param {any[]} tokens @param {number} open */
  #convert(tokens, open) {
    const items = this.#taskItems(tokens, open)
    if (!items || items.length === 0) return
    tokens[open].attrSet('data-type', 'taskList')
    const Token = tokens[open].constructor
    for (let n = items.length - 1; n >= 0; n--) {
      const at = items[n]
      const item = tokens[at]
      const inline = tokens[at + 2]
      const box = TaskListRule.BOX.exec(inline.content)
      const checked = !!box && box[1] !== ' '
      inline.content = inline.content.slice(box ? box[0].length : 0)
      item.attrSet('data-type', 'taskItem')
      item.attrSet('data-checked', String(checked))
      let close = at + 1
      while (!(tokens[close].type === 'list_item_close' && tokens[close].level === item.level)) close++
      tokens.splice(close, 0, TaskListRule.#html(Token, '</div>'))
      tokens.splice(at + 1, 0, TaskListRule.#html(Token,
        '<label><input type="checkbox"' + (checked ? ' checked' : '') + ' disabled><span></span></label><div>'))
    }
  }

  /** A raw-HTML block token this rule writes itself.
   *  @param {any} Token markdown-it's token class @param {string} content @returns {any} */
  static #html(Token, content) {
    const token = new Token('html_block', '', 0)
    token.content = content
    return token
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
