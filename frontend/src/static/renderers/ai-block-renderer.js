// @ts-check
// AiBlockRenderer — the ai-block kind's look-and-feel: the block shell, the
// status BADGE (its header), the question TITLE, the answer BODY and
// the footer — the answer's status line above the attachment chip row — plus
// this kind's stylesheet. While its job runs, the footer offers Stop
// (StopControl) beside the status, when the renderer can stop the block.
//
// THE QUESTION IS A LIST OF BLOCKS, folded once and read in three places, one
// per slot: what it is ABOUT becomes the chain of local handles on the root and
// has no entry of its own — pointing shows as the lineage affordances on the
// blocks it points at, never as a mark in the question; what it was HANDED
// becomes the footer chip row; and what it IS — the body, whatever kinds it is
// composed of — is handed to QuestionListView to draw. The fold is
// QuestionList's, so this class and Go's prompt assembly classify the same
// element the same way.
//
// THE ANSWER IS A LIST OF BLOCKS IN THE SAME ENCODING, and it is offered TWO
// WAYS, because a host draws what it is able to draw. bodyElements() offers the
// list as blocks, for a host that can host blocks; bodyMarkdown() offers it as
// markdown — one span per element, in authored order — for one that cannot. An
// answer that is one span of prose reads the same either way, so the body of an
// ordinary exchange is byte for byte what it always was.
//
// buildBody() builds AND FILLS the body from bodyMarkdown(). In the editor lens
// the adapter claims the BODY region via handleBuild, so no #contentEl is
// recorded and the ref-guarded update() leaves the projected body to
// ProseMirror; the seam authors body content via FRESH scratch instances.

import { BlockRenderer } from './block-renderer.js'
import { aiBlockStyles } from './ai-block-renderer.styles.js'
import { isJobStale } from './job-status.js'
import { MentionTokens } from './mention-tokens.js'
import { ReferenceChip } from './reference-chip.js'
import { ReferenceRenderer } from './reference-renderer.js'
import { AddressState } from './address-status.js'
import { QuestionList } from './question-list.js'
import { QuestionListView } from './question-list-view.js'
import { registerBlockRenderer } from './block-kinds.js'
import { StopControl } from './stop-control.js'
import { BlockStatus } from '../generated/bindings/sieve/sieve/domain/models.js'

/** One attachment as this block shows it: the address is the truth, the title is
 *  what labels it. Nothing is resolved to build the prompt — the model is given
 *  the address and dereferences it itself (MCP `get_by_uri`) if it needs the
 *  contents.
 * @typedef {import('../generated/bindings/sieve/sieve/domain/models.js').Attachment} AiBlockAttachment */

/** `question` and `answer` are both ordered lists of the blocks that side of the
 *  exchange is composed of. Either may arrive as a plain string — what a
 *  standalone command's popup block carries, and what a producer that cannot
 *  compose blocks writes — and a string reads as the one prose element it is.
 * @typedef {{ id?: string, ref?: string, type?: 'ASK'|'EXPLAIN'|'BTW', status?: string, createdAt?: string, question?: import('./question-list.js').QuestionElement[]|string, answer?: import('./question-list.js').QuestionElement[]|string, error?: string|null, model?: string|null, supportsEmbedding?: boolean, attachments?: AiBlockAttachment[] }} AiBlockAttrs */

export class AiBlockRenderer extends BlockRenderer {
  static styles = aiBlockStyles
  static rootClass = 'sieve-ai-block ai-block'

  /** @type {HTMLElement|null} */ #badge = null
  /** @type {HTMLElement|null} */ #titleEl = null
  /** @type {HTMLElement|null} */ #contentEl = null
  /** @type {HTMLElement|null} the answer's status line, in the FOOTER region */ #statusEl = null
  /** @type {HTMLElement|null} the attachment chip row, in the FOOTER region */ #attachmentsEl = null
  /** @type {HTMLElement|null} where Stop sits, in the FOOTER region, beside the status */ #stopEl = null
  /** @type {QuestionListView|null} draws the question; built with the title */ #questionView = null
  /** @type {any} the question the title currently shows */ #drawnQuestion = null
  /** @type {any} the attachments the title's mention marks were made from */ #drawnAttachments = null
  /** @type {any} the question #folded was folded from */ #foldedFrom = null
  /** @type {import('./question-list.js').QuestionSlots|null} */ #folded = null
  /** @type {Array<(uri: string) => void>} open-the-target listeners */ #openListeners = []
  /** @type {import('./address-status.js').AddressStatus|null} the oracle for
   *  "is that document still there?" (null → a chip never learns it is dangling) */ #addresses = null

