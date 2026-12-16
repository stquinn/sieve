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
import { AbilityWord } from '../generated/bindings/sieve/sieve/domain/models.js'
import * as AppEvent from '../generated/bindings/events/index.js'

/** @typedef {import('../contract/ink-container-provider.js').InkPageAnswer} InkPageAnswer */
/** @typedef {import('../contract/ink-container-provider.js').InkOpeningResult} InkOpeningResult */
/** @typedef {import('../contract/ink-container-provider.js').InkFeedEvent} InkFeedEvent */
/** @typedef {import('../generated/bindings/sieve/sieve/notebook/models.js').InkEvent} InkEvent */

/**
 * The bound services a notebook's pages, ink and naming are reached through,
 * as the host's service context offers them.
 * @typedef {Pick<import('../shell/service-context.js').ServiceContext, 'editor' | 'notebooks' | 'events'>} InkServices
 */

export class InkProviderAdapter extends ProviderAdapter {
  /** The `reason` Go's refusal of a page carries while its note has no published log (`notebook.RefusalSyncing`). */
  static #SYNCING = 'syncing'

  /** @type {import('./document-service.js').DocumentService} */ #documents
  /** @type {InkServices} */ #services

  /**
   * @param {import('./container-model.js').ContainerModel} model
   * @param {import('./document-service.js').DocumentService} documentService
   * @param {InkServices} services
   */
  constructor(model, documentService, services) {
    super(model)
    if (!documentService || typeof documentService.call !== 'function') {
      throw new ContractViolation('InkProviderAdapter: construct over the DocumentService')
    }
    if (!services || !services.notebooks || !services.editor || !services.events) {
      throw new ContractViolation('InkProviderAdapter: construct over the bound notebooks, editor and events')
    }
    this.#documents = documentService
    this.#services = services
  }

  /**
   * The page, and then, before the answer settles, the ink events that follow it
   * delivered to the feed: a sheet holds what it hears of a page while it loads.
   * @param {string} pageId @param {string} [renderer] @returns {Promise<InkPageAnswer>}
   */
  loadPage(pageId, renderer) {
    return this.#services.notebooks.InkPage(this.getUuid(), pageId, renderer || '')
      .then((answer) => {
        for (const ink of answer.after) {
          const event = this.#eventOf(ink)
          if (event) this._feed(event)
        }
        return /** @type {InkPageAnswer} */ (ProviderAdapter._frozenInPlace({
          page: answer.page || null, drawing: answer.page ? null : (answer.drawing || null), seq: answer.seq, key: answer.key,
        }))
      }, (err) => { throw InkProviderAdapter.#syncing(err) ? new InkNoteSyncing(pageId) : err })
  }

  /** @returns {Promise<boolean>} */
  noteSyncing() {
    return this.#services.notebooks.InkPage(this.getUuid(), '', '').then(() => false, (err) => {
      if (InkProviderAdapter.#syncing(err)) return true
      if (err?.cause?.reason !== undefined) return false
      throw err
    })
  }

  /** @param {any} err @returns {boolean} whether it is Go's refusal of a note with no published log */
  static #syncing(err) {
    return err?.cause?.reason === InkProviderAdapter.#SYNCING
  }

  /** @param {string} pageId @param {string} key @param {string} drawing */
  keepDrawing(pageId, key, drawing) {
    this.#services.notebooks.KeepDrawing(this.getUuid(), pageId, key, drawing)
      .catch((err) => console.warn('[ink-provider] keepDrawing failed', pageId, err))
  }

  /** @param {string} pageId */
  pageViewed(pageId) {
    this.#services.notebooks.PageViewed(this.getUuid(), pageId)
      .catch((err) => console.warn('[ink-provider] pageViewed failed', pageId, err))
  }

  /** @param {string} pageId @returns {Promise<InkOpeningResult>} */
  openOnTablet(pageId) {
    return this.#services.notebooks.OpenOnTablet(this.getUuid(), pageId)
      .then((answer) => /** @type {InkOpeningResult} */ (ProviderAdapter._frozen({ outcome: answer.outcome, reason: answer.reason })))
  }

  /** @returns {Promise<void>} */
  refreshDescription() {
    return this.#services.editor.NameNow(this.getUuid())
  }

  /** @returns {boolean} whether the container's abilities say `describe` */
  canDescribe() { return this.getAbilities()[AbilityWord.AbilityDescribe] === true }

  /** Runs the job of a page it holds again, which for a page is its transcript; one
   *  it does not hold is dropped. The outcome arrives as the page's attrs changing.
   *  @param {string} blockId */
  requestRetry(blockId) {
    if (!this.getBlock(blockId)) {
      console.warn('[ink-provider] requestRetry: unknown page id, dropped', blockId)
      return
    }
    const uuid = this.getUuid()
    this.#documents.call(uuid, () => this.#services.editor.RetryBlockJob(uuid, blockId))
      .catch((err) => console.warn('[ink-provider] requestRetry failed', blockId, err))
  }

  /** Refused: a notebook runs only a page's job, never one of a block a page holds.
   *  @param {string} holderId @param {string} blockId */
  requestRetryHeld(holderId, blockId) {
    console.warn('[ink-provider] requestRetryHeld: a notebook runs only a page\'s job, dropped', holderId, blockId)
  }

  /** @param {string} pageId @returns {Promise<string>} */
  newDocumentFromTranscript(pageId) {
    return this.#services.editor.NewDocumentFromTranscript(this.getUuid(), pageId)
  }

  /**
   * @protected
   * @param {(event: Record<string, any>) => void} deliver
   * @returns {() => void}
   */
  _startFeed(deliver) {
    const uuid = this.getUuid()
    return this.#services.events.on(AppEvent.NotebookInk, (ink) => {
      if (ink.uuid !== uuid) return
      const event = this.#eventOf(ink)
      if (event) deliver(event)
    })
  }

  /**
   * The feed event an ink event is; null for one the feed has no event for.
   * @param {InkEvent} ink @returns {InkFeedEvent|null}
   */
  #eventOf(ink) {
    switch (ink.change) {
      case InkFeed.STROKE_ADDED:
        return /** @type {InkFeedEvent} */ ({ type: InkFeed.STROKE_ADDED, pageId: ink.pageId, seq: ink.seq, stroke: ink.stroke })
      case InkFeed.STROKE_REMOVED:
        return /** @type {InkFeedEvent} */ ({ type: InkFeed.STROKE_REMOVED, pageId: ink.pageId, seq: ink.seq, strokeId: ink.strokeId })
      case InkFeed.LIVE:
        return /** @type {InkFeedEvent} */ ({ type: InkFeed.LIVE, records: ink.records })
      case InkFeed.LIVE_PAGE:
        return ink.live
          ? /** @type {InkFeedEvent} */ ({ type: InkFeed.LIVE_PAGE, live: true, pageId: ink.pageId, view: ink.view || null })
          : { type: InkFeed.LIVE_PAGE, live: false, pageId: null, view: null }
      case InkFeed.LOG_RESTARTED:
        return { type: InkFeed.LOG_RESTARTED }
      default:
        return null
    }
  }
}
