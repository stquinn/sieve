// @ts-check
// A Surface is one PRIVATE input surface of an editor: the TipTap WYSIWYG island,
// the raw-markdown textarea, or a lens's own drawing of its container. The editor swaps surfaces in place via setMode;
// the surface owns its own DOM subtree, its debounced doc-sync, and how a
// container change lands in its representation. The editor never reaches into a
// surface's DOM — it drives only this contract.

/**
 * A server render-back op message (WS shape, frozen).
 * @typedef {object} ServerOp
 * @property {string} type — insert-block | replace-block | block-attrs-updated
 */

/**
 * An editor-domain event a surface REPORTS OUTWARD via the host editor's
 * `onSurfaceEvent` handler — producer-named plain data, never a consumer name: a
 * surface must not know an Ask panel or toolbar exists.
 * @typedef {{type: string, feature?: string, uuid?: string, uri?: string, seek?: string, blockId?: string, text?: string, x?: number, y?: number,
 *   items?: ReadonlyArray<import('../renderers/action-list.js').ContextMenuItem>}} SurfaceEventMsg
 */
/**
 * What a surface measures of what it shows, for the status bar. When `readout`
 * is present the bar shows its cells, in order, in place of the character and
 * line counts.
 * @typedef {{chars: number, lines: number, blockCount: number,
 *   readout?: ReadonlyArray<Readonly<{text: string, title: string}>>}} SurfaceStats
 */

export const SurfaceEvent = Object.freeze({
  /** The document content changed (a user edit settled into the surface). The
   *  surface holds the edit until it hands it to the container, which it
   *  reports as EDITS_HANDED. */
  DOC_CHANGED: Object.freeze({ type: 'doc-changed' }),
  /** The surface has handed the container every edit it was holding, or found
   *  it held none to hand. */
  EDITS_HANDED: Object.freeze({ type: 'edits-handed' }),
  /**
   * The document content changed WITHOUT the user authoring anything: the
   * framework projected the server's own truth into the doc. It grows the
   * document, so anything measuring it must follow — but it is not an edit, and
   * treating it as one shows the dirty dot on every freshly opened note.
   */
  DOC_PROJECTED: Object.freeze({ type: 'doc-projected' }),
  /** The selection/caret moved. */
  SELECTION_CHANGED: Object.freeze({ type: 'selection-changed' }),
  /** A ProseMirror transaction applied (selection may or may not have moved). */
  TRANSACTION: Object.freeze({ type: 'transaction' }),
  /** Focus moved within the surface (e.g. into a block's inner form control). */
  FOCUS_CHANGED: Object.freeze({ type: 'focus-changed' }),
  /**
   * The surface's OWN scroller moved, debounced before it fires. Routes to the
   * SelectionModel's setScroll silently, and NOT through SELECTION_CHANGED, which
   * re-derives the whole descriptor.
   */
  SCROLL_CHANGED: Object.freeze({ type: 'scroll-changed' }),
  /** What the surface offers the toolbar changed, its state included: the host
   *  asks for the toolbar's contents again. */
  TOOLBAR_CHANGED: Object.freeze({ type: 'toolbar-changed' }),
})

/**
 * The `type` of each surface event that asks the host for something rather than
 * reporting what happened. Each carries what the host needs to answer it:
 *
 *   open-container   uuid OR uri, and optionally seek — open what it names in
 *                    a tab of its own: a container's uuid the lens was handed,
 *                    or an address the lens was handed, passed on as it was
 *                    given. `seek`, beside a `uri`, is the text the opener is
 *                    looking for at that address, handed on to the lens that
 *                    reveals it (Lens.reveal) and read by nothing between
 *   open-file        uri — open the file a block names at this address with
 *                    the system's own application for it
 *   open-url         uri — open this web address in the system's browser
 *   context-menu     x, y, items — show the app's context menu of `items` at
 *                    that client point. A surface raises it with no items; the
 *                    lens it reports to supplies them.
 *   quote            blockId, text — the reader quoted `text`, as quoted,
 *                    from the block `blockId` of the container the lens shows:
 *                    put a quote of it into the message being written, once.
 *                    It is a hand-over and not a selection: raising it neither
 *                    moves the lens's selection nor reports a selection change,
 *                    and a selection that moves is never a quote. Blank text is
 *                    no quote.
 */
