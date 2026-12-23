// @ts-check
// sanctioned-markdown.test.js — DoD coverage for
// renderers/sanctioned-markdown.js, the dedicated html:false
// markdown-it instance every renderer fill (title, body) runs on
// (docs/design/archive/specs/2026-07-20-block-renderer-extraction.md §Content lanes
// / §Body/title pull-back — DEFECT SEC-B, issue #48). Uses the REAL
// markdown-it / markdown-it-mark packages (not a mock) so this suite would
// actually fail if the sanctioned instance ever regressed to html:true or
// lost the mark plugin.
import { describe, it, expect, beforeEach, vi } from 'vitest'
import MarkdownIt from 'markdown-it'
// markdown-it-mark ships no type declarations (a plain-JS plugin package).
// @ts-ignore — TS7016, no .d.ts for this module
import markdownItMark from 'markdown-it-mark'

describe('sanctioned-markdown', () => {
  beforeEach(() => {
    // The semicolon after resetModules() is load-bearing: without it, ASI
    // does NOT insert one before the next line's leading `(...)` cast, so the
    // parser would read `vi.resetModules()(globalThis)...` as one call chain.
    vi.resetModules();
    /** @type {any} */ (globalThis).TipTap = /** @type {any} */ (globalThis).TipTap || {}
    Object.assign(/** @type {any} */ (globalThis).TipTap, { MarkdownIt, markdownItMark })
  })

  it('preserves markdown feature parity: emphasis, inline code, links, ==mark==', async () => {
    const { renderSanctionedMarkdown } = await import('../src/static/renderers/sanctioned-markdown.js')
    const html = renderSanctionedMarkdown('*em* `code` [link](https://example.com) ==marked==')
    expect(html).toContain('<em>em</em>')
    expect(html).toContain('<code>code</code>')
    expect(html).toContain('<a href="https://example.com">link</a>')
    expect(html).toContain('<mark>marked</mark>')
  })

  it('SECURITY (DEFECT SEC-B, #48): html:false — raw HTML embedded in markdown text renders escaped/inert, never live DOM', async () => {
    const { renderSanctionedMarkdown } = await import('../src/static/renderers/sanctioned-markdown.js')
    const hostile = 'before <img src=x onerror="window.__pwned = true"> after'
    const html = renderSanctionedMarkdown(hostile)
    expect(html).not.toContain('<img')
    expect(html).toContain('&lt;img')
  })

  it('SECURITY (DEFECT SEC-B, #48): a <script> tag embedded in markdown text also renders inert', async () => {
    const { renderSanctionedMarkdown } = await import('../src/static/renderers/sanctioned-markdown.js')
    const html = renderSanctionedMarkdown('<script>window.__pwned2 = true</script>')
    expect(html).not.toContain('<script>')
    expect(html).toContain('&lt;script&gt;')
  })

  // The exact text TableMarkdown writes for each table it cannot write as a pipe table.
  it.each([
    ['no header row', '<table>\n<tr><td>\n\na\n\n</td><td>\n\nb\n\n</td></tr>\n</table>', 2],
    ['a cell with two paragraphs', '<table>\n<tr><th>\n\nH\n\n</th></tr>\n<tr><td>\n\none\n\ntwo\n\n</td></tr>\n</table>', 2],
    ['a fence in a cell', '<table>\n<tr><th>\n\nH\n\n</th></tr>\n<tr><td>\n\n```json\n{"id": 1}\n```\n\n</td></tr>\n</table>', 2],
    ['merged cells', '<table>\n<tr><th colspan="2">\n\nH\n\n</th></tr>\n<tr><td rowspan="2">\n\na\n\n</td><td>\n\nb\n\n</td></tr>\n<tr><td>\n\nc\n\n</td></tr>\n</table>', 4],
  ])('draws the HTML skeleton TableMarkdown writes for %s as a live table, its cells still markdown', async (_name, markdown, cells) => {
    const { renderSanctionedMarkdown } = await import('../src/static/renderers/sanctioned-markdown.js')
    const html = renderSanctionedMarkdown(markdown)
    expect(html).not.toContain('&lt;')
    const host = document.createElement('div')
    host.innerHTML = html
    expect(host.querySelectorAll('table').length).toBe(1)
    expect(host.querySelectorAll('td, th').length).toBe(cells)
    expect(host.querySelector('td p, th p')).not.toBeNull()
  })

  it('draws the skeleton\'s spans, and a fence in a cell as code', async () => {
    const { renderSanctionedMarkdown } = await import('../src/static/renderers/sanctioned-markdown.js')
    const host = document.createElement('div')
    host.innerHTML = renderSanctionedMarkdown('<table>\n<tr><td colspan="2">\n\n```json\n{"id": 1}\n```\n\n</td></tr>\n</table>')
    expect(host.querySelector('td')?.getAttribute('colspan')).toBe('2')
    expect(host.querySelector('td pre code')?.textContent).toBe('{"id": 1}\n')
  })

  it('draws a <br> in a pipe cell as a line break', async () => {
    const { renderSanctionedMarkdown } = await import('../src/static/renderers/sanctioned-markdown.js')
    const host = document.createElement('div')
    host.innerHTML = renderSanctionedMarkdown('| H |\n| --- |\n| one<br>two |')
    expect(host.querySelector('td br')).not.toBeNull()
    expect(host.querySelector('td')?.textContent).toBe('onetwo')
  })

  it.each([
    ['a table tag carrying a handler', '<table onclick="window.__pwned = true">\n<tr><td>\n\nx\n\n</td></tr>\n</table>', '&lt;table onclick'],
    ['a cell carrying a style', '<table>\n<tr><td style="color:red">\n\nx\n\n</td></tr>\n</table>', '&lt;td style'],
    ['a span that is not a number', '<table>\n<tr><td colspan="x" onclick="y">\n\nx\n\n</td></tr>\n</table>', '&lt;td colspan'],
    ['a skeleton tag mid-line in prose', 'see <table> here', 'see &lt;table&gt; here'],
    ['a skeleton line with prose after it', '<table>hi', '&lt;table&gt;hi'],
    ['a script beside a skeleton tag', '<tr><script>window.__pwned = true</script>', '&lt;script&gt;'],
    ['a br carrying a handler', 'a<br onclick="x">b', '&lt;br onclick'],
    ['other inline HTML', '<b>hi</b> <table>', '&lt;b&gt;hi&lt;/b&gt; &lt;table&gt;'],
    ['a u carrying a handler', '<u onclick="x">hi</u>', '&lt;u onclick'],
    ['an unmatched u', 'a <u>b', 'a &lt;u&gt;b'],
    ['a u closed only in the next paragraph', 'a <u>b\n\nc</u>', 'a &lt;u&gt;b'],
  ])('SECURITY (DEFECT SEC-B, #48): %s stays escaped — only the bare skeleton, <br> and a <u> pair are admitted', async (_name, markdown, escaped) => {
    const { renderSanctionedMarkdown } = await import('../src/static/renderers/sanctioned-markdown.js')
    const html = renderSanctionedMarkdown(markdown)
    expect(html).toContain(escaped)
    expect(html).not.toMatch(/<(script|b>|[a-z]+ (onclick|style))/)
  })

  it.each([
    ['a tight list', '- [ ] buy milk\n- [x] eggs', [false, true]],
    ['a loose list', '- [ ] buy milk\n\n- [X] eggs', [false, true]],
    ['an empty item', '- [ ]\n- [x] eggs', [false, true]],
  ])('draws %s of boxed items as the editor\'s task list, each box disabled', async (_name, markdown, checked) => {
    const { renderSanctionedMarkdown } = await import('../src/static/renderers/sanctioned-markdown.js')
    const host = document.createElement('div')
    host.innerHTML = renderSanctionedMarkdown(markdown)
    expect(host.querySelector('ul')?.getAttribute('data-type')).toBe('taskList')
    const items = [...host.querySelectorAll('li[data-type="taskItem"]')]
    expect(items.map((li) => li.getAttribute('data-checked'))).toEqual(checked.map(String))
    const boxes = /** @type {HTMLInputElement[]} */ ([...host.querySelectorAll('li > label > input[type="checkbox"]')])
    expect(boxes.map((b) => b.checked)).toEqual(checked)
    expect(boxes.every((b) => b.disabled)).toBe(true)
    expect(host.querySelectorAll('li > div').length).toBe(checked.length)
    expect(host.textContent).not.toMatch(/\[[ xX]\]/)
  })

  it('judges a nested list on its own items, and keeps an item\'s text markdown', async () => {
    const { renderSanctionedMarkdown } = await import('../src/static/renderers/sanctioned-markdown.js')
    const host = document.createElement('div')
    host.innerHTML = renderSanctionedMarkdown('- plain\n  - [x] **done**\n  - [ ] todo')
    const [outer, inner] = host.querySelectorAll('ul')
    expect(outer.hasAttribute('data-type')).toBe(false)
    expect(inner.getAttribute('data-type')).toBe('taskList')
    expect(inner.querySelector('li > div strong')?.textContent).toBe('done')
  })

  it('leaves a mixed list as bullets, its boxes as text', async () => {
    const { renderSanctionedMarkdown } = await import('../src/static/renderers/sanctioned-markdown.js')
    const host = document.createElement('div')
    host.innerHTML = renderSanctionedMarkdown('- [ ] buy milk\n- eggs')
    expect(host.querySelector('[data-type]')).toBeNull()
    expect(host.querySelector('input')).toBeNull()
    expect(host.textContent).toContain('[ ] buy milk')
  })

  it('draws a bare <u>…</u> pair as underline, its text still markdown', async () => {
    const { renderSanctionedMarkdown } = await import('../src/static/renderers/sanctioned-markdown.js')
    const host = document.createElement('div')
    host.innerHTML = renderSanctionedMarkdown('a <u>very **bold**</u> word')
    expect(host.querySelector('u strong')?.textContent).toBe('bold')
    expect(host.querySelector('u')?.textContent).toBe('very bold')
  })

  it('falls back to HTML-escaped plain text when the vendor MarkdownIt export is unavailable', async () => {
    delete /** @type {any} */ (globalThis).TipTap.MarkdownIt
    const { renderSanctionedMarkdown } = await import('../src/static/renderers/sanctioned-markdown.js')
    const html = renderSanctionedMarkdown('<script>alert(1)</script>')
    expect(html).not.toContain('<script>')
    expect(html).toBe('&lt;script&gt;alert(1)&lt;/script&gt;')
  })

  it('points a relative image src at the store file route, and leaves every other src alone', async () => {
    const { renderSanctionedMarkdown } = await import('../src/static/renderers/sanctioned-markdown.js')
    // A rendered fill is injected into the app shell, so a relative src would
    // otherwise be resolved against the shell's own URL and 404.
    expect(renderSanctionedMarkdown('![d](diagrams/flow.png)'))
      .toContain('src="/ui/files/diagrams/flow.png"')
    expect(renderSanctionedMarkdown('![a](/ui/assets/doc-1/pic.png)'))
      .toContain('src="/ui/assets/doc-1/pic.png"')
    expect(renderSanctionedMarkdown('![r](https://example.com/x.png)'))
      .toContain('src="https://example.com/x.png"')
  })

  it('keeps the image alt text markdown-it produced (the rule delegates, it does not re-render)', async () => {
    const { renderSanctionedMarkdown } = await import('../src/static/renderers/sanctioned-markdown.js')
    expect(renderSanctionedMarkdown('![the flow](diagrams/flow.png "t")'))
      .toContain('alt="the flow"')
  })

  it('sanctionedMarkdownIt() constructs the instance lazily and caches it (register the mark plugin exactly once)', async () => {
    const useSpy = vi.spyOn(MarkdownIt.prototype, 'use')
    const { sanctionedMarkdownIt } = await import('../src/static/renderers/sanctioned-markdown.js')
    const first = sanctionedMarkdownIt()
    const second = sanctionedMarkdownIt()
    expect(first).toBe(second)
    expect(useSpy).toHaveBeenCalledTimes(1)
    useSpy.mockRestore()
  })
})
