// @ts-check
// BlockRenderer: a LIVE, STATEFUL, LENS-BLIND, PROTOCOL-BLIND object that BUILDS
// ITSELF and speaks BUSINESS VERBS.
//
//   constructor(block, provider?, handleBuild?, options?)
//       - block        : the typed SieveBlock, never a raw attr map
//       - provider     : the outbound effect boundary — a BlockContainerProvider.
//                        A renderer speaks facade verbs and never a transport.
//                        Omitted for SCRATCH instances, which are inert.
//       - handleBuild  : nullable region-build interceptor (HANDLE IT OR I WILL),
//                        the one channel a lens uses to take over a region:
//                        handleBuild(renderer, region, container, block) → bool.
//                        false → EXTERNALLY MANAGED: the base places `container`,
//                        records the claim, skips the hook, and update() skips
//                        the region permanently.
//       - options      : { readOnly, drawnBlocks, container, inkPages,
//                        blockRetry } — see below. A renderer handed a DrawnBlocks (drawn-blocks.js)
//                        adds itself under its block's id when it renders and
//                        removes itself in destroy(); an override of destroy()
//                        calls super.destroy(). `container` is the uuid of the
//                        container the block is drawn from, for a renderer with
//                        no provider to name it; a provider's uuid wins.
//                        `inkPages` is the host's InkPagePort, through which a
//                        notebook's page is drawn from its address; a renderer
//                        that draws child blocks hands it on to theirs.
//                        `blockRetry` is the BlockRetryPort a child block is
//                        handed by the view composing it: the one outbound
//                        verb of a block drawn without a provider.
//                        `lensHost` is the LensHost of the lens drawing the
//                        block (contract/lens-host.js): its desktop, which
//                        opens an address, and its look, whose change says to
//                        draw again what was drawn from it. A renderer handed
//                        none has the inert one; a renderer that draws child
//                        blocks hands it on.
//
//   READ-ONLY is a FRAMEWORK CONCEPT, not a lens's private arrangement. A block
//   is drawn read-only when it is a RECORD of something rather than a live thing
//   to work on — the material a question was composed of, a quoted turn, an
//   archived view.
//
//   IT FORBIDS MUTATION, NOT EXPLORATION. A renderer honouring it draws its full
//   anatomy and its normal chrome and disables only what EDITS or MUTATES the
//   block — an editable text surface, an action that writes, a control that
//   persists a mode. Everything that changes how the block is READ stays fully
//   interactive: a log keeps its filter and column controls, code keeps
//   selection and copy, a diagram keeps pan, zoom and expand. A kind whose read
//   affordance normally persists its state holds it locally instead, because a
//   record has no block of its own to write to.
//
//   The base does the general half: every outbound verb (_pushAttrs,
//   _pushContent, retry, stop) is inert, except that retry reaches a `blockRetry`
//   port when one was handed. A kind does the visible half by consulting
//   `this.readOnly` where it builds an affordance that edits or mutates, and
//   `this.canRetry` where it builds a Retry of its own.
//
//   render()  — base TEMPLATE (subclasses NEVER override): the shell, then per
//               region [consult handler → else invoke the build hook] in canonical
//               order (Header · Title · Body · Footer). render() ALONE yields the
//               complete block; each build hook runs EXACTLY once.
//
//   update(block) — THE inbound truth channel. A kind-authored override MUST call
//               super.update(block) first, then patch via recorded slot refs.
//
//   Core semantic API (setMode · setContent · retry · stop · expand) — consumers NEVER
//   see an attribute name or wire value. Kind-specific verbs live on the
//   subclass, self-invoked by its own chrome or called by a consumer that
//   constructed the concrete type. Never instanceof-sniffed.
//
//   _pushAttrs/_pushContent — the ONLY places semantic verbs become schema, so
//   each attr name appears in exactly one class: the kind's renderer.
//
// A renderer NEVER imports ProseMirror, never receives an editor/view reference,
// never touches window.* app buses, and its public API names no PM concept.