export const SurfaceIntent = Object.freeze({
  OPEN_CONTAINER: 'open-container',
  OPEN_FILE: 'open-file',
  OPEN_URL: 'open-url',
  CONTEXT_MENU: 'context-menu',
  QUOTE: 'quote',
})

export class AbstractSurface {
  /**
   * The editing mode this surface presents. The editor's mode IS the mounted
   * surface's mode, which is what makes a torn-down-limbo mode unrepresentable;
   * it changes only through showMode.
   * @abstract
   * @returns {string}
   */
  get mode() {
    throw new Error(this.constructor.name + ' must implement get mode()')
  }

  /**
   * Presents `mode` without being replaced, for a surface that presents more
   * than one mode itself. Answers whether it did; the base presents none, so the
   * editor presents another surface instead.
   * @param {string} _mode
   * @returns {boolean}
   */
  showMode(_mode) { return false }

  /** @returns {unknown|null} the live TipTap instance, or null for surfaces with none */
  get editorPane() { return null }

  /** @returns {string|null} the raw markdown body, or null for surfaces that hold
   *  none — wysiwyg never serialises the document, because Go owns markdown */
  get body() { return null }

  /** The surface's current document stats, from its OWN plain-text view. The
   *  editor delegates here so ALL TipTap access stays surface-private.
   *  @returns {SurfaceStats} */
  stats() {
    const text = this.body || ''
    const lines = text === '' ? 0 : text.split('\n').length
    return { chars: text.length, lines, blockCount: lines }
  }

  // The editor's find verbs delegate here, so all ProseMirror access stays
  // surface-private. A surface that draws no find marks stands on no match,
  // which is what nothing-of-nothing says.

  /** @returns {{current:number,total:number}} */
  findPosition() { return { current: 0, total: 0 } }

  /** @param {number} _delta @returns {{current:number,total:number}} */
  findStep(_delta) { return { current: 0, total: 0 } }

  /** Brings the find mark the reader stands on into view without moving the
   *  reader to another. Base surfaces draw none. */
  showFindMark() {}

  /** @returns {boolean} whether the find mark the reader stands on has been brought into view */
  findMarkShown() { return false }

  /** @returns {Record<string, any>|null} */
  currentFindMark() { return null }

  /**
   * Mounts the surface into the editor's root element and seeds it with content.
   * The root is owned by the editor; the DOM the surface builds under it is
   * private to the surface.
   * @abstract
   * @param {HTMLElement} rootEl
   * @param {unknown}     content — surface-specific seed
   */
  mount(rootEl, content) {
    throw new Error(this.constructor.name + ' must implement mount()')
  }

  /** Tears down the surface's DOM and timers. After unmount the surface is inert;
   *  a fresh instance is created for the next mount. @abstract */
  unmount() {
    throw new Error(this.constructor.name + ' must implement unmount()')
  }

  /**
   * The container changed: place what the cue names. ABSTRACT — a surface is a way
   * of showing a container, so how a change reaches the screen is what a concrete
   * surface is for.
   * @param {{blockIds: ReadonlyArray<string>, orderChanged: boolean, replaced?: ReadonlyArray<string>}} change
   * @param {any} provider the mounted container's provider (reads only)
   */
  applyContainerChange(change, provider) {
    throw new Error(this.constructor.name + ' must implement applyContainerChange()')
  }

  /** Paints the WHOLE container — the bootstrap cue, and a genuine LOAD. Abstract
   *  for the same reason. @param {any} provider */
  paintContainer(provider) {
    throw new Error(this.constructor.name + ' must implement paintContainer()')
  }

  /** Pastes a clipboard's text views through this surface's paste path. The base
   *  has none, so it reports that nothing was made of them and the caller falls
   *  back to a local insert.
   *  @param {string} text its text/plain view @param {string} [html] its text/html view
   *  @returns {Promise<'block'|'content'|'none'>} */
  pasteText(text, html) { return Promise.resolve('none') }

  /** Pastes text literally at the caret. The base has no caret, so nothing is
   *  pasted. @param {string} text @returns {boolean} true when the text was pasted */
  pastePlainText(text) { return false }

