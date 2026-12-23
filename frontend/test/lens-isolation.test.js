// @ts-check
// The package DAG and the lens firewall, as a grep.
//
// Each package under src/static may import only the packages its row of
// PACKAGE_DAG names (docs/frontend-packages.md §1). The generated models and
// events are a leaf every package may import; the generated service modules,
// which call Go, are imported by ServiceContext alone.
//
// A lens may reach `contract/` (the wall), `renderers/` (PM-free block
// look-and-feel), the generated models, `ident/` and the two library leaves
// `vendor/`/`base/`, and nothing else — no host data plane, no shell, no
// service module. It is checked TRANSITIVELY: a renderer that itself imports
// the model would smuggle the whole host in behind a legal-looking first hop.
//
// The edges lens/ still has into `shell/` and `ui/` are enumerated in QUARANTINE
// below and asserted EXACTLY. The list is a ratchet — a new coupling fails the
// suite, and a coupling that gets fixed fails it too — so DO NOT add to it to
// make a change pass.
//
// Statement-form imports are what the lens closure polices. JSDoc `import('…')`
// type references are no module dependency, but a package's types obey the same
// DAG: the host's packages may name a bound service's module as a type, and
// nothing else they may not import.

import { describe, it, expect } from 'vitest'
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import path from 'node:path'

// vitest's root is frontend/ (vitest.config.js), which process.cwd() matches at
// test time; happy-dom's global URL shadows node's, so resolving via
// import.meta.url is unreliable here.
const STATIC = path.resolve(process.cwd(), 'src/static')
const LENS_DIR = path.join(STATIC, 'lens')

// base/ is the X-C globals quarantine (icons + window bag) and is sanctioned
// here as debt.
const ALLOWED_DIRS = Object.freeze(['lens', 'contract', 'renderers', 'ident', 'vendor', 'base'])

/**
 * The package a file under src/static belongs to: its first directory, except
 * that under generated/ the modules that call Go (each bound service's module,
 * their index, and the App's) are `bindings` and everything else, the models
 * and the events, is `generated`.
 * @param {string} rel a path relative to src/static
 * @returns {string}
 */
const packageOf = (rel) => {
  const parts = rel.split(path.sep)
  if (parts[0] !== 'generated') return parts[0]
  const callsGo = parts.includes('bound') || rel === path.join('generated', 'bindings', 'sieve', 'index.js')
  return callsGo ? 'bindings' : 'generated'
}

// The couplings still outstanding. Each is a lens — or a renderer a lens paints
// through — calling host chrome directly instead of asking through the wall:
//
//   • ui/media-lightbox.js, ui/link-edit-dialog.js — host chrome the block/prose
//     paths summon inline (expand an image, edit a link). A lens should raise
//     these, not open them.
//   • shell/trigger-*.js — the WysiwygSurface builds the shell's `@`-mention
//     popover itself rather than exposing its CaretTriggerPort and letting the
//     host attach one. Three edges, but the closure is the whole trigger family:
//     the provider module reaches its layout and emoji tables too.
const QUARANTINE = Object.freeze([
  'lens/document-editor/interaction-policy.js → ../../ui/media-lightbox.js',
  'lens/document-editor/surfaces/node-views/smart-card-node-view.js → ../../../../ui/link-edit-dialog.js',
  'lens/document-editor/surfaces/prose-link.js → ../../../ui/link-edit-dialog.js',
  'lens/document-editor/surfaces/sieve-block-extension.js → ../../../ui/media-lightbox.js',
  'lens/document-editor/surfaces/wysiwyg-surface.js → ../../../shell/trigger-host.js',
  'lens/document-editor/surfaces/wysiwyg-surface.js → ../../../shell/trigger-popover.js',
  'lens/document-editor/surfaces/wysiwyg-surface.js → ../../../shell/trigger-providers.js',
  'renderers/block-renderer.js → ../ui/media-lightbox.js',
])

// The modules those edges drag in, transitively — the closure's forbidden half.
const QUARANTINED_MODULES = Object.freeze([
  'shell/emoji-catalog.js',
  'shell/trigger-host.js',
  'shell/trigger-layout.js',
  'shell/trigger-popover.js',
  'shell/trigger-providers.js',
  'ui/link-edit-dialog.js',
  'ui/media-lightbox.js',
])

/** Walks statement-form imports from a set of entry files. */
class ImportGraph {
  /** @type {string[]} */ #roots

