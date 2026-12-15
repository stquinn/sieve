// @ts-check
// The host's InkContainerProvider over (model, DocumentService): a Digital
// Note's block read as any block is, its pages asked for through the bound
// notebooks, and its ink events turned into the feed's events. Semantics are
// contract/ink-container-provider.js's.
//
// An ink event's `change` word is the feed's event type: Go's `InkChange`
// spells the words `InkFeed` names.

import { ProviderAdapter } from './provider-adapter.js'
import { ContractViolation } from '../contract/sieve-block.js'
import { InkFeed, InkNoteSyncing } from '../contract/ink-container-provider.js'
import { Ability } from '../generated/protocol.js'
import { DocumentService } from './document-service.js'

/** @typedef {import('../contract/ink-container-provider.js').InkPageAnswer} InkPageAnswer */
/** @typedef {import('../contract/ink-container-provider.js').InkOpeningResult} InkOpeningResult */
/** @typedef {import('../contract/ink-container-provider.js').InkFeedEvent} InkFeedEvent */
/** @typedef {import('../contract/ink-container-provider.js').InkLiveRecord} InkLiveRecord */

export class InkProviderAdapter extends ProviderAdapter {
  /** @type {import('./document-service.js').DocumentService} */ #documents

  /**
   * @param {import('./container-model.js').ContainerModel} model
   * @param {import('./document-service.js').DocumentService} documentService
   */
  constructor(model, documentService) {
    super(model)
    if (!documentService || typeof documentService.inkPage !== 'function' || typeof documentService.observeInk !== 'function' ||
      typeof documentService.inkKeepDrawing !== 'function' ||
      typeof documentService.inkOpenOnTablet !== 'function' ||
      typeof documentService.inkDescribe !== 'function') {
      throw new ContractViolation('InkProviderAdapter: construct over the DocumentService')
    }
    this.#documents = documentService
  }

  /**
   * The page, and then, before the answer settles, the ink events that follow it
   * delivered to the feed: a sheet holds what it hears of a page while it loads.
   * @param {string} pageId @param {string} [renderer] @returns {Promise<InkPageAnswer>}
   */
  loadPage(pageId, renderer) {
    return this.#documents.inkPage(this.getUuid(), pageId, renderer)
      .then((answer) => {
        for (const ink of answer.after) {
          const event = this.#eventOf(ink)
          if (event) this._feed(event)
        }
        return /** @type {InkPageAnswer} */ (ProviderAdapter._frozenInPlace({ page: answer.page, drawing: answer.drawing, seq: answer.seq, key: answer.key }))
      }, (err) => { throw InkProviderAdapter.#syncing(err) ? new InkNoteSyncing(pageId) : err })
  }

  /** @returns {Promise<boolean>} */
  noteSyncing() {
    return this.#documents.inkPage(this.getUuid(), '').then(() => false, (err) => {
      if (InkProviderAdapter.#syncing(err)) return true
      if (err && /** @type {any} */ (err).reason !== undefined) return false
      throw err
    })
  }

  /** @param {unknown} err @returns {boolean} whether it is Go's refusal of a note with no published log */
  static #syncing(err) {
    return !!err && /** @type {any} */ (err).reason === DocumentService.InkPageRefusal.SYNCING
  }

  /** @param {string} pageId @param {string} key @param {string} drawing */
  keepDrawing(pageId, key, drawing) {
    this.#documents.inkKeepDrawing(this.getUuid(), pageId, key, drawing)
  }

  /** @param {string} pageId */
  pageViewed(pageId) {
    this.#documents.inkPageViewed(this.getUuid(), pageId)
  }

  /** @param {string} pageId @returns {Promise<InkOpeningResult>} */
  openOnTablet(pageId) {
    return this.#documents.inkOpenOnTablet(this.getUuid(), pageId)
      .then((answer) => /** @type {InkOpeningResult} */ (ProviderAdapter._frozen({ outcome: answer.outcome, reason: answer.reason })))
  }

  /** @returns {Promise<void>} */
  refreshDescription() {
    return this.#documents.inkDescribe(this.getUuid())
  }

  /** @returns {boolean} whether the container's abilities say `describe` */
  canDescribe() { return this.getAbilities()[Ability.DESCRIBE] === true }

  /** Runs the job of a page it holds again, which for a page is its transcript; one
   *  it does not hold is dropped. The outcome arrives as the page's attrs changing.
   *  @param {string} blockId */
  requestRetry(blockId) {
    if (!this.getBlock(blockId)) {
      console.warn('[ink-provider] requestRetry: unknown page id, dropped', blockId)
      return
    }
    this.#documents.retry(this.getUuid(), blockId)
  }

  /** Refused: a notebook runs only a page's job, never one of a block a page holds.
   *  @param {string} holderId @param {string} blockId */
  requestRetryHeld(holderId, blockId) {
    console.warn('[ink-provider] requestRetryHeld: a notebook runs only a page\'s job, dropped', holderId, blockId)
  }

  /** @param {string} pageId @returns {Promise<string>} */
  newDocumentFromTranscript(pageId) {
    return this.#documents.inkTranscriptDocument(this.getUuid(), pageId)
  }

  /**
   * @protected
   * @param {(event: Record<string, any>) => void} deliver
   * @returns {() => void}
   */
  _startFeed(deliver) {
    return this.#documents.observeInk(this.getUuid(), (ink) => {
      const event = this.#eventOf(ink)
      if (event) deliver(event)
    })
  }

  /**
   * The feed event an ink event is; null for one the feed has no event for.
   * @param {Record<string, any>} ink @returns {InkFeedEvent|null}
   */
  #eventOf(ink) {
    switch (ink.change) {
      case InkFeed.STROKE_ADDED:
        return { type: InkFeed.STROKE_ADDED, pageId: String(ink.pageId), seq: Number(ink.seq || 0), stroke: ink.stroke }
      case InkFeed.STROKE_REMOVED:
        return { type: InkFeed.STROKE_REMOVED, pageId: String(ink.pageId), seq: Number(ink.seq || 0), strokeId: String(ink.strokeId) }
      case InkFeed.LIVE:
        return { type: InkFeed.LIVE, records: (ink.records || []).map((/** @type {Record<string, any>} */ r) => this.#liveRecord(r)) }
      case InkFeed.LIVE_PAGE:
        return ink.live === true
          ? { type: InkFeed.LIVE_PAGE, live: true, pageId: String(ink.pageId), view: ink.view ? String(ink.view) : null }
          : { type: InkFeed.LIVE_PAGE, live: false, pageId: null, view: null }
      case InkFeed.LOG_RESTARTED:
        return { type: InkFeed.LOG_RESTARTED }
      default:
        return null
    }
  }

  /** @param {Record<string, any>} r @returns {InkLiveRecord} */
  #liveRecord(r) {
    return {
      record: r.record,
      stroke: r.stroke || 0,
      tool: r.tool || null,
      widthClass: r.widthClass || 0,
      x: r.x || 0,
      y: r.y || 0,
      pressure: r.pressure || 0,
      tMillis: r.tMillis || 0,
      tiltX: r.tiltX || 0,
      tiltY: r.tiltY || 0,
    }
  }
}