  /** Places clipboard-shaped entries through this surface's paste path at the
   *  caret. The base has none, so nothing is made of them.
   *  @param {import('../contract/container-provider.js').ContentEntry[]} entries
   *  @returns {Promise<'block'|'content'|'none'>} */
  pasteEntries(entries) { return Promise.resolve('none') }

  /** Places the files the desktop app holds from a file drop, at the point the
   *  drop landed. The base has no document to place them in.
   *  @param {number} x @param {number} y the point, as a DOM event's clientX and clientY
   *  @returns {boolean} whether the drop was placed */
  placeFileDrop(x, y) { return false }

  /**
   * The surface's content as ONE flat string, its text blocks joined by
   * newlines. It exists so a consumer outside the editor — a chip row pairing
   * `@Title` tokens to what it holds — can read what is written without seeing
   * the document structure, and it defines the coordinate space
   * `deletePlainRange` cuts in. The base has no text to offer.
   * @returns {string}
   */
  plainText() { return '' }

  /** Cuts `[start, end)` out of `plainText()` as one tracked edit. Offsets that
   *  name nothing are a no-op.
   *  @param {number} start @param {number} end */
  deletePlainRange(start, end) {}

  /** Marks the `@Title` tokens of these titles in what is drawn. A surface with
   *  no way to draw a mark ignores them, which is what "the mark is a reading
   *  affordance" means. @param {ReadonlyArray<string|undefined>} titles */
  setMentionTitles(titles) {}

  /** Marks the leading `/verb` token in what is drawn, when the host says the
   *  draft resolves to that command. A surface with no way to draw a mark ignores
   *  it. @param {string|null} verb */
  setCommandVerb(verb) {}

  /** Draws only the slide holding the caret, or everything again. A surface
   *  with no slides to draw ignores it. @param {boolean} presenting */
  setPresenting(presenting) {}

  /** Whether what this surface holds has a slide marker, which is what makes
   *  presenting it mean anything. @returns {boolean} */
  hasSlideMarkers() { return false }

  /** Draws one FEATURE's COMPLETE set of text marks for one block, replacing what
   *  was drawn for that pair; an empty set clears it. It is for a surface that
   *  draws a per-block feature its own way; one that draws none, or not that
   *  producer's, ignores it — which is what "a mark is a reading affordance"
   *  means. Find is not drawn from these: its result arrives whole through
   *  `setMarkResult`.
   *  @param {string} feature which producer found them
   *  @param {string} blockId
   *  @param {ReadonlyArray<import('../contract/container-update-listener.js').SieveTextMark>} marks */
  setTextMarks(feature, blockId, marks) {}

  /** Takes one FEATURE's whole result as the host holds it, after the
   *  `setTextMarks` calls of the same frame: the blocks with marks in reading
   *  order, and their count. A surface that walks a feature's marks — find —
   *  hands the result to a `MarkDelivery` over its lens's `DrawnBlocks`, which
   *  delivers each block's marks to what drew it and keeps the reader's place;
   *  a result arriving scrolls nothing. Any other surface ignores it.
   *  @param {string} feature
   *  @param {Readonly<import('../contract/container-update-listener.js').MarkResult>} result */
  setMarkResult(feature, result) {}

  /** The title of the `@Title` token at `pos`, or null where there is none. A
   *  surface that marks nothing has none anywhere.
   *  @param {number} pos a position in this surface's own coordinates
   *  @returns {string|null} */
  mentionTitleAt(pos) { return null }

  /** Flushes any pending debounced edit so Go's shadow is current before a save or
   *  a mode flip, and reports EDITS_HANDED when there was one. Idempotent. @abstract */
  flushPending() {
    throw new Error(this.constructor.name + ' must implement flushPending()')
  }

  /**
   * Inserts `url` at the caret as a hyperlink, via the Go paste round-trip that
   * fetches its title. NOT abstract: a surface with no inline marks has nothing to
   * insert into and honestly reports that it did not act. In the markdown SOURCE
   * surface the document is raw text, where writing `[x](url)` is the native
   * affordance.
   * @param {string} url
   * @returns {Promise<boolean>} whether a link was inserted
   */
  insertLink(url) { return Promise.resolve(false) }

