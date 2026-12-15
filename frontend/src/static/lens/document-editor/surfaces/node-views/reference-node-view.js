// The NodeView adapter for the 'reference' kind. Look-and-feel — the chip, its
// detail text, the chevron and the summary it reveals — belongs to
// ReferenceRenderer, which this file holds by composition. What is owned here is
// what speaks ProseMirror or the app: schema data (nodeConfig/attrs/parseAttrs),
// the interaction policy, the context menu, and the ANSWER to the renderer's
// open intent.
//
// THE OPEN GESTURE. The renderer fans out "the user opened this reference" with
// the block's target and names no mechanism. Here that becomes:
//
//   points (uri, not held) → the container, via window.sieveWorkspace.openAddress,
//     which asks Go to resolve the address, handed the text the target seeks
//     there (a quote's text) when it carries one. The uri is OPAQUE on this
//     side: no scheme test, no split, no pin rule.
//
//   a file (one this block holds, or an asset it points at) → the file, via
//     window.sieveWorkspace.openFile, which hands its address to Go to open
//     with the system's application for it. Go decides which types may be
//     handed over and reveals any other in the file manager. For any file,
//     the context menu also offers Show in Files, which reveals the file.
//
// `kind` IS RESERVED. BASE_ATTRS declares `kind` on every sieve-* node as the
// BLOCK's kind, so no processor may name an attr that: the collision would be
// silent, since applyBlockAttrsUpdated copies any wire key present in node.attrs
// and a target's own noun would overwrite "reference" as soon as a job completed.
// The noun a reference wears is derived from `mime` instead.

import { registerSieveRenderer, sieveBlockFor } from '../sieve-block-extension.js'
import { ReferenceRenderer } from '../../../../renderers/reference-renderer.js'
import { SummaryEditDialog } from '../../summary-edit-dialog.js'
import { SieveIcons } from '../../../../base/icons.js'

