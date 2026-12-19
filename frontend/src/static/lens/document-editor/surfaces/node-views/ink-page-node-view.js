// @ts-check
// The NodeView adapter for the 'ink-page' kind. Everything a page draws — its
// header, the Page / Transcript toggle, expand, Transcribe, its transcript —
// belongs to InkPageRenderer, which this file holds by composition. What lives
// here is what speaks ProseMirror: the schema data, the interaction policy and
// its Mod+Enter, the context menu's own items and its Transcribe item, the
// renderer each node shows, and the answer to the renderer's open, which hands
// the page's address to the lens host's desktop. A page is an atom: its transcript is read, never edited, here.

import { registerSieveRenderer, sieveBlockFor } from '../sieve-block-extension.js'
import { InkPageRenderer } from '../../../../renderers/ink-page-renderer.js'
import { LiveRenderers } from './live-renderers.js'
import { INERT_LENS_HOST } from '../../../../contract/lens-host.js'
import { SieveIcons } from '../../../../base/icons.js'

/** One page's NodeView: the renderer drawing it, given each node it becomes. */
class InkPageView {
  /** @type {InkPageRenderer} */ #renderer
  /** @type {any} the framework's per-block handle */ #ctx
  /** @type {LiveRenderers<InkPageRenderer>} */ #live
  /** @type {string} */ #id
  /** @type {string} the address of the page the renderer's link was taken for */ #origin

