// @ts-check
// live-sieve-nodes.js — the vendor and the node views a test needs to mount a
// live TipTap Editor holding every Sieve block node as the live registry mints
// it: real-vendor.js, the TipTap members the WYSIWYG surface and the node views
// read from the vendor bag, a window.mermaid stand-in, and every structured
// kind's node-view module, registered.
//
// Import it FIRST, ahead of the module under test, for the reason real-vendor.js
// gives.
import './real-vendor.js'
import { Editor, mergeAttributes } from '@tiptap/core'
import { StarterKit } from '@tiptap/starter-kit'
import { Markdown } from 'tiptap-markdown'
import { Link } from '@tiptap/extension-link'
import { Placeholder } from '@tiptap/extension-placeholder'
import { Highlight } from '@tiptap/extension-highlight'
import { TaskList } from '@tiptap/extension-task-list'
import { TaskItem } from '@tiptap/extension-task-item'
import { DOMParser } from '@tiptap/pm/model'
import MarkdownIt from 'markdown-it'
import markdownItMark from 'markdown-it-mark'

Object.assign(/** @type {any} */ (globalThis).TipTap, {
  Editor, mergeAttributes, StarterKit, Markdown, Link, Placeholder, Highlight, markdownItMark, MarkdownIt,
  TaskList, TaskItem, ProseMirrorDOMParser: DOMParser,
})
// DiagramRenderer injects a real <script> when window.mermaid is absent.
Object.assign(window, {
  mermaid: {
    initialize() {},
    render() { return Promise.resolve({ svg: '<svg xmlns="http://www.w3.org/2000/svg"></svg>' }) },
  },
})

/** The structured kinds, each registered by its node-view module. */
export const SIEVE_KINDS = Object.freeze(['code', 'diagram', 'log', 'smart-image', 'smart-card', 'web-clip', 'ai-block', 'reference', 'ink-page'])
for (const kind of SIEVE_KINDS) await import(`../../src/static/lens/document-editor/surfaces/node-views/${kind}-node-view.js`)