  /** The status badge — this kind's HEADER region. Also stamps the kind's own
   *  data-ai-ref on the root (the base stamps data-id). @returns {HTMLElement} */
  buildHeader() {
    this.#syncRoot(this.block.payload)
    this.#badge = document.createElement('span')
    this.#badge.className = 'ai-block__badge'
    this.#badge.contentEditable = 'false'
    this.#renderBadge(this.block.payload)
    return this.#badge
  }

  /** The question TITLE — the question list (base stamps sieve-block__heading).
   *  @returns {HTMLElement} */
  buildTitle() {
    this.#titleEl = document.createElement('div')
    this.#titleEl.className = 'ai-block__question'
    this.#questionView = new QuestionListView(this._container, { drawnBlocks: this._drawnBlocks, inkPages: this._inkPages, lensHost: this._lensHost })
    this.#fillQuestion(/** @type {AiBlockAttrs} */ (this.block.payload))
    return this.#titleEl
  }

  /** The answer/status BODY, self-filled. In the editor lens the adapter
   *  claims this region via handleBuild, so this hook never runs there.
   *  @returns {HTMLElement} */
  buildBody() {
    this.#contentEl = document.createElement('div')
    this.#contentEl.className = 'sieve-block__content'
    this.fillBody(this.#contentEl, this.bodyMarkdown())
    return this.#contentEl
  }

  /**
   * The FOOTER region: the status of an exchange that is not settled
   * (statusLine()), Stop while its job runs and this renderer can stop it, then
   * the ATTACHMENTS the question carried, as chips.
   * All are built ALWAYS and hidden when empty, never conditionally returned: a
   * region that was never built cannot appear on the update() that brings them.
   * The footer lies outside the body, so in the editor lens it is the
   * renderer's, never ProseMirror content.
   * @returns {HTMLElement}
   */
  buildFooter() {
    const footer = document.createElement('div')
    footer.className = 'ai-block__footer'
    // setAttribute, not the IDL property: the ATTRIBUTE is what a DOM parser reads.
    footer.setAttribute('contenteditable', 'false')
    this.#statusEl = document.createElement('div')
    this.#statusEl.className = 'ai-block__status'
    this.#attachmentsEl = document.createElement('div')
    this.#attachmentsEl.className = 'ai-block__attachments'
    this.#attachmentsEl.setAttribute('contenteditable', 'false')
    this.#stopEl = document.createElement('div')
    this.#stopEl.className = 'ai-block__stop'
    const job = this.canStop ? this.job : null
    if (job) this.#stopEl.appendChild(new StopControl(job).element)
    const progress = document.createElement('div')
    progress.className = 'ai-block__progress'
    progress.append(this.#statusEl, this.#stopEl)
    footer.append(progress, this.#attachmentsEl)
    const attrs = /** @type {AiBlockAttrs} */ (this.block.payload)
    this.#fillStatus()
    this.#fillAttachments(attrs)
    return footer
  }

  /**
   * Registers interest in "the user clicked an attachment chip", handing back
   * the address. A renderer never opens a document itself.
   * @param {(uri: string) => void} fn
   * @returns {() => void} unsubscribe
   */
  onOpenAttachment(fn) {
    this.#openListeners.push(fn)
    return () => { this.#openListeners = this.#openListeners.filter((l) => l !== fn) }
  }

  /**
   * Supplies the oracle that says whether an attachment's target still exists —
   * a BUSINESS collaborator, not transport, and one per editor so a redraw costs
   * no round trip. Optional: a bare page renders the cached faces.
   * @param {import('./address-status.js').AddressStatus|null} addresses
   */
  probeAttachmentsWith(addresses) {
    this.#addresses = addresses || null
    // Redraw: the call site may come either side of render(), and the row guards on its own ref.
    this.#fillAttachments(/** @type {AiBlockAttrs} */ (this.block.payload))
  }

  /**
   * The BLOCKS the body shows, or null when the body is a failure's message
   * rather than an answer.
   *
   * A host that can draw whole blocks — the editor lens, which projects each
   * element as a node of its own kind — takes this in preference to
   * bodyMarkdown(); a host that can only draw text falls back to that. An answer
   * element is a SETTLED record and carries no job of its own, so one that names
   * no status is complete rather than pending.
   *
   * An exchange that holds answer blocks shows them whatever its status, and
   * one still being answered shows the blocks it holds, none at first: its
   * status is the footer's (statusLine()), never the body's. Only an exchange
   * that ended unsettled holding none says so in the body.
   * @returns {import('./question-list.js').QuestionElement[]|null}
   */
  bodyElements() {
    const attrs = /** @type {AiBlockAttrs} */ (this.block.payload)
    const answer = QuestionList.elementsOf(attrs.answer).map((el) => ({
      kind: el.kind,
      attrs: Object.assign({ status: BlockStatus.BlockStatusComplete }, el.attrs),
    }))
    if ((attrs.status || BlockStatus.BlockStatusPending) === BlockStatus.BlockStatusComplete || answer.length > 0 || AiBlockRenderer.#answering(attrs)) return answer
    return null
  }

  /**
   * The status of an exchange that is not settled, as the footer shows it:
   * thinking while the job runs and no answer block has landed, still thinking
   * once one has, stopped once a person stopped a job that wrote some, cut short
   * once a job that wrote some failed, timed out or was given up on. '' for a
   * settled exchange and for one that ended holding no answer, whose end the
   * body shows instead.
   * @returns {string}
   */
  statusLine() {
    const attrs = /** @type {AiBlockAttrs} */ (this.block.payload)
    if ((attrs.status || BlockStatus.BlockStatusPending) === BlockStatus.BlockStatusComplete) return ''
    const held = QuestionList.elementsOf(attrs.answer).length > 0
    if (AiBlockRenderer.#answering(attrs)) return held ? AiBlockRenderer.STILL_THINKING : AiBlockRenderer.THINKING
    if (!held) return ''
    return (attrs.status === BlockStatus.BlockStatusStopped) ? AiBlockRenderer.STOPPED : AiBlockRenderer.CUT_SHORT
  }

  /** The footer's status while the job runs and no answer block has landed. */
  static THINKING = 'thinking'

  /** The footer's status while the job runs and answer blocks have landed. */
  static STILL_THINKING = 'still thinking'

  /** The footer's status once an answer that holds blocks ended unsettled. */
  static CUT_SHORT = 'The answer was cut short. Right-click to Retry.'

  /** The footer's status once a person stopped an answer that holds blocks. */
  static STOPPED = 'Stopped. Right-click to Retry.'

  /** The body of an exchange a person stopped before any answer block landed. */
  static STOPPED_BODY = 'Stopped. (Right-click to Retry)'

  /** Whether the exchange's job is running and not yet given up on.
   *  @param {AiBlockAttrs} attrs @returns {boolean} */
  static #answering(attrs) {
    const status = attrs.status || BlockStatus.BlockStatusPending
    return (status === BlockStatus.BlockStatusPending || status === BlockStatus.BlockStatusDispatched) && !isJobStale(attrs)
  }

  /**
   * The markdown the BODY shows — the answer whenever bodyElements() offers it,
   * '' while nothing has landed, else that it was stopped or the failure's
   * message. The renderer OWNS
   * this mapping.
   *
   * Still the whole story for a host that draws text: the failure messages, and
   * the answer wherever no richer projection is available (a bare page, and the
   * self-filled buildBody above).
   * @returns {string}
   */
  bodyMarkdown() {
    const attrs = /** @type {AiBlockAttrs} */ (this.block.payload)
    const status = attrs.status || BlockStatus.BlockStatusPending
    if (this.bodyElements()) return AiBlockRenderer.answerMarkdown(attrs.answer)
    if (status === BlockStatus.BlockStatusPending || status === BlockStatus.BlockStatusDispatched) return 'Request timed out. (Right-click to Retry)'
    if (status === BlockStatus.BlockStatusStopped) return AiBlockRenderer.STOPPED_BODY
    return (attrs.error || 'Request failed. (Right-click to Retry)').trim()
  }

  /**
   * An answer as the markdown it shows: every element rendered as the kind it
   * is, in authored order, one blank-line-separated span apiece. An element that
   * renders to nothing contributes no span, so a blank one leaves no gap.
   *
   * Whatever form the answer arrived in is read through QuestionList — both
   * slots of an exchange carry the same element encoding, and a plain string is
   * the one prose element it always was.
   * @param {any} answer
   * @returns {string}
   */
  static answerMarkdown(answer) {
    return QuestionList.elementsOf(answer)
      .map((el) => AiBlockRenderer.#elementMarkdown(el))
      .filter((md) => md.trim())
      .join('\n\n')
      .trim()
  }

  /**
   * One answer element as markdown, by kind: prose is its content, a kind whose
   * content is literal source text is that text fenced, a reference is a link
   * to what it addresses, and a page is its transcript read the same way. A
   * kind with no mapping of its own renders
   * whatever text it carries, so an answer composed of a kind this does not know
   * still reads.
   * @param {import('./question-list.js').QuestionElement} el
   * @returns {string}
   */
  static #elementMarkdown(el) {
    const attrs = el.attrs || {}
    switch (el.kind) {
      case 'reference': return AiBlockRenderer.#link(attrs)
      case 'code':
      case 'log':       return AiBlockRenderer.#fence(attrs.source, attrs.language)
      case 'diagram':   return AiBlockRenderer.#fence(attrs.source, attrs.diagramType)
      case 'ink-page':  return AiBlockRenderer.answerMarkdown(attrs.transcript)
      default:          return String(attrs.content || attrs.source || '')
    }
  }

  /**
   * Source text as a fenced block. The fence is longer than the longest backtick
   * run inside it, so source carrying its own fence — a model quoting markdown
   * back — cannot end the one around it.
   * @param {any} source @param {any} language @returns {string}
   */
  static #fence(source, language) {
    const text = String(source == null ? '' : source)
    if (!text.trim()) return ''
    const runs = text.match(/`+/g) || []
    const fence = '`'.repeat(runs.reduce((longest, run) => Math.max(longest, run.length + 1), 3))
    return fence + String(language == null ? '' : language).trim() + '\n' + text + '\n' + fence
  }

  /**
   * A reference element as one markdown link: its cached title is the text, the
   * address is the destination, and a reference with no title is labelled by its
   * address rather than left unclickable. An element addressing nothing renders
   * nothing.
   *
   * BOTH HALVES ARE HOSTILE INPUT — a title is whatever a document was called or
   * a model wrote, and a leaf may be an asset key carrying spaces and brackets —
   * so this escapes what would end a link early, by the same rule Go's
   * embedAttachments applies.
   * @param {Record<string, any>} attrs
   * @returns {string}
   */
  static #link(attrs) {
    const uri = String(attrs.uri || '').trim()
    if (!uri) return ''
    const title = String(ReferenceRenderer.faceOf(attrs).title || '').trim()
    const text = (title || uri).replace(/\\/g, '\\\\').replace(/([[\]])/g, '\\$1')
    const destination = /[ \t\n\r()<>\\]/.test(uri)
      ? '<' + uri.replace(/\\/g, '\\\\').replace(/([<>])/g, '\\$1').replace(/[\n\r]/g, '') + '>'
      : uri
    return '[' + text + '](' + destination + ')'
  }

  /** @param {import('../contract/sieve-block.js').SieveBlock} block */
  update(block) {
    super.update(block)
    const attrs = /** @type {AiBlockAttrs} */ (block.payload)
    this.#syncRoot(attrs)
    this.#renderBadge(attrs)
    this.#fillQuestion(attrs)
    this.#fillStatus()
    this.#fillAttachments(attrs)
    // Body patch is REF-GUARDED — a claimed body recorded no #contentEl.
    if (this.#contentEl) this.fillBody(this.#contentEl, this.bodyMarkdown())
  }

  /**
   * Draws the question AND marks the `@Title` tokens it attached, in that order:
   * the marking works on the RENDERED prose, so the rendering of the question is
   * untouched by it. Only the titles the block actually attached are marked, so
   * an email address or a stray `@` stays prose.
   *
   * A question with nothing to draw hides the region entirely — no title, no
   * divider.
   *
   * REDRAWN ONLY WHEN IT CHANGED. A question is settled at the moment it is
   * asked, while update() arrives on every edit anywhere in the document; the
   * guard is what keeps a keystroke from rebuilding every composed element.
   * @param {AiBlockAttrs} attrs
   */
  #fillQuestion(attrs) {
    const el = this.#titleEl
    const view = this.#questionView
    if (!el || !view) return
    if (attrs.question === this.#drawnQuestion && attrs.attachments === this.#drawnAttachments) return
    this.#drawnQuestion = attrs.question
    this.#drawnAttachments = attrs.attachments
    el.style.display = view.fill(el, QuestionList.drawn(attrs.question, this._container)) ? '' : 'none'
    MentionTokens.mark(el, this.#attachmentsOf(attrs).map((a) => a && a.title), 'ai-block__mention')
  }

  /** Redraws the footer's status line, hidden when there is none, and marks the
   *  root `ai-block--awaiting` while thinking holds no block: the body is empty
   *  then, and the status line stands in its place under the question. */
  #fillStatus() {
    const el = this.#statusEl
    if (!el) return
    const line = this.statusLine()
    el.textContent = line
    el.style.display = line ? '' : 'none'
    el.classList.toggle('ai-block__status--working', line === AiBlockRenderer.THINKING || line === AiBlockRenderer.STILL_THINKING)
    if (this.root) this.root.classList.toggle('ai-block--awaiting', line === AiBlockRenderer.THINKING)
    if (this.#stopEl) this.#stopEl.hidden = !(this.canStop && StopControl.offered(/** @type {AiBlockAttrs} */ (this.block.payload)))
  }

  /**
   * Redraws the chip row from the block. Empty → the row hides entirely, so a
   * block that attached nothing looks exactly as it did before attachments
   * existed.
   * @param {AiBlockAttrs} attrs
   */
  #fillAttachments(attrs) {
    const row = this.#attachmentsEl
    if (!row) return
    const list = this.#attachmentsOf(attrs)
    row.innerHTML = ''
    row.style.display = list.length ? 'flex' : 'none'
    for (const attachment of list) row.appendChild(this.#attachmentChip(attachment))
    this.#probeAttachments(list)
  }

  /**
   * Asks, ONCE per address, whether each chip's target is still there, and
   * redraws when an answer turns one dangling. Safe to call from a draw pass
   * precisely because AddressStatus caps a probe at one per address for the
   * editor's life. Only a DANGLING answer redraws — LIVE and UNKNOWN change no
   * pixel.
   * @param {AiBlockAttachment[]} list
   */
  #probeAttachments(list) {
    const addresses = this.#addresses
    if (!addresses) return
    for (const attachment of list) {
      const uri = (attachment && attachment.uri || '').trim()
      if (!uri || addresses.stateOf(uri) !== AddressState.UNKNOWN) continue
      addresses.check(uri).then((state) => {
        if (state !== AddressState.DANGLING) return
        this.#fillAttachments(/** @type {AiBlockAttrs} */ (this.block.payload))
      })
    }
  }

  /**
   * This turn's attachments — the documents the question was HANDED — as the
   * chip row and the mention marking both read them.
   *
   * They arrive from two places at once and are the union of both, so no arm
   * branches on which form a block is in: the question's attach-role elements,
   * and the flat `attachments` attr a standalone command's popup block carries.
   * A block in either form has nothing in the other.
   * @param {AiBlockAttrs} attrs
   * @returns {AiBlockAttachment[]}
   */
  #attachmentsOf(attrs) {
    const flat = Array.isArray(attrs.attachments) ? attrs.attachments : []
    return flat.concat(this.#slots(attrs.question).attachments.map((el) => ({
      uri: String((el.attrs && el.attrs.uri) || ''),
      title: ReferenceRenderer.faceOf(el.attrs).title,
    })))
  }

  /**
   * The question, folded — held against the question it was folded from, because
   * update() arrives on every edit anywhere in the document while the question a
   * block was asked with never changes again.
   * @param {any} question
   * @returns {import('./question-list.js').QuestionSlots}
   */
  #slots(question) {
    if (!this.#folded || question !== this.#foldedFrom) {
      this.#foldedFrom = question
      this.#folded = QuestionList.fold(question, this._container)
    }
    return this.#folded
  }

