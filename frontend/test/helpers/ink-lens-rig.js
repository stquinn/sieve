// @ts-check
// ink-lens-rig.js — what the ink lens suites share: an InkContainerProvider over
// a note — its own attrs and its pages as ink-page blocks, as the host holds a
// stored notebook, or one block for the Live view — whose pages the test answers, animation frames run when the test
// says, the strokes, pages and live records they feed, the transcribes of what the
// mounted SVG shows, the workspace toolbar a lens fills, and the images copied
// from it. And the host's InkPagePort: over such a provider mounted in its tab
// (inkPagesOver), or over a notebook reached through the bound services, which
// the test answers (NotebookWire).

import { vi, expect } from 'vitest'
import { getStroke } from 'perfect-freehand'
import { InkRenderer } from '../../src/static/renderers/ink-renderer.js'
import { InkNoteSyncing } from '../../src/static/contract/ink-container-provider.js'
import { ImageClipboard } from '../../src/static/renderers/copy-image.js'
import { WorkspaceToolbar } from '../../src/static/shell/workspace-toolbar.js'
import { InkConnections } from '../../src/static/container/ink-connections.js'
import { ContainerModelFeed } from '../../src/static/container/container-model-feed.js'
import { documentRig, content, fakeServices } from './service-rig.js'
import { ChangeKind } from '../../src/static/generated/bindings/sieve/sieve/editor/models.js'

export const UUID = '019a0000-0000-7000-8000-0000000000aa'
export const RULED = Object.freeze({ id: 'ruled', params: { spacing: 0.05, margin: 0.12 } })
export const DOTS = Object.freeze({ id: 'dots', params: { spacing: 0.04 } })
export const GRID = 1404
export const ASPECT = 0.75

/** @param {any} value @returns {any} */
const deepFrozen = (value) => {
  if (value && typeof value === 'object' && !Object.isFrozen(value)) {
    Object.freeze(value)
    for (const key of Object.keys(value)) deepFrozen(value[key])
  }
  return value
}

/** A pen stroke along a short line from (x, y). @param {string} id @param {number} [x] @param {number} [y] */
export const pen = (id, x = 0.2, y = 0.2) => ({
  id, tool: 'pen', widthClass: 2, startMillis: 0,
  points: Array.from({ length: 12 }, (_, i) => ({ x: x + i * 0.01, y: y + i * 0.004, pressure: 0.5, tMillis: i * 8, tiltX: 0, tiltY: 0, size: 0 })),
})

/** A pencil stroke whose pressure climbs, so its chunks fall in several tone bands. @param {string} id */
export const pencil = (id) => ({
  id, tool: 'pencil', widthClass: 2, startMillis: 0,
  points: Array.from({ length: 40 }, (_, i) => ({ x: 0.3 + i * 0.008, y: 0.6, pressure: 0.05 + i * 0.024, tMillis: i * 8, tiltX: 0, tiltY: 0, size: 0 })),
})

/**
 * An export page; with `day`, a page of a diary named `day`.
 * @param {any[]} strokes @param {any} [template] @param {string} [day]
 */
export const exportPage = (strokes, template = RULED, day) => ({
  note: { id: 'n', created: '2026-11-05T00:00:00Z', title: 'Ideas', pageAspect: 0.75, template, device: { id: 'd', name: 'Note Air 2', model: 'ONYX' },
    ...(day === undefined ? {} : { properties: DIARY }) },
  ...(day === undefined ? {} : { page: { id: 'p', properties: day ? { name: [day] } : {} } }),
  strokes,
})

/** A diary's note properties. */
export const DIARY = Object.freeze({ type: Object.freeze(['diary']), period: Object.freeze(['2026-11']) })

/**
 * Block attrs made a diary's: the note's properties are DIARY's and its pages are named `days`, in order.
 * @param {any} attrs noteAttrs, or attrs built on them @param {...string} days
 */
export const asDiary = (attrs, ...days) => {
  attrs.note.properties = DIARY
  attrs.note.pages = attrs.note.pages.map((/** @type {any} */ p, /** @type {number} */ i) => (days[i] ? { ...p, name: days[i] } : p))
  return attrs
}