  /**
   * The surface's own groups for the workspace toolbar, which its editor shows
   * ahead of the editor's own groups. A surface with nothing to offer returns
   * [], so its buttons are ABSENT rather than dimmed. Each button's closures run
   * on the surface's OWN live view. A surface whose answer changes reports
   * TOOLBAR_CHANGED.
   * @returns {import('../renderers/toolbar-button.js').ButtonGroup[]}
   */
  toolbarContents() { return [] }

  /**
   * Called when this surface's lens is activated or presented.
   * Concrete surfaces handle caret focus and scroll restoration according to fresh open vs tab return.
   * @param {{scroll?: number, fresh?: boolean, last?: unknown}} [info]
   */
  activated(info) {
    if (info && info.scroll != null) this.applyScroll(info.scroll)
  }

  /**
   * Raw selection/focus feed — the SelectionModel hook. Declared so the contract
   * is stable; base surfaces inherit this empty stub.
   * @returns {null}
   */
  feedSelection() { return null }

  /**
   * Restores focus/selection from a SelectionContext coordinate — the symmetric
   * WRITE side of feedSelection. The concrete surface turns the plain coordinate
   * back into a PM selection / block-inner focus / textarea focus. Base surfaces
   * have no live view, so the default is a no-op focus fallback.
   * @param {Partial<import('./document-editor/selection-model.js').SelectionContext>|null} ctx
   */
  applyPosition(ctx) { /* base: nothing to focus */ }

  /**
   * Puts the caret back where the reader left it, without moving it. It is what
   * chrome calls when it is done with the keyboard: a surface that took no
   * selection to restore still gets its editing focus back. Base surfaces have
   * no live view, so the default does nothing.
   */
  focusEditor() { /* base: nothing to focus */ }

  /**
   * The surface's own scroller position — the SCROLL_CHANGED feed hook, mirroring
   * feedSelection. The number is in the surface's own measure, which the host
   * keeps without reading and hands back to `applyScroll`. `null` when the
   * surface has no live scroller yet; the model treats null as "nothing to
   * report".
   * @returns {number|null}
   */
  feedScroll() { return null }

  /**
   * Restores (or parks) the surface's scroller position — the symmetric WRITE side
   * of feedScroll. Called both on a fresh document load and via applyPosition, to
   * preserve scroll across a same-session reload. `null`/`undefined` means leave
   * it alone; 0 is a real value, where the surface presents a container it has
   * never shown (a document's top).
   * @param {number|null|undefined} value
   */
  applyScroll(value) { /* base: nothing to scroll */ }

  /**
   * The reader's view of the container, as a value the host keeps while no
   * surface shows it and hands back to the next surface of the same lens over
   * the same container. It is opaque to the host. Null when the surface keeps
   * none.
   * @returns {unknown}
   */
  viewState() { return null }

  /**
   * The context-menu intent for a `contextmenu` event on this surface, at the
   * event's point; one raised from the keyboard, which has none, at the top-left
   * of `el`, inset.
   * @param {MouseEvent} event
   * @param {HTMLElement} el the surface's own element
   * @returns {SurfaceEventMsg}
   */
  contextMenuIntent(event, el) {
    if (event.clientX || event.clientY) return { type: SurfaceIntent.CONTEXT_MENU, x: event.clientX, y: event.clientY }
    const box = el.getBoundingClientRect()
    return { type: SurfaceIntent.CONTEXT_MENU, x: box.left + 16, y: box.top + 16 }
  }

  /**
   * Quote and truncate a snippet on a word boundary near 20 chars — the ONE
   * content-blind label helper both surfaces share. String-only: no PM or block
   * knowledge, so it belongs on the shared base.
   * @param {string} text
   * @returns {string}
   */
  quoteSnippet(text) {
    const s = (text || '').replace(/\s+/g, ' ').trim()
    if (!s) return 'Selection'
    if (s.length > 20) {
      let cut = s.slice(0, 20)
      const sp = cut.lastIndexOf(' ')
      if (sp > 8) cut = cut.slice(0, sp)
      return '"' + cut + '…"'
    }
    return '"' + s + '"'
  }
}

// Expose on window for classic-script access from editor.js.
window.SieveSurface = AbstractSurface
