// @ts-check
// The host's InkContainerProvider over (model, DocumentService): a Digital
// Note's block read as any block is, its pages asked for through the bound
// notebooks, and its ink events delivered to its feed as they came. Semantics
// are contract/ink-container-provider.js's.

import { ProviderAdapter } from './provider-adapter.js'
import { ContractViolation } from '../contract/sieve-block.js'
import { InkNoteSyncing } from '../contract/ink-container-provider.js'
import { AbilityWord, Refusal } from '../generated/bindings/sieve/sieve/domain/models.js'
import * as AppEvent from '../generated/bindings/events/index.js'

/** @typedef {import('../contract/ink-container-provider.js').InkPageAnswer} InkPageAnswer */
/** @typedef {import('../contract/ink-container-provider.js').InkOpeningResult} InkOpeningResult */

/**
 * The bound services a notebook's pages, ink and naming are reached through,
 * and what the app tells of a notebook's ink.
 * @typedef {object} InkServices
 * @property {typeof import('../generated/bindings/sieve/sieve/bound/editor.js')} editor
 * @property {typeof import('../generated/bindings/sieve/sieve/bound/workspace.js')} workspace
 * @property {typeof import('../generated/bindings/sieve/sieve/bound/notebooks.js')} notebooks
 * @property {{on: (name: typeof AppEvent.NotebookInk, handler: (ink: import('../generated/bindings/sieve/sieve/notebook/models.js').InkEvent) => void) => () => void}} events
 */

export class InkProviderAdapter extends ProviderAdapter {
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
    if (!services || !services.notebooks || !services.editor || !services.workspace || !services.events) {
      throw new ContractViolation('InkProviderAdapter: construct over the bound notebooks, editor, workspace and events')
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
        if (answer.refused === Refusal.RefusalSyncing) throw new InkNoteSyncing(pageId)
        for (const ink of answer.after) this._feed(ink)
        return /** @type {InkPageAnswer} */ (ProviderAdapter._frozenInPlace({
          page: answer.page || null, drawing: answer.page ? null : (answer.drawing || null), seq: answer.seq, key: answer.key,
        }))
      })
  }

  /** Asks Go for the note's empty page: answered refused as syncing while the
   *  note has no published log; any other answer, or a refusal, is a note that
   *  is not syncing.
   *  @returns {Promise<boolean>} */
  noteSyncing() {
    return this.#services.notebooks.InkPage(this.getUuid(), '', '')
      .then((answer) => answer.refused === Refusal.RefusalSyncing, () => false)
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
      .then((answer) => /** @type {InkOpeningResult} */ (ProviderAdapter._frozen(answer)))
  }

  /** @returns {Promise<void>} */
  refreshDescription() {
    return this.#services.workspace.NameNow(this.getUuid())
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
    return this.#services.workspace.NewDocumentFromTranscript(this.getUuid(), pageId)
  }

  /**
   * @protected
   * @param {(event: Record<string, any>) => void} deliver
   * @returns {() => void}
   */
  _startFeed(deliver) {
    const uuid = this.getUuid()
    return this.#services.events.on(AppEvent.NotebookInk, (ink) => {
      if (ink.uuid === uuid) deliver(ink)
    })
  }
}