/** The note's block attrs for pages of these ids. @param {string[]} ids @param {string} [bounds] */
export const noteAttrs = (ids, bounds = 'fixed') => ({
  id: UUID, title: 'Ideas', note_device: { id: 'd', name: 'Note Air 2', model: 'ONYX' },
  note_companion: 'companion', note_source_id: '019a0000-0000-7000-8000-0000000000a0',
  note: { created: '2026-11-05T00:00:00Z', pageAspect: 0.75, template: RULED, pages: ids.map((id) => ({ id, template: null, bounds })) },
})

/** The elements of a ready transcript: a heading and a Mermaid diagram. */
export const TRANSCRIPT_BLOCKS = Object.freeze([
  { kind: 'prose', attrs: { id: 'b1', content: '# Kitchen\n\nTiles [?] by Friday.' } },
  { kind: 'diagram', attrs: { id: 'b2', source: 'flowchart TD\n  A --> B', diagramType: 'mermaid', mode: 'render', status: 'COMPLETE' } },
])

/** What a page's attrs say of its transcript when it has one: TRANSCRIPT_BLOCKS, of key `k1`, its
 *  job `status`.
 *  @param {string} [status] @param {Record<string, any>} [over] */
export const transcribed = (status = 'COMPLETE', over = {}) => ({
  transcript: TRANSCRIPT_BLOCKS, transcript_key: 'k1', status, error: '', ...over,
})

/** The attrs every page carries on the wire, empty when the page has none and COMPLETE with no job. */
const STEADY_PAGE = Object.freeze({ name: '', image: '', transcript: [], transcript_key: '', status: 'COMPLETE', error: '' })

/**
 * An InkContainerProvider over a note whose pages the test answers, built from
 * the note's block attrs (noteAttrs). A stored notebook (kind `digital-note`) is
 * held as the host holds it: its facts as the .meta the wire carries, and each
 * page an `ink-page` block. Any other kind is its one block, as the Live view is.
 */
export class FakeInkProvider {
  /** @type {string[]} the provider calls, in order */ calls = []
  /** @type {Set<any>} */ feedListeners = new Set()
  /** @type {Set<any>} */ modelListeners = new Set()
  /** @type {Map<string, {page?: any, drawing?: string, seq: number, key?: string}>} what loadPage answers, by page */ answers = new Map()
  /** @type {Array<string|undefined>} the renderer each loadPage named, in order */ renderers = []
  /** @type {Array<{pageId: string, key: string, drawing: string}>} the drawings handed over, in order */ kept = []
  /** @type {boolean} when set, loadPage answers only when the test resolves it from `waiting` */ defer = false
  /** @type {boolean} when set, the note has no published log: loadPage rejects with InkNoteSyncing and noteSyncing is true */ syncing = false
  /** @type {Array<{pageId: string, resolve: (a: any) => void}>} */ waiting = []
  /** @type {any} what openOnTablet resolves with, or settles as when it is a promise; an Error rejects */ opening = { outcome: 'opened', reason: '' }
  /** @type {string} what the container is called */ name = ''
  /** @type {Record<string, boolean>} the container's abilities */ abilities = { transcribe: true, describe: true }
  /** @type {any} what newDocumentFromTranscript resolves with; an Error rejects */ made = 'doc-new'
  /** @type {any} what refreshDescription settles as when it is a promise; an Error or a string rejects */ described = undefined
  /** @type {any} the Live view's one block */ #block = null
  /** @type {Readonly<Record<string, string>>|null} a notebook's .meta */ #meta = null
  /** @type {any[]} a notebook's pages, as blocks in order */ #pages = []

  /** @type {string} */ #uuid
  /** @type {string} */ #kind

  /** @param {Record<string, any>} attrs the note's attrs, its pages in note.pages @param {string} [uuid] @param {string} [kind] */
  constructor(attrs, uuid = UUID, kind = 'digital-note') {
    this.#uuid = uuid
    this.#kind = kind
    this.#hold(attrs)
  }