import { rendererStyles } from './renderer-style-registry.js'
import { renderSanctionedMarkdown } from './sanctioned-markdown.js'
import { applyHighlighting } from './highlighting.js'
import { SieveBlock, ContractViolation } from '../contract/sieve-block.js'
import { INERT_LENS_HOST } from '../contract/lens-host.js'
import { expandBlock } from '../ui/media-lightbox.js'

export { ContractViolation }

/** The block anatomy's region tokens (frozen, string-valued — DOM/debug legible). */
export const REGION = Object.freeze({ HEADER: 'header', TITLE: 'title', BODY: 'body', FOOTER: 'footer' })

/**
 * What a host says of how a block is drawn (see the head of this file).
 * @typedef {{readOnly?: boolean, drawnBlocks?: import('./drawn-blocks.js').DrawnBlocks|null, container?: string,
 *   inkPages?: import('../contract/ink-container-provider.js').InkPagePort|null,
 *   blockRetry?: import('../contract/container-provider.js').BlockRetryPort|null,
 *   lensHost?: import('../contract/lens-host.js').LensHost|null}} RenderOptions
 */

export class BlockRenderer {
  /** CSS text using ONLY --theme-* vars for colour. Subclasses override. */
  static styles = ''

  /**
   * Root element class(es), declared as DATA. The block roots are heterogeneous
   * (`sieve-block--diagram`, `sieve-ai-block ai-block`, `web-clip-block`, …), so
   * the shell class stays kind-owned rather than canonical.
   * @type {string}
   */
  static rootClass = ''

  /**
   * The document typography scope: the class every renderer root wears beside
   * its rootClass, and the editor root wears too, so that a block reads the same
   * drawn inside ProseMirror or out of it. The editor-only rules (caret,
   * placeholder, root box) stay on `.tiptap`; every typography rule in
   * editor.css is written against this class.
   * @returns {string}
   */
  static get TYPESET_CLASS() { return 'sieve-typeset' }

  /**
   * Whether this kind draws its own Retry for a failed block when it can retry,
   * declared as DATA. A view composing the block places no Retry of its own
   * beside a kind that does.
   * @type {boolean}
   */
  static drawsOwnRetry = false

  /** @type {SieveBlock} */ #block
  /** @type {import('../contract/container-provider.js').BlockContainerProvider|null} */ #provider
  /** @type {((renderer: BlockRenderer, region: string, container: HTMLElement, block: SieveBlock) => boolean)|null} */ #handleBuild
  /** @type {boolean} */ #readOnly = false
  /** @type {import('./drawn-blocks.js').DrawnBlocks|null} */ #drawnBlocks = null
  /** @type {string} */ #container = ''
  /** @type {import('../contract/ink-container-provider.js').InkPagePort|null} */ #inkPages = null
  /** @type {import('../contract/container-provider.js').BlockRetryPort|null} */ #blockRetry = null
  /** @type {import('../contract/lens-host.js').LensHost} */ #lensHost = INERT_LENS_HOST
  /** @type {Set<string>} */ #external = new Set()
  /** @type {HTMLElement|null} */ #root = null
  /** @type {HTMLElement|null} */ #header = null
  /** @type {HTMLElement|null} */ #title = null
  /** @type {HTMLElement|null} */ #footer = null
  /** @type {HTMLElement|null} */ #body = null

