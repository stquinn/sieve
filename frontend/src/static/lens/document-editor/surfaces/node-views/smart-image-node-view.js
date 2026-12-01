// The NodeView adapter for the 'smart-image' kind. Look-and-feel — the image
// wrapper, resize handle, status badge, this kind's stylesheet — belongs to
// SmartImageRenderer, which this file holds by composition. What lives here is
// the PM/framework-side pieces: schema data (nodeConfig/attrs/parseAttrs) and
// authoring the block's live `src` overlay against the held Editor's document
// uuid. SmartImageRenderer.resolveSrc itself is a pure (src, uuid) function with
// no ctx dependency.

import { registerSieveRenderer, sieveBlockFor } from '../sieve-block-extension.js'
import { DiagramRenderer } from '../../../../renderers/diagram-renderer.js'
import { SmartImageRenderer } from '../../../../renderers/smart-image-renderer.js'
import { ImageClipboard } from '../../../../renderers/copy-image.js'

// The SmartImageRenderers alive in any editor, by block id. One id can be drawn
// by more than one editor at once, so each id holds a set, and find() prefers
// the renderer inside the editor that asked.
class LiveSmartImages {
  /** @type {Map<string, Set<SmartImageRenderer>>} */ #byId = new Map()

  /** @param {string} id @param {SmartImageRenderer} r */
  track(id, r) {
    if (!id) return
    let set = this.#byId.get(id)
    if (!set) this.#byId.set(id, set = new Set())
    set.add(r)
  }

  /** @param {string} id @param {SmartImageRenderer} r */
  untrack(id, r) {
    const set = id ? this.#byId.get(id) : undefined
    if (!set) return
    set.delete(r)
    if (set.size === 0) this.#byId.delete(id)
  }

  /** @param {string} id @param {HTMLElement} [scope] @returns {SmartImageRenderer|null} */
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

;(function () {
  'use strict'

  var liveRenderers = new LiveSmartImages()

  function makeNodeView(node, editorPane, getPos, ctx) {
    var nodeTypeName = 'sieve-smart-image'
    var currentAttrs = Object.assign({}, node.attrs)

    // The typed block with `src` overlaid as the RESOLVED asset URL. Resolution
    // needs the held Editor's uuid, which is why it happens here and not in the
    // PM-blind, ctx-free renderer.
    function blockFor(n) {
      return sieveBlockFor(n, { src: SmartImageRenderer.resolveSrc(n.attrs.src || '', ctx && ctx.getEditor() && ctx.getEditor().uuid) }, ctx && ctx.provider)
    }

    var renderer = new SmartImageRenderer(blockFor(node), ctx.provider || null, undefined, ctx.renderOptions)

    var dom = renderer.render()
    liveRenderers.track(currentAttrs.id, renderer)

    return {
      dom: dom,
      renderer: renderer,   // marks this a MIGRATED kind for the seam's branch
      update: function (updatedNode) {
        if (updatedNode.type.name !== nodeTypeName) return false
        var prevId = currentAttrs.id
        currentAttrs = updatedNode.attrs
        if (prevId !== currentAttrs.id) liveRenderers.untrack(prevId, renderer)
        liveRenderers.track(currentAttrs.id, renderer)
        renderer.update(blockFor(updatedNode))
        return true
      },
      destroy: function () {
        liveRenderers.untrack(currentAttrs.id, renderer)
        renderer.destroy()
      },
    }
  }

  var SmartImageNodeView = {
    getIcon: function() { return window.SieveIcons && window.SieveIcons.image },
    getFriendlyName: function() { return 'Image' },

    // Atom: arrows treat it as a single caret stop.
    interactionPolicy: { caretStop: true, expandable: true },

    // Pure display-only image — no editable body. A true atom (no contentDOM), so the
    // framework forces contentEditable=false and there is no phantom caret region.
    nodeConfig: {
      atom: true,
      selectable: true,
      draggable: false
    },

    attrs: {
      src:     { default: '', parseHTML: function (el) { return el.getAttribute('data-src')     || '' } },
      title:   { default: '', parseHTML: function (el) { return el.getAttribute('data-title')   || '' } },
      alt:     { default: '', parseHTML: function (el) { return el.getAttribute('data-alt')     || '' } },
      summary: { default: '', parseHTML: function (el) { return el.getAttribute('data-summary') || '' } },
      detect:  { default: '', parseHTML: function (el) { return el.getAttribute('data-detect')  || '' } },
      width:   { default: '', parseHTML: function (el) { return el.getAttribute('data-width')   || '' } },
      height:  { default: '', parseHTML: function (el) { return el.getAttribute('data-height')  || '' } },
      error:   { default: '', parseHTML: function (el) { return el.getAttribute('data-error')   || '' } },
      // Persisted RENDERING attribute (same family as a block's mode) — see the
      // Go processor's InitAttrs for why it defaults off.
      showSummary: { default: false, parseHTML: function (el) { return el.getAttribute('data-show-summary') === 'true' } },
    },

    asContentEntry: function(node) {
      if (!node.attrs.src) return null
      return [{ mimeType: 'text/uri-list', content: node.attrs.src }]
    },

    makeNodeView: makeNodeView,

    buildAiCtx: function(node) {
      return { contextLabel: 'Image', imageIds: node.attrs.id ? [node.attrs.id] : [] }
    },

    getExpandContent: function (node, dom) {
      var r = node && node.attrs && liveRenderers.find(node.attrs.id, dom)
      return r ? r.expandContent() : null
    },


    parseAttrs: function (data) {
      return {
        src:     data.src     || '',
        title:   data.title   || '',
        alt:     data.alt     || '',
        summary: data.summary || '',
        detect:  data.detect  || '',
        width:   String(data.width  || ''),
        height:  String(data.height || ''),
        error:   data.error   || '',
        showSummary: data.showSummary === true || data.showSummary === 'true',
      }
    },
    buildContextMenuItems: function(ctx) {
      var n = ctx.node
      return [
        { type: 'header', label: "Image"},
        { icon: window.SieveIcons.copy, label: 'Copy Image', action: function () {
          var src = SmartImageRenderer.resolveSrc(n.attrs.src, ctx && ctx.getEditor() && ctx.getEditor().uuid)
          if (src) new ImageClipboard().copySource(src)
        }},
        // Offered ONLY when there is a description — an item that reveals nothing
        // is a lie. The toggle persists showSummary, so the choice survives a
        // reopen.
        n.attrs.summary ? {
          icon: window.SieveIcons.info,
          label: n.attrs.showSummary ? 'Hide Description' : 'Show Description',
          action: function () {
            if (ctx && ctx.provider) {
              ctx.provider.requestSetBlock(n.attrs.id, { showSummary: !n.attrs.showSummary })
            }
          }
        } : null,
      ].filter(Boolean)
    },
    // Extract → Image: acquire the diagram's SVG and REPLACE the entries with it,
    // so Transform's saveSVG writes the image. The shared helper branches on the
    // engine; null means nothing to extract, and the entries pass through.
    resolveEntries: function(sourceNode, entries, containerUuid) {
      return DiagramRenderer.renderDiagramSvgEntry(sourceNode, entries, containerUuid).then(function (svg) {
        return svg ? [svg] : entries
      }).catch(function (err) {
        console.error('[smart-image] diagram render failed for extraction', err)
        window.alert('Failed to extract diagram: ' + err.message)
        return entries
      })
    }
  }

  registerSieveRenderer('smart-image', SmartImageNodeView)

})()