  get #notebook() { return this.#kind === 'digital-note' }

  /** @param {Record<string, any>} attrs */
  #hold(attrs) {
    if (!this.#notebook) {
      this.#block = deepFrozen({ id: this.#uuid, kind: this.#kind, attrs })
      return
    }
    const { pages = [], ...note } = attrs.note || {}
    this.#meta = Object.freeze(this.#metaOf(attrs, note))
    this.#pages = pages.map((/** @type {any} */ p) => this.#page(p))
  }

  /**
   * A notebook's .meta as the wire carries it, from its block attrs: its facts,
   * each a string, a nested value its JSON.
   * @param {Record<string, any>} attrs @param {Record<string, any>} note the note without its pages
   * @returns {Record<string, string>}
   */
  #metaOf(attrs, note) {
    const device = attrs.note_device || {}
    return {
      uuid: this.#uuid, note_title: String(attrs.title || ''), note_created: String(note.created || ''),
      note_page_aspect: note.pageAspect === undefined ? '' : String(note.pageAspect), note_template: JSON.stringify(note.template ?? null),
      note_properties: JSON.stringify(note.properties || {}), note_device: String(device.name || ''), note_device_id: String(device.id || ''),
      note_device_model: String(device.model || ''), note_companion: String(attrs.note_companion || ''),
      note_source_id: String(attrs.note_source_id || ''),
    }
  }

  /** A page as the host holds it, naming its own address in its notebook as its `origin`.
   *  @param {Record<string, any>} entry @returns {any} */
  #page(entry) {
    return deepFrozen({ id: entry.id, kind: 'ink-page', attrs: { ...STEADY_PAGE, origin: originOf(this.#uuid, entry.id), ...structuredClone(entry) } })
  }

  getUuid() { return this.#uuid }
  getKind() { return this.#kind }
  getName() { return this.name }
  getAbilities() { return Object.freeze({ ...this.abilities }) }
  canTranscribe() { return this.abilities.transcribe === true }
  canDescribe() { return this.abilities.describe === true }
  getMeta() { return this.#notebook ? this.#meta : null }
  getOrder() { return this.#notebook ? this.#pages.map((p) => p.id) : [this.#uuid] }
  /** @param {string} id */
  getBlock(id) {
    if (!this.#notebook) return id === this.#uuid ? this.#block : null
    return this.#pages.find((p) => p.id === id) || null
  }

  /** @returns {string[]} every id a whole-container cue names: a notebook's pages, or the Live view's one block */
  #all() { return this.#notebook ? this.#pages.map((p) => p.id) : [this.#uuid] }

  /** @param {any} listener */
  subscribe(listener) {
    this.calls.push('subscribe')
    this.modelListeners.add(listener)
    listener.onChanged({ blockIds: this.#all(), orderChanged: true, replaced: [] })
  }

  /** @param {any} listener */
  unsubscribe(listener) { this.modelListeners.delete(listener) }

  /** @param {any} listener */
  subscribeFeed(listener) { this.calls.push('subscribeFeed'); this.feedListeners.add(listener) }

  /** @param {any} listener */
  unsubscribeFeed(listener) { this.feedListeners.delete(listener) }

  /** A page answers as the wire does: its kept drawing only to an asker naming a renderer, the page otherwise.
   *  @param {string} pageId @param {string} [renderer] */
  loadPage(pageId, renderer) {
    this.calls.push('loadPage ' + pageId)
    this.renderers.push(renderer)
    if (this.syncing) return Promise.reject(new InkNoteSyncing(pageId))
    if (this.defer) return new Promise((resolve) => this.waiting.push({ pageId, resolve }))
    const answer = this.answers.get(pageId)
    if (!answer) return Promise.reject(new Error('no page ' + pageId))
    const drawing = renderer && answer.drawing ? answer.drawing : null
    return Promise.resolve(deepFrozen(structuredClone({ page: drawing ? null : answer.page, drawing, seq: answer.seq, key: answer.key || '' })))
  }

  noteSyncing() { return Promise.resolve(this.syncing) }

  /** @param {string} pageId @param {string} key @param {string} drawing */
  keepDrawing(pageId, key, drawing) { this.kept.push({ pageId, key, drawing }) }

  /** @param {string} pageId */
  pageViewed(pageId) { this.calls.push('pageViewed ' + pageId) }

  /** @param {string|null} pageId */
  openOnTablet(pageId) {
    this.calls.push('openOnTablet ' + pageId)
    return Promise.resolve(this.opening).then((o) => {
      if (o instanceof Error) throw o
      return deepFrozen(structuredClone(o))
    })
  }

  /** @param {string} blockId */
  requestRetry(blockId) { this.calls.push('requestRetry ' + blockId) }

  /** @param {string} pageId */
  newDocumentFromTranscript(pageId) {
    this.calls.push('newDocumentFromTranscript ' + pageId)
    return Promise.resolve(this.made).then((m) => {
      if (m instanceof Error) throw m
      return m
    })
  }

  refreshDescription() {
    this.calls.push('refreshDescription')
    return Promise.resolve(this.described).then((d) => {
      if (d instanceof Error || typeof d === 'string') throw d
    })
  }

  /** @returns {number} how many pages have been asked for */
  get loads() { return this.calls.filter((c) => c.startsWith('loadPage')).length }

  /** The whole note changes, and every follower is cued. @param {Record<string, any>} attrs */
  setAttrs(attrs) {
    this.#hold(attrs)
    this.#cue(this.#all(), true)
  }

  /**
   * One page's attrs change, as a block-attrs-updated of it is merged.
   * @param {string} pageId @param {Record<string, any>} attrs
   */
  setPage(pageId, attrs) {
    this.#pages = this.#pages.map((p) => (p.id === pageId ? deepFrozen({ ...p, attrs: { ...p.attrs, ...structuredClone(attrs) } }) : p))
    this.#cue([pageId], false)
  }

  /** A page is inserted at `index`. @param {Record<string, any>} entry @param {number} index */
  insertPage(entry, index) {
    this.#pages = [...this.#pages.slice(0, index), this.#page(entry), ...this.#pages.slice(index)]
    this.#cue([entry.id], true)
  }

  /** The note is called `name`, as a container-updated is taken: the cue names no block. @param {string} name */
  rename(name) {
    this.name = name
    this.#cue([], false)
  }

  /** A page is removed. @param {string} pageId */
  removePage(pageId) {
    this.#pages = this.#pages.filter((p) => p.id !== pageId)
    this.#cue([pageId], true)
  }

  /** @param {string[]} blockIds @param {boolean} orderChanged */
  #cue(blockIds, orderChanged) {
    for (const listener of [...this.modelListeners]) listener.onChanged({ blockIds, orderChanged, replaced: [] })
  }

  /** @param {Record<string, any>} event */
  emit(event) {
    const frozen = deepFrozen(structuredClone(event))
    for (const listener of [...this.feedListeners]) listener.onFeed(frozen)
  }
}

/** Animation frames, run only when the test says. */
export class Frames {
  /** @type {Map<number, FrameRequestCallback>} */ queued = new Map()
  /** @type {number[]} */ cancelled = []
  #next = 1

  install() {
    vi.stubGlobal('requestAnimationFrame', (/** @type {FrameRequestCallback} */ cb) => { const id = this.#next++; this.queued.set(id, cb); return id })
    vi.stubGlobal('cancelAnimationFrame', (/** @type {number} */ id) => { this.cancelled.push(id); this.queued.delete(id) })
  }

  run() {
    const due = [...this.queued.values()]
    this.queued.clear()
    for (const cb of due) cb(0)
  }
}

/**
 * Stands in for ResizeObserver: an element observed takes `size` at once, as a
 * browser reports the size of an element it starts observing, and the test says
 * when it takes another.
 */
export class Resizes {
  /** @type {[number, number]|null} the content size an element observed takes at once; null for none */ size = null
  /** @type {Set<{cb: Function, targets: Set<Element>}>} */ #observers = new Set()

  install() {
    const resizes = this
    const observers = this.#observers
    vi.stubGlobal('ResizeObserver', class {
      #entry
      /** @param {Function} cb */
      constructor(cb) { this.#entry = { cb, targets: new Set() }; observers.add(this.#entry) }
      /** @param {Element} el */
      observe(el) {
        this.#entry.targets.add(el)
        if (resizes.size) resizes.resize(el, ...resizes.size)
      }
      /** @param {Element} el */
      unobserve(el) { this.#entry.targets.delete(el) }
      disconnect() { observers.delete(this.#entry) }
    })
  }

  /** @returns {number} the observers connected */
  get observing() { return this.#observers.size }

  /** @param {Element} el @param {number} width @param {number} height its content box */
  resize(el, width, height) {
    for (const o of [...this.#observers]) {
      if (o.targets.has(el)) o.cb([{ target: el, contentRect: { width, height } }], o)
    }
  }
}

/** A page's own address in its notebook, as Go writes its `origin`. @param {string} notebook @param {string} pageId */
export const originOf = (notebook, pageId) => `sieve://${notebook}/${pageId}`

/**
 * The host's InkPagePort with `provider`'s notebook mounted in its tab, as the
 * workspace adopts it; it opens nothing of its own.
 * @param {any} provider
 */
export const inkPagesOver = (provider) => {
  const documents = { load: vi.fn(() => Promise.reject(new Error('nothing is opened in a mounted notebook'))) }
  const feed = { open: vi.fn(), close: vi.fn() }
  const port = new InkConnections(/** @type {any} */ (documents), /** @type {any} */ (feed), { resolve: vi.fn(() => Promise.resolve(null)) }, /** @type {any} */ (fakeServices()))
  port.adopt(provider)
  return port
}

/**
 * A notebook reached through the bound services, on the real host data plane
 * (DocumentService and the follower models) over fakeServices, and the host's
 * InkPagePort over it: the test resolves each page's `origin` to the notebook,
 * and Go's answers to its load and its pages are what the notebook holds. What
 * reaches its model and its ink events the test raises, as the workspace would
 * hand them on.
 */
export class NotebookWire {
  /** @type {string} */ uuid
  /** @type {FakeInkProvider} what the notebook holds: its .meta, its pages and their answers */ notebook
  /** @type {import('../../src/static/container/document-service.js').DocumentService} */ documents
  /** @type {ReturnType<typeof fakeServices>} */ services
  /** @type {ContainerModelFeed} */ feed
  /** @type {Map<string, {found: boolean, uuid: string, blockId: string}>} what each address resolves to */ targets = new Map()
  /** @type {any} */ resolver
  /** @type {InkConnections} */ port

  /** @param {string[]} ids the notebook's pages @param {string} [uuid] */
  constructor(ids, uuid = UUID) {
    this.uuid = uuid
    this.notebook = new FakeInkProvider(noteAttrs(ids), uuid)
    for (const id of ids) {
      this.notebook.answers.set(id, { page: exportPage([pen('s-' + id)]), seq: 10 })
      this.targets.set(originOf(uuid, id), { found: true, uuid, blockId: id })
    }
    const rig = documentRig({ uuid: '' })
    this.services = rig.services
    this.documents = rig.documentService
    this.feed = rig.feed
    this.services.editor.Load.mockImplementation((/** @type {string} */ asked) => Promise.resolve(content(asked, {
      kind: 'digital-note', name: this.notebook.getName(), meta: /** @type {any} */ (this.notebook.getMeta()),
      abilities: this.notebook.getAbilities(), blocks: this.notebook.getOrder().map((id) => /** @type {any} */ (this.notebook.getBlock(id))),
    })))
    this.services.notebooks.InkPage.mockImplementation((/** @type {string} */ _uuid, /** @type {string} */ pageId) => {
      const answer = this.notebook.answers.get(pageId)
      return answer
        ? Promise.resolve({ pageId, seq: answer.seq, key: '', page: answer.page, after: [] })
        : Promise.reject(Object.assign(new Error('no page ' + pageId), { cause: { reason: '', pageId } }))
    })
    this.resolver = { resolve: vi.fn((/** @type {string} */ uri) => Promise.resolve().then(() => this.targets.get(uri) ?? { found: false, uuid: '', blockId: '' })) }
    this.port = new InkConnections(this.documents, this.feed, this.resolver, /** @type {any} */ (this.services))
  }

  /** @param {string} pageId @returns {string} */
  origin(pageId) { return originOf(this.uuid, pageId) }

  /** @returns {number} how many times the notebook was loaded */
  get loads() { return this.services.editor.Load.mock.calls.filter((c) => c[0] === this.uuid).length }

  /** @returns {boolean} whether a model of the notebook is open */
  get open() { return this.feed.get(this.uuid) !== null }

  /** @returns {string[]} the blocks whose job was asked to run again, in order */
  get retried() { return this.services.editor.RetryBlockJob.mock.calls.filter((c) => c[0] === this.uuid).map((c) => c[1]) }

  /** Lets the notebook's load and its pages' asks be answered. */
  async connect() { await NotebookWire.#drain() }

  /** Lets every page asked for be answered. */
  async answerPages() { await NotebookWire.#drain() }

  /** Runs every promise job queued, and every one those queue. */
  static async #drain() { for (let i = 0; i < 3; i++) await new Promise((resolve) => setTimeout(resolve, 0)) }

  /** Raises one ink event of the notebook. @param {Record<string, any>} event */
  ink(event) { this.services.events.emit('notebook:ink', { uuid: this.uuid, ...event }) }

  /** A job changed the page `id`'s attrs by `patch`, told to the notebook's model.
   *  @param {string} id @param {Record<string, any>} patch */
  pageChanged(id, patch) {
    const model = this.feed.get(this.uuid)
    const block = model && model.getBlock(id)
    if (!model || !block) return
    model.applyBlockChanged({ uuid: this.uuid, block: { id, kind: block.kind, attrs: { ...block.attrs, ...patch } } })
  }

  /** The page `id` left the notebook, as a call's change. @param {string} id */
  pageRemoved(id) {
    this.feed.get(this.uuid)?.applyChange({ kind: ChangeKind.ChangeRemoved, id })
  }
}

export const settle = async () => { for (let i = 0; i < 6; i++) await Promise.resolve() }

export const renderer = new InkRenderer({ getStroke })

/** @param {HTMLElement} root */
export const svgOf = (root) => /** @type {SVGSVGElement} */ (root.querySelector('.ink-page__sheet > svg'))
/** @param {HTMLElement} root @param {string} layer */
export const layer = (root, layer) => /** @type {Element} */ (root.querySelector(`g[data-ink="${layer}"]`))
/** @param {ParentNode} root @returns {string|null} the text printed at the head of the page drawn; null for none */
export const headingOf = (root) => root.querySelector('g[data-ink="ruling"] > text')?.textContent ?? null
/** @param {HTMLElement} root @param {string} id */
export const strokeEls = (root, id) => [...root.querySelectorAll('[data-stroke]')].filter((el) => el.getAttribute('data-stroke') === id)
/** @param {ParentNode} root @returns {string[]} the path data of each tone band's layer, lightest first; '' for a band that draws nothing */
export const bandData = (root) => [0, 1, 2, 3, 4, 5, 6].map((i) => {
  const paths = root.querySelectorAll(`g[data-ink="b${i}"] > *`)
  expect(paths.length).toBeLessThanOrEqual(1)
  return paths.length ? String(paths[0].getAttribute('d')) : ''
})
/** @param {number} stroke @param {number} from @param {number} count */
export const points = (stroke, from, count) => Array.from({ length: count }, (_, i) => ({
  record: 'point', stroke, tool: null, widthClass: 0, x: 0.5 + (from + i) * 0.01, y: 0.4, pressure: 0.5, tMillis: (from + i) * 8, tiltX: 0, tiltY: 0,
}))
/** @param {number} stroke @param {'pen'|'pencil'} [tool] @param {number} [x] @param {number} [y] the stroke's origin */
export const begin = (stroke, tool = 'pen', x = 0, y = 0) => ({ record: 'begin', stroke, tool, widthClass: 2, x, y, pressure: 0, tMillis: 0, tiltX: 0, tiltY: 0 })
/** @param {number} x @param {number} y the top-left of the tablet's view */
export const view = (x, y) => ({ record: 'view', stroke: 0, tool: null, widthClass: 0, x, y, pressure: 0, tMillis: 0, tiltX: 0, tiltY: 0 })

/** The tablet's window with its top-left at (x, y): one sheet at one to one. @param {number} x @param {number} y */
export const tabletWindow = (x, y) => ({ x0: x, y0: y, x1: x + 1, y1: y + 1 / ASPECT })

/** @param {HTMLElement} root @returns {{x0: number, y0: number, x1: number, y1: number}} the viewBox, in page units */
export const shownWindow = (root) => {
  const [x, y, w, h] = String(svgOf(root).getAttribute('viewBox')).split(' ').map(Number)
  return { x0: x / GRID, y0: y / GRID, x1: (x + w) / GRID, y1: (y + h) / GRID }
}

/** @param {{x0: number, y0: number, x1: number, y1: number}} w @returns {string} the viewBox the renderer writes for it */
export const viewBoxOf = (w) => { const b = renderer.windowBox(w); return `${b.x} ${b.y} ${b.width} ${b.height}` }

/** Lays the sheet's SVG out at a size, as a browser would. @param {HTMLElement} root @param {DOMRect|any} rect */
export const layOut = (root, rect) => {
  const box = { left: 100, top: 50, width: 600, height: 800, ...rect }
  Object.assign(box, { right: box.left + box.width, bottom: box.top + box.height, x: box.left, y: box.top })
  svgOf(root).getBoundingClientRect = () => /** @type {DOMRect} */ (box)
  return box
}

/**
 * The workspace toolbar, over a host of its own in the document, showing `lens`.
 * @param {any} lens
 * @returns {{bar: HTMLElement, toolbar: WorkspaceToolbar}}
 */
export const toolbarFor = (lens) => {
  const bar = document.createElement('div')
  bar.id = 'editor-toolbar'
  document.body.appendChild(bar)
  const toolbar = new WorkspaceToolbar(bar)
  toolbar.show(lens)
  return { bar, toolbar }
}
/** @param {HTMLElement} bar @param {string} id @returns {HTMLButtonElement|null} the toolbar item of that id */
export const item = (bar, id) => /** @type {HTMLButtonElement|null} */ (bar.querySelector(`[id="${id}"]`))
/** @param {HTMLElement} bar @param {string} id */
export const tap = (bar, id) => /** @type {HTMLButtonElement} */ (item(bar, id)).click()
/** @param {HTMLElement} bar @param {string} id @returns {string|undefined} what the drop-down of that id says while closed */
export const faceOf = (bar, id) => item(bar, id)?.closest('.tb-select')?.querySelector('.tb-select__face')?.textContent ?? undefined
/** @param {HTMLElement} bar @param {string} id @returns {string[]} the texts of the drop-down's options, in order */
export const optionsOf = (bar, id) => [.../** @type {HTMLSelectElement} */ (/** @type {unknown} */ (item(bar, id))).options].map((o) => String(o.textContent))
/** Chooses `value` in the drop-down of that id, as the reader does. @param {HTMLElement} bar @param {string} id @param {string} value */
export const choose = (bar, id, value) => {
  const select = /** @type {HTMLSelectElement} */ (/** @type {unknown} */ (item(bar, id)))
  select.value = value
  select.dispatchEvent(new Event('change', { bubbles: true }))
}
/**
 * Right-clicks `target` at a client point (0, 0 is the menu key's), and returns
 * the event and the context-menu intents the lens raised.
 * @param {any} lens @param {Element} target @param {number} [clientX] @param {number} [clientY]
 */
export const rightClick = (lens, target, clientX = 300, clientY = 200) => {
  /** @type {any[]} */
  const intents = []
  const off = lens.onEvent((/** @type {any} */ e) => { if (e.type === 'context-menu') intents.push(e) })
  const event = new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX, clientY })
  let escaped = false
  const outside = () => { escaped = true }
  document.addEventListener('contextmenu', outside)
  target.dispatchEvent(event)
  document.removeEventListener('contextmenu', outside)
  off()
  return { event, intents, escaped }
}
/** @param {{items: ReadonlyArray<any>}} intent @returns {string[]} its entries, a divider as `—` and a disabled entry in brackets */
export const menuOf = (intent) => intent.items.map((i) => (i.type === 'divider' ? '—' : i.disabled ? `[${i.label}]` : i.label))
/** @param {HTMLElement} bar @returns {string[]} the ids of the toolbar's items, in order, each group's own in it */
export const toolbarIds = (bar) => [...bar.querySelectorAll('[id]')].map((el) => el.id)
/** @param {HTMLElement} bar @returns {Record<string, string[]>} each place of the toolbar drawn, by name, and the ids of its items in order, a separator as `|` */
export const placesOf = (bar) => Object.fromEntries([...bar.children].map((place) => [
  String(place.className).replace('tb-place tb-place--', ''),
  [...place.querySelectorAll('[id], .tb-sep')].map((el) => (el.classList.contains('tb-sep') ? '|' : el.id)),
]))
/** @param {HTMLElement} root @param {string} action */
export const press = (root, action) => /** @type {HTMLButtonElement} */ (root.querySelector(`[data-ink-action="${action}"]`)).click()
/** @param {HTMLElement} root @param {string} key @param {KeyboardEventInit} [mods] */
export const key = (root, key, mods = {}) => {
  const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...mods })
  const page = /** @type {HTMLElement} */ (root.querySelector('.ink-page'))
  page.dispatchEvent(event)
  return event
}
/** @param {HTMLElement} root @param {WheelEventInit} init */
export const wheel = (root, init) => {
  const event = new WheelEvent('wheel', { bubbles: true, cancelable: true, ...init })
  // happy-dom's WheelEvent keeps only the deltas of its init.
  for (const [name, value] of Object.entries(init)) {
    if (/** @type {any} */ (event)[name] !== value) Object.defineProperty(event, name, { value })
  }
  const surround = /** @type {HTMLElement} */ (root.querySelector('.ink-page__surround'))
  surround.dispatchEvent(event)
  return event
}
/** Drags the sheet with the primary button, the modifier keys `mods` held.
 *  @param {HTMLElement} root @param {number[][]} path client points @param {PointerEventInit} [mods] */
export const drag = (root, path, mods = {}) => {
  const sheet = /** @type {HTMLElement} */ (root.querySelector('.ink-page__sheet'))
  const at = (/** @type {string} */ type, /** @type {number[]} */ [clientX, clientY]) =>
    sheet.dispatchEvent(new PointerEvent(type, { bubbles: true, cancelable: true, button: 0, pointerId: 1, clientX, clientY, ...mods }))
  at('pointerdown', path[0])
  for (const p of path.slice(1)) at('pointermove', p)
  at('pointerup', path[path.length - 1])
}
/** @param {{x0: number, y0: number, x1: number, y1: number}} actual @param {{x0: number, y0: number, x1: number, y1: number}} expected */
export const expectWindow = (actual, expected) => {
  for (const k of /** @type {const} */ (['x0', 'y0', 'x1', 'y1'])) expect(actual[k]).toBeCloseTo(expected[k], 3)
}
/** @param {'end'|'remove'} record @param {number} stroke */
export const mark = (record, stroke) => ({ record, stroke, tool: null, widthClass: 0, x: 0, y: 0, pressure: 0, tMillis: 0, tiltX: 0, tiltY: 0 })

/**
 * Stands in for the clipboard's PNG write: every image an ink lens copies is
 * kept, as the SVG it would be drawn from and the size it would be drawn at.
 * @returns {Array<{svg: string, width: number, height: number}>}
 */
export const copiedImages = () => {
  /** @type {Array<{svg: string, width: number, height: number}>} */
  const copied = []
  vi.spyOn(ImageClipboard.prototype, 'copySvg').mockImplementation((svg, width, height) => {
    copied.push({ svg, width, height })
    return Promise.resolve()
  })
  return copied
}