  /**
   * @param {SieveBlock} block  the typed block
   * @param {import('../contract/container-provider.js').BlockContainerProvider|null} [provider]  omitted for scratch instances
   * @param {(renderer: BlockRenderer, region: string, container: HTMLElement, block: SieveBlock) => boolean} [handleBuild]
   * @param {RenderOptions} [options]
   */
  constructor(block, provider, handleBuild, options) {
    if (new.target === BlockRenderer) {
      throw new ContractViolation('BlockRenderer is abstract — extend it, never instantiate it directly')
    }
    if (!(block instanceof SieveBlock)) {
      throw new ContractViolation(`${new.target.name}: construct with a SieveBlock, never a raw attr map`)
    }
    if (this.update === BlockRenderer.prototype.update) {
      throw new ContractViolation(`${new.target.name} must implement update(block)`)
    }
    rendererStyles.register(new.target)
    this.#block = block
    this.#provider = provider || null
    this.#handleBuild = handleBuild || null
    this.#readOnly = !!(options && options.readOnly)
    this.#drawnBlocks = (options && options.drawnBlocks) || null
    this.#container = String((options && options.container) || '')
    this.#inkPages = (options && options.inkPages) || null
    this.#blockRetry = (options && options.blockRetry) || null
    this.#lensHost = (options && options.lensHost) || INERT_LENS_HOST
  }