;(function () {
  'use strict'

  /** The ONE place a target becomes an action. @param {{uri: string, title: string, held: boolean, file: boolean, seek?: string}} target */
  function openTarget(target) {
    if (!target || !window.sieveWorkspace) return
    if (target.file) window.sieveWorkspace.openFile(target.uri)
    else window.sieveWorkspace.openAddress(target.uri, target.seek)
  }

  function fromChrome(e) {
    return e.target && e.target.closest && e.target.closest('.block-chrome-host')
  }

  function makeNodeView(node, editorPane, getPos, ctx) {
    var nodeTypeName = 'sieve-reference'

    var renderer = new ReferenceRenderer(
      sieveBlockFor(node, undefined, ctx && ctx.provider),
      (ctx && ctx.provider) || null, undefined, ctx && ctx.renderOptions)

    var dom = renderer.render()

    renderer.onOpen(openTarget)

    // The block-chrome host (gutter line number + drag handle) is injected as the
    // block's first child, so its events bubble here. A handle drag is a reorder;
    // everything else must not start a native node drag.
    dom.addEventListener('dragstart', function (e) {
      if (fromChrome(e)) return
      e.preventDefault()
    })

    return {
      dom: dom,
      renderer: renderer,   // marks this a MIGRATED kind for the seam's branch

      update: function (updatedNode) {
        if (updatedNode.type.name !== nodeTypeName) return false
        node = updatedNode
        renderer.update(sieveBlockFor(updatedNode, undefined, ctx && ctx.provider))
        return true
      },

      // The renderer REWRITES this subtree on every redraw. Nothing inside is
      // ProseMirror's, and a mutation here must never cost the NodeView its
      // recreation.
      ignoreMutation: function () { return true },

      destroy: function () { renderer.destroy() },
    }
  }

  var ReferenceNodeView = {

    getIcon: function () { return SieveIcons.smartFile },
    getFriendlyName: function () { return 'Reference' },

    // A chip has no editable text, so the arrows select it as ONE stop — joining
    // ai-block, web-clip, smart-image and smart-card.
    interactionPolicy: { caretStop: true },

    // A true atom: no editable body, so the framework forces
    // contentEditable=false and there is no phantom caret region.
    nodeConfig: {
      atom: true,
      selectable: true,
      draggable: false,
    },

    // `kind` is ABSENT on purpose — see the file header. The face is ONE `cache`
    // attr, a map of what the resolve took from the target (title, summary,
    // mime, bytes, cachedAt) — root attrs describe the POINTING. A map rides the
    // data-* costume as JSON, the ai-block attachments pattern.
    attrs: {
      uri: { default: '', parseHTML: function (el) { return el.getAttribute('data-uri') || '' } },
      cache: {
        default: null,
        parseHTML: function (el) {
          try { return JSON.parse(el.getAttribute('data-cache') || 'null') } catch (e) { return null }
        },
      },
      error: { default: '', parseHTML: function (el) { return el.getAttribute('data-error') || '' } },
      rel: { default: '', parseHTML: function (el) { return el.getAttribute('data-rel') || '' } },
      displayAs: { default: '', parseHTML: function (el) { return el.getAttribute('data-display-as') || '' } },
    },

    parseAttrs: function (data) {
      return {
        uri:   data.uri || '',
        cache: JSON.stringify(data.cache || null),
        error: data.error || '',
        rel:   data.rel || '',
        displayAs: data.displayAs || '',
      }
    },

    // A reference copies as its coordinate — which the processor claims back as
    // a TRANSFORM when it is pasted, so a copied chip becomes a chip again.
    asContentEntry: function (node) {
      var uri = (node.attrs.uri || '').trim()
      return uri ? [{ mimeType: 'text/plain', content: uri }] : null
    },

    makeNodeView: makeNodeView,

    buildContextMenuItems: function (opts) {
      var node = opts.node
      var IC = SieveIcons
      var target = ReferenceRenderer.targetFor(node.attrs)
      var items = [{ type: 'header', label: 'Reference' }]
      if (!target) return items

      if (target.file) {
        items.push({
          icon: IC.externalLink,
          label: 'Open File',
          action: function () { openTarget(target) },
        })
        items.push({
          icon: IC.folder,
          label: 'Show in Files',
          action: function () {
            if (window.sieveWorkspace && typeof window.sieveWorkspace.revealFile === 'function') {
              window.sieveWorkspace.revealFile(target.uri)
            }
          },
        })
        items.push({
          icon: IC.promote || IC.externalLink,
          label: 'Export…',
          action: function () {
            if (window.sieveWorkspace && typeof window.sieveWorkspace.exportFile === 'function') {
              window.sieveWorkspace.exportFile(target.uri)
            }
          },
        })
      } else {
        items.push({
          icon: IC.externalLink,
          label: 'Open Reference',
          action: function () { openTarget(target) },
        })
      }
      items.push({
        icon: IC.copy,
        label: target.held ? 'Copy Filename' : 'Copy Address',
        action: function () {
          var text = ReferenceRenderer.copyTextFor(node.attrs)
          if (text) navigator.clipboard.writeText(text).catch(function () {})
        },
      })
      // A held file only: a pointer's summary is rewritten by every resolve. Go
      // keeps the line and refills the excerpt when it is cleared; its echo
      // redraws the chevron.
      var provider = opts.provider
      if (target.held && provider && typeof provider.requestSetBlock === 'function') {
        items.push({
          icon: IC.edit,
          label: 'Set Summary…',
          action: function () {
            var face = node.attrs.cache || {}
            SummaryEditDialog.shared().open({
              summary: face.summary || '',
              onSave: function (summary) {
                provider.requestSetBlock(node.attrs.id, { cache: Object.assign({}, face, { summary: summary }) })
              },
            })
          },
        })
      }
      return items
    },
  }

  registerSieveRenderer('reference', ReferenceNodeView)

})()
