// @ts-check
// The host's ChatContainerProvider over (model, DocumentService, ChatServices): a
// chat's exchanges read as the model holds them, a question asked, and an
// unanswered exchange or a block of an answer retried over the chat's channel,
// and the chat named now or by hand by the bound chat services. Semantics are
// contract/chat-container-provider.js's. Like every adapter it writes nothing to
// the model: an exchange reaches the lens as the frames Go sends back.

import { ProviderAdapter } from './provider-adapter.js'
import { ContractViolation } from '../contract/sieve-block.js'

/** @typedef {import('../contract/container-provider.js').BlockData} BlockData */
/** @typedef {import('../contract/chat-container-provider.js').ChatQuestionBlock} ChatQuestionBlock */

/**
 * The bound services a chat is named through, as the host's service context
 * offers them.
 * @typedef {object} ChatServices
 * @property {{rename: (uuid: string, name: string) => Promise<unknown>}} chats
 * @property {{nameNow: (uuid: string) => Promise<void>}} chatNaming
 */

export class ChatProviderAdapter extends ProviderAdapter {
  /** @type {import('./document-service.js').DocumentService} */ #documents
  /** @type {ChatServices} */ #services

  /**
   * @param {import('./container-model.js').ContainerModel} model
   * @param {import('./document-service.js').DocumentService} documentService
   * @param {ChatServices} [services]
   */
  constructor(model, documentService, services) {
    super(model)
    if (!documentService || typeof documentService.chatAppendExchange !== 'function' || typeof documentService.retry !== 'function') {
      throw new ContractViolation('ChatProviderAdapter: construct over the DocumentService')
    }
    if (!services || typeof services.chats?.rename !== 'function' || typeof services.chatNaming?.nameNow !== 'function') {
      throw new ContractViolation('ChatProviderAdapter: construct over the chat services')
    }
    this.#documents = documentService
    this.#services = services
  }

  /** @returns {ReadonlyArray<Readonly<BlockData>>} */
  getExchanges() {
    const exchanges = /** @type {Array<Readonly<BlockData>>} */ ([])
    for (const id of this.getOrder()) {
      const exchange = this.getBlock(id)
      if (exchange) exchanges.push(exchange)
    }
    return Object.freeze(exchanges)
  }

  /** @param {ReadonlyArray<ChatQuestionBlock>} question */
  requestAsk(question) {
    if (!Array.isArray(question) || question.length === 0) {
      console.warn('[chat-provider] requestAsk: a question holds at least one block, dropped')
      return
    }
    this.#documents.chatAppendExchange(this.getUuid(), question)
  }

  /** @param {string} exchangeId */
  requestRetry(exchangeId) {
    if (!this.getBlock(exchangeId)) {
      console.warn('[chat-provider] requestRetry: unknown exchange id, dropped', exchangeId)
      return
    }
    this.#documents.retry(this.getUuid(), exchangeId)
  }

  /** @param {string} exchangeId @param {string} blockId */
  requestRetryHeld(exchangeId, blockId) {
    if (!this.getBlock(exchangeId) || !blockId) {
      console.warn('[chat-provider] requestRetryHeld: unknown exchange id or no block, dropped', exchangeId, blockId)
      return
    }
    this.#documents.retry(this.getUuid(), blockId)
  }

  /** @returns {Promise<void>} */
  nameNow() { return this.#services.chatNaming.nameNow(this.getUuid()) }

  /** @param {string} name @returns {Promise<void>} */
  rename(name) { return this.#services.chats.rename(this.getUuid(), String(name == null ? '' : name)).then(() => {}) }
}