  /**
   * @param {any} node the page's node
   * @param {any} ctx the framework's per-block handle: provider, renderOptions, getEditor
   * @param {LiveRenderers<InkPageRenderer>} live where the renderer is tracked while it draws
   */
  constructor(node, ctx, live) {
    this.#ctx = ctx
    this.#live = live
    this.#id = String(node.attrs.id || '')
    this.#origin = String(node.attrs.origin || '')
    const editor = ctx && typeof ctx.getEditor === 'function' ? ctx.getEditor() : null
    const options = Object.assign({}, ctx && ctx.renderOptions, { container: (editor && editor.uuid) || '' })
    this.#renderer = new InkPageRenderer(this.#blockFor(node), (ctx && ctx.provider) || null, undefined, options)
    this.#renderer.render()
    const lensHost = (ctx && ctx.renderOptions && ctx.renderOptions.lensHost) || INERT_LENS_HOST
    this.#renderer.onOpen((target) => { lensHost.tabs.open(target.uri) })
    live.track(this.#id, this.#renderer)
  }

  /** @returns {HTMLElement} */
  get dom() { return /** @type {HTMLElement} */ (this.#renderer.root) }

  /** @returns {InkPageRenderer} the renderer drawing the page */
  get renderer() { return this.#renderer }

  /**
   * Takes a newer node of the same block naming the same page. Any other node is
   * refused, so it gets a view of its own: the renderer holds the link and sheet
   * of the page its block named when it was built, and would go on drawing that
   * page under the other node.
   * @param {any} node @returns {boolean}
   */
  update(node) {
    if (node.type.name !== InkPageNodeView.NODE) return false
    if (String(node.attrs.id || '') !== this.#id || String(node.attrs.origin || '') !== this.#origin) return false
    this.#renderer.update(this.#blockFor(node))
    return true
  }

  /** The renderer redraws its own subtree; nothing in it is ProseMirror's. @returns {boolean} */
  ignoreMutation() { return true }

  destroy() {
    this.#live.untrack(this.#id, this.#renderer)
    this.#renderer.destroy()
  }

  /** @param {any} node */
  #blockFor(node) { return sieveBlockFor(node, undefined, this.#ctx && this.#ctx.provider) }
}

/** The ink-page kind's adapter (SieveBlockAdapter). */
class InkPageNodeView {
  /** The page's node type. */
  static NODE = 'sieve-ink-page'

  /** What the page's own menu items say. */
  static Words = Object.freeze({ SHOW_PAGE: 'Show page', SHOW_TRANSCRIPT: 'Show transcript', COPY_TRANSCRIPT: 'Copy transcript' })

  /** @type {LiveRenderers<InkPageRenderer>} */ #live = new LiveRenderers()

  interactionPolicy = Object.freeze({ caretStop: true, modEnterTogglesMode: true, expandable: true })

  nodeConfig = Object.freeze({ atom: true, selectable: true, draggable: false })

  /** The page whole converts from its sieve/ink-page view: its text view is its transcript, which is
   *  an element's to convert (heldElementAt), never the page's. */
  convertsWhole = true

  /**
   * The element of the page's transcript drawn at `target`: its kind and attrs, the DOM drawing it and
   * its text; null when `target` is on the page's own drawing.
   * @param {any} node @param {Node|null} target @param {Element} [scope]
   * @returns {{kind: string, attrs: Record<string, any>, dom: HTMLElement, text: string}|null}
   */
  heldElementAt(node, target, scope) {
    const r = node && node.attrs && this.#live.find(node.attrs.id, scope)
    const hit = r ? r.transcriptElementAt(target) : null
    if (!hit) return null
    return { kind: hit.element.kind, attrs: hit.element.attrs || {}, dom: hit.dom,
      text: InkPageRenderer.copyTextFor({ transcript: [hit.element] }) }
  }

  /** Every attr a page block holds, so the block read off the node alone (its sieve/ink-page view on the
   *  clipboard) is the page whole. Each default means none: a page with no status has no job. The
   *  transcript is a list of elements, its tags a list of words, the template and the view maps (InkPageRenderer.PageView), so each
   *  of those rides the data-* costume as JSON. */
  attrs = Object.freeze({
    name: InkPageNodeView.#text('name'),
    origin: InkPageNodeView.#text('origin'),
    strokes: InkPageNodeView.#text('strokes'),
    image: InkPageNodeView.#text('image'),
    drawing: InkPageNodeView.#text('drawing'),
    bounds: InkPageNodeView.#text('bounds'),
    template: InkPageNodeView.#json('template', null, (/** @type {any} */ t) => (t && typeof t === 'object' && !Array.isArray(t) ? t : null)),
    transcript: InkPageNodeView.#json('transcript', [], (/** @type {any} */ t) => (Array.isArray(t) ? t : [])),
    transcript_key: InkPageNodeView.#text('transcript_key'),
    tags: InkPageNodeView.#json('tags', [], (/** @type {any} */ t) => [...InkPageRenderer.tagsOf({ tags: t })]),
    status: InkPageNodeView.#text('status'),
    error: InkPageNodeView.#text('error'),
    view: InkPageNodeView.#json('view', null, (/** @type {any} */ v) => InkPageRenderer.viewOf(v)),
  })

  /** A string attr read from `data-{name}`, '' when absent. @param {string} name */
  static #text(name) {
    return { default: '', parseHTML: (/** @type {Element} */ el) => el.getAttribute('data-' + name) || '' }
  }

  /**
   * A structured attr read as JSON from `data-{name}`: what `read` makes of it, `none` when absent or not JSON.
   * @param {string} name @param {any} none @param {(value: any) => any} read
   */
  static #json(name, none, read) {
    return {
      default: none,
      parseHTML: (/** @type {Element} */ el) => {
        try {
          return read(JSON.parse(el.getAttribute('data-' + name) || 'null'))
        } catch (_) { return none }
      },
    }
  }

  /** The data-* costume of a page's attrs, the status aside, which the framework writes. @param {Record<string, any>} data @returns {Record<string, any>} */
  parseAttrs(data) {
    return {
      name: data.name || '',
      origin: data.origin || '',
      strokes: data.strokes || '',
      image: data.image || '',
      drawing: data.drawing || '',
      bounds: data.bounds || '',
      template: JSON.stringify(data.template && typeof data.template === 'object' ? data.template : null),
      transcript: JSON.stringify(Array.isArray(data.transcript) ? data.transcript : []),
      transcript_key: data.transcript_key || '',
      tags: JSON.stringify(InkPageRenderer.tagsOf(data)),
      error: data.error || '',
      view: JSON.stringify(InkPageRenderer.viewOf(data.view)),
    }
  }

  getFriendlyName() { return InkPageRenderer.Words.PAGE }

  getIcon() { return SieveIcons.image }

  /** @param {any} node */
  buildAiCtx(node) { return { contextLabel: String(node.attrs.name || '').trim() || InkPageRenderer.Words.PAGE } }

  /** A page's text view is its transcript as markdown; none without one.
   *  @param {any} node @returns {{mimeType: string, content: string}[]|null} */
  asContentEntry(node) {
    const text = InkPageRenderer.copyTextFor(node.attrs)
    return text ? [{ mimeType: 'text/plain', content: text }] : null
  }

  /** @param {any} node @param {any} _editorPane @param {any} _getPos @param {any} ctx @returns {InkPageView} */
  makeNodeView(node, _editorPane, _getPos, ctx) { return new InkPageView(node, ctx, this.#live) }

  /**
   * Mod+Enter on a page: shows it the other way. The selection is the page's
   * NodeSelection, a page being an atom.
   * @param {any} view @param {any} selection @returns {boolean}
   */
  onModEnter(view, selection) {
    const node = selection && selection.node
    if (!node || node.type.name !== InkPageNodeView.NODE) return false
    const r = this.#live.find(node.attrs.id, view && view.dom)
    if (!r) return false
    const M = InkPageRenderer.MODE
    r.setMode(r.mode === M.TRANSCRIPT ? M.INK : M.TRANSCRIPT)
    return true
  }

  /** @param {any} node @param {Element} [scope] */
  getExpandContent(node, scope) {
    const r = node && node.attrs && this.#live.find(node.attrs.id, scope)
    return r ? r.expandContent() : null
  }

  /**
   * The block menu's item that transcribes the page: offered, worded and done as the page says
   * (InkPageRenderer.runAgainLabel, retry()), Replay once its transcript is current, so a page whose
   * notebook speaks for it asks the notebook.
   * @param {any} node @param {Element} [scope] @returns {{label: string, act: () => void}|null}
   */
  retryItem(node, scope) {
    const r = node && node.attrs && this.#live.find(node.attrs.id, scope)
    const label = r ? r.runAgainLabel : ''
    return r && label ? { label, act: () => r.retry() } : null
  }

  /** The page's own items, ahead of the framework's: its name, the other way to show it, Open in
   *  notebook while the page offers it, and its transcript to copy while it has one.
   *  @param {{node: any, editorPane: any}} ctx */
  buildContextMenuItems(ctx) {
    const node = ctx.node
    const IC = SieveIcons
    const W = InkPageNodeView.Words, M = InkPageRenderer.MODE
    const r = this.#live.find(node.attrs.id, ctx.editorPane && ctx.editorPane.view && ctx.editorPane.view.dom)
    /** @type {any[]} */
    const items = [{ type: 'header', label: (r && r.title) || this.buildAiCtx(node).contextLabel }]
    if (r) {
      const showing = r.mode === M.TRANSCRIPT
      items.push({ icon: IC.edit, label: showing ? W.SHOW_PAGE : W.SHOW_TRANSCRIPT,
        action: () => r.setMode(showing ? M.INK : M.TRANSCRIPT) })
      const open = r.control(InkPageRenderer.Control.OPEN)
      if (open.offered) items.push({ icon: IC.externalLink, label: open.title, action: open.act })
      const text = r.copyText()
      if (text) items.push({ icon: IC.copy, label: W.COPY_TRANSCRIPT, action: () => { navigator.clipboard.writeText(text).catch(() => {}) } })
    }
    return items
  }
}

registerSieveRenderer('ink-page', new InkPageNodeView())