  /**
   * One chip, drawn by the SHARED component — what is ai-block's here is only
   * the MAPPING: which of this kind's fields is the label, and what makes one
   * dangling. DANGLING IS A NORMAL STATE, not an error: the chip greys, keeps
   * its cached title and stays clickable. An attachment with no cached face and
   * one whose face outlived its document are both "orphaned but readable", so
   * both wear that same chip.
   * @param {AiBlockAttachment} attachment
   * @returns {HTMLElement}
   */
  #attachmentChip(attachment) {
    const uri = (attachment && attachment.uri || '').trim()
    const title = (attachment && attachment.title || '').trim()
    const missing = !title || this.#isDangling(uri)
    const chip = new ReferenceChip({
      uri: uri,
      label: title,
      missing: missing,
      tooltip: missing ? 'Attached document is no longer available: ' + uri : uri,
    })
    chip.onActivate((address) => this.#openAttachment(address))
    return chip.element
  }

  /**
   * Has this coordinate been ANSWERED for, negatively? Unasked and unanswered
   * both read false — a chip is normal until Go says otherwise.
   * @param {string} uri
   * @returns {boolean}
   */
  #isDangling(uri) {
    return !!this.#addresses && this.#addresses.stateOf(uri) === AddressState.DANGLING
  }

  /** @param {string} uri */
  #openAttachment(uri) {
    if (!uri) return
    for (const fn of this.#openListeners) {
      try { fn(uri) } catch (e) { console.error('[ai-block] open-attachment listener threw', e) }
    }
  }

  /**
   * Stamps the CHAIN this block names — the handles inside this document that
   * its question is about, comma-separated. It is what the hover glow walks,
   * forwards from this block and backwards from a block it names, so it carries
   * only handles something local can light: a target in another container has
   * none and is drawn in the question instead.
   *
   * The generic `ref` edge is read alongside them: it is not the ai-block's own
   * vocabulary any more, but a block carrying one still names what it names.
   * @param {AiBlockAttrs} attrs
   */
  #syncRoot(attrs) {
    const dom = this.root
    if (!dom) return
    const chain = String(attrs.ref || '').split(',').map((token) => token.trim()).filter(Boolean)
    for (const target of this.#slots(attrs.question).targets) {
      const token = QuestionList.localToken(target, this._container)
      if (token && chain.indexOf(token) === -1) chain.push(token)
    }
    dom.setAttribute('data-ai-ref', chain.join(','))
  }

  /** @param {AiBlockAttrs} attrs */
  #renderBadge(attrs) {
    const badge = this.#badge
    if (!badge) return
    const status = attrs.status || BlockStatus.BlockStatusPending
    let cls = 'ai-block__badge'
    if (status === BlockStatus.BlockStatusPending || status === BlockStatus.BlockStatusDispatched) {
      cls += isJobStale(attrs) ? ' ai-block__badge--error' : ' ai-block__badge--thinking'
    } else if (status !== BlockStatus.BlockStatusComplete && status !== BlockStatus.BlockStatusStopped) {
      cls += ' ai-block__badge--error'
    }
    badge.className = cls
    badge.textContent = attrs.type ? String(attrs.type) : 'ASK'
  }

  /** Releases the renderers the question list composed; this class owns no
   *  timers or observers of its own. */
  destroy() {
    if (this.#questionView) this.#questionView.destroy()
    super.destroy()
  }
}

registerBlockRenderer('ai-block', () => AiBlockRenderer)