  /** @param {string[]} allowedDirs absolute directories a reached file may live in,
   *   besides the generated leaf, which is reached and not walked; empty means
   *   "follow everything", which is how the walker itself is tested */
  constructor(allowedDirs) { this.#roots = allowedDirs }

  /** Every .js file under a directory, recursively.
   *  @param {string} dir @returns {string[]} */
  static sources(dir) {
    /** @type {string[]} */
    const found = []
    for (const entry of readdirSync(dir).sort()) {
      const full = path.join(dir, entry)
      if (statSync(full).isDirectory()) found.push(...ImportGraph.sources(full))
      else if (entry.endsWith('.js')) found.push(full)
    }
    return found
  }

  /**
   * @param {string[]} entries
   * @returns {{reached: string[], violations: string[], bare: string[]}}
   *   reached — every file the walk visited, entries included
   *   violations — `file → specifier` pairs resolving outside the allowed dirs
   *   bare — non-relative specifiers (an npm package or a bare global)
   */
  walk(entries) {
    /** @type {Set<string>} */ const reached = new Set()
    /** @type {string[]} */ const violations = []
    /** @type {string[]} */ const bare = []
    const queue = [...entries]

    while (queue.length) {
      const file = /** @type {string} */ (queue.shift())
      if (reached.has(file)) continue
      reached.add(file)
      expect(existsSync(file), `${file} does not exist`).toBe(true)

      for (const specifier of this.#specifiersOf(readFileSync(file, 'utf8'))) {
        if (!specifier.startsWith('.')) { bare.push(`${this.#rel(file)} → ${specifier}`); continue }
        const resolved = path.resolve(path.dirname(file), specifier)
        if (this.#roots.length && packageOf(this.#rel(resolved)) === 'generated') reached.add(resolved)
        else if (this.#allowed(resolved)) queue.push(resolved)
        else violations.push(`${this.#rel(file)} → ${specifier}`)
      }
    }
    return { reached: [...reached].map((f) => this.#rel(f)).sort(), violations: violations.sort(), bare }
  }

  /** @param {string} file @returns {boolean} */
  #allowed(file) {
    if (!this.#roots.length) return true
    return this.#roots.some((root) => file === root || file.startsWith(root + path.sep))
  }

  /** @param {string} file @returns {string} */
  #rel(file) { return path.relative(STATIC, file) }

  /** The import specifiers of one file. @param {string} file @returns {string[]} */
  static specifiersOf(file) { return new ImportGraph([]).#specifiersOf(readFileSync(file, 'utf8')) }

  /** The specifiers one file's JSDoc `import('…')` type references name.
   *  @param {string} file @returns {string[]} */
  static typeSpecifiersOf(file) {
    return [...readFileSync(file, 'utf8').matchAll(/\bimport\(\s*['"]([^'"]+)['"]\s*\)/g)].map((m) => m[1])
  }

  /**
   * Import specifiers in one source, comments removed first: JSDoc type
   * references (`import('./x.js').Y`) live in block comments and are not
   * dependencies. Only whole-line `//` comments are stripped — a trailing one
   * would have to contain a literal `from '…'` to matter.
   *
   * The specifier must END its line (bar a semicolon), which is true of every
   * import statement and false of the `'… from ' + domain` string concatenations
   * the web-clip renderer builds its labels from.
   * @param {string} source @returns {string[]}
   */
  #specifiersOf(source) {
    const code = source.replace(/\/\*[\s\S]*?\*\//g, ' ').replace(/^\s*\/\/.*$/gm, ' ')
    /** @type {string[]} */
    const specifiers = []
    for (const m of code.matchAll(/\bfrom\s*['"]([^'"]+)['"]\s*;?\s*$/gm)) specifiers.push(m[1])
    for (const m of code.matchAll(/^\s*import\s*['"]([^'"]+)['"]\s*;?\s*$/gm)) specifiers.push(m[1])
    return specifiers
  }
}

const lensFiles = ImportGraph.sources(LENS_DIR)
const graph = new ImportGraph(ALLOWED_DIRS.map((dir) => path.join(STATIC, dir)))
const result = graph.walk(lensFiles)

describe('lens/ is reachable-from nothing but contract/, renderers/ and the library leaves', () => {
  it('found the files it means to police', () => {
    // A directory-read bug must not pass this suite by vacuously finding
    // nothing to walk, and a file quietly leaving lens/ must be a deliberate
    // edit here rather than a silently smaller check.
    expect(lensFiles.map((f) => path.relative(STATIC, f))).toEqual([
      path.join('lens', 'abstract-editor.js'),
      path.join('lens', 'abstract-surface.js'),
      path.join('lens', 'block', 'block-lens.js'),
      path.join('lens', 'block', 'block-record-surface.js'),
      path.join('lens', 'chat', 'chat-lens.js'),
      path.join('lens', 'chat', 'chat-thread-surface.js'),
      path.join('lens', 'document-editor', 'block-chrome.js'),
      path.join('lens', 'document-editor', 'block-selection.js'),
      path.join('lens', 'document-editor', 'block-sync.js'),
      path.join('lens', 'document-editor', 'clipboard-slice.js'),
      path.join('lens', 'document-editor', 'clipboard-text.js'),
      path.join('lens', 'document-editor', 'composer', 'composer-editor.js'),
      path.join('lens', 'document-editor', 'context-menu.js'),
      path.join('lens', 'document-editor', 'insert-dialogs.js'),
      path.join('lens', 'document-editor', 'interaction-policy.js'),
      path.join('lens', 'document-editor', 'note-editor.js'),
      path.join('lens', 'document-editor', 'paste-context.js'),
      path.join('lens', 'document-editor', 'prosemirror-editor.js'),
      path.join('lens', 'document-editor', 'selection-model.js'),
      path.join('lens', 'document-editor', 'summary-edit-dialog.js'),
      path.join('lens', 'document-editor', 'surfaces', 'ai-target-decoration.js'),
      path.join('lens', 'document-editor', 'surfaces', 'ai-target.js'),
      path.join('lens', 'document-editor', 'surfaces', 'block-drop-target.js'),
      path.join('lens', 'document-editor', 'surfaces', 'block-image.js'),
      path.join('lens', 'document-editor', 'surfaces', 'block-position.js'),
      path.join('lens', 'document-editor', 'surfaces', 'block-render.js'),
      path.join('lens', 'document-editor', 'surfaces', 'caret-trigger-port.js'),
      path.join('lens', 'document-editor', 'surfaces', 'cell-selection-guard.js'),
      path.join('lens', 'document-editor', 'surfaces', 'code-format-action.js'),
      path.join('lens', 'document-editor', 'surfaces', 'command-verb-decoration.js'),
      path.join('lens', 'document-editor', 'surfaces', 'flat-text.js'),
      path.join('lens', 'document-editor', 'surfaces', 'markdown-surface.js'),
      path.join('lens', 'document-editor', 'surfaces', 'mention-decoration.js'),
      path.join('lens', 'document-editor', 'surfaces', 'mention-ranges.js'),
      path.join('lens', 'document-editor', 'surfaces', 'native-prose-marks.js'),
      path.join('lens', 'document-editor', 'surfaces', 'node-views', 'ai-block-node-view.js'),
      path.join('lens', 'document-editor', 'surfaces', 'node-views', 'code-node-view.js'),
      path.join('lens', 'document-editor', 'surfaces', 'node-views', 'diagram-node-view.js'),
      path.join('lens', 'document-editor', 'surfaces', 'node-views', 'ink-page-node-view.js'),
      path.join('lens', 'document-editor', 'surfaces', 'node-views', 'live-renderers.js'),
      path.join('lens', 'document-editor', 'surfaces', 'node-views', 'log-node-view.js'),
      path.join('lens', 'document-editor', 'surfaces', 'node-views', 'reference-node-view.js'),
      path.join('lens', 'document-editor', 'surfaces', 'node-views', 'smart-card-node-view.js'),
      path.join('lens', 'document-editor', 'surfaces', 'node-views', 'smart-image-node-view.js'),
      path.join('lens', 'document-editor', 'surfaces', 'node-views', 'web-clip-node-view.js'),
      path.join('lens', 'document-editor', 'surfaces', 'prose-block.js'),
      path.join('lens', 'document-editor', 'surfaces', 'prose-group.js'),
      path.join('lens', 'document-editor', 'surfaces', 'prose-link.js'),
      path.join('lens', 'document-editor', 'surfaces', 'prose-markers.js'),
      path.join('lens', 'document-editor', 'surfaces', 'prose-text.js'),
      path.join('lens', 'document-editor', 'surfaces', 'read-only-task-item.js'),
      path.join('lens', 'document-editor', 'surfaces', 'render-empty.js'),
      path.join('lens', 'document-editor', 'surfaces', 'sieve-block-extension.js'),
      path.join('lens', 'document-editor', 'surfaces', 'slide-focus.js'),
      path.join('lens', 'document-editor', 'surfaces', 'slide-marker.js'),
      path.join('lens', 'document-editor', 'surfaces', 'spell-decoration.js'),
      path.join('lens', 'document-editor', 'surfaces', 'table-grid.js'),
      path.join('lens', 'document-editor', 'surfaces', 'table-markdown.js'),
      path.join('lens', 'document-editor', 'surfaces', 'text-mark-decorations.js'),
      path.join('lens', 'document-editor', 'surfaces', 'tiptap-vendor.js'),
      path.join('lens', 'document-editor', 'surfaces', 'wysiwyg-surface.js'),
      path.join('lens', 'extensions.js'),
      path.join('lens', 'ink', 'digital-note-lens.js'),
      path.join('lens', 'ink', 'ink-lens.js'),
      path.join('lens', 'ink', 'ink-place.js'),
      path.join('lens', 'ink', 'kept-in-view.js'),
      path.join('lens', 'ink', 'live-ink-lens.js'),
      path.join('lens', 'ink', 'live-surface.js'),
      path.join('lens', 'ink', 'note-pager.js'),
      path.join('lens', 'ink', 'notebook-surface.js'),
      path.join('lens', 'ink', 'tablet-opener.js'),
      path.join('lens', 'lens.js'),
      path.join('lens', 'mark-cursor.js'),
      path.join('lens', 'mark-delivery.js'),
      path.join('lens', 'outline', 'outline-lens.js'),
    ])
  })

  it('imports nothing outside the allowlist but the frozen quarantine', () => {
    expect(result.violations).toEqual([...QUARANTINE])
  })

  it('imports no package and no global bundle', () => {
    expect(result.bare).toEqual([])
  })

  it('reaches no host, shell, service module or ui module but the quarantined ones', () => {
    // The allowlist walk above STOPS at a violation, so this one follows every
    // edge instead and names what the closure actually contains — the case it
    // catches that the allowlist alone would only report as a violating pair is
    // an allowed renderer that grows a forbidden import of its own.
    const reachable = new ImportGraph([]).walk(lensFiles).reached
    const forbidden = reachable.filter((file) => {
      const pkg = packageOf(file)
      return pkg === 'container' || pkg === 'shell' || pkg === 'bindings' || pkg === 'ui' || pkg === 'ai'
    })
    expect(forbidden).toEqual([...QUARANTINED_MODULES])
    // container/ — the host data plane — is the one the cutover DID finish:
    // no lens reaches it by any path, and none ever may.
    expect(forbidden.filter((f) => f.startsWith('container' + path.sep))).toEqual([])
  })

  it('walks transitively, not one hop deep', () => {
    // Proven against a chain that really is deep: BlockRenderer → its markdown
    // engine → the asset-url helper → the generated domain models.
    const open = new ImportGraph([])
    const reached = open.walk([path.join(STATIC, 'renderers', 'block-renderer.js')]).reached
    expect(reached).toContain(path.join('contract', 'sieve-block.js'))
    expect(reached).toContain(path.join('generated', 'bindings', 'sieve', 'sieve', 'domain', 'models.js'))
  })
})

describe('each package imports only what the package DAG allows it', () => {
  // A file's statement imports, one hop, by the package each resolves to. The
  // quarantined edges are the lens firewall's, asserted exactly above.
  /** @type {ReadonlyArray<[string, ReadonlyArray<string>]>} */
  const PACKAGE_DAG = Object.freeze([
    ['contract', ['contract', 'generated']],
    ['renderers', ['renderers', 'contract', 'generated', 'ident', 'vendor', 'base']],
    ['container', ['container', 'contract', 'generated', 'ident']],
    ['lens', ['lens', 'contract', 'renderers', 'generated', 'ident', 'vendor', 'base']],
    ['shell', ['shell', 'contract', 'container', 'lens', 'renderers', 'generated', 'ident', 'vendor', 'base', 'ui']],
    ['ident', ['ident']],
  ])
  /** The one file that imports the modules that call Go. */
  const SERVICE_CONTEXT = path.join('shell', 'service-context.js')

  /** The packages that may name a bound service's module as a type. */
  const BINDING_TYPES = Object.freeze(['contract', 'container', 'shell'])
  // The type references still made across the DAG: the lens's into the shell's
  // trigger family and mention service, and a renderer's into the lightbox, the
  // couplings QUARANTINE names seen from their types. A ratchet like QUARANTINE:
  // asserted exactly.
  const TYPE_QUARANTINE = Object.freeze([
    'lens/abstract-editor.js → ../shell/mention-service.js',
    'lens/abstract-editor.js → ../shell/trigger-host.js',
    'lens/document-editor/context-menu.js → ../../shell/trigger-host.js',
    'lens/document-editor/context-menu.js → ../../shell/trigger-providers.js',
    'lens/document-editor/surfaces/wysiwyg-surface.js → ../../../shell/trigger-providers.js',
    'renderers/block-renderer.js → ../ui/media-lightbox.js',
  ])

  /**
   * @param {string} file @param {(file: string) => string[]} [specifiersOf]
   * @returns {string[]} `file → package` for each relative specifier
   */
  const edges = (file, specifiersOf = ImportGraph.specifiersOf) => specifiersOf(file)
    .filter((specifier) => specifier.startsWith('.'))
    .map((specifier) => `${path.relative(STATIC, file)} → ${specifier} ⇒ ${packageOf(path.relative(STATIC, path.resolve(path.dirname(file), specifier)))}`)

  it.each(PACKAGE_DAG)('%s/ imports only %j, bar the quarantine', (pkg, allowed) => {
    const files = ImportGraph.sources(path.join(STATIC, pkg))
    expect(files.length).toBeGreaterThan(0)
    const outside = files.flatMap((file) => edges(file)).filter((edge) => {
      const [pair, target] = edge.split(' ⇒ ')
      if (QUARANTINE.includes(pair)) return false
      if (target === 'bindings' && pair.startsWith(SERVICE_CONTEXT + ' ')) return false
      return !allowed.includes(target)
    })
    expect(outside).toEqual([])
  })

  /** @param {string} pkg @returns {string[]} `file → specifier` of each type reference outside pkg's row */
  const typesOutside = (pkg) => {
    const allowed = /** @type {string[]} */ (PACKAGE_DAG.find(([name]) => name === pkg)?.[1])
    const named = [...allowed, ...(BINDING_TYPES.includes(pkg) ? ['bindings'] : [])]
    return ImportGraph.sources(path.join(STATIC, pkg))
      .flatMap((file) => edges(file, ImportGraph.typeSpecifiersOf))
      .filter((edge) => !named.includes(edge.split(' ⇒ ')[1]))
      .map((edge) => edge.split(' ⇒ ')[0])
  }

  it.each(PACKAGE_DAG)('%s/ names in its types only %j, bar the type quarantine', (pkg) => {
    expect(typesOutside(pkg).filter((pair) => !TYPE_QUARANTINE.includes(pair))).toEqual([])
  })

  it('the type quarantine lists exactly the type references still made outside the DAG', () => {
    expect([...new Set(PACKAGE_DAG.flatMap(([pkg]) => typesOutside(/** @type {string} */ (pkg))))].sort()).toEqual([...TYPE_QUARANTINE].sort())
  })

  it('only ServiceContext imports a module that calls Go', () => {
    const importers = ImportGraph.sources(STATIC)
      .filter((file) => packageOf(path.relative(STATIC, file)) !== 'bindings' && packageOf(path.relative(STATIC, file)) !== 'generated')
      .filter((file) => edges(file).some((edge) => edge.endsWith(' ⇒ bindings')))
      .map((file) => path.relative(STATIC, file))
    expect(importers).toEqual([SERVICE_CONTEXT])
  })
})

describe('the lens bases are not ProseMirror', () => {
  // AbstractEditor is the base a lens that is NOT ProseMirror extends, so its
  // statement-import closure stops short of the document editor's PM world.
  const PM_WORLD = Object.freeze([
    path.join('lens', 'document-editor', 'surfaces') + path.sep,
    path.join('lens', 'extensions.js'),
  ])

  it.each([
    path.join('lens', 'lens.js'),
    path.join('lens', 'abstract-editor.js'),
    path.join('lens', 'abstract-surface.js'),
    path.join('lens', 'block', 'block-lens.js'),
    path.join('lens', 'chat', 'chat-lens.js'),
    path.join('lens', 'ink', 'ink-lens.js'),
    path.join('lens', 'ink', 'digital-note-lens.js'),
    path.join('lens', 'ink', 'live-ink-lens.js'),
  ])('%s reaches no surface, no extensions.js and no tiptap-vendor.js', (entry) => {
    const reached = new ImportGraph([]).walk([path.join(STATIC, entry)]).reached
    expect(reached.filter((file) => PM_WORLD.some((pm) => file.startsWith(pm)))).toEqual([])
  })
})

describe.each([
  ['the fallback lens', 'block'],
  ['the chat lens', 'chat'],
  ['the ink lenses', 'ink'],
])('%s import only the lens bases, contract/, renderers/ and their own directory', (_name, dir) => {
  // A lens of its own kind sits beside the editor: what it may name is the wall,
  // the look-and-feel, the two bases a lens is built on, and the cursor and the
  // delivery a surface walks and draws a feature's marks with.
  const BASES = Object.freeze([path.join('lens', 'abstract-editor.js'), path.join('lens', 'abstract-surface.js'), path.join('lens', 'mark-cursor.js'), path.join('lens', 'mark-delivery.js')])
  const ALLOWED = Object.freeze(['contract', 'renderers', path.join('generated', 'bindings'), path.join('lens', dir)])
  const files = ImportGraph.sources(path.join(LENS_DIR, dir))

  it.each(files.map((f) => [path.relative(STATIC, f), f]))('%s', (_rel, file) => {
    const source = readFileSync(file, 'utf8')
    const imported = [...source.matchAll(/\bfrom\s*['"]([^'"]+)['"]\s*;?\s*$/gm)]
      .map((m) => path.relative(STATIC, path.resolve(path.dirname(file), m[1])))
    // A file that imports must be seen to: the pattern finding nothing there is the pattern broken.
    expect(imported.length > 0).toBe(/^import\s/m.test(source))
    expect(imported.filter((f) => !BASES.includes(f) && !ALLOWED.some((dir) => f.startsWith(dir + path.sep)))).toEqual([])
  })
})

describe('the workspace toolbar and its widgets name no lens and no ProseMirror', () => {
  // The toolbar is host chrome that any lens fills, so neither it nor the
  // widgets a lens fills it with may reach into one lens's world: the widgets are
  // look-and-feel a lens and the host both import, and the toolbar knows a lens
  // only as the surface contract's event word and its items only as the places
  // they declare.
  it.each([
    [path.join('renderers', 'toolbar-button.js'), [path.join('renderers', 'toolbar-button.js')]],
    [path.join('renderers', 'action-list.js'), [path.join('renderers', 'action-list.js'), path.join('renderers', 'toolbar-button.js')]],
    [path.join('shell', 'workspace-toolbar.js'), [path.join('generated', 'bindings', 'sieve', 'sieve', 'block', 'models.js'), path.join('lens', 'abstract-surface.js'), path.join('renderers', 'toolbar-button.js'), path.join('shell', 'workspace-toolbar.js')]],
  ])('%s reaches only %j', (entry, closure) => {
    expect(new ImportGraph([]).walk([path.join(STATIC, entry)]).reached).toEqual(closure)
  })
})

describe('a chat\'s draft, recall, count and scroll are the workspace\'s generic parts', () => {
  // The Ask panel and its composer mount key a draft by the container the panel
  // is pinned open for and never ask what it is; the chat lens takes part only through what every
  // lens offers and names no panel; the pending slot is given the time and keeps
  // no clock; and the composer's Up is a mount claim, not a listener of its own.
  /** @param {string} rel @returns {string} the file's source, its comments dropped */
  const code = (rel) => readFileSync(path.join(STATIC, rel), 'utf8').replace(/\/\*[\s\S]*?\*\/|\/\/.*$/gm, '')

  it.each([
    [path.join('shell', 'ask-panel.js'), /getKind\(|\.kind\s*[!=]==?\s*['"](?!reference|prose)|['"]chat['"]|pinsAskPanel|ChatLens|is-docked|thread-/],
    [path.join('shell', 'composer-mount.js'), /getKind\(|['"]chat['"]|ChatLens|addEventListener|window\./],
    [path.join('lens', 'document-editor', 'composer', 'composer-editor.js'), /addEventListener|['"]chat['"]/],
    ...ImportGraph.sources(path.join(LENS_DIR, 'chat')).map((f) => [path.relative(STATIC, f), /ask-?panel|window\.|document\.addEventListener/i]),
    [path.join('renderers', 'pending-slot.js'), /setInterval|setTimeout|Date\.now|new Date\(\)/],
    [path.join('renderers', 'chat-message.js'), /setInterval|setTimeout|ask-?panel/i],
  ])('%s does not match %s', (rel, forbidden) => {
    expect(code(/** @type {string} */ (rel))).not.toMatch(/** @type {RegExp} */ (forbidden))
  })
})