  get block() { return this.#block }

  /**
   * Is this block drawn as a RECORD rather than a live thing to work on? A kind
   * consults it where it builds an affordance that edits or mutates, and offers
   * that affordance only when it is false. @returns {boolean}
   */
  get readOnly() { return this.#readOnly }

  /**
   * Can retry() reach anything: a writable provider, or a BlockRetryPort?
   * @returns {boolean}
   */
  get canRetry() { return (!!this.#provider && !this.#readOnly) || !!this.#blockRetry }

  /**
   * Can stop() reach anything: a writable provider? A block drawn through a
   * BlockRetryPort cannot be stopped.
   * @returns {boolean}
   */
  get canStop() { return !!this.#provider && !this.#readOnly }

  /** Whether this renderer's kind draws its own Retry (`drawsOwnRetry`). @returns {boolean} */
  get drawsOwnRetry() { return /** @type {typeof BlockRenderer} */ (this.constructor).drawsOwnRetry }
  /** The DrawnBlocks this renderer was handed, for a renderer that draws child
   *  blocks to hand on to theirs; null when it was handed none.
   *  @returns {import('./drawn-blocks.js').DrawnBlocks|null} */
  get _drawnBlocks() { return this.#drawnBlocks }
  /** The host's InkPagePort this renderer was handed, for a renderer that draws a
   *  notebook's page or child blocks; null when it was handed none.
   *  @returns {import('../contract/ink-container-provider.js').InkPagePort|null} */
  get _inkPages() { return this.#inkPages }
  /** The LensHost this renderer was handed, the inert one when it was handed
   *  none. @returns {import('../contract/lens-host.js').LensHost} */
  get _lensHost() { return this.#lensHost }
  get id() { return this.#block.id }
  /** The block root element (available after render()). */
  get root() { return this.#root }
  get header() { return this.#header }
  get title() { return this.#title }
  /** The recorded BODY region: hook-built, or a container a lens claimed. */
  get body() { return this.#body }
  get footer() { return this.#footer }
  /** Is this region externally managed (claimed via handleBuild)? @param {string} region */
  externallyManaged(region) { return this.#external.has(region) }

  /**
   * Build the complete block DOM — shell, then Header · Title · Body · Footer.
   * @returns {HTMLElement}
   */
  render() {
    if (this.#root) return this.#root   // guard against a double render()
    const root = document.createElement('div')
    const cls = /** @type {typeof BlockRenderer} */ (this.constructor).rootClass
    root.className = cls ? `${cls} ${BlockRenderer.TYPESET_CLASS}` : BlockRenderer.TYPESET_CLASS
    if (this.id) root.setAttribute('data-id', this.id)
    if (this.#block.kind) root.setAttribute('data-kind', this.#block.kind)
    this.#root = root

    const header = this.#buildRegion(root, REGION.HEADER, () => this.buildHeader())
    this.#header = header && header.nodeType === 1 ? /** @type {HTMLElement} */ (header) : null

    const title = this.#buildRegion(root, REGION.TITLE, () => this.buildTitle(), (el) => {
      el.classList.add('sieve-block__heading')
      el.contentEditable = 'false'
    })
    this.#title = title && title.nodeType === 1 ? /** @type {HTMLElement} */ (title) : null

    const body = this.#buildRegion(root, REGION.BODY, () => this.buildBody())
    this.#body = body && body.nodeType === 1 ? /** @type {HTMLElement} */ (body) : null

    const footer = this.#buildRegion(root, REGION.FOOTER, () => this.buildFooter(), (el) => {
      el.classList.add('sieve-block__footer')
    })
    this.#footer = footer && footer.nodeType === 1 ? /** @type {HTMLElement} */ (footer) : null

    if (this.#drawnBlocks) this.#drawnBlocks.add(this.id, this)
    return root
  }

  /**
   * One region: consult the interceptor, else run the hook. A claimed region gets
   * a base-made container the handler may DECORATE before returning false; the
   * hook is skipped and never sees the region.
   * @param {HTMLElement} root @param {string} region @param {() => Node|null} hook
   * @param {(el: HTMLElement) => void} [stamp]  uniform framework stamping
   * @returns {Node|null}
   */
  #buildRegion(root, region, hook, stamp) {
    if (this.#handleBuild) {
      const container = document.createElement('div')
      if (this.#handleBuild(this, region, container, this.#block) === false) {
        this.#external.add(region)
        if (stamp) stamp(container)
        root.appendChild(container)
        return container
      }
    }
    const el = hook()
    if (el) {
      if (stamp && el.nodeType === 1) stamp(/** @type {HTMLElement} */ (el))
      root.appendChild(el)
    }
    return el
  }

  /** Build the HEADER region, or null. @returns {Node|null} */
  buildHeader() { return null }
  /** Build the TITLE region, or null. @returns {HTMLElement|null} */
  buildTitle() { return null }
  /** Build the FOOTER region, or null. Ships unused. @returns {Node|null} */
  buildFooter() { return null }
  /** Build + fill the BODY, recording slot refs. @returns {Node|null} */
  buildBody() { return null }

  /**
   * THE inbound truth channel. A kind override MUST call super.update(block)
   * first, then patch via recorded slot refs — claimed regions recorded no refs,
   * so ref-guarded patches skip them naturally.
   * @param {SieveBlock} block
   */
  update(block) {
    if (!(block instanceof SieveBlock)) {
      throw new ContractViolation(`${this.constructor.name}.update: expects a SieveBlock`)
    }
    this.#block = block
  }

  /** Releases timers/observers/listeners this renderer owns, and takes it out
   *  of the DrawnBlocks it was handed. An override calls super.destroy(). */
  destroy() {
    if (this.#drawnBlocks) this.#drawnBlocks.remove(this.id, this)
  }

  /**
   * Draws one feature's complete mark set over what this renderer drew, in its
   * own way, replacing what it drew for that feature; an empty list clears it.
   * The renderer keeps the set and draws it again whenever it redraws its body.
   * A renderer that draws no text draws nothing.
   * @param {string} feature
   * @param {ReadonlyArray<import('../contract/container-update-listener.js').SieveTextMark>} marks
   */
  setTextMarks(feature, marks) {}

  /**
   * Shows one of its marks as the current one; index null shows none as
   * current. reveal brings it into view, or the block when the mark is not
   * drawn. Without reveal nothing scrolls.
   * @param {string} feature @param {number|null} index @param {boolean} reveal
   */
  showCurrentMark(feature, index, reveal) {}

  /** The drawn text its marks are found in, without its chrome; '' for a
   *  renderer that draws no text. @returns {string} */
  get markedText() { return '' }

  /**
   * The plain text a consumer copies for this block: the kind's own
   * bodyMarkdown() when it exposes one, else ''. Kinds with a cleaner raw value
   * override it.
   * @returns {string}
   */
  copyText() {
    const self = /** @type {any} */ (this)
    return typeof self.bodyMarkdown === 'function' ? String(self.bodyMarkdown() || '') : ''
  }

  /**
   * Switch presentation mode (MODE enum). Kinds declaring modes override.
   * @param {string} _mode
   */
  setMode(_mode) {
    throw new ContractViolation(`${this.constructor.name} does not declare modes (setMode)`)
  }

  /**
   * Outbound content truth report. Never paints the displayed body — in an editor
   * lens that body is PM's; truth returns via update(block).
   * @param {string} text
   */
  setContent(text) { this._pushContent(text) }

  /** Re-run the block's backend job. Kind-blind — Go knows what retry means.
   *  Through a writable provider, else through the `blockRetry` port; with
   *  neither it is inert. */
  retry() {
    if (this.#provider && !this.#readOnly) this.#provider.requestRetry(this.id)
    else if (this.#blockRetry) this.#blockRetry.retry(this.id)
  }

  /** Stop the block's running backend job. Kind-blind; through a writable
   *  provider only, else inert. */
  stop() {
    if (this.canStop) /** @type {import('../contract/container-provider.js').BlockContainerProvider} */ (this.#provider).requestStop(this.id)
  }

  /**
   * What the lightbox shows of this block, or null while it has nothing to
   * show. Expandable kinds override; any other kind is not expandable.
   * @returns {import('../ui/media-lightbox.js').ExpandSpec|null}
   */
  expandContent() {
    throw new ContractViolation(`${this.constructor.name} is not expandable (expandContent)`)
  }

  /** Opens expandContent() in the lightbox; nothing while it is null. */
  expand() {
    const spec = this.expandContent()
    if (spec) expandBlock(spec)
  }

  /**
   * The uuid of the container this block is drawn from — what a kind measures
   * "inside this document" against and resolves its own asset addresses
   * against: the provider's, else the `container` option's. '' for a scratch
   * instance given neither, which is mounted nowhere: a kind reading it must
   * treat everything as elsewhere.
   * @protected @returns {string}
   */
  get _container() { return this.#provider ? this.#provider.getUuid() : this.#container }

  /**
   * Whether the container this block is drawn from can transcribe what it holds
   * (ContainerProvider.canTranscribe); false for a block drawn with no provider.
   * @protected @returns {boolean}
   */
  get _canTranscribe() {
    const provider = this.#provider
    return !!provider && typeof provider.canTranscribe === 'function' && provider.canTranscribe()
  }

  /**
   * The ONLY place a kind's semantic verbs become wire schema. Scratch instances
   * have no provider and are inert: they author, never effect. So is a read-only
   * one, which is drawing a record of something rather than working on it.
   * @protected @param {Record<string, any>} patch
   */
  _pushAttrs(patch) {
    if (this.#provider && !this.#readOnly) this.#provider.requestSetBlock(this.id, patch)
  }

  /**
   * Hand the block's own text over. Which attr a kind keeps its text in is the
   * host's to resolve, so nothing here names one.
   * @protected @param {string} text
   */
  _pushContent(text) {
    if (this.#provider && !this.#readOnly) this.#provider.flush(this.id, text)
  }

  /**
   * TITLE/BODY markdown fill via the SANCTIONED markdown-it instance (html:false,
   * never the editor's html:true one), then highlight.
   * @param {HTMLElement} el @param {string} text — non-empty markdown text
   */
  fillTitle(el, text) {
    el.innerHTML = renderSanctionedMarkdown(text)
    applyHighlighting(el)
  }

  /**
   * Fill a title region from possibly-empty text, or HIDE it when empty (no
   * region, no divider).
   * @param {HTMLElement} el @param {string} [text]
   */
  fillTitleSlot(el, text) {
    const h = (text || '').trim()
    if (!h) { el.innerHTML = ''; el.style.display = 'none'; return }
    this.fillTitle(el, h)
    el.style.display = ''
  }

  /**
   * Fill a markdown body (empty → an empty paragraph).
   * @param {HTMLElement} el @param {string} markdown
   */
  fillBody(el, markdown) {
    el.innerHTML = markdown ? renderSanctionedMarkdown(markdown) : '<p></p>'
    applyHighlighting(el)
  }
}
